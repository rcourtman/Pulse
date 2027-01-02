package monitoring

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	recoverymanager "github.com/rcourtman/pulse-go-rewrite/internal/recovery/manager"
	recoverystore "github.com/rcourtman/pulse-go-rewrite/internal/recovery/store"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func recoveryIngestTestMonitor(t *testing.T) (*Monitor, *recoverymanager.Manager) {
	t.Helper()
	mtp := config.NewMultiTenantPersistence(t.TempDir())
	manager := recoverymanager.New(mtp)
	return &Monitor{recoveryManager: manager}, manager
}

func TestStartupBackupCleanupSynchronizesWithNodePublication(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	// There is no recovery manager: this exercises the startup snapshot,
	// not the subsequent store work.
	m := &Monitor{config: cfg}
	published := make(chan struct{})
	go func() {
		defer close(published)
		// Publish the PBS slice the same way canonical auto-registration
		// publishes staged node config, even for a PVE-only registration.
		config.Mu.Lock()
		cfg.PBSInstances = []config.PBSInstance{{Name: "new-pbs"}}
		config.Mu.Unlock()
	}()

	// No ordering between the writer and this call: -race catches a read
	// protected only by the otherwise unrelated monitor lock.
	m.purgeStalePVEPBSBackupsBestEffort(t.Context())
	<-published
}

// Removing a backup server shrinks the connection list in place while backup
// polls are being recorded. Reading it at that moment could index past its new
// end and stop the server. Run with -race.
func TestBackupIngestIsSafeWithPBSConnectionRemoval(t *testing.T) {
	m, manager := recoveryIngestTestMonitor(t)
	m.config = &config.Config{}
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg() error = %v", err)
	}
	defer store.Close()

	started := make(chan struct{})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for first := true; ; first = false {
			m.EditConfig(func() {
				m.config.PBSInstances = []config.PBSInstance{{Name: "removed"}, {Name: "kept"}}
			})
			if first {
				close(started)
			}
			m.EditConfig(func() {
				m.config.PBSInstances = append(m.config.PBSInstances[:0], m.config.PBSInstances[1:]...)
			})
			select {
			case <-stop:
				return
			default:
			}
		}
	}()
	<-started
	for range 300 {
		m.retireUnsettledBackupScopes(t.Context(), store, "default")
	}
	close(stop)
	<-done
}

func recoveryIngestTestPoint(id string, instance string, at time.Time) recovery.RecoveryPoint {
	return recovery.RecoveryPoint{
		ID:          id,
		Provider:    recovery.ProviderProxmoxPVE,
		Kind:        recovery.KindBackup,
		Mode:        recovery.ModeLocal,
		Outcome:     recovery.OutcomeSuccess,
		StartedAt:   &at,
		CompletedAt: &at,
		Details:     map[string]any{"instance": instance},
	}
}

func listRecoveryPointIDs(t *testing.T, manager *recoverymanager.Manager) map[string]bool {
	t.Helper()
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}
	points, _, err := store.ListPoints(context.Background(), recovery.ListPointsOptions{})
	if err != nil {
		t.Fatalf("ListPoints(): %v", err)
	}
	ids := make(map[string]bool, len(points))
	for _, p := range points {
		ids[p.ID] = true
	}
	return ids
}

// Regression test for the monitoring-layer wiring of #1580: a poll cycle's
// complete enumeration must delete in-scope points the source stopped
// reporting, so a backup deleted upstream cannot keep re-raising its alert.
func TestIngestRecoveryPointsBestEffortReconcilesScope(t *testing.T) {
	t.Parallel()
	m, manager := recoveryIngestTestMonitor(t)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}

	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	seed := []recovery.RecoveryPoint{
		recoveryIngestTestPoint("pve-backup:pve1-vzdump-100", "pve1", now),
		recoveryIngestTestPoint("pve-backup:pve1-vzdump-101", "pve1", now),
		// Same class, different instance: out of scope, must survive.
		recoveryIngestTestPoint("pve-backup:pve2-vzdump-100", "pve2", now),
	}
	if err := store.UpsertPoints(context.Background(), seed); err != nil {
		t.Fatalf("UpsertPoints(): %v", err)
	}

	// The next poll of pve1 enumerates only vzdump-100. An unusable row
	// must not interfere with reconciliation or be filtered in-place.
	points := []recovery.RecoveryPoint{
		recoveryIngestTestPoint(" \t", "pve1", now),
		recoveryIngestTestPoint("pve-backup:pve1-vzdump-100", "pve1", now),
	}
	m.ingestRecoveryPointsBestEffort(context.Background(), recoveryIngestBatch{
		points: points,
		reconcile: &recoveryReconcileScope{
			provider: string(recovery.ProviderProxmoxPVE),
			idPrefix: "pve-backup:",
			instance: "pve1",
		},
	})

	if points[0].ID != " \t" || points[1].ID != "pve-backup:pve1-vzdump-100" {
		t.Fatal("ingest rewrote the caller's inventory")
	}
	ids := listRecoveryPointIDs(t, manager)
	if ids["pve-backup:pve1-vzdump-101"] {
		t.Fatal("stale point pve-backup:pve1-vzdump-101 should have been reconciled away")
	}
	if !ids["pve-backup:pve1-vzdump-100"] {
		t.Fatal("still-enumerated point pve-backup:pve1-vzdump-100 must survive")
	}
	if !ids["pve-backup:pve2-vzdump-100"] {
		t.Fatal("other-instance point pve-backup:pve2-vzdump-100 must survive")
	}
}

// An empty enumeration is meaningful: the source reports no backups at all,
// so the whole scope clears (the delete-all-backups case from #1580).
func TestIngestRecoveryPointsBestEffortEmptyEnumerationClearsScope(t *testing.T) {
	t.Parallel()
	m, manager := recoveryIngestTestMonitor(t)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}

	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{
		recoveryIngestTestPoint("pve-backup:pve1-vzdump-100", "pve1", now),
		recoveryIngestTestPoint("pve-backup:pve2-vzdump-100", "pve2", now),
	}); err != nil {
		t.Fatalf("UpsertPoints(): %v", err)
	}

	m.ingestRecoveryPointsBestEffort(context.Background(), recoveryIngestBatch{
		points: nil,
		reconcile: &recoveryReconcileScope{
			provider: string(recovery.ProviderProxmoxPVE),
			idPrefix: "pve-backup:",
			instance: "pve1",
		},
	})

	ids := listRecoveryPointIDs(t, manager)
	if ids["pve-backup:pve1-vzdump-100"] {
		t.Fatal("pve1 scope should be empty after an empty enumeration")
	}
	if !ids["pve-backup:pve2-vzdump-100"] {
		t.Fatal("other-instance point must survive an empty pve1 enumeration")
	}
}

