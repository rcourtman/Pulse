package monitoring

import (
	"context"
	"errors"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/vmware"
	"github.com/rs/zerolog/log"
)

const defaultVMwarePollInterval = 60 * time.Second

// defaultVMwarePollTimeout bounds the whole inventory refresh, not each REST read.
const defaultVMwarePollTimeout = 20 * time.Second

func vmwarePollTimeout() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("PULSE_VMWARE_POLL_TIMEOUT")); raw != "" {
		if duration, err := time.ParseDuration(raw); err == nil && duration > 0 {
			return duration
		}
		// Environment input can contain private text; diagnose the setting,
		// not its value. A malformed value never disables the deadline.
		log.Warn().Dur("timeout", defaultVMwarePollTimeout).
			Msg("Invalid PULSE_VMWARE_POLL_TIMEOUT, using default")
	}
	return defaultVMwarePollTimeout
}

// VMwareConnectionPollError captures the last runtime poll error for one
// configured VMware connection.
type VMwareConnectionPollError struct {
	At       *time.Time `json:"at,omitempty"`
	Message  string     `json:"message,omitempty"`
	Category string     `json:"category,omitempty"`
}

// VMwareConnectionPollStatus summarizes the runtime polling state for one
// configured VMware connection.
type VMwareConnectionPollStatus struct {
	IntervalSeconds     int                        `json:"intervalSeconds"`
	LastAttemptAt       *time.Time                 `json:"lastAttemptAt,omitempty"`
	LastSuccessAt       *time.Time                 `json:"lastSuccessAt,omitempty"`
	ConsecutiveFailures int                        `json:"consecutiveFailures,omitempty"`
	LastError           *VMwareConnectionPollError `json:"lastError,omitempty"`
}

// VMwareConnectionObservedSummary summarizes the canonical resources the most
// recent successful poll contributed for one configured VMware connection.
type VMwareConnectionObservedSummary struct {
	CollectedAt *time.Time                      `json:"collectedAt,omitempty"`
	Hosts       int                             `json:"hosts"`
	VMs         int                             `json:"vms"`
	Datastores  int                             `json:"datastores"`
	Networks    int                             `json:"networks"`
	VIRelease   string                          `json:"viRelease,omitempty"`
	Degraded    bool                            `json:"degraded,omitempty"`
	IssueCount  int                             `json:"issueCount,omitempty"`
	Issues      []VMwareConnectionObservedIssue `json:"issues,omitempty"`
}

// VMwareConnectionObservedIssue summarizes one class of optional VMware reads
// that degraded an otherwise successful inventory refresh.
type VMwareConnectionObservedIssue struct {
	Stage       string `json:"stage,omitempty"`
	Category    string `json:"category,omitempty"`
	Message     string `json:"message,omitempty"`
	Occurrences int    `json:"occurrences,omitempty"`
}

// VMwareConnectionSummary merges poll health with the most recent discovered
// platform contribution for one configured VMware connection.
type VMwareConnectionSummary struct {
	Poll     *VMwareConnectionPollStatus      `json:"poll,omitempty"`
	Observed *VMwareConnectionObservedSummary `json:"observed,omitempty"`
}

type vmwareConnectionRuntimeStatus struct {
	lastAttemptAt       time.Time
	lastSuccessAt       time.Time
	lastError           *VMwareConnectionPollError
	consecutiveFailures int
	refusedLogins       int       // since the last success or edit
	retryAt             time.Time // set while repeated refusals hold back the next login
	observed            *VMwareConnectionObservedSummary
	observedIssueKey    string
}

type vmwareObservedTransition struct {
	action     string
	message    string
	issueCount int
}

type vmwarePollerProvider interface {
	Refresh(ctx context.Context) error
	Records() []unifiedresources.IngestRecord
	ActivityChanges() []unifiedresources.ResourceChange
	Snapshot() *vmware.InventorySnapshot
	Close()
}

// VMwarePoller manages periodic polling of configured VMware vCenter connections.
type VMwarePoller struct {
	multiTenant *config.MultiTenantPersistence

	mu sync.Mutex
	// providersByOrg is keyed by orgID, then connection ID.
	providersByOrg map[string]map[string]vmwarePollerProvider
	// configsByOrg is keyed by orgID, then connection ID.
	configsByOrg map[string]map[string]config.VMwareVCenterInstance
	// statusByOrg is keyed by orgID, then connection ID.
	statusByOrg map[string]map[string]*vmwareConnectionRuntimeStatus
	// Published cache batches are replaced or removed under mu, never edited
	// in place. Readers can hold an old batch while copying it outside mu.
	// cachedRecordsByOrg is keyed by orgID, then connection ID.
	cachedRecordsByOrg map[string]map[string][]unifiedresources.IngestRecord
	// cachedChangesByOrg is keyed by orgID, then connection ID.
	cachedChangesByOrg map[string]map[string][]unifiedresources.ResourceChange
	newProvider        func(config.VMwareVCenterInstance) (vmwarePollerProvider, error)
	cancel             context.CancelFunc
	stopped            chan struct{}
	wake               chan struct{}
	interval           time.Duration
	explicitInterval   bool
}

type vmwarePollerProviderEntry struct {
	orgID        string
	connectionID string
	provider     vmwarePollerProvider
	tracked      bool
	failing      bool
}

