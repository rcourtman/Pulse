package models

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rcourtman/pulse-go-rewrite/pkg/agents/filesystem"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/diskinventory"
)

// State represents the current state of all monitored resources
type State struct {
	mu                           sync.RWMutex
	Nodes                        []Node                     `json:"nodes"`
	VMs                          []VM                       `json:"vms"`
	Containers                   []Container                `json:"containers"`
	DockerHosts                  []DockerHost               `json:"dockerHosts"`
	RemovedDockerHosts           []RemovedDockerHost        `json:"removedDockerHosts"`
	KubernetesClusters           []KubernetesCluster        `json:"kubernetesClusters"`
	RemovedKubernetesClusters    []RemovedKubernetesCluster `json:"removedKubernetesClusters"`
	Hosts                        []Host                     `json:"hosts"`
	RemovedHostAgents            []RemovedHostAgent         `json:"removedHostAgents"`
	Storage                      []Storage                  `json:"storage"`
	CephClusters                 []CephCluster              `json:"cephClusters"`
	PhysicalDisks                []PhysicalDisk             `json:"physicalDisks"`
	PBSInstances                 []PBSInstance              `json:"pbs"`
	PMGInstances                 []PMGInstance              `json:"pmg"`
	PBSBackups                   []PBSBackup                `json:"pbsBackups"`
	PMGBackups                   []PMGBackup                `json:"pmgBackups"`
	Backups                      Backups                    `json:"backups"`
	ReplicationJobs              []ReplicationJob           `json:"replicationJobs"`
	Metrics                      []Metric                   `json:"metrics"`
	PVEBackups                   PVEBackups                 `json:"pveBackups"`
	Performance                  Performance                `json:"performance"`
	ConnectionHealth             map[string]bool            `json:"connectionHealth"`
	Stats                        Stats                      `json:"stats"`
	ActiveAlerts                 []Alert                    `json:"activeAlerts"`
	RecentlyResolved             []ResolvedAlert            `json:"recentlyResolved"`
	LastUpdate                   time.Time                  `json:"lastUpdate"`
	TemperatureMonitoringEnabled bool                       `json:"temperatureMonitoringEnabled"`
	PVETagColors                 map[string]string          `json:"pveTagColors,omitempty"`
	PVETagStyles                 map[string]PVETagStyle     `json:"pveTagStyles,omitempty"`

	// pbsGuestConfirmations records, per PVE connection, the (storage, type,
	// vmid, time) tuples that connection's own pbs-type storage listings
	// reported. When direct PBS polling is authoritative the raw storage
	// contents are not kept as StorageBackups, but which storage view listed
	// a snapshot is corroborating evidence for attributing a PBS snapshot
	// whose VMID exists on several clusters (#1639). A listing proves the
	// connection can see the snapshot, not that it authored it, so the
	// storage name is retained and views that overlap another connection's
	// are discarded as decisive evidence. Internal evidence only: never
	// serialized and never part of snapshots.
	pbsGuestConfirmations map[string]map[PBSGuestConfirmation]struct{}

	// nodeAgentSplits holds back node<->agent links the operator split
	// (SetNodeAgentSplitDecider); nil holds none back.
	nodeAgentSplits  NodeAgentSplitDecider
	frontendRevision atomic.Uint64
}

// FrontendRevision returns a monotonic counter bumped for state mutations that
// do not advance LastUpdate (such as alerts, connection health, and split intent).
func (s *State) FrontendRevision() uint64 {
	if s == nil {
		return 0
	}
	return s.frontendRevision.Load()
}

// NodeAgentSplitDecider reports whether the operator split a Proxmox node
// from a host agent's machine (unlink or report-merge in the resources API,
// recorded in the resource store and decided by
// unifiedresources.MonitorAdapter). State holds such a link back on both
// sides, so nothing that reads a node's linked agent or an agent's linked
// node treats the pair as one machine: the agent's SMART inventory as the
// node's disk fallback, its disk-exclude patterns on the node, guest
// discovery, agent deployment, service discovery and the node and agent's
// alert correlation.
// State calls it with its lock held, so it must not call State.
type NodeAgentSplitDecider interface {
	ProxmoxNodeAgentSplit(node Node, host Host) bool
}

// SetNodeAgentSplitDecider installs the operator's split decisions and
// holds back the links they split now; every later link write reads them
// too. A held-back link returns when monitoring next infers it after the
// decider stops splitting the pair. A manual link (the agents API's node
// link) split afterwards ends on the agent's next report that finds the
// split confirmed in the resource store, which records the agent's link as
// automatic again.
func (s *State) SetNodeAgentSplitDecider(d NodeAgentSplitDecider) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nodeAgentSplits = d
	holdBackSplitNodeLinks(d, s.Hosts, s.Nodes)
	s.frontendRevision.Add(1)
}

// NodeAgentLinkSplit reports whether the operator split the node with
// nodeID from host's agent, so a link between them is held back.
func (s *State) NodeAgentLinkSplit(nodeID string, host Host) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return nodeAgentLinkSplitLocked(s.nodeAgentSplits, s.Nodes, nodeID, host)
}

func nodeAgentLinkSplitLocked(d NodeAgentSplitDecider, nodes []Node, nodeID string, host Host) bool {
	nodeID = strings.TrimSpace(nodeID)
	if d == nil || nodeID == "" || strings.TrimSpace(host.ID) == "" {
		return false
	}
	for i := range nodes {
		if nodes[i].ID == nodeID {
			return d.ProxmoxNodeAgentSplit(nodes[i], host)
		}
	}
	return false
}

// holdBackSplitNodeLinks clears both sides of every node<->agent link the
// operator split.
func holdBackSplitNodeLinks(d NodeAgentSplitDecider, hosts []Host, nodes []Node) {
	if d == nil {
		return
	}
	hostByID := make(map[string]Host, len(hosts))
	for _, host := range hosts {
		hostByID[host.ID] = host
	}
	for i := range nodes {
		holdBackSplitNodeLink(d, &nodes[i], hostByID)
	}
	for i := range hosts {
		if nodeAgentLinkSplitLocked(d, nodes, hosts[i].LinkedNodeID, hosts[i]) {
			hosts[i].LinkedNodeID = ""
		}
	}
}

// holdBackSplitNodeLink clears node's linked agent if the operator split
// the node from it.
func holdBackSplitNodeLink(d NodeAgentSplitDecider, node *Node, hostByID map[string]Host) {
	if d == nil || node.LinkedAgentID == "" {
		return
	}
	if host, ok := hostByID[node.LinkedAgentID]; ok && d.ProxmoxNodeAgentSplit(*node, host) {
		node.LinkedAgentID = ""
	}
}

// PBSGuestConfirmation identifies one PBS snapshot as seen through a PVE
// connection's own pbs-type storage content listing. Storage is the PVE
// storage the listing came from, BackupType uses PBS nomenclature ("vm" or
// "ct") and Time is the snapshot's backup time in unix seconds, which
// matches PBSBackup.BackupTime exactly because both derive from the snapshot
// identifier.
type PBSGuestConfirmation struct {
	Storage    string
	BackupType string
	VMID       int
	Time       int64
}

// PVETagStyle is the frontend-facing Proxmox tag style for one PVE instance.
type PVETagStyle struct {
	Colors        map[string]string `json:"colors"`
	CaseSensitive bool              `json:"caseSensitive"`
}

var (
	// ErrHostAgentNotFound indicates a requested host agent ID does not exist in state.
	ErrHostAgentNotFound = errors.New("host agent not found")
	// ErrNodeNotFound indicates a requested node ID does not exist in state.
	ErrNodeNotFound = errors.New("node not found")
)

// Alert represents an active alert (simplified for State)
type Alert struct {
	ID              string `json:"id"`
	Type            string `json:"type"`
	Level           string `json:"level"`
	ResourceID      string `json:"resourceId"`
	ResourceName    string `json:"resourceName"`
	Node            string `json:"node"`
	NodeDisplayName string `json:"nodeDisplayName,omitempty"`
	Instance        string `json:"instance"`
	Message         string `json:"message"`
	// Summary is Message without its subject, for rows that already name the
	// resource; empty when the message has no separate subject.
	Summary      string     `json:"summary,omitempty"`
	Value        float64    `json:"value"`
	Threshold    float64    `json:"threshold"`
	StartTime    time.Time  `json:"startTime"`
	LastSeen     *time.Time `json:"lastSeen,omitempty"`
	Acknowledged bool       `json:"acknowledged"`
	AckTime      *time.Time `json:"ackTime,omitempty"`
	AckUser      string     `json:"ackUser,omitempty"`
	// MetricStatus is the live evaluation behind an open threshold alert.
	MetricStatus *MetricAlertStatus `json:"metricStatus,omitempty"`
	// Metadata carries alert-engine annotations (notably resourceType) so the
	// frontend can classify an alert without re-deriving resource identity.
	Metadata map[string]interface{} `json:"metadata,omitempty"`
	// Resolution is set only on a resolved alert whose close was not a
	// recovery, so readers never report its resource as healthy.
	Resolution *AlertResolution `json:"resolution,omitempty"`
}

// AlertResolution is the state projection of the alert engine's
// AlertResolution: why an alert closed without its condition clearing.
type AlertResolution struct {
	Reason              string `json:"reason"`
	SuccessorResourceID string `json:"successorResourceId,omitempty"`
	SuccessorName       string `json:"successorName,omitempty"`
	// Summary is the alert engine's one-line account, such as "Alert moved
	// to pve1 (Host Agent). This is not a recovery: ...".
	Summary string `json:"summary,omitempty"`
}

// ResolvedAlert represents a recently resolved alert
type ResolvedAlert struct {
	Alert
	ResolvedTime time.Time `json:"resolvedTime"`
}

// Metric alert phases. A threshold alert stays open after its reading drops
// below the trigger: it holds until the reading reaches the recovery level,
// then must stay there for the recovery delay before it clears.
const (
	MetricAlertPhaseBreaching  = "breaching"
	MetricAlertPhaseLatched    = "latched"
	MetricAlertPhaseRecovering = "recovering"
)

// MetricAlertStatus describes the reading Pulse is evaluating now for an open
// threshold alert and why the alert is still open. The alert's Value, Message
// and LastSeen keep describing the last reading that met the trigger, which
// can be minutes or days old while the alert holds, so surfaces lead with
// this instead. It is volatile: rebuilt on every evaluation, never persisted.
type MetricAlertStatus struct {
	Phase string `json:"phase"`
	// Value is the value compared with the rule. For a rolling-average rule
	// that is the average; RawValue then carries the latest sample.
	Value                   float64   `json:"value"`
	RawValue                *float64  `json:"rawValue,omitempty"`
	EvaluationWindowSeconds int       `json:"evaluationWindowSeconds,omitempty"`
	Unit                    string    `json:"unit,omitempty"`
	ObservedAt              time.Time `json:"observedAt"`
	// Trigger opens the alert at or above this value; Recovery is the level
	// the value must be at or below for RecoveryDelaySeconds to clear it.
	Trigger              float64 `json:"trigger"`
	Recovery             float64 `json:"recovery"`
	RecoveryDelaySeconds int     `json:"recoveryDelaySeconds,omitempty"`
	// Recovery progress, present only in the recovering phase.
	RecoveryStartedAt      *time.Time `json:"recoveryStartedAt,omitempty"`
	RecoveryElapsedSeconds int        `json:"recoveryElapsedSeconds,omitempty"`
	// LastBreachAt dates the alert's Value: the latest evaluated reading that
	// met the trigger, not the newer observation of a hold or recovery run.
	// State/websocket alerts omit LastSeen; zero means the date is unknown.
	LastBreachAt time.Time `json:"lastBreachAt,omitzero"`
}

// Clone returns a deep copy.
func (s *MetricAlertStatus) Clone() *MetricAlertStatus {
	if s == nil {
		return nil
	}
	clone := *s
	if s.RawValue != nil {
		raw := *s.RawValue
		clone.RawValue = &raw
	}
	if s.RecoveryStartedAt != nil {
		startedAt := *s.RecoveryStartedAt
		clone.RecoveryStartedAt = &startedAt
	}
	return &clone
}

// Node represents a Proxmox VE node
type Node struct {
	ID                           string                 `json:"id"`
	NodeIdentity                 string                 `json:"nodeIdentity,omitempty"`
	Name                         string                 `json:"name"`
	NativeNameAliases            []string               `json:"nativeNameAliases,omitempty"`
	DisplayName                  string                 `json:"displayName,omitempty"`
	Instance                     string                 `json:"instance"`
	Host                         string                 `json:"host"`     // Full host URL from config
	GuestURL                     string                 `json:"guestURL"` // Optional guest-accessible URL (for navigation)
	Status                       string                 `json:"status"`
	Type                         string                 `json:"type"`
	CPU                          float64                `json:"cpu"`
	CPUUnavailable               bool                   `json:"cpuUnavailable,omitempty"` // Proxmox gave no CPU reading; CPU is not a measured zero
	Memory                       Memory                 `json:"memory"`
	Disk                         Disk                   `json:"disk"`
	Uptime                       int64                  `json:"uptime"`
	LoadAverage                  []float64              `json:"loadAverage"`
	KernelVersion                string                 `json:"kernelVersion"`
	PVEVersion                   string                 `json:"pveVersion"`
	CPUInfo                      CPUInfo                `json:"cpuInfo"`
	NetworkInterfaces            []HostNetworkInterface `json:"networkInterfaces,omitempty"`
	Temperature                  *Temperature           `json:"temperature,omitempty"`                  // CPU/NVMe temperatures
	TemperatureMonitoringEnabled *bool                  `json:"temperatureMonitoringEnabled,omitempty"` // Per-node temperature monitoring override
	LastSeen                     time.Time              `json:"lastSeen"`
	ConnectionHealth             string                 `json:"connectionHealth"`
	IsClusterMember              bool                   `json:"isClusterMember"` // True if part of a cluster
	ClusterName                  string                 `json:"clusterName"`     // Name of cluster (empty if standalone)
	ClusterID                    string                 `json:"clusterId,omitempty"`
	HAMaintenance                bool                   `json:"haMaintenance,omitempty"`
	HAState                      string                 `json:"haState,omitempty"`
	ProviderScopedIdentity       bool                   `json:"providerScopedIdentity,omitempty"`
	// TLSFingerprint is the TOFU-captured TLS certificate fingerprint recorded
	// in configuration for this node's API endpoint, when known. It is machine
	// identity evidence for state aggregation only, never a polling or trust
	// setting, and is not published to clients.
	TLSFingerprint string `json:"-"`

	// Package updates - polled less frequently (every 30 mins)
	PendingUpdates          int       `json:"pendingUpdates"`                    // Number of pending apt updates
	PendingUpdatesCheckedAt time.Time `json:"pendingUpdatesCheckedAt,omitempty"` // When updates were last successfully checked
	PendingUpdatesStatus    string    `json:"pendingUpdatesStatus,omitempty"`    // checked, stale, unavailable, or not_checked
	PendingUpdatesReason    string    `json:"pendingUpdatesReason,omitempty"`    // Fixed diagnostic category; never a raw provider error

	// Linking: When a host agent is running on this PVE node, link them together
	LinkedAgentID string `json:"linkedAgentId,omitempty"` // ID of the host agent running on this node
}

func (n Node) NormalizeCollections() Node {
	if n.LoadAverage == nil {
		n.LoadAverage = []float64{}
	}
	if n.NetworkInterfaces == nil {
		n.NetworkInterfaces = []HostNetworkInterface{}
	}
	for i := range n.NetworkInterfaces {
		n.NetworkInterfaces[i] = n.NetworkInterfaces[i].NormalizeCollections()
	}
	if n.Temperature != nil {
		temp := n.Temperature.NormalizeCollections()
		n.Temperature = &temp
	}
	return n
}

// VM represents a virtual machine
type VM struct {
	ID                 string                  `json:"id"`
	VMID               int                     `json:"vmid"`
	GuestUID           string                  `json:"guestUid,omitempty"`
	GuestRTime         int64                   `json:"guestRTime,omitempty"`
	Name               string                  `json:"name"`
	Node               string                  `json:"node"`
	Pool               string                  `json:"pool,omitempty"`
	Instance           string                  `json:"instance"`
	Status             string                  `json:"status"`
	Type               string                  `json:"type"`
	CPU                float64                 `json:"cpu"`
	CPUs               int                     `json:"cpus"`
	Memory             Memory                  `json:"memory"`
	Disk               Disk                    `json:"disk"`
	Disks              []Disk                  `json:"disks,omitempty"`
	DiskStatusReason   string                  `json:"diskStatusReason,omitempty"` // Why disk stats are unavailable
	DiskObservation    GuestDiskObservation    `json:"-"`                          // Source-owned carry-forward evidence, not the latest poll time.
	GuestAgentEvidence GuestAgentEvidence      `json:"-"`                          // Original eligibility evidence, independent of retained identity.
	GuestAgentStatus   string                  `json:"guestAgentStatus,omitempty"` // QEMU guest-agent runtime status
	GuestAgentExpected bool                    `json:"guestAgentExpected,omitempty"`
	IPAddresses        []string                `json:"ipAddresses,omitempty"`
	OSName             string                  `json:"osName,omitempty"`
	OSVersion          string                  `json:"osVersion,omitempty"`
	AgentVersion       string                  `json:"agentVersion,omitempty"`
	NetworkInterfaces  []GuestNetworkInterface `json:"networkInterfaces,omitempty"`
	Accelerators       []string                `json:"accelerators,omitempty"` // Hardware accelerators passed through via Proxmox guest config (e.g. GPU, TPU, PCIe)
	DiskVolumes        []string                `json:"-"`                      // Volumes behind the virtual disks in the guest config (e.g. local-zfs:vm-100-disk-0)
	NetworkIn          int64                   `json:"networkIn"`
	NetworkOut         int64                   `json:"networkOut"`
	DiskRead           int64                   `json:"diskRead"`
	DiskWrite          int64                   `json:"diskWrite"`
	IORateValidity     IORateValidity          `json:"-"`
	// DiskIOAgentObservedAt is set only while DiskRead and DiskWrite are the
	// linked in-guest agent's rates, to when that agent reported them.
	DiskIOAgentObservedAt time.Time `json:"-"`
	Uptime                int64     `json:"uptime"`
	Template              bool      `json:"template"`
	OnBoot                *bool     `json:"onBoot,omitempty"`
	LastBackup            time.Time `json:"lastBackup,omitempty"`
	// BackupInProgress reports that a backup of this guest is running right
	// now (a live vzdump task, or an in-flight PBS snapshot). LastBackup
	// still points at the most recent COMPLETED backup while this is set.
	BackupInProgress bool      `json:"backupInProgress,omitempty"`
	Tags             []string  `json:"tags,omitempty"`
	Lock             string    `json:"lock,omitempty"`
	LastSeen         time.Time `json:"lastSeen"`
}

func (v VM) NormalizeCollections() VM {
	if v.Disks == nil {
		v.Disks = []Disk{}
	}
	if v.IPAddresses == nil {
		v.IPAddresses = []string{}
	}
	if v.NetworkInterfaces == nil {
		v.NetworkInterfaces = []GuestNetworkInterface{}
	}
	for i := range v.NetworkInterfaces {
		v.NetworkInterfaces[i] = v.NetworkInterfaces[i].NormalizeCollections()
	}
	if v.Tags == nil {
		v.Tags = []string{}
	}
	return v
}

// Container represents an LXC container
type Container struct {
	ID             string         `json:"id"`
	VMID           int            `json:"vmid"`
	GuestUID       string         `json:"guestUid,omitempty"`
	GuestRTime     int64          `json:"guestRTime,omitempty"`
	Name           string         `json:"name"`
	Node           string         `json:"node"`
	Pool           string         `json:"pool,omitempty"`
	Instance       string         `json:"instance"`
	Status         string         `json:"status"`
	Type           string         `json:"type"`
	CPU            float64        `json:"cpu"`
	CPUs           int            `json:"cpus"`
	Memory         Memory         `json:"memory"`
	Disk           Disk           `json:"disk"`
	Disks          []Disk         `json:"disks,omitempty"`
	NetworkIn      int64          `json:"networkIn"`
	NetworkOut     int64          `json:"networkOut"`
	DiskRead       int64          `json:"diskRead"`
	DiskWrite      int64          `json:"diskWrite"`
	IORateValidity IORateValidity `json:"-"`
	Uptime         int64          `json:"uptime"`
	Template       bool           `json:"template"`
	OnBoot         *bool          `json:"onBoot,omitempty"`
	LastBackup     time.Time      `json:"lastBackup,omitempty"`
	// BackupInProgress reports that a backup of this guest is running right
	// now (a live vzdump task, or an in-flight PBS snapshot). LastBackup
	// still points at the most recent COMPLETED backup while this is set.
	BackupInProgress  bool                    `json:"backupInProgress,omitempty"`
	Tags              []string                `json:"tags,omitempty"`
	Lock              string                  `json:"lock,omitempty"`
	LastSeen          time.Time               `json:"lastSeen"`
	IPAddresses       []string                `json:"ipAddresses,omitempty"`
	NetworkInterfaces []GuestNetworkInterface `json:"networkInterfaces,omitempty"`
	Accelerators      []string                `json:"accelerators,omitempty"` // Hardware accelerators passed through via Proxmox LXC config (e.g. iGPU, GPU, TPU, NPU)
	OSName            string                  `json:"osName,omitempty"`
	// OCI container support (Proxmox VE 9.1+)
	IsOCI      bool   `json:"isOci,omitempty"`      // True if this is an OCI container
	OSTemplate string `json:"osTemplate,omitempty"` // Template or OCI image used (e.g., "docker:alpine:latest")

	// Docker detection - automatically detected by checking for Docker socket inside the container
	HasDocker       bool      `json:"hasDocker,omitempty"`       // True if Docker is installed inside this LXC
	DockerCheckedAt time.Time `json:"dockerCheckedAt,omitempty"` // When Docker presence was last checked

	// PackageUpdates is what the agent on the container's Proxmox node found
	// inside it, and PackageUpdateAgentID that agent.
	PackageUpdates       *HostPackageUpdateStatus `json:"-"`
	PackageUpdateAgentID string                   `json:"-"`
}

func (c Container) NormalizeCollections() Container {
	if c.Disks == nil {
		c.Disks = []Disk{}
	}
	if c.IPAddresses == nil {
		c.IPAddresses = []string{}
	}
	if c.NetworkInterfaces == nil {
		c.NetworkInterfaces = []GuestNetworkInterface{}
	}
	for i := range c.NetworkInterfaces {
		c.NetworkInterfaces[i] = c.NetworkInterfaces[i].NormalizeCollections()
	}
	if c.Tags == nil {
		c.Tags = []string{}
	}
	return c
}

// Host represents a generic infrastructure host reporting via external agents.
type Host struct {
	ID                      string                  `json:"id"`
	Hostname                string                  `json:"hostname"`
	DisplayName             string                  `json:"displayName,omitempty"`
	Platform                string                  `json:"platform,omitempty"`
	OSName                  string                  `json:"osName,omitempty"`
	OSVersion               string                  `json:"osVersion,omitempty"`
	KernelVersion           string                  `json:"kernelVersion,omitempty"`
	Architecture            string                  `json:"architecture,omitempty"`
	CPUCount                int                     `json:"cpuCount,omitempty"`
	CPUUsage                float64                 `json:"cpuUsage,omitempty"`
	Memory                  Memory                  `json:"memory"`
	LoadAverage             []float64               `json:"loadAverage,omitempty"`
	Disks                   []Disk                  `json:"disks,omitempty"`
	ZFSPools                []HostZFSPool           `json:"zfsPools,omitempty"`
	DiskIO                  []DiskIO                `json:"diskIO,omitempty"`
	NetworkInterfaces       []HostNetworkInterface  `json:"networkInterfaces,omitempty"`
	Sensors                 HostSensorSummary       `json:"sensors,omitempty"`
	DefaultGateways         []HostDefaultGateway    `json:"defaultGateways,omitempty"` // IPv4 default routes the host agent read from the host; nil when not reported
	DNSServers              []string                `json:"dnsServers,omitempty"`      // Resolver addresses the host is configured with; nil when not reported
	ActivePeers             []HostNetworkPeer       `json:"activePeers,omitempty"`     // Established internal TCP peers read passively from the kernel socket table; nil when not reported
	RAID                    []HostRAIDArray         `json:"raid,omitempty"`
	Unraid                  *HostUnraidStorage      `json:"unraid,omitempty"`
	Ceph                    *HostCephCluster        `json:"ceph,omitempty"`
	Libvirt                 *HostLibvirtInventory   `json:"libvirt,omitempty"`
	XCPNG                   *HostXCPNGInventory     `json:"xcpng,omitempty"`
	Status                  string                  `json:"status"`
	UptimeSeconds           int64                   `json:"uptimeSeconds,omitempty"`
	IntervalSeconds         int                     `json:"intervalSeconds,omitempty"`
	LastSeen                time.Time               `json:"lastSeen"`
	AgentVersion            string                  `json:"agentVersion,omitempty"`
	MachineID               string                  `json:"machineId,omitempty"`
	CommandsEnabled         bool                    `json:"commandsEnabled,omitempty"` // Whether AI command execution is enabled
	OperationReceiptVersion int                     `json:"-"`
	ReportIP                string                  `json:"reportIp,omitempty"` // User-specified IP for multi-NIC systems
	TokenID                 string                  `json:"tokenId,omitempty"`
	TokenHash               string                  `json:"-"`
	TokenName               string                  `json:"tokenName,omitempty"`
	TokenHint               string                  `json:"tokenHint,omitempty"`
	TokenLastUsedAt         *time.Time              `json:"tokenLastUsedAt,omitempty"`
	Tags                    []string                `json:"tags,omitempty"`
	DiskExclude             []string                `json:"diskExclude,omitempty"` // Agent's --disk-exclude patterns
	AppliedConfig           *AgentConfigFingerprint `json:"appliedConfig,omitempty"`
	AgentUpdate             *AgentUpdateStatus      `json:"agentUpdate,omitempty"`
	AgentModules            []AgentModuleStatus     `json:"agentModules,omitempty"`
	AgentPrivilege          *AgentPrivilegeStatus   `json:"agentPrivilege,omitempty"`
	// IntegrationSource names the platform integration ("vmware", "truenas", ...)
	// that supplies this host's telemetry when no Pulse Agent reports for it.
	// Empty means Pulse-Agent-backed. Only unified-fabric snapshots populate it;
	// hosts built from agent reports leave it empty by construction.
	IntegrationSource string                    `json:"integrationSource,omitempty"`
	APTCheckState     string                    `json:"aptCheckState,omitempty"`
	PackageUpdates    *HostPackageUpdateStatus  `json:"packageUpdates,omitempty"`
	StorageCleanup    *HostStorageCleanupStatus `json:"storageCleanup,omitempty"`
	IsLegacy          bool                      `json:"isLegacy,omitempty"`
	// IdentityConflict is set while multiple distinct machines appear to be
	// reporting under this host's identity (e.g. template-cloned machines
	// sharing the same /etc/machine-id). Nil when no conflict is active.
	IdentityConflict *HostIdentityConflict `json:"identityConflict,omitempty"`

	// Computed I/O rates (bytes/sec), populated from cumulative counters by rate tracker
	NetInRate     float64 `json:"netInRate,omitempty"`
	NetOutRate    float64 `json:"netOutRate,omitempty"`
	DiskReadRate  float64 `json:"diskReadRate,omitempty"`
	DiskWriteRate float64 `json:"diskWriteRate,omitempty"`
	// DiskIORatesKnown separates a measured zero from rates this report could
	// not establish: no reported disks, or no earlier sample to compare with.
	DiskIORatesKnown bool `json:"-"`

	// Linking: When this host agent is running on a known PVE node/VM/container
	NodeLinkSource    string `json:"-"`                           // manual, unlinked, automatic; empty means legacy/unknown
	LinkedNodeID      string `json:"linkedNodeId,omitempty"`      // ID of the PVE node this agent is running on
	LinkedVMID        string `json:"linkedVmId,omitempty"`        // ID of the VM this agent is running inside
	LinkedContainerID string `json:"linkedContainerId,omitempty"` // ID of the container this agent is running inside

	// RAIDInventoryComplete records that this report's RAID list is the
	// agent's complete md inventory, so alerting may treat a missing array as
	// retired. It describes one report, so it is not persisted or served.
	RAIDInventoryComplete bool `json:"-"`

	// SharesMachineID marks a record Pulse keeps under an ID of its own
	// because another machine reports the same machine ID, as machines cloned
	// from one image do. The machine ID names the other record.
	SharesMachineID bool `json:"-"`

	// AgentReportedID is the ID the agent presented in its last accepted
	// report. Its Docker module may still use it after enrollment. Only ID
	// identifies this host for commands, credentials and removal.
	AgentReportedID string `json:"-"`

	// UnraidUnavailable records that this report's Unraid section is missing
	// because the agent could not read it. Not persisted or served.
	UnraidUnavailable bool `json:"-"`

	// NetworkDisks names the network-attached drives this report's agent left
	// out of SMART collection. Not persisted or served.
	NetworkDisks []string `json:"-"`
}

// HostPackageUpdateStatus is the server-side normalized package posture
// reported by a Unified Agent.
type HostPackageUpdateStatus struct {
	Supported          bool                          `json:"supported"`
	Manager            string                        `json:"manager,omitempty"`
	InventoryHash      string                        `json:"inventoryHash,omitempty"`
	PendingCount       int                           `json:"pendingCount"`
	Packages           []HostPackageUpdate           `json:"packages,omitempty"`
	APTRefreshMarkerAt time.Time                     `json:"aptRefreshMarkerAt,omitzero"`
	APTMetadataIssue   string                        `json:"aptMetadataIssue,omitempty"`
	APTInspectionIssue agentshost.APTInspectionIssue `json:"aptInspectionIssue,omitzero"`
	KernelInventory    *agentshost.KernelInventory   `json:"kernelInventory,omitzero"`
	CheckedAt          time.Time                     `json:"checkedAt,omitempty"`
	ObservedAt         time.Time                     `json:"observedAt,omitempty"`
	RebootRequired     bool                          `json:"rebootRequired,omitempty"`
	// StaleLists is set when nothing is waiting, but only because the package
	// lists were never fetched or are over a month old.
	StaleLists bool `json:"staleLists,omitempty"`
	// NeedsRepair is set when the package manager reports a package that is only
	// partly installed. What is waiting doesn't show that.
	NeedsRepair bool `json:"needsRepair,omitempty"`
	// KeptBackCount is how many more updates exist that a plain upgrade leaves
	// out: pinned, still being phased in, or in need of a new package.
	KeptBackCount int `json:"keptBackCount,omitempty"`
	// OSName and OSVersion identify the system inside an LXC container, which
	// Proxmox itself can't tell. A machine reports its own separately.
	OSName    string `json:"osName,omitempty"`
	OSVersion string `json:"osVersion,omitempty"`
	Error     string `json:"error,omitempty"`
}

type HostPackageUpdate struct {
	Name             string `json:"name"`
	InstalledVersion string `json:"installedVersion,omitempty"`
	AvailableVersion string `json:"availableVersion,omitempty"`
	Security         bool   `json:"security,omitempty"`
}

type HostStorageCleanupStatus struct {
	Supported        bool      `json:"supported"`
	Provider         string    `json:"provider,omitempty"`
	Fingerprint      string    `json:"fingerprint,omitempty"`
	ReclaimableBytes int64     `json:"reclaimableBytes"`
	CheckedAt        time.Time `json:"checkedAt,omitempty"`
	ObservedAt       time.Time `json:"observedAt,omitempty"`
	Error            string    `json:"error,omitempty"`
}

type AgentConfigFingerprint struct {
	Version string `json:"version"`
	Hash    string `json:"hash"`
}

type AgentUpdateStatus struct {
	State            string     `json:"state"`
	AutoUpdate       bool       `json:"autoUpdate"`
	UpdatedFrom      string     `json:"updatedFrom,omitempty"`
	AvailableVersion string     `json:"availableVersion,omitempty"`
	LastCheckedAt    *time.Time `json:"lastCheckedAt,omitempty"`
	LastAttemptAt    *time.Time `json:"lastAttemptAt,omitempty"`
	LastSuccessAt    *time.Time `json:"lastSuccessAt,omitempty"`
	LastError        string     `json:"lastError,omitempty"`
}

