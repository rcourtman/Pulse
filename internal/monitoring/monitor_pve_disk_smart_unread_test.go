package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// disksAPIPVEClient reads the disk list through the real Proxmox client.
type disksAPIPVEClient struct {
	fakeStorageClient
	api *proxmox.Client
}

func (c *disksAPIPVEClient) GetDisks(ctx context.Context, node string) ([]proxmox.Disk, error) {
	return c.api.GetDisks(ctx, node)
}

// PVE::Diskmanage passes on "SMART Disabled" when SMART is switched off on the
// drive, and "UNKNOWN!" when smartctl could read neither the status nor the
// attributes. Neither is a verdict, so neither may be judged as a failed disk.
func TestDiskWhoseSMARTWasNotReadIsNotReportedAsFailed(t *testing.T) {
	for _, tc := range []struct {
		health     string
		want       string
		wantFailed bool
	}{
		{"SMART Disabled", "UNKNOWN", false},
		{"UNKNOWN!", "UNKNOWN", false},
		{"UNKNOWN", "UNKNOWN", false},
		{"FAILED!", "FAILED", true},
	} {
		t.Run(tc.health, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"data":[{"devpath":"/dev/sda","model":"ST4000DM000-1F2168","vendor":"ATA","serial":"Z1","wwn":"unknown","type":"hdd","health":%q,"wearout":"N/A","size":1024000,"rpm":"5900","gpt":1,"osdid":-1,"osdid-list":null}]}`, tc.health)
			}))
			defer server.Close()
			api, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "root@pam!t", TokenValue: "s"})
			if err != nil {
				t.Fatal(err)
			}

			m := &Monitor{
				state:                models.NewState(),
				lastPhysicalDiskPoll: make(map[string]time.Time),
				alertManager:         alerts.NewManagerWithDataDir(t.TempDir()),
			}
			t.Cleanup(m.alertManager.Stop)
			m.state.UpdateNodesForInstance("pve1", []models.Node{{ID: "pve1-node1", Name: "node1", Instance: "pve1"}})
			m.maybePollPhysicalDisksAsync(context.Background(), "pve1", &config.PVEInstance{},
				&disksAPIPVEClient{api: api},
				[]proxmox.Node{{Node: "node1", Status: "online"}},
				map[string]string{"node1": "online"},
				[]models.Node{{Name: "node1"}},
			)

			var disks []models.PhysicalDisk
			for deadline := time.Now().Add(5 * time.Second); len(disks) == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				disks = m.state.GetSnapshot().PhysicalDisks
			}
			if len(disks) != 1 {
				t.Fatalf("polled %d disks, want 1", len(disks))
			}
			if disks[0].Health != tc.want {
				t.Errorf("health = %q, want %q", disks[0].Health, tc.want)
			}
			if critical := storagehealth.AssessPhysicalDisk(disks[0]).Level == storagehealth.RiskCritical; critical != tc.wantFailed {
				t.Errorf("critical risk = %v, want %v", critical, tc.wantFailed)
			}
			// Alerts are judged before the state is written.
			if active := m.alertManager.GetActiveAlerts(); (len(active) > 0) != tc.wantFailed {
				t.Errorf("active alerts = %+v, want failed = %v", active, tc.wantFailed)
			}
		})
	}
}
