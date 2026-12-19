//go:build release

package alerts

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	u "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestPackageUpdateReleaseBoundary(t *testing.T) {
	m := NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	cfg, err := m.ApplyConfigUpdate([]byte(`{"enabled":true,"packageUpdateMinimum":1}`))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(cfg)
	if bytes.Contains(data, []byte("packageUpdateMinimum")) || cfg.PackageUpdateMinimum != 0 {
		t.Fatal("release accepted development policy")
	}
	cfg.PackageUpdateMinimum = 1
	m.UpdateConfig(cfg)
	if m.GetConfig().PackageUpdateMinimum != 0 {
		t.Fatal("release retained a development setting")
	}
	now := time.Now()
	m.SyncPackageUpdateAlerts([]u.Resource{{ID: "agent:one", Name: "One", Type: u.ResourceTypeAgent, Status: u.StatusOnline, Proxmox: &u.ProxmoxData{PendingUpdates: 9, PendingUpdatesStatus: "checked", PendingUpdatesCheckedAt: &now}}})
	if err := m.restoreActiveAlertSnapshots([]*Alert{{ID: "old", Type: packageUpdateAlert, ResourceID: "agent:one", StartTime: now, LastSeen: now}}, "test", false); err != nil {
		t.Fatal(err)
	}
	if len(m.GetActiveAlerts()) != 0 {
		t.Fatal("release restored or evaluated package alerts")
	}
}
