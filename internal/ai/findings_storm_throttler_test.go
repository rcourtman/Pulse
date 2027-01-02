package ai

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func newStormFinding(id, resourceID, title string) *Finding {
	return &Finding{
		ID:           id,
		ResourceID:   resourceID,
		ResourceName: resourceID,
		ResourceType: "vm",
		Title:        title,
		Severity:     FindingSeverityWarning,
		Category:     FindingCategoryReliability,
	}
}

func TestStormThrottler_BelowThresholdReturnsNil(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()

	if got := tr.observeLocked(newStormFinding("a", "vm/100", "high cpu"), base); got != nil {
		t.Fatalf("first emission below threshold: want nil, got %+v", got)
	}
	if got := tr.observeLocked(newStormFinding("b", "vm/100", "memory swap"), base.Add(5*time.Second)); got != nil {
		t.Fatalf("second emission below threshold: want nil, got %+v", got)
	}
}

func TestStormThrottler_CrossesThresholdEmitsStormFinding(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()

	tr.observeLocked(newStormFinding("a", "vm/100", "high cpu"), base)
	tr.observeLocked(newStormFinding("b", "vm/100", "memory swap"), base.Add(5*time.Second))
	got := tr.observeLocked(newStormFinding("c", "vm/100", "disk fill"), base.Add(10*time.Second))
	if got == nil {
		t.Fatal("third emission within window: expected storm finding, got nil")
	}
	if got.ID != stormFindingIDPrefix+"vm/100" {
		t.Errorf("storm finding ID: want %q, got %q", stormFindingIDPrefix+"vm/100", got.ID)
	}
	if got.Key != got.ID {
		t.Errorf("storm finding Key: want %q, got %q", got.ID, got.Key)
	}
	if got.Source != stormFindingSource {
		t.Errorf("storm finding Source: want %q, got %q", stormFindingSource, got.Source)
	}
	if got.Category != FindingCategoryReliability {
		t.Errorf("storm finding Category: want %q, got %q", FindingCategoryReliability, got.Category)
	}
	if got.Severity != FindingSeverityWarning {
		t.Errorf("storm finding Severity: want %q, got %q", FindingSeverityWarning, got.Severity)
	}
	if got.ResolvedAt != nil {
		t.Errorf("storm finding ResolvedAt: want nil (emit path), got %v", got.ResolvedAt)
	}
	if !strings.Contains(got.Evidence, "emissions=3") {
		t.Errorf("storm finding Evidence: want emissions=3, got %q", got.Evidence)
	}
	// Title and Description should reference the resource name freshest contributor.
	if !strings.Contains(got.Title, "vm/100") {
		t.Errorf("storm finding Title: want resource name, got %q", got.Title)
	}
	if !strings.Contains(got.Description, "high cpu") || !strings.Contains(got.Description, "disk fill") {
		t.Errorf("storm finding Description: want contributor titles, got %q", got.Description)
	}
}

func TestStormThrottler_FiltersStormFindingSource(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()
	// Many emissions whose Source is the storm-finding source should NOT
	// count toward threshold — this is the cycle guard.
	for i := 0; i < 10; i++ {
		f := newStormFinding(fmt.Sprintf("s%d", i), "vm/200", "some title")
		f.Source = stormFindingSource
		if got := tr.observeLocked(f, base.Add(time.Duration(i)*time.Second)); got != nil {
			t.Fatalf("storm-source emission %d should be filtered, got %+v", i, got)
		}
	}
}

func TestStormThrottler_FiltersPatrolRuntimeResource(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()
	for i := 0; i < 10; i++ {
		f := newStormFinding(fmt.Sprintf("p%d", i), patrolRuntimeResourceID, "patrol error")
		if got := tr.observeLocked(f, base.Add(time.Duration(i)*time.Second)); got != nil {
			t.Fatalf("ai-service emission %d should be filtered, got %+v", i, got)
		}
	}
}

func TestStormThrottler_FiltersEmptyResourceID(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()
	for i := 0; i < 10; i++ {
		f := newStormFinding(fmt.Sprintf("e%d", i), "   ", "anon")
		if got := tr.observeLocked(f, base.Add(time.Duration(i)*time.Second)); got != nil {
			t.Fatalf("empty-resource emission %d should be filtered, got %+v", i, got)
		}
	}
}