type AgentModuleStatus struct {
	Name      string    `json:"name"`
	Enabled   bool      `json:"enabled"`
	State     string    `json:"state"`
	LastError string    `json:"lastError,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// AgentPrivilegeStatus is the agent-reported privilege profile: whether the
// service runs as root, the service account, and whether the scoped
// smartctl/pct privilege helpers of a least-privilege install are in effect.
// Informational only — a non-root agent is an intentional profile, not a
// health defect.
type AgentPrivilegeStatus struct {
	RunningAsRoot    bool   `json:"runningAsRoot"`
	ServiceUser      string `json:"serviceUser,omitempty"`
	CommandAuthority string `json:"commandAuthority,omitempty"`
	TypedHelper      bool   `json:"typedHelper,omitempty"`
	SmartctlHelper   bool   `json:"smartctlHelper,omitempty"`
	PctHelper        bool   `json:"pctHelper,omitempty"`
}

func (h Host) NormalizeCollections() Host {
	if h.LoadAverage == nil {
		h.LoadAverage = []float64{}
	}
	if h.Disks == nil {
		h.Disks = []Disk{}
	}
	if h.ZFSPools == nil {
		h.ZFSPools = []HostZFSPool{}
	}
	for i := range h.ZFSPools {
		h.ZFSPools[i] = h.ZFSPools[i].NormalizeCollections()
	}
	if h.DiskIO == nil {
		h.DiskIO = []DiskIO{}
	}
	if h.NetworkInterfaces == nil {
		h.NetworkInterfaces = []HostNetworkInterface{}
	}
	for i := range h.NetworkInterfaces {
		h.NetworkInterfaces[i] = h.NetworkInterfaces[i].NormalizeCollections()
	}
	h.Sensors = h.Sensors.NormalizeCollections()
	if h.RAID == nil {
		h.RAID = []HostRAIDArray{}
	}
	for i := range h.RAID {
		h.RAID[i] = h.RAID[i].NormalizeCollections()
	}
	if h.Unraid != nil {
		unraid := h.Unraid.NormalizeCollections()
		h.Unraid = &unraid
	}
	if h.Ceph != nil {
		ceph := h.Ceph.NormalizeCollections()
		h.Ceph = &ceph
	}
	if h.Libvirt != nil {
		libvirt := h.Libvirt.NormalizeCollections()
		h.Libvirt = &libvirt
	}
	if h.XCPNG != nil {
		xcpng := h.XCPNG.NormalizeCollections()
		h.XCPNG = &xcpng
	}
	if h.Tags == nil {
		h.Tags = []string{}
	}
	if h.DiskExclude == nil {
		h.DiskExclude = []string{}
	}
	if h.IdentityConflict != nil {
		conflict := h.IdentityConflict.NormalizeCollections()
		h.IdentityConflict = &conflict
	}
	return h
}

// HostLibvirtInventory is the normalized server-side view of a local
// read-only libvirt inventory reported by the Unified Agent.
type HostLibvirtInventory struct {
	Domains     []HostLibvirtDomain `json:"domains"`
	CollectedAt time.Time           `json:"collectedAt"`
}

func (i HostLibvirtInventory) NormalizeCollections() HostLibvirtInventory {
	if i.Domains == nil {
		i.Domains = []HostLibvirtDomain{}
	}
	return i
}

// HostLibvirtDomain carries both cumulative source counters and the
// server-derived point-in-time rates used by the unified VM resource.
type HostLibvirtDomain struct {
	ID                   string  `json:"id"`
	Name                 string  `json:"name"`
	State                string  `json:"state"`
	VCPUs                int     `json:"vcpus,omitempty"`
	CPUTimeNanoseconds   uint64  `json:"cpuTimeNanoseconds,omitempty"`
	CPUUsagePercent      float64 `json:"cpuUsagePercent,omitempty"`
	CPUUsageValid        bool    `json:"-"`
	MemoryCurrentBytes   int64   `json:"memoryCurrentBytes,omitempty"`
	MemoryMaximumBytes   int64   `json:"memoryMaximumBytes,omitempty"`
	MemoryAvailableBytes int64   `json:"memoryAvailableBytes,omitempty"`
	MemoryUsableBytes    int64   `json:"memoryUsableBytes,omitempty"`
	MemoryUnusedBytes    int64   `json:"memoryUnusedBytes,omitempty"`
	NetworkRXBytes       uint64  `json:"networkRxBytes,omitempty"`
	NetworkTXBytes       uint64  `json:"networkTxBytes,omitempty"`
	DiskReadBytes        uint64  `json:"diskReadBytes,omitempty"`
	DiskWriteBytes       uint64  `json:"diskWriteBytes,omitempty"`
	NetworkInRate        float64 `json:"networkInRate,omitempty"`
	NetworkOutRate       float64 `json:"networkOutRate,omitempty"`
	DiskReadRate         float64 `json:"diskReadRate,omitempty"`
	DiskWriteRate        float64 `json:"diskWriteRate,omitempty"`
	IORatesValid         bool    `json:"-"`
}

// MemoryUsage returns the domain's (used, total) bytes. Usage comes only from
// the guest's virtio-balloon statistics (balloon.available paired with
// balloon.usable or balloon.unused). Without them ok is false and total is the
// configured maximum: balloon.current is what the host allocated, which reads
// 100% on any running guest that is not ballooned down. Shutoff domains report
// zero used bytes against their configured maximum.
func (d HostLibvirtDomain) MemoryUsage() (used int64, total int64, ok bool) {
	if strings.EqualFold(strings.TrimSpace(d.State), "shutoff") {
		total = d.MemoryMaximumBytes
		if total <= 0 {
			total = d.MemoryCurrentBytes
		}
		if total <= 0 {
			return 0, 0, false
		}
		return 0, total, true
	}
	if d.MemoryAvailableBytes > 0 {
		if d.MemoryUsableBytes > 0 && d.MemoryUsableBytes <= d.MemoryAvailableBytes {
			return d.MemoryAvailableBytes - d.MemoryUsableBytes, d.MemoryAvailableBytes, true
		}
		if d.MemoryUnusedBytes > 0 && d.MemoryUnusedBytes <= d.MemoryAvailableBytes {
			return d.MemoryAvailableBytes - d.MemoryUnusedBytes, d.MemoryAvailableBytes, true
		}
	}
	if d.MemoryMaximumBytes > 0 {
		return 0, d.MemoryMaximumBytes, false
	}
	return 0, 0, false
}

// HostXCPNGInventory is the normalized server-side view of the XCP-ng pool
// visible to a Unified Agent running in an XCP-ng control domain.
type HostXCPNGInventory struct {
	PoolUUID      string        `json:"poolUuid"`
	PoolName      string        `json:"poolName,omitempty"`
	MasterUUID    string        `json:"masterUuid,omitempty"`
	LocalHostUUID string        `json:"localHostUuid,omitempty"`
	VMs           []HostXCPNGVM `json:"vms"`
	CollectedAt   time.Time     `json:"collectedAt"`
}

func (i HostXCPNGInventory) NormalizeCollections() HostXCPNGInventory {
	if i.VMs == nil {
		i.VMs = []HostXCPNGVM{}
	}
	return i
}

type HostXCPNGVM struct {
	UUID             string `json:"uuid"`
	Name             string `json:"name"`
	PowerState       string `json:"powerState"`
	VCPUs            int    `json:"vcpus,omitempty"`
	MemoryActual     int64  `json:"memoryActualBytes,omitempty"`
	MemoryStaticMax  int64  `json:"memoryStaticMaxBytes,omitempty"`
	ResidentHostUUID string `json:"residentHostUuid,omitempty"`
}

// HostIdentityConflict records evidence that reports from more than one
// physical machine are being folded into a single host agent record. The
// usual cause is template-deployed machines that still share the same
// /etc/machine-id, which the agent uses as its identity.
type HostIdentityConflict struct {
	Hostnames []string  `json:"hostnames"`
	ReportIPs []string  `json:"reportIps,omitempty"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`
}

func (c HostIdentityConflict) NormalizeCollections() HostIdentityConflict {
	if c.Hostnames == nil {
		c.Hostnames = []string{}
	}
	return c
}

// HostDefaultGateway is one default route a host agent read from the host's
// route table: the next hop and the interface the route leaves by.
type HostDefaultGateway struct {
	Address   string `json:"address"`
	Interface string `json:"interface,omitempty"`
}

// HostNetworkPeer describes one established internal TCP peer read passively
// from a host's kernel socket table.
type HostNetworkPeer struct {
	LocalIP    string `json:"localIp,omitempty"`
	LocalPort  uint16 `json:"localPort,omitempty"`
	RemoteIP   string `json:"remoteIp"`
	RemotePort uint16 `json:"remotePort,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
	Inbound    bool   `json:"inbound,omitempty"`
}

// HostNetworkInterface describes a host network adapter summary.
type HostNetworkInterface struct {
	Name      string   `json:"name"`
	MAC       string   `json:"mac,omitempty"`
	Addresses []string `json:"addresses"`
	RXBytes   uint64   `json:"rxBytes,omitempty"`
	TXBytes   uint64   `json:"txBytes,omitempty"`
	SpeedMbps *int64   `json:"speedMbps,omitempty"`
	// LinkUp is the agent's link state for a physical port; nil when the
	// source does not know (software interfaces, Proxmox-only rows).
	LinkUp *bool `json:"linkUp,omitempty"`
}

func (i HostNetworkInterface) NormalizeCollections() HostNetworkInterface {
	if i.Addresses == nil {
		i.Addresses = []string{}
	}
	return i
}

// HostSensorSummary captures optional per-host sensor readings.
type HostSensorSummary struct {
	TemperatureCelsius map[string]float64       `json:"temperatureCelsius,omitempty"`
	FanRPM             map[string]float64       `json:"fanRpm,omitempty"`
	PowerWatts         map[string]float64       `json:"powerWatts,omitempty"`
	Additional         map[string]float64       `json:"additional,omitempty"`
	Custom             []HostCustomSensorMetric `json:"custom,omitempty"`
	Native             []HostNativeSensor       `json:"native,omitempty"`
	GPU                []HostGPUSensor          `json:"gpu,omitempty"`
	ThermalState       *HostThermalState        `json:"thermalState,omitempty"`
	SMART              []HostDiskSMART          `json:"smart,omitempty"` // S.M.A.R.T. disk data
}

// HostNativeSensor is one lm-sensors temperature or fan input from the host
// agent's inventory. ID is the host-scoped "<chip>/<channel>" source key, not
// a physical-device identity; Label is the chip's original feature name and is
// not unique. Status "invalid" marks an implausible reading, judged on ingest,
// and Value is nil when the chip gave no number.
type HostNativeSensor struct {
	ID      string   `json:"id"`
	Chip    string   `json:"chip"`
	Adapter string   `json:"adapter,omitempty"`
	Channel string   `json:"channel"`
	Label   string   `json:"label"`
	Kind    string   `json:"kind"`
	Unit    string   `json:"unit"`
	Value   *float64 `json:"value,omitempty"`
	Status  string   `json:"status"`
}

type HostCustomSensorMetric struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Group        string     `json:"group,omitempty"`
	Subgroup     string     `json:"subgroup,omitempty"`
	Kind         string     `json:"kind,omitempty"`
	Unit         string     `json:"unit,omitempty"`
	Value        *float64   `json:"value,omitempty"`
	Status       string     `json:"status"`
	ObservedAt   time.Time  `json:"observedAt"`
	EventAt      *time.Time `json:"eventAt,omitempty"`
	Error        string     `json:"error,omitempty"`
	AlertOnError bool       `json:"alertOnError,omitempty"`
	Stale        bool       `json:"stale,omitempty"`
}

type HostGPUSensor struct {
	ID                 string   `json:"id,omitempty"`
	Name               string   `json:"name,omitempty"`
	TemperatureCelsius *float64 `json:"temperatureCelsius,omitempty"`
	UtilizationPercent *float64 `json:"utilizationPercent,omitempty"`
	MemoryUsedBytes    *int64   `json:"memoryUsedBytes,omitempty"`
	MemoryTotalBytes   *int64   `json:"memoryTotalBytes,omitempty"`
}

type HostThermalState struct {
	Source                  string         `json:"source,omitempty"`
	Pressure                string         `json:"pressure,omitempty"`
	ThermalWarningLevel     *int           `json:"thermalWarningLevel,omitempty"`
	PerformanceWarningLevel *int           `json:"performanceWarningLevel,omitempty"`
	CPUPowerStatus          *int           `json:"cpuPowerStatus,omitempty"`
	LimitsPercent           map[string]int `json:"limitsPercent,omitempty"`
}

func (s HostSensorSummary) NormalizeCollections() HostSensorSummary {
	if s.TemperatureCelsius == nil {
		s.TemperatureCelsius = map[string]float64{}
	}
	if s.FanRPM == nil {
		s.FanRPM = map[string]float64{}
	}
	if s.PowerWatts == nil {
		s.PowerWatts = map[string]float64{}
	}
	if s.Additional == nil {
		s.Additional = map[string]float64{}
	}
	if s.Custom == nil {
		s.Custom = []HostCustomSensorMetric{}
	}
	if s.Native == nil {
		s.Native = []HostNativeSensor{}
	}
	if s.GPU == nil {
		s.GPU = []HostGPUSensor{}
	}
	if s.SMART == nil {
		s.SMART = []HostDiskSMART{}
	}
	return s
}

// HostDiskSMART represents S.M.A.R.T. data for a disk from a host agent.
type HostDiskSMART struct {
	Device      string                          `json:"device"`               // Block device name (e.g., sda, nvme0n1)
	Model       string                          `json:"model,omitempty"`      // Disk model
	Serial      string                          `json:"serial,omitempty"`     // Serial number
	WWN         string                          `json:"wwn,omitempty"`        // World Wide Name
	Type        string                          `json:"type,omitempty"`       // Transport type: sata, sas, nvme
	Controller  string                          `json:"controller,omitempty"` // Stable controller association when reported
	Target      string                          `json:"target,omitempty"`     // Controller target/HCTL or smartctl member target
	SizeBytes   int64                           `json:"sizeBytes,omitempty"`  // Capacity in bytes (0 when unknown)
	Temperature int                             `json:"temperature"`          // Temperature in Celsius
	Health      string                          `json:"health,omitempty"`     // PASSED, FAILED, UNKNOWN
	Standby     bool                            `json:"standby,omitempty"`    // True if disk was in standby
	Pool        string                          `json:"pool,omitempty"`       // ZFS pool this disk belongs to (empty if not a ZFS member)
	IO          *DiskIO                         `json:"io,omitempty"`
	Collection  *diskinventory.CollectionStatus `json:"collection,omitempty"`
	Attributes  *SMARTAttributes                `json:"attributes,omitempty"`
}

// SMARTAttributes holds normalized SMART attributes for both SATA and NVMe disks.
type SMARTAttributes struct {
	PowerOnHours         *int64 `json:"powerOnHours,omitempty"`
	PowerCycles          *int64 `json:"powerCycles,omitempty"`
	ReallocatedSectors   *int64 `json:"reallocatedSectors,omitempty"`
	PendingSectors       *int64 `json:"pendingSectors,omitempty"`
	OfflineUncorrectable *int64 `json:"offlineUncorrectable,omitempty"`
	UDMACRCErrors        *int64 `json:"udmaCrcErrors,omitempty"`
	PercentageUsed       *int   `json:"percentageUsed,omitempty"`
	AvailableSpare       *int   `json:"availableSpare,omitempty"`
	MediaErrors          *int64 `json:"mediaErrors,omitempty"`
	UnsafeShutdowns      *int64 `json:"unsafeShutdowns,omitempty"`
}

// HostRAIDArray represents an mdadm RAID array on a host.
type HostRAIDArray struct {
	Device string `json:"device"`
	Name   string `json:"name,omitempty"`
	Level  string `json:"level"`
	State  string `json:"state"`
	// RequiredDevices excludes spares; zero denotes an older or unknown count.
	RequiredDevices int              `json:"requiredDevices,omitempty"`
	TotalDevices    int              `json:"totalDevices"`
	ActiveDevices   int              `json:"activeDevices"`
	WorkingDevices  int              `json:"workingDevices"`
	FailedDevices   int              `json:"failedDevices"`
	SpareDevices    int              `json:"spareDevices"`
	UUID            string           `json:"uuid,omitempty"`
	Devices         []HostRAIDDevice `json:"devices"`
	RebuildPercent  float64          `json:"rebuildPercent"`
	RebuildSpeed    string           `json:"rebuildSpeed,omitempty"`
	// Operation is the in-progress sync action from /proc/mdstat
	// ("recovery", "resync", "check", or "reshape"); empty when idle.
	Operation string `json:"operation,omitempty"`
}

func (a HostRAIDArray) NormalizeCollections() HostRAIDArray {
	if a.Devices == nil {
		a.Devices = []HostRAIDDevice{}
	}
	return a
}

// HostRAIDDevice represents a device in a RAID array.
type HostRAIDDevice struct {
	Device string `json:"device"`
	State  string `json:"state"`
	Slot   int    `json:"slot"`
}

// HostUnraidStorage represents best-effort Unraid array topology from the agent.
type HostUnraidStorage struct {
	ArrayStarted bool             `json:"arrayStarted"`
	ArrayState   string           `json:"arrayState,omitempty"`
	SyncAction   string           `json:"syncAction,omitempty"`
	SyncProgress float64          `json:"syncProgress,omitempty"`
	SyncErrors   int64            `json:"syncErrors,omitempty"`
	NumDisks     *int             `json:"numDisks,omitempty"` // nil means the agent did not report an array disk count.
	NumProtected int              `json:"numProtected,omitempty"`
	NumDisabled  int              `json:"numDisabled,omitempty"`
	NumInvalid   int              `json:"numInvalid,omitempty"`
	NumMissing   int              `json:"numMissing,omitempty"`
	Disks        []HostUnraidDisk `json:"disks,omitempty"`
}

func (s HostUnraidStorage) NormalizeCollections() HostUnraidStorage {
	if s.Disks == nil {
		s.Disks = []HostUnraidDisk{}
	}
	return s
}

// HostUnraidDisk represents a disk's role and state inside an Unraid array.
type HostUnraidDisk struct {
	Name        string `json:"name"`
	Device      string `json:"device,omitempty"`
	Role        string `json:"role,omitempty"`
	Status      string `json:"status,omitempty"`
	RawStatus   string `json:"rawStatus,omitempty"`
	Model       string `json:"model,omitempty"`
	Serial      string `json:"serial,omitempty"`
	Filesystem  string `json:"filesystem,omitempty"`
	Transport   string `json:"transport,omitempty"`
	SizeBytes   int64  `json:"sizeBytes,omitempty"`
	UsedBytes   int64  `json:"usedBytes,omitempty"`
	FreeBytes   int64  `json:"freeBytes,omitempty"`
	Temperature int    `json:"temperature,omitempty"`
	SpunDown    bool   `json:"spunDown,omitempty"`
	ReadCount   int64  `json:"readCount,omitempty"`
	WriteCount  int64  `json:"writeCount,omitempty"`
	ErrorCount  int64  `json:"errorCount,omitempty"`
	Slot        int    `json:"slot,omitempty"`
}

// HostCephCluster represents Ceph cluster status collected directly by the host agent.
// This is separate from CephCluster which comes from the Proxmox API.
type HostCephCluster struct {
	FSID        string             `json:"fsid"`
	Health      HostCephHealth     `json:"health"`
	MonMap      HostCephMonitorMap `json:"monMap,omitempty"`
	MgrMap      HostCephManagerMap `json:"mgrMap,omitempty"`
	OSDMap      HostCephOSDMap     `json:"osdMap"`
	PGMap       HostCephPGMap      `json:"pgMap"`
	Pools       []HostCephPool     `json:"pools,omitempty"`
	Services    []HostCephService  `json:"services,omitempty"`
	CollectedAt time.Time          `json:"collectedAt"`
}

func (c HostCephCluster) NormalizeCollections() HostCephCluster {
	c.Health = c.Health.NormalizeCollections()
	c.MonMap = c.MonMap.NormalizeCollections()
	if c.Pools == nil {
		c.Pools = []HostCephPool{}
	}
	if c.Services == nil {
		c.Services = []HostCephService{}
	}
	for i := range c.Services {
		c.Services[i] = c.Services[i].NormalizeCollections()
	}
	return c
}

// HostCephHealth represents Ceph cluster health status.
type HostCephHealth struct {
	Status  string                   `json:"status"` // HEALTH_OK, HEALTH_WARN, HEALTH_ERR
	Checks  map[string]HostCephCheck `json:"checks,omitempty"`
	Summary []HostCephHealthSummary  `json:"summary,omitempty"`
}

func (h HostCephHealth) NormalizeCollections() HostCephHealth {
	if h.Checks == nil {
		h.Checks = map[string]HostCephCheck{}
	}
	for key, check := range h.Checks {
		h.Checks[key] = check.NormalizeCollections()
	}
	if h.Summary == nil {
		h.Summary = []HostCephHealthSummary{}
	}
	return h
}

// HostCephCheck represents a health check detail.
type HostCephCheck struct {
	Severity string   `json:"severity"`
	Message  string   `json:"message,omitempty"`
	Detail   []string `json:"detail,omitempty"`
}

func (c HostCephCheck) NormalizeCollections() HostCephCheck {
	if c.Detail == nil {
		c.Detail = []string{}
	}
	return c
}

