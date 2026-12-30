package unifiedresources

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
)

// --- PhysicalDiskRiskFromAssessment ---

func TestPhysicalDiskRiskFromAssessment_HealthyNoReasons(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{Level: storagehealth.RiskHealthy}
	result := PhysicalDiskRiskFromAssessment(assessment)
	if result != nil {
		t.Error("healthy assessment with no reasons should return nil")
	}
}

func TestPhysicalDiskRiskFromAssessment_HealthyWithReasons(t *testing.T) {
	t.Parallel()
	// Edge case: healthy level but with reasons should still return a risk.
	assessment := storagehealth.Assessment{
		Level: storagehealth.RiskHealthy,
		Reasons: []storagehealth.Reason{
			{Code: "info", Severity: storagehealth.RiskHealthy, Summary: "All good"},
		},
	}
	result := PhysicalDiskRiskFromAssessment(assessment)
	if result == nil {
		t.Fatal("healthy assessment with reasons should return non-nil risk")
	}
	if result.Level != storagehealth.RiskHealthy {
		t.Errorf("expected healthy level, got %s", result.Level)
	}
	if len(result.Reasons) != 1 {
		t.Errorf("expected 1 reason, got %d", len(result.Reasons))
	}
}

func TestPhysicalDiskRiskFromAssessment_ConvertsReasons(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{
		Level: storagehealth.RiskCritical,
		Reasons: []storagehealth.Reason{
			{Code: "pending_sectors", Severity: storagehealth.RiskCritical, Summary: "Pending sectors detected (5)"},
			{Code: "reallocated_sectors", Severity: storagehealth.RiskWarning, Summary: "Reallocated sectors detected (4)"},
		},
	}
	result := PhysicalDiskRiskFromAssessment(assessment)
	if result == nil {
		t.Fatal("expected non-nil risk")
	}
	if result.Level != storagehealth.RiskCritical {
		t.Errorf("expected critical, got %s", result.Level)
	}
	if len(result.Reasons) != 2 {
		t.Fatalf("expected 2 reasons, got %d", len(result.Reasons))
	}
	if result.Reasons[0].Code != "pending_sectors" {
		t.Errorf("expected first reason code 'pending_sectors', got %q", result.Reasons[0].Code)
	}
	if result.Reasons[1].Severity != storagehealth.RiskWarning {
		t.Errorf("expected second reason severity warning, got %s", result.Reasons[1].Severity)
	}
}

func TestPhysicalDiskRiskFromAssessmentAndIncidents_IncludesDiskHealthIncidents(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{
		Level: storagehealth.RiskWarning,
		Reasons: []storagehealth.Reason{
			{Code: "reallocated_sectors", Severity: storagehealth.RiskWarning, Summary: "Reallocated sectors detected (2)"},
		},
	}
	incidents := []ResourceIncident{
		{Code: "truenas_smart", Severity: storagehealth.RiskCritical, Summary: "Device /dev/sdc has SMART test failures."},
		{Code: "truenas_smart", Severity: storagehealth.RiskCritical, Summary: "Device /dev/sdc has SMART test failures."},
	}

	result := PhysicalDiskRiskFromAssessmentAndIncidents(assessment, incidents)
	if result == nil {
		t.Fatal("expected non-nil risk")
	}
	if result.Level != storagehealth.RiskCritical {
		t.Fatalf("expected critical level, got %s", result.Level)
	}
	if len(result.Reasons) != 2 {
		t.Fatalf("expected 2 unique reasons, got %d", len(result.Reasons))
	}
	if result.Reasons[1].Code != "truenas_smart" {
		t.Fatalf("expected SMART incident reason, got %+v", result.Reasons)
	}
}

// --- physicalDiskAssessmentFromMeta ---

func TestPhysicalDiskAssessmentFromMeta_Nil(t *testing.T) {
	t.Parallel()
	assessment := physicalDiskAssessmentFromMeta(nil)
	if assessment.Level != storagehealth.RiskHealthy {
		t.Errorf("nil meta should produce healthy assessment, got %s", assessment.Level)
	}
	if len(assessment.Reasons) != 0 {
		t.Errorf("nil meta should have no reasons, got %d", len(assessment.Reasons))
	}
}

