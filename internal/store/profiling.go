package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

const profilingLockID int64 = 741902563

var ErrProfilingInactive = errors.New("profiling session is not active")

// ProfilingSession describes one on-demand profiling window controlled from
// the dashboard. At most one session is active at a time.
type ProfilingSession struct {
	ID            string     `json:"id"`
	StartedAt     time.Time  `json:"started_at"`
	ExpiresAt     time.Time  `json:"expires_at"`
	StoppedAt     *time.Time `json:"stopped_at,omitempty"`
	Driver        string     `json:"driver"`
	SampleRate    float64    `json:"sample_rate"`
	Label         string     `json:"label"`
	Samples       int64      `json:"samples"`
	LastProfileAt *time.Time `json:"last_profile_at,omitempty"`
}

func (s *ProfilingSession) Active(now time.Time) bool {
	return s != nil && s.StoppedAt == nil && s.ExpiresAt.After(now)
}

// ProfileEdge is one aggregated caller -> callee record from a profiler.
type ProfileEdge struct {
	Parent   string  `json:"parent"`
	Function string  `json:"function"`
	Calls    float64 `json:"calls"`
	WallMs   float64 `json:"wall_ms"`
	CpuMs    float64 `json:"cpu_ms"`
	MemBytes float64 `json:"mem_bytes"`
}

// ProfileIngest is one sampled request profile uploaded by the PHP agent.
type ProfileIngest struct {
	SessionID string
	Pod       string
	Route     string
	Timestamp time.Time
	Received  time.Time
	Weight    float64
	Edges     []ProfileEdge
}

// FunctionStat contains inclusive and self time attributed to one function.
type FunctionStat struct {
	Function           string  `json:"function"`
	Calls              float64 `json:"calls"`
	InclusiveWallMs    float64 `json:"inclusive_wall_ms"`
	SelfWallMs         float64 `json:"self_wall_ms"`
	InclusiveCpuMs     float64 `json:"inclusive_cpu_ms"`
	SelfCpuMs          float64 `json:"self_cpu_ms"`
	InclusiveMemBytes  float64 `json:"inclusive_mem_bytes"`
	SelfMemBytes       float64 `json:"self_mem_bytes"`
	SelfWallShare      float64 `json:"self_wall_share"`
	SelfCpuShare       float64 `json:"self_cpu_share"`
	SelfMemShare       float64 `json:"self_mem_share"`
	InclusiveWallShare float64 `json:"inclusive_wall_share"`
	InclusiveCpuShare  float64 `json:"inclusive_cpu_share"`
	InclusiveMemShare  float64 `json:"inclusive_mem_share"`
}

type ProfilingTotals struct {
	WallMs   float64 `json:"wall_ms"`
	CpuMs    float64 `json:"cpu_ms"`
	MemBytes float64 `json:"mem_bytes"`
	Calls    float64 `json:"calls"`
}

// ProfilingQuery selects the time window, optional session and filters for a
// profiling report.
type ProfilingQuery struct {
	SessionID string
	From      time.Time
	To        time.Time
	Route     string
	Pod       string
}

type ProfilingReport struct {
	Edges     []ProfileEdge
	Functions []FunctionStat
	Totals    ProfilingTotals
}

// ProfilingStore is implemented by Postgres; the dashboard API type-asserts
// its store so read-only fake stores in tests keep working unchanged.
type ProfilingStore interface {
	ActiveProfilingSession(ctx context.Context, now time.Time) (*ProfilingSession, error)
	SessionByID(ctx context.Context, id string) (*ProfilingSession, error)
	ListProfilingSessions(ctx context.Context, limit int) ([]ProfilingSession, error)
	StartProfilingSession(ctx context.Context, session ProfilingSession) (*ProfilingSession, error)
	StopProfilingSession(ctx context.Context, now time.Time) (*ProfilingSession, error)
	IngestProfile(ctx context.Context, profile ProfileIngest) error
	ProfilingReport(ctx context.Context, q ProfilingQuery) (*ProfilingReport, error)
}

var _ ProfilingStore = (*Postgres)(nil)

