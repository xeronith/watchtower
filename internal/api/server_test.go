package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"watchtower/internal/rollup"
	"watchtower/internal/store"
)

type fakeReader struct {
	overview *store.Overview
	err      error
	pingErr  error
	lastQ    store.Query
	calls    int
}

func (f *fakeReader) Overview(_ context.Context, q store.Query) (*store.Overview, error) {
	f.lastQ = q
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.overview, nil
}

func (f *fakeReader) Ping(context.Context) error { return f.pingErr }

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func ptr(v float64) *float64 { return &v }

func hist(pairs map[int]float64) []float64 {
	h := make([]float64, rollup.LatencyBuckets)
	for i, v := range pairs {
		h[i] = v
	}
	return h
}

func fixtureOverview() *store.Overview {
	b060 := time.Date(2026, 12, 27, 10, 6, 0, 0, time.UTC)
	b070 := time.Date(2026, 12, 27, 10, 7, 0, 0, time.UTC)
	return &store.Overview{
		Summary: store.Summary{
			Requests: 900, Errors: 30, DurationSumMS: 15000, LatencyMaxMS: 800,
			Latency: hist(map[int]float64{5: 270, 6: 600, 16: 30}), DBQueryCount: 1800, DBTimeMS: 6200,
		},
		Series: []store.SeriesRow{
			{Bucket: b060, Requests: 600, Errors: 0, DurationSumMS: 6000, LatencyMaxMS: 20, Latency: hist(map[int]float64{6: 600}), DBQueryCount: 1200, DBTimeMS: 1200},
			{Bucket: b070, Requests: 300, Errors: 30, DurationSumMS: 9000, LatencyMaxMS: 800, Latency: hist(map[int]float64{5: 270, 16: 30}), DBQueryCount: 600, DBTimeMS: 5000},
		},
		Statuses: []store.StatusCount{{Status: 200, Requests: 870}, {Status: 500, Requests: 30}},
		StatusSeries: []store.StatusClassRow{
			{Bucket: b060, Class: "2xx", Requests: 600},
			{Bucket: b070, Class: "2xx", Requests: 270},
			{Bucket: b070, Class: "5xx", Requests: 30},
		},
		SQL: []store.SQLStat{{Digest: "select * from users where id = ?", Calls: 1800, TotalMS: 4500, MaxMS: 12.4, SlowCount: 2}},
		Samples: []store.SampleRow{{
			TS: time.Date(2026, 12, 27, 10, 7, 10, 0, time.UTC), Kind: "slow_error", Pod: "app-1",
			Namespace: "demo", Node: "node-a", Route: "api/slow", RouteName: "slow", Method: "GET",
			Status: 500, DurationMS: 250.5, MemoryBytes: 12345678, QueryCount: 3, QueryTotalMS: 180,
			QueryMaxMS: 120, Weight: 1,
			Details: json.RawMessage(`{"queries":[{"sql":"select * from users where id = ?","count":3,"total_ms":180,"max_ms":120}]}`),
		}},
		Pods: []store.PodSeriesRow{
			{Bucket: b060, Pod: "app-1", Namespace: "demo", Node: "node-a", CPUMillicores: 100, MemoryBytes: 100, MemoryMaxBytes: 120, FPMActiveProcesses: ptr(4), FPMListenQueue: ptr(1)},
			{Bucket: b070, Pod: "app-1", Namespace: "demo", Node: "node-a", CPUMillicores: 50, MemoryBytes: 200, MemoryMaxBytes: 220, FPMActiveProcesses: ptr(6), FPMListenQueue: ptr(3)},
		},
		Routes:        []string{"api/slow", "api/users/{id}"},
		PodsAvailable: []string{"app-1", "collector-1"},
	}
}

func newTestServer(t *testing.T, reader store.Reader, now time.Time) *Server {
	t.Helper()
	s, err := New(reader, "dashboard-token", testLogger())
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return now }
	return s
}

func serve(t *testing.T, s *Server, method, target, token string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	req := httptest.NewRequest(method, target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON object: %v; body=%s", err, rec.Body.String())
	}
	return out
}

func approx(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.0006 {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

func obj(t *testing.T, v any, key string) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s is not an object: %T", key, v)
	}
	return m
}

func arr(t *testing.T, v any, key string) []any {
	t.Helper()
	a, ok := v.([]any)
	if !ok {
		t.Fatalf("%s is not an array: %T", key, v)
	}
	return a
}

func TestNewRejectsMissingDependencies(t *testing.T) {
	if _, err := New(nil, "token", nil); err == nil {
		t.Fatal("nil store accepted")
	}
	if _, err := New(&fakeReader{}, "   ", nil); err == nil {
		t.Fatal("empty API token accepted")
	}
}

