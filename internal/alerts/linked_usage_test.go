package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestLinkedNodeUsageSurvivesUnrelatedMachineEdits(t *testing.T) {
	t.Parallel()
	node, host := testNodeWithHostAgent()
	host.Memory = models.Memory{Total: 100, Used: 83, Free: 17, Usage: 83}
	node.Memory = host.Memory
	host.CPUUsage, node.CPU = 83, .83
	low := &HysteresisThreshold{Trigger: 75, Clear: 70}
	high := &HysteresisThreshold{Trigger: 96, Clear: 91}
	const canonical = "joined"
	for _, tc := range []struct {
		name            string
		machine, linked ThresholdConfig
		want            string
	}{
		{"memory", ThresholdConfig{CPU: high}, ThresholdConfig{Memory: low, CPU: low}, "memory"},
		{"cpu", ThresholdConfig{Memory: high}, ThresholdConfig{Memory: low, CPU: low}, "cpu"},
		{"offline-only", ThresholdConfig{DisableConnectivity: true}, ThresholdConfig{Memory: low}, "memory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			m.SetResourceIntentIdentityResolver(func(id string) (string, bool) { return canonical, id == node.ID || id == host.ID })
			cfg := m.GetConfig()
			cfg.Enabled = true
			cfg.TimeThresholds = map[string]int{"agent": 0, "node": 0}
			cfg.MetricTimeThresholds = map[string]map[string]int{"agent": {"cpu": 0, "memory": 0}, "node": {"cpu": 0, "memory": 0}}
			cfg.AgentDefaults.CPU, cfg.AgentDefaults.Memory = high, high
			cfg.NodeDefaults.CPU, cfg.NodeDefaults.Memory = low, low
			cfg.Overrides = map[string]ThresholdConfig{canonical: tc.linked, hostResourceID(host.ID): tc.machine}
			m.UpdateConfig(cfg)
			check := func() {
				t.Helper()
				got := m.GetActiveAlerts()
				if len(got) != 1 || got[0].ResourceID != hostResourceID(host.ID) || got[0].Type != tc.want || got[0].Threshold != 75 {
					t.Fatalf("want just the linked machine's %s at 75, got %+v", tc.want, got)
				}
			}
			m.CheckHost(host)
			m.CheckNode(node)
			check()
			m.UpdateConfig(m.GetConfig())
			check()
			cfg.Overrides[canonical] = ThresholdConfig{CPU: high, Memory: high}
			m.UpdateConfig(cfg)
			if got := m.GetActiveAlerts(); len(got) != 0 {
				t.Fatalf("node limit increase left %+v", got)
			}
			m.CheckHost(host)
			m.CheckNode(node)
			if got := m.GetActiveAlerts(); len(got) != 0 {
				t.Fatalf("poll reopened %+v", got)
			}
		})
	}
}

func TestMachineAlertDropsPreviousNodeOnConfigSave(t *testing.T) {
	t.Parallel()
	for _, next := range []string{"", "new-node"} {
		t.Run("link="+next, func(t *testing.T) {
			m := newTestManager(t)
			node, host := testNodeWithHostAgent()
			host.Memory = models.Memory{Total: 100, Used: 83, Free: 17, Usage: 83}
			cfg := m.GetConfig()
			cfg.Enabled = true
			cfg.MetricTimeThresholds = map[string]map[string]int{"agent": {"memory": 0}}
			cfg.AgentDefaults.Memory = &HysteresisThreshold{Trigger: 77, Clear: 72}
			cfg.Overrides = map[string]ThresholdConfig{node.ID: {Memory: &HysteresisThreshold{Trigger: 75, Clear: 70}}, "new-node": {Memory: &HysteresisThreshold{Trigger: 82, Clear: 77}}}
			m.UpdateConfig(cfg)
			m.CheckHost(host)
			initial := m.GetActiveAlerts()
			if len(initial) != 1 || initial[0].Threshold != 75 {
				t.Fatalf("initial: %+v", initial)
			}
			host.LinkedNodeID = next
			if next != "" {
				// Inside the new recovery band: retain the breach, not the old link.
				host.Memory = models.Memory{Total: 100, Used: 81, Free: 19, Usage: 81}
			}
			m.CheckHost(host)
			cfg.Overrides[node.ID] = ThresholdConfig{Memory: &HysteresisThreshold{Trigger: 97, Clear: 92}}
			m.UpdateConfig(cfg)
			got := m.GetActiveAlerts()
			if len(got) != 1 || !got[0].StartTime.Equal(initial[0].StartTime) || metadataStringValue(got[0].Metadata, "linkedNodeId") != next || got[0].Value != 83 {
				t.Fatalf("old node edit affected the machine alert: %+v", got)
			}
		})
	}
}
