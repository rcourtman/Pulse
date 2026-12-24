package proxmoxmapper

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestSubjectResourceIDPrefersCanonicalIdentityAndFallsBackToSourceIdentity(t *testing.T) {
	t.Parallel()

	resourceType := unifiedresources.ResourceTypeVM
	sourceID := "pve-main:pve-a:100"
	// A node-scoped source triple falls back to the node-independent guest
	// derivation so registry-miss rows key identically to the live resource.
	fallback := unifiedresources.ProxmoxGuestCanonicalID(resourceType, "pve-main", 100)

	tests := []struct {
		name       string
		resourceID string
		sourceID   string
		want       string
	}{
		{
			name:       "canonical resource identity",
			resourceID: " vm-canonical ",
			sourceID:   sourceID,
			want:       "vm-canonical",
		},
		{
			name:     "provider source fallback",
			sourceID: " " + sourceID + " ",
			want:     fallback,
		},
		{
			name: "missing identity",
			want: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := subjectResourceID(resourceType, test.resourceID, test.sourceID); got != test.want {
				t.Fatalf("subjectResourceID() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestFromPVEGuestSnapshots_Empty(t *testing.T) {
	result := FromPVEGuestSnapshots(nil, nil)
	if result != nil {
		t.Errorf("FromPVEGuestSnapshots(nil, nil) = %v, want nil", result)
	}

	result = FromPVEGuestSnapshots([]models.GuestSnapshot{}, nil)
	if result != nil && len(result) != 0 {
		t.Errorf("FromPVEGuestSnapshots([], nil) = %v, want nil or empty", result)
	}
}

func TestFromPVEGuestSnapshots_Single(t *testing.T) {
	snapshots := []models.GuestSnapshot{
		{
			ID:        "snapshot-1",
			VMID:      100,
			Node:      "pve1",
			Instance:  "pve-cluster",
			Name:      "web-server",
			Type:      "qemu",
			Time:      time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC),
			SizeBytes: 1024,
		},
	}

	result := FromPVEGuestSnapshots(snapshots, nil)

	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}

	p := result[0]
	if p.Provider != recovery.ProviderProxmoxPVE {
		t.Errorf("Provider = %v, want %v", p.Provider, recovery.ProviderProxmoxPVE)
	}
	if p.Kind != recovery.KindSnapshot {
		t.Errorf("Kind = %v, want %v", p.Kind, recovery.KindSnapshot)
	}
	if p.Mode != recovery.ModeSnapshot {
		t.Errorf("Mode = %v, want %v", p.Mode, recovery.ModeSnapshot)
	}
	if p.Outcome != recovery.OutcomeSuccess {
		t.Errorf("Outcome = %v, want %v", p.Outcome, recovery.OutcomeSuccess)
	}
	if p.Details == nil {
		t.Error("expected Details to be set")
	}
}

func TestFromPVEGuestSnapshots_WithGuestInfo(t *testing.T) {
	snapshots := []models.GuestSnapshot{
		{
			ID:       "snapshot-1",
			VMID:     100,
			Node:     "pve1",
			Instance: "pve-cluster",
			Name:     "web-server",
			Type:     "qemu",
			Time:     time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC),
		},
	}

	guestInfoByKey := map[string]GuestInfo{
		"pve-cluster|pve1|100": {
			ResourceID:   "vm-unified-resource-1",
			SourceID:     "pve-cluster:pve1:100",
			ResourceType: unifiedresources.ResourceTypeVM,
			Name:         "web-server",
		},
	}

	result := FromPVEGuestSnapshots(snapshots, guestInfoByKey)

	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}

	p := result[0]
	if got, want := p.SubjectResourceID, "vm-unified-resource-1"; got != want {
		t.Fatalf("SubjectResourceID = %q, want canonical resource ID %q", got, want)
	}
	if p.SubjectRef == nil || p.SubjectRef.ID != "pve-cluster:pve1:100" {
		t.Fatalf("SubjectRef = %#v, want provider-native source ID", p.SubjectRef)
	}
}

func TestFromPVEStorageBackups_Empty(t *testing.T) {
	result := FromPVEStorageBackups(nil, nil)
	if result != nil {
		t.Errorf("FromPVEStorageBackups(nil, nil) = %v, want nil", result)
	}

	result = FromPVEStorageBackups([]models.StorageBackup{}, nil)
	if result != nil && len(result) != 0 {
		t.Errorf("FromPVEStorageBackups([], nil) = %v, want nil or empty", result)
	}
}

func TestFromPVEStorageBackups_Single(t *testing.T) {
	backups := []models.StorageBackup{
		{
			ID:       "backup-1",
			VMID:     100,
			Node:     "pve1",
			Instance: "pve-cluster",
			Storage:  "local",
			Type:     "qemu",
			Time:     time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC),
			Size:     2048,
		},
	}

	result := FromPVEStorageBackups(backups, nil)

	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}

	p := result[0]
	if p.Provider != recovery.ProviderProxmoxPVE {
		t.Errorf("Provider = %v, want %v", p.Provider, recovery.ProviderProxmoxPVE)
	}
	if p.Kind != recovery.KindBackup {
		t.Errorf("Kind = %v, want %v", p.Kind, recovery.KindBackup)
	}
	if p.SizeBytes == nil || *p.SizeBytes != 2048 {
		t.Errorf("SizeBytes = %v, want 2048", p.SizeBytes)
	}
}

func TestFromPVEStorageBackupsWithEvidenceAttachesCanonicalProviderScope(t *testing.T) {
	t.Parallel()

	ingestedAt := time.Date(2026, 8, 4, 8, 5, 0, 0, time.UTC)
	points, err := FromPVEStorageBackupsWithEvidence(
		[]models.StorageBackup{{
			ID:       "backup-1",
			VMID:     100,
			Node:     "pve1",
			Instance: "pve-cluster",
			Storage:  "local",
			Type:     "qemu",
			Time:     time.Date(2026, 8, 4, 8, 0, 0, 0, time.UTC),
		}},
		nil,
		ingestedAt,
	)
	if err != nil {
		t.Fatalf("FromPVEStorageBackupsWithEvidence() error = %v", err)
	}
	if len(points) != 1 {
		t.Fatalf("points = %d, want 1", len(points))
	}
	point := points[0]
	if point.ProviderScope != "pve-cluster" {
		t.Fatalf("ProviderScope = %q, want pve-cluster", point.ProviderScope)
	}
	if point.Evidence == nil || point.Evidence.Source.Collector != "pve-backup-inventory" {
		t.Fatalf("Evidence = %#v, want PVE backup inventory evidence", point.Evidence)
	}
	if point.SubjectResourceID != unifiedresources.ProxmoxGuestCanonicalID(
		unifiedresources.ResourceTypeVM,
		"pve-cluster",
		100,
	) {
		t.Fatalf("SubjectResourceID = %q, want canonical guest ID", point.SubjectResourceID)
	}
}

func TestFromPVEBackupTasksWarningExitStatus(t *testing.T) {
	for _, status := range []string{"warning", "WARNINGS: 1", "WARNING: backup completed with warnings"} {
		points := FromPVEBackupTasks([]models.BackupTask{{ID: "job", Instance: "site", Status: status}}, nil)
		if len(points) != 1 || points[0].Outcome != recovery.OutcomeWarning {
			t.Fatalf("status %q: expected warning execution evidence, got %+v", status, points)
		}
	}
}