func TestStormThrottler_WindowEvictionPreventsFalsePositive(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()
	// Two emissions then a long pause; third emission outside window
	// should NOT trip threshold because the first two have aged out.
	tr.observeLocked(newStormFinding("a", "vm/300", "x"), base)
	tr.observeLocked(newStormFinding("b", "vm/300", "y"), base.Add(2*time.Second))
	got := tr.observeLocked(newStormFinding("c", "vm/300", "z"), base.Add(stormWindow+30*time.Second))
	if got != nil {
		t.Fatalf("emission outside window should not trigger storm: %+v", got)
	}
}

func TestStormThrottler_LRUEvictsOldestClusterAtCap(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	tr.cap = 3
	base := time.Now()
	// Fill cap with three clusters, each touched at increasing times.
	tr.observeLocked(newStormFinding("a", "vm/A", "a"), base)
	tr.observeLocked(newStormFinding("b", "vm/B", "b"), base.Add(1*time.Second))
	tr.observeLocked(newStormFinding("c", "vm/C", "c"), base.Add(2*time.Second))
	// Fourth cluster forces LRU eviction; vm/A is oldest.
	tr.observeLocked(newStormFinding("d", "vm/D", "d"), base.Add(3*time.Second))
	if _, ok := tr.clusters["vm/A"]; ok {
		t.Errorf("LRU eviction: expected oldest cluster vm/A to be evicted; clusters: %v", clusterKeys(tr))
	}
	if _, ok := tr.clusters["vm/D"]; !ok {
		t.Errorf("LRU eviction: expected current cluster vm/D to be present; clusters: %v", clusterKeys(tr))
	}
	if len(tr.clusters) > tr.cap {
		t.Errorf("LRU eviction: cluster count %d exceeds cap %d", len(tr.clusters), tr.cap)
	}
}

func TestStormThrottler_StormFindingPointsAtFreshestContributor(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()
	a := newStormFinding("a", "vm/400", "cpu pegged")
	a.ResourceName = "vm-name-A"
	a.Node = "pve-01"
	tr.observeLocked(a, base)
	b := newStormFinding("b", "vm/400", "swap pressure")
	b.ResourceName = "vm-name-B"
	b.Node = "pve-01"
	tr.observeLocked(b, base.Add(5*time.Second))
	c := newStormFinding("c", "vm/400", "disk fill")
	c.ResourceName = "vm-name-C"
	c.Node = "pve-02"
	got := tr.observeLocked(c, base.Add(10*time.Second))
	if got == nil {
		t.Fatal("expected storm finding emission")
	}
	if got.ResourceName != "vm-name-C" {
		t.Errorf("freshest resource name: want vm-name-C, got %q", got.ResourceName)
	}
	if got.Node != "pve-02" {
		t.Errorf("freshest node: want pve-02, got %q", got.Node)
	}
}

func TestStormThrottler_ResolveSentinelAfterQuietWindow(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()
	// Cross threshold so the cluster has an emitted storm finding.
	tr.observeLocked(newStormFinding("a", "vm/500", "x"), base)
	tr.observeLocked(newStormFinding("b", "vm/500", "y"), base.Add(1*time.Second))
	emit := tr.observeLocked(newStormFinding("c", "vm/500", "z"), base.Add(2*time.Second))
	if emit == nil {
		t.Fatal("expected storm finding emission to seed lastEmittedAt")
	}
	// Long pause — well past 2 * stormWindow with no further activity.
	// Next emission within the same cluster should return a resolve
	// sentinel (ResolvedAt non-nil, ID set to the emitted storm finding).
	resolve := tr.observeLocked(newStormFinding("d", "vm/500", "much later"), base.Add(2*stormWindow+30*time.Second))
	if resolve == nil {
		t.Fatal("expected resolve sentinel after quiet window, got nil")
	}
	if resolve.ResolvedAt == nil {
		t.Errorf("resolve sentinel: want ResolvedAt non-nil, got nil")
	}
	if resolve.ID != stormFindingIDPrefix+"vm/500" {
		t.Errorf("resolve sentinel ID: want %q, got %q", stormFindingIDPrefix+"vm/500", resolve.ID)
	}
}

