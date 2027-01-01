package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// diskCounterPollClient answers with Proxmox's own cumulative disk counters.
type diskCounterPollClient struct {
	stubPVEClient
	read, write uint64
	at          time.Time
}

func (c *diskCounterPollClient) GetVMStatus(context.Context, string, int) (*proxmox.VMStatus, error) {
	return &proxmox.VMStatus{
		MaxMem: 8000, Mem: 2000, DiskRead: c.read, DiskWrite: c.write, ObservedAt: c.at,
		IOCounters: proxmox.IOCounterPresence{Explicit: true, DiskRead: true, DiskWrite: true},
	}, nil
}

// Proxmox counts a VM's virtual disks only, so a VM reading a passed-through
// disk looks idle there while its own agent sees the traffic (#3830). The
// chosen source must be the same for the live row, its label and History.
func TestVMDiskIOFollowsLinkedAgent(t *testing.T) {
	t.Parallel()
	// Proxmox's rates in every case, and the agent's in the issue's report.
	const pveRead, pveWrite = 0, 25 << 10
	const agentRead, agentWrite = 68_600_000, 5_300_000
	usage := []models.Disk{{Total: 1000, Used: 620, Free: 380, Usage: 62, Mountpoint: "/", Type: "ext4"}}

	for _, tc := range []struct {
		name                string
		edit                func(*models.Host)
		guestStatus         string
		wantAgent           bool
		wantRead, wantWrite int64
	}{
		{name: "agent sees passed-through disks", wantAgent: true, wantRead: agentRead, wantWrite: agentWrite},
		{name: "idle agent is a real zero", edit: func(h *models.Host) { h.DiskReadRate, h.DiskWriteRate = 0, 0 }, wantAgent: true},
		{name: "agent rates not established", edit: func(h *models.Host) { h.DiskIORatesKnown = false }, wantRead: pveRead, wantWrite: pveWrite},
		{name: "offline agent", edit: func(h *models.Host) { h.Status = "offline" }, wantRead: pveRead, wantWrite: pveWrite},
		{name: "agent past its lease", edit: func(h *models.Host) { h.LastSeen = h.LastSeen.Add(-time.Hour) }, wantRead: pveRead, wantWrite: pveWrite},
		{name: "agent of another VM", edit: func(h *models.Host) { h.LinkedVMID = makeGuestID("pve-b", "node1", 111) }, wantRead: pveRead, wantWrite: pveWrite},
		{name: "stopped VM", guestStatus: "stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := makeGuestID("pve-a", "node1", 111)
			agentSeen := time.Now().Add(-5 * time.Second)
			agent := models.Host{
				ID: "agent", Hostname: "nas", Status: "online", LastSeen: agentSeen, LinkedVMID: id, Disks: usage,
				DiskReadRate: agentRead, DiskWriteRate: agentWrite, DiskIORatesKnown: true,
			}
			if tc.edit != nil {
				tc.edit(&agent)
			}
			storeConfig := metrics.DefaultConfig(t.TempDir())
			storeConfig.FlushInterval = time.Hour
			store, err := metrics.NewStore(storeConfig)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
			mon := &Monitor{
				state: models.NewState(), rateTracker: NewRateTracker(), config: &config.Config{},
				resourceStore: adapter, metricsHistory: NewMetricsHistory(1000, 24*time.Hour), metricsStore: store,
			}
			vm := models.VM{ID: id, Instance: "pve-a", Node: "node1", VMID: 111, Name: "nas", Status: "running", LastSeen: time.Now()}
			start := time.Now().Add(-20 * time.Second)
			for poll := range 2 {
				adapter.PopulateFromSnapshot(models.StateSnapshot{VMs: []models.VM{vm}, Hosts: []models.Host{agent}})
				status := "running"
				if poll == 1 && tc.guestStatus != "" {
					status = tc.guestStatus
				}
				client := &diskCounterPollClient{read: 1000, write: 1000 + uint64(poll)*10*pveWrite, at: start.Add(time.Duration(poll) * 10 * time.Second)}
				listing := proxmox.ClusterResource{Type: "qemu", Status: status, Node: "node1", VMID: 111, Name: "nas", MaxDisk: 2000, MaxMem: 8000, Mem: 2000}
				var ok bool
				vm, _, _, _, _, ok = mon.buildVMFromClusterResource(context.Background(), "pve-a", listing, client, id, mon.previousGuestContextForInstance("pve-a").hostAgentsByVMID, nil)
				if !ok {
					t.Fatal("guest omitted")
				}
			}
			if vm.DiskRead != tc.wantRead || vm.DiskWrite != tc.wantWrite {
				t.Fatalf("disk I/O = %d/%d, want %d/%d", vm.DiskRead, vm.DiskWrite, tc.wantRead, tc.wantWrite)
			}
			if got := !vm.DiskIOAgentObservedAt.IsZero(); got != tc.wantAgent {
				t.Fatalf("from agent = %v, want %v", got, tc.wantAgent)
			}
			if v := vm.IORateValidity; !v.DiskRead || !v.DiskWrite {
				t.Fatalf("measured disk rates marked unknown: %+v", v)
			}

			adapter.PopulateFromSnapshot(models.StateSnapshot{VMs: []models.VM{vm}, Hosts: []models.Host{agent}})
			vms := adapter.GetByType(unifiedresources.ResourceTypeVM)
			if len(vms) != 1 || vms[0].Metrics == nil || vms[0].Metrics.DiskRead == nil || vms[0].Metrics.DiskWrite == nil {
				t.Fatalf("canonical disk I/O missing: %+v", vms)
			}
			resource := vms[0]
			if resource.Metrics.DiskRead.Value != float64(tc.wantRead) || resource.Metrics.DiskWrite.Value != float64(tc.wantWrite) {
				t.Fatalf("canonical disk I/O = %+v / %+v", resource.Metrics.DiskRead, resource.Metrics.DiskWrite)
			}
			wire := models.ConvertResourceToFrontend(monitorResourceToConvertInput(resource)).DiskIO
			wantMeasuredBy := ""
			if tc.wantAgent {
				wantMeasuredBy = "agent"
				if wire.ReadObservedAt != agent.LastSeen.UnixMilli() {
					t.Fatalf("agent reading dated %d, want the agent's report %d", wire.ReadObservedAt, agent.LastSeen.UnixMilli())
				}
			}
			if wire.MeasuredBy != wantMeasuredBy {
				t.Fatalf("measuredBy = %q, want %q", wire.MeasuredBy, wantMeasuredBy)
			}

			mon.recordGuestMetrics([]models.VM{vm}, nil, time.Time{})
			points := mon.metricsHistory.GetGuestMetrics(id, "diskread", time.Hour)
			if tc.guestStatus == "stopped" {
				if len(points) != 0 {
					t.Fatalf("stopped VM recorded %v", points)
				}
			} else if len(points) != 1 || points[0].Value != float64(tc.wantRead) {
				t.Fatalf("history = %v, want one point of %d", points, tc.wantRead)
			}

			store.Flush()
			stored, err := store.QueryAll("vm", id, time.Now().Add(-time.Hour), time.Now().Add(time.Minute), 0)
			if err != nil {
				t.Fatal(err)
			}
			marks, reads := stored[metrics.DiskIOAgentMetric], stored["diskread"]
			if !tc.wantAgent {
				if len(marks) != 0 {
					t.Fatalf("Proxmox's rates marked as the agent's: %v", marks)
				}
			} else if len(marks) != 1 || len(reads) != 1 || marks[0].Value != 1 || !marks[0].Timestamp.Equal(reads[0].Timestamp) {
				t.Fatalf("agent mark = %v, want one beside %v", marks, reads)
			}
		})
	}
}

