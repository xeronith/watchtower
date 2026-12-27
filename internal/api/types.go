package api

import (
	"encoding/json"
	"math"
	"sort"
	"time"

	"watchtower/internal/rollup"
	"watchtower/internal/store"
)

type overviewResponse struct {
	GeneratedAt     string                 `json:"generated_at"`
	From            string                 `json:"from"`
	To              string                 `json:"to"`
	Range           string                 `json:"range"`
	Window          string                 `json:"window"`
	WindowSeconds   float64                `json:"window_seconds"`
	Summary         summaryResponse        `json:"summary"`
	Series          []seriesResponse       `json:"series"`
	Statuses        []statusResponse       `json:"statuses"`
	StatusSeries    []statusSeriesResponse `json:"status_series"`
	SQL             []sqlResponse          `json:"sql"`
	Samples         []sampleResponse       `json:"samples"`
	Pods            []podResponse          `json:"pods"`
	Filters         filtersResponse        `json:"filters"`
	LatencyBoundsMS []float64              `json:"latency_bucket_bounds_ms"`
}

type latencyResponse struct {
	P50 float64 `json:"p50"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
}

type summaryResponse struct {
	RPS                float64         `json:"rps"`
	Requests           float64         `json:"requests"`
	Errors             float64         `json:"errors"`
	ErrorRate          float64         `json:"error_rate"`
	AvgLatencyMS       float64         `json:"avg_latency_ms"`
	LatencyMaxMS       float64         `json:"latency_max_ms"`
	LatencyMS          latencyResponse `json:"latency_ms"`
	DBTimeShare        float64         `json:"db_time_share"`
	DBTimeMS           float64         `json:"db_time_ms"`
	DBQueryCount       float64         `json:"db_query_count"`
	DBTimePerRequestMS float64         `json:"db_time_per_request_ms"`
}

type seriesResponse struct {
	T            string          `json:"t"`
	Requests     float64         `json:"requests"`
	RPS          float64         `json:"rps"`
	Errors       float64         `json:"errors"`
	ErrorRate    float64         `json:"error_rate"`
	AvgLatencyMS float64         `json:"avg_latency_ms"`
	LatencyMS    latencyResponse `json:"latency_ms"`
	DBTimeShare  float64         `json:"db_time_share"`
}

type statusResponse struct {
	Code     int     `json:"code"`
	Class    string  `json:"class"`
	Requests float64 `json:"requests"`
	Rate     float64 `json:"rate"`
}

type statusSeriesResponse struct {
	T     string  `json:"t"`
	S2xx  float64 `json:"2xx"`
	S3xx  float64 `json:"3xx"`
	S4xx  float64 `json:"4xx"`
	S5xx  float64 `json:"5xx"`
	Other float64 `json:"other"`
}

type sqlResponse struct {
	Digest    string  `json:"digest"`
	Calls     float64 `json:"calls"`
	TotalMS   float64 `json:"total_ms"`
	AvgMS     float64 `json:"avg_ms"`
	MaxMS     float64 `json:"max_ms"`
	SlowCount float64 `json:"slow_count"`
	Share     float64 `json:"share"`
}

type sampleResponse struct {
	TS           string          `json:"ts"`
	Kind         string          `json:"kind"`
	Pod          string          `json:"pod"`
	Namespace    string          `json:"namespace"`
	Node         string          `json:"node"`
	Route        string          `json:"route"`
	RouteName    string          `json:"route_name"`
	Method       string          `json:"method"`
	Status       int             `json:"status"`
	DurationMS   float64         `json:"duration_ms"`
	MemoryBytes  int64           `json:"memory_bytes"`
	QueryCount   int             `json:"query_count"`
	QueryTotalMS float64         `json:"query_total_ms"`
	QueryMaxMS   float64         `json:"query_max_ms"`
	Weight       float64         `json:"weight"`
	Details      json.RawMessage `json:"details"`
}

type podPointResponse struct {
	T                  string   `json:"t"`
	CPUMillicores      float64  `json:"cpu_millicores"`
	MemoryBytes        float64  `json:"memory_bytes"`
	MemoryMaxBytes     float64  `json:"memory_max_bytes"`
	FPMActiveProcesses *float64 `json:"fpm_active_processes,omitempty"`
	FPMListenQueue     *float64 `json:"fpm_listen_queue,omitempty"`
}

type podResponse struct {
	Pod                 string             `json:"pod"`
	Namespace           string             `json:"namespace"`
	Node                string             `json:"node"`
	CPUMillicores       float64            `json:"cpu_millicores"`
	CPULatestMillicores float64            `json:"cpu_latest_millicores"`
	CPUMaxMillicores    float64            `json:"cpu_max_millicores"`
	MemoryBytes         float64            `json:"memory_bytes"`
	MemoryMaxBytes      float64            `json:"memory_max_bytes"`
	FPMActiveProcesses  *float64           `json:"fpm_active_processes,omitempty"`
	FPMListenQueue      *float64           `json:"fpm_listen_queue,omitempty"`
	Series              []podPointResponse `json:"series"`
}

type filtersResponse struct {
	Routes []string `json:"routes"`
	Pods   []string `json:"pods"`
}

// buildOverview converts storage rows into the single response consumed by the
// dashboard. It also applies the sampling-aware RPS rules documented in the
// README: the current partial window is divided by its elapsed seconds, and the
// summary divides by time since the first bucket with data rather than by the
// full lookback (so a freshly started demo reaches ~1000 RPS quickly).
func buildOverview(data *store.Overview, q store.Query, now time.Time, rangeLabel, windowLabel string) overviewResponse {
	now = now.UTC()
	from := q.From.UTC()
	to := q.To.UTC()
	window := time.Duration(q.WindowSeconds * float64(time.Second))

	bounds := make([]float64, len(rollup.LatencyBoundsMS))
	copy(bounds, rollup.LatencyBoundsMS[:])

	resp := overviewResponse{
		GeneratedAt:   now.Format(time.RFC3339Nano),
		From:          from.Format(time.RFC3339),
		To:            to.Format(time.RFC3339),
		Range:         rangeLabel,
		Window:        windowLabel,
		WindowSeconds: q.WindowSeconds,
		Series:        make([]seriesResponse, 0, len(data.Series)),
		Statuses:      make([]statusResponse, 0, len(data.Statuses)),
		StatusSeries:  make([]statusSeriesResponse, 0, len(data.Series)),
		SQL:           make([]sqlResponse, 0, len(data.SQL)),
		Samples:       make([]sampleResponse, 0, len(data.Samples)),
		Pods:          make([]podResponse, 0),
		Filters: filtersResponse{
			Routes: nonNilStrings(data.Routes),
			Pods:   nonNilStrings(data.PodsAvailable),
		},
		LatencyBoundsMS: bounds,
	}

	summaryStart := from
	if len(data.Series) > 0 && data.Series[0].Bucket.UTC().After(summaryStart) {
		summaryStart = data.Series[0].Bucket.UTC()
	}
	summaryEnd := now
	if summaryEnd.After(to) {
		summaryEnd = to
	}
	elapsed := summaryEnd.Sub(summaryStart).Seconds()
	if elapsed < 1 {
		elapsed = 1
	}
	summaryRPS := data.Summary.Requests / elapsed
	resp.Summary = summaryResponse{
		RPS:          round(summaryRPS, 2),
		Requests:     round(data.Summary.Requests, 2),
		Errors:       round(data.Summary.Errors, 2),
		ErrorRate:    round(ratio(data.Summary.Errors, data.Summary.Requests), 6),
		AvgLatencyMS: round(ratio(data.Summary.DurationSumMS, data.Summary.Requests), 3),
		LatencyMaxMS: round(data.Summary.LatencyMaxMS, 3),
		LatencyMS: latencyResponse{
			P50: round(rollup.Percentile(data.Summary.Latency, 0.50, data.Summary.LatencyMaxMS), 3),
			P95: round(rollup.Percentile(data.Summary.Latency, 0.95, data.Summary.LatencyMaxMS), 3),
			P99: round(rollup.Percentile(data.Summary.Latency, 0.99, data.Summary.LatencyMaxMS), 3),
		},
		DBTimeShare:        round(dbShare(data.Summary.DBTimeMS, data.Summary.DurationSumMS), 6),
		DBTimeMS:           round(data.Summary.DBTimeMS, 3),
		DBQueryCount:       round(data.Summary.DBQueryCount, 2),
		DBTimePerRequestMS: round(ratio(data.Summary.DBTimeMS, data.Summary.Requests), 3),
	}

	statusClasses := make(map[int64]map[string]float64, len(data.Series))
	for _, row := range data.StatusSeries {
		key := row.Bucket.UTC().UnixNano()
		if statusClasses[key] == nil {
			statusClasses[key] = make(map[string]float64)
		}
		statusClasses[key][row.Class] += row.Requests
	}

	for _, row := range data.Series {
		bucket := row.Bucket.UTC()
		bucketSeconds := q.WindowSeconds
		bucketEnd := bucket.Add(window)
		if now.After(bucket) && now.Before(bucketEnd) {
			if e := now.Sub(bucket).Seconds(); e >= 1 {
				bucketSeconds = e
			}
		}
		classes := statusClasses[bucket.UnixNano()]
		ss := statusSeriesResponse{T: bucket.Format(time.RFC3339)}
		if classes != nil {
			ss.S2xx = round(classes["2xx"], 2)
			ss.S3xx = round(classes["3xx"], 2)
			ss.S4xx = round(classes["4xx"], 2)
			ss.S5xx = round(classes["5xx"], 2)
			ss.Other = round(classes["other"], 2)
		}
		resp.StatusSeries = append(resp.StatusSeries, ss)
		resp.Series = append(resp.Series, seriesResponse{
			T:            bucket.Format(time.RFC3339),
			Requests:     round(row.Requests, 2),
			RPS:          round(row.Requests/bucketSeconds, 2),
			Errors:       round(row.Errors, 2),
			ErrorRate:    round(ratio(row.Errors, row.Requests), 6),
			AvgLatencyMS: round(ratio(row.DurationSumMS, row.Requests), 3),
			LatencyMS: latencyResponse{
				P50: round(rollup.Percentile(row.Latency, 0.50, row.LatencyMaxMS), 3),
				P95: round(rollup.Percentile(row.Latency, 0.95, row.LatencyMaxMS), 3),
				P99: round(rollup.Percentile(row.Latency, 0.99, row.LatencyMaxMS), 3),
			},
			DBTimeShare: round(dbShare(row.DBTimeMS, row.DurationSumMS), 6),
		})
	}

	for _, s := range data.Statuses {
		resp.Statuses = append(resp.Statuses, statusResponse{
			Code:     s.Status,
			Class:    statusClass(s.Status),
			Requests: round(s.Requests, 2),
			Rate:     round(ratio(s.Requests, data.Summary.Requests), 6),
		})
	}

	totalDBTime := data.Summary.DBTimeMS
	for _, s := range data.SQL {
		resp.SQL = append(resp.SQL, sqlResponse{
			Digest:    s.Digest,
			Calls:     round(s.Calls, 2),
			TotalMS:   round(s.TotalMS, 3),
			AvgMS:     round(ratio(s.TotalMS, s.Calls), 3),
			MaxMS:     round(s.MaxMS, 3),
			SlowCount: round(s.SlowCount, 2),
			Share:     round(ratio(s.TotalMS, totalDBTime), 6),
		})
	}

	for _, s := range data.Samples {
		details := s.Details
		if len(details) == 0 || !json.Valid(details) {
			details = json.RawMessage("{}")
		}
		resp.Samples = append(resp.Samples, sampleResponse{
			TS:           s.TS.UTC().Format(time.RFC3339Nano),
			Kind:         s.Kind,
			Pod:          s.Pod,
			Namespace:    s.Namespace,
			Node:         s.Node,
			Route:        s.Route,
			RouteName:    s.RouteName,
			Method:       s.Method,
			Status:       s.Status,
			DurationMS:   round(s.DurationMS, 3),
			MemoryBytes:  s.MemoryBytes,
			QueryCount:   s.QueryCount,
			QueryTotalMS: round(s.QueryTotalMS, 3),
			QueryMaxMS:   round(s.QueryMaxMS, 3),
			Weight:       round(s.Weight, 6),
			Details:      details,
		})
	}

	resp.Pods = buildPods(data.Pods)
	return resp
}

func buildPods(rows []store.PodSeriesRow) []podResponse {
	type acc struct {
		resp        podResponse
		cpuSum      float64
		memSum      float64
		points      int
		activeSum   float64
		activeCount int
		queueSum    float64
		queueCount  int
	}
	byPod := make(map[string]*acc)
	for _, row := range rows {
		a := byPod[row.Pod]
		if a == nil {
			a = &acc{resp: podResponse{Pod: row.Pod, Namespace: row.Namespace, Node: row.Node, Series: make([]podPointResponse, 0)}}
			byPod[row.Pod] = a
		}
		if row.Namespace != "" {
			a.resp.Namespace = row.Namespace
		}
		if row.Node != "" {
			a.resp.Node = row.Node
		}
		point := podPointResponse{
			T:              row.Bucket.UTC().Format(time.RFC3339),
			CPUMillicores:  round(row.CPUMillicores, 3),
			MemoryBytes:    round(row.MemoryBytes, 0),
			MemoryMaxBytes: round(row.MemoryMaxBytes, 0),
		}
		if row.FPMActiveProcesses != nil {
			v := round(*row.FPMActiveProcesses, 3)
			point.FPMActiveProcesses = &v
			a.activeSum += *row.FPMActiveProcesses
			a.activeCount++
		}
		if row.FPMListenQueue != nil {
			v := round(*row.FPMListenQueue, 3)
			point.FPMListenQueue = &v
			a.queueSum += *row.FPMListenQueue
			a.queueCount++
		}
		a.resp.Series = append(a.resp.Series, point)
		a.cpuSum += row.CPUMillicores
		a.memSum += row.MemoryBytes
		a.points++
		if row.CPUMillicores > a.resp.CPUMaxMillicores {
			a.resp.CPUMaxMillicores = row.CPUMillicores
		}
		if row.MemoryMaxBytes > a.resp.MemoryMaxBytes {
			a.resp.MemoryMaxBytes = row.MemoryMaxBytes
		}
		a.resp.CPULatestMillicores = row.CPUMillicores
	}
	pods := make([]podResponse, 0, len(byPod))
	for _, a := range byPod {
		if a.points > 0 {
			a.resp.CPUMillicores = a.cpuSum / float64(a.points)
			a.resp.MemoryBytes = a.memSum / float64(a.points)
		}
		if a.activeCount > 0 {
			v := a.activeSum / float64(a.activeCount)
			a.resp.FPMActiveProcesses = &v
		}
		if a.queueCount > 0 {
			v := a.queueSum / float64(a.queueCount)
			a.resp.FPMListenQueue = &v
		}
		a.resp.CPUMillicores = round(a.resp.CPUMillicores, 3)
		a.resp.CPULatestMillicores = round(a.resp.CPULatestMillicores, 3)
		a.resp.CPUMaxMillicores = round(a.resp.CPUMaxMillicores, 3)
		a.resp.MemoryBytes = round(a.resp.MemoryBytes, 0)
		a.resp.MemoryMaxBytes = round(a.resp.MemoryMaxBytes, 0)
		if a.resp.FPMActiveProcesses != nil {
			v := round(*a.resp.FPMActiveProcesses, 3)
			a.resp.FPMActiveProcesses = &v
		}
		if a.resp.FPMListenQueue != nil {
			v := round(*a.resp.FPMListenQueue, 3)
			a.resp.FPMListenQueue = &v
		}
		pods = append(pods, a.resp)
	}
	sort.Slice(pods, func(i, j int) bool { return pods[i].Pod < pods[j].Pod })
	return pods
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func statusClass(status int) string {
	switch {
	case status >= 100 && status <= 599:
		return string(rune('0'+status/100)) + "xx"
	default:
		return "other"
	}
}

func ratio(numerator, denominator float64) float64 {
	if denominator <= 0 || math.IsNaN(numerator) || math.IsNaN(denominator) || math.IsInf(numerator, 0) || math.IsInf(denominator, 0) {
		return 0
	}
	return numerator / denominator
}

func dbShare(dbTimeMS, durationSumMS float64) float64 {
	share := ratio(dbTimeMS, durationSumMS)
	if share < 0 {
		return 0
	}
	if share > 1 {
		return 1
	}
	return share
}

func round(v float64, places int) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	factor := math.Pow10(places)
	return math.Round(v*factor) / factor
}
