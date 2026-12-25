package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestOpenAgentAlertTakesTheMachinesNewName(t *testing.T) {
	m := unreadSectionManager(t)
	m.mu.Lock()
	m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0}}
	m.config.MetricEvaluationWindows = map[string]map[string]int{"all": {"cpu": 0}}
	m.mu.Unlock()
	host := models.Host{ID: "h", Hostname: "alpha", DisplayName: "alpha", CPUUsage: 95}
	m.CheckHost(host)
	first := unreadSectionAlert(t, m, "cpu")
	if first == nil || first.ResourceName != "alpha" {
		t.Fatalf("setup alert = %+v", first)
	}
	host.Hostname, host.DisplayName = "beta", "beta"
	m.CheckHost(host)
	renamed := unreadSectionAlert(t, m, "cpu")
	if renamed == nil || renamed.ID != first.ID || renamed.ResourceName != "beta" || renamed.Node != "beta" {
		t.Fatalf("alert after the rename = %+v, want the same one named beta", renamed)
	}
}
