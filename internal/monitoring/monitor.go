package monitoring

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/memory"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/discovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	recoverymanager "github.com/rcourtman/pulse-go-rewrite/internal/recovery/manager"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/system"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/websocket"
	"github.com/rcourtman/pulse-go-rewrite/pkg/diskinventory"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pmg"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

const (
	defaultTaskTimeout = 90 * time.Second
	minTaskTimeout     = 30 * time.Second
	maxTaskTimeout     = 3 * time.Minute
)

const mockKeepRealPollingEnv = "PULSE_MOCK_KEEP_REAL_POLLING"

func keepRealPollingInMockMode() bool {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv(mockKeepRealPollingEnv)))
	switch raw {
	case "1", "true", "yes", "on":
		return true
	case "", "0", "false", "no", "off":
		return false
	default:
		return false
	}
}

// alertManagerRestoreOptions keeps mock mode a clean room across process
// restarts. SetMockMode clears active alerts when the toggle flips, but a
// process that boots with mock mode already enabled never runs that path, so
// alerts raised against real infrastructure are restored from disk and served
// beside fixture data until something clears them.
func alertManagerRestoreOptions(mockEnabled bool) []alerts.ManagerOption {
	options := []alerts.ManagerOption{alerts.WithDurableAlertStore()}
	if mockEnabled {
		options = append(options, alerts.WithoutPersistedAlertRestore())
	}
	return options
}

// newProxmoxClientFunc is a variable that holds the function to create a new Proxmox client.
// It is used to allow mocking the client creation in tests.
var newProxmoxClientFunc = func(ctx context.Context, cfg proxmox.ClientConfig) (PVEClientInterface, error) {
	return proxmox.NewClientWithContext(ctx, cfg)
}

// PVEClientInterface defines the interface for PVE clients (both regular and cluster)
type PVEClientInterface interface {
	GetNodes(ctx context.Context) ([]proxmox.Node, error)
	GetNodeStatus(ctx context.Context, node string) (*proxmox.NodeStatus, error)
	GetNodeRRDData(ctx context.Context, node string, timeframe string, cf string, ds []string) ([]proxmox.NodeRRDPoint, error)
	GetVMs(ctx context.Context, node string) ([]proxmox.VM, error)
	GetContainers(ctx context.Context, node string) ([]proxmox.Container, error)
	GetStorage(ctx context.Context, node string) ([]proxmox.Storage, error)
	GetAllStorage(ctx context.Context) ([]proxmox.Storage, error)
	GetBackupTasks(ctx context.Context) ([]proxmox.Task, error)
	GetTaskLog(ctx context.Context, node, upid string) ([]proxmox.TaskLogLine, error)
	GetReplicationStatus(ctx context.Context) ([]proxmox.ReplicationJob, error)
	GetStorageContent(ctx context.Context, node, storage string) ([]proxmox.StorageContent, error)
	GetVMSnapshots(ctx context.Context, node string, vmid int) ([]proxmox.Snapshot, error)
	GetContainerSnapshots(ctx context.Context, node string, vmid int) ([]proxmox.Snapshot, error)
	GetVMStatus(ctx context.Context, node string, vmid int) (*proxmox.VMStatus, error)
	GetContainerStatus(ctx context.Context, node string, vmid int) (*proxmox.Container, error)
	GetContainerConfig(ctx context.Context, node string, vmid int) (map[string]interface{}, error)
	GetContainerInterfaces(ctx context.Context, node string, vmid int) ([]proxmox.ContainerInterface, error)
	GetClusterResources(ctx context.Context, resourceType string) ([]proxmox.ClusterResource, error)
	IsClusterMember(ctx context.Context) (bool, error)
	GetVMFSInfo(ctx context.Context, node string, vmid int) ([]proxmox.VMFileSystem, error)
	GetVMNetworkInterfaces(ctx context.Context, node string, vmid int) ([]proxmox.VMNetworkInterface, error)
	GetVMAgentInfo(ctx context.Context, node string, vmid int) (map[string]interface{}, error)
	GetVMAgentVersion(ctx context.Context, node string, vmid int) (string, error)
	GetZFSPoolStatus(ctx context.Context, node string) ([]proxmox.ZFSPoolStatus, error)
	GetZFSPoolsWithDetails(ctx context.Context, node string) ([]proxmox.ZFSPoolInfo, error)
	GetDisks(ctx context.Context, node string) ([]proxmox.Disk, error)
	GetNodePendingUpdates(ctx context.Context, node string) ([]proxmox.AptPackage, error)
	GetCephStatus(ctx context.Context) (*proxmox.CephStatus, error)
	GetCephDF(ctx context.Context) (*proxmox.CephDF, error)
}

// ResourceStoreInterface provides methods for polling optimization and resource access.
// When an agent is monitoring a node, we can reduce API polling for that node.
type ResourceStoreInterface interface {
	// ShouldSkipAPIPolling returns true if API polling should be skipped for the hostname
	// because an agent is providing richer data.
	ShouldSkipAPIPolling(hostname string) bool
	// GetPollingRecommendations returns a map of hostname -> polling multiplier.
	// 0 = skip entirely, 0.5 = half frequency, 1 = normal
	GetPollingRecommendations() map[string]float64
	// GetAll returns all resources in the store (for WebSocket broadcasts)
	GetAll() []unifiedresources.Resource
	// PopulateFromSnapshot updates the store with data from a StateSnapshot
	PopulateFromSnapshot(snapshot models.StateSnapshot)
}

// StaleThresholdResourceStore is implemented by stores that evaluate source
// freshness while ingesting monitor snapshots.
type StaleThresholdResourceStore interface {
	SetStaleThresholds(thresholds map[unifiedresources.DataSource]time.Duration)
}

// SupplementalRecordStore is an optional extension for resource stores that can
// ingest source-native unified records in addition to legacy snapshots.
type SupplementalRecordStore interface {
	PopulateSupplementalRecords(source unifiedresources.DataSource, records []unifiedresources.IngestRecord)
}

// AtomicSnapshotResourceStore is an optional extension for stores that can
// atomically replace their canonical registry from a snapshot plus
// supplemental records in a single swap.
type AtomicSnapshotResourceStore interface {
	PopulateSnapshotAndSupplemental(snapshot models.StateSnapshot, recordsBySource map[unifiedresources.DataSource][]unifiedresources.IngestRecord)
}

// MetricsTargetResourceStore optionally resolves the history/metrics target for
// a canonical resource in the live unified store.
type MetricsTargetResourceStore interface {
	MetricsTargetForResource(resourceID string) *unifiedresources.MetricsTarget
}

// UnifiedResourceFreshnessStore is an optional extension for stores that track
// their own canonical-resource freshness independent of state.LastUpdate.
type UnifiedResourceFreshnessStore interface {
	UnifiedResourceFreshness() time.Time
}

// MonitorSupplementalRecordsProvider emits source-native records outside the
// poll-provider scheduling path (for example, dedicated background pollers).
type MonitorSupplementalRecordsProvider interface {
	SupplementalRecords(m *Monitor, orgID string) []unifiedresources.IngestRecord
}

// MonitorSupplementalChangesProvider optionally emits canonical resource
// timeline changes alongside supplemental records.
type MonitorSupplementalChangesProvider interface {
	SupplementalChanges(m *Monitor, orgID string) []unifiedresources.ResourceChange
}

// MonitorSupplementalInventoryReadinessProvider optionally reports when a
// supplemental provider's current org-scoped inventory is settled enough to be
// consumed by monitored-system grouping and support boundaries.
//
// Providers that suppress snapshot-owned sources must implement this contract
// so the monitor can fail closed until the canonical store has been rebuilt
// from a settled provider baseline.
type MonitorSupplementalInventoryReadinessProvider interface {
	SupplementalInventoryReadyAt(m *Monitor, orgID string) (time.Time, bool)
}

// MonitorPhysicalDiskTemperatureHistoryProvider optionally exposes source-native
// physical-disk temperature history through the canonical monitoring chart
// boundary when Pulse's own stored history is shallow.
type MonitorPhysicalDiskTemperatureHistoryProvider interface {
	PhysicalDiskTemperatureHistory(m *Monitor, orgID string, duration time.Duration) map[string][]MetricPoint
}

func getNodeDisplayName(instance *config.PVEInstance, nodeName string) string {
	baseName := strings.TrimSpace(nodeName)
	if baseName == "" {
		baseName = "unknown-node"
	}

	if instance == nil {
		return baseName
	}

	if instance.IsCluster {
		_, displayName := config.PVEClusterNodePresentation(instance, baseName)
		if displayName != "" {
			return displayName
		}
		return baseName
	}

	friendly := strings.TrimSpace(instance.Name)
	if friendly != "" {
		return friendly
	}

	if baseName != "" && baseName != "unknown-node" {
		return baseName
	}

	if label := normalizeEndpointHost(instance.Host); label != "" && !isLikelyIPAddress(label) {
		return label
	}

	return baseName
}

func (m *Monitor) SetAgentProxyTransportFactory(factory func(agentID, target string) http.RoundTripper) {
	if m == nil {
		return
	}
	m.agentProxyTransportFactory.Store(&factory)
}

// The router attaches the organization-scoped factory after New creates
// polling clients. Bind the route now, but resolve its transport on use.
// A missing channel must never turn an agent route into a direct dial.
type agentPollingTransport struct {
	monitor         *Monitor
	agentID, target string
}

func (t agentPollingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if factory := t.monitor.agentProxyTransportFactory.Load(); factory != nil && *factory != nil {
		if transport := (*factory)(t.agentID, t.target); transport != nil {
			return transport.RoundTrip(req)
		}
	}
	return nil, stderrors.New("Proxmox agent proxy unavailable")
}

func (m *Monitor) getInstanceConfig(instanceName string) *config.PVEInstance {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.config == nil {
		return nil
	}

	for i := range m.config.PVEInstances {
		if strings.EqualFold(m.config.PVEInstances[i].Name, instanceName) {
			instanceCopy := m.config.PVEInstances[i]
			return &instanceCopy
		}
	}
	return nil
}

func (m *Monitor) totalClientCount() int {
	if m == nil {
		return 0
	}

	total := 0
	for _, provider := range m.pollProviderSnapshotWithBuiltins() {
		if provider == nil {
			continue
		}
		total += len(provider.ListInstances(m))
	}
	return total
}

func (m *Monitor) getPVEClient(name string) (PVEClientInterface, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	client, ok := m.pveClients[name]
	return client, ok
}

func (m *Monitor) getPBSClient(name string) (*pbs.Client, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	client, ok := m.pbsClients[name]
	return client, ok
}

func (m *Monitor) getPMGClient(name string) (*pmg.Client, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	client, ok := m.pmgClients[name]
	return client, ok
}

// normalizeSMARTDeviceIdentifier strips a trailing type annotation (e.g.
// "sdd [scsi]" -> "sdd") and the /dev/ prefix so SMART temperatures match disks
// by device path even when smartctl reports a typed label.
func normalizeSMARTDeviceIdentifier(device string) string {
	normalized := strings.TrimSpace(device)
	if normalized == "" {
		return ""
	}

	if base, suffix, found := strings.Cut(normalized, " ["); found && strings.HasSuffix(suffix, "]") {
		normalized = base
	}

	normalized = strings.TrimSpace(normalized)
	return strings.TrimPrefix(normalized, "/dev/")
}

func mergeNVMeTempsIntoDisks(disks []models.PhysicalDisk, nodes []models.Node) []models.PhysicalDisk {
	if len(disks) == 0 || len(nodes) == 0 {
		return disks
	}

	// Build temperature maps by node for both SMART and legacy NVMe data
	smartTempsByNode := make(map[string][]models.DiskTemp)
	nvmeTempsByNode := make(map[string][]models.NVMeTemp)

	for _, node := range nodes {
		log.Debug().
			Str("nodeName", node.Name).
			Bool("hasTemp", node.Temperature != nil).
			Bool("tempAvailable", node.Temperature != nil && node.Temperature.Available).
			Int("smartCount", func() int {
				if node.Temperature != nil {
					return len(node.Temperature.SMART)
				}
				return 0
			}()).
			Msg("mergeNVMeTempsIntoDisks: checking node temperature")

		if node.Temperature == nil || !node.Temperature.Available {
			continue
		}

		// Collect SMART temps (preferred source)
		if len(node.Temperature.SMART) > 0 {
			temps := make([]models.DiskTemp, len(node.Temperature.SMART))
			copy(temps, node.Temperature.SMART)
			smartTempsByNode[node.Name] = temps
			log.Debug().
				Str("nodeName", node.Name).
				Int("smartTempCount", len(temps)).
				Msg("mergeNVMeTempsIntoDisks: collected SMART temps for node")
		}

		// Collect legacy NVMe temps as fallback
		if len(node.Temperature.NVMe) > 0 {
			temps := make([]models.NVMeTemp, len(node.Temperature.NVMe))
			copy(temps, node.Temperature.NVMe)
			sort.Slice(temps, func(i, j int) bool {
				return temps[i].Device < temps[j].Device
			})
			nvmeTempsByNode[node.Name] = temps
		}
	}

	if len(smartTempsByNode) == 0 && len(nvmeTempsByNode) == 0 {
		log.Debug().
			Int("diskCount", len(disks)).
			Msg("mergeNVMeTempsIntoDisks: no SMART or NVMe temperature data available")
		return disks
	}

	log.Debug().
		Int("smartNodeCount", len(smartTempsByNode)).
		Int("nvmeNodeCount", len(nvmeTempsByNode)).
		Int("diskCount", len(disks)).
		Msg("mergeNVMeTempsIntoDisks: starting disk temperature merge")

	updated := make([]models.PhysicalDisk, len(disks))
	copy(updated, disks)

	// Between full disk polls the disks carry their last reading. One taken
	// from these sensor lists is replaced by a newer one; a reading from
	// another source is left alone.
	refreshed := make([]bool, len(updated))
	refreshable := func(i int, sources ...string) bool {
		if refreshed[i] {
			return false
		}
		return updated[i].Temperature == 0 ||
			(updated[i].Collection != nil && slices.Contains(sources, updated[i].Collection.Temperature.Source))
	}

	// Process SMART temperatures first (preferred method)
	for i := range updated {
		smartTemps, ok := smartTempsByNode[updated[i].Node]
		log.Debug().
			Str("diskDevPath", updated[i].DevPath).
			Str("diskNode", updated[i].Node).
			Bool("hasSMARTData", ok).
			Int("smartTempCount", len(smartTemps)).
			Msg("mergeNVMeTempsIntoDisks: checking disk for SMART temp match")
		if !ok || len(smartTemps) == 0 {
			continue
		}

		// Try to match by WWN (most reliable), but never guess when an
		// identity appears more than once in the node snapshot.
		if diskinventory.IsUsableHardwareID(updated[i].WWN) {
			if temp := uniqueDiskTemperatureMatch(smartTemps, func(candidate models.DiskTemp) bool {
				return diskinventory.IsUsableHardwareID(candidate.WWN) &&
					strings.EqualFold(candidate.WWN, updated[i].WWN)
			}); temp != nil && temp.Temperature > 0 && !temp.StandbySkipped {
				setPhysicalDiskTemperature(&updated[i], temp.Temperature, proxmoxNodeSMARTTemperatureSource)
				refreshed[i] = true
				log.Debug().
					Str("disk", updated[i].DevPath).
					Str("wwn", updated[i].WWN).
					Int("temp", temp.Temperature).
					Msg("Matched SMART temperature by WWN")
			}
		}

		// Fall back to serial number match (case-insensitive)
		if diskinventory.IsUsableHardwareID(updated[i].Serial) &&
			refreshable(i, proxmoxNodeSMARTTemperatureSource, proxmoxNodeNVMeTemperatureSource) {
			if temp := uniqueDiskTemperatureMatch(smartTemps, func(candidate models.DiskTemp) bool {
				return diskinventory.IsUsableHardwareID(candidate.Serial) &&
					strings.EqualFold(candidate.Serial, updated[i].Serial)
			}); temp != nil && temp.Temperature > 0 && !temp.StandbySkipped {
				setPhysicalDiskTemperature(&updated[i], temp.Temperature, proxmoxNodeSMARTTemperatureSource)
				refreshed[i] = true
				log.Debug().
					Str("disk", updated[i].DevPath).
					Str("serial", updated[i].Serial).
					Int("temp", temp.Temperature).
					Msg("Matched SMART temperature by serial")
			}
		}

		// Last resort: match by device path (normalized)
		if refreshable(i, proxmoxNodeSMARTTemperatureSource, proxmoxNodeNVMeTemperatureSource) {
			normalizedDevPath := normalizeSMARTDeviceIdentifier(updated[i].DevPath)
			if temp := uniqueDiskTemperatureMatch(smartTemps, func(candidate models.DiskTemp) bool {
				normalizedTempDev := normalizeSMARTDeviceIdentifier(candidate.Device)
				return normalizedTempDev != "" && normalizedTempDev == normalizedDevPath
			}); temp != nil && temp.Temperature > 0 && !temp.StandbySkipped {
				setPhysicalDiskTemperature(&updated[i], temp.Temperature, proxmoxNodeSMARTTemperatureSource)
				refreshed[i] = true
				log.Debug().
					Str("disk", updated[i].DevPath).
					Int("temp", temp.Temperature).
					Msg("Matched SMART temperature by device path")
			}
		}
	}

	// Process legacy NVMe temperatures for disks that didn't get SMART data.
	// That list is only ordered, so a disk's place in it counts every NVMe
	// disk of the node, including those SMART already covered.
	disksByNode := make(map[string][]int)
	for i := range updated {
		if strings.EqualFold(updated[i].Type, "nvme") {
			disksByNode[updated[i].Node] = append(disksByNode[updated[i].Node], i)
		}
	}

	for nodeName, diskIndexes := range disksByNode {
		temps, ok := nvmeTempsByNode[nodeName]
		if !ok || len(temps) == 0 {
			continue
		}

		sort.Slice(diskIndexes, func(i, j int) bool {
			return updated[diskIndexes[i]].DevPath < updated[diskIndexes[j]].DevPath
		})

		for idx, diskIdx := range diskIndexes {
			if idx >= len(temps) {
				break
			}
			if !refreshable(diskIdx, proxmoxNodeNVMeTemperatureSource) {
				continue
			}

			tempVal := temps[idx].Temp
			if tempVal <= 0 || math.IsNaN(tempVal) {
				continue
			}

			setPhysicalDiskTemperature(&updated[diskIdx], int(math.Round(tempVal)), proxmoxNodeNVMeTemperatureSource)
			log.Debug().
				Str("disk", updated[diskIdx].DevPath).
				Int("temp", updated[diskIdx].Temperature).
				Msg("Matched legacy NVMe temperature by index")
		}
	}

	return updated
}

func uniqueDiskTemperatureMatch(temperatures []models.DiskTemp, predicate func(models.DiskTemp) bool) *models.DiskTemp {
	matchIndex := -1
	for index := range temperatures {
		if !predicate(temperatures[index]) {
			continue
		}
		if matchIndex >= 0 {
			return nil
		}
		matchIndex = index
	}
	if matchIndex < 0 {
		return nil
	}
	return &temperatures[matchIndex]
}

// Collection sources of a disk temperature mergeNVMeTempsIntoDisks took from
// the node's sensor lists.
const (
	proxmoxNodeSMARTTemperatureSource = "proxmox_node_smart"
	proxmoxNodeNVMeTemperatureSource  = "proxmox_node_nvme"
)

// hostSuppliesNodeSMARTTemperatures reports whether the node's SMART sensor
// list is this host's report: the node poll takes the linked agent's list when
// it carries a usable temperature and the SSH collector's otherwise
// (mergeTemperatureData in host_agent_temps.go). An agent whose lease lapsed
// supplies nothing, so callers also require it to be reporting.
func hostSuppliesNodeSMARTTemperatures(host models.Host) bool {
	for _, row := range host.Sensors.SMART {
		if row.Temperature > 0 && !row.Standby {
			return true
		}
	}
	return false
}

// dropNodeSensorTemperature removes a reading mergeNVMeTempsIntoDisks took
// from the node's sensor lists, for a disk the operator split from the
// linked agent's. The SMART list carries rows of the agent's disks when the
// agent supplies it (smartFromAgent), so a reading from it is the agent's row
// of the disk this one was split from; an SSH-supplied list is the node's own
// and stays. The legacy NVMe list names no disk, only an order, so its guess
// is dropped either way. A reading from another source, which Proxmox itself
// never supplies, is not touched.
func dropNodeSensorTemperature(disk *models.PhysicalDisk, smartFromAgent bool) {
	if disk.Collection == nil {
		return
	}
	switch disk.Collection.Temperature.Source {
	case proxmoxNodeSMARTTemperatureSource:
		if !smartFromAgent {
			return
		}
	case proxmoxNodeNVMeTemperatureSource:
	default:
		return
	}
	disk.Temperature = 0
	// The copy shares its collection with the caller's slice.
	collection := diskinventory.CloneStatus(disk.Collection)
	collection.Temperature = diskinventory.Unsupported("proxmox_disks", "Proxmox disk inventory does not expose temperature")
	disk.Collection = collection
}

func setPhysicalDiskTemperature(disk *models.PhysicalDisk, temperature int, source string) {
	if disk == nil || temperature <= 0 {
		return
	}
	disk.Temperature = temperature
	if disk.Collection == nil {
		disk.Collection = &diskinventory.CollectionStatus{}
	}
	disk.Collection.Temperature = diskinventory.Available(source)
}

// diskAgentSplitStore is implemented by resource stores that hold the
// operator's merge exclusions (unifiedresources.MonitorAdapter). It reports
// whether the operator split a Proxmox disk from the disk a linked host
// agent reports in one SMART row.
type diskAgentSplitStore interface {
	ProxmoxDiskAgentSMARTSplit(disk models.PhysicalDisk, host models.Host, smart models.HostDiskSMART) bool
}

// proxmoxDiskAgentSplits returns the resource store's split decisions, or nil
// when the store holds none.
func (m *Monitor) proxmoxDiskAgentSplits() diskAgentSplitStore {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	store := m.resourceStore
	m.mu.RUnlock()
	splits, _ := store.(diskAgentSplitStore)
	return splits
}

// mergeHostAgentSMARTIntoDisks merges SMART temperature data from linked host agents
// into physical disks for Proxmox nodes. This allows disk temps collected by the
// pulse-agent running on a PVE node to populate the Physical Disks view. A disk
// the operator split from the agent's disk its matching row describes (splits)
// takes nothing from that row, nor the node-sensor reading that stands in for
// it, and is marked AgentSMARTSplit instead.
func mergeHostAgentSMARTIntoDisks(disks []models.PhysicalDisk, nodes []models.Node, hosts []models.Host, splits diskAgentSplitStore) []models.PhysicalDisk {
	if len(disks) == 0 || len(nodes) == 0 || len(hosts) == 0 {
		return disks
	}

	// Build a map of host ID to host for quick lookup
	hostByID := make(map[string]*models.Host, len(hosts))
	for i := range hosts {
		hostByID[hosts[i].ID] = &hosts[i]
	}

	// Build a map of node name to linked host's SMART data
	smartByNodeName := make(map[string][]models.HostDiskSMART)
	hostByNodeName := make(map[string]*models.Host)
	reportingNodeNames := make(map[string]bool)
	for _, node := range nodes {
		if node.LinkedAgentID == "" {
			continue
		}
		host, ok := hostByID[node.LinkedAgentID]
		if !ok || len(host.Sensors.SMART) == 0 {
			continue
		}
		smartByNodeName[node.Name] = host.Sensors.SMART
		hostByNodeName[node.Name] = host
		// Only an agent still reporting owns its disks' temperature alerts;
		// a silent one's retained rows still enrich the disk.
		if !strings.EqualFold(strings.TrimSpace(host.Status), "offline") {
			reportingNodeNames[node.Name] = true
		}
		log.Debug().
			Str("nodeName", node.Name).
			Str("hostAgentID", node.LinkedAgentID).
			Int("smartDiskCount", len(host.Sensors.SMART)).
			Msg("mergeHostAgentSMARTIntoDisks: found linked host agent with SMART data")
	}

	if len(smartByNodeName) == 0 {
		return disks
	}

	updated := make([]models.PhysicalDisk, len(disks))
	copy(updated, disks)

	for i := range updated {
		smartData, ok := smartByNodeName[updated[i].Node]
		if !ok || len(smartData) == 0 {
			continue
		}

		// Find matching SMART entry by WWN, serial, or topology-scoped device path.
		var matched *models.HostDiskSMART
		uniqueMatch := func(predicate func(models.HostDiskSMART) bool) *models.HostDiskSMART {
			matchIndex := -1
			for index := range smartData {
				if !predicate(smartData[index]) {
					continue
				}
				if matchIndex >= 0 {
					return nil
				}
				matchIndex = index
			}
			if matchIndex < 0 {
				return nil
			}
			return &smartData[matchIndex]
		}

		// Try to match by WWN (most reliable). PVE and the agent spell one WWN
		// differently (0x5000c500a1b2c3d4 against smartctl's 5-c50-a1b2c3d4),
		// so compare the normalized identity, not the reported string.
		if diskinventory.IsUsableHardwareID(updated[i].WWN) {
			matched = uniqueMatch(func(candidate models.HostDiskSMART) bool {
				return diskinventory.HardwareIdentityMatch("", updated[i].WWN, "", candidate.WWN) &&
					diskTopologyCompatible(updated[i].Controller, updated[i].Target, candidate.Controller, candidate.Target)
			})
		}

		// Fall back to serial number match
		if matched == nil && diskinventory.IsUsableHardwareID(updated[i].Serial) {
			matched = uniqueMatch(func(candidate models.HostDiskSMART) bool {
				return diskinventory.IsUsableHardwareID(candidate.Serial) &&
					strings.EqualFold(candidate.Serial, updated[i].Serial) &&
					diskTopologyCompatible(updated[i].Controller, updated[i].Target, candidate.Controller, candidate.Target)
			})
		}

		// Last resort: match by device path. A path names a slot, not a disk,
		// so the row there may describe the slot's previous occupant: the agent
		// has not reported since the swap, or it went silent and its last rows
		// are retained. A row whose identity contradicts the disk's is refused,
		// or it would fill or promote the old serial onto the replacement,
		// which would then take the old disk's canonical resource and history.
		if matched == nil {
			normalizedDevPath := normalizeSMARTDeviceIdentifier(updated[i].DevPath)
			matched = uniqueMatch(func(candidate models.HostDiskSMART) bool {
				normalizedDiskDev := normalizeSMARTDeviceIdentifier(candidate.Device)
				return normalizedDiskDev != "" &&
					normalizedDiskDev == normalizedDevPath &&
					diskTopologyCompatible(updated[i].Controller, updated[i].Target, candidate.Controller, candidate.Target)
			})
			if matched != nil && hostAgentSMARTIdentityConflicts(updated[i], *matched) {
				log.Debug().
					Str("node", updated[i].Node).
					Str("device", updated[i].DevPath).
					Str("serial", updated[i].Serial).
					Str("smartSerial", matched.Serial).
					Msg("Skipping host agent SMART row whose disk identity contradicts the Proxmox disk at the same path")
				matched = nil
			}
		}

		if matched == nil {
			continue
		}
		// The operator split this disk from the agent's (report-merge on the
		// merged disk), so the row describes another disk: its readings,
		// identity and temperature alert stay the agent's, and the PVE disk
		// check judges what Proxmox reported. The refusal never pairs another
		// row, as in the registry's linked disk join.
		if host := hostByNodeName[updated[i].Node]; splits != nil && splits.ProxmoxDiskAgentSMARTSplit(updated[i], *host, *matched) {
			updated[i].AgentSMARTSplit = true
			dropNodeSensorTemperature(&updated[i], reportingNodeNames[updated[i].Node] && hostSuppliesNodeSMARTTemperatures(*host))
			continue
		}
		// The linked agent reports this disk, so while it keeps reporting its
		// CheckHost owns the disk's temperature alert and the PVE disk check
		// stands aside. Once its lease lapses, CheckHost no longer alerts on
		// the disk and the PVE check judges the node's own readings again.
		updated[i].AgentSMARTReported = reportingNodeNames[updated[i].Node]

		if strings.TrimSpace(updated[i].Model) == "" && strings.TrimSpace(matched.Model) != "" {
			updated[i].Model = strings.TrimSpace(matched.Model)
		}
		if strings.TrimSpace(matched.Serial) != "" &&
			(strings.TrimSpace(updated[i].Serial) == "" || shouldPromoteHostAgentSerial(updated[i], *matched)) {
			updated[i].Serial = strings.TrimSpace(matched.Serial)
		}
		if strings.TrimSpace(updated[i].WWN) == "" && strings.TrimSpace(matched.WWN) != "" {
			updated[i].WWN = strings.TrimSpace(matched.WWN)
		}
		// Decide this while the type still says what Proxmox called the disk.
		updated[i].WearoutSpent = storagehealth.WearoutSpent(updated[i].WearoutSpent, updated[i].Wearout, updated[i].Type)
		if shouldPromoteHostAgentDiskType(updated[i].Type, matched.Type) {
			updated[i].Type = strings.TrimSpace(matched.Type)
		}
		if strings.TrimSpace(updated[i].Controller) == "" && strings.TrimSpace(matched.Controller) != "" {
			updated[i].Controller = strings.TrimSpace(matched.Controller)
		}
		if strings.TrimSpace(updated[i].Target) == "" && strings.TrimSpace(matched.Target) != "" {
			updated[i].Target = strings.TrimSpace(matched.Target)
		}
		if updated[i].Size <= 0 && matched.SizeBytes > 0 {
			updated[i].Size = matched.SizeBytes
		}
		if strings.TrimSpace(updated[i].StorageGroup) == "" && strings.TrimSpace(matched.Pool) != "" {
			updated[i].StorageGroup = strings.TrimSpace(matched.Pool)
		}

		// Merge temperature if not already set
		if !matched.Standby && updated[i].Temperature == 0 && matched.Temperature > 0 {
			updated[i].Temperature = matched.Temperature
			log.Debug().
				Str("device", updated[i].DevPath).
				Int("temp", matched.Temperature).
				Msg("Matched host agent SMART temperature")
		}

		// Always merge SMART attributes from host agent. The agent's endurance
		// counter is more precise than the Proxmox inventory, so it may correct
		// a coarse value downward or fill an unreported one. It must not,
		// however, make a disk look healthier than the Proxmox inventory already
		// reports: an intermittent agent reading (for example an NVMe log page
		// that briefly reports PercentageUsed 0) used to raise the remaining
		// life, resolve a genuine low-life alert, and let it re-fire on the next
		// poll with a fresh resolved notification (#2112).
		if matched.Attributes != nil {
			updated[i].SmartAttributes = smartAttributesCopy(matched.Attributes)
			if derivedWearout := deriveWearoutFromSMARTAttributes(matched.Attributes); derivedWearout >= 0 {
				if updated[i].Wearout < 0 ||
					derivedWearout < updated[i].Wearout ||
					storagehealth.IsUnreliableProxmoxWearout(updated[i].Model, updated[i].Wearout) {
					updated[i].Wearout = derivedWearout
					updated[i].WearoutSpent = derivedWearout == 0
				}
			}
		}
		if matched.IO != nil {
			ioCopy := *matched.IO
			updated[i].IO = &ioCopy
		}
		// The agent's later word on a field it supplied (its lease expired, or
		// the disk went into standby) must win over the copy a skipped disk
		// poll carries forward from the previous merge.
		updated[i].Collection = diskinventory.MergeReportedStatus(updated[i].Collection, hostAgentSMARTCollection(*matched))

		if shouldUseHostAgentPhysicalDiskHealth(updated[i].Health, matched.Health) {
			updated[i].Health = matched.Health
		}
	}

	return updated
}

// hostAgentSMARTCollection returns the agent's collection state for one SMART
// row, giving a provenance-less temperature the legacy agent source
// (diskinventory.LegacyHostAgentStatus) so that history and later lease expiry
// treat it like any other agent reading.
func hostAgentSMARTCollection(smart models.HostDiskSMART) *diskinventory.CollectionStatus {
	collection := diskinventory.CloneStatus(smart.Collection)
	if collection == nil {
		collection = &diskinventory.CollectionStatus{}
	}
	collection.Temperature = diskinventory.LegacyHostAgentStatus(
		collection.Temperature,
		smart.Temperature > 0 && !smart.Standby,
	)
	return collection
}

func shouldUseHostAgentPhysicalDiskHealth(existing, incoming string) bool {
	incoming = strings.ToUpper(strings.TrimSpace(incoming))
	if incoming == "" || incoming == "UNKNOWN" {
		return false
	}
	existing = strings.ToUpper(strings.TrimSpace(existing))
	if incoming == "FAILED" {
		return true
	}
	return existing == "" || existing == "UNKNOWN"
}

func diskTopologyCompatible(leftController, leftTarget, rightController, rightTarget string) bool {
	leftController = strings.TrimSpace(leftController)
	leftTarget = strings.TrimSpace(leftTarget)
	rightController = strings.TrimSpace(rightController)
	rightTarget = strings.TrimSpace(rightTarget)
	if leftController != "" && rightController != "" && !strings.EqualFold(leftController, rightController) {
		return false
	}
	if leftTarget != "" && rightTarget != "" && !strings.EqualFold(leftTarget, rightTarget) {
		return false
	}
	return true
}

// hostAgentSMARTIdentityConflicts reports whether a SMART row found only by
// device path names a different disk than the Proxmox disk at that path.
// WWNs are compared for every disk; serials only where both producers read
// the drive's own serial (hostAgentSMARTSerialComparable). Any other Proxmox
// serial still counts toward agreement.
func hostAgentSMARTIdentityConflicts(disk models.PhysicalDisk, smart models.HostDiskSMART) bool {
	if diskinventory.HardwareIdentityMatch(disk.Serial, disk.WWN, smart.Serial, smart.WWN) {
		return false
	}
	serial := ""
	if hostAgentSMARTSerialComparable(disk, smart) {
		serial = disk.Serial
	}
	return diskinventory.HardwareIdentityConflict(serial, disk.WWN, smart.Serial, smart.WWN)
}

// hostAgentSMARTSerialComparable reports whether the Proxmox serial was read
// from the drive itself, as smartctl's is. Proxmox takes the serial from udev:
// for an NVMe namespace that is the controller's serial, and for a disk
// presented with SCSI vendor "ATA" (libata, or a SAS HBA's SCSI-ATA
// translation) udev's ata_id reads it from IDENTIFY. Any other disk's Proxmox
// serial may be a SAS address or SCSI designator from VPD page 0x83 (#1595),
// or a USB bridge's own serial.
func hostAgentSMARTSerialComparable(disk models.PhysicalDisk, smart models.HostDiskSMART) bool {
	agentType := strings.ToLower(strings.TrimSpace(smart.Type))
	switch strings.ToLower(strings.TrimSpace(disk.Type)) {
	case "nvme":
		return agentType == "nvme"
	case "usb", "sas":
		return false
	}
	return agentType == "sata" && strings.EqualFold(strings.TrimSpace(disk.Vendor), "ATA")
}

func shouldPromoteHostAgentSerial(disk models.PhysicalDisk, smart models.HostDiskSMART) bool {
	if smart.Collection != nil &&
		strings.EqualFold(strings.TrimSpace(smart.Type), "sas") &&
		smart.Collection.Serial.State == diskinventory.FieldAvailable &&
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(smart.Collection.Serial.Source)), "smartctl") {
		return true
	}
	// Older agents did not carry collection provenance. Proxmox commonly puts
	// a 64-bit SAS address in its serial field; a non-address smartctl serial is
	// the actual drive identity and must replace that transport address.
	return strings.EqualFold(strings.TrimSpace(disk.Type), "sas") &&
		strings.EqualFold(strings.TrimSpace(smart.Type), "sas") &&
		looksLikeSASAddress(disk.Serial) &&
		!looksLikeSASAddress(smart.Serial)
}

func looksLikeSASAddress(value string) bool {
	value = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(value)), "0x")
	if len(value) != 16 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func shouldPromoteHostAgentDiskType(existing, incoming string) bool {
	incoming = strings.ToLower(strings.TrimSpace(incoming))
	if incoming == "" {
		return false
	}
	existing = strings.ToLower(strings.TrimSpace(existing))
	if existing == "" || existing == "unknown" || existing == "scsi" {
		return true
	}
	// Proxmox reports coarse form-factor types (hdd/ssd) or misreads SAS
	// members as sata; the agent's smartctl transport evidence is
	// authoritative for the link type.
	if incoming == "sas" && (existing == "sata" || existing == "hdd" || existing == "ssd") {
		return true
	}
	return false
}

func deriveWearoutFromSMARTAttributes(attrs *models.SMARTAttributes) int {
	if attrs == nil || attrs.PercentageUsed == nil {
		return -1
	}
	return storagehealth.RemainingLifeFromPercentageUsed(*attrs.PercentageUsed)
}

func physicalDiskFromReadStateView(view *unifiedresources.PhysicalDiskView) models.PhysicalDisk {
	if view == nil {
		// Wearout 0 means no endurance remaining, so an absent view has to
		// carry the unreported sentinel rather than the struct zero value.
		return models.PhysicalDisk{Wearout: unifiedresources.WearoutUnreported}
	}

	// Preserve the provider key across the canonical read-state round trip.
	// Older/synthetic views without source metadata retain their existing fallback.
	sourceID := view.SourceID()
	if sourceID == "" {
		sourceID = view.ID()
	}
	disk := models.PhysicalDisk{
		ID:              sourceID,
		Node:            view.Node(),
		Instance:        view.Instance(),
		DevPath:         view.DevPath(),
		Model:           view.Model(),
		Serial:          view.Serial(),
		WWN:             view.WWN(),
		Type:            view.DiskType(),
		Controller:      view.Controller(),
		Target:          view.Target(),
		Size:            view.SizeBytes(),
		Health:          view.Health(),
		Wearout:         view.Wearout(),
		WearoutSpent:    view.WearoutSpent(),
		Temperature:     view.Temperature(),
		RPM:             view.RPM(),
		Used:            view.Used(),
		StorageGroup:    view.StorageGroup(),
		SmartAttributes: smartAttributesFromUnifiedMeta(view.SMART()),
		IO:              physicalDiskIOFromUnifiedMeta(view.IO()),
		Collection:      diskinventory.CloneStatus(view.Collection()),
		LastChecked:     view.LastSeen(),
	}
	if source, ok := view.SourceStatus(unifiedresources.SourceProxmox); ok {
		disk.ExpectedUpdateInterval = time.Duration(source.ExpectedUpdateIntervalSeconds) * time.Second
	}
	return disk

}

func physicalDiskIOFromUnifiedMeta(in *unifiedresources.PhysicalDiskIOMeta) *models.DiskIO {
	if in == nil {
		return nil
	}
	return &models.DiskIO{
		Device:     in.Device,
		ReadBytes:  in.ReadBytes,
		WriteBytes: in.WriteBytes,
		ReadOps:    in.ReadOps,
		WriteOps:   in.WriteOps,
		ReadTime:   in.ReadTimeMs,
		WriteTime:  in.WriteTimeMs,
		IOTime:     in.IOTimeMs,
	}
}

func smartAttributesFromUnifiedMeta(in *unifiedresources.SMARTMeta) *models.SMARTAttributes {
	if in == nil {
		return nil
	}

	out := &models.SMARTAttributes{
		PowerOnHours:         cloneInt64Pointer(in.PowerOnHours),
		PowerCycles:          cloneInt64Pointer(in.PowerCycles),
		ReallocatedSectors:   cloneInt64Pointer(in.ReallocatedSectors),
		PendingSectors:       cloneInt64Pointer(in.PendingSectors),
		OfflineUncorrectable: cloneInt64Pointer(in.OfflineUncorrectable),
		UDMACRCErrors:        cloneInt64Pointer(in.UDMACRCErrors),
		PercentageUsed:       cloneIntPointer(in.PercentageUsed),
		AvailableSpare:       cloneIntPointer(in.AvailableSpare),
		MediaErrors:          cloneInt64Pointer(in.MediaErrors),
		UnsafeShutdowns:      cloneInt64Pointer(in.UnsafeShutdowns),
	}
	if out.PowerOnHours == nil &&
		out.PowerCycles == nil &&
		out.ReallocatedSectors == nil &&
		out.PendingSectors == nil &&
		out.OfflineUncorrectable == nil &&
		out.UDMACRCErrors == nil &&
		out.PercentageUsed == nil &&
		out.AvailableSpare == nil &&
		out.MediaErrors == nil &&
		out.UnsafeShutdowns == nil {
		return nil
	}
	return out
}

func cloneIntPointer(in *int) *int {
	if in == nil {
		return nil
	}
	value := *in
	return &value
}

func cloneInt64Pointer(in *int64) *int64 {
	if in == nil {
		return nil
	}
	value := *in
	return &value
}

func physicalDisksForInstanceFromReadState(readState unifiedresources.ReadState, instance string) []models.PhysicalDisk {
	if readState == nil {
		return nil
	}

	out := make([]models.PhysicalDisk, 0)
	for _, disk := range readState.PhysicalDisks() {
		if disk == nil || disk.Instance() != instance {
			continue
		}
		// A linked host Agent's SMART disk inherits the PVE instance for
		// presentation, but that does not make it a PVE inventory record.
		// Feeding it back into State.PhysicalDisks invents a PVE source and
		// alternates tags/history whenever the real disks/list is empty.
		if _, observedByPVE := disk.SourceStatus(unifiedresources.SourceProxmox); !observedByPVE {
			continue
		}
		out = append(out, physicalDiskFromReadStateView(disk))
	}
	return out
}

func nodesForInstanceFromReadState(readState unifiedresources.ReadState, instance string) []models.Node {
	if readState == nil {
		return nil
	}

	out := make([]models.Node, 0)
	for _, node := range readState.Nodes() {
		if node == nil || node.Instance() != instance {
			continue
		}
		out = append(out, nodeFromReadStateView(node))
	}
	return out
}

func hostsFromReadState(readState unifiedresources.ReadState) []models.Host {
	if readState == nil {
		return nil
	}

	out := make([]models.Host, 0)
	for _, host := range readState.Hosts() {
		if host == nil {
			continue
		}
		out = append(out, hostFromReadStateView(host))
	}
	return out
}

// writeSMARTMetrics writes SMART temperature history to the in-memory chart
// buffer and persists SMART attributes when the metrics store is enabled.
//
// now is the source observation time, not the rebuild wall clock: a read-side
// registry rebuild that re-issues one unchanged observation must map to a
// single sample. The store writes go through the unified replay guard so the
// same observation is not re-committed on every rebuild (#1966).
func (m *Monitor) writeSMARTMetrics(disk models.PhysicalDisk, now time.Time) {
	if shouldSkipNativeMockStateMetricWrites() {
		return
	}

	resourceID := unifiedresources.PhysicalDiskMetricID(disk)
	if resourceID == "" {
		return
	}

	if diskinventory.TemperatureCollected(disk.Temperature, disk.Collection) && m.metricsHistory != nil {
		m.metricsHistory.AddDiskMetric(resourceID, "smart_temp", float64(disk.Temperature), now)
	}

	writes := m.smartMetricStoreWrites(disk, resourceID, now)
	if len(writes) == 0 {
		return
	}
	writes = m.dedupeUnifiedMetricWrites(writes)
	if len(writes) > 0 {
		m.metricsStore.WriteBatchBounded(writes)
	}
}

// smartMetricStoreWrites builds the persisted SMART writes for one physical
// disk observation. The caller owns batching so the unified sync can anchor the
// observation time and drop exact replays (#1966).
func (m *Monitor) smartMetricStoreWrites(disk models.PhysicalDisk, resourceID string, observedAt time.Time) []metrics.WriteMetric {
	if m.metricsStore == nil {
		return nil
	}

	writes := make([]metrics.WriteMetric, 0, 12)
	appendWrite := func(metricType string, value float64) {
		writes = append(writes, metrics.WriteMetric{
			ResourceType: "disk",
			ResourceID:   resourceID,
			MetricType:   metricType,
			Value:        value,
			Timestamp:    observedAt,
			Tier:         metrics.TierRaw,
		})
	}

	if diskinventory.TemperatureCollected(disk.Temperature, disk.Collection) {
		appendWrite("smart_temp", float64(disk.Temperature))
	}

	attrs := disk.SmartAttributes
	if attrs == nil {
		return writes
	}

	// Common
	if attrs.PowerOnHours != nil {
		appendWrite("smart_power_on_hours", float64(*attrs.PowerOnHours))
	}
	if attrs.PowerCycles != nil {
		appendWrite("smart_power_cycles", float64(*attrs.PowerCycles))
	}

	// SATA-specific
	if attrs.ReallocatedSectors != nil {
		appendWrite("smart_reallocated_sectors", float64(*attrs.ReallocatedSectors))
	}
	if attrs.PendingSectors != nil {
		appendWrite("smart_pending_sectors", float64(*attrs.PendingSectors))
	}
	if attrs.OfflineUncorrectable != nil {
		appendWrite("smart_offline_uncorrectable", float64(*attrs.OfflineUncorrectable))
	}
	if attrs.UDMACRCErrors != nil {
		appendWrite("smart_crc_errors", float64(*attrs.UDMACRCErrors))
	}

	// NVMe-specific
	if attrs.PercentageUsed != nil {
		appendWrite("smart_percentage_used", float64(*attrs.PercentageUsed))
	}
	if attrs.AvailableSpare != nil {
		appendWrite("smart_available_spare", float64(*attrs.AvailableSpare))
	}
	if attrs.MediaErrors != nil {
		appendWrite("smart_media_errors", float64(*attrs.MediaErrors))
	}
	if attrs.UnsafeShutdowns != nil {
		appendWrite("smart_unsafe_shutdowns", float64(*attrs.UnsafeShutdowns))
	}

	return writes
}

// PollExecutor defines the contract for executing polling tasks.
type PollExecutor interface {
	Execute(ctx context.Context, task PollTask)
}

type realExecutor struct {
	monitor *Monitor
}

func newRealExecutor(m *Monitor) PollExecutor {
	return &realExecutor{monitor: m}
}

func (r *realExecutor) Execute(ctx context.Context, task PollTask) {
	if r == nil || r.monitor == nil {
		return
	}

	if task.Run != nil {
		task.Run(ctx)
		return
	}

	switch strings.ToLower(task.InstanceType) {
	case "pve":
		if task.PVEClient == nil {
			log.Warn().
				Str("instance", task.InstanceName).
				Msg("PollExecutor received nil PVE client")
			return
		}
		r.monitor.pollPVEInstance(ctx, task.InstanceName, task.PVEClient)
	case "pbs":
		if task.PBSClient == nil {
			log.Warn().
				Str("instance", task.InstanceName).
				Msg("PollExecutor received nil PBS client")
			return
		}
		r.monitor.pollPBSInstance(ctx, task.InstanceName, task.PBSClient)
	case "pmg":
		if task.PMGClient == nil {
			log.Warn().
				Str("instance", task.InstanceName).
				Msg("PollExecutor received nil PMG client")
			return
		}
		r.monitor.pollPMGInstance(ctx, task.InstanceName, task.PMGClient)
	default:
		if logging.IsLevelEnabled(zerolog.DebugLevel) {
			log.Debug().
				Str("instance", task.InstanceName).
				Str("type", task.InstanceType).
				Msg("PollExecutor received unsupported task type")
		}
	}
}

type instanceInfo struct {
	Key         string
	Type        InstanceType
	DisplayName string
	Connection  string
	Metadata    map[string]string
}

type pollStatus struct {
	LastSuccess         time.Time
	LastErrorAt         time.Time
	LastErrorMessage    string
	LastErrorCategory   string
	ConsecutiveFailures int
	FirstFailureAt      time.Time
}

type dlqInsight struct {
	Reason       string
	FirstAttempt time.Time
	LastAttempt  time.Time
	RetryCount   int
	NextRetry    time.Time
}

type ErrorDetail struct {
	At       time.Time `json:"at"`
	Message  string    `json:"message"`
	Category string    `json:"category"`
}

type InstancePollStatus struct {
	LastSuccess         *time.Time   `json:"lastSuccess,omitempty"`
	LastError           *ErrorDetail `json:"lastError,omitempty"`
	ConsecutiveFailures int          `json:"consecutiveFailures"`
	FirstFailureAt      *time.Time   `json:"firstFailureAt,omitempty"`
}

type InstanceBreaker struct {
	State          string     `json:"state"`
	Since          *time.Time `json:"since,omitempty"`
	LastTransition *time.Time `json:"lastTransition,omitempty"`
	RetryAt        *time.Time `json:"retryAt,omitempty"`
	FailureCount   int        `json:"failureCount"`
}

type InstanceDLQ struct {
	Present      bool       `json:"present"`
	Reason       string     `json:"reason,omitempty"`
	FirstAttempt *time.Time `json:"firstAttempt,omitempty"`
	LastAttempt  *time.Time `json:"lastAttempt,omitempty"`
	RetryCount   int        `json:"retryCount,omitempty"`
	NextRetry    *time.Time `json:"nextRetry,omitempty"`
}

type InstanceHealth struct {
	Key         string             `json:"key"`
	Type        string             `json:"type"`
	DisplayName string             `json:"displayName"`
	Instance    string             `json:"instance"`
	Connection  string             `json:"connection"`
	PollStatus  InstancePollStatus `json:"pollStatus"`
	Breaker     InstanceBreaker    `json:"breaker"`
	DeadLetter  InstanceDLQ        `json:"deadLetter"`
	Warnings    []string           `json:"warnings"`
}

func (h InstanceHealth) NormalizeCollections() InstanceHealth {
	if h.Warnings == nil {
		h.Warnings = []string{}
	}
	return h
}

// Monitor handles all monitoring operations
type Monitor struct {
	config                         *config.Config
	state                          *models.State
	orgID                          string // Organization ID for tenant isolation (empty = default/legacy)
	mockUnifiedViewMu              sync.Mutex
	mockUnifiedView                monitorUnifiedStateView
	mockUnifiedViewVersion         uint64
	mockUnifiedViewStructure       uint64 // fixture structure revision the published view was built at
	mockUnifiedViewLinks           []unifiedresources.ResourceLink
	mockUnifiedViewFixtureAt       time.Time // fixture freshness the published view was built from
	mockUnifiedViewValid           bool
	pveClients                     map[string]PVEClientInterface
	pveHAStatusFailures            pveHAStatusFailures
	agentProxyTransportFactory     atomic.Pointer[func(agentID, target string) http.RoundTripper]
	pveGuestPublicationMu          sync.RWMutex             // Orders guest/backup publication with connection/runtime replacement and retirement.
	pveGuestPolls                  map[string]*pveGuestPoll // Guarded by m.mu; canceled cycles retain ownership until completion unless the binding ends.
	pbsClients                     map[string]*pbs.Client
	pbsBackupPublicationMu         sync.RWMutex // Orders PBS backup publication with runtime/client replacement.
	pmgClients                     map[string]*pmg.Client
	availabilityStatuses           map[string]AvailabilityProbeStatus
	availabilityByLocation         map[string]map[string]AvailabilityProbeStatus
	availabilityProbeTrackers      map[string]availabilityProbeAssignmentTracker
	availabilityPushStates         map[string]availabilityPushState
	availabilityPushMu             sync.Mutex // Held from a push check's state change until its status is published. Taken before mu.
	availabilityPushSaveMu         sync.Mutex // Keeps an older snapshot from overwriting a newer one on disk.
	pollProviders                  map[InstanceType]PollProvider
	pollMetrics                    *PollMetrics
	scheduler                      *AdaptiveScheduler
	stalenessTracker               *StalenessTracker
	taskQueue                      *TaskQueue
	pollTimeout                    time.Duration
	circuitBreakers                map[string]*circuitBreaker
	deadLetterQueue                *TaskQueue
	failureCounts                  map[string]int
	lastOutcome                    map[string]taskOutcome
	backoffCfg                     backoffConfig
	rngMu                          sync.Mutex // Shared by poll backoff and concurrent guest metadata jitter.
	rng                            *rand.Rand
	maxRetryAttempts               int
	tempCollector                  *TemperatureCollector // SSH-based temperature collector
	guestMetadataStore             *config.GuestMetadataStore
	dockerMetadataStore            *config.DockerMetadataStore
	dockerReportOrderStore         *config.DockerReportOrderStore
	kubernetesReportOwnerStore     *config.DockerReportOrderStore
	pbsJobFailureStore             *config.PBSJobFailureStore
	hostMetadataStore              *config.HostMetadataStore
	hostContinuityStore            *config.HostContinuityStore
	hostAgentLifecycleMu           sync.RWMutex
	mu                             sync.RWMutex
	startTime                      time.Time
	rateTracker                    *RateTracker
	metricsHistory                 *MetricsHistory
	reportedSeries                 reportedSeriesLimiter
	metricsStore                   *metrics.Store // Persistent SQLite metrics storage
	alertManager                   *alerts.Manager
	operatorIntentIdentity         atomic.Pointer[operatorIntentIdentity]      // read state alert intent resolves through (monitor_alert_intent.go)
	broadcastActionRefusals        atomic.Pointer[BroadcastActionAvailability] // attaches action refusals to broadcast rows
	broadcastActionRefusalsVersion atomic.Uint64
	broadcastProjectionCache       broadcastProjectionCache
	alertResolvedAICallback        func(*alerts.Alert)
	alertToldCallback              func(*alerts.Alert) bool
	alertTriggeredAICallback       func(*alerts.Alert)
	alertPushCallback              func(*alerts.Alert)
	connectionsSnapshotLister      func() []alerts.ConnectionSnapshot // returns platform connection snapshots for the connection-degraded check
	incidentStore                  *memory.IncidentStore
	alertProjectionReplayMu        sync.Mutex // serializes lifecycle projection replay passes
	alertProjectionMu              sync.Mutex // closes admission before joining background replay
	alertProjectionCtx             context.Context
	alertProjectionCancel          context.CancelFunc
	alertProjectionStopped         bool
	alertProjectionWG              sync.WaitGroup // tracks scheduled background catch-up runs
	notificationMgr                *notifications.NotificationManager
	notificationProducers          notificationProducers
	deadMan                        *deadManRuntime
	deadManProgressUnixNano        atomic.Int64
	agentReportApplies             agentReportApplyProgress // agent intake progress for the external watchdog
	deadManConfigMu                sync.RWMutex
	deadManConfig                  notifications.DeadManConfig
	deadManConfigLoadErr           error
	deliveryHealthProjectionMu     sync.Mutex // serializes delivery-health reads and alert projection
	lastDeliveryHealthCheck        time.Time  // throttles the notification-delivery system alert evaluation; guarded by mu
	configPersist                  *config.ConfigPersistence
	discoveryService               *discovery.Service                     // Background discovery service
	activePollCount                int32                                  // Number of active polling operations
	authFailures                   map[string]int                         // Track consecutive auth failures per node
	lastAuthAttempt                map[string]time.Time                   // Track last auth attempt time
	lastClusterCheck               map[string]time.Time                   // Track last cluster check for each PVE instance; guarded by mu
	lastPhysicalDiskPoll           map[string]time.Time                   // Track last physical disk poll time per instance
	pveBackupPolls                 map[string]*pveBackupPoll              // Owned runtime/client-scoped backup scans; guarded by mu
	pveReplicationPolls            map[string]*pveReplicationPoll         // Owned runtime/client-scoped replication reads; guarded by mu
	lastPVEBackupPoll              map[string]time.Time                   // Track last PVE backup poll per instance
	vzdumpJobTaskCache             map[string]vzdumpJobTaskCacheEntry     // Cache synthesized per-guest tasks for multi-guest vzdump job runs, keyed by instance|UPID
	vzdumpJobLogHistoryFirst       map[string]bool                        // Last actual log read was running; next poll offers ended history the first turn. Guarded by mu.
	pveArchiveWriters              map[string]map[string]pveArchiveWriter // Accepted archive writers by connection and task ID, independent of live task display; guarded by mu.
	lastPBSBackupPoll              map[string]time.Time                   // Track last PBS backup poll per instance
	pveBackupInventoryReady        map[string]map[string]bool             // Track PVE guest inventory readiness for backup orphan detection
	pveIgnoredGuests               map[string]pveIgnoredGuestSet          // Track guests on ignored nodes, whose backups can sit on shared storage
	pveBackupTemplateSubjects      map[string]map[string]struct{}         // Track template VMIDs excluded from runtime workloads but valid for backups
	backupPermissionWarnings       map[string]string                      // Track backup permission issues per instance (instance -> warning message)
	backupAlertEvalMu              sync.Mutex                             // Coalesce global rollup reads and order failure/recovery publication.
	persistence                    *config.ConfigPersistence              // Add persistence for saving updated configs
	instanceTokens                 APITokenInventory                      // Instance inventory holding agent tokens bound to this tenant org; see APITokenInventories
	pbsBackupPollers               map[string]*pbsBackupPoll              // Runtime/client-owned PBS backup scans; guarded by mu
	pbsBackupCacheReads            map[string]map[pbsBackupGroupKey]pbsBackupCacheRead
	runtimePollingMu               sync.RWMutex            // Guards runtimePollingOverride; polling goroutines read it every cycle
	runtimePollingOverride         runtimePollingOverrides // Runtime polling-cadence overrides pushed by the settings API (#1619)
	runtimeCtx                     context.Context         // Context used while monitor is running
	wsHub                          *websocket.Hub          // Hub used for broadcasting state
	nodeDeniedLog                  nodePermissionDeniedLog // Limits repeated per-node 403 warnings (#2756)
	diagMu                         sync.RWMutex            // Protects diagnostic snapshot maps
	nodeSnapshots                  map[string]NodeMemorySnapshot
	guestSnapshots                 map[string]GuestMemorySnapshot
	rrdCacheMu                     sync.RWMutex // Protects short-lived guest memory caches.
	nodeRRDMemCache                map[string]rrdMemCacheEntry
	vmAgentMemCache                map[string]agentMemCacheEntry
	guestAgentUncertain            map[string]guestAgentUncertainCommands
	vmAgentMemInFlight             map[string]*guestMemoryFetch    // Guarded by rrdCacheMu; retained until the read returns, even after invalidation.
	vmFSInfoCache                  map[string]vmFSInfoCacheEntry   // Guarded by rrdCacheMu; completed get-fsinfo replies.
	removedDockerHosts             map[string]time.Time            // Track deliberately removed Docker hosts (ID -> removal time)
	dockerBlockedWithHostAgent     map[string]string               // Removed host agent ID -> ID its Docker host is blocked under
	dockerTokenBindings            map[string]string               // Track token ID -> Docker host identity bindings to enforce uniqueness
	dockerIdentityFlaps            map[string]*identityFlapTracker // Track per-host identity flapping (cloned VMs sharing machine-id)
	removedKubernetesClusters      map[string]time.Time            // Track deliberately removed Kubernetes clusters (ID -> removal time)
	kubernetesTokenBindings        map[string]string               // Track token ID -> agent ID bindings to enforce uniqueness
	removedHostAgents              map[string]time.Time            // Track deliberately removed host agents (ID -> removal time)
	hostTokenBindings              map[string]string               // Track tokenID:hostname -> host identity bindings
	hostIdentityFlaps              map[string]*identityFlapTracker // Track per-host-agent identity flapping (cloned machines sharing machine-id)
	hostCephClusters               map[string]string               // Track host agent ID -> the Ceph cluster it last reported
	hostReportApplyLocksMu         sync.Mutex
	hostReportApplyLocks           map[string]*hostReportApplyLock
	hostReportOrderMu              sync.Mutex
	hostReportOrders               map[string]hostReportOrder
	dockerCommands                 map[string]*dockerHostCommand
	dockerCommandIndex             map[string]string
	guestMetadataMu                sync.RWMutex
	guestMetadataCache             map[string]guestMetadataCacheEntry
	vmNICConfig                    vmNICConfigCache // Where each VM's network devices are plugged in; guards itself.
	guestMetadataLimiterMu         sync.Mutex
	guestMetadataLimiter           map[string]time.Time
	guestMetadataInFlight          map[string]*guestMetadataFetch // Guarded by guestMetadataLimiterMu; retained until fetch completion, even after invalidation.
	guestMetadataLastAccess        map[string]time.Time           // Guarded by guestMetadataLimiterMu; cache activity, never guest evidence.
	guestMetadataSlots             chan struct{}
	guestMetadataMinRefresh        time.Duration
	guestMetadataRefreshJitter     time.Duration
	guestMetadataRetryBackoff      time.Duration
	guestMetadataHoldDuration      time.Duration
	guestAgentWorkSlots            chan struct{}
	// Configurable guest agent timeouts (refs #592)
	guestAgentFSInfoTimeout   time.Duration
	guestAgentFSInfoCacheTTL  time.Duration // Zero reads filesystems on every poll.
	guestAgentNetworkTimeout  time.Duration
	guestAgentOSInfoTimeout   time.Duration
	guestAgentVersionTimeout  time.Duration
	guestAgentRetries         int
	guestAgentVMBudget        time.Duration
	executor                  PollExecutor
	breakerBaseRetry          time.Duration
	breakerMaxDelay           time.Duration
	breakerHalfOpenWindow     time.Duration
	instanceInfoCache         map[string]*instanceInfo
	pollStatusMap             map[string]*pollStatus
	dlqInsightMap             map[string]*dlqInsight
	nodeLastOnline            map[string]time.Time           // Track last time each node was seen online (for grace period)
	nodePendingUpdatesCache   map[string]pendingUpdatesCache // Cache pending updates per node (checked every 30 min)
	pveMembershipMisses       map[string]int                 // Consecutive authoritative membership absences by instance/node
	resourceStore             ResourceStoreInterface         // Optional unified resource store for polling optimization
	resourceWiringMu          sync.Mutex                     // Serializes dependency changes and their attachment effects, not provider/alert callbacks
	resourceWiringGeneration  atomic.Uint64                  // Store/provider binding captured by a refresh
	resourcePublishMu         sync.Mutex                     // Serializes full publications after provider collection
	readRefreshMu             sync.Mutex                     // Guards non-blocking background warm read refreshes
	readRefreshStopped        bool
	readRefreshInFlight       bool
	readRefreshWG             sync.WaitGroup
	supplementalProviders     map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider
	recoveryManager           *recoverymanager.Manager // Optional recovery store manager for backup rollups
	recoveryIngestMu          sync.Mutex
	recoveryIngestRunning     bool
	recoveryIngestPending     []recoveryIngestBatch
	recoveryIngestSteadyMu    sync.Mutex
	recoveryIngestSteady      map[recoveryIngestSteadyKey]*recoveryIngestSteadyState
	storagePollMu             sync.Mutex
	storagePollInFlight       map[string]bool
	mockMetricsCancel         context.CancelFunc
	mockMetricsWg             sync.WaitGroup
	mockHostAgentsMu          sync.Mutex
	mockDockerHosts           map[string]models.DockerHost
	mockFixtureRevision       uint64
	mockHostAgents            map[string]models.Host   // Fixture agents evaluated by the last mock alert pass
	mockModeFence             mockModeFence            // Keeps mode-dependent alert evaluations inside the epoch they read in
	mockModeAligned           bool                     // Mock mode the alerts and state belong to; guarded by mockModeSwitchMu
	mockModeSwitchesSeen      uint64                   // mockModeSwitchCount when they were last aligned; guarded by mockModeSwitchMu
	mockModeAlignedAtomic     atomic.Bool              // Lock-free mirror of mockModeAligned for snapshot provenance
	mockModeSwitchesAtomic    atomic.Uint64            // Lock-free mirror of mockModeSwitchesSeen for snapshot provenance
	retired                   atomic.Bool              // Set when retirement/stop begins so stale snapshots never certify live provenance
	testAfterProvenanceSample func()                   // Test-only hook invoked after capturing post-view provenance sample
	testBeforeStateReset      func()                   // Test-only hook invoked after first fence advance and before resetStateLocked
	dockerChecker             DockerChecker            // Optional Docker checker for LXC containers
	dockerCheckerConfiguredAt time.Time                // Last time the Docker checker was configured
	dockerCheckAllowedVMIDs   map[int]struct{}         // Optional VMID allowlist gating the LXC Docker socket probe; empty means all guests
	dockerInventoryCollector  DockerInventoryCollector // Optional Docker inventory collector for LXC containers
	// Consecutive Docker socket probe failures per container ID, so persistent
	// failures back off instead of re-running pct exec on every poll cycle.
	dockerProbeFailureMu sync.Mutex
	dockerProbeFailures  map[string]*dockerProbeFailureState
	// Dispatch time of the Docker probe/inventory command currently owning
	// each guest. A guest with a live claim is never re-probed, so overlapping
	// poll cycles (or cycles whose enrichment context expired while the agent
	// was still running the previous pct exec) cannot stack identical commands
	// on the Proxmox host (minipc probe-storm incident, 2026-08-20).
	dockerProbesInFlight map[string]time.Time
	// Consecutive Docker probe/inventory failures per Proxmox node on one
	// connection (dockerNodeProbeKey). Once a node accumulates enough
	// back-to-back failures the circuit breaker suspends all Docker command
	// dispatch to it, because the node itself (not one guest) is the likely
	// problem — e.g. pct exec crawling under NFS flapping.
	dockerNodeProbeFailures map[string]*dockerProbeFailureState
	// When each Docker host inside an LXC, by agent ID, first reported no
	// containers after having some. Cleared by any other report.
	dockerEmptyInventorySince map[string]time.Time
	// Nodes already logged as having no agent proven to run on them, so a skip
	// that repeats every poll logs once.
	dockerNodesWithoutProvenAgent map[string]struct{}
	// Agent profile cache to avoid disk I/O on every report (refs #1094)
	agentProfileCacheMu sync.RWMutex
	agentProfileCache   *agentProfileCacheEntry
	// Proxmox LXC filesystem cache: bounded pct df readings reported by an
	// agent securely linked to the node that owns each running container.
	proxmoxLXCFilesystemsMu    sync.RWMutex
	proxmoxLXCFilesystemsCache map[string]agentLXCFilesystemCacheEntry

	// Ceph reporters: the host agent whose reports currently write each
	// agent-reported Ceph cluster's global record. Keyed by lowercase cluster ID.
	cephAgentReportersMu sync.Mutex
	cephAgentReporters   map[string]cephAgentReporter

	// Cluster sensor cache: temperature data collected by an agent on one Proxmox
	// cluster node via SSH to its siblings. Keyed by lowercase node name.
	clusterSensorsMu    sync.RWMutex
	clusterSensorsCache map[string]clusterSensorsCacheEntry
	mockChartCacheMu    sync.RWMutex
	mockChartMapCache   map[mockChartMetricMapCacheKey]map[string][]MetricPoint
	// Commercial feature gate for monitoring-owned Pro behaviour (external
	// availability probes). Guarded by its own mutex so read-time derivations
	// that already hold m.mu can consult it without lock re-entrancy.
	licenseCheckerMu sync.RWMutex
	licenseChecker   func(feature string) bool

	// Unified metric sync replay guard. The sync runs on both ingest
	// boundaries and read-side registry rebuilds, so one observation is often
	// replayed many times between polls. Without this every replay re-writes
	// the same metrics row (an UPDATE in SQLite) and churns the WAL for no new
	// data, which is the dominant write amplification in #1966.
	unifiedMetricSyncMu   sync.Mutex
	unifiedMetricSyncLast map[unifiedMetricSampleKey]unifiedMetricSample

	// agentReportRefreshWindow folds accepted agent reports into at most one
	// canonical store refresh per window; zero refreshes on every report.
	agentReportRefreshWindow time.Duration
	agentReportRefresh       agentReportRefreshState
}

func (m *Monitor) setRuntimeContext(ctx context.Context, hub *websocket.Hub) {
	m.pveGuestPublicationMu.Lock()
	defer m.pveGuestPublicationMu.Unlock()
	m.pbsBackupPublicationMu.Lock()
	defer m.pbsBackupPublicationMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	for name := range m.pveGuestPolls {
		m.cancelPVEGuestPollLocked(name)
	}
	// A new runtime invalidates detached replication reads even when the old
	// caller has not yet canceled its parent context.
	for name, poll := range m.pveReplicationPolls {
		poll.cancel()
		delete(m.pveReplicationPolls, name)
	}
	for name := range m.pveBackupPolls {
		m.cancelPVEBackupPollLocked(name)
	}
	for name := range m.pbsBackupPollers {
		m.cancelPBSBackupPollLocked(name)
	}
	m.runtimeCtx = ctx
	m.wsHub = hub
}

func (m *Monitor) getRuntimeContext() context.Context {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.runtimeCtx
}

// clusterSensorsCacheEntry stores temperature data collected by a sibling agent via SSH.
type clusterSensorsCacheEntry struct {
	reporterID string // host agent that collected the reading over SSH
	nodeName   string // lowercase Proxmox node name the reading describes
	sensors    models.HostSensorSummary
	updatedAt  time.Time
}

// cephAgentReporter is the host agent holding one Ceph cluster's global record.
type cephAgentReporter struct {
	hostID     string
	reportedAt time.Time // the holder's last report of this cluster
}

type rrdMemCacheEntry struct {
	available uint64
	used      uint64
	total     uint64
	hasAvail  bool
	hasUsed   bool
	hasTotal  bool
	netIn     float64
	netOut    float64
	hasNetIn  bool
	hasNetOut bool
	fetchedAt time.Time
}

// pendingUpdatesCache caches apt pending updates count per node
type pendingUpdatesCache struct {
	count     int
	checkedAt time.Time
	deniedAt  time.Time // Retry clock only; never a successful observation.
	// refreshFailed means Proxmox listed nothing, but from lists it could not refresh.
	refreshFailed bool
}

// TTL for pending updates cache (30 minutes - balance between freshness and API load)
const pendingUpdatesCacheTTL = 30 * time.Minute

// agentProfileCacheEntry caches agent profiles and assignments to avoid disk I/O on every agent report.
// TTL is 60 seconds to balance freshness with performance.
type agentProfileCacheEntry struct {
	profiles    []models.AgentProfile
	assignments []models.AgentProfileAssignment
	loadedAt    time.Time
}

const agentProfileCacheTTL = 60 * time.Second

// shouldRunBackupPoll determines whether a backup polling cycle should execute.
// Returns whether polling should run, a human-readable skip reason, and the timestamp to record.
func (m *Monitor) shouldRunBackupPoll(last time.Time, now time.Time) (bool, string, time.Time) {
	if m == nil || m.config == nil {
		return false, "configuration unavailable", last
	}

	if !m.backupPollingEnabledSetting() {
		return false, "backup polling globally disabled", last
	}

	interval := m.backupPollingIntervalSetting()
	if interval > 0 {
		if !last.IsZero() && now.Sub(last) < interval {
			next := last.Add(interval)
			return false, fmt.Sprintf("next run scheduled for %s", next.Format(time.RFC3339)), last
		}
		return true, "", now
	}

	backupCycles := m.config.BackupPollingCycles
	if backupCycles <= 0 {
		backupCycles = 10
	}

	// Each connection polls on its own adaptive schedule, so it can go a long
	// time without running on a cycle that happens to be a multiple of
	// backupCycles. Measure the cycles from its own last backup poll instead.
	period := time.Duration(backupCycles) * m.effectivePVEPollingInterval()
	if last.IsZero() || now.Sub(last) >= period {
		return true, "", now
	}
	next := last.Add(period)
	return false, fmt.Sprintf("next run scheduled for %s", next.Format(time.RFC3339)), last
}

const (
	dockerConnectionPrefix           = "docker-"
	kubernetesConnectionPrefix       = "kubernetes-"
	hostConnectionPrefix             = "host-"
	dockerOfflineGraceMultiplier     = 4
	dockerMinimumHealthWindow        = 30 * time.Second
	dockerMaximumHealthWindow        = 10 * time.Minute
	kubernetesOfflineGraceMultiplier = 4
	kubernetesMinimumHealthWindow    = 30 * time.Second
	kubernetesMaximumHealthWindow    = 10 * time.Minute
	hostOfflineGraceMultiplier       = 6
	hostMinimumHealthWindow          = 60 * time.Second
	hostMaximumHealthWindow          = 10 * time.Minute
	nodeOfflineGracePeriod           = 60 * time.Second // Grace period before marking Proxmox nodes offline
	nodeRRDCacheTTL                  = 30 * time.Second
	nodeRRDRequestTimeout            = 2 * time.Second
	// Proxmox keeps returning rows for the whole hour after a node stops
	// writing statistics, with the values left out. Samples this much older
	// than the newest row no longer describe the node.
	nodeRRDMaxSampleAge = 5 * time.Minute
)

type taskOutcome struct {
	success    bool
	transient  bool
	err        error
	recordedAt time.Time
}

func nodeRRDCacheKey(instanceName, nodeName string) string {
	return instanceName + "/" + nodeName
}

func (m *Monitor) getNodeRRDMetrics(ctx context.Context, client PVEClientInterface, instanceName, nodeName string) (rrdMemCacheEntry, error) {
	if client == nil || nodeName == "" {
		return rrdMemCacheEntry{}, fmt.Errorf("invalid arguments for RRD lookup")
	}

	now := time.Now()
	cacheKey := nodeRRDCacheKey(instanceName, nodeName)

	m.rrdCacheMu.RLock()
	if entry, ok := m.nodeRRDMemCache[cacheKey]; ok && now.Sub(entry.fetchedAt) < nodeRRDCacheTTL {
		m.rrdCacheMu.RUnlock()
		return entry, nil
	}
	m.rrdCacheMu.RUnlock()

	requestCtx, cancel := context.WithTimeout(ctx, nodeRRDRequestTimeout)
	defer cancel()

	points, err := client.GetNodeRRDData(requestCtx, nodeName, "hour", "AVERAGE", []string{"memavailable", "memused", "memtotal", "netin", "netout"})
	if err != nil {
		return rrdMemCacheEntry{}, err
	}

	var memAvailable uint64
	var memUsed uint64
	var memTotal uint64
	var hasAvail bool
	var hasUsed bool
	var hasTotal bool
	var netIn float64
	var netOut float64
	var hasNetIn bool
	var hasNetOut bool

	for i := len(points) - 1; i >= 0; i-- {
		point := points[i]
		// Age is measured against the reply's own newest row, so a clock
		// difference between Pulse and the node does not matter.
		if points[len(points)-1].Time-point.Time > int64(nodeRRDMaxSampleAge/time.Second) {
			break
		}

		if !hasTotal && point.MemTotal != nil && !math.IsNaN(*point.MemTotal) && !math.IsInf(*point.MemTotal, 0) && *point.MemTotal > 0 && *point.MemTotal <= math.MaxUint64 {
			memTotal = uint64(math.Round(*point.MemTotal))
			hasTotal = true
		}

		if !hasAvail && point.MemAvailable != nil && !math.IsNaN(*point.MemAvailable) && !math.IsInf(*point.MemAvailable, 0) && *point.MemAvailable >= 0 && *point.MemAvailable <= math.MaxUint64 {
			memAvailable = uint64(math.Round(*point.MemAvailable))
			hasAvail = true
		}

		if !hasUsed && point.MemUsed != nil && !math.IsNaN(*point.MemUsed) && !math.IsInf(*point.MemUsed, 0) && *point.MemUsed >= 0 && *point.MemUsed <= math.MaxUint64 {
			memUsed = uint64(math.Round(*point.MemUsed))
			hasUsed = true
		}

		if !hasNetIn && point.NetIn != nil && !math.IsNaN(*point.NetIn) && !math.IsInf(*point.NetIn, 0) {
			netIn = *point.NetIn
			hasNetIn = true
		}
		if !hasNetOut && point.NetOut != nil && !math.IsNaN(*point.NetOut) && !math.IsInf(*point.NetOut, 0) {
			netOut = *point.NetOut
			hasNetOut = true
		}
	}

	if memTotal > 0 {
		if memAvailable > memTotal {
			memAvailable = 0
			hasAvail = false
		}
		if memUsed > memTotal {
			memUsed = 0
			hasUsed = false
		}
	}

	if !hasAvail && !hasUsed && !hasNetIn && !hasNetOut {
		return rrdMemCacheEntry{}, fmt.Errorf("rrd node metrics not present")
	}

	entry := rrdMemCacheEntry{
		available: memAvailable,
		used:      memUsed,
		total:     memTotal,
		hasAvail:  hasAvail,
		hasUsed:   hasUsed,
		hasTotal:  hasTotal,
		netIn:     netIn,
		netOut:    netOut,
		hasNetIn:  hasNetIn,
		hasNetOut: hasNetOut,
		fetchedAt: now,
	}

	m.rrdCacheMu.Lock()
	if m.nodeRRDMemCache == nil {
		m.nodeRRDMemCache = make(map[string]rrdMemCacheEntry)
	}
	m.nodeRRDMemCache[cacheKey] = entry
	m.rrdCacheMu.Unlock()

	return entry, nil
}

// RemoveDockerHost removes a docker host from the shared state and clears related alerts.
func (m *Monitor) GetConnectionStatuses() map[string]bool {
	if m == nil {
		return map[string]bool{}
	}

	if mock.IsMockEnabled() {
		statuses := make(map[string]bool)
		state := mock.CurrentFixtureGraph().State
		for _, node := range state.Nodes {
			key := "pve-" + node.Name
			statuses[key] = strings.ToLower(node.Status) == "online"
			if node.Host != "" {
				statuses[node.Host] = strings.ToLower(node.Status) == "online"
			}
		}
		for _, pbsInst := range state.PBSInstances {
			key := "pbs-" + pbsInst.Name
			statuses[key] = strings.ToLower(pbsInst.Status) != "offline"
			if pbsInst.Host != "" {
				statuses[pbsInst.Host] = strings.ToLower(pbsInst.Status) != "offline"
			}
		}
		for _, pmgInst := range state.PMGInstances {
			key := "pmg-" + pmgInst.Name
			statuses[key] = strings.ToLower(pmgInst.Status) != "offline"
			if pmgInst.Host != "" {
				statuses[pmgInst.Host] = strings.ToLower(pmgInst.Status) != "offline"
			}
		}

		for _, dockerHost := range state.DockerHosts {
			key := dockerConnectionPrefix + dockerHost.ID
			statuses[key] = strings.ToLower(dockerHost.Status) == "online"
		}
		return statuses
	}

	statuses := make(map[string]bool)
	for _, provider := range m.pollProviderSnapshotWithBuiltins() {
		for key, connected := range m.providerConnectionStatuses(provider) {
			if strings.TrimSpace(key) == "" {
				continue
			}
			statuses[key] = connected
		}
	}
	return statuses
}

// checkContainerizedTempMonitoring logs a security warning if Pulse is running
// in a container with SSH-based temperature monitoring enabled
func checkContainerizedTempMonitoring() {
	// Check if running in container
	isContainer := os.Getenv("PULSE_DOCKER") == "true" || system.InContainer()
	if !isContainer {
		return
	}

	// Check if SSH keys exist (indicates temperature monitoring is configured)
	homeDir := os.Getenv("HOME")
	if homeDir == "" {
		homeDir = "/home/pulse"
	}
	sshKeyPath := homeDir + "/.ssh/id_ed25519"
	if _, err := os.Stat(sshKeyPath); err != nil {
		// No SSH key found, temperature monitoring not configured
		return
	}

	// Log warning
	log.Warn().
		Msg("SECURITY NOTICE: Pulse is running in a container with SSH-based temperature monitoring enabled. " +
			"SSH private keys are stored inside the container, which could be a security risk if the container is compromised. " +
			"Future versions will use agent-based architecture for better security. " +
			"See documentation for hardening recommendations.")
}

// New creates a new Monitor instance
func New(cfg *config.Config) (*Monitor, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config cannot be nil")
	}

	hostContinuityStore := config.NewHostContinuityStore(cfg.DataPath, nil)
	if err := hostContinuityStore.LoadError(); err != nil {
		return nil, fmt.Errorf("load host continuity lifecycle journal: %w", err)
	}
	dockerReportOrderStore := config.NewDockerReportOrderStore(cfg.DataPath, nil)
	if err := dockerReportOrderStore.LoadError(); err != nil {
		return nil, fmt.Errorf("load Docker report order journal: %w", err)
	}
	// An unreadable record only loses carried PBS job failures; PBS reports
	// them again on the jobs' next runs, so it never blocks startup.
	pbsJobFailureStore := config.NewPBSJobFailureStore(cfg.DataPath, nil)

	// Queued deliveries can run before a router exists. Restore the instance
	// policy before creating workers, including for tenant persistence paths.
	// An unreadable policy must not turn accepted work into a terminal failure.
	notificationPersistence := config.NewConfigPersistence(cfg.DataPath)
	notificationSystemPersistence := notificationPersistence
	if sharedDir := notificationPersistence.SharedInstallationDataDir(); sharedDir != notificationPersistence.GetConfigDir() {
		notificationSystemPersistence = config.NewConfigPersistence(sharedDir)
	}
	var notificationRestoreErr error
	notificationSystemSettings, notificationSettingsErr := notificationSystemPersistence.LoadSystemSettings()
	if notificationSettingsErr != nil {
		notificationRestoreErr = fmt.Errorf("load notification system settings: %w", notificationSettingsErr)
	}
	notificationPrivateCIDRs := ""
	notificationPublicURL := cfg.PublicURL
	if notificationSystemSettings != nil {
		notificationPrivateCIDRs = notificationSystemSettings.WebhookAllowedPrivateCIDRs
		if !cfg.EnvOverrides["publicURL"] && notificationSystemSettings.PublicURL != "" {
			notificationPublicURL = notificationSystemSettings.PublicURL
		}
	}
	notificationPrivateNetworks, notificationPolicyErr := notifications.ParseAllowedPrivateCIDRs(notificationPrivateCIDRs)
	if notificationPolicyErr != nil {
		notificationRestoreErr = stderrors.Join(notificationRestoreErr, fmt.Errorf("load notification private CIDR policy: %w", notificationPolicyErr))
	}

	// Restore the complete destination inventory before constructing any worker
	// or live callback owner. A read failure holds delivery and fences inventory
	// reads/writes while monitoring continues; it never means removal.
	savedEmail, err := notificationPersistence.LoadEmailConfig()
	if err != nil {
		notificationRestoreErr = stderrors.Join(notificationRestoreErr, fmt.Errorf("load saved email destinations: %w", err))
	}
	savedApprise, err := notificationPersistence.LoadAppriseConfig()
	if err != nil {
		notificationRestoreErr = stderrors.Join(notificationRestoreErr, fmt.Errorf("load saved Apprise destinations: %w", err))
	}
	if err := notificationPersistence.MigrateWebhooksIfNeeded(); err != nil {
		notificationRestoreErr = stderrors.Join(notificationRestoreErr, fmt.Errorf("migrate saved webhook destinations: %w", err))
	}
	savedWebhooks, err := notificationPersistence.LoadWebhooks()
	if err != nil {
		notificationRestoreErr = stderrors.Join(notificationRestoreErr, fmt.Errorf("load saved webhook destinations: %w", err))
	}
	// Older versions accepted duplicate supplied IDs. Do not turn readable
	// legacy inventory into a whole-monitor startup outage. New creation/import
	// boundaries validate before committing a replacement inventory.

	// Initialize temperature collector with sensors SSH key
	// Will use root user for now - can be made configurable later
	homeDir := os.Getenv("HOME")
	if homeDir == "" {
		homeDir = "/home/pulse"
	}
	sshKeyPath := filepath.Join(homeDir, ".ssh/id_ed25519_sensors")
	tempCollector := NewTemperatureCollectorWithPort("root", sshKeyPath, cfg.SSHPort)

	// Security warning if running in container with SSH temperature monitoring
	checkContainerizedTempMonitoring()

	stalenessTracker := NewStalenessTracker(getPollMetrics())
	stalenessTracker.SetBounds(cfg.AdaptivePollingBaseInterval, cfg.AdaptivePollingMaxInterval)
	taskQueue := NewTaskQueue()
	deadLetterQueue := NewTaskQueue()
	breakers := make(map[string]*circuitBreaker)
	failureCounts := make(map[string]int)
	lastOutcome := make(map[string]taskOutcome)
	backoff := backoffConfig{
		Initial:    5 * time.Second,
		Multiplier: 2,
		Jitter:     0.2,
		Max:        maxPollRetryDelay,
	}

	if cfg.AdaptivePollingEnabled && cfg.AdaptivePollingMaxInterval > 0 && cfg.AdaptivePollingMaxInterval <= 15*time.Second {
		backoff.Initial = 750 * time.Millisecond
		backoff.Max = 6 * time.Second
	}

	var scheduler *AdaptiveScheduler
	if cfg.AdaptivePollingEnabled {
		scheduler = NewAdaptiveScheduler(SchedulerConfig{
			BaseInterval: cfg.AdaptivePollingBaseInterval,
			MinInterval:  cfg.AdaptivePollingMinInterval,
			MaxInterval:  cfg.AdaptivePollingMaxInterval,
		}, stalenessTracker, nil, nil)
	}

	minRefresh := cfg.GuestMetadataMinRefreshInterval
	if minRefresh <= 0 {
		minRefresh = config.DefaultGuestMetadataMinRefresh
	}
	jitter := cfg.GuestMetadataRefreshJitter
	if jitter < 0 {
		jitter = 0
	}
	retryBackoff := cfg.GuestMetadataRetryBackoff
	if retryBackoff <= 0 {
		retryBackoff = config.DefaultGuestMetadataRetryBackoff
	}
	concurrency := cfg.GuestMetadataMaxConcurrent
	if concurrency <= 0 {
		concurrency = config.DefaultGuestMetadataMaxConcurrent
	}
	holdDuration := defaultGuestMetadataHold

	// Load guest agent timeout configuration from environment variables (refs #592)
	guestAgentFSInfoTimeout := parsePositiveDurationEnv("GUEST_AGENT_FSINFO_TIMEOUT", defaultGuestAgentFSInfoTimeout)
	guestAgentNetworkTimeout := parsePositiveDurationEnv("GUEST_AGENT_NETWORK_TIMEOUT", defaultGuestAgentNetworkTimeout)
	guestAgentOSInfoTimeout := parsePositiveDurationEnv("GUEST_AGENT_OSINFO_TIMEOUT", defaultGuestAgentOSInfoTimeout)
	guestAgentVersionTimeout := parsePositiveDurationEnv("GUEST_AGENT_VERSION_TIMEOUT", defaultGuestAgentVersionTimeout)
	guestAgentRetries := parseNonNegativeIntEnv("GUEST_AGENT_RETRIES", defaultGuestAgentRetries)
	guestAgentVMBudget := parseDurationEnv("GUEST_AGENT_VM_BUDGET", 0)
	guestAgentVMMaxConcurrent := parseNonNegativeIntEnv("GUEST_AGENT_VM_MAX_CONCURRENT", defaultGuestAgentVMMaxConcurrent)

	// Initialize persistent metrics store (SQLite) with configurable retention
	var metricsStore *metrics.Store
	metricsStoreConfig := metrics.DefaultConfig(cfg.DataPath)
	if strings.TrimSpace(cfg.MetricsDBPath) != "" {
		metricsStoreConfig.DBPath = cfg.MetricsDBPath
	}
	if cfg.MetricsRollupInterval > 0 {
		metricsStoreConfig.RollupInterval = cfg.MetricsRollupInterval
	}
	// Override retention settings from config (allows tier-based pricing in future)
	if cfg.MetricsRetentionRawHours > 0 {
		metricsStoreConfig.RetentionRaw = time.Duration(cfg.MetricsRetentionRawHours) * time.Hour
	}
	if cfg.MetricsRetentionMinuteHours > 0 {
		metricsStoreConfig.RetentionMinute = time.Duration(cfg.MetricsRetentionMinuteHours) * time.Hour
	}
	if cfg.MetricsRetentionHourlyDays > 0 {
		metricsStoreConfig.RetentionHourly = time.Duration(cfg.MetricsRetentionHourlyDays) * 24 * time.Hour
	}
	if cfg.MetricsRetentionDailyDays > 0 {
		metricsStoreConfig.RetentionDaily = time.Duration(cfg.MetricsRetentionDailyDays) * 24 * time.Hour
	}

	// In mock mode, extend hourly/daily retention to 90 days so seeded mock
	// backfill (daily tier 30d, hourly tier 7d — see mockStoreSeedPlans)
	// outlives its windows. Raw and minute tiers keep production defaults —
	// the minute seed window (24h) matches the default retention, and short
	// raw retention keeps live mock ticks from bloating the DB (the old
	// 90-day raw retention caused metrics.db to grow to ~2 GB).
	if mock.IsMockEnabled() {
		metricsStoreConfig.WriteBufferSize = 2000
		metricsStoreConfig.RetentionHourly = 90 * 24 * time.Hour
		metricsStoreConfig.RetentionDaily = 90 * 24 * time.Hour
	}
	ms, err := metrics.NewStore(metricsStoreConfig)
	if err != nil {
		// Do not automatically delete the DB on error, as it causes data loss on transient errors (e.g. locks).
		// If the DB is truly corrupted, the user should manually remove it.
		log.Error().Err(err).Msg("failed to initialize persistent metrics store - continuing without metrics persistence")
	} else {
		if mock.IsMockEnabled() {
			ms.SetMaxOpenConns(10)
		}
		metricsStore = ms
		log.Info().
			Str("path", metricsStoreConfig.DBPath).
			Dur("retentionRaw", metricsStoreConfig.RetentionRaw).
			Dur("retentionMinute", metricsStoreConfig.RetentionMinute).
			Dur("retentionHourly", metricsStoreConfig.RetentionHourly).
			Dur("retentionDaily", metricsStoreConfig.RetentionDaily).
			Msg("Persistent metrics store initialized with configurable retention")
	}

	incidentStore := memory.NewIncidentStore(memory.IncidentStoreConfig{
		DataDir: cfg.DataPath,
	})

	// One read decides the alert restore and records the mode it belongs to,
	// so Start can tell whether a mock-mode switch landed in between. The
	// count is read first: a switch flips the flag before it counts, so one
	// that overlaps these reads leaves a stale count, never a stale mode.
	switchesSeen := mockModeSwitchCount.Load()
	builtInMockMode := mock.IsMockEnabled()
	m := &Monitor{
		config:                     cfg,
		state:                      models.NewState(),
		agentReportRefreshWindow:   agentReportRefreshInterval,
		pveClients:                 make(map[string]PVEClientInterface),
		pbsClients:                 make(map[string]*pbs.Client),
		pmgClients:                 make(map[string]*pmg.Client),
		availabilityStatuses:       make(map[string]AvailabilityProbeStatus),
		availabilityByLocation:     make(map[string]map[string]AvailabilityProbeStatus),
		availabilityProbeTrackers:  make(map[string]availabilityProbeAssignmentTracker),
		availabilityPushStates:     make(map[string]availabilityPushState),
		pollProviders:              make(map[InstanceType]PollProvider),
		pollMetrics:                getPollMetrics(),
		scheduler:                  scheduler,
		stalenessTracker:           stalenessTracker,
		taskQueue:                  taskQueue,
		pollTimeout:                derivePollTimeout(cfg),
		deadLetterQueue:            deadLetterQueue,
		circuitBreakers:            breakers,
		failureCounts:              failureCounts,
		lastOutcome:                lastOutcome,
		backoffCfg:                 backoff,
		rng:                        rand.New(rand.NewSource(time.Now().UnixNano())),
		maxRetryAttempts:           5,
		tempCollector:              tempCollector,
		guestMetadataStore:         config.NewGuestMetadataStore(cfg.DataPath, nil),
		dockerMetadataStore:        config.NewDockerMetadataStore(cfg.DataPath, nil),
		dockerReportOrderStore:     dockerReportOrderStore,
		kubernetesReportOwnerStore: config.NewKubernetesReportOwnerStore(cfg.DataPath, nil),
		pbsJobFailureStore:         pbsJobFailureStore,
		hostMetadataStore:          config.NewHostMetadataStore(cfg.DataPath, nil),
		hostContinuityStore:        hostContinuityStore,
		startTime:                  time.Now(),
		rateTracker:                NewRateTracker(),
		metricsHistory:             NewMetricsHistory(1000, 24*time.Hour), // Keep up to 1000 points (~8h @ 30s)
		metricsStore:               metricsStore,                          // Persistent SQLite storage
		alertManager:               alerts.NewManagerWithDataDir(cfg.DataPath, alertManagerRestoreOptions(builtInMockMode)...),
		mockModeAligned:            builtInMockMode,
		mockModeSwitchesSeen:       switchesSeen,
		incidentStore:              incidentStore,
		notificationMgr:            notifications.NewNotificationManagerWithDeferredQueue(notificationPublicURL, cfg.DataPath),
		deadMan:                    newDeadManRuntime(config.ResolveRuntimeDataDir(cfg.DataPath)),
		configPersist:              notificationPersistence,
		discoveryService:           nil, // Will be initialized in Start()
		authFailures:               make(map[string]int),
		lastAuthAttempt:            make(map[string]time.Time),
		lastClusterCheck:           make(map[string]time.Time),
		lastPhysicalDiskPoll:       make(map[string]time.Time),
		lastPVEBackupPoll:          make(map[string]time.Time),
		vzdumpJobTaskCache:         make(map[string]vzdumpJobTaskCacheEntry),
		lastPBSBackupPoll:          make(map[string]time.Time),
		pveBackupInventoryReady:    make(map[string]map[string]bool),
		pveBackupTemplateSubjects:  make(map[string]map[string]struct{}),
		backupPermissionWarnings:   make(map[string]string),
		persistence:                config.NewConfigPersistence(cfg.DataPath),
		pbsBackupPollers:           make(map[string]*pbsBackupPoll),
		pbsBackupCacheReads:        make(map[string]map[pbsBackupGroupKey]pbsBackupCacheRead),
		nodeSnapshots:              make(map[string]NodeMemorySnapshot),
		guestSnapshots:             make(map[string]GuestMemorySnapshot),
		nodeRRDMemCache:            make(map[string]rrdMemCacheEntry),
		vmAgentMemCache:            make(map[string]agentMemCacheEntry),
		vmFSInfoCache:              make(map[string]vmFSInfoCacheEntry),
		removedDockerHosts:         make(map[string]time.Time),
		dockerTokenBindings:        make(map[string]string),
		dockerIdentityFlaps:        make(map[string]*identityFlapTracker),
		removedKubernetesClusters:  make(map[string]time.Time),
		kubernetesTokenBindings:    make(map[string]string),
		removedHostAgents:          make(map[string]time.Time),
		hostTokenBindings:          make(map[string]string),
		hostIdentityFlaps:          make(map[string]*identityFlapTracker),
		hostCephClusters:           make(map[string]string),
		hostReportApplyLocks:       make(map[string]*hostReportApplyLock),
		hostReportOrders:           make(map[string]hostReportOrder),
		clusterSensorsCache:        make(map[string]clusterSensorsCacheEntry),
		proxmoxLXCFilesystemsCache: make(map[string]agentLXCFilesystemCacheEntry),
		dockerCommands:             make(map[string]*dockerHostCommand),
		dockerCommandIndex:         make(map[string]string),
		guestMetadataCache:         make(map[string]guestMetadataCacheEntry),
		guestMetadataLimiter:       make(map[string]time.Time),
		guestMetadataLastAccess:    make(map[string]time.Time),
		guestMetadataMinRefresh:    minRefresh,
		guestMetadataRefreshJitter: jitter,
		guestMetadataRetryBackoff:  retryBackoff,
		guestMetadataHoldDuration:  holdDuration,
		guestAgentFSInfoTimeout:    guestAgentFSInfoTimeout,
		guestAgentFSInfoCacheTTL:   vmFSInfoCacheTTL,
		guestAgentNetworkTimeout:   guestAgentNetworkTimeout,
		guestAgentOSInfoTimeout:    guestAgentOSInfoTimeout,
		guestAgentVersionTimeout:   guestAgentVersionTimeout,
		guestAgentRetries:          guestAgentRetries,
		guestAgentVMBudget:         guestAgentVMBudget,
		instanceInfoCache:          make(map[string]*instanceInfo),
		pollStatusMap:              make(map[string]*pollStatus),
		dlqInsightMap:              make(map[string]*dlqInsight),
		nodeLastOnline:             make(map[string]time.Time),
		nodePendingUpdatesCache:    make(map[string]pendingUpdatesCache),
		pveMembershipMisses:        make(map[string]int),
		supplementalProviders:      make(map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider),
	}

	m.mockModeAlignedAtomic.Store(builtInMockMode)
	m.mockModeSwitchesAtomic.Store(switchesSeen)
	m.breakerBaseRetry = 5 * time.Second
	m.breakerMaxDelay = maxPollRetryDelay
	m.breakerHalfOpenWindow = 30 * time.Second

	if cfg.AdaptivePollingEnabled && cfg.AdaptivePollingMaxInterval > 0 && cfg.AdaptivePollingMaxInterval <= 15*time.Second {
		m.breakerBaseRetry = 2 * time.Second
		m.breakerMaxDelay = 10 * time.Second
		m.breakerHalfOpenWindow = 2 * time.Second
	}

	m.executor = newRealExecutor(m)
	if queue := m.notificationMgr.GetQueue(); queue != nil {
		queue.SetDeliveryHealthChangedCallback(m.reconcileNotificationDelivery)
	}
	m.hydrateRemovedHostAgents(time.Now().UTC())
	m.alertManager.SetBackupIntentContextResolver(m.resolveBackupIntentContext)
	m.alertManager.SetMetricWindowProvider(m.metricWindowPoints)
	m.alertManager.SetNodeDisksUnpolledResolver(m.nodeDisksUnpolled)
	// Finish startup configuration mutations before publishing the monitor to
	// API handlers. Start runs asynchronously for tenants, so consolidation
	// there can race with auto-registration on this same configuration pointer.
	// Build caches and clients from the consolidated inventory as well.
	m.consolidateDuplicateClusters()
	m.registerBuiltInPollProviders()
	m.restoreAvailabilityPushStates()
	m.mockModeFence.resetForInitialWiring()
	m.buildInstanceInfoCache(cfg)

	// Initialize state with config values
	m.state.TemperatureMonitoringEnabled = cfg.TemperatureMonitoringEnabled

	if m.pollMetrics != nil {
		m.pollMetrics.ResetQueueDepth(0)
	}

	if notificationRestoreErr != nil {
		m.notificationMgr.HoldIncompleteConfiguration(notificationRestoreErr)
		log.Error().Err(notificationRestoreErr).Msg("Notification delivery held because saved configuration is unavailable")
	}

	// Load saved configurations
	if alertConfig, err := m.configPersist.LoadAlertConfig(); err == nil {
		m.alertManager.AwaitResourceIntentIdentityResolver()
		m.alertManager.UpdateConfig(*alertConfig)
		// Apply schedule settings to notification manager
		m.notificationMgr.SetEnabled(alertConfig.Enabled && alertConfig.ActivationState == alerts.ActivationActive)
		m.notificationMgr.SetCooldown(alertConfig.Schedule.Cooldown)
		m.notificationMgr.SetGroupingConfig(
			alertConfig.Schedule.Grouping.Enabled,
			alertConfig.Schedule.Grouping.Window,
			alertConfig.Schedule.Grouping.ByNode,
			alertConfig.Schedule.Grouping.ByGuest,
		)
		m.notificationMgr.SetInitialNotifyTarget(alertConfig.Schedule.InitialNotify)
		m.notificationMgr.SetNotifyOnResolve(alertConfig.Schedule.NotifyOnResolve)
	} else {
		log.Warn().Err(err).Msg("failed to load alert configuration")
	}
	if intentPolicies, err := m.configPersist.LoadAlertIntentPolicies(); err == nil {
		if err := m.alertManager.LoadIntentPolicies(*intentPolicies); err != nil {
			log.Warn().Err(err).Msg("failed to install alert intent policies")
		}
	} else {
		log.Warn().Err(err).Msg("failed to load alert intent policies")
	}

	if notificationRestoreErr == nil {
		if err := m.notificationMgr.SetEmailConfig(*savedEmail); err != nil {
			notificationRestoreErr = fmt.Errorf("restore email destination authority: %w", err)
			m.notificationMgr.HoldStorageAuthority(notificationRestoreErr)
			log.Error().Err(notificationRestoreErr).Msg("Notification delivery held because storage authority could not be restored")
		}
	}

	if concurrency > 0 {
		m.guestMetadataSlots = make(chan struct{}, concurrency)
	}
	if guestAgentVMMaxConcurrent > 0 {
		m.guestAgentWorkSlots = make(chan struct{}, guestAgentVMMaxConcurrent)
	}

	if notificationRestoreErr == nil {
		if err := m.notificationMgr.SetAppriseConfig(*savedApprise); err != nil {
			notificationRestoreErr = fmt.Errorf("restore Apprise destination authority: %w", err)
			m.notificationMgr.HoldStorageAuthority(notificationRestoreErr)
			log.Error().Err(notificationRestoreErr).Msg("Notification delivery held because storage authority could not be restored")
		}
	}

	if deadManConfig, err := m.configPersist.LoadDeadManConfig(); err == nil {
		m.deadManConfig = *deadManConfig
	} else {
		m.deadManConfigLoadErr = err
		log.Warn().Err(err).Msg("failed to load dead-man configuration")
	}

	if notificationRestoreErr == nil {
		for _, webhook := range savedWebhooks {
			m.notificationMgr.AddWebhook(webhook)
		}
	}

	// The queue worker starts with the manager but has no processor until all
	// saved destinations and shared delivery policy are installed. A router
	// may not exist yet, so its later settings refresh cannot own this boundary.
	m.notificationMgr.ApplyAllowedPrivateCIDRs(notificationPrivateCIDRs, notificationPrivateNetworks)
	m.notificationMgr.SetQuietHoursPolicyProvider(m.alertManager.QuietHoursNotificationPolicy)
	m.notificationMgr.SetAlertHoldProvider(m.alertManager.HoldNotification)
	m.notificationMgr.SetOccurrenceLifecycleProvider(m.alertManager.NotificationOccurrenceLifecycle)
	if notificationRestoreErr == nil {
		if err := m.notificationMgr.StartQueueProcessingWithConfiguration(true); err != nil {
			notificationRestoreErr = fmt.Errorf("restore notification destination authority: %w", err)
			m.notificationMgr.HoldStorageAuthority(notificationRestoreErr)
			log.Error().Err(notificationRestoreErr).Msg("Notification delivery held because storage authority could not be restored")
		}
	}

	// In mock mode the canonical sampler owns demo chart history by default.
	// Support-only hybrid runs can opt back into real client initialization.
	mockEnabled := mock.IsMockEnabled()
	if mockEnabled && !keepRealPollingInMockMode() {
		log.Info().Msg("mock mode enabled - real client initialization disabled")
	} else {
		m.initPVEClients(cfg)
		m.initPBSClients(cfg)
		m.initPMGClients(cfg)
	}

	// Initialize state stats
	m.state.Stats = models.Stats{
		StartTime: m.startTime,
		Version:   "2.0.0-go",
	}

	// Agent endpoints can receive reports as soon as New returns, before the
	// monitoring loop goroutine reaches Start. Wire external alert delivery now
	// so a first startup observation cannot create an active alert without also
	// reaching notifications. Start rewires the escalation callback with its
	// WebSocket hub and installs lifecycle projection handling.
	m.wireExternalAlertCallbacks(nil)
	m.resolveRemovedConnectionAlerts(cfg)

	return m, nil
}

// SetExecutor allows tests to override the poll executor; passing nil restores the default executor.
func (m *Monitor) SetExecutor(exec PollExecutor) {
	if m == nil {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if exec == nil {
		m.executor = newRealExecutor(m)
		return
	}

	m.executor = exec
}

func (m *Monitor) buildInstanceInfoCache(cfg *config.Config) {
	_ = cfg
	m.refreshInstanceInfoCacheFromProviders()
}

func (m *Monitor) getExecutor() PollExecutor {
	m.mu.RLock()
	exec := m.executor
	m.mu.RUnlock()
	return exec
}

func clampInterval(value, min, max time.Duration) time.Duration {
	if value <= 0 {
		return min
	}
	if min > 0 && value < min {
		return min
	}
	if max > 0 && value > max {
		return max
	}
	return value
}

func (m *Monitor) effectivePVEPollingInterval() time.Duration {
	if m == nil {
		return effectivePVEPollingIntervalForConfig(nil)
	}
	return effectivePVEPollingIntervalForConfig(m.config)
}

func (m *Monitor) fixedIntervalForInstance(instanceType InstanceType, instanceName string) time.Duration {
	if provider, ok := m.getPollProvider(instanceType).(FixedIntervalPollProvider); ok && provider != nil {
		return provider.FixedInstanceInterval(m, instanceName)
	}
	return 0
}

func (m *Monitor) baseIntervalForInstanceType(instanceType InstanceType) time.Duration {
	if provider := m.getPollProvider(instanceType); provider != nil {
		if interval := provider.BaseInterval(m); interval > 0 {
			return interval
		}
	}

	if m == nil || m.config == nil {
		return DefaultSchedulerConfig().BaseInterval
	}

	switch instanceType {
	case InstanceTypePVE:
		return m.effectivePVEPollingInterval()
	case InstanceTypePBS:
		return clampInterval(m.pbsPollingIntervalSetting(), 10*time.Second, time.Hour)
	case InstanceTypePMG:
		return clampInterval(m.pmgPollingIntervalSetting(), 10*time.Second, time.Hour)
	default:
		base := m.config.AdaptivePollingBaseInterval
		if base <= 0 {
			base = DefaultSchedulerConfig().BaseInterval
		}
		return clampInterval(base, time.Second, 0)
	}
}

// Start begins the monitoring loop
func (m *Monitor) Start(ctx context.Context, wsHub *websocket.Hub) {
	pollingInterval := m.effectivePVEPollingInterval()
	log.Info().
		Dur("pollingInterval", pollingInterval).
		Msg("Starting monitoring loop")

	m.setRuntimeContext(ctx, wsHub)
	// Router attachment can start history replay before Start. Tenant teardown
	// must not observe this runtime as finished while that writer still owns
	// the canonical history or its durable replay watermark.
	defer m.stopAlertProjectionCatchUp()
	defer m.stopMockMetricsSampler()

	// Best-effort startup cleanup: when direct PBS is configured, remove legacy
	// PVE-proxied PBS backup points to prevent duplicate recovery entries.
	m.purgeStalePVEPBSBackupsBestEffort(ctx)

	// From here every mock-mode switch reaches this monitor. The sampler or
	// discovery is chosen while no switch can run, so a switch cannot land
	// between reading the mode and starting the runtime for it.
	leaveMockModeSwitches := m.joinMockModeSwitches(func(mockEnabled bool) {
		m.startModeRuntime(ctx, wsHub, mockEnabled)
	})
	defer leaveMockModeSwitches()

	// Tenant deletion waits for Start to return before closing stores and
	// removing the data directory. Alert passes must belong to that same
	// lifetime: detached mock checks can otherwise keep writing alert files
	// after the monitoring loop has reported completion.
	var alertChecks sync.WaitGroup
	defer alertChecks.Wait()
	startAlertCheck := func(check func()) {
		if ctx.Err() != nil {
			return
		}
		alertChecks.Go(func() {
			if ctx.Err() == nil {
				check()
			}
		})
	}

	// Set up alert callbacks. Projection replay is deliberately absent here:
	// the canonical resource store is not attached yet, so a replay now could
	// not advance the durable watermark and would walk the same events again
	// at the SetResourceStore boundary, which owns the single scheduled
	// catch-up pass.
	m.alertManager.SubscribeLifecycleCallback(m.handleAlertLifecycleEvent)
	m.wireExternalAlertCallbacks(wsHub)
	m.markDeadManMonitoringProgress(time.Now().UTC())
	if m.deadMan != nil {
		m.deadManConfigMu.RLock()
		if m.deadManConfigLoadErr != nil {
			m.deadMan.alertProjection.raise(alerts.SystemAlertInput{
				Type:        alerts.DeadManStateAlertType,
				Level:       alerts.AlertLevelWarning,
				Message:     "Pulse could not read the encrypted external watchdog configuration. Watchdog monitoring is unavailable until the destination is saved again.",
				Fingerprint: "configuration-load-failed",
			})
		}
		m.deadManConfigMu.RUnlock()
		watchdogCtx, stopWatchdog := context.WithCancel(ctx)
		watchdogDone := make(chan struct{})
		go func() {
			defer close(watchdogDone)
			m.deadMan.run(watchdogCtx, func() string {
				return m.deadManConfigSnapshot().PingURL
			}, m.deadManMonitoringProgress, m.alertManager)
		}()
		// Tenant teardown cannot stop the alert store or remove its data
		// while the watchdog still owns a projection into it.
		defer func() {
			stopWatchdog()
			<-watchdogDone
		}()
	}

	// A slow notification-health read or alert projection must not hold up
	// poll planning or broadcast. Keep at most one pending tick and join an
	// admitted check before Start returns ownership of the alert store.
	periodicAlertsCtx, stopPeriodicAlerts := context.WithCancel(ctx)
	defer stopPeriodicAlerts()
	deliveryHealthTicks := make(chan struct{}, 1)
	alertChecks.Go(func() {
		m.runPeriodicNotificationDeliveryChecks(periodicAlertsCtx, deliveryHealthTicks)
	})
	alertChecks.Go(func() {
		m.runPeriodicMetricsPersistenceChecks(periodicAlertsCtx, metricsPersistenceCheckInterval)
	})

	// Read and apply connection snapshots in one worker. If a pass stalls,
	// later ticks can request one fresh read, but cannot overtake its results
	// or accumulate a backlog of confirmation samples.
	connectionAlertTicks := make(chan struct{}, 1)
	alertChecks.Go(func() {
		m.runPeriodicConnectionAlertChecks(periodicAlertsCtx, connectionAlertTicks)
	})

	// Create separate tickers for polling and broadcasting using the configured cadence

	workerCount := m.totalClientCount()
	m.startTaskWorkers(ctx, workerCount)

	pollTicker := time.NewTicker(pollingInterval)
	defer pollTicker.Stop()

	broadcastTicker := time.NewTicker(pollingInterval)
	defer broadcastTicker.Stop()
	deadManProgressTicker := time.NewTicker(15 * time.Second)
	defer deadManProgressTicker.Stop()

	keepRealPolling := keepRealPollingInMockMode()

	// Start connection retry mechanism for failed clients
	// This handles cases where network/Proxmox isn't ready on initial startup
	if !mock.IsMockEnabled() || keepRealPolling {
		go m.retryFailedConnections(ctx)
	}

	m.expectSilentHostAgents()

	// Do an immediate poll on start.
	if mock.IsMockEnabled() {
		if keepRealPolling {
			log.Info().Msg("mock mode enabled - running mock alerts and real metric polling")
			startAlertCheck(m.checkMockAlerts)
			go m.poll(ctx, wsHub)
		} else {
			log.Info().Msg("mock mode enabled - skipping real node polling")
			startAlertCheck(m.checkMockAlerts)
		}
	} else {
		go m.poll(ctx, wsHub)
	}

	for {
		select {
		case now := <-deadManProgressTicker.C:
			// This tick runs on the canonical monitor loop itself. A separate
			// heartbeat goroutine can therefore prove that scheduling remains
			// responsive instead of merely proving its own timer is alive.
			m.markDeadManMonitoringProgress(now.UTC())
		case <-pollTicker.C:
			now := time.Now()
			m.evaluateDockerAgents(now)
			m.evaluateKubernetesAgents(now)
			m.evaluateHostAgents(now)
			m.cleanupRemovedDockerHosts(now)
			m.cleanupRemovedKubernetesClusters(now)
			m.cleanupRemovedHostAgents(now)
			m.cleanupGuestMetadataCache(now)
			m.cleanupDiagnosticSnapshots(now)
			m.cleanupRRDCache(now)
			m.cleanupTrackingMaps(now)
			m.cleanupMetricsHistory()
			m.cleanupRateTracker(now)
			select {
			case deliveryHealthTicks <- struct{}{}:
			default: // The worker already has a pending check.
			}
			if mock.IsMockEnabled() {
				// In mock mode, keep synthetic alerts fresh
				startAlertCheck(m.checkMockAlerts)
				if keepRealPolling {
					// Keep real metrics flowing while mock UI mode is active.
					go m.poll(ctx, wsHub)
				}
			} else {
				// Poll real infrastructure
				go m.poll(ctx, wsHub)
			}
			select {
			case connectionAlertTicks <- struct{}{}:
			default: // One fresh snapshot is already requested.
			}

		case <-broadcastTicker.C:
			// Broadcast current state regardless of polling status
			// GetState lazily initializes the mock alert snapshot. Preserve that
			// fixture maintenance even when no browser is subscribed; production
			// monitors still avoid the full snapshot build on this fast path.
			if mock.IsMockEnabled() {
				_ = m.GetState()
			}
			if !currentStateBroadcasterHasSubscribers(wsHub, m.GetOrgID()) {
				continue
			}
			if logging.IsLevelEnabled(zerolog.DebugLevel) {
				counts := m.broadcastInventoryCounts()
				log.Debug().
					Int("nodes", counts.Nodes).
					Int("vms", counts.VMs).
					Int("containers", counts.Containers).
					Int("hosts", counts.Hosts).
					Int("pbs", counts.PBSInstances).
					Int("pbsBackups", counts.PBSBackups).
					Int("physicalDisks", counts.PhysicalDisks).
					Msg("Broadcasting state update (ticker)")
			}
			m.broadcastCurrentState(wsHub)

		case <-ctx.Done():
			log.Info().Msg("monitoring loop stopped")
			return
		}
	}
}

// startModeRuntime starts the mock metrics sampler in mock mode, or the
// discovery service in live mode when it is enabled.
func (m *Monitor) startModeRuntime(ctx context.Context, wsHub *websocket.Hub, mockEnabled bool) {
	if mockEnabled {
		m.startMockMetricsSampler(ctx)
	}

	// Sample DiscoveryEnabled/DiscoverySubnet under config.Mu.RLock() -> m.mu.Lock()
	// (canonical lock order) and keep m.mu.Lock() held across service
	// publication so a concurrent settings toggle cannot interleave between
	// reading config and publishing/stopping m.discoveryService.
	config.Mu.RLock()
	m.mu.Lock()
	discoveryEnabled := !mockEnabled && m.config != nil && m.config.DiscoveryEnabled
	discoverySubnet := ""
	if m.config != nil {
		discoverySubnet = m.config.DiscoverySubnet
	}
	config.Mu.RUnlock()
	defer m.mu.Unlock()

	// Initialize and start discovery service if enabled
	if mockEnabled {
		log.Info().Msg("mock mode enabled - skipping discovery service")
		if m.discoveryService != nil {
			m.discoveryService.Stop()
			m.discoveryService = nil
		}
	} else if discoveryEnabled {
		if m.discoveryService != nil {
			return
		}
		if discoverySubnet == "" {
			discoverySubnet = "auto"
		}
		cfgProvider := func() config.DiscoveryConfig {
			return m.discoveryConfigSnapshot()
		}
		m.discoveryService = discovery.NewService(wsHub, m.orgID, 5*time.Minute, discoverySubnet, cfgProvider)
		if m.discoveryService != nil {
			m.discoveryService.Start(ctx)
			log.Info().Msg("discovery service initialized and started")
		} else {
			log.Error().Msg("failed to initialize discovery service")
		}
	} else {
		log.Info().Msg("discovery service disabled by configuration")
		if m.discoveryService != nil {
			m.discoveryService.Stop()
			m.discoveryService = nil
		}
	}
}

// wireExternalAlertCallbacks installs callbacks whose effects leave the alert
// manager. It is safe to call again: these are single callback slots, so Start
// replaces the constructor-time escalation closure with one carrying its hub.
func (m *Monitor) wireExternalAlertCallbacks(wsHub *websocket.Hub) {
	if m == nil || m.alertManager == nil {
		return
	}
	m.alertManager.SetAlertCallback(func(alert *alerts.Alert) {
		m.handleAlertFired(alert)
	})
	// AI analysis bypasses activation and notification suppression so findings
	// can be prepared while alert delivery is still pending review.
	m.alertManager.SetAlertForAICallback(func(alert *alerts.Alert) {
		log.Debug().Str("alertID", alert.ID).Msg("AI alert callback invoked (bypassing notification suppression)")
		m.mu.RLock()
		callback := m.alertTriggeredAICallback
		m.mu.RUnlock()
		if callback != nil {
			callback(alert)
		}
	})
	m.alertManager.SetResolvedAlertCallback(func(resolved *alerts.ResolvedAlert) {
		m.handleResolvedAlert(resolved)
		// Don't broadcast full state here - it causes a cascade with many guests.
		// The frontend gets updated alerts through the regular broadcast ticker.
	})
	m.alertManager.SetEscalateCallback(func(alert *alerts.Alert, level int) {
		m.handleAlertEscalated(wsHub, alert, level)
	})
}

func (m *Monitor) startTaskWorkers(ctx context.Context, workers int) {
	if m.taskQueue == nil {
		return
	}
	if limiter := processPollTaskWorkerLimiter(); limiter != nil {
		// A monitor owns one dispatcher, while the process-wide limiter owns
		// actual task concurrency. This prevents the override from multiplying
		// into a full worker pool for every tenant.
		go m.dispatchTaskWorkers(ctx, limiter)
		return
	}
	workers = resolveTaskWorkerCount(workers)
	for i := 0; i < workers; i++ {
		go m.taskWorker(ctx, i)
	}
}

const maxPollTaskWorkers = 128

type pollTaskWorkerLimiter struct {
	slots chan struct{}
}

func newPollTaskWorkerLimiter(limit int) *pollTaskWorkerLimiter {
	if limit < 1 {
		limit = 1
	}
	return &pollTaskWorkerLimiter{slots: make(chan struct{}, limit)}
}

func (l *pollTaskWorkerLimiter) acquire(ctx context.Context) bool {
	select {
	case l.slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (l *pollTaskWorkerLimiter) release() {
	<-l.slots
}

var (
	processPollTaskWorkerLimiterOnce sync.Once
	processPollTaskWorkerLimit       *pollTaskWorkerLimiter
)

func processPollTaskWorkerLimiter() *pollTaskWorkerLimiter {
	processPollTaskWorkerLimiterOnce.Do(func() {
		override := pollTaskWorkerOverride()
		if override == 0 {
			return
		}
		processPollTaskWorkerLimit = newPollTaskWorkerLimiter(override)
		log.Info().
			Int("workers", override).
			Msg("Poll task worker count overridden process-wide by POLL_TASK_WORKERS")
	})
	return processPollTaskWorkerLimit
}

func pollTaskWorkerOverride() int {
	override := parseNonNegativeIntEnv("POLL_TASK_WORKERS", 0)
	if override > maxPollTaskWorkers {
		return maxPollTaskWorkers
	}
	return override
}

// resolveTaskWorkerCount applies the default clamp of [1, 10] to the
// client-derived worker count. POLL_TASK_WORKERS is reported here for
// diagnostics and tests; startTaskWorkers routes that override through the
// process-wide limiter instead of starting this many workers per monitor.
func resolveTaskWorkerCount(workers int) int {
	if override := pollTaskWorkerOverride(); override > 0 {
		return override
	}
	if workers < 1 {
		workers = 1
	}
	if workers > 10 {
		workers = 10
	}
	return workers
}

func derivePollTimeout(cfg *config.Config) time.Duration {
	timeout := defaultTaskTimeout
	if cfg != nil && cfg.ConnectionTimeout > 0 {
		// ConnectionTimeout is the budget for one provider request, while a
		// poll cycle may enumerate hundreds of guests across many cluster
		// nodes. A short per-request timeout must not shrink the whole-cycle
		// budget below the default; that cancelled otherwise healthy large
		// PVE generations at exactly 30 seconds (#1437).
		if requestScaledTimeout := cfg.ConnectionTimeout * 2; requestScaledTimeout > timeout {
			timeout = requestScaledTimeout
		}
	}
	if timeout < minTaskTimeout {
		timeout = minTaskTimeout
	}
	// Use configurable max timeout from config (set via MAX_POLL_TIMEOUT env var)
	// Falls back to hardcoded maxTaskTimeout if config is nil or MaxPollTimeout not set
	maxTimeout := maxTaskTimeout
	if cfg != nil && cfg.MaxPollTimeout > 0 {
		maxTimeout = cfg.MaxPollTimeout
	}
	if timeout > maxTimeout {
		timeout = maxTimeout
	}
	return timeout
}

func (m *Monitor) taskExecutionTimeout(_ InstanceType) time.Duration {
	if m == nil {
		return defaultTaskTimeout
	}
	timeout := m.pollTimeout
	if timeout <= 0 {
		timeout = defaultTaskTimeout
	}
	return timeout
}

func (m *Monitor) executeScheduledTask(ctx context.Context, task ScheduledTask) {
	if !m.allowExecution(task) {
		if logging.IsLevelEnabled(zerolog.DebugLevel) {
			log.Debug().
				Str("instance", task.InstanceName).
				Str("type", string(task.InstanceType)).
				Msg("Task blocked by circuit breaker")
		}
		return
	}

	if m.pollMetrics != nil {
		wait := time.Duration(0)
		if !task.NextRun.IsZero() {
			wait = time.Since(task.NextRun)
			if wait < 0 {
				wait = 0
			}
		}
		instanceType := string(task.InstanceType)
		if strings.TrimSpace(instanceType) == "" {
			instanceType = "unknown"
		}
		m.pollMetrics.RecordQueueWait(instanceType, wait)
	}

	executor := m.getExecutor()
	if executor == nil {
		log.Error().
			Str("instance", task.InstanceName).
			Str("type", string(task.InstanceType)).
			Msg("No poll executor configured; skipping task")
		return
	}

	pollTask, ok := m.buildPollTask(task)
	if !ok {
		return
	}

	taskCtx := ctx
	var cancel context.CancelFunc
	timeout := m.taskExecutionTimeout(task.InstanceType)
	if timeout > 0 {
		taskCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	executor.Execute(taskCtx, pollTask)

	if timeout > 0 && stderrors.Is(taskCtx.Err(), context.DeadlineExceeded) {
		log.Warn().
			Str("instance", task.InstanceName).
			Str("type", string(task.InstanceType)).
			Dur("timeout", timeout).
			Msg("Polling task timed out; rescheduling with fresh worker")
	}
}

func (m *Monitor) buildPollTask(task ScheduledTask) (PollTask, bool) {
	provider := m.getPollProvider(task.InstanceType)
	if provider == nil {
		log.Debug().
			Str("instance", task.InstanceName).
			Str("type", string(task.InstanceType)).
			Msg("Skipping unsupported task type")
		return PollTask{}, false
	}

	pollTask, err := provider.BuildPollTask(m, task.InstanceName)
	if err != nil {
		log.Warn().
			Str("instance", task.InstanceName).
			Str("type", string(task.InstanceType)).
			Err(err).
			Msg("Skipping scheduled task")
		return PollTask{}, false
	}

	if strings.TrimSpace(pollTask.InstanceName) == "" {
		pollTask.InstanceName = task.InstanceName
	}
	if strings.TrimSpace(pollTask.InstanceType) == "" {
		pollTask.InstanceType = string(task.InstanceType)
	}
	return pollTask, true
}

func (m *Monitor) sendToDeadLetter(task ScheduledTask, err error) {
	if m.deadLetterQueue == nil {
		log.Error().
			Str("instance", task.InstanceName).
			Str("type", string(task.InstanceType)).
			Err(err).
			Msg("Dead-letter queue unavailable; dropping task")
		return
	}

	log.Error().
		Str("instance", task.InstanceName).
		Str("type", string(task.InstanceType)).
		Err(err).
		Msg("Routing task to dead-letter queue after repeated failures")

	next := task
	next.Interval = 30 * time.Minute
	next.NextRun = time.Now().Add(next.Interval)
	m.deadLetterQueue.Upsert(next)
	m.updateDeadLetterMetrics()

	key := schedulerKey(task.InstanceType, task.InstanceName)
	now := time.Now()

	m.mu.Lock()
	if m.dlqInsightMap == nil {
		m.dlqInsightMap = make(map[string]*dlqInsight)
	}
	info, ok := m.dlqInsightMap[key]
	if !ok {
		info = &dlqInsight{}
		m.dlqInsightMap[key] = info
	}
	if info.FirstAttempt.IsZero() {
		info.FirstAttempt = now
	}
	info.LastAttempt = now
	info.RetryCount++
	info.NextRetry = next.NextRun
	if err != nil {
		info.Reason = classifyDLQReason(err)
	}
	m.mu.Unlock()
}

func classifyDLQReason(err error) string {
	if err == nil {
		return ""
	}
	if errors.IsRetryableError(err) {
		return "max_retry_attempts"
	}
	return "permanent_failure"
}

func (m *Monitor) updateDeadLetterMetrics() {
	if m.pollMetrics == nil || m.deadLetterQueue == nil {
		return
	}

	size := m.deadLetterQueue.Size()
	if size <= 0 {
		m.pollMetrics.UpdateDeadLetterCounts(nil)
		return
	}

	tasks := m.deadLetterQueue.PeekAll(size)
	m.pollMetrics.UpdateDeadLetterCounts(tasks)
}

func (m *Monitor) updateBreakerMetric(instanceType InstanceType, instance string, breaker *circuitBreaker) {
	if m.pollMetrics == nil || breaker == nil {
		return
	}

	state, failures, retryAt, _, _ := breaker.stateDetails()
	m.pollMetrics.SetBreakerState(string(instanceType), instance, state, failures, retryAt)
}

func (m *Monitor) randomFloat() float64 {
	m.rngMu.Lock()
	defer m.rngMu.Unlock()
	if m.rng == nil {
		m.rng = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	return m.rng.Float64()
}

func (m *Monitor) updateQueueDepthMetric() {
	if m.pollMetrics == nil || m.taskQueue == nil {
		return
	}
	snapshot := m.taskQueue.Snapshot()
	m.pollMetrics.SetQueueDepth(snapshot.Depth)
	m.pollMetrics.UpdateQueueSnapshot(snapshot)
}

func (m *Monitor) allowExecution(task ScheduledTask) bool {
	if m.circuitBreakers == nil {
		return true
	}
	key := schedulerKey(task.InstanceType, task.InstanceName)
	breaker := m.ensureBreaker(key)
	allowed := breaker.allow(time.Now())
	m.updateBreakerMetric(task.InstanceType, task.InstanceName, breaker)
	return allowed
}

func (m *Monitor) ensureBreaker(key string) *circuitBreaker {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.circuitBreakers == nil {
		m.circuitBreakers = make(map[string]*circuitBreaker)
	}
	if breaker, ok := m.circuitBreakers[key]; ok {
		return breaker
	}
	baseRetry := m.breakerBaseRetry
	if baseRetry <= 0 {
		baseRetry = 5 * time.Second
	}
	maxDelay := m.breakerMaxDelay
	if maxDelay <= 0 {
		maxDelay = maxPollRetryDelay
	}
	halfOpen := m.breakerHalfOpenWindow
	if halfOpen <= 0 {
		halfOpen = 30 * time.Second
	}
	breaker := newCircuitBreaker(3, baseRetry, maxDelay, halfOpen)
	m.circuitBreakers[key] = breaker
	return breaker
}

// pollReadErrorCategory marks a poll status error left by a downstream read
// that failed after the connection itself succeeded.
const pollReadErrorCategory = "partial"

func (m *Monitor) recordTaskResult(instanceType InstanceType, instance string, pollErr error) {
	m.recordTaskOutcome(instanceType, instance, pollErr, nil)
}

// recordTaskOutcome records one poll for the scheduler. pollErr is a
// connection, authentication, version or whole-poll failure: it counts toward
// backoff, the circuit breaker and the dead-letter queue. readErr is a
// downstream read that failed after the connection succeeded. It schedules the
// poll as a success, so one broken optional endpoint cannot throttle every
// other reading of the connection (#2960), but stays the connection's
// outstanding poll error until a poll completes every read.
func (m *Monitor) recordTaskOutcome(instanceType InstanceType, instance string, pollErr, readErr error) {
	if m == nil {
		return
	}

	key := schedulerKey(instanceType, instance)
	now := time.Now()

	breaker := m.ensureBreaker(key)

	// Render the outstanding error before taking m.mu. Its text comes from the
	// monitored system's replies, and every poll and state read waits on the
	// lock while it is held.
	var errorMessage string
	switch {
	case pollErr != nil:
		errorMessage = pollErr.Error()
	case readErr != nil:
		errorMessage = readErr.Error()
	}

	m.mu.Lock()
	status, ok := m.pollStatusMap[key]
	if !ok {
		status = &pollStatus{}
		m.pollStatusMap[key] = status
	}

	if pollErr == nil {
		if m.failureCounts != nil {
			m.failureCounts[key] = 0
		}
		if m.lastOutcome != nil {
			m.lastOutcome[key] = taskOutcome{
				success:    true,
				transient:  true,
				err:        nil,
				recordedAt: now,
			}
		}
		status.LastSuccess = now
		status.ConsecutiveFailures = 0
		status.FirstFailureAt = time.Time{}
		// A recorded error means "current outstanding failure", not "last error
		// ever". Clearing it on success keeps downstream consumers honest: the
		// connections aggregator surfaces LastError as a live error banner and
		// derives Unauthorized state from it, so a stale entry would show a
		// red error on a healthy connection forever (#1493).
		status.LastErrorAt = time.Time{}
		status.LastErrorMessage = ""
		status.LastErrorCategory = ""
		if readErr != nil {
			status.LastErrorAt = now
			status.LastErrorMessage = errorMessage
			status.LastErrorCategory = pollReadErrorCategory
		}
		m.mu.Unlock()
		if breaker != nil {
			breaker.recordSuccess()
			m.updateBreakerMetric(instanceType, instance, breaker)
		}
		return
	}

	transient := isTransientError(pollErr)
	category := "permanent"
	if transient {
		category = "transient"
	}
	if m.failureCounts != nil {
		m.failureCounts[key] = m.failureCounts[key] + 1
	}
	if m.lastOutcome != nil {
		m.lastOutcome[key] = taskOutcome{
			success:    false,
			transient:  transient,
			err:        pollErr,
			recordedAt: now,
		}
	}
	status.LastErrorAt = now
	status.LastErrorMessage = errorMessage
	status.LastErrorCategory = category
	status.ConsecutiveFailures++
	if status.ConsecutiveFailures == 1 {
		status.FirstFailureAt = now
	}
	m.mu.Unlock()
	if breaker != nil {
		// The short limit of fast adaptive polling was chosen by the user.
		if credentialsRefused(pollErr) && breaker.maxDelay >= maxPollRetryDelay {
			breaker.recordRefusal(now)
		} else {
			breaker.recordFailure(now)
		}
		m.updateBreakerMetric(instanceType, instance, breaker)
	}
}

// SchedulerHealthResponse contains complete scheduler health data for API exposure.
type SchedulerHealthResponse struct {
	UpdatedAt  time.Time           `json:"updatedAt"`
	Enabled    bool                `json:"enabled"`
	Queue      QueueSnapshot       `json:"queue"`
	DeadLetter DeadLetterSnapshot  `json:"deadLetter"`
	Breakers   []BreakerSnapshot   `json:"breakers"`
	Staleness  []StalenessSnapshot `json:"staleness"`
	Instances  []InstanceHealth    `json:"instances"`
}

// DeadLetterSnapshot contains dead-letter queue data.
type DeadLetterSnapshot struct {
	Count int              `json:"count"`
	Tasks []DeadLetterTask `json:"tasks"`
}

func emptyDeadLetterSnapshot() DeadLetterSnapshot {
	return DeadLetterSnapshot{
		Tasks: []DeadLetterTask{},
	}
}

func emptySchedulerHealthResponse(enabled bool) SchedulerHealthResponse {
	return SchedulerHealthResponse{
		UpdatedAt:  time.Now(),
		Enabled:    enabled,
		Queue:      emptyQueueSnapshot(),
		DeadLetter: emptyDeadLetterSnapshot(),
		Breakers:   []BreakerSnapshot{},
		Staleness:  []StalenessSnapshot{},
		Instances:  []InstanceHealth{},
	}
}

// SchedulerHealth returns a complete snapshot of scheduler health for API exposure.
// DeadLetterCount reports the number of dead-lettered poll tasks using only
// the queue's own short-lived mutex. Liveness probes (/api/health) use this
// instead of SchedulerHealth, which refreshes provider caches under the
// monitor's write lock on every call — far more work and lock surface than a
// watchdog-polled liveness check should pay for.
func (m *Monitor) DeadLetterCount() int {
	if m == nil || m.deadLetterQueue == nil {
		return 0
	}
	return m.deadLetterQueue.Size()
}

// PlannedPollInterval reports the adaptive scheduler's currently planned
// interval for one instance, or zero when no plan exists (adaptive polling
// disabled, unknown instance, or startup before the first plan). Consumers
// use it to judge poll freshness against the schedule actually in force
// rather than the configured cadence, which adaptive polling deliberately
// stretches while data is fresh.
func (m *Monitor) PlannedPollInterval(instanceType InstanceType, instanceName string) time.Duration {
	if m == nil || m.scheduler == nil {
		return 0
	}
	if task, ok := m.scheduler.LastScheduled(instanceType, instanceName); ok {
		return task.Interval
	}
	return 0
}

func (m *Monitor) SchedulerHealth() SchedulerHealthResponse {
	response := emptySchedulerHealthResponse(m.config != nil && m.config.AdaptivePollingEnabled)

	m.refreshInstanceInfoCacheFromProviders()

	// Queue snapshot
	if m.taskQueue != nil {
		response.Queue = m.taskQueue.Snapshot()
		if m.pollMetrics != nil {
			m.pollMetrics.UpdateQueueSnapshot(response.Queue)
		}
	}

	// Dead-letter queue snapshot
	if m.deadLetterQueue != nil {
		deadLetterTasks := m.deadLetterQueue.PeekAll(25) // limit to top 25
		m.mu.RLock()
		for i := range deadLetterTasks {
			key := schedulerKey(InstanceType(deadLetterTasks[i].Type), deadLetterTasks[i].Instance)
			if outcome, ok := m.lastOutcome[key]; ok && outcome.err != nil {
				deadLetterTasks[i].LastError = outcome.err.Error()
			}
			if count, ok := m.failureCounts[key]; ok {
				deadLetterTasks[i].Failures = count
			}
		}
		m.mu.RUnlock()
		response.DeadLetter = DeadLetterSnapshot{
			Count: m.deadLetterQueue.Size(),
			Tasks: deadLetterTasks,
		}
		m.updateDeadLetterMetrics()
	}

	// Circuit breaker snapshots
	m.mu.RLock()
	breakerSnapshots := make([]BreakerSnapshot, 0, len(m.circuitBreakers))
	for key, breaker := range m.circuitBreakers {
		state, failures, retryAt := breaker.State()
		// Only include breakers that are not in default closed state with 0 failures
		if state != "closed" || failures > 0 {
			// Parse instance type and name from key
			parts := strings.SplitN(key, "::", 2)
			instanceType, instanceName := "unknown", key
			if len(parts) == 2 {
				instanceType, instanceName = parts[0], parts[1]
			}
			breakerSnapshots = append(breakerSnapshots, BreakerSnapshot{
				Instance: instanceName,
				Type:     instanceType,
				State:    state,
				Failures: failures,
				RetryAt:  retryAt,
			})
		}
	}
	m.mu.RUnlock()
	response.Breakers = breakerSnapshots

	// Staleness snapshots
	if m.stalenessTracker != nil {
		response.Staleness = m.stalenessTracker.Snapshot()
	}

	instanceInfos := make(map[string]*instanceInfo)
	pollStatuses := make(map[string]pollStatus)
	dlqInsights := make(map[string]dlqInsight)
	breakerRefs := make(map[string]*circuitBreaker)

	m.mu.RLock()
	for k, v := range m.instanceInfoCache {
		if v == nil {
			continue
		}
		copyVal := *v
		instanceInfos[k] = &copyVal
	}
	for k, v := range m.pollStatusMap {
		if v == nil {
			continue
		}
		pollStatuses[k] = *v
	}
	for k, v := range m.dlqInsightMap {
		if v == nil {
			continue
		}
		dlqInsights[k] = *v
	}
	for k, v := range m.circuitBreakers {
		if v != nil {
			breakerRefs[k] = v
		}
	}
	backupWarnings := maps.Clone(m.backupPermissionWarnings)
	m.mu.RUnlock()
	for key, breaker := range breakerRefs {
		instanceType := InstanceType("unknown")
		instanceName := key
		if parts := strings.SplitN(key, "::", 2); len(parts) == 2 {
			if parts[0] != "" {
				instanceType = InstanceType(parts[0])
			}
			if parts[1] != "" {
				instanceName = parts[1]
			}
		}
		m.updateBreakerMetric(instanceType, instanceName, breaker)
	}

	keySet := make(map[string]struct{})
	for k := range instanceInfos {
		if k != "" {
			keySet[k] = struct{}{}
		}
	}
	for k := range pollStatuses {
		if k != "" {
			keySet[k] = struct{}{}
		}
	}
	for k := range dlqInsights {
		if k != "" {
			keySet[k] = struct{}{}
		}
	}
	for k := range breakerRefs {
		if k != "" {
			keySet[k] = struct{}{}
		}
	}
	for _, task := range response.DeadLetter.Tasks {
		if task.Instance == "" {
			continue
		}
		keySet[schedulerKey(InstanceType(task.Type), task.Instance)] = struct{}{}
	}
	for _, snap := range response.Staleness {
		if snap.Instance == "" {
			continue
		}
		keySet[schedulerKey(InstanceType(snap.Type), snap.Instance)] = struct{}{}
	}

	if len(keySet) > 0 {
		keys := make([]string, 0, len(keySet))
		for k := range keySet {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		instances := make([]InstanceHealth, 0, len(keys))
		for _, key := range keys {
			instType := "unknown"
			instName := key
			if parts := strings.SplitN(key, "::", 2); len(parts) == 2 {
				if parts[0] != "" {
					instType = parts[0]
				}
				if parts[1] != "" {
					instName = parts[1]
				}
			}
			instType = strings.TrimSpace(instType)
			instName = strings.TrimSpace(instName)

			info := instanceInfos[key]
			display := instName
			connection := ""
			if info != nil {
				if instType == "unknown" || instType == "" {
					if info.Type != "" {
						instType = string(info.Type)
					}
				}
				if strings.Contains(info.Key, "::") {
					if parts := strings.SplitN(info.Key, "::", 2); len(parts) == 2 {
						if instName == key {
							instName = parts[1]
						}
						if (instType == "" || instType == "unknown") && parts[0] != "" {
							instType = parts[0]
						}
					}
				}
				if info.DisplayName != "" {
					display = info.DisplayName
				}
				if info.Connection != "" {
					connection = info.Connection
				}
			}
			display = strings.TrimSpace(display)
			connection = strings.TrimSpace(connection)
			if display == "" {
				display = instName
			}
			if display == "" {
				display = connection
			}
			if instType == "" {
				instType = "unknown"
			}
			if instName == "" {
				instName = key
			}

			status, hasStatus := pollStatuses[key]
			instanceStatus := InstancePollStatus{}
			if hasStatus {
				instanceStatus.ConsecutiveFailures = status.ConsecutiveFailures
				instanceStatus.LastSuccess = timePtr(status.LastSuccess)
				if !status.FirstFailureAt.IsZero() {
					instanceStatus.FirstFailureAt = timePtr(status.FirstFailureAt)
				}
				if !status.LastErrorAt.IsZero() && status.LastErrorMessage != "" {
					instanceStatus.LastError = &ErrorDetail{
						At:       status.LastErrorAt,
						Message:  status.LastErrorMessage,
						Category: status.LastErrorCategory,
					}
				}
			}

			breakerInfo := InstanceBreaker{
				State:        "closed",
				FailureCount: 0,
			}
			if br, ok := breakerRefs[key]; ok && br != nil {
				state, failures, retryAt, since, lastTransition := br.stateDetails()
				if state != "" {
					breakerInfo.State = state
				}
				breakerInfo.FailureCount = failures
				breakerInfo.RetryAt = timePtr(retryAt)
				breakerInfo.Since = timePtr(since)
				breakerInfo.LastTransition = timePtr(lastTransition)
			}

			dlqInfo := InstanceDLQ{Present: false}
			if dlq, ok := dlqInsights[key]; ok {
				dlqInfo.Present = true
				dlqInfo.Reason = dlq.Reason
				dlqInfo.FirstAttempt = timePtr(dlq.FirstAttempt)
				dlqInfo.LastAttempt = timePtr(dlq.LastAttempt)
				dlqInfo.RetryCount = dlq.RetryCount
				dlqInfo.NextRetry = timePtr(dlq.NextRetry)
			}

			// Collect any warnings for this instance
			var warnings []string
			if instType == "pve" {
				if warning, ok := backupWarnings[instName]; ok {
					warnings = append(warnings, warning)
				}
			}

			instances = append(instances, InstanceHealth{
				Key:         key,
				Type:        instType,
				DisplayName: display,
				Instance:    instName,
				Connection:  connection,
				PollStatus:  instanceStatus,
				Breaker:     breakerInfo,
				DeadLetter:  dlqInfo,
				Warnings:    warnings,
			}.NormalizeCollections())
		}

		response.Instances = instances
	} else {
		response.Instances = []InstanceHealth{}
	}

	return response
}

var apiErrorStatus = regexp.MustCompile(`API error (\d{3})`)

// credentialsRefused reports whether the server itself turned Pulse's
// credentials down. IsAuthError is too wide for that: the clients call any
// failed login "authentication failed", including one that never reached
// the server or met it half started.
func credentialsRefused(err error) bool {
	// Judge the client's own error: the wrapper's text is cut short and holds
	// the connection's name, which can itself contain "403".
	var monErr *errors.MonitorError
	for stderrors.As(err, &monErr) && monErr != nil && monErr.Err != nil {
		if monErr.Type == errors.ErrorTypeAuth || monErr.StatusCode == http.StatusUnauthorized || monErr.StatusCode == http.StatusForbidden {
			return true
		}
		err = monErr.Err
	}
	var cluster interface {
		error
		CredentialsRefused() bool
	}
	if stderrors.As(err, &cluster) {
		return cluster.CredentialsRefused()
	}
	var login interface {
		error
		HTTPStatusCode() int
	}
	status := 0
	if stderrors.As(err, &login) {
		status = login.HTTPStatusCode()
	} else if err != nil {
		if match := apiErrorStatus.FindStringSubmatch(err.Error()); match != nil {
			status, _ = strconv.Atoi(match[1])
		}
	}
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

func isTransientError(err error) bool {
	if err == nil {
		return true
	}
	if errors.IsRetryableError(err) {
		return true
	}
	if stderrors.Is(err, context.Canceled) || stderrors.Is(err, context.DeadlineExceeded) {
		return true
	}
	return false
}

func (m *Monitor) GetState() models.StateSnapshot {
	return m.readState((*models.State).GetSnapshot)
}

// readState is GetState with the live copy left to the caller, so a reader
// that needs no per-artifact backup detail can skip copying it.
func (m *Monitor) readState(read func(*models.State) models.StateSnapshot) models.StateSnapshot {
	if m == nil {
		return models.StateSnapshot{}
	}

	// Check if mock mode is enabled
	if mock.IsMockEnabled() {
		state := mock.CurrentFixtureGraph().State
		if state.ActiveAlerts == nil && m.alertManager != nil {
			// Populate snapshot lazily if the cache hasn't been filled yet.
			mock.UpdateAlertSnapshots(m.alertManager.GetActiveAlerts(), m.alertManager.GetRecentlyResolved())
			state = mock.CurrentFixtureGraph().State
		}
		return state
	}
	// Mock-mode transitions replace the state under m.mu. Capture the fully
	// initialized pointer under the same lock, then let State protect its own
	// snapshot without holding the monitor lock across downstream readers.
	m.mu.RLock()
	currentState := m.state
	m.mu.RUnlock()
	if currentState == nil {
		return models.StateSnapshot{}
	}

	state := read(currentState)
	// Keep externally served alert arrays aligned with the live alert manager
	// even between explicit sync points, so APIs do not expose stale alert
	// counts or recently resolved incidents from cached state.
	if m.alertManager != nil {
		state.ActiveAlerts = m.activeAlertsSnapshot()
		state.RecentlyResolved = m.recentlyResolvedAlertsSnapshot()
	}
	// Without an alert manager, retain alerts from this same captured state;
	// the fallback helpers would read the replaceable pointer again.
	// Surface filesystems reported by a unified pulse-agent inside a guest
	// (for example ZFS mounts that qemu-guest-agent's get-fsinfo cannot see
	// on PBS, #1438) in the guest overview disk listing.
	state.MergeLinkedHostDisksIntoGuests()
	return state
}

// ReadSnapshot returns a snapshot of the current infrastructure state,
// respecting mock mode when enabled.
//
// This is the preferred accessor for consumer code that needs the full
// StateSnapshot (e.g., chart rendering, reporting, AI state queries).
// This method satisfies models.SnapshotProvider — the single canonical
// interface that all consumer packages depend on. Fields available
// via ReadState should be accessed there instead when practical.
func (m *Monitor) ReadSnapshot() models.StateSnapshot {
	return m.GetState()
}

// BackupsSnapshot returns the current backup state.
func (m *Monitor) BackupsSnapshot() models.Backups {
	return readMetadataSnapshot(m, (*models.State).GetBackups, func(s models.StateSnapshot) models.Backups { return s.Backups })
}

// Backup/job/connection metadata is not a unified resource inventory. Capture
// the replaceable state pointer once, then clone only the requested fields.
// Mock mode keeps GetState's fixture and lazy alert-maintenance behaviour;
// absent monitors/states keep the previous zero-value projections.
func readMetadataSnapshot[T any](m *Monitor, read func(*models.State) T, project func(models.StateSnapshot) T) T {
	if m != nil {
		if mock.IsMockEnabled() {
			return project(m.GetState())
		}
		m.mu.RLock()
		state := m.state
		m.mu.RUnlock()
		if state != nil {
			return read(state)
		}
	}
	var empty T
	return empty
}

// PBSInstancesSnapshot returns the current PBS instances.
func (m *Monitor) PBSInstancesSnapshot() []models.PBSInstance {
	if m == nil {
		return nil
	}
	readState := m.GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		return nil
	}

	pbsViews := readState.PBSInstances()
	if len(pbsViews) == 0 {
		return nil
	}

	instances := make([]models.PBSInstance, 0, len(pbsViews))
	for _, instance := range pbsViews {
		if instance == nil {
			continue
		}
		instances = append(instances, pbsInstanceFromReadStateView(instance))
	}
	return instances
}

// ReplicationJobsSnapshot returns the current replication jobs.
func (m *Monitor) ReplicationJobsSnapshot() []models.ReplicationJob {
	return readMetadataSnapshot(m, (*models.State).GetReplicationJobs, func(s models.StateSnapshot) []models.ReplicationJob { return s.ReplicationJobs })
}

// ConnectionHealthSnapshot returns the current connection health map.
func (m *Monitor) ConnectionHealthSnapshot() map[string]bool {
	return readMetadataSnapshot(m, (*models.State).GetConnectionHealth, func(s models.StateSnapshot) map[string]bool { return s.ConnectionHealth })
}

// HostsSnapshot returns the current hosts.
func (m *Monitor) HostsSnapshot() []models.Host {
	if m == nil {
		return nil
	}
	readState := m.GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		return nil
	}
	readState = m.readStateWithStandaloneHostContinuity(readState)

	hostViews := readState.Hosts()
	if len(hostViews) == 0 {
		return nil
	}

	hosts := make([]models.Host, 0, len(hostViews))
	for _, host := range hostViews {
		if host == nil {
			continue
		}
		hosts = append(hosts, hostFromReadStateView(host))
	}
	return hosts
}

// VMsSnapshot returns the current VMs.
func (m *Monitor) VMsSnapshot() []models.VM {
	if m == nil {
		return nil
	}
	readState := m.GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		return nil
	}

	vmViews := readState.VMs()
	if len(vmViews) == 0 {
		return nil
	}

	vms := make([]models.VM, 0, len(vmViews))
	for _, vm := range vmViews {
		if vm == nil {
			continue
		}
		vms = append(vms, vmFromReadStateView(vm))
	}
	return vms
}

// ContainersSnapshot returns the current system containers.
func (m *Monitor) ContainersSnapshot() []models.Container {
	if m == nil {
		return nil
	}
	readState := m.GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		return nil
	}

	containerViews := readState.Containers()
	if len(containerViews) == 0 {
		return nil
	}

	containers := make([]models.Container, 0, len(containerViews))
	for _, container := range containerViews {
		if container == nil {
			continue
		}
		containers = append(containers, containerFromReadStateView(container))
	}
	return containers
}

// NodesSnapshot returns the current Proxmox nodes.
func (m *Monitor) NodesSnapshot() []models.Node {
	if m == nil {
		return nil
	}
	return nodesSnapshotFromReadState(m.GetUnifiedReadStateOrSnapshot())
}

func nodesSnapshotFromReadState(readState unifiedresources.ReadState) []models.Node {
	if readState == nil {
		return nil
	}

	nodeViews := readState.Nodes()
	if len(nodeViews) == 0 {
		return nil
	}

	nodes := make([]models.Node, 0, len(nodeViews))
	for _, node := range nodeViews {
		if node == nil {
			continue
		}
		nodes = append(nodes, nodeFromReadStateView(node))
	}
	return nodes
}

// DockerHostsSnapshot returns the current Docker hosts.
func (m *Monitor) DockerHostsSnapshot() []models.DockerHost {
	if m == nil {
		return nil
	}
	readState := m.GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		return nil
	}

	dockerViews := readState.DockerHosts()
	if len(dockerViews) == 0 {
		return nil
	}

	hosts := make([]models.DockerHost, 0, len(dockerViews))
	for _, host := range dockerViews {
		if host == nil {
			continue
		}
		hosts = append(hosts, dockerHostFromReadStateView(host))
	}
	return hosts
}

// StorageSnapshot returns the current storage pools.
func (m *Monitor) StorageSnapshot() []models.Storage {
	if m == nil {
		return nil
	}
	readState := m.GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		return nil
	}

	storagePools := readState.StoragePools()
	if len(storagePools) == 0 {
		return nil
	}

	storage := make([]models.Storage, 0, len(storagePools))
	for _, pool := range storagePools {
		if pool == nil {
			continue
		}
		storage = append(storage, storageFromReadStateView(pool))
	}
	return storage
}

func storageFromReadStateView(view *unifiedresources.StoragePoolView) models.Storage {
	if view == nil {
		return models.Storage{}
	}

	storageID := strings.TrimSpace(view.SourceID())
	if storageID == "" {
		storageID = strings.TrimSpace(view.ID())
	}

	nodes := view.AccessibleNodes()
	nodeIDs := storageNodeIDsFromReadState(view.Instance(), nodes)
	total := view.DiskTotal()
	used := view.DiskUsed()
	free := total - used
	if free < 0 {
		free = 0
	}

	return models.Storage{
		ID:        storageID,
		Name:      view.Name(),
		Node:      view.Node(),
		Instance:  view.Instance(),
		Nodes:     nodes,
		NodeIDs:   nodeIDs,
		NodeCount: len(nodes),
		Type:      view.StorageType(),
		Status:    string(view.Status()),
		Path:      view.Path(),
		Total:     total,
		Used:      used,
		Free:      free,
		Usage:     view.DiskPercent(),
		Content:   view.Content(),
		Shared:    view.Shared(),
		Enabled:   view.Enabled(),
		Active:    view.Active(),
		LastSeen:  view.LastSeen(),
		ZFSPool:   storageZFSPoolFromReadStateView(view),
	}
}

func proxmoxRatioFromPercent(percent float64) float64 {
	if math.IsNaN(percent) || math.IsInf(percent, 0) || percent <= 0 {
		return 0
	}
	return percent / 100
}

func nodeFromReadStateView(view *unifiedresources.NodeView) models.Node {
	if view == nil {
		return models.Node{}
	}

	name := view.NodeName()
	displayName := ""
	if trimmed := strings.TrimSpace(view.Name()); trimmed != "" && trimmed != name {
		displayName = trimmed
	}

	return models.Node{
		ID:                           firstNonEmptyString(view.SourceID(), view.ID()),
		Name:                         name,
		DisplayName:                  displayName,
		Instance:                     view.Instance(),
		Host:                         view.HostURL(),
		GuestURL:                     view.GuestURL(),
		Status:                       string(view.Status()),
		Type:                         "node",
		CPU:                          proxmoxRatioFromPercent(view.CPUPercent()),
		CPUUnavailable:               !view.HasCPU(),
		Memory:                       models.Memory{Used: view.MemoryUsed(), Total: view.MemoryTotal(), Free: maxInt64(0, view.MemoryTotal()-view.MemoryUsed()), Usage: view.MemoryPercent()},
		Disk:                         models.Disk{Used: view.DiskUsed(), Total: view.DiskTotal(), Free: maxInt64(0, view.DiskTotal()-view.DiskUsed()), Usage: view.DiskPercent()},
		Uptime:                       view.Uptime(),
		LoadAverage:                  view.LoadAverage(),
		KernelVersion:                view.KernelVersion(),
		PVEVersion:                   view.PVEVersion(),
		CPUInfo:                      view.CPUInfo(),
		NetworkInterfaces:            hostNetworkInterfacesFromReadStateView(view.NetworkInterfaces()),
		Temperature:                  view.TemperatureDetails(),
		TemperatureMonitoringEnabled: view.TemperatureMonitoringEnabled(),
		LastSeen:                     view.LastSeen(),
		ConnectionHealth:             view.ConnectionHealth(),
		IsClusterMember:              view.IsClusterMember(),
		ClusterName:                  view.ClusterName(),
		ClusterID:                    view.ClusterID(),
		HAMaintenance:                view.HAMaintenance(),
		HAState:                      view.HAState(),
		PendingUpdates:               view.PendingUpdates(),
		PendingUpdatesCheckedAt:      view.PendingUpdatesCheckedAt(),
		PendingUpdatesStatus:         view.PendingUpdatesStatus(),
		PendingUpdatesReason:         view.PendingUpdatesReason(),
		LinkedAgentID:                view.LinkedAgentID(),
	}
}

func hostFromReadStateView(view *unifiedresources.HostView) models.Host {
	if view == nil {
		return models.Host{}
	}

	displayName := ""
	if trimmed := strings.TrimSpace(view.Name()); trimmed != "" && trimmed != view.Hostname() {
		displayName = trimmed
	}
	status, lastSeen := hostAgentLivenessFromReadStateView(view, time.Now())

	return models.Host{
		ID:                firstNonEmptyString(view.AgentID(), view.ID()),
		Hostname:          view.Hostname(),
		DisplayName:       displayName,
		Platform:          view.Platform(),
		OSName:            view.OSName(),
		OSVersion:         view.OSVersion(),
		KernelVersion:     view.KernelVersion(),
		Architecture:      view.Architecture(),
		CPUCount:          view.CPUCount(),
		CPUUsage:          view.CPUPercent(),
		Memory:            hostMemoryFromReadStateView(view),
		LoadAverage:       view.LoadAverage(),
		Disks:             hostDisksFromReadStateView(view.Disks()),
		DiskIO:            hostDiskIOFromReadStateView(view.DiskIO()),
		NetworkInterfaces: hostNetworkInterfacesFromReadStateView(view.NetworkInterfaces()),
		DefaultGateways:   hostDefaultGatewaysFromReadStateView(view.DefaultGateways()),
		DNSServers:        view.DNSServers(),
		Sensors:           hostSensorsFromReadStateView(view.Sensors()),
		RAID:              hostRAIDFromReadStateView(view.RAID()),
		Unraid:            hostUnraidFromReadStateView(view.Unraid()),
		Ceph:              hostCephFromReadStateView(view.Ceph()),
		Status:            status,
		UptimeSeconds:     view.UptimeSeconds(),
		IntervalSeconds:   view.IntervalSeconds(),
		LastSeen:          lastSeen,
		AgentVersion:      view.AgentVersion(),
		AgentUpdate:       view.AgentUpdate(),
		IntegrationSource: view.IntegrationSource(),
		MachineID:         view.MachineID(),
		CommandsEnabled:   view.CommandsEnabled(),
		ReportIP:          view.ReportIP(),
		TokenID:           view.TokenID(),
		TokenName:         view.TokenName(),
		TokenHint:         view.TokenHint(),
		TokenLastUsedAt:   view.TokenLastUsedAt(),
		Tags:              view.Tags(),
		DiskExclude:       view.DiskExclude(),
		IsLegacy:          view.IsLegacy(),
		NetInRate:         view.NetInRate(),
		NetOutRate:        view.NetOutRate(),
		DiskReadRate:      view.DiskReadRate(),
		DiskWriteRate:     view.DiskWriteRate(),
		LinkedNodeID:      view.LinkedNodeID(),
		LinkedVMID:        view.LinkedVMID(),
		LinkedContainerID: view.LinkedContainerID(),
	}
}

// hostAgentLivenessFromReadStateView returns the status and last report of the
// agent behind a read-state host row. A row merged with a Proxmox node takes
// LastSeen from its freshest source and stays online while PVE polling
// continues, so a silent agent would look current: its retained disk summary
// and datasets kept feeding the node, and its connection read as active. A
// models.Host describes the agent, so read the agent source's own sighting
// and lease, as evaluateHostAgents does for the host in state. A warning is
// about the machine: an agent that reports on time is online.
func hostAgentLivenessFromReadStateView(view *unifiedresources.HostView, now time.Time) (string, time.Time) {
	status, lastSeen := string(view.Status()), view.LastSeen()
	agentSighting, ok := view.SourceStatus(unifiedresources.SourceAgent)
	if ok && agentSighting.Status == "pending" {
		return "pending", agentSighting.LastSeen
	}
	if !ok || agentSighting.LastSeen.IsZero() {
		return status, lastSeen
	}
	if !hostAgentReportCurrent(agentSighting.LastSeen, view.IntervalSeconds(), now) {
		status = "offline"
	} else if view.Status() == unifiedresources.StatusWarning {
		status = "online"
	}
	return status, agentSighting.LastSeen
}

func vmFromReadStateView(view *unifiedresources.VMView) models.VM {
	if view == nil {
		return models.VM{}
	}

	totalMemory := view.MemoryTotal()
	usedMemory := view.MemoryUsed()
	totalDisk := view.DiskTotal()
	usedDisk := view.DiskUsed()

	return models.VM{
		ID:                firstNonEmptyString(view.SourceID(), view.ID()),
		VMID:              view.VMID(),
		Name:              view.Name(),
		Node:              view.Node(),
		Instance:          view.Instance(),
		Status:            string(view.Status()),
		Type:              "qemu",
		CPU:               proxmoxRatioFromPercent(view.CPUPercent()),
		CPUs:              view.CPUs(),
		Memory:            models.Memory{Total: totalMemory, Used: usedMemory, Free: maxInt64(0, totalMemory-usedMemory), Usage: view.MemoryPercent()},
		Disk:              models.Disk{Used: usedDisk, Total: totalDisk, Free: maxInt64(0, totalDisk-usedDisk), Usage: view.DiskPercent()},
		Disks:             guestDisksFromReadStateView(view.Disks()),
		DiskStatusReason:  view.DiskStatusReason(),
		IPAddresses:       view.IPAddresses(),
		OSName:            view.OSName(),
		OSVersion:         view.OSVersion(),
		AgentVersion:      view.AgentVersion(),
		NetworkInterfaces: guestNetworkInterfacesFromReadStateView(view.NetworkInterfaces()),
		NetworkIn:         maxInt64(0, int64(view.NetIn())),
		NetworkOut:        maxInt64(0, int64(view.NetOut())),
		DiskRead:          maxInt64(0, int64(view.DiskRead())),
		DiskWrite:         maxInt64(0, int64(view.DiskWrite())),
		Uptime:            view.Uptime(),
		Template:          view.Template(),
		LastBackup:        view.LastBackup(),
		BackupInProgress:  view.BackupInProgress(),
		Tags:              view.Tags(),
		Lock:              view.Lock(),
		LastSeen:          view.LastSeen(),
	}
}

func containerFromReadStateView(view *unifiedresources.ContainerView) models.Container {
	if view == nil {
		return models.Container{}
	}

	totalMemory := view.MemoryTotal()
	usedMemory := view.MemoryUsed()
	totalDisk := view.DiskTotal()
	usedDisk := view.DiskUsed()

	return models.Container{
		ID:                firstNonEmptyString(view.SourceID(), view.ID()),
		VMID:              view.VMID(),
		Name:              view.Name(),
		Node:              view.Node(),
		Instance:          view.Instance(),
		Status:            string(view.Status()),
		Type:              firstNonEmptyString(view.ContainerType(), "lxc"),
		CPU:               proxmoxRatioFromPercent(view.CPUPercent()),
		CPUs:              view.CPUs(),
		Memory:            models.Memory{Total: totalMemory, Used: usedMemory, Free: maxInt64(0, totalMemory-usedMemory), Usage: view.MemoryPercent()},
		Disk:              models.Disk{Used: usedDisk, Total: totalDisk, Free: maxInt64(0, totalDisk-usedDisk), Usage: view.DiskPercent()},
		Disks:             guestDisksFromReadStateView(view.Disks()),
		NetworkIn:         maxInt64(0, int64(view.NetIn())),
		NetworkOut:        maxInt64(0, int64(view.NetOut())),
		DiskRead:          maxInt64(0, int64(view.DiskRead())),
		DiskWrite:         maxInt64(0, int64(view.DiskWrite())),
		Uptime:            view.Uptime(),
		Template:          view.Template(),
		LastBackup:        view.LastBackup(),
		BackupInProgress:  view.BackupInProgress(),
		Tags:              view.Tags(),
		Lock:              view.Lock(),
		LastSeen:          view.LastSeen(),
		IPAddresses:       view.IPAddresses(),
		NetworkInterfaces: guestNetworkInterfacesFromReadStateView(view.NetworkInterfaces()),
		OSName:            view.OSName(),
		IsOCI:             view.IsOCI(),
		OSTemplate:        view.OSTemplate(),
		HasDocker:         view.HasDocker(),
		DockerCheckedAt:   view.DockerCheckedAt(),
	}
}

func guestDisksFromReadStateView(disks []unifiedresources.DiskInfo) []models.Disk {
	if len(disks) == 0 {
		return nil
	}
	out := make([]models.Disk, 0, len(disks))
	for _, disk := range disks {
		out = append(out, models.Disk{
			Total:      disk.Total,
			Used:       disk.Used,
			Free:       disk.Free,
			Usage:      disk.Usage,
			Mountpoint: disk.Mountpoint,
			Type:       disk.Filesystem,
			Device:     disk.Device,
		})
	}
	return out
}

func guestNetworkInterfacesFromReadStateView(interfaces []unifiedresources.NetworkInterface) []models.GuestNetworkInterface {
	if len(interfaces) == 0 {
		return nil
	}
	out := make([]models.GuestNetworkInterface, 0, len(interfaces))
	for _, iface := range interfaces {
		out = append(out, models.GuestNetworkInterface{
			Name:      iface.Name,
			MAC:       iface.MAC,
			Addresses: append([]string(nil), iface.Addresses...),
			RXBytes:   maxInt64(0, int64(iface.RXBytes)),
			TXBytes:   maxInt64(0, int64(iface.TXBytes)),
			Bridge:    iface.Bridge,
			VLAN:      iface.VLAN,
			Firewall:  iface.Firewall,
		})
	}
	return out
}

func pbsInstanceFromReadStateView(view *unifiedresources.PBSInstanceView) models.PBSInstance {
	if view == nil {
		return models.PBSInstance{}
	}

	return models.PBSInstance{
		ID:               firstNonEmptyString(view.InstanceID(), view.ID()),
		Name:             view.Name(),
		Host:             view.HostURL(),
		NodeName:         view.NodeName(),
		GuestURL:         view.GuestURL(),
		Status:           string(view.Status()),
		Version:          view.Version(),
		CPU:              view.CPUPercent(),
		Memory:           view.MemoryPercent(),
		MemoryUsed:       view.MemoryUsed(),
		MemoryTotal:      view.MemoryTotal(),
		Uptime:           view.UptimeSeconds(),
		Datastores:       view.DatastoreDetails(),
		BackupJobs:       view.BackupJobs(),
		SyncJobs:         view.SyncJobs(),
		VerifyJobs:       view.VerifyJobs(),
		PruneJobs:        view.PruneJobs(),
		GarbageJobs:      view.GarbageJobs(),
		ConnectionHealth: view.ConnectionHealth(),
		LastSeen:         view.LastSeen(),
	}
}

func hostMemoryFromReadStateView(view *unifiedresources.HostView) models.Memory {
	if view == nil {
		return models.Memory{}
	}
	total := view.MemoryTotal()
	used := view.MemoryUsed()
	return models.Memory{
		Total:     total,
		Used:      used,
		Free:      maxInt64(0, total-used),
		Usage:     view.MemoryPercent(),
		SwapUsed:  view.SwapUsed(),
		SwapTotal: view.SwapTotal(),
	}
}

func hostDisksFromReadStateView(disks []unifiedresources.DiskInfo) []models.Disk {
	if len(disks) == 0 {
		return nil
	}
	out := make([]models.Disk, 0, len(disks))
	for _, disk := range disks {
		out = append(out, models.Disk{
			Total:      disk.Total,
			Used:       disk.Used,
			Free:       disk.Free,
			Usage:      disk.Usage,
			Mountpoint: disk.Mountpoint,
			Type:       disk.Filesystem,
			Device:     disk.Device,
		})
	}
	return out
}

func hostDiskIOFromReadStateView(diskIO []unifiedresources.HostDiskIOMeta) []models.DiskIO {
	if len(diskIO) == 0 {
		return nil
	}
	out := make([]models.DiskIO, 0, len(diskIO))
	for _, entry := range diskIO {
		out = append(out, models.DiskIO{
			Device:     entry.Device,
			ReadBytes:  entry.ReadBytes,
			WriteBytes: entry.WriteBytes,
			ReadOps:    entry.ReadOps,
			WriteOps:   entry.WriteOps,
			IOTime:     entry.IOTimeMs,
		})
	}
	return out
}

func hostNetworkInterfacesFromReadStateView(interfaces []unifiedresources.NetworkInterface) []models.HostNetworkInterface {
	if len(interfaces) == 0 {
		return nil
	}
	out := make([]models.HostNetworkInterface, 0, len(interfaces))
	for _, iface := range interfaces {
		out = append(out, models.HostNetworkInterface{
			Name:      iface.Name,
			MAC:       iface.MAC,
			Addresses: append([]string(nil), iface.Addresses...),
			RXBytes:   iface.RXBytes,
			TXBytes:   iface.TXBytes,
			SpeedMbps: int64PtrCopy(iface.SpeedMbps),
			LinkUp:    boolPtrCopy(iface.LinkUp),
		})
	}
	return out
}

func hostDefaultGatewaysFromReadStateView(gateways []unifiedresources.NetworkGateway) []models.HostDefaultGateway {
	if len(gateways) == 0 {
		return nil
	}
	out := make([]models.HostDefaultGateway, 0, len(gateways))
	for _, gateway := range gateways {
		out = append(out, models.HostDefaultGateway{Address: gateway.Address, Interface: gateway.Interface})
	}
	return out
}

func hostSensorsFromReadStateView(sensors *unifiedresources.HostSensorMeta) models.HostSensorSummary {
	if sensors == nil {
		return models.HostSensorSummary{}
	}
	out := models.HostSensorSummary{}
	if len(sensors.TemperatureCelsius) > 0 {
		out.TemperatureCelsius = make(map[string]float64, len(sensors.TemperatureCelsius))
		for k, v := range sensors.TemperatureCelsius {
			out.TemperatureCelsius[k] = v
		}
	}
	if len(sensors.FanRPM) > 0 {
		out.FanRPM = make(map[string]float64, len(sensors.FanRPM))
		for k, v := range sensors.FanRPM {
			out.FanRPM[k] = v
		}
	}
	if len(sensors.PowerWatts) > 0 {
		out.PowerWatts = make(map[string]float64, len(sensors.PowerWatts))
		for k, v := range sensors.PowerWatts {
			out.PowerWatts[k] = v
		}
	}
	if len(sensors.Additional) > 0 {
		out.Additional = make(map[string]float64, len(sensors.Additional))
		for k, v := range sensors.Additional {
			out.Additional[k] = v
		}
	}
	if len(sensors.Custom) > 0 {
		out.Custom = make([]models.HostCustomSensorMetric, len(sensors.Custom))
		for i, metric := range sensors.Custom {
			out.Custom[i] = models.HostCustomSensorMetric{
				ID:           metric.ID,
				Name:         metric.Name,
				Group:        metric.Group,
				Subgroup:     metric.Subgroup,
				Kind:         metric.Kind,
				Unit:         metric.Unit,
				Value:        cloneFloat64Ptr(metric.Value),
				Status:       metric.Status,
				ObservedAt:   metric.ObservedAt,
				EventAt:      cloneReportTimePtr(metric.EventAt),
				Error:        metric.Error,
				AlertOnError: metric.AlertOnError,
				Stale:        metric.Stale,
			}
		}
	}
	if len(sensors.Native) > 0 {
		out.Native = make([]models.HostNativeSensor, len(sensors.Native))
		for i, sensor := range sensors.Native {
			out.Native[i] = models.HostNativeSensor{
				ID:      sensor.ID,
				Chip:    sensor.Chip,
				Adapter: sensor.Adapter,
				Channel: sensor.Channel,
				Label:   sensor.Label,
				Kind:    sensor.Kind,
				Unit:    sensor.Unit,
				Value:   cloneFloat64Ptr(sensor.Value),
				Status:  sensor.Status,
			}
		}
	}
	if len(sensors.GPU) > 0 {
		out.GPU = make([]models.HostGPUSensor, len(sensors.GPU))
		for i, gpu := range sensors.GPU {
			out.GPU[i] = models.HostGPUSensor{
				ID:                 gpu.ID,
				Name:               gpu.Name,
				TemperatureCelsius: cloneFloat64Ptr(gpu.TemperatureCelsius),
				UtilizationPercent: cloneFloat64Ptr(gpu.UtilizationPercent),
				MemoryUsedBytes:    cloneInt64Ptr(gpu.MemoryUsedBytes),
				MemoryTotalBytes:   cloneInt64Ptr(gpu.MemoryTotalBytes),
			}
		}
	}
	if sensors.ThermalState != nil {
		out.ThermalState = hostThermalStateFromReadStateView(sensors.ThermalState)
	}
	if len(sensors.SMART) > 0 {
		out.SMART = make([]models.HostDiskSMART, 0, len(sensors.SMART))
		for _, smart := range sensors.SMART {
			out.SMART = append(out.SMART, models.HostDiskSMART{
				Device:      smart.Device,
				Model:       smart.Model,
				Serial:      smart.Serial,
				WWN:         smart.WWN,
				Type:        smart.Type,
				Controller:  smart.Controller,
				Target:      smart.Target,
				SizeBytes:   smart.SizeBytes,
				Temperature: smart.Temperature,
				Health:      smart.Health,
				Standby:     smart.Standby,
				Pool:        smart.Pool,
				IO:          physicalDiskIOFromUnifiedMeta(smart.IO),
				Collection:  diskinventory.CloneStatus(smart.Collection),
				Attributes:  smartAttributesCopy(smart.Attributes),
			})
		}
	}
	return out
}

func hostThermalStateFromReadStateView(in *unifiedresources.HostThermalState) *models.HostThermalState {
	if in == nil {
		return nil
	}
	return &models.HostThermalState{
		Source:                  in.Source,
		Pressure:                in.Pressure,
		ThermalWarningLevel:     cloneIntPtr(in.ThermalWarningLevel),
		PerformanceWarningLevel: cloneIntPtr(in.PerformanceWarningLevel),
		CPUPowerStatus:          cloneIntPtr(in.CPUPowerStatus),
		LimitsPercent:           cloneStringIntMap(in.LimitsPercent),
	}
}

func hostRAIDFromReadStateView(raid []unifiedresources.HostRAIDMeta) []models.HostRAIDArray {
	if len(raid) == 0 {
		return nil
	}
	out := make([]models.HostRAIDArray, 0, len(raid))
	for _, entry := range raid {
		devices := make([]models.HostRAIDDevice, 0, len(entry.Devices))
		for _, device := range entry.Devices {
			devices = append(devices, models.HostRAIDDevice{
				Device: device.Device,
				State:  device.State,
				Slot:   device.Slot,
			})
		}
		out = append(out, models.HostRAIDArray{
			Device:          entry.Device,
			Name:            entry.Name,
			Level:           entry.Level,
			State:           entry.State,
			RequiredDevices: entry.RequiredDevices,
			TotalDevices:    entry.TotalDevices,
			ActiveDevices:   entry.ActiveDevices,
			WorkingDevices:  entry.WorkingDevices,
			FailedDevices:   entry.FailedDevices,
			SpareDevices:    entry.SpareDevices,
			UUID:            entry.UUID,
			Devices:         devices,
			RebuildPercent:  entry.RebuildPercent,
			RebuildSpeed:    entry.RebuildSpeed,
			Operation:       entry.Operation,
		})
	}
	return out
}

func hostUnraidFromReadStateView(unraid *unifiedresources.HostUnraidMeta) *models.HostUnraidStorage {
	if unraid == nil {
		return nil
	}
	out := &models.HostUnraidStorage{
		ArrayStarted: unraid.ArrayStarted,
		ArrayState:   unraid.ArrayState,
		SyncAction:   unraid.SyncAction,
		SyncProgress: unraid.SyncProgress,
		SyncErrors:   unraid.SyncErrors,
		NumDisks:     unraid.NumDisks,
		NumProtected: unraid.NumProtected,
		NumDisabled:  unraid.NumDisabled,
		NumInvalid:   unraid.NumInvalid,
		NumMissing:   unraid.NumMissing,
	}
	if len(unraid.Disks) > 0 {
		out.Disks = make([]models.HostUnraidDisk, 0, len(unraid.Disks))
		for _, disk := range unraid.Disks {
			out.Disks = append(out.Disks, models.HostUnraidDisk{
				Name:        disk.Name,
				Device:      disk.Device,
				Role:        disk.Role,
				Status:      disk.Status,
				RawStatus:   disk.RawStatus,
				Model:       disk.Model,
				Serial:      disk.Serial,
				Filesystem:  disk.Filesystem,
				Transport:   disk.Transport,
				SizeBytes:   disk.SizeBytes,
				UsedBytes:   disk.UsedBytes,
				FreeBytes:   disk.FreeBytes,
				Temperature: disk.Temperature,
				SpunDown:    disk.SpunDown,
				ReadCount:   disk.ReadCount,
				WriteCount:  disk.WriteCount,
				ErrorCount:  disk.ErrorCount,
				Slot:        disk.Slot,
			})
		}
	}
	return out
}

func hostCephFromReadStateView(ceph *unifiedresources.HostCephMeta) *models.HostCephCluster {
	if ceph == nil {
		return nil
	}
	out := &models.HostCephCluster{
		FSID: ceph.FSID,
		Health: models.HostCephHealth{
			Status: ceph.Health.Status,
		},
		MonMap: models.HostCephMonitorMap{
			Epoch:   ceph.MonMap.Epoch,
			NumMons: ceph.MonMap.NumMons,
		},
		MgrMap: models.HostCephManagerMap{
			Available: ceph.MgrMap.Available,
			NumMgrs:   ceph.MgrMap.NumMgrs,
			ActiveMgr: ceph.MgrMap.ActiveMgr,
			Standbys:  ceph.MgrMap.Standbys,
		},
		OSDMap: models.HostCephOSDMap{
			Epoch:   ceph.OSDMap.Epoch,
			NumOSDs: ceph.OSDMap.NumOSDs,
			NumUp:   ceph.OSDMap.NumUp,
			NumIn:   ceph.OSDMap.NumIn,
			NumDown: ceph.OSDMap.NumDown,
			NumOut:  ceph.OSDMap.NumOut,
		},
		PGMap: models.HostCephPGMap{
			NumPGs:           ceph.PGMap.NumPGs,
			BytesTotal:       ceph.PGMap.BytesTotal,
			BytesUsed:        ceph.PGMap.BytesUsed,
			BytesAvailable:   ceph.PGMap.BytesAvailable,
			DataBytes:        ceph.PGMap.DataBytes,
			UsagePercent:     ceph.PGMap.UsagePercent,
			DegradedRatio:    ceph.PGMap.DegradedRatio,
			MisplacedRatio:   ceph.PGMap.MisplacedRatio,
			ReadBytesPerSec:  ceph.PGMap.ReadBytesPerSec,
			WriteBytesPerSec: ceph.PGMap.WriteBytesPerSec,
			ReadOpsPerSec:    ceph.PGMap.ReadOpsPerSec,
			WriteOpsPerSec:   ceph.PGMap.WriteOpsPerSec,
		},
		CollectedAt: ceph.CollectedAt,
	}
	if len(ceph.Health.Summary) > 0 {
		out.Health.Summary = make([]models.HostCephHealthSummary, 0, len(ceph.Health.Summary))
		for _, summary := range ceph.Health.Summary {
			out.Health.Summary = append(out.Health.Summary, models.HostCephHealthSummary{
				Severity: summary.Severity,
				Message:  summary.Message,
			})
		}
	}
	if len(ceph.Health.Checks) > 0 {
		out.Health.Checks = make(map[string]models.HostCephCheck, len(ceph.Health.Checks))
		for name, check := range ceph.Health.Checks {
			out.Health.Checks[name] = models.HostCephCheck{
				Severity: check.Severity,
				Message:  check.Message,
				Detail:   append([]string(nil), check.Detail...),
			}
		}
	}
	if len(ceph.MonMap.Monitors) > 0 {
		out.MonMap.Monitors = make([]models.HostCephMonitor, 0, len(ceph.MonMap.Monitors))
		for _, monitor := range ceph.MonMap.Monitors {
			out.MonMap.Monitors = append(out.MonMap.Monitors, models.HostCephMonitor{
				Name:   monitor.Name,
				Rank:   monitor.Rank,
				Addr:   monitor.Addr,
				Status: monitor.Status,
			})
		}
	}
	if len(ceph.Pools) > 0 {
		out.Pools = make([]models.HostCephPool, 0, len(ceph.Pools))
		for _, pool := range ceph.Pools {
			out.Pools = append(out.Pools, models.HostCephPool{
				ID:             pool.ID,
				Name:           pool.Name,
				BytesUsed:      pool.BytesUsed,
				BytesAvailable: pool.BytesAvailable,
				Objects:        pool.Objects,
				PercentUsed:    pool.PercentUsed,
			})
		}
	}
	if len(ceph.Services) > 0 {
		out.Services = make([]models.HostCephService, 0, len(ceph.Services))
		for _, service := range ceph.Services {
			out.Services = append(out.Services, models.HostCephService{
				Type:    service.Type,
				Running: service.Running,
				Total:   service.Total,
				Daemons: append([]string(nil), service.Daemons...),
			})
		}
	}
	return out
}

func dockerHostFromReadStateView(view *unifiedresources.DockerHostView) models.DockerHost {
	if view == nil {
		return models.DockerHost{}
	}

	totalMemory := view.TotalMemoryBytes()
	if totalMemory == 0 {
		totalMemory = view.MemoryTotal()
	}
	usedMemory := view.MemoryUsed()
	freeMemory := maxInt64(0, totalMemory-usedMemory)

	return models.DockerHost{
		ID:                firstNonEmptyString(view.HostSourceID(), view.ID()),
		AgentID:           view.AgentID(),
		Hostname:          view.Hostname(),
		DisplayName:       view.DisplayName(),
		CustomDisplayName: view.CustomDisplayName(),
		MachineID:         view.MachineID(),
		OS:                view.OS(),
		KernelVersion:     view.KernelVersion(),
		Architecture:      view.Architecture(),
		Runtime:           view.Runtime(),
		RuntimeVersion:    view.RuntimeVersion(),
		DockerVersion:     view.DockerVersion(),
		CollectionMode:    view.CollectionMode(),
		CPUs:              view.CPUs(),
		TotalMemoryBytes:  totalMemory,
		UptimeSeconds:     view.UptimeSeconds(),
		CPUUsage:          view.CPUPercent(),
		LoadAverage:       view.LoadAverage(),
		Memory: models.Memory{
			Total: totalMemory,
			Used:  usedMemory,
			Free:  freeMemory,
			Usage: view.MemoryPercent(),
		},
		Disks:             hostDisksFromReadStateView(view.Disks()),
		NetworkInterfaces: hostNetworkInterfacesFromReadStateView(view.NetworkInterfaces()),
		Status:            string(view.Status()),
		LastSeen:          view.LastSeen(),
		IntervalSeconds:   view.IntervalSeconds(),
		AgentVersion:      view.AgentVersion(),
		Containers:        view.Containers(),
		Services:          view.Services(),
		Tasks:             view.Tasks(),
		Swarm:             dockerSwarmFromReadStateView(view.Swarm()),
		TokenID:           view.TokenID(),
		TokenName:         view.TokenName(),
		TokenHint:         view.TokenHint(),
		TokenLastUsedAt:   view.TokenLastUsedAt(),
		Hidden:            view.Hidden(),
		PendingUninstall:  view.PendingUninstall(),
		Command:           view.Command(),
		IsLegacy:          view.IsLegacy(),
		IdentityConflict:  view.IdentityConflict(),
		NetInRate:         view.NetInRate(),
		NetOutRate:        view.NetOutRate(),
		DiskReadRate:      view.DiskReadRate(),
		DiskWriteRate:     view.DiskWriteRate(),
	}
}

func dockerSwarmFromReadStateView(in *unifiedresources.DockerSwarmInfo) *models.DockerSwarmInfo {
	if in == nil {
		return nil
	}
	return &models.DockerSwarmInfo{
		NodeID:           in.NodeID,
		NodeRole:         in.NodeRole,
		LocalState:       in.LocalState,
		ControlAvailable: in.ControlAvailable,
		ClusterID:        in.ClusterID,
		ClusterName:      in.ClusterName,
		Scope:            in.Scope,
		Error:            in.Error,
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func boolPtrCopy(in *bool) *bool {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func int64PtrCopy(in *int64) *int64 {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func smartAttributesCopy(in *models.SMARTAttributes) *models.SMARTAttributes {
	if in == nil {
		return nil
	}
	out := *in
	out.PowerOnHours = int64PtrCopy(in.PowerOnHours)
	out.PowerCycles = int64PtrCopy(in.PowerCycles)
	out.ReallocatedSectors = int64PtrCopy(in.ReallocatedSectors)
	out.PendingSectors = int64PtrCopy(in.PendingSectors)
	out.OfflineUncorrectable = int64PtrCopy(in.OfflineUncorrectable)
	out.UDMACRCErrors = int64PtrCopy(in.UDMACRCErrors)
	if in.PercentageUsed != nil {
		value := *in.PercentageUsed
		out.PercentageUsed = &value
	}
	if in.AvailableSpare != nil {
		value := *in.AvailableSpare
		out.AvailableSpare = &value
	}
	out.MediaErrors = int64PtrCopy(in.MediaErrors)
	out.UnsafeShutdowns = int64PtrCopy(in.UnsafeShutdowns)
	return &out
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func storageZFSPoolFromReadStateView(view *unifiedresources.StoragePoolView) *models.ZFSPool {
	if view == nil {
		return nil
	}

	state := strings.TrimSpace(view.ZFSPoolState())
	if !view.IsZFS() && state == "" && view.ZFSReadErrors() == 0 && view.ZFSWriteErrors() == 0 && view.ZFSChecksumErrors() == 0 {
		return nil
	}

	return &models.ZFSPool{
		Name:           view.Name(),
		State:          state,
		ReadErrors:     view.ZFSReadErrors(),
		WriteErrors:    view.ZFSWriteErrors(),
		ChecksumErrors: view.ZFSChecksumErrors(),
	}
}

func storageNodeIDsFromReadState(instance string, nodes []string) []string {
	if len(nodes) == 0 {
		return nil
	}

	nodeIDs := make([]string, 0, len(nodes))
	for _, node := range nodes {
		node = strings.TrimSpace(node)
		if node == "" {
			continue
		}
		if instance == "" {
			nodeIDs = append(nodeIDs, node)
			continue
		}
		nodeIDs = append(nodeIDs, instance+"-"+node)
	}
	if len(nodeIDs) == 0 {
		return nil
	}
	return nodeIDs
}

// ActiveAlertsSnapshot returns the current active alerts.
func (m *Monitor) ActiveAlertsSnapshot() []models.Alert {
	return m.activeAlertsSnapshot()
}

// RecentlyResolvedSnapshot returns the recently resolved alerts.
func (m *Monitor) RecentlyResolvedSnapshot() []models.ResolvedAlert {
	return m.recentlyResolvedAlertsSnapshot()
}

// PVEBackupsSnapshot returns the current PVE backups.
func (m *Monitor) PVEBackupsSnapshot() models.PVEBackups {
	return readMetadataSnapshot(m, (*models.State).GetPVEBackups, func(s models.StateSnapshot) models.PVEBackups { return s.PVEBackups })
}

// PBSBackupsSnapshot returns the current PBS recovery artifacts.
func (m *Monitor) PBSBackupsSnapshot() []models.PBSBackup {
	return readMetadataSnapshot(m, (*models.State).GetPBSBackups, func(s models.StateSnapshot) []models.PBSBackup { return s.PBSBackups })
}

// BuildFrontendState returns the current state converted to frontend format.
// This replaces the GetState().ToFrontend() pattern in consumer code.
func (m *Monitor) BuildFrontendState() models.StateFrontend {
	if m == nil {
		return models.EmptyStateFrontend()
	}
	return m.buildBroadcastFrontendStateFromSnapshot(m.currentStateWithScope())
}

// FrontendStateCacheKey returns a version token identifying the observable
// inputs to BuildFrontendState(). Empty string disables caching (e.g. cold
// startup, retired monitors, or mock mode transitioning).
func (m *Monitor) FrontendStateCacheKey() string {
	if m == nil || m.retired.Load() {
		return ""
	}

	mockEnabled := mock.IsMockEnabled()
	m.mu.RLock()
	store := m.resourceStore
	state := m.state
	gmStore := m.guestMetadataStore
	dmStore := m.dockerMetadataStore
	hmStore := m.hostMetadataStore
	m.mu.RUnlock()

	var storeLastRebuiltNano int64
	if timed, ok := store.(interface{ LastRebuiltAt() time.Time }); ok {
		if rebuiltAt := timed.LastRebuiltAt(); !rebuiltAt.IsZero() {
			storeLastRebuiltNano = rebuiltAt.UnixNano()
		}
	}

	var stateLastUpdateNano int64
	var stateRev uint64
	if state != nil {
		stateLastUpdateNano = state.GetLastUpdate().UnixNano()
		stateRev = state.FrontendRevision()
	}

	if !mockEnabled {
		if state == nil || stateLastUpdateNano == 0 {
			return ""
		}
		if store == nil {
			return ""
		}
		if _, hasTimer := store.(interface{ LastRebuiltAt() time.Time }); hasTimer && storeLastRebuiltNano == 0 {
			return ""
		}
	}

	var mockStruct, mockDataVer uint64
	if mockEnabled {
		mockStruct = mock.FixtureStructureRevision()
		mockDataVer = mock.FixtureDataVersion()
	}

	freshnessNano := m.currentUnifiedResourceFreshness().UnixNano()
	h := fnv.New64a()
	var buf [8]byte
	writeU64 := func(v uint64) {
		binary.LittleEndian.PutUint64(buf[:], v)
		_, _ = h.Write(buf[:])
	}
	writeStr := func(s string) {
		writeU64(uint64(len(s)))
		_, _ = h.Write([]byte(s))
	}

	for _, link := range m.resourceStoreManualLinks() {
		writeStr(link.ResourceA)
		writeStr(link.ResourceB)
		writeStr(link.PrimaryID)
		writeU64(uint64(link.CreatedAt.UnixNano()))
	}
	linksHash := h.Sum64()

	h.Reset()
	for _, alert := range m.activeAlertsSnapshot() {
		writeStr(alert.ID)
		writeStr(alert.Level)
		if alert.Acknowledged {
			writeU64(1)
		} else {
			writeU64(0)
		}
		writeU64(uint64(alert.StartTime.UnixNano()))
		if alert.AckTime != nil {
			writeU64(uint64(alert.AckTime.UnixNano()))
		} else {
			writeU64(0)
		}
		if alert.LastSeen != nil {
			writeU64(uint64(alert.LastSeen.UnixNano()))
		} else {
			writeU64(0)
		}
		writeU64(math.Float64bits(alert.Value))
	}
	for _, resolved := range m.recentlyResolvedAlertsSnapshot() {
		writeStr(resolved.ID)
		writeU64(uint64(resolved.ResolvedTime.UnixNano()))
	}
	alertsHash := h.Sum64()

	return fmt.Sprintf(
		"m=%t|ms=%d|md=%d|sw=%d|wg=%d|ar=%d|su=%d|sr=%d|uf=%d|lr=%d|gm=%d|dm=%d|hm=%d|lk=%x|al=%x|t=%d",
		mockEnabled,
		mockStruct,
		mockDataVer,
		m.mockModeSwitchesAtomic.Load(),
		m.resourceWiringGeneration.Load(),
		m.broadcastActionRefusalsVersion.Load(),
		stateLastUpdateNano,
		stateRev,
		freshnessNano,
		storeLastRebuiltNano,
		gmStore.Version(),
		dmStore.Version(),
		hmStore.Version(),
		linksHash,
		alertsHash,
		time.Now().Unix(),
	)
}

// BuildBroadcastFrontendState returns frontend state ready for websocket
// broadcasts, including the unified resource payload when a resource store is
// configured.
func (m *Monitor) BuildBroadcastFrontendState() models.StateFrontend {
	if m == nil {
		return models.EmptyStateFrontend()
	}
	return m.buildBroadcastFrontendStateFromSnapshot(m.currentStateWithScope())
}

func buildFrontendStateFromSnapshot(snapshot models.StateSnapshot) models.StateFrontend {
	return snapshot.ToFrontend()
}

// BroadcastActionAvailability records the server's action refusals on one
// organization's broadcast rows. It writes only top-level resource fields, and
// the monitor package does not need to know which executors answer it.
type BroadcastActionAvailability func(orgID string, resources []unifiedresources.Resource)

// SetBroadcastActionAvailability installs the refusal projection every state
// this monitor builds runs through. A refusal changes with the command agent's
// connection, which no monitor poll observes, so each broadcast re-evaluates it.
func (m *Monitor) SetBroadcastActionAvailability(project BroadcastActionAvailability) {
	if m == nil {
		return
	}
	m.broadcastActionRefusalsVersion.Add(1)
	if project == nil {
		m.broadcastActionRefusals.Store(nil)
		return
	}
	m.broadcastActionRefusals.Store(&project)
}

func (m *Monitor) attachBroadcastActionRefusals(resources []unifiedresources.Resource) {
	if m == nil {
		return
	}
	if project := m.broadcastActionRefusals.Load(); project != nil {
		(*project)(m.GetOrgID(), resources)
	}
}

func (m *Monitor) buildBroadcastFrontendStateFromSnapshot(snapshot models.StateSnapshot, scope mockModeScope) models.StateFrontend {
	return m.buildBroadcastFrontendStateFromSnapshotWithClock(snapshot, scope, time.Now)
}

// The clock is sampled at the same post-read health-evaluation boundary as
// ordinary broadcasts. Tests can compare complete projections at one instant
// without mistaking a naturally advancing health-age label for lost content.
func (m *Monitor) applyBroadcastProjectionCacheEntry(
	entry *broadcastProjectionCacheEntry,
	frontendState models.StateFrontend,
	healthAlerts []unifiedresources.ResourceHealthAlert,
	now time.Time,
	freshness time.Time,
	recomputeHealth bool,
) models.StateFrontend {
	outRows := cloneBroadcastFrontendRows(entry.baseRows)
	catalogs := cloneBroadcastResourceCatalogs(entry.baseCatalogs)
	if recomputeHealth {
		if len(healthAlerts) == 0 && !entry.baseHealthHadAlerts {
			for _, i := range entry.healthTimeSensitiveIdx {
				health := unifiedresources.EvaluateResourceHealthPtr(&entry.coalesced[i], nil, now)
				if !sameResourceHealth(health, entry.baseHealths[i]) {
					outRows[entry.coalescedToSorted[i]].Health = monitorRawJSON(&health)
				}
			}
		} else {
			for i := range entry.coalesced {
				health := unifiedresources.EvaluateResourceHealthPtr(&entry.coalesced[i], healthAlerts, now)
				if !sameResourceHealth(health, entry.baseHealths[i]) {
					outRows[entry.coalescedToSorted[i]].Health = monitorRawJSON(&health)
				}
			}
		}
	}
	applyBroadcastActionRefusalsToRows(m, entry, outRows, &catalogs)
	frontendState.Resources = outRows
	frontendState.CapabilityCatalog = catalogs.capabilities
	frontendState.ActionReadinessCatalog = catalogs.actionReadiness
	frontendState.PolicyCatalog = catalogs.policies
	frontendState.AISafeSummaryCatalog = catalogs.aiSafeSummaries
	frontendState.ConnectedInfrastructure = cloneConnectedInfrastructure(entry.connectedInfra)
	if freshness.IsZero() {
		freshness = entry.fallbackFreshness
	}
	if !freshness.IsZero() {
		frontendState.LastUpdate = freshness.UnixMilli()
	}
	return frontendState
}

func (m *Monitor) buildBroadcastFrontendStateFromSnapshotWithClock(snapshot models.StateSnapshot, scope mockModeScope, healthClock func() time.Time) models.StateFrontend {
	frontendState := buildFrontendStateFromSnapshot(snapshot)
	m.updateResourceStoreForBroadcastRead(snapshot, scope)
	if m != nil && m.alertManager != nil {
		if liveAlerts := m.activeAlertsSnapshot(); len(liveAlerts) > 0 || len(frontendState.ActiveAlerts) > 0 {
			frontendState.ActiveAlerts = liveAlerts
		}
	}
	// Owners are bound per registry generation, next to the resources each
	// path evaluates.
	activeHealthAlerts := unifiedresources.ResourceHealthAlertsFromActive(frontendState.ActiveAlerts)

	var hmStore *config.HostMetadataStore
	var gmStore *config.GuestMetadataStore
	var dmStore *config.DockerMetadataStore
	if m != nil {
		m.mu.RLock()
		store := m.resourceStore
		state := m.state
		hmStore = m.hostMetadataStore
		gmStore = m.guestMetadataStore
		dmStore = m.dockerMetadataStore
		m.mu.RUnlock()

		if !mock.IsMockEnabled() && len(m.recentStandaloneHostContinuityEntries()) == 0 {
			if peeker, ok := store.(unifiedResourceReadGenerationPeeker); ok {
				if gen, staleThresholds, warm := peeker.PeekReadGenerationAndStaleThresholds(); warm && gen.Registry != nil {
					key := broadcastProjectionCacheKey{
						readGeneration:  gen,
						hostMetaStore:   hmStore,
						hostMetaVer:     hmStore.Version(),
						guestMetaStore:  gmStore,
						guestMetaVer:    gmStore.Version(),
						dockerMetaStore: dmStore,
						dockerMetaVer:   dmStore.Version(),
					}
					if entry := m.broadcastProjectionCache.lookup(key, staleThresholds, snapshot); entry != nil {
						now := healthClock().UTC()
						freshness := unifiedResourceFreshness(store, state)
						healthAlerts := unifiedresources.BindResourceHealthAlertOwners(activeHealthAlerts, gen.Registry)
						return m.applyBroadcastProjectionCacheEntry(entry, frontendState, healthAlerts, now, freshness, true)
					}
				}
			}
		}
	}

	unifiedView := m.currentUnifiedStateView()
	healthAlerts := unifiedresources.BindResourceHealthAlertOwners(activeHealthAlerts, unifiedView.readState)
	now := healthClock().UTC()

	if m != nil && !unifiedView.mockMode && unifiedView.readGeneration.Registry != nil {
		key := broadcastProjectionCacheKey{
			readGeneration:  unifiedView.readGeneration,
			hostMetaStore:   hmStore,
			hostMetaVer:     hmStore.Version(),
			guestMetaStore:  gmStore,
			guestMetaVer:    gmStore.Version(),
			dockerMetaStore: dmStore,
			dockerMetaVer:   dmStore.Version(),
		}
		if entry := m.broadcastProjectionCache.lookup(key, unifiedView.staleThresholds, snapshot); entry != nil {
			return m.applyBroadcastProjectionCacheEntry(entry, frontendState, healthAlerts, now, unifiedView.freshness, true)
		}

		metricsTargetResolver := unifiedView.metricsTargets
		if metricsTargetResolver == nil {
			metricsTargetResolver = broadcastMetricsTargetResolver(unifiedView.readState)
		}
		broadcastResources := m.coalesceResourcesForPresentation(unifiedView.readState, unifiedView.resources, unifiedView.staleThresholds)
		baseHealths := make([]unifiedresources.ResourceHealth, len(broadcastResources))
		for i := range broadcastResources {
			m.applyPersistedMetadataToUnifiedResource(&broadcastResources[i])
			health := unifiedresources.EvaluateResourceHealthPtr(&broadcastResources[i], healthAlerts, now)
			baseHealths[i] = health
			broadcastResources[i].Health = &baseHealths[i]
		}
		attachBroadcastMetricsTargetsInPlace(broadcastResources, metricsTargetResolver)
		baseRows, baseCatalogs, coalescedToSorted := convertPresentationResourcesForBroadcastWithIndex(broadcastResources)
		connectedInfra := buildConnectedInfrastructure(unifiedView.resources, broadcastResources, snapshot)
		entry := newBroadcastProjectionCacheEntry(
			key,
			unifiedView.staleThresholds,
			snapshot,
			broadcastResources,
			coalescedToSorted,
			baseRows,
			baseCatalogs,
			baseHealths,
			len(healthAlerts) > 0,
			connectedInfra,
			latestUnifiedResourceLastSeen(unifiedView.resources),
		)
		m.broadcastProjectionCache.store(entry)
		return m.applyBroadcastProjectionCacheEntry(entry, frontendState, healthAlerts, now, unifiedView.freshness, false)
	}

	metricsTargetResolver := unifiedView.metricsTargets
	if metricsTargetResolver == nil {
		metricsTargetResolver = broadcastMetricsTargetResolver(unifiedView.readState)
	}
	// Coalescing picks each merged metric's source by freshness, judged by
	// the thresholds the view's own registry judged its sightings by.
	broadcastResources := m.coalesceResourcesForPresentation(unifiedView.readState, unifiedView.resources, unifiedView.staleThresholds)
	// Coalescing owns the outer slice. Decorate that one projection in place,
	// not three full-resource copies; nested store data is still read-only.
	for i := range broadcastResources {
		m.applyPersistedMetadataToUnifiedResource(&broadcastResources[i])
		health := unifiedresources.EvaluateResourceHealthPtr(&broadcastResources[i], healthAlerts, now)
		broadcastResources[i].Health = &health
	}
	m.attachBroadcastActionRefusals(broadcastResources)
	attachBroadcastMetricsTargetsInPlace(broadcastResources, metricsTargetResolver)
	broadcastFrontendResources, broadcastCatalogs := convertPresentationResourcesForBroadcast(broadcastResources)
	frontendState.Resources = broadcastFrontendResources
	frontendState.CapabilityCatalog = broadcastCatalogs.capabilities
	frontendState.ActionReadinessCatalog = broadcastCatalogs.actionReadiness
	frontendState.PolicyCatalog = broadcastCatalogs.policies
	frontendState.AISafeSummaryCatalog = broadcastCatalogs.aiSafeSummaries
	frontendState.ConnectedInfrastructure = buildConnectedInfrastructure(unifiedView.resources, broadcastResources, snapshot)
	if !unifiedView.freshness.IsZero() {
		frontendState.LastUpdate = unifiedView.freshness.UnixMilli()
	}
	return frontendState
}

// presentationCoalescingResourceStore is implemented by resource stores whose
// registry can hold the operator's merge exclusions (MonitorAdapter).
type presentationCoalescingResourceStore interface {
	CoalesceForPresentation(resources []unifiedresources.Resource, thresholds map[unifiedresources.DataSource]time.Duration) ([]unifiedresources.Resource, bool)
}

// coalesceResourcesForPresentation applies the presentation host coalesce with
// the operator's merge exclusions, which the resources API's
// ListForPresentation honours too: a host pair the operator split must not
// show as one broadcast row while REST lists two. The read state that listed
// the rows supplies them when its registry is store-backed, as the resource
// store's adapter and a host-continuity overlay are; the mock view and other
// views built from an unified list carry none, so the resource store's
// adapter supplies them instead. staleThresholds are those the listing's
// registry generation judged its sightings by; the coalesce judges each
// merged metric's freshness by them.
func (m *Monitor) coalesceResourcesForPresentation(
	readState unifiedresources.ReadState,
	resources []unifiedresources.Resource,
	staleThresholds map[unifiedresources.DataSource]time.Duration,
) []unifiedresources.Resource {
	if coalescer, ok := readState.(presentationCoalescingResourceStore); ok {
		if coalesced, ok := coalescer.CoalesceForPresentation(resources, staleThresholds); ok {
			return coalesced
		}
	}
	if m != nil {
		m.mu.RLock()
		store := m.resourceStore
		m.mu.RUnlock()
		if coalescer, ok := store.(presentationCoalescingResourceStore); ok {
			if coalesced, ok := coalescer.CoalesceForPresentation(resources, staleThresholds); ok {
				return coalesced
			}
		}
	}
	return unifiedresources.CoalescePresentationHostResourcesWithStaleThresholds(resources, staleThresholds)
}

// GetLiveStateSnapshot returns the underlying monitor state snapshot without
// applying global mock mode overrides.
//
// This is useful for agent management endpoints that need to reflect actual
// registrations even when mock mode is enabled for the UI/demo experience.
func (m *Monitor) GetLiveStateSnapshot() models.StateSnapshot {
	if m == nil || m.state == nil {
		return models.EmptyStateSnapshot()
	}
	return m.state.GetSnapshot()
}

// GetLiveHostsSnapshot returns the underlying registered host agents without
// applying global mock mode overrides.
func (m *Monitor) GetLiveHostsSnapshot() []models.Host {
	if m == nil || m.state == nil {
		return nil
	}
	// Copy only the hosts. GetSnapshot deep-copies every guest as well, and
	// this runs on each agent report, config fetch, and continuity lookup.
	return m.state.GetHosts()
}

// SetOrgID sets the organization ID for this monitor instance.
// This is used for tenant isolation in multi-tenant deployments.
func (m *Monitor) SetOrgID(orgID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.orgID = strings.TrimSpace(orgID)
}

// GetOrgID returns the organization ID for this monitor instance.
// Returns empty string for default/legacy monitors.
func (m *Monitor) GetOrgID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.orgID
}

type stateBroadcaster interface {
	BroadcastState(state interface{})
	BroadcastStateToTenant(orgID string, state interface{})
}

type currentStateBroadcaster interface {
	BroadcastCurrentState()
	BroadcastCurrentStateToTenant(orgID string)
}

type stateSubscriberCounter interface {
	GetClientCount() int
	GetTenantClientCount(orgID string) int
}

func stateBroadcasterHasSubscribers(hub stateBroadcaster, orgID string) bool {
	if isNilStateBroadcaster(hub) {
		return false
	}

	counter, ok := hub.(stateSubscriberCounter)
	if !ok {
		return true
	}

	orgID = strings.TrimSpace(orgID)
	if orgID != "" {
		return counter.GetTenantClientCount(orgID) > 0
	}
	return counter.GetClientCount() > 0
}

func currentStateBroadcasterHasSubscribers(hub currentStateBroadcaster, orgID string) bool {
	if isNilCurrentStateBroadcaster(hub) {
		return false
	}

	counter, ok := hub.(stateSubscriberCounter)
	if !ok {
		return true
	}

	orgID = strings.TrimSpace(orgID)
	if orgID != "" {
		return counter.GetTenantClientCount(orgID) > 0
	}
	return counter.GetClientCount() > 0
}

// The live debug ticker only needs counts, not the full snapshot, linked guest
// disks or alert copies. Mock mode retains the selection and upkeep of GetState.
func (m *Monitor) broadcastInventoryCounts() models.StateInventoryCounts {
	if mock.IsMockEnabled() {
		snapshot := m.GetState()
		return snapshot.InventoryCounts()
	}
	m.mu.RLock()
	state := m.state
	m.mu.RUnlock()
	return state.InventoryCounts()
}

// broadcastState broadcasts state to WebSocket clients.
// Monitors with an explicit org ID (including "default") are tenant-scoped.
// Legacy monitors without an org ID broadcast globally.
func (m *Monitor) broadcastState(hub stateBroadcaster, frontendState interface{}) {
	if isNilStateBroadcaster(hub) {
		return
	}

	orgID := strings.TrimSpace(m.GetOrgID())
	if !stateBroadcasterHasSubscribers(hub, orgID) {
		return
	}
	if orgID != "" {
		hub.BroadcastStateToTenant(orgID, frontendState)
	} else {
		hub.BroadcastState(frontendState)
	}
}

func (m *Monitor) broadcastCurrentState(hub currentStateBroadcaster) {
	if isNilCurrentStateBroadcaster(hub) {
		return
	}

	orgID := strings.TrimSpace(m.GetOrgID())
	if !currentStateBroadcasterHasSubscribers(hub, orgID) {
		return
	}
	if orgID != "" {
		hub.BroadcastCurrentStateToTenant(orgID)
	} else {
		hub.BroadcastCurrentState()
	}
}

func isNilStateBroadcaster(hub stateBroadcaster) bool {
	if hub == nil {
		return true
	}

	value := reflect.ValueOf(hub)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func isNilCurrentStateBroadcaster(hub currentStateBroadcaster) bool {
	if hub == nil {
		return true
	}

	value := reflect.ValueOf(hub)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func (m *Monitor) broadcastEscalatedAlert(hub *websocket.Hub, alert *alerts.Alert) {
	if hub == nil || alert == nil {
		return
	}

	hub.BroadcastAlertToTenant(m.GetOrgID(), alert)
}

// SetMockMode switches between mock data and real infrastructure data at
// runtime. The mode is process-wide, so the switch reaches m and every running
// monitor (see mockModeSwitchMu), whichever tenant's monitor it was made
// through. It must not be called from inside an alert evaluation of any of
// them, whose completion it may wait for.
func (m *Monitor) SetMockMode(enable bool) error {
	mockModeSwitchMu.Lock()
	defer mockModeSwitchMu.Unlock()

	monitors := mockModeSwitchTargetsLocked(m)
	flip := mock.IsMockEnabled() != enable
	if !flip {
		// The flag already holds the mode, but a monitor that was not running
		// during an earlier switch can still hold the other mode's alerts
		// and state; only those leave it.
		monitors = slices.DeleteFunc(monitors, func(monitor *Monitor) bool {
			return monitor.mockModeAligned == enable
		})
		if len(monitors) == 0 {
			log.Info().Bool("mockMode", enable).Msg("mock mode already in desired state")
			return nil
		}
	}

	for _, monitor := range monitors {
		monitor.stopMockMetricsSampler()
	}
	if flip {
		if err := mock.SetEnabled(enable); err != nil {
			return err
		}
		mockModeSwitchCount.Add(1)
	}
	for _, monitor := range monitors {
		monitor.endMockModeEpoch(enable)
	}
	for _, monitor := range monitors {
		_, running := mockModeRunningMonitors[monitor]
		monitor.resumeAfterMockModeSwitch(enable, running)
	}
	if enable {
		log.Info().Int("monitors", len(monitors)).Msg("switched monitors to mock mode")
	} else {
		log.Info().Int("monitors", len(monitors)).Msg("switched monitors to real data mode")
	}
	return nil
}

// endMockModeEpoch leaves the mode the monitor's alerts and state belong to
// once the process flag already holds the new one. Every evaluation of
// mode-dependent data that started before the flip must finish or be refused
// before the clear, or it reopens alerts for the side the monitor just left
// (see mockModeFence). The caller holds mockModeSwitchMu.
func (m *Monitor) endMockModeEpoch(enable bool) {
	m.mockModeFence.advance()
	m.alertManager.ClearActiveAlerts()
	if !enable {
		m.forgetMockFixtureHosts()
	}
	if m.testBeforeStateReset != nil {
		m.testBeforeStateReset()
	}
	m.mu.Lock()
	m.resetStateLocked()
	m.metricsHistory.Reset()
	m.mu.Unlock()
	// Advance the fence again once source state has been replaced so any
	// refresh that acquired a scope between the first advance and
	// resetStateLocked cannot certify pre-reset state as current for the
	// post-reset epoch.
	m.mockModeFence.advance()
	if enable {
		m.StopDiscoveryService()
	}
	m.mockModeAligned = enable
	switches := mockModeSwitchCount.Load()
	m.mockModeSwitchesSeen = switches
	m.mockModeAlignedAtomic.Store(enable)
	m.mockModeSwitchesAtomic.Store(switches)
}

// resumeAfterMockModeSwitch restarts the mode-dependent runtime of a monitor
// whose Start loop has joined the switches, once every monitor has ended its
// epoch. A monitor that has not joined yet starts that runtime itself when it
// does (Start sets its runtime context first), and one whose loop has stopped
// only broadcasts.
func (m *Monitor) resumeAfterMockModeSwitch(enable, running bool) {
	m.mu.RLock()
	ctx := m.runtimeCtx
	hub := m.wsHub
	m.mu.RUnlock()
	if !running || (ctx != nil && ctx.Err() != nil) {
		ctx = nil
	}

	if enable && ctx != nil {
		m.startMockMetricsSampler(ctx)
	}

	if hub != nil {
		m.broadcastCurrentState(hub)
	}

	if enable && ctx != nil && keepRealPollingInMockMode() {
		// Keep real metrics flowing while mock mode is enabled.
		go m.poll(ctx, hub)
	}

	if !enable && ctx != nil {
		// Kick off an immediate poll to repopulate state with live data.
		go m.poll(ctx, hub)
		if hub != nil {
			expectedSwitchCount := mockModeSwitchCount.Load()
			go m.startDiscoveryServiceIfEnabled(ctx, hub, expectedSwitchCount)
		}
	}
}

func (m *Monitor) resetStateLocked() {
	m.state = models.NewState()
	m.state.Stats = models.Stats{
		StartTime: m.startTime,
		Version:   "2.0.0-go",
	}
	m.installNodeAgentSplitDeciderLocked()
}

// installNodeAgentSplitDeciderLocked makes the state hold back node<->agent
// links the operator split in the resource store, so the monitor's own link
// agrees with the registry's rows. Callers hold m.mu.
func (m *Monitor) installNodeAgentSplitDeciderLocked() {
	if m.state == nil {
		return
	}
	decider, _ := m.resourceStore.(models.NodeAgentSplitDecider)
	m.state.SetNodeAgentSplitDecider(decider)
}

// nodeAgentSplitFilter reports, for a polled node, whether a read-state host
// is an agent the operator split from it. Nil when no resource store holds
// operator decisions.
func (m *Monitor) nodeAgentSplitFilter(node models.Node) func(*unifiedresources.HostView) bool {
	m.mu.RLock()
	decider, _ := m.resourceStore.(models.NodeAgentSplitDecider)
	m.mu.RUnlock()
	if decider == nil {
		return nil
	}
	return func(host *unifiedresources.HostView) bool {
		return decider.ProxmoxNodeAgentSplit(node, hostFromReadStateView(host))
	}
}

// GetStartTime returns the monitor start time
func (m *Monitor) GetStartTime() time.Time {
	return m.startTime
}

// GetDiscoveryService returns the discovery service
func (m *Monitor) GetDiscoveryService() *discovery.Service {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.discoveryService
}

// StartDiscoveryService starts the discovery service if not already running
func (m *Monitor) startDiscoveryServiceIfEnabled(ctx context.Context, wsHub *websocket.Hub, expectedSwitchCount uint64) {
	config.Mu.RLock()
	m.mu.Lock()
	enabled := m.config != nil && m.config.DiscoveryEnabled
	subnet := ""
	if m.config != nil {
		subnet = m.config.DiscoverySubnet
	}
	config.Mu.RUnlock()
	defer m.mu.Unlock()

	if !enabled || m.discoveryService != nil || ctx.Err() != nil ||
		m.retired.Load() || mock.IsMockEnabled() ||
		m.mockModeAlignedAtomic.Load() || mockModeSwitchCount.Load() != expectedSwitchCount {
		return
	}
	if subnet == "" {
		subnet = "auto"
	}
	cfgProvider := func() config.DiscoveryConfig {
		return m.discoveryConfigSnapshot()
	}
	m.discoveryService = discovery.NewService(wsHub, m.orgID, 5*time.Minute, subnet, cfgProvider)
	if m.discoveryService != nil {
		m.discoveryService.Start(ctx)
		log.Info().Str("subnet", subnet).Msg("discovery service started")
	} else {
		log.Error().Msg("failed to create discovery service")
	}
}

func (m *Monitor) StartDiscoveryService(ctx context.Context, wsHub *websocket.Hub, subnet string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.discoveryService != nil {
		log.Debug().Msg("discovery service already running")
		return
	}

	if subnet == "" {
		subnet = "auto"
	}

	cfgProvider := func() config.DiscoveryConfig {
		return m.discoveryConfigSnapshot()
	}

	m.discoveryService = discovery.NewService(wsHub, m.orgID, 5*time.Minute, subnet, cfgProvider)
	if m.discoveryService != nil {
		m.discoveryService.Start(ctx)
		log.Info().Str("subnet", subnet).Msg("discovery service started")
	} else {
		log.Error().Msg("failed to create discovery service")
	}
}

// StopDiscoveryService stops the discovery service if running
func (m *Monitor) StopDiscoveryService() {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.discoveryService != nil {
		m.discoveryService.Stop()
		m.discoveryService = nil
		log.Info().Msg("discovery service stopped")
	}
}

// EnableTemperatureMonitoring enables temperature data collection
func (m *Monitor) EnableTemperatureMonitoring() {
	// Temperature collection is always enabled when tempCollector is initialized
	// This method exists for interface compatibility
	log.Info().Msg("temperature monitoring enabled")
}

// DisableTemperatureMonitoring disables temperature data collection
func (m *Monitor) DisableTemperatureMonitoring() {
	// Temperature collection is always enabled when tempCollector is initialized
	// This method exists for interface compatibility
	log.Info().Msg("temperature monitoring disabled")
}

// SetResourceStore sets the resource store and immediately backfills it, even
// when the same store is supplied again. Use SetResourceStoreAndProviders for
// repeatable router/tenant initialization without redundant full refreshes.
func (m *Monitor) SetResourceStore(store ResourceStoreInterface) {
	m.wireResourceStoreAndProviders(store, nil, true)
}

// SetResourceStoreAndProviders attaches the store and a batch of provider
// updates in one critical section, then publishes once if anything changed.
// Omitted sources are unchanged; an explicit nil withdraws a source. Like a
// mock-mode switch, changing dependencies must not run inside an admitted
// alert callback: it joins old alert calls before the new binding can publish.
func (m *Monitor) SetResourceStoreAndProviders(store ResourceStoreInterface, providers map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider) {
	m.wireResourceStoreAndProviders(store, providers, false)
}

// sameWiredValue treats uncomparable dependency values as changed, never as a
// reason to panic or silently skip a refresh.
func sameWiredValue(a, b any) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}

func (m *Monitor) wireResourceStoreAndProviders(store ResourceStoreInterface, providers map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider, force bool) {
	if m == nil {
		return
	}
	m.resourceWiringMu.Lock()
	if thresholdStore, ok := store.(StaleThresholdResourceStore); ok {
		thresholdStore.SetStaleThresholds(m.resourceStaleThresholds())
	}

	m.mu.Lock()
	_, providersChanged := m.registerSupplementalProvidersLocked(providers)
	storeChanged := !sameWiredValue(m.resourceStore, store)
	m.resourceStore = store
	incidentStore := m.incidentStore
	m.installNodeAgentSplitDeciderLocked()
	changed := storeChanged || providersChanged
	if changed {
		m.resourceWiringGeneration.Add(1)
	}
	m.mu.Unlock()
	if refreshable, ok := store.(interface{ SetReadRefresher(func()) }); ok {
		// Readers that hold the store itself (Patrol) refresh through it.
		refreshable.SetReadRefresher(m.refreshUnifiedResourceReadForReader)
	}

	if storeChanged || force {
		m.installOperatorIntentResolver(store)
		if incidentStore != nil {
			timelineStore, _ := store.(memory.IncidentTimelineStore)
			incidentStore.SetResourceTimelineStore(timelineStore)
			if timelineStore != nil {
				// Router/health serving must not wait for backlog projection.
				m.scheduleAlertProjectionCatchUp()
			}
		}
	}
	m.resourceWiringMu.Unlock()

	if changed {
		// The epoch guards dependency-derived alerts as well as mode-derived
		// ones. No active alert is cleared here; the new inventory evaluates
		// them normally. No monitor/state lock is held while joining old calls.
		m.mockModeFence.advance()
	}

	if changed || force {
		m.backfillResourceStore(false)
	}
}

func (m *Monitor) backfillResourceStore(allowEmptyState bool) {
	// Bare monitor fixtures have no state. Read the pointer under the same
	// lock used by a mock switch replacing it.
	m.mu.RLock()
	ready := m.resourceStore != nil && (m.state != nil || allowEmptyState)
	m.mu.RUnlock()
	if ready {
		m.updateResourceStore(m.currentStateWithScope())
	}
}

// SetSupplementalRecordsProvider preserves the single-source explicit-refresh
// behavior, including when the supplied provider is unchanged.
func (m *Monitor) SetSupplementalRecordsProvider(source unifiedresources.DataSource, provider MonitorSupplementalRecordsProvider) {
	m.SetSupplementalRecordsProviders(map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider{source: provider})
}

// SetSupplementalRecordsProviders applies a batch of source updates and
// refreshes once. Empty source names are ignored; nil withdraws a provider.
// Changed bindings have the same alert-callback restriction as the combined setter.
func (m *Monitor) SetSupplementalRecordsProviders(providers map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider) {
	if m == nil {
		return
	}
	m.resourceWiringMu.Lock()
	m.mu.Lock()
	usable, changed := m.registerSupplementalProvidersLocked(providers)
	if changed {
		m.resourceWiringGeneration.Add(1)
	}
	m.mu.Unlock()
	m.resourceWiringMu.Unlock()
	if changed {
		m.mockModeFence.advance()
	}
	if usable {
		// Source-native providers can publish into a store even before a
		// legacy state exists (including minimally initialized monitors).
		m.backfillResourceStore(true)
	}
}

// The caller holds m.mu. Compare and update every source in the same section
// as the store binding, so a refresh can never capture half a wiring batch.
func (m *Monitor) registerSupplementalProvidersLocked(providers map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider) (usable, changed bool) {
	for source, provider := range providers {
		normalized := unifiedresources.DataSource(strings.ToLower(strings.TrimSpace(string(source))))
		if normalized == "" {
			continue
		}
		usable = true
		previous, registered := m.supplementalProviders[normalized]
		if provider == nil {
			if registered {
				delete(m.supplementalProviders, normalized)
				changed = true
			}
			continue
		}
		if !registered || !sameWiredValue(previous, provider) {
			changed = true
		}
		if m.supplementalProviders == nil {
			m.supplementalProviders = make(map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider)
		}
		m.supplementalProviders[normalized] = provider
	}
	return usable, changed
}

// SetLicenseChecker wires the commercial feature gate used by monitoring-owned
// Pro behaviour. It mirrors the alert manager's checker so entitlement lookups
// stay request-free inside the polling loop.
func (m *Monitor) SetLicenseChecker(checker func(feature string) bool) {
	if m == nil {
		return
	}
	m.licenseCheckerMu.Lock()
	m.licenseChecker = checker
	m.licenseCheckerMu.Unlock()
}

func (m *Monitor) hasLicensedFeature(feature string) bool {
	if m == nil {
		return false
	}
	m.licenseCheckerMu.RLock()
	checker := m.licenseChecker
	m.licenseCheckerMu.RUnlock()
	if checker == nil {
		return false
	}
	return checker(feature)
}

// SetRecoveryManager wires the recovery store manager for best-effort ingestion of
// recovery points derived from polled backup/snapshot data.
func (m *Monitor) SetRecoveryManager(manager *recoverymanager.Manager) {
	m.mu.Lock()
	m.recoveryManager = manager
	orgID := strings.TrimSpace(m.orgID)
	hasPBSDirectConnection := m.config != nil && len(m.config.PBSInstances) > 0
	m.mu.Unlock()

	if !hasPBSDirectConnection || manager == nil {
		return
	}

	// Try cleanup during wiring so monitors that are already running still get
	// the migration once a recovery manager becomes available. Capture the
	// snapshot synchronously above so the background goroutine does not read
	// shared config slices concurrently with a subsequent monitor reload.
	go m.purgeStalePVEPBSBackupsBestEffortWithSnapshot(context.Background(), manager, orgID)
}

// GetNotificationManager returns the notification manager
func (m *Monitor) GetNotificationManager() *notifications.NotificationManager {
	return m.notificationMgr
}

// GetConfigPersistence returns the config persistence manager
func (m *Monitor) GetConfigPersistence() *config.ConfigPersistence {
	return m.configPersist
}

// GetMetricsStore returns the persistent metrics store
func (m *Monitor) GetMetricsStore() *metrics.Store {
	return m.metricsStore
}

// GetMetricsHistory returns the in-memory metrics history for trend analysis
// This is used by the AI context builder to compute trends and predictions
func (m *Monitor) GetMetricsHistory() *MetricsHistory {
	return m.metricsHistory
}

// GetUnifiedResources returns the current unified resource view for this monitor.
// Returns nil when no resource store is configured.
func (m *Monitor) GetUnifiedResources() []unifiedresources.Resource {
	if m == nil {
		return nil
	}

	m.mu.RLock()
	store := m.resourceStore
	m.mu.RUnlock()
	if store == nil {
		return nil
	}

	return store.GetAll()
}

// MetricsTargetForResource resolves the metrics-store target for a canonical
// unified resource ID. Resolution goes through the canonical unified view
// (the same re-ingested registry the UI and /api/state read) because
// callers hold IDs from that view: the raw resource store's canonical IDs
// depend on per-boot ingest order for merged-source hosts, so the view and
// the store can disagree about the same machine's ID. The raw store stays
// as a fallback. Returns nil when nothing can resolve a target.
func (m *Monitor) MetricsTargetForResource(resourceID string) *unifiedresources.MetricsTarget {
	if m == nil {
		return nil
	}

	// Mock mode resolves from the cached view's captured targets and never
	// asks the view again: this runs once per resource and windowed metric in
	// every alert pass, and the fixture's data version moves on every tick
	// (see mockMetricsTarget).
	target, fromMockView := m.mockMetricsTarget(resourceID)
	if target != nil {
		return target
	}
	if !fromMockView {
		if view := m.GetUnifiedReadStateOrSnapshot(); view != nil {
			if resolver, ok := view.(MetricsTargetResourceStore); ok {
				if target := resolver.MetricsTargetForResource(resourceID); target != nil {
					return target
				}
			}
		}
	}

	m.mu.RLock()
	store := m.resourceStore
	m.mu.RUnlock()
	if store == nil {
		return nil
	}

	resolver, ok := store.(MetricsTargetResourceStore)
	if !ok {
		return nil
	}
	return resolver.MetricsTargetForResource(resourceID)
}

// resourceChangeTimeline is the slice of the resource store needed to read
// the recorded state timeline for a canonical resource ID.
type resourceChangeTimeline interface {
	GetRecentChanges(canonicalID string, since time.Time, limit int) ([]unifiedresources.ResourceChange, error)
}

// RecentResourceChanges returns the recorded change timeline for a canonical
// unified resource ID since the given time, newest first (store order).
// Returns nil when no resource store is wired or it does not record changes.
func (m *Monitor) RecentResourceChanges(resourceID string, since time.Time, limit int) []unifiedresources.ResourceChange {
	if m == nil {
		return nil
	}

	m.mu.RLock()
	store := m.resourceStore
	m.mu.RUnlock()
	if store == nil {
		return nil
	}

	timeline, ok := store.(resourceChangeTimeline)
	if !ok {
		return nil
	}
	changes, err := timeline.GetRecentChanges(resourceID, since, limit)
	if err != nil {
		log.Warn().Err(err).Str("resourceID", resourceID).Msg("failed to read resource change timeline")
		return nil
	}
	return changes
}

type monitorUnifiedStateView struct {
	resources      []unifiedresources.Resource
	mockMode       bool
	readState      unifiedresources.ReadState
	readGeneration unifiedresources.ReadGeneration
	freshness      time.Time
	metricsTargets MetricsTargetResourceStore
	// staleThresholds are those the listed resources' registry generation
	// was judged by; nil means the registry defaults.
	staleThresholds map[unifiedresources.DataSource]time.Duration
}

type unifiedResourceReadStateLister interface {
	GetAll() []unifiedresources.Resource
}

type unifiedResourceProjectionLister interface {
	GetAllWithMetricsTargets() ([]unifiedresources.Resource, map[string]unifiedresources.MetricsTarget)
}

// This resolver never falls through to the live store, including for an
// unknown ID. A missing target belongs to this captured generation too.
type projectionMetricsTargets map[string]unifiedresources.MetricsTarget

func (targets projectionMetricsTargets) MetricsTargetForResource(id string) *unifiedresources.MetricsTarget {
	target, ok := targets[unifiedresources.CanonicalResourceID(id)]
	if !ok {
		return nil
	}
	return &target
}

func unifiedProjectionResources(lister unifiedResourceReadStateLister) ([]unifiedresources.Resource, MetricsTargetResourceStore) {
	if projection, ok := lister.(unifiedResourceProjectionLister); ok {
		resources, targets := projection.GetAllWithMetricsTargets()
		return resources, projectionMetricsTargets(targets)
	}
	return lister.GetAll(), nil
}

func monitorUnifiedStateViewFromSnapshot(snapshot models.StateSnapshot) monitorUnifiedStateView {
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	adapter := unifiedresources.NewMonitorAdapter(registry)
	resources, targets := unifiedProjectionResources(adapter)
	return monitorUnifiedStateView{
		resources:      resources,
		readState:      adapter,
		freshness:      snapshot.LastUpdate,
		metricsTargets: targets,
	}
}

func monitorUnifiedStateViewFromResources(resources []unifiedresources.Resource, freshness time.Time) monitorUnifiedStateView {
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestResources(resources)
	adapter := unifiedresources.NewMonitorAdapter(registry)
	resources, targets := unifiedProjectionResources(adapter)
	return monitorUnifiedStateView{
		resources:      resources,
		readState:      adapter,
		freshness:      freshness,
		metricsTargets: targets,
	}
}

func (m *Monitor) unifiedStateViewWithStandaloneHostContinuity(view monitorUnifiedStateView) monitorUnifiedStateView {
	if m == nil || view.readState == nil {
		return view
	}

	readState := m.readStateWithStandaloneHostContinuity(view.readState)
	view.readState = readState

	lister, ok := readState.(unifiedResourceReadStateLister)
	if !ok {
		return view
	}

	resources, targets, thresholds, gen := unifiedProjectionResourcesWithStaleThresholds(lister)
	view.resources = resources
	view.readGeneration = gen
	view.metricsTargets = targets
	view.staleThresholds = thresholds
	if view.freshness.IsZero() {
		view.freshness = latestUnifiedResourceLastSeen(resources)
	}
	return view
}

func latestUnifiedResourceLastSeen(resources []unifiedresources.Resource) time.Time {
	var latest time.Time
	for _, resource := range resources {
		if resource.LastSeen.After(latest) {
			latest = resource.LastSeen
		}
	}
	return latest
}

func (m *Monitor) currentUnifiedStateView() monitorUnifiedStateView {
	if m == nil {
		return monitorUnifiedStateView{}
	}

	if mock.IsMockEnabled() {
		// Read the version and links before the snapshot so a tick or
		// rebuild landing in between caches newer data under an older
		// token (harmless rebuild next call) rather than ever serving stale
		// data under a newer one. The structure revision goes first: the
		// fixture advances its data version before its revision, so a
		// reader that sees a new revision also reads the new version and
		// never memoizes the previous estate under it
		// (mock.FixtureStructureRevision).
		structure := mock.FixtureStructureRevision()
		version := mock.FixtureDataVersion()
		links := m.resourceStoreManualLinks()
		m.mockUnifiedViewMu.Lock()
		if m.mockUnifiedViewValid && m.mockUnifiedViewVersion == version && sameManualLinks(m.mockUnifiedViewLinks, links) {
			view := m.mockUnifiedView
			view.mockMode = true
			m.mockUnifiedViewMu.Unlock()
			return view
		}
		m.mockUnifiedViewMu.Unlock()

		// The fixture graph knows no link store, so the operator's links,
		// as the resource store's current generation applied them, are
		// applied while it is built, at each ingest stage like the live
		// rebuild. Its registry has no store: fixture data never reaches
		// durable state through it.
		resources, freshness := mock.UnifiedResourceSnapshotWithLinks(links)
		if len(resources) > 0 || !freshness.IsZero() {
			// Consumers share this view between ticks, mirroring the
			// sharing semantics the persistent-store ReadState path has
			// always had in real mode: views are read-only.
			view := monitorUnifiedStateViewFromResources(resources, freshness)
			view.mockMode = true
			m.mockUnifiedViewMu.Lock()
			// Readers key caches on freshness: the resources API reuses
			// its registry, seeded from this list, while freshness is
			// equal. A link change alters the view without moving any
			// fixture timestamp, and a slow build can publish after a
			// newer one, so freshness is assigned here, in publication
			// order: a view built from the fixture freshness and links of
			// the one it replaces keeps its freshness, and any other view
			// gets one later than every view published before it. Fixture
			// freshness stands in for the fixture data here, as it already
			// does for that cache.
			fixtureFreshness := view.freshness
			if m.mockUnifiedViewValid {
				previous := m.mockUnifiedView.freshness
				if fixtureFreshness.Equal(m.mockUnifiedViewFixtureAt) && sameManualLinks(m.mockUnifiedViewLinks, links) {
					view.freshness = previous
				} else if !view.freshness.After(previous) {
					view.freshness = previous.Add(time.Nanosecond)
				}
			}
			m.mockUnifiedView = view
			m.mockUnifiedViewFixtureAt = fixtureFreshness
			m.mockUnifiedViewVersion = version
			m.mockUnifiedViewStructure = structure
			m.mockUnifiedViewLinks = links
			m.mockUnifiedViewValid = true
			m.mockUnifiedViewMu.Unlock()
			return view
		}
		view := monitorUnifiedStateViewFromSnapshot(m.GetState())
		view.mockMode = true
		return view
	}

	m.mu.RLock()
	store := m.resourceStore
	state := m.state
	m.mu.RUnlock()

	if store == nil {
		return m.unifiedStateViewWithStandaloneHostContinuity(monitorUnifiedStateViewFromSnapshot(m.GetState()))
	}

	freshness := unifiedResourceFreshness(store, state)

	if readState, ok := store.(unifiedresources.ReadState); ok {
		// The continuity view lists this same store (or its overlay) below.
		// Cloning here too discarded a complete registry on every broadcast.
		return m.unifiedStateViewWithStandaloneHostContinuity(monitorUnifiedStateView{
			readState: readState,
			freshness: freshness,
		})
	}

	resources := store.GetAll()
	if len(resources) > 0 || state == nil {
		return m.unifiedStateViewWithStandaloneHostContinuity(monitorUnifiedStateViewFromResources(resources, freshness))
	}

	return m.unifiedStateViewWithStandaloneHostContinuity(monitorUnifiedStateViewFromSnapshot(m.GetState()))
}

// manualLinkResourceStore is implemented by resource stores that apply the
// operator's manual links (MonitorAdapter).
type manualLinkResourceStore interface {
	ManualLinks() []unifiedresources.ResourceLink
}

// resourceStoreManualLinks returns the operator links the resource store's
// current generation applied, or nil when the store applies none.
func (m *Monitor) resourceStoreManualLinks() []unifiedresources.ResourceLink {
	m.mu.RLock()
	store := m.resourceStore
	m.mu.RUnlock()
	linkStore, ok := store.(manualLinkResourceStore)
	if !ok {
		return nil
	}
	return linkStore.ManualLinks()
}

// sameManualLinks reports whether two link lists fold the same resources in
// the same order. The reason and author do not change a fold, but the creation
// time can: among otherwise equal candidates a chain of links folds into the
// primary of its earliest-created link (unifiedresources linkChainRootLocked),
// so lists that differ only in a creation time can leave a different row
// standing.
func sameManualLinks(a, b []unifiedresources.ResourceLink) bool {
	return slices.EqualFunc(a, b, func(x, y unifiedresources.ResourceLink) bool {
		return x.ResourceA == y.ResourceA && x.ResourceB == y.ResourceB && x.PrimaryID == y.PrimaryID &&
			x.CreatedAt.Equal(y.CreatedAt)
	})
}

func (m *Monitor) currentUnifiedResourceFreshness() time.Time {
	if m == nil {
		return time.Time{}
	}

	m.mu.RLock()
	store := m.resourceStore
	state := m.state
	m.mu.RUnlock()
	return unifiedResourceFreshness(store, state)
}

func unifiedResourceFreshness(store ResourceStoreInterface, state *models.State) time.Time {
	freshness := time.Time{}
	if freshnessStore, ok := store.(UnifiedResourceFreshnessStore); ok {
		freshness = freshnessStore.UnifiedResourceFreshness()
	}
	if freshness.IsZero() && state != nil {
		freshness = state.GetLastUpdate()
	}
	return freshness
}

// UnifiedResourceSnapshot returns a canonical unified-resource seed plus the
// associated freshness marker. In mock mode it returns the shared mock
// unified-resource fixture graph rather than the live resource store.
func (m *Monitor) UnifiedResourceSnapshot() ([]unifiedresources.Resource, time.Time) {
	// REST /api/resources seeds its registry from this snapshot. Apply the
	// same user-metadata hydration (container customUrl) as the websocket
	// broadcast path, so the two payload shapes cannot drift.
	resources, freshness, _ := m.UnifiedResourceSnapshotWithStaleThresholds()
	return resources, freshness
}

// GetUnifiedReadState returns a typed unified read-state provider when the
// configured resource store supports it.
func (m *Monitor) GetUnifiedReadState() unifiedresources.ReadState {
	if m == nil {
		return nil
	}

	m.mu.RLock()
	store := m.resourceStore
	m.mu.RUnlock()
	if store == nil {
		return nil
	}

	readState, ok := store.(unifiedresources.ReadState)
	if !ok {
		return nil
	}
	return readState
}

// GetUnifiedReadStateOrSnapshot returns unified read-state when available.
// If the monitor has not been wired with a resource store yet, it creates an
// ephemeral snapshot-backed adapter to preserve read access without exposing
// direct state reads to consumer packages.
func (m *Monitor) GetUnifiedReadStateOrSnapshot() unifiedresources.ReadState {
	if m == nil {
		return nil
	}
	// A store that is itself the read state needs no view. Building one
	// deep-clones every resource, twice, only for this caller to discard the
	// copies, and alert evaluation reaches here once per resource per poll
	// through the default CPU evaluation window, which made every poll cost
	// grow with the square of the estate (#2199).
	if !mock.IsMockEnabled() {
		if readState := m.GetUnifiedReadState(); readState != nil {
			return m.readStateWithStandaloneHostContinuity(readState)
		}
	}
	return m.currentUnifiedStateView().readState
}

// currentModeReadState is GetUnifiedReadStateOrSnapshot for callers that act
// on the inventory it lists: those that open or remove alerts from it (Docker
// pruning, backup and snapshot guest lookups) and the pollers' previous-state
// carry, which writes it back into live state. After leaving mock mode the
// registry may still hold the fixture estate until an undisturbed rebuild in
// the new epoch replaces it, so they get a view of current state meanwhile.
// The view lists the state snapshot without provider-owned supplemental
// resources or persisted manual links and copies the whole estate, so it is
// only for callers outside per-resource loops. The links stay out because the
// view is a plain projection of current state for a short window: the links
// still apply in the registry once a rebuild in the new epoch lands. Meanwhile
// typed lookups see linked resources unmerged; the previous-state carry, for
// one, loses a manually linked agent's memory.
func (m *Monitor) currentModeReadState() unifiedresources.ReadState {
	if m == nil {
		return nil
	}
	if !mock.IsMockEnabled() && m.GetUnifiedReadState() != nil && !m.mockModeFence.registryCurrent() {
		return m.unifiedStateViewWithStandaloneHostContinuity(monitorUnifiedStateViewFromSnapshot(m.GetState())).readState
	}
	return m.GetUnifiedReadStateOrSnapshot()
}

// shouldSkipNodeMetrics returns true if we should skip detailed metric polling
// for the given node because a host agent is providing richer data.
// This helps reduce API load when agents are active.
func (m *Monitor) shouldSkipNodeMetrics(nodeName string) bool {
	m.mu.RLock()
	store := m.resourceStore
	m.mu.RUnlock()

	if store == nil {
		return false
	}

	should := store.ShouldSkipAPIPolling(nodeName)
	if should {
		log.Debug().
			Str("node", nodeName).
			Msg("Skipping detailed node metrics - host agent provides data")
	}
	return should
}

// readPathRegistryFreshness bounds how stale the unified registry may be
// when a read path (state API, websocket hydrate) serves it without
// rebuilding. It only needs to be wide enough to collapse same-cycle rebuild
// storms (agent report + broadcast + state request); it must stay well under
// the poll cadence so every poll-cycle broadcast still publishes a fresh
// registry.
const readPathRegistryFreshness = 2 * time.Second

// readRefreshResourceStore is implemented by stores whose read paths can
// refresh without queueing behind ingest rebuilds (see MonitorAdapter).
type readRefreshResourceStore interface {
	TryReplaceRegistryForRead(snapshot models.StateSnapshot, maxAge time.Duration, supply func() map[unifiedresources.DataSource][]unifiedresources.IngestRecord) bool
}

// updateResourceStoreForRead keeps the resource store fresh on behalf of a
// read path. Ingest boundaries (agent reports) call updateResourceStore and
// always rebuild; serving state must not redo work an ingest just did, and
// above all must not queue behind an in-flight rebuild whose change-record
// and identity-pin persistence can take seconds per transaction on slow
// volumes (#1665: /api/state stuck for minutes with SQLite on NFS).
func (m *Monitor) updateResourceStoreForRead(state models.StateSnapshot, scope mockModeScope) {
	m.updateResourceStoreForReadWithin(state, scope, readPathRegistryFreshness)
}

// updateResourceStoreForBroadcastRead preserves synchronous cold-start store
// population, while coalescing warm stale refreshes into a single background
// worker so HTTP/WS state reads never stall behind registry rebuilds.
func (m *Monitor) updateResourceStoreForBroadcastRead(state models.StateSnapshot, scope mockModeScope) {
	if !scope.current() {
		return
	}
	binding := m.captureResourceStoreBinding()
	store := binding.store
	if store == nil {
		return
	}
	if _, ok := store.(readRefreshResourceStore); !ok {
		m.updateResourceStore(state, scope)
		return
	}
	timed, hasTimer := store.(interface{ LastRebuiltAt() time.Time })
	if !hasTimer {
		m.updateResourceStoreForReadWithin(state, scope, readPathRegistryFreshness)
		return
	}
	last := timed.LastRebuiltAt()
	if last.IsZero() {
		m.updateResourceStoreForReadWithin(state, scope, readPathRegistryFreshness)
		return
	}
	if time.Since(last) < readPathRegistryFreshness {
		return
	}
	m.readRefreshMu.Lock()
	if m.retired.Load() || m.readRefreshStopped || m.readRefreshInFlight {
		m.readRefreshMu.Unlock()
		return
	}
	m.readRefreshInFlight = true
	m.readRefreshWG.Add(1)
	m.readRefreshMu.Unlock()
	go func() {
		defer func() {
			m.readRefreshMu.Lock()
			m.readRefreshInFlight = false
			m.readRefreshMu.Unlock()
			m.readRefreshWG.Done()
		}()
		m.updateResourceStoreForReadWithin(state, scope, readPathRegistryFreshness)
	}()
}

// updateResourceStoreForReadWithin is updateResourceStoreForRead with the
// freshness window a warm store may serve without a rebuild. Zero always
// rebuilds unless an ingest is publishing at that moment.
func (m *Monitor) updateResourceStoreForReadWithin(state models.StateSnapshot, scope mockModeScope, maxAge time.Duration) {
	if !scope.current() {
		return
	}
	binding := m.captureResourceStoreBinding()
	store := binding.store
	if store == nil {
		return
	}
	readStore, ok := store.(readRefreshResourceStore)
	if !ok {
		m.updateResourceStore(state, scope)
		return
	}

	// Preserve the cheap fresh-read path and the cold-start build guarantee.
	// A warm read never waits behind an ingest publication. Records themselves
	// are repeatable; collect them outside both publication and adapter locks.
	cold := false
	if timed, ok := store.(interface{ LastRebuiltAt() time.Time }); ok {
		last := timed.LastRebuiltAt()
		cold = last.IsZero()
		if !cold && maxAge > 0 && time.Since(last) < maxAge {
			return
		}
	}
	if thresholdStore, ok := store.(StaleThresholdResourceStore); ok {
		thresholdStore.SetStaleThresholds(m.resourceStaleThresholds())
	}
	snapshotForStore := unifiedresources.SnapshotWithoutSources(state, binding.providers.ownedSnapshotSources(m))
	recordsBySource := binding.providers.recordsBySource(m)
	if cold {
		m.resourcePublishMu.Lock()
	} else if !m.resourcePublishMu.TryLock() {
		return
	}
	if m.resourceWiringGeneration.Load() != binding.generation {
		m.resourcePublishMu.Unlock()
		return
	}
	rebuilt := false
	mark, published := scope.publish(func() bool {
		rebuilt = readStore.TryReplaceRegistryForRead(snapshotForStore, maxAge, func() map[unifiedresources.DataSource][]unifiedresources.IngestRecord {
			return recordsBySource
		})
		return rebuilt
	})
	m.resourcePublishMu.Unlock()
	if !published || !rebuilt {
		return
	}
	// Once admitted, this pass drains only its captured providers into its
	// captured store, even if a replacement is now wiring or publishing.
	recordSupplementalResourceChanges(store, binding.providers.changes(m))
	if m.resourceWiringGeneration.Load() == binding.generation {
		m.syncPublishedResourceStore(store, scope, mark, binding.providers)
	}
}

// syncPublishedResourceStore runs the metric and alert syncs over the registry
// a refresh just published under scope. A rebuild from an ended mock-mode
// epoch that overlapped the refresh may have replaced that registry with the
// mode the monitor left, so the alert sync runs only if none did.
func (m *Monitor) syncPublishedResourceStore(store ResourceStoreInterface, scope mockModeScope, mark uint64, providers supplementalProviderSet) {
	sources, _ := store.(resourceSourceIDStore)
	store = newResourceSnapshotStore(store)
	resources := store.GetAll()
	m.syncAllUnifiedMetrics(store, providers)
	if scope.undisturbedSince(mark) {
		// What is no longer monitored closes first. Otherwise its absence from
		// resources would read as a recovery. The second pass remembers which
		// connection the alerts raised in between are read from.
		m.resolveRemovedPlatformConnectionAlerts(sources, resources, scope, providers)
		m.resolveRemovedAvailabilityAlerts(resources, scope)
		m.syncUnifiedResourceAlertsToState(resources, scope)
		m.resolveRemovedPlatformConnectionAlerts(sources, resources, scope, providers)
	}
}

// currentStateWithScope reads the monitor state together with the mock-mode
// scope it was read in. GetState serves the fixture graph in mock mode, so a
// refresh that evaluates alerts from it must take the scope first.
//
// It feeds only the resource store and the live dashboard update, on every
// agent report and every broadcast. Neither shows a backup's file list or its
// raw verification record, so those are not copied for each stored backup.
func (m *Monitor) currentStateWithScope() (models.StateSnapshot, mockModeScope) {
	scope := m.mockModeFence.begin()
	return m.readState((*models.State).GetSnapshotForResourceRefresh), scope
}

// updateResourceStore populates the canonical resource store from current
// monitoring state. Callers use it at accepted-ingest boundaries and before
// broadcast hydration so every ReadState consumer observes the same snapshot.
// The scope must predate the read of state (see currentStateWithScope).
func (m *Monitor) updateResourceStore(state models.StateSnapshot, scope mockModeScope) {
	if !scope.current() {
		return
	}
	binding := m.captureResourceStoreBinding()
	store, generation := binding.store, binding.generation

	if store == nil {
		log.Debug().Msg("[Resources] No resource store configured, skipping population")
		return
	}

	if thresholdStore, ok := store.(StaleThresholdResourceStore); ok {
		thresholdStore.SetStaleThresholds(m.resourceStaleThresholds())
	}

	log.Debug().
		Int("nodes", len(state.Nodes)).
		Int("vms", len(state.VMs)).
		Int("containers", len(state.Containers)).
		Int("hosts", len(state.Hosts)).
		Int("dockerHosts", len(state.DockerHosts)).
		Msg("[Resources] Populating resource store from state snapshot")

	snapshotForStore := state
	ownedSources := binding.providers.ownedSnapshotSources(m)
	if len(ownedSources) > 0 {
		snapshotForStore = unifiedresources.SnapshotWithoutSources(state, ownedSources)
		sourceNames := make([]string, 0, len(ownedSources))
		for _, source := range ownedSources {
			sourceNames = append(sourceNames, string(source))
		}
		log.Debug().
			Strs("sources", sourceNames).
			Msg("[Resources] Suppressing legacy snapshot slices for provider-owned sources")
	}

	// Provider callbacks can read or re-enter the monitor. Collect without any
	// publication/wiring lock, then refuse a binding that changed meanwhile.
	if !scope.current() {
		return
	}
	recordsBySource := binding.providers.recordsBySource(m)
	m.resourcePublishMu.Lock()
	if m.resourceWiringGeneration.Load() != generation {
		m.resourcePublishMu.Unlock()
		return
	}
	mark, published := scope.publish(func() bool {
		if atomicStore, ok := store.(AtomicSnapshotResourceStore); ok {
			atomicStore.PopulateSnapshotAndSupplemental(snapshotForStore, recordsBySource)
			for source, records := range recordsBySource {
				if len(records) == 0 {
					continue
				}
				log.Debug().
					Str("source", string(source)).
					Int("records", len(records)).
					Msg("[Resources] Atomically ingested supplemental records")
			}
			return true
		}

		store.PopulateFromSnapshot(snapshotForStore)

		supplementalStore, ok := store.(SupplementalRecordStore)
		if ok {
			for source, records := range recordsBySource {
				if len(records) == 0 {
					continue
				}
				supplementalStore.PopulateSupplementalRecords(source, records)
				log.Debug().
					Str("source", string(source)).
					Int("records", len(records)).
					Msg("[Resources] Ingested supplemental records")
			}
		}

		return true
	})
	m.resourcePublishMu.Unlock()
	if !published {
		// The snapshot belongs to the mode the monitor just left.
		return
	}
	// Drain consume-once changes only for a pass that actually published. No
	// provider callback runs under resourcePublishMu, and changes already
	// drained remain history even if a subsequent rewire replaces the binding.
	recordSupplementalResourceChanges(store, binding.providers.changes(m))
	if m.resourceWiringGeneration.Load() == generation {
		m.syncPublishedResourceStore(store, scope, mark, binding.providers)
	}
}

// resourceSnapshotStore serves one GetAll clone to every consumer of a single
// store-refresh pass. The metric syncs and the alert sync each cloned the
// whole registry for themselves, up to six clones for every accepted agent
// report (#2199). Consumers of a pass only read, so they can share one
// generation.
type resourceSnapshotStore struct {
	ResourceStoreInterface
	targets   MetricsTargetResourceStore
	resources []unifiedresources.Resource
	listed    bool
}

// newResourceSnapshotStore wraps store for one refresh pass. A store that
// cannot resolve metrics targets is returned as is, so the metric syncs'
// capability checks see exactly what they would without the wrapper.
func newResourceSnapshotStore(store ResourceStoreInterface) ResourceStoreInterface {
	if store == nil {
		return nil
	}
	if _, ok := store.(*resourceSnapshotStore); ok {
		return store
	}
	targets, ok := store.(MetricsTargetResourceStore)
	if !ok {
		return store
	}
	return &resourceSnapshotStore{ResourceStoreInterface: store, targets: targets}
}

func (s *resourceSnapshotStore) GetAll() []unifiedresources.Resource {
	if !s.listed {
		s.resources = s.ResourceStoreInterface.GetAll()
		s.listed = true
	}
	return s.resources
}

func (s *resourceSnapshotStore) MetricsTargetForResource(resourceID string) *unifiedresources.MetricsTarget {
	return s.targets.MetricsTargetForResource(resourceID)
}

// refreshUnifiedResourceStoreAfterAgentStateChange makes agent removal and
// host-agent evaluation immediately visible to canonical ReadState consumers;
// accepted reports go through refreshUnifiedResourceStoreAfterAgentReport.
// WebSocket broadcasts may also rebuild the store for their own hydrate path,
// but client presence must never be the trigger that publishes agent-backed
// runtime truth or retires removed inventory.
func (m *Monitor) refreshUnifiedResourceStoreAfterAgentStateChange() {
	if m == nil || m.state == nil {
		return
	}
	m.updateResourceStore(m.currentStateWithScope())
}

// agentReportRefreshInterval bounds how often accepted agent reports refresh
// the canonical store. It matches readPathRegistryFreshness, the staleness the
// read paths already accept.
const agentReportRefreshInterval = readPathRegistryFreshness

// agentReportRefreshState throttles report-driven store refreshes to a leading
// refresh plus at most one trailing refresh per window.
type agentReportRefreshState struct {
	mu       sync.Mutex
	lastRun  time.Time
	running  bool
	pending  *time.Timer
	stopped  bool
	inFlight sync.WaitGroup
}

// refreshUnifiedResourceStoreAfterAgentReport publishes an accepted agent
// report to the canonical store. Every refresh is estate-wide, so refreshing
// on each report made total cost grow with agents times resources (#2199).
// The first report after a quiet window still refreshes before the handler
// returns. Reports within agentReportRefreshInterval of the previous refresh
// fold into one trailing refresh at the window's end, which reads the latest
// state and broadcasts it. Agent removal and host-agent evaluation keep
// refreshing immediately through refreshUnifiedResourceStoreAfterAgentStateChange.
func (m *Monitor) refreshUnifiedResourceStoreAfterAgentReport() {
	if m == nil || m.state == nil {
		return
	}
	window := m.agentReportRefreshWindow
	if window <= 0 {
		m.updateResourceStore(m.currentStateWithScope())
		return
	}

	r := &m.agentReportRefresh
	r.mu.Lock()
	if r.stopped || r.pending != nil {
		// A due trailing refresh reads state after this report was applied.
		r.mu.Unlock()
		return
	}
	now := time.Now()
	if !r.running && now.Sub(r.lastRun) >= window {
		r.running = true
		r.lastRun = now
		r.mu.Unlock()
		m.updateResourceStore(m.currentStateWithScope())
		r.mu.Lock()
		r.running = false
		r.mu.Unlock()
		return
	}
	r.inFlight.Add(1)
	r.pending = time.AfterFunc(max(window-now.Sub(r.lastRun), 0), m.runTrailingAgentReportRefresh)
	r.mu.Unlock()
}

func (m *Monitor) runTrailingAgentReportRefresh() {
	r := &m.agentReportRefresh
	defer r.inFlight.Done()
	r.mu.Lock()
	r.pending = nil
	if r.stopped {
		r.mu.Unlock()
		return
	}
	r.running = true
	r.lastRun = time.Now()
	r.mu.Unlock()

	m.updateResourceStore(m.currentStateWithScope())

	r.mu.Lock()
	r.running = false
	r.mu.Unlock()

	// No handler follows a trailing refresh, so publish it to clients here.
	m.mu.RLock()
	hub := m.wsHub
	m.mu.RUnlock()
	if hub != nil {
		m.broadcastCurrentState(hub)
	}
}

// stopAgentReportRefresh cancels a pending trailing refresh and waits for one
// already running, so none touches stores Stop is about to close.
func (m *Monitor) stopAgentReportRefresh() {
	r := &m.agentReportRefresh
	r.mu.Lock()
	r.stopped = true
	if r.pending != nil && r.pending.Stop() {
		r.pending = nil
		r.inFlight.Done()
	}
	r.mu.Unlock()
	r.inFlight.Wait()
}

func (m *Monitor) stopReadRefresh() {
	m.readRefreshMu.Lock()
	m.readRefreshStopped = true
	m.readRefreshMu.Unlock()
	m.readRefreshWG.Wait()
}

func recordSupplementalResourceChanges(store ResourceStoreInterface, changes []unifiedresources.ResourceChange) {
	if store == nil || len(changes) == 0 {
		return
	}

	recorder, ok := store.(canonicalResourceChangeRecorder)
	if !ok || recorder == nil {
		return
	}

	for _, change := range changes {
		if err := recorder.RecordChange(change); err != nil {
			log.Warn().
				Err(err).
				Str("resource_id", change.ResourceID).
				Str("change_id", change.ID).
				Str("kind", string(change.Kind)).
				Msg("failed to record supplemental canonical resource change")
		}
	}
}

// unifiedMetricSampleKey identifies one persisted unified-metric series. The
// metrics store keys rows by (resource type, resource id, metric type, tier,
// timestamp), so the replay guard must match at least those coordinates.
type unifiedMetricSampleKey struct {
	resourceType string
	resourceID   string
	metricType   string
}

// unifiedMetricSample is the last sample handed to the metrics store for a
// series. Timestamps are compared at the store's second resolution so a
// sub-second replay of the same observation is still recognised as redundant.
type unifiedMetricSample struct {
	timestampUnix int64
	value         float64
}

// unifiedMetricSyncMaxSeries bounds the replay guard so long-lived monitors
// with churning resource IDs cannot pin memory. The map is reset wholesale
// when the cap is crossed; the worst case is one extra write per series.
const unifiedMetricSyncMaxSeries = 100000

// dedupeUnifiedMetricWrites drops exact repeats of a sample already handed to
// the metrics store. The unified sync runs on ingest boundaries and on
// read-side registry rebuilds (which fire as often as every two seconds), so
// the same observation is replayed many times between polls. Each replay would
// otherwise UPDATE the same row and commit a fresh transaction, churning the
// SQLite WAL with no new data (#1966). A changed value at the same timestamp is
// still written so corrections are not lost.
func (m *Monitor) dedupeUnifiedMetricWrites(writes []metrics.WriteMetric) []metrics.WriteMetric {
	if len(writes) == 0 {
		return writes
	}

	m.unifiedMetricSyncMu.Lock()
	defer m.unifiedMetricSyncMu.Unlock()
	if m.unifiedMetricSyncLast == nil || len(m.unifiedMetricSyncLast) > unifiedMetricSyncMaxSeries {
		m.unifiedMetricSyncLast = make(map[unifiedMetricSampleKey]unifiedMetricSample, len(writes))
	}

	out := writes[:0]
	for _, write := range writes {
		key := unifiedMetricSampleKey{
			resourceType: write.ResourceType,
			resourceID:   write.ResourceID,
			metricType:   write.MetricType,
		}
		sample := unifiedMetricSample{timestampUnix: write.Timestamp.Unix(), value: write.Value}
		if previous, ok := m.unifiedMetricSyncLast[key]; ok && previous == sample {
			continue
		}
		m.unifiedMetricSyncLast[key] = sample
		out = append(out, write)
	}
	return out
}

// syncAllUnifiedMetrics runs the per-resource-type unified syncs and commits
// the surviving store writes of the batched syncs as one transaction. Each sync
// still runs the per-series replay guard, so this only changes the transaction
// boundary, not the series written, their values or their observation times.
// The syncs run serially and each previously waited for its own commit, so a
// rebuild that carried new data for several resource types opened one SQLite
// transaction per type; batching collapses that to one (#1966). Physical
// disk SMART keeps its own writer; the native CORE rates are batched.
func (m *Monitor) syncAllUnifiedMetrics(store ResourceStoreInterface, providers supplementalProviderSet) {
	if m == nil {
		return
	}
	if m.metricsStore == nil {
		// The in-memory history path still needs to run; there is no store
		// batch to collect.
		m.syncUnifiedAgentMetrics(store)
		m.syncUnifiedVMMetrics(store)
		m.syncUnifiedStorageMetrics(store)
		m.syncUnifiedAppContainerMetrics(store)
		return
	}
	var batch []metrics.WriteMetric
	sink := &batch
	m.syncUnifiedAgentMetrics(store, sink)
	m.syncUnifiedVMMetrics(store, sink)
	m.syncUnifiedStorageMetrics(store, sink)
	m.syncUnifiedAppContainerMetrics(store, sink)
	var diskHistory map[string]truenas.COREHistoryDisk
	if provider, ok := providers.manual[unifiedresources.SourceTrueNAS].(*TrueNASPoller); ok && provider != nil {
		diskHistory = provider.coreDiskRateHistory(providers.orgID)
	}
	m.syncUnifiedPhysicalDiskMetrics(store, diskHistory)
	if len(batch) > 0 {
		m.metricsStore.WriteBatchBounded(batch)
	}
}

func (m *Monitor) syncUnifiedAgentMetrics(store ResourceStoreInterface, sinks ...*[]metrics.WriteMetric) {
	if store == nil || (m.metricsHistory == nil && m.metricsStore == nil) {
		return
	}

	resolver, ok := store.(MetricsTargetResourceStore)
	if !ok {
		return
	}

	now := time.Now()
	storeWrites := make([]metrics.WriteMetric, 0)
	appendStoreWrite := func(resourceType, resourceID, metricType string, value float64, observedAt time.Time) {
		if m.metricsStore == nil {
			return
		}
		storeWrites = append(storeWrites, metrics.WriteMetric{
			ResourceType: resourceType,
			ResourceID:   resourceID,
			MetricType:   metricType,
			Value:        value,
			Timestamp:    observedAt,
			Tier:         metrics.TierRaw,
		})
	}
	seenTargets := make(map[string]struct{})
	for _, resource := range store.GetAll() {
		if resource.Type != unifiedresources.ResourceTypeAgent || resource.Metrics == nil {
			continue
		}
		if shouldSkipMockOwnedUnifiedMetricSync(resource) {
			continue
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourceAgent) ||
			monitorHasSource(resource.Sources, unifiedresources.SourceProxmox) ||
			monitorHasSource(resource.Sources, unifiedresources.SourceDocker) {
			continue
		}

		target := resolver.MetricsTargetForResource(resource.ID)
		if target == nil || target.ResourceType != "agent" || strings.TrimSpace(target.ResourceID) == "" {
			continue
		}
		targetID := strings.TrimSpace(target.ResourceID)
		if _, ok := seenTargets[targetID]; ok {
			continue
		}
		seenTargets[targetID] = struct{}{}
		metricKey := fmt.Sprintf("agent:%s", targetID)
		observedAt := unifiedResourceObservedAt(resource, now)

		// Native TrueNAS temperature must also survive the local History path.
		// A sufficiently covered ring/store read need not query native fallback.
		if monitorHasSource(resource.Sources, unifiedresources.SourceTrueNAS) && resource.Temperature != nil {
			value := *resource.Temperature
			if value > 0 && !math.IsNaN(value) && !math.IsInf(value, 0) {
				if m.metricsHistory != nil {
					m.metricsHistory.AddGuestMetric(metricKey, "temperature", value, observedAt)
				}
				appendStoreWrite("agent", targetID, "temperature", value, observedAt)
			}
		}

		if metric := resource.Metrics.CPU; metric != nil {
			value := metric.Percent
			if value == 0 {
				value = metric.Value
			}
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "cpu", value, observedAt)
			}
			appendStoreWrite("agent", targetID, "cpu", value, observedAt)
		}

		if metric := resource.Metrics.Memory; metric != nil && (metric.Total != nil || metric.Percent > 0 || metric.Used != nil) {
			value := metric.Percent
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "memory", value, observedAt)
			}
			appendStoreWrite("agent", targetID, "memory", value, observedAt)
		}

		if metric := resource.Metrics.Disk; metric != nil && (metric.Total != nil || metric.Percent > 0 || metric.Used != nil) {
			value := metric.Percent
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "disk", value, observedAt)
			}
			appendStoreWrite("agent", targetID, "disk", value, observedAt)
		}

		if metric := resource.Metrics.NetIn; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "netin", metric.Value, observedAt)
			}
			appendStoreWrite("agent", targetID, "netin", metric.Value, observedAt)
		}

		if metric := resource.Metrics.NetOut; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "netout", metric.Value, observedAt)
			}
			appendStoreWrite("agent", targetID, "netout", metric.Value, observedAt)
		}

		if metric := resource.Metrics.DiskRead; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "diskread", metric.Value, observedAt)
			}
			appendStoreWrite("agent", targetID, "diskread", metric.Value, observedAt)
		}

		if metric := resource.Metrics.DiskWrite; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "diskwrite", metric.Value, observedAt)
			}
			appendStoreWrite("agent", targetID, "diskwrite", metric.Value, observedAt)
		}
	}
	storeWrites = m.dedupeUnifiedMetricWrites(storeWrites)
	if len(sinks) > 0 && sinks[0] != nil {
		*sinks[0] = append(*sinks[0], storeWrites...)
	} else if len(storeWrites) > 0 {
		m.metricsStore.WriteBatchBounded(storeWrites)
	}
}

func (m *Monitor) syncUnifiedVMMetrics(store ResourceStoreInterface, sinks ...*[]metrics.WriteMetric) {
	if store == nil || (m.metricsHistory == nil && m.metricsStore == nil) {
		return
	}

	resolver, ok := store.(MetricsTargetResourceStore)
	if !ok {
		return
	}

	now := time.Now()
	storeWrites := make([]metrics.WriteMetric, 0)
	appendStoreWrite := func(resourceType, resourceID, metricType string, value float64, observedAt time.Time) {
		if m.metricsStore == nil {
			return
		}
		storeWrites = append(storeWrites, metrics.WriteMetric{
			ResourceType: resourceType,
			ResourceID:   resourceID,
			MetricType:   metricType,
			Value:        value,
			Timestamp:    observedAt,
			Tier:         metrics.TierRaw,
		})
	}
	seenTargets := make(map[string]struct{})
	for _, resource := range store.GetAll() {
		if resource.Type != unifiedresources.ResourceTypeVM || resource.Metrics == nil {
			continue
		}
		if shouldSkipMockOwnedUnifiedMetricSync(resource) {
			continue
		}

		// Proxmox and libvirt both have a native history writer
		// (monitor_pve_guest_helpers and monitor_libvirt), so the unified sync
		// must not add a second timeline for the same series.
		hasNativeVMWriter := strings.EqualFold(strings.TrimSpace(resource.Technology), "libvirt")
		for _, source := range resource.Sources {
			if source == unifiedresources.SourceProxmox {
				hasNativeVMWriter = true
				break
			}
		}
		if hasNativeVMWriter {
			continue
		}

		target := resolver.MetricsTargetForResource(resource.ID)
		if target == nil || target.ResourceType != "vm" || strings.TrimSpace(target.ResourceID) == "" {
			continue
		}
		targetID := strings.TrimSpace(target.ResourceID)
		if _, ok := seenTargets[targetID]; ok {
			continue
		}
		seenTargets[targetID] = struct{}{}
		observedAt := unifiedResourceObservedAt(resource, now)

		if metric := resource.Metrics.CPU; metric != nil {
			value := metric.Percent
			if value == 0 {
				value = metric.Value
			}
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(targetID, "cpu", value, observedAt)
			}
			appendStoreWrite("vm", targetID, "cpu", value, observedAt)
		}

		if metric := resource.Metrics.Memory; metric != nil && (metric.Total != nil || metric.Percent > 0 || metric.Used != nil) {
			value := metric.Percent
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(targetID, "memory", value, observedAt)
			}
			appendStoreWrite("vm", targetID, "memory", value, observedAt)
		}

		if metric := resource.Metrics.Disk; metric != nil && (metric.Total != nil || metric.Percent > 0 || metric.Used != nil) {
			value := metric.Percent
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(targetID, "disk", value, observedAt)
			}
			appendStoreWrite("vm", targetID, "disk", value, observedAt)
		}

		if metric := resource.Metrics.NetIn; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(targetID, "netin", metric.Value, observedAt)
			}
			appendStoreWrite("vm", targetID, "netin", metric.Value, observedAt)
		}

		if metric := resource.Metrics.NetOut; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(targetID, "netout", metric.Value, observedAt)
			}
			appendStoreWrite("vm", targetID, "netout", metric.Value, observedAt)
		}

		if metric := resource.Metrics.DiskRead; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(targetID, "diskread", metric.Value, observedAt)
			}
			appendStoreWrite("vm", targetID, "diskread", metric.Value, observedAt)
		}

		if metric := resource.Metrics.DiskWrite; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(targetID, "diskwrite", metric.Value, observedAt)
			}
			appendStoreWrite("vm", targetID, "diskwrite", metric.Value, observedAt)
		}
	}
	storeWrites = m.dedupeUnifiedMetricWrites(storeWrites)
	if len(sinks) > 0 && sinks[0] != nil {
		*sinks[0] = append(*sinks[0], storeWrites...)
	} else if len(storeWrites) > 0 {
		m.metricsStore.WriteBatchBounded(storeWrites)
	}
}

func (m *Monitor) syncUnifiedStorageMetrics(store ResourceStoreInterface, sinks ...*[]metrics.WriteMetric) {
	if store == nil || (m.metricsHistory == nil && m.metricsStore == nil) {
		return
	}

	resolver, ok := store.(MetricsTargetResourceStore)
	if !ok {
		return
	}

	now := time.Now()
	storeWrites := make([]metrics.WriteMetric, 0)
	appendStoreWrite := func(resourceType, resourceID, metricType string, value float64, observedAt time.Time) {
		if m.metricsStore == nil {
			return
		}
		storeWrites = append(storeWrites, metrics.WriteMetric{
			ResourceType: resourceType,
			ResourceID:   resourceID,
			MetricType:   metricType,
			Value:        value,
			Timestamp:    observedAt,
			Tier:         metrics.TierRaw,
		})
	}
	seenTargets := make(map[string]struct{})
	for _, resource := range store.GetAll() {
		if resource.Type != unifiedresources.ResourceTypeStorage || resource.Metrics == nil || resource.Metrics.Disk == nil {
			continue
		}
		if shouldSkipMockOwnedUnifiedMetricSync(resource) {
			continue
		}

		// Native Proxmox storage already writes to history during the storage poller.
		if resource.Storage != nil && resource.Storage.Platform == "" {
			hasProxmoxSource := false
			for _, source := range resource.Sources {
				if source == unifiedresources.SourceProxmox {
					hasProxmoxSource = true
					break
				}
			}
			if hasProxmoxSource {
				continue
			}
		}

		target := resolver.MetricsTargetForResource(resource.ID)
		var targetID string
		if target != nil && target.ResourceType == "storage" && strings.TrimSpace(target.ResourceID) != "" {
			targetID = strings.TrimSpace(target.ResourceID)
		} else {
			targetID = resource.ID
		}
		if _, ok := seenTargets[targetID]; ok {
			continue
		}
		seenTargets[targetID] = struct{}{}

		disk := resource.Metrics.Disk
		observedAt := unifiedMetricObservedAt(resource, disk, now)
		usage := disk.Percent
		used := int64(0)
		total := int64(0)
		free := int64(0)
		if disk.Used != nil {
			used = *disk.Used
		}
		if disk.Total != nil {
			total = *disk.Total
		}
		if total > 0 {
			free = total - used
			if usage == 0 && used > 0 {
				usage = (float64(used) / float64(total)) * 100
			}
		}

		if m.metricsHistory != nil {
			m.metricsHistory.AddStorageMetric(targetID, "usage", usage, observedAt)
			if total > 0 {
				m.metricsHistory.AddStorageMetric(targetID, "used", float64(used), observedAt)
				m.metricsHistory.AddStorageMetric(targetID, "total", float64(total), observedAt)
				m.metricsHistory.AddStorageMetric(targetID, "avail", float64(free), observedAt)
			}
		}
		appendStoreWrite("storage", targetID, "usage", usage, observedAt)
		if total > 0 {
			appendStoreWrite("storage", targetID, "used", float64(used), observedAt)
			appendStoreWrite("storage", targetID, "total", float64(total), observedAt)
			appendStoreWrite("storage", targetID, "avail", float64(free), observedAt)
		}
	}
	storeWrites = m.dedupeUnifiedMetricWrites(storeWrites)
	if len(sinks) > 0 && sinks[0] != nil {
		*sinks[0] = append(*sinks[0], storeWrites...)
	} else if len(storeWrites) > 0 {
		m.metricsStore.WriteBatchBounded(storeWrites)
	}
}

// unifiedMetricObservedAt returns the source observation time represented by a
// canonical metric. Registry rebuilds can happen several times during one
// polling cycle; using rebuild time here would turn one upstream observation
// into several distinct history samples.
func unifiedMetricObservedAt(resource unifiedresources.Resource, metric *unifiedresources.MetricValue, fallback time.Time) time.Time {
	if metric != nil && metric.Source != "" {
		if status, ok := resource.SourceStatus[metric.Source]; ok && !status.LastSeen.IsZero() {
			return status.LastSeen
		}
	}
	if !resource.LastSeen.IsZero() {
		return resource.LastSeen
	}
	return fallback
}

// unifiedResourceObservedAt resolves the source observation time for a
// canonical resource from whichever metric carries a source attribution.
// Unified syncs use it as the history timestamp so a read-side registry rebuild
// re-issuing the same observation maps to one timestamp instead of inventing a
// fresh sample each rebuild (see #1966).
func unifiedResourceObservedAt(resource unifiedresources.Resource, fallback time.Time) time.Time {
	if resource.Metrics != nil {
		for _, metric := range []*unifiedresources.MetricValue{
			resource.Metrics.CPU,
			resource.Metrics.Memory,
			resource.Metrics.Disk,
			resource.Metrics.NetIn,
			resource.Metrics.NetOut,
		} {
			if metric != nil && metric.Source != "" {
				return unifiedMetricObservedAt(resource, metric, fallback)
			}
		}
	}
	return unifiedMetricObservedAt(resource, nil, fallback)
}

func (m *Monitor) syncUnifiedPhysicalDiskMetrics(store ResourceStoreInterface, history map[string]truenas.COREHistoryDisk) {
	if store == nil || m.metricsStore == nil {
		return
	}

	resolver, ok := store.(MetricsTargetResourceStore)
	if !ok {
		return
	}

	now := time.Now()
	seenTargets := make(map[string]struct{})
	var rateWrites []metrics.WriteMetric
	for _, resource := range store.GetAll() {
		if resource.Type != unifiedresources.ResourceTypePhysicalDisk || resource.PhysicalDisk == nil {
			continue
		}
		if shouldSkipMockOwnedUnifiedMetricSync(resource) {
			continue
		}

		hasNativeWriter := false
		for _, source := range resource.Sources {
			if source == unifiedresources.SourceProxmox || source == unifiedresources.SourceAgent {
				hasNativeWriter = true
				break
			}
		}
		if hasNativeWriter {
			continue
		}

		target := resolver.MetricsTargetForResource(resource.ID)
		if target == nil || target.ResourceType != "disk" || strings.TrimSpace(target.ResourceID) == "" {
			continue
		}
		targetID := strings.TrimSpace(target.ResourceID)
		if _, ok := seenTargets[targetID]; ok {
			continue
		}
		seenTargets[targetID] = struct{}{}

		nodeName := ""
		for _, hostname := range resource.Identity.Hostnames {
			if hostname = strings.TrimSpace(hostname); hostname != "" {
				nodeName = hostname
				break
			}
		}
		if nodeName == "" {
			nodeName = firstNonEmptyString(strings.TrimSpace(resource.ParentName), strings.TrimSpace(resource.Name))
		}

		disk := models.PhysicalDisk{
			ID:              resource.ID,
			Node:            nodeName,
			DevPath:         resource.PhysicalDisk.DevPath,
			Model:           resource.PhysicalDisk.Model,
			Serial:          resource.PhysicalDisk.Serial,
			WWN:             resource.PhysicalDisk.WWN,
			Type:            resource.PhysicalDisk.DiskType,
			Size:            resource.PhysicalDisk.SizeBytes,
			Health:          resource.PhysicalDisk.Health,
			Wearout:         resource.PhysicalDisk.Wearout,
			WearoutSpent:    resource.PhysicalDisk.WearoutSpent,
			Temperature:     resource.PhysicalDisk.Temperature,
			RPM:             resource.PhysicalDisk.RPM,
			Used:            resource.PhysicalDisk.Used,
			SmartAttributes: smartAttributesFromUnifiedMeta(resource.PhysicalDisk.SMART),
			Collection:      diskinventory.CloneStatus(resource.PhysicalDisk.Collection),
			LastChecked:     resource.LastSeen,
		}
		// Write under the key readers resolve. PhysicalDiskMetricID keys on a
		// usable serial or WWN, which the target already equals, and
		// otherwise on disk.ID, so a placeholder serial must not leave the
		// canonical resource ID there.
		disk.ID = targetID
		// Anchor to the source observation time so a read-side registry rebuild
		// re-issuing the same snapshot maps to one sample instead of a fresh
		// wall-clock row (#1966).
		m.writeSMARTMetrics(disk, unifiedResourceObservedAt(resource, now))
		rateWrites = m.collectTrueNASDiskRates(rateWrites, resource, targetID, now, history[targetID])
	}
	if len(rateWrites) > 0 {
		m.metricsStore.WriteBatchBounded(rateWrites)
	}
}

func (m *Monitor) syncUnifiedAppContainerMetrics(store ResourceStoreInterface, sinks ...*[]metrics.WriteMetric) {
	if store == nil || (m.metricsHistory == nil && m.metricsStore == nil) {
		return
	}

	resolver, ok := store.(MetricsTargetResourceStore)
	if !ok {
		return
	}

	now := time.Now()
	storeWrites := make([]metrics.WriteMetric, 0)
	appendStoreWrite := func(resourceType, resourceID, metricType string, value float64, observedAt time.Time) {
		if m.metricsStore == nil {
			return
		}
		storeWrites = append(storeWrites, metrics.WriteMetric{
			ResourceType: resourceType,
			ResourceID:   resourceID,
			MetricType:   metricType,
			Value:        value,
			Timestamp:    observedAt,
			Tier:         metrics.TierRaw,
		})
	}
	seenTargets := make(map[string]struct{})
	for _, resource := range store.GetAll() {
		if resource.Type != unifiedresources.ResourceTypeAppContainer || resource.Metrics == nil {
			continue
		}
		if shouldSkipMockOwnedUnifiedMetricSync(resource) {
			continue
		}
		hasDockerSource := false
		for _, source := range resource.Sources {
			if source == unifiedresources.SourceDocker {
				hasDockerSource = true
				break
			}
		}
		if hasDockerSource {
			continue
		}

		target := resolver.MetricsTargetForResource(resource.ID)
		if target == nil || target.ResourceType != "app-container" || strings.TrimSpace(target.ResourceID) == "" {
			continue
		}
		targetID := strings.TrimSpace(target.ResourceID)
		if _, ok := seenTargets[targetID]; ok {
			continue
		}
		seenTargets[targetID] = struct{}{}
		metricKey := fmt.Sprintf("docker:%s", targetID)
		observedAt := unifiedResourceObservedAt(resource, now)

		if metric := resource.Metrics.CPU; metric != nil {
			value := metric.Percent
			if value == 0 {
				value = metric.Value
			}
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "cpu", value, observedAt)
			}
			appendStoreWrite("dockerContainer", targetID, "cpu", value, observedAt)
		}

		if metric := resource.Metrics.Memory; metric != nil && (metric.Total != nil || metric.Percent > 0) {
			value := metric.Percent
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "memory", value, observedAt)
			}
			appendStoreWrite("dockerContainer", targetID, "memory", value, observedAt)
		}

		if metric := resource.Metrics.Disk; metric != nil && (metric.Total != nil || metric.Percent > 0) {
			value := metric.Percent
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "disk", value, observedAt)
			}
			appendStoreWrite("dockerContainer", targetID, "disk", value, observedAt)
		}

		if metric := resource.Metrics.NetIn; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "netin", metric.Value, observedAt)
			}
			appendStoreWrite("dockerContainer", targetID, "netin", metric.Value, observedAt)
		}

		if metric := resource.Metrics.NetOut; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "netout", metric.Value, observedAt)
			}
			appendStoreWrite("dockerContainer", targetID, "netout", metric.Value, observedAt)
		}

		if metric := resource.Metrics.DiskRead; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "diskread", metric.Value, observedAt)
			}
			appendStoreWrite("dockerContainer", targetID, "diskread", metric.Value, observedAt)
		}

		if metric := resource.Metrics.DiskWrite; metric != nil {
			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "diskwrite", metric.Value, observedAt)
			}
			appendStoreWrite("dockerContainer", targetID, "diskwrite", metric.Value, observedAt)
		}
	}
	storeWrites = m.dedupeUnifiedMetricWrites(storeWrites)
	if len(sinks) > 0 && sinks[0] != nil {
		*sinks[0] = append(*sinks[0], storeWrites...)
	} else if len(storeWrites) > 0 {
		m.metricsStore.WriteBatchBounded(storeWrites)
	}
}

func shouldSkipMockOwnedUnifiedMetricSync(resource unifiedresources.Resource) bool {
	if !mock.IsMockEnabled() {
		return false
	}

	// In mock mode the canonical mock sampler owns chart/history continuity for
	// the entire demo estate. Unified-resource sync must not append a second
	// live timeline on top of seeded mock history for any resource class.
	_ = resource
	return true
}

func shouldSkipNativeMockStateMetricWrites() bool {
	return mock.IsMockEnabled()
}

// getUnifiedResourcesForBroadcast retrieves all resources from the store.
// Returns nil if no resource store is configured.
func (m *Monitor) getUnifiedResourcesForBroadcast() []unifiedresources.Resource {
	m.mu.RLock()
	store := m.resourceStore
	m.mu.RUnlock()

	if store == nil {
		log.Debug().Msg("[Resources] No store for broadcast")
		return nil
	}

	allResources := store.GetAll()
	log.Debug().Int("count", len(allResources)).Msg("[Resources] Got resources for broadcast")
	if len(allResources) == 0 {
		return nil
	}
	return allResources
}

// getResourcesForBroadcast retrieves all resources from the store and converts
// them to frontend format.
func (m *Monitor) getResourcesForBroadcast() []models.ResourceFrontend {
	m.mu.RLock()
	store := m.resourceStore
	m.mu.RUnlock()
	resourcesForBroadcast := m.applyPersistedMetadataToUnifiedResources(m.getUnifiedResourcesForBroadcast())
	resourcesForBroadcast = unifiedresources.AttachResourceHealth(
		resourcesForBroadcast,
		unifiedresources.BindResourceHealthAlertOwners(
			unifiedresources.ResourceHealthAlertsFromActive(m.activeAlertsSnapshot()),
			store,
		),
		time.Now().UTC(),
	)
	resources, _ := convertResourcesForBroadcast(
		resourcesForBroadcast,
		broadcastMetricsTargetResolver(store),
	)
	return resources
}

func (m *Monitor) applyPersistedMetadataToUnifiedResources(resources []unifiedresources.Resource) []unifiedresources.Resource {
	if len(resources) == 0 || m == nil {
		return resources
	}

	out := make([]unifiedresources.Resource, len(resources))
	copy(out, resources)
	m.applyPersistedMetadataToOwnedUnifiedResources(out)
	return out
}

// applyPersistedMetadataToOwnedUnifiedResources decorates rows whose slice the
// caller already owns. Like applyPersistedMetadataToUnifiedResource it writes
// only top-level row fields, so rows may still share nested state with a
// read-only registry view.
func (m *Monitor) applyPersistedMetadataToOwnedUnifiedResources(resources []unifiedresources.Resource) {
	if m == nil {
		return
	}
	for i := range resources {
		m.applyPersistedMetadataToUnifiedResource(&resources[i])
	}
}

// applyPersistedMetadataToUnifiedResource changes only a caller-owned resource
// value, never its nested registry state. Empty persisted values clear stale URLs.
func (m *Monitor) applyPersistedMetadataToUnifiedResource(resource *unifiedresources.Resource) {
	switch unifiedresources.ContractResourceType(*resource) {
	case unifiedresources.ResourceTypeAppContainer:
		if resource.Docker == nil {
			return
		}
		hostID := strings.TrimSpace(resource.Docker.HostSourceID)
		containerID := strings.TrimSpace(resource.Docker.ContainerID)
		if hostID == "" {
			return
		}
		if customURL, ok := m.dockerAppContainerCustomURL(*resource, hostID, containerID); ok {
			// The metadata record is authoritative even when empty: an
			// explicit clear must remove a stale URL still carried by an
			// older unified-resource snapshot.
			resource.CustomURL = strings.TrimSpace(customURL)
		}
	case unifiedresources.ResourceTypePod,
		unifiedresources.ResourceTypeK8sDeployment,
		unifiedresources.ResourceTypeK8sService:
		if customURL, ok := m.kubernetesWorkloadCustomURL(*resource); ok {
			resource.CustomURL = strings.TrimSpace(customURL)
		}
	case unifiedresources.ResourceTypeAgent,
		unifiedresources.ResourceType("docker-host"),
		unifiedresources.ResourceTypePBS,
		unifiedresources.ResourceTypePMG,
		unifiedresources.ResourceTypeK8sCluster,
		unifiedresources.ResourceTypeK8sNode:
		if customURL, ok := m.hostResourceCustomURL(*resource); ok {
			resource.CustomURL = customURL
		}
	}
}

func appendUniqueMetadataCandidate(candidates []string, seen map[string]struct{}, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return candidates
	}
	if _, exists := seen[value]; exists {
		return candidates
	}
	seen[value] = struct{}{}
	return append(candidates, value)
}

func hostResourceMetadataCandidates(resource unifiedresources.Resource) []string {
	candidates := make([]string, 0, 20)
	seen := make(map[string]struct{}, 20)
	add := func(value string) {
		candidates = appendUniqueMetadataCandidate(candidates, seen, value)
	}

	if resource.Docker != nil {
		add(resource.Docker.HostSourceID)
		add(resource.Docker.AgentID)
	}
	if resource.Agent != nil {
		add(resource.Agent.AgentID)
	}
	if resource.PBS != nil {
		add(resource.PBS.InstanceID)
	}
	if resource.PMG != nil {
		add(resource.PMG.InstanceID)
	}
	if resource.Kubernetes != nil {
		if unifiedresources.ContractResourceType(resource) == unifiedresources.ResourceTypeK8sNode {
			clusterID := strings.TrimSpace(resource.Kubernetes.ClusterID)
			nodeName := strings.TrimSpace(resource.Kubernetes.NodeName)
			if nodeName == "" {
				nodeName = strings.TrimSpace(resource.Name)
			}
			if clusterID != "" && nodeName != "" {
				add(clusterID + ":node:" + nodeName)
			}
			add(resource.Kubernetes.NodeUID)
		}
		add(resource.Kubernetes.ClusterID)
		add(resource.Kubernetes.AgentID)
	}
	if resource.Proxmox != nil {
		add(resource.Proxmox.SourceID)
		add(resource.Proxmox.NodeName)
	}
	if resource.DiscoveryTarget != nil {
		add(resource.DiscoveryTarget.AgentID)
		add(resource.DiscoveryTarget.ResourceID)
	}
	if resource.MetricsTarget != nil {
		add(resource.MetricsTarget.ResourceID)
	}
	if resource.Canonical != nil {
		add(resource.Canonical.PrimaryID)
		if prefixAt := strings.IndexByte(resource.Canonical.PrimaryID, ':'); prefixAt >= 0 {
			add(resource.Canonical.PrimaryID[prefixAt+1:])
		}
		for _, alias := range resource.Canonical.Aliases {
			add(alias)
		}
		for _, supersededID := range resource.Canonical.SupersededIDs {
			add(supersededID)
		}
	}
	add(resource.Identity.MachineID)
	add(resource.ID)
	add(resource.Name)
	return candidates
}

func (m *Monitor) hostResourceCustomURL(resource unifiedresources.Resource) (string, bool) {
	if m == nil {
		return "", false
	}

	candidates := hostResourceMetadataCandidates(resource)
	if unifiedresources.ContractResourceType(resource) == unifiedresources.ResourceType("docker-host") &&
		m.dockerMetadataStore != nil {
		for _, candidate := range candidates {
			if meta := m.dockerMetadataStore.GetHostMetadata(candidate); meta != nil {
				if customURL := strings.TrimSpace(meta.CustomURL); customURL != "" && !m.metadataKeyOfCloneSource(resource, candidate) {
					return customURL, true
				}
			}
		}
		return "", false
	}

	if m.hostMetadataStore != nil {
		for _, candidate := range candidates {
			if meta := m.hostMetadataStore.Get(candidate); meta != nil {
				if customURL := strings.TrimSpace(meta.CustomURL); customURL != "" && !m.metadataKeyOfCloneSource(resource, candidate) {
					return customURL, true
				}
			}
		}
	}
	return "", false
}

// metadataKeyOfCloneSource reports whether a metadata key found through the
// resource's machine ID is the ID of another live machine. Cloned machines share
// a machine ID, and the first of them has it as its own ID, so what is saved
// there belongs to that machine only.
func (m *Monitor) metadataKeyOfCloneSource(resource unifiedresources.Resource, key string) bool {
	if m.state == nil || !hostAgentIdentifiersMatch(key, resource.Identity.MachineID) {
		return false
	}
	if agent := resource.Agent; agent != nil && strings.TrimSpace(agent.AgentID) != key {
		if owner, ok := m.state.GetHost(key); ok && !unifiedresources.HostnamesEquivalent(owner.Hostname, agent.Hostname) {
			return true
		}
	}
	if docker := resource.Docker; docker != nil && strings.TrimSpace(docker.HostSourceID) != key {
		if owner, ok := m.GetDockerHost(key); ok && !unifiedresources.HostnamesEquivalent(owner.Hostname, docker.Hostname) {
			return true
		}
	}
	return false
}

func (m *Monitor) dockerAppContainerCustomURL(
	resource unifiedresources.Resource,
	hostID,
	containerID string,
) (string, bool) {
	if m == nil {
		return "", false
	}

	if m.guestMetadataStore != nil {
		// Every container on every read state misses all of these keys unless
		// an operator saved metadata for it, so the keys are built one at a
		// time and only until one is found, without a candidate list per row.
		// The order is the precedence: stable name key, resource ID, then the
		// legacy keys of dockerAppContainerGuestMetadataLegacyKeys.
		if meta := guestMetadataForKey(m.guestMetadataStore, dockerAppContainerMetadataKey(hostID, resource.Name)); meta != nil {
			return strings.TrimSpace(meta.CustomURL), true
		}
		if meta := guestMetadataForKey(m.guestMetadataStore, strings.TrimSpace(resource.ID)); meta != nil {
			return strings.TrimSpace(meta.CustomURL), true
		}
		if meta := guestMetadataForKey(m.guestMetadataStore, dockerAppContainerLegacyResourceID(hostID, containerID)); meta != nil {
			return strings.TrimSpace(meta.CustomURL), true
		}
		if meta := guestMetadataForKey(m.guestMetadataStore, dockerAppContainerLegacyMetadataKey(hostID, containerID)); meta != nil {
			return strings.TrimSpace(meta.CustomURL), true
		}
	}

	if m.dockerMetadataStore != nil {
		// The runtime key is where drawer saves used to land, so it is always at
		// least as fresh as the stable name key, which only receives
		// copy-if-missing snapshots of it. Prefer the runtime record while it
		// exists; the stable name key covers recreated containers whose old
		// runtime key no longer matches.
		if meta := m.dockerMetadataStore.Get(dockerContainerRuntimeMetadataKey(hostID, containerID)); meta != nil {
			return strings.TrimSpace(meta.CustomURL), true
		}
		if stableKey := dockerContainerNameMetadataKey(hostID, resource.Name); stableKey != "" {
			if meta := m.dockerMetadataStore.Get(stableKey); meta != nil {
				return strings.TrimSpace(meta.CustomURL), true
			}
		}
	}

	return "", false
}

// guestMetadataForKey reads one candidate key, treating an empty key as absent
// as the candidate lists it replaces did.
func guestMetadataForKey(store *config.GuestMetadataStore, key string) *config.GuestMetadata {
	if key == "" {
		return nil
	}
	return store.Get(key)
}

// broadcastResourceCatalogs carries the content-addressed dedupe catalogs the
// broadcast conversion extracts from per-resource static metadata.
type broadcastResourceCatalogs struct {
	capabilities    map[string]json.RawMessage
	actionReadiness map[string]json.RawMessage
	policies        map[string]json.RawMessage
	aiSafeSummaries map[string]string
}

// convertResourcesForBroadcast converts unified resources into the frontend
// payload shape. Distinct capability blobs are deduped into the returned
// catalog and referenced per resource via capabilitiesRef.
func convertResourcesForBroadcast(
	allResources []unifiedresources.Resource,
	metricsTargetResolvers ...MetricsTargetResourceStore,
) ([]models.ResourceFrontend, broadcastResourceCatalogs) {
	if len(allResources) == 0 {
		return []models.ResourceFrontend{}, broadcastResourceCatalogs{}
	}
	allResources = attachBroadcastMetricsTargets(
		allResources,
		firstBroadcastMetricsTargetResolver(metricsTargetResolvers),
	)
	allResources = unifiedresources.CoalescePresentationHostResources(allResources)
	return convertPresentationResourcesForBroadcast(allResources)
}

// convertPresentationResourcesForBroadcast consumes an already-coalesced
// projection. Sorting the final rows avoids retaining a second estate-sized
// array of conversion inputs and coalescing the same hosts a second time.
func convertPresentationResourcesForBroadcast(allResources []unifiedresources.Resource) ([]models.ResourceFrontend, broadcastResourceCatalogs) {
	rows, catalogs, _ := convertPresentationResourcesForBroadcastWithIndex(allResources)
	return rows, catalogs
}

func convertPresentationResourcesForBroadcastWithIndex(allResources []unifiedresources.Resource) ([]models.ResourceFrontend, broadcastResourceCatalogs, []int) {
	if len(allResources) == 0 {
		return []models.ResourceFrontend{}, broadcastResourceCatalogs{}, nil
	}

	result := make([]models.ResourceFrontend, len(allResources))
	sortKeys := make([]string, len(allResources))
	origIndices := make([]int, len(allResources))
	catalogs := broadcastResourceCatalogs{
		capabilities:    make(map[string]json.RawMessage),
		actionReadiness: make(map[string]json.RawMessage),
		policies:        make(map[string]json.RawMessage),
		aiSafeSummaries: make(map[string]string),
	}
	capIDByRaw := make(map[string]string, 8)
	readinessIDByRaw := make(map[string]string, 4)
	policyIDByRaw := make(map[string]string, 8)
	summaryIDByText := make(map[string]string, 16)

	arena := newBroadcastRawJSONArena(len(allResources))
	feArena := newBroadcastFrontendArena(len(allResources))
	var refusalScratch [4]unifiedresources.ResourceActionReadiness

	var work unifiedresources.Resource
	for i := range allResources {
		origIndices[i] = i
		feArena.setRemaining(len(allResources) - i)
		work = allResources[i]
		sortKeys[i] = populateBroadcastResourceFrontend(
			&result[i],
			&work,
			&catalogs,
			capIDByRaw,
			readinessIDByRaw,
			policyIDByRaw,
			summaryIDByText,
			&arena,
			&feArena,
			&refusalScratch,
		)
	}

	arena.release()

	sort.Sort(broadcastFrontendSort{resources: result, keys: sortKeys, indices: origIndices})
	origToSorted := make([]int, len(allResources))
	for sortedIdx, origIdx := range origIndices {
		origToSorted[origIdx] = sortedIdx
	}
	if len(catalogs.capabilities) == 0 {
		catalogs.capabilities = nil
	}
	if len(catalogs.actionReadiness) == 0 {
		catalogs.actionReadiness = nil
	}
	if len(catalogs.policies) == 0 {
		catalogs.policies = nil
	}
	if len(catalogs.aiSafeSummaries) == 0 {
		catalogs.aiSafeSummaries = nil
	}
	return result, catalogs, origToSorted
}

const (
	maxBroadcastJSONEncoderBytes = 256 << 10
	maxBroadcastRawJSONChunk     = 64 << 10
	minBroadcastRawJSONChunk     = 4 << 10
)

type broadcastJSONEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var broadcastJSONEncoderPool = sync.Pool{
	New: func() any {
		s := &broadcastJSONEncoder{}
		s.enc = json.NewEncoder(&s.buf)
		return s
	},
}

type broadcastPlainProxmoxData unifiedresources.ProxmoxData

type broadcastVerdictProxmoxData struct {
	*broadcastPlainProxmoxData
	PendingUpdates          int        `json:"pendingUpdates"`
	PendingUpdatesCheckedAt *time.Time `json:"pendingUpdatesCheckedAt"`
	PendingUpdatesReason    string     `json:"pendingUpdatesReason"`
}

type broadcastPlatformScratch struct {
	proxmoxNode     broadcastProxmoxNodePlatformData
	proxmoxGuest    broadcastProxmoxGuest
	proxmoxDisks    []broadcastProxmoxDisk
	agent           broadcastAgentPlatformData
	dockerHost      broadcastDockerHostPlatformData
	appContainer    broadcastAppContainerPlatformData
	k8sCluster      broadcastK8sClusterPlatformData
	k8sNode         broadcastK8sNodePlatformData
	k8sPod          broadcastK8sPodPlatformData
	k8sDeployment   broadcastK8sDeploymentPlatformData
	pbs             broadcastPBSPlatformData
	pmg             broadcastPMGPlatformData
	storageMinimal  broadcastStorageMinimalPlatformData
	storage         broadcastStoragePlatformData
	networkEndpoint broadcastNetworkEndpointPlatformData
}

type broadcastRawJSONArena struct {
	encoder               *broadcastJSONEncoder
	chunk                 []byte
	scratch               []byte
	offset                int
	chunkSize             int
	failed                bool
	proxmoxVerdictScratch broadcastVerdictProxmoxData
	platformScratch       broadcastPlatformScratch
}

var (
	emptyBroadcastStringSlice = []string{}
	defaultFacetCountsRawJSON = json.RawMessage(`{"recentChanges":0}`)
)

type broadcastSlab[T any] struct {
	buf []T
}

func (s *broadcastSlab[T]) alloc(chunkCap int) *T {
	if chunkCap <= 1 {
		return new(T)
	}
	if len(s.buf) == cap(s.buf) {
		s.buf = make([]T, 0, chunkCap)
	}
	i := len(s.buf)
	s.buf = s.buf[:i+1]
	return &s.buf[i]
}

func (s *broadcastSlab[T]) allocSlice(n, chunkCap int) []T {
	if n == 0 {
		return emptyBroadcastStringSliceSliceFix[T]()
	}
	if chunkCap <= 1 {
		return make([]T, n)
	}
	rem := cap(s.buf) - len(s.buf)
	if n > rem {
		if n > chunkCap/2 {
			return make([]T, n)
		}
		s.buf = make([]T, 0, chunkCap)
	}
	start := len(s.buf)
	end := start + n
	s.buf = s.buf[:end]
	return s.buf[start:end:end]
}

func emptyBroadcastStringSliceSliceFix[T any]() []T {
	return make([]T, 0)
}

type broadcastFrontendArena struct {
	remaining  int
	metrics    broadcastSlab[models.ResourceMetricFrontend]
	int64s     broadcastSlab[int64]
	float64s   broadcastSlab[float64]
	networks   broadcastSlab[models.ResourceNetworkFrontend]
	diskIOs    broadcastSlab[models.ResourceDiskIOFrontend]
	identities broadcastSlab[models.ResourceIdentityFrontend]
	canonicals broadcastSlab[unifiedresources.CanonicalIdentity]
	strings    broadcastSlab[string]
}

func newBroadcastFrontendArena(countHint int) broadcastFrontendArena {
	if countHint < 0 {
		countHint = 0
	}
	return broadcastFrontendArena{remaining: countHint}
}

func (a *broadcastFrontendArena) setRemaining(remaining int) {
	if remaining < 1 {
		remaining = 1
	}
	a.remaining = remaining
}

func (a *broadcastFrontendArena) cap(perItem, maxChunk int) int {
	if a == nil || a.remaining <= 1 {
		return 1
	}
	c := a.remaining * perItem
	if c > maxChunk {
		return maxChunk
	}
	if c < 1 {
		return 1
	}
	return c
}

func (a *broadcastFrontendArena) allocInt64(v int64) *int64 {
	if a == nil {
		out := v
		return &out
	}
	p := a.int64s.alloc(a.cap(4, 1024))
	*p = v
	return p
}

func (a *broadcastFrontendArena) allocFloat64(v float64) *float64 {
	if a == nil {
		out := v
		return &out
	}
	p := a.float64s.alloc(a.cap(1, 256))
	*p = v
	return p
}

func (a *broadcastFrontendArena) allocStringSlice(values []string) []string {
	if len(values) == 0 {
		return emptyBroadcastStringSlice
	}
	var dst []string
	if a == nil {
		dst = make([]string, len(values))
	} else {
		dst = a.strings.allocSlice(len(values), a.cap(4, 1024))
	}
	copy(dst, values)
	return dst
}

func newBroadcastRawJSONArena(resourceCount int) broadcastRawJSONArena {
	chunkSize := min(maxBroadcastRawJSONChunk, max(resourceCount*1024, minBroadcastRawJSONChunk))
	encoder := broadcastJSONEncoderPool.Get().(*broadcastJSONEncoder)
	encoder.buf.Reset()
	return broadcastRawJSONArena{
		encoder:   encoder,
		scratch:   make([]byte, 0, 512),
		chunkSize: chunkSize,
	}
}

func (a *broadcastRawJSONArena) encodeRaw(value any) []byte {
	if value == nil {
		return nil
	}
	a.encoder.buf.Reset()
	if err := a.encoder.enc.Encode(value); err != nil {
		a.failed = true
		return nil
	}
	if n := a.encoder.buf.Len(); n > 0 && a.encoder.buf.Bytes()[n-1] == '\n' {
		a.encoder.buf.Truncate(n - 1)
	}
	encoded := a.encoder.buf.Bytes()
	if len(encoded) == 4 && string(encoded) == "null" {
		return nil
	}
	return encoded
}

func (a *broadcastRawJSONArena) commitRaw(dst *json.RawMessage, encoded []byte) {
	if len(encoded) == 0 {
		return
	}
	if len(encoded) > len(a.chunk)-a.offset {
		a.chunk = make([]byte, max(a.chunkSize, len(encoded)))
		a.offset = 0
	}
	nextOffset := a.offset + len(encoded)
	copy(a.chunk[a.offset:nextOffset], encoded)
	*dst = a.chunk[a.offset:nextOffset:nextOffset]
	a.offset = nextOffset
}

func (a *broadcastRawJSONArena) encode(dst *json.RawMessage, value any) {
	a.commitRaw(dst, a.encodeRaw(value))
}

const jsonHexDigits = "0123456789abcdef"

// appendJSONString matches encoding/json with SetEscapeHTML(true).
func appendJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		if b := s[i]; b < utf8.RuneSelf {
			if b >= 0x20 && b != '"' && b != '\\' && b != '<' && b != '>' && b != '&' {
				i++
				continue
			}
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			switch b {
			case '"', '\\':
				dst = append(dst, '\\', b)
			case '\b':
				dst = append(dst, '\\', 'b')
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', jsonHexDigits[b>>4], jsonHexDigits[b&0xf])
			}
			i++
			start = i
			continue
		}
		c, size := utf8.DecodeRuneInString(s[i:])
		if c == utf8.RuneError && size == 1 {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, "\\ufffd"...)
			i += size
			start = i
			continue
		}
		if c == '\u2028' || c == '\u2029' {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, '\\', 'u', '2', '0', '2', jsonHexDigits[c&0xf])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	dst = append(dst, '"')
	return dst
}

func appendJSONTime(dst []byte, t time.Time) ([]byte, bool) {
	y := t.Year()
	if y < 0 || y > 9999 {
		return dst, false
	}
	dst = append(dst, '"')
	dst = t.AppendFormat(dst, time.RFC3339Nano)
	dst = append(dst, '"')
	return dst, true
}

func appendSourceStatusEntry(dst []byte, source unifiedresources.DataSource, st unifiedresources.SourceStatus) ([]byte, bool) {
	dst = appendJSONString(dst, string(source))
	dst = append(dst, ':', '{')
	dst = append(dst, `"status":`...)
	dst = appendJSONString(dst, st.Status)
	dst = append(dst, `,"lastSeen":`...)
	var ok bool
	dst, ok = appendJSONTime(dst, st.LastSeen)
	if !ok {
		return dst, false
	}
	if st.Error != "" {
		dst = append(dst, `,"error":`...)
		dst = appendJSONString(dst, st.Error)
	}
	if st.ExpectedUpdateIntervalSeconds != 0 {
		dst = append(dst, `,"expectedUpdateIntervalSeconds":`...)
		dst = strconv.AppendInt(dst, st.ExpectedUpdateIntervalSeconds, 10)
	}
	dst = append(dst, '}')
	return dst, true
}

func (a *broadcastRawJSONArena) encodeSourceStatus(dst *json.RawMessage, status map[unifiedresources.DataSource]unifiedresources.SourceStatus) {
	if len(status) == 0 {
		return
	}
	buf := append(a.scratch[:0], '{')
	if len(status) == 1 {
		for source, st := range status {
			var ok bool
			buf, ok = appendSourceStatusEntry(buf, source, st)
			if !ok {
				a.encode(dst, status)
				return
			}
		}
	} else {
		var stack [4]unifiedresources.DataSource
		var keys []unifiedresources.DataSource
		if len(status) <= len(stack) {
			keys = stack[:0]
		} else {
			keys = make([]unifiedresources.DataSource, 0, len(status))
		}
		for source := range status {
			keys = append(keys, source)
		}
		slices.Sort(keys)
		for i, source := range keys {
			if i > 0 {
				buf = append(buf, ',')
			}
			var ok bool
			buf, ok = appendSourceStatusEntry(buf, source, status[source])
			if !ok {
				a.encode(dst, status)
				return
			}
		}
	}
	buf = append(buf, '}')
	a.scratch = buf
	a.commitRaw(dst, buf)
}

func (a *broadcastRawJSONArena) encodeFacetCounts(dst *json.RawMessage, counts *unifiedresources.ResourceFacetCounts) {
	if counts == nil {
		return
	}
	if len(counts.RecentChangeKinds) == 0 && len(counts.RecentChangeSourceTypes) == 0 && len(counts.RecentChangeSourceAdapters) == 0 {
		if counts.RecentChanges == 0 && counts.AvailabilityChecks == 0 {
			*dst = defaultFacetCountsRawJSON
			return
		}
		buf := append(a.scratch[:0], `{"recentChanges":`...)
		buf = strconv.AppendInt(buf, int64(counts.RecentChanges), 10)
		if counts.AvailabilityChecks != 0 {
			buf = append(buf, `,"availabilityChecks":`...)
			buf = strconv.AppendInt(buf, int64(counts.AvailabilityChecks), 10)
		}
		buf = append(buf, '}')
		a.scratch = buf
		a.commitRaw(dst, buf)
		return
	}
	a.encode(dst, counts)
}

func (a *broadcastRawJSONArena) encodeDiscoveryTarget(dst *json.RawMessage, target *unifiedresources.DiscoveryTarget) {
	if target == nil {
		return
	}
	buf := append(a.scratch[:0], `{"resourceType":`...)
	buf = appendJSONString(buf, target.ResourceType)
	buf = append(buf, `,"agentId":`...)
	buf = appendJSONString(buf, target.AgentID)
	buf = append(buf, `,"resourceId":`...)
	buf = appendJSONString(buf, target.ResourceID)
	if target.Hostname != "" {
		buf = append(buf, `,"hostname":`...)
		buf = appendJSONString(buf, target.Hostname)
	}
	buf = append(buf, '}')
	a.scratch = buf
	a.commitRaw(dst, buf)
}

func (a *broadcastRawJSONArena) encodeMetricsTarget(dst *json.RawMessage, target *unifiedresources.MetricsTarget) {
	if target == nil {
		return
	}
	buf := append(a.scratch[:0], `{"resourceType":`...)
	buf = appendJSONString(buf, target.ResourceType)
	buf = append(buf, `,"resourceId":`...)
	buf = appendJSONString(buf, target.ResourceID)
	buf = append(buf, '}')
	a.scratch = buf
	a.commitRaw(dst, buf)
}

func (a *broadcastRawJSONArena) encodeVirtualMachine(dst *json.RawMessage, vm *unifiedresources.VirtualMachineData) {
	if vm == nil {
		return
	}
	buf := append(a.scratch[:0], '{')
	first := true
	if vm.RuntimeState != "" {
		buf = append(buf, `"runtimeState":`...)
		buf = appendJSONString(buf, vm.RuntimeState)
		first = false
	}
	if vm.Hypervisor != "" {
		if !first {
			buf = append(buf, ',')
		}
		buf = append(buf, `"hypervisor":`...)
		buf = appendJSONString(buf, vm.Hypervisor)
		first = false
	}
	if vm.VCPUs != 0 {
		if !first {
			buf = append(buf, ',')
		}
		buf = append(buf, `"vcpus":`...)
		buf = strconv.AppendInt(buf, int64(vm.VCPUs), 10)
	}
	buf = append(buf, '}')
	a.scratch = buf
	a.commitRaw(dst, buf)
}

func appendJSONStringSlice(dst []byte, values []string) []byte {
	dst = append(dst, '[')
	for i, v := range values {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendJSONString(dst, v)
	}
	dst = append(dst, ']')
	return dst
}

func (a *broadcastRawJSONArena) encodeCanonicalIdentity(dst *json.RawMessage, c *unifiedresources.CanonicalIdentity) {
	if c == nil {
		return
	}
	buf := append(a.scratch[:0], '{')
	first := true
	if c.DisplayName != "" {
		buf = append(buf, `"displayName":`...)
		buf = appendJSONString(buf, c.DisplayName)
		first = false
	}
	if c.Hostname != "" {
		if !first {
			buf = append(buf, ',')
		}
		buf = append(buf, `"hostname":`...)
		buf = appendJSONString(buf, c.Hostname)
		first = false
	}
	if c.PlatformID != "" {
		if !first {
			buf = append(buf, ',')
		}
		buf = append(buf, `"platformId":`...)
		buf = appendJSONString(buf, c.PlatformID)
		first = false
	}
	if c.PrimaryID != "" {
		if !first {
			buf = append(buf, ',')
		}
		buf = append(buf, `"primaryId":`...)
		buf = appendJSONString(buf, c.PrimaryID)
		first = false
	}
	if len(c.Aliases) > 0 {
		if !first {
			buf = append(buf, ',')
		}
		buf = append(buf, `"aliases":`...)
		buf = appendJSONStringSlice(buf, c.Aliases)
		first = false
	}
	if len(c.SupersededIDs) > 0 {
		if !first {
			buf = append(buf, ',')
		}
		buf = append(buf, `"supersededIds":`...)
		buf = appendJSONStringSlice(buf, c.SupersededIDs)
	}
	buf = append(buf, '}')
	a.scratch = buf
	a.commitRaw(dst, buf)
}

func (a *broadcastRawJSONArena) encodeResourceHealth(dst *json.RawMessage, h *unifiedresources.ResourceHealth) {
	if h == nil {
		return
	}
	buf := append(a.scratch[:0], `{"verdict":`...)
	buf = appendJSONString(buf, string(h.Verdict))
	buf = append(buf, `,"reasons":`...)
	if h.Reasons == nil {
		buf = append(buf, "null"...)
	} else {
		buf = append(buf, '[')
		for i := range h.Reasons {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = append(buf, `{"code":`...)
			buf = appendJSONString(buf, h.Reasons[i].Code)
			if h.Reasons[i].Detail != "" {
				buf = append(buf, `,"detail":`...)
				buf = appendJSONString(buf, h.Reasons[i].Detail)
			}
			buf = append(buf, '}')
		}
		buf = append(buf, ']')
	}
	buf = append(buf, '}')
	a.scratch = buf
	a.commitRaw(dst, buf)
}

func (a *broadcastRawJSONArena) encodeProxmoxData(dst *json.RawMessage, p *unifiedresources.ProxmoxData) {
	if p == nil {
		return
	}
	if p.PendingUpdatesStatus == "" {
		a.encode(dst, (*broadcastPlainProxmoxData)(p))
		return
	}
	a.proxmoxVerdictScratch = broadcastVerdictProxmoxData{
		broadcastPlainProxmoxData: (*broadcastPlainProxmoxData)(p),
		PendingUpdates:            p.PendingUpdates,
		PendingUpdatesCheckedAt:   p.PendingUpdatesCheckedAt,
		PendingUpdatesReason:      p.PendingUpdatesReason,
	}
	a.encode(dst, &a.proxmoxVerdictScratch)
}

func (a *broadcastRawJSONArena) encodeCatalog(value any) []byte {
	return a.encodeRaw(value)
}

func (a *broadcastRawJSONArena) release() {
	if a.encoder == nil {
		return
	}
	if !a.failed && a.encoder.buf.Cap() <= maxBroadcastJSONEncoderBytes {
		a.encoder.buf.Reset()
		broadcastJSONEncoderPool.Put(a.encoder)
	}
	a.encoder = nil
}

func monitorMetricFrontend(metric *unifiedresources.MetricValue, includeObservation bool, feArena *broadcastFrontendArena) *models.ResourceMetricFrontend {
	if metric == nil {
		return nil
	}
	current := metric.Percent
	if current == 0 {
		current = metric.Value
	}
	if metric.Percent != 0 && metric.Value != 0 {
		current = math.Max(metric.Percent, metric.Value)
	}
	var result *models.ResourceMetricFrontend
	if feArena == nil {
		result = &models.ResourceMetricFrontend{}
	} else {
		result = feArena.metrics.alloc(feArena.cap(3, 512))
		*result = models.ResourceMetricFrontend{}
	}
	result.Current = current
	if includeObservation {
		result.Observation = metric.Observation
	}
	if metric.Total != nil {
		result.Total = feArena.allocInt64(*metric.Total)
	}
	if metric.Used != nil {
		result.Used = feArena.allocInt64(*metric.Used)
	}
	if metric.Free != nil {
		result.Free = feArena.allocInt64(*metric.Free)
	} else if result.Total != nil && result.Used != nil {
		result.Free = feArena.allocInt64(*result.Total - *result.Used)
	}
	return result
}

func monitorIdentityFrontend(resource *unifiedresources.Resource, fallbackName string, feArena *broadcastFrontendArena) *models.ResourceIdentityFrontend {
	hostname := ""
	if resource.Agent != nil {
		hostname = strings.TrimSpace(resource.Agent.Hostname)
	}
	if hostname == "" && resource.Docker != nil {
		hostname = strings.TrimSpace(resource.Docker.Hostname)
	}
	if hostname == "" && resource.Proxmox != nil {
		hostname = strings.TrimSpace(resource.Proxmox.NodeName)
	}
	if hostname == "" && resource.Availability != nil {
		hostname = strings.TrimSpace(resource.Availability.Address)
	}
	if hostname == "" {
		for _, candidate := range resource.Identity.Hostnames {
			if trimmed := strings.TrimSpace(candidate); trimmed != "" {
				hostname = trimmed
				break
			}
		}
	}
	if hostname == "" {
		hostname = fallbackName
	}

	var stack [8]string
	ipList := stack[:0]
	for _, ip := range resource.Identity.IPAddresses {
		trimmed := strings.TrimSpace(ip)
		if trimmed == "" {
			continue
		}
		ipList = append(ipList, trimmed)
	}

	machineID := strings.TrimSpace(resource.Identity.MachineID)
	if hostname == "" && machineID == "" && len(ipList) == 0 {
		return nil
	}
	ips := feArena.allocStringSlice(ipList)
	var out *models.ResourceIdentityFrontend
	if feArena == nil {
		out = &models.ResourceIdentityFrontend{}
	} else {
		out = feArena.identities.alloc(feArena.cap(1, 256))
	}
	*out = models.ResourceIdentityFrontend{
		Hostname:  hostname,
		MachineID: machineID,
		IPs:       ips,
	}
	return out
}

func populateBroadcastResourceFrontend(
	dst *models.ResourceFrontend,
	resource *unifiedresources.Resource,
	catalogs *broadcastResourceCatalogs,
	capIDByRaw map[string]string,
	readinessIDByRaw map[string]string,
	policyIDByRaw map[string]string,
	summaryIDByText map[string]string,
	arena *broadcastRawJSONArena,
	feArena *broadcastFrontendArena,
	refusalScratch *[4]unifiedresources.ResourceActionReadiness,
) string {
	resourceType := monitorFrontendResourceType(resource)
	targetChanged := false
	if resource.DiscoveryTarget == nil {
		if target := monitorDiscoveryTarget(resource, resourceType); target != nil {
			resource.DiscoveryTarget = target
			targetChanged = true
		}
	}
	if resource.MetricsTarget == nil {
		if target := monitorMetricsTarget(resource, resourceType); target != nil {
			resource.MetricsTarget = target
			targetChanged = true
		}
	}
	if targetChanged || resource.Canonical == nil || resource.Policy == nil {
		unifiedresources.RefreshCanonicalMetadata(resource)
	}
	slimResourceForBroadcastWithArena(resource, feArena)
	name, displayName := monitorFrontendNames(resource, resourceType)
	platformID := monitorPlatformID(resource, resourceType)
	sourceKeys := monitorSourceKeysWithArena(resource.Sources, feArena)

	tags := feArena.allocStringSlice(resource.Tags)
	labels := monitorLabels(resource)
	if labels == nil {
		labels = map[string]string{}
	}
	var cpu, memory, disk *models.ResourceMetricFrontend
	if resource.Metrics != nil {
		cpu = monitorMetricFrontend(resource.Metrics.CPU, false, feArena)
		memory = monitorMetricFrontend(resource.Metrics.Memory, true, feArena)
		disk = monitorMetricFrontend(resource.Metrics.Disk, false, feArena)
	}
	var network *models.ResourceNetworkFrontend
	hasNetwork, rx, tx := monitorNetworkMetricInput(resource.Metrics)
	if hasNetwork {
		network = feArena.networks.alloc(feArena.cap(1, 256))
		*network = models.ResourceNetworkFrontend{
			RXBytes: rx,
			TXBytes: tx,
		}
		if resource.Metrics != nil {
			if resource.Metrics.NetInObservedAt != nil && !resource.Metrics.NetInObservedAt.IsZero() {
				network.RXObservedAt = resource.Metrics.NetInObservedAt.UnixMilli()
			}
			if resource.Metrics.NetOutObservedAt != nil && !resource.Metrics.NetOutObservedAt.IsZero() {
				network.TXObservedAt = resource.Metrics.NetOutObservedAt.UnixMilli()
			}
		}
	}
	var diskIO *models.ResourceDiskIOFrontend
	diskReadRate, diskWriteRate := monitorDiskIOMetricInputWithArena(resource.Metrics, feArena)
	if diskReadRate != nil || diskWriteRate != nil {
		diskIO = feArena.diskIOs.alloc(feArena.cap(1, 256))
		*diskIO = models.ResourceDiskIOFrontend{
			ReadRate:   diskReadRate,
			WriteRate:  diskWriteRate,
			MeasuredBy: monitorDiskIOMeasuredBy(resource.Metrics),
		}
		if resource.Metrics != nil {
			if resource.Metrics.DiskReadObservedAt != nil && !resource.Metrics.DiskReadObservedAt.IsZero() {
				diskIO.ReadObservedAt = resource.Metrics.DiskReadObservedAt.UnixMilli()
			}
			if resource.Metrics.DiskWriteObservedAt != nil && !resource.Metrics.DiskWriteObservedAt.IsZero() {
				diskIO.WriteObservedAt = resource.Metrics.DiskWriteObservedAt.UnixMilli()
			}
		}
	}

	rf := models.ResourceFrontend{
		ID:                    resource.ID,
		Type:                  resourceType,
		Technology:            resource.Technology,
		Name:                  name,
		DisplayName:           displayName,
		PlatformID:            platformID,
		PlatformType:          monitorPlatformType(resource, resourceType),
		SourceType:            monitorSourceType(resource.Sources),
		Sources:               sourceKeys,
		ParentID:              monitorStringValue(resource.ParentID),
		ParentName:            resource.ParentName,
		ChildCount:            resource.ChildCount,
		ClusterID:             monitorClusterID(resource),
		Status:                monitorFrontendStatus(resource, resourceType),
		CPU:                   cpu,
		Memory:                memory,
		Disk:                  disk,
		Network:               network,
		DiskIO:                diskIO,
		Temperature:           monitorTemperatureWithArena(resource, feArena),
		Uptime:                monitorUptimeWithArena(resource, feArena),
		Tags:                  tags,
		Labels:                labels,
		CustomURL:             strings.TrimSpace(resource.CustomURL),
		LastSeen:              monitorLastSeenUnix(resource.LastSeen),
		IncidentCount:         resource.IncidentCount,
		IncidentCode:          resource.IncidentCode,
		IncidentSeverity:      string(resource.IncidentSeverity),
		IncidentSummary:       resource.IncidentSummary,
		IncidentCategory:      resource.IncidentCategory,
		IncidentLabel:         resource.IncidentLabel,
		IncidentPriority:      resource.IncidentPriority,
		IncidentImpactSummary: resource.IncidentImpactSummary,
		IncidentUrgency:       resource.IncidentUrgency,
		IncidentAction:        resource.IncidentAction,
		Identity:              monitorIdentityFrontend(resource, name, feArena),
	}

	if len(resource.Capabilities) > 0 {
		if encoded := arena.encodeCatalog(resource.Capabilities); len(encoded) > 0 {
			id, ok := capIDByRaw[string(encoded)]
			if !ok {
				copied := make(json.RawMessage, len(encoded))
				copy(copied, encoded)
				id = capabilityCatalogID(copied)
				capIDByRaw[string(copied)] = id
				catalogs.capabilities[id] = copied
			}
			rf.CapabilitiesRef = id
		}
	}
	if nRefusals := len(resource.ActionReadiness); nRefusals > 0 {
		var wire []unifiedresources.ResourceActionReadiness
		if nRefusals <= len(refusalScratch) {
			wire = refusalScratch[:nRefusals]
		} else {
			wire = make([]unifiedresources.ResourceActionReadiness, nRefusals)
		}
		for i, refusal := range resource.ActionReadiness {
			refusal.Detail = ""
			wire[i] = refusal
		}
		if encoded := arena.encodeCatalog(wire); len(encoded) > 0 {
			id, ok := readinessIDByRaw[string(encoded)]
			if !ok {
				copied := make(json.RawMessage, len(encoded))
				copy(copied, encoded)
				id = capabilityCatalogID(copied)
				readinessIDByRaw[string(copied)] = id
				catalogs.actionReadiness[id] = copied
			}
			rf.ActionReadinessRef = id
		}
	}
	if resource.Policy != nil {
		if encoded := arena.encodeCatalog(resource.Policy); len(encoded) > 0 {
			id, ok := policyIDByRaw[string(encoded)]
			if !ok {
				copied := make(json.RawMessage, len(encoded))
				copy(copied, encoded)
				id = capabilityCatalogID(copied)
				policyIDByRaw[string(copied)] = id
				catalogs.policies[id] = copied
			}
			rf.PolicyRef = id
		}
	}
	if resource.AISafeSummary != "" {
		id, ok := summaryIDByText[resource.AISafeSummary]
		if !ok {
			id = capabilityCatalogID(json.RawMessage(resource.AISafeSummary))
			summaryIDByText[resource.AISafeSummary] = id
			catalogs.aiSafeSummaries[id] = resource.AISafeSummary
		}
		rf.AISafeSummaryRef = id
	}

	*dst = rf

	if len(resource.SourceStatus) > 0 {
		arena.encodeSourceStatus(&dst.SourceStatus, resource.SourceStatus)
	}
	if resource.Health != nil {
		arena.encodeResourceHealth(&dst.Health, resource.Health)
	}
	if resource.DiscoveryTarget != nil {
		arena.encodeDiscoveryTarget(&dst.DiscoveryTarget, resource.DiscoveryTarget)
	}
	if resource.MetricsTarget != nil {
		arena.encodeMetricsTarget(&dst.MetricsTarget, resource.MetricsTarget)
	}
	if resource.Canonical != nil {
		arena.encodeCanonicalIdentity(&dst.Canonical, resource.Canonical)
	}
	if len(resource.Relationships) > 0 {
		arena.encode(&dst.Relationships, resource.Relationships)
	}
	if len(resource.RecentChanges) > 0 {
		arena.encode(&dst.RecentChanges, resource.RecentChanges)
	}
	arena.encodeFacetCounts(&dst.FacetCounts, &resource.FacetCounts)
	if len(resource.Incidents) > 0 {
		arena.encode(&dst.Incidents, resource.Incidents)
	}
	if resource.Proxmox != nil {
		arena.encodeProxmoxData(&dst.Proxmox, resource.Proxmox)
	}
	if resource.Storage != nil {
		arena.encode(&dst.Storage, resource.Storage)
	}
	if resource.Agent != nil {
		arena.encode(&dst.Agent, resource.Agent)
	}
	if resource.Docker != nil {
		arena.encode(&dst.Docker, resource.Docker)
	}
	if resource.PBS != nil {
		arena.encode(&dst.PBS, resource.PBS)
	}
	if resource.PMG != nil {
		arena.encode(&dst.PMG, resource.PMG)
	}
	if resource.Kubernetes != nil {
		arena.encode(&dst.Kubernetes, resource.Kubernetes)
	}
	if resource.PhysicalDisk != nil {
		arena.encode(&dst.PhysicalDisk, resource.PhysicalDisk)
	}
	if resource.Ceph != nil {
		arena.encode(&dst.Ceph, resource.Ceph)
	}
	if resource.TrueNAS != nil {
		arena.encode(&dst.TrueNAS, resource.TrueNAS)
	}
	if resource.VMware != nil {
		arena.encode(&dst.VMware, resource.VMware)
	}
	if resource.Availability != nil {
		arena.encode(&dst.Availability, resource.Availability)
	}
	if len(resource.AvailabilityChecks) > 0 {
		arena.encode(&dst.AvailabilityChecks, resource.AvailabilityChecks)
	}
	if resource.VirtualMachine != nil {
		arena.encodeVirtualMachine(&dst.VirtualMachine, resource.VirtualMachine)
	}
	arena.encodePlatformData(&dst.PlatformData, resource, resourceType, platformID, sourceKeys)

	sortKey := strings.ToLower(displayName)
	if sortKey == "" {
		sortKey = strings.ToLower(name)
	}
	return sortKey
}

// Keep each precomputed sort key beside its row while sorting in place.
type broadcastFrontendSort struct {
	resources []models.ResourceFrontend
	keys      []string
	indices   []int
}

func (s broadcastFrontendSort) Len() int { return len(s.resources) }
func (s broadcastFrontendSort) Less(i, j int) bool {
	if s.keys[i] == s.keys[j] {
		return s.resources[i].ID < s.resources[j].ID
	}
	return s.keys[i] < s.keys[j]
}
func (s broadcastFrontendSort) Swap(i, j int) {
	s.resources[i], s.resources[j] = s.resources[j], s.resources[i]
	s.keys[i], s.keys[j] = s.keys[j], s.keys[i]
	s.indices[i], s.indices[j] = s.indices[j], s.indices[i]
}

func broadcastMetricsTargetResolver(source interface{}) MetricsTargetResourceStore {
	resolver, ok := source.(MetricsTargetResourceStore)
	if !ok {
		return nil
	}
	return resolver
}

func firstBroadcastMetricsTargetResolver(
	resolvers []MetricsTargetResourceStore,
) MetricsTargetResourceStore {
	for _, resolver := range resolvers {
		if resolver != nil {
			return resolver
		}
	}
	return nil
}

func attachBroadcastMetricsTargets(
	resources []unifiedresources.Resource,
	resolver MetricsTargetResourceStore,
) []unifiedresources.Resource {
	if len(resources) == 0 || resolver == nil {
		return resources
	}

	out := make([]unifiedresources.Resource, len(resources))
	copy(out, resources)
	attachBroadcastMetricsTargetsInPlace(out, resolver)
	return out
}

// Only call with the owned outer slice of a coalesced broadcast projection.
// Nested resource data stays read-only, and the resolver returns owned targets.
func attachBroadcastMetricsTargetsInPlace(resources []unifiedresources.Resource, resolver MetricsTargetResourceStore) {
	if resolver == nil {
		return
	}
	if targets, ok := resolver.(projectionMetricsTargets); ok {
		var slab []unifiedresources.MetricsTarget
		for i := range resources {
			if resources[i].MetricsTarget != nil {
				continue
			}
			target, exists := targets[unifiedresources.CanonicalResourceID(resources[i].ID)]
			if !exists {
				continue
			}
			resourceType := strings.TrimSpace(target.ResourceType)
			resourceID := strings.TrimSpace(target.ResourceID)
			if resourceType == "" || resourceID == "" {
				continue
			}
			if slab == nil {
				slab = make([]unifiedresources.MetricsTarget, 0, len(resources)-i)
			}
			slab = append(slab, unifiedresources.MetricsTarget{
				ResourceType: resourceType,
				ResourceID:   resourceID,
			})
			resources[i].MetricsTarget = &slab[len(slab)-1]
		}
		return
	}
	for i := range resources {
		if resources[i].MetricsTarget == nil {
			resources[i].MetricsTarget = validBroadcastMetricsTarget(resolver.MetricsTargetForResource(resources[i].ID))
		}
	}
}

func validBroadcastMetricsTarget(
	target *unifiedresources.MetricsTarget,
) *unifiedresources.MetricsTarget {
	if target == nil {
		return nil
	}
	resourceType := strings.TrimSpace(target.ResourceType)
	resourceID := strings.TrimSpace(target.ResourceID)
	if resourceType == "" || resourceID == "" {
		return nil
	}
	return &unifiedresources.MetricsTarget{
		ResourceType: resourceType,
		ResourceID:   resourceID,
	}
}

func monitorResourceToConvertInput(resource unifiedresources.Resource) models.ResourceConvertInput {
	resourceType := monitorFrontendResourceType(&resource)
	targetChanged := false
	if resource.DiscoveryTarget == nil {
		if target := monitorDiscoveryTarget(&resource, resourceType); target != nil {
			resource.DiscoveryTarget = target
			targetChanged = true
		}
	}
	if resource.MetricsTarget == nil {
		if target := monitorMetricsTarget(&resource, resourceType); target != nil {
			resource.MetricsTarget = target
			targetChanged = true
		}
	}
	if targetChanged || resource.Canonical == nil || resource.Policy == nil {
		unifiedresources.RefreshCanonicalMetadata(&resource)
	}
	slimResourceForBroadcast(&resource)
	name, displayName := monitorFrontendNames(&resource, resourceType)
	platformID := monitorPlatformID(&resource, resourceType)

	input := models.ResourceConvertInput{
		ID:                    resource.ID,
		Type:                  resourceType,
		Technology:            resource.Technology,
		Name:                  name,
		DisplayName:           displayName,
		PlatformID:            platformID,
		PlatformType:          monitorPlatformType(&resource, resourceType),
		SourceType:            monitorSourceType(resource.Sources),
		Sources:               monitorSourceKeys(resource.Sources),
		SourceStatus:          monitorRawJSON(resource.SourceStatus),
		ParentID:              monitorStringValue(resource.ParentID),
		ParentName:            resource.ParentName,
		ChildCount:            resource.ChildCount,
		ClusterID:             monitorClusterID(&resource),
		Status:                monitorFrontendStatus(&resource, resourceType),
		CPU:                   monitorMetricInput(monitorMetricValue(resource.Metrics, func(metrics *unifiedresources.ResourceMetrics) *unifiedresources.MetricValue { return metrics.CPU })),
		Memory:                monitorMetricInput(monitorMetricValue(resource.Metrics, func(metrics *unifiedresources.ResourceMetrics) *unifiedresources.MetricValue { return metrics.Memory })),
		Disk:                  monitorMetricInput(monitorMetricValue(resource.Metrics, func(metrics *unifiedresources.ResourceMetrics) *unifiedresources.MetricValue { return metrics.Disk })),
		Temperature:           monitorTemperature(&resource),
		Uptime:                monitorUptime(&resource),
		Tags:                  append([]string(nil), resource.Tags...),
		Labels:                monitorLabels(&resource),
		CustomURL:             strings.TrimSpace(resource.CustomURL),
		LastSeenUnix:          monitorLastSeenUnix(resource.LastSeen),
		Health:                monitorRawJSON(resource.Health),
		IncidentCount:         resource.IncidentCount,
		IncidentCode:          resource.IncidentCode,
		IncidentSeverity:      string(resource.IncidentSeverity),
		IncidentSummary:       resource.IncidentSummary,
		IncidentCategory:      resource.IncidentCategory,
		IncidentLabel:         resource.IncidentLabel,
		IncidentPriority:      resource.IncidentPriority,
		IncidentImpactSummary: resource.IncidentImpactSummary,
		IncidentUrgency:       resource.IncidentUrgency,
		IncidentAction:        resource.IncidentAction,
		Identity:              monitorIdentity(&resource, name),
		DiscoveryTarget:       monitorRawJSON(resource.DiscoveryTarget),
		MetricsTarget:         monitorRawJSON(resource.MetricsTarget),
		Canonical:             monitorRawJSON(resource.Canonical),
		Policy:                monitorRawJSON(resource.Policy),
		AISafeSummary:         resource.AISafeSummary,
		Capabilities:          monitorRawJSON(resource.Capabilities),
		Relationships:         monitorRawJSON(resource.Relationships),
		RecentChanges:         monitorRawJSON(resource.RecentChanges),
		FacetCounts:           monitorRawJSON(resource.FacetCounts),
		Incidents:             monitorRawJSON(resource.Incidents),
		Proxmox:               monitorRawJSON(resource.Proxmox),
		Storage:               monitorRawJSON(resource.Storage),
		Agent:                 monitorRawJSON(resource.Agent),
		Docker:                monitorRawJSON(resource.Docker),
		PBS:                   monitorRawJSON(resource.PBS),
		PMG:                   monitorRawJSON(resource.PMG),
		Kubernetes:            monitorRawJSON(resource.Kubernetes),
		PhysicalDisk:          monitorRawJSON(resource.PhysicalDisk),
		Ceph:                  monitorRawJSON(resource.Ceph),
		TrueNAS:               monitorRawJSON(resource.TrueNAS),
		VMware:                monitorRawJSON(resource.VMware),
		Availability:          monitorRawJSON(resource.Availability),
		AvailabilityChecks:    monitorRawJSON(resource.AvailabilityChecks),
		VirtualMachine:        monitorRawJSON(resource.VirtualMachine),
		PlatformData:          monitorPlatformData(&resource, resourceType, platformID),
	}

	hasNetwork, rx, tx := monitorNetworkMetricInput(resource.Metrics)
	input.HasNetwork = hasNetwork
	input.NetworkRX = rx
	input.NetworkTX = tx
	if hasNetwork && resource.Metrics != nil {
		if resource.Metrics.NetInObservedAt != nil && !resource.Metrics.NetInObservedAt.IsZero() {
			input.NetworkRXObservedAt = resource.Metrics.NetInObservedAt.UnixMilli()
		}
		if resource.Metrics.NetOutObservedAt != nil && !resource.Metrics.NetOutObservedAt.IsZero() {
			input.NetworkTXObservedAt = resource.Metrics.NetOutObservedAt.UnixMilli()
		}
	}
	input.DiskReadRate, input.DiskWriteRate = monitorDiskIOMetricInput(resource.Metrics)
	if (input.DiskReadRate != nil || input.DiskWriteRate != nil) && resource.Metrics != nil {
		input.DiskIOMeasuredBy = monitorDiskIOMeasuredBy(resource.Metrics)
		if resource.Metrics.DiskReadObservedAt != nil && !resource.Metrics.DiskReadObservedAt.IsZero() {
			input.DiskReadObservedAt = resource.Metrics.DiskReadObservedAt.UnixMilli()
		}
		if resource.Metrics.DiskWriteObservedAt != nil && !resource.Metrics.DiskWriteObservedAt.IsZero() {
			input.DiskWriteObservedAt = resource.Metrics.DiskWriteObservedAt.UnixMilli()
		}
	}

	return input
}

func monitorRawJSON(value interface{}) json.RawMessage {
	if value == nil {
		return nil
	}
	// Optional facets arrive as typed nil pointers/slices in an interface.
	// Marshaling "null" only to discard it costs one encode and allocation
	// per absent facet, on every row and frame. Named slice/map marshalers
	// still get their normal chance to emit a non-null representation.
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Ptr:
		if v.IsNil() {
			return nil
		}
	case reflect.Slice, reflect.Map:
		if v.IsNil() {
			if _, custom := value.(json.Marshaler); !custom {
				if _, customText := value.(encoding.TextMarshaler); !customText {
					return nil
				}
			}
		}
	}
	encoded, err := json.Marshal(value)
	if err != nil || string(encoded) == "null" {
		return nil
	}
	return encoded
}

// slimResourceForBroadcast trims static metadata the client-facing stream was
// re-shipping on every resource (governed gap resource-payload-static-metadata).
// It only edits the freshly refreshed per-broadcast copy, never stored state:
//   - Aliases duplicating superseded canonical ids are dropped; the ids remain
//     available in canonicalIdentity.supersededIds, which identity consumers
//     also resolve against.
//   - Default-posture policy and its AI-safe summary are omitted; consumers
//     treat a missing policy as the default posture, and the summary is only
//     rendered for non-default postures.
func equalTrimmedFold(candidate, target string) bool {
	return strings.EqualFold(strings.TrimSpace(candidate), target)
}

func aliasMatchesBroadcastSelfOrSuperseded(alias, trimmedID string, supersededIDs []string) bool {
	trimmedAlias := strings.TrimSpace(alias)
	if trimmedID != "" && strings.EqualFold(trimmedAlias, trimmedID) {
		return true
	}
	for _, id := range supersededIDs {
		if equalTrimmedFold(id, trimmedAlias) {
			return true
		}
	}
	return false
}

func slimResourceForBroadcast(resource *unifiedresources.Resource) {
	slimResourceForBroadcastWithArena(resource, nil)
}

func slimResourceForBroadcastWithArena(resource *unifiedresources.Resource, feArena *broadcastFrontendArena) {
	if resource == nil {
		return
	}
	if canonical := resource.Canonical; canonical != nil && len(canonical.Aliases) > 0 {
		trimmedID := strings.TrimSpace(resource.ID)
		hasDuplicate := false
		for _, alias := range canonical.Aliases {
			if aliasMatchesBroadcastSelfOrSuperseded(alias, trimmedID, canonical.SupersededIDs) {
				hasDuplicate = true
				break
			}
		}
		if hasDuplicate {
			var stack [24]string
			var aliasList []string
			if len(canonical.Aliases) <= len(stack) {
				aliasList = stack[:0]
			} else {
				aliasList = make([]string, 0, len(canonical.Aliases))
			}
			if len(canonical.SupersededIDs) <= 24 {
				for _, alias := range canonical.Aliases {
					if aliasMatchesBroadcastSelfOrSuperseded(alias, trimmedID, canonical.SupersededIDs) {
						continue
					}
					aliasList = append(aliasList, alias)
				}
			} else {
				duplicated := make(map[string]struct{}, len(canonical.SupersededIDs)+2)
				for _, id := range canonical.SupersededIDs {
					duplicated[strings.ToLower(strings.TrimSpace(id))] = struct{}{}
				}
				if trimmedID != "" {
					duplicated[strings.ToLower(trimmedID)] = struct{}{}
				}
				for _, alias := range canonical.Aliases {
					if _, dup := duplicated[strings.ToLower(strings.TrimSpace(alias))]; dup {
						continue
					}
					aliasList = append(aliasList, alias)
				}
			}
			var copiedCanonical *unifiedresources.CanonicalIdentity
			if feArena == nil {
				copied := *canonical
				copiedCanonical = &copied
			} else {
				copiedCanonical = feArena.canonicals.alloc(feArena.cap(1, 256))
				*copiedCanonical = *canonical
			}
			copiedCanonical.Aliases = feArena.allocStringSlice(aliasList)
			resource.Canonical = copiedCanonical
		}
	}
	if isDefaultBroadcastResourcePolicy(resource.Policy) {
		resource.Policy = nil
		resource.AISafeSummary = ""
	}
}

// isDefaultBroadcastResourcePolicy mirrors the frontend's
// hasDefaultResourcePolicyPosture: internal sensitivity, cloud-summary
// routing, and no redactions is the posture consumers assume when the
// broadcast omits the policy entirely.
func isDefaultBroadcastResourcePolicy(policy *unifiedresources.ResourcePolicy) bool {
	return policy != nil &&
		policy.Sensitivity == unifiedresources.ResourceSensitivityInternal &&
		policy.Routing.Scope == unifiedresources.ResourceRoutingScopeCloudSummary &&
		len(policy.Routing.Redact) == 0
}

// broadcastActionRefusalsJSON encodes a row's refusals for the catalog without
// Detail. Detail names one host's identity for logs and error envelopes, and
// leaving it in would give every disconnected host its own catalog entry.
func broadcastActionRefusalsJSON(refusals []unifiedresources.ResourceActionReadiness) json.RawMessage {
	if len(refusals) == 0 {
		return nil
	}
	wire := make([]unifiedresources.ResourceActionReadiness, len(refusals))
	for i, refusal := range refusals {
		refusal.Detail = ""
		wire[i] = refusal
	}
	return monitorRawJSON(wire)
}

// capabilityCatalogID derives the stable catalog id for one marshaled
// capabilities blob. Content-addressed ids keep the catalog and refs stable
// across restarts and reconnects, so they never churn websocket deltas.
func capabilityCatalogID(encoded json.RawMessage) string {
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:6])
}

func monitorDiscoveryTarget(resource *unifiedresources.Resource, resourceType string) *unifiedresources.DiscoveryTarget {
	switch resourceType {
	case "agent", "docker-host":
		agentID := monitorAgentTargetID(resource)
		if agentID == "" {
			return nil
		}
		return &unifiedresources.DiscoveryTarget{
			ResourceType: string(unifiedresources.ResourceTypeAgent),
			AgentID:      agentID,
			ResourceID:   agentID,
			Hostname:     monitorTargetHostname(resource),
		}
	default:
		return nil
	}
}

func monitorMetricsTarget(resource *unifiedresources.Resource, resourceType string) *unifiedresources.MetricsTarget {
	switch resourceType {
	case "agent", "docker-host":
		agentID := monitorAgentTargetID(resource)
		if agentID == "" {
			return nil
		}
		return &unifiedresources.MetricsTarget{
			ResourceType: string(unifiedresources.ResourceTypeAgent),
			ResourceID:   agentID,
		}
	default:
		return nil
	}
}

func monitorAgentTargetID(resource *unifiedresources.Resource) string {
	if resource.Agent != nil {
		if id := strings.TrimSpace(resource.Agent.AgentID); id != "" {
			return id
		}
	}
	if resource.Docker != nil {
		if id := strings.TrimSpace(resource.Docker.AgentID); id != "" {
			return id
		}
		if id := strings.TrimSpace(resource.Docker.HostSourceID); id != "" {
			return id
		}
	}
	if resource.Kubernetes != nil {
		if id := strings.TrimSpace(resource.Kubernetes.AgentID); id != "" {
			return id
		}
	}
	return ""
}

func monitorTargetHostname(resource *unifiedresources.Resource) string {
	if resource.Agent != nil {
		if hostname := strings.TrimSpace(resource.Agent.Hostname); hostname != "" {
			return hostname
		}
	}
	if resource.Docker != nil {
		if hostname := strings.TrimSpace(resource.Docker.Hostname); hostname != "" {
			return hostname
		}
	}
	if resource.PBS != nil {
		if hostname := strings.TrimSpace(resource.PBS.Hostname); hostname != "" {
			return hostname
		}
	}
	if resource.PMG != nil {
		if hostname := strings.TrimSpace(resource.PMG.Hostname); hostname != "" {
			return hostname
		}
	}
	return strings.TrimSpace(resource.Name)
}

func monitorFrontendResourceType(resource *unifiedresources.Resource) string {
	return string(unifiedresources.ContractResourceType(*resource))
}

func monitorFrontendNames(resource *unifiedresources.Resource, resourceType string) (string, string) {
	name := strings.TrimSpace(unifiedresources.ResourceDisplayName(*resource))
	if name == "" {
		name = resource.ID
	}
	return name, name
}

func monitorPlatformType(resource *unifiedresources.Resource, resourceType string) string {
	if resource.Proxmox != nil {
		return "proxmox-pve"
	}
	if resource.VMware != nil {
		return "vmware-vsphere"
	}
	if resource.TrueNAS != nil {
		return "truenas"
	}
	if resource.Availability != nil {
		return "generic"
	}
	if storagePlatform := monitorStoragePlatformType(resource.Storage, resource.Sources); storagePlatform != "" {
		return storagePlatform
	}
	switch resourceType {
	case "vm", "system-container":
		if monitorHasSource(resource.Sources, unifiedresources.SourceProxmox) {
			return "proxmox-pve"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourceVMware) {
			return "vmware-vsphere"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourceTrueNAS) {
			return "truenas"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourceAgent) {
			return "agent"
		}
		return "proxmox-pve"
	case "storage", "pool":
		if monitorHasSource(resource.Sources, unifiedresources.SourceProxmox) {
			return "proxmox-pve"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourcePBS) {
			return "proxmox-pbs"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourceTrueNAS) {
			return "truenas"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourceVMware) {
			return "vmware-vsphere"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourceAgent) {
			return "agent"
		}
		return "generic"
	case "docker-host", "app-container":
		return "docker"
	case "k8s-cluster", "k8s-node", "pod", "k8s-deployment":
		return "kubernetes"
	case "pbs":
		return "proxmox-pbs"
	case "pmg":
		return "proxmox-pmg"
	case "agent":
		return "agent"
	default:
		if monitorHasSource(resource.Sources, unifiedresources.SourceK8s) {
			return "kubernetes"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourceDocker) {
			return "docker"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourcePBS) {
			return "proxmox-pbs"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourcePMG) {
			return "proxmox-pmg"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourceAgent) {
			return "agent"
		}
		if monitorHasSource(resource.Sources, unifiedresources.SourceProxmox) {
			return "proxmox-pve"
		}
		for _, source := range resource.Sources {
			if candidate := strings.TrimSpace(string(source)); candidate != "" {
				return candidate
			}
		}
		return "unknown"
	}
}

func monitorStoragePlatformType(storage *unifiedresources.StorageMeta, sources []unifiedresources.DataSource) string {
	if storage == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(storage.Platform)) {
	case "proxmox", "proxmox-pve", "pve":
		return "proxmox-pve"
	case "pbs", "proxmox-pbs":
		return "proxmox-pbs"
	case "truenas":
		return "truenas"
	case "vmware", "vmware-vsphere", "vsphere":
		return "vmware-vsphere"
	case "docker", "podman":
		return "docker"
	case "kubernetes", "k8s":
		return "kubernetes"
	case "unraid":
		if monitorHasSource(sources, unifiedresources.SourceAgent) {
			return "agent"
		}
		return "generic"
	default:
		return ""
	}
}

func monitorPlatformID(resource *unifiedresources.Resource, resourceType string) string {
	switch resourceType {
	case "node", "vm", "system-container":
		if resource.Proxmox != nil && strings.TrimSpace(resource.Proxmox.Instance) != "" {
			return strings.TrimSpace(resource.Proxmox.Instance)
		}
	case "agent":
		if resource.Agent != nil && strings.TrimSpace(resource.Agent.AgentID) != "" {
			return strings.TrimSpace(resource.Agent.AgentID)
		}
	case "docker-host":
		if resource.Docker != nil && strings.TrimSpace(resource.Docker.Hostname) != "" {
			return strings.TrimSpace(resource.Docker.Hostname)
		}
	case "app-container":
		if resource.Docker != nil && strings.TrimSpace(resource.Docker.Hostname) != "" {
			return strings.TrimSpace(resource.Docker.Hostname)
		}
		if resource.ParentID != nil {
			return strings.TrimSpace(*resource.ParentID)
		}
	case "k8s-cluster", "k8s-node", "pod", "k8s-deployment":
		if resource.Kubernetes != nil && strings.TrimSpace(resource.Kubernetes.AgentID) != "" {
			return strings.TrimSpace(resource.Kubernetes.AgentID)
		}
	case "pbs":
		if resource.PBS != nil && strings.TrimSpace(resource.PBS.Hostname) != "" {
			return strings.TrimSpace(resource.PBS.Hostname)
		}
	case "pmg":
		if resource.PMG != nil && strings.TrimSpace(resource.PMG.Hostname) != "" {
			return strings.TrimSpace(resource.PMG.Hostname)
		}
	case "network-endpoint":
		if resource.Availability != nil {
			if targetID := strings.TrimSpace(resource.Availability.TargetID); targetID != "" {
				return targetID
			}
			if address := strings.TrimSpace(resource.Availability.Address); address != "" {
				return address
			}
		}
	}
	return resource.ID
}

func monitorFrontendStatus(resource *unifiedresources.Resource, resourceType string) string {
	switch resourceType {
	case "app-container":
		switch resource.Status {
		case unifiedresources.StatusOnline:
			return "running"
		case unifiedresources.StatusOffline:
			return "stopped"
		case unifiedresources.StatusWarning:
			return "degraded"
		}
	case "pod":
		if resource.Kubernetes != nil {
			phase := strings.ToLower(strings.TrimSpace(resource.Kubernetes.PodPhase))
			switch phase {
			case "pending", "unknown":
				return "degraded"
			case "succeeded", "failed":
				return "stopped"
			}
			// Phase=Running is not enough — a pod can have Phase=Running with
			// CrashLoopBackOff containers, which statusFromKubernetesPod
			// correctly classifies as StatusWarning. Fall through to the
			// unified-status mapping below so that surfaces as "degraded".
		}
	}

	switch resource.Status {
	case unifiedresources.StatusOnline:
		if monitorIsWorkloadType(resourceType) || resourceType == "pod" {
			return "running"
		}
		return "online"
	case unifiedresources.StatusOffline:
		if monitorIsWorkloadType(resourceType) || resourceType == "pod" {
			return "stopped"
		}
		return "offline"
	case unifiedresources.StatusWarning:
		return "degraded"
	default:
		return "unknown"
	}
}

func monitorIsWorkloadType(resourceType string) bool {
	switch resourceType {
	case "app-container", "system-container", "vm", "oci-container":
		return true
	default:
		return false
	}
}

func monitorClusterID(resource *unifiedresources.Resource) string {
	if clusterID := strings.TrimSpace(unifiedresources.ResourceClusterName(*resource)); clusterID != "" {
		return clusterID
	}

	if resource.Docker != nil && resource.Docker.Swarm != nil {
		if name := strings.TrimSpace(resource.Docker.Swarm.ClusterName); name != "" {
			return name
		}
		if id := strings.TrimSpace(resource.Docker.Swarm.ClusterID); id != "" {
			return id
		}
	}

	return ""
}

func monitorMetricInput(metric *unifiedresources.MetricValue) *models.ResourceMetricInput {
	if metric == nil {
		return nil
	}

	current := metric.Percent
	if current == 0 {
		current = metric.Value
	}
	if metric.Percent != 0 && metric.Value != 0 {
		current = math.Max(metric.Percent, metric.Value)
	}

	result := &models.ResourceMetricInput{Current: current, Observation: metric.Observation}
	if metric.Total != nil {
		total := *metric.Total
		result.Total = &total
	}
	if metric.Used != nil {
		used := *metric.Used
		result.Used = &used
	}
	if metric.Free != nil {
		free := *metric.Free
		result.Free = &free
	} else if result.Total != nil && result.Used != nil {
		free := *result.Total - *result.Used
		result.Free = &free
	}
	return result
}

func monitorNetworkMetricInput(metrics *unifiedresources.ResourceMetrics) (bool, int64, int64) {
	if metrics == nil || (metrics.NetIn == nil && metrics.NetOut == nil) {
		return false, 0, 0
	}

	var rx int64
	var tx int64
	if metrics.NetIn != nil {
		rx = int64(math.Round(metrics.NetIn.Value))
	}
	if metrics.NetOut != nil {
		tx = int64(math.Round(metrics.NetOut.Value))
	}
	return true, rx, tx
}

func monitorDiskIOMetricInput(metrics *unifiedresources.ResourceMetrics) (*int64, *int64) {
	return monitorDiskIOMetricInputWithArena(metrics, nil)
}

func monitorDiskIOMetricInputWithArena(metrics *unifiedresources.ResourceMetrics, feArena *broadcastFrontendArena) (*int64, *int64) {
	if metrics == nil || (metrics.DiskRead == nil && metrics.DiskWrite == nil) {
		return nil, nil
	}
	var read, write *int64
	if metrics.DiskRead != nil {
		read = feArena.allocInt64(int64(math.Round(metrics.DiskRead.Value)))
	}
	if metrics.DiskWrite != nil {
		write = feArena.allocInt64(int64(math.Round(metrics.DiskWrite.Value)))
	}
	return read, write
}

// monitorDiskIOMeasuredBy names a measurer other than the row's own platform.
// It is empty when the two directions disagree: one name must fit both.
func monitorDiskIOMeasuredBy(metrics *unifiedresources.ResourceMetrics) string {
	if metrics == nil {
		return ""
	}
	read, write := metrics.DiskRead, metrics.DiskWrite
	switch {
	case read == nil && write == nil:
		return ""
	case read == nil:
		return string(write.MeasuredBy)
	case write == nil || write.MeasuredBy == read.MeasuredBy:
		return string(read.MeasuredBy)
	default:
		return ""
	}
}

func monitorTemperature(resource *unifiedresources.Resource) *float64 {
	return monitorTemperatureWithArena(resource, nil)
}

func monitorTemperatureWithArena(resource *unifiedresources.Resource, feArena *broadcastFrontendArena) *float64 {
	if resource.Agent != nil && resource.Agent.Temperature != nil {
		return feArena.allocFloat64(*resource.Agent.Temperature)
	}
	if resource.Proxmox != nil && resource.Proxmox.Temperature != nil {
		return feArena.allocFloat64(*resource.Proxmox.Temperature)
	}
	if resource.Docker != nil && resource.Docker.Temperature != nil {
		return feArena.allocFloat64(*resource.Docker.Temperature)
	}
	if resource.Kubernetes != nil && resource.Kubernetes.Temperature != nil {
		return feArena.allocFloat64(*resource.Kubernetes.Temperature)
	}
	return nil
}

func monitorUptime(resource *unifiedresources.Resource) *int64 {
	return monitorUptimeWithArena(resource, nil)
}

func monitorUptimeWithArena(resource *unifiedresources.Resource, feArena *broadcastFrontendArena) *int64 {
	if resource.Agent != nil && resource.Agent.UptimeSeconds > 0 {
		return feArena.allocInt64(resource.Agent.UptimeSeconds)
	}
	if resource.Proxmox != nil && resource.Proxmox.Uptime > 0 {
		return feArena.allocInt64(resource.Proxmox.Uptime)
	}
	if resource.Docker != nil && resource.Docker.UptimeSeconds > 0 {
		return feArena.allocInt64(resource.Docker.UptimeSeconds)
	}
	if resource.Kubernetes != nil && resource.Kubernetes.UptimeSeconds > 0 {
		return feArena.allocInt64(resource.Kubernetes.UptimeSeconds)
	}
	if resource.PBS != nil && resource.PBS.UptimeSeconds > 0 {
		return feArena.allocInt64(resource.PBS.UptimeSeconds)
	}
	if resource.PMG != nil && resource.PMG.UptimeSeconds > 0 {
		return feArena.allocInt64(resource.PMG.UptimeSeconds)
	}
	if resource.TrueNAS != nil && resource.TrueNAS.UptimeSeconds > 0 {
		return feArena.allocInt64(resource.TrueNAS.UptimeSeconds)
	}
	// Canonical Resource.Uptime is the universal fallback. The vSphere
	// adapter populates only this field for ESXi hosts and VMs (no
	// vmware-specific UptimeSeconds carve-out), so without this fall the
	// websocket broadcast layer would drop uptime for VMware-backed rows
	// even though the REST `/api/resources` payload exposes it on
	// `resource.uptime` directly.
	if resource.Uptime > 0 {
		return feArena.allocInt64(resource.Uptime)
	}
	return nil
}

func monitorLabels(resource *unifiedresources.Resource) map[string]string {
	if resource.Kubernetes == nil || len(resource.Kubernetes.Labels) == 0 {
		return nil
	}
	labels := make(map[string]string, len(resource.Kubernetes.Labels))
	for key, value := range resource.Kubernetes.Labels {
		labels[key] = value
	}
	return labels
}

func monitorIdentity(resource *unifiedresources.Resource, fallbackName string) *models.ResourceIdentityInput {
	hostname := ""
	if resource.Agent != nil {
		hostname = strings.TrimSpace(resource.Agent.Hostname)
	}
	if hostname == "" && resource.Docker != nil {
		hostname = strings.TrimSpace(resource.Docker.Hostname)
	}
	if hostname == "" && resource.Proxmox != nil {
		hostname = strings.TrimSpace(resource.Proxmox.NodeName)
	}
	if hostname == "" && resource.Availability != nil {
		hostname = strings.TrimSpace(resource.Availability.Address)
	}
	if hostname == "" {
		for _, candidate := range resource.Identity.Hostnames {
			if trimmed := strings.TrimSpace(candidate); trimmed != "" {
				hostname = trimmed
				break
			}
		}
	}
	if hostname == "" {
		hostname = fallbackName
	}

	ips := make([]string, 0, len(resource.Identity.IPAddresses))
	for _, ip := range resource.Identity.IPAddresses {
		trimmed := strings.TrimSpace(ip)
		if trimmed == "" {
			continue
		}
		ips = append(ips, trimmed)
	}

	machineID := strings.TrimSpace(resource.Identity.MachineID)
	if hostname == "" && machineID == "" && len(ips) == 0 {
		return nil
	}

	return &models.ResourceIdentityInput{
		Hostname:  hostname,
		MachineID: machineID,
		IPs:       ips,
	}
}

var emptyFloat64Slice = []float64{}

// Typed lexical-order platform payloads mirror the map-encoder key set and order
// without per-row map[string]interface{} allocations or sorting overhead.
type broadcastProxmoxNodePlatformData struct {
	ClusterName      string                    `json:"clusterName"`
	ConnectionHealth string                    `json:"connectionHealth"`
	CPUInfo          *unifiedresources.CPUInfo `json:"cpuInfo"`
	GuestURL         string                    `json:"guestURL"`
	Host             string                    `json:"host"`
	Instance         string                    `json:"instance"`
	IsClusterMember  bool                      `json:"isClusterMember"`
	KernelVersion    string                    `json:"kernelVersion"`
	LoadAverage      []float64                 `json:"loadAverage"`
	PVEVersion       string                    `json:"pveVersion"`
	Sources          []string                  `json:"sources,omitempty"`
}

type broadcastAgentPlatformData struct {
	AgentVersion  string                              `json:"agentVersion"`
	Architecture  string                              `json:"architecture"`
	Disks         []unifiedresources.DiskInfo         `json:"disks"`
	Interfaces    []unifiedresources.NetworkInterface `json:"interfaces"`
	KernelVersion string                              `json:"kernelVersion"`
	Memory        *unifiedresources.AgentMemoryMeta   `json:"memory"`
	OSName        string                              `json:"osName"`
	OSVersion     string                              `json:"osVersion"`
	Platform      string                              `json:"platform"`
	Sources       []string                            `json:"sources,omitempty"`
}

type broadcastDockerHostPlatformData struct {
	AgentID        string                              `json:"agentId"`
	AgentVersion   string                              `json:"agentVersion"`
	Architecture   string                              `json:"architecture"`
	Disks          []unifiedresources.DiskInfo         `json:"disks"`
	DockerVersion  string                              `json:"dockerVersion"`
	Interfaces     []unifiedresources.NetworkInterface `json:"interfaces"`
	KernelVersion  string                              `json:"kernelVersion"`
	OS             string                              `json:"os"`
	Runtime        string                              `json:"runtime"`
	RuntimeVersion string                              `json:"runtimeVersion"`
	Sources        []string                            `json:"sources,omitempty"`
	Swarm          *unifiedresources.DockerSwarmInfo   `json:"swarm"`
}

type broadcastAppContainerPlatformData struct {
	CreatedAt time.Time `json:"createdAt"`
	Health    string    `json:"health"`
	HostID    string    `json:"hostId"`
	HostName  string    `json:"hostName"`
	Image     string    `json:"image"`
	Sources   []string  `json:"sources,omitempty"`
	State     string    `json:"state"`
	Status    string    `json:"status"`
}

type broadcastK8sClusterPlatformData struct {
	AgentID           string   `json:"agentId"`
	Context           string   `json:"context"`
	CustomDisplayName string   `json:"customDisplayName"`
	Hidden            bool     `json:"hidden"`
	NodeCount         int      `json:"nodeCount"`
	PendingUninstall  bool     `json:"pendingUninstall"`
	Server            string   `json:"server"`
	Sources           []string `json:"sources,omitempty"`
	Version           string   `json:"version"`
}

type broadcastK8sNodePlatformData struct {
	AllocatableCPUCores     int64    `json:"allocatableCpuCores"`
	AllocatableMemoryBytes  int64    `json:"allocatableMemoryBytes"`
	AllocatablePods         int64    `json:"allocatablePods"`
	Architecture            string   `json:"architecture"`
	CapacityCPUCores        int64    `json:"capacityCpuCores"`
	CapacityMemoryBytes     int64    `json:"capacityMemoryBytes"`
	CapacityPods            int64    `json:"capacityPods"`
	ClusterID               string   `json:"clusterId"`
	ContainerRuntimeVersion string   `json:"containerRuntimeVersion"`
	KernelVersion           string   `json:"kernelVersion"`
	KubeletVersion          string   `json:"kubeletVersion"`
	OSImage                 string   `json:"osImage"`
	Ready                   bool     `json:"ready"`
	Roles                   []string `json:"roles"`
	Sources                 []string `json:"sources,omitempty"`
	Unschedulable           bool     `json:"unschedulable"`
}

type broadcastK8sPodPlatformData struct {
	ClusterID string   `json:"clusterId"`
	Namespace string   `json:"namespace"`
	NodeName  string   `json:"nodeName"`
	OwnerKind string   `json:"ownerKind"`
	OwnerName string   `json:"ownerName"`
	Phase     string   `json:"phase"`
	Restarts  int      `json:"restarts"`
	Sources   []string `json:"sources,omitempty"`
}

type broadcastK8sDeploymentPlatformData struct {
	AvailableReplicas int32    `json:"availableReplicas"`
	ClusterID         string   `json:"clusterId"`
	DesiredReplicas   int32    `json:"desiredReplicas"`
	Namespace         string   `json:"namespace"`
	ReadyReplicas     int32    `json:"readyReplicas"`
	Sources           []string `json:"sources,omitempty"`
	UpdatedReplicas   int32    `json:"updatedReplicas"`
}

type broadcastPBSPlatformData struct {
	ConnectionHealth string   `json:"connectionHealth"`
	Host             string   `json:"host"`
	MemoryTotal      int64    `json:"memoryTotal"`
	MemoryUsed       int64    `json:"memoryUsed"`
	NumDatastores    int      `json:"numDatastores"`
	Sources          []string `json:"sources,omitempty"`
	Version          string   `json:"version"`
}

type broadcastPMGPlatformData struct {
	ConnectionHealth string    `json:"connectionHealth"`
	Host             string    `json:"host"`
	LastUpdated      time.Time `json:"lastUpdated"`
	MailCountTotal   float64   `json:"mailCountTotal"`
	NodeCount        int       `json:"nodeCount"`
	QueueActive      int       `json:"queueActive"`
	QueueDeferred    int       `json:"queueDeferred"`
	QueueHold        int       `json:"queueHold"`
	QueueIncoming    int       `json:"queueIncoming"`
	QueueTotal       int       `json:"queueTotal"`
	Sources          []string  `json:"sources,omitempty"`
	SpamIn           float64   `json:"spamIn"`
	Version          string    `json:"version"`
	VirusIn          float64   `json:"virusIn"`
}

type broadcastStorageMinimalPlatformData struct {
	Active   bool     `json:"active"`
	Content  string   `json:"content"`
	Enabled  bool     `json:"enabled"`
	Instance string   `json:"instance"`
	Node     string   `json:"node"`
	Shared   bool     `json:"shared"`
	Sources  []string `json:"sources,omitempty"`
	Type     string   `json:"type"`
}

type broadcastStoragePlatformData struct {
	Active            bool                          `json:"active"`
	ArrayState        string                        `json:"arrayState"`
	Content           string                        `json:"content"`
	ContentTypes      []string                      `json:"contentTypes"`
	Enabled           bool                          `json:"enabled"`
	Instance          string                        `json:"instance"`
	IsCeph            bool                          `json:"isCeph"`
	IsZFS             bool                          `json:"isZfs"`
	Node              string                        `json:"node"`
	Nodes             []string                      `json:"nodes"`
	NumDisabled       int                           `json:"numDisabled"`
	NumInvalid        int                           `json:"numInvalid"`
	NumMissing        int                           `json:"numMissing"`
	NumProtected      int                           `json:"numProtected"`
	Path              string                        `json:"path"`
	Platform          string                        `json:"platform"`
	Pool              string                        `json:"pool"`
	PostureSummary    string                        `json:"postureSummary"`
	Protection        string                        `json:"protection"`
	ProtectionReduced bool                          `json:"protectionReduced"`
	ProtectionSummary string                        `json:"protectionSummary"`
	RebuildInProgress bool                          `json:"rebuildInProgress"`
	RebuildSummary    string                        `json:"rebuildSummary"`
	Risk              *unifiedresources.StorageRisk `json:"risk"`
	RiskSummary       string                        `json:"riskSummary"`
	Shared            bool                          `json:"shared"`
	Sources           []string                      `json:"sources,omitempty"`
	SyncAction        string                        `json:"syncAction"`
	SyncProgress      float64                       `json:"syncProgress"`
	Topology          string                        `json:"topology"`
	Type              string                        `json:"type"`
	ZFSChecksumErrors int64                         `json:"zfsChecksumErrors"`
	ZFSPool           *models.ZFSPool               `json:"zfsPool,omitempty"`
	ZFSPoolState      string                        `json:"zfsPoolState"`
	ZFSReadErrors     int64                         `json:"zfsReadErrors"`
	ZFSWriteErrors    int64                         `json:"zfsWriteErrors"`
}

type broadcastNetworkEndpointPlatformData struct {
	Address             string     `json:"address"`
	Available           bool       `json:"available"`
	ConsecutiveFailures int        `json:"consecutiveFailures"`
	Enabled             bool       `json:"enabled"`
	FailureThreshold    int        `json:"failureThreshold"`
	LastChecked         *time.Time `json:"lastChecked"`
	LastError           string     `json:"lastError"`
	LastSuccess         *time.Time `json:"lastSuccess"`
	LatencyMillis       int64      `json:"latencyMillis"`
	Path                string     `json:"path"`
	PollIntervalSeconds int        `json:"pollIntervalSeconds"`
	Port                int        `json:"port"`
	Protocol            string     `json:"protocol"`
	Sources             []string   `json:"sources,omitempty"`
	TargetID            string     `json:"targetId"`
	TimeoutMillis       int        `json:"timeoutMillis"`
}

func monitorPlatformData(resource *unifiedresources.Resource, resourceType string, platformID string) json.RawMessage {
	payload := monitorPlatformDataPayload(resource, resourceType, platformID, monitorSourceKeys(resource.Sources))
	if payload == nil {
		return nil
	}
	return monitorRawJSON(payload)
}

func (a *broadcastRawJSONArena) encodePlatformData(
	dst *json.RawMessage,
	resource *unifiedresources.Resource,
	resourceType string,
	platformID string,
	sourceKeys []string,
) {
	if payload := populatePlatformDataScratch(&a.platformScratch, resource, resourceType, platformID, sourceKeys); payload != nil {
		a.encode(dst, payload)
	}
}

func monitorPlatformDataPayload(resource *unifiedresources.Resource, resourceType string, platformID string, sourceKeys []string) interface{} {
	return populatePlatformDataScratch(nil, resource, resourceType, platformID, sourceKeys)
}

func populatePlatformDataScratch(
	scratch *broadcastPlatformScratch,
	resource *unifiedresources.Resource,
	resourceType string,
	platformID string,
	sourceKeys []string,
) any {
	switch resourceType {
	case "node":
		if resource.Proxmox != nil {
			v := broadcastProxmoxNodePlatformData{
				ClusterName:      resource.Proxmox.ClusterName,
				ConnectionHealth: monitorSourceStatus(resource.SourceStatus, unifiedresources.SourceProxmox),
				CPUInfo:          resource.Proxmox.CPUInfo,
				GuestURL:         "",
				Host:             "",
				Instance:         resource.Proxmox.Instance,
				IsClusterMember:  resource.Proxmox.ClusterName != "",
				KernelVersion:    resource.Proxmox.KernelVersion,
				LoadAverage:      emptyFloat64Slice,
				PVEVersion:       resource.Proxmox.PVEVersion,
				Sources:          sourceKeys,
			}
			if scratch != nil {
				scratch.proxmoxNode = v
				return &scratch.proxmoxNode
			}
			return v
		}
	case "vm", "system-container", "oci-container":
		if resource.Proxmox != nil {
			if scratch != nil {
				fillBroadcastProxmoxGuest(&scratch.proxmoxGuest, resource, sourceKeys, &scratch.proxmoxDisks, false)
				return &scratch.proxmoxGuest
			}
			return buildProxmoxVMPayloadWithSources(resource, sourceKeys)
		}
		return nil
	case "agent":
		if resource.Proxmox != nil {
			v := broadcastProxmoxNodePlatformData{
				ClusterName:      resource.Proxmox.ClusterName,
				ConnectionHealth: monitorSourceStatus(resource.SourceStatus, unifiedresources.SourceProxmox),
				CPUInfo:          resource.Proxmox.CPUInfo,
				GuestURL:         "",
				Host:             "",
				Instance:         resource.Proxmox.Instance,
				IsClusterMember:  resource.Proxmox.ClusterName != "",
				KernelVersion:    resource.Proxmox.KernelVersion,
				LoadAverage:      emptyFloat64Slice,
				PVEVersion:       resource.Proxmox.PVEVersion,
				Sources:          sourceKeys,
			}
			if scratch != nil {
				scratch.proxmoxNode = v
				return &scratch.proxmoxNode
			}
			return v
		}
		if resource.Agent != nil {
			v := broadcastAgentPlatformData{
				AgentVersion:  resource.Agent.AgentVersion,
				Architecture:  resource.Agent.Architecture,
				Disks:         resource.Agent.Disks,
				Interfaces:    resource.Agent.NetworkInterfaces,
				KernelVersion: resource.Agent.KernelVersion,
				Memory:        resource.Agent.Memory,
				OSName:        resource.Agent.OSName,
				OSVersion:     resource.Agent.OSVersion,
				Platform:      resource.Agent.Platform,
				Sources:       sourceKeys,
			}
			if scratch != nil {
				scratch.agent = v
				return &scratch.agent
			}
			return v
		}
	case "docker-host":
		if resource.Docker != nil {
			v := broadcastDockerHostPlatformData{
				AgentID:        platformID,
				AgentVersion:   resource.Docker.AgentVersion,
				Architecture:   resource.Docker.Architecture,
				Disks:          resource.Docker.Disks,
				DockerVersion:  resource.Docker.DockerVersion,
				Interfaces:     resource.Docker.NetworkInterfaces,
				KernelVersion:  resource.Docker.KernelVersion,
				OS:             resource.Docker.OS,
				Runtime:        resource.Docker.Runtime,
				RuntimeVersion: resource.Docker.RuntimeVersion,
				Sources:        sourceKeys,
				Swarm:          resource.Docker.Swarm,
			}
			if scratch != nil {
				scratch.dockerHost = v
				return &scratch.dockerHost
			}
			return v
		}
	case "app-container":
		if resource.Docker != nil {
			v := broadcastAppContainerPlatformData{
				CreatedAt: time.Time{},
				Health:    "",
				HostID:    monitorStringValue(resource.ParentID),
				HostName:  resource.Docker.Hostname,
				Image:     resource.Docker.Image,
				Sources:   sourceKeys,
				State:     strings.ToLower(string(resource.Status)),
				Status:    strings.ToLower(string(resource.Status)),
			}
			if scratch != nil {
				scratch.appContainer = v
				return &scratch.appContainer
			}
			return v
		}
	case "k8s-cluster":
		if resource.Kubernetes != nil {
			v := broadcastK8sClusterPlatformData{
				AgentID:           resource.Kubernetes.AgentID,
				Context:           resource.Kubernetes.Context,
				CustomDisplayName: "",
				Hidden:            false,
				NodeCount:         resource.ChildCount,
				PendingUninstall:  resource.Kubernetes.PendingUninstall,
				Server:            resource.Kubernetes.Server,
				Sources:           sourceKeys,
				Version:           resource.Kubernetes.Version,
			}
			if scratch != nil {
				scratch.k8sCluster = v
				return &scratch.k8sCluster
			}
			return v
		}
	case "k8s-node":
		if resource.Kubernetes != nil {
			v := broadcastK8sNodePlatformData{
				AllocatableCPUCores:     resource.Kubernetes.AllocCPU,
				AllocatableMemoryBytes:  resource.Kubernetes.AllocMemoryBytes,
				AllocatablePods:         resource.Kubernetes.AllocPods,
				Architecture:            resource.Kubernetes.Architecture,
				CapacityCPUCores:        resource.Kubernetes.CapacityCPU,
				CapacityMemoryBytes:     resource.Kubernetes.CapacityMemoryBytes,
				CapacityPods:            resource.Kubernetes.CapacityPods,
				ClusterID:               resource.Kubernetes.ClusterID,
				ContainerRuntimeVersion: resource.Kubernetes.ContainerRuntimeVersion,
				KernelVersion:           resource.Kubernetes.KernelVersion,
				KubeletVersion:          resource.Kubernetes.KubeletVersion,
				OSImage:                 resource.Kubernetes.OSImage,
				Ready:                   resource.Kubernetes.Ready != nil && *resource.Kubernetes.Ready,
				Roles:                   resource.Kubernetes.Roles,
				Sources:                 sourceKeys,
				Unschedulable:           resource.Kubernetes.Unschedulable,
			}
			if scratch != nil {
				scratch.k8sNode = v
				return &scratch.k8sNode
			}
			return v
		}
	case "pod":
		if resource.Kubernetes != nil {
			v := broadcastK8sPodPlatformData{
				ClusterID: resource.Kubernetes.ClusterID,
				Namespace: resource.Kubernetes.Namespace,
				NodeName:  resource.Kubernetes.NodeName,
				OwnerKind: resource.Kubernetes.OwnerKind,
				OwnerName: resource.Kubernetes.OwnerName,
				Phase:     resource.Kubernetes.PodPhase,
				Restarts:  resource.Kubernetes.Restarts,
				Sources:   sourceKeys,
			}
			if scratch != nil {
				scratch.k8sPod = v
				return &scratch.k8sPod
			}
			return v
		}
	case "k8s-deployment":
		if resource.Kubernetes != nil {
			v := broadcastK8sDeploymentPlatformData{
				AvailableReplicas: resource.Kubernetes.AvailableReplicas,
				ClusterID:         resource.Kubernetes.ClusterID,
				DesiredReplicas:   resource.Kubernetes.DesiredReplicas,
				Namespace:         resource.Kubernetes.Namespace,
				ReadyReplicas:     resource.Kubernetes.ReadyReplicas,
				Sources:           sourceKeys,
				UpdatedReplicas:   resource.Kubernetes.UpdatedReplicas,
			}
			if scratch != nil {
				scratch.k8sDeployment = v
				return &scratch.k8sDeployment
			}
			return v
		}
	case "pbs":
		if resource.PBS != nil {
			v := broadcastPBSPlatformData{
				ConnectionHealth: resource.PBS.ConnectionHealth,
				Host:             resource.PBS.Hostname,
				MemoryTotal:      monitorMetricTotal(monitorMetricValue(resource.Metrics, func(metrics *unifiedresources.ResourceMetrics) *unifiedresources.MetricValue { return metrics.Memory })),
				MemoryUsed:       monitorMetricUsed(monitorMetricValue(resource.Metrics, func(metrics *unifiedresources.ResourceMetrics) *unifiedresources.MetricValue { return metrics.Memory })),
				NumDatastores:    resource.PBS.DatastoreCount,
				Sources:          sourceKeys,
				Version:          resource.PBS.Version,
			}
			if scratch != nil {
				scratch.pbs = v
				return &scratch.pbs
			}
			return v
		}
	case "pmg":
		if resource.PMG != nil {
			v := broadcastPMGPlatformData{
				ConnectionHealth: resource.PMG.ConnectionHealth,
				Host:             resource.PMG.Hostname,
				LastUpdated:      resource.PMG.LastUpdated,
				MailCountTotal:   resource.PMG.MailCountTotal,
				NodeCount:        resource.PMG.NodeCount,
				QueueActive:      resource.PMG.QueueActive,
				QueueDeferred:    resource.PMG.QueueDeferred,
				QueueHold:        resource.PMG.QueueHold,
				QueueIncoming:    resource.PMG.QueueIncoming,
				QueueTotal:       resource.PMG.QueueTotal,
				Sources:          sourceKeys,
				SpamIn:           resource.PMG.SpamIn,
				Version:          resource.PMG.Version,
				VirusIn:          resource.PMG.VirusIn,
			}
			if scratch != nil {
				scratch.pmg = v
				return &scratch.pmg
			}
			return v
		}
	case "storage", "pool":
		return populateStoragePlatformScratch(scratch, resource, platformID, sourceKeys)
	case "network-endpoint":
		if resource.Availability != nil {
			v := broadcastNetworkEndpointPlatformData{
				Address:             resource.Availability.Address,
				Available:           resource.Availability.Available,
				ConsecutiveFailures: resource.Availability.ConsecutiveFailures,
				Enabled:             resource.Availability.Enabled,
				FailureThreshold:    resource.Availability.FailureThreshold,
				LastChecked:         resource.Availability.LastChecked,
				LastError:           resource.Availability.LastError,
				LastSuccess:         resource.Availability.LastSuccess,
				LatencyMillis:       resource.Availability.LatencyMillis,
				Path:                resource.Availability.Path,
				PollIntervalSeconds: resource.Availability.PollIntervalSeconds,
				Port:                resource.Availability.Port,
				Protocol:            resource.Availability.Protocol,
				Sources:             sourceKeys,
				TargetID:            resource.Availability.TargetID,
				TimeoutMillis:       resource.Availability.TimeoutMillis,
			}
			if scratch != nil {
				scratch.networkEndpoint = v
				return &scratch.networkEndpoint
			}
			return v
		}
	}
	return nil
}

func populateStoragePlatformScratch(scratch *broadcastPlatformScratch, resource *unifiedresources.Resource, platformID string, sourceKeys []string) any {
	nodeLabel := resource.ParentName
	if nodeLabel == "" {
		nodeLabel = monitorStringValue(resource.ParentID)
	}
	instance := platformID
	active := resource.Status == unifiedresources.StatusOnline
	if resource.Proxmox != nil {
		if trimmed := strings.TrimSpace(resource.Proxmox.Instance); trimmed != "" {
			instance = trimmed
		}
		if trimmed := strings.TrimSpace(resource.Proxmox.NodeName); trimmed != "" {
			nodeLabel = trimmed
		}
	}
	if resource.Storage == nil {
		v := broadcastStorageMinimalPlatformData{
			Active:   active,
			Content:  "",
			Enabled:  true,
			Instance: instance,
			Node:     nodeLabel,
			Shared:   false,
			Sources:  sourceKeys,
			Type:     "",
		}
		if scratch != nil {
			scratch.storageMinimal = v
			return &scratch.storageMinimal
		}
		return v
	}
	storage := resource.Storage
	v := broadcastStoragePlatformData{
		Active:            storage.Active,
		ArrayState:        storage.ArrayState,
		Content:           storage.Content,
		ContentTypes:      storage.ContentTypes,
		Enabled:           storage.Enabled,
		Instance:          instance,
		IsCeph:            storage.IsCeph,
		IsZFS:             storage.IsZFS,
		Node:              nodeLabel,
		Nodes:             storage.Nodes,
		NumDisabled:       storage.NumDisabled,
		NumInvalid:        storage.NumInvalid,
		NumMissing:        storage.NumMissing,
		NumProtected:      storage.NumProtected,
		Path:              storage.Path,
		Platform:          storage.Platform,
		Pool:              storage.Pool,
		PostureSummary:    storage.PostureSummary,
		Protection:        storage.Protection,
		ProtectionReduced: storage.ProtectionReduced,
		ProtectionSummary: storage.ProtectionSummary,
		RebuildInProgress: storage.RebuildInProgress,
		RebuildSummary:    storage.RebuildSummary,
		Risk:              storage.Risk,
		RiskSummary:       storage.RiskSummary,
		Shared:            storage.Shared,
		Sources:           sourceKeys,
		SyncAction:        storage.SyncAction,
		SyncProgress:      storage.SyncProgress,
		Topology:          storage.Topology,
		Type:              storage.Type,
		ZFSChecksumErrors: storage.ZFSChecksumErrors,
		ZFSPool:           storage.ZFSPool,
		ZFSPoolState:      storage.ZFSPoolState,
		ZFSReadErrors:     storage.ZFSReadErrors,
		ZFSWriteErrors:    storage.ZFSWriteErrors,
	}
	if scratch != nil {
		scratch.storage = v
		return &scratch.storage
	}
	return v
}

// Fixed wire records avoid rebuilding and sorting a map for every guest and
// filesystem on every broadcast. Fields stay in the former map encoder's
// lexical order, including explicit zero/null values, so raw JSON stays equal.
type broadcastProxmoxDisk struct {
	Device     string  `json:"device"`
	Free       int64   `json:"free"`
	Mountpoint string  `json:"mountpoint"`
	Total      int64   `json:"total"`
	Type       string  `json:"type"`
	Usage      float64 `json:"usage"`
	Used       int64   `json:"used"`
}

type broadcastProxmoxGuest struct {
	BackupInProgress bool                   `json:"backupInProgress"`
	Balloon          int64                  `json:"balloon"`
	CPUs             int                    `json:"cpus"`
	DiskRead         int64                  `json:"diskRead"`
	DiskWrite        int64                  `json:"diskWrite"`
	Disks            []broadcastProxmoxDisk `json:"disks"`
	Instance         string                 `json:"instance"`
	IPAddresses      []string               `json:"ipAddresses"`
	LastBackup       time.Time              `json:"lastBackup"`
	NetworkIn        int64                  `json:"networkIn"`
	NetworkOut       int64                  `json:"networkOut"`
	Node             string                 `json:"node"`
	Sources          []string               `json:"sources,omitempty"`
	SwapTotal        int64                  `json:"swapTotal"`
	SwapUsed         int64                  `json:"swapUsed"`
	Template         bool                   `json:"template"`
	VMID             int                    `json:"vmid"`
}

func convertProxmoxDisks(disks []unifiedresources.DiskInfo) []broadcastProxmoxDisk {
	return convertProxmoxDisksInto(nil, disks)
}

func convertProxmoxDisksInto(dst *[]broadcastProxmoxDisk, disks []unifiedresources.DiskInfo) []broadcastProxmoxDisk {
	if len(disks) == 0 {
		return nil
	}

	var out []broadcastProxmoxDisk
	if dst != nil {
		out = (*dst)[:0]
	}
	if cap(out) < len(disks) {
		out = make([]broadcastProxmoxDisk, 0, len(disks))
	}
	for _, d := range disks {
		usage := float64(0)
		if d.Total > 0 {
			usage = float64(d.Used) / float64(d.Total) * 100
		}
		out = append(out, broadcastProxmoxDisk{
			Device: d.Device, Free: d.Free, Mountpoint: d.Mountpoint,
			Total: d.Total, Type: d.Filesystem, Usage: usage, Used: d.Used,
		})
	}
	if dst != nil {
		*dst = out
	}
	return out
}

func buildProxmoxVMPayload(resource *unifiedresources.Resource) *broadcastProxmoxGuest {
	if resource == nil {
		return nil
	}
	return buildProxmoxVMPayloadWithSources(resource, monitorSourceKeys(resource.Sources))
}

func buildProxmoxVMPayloadWithSources(resource *unifiedresources.Resource, sourceKeys []string) *broadcastProxmoxGuest {
	if resource.Proxmox == nil {
		return nil
	}
	var guest broadcastProxmoxGuest
	fillBroadcastProxmoxGuest(&guest, resource, sourceKeys, nil, true)
	return &guest
}

func fillBroadcastProxmoxGuest(
	dst *broadcastProxmoxGuest,
	resource *unifiedresources.Resource,
	sourceKeys []string,
	disksBuf *[]broadcastProxmoxDisk,
	copyIPs bool,
) {
	var ips []string
	if copyIPs {
		ips = append([]string(nil), resource.Identity.IPAddresses...)
	} else if len(resource.Identity.IPAddresses) > 0 {
		ips = resource.Identity.IPAddresses
	}
	*dst = broadcastProxmoxGuest{
		VMID:       resource.Proxmox.VMID,
		Node:       resource.Proxmox.NodeName,
		Instance:   resource.Proxmox.Instance,
		CPUs:       resource.Proxmox.CPUs,
		Template:   resource.Proxmox.Template,
		NetworkIn:  monitorMetricInt64(resource.Metrics, func(metrics *unifiedresources.ResourceMetrics) *unifiedresources.MetricValue { return metrics.NetIn }),
		NetworkOut: monitorMetricInt64(resource.Metrics, func(metrics *unifiedresources.ResourceMetrics) *unifiedresources.MetricValue { return metrics.NetOut }),
		DiskRead:   monitorMetricInt64(resource.Metrics, func(metrics *unifiedresources.ResourceMetrics) *unifiedresources.MetricValue { return metrics.DiskRead }),
		DiskWrite: monitorMetricInt64(resource.Metrics, func(metrics *unifiedresources.ResourceMetrics) *unifiedresources.MetricValue {
			return metrics.DiskWrite
		}),
		Disks:      convertProxmoxDisksInto(disksBuf, resource.Proxmox.Disks),
		SwapUsed:   resource.Proxmox.SwapUsed,
		SwapTotal:  resource.Proxmox.SwapTotal,
		Balloon:    resource.Proxmox.Balloon,
		LastBackup: resource.Proxmox.LastBackup,
		// A backup of this guest is running right now; lastBackup still
		// points at the latest completed backup.
		BackupInProgress: resource.Proxmox.BackupInProgress,
		IPAddresses:      ips,
		Sources:          sourceKeys,
	}
}

func monitorMetricValue(metrics *unifiedresources.ResourceMetrics, pick func(*unifiedresources.ResourceMetrics) *unifiedresources.MetricValue) *unifiedresources.MetricValue {
	if metrics == nil {
		return nil
	}
	return pick(metrics)
}

func monitorMetricInt64(metrics *unifiedresources.ResourceMetrics, pick func(*unifiedresources.ResourceMetrics) *unifiedresources.MetricValue) int64 {
	metric := monitorMetricValue(metrics, pick)
	if metric == nil {
		return 0
	}
	return int64(math.Round(metric.Value))
}

func monitorMetricUsed(metric *unifiedresources.MetricValue) int64 {
	if metric == nil || metric.Used == nil {
		return 0
	}
	return *metric.Used
}

func monitorMetricTotal(metric *unifiedresources.MetricValue) int64 {
	if metric == nil || metric.Total == nil {
		return 0
	}
	return *metric.Total
}

func monitorSourceStatus(statuses map[unifiedresources.DataSource]unifiedresources.SourceStatus, source unifiedresources.DataSource) string {
	if statuses == nil {
		return ""
	}
	status, ok := statuses[source]
	if !ok {
		return ""
	}
	return status.Status
}

func monitorHasSource(sources []unifiedresources.DataSource, source unifiedresources.DataSource) bool {
	for _, candidate := range sources {
		if candidate == source {
			return true
		}
	}
	return false
}

func monitorSourceKeys(sources []unifiedresources.DataSource) []string {
	return monitorSourceKeysWithArena(sources, nil)
}

func monitorSourceKeysWithArena(sources []unifiedresources.DataSource, feArena *broadcastFrontendArena) []string {
	if len(sources) == 0 {
		return nil
	}
	if len(sources) == 1 {
		key := strings.TrimSpace(string(sources[0]))
		if key == "" {
			return emptyBroadcastStringSlice
		}
		var one [1]string
		one[0] = key
		return feArena.allocStringSlice(one[:])
	}
	if len(sources) <= 4 {
		var small [4]string
		n := 0
		for _, source := range sources {
			key := strings.TrimSpace(string(source))
			if key == "" {
				continue
			}
			dup := false
			for _, prev := range small[:n] {
				if prev == key {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			small[n] = key
			n++
		}
		return feArena.allocStringSlice(small[:n])
	}
	keys := make([]string, 0, len(sources))
	seen := make(map[string]struct{}, len(sources))
	for _, source := range sources {
		key := strings.TrimSpace(string(source))
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	return feArena.allocStringSlice(keys)
}

func monitorSourceType(sources []unifiedresources.DataSource) string {
	if len(sources) > 1 {
		return "hybrid"
	}
	if len(sources) == 1 {
		switch sources[0] {
		case unifiedresources.SourceAgent, unifiedresources.SourceDocker, unifiedresources.SourceK8s:
			return "agent"
		default:
			return "api"
		}
	}
	return "api"
}

func monitorStringValue(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func monitorLastSeenUnix(value time.Time) int64 {
	// Zero means the resource has never actually been sighted (synthesized
	// offline placeholders). Report 0 so the frontend renders "never" instead
	// of fabricating a fresh sighting.
	if value.IsZero() {
		return 0
	}
	return value.UnixMilli()
}

// pollStorageBackupsWithNodes polls backups using a provided nodes list to avoid duplicate GetNodes calls
// Stop gracefully stops the monitor
// guestMetadataDrainTimeout bounds how long Stop waits for queued guest
// metadata writes. It matches tenantMonitorShutdownTimeout so a wedged store
// cannot hold up tenant teardown indefinitely.
const guestMetadataDrainTimeout = 2 * time.Second

func (m *Monitor) Stop() {
	if err := m.stop(); err != nil {
		log.Error().Err(err).Msg("monitor stopped with incomplete guest metadata or host continuity persistence; data directory must be retained")
	}
}

func (m *Monitor) stop() error {
	m.retired.Store(true)
	log.Info().Msg("stopping monitor")

	// Also cover monitors stopped before Start. Refuse new replay admissions,
	// finish the current occurrence, and checkpoint before closing any stores.
	m.stopAlertProjectionCatchUp()

	// A trailing agent-report or broadcast read refresh must not run against stores closed below.
	m.stopAgentReportRefresh()
	m.stopReadRefresh()

	if m.deadMan != nil {
		m.deadMan.stop(time.Now().UTC(), m.alertManager)
	}

	// Stop the alert manager to save history
	if m.alertManager != nil {
		m.alertManager.Stop()
	}

	// Alert Stop has drained its callbacks, so no producer can still be
	// scheduled behind this boundary. Finish the monitor's asynchronous sends
	// while notification admission/storage are still open, then stop delivery.
	m.notificationProducers.stop()

	// Stop notification manager
	if m.notificationMgr != nil {
		m.notificationMgr.Stop()
	}

	// Drain background guest-metadata writes before the data directory can be
	// torn down. Without this a queued write lands after shutdown and leaves a
	// stray guest_metadata.json.tmp behind.
	drainErr := m.guestMetadataStore.Close(guestMetadataDrainTimeout)

	// Write deferred host report liveness so a restart or upgrade resumes from
	// the exact report watermark, and stop deferring before the directory can
	// be torn down. A failed flush is a failed stop, like a failed guest
	// metadata drain: discarding this store would lose the newest watermark
	// and let the replacement accept a replay of an accepted report.
	continuityErr := m.hostContinuityStore.Close()
	if continuityErr != nil {
		log.Error().Err(continuityErr).Msg("failed to flush host continuity state")
	}

	// Close persistent metrics store (flushes buffered data)
	if m.metricsStore != nil {
		if err := m.metricsStore.Close(); err != nil {
			log.Error().Err(err).Msg("failed to close metrics store")
		} else {
			log.Info().Msg("metrics store closed successfully")
		}
	}

	if err := stderrors.Join(drainErr, continuityErr); err != nil {
		return err
	}
	log.Info().Msg("monitor stopped")
	return nil
}

// recordAuthFailure records an authentication failure for a node
