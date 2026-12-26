package config

import (
	"os"
	"path/filepath"
	"testing"
)

// loadWatcherForLogin loads the configuration as the server does at startup and
// returns the watcher that later reloads act on.
func loadWatcherForLogin(t *testing.T, envUser, envPass, envFile string) (*ConfigWatcher, *Config, string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PULSE_DATA_DIR", dir)
	t.Setenv("PULSE_AUTH_CONFIG_DIR", "")
	for key, value := range map[string]string{"PULSE_AUTH_USER": envUser, "PULSE_AUTH_PASS": envPass} {
		// Setenv first so the original value is restored after the test.
		t.Setenv(key, value)
		if value == "" {
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	envPath := filepath.Join(dir, ".env")
	if envFile != "" {
		writeLoginEnvFile(t, envPath, envFile)
	}
	cfg, err := LoadWithoutLoggingInit()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	cw, err := NewConfigWatcher(cfg)
	if err != nil {
		t.Fatalf("watcher: %v", err)
	}
	t.Cleanup(cw.Stop)
	return cw, cfg, envPath
}

func writeLoginEnvFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func testLoginHash(t *testing.T, password string) string {
	t.Helper()
	hash, err := normalizeEnvAuthPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func assertLogin(t *testing.T, cfg *Config, user, pass string) {
	t.Helper()
	if cfg.AuthUser != user || cfg.AuthPass != pass {
		t.Fatalf("login = %q (password matches: %v), want %q", cfg.AuthUser, cfg.AuthPass == pass, user)
	}
	if os.Getenv("PULSE_AUTH_USER") != user || os.Getenv("PULSE_AUTH_PASS") != pass {
		t.Fatalf("environment login = %q (password matches: %v), want %q",
			os.Getenv("PULSE_AUTH_USER"), os.Getenv("PULSE_AUTH_PASS") == pass, user)
	}
}

func TestConfigWatcher_ReloadKeepsDeploymentLogin(t *testing.T) {
	hash := testLoginHash(t, "synthetic-deployment-password")

	t.Run("no .env file", func(t *testing.T) {
		cw, cfg, _ := loadWatcherForLogin(t, "admin", hash, "")
		cw.ReloadConfig()
		assertLogin(t, cfg, "admin", hash)
	})
	for name, content := range map[string]string{
		"unrelated setting": "PULSE_UNRELATED=1\n",
		"empty login":       "PULSE_AUTH_USER=\nPULSE_AUTH_PASS=''\n",
	} {
		t.Run(name, func(t *testing.T) {
			cw, cfg, envPath := loadWatcherForLogin(t, "admin", hash, "")
			writeLoginEnvFile(t, envPath, content)
			cw.ReloadConfig()
			assertLogin(t, cfg, "admin", hash)
		})
	}

	// A login saved by Pulse still takes over, and losing that file must not
	// bring back a password that was changed, or leave no login at all.
	t.Run("saved login then removed", func(t *testing.T) {
		changed := testLoginHash(t, "synthetic-changed-password")
		cw, cfg, envPath := loadWatcherForLogin(t, "admin", hash, "")
		writeLoginEnvFile(t, envPath, "PULSE_AUTH_USER='owner'\nPULSE_AUTH_PASS='"+changed+"'\n")
		cw.ReloadConfig()
		assertLogin(t, cfg, "owner", changed)
		if err := os.Remove(envPath); err != nil {
			t.Fatal(err)
		}
		cw.ReloadConfig()
		assertLogin(t, cfg, "owner", changed)
	})

	// The installer's systemd unit reads .env into the process environment, so
	// removing that login takes a restart instead of opening the server.
	t.Run("systemd reads .env", func(t *testing.T) {
		cw, cfg, envPath := loadWatcherForLogin(t, "admin", hash, "PULSE_AUTH_USER='admin'\nPULSE_AUTH_PASS='"+hash+"'\n")
		writeLoginEnvFile(t, envPath, "PULSE_UNRELATED=1\n")
		cw.ReloadConfig()
		assertLogin(t, cfg, "admin", hash)
	})

	// The login can also come from a .env other than the watched one.
	t.Run("another .env", func(t *testing.T) {
		_, cfg, _ := loadWatcherForLogin(t, "", "", "PULSE_AUTH_USER='admin'\nPULSE_AUTH_PASS='"+hash+"'\n")
		watched := t.TempDir()
		t.Setenv("PULSE_AUTH_CONFIG_DIR", watched)
		cw, err := NewConfigWatcher(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cw.Stop)
		writeLoginEnvFile(t, filepath.Join(watched, ".env"), "PULSE_UNRELATED=1\n")
		cw.ReloadConfig()
		assertLogin(t, cfg, "admin", hash)
	})

	// First-run reset clears the running login itself. A reload afterwards must
	// not bring it back.
	t.Run("reset stays reset", func(t *testing.T) {
		cw, cfg, _ := loadWatcherForLogin(t, "admin", hash, "")
		cfg.AuthUser, cfg.AuthPass = "", ""
		_ = os.Unsetenv("PULSE_AUTH_USER")
		_ = os.Unsetenv("PULSE_AUTH_PASS")
		cw.ReloadConfig()
		assertLogin(t, cfg, "", "")
	})
}

// A login that came from .env can still be taken away by editing the file.
func TestConfigWatcher_ReloadRemovesEnvFileLogin(t *testing.T) {
	hash := testLoginHash(t, "synthetic-file-password")
	cw, cfg, envPath := loadWatcherForLogin(t, "", "", "PULSE_AUTH_USER='admin'\nPULSE_AUTH_PASS='"+hash+"'\n")
	assertLogin(t, cfg, "admin", hash)
	writeLoginEnvFile(t, envPath, "PULSE_UNRELATED=1\n")
	cw.ReloadConfig()
	assertLogin(t, cfg, "", "")
}