// NewVMwarePoller builds a new VMware poller with the provided interval.
func NewVMwarePoller(multiTenant *config.MultiTenantPersistence, interval time.Duration) *VMwarePoller {
	explicitInterval := interval > 0
	if interval <= 0 {
		interval = defaultVMwarePollInterval
	}

	stopped := make(chan struct{})
	close(stopped)

	poller := &VMwarePoller{
		multiTenant:        multiTenant,
		providersByOrg:     make(map[string]map[string]vmwarePollerProvider),
		configsByOrg:       make(map[string]map[string]config.VMwareVCenterInstance),
		statusByOrg:        make(map[string]map[string]*vmwareConnectionRuntimeStatus),
		cachedRecordsByOrg: make(map[string]map[string][]unifiedresources.IngestRecord),
		cachedChangesByOrg: make(map[string]map[string][]unifiedresources.ResourceChange),
		stopped:            stopped,
		wake:               make(chan struct{}, 1),
		interval:           interval,
		explicitInterval:   explicitInterval,
	}
	poller.newProvider = poller.defaultProvider
	return poller
}

// Start begins periodic VMware polling if the feature flag is enabled.
func (p *VMwarePoller) Start(ctx context.Context) {
	if p == nil || !vmware.IsFeatureEnabled() {
		return
	}
	startPollerLoop(ctx, &p.mu, &p.cancel, &p.stopped, p.syncConnections, p.pollAll, p.nextWaitDuration, p.wake)
}

// RetryNow polls without waiting for the next turn. Call it when the settings
// of the connection were saved or a test of them succeeded.
func (p *VMwarePoller) RetryNow(orgID, connID string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if status := p.statusByOrg[normalizeVMwareOrgID(orgID)][strings.TrimSpace(connID)]; status != nil {
		status.allowLogin()
	}
	p.mu.Unlock()
	wakePoller(p.wake)
}

func (s *vmwareConnectionRuntimeStatus) allowLogin() {
	s.refusedLogins = 0
	s.retryAt = time.Time{}
}

// Stop requests poller shutdown and waits up to five seconds for exit.
func (p *VMwarePoller) Stop() {
	if p == nil {
		return
	}

	p.mu.Lock()
	cancel := p.cancel
	stopped := p.stopped
	p.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if stopped == nil {
		return
	}

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()

	select {
	case <-stopped:
	case <-timer.C:
		log.Warn().
			Str("component", "vmware_poller").
			Str("action", "stop").
			Dur("timeout", 5*time.Second).
			Msg("VMware poller stop timed out waiting for shutdown")
	}
}

