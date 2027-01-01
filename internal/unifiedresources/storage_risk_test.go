package unifiedresources

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
)

// --- StorageRiskFromAssessment ---

func TestStorageRiskFromAssessment_HealthyNoReasons(t *testing.T) {
	t.Parallel()
	got := StorageRiskFromAssessment(storagehealth.Assessment{Level: storagehealth.RiskHealthy})
	if got != nil {
		t.Error("healthy with no reasons should return nil")
	}
}

func TestStorageRiskFromAssessment_HealthyWithReasons(t *testing.T) {
	t.Parallel()
	got := StorageRiskFromAssessment(storagehealth.Assessment{
		Level: storagehealth.RiskHealthy,
		Reasons: []storagehealth.Reason{
			{Code: "info", Severity: storagehealth.RiskHealthy, Summary: "info"},
		},
	})
	if got == nil {
		t.Fatal("healthy with reasons should return non-nil")
	}
	if len(got.Reasons) != 1 {
		t.Errorf("expected 1 reason, got %d", len(got.Reasons))
	}
}

func TestStorageRiskFromAssessment_CriticalConvertsReasons(t *testing.T) {
	t.Parallel()
	got := StorageRiskFromAssessment(storagehealth.Assessment{
		Level: storagehealth.RiskCritical,
		Reasons: []storagehealth.Reason{
			{Code: "pending_sectors", Severity: storagehealth.RiskCritical, Summary: "Bad sectors"},
			{Code: "reallocated_sectors", Severity: storagehealth.RiskWarning, Summary: "Reallocated sectors"},
		},
	})
	if got == nil {
		t.Fatal("expected non-nil")
	}
	if got.Level != storagehealth.RiskCritical {
		t.Errorf("expected critical level, got %s", got.Level)
	}
	if len(got.Reasons) != 2 {
		t.Fatalf("expected 2 reasons, got %d", len(got.Reasons))
	}
	if got.Reasons[0].Code != "pending_sectors" || got.Reasons[1].Code != "reallocated_sectors" {
		t.Error("reasons should preserve order and codes")
	}
}

// --- StorageStatus ---

func TestStorageStatus_NilRisk(t *testing.T) {
	t.Parallel()
	got := StorageStatus(StatusOnline, nil)
	if got != StatusOnline {
		t.Errorf("nil risk should return base status, got %q", got)
	}
}

func TestStorageStatus_CriticalRisk(t *testing.T) {
	t.Parallel()
	risk := &StorageRisk{Level: storagehealth.RiskCritical}
	got := StorageStatus(StatusOnline, risk)
	if got != StatusWarning {
		t.Errorf("critical risk should promote to warning, got %q", got)
	}
}

func TestStorageStatus_WarningRisk(t *testing.T) {
	t.Parallel()
	risk := &StorageRisk{Level: storagehealth.RiskWarning}
	got := StorageStatus(StatusOnline, risk)
	if got != StatusWarning {
		t.Errorf("warning risk should promote to warning, got %q", got)
	}
}

func TestStorageStatus_CriticalRiskButAlreadyOffline(t *testing.T) {
	t.Parallel()
	risk := &StorageRisk{Level: storagehealth.RiskCritical}
	got := StorageStatus(StatusOffline, risk)
	if got != StatusOffline {
		t.Errorf("offline should not be overridden by risk, got %q", got)
	}
}

func TestStorageStatus_HealthyRisk(t *testing.T) {
	t.Parallel()
	risk := &StorageRisk{Level: storagehealth.RiskHealthy}
	got := StorageStatus(StatusOnline, risk)
	if got != StatusOnline {
		t.Errorf("healthy risk should preserve base, got %q", got)
	}
}

// --- md0/md1 on ordinary Linux ---

// Only a NAS vendor keeps system partitions on md0 and md1. On any other host
// they are ordinary arrays whose failure must reach the machine's own status.
func TestDegradedMD0ReachesGenericHostStatus(t *testing.T) {
	t.Parallel()
	raid := []models.HostRAIDArray{{
		Device: "/dev/md0", Level: "raid1", State: "clean, degraded",
		RequiredDevices: 2, TotalDevices: 1, ActiveDevices: 1, WorkingDevices: 1,
	}}
	resource, _ := resourceFromHost(models.Host{ID: "h1", Hostname: "nas", OSName: "debian", Status: "online", RAID: raid})
	if resource.Agent.StorageRisk == nil || resource.Agent.StorageRisk.Level != storagehealth.RiskCritical {
		t.Fatalf("storage risk = %+v, want critical", resource.Agent.StorageRisk)
	}
	resource, _ = resourceFromHost(models.Host{ID: "h2", Hostname: "nas", OSName: "Synology DSM", Status: "online", RAID: raid})
	if risk := resource.Agent.StorageRisk; risk != nil && risk.Level != storagehealth.RiskHealthy {
		t.Fatalf("Synology system array raised host risk %+v", risk)
	}
}
