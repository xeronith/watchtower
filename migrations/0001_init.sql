-- Watchtower collector schema (PostgreSQL 14+).
-- Rollups and samples are partitioned by UTC day. The collector creates new
-- day partitions ahead of time with EnsurePartitions and drops old ones with
-- DropOldPartitions; there is deliberately no default partition so moving the
-- boundary never requires rewriting rows.

SET TIME ZONE 'UTC';

CREATE TABLE IF NOT EXISTS request_rollups (
    bucket_start     TIMESTAMPTZ NOT NULL,
    pod              TEXT NOT NULL,
    route            TEXT NOT NULL,
    method           TEXT NOT NULL,
    status           SMALLINT NOT NULL CHECK (status BETWEEN 100 AND 599),
    requests         DOUBLE PRECISION NOT NULL CHECK (requests >= 0),
    error_count      DOUBLE PRECISION NOT NULL CHECK (error_count >= 0),
    duration_sum_ms  DOUBLE PRECISION NOT NULL CHECK (duration_sum_ms >= 0),
    latency_buckets  DOUBLE PRECISION[] NOT NULL,
    latency_max_ms   DOUBLE PRECISION NOT NULL CHECK (latency_max_ms >= 0),
    db_query_count   DOUBLE PRECISION NOT NULL CHECK (db_query_count >= 0),
    db_time_ms       DOUBLE PRECISION NOT NULL CHECK (db_time_ms >= 0),
    PRIMARY KEY (bucket_start, pod, route, method, status)
) PARTITION BY RANGE (bucket_start);

CREATE INDEX IF NOT EXISTS request_rollups_filter_idx
    ON request_rollups (route, pod, bucket_start);

CREATE TABLE IF NOT EXISTS sql_rollups (
    bucket_start  TIMESTAMPTZ NOT NULL,
    pod           TEXT NOT NULL,
    route         TEXT NOT NULL,
    sql_digest    TEXT NOT NULL,
    calls         DOUBLE PRECISION NOT NULL CHECK (calls >= 0),
    total_ms      DOUBLE PRECISION NOT NULL CHECK (total_ms >= 0),
    max_ms        DOUBLE PRECISION NOT NULL CHECK (max_ms >= 0),
    slow_count    BIGINT NOT NULL DEFAULT 0 CHECK (slow_count >= 0),
    PRIMARY KEY (bucket_start, pod, route, sql_digest)
) PARTITION BY RANGE (bucket_start);

CREATE INDEX IF NOT EXISTS sql_rollups_filter_idx
    ON sql_rollups (sql_digest, bucket_start);

CREATE TABLE IF NOT EXISTS request_samples (
    id              BIGSERIAL NOT NULL,
    ts              TIMESTAMPTZ NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('error', 'slow', 'slow_error')),
    pod             TEXT NOT NULL,
    namespace       TEXT NOT NULL DEFAULT '',
    node            TEXT NOT NULL DEFAULT '',
    route           TEXT NOT NULL,
    route_name      TEXT NOT NULL DEFAULT '',
    method          TEXT NOT NULL,
    status          SMALLINT NOT NULL CHECK (status BETWEEN 100 AND 599),
    duration_ms     DOUBLE PRECISION NOT NULL CHECK (duration_ms >= 0),
    memory_bytes    BIGINT NOT NULL DEFAULT 0,
    query_count     INTEGER NOT NULL DEFAULT 0,
    query_total_ms  DOUBLE PRECISION NOT NULL DEFAULT 0,
    query_max_ms    DOUBLE PRECISION NOT NULL DEFAULT 0,
    weight          DOUBLE PRECISION NOT NULL DEFAULT 1 CHECK (weight >= 1),
    details         JSONB NOT NULL DEFAULT '{}'::jsonb,
    PRIMARY KEY (ts, id)
) PARTITION BY RANGE (ts);

CREATE INDEX IF NOT EXISTS request_samples_ts_idx ON request_samples (ts DESC);
CREATE INDEX IF NOT EXISTS request_samples_route_idx ON request_samples (route, ts DESC);
CREATE INDEX IF NOT EXISTS request_samples_pod_idx ON request_samples (pod, ts DESC);