// HostCephHealthSummary represents a health summary message.
type HostCephHealthSummary struct {
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// HostCephMonitorMap represents Ceph monitor information.
type HostCephMonitorMap struct {
	Epoch    int               `json:"epoch"`
	NumMons  int               `json:"numMons"`
	Monitors []HostCephMonitor `json:"monitors,omitempty"`
}

func (m HostCephMonitorMap) NormalizeCollections() HostCephMonitorMap {
	if m.Monitors == nil {
		m.Monitors = []HostCephMonitor{}
	}
	return m
}

// HostCephMonitor represents a single Ceph monitor.
type HostCephMonitor struct {
	Name   string `json:"name"`
	Rank   int    `json:"rank"`
	Addr   string `json:"addr,omitempty"`
	Status string `json:"status,omitempty"`
}

// HostCephManagerMap represents Ceph manager information.
type HostCephManagerMap struct {
	Available bool   `json:"available"`
	NumMgrs   int    `json:"numMgrs"`
	ActiveMgr string `json:"activeMgr,omitempty"`
	Standbys  int    `json:"standbys"`
}

// HostCephOSDMap represents OSD status summary.
type HostCephOSDMap struct {
	Epoch   int `json:"epoch"`
	NumOSDs int `json:"numOsds"`
	NumUp   int `json:"numUp"`
	NumIn   int `json:"numIn"`
	NumDown int `json:"numDown,omitempty"`
	NumOut  int `json:"numOut,omitempty"`
}

// HostCephPGMap represents placement group statistics.
type HostCephPGMap struct {
	NumPGs           int     `json:"numPgs"`
	BytesTotal       uint64  `json:"bytesTotal"`
	BytesUsed        uint64  `json:"bytesUsed"`
	BytesAvailable   uint64  `json:"bytesAvailable"`
	DataBytes        uint64  `json:"dataBytes,omitempty"`
	UsagePercent     float64 `json:"usagePercent"`
	DegradedRatio    float64 `json:"degradedRatio,omitempty"`
	MisplacedRatio   float64 `json:"misplacedRatio,omitempty"`
	ReadBytesPerSec  uint64  `json:"readBytesPerSec,omitempty"`
	WriteBytesPerSec uint64  `json:"writeBytesPerSec,omitempty"`
	ReadOpsPerSec    uint64  `json:"readOpsPerSec,omitempty"`
	WriteOpsPerSec   uint64  `json:"writeOpsPerSec,omitempty"`
}

// HostCephPool represents a Ceph pool.
type HostCephPool struct {
	ID             int     `json:"id"`
	Name           string  `json:"name"`
	BytesUsed      uint64  `json:"bytesUsed"`
	BytesAvailable uint64  `json:"bytesAvailable"`
	Objects        uint64  `json:"objects"`
	PercentUsed    float64 `json:"percentUsed"`
}

// HostCephService represents a Ceph service summary.
type HostCephService struct {
	Type    string   `json:"type"` // mon, mgr, osd, mds, rgw
	Running int      `json:"running"`
	Total   int      `json:"total"`
	Daemons []string `json:"daemons,omitempty"`
}

func (s HostCephService) NormalizeCollections() HostCephService {
	if s.Daemons == nil {
		s.Daemons = []string{}
	}
	return s
}

// DiskIO represents I/O statistics for a block device.
// Counters are cumulative since boot.
type DiskIO struct {
	Device     string `json:"device"`
	ReadBytes  uint64 `json:"readBytes,omitempty"`
	WriteBytes uint64 `json:"writeBytes,omitempty"`
	ReadOps    uint64 `json:"readOps,omitempty"`
	WriteOps   uint64 `json:"writeOps,omitempty"`
	ReadTime   uint64 `json:"readTimeMs,omitempty"`
	WriteTime  uint64 `json:"writeTimeMs,omitempty"`
	IOTime     uint64 `json:"ioTimeMs,omitempty"`
}

// DockerHost represents a Docker host reporting metrics via the external agent.
type DockerHost struct {
	ID                  string                 `json:"id"`
	AgentID             string                 `json:"agentId"`
	Hostname            string                 `json:"hostname"`
	DisplayName         string                 `json:"displayName"`
	CustomDisplayName   string                 `json:"customDisplayName,omitempty"` // User-defined custom name
	MachineID           string                 `json:"machineId,omitempty"`
	OS                  string                 `json:"os,omitempty"`
	KernelVersion       string                 `json:"kernelVersion,omitempty"`
	Architecture        string                 `json:"architecture,omitempty"`
	Runtime             string                 `json:"runtime,omitempty"`
	RuntimeVersion      string                 `json:"runtimeVersion,omitempty"`
	DockerVersion       string                 `json:"dockerVersion,omitempty"`
	CollectionMode      string                 `json:"collectionMode,omitempty"`
	CPUs                int                    `json:"cpus"`
	TotalMemoryBytes    int64                  `json:"totalMemoryBytes"`
	UptimeSeconds       int64                  `json:"uptimeSeconds"`
	CPUUsage            float64                `json:"cpuUsagePercent"`
	LoadAverage         []float64              `json:"loadAverage,omitempty"`
	Memory              Memory                 `json:"memory"`
	Disks               []Disk                 `json:"disks,omitempty"`
	NetworkInterfaces   []HostNetworkInterface `json:"networkInterfaces,omitempty"`
	Status              string                 `json:"status"`
	LastSeen            time.Time              `json:"lastSeen"`
	InventoryObservedAt time.Time              `json:"inventoryObservedAt,omitempty"`
	IntervalSeconds     int                    `json:"intervalSeconds"`
	AgentVersion        string                 `json:"agentVersion,omitempty"`
	AgentModules        []AgentModuleStatus    `json:"agentModules,omitempty"`
	Containers          []DockerContainer      `json:"containers"`
	Images              []DockerImage          `json:"images,omitempty"`
	Volumes             []DockerVolume         `json:"volumes,omitempty"`
	Networks            []DockerNetwork        `json:"networks,omitempty"`
	Services            []DockerService        `json:"services,omitempty"`
	Tasks               []DockerTask           `json:"tasks,omitempty"`
	Nodes               []DockerNode           `json:"nodes,omitempty"`
	Secrets             []DockerSecret         `json:"secrets,omitempty"`
	Configs             []DockerConfig         `json:"configs,omitempty"`
	StorageUsage        *DockerStorageUsage    `json:"storageUsage,omitempty"`
	Swarm               *DockerSwarmInfo       `json:"swarm,omitempty"`
	Security            *DockerHostSecurity    `json:"security,omitempty"`
	Temperature         *float64               `json:"temperature,omitempty"` // Optional host temperature in Celsius
	TokenID             string                 `json:"tokenId,omitempty"`
	TokenName           string                 `json:"tokenName,omitempty"`
	TokenHint           string                 `json:"tokenHint,omitempty"`
	TokenLastUsedAt     *time.Time             `json:"tokenLastUsedAt,omitempty"`
	// TokenCreatedAt is when TokenID was minted, zero when unknown.
	TokenCreatedAt   time.Time                `json:"-"`
	Hidden           bool                     `json:"hidden"`
	PendingUninstall bool                     `json:"pendingUninstall"`
	Command          *DockerHostCommandStatus `json:"command,omitempty"`
	IsLegacy         bool                     `json:"isLegacy,omitempty"`
	// IdentityConflict is set while multiple distinct machines appear to be
	// reporting under this host's identity (e.g. cloned VMs sharing the same
	// /etc/machine-id). Nil when no conflict is active.
	IdentityConflict *DockerHostIdentityConflict `json:"identityConflict,omitempty"`

	// UnreadContainers holds the IDs of existing containers whose details the
	// agent could not read for this report. ServicesUnavailable records the
	// same for the Swarm cluster's services. Not persisted or served.
	UnreadContainers    []string `json:"-"`
	ServicesUnavailable bool     `json:"-"`

	// Computed I/O rates (bytes/sec), populated by monitoring pipeline when available.
	NetInRate     float64 `json:"netInRate,omitempty"`
	NetOutRate    float64 `json:"netOutRate,omitempty"`
	DiskReadRate  float64 `json:"diskReadRate,omitempty"`
	DiskWriteRate float64 `json:"diskWriteRate,omitempty"`

	// FailureLogsEnabled is the agent's local failure-logs setting.
	FailureLogsEnabled bool `json:"failureLogsEnabled,omitempty"`
	LiveLogsEnabled    bool `json:"liveLogsEnabled,omitempty"`

	// SharesMachineID is Host.SharesMachineID for the machine this runs on.
	SharesMachineID bool `json:"-"`
}

func (h DockerHost) NormalizeCollections() DockerHost {
	if h.LoadAverage == nil {
		h.LoadAverage = []float64{}
	}
	if h.Disks == nil {
		h.Disks = []Disk{}
	}
	if h.NetworkInterfaces == nil {
		h.NetworkInterfaces = []HostNetworkInterface{}
	}
	for i := range h.NetworkInterfaces {
		h.NetworkInterfaces[i] = h.NetworkInterfaces[i].NormalizeCollections()
	}
	if h.Containers == nil {
		h.Containers = []DockerContainer{}
	}
	for i := range h.Containers {
		h.Containers[i] = h.Containers[i].NormalizeCollections()
	}
	if h.Images == nil {
		h.Images = []DockerImage{}
	}
	for i := range h.Images {
		h.Images[i] = h.Images[i].NormalizeCollections()
	}
	if h.Volumes == nil {
		h.Volumes = []DockerVolume{}
	}
	for i := range h.Volumes {
		h.Volumes[i] = h.Volumes[i].NormalizeCollections()
	}
	if h.Networks == nil {
		h.Networks = []DockerNetwork{}
	}
	for i := range h.Networks {
		h.Networks[i] = h.Networks[i].NormalizeCollections()
	}
	if h.Services == nil {
		h.Services = []DockerService{}
	}
	for i := range h.Services {
		h.Services[i] = h.Services[i].NormalizeCollections()
	}
	if h.Tasks == nil {
		h.Tasks = []DockerTask{}
	}
	if h.Nodes == nil {
		h.Nodes = []DockerNode{}
	}
	for i := range h.Nodes {
		h.Nodes[i] = h.Nodes[i].NormalizeCollections()
	}
	if h.Secrets == nil {
		h.Secrets = []DockerSecret{}
	}
	for i := range h.Secrets {
		h.Secrets[i] = h.Secrets[i].NormalizeCollections()
	}
	if h.Configs == nil {
		h.Configs = []DockerConfig{}
	}
	for i := range h.Configs {
		h.Configs[i] = h.Configs[i].NormalizeCollections()
	}
	if h.Security != nil {
		security := h.Security.NormalizeCollections()
		h.Security = &security
	}
	if h.IdentityConflict != nil {
		conflict := h.IdentityConflict.NormalizeCollections()
		h.IdentityConflict = &conflict
	}
	return h
}

// DockerHostIdentityConflict records evidence that reports from more than one
// physical machine are being folded into a single Docker host record. The
// usual cause is cloned VMs that still share the same /etc/machine-id, which
// the agent uses as its identity in unified mode.
type DockerHostIdentityConflict struct {
	Hostnames  []string  `json:"hostnames"`
	MachineIDs []string  `json:"machineIds,omitempty"`
	FirstSeen  time.Time `json:"firstSeen"`
	LastSeen   time.Time `json:"lastSeen"`
}

func (c DockerHostIdentityConflict) NormalizeCollections() DockerHostIdentityConflict {
	if c.Hostnames == nil {
		c.Hostnames = []string{}
	}
	return c
}

// DockerHostSecurity describes security-relevant runtime posture for a Docker host.
type DockerHostSecurity struct {
	AuthorizationPlugins          []string `json:"authorizationPlugins,omitempty"`
	MutatingCommandsBlocked       bool     `json:"mutatingCommandsBlocked,omitempty"`
	MutatingCommandsBlockedReason string   `json:"mutatingCommandsBlockedReason,omitempty"`
}

func (s DockerHostSecurity) NormalizeCollections() DockerHostSecurity {
	if s.AuthorizationPlugins == nil {
		s.AuthorizationPlugins = []string{}
	}
	return s
}

// RemovedDockerHost tracks a docker host that was deliberately removed and blocked from reporting.
type RemovedDockerHost struct {
	ID          string    `json:"id"`
	Hostname    string    `json:"hostname,omitempty"`
	DisplayName string    `json:"displayName,omitempty"`
	Platform    string    `json:"platform,omitempty"` // last-known reported platform, retained for host-side cleanup guidance
	RemovedAt   time.Time `json:"removedAt"`
}

// RemovedHostAgent tracks a host agent that was deliberately removed and blocked from reporting.
type RemovedHostAgent struct {
	ID                string    `json:"id"`
	ReportHostID      string    `json:"reportHostId,omitempty"`
	AgentReportedID   string    `json:"agentReportedId,omitempty"`
	Hostname          string    `json:"hostname,omitempty"`
	DisplayName       string    `json:"displayName,omitempty"`
	Platform          string    `json:"platform,omitempty"` // last-known reported platform, retained for host-side cleanup guidance
	MachineID         string    `json:"machineId,omitempty"`
	TokenID           string    `json:"tokenId,omitempty"`
	RemovedTokenHash  string    `json:"-"`
	LinkedVMID        string    `json:"linkedVmId,omitempty"`
	LinkedContainerID string    `json:"linkedContainerId,omitempty"`
	RemovedAt         time.Time `json:"removedAt"`
}

// DockerContainer represents the state of a Docker container on a monitored host.
type DockerContainer struct {
	ID                      string                           `json:"id"`
	Name                    string                           `json:"name"`
	Image                   string                           `json:"image"`
	ImageDigest             string                           `json:"imageDigest,omitempty"` // Current image digest (sha256:...)
	State                   string                           `json:"state"`
	Status                  string                           `json:"status"`
	Health                  string                           `json:"health,omitempty"`
	HealthcheckTargets      []string                         `json:"healthcheckTargets,omitempty"`
	HealthProbe             *DockerContainerHealthProbe      `json:"healthProbe,omitempty"` // Why the last health check failed; only while unhealthy
	FailureLog              *DockerContainerFailureLog       `json:"failureLog,omitempty"`  // Last log lines of a failed container; only from a host that opted in
	CPUPercent              float64                          `json:"cpuPercent"`
	CPUCapacityPercent      float64                          `json:"cpuCapacityPercent,omitempty"`
	MemoryUsage             int64                            `json:"memoryUsageBytes"`
	MemoryLimit             int64                            `json:"memoryLimitBytes"`
	MemoryPercent           float64                          `json:"memoryPercent"`
	UptimeSeconds           int64                            `json:"uptimeSeconds"`
	RestartCount            int                              `json:"restartCount"`
	ExitCode                int                              `json:"exitCode"`
	RestartPolicy           string                           `json:"restartPolicy,omitempty"` // Docker's policy name as the agent reported it; empty when not reported
	OOMKilled               *bool                            `json:"oomKilled,omitempty"`
	CreatedAt               time.Time                        `json:"createdAt"`
	StartedAt               *time.Time                       `json:"startedAt,omitempty"`
	FinishedAt              *time.Time                       `json:"finishedAt,omitempty"`
	Ports                   []DockerContainerPort            `json:"ports,omitempty"`
	Labels                  map[string]string                `json:"labels,omitempty"`
	Networks                []DockerContainerNetworkLink     `json:"networks,omitempty"`
	NetworkMode             string                           `json:"networkMode,omitempty"` // The runtime's network mode as the agent reported it; container:<id> means it uses that container's network. Empty when not reported
	NetworkRXBytes          uint64                           `json:"networkRxBytes,omitempty"`
	NetworkTXBytes          uint64                           `json:"networkTxBytes,omitempty"`
	NetInRate               float64                          `json:"netInRate,omitempty"`
	NetOutRate              float64                          `json:"netOutRate,omitempty"`
	WritableLayerBytes      int64                            `json:"writableLayerBytes,omitempty"`
	RootFilesystemBytes     int64                            `json:"rootFilesystemBytes,omitempty"`
	BlockIO                 *DockerContainerBlockIO          `json:"blockIo,omitempty"`
	Mounts                  []DockerContainerMount           `json:"mounts,omitempty"`
	Accelerators            []string                         `json:"accelerators,omitempty"` // Hardware accelerators attached to the container (e.g. GPU, iGPU, AMD GPU, TPU, NPU); nil when none
	Filesystems             []filesystem.Observation         `json:"filesystems,omitempty"`
	Podman                  *DockerPodmanContainer           `json:"podman,omitempty"`
	ComposeSourceRegistered bool                             `json:"composeSourceRegistered,omitempty"`
	NetworkUpdate           *agentsdocker.NetworkGroup       `json:"networkUpdate,omitempty"`
	NetworkUpdateBlock      agentsdocker.NetworkUpdateBlock  `json:"networkUpdateBlock,omitempty"`
	VPNStart                agentsdocker.VPNStart            `json:"vpnStart,omitempty"`
	ComposeUpdate           *agentsdocker.ComposeImageChange `json:"composeUpdate,omitempty"`
	UpdateStatus            *DockerContainerUpdateStatus     `json:"updateStatus,omitempty"` // Image update detection status
}

// DockerContainerFailureLog is the last few log lines of a container that
// has failed, as its agent captured them. An agent sends them only when its
// operator turned that on for the host. The lines are bounded and masked on
// the host and again on receipt, but they are still text the container wrote:
// show them, hand them to a model as untrusted data, and keep them out of
// alert messages and notifications, which leave Pulse.
type DockerContainerFailureLog struct {
	Reason     string    `json:"reason"`
	Lines      []string  `json:"lines"`
	Truncated  bool      `json:"truncated,omitempty"`
	Redactions int       `json:"redactions,omitempty"`
	CapturedAt time.Time `json:"capturedAt"`
}

// Clone returns a copy that shares nothing with the original.
func (l *DockerContainerFailureLog) Clone() *DockerContainerFailureLog {
	if l == nil {
		return nil
	}
	out := *l
	out.Lines = append([]string(nil), l.Lines...)
	return &out
}

// DockerContainerHealthProbe says why an unhealthy container's last health
// check failed. Reason is one of the agent's closed HealthProbeReason codes,
// which the agent derives from the probe output on the host. The output
// itself never reaches the server.
type DockerContainerHealthProbe struct {
	Reason        string `json:"reason"`
	ExitCode      int    `json:"exitCode"`
	FailingStreak int    `json:"failingStreak,omitempty"`
	HTTPStatus    int    `json:"httpStatus,omitempty"`
}

// Describe names the failure in a few words: "connection refused",
// "HTTP 503". A probe whose output stated nothing known gives its exit code.
// The text is stable while the reason is, so an alert that carries it does
// not change on every report.
func (p *DockerContainerHealthProbe) Describe() string {
	if p == nil {
		return ""
	}
	switch p.Reason {
	case agentsdocker.HealthProbeReasonConnectionRefused:
		return "connection refused"
	case agentsdocker.HealthProbeReasonTimeout:
		return "timed out"
	case agentsdocker.HealthProbeReasonNameNotResolved:
		return "name not resolved"
	case agentsdocker.HealthProbeReasonHTTPStatus:
		if p.HTTPStatus > 0 {
			return fmt.Sprintf("HTTP %d", p.HTTPStatus)
		}
		return "HTTP error"
	case agentsdocker.HealthProbeReasonTLS:
		return "TLS error"
	case agentsdocker.HealthProbeReasonCommandMissing:
		return "command not found"
	default:
		return fmt.Sprintf("exit code %d", p.ExitCode)
	}
}

// Summary is Describe with the failing streak: "health check: connection
// refused, 14 in a row". Empty when there is no probe.
func (p *DockerContainerHealthProbe) Summary() string {
	if p == nil {
		return ""
	}
	summary := "health check: " + p.Describe()
	if p.FailingStreak > 1 {
		summary += fmt.Sprintf(", %d in a row", p.FailingStreak)
	}
	return summary
}

func (c DockerContainer) NormalizeCollections() DockerContainer {
	if c.HealthcheckTargets == nil {
		c.HealthcheckTargets = []string{}
	}
	if c.Ports == nil {
		c.Ports = []DockerContainerPort{}
	}
	if c.Labels == nil {
		c.Labels = map[string]string{}
	}
	if c.Networks == nil {
		c.Networks = []DockerContainerNetworkLink{}
	}
	if c.Mounts == nil {
		c.Mounts = []DockerContainerMount{}
	}
	return c
}

// DockerImage represents a local image on a monitored Docker-compatible host.
type DockerImage struct {
	ID              string            `json:"id"`
	RepoTags        []string          `json:"repoTags,omitempty"`
	RepoDigests     []string          `json:"repoDigests,omitempty"`
	SizeBytes       int64             `json:"sizeBytes,omitempty"`
	SharedSizeBytes int64             `json:"sharedSizeBytes,omitempty"`
	Containers      int64             `json:"containers,omitempty"`
	CreatedAt       time.Time         `json:"createdAt,omitempty"`
	Labels          map[string]string `json:"labels,omitempty"`
}

func (i DockerImage) NormalizeCollections() DockerImage {
	if i.RepoTags == nil {
		i.RepoTags = []string{}
	}
	if i.RepoDigests == nil {
		i.RepoDigests = []string{}
	}
	if i.Labels == nil {
		i.Labels = map[string]string{}
	}
	return i
}

// DockerVolume represents a local volume on a monitored Docker-compatible host.
type DockerVolume struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver,omitempty"`
	Mountpoint string            `json:"mountpoint,omitempty"`
	Scope      string            `json:"scope,omitempty"`
	CreatedAt  string            `json:"createdAt,omitempty"`
	SizeBytes  int64             `json:"sizeBytes,omitempty"`
	RefCount   int64             `json:"refCount,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	Options    map[string]string `json:"options,omitempty"`
}

func (v DockerVolume) NormalizeCollections() DockerVolume {
	if v.Labels == nil {
		v.Labels = map[string]string{}
	}
	if v.Options == nil {
		v.Options = map[string]string{}
	}
	return v
}

// DockerNetwork represents a local network on a monitored Docker-compatible host.
type DockerNetwork struct {
	ID         string                `json:"id"`
	Name       string                `json:"name"`
	Driver     string                `json:"driver,omitempty"`
	Scope      string                `json:"scope,omitempty"`
	CreatedAt  time.Time             `json:"createdAt,omitempty"`
	EnableIPv4 bool                  `json:"enableIpv4,omitempty"`
	EnableIPv6 bool                  `json:"enableIpv6,omitempty"`
	Internal   bool                  `json:"internal,omitempty"`
	Attachable bool                  `json:"attachable,omitempty"`
	Ingress    bool                  `json:"ingress,omitempty"`
	ConfigOnly bool                  `json:"configOnly,omitempty"`
	Subnets    []DockerNetworkSubnet `json:"subnets,omitempty"`
	Labels     map[string]string     `json:"labels,omitempty"`
	Options    map[string]string     `json:"options,omitempty"`
}

func (n DockerNetwork) NormalizeCollections() DockerNetwork {
	if n.Subnets == nil {
		n.Subnets = []DockerNetworkSubnet{}
	}
	if n.Labels == nil {
		n.Labels = map[string]string{}
	}
	if n.Options == nil {
		n.Options = map[string]string{}
	}
	return n
}

// DockerNetworkSubnet describes one Docker network IPAM subnet.
type DockerNetworkSubnet struct {
	Subnet  string `json:"subnet,omitempty"`
	Gateway string `json:"gateway,omitempty"`
}

// DockerStorageUsage summarises Docker-compatible /system/df usage.
type DockerStorageUsage struct {
	Images     DockerStorageUsageBucket `json:"images,omitempty"`
	Containers DockerStorageUsageBucket `json:"containers,omitempty"`
	Volumes    DockerStorageUsageBucket `json:"volumes,omitempty"`
	BuildCache DockerStorageUsageBucket `json:"buildCache,omitempty"`
}

// DockerStorageUsageBucket captures one /system/df resource bucket.
type DockerStorageUsageBucket struct {
	TotalCount       int64 `json:"totalCount,omitempty"`
	ActiveCount      int64 `json:"activeCount,omitempty"`
	TotalSizeBytes   int64 `json:"totalSizeBytes,omitempty"`
	ReclaimableBytes int64 `json:"reclaimableBytes,omitempty"`
}

// DockerContainerUpdateStatus tracks the image update status for a container.
type DockerContainerUpdateStatus struct {
	UpdateAvailable bool      `json:"updateAvailable"`
	CurrentDigest   string    `json:"currentDigest,omitempty"`
	LatestDigest    string    `json:"latestDigest,omitempty"`
	LastChecked     time.Time `json:"lastChecked"`
	Error           string    `json:"error,omitempty"` // e.g., "rate limited", "auth required"
}

// DockerPodmanContainer captures Podman-specific annotations for a container.
type DockerPodmanContainer struct {
	PodName           string `json:"podName,omitempty"`
	PodID             string `json:"podId,omitempty"`
	Infra             bool   `json:"infra,omitempty"`
	ComposeProject    string `json:"composeProject,omitempty"`
	ComposeService    string `json:"composeService,omitempty"`
	ComposeWorkdir    string `json:"composeWorkdir,omitempty"`
	ComposeConfigHash string `json:"composeConfigHash,omitempty"`
	AutoUpdatePolicy  string `json:"autoUpdatePolicy,omitempty"`
	AutoUpdateRestart string `json:"autoUpdateRestart,omitempty"`
	UserNamespace     string `json:"userNamespace,omitempty"`
}

// DockerContainerPort describes an exposed container port mapping.
type DockerContainerPort struct {
	PrivatePort int    `json:"privatePort"`
	PublicPort  int    `json:"publicPort,omitempty"`
	Protocol    string `json:"protocol"`
	IP          string `json:"ip,omitempty"`
}

// DockerContainerNetworkLink summarises container network addresses per network.
type DockerContainerNetworkLink struct {
	Name string `json:"name"`
	IPv4 string `json:"ipv4,omitempty"`
	IPv6 string `json:"ipv6,omitempty"`
}

// DockerContainerBlockIO captures aggregate block IO usage for a container.
type DockerContainerBlockIO struct {
	ReadBytes               uint64   `json:"readBytes,omitempty"`
	WriteBytes              uint64   `json:"writeBytes,omitempty"`
	ReadRateBytesPerSecond  *float64 `json:"readRateBytesPerSecond,omitempty"`
	WriteRateBytesPerSecond *float64 `json:"writeRateBytesPerSecond,omitempty"`
}

// DockerContainerMount describes a mount exposed to a container.
type DockerContainerMount struct {
	Type        string `json:"type,omitempty"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination,omitempty"`
	Mode        string `json:"mode,omitempty"`
	RW          bool   `json:"rw"`
	Propagation string `json:"propagation,omitempty"`
	Name        string `json:"name,omitempty"`
	Driver      string `json:"driver,omitempty"`
}

// KubernetesCluster represents a Kubernetes cluster reporting telemetry via the agent.
type KubernetesCluster struct {
	ID                string    `json:"id"`
	AgentID           string    `json:"agentId"`
	Name              string    `json:"name,omitempty"`
	DisplayName       string    `json:"displayName,omitempty"`
	CustomDisplayName string    `json:"customDisplayName,omitempty"`
	Server            string    `json:"server,omitempty"`
	Context           string    `json:"context,omitempty"`
	Version           string    `json:"version,omitempty"`
	Status            string    `json:"status"`
	LastSeen          time.Time `json:"lastSeen"`
	IntervalSeconds   int       `json:"intervalSeconds"`
	AgentVersion      string    `json:"agentVersion,omitempty"`

	Nodes                    []KubernetesNode                    `json:"nodes,omitempty"`
	Namespaces               []KubernetesNamespace               `json:"namespaces,omitempty"`
	Pods                     []KubernetesPod                     `json:"pods,omitempty"`
	Deployments              []KubernetesDeployment              `json:"deployments,omitempty"`
	ReplicaSets              []KubernetesReplicaSet              `json:"replicaSets,omitempty"`
	StatefulSets             []KubernetesStatefulSet             `json:"statefulSets,omitempty"`
	DaemonSets               []KubernetesDaemonSet               `json:"daemonSets,omitempty"`
	Services                 []KubernetesService                 `json:"services,omitempty"`
	Jobs                     []KubernetesJob                     `json:"jobs,omitempty"`
	CronJobs                 []KubernetesCronJob                 `json:"cronJobs,omitempty"`
	Ingresses                []KubernetesIngress                 `json:"ingresses,omitempty"`
	EndpointSlices           []KubernetesEndpointSlice           `json:"endpointSlices,omitempty"`
	NetworkPolicies          []KubernetesNetworkPolicy           `json:"networkPolicies,omitempty"`
	PersistentVolumes        []KubernetesPersistentVolume        `json:"persistentVolumes,omitempty"`
	PersistentVolumeClaims   []KubernetesPersistentVolumeClaim   `json:"persistentVolumeClaims,omitempty"`
	StorageClasses           []KubernetesStorageClass            `json:"storageClasses,omitempty"`
	ConfigMaps               []KubernetesConfigMap               `json:"configMaps,omitempty"`
	Secrets                  []KubernetesSecret                  `json:"secrets,omitempty"`
	ServiceAccounts          []KubernetesServiceAccount          `json:"serviceAccounts,omitempty"`
	Roles                    []KubernetesRole                    `json:"roles,omitempty"`
	ClusterRoles             []KubernetesClusterRole             `json:"clusterRoles,omitempty"`
	RoleBindings             []KubernetesRoleBinding             `json:"roleBindings,omitempty"`
	ClusterRoleBindings      []KubernetesClusterRoleBinding      `json:"clusterRoleBindings,omitempty"`
	ResourceQuotas           []KubernetesResourceQuota           `json:"resourceQuotas,omitempty"`
	LimitRanges              []KubernetesLimitRange              `json:"limitRanges,omitempty"`
	PodDisruptionBudgets     []KubernetesPodDisruptionBudget     `json:"podDisruptionBudgets,omitempty"`
	HorizontalPodAutoscalers []KubernetesHorizontalPodAutoscaler `json:"horizontalPodAutoscalers,omitempty"`
	Events                   []KubernetesEvent                   `json:"events,omitempty"`

	// Token information
	TokenID         string     `json:"tokenId,omitempty"`
	TokenName       string     `json:"tokenName,omitempty"`
	TokenHint       string     `json:"tokenHint,omitempty"`
	TokenLastUsedAt *time.Time `json:"tokenLastUsedAt,omitempty"`

	Hidden           bool `json:"hidden"`
	PendingUninstall bool `json:"pendingUninstall"`

	// PodsTruncated records that this report's pod list was cut off at the
	// agent's limit. Not persisted or served.
	PodsTruncated bool `json:"-"`
}

func (c KubernetesCluster) NormalizeCollections() KubernetesCluster {
	if c.Nodes == nil {
		c.Nodes = []KubernetesNode{}
	}
	for i := range c.Nodes {
		c.Nodes[i] = c.Nodes[i].NormalizeCollections()
	}
	if c.Namespaces == nil {
		c.Namespaces = []KubernetesNamespace{}
	}
	for i := range c.Namespaces {
		c.Namespaces[i] = c.Namespaces[i].NormalizeCollections()
	}
	if c.Pods == nil {
		c.Pods = []KubernetesPod{}
	}
	for i := range c.Pods {
		c.Pods[i] = c.Pods[i].NormalizeCollections()
	}
	if c.Deployments == nil {
		c.Deployments = []KubernetesDeployment{}
	}
	for i := range c.Deployments {
		c.Deployments[i] = c.Deployments[i].NormalizeCollections()
	}
	if c.ReplicaSets == nil {
		c.ReplicaSets = []KubernetesReplicaSet{}
	}
	for i := range c.ReplicaSets {
		c.ReplicaSets[i] = c.ReplicaSets[i].NormalizeCollections()
	}
	if c.StatefulSets == nil {
		c.StatefulSets = []KubernetesStatefulSet{}
	}
	for i := range c.StatefulSets {
		c.StatefulSets[i] = c.StatefulSets[i].NormalizeCollections()
	}
	if c.DaemonSets == nil {
		c.DaemonSets = []KubernetesDaemonSet{}
	}
	for i := range c.DaemonSets {
		c.DaemonSets[i] = c.DaemonSets[i].NormalizeCollections()
	}
	if c.Services == nil {
		c.Services = []KubernetesService{}
	}
	for i := range c.Services {
		c.Services[i] = c.Services[i].NormalizeCollections()
	}
	if c.Jobs == nil {
		c.Jobs = []KubernetesJob{}
	}
	for i := range c.Jobs {
		c.Jobs[i] = c.Jobs[i].NormalizeCollections()
	}
	if c.CronJobs == nil {
		c.CronJobs = []KubernetesCronJob{}
	}
	for i := range c.CronJobs {
		c.CronJobs[i] = c.CronJobs[i].NormalizeCollections()
	}
	if c.Ingresses == nil {
		c.Ingresses = []KubernetesIngress{}
	}
	for i := range c.Ingresses {
		c.Ingresses[i] = c.Ingresses[i].NormalizeCollections()
	}
	if c.EndpointSlices == nil {
		c.EndpointSlices = []KubernetesEndpointSlice{}
	}
	for i := range c.EndpointSlices {
		c.EndpointSlices[i] = c.EndpointSlices[i].NormalizeCollections()
	}
	if c.NetworkPolicies == nil {
		c.NetworkPolicies = []KubernetesNetworkPolicy{}
	}
	for i := range c.NetworkPolicies {
		c.NetworkPolicies[i] = c.NetworkPolicies[i].NormalizeCollections()
	}
	if c.PersistentVolumes == nil {
		c.PersistentVolumes = []KubernetesPersistentVolume{}
	}
	for i := range c.PersistentVolumes {
		c.PersistentVolumes[i] = c.PersistentVolumes[i].NormalizeCollections()
	}
	if c.PersistentVolumeClaims == nil {
		c.PersistentVolumeClaims = []KubernetesPersistentVolumeClaim{}
	}
	for i := range c.PersistentVolumeClaims {
		c.PersistentVolumeClaims[i] = c.PersistentVolumeClaims[i].NormalizeCollections()
	}
	if c.StorageClasses == nil {
		c.StorageClasses = []KubernetesStorageClass{}
	}
	for i := range c.StorageClasses {
		c.StorageClasses[i] = c.StorageClasses[i].NormalizeCollections()
	}
	if c.ConfigMaps == nil {
		c.ConfigMaps = []KubernetesConfigMap{}
	}
	for i := range c.ConfigMaps {
		c.ConfigMaps[i] = c.ConfigMaps[i].NormalizeCollections()
	}
	if c.Secrets == nil {
		c.Secrets = []KubernetesSecret{}
	}
	for i := range c.Secrets {
		c.Secrets[i] = c.Secrets[i].NormalizeCollections()
	}
	if c.ServiceAccounts == nil {
		c.ServiceAccounts = []KubernetesServiceAccount{}
	}
	for i := range c.ServiceAccounts {
		c.ServiceAccounts[i] = c.ServiceAccounts[i].NormalizeCollections()
	}
	if c.Roles == nil {
		c.Roles = []KubernetesRole{}
	}
	for i := range c.Roles {
		c.Roles[i] = c.Roles[i].NormalizeCollections()
	}
	if c.ClusterRoles == nil {
		c.ClusterRoles = []KubernetesClusterRole{}
	}
	for i := range c.ClusterRoles {
		c.ClusterRoles[i] = c.ClusterRoles[i].NormalizeCollections()
	}
	if c.RoleBindings == nil {
		c.RoleBindings = []KubernetesRoleBinding{}
	}
	for i := range c.RoleBindings {
		c.RoleBindings[i] = c.RoleBindings[i].NormalizeCollections()
	}
	if c.ClusterRoleBindings == nil {
		c.ClusterRoleBindings = []KubernetesClusterRoleBinding{}
	}
	for i := range c.ClusterRoleBindings {
		c.ClusterRoleBindings[i] = c.ClusterRoleBindings[i].NormalizeCollections()
	}
	if c.ResourceQuotas == nil {
		c.ResourceQuotas = []KubernetesResourceQuota{}
	}
	for i := range c.ResourceQuotas {
		c.ResourceQuotas[i] = c.ResourceQuotas[i].NormalizeCollections()
	}
	if c.LimitRanges == nil {
		c.LimitRanges = []KubernetesLimitRange{}
	}
	for i := range c.LimitRanges {
		c.LimitRanges[i] = c.LimitRanges[i].NormalizeCollections()
	}
	if c.PodDisruptionBudgets == nil {
		c.PodDisruptionBudgets = []KubernetesPodDisruptionBudget{}
	}
	for i := range c.PodDisruptionBudgets {
		c.PodDisruptionBudgets[i] = c.PodDisruptionBudgets[i].NormalizeCollections()
	}
	if c.HorizontalPodAutoscalers == nil {
		c.HorizontalPodAutoscalers = []KubernetesHorizontalPodAutoscaler{}
	}
	for i := range c.HorizontalPodAutoscalers {
		c.HorizontalPodAutoscalers[i] = c.HorizontalPodAutoscalers[i].NormalizeCollections()
	}
	if c.Events == nil {
		c.Events = []KubernetesEvent{}
	}
	return c
}

// RemovedKubernetesCluster tracks a Kubernetes cluster that was deliberately removed and blocked from reporting.
type RemovedKubernetesCluster struct {
	ID          string    `json:"id"`
	Name        string    `json:"name,omitempty"`
	DisplayName string    `json:"displayName,omitempty"`
	RemovedAt   time.Time `json:"removedAt"`
}

type KubernetesNode struct {
	UID                     string   `json:"uid"`
	Name                    string   `json:"name"`
	MachineID               string   `json:"machineId,omitempty"`
	SystemUUID              string   `json:"systemUuid,omitempty"`
	Ready                   bool     `json:"ready"`
	Unschedulable           bool     `json:"unschedulable,omitempty"`
	KubeletVersion          string   `json:"kubeletVersion,omitempty"`
	ContainerRuntimeVersion string   `json:"containerRuntimeVersion,omitempty"`
	OSImage                 string   `json:"osImage,omitempty"`
	KernelVersion           string   `json:"kernelVersion,omitempty"`
	Architecture            string   `json:"architecture,omitempty"`
	CapacityCPU             int64    `json:"capacityCpuCores,omitempty"`
	CapacityMemoryBytes     int64    `json:"capacityMemoryBytes,omitempty"`
	CapacityPods            int64    `json:"capacityPods,omitempty"`
	AllocCPU                int64    `json:"allocatableCpuCores,omitempty"`
	AllocMemoryBytes        int64    `json:"allocatableMemoryBytes,omitempty"`
	AllocPods               int64    `json:"allocatablePods,omitempty"`
	UsageCPUMilliCores      int64    `json:"usageCpuMilliCores,omitempty"`
	UsageMemoryBytes        int64    `json:"usageMemoryBytes,omitempty"`
	UsageCPUPercent         float64  `json:"usageCpuPercent,omitempty"`
	UsageMemoryPercent      float64  `json:"usageMemoryPercent,omitempty"`
	Roles                   []string `json:"roles,omitempty"`
}

func (n KubernetesNode) NormalizeCollections() KubernetesNode {
	if n.Roles == nil {
		n.Roles = []string{}
	}
	return n
}

type KubernetesPod struct {
	UID                           string                   `json:"uid"`
	Name                          string                   `json:"name"`
	Namespace                     string                   `json:"namespace"`
	NodeName                      string                   `json:"nodeName,omitempty"`
	Phase                         string                   `json:"phase,omitempty"`
	Reason                        string                   `json:"reason,omitempty"`
	Message                       string                   `json:"message,omitempty"`
	QoSClass                      string                   `json:"qosClass,omitempty"`
	CreatedAt                     time.Time                `json:"createdAt,omitempty"`
	StartTime                     *time.Time               `json:"startTime,omitempty"`
	Restarts                      int                      `json:"restarts,omitempty"`
	UsageCPUMilliCores            int                      `json:"usageCpuMilliCores,omitempty"`
	UsageMemoryBytes              int64                    `json:"usageMemoryBytes,omitempty"`
	UsageCPUPercent               float64                  `json:"usageCpuPercent,omitempty"`
	UsageMemoryPercent            float64                  `json:"usageMemoryPercent,omitempty"`
	NetworkRxBytes                int64                    `json:"networkRxBytes,omitempty"`
	NetworkTxBytes                int64                    `json:"networkTxBytes,omitempty"`
	NetInRate                     float64                  `json:"netInRate,omitempty"`
	NetOutRate                    float64                  `json:"netOutRate,omitempty"`
	EphemeralStorageUsedBytes     int64                    `json:"ephemeralStorageUsedBytes,omitempty"`
	EphemeralStorageCapacityBytes int64                    `json:"ephemeralStorageCapacityBytes,omitempty"`
	DiskUsagePercent              float64                  `json:"diskUsagePercent,omitempty"`
	Labels                        map[string]string        `json:"labels,omitempty"`
	OwnerKind                     string                   `json:"ownerKind,omitempty"`
	OwnerName                     string                   `json:"ownerName,omitempty"`
	Containers                    []KubernetesPodContainer `json:"containers,omitempty"`

	// A percentage of zero is usable only with an observed sample and
	// a known node denominator. These flags belong to this report only.
	UsageCPUPercentValid    bool `json:"-"`
	UsageMemoryPercentValid bool `json:"-"`
}

func (p KubernetesPod) NormalizeCollections() KubernetesPod {
	if p.Labels == nil {
		p.Labels = map[string]string{}
	}
	if p.Containers == nil {
		p.Containers = []KubernetesPodContainer{}
	}
	return p
}

type KubernetesPodContainer struct {
	Name         string `json:"name"`
	Image        string `json:"image,omitempty"`
	Ready        bool   `json:"ready"`
	RestartCount int32  `json:"restartCount,omitempty"`
	State        string `json:"state,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Message      string `json:"message,omitempty"`
}

type KubernetesDeployment struct {
	UID                string            `json:"uid"`
	Name               string            `json:"name"`
	Namespace          string            `json:"namespace"`
	CreatedAt          time.Time         `json:"createdAt,omitempty"`
	DesiredReplicas    int32             `json:"desiredReplicas,omitempty"`
	UpdatedReplicas    int32             `json:"updatedReplicas,omitempty"`
	ReadyReplicas      int32             `json:"readyReplicas,omitempty"`
	AvailableReplicas  int32             `json:"availableReplicas,omitempty"`
	ObservedGeneration int64             `json:"observedGeneration,omitempty"`
	Labels             map[string]string `json:"labels,omitempty"`
}

func (d KubernetesDeployment) NormalizeCollections() KubernetesDeployment {
	if d.Labels == nil {
		d.Labels = map[string]string{}
	}
	return d
}

type KubernetesReplicaSet struct {
	UID                  string            `json:"uid"`
	Name                 string            `json:"name"`
	Namespace            string            `json:"namespace"`
	DesiredReplicas      int32             `json:"desiredReplicas,omitempty"`
	ReadyReplicas        int32             `json:"readyReplicas,omitempty"`
	AvailableReplicas    int32             `json:"availableReplicas,omitempty"`
	FullyLabeledReplicas int32             `json:"fullyLabeledReplicas,omitempty"`
	ObservedGeneration   int64             `json:"observedGeneration,omitempty"`
	OwnerKind            string            `json:"ownerKind,omitempty"`
	OwnerName            string            `json:"ownerName,omitempty"`
	Labels               map[string]string `json:"labels,omitempty"`
}

func (r KubernetesReplicaSet) NormalizeCollections() KubernetesReplicaSet {
	if r.Labels == nil {
		r.Labels = map[string]string{}
	}
	return r
}

type KubernetesNamespace struct {
	UID       string            `json:"uid"`
	Name      string            `json:"name"`
	Phase     string            `json:"phase,omitempty"`
	CreatedAt time.Time         `json:"createdAt,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
}

func (n KubernetesNamespace) NormalizeCollections() KubernetesNamespace {
	if n.Labels == nil {
		n.Labels = map[string]string{}
	}
	return n
}

type KubernetesStatefulSet struct {
	UID               string            `json:"uid"`
	Name              string            `json:"name"`
	Namespace         string            `json:"namespace"`
	DesiredReplicas   int32             `json:"desiredReplicas,omitempty"`
	ReadyReplicas     int32             `json:"readyReplicas,omitempty"`
	CurrentReplicas   int32             `json:"currentReplicas,omitempty"`
	UpdatedReplicas   int32             `json:"updatedReplicas,omitempty"`
	AvailableReplicas int32             `json:"availableReplicas,omitempty"`
	ServiceName       string            `json:"serviceName,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
}

func (s KubernetesStatefulSet) NormalizeCollections() KubernetesStatefulSet {
	if s.Labels == nil {
		s.Labels = map[string]string{}
	}
	return s
}

type KubernetesDaemonSet struct {
	UID                    string            `json:"uid"`
	Name                   string            `json:"name"`
	Namespace              string            `json:"namespace"`
	DesiredNumberScheduled int32             `json:"desiredNumberScheduled,omitempty"`
	CurrentNumberScheduled int32             `json:"currentNumberScheduled,omitempty"`
	NumberReady            int32             `json:"numberReady,omitempty"`
	UpdatedNumberScheduled int32             `json:"updatedNumberScheduled,omitempty"`
	NumberAvailable        int32             `json:"numberAvailable,omitempty"`
	NumberUnavailable      int32             `json:"numberUnavailable,omitempty"`
	NumberMisscheduled     int32             `json:"numberMisscheduled,omitempty"`
	Labels                 map[string]string `json:"labels,omitempty"`
}

func (d KubernetesDaemonSet) NormalizeCollections() KubernetesDaemonSet {
	if d.Labels == nil {
		d.Labels = map[string]string{}
	}
	return d
}

type KubernetesService struct {
	UID         string                  `json:"uid"`
	Name        string                  `json:"name"`
	Namespace   string                  `json:"namespace"`
	ServiceType string                  `json:"type,omitempty"`
	ClusterIP   string                  `json:"clusterIp,omitempty"`
	ExternalIPs []string                `json:"externalIps,omitempty"`
	Ports       []KubernetesServicePort `json:"ports,omitempty"`
	Selector    map[string]string       `json:"selector,omitempty"`
	CreatedAt   time.Time               `json:"createdAt,omitempty"`
	Labels      map[string]string       `json:"labels,omitempty"`
}

func (s KubernetesService) NormalizeCollections() KubernetesService {
	if s.ExternalIPs == nil {
		s.ExternalIPs = []string{}
	}
	if s.Ports == nil {
		s.Ports = []KubernetesServicePort{}
	}
	if s.Selector == nil {
		s.Selector = map[string]string{}
	}
	if s.Labels == nil {
		s.Labels = map[string]string{}
	}
	return s
}

type KubernetesServicePort struct {
	Name       string `json:"name,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
	Port       int32  `json:"port,omitempty"`
	TargetPort string `json:"targetPort,omitempty"`
	NodePort   int32  `json:"nodePort,omitempty"`
}

