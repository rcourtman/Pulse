package lockreentry

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePackage(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fixture.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

const fixtureHeader = `package fixture

import "sync"

type Monitor struct {
	mu      sync.RWMutex
	clients map[string]int
}
`

func analyze(t *testing.T, body string) Result {
	t.Helper()
	res, err := Analyze(writePackage(t, fixtureHeader+body), Guard{Type: "Monitor", Field: "mu"})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// The shape of Pulse #5089: a reader holds Monitor.mu.RLock and, through a
// generic package helper, calls a method that takes the same read lock.
func TestAnalyzeReportsTransitiveRecursiveRLock(t *testing.T) {
	res := analyze(t, `
func (m *Monitor) clientKey(name string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_ = m.clients[name]
	return name
}

func (m *Monitor) healthKey(name string) string { return m.clientKey(name) }

func statuses[C comparable](m *Monitor, names []string) map[string]bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string]bool{}
	for _, n := range names {
		out[m.healthKey(n)] = true
	}
	return out
}
`)
	if len(res.Violations) != 1 {
		t.Fatalf("violations = %v, want exactly one", res.Violations)
	}
	v := res.Violations[0]
	if v.Function != "statuses" || v.Held != "RLock" {
		t.Fatalf("violation = %+v", v)
	}
	if got := strings.Join(v.Path, " -> "); got != "Monitor.healthKey -> Monitor.clientKey" {
		t.Fatalf("path = %q", got)
	}
	if !strings.HasPrefix(v.Position, "fixture.go:") {
		t.Fatalf("position = %q, want package-relative", v.Position)
	}
}

func TestAnalyzeReportsDirectSecondLock(t *testing.T) {
	res := analyze(t, `
func (m *Monitor) set() {
	m.mu.Lock()
	m.mu.RLock()
	m.mu.RUnlock()
	m.mu.Unlock()
}
`)
	if len(res.Violations) != 1 || res.Violations[0].Held != "Lock" || len(res.Violations[0].Path) != 0 {
		t.Fatalf("violations = %+v", res.Violations)
	}
}

func TestAnalyzeAcceptsSafePatterns(t *testing.T) {
	res := analyze(t, `
func (m *Monitor) get(name string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.clients[name]
}

// Copy under the lock, release, then call into other locking methods.
func (m *Monitor) snapshotThenCall() int {
	m.mu.RLock()
	names := make([]string, 0, len(m.clients))
	for n := range m.clients {
		names = append(names, n)
	}
	m.mu.RUnlock()
	total := 0
	for _, n := range names {
		total += m.get(n)
	}
	return total
}

// Lock-held helpers that do not lock are fine to call.
func (m *Monitor) countLocked() int { return len(m.clients) }

func (m *Monitor) count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.countLocked()
}

// Goroutines and closures run outside the held region.
func (m *Monitor) async() {
	m.mu.Lock()
	defer m.mu.Unlock()
	go m.get("x")
	f := func() int { return m.get("y") }
	_ = f
}

// A different value of the same type has a different mutex.
func (m *Monitor) other(o *Monitor) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return o.get("z")
}
`)
	if len(res.Violations) != 0 {
		t.Fatalf("violations = %v, want none", res.Violations)
	}
	if res.Acquiring != 5 {
		t.Fatalf("acquiring = %d, want get, snapshotThenCall, count, async, other", res.Acquiring)
	}
}

// A helper that drops the caller's lock around a slow call hands it back
// before returning, so calling it while holding is not a re-entry, but a
// locking call it makes before dropping is.
func TestAnalyzeCallerHeldHelpers(t *testing.T) {
	res := analyze(t, `
func (m *Monitor) get(name string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.clients[name]
}

func (m *Monitor) refreshLocked() {
	m.mu.Unlock()
	_ = m.get("a")
	m.mu.Lock()
}

func (m *Monitor) badLocked() {
	_ = m.get("b")
	m.mu.Unlock()
	m.mu.Lock()
}

func (m *Monitor) refresh() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshLocked()
}
`)
	if len(res.Violations) != 1 || res.Violations[0].Function != "Monitor.badLocked" {
		t.Fatalf("violations = %+v, want only Monitor.badLocked", res.Violations)
	}
}

func TestAnalyzeRejectsUnknownGuard(t *testing.T) {
	dir := writePackage(t, fixtureHeader)
	if _, err := Analyze(dir, Guard{Type: "Monitor", Field: "missing"}); err == nil {
		t.Fatal("expected an error for a field the type does not declare")
	}
	if _, err := Analyze(dir, Guard{Type: "Absent", Field: "mu"}); err == nil {
		t.Fatal("expected an error for a type the package does not declare")
	}
}

func TestGuardsListsMutexFields(t *testing.T) {
	pkg, err := Load(writePackage(t, `package fixture

import "sync"

type A struct {
	mu        sync.RWMutex
	cache, ui sync.Mutex
	shared    *sync.Mutex
	sync.Mutex
	once      sync.Once
}

type B struct{ mu sync.Mutex }
`))
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(pkg.Guards())
	want := "[{A cache} {A mu} {A shared} {A ui} {B mu}]"
	if got != want {
		t.Fatalf("guards = %s, want %s", got, want)
	}
}
