package ai

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
)

func TestBuildFindingInvestigationRecord_FromSession(t *testing.T) {
	t.Parallel()
	detectedAt := time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	completedAt := detectedAt.Add(3 * time.Minute)
	finding := &Finding{
		ID:                     "finding-1",
		Key:                    "cpu-high",
		Severity:               FindingSeverityCritical,
		Category:               FindingCategoryPerformance,
		ResourceID:             "vm-100",
		ResourceName:           "web-server",
		ResourceType:           "vm",
		Node:                   "pve-1",
		Title:                  "High CPU",
		Description:            "CPU above threshold",
		Impact:                 "Workload stalls until CPU pressure clears.",
		Recommendation:         "Reduce CPU pressure",
		Evidence:               "cpu=96%",
		Source:                 "ai-analysis",
		FailureCause:           string(PatrolFailureCauseModelUnsupportedTools),
		DetectedAt:             detectedAt,
		InvestigationSessionID: "chat-1",
		InvestigationStatus:    string(InvestigationStatusCompleted),
		InvestigationOutcome:   string(InvestigationOutcomeFixQueued),
		LastInvestigatedAt:     &completedAt,
	}
	session := &InvestigationSession{
		ID:          "investigation-1",
		FindingID:   "finding-1",
		SessionID:   "chat-1",
		Status:      aicontracts.InvestigationStatusCompleted,
		StartedAt:   detectedAt.Add(time.Minute),
		CompletedAt: &completedAt,
		Outcome:     aicontracts.OutcomeFixQueued,
		ToolsUsed:   []string{"ssh.exec", "ssh.exec", "  "},
		EvidenceIDs: []string{"evidence-1"},
		Summary:     "Postgres was consuming CPU.",
		ApprovalID:  "approval-1",
		ProposedFix: &aicontracts.Fix{
			ID:          "fix-1",
			Description: "Restart postgres",
			Commands:    []string{"systemctl restart postgres"},
			RiskLevel:   "medium",
			TargetHost:  "pve-1",
			Rationale:   "Service is stuck in a busy loop",
		},
	}

	record := BuildFindingInvestigationRecord(finding, session)
	if record == nil {
		t.Fatal("expected investigation record")
	}
	if record.ID != "investigation-1" {
		t.Fatalf("record ID = %q, want investigation-1", record.ID)
	}
	if record.Subject.ResourceID != "vm-100" || record.Subject.Node != "pve-1" {
		t.Fatalf("unexpected subject: %#v", record.Subject)
	}
	if record.Trigger.FindingKey != "cpu-high" || record.Trigger.Title != "High CPU" {
		t.Fatalf("unexpected trigger: %#v", record.Trigger)
	}
	if record.Trigger.Cause != string(PatrolFailureCauseModelUnsupportedTools) {
		t.Fatalf("trigger cause = %q", record.Trigger.Cause)
	}
	if record.Conclusion != "Postgres was consuming CPU." {
		t.Fatalf("conclusion = %q", record.Conclusion)
	}
	// The investigation concluded, so its own fix replaces the recommendation
	// the finding carried from first look.
	if record.RecommendedAction != "Restart postgres" {
		t.Fatalf("recommended action = %q", record.RecommendedAction)
	}
	if record.Confidence != aicontracts.InvestigationRecordConfidenceMedium {
		t.Fatalf("confidence = %q", record.Confidence)
	}
	if len(record.Evidence) != 2 {
		t.Fatalf("expected finding and investigation evidence, got %#v", record.Evidence)
	}
	if len(record.ToolsUsed) != 1 || record.ToolsUsed[0] != "ssh.exec" {
		t.Fatalf("tools used not normalized: %#v", record.ToolsUsed)
	}
	if record.ProposedFix == nil || record.ProposedFix.RiskLevel != "medium" {
		t.Fatalf("expected proposed fix, got %#v", record.ProposedFix)
	}
	if record.ApprovalID != "approval-1" {
		t.Fatalf("approval ID = %q", record.ApprovalID)
	}
	if record.Impact != "Workload stalls until CPU pressure clears." {
		t.Fatalf("expected finding impact to propagate to record, got %q", record.Impact)
	}
	if record.Rollback == nil || len(record.Rollback) != 0 {
		t.Fatalf("expected normalized empty rollback slice, got %#v", record.Rollback)
	}
}

