package alerts

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

const replicationTestGuestID = "site-a:node1:100"

func replicationTestJob(failures int) models.ReplicationJob {
	lastGood := time.Date(2026, 12, 30, 4, 15, 0, 0, time.UTC)
	job := models.ReplicationJob{
		ID: "site-a-100-0", Instance: "site-a", JobID: "100-0", GuestID: 100, GuestName: "web", GuestType: "qemu",
		GuestNode: "node1", SourceNode: "node1", TargetNode: "node2", Enabled: true,
		LastSyncStatus: "ok", LastSyncTime: &lastGood, FailCount: failures,
	}
	if failures > 0 {
		job.LastSyncStatus = "error"
		job.Error = "command 'zfs send'\n failed: exit code 255"
	}
	return job
}

func replicationTestGuests(tags ...string) map[string]GuestLookup {
	return map[string]GuestLookup{replicationTestGuestID: {
		ResourceID: replicationTestGuestID, Name: "web", Instance: "site-a", Node: "node1", Type: "qemu", VMID: 100, Tags: tags,
	}}
}

func activeReplicationAlerts(m *Manager) []Alert {
	var found []Alert
	for _, alert := range m.GetActiveAlerts() {
		if alert.Type == ReplicationFailedAlertType {
			found = append(found, alert)
		}
	}
	return found
}

func requireReplicationAlerts(t *testing.T, m *Manager, want int, when string) []Alert {
	t.Helper()
	found := activeReplicationAlerts(m)
	if len(found) != want {
		t.Fatalf("%s: %d replication alerts, want %d: %+v", when, len(found), want, found)
	}
	return found
}

func checkReplication(m *Manager, guests map[string]GuestLookup, jobs ...models.ReplicationJob) {
	m.CheckReplicationJobs("site-a", jobs, guests)
}

func TestReplicationAlertWaitsForASecondFailureAndClearsOnSync(t *testing.T) {
	m := newTestManager(t)
	guests := replicationTestGuests()

	checkReplication(m, guests, replicationTestJob(1))
	checkReplication(m, guests, replicationTestJob(1))
	requireReplicationAlerts(t, m, 0, "one failure, however often it is read")

	checkReplication(m, guests, replicationTestJob(2))
	alert := requireReplicationAlerts(t, m, 1, "two failures in a row")[0]
	if alert.Level != AlertLevelWarning || alert.ResourceID != replicationTestGuestID || alert.Node != "node1" || alert.Value != 2 || alert.Threshold != 0 {
		t.Fatalf("alert = %+v", alert)
	}
	for _, want := range []string{"VM 'web'", "Replication to node2 failed 2 times in a row", "Last good sync: Dec 30, 2026", "Proxmox error: command 'zfs send' failed: exit code 255"} {
		if !strings.Contains(alert.Message, want) {
			t.Errorf("message %q does not say %q", alert.Message, want)
		}
	}

	checkReplication(m, guests, replicationTestJob(5))
	later := requireReplicationAlerts(t, m, 1, "still failing")[0]
	if !later.StartTime.Equal(alert.StartTime) || !strings.Contains(later.Message, "failed 5 times") {
		t.Fatalf("ongoing failure = %+v, want the same alert with the new count", later)
	}

	checkReplication(m, guests, replicationTestJob(0))
	requireReplicationAlerts(t, m, 0, "after a good sync")
}

func TestReplicationAlertNeedsAReadableStatus(t *testing.T) {
	unread := replicationTestJob(0)
	unread.LastSyncStatus = ""
	uncounted := replicationTestJob(2)
	uncounted.FailCount = 0
	for name, tc := range map[string]struct {
		job    models.ReplicationJob
		guests map[string]GuestLookup
	}{
		"status not read":      {unread, replicationTestGuests()},
		"error without count":  {uncounted, replicationTestGuests()},
		"guest not listed yet": {replicationTestJob(4), nil},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestManager(t)
			checkReplication(m, tc.guests, tc.job)
			requireReplicationAlerts(t, m, 0, "nothing confirmed")

			checkReplication(m, replicationTestGuests(), replicationTestJob(2))
			checkReplication(m, tc.guests, tc.job)
			requireReplicationAlerts(t, m, 1, "nothing confirmed after an alert")
		})
	}
}

func TestReplicationAlertEndsWithItsJob(t *testing.T) {
	disabled := replicationTestJob(3)
	disabled.Enabled = false
	removing := replicationTestJob(3)
	removing.RemoveJob = "full"
	for name, jobs := range map[string][]models.ReplicationJob{
		"deleted": nil, "disabled": {disabled}, "being removed": {removing},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestManager(t)
			checkReplication(m, replicationTestGuests(), jobs...)
			requireReplicationAlerts(t, m, 0, "before")
			checkReplication(m, replicationTestGuests(), replicationTestJob(3))
			requireReplicationAlerts(t, m, 1, "failing")
			checkReplication(m, replicationTestGuests(), jobs...)
			requireReplicationAlerts(t, m, 0, "after")
		})
	}
}

