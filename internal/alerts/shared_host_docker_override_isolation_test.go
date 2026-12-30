package alerts

import (
	"encoding/json"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestSharedHostAndDockerHostOverridesStayIndependent(t *testing.T) {
	t.Parallel()

	const sharedID = "unified-box-1"
	host := models.Host{
		ID:          sharedID,
		Hostname:    "unified-box",
		DisplayName: "unified-box",
		Status:      "offline",
	}
	dockerHost := models.DockerHost{
		ID:          sharedID,
		AgentID:     sharedID,
		Hostname:    "unified-box",
		DisplayName: "unified-box",
		Status:      "offline",
	}
	hostAlertKey := canonicalConnectivityStateID(hostResourceID(sharedID))
	dockerAlertKey := canonicalConnectivityStateID(DockerHostResourceID(sharedID))

	newUnifiedManager := func(t *testing.T, overrides map[string]ThresholdConfig) *Manager {
		t.Helper()
		m := newTestManager(t)
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.DisableAllAgents = false
		cfg.DisableAllAgentsOffline = false
		cfg.DisableAllDockerHosts = false
		cfg.DisableAllDockerHostsOffline = false
		cfg.Overrides = overrides
		m.UpdateConfig(cfg)
		return m
	}

	triggerBothOffline := func(m *Manager) {
		for range 3 {
			m.HandleHostOffline(host)
			m.HandleDockerHostOffline(dockerHost)
		}
	}

	t.Run("scoped machine DisableConnectivity silences only machine offline", func(t *testing.T) {
		t.Parallel()
		m := newUnifiedManager(t, map[string]ThresholdConfig{
			hostResourceID(sharedID): {DisableConnectivity: true},
		})

		triggerBothOffline(m)

		assertAlertMissing(t, m, hostAlertKey)
		testRequireActiveAlert(t, m, dockerAlertKey)
	})

	t.Run("scoped machine Disabled silences only machine offline", func(t *testing.T) {
		t.Parallel()
		m := newUnifiedManager(t, map[string]ThresholdConfig{
			hostResourceID(sharedID): {Disabled: true},
		})

		triggerBothOffline(m)

		assertAlertMissing(t, m, hostAlertKey)
		testRequireActiveAlert(t, m, dockerAlertKey)
	})

	t.Run("scoped docker DisableConnectivity silences only docker offline", func(t *testing.T) {
		t.Parallel()
		m := newUnifiedManager(t, map[string]ThresholdConfig{
			DockerHostResourceID(sharedID): {DisableConnectivity: true},
		})

		triggerBothOffline(m)

		testRequireActiveAlert(t, m, hostAlertKey)
		assertAlertMissing(t, m, dockerAlertKey)
	})

	t.Run("scoped docker Disabled silences only docker offline", func(t *testing.T) {
		t.Parallel()
		m := newUnifiedManager(t, map[string]ThresholdConfig{
			DockerHostResourceID(sharedID): {Disabled: true},
		})

		triggerBothOffline(m)

		testRequireActiveAlert(t, m, hostAlertKey)
		assertAlertMissing(t, m, dockerAlertKey)
	})

	t.Run("legacy bare Disabled from upgrade silences machine without silencing docker offline", func(t *testing.T) {
		t.Parallel()
		m := newUnifiedManager(t, map[string]ThresholdConfig{
			sharedID: {Disabled: true},
		})

		triggerBothOffline(m)

		assertAlertMissing(t, m, hostAlertKey)
		testRequireActiveAlert(t, m, dockerAlertKey)
	})

	t.Run("legacy bare DisableConnectivity is preserved unless scoped override takes precedence", func(t *testing.T) {
		t.Parallel()
		m := newUnifiedManager(t, map[string]ThresholdConfig{
			sharedID: {DisableConnectivity: true},
		})

		triggerBothOffline(m)
		assertAlertMissing(t, m, hostAlertKey)
		assertAlertMissing(t, m, dockerAlertKey)

		// Adding a scoped docker override takes precedence over the legacy bare key.
		cfg := m.GetConfig()
		cfg.Overrides[DockerHostResourceID(sharedID)] = ThresholdConfig{}
		m.UpdateConfig(cfg)

		triggerBothOffline(m)
		assertAlertMissing(t, m, hostAlertKey)
		testRequireActiveAlert(t, m, dockerAlertKey)

		// Adding a scoped machine override also takes precedence over the legacy bare key.
		cfg = m.GetConfig()
		cfg.Overrides[hostResourceID(sharedID)] = ThresholdConfig{}
		cfg.Overrides[DockerHostResourceID(sharedID)] = ThresholdConfig{DisableConnectivity: true}
		m.UpdateConfig(cfg)

		triggerBothOffline(m)
		testRequireActiveAlert(t, m, hostAlertKey)
		assertAlertMissing(t, m, dockerAlertKey)
	})

	t.Run("UpdateConfig re-evaluation resolves only the disabled side on shared ID", func(t *testing.T) {
		t.Parallel()
		m := newUnifiedManager(t, map[string]ThresholdConfig{})

		triggerBothOffline(m)
		testRequireActiveAlert(t, m, hostAlertKey)
		testRequireActiveAlert(t, m, dockerAlertKey)

		// Turning off Machine general Alerts (legacy bare form) must resolve
		// host-offline while keeping docker-host-offline open.
		cfg := m.GetConfig()
		cfg.Overrides = map[string]ThresholdConfig{
			sharedID: {Disabled: true},
		}
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, hostAlertKey)
		testRequireActiveAlert(t, m, dockerAlertKey)

		// Re-enable machine and raise both again, then disable via scoped machine offline.
		cfg = m.GetConfig()
		cfg.Overrides = map[string]ThresholdConfig{}
		m.UpdateConfig(cfg)
		triggerBothOffline(m)
		testRequireActiveAlert(t, m, hostAlertKey)
		testRequireActiveAlert(t, m, dockerAlertKey)

		cfg = m.GetConfig()
		cfg.Overrides = map[string]ThresholdConfig{
			hostResourceID(sharedID): {DisableConnectivity: true},
		}
		m.UpdateConfig(cfg)
		assertAlertMissing(t, m, hostAlertKey)
		testRequireActiveAlert(t, m, dockerAlertKey)

		// Re-enable machine, strip hostId metadata from the persisted docker
		// alert, and disable docker offline via legacy bare DisableConnectivity
		// and scoped docker DisableConnectivity.
		cfg = m.GetConfig()
		cfg.Overrides = map[string]ThresholdConfig{}
		m.UpdateConfig(cfg)
		triggerBothOffline(m)
		testRequireActiveAlert(t, m, hostAlertKey)
		testRequireActiveAlert(t, m, dockerAlertKey)

		m.mu.Lock()
		if alert, ok := m.getActiveAlertNoLock(dockerAlertKey); ok && alert != nil {
			delete(alert.Metadata, "hostId")
		}
		m.mu.Unlock()

		cfg = m.GetConfig()
		cfg.Overrides = map[string]ThresholdConfig{
			DockerHostResourceID(sharedID): {DisableConnectivity: true},
		}
		m.UpdateConfig(cfg)
		testRequireActiveAlert(t, m, hostAlertKey)
		assertAlertMissing(t, m, dockerAlertKey)
	})

	t.Run("HoldSilentDockerHostAlerts still holds docker offline when machine Alerts is disabled", func(t *testing.T) {
		t.Parallel()
		m := newUnifiedManager(t, map[string]ThresholdConfig{})

		triggerBothOffline(m)
		dockerAlert := testRequireActiveAlert(t, m, dockerAlertKey)
		if !dockerAlert.HeldAt.IsZero() {
			t.Fatalf("expected zero HeldAt before hold, got %v", dockerAlert.HeldAt)
		}

		cfg := m.GetConfig()
		cfg.Overrides = map[string]ThresholdConfig{
			sharedID:                 {Disabled: true},
			hostResourceID(sharedID): {Disabled: true, DisableConnectivity: true},
		}
		m.UpdateConfig(cfg)

		m.HoldSilentDockerHostAlerts(dockerHost)
		held := testRequireActiveAlert(t, m, dockerAlertKey)
		if held.HeldAt.IsZero() {
			t.Fatalf("expected HoldSilentDockerHostAlerts to set HeldAt when only machine alerts are disabled")
		}
	})

	t.Run("ApplyConfigUpdate JSON round-trip preserves scoped machine and docker overrides independently", func(t *testing.T) {
		t.Parallel()
		m := newUnifiedManager(t, map[string]ThresholdConfig{})

		payload, err := json.Marshal(map[string]any{
			"overrides": map[string]any{
				hostResourceID(sharedID):       map[string]any{"disabled": true},
				DockerHostResourceID(sharedID): map[string]any{"disableConnectivity": false},
			},
		})
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		applied, err := m.ApplyConfigUpdate(payload)
		if err != nil {
			t.Fatalf("ApplyConfigUpdate: %v", err)
		}
		if !applied.Overrides[hostResourceID(sharedID)].Disabled {
			t.Fatalf("expected scoped agent override Disabled=true, got %+v", applied.Overrides)
		}

		triggerBothOffline(m)
		assertAlertMissing(t, m, hostAlertKey)
		testRequireActiveAlert(t, m, dockerAlertKey)
	})

	t.Run("effectiveAlertPolicyNoLock isolates agent and docker-host policies on shared ID", func(t *testing.T) {
		t.Parallel()
		m := newUnifiedManager(t, map[string]ThresholdConfig{
			sharedID: {
				Disabled: true,
				CPU:      &HysteresisThreshold{Trigger: 92, Clear: 87},
			},
		})

		m.mu.RLock()
		agentPrefixed := m.effectiveAlertPolicyNoLock(alertPolicyQuery{TypeKey: "agent", ResourceID: hostResourceID(sharedID)})
		agentBare := m.effectiveAlertPolicyNoLock(alertPolicyQuery{TypeKey: "agent", ResourceID: sharedID})
		dockerPrefixed := m.effectiveAlertPolicyNoLock(alertPolicyQuery{TypeKey: "docker-host", ResourceID: DockerHostResourceID(sharedID)})
		dockerBare := m.effectiveAlertPolicyNoLock(alertPolicyQuery{TypeKey: "docker-host", ResourceID: sharedID})
		m.mu.RUnlock()

		if !agentPrefixed.Thresholds.Disabled || !agentBare.Thresholds.Disabled {
			t.Fatalf("expected legacy bare Disabled to apply to agent policy, got prefixed=%v bare=%v",
				agentPrefixed.Thresholds.Disabled, agentBare.Thresholds.Disabled)
		}
		if dockerPrefixed.Thresholds.Disabled || dockerPrefixed.Thresholds.DisableConnectivity {
			t.Fatalf("expected legacy bare Disabled not to silence prefixed docker-host policy, got %+v", dockerPrefixed.Thresholds)
		}
		if dockerBare.Thresholds.Disabled || dockerBare.Thresholds.DisableConnectivity {
			t.Fatalf("expected legacy bare Disabled not to silence bare docker-host policy, got %+v", dockerBare.Thresholds)
		}

		// Scoped agent override takes precedence over legacy bare override while
		// leaving docker-host unaffected.
		cfg := m.GetConfig()
		cfg.Overrides[hostResourceID(sharedID)] = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 65, Clear: 60},
		}
		cfg.Overrides[DockerHostResourceID(sharedID)] = ThresholdConfig{
			DisableConnectivity: true,
		}
		m.UpdateConfig(cfg)

		m.mu.RLock()
		agentScoped := m.effectiveAlertPolicyNoLock(alertPolicyQuery{TypeKey: "agent", ResourceID: sharedID})
		dockerScoped := m.effectiveAlertPolicyNoLock(alertPolicyQuery{TypeKey: "docker-host", ResourceID: sharedID})
		m.mu.RUnlock()

		if agentScoped.Thresholds.Disabled || agentScoped.Thresholds.CPU == nil || agentScoped.Thresholds.CPU.Trigger != 65 {
			t.Fatalf("expected scoped agent override (Disabled=false, CPU=65), got %+v", agentScoped.Thresholds)
		}
		if !dockerScoped.Thresholds.DisableConnectivity {
			t.Fatalf("expected scoped docker-host override DisableConnectivity=true, got %+v", dockerScoped.Thresholds)
		}
	})
}
