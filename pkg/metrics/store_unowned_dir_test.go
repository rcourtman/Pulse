//go:build unix

package metrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Kubernetes hands Pulse a volume that root owns and the pulse group can write
// to. Metric history has to be kept there too, and found again after a restart.
func TestDefaultConfigKeepsHistoryInDataDirOwnedByAnotherUser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to give the data directory another owner")
	}
	dataDir := t.TempDir()
	if err := os.Chown(dataDir, 12345, os.Getegid()); err != nil {
		t.Skipf("cannot change owner: %v", err)
	}

	store, err := NewStore(DefaultConfig(dataDir))
	if err != nil {
		t.Fatalf("open store in a data directory owned by another user: %v", err)
	}
	now := time.Now()
	store.WriteBatchSync([]WriteMetric{{ResourceType: "vm", ResourceID: "v", MetricType: "cpu", Value: 42, Timestamp: now, Tier: TierRaw}})
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	// The volume keeps its history when it later becomes Pulse's own.
	if err := os.Chown(dataDir, os.Geteuid(), os.Getegid()); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(DefaultConfig(dataDir))
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer reopened.Close()
	points, err := reopened.Query("vm", "v", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil || len(points) != 1 {
		t.Fatalf("history after reopen = %v, %v; want the one stored point", points, err)
	}
}

// Pulse v5 wrote metrics.db straight onto the volume. That file cannot be opened
// there any more, so its history has to move with it, unsaved log included.
func TestDefaultConfigMovesDatabaseOutOfUnownedDataDir(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to give the data directory another owner")
	}
	dataDir := t.TempDir()
	store, err := NewStore(DefaultConfig(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	store.WriteBatchSync([]WriteMetric{{ResourceType: "vm", ResourceID: "v", MetricType: "cpu", Value: 42, Timestamp: now, Tier: TierRaw}})
	// Copy the files while the store is open: the point is still in the log,
	// as after a kill.
	killed := t.TempDir()
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(filepath.Join(dataDir, "metrics.db"+suffix))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(killed, "metrics.db"+suffix), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// An earlier start was cut off after it had moved only the log.
	if err := os.Mkdir(filepath.Join(killed, "metrics"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(killed, "metrics.db-wal"), filepath.Join(killed, "metrics", "metrics.db-wal")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(killed, 12345, os.Getegid()); err != nil {
		t.Skipf("cannot change owner: %v", err)
	}

	moved, err := NewStore(DefaultConfig(killed))
	if err != nil {
		t.Fatalf("open the database of an older version: %v", err)
	}
	defer moved.Close()
	points, err := moved.Query("vm", "v", "cpu", now.Add(-time.Minute), now.Add(time.Minute), 0)
	if err != nil || len(points) != 1 {
		t.Fatalf("history after the move = %v, %v; want the one stored point", points, err)
	}
}

func TestDefaultConfigKeepsExistingDatabasePath(t *testing.T) {
	dataDir := t.TempDir()
	path := filepath.Join(dataDir, "metrics.db")
	if got := DefaultConfig(dataDir).DBPath; got != path {
		t.Fatalf("path in an owned directory = %q, want %q", got, path)
	}
}
