// Package profiling exposes the ingest-authenticated endpoints used by the
// PHP profiler agent to discover active sessions and upload sampled call
// graphs. It is separate from UDP ingestion because profiles do not fit in a
// 1400-byte packet.
package profiling

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"

	"watchtower/internal/httpx"
	"watchtower/internal/store"
)

const (
	maxProfileBody  = 2 << 20
	maxProfileEdges = 1000
	maxProfileName  = 512
	maxProfilePod   = 128
	maxProfileRoute = 256
	ingestTimeout   = 10 * time.Second
)

type Handler struct {
	store  store.ProfilingStore
	token  string
	logger *slog.Logger
	now    func() time.Time
}

func NewHandler(st store.ProfilingStore, token string, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{store: st, token: token, logger: logger, now: time.Now}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/profiling/control", h.handleControl)
	mux.HandleFunc("POST /v1/profiles", h.handleProfile)
}

func (h *Handler) authorized(w http.ResponseWriter, r *http.Request) bool {
	if h.token == "" {
		httpx.WriteError(w, http.StatusNotFound, "profiling ingest is disabled")
		return false
	}
	if !httpx.Authorized(r, h.token) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized")
		return false
	}
	return true
}

func (h *Handler) handleControl(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), ingestTimeout)
	defer cancel()
	session, err := h.store.ActiveProfilingSession(ctx, h.now().UTC())
	if err != nil {
		h.logger.Error("profiling control lookup failed", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "failed to load profiling control")
		return
	}
	if session == nil {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"active": false})
		return
	}
	// While a session is active its runtime configuration is fixed, so agents
	// can cache this response briefly; expiry is included for safety.
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"active":      true,
		"session_id":  session.ID,
		"driver":      session.Driver,
		"sample_rate": session.SampleRate,
		"started_at":  session.StartedAt,
		"expires_at":  session.ExpiresAt,
	})
}

type profileUpload struct {
	SessionID string        `json:"session_id"`
	Pod       string        `json:"pod"`
	Route     string        `json:"route"`
	Timestamp float64       `json:"ts"`
	Weight    float64       `json:"weight"`
	Edges     []profileEdge `json:"edges"`
}

type profileEdge struct {
	Parent   string  `json:"parent"`
	Function string  `json:"function"`
	Calls    float64 `json:"calls"`
	WallMs   float64 `json:"wall_ms"`
	CpuMs    float64 `json:"cpu_ms"`
	MemBytes float64 `json:"mem_bytes"`
}

func (h *Handler) handleProfile(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxProfileBody)
	defer r.Body.Close()
	var upload profileUpload
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&upload); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	sessionID := cleanText(upload.SessionID, 128)
	if sessionID == "" {
		httpx.WriteError(w, http.StatusBadRequest, "session_id is required")
		return
	}
	if len(upload.Edges) == 0 || len(upload.Edges) > maxProfileEdges {
		httpx.WriteError(w, http.StatusBadRequest, "edges must contain between 1 and 1000 entries")
		return
	}
	weight := upload.Weight
	if weight <= 0 || math.IsNaN(weight) || math.IsInf(weight, 0) {
		weight = 1
	}
	if weight > 10000 {
		weight = 10000
	}
	now := h.now().UTC()
	ts := now
	if upload.Timestamp > 0 && !math.IsNaN(upload.Timestamp) && !math.IsInf(upload.Timestamp, 0) {
		candidate := time.Unix(0, int64(upload.Timestamp*1e9)).UTC()
		if !candidate.After(now.Add(5*time.Minute)) && candidate.After(now.Add(-48*time.Hour)) {
			ts = candidate
		}
	}
	edges := make([]store.ProfileEdge, 0, len(upload.Edges))
	for _, edge := range upload.Edges {
		parent := cleanText(edge.Parent, maxProfileName)
		function := cleanText(edge.Function, maxProfileName)
		if parent == "" || function == "" {
			continue
		}
		edges = append(edges, store.ProfileEdge{
			Parent:   parent,
			Function: function,
			Calls:    nonNegative(edge.Calls, 1e12),
			WallMs:   nonNegative(edge.WallMs, 1e12),
			CpuMs:    nonNegative(edge.CpuMs, 1e12),
			MemBytes: nonNegative(edge.MemBytes, 1e12),
		})
	}
	if len(edges) == 0 {
		httpx.WriteError(w, http.StatusBadRequest, "no valid edges")
		return
	}
	ingest := store.ProfileIngest{
		SessionID: sessionID,
		Pod:       cleanText(upload.Pod, maxProfilePod),
		Route:     cleanText(upload.Route, maxProfileRoute),
		Timestamp: ts,
		Received:  now,
		Weight:    weight,
		Edges:     edges,
	}
	ctx, cancel := context.WithTimeout(r.Context(), ingestTimeout)
	defer cancel()
	if err := h.store.IngestProfile(ctx, ingest); err != nil {
		if errors.Is(err, store.ErrProfilingInactive) {
			// The agent fails open; an inactive session is an expected race
			// when profiling is stopped while requests are still finishing.
			httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"accepted": 0, "active": false})
			return
		}
		h.logger.Error("profile ingest failed", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "failed to store profile")
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"accepted": len(edges), "active": true})
}

func cleanText(value string, maxLen int) string {
	value = strings.TrimSpace(value)
	value = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
	if len(value) > maxLen {
		value = value[:maxLen]
	}
	return value
}

func nonNegative(value, max float64) float64 {
	if value <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	if value > max {
		return max
	}
	return value
}
