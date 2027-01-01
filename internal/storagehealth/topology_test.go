package storagehealth

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestAssessHostRAIDArrayDegraded(t *testing.T) {
	assessment := AssessHostRAIDArray(models.HostRAIDArray{
		Device:        "/dev/md2",
		State:         "degraded",
		TotalDevices:  2,
		ActiveDevices: 1,
		FailedDevices: 1,
	})

	if assessment.Level != RiskCritical {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskCritical)
	}
	if len(assessment.Reasons) == 0 || assessment.Reasons[0].Code != "raid_degraded" {
		t.Fatalf("unexpected reasons %+v", assessment.Reasons)
	}
}

func TestIssue2369CleanArrayWithSpare(t *testing.T) {
	// The count tuple supplied in #2369, without the new field: servers must
	// also correct the alert while an older collector is still installed.
	got := AssessHostRAIDArray(models.HostRAIDArray{
		Device: "/dev/md1", Level: "raid5", State: "clean",
		TotalDevices: 5, ActiveDevices: 4, WorkingDevices: 5, SpareDevices: 1,
	})
	if got.Level != RiskHealthy || len(got.Reasons) != 0 {
		t.Fatalf("healthy four-member array plus spare: level=%s reasons=%+v", got.Level, got.Reasons)
	}
}

func TestRAIDRequiredMemberHealth(t *testing.T) {
	tests := []struct {
		name       string
		array      models.HostRAIDArray
		want       RiskLevel
		degraded   bool
		rebuilding bool
	}{
		{"mdadm healthy spare", models.HostRAIDArray{State: "clean", RequiredDevices: 4, TotalDevices: 5, ActiveDevices: 4, WorkingDevices: 5, SpareDevices: 1}, RiskHealthy, false, false},
		{"legacy active healthy spare", models.HostRAIDArray{State: "active", TotalDevices: 5, ActiveDevices: 4, WorkingDevices: 5, SpareDevices: 1}, RiskHealthy, false, false},
		{"legacy mdstat healthy spare", models.HostRAIDArray{State: "active", TotalDevices: 4, ActiveDevices: 4, WorkingDevices: 5, SpareDevices: 1}, RiskHealthy, false, false},
		{"missing member not replaced by spare", models.HostRAIDArray{State: "clean", RequiredDevices: 4, TotalDevices: 4, ActiveDevices: 3, WorkingDevices: 4, SpareDevices: 1}, RiskCritical, true, false},
		{"mdstat deficit without failed counter", models.HostRAIDArray{State: "active", RequiredDevices: 4, TotalDevices: 4, ActiveDevices: 3, WorkingDevices: 4, SpareDevices: 1}, RiskCritical, true, false},
		{"legacy mdstat deficit", models.HostRAIDArray{State: "active, degraded", TotalDevices: 4, ActiveDevices: 3, WorkingDevices: 4, FailedDevices: 1, SpareDevices: 1}, RiskCritical, true, false},
		{"legacy unreconciled count deficit", models.HostRAIDArray{State: "clean", TotalDevices: 4, ActiveDevices: 3, WorkingDevices: 3, SpareDevices: 1}, RiskCritical, true, false},
		{"legacy negative total cannot corroborate spare", models.HostRAIDArray{State: "clean", TotalDevices: -1, ActiveDevices: 4, WorkingDevices: -1, SpareDevices: 1}, RiskHealthy, false, false},
		{"legacy missing state is not healthy corroboration", models.HostRAIDArray{TotalDevices: 5, ActiveDevices: 4, WorkingDevices: 5, SpareDevices: 1}, RiskCritical, true, false},
		{"failed member despite spare", models.HostRAIDArray{State: "clean", RequiredDevices: 4, TotalDevices: 6, ActiveDevices: 4, WorkingDevices: 5, FailedDevices: 1, SpareDevices: 1}, RiskCritical, true, false},
		{"explicit degraded state wins", models.HostRAIDArray{State: "clean, degraded", RequiredDevices: 4, TotalDevices: 5, ActiveDevices: 4, WorkingDevices: 5, SpareDevices: 1}, RiskCritical, true, false},
		{"zero active known members", models.HostRAIDArray{State: "active", RequiredDevices: 4, TotalDevices: 1, WorkingDevices: 1, SpareDevices: 1}, RiskCritical, true, false},
		{"legacy unknown active count", models.HostRAIDArray{State: "active", TotalDevices: 4}, RiskHealthy, false, false},
		{"healthy spare under scrub", models.HostRAIDArray{State: "clean", RequiredDevices: 4, TotalDevices: 5, ActiveDevices: 4, SpareDevices: 1, Operation: "check", RebuildPercent: 25}, RiskHealthy, false, false},
		{"healthy spare under resync", models.HostRAIDArray{State: "active", RequiredDevices: 4, TotalDevices: 5, ActiveDevices: 4, SpareDevices: 1, Operation: "resync", RebuildPercent: 25}, RiskHealthy, false, false},
		{"spare under recovery stays warning", models.HostRAIDArray{State: "active", RequiredDevices: 4, TotalDevices: 5, ActiveDevices: 4, SpareDevices: 1, Operation: "recovery", RebuildPercent: 25}, RiskWarning, false, true},
		{"spare under reshape stays warning", models.HostRAIDArray{State: "active", RequiredDevices: 4, TotalDevices: 5, ActiveDevices: 4, SpareDevices: 1, Operation: "reshape", RebuildPercent: 25}, RiskWarning, false, true},
		{"degraded recovery stays critical", models.HostRAIDArray{State: "active", RequiredDevices: 4, TotalDevices: 4, ActiveDevices: 3, SpareDevices: 1, Operation: "recovery", RebuildPercent: 25}, RiskCritical, true, true},
		{"scrub cannot mask deficit", models.HostRAIDArray{State: "active", RequiredDevices: 4, TotalDevices: 4, ActiveDevices: 3, SpareDevices: 1, Operation: "check", RebuildPercent: 25}, RiskCritical, true, false},
		{"mdadm failed with complete counts", models.HostRAIDArray{Level: "raid1", State: "clean, failed", RequiredDevices: 1, TotalDevices: 1, ActiveDevices: 1, WorkingDevices: 1}, RiskCritical, false, false},
		{"broken raid0", models.HostRAIDArray{Level: "raid0", State: "broken", RequiredDevices: 2, TotalDevices: 2, ActiveDevices: 2}, RiskCritical, false, false},
		{"inactive array", models.HostRAIDArray{Level: "raid5", State: "inactive", TotalDevices: 2, WorkingDevices: 2}, RiskCritical, false, false},
		{"inactive firmware container", models.HostRAIDArray{Level: "container", State: "inactive", TotalDevices: 2, WorkingDevices: 2}, RiskHealthy, false, false},
		{"offline array stays critical", models.HostRAIDArray{State: "offline", RequiredDevices: 4, TotalDevices: 5, ActiveDevices: 4, SpareDevices: 1}, RiskCritical, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.array.Device = "/dev/md1"
			got := AssessHostRAIDArray(tc.array)
			if got.Level != tc.want || hasReasonCode(got, "raid_degraded") != tc.degraded || hasReasonCode(got, "raid_rebuilding") != tc.rebuilding {
				t.Fatalf("assessment=%+v, want level=%s degraded=%v rebuilding=%v", got, tc.want, tc.degraded, tc.rebuilding)
			}
		})
	}
}