// PVE stores a failed task's own error message as its status, with no common
// prefix, and its own task list shows every such message as an error.
func TestFromPVEBackupTasksFailureMessageIsFailed(t *testing.T) {
	for status, want := range map[string]recovery.Outcome{
		"job errors": recovery.OutcomeFailed,
		"can't lock file '/var/run/vzdump.lock' - got timeout": recovery.OutcomeFailed,
		"storage 'nas-backup' is not online":                   recovery.OutcomeFailed,
		"interrupted by signal":                                recovery.OutcomeFailed,
		"unexpected status":                                    recovery.OutcomeFailed,
		"unknown":                                              recovery.OutcomeUnknown,
		"":                                                     recovery.OutcomeUnknown,
		"OK":                                                   recovery.OutcomeSuccess,
		"WARNINGS: 2":                                          recovery.OutcomeWarning,
	} {
		points := FromPVEBackupTasks([]models.BackupTask{{ID: "job", Instance: "site", Status: status}}, nil)
		if len(points) != 1 || points[0].Outcome != want {
			t.Errorf("status %q: outcome = %+v, want %q", status, points, want)
		}
	}
}

func TestFromPVEBackupTasksWithEvidenceUsesGuestObservationForRunning(t *testing.T) {
	ingested := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	started := ingested.Add(-time.Hour)
	task := models.BackupTask{
		ID: "job-vm103", Instance: "site", Node: "pve1", VMID: 103,
		Type: "vzdump", StartTime: started,
	}
	for _, tt := range []struct {
		name      string
		status    string
		started   time.Time
		completed time.Time
		observed  time.Time
		expires   time.Time
		outcome   recovery.Outcome
	}{
		{name: "carried", status: "running", observed: ingested.Add(-6 * time.Minute), expires: ingested.Add(-time.Minute), outcome: recovery.OutcomeRunning},
		{name: "fresh reread", status: "running", observed: ingested, expires: ingested.Add(5 * time.Minute), outcome: recovery.OutcomeRunning},
		{name: "future provider start", status: "running", started: ingested.Add(10 * time.Minute), observed: ingested, expires: ingested.Add(10 * time.Minute), outcome: recovery.OutcomeRunning},
		{name: "legacy without observation", status: "running", outcome: recovery.OutcomeRunning},
		{name: "terminal failure", status: "error", completed: ingested.Add(-time.Minute), observed: ingested.Add(-6 * time.Minute), outcome: recovery.OutcomeFailed},
		{name: "omitted status", observed: ingested, expires: ingested.Add(5 * time.Minute), outcome: recovery.OutcomeUnknown},
		{name: "carried omitted status", observed: ingested.Add(-6 * time.Minute), expires: ingested.Add(-time.Minute), outcome: recovery.OutcomeUnknown},
		{name: "omitted status with future provider start", started: ingested.Add(10 * time.Minute), observed: ingested, outcome: recovery.OutcomeUnknown},
		{name: "omitted status without observation", outcome: recovery.OutcomeUnknown},
		{name: "ended without verdict", completed: ingested.Add(-time.Minute), observed: ingested, outcome: recovery.OutcomeUnknown},
		{name: "explicit unknown status", status: "unknown", observed: ingested, outcome: recovery.OutcomeUnknown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			row := task
			row.ObservedAt = tt.observed
			row.EndTime = tt.completed
			row.Status = tt.status
			if !tt.started.IsZero() {
				row.StartTime = tt.started
			}
			points, err := FromPVEBackupTasksWithEvidence([]models.BackupTask{row}, nil, ingested)
			if err != nil || len(points) != 1 || points[0].Evidence == nil {
				t.Fatalf("expected an evidenced point: %v, %v", points, err)
			}
			if points[0].Outcome != tt.outcome {
				t.Fatalf("outcome = %s, want %s", points[0].Outcome, tt.outcome)
			}
			evidence := points[0].Evidence
			if err := evidence.Validate(); err != nil {
				t.Fatal(err)
			}
			if !evidence.IngestedAt.Equal(ingested) {
				t.Fatalf("ingestion time changed: got %s, want %s", evidence.IngestedAt, ingested)
			}
			if tt.expires.IsZero() {
				if evidence.ValidUntil != nil {
					t.Fatalf("unexpected expiry: %s", evidence.ValidUntil)
				}
			} else if evidence.ValidUntil == nil || !evidence.ValidUntil.Equal(tt.expires) {
				t.Fatalf("expiry = %v, want %s", evidence.ValidUntil, tt.expires)
			}
		})
	}
}

func TestFromPVEBackupTasks_Empty(t *testing.T) {
	result := FromPVEBackupTasks(nil, nil)
	if result != nil {
		t.Errorf("FromPVEBackupTasks(nil, nil) = %v, want nil", result)
	}

	result = FromPVEBackupTasks([]models.BackupTask{}, nil)
	if result != nil && len(result) != 0 {
		t.Errorf("FromPVEBackupTasks([], nil) = %v, want nil or empty", result)
	}
}

func TestFromPVEBackupTasks_Success(t *testing.T) {
	tasks := []models.BackupTask{
		{
			ID:        "task-1",
			VMID:      100,
			Node:      "pve1",
			Instance:  "pve-cluster",
			Type:      "vzdump",
			Status:    "ok",
			StartTime: time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC),
			EndTime:   time.Date(2024, 1, 15, 10, 5, 0, 0, time.UTC),
			Size:      4096,
		},
	}

	result := FromPVEBackupTasks(tasks, nil)

	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}

	p := result[0]
	if p.Outcome != recovery.OutcomeSuccess {
		t.Errorf("Outcome = %v, want %v", p.Outcome, recovery.OutcomeSuccess)
	}
	if p.Kind != recovery.KindOther {
		t.Errorf("Kind = %v, want task evidence kind %v", p.Kind, recovery.KindOther)
	}
}

func TestFromPVEBackupTasks_Failed(t *testing.T) {
	tasks := []models.BackupTask{
		{
			ID:        "task-1",
			VMID:      100,
			Node:      "pve1",
			Instance:  "pve-cluster",
			Type:      "vzdump",
			Status:    "error",
			StartTime: time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC),
			EndTime:   time.Date(2024, 1, 15, 10, 5, 0, 0, time.UTC),
		},
	}

	result := FromPVEBackupTasks(tasks, nil)

	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}

	p := result[0]
	if p.Outcome != recovery.OutcomeFailed {
		t.Errorf("Outcome = %v, want %v", p.Outcome, recovery.OutcomeFailed)
	}
}

func TestFromPBSBackups_Empty(t *testing.T) {
	result := FromPBSBackups(nil, nil)
	if result != nil {
		t.Errorf("FromPBSBackups(nil, nil) = %v, want nil", result)
	}

	result = FromPBSBackups([]models.PBSBackup{}, nil)
	if result != nil && len(result) != 0 {
		t.Errorf("FromPBSBackups([], nil) = %v, want nil or empty", result)
	}
}

func TestFromPBSBackups_Single(t *testing.T) {
	backups := []models.PBSBackup{
		{
			ID:         "pbs-backup-1",
			VMID:       "100",
			Instance:   "pbs1",
			Datastore:  "backup-store",
			BackupType: "vm",
			BackupTime: time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC),
			Size:       8192,
			Verified:   true,
			Protected:  true,
		},
	}

	result := FromPBSBackups(backups, nil)

	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}

	p := result[0]
	if p.Provider != recovery.ProviderProxmoxPBS {
		t.Errorf("Provider = %v, want %v", p.Provider, recovery.ProviderProxmoxPBS)
	}
	if p.Kind != recovery.KindBackup {
		t.Errorf("Kind = %v, want %v", p.Kind, recovery.KindBackup)
	}
	if p.Mode != recovery.ModeRemote {
		t.Errorf("Mode = %v, want %v", p.Mode, recovery.ModeRemote)
	}
	if p.SizeBytes == nil || *p.SizeBytes != 8192 {
		t.Errorf("SizeBytes = %v, want 8192", p.SizeBytes)
	}
}

