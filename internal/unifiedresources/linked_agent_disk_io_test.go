package unifiedresources

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A Proxmox VM's row says who measured its disk rates, whichever of the two
// sources the freshness rules leave in place (#3830).
func TestVMDiskIONamesItsMeasurer(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	agentSeen := now.Add(-5 * time.Second)
	const guestID = "pve-a:node-1:302"
	for _, tc := range []struct {
		name       string
		vm         models.VM
		vmSeen     time.Time
		wantRead   float64
		wantAgent  bool
		wantObsAt  time.Time
		wantSource DataSource
	}{
		{"proxmox reading", models.VM{DiskRead: 100, DiskWrite: 200}, now, 100, false, now, SourceProxmox},
		{"agent reading delivered by the poll", models.VM{DiskRead: 900, DiskWrite: 800, DiskIOAgentObservedAt: agentSeen}, now, 900, true, agentSeen, SourceProxmox},
		{"live agent over a stale poll", models.VM{DiskRead: 100, DiskWrite: 200}, now.Add(-time.Hour), 950, true, agentSeen, SourceAgent},
	} {
		for _, agentPrimary := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/agent-primary=%v", tc.name, agentPrimary), func(t *testing.T) {
				vm := tc.vm
				vm.ID, vm.VMID, vm.Instance, vm.Node, vm.Name, vm.Status = guestID, 302, "pve-a", "node-1", "nas", "running"
				vm.LastSeen = tc.vmSeen
				snapshot := models.StateSnapshot{
					LastUpdate: now,
					VMs:        []models.VM{vm},
					Hosts: []models.Host{{
						ID: "agent", Hostname: "nas", Status: "online", LastSeen: agentSeen, LinkedVMID: guestID,
						DiskReadRate: 950, DiskWriteRate: 850, DiskIORatesKnown: true,
					}},
				}
				// Only a saved link merges the two records. Find their IDs unlinked.
				unlinked := NewRegistry(nil)
				unlinked.IngestSnapshot(snapshot)
				ids := map[ResourceType]string{}
				for _, resource := range unlinked.List() {
					ids[resource.Type] = resource.ID
				}
				link := ResourceLink{ResourceA: ids[ResourceTypeVM], ResourceB: ids[ResourceTypeAgent], PrimaryID: ids[ResourceTypeVM]}
				if agentPrimary {
					link.PrimaryID = link.ResourceB
				}
				store := NewMemoryStore()
				if err := store.AddLink(link); err != nil {
					t.Fatal(err)
				}
				rr := NewRegistry(store)
				rr.IngestSnapshot(snapshot)
				if len(rr.List()) != 1 {
					t.Fatalf("VM and its agent did not merge: %+v", rr.List())
				}
				got := rr.List()[0]
				read, write := got.Metrics.DiskRead, got.Metrics.DiskWrite
				if read == nil || write == nil || read.Value != tc.wantRead || read.Source != tc.wantSource {
					t.Fatalf("disk rates = %+v / %+v", read, write)
				}
				want := DataSource("")
				if tc.wantAgent {
					want = SourceAgent
				}
				if read.MeasuredBy != want || write.MeasuredBy != want {
					t.Fatalf("measuredBy = %q/%q, want %q", read.MeasuredBy, write.MeasuredBy, want)
				}
				if at := got.Metrics.DiskReadObservedAt; at == nil || !at.Equal(tc.wantObsAt) {
					t.Fatalf("read observed at %v, want %v", at, tc.wantObsAt)
				}
				if got.Metrics.NetIn != nil && got.Metrics.NetIn.MeasuredBy != "" {
					t.Fatal("network rate claimed the agent as its measurer")
				}
				payload, err := json.Marshal(read)
				if err != nil {
					t.Fatal(err)
				}
				var wire struct{ MeasuredBy string }
				if err := json.Unmarshal(payload, &wire); err != nil || wire.MeasuredBy != string(want) {
					t.Fatalf("wire = %s (%v)", payload, err)
				}
			})
		}
	}
}

func TestLinkedAgentDiskIORatesNeedACurrentKnownReading(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for _, tc := range []struct {
		name string
		edit func(*Resource)
		want bool
	}{
		{"current", func(*Resource) {}, true},
		{"unknown rates", func(r *Resource) { r.Agent.DiskIORatesKnown = false }, false},
		{"stale agent", func(r *Resource) { r.Agent.Stale = true }, false},
		{"offline source", func(r *Resource) {
			r.SourceStatus[SourceAgent] = SourceStatus{Status: "offline", LastSeen: now}
		}, false},
		{"future report", func(r *Resource) {
			r.SourceStatus[SourceAgent] = SourceStatus{Status: "online", LastSeen: now.Add(time.Hour)}
		}, false},
		{"platform only", func(r *Resource) { delete(r.SourceStatus, SourceAgent) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Resource{
				Type:         ResourceTypeVM,
				Agent:        &AgentData{DiskReadRate: 5, DiskWriteRate: 0, DiskIORatesKnown: true},
				SourceStatus: map[DataSource]SourceStatus{SourceAgent: {Status: "online", LastSeen: now.Add(-time.Second)}, SourceProxmox: {Status: "online", LastSeen: now}},
			}
			tc.edit(r)
			read, write, at, ok := NewVMView(r).LinkedAgentDiskIORates()
			if ok != tc.want {
				t.Fatalf("ok = %v, want %v", ok, tc.want)
			}
			if ok && (read != 5 || write != 0 || !at.Equal(r.SourceStatus[SourceAgent].LastSeen)) {
				t.Fatalf("rates = %v/%v at %v", read, write, at)
			}
		})
	}
}
