package monitoring

import (
	"context"
	stderrors "errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/internal/readbudget"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pmg"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func matchesDatastoreExclude(datastoreName string, excludePatterns []string) bool {
	if len(excludePatterns) == 0 {
		return false
	}

	for _, pattern := range excludePatterns {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}

		// Contains pattern: *substring*
		if strings.HasPrefix(pattern, "*") && strings.HasSuffix(pattern, "*") && len(pattern) > 2 {
			substring := strings.ToLower(pattern[1 : len(pattern)-1])
			if strings.Contains(strings.ToLower(datastoreName), substring) {
				return true
			}
			continue
		}

		// Suffix pattern: *suffix
		if strings.HasPrefix(pattern, "*") && len(pattern) > 1 {
			suffix := strings.ToLower(pattern[1:])
			if strings.HasSuffix(strings.ToLower(datastoreName), suffix) {
				return true
			}
			continue
		}

		// Prefix pattern: prefix*
		if strings.HasSuffix(pattern, "*") && len(pattern) > 1 {
			prefix := strings.ToLower(pattern[:len(pattern)-1])
			if strings.HasPrefix(strings.ToLower(datastoreName), prefix) {
				return true
			}
			continue
		}

		// Exact match (case-insensitive)
		if strings.EqualFold(pattern, datastoreName) {
			return true
		}
	}

	return false
}

func pbsDatastoreStatus(ds pbs.Datastore) string {
	status := strings.TrimSpace(ds.Status)
	if status != "" {
		return status
	}
	if strings.TrimSpace(ds.Error) != "" {
		return "unavailable"
	}
	return "available"
}

// pbsDatastoreUsage matches the PBS dashboard, which divides by used plus
// available. The filesystem total also counts blocks reserved for root (5% by
// default on ext4), which backups can never use.
func pbsDatastoreUsage(total, used, avail int64) float64 {
	if total <= 0 {
		return 0
	}
	return safePercentage(float64(used), float64(used)+float64(avail))
}

func pbsJobHealthEvidenceFromFacts(facts []pbs.JobHealthEvidence, observedAt time.Time) []models.PBSJobHealthEvidence {
	if len(facts) == 0 {
		return []models.PBSJobHealthEvidence{}
	}
	out := make([]models.PBSJobHealthEvidence, 0, len(facts))
	for _, fact := range facts {
		evidence := models.PBSJobHealthEvidence{
			ID:             fact.ID,
			Family:         fact.Family,
			Store:          fact.Store,
			Remote:         fact.Remote,
			SyncDirection:  fact.SyncDirection,
			Namespace:      fact.Namespace,
			Schedule:       fact.Schedule,
			Comment:        fact.Comment,
			Enabled:        fact.Enabled,
			LastRunState:   fact.LastRunState,
			LastRunUPID:    fact.LastRunUPID,
			LastRunEndtime: fact.LastRunEndtime,
			NextRun:        fact.NextRun,
			UPID:           fact.UPID,
			WorkerType:     fact.WorkerType,
			WorkerID:       fact.WorkerID,
			TaskStatus:     fact.TaskStatus,
			TaskStartTime:  fact.TaskStartTime,
			TaskEndTime:    fact.TaskEndTime,
			Confidence:     fact.Confidence,
			EvidenceSource: fact.EvidenceSource,
			EvidenceScope:  fact.EvidenceScope,
			Error:          fact.Error,
		}
		evidence.Freshness = pbsJobHealthFreshness(fact, observedAt)
		evidence.Posture, evidence.PostureReason = pbsJobHealthPosture(fact, evidence.Freshness)
		out = append(out, evidence)
	}
	return out
}

func pbsJobHealthFreshness(fact pbs.JobHealthEvidence, observedAt time.Time) models.PBSJobHealthFreshness {
	freshness := models.PBSJobHealthFreshness{
		ObservedAt: observedAt.UTC(),
		State:      "unknown",
	}
	if fact.LastRunEndtime > 0 {
		freshness.LastRunEndTime = time.Unix(fact.LastRunEndtime, 0).UTC()
	} else if fact.TaskEndTime > 0 {
		freshness.LastRunEndTime = time.Unix(fact.TaskEndTime, 0).UTC()
	}
	if fact.NextRun > 0 {
		freshness.NextRun = time.Unix(fact.NextRun, 0).UTC()
	}
	if !freshness.LastRunEndTime.IsZero() {
		freshness.AgeSeconds = int64(observedAt.Sub(freshness.LastRunEndTime).Seconds())
		if freshness.AgeSeconds < 0 {
			freshness.AgeSeconds = 0
		}
		freshness.State = "observed"
	}
	if !freshness.NextRun.IsZero() {
		if observedAt.After(freshness.NextRun) && (freshness.LastRunEndTime.IsZero() || freshness.LastRunEndTime.Before(freshness.NextRun)) {
			freshness.State = "overdue"
		} else if freshness.State == "unknown" {
			freshness.State = "scheduled"
		}
	}
	return freshness
}

func pbsJobHealthPosture(fact pbs.JobHealthEvidence, freshness models.PBSJobHealthFreshness) (string, string) {
	if fact.Error != "" {
		return "unknown", strings.TrimSpace(fact.Confidence)
	}
	outcome := pbsTaskStatusOutcome(firstNonEmptyString(fact.TaskStatus, fact.LastRunState))
	// A failed last run outranks a missed next one: an overdue job whose last
	// run failed is still failed, not merely late.
	if outcome == "failed" {
		return "critical", "last-run-failed"
	}
	if freshness.State == "overdue" {
		return "warning", "job-overdue"
	}
	switch outcome {
	case "":
		// PBS names the run in progress but has no result for it yet.
		if fact.LastRunUPID != "" && fact.LastRunEndtime == 0 && fact.TaskEndTime == 0 {
			return "healthy", "running"
		}
		return "unknown", "no-run-observed"
	case "ok":
		return "healthy", "last-run-success"
	case "running":
		return "healthy", "running"
	case "warning":
		return "warning", "last-run-warning"
	default:
		return "unknown", "last-run-state-unknown"
	}
}

// pbsTaskStatusOutcome reads a PBS task or job status the way Proxmox's own UI
// does (proxmox-widget-toolkit parse_task_status). PBS writes "OK",
// "WARNINGS: <n>", "unknown", or, for a failure, the error message itself with
// no prefix, such as "remote 'offsite' does not exist" or "broken pipe".
// Matching words like "error" missed failures that lack them, and matching
// "ok" called "broken pipe" a success.
func pbsTaskStatusOutcome(status string) string {
	lower := strings.ToLower(strings.TrimSpace(status))
	switch {
	case lower == "":
		return ""
	case lower == "ok":
		return "ok"
	case strings.HasPrefix(lower, "warnings:"):
		return "warning"
	case lower == "unknown":
		return "unknown"
	case lower == "running":
		return "running"
	default:
		return "failed"
	}
}

// pbsJobIdentity identifies one job across polls. PBS job ids are only unique
// within a family, so a sync and a verify job may share one.
type pbsJobIdentity struct{ family, id string }

func pbsJobKey(entry models.PBSJobHealthEvidence) pbsJobIdentity {
	return pbsJobIdentity{strings.ToLower(strings.TrimSpace(entry.Family)), strings.TrimSpace(entry.ID)}
}

