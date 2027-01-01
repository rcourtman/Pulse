package baseline

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBaselineFileHoldingNullDoesNotStopLearning(t *testing.T) {
	for _, content := range []string{`null`, `{"vm-1":null}`} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "baselines.json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		s := NewStore(StoreConfig{DataDir: dir, MinSamples: 1})
		points := []MetricPoint{{Value: 1, Timestamp: time.Now()}, {Value: 2, Timestamp: time.Now()}}
		if err := s.Learn("vm-1", "vm", "cpu", points); err != nil {
			t.Fatalf("%s: %v", content, err)
		}
		if _, ok := s.GetResourceBaseline("vm-1"); !ok {
			t.Fatalf("%s: nothing was learned", content)
		}
	}
}
