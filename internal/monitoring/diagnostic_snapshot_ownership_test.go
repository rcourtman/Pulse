package monitoring

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"
)

func TestDiagnosticSnapshotNotesOwnProducerStorage(t *testing.T) {
	t.Parallel()
	m := &Monitor{}
	notes := []string{"original evidence", "capacity observed"}
	at := time.Now().Add(-time.Minute)
	m.recordGuestSnapshot("pve", "qemu", "node", 101, GuestMemorySnapshot{RetrievedAt: at, MemorySource: "guest-agent", Notes: notes})
	notes[0] = "producer reused its buffer"
	got := m.GetDiagnosticSnapshots().Guests[0]
	if got.Notes[0] != "original evidence" {
		t.Fatalf("producer changed recorded evidence: %q", got.Notes)
	}
	if !got.RetrievedAt.Equal(at) {
		t.Fatal("copy renewed evidence age")
	}
}

func TestDiagnosticSnapshotNotesOwnReaderStorage(t *testing.T) {
	t.Parallel()
	m := &Monitor{}
	m.recordGuestSnapshot("pve", "qemu", "node", 101, GuestMemorySnapshot{Notes: []string{"original evidence"}})
	first := m.GetDiagnosticSnapshots()
	first.Guests[0].Notes[0] = "reader changed its copy"
	got := m.GetDiagnosticSnapshots().Guests[0]
	if got.Notes[0] != "original evidence" {
		t.Fatalf("reader changed recorded evidence: %q", got.Notes)
	}
}

// Retain the original read algorithm as a value/order oracle and a benchmark
// comparison, not as a second production path.
func legacyDiagnosticSnapshotRead(m *Monitor) DiagnosticSnapshotSet {
	result := DiagnosticSnapshotSet{
		Nodes:  []NodeMemorySnapshot{},
		Guests: []GuestMemorySnapshot{},
	}

	if m == nil {
		return result
	}

	m.diagMu.RLock()
	defer m.diagMu.RUnlock()

	if len(m.nodeSnapshots) > 0 {
		result.Nodes = make([]NodeMemorySnapshot, 0, len(m.nodeSnapshots))
		for _, snapshot := range m.nodeSnapshots {
			result.Nodes = append(result.Nodes, normalizeNodeMemorySnapshot(snapshot))
		}
		sort.Slice(result.Nodes, func(i, j int) bool {
			if result.Nodes[i].Instance == result.Nodes[j].Instance {
				return result.Nodes[i].Node < result.Nodes[j].Node
			}
			return result.Nodes[i].Instance < result.Nodes[j].Instance
		})
	}

	if len(m.guestSnapshots) > 0 {
		result.Guests = make([]GuestMemorySnapshot, 0, len(m.guestSnapshots))
		for _, snapshot := range m.guestSnapshots {
			result.Guests = append(result.Guests, normalizeGuestMemorySnapshot(snapshot))
		}
		sort.Slice(result.Guests, func(i, j int) bool {
			if result.Guests[i].Instance == result.Guests[j].Instance {
				if result.Guests[i].Node == result.Guests[j].Node {
					if result.Guests[i].GuestType == result.Guests[j].GuestType {
						return result.Guests[i].VMID < result.Guests[j].VMID
					}
					return result.Guests[i].GuestType < result.Guests[j].GuestType
				}
				return result.Guests[i].Node < result.Guests[j].Node
			}
			return result.Guests[i].Instance < result.Guests[j].Instance
		})
	}

	return result
}