func (p *VMwarePoller) syncConnections() {
	if p == nil {
		return
	}
	if p.multiTenant == nil {
		log.Warn().
			Str("component", "vmware_poller").
			Str("action", "sync_connections").
			Msg("VMware poller cannot sync connections because multi-tenant persistence is nil")
		return
	}

	orgIDs, err := p.multiTenant.ListOrganizationIDs()
	if err != nil {
		log.Warn().
			Str("component", "vmware_poller").
			Str("action", "list_organizations").
			Err(err).
			Msg("VMware poller failed to list organizations")
		return
	}

	active := make(map[string]map[string]config.VMwareVCenterInstance, len(orgIDs))
	for _, orgID := range orgIDs {
		persistence, err := p.multiTenant.GetPersistence(orgID)
		if err != nil || persistence == nil {
			log.Warn().
				Str("component", "vmware_poller").
				Str("action", "get_persistence").
				Str("org_id", orgID).
				Err(err).
				Msg("VMware poller failed to open tenant persistence")
			continue
		}

		instances, err := persistence.LoadVMwareConfig()
		if err != nil {
			log.Warn().
				Str("component", "vmware_poller").
				Str("action", "load_vmware_config").
				Str("org_id", orgID).
				Err(err).
				Msg("VMware poller failed to load tenant VMware config")
			continue
		}

		activeByConnection := make(map[string]config.VMwareVCenterInstance)
		for _, instance := range instances {
			instance.ApplyDefaults()
			if !instance.Enabled {
				continue
			}
			connectionID := strings.TrimSpace(instance.ID)
			if connectionID == "" {
				continue
			}
			activeByConnection[connectionID] = instance
		}
		active[orgID] = activeByConnection
	}

	type buildFailure struct {
		orgID, connectionID string
		err                 error
	}
	var retired []vmwarePollerProvider
	var failures []buildFailure
	p.mu.Lock()
	defer func() {
		// Publish ownership and cache changes before touching the retired
		// transports or the log sink. The poll identity fence already rejects
		// late results from retired providers.
		p.mu.Unlock()
		for _, provider := range retired {
			provider.Close()
		}
		for _, failure := range failures {
			log.Warn().
				Str("component", "vmware_poller").
				Str("action", "build_provider").
				Str("org_id", failure.orgID).
				Str("connection_id", failure.connectionID).
				Err(failure.err).
				Msg("VMware poller failed to build provider")
		}
	}()

	for orgID, connectionMap := range active {
		if p.providersByOrg[orgID] == nil {
			p.providersByOrg[orgID] = make(map[string]vmwarePollerProvider)
		}
		if p.configsByOrg[orgID] == nil {
			p.configsByOrg[orgID] = make(map[string]config.VMwareVCenterInstance)
		}
		if p.cachedRecordsByOrg[orgID] == nil {
			p.cachedRecordsByOrg[orgID] = make(map[string][]unifiedresources.IngestRecord)
		}
		if p.cachedChangesByOrg[orgID] == nil {
			p.cachedChangesByOrg[orgID] = make(map[string][]unifiedresources.ResourceChange)
		}
		if p.statusByOrg[orgID] == nil {
			p.statusByOrg[orgID] = make(map[string]*vmwareConnectionRuntimeStatus)
		}

		for connectionID, instance := range connectionMap {
			existingConfig, exists := p.configsByOrg[orgID][connectionID]
			if exists && existingConfig == instance && p.providersByOrg[orgID][connectionID] != nil {
				continue
			}

			hadProvider := p.providersByOrg[orgID][connectionID] != nil
			if provider := p.providersByOrg[orgID][connectionID]; provider != nil {
				retired = append(retired, provider)
			}

			provider, err := p.newProvider(instance)
			if err != nil {
				at := time.Now().UTC()
				p.recordConnectionFailureLocked(orgID, connectionID, err, at)
				if hadProvider {
					if status := p.statusByOrg[orgID][connectionID]; status != nil {
						status.observed = nil
						status.observedIssueKey = ""
					}
				}
				delete(p.providersByOrg[orgID], connectionID)
				delete(p.cachedRecordsByOrg[orgID], connectionID)
				delete(p.cachedChangesByOrg[orgID], connectionID)
				p.configsByOrg[orgID][connectionID] = instance
				failures = append(failures, buildFailure{orgID: orgID, connectionID: connectionID, err: err})
				continue
			}

			if status := p.statusByOrg[orgID][connectionID]; status != nil {
				status.allowLogin()
			}
			p.providersByOrg[orgID][connectionID] = provider
			p.configsByOrg[orgID][connectionID] = instance
		}
	}

	for orgID, providers := range p.providersByOrg {
		activeConnections := active[orgID]
		for connectionID, provider := range providers {
			if _, ok := activeConnections[connectionID]; ok {
				continue
			}
			if provider != nil {
				retired = append(retired, provider)
			}
			delete(providers, connectionID)
		}
		if len(providers) == 0 && len(activeConnections) == 0 {
			delete(p.providersByOrg, orgID)
		}
	}
	for orgID, byConn := range p.configsByOrg {
		activeConnections := active[orgID]
		for connectionID := range byConn {
			if _, ok := activeConnections[connectionID]; !ok {
				delete(byConn, connectionID)
			}
		}
		if len(byConn) == 0 && len(activeConnections) == 0 {
			delete(p.configsByOrg, orgID)
		}
	}
	for orgID, byConn := range p.cachedRecordsByOrg {
		activeConnections := active[orgID]
		for connectionID := range byConn {
			if _, ok := activeConnections[connectionID]; !ok {
				delete(byConn, connectionID)
			}
		}
		if len(byConn) == 0 && len(activeConnections) == 0 {
			delete(p.cachedRecordsByOrg, orgID)
		}
	}
	for orgID, byConn := range p.cachedChangesByOrg {
		activeConnections := active[orgID]
		for connectionID := range byConn {
			if _, ok := activeConnections[connectionID]; !ok {
				delete(byConn, connectionID)
			}
		}
		if len(byConn) == 0 && len(activeConnections) == 0 {
			delete(p.cachedChangesByOrg, orgID)
		}
	}
	for orgID, byConn := range p.statusByOrg {
		activeConnections := active[orgID]
		for connectionID := range byConn {
			if _, ok := activeConnections[connectionID]; !ok {
				delete(byConn, connectionID)
			}
		}
		if len(byConn) == 0 && len(activeConnections) == 0 {
			delete(p.statusByOrg, orgID)
		}
	}
}

func (p *VMwarePoller) pollAll(ctx context.Context) {
	entries := p.providerEntries()
	if len(entries) == 0 || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	pm := getPollMetrics()
	pm.IncInFlight("vmware")
	defer pm.DecInFlight("vmware")
	// Each connection publishes its own result, so a vCenter that hangs until
	// its poll times out does not delay the others.
	pollConnectionsTogether(ctx, entries, func(entry vmwarePollerProviderEntry) {
		p.pollConnection(ctx, entry)
	})
}

