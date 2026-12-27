package ai

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
)

type verifyEvidenceBackups struct{ tasks []models.BackupTask }

func (b verifyEvidenceBackups) GetBackups() models.Backups {
	return models.Backups{PVE: models.PVEBackups{BackupTasks: b.tasks}}
}
func (verifyEvidenceBackups) GetPBSInstances() []models.PBSInstance { return nil }

// verifyEvidenceNoAgents is an estate whose disks Proxmox reports and no host
// agent does.
type verifyEvidenceNoAgents struct{}

func (verifyEvidenceNoAgents) GetHosts() []*unifiedresources.HostView { return nil }

func verifyEvidencePatrol(t *testing.T, state models.StateSnapshot, tasks []models.BackupTask) *PatrolService {
	t.Helper()
	svc := NewService(config.NewConfigPersistence(t.TempDir()), nil)
	svc.SetChatService(&mockChatService{executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{
		BackupProvider:     verifyEvidenceBackups{tasks: tasks},
		DiskHealthProvider: verifyEvidenceNoAgents{},
	})})
	return NewPatrolService(svc, &mockStateProvider{state: state})
}

// A failed backup is over when a backup worked, and not because no failed task
// was found for a guest that was looked up by its resource ID.
func TestVerifyBackupFailedNeedsABackupThatWorked(t *testing.T) {
	t.Parallel()
	now := time.Now()
	task := func(instance string, vmid int, status string, age time.Duration) models.BackupTask {
		return models.BackupTask{
			ID: instance + status + age.String(), Instance: instance, Node: "pve1", Type: "vzdump", VMID: vmid, Status: status,
			StartTime: now.Add(-age - time.Minute), EndTime: now.Add(-age),
		}
	}
	const failed = "job errors"
	for _, tc := range []struct {
		name       string
		resourceID string
		tasks      []models.BackupTask
		lastBackup time.Time
		verified   bool
		unknown    bool
	}{
		{name: "still failing", resourceID: "lab:pve1:101", tasks: []models.BackupTask{task("lab", 101, failed, time.Hour)}},
		{name: "weekly job that failed four days ago", resourceID: "lab:pve1:101", tasks: []models.BackupTask{task("lab", 101, failed, 96*time.Hour)}},
		{name: "worked before it failed", resourceID: "lab:pve1:101", tasks: []models.BackupTask{task("lab", 101, "OK", 25*time.Hour), task("lab", 101, failed, time.Hour)}, lastBackup: now.Add(-25 * time.Hour)},
		{name: "worked after it failed", resourceID: "lab:pve1:101", tasks: []models.BackupTask{task("lab", 101, failed, 25*time.Hour), task("lab", 101, "OK", time.Hour)}, verified: true},
		{name: "worked with warnings after it failed", resourceID: "lab:pve1:101", tasks: []models.BackupTask{task("lab", 101, failed, 25*time.Hour), task("lab", 101, "WARNINGS: 1", time.Hour)}, verified: true},
		{name: "next attempt still running", resourceID: "lab:pve1:101", tasks: []models.BackupTask{task("lab", 101, "VM 101 is running", 25*time.Hour), task("lab", 101, "running", time.Minute)}},
		{name: "another job wrote a backup since", resourceID: "lab:pve1:101", tasks: []models.BackupTask{task("lab", 101, failed, 25*time.Hour)}, lastBackup: now.Add(-time.Hour), verified: true},
		{name: "only the other cluster's guest worked", resourceID: "lab:pve1:101", tasks: []models.BackupTask{task("lab", 101, failed, 25*time.Hour), task("office", 101, "OK", time.Hour)}},
		{name: "no task collected", resourceID: "lab:pve1:101", unknown: true},
		{name: "guest gone", resourceID: "lab:pve1:999", tasks: []models.BackupTask{task("lab", 101, "OK", time.Hour)}, unknown: true},
		{name: "node with one guest failing", resourceID: "node/pve1", tasks: []models.BackupTask{task("lab", 101, "OK", time.Hour), task("lab", 102, failed, time.Hour)}},
		{name: "node with every guest working", resourceID: "node/pve1", tasks: []models.BackupTask{task("lab", 101, "OK", time.Hour), task("lab", 102, "OK", time.Hour)}, verified: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps := verifyEvidencePatrol(t, models.StateSnapshot{
				Nodes: []models.Node{{ID: "node/pve1", Name: "pve1", Status: "online"}},
				VMs:   []models.VM{{ID: "lab:pve1:101", VMID: 101, Name: "gitea", Node: "pve1", Instance: "lab", Status: "running", LastBackup: tc.lastBackup}},
			}, tc.tasks)
			finding := &Finding{
				ID: "backup", Key: "backup-failed", Severity: FindingSeverityWarning, Category: FindingCategoryBackup,
				ResourceID: tc.resourceID, ResourceName: "gitea", ResourceType: "vm", Title: "Backup failed", DetectedAt: now.Add(-time.Hour),
			}
			ps.findings.Add(finding)
			verified, err := ps.VerifyFixResolved(context.Background(), finding.ResourceID, finding.ResourceType, finding.Key, finding.ID)
			if unknown := errors.Is(err, aicontracts.ErrVerificationUnknown); verified != tc.verified || unknown != tc.unknown || (err != nil && !unknown) {
				t.Fatalf("verified=%t err=%v, want verified=%t unknown=%t", verified, err, tc.verified, tc.unknown)
			}
		})
	}
}

