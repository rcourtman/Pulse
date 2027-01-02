package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	recoverymanager "github.com/rcourtman/pulse-go-rewrite/internal/recovery/manager"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

// AlertManagerToolAdapter adapts alerts.Manager to AlertProvider interface
type AlertManagerToolAdapter struct {
	manager AlertManager
}

// AlertManager interface matches what alerts.Manager provides
type AlertManager interface {
	GetActiveAlerts() []alerts.Alert
	GetRecentlyResolved() []models.ResolvedAlert
}

// NewAlertManagerToolAdapter creates a new adapter for alert manager
func NewAlertManagerToolAdapter(manager AlertManager) *AlertManagerToolAdapter {
	if manager == nil {
		return nil
	}
	return &AlertManagerToolAdapter{manager: manager}
}

// GetActiveAlerts implements AlertProvider
func (a *AlertManagerToolAdapter) GetActiveAlerts() []ActiveAlert {
	if a.manager == nil {
		return nil
	}

	activeAlerts := a.manager.GetActiveAlerts()
	result := make([]ActiveAlert, 0, len(activeAlerts))

	for _, alert := range activeAlerts {
		result = append(result, ActiveAlert{
			ID:           alert.ID,
			ResourceID:   alert.ResourceID,
			ResourceName: alert.ResourceName,
			Type:         alert.Type,
			Severity:     string(alert.Level),
			Value:        alert.Value,
			Threshold:    alert.Threshold,
			StartTime:    alert.StartTime,
			Message:      alert.Message,
		})
	}

	return result
}

// GetRecentlyResolved implements AlertProvider
func (a *AlertManagerToolAdapter) GetRecentlyResolved(minutes int) []models.ResolvedAlert {
	if a.manager == nil {
		return nil
	}
	return a.manager.GetRecentlyResolved()
}

// GuestConfigSource provides guest configuration data with context.
type GuestConfigSource interface {
	GetGuestConfig(ctx context.Context, guestType, instance, node string, vmID int) (map[string]interface{}, error)
}

// GuestConfigToolAdapter adapts monitoring config access to GuestConfigProvider interface.
type GuestConfigToolAdapter struct {
	source  GuestConfigSource
	timeout time.Duration
}

// NewGuestConfigToolAdapter creates a new adapter for guest config data.
func NewGuestConfigToolAdapter(source GuestConfigSource) *GuestConfigToolAdapter {
	if source == nil {
		return nil
	}
	return &GuestConfigToolAdapter{
		source:  source,
		timeout: 5 * time.Second,
	}
}