func (p *VMwarePoller) pollConnection(ctx context.Context, entry vmwarePollerProviderEntry) {
	if entry.provider == nil || errors.Is(ctx.Err(), context.Canceled) {
		return
	}

	pollCtx, cancel := context.WithTimeout(ctx, vmwarePollTimeout())
	defer cancel()

	at := time.Now().UTC()
	var records []unifiedresources.IngestRecord
	var changes []unifiedresources.ResourceChange
	var snapshot *vmware.InventorySnapshot
	if err := refreshRecovered(pollCtx, func(ctx context.Context) error {
		if err := entry.provider.Refresh(ctx); err != nil || errors.Is(ctx.Err(), context.Canceled) {
			return err
		}
		records = cloneIngestRecords(entry.provider.Records())
		changes = cloneResourceChanges(entry.provider.ActivityChanges())
		snapshot = entry.provider.Snapshot()
		return nil
	}); err != nil {
		deadline := errors.Is(pollCtx.Err(), context.DeadlineExceeded)
		if errors.Is(ctx.Err(), context.Canceled) {
			return
		}
		p.mu.Lock()
		if entry.tracked && p.providersByOrg[entry.orgID][entry.connectionID] != entry.provider {
			p.mu.Unlock()
			return
		}
		p.recordConnectionFailureLocked(entry.orgID, entry.connectionID, err, at)
		p.mu.Unlock()
		pm := getPollMetrics()
		result := "error"
		// A provider can redact the underlying deadline in its diagnostic.
		// Keep deadline evidence from the poll context for failed reads only.
		if deadline || pm.classifyError(err) == "timeout" {
			result = "timeout"
		}
		pm.vmwarePollResults.WithLabelValues(result).Inc()
		log.Warn().
			Str("component", "vmware_poller").
			Str("action", "refresh").
			Str("org_id", entry.orgID).
			Str("connection_id", entry.connectionID).
			Err(err).
			Msg("VMware poller refresh failed")
		return
	}

	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}

	p.mu.Lock()
	if entry.tracked && p.providersByOrg[entry.orgID][entry.connectionID] != entry.provider {
		p.mu.Unlock()
		return
	}
	transition := p.recordConnectionSuccessLocked(entry.orgID, entry.connectionID, at, snapshot)
	if p.cachedRecordsByOrg[entry.orgID] == nil {
		p.cachedRecordsByOrg[entry.orgID] = make(map[string][]unifiedresources.IngestRecord)
	}
	if p.cachedChangesByOrg[entry.orgID] == nil {
		p.cachedChangesByOrg[entry.orgID] = make(map[string][]unifiedresources.ResourceChange)
	}
	p.cachedRecordsByOrg[entry.orgID][entry.connectionID] = records
	p.cachedChangesByOrg[entry.orgID][entry.connectionID] = changes
	p.mu.Unlock()
	getPollMetrics().vmwarePollResults.WithLabelValues("published").Inc()

	if transition != nil {
		event := log.Info()
		if strings.HasPrefix(transition.action, "refresh_partial") {
			event = log.Warn()
		}
		event.
			Str("component", "vmware_poller").
			Str("action", transition.action).
			Str("org_id", entry.orgID).
			Str("connection_id", entry.connectionID).
			Int("issue_count", transition.issueCount).
			Msg(transition.message)
	}
}

func (p *VMwarePoller) providerEntries() []vmwarePollerProviderEntry {
	if p == nil {
		return nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	now := time.Now()
	var entries []vmwarePollerProviderEntry
	for orgID, providers := range p.providersByOrg {
		for connectionID, provider := range providers {
			if provider == nil {
				continue
			}
			status := p.ensureConnectionRuntimeStatusLocked(orgID, connectionID)
			if now.Before(status.retryAt) {
				continue
			}
			entries = append(entries, vmwarePollerProviderEntry{
				orgID:        orgID,
				connectionID: connectionID,
				provider:     provider,
				tracked:      true,
				failing:      status.consecutiveFailures > 0,
			})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].orgID == entries[j].orgID {
			return entries[i].connectionID < entries[j].connectionID
		}
		return entries[i].orgID < entries[j].orgID
	})
	failingConnectionsLast(entries, func(entry vmwarePollerProviderEntry) bool { return entry.failing })
	return entries
}

func (p *VMwarePoller) defaultProvider(instance config.VMwareVCenterInstance) (vmwarePollerProvider, error) {
	client, err := vmware.NewClient(vmwareClientConfig(instance))
	if err != nil {
		return nil, err
	}
	return vmware.NewAPIProvider(vmware.ProviderMetadata{
		ConnectionID:   strings.TrimSpace(instance.ID),
		ConnectionName: strings.TrimSpace(instance.Name),
		VCenterHost:    strings.TrimSpace(instance.Host),
	}, client), nil
}

// vmwareClientConfig carries the connection's collection scope to the client.
// The provider-rebuild check compares whole instances, so toggling a scope
// checkbox rebuilds the provider and the old client stops collecting.
func vmwareClientConfig(instance config.VMwareVCenterInstance) vmware.ClientConfig {
	return vmware.ClientConfig{
		OutboundPolicy:     instance.OutboundPolicy,
		Host:               instance.Host,
		Port:               instance.Port,
		Username:           instance.Username,
		Password:           instance.Password,
		InsecureSkipVerify: instance.InsecureSkipVerify,
		Timeout:            20 * time.Second,
		SkipVMs:            !instance.MonitorVMs,
		SkipHosts:          !instance.MonitorHosts,
		SkipDatastores:     !instance.MonitorDatastores,
	}
}

func (p *VMwarePoller) nextWaitDuration(now time.Time) time.Duration {
	if p == nil || p.interval <= 0 {
		return defaultVMwarePollInterval
	}
	return p.interval
}

// ConnectionSummaries returns per-connection runtime poll health and discovered
// contribution summaries for the supplied VMware settings records.
func (p *VMwarePoller) ConnectionSummaries(orgID string, instances []config.VMwareVCenterInstance) map[string]VMwareConnectionSummary {
	if len(instances) == 0 {
		return nil
	}

	orgID = normalizeVMwareOrgID(orgID)
	summaries := make(map[string]VMwareConnectionSummary, len(instances))
	intervalSeconds := defaultVMwareConnectionPollIntervalSeconds()
	if p != nil {
		intervalSeconds = p.connectionPollIntervalSeconds()
	}

	for i := range instances {
		instance := instances[i]
		instance.ApplyDefaults()
		connID := strings.TrimSpace(instance.ID)
		if connID == "" {
			continue
		}

		summary := VMwareConnectionSummary{
			Poll: &VMwareConnectionPollStatus{
				IntervalSeconds: int(intervalSeconds),
			},
		}

		if p != nil {
			p.mu.Lock()
			status := p.cloneRuntimeStatusLocked(orgID, connID)
			p.mu.Unlock()
			if status != nil {
				summary.Poll.LastAttemptAt = cloneTimePointer(status.LastAttemptAt)
				summary.Poll.LastSuccessAt = cloneTimePointer(status.LastSuccessAt)
				summary.Poll.ConsecutiveFailures = status.ConsecutiveFailures
				summary.Poll.LastError = cloneVMwareConnectionPollError(status.LastError)
				summary.Observed = cloneVMwareObservedSummary(status.Observed)
			}
		}

		summaries[connID] = summary
	}

	return summaries
}

