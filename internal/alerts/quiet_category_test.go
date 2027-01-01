package alerts

import "testing"

// Every kind of problem on a machine belongs to one of the "Suppress categories"
// boxes. Alerts about Pulse itself belong to none and always go out.
func TestCriticalAlertsBelongToAQuietHoursCategory(t *testing.T) {
	for category, types := range map[string][]string{
		"performance": {"cpu", "disk", "diskTemperature", "custom-sensor"},
		"storage":     {"usage", "zfs-pool-state", "disk-health", "raid", "storage-topology", "backup-age", "snapshot-age"},
		"offline": {"connectivity", "powered-off", "docker-host-offline", "docker-service-health", HostOfflineAlertType,
			ExternalProbeUnavailableAlertType, RequestedAppAlertType},
		"": {NotificationDeliveryAlertType, DeadManDeliveryAlertType, MetricsPersistenceAlertType, AlertSettingsAlertType},
	} {
		for _, kind := range types {
			if got := quietHoursCategoryForAlert(&Alert{Type: kind, Level: AlertLevelCritical}); got != category {
				t.Errorf("%s is in category %q, want %q", kind, got, category)
			}
		}
	}
}

// "Expected offline" on a machine covers its agent going silent.
func TestExpectedOfflineCoversAnAgentThatStopsReporting(t *testing.T) {
	if got := alertIntentSignalForRecord(&Alert{Type: HostOfflineAlertType}); got != string(AlertIntentSignalOffline) {
		t.Fatalf("signal = %q, want %q", got, AlertIntentSignalOffline)
	}
}
