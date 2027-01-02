package approval

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func gapStore(t *testing.T, dir string, maxPending int) *Store {
	t.Helper()
	store, err := NewStore(StoreConfig{DataDir: dir, DefaultTimeout: time.Hour, MaxApprovals: maxPending})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return store
}

func gapRequest(id string) *ApprovalRequest {
	return &ApprovalRequest{ID: id, Command: "systemctl restart nginx", TargetType: "vm", TargetID: "101"}
}

func gapCreate(t *testing.T, store *Store, req *ApprovalRequest) {
	t.Helper()
	if err := store.CreateApproval(req); err != nil {
		t.Fatalf("CreateApproval(%s): %v", req.ID, err)
	}
}

func gapStatus(t *testing.T, store *Store, id string) ApprovalStatus {
	t.Helper()
	req, ok := store.GetApproval(id)
	if !ok {
		t.Fatalf("approval %s is gone", id)
	}
	return req.Status
}

// Guards against an approved command being swapped, or run on another machine.
// A refused attempt must not use up the approval the person gave.
func TestApprovalOnlyAuthorizesTheApprovedCommandAndTarget(t *testing.T) {
	store := gapStore(t, t.TempDir(), 0)
	gapCreate(t, store, gapRequest("a"))
	if _, err := store.Approve("a", "admin"); err != nil {
		t.Fatal(err)
	}

	for name, try := range map[string][3]string{
		"other command":     {"systemctl stop nginx", "vm", "101"},
		"appended command":  {"systemctl restart nginx; reboot", "vm", "101"},
		"other machine":     {"systemctl restart nginx", "vm", "102"},
		"other target type": {"systemctl restart nginx", "agent", "101"},
	} {
		if got, err := store.ConsumeApproval("a", try[0], try[1], try[2]); err == nil || got != nil {
			t.Errorf("%s was authorized by an approval for something else", name)
		}
	}
	if _, err := store.ConsumeApproval("a", "systemctl restart nginx", "vm", "101"); err != nil {
		t.Fatalf("refused attempts used up the approval: %v", err)
	}
}

// Guards against a command running without a yes, or long after the yes was
// given: only an approved, unexpired request authorizes anything.
func TestOnlyALiveApprovalAuthorizesACommand(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	for _, tt := range []struct {
		name    string
		prepare func(*Store)
		want    ApprovalStatus
	}{
		{"unanswered", func(*Store) {}, StatusPending},
		{"denied", func(s *Store) { _, _ = s.Deny("a", "admin", "no") }, StatusDenied},
		{"approved too long ago", func(s *Store) {
			_, _ = s.Approve("a", "admin")
			s.mu.Lock()
			s.approvals["a"].ExpiresAt = past
			s.mu.Unlock()
		}, StatusExpired},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			store := gapStore(t, dir, 0)
			gapCreate(t, store, gapRequest("a"))
			tt.prepare(store)
			if _, err := store.ConsumeApproval("a", "systemctl restart nginx", "vm", "101"); err == nil {
				t.Fatal("command was authorized")
			}
			store.Flush()
			if got := gapStatus(t, gapStore(t, dir, 0), "a"); got != tt.want {
				t.Fatalf("status after restart = %s, want %s", got, tt.want)
			}
		})
	}
}

// Guards against a late click bringing a timed-out or refused request back.
func TestExpiredOrDeniedRequestCannotBeApprovedLater(t *testing.T) {
	store := gapStore(t, t.TempDir(), 0)
	expired := gapRequest("expired")
	expired.ExpiresAt = time.Now().Add(-time.Second)
	gapCreate(t, store, expired)
	gapCreate(t, store, gapRequest("denied"))
	if _, err := store.Deny("denied", "admin", "not now"); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[string]ApprovalStatus{"expired": StatusExpired, "denied": StatusDenied} {
		if _, err := store.Approve(id, "someone"); err == nil {
			t.Errorf("%s request was approved", id)
		}
		if got := gapStatus(t, store, id); got != want {
			t.Errorf("%s request now reads %s", id, got)
		}
	}
	if got, _ := store.GetApproval("denied"); got.DecidedBy != "admin" || got.DenyReason != "not now" {
		t.Errorf("late approval rewrote who decided: %+v", got)
	}
}

