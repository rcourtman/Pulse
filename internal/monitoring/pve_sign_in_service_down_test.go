package monitoring

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	monerrors "github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// pveproxy answers a login with 595 while pvedaemon is down. Five of those
// must not remove the connection's guests as if its password had been refused.
func TestSignInServiceDownIsNotAnAuthenticationFailure(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	var ticketExpired bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/api2/json/access/ticket":
			w.WriteHeader(http.StatusUnauthorized)
		case ticketExpired:
			w.WriteHeader(595)
		default:
			_, _ = w.Write([]byte(`{"data":{"ticket":"PVE:pulse@pve:1","CSRFPreventionToken":"1:x","username":"pulse@pve"}}`))
		}
	}))
	defer server.Close()
	client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, User: "pulse@pve", Password: "correct"})
	if err != nil {
		t.Fatal(err)
	}
	ticketExpired = true

	mon := newTestPVEMonitor("test")
	defer mon.alertManager.Stop()
	defer mon.notificationMgr.Stop()
	mon.state.UpdateVMsForInstance("test", []models.VM{{ID: "test:pve1:100", VMID: 100, Name: "web", Node: "pve1", Instance: "test"}})
	for range 5 {
		if _, _, err := mon.fetchPVENodes(t.Context(), "test", &mon.config.PVEInstances[0], client); err == nil {
			t.Fatal("the fixture server was read")
		}
	}
	if vms := mon.state.GetSnapshot().VMs; len(vms) != 1 {
		t.Fatalf("%d guests left, want the last known one kept", len(vms))
	}
}

// With a token there is no login to fail: the 595 comes back on the read.
// Proxmox sends it when it cannot reach a node or daemon, so it must not
// remove the connection's guests either.
func TestUnreachableServiceIsNotAnAuthenticationFailure(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(595)
	}))
	defer server.Close()
	client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	mon := newTestPVEMonitor("test")
	defer mon.alertManager.Stop()
	defer mon.notificationMgr.Stop()
	mon.state.UpdateVMsForInstance("test", []models.VM{{ID: "test:pve1:100", VMID: 100, Name: "web", Node: "pve1", Instance: "test"}})
	for range 5 {
		_, _, err := mon.fetchPVENodes(t.Context(), "test", &mon.config.PVEInstances[0], client)
		if err == nil || monerrors.IsAuthError(err) || credentialsRefused(err) {
			t.Fatalf("error = %v, want a failure that does not blame the credentials", err)
		}
	}
	if vms := mon.state.GetSnapshot().VMs; len(vms) != 1 {
		t.Fatalf("%d guests left, want the last known one kept", len(vms))
	}
}