func TestFromPBSBackups_PrefersCommentNameWhenGuestIsUnresolved(t *testing.T) {
	backups := []models.PBSBackup{
		{
			ID:         "pbs-backup-legacy",
			VMID:       "140",
			Instance:   "pbs-docker",
			Namespace:  "pimox",
			Datastore:  "main",
			BackupType: "ct",
			BackupTime: time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC),
			Comment:    "pulse-v4-prod, pi, 140",
		},
	}

	result := FromPBSBackups(backups, nil)

	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}
	if result[0].SubjectRef == nil {
		t.Fatal("expected SubjectRef to be set")
	}
	if got := result[0].SubjectRef.Name; got != "pulse-v4-prod" {
		t.Fatalf("SubjectRef.Name = %q, want %q", got, "pulse-v4-prod")
	}
	if got := result[0].SubjectRef.ID; got != "140" {
		t.Fatalf("SubjectRef.ID = %q, want %q", got, "140")
	}
}

func TestFromPBSBackups_IgnoresNumericOnlyCommentName(t *testing.T) {
	backups := []models.PBSBackup{
		{
			ID:         "pbs-backup-numeric-comment",
			VMID:       "112",
			Instance:   "pbs-docker",
			Namespace:  "minipc",
			Datastore:  "main",
			BackupType: "ct",
			BackupTime: time.Date(2026, 3, 29, 3, 3, 31, 0, time.UTC),
			Comment:    "112",
		},
	}

	result := FromPBSBackups(backups, nil)

	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}
	if result[0].SubjectRef == nil {
		t.Fatal("expected SubjectRef to be set")
	}
	if got := result[0].SubjectRef.Name; got != "112" {
		t.Fatalf("SubjectRef.Name = %q, want VMID fallback", got)
	}
	if got := result[0].Details["comment"]; got != "112" {
		t.Fatalf("Details[comment] = %#v, want raw numeric comment preserved", got)
	}
}

func TestFromPBSBackups_WithCandidates(t *testing.T) {
	backups := []models.PBSBackup{
		{
			ID:         "pbs-backup-1",
			VMID:       "100",
			Instance:   "pbs1",
			Datastore:  "backup-store",
			BackupType: "vm",
			BackupTime: time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC),
			Size:       8192,
		},
	}

	candidatesByKey := map[string][]GuestCandidate{
		"vm:100": {
			{
				ResourceID:    "vm-unified-resource-1",
				SourceID:      "pve-cluster:pve1:100",
				ResourceType:  unifiedresources.ResourceTypeVM,
				DisplayName:   "web-server",
				InstanceName:  "pbs1",
				NodeName:      "pve1",
				VMID:          100,
				BackupTypeKey: "vm",
			},
		},
	}

	result := FromPBSBackups(backups, candidatesByKey)

	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}

	p := result[0]
	if got, want := p.SubjectResourceID, "vm-unified-resource-1"; got != want {
		t.Fatalf("SubjectResourceID = %q, want canonical resource ID %q", got, want)
	}
}

func TestFromPBSBackups_DisambiguatesCandidatesByNamespace(t *testing.T) {
	backups := []models.PBSBackup{
		{
			ID:         "pbs-backup-minipc-ct-112",
			VMID:       "112",
			Instance:   "pbs-docker",
			Namespace:  "minipc",
			Datastore:  "main",
			BackupType: "ct",
			BackupTime: time.Date(2026, 3, 29, 3, 3, 31, 0, time.UTC),
			Comment:    "debian-go",
		},
	}

	candidatesByKey := map[string][]GuestCandidate{
		"ct:112": {
			{
				ResourceID:    "system-container-fb42a70d89bd20a6",
				SourceID:      "delly:minipc:112",
				ResourceType:  unifiedresources.ResourceTypeSystemContainer,
				DisplayName:   "debian-go",
				InstanceName:  "delly",
				NodeName:      "minipc",
				VMID:          112,
				BackupTypeKey: "ct",
			},
			{
				ResourceID:    "system-container-deadbeefdeadbeef",
				SourceID:      "other:pve-b:112",
				ResourceType:  unifiedresources.ResourceTypeSystemContainer,
				DisplayName:   "other-guest",
				InstanceName:  "other",
				NodeName:      "pve-b",
				VMID:          112,
				BackupTypeKey: "ct",
			},
		},
	}

	result := FromPBSBackups(backups, candidatesByKey)
	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}

	expectedRID := "system-container-fb42a70d89bd20a6"

	if got := result[0].SubjectResourceID; got != expectedRID {
		t.Fatalf("SubjectResourceID = %q, want %q", got, expectedRID)
	}
	if result[0].SubjectRef == nil || result[0].SubjectRef.Name != "debian-go" {
		t.Fatalf("SubjectRef = %#v, want linked debian-go guest", result[0].SubjectRef)
	}
}

func TestFromPBSBackupsWithEvidenceAddsProviderScopeAndCorrelation(t *testing.T) {
	t.Parallel()

	backupTime := time.Date(2026, 7, 19, 6, 0, 0, 0, time.UTC)
	ingestedAt := backupTime.Add(2 * time.Minute)
	backups := []models.PBSBackup{
		{
			ID:         "pbs-main:store-a:vm/100/2026-07-19T06:00:00Z",
			VMID:       "100",
			Instance:   "pbs-main",
			Datastore:  "store-a",
			BackupType: "vm",
			BackupTime: backupTime,
			Verified:   true,
		},
	}
	candidates := map[string][]GuestCandidate{
		"vm:100": {
			{
				ResourceID:   "vm-100",
				SourceID:     "pve-main:pve-a:100",
				ResourceType: unifiedresources.ResourceTypeVM,
				DisplayName:  "database",
				InstanceName: "pve-main",
				NodeName:     "pve-a",
				VMID:         100,
			},
		},
	}

	points, err := FromPBSBackupsWithEvidence(backups, candidates, attributeBatchOverCandidates(backups, candidates, nil), ingestedAt)
	if err != nil {
		t.Fatalf("FromPBSBackupsWithEvidence() error = %v", err)
	}
	if len(points) != 1 {
		t.Fatalf("points = %d, want 1", len(points))
	}
	point := points[0]
	if point.ProviderScope != "pbs-main" {
		t.Fatalf("provider scope = %q, want pbs-main", point.ProviderScope)
	}
	if point.Evidence == nil {
		t.Fatal("expected typed PBS evidence")
	}
	if point.Evidence.ObservedAt != backupTime {
		t.Fatalf("observedAt = %v, want %v", point.Evidence.ObservedAt, backupTime)
	}
	if point.Evidence.Correlation == nil {
		t.Fatal("expected auditable canonical guest correlation")
	}
	if point.Evidence.Correlation.CandidateCount != 1 {
		t.Fatalf(
			"candidate count = %d, want 1",
			point.Evidence.Correlation.CandidateCount,
		)
	}
	if err := point.Evidence.Validate(); err != nil {
		t.Fatalf("evidence Validate() error = %v", err)
	}
}

