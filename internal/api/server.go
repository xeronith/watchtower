// Package api serves the authenticated, read-only dashboard API. It never
// exposes raw SQL bindings, raw URL paths or secrets.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"

	"watchtower/internal/httpx"
	"watchtower/internal/store"
)

const (
	maxRouteFilterLen = 200
	maxPodFilterLen   = 128
	maxBuckets        = 400
	defaultSampleRows = 25
	overviewTimeout   = 10 * time.Second
)

type rangeSpec struct {
	duration   time.Duration
	defaultWin string
}

var rangeSpecs = map[string]rangeSpec{
	"15m": {duration: 15 * time.Minute, defaultWin: "1m"},
	"1h":  {duration: time.Hour, defaultWin: "1m"},
	"6h":  {duration: 6 * time.Hour, defaultWin: "5m"},
	"24h": {duration: 24 * time.Hour, defaultWin: "1h"},
}

var windowSeconds = map[string]float64{
	"1m": 60,
	"5m": 300,
	"1h": 3600,
}

type Server struct {
	store  store.Reader
	token  string
	logger *slog.Logger
	now    func() time.Time
}

func New(reader store.Reader, token string, logger *slog.Logger) (*Server, error) {
	if reader == nil {
		return nil, errors.New("nil store reader")
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("WATCHTOWER_API_TOKEN must not be empty")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{store: reader, token: token, logger: logger, now: time.Now}, nil
}

// Register adds routes to mux. Method-qualified patterns require Go 1.22+.
func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /readyz", s.handleReady)
	mux.Handle("GET /api/overview", s.requireAuth(http.HandlerFunc(s.handleOverview)))
	mux.Handle("GET /api/profiling", s.requireAuth(http.HandlerFunc(s.handleProfiling)))
	mux.Handle("POST /api/profiling/start", s.requireAuth(http.HandlerFunc(s.handleProfilingStart)))
	mux.Handle("POST /api/profiling/stop", s.requireAuth(http.HandlerFunc(s.handleProfilingStop)))
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "storage unavailable")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !httpx.Authorized(r, s.token) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	now := s.now().UTC()
	query, rangeLabel, windowLabel, err := parseQuery(r, now)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), overviewTimeout)
	defer cancel()
	data, err := s.store.Overview(ctx, query)
	if err != nil {
		s.logger.Error("overview query failed", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "failed to load overview")
		return
	}
	if data == nil {
		s.logger.Error("overview query returned nil data")
		httpx.WriteError(w, http.StatusInternalServerError, "failed to load overview")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, buildOverview(data, query, now, rangeLabel, windowLabel))
}

// parseQuery validates the three rollup windows (1m, 5m, 1h) and the four
// dashboard lookbacks (15m, 1h, 6h, 24h). Lookback bounds are aligned to the
// rollup boundary so [from, to) includes the current partial window: the last
// bucket start is now.Truncate(window) and its RPS is divided by elapsed
// seconds inside that bucket.
func parseQuery(r *http.Request, now time.Time) (store.Query, string, string, error) {
	values := r.URL.Query()
	rangeLabel := strings.TrimSpace(values.Get("range"))
	if rangeLabel == "" {
		rangeLabel = "15m"
	}
	rs, ok := rangeSpecs[rangeLabel]
	if !ok {
		return store.Query{}, "", "", errors.New("range must be one of 15m, 1h, 6h, 24h")
	}

	windowLabel := strings.TrimSpace(values.Get("window"))
	if windowLabel == "" {
		windowLabel = rs.defaultWin
	}
	seconds, ok := windowSeconds[windowLabel]
	if !ok {
		return store.Query{}, "", "", errors.New("window must be one of 1m, 5m, 1h")
	}
	window := time.Duration(seconds * float64(time.Second))
	if window > rs.duration {
		return store.Query{}, "", "", errors.New("window cannot be larger than range")
	}
	if int(rs.duration/window)+1 > maxBuckets {
		return store.Query{}, "", "", errors.New("too many buckets for this range/window; choose a larger window")
	}

	route, err := filterValue(values.Get("route"), maxRouteFilterLen, "route")
	if err != nil {
		return store.Query{}, "", "", err
	}
	pod, err := filterValue(values.Get("pod"), maxPodFilterLen, "pod")
	if err != nil {
		return store.Query{}, "", "", err
	}

	now = now.UTC()
	bucketStart := now.Truncate(window)
	from := bucketStart.Add(-rs.duration)
	to := bucketStart.Add(window)

	return store.Query{
		From:          from,
		To:            to,
		WindowSeconds: seconds,
		Route:         route,
		Pod:           pod,
		SampleLimit:   defaultSampleRows,
	}, rangeLabel, windowLabel, nil
}

func filterValue(raw string, maxLen int, name string) (string, error) {
	value := strings.TrimSpace(raw)
	if len(value) > maxLen {
		return "", fmt.Errorf("%s filter is too long", name)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return "", fmt.Errorf("%s filter contains control characters", name)
		}
	}
	return value, nil
}
