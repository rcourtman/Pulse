package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_EnvOverrides_Comprehensive(t *testing.T) {
	// Clear relevant env vars
	vars := []string{
		"PULSE_DATA_DIR",
		"BACKUP_POLLING_CYCLES",
		"BACKUP_POLLING_INTERVAL",
		"PVE_POLLING_INTERVAL",
		"ENABLE_TEMPERATURE_MONITORING",
		"PULSE_AUTH_HIDE_LOCAL_LOGIN",
		"PULSE_DISABLE_DOCKER_UPDATE_ACTIONS",
		"PULSE_ENABLE_PROXMOX_GUEST_DOCKER_DETECTION",
		"ENABLE_BACKUP_POLLING",
		"ADAPTIVE_POLLING_ENABLED",
		"ADAPTIVE_POLLING_BASE_INTERVAL",
		"ADAPTIVE_POLLING_MIN_INTERVAL",
		"ADAPTIVE_POLLING_MAX_INTERVAL",
		"GUEST_METADATA_MIN_REFRESH_INTERVAL",
		"GUEST_METADATA_REFRESH_JITTER",
	}
	for _, v := range vars {
		t.Setenv(v, "")
	}

	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	// Set overrides
	t.Setenv("BACKUP_POLLING_CYCLES", "20")
	t.Setenv("BACKUP_POLLING_INTERVAL", "30s")
	t.Setenv("PVE_POLLING_INTERVAL", "15s")
	t.Setenv("ENABLE_TEMPERATURE_MONITORING", "false")
	t.Setenv("PULSE_AUTH_HIDE_LOCAL_LOGIN", "true")
	t.Setenv("PULSE_DISABLE_DOCKER_UPDATE_ACTIONS", "true")
	t.Setenv("PULSE_ENABLE_PROXMOX_GUEST_DOCKER_DETECTION", "true")
	t.Setenv("PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY", "true")
	t.Setenv("PULSE_PROXMOX_GUEST_DOCKER_INVENTORY_VMIDS", "101,102")
	t.Setenv("ENABLE_BACKUP_POLLING", "false")
	t.Setenv("ADAPTIVE_POLLING_ENABLED", "true")
	t.Setenv("ADAPTIVE_POLLING_BASE_INTERVAL", "20s")
	t.Setenv("ADAPTIVE_POLLING_MIN_INTERVAL", "10s")
	t.Setenv("ADAPTIVE_POLLING_MAX_INTERVAL", "10m")
	t.Setenv("GUEST_METADATA_MIN_REFRESH_INTERVAL", "1m")
	t.Setenv("GUEST_METADATA_REFRESH_JITTER", "5s")

	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, 20, cfg.BackupPollingCycles)
	assert.Equal(t, 30*time.Second, cfg.BackupPollingInterval)
	assert.Equal(t, 15*time.Second, cfg.PVEPollingInterval)
	assert.False(t, cfg.TemperatureMonitoringEnabled)
	assert.True(t, cfg.HideLocalLogin)
	assert.True(t, cfg.DisableDockerUpdateActions)
	assert.True(t, cfg.EnableProxmoxGuestDockerDetection)
	assert.True(t, cfg.EnableProxmoxGuestDockerInventory)
	assert.Equal(t, "101,102", cfg.ProxmoxGuestDockerInventoryVMIDs)
	assert.True(t, cfg.EnvOverrides["PULSE_ENABLE_PROXMOX_GUEST_DOCKER_DETECTION"])
	assert.True(t, cfg.EnvOverrides["PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY"])
	assert.True(t, cfg.EnvOverrides["PULSE_PROXMOX_GUEST_DOCKER_INVENTORY_VMIDS"])
	assert.False(t, cfg.EnableBackupPolling)
	assert.True(t, cfg.AdaptivePollingEnabled)
	assert.Equal(t, 20*time.Second, cfg.AdaptivePollingBaseInterval)
	assert.Equal(t, 10*time.Second, cfg.AdaptivePollingMinInterval)
	assert.Equal(t, 10*time.Minute, cfg.AdaptivePollingMaxInterval)
	assert.Equal(t, 1*time.Minute, cfg.GuestMetadataMinRefreshInterval)
	assert.Equal(t, 5*time.Second, cfg.GuestMetadataRefreshJitter)
}

func TestLoad_EnvOverrides_InvalidValues(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	// Set invalid overrides
	t.Setenv("BACKUP_POLLING_CYCLES", "abc")
	t.Setenv("BACKUP_POLLING_INTERVAL", "invalid")
	t.Setenv("PVE_POLLING_INTERVAL", "5s") // Below min
	t.Setenv("ENABLE_TEMPERATURE_MONITORING", "maybe")
	t.Setenv("GUEST_METADATA_MIN_REFRESH_INTERVAL", "0s")

	cfg, err := Load()
	require.NoError(t, err)

	// Should fall back to defaults
	assert.Equal(t, 10, cfg.BackupPollingCycles)
	assert.Equal(t, 10*time.Second, cfg.PVEPollingInterval) // Default
	assert.True(t, cfg.TemperatureMonitoringEnabled)        // Default
}

