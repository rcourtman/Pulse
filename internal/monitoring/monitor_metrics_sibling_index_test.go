package monitoring

import (
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

type siblingReadState struct {
	unifiedresources.ReadState
	vms        []*unifiedresources.VMView
	containers []*unifiedresources.ContainerView
	nodes      []*unifiedresources.NodeView
	scans      int
}

func (r *siblingReadState) VMs() []*unifiedresources.VMView { r.scans++; return r.vms }
func (r *siblingReadState) Containers() []*unifiedresources.ContainerView {
	return r.containers
}
func (r *siblingReadState) Nodes() []*unifiedresources.NodeView { return r.nodes }

// scannedSiblingKeys restates the rule by scanning the inventory for one guest:
// the behaviour the shared index must reproduce.
func scannedSiblingKeys(readState unifiedresources.ReadState, resourceType, resourceID string) []string {
	instance, currentNode, vmid, ok := unifiedresources.ParseProxmoxGuestSourceID(resourceID)
	if !ok || (resourceType != "" && resourceType != "vm" && resourceType != "container") {
		return nil
	}
	if resourceType != "container" {
		expected := unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, instance, vmid)
		for _, vm := range readState.VMs() {
			if vm != nil && vm.VMID() == vmid && strings.EqualFold(vm.Instance(), instance) && vm.ID() != expected {
				return nil
			}
		}
	}
	if resourceType != "vm" {
		expected := unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeSystemContainer, instance, vmid)
		for _, ct := range readState.Containers() {
			if ct != nil && ct.VMID() == vmid && strings.EqualFold(ct.Instance(), instance) && ct.ID() != expected {
				return nil
			}
		}
	}
	var keys []string
	seen := map[string]bool{}
	for _, node := range readState.Nodes() {
		if node == nil || !strings.EqualFold(node.Instance(), instance) {
			continue
		}
		name := strings.TrimSpace(node.NodeName())
		key := makeGuestID(instance, name, vmid)
		if name == "" || strings.EqualFold(name, currentNode) || seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func TestProxmoxGuestSiblingIndexMatchesInventoryScan(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	instances := []string{"site", "SITE", "other", "lab-1", ""}
	names := []string{"a", "A", "a-b", "b", " c ", ""}
	read := &siblingReadState{nodes: []*unifiedresources.NodeView{nil}, vms: []*unifiedresources.VMView{nil}, containers: []*unifiedresources.ContainerView{nil}}
	pick := func(from []string) string { return from[rng.Intn(len(from))] }
	for i := 0; i < 14; i++ {
		v := unifiedresources.NewNodeView(&unifiedresources.Resource{ID: fmt.Sprint(i), Proxmox: &unifiedresources.ProxmoxData{Instance: pick(instances), NodeName: pick(names)}})
		read.nodes = append(read.nodes, &v)
	}
	for i := 0; i < 80; i++ {
		data := &unifiedresources.ProxmoxData{Instance: pick(instances), NodeName: pick(names), VMID: rng.Intn(40)}
		kind := unifiedresources.ResourceTypeVM
		if i%2 == 1 {
			kind = unifiedresources.ResourceTypeSystemContainer
		}
		resource := &unifiedresources.Resource{ID: unifiedresources.ProxmoxGuestCanonicalID(kind, data.Instance, data.VMID), Proxmox: data}
		if rng.Intn(5) == 0 {
			resource.ID = "reused-slot-" + fmt.Sprint(i)
		}
		if kind == unifiedresources.ResourceTypeVM {
			v := unifiedresources.NewVMView(resource)
			read.vms = append(read.vms, &v)
		} else {
			v := unifiedresources.NewContainerView(resource)
			read.containers = append(read.containers, &v)
		}
	}

	shared := newProxmoxGuestSiblingIndex(read)
	withKeys, withheld := 0, 0
	for _, kind := range []string{"", "vm", "container", "node"} {
		for _, instance := range append(instances, "absent") {
			for _, node := range names {
				for vmid := 0; vmid < 42; vmid++ {
					id := makeGuestID(instance, node, vmid)
					want := scannedSiblingKeys(read, kind, id)
					one := newProxmoxGuestSiblingIndexForVMID(read, vmid)
					for label, got := range map[string][]string{"shared": shared.keys(kind, id), "single": one.keys(kind, id)} {
						if len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
							t.Fatalf("%s index, %q %q: got %v, want %v", label, kind, id, got, want)
						}
					}
					if len(want) > 0 {
						withKeys++
					} else {
						withheld++
					}
				}
			}
		}
	}
	if withKeys == 0 || withheld == 0 {
		t.Fatalf("fixture does not exercise both outcomes: %d with keys, %d without", withKeys, withheld)
	}
	if got := newProxmoxGuestSiblingIndex(nil).keys("vm", "site:a:1"); got != nil {
		t.Fatalf("no inventory invented sibling keys: %v", got)
	}
}

