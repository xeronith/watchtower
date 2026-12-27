package rollup

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"watchtower/internal/model"
)

func mustPacket(t *testing.T, p model.Packet) *model.Packet {
	t.Helper()
	if err := model.ValidateAndNormalize(&p); err != nil {
		t.Fatalf("invalid test packet: %v", err)
	}
	return &p
}

func basePacket() model.Packet {
	return model.Packet{
		V:            1,
		Pod:          "app-1",
		Namespace:    "demo",
		Node:         "node-a",
		TS:           time.Date(2026, 12, 27, 10, 0, 10, 0, time.UTC).UnixMilli(),
		Method:       "GET",
		Route:        "api/users/{id}",
		Status:       200,
		DurationMS:   12,
		MemoryBytes:  2 << 20,
		Weight:       20,
		QueryCount:   2,
		QueryTotalMS: 5,
		QueryMaxMS:   3,
	}
}

func TestBatchWeightedRollupAndHistogram(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 40, 0, time.UTC)
	batch := NewBatch()

	normal := basePacket()
	batch.Add(mustPacket(t, normal), now)

	fast := basePacket()
	fast.DurationMS = 3
	fast.QueryCount = 0
	fast.QueryTotalMS = 0
	fast.QueryMaxMS = 0
	fast.TS = now.Add(2 * time.Second).UnixMilli()
	batch.Add(mustPacket(t, fast), now)

	errPkt := basePacket()
	errPkt.Status = 500
	errPkt.DurationMS = 800
	errPkt.Weight = 1
	errPkt.Error = true
	errPkt.QueryCount = 0
	errPkt.QueryTotalMS = 0
	errPkt.QueryMaxMS = 0
	batch.Add(mustPacket(t, errPkt), now)

	if len(batch.Rollups) != 2 {
		t.Fatalf("rollup rows = %d, want 2 (2xx and 5xx)", len(batch.Rollups))
	}
	okKey := RollupKey{Bucket: time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC), Pod: "app-1", Route: "api/users/{id}", Method: "GET", Status: 200}
	ok := batch.Rollups[okKey]
	if ok == nil {
		t.Fatalf("missing 200 rollup, keys: %+v", batch.Rollups)
	}
	// 20 + 20 weighted normal requests. 12ms falls in the <=15ms bucket,
	// 3ms in the <=3ms bucket.
	if ok.Requests != 40 || ok.ErrorCount != 0 {
		t.Fatalf("requests=%v errors=%v, want 40 and 0", ok.Requests, ok.ErrorCount)
	}
	if len(ok.Latency) != 26 {
		t.Fatalf("histogram len = %d, want 26", len(ok.Latency))
	}
	if ok.Latency[latencyBucket(15)] != 20 || ok.Latency[latencyBucket(3)] != 20 {
		t.Fatalf("histogram buckets not weighted as expected: %v", ok.Latency)
	}
	if ok.DurationSumMS != 12*20+3*20 {
		t.Fatalf("duration sum = %v, want 300", ok.DurationSumMS)
	}
	if ok.LatencyMaxMS != 12 {
		t.Fatalf("latency max = %v, want 12", ok.LatencyMaxMS)
	}
	if ok.DBQueryCount != 40 || ok.DBTimeMS != 100 {
		t.Fatalf("db count=%v db time=%v, want 40 and 100", ok.DBQueryCount, ok.DBTimeMS)
	}

	errRow := batch.Rollups[RollupKey{Bucket: okKey.Bucket, Pod: "app-1", Route: "api/users/{id}", Method: "GET", Status: 500}]
	if errRow == nil || errRow.Requests != 1 || errRow.ErrorCount != 1 {
		t.Fatalf("5xx row wrong: %+v", errRow)
	}
	if errRow.Latency[latencyBucket(800)] != 1 || errRow.LatencyMaxMS != 800 {
		t.Fatalf("800ms histogram wrong: %v max=%v", errRow.Latency, errRow.LatencyMaxMS)
	}
}

