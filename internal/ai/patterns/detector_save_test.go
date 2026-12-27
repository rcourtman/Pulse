package patterns

import (
	"fmt"
	"testing"
	"time"
)

func TestFlushKeepsEveryEvent(t *testing.T) {
	dir := t.TempDir()
	detector := NewDetector(DetectorConfig{DataDir: dir})
	for i := range 300 {
		detector.RecordFromAlert(fmt.Sprintf("vm-%d", i%50), "memory_warning", time.Now().Add(time.Duration(i-300)*time.Hour))
	}
	detector.Flush()

	reloaded := NewDetector(DetectorConfig{DataDir: dir})
	if len(reloaded.events) != len(detector.events) || len(reloaded.patterns) != len(detector.patterns) || len(detector.events) == 0 {
		t.Fatalf("after a restart %d events and %d patterns, want %d and %d",
			len(reloaded.events), len(reloaded.patterns), len(detector.events), len(detector.patterns))
	}
}