func TestLoad_EnvOverrides_NegativeValues(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	t.Setenv("BACKUP_POLLING_CYCLES", "-5")
	t.Setenv("BACKUP_POLLING_INTERVAL", "-10s")
	t.Setenv("GUEST_METADATA_REFRESH_JITTER", "-1s")

	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, 10, cfg.BackupPollingCycles)
}

func TestLoad_EnvOverrides_BackupPolling_Alternative(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	t.Setenv("ENABLE_BACKUP_POLLING", "0")
	cfg, err := Load()
	require.NoError(t, err)
	assert.False(t, cfg.EnableBackupPolling)

	t.Setenv("ENABLE_BACKUP_POLLING", "yes")
	cfg, err = Load()
	require.NoError(t, err)
	assert.True(t, cfg.EnableBackupPolling)
}

func TestLoad_EnvOverrides_AdaptivePolling_Alternative(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	t.Setenv("ADAPTIVE_POLLING_ENABLED", "off")
	cfg, err := Load()
	require.NoError(t, err)
	assert.False(t, cfg.AdaptivePollingEnabled)
}

func TestLoad_EnvOverrides_PBSAndPMG(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", tempDir)

	t.Setenv("PBS_POLLING_INTERVAL", "45s")
	t.Setenv("PMG_POLLING_INTERVAL", "120")

	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, 45*time.Second, cfg.PBSPollingInterval)
	assert.Equal(t, 120*time.Second, cfg.PMGPollingInterval)
}

func TestLoad_EnvOverrides_DockerUpdateActionsCanonicalOnly(t *testing.T) {
	t.Run("canonical env var", func(t *testing.T) {
		tempDir := t.TempDir()
		t.Setenv("PULSE_DATA_DIR", tempDir)
		t.Setenv("PULSE_DISABLE_DOCKER_UPDATE_ACTIONS", "true")

		cfg, err := Load()
		require.NoError(t, err)
		assert.True(t, cfg.DisableDockerUpdateActions)
		assert.True(t, cfg.EnvOverrides["disableDockerUpdateActions"])
		assert.True(t, cfg.EnvOverrides["PULSE_DISABLE_DOCKER_UPDATE_ACTIONS"])
	})

	t.Run("legacy aliases ignored", func(t *testing.T) {
		tempDir := t.TempDir()
		t.Setenv("PULSE_DATA_DIR", tempDir)
		t.Setenv("DISABLE_DOCKER_UPDATE_ACTIONS", "true")
		t.Setenv("PULSE_HIDE_DOCKER_UPDATE_ACTIONS", "true")
		t.Setenv("HIDE_DOCKER_UPDATE_ACTIONS", "true")

		cfg, err := Load()
		require.NoError(t, err)
		assert.False(t, cfg.DisableDockerUpdateActions)
		assert.False(t, cfg.EnvOverrides["disableDockerUpdateActions"])
		assert.False(t, cfg.EnvOverrides["PULSE_DISABLE_DOCKER_UPDATE_ACTIONS"])
	})
}

func TestLoad_EnvOverrides_ProxmoxGuestDockerDetectionOptIn(t *testing.T) {
	t.Run("defaults disabled", func(t *testing.T) {
		t.Setenv("PULSE_DATA_DIR", t.TempDir())

		cfg, err := Load()
		require.NoError(t, err)
		assert.False(t, cfg.EnableProxmoxGuestDockerDetection)
		assert.False(t, cfg.EnableProxmoxGuestDockerInventory)
		assert.Empty(t, cfg.ProxmoxGuestDockerInventoryVMIDs)
		assert.False(t, cfg.EnvOverrides["PULSE_ENABLE_PROXMOX_GUEST_DOCKER_DETECTION"])
		assert.False(t, cfg.EnvOverrides["PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY"])
		assert.False(t, cfg.EnvOverrides["PULSE_PROXMOX_GUEST_DOCKER_INVENTORY_VMIDS"])
	})

	t.Run("canonical env var", func(t *testing.T) {
		t.Setenv("PULSE_DATA_DIR", t.TempDir())
		t.Setenv("PULSE_ENABLE_PROXMOX_GUEST_DOCKER_DETECTION", "true")
		t.Setenv("PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY", "true")
		t.Setenv("PULSE_PROXMOX_GUEST_DOCKER_INVENTORY_VMIDS", "201")

		cfg, err := Load()
		require.NoError(t, err)
		assert.True(t, cfg.EnableProxmoxGuestDockerDetection)
		assert.True(t, cfg.EnableProxmoxGuestDockerInventory)
		assert.Equal(t, "201", cfg.ProxmoxGuestDockerInventoryVMIDs)
		assert.True(t, cfg.EnvOverrides["PULSE_ENABLE_PROXMOX_GUEST_DOCKER_DETECTION"])
		assert.True(t, cfg.EnvOverrides["PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY"])
		assert.True(t, cfg.EnvOverrides["PULSE_PROXMOX_GUEST_DOCKER_INVENTORY_VMIDS"])
	})

	t.Run("invalid value ignored", func(t *testing.T) {
		t.Setenv("PULSE_DATA_DIR", t.TempDir())
		t.Setenv("PULSE_ENABLE_PROXMOX_GUEST_DOCKER_DETECTION", "maybe")
		t.Setenv("PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY", "maybe")

		cfg, err := Load()
		require.NoError(t, err)
		assert.False(t, cfg.EnableProxmoxGuestDockerDetection)
		assert.False(t, cfg.EnableProxmoxGuestDockerInventory)
		assert.False(t, cfg.EnvOverrides["PULSE_ENABLE_PROXMOX_GUEST_DOCKER_DETECTION"])
		assert.False(t, cfg.EnvOverrides["PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY"])
	})
}