func TestAssessHostRAIDArrayRebuilding(t *testing.T) {
	assessment := AssessHostRAIDArray(models.HostRAIDArray{
		Device:         "/dev/md3",
		State:          "recovering",
		Operation:      "recovery",
		RebuildPercent: 42,
	})

	if assessment.Level != RiskWarning {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskWarning)
	}
}

func TestAssessHostRAIDArrayRecoveryOperationAlerts(t *testing.T) {
	assessment := AssessHostRAIDArray(models.HostRAIDArray{
		Device:         "/dev/md2",
		State:          "active, recovering",
		Operation:      "recovery",
		RebuildPercent: 12.6,
		TotalDevices:   2,
		ActiveDevices:  2,
	})

	if assessment.Level != RiskWarning {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskWarning)
	}
	if !hasReasonCode(assessment, "raid_rebuilding") {
		t.Fatalf("expected raid_rebuilding reason, got %+v", assessment.Reasons)
	}
}

func TestAssessHostRAIDArrayCheckOperationIsSilent(t *testing.T) {
	assessment := AssessHostRAIDArray(models.HostRAIDArray{
		Device:         "/dev/md2",
		State:          "active",
		Operation:      "check",
		RebuildPercent: 12.6,
		TotalDevices:   3,
		ActiveDevices:  3,
	})

	if assessment.Level != RiskHealthy {
		t.Fatalf("Level = %q, want %q; reasons=%+v", assessment.Level, RiskHealthy, assessment.Reasons)
	}
	if hasReasonCode(assessment, "raid_rebuilding") {
		t.Fatalf("did not expect raid_rebuilding for scrub operation, got %+v", assessment.Reasons)
	}
}