CREATE TABLE IF NOT EXISTS pod_metrics (
    ts                    TIMESTAMPTZ NOT NULL,
    pod                   TEXT NOT NULL,
    namespace             TEXT NOT NULL DEFAULT '',
    node                  TEXT NOT NULL DEFAULT '',
    cpu_millicores        DOUBLE PRECISION NOT NULL CHECK (cpu_millicores >= 0),
    memory_bytes          DOUBLE PRECISION NOT NULL CHECK (memory_bytes >= 0),
    fpm_active_processes  INTEGER,
    fpm_listen_queue      INTEGER,
    PRIMARY KEY (ts, pod)
) PARTITION BY RANGE (ts);

CREATE INDEX IF NOT EXISTS pod_metrics_pod_idx ON pod_metrics (pod, ts);

-- Element-wise histogram addition. It is used both by the aggregate below
-- (query-time summing across minutes) and by ON CONFLICT upserts (collection
-- time summing across flushes). Arrays of different lengths are tolerated.
CREATE OR REPLACE FUNCTION watchtower_hist_add(a DOUBLE PRECISION[], b DOUBLE PRECISION[])
RETURNS DOUBLE PRECISION[]
LANGUAGE sql
IMMUTABLE
PARALLEL SAFE
AS $$
    SELECT COALESCE(
        array_agg(
            COALESCE(a[i], 0::double precision) + COALESCE(b[i], 0::double precision)
            ORDER BY i
        ),
        ARRAY[]::double precision[]
    )
    FROM generate_series(
        1,
        GREATEST(COALESCE(array_length(a, 1), 0), COALESCE(array_length(b, 1), 0))
    ) AS series(i)
$$;

CREATE OR REPLACE AGGREGATE watchtower_hist_sum(DOUBLE PRECISION[]) (
    SFUNC = watchtower_hist_add,
    STYPE = DOUBLE PRECISION[],
    INITCOND = '{}'
);

-- Pre-create daily partitions around migration time. The collector keeps the
-- window rolling forward; these rows only cover the first startup window.
DO $$
DECLARE
    d DATE;
BEGIN
    FOR d IN
        SELECT ((now() AT TIME ZONE 'UTC')::date - 1 + g)
        FROM generate_series(0, 8) AS g
    LOOP
        EXECUTE format(
            'CREATE TABLE IF NOT EXISTS request_rollups_%s PARTITION OF request_rollups FOR VALUES FROM (%L) TO (%L)',
            to_char(d, 'YYYYMMDD'),
            to_char(d, 'YYYY-MM-DD') || ' 00:00:00+00',
            to_char(d + 1, 'YYYY-MM-DD') || ' 00:00:00+00'
        );
        EXECUTE format(
            'CREATE TABLE IF NOT EXISTS sql_rollups_%s PARTITION OF sql_rollups FOR VALUES FROM (%L) TO (%L)',
            to_char(d, 'YYYYMMDD'),
            to_char(d, 'YYYY-MM-DD') || ' 00:00:00+00',
            to_char(d + 1, 'YYYY-MM-DD') || ' 00:00:00+00'
        );
        EXECUTE format(
            'CREATE TABLE IF NOT EXISTS request_samples_%s PARTITION OF request_samples FOR VALUES FROM (%L) TO (%L)',
            to_char(d, 'YYYYMMDD'),
            to_char(d, 'YYYY-MM-DD') || ' 00:00:00+00',
            to_char(d + 1, 'YYYY-MM-DD') || ' 00:00:00+00'
        );
        EXECUTE format(
            'CREATE TABLE IF NOT EXISTS pod_metrics_%s PARTITION OF pod_metrics FOR VALUES FROM (%L) TO (%L)',
            to_char(d, 'YYYYMMDD'),
            to_char(d, 'YYYY-MM-DD') || ' 00:00:00+00',
            to_char(d + 1, 'YYYY-MM-DD') || ' 00:00:00+00'
        );
    END LOOP;
END
$$;
