package correlation

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// BenchmarkAlertStorm records alerts on many different machines within a few
// minutes, as when a switch or shared storage fails on a large setup.
func BenchmarkAlertStorm(b *testing.B) {
	for _, alerts := range []int{100, 300, 1000} {
		b.Run(fmt.Sprintf("alerts=%d", alerts), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				dir := b.TempDir()
				detector := NewDetector(Config{DataDir: dir})
				start := time.Now().Add(-5 * time.Minute)
				for i := range alerts {
					id := fmt.Sprintf("instance-main:pve-node-%02d:%d", i%40, 100+i)
					detector.RecordEvent(Event{
						ResourceID: id, ResourceName: fmt.Sprintf("guest-%d", i), ResourceType: "cpu",
						EventType: EventHighCPU, Timestamp: start.Add(time.Duration(i) * 200 * time.Millisecond), Value: 90,
					})
				}
				detector.Flush()
				if info, err := os.Stat(filepath.Join(dir, "ai_correlations.json")); err == nil {
					b.ReportMetric(float64(info.Size())/1e6, "MB-file")
				}
			}
		})
	}
}

// TestAlertStormSurvivesRestart covers a storm whose pairs would fill far more
// than the file may hold.
func TestAlertStormSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	detector := NewDetector(Config{DataDir: dir})
	start := time.Now().Add(-time.Hour)
	record := func(id string, at time.Time) {
		detector.RecordEvent(Event{ResourceID: id, ResourceName: id, ResourceType: "disk", EventType: EventDiskFull, Timestamp: at})
	}
	for i := range 4 {
		at := start.Add(time.Duration(i) * 11 * time.Minute)
		record("shared-storage", at)
		record("database-guest", at.Add(time.Minute))
	}
	storm := start.Add(50 * time.Minute)
	for i := range 400 {
		record(fmt.Sprintf("instance-main:pve-node-%02d:%d", i%40, 100+i), storm.Add(time.Duration(i)*time.Second))
	}
	if len(detector.correlations) > maxCorrelations {
		t.Fatalf("%d pairs in memory, want at most %d", len(detector.correlations), maxCorrelations)
	}
	want := detector.GetDependencies("shared-storage")
	detector.Flush()

	info, err := os.Stat(filepath.Join(dir, "ai_correlations.json"))
	if err != nil || info.Size() > maxOnDiskBytes {
		t.Fatalf("file of %v bytes (%v), more than is read again", info, err)
	}
	reloaded := NewDetector(Config{DataDir: dir})
	if len(reloaded.events) != 408 {
		t.Fatalf("%d events after a restart, want all 408", len(reloaded.events))
	}
	if len(want) != 1 || !slices.Equal(reloaded.GetDependencies("shared-storage"), want) {
		t.Fatalf("after a restart %v depends on the storage, want %v", reloaded.GetDependencies("shared-storage"), want)
	}
	if len(reloaded.correlations) != maxSavedCorrelations {
		t.Fatalf("%d pairs after a restart, want %d", len(reloaded.correlations), maxSavedCorrelations)
	}
}

func TestStrongestCorrelationsKeepsFrequentThenRecent(t *testing.T) {
	now := time.Now()
	got := strongestCorrelations(map[string]*Correlation{
		"often":  {Occurrences: 3, LastSeen: now.Add(-time.Hour)},
		"recent": {Occurrences: 1, LastSeen: now},
		"old":    {Occurrences: 1, LastSeen: now.Add(-time.Hour)},
		"none":   nil,
	}, 2)
	if len(got) != 2 || got[0].key != "often" || got[1].key != "recent" {
		t.Fatalf("kept %v, want often and recent", got)
	}
}
