package unifiedresources

import (
	"os"
	"path/filepath"
	"testing"
)

// An organization's store from before the per-organization directories may have
// been left with a write-ahead log, as a killed Pulse leaves it. That log holds
// the newest records, so the first start must read it. Later starts must not:
// by then it is older than the store, and SQLite would write its pages back.
func TestLegacyStoreLogIsAppliedOnlyOnce(t *testing.T) {
	t.Parallel()
	const orgID = "org-a"

	// Copy the files of an open store: its records are still in the log.
	old, err := NewSQLiteResourceStore(t.TempDir(), orgID)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := old.AddLink(ResourceLink{ResourceA: "old-a", ResourceB: "old-b", PrimaryID: "old-a"}); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	legacy := filepath.Join(dataDir, "resources", legacyResourceStoreFileName(orgID))
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(old.dbPath + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(legacy+suffix, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	links := func(add ...ResourceLink) map[string]bool {
		t.Helper()
		store, err := NewSQLiteResourceStore(dataDir, orgID)
		if err != nil {
			t.Fatal(err)
		}
		for _, link := range add {
			if err := store.AddLink(link); err != nil {
				t.Fatal(err)
			}
		}
		saved, err := store.GetLinks()
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, link := range saved {
			found[link.ResourceA] = true
		}
		return found
	}

	if found := links(ResourceLink{ResourceA: "new-a", ResourceB: "new-b", PrimaryID: "new-a"}); !found["old-a"] {
		t.Fatalf("first start lost the records in the log: %v", found)
	}
	for start := 2; start <= 3; start++ {
		if found := links(); !found["old-a"] || !found["new-a"] {
			t.Fatalf("start %d has links %v, want the old and the new one", start, found)
		}
	}
}

// A start that was killed while copying leaves the log without the store. The
// next start copies both again.
func TestInterruptedLegacyStoreCopyIsRepeated(t *testing.T) {
	t.Parallel()
	const orgID = "org-a"
	dataDir := t.TempDir()
	old, err := NewSQLiteResourceStore(t.TempDir(), orgID)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.AddLink(ResourceLink{ResourceA: "old-a", ResourceB: "old-b", PrimaryID: "old-a"}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(old.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	path := resourceDBPath(dataDir, orgID)
	legacy := filepath.Join(dataDir, "resources", legacyResourceStoreFileName(orgID))
	for name, content := range map[string][]byte{
		legacy:                       data,
		path + legacyStoreCopySuffix: data[:len(data)/2],
		path + "-wal":                []byte("cut short"),
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := NewSQLiteResourceStore(dataDir, orgID)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if saved, err := store.GetLinks(); err != nil || len(saved) != 1 {
		t.Fatalf("links = %v, %v; want the one saved before the upgrade", saved, err)
	}
	if _, err := os.Stat(path + legacyStoreCopySuffix); !os.IsNotExist(err) {
		t.Fatalf("partial copy is still there: %v", err)
	}
}

// A store that cannot be copied stops the start. Going on would leave an empty
// store in its place for good.
func TestUnreadableLegacyStoreIsReported(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "resources", legacyResourceStoreFileName("org-a")), 0o700); err != nil {
		t.Fatal(err)
	}
	if store, err := NewSQLiteResourceStore(dataDir, "org-a"); err == nil {
		_ = store.Close()
		t.Fatal("opened an empty store over one that could not be read")
	}
	if _, err := os.Stat(resourceDBPath(dataDir, "org-a")); !os.IsNotExist(err) {
		t.Fatalf("a store was left behind: %v", err)
	}
}
