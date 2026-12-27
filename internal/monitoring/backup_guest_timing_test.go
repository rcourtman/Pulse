package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// Tests for the fallback parser intentionally discard unqualified clock lines.
func parseVzdumpJobLog(job models.BackupTask, upid string, lines []proxmox.TaskLogLine) []models.BackupTask {
	tasks, _ := parseVzdumpGuestSections(job, upid, lines)
	return tasks
}

type clockedBackupClient struct {
	*jobBackupTaskClient
	zone  *time.Location
	reads int
}

func (c *clockedBackupClient) GetNodeTimeZone(context.Context, string) (*time.Location, error) {
	c.reads++
	return c.zone, nil
}

func TestScheduledGuestClock(t *testing.T) {
	zone, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 7, 4, 1, 0, 0, 0, time.UTC)
	client := &clockedBackupClient{jobBackupTaskClient: &jobBackupTaskClient{
		task: proxmox.Task{UPID: testJobUPID, Node: "pve1", Type: "vzdump", Status: "error", StartTime: start.Unix(), EndTime: start.Add(time.Minute).Unix()},
		logLines: testLogLines(
			"INFO: Starting Backup of VM 101 (qemu)",
			"INFO: Backup started at 2026-07-04 02:00:05",
			"INFO: Finished Backup of VM 101 (00:00:12)",
			"INFO: Backup finished at 2026-07-04 02:00:17",
			"INFO: Starting Backup of VM 102 (lxc)",
			"INFO: Backup started at 2026-07-04 02:00:19",
			"ERROR: Backup of VM 102 failed - backup failed",
			"INFO: Failed at 2026-07-04 02:00:28",
			"TASK ERROR: job errors",
		),
	}}
	m := &Monitor{state: models.NewState()}
	poll := func() []models.BackupTask {
		m.pollBackupTasks(context.Background(), "pve-test", client)
		tasks := m.state.GetSnapshot().PVEBackups.BackupTasks
		if len(tasks) != 3 {
			t.Fatalf("got %d tasks", len(tasks))
		}
		return tasks
	}
	for _, task := range poll() {
		if task.GuestTimingRecorded {
			t.Fatal("missing zone used")
		}
	}
	client.zone = zone
	for range 2 {
		for _, task := range poll() {
			if task.VMID == 0 {
				continue
			}
			a, b := 5, 17
			if task.VMID == 102 {
				a, b = 19, 28
			}
			if !task.GuestTimingRecorded || !task.StartTime.Equal(start.Add(time.Duration(a)*time.Second)) || !task.EndTime.Equal(start.Add(time.Duration(b)*time.Second)) {
				t.Errorf("unexpected guest timing %+v", task)
			}
		}
	}
	if client.reads != 2 || client.logRequests != 1 {
		t.Fatalf("zone reads %d, logs %d", client.reads, client.logRequests)
	}
}

func TestGuestClockRejectsAmbiguousEvidence(t *testing.T) {
	zone, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC)
	job := models.BackupTask{StartTime: start, EndTime: start.Add(2 * time.Hour)}
	if !backupWallTime("2026-10-25 01:10:00", zone, job).IsZero() {
		t.Error("repeated hour accepted")
	}
	job.EndTime = start.Add(30 * time.Minute)
	if !backupWallTime("2026-10-25 01:10:00", zone, job).Equal(start.Add(10 * time.Minute)) {
		t.Error("unique instant rejected")
	}
	for _, value := range []string{"2026-10-25 01:31:00", "2026-10-25 01:30:00.01", "invalid"} {
		if !backupWallTime(value, zone, job).IsZero() {
			t.Error(value)
		}
	}
	job.StartTime = time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC)
	job.EndTime = job.StartTime.Add(2 * time.Hour)
	if !backupWallTime("2026-03-29 01:10:00", zone, job).IsZero() {
		t.Error("nonexistent hour accepted")
	}
	lines := testLogLines("INFO: Starting Backup of VM 100 (lxc)", "INFO: Backup started at 2026-03-29 00:04:00", "INFO: Finished Backup of VM 100 (0:00:11)", "INFO: Backup finished at 2026-03-29 00:04:10", "TASK OK")
	tasks, clocks := parseVzdumpGuestSections(job, testJobUPID, lines)
	qualifyGuestTiming(job, clocks, tasks, func(string) *time.Location { return zone })
	if tasks[0].GuestTimingRecorded {
		t.Fatal("conflicting duration admitted")
	}
	_, clocks = parseVzdumpGuestSections(job, testJobUPID, append(lines, lines...))
	if len(clocks) != 0 {
		t.Error("duplicate markers accepted")
	}
}