func TestStormThrottler_RefreshesStormFindingWhileAboveThreshold(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()
	tr.observeLocked(newStormFinding("a", "vm/600", "x"), base)
	tr.observeLocked(newStormFinding("b", "vm/600", "y"), base.Add(1*time.Second))
	first := tr.observeLocked(newStormFinding("c", "vm/600", "z"), base.Add(2*time.Second))
	if first == nil {
		t.Fatal("expected first storm finding emission")
	}
	// 4th distinct emission while still inside the window should also
	// return the storm finding (with incremented count) so the caller
	// can re-enter it through Add — Add dedups on the stable ID.
	second := tr.observeLocked(newStormFinding("d", "vm/600", "w"), base.Add(3*time.Second))
	if second == nil {
		t.Fatal("expected refresh storm finding on 4th emission, got nil")
	}
	if second.ID != first.ID {
		t.Errorf("refresh storm finding: want same ID %q, got %q", first.ID, second.ID)
	}
	if !strings.Contains(second.Evidence, "emissions=4") {
		t.Errorf("refresh storm finding evidence: want emissions=4, got %q", second.Evidence)
	}
}

func TestStormThrottler_NilReceiverNoPanic(t *testing.T) {
	t.Parallel()
	var tr *findingStormThrottler
	if got := tr.observeLocked(newStormFinding("a", "vm/700", "x"), time.Now()); got != nil {
		t.Errorf("nil throttler: want nil result, got %+v", got)
	}
}

func clusterKeys(tr *findingStormThrottler) []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	keys := make([]string, 0, len(tr.clusters))
	for k := range tr.clusters {
		keys = append(keys, k)
	}
	return keys
}

func TestStormThrottler_FlapBelowThresholdReturnsNil(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()
	f := newStormFinding("f1", "vm/100", "container exited")

	for i := 0; i < findingFlapThreshold-1; i++ {
		if got := tr.observeFlapLocked(f, base.Add(time.Duration(i)*time.Hour)); got != nil {
			t.Fatalf("transition %d below threshold: want nil, got %+v", i+1, got)
		}
	}
}

func TestStormThrottler_FlapAtThresholdSummarisesWindow(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()
	f := newStormFinding("f1", "vm/100", "container exited")

	var got *FindingFlapping
	for i := 0; i < findingFlapThreshold; i++ {
		got = tr.observeFlapLocked(f, base.Add(time.Duration(i)*time.Hour))
	}
	if got == nil {
		t.Fatalf("expected flapping summary at threshold %d", findingFlapThreshold)
	}
	if got.TransitionCount != findingFlapThreshold {
		t.Errorf("TransitionCount = %d, want %d", got.TransitionCount, findingFlapThreshold)
	}
	if got.WindowHours != int(findingFlapWindow/time.Hour) {
		t.Errorf("WindowHours = %d, want %d", got.WindowHours, int(findingFlapWindow/time.Hour))
	}
	if !got.FirstTransitionAt.Equal(base) {
		t.Errorf("FirstTransitionAt = %v, want %v", got.FirstTransitionAt, base)
	}
	last := base.Add(time.Duration(findingFlapThreshold-1) * time.Hour)
	if !got.LastTransitionAt.Equal(last) {
		t.Errorf("LastTransitionAt = %v, want %v", got.LastTransitionAt, last)
	}
}

func TestStormThrottler_FlapWindowEvictionClearsLabel(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()
	f := newStormFinding("f1", "vm/100", "container exited")

	for i := 0; i < findingFlapThreshold; i++ {
		tr.observeFlapLocked(f, base.Add(time.Duration(i)*time.Minute))
	}
	// One more transition a day and an hour later: every earlier transition
	// has aged out, so the finding is a single recurrence again.
	if got := tr.observeFlapLocked(f, base.Add(findingFlapWindow+time.Hour)); got != nil {
		t.Fatalf("aged-out window still reported flapping: %+v", got)
	}
}

