package memory

import (
	"os"
	"path/filepath"
	"testing"
)

// The next alert saves the incident history, which used to replace a damaged
// file together with the notes people had written.
func TestDamagedIncidentHistoryIsKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, incidentHistoryFileName)
	damaged := `[{"id":"one","events":[{"summary":"replaced the PSU"`
	if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewIncidentStore(IncidentStoreConfig{DataDir: dir})
	if err := store.saveToDisk(); err != nil {
		t.Fatal(err)
	}

	kept, err := filepath.Glob(path + ".corrupt-*")
	if err != nil || len(kept) != 1 {
		t.Fatalf("damaged file was not kept: %v %v", kept, err)
	}
	if data, err := os.ReadFile(kept[0]); err != nil || string(data) != damaged {
		t.Fatalf("kept file = %q, %v", data, err)
	}
}
