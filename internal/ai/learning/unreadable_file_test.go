package learning

import (
	"os"
	"path/filepath"
	"testing"
)

// Feedback that could not be loaded must survive the next piece of feedback,
// which saves the whole store over it.
func TestUnreadableFeedbackSurvivesTheNextRecord(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "ai_learning.json")
	original := `{"feedback_records":[{"id":"old"},`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewLearningStore(LearningStoreConfig{DataDir: filepath.Dir(path)})
	store.RecordFeedback(FeedbackRecord{FindingID: "new", Action: ActionAcknowledge})
	if err := store.ForceSave(); err != nil {
		t.Fatal(err)
	}

	kept, _ := filepath.Glob(path + ".corrupt-*")
	if len(kept) != 1 {
		t.Fatalf("unreadable feedback kept as %v, want one copy", kept)
	}
	if got, err := os.ReadFile(kept[0]); err != nil || string(got) != original {
		t.Fatalf("kept copy = %q, %v", got, err)
	}
}
