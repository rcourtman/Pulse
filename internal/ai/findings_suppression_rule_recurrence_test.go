package ai

import "testing"

// A suppression rule is how somebody says "never again". It has to hold for a
// finding that was raised before the rule as well as for a new one.
func TestSuppressionRuleKeepsAResolvedFindingFromComingBack(t *testing.T) {
	t.Parallel()
	report := func() *Finding {
		return &Finding{
			ID: "a", ResourceID: "vm-1", ResourceName: "web", Severity: FindingSeverityWarning,
			Category: FindingCategoryBackup, Title: "No backup",
		}
	}
	ps := NewPatrolService(nil, nil)
	store := ps.findings
	ps.recordFinding(report())
	store.ResolveWithReason("a", "backed up")
	rule := store.AddSuppressionRule("vm-1", "web", FindingCategoryBackup, "backed up off-site")

	before := store.Get("a").Notice
	ps.recordFinding(report())
	if got := store.Get("a"); got.IsActive() || got.RegressionCount != 0 {
		t.Fatalf("the finding came back despite the rule: active %v, regressions %d", got.IsActive(), got.RegressionCount)
	} else if got.Notice != before {
		t.Fatalf("a message is now owed about a suppressed finding: %+v, was %+v", got.Notice, before)
	}

	if !store.DeleteSuppressionRule(rule.ID) {
		t.Fatal("rule was not deleted")
	}
	store.Add(report())
	if got := store.Get("a"); !got.IsActive() || got.RegressionCount != 1 {
		t.Fatalf("after the rule was deleted: active %v, regressions %d, want the finding back", got.IsActive(), got.RegressionCount)
	}
}
