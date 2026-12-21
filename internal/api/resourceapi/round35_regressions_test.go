package resourceapi

import (
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestRound35_QueryServiceStoreReadOnlyRaceWithConfigDataPathReload(t *testing.T) {
	t.Parallel()

	dirA := t.TempDir()
	dirB := t.TempDir()
	cfg := &config.Config{DataPath: dirA}
	qs := NewQueryService(cfg)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			config.Mu.Lock()
			if i%2 == 0 {
				cfg.DataPath = dirB
			} else {
				cfg.DataPath = dirA
			}
			config.Mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			store, closeStore, err := qs.StoreReadOnly("dormant-org")
			if err != nil {
				t.Errorf("StoreReadOnly unexpected err: %v", err)
				return
			}
			if closeStore != nil {
				closeStore()
			}
			_ = store
		}
	}()
	wg.Wait()
}

func TestRound39_ColdStoreReadOnlyReadsCommittedAuditsAndCoordinatesWithWritableOpen(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	orgID := "cold-org-r39"

	writer, err := unified.NewSQLiteResourceStore(baseDir, orgID)
	if err != nil {
		t.Fatalf("open writable store: %v", err)
	}
	now := time.Now().UTC()
	if err := writer.RecordActionAudit(unified.ActionAuditRecord{
		ID:        "act-cold-1",
		CreatedAt: now,
		UpdatedAt: now,
		State:     unified.ActionStateCompleted,
		Request: unified.ActionRequest{
			ResourceID:     "res-cold-1",
			CapabilityName: "pulse.control",
			RequestedBy:    "operator",
		},
	}); err != nil {
		_ = writer.Close()
		t.Fatalf("record action audit: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	qs := NewQueryService(&config.Config{DataPath: baseDir})
	store, closeStore, err := qs.StoreReadOnly(orgID)
	if err != nil || store == nil {
		t.Fatalf("expected cold StoreReadOnly to open cleanly closed store, got store=%v err=%v", store, err)
	}

	// Cold StoreReadOnly returns an isolated in-memory deserialized snapshot
	// (never holding an immutable=1 disk handle), so a concurrent writable
	// Store(orgID) can proceed safely without corrupting the cold snapshot.
	writableStore, wErr := qs.Store(orgID)
	if wErr != nil {
		closeStore()
		t.Fatalf("writable Store(orgID) while cold snapshot open: %v", wErr)
	}
	if err := writableStore.RecordActionAudit(unified.ActionAuditRecord{
		ID:        "act-after-cold-snapshot",
		CreatedAt: now.Add(time.Minute),
		UpdatedAt: now.Add(time.Minute),
		State:     unified.ActionStateCompleted,
		Request: unified.ActionRequest{
			ResourceID:     "res-cold-2",
			CapabilityName: "pulse.control",
			RequestedBy:    "operator",
		},
	}); err != nil {
		closeStore()
		t.Fatalf("record post-snapshot audit: %v", err)
	}

	records, err := store.GetActionAudits("", now.AddDate(0, 0, -1), 0)
	closeStore()
	if err != nil {
		t.Fatalf("GetActionAudits on cold read-only store: %v", err)
	}
	if len(records) != 1 || records[0].ID != "act-cold-1" {
		t.Fatalf("expected isolated cold snapshot to return only act-cold-1, got %+v", records)
	}
	_ = qs.CloseTenantStore(orgID)
}

// Round 40 Medium #5 regression: holding a cold StoreReadOnly open for tenant A
// must NOT block access to an unrelated warm tenant B.
func TestRound40_ColdStoreReadOnlyDoesNotBlockWarmSecondTenant(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	orgA := "org-r40-cold-a"
	orgB := "org-r40-warm-b"
	now := time.Now().UTC()

	// Seed a cleanly closed store for orgA.
	wA, err := unified.NewSQLiteResourceStore(baseDir, orgA)
	if err != nil {
		t.Fatalf("seed orgA store: %v", err)
	}
	if err := wA.RecordActionAudit(unified.ActionAuditRecord{
		ID:        "act-a-1",
		CreatedAt: now,
		UpdatedAt: now,
		State:     unified.ActionStateCompleted,
		Request:   unified.ActionRequest{ResourceID: "res-a", CapabilityName: "pulse.control", RequestedBy: "op"},
	}); err != nil {
		_ = wA.Close()
		t.Fatalf("record orgA audit: %v", err)
	}
	if err := wA.Close(); err != nil {
		t.Fatalf("close orgA store: %v", err)
	}

	qs := NewQueryService(&config.Config{DataPath: baseDir})
	t.Cleanup(func() { _ = qs.CloseStores() })

	// Warm orgB in QueryService cache.
	if _, err := qs.Store(orgB); err != nil {
		t.Fatalf("warm orgB Store: %v", err)
	}

	// Open cold StoreReadOnly for orgA and keep it open.
	storeA, closeA, err := qs.StoreReadOnly(orgA)
	if err != nil || storeA == nil {
		t.Fatalf("cold StoreReadOnly(orgA): store=%v err=%v", storeA, err)
	}
	defer closeA()

	// Warm orgB Store(orgB) must return immediately without blocking on orgA.
	orgBDone := make(chan error, 1)
	go func() {
		_, bErr := qs.Store(orgB)
		orgBDone <- bErr
	}()
	select {
	case bErr := <-orgBDone:
		if bErr != nil {
			t.Fatalf("warm Store(orgB) failed while cold orgA read was open: %v", bErr)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("cold StoreReadOnly(orgA) blocked warm Store(orgB)")
	}
}

// Round 45 Medium #6 regression: QueryService.StoreReadOnly on a warm cached
// store returns a strictly read-only view that does not satisfy ResourceStore
// and whose Close does not close the cached production writer.
func TestRound45_WarmStoreReadOnlyReturnsNonWritableView(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	qs := NewQueryService(&config.Config{DataPath: dir})
	t.Cleanup(func() { _ = qs.CloseStores() })

	warmWriter, err := qs.Store("org-warm-r45")
	if err != nil || warmWriter == nil {
		t.Fatalf("getStore: store=%v err=%v", warmWriter, err)
	}
	if err := warmWriter.RecordActionAudit(unified.ActionAuditRecord{
		ID:        "act-warm-1",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
		State:     unified.ActionStateCompleted,
		Request:   unified.ActionRequest{ResourceID: "res-1", CapabilityName: "pulse.control", RequestedBy: "op"},
	}); err != nil {
		t.Fatalf("RecordActionAudit: %v", err)
	}

	ro, release, err := qs.StoreReadOnly("org-warm-r45")
	if err != nil || ro == nil {
		t.Fatalf("StoreReadOnly(warm): ro=%v err=%v", ro, err)
	}
	defer release()

	if _, isWritable := any(ro).(unified.ResourceStore); isWritable {
		t.Fatal("warm StoreReadOnly must not expose writable unified.ResourceStore")
	}
	// Calling ro.Close() on the view must be a no-op and leave warmWriter usable.
	if err := ro.Close(); err != nil {
		t.Fatalf("ro.Close(): %v", err)
	}
	audits, err := ro.GetActionAudits("", time.Now().UTC().Add(-time.Hour), 0)
	if err != nil || len(audits) != 1 {
		t.Fatalf("expected 1 audit from warm read-only view after view Close, got %d err=%v", len(audits), err)
	}
}