// Proxmox reports a failed disk without a host agent. The model saying that it
// recovered doesn't close the finding while the disk still fails its check.
func TestModelCannotResolveADiskThatStillFails(t *testing.T) {
	t.Parallel()
	pending := &models.SMARTAttributes{PendingSectors: new(int64)}
	*pending.PendingSectors = 8
	moved := &models.SMARTAttributes{ReallocatedSectors: new(int64)}
	*moved.ReallocatedSectors = 8
	for _, tc := range []struct {
		name     string
		disks    []models.PhysicalDisk
		resolved bool
	}{
		{name: "failed", disks: []models.PhysicalDisk{{ID: "disk-1", Node: "pve1", DevPath: "/dev/sda", Model: "WD40", Health: "FAILED"}}},
		{name: "passes with pending sectors", disks: []models.PhysicalDisk{{ID: "disk-1", Node: "pve1", DevPath: "/dev/sda", Model: "WD40", Health: "PASSED", SmartAttributes: pending}}},
		{name: "no reading", disks: []models.PhysicalDisk{{ID: "disk-1", Node: "pve1", DevPath: "/dev/sda", Model: "WD40", Health: "UNKNOWN"}}},
		{name: "passes, old reallocated sectors", disks: []models.PhysicalDisk{{ID: "disk-1", Node: "pve1", DevPath: "/dev/sda", Model: "WD40", Health: "PASSED", SmartAttributes: moved}}, resolved: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := models.StateSnapshot{
				Nodes:         []models.Node{{ID: "node/pve1", Name: "pve1", Status: "online"}},
				PhysicalDisks: tc.disks,
			}
			ps := verifyEvidencePatrol(t, state, nil)
			ps.findings.Add(&Finding{
				ID: "disk", Key: "smart-failure", Severity: FindingSeverityCritical, Category: FindingCategoryReliability,
				ResourceID: "disk-1", ResourceName: "WD40", ResourceType: "physical_disk", Title: "Disk is failing",
			})
			adapter := newPatrolFindingCreatorAdapterState(ps, newPatrolRuntimeState(state))
			err := adapter.AssessFinding(tools.PatrolFindingAssessmentInput{FindingID: "disk", Verdict: "resolved", Evidence: "no failure seen", Reason: "looks fine"})
			if stored := ps.findings.Get("disk"); (err == nil) != tc.resolved || (stored.ResolvedAt != nil) != tc.resolved {
				t.Fatalf("resolved=%t err=%v, want resolved=%t", stored.ResolvedAt != nil, err, tc.resolved)
			}
		})
	}
}
