package monitoring

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/websocket"
	"github.com/rs/zerolog/log"
)

// InstallSnapshotCounts holds install-wide resource and alert counts aggregated
// across tenant monitors.
type InstallSnapshotCounts struct {
	// MockTransitioning is true when any contributing monitor is in mock mode
	// or mid-transition while clearing fixture state.
	MockTransitioning                    bool
	PVENodes                             int
	PBSInstances                         int
	PMGInstances                         int
	VMs                                  int
	Containers                           int
	AgentHosts                           int
	AgentHostsCommandsEnabled            int
	DockerHostsFailureLogsEnabled        int
	DockerHosts                          int
	DockerContainers                     int
	KubernetesClusters                   int
	KubernetesNodes                      int
	KubernetesPods                       int
	KubernetesDeployments                int
	StoragePools                         int
	PhysicalDisks                        int
	CephClusters                         int
	NetworkShares                        int
	TrueNASSystems                       int
	TrueNASVMs                           int
	TrueNASApps                          int
	VMwareHosts                          int
	VMwareVMs                            int
	VMwareDatastores                     int
	AvailabilityTargets                  int
	ActiveAlerts                         int
	AlertsFired30d                       int
	AlertsAcknowledged30d                int
	AlertsResolved30d                    int
	NotificationAttempts7d               int
	NotificationDeliveries7d             int
	NotificationFailures7d               int
	NotificationFailuresAuthentication7d int
	NotificationFailuresRateLimited7d    int
	NotificationFailuresConnectivity7d   int
	NotificationFailuresTLS7d            int
	NotificationFailuresConfiguration7d  int
	NotificationFailuresRejected7d       int
	NotificationFailuresServerError7d    int
	NotificationFailuresUnknown7d        int
	AlertQuality                         alerts.AlertQualitySnapshot
}

var (
	beforeReloadTokenReadMu sync.RWMutex
	beforeReloadTokenReadFn func()
)

// SetBeforeReloadTokenReadHookForTest registers a synchronization callback
// invoked immediately before Reload() reads the final API token snapshot.
func SetBeforeReloadTokenReadHookForTest(fn func()) {
	beforeReloadTokenReadMu.Lock()
	beforeReloadTokenReadFn = fn
	beforeReloadTokenReadMu.Unlock()
}

func loadBeforeReloadTokenReadHook() func() {
	beforeReloadTokenReadMu.RLock()
	fn := beforeReloadTokenReadFn
	beforeReloadTokenReadMu.RUnlock()
	return fn
}

// ReloadableMonitor wraps a Monitor with reload capability
type ReloadableMonitor struct {
	mu          sync.RWMutex
	mtMonitor   *MultiTenantMonitor
	persistence *config.MultiTenantPersistence
	config      *config.Config
	wsHub       *websocket.Hub
	ctx         context.Context
	cancel      context.CancelFunc
	reloadChan  chan chan error

	// Admission is independent of mu, which can be held while a previous
	// runtime drains. Callers must be able to observe shutdown even then.
	// pending is the one requested reload that has not yet begun. A caller
	// joins it or schedules a successor under the same lock that clears it
	// at the beginning of a reload. When both locks are needed, take mu first.
	pendingMu sync.Mutex
	parentCtx context.Context
	pending   *pendingReload
}

// pendingReload is one requested reload and the callers waiting for it. The
// caller that created it hands reply to the watcher and publishes the result.
type pendingReload struct {
	reply chan error
	done  chan struct{}
	err   error
}

// NewReloadableMonitor creates a new reloadable monitor
func NewReloadableMonitor(cfg *config.Config, persistence *config.MultiTenantPersistence, wsHub *websocket.Hub) (*ReloadableMonitor, error) {
	mtMonitor := NewMultiTenantMonitor(cfg, persistence, wsHub)
	// No error check needed for NewMultiTenantMonitor as it doesn't return error

	rm := &ReloadableMonitor{
		mtMonitor:   mtMonitor,
		config:      cfg,
		persistence: persistence,
		wsHub:       wsHub,
		reloadChan:  make(chan chan error, 1),
	}

	return rm, nil
}

