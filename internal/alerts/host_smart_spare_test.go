package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// An updated agent leaves out the spare of a drive that does not keep one
// (#7379). The alert its earlier 0% raised has to clear with it.
func TestNVMeSpareAlertClearsWhenTheDriveKeepsNoSpare(t *testing.T) {
	m := newTestManager(t)
	zero, used := 0, 1
	report := func(spare *int) int {
		m.CheckHost(models.Host{ID: "h", Hostname: "h", Status: "online", LastSeen: time.Now(),
			Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{Device: "/dev/nvme0n1", Serial: "S1", Type: "nvme", Health: "PASSED",
				Attributes: &models.SMARTAttributes{AvailableSpare: spare, PercentageUsed: &used}}}}})
		return len(m.GetActiveAlerts())
	}
	raised := 0
	for i := 0; i < 4; i++ {
		raised = report(&zero)
	}
	if raised == 0 {
		t.Fatal("an exhausted spare raised no alert")
	}
	left := raised
	for i := 0; i < 4; i++ {
		left = report(nil)
	}
	if left != 0 {
		t.Fatalf("%d alerts left after the drive stopped reporting a spare", left)
	}
}
