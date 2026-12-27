package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"watchtower/internal/model"
	"watchtower/internal/rollup"
)

// Postgres is the collector's storage adapter. Writes arrive in batches built
// by the rollup package; reads are bounded, indexed rollup queries.
type Postgres struct {
	pool *pgxpool.Pool
}

func NewPostgres(pool *pgxpool.Pool) *Postgres {
	return &Postgres{pool: pool}
}

var _ Reader = (*Postgres)(nil)

func (p *Postgres) Ping(ctx context.Context) error {
	return p.pool.Ping(ctx)
}

const upsertRollupSQL = `
INSERT INTO request_rollups (
	bucket_start, pod, route, method, status, requests, error_count, duration_sum_ms,
	latency_buckets, latency_max_ms, db_query_count, db_time_ms
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
ON CONFLICT (bucket_start, pod, route, method, status) DO UPDATE SET
	requests = request_rollups.requests + EXCLUDED.requests,
	error_count = request_rollups.error_count + EXCLUDED.error_count,
	duration_sum_ms = request_rollups.duration_sum_ms + EXCLUDED.duration_sum_ms,
	latency_buckets = watchtower_hist_add(request_rollups.latency_buckets, EXCLUDED.latency_buckets),
	latency_max_ms = GREATEST(request_rollups.latency_max_ms, EXCLUDED.latency_max_ms),
	db_query_count = request_rollups.db_query_count + EXCLUDED.db_query_count,
	db_time_ms = request_rollups.db_time_ms + EXCLUDED.db_time_ms`

const upsertSQLRollupSQL = `
INSERT INTO sql_rollups (
	bucket_start, pod, route, sql_digest, calls, total_ms, max_ms, slow_count
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (bucket_start, pod, route, sql_digest) DO UPDATE SET
	calls = sql_rollups.calls + EXCLUDED.calls,
	total_ms = sql_rollups.total_ms + EXCLUDED.total_ms,
	max_ms = GREATEST(sql_rollups.max_ms, EXCLUDED.max_ms),
	slow_count = sql_rollups.slow_count + EXCLUDED.slow_count`

const insertSampleSQL = `
INSERT INTO request_samples (
	ts, kind, pod, namespace, node, route, route_name, method, status,
	duration_ms, memory_bytes, query_count, query_total_ms, query_max_ms, weight, details
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`

const upsertPodMetricSQL = `
INSERT INTO pod_metrics (
	ts, pod, namespace, node, cpu_millicores, memory_bytes, fpm_active_processes, fpm_listen_queue
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (ts, pod) DO UPDATE SET
	namespace = EXCLUDED.namespace,
	node = EXCLUDED.node,
	cpu_millicores = EXCLUDED.cpu_millicores,
	memory_bytes = EXCLUDED.memory_bytes,
	fpm_active_processes = EXCLUDED.fpm_active_processes,
	fpm_listen_queue = EXCLUDED.fpm_listen_queue`

