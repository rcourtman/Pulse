package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// A cluster can answer the node list and then become unreachable before the
// guest lists are read. That is an unread inventory, not an empty one.
func TestClusterOutageDuringGuestPollKeepsGuests(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	const instance = "site-a"
	m := newTestPVEMonitor(instance)
	defer m.alertManager.Stop()
	defer m.notificationMgr.Stop()

	reply := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"node":"node1","status":"online"}]}`)
	})
	first, second := httptest.NewServer(reply), httptest.NewServer(reply)
	client := proxmox.NewClusterClient(instance, proxmox.ClientConfig{
		Host: first.URL, TokenName: "user@pve!token", TokenValue: "secret", Timeout: 2 * time.Second,
	}, []string{first.URL, second.URL}, nil)
	nodes, err := client.GetNodes(context.Background())
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes = %+v, %v", nodes, err)
	}
	first.Close()
	second.Close()

	seen := time.Now()
	m.state.UpdateGuestsForInstance(instance,
		[]models.VM{{ID: makeGuestID(instance, "node1", 100), VMID: 100, Name: "web", Node: "node1", Instance: instance, Type: "qemu", Status: "running", LastSeen: seen}},
		[]models.Container{{ID: makeGuestID(instance, "node1", 101), VMID: 101, Name: "dns", Node: "node1", Instance: instance, Type: "lxc", Status: "running", LastSeen: seen}})
	m.pveClients = map[string]PVEClientInterface{instance: client}

	cfg := &config.PVEInstance{Name: instance, MonitorVMs: true, MonitorContainers: true}
	if err := m.pollGuestsWithFallback(context.Background(), instance, cfg, client, nodes, map[string]string{"node1": "online"}); err != nil {
		t.Fatalf("pollGuestsWithFallback: %v", err)
	}

	if vms, cts := m.state.GuestObservationsForNodes(instance, map[string]struct{}{"node1": {}}); len(vms) != 1 || len(cts) != 1 {
		t.Fatalf("guests after an unreachable cluster: %d VMs, %d containers, want 1 and 1", len(vms), len(cts))
	}
}