// carryPBSJobFailures keeps a job's last completed failure known while PBS
// cannot report a newer outcome. PBS's /admin job status drops the previous
// result while the next run is in progress, an overdue or unreadable job
// reports none, and a failed read lists no jobs at all; treating any of those
// as recovery would clear a failed-job alert and raise it again on the next
// poll. A carried failure clears only when the job's newest run is observed to
// succeed or warn, or when a complete read no longer lists the job (removed),
// or lists it disabled. An unread history query cannot retire a failure
// observed only in that history; it is not authority over configured jobs.
func carryPBSJobFailures(previous, current []models.PBSJobHealthEvidence, readFailed bool) []models.PBSJobHealthEvidence {
	failed := latestPBSJobFailures(previous)
	if len(failed) == 0 {
		return current
	}

	type historyScope struct{ family, store string }
	unreadFamilies := make(map[string]bool)
	unreadHistory := make(map[historyScope]bool)
	for _, entry := range current {
		if strings.TrimSpace(entry.Error) == "" {
			continue
		}
		family := strings.ToLower(strings.TrimSpace(entry.Family))
		if entry.ID == family+":partial" && entry.EvidenceSource == pbs.JobEvidenceSourcePBSPartialRead {
			unreadFamilies[family] = true
		}
		if entry.EvidenceSource == pbs.JobEvidenceSourcePBSTaskHistory &&
			entry.EvidenceScope == pbs.JobEvidenceScopePartialRead &&
			(entry.Confidence == pbs.JobEvidenceConfidencePartialError || entry.Confidence == pbs.JobEvidenceConfidencePartialPermission) {
			unreadHistory[historyScope{family, strings.TrimSpace(entry.Store)}] = true
		}
	}

	// Most polls already contain authoritative results. Copy the roster
	// only when replacing a row or appending an unobserved failure.
	var out []models.PBSJobHealthEvidence
	copyPrefix := func(n int) {
		if out == nil {
			out = make([]models.PBSJobHealthEvidence, n, len(current)+len(failed))
			copy(out, current)
		}
	}
	// Only prior failures can be carried. Keep them available for repeated
	// observations of the same job without indexing unrelated history.
	seen := make(map[pbsJobIdentity]bool, min(len(current), len(failed)))
	for i, entry := range current {
		key := pbsJobKey(entry)
		if prior, ok := failed[key]; ok {
			seen[key] = true
			if entry.Enabled && !pbsJobReportsOutcome(entry) {
				copyPrefix(i)
				entry = prior
			}
		}
		if out != nil {
			out = append(out, entry)
		}
	}
	for key, prior := range failed {
		if seen[key] {
			continue
		}
		family := strings.ToLower(strings.TrimSpace(prior.Family))
		historyUnread := prior.EvidenceScope == pbs.JobEvidenceScopeObservedTask &&
			(unreadHistory[historyScope{family, ""}] || unreadHistory[historyScope{family, strings.TrimSpace(prior.Store)}])
		if readFailed || unreadFamilies[family] || historyUnread {
			copyPrefix(len(current))
			out = append(out, prior)
		}
	}
	if out != nil {
		return out
	}
	if current == nil {
		return []models.PBSJobHealthEvidence{}
	}
	return current
}

// carryPBSJobFailuresForInstance carries failures from the instance's last
// stored results, or, on the first poll after a restart when state holds none,
// from the persisted failure record of the same server, and records what is
// still failing. Records of connections no longer configured are dropped.
func (m *Monitor) carryPBSJobFailuresForInstance(instanceID, host string, current []models.PBSJobHealthEvidence, readFailed bool) []models.PBSJobHealthEvidence {
	previous := m.state.PBSJobHealthEvidence(instanceID)
	if len(previous) == 0 {
		previous = m.pbsJobFailureStore.Get(instanceID, host)
	}
	carried := carryPBSJobFailures(previous, current, readFailed)
	if m.pbsJobFailureStore != nil {
		latest := latestPBSJobFailures(carried)
		failures := make([]models.PBSJobHealthEvidence, 0, len(latest))
		for _, entry := range latest {
			failures = append(failures, entry)
		}
		if err := m.pbsJobFailureStore.Set(instanceID, host, failures); err != nil {
			log.Warn().Err(err).Str("instance", instanceID).Msg("Failed to record PBS job failures")
		}
	}
	config.Mu.RLock()
	var configured []string
	if m.config != nil {
		configured = make([]string, 0, len(m.config.PBSInstances))
		for _, cfg := range m.config.PBSInstances {
			configured = append(configured, PBSMonitorResourceID(cfg.Name))
		}
	}
	config.Mu.RUnlock()
	if configured != nil {
		if err := m.pbsJobFailureStore.Retain(configured); err != nil {
			log.Warn().Err(err).Msg("Failed to prune PBS job failure record")
		}
	}
	return carried
}

// History can report several completed runs of the same job in one poll.
// Never persist or revive an older failure after observing a newer outcome.
func latestPBSJobFailures(entries []models.PBSJobHealthEvidence) map[pbsJobIdentity]models.PBSJobHealthEvidence {
	failures := make(map[pbsJobIdentity]models.PBSJobHealthEvidence)
	latestFailedRun := make(map[pbsJobIdentity]int)
	for i, entry := range entries {
		if entry.Posture != "critical" || entry.PostureReason != "last-run-failed" || strings.TrimSpace(entry.ID) == "" {
			continue
		}
		key := pbsJobKey(entry)
		if entry.EvidenceScope != pbs.JobEvidenceScopeObservedTask {
			failures[key] = entry
			continue
		}
		if j, exists := latestFailedRun[key]; !exists || !entry.Freshness.LastRunEndTime.Before(entries[j].Freshness.LastRunEndTime) {
			latestFailedRun[key] = i
		}
	}
	if len(latestFailedRun) != 0 {
		for i, entry := range entries {
			if entry.EvidenceScope != pbs.JobEvidenceScopeObservedTask || entry.Posture == "critical" || !pbsJobReportsOutcome(entry) {
				continue
			}
			key := pbsJobKey(entry)
			if j, exists := latestFailedRun[key]; exists {
				failedAt, endedAt := entries[j].Freshness.LastRunEndTime, entry.Freshness.LastRunEndTime
				if endedAt.After(failedAt) || (endedAt.Equal(failedAt) && i > j) {
					delete(latestFailedRun, key)
				}
			}
		}
		for key, i := range latestFailedRun {
			failures[key] = entries[i]
		}
	}
	return failures
}

// pbsJobReportsOutcome says whether this poll observed how the job's newest
// run ended: success, warning or failure, rather than running or an
// unreadable state. It reads the run's own status, not the posture, so a
// successful run first seen after its next schedule passed still counts.
func pbsJobReportsOutcome(entry models.PBSJobHealthEvidence) bool {
	if strings.TrimSpace(entry.Error) != "" {
		return false
	}
	switch pbsTaskStatusOutcome(firstNonEmptyString(entry.TaskStatus, entry.LastRunState)) {
	case "ok", "warning", "failed":
		return true
	default:
		return false
	}
}

