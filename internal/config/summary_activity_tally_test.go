package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestSummaryActivityTallyCountsOpensInItsOwnFile(t *testing.T) {
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	now := time.Now().UTC()
	for _, at := range []time.Time{now, now, now.AddDate(0, 0, -40)} {
		if err := persistence.RecordSummaryActivity(config.SummaryActivityOpen, at); err != nil {
			t.Fatalf("record open at %s: %v", at, err)
		}
	}

	tally, err := persistence.LoadSummaryActivityTally()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := tally.CountSince(config.SummaryActivityOpen, now.AddDate(0, 0, -30)); got != 2 {
		t.Fatalf("opens in 30 days = %d, want 2", got)
	}
	mapTally, err := persistence.LoadInfrastructureMapActivityTally()
	if err != nil {
		t.Fatalf("load map tally: %v", err)
	}
	if got := mapTally.CountSince(config.InfrastructureMapActivityOpen, time.Time{}); got != 0 {
		t.Fatalf("opening Summary counted as %d map opens", got)
	}
}

func TestSummaryActivityTallyHoldsNothingElse(t *testing.T) {
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	for _, activity := range []string{"", "export", "guest-101"} {
		if err := persistence.RecordSummaryActivity(activity, time.Now().UTC()); err == nil {
			t.Fatalf("activity %q was accepted", activity)
		}
	}
	path := filepath.Join(dir, "summary_activity_tally.json")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a refused activity wrote the tally: %v", err)
	}

	day := time.Now().UTC().Format("2006-01-02")
	if err := os.WriteFile(path, []byte(`{"version":1,"daily":{"open":{"`+day+`":2},"payroll-vm":{"`+day+`":9}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tally, err := persistence.LoadSummaryActivityTally()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(tally.Daily) != 1 || tally.CountSince(config.SummaryActivityOpen, time.Time{}) != 2 {
		t.Fatalf("unexpected tally after load: %+v", tally.Daily)
	}
}
