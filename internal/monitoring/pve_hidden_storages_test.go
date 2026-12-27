package monitoring

import (
	"context"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

// PVE answers /nodes/<node>/storage with HTTP 200 and an empty list to a login
// without Datastore.Audit. It always lists its built-in storage to any other
// login, so that answer must not count as proof that no backups exist.
func TestPVEStoragesHiddenFromLoginAreNotReadAsNoBackups(t *testing.T) {
	h := newStorageInventoryHTTPFixture(t)
	poll := func() {
		h.f.m.pollStorageBackupsWithNodes(context.Background(), "cluster", h.client, h.f.nodes, h.f.online)
		h.f.wait(t)
	}
	poll()
	if got := len(h.f.points(t)); got != 2 {
		t.Fatalf("first poll stored %d backups, want 2", got)
	}

	h.mu.Lock()
	for _, node := range []string{"node-a", "node-b"} {
		h.bodies[storageInventoryHTTPPath("catalog", node)] = `{"data":[]}`
	}
	h.mu.Unlock()
	poll()
	if got := len(h.f.points(t)); got != 2 {
		t.Errorf("stored backups = %d, want both kept", got)
	}
	if got := len(h.f.m.state.GetSnapshot().PVEBackups.StorageBackups); got != 2 {
		t.Errorf("listed backups = %d, want both kept", got)
	}
	h.f.assertHistory(t, recovery.ProtectionHistoryUnavailable, operationaltrust.EvidencePermissionsDenied)
	if warning := h.f.m.backupPermissionWarnings["cluster"]; !strings.Contains(warning, "Datastore.Audit") {
		t.Errorf("warning = %q, want the missing privilege named", warning)
	}
}
