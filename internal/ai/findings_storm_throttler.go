// findings_storm_throttler.go implements the MVP finding-storm throttler.
//
// The throttler clusters new-finding emissions by ResourceID and, when a
// cluster crosses stormThreshold within stormWindow, emits a single
// meta-finding (FindingCategoryReliability, Source=stormFindingSource)
// that points the operator at the noisy resource instead of letting many
// per-symptom findings drown the surface.
//
// The observer (observeLocked) is called from FindingsStore.Add with the
// store mutex held; it owns its own internal mutex so the throttler does
// not couple to the store's lock-ordering invariants. The observer must
// NOT call back into FindingsStore.
//
// The same throttler owns flap detection (observeFlapLocked): a finding
// whose open/resolved state changes at least findingFlapThreshold times
// inside findingFlapWindow is "flapping". The store then collapses those
// transitions into one lifecycle entry carrying the count instead of
// appending one regressed/resolved row per change, and the attention
// projection reads the same constants so alert and finding surfaces agree
// on what "flapping" means.

package ai

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	stormWindow          = 60 * time.Second
	stormThreshold       = 3
	stormFindingSource   = "finding-storm"
	stormFindingIDPrefix = "finding-storm:"
	stormClusterCap      = 1024
	stormResolveReason   = "finding-storm:rate_dropped_below_threshold"

	// findingFlapWindow is the sliding window over which open/resolved
	// transitions count toward flapping. Twenty-four hours matches the
	// operator-visible complaint (eleven transitions in a day) rather than
	// the alert engine's five-minute notification-suppression window.
	findingFlapWindow = 24 * time.Hour
	// findingFlapThreshold is the number of open/resolved transitions inside
	// findingFlapWindow at which an item is labelled flapping. Four means
	// the condition came back at least twice; a single recurrence is a
	// regression, not a flap.
	findingFlapThreshold = 4
	// findingFlapTrackerCap bounds per-finding transition tracking.
	findingFlapTrackerCap = 4096
	// FindingLifecycleFlapping is the collapsed lifecycle event type that
	// stands in for the individual regressed/resolved rows while a finding
	// is flapping. Its metadata carries transition_count and window_hours.
	FindingLifecycleFlapping = "flapping"
)

// FindingFlapping summarises a finding whose open/resolved state keeps
// changing. It is stamped by the store while the transition count inside
// the window is at or above findingFlapThreshold and cleared otherwise.
type FindingFlapping struct {
	// TransitionCount is the number of open/resolved transitions observed
	// inside the window ending at LastTransitionAt.
	TransitionCount int `json:"transition_count"`
	// WindowHours is the length of the sliding window in hours.
	WindowHours int `json:"window_hours"`
	// FirstTransitionAt is the oldest transition still inside the window.
	FirstTransitionAt time.Time `json:"first_transition_at"`
	// LastTransitionAt is the most recent transition.
	LastTransitionAt time.Time `json:"last_transition_at"`
}

// findingFlapTracker holds the sliding window of open/resolved transition
// timestamps for one finding.
type findingFlapTracker struct {
	transitions   []time.Time
	hydrated      bool
	lastTouchedAt time.Time
}

// stormEmission pairs a finding emission time with its title so contributor
// titles expire with their emissions when the sliding window moves on.
type stormEmission struct {
	at    time.Time
	title string
}

// findingStormCluster carries per-clusterKey state: the sliding window of
// emissions, identity of the storm finding currently emitted for the cluster
// (if any), and the freshest contributor metadata so the storm finding's
// operator-facing pointer tracks the latest symptom.
type findingStormCluster struct {
	emissions        []stormEmission
	emittedFindingID string
	lastEmittedAt    time.Time
	lastTouchedAt    time.Time

	lastResourceID   string
	lastResourceName string
	lastResourceType string
	lastNode         string
}

// findingStormThrottler clusters new-finding emissions by clusterKey and
// emits a single storm finding per cluster while the cluster is above
// threshold. Safe for concurrent use.
type findingStormThrottler struct {
	mu       sync.Mutex
	clusters map[string]*findingStormCluster
	cap      int

	flaps   map[string]*findingFlapTracker
	flapCap int
}

func newFindingStormThrottler() *findingStormThrottler {
	return &findingStormThrottler{
		clusters: make(map[string]*findingStormCluster),
		cap:      stormClusterCap,
		flaps:    make(map[string]*findingFlapTracker),
		flapCap:  findingFlapTrackerCap,
	}
}

