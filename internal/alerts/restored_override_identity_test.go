package alerts

import (
	"testing"
	"time"
)

// The v6 thresholds page stores a Proxmox node's override under its registry
// ID. Saved alerts and settings are loaded before that ID can be matched.
func TestRestoredNodeAlertKeepsRegistryKeyedOverrideAtStartup(t *testing.T) {
	const nodeID, registryID = "lab-pve", "agent-df2e457c5c4520f8"
	for _, tc := range []struct {
		name  string
		await bool
		want  bool
	}{
		{"start-up", true, true},
		{"settings saved while running", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			now := time.Now()
			alert := &Alert{
				ID: nodeID + "::metric-threshold:cpu", Type: "cpu", Level: AlertLevelCritical,
				ResourceID: nodeID, ResourceName: "pve", Node: "pve", Instance: "lab",
				Value: 74, Threshold: 60, StartTime: now, LastSeen: now,
				Metadata: map[string]interface{}{"resourceType": "Node"},
			}
			m.mu.Lock()
			m.setActiveAlertNoLock(alert.ID, alert)
			m.mu.Unlock()

			resolver := func(ref string) (string, bool) { return registryID, ref == nodeID }
			if tc.await {
				m.AwaitResourceIntentIdentityResolver()
			}
			config := m.GetConfig()
			config.Overrides = map[string]ThresholdConfig{registryID: {CPU: &HysteresisThreshold{Trigger: 60, Clear: 55}}}
			m.UpdateConfig(config)
			if got := len(m.GetActiveAlerts()) == 1; got != tc.want {
				t.Fatalf("alert kept = %v, want %v", got, tc.want)
			}
			if !tc.await {
				return
			}

			m.SetResourceIntentIdentityResolver(resolver)
			m.UpdateConfig(config)
			if len(m.GetActiveAlerts()) != 1 {
				t.Fatal("alert over its own limit was resolved")
			}
			raised := m.GetConfig()
			raised.Overrides = map[string]ThresholdConfig{registryID: {CPU: &HysteresisThreshold{Trigger: 90, Clear: 85}}}
			m.UpdateConfig(raised)
			if len(m.GetActiveAlerts()) != 0 {
				t.Fatal("raising the limit no longer resolves the alert")
			}
		})
	}
}
