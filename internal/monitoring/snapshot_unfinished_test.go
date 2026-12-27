package monitoring

import (
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

// Proxmox lists a snapshot it is still taking or removing with a snapstate,
// keeps it after an interrupted task, and refuses to roll back to it.
func TestUnfinishedSnapshotIsNotACompletedRecoveryPoint(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"qemu", "lxc"} {
		for state, want := range map[string]recovery.Outcome{
			"prepare": recovery.OutcomeRunning,
			"delete":  recovery.OutcomeUnknown,
		} {
			t.Run(kind+"/"+state, func(t *testing.T) {
				t.Parallel()
				h := newSnapshotInventoryHTTPFixture(t, kind)
				at := time.Now().Add(-time.Hour)
				const id = "pve-snapshot:site-node-a-101-weekly"
				h.set("node-a", fmt.Sprintf(`{"data":[{"name":"weekly","snaptime":%d,"description":"","snapstate":%q},{"name":"current","digest":"d","running":1,"description":"You are here!"}]}`, at.Unix(), state))
				h.poll(t, "site")
				if got := h.f.points(t)[id]; got.Outcome != want || got.CompletedAt != nil {
					t.Fatalf("snapstate %q: outcome=%q completed=%v, want %q and no completion", state, got.Outcome, got.CompletedAt, want)
				}
				h.set("node-a", snapshotInventoryBody("weekly", at))
				h.poll(t, "site")
				if got := h.f.points(t)[id]; got.Outcome != recovery.OutcomeSuccess || got.CompletedAt == nil {
					t.Fatalf("finished snapshot: outcome=%q completed=%v", got.Outcome, got.CompletedAt)
				}
			})
		}
	}
}
