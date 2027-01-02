package audit

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAsyncLoggerPreservesPersistentReadAndVerificationContracts(t *testing.T) {
	t.Parallel()
	backend, err := NewSQLiteLogger(SQLiteLoggerConfig{
		DataDir:   t.TempDir(),
		CryptoMgr: newMockCryptoManager(),
	})
	if err != nil {
		t.Fatalf("NewSQLiteLogger: %v", err)
	}
	event := Event{
		ID:        "async-contract",
		Timestamp: time.Now().UTC(),
		EventType: "test",
		Success:   true,
	}
	if err := backend.Record(event); err != nil {
		t.Fatalf("record event: %v", err)
	}

	logger := NewAsyncLogger(backend, AsyncLoggerConfig{BufferSize: 8})
	defer logger.Close()
	events, total, err := logger.QueryPage(QueryFilter{ID: event.ID, Limit: 1})
	if err != nil {
		t.Fatalf("QueryPage: %v", err)
	}
	if len(events) != 1 || total != 1 {
		t.Fatalf("QueryPage = %d events, total %d, want 1/1", len(events), total)
	}
	if !logger.VerifySignature(events[0]) {
		t.Fatal("async wrapper did not delegate signature verification")
	}
	if _, ok := any(logger).(PersistentLogger); !ok {
		t.Fatal("async persistent logger no longer satisfies export contract")
	}
}

type countingLogger struct {
	ConsoleLogger
	recorded atomic.Int64
}

func (l *countingLogger) Record(Event) error {
	l.recorded.Add(1)
	return nil
}

// Request handlers can still record while the server shuts down. An event that
// Record accepted must reach the backend, whichever side of Close it lands on.
func TestAsyncLoggerKeepsEventsRecordedDuringClose(t *testing.T) {
	const rounds, recorders, perRecorder = 300, 8, 100
	for round := 0; round < rounds; round++ {
		backend := &countingLogger{}
		logger := NewAsyncLogger(backend, AsyncLoggerConfig{BufferSize: recorders * perRecorder})

		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < recorders; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for j := 0; j < perRecorder; j++ {
					if err := logger.Record(Event{EventType: "login"}); err != nil {
						t.Errorf("Record failed: %v", err)
					}
				}
			}()
		}
		close(start)
		for backend.recorded.Load() < perRecorder {
			runtime.Gosched()
		}
		if err := logger.Close(); err != nil {
			t.Fatalf("Close failed: %v", err)
		}
		wg.Wait()

		if got, want := backend.recorded.Load(), int64(recorders*perRecorder); got != want {
			t.Fatalf("round %d: backend recorded %d of %d accepted events", round, got, want)
		}
	}
}
