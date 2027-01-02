package api

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

func TestBuildSeriesFromPointsWindowFollowsLocalDays(t *testing.T) {
	completed := time.Date(2026, 1, 1, 16, 0, 0, 0, time.UTC)
	from := time.Date(2026, 1, 1, 15, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 1, 22, 0, 0, 0, time.UTC)
	series := buildSeriesFromPoints(
		[]recovery.RecoveryPoint{{ID: "p1", Mode: recovery.ModeLocal, CompletedAt: &completed}},
		recovery.ListPointsOptions{From: &from, To: &to}, 600)
	if len(series) != 1 || series[0].Day != "2026-01-02" || series[0].Total != 1 {
		t.Fatalf("series = %+v, want one 2026-01-02 bucket with total 1", series)
	}
}