// Issue #1639: a root-namespace comment-less snapshot whose VMID exists on
// two clusters must link to the cluster its submission source (owner token,
// datastore, PBS instance) belongs to, learned from the batch's
// attributable backups — and must stay unlinked when the source is shared.
func TestFromPBSBackups_DisambiguatesCollisionVMIDBySubmissionSource(t *testing.T) {
	candidatesByKey := map[string][]GuestCandidate{
		"vm:173": {
			{
				ResourceID:    "vm-aaaaaaaaaaaaaaaa",
				SourceID:      "cluster-a:pve-a1:173",
				ResourceType:  unifiedresources.ResourceTypeVM,
				DisplayName:   "web-a",
				InstanceName:  "cluster-a",
				NodeName:      "pve-a1",
				VMID:          173,
				BackupTypeKey: "vm",
			},
			{
				ResourceID:    "vm-bbbbbbbbbbbbbbbb",
				SourceID:      "cluster-b:pve-b1:173",
				ResourceType:  unifiedresources.ResourceTypeVM,
				DisplayName:   "web-b",
				InstanceName:  "cluster-b",
				NodeName:      "pve-b1",
				VMID:          173,
				BackupTypeKey: "vm",
			},
		},
		"vm:100": {
			{
				ResourceID:    "vm-cccccccccccccccc",
				SourceID:      "cluster-a:pve-a1:100",
				ResourceType:  unifiedresources.ResourceTypeVM,
				DisplayName:   "db-a",
				InstanceName:  "cluster-a",
				NodeName:      "pve-a1",
				VMID:          100,
				BackupTypeKey: "vm",
			},
		},
		"vm:150": {
			{
				ResourceID:    "vm-dddddddddddddddd",
				SourceID:      "cluster-b:pve-b1:150",
				ResourceType:  unifiedresources.ResourceTypeVM,
				DisplayName:   "db-b",
				InstanceName:  "cluster-b",
				NodeName:      "pve-b1",
				VMID:          150,
				BackupTypeKey: "vm",
			},
		},
	}

	backups := []models.PBSBackup{
		// Teaching snapshots: unique VMIDs attribute each cluster's owner
		// token, which is also what makes both clusters visible — a cluster
		// with no attributable backup would keep the learner inconclusive.
		{
			ID:         "pbs-a-100",
			VMID:       "100",
			Instance:   "pbs-main",
			Datastore:  "store-a",
			Owner:      "cluster-a@pbs!token",
			BackupType: "vm",
			BackupTime: time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC),
		},
		{
			ID:         "pbs-b-150",
			VMID:       "150",
			Instance:   "pbs-main",
			Datastore:  "store-b",
			Owner:      "cluster-b@pbs!token",
			BackupType: "vm",
			BackupTime: time.Date(2026, 7, 26, 2, 0, 0, 0, time.UTC),
		},
		// Collision snapshot: no namespace, no comment, cluster-a's source.
		{
			ID:         "pbs-a-173",
			VMID:       "173",
			Instance:   "pbs-main",
			Datastore:  "store-a",
			Owner:      "cluster-a@pbs!token",
			BackupType: "vm",
			BackupTime: time.Date(2026, 7, 27, 1, 0, 0, 0, time.UTC),
		},
		// Collision snapshot from a source never attributed to any cluster:
		// must stay unlinked rather than guess.
		{
			ID:         "pbs-x-173",
			VMID:       "173",
			Instance:   "pbs-main",
			Datastore:  "store-x",
			Owner:      "mystery@pbs!token",
			BackupType: "vm",
			BackupTime: time.Date(2026, 7, 27, 2, 0, 0, 0, time.UTC),
		},
	}

	result := FromPBSBackups(backups, candidatesByKey)
	if len(result) != 4 {
		t.Fatalf("expected 4 points, got %d", len(result))
	}

	byID := map[string]int{}
	for i, p := range result {
		byID[p.ID] = i
	}

	linked := result[byID["pbs-backup:pbs-a-173"]]
	if linked.SubjectResourceID != "vm-aaaaaaaaaaaaaaaa" {
		t.Fatalf("collision snapshot SubjectResourceID = %q, want cluster-a guest", linked.SubjectResourceID)
	}

	unlinked := result[byID["pbs-backup:pbs-x-173"]]
	if unlinked.SubjectResourceID != "" {
		t.Fatalf("unattributable snapshot linked to %q, want unlinked", unlinked.SubjectResourceID)
	}
}

// Issue #1639 hardening: the learner only ever sees clusters that already had
// a backup attributed to them, so a cluster with no attributable backup is
// invisible and a source it shares looks exclusive to the cluster that was
// visible. The collision snapshot must stay unlinked rather than be handed to
// the visible cluster.
func TestFromPBSBackups_InvisibleClusterKeepsCollisionSnapshotUnlinked(t *testing.T) {
	candidatesByKey := map[string][]GuestCandidate{
		"vm:173": {
			{
				ResourceID:    "vm-aaaaaaaaaaaaaaaa",
				SourceID:      "cluster-a:pve-a1:173",
				ResourceType:  unifiedresources.ResourceTypeVM,
				DisplayName:   "web-a",
				InstanceName:  "cluster-a",
				NodeName:      "pve-a1",
				VMID:          173,
				BackupTypeKey: "vm",
			},
			{
				ResourceID:    "vm-bbbbbbbbbbbbbbbb",
				SourceID:      "cluster-b:pve-b1:173",
				ResourceType:  unifiedresources.ResourceTypeVM,
				DisplayName:   "web-b",
				InstanceName:  "cluster-b",
				NodeName:      "pve-b1",
				VMID:          173,
				BackupTypeKey: "vm",
			},
		},
		"vm:100": {
			{
				ResourceID:    "vm-cccccccccccccccc",
				SourceID:      "cluster-a:pve-a1:100",
				ResourceType:  unifiedresources.ResourceTypeVM,
				DisplayName:   "db-a",
				InstanceName:  "cluster-a",
				NodeName:      "pve-a1",
				VMID:          100,
				BackupTypeKey: "vm",
			},
		},
	}

	backups := []models.PBSBackup{
		{
			ID:         "pbs-a-100",
			VMID:       "100",
			Instance:   "pbs-main",
			Datastore:  "backups",
			Owner:      "shared@pbs!token",
			BackupType: "vm",
			BackupTime: time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC),
		},
		// Authored by cluster-b, which owns no attributable guest here.
		{
			ID:         "pbs-b-173",
			VMID:       "173",
			Instance:   "pbs-main",
			Datastore:  "backups",
			Owner:      "shared@pbs!token",
			BackupType: "vm",
			BackupTime: time.Date(2026, 7, 27, 1, 0, 0, 0, time.UTC),
		},
	}

	result := FromPBSBackups(backups, candidatesByKey)
	if len(result) != 2 {
		t.Fatalf("expected 2 points, got %d", len(result))
	}
	for _, point := range result {
		if point.ID != "pbs-backup:pbs-b-173" {
			continue
		}
		if point.SubjectResourceID != "" {
			t.Fatalf("collision snapshot linked to %q, want unlinked while cluster-b is invisible", point.SubjectResourceID)
		}
	}
}

// An in-flight PBS snapshot (no manifest yet) must map to a running recovery
// point: no completion time, no verification verdict, and never
// OutcomeSuccess - otherwise posture freshness treats a backup that merely
// STARTED as one that finished.
func TestFromPBSBackups_InProgressMapsToRunning(t *testing.T) {
	started := time.Date(2026, 8, 20, 9, 39, 1, 0, time.UTC)
	backups := []models.PBSBackup{
		{
			ID:         "pbs-verdeclose-main-pve-pc-vm-117-1787221141",
			VMID:       "117",
			Instance:   "verdeclose",
			Datastore:  "main",
			Namespace:  "pve-pc",
			BackupType: "vm",
			BackupTime: started,
			Files:      []string{"qemu-server.conf.blob"},
			InProgress: true,
		},
	}

	result := FromPBSBackups(backups, nil)
	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}

	p := result[0]
	if p.Outcome != recovery.OutcomeRunning {
		t.Errorf("Outcome = %v, want %v", p.Outcome, recovery.OutcomeRunning)
	}
	if p.CompletedAt != nil {
		t.Errorf("CompletedAt = %v, want nil for a running backup", p.CompletedAt)
	}
	if p.StartedAt == nil || !p.StartedAt.Equal(started) {
		t.Errorf("StartedAt = %v, want %v", p.StartedAt, started)
	}
	if p.Verified != nil {
		t.Errorf("Verified = %v, want nil: verification is not applicable yet", *p.Verified)
	}
	if inProgress, _ := p.Details["inProgress"].(bool); !inProgress {
		t.Error("Details[inProgress] = false, want true")
	}
}

