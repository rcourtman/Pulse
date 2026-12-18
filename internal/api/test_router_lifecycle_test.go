package api

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
	"weak"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/websocket"
)

// newTestRouter builds a Router and stops what it owns when the test ends.
// NewRouter starts rate limiters, pollers and store workers whose goroutines
// keep the whole Router reachable until they are stopped, so a test that drops
// its Router still holds it for the rest of the package run.
//
// Register t.TempDir and t.Setenv before calling this: cleanups run last-in
// first-out, and the workers may still write to the data directory as they stop.
// The cleanup also moves the process-wide auth stores off the data directory,
// so other tests still running cannot write into it after this one ends.
func newTestRouter(t testing.TB, cfg *config.Config, monitor *monitoring.Monitor, mtMonitor *monitoring.MultiTenantMonitor, wsHub *websocket.Hub, reloadFunc func() error, serverVersion string) *Router {
	t.Helper()
	router := NewRouter(cfg, monitor, mtMonitor, wsHub, reloadFunc, serverVersion)
	router.WaitTopologyInit()
	t.Cleanup(func() {
		router.WaitTopologyObservers()
		router.WaitTopologyInit()
		router.ShutdownBackgroundWorkers()
		router.ShutdownResourceStores()
		router.ShutdownRBAC()
		if cfg != nil {
			releaseProcessAuthStores(cfg.DataPath)
		}
	})
	return router
}

// packageAuthStores hold the process-wide session, CSRF and recovery token
// stores in the package's own data directory, which lives until TestMain
// returns. TestMain builds them without installing them.
var packageAuthStores struct {
	dataPath string
	session  *SessionStore
	csrf     *CSRFTokenStore
	recovery *RecoveryTokenStore
}

func initPackageAuthStores(dataPath string) {
	packageAuthStores.dataPath = dataPath
	packageAuthStores.session = NewSessionStore(dataPath)
	// The CSRF and recovery stores have no constructor apart from their
	// installer. Build them through it, then leave the globals unset as before.
	packageAuthStores.csrf = ensureCSRFStore(dataPath)
	csrfStoreMu.Lock()
	csrfStore, csrfStoreDataPath = nil, ""
	csrfStoreMu.Unlock()
	packageAuthStores.recovery = ensureRecoveryTokenStore(dataPath)
	recoveryStoreMu.Lock()
	recoveryStore, recoveryStoreDataPath = nil, ""
	recoveryStoreMu.Unlock()
}

// releaseProcessAuthStores hands the process-wide auth stores to the package
// stores when they are still bound to a stopped Router's data directory.
// NewRouter binds them to the newest Router, and handlers reach them through
// package globals, so without this a parallel test that signs in or issues a
// CSRF token writes into a directory that t.TempDir is removing. The swap
// happens under each store's own lock, so a Router built meanwhile keeps its
// binding. A handed-over package store may already be shut down: that only
// stops its periodic worker, and its synchronous saves still land in the
// package directory.
func releaseProcessAuthStores(dataPath string) {
	dataPath = strings.TrimSpace(dataPath)
	pkg := packageAuthStores
	if dataPath == "" || pkg.dataPath == "" || dataPath == pkg.dataPath {
		return
	}
	var stopped []interface{ Shutdown() }

	sessionStoreMu.Lock()
	if sessionStore != nil && sessionStoreDataPath == dataPath {
		stopped = append(stopped, sessionStore)
		sessionStore, sessionStoreDataPath = pkg.session, pkg.dataPath
	}
	sessionStoreMu.Unlock()

	csrfStoreMu.Lock()
	if csrfStore != nil && csrfStoreDataPath == dataPath {
		stopped = append(stopped, csrfStore)
		csrfStore, csrfStoreDataPath = pkg.csrf, pkg.dataPath
	}
	csrfStoreMu.Unlock()

	recoveryStoreMu.Lock()
	if recoveryStore != nil && recoveryStoreDataPath == dataPath {
		stopped = append(stopped, recoveryStore)
		recoveryStore, recoveryStoreDataPath = pkg.recovery, pkg.dataPath
	}
	recoveryStoreMu.Unlock()

	// Join their final saves before the directory goes.
	for _, store := range stopped {
		store.Shutdown()
	}
}

// A worker that outlives its Router pins everything the Router built. This is
// the production shutdown path too, so a new worker has to join it.
func TestStoppedRouterBecomesUnreachable(t *testing.T) {
	var built weak.Pointer[Router]
	t.Run("build", func(t *testing.T) {
		built = weak.Make(newTestRouter(t, &config.Config{DataPath: t.TempDir()}, nil, nil, nil, nil, "test"))
	})

	deadline := time.Now().Add(10 * time.Second)
	for built.Value() != nil {
		if time.Now().After(deadline) {
			t.Fatal("Router stayed reachable after its workers stopped")
		}
		runtime.GC()
		time.Sleep(20 * time.Millisecond)
	}
}

// A direct NewRouter call in this package's tests leaks its Router until the
// test binary exits, which is what grew the package's peak memory past the
// release runner's limit.
func TestPackageTestsBuildRoutersThroughLifecycleHelper(t *testing.T) {
	t.Parallel()
	const helperFile = "test_router_lifecycle_test.go"
	direct := regexp.MustCompile(`(^|[^.\w])NewRouter\(`)

	paths, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatalf("list test files: %v", err)
	}
	for _, path := range paths {
		if path == helperFile {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if packageClause(string(src)) == "package api" && direct.Match(src) {
			t.Errorf("%s calls NewRouter directly; use newTestRouter so the Router stops with the test", path)
		}
	}
}

func packageClause(src string) string {
	for _, line := range strings.Split(src, "\n") {
		if strings.HasPrefix(line, "package ") {
			return line
		}
	}
	return ""
}
