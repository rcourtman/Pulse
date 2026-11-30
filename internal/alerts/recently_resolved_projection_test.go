package alerts

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestRecentlyResolvedProjectionOwnsNestedMetadata(t *testing.T) {
	closed := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)
	stored := &Alert{
		ID: "guest-101-memory", Type: "memory", Level: AlertLevelWarning,
		Instance: "east", Node: "pve", NodeDisplayName: "Old name",
		StartTime: closed.Add(-time.Minute), Acknowledged: true,
		Metadata: map[string]interface{}{"details": map[string]interface{}{
			"members": []string{"vm-101", "vm-102"},
		}},
		Resolution: &AlertResolution{
			Reason: AlertResolutionMovedToAgent, SuccessorResourceID: "host:101",
			SuccessorName: "Lab VM",
		},
	}
	m := &Manager{
		recentlyResolved: map[string]*ResolvedAlert{
			stored.ID: {Alert: stored, ResolvedTime: closed},
		},
		nodeDisplayNames: map[string]string{"pve": "Current name"},
	}

	first := m.GetRecentlyResolved()
	if len(first) != 1 {
		t.Fatalf("got %d recently resolved alerts, want 1", len(first))
	}
	row := first[0]
	if row.ID != canonicalMetricStateID("guest-101", "memory") ||
		row.ResourceID != "guest-101" || row.Level != "warning" ||
		row.NodeDisplayName != "Current name" || !row.Acknowledged ||
		row.ResolvedTime != closed || row.StartTime != stored.StartTime {
		t.Fatalf("unexpected projected alert: %+v", row)
	}
	if row.Resolution == nil || row.Resolution.Reason != string(AlertResolutionMovedToAgent) ||
		row.Resolution.SuccessorResourceID != "host:101" || row.Resolution.SuccessorName != "Lab VM" {
		t.Fatalf("unexpected projected close: %+v", row.Resolution)
	}
	members := row.Metadata["details"].(map[string]interface{})["members"].([]string)
	members[0] = "changed by reader"
	row.Resolution.SuccessorName = "changed by reader"

	second := m.GetRecentlyResolved()
	gotMembers := second[0].Metadata["details"].(map[string]interface{})["members"]
	if !reflect.DeepEqual(gotMembers, []string{"vm-101", "vm-102"}) ||
		second[0].Resolution.SuccessorName != "Lab VM" || stored.ID != "guest-101-memory" ||
		stored.NodeDisplayName != "Old name" {
		t.Fatalf("projected alert shared manager-owned state: %+v", second[0])
	}
}

func BenchmarkRecentlyResolvedProjection(b *testing.B) {
	for _, count := range []int{50, maxRecentlyResolvedAlerts} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			m := &Manager{recentlyResolved: make(map[string]*ResolvedAlert, count)}
			closed := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)
			for i := range count {
				resource := fmt.Sprintf("guest-%d", i)
				id := resource + "-memory"
				m.recentlyResolved[id] = &ResolvedAlert{
					Alert: &Alert{
						ID: id, Type: "memory", Level: AlertLevelWarning, ResourceID: resource,
						Instance: "east", Node: "pve", StartTime: closed.Add(-time.Minute),
						Metadata: map[string]interface{}{"details": map[string]interface{}{
							"members": []string{"vm-101", "vm-102"},
						}},
					},
					ResolvedTime: closed,
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				if got := len(m.GetRecentlyResolved()); got != count {
					b.Fatalf("got %d rows, want %d", got, count)
				}
			}
		})
	}
}