// ApplyBatch writes one flush in a single transaction using a pipelined batch.
// The caller should create partitions for the batch's days beforehand; the
// collector does that at startup and whenever the UTC day rolls over.
func (p *Postgres) ApplyBatch(ctx context.Context, b *rollup.Batch) error {
	if b == nil || b.Empty() {
		return nil
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin batch: %w", err)
	}
	defer tx.Rollback(ctx)

	batch := &pgx.Batch{}
	for key, row := range b.Rollups {
		batch.Queue(upsertRollupSQL,
			key.Bucket.UTC(), key.Pod, key.Route, key.Method, int16(key.Status),
			row.Requests, row.ErrorCount, row.DurationSumMS, row.Latency, row.LatencyMaxMS,
			row.DBQueryCount, row.DBTimeMS,
		)
	}
	for key, row := range b.SQL {
		batch.Queue(upsertSQLRollupSQL,
			key.Bucket.UTC(), key.Pod, key.Route, key.Digest,
			row.Calls, row.TotalMS, row.MaxMS, row.SlowCount,
		)
	}
	for _, s := range b.Samples {
		details := s.Details
		if len(details) == 0 {
			details = []byte("{}")
		}
		batch.Queue(insertSampleSQL,
			s.TS.UTC(), s.Kind, s.Pod, s.Namespace, s.Node, s.Route, s.RouteName, s.Method,
			int16(s.Status), s.DurationMS, s.MemoryBytes, int32(s.QueryCount), s.QueryTotalMS,
			s.QueryMaxMS, s.Weight, details,
		)
	}

	br := tx.SendBatch(ctx, batch)
	var firstErr error
	for i := 0; i < batch.Len(); i++ {
		if _, err := br.Exec(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	closeErr := br.Close()
	if firstErr != nil {
		return fmt.Errorf("apply batch: %w", firstErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close batch: %w", closeErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit batch: %w", err)
	}
	return nil
}

func (p *Postgres) InsertPodMetric(ctx context.Context, m model.PodMetric) error {
	_, err := p.pool.Exec(ctx, upsertPodMetricSQL,
		m.TS.UTC(), m.Pod, m.Namespace, m.Node, m.CPUMillicores, m.MemoryBytes,
		nullableInt32(m.FPMActiveProcesses), nullableInt32(m.FPMListenQueue),
	)
	if err != nil {
		return fmt.Errorf("upsert pod metric: %w", err)
	}
	return nil
}

func nullableInt32(v *int) any {
	if v == nil {
		return nil
	}
	return int32(*v)
}

const summarySQL = `
SELECT
	COALESCE(SUM(requests), 0)::double precision,
	COALESCE(SUM(error_count), 0)::double precision,
	COALESCE(SUM(duration_sum_ms), 0)::double precision,
	COALESCE(SUM(db_query_count), 0)::double precision,
	COALESCE(SUM(db_time_ms), 0)::double precision,
	COALESCE(MAX(latency_max_ms), 0)::double precision,
	COALESCE(watchtower_hist_sum(latency_buckets), ARRAY[]::double precision[])
FROM request_rollups
WHERE bucket_start >= $1 AND bucket_start < $2
  AND ($3 = '' OR route = $3)
  AND ($4 = '' OR pod = $4)`

const seriesSQL = `
SELECT
	date_bin(make_interval(secs => $1::double precision), bucket_start, TIMESTAMPTZ '2000-01-01 00:00:00+00') AS bucket,
	COALESCE(SUM(requests), 0)::double precision,
	COALESCE(SUM(error_count), 0)::double precision,
	COALESCE(SUM(duration_sum_ms), 0)::double precision,
	COALESCE(SUM(db_query_count), 0)::double precision,
	COALESCE(SUM(db_time_ms), 0)::double precision,
	COALESCE(MAX(latency_max_ms), 0)::double precision,
	COALESCE(watchtower_hist_sum(latency_buckets), ARRAY[]::double precision[])
FROM request_rollups
WHERE bucket_start >= $2 AND bucket_start < $3
  AND ($4 = '' OR route = $4)
  AND ($5 = '' OR pod = $5)
GROUP BY bucket
ORDER BY bucket`

const statusesSQL = `
SELECT status, COALESCE(SUM(requests), 0)::double precision
FROM request_rollups
WHERE bucket_start >= $1 AND bucket_start < $2
  AND ($3 = '' OR route = $3)
  AND ($4 = '' OR pod = $4)
GROUP BY status
ORDER BY status`

const statusSeriesSQL = `
SELECT
	date_bin(make_interval(secs => $1::double precision), bucket_start, TIMESTAMPTZ '2000-01-01 00:00:00+00') AS bucket,
	(status / 100)::integer AS status_class,
	COALESCE(SUM(requests), 0)::double precision
FROM request_rollups
WHERE bucket_start >= $2 AND bucket_start < $3
  AND ($4 = '' OR route = $4)
  AND ($5 = '' OR pod = $5)
GROUP BY bucket, status_class
ORDER BY bucket, status_class`

const topSQLSQL = `
SELECT
	sql_digest,
	COALESCE(SUM(calls), 0)::double precision,
	COALESCE(SUM(total_ms), 0)::double precision,
	COALESCE(MAX(max_ms), 0)::double precision,
	COALESCE(SUM(slow_count), 0)::double precision
FROM sql_rollups
WHERE bucket_start >= $1 AND bucket_start < $2
  AND ($3 = '' OR route = $3)
  AND ($4 = '' OR pod = $4)
GROUP BY sql_digest
ORDER BY SUM(total_ms) DESC, sql_digest ASC
LIMIT 12`

const samplesSQL = `
SELECT
	ts, kind, pod, namespace, node, route, route_name, method, status,
	duration_ms, memory_bytes, query_count, query_total_ms, query_max_ms, weight, details
FROM request_samples
WHERE ts >= $1 AND ts < $2
  AND ($3 = '' OR route = $3)
  AND ($4 = '' OR pod = $4)
ORDER BY ts DESC, id DESC
LIMIT $5`

const podMetricsSQL = `
SELECT
	date_bin(make_interval(secs => $1::double precision), ts, TIMESTAMPTZ '2000-01-01 00:00:00+00') AS bucket,
	pod,
	COALESCE(MAX(namespace), '') AS namespace,
	COALESCE(MAX(node), '') AS node,
	COALESCE(AVG(cpu_millicores), 0)::double precision,
	COALESCE(AVG(memory_bytes), 0)::double precision,
	COALESCE(MAX(memory_bytes), 0)::double precision,
	AVG(fpm_active_processes::double precision) FILTER (WHERE fpm_active_processes IS NOT NULL),
	AVG(fpm_listen_queue::double precision) FILTER (WHERE fpm_listen_queue IS NOT NULL)
FROM pod_metrics
WHERE ts >= $2 AND ts < $3
  AND ($4 = '' OR pod = $4)
GROUP BY bucket, pod
ORDER BY bucket, pod`

// Overview runs the fixed set of rollup queries that back the single-screen
// dashboard. The window is one of 1m/5m/1h, while stored rows stay at 1 minute
// granularity, so date_bin() provides the 5m and 1h views without extra tables.
func (p *Postgres) Overview(ctx context.Context, q Query) (*Overview, error) {
	from, to := q.From.UTC(), q.To.UTC()
	limit := q.SampleLimit
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	out := &Overview{
		Series:        make([]SeriesRow, 0),
		Statuses:      make([]StatusCount, 0),
		StatusSeries:  make([]StatusClassRow, 0),
		SQL:           make([]SQLStat, 0),
		Samples:       make([]SampleRow, 0),
		Pods:          make([]PodSeriesRow, 0),
		Routes:        make([]string, 0),
		PodsAvailable: make([]string, 0),
	}

	summary, err := p.overviewSummary(ctx, q, from, to)
	if err != nil {
		return nil, err
	}
	out.Summary = summary
	if out.Series, err = p.overviewSeries(ctx, q, from, to); err != nil {
		return nil, err
	}
	if out.Statuses, err = p.overviewStatuses(ctx, from, to, q.Route, q.Pod); err != nil {
		return nil, err
	}
	if out.StatusSeries, err = p.overviewStatusSeries(ctx, q, from, to); err != nil {
		return nil, err
	}
	if out.SQL, err = p.overviewSQL(ctx, from, to, q.Route, q.Pod); err != nil {
		return nil, err
	}
	if out.Samples, err = p.overviewSamples(ctx, from, to, q.Route, q.Pod, limit); err != nil {
		return nil, err
	}
	if out.Pods, err = p.overviewPodMetrics(ctx, q, from, to); err != nil {
		return nil, err
	}
	if out.Routes, err = p.overviewStrings(ctx, `
		SELECT DISTINCT route FROM request_rollups
		WHERE bucket_start >= $1 AND bucket_start < $2
		ORDER BY route`, from, to); err != nil {
		return nil, err
	}
	if out.PodsAvailable, err = p.overviewStrings(ctx, `
		SELECT pod FROM (
			SELECT pod FROM request_rollups WHERE bucket_start >= $1 AND bucket_start < $2
			UNION
			SELECT pod FROM pod_metrics WHERE ts >= $1 AND ts < $2
		) AS pods
		ORDER BY pod`, from, to); err != nil {
		return nil, err
	}
	return out, nil
}

func (p *Postgres) overviewSummary(ctx context.Context, q Query, from, to time.Time) (Summary, error) {
	var s Summary
	err := p.pool.QueryRow(ctx, summarySQL, from, to, q.Route, q.Pod).Scan(
		&s.Requests, &s.Errors, &s.DurationSumMS, &s.DBQueryCount, &s.DBTimeMS,
		&s.LatencyMaxMS, &s.Latency,
	)
	if err != nil {
		return s, fmt.Errorf("query summary: %w", err)
	}
	s.Latency = padHistogram(s.Latency)
	return s, nil
}

func (p *Postgres) overviewSeries(ctx context.Context, q Query, from, to time.Time) ([]SeriesRow, error) {
	rows, err := p.pool.Query(ctx, seriesSQL, q.WindowSeconds, from, to, q.Route, q.Pod)
	if err != nil {
		return nil, fmt.Errorf("query series: %w", err)
	}
	defer rows.Close()
	out := make([]SeriesRow, 0)
	for rows.Next() {
		var row SeriesRow
		if err := rows.Scan(
			&row.Bucket, &row.Requests, &row.Errors, &row.DurationSumMS,
			&row.DBQueryCount, &row.DBTimeMS, &row.LatencyMaxMS, &row.Latency,
		); err != nil {
			return nil, fmt.Errorf("scan series: %w", err)
		}
		row.Bucket = row.Bucket.UTC()
		row.Latency = padHistogram(row.Latency)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate series: %w", err)
	}
	return out, nil
}

func (p *Postgres) overviewStatuses(ctx context.Context, from, to time.Time, route, pod string) ([]StatusCount, error) {
	rows, err := p.pool.Query(ctx, statusesSQL, from, to, route, pod)
	if err != nil {
		return nil, fmt.Errorf("query status counts: %w", err)
	}
	defer rows.Close()
	out := make([]StatusCount, 0)
	for rows.Next() {
		var status int16
		var requests float64
		if err := rows.Scan(&status, &requests); err != nil {
			return nil, fmt.Errorf("scan status count: %w", err)
		}
		out = append(out, StatusCount{Status: int(status), Requests: requests})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate status counts: %w", err)
	}
	return out, nil
}

func (p *Postgres) overviewStatusSeries(ctx context.Context, q Query, from, to time.Time) ([]StatusClassRow, error) {
	rows, err := p.pool.Query(ctx, statusSeriesSQL, q.WindowSeconds, from, to, q.Route, q.Pod)
	if err != nil {
		return nil, fmt.Errorf("query status series: %w", err)
	}
	defer rows.Close()
	out := make([]StatusClassRow, 0)
	for rows.Next() {
		var bucket time.Time
		var class int32
		var requests float64
		if err := rows.Scan(&bucket, &class, &requests); err != nil {
			return nil, fmt.Errorf("scan status series: %w", err)
		}
		label := "other"
		if class >= 1 && class <= 5 {
			label = fmt.Sprintf("%dxx", class)
		}
		out = append(out, StatusClassRow{Bucket: bucket.UTC(), Class: label, Requests: requests})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate status series: %w", err)
	}
	return out, nil
}

func (p *Postgres) overviewSQL(ctx context.Context, from, to time.Time, route, pod string) ([]SQLStat, error) {
	rows, err := p.pool.Query(ctx, topSQLSQL, from, to, route, pod)
	if err != nil {
		return nil, fmt.Errorf("query top SQL digests: %w", err)
	}
	defer rows.Close()
	out := make([]SQLStat, 0)
	for rows.Next() {
		var stat SQLStat
		if err := rows.Scan(&stat.Digest, &stat.Calls, &stat.TotalMS, &stat.MaxMS, &stat.SlowCount); err != nil {
			return nil, fmt.Errorf("scan top SQL digest: %w", err)
		}
		out = append(out, stat)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate top SQL digests: %w", err)
	}
	return out, nil
}

func (p *Postgres) overviewSamples(ctx context.Context, from, to time.Time, route, pod string, limit int) ([]SampleRow, error) {
	rows, err := p.pool.Query(ctx, samplesSQL, from, to, route, pod, limit)
	if err != nil {
		return nil, fmt.Errorf("query samples: %w", err)
	}
	defer rows.Close()
	out := make([]SampleRow, 0)
	for rows.Next() {
		var row SampleRow
		var status int16
		var queryCount int32
		var details []byte
		if err := rows.Scan(
			&row.TS, &row.Kind, &row.Pod, &row.Namespace, &row.Node, &row.Route, &row.RouteName,
			&row.Method, &status, &row.DurationMS, &row.MemoryBytes, &queryCount, &row.QueryTotalMS,
			&row.QueryMaxMS, &row.Weight, &details,
		); err != nil {
			return nil, fmt.Errorf("scan sample: %w", err)
		}
		row.TS = row.TS.UTC()
		row.Status = int(status)
		row.QueryCount = int(queryCount)
		if len(details) == 0 || !json.Valid(details) {
			details = []byte("{}")
		}
		row.Details = json.RawMessage(append([]byte(nil), details...))
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate samples: %w", err)
	}
	return out, nil
}

func (p *Postgres) overviewPodMetrics(ctx context.Context, q Query, from, to time.Time) ([]PodSeriesRow, error) {
	rows, err := p.pool.Query(ctx, podMetricsSQL, q.WindowSeconds, from, to, q.Pod)
	if err != nil {
		return nil, fmt.Errorf("query pod metrics: %w", err)
	}
	defer rows.Close()
	out := make([]PodSeriesRow, 0)
	for rows.Next() {
		var row PodSeriesRow
		var active, queue sql.NullFloat64
		if err := rows.Scan(
			&row.Bucket, &row.Pod, &row.Namespace, &row.Node, &row.CPUMillicores,
			&row.MemoryBytes, &row.MemoryMaxBytes, &active, &queue,
		); err != nil {
			return nil, fmt.Errorf("scan pod metric: %w", err)
		}
		row.Bucket = row.Bucket.UTC()
		if active.Valid {
			v := active.Float64
			row.FPMActiveProcesses = &v
		}
		if queue.Valid {
			v := queue.Float64
			row.FPMListenQueue = &v
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pod metrics: %w", err)
	}
	return out, nil
}

func (p *Postgres) overviewStrings(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := p.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query filter options: %w", err)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, fmt.Errorf("scan filter option: %w", err)
		}
		out = append(out, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate filter options: %w", err)
	}
	return out, nil
}

func padHistogram(hist []float64) []float64 {
	if len(hist) == rollup.LatencyBuckets {
		return hist
	}
	out := make([]float64, rollup.LatencyBuckets)
	copy(out, hist)
	return out
}
