package monitoring

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func TestPVEStoragePollRetainsOnlyUnrefreshedPriorRows(t *testing.T) {
	t.Setenv("PULSE_DISABLE_ZFS_MONITORING", "true")
	const instance = "pve"
	now := time.Now()
	old := now.Add(-time.Hour).UTC()
	m := &Monitor{state: models.NewState()}
	m.state.Storage = []models.Storage{
		// A duplicate ID is intentionally present in the old snapshot. Only
		// the last row participates in the node retention decision.
		{ID: "old-copy", Name: "empty-copy", Instance: instance, Node: "empty", LastSeen: old},
		{ID: "old-copy", Name: "offline-copy", Instance: instance, Node: "offline", LastSeen: old},
		{ID: "kept", Name: "kept", Instance: instance, Node: "empty", Used: 27, Total: 100, LastSeen: old},
		{ID: "old-fresh", Name: "old-fresh", Instance: instance, Node: "fresh", LastSeen: old},
		{ID: "failed", Name: "failed", Instance: instance, Node: "failed", LastSeen: old},
		{ID: "cluster-only", Name: "cluster-only", Instance: instance, Node: "cluster", LastSeen: old},
		{ID: "other", Name: "other", Instance: "peer", Node: "empty", LastSeen: old},
	}
	previous := m.state.GetSnapshot().Storage
	client := &fakeStorageClient{storageByNode: map[string][]proxmox.Storage{
		"empty":    nil,
		"new-node": nil,
		"fresh":    {{Storage: "local", Type: "dir", Total: 100, Used: 40, Available: 60, Enabled: 1, Active: 1}},
		// The fixture returns an error for the missing "failed" node.
	}}
	m.pollStorageWithNodes(t.Context(), instance, client, []proxmox.Node{
		{Node: "empty", Status: "online"},
		{Node: "new-node", Status: "online"},
		{Node: "fresh", Status: "online"},
		{Node: "failed", Status: "online"},
		{Node: "offline", Status: "offline"},
	})

	want := map[string]models.Storage{}
	for _, row := range previous {
		switch row.Name {
		case "offline-copy", "kept", "failed", "other":
			want[row.ID] = row
		}
	}
	got := m.state.GetSnapshot().Storage
	if len(got) != len(want)+1 {
		t.Fatalf("got %d rows, want retained %d and one fresh row", len(got), len(want))
	}
	fresh := false
	for _, row := range got {
		if row.ID == "pve-fresh-local" {
			fresh = true
			if row.Node != "fresh" || row.Instance != instance || row.Used != 40 ||
				row.Total != 100 || row.Free != 60 || row.Status != "available" || row.LastSeen.Before(now) {
				t.Errorf("fresh reading was not published correctly: %+v", row)
			}
			continue
		}
		if prior, ok := want[row.ID]; !ok || !reflect.DeepEqual(prior, row) {
			t.Errorf("unexpected or altered retained storage %s (%s)", row.ID, row.Node)
		}
		delete(want, row.ID)
	}
	if !fresh || len(want) != 0 {
		t.Fatal("poll failed to refresh the readable node or retain the unread rows")
	}
}

type blockingStoragePollPVEClient struct {
	stubPVEClient
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (c *blockingStoragePollPVEClient) GetAllStorage(ctx context.Context) ([]proxmox.Storage, error) {
	if c.calls.Add(1) == 1 {
		close(c.started)
		select {
		case <-c.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, nil
}

func TestPollStorageAsync_SkipsOverlappingPollForSameInstance(t *testing.T) {
	t.Parallel()
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := &blockingStoragePollPVEClient{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	monitor := &Monitor{
		runtimeCtx: runCtx,
		state:      models.NewState(),
	}
	cfg := &config.PVEInstance{MonitorStorage: true}

	monitor.pollStorageAsync(t.Context(), "pve1", cfg, client, nil)
	waitForSignal(t, client.started, time.Second, "expected first storage poll to start")

	// A second poll while the first is still running for the same instance must be skipped.
	monitor.pollStorageAsync(t.Context(), "pve1", cfg, client, nil)
	monitor.pollStorageAsync(t.Context(), "pve1", cfg, client, nil)
	if got := client.calls.Load(); got != 1 {
		t.Fatalf("overlapping GetAllStorage calls = %d, want 1", got)
	}

	close(client.release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		monitor.storagePollMu.Lock()
		busy := monitor.storagePollInFlight["pve1"]
		monitor.storagePollMu.Unlock()
		if !busy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Once finished, the next storage poll for the same instance proceeds normally.
	monitor.pollStorageAsync(t.Context(), "pve1", cfg, client, nil)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if client.calls.Load() >= 2 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("expected second storage poll after first completed, got calls=%d", client.calls.Load())
}