// A failed upsert must not reconcile: deleting on top of a failed batch could
// drop points the source still reports.
func TestIngestRecoveryPointsBestEffortSkipsReconcileWhenUpsertFails(t *testing.T) {
	t.Parallel()
	m, manager := recoveryIngestTestMonitor(t)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}

	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{
		recoveryIngestTestPoint("pve-backup:pve1-vzdump-100", "pve1", now),
		recoveryIngestTestPoint("pve-backup:pve1-vzdump-101", "pve1", now),
	}); err != nil {
		t.Fatalf("UpsertPoints(): %v", err)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	m.ingestRecoveryPointsBestEffort(cancelled, recoveryIngestBatch{
		points: []recovery.RecoveryPoint{
			recoveryIngestTestPoint("pve-backup:pve1-vzdump-100", "pve1", now),
		},
		reconcile: &recoveryReconcileScope{
			provider: string(recovery.ProviderProxmoxPVE),
			idPrefix: "pve-backup:",
			instance: "pve1",
		},
	})

	ids := listRecoveryPointIDs(t, manager)
	if !ids["pve-backup:pve1-vzdump-101"] {
		t.Fatal("reconcile must be skipped when the upsert fails; vzdump-101 was deleted")
	}
}

func TestIngestRecoveryPointsBestEffortPersistsProviderObservationAndPosture(t *testing.T) {
	t.Parallel()

	m, manager := recoveryIngestTestMonitor(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	point := recoveryIngestTestPoint("pve-backup:pve1-vzdump-100", "pve1", now)
	point.SubjectResourceID = "resource:vm-100"
	observation, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPVE,
		"pve-backup-enumeration",
		"pve1",
		recovery.OutcomeSuccess,
		recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient,
		false,
		now,
		now,
		nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation() error = %v", err)
	}

	m.ingestRecoveryPointsBestEffort(context.Background(), recoveryIngestBatch{
		points: []recovery.RecoveryPoint{point},
		observations: []recovery.ProtectionProviderObservation{
			observation,
		},
	})

	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}
	postures, _, err := store.ListProtectionPostures(
		context.Background(),
		recovery.ProtectionPostureQuery{
			SubjectResourceIDs: []string{"resource:vm-100"},
		},
	)
	if err != nil {
		t.Fatalf("ListProtectionPostures() error = %v", err)
	}
	if len(postures) != 1 ||
		postures[0].State != recovery.ProtectionStateProtected {
		t.Fatalf("postures = %#v, want one protected posture", postures)
	}
}

func TestIngestRecoveryPointsBestEffortPersistsProviderObservationBeforePointFailure(t *testing.T) {
	t.Parallel()

	m, manager := recoveryIngestTestMonitor(t)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	existing := recoveryIngestTestPoint("pve-backup:pve1-vzdump-100", "pve1", now)
	existing.SubjectResourceID = "resource:vm-100"
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{existing}); err != nil {
		t.Fatalf("UpsertPoints(existing): %v", err)
	}
	observation, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPVE,
		"pve-backup-enumeration",
		"pve1",
		recovery.OutcomeSuccess,
		recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient,
		false,
		now,
		now,
		nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation() error = %v", err)
	}

	invalidPoint := existing
	invalidPoint.ID = ""
	m.ingestRecoveryPointsBestEffort(context.Background(), recoveryIngestBatch{
		points:       []recovery.RecoveryPoint{invalidPoint},
		observations: []recovery.ProtectionProviderObservation{observation},
	})

	postures, _, err := store.ListProtectionPostures(
		context.Background(),
		recovery.ProtectionPostureQuery{
			SubjectResourceIDs: []string{"resource:vm-100"},
		},
	)
	if err != nil {
		t.Fatalf("ListProtectionPostures() error = %v", err)
	}
	if len(postures) != 1 ||
		postures[0].State != recovery.ProtectionStateProtected {
		t.Fatalf(
			"postures = %#v, want provider observation to survive point failure",
			postures,
		)
	}
}

func TestRecoveryIngestAcceptedProofCoalescesSameScope(t *testing.T) {
	t.Parallel()
	monitor := &Monitor{recoveryIngestRunning: true}
	scope := recoveryReconcileScope{
		provider: string(recovery.ProviderProxmoxPBS),
		idPrefix: "pbs-backup:",
		instance: "pbs-large",
	}

	monitor.enqueueRecoveryIngest(recoveryIngestBatch{
		points:    []recovery.RecoveryPoint{{ID: "pbs-backup:superseded"}},
		reconcile: &scope,
	})
	for i := 1; i < 64; i++ {
		monitor.enqueueRecoveryIngest(recoveryIngestBatch{
			points:    []recovery.RecoveryPoint{{ID: "pbs-backup:latest"}},
			reconcile: &scope,
		})
	}
	if got := len(monitor.recoveryIngestPending); got != 1 {
		t.Fatalf("pending complete enumerations = %d, want one same-scope latest batch", got)
	}
	if got := monitor.recoveryIngestPending[0].points[0].ID; got != "pbs-backup:latest" {
		t.Fatalf("pending point = %q, want latest complete enumeration", got)
	}
}

func TestRecoveryIngestPendingKeepsDistinctScopesAndEventBatches(t *testing.T) {
	t.Parallel()
	monitor := &Monitor{recoveryIngestRunning: true}
	pbsScope := recoveryReconcileScope{
		provider: string(recovery.ProviderProxmoxPBS),
		idPrefix: "pbs-backup:",
		instance: "pbs-a",
	}
	pveScope := recoveryReconcileScope{
		provider: string(recovery.ProviderProxmoxPVE),
		idPrefix: "pve-snapshot:",
		instance: "pve-a",
	}

	monitor.enqueueRecoveryIngest(recoveryIngestBatch{
		points:    []recovery.RecoveryPoint{{ID: "pbs-backup:1"}},
		reconcile: &pbsScope,
	})
	monitor.enqueueRecoveryIngest(recoveryIngestBatch{
		points:    []recovery.RecoveryPoint{{ID: "pve-snapshot:1"}},
		reconcile: &pveScope,
	})
	monitor.enqueueRecoveryIngest(recoveryIngestBatch{
		points: []recovery.RecoveryPoint{{ID: "pve-task:1"}},
	})

	if got := len(monitor.recoveryIngestPending); got != 3 {
		t.Fatalf("pending batches = %d, want two source enumerations and one event batch", got)
	}
}

