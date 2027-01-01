package alerts

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func zfsTestHost(pool *models.ZFSPool) models.Host {
	host := models.Host{ID: "box", Hostname: "box", DisplayName: "box", Status: "online", LastSeen: time.Now(), ZFSPoolInventoryComplete: true}
	if pool != nil {
		host.ZFSPools = []models.HostZFSPool{{Name: pool.Name, Health: pool}}
	}
	return host
}

func hostZFSTestAlerts(m *Manager) []*Alert {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var found []*Alert
	for _, alert := range m.activeAlerts {
		if hostZFSAlertPoolKey(alert, "box") != "" {
			found = append(found, alert)
		}
	}
	return found
}

func TestHostZFSPoolRaisesOneAlertAndClears(t *testing.T) {
	m := newTestManager(t)
	m.CheckHost(zfsTestHost(&models.ZFSPool{
		Name: "tank", State: "DEGRADED", DetailsRead: true,
		Devices: []models.ZFSDevice{{Name: "/dev/sdb1", Type: "disk", State: "UNAVAIL"}},
	}))
	open := hostZFSTestAlerts(m)
	if len(open) != 1 || open[0].Level != AlertLevelCritical ||
		!strings.Contains(open[0].Message, "tank is DEGRADED") || !strings.Contains(open[0].Message, "/dev/sdb1 is UNAVAIL") {
		t.Fatalf("alerts = %+v", open)
	}

	// The state alone cannot show that the errors are gone.
	m.CheckHost(zfsTestHost(&models.ZFSPool{Name: "tank", State: "ONLINE"}))
	if open := hostZFSTestAlerts(m); len(open) != 1 {
		t.Fatalf("an unread pool closed its alert: %+v", open)
	}
	m.CheckHost(zfsTestHost(&models.ZFSPool{Name: "tank", State: "ONLINE", DetailsRead: true, Scan: "scrub in progress since Friday"}))
	if open := hostZFSTestAlerts(m); len(open) != 0 {
		t.Fatalf("a healthy pool kept its alert: %+v", open)
	}
}

func TestHostZFSPoolAlertClosesAfterThePoolIsGone(t *testing.T) {
	m := newTestManager(t)
	m.CheckHost(zfsTestHost(&models.ZFSPool{Name: "tank", State: "FAULTED", DetailsRead: true}))
	unread := zfsTestHost(nil)
	unread.ZFSPoolInventoryComplete = false
	for range hostRAIDAbsenceConfirmations + 1 {
		m.CheckHost(unread)
	}
	if open := hostZFSTestAlerts(m); len(open) != 1 {
		t.Fatalf("a failed read closed the alert: %+v", open)
	}
	for range hostRAIDAbsenceConfirmations {
		m.CheckHost(zfsTestHost(nil))
	}
	if open := hostZFSTestAlerts(m); len(open) != 0 {
		t.Fatalf("an exported pool kept its alert: %+v", open)
	}
}

func TestHostZFSPoolOfALinkedProxmoxNodeIsLeftToTheNode(t *testing.T) {
	m := newTestManager(t)
	host := zfsTestHost(&models.ZFSPool{Name: "rpool", State: "DEGRADED", DetailsRead: true})
	m.CheckHost(host)
	host.LinkedNodeID = "pve-node"
	m.CheckHost(host)
	if open := hostZFSTestAlerts(m); len(open) != 0 {
		t.Fatalf("alerts = %+v", open)
	}
}
