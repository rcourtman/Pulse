package memory

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	alertconfig "github.com/rcourtman/pulse-go-rewrite/internal/alerts/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestProviderIncidentSummaryDoesNotInventThreshold(t *testing.T) {
	for _, typ := range []string{"resource-incident", "backup-storage-incident", "cpu"} {
		change := unifiedresources.ResourceChange{Metadata: map[string]interface{}{
			unifiedresources.MetadataAlertType:      typ,
			unifiedresources.MetadataAlertLevel:     "warning",
			unifiedresources.MetadataAlertValue:     float64(0),
			unifiedresources.MetadataAlertThreshold: float64(0),
		}}
		want := "Alert triggered: " + typ + " (warning)"
		if got := incidentEventSummaryFromChange(change, IncidentEventAlertFired); got != want {
			t.Fatalf("%s: got %q, want %q", typ, got, want)
		}
	}
}

func TestIncidentSummaryUsesSourceConditionWithoutInventingComparison(t *testing.T) {
	for _, message := range []string{"Backup datastore is 90% full and protects seven workloads", "Free space fell below the configured minimum"} {
		change := unifiedresources.ResourceChange{Reason: message, Metadata: map[string]any{
			unifiedresources.MetadataAlertType:      "backup-storage-incident",
			unifiedresources.MetadataAlertMessage:   message,
			unifiedresources.MetadataAlertValue:     0.0,
			unifiedresources.MetadataAlertThreshold: 0.0,
		}}
		if got := incidentEventSummaryFromChange(change, IncidentEventAlertFired); got != message {
			t.Fatalf("got %q, want recorded condition %q", got, message)
		}
	}
}

func TestPackageRecoveryTimeline(t *testing.T) {
	const message = "library has 42 package updates pending, below the minimum of 43"
	for _, value := range []float64{0, 42, 43, 44} {
		want := "Alert resolved"
		if alertconfig.DevelopmentPackageAlerts && value < 43 {
			want = message
		}
		a := &alerts.Alert{Type: "package-updates", Value: value, Threshold: 43, Message: message}
		if got := alertResolvedEventSummary(a); got != want {
			t.Fatalf("stored event for %v: %s, want %s", value, got, want)
		}
		change := unifiedresources.ResourceChange{Metadata: map[string]any{
			unifiedresources.MetadataAlertType:      a.Type,
			unifiedresources.MetadataAlertValue:     a.Value,
			unifiedresources.MetadataAlertThreshold: a.Threshold,
			unifiedresources.MetadataAlertMessage:   a.Message,
		}}
		if got := incidentEventSummaryFromChange(change, IncidentEventAlertResolved); got != want {
			t.Fatalf("timeline for %v: %s, want %s", value, got, want)
		}
		delete(change.Metadata, unifiedresources.MetadataAlertValue)
		if got := incidentEventSummaryFromChange(change, IncidentEventAlertResolved); got != "Alert resolved" {
			t.Fatal("missing count became a recovery message")
		}
	}
}