func TestHealthAndReadinessNeedNoAuth(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 7, 30, 0, time.UTC)
	reader := &fakeReader{}
	s := newTestServer(t, reader, now)

	rec := serve(t, s, http.MethodGet, "/healthz", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d", rec.Code)
	}
	rec = serve(t, s, http.MethodGet, "/readyz", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("readyz status = %d", rec.Code)
	}

	reader.pingErr = errors.New("postgres down")
	rec = serve(t, s, http.MethodGet, "/readyz", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz with DB error = %d, want 503", rec.Code)
	}
}

func TestOverviewRequiresBearerToken(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 7, 30, 0, time.UTC)
	reader := &fakeReader{overview: fixtureOverview()}
	s := newTestServer(t, reader, now)

	for _, header := range []string{"", "Bearer wrong", "Basic dashboard-token", "dashboard-token"} {
		mux := http.NewServeMux()
		s.Register(mux)
		req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("header %q: status = %d, want 401", header, rec.Code)
		}
		if reader.calls != 0 {
			t.Fatalf("store was called for an unauthorized request")
		}
	}
	rec := serve(t, s, http.MethodGet, "/api/overview", "dashboard-token")
	if rec.Code != http.StatusOK {
		t.Fatalf("authorized status = %d, body=%s", rec.Code, rec.Body.String())
	}
}