// GetGuestConfig implements GuestConfigProvider.
func (a *GuestConfigToolAdapter) GetGuestConfig(guestType, instance, node string, vmID int) (map[string]interface{}, error) {
	if a == nil || a.source == nil {
		return nil, fmt.Errorf("guest config source not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.timeout)
	defer cancel()
	return a.source.GetGuestConfig(ctx, guestType, instance, node, vmID)
}

// BackupToolAdapter adapts backup data sources to BackupProvider interface.
// Uses functional getters so callers can wire ReadState or StateSnapshot sources.
type BackupToolAdapter struct {
	getBackups      func() models.Backups
	getPBSInstances func() []models.PBSInstance
}

// NewBackupToolAdapter creates a new adapter for backup data.
// Both getters must be non-nil; returns nil if either is nil.
func NewBackupToolAdapter(getBackups func() models.Backups, getPBSInstances func() []models.PBSInstance) *BackupToolAdapter {
	if getBackups == nil || getPBSInstances == nil {
		return nil
	}
	return &BackupToolAdapter{getBackups: getBackups, getPBSInstances: getPBSInstances}
}

// GetBackups implements BackupProvider
func (a *BackupToolAdapter) GetBackups() models.Backups {
	if a.getBackups == nil {
		return models.Backups{}
	}
	return a.getBackups()
}

// GetPBSInstances implements BackupProvider
func (a *BackupToolAdapter) GetPBSInstances() []models.PBSInstance {
	if a.getPBSInstances == nil {
		return nil
	}
	return a.getPBSInstances()
}

// ReplicationToolAdapter adapts replication data sources to ReplicationProvider.
// Uses a functional getter so callers can wire ReadState or StateSnapshot sources.
type ReplicationToolAdapter struct {
	getJobs func() []models.ReplicationJob
}

// NewReplicationToolAdapter creates a new adapter for replication data.
func NewReplicationToolAdapter(getJobs func() []models.ReplicationJob) *ReplicationToolAdapter {
	if getJobs == nil {
		return nil
	}
	return &ReplicationToolAdapter{getJobs: getJobs}
}

// GetReplicationJobs implements ReplicationProvider.
func (a *ReplicationToolAdapter) GetReplicationJobs() []models.ReplicationJob {
	if a.getJobs == nil {
		return nil
	}
	return a.getJobs()
}

// ConnectionHealthToolAdapter adapts connection health data sources to ConnectionHealthProvider.
// Uses a functional getter so callers can wire ReadState or StateSnapshot sources.
type ConnectionHealthToolAdapter struct {
	getHealth func() map[string]bool
}

// NewConnectionHealthToolAdapter creates a new adapter for connection health data.
func NewConnectionHealthToolAdapter(getHealth func() map[string]bool) *ConnectionHealthToolAdapter {
	if getHealth == nil {
		return nil
	}
	return &ConnectionHealthToolAdapter{getHealth: getHealth}
}

// GetConnectionHealth implements ConnectionHealthProvider.
func (a *ConnectionHealthToolAdapter) GetConnectionHealth() map[string]bool {
	if a.getHealth == nil {
		return nil
	}
	return a.getHealth()
}

// RecoveryPointsToolAdapter provides Assistant tools access to persisted recovery points.
// It is org-scoped to avoid leaking cross-tenant data.
type RecoveryPointsToolAdapter struct {
	manager *recoverymanager.Manager
	orgID   string
	timeout time.Duration
}

func NewRecoveryPointsToolAdapter(manager *recoverymanager.Manager, orgID string) *RecoveryPointsToolAdapter {
	if manager == nil {
		return nil
	}
	if orgID == "" {
		orgID = "default"
	}
	return &RecoveryPointsToolAdapter{
		manager: manager,
		orgID:   orgID,
		timeout: 5 * time.Second,
	}
}

func (a *RecoveryPointsToolAdapter) ListPoints(ctx context.Context, opts recovery.ListPointsOptions) ([]recovery.RecoveryPoint, int, error) {
	if a == nil || a.manager == nil {
		return nil, 0, fmt.Errorf("recovery points provider not available")
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()

	return a.manager.ListPointsForOrg(ctx, a.orgID, opts)
}

// DiskHealthToolAdapter adapts unified read-state hosts to DiskHealthProvider.
type DiskHealthToolAdapter struct {
	readState unifiedresources.ReadState
}

// NewDiskHealthToolAdapter creates a new adapter for disk health data
func NewDiskHealthToolAdapter(readState unifiedresources.ReadState) *DiskHealthToolAdapter {
	if readState == nil {
		return nil
	}
	return &DiskHealthToolAdapter{readState: readState}
}

// GetHosts implements DiskHealthProvider
func (a *DiskHealthToolAdapter) GetHosts() []*unifiedresources.HostView {
	if a.readState == nil {
		return nil
	}
	return a.readState.Hosts()
}

// RawMetricPoint represents a single metric value at a point in time
type RawMetricPoint struct {
	Value     float64   `json:"value"`
	Timestamp time.Time `json:"timestamp"`
}

// MetricsSource provides access to historical metrics data
type MetricsSource interface {
	GetGuestMetrics(guestID string, metricType string, duration time.Duration) []RawMetricPoint
	GetNodeMetrics(nodeID string, metricType string, duration time.Duration) []RawMetricPoint
	GetAllGuestMetrics(guestID string, duration time.Duration) map[string][]RawMetricPoint
}

// MetricsHistoryToolAdapter adapts the metrics history to MetricsHistoryProvider interface
type MetricsHistoryToolAdapter struct {
	readState       unifiedresources.ReadState
	metricsSource   MetricsSource
	retainedMetrics *metrics.Store
}

// NewMetricsHistoryToolAdapter creates a new adapter for metrics history.
// readState is required for iterating VMs/Containers/Nodes in GetAllMetricsSummary.
func NewMetricsHistoryToolAdapter(metricsSource MetricsSource, readState unifiedresources.ReadState, retained ...*metrics.Store) *MetricsHistoryToolAdapter {
	if metricsSource == nil || readState == nil {
		return nil
	}
	var store *metrics.Store
	if len(retained) > 0 {
		store = retained[0]
	}
	return &MetricsHistoryToolAdapter{
		retainedMetrics: store,
		readState:       readState,
		metricsSource:   metricsSource,
	}
}

// GetResourceMetrics implements MetricsHistoryProvider
func (a *MetricsHistoryToolAdapter) GetResourceMetrics(resourceID string, period time.Duration) ([]MetricPoint, error) {
	if a.metricsSource == nil {
		return nil, nil
	}

	// Try guest metrics first (VMs and containers)
	allMetrics := a.metricsSource.GetAllGuestMetrics(resourceID, period)
	if len(allMetrics) == 0 {
		// Try node metrics
		cpuPoints := a.metricsSource.GetNodeMetrics(resourceID, "cpu", period)
		memPoints := a.metricsSource.GetNodeMetrics(resourceID, "memory", period)
		if len(cpuPoints) > 0 || len(memPoints) > 0 {
			allMetrics = map[string][]RawMetricPoint{
				"cpu":    cpuPoints,
				"memory": memPoints,
			}
		}
	}

	if len(allMetrics) == 0 {
		return nil, nil
	}

	// Merge metrics by timestamp
	return mergeMetricsByTimestamp(allMetrics), nil
}

// GetAllMetricsSummary implements MetricsHistoryProvider. Metrics are read by
// source ID, which is what they are recorded under. Results are keyed by
// canonical ID, because two clusters can use the same VMID.
func (a *MetricsHistoryToolAdapter) GetAllMetricsSummary(period time.Duration) (map[string]ResourceMetricsSummary, error) {
	if a.metricsSource == nil || a.readState == nil {
		return nil, nil
	}

	var vms, containers, nodes []summarySubject
	for _, vm := range a.readState.VMs() {
		vms = append(vms, summarySubject{vm.ID(), vm.SourceID(), vm.Name()})
	}
	for _, ct := range a.readState.Containers() {
		containers = append(containers, summarySubject{ct.ID(), ct.SourceID(), ct.Name()})
	}
	for _, node := range a.readState.Nodes() {
		nodes = append(nodes, summarySubject{node.ID(), node.SourceID(), node.Name()})
	}

	result := make(map[string]ResourceMetricsSummary)
	for _, family := range []struct {
		resourceType, storeType string
		subjects                []summarySubject
	}{
		{"vm", "vm", vms},
		{"system-container", "container", containers},
		{"node", "node", nodes},
	} {
		retained, err := a.retainedSummaryPoints(family.storeType, family.subjects, period)
		if err != nil {
			return nil, err
		}
		for _, subject := range family.subjects {
			if subject.sourceID == "" {
				continue
			}
			var summary *ResourceMetricsSummary
			if a.retainedMetrics != nil {
				summary = summarizeRetained(retained[subject.sourceID])
			} else {
				summary = a.summarizeInMemory(subject.sourceID, family.resourceType, period)
			}
			if summary == nil {
				continue
			}
			summary.ResourceID = subject.id
			summary.ResourceName = subject.name
			summary.ResourceType = family.resourceType
			result[subject.id] = *summary
		}
	}

	return result, nil
}

// summarySubject is one resource in a fleet summary.
type summarySubject struct {
	id, sourceID, name string
}

func (a *MetricsHistoryToolAdapter) retainedSummaryPoints(storeType string, subjects []summarySubject, period time.Duration) (map[string]map[string][]metrics.MetricPoint, error) {
	if a.retainedMetrics == nil {
		return nil, nil
	}
	ids := make([]string, 0, len(subjects))
	for _, subject := range subjects {
		if subject.sourceID != "" {
			ids = append(ids, subject.sourceID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	// The store averages each step, so a whole fleet's week stays small to
	// read. Each step keeps its peak.
	step := int64(300)
	if period > 24*time.Hour {
		step = 3600
	}
	end := time.Now()
	return a.retainedMetrics.QueryMetricTypesBatch(storeType, ids, []string{"cpu", "memory"}, end.Add(-period), end, step)
}

func summarizeRetained(series map[string][]metrics.MetricPoint) *ResourceMetricsSummary {
	averages := func(metric string) ([]RawMetricPoint, float64) {
		points := make([]RawMetricPoint, 0, len(series[metric]))
		peak := 0.0
		for _, point := range series[metric] {
			points = append(points, RawMetricPoint{Value: point.Value, Timestamp: point.Timestamp})
			peak = max(peak, point.Value, point.Max)
		}
		return points, peak
	}
	cpuPoints, cpuPeak := averages("cpu")
	memPoints, memPeak := averages("memory")
	summary := summarizePoints(cpuPoints, memPoints)
	if summary != nil {
		summary.MaxCPU, summary.MaxMemory = cpuPeak, memPeak
	}
	return summary
}

func (a *MetricsHistoryToolAdapter) summarizeInMemory(sourceID, resourceType string, period time.Duration) *ResourceMetricsSummary {
	read := a.metricsSource.GetGuestMetrics
	if resourceType == "node" {
		read = a.metricsSource.GetNodeMetrics
	}
	return summarizePoints(read(sourceID, "cpu", period), read(sourceID, "memory", period))
}

func summarizePoints(cpuPoints, memPoints []RawMetricPoint) *ResourceMetricsSummary {
	if len(cpuPoints) == 0 && len(memPoints) == 0 {
		return nil
	}
	summary := &ResourceMetricsSummary{Trend: "stable"}
	if len(cpuPoints) > 0 {
		summary.AvgCPU, summary.MaxCPU = computeStats(cpuPoints)
		summary.Trend = computeTrend(cpuPoints)
	}
	if len(memPoints) > 0 {
		summary.AvgMemory, summary.MaxMemory = computeStats(memPoints)
	}
	return summary
}

func mergeMetricsByTimestamp(allMetrics map[string][]RawMetricPoint) []MetricPoint {
	// Build a map of timestamp -> MetricPoint
	pointsByTime := make(map[int64]*MetricPoint)

	for metricType, points := range allMetrics {
		for _, p := range points {
			ts := p.Timestamp.Unix()
			if _, exists := pointsByTime[ts]; !exists {
				pointsByTime[ts] = &MetricPoint{Timestamp: p.Timestamp}
			}
			switch metricType {
			case "cpu":
				pointsByTime[ts].CPU = p.Value
			case "memory":
				pointsByTime[ts].Memory = p.Value
			case "disk":
				pointsByTime[ts].Disk = p.Value
			}
		}
	}

	// Convert to slice and sort by timestamp
	result := make([]MetricPoint, 0, len(pointsByTime))
	for _, p := range pointsByTime {
		result = append(result, *p)
	}

	sort.Slice(result, func(i, j int) bool { return result[i].Timestamp.Before(result[j].Timestamp) })

	return result
}

func computeStats(points []RawMetricPoint) (avg, max float64) {
	if len(points) == 0 {
		return 0, 0
	}

	var sum float64
	for _, p := range points {
		sum += p.Value
		if p.Value > max {
			max = p.Value
		}
	}
	avg = sum / float64(len(points))
	return avg, max
}

func computeTrend(points []RawMetricPoint) string {
	if len(points) < 2 {
		return "stable"
	}

	// Compare first quarter average to last quarter average
	quarter := len(points) / 4
	if quarter < 1 {
		quarter = 1
	}

	var firstSum, lastSum float64
	for i := 0; i < quarter; i++ {
		firstSum += points[i].Value
	}
	for i := len(points) - quarter; i < len(points); i++ {
		lastSum += points[i].Value
	}

	firstAvg := firstSum / float64(quarter)
	lastAvg := lastSum / float64(quarter)

	diff := lastAvg - firstAvg
	threshold := 5.0 // 5% change threshold

	if diff > threshold {
		return "growing"
	} else if diff < -threshold {
		return "declining"
	}
	return "stable"
}

// ========== Baseline Provider Adapter ==========

// BaselineSource provides access to baseline data
type BaselineSource interface {
	GetBaseline(resourceID, metric string) (mean, stddev float64, sampleCount int, ok bool)
	GetAllBaselines() map[string]map[string]BaselineData
}

// BaselineData represents baseline data from the source
type BaselineData struct {
	Mean        float64
	StdDev      float64
	SampleCount int
}

// BaselineToolAdapter adapts baseline.Store to BaselineProvider interface
type BaselineToolAdapter struct {
	source BaselineSource
}

// NewBaselineToolAdapter creates a new adapter for baseline data
func NewBaselineToolAdapter(source BaselineSource) *BaselineToolAdapter {
	if source == nil {
		return nil
	}
	return &BaselineToolAdapter{source: source}
}

// GetBaseline implements BaselineProvider
func (a *BaselineToolAdapter) GetBaseline(resourceID, metric string) *MetricBaseline {
	if a.source == nil {
		return nil
	}

	mean, stddev, _, ok := a.source.GetBaseline(resourceID, metric)
	if !ok {
		return nil
	}

	return &MetricBaseline{
		Mean:   mean,
		StdDev: stddev,
		Min:    mean - 2*stddev, // Approximate
		Max:    mean + 2*stddev, // Approximate
	}
}

// GetAllBaselines implements BaselineProvider
func (a *BaselineToolAdapter) GetAllBaselines() map[string]map[string]*MetricBaseline {
	if a.source == nil {
		return nil
	}

	sourceData := a.source.GetAllBaselines()
	if sourceData == nil {
		return nil
	}

	result := make(map[string]map[string]*MetricBaseline)
	for resourceID, metrics := range sourceData {
		result[resourceID] = make(map[string]*MetricBaseline)
		for metric, data := range metrics {
			result[resourceID][metric] = &MetricBaseline{
				Mean:   data.Mean,
				StdDev: data.StdDev,
				Min:    data.Mean - 2*data.StdDev,
				Max:    data.Mean + 2*data.StdDev,
			}
		}
	}

	return result
}

// ========== Pattern Provider Adapter ==========

// PatternSource provides access to pattern and prediction data
type PatternSource interface {
	GetPatterns() []PatternData
	GetPredictions() []PredictionData
}

// PatternData represents pattern data from the source
type PatternData struct {
	ResourceID  string
	PatternType string
	Description string
	Confidence  float64
	LastSeen    time.Time
}

// PredictionData represents prediction data from the source
type PredictionData struct {
	ResourceID     string
	IssueType      string
	PredictedTime  time.Time
	Confidence     float64
	Recommendation string
}

// PatternToolAdapter adapts patterns.Detector to PatternProvider interface
type PatternToolAdapter struct {
	source    PatternSource
	readState unifiedresources.ReadState
}

// NewPatternToolAdapter creates a new adapter for pattern data.
// readState is optional: when provided, resource name lookups resolve via
// ReadState views; when nil, raw resource IDs are returned as names.
func NewPatternToolAdapter(source PatternSource, readState unifiedresources.ReadState) *PatternToolAdapter {
	if source == nil {
		return nil
	}
	return &PatternToolAdapter{source: source, readState: readState}
}

// GetPatterns implements PatternProvider
func (a *PatternToolAdapter) GetPatterns() []Pattern {
	if a.source == nil {
		return nil
	}

	sourcePatterns := a.source.GetPatterns()
	if sourcePatterns == nil {
		return nil
	}

	result := make([]Pattern, 0, len(sourcePatterns))
	for _, p := range sourcePatterns {
		result = append(result, Pattern{
			ResourceID:   p.ResourceID,
			ResourceName: a.getResourceName(p.ResourceID),
			PatternType:  p.PatternType,
			Description:  p.Description,
			Confidence:   p.Confidence,
			LastSeen:     p.LastSeen,
		})
	}

	return result
}

// GetPredictions implements PatternProvider
func (a *PatternToolAdapter) GetPredictions() []Prediction {
	if a.source == nil {
		return nil
	}

	sourcePredictions := a.source.GetPredictions()
	if sourcePredictions == nil {
		return nil
	}

	result := make([]Prediction, 0, len(sourcePredictions))
	for _, p := range sourcePredictions {
		result = append(result, Prediction{
			ResourceID:     p.ResourceID,
			ResourceName:   a.getResourceName(p.ResourceID),
			IssueType:      p.IssueType,
			PredictedTime:  p.PredictedTime,
			Confidence:     p.Confidence,
			Recommendation: p.Recommendation,
		})
	}

	return result
}

func (a *PatternToolAdapter) getResourceName(resourceID string) string {
	if a.readState == nil {
		return resourceID
	}
	for _, vm := range a.readState.VMs() {
		if fmt.Sprintf("%d", vm.VMID()) == resourceID {
			return vm.Name()
		}
	}
	for _, ct := range a.readState.Containers() {
		if fmt.Sprintf("%d", ct.VMID()) == resourceID {
			return ct.Name()
		}
	}
	// Nodes: SourceID() returns the legacy node ID that patterns store.
	for _, node := range a.readState.Nodes() {
		if node.SourceID() == resourceID {
			return node.Name()
		}
	}
	return resourceID
}

// ========== Findings Manager Adapter ==========

// FindingsManagerSource provides findings management operations
type FindingsManagerSource interface {
	ResolveFinding(findingID, note string) error
	DismissFinding(findingID, reason, note string) error
}

// FindingsManagerToolAdapter adapts PatrolService to the Assistant findings manager provider.
type FindingsManagerToolAdapter struct {
	source FindingsManagerSource
}

// NewFindingsManagerToolAdapter creates a new adapter for findings management
func NewFindingsManagerToolAdapter(source FindingsManagerSource) *FindingsManagerToolAdapter {
	if source == nil {
		return nil
	}
	return &FindingsManagerToolAdapter{source: source}
}

// ResolveFinding implements FindingsManager
func (a *FindingsManagerToolAdapter) ResolveFinding(findingID, note string) error {
	if a.source == nil {
		return fmt.Errorf("findings manager not available")
	}
	return a.source.ResolveFinding(findingID, note)
}

// DismissFinding implements FindingsManager
func (a *FindingsManagerToolAdapter) DismissFinding(findingID, reason, note string) error {
	if a.source == nil {
		return fmt.Errorf("findings manager not available")
	}
	return a.source.DismissFinding(findingID, reason, note)
}

// ========== Metadata Updater Adapter ==========

// MetadataUpdaterSource provides metadata update operations
type MetadataUpdaterSource interface {
	SetResourceURL(resourceType, resourceID, url string) error
}

// MetadataUpdaterToolAdapter adapts ai.Service to the Assistant metadata updater provider.
type MetadataUpdaterToolAdapter struct {
	source MetadataUpdaterSource
}

// NewMetadataUpdaterToolAdapter creates a new adapter for metadata updates
func NewMetadataUpdaterToolAdapter(source MetadataUpdaterSource) *MetadataUpdaterToolAdapter {
	if source == nil {
		return nil
	}
	return &MetadataUpdaterToolAdapter{source: source}
}

// SetResourceURL implements MetadataUpdater
func (a *MetadataUpdaterToolAdapter) SetResourceURL(resourceType, resourceID, url string) error {
	if a.source == nil {
		return fmt.Errorf("metadata updater not available")
	}
	return a.source.SetResourceURL(resourceType, resourceID, url)
}

// ========== Updates Provider Adapter ==========

// UpdatesCommandRunner is the subset of Monitor methods needed for Docker update commands.
// It does not include GetState — Docker host iteration uses a functional getter instead.
type UpdatesCommandRunner interface {
	QueueDockerCheckUpdatesCommand(hostID string) (models.DockerHostCommandStatus, error)
	QueueDockerContainerUpdateCommand(hostID, containerID, containerName string) (models.DockerHostCommandStatus, error)
	GetDockerCommandStatus(commandID string) (models.DockerHostCommandStatus, bool)
}

// UpdatesConfig provides configuration for update operations
type UpdatesConfig interface {
	IsDockerUpdateActionsEnabled() bool
}

// UpdatesToolAdapter adapts Monitor to UpdatesProvider interface.
// Uses a functional getter for Docker host iteration (decoupled from GetState)
// and a command runner for Docker update operations.
type UpdatesToolAdapter struct {
	readState unifiedresources.ReadState
	commands  UpdatesCommandRunner
	config    UpdatesConfig
}

// NewUpdatesToolAdapter creates a new adapter for update operations.
// readState provides Docker host/container views; commands provides update command execution.
func NewUpdatesToolAdapter(readState unifiedresources.ReadState, commands UpdatesCommandRunner, config UpdatesConfig) *UpdatesToolAdapter {
	if readState == nil || commands == nil {
		return nil
	}
	return &UpdatesToolAdapter{readState: readState, commands: commands, config: config}
}

// GetPendingUpdates implements UpdatesProvider
func (a *UpdatesToolAdapter) GetPendingUpdates(hostID string) []ContainerUpdateInfo {
	if a.readState == nil {
		return nil
	}

	hostLabels := make(map[string]string)
	for _, host := range a.readState.DockerHosts() {
		if host == nil {
			continue
		}
		label := strings.TrimSpace(host.Name())
		if label == "" {
			label = strings.TrimSpace(host.Hostname())
		}
		if label == "" {
			label = strings.TrimSpace(host.ID())
		}
		if resourceID := strings.TrimSpace(host.ID()); resourceID != "" {
			hostLabels[resourceID] = label
		}
		if sourceID := strings.TrimSpace(host.HostSourceID()); sourceID != "" {
			hostLabels[sourceID] = label
		}
	}

	var updates []ContainerUpdateInfo

	for _, container := range a.readState.DockerContainers() {
		if container == nil {
			continue
		}
		targetID := strings.TrimSpace(container.HostSourceID())
		if targetID == "" {
			targetID = strings.TrimSpace(container.ParentID())
		}
		if hostID != "" && targetID != hostID && strings.TrimSpace(container.ParentID()) != hostID {
			continue
		}

		updateStatus := container.UpdateStatus()
		if updateStatus == nil {
			continue
		}

		// Only include containers with updates available or errors.
		if !updateStatus.UpdateAvailable && updateStatus.Error == "" {
			continue
		}

		containerID := strings.TrimSpace(container.ContainerID())
		if containerID == "" {
			containerID = strings.TrimSpace(container.ID())
		}

		update := ContainerUpdateInfo{
			TargetID:        targetID,
			HostName:        hostLabels[targetID],
			ContainerID:     containerID,
			ContainerName:   trimContainerName(container.Name()),
			Image:           container.Image(),
			UpdateAvailable: updateStatus.UpdateAvailable,
		}

		if updateStatus.CurrentDigest != "" {
			update.CurrentDigest = updateStatus.CurrentDigest
		}
		if updateStatus.LatestDigest != "" {
			update.LatestDigest = updateStatus.LatestDigest
		}
		if !updateStatus.LastChecked.IsZero() {
			update.LastChecked = updateStatus.LastChecked.Unix()
		}
		if updateStatus.Error != "" {
			update.Error = updateStatus.Error
		}
		if update.HostName == "" {
			update.HostName = targetID
		}

		updates = append(updates, update)
	}

	return updates
}

// TriggerUpdateCheck implements UpdatesProvider
func (a *UpdatesToolAdapter) TriggerUpdateCheck(hostID string) (DockerCommandStatus, error) {
	if a.commands == nil {
		return DockerCommandStatus{}, fmt.Errorf("monitor not available")
	}

	cmdStatus, err := a.commands.QueueDockerCheckUpdatesCommand(hostID)
	if err != nil {
		return DockerCommandStatus{}, err
	}

	return DockerCommandStatus{
		ID:      cmdStatus.ID,
		Type:    cmdStatus.Type,
		Status:  cmdStatus.Status,
		Message: cmdStatus.Message,
	}, nil
}

// UpdateContainer implements UpdatesProvider
func (a *UpdatesToolAdapter) UpdateContainer(hostID, containerID, containerName string) (DockerCommandStatus, error) {
	return DockerCommandStatus{}, fmt.Errorf("Docker container updates are retired until canonical lifecycle delivery and compensation are available")
}

// GetCommandStatus implements UpdatesProvider
func (a *UpdatesToolAdapter) GetCommandStatus(commandID string) (DockerCommandStatus, bool) {
	if a.commands == nil {
		return DockerCommandStatus{}, false
	}

	cmdStatus, ok := a.commands.GetDockerCommandStatus(commandID)
	if !ok {
		return DockerCommandStatus{}, false
	}

	return DockerCommandStatus{
		ID:            cmdStatus.ID,
		Type:          cmdStatus.Type,
		Status:        cmdStatus.Status,
		Message:       cmdStatus.Message,
		FailureReason: cmdStatus.FailureReason,
	}, true
}

// IsUpdateActionsEnabled implements UpdatesProvider
func (a *UpdatesToolAdapter) IsUpdateActionsEnabled() bool {
	if a.config == nil {
		return true // Default to enabled if no config
	}
	return a.config.IsDockerUpdateActionsEnabled()
}

// trimContainerName removes the leading slash from container names
func trimContainerName(name string) string {
	if len(name) > 0 && name[0] == '/' {
		return name[1:]
	}
	return name
}
