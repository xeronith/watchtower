-- On-demand function-level profiling (XHProf).
-- Sessions are controlled from the dashboard API and polled by instrumented
-- PHP services. Raw request profiles are aggregated into per-edge rollups.

SET TIME ZONE 'UTC';

CREATE TABLE IF NOT EXISTS profiling_sessions (
    session_id       TEXT PRIMARY KEY,
    started_at       TIMESTAMPTZ NOT NULL,
    expires_at       TIMESTAMPTZ NOT NULL,
    stopped_at       TIMESTAMPTZ,
    driver           TEXT NOT NULL,
    sample_rate      DOUBLE PRECISION NOT NULL CHECK (sample_rate > 0 AND sample_rate <= 1),
    label            TEXT NOT NULL DEFAULT '',
    samples          BIGINT NOT NULL DEFAULT 0 CHECK (samples >= 0),
    last_profile_at  TIMESTAMPTZ
);

-- At most one profiling session may be active at a time.
CREATE UNIQUE INDEX IF NOT EXISTS profiling_sessions_one_active_idx
    ON profiling_sessions ((stopped_at IS NULL))
    WHERE stopped_at IS NULL;

CREATE TABLE IF NOT EXISTS profile_rollups (
    bucket_start  TIMESTAMPTZ NOT NULL,
    session_id    TEXT NOT NULL,
    pod           TEXT NOT NULL DEFAULT '',
    route         TEXT NOT NULL DEFAULT '',
    parent        TEXT NOT NULL,
    function      TEXT NOT NULL,
    calls         DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (calls >= 0),
    wall_ms       DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (wall_ms >= 0),
    cpu_ms        DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (cpu_ms >= 0),
    mem_bytes     DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (mem_bytes >= 0),
    PRIMARY KEY (bucket_start, session_id, pod, route, parent, function)
) PARTITION BY RANGE (bucket_start);

CREATE INDEX IF NOT EXISTS profile_rollups_session_idx
    ON profile_rollups (session_id, bucket_start);

-- Seed a rolling window of daily partitions (same pattern as 0001_init.sql).
DO $$
DECLARE
    d DATE;
BEGIN
    FOR d IN SELECT ((now() AT TIME ZONE 'UTC')::date - 1 + g) FROM generate_series(0, 8) AS g LOOP
        EXECUTE format(
            'CREATE TABLE IF NOT EXISTS profile_rollups_%s PARTITION OF profile_rollups FOR VALUES FROM (%L) TO (%L)',
            to_char(d, 'YYYYMMDD'),
            to_char(d, 'YYYY-MM-DD') || ' 00:00:00+00',
            to_char(d + 1, 'YYYY-MM-DD') || ' 00:00:00+00'
        );
    END LOOP;
END $$;