type KubernetesJob struct {
	UID                string            `json:"uid"`
	Name               string            `json:"name"`
	Namespace          string            `json:"namespace"`
	DesiredCompletions int32             `json:"desiredCompletions,omitempty"`
	Succeeded          int32             `json:"succeeded,omitempty"`
	Failed             int32             `json:"failed,omitempty"`
	Active             int32             `json:"active,omitempty"`
	StartTime          *time.Time        `json:"startTime,omitempty"`
	CompletionTime     *time.Time        `json:"completionTime,omitempty"`
	Labels             map[string]string `json:"labels,omitempty"`
}

func (j KubernetesJob) NormalizeCollections() KubernetesJob {
	if j.Labels == nil {
		j.Labels = map[string]string{}
	}
	return j
}

type KubernetesCronJob struct {
	UID                string            `json:"uid"`
	Name               string            `json:"name"`
	Namespace          string            `json:"namespace"`
	Schedule           string            `json:"schedule,omitempty"`
	Suspend            bool              `json:"suspend,omitempty"`
	Active             int               `json:"active,omitempty"`
	LastScheduleTime   *time.Time        `json:"lastScheduleTime,omitempty"`
	LastSuccessfulTime *time.Time        `json:"lastSuccessfulTime,omitempty"`
	Labels             map[string]string `json:"labels,omitempty"`
}

func (j KubernetesCronJob) NormalizeCollections() KubernetesCronJob {
	if j.Labels == nil {
		j.Labels = map[string]string{}
	}
	return j
}

type KubernetesIngress struct {
	UID          string            `json:"uid"`
	Name         string            `json:"name"`
	Namespace    string            `json:"namespace"`
	ClassName    string            `json:"className,omitempty"`
	Hosts        []string          `json:"hosts,omitempty"`
	ServiceNames []string          `json:"serviceNames,omitempty"`
	Addresses    []string          `json:"addresses,omitempty"`
	CreatedAt    time.Time         `json:"createdAt,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
}

func (i KubernetesIngress) NormalizeCollections() KubernetesIngress {
	if i.Hosts == nil {
		i.Hosts = []string{}
	}
	if i.ServiceNames == nil {
		i.ServiceNames = []string{}
	}
	if i.Addresses == nil {
		i.Addresses = []string{}
	}
	if i.Labels == nil {
		i.Labels = map[string]string{}
	}
	return i
}

type KubernetesEndpointSlice struct {
	UID                string                   `json:"uid"`
	Name               string                   `json:"name"`
	Namespace          string                   `json:"namespace"`
	AddressType        string                   `json:"addressType,omitempty"`
	ServiceName        string                   `json:"serviceName,omitempty"`
	Ports              []KubernetesEndpointPort `json:"ports,omitempty"`
	EndpointCount      int                      `json:"endpointCount,omitempty"`
	ReadyEndpointCount int                      `json:"readyEndpointCount,omitempty"`
	CreatedAt          time.Time                `json:"createdAt,omitempty"`
	Labels             map[string]string        `json:"labels,omitempty"`
}

func (e KubernetesEndpointSlice) NormalizeCollections() KubernetesEndpointSlice {
	if e.Ports == nil {
		e.Ports = []KubernetesEndpointPort{}
	}
	if e.Labels == nil {
		e.Labels = map[string]string{}
	}
	return e
}

type KubernetesEndpointPort struct {
	Name        string `json:"name,omitempty"`
	Protocol    string `json:"protocol,omitempty"`
	Port        int32  `json:"port,omitempty"`
	AppProtocol string `json:"appProtocol,omitempty"`
}

type KubernetesNetworkPolicy struct {
	UID              string            `json:"uid"`
	Name             string            `json:"name"`
	Namespace        string            `json:"namespace"`
	PolicyTypes      []string          `json:"policyTypes,omitempty"`
	IngressRuleCount int               `json:"ingressRuleCount,omitempty"`
	EgressRuleCount  int               `json:"egressRuleCount,omitempty"`
	CreatedAt        time.Time         `json:"createdAt,omitempty"`
	Labels           map[string]string `json:"labels,omitempty"`
}

func (n KubernetesNetworkPolicy) NormalizeCollections() KubernetesNetworkPolicy {
	if n.PolicyTypes == nil {
		n.PolicyTypes = []string{}
	}
	if n.Labels == nil {
		n.Labels = map[string]string{}
	}
	return n
}

type KubernetesPersistentVolume struct {
	UID            string            `json:"uid"`
	Name           string            `json:"name"`
	Phase          string            `json:"phase,omitempty"`
	StorageClass   string            `json:"storageClass,omitempty"`
	CapacityBytes  int64             `json:"capacityBytes,omitempty"`
	AccessModes    []string          `json:"accessModes,omitempty"`
	ReclaimPolicy  string            `json:"reclaimPolicy,omitempty"`
	ClaimNamespace string            `json:"claimNamespace,omitempty"`
	ClaimName      string            `json:"claimName,omitempty"`
	CreatedAt      time.Time         `json:"createdAt,omitempty"`
	Labels         map[string]string `json:"labels,omitempty"`
}

func (p KubernetesPersistentVolume) NormalizeCollections() KubernetesPersistentVolume {
	if p.AccessModes == nil {
		p.AccessModes = []string{}
	}
	if p.Labels == nil {
		p.Labels = map[string]string{}
	}
	return p
}

type KubernetesPersistentVolumeClaim struct {
	UID            string            `json:"uid"`
	Name           string            `json:"name"`
	Namespace      string            `json:"namespace"`
	Phase          string            `json:"phase,omitempty"`
	StorageClass   string            `json:"storageClass,omitempty"`
	RequestedBytes int64             `json:"requestedBytes,omitempty"`
	CapacityBytes  int64             `json:"capacityBytes,omitempty"`
	AccessModes    []string          `json:"accessModes,omitempty"`
	VolumeName     string            `json:"volumeName,omitempty"`
	CreatedAt      time.Time         `json:"createdAt,omitempty"`
	Labels         map[string]string `json:"labels,omitempty"`
}

func (p KubernetesPersistentVolumeClaim) NormalizeCollections() KubernetesPersistentVolumeClaim {
	if p.AccessModes == nil {
		p.AccessModes = []string{}
	}
	if p.Labels == nil {
		p.Labels = map[string]string{}
	}
	return p
}

type KubernetesStorageClass struct {
	UID                  string            `json:"uid"`
	Name                 string            `json:"name"`
	Provisioner          string            `json:"provisioner,omitempty"`
	ReclaimPolicy        string            `json:"reclaimPolicy,omitempty"`
	VolumeBindingMode    string            `json:"volumeBindingMode,omitempty"`
	AllowVolumeExpansion *bool             `json:"allowVolumeExpansion,omitempty"`
	ParameterKeys        []string          `json:"parameterKeys,omitempty"`
	CreatedAt            time.Time         `json:"createdAt,omitempty"`
	Labels               map[string]string `json:"labels,omitempty"`
}

func (s KubernetesStorageClass) NormalizeCollections() KubernetesStorageClass {
	if s.ParameterKeys == nil {
		s.ParameterKeys = []string{}
	}
	if s.Labels == nil {
		s.Labels = map[string]string{}
	}
	return s
}

type KubernetesConfigMap struct {
	UID            string            `json:"uid"`
	Name           string            `json:"name"`
	Namespace      string            `json:"namespace"`
	DataKeys       []string          `json:"dataKeys,omitempty"`
	BinaryDataKeys []string          `json:"binaryDataKeys,omitempty"`
	Immutable      bool              `json:"immutable,omitempty"`
	MetadataOnly   bool              `json:"metadataOnly,omitempty"`
	CreatedAt      time.Time         `json:"createdAt,omitempty"`
	Labels         map[string]string `json:"labels,omitempty"`
}

func (c KubernetesConfigMap) NormalizeCollections() KubernetesConfigMap {
	if c.DataKeys == nil {
		c.DataKeys = []string{}
	}
	if c.BinaryDataKeys == nil {
		c.BinaryDataKeys = []string{}
	}
	if c.Labels == nil {
		c.Labels = map[string]string{}
	}
	return c
}

type KubernetesSecret struct {
	UID          string            `json:"uid"`
	Name         string            `json:"name"`
	Namespace    string            `json:"namespace"`
	Type         string            `json:"type,omitempty"`
	DataKeys     []string          `json:"dataKeys,omitempty"`
	Immutable    bool              `json:"immutable,omitempty"`
	MetadataOnly bool              `json:"metadataOnly,omitempty"`
	CreatedAt    time.Time         `json:"createdAt,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
}

func (s KubernetesSecret) NormalizeCollections() KubernetesSecret {
	if s.DataKeys == nil {
		s.DataKeys = []string{}
	}
	if s.Labels == nil {
		s.Labels = map[string]string{}
	}
	return s
}

type KubernetesServiceAccount struct {
	UID                          string            `json:"uid"`
	Name                         string            `json:"name"`
	Namespace                    string            `json:"namespace"`
	AutomountServiceAccountToken *bool             `json:"automountServiceAccountToken,omitempty"`
	SecretCount                  int               `json:"secretCount,omitempty"`
	ImagePullSecrets             []string          `json:"imagePullSecrets,omitempty"`
	CreatedAt                    time.Time         `json:"createdAt,omitempty"`
	Labels                       map[string]string `json:"labels,omitempty"`
}

func (s KubernetesServiceAccount) NormalizeCollections() KubernetesServiceAccount {
	if s.ImagePullSecrets == nil {
		s.ImagePullSecrets = []string{}
	}
	if s.Labels == nil {
		s.Labels = map[string]string{}
	}
	return s
}

// KubernetesRole mirrors the agent's namespaced RBAC Role contract. Full
// PolicyRule contents are deliberately not propagated so Pulse stays a
// "what permissions exist where" surface, not an RBAC enumeration tool.
type KubernetesRole struct {
	UID       string            `json:"uid"`
	Name      string            `json:"name"`
	Namespace string            `json:"namespace"`
	RuleCount int               `json:"ruleCount,omitempty"`
	CreatedAt time.Time         `json:"createdAt,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
}

func (r KubernetesRole) NormalizeCollections() KubernetesRole {
	if r.Labels == nil {
		r.Labels = map[string]string{}
	}
	return r
}

// KubernetesClusterRole mirrors the agent's cluster-scoped RBAC ClusterRole
// contract. See KubernetesRole for the rule-count rationale.
type KubernetesClusterRole struct {
	UID               string            `json:"uid"`
	Name              string            `json:"name"`
	RuleCount         int               `json:"ruleCount,omitempty"`
	AggregationLabels map[string]string `json:"aggregationLabels,omitempty"`
	CreatedAt         time.Time         `json:"createdAt,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
}

func (r KubernetesClusterRole) NormalizeCollections() KubernetesClusterRole {
	if r.AggregationLabels == nil {
		r.AggregationLabels = map[string]string{}
	}
	if r.Labels == nil {
		r.Labels = map[string]string{}
	}
	return r
}

// KubernetesRoleBinding mirrors the agent's namespaced RBAC RoleBinding.
// SubjectKinds is the distinct, sorted set of subject Kinds bound by this
// rule (User / Group / ServiceAccount); individual subject names are not
// reported.
type KubernetesRoleBinding struct {
	UID          string            `json:"uid"`
	Name         string            `json:"name"`
	Namespace    string            `json:"namespace"`
	RoleKind     string            `json:"roleKind"`
	RoleName     string            `json:"roleName"`
	SubjectCount int               `json:"subjectCount,omitempty"`
	SubjectKinds []string          `json:"subjectKinds,omitempty"`
	CreatedAt    time.Time         `json:"createdAt,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
}

func (b KubernetesRoleBinding) NormalizeCollections() KubernetesRoleBinding {
	if b.SubjectKinds == nil {
		b.SubjectKinds = []string{}
	}
	if b.Labels == nil {
		b.Labels = map[string]string{}
	}
	return b
}

// KubernetesClusterRoleBinding mirrors the agent's cluster-scoped RBAC
// ClusterRoleBinding. See KubernetesRoleBinding for the subject-kinds rationale.
type KubernetesClusterRoleBinding struct {
	UID          string            `json:"uid"`
	Name         string            `json:"name"`
	RoleKind     string            `json:"roleKind"`
	RoleName     string            `json:"roleName"`
	SubjectCount int               `json:"subjectCount,omitempty"`
	SubjectKinds []string          `json:"subjectKinds,omitempty"`
	CreatedAt    time.Time         `json:"createdAt,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
}

func (b KubernetesClusterRoleBinding) NormalizeCollections() KubernetesClusterRoleBinding {
	if b.SubjectKinds == nil {
		b.SubjectKinds = []string{}
	}
	if b.Labels == nil {
		b.Labels = map[string]string{}
	}
	return b
}

type KubernetesResourceQuota struct {
	UID       string            `json:"uid"`
	Name      string            `json:"name"`
	Namespace string            `json:"namespace"`
	Hard      map[string]string `json:"hard,omitempty"`
	Used      map[string]string `json:"used,omitempty"`
	CreatedAt time.Time         `json:"createdAt,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
}

func (q KubernetesResourceQuota) NormalizeCollections() KubernetesResourceQuota {
	if q.Hard == nil {
		q.Hard = map[string]string{}
	}
	if q.Used == nil {
		q.Used = map[string]string{}
	}
	if q.Labels == nil {
		q.Labels = map[string]string{}
	}
	return q
}

type KubernetesLimitRange struct {
	UID        string            `json:"uid"`
	Name       string            `json:"name"`
	Namespace  string            `json:"namespace"`
	LimitTypes []string          `json:"limitTypes,omitempty"`
	CreatedAt  time.Time         `json:"createdAt,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
}

func (l KubernetesLimitRange) NormalizeCollections() KubernetesLimitRange {
	if l.LimitTypes == nil {
		l.LimitTypes = []string{}
	}
	if l.Labels == nil {
		l.Labels = map[string]string{}
	}
	return l
}

type KubernetesPodDisruptionBudget struct {
	UID                string            `json:"uid"`
	Name               string            `json:"name"`
	Namespace          string            `json:"namespace"`
	MinAvailable       string            `json:"minAvailable,omitempty"`
	MaxUnavailable     string            `json:"maxUnavailable,omitempty"`
	DesiredHealthy     int32             `json:"desiredHealthy,omitempty"`
	CurrentHealthy     int32             `json:"currentHealthy,omitempty"`
	DisruptionsAllowed int32             `json:"disruptionsAllowed,omitempty"`
	ExpectedPods       int32             `json:"expectedPods,omitempty"`
	CreatedAt          time.Time         `json:"createdAt,omitempty"`
	Labels             map[string]string `json:"labels,omitempty"`
}

func (p KubernetesPodDisruptionBudget) NormalizeCollections() KubernetesPodDisruptionBudget {
	if p.Labels == nil {
		p.Labels = map[string]string{}
	}
	return p
}

type KubernetesHorizontalPodAutoscaler struct {
	UID             string            `json:"uid"`
	Name            string            `json:"name"`
	Namespace       string            `json:"namespace"`
	TargetKind      string            `json:"targetKind,omitempty"`
	TargetName      string            `json:"targetName,omitempty"`
	MinReplicas     int32             `json:"minReplicas,omitempty"`
	MaxReplicas     int32             `json:"maxReplicas,omitempty"`
	CurrentReplicas int32             `json:"currentReplicas,omitempty"`
	DesiredReplicas int32             `json:"desiredReplicas,omitempty"`
	MetricTypes     []string          `json:"metricTypes,omitempty"`
	CreatedAt       time.Time         `json:"createdAt,omitempty"`
	Labels          map[string]string `json:"labels,omitempty"`
}

func (h KubernetesHorizontalPodAutoscaler) NormalizeCollections() KubernetesHorizontalPodAutoscaler {
	if h.MetricTypes == nil {
		h.MetricTypes = []string{}
	}
	if h.Labels == nil {
		h.Labels = map[string]string{}
	}
	return h
}

type KubernetesEvent struct {
	UID          string     `json:"uid"`
	Name         string     `json:"name"`
	Namespace    string     `json:"namespace,omitempty"`
	EventType    string     `json:"type,omitempty"`
	Reason       string     `json:"reason,omitempty"`
	Message      string     `json:"message,omitempty"`
	InvolvedKind string     `json:"involvedKind,omitempty"`
	InvolvedName string     `json:"involvedName,omitempty"`
	Count        int32      `json:"count,omitempty"`
	FirstSeen    *time.Time `json:"firstSeen,omitempty"`
	LastSeen     *time.Time `json:"lastSeen,omitempty"`
	EventTime    *time.Time `json:"eventTime,omitempty"`
}

// DockerService summarises a Docker Swarm service.
type DockerService struct {
	ID             string               `json:"id"`
	Name           string               `json:"name"`
	Stack          string               `json:"stack,omitempty"`
	Image          string               `json:"image,omitempty"`
	Mode           string               `json:"mode,omitempty"`
	DesiredTasks   int                  `json:"desiredTasks,omitempty"`
	RunningTasks   int                  `json:"runningTasks,omitempty"`
	CompletedTasks int                  `json:"completedTasks,omitempty"`
	UpdateStatus   *DockerServiceUpdate `json:"updateStatus,omitempty"`
	Labels         map[string]string    `json:"labels,omitempty"`
	EndpointPorts  []DockerServicePort  `json:"endpointPorts,omitempty"`
	CreatedAt      *time.Time           `json:"createdAt,omitempty"`
	UpdatedAt      *time.Time           `json:"updatedAt,omitempty"`
}

func (s DockerService) NormalizeCollections() DockerService {
	if s.Labels == nil {
		s.Labels = map[string]string{}
	}
	if s.EndpointPorts == nil {
		s.EndpointPorts = []DockerServicePort{}
	}
	return s
}

// DockerServicePort describes a published service port.
type DockerServicePort struct {
	Name          string `json:"name,omitempty"`
	Protocol      string `json:"protocol,omitempty"`
	TargetPort    uint32 `json:"targetPort,omitempty"`
	PublishedPort uint32 `json:"publishedPort,omitempty"`
	PublishMode   string `json:"publishMode,omitempty"`
}

// DockerServiceUpdate captures service update progress.
type DockerServiceUpdate struct {
	State       string     `json:"state,omitempty"`
	Message     string     `json:"message,omitempty"`
	CompletedAt *time.Time `json:"completedAt,omitempty"`
}

// DockerTask summarises a Swarm task.
type DockerTask struct {
	ID            string     `json:"id"`
	ServiceID     string     `json:"serviceId,omitempty"`
	ServiceName   string     `json:"serviceName,omitempty"`
	Slot          int        `json:"slot,omitempty"`
	NodeID        string     `json:"nodeId,omitempty"`
	NodeName      string     `json:"nodeName,omitempty"`
	DesiredState  string     `json:"desiredState,omitempty"`
	CurrentState  string     `json:"currentState,omitempty"`
	Error         string     `json:"error,omitempty"`
	Message       string     `json:"message,omitempty"`
	ContainerID   string     `json:"containerId,omitempty"`
	ContainerName string     `json:"containerName,omitempty"`
	CreatedAt     time.Time  `json:"createdAt,omitempty"`
	UpdatedAt     *time.Time `json:"updatedAt,omitempty"`
	StartedAt     *time.Time `json:"startedAt,omitempty"`
	CompletedAt   *time.Time `json:"completedAt,omitempty"`
}

// DockerNode summarises a Docker Swarm node.
type DockerNode struct {
	ID                  string            `json:"id"`
	Hostname            string            `json:"hostname,omitempty"`
	Role                string            `json:"role,omitempty"`
	Availability        string            `json:"availability,omitempty"`
	State               string            `json:"state,omitempty"`
	Message             string            `json:"message,omitempty"`
	Address             string            `json:"address,omitempty"`
	ManagerReachability string            `json:"managerReachability,omitempty"`
	ManagerAddress      string            `json:"managerAddress,omitempty"`
	Leader              bool              `json:"leader,omitempty"`
	EngineVersion       string            `json:"engineVersion,omitempty"`
	OS                  string            `json:"os,omitempty"`
	Architecture        string            `json:"architecture,omitempty"`
	NanoCPUs            int64             `json:"nanoCpus,omitempty"`
	MemoryBytes         int64             `json:"memoryBytes,omitempty"`
	Labels              map[string]string `json:"labels,omitempty"`
	EngineLabels        map[string]string `json:"engineLabels,omitempty"`
	CreatedAt           time.Time         `json:"createdAt,omitempty"`
	UpdatedAt           *time.Time        `json:"updatedAt,omitempty"`
}

func (n DockerNode) NormalizeCollections() DockerNode {
	if n.Labels == nil {
		n.Labels = map[string]string{}
	}
	if n.EngineLabels == nil {
		n.EngineLabels = map[string]string{}
	}
	return n
}

// DockerSecret summarises Docker Swarm secret metadata.
type DockerSecret struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Labels           map[string]string `json:"labels,omitempty"`
	DriverName       string            `json:"driverName,omitempty"`
	TemplatingDriver string            `json:"templatingDriver,omitempty"`
	CreatedAt        time.Time         `json:"createdAt,omitempty"`
	UpdatedAt        *time.Time        `json:"updatedAt,omitempty"`
}

func (s DockerSecret) NormalizeCollections() DockerSecret {
	if s.Labels == nil {
		s.Labels = map[string]string{}
	}
	return s
}

// DockerConfig summarises Docker Swarm config metadata.
type DockerConfig struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Labels           map[string]string `json:"labels,omitempty"`
	TemplatingDriver string            `json:"templatingDriver,omitempty"`
	CreatedAt        time.Time         `json:"createdAt,omitempty"`
	UpdatedAt        *time.Time        `json:"updatedAt,omitempty"`
}

func (c DockerConfig) NormalizeCollections() DockerConfig {
	if c.Labels == nil {
		c.Labels = map[string]string{}
	}
	return c
}

// DockerSwarmInfo captures node-level swarm metadata.
type DockerSwarmInfo struct {
	NodeID           string `json:"nodeId,omitempty"`
	NodeRole         string `json:"nodeRole,omitempty"`
	LocalState       string `json:"localState,omitempty"`
	ControlAvailable bool   `json:"controlAvailable,omitempty"`
	ClusterID        string `json:"clusterId,omitempty"`
	ClusterName      string `json:"clusterName,omitempty"`
	Scope            string `json:"scope,omitempty"`
	Error            string `json:"error,omitempty"`
}

// DockerHostCommandStatus tracks the lifecycle of a control command issued to a Docker host.
type DockerHostCommandStatus struct {
	ID             string     `json:"id"`
	Type           string     `json:"type"`
	Status         string     `json:"status"`
	Message        string     `json:"message,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	DispatchedAt   *time.Time `json:"dispatchedAt,omitempty"`
	AcknowledgedAt *time.Time `json:"acknowledgedAt,omitempty"`
	CompletedAt    *time.Time `json:"completedAt,omitempty"`
	FailedAt       *time.Time `json:"failedAt,omitempty"`
	FailureReason  string     `json:"failureReason,omitempty"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
}

// Storage represents a storage resource
type Storage struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Node      string    `json:"node"`
	Instance  string    `json:"instance"`
	Nodes     []string  `json:"nodes,omitempty"`
	NodeIDs   []string  `json:"nodeIds,omitempty"`
	AliasIDs  []string  `json:"aliasIds,omitempty"`
	NodeCount int       `json:"nodeCount,omitempty"`
	Type      string    `json:"type"`
	Status    string    `json:"status"`
	Pool      string    `json:"pool,omitempty"`
	Path      string    `json:"path,omitempty"`
	Total     int64     `json:"total"`
	Used      int64     `json:"used"`
	Free      int64     `json:"free"`
	Usage     float64   `json:"usage"`
	Content   string    `json:"content"`
	Shared    bool      `json:"shared"`
	Enabled   bool      `json:"enabled"`
	Active    bool      `json:"active"`
	LastSeen  time.Time `json:"lastSeen,omitzero"` // when the owning poller last delivered this entry; zero = never seen
	ZFSPool   *ZFSPool  `json:"zfsPool,omitempty"` // ZFS pool details if this is ZFS storage
	ZFSUnread bool      `json:"-"`                 // the node's ZFS pools could not be read, so ZFSPool says nothing about their health
	// CephSource is the CephCluster.Source of a Ceph pool, empty for any other
	// storage. An agent's pool has a hostname in Instance, not a connection.
	CephSource string `json:"-"`
}

func CephPoolStorageID(instanceName, poolName string) string {
	instance := strings.TrimSpace(instanceName)
	if instance == "" {
		instance = "ceph"
	}
	name := strings.TrimSpace(poolName)
	if name == "" {
		name = "pool"
	}
	return fmt.Sprintf("%s-ceph-pool-%s", instance, name)
}

func CephPoolStorageAliasIDs(instanceName, poolName string, instanceAliases ...string) []string {
	canonicalID := CephPoolStorageID(instanceName, poolName)
	aliases := make([]string, 0, len(instanceAliases)+2)
	for _, instance := range append([]string{instanceName}, instanceAliases...) {
		instance = strings.TrimSpace(instance)
		if instance == "" {
			continue
		}
		candidates := []string{instance}
		if strings.HasPrefix(instance, "agent:") {
			if unprefixed := strings.TrimSpace(strings.TrimPrefix(instance, "agent:")); unprefixed != "" {
				candidates = append(candidates, unprefixed)
			}
		} else {
			candidates = append(candidates, "agent:"+instance)
		}
		for _, candidate := range candidates {
			aliasID := CephPoolStorageID(candidate, poolName)
			if aliasID == canonicalID || containsString(aliases, aliasID) {
				continue
			}
			aliases = append(aliases, aliasID)
		}
	}
	return aliases
}

func StorageFromCephPool(cluster CephCluster, pool CephPool) Storage {
	name := strings.TrimSpace(pool.Name)
	if name == "" {
		name = fmt.Sprintf("pool-%d", pool.ID)
	}
	total := pool.StoredBytes + pool.AvailableBytes
	free := pool.AvailableBytes
	if free < 0 {
		free = 0
	}
	usage := pool.PercentUsed
	if usage == 0 && total > 0 && pool.StoredBytes > 0 {
		usage = (float64(pool.StoredBytes) / float64(total)) * 100
	}

	return Storage{
		ID:       CephPoolStorageID(cluster.Instance, name),
		Name:     name,
		Node:     "cluster",
		Instance: cluster.Instance,
		AliasIDs: CephPoolStorageAliasIDs(cluster.Instance, name, cluster.InstanceAliases...),
		Type:     "ceph",
		// The cluster's health is its own alert. HEALTH_ERR, such as a missing
		// manager, does not say that this pool cannot be used.
		Status:   "available",
		Pool:     name,
		Total:    total,
		Used:     pool.StoredBytes,
		Free:     free,
		Usage:    usage,
		Content:  "ceph",
		Shared:   true,
		Enabled:  true,
		Active:   true,
		LastSeen: cluster.LastUpdated,

		CephSource: normalizeCephClusterSource(cluster.Source, cluster.Instance, ""),
	}
}

func CephPoolStorage(cluster CephCluster) []Storage {
	if len(cluster.Pools) == 0 {
		return nil
	}
	out := make([]Storage, 0, len(cluster.Pools))
	for _, pool := range cluster.Pools {
		out = append(out, StorageFromCephPool(cluster, pool))
	}
	return out
}

func (s Storage) NormalizeCollections() Storage {
	if s.Nodes == nil {
		s.Nodes = []string{}
	}
	if s.NodeIDs == nil {
		s.NodeIDs = []string{}
	}
	if s.ZFSPool != nil {
		pool := s.ZFSPool.NormalizeCollections()
		s.ZFSPool = &pool
	}
	return s
}

// ZFSPool represents a ZFS pool with health and error information
type ZFSPool struct {
	Name           string       `json:"name"`
	State          string       `json:"state"`  // ONLINE, DEGRADED, FAULTED, OFFLINE, REMOVED, UNAVAIL
	Status         string       `json:"status"` // Healthy, Degraded, Faulted, etc.
	Scan           string       `json:"scan"`   // Current scan status (scrub, resilver, none)
	ScanDetails    *ZFSScan     `json:"scanDetails,omitempty"`
	ReadErrors     int64        `json:"readErrors"`
	WriteErrors    int64        `json:"writeErrors"`
	ChecksumErrors int64        `json:"checksumErrors"`
	Devices        []ZFSDevice  `json:"devices"`
	Datasets       []ZFSDataset `json:"datasets,omitempty"`
	// DetailsRead says that the error counts and devices were really read. A
	// healthy pool can have neither a status nor a scan line.
	DetailsRead bool `json:"-"`
	// DataErrors counts damaged files or blocks in the pool's error log. It can
	// be above 0 while the pool is ONLINE and every device counter reads 0.
	DataErrors int64 `json:"dataErrors,omitempty"`
	// DataErrorsRead records that the pool's data-error log line was explicitly
	// parsed (either a damage count or an explicit zero/no-errors reading).
	DataErrorsRead bool `json:"-"`
}

func (p ZFSPool) NormalizeCollections() ZFSPool {
	if p.Devices == nil {
		p.Devices = []ZFSDevice{}
	}
	return p
}

// ZFSDataset is the read-only dataset capacity projection reported by a linked
// host agent and attached to the provider-owned pool.
type ZFSDataset struct {
	Name            string `json:"name"`
	Type            string `json:"type,omitempty"`
	Mountpoint      string `json:"mountpoint,omitempty"`
	UsedBytes       int64  `json:"usedBytes,omitempty"`
	AvailableBytes  int64  `json:"availableBytes,omitempty"`
	ReferencedBytes int64  `json:"referencedBytes,omitempty"`
}

type HostZFSPool struct {
	Name     string       `json:"name"`
	Datasets []ZFSDataset `json:"datasets"`
}

func (p HostZFSPool) NormalizeCollections() HostZFSPool {
	if p.Datasets == nil {
		p.Datasets = []ZFSDataset{}
	}
	return p
}

// ZFSScan is the provider-native scrub or resilver observation for a pool.
// The legacy Scan string remains for compact consumers, while this shape keeps
// progress, terminal errors, and lifecycle timestamps machine-readable.
type ZFSScan struct {
	Function              string     `json:"function,omitempty"`
	State                 string     `json:"state,omitempty"`
	Percentage            float64    `json:"percentage,omitempty"`
	Errors                int64      `json:"errors,omitempty"`
	BytesExamined         int64      `json:"bytesExamined,omitempty"`
	BytesToProcess        int64      `json:"bytesToProcess,omitempty"`
	TotalSecondsRemaining int64      `json:"totalSecondsRemaining,omitempty"`
	StartedAt             *time.Time `json:"startedAt,omitempty"`
	EndedAt               *time.Time `json:"endedAt,omitempty"`
}

// ZFSDevice represents a device in a ZFS pool
type ZFSDevice struct {
	Name           string `json:"name"`
	Type           string `json:"type"` // disk, mirror, raidz, raidz2, raidz3, spare, log, cache, special, special-group
	Role           string `json:"role,omitempty"`
	Parent         string `json:"parent,omitempty"`
	GUID           string `json:"guid,omitempty"`
	Disk           string `json:"disk,omitempty"`
	Path           string `json:"path,omitempty"`
	State          string `json:"state"` // ONLINE, DEGRADED, FAULTED, OFFLINE, REMOVED, UNAVAIL
	ReadErrors     int64  `json:"readErrors"`
	WriteErrors    int64  `json:"writeErrors"`
	ChecksumErrors int64  `json:"checksumErrors"`
	Missing        bool   `json:"missing,omitempty"`
	Message        string `json:"message,omitempty"` // Additional message provided by Proxmox (if any)
}