func TestPhysicalDiskAssessmentFromMeta_HealthyDisk(t *testing.T) {
	t.Parallel()
	meta := &PhysicalDiskMeta{
		Health:      "PASSED",
		Temperature: 35,
		Wearout:     95,
	}
	assessment := physicalDiskAssessmentFromMeta(meta)
	if assessment.Level != storagehealth.RiskHealthy {
		t.Errorf("healthy disk should produce healthy assessment, got %s", assessment.Level)
	}
}

func TestPhysicalDiskAssessmentFromMeta_PendingSectors(t *testing.T) {
	t.Parallel()
	meta := &PhysicalDiskMeta{
		Health: "PASSED",
		SMART: &SMARTMeta{
			PendingSectors: ptrInt64(3),
		},
	}
	assessment := physicalDiskAssessmentFromMeta(meta)
	if assessment.Level != storagehealth.RiskCritical {
		t.Errorf("pending sectors should produce critical assessment, got %s", assessment.Level)
	}

	foundPending := false
	for _, reason := range assessment.Reasons {
		if reason.Code == "pending_sectors" {
			foundPending = true
			break
		}
	}
	if !foundPending {
		t.Error("expected pending_sectors reason in assessment")
	}
}

// Heat is the alert disk temperature policy's to judge, never disk risk's.
func TestPhysicalDiskAssessmentFromMeta_HighTemperatureIsNotRisk(t *testing.T) {
	t.Parallel()
	meta := &PhysicalDiskMeta{
		Health:      "PASSED",
		Temperature: 72,
	}
	assessment := physicalDiskAssessmentFromMeta(meta)
	if assessment.Level != storagehealth.RiskHealthy || len(assessment.Reasons) != 0 {
		t.Errorf("72°C should leave the assessment healthy, got %+v", assessment)
	}
}

func TestPhysicalDiskAssessmentFromMeta_LowWearout(t *testing.T) {
	t.Parallel()
	meta := &PhysicalDiskMeta{
		Health:  "PASSED",
		Wearout: 3,
	}
	assessment := physicalDiskAssessmentFromMeta(meta)
	if assessment.Level != storagehealth.RiskCritical {
		t.Errorf("3%% wearout should produce critical assessment, got %s", assessment.Level)
	}
}

func TestPhysicalDiskAssessmentFromMeta_PercentageUsedProvesZeroLifeOnSATASSD(t *testing.T) {
	t.Parallel()
	percentageUsed := 100
	meta := &PhysicalDiskMeta{
		DiskType: "sata",
		Health:   "PASSED",
		Wearout:  0,
		SMART: &SMARTMeta{
			PercentageUsed: &percentageUsed,
		},
	}
	assessment := physicalDiskAssessmentFromMeta(meta)
	if assessment.Level != storagehealth.RiskCritical {
		t.Fatalf("reported percentage-used=100 should prove zero remaining life, got %s", assessment.Level)
	}
}

func TestPhysicalDiskAssessmentFromMeta_ReportedZeroWearoutUsesMediaType(t *testing.T) {
	t.Parallel()
	if assessment := physicalDiskAssessmentFromMeta(&PhysicalDiskMeta{
		DiskType: "ssd",
		Health:   "PASSED",
		Wearout:  0,
	}); assessment.Level != storagehealth.RiskCritical {
		t.Fatalf("reported SSD wearout=0 should be critical, got %+v", assessment)
	}
	if assessment := physicalDiskAssessmentFromMeta(&PhysicalDiskMeta{
		DiskType: "sata",
		Health:   "PASSED",
		Wearout:  0,
	}); assessment.Level != storagehealth.RiskHealthy {
		t.Fatalf("SATA transport without endurance evidence should remain neutral, got %+v", assessment)
	}
}

func TestPhysicalDiskAssessmentFromMeta_InvalidPercentageUsedRemainsUnknown(t *testing.T) {
	t.Parallel()
	percentageUsed := -4
	meta := &PhysicalDiskMeta{
		DiskType: "nvme",
		SMART: &SMARTMeta{
			PercentageUsed: &percentageUsed,
		},
	}
	assessment := physicalDiskAssessmentFromMeta(meta)
	if assessment.Level != storagehealth.RiskHealthy || len(assessment.Reasons) != 0 {
		t.Fatalf("invalid percentage used should remain neutral, got %+v", assessment)
	}
}