func TestFromPBSBackups_TerminalIncompleteMapsToFailed(t *testing.T) {
	started := time.Date(2026, 8, 30, 23, 15, 0, 0, time.UTC)
	result := FromPBSBackups([]models.PBSBackup{{
		ID:                    "pbs-offsite-main-vm-117-terminal",
		VMID:                  "117",
		Instance:              "offsite",
		Datastore:             "main",
		BackupType:            "vm",
		BackupTime:            started,
		Files:                 []string{"qemu-server.conf.blob"},
		InProgress:            true,
		WriteActivityObserved: true,
		WriteActive:           false,
	}}, nil)

	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}
	p := result[0]
	if p.Outcome != recovery.OutcomeFailed {
		t.Errorf("Outcome = %v, want %v", p.Outcome, recovery.OutcomeFailed)
	}
	if p.Verified != nil {
		t.Errorf("Verified = %v, want nil for an incomplete artifact", *p.Verified)
	}
	if p.CompletedAt != nil {
		t.Errorf("CompletedAt = %v, want nil because PBS did not report a terminal time for the artifact", p.CompletedAt)
	}
}

func TestFromPVEStorageBackups_InProgressMapsToRunning(t *testing.T) {
	started := time.Date(2026, 8, 20, 9, 39, 1, 0, time.UTC)
	backups := []models.StorageBackup{
		{
			ID:       "pve-pc-local:backup/vzdump-qemu-117.vma.zst",
			Instance: "pve-pc",
			Node:     "pve-pc",
			Type:     "qemu",
			VMID:     117,
			Time:     started,
			Size:     7 << 30,
			Storage:  "local",
			// Partial archive a running vzdump task is still writing.
			InProgress: true,
		},
	}

	result := FromPVEStorageBackups(backups, nil)
	if len(result) != 1 {
		t.Fatalf("expected 1 point, got %d", len(result))
	}

	p := result[0]
	if p.Outcome != recovery.OutcomeRunning {
		t.Errorf("Outcome = %v, want %v", p.Outcome, recovery.OutcomeRunning)
	}
	if p.CompletedAt != nil {
		t.Errorf("CompletedAt = %v, want nil for a running backup", p.CompletedAt)
	}
	if p.Verified != nil {
		t.Errorf("Verified = %v, want nil for a running backup", *p.Verified)
	}
}

func TestFromPVEStorageBackupsRetainsExplicitGuestKind(t *testing.T) {
	for _, tc := range []struct {
		name, kind             string
		artifactType, liveType unifiedresources.ResourceType
	}{
		{"removed-vm-now-lxc", "qemu", unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer},
		{"removed-lxc-now-vm", "lxc", unifiedresources.ResourceTypeSystemContainer, unifiedresources.ResourceTypeVM},
		{"vm-alias", " VM ", unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer},
		{"ct-alias", " CT ", unifiedresources.ResourceTypeSystemContainer, unifiedresources.ResourceTypeVM},
		{"matching-vm", "qemu", unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeVM},
		{"matching-lxc", "lxc", unifiedresources.ResourceTypeSystemContainer, unifiedresources.ResourceTypeSystemContainer},
		{"untyped-legacy", "", unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeVM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Second)
			b := models.StorageBackup{ID: "retained-archive", Instance: "cluster", Node: "node", VMID: 100, Type: tc.kind, Time: now, Size: 2048, Storage: "local"}
			info := map[string]GuestInfo{"cluster|node|100": {ResourceID: "current-canonical", SourceID: "current-source", ResourceType: tc.liveType, Name: "current-occupant"}}
			points, err := FromPVEStorageBackupsWithEvidence([]models.StorageBackup{b}, info, now)
			if err != nil || len(points) != 1 {
				t.Fatalf("points=%+v err=%v", points, err)
			}
			p := points[0]
			if tc.artifactType != tc.liveType {
				want := unifiedresources.ProxmoxGuestCanonicalID(tc.artifactType, "cluster", 100)
				if p.SubjectResourceID != want || p.SubjectRef == nil || p.SubjectRef.Name != "100" || p.SubjectRef.ID != "cluster:node:100" {
					t.Errorf("opposite kind borrowed current occupant: %+v", p)
				}
			} else if p.SubjectResourceID != "current-canonical" || p.SubjectRef == nil || p.SubjectRef.Name != "current-occupant" || p.SubjectRef.ID != "current-source" {
				t.Errorf("compatible metadata not preserved: %+v", p)
			}
			if p.ID != "pve-backup:retained-archive" || p.CompletedAt == nil || !p.CompletedAt.Equal(now) || p.Outcome != recovery.OutcomeSuccess || p.SizeBytes == nil || *p.SizeBytes != 2048 || p.ProviderScope != "cluster" {
				t.Errorf("archive facts changed: %+v", p)
			}
			if p.SubjectRef != nil && tc.artifactType != tc.liveType {
				wantType := "proxmox-vm"
				if tc.artifactType == unifiedresources.ResourceTypeSystemContainer {
					wantType = "proxmox-lxc"
				}
				if p.SubjectRef.Type != wantType {
					t.Errorf("subject reference kind=%s want=%s", p.SubjectRef.Type, wantType)
				}
			}
			b.InProgress = true
			running := FromPVEStorageBackups([]models.StorageBackup{b}, info)[0]
			if running.SubjectResourceID != p.SubjectResourceID || running.ID != p.ID || running.Outcome != recovery.OutcomeRunning || running.CompletedAt != nil {
				t.Error("incomplete archive changed subject or claimed completion")
			}
		})
	}
}

func TestFromPVEStorageBackupsExplicitUnknownKindCannotBorrowSubject(t *testing.T) {
	for _, kind := range []string{"unknown", " UNKNOWN ", "unsupported", "host"} {
		for _, liveType := range []unifiedresources.ResourceType{unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer} {
			t.Run(kind+"/"+string(liveType), func(t *testing.T) {
				now := time.Now().UTC().Truncate(time.Second)
				b := models.StorageBackup{ID: "opaque", Instance: "cluster", Node: "read-node", VMID: 100, Type: kind, Time: now, Size: 2048, Storage: "local", Volid: "local:backup/opaque"}
				info := map[string]GuestInfo{"cluster|read-node|100": {ResourceID: "current-canonical", SourceID: "current-source", ResourceType: liveType, Name: "current-occupant"}}
				for _, running := range []bool{false, true} {
					b.InProgress = running
					points, err := FromPVEStorageBackupsWithEvidence([]models.StorageBackup{b}, info, now)
					if err != nil || len(points) != 1 {
						t.Fatalf("points=%+v err=%v", points, err)
					}
					p := points[0]
					if p.SubjectResourceID != "" || p.SubjectRef != nil || p.Evidence != nil {
						t.Fatalf("unclassified archive borrowed a current subject: %+v", p)
					}
					if p.ID != "pve-backup:opaque" || p.StartedAt == nil || !p.StartedAt.Equal(now) || p.SizeBytes == nil || *p.SizeBytes != b.Size || p.Details["type"] != strings.TrimSpace(kind) || p.Details["volid"] != b.Volid || p.ProviderScope != "cluster" {
						t.Fatalf("lost independent archive facts: %+v", p)
					}
					if running && (p.Outcome != recovery.OutcomeRunning || p.CompletedAt != nil) || !running && (p.Outcome != recovery.OutcomeSuccess || p.CompletedAt == nil || !p.CompletedAt.Equal(now)) {
						t.Fatalf("unknown identity changed completion: %+v", p)
					}
				}
			})
		}
	}
}

