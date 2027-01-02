package metrics

import (
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestRecordAlertFired(t *testing.T) {
	alert := &alerts.Alert{
		ID:        "test-alert-1",
		Level:     alerts.AlertLevelWarning,
		Type:      "container_cpu",
		StartTime: time.Now(),
	}

	// Should not panic
	RecordAlertFired(alert)
}

func TestRecordAlertResolved(t *testing.T) {
	now := time.Now()
	alert := &alerts.Alert{
		ID:        "test-alert-2",
		Level:     alerts.AlertLevelWarning,
		Type:      "container_memory",
		StartTime: now.Add(-5 * time.Minute),
		LastSeen:  now,
	}

	// Should not panic
	RecordAlertResolved(alert)
}

func TestRecordAlertAcknowledged(t *testing.T) {
	// Should not panic
	RecordAlertAcknowledged()
}

func TestRecordAlertSuppressed(t *testing.T) {
	// Should not panic with various reasons
	RecordAlertSuppressed("quiet_hours")
	RecordAlertSuppressed("rate_limit")
	RecordAlertSuppressed("duplicate")
}

func TestMetricVectors_NotNil(t *testing.T) {
	// Verify that metric vectors are properly initialized
	if AlertsActive == nil {
		t.Error("AlertsActive should not be nil")
	}
	if AlertsFiredTotal == nil {
		t.Error("AlertsFiredTotal should not be nil")
	}
	if AlertsResolvedTotal == nil {
		t.Error("AlertsResolvedTotal should not be nil")
	}
	if AlertsAcknowledgedTotal == nil {
		t.Error("AlertsAcknowledgedTotal should not be nil")
	}
	if AlertDurationSeconds == nil {
		t.Error("AlertDurationSeconds should not be nil")
	}
	if AlertsSuppressedTotal == nil {
		t.Error("AlertsSuppressedTotal should not be nil")
	}
	if AlertsRateLimitedTotal == nil {
		t.Error("AlertsRateLimitedTotal should not be nil")
	}
}

func TestAlertMetricsIncrements(t *testing.T) {
	alert := &alerts.Alert{
		ID:        "metrics-test",
		Level:     alerts.AlertLevelCritical,
		Type:      "unit_test_alert",
		StartTime: time.Now().Add(-time.Minute),
		LastSeen:  time.Now(),
	}

	fired := AlertsFiredTotal.WithLabelValues(string(alert.Level), alert.Type)
	resolved := AlertsResolvedTotal.WithLabelValues(alert.Type)

	firedBefore := testutil.ToFloat64(fired)
	resolvedBefore := testutil.ToFloat64(resolved)

	RecordAlertFired(alert)

	if testutil.ToFloat64(fired) != firedBefore+1 {
		t.Fatalf("expected fired counter increment")
	}

	RecordAlertResolved(alert)

	if testutil.ToFloat64(resolved) != resolvedBefore+1 {
		t.Fatalf("expected resolved counter increment")
	}

	ackBefore := testutil.ToFloat64(AlertsAcknowledgedTotal)
	RecordAlertAcknowledged()
	if testutil.ToFloat64(AlertsAcknowledgedTotal) != ackBefore+1 {
		t.Fatalf("expected acknowledged counter increment")
	}

	suppressed := AlertsSuppressedTotal.WithLabelValues("unit_test_reason")
	suppressedBefore := testutil.ToFloat64(suppressed)
	RecordAlertSuppressed("unit_test_reason")
	if testutil.ToFloat64(suppressed) != suppressedBefore+1 {
		t.Fatalf("expected suppressed counter increment")
	}
}

// The figures describe alerts, so they must not depend on whether a message was
// sent. Here delivery is not turned on yet.
func TestAlertMetricsFollowAnAlertThatIsNeverSent(t *testing.T) {
	alerts.SetMetricHooks(RecordAlertFired, RecordAlertResolved, RecordAlertSuppressed, RecordAlertAcknowledged)
	t.Cleanup(func() { alerts.SetMetricHooks(nil, nil, nil, nil) })
	m := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	const kind = "powered-off"
	active := func() (total float64) {
		t.Helper()
		families, err := prometheus.DefaultGatherer.Gather()
		if err != nil {
			t.Fatal(err)
		}
		for _, family := range families {
			if family.GetName() != "pulse_alerts_active" {
				continue
			}
			for _, sample := range family.Metric {
				if strings.Contains(sample.String(), kind) {
					total += sample.GetGauge().GetValue()
				}
			}
		}
		return total
	}
	fired := func() float64 {
		return testutil.ToFloat64(AlertsFiredTotal.WithLabelValues("warning", kind)) +
			testutil.ToFloat64(AlertsFiredTotal.WithLabelValues("critical", kind))
	}
	resolved := AlertsResolvedTotal.WithLabelValues(kind)
	firedBefore, resolvedBefore := fired(), testutil.ToFloat64(resolved)
	check := func(status string) {
		for range 5 {
			m.CheckGuest(models.VM{ID: "lab:pve1:100", Name: "db", Node: "pve1", Instance: "lab", VMID: 100,
				Type: "qemu", Status: status, LastSeen: time.Now()}, "lab")
		}
	}

	check("stopped")
	if open := len(m.GetActiveAlerts()); open != 1 {
		t.Fatalf("%d open alerts, want 1", open)
	}
	if active() != 1 || fired() != firedBefore+1 {
		t.Errorf("open alert: active %v, fired +%v, want 1 and +1", active(), fired()-firedBefore)
	}
	check("running")
	if active() != 0 || testutil.ToFloat64(resolved) != resolvedBefore+1 {
		t.Errorf("after recovery: active %v, resolved +%v, want 0 and +1", active(), testutil.ToFloat64(resolved)-resolvedBefore)
	}

	check("stopped")
	m.Stop()
	if active() != 0 {
		t.Errorf("a stopped manager still counts %v alerts", active())
	}
}
