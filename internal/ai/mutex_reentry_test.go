package ai

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/lockreentry"
)

// Go mutexes are not reentrant, and a nested RLock only deadlocks once a
// writer queues between the two reads. Intelligence.GetResourceIntelligence
// used to hold Intelligence.mu.RLock across a call to a helper that took the
// same read lock again, so a queued SetSubsystems writer could stall
// GET /api/ai/intelligence?resource_id=... and every later reader of the
// lock, the same class of stall as #5089 in monitoring. This guard covers every mutex
// field declared in internal/ai and its subpackages, so a new path that
// re-acquires a held lock fails here rather than as a hung request.
//
// The check is static and conservative; see package lockreentry for what it
// follows. If it reports a path, either release the lock before the call or
// call a lock-free variant that documents the caller holds the lock.
func TestAIMutexesAreNotReacquiredWhileHeld(t *testing.T) {
	dirs := aiPackageDirs(t)
	guards := 0
	acquiring := 0
	seen := map[string]bool{}
	for _, dir := range dirs {
		pkg, err := lockreentry.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, guard := range pkg.Guards() {
			guards++
			name := guard.Type + "." + guard.Field
			if dir != "." {
				name = filepath.ToSlash(dir) + ":" + name
			}
			res, err := pkg.Analyze(guard)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			acquiring += res.Acquiring
			seen[name] = true
			if name == "Intelligence.mu" && (res.LockSites < 10 || res.Acquiring < 10) {
				t.Errorf("Intelligence.mu: %d lock sites and %d acquiring functions; the analysis is no longer seeing Intelligence's locking", res.LockSites, res.Acquiring)
			}
			if len(res.Violations) == 0 {
				continue
			}
			prefix := ""
			if dir != "." {
				prefix = filepath.ToSlash(dir) + "/"
			}
			lines := make([]string, len(res.Violations))
			for i, v := range res.Violations {
				lines[i] = "  " + prefix + v.String()
			}
			t.Errorf("%s is acquired again while held:\n%s", name, strings.Join(lines, "\n"))
		}
	}
	// Floors keep the guard from passing vacuously if package discovery or
	// call tracking regresses. At the time of writing the tree had 23
	// packages, 51 mutex fields and 867 acquiring functions, 19 of the fields
	// in package ai itself.
	if len(dirs) < 15 {
		t.Fatalf("found %d packages under internal/ai, expected the ai package and its subpackages", len(dirs))
	}
	if guards < 40 || acquiring < 600 {
		t.Fatalf("found %d mutex fields and %d acquiring functions, expected the ai service, patrol, chat and store locks", guards, acquiring)
	}
	for _, want := range []string{"Intelligence.mu", "Service.mu", "PatrolService.mu", "FindingsStore.mu", "chat:Service.mu"} {
		if !seen[want] {
			t.Errorf("%s was not discovered", want)
		}
	}
	t.Logf("checked %d mutex fields in %d packages, %d acquiring functions in total", guards, len(dirs), acquiring)
}

// aiPackageDirs lists this directory and every subdirectory that holds
// non-test Go files, relative to the package directory.
func aiPackageDirs(t *testing.T) []string {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if path != "." && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_")) {
			return filepath.SkipDir
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
				dirs = append(dirs, path)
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
