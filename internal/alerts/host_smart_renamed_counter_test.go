package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Older agents read an OCZ SSD's Host_Reads_GiB attribute as uncorrectable
// sectors. A newer agent leaves the count out but still reads the same table,
// so the false alert must not stay open for good.
func TestCheckHostClosesFalseUncorrectableAlertAfterAgentUpdate(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	gigabytesRead, hours := int64(23514), int64(30125)
	host := models.Host{
		ID: "tower-host", Hostname: "tower",
		Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{
			Device: "/dev/sdc", Model: "OCZ-VERTEX4", Serial: "OCZ-0123ABCD", Type: "sata", Health: "PASSED",
			Attributes: &models.SMARTAttributes{PowerOnHours: &hours, OfflineUncorrectable: &gigabytesRead},
		}}},
	}
	alertID := buildCanonicalStateID("agent:tower-host/disk:sdc", "agent:tower-host/disk:sdc-disk-health")
	m.CheckHost(host)
	testRequireActiveAlert(t, m, alertID)

	host.Sensors.SMART[0].Attributes = nil
	m.CheckHost(host)
	testRequireActiveAlert(t, m, alertID)

	host.Sensors.SMART[0].Attributes = &models.SMARTAttributes{PowerOnHours: &hours}
	m.CheckHost(host)
	if testHasActiveAlert(t, m, alertID) {
		t.Fatal("alert stayed open although the attribute table was read without the count")
	}
}
