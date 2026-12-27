// Package rollup turns sampled request packets into minute rollups, SQL digest
// rollups and slow/error samples, and implements the histogram percentile
// approximation used by the API.
package rollup

import (
	"encoding/json"
	"math"
	"sort"
	"time"

	"watchtower/internal/model"
)

// LatencyBoundsMS are the upper bounds of latency histogram buckets. Values
// above the last bound land in the overflow bucket.
var LatencyBoundsMS = [...]float64{
	1, 2, 3, 5, 7.5, 10, 15, 20, 30, 40, 50, 75,
	100, 150, 200, 300, 500, 750, 1000, 1500, 2000, 3000, 5000, 10000, 30000,
}

// LatencyBuckets is len(LatencyBoundsMS) finite buckets plus one overflow.
const LatencyBuckets = len(LatencyBoundsMS) + 1

const (
	KindError     = "error"
	KindSlow      = "slow"
	KindSlowError = "slow_error"
)

type RollupKey struct {
	Bucket time.Time
	Pod    string
	Route  string
	Method string
	Status int
}

type RollupRow struct {
	Requests      float64
	ErrorCount    float64
	DurationSumMS float64
	Latency       []float64
	LatencyMaxMS  float64
	DBQueryCount  float64
	DBTimeMS      float64
}

type SQLKey struct {
	Bucket time.Time
	Pod    string
	Route  string
	Digest string
}

type SQLRow struct {
	Calls     float64
	TotalMS   float64
	MaxMS     float64
	SlowCount int64
}

type Sample struct {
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
	Details      []byte
}

type sampleDetails struct {
	Queries     []model.Digest    `json:"queries,omitempty"`
	SlowQueries []model.SlowQuery `json:"slow_queries,omitempty"`
	Truncated   bool              `json:"truncated,omitempty"`
}

// Batch is the unit handed to storage for one flush. Add only accepts packets
// that already passed model.ValidateAndNormalize.
type Batch struct {
	Rollups map[RollupKey]*RollupRow
	SQL     map[SQLKey]*SQLRow
	Samples []Sample
}

func NewBatch() *Batch {
	return &Batch{
		Rollups: make(map[RollupKey]*RollupRow),
		SQL:     make(map[SQLKey]*SQLRow),
	}
}

func (b *Batch) Empty() bool {
	return len(b.Rollups) == 0 && len(b.SQL) == 0 && len(b.Samples) == 0
}

// Add folds one sampled request into the batch. Times far outside receivedAt
// are clamped to receivedAt so a skewed pod clock cannot create far-future or
// far-past partitions.
func (b *Batch) Add(p *model.Packet, receivedAt time.Time) {
	if p == nil {
		return
	}
	now := receivedAt.UTC()
	ts := time.UnixMilli(p.TS).UTC()
	if p.TS <= 0 || ts.Before(now.Add(-model.MaxClockSkew)) || ts.After(now.Add(model.MaxClockSkew)) {
		ts = now
	}
	bucket := ts.Truncate(time.Minute)

	weight := p.Weight
	if math.IsNaN(weight) || math.IsInf(weight, 0) || weight < 1 {
		weight = 1
	}
	if weight > 1_000_000 {
		weight = 1_000_000
	}

	isError := p.Error || p.Status >= 500
	isSlow := p.SlowRequest || len(p.SlowQueries) > 0

	rk := RollupKey{Bucket: bucket, Pod: p.Pod, Route: p.Route, Method: p.Method, Status: p.Status}
	row := b.Rollups[rk]
	if row == nil {
		row = &RollupRow{Latency: make([]float64, LatencyBuckets)}
		b.Rollups[rk] = row
	}
	row.Requests += weight
	if isError {
		row.ErrorCount += weight
	}
	row.DurationSumMS += p.DurationMS * weight
	row.Latency[latencyBucket(p.DurationMS)] += weight
	if p.DurationMS > row.LatencyMaxMS {
		row.LatencyMaxMS = p.DurationMS
	}
	row.DBQueryCount += float64(p.QueryCount) * weight
	row.DBTimeMS += p.QueryTotalMS * weight

	slowPerDigest := make(map[string]int, len(p.SlowQueries))
	for _, sq := range p.SlowQueries {
		slowPerDigest[sq.SQL]++
	}
	for _, d := range p.Digests {
		if d.SQL == "" || d.Count <= 0 {
			continue
		}
		sk := SQLKey{Bucket: bucket, Pod: p.Pod, Route: p.Route, Digest: d.SQL}
		digestRow := b.SQL[sk]
		if digestRow == nil {
			digestRow = &SQLRow{}
			b.SQL[sk] = digestRow
		}
		digestRow.Calls += float64(d.Count) * weight
		digestRow.TotalMS += d.TotalMS * weight
		if d.MaxMS > digestRow.MaxMS {
			digestRow.MaxMS = d.MaxMS
		}
		digestRow.SlowCount += int64(slowPerDigest[d.SQL])
	}

	if isError || isSlow {
		kind := KindSlow
		switch {
		case isError && isSlow:
			kind = KindSlowError
		case isError:
			kind = KindError
		}
		details, err := json.Marshal(sampleDetails{
			Queries:     p.Digests,
			SlowQueries: p.SlowQueries,
			Truncated:   p.Truncated,
		})
		if err != nil {
			details = []byte("{}")
		}
		b.Samples = append(b.Samples, Sample{
			TS:           ts,
			Kind:         kind,
			Pod:          p.Pod,
			Namespace:    p.Namespace,
			Node:         p.Node,
			Route:        p.Route,
			RouteName:    p.RouteName,
			Method:       p.Method,
			Status:       p.Status,
			DurationMS:   p.DurationMS,
			MemoryBytes:  p.MemoryBytes,
			QueryCount:   p.QueryCount,
			QueryTotalMS: p.QueryTotalMS,
			QueryMaxMS:   p.QueryMaxMS,
			Weight:       weight,
			Details:      details,
		})
	}
}

func latencyBucket(ms float64) int {
	if math.IsNaN(ms) || ms <= 0 {
		return 0
	}
	return sort.SearchFloat64s(LatencyBoundsMS[:], ms)
}

// Percentile returns a histogram upper-bound estimate. p99 of 80ms therefore
// means "the 99th percentile lies in the bucket whose upper bound is 80ms or
// lower", not an exact interpolated percentile. The overflow bucket falls back
// to maxObserved.
func Percentile(hist []float64, p float64, maxObserved float64) float64 {
	total := 0.0
	for i := 0; i < len(hist) && i < LatencyBuckets; i++ {
		if hist[i] > 0 {
			total += hist[i]
		}
	}
	if total <= 0 {
		return 0
	}
	if p <= 0 {
		return LatencyBoundsMS[0]
	}
	if p > 1 {
		p = 1
	}
	target := p * total
	cum := 0.0
	for i, bound := range LatencyBoundsMS {
		if i < len(hist) && hist[i] > 0 {
			cum += hist[i]
		}
		if cum >= target {
			return bound
		}
	}
	if maxObserved > LatencyBoundsMS[len(LatencyBoundsMS)-1] {
		return maxObserved
	}
	return LatencyBoundsMS[len(LatencyBoundsMS)-1]
}
