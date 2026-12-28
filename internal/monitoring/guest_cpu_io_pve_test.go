package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// pveGuestAPI serves one guest the way Proxmox does: a cluster/resources row
// from pvestatd's broadcast, and a separately sampled status/current.
type pveGuestAPI struct {
	kind    string
	listing string
	status  string
	client  *proxmox.Client
	monitor *Monitor
}

func newPVEGuestAPI(t *testing.T, kind string) *pveGuestAPI {
	t.Helper()
	api := &pveGuestAPI{kind: kind}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/cluster/resources"):
			fmt.Fprintf(w, `{"data":[{"id":"%s/101","type":"%s","vmid":101,"node":"pve1","name":"guest","template":0,%s}]}`, kind, kind, api.listing)
		case strings.HasSuffix(r.URL.Path, "/status/current") && api.status != "":
			fmt.Fprintf(w, `{"data":{"vmid":101,"name":"guest",%s}}`, api.status)
		default:
			http.Error(w, `{"data":null}`, http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)
	client, err := proxmox.NewClient(proxmox.ClientConfig{
		Host: server.URL, TokenName: "fixture@pve!pulse", TokenValue: "fixture", Timeout: guestPollFixtureHangGuard,
	})
	if err != nil {
		t.Fatal(err)
	}
	api.client = client
	api.monitor = &Monitor{rateTracker: NewRateTracker()}
	return api
}

func (api *pveGuestAPI) row(t *testing.T) proxmox.ClusterResource {
	t.Helper()
	rows, err := api.client.GetClusterResources(context.Background(), "vm")
	if err != nil || len(rows) != 1 {
		t.Fatalf("cluster resources = %+v, err=%v", rows, err)
	}
	return rows[0]
}

func (api *pveGuestAPI) pollVM(t *testing.T) models.VM {
	t.Helper()
	time.Sleep(2 * time.Millisecond) // Each poll needs a later receipt time.
	vm, _, _, _, _, ok := api.monitor.buildVMFromClusterResource(context.Background(), "pve", api.row(t), api.client, "", nil, nil)
	if !ok {
		t.Fatal("VM was not built")
	}
	return vm
}

func (api *pveGuestAPI) pollContainer(t *testing.T) models.Container {
	t.Helper()
	ct, _, _, _, ok := api.monitor.buildContainerFromClusterResource(context.Background(), "pve", api.row(t), api.client, nil, nil)
	if !ok {
		t.Fatal("container was not built")
	}
	return ct
}

// Proxmox divides the CPU time of the whole QEMU process, including its I/O and
// emulator threads, by the vCPUs alone, so a busy guest reads slightly above 1.
func TestPVEGuestCPUAboveAllCoresStaysAtFullLoad(t *testing.T) {
	const listing = `"status":"running","uptime":5000,"maxcpu":1,"cpu":1.04,"mem":1073741824,"maxmem":2147483648,"disk":0,"maxdisk":34359738368,"netin":10,"netout":10,"diskread":10,"diskwrite":10`

	vms := newPVEGuestAPI(t, "qemu")
	vms.listing = listing
	if got := unifiedresources.ProxmoxGuestCPUPercent(vms.pollVM(t).CPU); got != 100 {
		t.Errorf("VM CPU = %v%%, want 100%%", got)
	}

	containers := newPVEGuestAPI(t, "lxc")
	containers.listing = listing
	if got := unifiedresources.ProxmoxGuestCPUPercent(containers.pollContainer(t).CPU); got != 100 {
		t.Errorf("container CPU = %v%%, want 100%%", got)
	}
}
