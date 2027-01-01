package monitoring

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// An organization whose machines all went silent while Pulse was down gets no
// request and no report, so nothing but this starts its monitoring. One
// damaged org.json must not stop it for the others.
func TestKeepOrganizationsMonitoredStartsEveryOrganization(t *testing.T) {
	baseDir := t.TempDir()
	persistence := config.NewMultiTenantPersistence(baseDir)
	for _, orgID := range []string{"acme", "broken", "zeta"} {
		if err := persistence.SaveOrganization(&models.Organization{ID: orgID, DisplayName: orgID}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(baseDir, "orgs", "broken", "org.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	mtm := NewMultiTenantMonitor(&config.Config{DataPath: baseDir}, persistence, nil)
	t.Cleanup(mtm.Stop)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		KeepOrganizationsMonitored(ctx, func() *MultiTenantMonitor { return mtm })
	}()
	for _, orgID := range []string{"default", "acme", "broken", "zeta"} {
		deadline := time.Now().Add(30 * time.Second)
		for {
			if _, running := mtm.PeekMonitor(orgID); running {
				break
			}
			if time.Now().After(deadline) {
				t.Errorf("monitoring of %q was not started", orgID)
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	cancel()
	<-done
}