func scanProfilingSession(row pgx.Row) (*ProfilingSession, error) {
	var s ProfilingSession
	err := row.Scan(&s.ID, &s.StartedAt, &s.ExpiresAt, &s.StoppedAt, &s.Driver, &s.SampleRate, &s.Label, &s.Samples, &s.LastProfileAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (p *Postgres) expireProfilingSessions(ctx context.Context, now time.Time) error {
	_, err := p.pool.Exec(ctx, `
		UPDATE profiling_sessions
		SET stopped_at = expires_at
		WHERE stopped_at IS NULL AND expires_at <= $1`, now)
	return err
}

func (p *Postgres) ActiveProfilingSession(ctx context.Context, now time.Time) (*ProfilingSession, error) {
	if err := p.expireProfilingSessions(ctx, now); err != nil {
		return nil, fmt.Errorf("expire profiling sessions: %w", err)
	}
	row := p.pool.QueryRow(ctx, `
		SELECT session_id, started_at, expires_at, stopped_at, driver, sample_rate, label, samples, last_profile_at
		FROM profiling_sessions
		WHERE stopped_at IS NULL
		ORDER BY started_at DESC
		LIMIT 1`)
	s, err := scanProfilingSession(row)
	if err != nil {
		return nil, fmt.Errorf("active profiling session: %w", err)
	}
	return s, nil
}

func (p *Postgres) SessionByID(ctx context.Context, id string) (*ProfilingSession, error) {
	row := p.pool.QueryRow(ctx, `
		SELECT session_id, started_at, expires_at, stopped_at, driver, sample_rate, label, samples, last_profile_at
		FROM profiling_sessions
		WHERE session_id = $1`, id)
	s, err := scanProfilingSession(row)
	if err != nil {
		return nil, fmt.Errorf("profiling session: %w", err)
	}
	return s, nil
}

func (p *Postgres) ListProfilingSessions(ctx context.Context, limit int) ([]ProfilingSession, error) {
	if limit < 1 {
		limit = 20
	}
	rows, err := p.pool.Query(ctx, `
		SELECT session_id, started_at, expires_at, stopped_at, driver, sample_rate, label, samples, last_profile_at
		FROM profiling_sessions
		ORDER BY started_at DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list profiling sessions: %w", err)
	}
	defer rows.Close()
	sessions := make([]ProfilingSession, 0, limit)
	for rows.Next() {
		var s ProfilingSession
		if err := rows.Scan(&s.ID, &s.StartedAt, &s.ExpiresAt, &s.StoppedAt, &s.Driver, &s.SampleRate, &s.Label, &s.Samples, &s.LastProfileAt); err != nil {
			return nil, fmt.Errorf("scan profiling session: %w", err)
		}
		sessions = append(sessions, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate profiling sessions: %w", err)
	}
	return sessions, nil
}

func (p *Postgres) StartProfilingSession(ctx context.Context, session ProfilingSession) (*ProfilingSession, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin profiling session: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, profilingLockID); err != nil {
		return nil, fmt.Errorf("lock profiling session: %w", err)
	}
	// Replace any currently active session so starting from the dashboard is
	// always a single, unambiguous action.
	if _, err := tx.Exec(ctx, `
		UPDATE profiling_sessions
		SET stopped_at = $1
		WHERE stopped_at IS NULL`, session.StartedAt); err != nil {
		return nil, fmt.Errorf("stop previous profiling session: %w", err)
	}
	row := tx.QueryRow(ctx, `
		INSERT INTO profiling_sessions (session_id, started_at, expires_at, driver, sample_rate, label)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING session_id, started_at, expires_at, stopped_at, driver, sample_rate, label, samples, last_profile_at`,
		session.ID, session.StartedAt, session.ExpiresAt, session.Driver, session.SampleRate, session.Label)
	created, err := scanProfilingSession(row)
	if err != nil {
		return nil, fmt.Errorf("start profiling session: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit profiling session: %w", err)
	}
	return created, nil
}

func (p *Postgres) StopProfilingSession(ctx context.Context, now time.Time) (*ProfilingSession, error) {
	if err := p.expireProfilingSessions(ctx, now); err != nil {
		return nil, fmt.Errorf("expire profiling sessions: %w", err)
	}
	row := p.pool.QueryRow(ctx, `
		UPDATE profiling_sessions
		SET stopped_at = $1
		WHERE stopped_at IS NULL
		RETURNING session_id, started_at, expires_at, stopped_at, driver, sample_rate, label, samples, last_profile_at`, now)
	s, err := scanProfilingSession(row)
	if err != nil {
		return nil, fmt.Errorf("stop profiling session: %w", err)
	}
	return s, nil
}

func (p *Postgres) IngestProfile(ctx context.Context, profile ProfileIngest) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin profile ingest: %w", err)
	}
	defer tx.Rollback(ctx)

	var expiresAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT expires_at FROM profiling_sessions
		WHERE session_id = $1 AND stopped_at IS NULL
		FOR UPDATE`, profile.SessionID).Scan(&expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrProfilingInactive
	}
	if err != nil {
		return fmt.Errorf("load profiling session: %w", err)
	}
	received := profile.Received
	if received.IsZero() {
		received = time.Now().UTC()
	}
	if !expiresAt.After(received) {
		return ErrProfilingInactive
	}

	weight := profile.Weight
	if weight <= 0 || weight > 10000 {
		weight = 1
	}
	ts := profile.Timestamp
	if ts.IsZero() {
		ts = received
	}
	bucket := ts.UTC().Truncate(time.Minute)

	batch := &pgx.Batch{}
	queued := 0
	for _, edge := range profile.Edges {
		if edge.Function == "" || queued >= 1000 {
			continue
		}
		batch.Queue(`
			INSERT INTO profile_rollups
				(bucket_start, session_id, pod, route, parent, function, calls, wall_ms, cpu_ms, mem_bytes)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (bucket_start, session_id, pod, route, parent, function) DO UPDATE SET
				calls = profile_rollups.calls + EXCLUDED.calls,
				wall_ms = profile_rollups.wall_ms + EXCLUDED.wall_ms,
				cpu_ms = profile_rollups.cpu_ms + EXCLUDED.cpu_ms,
				mem_bytes = profile_rollups.mem_bytes + EXCLUDED.mem_bytes`,
			bucket, profile.SessionID, profile.Pod, profile.Route, edge.Parent, edge.Function,
			edge.Calls*weight, edge.WallMs*weight, edge.CpuMs*weight, edge.MemBytes*weight)
		queued++
	}
	if queued > 0 {
		br := tx.SendBatch(ctx, batch)
		var firstErr error
		for i := 0; i < queued; i++ {
			if _, err := br.Exec(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if err := br.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		if firstErr != nil {
			return fmt.Errorf("insert profile edges: %w", firstErr)
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE profiling_sessions
		SET samples = samples + 1,
		    last_profile_at = CASE
		        WHEN last_profile_at IS NULL OR last_profile_at < $2 THEN $2
		        ELSE last_profile_at
		    END
		WHERE session_id = $1`, profile.SessionID, ts.UTC()); err != nil {
		return fmt.Errorf("update profiling session samples: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit profile ingest: %w", err)
	}
	return nil
}

func (p *Postgres) ProfilingReport(ctx context.Context, q ProfilingQuery) (*ProfilingReport, error) {
	args := []any{q.SessionID, q.From, q.To}
	filters := ""
	if q.Route != "" {
		args = append(args, q.Route)
		filters += fmt.Sprintf(" AND route = $%d", len(args))
	}
	if q.Pod != "" {
		args = append(args, q.Pod)
		filters += fmt.Sprintf(" AND pod = $%d", len(args))
	}
	rows, err := p.pool.Query(ctx, `
		SELECT parent, function,
		       SUM(calls), SUM(wall_ms), SUM(cpu_ms), SUM(mem_bytes)
		FROM profile_rollups
		WHERE session_id = $1 AND bucket_start >= $2 AND bucket_start < $3`+filters+`
		GROUP BY parent, function
		ORDER BY SUM(cpu_ms) DESC, SUM(wall_ms) DESC
		LIMIT 4000`, args...)
	if err != nil {
		return nil, fmt.Errorf("profile edges query: %w", err)
	}
	defer rows.Close()

	type acc struct {
		calls, wall, cpu, mem float64
	}
	edges := make([]ProfileEdge, 0, 128)
	incoming := make(map[string]*acc)
	outgoing := make(map[string]*acc)
	for rows.Next() {
		var edge ProfileEdge
		if err := rows.Scan(&edge.Parent, &edge.Function, &edge.Calls, &edge.WallMs, &edge.CpuMs, &edge.MemBytes); err != nil {
			return nil, fmt.Errorf("scan profile edge: %w", err)
		}
		edges = append(edges, edge)
		in := incoming[edge.Function]
		if in == nil {
			in = &acc{}
			incoming[edge.Function] = in
		}
		in.calls += edge.Calls
		in.wall += edge.WallMs
		in.cpu += edge.CpuMs
		in.mem += edge.MemBytes
		if edge.Parent != "" {
			out := outgoing[edge.Parent]
			if out == nil {
				out = &acc{}
				outgoing[edge.Parent] = out
			}
			out.wall += edge.WallMs
			out.cpu += edge.CpuMs
			out.mem += edge.MemBytes
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate profile edges: %w", err)
	}

	functions := make([]FunctionStat, 0, len(incoming))
	var totals ProfilingTotals
	for name, in := range incoming {
		if name == "" {
			continue
		}
		out := outgoing[name]
		var outWall, outCpu, outMem float64
		if out != nil {
			outWall, outCpu, outMem = out.wall, out.cpu, out.mem
		}
		selfWall := maxZero(in.wall - outWall)
		selfCpu := maxZero(in.cpu - outCpu)
		selfMem := maxZero(in.mem - outMem)
		functions = append(functions, FunctionStat{
			Function:          name,
			Calls:             in.calls,
			InclusiveWallMs:   in.wall,
			SelfWallMs:        selfWall,
			InclusiveCpuMs:    in.cpu,
			SelfCpuMs:         selfCpu,
			InclusiveMemBytes: in.mem,
			SelfMemBytes:      selfMem,
		})
		totals.WallMs += in.wall
		totals.CpuMs += in.cpu
		totals.MemBytes += in.mem
		totals.Calls += in.calls
	}
	// Self totals are the sum of self values across all functions; they match
	// root inclusive time in a well-formed profile and stay stable when only
	// part of the call tree was captured.
	var selfTotals ProfilingTotals
	for i := range functions {
		selfTotals.WallMs += functions[i].SelfWallMs
		selfTotals.CpuMs += functions[i].SelfCpuMs
		selfTotals.MemBytes += functions[i].SelfMemBytes
	}
	if selfTotals.WallMs > 0 || selfTotals.CpuMs > 0 || selfTotals.MemBytes > 0 {
		totals = selfTotals
	}
	for i := range functions {
		f := &functions[i]
		f.SelfWallShare = safeRatio(f.SelfWallMs, totals.WallMs)
		f.SelfCpuShare = safeRatio(f.SelfCpuMs, totals.CpuMs)
		f.SelfMemShare = safeRatio(f.SelfMemBytes, totals.MemBytes)
		f.InclusiveWallShare = safeRatio(f.InclusiveWallMs, totals.WallMs)
		f.InclusiveCpuShare = safeRatio(f.InclusiveCpuMs, totals.CpuMs)
		f.InclusiveMemShare = safeRatio(f.InclusiveMemBytes, totals.MemBytes)
	}
	sort.Slice(functions, func(i, j int) bool {
		if functions[i].SelfCpuMs != functions[j].SelfCpuMs {
			return functions[i].SelfCpuMs > functions[j].SelfCpuMs
		}
		if functions[i].SelfWallMs != functions[j].SelfWallMs {
			return functions[i].SelfWallMs > functions[j].SelfWallMs
		}
		return functions[i].Function < functions[j].Function
	})
	return &ProfilingReport{Edges: edges, Functions: functions, Totals: totals}, nil
}

func maxZero(v float64) float64 {
	if v < 0 {
		return 0
	}
	return v
}

func safeRatio(value, total float64) float64 {
	if total <= 0 {
		return 0
	}
	return value / total
}