func TestBatchSQLDigestsAndSamples(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 40, 0, time.UTC)
	batch := NewBatch()
	sqlDigest := "select * from users where email = ?"

	p := basePacket()
	p.Weight = 20
	p.QueryCount = 3
	p.QueryTotalMS = 6
	p.QueryMaxMS = 4
	p.Digests = []model.Digest{{SQL: sqlDigest, Count: 3, TotalMS: 6, MaxMS: 4}}
	p.SlowQueries = []model.SlowQuery{{SQL: sqlDigest, MS: 120}}
	p.SlowRequest = true
	batch.Add(mustPacket(t, p), now)

	p2 := basePacket()
	p2.Status = 500
	p2.Error = true
	p2.Weight = 1
	p2.QueryCount = 1
	p2.QueryTotalMS = 5
	p2.QueryMaxMS = 5
	p2.Digests = []model.Digest{{SQL: sqlDigest, Count: 1, TotalMS: 5, MaxMS: 5}}
	p2.SlowQueries = nil
	p2.SlowRequest = false
	batch.Add(mustPacket(t, p2), now)

	key := SQLKey{Bucket: time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC), Pod: "app-1", Route: "api/users/{id}", Digest: sqlDigest}
	row := batch.SQL[key]
	if row == nil {
		t.Fatalf("missing SQL digest row, keys: %+v", batch.SQL)
	}
	// Counts and timings are weighted; max and slow observations are not.
	if row.Calls != 61 || row.TotalMS != 125 || row.MaxMS != 5 || row.SlowCount != 1 {
		t.Fatalf("SQL row = %+v, want calls=61 total=125 max=5 slow=1", row)
	}

	if len(batch.Samples) != 2 {
		t.Fatalf("samples = %d, want 2 (slow + error)", len(batch.Samples))
	}
	slow, errSample := batch.Samples[0], batch.Samples[1]
	if slow.Kind != KindSlow || errSample.Kind != KindError {
		t.Fatalf("sample kinds = %q, %q", slow.Kind, errSample.Kind)
	}
	if errSample.Status != 500 || errSample.Weight != 1 || errSample.DurationMS != 12 {
		t.Fatalf("error sample wrong: %+v", errSample)
	}
	var details sampleDetails
	if err := json.Unmarshal(slow.Details, &details); err != nil {
		t.Fatalf("details are not valid JSON: %v", err)
	}
	if len(details.Queries) != 1 || details.Queries[0].SQL != sqlDigest || len(details.SlowQueries) != 1 {
		t.Fatalf("details wrong: %+v", details)
	}
	if strings.Contains(string(slow.Details), "@") {
		t.Fatalf("sample details unexpectedly contain a literal: %s", slow.Details)
	}
}

func TestBatchSampleKindsAndNoSampleForNormalRequests(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 40, 0, time.UTC)
	cases := []struct {
		name string
		edit func(*model.Packet)
		want string
	}{
		{"normal", func(p *model.Packet) {}, ""},
		{"4xx is not an error sample", func(p *model.Packet) { p.Status = 404 }, ""},
		{"5xx", func(p *model.Packet) { p.Status = 503 }, KindError},
		{"exception flag with 200", func(p *model.Packet) { p.Error = true }, KindError},
		{"slow flag", func(p *model.Packet) { p.SlowRequest = true }, KindSlow},
		{"slow query implies slow", func(p *model.Packet) { p.SlowQueries = []model.SlowQuery{{SQL: "select 1", MS: 250}} }, KindSlow},
		{"both", func(p *model.Packet) { p.Status = 500; p.SlowRequest = true }, KindSlowError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBatch()
			p := basePacket()
			tc.edit(&p)
			b.Add(mustPacket(t, p), now)
			if tc.want == "" {
				if len(b.Samples) != 0 {
					t.Fatalf("unexpected sample: %+v", b.Samples)
				}
				return
			}
			if len(b.Samples) != 1 || b.Samples[0].Kind != tc.want {
				t.Fatalf("samples = %+v, want kind %q", b.Samples, tc.want)
			}
		})
	}
}