// pollPBSInstance polls a single PBS instance
func (m *Monitor) pollPBSInstance(ctx context.Context, instanceName string, client *pbs.Client) {
	start := time.Now()
	debugEnabled := logging.IsLevelEnabled(zerolog.DebugLevel)
	var pollErr, readErr error
	var pbsInst models.PBSInstance
	publishResult := false
	skipped := false
	// Keep one line per reading, not per datastore or job. This message is
	// shown on Connections and can enter alert metadata, so use fixed text
	// rather than copying upstream responses or request URLs.
	var failedReads map[string]bool
	noteReadFailure := func(operation string) {
		if failedReads[operation] {
			return
		}
		if failedReads == nil {
			failedReads = make(map[string]bool)
		}
		failedReads[operation] = true
		readErr = stderrors.Join(readErr, fmt.Errorf("%s failed on PBS: See Pulse logs for details.", operation))
	}
	if m.pollMetrics != nil {
		m.pollMetrics.IncInFlight("pbs")
		// Keep the poll visible until outcome accounting and publication finish.
		defer m.pollMetrics.DecInFlight("pbs")
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			skipped = false
			pollErr = fmt.Errorf("panic while polling PBS instance %q: %v", instanceName, recovered)
			log.Error().
				Str("goroutine", fmt.Sprintf("pollPBSInstance-%s", instanceName)).
				Interface("panic", recovered).
				Stack().
				Msg("Recovered from panic in monitoring goroutine")
		}
		if skipped {
			return
		}

		m.recordTaskOutcome(InstanceTypePBS, instanceName, pollErr, readErr)
		if m.stalenessTracker != nil {
			if pollErr == nil {
				m.stalenessTracker.UpdateSuccess(InstanceTypePBS, instanceName, nil)
			} else {
				m.stalenessTracker.UpdateError(InstanceTypePBS, instanceName)
			}
		}
		if publishResult {
			m.publishPBSConnectionOutcome(pbsInst, pollErr)
		}
		if m.pollMetrics != nil {
			m.pollMetrics.RecordResult(PollResult{
				InstanceName: instanceName,
				InstanceType: "pbs",
				Success:      pollErr == nil,
				Partial:      pollErr == nil && readErr != nil,
				Error:        pollErr,
				StartTime:    start,
				EndTime:      time.Now(),
			})
		}
	}()

	// Get instance config snapshot under config.Mu so concurrent edits/reloads
	// cannot race with an in-flight PBS poll.
	var instanceCfg *config.PBSInstance
	config.Mu.RLock()
	if m.config != nil {
		for _, cfg := range m.config.PBSInstances {
			if cfg.Name == instanceName {
				snapshot := cfg
				snapshot.ExcludeDatastores = append([]string(nil), cfg.ExcludeDatastores...)
				if cfg.VerificationExpected != nil {
					v := *cfg.VerificationExpected
					snapshot.VerificationExpected = &v
				}
				instanceCfg = &snapshot
				break
			}
		}
	}
	config.Mu.RUnlock()
	if instanceCfg == nil {
		pollErr = fmt.Errorf("PBS instance config %q not found", instanceName)
		log.Error().Str("instance", instanceName).Msg("PBS instance config not found")
		return
	}
	// A slow log sink must not hold the shared config lock. The diagnostic
	// describes the same snapshot that this poll will use.
	if debugEnabled {
		log.Debug().
			Str("instance", instanceName).
			Bool("monitorDatastores", instanceCfg.MonitorDatastores).
			Msg("Found PBS instance config")
	}
	if instanceCfg.Disabled {
		skipped = true
		if debugEnabled {
			log.Debug().Str("instance", instanceName).Msg("Skipping PBS poll: instance is paused")
		}
		return
	}
	includeDatastore := func(datastoreName string) bool {
		return !matchesDatastoreExclude(datastoreName, instanceCfg.ExcludeDatastores)
	}

	// Initialize PBS instance with default values
	pbsInst = models.PBSInstance{
		NodeMetricsUnavailable: true,
		ID:                     PBSMonitorResourceID(instanceName),
		Name:                   instanceName,
		Host:                   instanceCfg.Host,
		GuestURL:               instanceCfg.GuestURL,
		Status:                 "offline",
		Version:                "unknown",
		ConnectionHealth:       "unhealthy",
		LastSeen:               time.Now(),
	}
	publishResult = true

	// Check if context is cancelled after the configured instance projection is
	// available, so cancellation still publishes the same failed poll outcome.
	select {
	case <-ctx.Done():
		pollErr = ctx.Err()
		if debugEnabled {
			log.Debug().Str("instance", instanceName).Msg("polling cancelled")
		}
		return
	default:
	}

	if debugEnabled {
		log.Debug().Str("instance", instanceName).Msg("polling PBS instance")
	}

	// Try to get version first
	var fallbackDatastores []pbs.Datastore
	hasFallbackDatastores := false
	version, versionErr := client.GetVersion(ctx)
	if versionErr == nil {
		pbsInst.Status = "online"
		pbsInst.Version = version.Version
		pbsInst.ConnectionHealth = "healthy"
		m.resetAuthFailures(instanceName, "pbs")

		if debugEnabled {
			log.Debug().
				Str("instance", instanceName).
				Str("version", version.Version).
				Bool("monitorDatastores", instanceCfg.MonitorDatastores).
				Msg("PBS version retrieved successfully")
		}
	} else {
		if debugEnabled {
			log.Debug().Err(versionErr).Str("instance", instanceName).Msg("failed to get PBS version, trying fallback")
		}

		// Use parent context for proper cancellation chain
		ctx2, cancel2 := context.WithTimeout(ctx, 10*time.Second)
		defer cancel2()
		var datastoreErr error
		fallbackDatastores, datastoreErr = client.GetDatastoresFiltered(ctx2, includeDatastore)
		if datastoreErr == nil {
			hasFallbackDatastores = true
			pbsInst.Status = "online"
			pbsInst.Version = "connected"
			pbsInst.ConnectionHealth = "healthy"
			m.resetAuthFailures(instanceName, "pbs")

			log.Info().
				Str("instance", instanceName).
				Msg("PBS connected (version unavailable but datastores accessible)")
		} else {
			pbsInst.Status = "offline"
			pbsInst.ConnectionHealth = "error"
			connectionErr := versionErr
			if errors.IsAuthError(datastoreErr) {
				connectionErr = datastoreErr
			}
			monErr := errors.WrapConnectionError("get_pbs_version", instanceName, connectionErr)
			pollErr = monErr
			log.Error().Err(monErr).Str("instance", instanceName).Msg("failed to connect to PBS")

			if errors.IsAuthError(versionErr) || errors.IsAuthError(datastoreErr) {
				m.recordAuthFailure(instanceName, "pbs")
			}
			// The connectivity fallback also failed datastore discovery. Qualify
			// retained backup evidence through the ordinary serialized admission.
			if !stderrors.Is(datastoreErr, context.Canceled) {
				m.pollPBSBackupsAsync(instanceName, client, instanceCfg, nil, nil, datastoreErr)
			}
			return
		}
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		pollErr = ctxErr
		return
	}

	// The PBS-reported node hostname is machine-identity evidence: connected
	// systems grouping merges the host agent running on this machine into
	// this PBS connection through it, even when the configured connection
	// address is an IP or DNS alias the agent never reports.
	if nodeName, nodeNameErr := client.GetNodeName(ctx); nodeNameErr == nil {
		pbsInst.NodeName = strings.TrimSpace(nodeName)
	} else if ctxErr := ctx.Err(); ctxErr != nil {
		pollErr = stderrors.Join(ctxErr, nodeNameErr)
		return
	} else if !stderrors.Is(nodeNameErr, pbs.ErrNodeNameUnavailableForAuth) && debugEnabled {
		log.Debug().Err(nodeNameErr).Str("instance", instanceName).Msg("could not get PBS node name")
	}

	// Get node status (CPU, memory, etc.)
	nodeStatus, err := client.GetNodeStatus(ctx)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			pollErr = stderrors.Join(ctxErr, err)
			return
		}
		noteReadFailure("pbs_node_metrics")
		if debugEnabled {
			log.Debug().Err(err).Str("instance", instanceName).Msg("could not get PBS node status (may need Sys.Audit permission)")
		}
	} else if nodeStatus != nil {
		pbsInst.NodeMetricsUnavailable = false
		pbsInst.CPU = nodeStatus.CPU
		if nodeStatus.Memory.Total > 0 {
			pbsInst.Memory = float64(nodeStatus.Memory.Used) / float64(nodeStatus.Memory.Total) * 100
			pbsInst.MemoryUsed = nodeStatus.Memory.Used
			pbsInst.MemoryTotal = nodeStatus.Memory.Total
		}
		pbsInst.Uptime = nodeStatus.Uptime
		m.recordPBSNodeHistory(pbsInst.ID, nodeStatus, time.Now())

		log.Debug().
			Str("instance", instanceName).
			Float64("cpu", pbsInst.CPU).
			Float64("memory", pbsInst.Memory).
			Int64("uptime", pbsInst.Uptime).
			Msg("PBS node status retrieved")
	}

	// Keep discovery quality with the immutable input to the background backup
	// poll. Public datastore presentation is not an authoritative scope receipt.
	namespaceErrors := make(map[string]error)
	var datastoreDiscoveryErr error
	datastoresListed := false
	// Poll datastores if enabled
	if instanceCfg.MonitorDatastores {
		var datastores []pbs.Datastore
		var err error
		if hasFallbackDatastores {
			datastores = fallbackDatastores
		} else {
			datastores, err = client.GetDatastoresFiltered(ctx, includeDatastore)
		}
		if err == nil && len(datastores) == 0 {
			err = client.CheckDatastoresHidden(ctx)
		}
		if err != nil {
			datastoreDiscoveryErr = err
			noteReadFailure("pbs_datastore_discovery")
			if ctxErr := ctx.Err(); ctxErr != nil {
				pollErr = stderrors.Join(ctxErr, err)
				if !stderrors.Is(ctxErr, context.Canceled) && !stderrors.Is(datastoreDiscoveryErr, context.Canceled) {
					m.pollPBSBackupsAsync(instanceName, client, instanceCfg, nil, nil, datastoreDiscoveryErr)
				}
				return
			}
			monErr := errors.WrapAPIError("get_datastores", instanceName, err, 0)
			log.Error().Err(monErr).Str("instance", instanceName).Msg("failed to get datastores")
		} else {
			log.Info().
				Str("instance", instanceName).
				Int("count", len(datastores)).
				Msg("Got PBS datastores")
			datastoresListed = len(datastores) > 0

			// One unresponsive datastore must leave time for the others.
			namespaceLists := make([][]pbs.Namespace, len(datastores))
			namespaceReadErrs := make([]error, len(datastores))
			readbudget.Each(ctx, len(datastores), func(ctx context.Context, i int) {
				namespaceLists[i], namespaceReadErrs[i] = client.ListNamespaces(ctx, datastores[i].Store, "", 0)
			})
			for i, ds := range datastores {
				if ctxErr := ctx.Err(); ctxErr != nil {
					pollErr = ctxErr
					pbsInst.Datastores = nil
					return
				}
				// Skip excluded datastores (for removable/unmounted datastores)
				if matchesDatastoreExclude(ds.Store, instanceCfg.ExcludeDatastores) {
					log.Debug().
						Str("instance", instanceName).
						Str("datastore", ds.Store).
						Msg("Skipping excluded datastore")
					continue
				}
				// A datastore may report an unavailable status on a valid read.
				// Error is set by the client when the status read failed.
				if ds.Error != "" {
					noteReadFailure("pbs_datastore_status")
				}
				total := ds.Total
				if total == 0 && ds.TotalSpace > 0 {
					total = ds.TotalSpace
				}
				used := ds.Used
				if used == 0 && ds.UsedSpace > 0 {
					used = ds.UsedSpace
				}
				avail := ds.Avail
				if avail == 0 && ds.AvailSpace > 0 {
					avail = ds.AvailSpace
				}
				if total == 0 && used > 0 && avail > 0 {
					total = used + avail
				}

				log.Debug().
					Str("store", ds.Store).
					Int64("total", total).
					Int64("used", used).
					Int64("avail", avail).
					Int64("orig_total", ds.Total).
					Int64("orig_total_space", ds.TotalSpace).
					Msg("PBS datastore details")

				modelDS := models.PBSDatastore{
					Name:                ds.Store,
					Total:               total,
					Used:                used,
					Free:                avail,
					Usage:               pbsDatastoreUsage(total, used, avail),
					Status:              pbsDatastoreStatus(ds),
					Error:               ds.Error,
					DeduplicationFactor: ds.DeduplicationFactor,
				}

				namespaces, err := namespaceLists[i], namespaceReadErrs[i]
				if err != nil {
					if ctxErr := ctx.Err(); ctxErr != nil {
						pollErr = stderrors.Join(ctxErr, err)
						pbsInst.Datastores = nil
						return
					}
					namespaceErrors[ds.Store] = err
					noteReadFailure("pbs_namespace_discovery")
					log.Warn().Err(err).
						Str("instance", instanceName).
						Str("datastore", ds.Store).
						Msg("Failed to list namespaces")
				} else {
					for _, ns := range namespaces {
						nsPath := ns.NS
						if nsPath == "" {
							nsPath = ns.Path
						}
						if nsPath == "" {
							nsPath = ns.Name
						}

						modelNS := models.PBSNamespace{
							Path:   nsPath,
							Parent: ns.Parent,
							Depth:  strings.Count(nsPath, "/"),
						}
						modelDS.Namespaces = append(modelDS.Namespaces, modelNS)
					}

					hasRoot := false
					for _, ns := range modelDS.Namespaces {
						if ns.Path == "" {
							hasRoot = true
							break
						}
					}
					if !hasRoot {
						modelDS.Namespaces = append([]models.PBSNamespace{{Path: "", Depth: 0}}, modelDS.Namespaces...)
					}
				}

				pbsInst.Datastores = append(pbsInst.Datastores, modelDS)
			}
		}
	}

	if instanceCfg.MonitorBackups || instanceCfg.MonitorSyncJobs || instanceCfg.MonitorVerifyJobs || instanceCfg.MonitorPruneJobs || instanceCfg.MonitorGarbageJobs {
		if ctxErr := ctx.Err(); ctxErr != nil {
			pollErr = ctxErr
			pbsInst.Datastores = nil
			return
		}
		datastoreNames := make([]string, 0, len(pbsInst.Datastores))
		for _, ds := range pbsInst.Datastores {
			datastoreNames = append(datastoreNames, ds.Name)
		}
		jobFacts, err := client.GetJobHealthEvidence(ctx, datastoreNames, pbs.JobHealthOptions{
			MonitorBackups:     instanceCfg.MonitorBackups,
			MonitorSyncJobs:    instanceCfg.MonitorSyncJobs,
			MonitorVerifyJobs:  instanceCfg.MonitorVerifyJobs,
			MonitorPruneJobs:   instanceCfg.MonitorPruneJobs,
			MonitorGarbageJobs: instanceCfg.MonitorGarbageJobs,
		})
		if ctxErr := ctx.Err(); ctxErr != nil {
			pollErr = stderrors.Join(ctxErr, err)
			pbsInst.Datastores = nil
			return
		}
		if err != nil {
			noteReadFailure("pbs_job_health")
			log.Warn().Err(err).
				Str("instance", instanceName).
				Msg("Failed to collect PBS job health evidence")
		}
		// Inspect new facts, not carried job failures or the intentional
		// history page cap. A failed job is data, not a failed read.
		for _, fact := range jobFacts {
			if fact.Confidence == pbs.JobEvidenceConfidencePartialError ||
				fact.Confidence == pbs.JobEvidenceConfidencePartialPermission {
				noteReadFailure("pbs_job_health")
				break
			}
		}
		pbsInst.JobHealthEvidence = m.carryPBSJobFailuresForInstance(
			pbsInst.ID,
			pbsInst.Host,
			pbsJobHealthEvidenceFromFacts(jobFacts, time.Now()),
			err != nil,
		)
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		pollErr = ctxErr
		pbsInst.Datastores = nil
		return
	}

	// Only now: the reads above need names that PBS listed in this poll.
	if instanceCfg.MonitorDatastores {
		for _, ds := range m.lastPBSDatastores(pbsInst.ID) {
			if !includeDatastore(ds.Name) || slices.ContainsFunc(pbsInst.Datastores, func(listed models.PBSDatastore) bool { return listed.Name == ds.Name }) {
				continue
			}
			if datastoreDiscoveryErr == nil {
				// PBS leaves out a datastore that it no longer lets this login
				// see. That is not a deletion: its backups are only unread.
				hiddenErr := client.CheckDatastoreHidden(ctx, ds.Name)
				if hiddenErr == nil {
					continue
				}
				namespaceErrors[ds.Name] = hiddenErr
				noteReadFailure("pbs_datastore_access")
				log.Warn().Err(hiddenErr).
					Str("instance", instanceName).
					Str("datastore", ds.Name).
					Msg("PBS datastore is no longer listed; keeping its last reading")
			}
			pbsInst.Datastores = append(pbsInst.Datastores, ds)
		}
	}

	// Convert PBS datastores to Storage entries for unified storage view.
	// Reconcile the instance's storage slice whenever datastore discovery
	// succeeded, including an authoritative empty or fully excluded list, so
	// removed or excluded datastores do not remain stuck in unified storage.
	// Failed discovery skips this update to avoid erasing last-known storage
	// on an unread error.
	if instanceCfg.MonitorDatastores && datastoreDiscoveryErr == nil {
		pbsStorages := make([]models.Storage, 0, len(pbsInst.Datastores))
		for _, ds := range pbsInst.Datastores {
			// Create a storage entry for this PBS datastore
			storageID := fmt.Sprintf("pbs-%s-%s", instanceName, ds.Name)
			pbsStorage := models.Storage{
				ID: storageID,
				// The unified registry and thresholds UI key this datastore by
				// its canonical "<instance-id>/<name>" ID; carrying it as an
				// alias lets alert override lookups accept either format (#1591).
				AliasIDs: []string{pbsInst.ID + "/" + ds.Name},
				Name:     ds.Name,
				Node:     instanceName, // Use PBS instance name as "node"
				Instance: PBSMonitorResourceID(instanceName),
				Type:     "pbs",
				Status:   ds.Status,
				Total:    ds.Total,
				Used:     ds.Used,
				Free:     ds.Free,
				Usage:    ds.Usage,
				Content:  "backup", // PBS datastores are for backups
				Shared:   true,     // PBS datastores are typically shared/network storage
				Enabled:  true,
				Active:   pbsInst.Status == "online",
				LastSeen: pbsInst.LastSeen,
			}
			pbsStorages = append(pbsStorages, pbsStorage)
		}
		m.state.UpdateStorageForInstance(pbsInst.ID, pbsStorages)
		// PBS storage is not evaluated by the unified metric path (which
		// handles TrueNAS and VMware storage). Evaluate fresh poll observations
		// here, as the PVE storage poller does, rather than relying on mock ticks.
		if m.alertManager != nil {
			// The final outcome is published when this poll returns, which is
			// too late for these checks to see a maintenance window.
			m.state.UpdatePBSInstance(pbsInst)
			m.ensurePBSInstancePublishedForAlerts(pbsInst)
			for _, storage := range pbsStorages {
				m.alertManager.CheckStorageWithCapacityTrend(storage, m.storageCapacityTrend(storage, time.Now()))
			}
			// Nothing checks a deleted datastore again. An empty list can also
			// mean the token lost its access to them.
			if datastoresListed {
				m.alertManager.SyncStorageAlertsForInstance(pbsInst.ID, pbsStorages)
			}
		}
		log.Debug().
			Str("instance", instanceName).
			Int("storageEntries", len(pbsStorages)).
			Msg("Added PBS datastores to unified storage view")
	}

	// A successful empty scope and a failed discovery both need an accepted
	// backup-poll result; neither may silently keep the last good protection.
	if !stderrors.Is(datastoreDiscoveryErr, context.Canceled) {
		m.pollPBSBackupsAsync(instanceName, client, instanceCfg, pbsInst.Datastores, namespaceErrors, datastoreDiscoveryErr)
	}
}

