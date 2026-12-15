package lockreentry

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The monitoring (#6848) and AI (#6882) guards cover the two packages where a
// nested acquisition has already stalled Pulse: #5089 stopped Proxmox polling
// and alert evaluation for ten hours while /api/health stayed green, and
// #6860 stalled resource intelligence reads behind a queued writer. Every
// other package was unguarded, including the alert manager, the notification
// queue, the WebSocket hub and the unified resource registry that each poll
// passes through. This guard runs the same static check over every mutex field
// in every other package of the module, so a new nested acquisition anywhere
// fails here instead of as a hung poll, alert or request.
//
// The check is static and conservative; see package lockreentry for what it
// follows. If it reports a path, either release the lock before the call or
// call a lock-free variant that documents the caller holds the lock.
func TestRepositoryMutexesAreNotReacquiredWhileHeld(t *testing.T) {
	root := moduleRoot(t)
	dirs := repositoryPackageDirs(t, root)
	guards, acquiring := 0, 0
	seen := map[string]Result{}
	for _, dir := range dirs {
		pkg, err := Load(filepath.Join(root, dir))
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		for _, guard := range pkg.Guards() {
			guards++
			name := dir + ":" + guard.Type + "." + guard.Field
			res, err := pkg.Analyze(guard)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			acquiring += res.Acquiring
			seen[name] = res
			if len(res.Violations) == 0 {
				continue
			}
			lines := make([]string, len(res.Violations))
			for i, v := range res.Violations {
				lines[i] = "  " + dir + "/" + v.String()
			}
			t.Errorf("%s is acquired again while held:\n%s", name, strings.Join(lines, "\n"))
		}
	}

	// Floors keep the guard from passing vacuously if discovery or call
	// tracking regresses. At the time of writing these were 152 packages
	// with 258 mutex fields and 4,244 acquiring functions.
	if len(dirs) < 100 {
		t.Fatalf("found %d packages outside the separately guarded trees, expected the module's cmd, internal and pkg packages", len(dirs))
	}
	if guards < 200 || acquiring < 3000 {
		t.Fatalf("found %d mutex fields and %d acquiring functions, expected the alert, notification, API and resource locks", guards, acquiring)
	}
	// The locks every poll and alert passes through must be seen with their
	// call graph, not merely declared. Counts at the time of writing are in
	// parentheses (lock sites/acquiring functions).
	for _, want := range []struct {
		name               string
		sites, acquiringFn int
	}{
		{"internal/alerts:Manager.mu", 100, 100},                  // 188/232
		{"internal/notifications:NotificationManager.mu", 40, 50}, // 71/97
		{"internal/notifications:NotificationQueue.mu", 30, 40},   // 55/68
		{"internal/websocket:Hub.mu", 10, 15},                     // 22/29
		{"internal/unifiedresources:ResourceRegistry.mu", 30, 70}, // 57/135
		{"internal/unifiedresources:MonitorAdapter.mu", 8, 35},    // 15/71
		{"internal/hostagent:CommandClient.connMu", 8, 15},        // 18/30
	} {
		res, ok := seen[want.name]
		if !ok {
			t.Errorf("%s was not discovered", want.name)
			continue
		}
		if res.LockSites < want.sites || res.Acquiring < want.acquiringFn {
			t.Errorf("%s: %d lock sites and %d acquiring functions; the analysis is no longer seeing its locking", want.name, res.LockSites, res.Acquiring)
		}
	}
	t.Logf("checked %d mutex fields in %d packages, %d acquiring functions in total", guards, len(dirs), acquiring)
}

// moduleRoot finds the directory holding this module's go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// repositoryPackageDirs lists, relative to root, every directory of this
// module that holds non-test Go files, except the separately guarded ones,
// testdata, hidden and underscore directories, node_modules and nested
// modules.
func repositoryPackageDirs(t *testing.T, root string) []string {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel != "." {
			name := d.Name()
			if name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
		}
		// internal/ai/mutex_reentry_test.go guards that tree, subpackages
		// included. internal/monitoring/mutex_reentry_test.go guards only
		// its own package, so its subpackages stay here. Each violation is
		// then reported once, by the test with that package's floors.
		if rel == "internal/ai" {
			return filepath.SkipDir
		}
		if rel == "internal/monitoring" {
			return nil
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
				dirs = append(dirs, rel)
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return dirs
}