func TestAssessHostRAIDArrayResyncOperationIsSilent(t *testing.T) {
	assessment := AssessHostRAIDArray(models.HostRAIDArray{
		Device:         "/dev/md2",
		State:          "active, resyncing",
		Operation:      "resync",
		RebuildPercent: 12.6,
		TotalDevices:   2,
		ActiveDevices:  2,
	})

	if assessment.Level != RiskHealthy {
		t.Fatalf("Level = %q, want %q; reasons=%+v", assessment.Level, RiskHealthy, assessment.Reasons)
	}
	if hasReasonCode(assessment, "raid_rebuilding") {
		t.Fatalf("did not expect raid_rebuilding for resync operation, got %+v", assessment.Reasons)
	}
}

func hasReasonCode(assessment Assessment, code string) bool {
	for _, reason := range assessment.Reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}

func TestFilterVendorManagedSystemRAIDArrays(t *testing.T) {
	testCases := []struct {
		name        string
		host        models.Host
		arrays      []models.HostRAIDArray
		wantDevices []string
	}{
		{
			name: "synology filters md0 and md1",
			host: models.Host{
				Hostname: "synology",
				OSName:   "Synology DSM",
			},
			arrays: []models.HostRAIDArray{
				{Device: "/dev/md0"},
				{Device: "/dev/md1"},
				{Device: "/dev/md2"},
			},
			wantDevices: []string{"/dev/md2"},
		},
		{
			name: "qnap filters md9 and md13",
			host: models.Host{
				Hostname: "qnap",
				OSName:   "QNAP QTS",
			},
			arrays: []models.HostRAIDArray{
				{Device: "/dev/md9"},
				{Device: "/dev/md13"},
				{Device: "/dev/md2"},
			},
			wantDevices: []string{"/dev/md2"},
		},
		{
			name: "generic host keeps md arrays",
			host: models.Host{
				Hostname: "ubuntu",
				OSName:   "Ubuntu",
			},
			arrays: []models.HostRAIDArray{
				{Device: "/dev/md0"},
				{Device: "/dev/md2"},
			},
			wantDevices: []string{"/dev/md0", "/dev/md2"},
		},
		{
			name: "vendor letters inside a host name do not match",
			host: models.Host{
				Hostname: "woodsman",
				OSName:   "debian",
			},
			arrays:      []models.HostRAIDArray{{Device: "/dev/md0"}},
			wantDevices: []string{"/dev/md0"},
		},
		{
			name: "containerised agent on a NAS is matched by host name",
			host: models.Host{
				Hostname: "synology-1",
				OSName:   "alpine",
			},
			arrays:      []models.HostRAIDArray{{Device: "/dev/md0"}, {Device: "/dev/md2"}},
			wantDevices: []string{"/dev/md2"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			filtered := FilterVendorManagedSystemRAIDArrays(tc.host, tc.arrays)
			if len(filtered) != len(tc.wantDevices) {
				t.Fatalf("filtered count = %d, want %d", len(filtered), len(tc.wantDevices))
			}
			for i, want := range tc.wantDevices {
				if filtered[i].Device != want {
					t.Fatalf("filtered[%d].Device = %q, want %q", i, filtered[i].Device, want)
				}
			}
		})
	}
}

func TestAssessZFSPoolCriticalState(t *testing.T) {
	assessment := AssessZFSPool(models.ZFSPool{
		Name:  "tank",
		State: "FAULTED",
	})

	if assessment.Level != RiskCritical {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskCritical)
	}
}

func TestAssessZFSPoolErrors(t *testing.T) {
	assessment := AssessZFSPool(models.ZFSPool{
		Name:           "tank",
		State:          "ONLINE",
		ChecksumErrors: 3,
	})

	if assessment.Level != RiskWarning {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskWarning)
	}
}

func TestAssessUnraidStorageParityUnavailable(t *testing.T) {
	assessment := AssessUnraidStorage(models.HostUnraidStorage{
		ArrayStarted: true,
		Disks: []models.HostUnraidDisk{
			{Name: "parity", Role: "parity", Status: "disabled"},
			{Name: "disk1", Role: "data", Status: "online"},
		},
	})

	if assessment.Level != RiskCritical {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskCritical)
	}
	foundParity := false
	for _, reason := range assessment.Reasons {
		if reason.Code == "unraid_parity_unavailable" {
			foundParity = true
			break
		}
	}
	if !foundParity {
		t.Fatalf("unexpected reasons %+v", assessment.Reasons)
	}
}