func TestStormThrottler_FlapHydratesFromPersistedLifecycle(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()
	f := newStormFinding("f1", "vm/100", "container exited")
	f.Lifecycle = []FindingLifecycleEvent{
		{At: base.Add(-3 * time.Hour), Type: "regressed"},
		{At: base.Add(-2 * time.Hour), Type: "auto_resolved"},
		{At: base.Add(-30 * time.Hour), Type: "regressed"}, // outside window
		{At: base.Add(-time.Hour), Type: FindingLifecycleFlapping, Metadata: map[string]string{"transition_count": "5"}},
	}

	got := tr.observeFlapLocked(f, base)
	if got == nil {
		t.Fatal("expected persisted lifecycle to hydrate the flap window")
	}
	// The flapping row's transition_count (5) already includes the two earlier
	// in-window transitions (-3h, -2h); adding the observed transition at base yields 6.
	if got.TransitionCount != 6 {
		t.Errorf("TransitionCount = %d, want 6", got.TransitionCount)
	}
	if !got.FirstTransitionAt.Equal(base.Add(-3 * time.Hour)) {
		t.Errorf("FirstTransitionAt = %v, want %v", got.FirstTransitionAt, base.Add(-3*time.Hour))
	}
}

func TestStormThrottler_FlapHydrationDoesNotDoubleCountOrResurrectExpired(t *testing.T) {
	t.Parallel()
	base := time.Now().UTC().Truncate(time.Second)

	t.Run("restart preserves exact count across pre-label and collapsed rows", func(t *testing.T) {
		tr := newFindingStormThrottler()
		f := newStormFinding("f-restart", "vm/100", "container exited")
		f.Lifecycle = []FindingLifecycleEvent{
			{At: base.Add(-5 * time.Hour), Type: "auto_resolved"},
			{At: base.Add(-4 * time.Hour), Type: "regressed"},
			{At: base.Add(-3 * time.Hour), Type: "auto_resolved"},
			{
				At:   base.Add(-1 * time.Hour),
				Type: FindingLifecycleFlapping,
				Metadata: map[string]string{
					"transition_count":    "5",
					"first_transition_at": base.Add(-5 * time.Hour).Format(time.RFC3339),
				},
			},
		}

		got := tr.observeFlapLocked(f, base)
		if got == nil {
			t.Fatal("expected flapping summary after 6th transition")
		}
		if got.TransitionCount != 6 {
			t.Errorf("TransitionCount = %d, want 6", got.TransitionCount)
		}
		if !got.FirstTransitionAt.Equal(base.Add(-5 * time.Hour)) {
			t.Errorf("FirstTransitionAt = %v, want %v", got.FirstTransitionAt, base.Add(-5*time.Hour))
		}
	})

	t.Run("expired pre-label rows are not resurrected by collapsed row", func(t *testing.T) {
		tr := newFindingStormThrottler()
		f := newStormFinding("f-expire", "vm/100", "container exited")
		f.Lifecycle = []FindingLifecycleEvent{
			{At: base.Add(-26 * time.Hour), Type: "auto_resolved"},
			{At: base.Add(-25 * time.Hour), Type: "regressed"},
			{At: base.Add(-23 * time.Hour), Type: "auto_resolved"},
			{
				At:   base.Add(-3 * time.Hour),
				Type: FindingLifecycleFlapping,
				Metadata: map[string]string{
					"transition_count":    "4",
					"first_transition_at": base.Add(-26 * time.Hour).Format(time.RFC3339),
				},
			},
		}

		// Only -23h, -3h, and base remain inside the 24h window (3 < threshold 4).
		if got := tr.observeFlapLocked(f, base); got != nil {
			t.Fatalf("expected expired pre-label transitions to age out, got %+v", got)
		}
	})

	t.Run("collapsed row without prior rows preserves first_transition_at", func(t *testing.T) {
		tr := newFindingStormThrottler()
		f := newStormFinding("f-truncated", "vm/100", "container exited")
		first := base.Add(-5 * time.Hour)
		f.Lifecycle = []FindingLifecycleEvent{
			{
				At:   base.Add(-1 * time.Hour),
				Type: FindingLifecycleFlapping,
				Metadata: map[string]string{
					"transition_count":    "5",
					"first_transition_at": first.Format(time.RFC3339),
				},
			},
		}

		got := tr.observeFlapLocked(f, base)
		if got == nil {
			t.Fatal("expected flapping summary")
		}
		if got.TransitionCount != 6 {
			t.Errorf("TransitionCount = %d, want 6", got.TransitionCount)
		}
		if !got.FirstTransitionAt.Equal(first) {
			t.Errorf("FirstTransitionAt = %v, want %v", got.FirstTransitionAt, first)
		}
	})

	t.Run("FindingsStore restart round-trip keeps exact flap transition count", func(t *testing.T) {
		firstStore := NewFindingsStore()
		firstStore.SetStormThrottler(newFindingStormThrottler())
		firstStore.Add(flapFinding())
		for i := 0; i < 3; i++ {
			firstStore.ResolveWithReason("docker:h/web:exited", "running again")
			firstStore.Add(flapFinding())
		}
		persisted := firstStore.Get("docker:h/web:exited")
		if persisted.Flapping == nil || persisted.Flapping.TransitionCount != 6 {
			t.Fatalf("pre-restart TransitionCount = %+v, want 6", persisted.Flapping)
		}

		restarted := NewFindingsStore()
		restarted.SetStormThrottler(newFindingStormThrottler())
		restarted.findings[persisted.ID] = persisted
		if !restarted.ResolveWithReason(persisted.ID, "running again") {
			t.Fatal("7th transition after restart failed")
		}
		after := restarted.Get(persisted.ID)
		if after.Flapping == nil || after.Flapping.TransitionCount != 7 {
			t.Fatalf("post-restart TransitionCount = %+v, want 7", after.Flapping)
		}
	})
}