func TestBuildFindingInvestigationRecordCarriesTypedActionReference(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	finding := &Finding{ID: "finding-1", ResourceID: "vm:42", DetectedAt: now, InvestigationOutcome: string(InvestigationOutcomeFixQueued)}
	session := &InvestigationSession{
		ID: "investigation-1", FindingID: finding.ID, StartedAt: now, Outcome: aicontracts.OutcomeFixQueued,
		Action: &aicontracts.ActionReference{
			ActionID: "act-1", ProposalID: "proposal-1", ResourceID: "vm:42", CapabilityName: "restart", State: "pending_approval",
			Plan: aicontracts.ActionPlanInfo{ActionID: "act-1", PredictedBlastRadius: []string{"vm:42"}},
		},
	}
	record := BuildFindingInvestigationRecord(finding, session)
	if record == nil || record.Action == nil || record.Action.ActionID != "act-1" {
		t.Fatalf("record action = %#v", record)
	}
	session.Action.Plan.PredictedBlastRadius[0] = "mutated"
	if record.Action.Plan.PredictedBlastRadius[0] != "vm:42" {
		t.Fatal("record action reference must be an immutable copy")
	}
}

func TestEmptyInvestigationRecord_NormalizesRollback(t *testing.T) {
	t.Parallel()
	record := aicontracts.EmptyInvestigationRecord()
	if record.Rollback == nil || len(record.Rollback) != 0 {
		t.Fatalf("expected empty rollback slice on empty record, got %#v", record.Rollback)
	}
}

func TestAggregatePlanRollbackSteps(t *testing.T) {
	t.Parallel()
	t.Run("nil plan returns empty slice", func(t *testing.T) {
		got := AggregatePlanRollbackSteps(nil)
		if got == nil || len(got) != 0 {
			t.Fatalf("expected empty slice for nil plan, got %#v", got)
		}
	})

	t.Run("aggregates rollback strings from steps and drops empties", func(t *testing.T) {
		plan := &aicontracts.RemediationPlan{
			Steps: []aicontracts.RemediationStep{
				{Order: 1, Description: "Restart service", Rollback: "systemctl stop unit && restore prior config"},
				{Order: 2, Description: "Reseat datastore", Rollback: ""}, // empty rollback skipped
				{Order: 3, Description: "Re-enable cron", Rollback: "Disable cron and revert maintenance window"},
			},
		}
		got := AggregatePlanRollbackSteps(plan)
		want := []string{
			"systemctl stop unit && restore prior config",
			"Disable cron and revert maintenance window",
		}
		if len(got) != len(want) {
			t.Fatalf("expected %d rollback steps, got %d (%#v)", len(want), len(got), got)
		}
		for i, w := range want {
			if got[i] != w {
				t.Fatalf("step %d: expected %q, got %q", i, w, got[i])
			}
		}
	})

	t.Run("deduplicates identical rollback strings", func(t *testing.T) {
		plan := &aicontracts.RemediationPlan{
			Steps: []aicontracts.RemediationStep{
				{Order: 1, Rollback: "rollback-a"},
				{Order: 2, Rollback: "rollback-a"}, // duplicate
				{Order: 3, Rollback: "rollback-b"},
			},
		}
		got := AggregatePlanRollbackSteps(plan)
		if len(got) != 2 {
			t.Fatalf("expected 2 unique rollback steps, got %#v", got)
		}
	})
}

