package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"watchtower/internal/model"
	"watchtower/internal/rollup"
	"watchtower/migrations"
)

// TestPostgresIntegration exercises migrations, partitions, additive upserts and
// every Overview query against a real Postgres. It is skipped unless an explicit
// disposable test database URL is supplied, so ordinary `go test ./...` stays
// local and side-effect free:
//
//	WATCHTOWER_TEST_DATABASE_URL=postgres://... go test ./internal/store -run Integration -v
func TestPostgresIntegration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("WATCHTOWER_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("set WATCHTOWER_TEST_DATABASE_URL to run the Postgres integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if err := Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if err := Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("second Migrate should be a no-op: %v", err)
	}

	now := time.Now().UTC()
	if err := EnsurePartitions(ctx, pool, now); err != nil {
		t.Fatalf("EnsurePartitions: %v", err)
	}

	suffix := fmt.Sprintf("%d", now.UnixNano())
	pod := "it-pod-" + suffix
	routeA := "it/users/{id}/" + suffix
	routeB := "it/slow/" + suffix
	digest := "select * from users where email = ? /* " + suffix + " */"
	cleanup := func() {
		for _, table := range []string{"request_rollups", "sql_rollups", "request_samples", "pod_metrics"} {
			_, _ = pool.Exec(context.Background(), "DELETE FROM "+table+" WHERE pod = $1", pod)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	st := NewPostgres(pool)
	received := now

	// Batch 1: one slow 200 with weight 20 and two digest observations.
	slow := model.Packet{
		V: 1, Pod: pod, Namespace: "it", Node: "node-it", TS: received.UnixMilli(),
		Method: "GET", Route: routeA, RouteName: "it.users.show", Status: 200,
		DurationMS: 12, MemoryBytes: 2 << 20, Weight: 20, SlowRequest: true,
		QueryCount: 2, QueryTotalMS: 5, QueryMaxMS: 3,
		Digests:     []model.Digest{{SQL: digest, Count: 2, TotalMS: 5, MaxMS: 3}},
		SlowQueries: []model.SlowQuery{{SQL: digest, MS: 120}},
	}
	if err := model.ValidateAndNormalize(&slow); err != nil {
		t.Fatal(err)
	}
	batch1 := rollup.NewBatch()
	batch1.Add(&slow, received)
	if err := st.ApplyBatch(ctx, batch1); err != nil {
		t.Fatalf("ApplyBatch batch1: %v", err)
	}

	// Batch 2 adds another 200 (weight 5, no queries) to the same rollup key,
	// which must sum additively, plus a 500 error sample on another route.
	normal := model.Packet{
		V: 1, Pod: pod, Namespace: "it", Node: "node-it", TS: received.UnixMilli(),
		Method: "GET", Route: routeA, Status: 200, DurationMS: 3, Weight: 5,
	}
	if err := model.ValidateAndNormalize(&normal); err != nil {
		t.Fatal(err)
	}
	failed := model.Packet{
		V: 1, Pod: pod, Namespace: "it", Node: "node-it", TS: received.UnixMilli(),
		Method: "POST", Route: routeB, Status: 500, Error: true, DurationMS: 800, Weight: 1,
		QueryCount: 1, QueryTotalMS: 5, QueryMaxMS: 5,
		Digests: []model.Digest{{SQL: digest, Count: 1, TotalMS: 5, MaxMS: 5}},
	}
	if err := model.ValidateAndNormalize(&failed); err != nil {
		t.Fatal(err)
	}
	batch2 := rollup.NewBatch()
	batch2.Add(&normal, received)
	batch2.Add(&failed, received)
	if err := st.ApplyBatch(ctx, batch2); err != nil {
		t.Fatalf("ApplyBatch batch2: %v", err)
	}

	active, queue := 7, 2
	metric := model.PodMetric{
		TS: received, Pod: pod, Namespace: "it", Node: "node-it",
		CPUMillicores: 250, MemoryBytes: 100 << 20,
		FPMActiveProcesses: &active, FPMListenQueue: &queue,
	}
	if err := st.InsertPodMetric(ctx, metric); err != nil {
		t.Fatalf("InsertPodMetric: %v", err)
	}

	bucket := received.Truncate(time.Minute)
	overview, err := st.Overview(ctx, Query{
		From: bucket, To: bucket.Add(time.Minute), WindowSeconds: 60, Pod: pod, SampleLimit: 10,
	})
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}

	if overview.Summary.Requests != 26 || overview.Summary.Errors != 1 {
		t.Fatalf("summary requests/errors = %v/%v, want 26/1", overview.Summary.Requests, overview.Summary.Errors)
	}
	if overview.Summary.DurationSumMS != 255+800 {
		t.Fatalf("summary duration sum = %v, want 1055", overview.Summary.DurationSumMS)
	}
	if overview.Summary.DBQueryCount != 41 || overview.Summary.DBTimeMS != 105 {
		t.Fatalf("summary db query count/time = %v/%v, want 41/105", overview.Summary.DBQueryCount, overview.Summary.DBTimeMS)
	}
	if overview.Summary.LatencyMaxMS != 800 {
		t.Fatalf("summary latency max = %v, want 800", overview.Summary.LatencyMaxMS)
	}
	if len(overview.Summary.Latency) != rollup.LatencyBuckets {
		t.Fatalf("summary histogram len = %d, want %d", len(overview.Summary.Latency), rollup.LatencyBuckets)
	}
	// Buckets are upper-bound estimates: the 800 ms error lands in the 1000 ms
	// bucket and becomes the p99 since it is the slowest 1 of 26 weighted
	// requests. p50 and p95 both sit in the 15 ms bucket.
	if p50, p95, p99 := rollup.Percentile(overview.Summary.Latency, 0.50, 800), rollup.Percentile(overview.Summary.Latency, 0.95, 800), rollup.Percentile(overview.Summary.Latency, 0.99, 800); p50 != 15 || p95 != 15 || p99 != 1000 {
		t.Fatalf("summary percentiles = %v/%v/%v, want 15/15/1000", p50, p95, p99)
	}

	if len(overview.Series) != 1 {
		t.Fatalf("series rows = %d, want 1: %+v", len(overview.Series), overview.Series)
	}
	if s := overview.Series[0]; s.Requests != 26 || s.Errors != 1 || s.LatencyMaxMS != 800 || !s.Bucket.Equal(bucket) {
		t.Fatalf("series row wrong: %+v", s)
	}

	if len(overview.Statuses) != 2 || overview.Statuses[0].Status != 200 || overview.Statuses[0].Requests != 25 || overview.Statuses[1].Status != 500 || overview.Statuses[1].Requests != 1 {
		t.Fatalf("status counts wrong: %+v", overview.Statuses)
	}
	classTotals := map[string]float64{}
	for _, row := range overview.StatusSeries {
		classTotals[row.Class] += row.Requests
	}
	if classTotals["2xx"] != 25 || classTotals["5xx"] != 1 {
		t.Fatalf("status series totals = %v, want 2xx=25 5xx=1", classTotals)
	}

	if len(overview.SQL) != 1 {
		t.Fatalf("sql rows = %d, want 1: %+v", len(overview.SQL), overview.SQL)
	}
	if sql := overview.SQL[0]; sql.Digest != digest || sql.Calls != 41 || sql.TotalMS != 105 || sql.MaxMS != 5 || sql.SlowCount != 1 {
		t.Fatalf("sql rollup wrong: %+v", sql)
	}

	if len(overview.Samples) != 2 {
		t.Fatalf("samples = %d, want 2: %+v", len(overview.Samples), overview.Samples)
	}
	kinds := map[string]bool{}
	for _, sample := range overview.Samples {
		kinds[sample.Kind] = true
		if !json.Valid(sample.Details) {
			t.Fatalf("sample details invalid JSON: %s", sample.Details)
		}
	}
	if !kinds[rollup.KindSlow] || !kinds[rollup.KindError] {
		t.Fatalf("sample kinds = %v, want slow and error", kinds)
	}

	if len(overview.Pods) != 1 {
		t.Fatalf("pod metric rows = %d, want 1: %+v", len(overview.Pods), overview.Pods)
	}
	podRow := overview.Pods[0]
	if podRow.Pod != pod || podRow.Namespace != "it" || podRow.Node != "node-it" || podRow.CPUMillicores != 250 || podRow.MemoryBytes != 100<<20 {
		t.Fatalf("pod metric row wrong: %+v", podRow)
	}
	if podRow.FPMActiveProcesses == nil || *podRow.FPMActiveProcesses != 7 || podRow.FPMListenQueue == nil || *podRow.FPMListenQueue != 2 {
		t.Fatalf("FPM fields wrong: %+v", podRow)
	}

	if !contains(overview.Routes, routeA) || !contains(overview.Routes, routeB) || !contains(overview.PodsAvailable, pod) {
		t.Fatalf("filter options wrong: routes=%v pods=%v", overview.Routes, overview.PodsAvailable)
	}

	// Route filter must narrow every query.
	filtered, err := st.Overview(ctx, Query{
		From: bucket, To: bucket.Add(time.Minute), WindowSeconds: 60, Pod: pod, Route: routeB, SampleLimit: 10,
	})
	if err != nil {
		t.Fatalf("filtered Overview: %v", err)
	}
	if filtered.Summary.Requests != 1 || filtered.Summary.Errors != 1 || len(filtered.SQL) != 1 || filtered.SQL[0].Calls != 1 {
		t.Fatalf("route filter did not narrow results: summary=%+v sql=%+v", filtered.Summary, filtered.SQL)
	}
	if len(filtered.Samples) != 1 || filtered.Samples[0].Kind != rollup.KindError {
		t.Fatalf("filtered samples = %+v, want only the error sample", filtered.Samples)
	}

	// Dropping old partitions only removes matching children older than retention.
	oldDay := utcDay(now).AddDate(0, 0, -400)
	oldName := partitionName("request_rollups", oldDay)
	oldNext := oldDay.AddDate(0, 0, 1)
	stmt := fmt.Sprintf(
		`CREATE TABLE IF NOT EXISTS %s PARTITION OF request_rollups FOR VALUES FROM ('%s') TO ('%s')`,
		pgx.Identifier{oldName}.Sanitize(), oldDay.Format("2006-01-02")+" 00:00:00+00", oldNext.Format("2006-01-02")+" 00:00:00+00",
	)
	if _, err := pool.Exec(ctx, stmt); err != nil {
		t.Fatalf("create old partition fixture: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP TABLE IF EXISTS "+pgx.Identifier{oldName}.Sanitize())
	})
	if err := DropOldPartitions(ctx, pool, now, 30, 7); err != nil {
		t.Fatalf("DropOldPartitions: %v", err)
	}
	var stillThere bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, oldName).Scan(&stillThere); err != nil {
		t.Fatalf("check dropped partition: %v", err)
	}
	if stillThere {
		t.Fatalf("old partition %s was not dropped", oldName)
	}
	var currentExists bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, partitionName("request_rollups", now)).Scan(&currentExists); err != nil {
		t.Fatalf("check current partition: %v", err)
	}
	if !currentExists {
		t.Fatal("current partition was dropped unexpectedly")
	}
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
