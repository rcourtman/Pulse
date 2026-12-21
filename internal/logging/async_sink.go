package logging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
)

const (
	diagnosticQueueRecords = 256
	diagnosticQueueBytes   = 512 * 1024
	diagnosticMaxRecord    = 64 * 1024
	diagnosticDrainGrace   = time.Second
	diagnosticReportDelay  = time.Second
	diagnosticReportRetry  = 30 * time.Second
)

type diagnosticRecord struct {
	target zerolog.LevelWriter
	level  zerolog.Level
	data   []byte
	notice bool
	done   chan struct{} // only terminating events wait for the attempt
}

// diagnosticSink has one worker; it never holds its admission lock while
// performing I/O. The queue retains at most diagnosticQueueBytes plus one
// in-flight record. A full queue drops new records, not those already admitted.
type diagnosticSink struct {
	mu     sync.Mutex
	queue  chan diagnosticRecord
	bytes  int
	closed bool
	lost   atomic.Uint64
	done   chan struct{}
}

func newDiagnosticSink(closer io.Closer, fail func(error)) *diagnosticSink {
	s := &diagnosticSink{
		queue: make(chan diagnosticRecord, diagnosticQueueRecords),
		done:  make(chan struct{}),
	}
	go s.run(closer, fail)
	return s
}

func (s *diagnosticSink) enqueue(target zerolog.LevelWriter, level zerolog.Level, p []byte) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if len(p) > diagnosticMaxRecord || s.bytes+len(p) > diagnosticQueueBytes || len(s.queue) == cap(s.queue) {
		s.lost.Add(1)
		if len(s.queue) == 0 {
			// An oversized record may be the only write. Give the worker a
			// chance to report the loss without queuing any of its contents.
			s.queue <- diagnosticRecord{target: target, notice: true}
		}
		return nil
	}
	record := diagnosticRecord{target: target, level: level, data: bytes.Clone(p)}
	if level == zerolog.FatalLevel || level == zerolog.PanicLevel {
		record.done = make(chan struct{})
	}
	s.bytes += len(p)
	s.queue <- record
	return record.done
}

func (s *diagnosticSink) run(closer io.Closer, fail func(error)) {
	defer close(s.done)
	var failed bool
	var last zerolog.LevelWriter
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	var report <-chan time.Time
	for {
		delay := diagnosticReportDelay
		select {
		case <-report:
			report = nil
			if !s.reportLoss(last) {
				delay = diagnosticReportRetry
			}
		case record, ok := <-s.queue:
			if !ok {
				goto drained
			}
			s.mu.Lock()
			s.bytes -= len(record.data)
			s.mu.Unlock()
			last = record.target
			if !record.notice {
				n, err := last.WriteLevel(record.level, record.data)
				if record.done != nil {
					close(record.done)
				}
				writeFailed := err != nil || n != len(record.data)
				if writeFailed {
					if err == nil {
						err = io.ErrShortWrite
					}
					s.lost.Add(1)
					if !failed && fail != nil {
						fail(err)
					}
				}
				failed = writeFailed
			}
		}
		// A failed write can be the final log during an outage. Report it
		// without needing a fresh producer write, and back off if even the
		// summary cannot be written. Never resend the dropped record itself.
		if s.lost.Load() > 0 && report == nil {
			timer.Reset(delay)
			report = timer.C
		}
	}
drained:
	if last != nil {
		s.reportLoss(last)
	}
	if closer != nil {
		if err := closer.Close(); err != nil && fail != nil {
			fail(err)
		}
	}
}

func (s *diagnosticSink) reportLoss(target zerolog.LevelWriter) bool {
	if count := s.lost.Swap(0); count > 0 {
		message := diagnosticWarning("Diagnostic log sink lost records", count)
		if n, err := target.WriteLevel(zerolog.WarnLevel, message); err != nil || n != len(message) {
			s.lost.Add(count)
			return false
		}
	}
	return true
}

func diagnosticWarning(message string, lost uint64) []byte {
	encoded, _ := json.Marshal(message)
	return fmt.Appendf(nil, "{\"level\":\"warn\",\"message\":%s,\"dropped\":%d,\"time\":%q}\n",
		encoded, lost, time.Now().Format(defaultTimeFmt))
}

func (s *diagnosticSink) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
}

func waitForDiagnosticDrain(done ...<-chan struct{}) {
	timer := time.NewTimer(diagnosticDrainGrace)
	defer timer.Stop()
	for _, ch := range done {
		if ch != nil {
			select {
			case <-ch:
			case <-timer.C:
				return
			}
		}
	}
}

func diagnosticStopped(s *diagnosticSink) bool {
	if s == nil {
		return true
	}
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

type diagnosticOutput struct {
	stderr       *diagnosticSink
	stderrTarget zerolog.LevelWriter
	file         *diagnosticSink
	fileTarget   zerolog.LevelWriter
}

func (w diagnosticOutput) warnStderr(message string) {
	if message != "" && w.stderr != nil {
		w.stderr.enqueue(w.stderrTarget, zerolog.WarnLevel, diagnosticWarning(message, 0))
	}
}

func (w diagnosticOutput) Write(p []byte) (int, error) {
	return w.WriteLevel(zerolog.NoLevel, p)
}

func (w diagnosticOutput) WriteLevel(level zerolog.Level, p []byte) (int, error) {
	// Preserve the original (unprefixed) record for the bounded live stream.
	// Its subscribers cannot block a send; neither external sink gates it.
	_, _ = GetBroadcaster().Write(p)
	var stderrDone, fileDone <-chan struct{}
	if w.stderr != nil {
		stderrDone = w.stderr.enqueue(w.stderrTarget, level, p)
	}
	if w.file != nil {
		fileDone = w.file.enqueue(w.fileTarget, level, p)
	}
	if stderrDone != nil || fileDone != nil {
		waitForDiagnosticDrain(stderrDone, fileDone)
	}
	return len(p), nil
}