func diagnosticSnapshotFleet(n int) *Monitor {
	m := &Monitor{nodeSnapshots: map[string]NodeMemorySnapshot{}, guestSnapshots: map[string]GuestMemorySnapshot{}}
	at := time.Unix(1700000000, 0)
	for i := 0; i < n; i++ {
		instance, node, kind := fmt.Sprintf("pve-%02d", i%3), fmt.Sprintf("node-%02d", i%7), []string{"qemu", "lxc"}[i%2]
		m.guestSnapshots[fmt.Sprint(i)] = GuestMemorySnapshot{Instance: instance, Node: node, GuestType: kind, VMID: i, Name: fmt.Sprintf("guest-%05d", i), RetrievedAt: at, MemorySource: "guest-agent", Notes: []string{"unchanged evidence"}, Raw: VMMemoryRaw{ListingMem: uint64(i + 1)}}
		m.nodeSnapshots[instance+node] = NodeMemorySnapshot{Instance: instance, Node: node, RetrievedAt: at, MemorySource: "proc-meminfo", Raw: NodeMemoryRaw{Total: 1024}}
	}
	return m
}

func TestDiagnosticSnapshotCopyPreservesWireValues(t *testing.T) {
	t.Parallel()
	for _, n := range []int{0, 1, 1000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			m := diagnosticSnapshotFleet(n)
			want, got := legacyDiagnosticSnapshotRead(m), m.GetDiagnosticSnapshots()
			if !reflect.DeepEqual(got, want) {
				t.Fatal("snapshot values or ordering differ from original algorithm")
			}
			before, err := json.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			after, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatal("diagnostic JSON changed")
			}
			m.cleanupDiagnosticSnapshots(time.Unix(1700000000, 0).Add(2 * time.Hour))
			if len(m.GetDiagnosticSnapshots().Guests) != 0 {
				t.Fatal("expired snapshot survived cleanup")
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatal("cleanup changed an earlier read")
			}
		})
	}
	var nilMonitor *Monitor
	if got := nilMonitor.GetDiagnosticSnapshots(); got.Nodes == nil || got.Guests == nil {
		t.Fatal("nil monitor lost empty-array contract")
	}
	m := &Monitor{}
	m.recordGuestSnapshot("pve", "qemu", "node", 1, GuestMemorySnapshot{})
	if got := m.GetDiagnosticSnapshots(); got.Guests[0].Notes == nil {
		t.Fatal("missing notes became null")
	}
}

func TestDiagnosticSnapshotConcurrentIndependentNotes(t *testing.T) {
	t.Parallel()
	m := &Monitor{}
	m.recordGuestSnapshot("pve", "qemu", "node", 101, GuestMemorySnapshot{Notes: []string{"original evidence"}})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				got := m.GetDiagnosticSnapshots()
				got.Guests[0].Notes[0] = "private reader note"
			}
		})
	}
	wg.Go(func() {
		for range 100 {
			notes := []string{"original evidence"}
			m.recordGuestSnapshot("pve", "qemu", "node", 101, GuestMemorySnapshot{Notes: notes})
			notes[0] = "producer reused buffer"
		}
	})
	wg.Wait()
	if got := m.GetDiagnosticSnapshots().Guests[0].Notes[0]; got != "original evidence" {
		t.Fatalf("concurrent copies changed evidence: %q", got)
	}
}

// Measure the actual read-locked portion separately from the whole read. The
// original path sorted under the lock; the new path only copies there. These
// are synthetic lock-work measurements, not end-to-end polling latency.
func BenchmarkDiagnosticSnapshotLockedWork(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		m := diagnosticSnapshotFleet(n)
		for _, method := range []struct {
			name string
			read func(*Monitor) DiagnosticSnapshotSet
		}{
			{"original-sort-under-lock", legacyDiagnosticSnapshotRead},
			{"copy-under-lock", (*Monitor).copyDiagnosticSnapshots},
			{"complete-independent-read", (*Monitor).GetDiagnosticSnapshots},
		} {
			b.Run(fmt.Sprintf("%d/%s", n, method.name), func(b *testing.B) {
				b.ReportAllocs()
				for range b.N {
					got := method.read(m)
					if len(got.Guests) != n {
						b.Fatal("lost guest evidence")
					}
				}
			})
		}
	}
}