func TestFromPVEGuestSnapshotsRetainsExplicitGuestKind(t *testing.T) {
	for _, kind := range []string{"qemu", " VM ", "lxc", " CT "} {
		for _, liveType := range []unifiedresources.ResourceType{"", unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer} {
			t.Run(kind+"/"+string(liveType), func(t *testing.T) {
				now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
				snap := models.GuestSnapshot{ID: "cluster-node-100-pre", Name: "pre", Instance: "cluster", Node: "node", VMID: 100, Type: kind, Time: now.Add(-time.Hour), SizeBytes: 2048, Description: "original", Parent: "base", VMState: true}
				artifactType := resourceTypeFromGuestType(kind)
				info := map[string]GuestInfo{}
				if liveType != "" {
					info["cluster|node|100"] = GuestInfo{ResourceID: "current-canonical", SourceID: "current-source", ResourceType: liveType, Name: "current-occupant"}
				}
				before := snap
				points, err := FromPVEGuestSnapshotsWithEvidence([]models.GuestSnapshot{snap}, info, now)
				if err != nil || len(points) != 1 {
					t.Fatalf("points=%+v err=%v", points, err)
				}
				p := points[0]
				if liveType == artifactType {
					if p.SubjectResourceID != "current-canonical" || p.SubjectRef == nil || p.SubjectRef.Name != "current-occupant" || p.SubjectRef.ID != "current-source" {
						t.Errorf("matching metadata lost: %+v", p)
					}
				} else {
					want := unifiedresources.ProxmoxGuestCanonicalID(artifactType, "cluster", 100)
					if p.SubjectResourceID != want || p.SubjectRef == nil || p.SubjectRef.Name != "100" || p.SubjectRef.ID != "cluster:node:100" {
						t.Errorf("snapshot borrowed incompatible metadata: %+v", p)
					}
				}
				refType := "proxmox-vm"
				if artifactType == unifiedresources.ResourceTypeSystemContainer {
					refType = "proxmox-lxc"
				}
				if p.SubjectRef == nil || p.SubjectRef.Type != refType || p.ProviderScope != "cluster" || p.Evidence == nil {
					t.Errorf("typed reference/evidence lost: %+v", p)
				}
				if p.ID != "pve-snapshot:"+snap.ID || p.Kind != recovery.KindSnapshot || p.Mode != recovery.ModeSnapshot || p.Outcome != recovery.OutcomeSuccess || p.StartedAt == nil || p.CompletedAt == nil || !p.StartedAt.Equal(snap.Time) || !p.CompletedAt.Equal(snap.Time) || p.SizeBytes == nil || *p.SizeBytes != snap.SizeBytes || p.Details["type"] != strings.TrimSpace(kind) || p.Details["description"] != snap.Description || p.Details["parent"] != snap.Parent || p.Details["vmState"] != snap.VMState || !reflect.DeepEqual(before, snap) {
					t.Errorf("independent snapshot facts changed: %+v", p)
				}
			})
		}
	}
}

func TestFromPVEGuestSnapshotsUnknownKindDoesNotBorrowSubject(t *testing.T) {
	for _, kind := range []string{"unknown", " UNKNOWN ", "unsupported", "host", "container"} {
		for _, liveType := range []unifiedresources.ResourceType{unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer} {
			t.Run(kind+"/"+string(liveType), func(t *testing.T) {
				now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
				snap := models.GuestSnapshot{ID: "opaque", Instance: "cluster", Node: "node", VMID: 100, Type: kind, Time: now, SizeBytes: 2048}
				info := map[string]GuestInfo{"cluster|node|100": {ResourceID: "current-canonical", SourceID: "current-source", ResourceType: liveType, Name: "current-occupant"}}
				points, err := FromPVEGuestSnapshotsWithEvidence([]models.GuestSnapshot{snap}, info, now)
				if err != nil || len(points) != 1 {
					t.Fatalf("points=%+v err=%v", points, err)
				}
				p := points[0]
				if p.SubjectResourceID != "" || p.SubjectRef != nil || p.Evidence != nil {
					t.Errorf("unknown snapshot claimed current guest: %+v", p)
				}
				if p.ID != "pve-snapshot:opaque" || p.ProviderScope != "cluster" || p.CompletedAt == nil || !p.CompletedAt.Equal(now) || p.SizeBytes == nil || *p.SizeBytes != 2048 || p.Details["type"] != strings.TrimSpace(kind) {
					t.Errorf("unknown identity lost artifact facts: %+v", p)
				}
			})
		}
	}
}

func TestFromPVEGuestSnapshotsLegacyMetadataAndScope(t *testing.T) {
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	for _, kind := range []string{"", "   "} {
		for _, liveType := range []unifiedresources.ResourceType{unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer} {
			info := map[string]GuestInfo{"cluster|node|100": {ResourceID: "current-canonical", SourceID: "current-source", ResourceType: liveType, Name: "current-occupant"}}
			snap := models.GuestSnapshot{ID: "legacy", Instance: "cluster", Node: "node", VMID: 100, Type: kind, Time: now}
			points := FromPVEGuestSnapshots([]models.GuestSnapshot{snap}, info)
			if len(points) != 1 || points[0].SubjectResourceID != "current-canonical" || points[0].SubjectRef == nil || points[0].SubjectRef.Name != "current-occupant" {
				t.Fatalf("absent legacy type lost best effort metadata: %+v", points)
			}
			// A neighbouring connection or node cannot provide this metadata.
			for _, field := range []string{"instance", "node"} {
				other := snap
				other.Type = "qemu"
				if field == "instance" {
					other.Instance = "other"
				} else {
					other.Node = "other"
				}
				p := FromPVEGuestSnapshots([]models.GuestSnapshot{other}, info)[0]
				if p.SubjectRef == nil || p.SubjectRef.Name != "100" || p.SubjectResourceID == "current-canonical" {
					t.Fatalf("metadata crossed %s: %+v", field, p)
				}
			}
		}
	}
}

