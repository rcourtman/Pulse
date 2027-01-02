package learning

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Each piece of feedback saves in its own goroutine. They share one file and
// one temporary name, so they have to take turns.
func TestLearningStore_ConcurrentFeedbackSavesDoNotCollide(t *testing.T) {
	for round := 0; round < 20; round++ {
		dir := t.TempDir()
		s := NewLearningStore(LearningStoreConfig{DataDir: dir})
		start := make(chan struct{})
		errs := make(chan error, 16)
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				id := fmt.Sprintf("f%d", i)
				s.RecordFeedback(FeedbackRecord{ID: id, FindingID: id, ResourceID: "vm-1", Category: "performance", Action: ActionAcknowledge})
				errs <- s.ForceSave()
			}(i)
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("concurrent save failed: %v", err)
			}
		}
		if err := s.ForceSave(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "ai_learning.json")); err != nil {
			t.Fatal(err)
		}
		reloaded := NewLearningStore(LearningStoreConfig{DataDir: dir})
		if got := len(reloaded.feedbackRecords); got != 16 {
			t.Fatalf("reloaded %d feedback records, want 16", got)
		}
	}
}