// CephCluster represents the health and capacity information for a Ceph cluster
type CephCluster struct {
	ID              string              `json:"id"`
	Instance        string              `json:"instance"`
	InstanceAliases []string            `json:"instanceAliases,omitempty"`
	Source          string              `json:"source,omitempty"`
	Name            string              `json:"name"`
	FSID            string              `json:"fsid,omitempty"`
	Health          string              `json:"health"`
	HealthMessage   string              `json:"healthMessage,omitempty"`
	HealthChecks    []CephHealthCheck   `json:"healthChecks,omitempty"`
	TotalBytes      int64               `json:"totalBytes"`
	UsedBytes       int64               `json:"usedBytes"`
	AvailableBytes  int64               `json:"availableBytes"`
	UsagePercent    float64             `json:"usagePercent"`
	NumMons         int                 `json:"numMons"`
	NumMgrs         int                 `json:"numMgrs"`
	NumOSDs         int                 `json:"numOsds"`
	NumOSDsUp       int                 `json:"numOsdsUp"`
	NumOSDsIn       int                 `json:"numOsdsIn"`
	NumPGs          int                 `json:"numPGs"`
	Pools           []CephPool          `json:"pools,omitempty"`
	Services        []CephServiceStatus `json:"services,omitempty"`
	LastUpdated     time.Time           `json:"lastUpdated"`
}

func (c CephCluster) NormalizeCollections() CephCluster {
	if c.InstanceAliases == nil {
		c.InstanceAliases = []string{}
	}
	if c.Pools == nil {
		c.Pools = []CephPool{}
	}
	if c.HealthChecks == nil {
		c.HealthChecks = []CephHealthCheck{}
	}
	if c.Services == nil {
		c.Services = []CephServiceStatus{}
	}
	return c
}

// CephHealthCheck preserves one native Ceph health-check code and its
// operator-facing evidence without inferring a ZFS device or pool fault.
type CephHealthCheck struct {
	Code     string `json:"code"`
	Severity string `json:"severity,omitempty"`
	Summary  string `json:"summary,omitempty"`
}

// CephPool represents usage statistics for a Ceph pool
type CephPool struct {
	ID             int     `json:"id"`
	Name           string  `json:"name"`
	StoredBytes    int64   `json:"storedBytes"`
	AvailableBytes int64   `json:"availableBytes"`
	Objects        int64   `json:"objects"`
	PercentUsed    float64 `json:"percentUsed"`
}

// CephServiceStatus summarises daemon health for a Ceph service type (e.g. mon, mgr)
type CephServiceStatus struct {
	Type    string `json:"type"`
	Running int    `json:"running"`
	Total   int    `json:"total"`
	Message string `json:"message,omitempty"`
}

// PhysicalDisk represents a physical disk on a node
type PhysicalDisk struct {
	ID                     string                          `json:"id"` // "{instance}-{node}-{devpath}"
	Node                   string                          `json:"node"`
	Instance               string                          `json:"instance"`
	DevPath                string                          `json:"devPath"` // /dev/nvme0n1, /dev/sda
	Model                  string                          `json:"model"`
	Vendor                 string                          `json:"vendor,omitempty"`
	Serial                 string                          `json:"serial"`
	WWN                    string                          `json:"wwn"`                  // World Wide Name
	Type                   string                          `json:"type"`                 // nvme, sata, sas
	Controller             string                          `json:"controller,omitempty"` // Controller association when reported
	Target                 string                          `json:"target,omitempty"`     // Controller target/HCTL when reported
	Size                   int64                           `json:"size"`                 // bytes
	Health                 string                          `json:"health"`               // PASSED, FAILED, UNKNOWN
	Wearout                int                             `json:"wearout"`              // SSD wear metric from Proxmox (0-100, -1 when unavailable)
	Temperature            int                             `json:"temperature"`          // Celsius (if available)
	RPM                    int                             `json:"rpm"`                  // 0 for SSDs
	Used                   string                          `json:"used"`                 // Filesystem or partition usage
	StorageGroup           string                          `json:"storageGroup"`         // Pool/VG/array this disk belongs to (e.g. ZFS pool name); empty if not matched
	SmartAttributes        *SMARTAttributes                `json:"smartAttributes,omitempty"`
	IO                     *DiskIO                         `json:"io,omitempty"`
	Collection             *diskinventory.CollectionStatus `json:"collection,omitempty"`
	ExpectedUpdateInterval time.Duration                   `json:"-"` // Collector schedule, independent of general node polling
	// AgentSMARTReported marks a disk a linked host agent lists in its SMART
	// report, so the agent's CheckHost owns its temperature alert. Internal
	// poll evidence, set by the PVE disk poller's agent SMART merge.
	AgentSMARTReported bool `json:"-"`
	// AgentSMARTSplit marks a disk the operator split from the disk a linked
	// host agent's SMART row describes, so the PVE disk poller pairs neither
	// that row nor an earlier poll's record, which held its readings, with
	// it. Internal poll evidence, set by the same merge.
	AgentSMARTSplit bool `json:"-"`
	// WearoutSpent marks a Wearout of 0 as a proven reading. Type alone stops
	// proving it once an agent's link type (sata, sas) replaces ssd.
	WearoutSpent bool      `json:"-"`
	LastChecked  time.Time `json:"lastChecked"`
}

// PBSInstance represents a Proxmox Backup Server instance
type PBSInstance struct {
	// NodeMetricsUnavailable distinguishes a failed node-status poll from measured zero.
	// Internal poll evidence; the zero value preserves legacy in-process callers.
	NodeMetricsUnavailable bool `json:"-"`

	ID                string                 `json:"id"`
	Name              string                 `json:"name"`
	Host              string                 `json:"host"`
	NodeName          string                 `json:"nodeName,omitempty"` // Hostname the PBS node reports about itself (GET /nodes)
	GuestURL          string                 `json:"guestURL,omitempty"` // Optional guest-accessible URL (for navigation)
	Status            string                 `json:"status"`
	Version           string                 `json:"version"`
	CPU               float64                `json:"cpu"`         // CPU usage percentage
	Memory            float64                `json:"memory"`      // Memory usage percentage
	MemoryUsed        int64                  `json:"memoryUsed"`  // Memory used in bytes
	MemoryTotal       int64                  `json:"memoryTotal"` // Total memory in bytes
	Uptime            int64                  `json:"uptime"`      // Uptime in seconds
	Datastores        []PBSDatastore         `json:"datastores"`
	BackupJobs        []PBSBackupJob         `json:"backupJobs"`
	SyncJobs          []PBSSyncJob           `json:"syncJobs"`
	VerifyJobs        []PBSVerifyJob         `json:"verifyJobs"`
	PruneJobs         []PBSPruneJob          `json:"pruneJobs"`
	GarbageJobs       []PBSGarbageJob        `json:"garbageJobs"`
	JobHealthEvidence []PBSJobHealthEvidence `json:"jobHealthEvidence"`
	ConnectionHealth  string                 `json:"connectionHealth"`
	LastSeen          time.Time              `json:"lastSeen"`
}

func (i PBSInstance) NormalizeCollections() PBSInstance {
	if i.Datastores == nil {
		i.Datastores = []PBSDatastore{}
	}
	for idx := range i.Datastores {
		i.Datastores[idx] = i.Datastores[idx].NormalizeCollections()
	}
	if i.BackupJobs == nil {
		i.BackupJobs = []PBSBackupJob{}
	}
	if i.SyncJobs == nil {
		i.SyncJobs = []PBSSyncJob{}
	}
	if i.VerifyJobs == nil {
		i.VerifyJobs = []PBSVerifyJob{}
	}
	if i.PruneJobs == nil {
		i.PruneJobs = []PBSPruneJob{}
	}
	if i.GarbageJobs == nil {
		i.GarbageJobs = []PBSGarbageJob{}
	}
	if i.JobHealthEvidence == nil {
		i.JobHealthEvidence = []PBSJobHealthEvidence{}
	}
	return i
}

// PBSDatastore represents a PBS datastore
type PBSDatastore struct {
	Name                string         `json:"name"`
	Total               int64          `json:"total"`
	Used                int64          `json:"used"`
	Free                int64          `json:"free"`
	Usage               float64        `json:"usage"`
	Status              string         `json:"status"`
	Error               string         `json:"error,omitempty"`
	Namespaces          []PBSNamespace `json:"namespaces"`
	DeduplicationFactor float64        `json:"deduplicationFactor,omitempty"`
}

func (d PBSDatastore) NormalizeCollections() PBSDatastore {
	if d.Namespaces == nil {
		d.Namespaces = []PBSNamespace{}
	}
	return d
}

// PBSNamespace represents a PBS namespace
type PBSNamespace struct {
	Path   string `json:"path"`
	Parent string `json:"parent,omitempty"`
	Depth  int    `json:"depth"`
}

// PBSBackup represents a backup stored on PBS
type PBSBackup struct {
	ID         string    `json:"id"`       // Unique ID combining PBS instance, namespace, type, vmid, and time
	Instance   string    `json:"instance"` // PBS instance name
	Datastore  string    `json:"datastore"`
	Namespace  string    `json:"namespace"`
	BackupType string    `json:"backupType"` // "vm" or "ct"
	VMID       string    `json:"vmid"`
	BackupTime time.Time `json:"backupTime"`
	Size       int64     `json:"size"`
	Protected  bool      `json:"protected"`
	Verified   bool      `json:"verified"`
	// InProgress marks a snapshot the PBS API listed while the backup is
	// incomplete: the manifest (index.json.blob) does not exist, so the listing
	// has no size and only the guest config blob in files. A terminal failed
	// backup or sync can leave the same shape behind, so write activity is
	// tracked separately below. Incomplete snapshots never advance backup age.
	InProgress bool `json:"inProgress,omitempty"`
	// WriteActivityObserved says the PBS running-task query succeeded for the
	// poll which produced this snapshot. WriteActive is true only when a live
	// backup or sync task can account for it. InProgress remains the public
	// incomplete-artifact contract; these fields let consumers distinguish a
	// live write from an incomplete artifact left by a terminal task.
	WriteActivityObserved bool     `json:"writeActivityObserved,omitempty"`
	WriteActive           bool     `json:"writeActive,omitempty"`
	VerificationRaw       any      `json:"verificationRaw,omitempty"`
	Comment               string   `json:"comment,omitempty"`
	Files                 []string `json:"files"`
	Owner                 string   `json:"owner,omitempty"` // User who created the backup
	// CarriedOver marks a snapshot the latest poll of its PBS instance could not
	// re-read. The row stays listed for continuity, but lends nothing to source
	// inference about other snapshots.
	CarriedOver bool `json:"-"`
}

func (b PBSBackup) NormalizeCollections() PBSBackup {
	if b.Files == nil {
		b.Files = []string{}
	}
	return b
}

// PBSBackupJob represents a PBS backup job
type PBSBackupJob struct {
	ID         string    `json:"id"`
	Store      string    `json:"store"`
	Type       string    `json:"type"`
	VMID       string    `json:"vmid,omitempty"`
	LastBackup time.Time `json:"lastBackup"`
	NextRun    time.Time `json:"nextRun,omitempty"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
}

// PBSSyncJob represents a PBS sync job
type PBSSyncJob struct {
	ID       string    `json:"id"`
	Store    string    `json:"store"`
	Remote   string    `json:"remote"`
	Status   string    `json:"status"`
	LastSync time.Time `json:"lastSync"`
	NextRun  time.Time `json:"nextRun,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// PBSVerifyJob represents a PBS verification job
type PBSVerifyJob struct {
	ID         string    `json:"id"`
	Store      string    `json:"store"`
	Status     string    `json:"status"`
	LastVerify time.Time `json:"lastVerify"`
	NextRun    time.Time `json:"nextRun,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// PBSPruneJob represents a PBS prune job
type PBSPruneJob struct {
	ID        string    `json:"id"`
	Store     string    `json:"store"`
	Status    string    `json:"status"`
	LastPrune time.Time `json:"lastPrune"`
	NextRun   time.Time `json:"nextRun,omitempty"`
	Error     string    `json:"error,omitempty"`
}

// PBSGarbageJob represents a PBS garbage collection job
type PBSGarbageJob struct {
	ID           string    `json:"id"`
	Store        string    `json:"store"`
	Status       string    `json:"status"`
	LastGarbage  time.Time `json:"lastGarbage"`
	NextRun      time.Time `json:"nextRun,omitempty"`
	RemovedBytes int64     `json:"removedBytes,omitempty"`
	Error        string    `json:"error,omitempty"`
}

// PBSJobHealthEvidence is the shared PBS job-health ledger shape for backup,
// sync, verify, prune, and garbage-collection job families. PBS backup-family
// evidence is observed task-history evidence only; configured scheduled backup
// compliance belongs to a future PVE /cluster/backup source.
type PBSJobHealthEvidence struct {
	ID             string                `json:"id"`
	Family         string                `json:"family"`
	Store          string                `json:"store,omitempty"`
	Remote         string                `json:"remote,omitempty"`
	SyncDirection  string                `json:"sync-direction,omitempty"`
	Namespace      string                `json:"namespace,omitempty"`
	Schedule       string                `json:"schedule,omitempty"`
	Comment        string                `json:"comment,omitempty"`
	Enabled        bool                  `json:"enabled"`
	LastRunState   string                `json:"last-run-state,omitempty"`
	LastRunUPID    string                `json:"last-run-upid,omitempty"`
	LastRunEndtime int64                 `json:"last-run-endtime,omitempty"`
	NextRun        int64                 `json:"next-run,omitempty"`
	UPID           string                `json:"upid,omitempty"`
	WorkerType     string                `json:"worker-type,omitempty"`
	WorkerID       string                `json:"worker-id,omitempty"`
	TaskStatus     string                `json:"task-status,omitempty"`
	TaskStartTime  int64                 `json:"task-starttime,omitempty"`
	TaskEndTime    int64                 `json:"task-endtime,omitempty"`
	Confidence     string                `json:"confidence"`
	EvidenceSource string                `json:"evidenceSource,omitempty"`
	EvidenceScope  string                `json:"evidenceScope,omitempty"`
	Freshness      PBSJobHealthFreshness `json:"freshness"`
	Posture        string                `json:"posture,omitempty"`
	PostureReason  string                `json:"postureReason,omitempty"`
	Error          string                `json:"error,omitempty"`
}

// PBSJobHealthFreshness captures timing separately from evidence confidence.
type PBSJobHealthFreshness struct {
	ObservedAt     time.Time `json:"observedAt"`
	LastRunEndTime time.Time `json:"lastRunEndTime,omitempty"`
	NextRun        time.Time `json:"nextRun,omitempty"`
	AgeSeconds     int64     `json:"ageSeconds,omitempty"`
	State          string    `json:"state,omitempty"`
}

// PMGInstance represents a Proxmox Mail Gateway connection
type PMGInstance struct {
	ID               string               `json:"id"`
	Name             string               `json:"name"`
	Host             string               `json:"host"`
	GuestURL         string               `json:"guestURL,omitempty"` // Optional guest-accessible URL (for navigation)
	Status           string               `json:"status"`
	Version          string               `json:"version"`
	Nodes            []PMGNodeStatus      `json:"nodes"`
	MailStats        *PMGMailStats        `json:"mailStats,omitempty"`
	MailCount        []PMGMailCountPoint  `json:"mailCount"`
	SpamDistribution []PMGSpamBucket      `json:"spamDistribution"`
	Quarantine       *PMGQuarantineTotals `json:"quarantine,omitempty"`
	RelayDomains     []PMGRelayDomain     `json:"relayDomains"`
	DomainStats      []PMGDomainStat      `json:"domainStats"`
	DomainStatsAsOf  time.Time            `json:"domainStatsAsOf,omitempty"`
	ConnectionHealth string               `json:"connectionHealth"`
	LastSeen         time.Time            `json:"lastSeen"`
	LastUpdated      time.Time            `json:"lastUpdated"`
}

func (i PMGInstance) NormalizeCollections() PMGInstance {
	if i.Nodes == nil {
		i.Nodes = []PMGNodeStatus{}
	}
	if i.MailCount == nil {
		i.MailCount = []PMGMailCountPoint{}
	}
	if i.SpamDistribution == nil {
		i.SpamDistribution = []PMGSpamBucket{}
	}
	if i.RelayDomains == nil {
		i.RelayDomains = []PMGRelayDomain{}
	}
	if i.DomainStats == nil {
		i.DomainStats = []PMGDomainStat{}
	}
	return i
}

// PMGDomainStat describes mail statistics for a domain over a fixed time window
// (currently: the last 24 hours at poll time).
type PMGDomainStat struct {
	Domain     string  `json:"domain"`
	MailCount  float64 `json:"mailCount"`
	SpamCount  float64 `json:"spamCount"`
	VirusCount float64 `json:"virusCount"`
	Bytes      float64 `json:"bytes,omitempty"`
}

// PMGRelayDomain represents a relay domain configured in Proxmox Mail Gateway.
type PMGRelayDomain struct {
	Domain  string `json:"domain"`
	Comment string `json:"comment,omitempty"`
}

// PMGNodeStatus represents the status of a PMG cluster node
type PMGNodeStatus struct {
	Name        string          `json:"name"`
	Status      string          `json:"status"`
	Role        string          `json:"role,omitempty"`
	Uptime      int64           `json:"uptime,omitempty"`
	LoadAvg     string          `json:"loadAvg,omitempty"`
	QueueStatus *PMGQueueStatus `json:"queueStatus,omitempty"` // Postfix queue status for this node
}

// PMGBackup represents a configuration backup generated by a PMG node.
type PMGBackup struct {
	ID         string    `json:"id"`
	Instance   string    `json:"instance"`
	Node       string    `json:"node"`
	Filename   string    `json:"filename"`
	BackupTime time.Time `json:"backupTime"`
	Size       int64     `json:"size"`
}

// Backups aggregates backup collections by source type.
type Backups struct {
	PVE PVEBackups  `json:"pve"`
	PBS []PBSBackup `json:"pbs"`
	PMG []PMGBackup `json:"pmg"`
}

func (b Backups) NormalizeCollections() Backups {
	b.PVE = b.PVE.NormalizeCollections()
	if b.PBS == nil {
		b.PBS = []PBSBackup{}
	}
	for i := range b.PBS {
		b.PBS[i] = b.PBS[i].NormalizeCollections()
	}
	if b.PMG == nil {
		b.PMG = []PMGBackup{}
	}
	return b
}

// PMGMailStats summarizes aggregated mail statistics for a timeframe
type PMGMailStats struct {
	Timeframe            string    `json:"timeframe"`
	CountTotal           float64   `json:"countTotal"`
	CountIn              float64   `json:"countIn"`
	CountOut             float64   `json:"countOut"`
	SpamIn               float64   `json:"spamIn"`
	SpamOut              float64   `json:"spamOut"`
	VirusIn              float64   `json:"virusIn"`
	VirusOut             float64   `json:"virusOut"`
	BouncesIn            float64   `json:"bouncesIn"`
	BouncesOut           float64   `json:"bouncesOut"`
	BytesIn              float64   `json:"bytesIn"`
	BytesOut             float64   `json:"bytesOut"`
	GreylistCount        float64   `json:"greylistCount"`
	JunkIn               float64   `json:"junkIn"`
	AverageProcessTimeMs float64   `json:"averageProcessTimeMs"`
	RBLRejects           float64   `json:"rblRejects"`
	PregreetRejects      float64   `json:"pregreetRejects"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

// PMGMailCountPoint represents a point-in-time mail counter snapshot
type PMGMailCountPoint struct {
	Timestamp   time.Time `json:"timestamp"`
	Count       float64   `json:"count"`
	CountIn     float64   `json:"countIn"`
	CountOut    float64   `json:"countOut"`
	SpamIn      float64   `json:"spamIn"`
	SpamOut     float64   `json:"spamOut"`
	VirusIn     float64   `json:"virusIn"`
	VirusOut    float64   `json:"virusOut"`
	RBLRejects  float64   `json:"rblRejects"`
	Pregreet    float64   `json:"pregreet"`
	BouncesIn   float64   `json:"bouncesIn"`
	BouncesOut  float64   `json:"bouncesOut"`
	Greylist    float64   `json:"greylist"`
	Index       int       `json:"index"`
	Timeframe   string    `json:"timeframe"`
	WindowStart time.Time `json:"windowStart,omitempty"`
	WindowEnd   time.Time `json:"windowEnd,omitempty"`
}

// PMGSpamBucket represents spam distribution counts by score
type PMGSpamBucket struct {
	Score string  `json:"score"`
	Count float64 `json:"count"`
}

// PMGQuarantineTotals summarizes quarantine counts per category
type PMGQuarantineTotals struct {
	Spam        int `json:"spam"`
	Virus       int `json:"virus"`
	Attachment  int `json:"attachment"`
	Blacklisted int `json:"blacklisted"`
}

// PMGQueueStatus represents the Postfix mail queue status for a PMG instance
type PMGQueueStatus struct {
	Active    int       `json:"active"`    // Messages currently being delivered
	Deferred  int       `json:"deferred"`  // Messages waiting for retry
	Hold      int       `json:"hold"`      // Messages on hold
	Incoming  int       `json:"incoming"`  // Messages in incoming queue
	Total     int       `json:"total"`     // Total messages in all queues
	OldestAge int64     `json:"oldestAge"` // Age of oldest message in seconds (0 if queue empty)
	UpdatedAt time.Time `json:"updatedAt"` // When this queue data was collected
}

// MemoryObservation describes the provenance of a selected guest reading, not
// guest-agent liveness or permission to run a diagnostic. Current may include a
// normal TTL cache hit; ObservedAt remains the original source observation.
// Last-known values are retained evidence, not a new measurement. A missing
// observation is legacy/unknown, never an assertion of current freshness.
type MemoryObservation struct {
	State      string    `json:"state"` // current, last-known, unavailable
	Source     string    `json:"source"`
	ObservedAt time.Time `json:"observedAt,omitzero"`
}

// Memory represents memory usage
type Memory struct {
	Total int64 `json:"total"`
	Used  int64 `json:"used"`
	Free  int64 `json:"free"`
	// Reclaimable buff/cache (available - truly free); used + cache + free ≈ total.
	Cache int64 `json:"cache,omitempty"`
	// UsageUnavailable is true when total capacity is known but no cache-aware
	// source can establish current usage. Consumers must not interpret the
	// zero-valued Used, Free, or Usage fields as a measurement in that state.
	UsageUnavailable bool              `json:"usageUnavailable,omitempty"`
	Usage            float64           `json:"usage"`
	Balloon          int64             `json:"balloon,omitempty"`
	SwapUsed         int64             `json:"swapUsed,omitempty"`
	SwapTotal        int64             `json:"swapTotal,omitempty"`
	Observation      MemoryObservation `json:"observation,omitzero"`
}

// HasKnownUsage reports whether this memory value is safe for live
// projections, history, and threshold evaluation.
func (m Memory) HasKnownUsage() bool {
	if m.UsageUnavailable || math.IsNaN(m.Usage) || math.IsInf(m.Usage, 0) || m.Usage < 0 || m.Usage > 100 {
		return false
	}
	if m.Total == 0 {
		return m.Usage > 0
	}
	return m.Total > 0 &&
		m.Used >= 0 &&
		m.Used <= m.Total &&
		m.Free >= 0 &&
		m.Free <= m.Total
}

// UnavailableMemory preserves a known capacity without inventing usage from
// total-free when cache-aware evidence is missing.
func UnavailableMemory(total int64) Memory {
	if total < 0 {
		total = 0
	}
	return Memory{
		Total:            total,
		UsageUnavailable: true,
	}
}

type GuestNetworkInterface struct {
	Name      string   `json:"name"`
	MAC       string   `json:"mac,omitempty"`
	Addresses []string `json:"addresses"`
	RXBytes   int64    `json:"rxBytes,omitempty"`
	TXBytes   int64    `json:"txBytes,omitempty"`
	// Bridge, VLAN and Firewall are where Proxmox plugs the device in, read
	// from the guest's own configuration rather than reported from inside it.
	// An empty Bridge means the placement is unknown; VLAN 0 is untagged.
	Bridge   string `json:"bridge,omitempty"`
	VLAN     int    `json:"vlan,omitempty"`
	Firewall bool   `json:"firewall,omitempty"`
}

func (i GuestNetworkInterface) NormalizeCollections() GuestNetworkInterface {
	if i.Addresses == nil {
		i.Addresses = []string{}
	}
	return i
}

// GuestDiskObservation keeps a QEMU filesystem reading's original source time
// through internal snapshots. DiskStatusReason owns current/retained display
// state; a linked Pulse agent remains a separate source. This is not wire data.
type GuestDiskObservation struct {
	Source     string
	ObservedAt time.Time
}

// GuestAgentEvidence bounds fallback query eligibility when VM status is
// unavailable. Explicit distinguishes an observed lack of evidence from a
// legacy snapshot; an ordinary VM poll must not renew retained metadata.
// This is internal coordination, not agent input or public wire data.
type GuestAgentEvidence struct {
	Explicit   bool
	ObservedAt time.Time
}

// Disk represents disk usage
type Disk struct {
	Total      int64   `json:"total"`
	Used       int64   `json:"used"`
	Free       int64   `json:"free"`
	Usage      float64 `json:"usage"`
	Mountpoint string  `json:"mountpoint,omitempty"`
	Type       string  `json:"type,omitempty"`
	Device     string  `json:"device,omitempty"`
}

// CPUInfo represents CPU information
type CPUInfo struct {
	Model   string `json:"model"`
	Cores   int    `json:"cores"`
	Sockets int    `json:"sockets"`
	MHz     string `json:"mhz"`
}

// Temperature represents temperature sensors data
type Temperature struct {
	CPUPackage   float64    `json:"cpuPackage,omitempty"`   // CPU package temperature (primary metric)
	CPUMax       float64    `json:"cpuMax,omitempty"`       // Highest core temperature
	CPUMin       float64    `json:"cpuMin,omitempty"`       // Minimum recorded CPU temperature (since monitoring started)
	CPUMaxRecord float64    `json:"cpuMaxRecord,omitempty"` // Maximum recorded CPU temperature (since monitoring started)
	MinRecorded  time.Time  `json:"minRecorded,omitempty"`  // When minimum temperature was recorded
	MaxRecorded  time.Time  `json:"maxRecorded,omitempty"`  // When maximum temperature was recorded
	Cores        []CoreTemp `json:"cores"`                  // Individual core temperatures
	GPU          []GPUTemp  `json:"gpu"`                    // GPU temperatures
	NVMe         []NVMeTemp `json:"nvme"`                   // NVMe drive temperatures
	SMART        []DiskTemp `json:"smart"`                  // Physical disk temperatures from SMART data
	Available    bool       `json:"available"`              // Whether any temperature data is available
	HasCPU       bool       `json:"hasCPU"`                 // Whether CPU temperature data is available
	HasGPU       bool       `json:"hasGPU"`                 // Whether GPU temperature data is available
	HasNVMe      bool       `json:"hasNVMe"`                // Whether NVMe temperature data is available
	HasSMART     bool       `json:"hasSMART"`               // Whether SMART disk temperature data is available
	// True when the SSH payload was raw `sensors -j` output instead of the
	// pulse-sensors wrapper payload. Pre-v6.0.0-rc.6 setup scripts lock the
	// authorized_keys entry to `sensors -j`, so SMART (SATA/SAS) disk temps
	// can never arrive until the node setup script is re-run.
	LegacySensorsFormat bool      `json:"legacySensorsFormat,omitempty"`
	LastUpdate          time.Time `json:"lastUpdate"` // When this data was collected
}

func (t Temperature) NormalizeCollections() Temperature {
	if t.Cores == nil {
		t.Cores = []CoreTemp{}
	}
	if t.GPU == nil {
		t.GPU = []GPUTemp{}
	}
	if t.NVMe == nil {
		t.NVMe = []NVMeTemp{}
	}
	if t.SMART == nil {
		t.SMART = []DiskTemp{}
	}
	return t
}

// CoreTemp represents a CPU core temperature
type CoreTemp struct {
	Core int     `json:"core"`
	Temp float64 `json:"temp"`
}

// GPUTemp represents a GPU temperature sensor
type GPUTemp struct {
	Device   string  `json:"device"`             // GPU device identifier (e.g., "amdgpu-pci-0400")
	Edge     float64 `json:"edge,omitempty"`     // Edge temperature
	Junction float64 `json:"junction,omitempty"` // Junction/hotspot temperature
	Mem      float64 `json:"mem,omitempty"`      // Memory temperature
}

// NVMeTemp represents an NVMe drive temperature
type NVMeTemp struct {
	Device string  `json:"device"`
	Temp   float64 `json:"temp"`
}

// DiskTemp represents a physical disk temperature from SMART data
type DiskTemp struct {
	Device         string    `json:"device"`                   // Device path (e.g., /dev/sda)
	Serial         string    `json:"serial,omitempty"`         // Disk serial number
	WWN            string    `json:"wwn,omitempty"`            // World Wide Name
	Model          string    `json:"model,omitempty"`          // Disk model
	Type           string    `json:"type,omitempty"`           // Transport type (sata, sas, nvme)
	Temperature    int       `json:"temperature"`              // Temperature in Celsius
	LastUpdated    time.Time `json:"lastUpdated"`              // When this reading was taken
	StandbySkipped bool      `json:"standbySkipped,omitempty"` // True if disk was in standby and not queried
}

// Metric represents a time-series metric
type Metric struct {
	Timestamp time.Time              `json:"timestamp"`
	Type      string                 `json:"type"`
	ID        string                 `json:"id"`
	Values    map[string]interface{} `json:"values"`
}

func (m Metric) NormalizeCollections() Metric {
	if m.Values == nil {
		m.Values = map[string]interface{}{}
	}
	return m
}

// PVEBackups represents PVE backup information
type PVEBackups struct {
	BackupTasks    []BackupTask    `json:"backupTasks"`
	StorageBackups []StorageBackup `json:"storageBackups"`
	GuestSnapshots []GuestSnapshot `json:"guestSnapshots"`
}

func (b PVEBackups) NormalizeCollections() PVEBackups {
	if b.BackupTasks == nil {
		b.BackupTasks = []BackupTask{}
	}
	if b.StorageBackups == nil {
		b.StorageBackups = []StorageBackup{}
	}
	if b.GuestSnapshots == nil {
		b.GuestSnapshots = []GuestSnapshot{}
	}
	return b
}

// BackupTask represents a PVE backup task
type BackupTask struct {
	ID         string    `json:"id"`
	Node       string    `json:"node"`
	Instance   string    `json:"instance"` // Unique instance identifier
	Type       string    `json:"type"`
	VMID       int       `json:"vmid"`
	Status     string    `json:"status"`
	StartTime  time.Time `json:"startTime"`
	EndTime    time.Time `json:"endTime,omitempty"`
	ObservedAt time.Time `json:"observedAt,omitempty"`
	Size       int64     `json:"size,omitempty"`
	Error      string    `json:"error,omitempty"`
	// GuestTimingRecorded distinguishes provider timestamps from guest windows reconstructed from job logs.
	GuestTimingRecorded bool `json:"guestTimingRecorded,omitempty"`
	// Synthetic guest tasks may use the whole job's end for report
	// attribution. It is not a measured end for the guest.
	EndTimeFromParent bool `json:"-"`
}

// StorageBackup represents a backup file in storage
type StorageBackup struct {
	// StorageNode is the node whose non-shared disk supplied this row. Node
	// remains the guest's current location and can change after migration.
	// This is runtime carry-forward provenance, not part of the public JSON.
	// Empty means shared storage or an older row with unknown read origin.
	StorageNode  string    `json:"-"`
	ID           string    `json:"id"`
	Storage      string    `json:"storage"`
	Node         string    `json:"node"`
	Instance     string    `json:"instance"` // Unique instance identifier (for nodes with duplicate names)
	Type         string    `json:"type"`
	VMID         int       `json:"vmid"`
	Time         time.Time `json:"time"`
	CTime        int64     `json:"ctime"` // Unix timestamp for compatibility
	Size         int64     `json:"size"`
	Format       string    `json:"format"`
	Notes        string    `json:"notes,omitempty"`
	Protected    bool      `json:"protected"`
	Volid        string    `json:"volid"`                  // Volume ID for compatibility
	IsPBS        bool      `json:"isPBS"`                  // Indicates if backup is on PBS storage
	Verified     bool      `json:"verified"`               // PBS verification status
	Verification string    `json:"verification,omitempty"` // Verification details
	// InProgress marks a backup file that a still-running vzdump task for the
	// same guest is currently writing (or a PBS-storage listing entry whose
	// snapshot has no manifest yet). It is a partial artifact, not a
	// completed backup, and must not advance any last-backup age.
	InProgress bool `json:"inProgress,omitempty"`
}

// GuestSnapshot represents a VM/CT snapshot
type GuestSnapshot struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Node        string    `json:"node"`
	Instance    string    `json:"instance"` // Unique instance identifier (for nodes with duplicate names)
	Type        string    `json:"type"`
	VMID        int       `json:"vmid"`
	Time        time.Time `json:"time"`
	Description string    `json:"description,omitempty"`
	Parent      string    `json:"parent,omitempty"`
	VMState     bool      `json:"vmstate"`
	SizeBytes   int64     `json:"sizeBytes,omitempty"`
	SnapState   string    `json:"snapState,omitempty"` // "prepare" or "delete": unfinished, no rollback possible
}

// ReplicationJob represents the status of a Proxmox storage replication job.
type ReplicationJob struct {
	ID                      string     `json:"id"`
	Instance                string     `json:"instance"`
	JobID                   string     `json:"jobId"`
	JobNumber               int        `json:"jobNumber,omitempty"`
	Guest                   string     `json:"guest,omitempty"`
	GuestID                 int        `json:"guestId,omitempty"`
	GuestName               string     `json:"guestName,omitempty"`
	GuestType               string     `json:"guestType,omitempty"`
	GuestNode               string     `json:"guestNode,omitempty"`
	SourceNode              string     `json:"sourceNode,omitempty"`
	SourceStorage           string     `json:"sourceStorage,omitempty"`
	TargetNode              string     `json:"targetNode,omitempty"`
	TargetStorage           string     `json:"targetStorage,omitempty"`
	Schedule                string     `json:"schedule,omitempty"`
	Type                    string     `json:"type,omitempty"`
	Enabled                 bool       `json:"enabled"`
	State                   string     `json:"state,omitempty"`
	Status                  string     `json:"status,omitempty"`
	LastSyncStatus          string     `json:"lastSyncStatus,omitempty"`
	LastSyncTime            *time.Time `json:"lastSyncTime,omitempty"`
	LastSyncUnix            int64      `json:"lastSyncUnix,omitempty"`
	LastSyncDurationSeconds int        `json:"lastSyncDurationSeconds,omitempty"`
	LastSyncDurationHuman   string     `json:"lastSyncDurationHuman,omitempty"`
	NextSyncTime            *time.Time `json:"nextSyncTime,omitempty"`
	NextSyncUnix            int64      `json:"nextSyncUnix,omitempty"`
	DurationSeconds         int        `json:"durationSeconds,omitempty"`
	DurationHuman           string     `json:"durationHuman,omitempty"`
	FailCount               int        `json:"failCount,omitempty"`
	Error                   string     `json:"error,omitempty"`
	Comment                 string     `json:"comment,omitempty"`
	RemoveJob               string     `json:"removeJob,omitempty"`
	RateLimitMbps           *float64   `json:"rateLimitMbps,omitempty"`
	LastPolled              time.Time  `json:"lastPolled"`
}

// Performance represents performance metrics
type Performance struct {
	APICallDuration  map[string]float64 `json:"apiCallDuration"`
	LastPollDuration float64            `json:"lastPollDuration"`
	PollingStartTime time.Time          `json:"pollingStartTime"`
	TotalAPICalls    int                `json:"totalApiCalls"`
	FailedAPICalls   int                `json:"failedApiCalls"`
}

func (p Performance) NormalizeCollections() Performance {
	if p.APICallDuration == nil {
		p.APICallDuration = map[string]float64{}
	}
	return p
}

// Stats represents runtime statistics
type Stats struct {
	StartTime        time.Time `json:"startTime"`
	Uptime           int64     `json:"uptime"`
	PollingCycles    int       `json:"pollingCycles"`
	WebSocketClients int       `json:"webSocketClients"`
	Version          string    `json:"version"`
}

// NewState creates a new State instance
func NewState() *State {
	pveBackups := PVEBackups{
		BackupTasks:    make([]BackupTask, 0),
		StorageBackups: make([]StorageBackup, 0),
		GuestSnapshots: make([]GuestSnapshot, 0),
	}

	state := &State{
		Nodes:                     make([]Node, 0),
		VMs:                       make([]VM, 0),
		Containers:                make([]Container, 0),
		DockerHosts:               make([]DockerHost, 0),
		RemovedDockerHosts:        make([]RemovedDockerHost, 0),
		KubernetesClusters:        make([]KubernetesCluster, 0),
		RemovedKubernetesClusters: make([]RemovedKubernetesCluster, 0),
		Hosts:                     make([]Host, 0),
		RemovedHostAgents:         make([]RemovedHostAgent, 0),
		Storage:                   make([]Storage, 0),
		CephClusters:              make([]CephCluster, 0),
		PhysicalDisks:             make([]PhysicalDisk, 0),
		PBSInstances:              make([]PBSInstance, 0),
		PMGInstances:              make([]PMGInstance, 0),
		PBSBackups:                make([]PBSBackup, 0),
		PMGBackups:                make([]PMGBackup, 0),
		Backups: Backups{
			PVE: pveBackups,
			PBS: make([]PBSBackup, 0),
			PMG: make([]PMGBackup, 0),
		},
		ReplicationJobs:  make([]ReplicationJob, 0),
		Metrics:          make([]Metric, 0),
		PVEBackups:       pveBackups,
		ConnectionHealth: make(map[string]bool),
		ActiveAlerts:     make([]Alert, 0),
		RecentlyResolved: make([]ResolvedAlert, 0),
		PVETagColors:     make(map[string]string),
		PVETagStyles:     make(map[string]PVETagStyle),
		Performance:      Performance{}.NormalizeCollections(),
		LastUpdate:       time.Now(),
	}

	state.syncBackupsLocked()
	return state
}

// MergeTagColors merges Proxmox tag color entries into the shared state.
func (s *State) MergeTagColors(colors map[string]string) {
	if len(colors) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.PVETagColors == nil {
		s.PVETagColors = make(map[string]string, len(colors))
	}
	for tag, color := range colors {
		s.PVETagColors[strings.ToLower(strings.TrimSpace(tag))] = strings.TrimSpace(color)
	}
	s.LastUpdate = time.Now()
}

// MergePVETagStyle merges the Proxmox tag style for one PVE instance into the
// shared state while preserving the legacy aggregate color map.
func (s *State) MergePVETagStyle(instance string, style PVETagStyle) {
	instance = strings.TrimSpace(instance)
	if instance == "" && len(style.Colors) == 0 && !style.CaseSensitive {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.PVETagColors == nil {
		s.PVETagColors = make(map[string]string, len(style.Colors))
	}
	if s.PVETagStyles == nil {
		s.PVETagStyles = make(map[string]PVETagStyle)
	}

	normalizedColors := make(map[string]string, len(style.Colors))
	for tag, color := range style.Colors {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if !style.CaseSensitive {
			tag = strings.ToLower(tag)
		}
		color = strings.TrimSpace(color)
		normalizedColors[tag] = color
	}

	if instance != "" {
		s.PVETagStyles[instance] = PVETagStyle{
			Colors:        normalizedColors,
			CaseSensitive: style.CaseSensitive,
		}
		s.PVETagColors = make(map[string]string)
		for _, instanceStyle := range s.PVETagStyles {
			for tag, color := range instanceStyle.Colors {
				s.PVETagColors[tag] = color
			}
		}
	} else {
		for tag, color := range normalizedColors {
			s.PVETagColors[tag] = color
		}
	}
	s.LastUpdate = time.Now()
}

// syncBackupsLocked updates the aggregated backups structure to mirror the
// primary backup fields without deep-cloning them a second time. Every State
// backup mutator replaces its primary slice wholesale rather than mutating
// elements in place, and snapshot/read helpers clone on read.
func (s *State) syncBackupsLocked() {
	s.Backups = Backups{
		PVE: s.PVEBackups,
		PBS: s.PBSBackups,
		PMG: s.PMGBackups,
	}
}

// UpdateActiveAlerts updates the active alerts in the state.
// Always sets a non-nil slice so callers can distinguish "synced with zero alerts" from "never synced".
func (s *State) UpdateActiveAlerts(alerts []Alert) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cloned := cloneAlerts(alerts)
	if cloned == nil {
		cloned = []Alert{}
	}
	s.ActiveAlerts = cloned
	s.frontendRevision.Add(1)
}

// UpdateRecentlyResolved updates the recently resolved alerts in the state
func (s *State) UpdateRecentlyResolved(resolved []ResolvedAlert) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cloned := cloneResolvedAlerts(resolved)
	if cloned == nil {
		cloned = []ResolvedAlert{}
	}
	s.RecentlyResolved = cloned
	s.frontendRevision.Add(1)
}