// pollPBSBackupsAsync admits all backup-scope outcomes through one worker.
// Failed discovery never becomes an empty enumeration, and a skipped/disabled
// discovery is not absence evidence. Keeping failure/empty publication inside
// this admission prevents it from racing an older in-flight backup worker.
func (m *Monitor) pollPBSBackupsAsync(instanceName string, client *pbs.Client, instanceCfg *config.PBSInstance, datastores []models.PBSDatastore, namespaceErrors map[string]error, discoveryErr error) {
	m.pollPBSBackupsAsyncWithLogger(instanceName, client, instanceCfg, datastores, namespaceErrors, discoveryErr, &log.Logger)
}

func (m *Monitor) pollPBSBackupsAsyncWithLogger(instanceName string, client *pbs.Client, instanceCfg *config.PBSInstance, datastores []models.PBSDatastore, namespaceErrors map[string]error, discoveryErr error, logger *zerolog.Logger) {
	logSkip := func(reason string) {
		logger.Debug().Str("instance", instanceName).Str("reason", reason).Msg("Skipping PBS backup polling this cycle")
	}
	switch {
	case !instanceCfg.MonitorBackups:
		logSkip("backup collection disabled for this connection")
		return
	case !instanceCfg.MonitorDatastores:
		logSkip("datastore monitoring disabled for this connection")
		return
	case !m.backupPollingEnabledSetting():
		logSkip("backup polling globally disabled")
		return
	}
	now := time.Now()
	m.mu.RLock()
	lastPoll := m.lastPBSBackupPoll[instanceName]
	m.mu.RUnlock()
	shouldPoll, reason, newLast := m.shouldRunBackupPoll(lastPoll, now)
	if !shouldPoll {
		logSkip(reason)
		return
	}

	owner, reason := m.beginPBSBackupPoll(instanceName, client, lastPoll, newLast)
	if owner == nil {
		logSkip(reason)
		return
	}

	// Copy the caller-owned inventory only when an admitted worker will
	// consume it. A slow scan can keep the slot after the next run is due;
	// foreground polls must not pay for another snapshot on each refusal.
	var datastoreSnapshot []models.PBSDatastore
	var namespaceErrorSnapshot map[string]error
	if discoveryErr == nil {
		datastoreSnapshot = append([]models.PBSDatastore(nil), datastores...)
		for i := range datastoreSnapshot {
			datastoreSnapshot[i].Namespaces = append([]models.PBSNamespace(nil), datastores[i].Namespaces...)
		}
		namespaceErrorSnapshot = make(map[string]error, len(namespaceErrors))
		for name, err := range namespaceErrors {
			namespaceErrorSnapshot[name] = err
		}
	}

	go func() {
		// Keep the claim and its progress marker until panic recovery returns,
		// just as for the ordinary completion diagnostic below.
		defer m.finishPBSBackupPoll(instanceName, owner)
		defer recoverFromPanic(fmt.Sprintf("pollPBSBackups-%s", instanceName))

		// The main polling loop cancels its per-cycle context after returning.
		// Backup work keeps the existing independent, runtime-scoped deadline.
		parentCtx := context.WithValue(owner.ctx, pbsBackupPollContextKey{}, owner)
		backupCtx, cancel := context.WithTimeout(parentCtx, 5*time.Minute)
		defer cancel()
		if backupCtx.Err() != nil {
			return
		}
		if discoveryErr != nil {
			owner.unread = true
			current, err := m.publishPBSBackupDiscoveryFailure(backupCtx, instanceName, discoveryErr)
			if !current {
				return
			}
			if err != nil {
				logger.Warn().Err(err).Str("instance", instanceName).Msg("Failed to build PBS discovery failure observation")
				return
			}
		} else {
			// The explicit empty list is authoritative and reconciles only this
			// connection; the ordinary poller also drops its live rows/cache.
			m.pollPBSBackups(backupCtx, instanceName, client, datastoreSnapshot, namespaceErrorSnapshot)
		}
		logger.Info().Str("instance", instanceName).Dur("duration", time.Since(now)).Msg("Completed background PBS backup polling")
	}()
}

