package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
)

func TestOrgDeleteRetainsDataWhenGuestMetadataPersistenceFails(t *testing.T) {
	t.Setenv("PULSE_DEV", "true")
	previous := IsMultiTenantEnabled()
	SetMultiTenantEnabled(true)
	t.Cleanup(func() { SetMultiTenantEnabled(previous) })
	root := t.TempDir()
	persistence := config.NewMultiTenantPersistence(root)
	mtm := monitoring.NewMultiTenantMonitor(&config.Config{DataPath: root}, persistence, nil)
	t.Cleanup(mtm.Stop)
	h := NewOrgHandlers(persistence, mtm)
	// Exercise the same session-owner setup as ordinary organisation creation.
	create := withUser(httptest.NewRequest(http.MethodPost, "/api/orgs", strings.NewReader(`{"id":"retained","displayName":"Retained"}`)), "alice")
	rec := httptest.NewRecorder()
	h.HandleCreateOrg(rec, create)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	org, err := persistence.LoadOrganization("retained")
	if err != nil || org == nil {
		t.Fatal(err)
	}
	monitor, err := mtm.GetMonitor("retained")
	if err != nil {
		t.Fatal(err)
	}
	orgPath := filepath.Join(root, "orgs", "retained")
	// A real rename refusal, confined to this disposable test directory.
	if err := os.Mkdir(filepath.Join(orgPath, "guest_metadata.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := monitor.GuestMetadataStore().RememberIdentity("pve:node:100", "unsaved", "qemu"); err != nil {
		t.Fatal(err)
	}
	if !monitor.GuestMetadataStore().WaitForPendingWrites(time.Second) {
		t.Fatal("failed attempt did not quiesce")
	}
	called := false
	h.SetOnDelete(func(context.Context, string) error { called = true; return nil })
	req := withUser(httptest.NewRequest(http.MethodDelete, "/api/orgs/retained", nil), "alice")
	req.SetPathValue("id", "retained")
	rec = httptest.NewRecorder()
	h.HandleDeleteOrg(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "tenant_shutdown_incomplete") {
		t.Fatalf("unsafe deletion result: %d %s", rec.Code, rec.Body.String())
	}
	if called {
		t.Fatal("offboarding callback ran after incomplete shutdown")
	}
	if _, err := os.Stat(filepath.Join(orgPath, "org.json")); err != nil {
		t.Fatalf("organisation data removed: %v", err)
	}
	if got, ok := mtm.PeekMonitor("retained"); ok || got != nil {
		t.Fatal("failed writer exposed as a live authentication source")
	}
	if _, err := mtm.GetMonitor("retained"); err == nil {
		t.Fatal("new monitor can write into retained shutdown path")
	}
	// Another tenant remains usable: the failed writer is not a global hold.
	if err := persistence.SaveOrganization(&models.Organization{ID: "other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := persistence.GetPersistence("other"); err != nil {
		t.Fatal(err)
	}
	// A second real deletion must reach the SAME failed writer. A lost owner
	// would incorrectly admit deletion here despite the unresolved disk error.
	rec = httptest.NewRecorder()
	h.HandleDeleteOrg(rec, req)
	if rec.Code != http.StatusServiceUnavailable || called {
		t.Fatalf("retry lost failed writer ownership: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(orgPath, "org.json")); err != nil {
		t.Fatalf("retry removed retained organization: %v", err)
	}
	// Remove only the deliberately empty refusal fixture, then prove ordinary
	// deletion drains that retained writer before removing the organization.
	if err := os.Remove(filepath.Join(orgPath, "guest_metadata.json")); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.HandleDeleteOrg(rec, req)
	if rec.Code != http.StatusNoContent || !called {
		t.Fatalf("recovered deletion: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(orgPath); !os.IsNotExist(err) {
		t.Fatalf("completed deletion retained organization: %v", err)
	}
	if err := monitor.GuestMetadataStore().RememberIdentity("late", "late", "qemu"); err == nil {
		t.Fatal("original retained writer was not closed by recovered deletion")
	}
}

func TestOrgDeleteStopsServicesBeforeRemovingStorage(t *testing.T) {
	t.Setenv("PULSE_DEV", "true")
	previous := IsMultiTenantEnabled()
	SetMultiTenantEnabled(true)
	t.Cleanup(func() { SetMultiTenantEnabled(previous) })

	store := config.NewMultiTenantPersistence(t.TempDir())
	if err := store.SaveOrganization(&models.Organization{ID: "acme", OwnerUserID: "alice"}); err != nil {
		t.Fatal(err)
	}
	h := NewOrgHandlers(store, nil)
	stopErr := errors.New("pending write")
	h.stopTenantServices = func(_ context.Context, orgID string) error {
		if orgID != "acme" || !store.OrgExists(orgID) {
			t.Fatal("service shutdown lost its tenant storage")
		}
		return stopErr
	}
	removed := false
	h.SetOnDelete(func(_ context.Context, orgID string) error {
		removed = !store.OrgExists(orgID)
		return nil
	})
	remove := func() int {
		req := withUser(httptest.NewRequest(http.MethodDelete, "/api/orgs/acme", nil), "alice")
		req.SetPathValue("id", "acme")
		rec := httptest.NewRecorder()
		h.HandleDeleteOrg(rec, req)
		return rec.Code
	}
	if code := remove(); code != http.StatusServiceUnavailable || removed || !store.OrgExists("acme") {
		t.Fatalf("incomplete shutdown returned %d, removed = %v", code, removed)
	}
	stopErr = nil
	if code := remove(); code != http.StatusNoContent || !removed {
		t.Fatalf("completed shutdown returned %d, removed = %v", code, removed)
	}
}

func TestOrgDeleteLateLicenseReadDoesNotProvisionTenant(t *testing.T) {
	store := config.NewMultiTenantPersistence(t.TempDir())
	if err := store.SaveOrganization(&models.Organization{ID: "acme"}); err != nil {
		t.Fatal(err)
	}
	h := NewLicenseHandlers(store, false)
	ctx := context.WithValue(context.Background(), OrgIDContextKey, "acme")
	if _, _, err := h.getTenantComponents(ctx); err != nil {
		t.Fatal(err)
	}
	h.RemoveTenantService("acme")
	if err := store.DeleteOrganization("acme"); err != nil {
		t.Fatal(err)
	}
	if svc := h.Service(ctx); svc != nil || store.OrgExists("acme") {
		t.Fatal("late license read recreated a deleted tenant")
	}
}

// A request that was already running when its organization was deleted must not
// open the resource store again. Doing so put files back while the directory
// was being removed, which failed the deletion, or right after it, which
// brought the organization back.
func TestOrgDeleteLateResourceReadDoesNotProvisionTenant(t *testing.T) {
	t.Setenv("PULSE_DEV", "true")
	previous := IsMultiTenantEnabled()
	SetMultiTenantEnabled(true)
	t.Cleanup(func() { SetMultiTenantEnabled(previous) })

	dir := t.TempDir()
	store := config.NewMultiTenantPersistence(dir)
	if err := store.SaveOrganization(&models.Organization{ID: "acme", OwnerUserID: "alice"}); err != nil {
		t.Fatal(err)
	}
	mtm := monitoring.NewMultiTenantMonitor(&config.Config{DataPath: dir}, store, nil)
	t.Cleanup(mtm.Stop)
	resources := NewResourceHandlers(&config.Config{DataPath: dir})
	resources.SetTenantStorageGate(mtm.AcceptsTenantStorage)
	t.Cleanup(func() { _ = resources.CloseStores() })
	if _, err := resources.getStore("acme"); err != nil {
		t.Fatalf("open the store of a live organization: %v", err)
	}

	h := NewOrgHandlers(store, mtm)
	h.stopTenantServices = func(_ context.Context, orgID string) error {
		if err := resources.CloseTenantStore(orgID); err != nil {
			return err
		}
		if _, err := resources.getStore(orgID); err == nil {
			t.Error("a late read reopened the store during deletion")
		}
		return nil
	}
	req := withUser(httptest.NewRequest(http.MethodDelete, "/api/orgs/acme", nil), "alice")
	req.SetPathValue("id", "acme")
	rec := httptest.NewRecorder()
	h.HandleDeleteOrg(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete returned %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := resources.getStore("acme"); err == nil || store.OrgExists("acme") {
		t.Fatalf("a late read brought the organization back, err = %v", err)
	}

	if err := store.SaveOrganization(&models.Organization{ID: "acme", OwnerUserID: "alice"}); err != nil {
		t.Fatal(err)
	}
	if _, err := resources.getStore("acme"); err != nil {
		t.Fatalf("open the store of a new organization under the same ID: %v", err)
	}
}
