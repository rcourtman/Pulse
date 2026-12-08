package mock

import "testing"

// mustSetEnabled toggles the package mock-mode state and fails the test on
// error so callers don't repeat the check at every toggle.
func mustSetEnabled(t testing.TB, enabled bool) {
	t.Helper()
	if err := SetEnabled(enabled); err != nil {
		t.Fatalf("SetEnabled(%v): %v", enabled, err)
	}
}

// compactMockTestConfig returns a small deterministic MockConfig that keeps
// every platform fixture family (Proxmox, Docker, generic hosts, Kubernetes,
// TrueNAS, VMware, recovery points, availability, and actions) populated
// without paying for the 50-node / 1,100+ resource DefaultConfig estate.
func compactMockTestConfig() MockConfig {
	cfg := DefaultConfig
	cfg.NodeCount = 3
	cfg.VMsPerNode = 2
	cfg.LXCsPerNode = 2
	cfg.DockerHostCount = 2
	cfg.DockerContainersPerHost = 4
	cfg.K8sClusterCount = 1
	cfg.K8sNodesPerCluster = 2
	cfg.K8sPodsPerCluster = 6
	cfg.K8sDeploymentsPerCluster = 2
	return cfg
}

// enableCompactMockForTest enables mock mode with compactMockTestConfig and
// restores the prior config and enabled state on cleanup without triggering a
// full-estate rebuild when returning to disabled mode.
func enableCompactMockForTest(t testing.TB) MockConfig {
	t.Helper()
	previousEnabled := IsMockEnabled()
	previousCfg := GetConfig()
	mustSetEnabled(t, false)
	cfg := compactMockTestConfig()
	SetMockConfig(cfg)
	mustSetEnabled(t, true)
	t.Cleanup(func() {
		mustSetEnabled(t, false)
		SetMockConfig(previousCfg)
		if previousEnabled {
			mustSetEnabled(t, true)
		}
	})
	return cfg
}
