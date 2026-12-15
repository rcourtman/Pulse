package ai

import (
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/baseline"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/correlation"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/knowledge"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/memory"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/patterns"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// blockingIncidentTimeline parks the first incident-history read until the
// test releases it, so the test can act while GetResourceIntelligence is
// inside a subsystem call.
type blockingIncidentTimeline struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingIncidentTimeline) GetRecentChangesFiltered(string, time.Time, int, unifiedresources.ResourceChangeFilters) ([]unifiedresources.ResourceChange, error) {
	b.once.Do(func() { close(b.entered) })
	<-b.release
	return nil, nil
}

func (b *blockingIncidentTimeline) ResourceHistoryIDs(string) ([]string, error) { return nil, nil }

func (b *blockingIncidentTimeline) GetRecentChanges(string, time.Time, int) ([]unifiedresources.ResourceChange, error) {
	return nil, nil
}

// TestGetResourceIntelligenceSurvivesQueuedWriter queues an Intelligence
// setter while a resource-intelligence read is inside the incident query.
// sync.RWMutex blocks new readers once a writer waits, so a read that holds
// Intelligence.mu and then takes it again (the old recent-changes helper did)
// deadlocks itself, the queued writer and every later Intelligence lock user.
// That is the #5089 stall class: one request hangs forever while health keeps
// answering.
func TestGetResourceIntelligenceSurvivesQueuedWriter(t *testing.T) {
	timeline := &blockingIncidentTimeline{entered: make(chan struct{}), release: make(chan struct{})}
	released := false
	defer func() {
		if !released {
			close(timeline.release)
		}
	}()
	incidents := memory.NewIncidentStore(memory.IncidentStoreConfig{})
	incidents.SetResourceTimelineStore(timeline)

	intel := NewIntelligence(IntelligenceConfig{})
	intel.SetSubsystems(NewFindingsStore(), nil, nil, nil, incidents, nil, newLegacyChangeDetector(t), nil)

	readerDone := make(chan *ResourceIntelligence, 1)
	go func() { readerDone <- intel.GetResourceIntelligence("vm-101") }()

	select {
	case <-timeline.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("GetResourceIntelligence never queried incident history")
	}

	writerDone := make(chan struct{})
	go func() {
		intel.SetResourceTimelineStore(nil, "")
		close(writerDone)
	}()

	// Wait until the writer has either finished (the read holds no
	// Intelligence lock during subsystem calls) or is queued behind the
	// read's lock. TryRLock fails once a writer is waiting, so the queued
	// state is observed directly rather than assumed after a sleep.
	writerQueued := false
	deadline := time.Now().Add(5 * time.Second)
wait:
	for {
		select {
		case <-writerDone:
			break wait
		default:
		}
		if !intel.mu.TryRLock() {
			writerQueued = true
			break wait
		}
		intel.mu.RUnlock()
		if time.Now().After(deadline) {
			t.Fatal("writer neither completed nor queued within 5s")
		}
		time.Sleep(time.Millisecond)
	}

	close(timeline.release)
	released = true

	select {
	case got := <-readerDone:
		if got == nil || got.ResourceID != "vm-101" {
			t.Fatalf("GetResourceIntelligence returned %+v, want ResourceID vm-101", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("GetResourceIntelligence deadlocked after a writer queued (writer queued while read in progress: %v)", writerQueued)
	}

	select {
	case <-writerDone:
	case <-time.After(5 * time.Second):
		t.Fatal("SetResourceTimelineStore never acquired Intelligence.mu after the read returned")
	}

	if writerQueued {
		t.Fatal("SetResourceTimelineStore waited on a resource-intelligence read: Intelligence.mu was held across a subsystem call")
	}
}

// TestGetSummaryDoesNotRaceSubsystemRewiring reads the summary while the
// subsystems are rewired. Learning stats and at-risk resources used to read
// the subsystem fields without Intelligence.mu, which -race reports.
func TestGetSummaryDoesNotRaceSubsystemRewiring(t *testing.T) {
	knowledgeStore, err := knowledge.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("knowledge store: %v", err)
	}
	intel := NewIntelligence(IntelligenceConfig{})
	wire := func() {
		intel.SetSubsystems(
			NewFindingsStore(),
			patterns.NewDetector(patterns.DefaultConfig()),
			correlation.NewDetector(correlation.DefaultConfig()),
			baseline.NewStore(baseline.DefaultConfig()),
			nil,
			knowledgeStore,
			nil,
			memory.NewRemediationLog(memory.RemediationLogConfig{}),
		)
	}
	wire()

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				wire()
			}
		}
	}()
	for n := 0; n < 50; n++ {
		if intel.GetSummary() == nil {
			t.Fatal("GetSummary returned nil")
		}
	}
	close(stop)
	wg.Wait()
}
