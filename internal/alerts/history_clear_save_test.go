package alerts

import (
	"os"
	"runtime"
	"testing"
	"time"
)

// A save keeps the snapshot it took while it retries a failed write. Clearing
// the history must not let that snapshot reach the disk afterwards.
func TestClearAllHistoryIsNotUndoneByASaveInProgress(t *testing.T) {
	t.Parallel()
	hm := newTestHistoryManager(t)
	hm.AddAlert(Alert{ID: "old", Type: "cpu", StartTime: time.Now()})

	// Without its directory the first write fails and the save waits to retry.
	if err := os.RemoveAll(hm.dataDir); err != nil {
		t.Fatal(err)
	}
	saved := make(chan error, 1)
	go func() { saved <- hm.saveHistory() }()
	for hm.saveMu.TryLock() {
		hm.saveMu.Unlock()
		runtime.Gosched()
	}
	if err := os.MkdirAll(hm.dataDir, alertsDirPerm); err != nil {
		t.Fatal(err)
	}
	if err := hm.ClearAllHistory(); err != nil {
		t.Fatal(err)
	}
	<-saved

	if data, err := os.ReadFile(hm.historyFile); !os.IsNotExist(err) {
		t.Fatalf("cleared history is back on disk: %s (%v)", data, err)
	}
}
