package alerts

import (
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/require"
)

// The former read path boxed the clone before copying it into the value
// slice. Keep it as a comparison arm with otherwise identical read work.
func boxedActiveAlertSnapshot(m *Manager) []Alert {
	m.mu.RLock()
	out := make([]Alert, 0, len(m.activeAlerts))
	for _, alert := range m.activeAlerts {
		copy := *cloneAlertForOutput(alert)
		if dn := m.resolveNodeDisplayName(copy.Instance, copy.Node); dn != "" {
			copy.NodeDisplayName = dn
		}
		out = append(out, copy)
	}
	m.mu.RUnlock()
	return sortActiveAlerts(out)
}

func TestActiveAlertValueSnapshotKeepsFactsAndOwnsCopies(t *testing.T) {
	t.Parallel()
	start := time.Unix(1700000000, 0)
	ack := start.Add(time.Minute)
	live := &Alert{
		ID: "workload-cpu", ResourceID: "stale-id", Type: "cpu",
		Level: AlertLevelCritical, Instance: "site", Node: "node",
		StartTime: start, Acknowledged: true, AckTime: &ack, AckUser: "fixture",
		Metadata:     map[string]any{"nested": map[string]any{"source": "fixture"}},
		MetricStatus: &models.MetricAlertStatus{ObservedAt: ack},
	}
	m := &Manager{activeAlerts: map[string]*Alert{
		"legacy-key": live,
		"warning":    {ID: "warning", Level: AlertLevelWarning, StartTime: start.Add(-time.Hour)},
	},
		instanceNodeDisplayNames: map[string]string{nodeDisplayNameCacheKey("site", "node"): "Fixture node"},
	}
	want := boxedActiveAlertSnapshot(m)
	got := m.GetActiveAlerts()
	require.Equal(t, want, got)
	require.Len(t, got, 2)
	require.Equal(t, canonicalMetricStateID("workload", "cpu"), got[0].ID)
	require.Equal(t, "Fixture node", got[0].NodeDisplayName)
	require.True(t, got[0].Acknowledged)

	*got[0].AckTime = time.Time{}
	got[0].MetricStatus.ObservedAt = time.Time{}
	got[0].Metadata["nested"].(map[string]any)["source"] = "changed snapshot"
	require.Equal(t, want, m.GetActiveAlerts())
	require.Equal(t, "stale-id", live.ResourceID, "projection must not normalize in place")
}

func BenchmarkActiveAlertReadSnapshot(b *testing.B) {
	for _, n := range []int{32, 1024} {
		m := &Manager{activeAlerts: make(map[string]*Alert, n)}
		for i := range n {
			resource := fmt.Sprintf("fixture-%04d", i)
			id := canonicalMetricStateID(resource, "cpu")
			m.activeAlerts[id] = &Alert{
				ID: id, CanonicalState: id, CanonicalSpecID: canonicalMetricSpecID(resource, "cpu"),
				ResourceID: resource, Type: "cpu", Level: AlertLevelWarning,
				StartTime: time.Unix(1700000000+int64(i), 0),
				Metadata:  map[string]any{"nested": map[string]any{"source": "fixture"}},
			}
		}
		for _, arm := range []struct {
			name string
			read func(*Manager) []Alert
		}{
			{"boxed", boxedActiveAlertSnapshot},
			{"value", (*Manager).GetActiveAlerts},
		} {
			b.Run(fmt.Sprintf("%d/%s", n, arm.name), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if len(arm.read(m)) != n {
						b.Fatal("incomplete alert snapshot")
					}
				}
			})
		}
	}
}
