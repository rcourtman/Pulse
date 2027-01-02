package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// The setup token is removed once a login is configured, in whatever way.
func TestSetupTokenIsRemovedWhenLoginIsConfiguredOutsideSetup(t *testing.T) {
	resetPersistentAuthStoresForTests()
	t.Cleanup(resetPersistentAuthStoresForTests)
	dir := t.TempDir()
	cfg := &config.Config{DataPath: dir, ConfigPath: dir}
	tokenPath := filepath.Join(dir, bootstrapTokenFilename)
	start := func() {
		resetPersistentAuthStoresForTests()
		newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
	}

	start()
	stale, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatalf("first start saved no setup token: %v", err)
	}

	cfg.AuthUser, cfg.AuthPass = "admin", "$2a$10$abcdefghijklmnopqrstuuWbqNQ4zvQZ6xJ0yT9kq0m8lYc3b9Q1W"
	start()
	if _, err := os.Stat(tokenPath); !os.IsNotExist(err) {
		t.Errorf("unused setup token is still on disk after a login was configured (stat err=%v)", err)
	}

	cfg.AuthUser, cfg.AuthPass = "", ""
	start()
	if fresh, err := os.ReadFile(tokenPath); err != nil || string(fresh) == string(stale) {
		t.Errorf("the old setup token became valid again (read err=%v)", err)
	}
}
