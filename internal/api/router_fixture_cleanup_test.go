package api

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// cleanupTestRouter gives the fixture ownership of constructor-started workers.
// Register immediately after construction, before request assertions can fail.
func cleanupTestRouter(t *testing.T, router *Router) {
	t.Helper()
	t.Cleanup(func() {
		if router.agentExecServer != nil {
			router.agentExecServer.Shutdown()
		}
		router.shutdownBackgroundWorkers()
		router.ShutdownResourceStores()
		router.ShutdownRBAC()
	})
}

func TestRouterFixtureCleanupCancelsLifecycle(t *testing.T) {
	var router *Router
	workerDone := make(chan struct{})
	t.Run("fixture", func(t *testing.T) {
		cfg := &config.Config{DataPath: t.TempDir()}
		router = newTestRouter(t, cfg, nil, nil, nil, nil, "test")
		cleanupTestRouter(t, router)
		router.startLifecycleWorker(func() {
			<-router.lifecycleCtx.Done()
			close(workerDone)
		})
	})
	// Also clean up after a regression so the proof itself cannot leak.
	defer router.shutdownBackgroundWorkers()
	defer router.ShutdownResourceStores()
	defer router.ShutdownRBAC()
	select {
	case <-router.lifecycleCtx.Done():
	default:
		t.Fatal("router lifecycle remains active after fixture cleanup")
	}
	select {
	case <-workerDone:
	default:
		t.Fatal("router lifecycle worker was not joined by fixture cleanup")
	}
}

// NewRouter binds the process-wide session, CSRF and recovery token stores to
// its data directory, and production handlers reach them through package
// globals. Once a fixture stops, another test that is still running can sign in
// or issue a CSRF token. Those stores save synchronously, so the write must not
// land in the stopped fixture's directory while t.TempDir removes it. That race
// failed parallel websocket subtests with "TempDir RemoveAll cleanup: directory
// not empty" on 2-core runners.
func TestRouterFixtureCleanupReleasesProcessAuthStores(t *testing.T) {
	// The parent owns the directory so the check outlives the fixture.
	dataPath := filepath.Join(t.TempDir(), "router-data")
	t.Run("fixture", func(t *testing.T) {
		router := newTestRouter(t, &config.Config{DataPath: dataPath}, nil, nil, nil, nil, "test")
		cleanupTestRouter(t, router)
	})
	// Stand in for the fixture's TempDir removal.
	if err := os.RemoveAll(dataPath); err != nil {
		t.Fatal(err)
	}

	const session = "synthetic-released-fixture-session"
	GetSessionStore().CreateSession(session, time.Hour, "fixture", "127.0.0.1", "operator")
	t.Cleanup(func() { GetSessionStore().DeleteSession(session) })
	if GetCSRFStore().GenerateCSRFToken(session) == "" {
		t.Fatal("CSRF token was not issued")
	}
	if _, err := GetRecoveryTokenStore().GenerateRecoveryToken(time.Minute, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(dataPath); !os.IsNotExist(err) {
		entries, _ := os.ReadDir(dataPath)
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("process auth stores wrote %v into a stopped fixture's data directory (lstat: %v)", names, err)
	}
}