// UpdateNodes updates the nodes in the state
func (s *State) UpdateNodes(nodes []Node) {
	s.mu.Lock()
	defer s.mu.Unlock()

	stateNodes := cloneNodes(nodes)
	if stateNodes == nil {
		stateNodes = []Node{}
	}

	// Sort nodes by name to ensure consistent ordering
	sort.Slice(stateNodes, func(i, j int) bool {
		return stateNodes[i].Name < stateNodes[j].Name
	})

	s.Nodes = stateNodes
	s.LastUpdate = time.Now()
}

func normalizeNodeIdentityPart(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func normalizeIPAddress(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if strings.Contains(value, "/") {
		if ip, _, err := net.ParseCIDR(value); err == nil && ip != nil {
			return ip.String()
		}
		value = strings.Split(value, "/")[0]
	}
	ip := net.ParseIP(value)
	if ip == nil {
		return ""
	}
	return ip.String()
}

func extractHostEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err == nil && parsed.Host != "" {
		return strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	}
	if strings.Contains(raw, "/") {
		raw = strings.Split(raw, "/")[0]
	}
	if host, port, err := net.SplitHostPort(raw); err == nil {
		_ = port
		return strings.ToLower(strings.TrimSpace(host))
	}
	return strings.ToLower(strings.Trim(strings.TrimSpace(raw), "[]"))
}

func shortHostname(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return ""
	}
	if idx := strings.IndexRune(value, '.'); idx > 0 {
		return value[:idx]
	}
	return value
}

func nodeEndpointMergeAliases(node Node) []string {
	name := normalizeNodeIdentityPart(node.Name)
	if name == "" {
		return nil
	}
	endpoint := extractHostEndpoint(node.Host)
	if endpoint == "" {
		return nil
	}
	if ip := normalizeIPAddress(endpoint); ip != "" {
		return []string{"endpoint-ip:" + ip + ":" + name}
	}

	aliases := []string{"endpoint-host:" + endpoint + ":" + name}
	if short := shortHostname(endpoint); short != "" && short != endpoint {
		aliases = append(aliases, "endpoint-host:"+short+":"+name)
	}
	return aliases
}

func nodeLogicalKey(node Node) string {
	if identity := normalizeNodeIdentityPart(node.NodeIdentity); identity != "" {
		return "node-identity:" + identity
	}
	name := normalizeNodeIdentityPart(node.Name)
	if name == "" {
		return ""
	}

	if cluster := normalizeNodeIdentityPart(node.ClusterName); cluster != "" {
		// Cluster names are display labels, not globally unique provider
		// identities. Scope the primary key by connection instance and allow
		// the stronger endpoint/link aliases below to merge duplicate views of
		// the same physical node.
		if instance := normalizeNodeIdentityPart(node.Instance); instance != "" {
			return "cluster:" + cluster + ":instance:" + instance + ":" + name
		}
		return "cluster:" + cluster + ":" + name
	}
	if instance := normalizeNodeIdentityPart(node.Instance); instance != "" {
		return "instance:" + instance + ":" + name
	}
	if host := normalizeNodeIdentityPart(node.Host); host != "" {
		return "endpoint:" + host + ":" + name
	}

	return "name:" + name
}

func registerNodeAliases(
	aliasToKey map[string]string,
	ambiguousAliases map[string]struct{},
	aliases []string,
	key string,
) {
	for _, alias := range aliases {
		if alias == "" || key == "" {
			continue
		}
		if _, ambiguous := ambiguousAliases[alias]; ambiguous {
			continue
		}
		if existing, ok := aliasToKey[alias]; ok && existing != key {
			delete(aliasToKey, alias)
			ambiguousAliases[alias] = struct{}{}
			continue
		}
		aliasToKey[alias] = key
	}
}

// normalizeNodeTLSFingerprint reduces a TLS certificate fingerprint to a
// comparable form. Comparison-only: unknown stays empty, no validation.
func normalizeNodeTLSFingerprint(raw string) string {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	normalized = strings.TrimPrefix(normalized, "sha256:")
	normalized = strings.ReplaceAll(normalized, ":", "")
	return strings.ReplaceAll(normalized, " ", "")
}

// nodeProviderIdentityConflicts reports whether two classified cluster nodes
// belong to different provider scopes. Cluster names are display labels and
// can legitimately repeat; two non-empty connection instances therefore stay
// distinct even when the label and member hostname are identical, unless
// matching TOFU-captured TLS fingerprints prove both views reach the same
// machine (the same cluster added twice). Contradicting or unknown
// fingerprints keep the fail-safe split: two distinct clusters must never be
// silently folded into one. Empty cluster identity still permits a
// standalone/not-yet-classified view to merge into its canonical cluster view
// by stronger endpoint or linked-agent proof.
func nodeProviderIdentityConflicts(a, b Node) bool {
	clusterA := normalizeNodeIdentityPart(a.ClusterName)
	clusterB := normalizeNodeIdentityPart(b.ClusterName)
	if clusterA == "" || clusterB == "" {
		return false
	}
	if clusterA != clusterB {
		return true
	}
	instanceA := normalizeNodeIdentityPart(a.Instance)
	instanceB := normalizeNodeIdentityPart(b.Instance)
	if instanceA == "" || instanceB == "" || instanceA == instanceB {
		return false
	}
	fpA := normalizeNodeTLSFingerprint(a.TLSFingerprint)
	fpB := normalizeNodeTLSFingerprint(b.TLSFingerprint)
	return fpA == "" || fpA != fpB
}

// nodeCrossViewMergeProven reports whether two node views carry positive
// same-machine evidence: the same connection instance, a matching non-empty
// cluster identity that survives the provider-conflict check, or matching
// TOFU-captured TLS fingerprints. Weak-evidence folds across instances - a
// bare-hostname endpoint alias or a shared agent identity - require this
// proof, because node names repeat across sites, private address ranges
// collide, and cloned template deployments reuse /etc/machine-id, which is
// exactly the identity host agents key on. A cluster connection's first polls
// can also land before membership detection classifies its nodes, and that
// empty-cluster-name window must not let another site's same-named node fold
// into (and overwrite) an established slot.
func nodeCrossViewMergeProven(a, b Node) bool {
	if normalizeNodeIdentityPart(a.Instance) == normalizeNodeIdentityPart(b.Instance) {
		return true
	}
	if nodeProviderIdentityConflicts(a, b) {
		return false
	}
	clusterA := normalizeNodeIdentityPart(a.ClusterName)
	clusterB := normalizeNodeIdentityPart(b.ClusterName)
	if clusterA == "" && clusterB == "" {
		fpA := normalizeNodeTLSFingerprint(a.TLSFingerprint)
		fpB := normalizeNodeTLSFingerprint(b.TLSFingerprint)
		if fpA != "" && fpA == fpB {
			return true
		}
		// Standalone connection instances are provider scopes too. They may
		// reuse the same native node name, so only the exact endpoint (or the
		// fingerprint above) proves that two unclassified views are the same
		// machine. A shared short hostname or guessed agent link is not proof.
		endpointA := extractHostEndpoint(a.Host)
		endpointB := extractHostEndpoint(b.Host)
		return endpointA != "" && endpointA == endpointB
	}
	if clusterA == clusterB {
		return true
	}
	fpA := normalizeNodeTLSFingerprint(a.TLSFingerprint)
	fpB := normalizeNodeTLSFingerprint(b.TLSFingerprint)
	return fpA != "" && fpA == fpB
}

func resolveNodeMergeKey(
	primaryKey string,
	node Node,
	nodeMap map[string]Node,
	aliasToKey map[string]string,
	ambiguousAliases map[string]struct{},
) string {
	if primaryKey == "" {
		return ""
	}
	if _, ok := nodeMap[primaryKey]; ok {
		return primaryKey
	}

	resolved := ""
	for _, alias := range nodeEndpointMergeAliases(node) {
		if _, ambiguous := ambiguousAliases[alias]; ambiguous {
			continue
		}
		key, ok := aliasToKey[alias]
		if !ok || key == "" {
			continue
		}
		// Two clusters can reuse node names (pve01 in cluster A and cluster B),
		// so an endpoint alias is only trustworthy when the cluster identities
		// don't contradict each other. A hostname-based alias is weaker still -
		// bare node names repeat across sites - so across instances it only
		// folds with positive same-machine proof; an address-based alias keeps
		// folding on the contradiction check alone so standalone views still
		// reach their cluster node.
		if existing, exists := nodeMap[key]; exists {
			if nodeProviderIdentityConflicts(existing, node) {
				continue
			}
			if strings.HasPrefix(alias, "endpoint-host:") && !nodeCrossViewMergeProven(existing, node) {
				continue
			}
		}
		if resolved != "" && resolved != key {
			return primaryKey
		}
		resolved = key
	}
	if resolved != "" {
		return resolved
	}
	return primaryKey
}

func nodeStatusRank(status string) int {
	switch normalizeNodeIdentityPart(status) {
	case "online":
		return 3
	case "degraded":
		return 2
	case "unknown":
		return 1
	default:
		return 0
	}
}

func nodeConnectionHealthRank(health string) int {
	switch normalizeNodeIdentityPart(health) {
	case "healthy":
		return 3
	case "degraded":
		return 2
	case "unknown":
		return 1
	default:
		return 0
	}
}

func preferNodeForMerge(existing Node, candidate Node) Node {
	existingScore := nodeStatusRank(existing.Status)*100 + nodeConnectionHealthRank(existing.ConnectionHealth)*10
	if existing.LinkedAgentID != "" {
		existingScore += 2
	}
	if existing.IsClusterMember {
		existingScore++
	}

	candidateScore := nodeStatusRank(candidate.Status)*100 + nodeConnectionHealthRank(candidate.ConnectionHealth)*10
	if candidate.LinkedAgentID != "" {
		candidateScore += 2
	}
	if candidate.IsClusterMember {
		candidateScore++
	}

	if candidateScore > existingScore {
		return candidate
	}
	if candidateScore < existingScore {
		return existing
	}

	if candidate.LastSeen.After(existing.LastSeen) {
		return candidate
	}
	if existing.LastSeen.After(candidate.LastSeen) {
		return existing
	}

	return existing
}

func reconcileHostNodeLinksLocked(hosts []Host, nodes []Node, splits NodeAgentSplitDecider) {
	// Explicit operator intent is pinned to the selected provider ID, never
	// transferred by hostname to a replacement provider identity.
	for _, host := range hosts {
		if host.NodeLinkSource != "manual" && host.NodeLinkSource != "unlinked" {
			continue
		}
		for i := range nodes {
			if nodes[i].LinkedAgentID == host.ID {
				nodes[i].LinkedAgentID = ""
			}
			if host.NodeLinkSource == "manual" && nodes[i].ID == host.LinkedNodeID {
				nodes[i].LinkedAgentID = host.ID
			}
		}
	}
	// A split recorded after a manual link is the newer decision (the
	// agents API's link removes an older split before it records intent).
	holdBackSplitNodeLinks(splits, hosts, nodes)
	linkedNodeByHostID := make(map[string]string)
	multipleNodeLinksByHostID := make(map[string]struct{})
	for _, node := range nodes {
		hostID := strings.TrimSpace(node.LinkedAgentID)
		nodeID := strings.TrimSpace(node.ID)
		if hostID == "" || nodeID == "" {
			continue
		}
		if existingNodeID, ok := linkedNodeByHostID[hostID]; ok && existingNodeID != nodeID {
			multipleNodeLinksByHostID[hostID] = struct{}{}
			continue
		}
		linkedNodeByHostID[hostID] = nodeID
	}

	for i := range hosts {
		hostID := strings.TrimSpace(hosts[i].ID)
		if hostID == "" {
			continue
		}

		if hosts[i].NodeLinkSource == "manual" || hosts[i].NodeLinkSource == "unlinked" {
			continue
		}
		nodeID, hasLinkedNode := linkedNodeByHostID[hostID]
		_, ambiguous := multipleNodeLinksByHostID[hostID]
		switch {
		case ambiguous:
			hosts[i].LinkedNodeID = ""
		case hasLinkedNode:
			hosts[i].LinkedNodeID = nodeID
			hosts[i].LinkedVMID = ""
			hosts[i].LinkedContainerID = ""
		case hosts[i].LinkedNodeID != "":
			hosts[i].LinkedNodeID = ""
		}
	}
}

// UpdateNodesForInstance updates nodes for a specific instance, merging with existing nodes
func (s *State) UpdateNodesForInstance(instanceName string, nodes []Node) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Preserve LinkedAgentID for nodes that are being updated, including when IDs churn.
	existingNodeLinks := make(map[string]string)                  // nodeID -> linkedAgentID
	existingNodeLinksByLogicalKey := make(map[string]string)      // logical node key -> linkedAgentID
	agentClusterHints := make(map[string]map[string]struct{})     // linkedAgentID -> normalized cluster names of its linked nodes
	agentFingerprintHints := make(map[string]map[string]struct{}) // linkedAgentID -> normalized TLS fingerprints of its linked nodes
	for _, node := range s.Nodes {
		if node.LinkedAgentID == "" {
			continue
		}
		existingNodeLinks[node.ID] = node.LinkedAgentID
		if key := nodeLogicalKey(node); key != "" {
			existingNodeLinksByLogicalKey[key] = node.LinkedAgentID
		}
		if cluster := normalizeNodeIdentityPart(node.ClusterName); cluster != "" {
			hints := agentClusterHints[node.LinkedAgentID]
			if hints == nil {
				hints = make(map[string]struct{})
				agentClusterHints[node.LinkedAgentID] = hints
			}
			hints[cluster] = struct{}{}
		}
		if fingerprint := normalizeNodeTLSFingerprint(node.TLSFingerprint); fingerprint != "" {
			hints := agentFingerprintHints[node.LinkedAgentID]
			if hints == nil {
				hints = make(map[string]struct{})
				agentFingerprintHints[node.LinkedAgentID] = hints
			}
			hints[fingerprint] = struct{}{}
		}
	}

	// Build map excluding nodes from this instance (they'll be replaced by the new set).
	// Key by logical identity so nodes with different IDs but the same cluster+name merge.
	nodeMap := make(map[string]Node)
	nodeAliasToKey := make(map[string]string)
	ambiguousNodeAliases := make(map[string]struct{})
	linkedHostToKey := make(map[string]string)
	ambiguousLinkedHosts := make(map[string]struct{})
	registerLinkedHostKey := func(hostID, key string) {
		hostID = strings.TrimSpace(hostID)
		key = strings.TrimSpace(key)
		if hostID == "" || key == "" {
			return
		}
		if _, ambiguous := ambiguousLinkedHosts[hostID]; ambiguous {
			return
		}
		if existing, ok := linkedHostToKey[hostID]; ok && existing != key {
			delete(linkedHostToKey, hostID)
			ambiguousLinkedHosts[hostID] = struct{}{}
			return
		}
		linkedHostToKey[hostID] = key
	}
	// A split recorded since another instance's poll is read here, before that
	// instance's retained link can steer where this poll's nodes fold.
	var retainedHostByID map[string]Host
	if s.nodeAgentSplits != nil && len(s.Hosts) > 0 {
		retainedHostByID = make(map[string]Host, len(s.Hosts))
		for _, host := range s.Hosts {
			retainedHostByID[host.ID] = host
		}
	}
	for _, node := range s.Nodes {
		if node.Instance == instanceName {
			continue
		}
		holdBackSplitNodeLink(s.nodeAgentSplits, &node, retainedHostByID)

		key := nodeLogicalKey(node)
		if key == "" {
			key = "id:" + normalizeNodeIdentityPart(node.ID)
		}
		if key == "id:" {
			key = "instance:" + normalizeNodeIdentityPart(node.Instance) + ":" + normalizeNodeIdentityPart(node.Name)
		}

		if existing, ok := nodeMap[key]; ok {
			nodeMap[key] = preferNodeForMerge(existing, node)
		} else {
			nodeMap[key] = node
		}
		registerNodeAliases(nodeAliasToKey, ambiguousNodeAliases, nodeEndpointMergeAliases(node), key)
		registerLinkedHostKey(node.LinkedAgentID, key)
	}

	// Deduplicate incoming nodes by logical identity so a single node cannot appear
	// multiple times in the same poll cycle with different IDs.
	dedupedNodes := make(map[string]Node)
	for _, node := range nodes {
		node = cloneNode(node)
		key := nodeLogicalKey(node)
		if key == "" {
			key = "id:" + normalizeNodeIdentityPart(node.ID)
		}
		if key == "id:" {
			key = "instance:" + normalizeNodeIdentityPart(instanceName) + ":" + normalizeNodeIdentityPart(node.Name)
		}

		if existing, ok := dedupedNodes[key]; ok {
			dedupedNodes[key] = preferNodeForMerge(existing, node)
			continue
		}
		dedupedNodes[key] = node
	}

	// Build hostname-to-hostAgentID map for linking new nodes to existing host agents.
	// Keep all candidates so we can avoid creating links when hostname matching is ambiguous.
	// Also build a set of valid host agent IDs to validate existing links.
	hostAgentByHostname := make(map[string]map[string]struct{}) // lowercase hostname -> hostAgentIDs
	hostAgentByIP := make(map[string]map[string]struct{})       // normalized ip -> hostAgentIDs
	validHostAgentIDs := make(map[string]bool)                  // set of existing host agent IDs
	hostByID := make(map[string]Host)                           // hostAgentID -> host
	addHostAlias := func(name, hostID string) {
		name = strings.TrimSpace(strings.ToLower(name))
		if name == "" || hostID == "" {
			return
		}
		bucket := hostAgentByHostname[name]
		if bucket == nil {
			bucket = make(map[string]struct{})
			hostAgentByHostname[name] = bucket
		}
		bucket[hostID] = struct{}{}
	}
	hostIPsByID := make(map[string]map[string]struct{}) // hostAgentID -> normalized ips it reports
	addHostIP := func(address, hostID string) {
		ip := normalizeIPAddress(address)
		if ip == "" || hostID == "" {
			return
		}
		bucket := hostAgentByIP[ip]
		if bucket == nil {
			bucket = make(map[string]struct{})
			hostAgentByIP[ip] = bucket
		}
		bucket[hostID] = struct{}{}
		ips := hostIPsByID[hostID]
		if ips == nil {
			ips = make(map[string]struct{})
			hostIPsByID[hostID] = ips
		}
		ips[ip] = struct{}{}
	}
	for _, host := range s.Hosts {
		if host.ID != "" {
			validHostAgentIDs[host.ID] = true
			hostByID[host.ID] = host
			addHostAlias(host.Hostname, host.ID)
			// Also index by short hostname
			if idx := strings.Index(host.Hostname, "."); idx > 0 {
				addHostAlias(host.Hostname[:idx], host.ID)
			}
			addHostIP(host.ReportIP, host.ID)
			for _, iface := range host.NetworkInterfaces {
				for _, address := range iface.Addresses {
					addHostIP(address, host.ID)
				}
			}
		}
	}

	// sharedAgentProvesNodePair applies the stronger boundary required when a
	// host agent is already linked to a node from another provider instance.
	// A unique short hostname is only unique in the current snapshot, not in
	// the operator's estate: during sequential setup, the first pve01 agent
	// must not be lent to a later pve01 from another standalone connection.
	// Preserve legitimate split views when the same agent strongly bridges
	// both endpoints through an exact IP or a full (dotted) hostname.
	hostStronglyCorroboratesNode := func(hostID string, node Node) bool {
		host, ok := hostByID[hostID]
		return ok && hostReportsNodeEndpoint(host, node)
	}
	sharedAgentProvesNodePair := func(hostID string, existing, candidate Node) bool {
		if nodeCrossViewMergeProven(existing, candidate) {
			return true
		}
		if normalizeNodeIdentityPart(existing.ClusterName) != "" ||
			normalizeNodeIdentityPart(candidate.ClusterName) != "" {
			return false
		}
		return hostStronglyCorroboratesNode(hostID, existing) &&
			hostStronglyCorroboratesNode(hostID, candidate)
	}
	hostAlreadyClaimsDifferentNode := func(hostID string, node Node) bool {
		linkedKey := linkedHostToKey[strings.TrimSpace(hostID)]
		if linkedKey == "" {
			return false
		}
		existing, ok := nodeMap[linkedKey]
		return ok && !sharedAgentProvesNodePair(hostID, existing, node)
	}

	// Hostname and address matches are weak evidence: two clusters can reuse
	// the same node names, and sites that reuse RFC1918 ranges can present the
	// same endpoint IP for different machines. Reject a candidate agent when
	// the evidence we do hold contradicts the node - the agent's linked nodes
	// live in a different named cluster, carry a different TLS certificate
	// fingerprint, or the node's endpoint IP is absent from the IPs the agent
	// reports. A node reached through NAT or an IP proxy gives that last mismatch
	// with its own agent too, so its inventory can answer it.
	inventory := newNodeInventoryIndex(nodeMap, dedupedNodes)
	hostContradictsNode := func(hostID string, node Node) bool {
		if hostAlreadyClaimsDifferentNode(hostID, node) {
			return true
		}
		if hints := agentClusterHints[hostID]; len(hints) > 0 {
			if cluster := normalizeNodeIdentityPart(node.ClusterName); cluster != "" {
				if _, sameCluster := hints[cluster]; !sameCluster {
					return true
				}
			}
		}
		if fingerprint := normalizeNodeTLSFingerprint(node.TLSFingerprint); fingerprint != "" {
			if hints := agentFingerprintHints[hostID]; len(hints) > 0 {
				if _, sameMachine := hints[fingerprint]; !sameMachine {
					return true
				}
			}
		}
		return hostID != "" && inventory.endpointContradicts(node, hostByID[hostID])
	}

	// Add or update nodes from this instance
	for _, node := range dedupedNodes {
		// Preserve existing link if we had one, but only if the host agent still exists
		if existingLink, ok := existingNodeLinks[node.ID]; ok {
			if validHostAgentIDs[existingLink] && !hostContradictsNode(existingLink, node) {
				node.LinkedAgentID = existingLink
			}
			// If host agent no longer exists, leave LinkedAgentID empty (stale reference cleared)
		}
		// Fallback: preserve link by logical identity when node IDs changed across polls.
		if node.LinkedAgentID == "" {
			if existingLink, ok := existingNodeLinksByLogicalKey[nodeLogicalKey(node)]; ok {
				if validHostAgentIDs[existingLink] && !hostContradictsNode(existingLink, node) {
					node.LinkedAgentID = existingLink
				}
			}
		}
		endpointCandidateCount := 0
		endpointCandidates := make(map[string]struct{})
		if node.LinkedAgentID == "" {
			endpoint := extractHostEndpoint(node.Host)
			if ip := normalizeIPAddress(endpoint); ip != "" {
				if ids, ok := hostAgentByIP[ip]; ok {
					// An address match alone is not machine identity across
					// sites that reuse RFC1918 ranges: the cluster and
					// fingerprint evidence must not contradict.
					for hostID := range ids {
						if !hostContradictsNode(hostID, node) {
							endpointCandidates[hostID] = struct{}{}
						}
					}
				}
			} else if endpoint != "" {
				if ids, ok := hostAgentByHostname[strings.ToLower(endpoint)]; ok {
					for hostID := range ids {
						if !hostContradictsNode(hostID, node) {
							endpointCandidates[hostID] = struct{}{}
						}
					}
				}
				if short := shortHostname(endpoint); short != "" && short != strings.ToLower(endpoint) {
					if ids, ok := hostAgentByHostname[short]; ok {
						for hostID := range ids {
							if !hostContradictsNode(hostID, node) {
								endpointCandidates[hostID] = struct{}{}
							}
						}
					}
				}
			}
			endpointCandidateCount = len(endpointCandidates)
			if endpointCandidateCount == 1 {
				for hostID := range endpointCandidates {
					node.LinkedAgentID = hostID
				}
			}
		}
		// If no existing link and endpoint evidence was absent, try to match by hostname.
		if node.LinkedAgentID == "" && endpointCandidateCount == 0 {
			nodeName := normalizeNodeIdentityPart(node.Name)
			candidates := make(map[string]struct{})
			if nodeName != "" {
				if ids, ok := hostAgentByHostname[nodeName]; ok {
					for hostID := range ids {
						if !hostContradictsNode(hostID, node) {
							candidates[hostID] = struct{}{}
						}
					}
				}
				if idx := strings.Index(nodeName, "."); idx > 0 {
					if ids, ok := hostAgentByHostname[nodeName[:idx]]; ok {
						for hostID := range ids {
							if !hostContradictsNode(hostID, node) {
								candidates[hostID] = struct{}{}
							}
						}
					}
				}
			}
			if len(candidates) == 1 {
				for hostID := range candidates {
					node.LinkedAgentID = hostID
				}
			}
		}

		// A split agent is no evidence of this node's identity either, so
		// hold the link back before the merge key reads it.
		holdBackSplitNodeLink(s.nodeAgentSplits, &node, hostByID)
		primaryKey := nodeLogicalKey(node)
		targetKey := resolveNodeMergeKey(primaryKey, node, nodeMap, nodeAliasToKey, ambiguousNodeAliases)
		if node.LinkedAgentID != "" {
			if _, ambiguous := ambiguousLinkedHosts[node.LinkedAgentID]; !ambiguous {
				if linkedKey := linkedHostToKey[node.LinkedAgentID]; linkedKey != "" {
					// A shared agent identity must never collapse two different
					// named clusters into one node slot - and because agents
					// key on /etc/machine-id, which cloned deployments reuse
					// across unrelated machines, a cross-instance fold needs
					// positive same-machine proof, not just the absence of a
					// contradiction.
					if existing, ok := nodeMap[linkedKey]; !ok || sharedAgentProvesNodePair(node.LinkedAgentID, existing, node) {
						targetKey = linkedKey
					}
				}
			}
		}
		if targetKey == "" {
			targetKey = "id:" + normalizeNodeIdentityPart(node.ID)
		}
		if targetKey == "id:" {
			targetKey = "instance:" + normalizeNodeIdentityPart(instanceName) + ":" + normalizeNodeIdentityPart(node.Name)
		}
		if node.LinkedAgentID == "" {
			if existing, ok := nodeMap[targetKey]; ok {
				if validHostAgentIDs[existing.LinkedAgentID] {
					node.LinkedAgentID = existing.LinkedAgentID
					holdBackSplitNodeLink(s.nodeAgentSplits, &node, hostByID)
				}
			}
		}

		if existing, ok := nodeMap[targetKey]; ok {
			nodeMap[targetKey] = preferNodeForMerge(existing, node)
		} else {
			nodeMap[targetKey] = node
		}
		registerNodeAliases(nodeAliasToKey, ambiguousNodeAliases, nodeEndpointMergeAliases(node), targetKey)
		registerLinkedHostKey(node.LinkedAgentID, targetKey)
	}

	// Convert map back to slice
	newNodes := make([]Node, 0, len(nodeMap))
	for _, node := range nodeMap {
		newNodes = append(newNodes, node)
	}

	// Sort nodes by name to ensure consistent ordering
	sort.Slice(newNodes, func(i, j int) bool {
		return newNodes[i].Name < newNodes[j].Name
	})

	reconcileHostNodeLinksLocked(s.Hosts, newNodes, s.nodeAgentSplits)

	s.Nodes = newNodes
	s.LastUpdate = time.Now()
}