func TestOverviewResponseMathAndShape(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 7, 30, 0, time.UTC)
	reader := &fakeReader{overview: fixtureOverview()}
	s := newTestServer(t, reader, now)

	rec := serve(t, s, http.MethodGet, "/api/overview?range=15m&window=1m&route=api%2Fusers%2F%7Bid%7D&pod=app-1", "dashboard-token")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content-type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("cache-control = %q, want no-store", cc)
	}

	wantFrom := time.Date(2026, 12, 27, 9, 52, 0, 0, time.UTC)
	wantTo := time.Date(2026, 12, 27, 10, 8, 0, 0, time.UTC)
	q := reader.lastQ
	if !q.From.Equal(wantFrom) || !q.To.Equal(wantTo) || q.WindowSeconds != 60 || q.Route != "api/users/{id}" || q.Pod != "app-1" || q.SampleLimit != 25 {
		t.Fatalf("store query = %+v", q)
	}

	body := decodeBody(t, rec)
	if body["range"] != "15m" || body["window"] != "1m" {
		t.Fatalf("range/window echoed wrong: %v/%v", body["range"], body["window"])
	}
	approx(t, "window_seconds", body["window_seconds"].(float64), 60)
	if len(arr(t, body["latency_bucket_bounds_ms"], "latency_bucket_bounds_ms")) != len(rollup.LatencyBoundsMS) {
		t.Fatalf("latency bounds length mismatch")
	}

	summary := obj(t, body["summary"], "summary")
	// 900 weighted requests over 90s since first bucket; error and DB ratios:
	approx(t, "summary.rps", summary["rps"].(float64), 10)
	approx(t, "summary.requests", summary["requests"].(float64), 900)
	approx(t, "summary.error_rate", summary["error_rate"].(float64), 0.033333)
	approx(t, "summary.avg_latency_ms", summary["avg_latency_ms"].(float64), 16.667)
	approx(t, "summary.db_time_share", summary["db_time_share"].(float64), 0.413333)
	approx(t, "summary.db_time_per_request_ms", summary["db_time_per_request_ms"].(float64), 6.889)
	lat := obj(t, summary["latency_ms"], "summary.latency_ms")
	approx(t, "summary.p50", lat["p50"].(float64), 15)
	approx(t, "summary.p95", lat["p95"].(float64), 15)
	approx(t, "summary.p99", lat["p99"].(float64), 500)

	series := arr(t, body["series"], "series")
	if len(series) != 2 {
		t.Fatalf("series length = %d, want 2", len(series))
	}
	p0 := obj(t, series[0], "series[0]")
	p1 := obj(t, series[1], "series[1]")
	if p0["t"] != "2026-12-27T10:06:00Z" || p1["t"] != "2026-12-27T10:07:00Z" {
		t.Fatalf("series timestamps = %v, %v", p0["t"], p1["t"])
	}
	// Both buckets ran at 10 RPS. The current partial minute (30s elapsed)
	// divides its 300 requests by 30, not by 60.
	approx(t, "series[0].rps", p0["rps"].(float64), 10)
	approx(t, "series[1].rps", p1["rps"].(float64), 10)
	approx(t, "series[1].error_rate", p1["error_rate"].(float64), 0.1)
	approx(t, "series[1].avg_latency_ms", p1["avg_latency_ms"].(float64), 30)
	approx(t, "series[1].db_time_share", p1["db_time_share"].(float64), 0.555556)
	lat1 := obj(t, p1["latency_ms"], "series[1].latency_ms")
	approx(t, "series[1].p50", lat1["p50"].(float64), 10)
	approx(t, "series[1].p95", lat1["p95"].(float64), 500)
	approx(t, "series[1].p99", lat1["p99"].(float64), 500)

	statuses := arr(t, body["statuses"], "statuses")
	if len(statuses) != 2 {
		t.Fatalf("statuses length = %d", len(statuses))
	}
	s200 := obj(t, statuses[0], "statuses[0]")
	s500 := obj(t, statuses[1], "statuses[1]")
	approx(t, "status 200 code", s200["code"].(float64), 200)
	if s200["class"] != "2xx" || s500["class"] != "5xx" {
		t.Fatalf("status classes = %v, %v", s200["class"], s500["class"])
	}
	approx(t, "status 200 rate", s200["rate"].(float64), 0.966667)
	approx(t, "status 500 rate", s500["rate"].(float64), 0.033333)

	statusSeries := arr(t, body["status_series"], "status_series")
	if len(statusSeries) != 2 {
		t.Fatalf("status_series length = %d", len(statusSeries))
	}
	ss0 := obj(t, statusSeries[0], "status_series[0]")
	ss1 := obj(t, statusSeries[1], "status_series[1]")
	approx(t, "status_series[0]['2xx']", ss0["2xx"].(float64), 600)
	approx(t, "status_series[1]['2xx']", ss1["2xx"].(float64), 270)
	approx(t, "status_series[1]['5xx']", ss1["5xx"].(float64), 30)
	approx(t, "status_series[1]['4xx']", ss1["4xx"].(float64), 0)

	sqlRows := arr(t, body["sql"], "sql")
	if len(sqlRows) != 1 {
		t.Fatalf("sql rows = %d, want 1", len(sqlRows))
	}
	sqlRow := obj(t, sqlRows[0], "sql[0]")
	if sqlRow["digest"] != "select * from users where id = ?" {
		t.Fatalf("digest = %v", sqlRow["digest"])
	}
	approx(t, "sql.avg_ms", sqlRow["avg_ms"].(float64), 2.5)
	approx(t, "sql.share", sqlRow["share"].(float64), 0.725806)
	approx(t, "sql.max_ms", sqlRow["max_ms"].(float64), 12.4)

	samples := arr(t, body["samples"], "samples")
	if len(samples) != 1 {
		t.Fatalf("samples = %d, want 1", len(samples))
	}
	sample := obj(t, samples[0], "samples[0]")
	if sample["kind"] != "slow_error" || sample["route"] != "api/slow" {
		t.Fatalf("sample = %v", sample)
	}
	details := obj(t, sample["details"], "samples[0].details")
	if len(arr(t, details["queries"], "details.queries")) != 1 {
		t.Fatalf("sample details lost: %v", details)
	}

	pods := arr(t, body["pods"], "pods")
	if len(pods) != 1 {
		t.Fatalf("pods = %d, want 1", len(pods))
	}
	pod := obj(t, pods[0], "pods[0]")
	if pod["pod"] != "app-1" || pod["namespace"] != "demo" || pod["node"] != "node-a" {
		t.Fatalf("pod tags wrong: %v", pod)
	}
	approx(t, "pod.cpu_millicores", pod["cpu_millicores"].(float64), 75)
	approx(t, "pod.cpu_latest_millicores", pod["cpu_latest_millicores"].(float64), 50)
	approx(t, "pod.cpu_max_millicores", pod["cpu_max_millicores"].(float64), 100)
	approx(t, "pod.memory_bytes", pod["memory_bytes"].(float64), 150)
	approx(t, "pod.memory_max_bytes", pod["memory_max_bytes"].(float64), 220)
	approx(t, "pod.fpm_active_processes", pod["fpm_active_processes"].(float64), 5)
	approx(t, "pod.fpm_listen_queue", pod["fpm_listen_queue"].(float64), 2)
	if len(arr(t, pod["series"], "pods[0].series")) != 2 {
		t.Fatalf("pod series length mismatch")
	}

	filters := obj(t, body["filters"], "filters")
	if len(arr(t, filters["routes"], "filters.routes")) != 2 || len(arr(t, filters["pods"], "filters.pods")) != 2 {
		t.Fatalf("filters wrong: %v", filters)
	}
}