// This pure mapper/posture regression uses no guest, task, store or filesystem
// operation. A snapshot is not a backup and cannot supply another kind's posture.
func TestFromPVEGuestSnapshotsPostureKindIsolation(t *testing.T) {
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	for _, kind := range []string{"qemu", "lxc"} {
		originalType, liveType := unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer
		if kind == "lxc" {
			originalType, liveType = liveType, originalType
		}
		originalRID := unifiedresources.ProxmoxGuestCanonicalID(originalType, "cluster", 100)
		liveRID := unifiedresources.ProxmoxGuestCanonicalID(liveType, "cluster", 100)
		snap := models.GuestSnapshot{ID: "cluster-node-100-before-replacement", Name: "before-replacement", Instance: "cluster", Node: "node", VMID: 100, Type: kind, Time: now.Add(-time.Hour), SizeBytes: 2048}
		for _, phase := range []string{"opposite-kind", "matching-kind", "explicit-unknown"} {
			info := GuestInfo{ResourceID: liveRID, SourceID: "cluster:node:100", ResourceType: liveType, Name: "replacement"}
			row := snap
			if phase == "matching-kind" {
				info = GuestInfo{ResourceID: originalRID, SourceID: "cluster:node:100", ResourceType: originalType, Name: "original"}
			}
			if phase == "explicit-unknown" {
				row.Type = "unknown"
			}
			points, err := FromPVEGuestSnapshotsWithEvidence([]models.GuestSnapshot{row}, map[string]GuestInfo{"cluster|node|100": info}, now)
			if err != nil {
				t.Fatal(err)
			}
			postures := []recovery.ProtectionPosture{}
			for _, rid := range []string{originalRID, liveRID} {
				postures = append(postures, recovery.BuildProtectionPostureFromPointsAt(rid, points, nil, recovery.DefaultProtectionPosturePolicy, now))
			}
			if len(postures[1].ProviderStates) != 0 {
				t.Errorf("%s/%s: snapshot supplied replacement's posture: %+v", kind, phase, postures[1])
			}
			wantOriginal := 1
			if phase == "explicit-unknown" {
				wantOriginal = 0
			}
			if len(postures[0].ProviderStates) != wantOriginal {
				t.Errorf("%s/%s: wrong original subject posture: %+v", kind, phase, postures[0])
			}

		}
	}
}