// observeLocked is invoked from FindingsStore.Add with the store mutex
// held. It returns:
//   - nil: no action.
//   - *Finding with ResolvedAt == nil: a storm finding the caller should
//     re-enter through s.Add. Re-entry with the same ID lands in the
//     existing-finding branch on subsequent emissions, so the storm
//     finding is updated rather than duplicated.
//   - *Finding with ResolvedAt != nil: a sentinel; the caller should
//     route through s.ResolveWithReason(finding.ID, stormResolveReason).
//
// The "Locked" suffix names the caller's lock state (s.mu held), not this
// method's — the throttler uses its own internal mutex.
func (t *findingStormThrottler) observeLocked(f *Finding, now time.Time) *Finding {
	if t == nil || f == nil || f.Source == stormFindingSource {
		return nil
	}
	clusterKey := strings.TrimSpace(f.ResourceID)
	// Skip unnamed findings and the shared patrol-runtime config bucket so a
	// provider-config loop never masquerades as a resource-level storm.
	if clusterKey == "" || clusterKey == patrolRuntimeResourceID {
		return nil
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	cluster, ok := t.clusters[clusterKey]
	if !ok {
		cluster = &findingStormCluster{}
		t.clusters[clusterKey] = cluster
	}
	cluster.lastTouchedAt = now

	cutoff := now.Add(-stormWindow)
	keep := cluster.emissions[:0]
	for _, em := range cluster.emissions {
		if !em.at.Before(cutoff) {
			keep = append(keep, em)
		}
	}
	cluster.emissions = append(keep, stormEmission{at: now, title: strings.TrimSpace(f.Title)})

	cluster.lastResourceID = f.ResourceID
	cluster.lastResourceName = f.ResourceName
	cluster.lastResourceType = f.ResourceType
	cluster.lastNode = f.Node

	pruneOldestByTime(t.clusters, t.cap, clusterKey, func(c *findingStormCluster) time.Time { return c.lastTouchedAt })

	count := len(cluster.emissions)
	if count >= stormThreshold {
		stormID := stormFindingIDPrefix + clusterKey
		cluster.emittedFindingID = stormID
		cluster.lastEmittedAt = now
		return t.buildStormFindingLocked(cluster, clusterKey, count, now)
	}

	// Below threshold. If a prior storm emission has aged out (no
	// refresh for at least 2 * stormWindow), signal the caller to
	// resolve it. This is the lazy auto-resolve documented in the
	// brief: it fires the next time any finding lands on the same
	// cluster, not on a separate sweep goroutine.
	if cluster.emittedFindingID != "" && !cluster.lastEmittedAt.IsZero() &&
		now.Sub(cluster.lastEmittedAt) >= 2*stormWindow {
		stormID := cluster.emittedFindingID
		cluster.emittedFindingID = ""
		cluster.lastEmittedAt = time.Time{}
		resolvedAt := now
		return &Finding{
			ID:         stormID,
			ResolvedAt: &resolvedAt,
		}
	}

	return nil
}

// pruneOldestByTime evicts the least-recently-touched entries (excluding
// protectKey) until m is at or under limit.
func pruneOldestByTime[V any](m map[string]V, limit int, protectKey string, touched func(V) time.Time) {
	if limit <= 0 || len(m) <= limit {
		return
	}
	type entry struct {
		key string
		at  time.Time
	}
	candidates := make([]entry, 0, len(m)-1)
	for k, v := range m {
		if k != protectKey {
			candidates = append(candidates, entry{key: k, at: touched(v)})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].at.Before(candidates[j].at)
	})
	excess := len(m) - limit
	for i := 0; i < excess && i < len(candidates); i++ {
		delete(m, candidates[i].key)
	}
}

// buildStormFindingLocked constructs the storm finding for a cluster.
// Called while t.mu is held. The finding has a stable ID so subsequent
// emissions on the same cluster dedup through FindingsStore.Add's
// existing-finding branch rather than spawning duplicates.
func (t *findingStormThrottler) buildStormFindingLocked(cluster *findingStormCluster, clusterKey string, count int, now time.Time) *Finding {
	resourceName := cluster.lastResourceName
	if strings.TrimSpace(resourceName) == "" {
		resourceName = clusterKey
	}
	stormID := stormFindingIDPrefix + clusterKey

	var titles []string
	seen := make(map[string]struct{}, len(cluster.emissions))
	for _, em := range cluster.emissions {
		if em.title == "" {
			continue
		}
		if _, dup := seen[em.title]; dup {
			continue
		}
		seen[em.title] = struct{}{}
		titles = append(titles, em.title)
	}
	if len(titles) > 8 {
		titles = titles[len(titles)-8:]
	}
	var contributorClause string
	if len(titles) > 0 {
		contributorClause = " Contributors: " + strings.Join(titles, "; ") + "."
	}
	description := fmt.Sprintf("Patrol has emitted %d distinct findings against %s within %s. Inspect this resource directly; the surface is showing several independent symptoms in a tight window.%s",
		count, resourceName, stormWindow, contributorClause)

	return &Finding{
		ID:             stormID,
		Key:            stormID,
		Severity:       FindingSeverityWarning,
		Category:       FindingCategoryReliability,
		ResourceID:     cluster.lastResourceID,
		ResourceName:   resourceName,
		ResourceType:   cluster.lastResourceType,
		Node:           cluster.lastNode,
		Title:          fmt.Sprintf("Multiple findings emitted against %s in %s", resourceName, stormWindow),
		Description:    description,
		Recommendation: "Inspect this resource directly; Patrol is surfacing several independent symptoms in a tight window.",
		Evidence:       fmt.Sprintf("clusterKey=%s emissions=%d windowSeconds=%d", clusterKey, count, int(stormWindow/time.Second)),
		Source:         stormFindingSource,
		DetectedAt:     now,
		LastSeenAt:     now,
	}
}

