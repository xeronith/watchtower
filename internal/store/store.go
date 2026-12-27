// Package store contains the Postgres storage adapter, migrations runner and
// partition maintenance for the collector.
package store

import (
	"context"
	"encoding/json"
	"time"
)

// Query is a validated overview request. WindowSeconds is always one of 60,
// 300 or 3600 in the HTTP API; keeping it numeric avoids driver-specific
// interval encoding.
type Query struct {
	From          time.Time
	To            time.Time
	WindowSeconds float64
	Route         string
	Pod           string
	SampleLimit   int
}

// Reader is the read side used by the HTTP API. *Postgres implements it.
type Reader interface {
	Overview(ctx context.Context, q Query) (*Overview, error)
	Ping(ctx context.Context) error
}

type Summary struct {
	Requests      float64
	Errors        float64
	DurationSumMS float64
	LatencyMaxMS  float64
	Latency       []float64
	DBQueryCount  float64
	DBTimeMS      float64
}

type SeriesRow struct {
	Bucket        time.Time
	Requests      float64
	Errors        float64
	DurationSumMS float64
	LatencyMaxMS  float64
	Latency       []float64
	DBQueryCount  float64
	DBTimeMS      float64
}

type StatusCount struct {
	Status   int
	Requests float64
}

type StatusClassRow struct {
	Bucket   time.Time
	Class    string
	Requests float64
}

type SQLStat struct {
	Digest    string
	Calls     float64
	TotalMS   float64
	MaxMS     float64
	SlowCount float64
}

type SampleRow struct {
	TS           time.Time
	Kind         string
	Pod          string
	Namespace    string
	Node         string
	Route        string
	RouteName    string
	Method       string
	Status       int
	DurationMS   float64
	MemoryBytes  int64
	QueryCount   int
	QueryTotalMS float64
	QueryMaxMS   float64
	Weight       float64
	Details      json.RawMessage
}

type PodSeriesRow struct {
	Bucket             time.Time
	Pod                string
	Namespace          string
	Node               string
	CPUMillicores      float64
	MemoryBytes        float64
	MemoryMaxBytes     float64
	FPMActiveProcesses *float64
	FPMListenQueue     *float64
}

type Overview struct {
	Summary       Summary
	Series        []SeriesRow
	Statuses      []StatusCount
	StatusSeries  []StatusClassRow
	SQL           []SQLStat
	Samples       []SampleRow
	Pods          []PodSeriesRow
	Routes        []string
	PodsAvailable []string
}
