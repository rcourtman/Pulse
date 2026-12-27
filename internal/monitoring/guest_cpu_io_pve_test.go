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

// Proxmox keeps a container's last CPU time by VMID and does not drop it when
// the container stops. The first reading after a restart subtracts the old
// total from the new, smaller one and comes out below zero.
func TestPVEContainerCPUBelowZeroAfterRestartReadsAsIdle(t *testing.T) {
	containers := newPVEGuestAPI(t, "lxc")
	containers.listing = `"status":"running","uptime":6,"maxcpu":2,"cpu":-89.75,"mem":104857600,"maxmem":536870912,"disk":1073741824,"maxdisk":8589934592,"netin":10,"netout":10,"diskread":10,"diskwrite":10`
	if got := unifiedresources.ProxmoxGuestCPUPercent(containers.pollContainer(t).CPU); got != 0 {
		t.Errorf("container CPU = %v%%, want 0%%", got)
	}
}

// When QEMU does not answer Proxmox's monitor query in time, pvestatd has no
// block statistics to broadcast and cluster/resources lists the gap as 0, while
// status/current leaves both fields out. Neither is a counter reading, so the
// disk rates are unknown then and stay believable once QEMU answers again.
func TestPVEVMDiskRatesSurviveUnansweredBlockStatistics(t *testing.T) {
	const (
		base       = `"status":"running","uptime":5000,"cpu":0.1,"mem":1073741824,"maxmem":2147483648,"disk":0,"maxdisk":34359738368,"netin":1000,"netout":1000`
		answered   = `,"diskread":900000000000,"diskwrite":700000000000`
		unanswered = `,"diskread":0,"diskwrite":0`
	)
	for _, statusFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("statusFails=%v", statusFails), func(t *testing.T) {
			vms := newPVEGuestAPI(t, "qemu")
			vms.listing, vms.status = base+answered, base+answered
			vms.pollVM(t)

			vms.listing, vms.status = base+unanswered, base
			if statusFails {
				vms.status = ""
			}
			gap := vms.pollVM(t)
			if gap.IORateValidity.DiskRead || gap.IORateValidity.DiskWrite {
				t.Errorf("disk rates without a reading = %+v, want unknown", gap.IORateValidity)
			}
			if !gap.IORateValidity.NetworkIn || !gap.IORateValidity.NetworkOut {
				t.Errorf("network rates = %+v, want known", gap.IORateValidity)
			}

			vms.listing, vms.status = base+answered, base+answered
			after := vms.pollVM(t)
			if after.DiskRead != 0 || after.DiskWrite != 0 || !after.IORateValidity.DiskRead || !after.IORateValidity.DiskWrite {
				t.Errorf("idle disk after the gap = read %d write %d %+v, want known zeros", after.DiskRead, after.DiskWrite, after.IORateValidity)
			}
		})
	}
}

// A guest whose drives have moved no data still has a reading when
// status/current reports the zeros itself.
func TestPVEVMReportedZeroDiskCountersAreAReading(t *testing.T) {
	vms := newPVEGuestAPI(t, "qemu")
	vms.listing = `"status":"running","uptime":50,"cpu":0.1,"mem":1,"maxmem":2147483648,"netin":0,"netout":0,"diskread":0,"diskwrite":0`
	vms.status = vms.listing
	vms.pollVM(t)
	if got := vms.pollVM(t).IORateValidity; !got.DiskRead || !got.DiskWrite {
		t.Errorf("disk rates = %+v, want known", got)
	}
}