func (p *VMwarePoller) connectionPollIntervalSeconds() int {
	if p == nil {
		return defaultVMwareConnectionPollIntervalSeconds()
	}
	if p.interval < time.Second {
		return defaultVMwareConnectionPollIntervalSeconds()
	}
	return int(p.interval / time.Second)
}

func defaultVMwareConnectionPollIntervalSeconds() int {
	return int(defaultVMwarePollInterval / time.Second)
}

// GetCurrentRecords returns the latest known VMware records for the default org.
func (p *VMwarePoller) GetCurrentRecords() []unifiedresources.IngestRecord {
	return p.GetCurrentRecordsForOrg("default")
}

// SupplementalRecords implements the monitor supplemental-record provider contract.
// SupplementalRecordsMockMode binds native records to real infrastructure.
// Mock-mode publications must not read this cached inventory before the
// router's post-switch hook replaces the platform provider pair.
func (*VMwarePoller) SupplementalRecordsMockMode() bool { return false }

func (p *VMwarePoller) SupplementalRecords(_ *Monitor, orgID string) []unifiedresources.IngestRecord {
	return p.GetCurrentRecordsForOrg(orgID)
}

// SupplementalChanges implements the monitor supplemental-change provider contract.
func (p *VMwarePoller) SupplementalChanges(_ *Monitor, orgID string) []unifiedresources.ResourceChange {
	return p.GetCurrentChangesForOrg(orgID)
}

// SnapshotOwnedSources declares that VMware records are ingested through the
// supplemental resource path rather than legacy monitor snapshot slices.
func (p *VMwarePoller) SnapshotOwnedSources() []unifiedresources.DataSource {
	return []unifiedresources.DataSource{unifiedresources.SourceVMware}
}

// SnapshotOwnedSourcesForOrg is the tenant-aware variant of SnapshotOwnedSources.
func (p *VMwarePoller) SnapshotOwnedSourcesForOrg(string) []unifiedresources.DataSource {
	return []unifiedresources.DataSource{unifiedresources.SourceVMware}
}

// SupplementalInventoryReadyAt reports when the current org-scoped VMware
// inventory has reached a settled initial baseline that has to be reflected in
// the canonical monitor store before support surfaces consume monitored-system
// counts.
func (p *VMwarePoller) SupplementalInventoryReadyAt(_ *Monitor, orgID string) (time.Time, bool) {
	if p == nil {
		return time.Time{}, true
	}

	orgID = normalizeVMwareOrgID(orgID)
	configs, known := p.activeConnectionConfigsForOrg(orgID)
	if !known {
		return time.Time{}, false
	}
	if len(configs) == 0 {
		return time.Time{}, true
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	var watermark time.Time
	statusByConn := p.statusByOrg[orgID]
	for connID := range configs {
		status := statusByConn[connID]
		if status == nil || status.lastAttemptAt.IsZero() {
			return time.Time{}, false
		}
		if status.lastAttemptAt.After(watermark) {
			watermark = status.lastAttemptAt
		}
	}

	return watermark, true
}

// GetCurrentRecordsForOrg returns the latest known VMware records for the specified org.
func (p *VMwarePoller) GetCurrentRecordsForOrg(orgID string) []unifiedresources.IngestRecord {
	if p == nil {
		return nil
	}

	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		orgID = "default"
	}

	p.mu.Lock()
	batches, total := captureVMwareBatches(p.cachedRecordsByOrg[orgID])
	p.mu.Unlock()
	if total == 0 {
		return nil
	}

	records := make([]unifiedresources.IngestRecord, 0, total)
	sortVMwareBatches(batches)
	for _, batch := range batches {
		records = append(records, batch.items...)
	}
	return records
}

// MonitoredConnectionIDs returns the connections this poller reads, or with
// saved the enabled ones in the saved settings. It is false when unknown.
func (p *VMwarePoller) MonitoredConnectionIDs(orgID string, saved bool) (map[string]struct{}, bool) {
	if p == nil || p.multiTenant == nil {
		return nil, false
	}
	orgID = normalizeVMwareOrgID(orgID)
	if !saved {
		p.mu.Lock()
		defer p.mu.Unlock()
		return connectionIDSet(p.configsByOrg[orgID]), true
	}
	configs, known := p.savedConnectionConfigsForOrg(orgID, nil)
	return connectionIDSet(configs), known
}

func (p *VMwarePoller) activeConnectionConfigsForOrg(orgID string) (map[string]config.VMwareVCenterInstance, bool) {
	orgID = normalizeVMwareOrgID(orgID)
	if p == nil {
		return nil, true
	}

	p.mu.Lock()
	cached := cloneVMwareConnectionConfigMap(p.configsByOrg[orgID])
	p.mu.Unlock()
	return p.savedConnectionConfigsForOrg(orgID, cached)
}