// Partial PBS batches must stay before the complete recovery that supersedes
// them: coalescing across a non-authoritative batch would resurrect deleted
// points after a later successful empty enumeration.
func TestRecoveryIngestCompletePollCannotOvertakePartialBatch(t *testing.T) {
	t.Parallel()
	m, manager := recoveryIngestTestMonitor(t)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m.recoveryIngestRunning = true
	scope := recoveryReconcileScope{provider: string(recovery.ProviderProxmoxPVE), idPrefix: "pve-backup:", instance: "pve1"}
	point := recoveryIngestTestPoint("pve-backup:old", "pve1", time.Now().UTC())
	m.enqueueRecoveryIngest(recoveryIngestBatch{points: []recovery.RecoveryPoint{point}, reconcile: &scope})
	m.enqueueRecoveryIngest(recoveryIngestBatch{points: []recovery.RecoveryPoint{point}})
	m.enqueueRecoveryIngest(recoveryIngestBatch{reconcile: &scope})
	// Repeated complete recovery may still coalesce on its own side of the barrier.
	m.enqueueRecoveryIngest(recoveryIngestBatch{reconcile: &scope})
	if got := len(m.recoveryIngestPending); got != 3 {
		t.Fatalf("pending=%d, want complete/partial/complete in source order", got)
	}
	for _, batch := range m.recoveryIngestPending {
		m.ingestRecoveryPointsBestEffort(context.Background(), batch)
	}
	if ids := listRecoveryPointIDs(t, manager); len(ids) != 0 {
		t.Fatalf("partial history resurrected after authoritative empty recovery: %v", ids)
	}
}

func TestRecoveryIngestKeepsOverlappingSnapshotReadScopesInOrder(t *testing.T) {
	t.Parallel()
	m := &Monitor{recoveryIngestRunning: true}
	guestA := recoverystore.PVESnapshotGuest{Node: "node-a", Kind: "qemu", VMID: 101}
	guestB := recoverystore.PVESnapshotGuest{Node: "node-b", Kind: "qemu", VMID: 202}
	enqueue := func(guests ...recoverystore.PVESnapshotGuest) {
		targets := make(map[recoverystore.PVESnapshotGuest]struct{}, len(guests))
		for _, guest := range guests {
			targets[guest] = struct{}{}
		}
		m.enqueueRecoveryIngest(recoveryIngestBatch{reconcile: &recoveryReconcileScope{
			provider: string(recovery.ProviderProxmoxPVE), idPrefix: "pve-snapshot:", instance: "site",
			snapshotGuests: targets,
		}})
	}
	enqueue(guestA, guestB)
	enqueue(guestB)
	enqueue(guestA)
	want := []map[recoverystore.PVESnapshotGuest]struct{}{
		{guestA: {}, guestB: {}}, {guestB: {}}, {guestA: {}},
	}
	if len(m.recoveryIngestPending) != len(want) {
		t.Fatalf("expected three pending overlapping read scopes, got %d", len(m.recoveryIngestPending))
	}
	for i, batch := range m.recoveryIngestPending {
		if !reflect.DeepEqual(want[i], batch.reconcile.snapshotGuests) {
			t.Fatalf("read scope %d was reordered or replaced: %v", i, batch.reconcile.snapshotGuests)
		}
	}
}

func TestRecoveryIngestDisjointSnapshotBatchDoesNotBlockPBSCoalescing(t *testing.T) {
	t.Parallel()
	m := &Monitor{recoveryIngestRunning: true}
	pbsScope := recoveryReconcileScope{
		provider: string(recovery.ProviderProxmoxPBS),
		idPrefix: "pbs-backup:",
		instance: "pbs-main",
	}
	snapshotScope := recoveryReconcileScope{
		provider: string(recovery.ProviderProxmoxPVE),
		idPrefix: "pve-snapshot:",
		instance: "pve-1",
		snapshotGuests: map[recoverystore.PVESnapshotGuest]struct{}{
			{Node: "pve1", Kind: "qemu", VMID: 101}: {},
		},
	}

	m.enqueueRecoveryIngest(recoveryIngestBatch{
		points:    []recovery.RecoveryPoint{{ID: "pbs-backup:old"}},
		reconcile: &pbsScope,
	})
	m.enqueueRecoveryIngest(recoveryIngestBatch{
		points:    []recovery.RecoveryPoint{{ID: "pve-snapshot:1"}},
		reconcile: &snapshotScope,
	})
	m.enqueueRecoveryIngest(recoveryIngestBatch{
		points:    []recovery.RecoveryPoint{{ID: "pbs-backup:newest"}},
		reconcile: &pbsScope,
	})

	if got := len(m.recoveryIngestPending); got != 2 {
		t.Fatalf("pending batches = %d, want 2 (coalesced PBS batch + disjoint PVE snapshot batch)", got)
	}
	if got := m.recoveryIngestPending[0].points[0].ID; got != "pbs-backup:newest" {
		t.Fatalf("pending PBS batch point = %q, want pbs-backup:newest", got)
	}
	if got := m.recoveryIngestPending[1].points[0].ID; got != "pve-snapshot:1" {
		t.Fatalf("pending snapshot batch point = %q, want pve-snapshot:1", got)
	}
}

// Snapshot inventory in memory can be empty after an ordinary monitor
// replacement while its durable recovery points still exist. Exercise the
// actual poll, ingest queue and public store reader, not database internals.
type snapshotRecoveryClient struct {
	*snapshotCollectionClient
	afterStorage func()
}

func (c *snapshotRecoveryClient) GetStorage(context.Context, string) ([]proxmox.Storage, error) {
	if c.afterStorage != nil {
		c.afterStorage()
	}
	return nil, nil
}

type snapshotRecoveryFixture struct {
	m      *Monitor
	store  *recoverystore.Store
	client *snapshotRecoveryClient
	kind   string
}

func newSnapshotRecoveryFixture(t *testing.T, kind string) *snapshotRecoveryFixture {
	t.Helper()
	m, manager := recoveryIngestTestMonitor(t)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatal(err)
	}
	f := &snapshotRecoveryFixture{m: m, store: store, kind: kind,
		client: &snapshotRecoveryClient{snapshotCollectionClient: &snapshotCollectionClient{replies: map[string]snapshotCollectionReply{}}}}
	f.coldState(true)
	at := time.Now().UTC().Add(-16 * 24 * time.Hour).Truncate(time.Second)
	for _, guest := range []string{"node-a/101", "node-b/202"} {
		f.client.replies[kind+"/"+guest] = snapshotCollectionReply{snapshots: []proxmox.Snapshot{{Name: "weekly", SnapTime: at.Unix(), Description: "accepted listing"}}}
	}
	t.Cleanup(func() { f.wait(t); _ = store.Close() })
	return f
}

func (f *snapshotRecoveryFixture) coldState(withInventory bool) {
	f.m.state = models.NewState()
	if !withInventory {
		return
	}
	for _, site := range []string{"site", "other-site"} {
		var vms []models.VM
		var containers []models.Container
		for _, guest := range []struct {
			node string
			id   int
		}{{"node-a", 101}, {"node-b", 202}} {
			if site == "other-site" && guest.id != 101 {
				continue
			}
			id := makeGuestID(site, guest.node, guest.id)
			if f.kind == "qemu" {
				vms = append(vms, models.VM{ID: id, Instance: site, Node: guest.node, VMID: guest.id, Name: "database", Type: f.kind})
			} else {
				containers = append(containers, models.Container{ID: id, Instance: site, Node: guest.node, VMID: guest.id, Name: "database", Type: f.kind})
			}
		}
		f.m.state.UpdateGuestsForInstance(site, vms, containers)
	}
}

