package monitoring

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// For an S3 datastore PBS reports the disk that holds its local cache, not the
// bucket, and says so with backend-type (PBS 4.2).
func TestPBSS3DatastoreCapacityIsItsLocalCache(t *testing.T) {
	state := pollPBSReadings(t, `{"data":[{"store":"main","comment":null,"mount-status":"nonremovable"}]}`,
		`{"data":{"total":1000,"used":960,"avail":40,"backend-type":"s3"}}`)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(state)
	checked := 0
	for _, resource := range registry.List() {
		switch {
		case resource.PBS != nil:
			checked++
			if len(resource.PBS.Datastores) != 1 || resource.PBS.Datastores[0].BackendType != "s3" {
				t.Errorf("published datastores = %+v, want the s3 backend named", resource.PBS.Datastores)
			}
		case resource.Type == unifiedresources.ResourceTypeStorage:
			checked++
			if resource.Storage.BackendType != "s3" {
				t.Errorf("storage backend = %q, want s3", resource.Storage.BackendType)
			}
			if resource.Storage.Risk == nil || len(resource.Storage.Risk.Reasons) != 1 {
				t.Fatalf("risk = %+v, want one capacity reason", resource.Storage.Risk)
			}
			if got := resource.Storage.Risk.Reasons[0].Summary; !strings.Contains(got, "local cache") {
				t.Errorf("capacity reason = %q, want it to name the local cache", got)
			}
		}
	}
	if checked != 2 {
		t.Errorf("checked %d resources, want the server and its datastore", checked)
	}
}

// PBS hides its own fill estimate for these datastores.
func TestPBSS3DatastoreCacheHasNoFillForecast(t *testing.T) {
	for _, tc := range []struct {
		backend string
		want    int
	}{{`,"backend-type":"filesystem"`, 1}, {``, 1}, {`,"backend-type":"s3"`, 0}} {
		manager := alerts.NewManagerWithDataDir(t.TempDir())
		t.Cleanup(manager.Stop)
		manager.UpdateConfig(alerts.AlertConfig{Enabled: true, ActivationState: alerts.ActivationActive,
			TimeThresholds: map[string]int{"storage": 0},
			StorageDefault: alerts.HysteresisThreshold{Trigger: 95, Clear: 90}})
		pollPBSReadings(t, `{"data":[{"store":"main","comment":null}]}`,
			`{"data":{"total":1000,"used":800,"avail":200`+tc.backend+`}}`, func(m *Monitor) {
				m.alertManager = manager
				m.metricsHistory = NewMetricsHistory(100000, 40*24*time.Hour)
				now := time.Now()
				for hour := 7 * 24; hour > 0; hour-- {
					m.metricsHistory.AddStorageMetric("pbs-pbs/main", "usage", 80-float64(hour)*0.25, now.Add(-time.Duration(hour)*time.Hour))
				}
			})
		if got := manager.GetActiveAlerts(); len(got) != tc.want {
			t.Errorf("backend %q: alerts = %+v, want %d fill forecast", tc.backend, got, tc.want)
		}
	}
}
