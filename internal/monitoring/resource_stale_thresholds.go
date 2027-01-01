package monitoring

import (
	"sync/atomic"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

const (
	defaultProxmoxResourceStaleThreshold  = 60 * time.Second
	defaultPlatformResourceStaleThreshold = 120 * time.Second
)

// resourcePollIntervals are the poll cadences canonical resource freshness is
// derived from.
type resourcePollIntervals struct {
	pve time.Duration
	pbs time.Duration
	pmg time.Duration
}

// adaptiveResourcePollIntervals are the cadences freshness is derived from when
// an adaptive scheduler plans polling. It selects its own intervals and never
// reads the per-platform ones; a healthy instance's staleness score is near
// zero after every success, so its cadence stretches toward the scheduler's
// maximum interval, which bounds it. Freshness must cover that gap, or
// healthy Proxmox, PBS and PMG rows read stale, and Proxmox nodes lose their
// offline grace, for much of every cycle.
func adaptiveResourcePollIntervals(maxInterval time.Duration) resourcePollIntervals {
	return resourcePollIntervals{pve: maxInterval, pbs: maxInterval, pmg: maxInterval}
}

func resourcePollIntervalsForConfig(cfg *config.Config) resourcePollIntervals {
	if cfg != nil {
		config.Mu.RLock()
		adaptive := cfg.AdaptivePollingEnabled
		baseInterval := cfg.AdaptivePollingBaseInterval
		minInterval := cfg.AdaptivePollingMinInterval
		maxInterval := cfg.AdaptivePollingMaxInterval
		config.Mu.RUnlock()
		if adaptive {
			return adaptiveResourcePollIntervals(normalizedSchedulerConfig(SchedulerConfig{
				BaseInterval: baseInterval,
				MinInterval:  minInterval,
				MaxInterval:  maxInterval,
			}).MaxInterval)
		}
	}
	return resourcePollIntervals{
		pve: effectivePVEPollingIntervalForConfig(cfg),
		pbs: effectivePlatformPollingIntervalForConfig(cfg, "pbs"),
		pmg: effectivePlatformPollingIntervalForConfig(cfg, "pmg"),
	}
}

// ResourceStaleThresholdsForConfig derives canonical resource freshness from
// configured polling cadence: the per-platform intervals, or the adaptive
// scheduler's maximum interval when adaptive polling is enabled. A source
// should not be considered stale until it has missed at least one expected
// poll cycle plus the normal interval. A running monitor judges by
// Monitor.resourceStaleThresholds instead, which honours the runtime polling
// overrides its scheduler reads.
func ResourceStaleThresholdsForConfig(cfg *config.Config) map[unifiedresources.DataSource]time.Duration {
	return resourceStaleThresholdsForConfig(cfg, mock.IsMockEnabled(), currentMockResourceCadences())
}

// mockResourceCadences are the mock update loop's wall-clock refresh
// cadences, which stand in for poll intervals while mock mode is on. A nil
// cadence leaves its sources on the polled derivation.
type mockResourceCadences struct {
	proxmox      func() time.Duration
	supplemental func() time.Duration
}

func currentMockResourceCadences() mockResourceCadences {
	return mockResourceCadences{
		proxmox:      mock.ProxmoxRefreshInterval,
		supplemental: mock.SupplementalRefreshInterval,
	}
}

func resourceStaleThresholdsForConfig(
	cfg *config.Config,
	mockEnabled bool,
	mockCadences mockResourceCadences,
) map[unifiedresources.DataSource]time.Duration {
	return resourceStaleThresholdsForIntervals(resourcePollIntervalsForConfig(cfg), mockEnabled, mockCadences)
}

func resourceStaleThresholdsForIntervals(
	intervals resourcePollIntervals,
	mockEnabled bool,
	mockCadences mockResourceCadences,
) map[unifiedresources.DataSource]time.Duration {
	thresholds := map[unifiedresources.DataSource]time.Duration{
		unifiedresources.SourceProxmox: resourceStaleThresholdForPollInterval(
			intervals.pve,
			defaultProxmoxResourceStaleThreshold,
		),
		unifiedresources.SourcePBS: resourceStaleThresholdForPollInterval(
			intervals.pbs,
			defaultPlatformResourceStaleThreshold,
		),
		unifiedresources.SourcePMG: resourceStaleThresholdForPollInterval(
			intervals.pmg,
			defaultPlatformResourceStaleThreshold,
		),
	}
	// Mock mode's provider-backed fixtures (TrueNAS, VMware, availability)
	// deliver on the mock update loop's supplemental cadence rather than a
	// real poll schedule. Derive their freshness from that cadence the same
	// way the entries above derive theirs, so a slow mock tick (e.g. a large
	// PULSE_MOCK_UPDATE_INTERVAL on the public demo) does not flag every
	// provider-owned row as a stale source between refreshes.
	if mockEnabled && mockCadences.supplemental != nil {
		supplemental := resourceStaleThresholdForPollInterval(
			mockCadences.supplemental(),
			defaultPlatformResourceStaleThreshold,
		)
		thresholds[unifiedresources.SourceTrueNAS] = supplemental
		thresholds[unifiedresources.SourceVMware] = supplemental
		thresholds[unifiedresources.SourceAvailability] = supplemental
	}
	// Mock PVE nodes and guests are sighted on the update loop's Proxmox
	// cohort cadence, not the configured PVE poll interval. That cadence
	// stays inside the default threshold unless a single tick is slower than
	// its budget; then the threshold derives from it, never dropping below
	// the configured derivation.
	if mockEnabled && mockCadences.proxmox != nil {
		proxmox := resourceStaleThresholdForPollInterval(
			mockCadences.proxmox(),
			defaultProxmoxResourceStaleThreshold,
		)
		if proxmox > thresholds[unifiedresources.SourceProxmox] {
			thresholds[unifiedresources.SourceProxmox] = proxmox
		}
	}
	return thresholds
}

// UnifiedResourceSnapshotWithStaleThresholds is UnifiedResourceSnapshot
// plus the stale thresholds the snapshot's registry judged its sightings by.
// A consumer that rebuilds a registry from the snapshot, as the resources API
// does, judges by the same thresholds, so its stale pass and presentation
// agree with the monitor's views.
type monitorMockProvenanceSample struct {
	fence          mockModeFenceState
	aligned        bool
	retired        bool
	switches       uint64
	globalSwitches uint64
	hasStore       bool
}

func (s monitorMockProvenanceSample) isMock() bool {
	if s.aligned || s.retired || s.switches != s.globalSwitches {
		return true
	}
	if s.hasStore && !s.fence.registryCurrent {
		return true
	}
	return false
}

func (m *Monitor) captureMockProvenanceSample() monitorMockProvenanceSample {
	if m == nil {
		return monitorMockProvenanceSample{}
	}
	m.mu.RLock()
	hasStore := m.resourceStore != nil
	m.mu.RUnlock()
	return monitorMockProvenanceSample{
		fence:          m.mockModeFence.state(),
		aligned:        m.mockModeAlignedAtomic.Load(),
		retired:        m.retired.Load(),
		switches:       m.mockModeSwitchesAtomic.Load(),
		globalSwitches: mockModeSwitchCount.Load(),
		hasStore:       hasStore,
	}
}

func (m *Monitor) UnifiedResourceSnapshotWithStaleThresholds() ([]unifiedresources.Resource, time.Time, map[unifiedresources.DataSource]time.Duration) {
	resources, freshness, thresholds, _ := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
	return resources, freshness, thresholds
}

// UnifiedResourceSnapshotWithStaleThresholdsAndProvenance returns the
// canonical unified-resource seed, freshness, stale thresholds, and whether
// mock mode was active, transitioning, or still reflected in the monitor's
// alignment/fence/store provenance when the snapshot was captured.
func (m *Monitor) UnifiedResourceSnapshotWithStaleThresholdsAndProvenance() ([]unifiedresources.Resource, time.Time, map[unifiedresources.DataSource]time.Duration, bool) {
	genBefore := mock.ModeGeneration()
	mockBefore := mock.IsMockEnabled()
	m.refreshUnifiedResourceRead()

	before := m.captureMockProvenanceSample()
	view := m.currentUnifiedStateView()
	resources := unifiedSnapshotResources(view)
	m.applyPersistedMetadataToOwnedUnifiedResources(resources)
	after := m.captureMockProvenanceSample()
	if m != nil && m.testAfterProvenanceSample != nil {
		m.testAfterProvenanceSample()
	}

	mockAfter := mock.IsMockEnabled()
	genAfter := mock.ModeGeneration()

	isMock := view.mockMode || mockBefore || mockAfter ||
		genBefore&1 != 0 || genAfter&1 != 0 || genBefore != genAfter ||
		(m != nil && mockProvenanceBetween(before, after))
	return resources, view.freshness, view.staleThresholds, isMock
}

// mockProvenanceBetween reports whether a read bracketed by the two samples may
// still reflect mock data, or crossed a mode switch.
func mockProvenanceBetween(before, after monitorMockProvenanceSample) bool {
	if before.aligned || after.aligned || before.retired || after.retired ||
		before.switches != before.globalSwitches ||
		after.switches != after.globalSwitches ||
		before.switches != after.switches ||
		before.globalSwitches != after.globalSwitches ||
		before.fence.epoch != after.fence.epoch ||
		before.fence.lateFinishes != after.fence.lateFinishes {
		return true
	}
	return (before.hasStore || after.hasStore) && (!before.fence.registryCurrent || !after.fence.registryCurrent)
}

// UnifiedResourceSnapshotVersion returns the freshness and stale thresholds a
// UnifiedResourceSnapshotWithStaleThresholdsAndProvenance call would return
// now, without copying the estate, so a reader that keeps what it built from a
// snapshot can tell whether to take another. It refreshes the store like that
// call does. ok is false when only a full snapshot can answer: in or around
// mock mode, and for a store that does not report these itself.
func (m *Monitor) UnifiedResourceSnapshotVersion() (time.Time, map[unifiedresources.DataSource]time.Duration, bool) {
	genBefore := mock.ModeGeneration()
	if m == nil || mock.IsMockEnabled() {
		return time.Time{}, nil, false
	}
	m.refreshUnifiedResourceRead()

	before := m.captureMockProvenanceSample()
	m.mu.RLock()
	store := m.resourceStore
	m.mu.RUnlock()
	versioned, ok := store.(interface {
		unifiedresources.ReadState
		UnifiedResourceFreshnessStore
		StaleThresholds() map[unifiedresources.DataSource]time.Duration
	})
	if !ok {
		return time.Time{}, nil, false
	}
	freshness := versioned.UnifiedResourceFreshness()
	thresholds := versioned.StaleThresholds()
	after := m.captureMockProvenanceSample()
	if freshness.IsZero() || mockProvenanceBetween(before, after) ||
		mock.IsMockEnabled() || genBefore&1 != 0 || mock.ModeGeneration() != genBefore {
		return time.Time{}, nil, false
	}
	return freshness, thresholds, true
}

// unifiedSnapshotResources carries the captured generation's resolved History
// coordinates across the REST registry rebuild. Source-native IDs cannot always
// be reconstructed from presentation rows (notably TrueNAS and VMware). The
// targets already belong to this read, so never consult the live store again or
// guess from a display name. Copy top-level rows before decorating: mock views
// and cached read-state overlays may share their resource slice with readers.
// The copy is the caller's, so the persisted-metadata decoration that follows
// edits it in place rather than copying the estate a second time on every
// REST read and broadcast readiness pass.
func unifiedSnapshotResources(view monitorUnifiedStateView) []unifiedresources.Resource {
	resources := append([]unifiedresources.Resource(nil), view.resources...)
	if view.metricsTargets == nil {
		return resources
	}
	for i := range resources {
		// Missing in this captured generation is authoritative too; do not
		// carry a stale target from an earlier presentation row.
		resources[i].MetricsTarget = view.metricsTargets.MetricsTargetForResource(resources[i].ID)
	}
	return resources
}

// Headless readers need the same publication freshness as frontend state reads.
// Check the store before copying state, preserving the cheap warm-read path.
// The existing refresh boundary owns publication, provider and mode fencing.
func (m *Monitor) refreshUnifiedResourceRead() {
	m.refreshUnifiedResourceReadWithin(readPathRegistryFreshness)
}

// refreshUnifiedResourceReadForReader is the store's read refresher (see
// unifiedresources.RefreshForRead). A reader that acts on what it reads, such
// as a Patrol run an alert started, must see the poll that alert judged. The
// store is rebuilt only at ingest boundaries and on frontend and REST reads,
// so after a Proxmox poll it can hold the previous values for a whole agent
// report interval: an alert cleared at 3% while Patrol read 92% and reported
// the disk still full (14 Nov 2026). A store rebuilt within the shared
// freshness window can still predate that poll, so this one always rebuilds.
//
// Readers call it from their own goroutines, so it can arrive after Stop: a
// Patrol run still holding the store of a monitor a reload replaced. It shares
// the report-refresh gate, so Stop waits for one in flight and refuses later
// ones, and none reads the config a reload is rewriting.
func (m *Monitor) refreshUnifiedResourceReadForReader() {
	if m == nil {
		return
	}
	r := &m.agentReportRefresh
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		return
	}
	r.inFlight.Add(1)
	r.mu.Unlock()
	defer r.inFlight.Done()
	m.refreshUnifiedResourceReadWithin(0)
}

