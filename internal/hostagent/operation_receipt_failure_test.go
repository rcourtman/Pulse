package hostagent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

func TestHostUpdateStoreFailurePrecedesPackageManagerMutation(t *testing.T) {
	t.Parallel()
	manager := newPackageUpdateManager("linux", newPackageManagerLease())
	calls := 0
	manager.run = func(context.Context, []string, string, ...string) packageUpdateCommandResult {
		calls++
		return packageUpdateCommandResult{}
	}
	client := &CommandClient{agentID: "agent-1", packageUpdates: manager, operationReceiptErr: errors.New("disk full"), logger: zerolog.Nop()}
	req := agentexec.HostUpdatePayload{RequestID: "a.dispatch.1", ActionID: "a", Operation: agentexec.HostUpdateOperationInstall, ExpectedInventoryHash: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	if err := agentexec.BindHostUpdatePayload(&req); err != nil {
		t.Fatal(err)
	}
	client.handleHostUpdate(context.Background(), nil, req)
	if calls != 0 {
		t.Fatalf("package manager calls=%d", calls)
	}
}

func TestHostUpdateReceiptLeavesOutWhatOlderVersionsRefuse(t *testing.T) {
	snapshot := agentexec.HostPackageUpdateSnapshot{
		Supported: true, Manager: "apt", PendingCount: 2, RebootRequired: true,
		StaleLists: true, NeedsRepair: true, OSName: "debian", OSVersion: "12",
	}
	raw, err := json.Marshal(sanitizeHostUpdateReceipt(agentexec.HostUpdateResultPayload{Before: snapshot, After: snapshot}))
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct{ Before, After map[string]any }
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	// Every field a v6.11 snapshot can hold in a receipt. It refuses any other.
	known := []string{"supported", "manager", "inventory_hash", "pending_count", "checked_at", "reboot_required"}
	for _, stored := range []map[string]any{receipt.Before, receipt.After} {
		for field := range stored {
			if !slices.Contains(known, field) {
				t.Errorf("receipt holds %q, which v6.11 refuses", field)
			}
		}
		if stored["pending_count"] != 2.0 || stored["reboot_required"] != true {
			t.Errorf("receipt lost its evidence: %v", stored)
		}
	}
}