// savedConnectionConfigsForOrg reads the enabled saved connections unless
// cached already holds some.
func (p *VMwarePoller) savedConnectionConfigsForOrg(orgID string, cached map[string]config.VMwareVCenterInstance) (map[string]config.VMwareVCenterInstance, bool) {
	return loadActiveInstanceConfigs(
		cached,
		p.multiTenant,
		orgID,
		(*config.ConfigPersistence).LoadVMwareConfig,
		func(instance *config.VMwareVCenterInstance) { instance.ApplyDefaults() },
		func(instance config.VMwareVCenterInstance) bool { return instance.Enabled },
		func(instance config.VMwareVCenterInstance) string { return instance.ID },
	)
}

func cloneVMwareConnectionConfigMap(
	in map[string]config.VMwareVCenterInstance,
) map[string]config.VMwareVCenterInstance {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]config.VMwareVCenterInstance, len(in))
	for connID, instance := range in {
		out[connID] = instance
	}
	return out
}

// GetCurrentChangesForOrg returns the latest known VMware timeline changes for the specified org.
func (p *VMwarePoller) GetCurrentChangesForOrg(orgID string) []unifiedresources.ResourceChange {
	if p == nil {
		return nil
	}

	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		orgID = "default"
	}

	p.mu.Lock()
	batches, total := captureVMwareBatches(p.cachedChangesByOrg[orgID])
	p.mu.Unlock()
	if total == 0 {
		return nil
	}

	changes := make([]unifiedresources.ResourceChange, 0, total)
	sortVMwareBatches(batches)
	for _, batch := range batches {
		changes = appendClonedResourceChanges(changes, batch.items)
	}
	return changes
}

type vmwareCacheBatch[T any] struct {
	connectionID string
	items        []T
}

// captureVMwareBatches takes a point-in-time view of one org under the
// caller's lock. Sorting and copying individual items are reader work.
func captureVMwareBatches[T any](byConnection map[string][]T) ([]vmwareCacheBatch[T], int) {
	batches := make([]vmwareCacheBatch[T], 0, len(byConnection))
	total := 0
	for id, items := range byConnection {
		if len(items) != 0 {
			batches = append(batches, vmwareCacheBatch[T]{connectionID: id, items: items})
			total += len(items)
		}
	}
	return batches, total
}

func sortVMwareBatches[T any](batches []vmwareCacheBatch[T]) {
	slices.SortFunc(batches, func(a, b vmwareCacheBatch[T]) int {
		return strings.Compare(a.connectionID, b.connectionID)
	})
}

func cloneResourceChanges(in []unifiedresources.ResourceChange) []unifiedresources.ResourceChange {
	if in == nil {
		return nil
	}
	return appendClonedResourceChanges(make([]unifiedresources.ResourceChange, 0, len(in)), in)
}

func appendClonedResourceChanges(dst, in []unifiedresources.ResourceChange) []unifiedresources.ResourceChange {
	for _, change := range in {
		if change.OccurredAt != nil {
			occurredAt := change.OccurredAt.UTC()
			change.OccurredAt = &occurredAt
		}
		if change.RelatedResources != nil {
			change.RelatedResources = append([]string(nil), change.RelatedResources...)
		}
		if change.Metadata != nil {
			metadata := make(map[string]any, len(change.Metadata))
			for key, value := range change.Metadata {
				metadata[key] = value
			}
			change.Metadata = metadata
		}
		dst = append(dst, change)
	}
	return dst
}

func (p *VMwarePoller) cloneRuntimeStatusLocked(orgID string, connID string) *vmwareConnectionRuntimeSnapshot {
	if p == nil {
		return nil
	}
	byConn := p.statusByOrg[orgID]
	if byConn == nil {
		return nil
	}
	status := byConn[connID]
	if status == nil {
		return nil
	}
	return &vmwareConnectionRuntimeSnapshot{
		LastAttemptAt:       timePointerIfSet(status.lastAttemptAt),
		LastSuccessAt:       timePointerIfSet(status.lastSuccessAt),
		ConsecutiveFailures: status.consecutiveFailures,
		LastError:           cloneVMwareConnectionPollError(status.lastError),
		Observed:            cloneVMwareObservedSummary(status.observed),
	}
}

type vmwareConnectionRuntimeSnapshot struct {
	LastAttemptAt       *time.Time
	LastSuccessAt       *time.Time
	ConsecutiveFailures int
	LastError           *VMwareConnectionPollError
	Observed            *VMwareConnectionObservedSummary
}

func (p *VMwarePoller) ensureConnectionRuntimeStatusLocked(orgID, connID string) *vmwareConnectionRuntimeStatus {
	if p.statusByOrg[orgID] == nil {
		p.statusByOrg[orgID] = make(map[string]*vmwareConnectionRuntimeStatus)
	}
	if p.statusByOrg[orgID][connID] == nil {
		p.statusByOrg[orgID][connID] = &vmwareConnectionRuntimeStatus{}
	}
	return p.statusByOrg[orgID][connID]
}

