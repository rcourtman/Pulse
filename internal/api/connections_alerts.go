package api

import (
	"context"
	"slices"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
)

type aggregatorRuntimeSources struct {
	orgID         string
	vmwarePoller  *monitoring.VMwarePoller
	truenasPoller *monitoring.TrueNASPoller
	// platformRowsOnly omits host/PBS alias snapshots and availability checks.
	// Connection-degraded alerts consume none of those inputs. In particular,
	// availability status projection would read and decode the saved checks
	// again just to build rows the alert feed discards.
	platformRowsOnly bool
}

func buildAggregatorInputsWithRuntimeSources(
	ctx context.Context,
	cfg *config.Config,
	persistence *config.ConfigPersistence,
	monitor *monitoring.Monitor,
	runtime aggregatorRuntimeSources,
) aggregatorInputs {
	inputs := aggregatorInputs{now: time.Now()}

	if cfg != nil {
		config.Mu.RLock()
		inputs.pveInstances = slices.Clone(cfg.PVEInstances)
		inputs.pbsInstances = slices.Clone(cfg.PBSInstances)
		inputs.pmgInstances = slices.Clone(cfg.PMGInstances)
		inputs.pvePollingInterval = cfg.PVEPollingInterval
		inputs.pbsPollingInterval = cfg.PBSPollingInterval
		inputs.pmgPollingInterval = cfg.PMGPollingInterval
		config.Mu.RUnlock()
		// A tenant org's agent tokens live in the instance inventory; its
		// monitor sees them alongside its own config.
		if monitor != nil && monitor.GetConfig() == cfg {
			inputs.apiTokens = monitor.APITokenSnapshot()
		} else {
			inputs.apiTokens = snapshotAPITokenRecords(cfg)
		}
		inputs.agentTokenInventoryKnown = true
	}

	if persistence != nil {
		if vmw, err := persistence.LoadVMwareConfig(); err == nil {
			inputs.vmwareInstances = vmw
		}
		if tn, err := persistence.LoadTrueNASConfig(); err == nil {
			inputs.truenasInstances = tn
		}
		if !runtime.platformRowsOnly {
			if availability, err := persistence.LoadAvailabilityTargets(); err == nil {
				inputs.availabilityTargets = availability
			}
		}
	}

	orgID := runtime.orgID
	if orgID == "" {
		orgID = "default"
	}
	if runtime.vmwarePoller != nil && len(inputs.vmwareInstances) > 0 {
		inputs.vmwareSummaries = runtime.vmwarePoller.ConnectionSummaries(orgID, inputs.vmwareInstances)
	}
	if runtime.truenasPoller != nil && len(inputs.truenasInstances) > 0 {
		inputs.truenasSummaries = runtime.truenasPoller.ConnectionSummaries(orgID, inputs.truenasInstances)
	}

	if monitor != nil {
		if runtime.platformRowsOnly {
			inputs.hosts = []models.Host{}
		} else {
			inputs.hosts = monitor.HostsSnapshot()
			inputs.agentDesiredConfigs = connectionAgentDesiredConfigFingerprints(monitor, inputs.hosts, inputs.apiTokens)
			inputs.pbsReportedNodeNames = pbsReportedNodeNamesByInstance(monitor.PBSInstancesSnapshot())
		}
		if runtime.platformRowsOnly {
			inputs.instanceHealth = monitor.ConnectionPollEvidence(platformPollKeys(inputs))
		} else {
			inputs.instanceHealth = instanceHealthByKey(monitor.SchedulerHealth())
			inputs.availabilityStatuses = monitor.AvailabilityStatusSnapshot()
		}
		// A non-default org's cfg is its monitor's detached config copy
		// (#1619), which a settings save does not update: saved PBS and PMG
		// intervals reach the monitor only as runtime overrides. Scale the
		// stale cutoff by the cadence the monitor actually polls at.
		if interval := monitor.BasePollInterval(monitoring.InstanceTypePVE); interval > 0 {
			inputs.pvePollingInterval = interval
		}
		if interval := monitor.BasePollInterval(monitoring.InstanceTypePBS); interval > 0 {
			inputs.pbsPollingInterval = interval
		}
		if interval := monitor.BasePollInterval(monitoring.InstanceTypePMG); interval > 0 {
			inputs.pmgPollingInterval = interval
		}
		inputs.plannedPollIntervals = plannedPollIntervals(monitor, inputs)
	} else {
		inputs.hosts = []models.Host{}
		inputs.instanceHealth = map[string]monitoring.InstanceHealth{}
		if !runtime.platformRowsOnly {
			inputs.availabilityStatuses = map[string]monitoring.AvailabilityProbeStatus{}
		}
	}
	if mock.IsMockEnabled() {
		inputs = applyMockLedgerInputs(inputs, !runtime.platformRowsOnly)
		inputs.agentTokenInventoryKnown = false
	}
	inputs.expectedAgentVersion = currentAgentTargetVersion()
	_ = ctx
	return inputs
}

// These are the same exact keys the platform row builders look up. The
// configured roster already identifies the connections the evaluator needs.
func platformPollKeys(in aggregatorInputs) []string {
	keys := make([]string, 0, len(in.pveInstances)+len(in.pbsInstances)+len(in.pmgInstances)+len(in.vmwareInstances)+len(in.truenasInstances))
	for _, inst := range in.pveInstances {
		keys = append(keys, "pve::"+inst.Name)
	}
	for _, inst := range in.pbsInstances {
		keys = append(keys, "pbs::"+inst.Name)
	}
	for _, inst := range in.pmgInstances {
		keys = append(keys, "pmg::"+inst.Name)
	}
	for _, inst := range in.vmwareInstances {
		keys = append(keys, "vmware::"+inst.ID)
	}
	for _, inst := range in.truenasInstances {
		keys = append(keys, "truenas::"+inst.ID)
	}
	return keys
}

