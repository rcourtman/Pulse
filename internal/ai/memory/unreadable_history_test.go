package memory

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// A history file that could not be loaded must survive the first new record,
// which saves the whole store over it.
func TestUnreadableHistorySurvivesTheNextRecord(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		fileName string
		record   func(dir string)
	}{
		{
			name:     "incidents",
			fileName: incidentHistoryFileName,
			record: func(dir string) {
				store := NewIncidentStore(IncidentStoreConfig{DataDir: dir})
				store.RecordAlertFired(&alerts.Alert{ID: "cpu-1", Type: "cpu"})
				store.flush()
			},
		},
		{
			name:     "remediations",
			fileName: remediationHistoryFileName,
			record: func(dir string) {
				_ = NewRemediationLog(RemediationLogConfig{DataDir: dir}).Log(RemediationRecord{ResourceID: "vm-1", Action: "restart"})
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, tc.fileName)
			original := `[{"id":"old"},{"id":`
			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}

			tc.record(dir)

			if _, err := os.Stat(path); err != nil {
				t.Fatalf("new record not saved: %v", err)
			}
			kept, _ := filepath.Glob(path + ".corrupt-*")
			if len(kept) != 1 {
				t.Fatalf("unreadable history kept as %v, want one copy", kept)
			}
			if got, err := os.ReadFile(kept[0]); err != nil || string(got) != original {
				t.Fatalf("kept copy = %q, %v", got, err)
			}
		})
	}
}