func (p *VMwarePoller) recordConnectionSuccessLocked(orgID, connID string, at time.Time, snapshot *vmware.InventorySnapshot) *vmwareObservedTransition {
	status := p.ensureConnectionRuntimeStatusLocked(orgID, connID)
	status.lastAttemptAt = at
	status.lastSuccessAt = at
	status.lastError = nil
	status.consecutiveFailures = 0
	status.allowLogin()
	if snapshot != nil {
		nextObserved := buildVMwareObservedSummary(snapshot)
		nextIssueKey := summarizeVMwareObservedIssueKey(snapshot.EnrichmentIssues)
		transition := classifyVMwareObservedTransition(status.observed, status.observedIssueKey, nextObserved, nextIssueKey)
		status.observed = nextObserved
		status.observedIssueKey = nextIssueKey
		return transition
	}
	return nil
}

// sourceError is the reason shown beside the connection's resources while they
// are kept. The raw message stays on the connection, where only administrators
// read it.
func (e *VMwareConnectionPollError) sourceError() string {
	if e == nil {
		return ""
	}
	switch e.Category {
	case "auth":
		return "vCenter refused the sign-in"
	case "permission":
		return "vCenter does not let Pulse read its inventory"
	case "tls":
		return "Pulse does not trust the certificate of vCenter"
	case "network":
		return "Pulse could not reach vCenter, or it did not answer in time"
	default:
		return "the last check of vCenter failed"
	}
}

func (p *VMwarePoller) recordConnectionFailureLocked(orgID, connID string, err error, at time.Time) {
	if err == nil {
		return
	}
	status := p.ensureConnectionRuntimeStatusLocked(orgID, connID)
	status.lastAttemptAt = at
	status.consecutiveFailures++
	if classifyVMwarePollError(err) == "auth" {
		status.refusedLogins++
		if wait := refusedLoginRetryDelay(status.refusedLogins); wait > 0 {
			// From now: at is when a read that may have been slow began.
			status.retryAt = time.Now().Add(wait)
		}
	}
	status.lastError = &VMwareConnectionPollError{
		At:       timePointerIfSet(at),
		Message:  strings.TrimSpace(err.Error()),
		Category: classifyVMwarePollError(err),
	}
	if records := p.cachedRecordsByOrg[orgID][connID]; len(records) > 0 {
		p.cachedRecordsByOrg[orgID][connID] = withRecordSourceStatus(records, unifiedresources.SourceVMware,
			func(source *unifiedresources.SourceStatus) { source.Error = status.lastError.sourceError() })
	}
}

// RecordConnectionTestSuccess updates one saved VMware connection summary after
// a manual row-level test using the same canonical runtime health owner as the
// live poller.
func (p *VMwarePoller) RecordConnectionTestSuccess(orgID, connID string, summary *vmware.InventorySummary, at time.Time) {
	if p == nil {
		return
	}
	connID = strings.TrimSpace(connID)
	if connID == "" {
		return
	}
	orgID = normalizeVMwareOrgID(orgID)

	p.mu.Lock()
	defer p.mu.Unlock()
	status := p.ensureConnectionRuntimeStatusLocked(orgID, connID)
	status.lastAttemptAt = at
	status.lastSuccessAt = at
	status.lastError = nil
	status.consecutiveFailures = 0
	status.allowLogin()
	if summary != nil {
		status.observed = &VMwareConnectionObservedSummary{
			CollectedAt: timePointerIfSet(at),
			Hosts:       summary.Hosts,
			VMs:         summary.VMs,
			Datastores:  summary.Datastores,
			Networks:    summary.Networks,
			VIRelease:   strings.TrimSpace(summary.VIRelease),
			Degraded:    summary.Degraded || len(summary.Issues) > 0,
			IssueCount:  len(summary.Issues),
			Issues:      summarizeVMwareObservedIssues(summary.Issues),
		}
		status.observedIssueKey = summarizeVMwareObservedIssueKey(summary.Issues)
	}
}

// RecordConnectionTestFailure updates one saved VMware connection summary after
// a manual row-level test failure while preserving previously observed
// contribution summary.
func (p *VMwarePoller) RecordConnectionTestFailure(orgID, connID string, err error, at time.Time) {
	if p == nil || err == nil {
		return
	}
	connID = strings.TrimSpace(connID)
	if connID == "" {
		return
	}
	orgID = normalizeVMwareOrgID(orgID)

	p.mu.Lock()
	defer p.mu.Unlock()
	p.recordConnectionFailureLocked(orgID, connID, err, at)
}

func buildVMwareObservedSummary(snapshot *vmware.InventorySnapshot) *VMwareConnectionObservedSummary {
	if snapshot == nil {
		return nil
	}
	collectedAt := snapshot.CollectedAt
	summary := &VMwareConnectionObservedSummary{
		CollectedAt: timePointerIfSet(collectedAt),
		Hosts:       len(snapshot.Hosts),
		VMs:         len(snapshot.VMs),
		Datastores:  len(snapshot.Datastores),
		Networks:    len(snapshot.Networks),
		VIRelease:   strings.TrimSpace(snapshot.VIRelease),
	}
	if len(snapshot.EnrichmentIssues) > 0 {
		summary.Degraded = true
		summary.IssueCount = len(snapshot.EnrichmentIssues)
		summary.Issues = summarizeVMwareObservedIssues(snapshot.EnrichmentIssues)
	}
	return summary
}

