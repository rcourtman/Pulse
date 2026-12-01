package monitoring

import (
	"bytes"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

type heldDefaultLookupLog struct {
	entered chan []byte
	release chan struct{}
}

func (w heldDefaultLookupLog) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("Default monitor unavailable")) {
		select {
		case w.entered <- bytes.Clone(p):
		default:
		}
		<-w.release
	}
	return len(p), nil
}

func TestDefaultMonitorFailureLogDoesNotHoldReloadLock(t *testing.T) {
	rm := &ReloadableMonitor{mtMonitor: &MultiTenantMonitor{stopped: true}}
	writer := heldDefaultLookupLog{entered: make(chan []byte, 1), release: make(chan struct{})}
	restore := setPackageTestLogOutput(t, writer, zerolog.DebugLevel)
	result := make(chan *Monitor, 1)
	go func() { result <- rm.GetMonitor() }()
	defer func() {
		close(writer.release)
		if got := <-result; got != nil {
			t.Error("failed lookup returned a monitor")
		}
		restore()
	}()

	select {
	case line := <-writer.entered:
		if !bytes.Contains(line, []byte("tenant monitor manager is stopped")) {
			t.Fatalf("lookup diagnostic lost the original error: %s", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("lookup did not reach the held diagnostic")
	}
	if !rm.mu.TryLock() {
		t.Fatal("held lookup diagnostic prevented acquiring the reload write lock")
	}
	// Publish a replacement through the same lock the reload uses. The old
	// failure must not delay lookup of the new runtime or turn into success.
	replacement := &Monitor{}
	rm.mtMonitor = &MultiTenantMonitor{monitors: map[string]*Monitor{"default": replacement}}
	rm.mu.Unlock()
	if got := rm.GetMonitor(); got != replacement {
		t.Fatal("the replacement was not available while the old diagnostic was blocked")
	}
}