func (m *Monitor) refreshUnifiedResourceReadWithin(maxAge time.Duration) {
	if m == nil || mock.IsMockEnabled() {
		return
	}
	m.mu.RLock()
	store := m.resourceStore
	m.mu.RUnlock()
	if _, ok := store.(readRefreshResourceStore); !ok {
		return
	}
	// When the monitor's mockModeFence reports the registry is not current for
	// the active epoch (for example right after leaving mock mode or after a
	// late old-epoch publish), force maxAge=0 through both read-refresh checks
	// and TryReplaceRegistryForRead so the first live read actually replaces it.
	if !m.mockModeFence.registryCurrent() {
		maxAge = 0
	}
	if timed, ok := store.(interface{ LastRebuiltAt() time.Time }); ok {
		last := timed.LastRebuiltAt()
		if !last.IsZero() && maxAge > 0 && time.Since(last) < maxAge {
			return
		}
	}
	state, scope := m.currentStateWithScope()
	m.updateResourceStoreForReadWithin(state, scope, maxAge)
}

// unifiedResourceThresholdProjectionLister lists a read state with the stale
// thresholds the listed registry generation was judged by (MonitorAdapter,
// and any wrapper embedding one).
type unifiedResourceThresholdProjectionLister interface {
	GetAllWithMetricsTargetsAndStaleThresholds() ([]unifiedresources.Resource, map[string]unifiedresources.MetricsTarget, map[unifiedresources.DataSource]time.Duration)
}