func TestStormThrottler_DropsStaleContributorTitlesAfterQuietWindow(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	base := time.Now()

	tr.observeLocked(newStormFinding("old1", "vm/800", "stale cpu"), base)
	tr.observeLocked(newStormFinding("old2", "vm/800", "stale swap"), base.Add(5*time.Second))

	later := base.Add(stormWindow + 30*time.Second)
	tr.observeLocked(newStormFinding("new1", "vm/800", "disk fill"), later)
	tr.observeLocked(newStormFinding("new2", "vm/800", "backup stale"), later.Add(2*time.Second))
	got := tr.observeLocked(newStormFinding("new3", "vm/800", "io error"), later.Add(4*time.Second))
	if got == nil {
		t.Fatal("expected storm finding for new burst")
	}
	for _, want := range []string{"disk fill", "backup stale", "io error"} {
		if !strings.Contains(got.Description, want) {
			t.Errorf("Description missing current contributor %q: %q", want, got.Description)
		}
	}
	for _, stale := range []string{"stale cpu", "stale swap"} {
		if strings.Contains(got.Description, stale) {
			t.Errorf("Description leaked expired contributor %q: %q", stale, got.Description)
		}
	}
}

func TestStormThrottler_FlapTrackerLRUEvictsAtCap(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	tr.flapCap = 2
	base := time.Now()

	tr.observeFlapLocked(newStormFinding("a", "vm/1", "x"), base)
	tr.observeFlapLocked(newStormFinding("b", "vm/2", "x"), base.Add(time.Second))
	tr.observeFlapLocked(newStormFinding("c", "vm/3", "x"), base.Add(2*time.Second))
	if _, ok := tr.flaps["a"]; ok {
		t.Fatal("least-recently-touched flap tracker survived the cap")
	}
	if len(tr.flaps) != 2 {
		t.Fatalf("tracker count = %d, want 2", len(tr.flaps))
	}
}

func TestStormThrottler_FlapIgnoresEmptyID(t *testing.T) {
	t.Parallel()
	tr := newFindingStormThrottler()
	if got := tr.observeFlapLocked(&Finding{}, time.Now()); got != nil {
		t.Fatalf("empty ID must not be tracked, got %+v", got)
	}
	if len(tr.flaps) != 0 {
		t.Fatalf("empty ID created a tracker")
	}
}
