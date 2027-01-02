package stripe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/docker"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
)

var interruptedSession = CheckoutSession{
	Customer:      "cus_interrupted",
	Subscription:  "sub_interrupted",
	CustomerEmail: "owner@example.com",
}

// leaveInterruptedCheckout puts the registry and disk in the state a control
// plane leaves when it dies between inserting the tenant and activating it.
func leaveInterruptedCheckout(t *testing.T, reg *registry.TenantRegistry, tenantsDir string, state registry.TenantState, containerID string) *registry.Tenant {
	t.Helper()
	p := newTestProvisioner(t, reg, tenantsDir, nil, true)
	if err := p.HandleCheckout(context.Background(), interruptedSession); err != nil {
		t.Fatalf("first checkout: %v", err)
	}
	tenant, err := reg.GetByStripeCustomerID(interruptedSession.Customer)
	if err != nil || tenant == nil {
		t.Fatalf("tenant = %+v, err = %v", tenant, err)
	}
	tenant.State = state
	tenant.ContainerID = containerID
	if err := reg.Update(tenant); err != nil {
		t.Fatal(err)
	}
	return tenant
}

func TestCheckoutRetryProvisionsAfterInterruption(t *testing.T) {
	for _, state := range []registry.TenantState{registry.TenantStateProvisioning, registry.TenantStateFailed} {
		t.Run(string(state), func(t *testing.T) {
			reg, tenantsDir := newStripeTestRegistry(t), t.TempDir()
			old := leaveInterruptedCheckout(t, reg, tenantsDir, state, "")

			p := newTestProvisioner(t, reg, tenantsDir, nil, true)
			if err := p.HandleCheckout(context.Background(), interruptedSession); err != nil {
				t.Fatalf("retried checkout: %v", err)
			}
			tenant, err := reg.GetByStripeCustomerID(interruptedSession.Customer)
			if err != nil || tenant == nil {
				t.Fatalf("tenant = %+v, err = %v", tenant, err)
			}
			if tenant.State != registry.TenantStateActive {
				t.Fatalf("paid workspace state = %q after Stripe's retry, want active", tenant.State)
			}
			if _, err := os.Stat(filepath.Join(tenantsDir, old.ID)); !os.IsNotExist(err) {
				t.Errorf("interrupted tenant's directory was left behind: %v", err)
			}
			if all, err := reg.List(); err != nil || len(all) != 1 {
				t.Errorf("tenants = %d (%v), want 1", len(all), err)
			}
		})
	}
}

func TestCheckoutRetryFailsWhileFirstAttemptIsRunning(t *testing.T) {
	reg, tenantsDir := newStripeTestRegistry(t), t.TempDir()
	old := leaveInterruptedCheckout(t, reg, tenantsDir, registry.TenantStateProvisioning, "")
	_, lease, err := reg.AcquireRuntimeLifecycle(context.Background(), old.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()

	p := newTestProvisioner(t, reg, tenantsDir, nil, true)
	if err := p.HandleCheckout(context.Background(), interruptedSession); err == nil {
		t.Fatal("retry was accepted while the first checkout was still running; Stripe would not try again")
	}
	if current, _ := reg.Get(old.ID); current == nil {
		t.Fatal("retry removed a tenant that was still being provisioned")
	}
}

func TestCheckoutRetryKeepsTenantWithRecordedContainer(t *testing.T) {
	reg, tenantsDir := newStripeTestRegistry(t), t.TempDir()
	old := leaveInterruptedCheckout(t, reg, tenantsDir, registry.TenantStateFailed, "repaired-by-hand")

	p := newTestProvisioner(t, reg, tenantsDir, nil, true)
	if err := p.HandleCheckout(context.Background(), interruptedSession); err != nil {
		t.Fatal(err)
	}
	if current, _ := reg.Get(old.ID); current == nil {
		t.Fatal("retry removed a tenant whose runtime had been repaired")
	}
	if _, err := os.Stat(filepath.Join(tenantsDir, old.ID)); err != nil {
		t.Fatalf("retry removed the tenant's data: %v", err)
	}
}

// The container ID is not recorded until checkout finishes, so the leftover
// container has to be found by name.
func TestCheckoutRetryRemovesLeftoverContainer(t *testing.T) {
	reg, tenantsDir := newStripeTestRegistry(t), t.TempDir()
	old := leaveInterruptedCheckout(t, reg, tenantsDir, registry.TenantStateFailed, "")

	var mu sync.Mutex
	var removed []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.47")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			_, _ = w.Write([]byte("OK"))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/pulse-"+old.ID+"/json"):
			_, _ = w.Write([]byte(`{"Id":"leftover","Config":{"Labels":{"pulse.managed":"true"}}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stop"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete:
			mu.Lock()
			removed = append(removed, r.URL.Path)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"not supported by this fake"}`))
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DOCKER_HOST", "tcp://"+strings.TrimPrefix(srv.URL, "http://"))
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	mgr, err := docker.NewManager(docker.ManagerConfig{Image: "pulse:test", Network: "bridge", BaseDomain: "cloud.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	// Starting the replacement fails against this fake; only the cleanup matters.
	_ = newTestProvisioner(t, reg, tenantsDir, mgr, false).HandleCheckout(context.Background(), interruptedSession)

	mu.Lock()
	defer mu.Unlock()
	if len(removed) != 1 || !strings.HasSuffix(removed[0], "/containers/leftover") {
		t.Fatalf("removed containers = %v, want the leftover one", removed)
	}
	if current, _ := reg.Get(old.ID); current != nil {
		t.Fatalf("interrupted tenant still registered: %+v", current)
	}
}
