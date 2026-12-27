package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const partitionLockID int64 = 741902562

type partitionSpec struct {
	table         string
	defaultRetain int
}

var partitionSpecs = []partitionSpec{
	{table: "request_rollups", defaultRetain: 30},
	{table: "sql_rollups", defaultRetain: 30},
	{table: "request_samples", defaultRetain: 7},
	{table: "profile_rollups", defaultRetain: 7},
	{table: "pod_metrics", defaultRetain: 30},
}

// The collector only needs today and the next few days. Migration 0001 seeds a
// wider initial window; re-running IF NOT EXISTS here is cheap and keeps the
// boundary rolling forward even if the collector is restarted around midnight.
var ensureOffsets = []int{-1, 0, 1, 2, 3}

func utcDay(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

func partitionName(table string, day time.Time) string {
	return table + "_" + utcDay(day).Format("20060102")
}

// partitionDay parses table_YYYYMMDD names back into the partition's UTC day.
func partitionDay(table, relation string) (time.Time, bool) {
	prefix := table + "_"
	if !strings.HasPrefix(relation, prefix) {
		return time.Time{}, false
	}
	day, err := time.Parse("20060102", strings.TrimPrefix(relation, prefix))
	if err != nil {
		return time.Time{}, false
	}
	return day.UTC(), true
}

// EnsurePartitions creates daily partitions around now. It is safe to call
// concurrently from every collector pod; a transaction advisory lock guards
// the CREATE TABLE IF NOT EXISTS ... PARTITION OF statements.
func EnsurePartitions(ctx context.Context, pool *pgxpool.Pool, now time.Time) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin partition maintenance: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, partitionLockID); err != nil {
		return fmt.Errorf("take partition lock: %w", err)
	}

	base := utcDay(now)
	for _, offset := range ensureOffsets {
		day := base.AddDate(0, 0, offset)
		next := day.AddDate(0, 0, 1)
		from := day.Format("2006-01-02") + " 00:00:00+00"
		to := next.Format("2006-01-02") + " 00:00:00+00"
		for _, spec := range partitionSpecs {
			stmt := fmt.Sprintf(
				`CREATE TABLE IF NOT EXISTS %s PARTITION OF %s FOR VALUES FROM ('%s') TO ('%s')`,
				pgx.Identifier{partitionName(spec.table, day)}.Sanitize(),
				pgx.Identifier{spec.table}.Sanitize(),
				from,
				to,
			)
			if _, err := tx.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("ensure partition %s: %w", partitionName(spec.table, day), err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit partition maintenance: %w", err)
	}
	return nil
}

// DropOldPartitions drops daily partitions older than the configured retention.
// Partitions are matched exactly as table_YYYYMMDD children in the current
// schema, so unrelated tables are never touched.
func DropOldPartitions(ctx context.Context, pool *pgxpool.Pool, now time.Time, rollupRetentionDays, sampleRetentionDays int) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin partition cleanup: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, partitionLockID); err != nil {
		return fmt.Errorf("take partition lock: %w", err)
	}

	base := utcDay(now)
	for _, spec := range partitionSpecs {
		retention := spec.defaultRetain
		switch spec.table {
		case "request_samples", "profile_rollups":
			if sampleRetentionDays > 0 {
				retention = sampleRetentionDays
			}
		default:
			if rollupRetentionDays > 0 {
				retention = rollupRetentionDays
			}
		}
		cutoff := base.AddDate(0, 0, -retention)

		rows, err := tx.Query(ctx, `
			SELECT c.relname
			FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = current_schema()
			  AND c.relkind = 'r'
			  AND c.relname LIKE $1`, spec.table+"_%")
		if err != nil {
			return fmt.Errorf("list partitions for %s: %w", spec.table, err)
		}
		var old []string
		for rows.Next() {
			var relation string
			if err := rows.Scan(&relation); err != nil {
				rows.Close()
				return fmt.Errorf("scan partition for %s: %w", spec.table, err)
			}
			day, ok := partitionDay(spec.table, relation)
			if ok && day.Before(cutoff) {
				old = append(old, relation)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate partitions for %s: %w", spec.table, err)
		}
		rows.Close()

		for _, relation := range old {
			if _, err := tx.Exec(ctx, `DROP TABLE IF EXISTS `+pgx.Identifier{relation}.Sanitize()); err != nil {
				return fmt.Errorf("drop old partition %s: %w", relation, err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit partition cleanup: %w", err)
	}
	return nil
}
