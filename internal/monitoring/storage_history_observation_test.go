package monitoring

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func newHistoryObservationStore(t *testing.T) *metrics.Store {
	t.Helper()
	dir := t.TempDir()
	cfg := metrics.DefaultConfig(dir)
	cfg.DBPath = filepath.Join(dir, "metrics.db")
	store, err := metrics.NewStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// Storage history holds readings taken by the poll that writes them. A storage
// on an unreachable node keeps its last row on screen, but repeating that row
// into history draws a flat line for as long as the node is down, and an
// inactive storage reports no capacity, which is not 0% used.
func TestPollStorageRecordsOnlyObservedCapacity(t *testing.T) {
	t.Setenv("PULSE_DISABLE_ZFS_MONITORING", "true")
	const instance = "pve"
	store := newHistoryObservationStore(t)
	m := &Monitor{
		state:          models.NewState(),
		metricsHistory: NewMetricsHistory(16, time.Hour),
		metricsStore:   store,
	}
	local := func(used uint64) []proxmox.Storage {
		return []proxmox.Storage{{Storage: "local", Type: "dir", Total: 100, Used: used, Available: 100 - used, Enabled: 1, Active: 1}}
	}
	nas := proxmox.Storage{Storage: "nas", Type: "nfs", Shared: 1, Total: 1000, Used: 600, Available: 400, Enabled: 1, Active: 1}
	client := &fakeStorageClient{storageByNode: map[string][]proxmox.Storage{
		"up":   append(local(40), nas),
		"down": local(70),
	}}
	poll := func(downStatus string) {
		t.Helper()
		m.pollStorageWithNodes(t.Context(), instance, client, []proxmox.Node{
			{Node: "up", Status: "online"},
			{Node: "down", Status: downStatus},
		})
	}

	poll("online")
	// The second node goes down and the NAS stops answering: Proxmox then lists
	// the share as inactive with every size zero.
	client.storageByNode["up"] = append(local(41), proxmox.Storage{Storage: "nas", Type: "nfs", Shared: 1, Enabled: 1})
	poll("offline")
	poll("offline")

	store.Flush()
	for id, want := range map[string]struct {
		samples int
		last    float64
	}{
		"pve-up-local":    {3, 41},
		"pve-down-local":  {1, 70},
		"pve-cluster-nas": {1, 60},
	} {
		for _, metric := range []string{"usage", "used", "total", "avail"} {
			if got := m.metricsHistory.GetAllStorageMetrics(id, time.Hour)[metric]; len(got) != want.samples {
				t.Errorf("%s %s: %d samples, want %d: %+v", id, metric, len(got), want.samples, got)
			}
		}
		stored, err := store.Query("storage", id, "usage", time.Now().Add(-time.Hour), time.Now(), 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(stored) == 0 || stored[len(stored)-1].Value != want.last {
			t.Errorf("%s stored usage = %+v, want last %v", id, stored, want.last)
		}
	}

	kept := false
	for _, row := range m.state.GetSnapshot().Storage {
		kept = kept || (row.ID == "pve-down-local" && row.Used == 70)
	}
	if !kept {
		t.Error("the unreachable node's storage row must stay in state")
	}
}