func TestAssessUnraidStorageSyncInProgress(t *testing.T) {
	assessment := AssessUnraidStorage(models.HostUnraidStorage{
		ArrayStarted: true,
		SyncAction:   "check",
		SyncProgress: 65,
		Disks: []models.HostUnraidDisk{
			{Name: "parity", Role: "parity", Status: "online"},
			{Name: "disk1", Role: "data", Status: "online"},
		},
	})

	if assessment.Level != RiskWarning {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskWarning)
	}
	if len(assessment.Reasons) == 0 || assessment.Reasons[0].Code != "unraid_sync_active" {
		t.Fatalf("unexpected reasons %+v", assessment.Reasons)
	}
}

func TestAssessUnraidStoragePausedSyncIsNotInProgress(t *testing.T) {
	assessment := AssessUnraidStorage(models.HostUnraidStorage{
		ArrayStarted: true,
		SyncAction:   "check p paused",
		SyncProgress: 65,
		Disks: []models.HostUnraidDisk{
			{Name: "parity", Role: "parity", Status: "online"},
			{Name: "disk1", Role: "data", Status: "online"},
		},
	})
	if len(assessment.Reasons) != 1 || assessment.Reasons[0].Summary != "array check p paused (65%)" {
		t.Fatalf("unexpected reasons %+v", assessment.Reasons)
	}
}

func TestAssessUnraidStorageReportsWrongDisk(t *testing.T) {
	assessment := AssessUnraidStorage(models.HostUnraidStorage{
		ArrayState: "STOPPED",
		Disks: []models.HostUnraidDisk{
			{Name: "parity", Role: "parity", Status: "online", RawStatus: "DISK_OK"},
			{Name: "disk1", Role: "data", Status: "wrong", RawStatus: "DISK_WRONG", Device: "/dev/sdb"},
		},
	})
	if assessment.Level != RiskCritical || len(assessment.Reasons) != 1 || assessment.Reasons[0].Code != "unraid_wrong_disks" {
		t.Fatalf("wrong disk was not reported: %+v", assessment)
	}
}

func TestAssessUnraidStorageTreatsEmptyNoPresentSlotsAsUnprotected(t *testing.T) {
	assessment := AssessUnraidStorage(models.HostUnraidStorage{
		ArrayStarted: true,
		NumDisabled:  2,
		NumInvalid:   2,
		NumMissing:   0,
		Disks: []models.HostUnraidDisk{
			{Name: "parity", Role: "parity", Status: "missing", RawStatus: "DISK_NP_DSBL"},
			{Name: "md1p1", Device: "/dev/sde", Status: "online", RawStatus: "DISK_OK", SizeBytes: 5860522532},
			{Name: "disk5", Role: "data", Status: "missing", RawStatus: "DISK_NP", Slot: 5},
			{Name: "disk6", Role: "data", Status: "missing", RawStatus: "DISK_NP", Filesystem: "auto", Slot: 6},
			{Name: "parity2", Role: "parity", Status: "missing", RawStatus: "DISK_NP_DSBL", Filesystem: "auto", Slot: 29},
		},
	})

	if assessment.Level != RiskWarning {
		t.Fatalf("Level = %q, want %q; reasons %+v", assessment.Level, RiskWarning, assessment.Reasons)
	}
	foundNoParity := false
	for _, reason := range assessment.Reasons {
		switch reason.Code {
		case "unraid_no_parity":
			foundNoParity = true
		case "unraid_missing_disks", "unraid_parity_unavailable", "unraid_disabled_disks", "unraid_invalid_disks":
			t.Fatalf("unexpected failure reason for empty no-present slots: %+v", assessment.Reasons)
		}
	}
	if !foundNoParity {
		t.Fatalf("expected no-parity reason, got %+v", assessment.Reasons)
	}
}

func TestAssessUnraidStorageUsesDiskStatusesOverAggregateCounters(t *testing.T) {
	assessment := AssessUnraidStorage(models.HostUnraidStorage{
		ArrayStarted: true,
		SyncAction:   "check",
		NumDisabled:  1,
		NumInvalid:   1,
		NumMissing:   2,
		Disks: []models.HostUnraidDisk{
			{Name: "parity", Role: "parity", Status: "online"},
			{Name: "disk1", Role: "data", Status: "online"},
		},
	})

	if assessment.Level != RiskWarning {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskWarning)
	}
	for _, reason := range assessment.Reasons {
		if reason.Code == "unraid_disabled_disks" || reason.Code == "unraid_invalid_disks" || reason.Code == "unraid_missing_disks" {
			t.Fatalf("unexpected aggregate-count reason when structured disk state is healthy: %+v", assessment.Reasons)
		}
	}
}