// Keep the ownership check and enqueue ordered with client replacement, but
// release the publication fence before writing the worker's diagnostics.
func (m *Monitor) publishPBSBackupDiscoveryFailure(ctx context.Context, instanceName string, discoveryErr error) (current bool, err error) {
	unlock, current := m.beginPBSBackupPublication(ctx, instanceName)
	if !current {
		return false, nil
	}
	defer unlock()

	// One unreadable discovery scope, not a guessed datastore count.
	// Only actual authentication/authorization status establishes denial.
	denied := 0
	if status, ok := pbs.HTTPStatus(discoveryErr); ok && (status == 401 || status == 403) {
		denied = 1
	}
	observation, err := buildPBSProtectionProviderObservation(instanceName, 1, 0, 1, denied, false, m.pbsVerificationExpected(instanceName), time.Now().UTC())
	if err != nil {
		return true, err
	}
	m.ingestProtectionProviderObservationsAsync([]recovery.ProtectionProviderObservation{observation})
	return true, nil
}

func (m *Monitor) pbsVerificationExpected(instanceName string) bool {
	if m == nil {
		return true
	}
	config.Mu.RLock()
	defer config.Mu.RUnlock()
	if m.config == nil {
		return true
	}
	for _, cfg := range m.config.PBSInstances {
		if cfg.Name == instanceName {
			return cfg.BackupVerificationExpected()
		}
	}
	return true
}

const pbsNodeMetricsFamily = "pbs"

func pbsNodeMetricHistoryKey(serviceID string) string {
	return pbsNodeMetricsFamily + ":" + serviceID
}

// recordPBSNodeHistory keeps the existing Backups drawer history target
// (agent:<PBS source ID>) while keeping alert samples in their own family.
// A host agent can use the same bare identifier: the chart's compatibility
// series then cannot prove that a sample came from the PBS API. A failed or
// incomplete node-status response must never produce an apparent zero sample.
func (m *Monitor) recordPBSNodeHistory(serviceID string, status *pbs.NodeStatus, observedAt time.Time) {
	serviceID = strings.TrimSpace(serviceID)
	if m == nil || status == nil || serviceID == "" || status.Memory.Total <= 0 ||
		status.Memory.Used < 0 || status.CPU < 0 || math.IsNaN(status.CPU) || math.IsInf(status.CPU, 0) {
		return
	}

	cpuPercent := status.CPU
	if cpuPercent <= 1 {
		cpuPercent *= 100
	}
	memoryPercent := float64(status.Memory.Used) / float64(status.Memory.Total) * 100
	if m.metricsHistory != nil {
		for _, key := range [2]string{"agent:" + serviceID, pbsNodeMetricHistoryKey(serviceID)} {
			m.metricsHistory.AddGuestMetric(key, "cpu", cpuPercent, observedAt)
			m.metricsHistory.AddGuestMetric(key, "memory", memoryPercent, observedAt)
		}
	}
	if m.metricsStore != nil {
		m.metricsStore.WriteBatchBounded([]metrics.WriteMetric{
			{ResourceType: "agent", ResourceID: serviceID, MetricType: "cpu", Value: cpuPercent, Timestamp: observedAt, Tier: metrics.TierRaw},
			{ResourceType: "agent", ResourceID: serviceID, MetricType: "memory", Value: memoryPercent, Timestamp: observedAt, Tier: metrics.TierRaw},
			{ResourceType: pbsNodeMetricsFamily, ResourceID: serviceID, MetricType: "cpu", Value: cpuPercent, Timestamp: observedAt, Tier: metrics.TierRaw},
			{ResourceType: pbsNodeMetricsFamily, ResourceID: serviceID, MetricType: "memory", Value: memoryPercent, Timestamp: observedAt, Tier: metrics.TierRaw},
		})
	}
}

// publishPBSConnectionOutcome projects the final connectivity result into every
// legacy PBS health consumer. Inventory collection may be partial, but the
// connection map, dashboard resource, and legacy alert evaluator must all use
// the same poll error that is recorded in the scheduler ledger.
func (m *Monitor) publishPBSConnectionOutcome(instance models.PBSInstance, pollErr error) {
	// A poll that failed before reading jobs knows nothing new about them;
	// keep the last results so a failed job is still carried when PBS returns.
	if pollErr != nil && len(instance.JobHealthEvidence) == 0 {
		instance.JobHealthEvidence = m.state.PBSJobHealthEvidence(instance.ID)
	}
	connected := pollErr == nil
	if connected {
		instance.Status = "online"
		instance.ConnectionHealth = "healthy"
	} else {
		instance.Status = "offline"
		instance.ConnectionHealth = "error"
	}

	m.setProviderConnectionHealth(InstanceTypePBS, instance.Name, connected)
	stored := instance
	if !connected {
		stored = m.keepLastPBSReading(instance)
	}
	m.state.UpdatePBSInstance(stored)
	log.Info().
		Str("instance", instance.Name).
		Str("id", instance.ID).
		Bool("connected", connected).
		Int("datastores", len(stored.Datastores)).
		Msg("PBS instance updated in state")

	if m.alertManager != nil {
		m.ensurePBSInstancePublishedForAlerts(instance)
		m.alertManager.CheckPBS(instance)
	}
}