type unifiedResourceReadOnlyThresholdProjectionLister interface {
	GetAllReadOnlyWithMetricsTargetsAndStaleThresholds() ([]unifiedresources.Resource, map[string]unifiedresources.MetricsTarget, map[unifiedresources.DataSource]time.Duration, unifiedresources.ReadGeneration)
}

type unifiedResourceReadGenerationPeeker interface {
	PeekReadGenerationAndStaleThresholds() (unifiedresources.ReadGeneration, map[unifiedresources.DataSource]time.Duration, bool)
}

// unifiedProjectionResourcesWithStaleThresholds lists a read state with the
// thresholds the listed generation was judged by: the resource store's
// configured ones, or nil (the registry defaults) for a read state that
// reports none, such as a view built from mock fixtures or a bare snapshot.
func unifiedProjectionResourcesWithStaleThresholds(
	lister unifiedResourceReadStateLister,
) ([]unifiedresources.Resource, MetricsTargetResourceStore, map[unifiedresources.DataSource]time.Duration, unifiedresources.ReadGeneration) {
	if projection, ok := lister.(unifiedResourceReadOnlyThresholdProjectionLister); ok {
		resources, targets, thresholds, gen := projection.GetAllReadOnlyWithMetricsTargetsAndStaleThresholds()
		return resources, projectionMetricsTargets(targets), thresholds, gen
	}
	if projection, ok := lister.(unifiedResourceThresholdProjectionLister); ok {
		resources, targets, thresholds := projection.GetAllWithMetricsTargetsAndStaleThresholds()
		return resources, projectionMetricsTargets(targets), thresholds, unifiedresources.ReadGeneration{}
	}
	resources, targets := unifiedProjectionResources(lister)
	return resources, targets, nil, unifiedresources.ReadGeneration{}
}