// The default vzdump notes template leaves a snapshot's comment fitting both
// same-named guests. The connection whose exclusive storage view listed it wrote
// it, so its guest gets the recovery point (#2681).
func TestFromPBSBackupsExclusiveConfirmerSettlesTiedGuests(t *testing.T) {
	backupTime := time.Date(2026, time.October, 7, 12, 0, 0, 0, time.UTC)
	backups := []models.PBSBackup{{
		ID: "pbs-1", VMID: "100", BackupType: "vm", BackupTime: backupTime,
		Instance: "pbs-main", Datastore: "backups", Comment: "docker1",
	}}
	guest := func(instance string) GuestCandidate {
		return GuestCandidate{
			ResourceID: "vm-" + instance, SourceID: instance + ":pmx1:100", ResourceType: unifiedresources.ResourceTypeVM,
			DisplayName: "docker1", InstanceName: instance, NodeName: "pmx1", VMID: 100,
		}
	}
	candidates := map[string][]GuestCandidate{"vm:100": {guest("home"), guest("hetzner")}}
	ref := models.PBSSnapshotRef{BackupType: "vm", VMID: 100, Time: backupTime.Unix()}

	for _, tc := range []struct {
		name       string
		confirmers map[models.PBSSnapshotRef]string
		want       string
	}{
		{name: "no storage view", want: ""},
		{name: "home's view", confirmers: map[models.PBSSnapshotRef]string{ref: "home"}, want: "vm-home"},
		{name: "a connection with no such guest", confirmers: map[models.PBSSnapshotRef]string{ref: "elsewhere"}, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			points, err := FromPBSBackupsWithEvidence(backups, candidates, attributeBatchOverCandidates(backups, candidates, tc.confirmers), backupTime)
			if err != nil {
				t.Fatal(err)
			}
			if len(points) != 1 {
				t.Fatalf("points = %d, want 1", len(points))
			}
			got := ""
			if points[0].SubjectResourceID != "" {
				got = points[0].SubjectResourceID
			}
			if got != tc.want {
				t.Fatalf("SubjectResourceID = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFromPBSBackupsMarksPointsLeftUnsettledBetweenLiveGuests(t *testing.T) {
	backupTime := time.Date(2026, time.October, 7, 12, 0, 0, 0, time.UTC)
	backups := []models.PBSBackup{
		{ID: "tied", VMID: "100", BackupType: "vm", BackupTime: backupTime, Instance: "pbs-main", Comment: "docker1"},
		{ID: "gone", VMID: "999", BackupType: "vm", BackupTime: backupTime, Instance: "pbs-main"},
		{ID: "settled", VMID: "200", BackupType: "vm", BackupTime: backupTime, Instance: "pbs-main"},
	}
	guest := func(instance string, vmid int) GuestCandidate {
		return GuestCandidate{
			ResourceID: fmt.Sprintf("vm-%s-%d", instance, vmid), SourceID: fmt.Sprintf("%s:pmx1:%d", instance, vmid),
			ResourceType: unifiedresources.ResourceTypeVM, DisplayName: "docker1", InstanceName: instance, NodeName: "pmx1", VMID: vmid,
		}
	}
	points := FromPBSBackups(backups, map[string][]GuestCandidate{
		"vm:100": {guest("home", 100), guest("hetzner", 100)},
		"vm:200": {guest("home", 200)},
	})
	unsettled := make(map[string]bool, len(points))
	for _, point := range points {
		unsettled[point.ID] = point.SubjectUnsettled
	}
	want := map[string]bool{"pbs-backup:tied": true, "pbs-backup:gone": false, "pbs-backup:settled": false}
	if !reflect.DeepEqual(unsettled, want) {
		t.Fatalf("unsettled = %+v, want %+v", unsettled, want)
	}
}

// The mapper ranks a snapshot's labels as guest backup badges do. A view belonging
// to a guest the labels fit less well does not take the snapshot from one they fit
// better (#2681, #2292).
func TestFromPBSBackupsStrongerLabelMatchOutranksExclusiveConfirmer(t *testing.T) {
	backupTime := time.Date(2026, time.October, 7, 12, 0, 0, 0, time.UTC)
	backups := []models.PBSBackup{{
		ID: "pbs-1", VMID: "100", BackupType: "vm", BackupTime: backupTime,
		Instance: "pbs-main", Datastore: "backups", Namespace: "pve",
	}}
	candidates := map[string][]GuestCandidate{"vm:100": {
		{ResourceID: "vm-a", SourceID: "pve:alpha:100", ResourceType: unifiedresources.ResourceTypeVM, DisplayName: "a", InstanceName: "pve", NodeName: "alpha", VMID: 100},
		{ResourceID: "vm-b", SourceID: "remote:pve:100", ResourceType: unifiedresources.ResourceTypeVM, DisplayName: "b", InstanceName: "remote", NodeName: "pve", VMID: 100},
	}}
	confirmers := map[models.PBSSnapshotRef]string{
		{BackupType: "vm", VMID: 100, Time: backupTime.Unix()}: "pve",
	}
	points, err := FromPBSBackupsWithEvidence(backups, candidates, attributeBatchOverCandidates(backups, candidates, confirmers), backupTime)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 || points[0].SubjectResourceID != "vm-b" {
		t.Fatalf("points = %+v, want the guest the namespace fits best", points)
	}
}

// A snapshot confirmed by a connection with no guest of that VMID here belongs to
// a guest that is gone. The source mapping does not hand it to another cluster.
func TestFromPBSBackupsConfirmerWithNoSuchGuestFailsClosedAgainstLearner(t *testing.T) {
	backupTime := time.Date(2026, time.October, 7, 12, 0, 0, 0, time.UTC)
	guest := func(instance string, vmid int) GuestCandidate {
		return GuestCandidate{
			ResourceID: fmt.Sprintf("vm-%s-%d", instance, vmid), SourceID: fmt.Sprintf("%s:pmx1:%d", instance, vmid),
			ResourceType: unifiedresources.ResourceTypeVM, DisplayName: fmt.Sprintf("guest-%d", vmid), InstanceName: instance, NodeName: "pmx1", VMID: vmid,
		}
	}
	candidates := map[string][]GuestCandidate{
		"vm:100": {guest("a", 100), guest("b", 100)},
		"vm:200": {guest("a", 200)},
		"vm:300": {guest("b", 300)},
	}
	backups := []models.PBSBackup{
		{ID: "gone", VMID: "100", BackupType: "vm", BackupTime: backupTime, Instance: "pbs-main", Datastore: "b-store", Owner: "b@pbs!token"},
		{ID: "a-own", VMID: "200", BackupType: "vm", BackupTime: backupTime, Instance: "pbs-main", Datastore: "a-store", Owner: "a@pbs!token"},
		{ID: "b-own", VMID: "300", BackupType: "vm", BackupTime: backupTime, Instance: "pbs-main", Datastore: "b-store", Owner: "b@pbs!token"},
	}
	confirmers := map[models.PBSSnapshotRef]string{
		{BackupType: "vm", VMID: 100, Time: backupTime.Unix()}: "c",
	}
	points, err := FromPBSBackupsWithEvidence(backups, candidates, attributeBatchOverCandidates(backups, candidates, confirmers), backupTime)
	if err != nil {
		t.Fatal(err)
	}
	for _, point := range points {
		if point.Details["vmid"] == "100" && point.SubjectResourceID != "" {
			t.Fatalf("VM 100 linked to %q, want no guest", point.SubjectResourceID)
		}
	}
}

// A matching comment on a guest the namespace fits less well does not outrank the
// guest the namespace names exactly, as it does not for badges.
func TestFromPBSBackupsNameMatchDoesNotOutrankStrongerNamespace(t *testing.T) {
	backupTime := time.Date(2026, time.October, 7, 12, 0, 0, 0, time.UTC)
	backups := []models.PBSBackup{{
		ID: "pbs-1", VMID: "100", BackupType: "vm", BackupTime: backupTime,
		Instance: "pbs-main", Datastore: "backups", Namespace: "pve", Comment: "web",
	}}
	candidates := map[string][]GuestCandidate{"vm:100": {
		{ResourceID: "vm-a", SourceID: "pve:alpha:100", ResourceType: unifiedresources.ResourceTypeVM, DisplayName: "web", InstanceName: "pve", NodeName: "alpha", VMID: 100},
		{ResourceID: "vm-b", SourceID: "remote:pve:100", ResourceType: unifiedresources.ResourceTypeVM, DisplayName: "database", InstanceName: "remote", NodeName: "pve", VMID: 100},
	}}
	points, err := FromPBSBackupsWithEvidence(backups, candidates, attributeBatchOverCandidates(backups, candidates, nil), backupTime)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 || points[0].SubjectResourceID != "vm-b" {
		t.Fatalf("points = %+v, want the guest the namespace fits best", points)
	}
}

// A confirmed snapshot teaches the learner too, as it does for badges, so a later
// snapshot from the same source with no view of its own is attributable.
func TestFromPBSBackupsConfirmedSnapshotTeachesSourceLearner(t *testing.T) {
	confirmedTime := time.Date(2026, time.October, 7, 12, 0, 0, 0, time.UTC)
	laterTime := confirmedTime.Add(24 * time.Hour)
	guest := func(instance string, vmid int, name string) GuestCandidate {
		return GuestCandidate{
			ResourceID: fmt.Sprintf("vm-%s-%d", instance, vmid), SourceID: fmt.Sprintf("%s:pmx1:%d", instance, vmid),
			ResourceType: unifiedresources.ResourceTypeVM, DisplayName: name, InstanceName: instance, NodeName: "pmx1", VMID: vmid,
		}
	}
	candidates := map[string][]GuestCandidate{
		"vm:100": {guest("home", 100, "docker1"), guest("hetzner", 100, "docker1")},
		"vm:200": {guest("home", 200, "web"), guest("hetzner", 200, "web")},
		"vm:300": {guest("hetzner", 300, "mail")},
	}
	backups := []models.PBSBackup{
		{ID: "confirmed", VMID: "100", BackupType: "vm", BackupTime: confirmedTime, Instance: "pbs-main", Datastore: "backups", Owner: "home@pbs!token"},
		{ID: "later", VMID: "200", BackupType: "vm", BackupTime: laterTime, Instance: "pbs-main", Datastore: "backups", Owner: "home@pbs!token"},
		{ID: "hetzner-own", VMID: "300", BackupType: "vm", BackupTime: laterTime, Instance: "pbs-main", Datastore: "offsite", Owner: "hetzner@pbs!token"},
	}
	confirmers := map[models.PBSSnapshotRef]string{
		{BackupType: "vm", VMID: 100, Time: confirmedTime.Unix()}: "home",
	}
	points, err := FromPBSBackupsWithEvidence(backups, candidates, attributeBatchOverCandidates(backups, candidates, confirmers), laterTime)
	if err != nil {
		t.Fatal(err)
	}
	subjects := make(map[string]string, len(points))
	for _, point := range points {
		subjects[point.Details["vmid"].(string)] = point.SubjectResourceID
	}
	if subjects["200"] != "vm-home-200" {
		t.Fatalf("subjects = %+v, want VM 200 attributed through what the confirmed snapshot taught", subjects)
	}
}

func TestUnsettledPBSGuestResourceIDsNamesOnlyGuestsAnUnsettledSnapshotFits(t *testing.T) {
	candidate := func(instance, id string) GuestCandidate {
		return GuestCandidate{
			ResourceID: id, ResourceType: unifiedresources.ResourceTypeSystemContainer,
			InstanceName: instance, NodeName: "pmx1", VMID: 101,
		}
	}
	candidates := map[string][]GuestCandidate{
		"ct:101": {candidate("Home", "ct-home-101"), candidate("Hetzner pmx1", "ct-hetzner-101")},
		"ct:104": {candidate("Home", "ct-home-104"), candidate("Hetzner pmx1", "ct-hetzner-104")},
		"ct:105": {candidate("Home", "ct-home-105"), candidate("Hetzner pmx1", "ct-hetzner-105")},
	}
	backups := []models.PBSBackup{
		{ID: "tie", BackupType: "ct", VMID: "101"},
		{ID: "settled", BackupType: "ct", VMID: "104"},
		{ID: "running", BackupType: "ct", VMID: "105", InProgress: true},
		{ID: "no-guest", BackupType: "ct", VMID: "999"},
		// Attributed to a template the recovery candidates leave out: an answer,
		// not ambiguity among whatever other guests share its VMID.
		{ID: "template", BackupType: "ct", VMID: "106"},
	}
	candidates["ct:106"] = []GuestCandidate{candidate("Hetzner pmx1", "ct-hetzner-106")}
	got := UnsettledPBSGuestResourceIDs(backups, candidates, map[string]string{"settled": "Home", "template": "Home"})
	want := []string{"ct-hetzner-101", "ct-home-101"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("UnsettledPBSGuestResourceIDs() = %v, want %v", got, want)
	}
	if got := UnsettledPBSGuestResourceIDs(backups[1:2], candidates, map[string]string{"settled": "Home"}); got != nil {
		t.Fatalf("all settled = %v, want nil", got)
	}
}

func TestPBSCandidateResourceIDsNamesEveryGuestAnswered(t *testing.T) {
	candidates := map[string][]GuestCandidate{
		"vm:100": {
			{ResourceID: "vm-b", ResourceType: unifiedresources.ResourceTypeVM},
			{ResourceID: "vm-a", ResourceType: unifiedresources.ResourceTypeVM},
		},
		"ct:101": {{ResourceID: "ct-a", ResourceType: unifiedresources.ResourceTypeSystemContainer}},
	}
	want := []string{"ct-a", "vm-a", "vm-b"}
	if got := PBSCandidateResourceIDs(candidates); !reflect.DeepEqual(got, want) {
		t.Fatalf("PBSCandidateResourceIDs() = %v, want %v", got, want)
	}
}