// lastPBSDatastores returns the last known datastores for a poll that could not
// list them. Their figures keep the time they were read at, and a datastore
// that was fine then is now in an unknown state. One that had a problem keeps
// it: nothing has shown that the problem is over.
func (m *Monitor) lastPBSDatastores(instanceID string) []models.PBSDatastore {
	previous, _ := m.state.PBSInstanceByID(instanceID)
	for i := range previous.Datastores {
		ds := &previous.Datastores[i]
		if ds.LastSeen.IsZero() {
			ds.LastSeen = previous.LastSeen
		}
		if strings.EqualFold(ds.Status, "available") {
			ds.Status = "unknown"
		}
	}
	return previous.Datastores
}

// keepLastPBSReading carries the last datastores, version and reading time into
// a failed poll. A server that does not answer has not lost its datastores, and
// moving LastSeen forward would present the old figures as current.
func (m *Monitor) keepLastPBSReading(instance models.PBSInstance) models.PBSInstance {
	previous, ok := m.state.PBSInstanceByID(instance.ID)
	if !ok {
		return instance
	}
	instance.LastSeen = previous.LastSeen
	if len(instance.Datastores) == 0 {
		instance.Datastores = m.lastPBSDatastores(instance.ID)
	}
	if instance.Version == "" || instance.Version == "unknown" {
		instance.Version = previous.Version
	}
	return instance
}

// replacePMGClient installs or clears a PMG client under the monitor lock so
// startup initialization and reconnect recovery never race with polling reads.
func (m *Monitor) replacePMGClient(instance string, client *pmg.Client) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pmgClients == nil {
		m.pmgClients = make(map[string]*pmg.Client)
	}
	if client == nil {
		delete(m.pmgClients, instance)
	} else {
		m.pmgClients[instance] = client
	}
}

// publishPMGStartupFailure records a PMG client construction failure across
// scheduler health, staleness, connection health, state, and offline alerting,
// matching PBS startup failure projection without auto-removing the gateway.
func (m *Monitor) publishPMGStartupFailure(pmgInst config.PMGInstance, monErr error) {
	m.mu.Lock()
	if m.pollStatusMap == nil {
		m.pollStatusMap = make(map[string]*pollStatus)
	}
	m.mu.Unlock()
	m.recordTaskResult(InstanceTypePMG, pmgInst.Name, monErr)
	if m.stalenessTracker != nil {
		m.stalenessTracker.UpdateError(InstanceTypePMG, pmgInst.Name)
	}
	now := time.Now()
	offline := models.PMGInstance{
		ID:               PMGMonitorResourceID(pmgInst.Name),
		Name:             pmgInst.Name,
		Host:             pmgInst.Host,
		GuestURL:         pmgInst.GuestURL,
		Status:           "offline",
		ConnectionHealth: "unhealthy",
		LastSeen:         now,
		LastUpdated:      now,
	}
	m.setProviderConnectionHealth(InstanceTypePMG, pmgInst.Name, false)
	if m.state != nil {
		m.state.UpdatePMGInstance(m.keepLastPMGReading(offline))
	}
	if m.alertManager != nil {
		m.ensurePublishedForAlerts(offline.ID)
		m.alertManager.CheckPMGWithNodeQueueObservations(offline, nil)
	}
}

// keepLastPMGReading carries the last figures and their time into a failed
// poll, as keepLastPBSReading does. The gateway reads as offline, and its
// figures as old instead of missing or zero.
func (m *Monitor) keepLastPMGReading(instance models.PMGInstance) models.PMGInstance {
	previous, ok := m.state.PMGInstanceByID(instance.ID)
	if !ok {
		return instance
	}
	previous.Name, previous.Host, previous.GuestURL = instance.Name, instance.Host, instance.GuestURL
	previous.Status, previous.ConnectionHealth = instance.Status, instance.ConnectionHealth
	return previous
}

// pmgMailCountHours is how many full hours /statistics/mailcount covers when
// asked without a start or end time.
const pmgMailCountHours = 24

// pmgPollClient is the existing read-only PMG collection boundary.
type pmgPollClient interface {
	GetVersion(context.Context) (*pmg.VersionInfo, error)
	GetClusterStatus(context.Context, bool) ([]pmg.ClusterStatusEntry, error)
	GetQueueStatus(context.Context, string) (*pmg.QueueStatusEntry, error)
	ListBackups(context.Context, string) ([]pmg.BackupEntry, error)
	GetMailStatistics(context.Context, string) (*pmg.MailStatistics, error)
	GetMailCount(context.Context, int) ([]pmg.MailCountEntry, error)
	GetSpamScores(context.Context) ([]pmg.SpamScore, error)
	GetQuarantineStatus(context.Context, string) (*pmg.QuarantineStatus, error)
	ListRelayDomains(context.Context) ([]pmg.RelayDomainEntry, error)
	GetDomainStatistics(context.Context, int64, int64) ([]pmg.DomainStatisticsEntry, error)
}

var _ pmgPollClient = (*pmg.Client)(nil)

// A PMG caller can own its diagnostic output without replacing the process
// logger that alert persistence and other background workers still use. Keep
// ordinary process logging for callers that have not supplied a context logger.
func pmgPollLogger(ctx context.Context) *zerolog.Logger {
	logger := log.Ctx(ctx)
	if logger.GetLevel() == zerolog.Disabled {
		return &log.Logger
	}
	return logger
}

// maxPMGReadErrorsPerOperation bounds how many failures of one read a single
// poll keeps. Queue and backup reads run once per cluster member, and the
// gateway decides how many members it lists, so the collected error must not
// grow with that list.
const maxPMGReadErrorsPerOperation = 5

// errPMGReadErrorsOmitted stands in for the failures of one read beyond
// maxPMGReadErrorsPerOperation.
var errPMGReadErrorsOmitted = stderrors.New("further failures of this read are not listed")