func (f *snapshotRecoveryFixture) wait(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		f.m.recoveryIngestMu.Lock()
		running := f.m.recoveryIngestRunning
		f.m.recoveryIngestMu.Unlock()
		if !running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("snapshot recovery ingest did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

func (f *snapshotRecoveryFixture) poll(t *testing.T, site string) {
	t.Helper()
	f.m.pollGuestSnapshots(context.Background(), site, f.client)
	f.wait(t)
}

func (f *snapshotRecoveryFixture) points(t *testing.T) map[string]recovery.RecoveryPoint {
	t.Helper()
	points, _, err := f.store.ListPoints(context.Background(), recovery.ListPointsOptions{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]recovery.RecoveryPoint, len(points))
	for _, point := range points {
		out[point.ID] = point
	}
	return out
}

func TestPVESnapshotIncompletePollRetainsRecoveryHistory(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"qemu", "lxc"} {
		for _, cold := range []bool{false, true} {
			for _, failure := range []string{"503 unavailable", "403 forbidden", "596 node unavailable", "invalid snapshot response"} {
				t.Run(fmt.Sprintf("%s/cold=%t/%s", kind, cold, failure), func(t *testing.T) {
					f := newSnapshotRecoveryFixture(t, kind)
					f.poll(t, "site")
					f.poll(t, "other-site")
					before := f.points(t)
					if len(before) != 3 {
						t.Fatalf("control has %d points, want three", len(before))
					}
					if cold {
						f.coldState(true)
					}
					// A rejected response may contain data, but neither its rows
					// nor its absence can replace the last accepted observation.
					f.client.replies[kind+"/node-a/101"] = snapshotCollectionReply{
						snapshots: []proxmox.Snapshot{{Name: "unaccepted", SnapTime: time.Now().Unix()}}, err: fmt.Errorf("%s", failure)}
					f.client.replies[kind+"/node-b/202"] = snapshotCollectionReply{snapshots: []proxmox.Snapshot{{Name: "fresh-peer", SnapTime: time.Now().Add(-time.Hour).Unix()}}}
					for range 3 {
						f.poll(t, "site")
					}
					after := f.points(t)
					failedID, otherID := "pve-snapshot:site-node-a-101-weekly", "pve-snapshot:other-site-node-a-101-weekly"
					if !reflect.DeepEqual(before[failedID], after[failedID]) {
						t.Fatalf("failed guest lost or renewed its durable point: before=%+v after=%+v", before[failedID], after[failedID])
					}
					if !reflect.DeepEqual(before[otherID], after[otherID]) || len(after) != 4 || after["pve-snapshot:site-node-b-202-fresh-peer"].ID == "" {
						t.Fatalf("partial poll changed other scope or failed to ingest accepted peer: %+v", after)
					}
					// Deletion waits for a complete pass, not for another guest
					// to happen to succeed. Accepted empty lists still remove
					// this instance's snapshots once the full scope is readable.
					f.client.replies[kind+"/node-a/101"] = snapshotCollectionReply{}
					f.client.replies[kind+"/node-b/202"] = snapshotCollectionReply{}
					f.poll(t, "site")
					after = f.points(t)
					if len(after) != 1 || !reflect.DeepEqual(before[otherID], after[otherID]) {
						t.Fatalf("complete empty listing failed to clear only its own scope: %+v", after)
					}
				})
			}
		}
	}
}

func TestPVESnapshotUnobservedInventoryPreservesRecoveryHistory(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"qemu", "lxc"} {
		for _, noInventory := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/no-inventory=%t", kind, noInventory), func(t *testing.T) {
				f := newSnapshotRecoveryFixture(t, kind)
				f.poll(t, "site")
				before := f.points(t)
				f.coldState(!noInventory)
				for key := range f.client.replies {
					f.client.replies[key] = snapshotCollectionReply{err: fmt.Errorf("503 unavailable")}
				}
				f.poll(t, "site")
				if !reflect.DeepEqual(before, f.points(t)) {
					t.Fatal("unobserved scope deleted or renewed durable snapshots")
				}
			})
		}
	}
}

func TestPVESnapshotCancelledAfterListingsCannotReconcile(t *testing.T) {
	t.Parallel()
	f := newSnapshotRecoveryFixture(t, "qemu")
	f.poll(t, "site")
	before := f.points(t)
	f.coldState(true)
	for key := range f.client.replies {
		f.client.replies[key] = snapshotCollectionReply{snapshots: []proxmox.Snapshot{{Name: "new", SnapTime: time.Now().Unix()}}}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Sizing runs after every successful listing, before durable ingestion.
	f.client.afterStorage = cancel
	f.m.pollGuestSnapshots(ctx, "site", f.client)
	f.wait(t)
	if ctx.Err() == nil {
		t.Fatal("control did not cancel the poll after the listings")
	}
	after := f.points(t)
	for id, point := range before {
		if !reflect.DeepEqual(point, after[id]) {
			t.Fatalf("cancelled poll reconciled away accepted history %s", id)
		}
	}
	if len(after) != 4 {
		t.Fatalf("accepted pre-cancellation listings should remain useful, points=%d", len(after))
	}
}

func TestPVESnapshotCompleteRecoveryKeepsOtherClassesAndUnpolledRows(t *testing.T) {
	t.Parallel()
	f := newSnapshotRecoveryFixture(t, "lxc")
	f.poll(t, "site")
	at := time.Now().UTC().Add(-time.Hour)
	unrelated := []recovery.RecoveryPoint{
		recoveryIngestTestPoint("pve-backup:site-archive", "site", at),
		recoveryIngestTestPoint("pve-task:site-job", "site", at),
	}
	if err := f.store.UpsertPoints(context.Background(), unrelated); err != nil {
		t.Fatal(err)
	}
	before := f.points(t)
	// Even if every current target succeeds, a carried-forward row belongs to
	// a guest that was not read and cannot authorise instance-wide deletion.
	f.m.state.UpdateGuestsForInstance("site", nil, []models.Container{{ID: makeGuestID("site", "node-a", 101), Instance: "site", Node: "node-a", VMID: 101, Type: "lxc"}})
	f.client.replies["lxc/node-a/101"] = snapshotCollectionReply{}
	f.poll(t, "site")
	if !reflect.DeepEqual(before, f.points(t)) {
		t.Fatal("unpolled carried-forward guest permitted durable reconciliation")
	}
	// Restoring the same inventory and accepting new listings replaces old
	// snapshots without deleting independent archive or execution records.
	f.coldState(true)
	for key := range f.client.replies {
		f.client.replies[key] = snapshotCollectionReply{snapshots: []proxmox.Snapshot{{Name: "recovered", SnapTime: at.Unix()}}}
	}
	f.poll(t, "site")
	after := f.points(t)
	for _, point := range unrelated {
		if !reflect.DeepEqual(before[point.ID], after[point.ID]) {
			t.Fatalf("snapshot recovery changed another class: %s", point.ID)
		}
	}
	if len(after) != 4 || after["pve-snapshot:site-node-a-101-recovered"].ID == "" || after["pve-snapshot:site-node-b-202-recovered"].ID == "" {
		t.Fatalf("ordinary complete recovery failed to replace snapshot identities: %+v", after)
	}
}

// The first PBS polls after a restart run before guests have loaded. Their empty
// answer must not clear a guest a backup could belong to (#2681).
func TestRecoveryIngestKeepsUnsettledGuestsUntilAPollCanEvaluateThem(t *testing.T) {
	t.Parallel()
	m, manager := recoveryIngestTestMonitor(t)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	observation, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPVE,
		"pve-backup-enumeration",
		"Home",
		recovery.OutcomeUnknown,
		recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient,
		false,
		now.Add(-time.Minute),
		now,
		nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation(): %v", err)
	}
	taskTime := now.Add(-time.Hour)
	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{
		observations: []recovery.ProtectionProviderObservation{observation},
		points: []recovery.RecoveryPoint{{
			ID: "pve-task:web1", Provider: recovery.ProviderProxmoxPVE, Kind: recovery.KindOther, Mode: recovery.ModeLocal,
			Outcome: recovery.OutcomeSuccess, CompletedAt: &taskTime, SubjectResourceID: "resource:web1", ProviderScope: "Home",
		}},
	})
	state := func() recovery.ProtectionState {
		t.Helper()
		postures, _, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{SubjectResourceIDs: []string{"resource:web1"}, Page: 1, Limit: 1})
		if err != nil || len(postures) != 1 {
			t.Fatalf("ListProtectionPostures() = %v, %v", postures, err)
		}
		return postures[0].State
	}
	pbs := func() *recoveryReconcileScope {
		return &recoveryReconcileScope{provider: string(recovery.ProviderProxmoxPBS), idPrefix: "pbs-backup:", instance: "shared-pbs"}
	}
	if got := state(); got != recovery.ProtectionStateUnprotected {
		t.Fatalf("no snapshot yet: state = %s, want unprotected", got)
	}

	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{reconcile: pbs(), evaluatedSubjects: []string{"resource:web1"}, unsettledSubjects: []string{"resource:web1"}})
	if got := state(); got != recovery.ProtectionStateUnknown {
		t.Fatalf("unsettled snapshot: state = %s, want unknown", got)
	}

	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{reconcile: pbs()})
	if got := state(); got != recovery.ProtectionStateUnknown {
		t.Fatalf("poll with no guests known: state = %s, want the last answer, unknown", got)
	}

	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{reconcile: pbs(), evaluatedSubjects: []string{"resource:other"}})
	if got := state(); got != recovery.ProtectionStateUnknown {
		t.Fatalf("poll before this guest loaded: state = %s, want the last answer, unknown", got)
	}

	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{reconcile: pbs(), evaluatedSubjects: []string{"resource:web1"}})
	if got := state(); got != recovery.ProtectionStateUnprotected {
		t.Fatalf("settled: state = %s, want unprotected", got)
	}
}