// A container's agent reads the shared host kernel, so its disk rates are the
// node's and must never reach a guest row.
func TestContainerAgentDoesNotSupplyDiskIO(t *testing.T) {
	t.Parallel()
	agent := models.Host{LinkedContainerID: "ct", LastSeen: time.Now(), DiskReadRate: 9, DiskWriteRate: 9, DiskIORatesKnown: true}
	read, write, _, at := preferLinkedHostAgentDiskIO(agent, "running", 1, 2, models.IORateValidity{})
	if read != 1 || write != 2 || !at.IsZero() {
		t.Fatalf("container agent supplied disk I/O: %d/%d at %v", read, write, at)
	}
}

func TestHostReportSaysWhetherDiskIORatesAreKnown(t *testing.T) {
	agent := newCounterClockAgent(time.Now().Add(-time.Hour))
	m := newCounterClockHostMonitor(t)
	for slot, tc := range []struct {
		name  string
		disks []string
		want  bool
	}{
		{"first report has nothing to compare with", []string{"sda"}, false},
		{"second report", []string{"sda"}, true},
		{"no reported disks", nil, false},
	} {
		host := applyCounterClockHost(t, m, mdArrayReport(agent, slot, tc.disks, []agentshost.RAIDArray{}, ""))
		if host.DiskIORatesKnown != tc.want {
			t.Fatalf("%s: known = %v, want %v", tc.name, host.DiskIORatesKnown, tc.want)
		}
	}
}