func TestBatchClampsSkewedTimestamps(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 40, 0, time.UTC)
	cases := []struct {
		name   string
		offset time.Duration
		want   time.Time
	}{
		{"within skew uses packet time", 30 * time.Second, time.Date(2026, 12, 27, 10, 1, 0, 0, time.UTC)},
		{"too old uses receive time", -10 * time.Minute, now.Truncate(time.Minute)},
		{"too new uses receive time", 10 * time.Minute, now.Truncate(time.Minute)},
		{"missing timestamp uses receive time", 0, now.Truncate(time.Minute)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := basePacket()
			if tc.name == "missing timestamp uses receive time" {
				p.TS = 0
			} else {
				p.TS = now.Add(tc.offset).UnixMilli()
			}
			b := NewBatch()
			b.Add(mustPacket(t, p), now)
			for key := range b.Rollups {
				if !key.Bucket.Equal(tc.want) {
					t.Fatalf("bucket = %s, want %s", key.Bucket, tc.want)
				}
			}
		})
	}
}

func TestBatchDefensiveWeightAndNegativeDuration(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	b := NewBatch()
	// Bypass validation on purpose: Add itself must still fail open safely.
	b.Add(&model.Packet{V: 1, Pod: "p", Route: "r", Method: "GET", Status: 200, DurationMS: -5, Weight: math.NaN()}, now)
	if len(b.Rollups) != 1 {
		t.Fatalf("rollups = %d", len(b.Rollups))
	}
	for _, row := range b.Rollups {
		if row.Requests != 1 || row.Latency[0] != 1 || row.LatencyMaxMS != 0 {
			t.Fatalf("defensive row wrong: %+v", row)
		}
	}
}

func TestPercentileHistogramApproximation(t *testing.T) {
	hist := make([]float64, LatencyBuckets)
	hist[latencyBucket(10)] = 90   // <=10ms
	hist[latencyBucket(100)] = 9   // <=100ms
	hist[latencyBucket(45000)] = 1 // overflow (>30000ms)
	cases := []struct {
		p    float64
		want float64
	}{
		{0.50, 10},
		{0.90, 10},
		{0.95, 100},
		{0.995, 45000},
	}
	for _, tc := range cases {
		if got := Percentile(hist, tc.p, 45000); got != tc.want {
			t.Fatalf("p%.2f = %v, want %v", tc.p, got, tc.want)
		}
	}
	if got := Percentile(make([]float64, LatencyBuckets), 0.99, 0); got != 0 {
		t.Fatalf("empty histogram = %v, want 0", got)
	}
	overflowOnly := make([]float64, LatencyBuckets)
	overflowOnly[LatencyBuckets-1] = 3
	if got := Percentile(overflowOnly, 0.99, 42000); got != 42000 {
		t.Fatalf("overflow-only p99 = %v, want maxObserved 42000", got)
	}
	if got := Percentile(hist, 1.5, 45000); got != 45000 {
		t.Fatalf("p>1 should clamp to p100 = %v", got)
	}
}

func TestLatencyBucketBoundaries(t *testing.T) {
	if LatencyBuckets != 26 || len(LatencyBoundsMS) != 25 {
		t.Fatalf("bucket constants drifted: buckets=%d bounds=%d", LatencyBuckets, len(LatencyBoundsMS))
	}
	cases := []struct {
		ms   float64
		want int
	}{
		{0, 0},
		{1, 0},
		{1.01, 1},
		{250, 15}, // bounds[15] == 300
		{30000, 24},
		{30000.01, 25},
	}
	for _, tc := range cases {
		if got := latencyBucket(tc.ms); got != tc.want {
			t.Fatalf("latencyBucket(%v) = %d, want %d", tc.ms, got, tc.want)
		}
	}
}
