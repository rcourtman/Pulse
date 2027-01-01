package approval

import (
	"testing"
	"time"
)

// An approval nobody answers has no decision time. Cleanup has to drop it by
// its expiry, or every unanswered request stays in memory and in the file.
func TestCleanupExpired_RemovesUnansweredApprovals(t *testing.T) {
	store, err := NewStore(StoreConfig{DataDir: t.TempDir(), DisablePersistence: true})
	if err != nil {
		t.Fatal(err)
	}
	for id, expired := range map[string]time.Duration{"old": 25 * time.Hour, "recent": time.Hour} {
		if err := store.CreateApproval(&ApprovalRequest{ID: id, Command: "uptime", TargetType: "agent", TargetID: "n1", ExpiresAt: time.Now().Add(-expired)}); err != nil {
			t.Fatal(err)
		}
	}
	store.CleanupExpired()
	if _, ok := store.GetApproval("old"); ok {
		t.Fatal("an approval that expired 25 hours ago was kept")
	}
	if _, ok := store.GetApproval("recent"); !ok {
		t.Fatal("an approval that expired an hour ago was dropped")
	}
}
