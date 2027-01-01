package metrics

import (
	"testing"
	"time"
)

func TestStoreKeepsHistoryWhileTheClockIsFarAhead(t *testing.T) {
	config := DefaultConfig(t.TempDir())
	store, err := NewStore(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	if err := store.WaitForMaintenance(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	// To the store, a clock that is a year ahead looks like history that
	// stopped a year ago.
	store.WriteBatchSync([]WriteMetric{{ResourceType: "vm", ResourceID: "100", MetricType: "cpu", Value: 1, Timestamp: time.Now().AddDate(-1, 0, 0), Tier: TierDaily}})
	kept := func() bool {
		t.Helper()
		_, ok := store.getMaxTimestampForTier(TierDaily)
		return ok
	}

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if store, err = NewStore(config); err != nil {
		t.Fatal(err)
	}
	if err := store.WaitForMaintenance(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if !kept() {
		t.Error("a start with the clock far ahead deleted the history")
	}

	// The clock leaps while Pulse runs: an hour passes, and it shows a year.
	store.retentionCheckedAt = time.Now().Add(-time.Hour)
	store.retentionCheckedWall = time.Now().AddDate(-1, 0, 0)
	store.retentionPass()
	if !kept() {
		t.Error("a leap of the clock deleted the history")
	}

	// It has not been corrected by the next pass, so it was right.
	store.retentionPass()
	if kept() {
		t.Error("expired history is never deleted")
	}
}