func TestLoad_EnvOverrides_InvalidFrontendPortIgnored(t *testing.T) {
	t.Run("invalid FRONTEND_PORT", func(t *testing.T) {
		t.Setenv("PULSE_DATA_DIR", t.TempDir())
		t.Setenv("FRONTEND_PORT", "-1")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 7655, cfg.FrontendPort)
	})

	t.Run("legacy PORT honored as fallback", func(t *testing.T) {
		t.Setenv("PULSE_DATA_DIR", t.TempDir())
		t.Setenv("PORT", "8080")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 8080, cfg.FrontendPort)
		assert.True(t, cfg.EnvOverrides["FRONTEND_PORT"])
	})

	t.Run("FRONTEND_PORT wins over legacy PORT", func(t *testing.T) {
		t.Setenv("PULSE_DATA_DIR", t.TempDir())
		t.Setenv("FRONTEND_PORT", "9090")
		t.Setenv("PORT", "8080")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 9090, cfg.FrontendPort)
	})

	t.Run("invalid legacy PORT ignored", func(t *testing.T) {
		t.Setenv("PULSE_DATA_DIR", t.TempDir())
		t.Setenv("PORT", "not-a-port")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 7655, cfg.FrontendPort)
	})
}

func TestLoad_EnvOverrides_AdaptivePollingNonPositiveIgnored(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	t.Setenv("ADAPTIVE_POLLING_BASE_INTERVAL", "0s")
	t.Setenv("ADAPTIVE_POLLING_MIN_INTERVAL", "-10s")
	t.Setenv("ADAPTIVE_POLLING_MAX_INTERVAL", "0s")

	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, 10*time.Second, cfg.AdaptivePollingBaseInterval)
	assert.Equal(t, 5*time.Second, cfg.AdaptivePollingMinInterval)
	assert.Equal(t, 5*time.Minute, cfg.AdaptivePollingMaxInterval)
}

func TestLoad_EnvOverrides_ConnectionTimeoutParsing(t *testing.T) {
	t.Run("duration value", func(t *testing.T) {
		t.Setenv("PULSE_DATA_DIR", t.TempDir())
		t.Setenv("CONNECTION_TIMEOUT", "5m")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 5*time.Minute, cfg.ConnectionTimeout)
	})

	t.Run("non-positive numeric ignored", func(t *testing.T) {
		t.Setenv("PULSE_DATA_DIR", t.TempDir())
		t.Setenv("CONNECTION_TIMEOUT", "0")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 60*time.Second, cfg.ConnectionTimeout)
	})
}

func TestLoadHonorsLegacyBackendHost(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	t.Setenv("BIND_ADDRESS", "")
	t.Setenv("BACKEND_HOST", "127.0.0.1")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BindAddress != "127.0.0.1" {
		t.Fatalf("BindAddress = %q, want the legacy BACKEND_HOST address", cfg.BindAddress)
	}

	t.Setenv("BIND_ADDRESS", "127.0.0.2")
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	if cfg.BindAddress != "127.0.0.2" {
		t.Fatalf("BindAddress = %q, want BIND_ADDRESS to win", cfg.BindAddress)
	}
}

func TestBackendHostOnlyAppliesToServersThatCameToV6WithIt(t *testing.T) {
	load := func(t *testing.T, dir string) string {
		t.Helper()
		t.Setenv("PULSE_DATA_DIR", dir)
		t.Setenv("BIND_ADDRESS", "")
		t.Setenv("BACKEND_HOST", "127.0.0.1")
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		return cfg.BindAddress
	}
	touch := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"deploy.db", filepath.Join("resources", "unified_resources.db")} {
		t.Run(name, func(t *testing.T) {
			used := t.TempDir()
			touch(t, filepath.Join(used, name))
			if got := load(t, used); got == "127.0.0.1" {
				t.Fatal("a server that already ran v6 changed its listen address")
			}

			upgraded := filepath.Join(t.TempDir(), "not", "created", "yet")
			if got := load(t, upgraded); got != "127.0.0.1" {
				t.Fatalf("first start: BindAddress = %q", got)
			}
			touch(t, filepath.Join(upgraded, name))
			if got := load(t, upgraded); got != "127.0.0.1" {
				t.Fatalf("second start: BindAddress = %q", got)
			}
		})
	}
}