// A removed connection never polls again, so any later ingest clears its answer.
func TestRecoveryIngestForgetsUnsettledGuestsOfARemovedConnection(t *testing.T) {
	t.Parallel()
	m, manager := recoveryIngestTestMonitor(t)
	m.config = &config.Config{PBSInstances: []config.PBSInstance{{Name: "shared-pbs"}}}
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	observation, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPVE,
		"pve-backup-enumeration",
		"Home",
		recovery.OutcomeUnknown,
		recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient,
		false,
		now.Add(-time.Minute),
		now,
		nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation(): %v", err)
	}
	taskTime := now.Add(-time.Hour)
	points := []recovery.RecoveryPoint{{
		ID: "pve-task:web1", Provider: recovery.ProviderProxmoxPVE, Kind: recovery.KindOther, Mode: recovery.ModeLocal,
		Outcome: recovery.OutcomeSuccess, CompletedAt: &taskTime, SubjectResourceID: "resource:web1", ProviderScope: "Home",
	}}
	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{observations: []recovery.ProtectionProviderObservation{observation}, points: points})
	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{
		reconcile:         &recoveryReconcileScope{provider: string(recovery.ProviderProxmoxPBS), idPrefix: "pbs-backup:", instance: "shared-pbs"},
		evaluatedSubjects: []string{"resource:web1"},
		unsettledSubjects: []string{"resource:web1"},
	})
	state := func() recovery.ProtectionState {
		t.Helper()
		postures, _, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{SubjectResourceIDs: []string{"resource:web1"}, Page: 1, Limit: 1})
		if err != nil || len(postures) != 1 {
			t.Fatalf("ListProtectionPostures() = %v, %v", postures, err)
		}
		return postures[0].State
	}
	if got := state(); got != recovery.ProtectionStateUnknown {
		t.Fatalf("connection configured: state = %s, want unknown", got)
	}

	// The next ingest is only a PVE poll's points.
	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{points: points})
	if got := state(); got != recovery.ProtectionStateUnknown {
		t.Fatalf("connection still configured after another ingest: state = %s, want unknown", got)
	}

	m.config = &config.Config{}
	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{points: points})
	if got := state(); got != recovery.ProtectionStateUnprotected {
		t.Fatalf("connection removed: state = %s, want unprotected", got)
	}
}

func TestRecoveryIngestDigestPreservesBytesAcrossFlushesAndReuse(t *testing.T) {
	t.Parallel()
	h := recoveryDigestWriter{hash: sha256.New()}
	payload := strings.Repeat("backup λ ", len(h.buf))
	for _, n := range []int{0, len(h.buf) - 11, len(h.buf) - 9, len(h.buf) - 8, len(h.buf) + 7} {
		prefix := strings.Repeat("a", n)
		const value int64 = -42
		wantBytes := binary.LittleEndian.AppendUint64(nil, uint64(len(prefix)))
		wantBytes = append(wantBytes, prefix...)
		wantBytes = append(wantBytes, 'X')
		wantBytes = binary.LittleEndian.AppendUint64(wantBytes, uint64(value+int64(n)))
		wantBytes = binary.LittleEndian.AppendUint64(wantBytes, uint64(len(payload)))
		wantBytes = append(wantBytes, payload...)
		wantBytes = append(wantBytes, 1)

		hashWriteString(&h, prefix)
		h.writeByte('X')
		hashWriteInt64(&h, value+int64(n))
		hashWriteString(&h, payload)
		hashWriteBool(&h, true)
		if got, want := h.sum256(), sha256.Sum256(wantBytes); got != want {
			t.Fatalf("prefix length %d: digest = %x, want %x", n, got, want)
		}
	}
	if got, want := h.sum256(), sha256.Sum256(nil); got != want {
		t.Fatalf("empty stream after reuse: digest = %x, want %x", got, want)
	}
}

