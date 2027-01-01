package configapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/apicontext"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func newTenantConfigHandlers(t *testing.T) (*ConfigHandlers, *monitoring.MultiTenantMonitor, func() *monitoring.MultiTenantMonitor) {
	t.Helper()
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	mtp := config.NewMultiTenantPersistence(dataDir)
	for _, orgID := range []string{"default", "tenant-a"} {
		if err := mtp.SaveOrganization(&models.Organization{ID: orgID, DisplayName: orgID}); err != nil {
			t.Fatal(err)
		}
	}
	p, err := mtp.GetPersistence("tenant-a")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SaveNodesConfig([]config.PVEInstance{
		{Name: "pve-a", Host: "https://127.0.0.1:1", TokenName: "synthetic@pve!monitor", TokenValue: "synthetic-fixture-token", VerifySSL: true},
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWithoutLoggingInit()
	if err != nil {
		t.Fatal(err)
	}
	newManager := func() *monitoring.MultiTenantMonitor {
		mtm := monitoring.NewMultiTenantMonitor(cfg, mtp, nil)
		t.Cleanup(mtm.Stop)
		return mtm
	}
	mtm := newManager()
	h := NewConfigHandlers(mtp, mtm, func() error { return nil }, nil, nil, func() {}, false)
	t.Cleanup(h.Stop)
	return h, mtm, newManager
}

func tenantNodesRequest() *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/config/nodes", nil)
	return req.WithContext(context.WithValue(req.Context(), apicontext.OrgIDContextKey, "tenant-a"))
}

// The HTTP server recovers a handler's panic, so one raised under config.Mu
// would leave the lock held and stop every later request that changes settings.
func TestListingNodesOfUnavailableOrganizationReleasesConfigLock(t *testing.T) {
	h, mtm, _ := newTenantConfigHandlers(t)
	mtm.Stop()

	rec := httptest.NewRecorder()
	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Errorf("listing nodes panicked: %v", p)
			}
		}()
		h.HandleGetNodes(rec, tenantNodesRequest())
	}()
	if !config.Mu.TryLock() {
		config.Mu.RUnlock()
		t.Fatal("config.Mu is still held after the request ended")
	}
	config.Mu.Unlock()
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
}

// A reload while detection waits on the server leaves the organization's
// monitor unbuilt. Building it takes config.Mu, so storing the result must not
// already hold it.
func TestClusterDetectionSurvivesMonitorReload(t *testing.T) {
	h, mtm, newManager := newTenantConfigHandlers(t)
	var reloaded *monitoring.MultiTenantMonitor
	h.detectPVEClusterContextFn = func(context.Context, proxmox.ClientConfig, string, []config.ClusterEndpoint) (bool, string, []config.ClusterEndpoint) {
		mtm.Stop()
		reloaded = newManager()
		h.SetMultiTenantMonitor(reloaded)
		return true, "lab", []config.ClusterEndpoint{{NodeName: "pve-a", Host: "https://127.0.0.1:1"}}
	}

	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.HandleGetNodes(rec, tenantNodesRequest())
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		// Cleanup would wait on the same lock, so end the test binary here.
		panic("listing nodes deadlocked on config.Mu after a monitor reload")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	monitor, err := reloaded.GetMonitor("tenant-a")
	if err != nil {
		t.Fatal(err)
	}
	if nodes := monitor.GetConfig().PVEInstances; len(nodes) != 1 || nodes[0].ClusterName != "lab" {
		t.Fatalf("running configuration after detection = %+v, want cluster lab", nodes)
	}
}