// UpdateVMs updates the VMs in the state
func (s *State) UpdateVMs(vms []VM) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cloned := cloneVMs(vms)
	if cloned == nil {
		cloned = []VM{}
	}
	s.VMs = cloned
	s.LastUpdate = time.Now()
}

func updateSliceByInstanceWithBackup[T any, K int | int64](
	existing []T,
	newItems []T,
	instanceName string,
	getID func(T) string,
	getInstance func(T) string,
	getVMID func(T) K,
	getLastBackup func(T) time.Time,
	carryBackupState func(item T, prev T) T,
	clone func(T) T,
	less func([]T, int, int) bool,
) []T {
	// Keep the working indexes small. VM and container records are too large
	// to store inline in a Go map, so mapping them by value allocates another
	// whole row per entry before we even build the published slice.
	type rowSource struct {
		index    int
		incoming bool
	}
	existingByVMID := make(map[K]int)
	byID := make(map[string]rowSource)
	for i, item := range existing {
		if getInstance(item) == instanceName {
			existingByVMID[getVMID(item)] = i
		} else {
			byID[getID(item)] = rowSource{index: i}
		}
	}
	// Last incoming row per ID wins, as before. Clone only those winners.
	for i, item := range newItems {
		byID[getID(item)] = rowSource{index: i, incoming: true}
	}

	result := make([]T, 0, len(byID))
	for _, row := range byID {
		if !row.incoming {
			result = append(result, existing[row.index])
			continue
		}
		item := clone(newItems[row.index])
		// Guest polls know nothing about backups (LastBackup arrives zero);
		// carry the previously computed backup state forward so it survives
		// until the next SyncGuestBackupTimes pass recomputes it.
		if prev, ok := existingByVMID[getVMID(item)]; ok && getLastBackup(item).IsZero() {
			item = carryBackupState(item, existing[prev])
		}
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool { return less(result, i, j) })
	return result
}

func updateSliceForInstance[T any, K int | int64](
	s *State,
	slicePtr *[]T,
	newItems []T,
	instanceName string,
	getID func(T) string,
	getInstance func(T) string,
	getVMID func(T) K,
	getLastBackup func(T) time.Time,
	carryBackupState func(item T, prev T) T,
	clone func(T) T,
	less func([]T, int, int) bool,
) {
	s.mu.Lock()
	defer s.mu.Unlock()

	*slicePtr = updateSliceByInstanceWithBackup(
		*slicePtr, newItems, instanceName,
		getID, getInstance, getVMID, getLastBackup, carryBackupState, clone, less,
	)
	s.LastUpdate = time.Now()
}

// UpdateVMsForInstance updates VMs for a specific instance, merging with existing VMs
func (s *State) UpdateVMsForInstance(instanceName string, vms []VM) {
	updateSliceForInstance(
		s, &s.VMs, vms, instanceName,
		func(vm VM) string { return vm.ID },
		func(vm VM) string { return vm.Instance },
		func(vm VM) int { return vm.VMID },
		func(vm VM) time.Time { return vm.LastBackup },
		func(vm VM, prev VM) VM {
			vm.LastBackup = prev.LastBackup
			vm.BackupInProgress = prev.BackupInProgress
			return vm
		},
		cloneVM,
		func(items []VM, i, j int) bool { return items[i].VMID < items[j].VMID },
	)
}

// UpdateContainers updates the containers in the state
func (s *State) UpdateContainers(containers []Container) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cloned := cloneContainers(containers)
	if cloned == nil {
		cloned = []Container{}
	}
	s.Containers = cloned
	s.LastUpdate = time.Now()
}

// runningBackupTaskMaxAge bounds how long unfinished backup evidence (a
// vzdump task still listed as running, or a manifest-less PBS snapshot) keeps
// reporting a guest as backing up. Task lists stop refreshing for an
// unreachable instance, partial snapshots survive interrupted syncs, and a
// wedged multi-day backup is not a state worth advertising as "running" on
// the guest badge.
const runningBackupTaskMaxAge = 24 * time.Hour

// backupKey creates a composite key for backup matching using instance and VMID.
// This ensures backups are correctly matched to guests even when VMIDs are reused across instances.
func backupKey(instance string, vmid int) string {
	return instance + "-" + strconv.Itoa(vmid)
}

type localBackupSubjectKey struct {
	instance, guestType string
	vmid                int
}

// localBackupGuestType keeps explicit archive kinds consistent between date
// selection and placement alignment. An untyped legacy row keeps its existing
// best-effort VMID lookup; an explicitly unknown or contradictory kind never
// uses that fallback.
func localBackupGuestType(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "qemu", "vm":
		return "vm"
	case "lxc", "ct":
		return "ct"
	case "":
		return ""
	default:
		return "unknown"
	}
}

// GuestKind returns "vm" or "ct" for a retained archive, "" when the record has
// no type and "unknown" for any other. A VMID can be reused by the other guest
// kind, and the archive still belongs to the guest that wrote it.
func (b StorageBackup) GuestKind() string {
	return localBackupGuestType(b.Type)
}

// UpdatePBSGuestConfirmationsForInstance replaces the PVE-side PBS snapshot
// evidence for one connection. Pass an empty slice when the connection's
// storage poll saw no pbs-type storage content so stale evidence cannot
// outlive the snapshots it described.
func (s *State) UpdatePBSGuestConfirmationsForInstance(instanceName string, confirmations []PBSGuestConfirmation) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.pbsGuestConfirmations == nil {
		s.pbsGuestConfirmations = make(map[string]map[PBSGuestConfirmation]struct{})
	}
	if len(confirmations) == 0 {
		delete(s.pbsGuestConfirmations, instanceName)
		return
	}
	set := make(map[PBSGuestConfirmation]struct{}, len(confirmations))
	for _, confirmation := range confirmations {
		confirmation.BackupType = strings.ToLower(strings.TrimSpace(confirmation.BackupType))
		confirmation.Storage = strings.TrimSpace(confirmation.Storage)
		if confirmation.Storage == "" {
			// Without the originating storage the evidence cannot be tested
			// for exclusivity or preserved across a partial poll failure.
			continue
		}
		if (confirmation.BackupType != "vm" && confirmation.BackupType != "ct") || confirmation.VMID <= 0 || confirmation.Time <= 0 {
			continue
		}
		set[confirmation] = struct{}{}
	}
	if len(set) == 0 {
		delete(s.pbsGuestConfirmations, instanceName)
		return
	}
	s.pbsGuestConfirmations[instanceName] = set
}

// PBSGuestConfirmationsForInstance returns the PVE-side PBS snapshot evidence
// currently held for one connection. Callers use it to carry forward the
// evidence of storages whose content query failed this cycle, so a partial
// poll failure cannot evict attribution and flip guests between cycles
// (#1639).
func (s *State) PBSGuestConfirmationsForInstance(instanceName string) []PBSGuestConfirmation {
	s.mu.RLock()
	defer s.mu.RUnlock()

	set, ok := s.pbsGuestConfirmations[instanceName]
	if !ok || len(set) == 0 {
		return nil
	}
	out := make([]PBSGuestConfirmation, 0, len(set))
	for confirmation := range set {
		out = append(out, confirmation)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Storage != out[j].Storage {
			return out[i].Storage < out[j].Storage
		}
		if out[i].BackupType != out[j].BackupType {
			return out[i].BackupType < out[j].BackupType
		}
		if out[i].VMID != out[j].VMID {
			return out[i].VMID < out[j].VMID
		}
		return out[i].Time < out[j].Time
	})
	return out
}

// PBSSnapshotRef names one PBS guest snapshot by what a PVE storage listing and
// a PBS listing both report about it.
type PBSSnapshotRef struct {
	BackupType string
	VMID       int
	Time       int64
}

// PBSExclusiveConfirmers returns, per snapshot, the PVE connection whose
// non-overlapping storage view listed it.
func (s *State) PBSExclusiveConfirmers() map[PBSSnapshotRef]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return pbsExclusiveConfirmers(s.pbsGuestConfirmations)
}

// PVE-side confirmations say a connection's own pbs-type storage listed a
// snapshot. That is visibility, not authorship: a shared token, a synced
// datastore, or an offsite copy all make another cluster's snapshots appear in
// this cluster's listing. Only a storage view that never lists a snapshot some
// other connection also lists can be treated as authorship evidence; an
// overlapping view has demonstrated it sees other clusters' snapshots, so
// nothing it lists attributes anything (#1639).
func pbsExclusiveConfirmers(confirmationsByInstance map[string]map[PBSGuestConfirmation]struct{}) map[PBSSnapshotRef]string {
	snapshotRef := func(confirmation PBSGuestConfirmation) PBSSnapshotRef {
		return PBSSnapshotRef{BackupType: confirmation.BackupType, VMID: confirmation.VMID, Time: confirmation.Time}
	}

	// Keep one compact connection ID per snapshot, regardless of how many
	// storage views listed it. Zero means a cross-connection overlap.
	connections := make([]string, 0, len(confirmationsByInstance))
	seenBy := make(map[PBSSnapshotRef]int)
	overlaps := 0
	for instanceName, confirmations := range confirmationsByInstance {
		connections = append(connections, instanceName)
		id := len(connections)
		for confirmation := range confirmations {
			ref := snapshotRef(confirmation)
			if first, seen := seenBy[ref]; !seen {
				seenBy[ref] = id
			} else if first != 0 && first != id {
				seenBy[ref] = 0
				overlaps++
			}
		}
	}
	if overlaps == len(seenBy) {
		// Nothing can be confirmed when all sightings are shared.
		return map[PBSSnapshotRef]string{}
	}
	owners := make(map[PBSSnapshotRef]string, len(seenBy)-overlaps)
	if overlaps == 0 {
		for ref, id := range seenBy {
			owners[ref] = connections[id-1]
		}
		return owners
	}

	for instanceName, confirmations := range confirmationsByInstance {
		// Every view that listed an overlapping snapshot is shared. Remove
		// the entire view, not just the overlapping row, while preserving
		// any other private view on this connection with the same snapshot.
		var sharedStorages map[string]struct{}
		for confirmation := range confirmations {
			if seenBy[snapshotRef(confirmation)] == 0 {
				if sharedStorages == nil {
					sharedStorages = make(map[string]struct{})
				}
				sharedStorages[confirmation.Storage] = struct{}{}
			}
		}
		for confirmation := range confirmations {
			if _, shared := sharedStorages[confirmation.Storage]; !shared {
				owners[snapshotRef(confirmation)] = instanceName
			}
		}
	}
	return owners
}

// SyncGuestBackupTimes updates LastBackup and BackupInProgress on VMs and
// Containers from storage backups, PBS backups, and running backup tasks.
// LastBackup only ever reflects completed backups; in-flight PBS snapshots
// and partial vzdump archives surface through BackupInProgress instead.
// Call this after updating storage backups or PBS backups to ensure guest backup indicators are accurate.
// Matching is done by instance+VMID to prevent cross-instance VMID collisions, and
// AttributePBSBackups decides which guest owns each PBS snapshot.
func (s *State) SyncGuestBackupTimes() {
	s.mu.Lock()
	defer s.mu.Unlock()

	// A retained archive may belong to the other guest kind after VMID reuse.
	// Keep its kind as well as its connection; the live occupant cannot turn
	// a removed VM's archive into an LXC backup (or the reverse).
	latestBackup := make(map[localBackupSubjectKey]time.Time)

	// Guests with a backup running right now: a live vzdump task is the
	// authoritative PVE-side signal. Partial artifacts (an in-flight PBS
	// snapshot, a half-written vzdump archive) are collected separately
	// below so they can surface as "backup running" without ever advancing
	// the last-completed-backup age.
	runningBackupTask := make(map[string]struct{})
	runningTaskCutoff := time.Now().Add(-runningBackupTaskMaxAge)
	for _, task := range s.PVEBackups.BackupTasks {
		if task.VMID <= 0 || task.Instance == "" || !task.EndTime.IsZero() {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(task.Status))
		if status != "" && status != "running" {
			continue
		}
		// Task lists stop refreshing when an instance goes unreachable, so a
		// stale "running" entry must eventually age out rather than pin the
		// guest in a backup-running state forever. ObservedAt refreshes on
		// every poll; tasks synthesized from job logs carry only StartTime.
		observed := task.ObservedAt
		if observed.IsZero() {
			observed = task.StartTime
		}
		if observed.Before(runningTaskCutoff) {
			continue
		}
		runningBackupTask[backupKey(task.Instance, task.VMID)] = struct{}{}
	}

	// Process PVE storage backups
	for _, backup := range s.PVEBackups.StorageBackups {
		if backup.VMID <= 0 || backup.Instance == "" {
			continue
		}
		if backup.InProgress {
			// A partial file is not a completed backup; the running-task set
			// above already reports the guest as backing up.
			continue
		}
		key := localBackupSubjectKey{backup.Instance, localBackupGuestType(backup.Type), backup.VMID}
		if existing, ok := latestBackup[key]; !ok || backup.Time.After(existing) {
			latestBackup[key] = backup.Time
		}
	}
	latestLocalBackup := func(instance string, vmid int, guestType string) time.Time {
		latest := latestBackup[localBackupSubjectKey{instance, guestType, vmid}]
		// Preserve best-effort matching only for an absent legacy discriminator.
		// An explicitly unknown kind cannot establish either guest's identity.
		if untyped := latestBackup[localBackupSubjectKey{instance, "", vmid}]; untyped.After(latest) {
			latest = untyped
		}
		return latest
	}

	// Process PBS backups. In-flight snapshots are kept apart: they only feed the
	// backup-running flag, never the completed-backup ages.
	type pbsGuestKey struct {
		instance string
		subject  pbsBackupSubject
	}
	latestPBSBackup := make(map[pbsGuestKey]time.Time)
	latestPBSInFlight := make(map[pbsGuestKey]time.Time)
	guestInstances := s.pbsGuestInstancesLocked()
	for i, backup := range s.PBSBackups {
		if guestInstances[i] == "" {
			continue
		}
		subject, ok := subjectOfPBSBackup(backup)
		if !ok {
			continue
		}
		key := pbsGuestKey{instance: guestInstances[i], subject: subject}
		latest := latestPBSBackup
		if backup.InProgress {
			// When task visibility is unavailable, retain the conservative
			// historical behaviour and report a manifestless snapshot as
			// running. With an authoritative running-task read, only a live
			// writer may drive the guest badge; failed sync artifacts remain
			// incomplete but no longer pin "Backup Running" indefinitely.
			if backup.WriteActivityObserved && !backup.WriteActive {
				continue
			}
			latest = latestPBSInFlight
		}
		if backup.BackupTime.After(latest[key]) {
			latest[key] = backup.BackupTime
		}
	}

	// Update VMs - recompute from current backup evidence instead of preserving stale values
	for i := range s.VMs {
		lastBackup := latestLocalBackup(s.VMs[i].Instance, s.VMs[i].VMID, "vm")
		key := backupKey(s.VMs[i].Instance, s.VMs[i].VMID)
		// Check if PBS has a more recent backup
		guestKey := pbsGuestKey{instance: s.VMs[i].Instance, subject: pbsBackupSubject{backupType: "vm", vmid: s.VMs[i].VMID}}
		pbsTime := latestPBSBackup[guestKey]
		if !pbsTime.IsZero() {
			if lastBackup.IsZero() || pbsTime.After(lastBackup) {
				lastBackup = pbsTime
			}
		}
		s.VMs[i].LastBackup = lastBackup
		_, taskRunning := runningBackupTask[key]
		// A manifest-less PBS snapshot that is not newer than the guest's last
		// completed backup is a partial copy left behind by an interrupted
		// sync, not a backup being written now, and one older than the
		// running-task cutoff has been abandoned. Neither may pin the guest
		// as backing up (#1815).
		inFlight := latestPBSInFlight[guestKey]
		s.VMs[i].BackupInProgress = taskRunning ||
			(inFlight.After(lastBackup) && !inFlight.Before(runningTaskCutoff))
	}

	// Update Containers - recompute from current backup evidence instead of preserving stale values
	for i := range s.Containers {
		lastBackup := latestLocalBackup(s.Containers[i].Instance, s.Containers[i].VMID, "ct")
		key := backupKey(s.Containers[i].Instance, s.Containers[i].VMID)
		// Check if PBS has a more recent backup
		guestKey := pbsGuestKey{instance: s.Containers[i].Instance, subject: pbsBackupSubject{backupType: "ct", vmid: s.Containers[i].VMID}}
		pbsTime := latestPBSBackup[guestKey]
		if !pbsTime.IsZero() {
			if lastBackup.IsZero() || pbsTime.After(lastBackup) {
				lastBackup = pbsTime
			}
		}
		s.Containers[i].LastBackup = lastBackup
		_, taskRunning := runningBackupTask[key]
		// Same partial-copy and abandonment guards as the VM loop (#1815).
		inFlight := latestPBSInFlight[guestKey]
		s.Containers[i].BackupInProgress = taskRunning ||
			(inFlight.After(lastBackup) && !inFlight.Before(runningTaskCutoff))
	}

	s.LastUpdate = time.Now()
}

// UpdateContainersForInstance updates containers for a specific instance, merging with existing containers
func (s *State) UpdateContainersForInstance(instanceName string, containers []Container) {
	updateSliceForInstance(
		s, &s.Containers, containers, instanceName,
		func(ct Container) string { return ct.ID },
		func(ct Container) string { return ct.Instance },
		func(ct Container) int { return ct.VMID },
		func(ct Container) time.Time { return ct.LastBackup },
		func(ct Container, prev Container) Container {
			ct.LastBackup = prev.LastBackup
			ct.BackupInProgress = prev.BackupInProgress
			return ct
		},
		cloneContainer,
		func(items []Container, i, j int) bool { return items[i].VMID < items[j].VMID },
	)
}

// UpsertDockerHost inserts or updates a Docker host in state.
func (s *State) UpsertDockerHost(host DockerHost) {
	s.mu.Lock()
	defer s.mu.Unlock()

	host = cloneDockerHost(host)

	updated := false
	for i, existing := range s.DockerHosts {
		if existing.ID == host.ID {
			// Preserve custom display name if it was set
			if existing.CustomDisplayName != "" {
				host.CustomDisplayName = existing.CustomDisplayName
			}
			// Preserve Hidden and PendingUninstall flags
			host.Hidden = existing.Hidden
			host.PendingUninstall = existing.PendingUninstall
			// Preserve Command if it exists
			if existing.Command != nil {
				host.Command = cloneDockerHostCommandStatus(existing.Command)
			}
			s.DockerHosts[i] = host
			updated = true
			break
		}
	}

	if !updated {
		s.DockerHosts = append(s.DockerHosts, host)
	}

	sort.Slice(s.DockerHosts, func(i, j int) bool {
		return s.DockerHosts[i].Hostname < s.DockerHosts[j].Hostname
	})

	s.LastUpdate = time.Now()
}

// RemoveDockerHost removes a docker host by ID and returns the removed host.
func (s *State) RemoveDockerHost(hostID string) (DockerHost, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, host := range s.DockerHosts {
		if host.ID == hostID {
			// Remove the host while preserving slice order
			s.DockerHosts = append(s.DockerHosts[:i], s.DockerHosts[i+1:]...)
			s.LastUpdate = time.Now()
			return cloneDockerHost(host), true
		}
	}

	return DockerHost{}, false
}

// ClearAllDockerHosts removes all docker hosts from the state.
// This is used during initial security setup to clear any docker hosts that may have
// connected during the brief unauthenticated window before credentials were configured.
func (s *State) ClearAllDockerHosts() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	count := len(s.DockerHosts)
	s.DockerHosts = []DockerHost{}
	s.LastUpdate = time.Now()
	return count
}

// SetDockerHostStatus updates the status of a docker host if present.
func (s *State) SetDockerHostStatus(hostID, status string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := false
	for i, host := range s.DockerHosts {
		if host.ID == hostID {
			if host.Status != status {
				host.Status = status
				s.DockerHosts[i] = host
				s.LastUpdate = time.Now()
			}
			changed = true
			break
		}
	}

	return changed
}

// SetDockerHostIdentityConflict records that several machines report as one
// Docker host, without touching the readings of the report that was accepted.
func (s *State) SetDockerHostIdentityConflict(hostID string, conflict *DockerHostIdentityConflict) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.DockerHosts {
		if s.DockerHosts[i].ID == hostID {
			s.DockerHosts[i].IdentityConflict = cloneDockerHostIdentityConflict(conflict)
			s.LastUpdate = time.Now()
			return
		}
	}
}

// SetDockerHostHidden updates the hidden status of a docker host and returns the updated host.
func (s *State) SetDockerHostHidden(hostID string, hidden bool) (DockerHost, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, host := range s.DockerHosts {
		if host.ID == hostID {
			host.Hidden = hidden
			s.DockerHosts[i] = host
			s.LastUpdate = time.Now()
			return cloneDockerHost(host), true
		}
	}

	return DockerHost{}, false
}

// SetDockerHostPendingUninstall updates the pending uninstall status of a docker host and returns the updated host.
func (s *State) SetDockerHostPendingUninstall(hostID string, pending bool) (DockerHost, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, host := range s.DockerHosts {
		if host.ID == hostID {
			host.PendingUninstall = pending
			s.DockerHosts[i] = host
			s.LastUpdate = time.Now()
			return cloneDockerHost(host), true
		}
	}

	return DockerHost{}, false
}

// SetDockerHostCommand updates the active command status for a docker host.
func (s *State) SetDockerHostCommand(hostID string, command *DockerHostCommandStatus) (DockerHost, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	command = cloneDockerHostCommandStatus(command)

	for i, host := range s.DockerHosts {
		if host.ID == hostID {
			host.Command = command
			s.DockerHosts[i] = host
			s.LastUpdate = time.Now()
			return cloneDockerHost(host), true
		}
	}

	return DockerHost{}, false
}

// SetDockerHostCustomDisplayName updates the custom display name for a docker host.
func (s *State) SetDockerHostCustomDisplayName(hostID string, customName string) (DockerHost, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, host := range s.DockerHosts {
		if host.ID == hostID {
			host.CustomDisplayName = customName
			s.DockerHosts[i] = host
			s.LastUpdate = time.Now()
			return cloneDockerHost(host), true
		}
	}

	return DockerHost{}, false
}

// TouchDockerHost updates the last seen timestamp for a docker host.
func (s *State) TouchDockerHost(hostID string, ts time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, host := range s.DockerHosts {
		if host.ID == hostID {
			host.LastSeen = ts
			s.DockerHosts[i] = host
			s.LastUpdate = time.Now()
			return true
		}
	}

	return false
}

// RemoveStaleDockerHosts removes docker hosts that haven't been seen since cutoff.
func (s *State) RemoveStaleDockerHosts(cutoff time.Time) []DockerHost {
	s.mu.Lock()
	defer s.mu.Unlock()

	removed := make([]DockerHost, 0)
	fresh := make([]DockerHost, 0, len(s.DockerHosts))
	for _, host := range s.DockerHosts {
		if host.LastSeen.Before(cutoff) && cutoff.After(host.LastSeen) {
			removed = append(removed, host)
			continue
		}
		fresh = append(fresh, host)
	}

	if len(removed) > 0 {
		s.DockerHosts = fresh
		s.LastUpdate = time.Now()
	}

	return cloneDockerHosts(removed)
}

// GetDockerHost returns one detached source record. Identity resolution belongs
// to the caller; an exact source ID lookup must not clone every peer inventory.
func (s *State) GetDockerHost(hostID string) (DockerHost, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, host := range s.DockerHosts {
		if host.ID == hostID {
			return cloneDockerHost(host), true
		}
	}
	return DockerHost{}, false
}

// GetDockerHosts returns a copy of docker hosts.
func (s *State) GetDockerHosts() []DockerHost {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return cloneDockerHosts(s.DockerHosts)
}