func TestRecoveryIngestSkipsUnchangedCompleteInventoryAndAppliesDeltas(t *testing.T) {
	t.Parallel()
	m, manager := recoveryIngestTestMonitor(t)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}
	ctx := context.Background()

	scope := &recoveryReconcileScope{
		provider: string(recovery.ProviderProxmoxPBS),
		idPrefix: "pbs-backup:",
		instance: "pbs-main",
	}
	baseBackup := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	t1 := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Millisecond)
	t2 := t1.Add(time.Minute)
	t3 := t2.Add(time.Minute)
	t4 := t3.Add(time.Minute)
	t5 := t4.Add(time.Minute)

	boolPtr := func(v bool) *bool { return &v }
	makePoint := func(id string, verified bool, outcome recovery.Outcome, ingestedAt time.Time) recovery.RecoveryPoint {
		t.Helper()
		p := recovery.RecoveryPoint{
			ID:                   id,
			Provider:             recovery.ProviderProxmoxPBS,
			ProviderScope:        "pbs-main",
			Kind:                 recovery.KindBackup,
			Mode:                 recovery.ModeRemote,
			Outcome:              outcome,
			StartedAt:            &baseBackup,
			CompletedAt:          &baseBackup,
			Verified:             boolPtr(verified),
			SubjectResourceID:    "proxmox:vm:pve:100",
			RepositoryResourceID: "pbs:datastore:pbs-main:store",
			RepositoryRef:        &recovery.ExternalRef{Type: "pbs-datastore", ID: "pbs-main:store", Namespace: "pbs-main"},
			Details:              map[string]any{"vmid": "100"},
		}
		ev, err := recovery.NewRecoveryPointEvidence(p, "pbs-backup-inventory", ingestedAt)
		if err != nil {
			t.Fatalf("NewRecoveryPointEvidence: %v", err)
		}
		p.Evidence = ev
		return p
	}
	makeObs := func(completeness recovery.ProtectionHistoryCompleteness, perms operationaltrust.EvidencePermissions, at time.Time) recovery.ProtectionProviderObservation {
		t.Helper()
		obs, err := recovery.NewProtectionProviderObservation(
			recovery.ProviderProxmoxPBS, "pbs-backup-inventory", "pbs-main",
			recovery.OutcomeSuccess, completeness, perms, true, at, at, nil,
		)
		if err != nil {
			t.Fatalf("NewProtectionProviderObservation: %v", err)
		}
		return obs
	}
	pointIngestedAt := func(id string) time.Time {
		t.Helper()
		pts, _, err := store.ListPoints(ctx, recovery.ListPointsOptions{Provider: recovery.ProviderProxmoxPBS, Limit: 20})
		if err != nil {
			t.Fatalf("ListPoints: %v", err)
		}
		for _, p := range pts {
			if p.ID == id && p.Evidence != nil {
				return p.Evidence.IngestedAt
			}
		}
		return time.Time{}
	}

	// Poll 1: initial complete healthy inventory persists both points.
	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{
		observations: []recovery.ProtectionProviderObservation{
			makeObs(recovery.ProtectionHistoryComplete, operationaltrust.EvidencePermissionsSufficient, t1),
		},
		points: []recovery.RecoveryPoint{
			makePoint("pbs-backup:pbs-main:store:vm:100:1", true, recovery.OutcomeSuccess, t1),
			makePoint("pbs-backup:pbs-main:store:vm:100:2", false, recovery.OutcomeSuccess, t1),
		},
		reconcile: scope,
	})
	if got := pointIngestedAt("pbs-backup:pbs-main:store:vm:100:1"); !got.Equal(t1) {
		t.Fatalf("poll 1 point 1 ingestedAt = %v, want %v", got, t1)
	}

	// Poll 2: semantically identical complete poll at t2 must NOT rewrite unchanged rows.
	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{
		observations: []recovery.ProtectionProviderObservation{
			makeObs(recovery.ProtectionHistoryComplete, operationaltrust.EvidencePermissionsSufficient, t2),
		},
		points: []recovery.RecoveryPoint{
			makePoint("pbs-backup:pbs-main:store:vm:100:1", true, recovery.OutcomeSuccess, t2),
			makePoint("pbs-backup:pbs-main:store:vm:100:2", false, recovery.OutcomeSuccess, t2),
		},
		reconcile: scope,
	})
	if got := pointIngestedAt("pbs-backup:pbs-main:store:vm:100:1"); !got.Equal(t1) {
		t.Fatalf("unchanged poll 2 rewrote point 1: ingestedAt = %v, want preserved %v", got, t1)
	}
	if got := pointIngestedAt("pbs-backup:pbs-main:store:vm:100:2"); !got.Equal(t1) {
		t.Fatalf("unchanged poll 2 rewrote point 2: ingestedAt = %v, want preserved %v", got, t1)
	}

	// Poll 3: only point 2 changes verification false -> true; point 1 stays untouched while point 2 updates.
	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{
		observations: []recovery.ProtectionProviderObservation{
			makeObs(recovery.ProtectionHistoryComplete, operationaltrust.EvidencePermissionsSufficient, t3),
		},
		points: []recovery.RecoveryPoint{
			makePoint("pbs-backup:pbs-main:store:vm:100:1", true, recovery.OutcomeSuccess, t3),
			makePoint("pbs-backup:pbs-main:store:vm:100:2", true, recovery.OutcomeSuccess, t3),
		},
		reconcile: scope,
	})
	if got := pointIngestedAt("pbs-backup:pbs-main:store:vm:100:1"); !got.Equal(t1) {
		t.Fatalf("delta poll 3 needlessly rewrote unchanged point 1: ingestedAt = %v, want %v", got, t1)
	}
	if got := pointIngestedAt("pbs-backup:pbs-main:store:vm:100:2"); !got.Equal(t3) {
		t.Fatalf("delta poll 3 did not update changed point 2: ingestedAt = %v, want %v", got, t3)
	}

	// Poll 4: point 2 is pruned on PBS -> reconcile deletes it while keeping point 1.
	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{
		observations: []recovery.ProtectionProviderObservation{
			makeObs(recovery.ProtectionHistoryComplete, operationaltrust.EvidencePermissionsSufficient, t4),
		},
		points: []recovery.RecoveryPoint{
			makePoint("pbs-backup:pbs-main:store:vm:100:1", true, recovery.OutcomeSuccess, t4),
		},
		reconcile: scope,
	})
	if got := pointIngestedAt("pbs-backup:pbs-main:store:vm:100:2"); !got.IsZero() {
		t.Fatalf("removed point 2 still present after poll 4 (ingestedAt=%v)", got)
	}

	// Poll 5: partial observation bypasses steady-state skip so re-read point 1 renews its IngestedAt for pointConfirmedByObservation.
	m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{
		observations: []recovery.ProtectionProviderObservation{
			makeObs(recovery.ProtectionHistoryPartial, operationaltrust.EvidencePermissionsPartial, t5),
		},
		points: []recovery.RecoveryPoint{
			makePoint("pbs-backup:pbs-main:store:vm:100:1", true, recovery.OutcomeSuccess, t5),
		},
	})
	if got := pointIngestedAt("pbs-backup:pbs-main:store:vm:100:1"); !got.Equal(t5) {
		t.Fatalf("partial poll 5 did not renew re-read point 1 evidence: ingestedAt = %v, want %v", got, t5)
	}

	// Poll 6 & 7: OutcomeRunning points always renew IngestedAt even across identical complete polls.
	t6 := t5.Add(time.Minute)
	t7 := t6.Add(time.Minute)
	for _, at := range []time.Time{t6, t7} {
		m.ingestRecoveryPointsBestEffort(ctx, recoveryIngestBatch{
			observations: []recovery.ProtectionProviderObservation{
				makeObs(recovery.ProtectionHistoryComplete, operationaltrust.EvidencePermissionsSufficient, at),
			},
			points: []recovery.RecoveryPoint{
				makePoint("pbs-backup:pbs-main:store:vm:100:1", true, recovery.OutcomeSuccess, at),
				makePoint("pbs-backup:pbs-main:store:vm:100:running", false, recovery.OutcomeRunning, at),
			},
			reconcile: scope,
		})
	}
	if got := pointIngestedAt("pbs-backup:pbs-main:store:vm:100:1"); !got.Equal(t6) {
		t.Fatalf("completed point 1 should not be rewritten on poll 7: ingestedAt = %v, want %v", got, t6)
	}
	if got := pointIngestedAt("pbs-backup:pbs-main:store:vm:100:running"); !got.Equal(t7) {
		t.Fatalf("running point must renew IngestedAt on every poll: ingestedAt = %v, want %v", got, t7)
	}
}

