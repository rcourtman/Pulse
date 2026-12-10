package monitoring

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestPlatformInventoryReadinessDistinguishesUnreadableRoster(t *testing.T) {
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), "absent-legacy-key"))

	for _, platform := range []struct {
		name   string
		poller func(*config.MultiTenantPersistence) MonitorSupplementalInventoryReadinessProvider
		empty  func(*config.ConfigPersistence) error
	}{
		{"truenas", func(p *config.MultiTenantPersistence) MonitorSupplementalInventoryReadinessProvider {
			return NewTrueNASPoller(p, time.Minute, nil)
		}, func(p *config.ConfigPersistence) error {
			return p.SaveTrueNASConfig(nil)
		}},
		{"vmware", func(p *config.MultiTenantPersistence) MonitorSupplementalInventoryReadinessProvider {
			return NewVMwarePoller(p, time.Minute)
		}, func(p *config.ConfigPersistence) error {
			return p.SaveVMwareConfig(nil)
		}},
	} {
		t.Run(platform.name, func(t *testing.T) {
			mtp, persistence := newTestTenantPersistence(t)
			peer := discoveryTenant(t, mtp, "unaffected")
			if err := platform.empty(peer); err != nil {
				t.Fatal(err)
			}
			poller := platform.poller(mtp)
			expect := func(org string, want bool) {
				t.Helper()
				if at, settled := poller.SupplementalInventoryReadyAt(nil, org); !at.IsZero() || settled != want {
					t.Errorf("readiness for %s = (%v, %t), want (zero, %t)", org, at, settled, want)
				}
			}

			expect("default", true) // Absent configuration is an empty roster.
			if err := os.WriteFile(filepath.Join(persistence.GetConfigDir(), platform.name+".enc"), []byte("{broken"), 0o600); err != nil {
				t.Fatal(err)
			}
			expect("default", false)
			expect("unaffected", true)
			// The tenant's storage directory cannot be opened as persistence.
			if err := os.WriteFile(filepath.Join(mtp.BaseDataDir(), "orgs", "blocked"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			expect("blocked", false)
			if err := platform.empty(persistence); err != nil {
				t.Fatal(err)
			}
			expect("default", true) // A successful empty read resolves uncertainty.
		})
	}
}