// connectionTypeForAlerts maps the wire ConnectionType to the alerts package's
// narrow platform set. Types that fall outside the platform set return false
// so the caller drops the row before invoking CheckConnection.
func connectionTypeForAlerts(t ConnectionType) (alerts.ConnectionType, bool) {
	switch t {
	case ConnectionTypePVE:
		return alerts.ConnectionTypePVE, true
	case ConnectionTypePBS:
		return alerts.ConnectionTypePBS, true
	case ConnectionTypePMG:
		return alerts.ConnectionTypePMG, true
	case ConnectionTypeVMware:
		return alerts.ConnectionTypeVMware, true
	case ConnectionTypeTrueNAS:
		return alerts.ConnectionTypeTrueNAS, true
	default:
		return "", false
	}
}

// snapshotConnectionsForAlerts translates the aggregator's rich Connection
// rows into the narrow alerts.ConnectionSnapshot view. Non-platform types
// (agent, availability, docker, kubernetes) are dropped because they have
// their own alert lifecycles.
func snapshotConnectionsForAlerts(connections []Connection) []alerts.ConnectionSnapshot {
	out := make([]alerts.ConnectionSnapshot, 0, len(connections))
	for _, conn := range connections {
		alertType, ok := connectionTypeForAlerts(conn.Type)
		if !ok {
			continue
		}

		snap := alerts.ConnectionSnapshot{
			ID:               conn.ID,
			PolicyResourceID: conn.alertPolicyResourceID,
			Name:             conn.Name,
			Type:             alertType,
			State:            alerts.ConnectionState(conn.State),
			StateReason:      conn.StateReason,
			Enabled:          conn.Enabled,
			LastSeen:         conn.LastSeen,
		}
		if conn.LastError != nil {
			snap.LastError = &alerts.ConnectionErrorSnapshot{
				At:       conn.LastError.At,
				Message:  conn.LastError.Message,
				Category: conn.LastError.Category,
			}
		}
		out = append(out, snap)
	}
	return out
}

// installConnectionAlertLister gives monitor the closure its poll tick uses to
// raise and resolve connection-degraded alerts, bound to that monitor. Every
// path that attaches a monitor to the router calls it through
// configureMonitorDependencies: startup, SetMonitor after a full reload
// (node auto-registration replaces the default monitor), and the
// multi-tenant initializer that lazily creates the default monitor. A lister
// installed once at startup stays on the discarded monitor, so the
// replacement would never evaluate connection alerts again until restart.
//
// Only the default org's monitor gets a lister: the closure reads the
// default org's connection config, and per-org connection alerts are not
// wired yet. Until the platform pollers exist the monitor keeps whatever
// lister it had, so a running monitor never sees nil runtime owners.
func (r *Router) installConnectionAlertLister(monitor *monitoring.Monitor) {
	if r == nil || monitor == nil || r.configHandlers == nil || r.trueNASPoller == nil || r.vmwarePoller == nil {
		return
	}
	if orgID := monitor.GetOrgID(); orgID != "" && orgID != "default" {
		return
	}
	getCfg := r.configHandlers.Config
	getPersist := r.configHandlers.Persistence
	runtime := aggregatorRuntimeSources{
		orgID:         "default",
		truenasPoller: r.trueNASPoller,
		vmwarePoller:  r.vmwarePoller,
	}
	monitor.SetConnectionsSnapshotLister(func() []alerts.ConnectionSnapshot {
		ctx := context.Background()
		return buildAlertConnectionSnapshotsWithRuntimeSources(ctx, getCfg(ctx), getPersist(ctx), monitor, runtime)
	})
}

func buildAlertConnectionSnapshotsWithRuntimeSources(
	ctx context.Context,
	cfg *config.Config,
	persistence *config.ConfigPersistence,
	monitor *monitoring.Monitor,
	runtime aggregatorRuntimeSources,
) []alerts.ConnectionSnapshot {
	// snapshotConnectionsForAlerts keeps the platform rows (PVE, PBS, PMG,
	// VMware, TrueNAS) and drops agent and availability rows. A PBS row's
	// reported node name only becomes an alias the alert snapshot does not carry.
	runtime.platformRowsOnly = true
	inputs := buildAggregatorInputsWithRuntimeSources(ctx, cfg, persistence, monitor, runtime)
	return snapshotConnectionsForAlerts(buildConnections(inputs))
}

// plannedPollIntervals collects the adaptive scheduler's currently
// planned interval for every configured PVE/PBS/PMG instance, keyed the same
// way as instanceHealth ("pve::<name>"). Instances the scheduler has no plan
// for are omitted so the aggregator falls back to the configured cadence.
func plannedPollIntervals(monitor *monitoring.Monitor, inputs aggregatorInputs) map[string]time.Duration {
	if monitor == nil {
		return nil
	}
	out := make(map[string]time.Duration)
	record := func(instanceType monitoring.InstanceType, keyPrefix, name string) {
		if interval := monitor.PlannedPollInterval(instanceType, name); interval > 0 {
			out[keyPrefix+name] = interval
		}
	}
	for _, inst := range inputs.pveInstances {
		record(monitoring.InstanceTypePVE, "pve::", inst.Name)
	}
	for _, inst := range inputs.pbsInstances {
		record(monitoring.InstanceTypePBS, "pbs::", inst.Name)
	}
	for _, inst := range inputs.pmgInstances {
		record(monitoring.InstanceTypePMG, "pmg::", inst.Name)
	}
	return out
}