// recoveryDatabaseDigest covers every byte Pulse keeps for Recovery, so equal
// digests mean a poll wrote nothing. The -shm file is SQLite's shared memory.
func recoveryDatabaseDigest(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	files := 0
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.Contains(entry.Name(), "recovery") || strings.HasSuffix(path, "-shm") {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files++
		fmt.Fprintf(h, "%s %d\n", path, len(content))
		_, _ = h.Write(content)
		return nil
	})
	if err != nil || files == 0 {
		t.Fatalf("read recovery database: files=%d err=%v", files, err)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

type incompleteReadFixture struct {
	m     *Monitor
	store *recoverystore.Store
	dir   string
	start time.Time
}

func newIncompleteReadFixture(t *testing.T) *incompleteReadFixture {
	t.Helper()
	dir := t.TempDir()
	manager := recoverymanager.New(config.NewMultiTenantPersistence(dir))
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &incompleteReadFixture{
		m: &Monitor{recoveryManager: manager}, store: store, dir: dir,
		start: time.Now().UTC().Add(-30 * time.Minute).Truncate(time.Millisecond),
	}
}

func (f *incompleteReadFixture) at(minute int) time.Time {
	return f.start.Add(time.Duration(minute) * time.Minute)
}

func (f *incompleteReadFixture) point(t *testing.T, instance string, vmid int, outcome recovery.Outcome, minute int) recovery.RecoveryPoint {
	t.Helper()
	taken := f.start.Add(-2 * time.Hour)
	p := recovery.RecoveryPoint{
		ID:       fmt.Sprintf("pbs-backup:%s:store:vm:%d", instance, vmid),
		Provider: recovery.ProviderProxmoxPBS, ProviderScope: instance,
		Kind: recovery.KindBackup, Mode: recovery.ModeRemote, Outcome: outcome,
		StartedAt: &taken, CompletedAt: &taken,
		SubjectResourceID: fmt.Sprintf("proxmox:vm:pve:%d", vmid),
		RepositoryRef:     &recovery.ExternalRef{Type: "pbs-datastore", ID: instance + ":store", Namespace: instance},
	}
	evidence, err := recovery.NewRecoveryPointEvidence(p, "pbs-backup-inventory", f.at(minute))
	if err != nil {
		t.Fatalf("NewRecoveryPointEvidence: %v", err)
	}
	p.Evidence = evidence
	return p
}

func (f *incompleteReadFixture) observation(t *testing.T, instance string, history recovery.ProtectionHistoryCompleteness, unread string, minute int) recovery.ProtectionProviderObservation {
	t.Helper()
	permissions, state := operationaltrust.EvidencePermissionsSufficient, recovery.OutcomeSuccess
	switch history {
	case recovery.ProtectionHistoryPartial:
		permissions = operationaltrust.EvidencePermissionsPartial
	case recovery.ProtectionHistoryUnavailable:
		permissions, state = operationaltrust.EvidencePermissionsUnknown, recovery.OutcomeFailed
	}
	observation, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPBS, "pbs-backup-inventory", instance,
		state, history, permissions, false, f.at(minute), f.at(minute), nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation: %v", err)
	}
	if unread != "" {
		observation = observation.WithUnreadScopes([]recovery.ProtectionUnreadScope{{
			Kind: recovery.ProtectionUnreadScopeNamespace, Storage: "store", Namespace: unread,
		}})
	}
	return observation
}

func (f *incompleteReadFixture) ingest(observation recovery.ProtectionProviderObservation, points ...recovery.RecoveryPoint) {
	batch := recoveryIngestBatch{observations: []recovery.ProtectionProviderObservation{observation}, points: points}
	if observation.HistoryCompleteness == recovery.ProtectionHistoryComplete {
		batch.reconcile = &recoveryReconcileScope{
			provider: string(observation.Provider), idPrefix: "pbs-backup:", instance: observation.Scope,
		}
	}
	f.m.ingestRecoveryPointsBestEffort(context.Background(), batch)
}

// ingestedAt maps each stored point to the read that last wrote it.
func (f *incompleteReadFixture) ingestedAt(t *testing.T) map[string]time.Time {
	t.Helper()
	points, _, err := f.store.ListPoints(context.Background(), recovery.ListPointsOptions{Limit: 100})
	if err != nil {
		t.Fatalf("ListPoints: %v", err)
	}
	out := make(map[string]time.Time, len(points))
	for _, p := range points {
		if p.Evidence != nil {
			out[p.ID] = p.Evidence.IngestedAt
		}
	}
	return out
}

func (f *incompleteReadFixture) requireWrittenAt(t *testing.T, step string, p recovery.RecoveryPoint, minute int) {
	t.Helper()
	if got := f.ingestedAt(t)[p.ID]; !got.Equal(f.at(minute)) {
		t.Fatalf("%s: %s was last written by the read at %v, want %v", step, p.ID, got, f.at(minute))
	}
}

