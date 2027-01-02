package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/resourceapi"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

var errTenantMonitorUnavailable = errors.New("tenant monitor unavailable")

// getMonitor returns the tenant-specific monitor instance for the request.
// It uses the OrgID from the context (injected by TenantMiddleware).
// Non-default orgs fail closed when tenant monitor resolution is unavailable.
func (r *Router) currentMonitors() (*monitoring.Monitor, *monitoring.MultiTenantMonitor) {
	r.monitorMu.RLock()
	mon, mtMon := r.monitor, r.mtMonitor
	r.monitorMu.RUnlock()
	return mon, mtMon
}

func (r *Router) getMonitor(req *http.Request) (*monitoring.Monitor, error) {
	mon, mtMon := r.currentMonitors()
	orgID := GetOrgID(req.Context())
	if orgID == "" || orgID == "default" {
		return mon, nil
	}
	if mtMon == nil {
		return nil, errTenantMonitorUnavailable
	}

	return mtMon.GetMonitor(orgID)
}

// MultiTenantStateProvider wraps a MultiTenantMonitor to provide state for specific tenants.
type MultiTenantStateProvider struct {
	mtMonitor      *monitoring.MultiTenantMonitor
	defaultMonitor *monitoring.Monitor
}

// NewMultiTenantStateProvider creates a new tenant state provider.
func NewMultiTenantStateProvider(mtm *monitoring.MultiTenantMonitor, defaultM *monitoring.Monitor) *MultiTenantStateProvider {
	return &MultiTenantStateProvider{
		mtMonitor:      mtm,
		defaultMonitor: defaultM,
	}
}

func (p *MultiTenantStateProvider) monitorForTenant(orgID string) *monitoring.Monitor {
	if orgID == "" || orgID == "default" {
		return p.defaultMonitor
	}

	if p.mtMonitor != nil {
		monitor, err := p.mtMonitor.GetMonitor(orgID)
		if err != nil {
			log.Warn().Err(err).Str("org_id", orgID).Msg("Failed to get tenant monitor")
			return nil
		}
		return monitor
	}

	return nil
}

// UnifiedReadStateForTenant returns the canonical typed unified read-state for a
// specific tenant, falling back to a snapshot-backed adapter only when the
// monitor has not been wired with a resource store yet.
func (p *MultiTenantStateProvider) UnifiedReadStateForTenant(orgID string) unifiedresources.ReadState {
	monitor := p.monitorForTenant(orgID)
	if monitor == nil {
		return nil
	}
	return monitor.GetUnifiedReadStateOrSnapshot()
}

// UnifiedResourceSnapshotForTenant returns the canonical unified-resource seed
// for a specific tenant, along with its freshness marker.
func (p *MultiTenantStateProvider) UnifiedResourceSnapshotForTenant(orgID string) ([]unifiedresources.Resource, time.Time) {
	monitor := p.monitorForTenant(orgID)
	if monitor == nil {
		return nil, time.Time{}
	}

	return monitor.UnifiedResourceSnapshot()
}

// The resources API reads both seeds-with-thresholds through optional
// interface checks, so a signature drift would silently restore the registry
// defaults.
var (
	_ resourceapi.UnifiedResourceSnapshotWithStaleThresholdsProvider       = (*monitoring.Monitor)(nil)
	_ resourceapi.TenantUnifiedResourceSnapshotWithStaleThresholdsProvider = (*MultiTenantStateProvider)(nil)
	_ resourceapi.UnifiedResourceSnapshotVersionProvider                   = (*monitoring.Monitor)(nil)
	_ resourceapi.TenantUnifiedResourceSnapshotVersionProvider             = (*MultiTenantStateProvider)(nil)
)

// UnifiedResourceSnapshotWithStaleThresholdsForTenant returns a tenant's
// unified-resource seed with the stale thresholds its registry judged it by,
// read from one monitor in one call.
func (p *MultiTenantStateProvider) UnifiedResourceSnapshotWithStaleThresholdsForTenant(orgID string) ([]unifiedresources.Resource, time.Time, map[unifiedresources.DataSource]time.Duration) {
	monitor := p.monitorForTenant(orgID)
	if monitor == nil {
		return nil, time.Time{}, nil
	}
	return monitor.UnifiedResourceSnapshotWithStaleThresholds()
}

