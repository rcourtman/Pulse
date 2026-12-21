package eventlog

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

var eventlogTestLogHook struct {
	mu   sync.Mutex
	hook func(zerolog.Level, string)
}

func TestMain(m *testing.M) {
	log.Logger = log.Logger.Hook(zerolog.HookFunc(func(_ *zerolog.Event, level zerolog.Level, message string) {
		eventlogTestLogHook.mu.Lock()
		hook := eventlogTestLogHook.hook
		eventlogTestLogHook.mu.Unlock()
		if hook != nil {
			hook(level, message)
		}
	}))
	os.Exit(m.Run())
}

func installBlockingEventlogHook(t *testing.T, targetLevel zerolog.Level, targetMsg string) (entered <-chan struct{}, release func(), count func() int) {
	t.Helper()

	enteredCh := make(chan struct{})
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	var enteredOnce sync.Once
	var hits atomic.Int32

	eventlogTestLogHook.mu.Lock()
	eventlogTestLogHook.hook = func(level zerolog.Level, message string) {
		if level == targetLevel && message == targetMsg {
			hits.Add(1)
			enteredOnce.Do(func() { close(enteredCh) })
			<-releaseCh
		}
	}
	eventlogTestLogHook.mu.Unlock()

	releaseFn := func() {
		releaseOnce.Do(func() { close(releaseCh) })
	}
	t.Cleanup(func() {
		releaseFn()
		eventlogTestLogHook.mu.Lock()
		eventlogTestLogHook.hook = nil
		eventlogTestLogHook.mu.Unlock()
	})
	return enteredCh, releaseFn, func() int { return int(hits.Load()) }
}

func TestStoreAppendReleasesEpisodeLockAndOperationTrackingBeforeDiagnostic(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	// Fill the diagnostic journal budget so Append fails admission cleanly and
	// emits its error diagnostic without corrupting file descriptors.
	s.journalMu.Lock()
	s.journal.events = maxDiagnosticEvents
	s.journalMu.Unlock()

	const errMsg = "alert event not retained; history gap recorded"
	entered, release, count := installBlockingEventlogHook(t, zerolog.ErrorLevel, errMsg)

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Append(Event{
			Type:       TypeNotificationDispatched,
			AlertID:    "blocked-append-alert",
			OccurredAt: time.Now().UTC(),
		})
	}()
	defer func() {
		release()
		<-done
		if got := count(); got != 1 {
			t.Errorf("append error diagnostic count = %d, want 1", got)
		}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("Store.Append did not reach its error diagnostic")
	}

	// Both episodeMu and Close (which waits on s.operations) must finish while
	// the diagnostic log write is still blocked.
	closeDone := make(chan struct{})
	go func() {
		defer close(closeDone)
		s.episodeMu.Lock()
		s.episodeMu.Unlock()
		s.Close()
	}()
	select {
	case <-closeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("episodeMu or Store.Close blocked behind Store.Append diagnostic")
	}
}

func TestAcknowledgeGapsReleasesJournalLockBeforeDiagnostic(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	s.journalMu.Lock()
	s.journal.state.Unknown = true
	s.journal.state.GapRevision = 1
	damageDir := filepath.Join(s.journal.dir, journalDamageName)
	s.journalMu.Unlock()

	// A non-empty directory at journalDamageName guarantees os.Remove fails
	// deterministically (even when running as root), triggering the deferred
	// cleanup warning after state persistence.
	if err := os.MkdirAll(damageDir, 0700); err != nil {
		t.Fatalf("mkdir damage dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(damageDir, "keep"), []byte("x"), 0600); err != nil {
		t.Fatalf("write damage child: %v", err)
	}

	const warnMsg = "acknowledged damaged journal cleanup deferred"
	entered, release, count := installBlockingEventlogHook(t, zerolog.WarnLevel, warnMsg)

	done := make(chan error, 1)
	go func() {
		done <- s.AcknowledgeGaps(1, "accepted missing history")
	}()
	defer func() {
		release()
		if err := <-done; err != nil {
			t.Errorf("AcknowledgeGaps returned unexpected error: %v", err)
		}
		if got := count(); got != 1 {
			t.Errorf("cleanup deferred warning count = %d, want 1", got)
		}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("AcknowledgeGaps did not reach cleanup deferred warning")
	}

	statusDone := make(chan DurabilityStatus, 1)
	go func() { statusDone <- s.DurabilityStatus() }()
	select {
	case status := <-statusDone:
		if status.UnknownGap || status.GapRevision != 2 {
			t.Fatalf("DurabilityStatus while warning blocked = %+v, want acknowledged revision 2", status)
		}
	case <-time.After(time.Second):
		t.Fatal("DurabilityStatus blocked behind AcknowledgeGaps diagnostic")
	}
}

func TestCloseJournalReleasesJournalLockBeforeDiagnostic(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	s.journalMu.Lock()
	statePath := filepath.Join(s.journal.dir, "state.json")
	s.journalMu.Unlock()

	// Replacing state.json with a directory guarantees journalAtomicWrite fails
	// deterministically during closeJournal, even when running as root.
	if err := os.Remove(statePath); err != nil {
		t.Fatalf("remove state.json: %v", err)
	}
	if err := os.Mkdir(statePath, 0700); err != nil {
		t.Fatalf("mkdir state.json: %v", err)
	}

	const errMsg = "event history journal clean-close marker failed"
	entered, release, count := installBlockingEventlogHook(t, zerolog.ErrorLevel, errMsg)

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Close()
	}()
	defer func() {
		release()
		<-done
		if got := count(); got != 1 {
			t.Errorf("close-marker error count = %d, want 1", got)
		}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not reach clean-close marker error diagnostic")
	}

	statusDone := make(chan DurabilityStatus, 1)
	go func() { statusDone <- s.DurabilityStatus() }()
	select {
	case status := <-statusDone:
		if !status.Closed {
			t.Fatalf("DurabilityStatus while close diagnostic blocked = %+v, want Closed=true", status)
		}
	case <-time.After(time.Second):
		t.Fatal("DurabilityStatus blocked behind closeJournal diagnostic")
	}
}
