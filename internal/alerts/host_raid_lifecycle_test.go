package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func newRAIDLifecycleManager(t *testing.T) *Manager {
	t.Helper()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.mu.Unlock()
	return m
}

func raidLifecycleHost(complete bool, arrays ...models.HostRAIDArray) models.Host {
	return models.Host{
		ID:                    "pve-raid",
		DisplayName:           "PVE RAID",
		Hostname:              "pve-raid",
		Status:                "online",
		LastSeen:              time.Now(),
		RAID:                  arrays,
		RAIDInventoryComplete: complete,
	}
}

func failedRAIDArray(device string) models.HostRAIDArray {
	return models.HostRAIDArray{
		Device:          device,
		Level:           "raid6",
		State:           "active, FAILED",
		RequiredDevices: 4,
		TotalDevices:    4,
		ActiveDevices:   1,
		FailedDevices:   3,
	}
}

func raidHealthStateID(hostID, device string) string {
	spec := "agent:" + hostID + "/raid:" + device
	return buildCanonicalStateID(spec, spec+"-health")
}

func requireRAIDAlert(t *testing.T, m *Manager, device string, want bool, step string) {
	t.Helper()
	_, exists := testLookupActiveAlert(t, m, raidHealthStateID("pve-raid", device))
	if exists != want {
		t.Fatalf("%s: %s RAID alert active = %v, want %v", step, device, exists, want)
	}
}

// #7015: an acknowledged alert for a retired md array was kept for as long as
// the host kept reporting. Three consecutive complete inventories without the
// array now release it.
func TestRetiredRAIDArrayAlertClearsAfterConfirmedCompleteInventories(t *testing.T) {
	t.Parallel()
	m := newRAIDLifecycleManager(t)

	m.CheckHost(raidLifecycleHost(true, failedRAIDArray("/dev/md0")))
	requireRAIDAlert(t, m, "md0", true, "failed array")
	alert, _ := testLookupActiveAlert(t, m, raidHealthStateID("pve-raid", "md0"))
	if alert.Level != AlertLevelCritical {
		t.Fatalf("failed raid6 alert level = %q, want critical", alert.Level)
	}
	if err := m.AcknowledgeAlert(alert.ID, "operator"); err != nil {
		t.Fatalf("AcknowledgeAlert() error = %v", err)
	}

	for i := 1; i < hostRAIDAbsenceConfirmations; i++ {
		m.CheckHost(raidLifecycleHost(true))
		requireRAIDAlert(t, m, "md0", true, "complete inventory before confirmation")
	}
	m.CheckHost(raidLifecycleHost(true))
	requireRAIDAlert(t, m, "md0", false, "confirmed retirement")

	m.mu.RLock()
	remaining := len(m.hostRAIDAbsences)
	m.mu.RUnlock()
	if remaining != 0 {
		t.Fatalf("hostRAIDAbsences retained %d entries after release", remaining)
	}

	// The array coming back failed is a new problem and alerts again.
	m.CheckHost(raidLifecycleHost(true, failedRAIDArray("/dev/md0")))
	requireRAIDAlert(t, m, "md0", true, "array returned failed")
}

// A report that cannot vouch for its inventory (collection failed, or an agent
// that predates the completeness flag) is not recovery evidence and restarts
// the confirmation sequence.
func TestRAIDAlertHeldWhenInventoryIsNotComplete(t *testing.T) {
	t.Parallel()
	m := newRAIDLifecycleManager(t)

	m.CheckHost(raidLifecycleHost(true, failedRAIDArray("/dev/md0")))
	requireRAIDAlert(t, m, "md0", true, "failed array")

	for i := 0; i < 10; i++ {
		m.CheckHost(raidLifecycleHost(false))
	}
	requireRAIDAlert(t, m, "md0", true, "ten unknown inventories")

	for i := 1; i < hostRAIDAbsenceConfirmations; i++ {
		m.CheckHost(raidLifecycleHost(true))
	}
	m.CheckHost(raidLifecycleHost(false))
	for i := 1; i < hostRAIDAbsenceConfirmations; i++ {
		m.CheckHost(raidLifecycleHost(true))
	}
	requireRAIDAlert(t, m, "md0", true, "unknown inventory broke the sequence")

	m.CheckHost(raidLifecycleHost(true))
	requireRAIDAlert(t, m, "md0", false, "uninterrupted confirmations")
}

// Retiring one of several arrays releases only that array's alert, and an
// array listed again before confirmation restarts its count.
func TestRetiringOneRAIDArrayKeepsTheOthers(t *testing.T) {
	t.Parallel()
	m := newRAIDLifecycleManager(t)

	m.CheckHost(raidLifecycleHost(true, failedRAIDArray("/dev/md0"), failedRAIDArray("/dev/md1")))
	requireRAIDAlert(t, m, "md0", true, "two failed arrays")
	requireRAIDAlert(t, m, "md1", true, "two failed arrays")

	for i := 1; i < hostRAIDAbsenceConfirmations; i++ {
		m.CheckHost(raidLifecycleHost(true, failedRAIDArray("/dev/md0")))
	}
	// md1 is listed again (for example it was briefly stopped).
	m.CheckHost(raidLifecycleHost(true, failedRAIDArray("/dev/md0"), failedRAIDArray("/dev/md1")))
	for i := 1; i < hostRAIDAbsenceConfirmations; i++ {
		m.CheckHost(raidLifecycleHost(true, failedRAIDArray("/dev/md0")))
	}
	requireRAIDAlert(t, m, "md1", true, "relisted array restarted its count")

	m.CheckHost(raidLifecycleHost(true, failedRAIDArray("/dev/md0")))
	requireRAIDAlert(t, m, "md1", false, "md1 retired")
	requireRAIDAlert(t, m, "md0", true, "md0 still present and failed")
}
