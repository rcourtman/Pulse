package cost

import (
	"sync"
	"testing"
	"time"
)

// gatedPersistence holds its first save open until release is closed.
type gatedPersistence struct {
	mu       sync.Mutex
	calls    int
	saved    []UsageEvent
	entered  chan struct{}
	release  chan struct{}
	finished chan struct{}
}

func (p *gatedPersistence) SaveUsageHistory(events []UsageEvent) error {
	p.mu.Lock()
	p.calls++
	first := p.calls == 1
	p.mu.Unlock()
	if first {
		close(p.entered)
		<-p.release
	}
	p.mu.Lock()
	p.saved = events
	p.mu.Unlock()
	p.finished <- struct{}{}
	return nil
}

func (p *gatedPersistence) LoadUsageHistory() ([]UsageEvent, error) { return nil, nil }

// A timer save can still be writing when more usage is recorded and the
// history is then cleared or flushed for shutdown.
func TestStore_SlowTimerSaveDoesNotReplaceClearedHistory(t *testing.T) {
	p := &gatedPersistence{
		entered:  make(chan struct{}),
		release:  make(chan struct{}),
		finished: make(chan struct{}, 4),
	}
	s := NewStore(30)
	if err := s.SetPersistence(p); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.saveDebounce = 0
	s.mu.Unlock()
	s.Record(UsageEvent{Provider: "openai", RequestModel: "m", InputTokens: 1})
	<-p.entered

	s.mu.Lock()
	s.saveDebounce = time.Hour
	s.mu.Unlock()
	s.Record(UsageEvent{Provider: "openai", RequestModel: "m", InputTokens: 2})

	cleared := make(chan error, 1)
	go func() { cleared <- s.Clear() }()

	// Unordered saves let the clear finish here. Ordered saves make it wait
	// for the older one, which is released next.
	finished := 0
	select {
	case <-p.finished:
		finished++
	case <-time.After(100 * time.Millisecond):
	}
	close(p.release)
	for ; finished < 2; finished++ {
		<-p.finished
	}
	if err := <-cleared; err != nil {
		t.Fatal(err)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.saved) != 0 {
		t.Fatalf("cleared usage came back: %+v", p.saved)
	}
}
