package alerts

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestActiveAlertSortPreservesOperatorPriority(t *testing.T) {
	t.Parallel()
	early := time.Unix(1700000000, 0)
	late := early.Add(time.Second)
	// Each row loses on the first distinguishing field, even when it wins
	// on a later one. Use live and reloaded forms of metadata.
	expected := []Alert{
		{ID: "critical", Level: AlertLevelCritical, StartTime: late},
		{ID: "reduced", Level: AlertLevelWarning, Metadata: map[string]any{"protectionReduced": " YES "}},
		{ID: "rebuild", Level: AlertLevelWarning, Metadata: map[string]any{"rebuildInProgress": true, "backupServer": true, "protectedWorkloadCount": 3}},
		{ID: "used-backup", Level: AlertLevelWarning, Metadata: map[string]any{"backupTarget": true, "protectedWorkloadCount": json.Number("3")}},
		{ID: "backup", Level: AlertLevelWarning, Metadata: map[string]any{"backupServer": 1, "consumerCount": 10}},
		{ID: "impact", Level: AlertLevelWarning, Metadata: map[string]any{"consumerCount": " 256 "}},
		{ID: "type", Level: AlertLevelWarning, Type: "storage-incident", StartTime: late},
		{ID: "a-id", Level: AlertLevelWarning, Type: "cpu", StartTime: early, Node: "a"},
		{ID: "z-id", Level: AlertLevelWarning, Type: "cpu", StartTime: early, Node: "a"},
		{ID: "other-node", Level: AlertLevelWarning, Type: "cpu", StartTime: early, Node: "z"},
		{ID: "later", Level: AlertLevelWarning, Type: "cpu", StartTime: late, Node: "a"},
		{ID: "negative-impact", Level: AlertLevelWarning, Type: "storage-incident", Metadata: map[string]any{"consumerCount": -1}},
		{ID: "info", Level: AlertLevelInfo, Metadata: map[string]any{"protectionReduced": true}},
		{ID: "unknown", Level: AlertLevel("unknown")},
	}

	// Exercise unchanged positions, long movement cycles, and distinct rows
	// sharing each partial key. Verify the whole row moves with its rank.
	for _, copies := range []int{1, 4} {
		want := make([]Alert, 0, len(expected)*copies)
		for _, row := range expected {
			for i := range copies {
				copy := row
				copy.ID = fmt.Sprintf("%s-%d", row.ID, i)
				want = append(want, copy)
			}
		}
		input := slices.Clone(want)
		rng := rand.New(rand.NewPCG(123, 456))
		for range 20 {
			rng.Shuffle(len(input), func(i, j int) { input[i], input[j] = input[j], input[i] })
			require.Equal(t, want, sortActiveAlerts(input))
			require.Equal(t, want, sortActiveAlerts(input), "already sorted")
		}
	}
}

func BenchmarkActiveAlertPrioritySort(b *testing.B) {
	for _, size := range []int{8, 32, 1024, 4096} {
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			fixture := make([]Alert, size)
			for i := range fixture {
				fixture[i] = Alert{
					ID: fmt.Sprintf("alert-%04d", i), Type: "resource-incident",
					Level: AlertLevelWarning, StartTime: time.Unix(1700000000+int64(i%8), 0),
					Metadata: map[string]any{"consumerCount": json.Number("5")},
				}
				switch i % 7 {
				case 0:
					fixture[i].Level = AlertLevelCritical
				case 1:
					fixture[i].Metadata["protectionReduced"] = " YES "
				case 2:
					fixture[i].Metadata["rebuildInProgress"] = true
				case 3:
					fixture[i].Metadata["backupServer"] = true
					fixture[i].Metadata["protectedWorkloadCount"] = "24"
				}
			}
			rng := rand.New(rand.NewPCG(123, 456))
			rng.Shuffle(len(fixture), func(i, j int) { fixture[i], fixture[j] = fixture[j], fixture[i] })
			work := make([]Alert, size)
			b.ReportAllocs()
			for b.Loop() {
				copy(work, fixture)
				sortActiveAlerts(work)
			}
		})
	}
}
