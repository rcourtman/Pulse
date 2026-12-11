package logging

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
)

type heldDiagnosticTarget struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	output  bytes.Buffer
}

func (w *heldDiagnosticTarget) Write(p []byte) (int, error) {
	w.once.Do(func() {
		close(w.entered)
		<-w.release
	})
	return w.output.Write(p)
}

func TestDiagnosticSinkKeepsFIFOAndReportsOverflowAfterRecovery(t *testing.T) {
	held := &heldDiagnosticTarget{entered: make(chan struct{}), release: make(chan struct{})}
	var release sync.Once
	defer release.Do(func() { close(held.release) })
	sink := newDiagnosticSink(nil, nil)
	defer sink.stop()
	target := journalLevelWriter{writer: held}
	sink.enqueue(target, zerolog.InfoLevel, []byte("first\n"))
	select {
	case <-held.entered:
	case <-time.After(time.Second):
		t.Fatal("worker did not reach held writer")
	}

	// Fill the byte budget using records smaller than the line and count limits.
	record := bytes.Repeat([]byte("a"), diagnosticMaxRecord)
	sink.enqueue(target, zerolog.WarnLevel, record)
	copy(record, "OVERWRITTEN")
	for range diagnosticQueueBytes/diagnosticMaxRecord - 1 {
		sink.enqueue(target, zerolog.DebugLevel, record)
	}
	sink.enqueue(target, zerolog.InfoLevel, []byte("too-many-bytes"))
	sink.enqueue(target, zerolog.InfoLevel, make([]byte, diagnosticMaxRecord+1))
	sink.stop()
	release.Do(func() { close(held.release) })
	waitForDiagnosticDrain(sink.done)
	if !diagnosticStopped(sink) {
		t.Fatal("did not flush after the underlying writer resumed")
	}
	out := held.output.String()
	if !strings.HasPrefix(out, "<6>first\n") ||
		!strings.Contains(out, "<4>aaaaaaaaaaaa") ||
		strings.Count(out, "<7>OVERWRITTEN") != diagnosticQueueBytes/diagnosticMaxRecord-1 ||
		strings.Contains(out, "too-many-bytes") ||
		strings.Count(out, `"dropped":2`) != 1 {
		t.Fatal("sink did not retain independent, ordered records and an exact loss count")
	}
	if strings.Index(out, "<4>aaaaaaaaaaaa") > strings.Index(out, "<7>OVERWRITTEN") {
		t.Fatal("admitted records changed order")
	}
}

func TestDiagnosticSinkBoundedDrainDoesNotGateIndependentOutput(t *testing.T) {
	held := &heldDiagnosticTarget{entered: make(chan struct{}), release: make(chan struct{})}
	var release sync.Once
	defer release.Do(func() { close(held.release) })
	stalledFile := newDiagnosticSink(nil, nil)
	stderr := newDiagnosticSink(nil, nil)
	defer stalledFile.stop()
	defer stderr.stop()
	var stream bytes.Buffer
	output := diagnosticOutput{
		stderr: stderr, stderrTarget: zerolog.LevelWriterAdapter{Writer: &stream},
		file: stalledFile, fileTarget: zerolog.LevelWriterAdapter{Writer: held},
	}
	id, lines, _ := GetBroadcaster().Subscribe()
	defer GetBroadcaster().Unsubscribe(id)
	if _, err := output.WriteLevel(zerolog.WarnLevel, []byte("independent event")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-held.entered:
	case <-time.After(time.Second):
		t.Fatal("file sink was not held")
	}
	stalledFile.stop()
	stderr.stop()
	waitForDiagnosticDrain(stalledFile.done, stderr.done)
	if diagnosticStopped(stalledFile) {
		t.Fatal("blocked I/O was reported as drained")
	}
	if !diagnosticStopped(stderr) || stream.String() != "independent event" {
		t.Fatal("independent stderr output failed to drain")
	}
	select {
	case line := <-lines:
		if line != "independent event" {
			t.Fatalf("live output changed: %q", line)
		}
	default:
		t.Fatal("held file crossed into the live log stream")
	}
	release.Do(func() { close(held.release) })
	waitForDiagnosticDrain(stalledFile.done)
	if !diagnosticStopped(stalledFile) {
		t.Fatal("retired worker did not exit after releasing its writer")
	}
}

type shortDiagnosticTarget struct {
	writes int
}

func (w *shortDiagnosticTarget) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == 1 {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

func TestDiagnosticSinkAccountsForUnderlyingWriteFailure(t *testing.T) {
	var got error
	sink := newDiagnosticSink(nil, func(err error) { got = err })
	var writer shortDiagnosticTarget
	target := zerolog.LevelWriterAdapter{Writer: &writer}
	sink.enqueue(target, zerolog.ErrorLevel, []byte("failure"))
	sink.enqueue(target, zerolog.InfoLevel, []byte("recovery"))
	sink.stop()
	waitForDiagnosticDrain(sink.done)
	if !diagnosticStopped(sink) || got != io.ErrShortWrite || writer.writes != 3 || sink.lost.Load() != 0 {
		t.Fatal("write failure was not counted and reported after recovery")
	}
}

func TestDiagnosticSinkReportsLossWithoutAnotherLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sink := newDiagnosticSink(nil, nil)
		defer sink.stop()
		var attempts atomic.Int32
		output := make(chan string, 1)
		target := journalLevelWriter{writer: diagnosticWriterFunc(func(p []byte) (int, error) {
			if attempts.Add(1) <= 2 {
				return 0, io.ErrClosedPipe
			}
			select {
			case output <- string(p):
			default:
				t.Error("wrote multiple successful loss summaries")
			}
			return len(p), nil
		})}
		sink.enqueue(target, zerolog.ErrorLevel, []byte("unavailable\n"))
		synctest.Wait()
		if attempts.Load() != 1 || sink.lost.Load() != 1 {
			t.Fatalf("after the underlying write failed: attempts=%d lost=%d", attempts.Load(), sink.lost.Load())
		}

		// The first loss summary also fails. No producer or shutdown wakes
		// the worker again; only its bounded reporting timer may do so.
		time.Sleep(time.Second)
		synctest.Wait()
		if attempts.Load() != 2 || sink.lost.Load() != 1 {
			t.Fatalf("after the first loss notice failed: attempts=%d lost=%d", attempts.Load(), sink.lost.Load())
		}
		time.Sleep(30*time.Second - time.Nanosecond)
		synctest.Wait()
		if attempts.Load() != 2 {
			t.Fatalf("repeated writes while the sink is unavailable: attempts=%d", attempts.Load())
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		var out string
		select {
		case out = <-output:
		default:
			t.Fatal("no loss summary reached the recovered sink")
		}
		if attempts.Load() != 3 || !strings.HasPrefix(out, "<4>") ||
			!strings.Contains(out, "Diagnostic log sink lost records") ||
			!strings.Contains(out, `"dropped":1`) ||
			strings.Contains(out, "unavailable") || sink.lost.Load() != 0 {
			t.Fatalf("after recovery: attempts=%d output=%q lost=%d", attempts.Load(), out, sink.lost.Load())
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if attempts.Load() != 3 {
			t.Fatalf("continued attempting writes after reporting the loss: attempts=%d", attempts.Load())
		}
	})
}

type diagnosticWriterFunc func([]byte) (int, error)

func (f diagnosticWriterFunc) Write(p []byte) (int, error) { return f(p) }
