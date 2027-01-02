package approval

import (
	"testing"
	"time"
)

// Guards against requests nobody answered staying in the saved file forever.
// They have no decision time, so their age counts from when they expired.
func TestCleanupRemovesRequestsNobodyAnswered(t *testing.T) {
	dir := t.TempDir()
	open := func() *Store {
		store, err := NewStore(StoreConfig{DataDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	store := open()
	for id, expired := range map[string]time.Duration{"old": 25 * time.Hour, "recent": time.Hour} {
		req := &ApprovalRequest{ID: id, Command: "uptime", TargetType: "agent", TargetID: "pve1", ExpiresAt: time.Now().Add(-expired)}
		if err := store.CreateApproval(req); err != nil {
			t.Fatal(err)
		}
	}
	// The second pass runs a minute later in production and must not differ.
	store.CleanupExpired()
	store.CleanupExpired()
	store.Flush()

	reloaded := open()
	if _, ok := reloaded.GetApproval("old"); ok {
		t.Error("a request that expired over a day ago is still stored")
	}
	if got, ok := reloaded.GetApproval("recent"); !ok || got.Status != StatusExpired {
		t.Errorf("recently expired request = %+v, %v; want it kept as expired", got, ok)
	}
}
