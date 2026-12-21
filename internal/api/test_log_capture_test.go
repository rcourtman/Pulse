package api

import (
	"bytes"
	"io"
	"sync"
	"testing"
)

// lockedLogBuffer permits assertions while unrelated package goroutines are
// still emitting log records.
type lockedLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// synchronizedTestLogSink remains installed for the lifetime of the test
// process. Tests change only its protected destination, never zerolog's
// process-global logger, so background monitor goroutines can log safely.
type synchronizedTestLogSink struct {
	mu     sync.Mutex
	target io.Writer
}

func (s *synchronizedTestLogSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	target := s.target
	s.mu.Unlock()
	if target == nil {
		return len(p), nil
	}
	return target.Write(p)
}

var (
	testLogSink        = &synchronizedTestLogSink{}
	testLogCaptureGate = func() chan struct{} {
		gate := make(chan struct{}, 1)
		gate <- struct{}{}
		return gate
	}()
)

// captureTestLogs serializes the small number of tests that need exact log
// assertions, while all other test logging continues through the stable sink.
func captureTestLogs(t testing.TB) *lockedLogBuffer {
	t.Helper()
	buf := &lockedLogBuffer{}
	setTestLogTarget(t, buf)
	return buf
}

// The target must be safe for concurrent writes. It may hold one matching
// write without preventing unrelated callers from reaching the sink.
func setTestLogTarget(t testing.TB, target io.Writer) {
	t.Helper()
	<-testLogCaptureGate
	testLogSink.mu.Lock()
	testLogSink.target = target
	testLogSink.mu.Unlock()

	t.Cleanup(func() {
		testLogSink.mu.Lock()
		testLogSink.target = nil
		testLogSink.mu.Unlock()
		testLogCaptureGate <- struct{}{}
	})
}
