package unified

import (
	"testing"
	"time"
)

// The bridge reads the finding it gets back without the store's lock while a
// repeat of the same alert may already be updating the stored one.
func TestUnifiedStore_ReturnedFindingIsNotEditedLater(t *testing.T) {
	store := NewUnifiedStore(DefaultAlertToFindingConfig())
	alert := func(level string, value float64) *SimpleAlertAdapter {
		now := time.Now()
		return &SimpleAlertAdapter{
			AlertIdentifier: "alert-1", AlertType: "cpu", AlertLevel: level,
			ResourceID: "vm-1", ResourceName: "web", Value: value, Threshold: 80,
			StartTime: now, LastSeen: now,
		}
	}

	created, _ := store.RecordAlert(alert("warning", 90))
	updated, _ := store.RecordAlert(alert("warning", 91))
	store.RecordAlert(alert("critical", 99))
	if created.Severity != SeverityWarning || created.Value != 90 {
		t.Fatalf("a repeat edited the finding returned at creation: %s %v", created.Severity, created.Value)
	}
	if updated.Severity != SeverityWarning || updated.Value != 91 {
		t.Fatalf("a repeat edited the finding returned for an update: %s %v", updated.Severity, updated.Value)
	}
}
