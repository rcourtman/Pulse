package ai

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/baseline"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/correlation"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/learning"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/memory"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/patterns"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/proxmox"
)

// These stores start empty when their file cannot be loaded and later save over
// it, so a damaged file has to be moved away at load.
func TestDamagedPatrolHistoryFilesAreKept(t *testing.T) {
	open := map[string]func(dir string){
		"ai_correlations.json": func(dir string) { correlation.NewDetector(correlation.Config{DataDir: dir}) },
		"ai_patterns.json":     func(dir string) { patterns.NewDetector(patterns.DetectorConfig{DataDir: dir}) },
		"baselines.json":       func(dir string) { baseline.NewStore(baseline.StoreConfig{DataDir: dir}) },
		"proxmox_events.json":  func(dir string) { proxmox.NewEventCorrelator(proxmox.EventCorrelatorConfig{DataDir: dir}) },
		"ai_learning.json":     func(dir string) { learning.NewLearningStore(learning.LearningStoreConfig{DataDir: dir}) },
		"ai_remediations.json": func(dir string) { memory.NewRemediationLog(memory.RemediationLogConfig{DataDir: dir}) },
	}
	for name, start := range open {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, name)
			damaged := `{"events":[{"id":"cut off`
			if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
				t.Fatal(err)
			}
			start(dir)
			kept, err := filepath.Glob(path + ".corrupt-*")
			if err != nil || len(kept) != 1 {
				t.Fatalf("damaged file was not set aside: %v %v", kept, err)
			}
			if data, err := os.ReadFile(kept[0]); err != nil || string(data) != damaged {
				t.Fatalf("kept file = %q, %v", data, err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("damaged file is still in place: %v", err)
			}
		})
	}
}