// A connection with a lasting gap repeats the same incomplete read. Repeating
// it must not rewrite the history, and any change must still be written in full.
func TestRecoveryIngestSkipsUnchangedIncompleteRead(t *testing.T) {
	t.Parallel()
	f := newIncompleteReadFixture(t)
	partial := recovery.ProtectionHistoryPartial
	read := func(minute int, unread string, vmids ...int) {
		t.Helper()
		points := make([]recovery.RecoveryPoint, 0, len(vmids))
		for _, vmid := range vmids {
			points = append(points, f.point(t, "pbs-main", vmid, recovery.OutcomeSuccess, minute))
		}
		f.ingest(f.observation(t, "pbs-main", partial, unread, minute), points...)
	}
	first := f.point(t, "pbs-main", 100, recovery.OutcomeSuccess, 0)
	second := f.point(t, "pbs-main", 101, recovery.OutcomeSuccess, 0)

	read(1, "offsite", 100, 101)
	f.requireWrittenAt(t, "first incomplete read", first, 1)
	before := recoveryDatabaseDigest(t, f.dir)
	read(2, "offsite", 100, 101)
	read(3, "offsite", 100, 101)
	if recoveryDatabaseDigest(t, f.dir) != before {
		t.Fatal("repeating an unchanged incomplete read wrote to the recovery database")
	}
	postures, _, err := f.store.ListProtectionPostures(context.Background(), recovery.ProtectionPostureQuery{
		SubjectResourceIDs: []string{first.SubjectResourceID, second.SubjectResourceID},
	})
	if err != nil || len(postures) != 2 {
		t.Fatalf("ListProtectionPostures = %v, %v", postures, err)
	}
	for _, posture := range postures {
		if posture.State != recovery.ProtectionStateProtected {
			t.Fatalf("a backup confirmed by the skipped read lost its support: %+v", posture)
		}
	}

	read(4, "archive", 100, 101)
	f.requireWrittenAt(t, "another namespace became unreadable", first, 4)
	read(5, "archive", 100)
	f.requireWrittenAt(t, "one backup was no longer returned", first, 5)
	f.requireWrittenAt(t, "one backup was no longer returned", second, 4)
	read(6, "archive", 100, 101)
	f.requireWrittenAt(t, "the backup was returned again", second, 6)

	// Skipped reads still age the stored postures, and still renew the
	// observation well inside its retention window.
	key := recoveryIncompleteReadKey("default", string(recovery.ProviderProxmoxPBS), "pbs-main")
	state := f.m.loadRecoveryIngestSteadyState(key)
	state.lastPostureRefresh = state.lastPostureRefresh.Add(-recoverySteadyPostureRefreshInterval)
	before = recoveryDatabaseDigest(t, f.dir)
	read(6, "archive", 100, 101)
	if recoveryDatabaseDigest(t, f.dir) == before {
		t.Fatal("a due posture refresh was skipped with the unchanged read")
	}
	state = f.m.loadRecoveryIngestSteadyState(key)
	state.lastObservationAt = state.lastObservationAt.Add(-recoverySteadyObservationRefreshInterval)
	read(7, "archive", 100, 101)
	f.requireWrittenAt(t, "observation renewal due", first, 7)

	complete := recovery.ProtectionHistoryComplete
	f.ingest(f.observation(t, "pbs-main", complete, "", 8), f.point(t, "pbs-main", 100, recovery.OutcomeSuccess, 8))
	f.requireWrittenAt(t, "complete read", first, 8)
	if _, kept := f.ingestedAt(t)[second.ID]; kept {
		t.Fatal("a complete read after incomplete ones must still remove a deleted backup")
	}
	// The gap returns exactly as it was. Its old record must not count.
	read(9, "archive", 100, 101)
	f.requireWrittenAt(t, "the same gap after a complete read", first, 9)
}

func TestRecoveryIngestUnchangedIncompleteReadStillRenewsRunningBackups(t *testing.T) {
	t.Parallel()
	f := newIncompleteReadFixture(t)
	done := f.point(t, "pbs-main", 100, recovery.OutcomeSuccess, 0)
	running := f.point(t, "pbs-main", 101, recovery.OutcomeRunning, 0)
	for minute := 1; minute <= 2; minute++ {
		f.ingest(f.observation(t, "pbs-main", recovery.ProtectionHistoryPartial, "offsite", minute),
			f.point(t, "pbs-main", 100, recovery.OutcomeSuccess, minute),
			f.point(t, "pbs-main", 101, recovery.OutcomeRunning, minute))
	}
	f.requireWrittenAt(t, "finished backup", done, 1)
	f.requireWrittenAt(t, "running backup", running, 2)
}

// One PBS server that stays unreachable must not make the others rewrite their
// whole history on every poll.
func TestRecoveryIngestUnreachableConnectionLeavesOthersUnwritten(t *testing.T) {
	t.Parallel()
	f := newIncompleteReadFixture(t)
	healthy := f.point(t, "pbs-main", 100, recovery.OutcomeSuccess, 0)
	poll := func(minute int) {
		t.Helper()
		f.ingest(f.observation(t, "pbs-offsite", recovery.ProtectionHistoryUnavailable, "", minute))
		f.ingest(f.observation(t, "pbs-main", recovery.ProtectionHistoryComplete, "", minute),
			f.point(t, "pbs-main", 100, recovery.OutcomeSuccess, minute))
	}
	f.ingest(f.observation(t, "pbs-offsite", recovery.ProtectionHistoryComplete, "", 0),
		f.point(t, "pbs-offsite", 200, recovery.OutcomeSuccess, 0))
	poll(1)
	before := recoveryDatabaseDigest(t, f.dir)
	poll(2)
	poll(3)
	f.requireWrittenAt(t, "healthy connection", healthy, 1)
	if recoveryDatabaseDigest(t, f.dir) != before {
		t.Fatal("an unreachable connection made unchanged polls write to the recovery database")
	}
}

// Event-only points end a steady state only when they can change what it holds.
func TestRecoveryIngestEventPointsInvalidateOnlyWhatTheyTouch(t *testing.T) {
	t.Parallel()
	complete := recoveryIngestSteadyKey{orgID: "default", provider: string(recovery.ProviderProxmoxPVE), idPrefix: "pve-backup:", instance: "cluster"}
	incomplete := recoveryIncompleteReadKey("default", complete.provider, "other")
	for _, tc := range []struct {
		name                 string
		id                   string
		complete, incomplete bool
	}{
		{"guest snapshot", "pve-snapshot:cluster:1", true, true},
		{"new backup file", "pve-backup:cluster:new", false, true},
		{"recorded backup file", "pve-backup:other:1", false, false},
	} {
		m := &Monitor{}
		m.storeRecoveryIngestSteadyState(complete, &recoveryIngestSteadyState{})
		m.storeRecoveryIngestSteadyState(incomplete, &recoveryIngestSteadyState{
			incomplete: true, pointDigests: map[string][16]byte{"pve-backup:other:1": {}},
		})
		m.invalidateRecoverySteadyStateForBatch("default", recoveryIngestBatch{
			points: []recovery.RecoveryPoint{{ID: tc.id, Provider: recovery.ProviderProxmoxPVE}},
		})
		if got := m.loadRecoveryIngestSteadyState(complete) != nil; got != tc.complete {
			t.Errorf("%s: complete state kept = %v, want %v", tc.name, got, tc.complete)
		}
		if got := m.loadRecoveryIngestSteadyState(incomplete) != nil; got != tc.incomplete {
			t.Errorf("%s: incomplete state kept = %v, want %v", tc.name, got, tc.incomplete)
		}
	}
}