func (m *Monitor) resourceStaleThresholds() map[unifiedresources.DataSource]time.Duration {
	if m == nil || m.config == nil {
		return ResourceStaleThresholdsForConfig(nil)
	}
	return resourceStaleThresholdsForIntervals(
		m.resourcePollIntervals(),
		mock.IsMockEnabled(),
		currentMockResourceCadences(),
	)
}

// resourcePollIntervals reads the cadences the monitor's scheduler polls at.
// A fixed-cadence scheduler polls each platform at its base interval,
// honouring the runtime overrides: non-default tenant monitors poll against a
// detached config copy (#1619), so the settings API pushes saved PBS and PMG
// intervals into them as overrides, and freshness derived from m.config alone
// would judge those sources by an interval nothing polls at. A PVE interval
// change reloads every monitor from saved config instead, so the config value
// is already the live one. An adaptive scheduler never reads the per-platform
// intervals or their overrides, so they cannot move freshness there; it is
// judged by the longest interval that scheduler selects.
func (m *Monitor) resourcePollIntervals() resourcePollIntervals {
	if m.scheduler != nil {
		return adaptiveResourcePollIntervals(m.scheduler.MaxInterval())
	}
	return resourcePollIntervals{
		pve: m.BasePollInterval(InstanceTypePVE),
		pbs: m.BasePollInterval(InstanceTypePBS),
		pmg: m.BasePollInterval(InstanceTypePMG),
	}
}