// --- physicalDiskStatus ---

func TestPhysicalDiskStatus_CriticalAssessment(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{Level: storagehealth.RiskCritical}
	got := physicalDiskStatus("SSD-Model", "PASSED", assessment)
	if got != StatusWarning {
		t.Errorf("critical assessment should produce warning status, got %s", got)
	}
}

func TestPhysicalDiskStatus_WarningAssessment(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{Level: storagehealth.RiskWarning}
	got := physicalDiskStatus("SSD-Model", "PASSED", assessment)
	if got != StatusWarning {
		t.Errorf("warning assessment should produce warning status, got %s", got)
	}
}

func TestPhysicalDiskStatus_PassedHealth(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{Level: storagehealth.RiskHealthy}
	got := physicalDiskStatus("SSD-Model", "PASSED", assessment)
	if got != StatusOnline {
		t.Errorf("passed health with healthy assessment should produce online, got %s", got)
	}
}

func TestPhysicalDiskStatus_OKHealth(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{Level: storagehealth.RiskHealthy}
	got := physicalDiskStatus("SSD-Model", "OK", assessment)
	if got != StatusOnline {
		t.Errorf("OK health should produce online, got %s", got)
	}
}

func TestPhysicalDiskStatus_FailedHealth(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{Level: storagehealth.RiskHealthy}
	got := physicalDiskStatus("Generic-SSD", "FAILED", assessment)
	if got != StatusOffline {
		t.Errorf("failed health on normal disk should produce offline, got %s", got)
	}
}

func TestPhysicalDiskStatus_FailedHealthWithFirmwareBug(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{Level: storagehealth.RiskHealthy}
	got := physicalDiskStatus("Samsung SSD 980 Pro", "FAILED", assessment)
	if got != StatusUnknown {
		t.Errorf("failed health on known-buggy disk should produce unknown, got %s", got)
	}
}

func TestPhysicalDiskStatus_UnknownHealth(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{Level: storagehealth.RiskHealthy}
	got := physicalDiskStatus("SSD-Model", "UNKNOWN", assessment)
	if got != StatusUnknown {
		t.Errorf("unknown health should produce unknown status, got %s", got)
	}
}

func TestPhysicalDiskStatus_EmptyHealth(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{Level: storagehealth.RiskHealthy}
	got := physicalDiskStatus("SSD-Model", "", assessment)
	if got != StatusUnknown {
		t.Errorf("empty health should produce unknown status, got %s", got)
	}
}

func TestPhysicalDiskStatus_CaseInsensitiveHealth(t *testing.T) {
	t.Parallel()
	assessment := storagehealth.Assessment{Level: storagehealth.RiskHealthy}
	got := physicalDiskStatus("SSD-Model", " passed ", assessment)
	if got != StatusOnline {
		t.Errorf("'passed' (lowercase with whitespace) should produce online, got %s", got)
	}
}

func TestPhysicalDiskStatus_AssessmentPrioritized(t *testing.T) {
	t.Parallel()
	// Even if health says "PASSED", a critical assessment should still produce warning.
	assessment := storagehealth.Assessment{
		Level: storagehealth.RiskCritical,
		Reasons: []storagehealth.Reason{
			{Code: "pending_sectors", Severity: storagehealth.RiskCritical, Summary: "bad sectors"},
		},
	}
	got := physicalDiskStatus("SSD-Model", "PASSED", assessment)
	if got != StatusWarning {
		t.Errorf("critical assessment should override healthy SMART status, got %s", got)
	}
}