func TestOverviewEmptyDataReturnsZeroesAndEmptyArrays(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 7, 30, 0, time.UTC)
	reader := &fakeReader{overview: &store.Overview{}}
	s := newTestServer(t, reader, now)
	rec := serve(t, s, http.MethodGet, "/api/overview?range=24h&window=1h", "dashboard-token")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	summary := obj(t, body["summary"], "summary")
	approx(t, "empty summary rps", summary["rps"].(float64), 0)
	approx(t, "empty summary p99", obj(t, summary["latency_ms"], "latency_ms")["p99"].(float64), 0)
	for _, key := range []string{"series", "statuses", "status_series", "sql", "samples", "pods"} {
		if got := arr(t, body[key], key); len(got) != 0 {
			t.Fatalf("%s = %v, want empty array", key, got)
		}
	}
	if q := reader.lastQ; q.WindowSeconds != 3600 {
		t.Fatalf("window seconds = %v, want 3600", q.WindowSeconds)
	}
}

func TestOverviewInvalidQueries(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 7, 30, 0, time.UTC)
	reader := &fakeReader{overview: &store.Overview{}}
	s := newTestServer(t, reader, now)
	longRoute := strings.Repeat("a", maxRouteFilterLen+1)
	cases := []string{
		"/api/overview?range=2h",
		"/api/overview?window=bogus",
		"/api/overview?range=15m&window=1h",
		"/api/overview?range=24h&window=1m",
		"/api/overview?route=" + longRoute,
		"/api/overview?pod=" + strings.Repeat("p", maxPodFilterLen+1),
		"/api/overview?route=a%0Ab",
	}
	for _, target := range cases {
		rec := serve(t, s, http.MethodGet, target, "dashboard-token")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400; body=%s", target, rec.Code, rec.Body.String())
		}
		if body := decodeBody(t, rec); body["error"] == "" {
			t.Fatalf("%s: missing error message", target)
		}
	}
	if reader.calls != 0 {
		t.Fatalf("store called %d times for invalid queries", reader.calls)
	}
}

func TestOverviewHidesInternalStoreErrors(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 7, 30, 0, time.UTC)
	reader := &fakeReader{err: errors.New("pq: password authentication failed for user secret")}
	s := newTestServer(t, reader, now)
	rec := serve(t, s, http.MethodGet, "/api/overview", "dashboard-token")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "password") || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("internal error leaked to client: %s", rec.Body.String())
	}
}

func TestParseQueryBoundariesAndDefaults(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 7, 30, 0, time.UTC)
	cases := []struct {
		target      string
		wantRange   string
		wantWindow  string
		wantSeconds float64
		wantFrom    time.Time
		wantTo      time.Time
	}{
		{"/api/overview", "15m", "1m", 60, time.Date(2026, 12, 27, 9, 52, 0, 0, time.UTC), time.Date(2026, 12, 27, 10, 8, 0, 0, time.UTC)},
		{"/api/overview?range=1h", "1h", "1m", 60, time.Date(2026, 12, 27, 9, 7, 0, 0, time.UTC), time.Date(2026, 12, 27, 10, 8, 0, 0, time.UTC)},
		{"/api/overview?range=6h&window=5m", "6h", "5m", 300, time.Date(2026, 12, 27, 4, 5, 0, 0, time.UTC), time.Date(2026, 12, 27, 10, 10, 0, 0, time.UTC)},
		{"/api/overview?range=24h&window=1h", "24h", "1h", 3600, time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC), time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)},
		{"/api/overview?range=1h&window=1h", "1h", "1h", 3600, time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC), time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)},
		{"/api/overview?range=15m&window=5m", "15m", "5m", 300, time.Date(2026, 12, 27, 10, 5, 0, 0, time.UTC).Add(-15 * time.Minute), time.Date(2026, 12, 27, 10, 10, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.target, nil)
		q, rangeLabel, windowLabel, err := parseQuery(req, now)
		if err != nil {
			t.Fatalf("%s: %v", tc.target, err)
		}
		if rangeLabel != tc.wantRange || windowLabel != tc.wantWindow || q.WindowSeconds != tc.wantSeconds {
			t.Fatalf("%s: labels/seconds = %s/%s/%v", tc.target, rangeLabel, windowLabel, q.WindowSeconds)
		}
		if !q.From.Equal(tc.wantFrom) || !q.To.Equal(tc.wantTo) {
			t.Fatalf("%s: from/to = %s/%s, want %s/%s", tc.target, q.From, q.To, tc.wantFrom, tc.wantTo)
		}
		if q.SampleLimit != defaultSampleRows {
			t.Fatalf("%s: sample limit = %d", tc.target, q.SampleLimit)
		}
	}
}