func TestFindingsStore_UpdateInvestigationRecord(t *testing.T) {
	t.Parallel()
	store := NewFindingsStore()
	store.Add(&Finding{
		ID:         "finding-1",
		Severity:   FindingSeverityWarning,
		Category:   FindingCategoryPerformance,
		ResourceID: "vm-100",
		Title:      "High CPU",
		DetectedAt: time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC),
	})

	record := &aicontracts.InvestigationRecord{
		ID:        "investigation-1",
		FindingID: "finding-1",
		Status:    aicontracts.InvestigationStatusCompleted,
		Outcome:   aicontracts.OutcomeFixVerified,
		Evidence:  []aicontracts.InvestigationRecordEvidence{},
	}
	if !store.UpdateInvestigationRecord("finding-1", record) {
		t.Fatal("UpdateInvestigationRecord failed")
	}
	updated := store.Get("finding-1")
	if updated == nil || updated.InvestigationRecord == nil {
		t.Fatalf("expected persisted investigation record, got %#v", updated)
	}
	if updated.InvestigationRecord.ID != "investigation-1" {
		t.Fatalf("record ID = %q", updated.InvestigationRecord.ID)
	}
	if store.UpdateInvestigationRecord("missing", record) {
		t.Fatal("expected false for missing finding")
	}
}

func TestPatrolInvestigationCompletionReplacesEarlyActionProjection(t *testing.T) {
	t.Parallel()
	store := NewFindingsStore()
	store.Add(&Finding{ID: "finding-1", ResourceID: "vm-100", Title: "High CPU", DetectedAt: time.Now()})
	patrol := &PatrolService{findings: store}
	session := &InvestigationSession{ID: "investigation-1", FindingID: "finding-1", Summary: "Investigation in progress"}
	if !patrol.RefreshFindingInvestigationRecord("finding-1", session) {
		t.Fatal("early action projection was not recorded")
	}
	completed := time.Now()
	session.Status = aicontracts.InvestigationStatusCompleted
	session.CompletedAt = &completed
	session.Summary = "Final diagnosis supported by the completed reads"
	session.EvidenceIDs = []string{"final-evidence"}
	if !patrol.storeFindingInvestigationRecord("finding-1", session, false) {
		t.Fatal("completed investigation did not replace its early projection")
	}
	record := store.Get("finding-1").InvestigationRecord
	if record.Conclusion != session.Summary || record.CompletedAt == nil || len(record.Evidence) != 1 || record.Evidence[0].ID != "final-evidence" {
		t.Fatalf("completed evidence was lost: %#v", record)
	}
}

// A first-look recommendation is a guess made before any evidence was read.
// It stays while nothing has replaced it and goes once the investigation has
// written its own summary, so the record never shows the two side by side.
func TestBuildFindingInvestigationRecordDropsFirstLookRecommendationOnceConcluded(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	finding := &Finding{
		ID: "finding-1", ResourceID: "app-container-1", DetectedAt: now,
		Description: "nextcloud is unhealthy", Recommendation: "Restart nextcloud",
	}

	running := &InvestigationSession{ID: "investigation-1", FindingID: finding.ID, StartedAt: now}
	if got := BuildFindingInvestigationRecord(finding, running).RecommendedAction; got != "Restart nextcloud" {
		t.Fatalf("before a summary the first-look recommendation stays, got %q", got)
	}

	concluded := &InvestigationSession{
		ID: "investigation-1", FindingID: finding.ID, StartedAt: now,
		Summary: "nextcloud-db is stopped. Start nextcloud-db.",
	}
	record := BuildFindingInvestigationRecord(finding, concluded)
	if record.Conclusion != "nextcloud-db is stopped. Start nextcloud-db." {
		t.Fatalf("conclusion = %q", record.Conclusion)
	}
	if record.RecommendedAction != "" {
		t.Fatalf("a concluded investigation repeated the first-look recommendation: %q", record.RecommendedAction)
	}
}
