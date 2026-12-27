package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"

	"watchtower/internal/httpx"
	"watchtower/internal/store"
)

const (
	profilingTimeout       = 10 * time.Second
	maxProfilingDurationH  = 168
	maxProfilingLabelLen   = 120
	maxProfilingSessions   = 25
	profilingRequestLimit  = 4096
	profilingDefaultDriver = "xhprof"
)

type profilingStartRequest struct {
	SampleRate    float64 `json:"sample_rate"`
	DurationHours float64 `json:"duration_hours"`
	Label         string  `json:"label"`
}

type profilingResponse struct {
	Now      time.Time                  `json:"now"`
	Range    string                     `json:"range"`
	Active   *store.ProfilingSession    `json:"active"`
	Sessions []store.ProfilingSession   `json:"sessions"`
	Selected *profilingSelectedResponse `json:"selected"`
}

type profilingSelectedResponse struct {
	Session   store.ProfilingSession `json:"session"`
	Totals    store.ProfilingTotals  `json:"totals"`
	Functions []store.FunctionStat   `json:"functions"`
	Edges     []store.ProfileEdge    `json:"edges"`
}

func (s *Server) profilingStore() (store.ProfilingStore, bool) {
	ps, ok := s.store.(store.ProfilingStore)
	return ps, ok
}

func (s *Server) handleProfiling(w http.ResponseWriter, r *http.Request) {
	ps, ok := s.profilingStore()
	if !ok {
		httpx.WriteError(w, http.StatusServiceUnavailable, "profiling is unavailable")
		return
	}
	now := s.now().UTC()
	values := r.URL.Query()
	rangeLabel := strings.TrimSpace(values.Get("range"))
	if rangeLabel == "" {
		rangeLabel = "15m"
	}
	rs, found := rangeSpecs[rangeLabel]
	if !found {
		httpx.WriteError(w, http.StatusBadRequest, "range must be one of 15m, 1h, 6h, 24h")
		return
	}
	route, err := filterValue(values.Get("route"), maxRouteFilterLen, "route")
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	pod, err := filterValue(values.Get("pod"), maxPodFilterLen, "pod")
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	sessionID, err := filterValue(values.Get("session_id"), 128, "session_id")
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), profilingTimeout)
	defer cancel()

	active, err := ps.ActiveProfilingSession(ctx, now)
	if err != nil {
		s.logger.Error("profiling active session query failed", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "failed to load profiling data")
		return
	}
	sessions, err := ps.ListProfilingSessions(ctx, maxProfilingSessions)
	if err != nil {
		s.logger.Error("profiling sessions query failed", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "failed to load profiling data")
		return
	}

	var selected *store.ProfilingSession
	switch {
	case sessionID != "":
		selected, err = ps.SessionByID(ctx, sessionID)
	case active != nil:
		selected = active
	case len(sessions) > 0:
		selected = &sessions[0]
	}
	if err != nil {
		s.logger.Error("profiling session lookup failed", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "failed to load profiling data")
		return
	}

	resp := profilingResponse{
		Now:      now,
		Range:    rangeLabel,
		Active:   active,
		Sessions: sessions,
	}
	if resp.Sessions == nil {
		resp.Sessions = []store.ProfilingSession{}
	}
	if selected != nil {
		from := now.Add(-rs.duration)
		to := now.Add(time.Minute)
		report, reportErr := ps.ProfilingReport(ctx, store.ProfilingQuery{
			SessionID: selected.ID,
			From:      from,
			To:        to,
			Route:     route,
			Pod:       pod,
		})
		if reportErr != nil {
			s.logger.Error("profiling report query failed", "error", reportErr)
			httpx.WriteError(w, http.StatusInternalServerError, "failed to load profiling data")
			return
		}
		selectedResp := &profilingSelectedResponse{Session: *selected}
		if report != nil {
			selectedResp.Totals = report.Totals
			selectedResp.Functions = report.Functions
			selectedResp.Edges = report.Edges
		}
		if selectedResp.Functions == nil {
			selectedResp.Functions = []store.FunctionStat{}
		}
		if selectedResp.Edges == nil {
			selectedResp.Edges = []store.ProfileEdge{}
		}
		resp.Selected = selectedResp
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleProfilingStart(w http.ResponseWriter, r *http.Request) {
	ps, ok := s.profilingStore()
	if !ok {
		httpx.WriteError(w, http.StatusServiceUnavailable, "profiling is unavailable")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, profilingRequestLimit)
	defer r.Body.Close()
	var req profilingStartRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&req); err != nil {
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
	if math.IsNaN(req.SampleRate) || math.IsInf(req.SampleRate, 0) || req.SampleRate <= 0 || req.SampleRate > 1 {
		httpx.WriteError(w, http.StatusBadRequest, "sample_rate must be greater than 0 and at most 1")
		return
	}
	if math.IsNaN(req.DurationHours) || math.IsInf(req.DurationHours, 0) || req.DurationHours <= 0 || req.DurationHours > maxProfilingDurationH {
		httpx.WriteError(w, http.StatusBadRequest, "duration_hours must be greater than 0 and at most 168")
		return
	}
	label, err := filterValue(req.Label, maxProfilingLabelLen, "label")
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	now := s.now().UTC()
	session := store.ProfilingSession{
		ID:         newSessionID(),
		StartedAt:  now,
		ExpiresAt:  now.Add(time.Duration(req.DurationHours * float64(time.Hour))),
		Driver:     profilingDefaultDriver,
		SampleRate: req.SampleRate,
		Label:      label,
	}
	ctx, cancel := context.WithTimeout(r.Context(), profilingTimeout)
	defer cancel()
	started, err := ps.StartProfilingSession(ctx, session)
	if err != nil {
		s.logger.Error("start profiling session failed", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "failed to start profiling session")
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"session": started})
}

func (s *Server) handleProfilingStop(w http.ResponseWriter, r *http.Request) {
	ps, ok := s.profilingStore()
	if !ok {
		httpx.WriteError(w, http.StatusServiceUnavailable, "profiling is unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), profilingTimeout)
	defer cancel()
	stopped, err := ps.StopProfilingSession(ctx, s.now().UTC())
	if err != nil {
		s.logger.Error("stop profiling session failed", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "failed to stop profiling session")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"stopped": stopped != nil, "session": stopped})
}

func newSessionID() string {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "prof_" + time.Now().UTC().Format("20060102150405")
	}
	return "prof_" + hex.EncodeToString(buf[:])
}

func cleanProfilingText(value string, maxLen int) string {
	value = strings.TrimSpace(value)
	if len(value) > maxLen {
		value = value[:maxLen]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
}