// Start starts the monitor with reload capability
func (rm *ReloadableMonitor) Start(ctx context.Context) {
	rm.mu.Lock()
	rm.ctx, rm.cancel = context.WithCancel(ctx)
	rm.pendingMu.Lock()
	rm.parentCtx = ctx
	rm.pendingMu.Unlock()
	rm.mu.Unlock()

	// Start the multi-tenant monitor manager
	// Note: It doesn't start individual monitors until requested via GetMonitor()
	// But we might want to start "default" monitor if it exists?
	// For now, lazy loading handles it.

	// Watch for reload signals
	go rm.watchReload(ctx)
}

// Reload triggers a monitor reload
func (rm *ReloadableMonitor) Reload() error {
	rm.pendingMu.Lock()
	ctx := rm.parentCtx
	if ctx == nil {
		rm.pendingMu.Unlock()
		return fmt.Errorf("reloadable monitor has not been started")
	}
	if err := ctx.Err(); err != nil {
		rm.pendingMu.Unlock()
		return err
	}

	// A reload replaces every monitor, and not every caller is an
	// administrator: an agent's re-registration asks for one too.
	// Join the reload that is waiting to begin rather than adding another;
	// only a reload that has begun may have missed this caller's change and
	// needs a successor. Callers that arrive during a reload share that
	// one successor without waiting for runtime replacement to finish.
	pending := rm.pending
	requester := pending == nil
	if requester {
		// Keep the reply buffered so an in-flight reload can still finish.
		pending = &pendingReload{reply: make(chan error, 1), done: make(chan struct{})}
		rm.pending = pending
	}
	rm.pendingMu.Unlock()

	// The watcher exits with the server context. Neither a full request
	// channel nor an abandoned reply may keep a caller waiting after that.
	// Every caller waits on the same context, so the ones sharing a reload
	// are released with the caller that requested it.
	if requester {
		select {
		case rm.reloadChan <- pending.reply:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case pending.err = <-pending.reply:
			close(pending.done)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case <-pending.done:
		return pending.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// watchReload watches for reload signals
func (rm *ReloadableMonitor) watchReload(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case done := <-rm.reloadChan:
			// Keep routine log writes outside the runtime lock. The current
			// monitor is still serving while this start diagnostic is written.
			log.Info().Msg("performing full monitor reload")
			err := rm.doReload(ctx)
			// Release the callers waiting on the handover before writing its
			// terminal diagnostic. The reply is buffered, including on shutdown.
			done <- err
			if err != nil {
				log.Error().Err(err).Msg("failed to reload monitor")
			} else {
				log.Info().Msg("monitor reloaded successfully")
			}
		}
	}
}

// doReload performs the actual reload
func (rm *ReloadableMonitor) doReload(ctx context.Context) error {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	// This reload begins now. A change saved from here on may be missed by
	// it, so the next caller requests a new one.
	rm.pendingMu.Lock()
	rm.pending = nil
	shutdownErr := ctx.Err()
	rm.pendingMu.Unlock()
	if shutdownErr != nil {
		// The request reached the watcher, but shutdown won before runtime
		// admission. Leave the current manager and configuration untouched.
		return shutdownErr
	}

	// Capture live credential/origin revisions BEFORE loading configuration so
	// a concurrent .env password rotation or Settings AllowedOrigins change is
	// never overwritten when *rm.config = *cfg publishes below.
	authEnvBefore := config.AuthEnvRevision()
	allowedOriginsBefore := config.AllowedOriginsRevision()

	// Load fresh configuration
	cfg, err := config.LoadWithoutLoggingInit()
	if err != nil {
		return fmt.Errorf("reloadable monitor reload config: %w", err)
	}

	// Cancel current monitor
	if rm.cancel != nil {
		rm.cancel()
	}

	// A successful stop is the handover boundary: admission is closed, tenant
	// lifetimes have returned, and their stores have been stopped.
	if rm.mtMonitor != nil {
		if err := rm.mtMonitor.stop(); err != nil {
			// Keep the retired manager as the owner of its incomplete loops and
			// writers. Do not refresh the shared config or open replacement
			// runtimes over their saved state. A later reload can finish cleanup
			// once that independently owned work has actually returned.
			return fmt.Errorf("reloadable monitor stop previous runtime: %w", err)
		}
	}
	// Drain admitted work even on shutdown, but don't refresh settings or
	// reopen tenant admission if shutdown won during that drain.
	if err := ctx.Err(); err != nil {
		return err
	}

	// Authentication middleware and API handlers retain the original runtime
	// configuration. Refresh that object so the replacement default monitor also
	// sees later token creation, rotation and revocation through the same owner.
	//
	// cfg was read before the previous runtime stopped, so its token inventory
	// predates every creation, rotation and revocation committed since. Token
	// writers change the live inventory and its file together under config.Mu,
	// so read the saved inventory again inside the section that publishes it,
	// as the config watcher does. Publishing the earlier read would accept a
	// token revoked in the meantime and drop one created in the meantime.
	tokenStore := config.NewConfigPersistence(cfg.DataPath)
	// Read system.json outside config.Mu so a stalled config volume cannot
	// block checkAuth across tenants. Capture the consent generation before
	// reading so a newer live consent mutation published in between wins.
	var (
		reloadedTelemetryEnabled     *bool
		reloadedTelemetryFailed      bool
		reloadedTelemetryImportFence bool
		consentGenBefore             uint64
	)
	if !cfg.EnvOverrides["PULSE_TELEMETRY"] && !cfg.EnvOverrides["telemetryEnabled"] {
		var (
			latestSettings *config.SystemSettings
			err            error
		)
		// If a root backup import is actively committing or rolling back, wait
		// briefly for it to settle before reading system.json so a rolled-back
		// import does not durably overwrite live TelemetryEnabled with false.
		for attempt := 0; attempt < 20; attempt++ {
			consentGenBefore = config.TelemetryConsentGeneration()
			latestSettings, err = tokenStore.LoadSystemSettingsForConsent()
			if !errors.Is(err, config.ErrRootImportActive) {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if errors.Is(err, config.ErrRootImportActive) {
			reloadedTelemetryImportFence = true
		} else if err != nil {
			log.Warn().Err(err).Msg("failed to re-read system settings for monitor reload, failing closed on telemetry consent")
			reloadedTelemetryFailed = true
		} else if latestSettings != nil && latestSettings.TelemetryEnabled != nil {
			val := *latestSettings.TelemetryEnabled
			reloadedTelemetryEnabled = &val
		}
	}

	// Read API tokens BEFORE acquiring config.Mu.Lock() so a stalled settings
	// save holding the directory lock never blocks checkAuth across tenants.
	// Require a present token file (hot reload) and use the post-migration
	// generation returned inside c.mu.Lock() so self-migration publishes its
	// authoritative result while any later revocation is preserved.
	tokenGenBefore := config.APITokensGeneration()
	if hook := loadBeforeReloadTokenReadHook(); hook != nil {
		hook()
	}
	importGenBefore, _ := tokenStore.RootTokensImportPending()
	reloadedTokens, _, tokenReloadErr := tokenStore.LoadAPITokenSnapshotForReload()
	if tokenReloadErr != nil {
		log.Error().Err(tokenReloadErr).Msg("failed to re-read API tokens for monitor reload, keeping the live inventory")
	}

	var optOutReload, optInReload bool
	var drainDir string
	config.Mu.Lock()
	// Reads and the configuration lock can outlive cancellation. Admit the
	// replacement here, before mutating shared configuration; once admitted,
	// finish publication and its consent barriers together.
	if err := ctx.Err(); err != nil {
		config.Mu.Unlock()
		return err
	}
	if rm.config == nil {
		rm.config = cfg
	} else {
		publishedNewTokens := false
		if tokenReloadErr != nil || tokenStore.HasRootTokensImportRollbackFailed() || config.APITokensGeneration() != tokenGenBefore {
			cfg.APITokens = rm.config.APITokens
		} else {
			cfg.APITokens = reloadedTokens
			tokenStore.ClearRootTokensImportPending(importGenBefore)
			publishedNewTokens = true
		}
		cfg.SortAPITokens()
		if config.AuthEnvRevision() != authEnvBefore {
			cfg.AuthUser = rm.config.AuthUser
			cfg.AuthPass = rm.config.AuthPass
			if cfg.EnvOverrides == nil {
				cfg.EnvOverrides = make(map[string]bool)
			}
			cfg.EnvOverrides["PULSE_AUTH_USER"] = rm.config.EnvOverrides["PULSE_AUTH_USER"]
			cfg.EnvOverrides["PULSE_AUTH_PASS"] = rm.config.EnvOverrides["PULSE_AUTH_PASS"]
		}
		if config.AllowedOriginsRevision() != allowedOriginsBefore &&
			!cfg.EnvOverrides["ALLOWED_ORIGINS"] && !cfg.EnvOverrides["allowedOrigins"] {
			cfg.AllowedOrigins = rm.config.AllowedOrigins
		}
		if !cfg.EnvOverrides["PULSE_TELEMETRY"] && !cfg.EnvOverrides["telemetryEnabled"] {
			if reloadedTelemetryImportFence || config.TelemetryConsentGeneration() != consentGenBefore {
				cfg.TelemetryEnabled = rm.config.TelemetryEnabled
			} else if reloadedTelemetryFailed {
				cfg.TelemetryEnabled = false
			} else if reloadedTelemetryEnabled != nil {
				cfg.TelemetryEnabled = *reloadedTelemetryEnabled
			}
		}
		prevEnabled := rm.config.TelemetryEnabled
		prevEnvLocked := rm.config.EnvOverrides["PULSE_TELEMETRY"] || rm.config.EnvOverrides["telemetryEnabled"]
		nextEnvLocked := cfg.EnvOverrides["PULSE_TELEMETRY"] || cfg.EnvOverrides["telemetryEnabled"]
		*rm.config = *cfg
		if publishedNewTokens {
			config.AdvanceAPITokensGeneration()
		}
		nextEnvForcedOn := nextEnvLocked && cfg.TelemetryEnabled
		nextEnvForcedOff := nextEnvLocked && !cfg.TelemetryEnabled
		config.SetTopologyEnvOverrideForDir(cfg.DataPath, nextEnvForcedOn, nextEnvForcedOff)
		if tokenStore != nil {
			tokenStore.SetTopologyEnvOverride(nextEnvForcedOn, nextEnvForcedOff)
		}
		optOutReload = (prevEnabled && !cfg.TelemetryEnabled) || nextEnvForcedOff
		optInReload = !prevEnabled && cfg.TelemetryEnabled
		if prevEnabled != cfg.TelemetryEnabled || prevEnvLocked != nextEnvLocked {
			config.AdvanceTelemetryConsentGeneration()
		}
		drainDir = cfg.DataPath
		if drainDir == "" {
			drainDir = cfg.ConfigPath
		}
	}
	config.Mu.Unlock()
	if optOutReload && drainDir != "" {
		config.DrainRootActivityConsentBarrier(drainDir)
		config.DrainTelemetryDiskWriteBarrier(drainDir)
		config.DrainTelemetrySendBarrier(drainDir)
		if tokenStore != nil {
			tokenStore.DrainTopologyWriteLock()
			tokenStore.ClearPendingPatrolInvestigationMeasurements()
		}
	} else if optInReload && tokenStore != nil {
		if err := tokenStore.AdvancePatrolInvestigationReplayFloorIfConsented(time.Now().UTC()); err != nil {
			log.Warn().Err(err).Msg("Failed to advance patrol investigation replay floor after reload opt-in")
		}
	}

	// Create new multi-tenant monitor
	// Note: We lose existing instances state here, which is expected on full reload.
	newMTMonitor := NewMultiTenantMonitor(rm.config, rm.persistence, rm.wsHub)

	// Replace monitor
	rm.mtMonitor = newMTMonitor

	// Start new monitor context (individual monitors are lazy loaded/started)
	rm.ctx, rm.cancel = context.WithCancel(ctx)

	return nil
}

// GetMultiTenantMonitor returns the current multi-tenant monitor instance
func (rm *ReloadableMonitor) GetMultiTenantMonitor() *MultiTenantMonitor {
	rm.mu.RLock()
	defer rm.mu.RUnlock()
	return rm.mtMonitor
}

// GetMonitor returns the default monitor instance (compatibility shim)
// It ensures the "default" tenant is initialized.
func (rm *ReloadableMonitor) GetMonitor() *Monitor {
	monitor, err := rm.lookupDefaultMonitor()
	if err != nil {
		log.Debug().Err(err).Msg("Default monitor unavailable")
		return nil
	}
	return monitor
}

// Serialize lookup with runtime replacement even during lazy initialization.
// Release the lock on panic as well as on return, before the caller logs errors.
func (rm *ReloadableMonitor) lookupDefaultMonitor() (*Monitor, error) {
	rm.mu.RLock()
	defer rm.mu.RUnlock()
	if rm.mtMonitor == nil {
		return nil, nil
	}
	return rm.mtMonitor.GetMonitor("default")
}

// GetConfig returns the current configuration used by the monitor.
func (rm *ReloadableMonitor) GetConfig() *config.Config {
	rm.mu.RLock()
	defer rm.mu.RUnlock()
	if rm.config == nil {
		return nil
	}
	return rm.config
}

// ReadSnapshot returns the current state for a specific tenant.
func (rm *ReloadableMonitor) ReadSnapshot(orgID string) interface{} {
	if orgID == "" {
		orgID = "default"
	}
	mtMonitor := rm.GetMultiTenantMonitor()
	if mtMonitor == nil {
		log.Debug().Str("orgID", orgID).Msg("ReadSnapshot requested with no active multi-tenant monitor")
		return nil
	}

	monitor, err := mtMonitor.GetMonitor(orgID)
	if err != nil {
		log.Debug().Err(err).Str("orgID", orgID).Msg("ReadSnapshot monitor unavailable")
		return nil
	}
	return monitor.ReadSnapshot()
}

// AggregateInstallSnapshotCounts returns install-wide resource and alert counts
// across all provisioned organizations.
func (rm *ReloadableMonitor) AggregateInstallSnapshotCounts() InstallSnapshotCounts {
	rm.mu.RLock()
	mtMonitor := rm.mtMonitor
	persistence := rm.persistence
	rm.mu.RUnlock()

	if mtMonitor == nil {
		return InstallSnapshotCounts{}
	}

	orgIDs := []string{"default"}
	if persistence != nil {
		orgs, err := persistence.ListOrganizations()
		if err != nil {
			log.Warn().Err(err).Msg("Telemetry snapshot falling back to default organization after tenant listing failed")
		} else {
			seen := make(map[string]struct{}, len(orgs))
			orgIDs = orgIDs[:0]
			for _, org := range orgs {
				if org == nil {
					continue
				}
				orgID := strings.TrimSpace(org.ID)
				if orgID == "" {
					continue
				}
				if _, exists := seen[orgID]; exists {
					continue
				}
				seen[orgID] = struct{}{}
				orgIDs = append(orgIDs, orgID)
			}
			if len(orgIDs) == 0 {
				orgIDs = []string{"default"}
			}
		}
	}

	var counts InstallSnapshotCounts
	now := time.Now().UTC()
	for _, orgID := range orgIDs {
		monitor, err := mtMonitor.GetMonitor(orgID)
		if err != nil || monitor == nil {
			log.Debug().Err(err).Str("org_id", orgID).Msg("Telemetry snapshot could not load tenant monitor")
			continue
		}
		accumulateInstallSnapshotCounts(&counts, monitor)
		accumulateInstallOutcomeCounts(&counts, monitor, now)
	}
	return counts
}

// AggregateInstallSnapshotCountsReadOnly aggregates resource and outcome counts
// across already-running tenant monitors without constructing writable tenant
// persistence, creating encryption keys, or starting dormant tenant monitors.
func (rm *ReloadableMonitor) AggregateInstallSnapshotCountsReadOnly() InstallSnapshotCounts {
	rm.mu.RLock()
	mtMonitor := rm.mtMonitor
	persistence := rm.persistence
	rm.mu.RUnlock()

	if mtMonitor == nil {
		return InstallSnapshotCounts{}
	}

	orgIDs := []string{"default"}
	if persistence != nil {
		ids, err := persistence.ListOrganizationIDs()
		if err != nil {
			log.Warn().Err(err).Msg("Read-only telemetry snapshot falling back to default organization after tenant listing failed")
		} else {
			seen := make(map[string]struct{}, len(ids)+1)
			orgIDs = orgIDs[:0]
			for _, rawID := range ids {
				orgID := strings.TrimSpace(rawID)
				if orgID == "" {
					continue
				}
				if _, exists := seen[orgID]; exists {
					continue
				}
				seen[orgID] = struct{}{}
				orgIDs = append(orgIDs, orgID)
			}
			if _, hasDefault := seen["default"]; !hasDefault {
				orgIDs = append([]string{"default"}, orgIDs...)
			}
		}
	}

	var counts InstallSnapshotCounts
	now := time.Now().UTC()
	for _, orgID := range orgIDs {
		monitor, ok := mtMonitor.PeekMonitor(orgID)
		if !ok || monitor == nil {
			continue
		}
		accumulateInstallSnapshotCounts(&counts, monitor)
		accumulateInstallOutcomeCounts(&counts, monitor, now)
	}
	return counts
}

func accumulateInstallOutcomeCounts(counts *InstallSnapshotCounts, monitor *Monitor, now time.Time) {
	if counts == nil || monitor == nil {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if alertManager := monitor.GetAlertManager(); alertManager != nil {
		quality := alertManager.AlertQualityTelemetrySnapshot(now)
		counts.AlertQuality.Add(quality)
		counts.AlertsFired30d += quality.Fired30d
		counts.AlertsAcknowledged30d += quality.Acknowledged30d
		counts.AlertsResolved30d += quality.Resolved30d
	}
	if notificationManager := monitor.GetNotificationManager(); notificationManager != nil {
		stats, err := notificationManager.GetTelemetryStats(now.Add(-7 * 24 * time.Hour))
		if err != nil {
			log.Debug().Err(err).Msg("Telemetry snapshot could not read notification delivery aggregates")
			return
		}
		counts.NotificationAttempts7d += stats.Attempts
		counts.NotificationDeliveries7d += stats.Deliveries
		counts.NotificationFailures7d += stats.Failures
		counts.NotificationFailuresAuthentication7d += stats.FailureClasses.Authentication
		counts.NotificationFailuresRateLimited7d += stats.FailureClasses.RateLimited
		counts.NotificationFailuresConnectivity7d += stats.FailureClasses.Connectivity
		counts.NotificationFailuresTLS7d += stats.FailureClasses.TLS
		counts.NotificationFailuresConfiguration7d += stats.FailureClasses.Configuration
		counts.NotificationFailuresRejected7d += stats.FailureClasses.Rejected
		counts.NotificationFailuresServerError7d += stats.FailureClasses.ServerError
		counts.NotificationFailuresUnknown7d += stats.FailureClasses.Unknown
	}
}

// accumulateAlertOutcomeCounts remains the focused history-folding seam used
// by monitoring tests. Production collection uses the manager snapshot so the
// same calculation also includes current age, adoption, and persistence health.
func accumulateAlertOutcomeCounts(counts *InstallSnapshotCounts, history []alerts.Alert, cutoff time.Time) {
	if counts == nil {
		return
	}
	quality := alerts.CalculateAlertQualitySnapshot(history, nil, cutoff, cutoff.Add(30*24*time.Hour))
	counts.AlertQuality.Add(quality)
	counts.AlertsFired30d += quality.Fired30d
	counts.AlertsAcknowledged30d += quality.Acknowledged30d
	counts.AlertsResolved30d += quality.Resolved30d
}

func accumulateInstallSnapshotCounts(counts *InstallSnapshotCounts, monitor *Monitor) {
	if counts == nil || monitor == nil {
		return
	}

	provBefore := monitor.captureMockProvenanceSample()
	if provBefore.isMock() {
		counts.MockTransitioning = true
		return
	}
	readState := monitor.GetUnifiedReadStateOrSnapshot()
	resources, _, _, isMock := monitor.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
	provAfter := monitor.captureMockProvenanceSample()
	if isMock || provAfter.isMock() || provBefore != provAfter {
		counts.MockTransitioning = true
		return
	}
	if readState != nil {
		counts.PVENodes += len(readState.Nodes())
		counts.PBSInstances += len(readState.PBSInstances())
		counts.PMGInstances += len(readState.PMGInstances())
		counts.VMs += len(readState.VMs())
		counts.Containers += len(readState.Containers())
		counts.AgentHosts += len(readState.Hosts())
		counts.DockerHosts += len(readState.DockerHosts())
		counts.AgentHostsCommandsEnabled += countAgentHostsWithCommands(readState.Hosts())
		counts.DockerHostsFailureLogsEnabled += countDockerHostsWithFailureLogs(readState.DockerHosts())
		counts.DockerContainers += len(readState.DockerContainers())
		counts.KubernetesClusters += len(readState.K8sClusters())
		counts.KubernetesNodes += len(readState.K8sNodes())
		counts.KubernetesPods += len(readState.Pods())
		counts.KubernetesDeployments += len(readState.K8sDeployments())
		counts.StoragePools += len(readState.StoragePools())
		counts.PhysicalDisks += len(readState.PhysicalDisks())
	}
	accumulateInstallSnapshotUnifiedResourceCounts(counts, resources)
	counts.ActiveAlerts += len(monitor.ActiveAlertsSnapshot())
}

// countAgentHostsWithCommands counts agents whose owner turned on commands.
// Only the count leaves the install.
func countAgentHostsWithCommands(hosts []*unifiedresources.HostView) int {
	count := 0
	for _, host := range hosts {
		if host != nil && host.CommandsEnabled() {
			count++
		}
	}
	return count
}

// countDockerHostsWithFailureLogs counts Docker agents whose owner turned on
// failure logs. Only the count leaves the install.
func countDockerHostsWithFailureLogs(hosts []*unifiedresources.DockerHostView) int {
	count := 0
	for _, host := range hosts {
		if host != nil && host.FailureLogsEnabled() {
			count++
		}
	}
	return count
}

func accumulateInstallSnapshotUnifiedResourceCounts(counts *InstallSnapshotCounts, resources []unifiedresources.Resource) {
	if counts == nil {
		return
	}
	for _, resource := range resources {
		resourceType := unifiedresources.CanonicalResourceType(resource.Type)
		switch resourceType {
		case unifiedresources.ResourceTypeCeph:
			counts.CephClusters++
		case unifiedresources.ResourceTypeNetworkShare:
			counts.NetworkShares++
		}

		if resource.Availability != nil && resource.Availability.Enabled {
			counts.AvailabilityTargets++
		}

		if resource.TrueNAS != nil {
			switch resourceType {
			case unifiedresources.ResourceTypeAgent:
				counts.TrueNASSystems++
			case unifiedresources.ResourceTypeVM:
				counts.TrueNASVMs++
			case unifiedresources.ResourceTypeAppContainer:
				counts.TrueNASApps++
			}
		}

		if resource.VMware != nil {
			switch resourceType {
			case unifiedresources.ResourceTypeAgent:
				counts.VMwareHosts++
			case unifiedresources.ResourceTypeVM:
				counts.VMwareVMs++
			case unifiedresources.ResourceTypeStorage:
				counts.VMwareDatastores++
			}
		}
	}
}

// Stop stops the monitor
func (rm *ReloadableMonitor) Stop() {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	if rm.cancel != nil {
		rm.cancel()
	}

	if rm.mtMonitor != nil {
		rm.mtMonitor.Stop()
	}
}
