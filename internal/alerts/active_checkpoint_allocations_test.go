package alerts

import (
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestActiveCheckpointDoesNotCloneLiveMetricStatus(t *testing.T) {
	const alertCount = 64
	now := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	raw := 41.5
	status := &models.MetricAlertStatus{
		Value: 42, RawValue: &raw, RecoveryStartedAt: &now, ObservedAt: now,
	}

	withReadings := &Manager{activeAlerts: make(map[string]*Alert, alertCount)}
	withoutReadings := &Manager{activeAlerts: make(map[string]*Alert, alertCount)}
	for i := 0; i < alertCount; i++ {
		// Unique identities and owned metadata represent normal held alerts;
		// the only difference between the two estates is volatile live status.
		id := "node-" + now.Add(time.Duration(i)*time.Second).Format("150405")
		base := Alert{
			ID: id, ResourceID: id, Type: "temperature", StartTime: now,
			Acknowledged: true, AckTime: &now, AckUser: "operator",
			LastNotified: &now, Metadata: map[string]interface{}{"sensor": "CPU"},
		}
		withoutReadings.activeAlerts[id] = base.Clone()
		base.MetricStatus = status
		withReadings.activeAlerts[id] = base.Clone()
	}

	withCount := testing.AllocsPerRun(25, func() { withReadings.snapshotActiveAlerts() })
	withoutCount := testing.AllocsPerRun(25, func() { withoutReadings.snapshotActiveAlerts() })
	t.Logf("checkpoint allocations: with live readings %.0f, without %.0f", withCount, withoutCount)
	if withCount != withoutCount {
		t.Errorf("volatile status changed checkpoint allocations: with %.0f, without %.0f", withCount, withoutCount)
	}

	reference := make(map[string]*Alert, alertCount)
	for _, a := range withoutReadings.snapshotActiveAlerts() {
		reference[a.ID] = a
	}
	for _, a := range withReadings.snapshotActiveAlerts() {
		if !reflect.DeepEqual(a, reference[a.ID]) {
			t.Fatalf("live status changed checkpoint content for %s", a.ID)
		}
		a.Metadata["sensor"] = "mutated"
		*a.AckTime = time.Time{}
		live := withReadings.activeAlerts[a.ResourceID]
		if live.Metadata["sensor"] != "CPU" || !live.AckTime.Equal(now) || live.MetricStatus.Value != 42 {
			t.Fatalf("checkpoint is not detached from live alert %s", a.ID)
		}
	}
}