// pollPMGInstance polls a single Proxmox Mail Gateway instance
func (m *Monitor) pollPMGInstance(ctx context.Context, instanceName string, client pmgPollClient) {
	logger := pmgPollLogger(ctx)
	start := time.Now()
	debugEnabled := logging.IsLevelEnabled(zerolog.DebugLevel)
	// pollErr is a connection, version or whole-poll failure and drives
	// scheduler backoff. readErr collects downstream reads that failed after
	// the connection succeeded; see recordTaskOutcome.
	var pollErr, readErr error
	skipped := false
	if m.pollMetrics != nil {
		m.pollMetrics.IncInFlight("pmg")
		// Keep the poll visible until scheduler and freshness accounting finish.
		defer m.pollMetrics.DecInFlight("pmg")
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			skipped = false
			pollErr = fmt.Errorf("panic while polling PMG instance %q: %v", instanceName, recovered)
			log.Error().
				Str("goroutine", fmt.Sprintf("pollPMGInstance-%s", instanceName)).
				Interface("panic", recovered).
				Stack().
				Msg("Recovered from panic in monitoring goroutine")
		}
		if skipped {
			return
		}
		m.recordTaskOutcome(InstanceTypePMG, instanceName, pollErr, readErr)
		if m.stalenessTracker != nil {
			if pollErr == nil {
				m.stalenessTracker.UpdateSuccess(InstanceTypePMG, instanceName, nil)
			} else {
				m.stalenessTracker.UpdateError(InstanceTypePMG, instanceName)
			}
		}
		if m.pollMetrics != nil {
			m.pollMetrics.RecordResult(PollResult{
				InstanceName: instanceName,
				InstanceType: "pmg",
				Success:      pollErr == nil,
				Partial:      pollErr == nil && readErr != nil,
				Error:        pollErr,
				StartTime:    start,
				EndTime:      time.Now(),
			})
		}
	}()

	select {
	case <-ctx.Done():
		pollErr = ctx.Err()
		if debugEnabled {
			logger.Debug().Str("instance", instanceName).Msg("PMG polling cancelled by context")
		}
		return
	default:
	}

	if debugEnabled {
		logger.Debug().Str("instance", instanceName).Msg("polling PMG instance")
	}

	// Each poll uses one saved scope snapshot. A later edit/pause applies to
	// the next poll and does not revoke requests already in flight.
	var instanceCfg *config.PMGInstance
	config.Mu.RLock()
	if m.config != nil {
		for _, cfg := range m.config.PMGInstances {
			if cfg.Name == instanceName {
				snapshot := cfg
				instanceCfg = &snapshot
				break
			}
		}
	}
	config.Mu.RUnlock()

	if instanceCfg == nil {
		logger.Error().Str("instance", instanceName).Msg("PMG instance config not found")
		pollErr = fmt.Errorf("pmg instance config not found for %s", instanceName)
		return
	}
	if instanceCfg.Disabled {
		skipped = true
		if debugEnabled {
			logger.Debug().Str("instance", instanceName).Msg("Skipping PMG poll: instance is paused")
		}
		return
	}

	now := time.Now()
	pmgInst := models.PMGInstance{
		ID:               PMGMonitorResourceID(instanceName),
		Name:             instanceName,
		Host:             instanceCfg.Host,
		GuestURL:         instanceCfg.GuestURL,
		Status:           "offline",
		ConnectionHealth: "unhealthy",
		LastSeen:         now,
		LastUpdated:      now,
	}

	version, err := client.GetVersion(ctx)
	if err != nil {
		monErr := errors.WrapConnectionError("pmg_get_version", instanceName, err)
		pollErr = monErr
		logger.Error().Err(monErr).Str("instance", instanceName).Msg("failed to connect to PMG instance")
		m.setProviderConnectionHealth(InstanceTypePMG, instanceName, false)
		m.state.UpdatePMGInstance(m.keepLastPMGReading(pmgInst))

		// Check PMG offline status against alert thresholds
		if m.alertManager != nil {
			m.ensurePublishedForAlerts(pmgInst.ID)
			m.alertManager.CheckPMGWithNodeQueueObservations(pmgInst, nil)
		}

		if errors.IsAuthError(err) {
			m.recordAuthFailure(instanceName, "pmg")
		}
		return
	}

	pmgInst.Status = "online"
	pmgInst.ConnectionHealth = "healthy"
	if version != nil {
		pmgInst.Version = strings.TrimSpace(version.Version)
	}
	m.setProviderConnectionHealth(InstanceTypePMG, instanceName, true)
	m.resetAuthFailures(instanceName, "pmg")

	// A successful version read establishes connection health, not complete
	// downstream collection. Preserve missing readings and report failed reads
	// without backing off the readings that succeeded. The gateway chooses how
	// many members it lists, so each read keeps only its first failures.
	readErrorCounts := make(map[string]int)
	recordReadError := func(operation string, err error) {
		if err == nil {
			return
		}
		readErrorCounts[operation]++
		switch count := readErrorCounts[operation]; {
		case count <= maxPMGReadErrorsPerOperation:
			readErr = stderrors.Join(readErr, errors.WrapAPIError(operation, instanceName, err, 0))
		case count == maxPMGReadErrorsPerOperation+1:
			readErr = stderrors.Join(readErr, errors.WrapAPIError(operation, instanceName, errPMGReadErrorsOmitted, 0))
		}
	}

	cluster, clusterErr := client.GetClusterStatus(ctx, true)
	recordReadError("pmg_cluster_status", clusterErr)
	if clusterErr != nil {
		if debugEnabled {
			logger.Debug().Err(clusterErr).Str("instance", instanceName).Msg("failed to retrieve PMG cluster status")
		}
	}

	backupNodes := make(map[string]struct{})
	var nodeQueueObservations map[string]alerts.PMGNodeQueueObservation

	if len(cluster) > 0 {
		nodes := make([]models.PMGNodeStatus, 0, len(cluster))
		// The gateway fetches each member's queues from that member. One that
		// does not respond must leave time for the others and for the
		// gateway's own statistics.
		queues := make([]*pmg.QueueStatusEntry, len(cluster))
		queueErrs := make([]error, len(cluster))
		if instanceCfg.MonitorQueues {
			readbudget.Each(ctx, len(cluster), func(ctx context.Context, i int) {
				queues[i], queueErrs[i] = client.GetQueueStatus(ctx, cluster[i].Name)
			})
		}
		for i, entry := range cluster {
			node := models.PMGNodeStatus{
				Name:   entry.Name,
				Status: entry.Status(),
				Role:   entry.Type,
				Uptime: entry.Uptime.Int64(),
			}
			if len(entry.LoadAvg) > 0 {
				node.LoadAvg = fmt.Sprintf("%.2f", entry.LoadAvg[0].Float64())
			}

			backupNodes[entry.Name] = struct{}{}

			if instanceCfg.MonitorQueues {
				if queueData, qErr := queues[i], queueErrs[i]; qErr != nil {
					recordReadError("pmg_queue_status", qErr)
					if debugEnabled {
						logger.Debug().Err(qErr).
							Str("instance", instanceName).
							Str("node", entry.Name).
							Msg("Failed to fetch PMG queue status")
					}
				} else if queueData != nil {
					total := queueData.Active.Int64() + queueData.Deferred.Int64() + queueData.Hold.Int64() + queueData.Incoming.Int64()
					node.QueueStatus = &models.PMGQueueStatus{
						Active:    queueData.Active.Int(),
						Deferred:  queueData.Deferred.Int(),
						Hold:      queueData.Hold.Int(),
						Incoming:  queueData.Incoming.Int(),
						Total:     int(total),
						OldestAge: queueData.OldestAge.Int64(),
						UpdatedAt: time.Now(),
					}
					// Keep completeness and age bounds with this poll, not
					// in the published model where a later read could reuse them.
					if m.alertManager != nil {
						if nodeQueueObservations == nil {
							nodeQueueObservations = make(map[string]alerts.PMGNodeQueueObservation, len(cluster))
						}
						subtotal, totalObserved, deferredObserved, holdObserved := queueData.CountObservations()
						upper, bounded := queueData.OldestAgeUpperMinutes()
						nodeQueueObservations[entry.Name] = alerts.PMGNodeQueueObservation{
							TotalLowerBound: int(subtotal),
							TotalObserved:   totalObserved, DeferredObserved: deferredObserved, HoldObserved: holdObserved,
							AgeUpperMinutes: upper, AgeBounded: bounded,
						}
					}
				}
			}

			nodes = append(nodes, node)
		}
		pmgInst.Nodes = nodes
	}

	// Fall back to the connection name only when PMG answered with no cluster
	// entries. After a failed cluster read the name is a display label, not a
	// node: requesting backups with it fails with a misleading hostname-lookup
	// error on PMG (#2960) and cannot return backups.
	if len(backupNodes) == 0 && clusterErr == nil {
		trimmed := strings.TrimSpace(instanceName)
		if trimmed != "" {
			backupNodes[trimmed] = struct{}{}
		}
	}

	pmgBackups := make([]models.PMGBackup, 0)
	seenBackupIDs := make(map[string]struct{})
	readBackupNodes := make(map[string]struct{}, len(backupNodes))

	backupNodeNames := slices.Collect(maps.Keys(backupNodes))
	backupLists := make([][]pmg.BackupEntry, len(backupNodeNames))
	backupErrs := make([]error, len(backupNodeNames))
	readbudget.Each(ctx, len(backupNodeNames), func(ctx context.Context, i int) {
		if backupErrs[i] = ctx.Err(); backupErrs[i] == nil {
			backupLists[i], backupErrs[i] = client.ListBackups(ctx, backupNodeNames[i])
		}
	})
	for i, nodeName := range backupNodeNames {
		backups, backupErr := backupLists[i], backupErrs[i]
		if backupErr != nil {
			recordReadError("pmg_backups", backupErr)
			if debugEnabled {
				logger.Debug().Err(backupErr).
					Str("instance", instanceName).
					Str("node", nodeName).
					Msg("Failed to list PMG configuration backups")
			}
			continue
		}
		readBackupNodes[nodeName] = struct{}{}

		for _, b := range backups {
			timestamp := b.Timestamp.Int64()
			backupTime := time.Unix(timestamp, 0)
			backupID := fmt.Sprintf("pmg-%s-%s-%d", instanceName, nodeName, timestamp)
			if _, exists := seenBackupIDs[backupID]; exists {
				continue
			}
			seenBackupIDs[backupID] = struct{}{}
			pmgBackups = append(pmgBackups, models.PMGBackup{
				ID:         backupID,
				Instance:   instanceName,
				Node:       nodeName,
				Filename:   b.Filename,
				BackupTime: backupTime,
				Size:       b.Size.Int64(),
			})
		}
	}

	// Only a node whose backup list was read is authoritative this cycle. A
	// failed cluster read, a failed per-node read or a cancelled poll observed
	// nothing, so those nodes keep their last-known backups instead of being
	// published as having none; the failed read is already in readErr.
	if clusterErr != nil || len(readBackupNodes) < len(backupNodes) {
		var preservedBackupNodes []string
		pmgBackups, preservedBackupNodes = preserveUnreadPMGNodeBackups(
			instanceName, m.state.GetPMGBackupsForInstance(instanceName), pmgBackups,
			clusterErr != nil, backupNodes, readBackupNodes)
		if len(preservedBackupNodes) > 0 {
			logger.Warn().
				Str("instance", instanceName).
				Strs("nodes", preservedBackupNodes).
				Bool("clusterReadFailed", clusterErr != nil).
				Msg("PMG backup list unavailable for some nodes; keeping their previous backups")
		}
	}

	if debugEnabled {
		logger.Debug().
			Str("instance", instanceName).
			Int("backupCount", len(pmgBackups)).
			Msg("PMG backups polled")
	}

	if instanceCfg.MailStatsEnabled() {
		if stats, err := client.GetMailStatistics(ctx, ""); err != nil {
			recordReadError("pmg_mail_statistics", err)
			logger.Warn().Err(err).Str("instance", instanceName).Msg("failed to fetch PMG mail statistics")
		} else if stats != nil {
			pmgInst.MailStats = &models.PMGMailStats{
				Timeframe:            "day",
				CountTotal:           stats.Count.Float64(),
				CountIn:              stats.CountIn.Float64(),
				CountOut:             stats.CountOut.Float64(),
				SpamIn:               stats.SpamIn.Float64(),
				SpamOut:              stats.SpamOut.Float64(),
				VirusIn:              stats.VirusIn.Float64(),
				VirusOut:             stats.VirusOut.Float64(),
				BouncesIn:            stats.BouncesIn.Float64(),
				BouncesOut:           stats.BouncesOut.Float64(),
				BytesIn:              stats.BytesIn.Float64(),
				BytesOut:             stats.BytesOut.Float64(),
				GreylistCount:        stats.GreylistCount.Float64(),
				JunkIn:               stats.JunkIn.Float64(),
				AverageProcessTimeMs: safeFloat(stats.AvgProcessSec.Float64() * 1000),
				RBLRejects:           stats.RBLRejects.Float64(),
				PregreetRejects:      stats.Pregreet.Float64(),
				UpdatedAt:            time.Now(),
			}
		}

		// timespan is the width of one bucket; the window defaults to the last
		// 24 full hours.
		if counts, err := client.GetMailCount(ctx, 3600); err != nil {
			recordReadError("pmg_mail_count", err)
			if debugEnabled {
				logger.Debug().Err(err).Str("instance", instanceName).Msg("failed to fetch PMG mail count data")
			}
		} else if len(counts) > 0 {
			points := make([]models.PMGMailCountPoint, 0, len(counts))
			for _, entry := range counts {
				// PMG closes the series with an always-empty bucket for the
				// hour in progress. It is not a reading of zero mail.
				if entry.Index.Int() >= pmgMailCountHours {
					continue
				}
				ts := time.Unix(entry.Time.Int64(), 0)
				points = append(points, models.PMGMailCountPoint{
					Timestamp:   ts,
					Count:       entry.Count.Float64(),
					CountIn:     entry.CountIn.Float64(),
					CountOut:    entry.CountOut.Float64(),
					SpamIn:      entry.SpamIn.Float64(),
					SpamOut:     entry.SpamOut.Float64(),
					VirusIn:     entry.VirusIn.Float64(),
					VirusOut:    entry.VirusOut.Float64(),
					RBLRejects:  entry.RBLRejects.Float64(),
					Pregreet:    entry.PregreetReject.Float64(),
					BouncesIn:   entry.BouncesIn.Float64(),
					BouncesOut:  entry.BouncesOut.Float64(),
					Greylist:    entry.GreylistCount.Float64(),
					Index:       entry.Index.Int(),
					Timeframe:   "hour",
					WindowStart: ts,
				})
			}
			pmgInst.MailCount = points
		}

		if scores, err := client.GetSpamScores(ctx); err != nil {
			recordReadError("pmg_spam_scores", err)
			if debugEnabled {
				logger.Debug().Err(err).Str("instance", instanceName).Msg("failed to fetch PMG spam score distribution")
			}
		} else if len(scores) > 0 {
			buckets := make([]models.PMGSpamBucket, 0, len(scores))
			for _, bucket := range scores {
				buckets = append(buckets, models.PMGSpamBucket{
					Score: string(bucket.Level),
					Count: float64(bucket.Count.Int()),
				})
			}
			pmgInst.SpamDistribution = buckets
		}

	}

	if instanceCfg.MonitorQuarantine {
		spamStatus, spamErr := client.GetQuarantineStatus(ctx, "spam")
		virusStatus, virusErr := client.GetQuarantineStatus(ctx, "virus")
		recordReadError("pmg_spam_quarantine", spamErr)
		recordReadError("pmg_virus_quarantine", virusErr)
		// Totals and growth require both categories. Never publish a failed
		// category as zero or clear its alert using a partial observation.
		if spamErr == nil && virusErr == nil && spamStatus != nil && virusStatus != nil {
			pmgInst.Quarantine = &models.PMGQuarantineTotals{
				Spam: int(spamStatus.Count.Int64()), Virus: int(virusStatus.Count.Int64()),
			}
		}
	}

	if instanceCfg.MonitorDomainStats {
		if domains, err := client.ListRelayDomains(ctx); err != nil {
			recordReadError("pmg_relay_domains", err)
			if debugEnabled {
				logger.Debug().Err(err).Str("instance", instanceName).Msg("failed to fetch PMG relay domains")
			}
		} else if len(domains) > 0 {
			relayDomains := make([]models.PMGRelayDomain, 0, len(domains))
			for _, domain := range domains {
				relayDomains = append(relayDomains, models.PMGRelayDomain{
					Domain:  strings.TrimSpace(domain.Domain),
					Comment: strings.TrimSpace(domain.Comment),
				})
			}
			pmgInst.RelayDomains = relayDomains
		}

		end := time.Now()
		start := end.Add(-24 * time.Hour)
		if stats, err := client.GetDomainStatistics(ctx, start.Unix(), end.Unix()); err != nil {
			recordReadError("pmg_domain_statistics", err)
			if debugEnabled {
				logger.Debug().Err(err).Str("instance", instanceName).Msg("failed to fetch PMG domain statistics")
			}
		} else if len(stats) > 0 {
			domainStats := make([]models.PMGDomainStat, 0, len(stats))
			for _, entry := range stats {
				d := strings.TrimSpace(entry.Domain)
				if d == "" {
					continue
				}
				domainStats = append(domainStats, models.PMGDomainStat{
					Domain:     d,
					MailCount:  entry.CountIn.Float64() + entry.CountOut.Float64(),
					SpamCount:  entry.SpamIn.Float64() + entry.SpamOut.Float64(),
					VirusCount: entry.VirusIn.Float64() + entry.VirusOut.Float64(),
					Bytes:      entry.BytesIn.Float64() + entry.BytesOut.Float64(),
				})
			}
			pmgInst.DomainStats = domainStats
			pmgInst.DomainStatsAsOf = end
		}
	}

	// Reads cut short by the poll's own deadline or cancellation are a
	// whole-poll failure, not one broken endpoint, and keep their backoff.
	if ctxErr := ctx.Err(); ctxErr != nil && readErr != nil {
		pollErr = stderrors.Join(ctxErr, readErr)
	}

	m.state.UpdatePMGBackups(instanceName, pmgBackups)
	m.state.UpdatePMGInstance(pmgInst)
	logger.Info().
		Str("instance", instanceName).
		Str("status", pmgInst.Status).
		Int("nodes", len(pmgInst.Nodes)).
		Msg("PMG instance updated in state")

	// Check PMG metrics against alert thresholds
	if m.alertManager != nil {
		m.ensurePublishedForAlerts(pmgInst.ID)
		m.alertManager.CheckPMGWithNodeQueueObservations(pmgInst, nodeQueueObservations)
	}
}

