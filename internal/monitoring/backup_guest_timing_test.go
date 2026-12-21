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