func TestAssessUnraidStoragePreservesExplicitMissingMemberWithoutIdentity(t *testing.T) {
	assessment := AssessUnraidStorage(models.HostUnraidStorage{
		ArrayStarted: true,
		Disks: []models.HostUnraidDisk{
			{Name: "parity", Role: "parity", Status: "online"},
			{Name: "disk1", Role: "data", Status: "online"},
			{Name: "disk2", Role: "data", Status: "missing", RawStatus: "DISK_NP_MISSING", Filesystem: "auto"},
		},
	})

	if assessment.Level != RiskCritical {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskCritical)
	}
	for _, reason := range assessment.Reasons {
		if reason.Code == "unraid_missing_disks" {
			return
		}
	}
	t.Fatalf("explicit missing member without identity was not preserved: %+v", assessment.Reasons)
}

func TestAssessUnraidStoragePreservesGenuineStructuredMissingDisk(t *testing.T) {
	assessment := AssessUnraidStorage(models.HostUnraidStorage{
		ArrayStarted: true,
		Disks: []models.HostUnraidDisk{
			{Name: "parity", Role: "parity", Status: "online"},
			{Name: "disk1", Role: "data", Status: "online"},
			{Name: "disk2", Role: "data", Status: "missing", RawStatus: "DISK_NP", Serial: "EXPECTED-DISK"},
		},
	})

	if assessment.Level != RiskCritical {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskCritical)
	}
	for _, reason := range assessment.Reasons {
		if reason.Code == "unraid_missing_disks" {
			return
		}
	}
	t.Fatalf("genuine missing member was not preserved: %+v", assessment.Reasons)
}

func TestAssessUnraidStorageFallsBackToAggregateCountersWithoutDiskStatuses(t *testing.T) {
	assessment := AssessUnraidStorage(models.HostUnraidStorage{
		ArrayStarted: true,
		NumDisabled:  1,
		NumInvalid:   1,
	})

	if assessment.Level != RiskCritical {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskCritical)
	}
	foundDisabled := false
	foundInvalid := false
	for _, reason := range assessment.Reasons {
		if reason.Code == "unraid_disabled_disks" {
			foundDisabled = true
		}
		if reason.Code == "unraid_invalid_disks" {
			foundInvalid = true
		}
	}
	if !foundDisabled || !foundInvalid {
		t.Fatalf("unexpected reasons %+v", assessment.Reasons)
	}
}

func TestAssessPBSDatastoreUnavailable(t *testing.T) {
	assessment := AssessPBSDatastore(models.PBSDatastore{
		Name:   "backup-store",
		Status: "offline",
		Error:  "I/O error",
	})

	if assessment.Level != RiskCritical {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskCritical)
	}
	if len(assessment.Reasons) < 2 {
		t.Fatalf("expected multiple reasons, got %+v", assessment.Reasons)
	}
	if assessment.Reasons[0].Code != "pbs_datastore_error" && assessment.Reasons[0].Code != "pbs_datastore_state" {
		t.Fatalf("unexpected first reason %+v", assessment.Reasons[0])
	}
}

func TestAssessPBSDatastoreHighUsage(t *testing.T) {
	assessment := AssessPBSDatastore(models.PBSDatastore{
		Name:   "backup-store",
		Status: "online",
		Total:  100,
		Used:   93,
	})

	if assessment.Level != RiskWarning {
		t.Fatalf("Level = %q, want %q", assessment.Level, RiskWarning)
	}
	if len(assessment.Reasons) == 0 || assessment.Reasons[0].Code != "capacity_runway_low" {
		t.Fatalf("unexpected reasons %+v", assessment.Reasons)
	}
}

func TestAssessUnraidStoragePoolOnlyParity(t *testing.T) {
	zero, three := 0, 3
	for _, tc := range []struct {
		name        string
		count       *int
		wantWarning bool
	}{
		{"explicit pool-only", &zero, false},
		{"array without parity", &three, true},
		{"legacy unknown count", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assessment := AssessUnraidStorage(models.HostUnraidStorage{
				ArrayStarted: true, NumDisks: tc.count,
				Disks: []models.HostUnraidDisk{{Name: "cache", Role: "cache", Status: "online"}},
			})
			found := false
			for _, reason := range assessment.Reasons {
				if reason.Code == "unraid_no_parity" {
					found = true
				}
			}
			if found != tc.wantWarning {
				t.Fatalf("no-parity warning = %v; reasons %+v", found, assessment.Reasons)
			}
		})
	}
	assessment := AssessUnraidStorage(models.HostUnraidStorage{
		ArrayStarted: true, NumDisks: &zero, NumDisabled: 1,
	})
	if assessment.Level != RiskCritical {
		t.Fatalf("zero count masked disk failure: %+v", assessment)
	}
}