// preserveUnreadPMGNodeBackups carries forward previous backups for nodes
// whose backup list was not read this cycle, mirroring
// preserveFailedStorageBackups for PVE storages. When the cluster read failed
// no node was enumerated, so every previous node is unread. When the cluster
// read succeeded, a node it no longer lists is gone and its backups drop.
func preserveUnreadPMGNodeBackups(instanceName string, previous, current []models.PMGBackup, clusterUnread bool, enumeratedNodes, readNodes map[string]struct{}) ([]models.PMGBackup, []string) {
	existing := make(map[string]struct{}, len(current))
	for _, backup := range current {
		existing[backup.ID] = struct{}{}
	}

	preserved := make(map[string]struct{})
	for _, backup := range previous {
		if backup.Instance != instanceName {
			continue
		}
		if _, read := readNodes[backup.Node]; read {
			continue
		}
		if _, enumerated := enumeratedNodes[backup.Node]; !enumerated && !clusterUnread {
			continue
		}
		if _, duplicate := existing[backup.ID]; duplicate {
			continue
		}
		current = append(current, backup)
		existing[backup.ID] = struct{}{}
		preserved[backup.Node] = struct{}{}
	}

	if len(preserved) == 0 {
		return current, nil
	}
	nodes := make([]string, 0, len(preserved))
	for node := range preserved {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)
	return current, nodes
}

// GetState returns the current state
