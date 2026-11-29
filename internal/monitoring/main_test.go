package monitoring

import (
	"bytes"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

type packageTestLogSinkBox struct {
	writer io.Writer
}

type packageTestLogSink struct {
	target atomic.Pointer[packageTestLogSinkBox]
}

func (s *packageTestLogSink) Write(p []byte) (int, error) {
	box := s.target.Load()
	if box == nil || box.writer == nil {
		return len(p), nil
	}
	return box.writer.Write(p)
}

var monitoringTestLogSink packageTestLogSink

// setPackageTestLogOutput routes package log.Logger writes through an atomic
// sink and updates zerolog's atomic global level without overwriting the
// shared log.Logger struct, preventing data races against background
// goroutines logging concurrently.
func setPackageTestLogOutput(tb testing.TB, w io.Writer, level zerolog.Level) func() {
	tb.Helper()
	prevBox := monitoringTestLogSink.target.Swap(&packageTestLogSinkBox{writer: w})
	prevLevel := zerolog.GlobalLevel()
	zerolog.SetGlobalLevel(level)
	var restoreOnce sync.Once
	restore := func() {
		restoreOnce.Do(func() {
			monitoringTestLogSink.target.Store(prevBox)
			zerolog.SetGlobalLevel(prevLevel)
		})
	}
	tb.Cleanup(restore)
	return restore
}

// disablePackageTestLogs suppresses package log formatting and writes via
// zerolog's atomic global level without mutating log.Logger.
func disablePackageTestLogs(tb testing.TB) func() {
	tb.Helper()
	return setPackageTestLogOutput(tb, io.Discard, zerolog.Disabled)
}

type syncTestLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncTestLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncTestLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestMain(m *testing.M) {
	zerolog.SetGlobalLevel(zerolog.InfoLevel)
	// Preserve internal/logging's default stderr + LogBroadcaster fan-out so
	// tests capturing logs via logging.GetBroadcaster() keep receiving entries.
	monitoringTestLogSink.target.Store(&packageTestLogSinkBox{
		writer: io.MultiWriter(os.Stderr, logging.GetBroadcaster()),
	})
	log.Logger = log.Logger.Output(&monitoringTestLogSink)

	dataDir, err := os.MkdirTemp("", "monitoring-test-data-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dataDir)

	if err := os.Setenv("PULSE_DATA_DIR", dataDir); err != nil {
		panic(err)
	}

	os.Exit(m.Run())
}

func TestPackageTestLogOutputSwapIsRaceFree(t *testing.T) {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				_ = log.Logger.GetLevel()
				log.Debug().Msg("background-race-probe")
			}
		}
	}()
	defer func() {
		close(stop)
		<-done
	}()

	var buf syncTestLogBuffer
	restore := setPackageTestLogOutput(t, &buf, zerolog.DebugLevel)
	log.Debug().Msg("captured-race-probe")
	restore()
	restoreDisabled := disablePackageTestLogs(t)
	log.Info().Msg("suppressed-race-probe")
	restoreDisabled()

	if !bytes.Contains([]byte(buf.String()), []byte("captured-race-probe")) {
		t.Fatalf("expected captured log message, got %q", buf.String())
	}

	broadcastCapture := newMonitoringLogCapture(t)
	log.Info().Msg("broadcaster-restored-probe")
	if !bytes.Contains([]byte(broadcastCapture.String()), []byte("broadcaster-restored-probe")) {
		t.Fatalf("expected broadcaster capture to receive restored log message, got %q", broadcastCapture.String())
	}
}