// UnifiedResourceSnapshotWithStaleThresholdsAndProvenanceForTenant returns a
// tenant's unified-resource seed, stale thresholds, mock provenance, and
// whether the tenant monitor resolved. An unresolved monitor returns
// monitorAvailable=false so live-only telemetry never tallies a fallback empty
// snapshot as an observed live read.
func (p *MultiTenantStateProvider) UnifiedResourceSnapshotWithStaleThresholdsAndProvenanceForTenant(orgID string) ([]unifiedresources.Resource, time.Time, map[unifiedresources.DataSource]time.Duration, bool, bool) {
	monitor := p.monitorForTenant(orgID)
	if monitor == nil {
		return nil, time.Time{}, nil, mock.IsMockEnabled(), false
	}
	resources, lastUpdate, thresholds, isMock := monitor.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
	return resources, lastUpdate, thresholds, isMock, true
}

// UnifiedResourceSnapshotVersionForTenant is a tenant monitor's
// UnifiedResourceSnapshotVersion; an unresolved monitor cannot answer.
func (p *MultiTenantStateProvider) UnifiedResourceSnapshotVersionForTenant(orgID string) (time.Time, map[unifiedresources.DataSource]time.Duration, bool) {
	monitor := p.monitorForTenant(orgID)
	if monitor == nil {
		return time.Time{}, nil, false
	}
	return monitor.UnifiedResourceSnapshotVersion()
}

// ResourceHealthAlertsForTenant returns only the minimal alert facts needed by
// the resource health projection, resolved from the same tenant monitor as the
// resource seed.
func (p *MultiTenantStateProvider) ResourceHealthAlertsForTenant(orgID string) []unifiedresources.ResourceHealthAlert {
	monitor := p.monitorForTenant(orgID)
	if monitor == nil {
		return nil
	}
	return unifiedresources.ResourceHealthAlertsFromActive(monitor.ActiveAlertsSnapshot())
}

// SetMultiTenantMonitor updates the multi-tenant monitor manager.
// Used during reload.
func (r *Router) SetMultiTenantMonitor(mtm *monitoring.MultiTenantMonitor) {
	r.monitorMu.Lock()
	r.mtMonitor = mtm
	r.monitorMu.Unlock()
	if mtm != nil && r.recoveryHandlers != nil {
		mtm.SetRecoveryManager(r.recoveryHandlers.manager)
	}
	if r.reportingHandlers != nil {
		r.reportingHandlers.SetMultiTenantMonitor(mtm)
	}
	if r.configHandlers != nil {
		r.configHandlers.SetMultiTenantMonitor(mtm)
		r.configHandlers.SetConfig(r.config)
	}
	if r.alertHandlers != nil {
		r.alertHandlers.SetMultiTenantMonitor(mtm)
	}
	if r.notificationHandlers != nil {
		r.notificationHandlers.SetMultiTenantMonitor(mtm)
	}
	if r.dockerAgentHandlers != nil {
		r.dockerAgentHandlers.SetMultiTenantMonitor(mtm)
	}
	if r.unifiedAgentHandlers != nil {
		r.unifiedAgentHandlers.SetMultiTenantMonitor(mtm)
	}
	if r.kubernetesAgentHandlers != nil {
		r.kubernetesAgentHandlers.SetMultiTenantMonitor(mtm)
	}
	if r.systemSettingsHandler != nil {
		r.systemSettingsHandler.SetMultiTenantMonitor(mtm)
	}
	if r.aiSettingsHandler != nil {
		r.aiSettingsHandler.SetMultiTenantMonitor(mtm)
	}
	if r.aiHandler != nil {
		r.aiHandler.SetMultiTenantMonitor(mtm)
	}
	if mtm != nil {
		if m, err := mtm.GetMonitor("default"); err == nil {
			r.monitorMu.Lock()
			r.monitor = m
			r.monitorMu.Unlock()
			if r.notificationQueueHandlers != nil {
				r.notificationQueueHandlers.SetMonitor(m)
			}
			r.bindDefaultMetadataStores(m)
		}
		mtm.SetMonitorInitializer(r.configureMonitorDependencies)
	}
	// Chat services resolve their organization's read state through the
	// monitor manager. A reload runs SetMonitor while the handler still holds
	// the retired manager, so re-point them once the replacement and its
	// initializer are in place.
	if r.aiHandler != nil {
		r.aiHandler.SetReadState(r.defaultReadState())
		r.aiHandler.rewireServices()
	}
	r.configureMetadataProviderFactory()

	// Wire tenant state provider to resource handlers
	if r.resourceHandlers != nil {
		r.resourceHandlers.SetTenantStateProvider(NewMultiTenantStateProvider(mtm, r.monitor))
		if mtm != nil {
			r.resourceHandlers.SetTenantStorageGate(mtm.AcceptsTenantStorage)
		}
	}
}
