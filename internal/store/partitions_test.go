package store

import (
	"slices"
	"testing"
	"time"
)

func TestPartitionNameAndParse(t *testing.T) {
	day := time.Date(2026, 12, 27, 23, 59, 59, 0, time.FixedZone("x", 3*3600))
	// partitionName normalises to the UTC day.
	if got := partitionName("request_rollups", day); got != "request_rollups_20261227" {
		t.Fatalf("partitionName = %q", got)
	}
	got, ok := partitionDay("request_rollups", "request_rollups_20261227")
	if !ok || !got.Equal(time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("partitionDay = %s, %v", got, ok)
	}
	for _, bad := range []string{"request_rollups", "request_rollups_latest", "request_rollups_20261227_extra", "sql_rollups_20261227", "request_rollups_20261340"} {
		if _, ok := partitionDay("request_rollups", bad); ok {
			t.Fatalf("partitionDay accepted %q", bad)
		}
	}
}

func TestEnsureOffsetsCoverTodayAndNextTwoDays(t *testing.T) {
	if !slices.Contains(ensureOffsets, 0) || !slices.Contains(ensureOffsets, 1) || !slices.Contains(ensureOffsets, 2) {
		t.Fatalf("ensureOffsets = %v, must cover today, tomorrow and day+2", ensureOffsets)
	}
	seen := map[string]bool{}
	for _, spec := range partitionSpecs {
		seen[spec.table] = true
	}
	for _, table := range []string{"request_rollups", "sql_rollups", "request_samples", "pod_metrics"} {
		if !seen[table] {
			t.Fatalf("partitionSpecs missing %s", table)
		}
	}
}
