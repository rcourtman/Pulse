package ai

import (
	"sync"
	"testing"
	"time"
)

// gatedFindingsPersistence holds its first save open until release is closed
// and reports every finished save.
type gatedFindingsPersistence struct {
	mu       sync.Mutex
	calls    int
	saved    map[string]*Finding
	entered  chan struct{}
	release  chan struct{}
	finished chan struct{}
}

func (p *gatedFindingsPersistence) SaveFindings(findings map[string]*Finding) error {
	p.mu.Lock()
	p.calls++
	first := p.calls == 1
	p.mu.Unlock()
	if first {
		close(p.entered)
		<-p.release
	}
	p.mu.Lock()
	p.saved = findings
	p.mu.Unlock()
	p.finished <- struct{}{}
	return nil
}

func (p *gatedFindingsPersistence) LoadFindings() (map[string]*Finding, error) {
	return map[string]*Finding{}, nil
}

func concurrencyTestFinding(id string) *Finding {
	return &Finding{
		ID:           id,
		Key:          "key-" + id,
		Severity:     FindingSeverityWatch,
		Category:     FindingCategoryPerformance,
		ResourceID:   "res-" + id,
		ResourceName: "res-" + id,
		Title:        "title " + id,
	}
}

func TestFindingsStore_SlowSaveDoesNotReplaceNewerSave(t *testing.T) {
	for _, tc := range []struct {
		name string
		save func(s *FindingsStore)
	}{
		{"forced", func(s *FindingsStore) { _ = s.ForceSave() }},
		{"debounced", func(s *FindingsStore) { s.scheduleSave() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &gatedFindingsPersistence{
				entered:  make(chan struct{}),
				release:  make(chan struct{}),
				finished: make(chan struct{}, 4),
			}
			s := NewFindingsStore()
			s.Add(concurrencyTestFinding("f1"))
			s.mu.Lock()
			s.persistence = p
			s.saveDebounce = 0
			s.mu.Unlock()

			go tc.save(s)
			<-p.entered

			s.mu.Lock()
			s.saveDebounce = time.Hour
			s.mu.Unlock()
			if !s.Dismiss("f1", "expected_behavior", "") {
				t.Fatal("dismiss failed")
			}
			go func() { _ = s.ForceSave() }()

			// Unordered saves let the newer one finish here. Ordered saves
			// make it wait for the older one, which is released next.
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

			p.mu.Lock()
			defer p.mu.Unlock()
			if got := p.saved["f1"]; got == nil || got.DismissedReason != "expected_behavior" {
				t.Fatalf("the older save replaced the dismissal: %+v", got)
			}
		})
	}
}

// A finding handed out by the store is read without the store's lock: the API
// encodes it and a save writes it. Later detections must not reach into it.
func TestFindingsStore_HandedOutLifecycleIsNotEditedLater(t *testing.T) {
	t.Run("dismissed", func(t *testing.T) {
		s := NewFindingsStore()
		s.Add(concurrencyTestFinding("f1"))
		s.Dismiss("f1", "expected_behavior", "")
		s.Add(concurrencyTestFinding("f1"))
		assertLifecycleNotEdited(t, s, "f1", func() { s.Add(concurrencyTestFinding("f1")) })
	})
	t.Run("flapping", func(t *testing.T) {
		s := NewFindingsStore()
		s.SetStormThrottler(newFindingStormThrottler())
		flap := func() {
			s.ResolveWithReason("f1", "gone")
			s.Add(concurrencyTestFinding("f1"))
		}
		s.Add(concurrencyTestFinding("f1"))
		for i := 0; i < findingFlapThreshold; i++ {
			flap()
		}
		assertLifecycleNotEdited(t, s, "f1", flap)
	})
}

func assertLifecycleNotEdited(t *testing.T, s *FindingsStore, id string, redetect func()) {
	t.Helper()
	held := s.Get(id)
	before := held.Lifecycle[len(held.Lifecycle)-1]
	redetect()
	after := held.Lifecycle[len(held.Lifecycle)-1]
	if !after.At.Equal(before.At) || after.Message != before.Message {
		t.Fatalf("a later detection edited a finding already handed out: %+v, was %+v", after, before)
	}
}