// Guards against one approval running a command twice when two workers pick
// it up at the same moment.
func TestOneApprovalAuthorizesExactlyOneOfManyConcurrentRuns(t *testing.T) {
	store := gapStore(t, t.TempDir(), 0)
	gapCreate(t, store, gapRequest("a"))
	if _, err := store.Approve("a", "admin"); err != nil {
		t.Fatal(err)
	}
	var authorized atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.ConsumeApproval("a", "systemctl restart nginx", "vm", "101"); err == nil {
				authorized.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := authorized.Load(); got != 1 {
		t.Fatalf("%d runs were authorized by one approval", got)
	}
}

// Guards against the approval queue staying full for good: answered requests
// must make room for new ones.
func TestAnsweredRequestsFreeRoomInAFullQueue(t *testing.T) {
	store := gapStore(t, t.TempDir(), 2)
	gapCreate(t, store, gapRequest("a"))
	gapCreate(t, store, gapRequest("b"))
	if err := store.CreateApproval(gapRequest("c")); err == nil {
		t.Fatal("queue limit was not applied")
	}
	if _, err := store.Deny("a", "admin", ""); err != nil {
		t.Fatal(err)
	}
	gapCreate(t, store, gapRequest("c"))
	if err := store.CreateApproval(gapRequest("d")); err == nil {
		t.Fatal("queue limit was dropped after one answer")
	}
	if _, err := store.Approve("b", "admin"); err != nil {
		t.Fatal(err)
	}
	gapCreate(t, store, gapRequest("d"))
}

// Guards against cleanup losing a request that is still waiting, or the recent
// decisions people look back at, while finished ones older than a day go.
func TestCleanupKeepsWaitingAndRecentRequests(t *testing.T) {
	dir := t.TempDir()
	store := gapStore(t, dir, 0)
	for _, id := range []string{"waiting", "recent", "old"} {
		gapCreate(t, store, gapRequest(id))
	}
	for _, id := range []string{"recent", "old"} {
		if _, err := store.Deny(id, "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	store.mu.Lock()
	recent, old := time.Now().Add(-23*time.Hour), time.Now().Add(-25*time.Hour)
	store.approvals["recent"].DecidedAt = &recent
	store.approvals["old"].DecidedAt = &old
	store.mu.Unlock()

	store.CleanupExpired()
	store.Flush()
	reloaded := gapStore(t, dir, 0)
	if got := gapStatus(t, reloaded, "waiting"); got != StatusPending {
		t.Errorf("waiting request became %s", got)
	}
	if got := gapStatus(t, reloaded, "recent"); got != StatusDenied {
		t.Errorf("recent decision became %s", got)
	}
	if _, ok := reloaded.GetApproval("old"); ok {
		t.Error("decision older than a day was kept")
	}
}

// Guards against execution state being resumed after its approval window.
func TestExpiredExecutionStateCannotBeResumedAfterRestart(t *testing.T) {
	dir := t.TempDir()
	store := gapStore(t, dir, 0)
	for id, expires := range map[string]time.Time{"live": time.Now().Add(time.Hour), "stale": time.Now().Add(-time.Second)} {
		if err := store.StoreExecution(&ExecutionState{ID: id, ExpiresAt: expires}); err != nil {
			t.Fatal(err)
		}
	}
	store.Flush()
	reloaded := gapStore(t, dir, 0)
	if _, ok := reloaded.GetExecution("stale"); ok {
		t.Error("expired execution can still be resumed")
	}
	if _, ok := reloaded.GetExecution("live"); !ok {
		t.Error("live execution was lost")
	}
}