func TestClusterChartReadsKeepHistoryFromPreviousNode(t *testing.T) {
	m, requests := clusteredGuestChartFixture(t, 2, 4, 16)
	store, err := metrics.NewStore(metrics.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	m.metricsStore = store
	now := time.Now().UTC().Truncate(time.Minute)
	var batch []metrics.WriteMetric
	write := func(id string, from, to int, value float64) {
		for p := from; p < to; p++ {
			batch = append(batch, metrics.WriteMetric{ResourceType: "vm", ResourceID: id, MetricType: "cpu", Value: value,
				Timestamp: now.Add(time.Duration(p-240) * time.Minute), Tier: metrics.TierMinute})
		}
	}
	for _, request := range requests {
		write(request.SQLResourceID, 120, 240, 10)
	}
	moved := requests[0].SQLResourceID // cluster-0:pve-0-0:100
	write("cluster-0:pve-0-2:100", 0, 60, 30)
	write("cluster-0:pve-0-3:100", 60, 120, 20)
	write("cluster-1:pve-1-2:100", 0, 120, 99) // same VMID in another cluster
	store.WriteBatchSync(batch)

	batched := m.GetGuestMetricsForChartBatch("vm", requests, 4*time.Hour, "cpu")
	single := m.GetGuestMetricsForChart(moved, "vm", moved, 4*time.Hour, "cpu")
	for label, points := range map[string][]MetricPoint{"batch": batched[moved]["cpu"], "single": single["cpu"]} {
		counts := map[float64]int{}
		for _, point := range points {
			counts[point.Value]++
		}
		if counts[30] < 55 || counts[20] != 60 || counts[10] != 120 || counts[99] != 0 {
			t.Fatalf("%s read lost or mixed history across nodes: %v", label, counts)
		}
	}
	if stayed := batched[requests[2].SQLResourceID]["cpu"]; len(stayed) != 120 {
		t.Fatalf("a guest that never moved has %d points, want 120", len(stayed))
	}
}

func TestGuestChartReaderScansInventoryOnce(t *testing.T) {
	m, requests := clusteredGuestChartFixture(t, 1, 4, 40)
	now := time.Now()
	for _, request := range requests {
		for p := 0; p <= 60; p++ {
			m.metricsHistory.AddGuestMetric(request.InMemoryKey, "cpu", 1, now.Add(time.Duration(p-60)*time.Minute))
		}
	}
	m.metricsHistory.AddGuestMetric("cluster-0:pve-0-3:100", "cpu", 5, now)

	inner := m.resourceStore.(unifiedresources.ReadState)
	read := &siblingReadState{vms: inner.VMs(), containers: inner.Containers(), nodes: inner.Nodes()}
	reader := m.NewGuestChartReader()
	reader.siblings = newProxmoxGuestSiblingIndex(read)
	fromMemory := 0
	for i, request := range requests {
		visited := reader.VisitInMemoryGuestMetricsForChart("vm", request, time.Hour, []string{"cpu"}, func(string, []MetricPoint) {})
		if visited {
			fromMemory++
		} else if i != 0 {
			t.Fatalf("guest %d has complete history in memory but was not read from it", i)
		}
	}
	if fromMemory != len(requests)-1 {
		t.Fatalf("%d guests read directly, want all but the one with history on another node", fromMemory)
	}
	if read.scans != 1 {
		t.Fatalf("inventory scanned %d times for one response", read.scans)
	}
}