func TestReplicationAlertsAreSeparatePerJobAndConnection(t *testing.T) {
	m := newTestManager(t)
	second := replicationTestJob(2)
	second.ID, second.JobID, second.TargetNode = "site-a-100-1", "100-1", "node3"
	checkReplication(m, replicationTestGuests(), replicationTestJob(2), second)
	requireReplicationAlerts(t, m, 2, "two failing jobs on one guest")

	m.CheckReplicationJobs("site-b", nil, nil)
	requireReplicationAlerts(t, m, 2, "another connection has no jobs")

	checkReplication(m, replicationTestGuests(), replicationTestJob(0), second)
	if left := requireReplicationAlerts(t, m, 1, "one job recovered")[0]; !strings.Contains(left.Message, "node3") {
		t.Fatalf("remaining alert = %q", left.Message)
	}
}

func TestReplicationAlertHonoursGuestAlertSettings(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*AlertConfig)
		tags   []string
	}{
		"all guests off": {change: func(c *AlertConfig) { c.DisableAllGuests = true }},
		"this guest off": {change: func(c *AlertConfig) {
			c.Overrides = map[string]ThresholdConfig{replicationTestGuestID: {Disabled: true}}
		}},
		"ignored prefix": {change: func(c *AlertConfig) { c.IgnoredGuestPrefixes = []string{"web"} }},
		"no-alerts tag":  {tags: []string{"pulse-no-alerts"}},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestManager(t)
			checkReplication(m, replicationTestGuests(), replicationTestJob(2))
			requireReplicationAlerts(t, m, 1, "before the setting")

			m.UpdateConfig(m.GetConfig())
			requireReplicationAlerts(t, m, 1, "after an unrelated save")

			if tc.change != nil {
				config := m.GetConfig()
				tc.change(&config)
				m.UpdateConfig(config)
				requireReplicationAlerts(t, m, 0, "as soon as the setting is saved")
			}
			checkReplication(m, replicationTestGuests(tc.tags...), replicationTestJob(3))
			requireReplicationAlerts(t, m, 0, "at the next check")
		})
	}

	m := newTestManager(t)
	checkReplication(m, replicationTestGuests("pulse-monitor-only"), replicationTestJob(2))
	if alert := requireReplicationAlerts(t, m, 1, "monitor only")[0]; alert.Metadata["monitorOnly"] != true {
		t.Fatalf("monitor-only metadata = %v", alert.Metadata["monitorOnly"])
	}
}

func TestReplicationAlertOutlivesAStoppedGuestButNotItsNode(t *testing.T) {
	m := newTestManager(t)
	checkReplication(m, replicationTestGuests(), replicationTestJob(2))

	m.CheckGuest(models.VM{ID: replicationTestGuestID, VMID: 100, Name: "web", Node: "node1", Instance: "site-a", Type: "qemu", Status: "stopped"}, "site-a")
	requireReplicationAlerts(t, m, 1, "guest stopped")
	m.CheckGuest(models.VM{ID: replicationTestGuestID, VMID: 100, Name: "web", Node: "node1", Instance: "site-a", Type: "qemu", Status: "running"}, "site-a")
	requireReplicationAlerts(t, m, 1, "guest running")

	m.CleanupAlertsForPolledNodes("site-a", map[string]bool{"node1": true, "node2": true}, map[string]bool{"node1": true, "node2": true})
	requireReplicationAlerts(t, m, 1, "node still listed")

	m.CleanupAlertsForPolledNodes("site-a", map[string]bool{"node2": true}, map[string]bool{"node2": true})
	requireReplicationAlerts(t, m, 0, "node removed")
}

func TestReplicationAlertFollowsAGuestToItsNewNode(t *testing.T) {
	m := newTestManager(t)
	checkReplication(m, replicationTestGuests(), replicationTestJob(2))
	before := requireReplicationAlerts(t, m, 1, "before the move")[0]

	moved := replicationTestJob(3)
	moved.GuestNode, moved.SourceNode, moved.TargetNode = "node2", "node2", "node1"
	const movedID = "site-a:node2:100"
	checkReplication(m, map[string]GuestLookup{movedID: {ResourceID: movedID, Name: "web", Instance: "site-a", Node: "node2", Type: "qemu", VMID: 100}}, moved)
	after := requireReplicationAlerts(t, m, 1, "after the move")[0]
	if after.ResourceID != movedID || !after.StartTime.Equal(before.StartTime) {
		t.Fatalf("moved alert = %s since %s, want %s since %s", after.ResourceID, after.StartTime, movedID, before.StartTime)
	}
}

func TestReplicationAlertSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	first := NewManagerWithDataDir(dir)
	checkReplication(first, replicationTestGuests(), replicationTestJob(2))
	before := requireReplicationAlerts(t, first, 1, "before the restart")[0]
	if err := first.SaveActiveAlerts(); err != nil {
		t.Fatal(err)
	}
	first.Stop()

	second := NewManagerWithDataDir(dir)
	t.Cleanup(second.Stop)
	// Jobs can be read before the guests are listed again.
	checkReplication(second, nil, replicationTestJob(2))
	requireReplicationAlerts(t, second, 1, "first check after the restart")
	checkReplication(second, replicationTestGuests(), replicationTestJob(2))
	if after := requireReplicationAlerts(t, second, 1, "guests listed again")[0]; !after.StartTime.Equal(before.StartTime) {
		t.Fatalf("alert started %s, want %s", after.StartTime, before.StartTime)
	}
	checkReplication(second, replicationTestGuests(), replicationTestJob(0))
	requireReplicationAlerts(t, second, 0, "after a good sync")
}