// observeFlapLocked records one open/resolved transition for f at now and
// returns the resulting FindingFlapping summary, or nil while the finding
// is below the flapping threshold. Like observeLocked it is called with
// the store mutex held and uses the throttler's own mutex; it never calls
// back into the store.
//
// The first observation of a finding hydrates the window from the
// finding's persisted lifecycle so a restart does not forget that an item
// was flapping until the next transition lands.
func (t *findingStormThrottler) observeFlapLocked(f *Finding, now time.Time) *FindingFlapping {
	if t == nil || f == nil {
		return nil
	}
	key := strings.TrimSpace(f.ID)
	if key == "" {
		return nil
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.flaps == nil {
		t.flaps = make(map[string]*findingFlapTracker)
	}
	tracker, ok := t.flaps[key]
	if !ok {
		tracker = &findingFlapTracker{}
		t.flaps[key] = tracker
	}
	if !tracker.hydrated {
		tracker.transitions = flapTransitionsFromLifecycle(f.Lifecycle, now)
		tracker.hydrated = true
	}
	tracker.lastTouchedAt = now
	tracker.transitions = append(trimFlapWindow(tracker.transitions, now), now)
	pruneOldestByTime(t.flaps, t.flapCap, key, func(tr *findingFlapTracker) time.Time { return tr.lastTouchedAt })

	return summarizeFlapTransitions(tracker.transitions, now)
}

// trimFlapWindow drops transitions older than findingFlapWindow before now.
func trimFlapWindow(transitions []time.Time, now time.Time) []time.Time {
	cutoff := now.Add(-findingFlapWindow)
	keep := transitions[:0]
	for _, ts := range transitions {
		if !ts.Before(cutoff) {
			keep = append(keep, ts)
		}
	}
	return keep
}

// summarizeFlapTransitions returns the flapping summary for a window of
// transition timestamps, or nil below the threshold. Shared by the finding
// store and the attention projection so both surfaces agree.
func summarizeFlapTransitions(transitions []time.Time, now time.Time) *FindingFlapping {
	inWindow := trimFlapWindow(append([]time.Time(nil), transitions...), now)
	if len(inWindow) < findingFlapThreshold {
		return nil
	}
	sort.Slice(inWindow, func(i, j int) bool { return inWindow[i].Before(inWindow[j]) })
	return &FindingFlapping{
		TransitionCount:   len(inWindow),
		WindowHours:       int(findingFlapWindow / time.Hour),
		FirstTransitionAt: inWindow[0],
		LastTransitionAt:  inWindow[len(inWindow)-1],
	}
}

// flapTransitionsFromLifecycle rebuilds the in-window transition timestamps
// from a persisted lifecycle log. A collapsed flapping row records the
// cumulative transition_count for its window (which already includes any
// pre-label individual rows kept for forensic detail), so only the unrecorded
// collapsed transitions are added, preserving first_transition_at without
// double-counting prior rows or resurrecting expired ones.
func flapTransitionsFromLifecycle(lifecycle []FindingLifecycleEvent, now time.Time) []time.Time {
	cutoff := now.Add(-findingFlapWindow)
	var all []time.Time
	for _, event := range lifecycle {
		if event.At.After(now) {
			continue
		}
		switch event.Type {
		case "regressed", "resolved", "auto_resolved":
			all = append(all, event.At)
		case FindingLifecycleFlapping:
			if event.At.Before(cutoff) {
				continue
			}
			count := 1
			if parsed, err := strconv.Atoi(event.Metadata["transition_count"]); err == nil && parsed > 0 {
				count = parsed
			}
			firstAt, hasFirst := time.Time{}, false
			if parsed, err := time.Parse(time.RFC3339, event.Metadata["first_transition_at"]); err == nil && !parsed.After(event.At) {
				firstAt, hasFirst = parsed, true
			}
			coverStart := event.At.Add(-findingFlapWindow)
			if hasFirst {
				coverStart = firstAt
			}
			covered, hasEarliest := 0, false
			for _, ts := range all {
				if !ts.Before(coverStart) && !ts.After(event.At) {
					covered++
					if hasFirst && ts.Sub(firstAt) < time.Second {
						hasEarliest = true
					}
				}
			}
			missing := max(count-covered, 1)
			if hasFirst && !hasEarliest {
				all = append(all, firstAt)
				missing--
			}
			for range missing {
				all = append(all, event.At)
			}
		}
	}
	return trimFlapWindow(all, now)
}