// A job that ends in warnings names no guest in its status. The log does.
func TestVzdumpWarningsStayWithTheirGuest(t *testing.T) {
	start := time.Date(2026, 7, 4, 1, 0, 0, 0, time.UTC)
	job := models.BackupTask{Instance: "lab", Node: "pve1", Type: "vzdump", Status: "WARNINGS: 2", StartTime: start, EndTime: start.Add(time.Minute)}
	lines := testLogLines(
		"INFO: Starting Backup of VM 101 (qemu)",
		"INFO: Finished Backup of VM 101 (00:00:10)",
		"INFO: Starting Backup of VM 102 (lxc)",
		"WARN: skipped a mount point",
		"WARN: could not freeze the filesystem",
		"INFO: Finished Backup of VM 102 (00:00:10)",
		"INFO: Starting Backup of VM 103 (qemu)",
		"WARN: slow storage",
		"ERROR: Backup of VM 103 failed - no space left",
		"INFO: Starting Backup of VM 104 (qemu)",
		"INFO: Finished Backup of VM 104 (00:00:10)",
		"WARN: uploading backup task log failed",
		"INFO: Backup job finished with errors",
		"WARN: job note after the guests",
		"TASK WARNINGS: 5",
	)
	tasks := parseVzdumpJobLog(job, testJobUPID, lines)
	want := []string{"OK", "WARNINGS: 2", "error", "WARNINGS: 1"}
	if len(tasks) != len(want) {
		t.Fatalf("got %d guests, want %d", len(tasks), len(want))
	}
	for i, task := range tasks {
		if task.Status != want[i] {
			t.Errorf("guest %d status = %q, want %q", task.VMID, task.Status, want[i])
		}
	}
	if !backupGuestLogComplete(job, lines, tasks) {
		t.Error("a guest that ended with warnings has a verdict, so the log is complete")
	}
}

// Proxmox refuses some guests, such as a stop-mode backup of an HA guest,
// before it logs their start. A hook warning after that is not about the guest
// that finished just before.
func TestVzdumpWarningsAfterAnUnstartedFailureSpareThePreviousGuest(t *testing.T) {
	start := time.Date(2026, 7, 4, 1, 0, 0, 0, time.UTC)
	job := models.BackupTask{Instance: "lab", Node: "pve1", Type: "vzdump", Status: "job errors", StartTime: start, EndTime: start.Add(time.Minute)}
	lines := testLogLines(
		"INFO: Starting Backup of VM 101 (qemu)",
		"INFO: Finished Backup of VM 101 (00:00:10)",
		"INFO: Backup finished at 2026-07-04 01:00:10",
		"ERROR: Backup of VM 102 failed - Cannot execute a backup with stop mode on a HA managed and enabled Service. Use snapshot mode or disable the Service.",
		"INFO: Failed at 2026-07-04 01:00:10",
		"WARN: command '/usr/local/bin/hook.sh backup-abort stop 102' failed: exit code 1",
		"INFO: Backup job finished with errors",
		"TASK ERROR: job errors",
	)
	tasks := parseVzdumpJobLog(job, testJobUPID, lines)
	if len(tasks) != 2 || tasks[0].Status != "OK" || tasks[1].Status != "error" {
		t.Fatalf("guests = %+v, want 101 OK and 102 error", tasks)
	}
}