// An agent and the Proxmox API describe the same disk in turn. Tags copied from
// one of them flipped on every poll and filled the change history (#2319).
func TestPhysicalDiskSeenByAgentAndProxmoxRecordsNoRepeatedChange(t *testing.T) {
	store := NewMemoryStore()
	adapter := NewMonitorAdapter(NewRegistry(store))
	snapshot := func(withProxmox bool) models.StateSnapshot {
		now := time.Now()
		s := models.StateSnapshot{
			Nodes: []models.Node{{ID: "pve-n", Name: "n", Instance: "pve", Status: "online", LastSeen: now, LinkedAgentID: "a"}},
			Hosts: []models.Host{{ID: "a", Hostname: "n", LinkedNodeID: "pve-n", Status: "online", LastSeen: now,
				Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{Device: "/dev/sdb", Serial: "S1", Type: "sata", Health: "PASSED"}}}}},
		}
		if withProxmox {
			s.PhysicalDisks = []models.PhysicalDisk{{ID: "pve-n-sdb", Node: "n", Instance: "pve", DevPath: "/dev/sdb", Serial: "S1", Type: "hdd", Health: "PASSED", Wearout: -1, LastChecked: now}}
		}
		return s
	}
	count := func() int {
		changes, err := store.GetRecentChanges("", time.Time{}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		return len(changes)
	}
	adapter.PopulateFromSnapshot(snapshot(true))
	adapter.PopulateFromSnapshot(snapshot(false))
	before := count()
	for i := 0; i < 5; i++ {
		adapter.PopulateFromSnapshot(snapshot(true))
		adapter.PopulateFromSnapshot(snapshot(false))
	}
	if added := count() - before; added != 0 {
		t.Fatalf("an unchanged disk added %d change records", added)
	}
}

func TestIssue7665PhysicalDiskProjectionKingstonA400(t *testing.T) {
	now := time.Now()

	// PVE-only Kingston A400 with raw wearout=1 projects unreported (-1) and healthy.
	pveRes, _ := resourceFromPhysicalDisk(models.PhysicalDisk{
		ID:          "pve-main:pve1:/dev/sda",
		Instance:    "pve-main",
		Node:        "pve1",
		DevPath:     "/dev/sda",
		Model:       "KINGSTON SA400S37960G",
		Serial:      "50026B7785000001",
		Type:        "ssd",
		Health:      "PASSED",
		Wearout:     1,
		LastChecked: now,
	})
	if pveRes.PhysicalDisk.Wearout != WearoutUnreported {
		t.Fatalf("PVE-only A400 Wearout = %d, want %d", pveRes.PhysicalDisk.Wearout, WearoutUnreported)
	}
	if pveRes.Status != StatusOnline || pveRes.PhysicalDisk.Risk != nil {
		t.Fatalf("PVE-only A400 Status=%s Risk=%+v, want online and nil risk", pveRes.Status, pveRes.PhysicalDisk.Risk)
	}

	// Real 0% spent Kingston A400 stays 0% and critical risk.
	spentRes, _ := resourceFromPhysicalDisk(models.PhysicalDisk{
		ID:          "pve-main:pve1:/dev/sdc",
		Instance:    "pve-main",
		Node:        "pve1",
		DevPath:     "/dev/sdc",
		Model:       "KINGSTON SA400S37240G",
		Serial:      "50026B7785000003",
		Type:        "ssd",
		Health:      "PASSED",
		Wearout:     0,
		LastChecked: now,
	})
	if spentRes.PhysicalDisk.Wearout != 0 || spentRes.PhysicalDisk.Risk == nil || spentRes.PhysicalDisk.Risk.Level != storagehealth.RiskCritical {
		t.Fatalf("spent A400 Wearout=%d Risk=%+v, want 0 and critical", spentRes.PhysicalDisk.Wearout, spentRes.PhysicalDisk.Risk)
	}

	// Agent-verified 99% used (1% remaining) preserves Wearout=1 and critical risk.
	used99 := 99
	wornRes, _ := resourceFromPhysicalDisk(models.PhysicalDisk{
		ID:              "pve-main:pve1:/dev/sdb",
		Instance:        "pve-main",
		Node:            "pve1",
		DevPath:         "/dev/sdb",
		Model:           "KINGSTON SA400S37960G",
		Serial:          "50026B7785000002",
		Type:            "ssd",
		Health:          "PASSED",
		Wearout:         1,
		SmartAttributes: &models.SMARTAttributes{PercentageUsed: &used99},
		LastChecked:     now,
	})
	if wornRes.PhysicalDisk.Wearout != 1 || wornRes.PhysicalDisk.Risk == nil || wornRes.PhysicalDisk.Risk.Level != storagehealth.RiskCritical {
		t.Fatalf("agent-verified worn A400 Wearout=%d Risk=%+v, want 1 and critical", wornRes.PhysicalDisk.Wearout, wornRes.PhysicalDisk.Risk)
	}
}