// AddRemovedDockerHost records a removed docker host entry.
func (s *State) AddRemovedDockerHost(entry RemovedDockerHost) {
	s.mu.Lock()
	defer s.mu.Unlock()

	replaced := false
	for i, existing := range s.RemovedDockerHosts {
		if existing.ID == entry.ID {
			s.RemovedDockerHosts[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		s.RemovedDockerHosts = append(s.RemovedDockerHosts, entry)
	}
	sort.Slice(s.RemovedDockerHosts, func(i, j int) bool {
		return s.RemovedDockerHosts[i].RemovedAt.After(s.RemovedDockerHosts[j].RemovedAt)
	})
	s.LastUpdate = time.Now()
}

// RemoveRemovedDockerHost deletes a removed docker host entry by ID.
func (s *State) RemoveRemovedDockerHost(hostID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, entry := range s.RemovedDockerHosts {
		if entry.ID == hostID {
			s.RemovedDockerHosts = append(s.RemovedDockerHosts[:i], s.RemovedDockerHosts[i+1:]...)
			s.LastUpdate = time.Now()
			break
		}
	}
}

// GetRemovedDockerHosts returns a copy of removed docker host entries.
func (s *State) GetRemovedDockerHosts() []RemovedDockerHost {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries := make([]RemovedDockerHost, len(s.RemovedDockerHosts))
	copy(entries, s.RemovedDockerHosts)
	return entries
}

// AddRemovedHostAgent records a removed host agent entry.
func (s *State) AddRemovedHostAgent(entry RemovedHostAgent) {
	s.mu.Lock()
	defer s.mu.Unlock()

	replaced := false
	for i, existing := range s.RemovedHostAgents {
		if existing.ID == entry.ID {
			s.RemovedHostAgents[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		s.RemovedHostAgents = append(s.RemovedHostAgents, entry)
	}
	sort.Slice(s.RemovedHostAgents, func(i, j int) bool {
		return s.RemovedHostAgents[i].RemovedAt.After(s.RemovedHostAgents[j].RemovedAt)
	})
	s.LastUpdate = time.Now()
}

// RemoveRemovedHostAgent deletes a removed host agent entry by ID.
func (s *State) RemoveRemovedHostAgent(hostID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, entry := range s.RemovedHostAgents {
		if entry.ID == hostID {
			s.RemovedHostAgents = append(s.RemovedHostAgents[:i], s.RemovedHostAgents[i+1:]...)
			s.LastUpdate = time.Now()
			break
		}
	}
}

// GetRemovedHostAgents returns a copy of removed host agent entries.
func (s *State) GetRemovedHostAgents() []RemovedHostAgent {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries := make([]RemovedHostAgent, len(s.RemovedHostAgents))
	copy(entries, s.RemovedHostAgents)
	return entries
}

// UpsertKubernetesCluster inserts or updates a Kubernetes cluster in state.
func (s *State) UpsertKubernetesCluster(cluster KubernetesCluster) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cluster = cloneKubernetesCluster(cluster)

	updated := false
	for i, existing := range s.KubernetesClusters {
		if existing.ID == cluster.ID {
			if existing.CustomDisplayName != "" {
				cluster.CustomDisplayName = existing.CustomDisplayName
			}
			cluster.Hidden = existing.Hidden
			cluster.PendingUninstall = existing.PendingUninstall
			s.KubernetesClusters[i] = cluster
			updated = true
			break
		}
	}

	if !updated {
		s.KubernetesClusters = append(s.KubernetesClusters, cluster)
	}

	sort.Slice(s.KubernetesClusters, func(i, j int) bool {
		left := s.KubernetesClusters[i].Name
		right := s.KubernetesClusters[j].Name
		if left == "" {
			left = s.KubernetesClusters[i].ID
		}
		if right == "" {
			right = s.KubernetesClusters[j].ID
		}
		return left < right
	})

	s.LastUpdate = time.Now()
}

// RemoveKubernetesCluster removes a Kubernetes cluster by ID and returns the removed cluster.
func (s *State) RemoveKubernetesCluster(clusterID string) (KubernetesCluster, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, cluster := range s.KubernetesClusters {
		if cluster.ID == clusterID {
			s.KubernetesClusters = append(s.KubernetesClusters[:i], s.KubernetesClusters[i+1:]...)
			s.LastUpdate = time.Now()
			return cloneKubernetesCluster(cluster), true
		}
	}

	return KubernetesCluster{}, false
}

// SetKubernetesClusterStatus updates the status of a kubernetes cluster if present.
func (s *State) SetKubernetesClusterStatus(clusterID, status string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := false
	for i, cluster := range s.KubernetesClusters {
		if cluster.ID == clusterID {
			if cluster.Status != status {
				cluster.Status = status
				s.KubernetesClusters[i] = cluster
				s.LastUpdate = time.Now()
			}
			changed = true
			break
		}
	}
	return changed
}

// SetKubernetesClusterHidden updates the hidden status of a kubernetes cluster and returns the updated cluster.
func (s *State) SetKubernetesClusterHidden(clusterID string, hidden bool) (KubernetesCluster, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, cluster := range s.KubernetesClusters {
		if cluster.ID == clusterID {
			cluster.Hidden = hidden
			s.KubernetesClusters[i] = cluster
			s.LastUpdate = time.Now()
			return cloneKubernetesCluster(cluster), true
		}
	}
	return KubernetesCluster{}, false
}

// SetKubernetesClusterPendingUninstall updates the pending uninstall flag and returns the updated cluster.
func (s *State) SetKubernetesClusterPendingUninstall(clusterID string, pending bool) (KubernetesCluster, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, cluster := range s.KubernetesClusters {
		if cluster.ID == clusterID {
			cluster.PendingUninstall = pending
			s.KubernetesClusters[i] = cluster
			s.LastUpdate = time.Now()
			return cloneKubernetesCluster(cluster), true
		}
	}
	return KubernetesCluster{}, false
}

// SetKubernetesClusterCustomDisplayName updates the custom display name for a kubernetes cluster.
func (s *State) SetKubernetesClusterCustomDisplayName(clusterID string, customName string) (KubernetesCluster, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, cluster := range s.KubernetesClusters {
		if cluster.ID == clusterID {
			cluster.CustomDisplayName = customName
			s.KubernetesClusters[i] = cluster
			s.LastUpdate = time.Now()
			return cloneKubernetesCluster(cluster), true
		}
	}

	return KubernetesCluster{}, false
}

// GetKubernetesClusters returns a copy of kubernetes clusters.
func (s *State) GetKubernetesClusters() []KubernetesCluster {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return cloneKubernetesClusters(s.KubernetesClusters)
}

// AddRemovedKubernetesCluster records a removed kubernetes cluster entry.
func (s *State) AddRemovedKubernetesCluster(entry RemovedKubernetesCluster) {
	s.mu.Lock()
	defer s.mu.Unlock()

	replaced := false
	for i, existing := range s.RemovedKubernetesClusters {
		if existing.ID == entry.ID {
			s.RemovedKubernetesClusters[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		s.RemovedKubernetesClusters = append(s.RemovedKubernetesClusters, entry)
	}
	sort.Slice(s.RemovedKubernetesClusters, func(i, j int) bool {
		return s.RemovedKubernetesClusters[i].RemovedAt.After(s.RemovedKubernetesClusters[j].RemovedAt)
	})
	s.LastUpdate = time.Now()
}

// RemoveRemovedKubernetesCluster deletes a removed kubernetes cluster entry by ID.
func (s *State) RemoveRemovedKubernetesCluster(clusterID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, entry := range s.RemovedKubernetesClusters {
		if entry.ID == clusterID {
			s.RemovedKubernetesClusters = append(s.RemovedKubernetesClusters[:i], s.RemovedKubernetesClusters[i+1:]...)
			s.LastUpdate = time.Now()
			break
		}
	}
}

// GetRemovedKubernetesClusters returns a copy of removed kubernetes cluster entries.
func (s *State) GetRemovedKubernetesClusters() []RemovedKubernetesCluster {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries := make([]RemovedKubernetesCluster, len(s.RemovedKubernetesClusters))
	copy(entries, s.RemovedKubernetesClusters)
	return entries
}

// UpsertHost inserts or updates a generic host in state.
func (s *State) UpsertHost(host Host) {
	s.mu.Lock()
	defer s.mu.Unlock()

	host = cloneHost(host)
	if nodeAgentLinkSplitLocked(s.nodeAgentSplits, s.Nodes, host.LinkedNodeID, host) {
		host.LinkedNodeID = ""
	}
	for i, node := range s.Nodes {
		if host.ID == "" || node.LinkedAgentID != host.ID {
			continue
		}
		// An operator split holds the link back on both sides, whatever the
		// host's intent.
		split := nodeAgentLinkSplitLocked(s.nodeAgentSplits, s.Nodes, node.ID, host)
		if split && node.ID == host.LinkedNodeID {
			host.LinkedNodeID = ""
		}
		// Legacy one-way links have unknown intent; an unmarked host update
		// cannot authorise their removal (SMART fallback also uses these links).
		if split || (host.NodeLinkSource != "" && node.ID != host.LinkedNodeID) {
			s.Nodes[i].LinkedAgentID = ""
		}
	}

	updated := false
	for i, existing := range s.Hosts {
		if existing.ID == host.ID {
			s.Hosts[i] = host
			updated = true
			break
		}
	}

	if !updated {
		s.Hosts = append(s.Hosts, host)
	}

	sort.Slice(s.Hosts, func(i, j int) bool {
		return s.Hosts[i].Hostname < s.Hosts[j].Hostname
	})

	s.LastUpdate = time.Now()
}

// GetHost returns one detached source record under the same lock and clone
// policy as GetHosts, without copying unrelated sensors or workload inventory.
func (s *State) GetHost(hostID string) (Host, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, host := range s.Hosts {
		if host.ID == hostID {
			return cloneHost(host), true
		}
	}
	return Host{}, false
}

// NodeSplitFromAgent reports whether the operator split the node with this
// connection and name from the host agent with this ID. It reads the state in
// place, so readers that ask once per container do not copy the records. A
// node or agent not in state is not split.
func (s *State) NodeSplitFromAgent(instance, name, agentID string) bool {
	instance = strings.ToLower(strings.TrimSpace(instance))
	name = strings.ToLower(strings.TrimSpace(name))
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.nodeAgentSplits == nil {
		return false
	}
	var host *Host
	for i := range s.Hosts {
		if s.Hosts[i].ID == agentID {
			host = &s.Hosts[i]
			break
		}
	}
	if host == nil {
		return false
	}
	for i := range s.Nodes {
		node := &s.Nodes[i]
		if strings.ToLower(strings.TrimSpace(node.Instance)) == instance &&
			strings.ToLower(strings.TrimSpace(node.Name)) == name {
			return s.nodeAgentSplits.ProxmoxNodeAgentSplit(*node, *host)
		}
	}
	return false
}

// GetNode returns one detached Proxmox node record.
func (s *State) GetNode(nodeID string) (Node, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, node := range s.Nodes {
		if node.ID == nodeID {
			return cloneNode(node), true
		}
	}
	return Node{}, false
}

// GetUniqueNode returns a detached node only when exactly one source record has
// this ID. Callers that admit agent data must not let a duplicate ID choose its
// destination, and need not copy unrelated resources to establish uniqueness.
func (s *State) GetUniqueNode(nodeID string) (Node, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	match := -1
	for i := range s.Nodes {
		if s.Nodes[i].ID == nodeID {
			if match >= 0 {
				return Node{}, false
			}
			match = i
		}
	}
	if match < 0 {
		return Node{}, false
	}
	return cloneNode(s.Nodes[match]), true
}

// GetHosts returns a copy of all generic hosts.
func (s *State) GetHosts() []Host {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return cloneHosts(s.Hosts)
}

// AppendHostIdentities appends one record per generic host to dst, in the same
// order as GetHosts, carrying only what agent identity resolution compares:
// ID, hostname, machine and token IDs, report IP, network interfaces, last report
// time and interval, and any identity conflict. Every other field is zero.
// Accepting a report compares it with every other host, so copying each host's
// disks, sensors and guests there made one report cost the whole fleet (#2199).
// The interfaces and conflict are shared with the state, which replaces them
// rather than changing them in place. Callers must only read them.
func (s *State) AppendHostIdentities(dst []Host) []Host {
	s.mu.RLock()
	defer s.mu.RUnlock()

	dst = slices.Grow(dst, len(s.Hosts))
	for i := range s.Hosts {
		host := &s.Hosts[i]
		dst = append(dst, Host{
			ID:                host.ID,
			Hostname:          host.Hostname,
			MachineID:         host.MachineID,
			TokenID:           host.TokenID,
			ReportIP:          host.ReportIP,
			NetworkInterfaces: host.NetworkInterfaces,
			LastSeen:          host.LastSeen,
			IntervalSeconds:   host.IntervalSeconds,
			IdentityConflict:  host.IdentityConflict,
		})
	}
	return dst
}

// RemoveHost removes a host by ID and returns the removed entry.
func (s *State) RemoveHost(hostID string) (Host, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, host := range s.Hosts {
		if host.ID == hostID {
			s.Hosts = append(s.Hosts[:i], s.Hosts[i+1:]...)
			s.LastUpdate = time.Now()
			return cloneHost(host), true
		}
	}

	return Host{}, false
}

// ClearAllHosts removes all host agents from the state.
// This is used during initial security setup to clear any hosts that may have
// connected during the brief unauthenticated window before credentials were configured.
func (s *State) ClearAllHosts() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	count := len(s.Hosts)
	s.Hosts = []Host{}
	s.LastUpdate = time.Now()
	return count
}

// HostContradictsNodeEndpoint reports whether the addresses an agent reports rule
// out that it runs on the node, by the check UpdateNodesForInstance applies at
// every node poll. A caller that links them on a matching name asks this first,
// or the link would only last until the next poll.
func (s *State) HostContradictsNodeEndpoint(nodeID string, host Host) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	nodes := make(map[string]Node, len(s.Nodes))
	for _, node := range s.Nodes {
		nodes[node.ID] = node
	}
	node, ok := nodes[nodeID]
	return ok && newNodeInventoryIndex(nodes).endpointContradicts(node, host)
}

// LinkNodeToHostAgent updates a PVE node to link to its host agent.
// This is called when a host agent registers and matches a known PVE node by hostname.
// A node the operator split from the agent keeps no link to it.
func (s *State) LinkNodeToHostAgent(nodeID, hostAgentID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, node := range s.Nodes {
		if node.ID == nodeID {
			for _, host := range s.Hosts {
				if host.ID == hostAgentID && nodeAgentLinkSplitLocked(s.nodeAgentSplits, s.Nodes, nodeID, host) {
					return true
				}
			}
			s.Nodes[i].LinkedAgentID = hostAgentID
			s.LastUpdate = time.Now()
			return true
		}
	}
	return false
}

// UnlinkNodesFromHostAgent clears LinkedAgentID from all nodes linked to the given host agent.
// This is called when a host agent is removed to clean up stale references.
func (s *State) UnlinkNodesFromHostAgent(hostAgentID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	count := 0
	for i, node := range s.Nodes {
		if node.LinkedAgentID == hostAgentID {
			s.Nodes[i].LinkedAgentID = ""
			count++
		}
	}
	if count > 0 {
		s.LastUpdate = time.Now()
	}
	return count
}

// LinkHostAgentToNode creates a bidirectional link between a host agent and a PVE node.
// This is used for manual linking when auto-linking can't disambiguate (e.g., multiple nodes
// with the same hostname). Sets LinkedNodeID on the host and LinkedAgentID on the node.
// Returns an error if either the host or node is not found.
func (s *State) LinkHostAgentToNode(hostID, nodeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Find the host
	var hostIdx int = -1
	for i, host := range s.Hosts {
		if host.ID == hostID {
			hostIdx = i
			break
		}
	}
	if hostIdx < 0 {
		return fmt.Errorf("%w: %s", ErrHostAgentNotFound, hostID)
	}

	// Find the node
	var nodeIdx int = -1
	for i, node := range s.Nodes {
		if node.ID == nodeID {
			nodeIdx = i
			break
		}
	}
	if nodeIdx < 0 {
		return fmt.Errorf("%w: %s", ErrNodeNotFound, nodeID)
	}

	// Clear any existing links from this host
	oldNodeID := s.Hosts[hostIdx].LinkedNodeID
	if oldNodeID != "" {
		for i, node := range s.Nodes {
			if node.ID == oldNodeID {
				s.Nodes[i].LinkedAgentID = ""
				break
			}
		}
	}

	// Clear any existing links to the target node (from other hosts)
	for i, host := range s.Hosts {
		if host.LinkedNodeID == nodeID && i != hostIdx {
			s.Hosts[i].LinkedNodeID = ""
		}
	}

	// Create the bidirectional link
	s.Hosts[hostIdx].LinkedNodeID = nodeID
	s.Hosts[hostIdx].LinkedVMID = "" // Clear VM/container links if setting node link
	s.Hosts[hostIdx].LinkedContainerID = ""
	s.Nodes[nodeIdx].LinkedAgentID = hostID

	s.LastUpdate = time.Now()
	return nil
}

// UnlinkHostAgent removes the bidirectional link between a host agent and its PVE node.
// Clears LinkedNodeID on the host and LinkedAgentID on the node.
// Returns true if the host was found and unlinked.
func (s *State) UnlinkHostAgent(hostID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Find the host
	var hostIdx int = -1
	var linkedNodeID string
	for i, host := range s.Hosts {
		if host.ID == hostID {
			hostIdx = i
			linkedNodeID = host.LinkedNodeID
			break
		}
	}

	if hostIdx < 0 || linkedNodeID == "" {
		return false
	}

	// Clear the link on the host
	s.Hosts[hostIdx].LinkedNodeID = ""
	s.Hosts[hostIdx].LinkedVMID = ""
	s.Hosts[hostIdx].LinkedContainerID = ""

	// Clear the link on the node
	for i, node := range s.Nodes {
		if node.ID == linkedNodeID || node.LinkedAgentID == hostID {
			s.Nodes[i].LinkedAgentID = ""
		}
	}

	s.LastUpdate = time.Now()
	return true
}

// UpsertCephCluster inserts or updates a Ceph cluster in the state.
// FSID identifies the physical Ceph cluster across API and host-agent reports.
func (s *State) UpsertCephCluster(cluster CephCluster) CephCluster {
	s.mu.Lock()
	defer s.mu.Unlock()

	cluster = normalizeCephClusterForState(cloneCephCluster(cluster), "")
	var stored CephCluster
	s.CephClusters, stored = upsertCephClusterInSlice(s.CephClusters, cluster)
	sortCephClustersForState(s.CephClusters)

	s.LastUpdate = time.Now()
	return cloneCephCluster(stored)
}

// RemoveHostAgentCephCluster removes the Ceph cluster a host agent reported
// under id, which is the record's ID or, in any case, its FSID. A record the
// Proxmox API describes stays with its poller.
func (s *State) RemoveHostAgentCephCluster(id string) {
	key := strings.ToLower(strings.TrimSpace(id))
	if key == "" {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	filtered := make([]CephCluster, 0, len(s.CephClusters))
	for _, cluster := range s.CephClusters {
		if normalizeCephClusterSource(cluster.Source, cluster.Instance, "") == CephClusterSourceHostAgent &&
			(strings.ToLower(strings.TrimSpace(cluster.ID)) == key || cephClusterFSIDKey(cluster) == key) {
			continue
		}
		filtered = append(filtered, cluster)
	}
	if len(filtered) == len(s.CephClusters) {
		return
	}
	s.CephClusters = filtered
	s.LastUpdate = time.Now()
}

// SetHostStatus updates the status of a host if present.
func (s *State) SetHostStatus(hostID, status string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, host := range s.Hosts {
		if host.ID == hostID {
			if host.Status != status {
				host.Status = status
				s.Hosts[i] = host
				s.LastUpdate = time.Now()
			}
			return true
		}
	}
	return false
}

// SetHostIdentityConflict records that several machines report as one host,
// without touching the readings of the report that was accepted.
func (s *State) SetHostIdentityConflict(hostID string, conflict *HostIdentityConflict) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.Hosts {
		if s.Hosts[i].ID == hostID {
			s.Hosts[i].IdentityConflict = cloneHostIdentityConflict(conflict)
			s.LastUpdate = time.Now()
			return
		}
	}
}

// ExpireHostTelemetry marks a host offline and clears transient operation
// claims that cannot remain authoritative after the reporting lease expires.
// Static topology and health counters remain available as last-known context.
// SMART temperature and I/O readings stay as last-known values, but their
// collection state says they are no longer collected.
//
// lastSeen is the report time the caller judged stale. A host that has
// reported since then is left untouched and nothing is returned, so a report
// accepted between that judgement and this call is never expired.
func (s *State) ExpireHostTelemetry(hostID string, lastSeen time.Time) (Host, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, host := range s.Hosts {
		if host.ID != hostID {
			continue
		}
		if !host.LastSeen.Equal(lastSeen) {
			return Host{}, false
		}
		changed := host.Status != "offline"
		host.Status = "offline"
		for idx := range host.RAID {
			array := &host.RAID[idx]
			if array.Operation != "" || array.RebuildPercent != 0 || array.RebuildSpeed != "" {
				array.Operation = ""
				array.RebuildPercent = 0
				array.RebuildSpeed = ""
				changed = true
			}
		}
		if host.Unraid != nil && (host.Unraid.SyncAction != "" || host.Unraid.SyncProgress != 0) {
			host.Unraid.SyncAction = ""
			host.Unraid.SyncProgress = 0
			changed = true
		}
		for idx := range host.Sensors.SMART {
			if expireHostSMARTReadings(&host.Sensors.SMART[idx]) {
				changed = true
			}
		}
		s.Hosts[i] = host
		if changed {
			s.LastUpdate = time.Now()
		}
		return cloneHost(host), changed
	}
	return Host{}, false
}

// HostAgentStoppedReportingReason is the collection-state reason recorded on
// readings a host agent supplied once its reporting lease has expired.
const HostAgentStoppedReportingReason = "host agent stopped reporting"

// expireHostSMARTReadings marks the temperature and I/O counters of one SMART
// row as no longer collected, keeping their values as last-known evidence.
// Reports from agents that predate collection provenance carry no state, so a
// present reading is treated as collected. It reports whether anything changed.
func expireHostSMARTReadings(disk *HostDiskSMART) bool {
	collection := diskinventory.CloneStatus(disk.Collection)
	if collection == nil {
		collection = &diskinventory.CollectionStatus{}
	}
	temperature := expireCollectedReading(&collection.Temperature, disk.Temperature > 0)
	io := expireCollectedReading(&collection.IO, disk.IO != nil)
	if !temperature && !io {
		return false
	}
	disk.Collection = collection
	return true
}

func expireCollectedReading(status *diskinventory.FieldStatus, hasValue bool) bool {
	switch status.State {
	case diskinventory.FieldAvailable:
	case "":
		if !hasValue {
			return false
		}
	default:
		return false
	}
	*status = diskinventory.Unavailable(status.Source, HostAgentStoppedReportingReason)
	return true
}

// TouchHost updates the last seen timestamp for a host.
func (s *State) TouchHost(hostID string, ts time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, host := range s.Hosts {
		if host.ID == hostID {
			host.LastSeen = ts
			s.Hosts[i] = host
			s.LastUpdate = time.Now()
			return true
		}
	}
	return false
}

// SetHostCommandsEnabled updates the CommandsEnabled flag for a host.
// This allows the UI to immediately reflect config changes without waiting for agent confirmation.
func (s *State) SetHostCommandsEnabled(hostID string, enabled bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, host := range s.Hosts {
		if host.ID == hostID {
			if host.CommandsEnabled != enabled {
				host.CommandsEnabled = enabled
				s.Hosts[i] = host
				s.LastUpdate = time.Now()
			}
			return true
		}
	}
	return false
}

// UpdateStorage updates the storage in the state
func (s *State) UpdateStorage(storage []Storage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cloned := cloneStorages(storage)
	if cloned == nil {
		cloned = []Storage{}
	}
	s.Storage = cloned
	s.LastUpdate = time.Now()
}

func updateSliceByInstance[T any](
	existing []T,
	newItems []T,
	instanceName string,
	getID func(T) string,
	getInstance func(T) string,
	clone func(T) T,
	less func([]T, int, int) bool,
) []T {
	itemMap := make(map[string]T)
	for _, item := range existing {
		if getInstance(item) != instanceName {
			itemMap[getID(item)] = item
		}
	}
	for _, item := range newItems {
		itemMap[getID(item)] = clone(item)
	}
	result := make([]T, 0, len(itemMap))
	for _, item := range itemMap {
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool { return less(result, i, j) })
	return result
}

// UpdatePhysicalDisks updates physical disks for a specific instance
func (s *State) UpdatePhysicalDisks(instanceName string, disks []PhysicalDisk) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.PhysicalDisks = updateSliceByInstance(
		s.PhysicalDisks, disks, instanceName,
		func(d PhysicalDisk) string { return d.ID },
		func(d PhysicalDisk) string { return d.Instance },
		clonePhysicalDisk,
		func(items []PhysicalDisk, i, j int) bool {
			if items[i].Node != items[j].Node {
				return items[i].Node < items[j].Node
			}
			return items[i].DevPath < items[j].DevPath
		},
	)
	s.LastUpdate = time.Now()
}

// UpdateStorageForInstance updates storage for a specific instance, merging with existing storage
func (s *State) UpdateStorageForInstance(instanceName string, storage []Storage) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.Storage = updateSliceByInstance(
		s.Storage, storage, instanceName,
		func(st Storage) string { return st.ID },
		func(st Storage) string { return st.Instance },
		cloneStorage,
		func(items []Storage, i, j int) bool {
			if items[i].Instance == items[j].Instance {
				return items[i].Name < items[j].Name
			}
			return items[i].Instance < items[j].Instance
		},
	)
	s.LastUpdate = time.Now()
}

// UpdateCephClustersForInstance updates Proxmox-API Ceph cluster information for a specific instance.
func (s *State) UpdateCephClustersForInstance(instanceName string, clusters []CephCluster) []CephCluster {
	s.mu.Lock()
	defer s.mu.Unlock()

	filtered := make([]CephCluster, 0, len(s.CephClusters))
	for _, cluster := range s.CephClusters {
		cluster = normalizeCephClusterForState(cluster, "")
		if cluster.Instance == instanceName && normalizeCephClusterSource(cluster.Source, cluster.Instance, "") == CephClusterSourceProxmoxAPI {
			continue
		}
		filtered = append(filtered, cluster)
	}

	stored := make([]CephCluster, 0, len(clusters))
	for _, cluster := range clusters {
		cluster = cloneCephCluster(cluster)
		if strings.TrimSpace(cluster.Instance) == "" {
			cluster.Instance = instanceName
		}
		cluster = normalizeCephClusterForState(cluster, CephClusterSourceProxmoxAPI)
		var reconciled CephCluster
		filtered, reconciled = upsertCephClusterInSlice(filtered, cluster)
		stored = append(stored, reconciled)
	}

	sortCephClustersForState(filtered)
	s.CephClusters = filtered
	s.LastUpdate = time.Now()
	return cloneCephClusters(stored)
}

// UpdatePBSInstances updates the PBS instances in the state
func (s *State) UpdatePBSInstances(instances []PBSInstance) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cloned := clonePBSInstances(instances)
	if cloned == nil {
		cloned = []PBSInstance{}
	}
	s.PBSInstances = cloned
	s.LastUpdate = time.Now()
}

// UpdatePBSInstance updates a single PBS instance in the state, merging with existing instances
func (s *State) UpdatePBSInstance(instance PBSInstance) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Find and update existing instance or append new one
	found := false
	instance = clonePBSInstance(instance)

	for i, existing := range s.PBSInstances {
		if existing.ID == instance.ID {
			s.PBSInstances[i] = instance
			found = true
			break
		}
	}

	if !found {
		s.PBSInstances = append(s.PBSInstances, instance)
	}

	s.LastUpdate = time.Now()
}

// PBSJobHealthEvidence returns the job results last stored for one PBS
// instance, so the next poll can tell a job's recovery from a missing read.
func (s *State) PBSJobHealthEvidence(instanceID string) []PBSJobHealthEvidence {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, instance := range s.PBSInstances {
		if instance.ID == instanceID {
			return append([]PBSJobHealthEvidence(nil), instance.JobHealthEvidence...)
		}
	}
	return nil
}

// PBSInstanceByID returns a copy of the last stored reading of a PBS instance.
func (s *State) PBSInstanceByID(instanceID string) (PBSInstance, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, instance := range s.PBSInstances {
		if instance.ID == instanceID {
			return clonePBSInstance(instance), true
		}
	}
	return PBSInstance{}, false
}

// UpdatePMGInstances replaces the entire PMG instance list
func (s *State) UpdatePMGInstances(instances []PMGInstance) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cloned := clonePMGInstances(instances)
	if cloned == nil {
		cloned = []PMGInstance{}
	}
	s.PMGInstances = cloned
	s.LastUpdate = time.Now()
}

// UpdatePMGInstance updates or inserts a PMG instance record
func (s *State) UpdatePMGInstance(instance PMGInstance) {
	s.mu.Lock()
	defer s.mu.Unlock()

	instance = clonePMGInstance(instance)

	updated := false
	for i := range s.PMGInstances {
		if s.PMGInstances[i].ID == instance.ID || strings.EqualFold(s.PMGInstances[i].Name, instance.Name) {
			s.PMGInstances[i] = instance
			updated = true
			break
		}
	}

	if !updated {
		s.PMGInstances = append(s.PMGInstances, instance)
	}

	s.LastUpdate = time.Now()
}

// UpdateBackupTasksForInstance updates backup tasks for a specific instance, merging with existing tasks
func (s *State) UpdateBackupTasksForInstance(instanceName string, tasks []BackupTask) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Create a map of existing tasks, excluding those from this instance
	taskMap := make(map[string]BackupTask)
	for _, task := range s.PVEBackups.BackupTasks {
		if task.Instance != instanceName {
			taskMap[task.ID] = task
		}
	}

	// Add or update tasks from this instance
	for _, task := range tasks {
		taskMap[task.ID] = task
	}

	// Convert map back to slice
	newTasks := make([]BackupTask, 0, len(taskMap))
	for _, task := range taskMap {
		newTasks = append(newTasks, task)
	}

	// Sort by start time descending
	sort.Slice(newTasks, func(i, j int) bool {
		return newTasks[i].StartTime.After(newTasks[j].StartTime)
	})

	s.PVEBackups.BackupTasks = newTasks
	s.syncBackupsLocked()
	s.LastUpdate = time.Now()
}

// UpdateStorageBackupsForInstance updates storage backups for a specific instance, merging with existing backups
func (s *State) UpdateStorageBackupsForInstance(instanceName string, backups []StorageBackup) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// When storage is shared across nodes, backups can appear under whichever node reported the content.
	// Align each backup with the guest's current node so the frontend column matches the VM/CT placement.
	// Keep explicit kinds here too: this final state alignment must not undo
	// the collector's refusal to borrow an opposite-kind replacement's node.
	guestNodeBySubject := make(map[localBackupSubjectKey]string)
	for _, vm := range s.VMs {
		if vm.Instance == instanceName && vm.Node != "" {
			guestNodeBySubject[localBackupSubjectKey{instanceName, "vm", vm.VMID}] = vm.Node
			guestNodeBySubject[localBackupSubjectKey{instanceName, "", vm.VMID}] = vm.Node
		}
	}
	for _, ct := range s.Containers {
		if ct.Instance == instanceName && ct.Node != "" {
			guestNodeBySubject[localBackupSubjectKey{instanceName, "ct", ct.VMID}] = ct.Node
			guestNodeBySubject[localBackupSubjectKey{instanceName, "", ct.VMID}] = ct.Node
		}
	}

	normalizedBackups := make([]StorageBackup, 0, len(backups))
	for _, backup := range backups {
		if backup.VMID > 0 {
			key := localBackupSubjectKey{instanceName, localBackupGuestType(backup.Type), backup.VMID}
			if node, ok := guestNodeBySubject[key]; ok {
				backup.Node = node
			}
		}
		normalizedBackups = append(normalizedBackups, backup)
	}

	// Create a map of existing backups, excluding those from this instance
	backupMap := make(map[string]StorageBackup)
	for _, backup := range s.PVEBackups.StorageBackups {
		if backup.Instance != instanceName {
			backupMap[backup.ID] = backup
		}
	}

	// Add or update backups from this instance
	for _, backup := range normalizedBackups {
		backupMap[backup.ID] = backup
	}

	// Convert map back to slice
	newBackups := make([]StorageBackup, 0, len(backupMap))
	for _, backup := range backupMap {
		newBackups = append(newBackups, backup)
	}

	// Sort by time descending
	sort.Slice(newBackups, func(i, j int) bool {
		return newBackups[i].Time.After(newBackups[j].Time)
	})

	s.PVEBackups.StorageBackups = newBackups
	s.syncBackupsLocked()
	s.LastUpdate = time.Now()
}

// UpdateReplicationJobsForInstance updates replication jobs for a specific instance.
func (s *State) UpdateReplicationJobsForInstance(instanceName string, jobs []ReplicationJob) {
	s.mu.Lock()
	defer s.mu.Unlock()

	filtered := make([]ReplicationJob, 0, len(s.ReplicationJobs))
	for _, job := range s.ReplicationJobs {
		if job.Instance != instanceName {
			filtered = append(filtered, job)
		}
	}

	now := time.Now()
	for _, job := range jobs {
		job = cloneReplicationJob(job)
		if job.Instance == "" {
			job.Instance = instanceName
		}
		if job.JobID == "" {
			job.JobID = job.ID
		}
		if job.LastPolled.IsZero() {
			job.LastPolled = now
		}
		filtered = append(filtered, job)
	}

	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Instance == filtered[j].Instance {
			if filtered[i].GuestID == filtered[j].GuestID {
				if filtered[i].JobNumber == filtered[j].JobNumber {
					if filtered[i].JobID == filtered[j].JobID {
						return filtered[i].ID < filtered[j].ID
					}
					return filtered[i].JobID < filtered[j].JobID
				}
				return filtered[i].JobNumber < filtered[j].JobNumber
			}
			if filtered[i].GuestID == 0 || filtered[j].GuestID == 0 {
				return filtered[i].Guest < filtered[j].Guest
			}
			return filtered[i].GuestID < filtered[j].GuestID
		}
		return filtered[i].Instance < filtered[j].Instance
	})

	s.ReplicationJobs = filtered
	s.LastUpdate = now
}

// UpdateGuestSnapshotsForInstance updates guest snapshots for a specific instance, merging with existing snapshots
func (s *State) UpdateGuestSnapshotsForInstance(instanceName string, snapshots []GuestSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Create a map of existing snapshots, excluding those from this instance
	snapshotMap := make(map[string]GuestSnapshot)
	for _, snapshot := range s.PVEBackups.GuestSnapshots {
		if snapshot.Instance != instanceName {
			snapshotMap[snapshot.ID] = snapshot
		}
	}

	// Add or update snapshots from this instance
	for _, snapshot := range snapshots {
		snapshotMap[snapshot.ID] = snapshot
	}

	// Convert map back to slice
	newSnapshots := make([]GuestSnapshot, 0, len(snapshotMap))
	for _, snapshot := range snapshotMap {
		newSnapshots = append(newSnapshots, snapshot)
	}

	// Sort by time descending
	sort.Slice(newSnapshots, func(i, j int) bool {
		return newSnapshots[i].Time.After(newSnapshots[j].Time)
	})

	s.PVEBackups.GuestSnapshots = newSnapshots
	s.syncBackupsLocked()
	s.LastUpdate = time.Now()
}

// SetConnectionHealth updates the connection health for an instance
func (s *State) SetConnectionHealth(instanceID string, healthy bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ConnectionHealth[instanceID] = healthy
	s.frontendRevision.Add(1)
}

// RemoveConnectionHealth removes a connection health entry if it exists.
func (s *State) RemoveConnectionHealth(instanceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.ConnectionHealth, instanceID)
	s.frontendRevision.Add(1)
}

// UpdatePBSBackups updates PBS backups for a specific instance
func (s *State) UpdatePBSBackups(instanceName string, backups []PBSBackup) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Resolve IDs before copying rows. A PBSBackup is larger than an inline
	// Go map value; mapping IDs to whole backups allocates a second row per ID
	// (including unchanged peers) before building the published slice.
	type rowSource struct {
		index    int
		incoming bool
	}
	byID := make(map[string]rowSource)
	for i := range s.PBSBackups {
		backup := &s.PBSBackups[i]
		if backup.Instance != instanceName {
			byID[backup.ID] = rowSource{index: i}
		}
	}

	// The last incoming row for an ID still wins, including over a retained peer.
	for i := range backups {
		byID[backups[i].ID] = rowSource{index: i, incoming: true}
	}

	newBackups := make([]PBSBackup, 0, len(byID))
	for _, row := range byID {
		if row.incoming {
			newBackups = append(newBackups, clonePBSBackup(backups[row.index]))
		} else {
			newBackups = append(newBackups, s.PBSBackups[row.index])
		}
	}

	// Sort by backup time (newest first)
	sort.Slice(newBackups, func(i, j int) bool {
		return newBackups[i].BackupTime.After(newBackups[j].BackupTime)
	})

	s.PBSBackups = newBackups
	s.syncBackupsLocked()
	s.LastUpdate = time.Now()
}

// UpdatePMGBackups updates PMG backups for a specific instance.
func (s *State) UpdatePMGBackups(instanceName string, backups []PMGBackup) {
	s.mu.Lock()
	defer s.mu.Unlock()

	combined := make([]PMGBackup, 0, len(s.PMGBackups)+len(backups))
	for _, backup := range s.PMGBackups {
		if backup.Instance != instanceName {
			combined = append(combined, backup)
		}
	}
	if len(backups) > 0 {
		combined = append(combined, clonePMGBackups(backups)...)
	}

	if len(combined) > 1 {
		sort.Slice(combined, func(i, j int) bool {
			return combined[i].BackupTime.After(combined[j].BackupTime)
		})
	}

	s.PMGBackups = combined
	s.syncBackupsLocked()
	s.LastUpdate = time.Now()
}

// GetContainers returns a copy of all LXC containers.
func (s *State) GetContainers() []Container {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return cloneContainers(s.Containers)
}

// UpdateContainerDockerStatus updates the Docker detection status for a specific container.
func (s *State) UpdateContainerDockerStatus(containerID string, hasDocker bool, checkedAt time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.Containers {
		if s.Containers[i].ID == containerID {
			s.Containers[i].HasDocker = hasDocker
			s.Containers[i].DockerCheckedAt = checkedAt
			s.frontendRevision.Add(1)
			return true
		}
	}
	return false
}

// UpdatePollStats atomically updates performance and stats fields that are
// written at the end of each polling cycle. This prevents data races when
// multiple poll() goroutines run concurrently (e.g. during mock mode transitions).
func (s *State) UpdatePollStats(pollDuration float64, uptime int64, wsClients int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.Performance.LastPollDuration = pollDuration
	s.Stats.PollingCycles++
	s.Stats.Uptime = uptime
	s.Stats.WebSocketClients = wsClients
	s.frontendRevision.Add(1)
}

// SetHostNodeLinkIntent commits operator intent only after durable storage
// accepts the complete set of changed hosts. persist must not call State.
func (s *State) SetHostNodeLinkIntent(hostID, nodeID string, persist func([]Host) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := &State{Hosts: cloneHosts(s.Hosts), Nodes: append([]Node(nil), s.Nodes...)}
	if nodeID != "" {
		if err := next.LinkHostAgentToNode(hostID, nodeID); err != nil {
			return err
		}
	} else if !next.UnlinkHostAgent(hostID) {
		return fmt.Errorf("host not found or not linked to a node")
	}
	var changed []Host
	for i := range next.Hosts {
		h := &next.Hosts[i]
		if h.ID == hostID {
			h.NodeLinkSource = "manual"
			if nodeID == "" {
				h.NodeLinkSource = "unlinked"
			}
			changed = append(changed, *h)
		} else if h.LinkedNodeID != s.Hosts[i].LinkedNodeID {
			h.NodeLinkSource = "unlinked"
			changed = append(changed, *h)
		}
	}
	if persist != nil {
		if err := persist(changed); err != nil {
			return err
		}
	}
	s.Hosts, s.Nodes, s.LastUpdate = next.Hosts, next.Nodes, next.LastUpdate
	return nil
}