func classifyVMwareObservedTransition(previous *VMwareConnectionObservedSummary, previousIssueKey string, next *VMwareConnectionObservedSummary, nextIssueKey string) *vmwareObservedTransition {
	prevDegraded := previous != nil && previous.Degraded
	nextDegraded := next != nil && next.Degraded

	switch {
	case !prevDegraded && nextDegraded:
		return &vmwareObservedTransition{
			action:     "refresh_partial",
			message:    "VMware poller refreshed base inventory with degraded optional enrichment",
			issueCount: next.IssueCount,
		}
	case prevDegraded && nextDegraded && previousIssueKey != nextIssueKey:
		return &vmwareObservedTransition{
			action:     "refresh_partial_changed",
			message:    "VMware poller degraded optional enrichment changed",
			issueCount: next.IssueCount,
		}
	case prevDegraded && !nextDegraded:
		return &vmwareObservedTransition{
			action:  "refresh_recovered",
			message: "VMware poller optional enrichment recovered",
		}
	default:
		return nil
	}
}

func classifyVMwarePollError(err error) string {
	if err == nil {
		return ""
	}
	var connectionErr *vmware.ConnectionError
	if errors.As(err, &connectionErr) && connectionErr != nil {
		return strings.TrimSpace(connectionErr.Category)
	}
	return ""
}

func normalizeVMwareOrgID(orgID string) string {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return "default"
	}
	return orgID
}

func cloneVMwareConnectionPollError(value *VMwareConnectionPollError) *VMwareConnectionPollError {
	if value == nil {
		return nil
	}
	return &VMwareConnectionPollError{
		At:       cloneTimePointer(value.At),
		Message:  strings.TrimSpace(value.Message),
		Category: strings.TrimSpace(value.Category),
	}
}

func cloneVMwareObservedSummary(value *VMwareConnectionObservedSummary) *VMwareConnectionObservedSummary {
	if value == nil {
		return nil
	}
	return &VMwareConnectionObservedSummary{
		CollectedAt: cloneTimePointer(value.CollectedAt),
		Hosts:       value.Hosts,
		VMs:         value.VMs,
		Datastores:  value.Datastores,
		Networks:    value.Networks,
		VIRelease:   strings.TrimSpace(value.VIRelease),
		Degraded:    value.Degraded,
		IssueCount:  value.IssueCount,
		Issues:      cloneVMwareObservedIssues(value.Issues),
	}
}

// SummarizeVMwareObservedIssues converts detailed optional-read failures into
// the bounded operator-facing issue shape shared by polling and manual tests.
func SummarizeVMwareObservedIssues(issues []vmware.InventoryEnrichmentIssue) []VMwareConnectionObservedIssue {
	if len(issues) == 0 {
		return nil
	}

	type aggregate struct {
		issue VMwareConnectionObservedIssue
	}

	byKey := make(map[string]*aggregate, len(issues))
	for _, issue := range issues {
		key := strings.ToLower(strings.TrimSpace(issue.Stage)) + "\x00" +
			strings.ToLower(strings.TrimSpace(issue.Category)) + "\x00" +
			strings.ToLower(strings.TrimSpace(issue.Message))
		entry := byKey[key]
		if entry == nil {
			entry = &aggregate{
				issue: VMwareConnectionObservedIssue{
					Stage:    strings.TrimSpace(issue.Stage),
					Category: strings.TrimSpace(issue.Category),
					Message:  strings.TrimSpace(issue.Message),
				},
			}
			byKey[key] = entry
		}
		entry.issue.Occurrences++
	}

	summary := make([]VMwareConnectionObservedIssue, 0, len(byKey))
	for _, entry := range byKey {
		summary = append(summary, entry.issue)
	}
	sort.Slice(summary, func(i, j int) bool {
		if summary[i].Occurrences != summary[j].Occurrences {
			return summary[i].Occurrences > summary[j].Occurrences
		}
		if summary[i].Stage != summary[j].Stage {
			return summary[i].Stage < summary[j].Stage
		}
		if summary[i].Category != summary[j].Category {
			return summary[i].Category < summary[j].Category
		}
		return summary[i].Message < summary[j].Message
	})
	if len(summary) > 3 {
		summary = summary[:3]
	}
	return summary
}

func summarizeVMwareObservedIssues(issues []vmware.InventoryEnrichmentIssue) []VMwareConnectionObservedIssue {
	return SummarizeVMwareObservedIssues(issues)
}

func summarizeVMwareObservedIssueKey(issues []vmware.InventoryEnrichmentIssue) string {
	if len(issues) == 0 {
		return ""
	}

	counts := make(map[string]int, len(issues))
	for _, issue := range issues {
		key := strings.ToLower(strings.TrimSpace(issue.Stage)) + "\x00" +
			strings.ToLower(strings.TrimSpace(issue.Category)) + "\x00" +
			strings.ToLower(strings.TrimSpace(issue.Message))
		counts[key]++
	}

	parts := make([]string, 0, len(counts))
	for key, count := range counts {
		parts = append(parts, key+"\x00"+strconv.Itoa(count))
	}
	sort.Strings(parts)
	return strings.Join(parts, "\n")
}

func cloneVMwareObservedIssues(in []VMwareConnectionObservedIssue) []VMwareConnectionObservedIssue {
	if in == nil {
		return nil
	}
	out := make([]VMwareConnectionObservedIssue, len(in))
	copy(out, in)
	for i := range out {
		out[i].Stage = strings.TrimSpace(out[i].Stage)
		out[i].Category = strings.TrimSpace(out[i].Category)
		out[i].Message = strings.TrimSpace(out[i].Message)
	}
	return out
}