func (m *Monitor) pveNodeOfflineGracePeriod() time.Duration {
	return m.resourceStaleThresholds()[unifiedresources.SourceProxmox]
}

// minPVEPollingInterval is the shortest cadence of the monitor loop.
const minPVEPollingInterval = 10 * time.Second

// pvePollingFloorForTest, when set, replaces minPVEPollingInterval.
var pvePollingFloorForTest atomic.Int64

// SetPVEPollingFloorForTest lets a test that runs the real monitor loop
// configure a shorter cadence than the product accepts. It returns a function
// that restores the product floor.
func SetPVEPollingFloorForTest(floor time.Duration) func() {
	previous := pvePollingFloorForTest.Swap(int64(floor))
	return func() { pvePollingFloorForTest.Store(previous) }
}

func effectivePVEPollingIntervalForConfig(cfg *config.Config) time.Duration {
	minInterval := minPVEPollingInterval
	if floor := time.Duration(pvePollingFloorForTest.Load()); floor > 0 {
		minInterval = floor
	}
	const maxInterval = time.Hour

	interval := minInterval
	if cfg != nil {
		config.Mu.RLock()
		if cfg.PVEPollingInterval > 0 {
			interval = cfg.PVEPollingInterval
		}
		config.Mu.RUnlock()
	}
	return clampInterval(interval, minInterval, maxInterval)
}

func effectivePlatformPollingIntervalForConfig(cfg *config.Config, platform string) time.Duration {
	if cfg == nil {
		return 60 * time.Second
	}
	config.Mu.RLock()
	pbsInterval := cfg.PBSPollingInterval
	pmgInterval := cfg.PMGPollingInterval
	config.Mu.RUnlock()
	switch platform {
	case "pbs":
		return clampInterval(pbsInterval, 10*time.Second, time.Hour)
	case "pmg":
		return clampInterval(pmgInterval, 10*time.Second, time.Hour)
	default:
		return 60 * time.Second
	}
}

func resourceStaleThresholdForPollInterval(interval, minimum time.Duration) time.Duration {
	if minimum <= 0 {
		minimum = defaultPlatformResourceStaleThreshold
	}
	if interval <= 0 {
		return minimum
	}
	threshold := interval * 2
	if threshold < minimum {
		return minimum
	}
	return threshold
}
