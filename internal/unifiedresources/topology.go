package unifiedresources

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/netip"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	// TopologyDefaultLimit bounds the default number of returned nodes so large
	// estates stay within API, CLI, and MCP response budgets.
	TopologyDefaultLimit = 1000
	// TopologyMaxLimit is the upper bound accepted for TopologyOptions.Limit.
	TopologyMaxLimit = 2000
	// TopologyMaxEdgesPerNodeLimit bounds edges proportional to node limit.
	topologyMaxEdgesCap = 5000

	topologySameFilesystemTolerance = 0.0005
	topologyMinMountFillRatio       = 0.01
	topologyMaxSharedPeerGroup      = 6

	TopologyEvidenceObserved   = "observed"
	TopologyEvidenceConfigured = "configured"
	TopologyEvidenceInferred   = "inferred"
)

// TopologyOptions configures BuildTopology filtering, bounds, and redaction.
type TopologyOptions struct {
	Now              time.Time
	ResourceID       string
	Platform         string
	Network          string
	RelationshipType string
	Anonymize        bool
	SummaryOnly      bool
	Limit            int
}

// TopologySnapshot is the canonical live infrastructure topology graph derived
// from Pulse's unified presentation resources.
type TopologySnapshot struct {
	GeneratedAt time.Time          `json:"generatedAt"`
	Anonymized  bool               `json:"anonymized,omitempty"`
	Summary     TopologySummary    `json:"summary"`
	Networks    []TopologyNetwork  `json:"networks"`
	Nodes       []TopologyNode     `json:"nodes"`
	Edges       []TopologyEdge     `json:"edges"`
	Exposed     []TopologyExposure `json:"exposed"`
}

// TopologySummary summarizes counts for the returned topology slice.
type TopologySummary struct {
	FocusResourceID string `json:"focusResourceId,omitempty"`
	NodeCount       int    `json:"nodeCount"`
	TotalNodeCount  int    `json:"totalNodeCount,omitempty"`
	EdgeCount       int    `json:"edgeCount"`
	TotalEdgeCount  int    `json:"totalEdgeCount,omitempty"`
	NetworkCount    int    `json:"networkCount"`
	ExposedCount    int    `json:"exposedCount"`
	HostCount       int    `json:"hostCount"`
	WorkloadCount   int    `json:"workloadCount"`
	StorageCount    int    `json:"storageCount"`
	CheckCount      int    `json:"checkCount"`
	Limit           int    `json:"limit,omitempty"`
	Truncated       bool   `json:"truncated,omitempty"`
}

// TopologyNetwork describes one discovered network, VLAN bridge, port group,
// or inferred /24 address range.
type TopologyNetwork struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Kind          string   `json:"kind"`
	CIDR          string   `json:"cidr,omitempty"`
	Bridge        string   `json:"bridge,omitempty"`
	VLAN          *int     `json:"vlan,omitempty"`
	MemberCount   int      `json:"memberCount"`
	MemberIDs     []string `json:"memberIds"`
	LinkSpeedMbps int64    `json:"linkSpeedMbps,omitempty"`
	LinkDownCount int      `json:"linkDownCount,omitempty"`
}

// TopologyNode is one infrastructure, workload, storage, availability, ingress,
// or unmonitored gateway node in the topology graph.
type TopologyNode struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Type           string          `json:"type"`
	Platform       string          `json:"platform"`
	Technology     string          `json:"technology,omitempty"`
	Status         string          `json:"status"`
	Health         *ResourceHealth `json:"health,omitempty"`
	ClusterID      string          `json:"clusterId,omitempty"`
	ClusterName    string          `json:"clusterName,omitempty"`
	ParentID       string          `json:"parentId,omitempty"`
	ParentName     string          `json:"parentName,omitempty"`
	Addresses      []string        `json:"addresses,omitempty"`
	DefaultGateway string          `json:"defaultGateway,omitempty"`
	DNSServers     []string        `json:"dnsServers,omitempty"`
	Networks       []string        `json:"networks,omitempty"`
	PublishedPorts []string        `json:"publishedPorts,omitempty"`
	ExposedHosts   []string        `json:"exposedHosts,omitempty"`
	Accelerators   []string        `json:"accelerators,omitempty"`
	ComposeProject string          `json:"composeProject,omitempty"`
	Namespace      string          `json:"namespace,omitempty"`
	Unmonitored    bool            `json:"unmonitored,omitempty"`
	CPUPercent     *float64        `json:"cpuPercent,omitempty"`
	MemoryPercent  *float64        `json:"memoryPercent,omitempty"`
	LinkSpeedMbps  int64           `json:"linkSpeedMbps,omitempty"`
	LinkDownCount  int             `json:"linkDownCount,omitempty"`
}

// TopologyEdge is one relationship between two topology nodes, with explicit
// provenance and evidence kind (observed, configured, or inferred).
type TopologyEdge struct {
	ID           string   `json:"id"`
	SourceID     string   `json:"sourceId"`
	TargetID     string   `json:"targetId"`
	Type         string   `json:"type"`
	Direction    string   `json:"direction"`
	Source       string   `json:"source"`
	EvidenceKind string   `json:"evidenceKind"`
	Detail       string   `json:"detail,omitempty"`
	Ports        []int    `json:"ports,omitempty"`
	Hosts        []string `json:"hosts,omitempty"`
	Confidence   float64  `json:"confidence,omitempty"`
}

// TopologyExposure describes a published port or reverse-proxy/Ingress route.
type TopologyExposure struct {
	ResourceID   string   `json:"resourceId"`
	ResourceName string   `json:"resourceName"`
	ProxyID      string   `json:"proxyId,omitempty"`
	ProxyName    string   `json:"proxyName,omitempty"`
	Kind         string   `json:"kind"`
	Hosts        []string `json:"hosts,omitempty"`
	Ports        []string `json:"ports,omitempty"`
}

var (
	hex64Pattern       = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	dockerVolPathRegex = regexp.MustCompile(`^/var/lib/docker/volumes/([^/]+)/_data(?:/.*)?$`)
	hostLocalPrefixes  = []string{"docker", "podman", "br-", "veth", "virbr", "cni", "flannel", "cali", "kube-ipvs", "tailscale", "wg"}
	systemBindExact    = map[string]bool{
		"/": true, "/etc": true, "/etc/localtime": true, "/etc/timezone": true,
		"/etc/passwd": true, "/etc/group": true, "/etc/hosts": true,
		"/etc/resolv.conf": true, "/var/run": true, "/var/run/docker.sock": true,
		"/run/docker.sock": true, "/var/log": true, "/tmp": true, "/dev": true,
		"/proc": true, "/sys": true, "/lib/modules": true,
	}
	systemBindPrefixes = []string{"/proc/", "/sys/", "/dev/", "/run/", "/var/run/", "/usr/", "/lib/", "/bin/", "/sbin/"}
	dataBackendRepos   = map[string]bool{
		"postgres": true, "postgresql": true, "postgis": true, "timescaledb": true,
		"mysql": true, "mariadb": true, "percona": true,
		"redis": true, "valkey": true, "dragonfly": true, "keydb": true, "memcached": true,
		"mongo": true, "mongodb": true,
		"rabbitmq": true, "nats": true, "kafka": true, "redpanda": true, "mosquitto": true, "emqx": true,
		"clickhouse": true, "clickhouse-server": true, "influxdb": true, "victoriametrics": true, "prometheus": true,
		"elasticsearch": true, "opensearch": true, "meilisearch": true, "typesense": true, "qdrant": true,
		"minio": true, "garage": true, "seaweedfs": true, "cockroach": true,
	}
	defaultDockerNetworkNames = map[string]bool{
		"": true, "bridge": true, "host": true, "none": true, "default": true, "ingress": true,
	}
	knownEdgeSources = map[string]bool{
		"parent": true, "host_socket_table": true, "storage_consumer": true,
		"backup_consumer": true, "storage_nodes": true, "storage_path": true,
		"filesystem_size_match": true, "docker_network_mode": true,
		"traefik_label": true, "caddy_label": true, "docker_volume": true,
		"docker_mount": true, "docker_compose": true, "docker_network": true,
		"k8s_ingress": true, "availability_check": true, "agent_gateway": true,
		"agent_dns": true, "resource_relationship": true,
	}
	edgeSourcePriority = map[string]int{
		"parent":                100,
		"docker_network_mode":   95,
		"traefik_label":         95,
		"caddy_label":           95,
		"k8s_ingress":           95,
		"availability_check":    95,
		"storage_consumer":      90,
		"backup_consumer":       90,
		"storage_nodes":         85,
		"storage_path":          85,
		"docker_volume":         80,
		"docker_mount":          80,
		"host_socket_table":     75,
		"agent_gateway":         75,
		"agent_dns":             75,
		"resource_relationship": 70,
		"docker_compose":        50,
		"docker_network":        40,
		"filesystem_size_match": 30,
	}
	knownAcceleratorTokens = map[string]bool{
		"GPU": true, "iGPU": true, "TPU": true, "NPU": true, "PCIe": true,
	}
	knownPlatforms = map[string]bool{
		"proxmox": true, "docker": true, "kubernetes": true, "truenas": true,
		"vmware": true, "unraid": true, "pbs": true, "pmg": true, "host": true,
		"availability": true, "network": true, "unknown": true,
	}
	knownPortProtocols = map[string]bool{
		"tcp": true, "udp": true, "sctp": true,
	}
	knownTechnologies = map[string]bool{
		"proxmox": true, "docker": true, "podman": true, "kubernetes": true,
		"truenas": true, "vmware": true, "pbs": true, "pmg": true,
		"ceph": true, "qemu": true, "lxc": true, "linux": true,
		"windows": true, "macos": true, "freebsd": true, "availability": true,
		"unraid": true, "host": true,
	}
	knownNodeTypes = map[string]bool{
		string(ResourceTypeAgent): true, string(ResourceTypeVM): true,
		string(ResourceTypeSystemContainer): true, string(ResourceTypeAppContainer): true,
		"docker-host": true, string(ResourceTypeDockerService): true,
		string(ResourceTypeDockerImage): true, string(ResourceTypeDockerVolume): true,
		string(ResourceTypeDockerNetwork): true, string(ResourceTypeDockerTask): true,
		string(ResourceTypeDockerSwarmNode): true, string(ResourceTypeDockerSecret): true,
		string(ResourceTypeDockerConfig): true, string(ResourceTypeK8sCluster): true,
		string(ResourceTypeK8sNode): true, string(ResourceTypePod): true,
		string(ResourceTypeK8sDeployment): true, string(ResourceTypeK8sReplicaSet): true,
		string(ResourceTypeK8sNamespace): true, string(ResourceTypeK8sService): true,
		string(ResourceTypeK8sStatefulSet): true, string(ResourceTypeK8sDaemonSet): true,
		string(ResourceTypeK8sJob): true, string(ResourceTypeK8sCronJob): true,
		string(ResourceTypeK8sIngress): true, string(ResourceTypeK8sEndpointSlice): true,
		string(ResourceTypeK8sNetworkPolicy): true, string(ResourceTypeK8sPV): true,
		string(ResourceTypeK8sPVC): true, string(ResourceTypeK8sStorageClass): true,
		string(ResourceTypeK8sConfigMap): true, string(ResourceTypeK8sSecret): true,
		string(ResourceTypeK8sServiceAccount): true, string(ResourceTypeK8sRole): true,
		string(ResourceTypeK8sClusterRole): true, string(ResourceTypeK8sRoleBinding): true,
		string(ResourceTypeK8sClusterRoleBinding): true, string(ResourceTypeK8sResourceQuota): true,
		string(ResourceTypeK8sLimitRange): true, string(ResourceTypeK8sPDB): true,
		string(ResourceTypeK8sHPA): true, string(ResourceTypeK8sEvent): true,
		string(ResourceTypeStorage): true, string(ResourceTypeNetwork): true,
		string(ResourceTypePBS): true, string(ResourceTypePMG): true,
		string(ResourceTypeCeph): true, string(ResourceTypePhysicalDisk): true,
		string(ResourceTypeNetworkShare): true, string(ResourceTypeNetworkEndpoint): true,
		"gateway": true, "unknown": true,
	}
	knownNodeStatuses = map[string]bool{
		string(StatusOnline): true, string(StatusOffline): true,
		string(StatusWarning): true, string(StatusUnknown): true,
		"running": true, "stopped": true, "paused": true, "degraded": true,
		"error": true, "maintenance": true, "suspended": true, "unmonitored": true,
	}
	knownNetworkKinds = map[string]bool{
		"bridge": true, "portgroup": true, "subnet": true, "range": true, "unknown": true,
	}
	knownEdgeTypes = map[string]bool{
		string(RelRunsOn): true, string(RelDependsOn): true, string(RelMountedTo): true,
		string(RelExposedBy): true, string(RelOwnedBy): true, string(RelAttachedTo): true,
		string(RelChecks): true, string(RelHostedBy): true, string(RelStoresOn): true,
		string(RelProtectedBy): true, string(RelMemberOf): true, string(RelCommunicatesWith): true,
		"routes_via": true, "shares_volume": true, "shares_mount": true,
		"gateway_of": true, "dns_of": true, "related_to": true,
	}
	knownEdgeDirections = map[string]bool{
		"directed": true, "undirected": true,
	}
	knownEvidenceKinds = map[string]bool{
		TopologyEvidenceObserved: true, TopologyEvidenceConfigured: true, TopologyEvidenceInferred: true,
	}
	knownExposureKinds = map[string]bool{
		"traefik": true, "caddy": true, "kubernetes_ingress": true, "published_port": true, "unknown": true,
	}
)

// BuildTopology constructs a canonical, deterministic infrastructure topology
// graph from presentation resources. When opts.ResourceID is non-empty and not
// present in the graph, the second return value is false.
func BuildTopology(resources []Resource, opts TopologyOptions) (TopologySnapshot, bool) {
	now := opts.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}

	b := newTopologyBuilder(resources)
	b.buildNodes()
	// Build gateways early so an explicit focus on an unmonitored gateway:<ip>
	// can still resolve, while failing fast on unknown focus IDs before doing
	// storage, Docker, and Kubernetes joins.
	focusID := b.resolveNodeID(CanonicalResourceID(opts.ResourceID))
	if focusID != "" && !strings.HasPrefix(focusID, "gateway:") {
		if _, ok := b.nodes[focusID]; !ok {
			return TopologySnapshot{
				GeneratedAt: now,
				Networks:    make([]TopologyNetwork, 0),
				Nodes:       make([]TopologyNode, 0),
				Edges:       make([]TopologyEdge, 0),
				Exposed:     make([]TopologyExposure, 0),
			}, false
		}
	}

	b.buildNetworks()
	b.buildParentAndStoredRelationships()
	b.buildStorageAndBackupLinks()
	b.buildDockerLinks()
	b.buildKubernetesExposures()
	b.buildAvailabilityLinks()
	b.buildGatewayAndDNSLinks()
	b.buildPublishedPortExposures()

	if focusID != "" {
		if _, ok := b.nodes[focusID]; !ok {
			return TopologySnapshot{
				GeneratedAt: now,
				Networks:    make([]TopologyNetwork, 0),
				Nodes:       make([]TopologyNode, 0),
				Edges:       make([]TopologyEdge, 0),
				Exposed:     make([]TopologyExposure, 0),
			}, false
		}
	}

	snapshot := b.materialize(now, opts, focusID)
	if opts.Anonymize {
		snapshot = anonymizeTopologySnapshot(snapshot)
	}
	if opts.SummaryOnly {
		snapshot.Nodes = make([]TopologyNode, 0)
		snapshot.Edges = make([]TopologyEdge, 0)
		for i := range snapshot.Networks {
			snapshot.Networks[i].MemberIDs = make([]string, 0)
		}
	}
	return snapshot, true
}

type dockerLANNetworkInfo struct {
	subnets []netip.Prefix
}

// proxmoxGuestKey names a guest on any node: a VMID is unique in a connection.
type proxmoxGuestKey struct {
	instance string
	vmid     int
}

type topologyBuilder struct {
	raw                     []Resource
	byID                    map[string]Resource
	nodes                   map[string]*TopologyNode
	nodeNetworks            map[string]map[string]struct{}
	nodeIfaceNets           map[string]map[string]struct{}
	nodeIPNets              map[string]map[string]struct{}
	edges                   map[string]*TopologyEdge
	edgeDetails             map[string]map[string]struct{}
	networks                map[string]*TopologyNetwork
	networkMembers          map[string]map[string]struct{}
	netNodeSpeed            map[string]int64
	netNodeDownIfaces       map[string]map[string]struct{}
	exposed                 []TopologyExposure
	exposedSet              map[string]struct{}
	hostByScopedKey         map[string]map[string]struct{}
	hostByName              map[string]map[string]struct{}
	resolvedCheckSources    map[string]bool
	dockerLANByHostName     map[string]dockerLANNetworkInfo
	foldedDockerHostToGuest map[string]string
}

func (b *topologyBuilder) resolveNodeID(id string) string {
	if guestID, ok := b.foldedDockerHostToGuest[id]; ok {
		return guestID
	}
	return id
}

func newTopologyBuilder(resources []Resource) *topologyBuilder {
	byID := make(map[string]Resource, len(resources))
	sorted := make([]Resource, 0, len(resources))
	for _, r := range resources {
		id := CanonicalResourceID(r.ID)
		if id == "" {
			continue
		}
		r.ID = id
		byID[id] = r
		sorted = append(sorted, r)
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].ID < sorted[j].ID
	})
	// Deduplicate synthetic Proxmox LXC Docker hosts (`proxmox-lxc-docker:<sourceId>`)
	// onto their enclosing Proxmox guest, matching the frontend map model. A
	// probed host keeps the ID it was found under when its guest moves to
	// another node, so only the connection and VMID are compared.
	guestByKey := make(map[proxmoxGuestKey]string)
	for _, r := range sorted {
		rt := CanonicalResourceType(r.Type)
		if (rt != ResourceTypeVM && rt != ResourceTypeSystemContainer) || r.Proxmox == nil {
			continue
		}
		keys := make([]proxmoxGuestKey, 0, 2)
		if instance, _, vmid, ok := ParseProxmoxGuestSourceID(r.Proxmox.SourceID); ok {
			keys = append(keys, proxmoxGuestKey{instance, vmid})
		}
		if instance := strings.TrimSpace(r.Proxmox.Instance); instance != "" && r.Proxmox.VMID > 0 {
			keys = append(keys, proxmoxGuestKey{instance, r.Proxmox.VMID})
		}
		for _, key := range keys {
			if prev, exists := guestByKey[key]; exists && prev != r.ID {
				guestByKey[key] = ""
			} else {
				guestByKey[key] = r.ID
			}
		}
	}
	foldedDockerHostToGuest := make(map[string]string)
	for _, r := range sorted {
		if r.Docker == nil {
			continue
		}
		rawType := strings.TrimSpace(string(r.Type))
		if rawType != "docker-host" && CanonicalResourceType(r.Type) != ResourceTypeAgent {
			continue
		}
		hostSrc := strings.TrimSpace(r.Docker.HostSourceID)
		if !strings.HasPrefix(hostSrc, proxmoxLXCDockerHostSourcePrefix) {
			continue
		}
		instance, _, vmid, ok := ParseProxmoxGuestSourceID(strings.TrimPrefix(hostSrc, proxmoxLXCDockerHostSourcePrefix))
		if !ok {
			continue
		}
		if guestID := guestByKey[proxmoxGuestKey{instance, vmid}]; guestID != "" && guestID != r.ID {
			foldedDockerHostToGuest[r.ID] = guestID
		}
	}
	return &topologyBuilder{
		raw:                     sorted,
		byID:                    byID,
		nodes:                   make(map[string]*TopologyNode, len(sorted)),
		nodeNetworks:            make(map[string]map[string]struct{}, len(sorted)),
		nodeIfaceNets:           make(map[string]map[string]struct{}),
		nodeIPNets:              make(map[string]map[string]struct{}),
		edges:                   make(map[string]*TopologyEdge),
		edgeDetails:             make(map[string]map[string]struct{}),
		networks:                make(map[string]*TopologyNetwork),
		networkMembers:          make(map[string]map[string]struct{}),
		netNodeSpeed:            make(map[string]int64),
		netNodeDownIfaces:       make(map[string]map[string]struct{}),
		exposed:                 make([]TopologyExposure, 0),
		exposedSet:              make(map[string]struct{}),
		hostByScopedKey:         make(map[string]map[string]struct{}),
		hostByName:              make(map[string]map[string]struct{}),
		resolvedCheckSources:    make(map[string]bool),
		dockerLANByHostName:     make(map[string]dockerLANNetworkInfo),
		foldedDockerHostToGuest: foldedDockerHostToGuest,
	}
}

func topologyIncludesResource(r Resource) bool {
	switch CanonicalResourceType(r.Type) {
	case ResourceTypeAgent,
		ResourceTypeVM,
		ResourceTypeSystemContainer,
		ResourceTypeAppContainer,
		ResourceTypeDockerService,
		ResourceTypeK8sCluster,
		ResourceTypeK8sNode,
		ResourceTypePod,
		ResourceTypeStorage,
		ResourceTypePBS,
		ResourceTypePMG,
		ResourceTypeCeph,
		ResourceTypeNetworkEndpoint:
		return true
	case ResourceTypeK8sIngress:
		return r.Kubernetes != nil && len(r.Kubernetes.Hosts) > 0
	default:
		return false
	}
}

func (b *topologyBuilder) buildNodes() {
	// Index LAN-backed Docker networks (macvlan/ipvlan) per Docker host so
	// container endpoint IPv4 addresses on real LANs are surfaced and placed.
	for _, r := range b.raw {
		if CanonicalResourceType(r.Type) != ResourceTypeDockerNetwork || r.Docker == nil {
			continue
		}
		driver := strings.ToLower(strings.TrimSpace(r.Docker.Driver))
		if driver != "macvlan" && driver != "ipvlan" {
			continue
		}
		hostScope := dockerHostScopeForResource(r)
		netName := strings.TrimSpace(r.Name)
		if netName == "" {
			continue
		}
		var subnets []netip.Prefix
		for _, sub := range r.Docker.Subnets {
			if pfx, ok := parseValidIPv4Prefix(sub.Subnet); ok {
				subnets = append(subnets, pfx.Masked())
			}
		}
		b.dockerLANByHostName[hostScope+"\x00"+netName] = dockerLANNetworkInfo{subnets: subnets}
	}

	for _, r := range b.raw {
		if !topologyIncludesResource(r) {
			continue
		}
		if _, folded := b.foldedDockerHostToGuest[r.ID]; folded {
			continue
		}

		node := &TopologyNode{
			ID:           r.ID,
			Name:         topologyDisplayName(r),
			Type:         string(CanonicalResourceType(r.Type)),
			Platform:     topologyPlatform(r),
			Technology:   strings.TrimSpace(r.Technology),
			Status:       strings.TrimSpace(string(r.Status)),
			Health:       cloneResourceHealth(r.Health),
			Accelerators: extractAccelerators(r),
		}
		if node.Status == "" {
			node.Status = string(StatusUnknown)
		}
		if r.ParentID != nil {
			parentID := b.resolveNodeID(CanonicalResourceID(*r.ParentID))
			if parentID != "" && parentID != r.ID {
				node.ParentID = parentID
				if parent, ok := b.byID[parentID]; ok {
					node.ParentName = topologyDisplayName(parent)
				} else {
					node.ParentName = strings.TrimSpace(r.ParentName)
				}
			}
		} else if parentName := strings.TrimSpace(r.ParentName); parentName != "" {
			node.ParentName = parentName
		}
		if r.Proxmox != nil {
			node.ClusterID = strings.TrimSpace(r.Proxmox.ClusterID)
			node.ClusterName = strings.TrimSpace(r.Proxmox.ClusterName)
		}
		if r.VMware != nil {
			if node.ClusterID == "" {
				node.ClusterID = strings.TrimSpace(r.VMware.ClusterID)
			}
			if node.ClusterName == "" {
				node.ClusterName = strings.TrimSpace(r.VMware.ClusterName)
			}
		}
		if r.Kubernetes != nil {
			if node.ClusterID == "" {
				node.ClusterID = strings.TrimSpace(r.Kubernetes.ClusterID)
			}
			if node.ClusterName == "" {
				node.ClusterName = strings.TrimSpace(r.Kubernetes.ClusterName)
			}
			node.Namespace = strings.TrimSpace(r.Kubernetes.Namespace)
			if CanonicalResourceType(r.Type) == ResourceTypeK8sIngress {
				node.ExposedHosts = normalizeStringSlice(r.Kubernetes.Hosts)
			}
		}
		if r.Docker != nil {
			node.ComposeProject = strings.TrimSpace(r.Docker.ComposeProject)
			if node.ComposeProject == "" && r.Docker.Podman != nil {
				node.ComposeProject = strings.TrimSpace(r.Docker.Podman.ComposeProject)
			}
		}
		if r.Metrics != nil {
			if r.Metrics.CPU != nil {
				if v, ok := finiteRound1(r.Metrics.CPU.Value); ok {
					node.CPUPercent = &v
				}
			}
			if r.Metrics.Memory != nil && r.Metrics.Memory.Observation.State != "unavailable" {
				rawMem := r.Metrics.Memory.Percent
				if rawMem == 0 && r.Metrics.Memory.Value > 0 {
					rawMem = r.Metrics.Memory.Value
				}
				if v, ok := finiteRound1(rawMem); ok {
					node.MemoryPercent = &v
				}
			}
		}

		node.PublishedPorts = extractPublishedPorts(r)
		node.LinkSpeedMbps, node.LinkDownCount = extractLinkTelemetry(r)
		addrs := extractNonLocalIPv4s(r)
		if r.Docker != nil && len(r.Docker.Networks) > 0 {
			hostScope := dockerHostScopeForResource(r)
			for _, att := range r.Docker.Networks {
				netName := strings.TrimSpace(att.Name)
				if netName == "" {
					continue
				}
				if _, isLAN := b.dockerLANByHostName[hostScope+"\x00"+netName]; isLAN {
					if addr, ok := parseValidIPv4(att.IPv4); ok {
						addrs = appendUnique(addrs, addr.String())
					}
				}
			}
		}
		node.Addresses = addrs

		if isHostNodeType(node.Type) {
			scopes := proxmoxScopes(r)
			for _, alias := range hostAliases(r, node.Name) {
				addToSetMap(b.hostByName, alias, node.ID)
				for _, scope := range scopes {
					addToSetMap(b.hostByScopedKey, scope+"\x00"+alias, node.ID)
				}
			}
		}

		b.nodes[node.ID] = node
	}
}

func (b *topologyBuilder) buildNetworks() {
	// Scope Docker-internal subnet exclusions to the Docker host that owns them
	// and scope subnet prefix lookup/identity to each resource's site scope so
	// overlapping RFC1918 ranges across sites never collapse or override an
	// interface's own reported prefix.
	dockerInternalByHost := b.collectDockerInternalPrefixesByHost()
	cidrSetsByScope := make(map[string]map[netip.Prefix]bool)

	for _, r := range b.raw {
		siteScope := b.primarySiteScope(r.ID)
		if CanonicalResourceType(r.Type) == ResourceTypeDockerNetwork && r.Docker != nil && siteScope != "" {
			driver := strings.ToLower(strings.TrimSpace(r.Docker.Driver))
			if driver == "macvlan" || driver == "ipvlan" {
				for _, sub := range r.Docker.Subnets {
					if pfx, ok := parseValidIPv4Prefix(sub.Subnet); ok && pfx.Bits() < 32 {
						if cidrSetsByScope[siteScope] == nil {
							cidrSetsByScope[siteScope] = make(map[netip.Prefix]bool)
						}
						cidrSetsByScope[siteScope][pfx.Masked()] = true
					}
				}
			}
			continue
		}
		if _, ok := b.nodes[r.ID]; !ok {
			continue
		}
		// Never pool prefix inference across standalone resources with unknown
		// site identity; those resources rely on their own reported prefixes.
		if siteScope == "" {
			continue
		}
		hostScope := dockerExclusionHostScope(r)
		excluded := dockerInternalByHost[hostScope]
		for _, iface := range allNetworkInterfaces(r) {
			if isHostLocalInterface(iface.Name) || strings.TrimSpace(iface.Bridge) != "" {
				continue
			}
			for _, rawAddr := range iface.Addresses {
				if pfx, ok := parseValidIPv4Prefix(rawAddr); ok && pfx.Bits() < 32 {
					if !prefixCoveredByAny(pfx, excluded) {
						if cidrSetsByScope[siteScope] == nil {
							cidrSetsByScope[siteScope] = make(map[netip.Prefix]bool)
						}
						cidrSetsByScope[siteScope][pfx.Masked()] = true
					}
				}
			}
		}
	}

	knownCIDRsByScope := make(map[string][]netip.Prefix, len(cidrSetsByScope))
	for scope, set := range cidrSetsByScope {
		list := make([]netip.Prefix, 0, len(set))
		for pfx := range set {
			list = append(list, pfx)
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Bits() != list[j].Bits() {
				return list[i].Bits() > list[j].Bits()
			}
			return list[i].String() < list[j].String()
		})
		knownCIDRsByScope[scope] = list
	}

	for _, r := range b.raw {
		node, ok := b.nodes[r.ID]
		if !ok {
			continue
		}
		siteScope := b.primarySiteScope(r.ID)
		placingScope := siteScope
		if placingScope == "" {
			placingScope = "host:" + b.rootAncestorID(r.ID)
		}

		type bridgedMACRef struct {
			spec             TopologyNetwork
			vlan             int  // >= 0 for Proxmox bridge VLAN, -1 for VMware port group (unknown VLAN)
			fromVLANSubiface bool // true when derived from a guest VLAN subinterface such as eth0.20
		}
		placedIPs := make(map[string]bool)
		bridgedMACRefs := make(map[string][]bridgedMACRef)
		hasAddresslessBridgeOrPG := false

		// 1. Proxmox guest bridge + VLAN placement (per bridged NIC, walking the
		// parent chain specifically for Proxmox scope before generic fallback).
		if r.Proxmox != nil {
			bridgeScope := b.proxmoxBridgeScope(r.ID)
			if bridgeScope == "" {
				bridgeScope = placingScope
			}
			for _, iface := range r.Proxmox.NetworkInterfaces {
				bridge := strings.TrimSpace(iface.Bridge)
				if bridge == "" {
					continue
				}
				// QEMU guest agent NIC config stamps both eth0 and trunk VLAN
				// subinterfaces (e.g. eth0.20) with the parent bridge and VLAN 0.
				// Preserve the subinterface's logical VLAN tag on that bridge.
				effectiveVLAN := iface.VLAN
				fromVLANSubiface := false
				if effectiveVLAN == 0 {
					if subVLAN, isVLAN := parseVLANSubinterfaceID(iface.Name); isVLAN {
						effectiveVLAN = subVLAN
						fromVLANSubiface = true
					}
				}
				netID := fmt.Sprintf("bridge:%s:%s:%d", bridgeScope, bridge, effectiveVLAN)
				label := bridge
				var vlanPtr *int
				if effectiveVLAN > 0 {
					v := effectiveVLAN
					vlanPtr = &v
					label = fmt.Sprintf("%s VLAN %d", bridge, effectiveVLAN)
				}
				var downIfaces []string
				if ifaceLinkDown(iface) > 0 {
					downIfaces = []string{ifaceIdentityKey(iface)}
				}
				spec := TopologyNetwork{
					ID:     netID,
					Label:  label,
					Kind:   "bridge",
					Bridge: bridge,
					VLAN:   vlanPtr,
				}
				b.attachToNetwork(node, spec, ifaceLinkSpeed(iface), downIfaces)
				if ifaceName := strings.ToLower(strings.TrimSpace(iface.Name)); ifaceName != "" {
					addToSetMap(b.nodeIfaceNets, node.ID+"\x00"+ifaceName, spec.ID)
				}
				if mac := normalizeMAC(iface.MAC); mac != "" {
					bridgedMACRefs[mac] = append(bridgedMACRefs[mac], bridgedMACRef{spec: spec, vlan: effectiveVLAN, fromVLANSubiface: fromVLANSubiface})
				}
				hadIP := false
				for _, rawAddr := range iface.Addresses {
					if addr, ok := parseValidIPv4(rawAddr); ok {
						ipStr := addr.String()
						placedIPs[ipStr] = true
						addToSetMap(b.nodeIPNets, node.ID+"\x00"+ipStr, spec.ID)
						hadIP = true
					}
				}
				if !hadIP {
					hasAddresslessBridgeOrPG = true
				}
			}
		}

		// 2. VMware port group placement resolving the nearest VMware ConnectionID
		// along the parent chain before falling back to a generic scope, so an
		// unrelated facet (e.g. Kubernetes.ClusterID) never splits a port group.
		if r.VMware != nil {
			connScope := b.vmwareConnectionScope(r.ID)
			if connScope == "" {
				connScope = placingScope
			}
			for _, nic := range r.VMware.NetworkAdapters {
				netName := strings.TrimSpace(nic.NetworkName)
				if netName == "" {
					continue
				}
				spec := TopologyNetwork{
					ID:    fmt.Sprintf("pg:%s:%s", connScope, netName),
					Label: netName,
					Kind:  "portgroup",
				}
				b.attachToNetwork(node, spec, 0, nil)
				if mac := normalizeMAC(nic.MACAddress); mac != "" {
					bridgedMACRefs[mac] = append(bridgedMACRefs[mac], bridgedMACRef{spec: spec, vlan: -1})
				}
				hasAddresslessBridgeOrPG = true
			}
		}

		// Merge link telemetry from guest-agent interfaces that match a bridged
		// Proxmox or VMware adapter by MAC (preserving logical VLAN subinterfaces
		// such as eth0.20 on a trunk as distinct network attachments).
		for _, iface := range allNetworkInterfaces(r) {
			if isHostLocalInterface(iface.Name) || strings.TrimSpace(iface.Bridge) != "" {
				continue
			}
			mac := normalizeMAC(iface.MAC)
			if mac == "" {
				continue
			}
			refs := bridgedMACRefs[mac]
			if len(refs) == 0 {
				continue
			}
			vlanID, isVLAN := parseVLANSubinterfaceID(iface.Name)
			var matchedRefs []bridgedMACRef
			for _, ref := range refs {
				if (!isVLAN && !ref.fromVLANSubiface) || (isVLAN && ref.vlan > 0 && ref.vlan == vlanID) {
					matchedRefs = append(matchedRefs, ref)
				}
			}
			if len(matchedRefs) == 0 {
				continue
			}
			speed := ifaceLinkSpeed(iface)
			var downIfaces []string
			if ifaceLinkDown(iface) > 0 {
				downIfaces = []string{ifaceIdentityKey(iface)}
			}
			for _, ref := range matchedRefs {
				b.attachToNetwork(node, ref.spec, speed, downIfaces)
				if ifaceName := strings.ToLower(strings.TrimSpace(iface.Name)); ifaceName != "" {
					addToSetMap(b.nodeIfaceNets, node.ID+"\x00"+ifaceName, ref.spec.ID)
				}
			}
			for _, rawAddr := range iface.Addresses {
				if addr, ok := parseValidIPv4(rawAddr); ok {
					ipStr := addr.String()
					placedIPs[ipStr] = true
					for _, ref := range matchedRefs {
						addToSetMap(b.nodeIPNets, node.ID+"\x00"+ipStr, ref.spec.ID)
					}
				}
			}
		}

		// 3. Per-interface subnet / /32 host prefix / /24 range placement for any
		// address not already placed by a bridge or port-group NIC.
		if len(node.Addresses) > 0 {
			hostScope := dockerExclusionHostScope(r)
			excluded := dockerInternalByHost[hostScope]
			var knownCIDRs []netip.Prefix
			if siteScope != "" {
				knownCIDRs = knownCIDRsByScope[siteScope]
			}
			ownPrefixByIP := make(map[string]netip.Prefix)
			unbridgedIfaceIPs := make(map[string]bool)
			unbridgedIfacesByIP := make(map[string][]string)
			for _, iface := range allNetworkInterfaces(r) {
				if isHostLocalInterface(iface.Name) || strings.TrimSpace(iface.Bridge) != "" {
					continue
				}
				if mac := normalizeMAC(iface.MAC); mac != "" && len(bridgedMACRefs[mac]) > 0 {
					vlanID, isVLAN := parseVLANSubinterfaceID(iface.Name)
					matchedSameAdapter := false
					for _, ref := range bridgedMACRefs[mac] {
						if (!isVLAN && !ref.fromVLANSubiface) || (isVLAN && ref.vlan > 0 && ref.vlan == vlanID) {
							matchedSameAdapter = true
							break
						}
					}
					if matchedSameAdapter {
						continue
					}
				}
				ifaceKey := strings.ToLower(strings.TrimSpace(iface.Name))
				for _, rawAddr := range iface.Addresses {
					if addr, ok := parseValidIPv4(rawAddr); ok && !addrInAnyPrefix(addr, excluded) {
						ipKey := addr.String()
						unbridgedIfaceIPs[ipKey] = true
						if ifaceKey != "" {
							unbridgedIfacesByIP[ipKey] = appendUnique(unbridgedIfacesByIP[ipKey], ifaceKey)
						}
					}
					if pfx, ok := parseValidIPv4Prefix(rawAddr); ok && !prefixCoveredByAny(pfx, excluded) {
						ipKey := pfx.Addr().String()
						masked := pfx.Masked()
						if prev, exists := ownPrefixByIP[ipKey]; !exists || masked.Bits() > prev.Bits() {
							ownPrefixByIP[ipKey] = masked
						}
					}
				}
			}
			// Include LAN-backed Docker (macvlan/ipvlan) attachment subnets so
			// containers on real LANs join their subnet cleanly.
			if r.Docker != nil && len(r.Docker.Networks) > 0 {
				dockerHost := dockerHostScopeForResource(r)
				for _, att := range r.Docker.Networks {
					netName := strings.TrimSpace(att.Name)
					if netName == "" {
						continue
					}
					lanInfo, isLAN := b.dockerLANByHostName[dockerHost+"\x00"+netName]
					if !isLAN {
						continue
					}
					addr, ok := parseValidIPv4(att.IPv4)
					if !ok {
						continue
					}
					ipKey := addr.String()
					unbridgedIfaceIPs[ipKey] = true
					for _, pfx := range lanInfo.subnets {
						if pfx.Contains(addr) {
							if prev, exists := ownPrefixByIP[ipKey]; !exists || pfx.Bits() > prev.Bits() {
								ownPrefixByIP[ipKey] = pfx
							}
						}
					}
				}
			}
			subnetNetID := func(cidr string) string {
				return fmt.Sprintf("net:%s:%s", placingScope, cidr)
			}
			rangeNetID := func(octets [4]byte) string {
				return fmt.Sprintf("range:%s:%d.%d.%d", placingScope, octets[0], octets[1], octets[2])
			}
			ifaceSpeedByIP, ifaceDownIfacesByIP := perIPLinkTelemetry(r)
			for _, ipStr := range node.Addresses {
				if placedIPs[ipStr] {
					continue
				}
				addr, err := netip.ParseAddr(ipStr)
				if err != nil || !addr.Is4() {
					continue
				}
				if addrInAnyPrefix(addr, excluded) {
					continue
				}
				speed := ifaceSpeedByIP[ipStr]
				downIfaces := ifaceDownIfacesByIP[ipStr]
				if ownPfx, ok := ownPrefixByIP[ipStr]; ok {
					cidr := ownPfx.String()
					netID := subnetNetID(cidr)
					b.attachToNetwork(node, TopologyNetwork{
						ID:    netID,
						Label: cidr,
						Kind:  "subnet",
						CIDR:  cidr,
					}, speed, downIfaces)
					addToSetMap(b.nodeIPNets, node.ID+"\x00"+ipStr, netID)
					for _, ifName := range unbridgedIfacesByIP[ipStr] {
						addToSetMap(b.nodeIfaceNets, node.ID+"\x00"+ifName, netID)
					}
					continue
				}
				// Only apply the addressless-bridge ambiguity guard to bare addresses
				// with no known unbridged reporting interface.
				if hasAddresslessBridgeOrPG && !unbridgedIfaceIPs[ipStr] {
					continue
				}
				matched := false
				for _, pfx := range knownCIDRs {
					if pfx.Contains(addr) {
						cidr := pfx.String()
						netID := subnetNetID(cidr)
						b.attachToNetwork(node, TopologyNetwork{
							ID:    netID,
							Label: cidr,
							Kind:  "subnet",
							CIDR:  cidr,
						}, speed, downIfaces)
						addToSetMap(b.nodeIPNets, node.ID+"\x00"+ipStr, netID)
						for _, ifName := range unbridgedIfacesByIP[ipStr] {
							addToSetMap(b.nodeIfaceNets, node.ID+"\x00"+ifName, netID)
						}
						matched = true
						break
					}
				}
				if !matched {
					octets := addr.As4()
					rangePrefix := fmt.Sprintf("%d.%d.%d.0/24", octets[0], octets[1], octets[2])
					netID := rangeNetID(octets)
					b.attachToNetwork(node, TopologyNetwork{
						ID:    netID,
						Label: rangePrefix,
						Kind:  "range",
						CIDR:  rangePrefix,
					}, speed, downIfaces)
					addToSetMap(b.nodeIPNets, node.ID+"\x00"+ipStr, netID)
					for _, ifName := range unbridgedIfacesByIP[ipStr] {
						addToSetMap(b.nodeIfaceNets, node.ID+"\x00"+ifName, netID)
					}
				}
			}
		}
	}

	// 4. Attach Proxmox host bridge interfaces (vmbr0, vmbr0.10, ...) to their
	// matching discovered Proxmox bridge networks so bridge-filtered views keep
	// both the hypervisor host and guests/routers on that bridge.
	for _, r := range b.raw {
		node, ok := b.nodes[r.ID]
		if !ok || r.Proxmox == nil || !isHostNodeType(string(CanonicalResourceType(r.Type))) {
			continue
		}
		for _, iface := range allNetworkInterfaces(r) {
			bridgeID := b.proxmoxHostBridgeNetID(r, iface.Name)
			if bridgeID == "" {
				continue
			}
			nw, exists := b.networks[bridgeID]
			if !exists {
				continue
			}
			var downIfaces []string
			if ifaceLinkDown(iface) > 0 {
				downIfaces = []string{ifaceIdentityKey(iface)}
			}
			b.attachToNetwork(node, *nw, ifaceLinkSpeed(iface), downIfaces)
			if ifKey := strings.ToLower(strings.TrimSpace(iface.Name)); ifKey != "" {
				addToSetMap(b.nodeIfaceNets, node.ID+"\x00"+ifKey, bridgeID)
			}
			for _, rawAddr := range iface.Addresses {
				if addr, ok := parseValidIPv4(rawAddr); ok {
					addToSetMap(b.nodeIPNets, node.ID+"\x00"+addr.String(), bridgeID)
				}
			}
		}
	}
}

func dockerHostScopeForResource(r Resource) string {
	if r.ParentID != nil {
		if pid := CanonicalResourceID(*r.ParentID); pid != "" {
			return pid
		}
	}
	return r.ID
}

// dockerExclusionHostScope returns the Docker-host namespace whose internal
// bridge subnets apply to r. Only Docker resources (networks, containers,
// services) inherit their parent host's Docker exclusions; VMs and other
// resources only exclude Docker bridges owned directly by r itself.
func dockerExclusionHostScope(r Resource) string {
	switch CanonicalResourceType(r.Type) {
	case ResourceTypeDockerNetwork, ResourceTypeAppContainer, ResourceTypeDockerService:
		return dockerHostScopeForResource(r)
	default:
		return r.ID
	}
}

func (b *topologyBuilder) collectDockerInternalPrefixesByHost() map[string][]netip.Prefix {
	out := make(map[string][]netip.Prefix)
	for _, r := range b.raw {
		if CanonicalResourceType(r.Type) != ResourceTypeDockerNetwork || r.Docker == nil {
			continue
		}
		driver := strings.ToLower(strings.TrimSpace(r.Docker.Driver))
		if driver == "macvlan" || driver == "ipvlan" {
			continue
		}
		hostScope := dockerHostScopeForResource(r)
		for _, sub := range r.Docker.Subnets {
			if pfx, ok := parseValidIPv4Prefix(sub.Subnet); ok {
				out[hostScope] = append(out[hostScope], pfx.Masked())
			}
		}
	}
	return out
}

func (b *topologyBuilder) attachToNetwork(node *TopologyNode, spec TopologyNetwork, linkSpeed int64, downIfaces []string) {
	if _, exists := b.networks[spec.ID]; !exists {
		cp := spec
		cp.MemberIDs = make([]string, 0)
		b.networks[spec.ID] = &cp
	}
	addToSetMap(b.networkMembers, spec.ID, node.ID)
	addToSetMap(b.nodeNetworks, node.ID, spec.ID)
	pairKey := spec.ID + "\x00" + node.ID
	if linkSpeed > b.netNodeSpeed[pairKey] {
		b.netNodeSpeed[pairKey] = linkSpeed
	}
	for _, ifaceKey := range downIfaces {
		addToSetMap(b.netNodeDownIfaces, pairKey, ifaceKey)
	}
}

func (b *topologyBuilder) buildParentAndStoredRelationships() {
	for _, r := range b.raw {
		if _, ok := b.nodes[r.ID]; !ok {
			continue
		}
		rels := ResourceRelationshipsWithCanonicalParent(r)
		for _, rel := range rels {
			if !rel.Active {
				continue
			}
			srcID := b.resolveNodeID(CanonicalResourceID(rel.SourceID))
			dstID := b.resolveNodeID(CanonicalResourceID(rel.TargetID))
			if srcID == "" || dstID == "" || srcID == dstID {
				continue
			}
			if _, ok := b.nodes[srcID]; !ok {
				continue
			}
			if rel.Type == RelChecks {
				if targetRes, ok := b.byID[dstID]; ok && CanonicalResourceType(targetRes.Type) == ResourceTypeNetworkEndpoint {
					continue
				}
				// Record that the registry already resolved this availability check so
				// buildAvailabilityLinks does not emit a contradicting second edge from
				// a raw pre-resolution LinkedResourceID.
				b.resolvedCheckSources[srcID] = true
			}
			dstNode, ok := b.nodes[dstID]
			if !ok {
				continue
			}
			if rel.Type == RelChecks && dstNode.Type == string(ResourceTypeNetworkEndpoint) {
				continue
			}
			detail := ""
			var ports []int
			if rel.Type == RelCommunicatesWith {
				ports = extractPortsFromMetadata(rel.Metadata)
				if len(ports) > 0 {
					parts := make([]string, 0, len(ports))
					for _, p := range ports {
						parts = append(parts, fmt.Sprintf("tcp/%d", p))
					}
					detail = strings.Join(parts, ", ")
				}
			}
			source := strings.TrimSpace(rel.Discoverer)
			evidenceKind := TopologyEvidenceObserved
			if source == "" {
				source = "resource_relationship"
			} else if source == parentRelationshipDiscoverer {
				source = "parent"
				evidenceKind = TopologyEvidenceConfigured
			}
			if rel.Type == RelChecks {
				if isInferredAvailabilityCorrelation(rel) {
					evidenceKind = TopologyEvidenceInferred
				} else {
					evidenceKind = TopologyEvidenceConfigured
				}
				if srcRes, ok := b.byID[srcID]; ok && srcRes.Availability != nil {
					detail = availabilityCheckDetail(srcRes.Availability)
				}
				if detail == "" && rel.Metadata != nil {
					if proto, ok := rel.Metadata["protocol"].(string); ok {
						detail = strings.TrimSpace(proto)
					}
				}
			}
			b.addEdge(TopologyEdge{
				SourceID:     srcID,
				TargetID:     dstID,
				Type:         string(rel.Type),
				Direction:    "directed",
				Source:       source,
				EvidenceKind: evidenceKind,
				Detail:       detail,
				Ports:        ports,
				Confidence:   sanitizeConfidence(rel.Confidence),
			})
		}
	}
}

func (b *topologyBuilder) buildStorageAndBackupLinks() {
	type poolMetrics struct {
		id         string
		parentID   string
		path       string
		totalBytes int64
		usedBytes  int64
		isBackup   bool
	}
	pools := make([]poolMetrics, 0)

	for _, r := range b.raw {
		if _, ok := b.nodes[r.ID]; !ok {
			continue
		}
		if CanonicalResourceType(r.Type) != ResourceTypeStorage || r.Storage == nil {
			continue
		}

		backupStorage := isBackupStorage(r)
		pbsDatastore := isPBSDatastore(r)

		// 1. Storage consumers: use the full ConsumerIDs list when populated,
		// falling back to TopConsumers for fixtures or source-owned records
		// that only carry TopConsumers. Only PBS datastores populate consumers
		// from backup records (addPBSStorageConsumersLocked); Proxmox and
		// VMware pools (including mixed images+backup pools) derive consumers
		// from live guest disks, so they always emit stores_on.
		consumerIDs := r.Storage.ConsumerIDs
		if len(consumerIDs) == 0 && len(r.Storage.TopConsumers) > 0 {
			consumerIDs = make([]string, 0, len(r.Storage.TopConsumers))
			for _, consumer := range r.Storage.TopConsumers {
				consumerIDs = append(consumerIDs, consumer.ResourceID)
			}
		}
		for _, consumerID := range consumerIDs {
			cid := CanonicalResourceID(consumerID)
			if cid == "" || cid == r.ID {
				continue
			}
			if _, ok := b.nodes[cid]; !ok {
				continue
			}
			if pbsDatastore {
				b.addEdge(TopologyEdge{
					SourceID:     cid,
					TargetID:     r.ID,
					Type:         string(RelProtectedBy),
					Direction:    "directed",
					Source:       "backup_consumer",
					EvidenceKind: TopologyEvidenceObserved,
					Confidence:   1.0,
				})
			} else {
				b.addEdge(TopologyEdge{
					SourceID:     cid,
					TargetID:     r.ID,
					Type:         string(RelStoresOn),
					Direction:    "directed",
					Source:       "storage_consumer",
					EvidenceKind: TopologyEvidenceObserved,
					Confidence:   1.0,
				})
			}
		}

		// 2. Shared storage Nodes -> storage mounted_to host, scoped across
		// every Proxmox ClusterID/Instance scope before falling back.
		storageScopes := proxmoxScopes(r)
		for _, nodeName := range r.Storage.Nodes {
			key := strings.ToLower(strings.TrimSpace(nodeName))
			if key == "" {
				continue
			}
			var hostSet map[string]struct{}
			for _, scope := range storageScopes {
				if candidate := b.hostByScopedKey[scope+"\x00"+key]; len(candidate) > 0 {
					hostSet = candidate
					break
				}
			}
			if len(hostSet) == 0 && len(storageScopes) == 0 {
				hostSet = b.hostByName[key]
			}
			if len(hostSet) == 1 {
				hostID := soleKey(hostSet)
				if hostID != r.ID {
					b.addEdge(TopologyEdge{
						SourceID:     r.ID,
						TargetID:     hostID,
						Type:         string(RelMountedTo),
						Direction:    "directed",
						Source:       "storage_nodes",
						EvidenceKind: TopologyEvidenceConfigured,
						Confidence:   1.0,
					})
				}
			}
		}

		parentID := ""
		if r.ParentID != nil {
			parentID = CanonicalResourceID(*r.ParentID)
		}
		var totalBytes, usedBytes int64
		if r.Metrics != nil && r.Metrics.Disk != nil {
			if r.Metrics.Disk.Total != nil {
				totalBytes = *r.Metrics.Disk.Total
			}
			if r.Metrics.Disk.Used != nil {
				usedBytes = *r.Metrics.Disk.Used
			}
		}
		pools = append(pools, poolMetrics{
			id:         r.ID,
			parentID:   parentID,
			path:       cleanUnixPath(r.Storage.Path),
			totalBytes: totalBytes,
			usedBytes:  usedBytes,
			isBackup:   backupStorage,
		})
	}

	// 3. Match backup targets & guest external mounts by unique filesystem size/fill.
	nonBackupPools := make([]poolMetrics, 0, len(pools))
	for _, p := range pools {
		if !p.isBackup && p.totalBytes > 0 {
			nonBackupPools = append(nonBackupPools, p)
		}
	}

	matchUniquePool := func(total, used int64, excludeID string) (string, bool) {
		if total <= 0 || float64(used)/float64(total) < topologyMinMountFillRatio {
			return "", false
		}
		var matched string
		for _, p := range nonBackupPools {
			if p.id == excludeID {
				continue
			}
			if sameFilesystem(total, used, p.totalBytes, p.usedBytes) {
				if matched != "" && matched != p.id {
					return "", false
				}
				matched = p.id
			}
		}
		return matched, matched != ""
	}

	for _, p := range pools {
		if !p.isBackup {
			continue
		}
		if backingID, ok := matchUniquePool(p.totalBytes, p.usedBytes, p.id); ok {
			b.addEdge(TopologyEdge{
				SourceID:     p.id,
				TargetID:     backingID,
				Type:         string(RelStoresOn),
				Direction:    "directed",
				Source:       "filesystem_size_match",
				EvidenceKind: TopologyEvidenceInferred,
				Detail:       "backed by pool",
				Confidence:   0.8,
			})
		}
	}

	for _, r := range b.raw {
		if _, ok := b.nodes[r.ID]; !ok {
			continue
		}
		rt := CanonicalResourceType(r.Type)
		if rt != ResourceTypeVM && rt != ResourceTypeSystemContainer && rt != ResourceTypeAppContainer {
			continue
		}
		var disks []DiskInfo
		if r.Proxmox != nil {
			disks = append(disks, r.Proxmox.Disks...)
		}
		if r.Agent != nil {
			disks = append(disks, r.Agent.Disks...)
		}
		for _, d := range disks {
			if !isExternalGuestMount(d) {
				continue
			}
			if poolID, ok := matchUniquePool(d.Total, d.Used, r.ID); ok {
				// Canonical RelMountedTo direction: storage/volume -> consumer.
				b.addEdge(TopologyEdge{
					SourceID:     poolID,
					TargetID:     r.ID,
					Type:         string(RelMountedTo),
					Direction:    "directed",
					Source:       "filesystem_size_match",
					EvidenceKind: TopologyEvidenceInferred,
					Detail:       strings.TrimSpace(d.Mountpoint),
					Confidence:   0.8,
				})
			}
		}
	}

	// 4. Container bind mounts matching a storage pool path on the same host.
	for _, r := range b.raw {
		if _, ok := b.nodes[r.ID]; !ok || r.Docker == nil || r.ParentID == nil {
			continue
		}
		hostID := CanonicalResourceID(*r.ParentID)
		for _, m := range r.Docker.Mounts {
			if strings.ToLower(strings.TrimSpace(m.Type)) != "bind" {
				continue
			}
			src := cleanUnixPath(m.Source)
			if src == "" || isSystemBindPath(src) {
				continue
			}
			bestPool := ""
			bestLen := 0
			for _, p := range pools {
				if p.parentID != hostID || p.path == "" || p.path == "/" {
					continue
				}
				if pathWithinPrefix(src, p.path) && len(p.path) > bestLen {
					bestPool = p.id
					bestLen = len(p.path)
				}
			}
			if bestPool != "" && bestPool != r.ID {
				b.addEdge(TopologyEdge{
					SourceID:     r.ID,
					TargetID:     bestPool,
					Type:         string(RelStoresOn),
					Direction:    "directed",
					Source:       "storage_path",
					EvidenceKind: TopologyEvidenceConfigured,
					Detail:       src,
					Confidence:   0.95,
				})
			}
		}
	}
}

func (b *topologyBuilder) buildDockerLinks() {
	type containerInfo struct {
		resource    Resource
		hostID      string
		containerID string
		imageRepo   string
		networkMode string
		networks    map[string]bool
		isTraefik   bool
		isCaddy     bool
		isBackend   bool
		running     bool
	}

	byHost := make(map[string][]*containerInfo)

	for _, r := range b.raw {
		if _, ok := b.nodes[r.ID]; !ok {
			continue
		}
		if CanonicalResourceType(r.Type) != ResourceTypeAppContainer || r.Docker == nil || r.ParentID == nil {
			continue
		}
		hostID := CanonicalResourceID(*r.ParentID)
		repo := imageRepoName(r.Docker.Image)
		nets := make(map[string]bool, len(r.Docker.Networks))
		for _, nw := range r.Docker.Networks {
			if name := strings.TrimSpace(nw.Name); name != "" {
				nets[name] = true
			}
		}
		containerState := strings.TrimSpace(r.Docker.ContainerState)
		isRunning := r.Status == StatusOnline
		if containerState != "" {
			isRunning = strings.EqualFold(containerState, "running")
		}
		info := &containerInfo{
			resource:    r,
			hostID:      hostID,
			containerID: strings.ToLower(strings.TrimSpace(r.Docker.ContainerID)),
			imageRepo:   repo,
			networkMode: strings.TrimSpace(r.Docker.NetworkMode),
			networks:    nets,
			isTraefik:   repo == "traefik",
			isCaddy:     isCaddyDockerProxyContainer(repo, r.Docker),
			isBackend:   dataBackendRepos[repo],
			running:     isRunning,
		}
		byHost[hostID] = append(byHost[hostID], info)
	}

	hostIDs := sortedMapKeys(byHost)
	for _, hostID := range hostIDs {
		siblings := byHost[hostID]

		// 1. container:<id> network mode sharing (e.g. Gluetun VPN sidecar).
		networkOwner := make(map[string]*containerInfo)
		for _, c := range siblings {
			if !strings.HasPrefix(strings.ToLower(c.networkMode), "container:") {
				continue
			}
			ref := strings.ToLower(strings.TrimSpace(c.networkMode[len("container:"):]))
			if ref == "" {
				continue
			}
			var match *containerInfo
			ambiguous := false
			for _, other := range siblings {
				if other.resource.ID == c.resource.ID {
					continue
				}
				if (other.containerID != "" && strings.HasPrefix(other.containerID, ref)) ||
					strings.EqualFold(other.resource.Name, ref) {
					if match != nil {
						ambiguous = true
						break
					}
					match = other
				}
			}
			if match != nil && !ambiguous {
				networkOwner[c.resource.ID] = match
				b.addEdge(TopologyEdge{
					SourceID:     c.resource.ID,
					TargetID:     match.resource.ID,
					Type:         "routes_via",
					Direction:    "directed",
					Source:       "docker_network_mode",
					EvidenceKind: TopologyEvidenceConfigured,
					Detail:       "via " + topologyDisplayName(match.resource),
					Confidence:   1.0,
				})
			}
		}

		// 2. Traefik and Caddy reverse proxy routes.
		var traefiks, caddies []*containerInfo
		for _, c := range siblings {
			if c.running && c.isTraefik {
				traefiks = append(traefiks, c)
			}
			if c.running && c.isCaddy {
				caddies = append(caddies, c)
			}
		}
		resolveEffective := func(c *containerInfo) *containerInfo {
			curr := c
			seen := make(map[string]bool, 4)
			for depth := 0; depth < 4 && curr != nil && !seen[curr.resource.ID]; depth++ {
				seen[curr.resource.ID] = true
				owner, ok := networkOwner[curr.resource.ID]
				if !ok {
					break
				}
				curr = owner
			}
			return curr
		}
		canReach := func(proxy, app *containerInfo) bool {
			effProxy := resolveEffective(proxy)
			effApp := resolveEffective(app)
			if effProxy.resource.ID == effApp.resource.ID {
				return true
			}
			if strings.EqualFold(effProxy.networkMode, "none") || strings.EqualFold(effApp.networkMode, "none") {
				return false
			}
			if strings.EqualFold(effProxy.networkMode, "host") || strings.EqualFold(effApp.networkMode, "host") {
				return true
			}
			for nw := range effProxy.networks {
				if effApp.networks[nw] {
					return true
				}
			}
			return false
		}

		for _, app := range siblings {
			if !app.running || len(app.resource.Docker.Labels) == 0 {
				continue
			}
			composeProject := strings.TrimSpace(app.resource.Docker.Labels["com.docker.compose.project"])
			composeService := strings.TrimSpace(app.resource.Docker.Labels["com.docker.compose.service"])
			var reachableTraefiks []*containerInfo
			for _, p := range traefiks {
				if p.resource.ID != app.resource.ID && canReach(p, app) {
					reachableTraefiks = append(reachableTraefiks, p)
				}
			}
			if len(reachableTraefiks) == 1 {
				proxy := reachableTraefiks[0]
				defaultV2 := isTraefikV2Image(proxy.resource.Docker.Image)
				if hosts := extractTraefikHosts(app.resource.Docker.Labels, app.resource.Name, composeProject, composeService, defaultV2); len(hosts) > 0 {
					b.addEdge(TopologyEdge{
						SourceID:     app.resource.ID,
						TargetID:     proxy.resource.ID,
						Type:         string(RelExposedBy),
						Direction:    "directed",
						Source:       "traefik_label",
						EvidenceKind: TopologyEvidenceConfigured,
						Detail:       strings.Join(hosts, ", "),
						Hosts:        hosts,
						Confidence:   1.0,
					})
					b.addExposure(TopologyExposure{
						ResourceID:   app.resource.ID,
						ResourceName: b.nodes[app.resource.ID].Name,
						ProxyID:      proxy.resource.ID,
						ProxyName:    b.nodes[proxy.resource.ID].Name,
						Kind:         "traefik",
						Hosts:        hosts,
					})
					b.nodes[app.resource.ID].ExposedHosts = appendUniqueSlice(b.nodes[app.resource.ID].ExposedHosts, hosts)
				}
			}

			effApp := resolveEffective(app)
			ingressNet := ""
			for lk, lv := range app.resource.Docker.Labels {
				if strings.EqualFold(strings.TrimSpace(lk), "caddy_ingress_network") {
					ingressNet = strings.TrimSpace(lv)
					break
				}
			}
			var reachableCaddies []*containerInfo
			for _, p := range caddies {
				if p.resource.ID != app.resource.ID && canReach(p, app) {
					reachableCaddies = append(reachableCaddies, p)
				}
			}
			if ingressNet != "" && len(reachableCaddies) > 1 {
				var onIngress []*containerInfo
				for _, p := range reachableCaddies {
					effP := resolveEffective(p)
					if effP != nil && (effP.networks[ingressNet] || effP.resource.ID == effApp.resource.ID || strings.EqualFold(effP.networkMode, "host")) {
						onIngress = append(onIngress, p)
					}
				}
				if len(onIngress) == 1 {
					reachableCaddies = onIngress
				}
			}
			if len(reachableCaddies) == 1 {
				proxy := reachableCaddies[0]
				effProxy := resolveEffective(proxy)
				var appNames []string
				if effApp != nil && effApp.resource.Name != "" {
					appNames = appendUnique(appNames, effApp.resource.Name)
				}
				if effApp == nil || effApp.resource.ID == app.resource.ID {
					appNames = appendUnique(appNames, app.resource.Name)
				}
				sharedUserNet := false
				if effProxy != nil && effApp != nil {
					for nw := range effProxy.networks {
						if effApp.networks[nw] && !defaultDockerNetworkNames[strings.ToLower(nw)] {
							sharedUserNet = true
							break
						}
					}
				}
				if sharedUserNet && effApp != nil && effApp.resource.Docker != nil {
					if effComposeSvc := strings.TrimSpace(effApp.resource.Docker.Labels["com.docker.compose.service"]); effComposeSvc != "" {
						appNames = appendUnique(appNames, effComposeSvc)
					}
				}
				sharedAll := effProxy.resource.ID == effApp.resource.ID ||
					strings.EqualFold(effProxy.networkMode, "host") ||
					strings.EqualFold(effApp.networkMode, "host")
				allowUpstreams := true
				if ingressNet != "" {
					allowUpstreams = effApp != nil && effApp.networks[ingressNet] &&
						(sharedAll || (effProxy != nil && effProxy.networks[ingressNet]))
				}
				appIPs := append([]string(nil), b.nodes[app.resource.ID].Addresses...)
				if effApp != nil && effApp.resource.Docker != nil {
					for _, nw := range effApp.resource.Docker.Networks {
						nwName := strings.TrimSpace(nw.Name)
						if !sharedAll && !effProxy.networks[nwName] {
							continue
						}
						if ip := strings.TrimSpace(nw.IPv4); ip != "" {
							appIPs = appendUnique(appIPs, ip)
						}
						if ip := strings.TrimSpace(nw.IPv6); ip != "" {
							appIPs = appendUnique(appIPs, ip)
						}
					}
				}
				if hosts := extractCaddyHosts(app.resource.Docker.Labels, appNames, appIPs, allowUpstreams); len(hosts) > 0 {
					b.addEdge(TopologyEdge{
						SourceID:     app.resource.ID,
						TargetID:     proxy.resource.ID,
						Type:         string(RelExposedBy),
						Direction:    "directed",
						Source:       "caddy_label",
						EvidenceKind: TopologyEvidenceConfigured,
						Detail:       strings.Join(hosts, ", "),
						Hosts:        hosts,
						Confidence:   1.0,
					})
					b.addExposure(TopologyExposure{
						ResourceID:   app.resource.ID,
						ResourceName: b.nodes[app.resource.ID].Name,
						ProxyID:      proxy.resource.ID,
						ProxyName:    b.nodes[proxy.resource.ID].Name,
						Kind:         "caddy",
						Hosts:        hosts,
					})
					b.nodes[app.resource.ID].ExposedHosts = appendUniqueSlice(b.nodes[app.resource.ID].ExposedHosts, hosts)
				}
			}
		}

		// 3. Shared named volumes (including /var/lib/docker/volumes/<name>/_data)
		// and non-system bind mounts. Iterate sorted keys for deterministic output.
		volumeMembers := make(map[string]map[string]struct{})
		bindMembers := make(map[string]map[string]struct{})
		for _, c := range siblings {
			for _, m := range c.resource.Docker.Mounts {
				mtype := strings.ToLower(strings.TrimSpace(m.Type))
				src := strings.TrimSpace(m.Source)
				if src == "" {
					continue
				}
				switch mtype {
				case "volume":
					if volName := extractNamedDockerVolume(src); volName != "" {
						addToSetMap(volumeMembers, volName, c.resource.ID)
					}
				case "bind":
					clean := cleanUnixPath(src)
					if clean != "" && !isSystemBindPath(clean) {
						addToSetMap(bindMembers, clean, c.resource.ID)
					}
				}
			}
		}
		for _, vol := range sortedMapKeys(volumeMembers) {
			members := sortedSetKeys(volumeMembers[vol])
			if len(members) < 2 || len(members) > topologyMaxSharedPeerGroup {
				continue
			}
			for i := 0; i < len(members); i++ {
				for j := i + 1; j < len(members); j++ {
					b.addEdge(TopologyEdge{
						SourceID:     members[i],
						TargetID:     members[j],
						Type:         "shares_volume",
						Direction:    "undirected",
						Source:       "docker_volume",
						EvidenceKind: TopologyEvidenceConfigured,
						Detail:       "vol:" + vol,
						Confidence:   1.0,
					})
				}
			}
		}
		for _, mountPath := range sortedMapKeys(bindMembers) {
			members := sortedSetKeys(bindMembers[mountPath])
			if len(members) < 2 || len(members) > topologyMaxSharedPeerGroup {
				continue
			}
			for i := 0; i < len(members); i++ {
				for j := i + 1; j < len(members); j++ {
					b.addEdge(TopologyEdge{
						SourceID:     members[i],
						TargetID:     members[j],
						Type:         "shares_mount",
						Direction:    "undirected",
						Source:       "docker_mount",
						EvidenceKind: TopologyEvidenceConfigured,
						Detail:       mountPath,
						Confidence:   1.0,
					})
				}
			}
		}

		// 4. Compose project / private network app -> data backend inferred links.
		groups := make(map[string][]*containerInfo)
		for _, c := range siblings {
			proj := strings.TrimSpace(c.resource.Docker.ComposeProject)
			if proj == "" && c.resource.Docker.Podman != nil {
				proj = strings.TrimSpace(c.resource.Docker.Podman.ComposeProject)
			}
			if proj != "" {
				key := "compose:" + proj
				groups[key] = append(groups[key], c)
			}
			for nw := range c.networks {
				if !defaultDockerNetworkNames[strings.ToLower(nw)] {
					key := "net:" + nw
					groups[key] = append(groups[key], c)
				}
			}
		}
		for _, groupKey := range sortedMapKeys(groups) {
			members := groups[groupKey]
			if len(members) < 2 || len(members) > topologyMaxSharedPeerGroup {
				continue
			}
			var apps, backends []*containerInfo
			for _, m := range members {
				if m.isBackend {
					backends = append(backends, m)
				} else if !m.isTraefik && !m.isCaddy {
					apps = append(apps, m)
				}
			}
			source := "docker_compose"
			if strings.HasPrefix(groupKey, "net:") {
				source = "docker_network"
			}
			for _, app := range apps {
				for _, be := range backends {
					if app.resource.ID == be.resource.ID {
						continue
					}
					b.addEdge(TopologyEdge{
						SourceID:     app.resource.ID,
						TargetID:     be.resource.ID,
						Type:         string(RelDependsOn),
						Direction:    "directed",
						Source:       source,
						EvidenceKind: TopologyEvidenceInferred,
						Detail:       be.imageRepo,
						Confidence:   0.75,
					})
				}
			}
		}
	}
}

func (b *topologyBuilder) buildKubernetesExposures() {
	type k8sScopeKey struct {
		clusterID string
		namespace string
	}
	podIdxByScope := make(map[k8sScopeKey][]int)
	serviceIdxByScope := make(map[k8sScopeKey][]int)
	serviceIDByScopeName := make(map[string]string)
	ingressIndices := make([]int, 0)
	ingressReferencedServices := make(map[string]bool)

	for i := range b.raw {
		r := &b.raw[i]
		if r.Kubernetes == nil {
			continue
		}
		clusterID := strings.TrimSpace(r.Kubernetes.ClusterID)
		if clusterID == "" && r.ParentID != nil {
			clusterID = CanonicalResourceID(*r.ParentID)
		}
		ns := strings.TrimSpace(r.Kubernetes.Namespace)
		scope := k8sScopeKey{clusterID: clusterID, namespace: ns}
		switch CanonicalResourceType(r.Type) {
		case ResourceTypePod:
			if _, ok := b.nodes[r.ID]; ok {
				podIdxByScope[scope] = append(podIdxByScope[scope], i)
			}
		case ResourceTypeK8sService:
			serviceIdxByScope[scope] = append(serviceIdxByScope[scope], i)
			svcName := strings.TrimSpace(r.Kubernetes.SourceName)
			if svcName == "" {
				svcName = strings.TrimSpace(r.Name)
			}
			serviceIDByScopeName[clusterID+"\x00"+ns+"\x00"+svcName] = r.ID
		case ResourceTypeK8sIngress:
			ingressIndices = append(ingressIndices, i)
			if svcName := strings.TrimSpace(r.Kubernetes.ServiceName); svcName != "" && len(r.Kubernetes.Hosts) > 0 {
				ingressReferencedServices[clusterID+"\x00"+ns+"\x00"+svcName] = true
			}
		}
	}

	// Apply NodePort/LoadBalancer ports in-place as matches are found and retain
	// only pod IDs for Services actually referenced by an Ingress.
	ingressServicePodIDs := make(map[string][]string)
	for scope, svcIndices := range serviceIdxByScope {
		podIndices := podIdxByScope[scope]
		if len(podIndices) == 0 {
			continue
		}
		for _, svcIdx := range svcIndices {
			svc := &b.raw[svcIdx]
			if len(svc.Kubernetes.Selector) == 0 {
				continue
			}
			svcName := strings.TrimSpace(svc.Kubernetes.SourceName)
			if svcName == "" {
				svcName = strings.TrimSpace(svc.Name)
			}
			needPodIDs := ingressReferencedServices[scope.clusterID+"\x00"+scope.namespace+"\x00"+svcName]

			var ports []string
			svcType := strings.ToLower(strings.TrimSpace(svc.Kubernetes.ServiceType))
			if svcType == "nodeport" || svcType == "loadbalancer" {
				for _, sp := range svc.Kubernetes.ServicePorts {
					var portNum int32
					if svcType == "loadbalancer" {
						portNum = sp.Port
						if portNum <= 0 {
							portNum = sp.NodePort
						}
					} else {
						portNum = sp.NodePort
						if portNum <= 0 {
							portNum = sp.Port
						}
					}
					if portNum <= 0 {
						continue
					}
					proto := strings.ToLower(strings.TrimSpace(sp.Protocol))
					if proto != "" && proto != "tcp" {
						ports = appendUnique(ports, fmt.Sprintf("%d/%s", portNum, proto))
					} else {
						ports = appendUnique(ports, strconv.Itoa(int(portNum)))
					}
				}
			}
			if !needPodIDs && len(ports) == 0 {
				continue
			}
			for _, podIdx := range podIndices {
				pod := &b.raw[podIdx]
				if !labelsMatchSelector(pod.Kubernetes.Labels, svc.Kubernetes.Selector) {
					continue
				}
				if len(ports) > 0 {
					node := b.nodes[pod.ID]
					node.PublishedPorts = appendUniqueSlice(node.PublishedPorts, ports)
				}
				if needPodIDs {
					ingressServicePodIDs[svc.ID] = append(ingressServicePodIDs[svc.ID], pod.ID)
				}
			}
		}
	}

	// Emit Kubernetes Ingress exposures truthfully: live collector data populates
	// Ingress Hosts directly without backend ServiceName, so always surface the
	// Ingress resource's hosts, and link matching pods when ServiceName is set.
	for _, ingIdx := range ingressIndices {
		ing := &b.raw[ingIdx]
		hosts := normalizeStringSlice(ing.Kubernetes.Hosts)
		if len(hosts) == 0 {
			continue
		}
		linkedPods := false
		clusterID := strings.TrimSpace(ing.Kubernetes.ClusterID)
		if clusterID == "" && ing.ParentID != nil {
			clusterID = CanonicalResourceID(*ing.ParentID)
		}
		ns := strings.TrimSpace(ing.Kubernetes.Namespace)
		svcName := strings.TrimSpace(ing.Kubernetes.ServiceName)
		if svcName != "" {
			if svcID, ok := serviceIDByScopeName[clusterID+"\x00"+ns+"\x00"+svcName]; ok {
				for _, podID := range ingressServicePodIDs[svcID] {
					node := b.nodes[podID]
					node.ExposedHosts = appendUniqueSlice(node.ExposedHosts, hosts)
					linkedPods = true
					if _, hasIngNode := b.nodes[ing.ID]; hasIngNode {
						b.addEdge(TopologyEdge{
							SourceID:     podID,
							TargetID:     ing.ID,
							Type:         string(RelExposedBy),
							Direction:    "directed",
							Source:       "k8s_ingress",
							EvidenceKind: TopologyEvidenceConfigured,
							Detail:       strings.Join(hosts, ", "),
							Hosts:        hosts,
							Confidence:   1.0,
						})
					}
					b.addExposure(TopologyExposure{
						ResourceID:   podID,
						ResourceName: node.Name,
						ProxyID:      ing.ID,
						ProxyName:    topologyDisplayName(*ing),
						Kind:         "kubernetes_ingress",
						Hosts:        hosts,
					})
				}
			}
		}
		if !linkedPods {
			if ingNode, ok := b.nodes[ing.ID]; ok {
				b.addExposure(TopologyExposure{
					ResourceID:   ingNode.ID,
					ResourceName: ingNode.Name,
					Kind:         "kubernetes_ingress",
					Hosts:        hosts,
				})
			}
		}
	}
}

func availabilityCheckDetail(av *AvailabilityData) string {
	if av == nil {
		return ""
	}
	detail := strings.TrimSpace(av.Protocol)
	if av.Port > 0 {
		if detail != "" {
			return fmt.Sprintf("%s:%d", detail, av.Port)
		}
		return strconv.Itoa(av.Port)
	}
	return detail
}

func (b *topologyBuilder) buildAvailabilityLinks() {
	for _, r := range b.raw {
		if _, ok := b.nodes[r.ID]; !ok {
			continue
		}
		if CanonicalResourceType(r.Type) != ResourceTypeNetworkEndpoint || r.Availability == nil {
			continue
		}
		// When the registry already attached a resolved RelChecks relationship
		// (including held-member -> primary resolution), treat it as authoritative.
		if b.resolvedCheckSources[r.ID] {
			continue
		}
		targetID := CanonicalResourceID(r.Availability.LinkedResourceID)
		if targetID == "" || targetID == r.ID {
			continue
		}
		targetNode, ok := b.nodes[targetID]
		if !ok || targetNode.Type == string(ResourceTypeNetworkEndpoint) {
			continue
		}
		b.addEdge(TopologyEdge{
			SourceID:     r.ID,
			TargetID:     targetID,
			Type:         string(RelChecks),
			Direction:    "directed",
			Source:       "availability_check",
			EvidenceKind: TopologyEvidenceConfigured,
			Detail:       availabilityCheckDetail(r.Availability),
			Confidence:   1.0,
		})
	}
}

func (b *topologyBuilder) rootAncestorID(id string) string {
	visited := make(map[string]bool, 5)
	currID := id
	for depth := 0; depth < 5 && currID != "" && !visited[currID]; depth++ {
		visited[currID] = true
		r, ok := b.byID[currID]
		if !ok || r.ParentID == nil {
			break
		}
		pid := CanonicalResourceID(*r.ParentID)
		if pid == "" || visited[pid] {
			break
		}
		currID = pid
	}
	return currID
}

func normalizeMAC(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	return strings.ReplaceAll(s, "-", ":")
}

// parseVLANSubinterfaceID parses Linux/BSD 802.1Q VLAN subinterface names such
// as eth0.20, ens18.100, bond0.50, or vlan20.
func parseVLANSubinterfaceID(name string) (int, bool) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return 0, false
	}
	if idx := strings.LastIndexByte(trimmed, '.'); idx > 0 && idx < len(trimmed)-1 {
		if id, err := strconv.Atoi(trimmed[idx+1:]); err == nil && id > 0 && id <= 4094 {
			return id, true
		}
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "vlan") && len(lower) > 4 {
		if id, err := strconv.Atoi(lower[4:]); err == nil && id > 0 && id <= 4094 {
			return id, true
		}
	}
	return 0, false
}

func (b *topologyBuilder) vmwareConnectionScope(id string) string {
	visited := make(map[string]bool, 5)
	currID := id
	for depth := 0; depth < 5 && currID != "" && !visited[currID]; depth++ {
		visited[currID] = true
		r, ok := b.byID[currID]
		if !ok {
			break
		}
		if r.VMware != nil {
			if cid := strings.TrimSpace(r.VMware.ConnectionID); cid != "" {
				return "vmware:" + cid
			}
		}
		if r.ParentID == nil {
			break
		}
		currID = CanonicalResourceID(*r.ParentID)
	}
	return ""
}

func (b *topologyBuilder) proxmoxBridgeScope(id string) string {
	visited := make(map[string]bool, 5)
	currID := id
	var firstInstance string
	for depth := 0; depth < 5 && currID != "" && !visited[currID]; depth++ {
		visited[currID] = true
		r, ok := b.byID[currID]
		if !ok {
			break
		}
		if r.Proxmox != nil {
			if cid := strings.TrimSpace(r.Proxmox.ClusterID); cid != "" {
				return "cluster:" + cid
			}
			if firstInstance == "" {
				if inst := strings.TrimSpace(r.Proxmox.Instance); inst != "" {
					firstInstance = "instance:" + inst
				}
			}
		}
		if cid := strings.TrimSpace(r.Identity.ProxmoxClusterID); cid != "" {
			return "cluster:" + cid
		}
		if r.ParentID == nil {
			break
		}
		currID = CanonicalResourceID(*r.ParentID)
	}
	return firstInstance
}

func (b *topologyBuilder) primarySiteScope(id string) string {
	if scopes := b.resourceSiteScopes(id); len(scopes) > 0 {
		return scopes[0]
	}
	return ""
}

func (b *topologyBuilder) resourceSiteScopes(id string) []string {
	visited := make(map[string]bool, 5)
	chain := make([]Resource, 0, 5)
	currID := id
	for depth := 0; depth < 5 && currID != "" && !visited[currID]; depth++ {
		visited[currID] = true
		r, ok := b.byID[currID]
		if !ok {
			break
		}
		chain = append(chain, r)
		if r.ParentID == nil {
			break
		}
		currID = CanonicalResourceID(*r.ParentID)
	}
	// 1. Prefer physical/hypervisor network-site scopes (Proxmox / VMware) across
	// the entire parent chain ahead of logical overlay clusters (Kubernetes), and
	// prefer persistent cluster IDs over standalone instance IDs across the whole
	// chain so a guest VM carrying only Instance=I matches its parent's ClusterID=C.
	var clusterScopes, instanceScopes, vmwareScopes []string
	for _, r := range chain {
		if r.Proxmox != nil {
			if cid := strings.TrimSpace(r.Proxmox.ClusterID); cid != "" {
				clusterScopes = appendUnique(clusterScopes, "cluster:"+cid)
			}
			if inst := strings.TrimSpace(r.Proxmox.Instance); inst != "" {
				instanceScopes = appendUnique(instanceScopes, "instance:"+inst)
			}
		}
		if cid := strings.TrimSpace(r.Identity.ProxmoxClusterID); cid != "" {
			clusterScopes = appendUnique(clusterScopes, "cluster:"+cid)
		}
		if r.VMware != nil {
			if conn := strings.TrimSpace(r.VMware.ConnectionID); conn != "" {
				vmwareScopes = appendUnique(vmwareScopes, "vmware:"+conn)
			}
		}
	}
	if len(clusterScopes) > 0 || len(instanceScopes) > 0 || len(vmwareScopes) > 0 {
		scopes := make([]string, 0, len(clusterScopes)+len(vmwareScopes)+len(instanceScopes))
		scopes = append(scopes, clusterScopes...)
		scopes = append(scopes, vmwareScopes...)
		scopes = append(scopes, instanceScopes...)
		return scopes
	}
	// 2. Fall back to Kubernetes cluster scope when no hypervisor site exists.
	for _, r := range chain {
		if r.Kubernetes != nil {
			if cid := strings.TrimSpace(r.Kubernetes.ClusterID); cid != "" {
				return []string{"k8s:" + cid}
			}
		}
	}
	// 3. Only fall back to display ClusterName when no persistent ID exists in
	// the entire parent chain.
	for _, r := range chain {
		if cn := strings.TrimSpace(r.Identity.ClusterName); cn != "" {
			return []string{"cluster-name:" + strings.ToLower(cn)}
		}
	}
	return nil
}

func canonicalReportedRouteAddr(raw string) (string, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || addr.IsUnspecified() {
		return "", false
	}
	return addr.String(), true
}

func isL2IsolatedNetworkID(netID string) bool {
	return strings.HasPrefix(netID, "bridge:") || strings.HasPrefix(netID, "pg:")
}

type gatewayPlacement struct {
	kind         string   // "", "l2", "non-l2", "l2-or-non-l2", "unresolved"
	l2Nets       []string // sorted unique isolated L2 network IDs when kind is "l2" or "l2-or-non-l2"
	subnetNetIDs []string // verified subnet network IDs containing the next-hop gateway IP, if known
}

func (p gatewayPlacement) key() string {
	if len(p.l2Nets) == 0 {
		return p.kind
	}
	return p.kind + ":" + strings.Join(p.l2Nets, ",")
}

func (p gatewayPlacement) singleL2() string {
	if p.kind == "l2" && len(p.l2Nets) == 1 {
		return p.l2Nets[0]
	}
	return ""
}

// proxmoxHostBridgeNetID recognizes a Proxmox hypervisor host's own bridge
// interface (such as vmbr0 or vmbr0.10) when that bridge exists in b.networks,
// allowing the host's gateway/DNS resolution to match monitored router VMs
// attached to that same Proxmox bridge and VLAN tag.
func (b *topologyBuilder) proxmoxHostBridgeNetID(r Resource, ifaceName string) string {
	if r.Proxmox == nil || !isHostNodeType(string(CanonicalResourceType(r.Type))) {
		return ""
	}
	trimmed := strings.TrimSpace(ifaceName)
	if trimmed == "" {
		return ""
	}
	bridgeScope := b.proxmoxBridgeScope(r.ID)
	if bridgeScope == "" {
		bridgeScope = b.primarySiteScope(r.ID)
	}
	if bridgeScope == "" {
		bridgeScope = "host:" + b.rootAncestorID(r.ID)
	}
	baseName := trimmed
	vlan := 0
	if subVLAN, isVLAN := parseVLANSubinterfaceID(trimmed); isVLAN {
		if idx := strings.LastIndexByte(trimmed, '.'); idx > 0 {
			baseName = trimmed[:idx]
			vlan = subVLAN
		}
	}
	if !strings.HasPrefix(strings.ToLower(baseName), "vmbr") {
		return ""
	}
	candID := fmt.Sprintf("bridge:%s:%s:%d", bridgeScope, baseName, vlan)
	if _, exists := b.networks[candID]; exists {
		return candID
	}
	return ""
}

// resolveDirectPrefixPlacement checks whether any non-local interface on r
// reports an IPv4 CIDR prefix covering targetAddr, returning the longest-prefix
// candidate placement (and any unambiguously containing subnet IDs) along with
// whether any interface prefix was present at all.
func (b *topologyBuilder) resolveDirectPrefixPlacement(r Resource, targetAddr netip.Addr) (pl gatewayPlacement, matchedDirect bool, hasAnyPrefix bool) {
	if !targetAddr.IsValid() {
		return gatewayPlacement{}, false, false
	}
	bestBits := -1
	var bestL2 []string
	var bestSubnets []string
	bestHasNonL2 := false
	for _, iface := range allNetworkInterfaces(r) {
		if isHostLocalInterface(iface.Name) {
			continue
		}
		ifaceKey := strings.ToLower(strings.TrimSpace(iface.Name))
		for _, rawAddr := range iface.Addresses {
			pfx, ok := parseValidIPv4Prefix(rawAddr)
			if !ok {
				continue
			}
			hasAnyPrefix = true
			if !pfx.Masked().Contains(targetAddr) {
				continue
			}
			bits := pfx.Bits()
			if bits < bestBits {
				continue
			}
			var ifaceL2 []string
			var ifaceSubnets []string
			if hostBridge := b.proxmoxHostBridgeNetID(r, iface.Name); hostBridge != "" {
				ifaceL2 = appendUnique(ifaceL2, hostBridge)
			}
			maskedCIDR := pfx.Masked().String()
			if ifaceKey != "" {
				for nid := range b.nodeIfaceNets[r.ID+"\x00"+ifaceKey] {
					if isL2IsolatedNetworkID(nid) {
						ifaceL2 = appendUnique(ifaceL2, nid)
					} else if nw, ok := b.networks[nid]; ok && nw.Kind == "subnet" && nw.CIDR == maskedCIDR {
						ifaceSubnets = appendUnique(ifaceSubnets, nid)
					}
				}
			}
			if len(ifaceL2) == 0 || len(ifaceSubnets) == 0 {
				for nid := range b.nodeIPNets[r.ID+"\x00"+pfx.Addr().String()] {
					if isL2IsolatedNetworkID(nid) {
						if len(ifaceL2) == 0 {
							ifaceL2 = appendUnique(ifaceL2, nid)
						}
					} else if nw, ok := b.networks[nid]; ok && nw.Kind == "subnet" && nw.CIDR == maskedCIDR {
						ifaceSubnets = appendUnique(ifaceSubnets, nid)
					}
				}
			}
			if bits > bestBits {
				bestBits = bits
				bestL2 = ifaceL2
				bestSubnets = ifaceSubnets
				bestHasNonL2 = len(ifaceL2) == 0
				matchedDirect = true
			} else {
				if len(ifaceL2) == 0 {
					bestHasNonL2 = true
				}
				for _, nid := range ifaceL2 {
					bestL2 = appendUnique(bestL2, nid)
				}
				for _, nid := range ifaceSubnets {
					bestSubnets = appendUnique(bestSubnets, nid)
				}
			}
		}
	}
	if !matchedDirect {
		return gatewayPlacement{}, false, hasAnyPrefix
	}
	sort.Strings(bestL2)
	sort.Strings(bestSubnets)
	var verifiedSubnets []string
	if len(bestSubnets) == 1 {
		verifiedSubnets = bestSubnets
	}
	if len(bestL2) > 0 && !bestHasNonL2 {
		return gatewayPlacement{kind: "l2", l2Nets: bestL2, subnetNetIDs: verifiedSubnets}, true, hasAnyPrefix
	}
	if len(bestL2) > 0 && bestHasNonL2 {
		return gatewayPlacement{kind: "l2-or-non-l2", l2Nets: bestL2, subnetNetIDs: verifiedSubnets}, true, hasAnyPrefix
	}
	return gatewayPlacement{kind: "non-l2", subnetNetIDs: verifiedSubnets}, true, hasAnyPrefix
}

// resolveUserGatewayPlacement determines the routing placement for a host's
// default gateway interface. Named interfaces never fall back to an unrelated
// NIC's sole bridge: an unresolved named route returns kind "unresolved", while
// a Proxmox host vmbr* interface maps to its discovered Proxmox bridge, and an
// unnamed route derives its placement from containing interface prefixes when
// available before falling back to node-wide network attachments.
func (b *topologyBuilder) resolveUserGatewayPlacement(r Resource, gwIface string, gwAddr netip.Addr) gatewayPlacement {
	if ifaceKey := strings.ToLower(strings.TrimSpace(gwIface)); ifaceKey != "" {
		var matchingSubnets []string
		nets := b.nodeIfaceNets[r.ID+"\x00"+ifaceKey]
		if gwAddr.IsValid() {
			bestBits := -1
			for nid := range nets {
				if nw, ok := b.networks[nid]; ok && nw.Kind == "subnet" && nw.CIDR != "" {
					if pfx, err := netip.ParsePrefix(nw.CIDR); err == nil && pfx.Contains(gwAddr) {
						if pfx.Bits() > bestBits {
							bestBits = pfx.Bits()
							matchingSubnets = []string{nid}
						} else if pfx.Bits() == bestBits {
							matchingSubnets = appendUnique(matchingSubnets, nid)
						}
					}
				}
			}
		}
		var verifiedSubnets []string
		if len(matchingSubnets) == 1 {
			verifiedSubnets = matchingSubnets
		}
		if hostBridge := b.proxmoxHostBridgeNetID(r, gwIface); hostBridge != "" {
			return gatewayPlacement{kind: "l2", l2Nets: []string{hostBridge}, subnetNetIDs: verifiedSubnets}
		}
		if len(nets) > 0 {
			var l2 []string
			hasNonL2 := false
			for nid := range nets {
				if isL2IsolatedNetworkID(nid) {
					l2 = appendUnique(l2, nid)
				} else {
					hasNonL2 = true
				}
			}
			sort.Strings(l2)
			if len(l2) > 0 && !hasNonL2 {
				return gatewayPlacement{kind: "l2", l2Nets: l2, subnetNetIDs: verifiedSubnets}
			}
			if len(l2) > 0 && hasNonL2 {
				return gatewayPlacement{kind: "l2-or-non-l2", l2Nets: l2, subnetNetIDs: verifiedSubnets}
			}
			return gatewayPlacement{kind: "non-l2", subnetNetIDs: verifiedSubnets}
		}
		// Named route has no recorded interface placement (e.g. missing address
		// inventory): retain uncertainty instead of inheriting another NIC's VLAN.
		return gatewayPlacement{kind: "unresolved"}
	}
	if directPl, matchedDirect, _ := b.resolveDirectPrefixPlacement(r, gwAddr); matchedDirect {
		return directPl
	}
	var l2 []string
	hasNonL2 := false
	for nid := range b.nodeNetworks[r.ID] {
		if isL2IsolatedNetworkID(nid) {
			l2 = appendUnique(l2, nid)
		} else {
			hasNonL2 = true
		}
	}
	sort.Strings(l2)
	if len(l2) > 0 && hasNonL2 {
		return gatewayPlacement{kind: "l2-or-non-l2", l2Nets: l2}
	}
	if len(l2) > 0 {
		return gatewayPlacement{kind: "l2", l2Nets: l2}
	}
	return gatewayPlacement{}
}

// resolveUserDNSPlacement determines the routing placement used to reach
// dnsAddr from r. On-subnet resolvers (covered by a reported interface IPv4
// prefix) preserve their exact candidate placements; off-subnet routed
// resolvers distinct from the default gateway IP resolve at L3 site scope so
// cross-VLAN monitored DNS servers remain linked when unambiguous.
func (b *topologyBuilder) resolveUserDNSPlacement(r Resource, dnsAddr, gwAddr netip.Addr, gwPlacement gatewayPlacement) gatewayPlacement {
	if directPl, matchedDirect, hasAnyPrefix := b.resolveDirectPrefixPlacement(r, dnsAddr); matchedDirect {
		return directPl
	} else if hasAnyPrefix && (!gwAddr.IsValid() || dnsAddr != gwAddr) {
		// Off-subnet (routed) resolver distinct from the default gateway: resolve
		// at L3 site scope independently of the default gateway's L2 VLAN.
		return gatewayPlacement{}
	}
	if gwPlacement.kind != "" {
		return gwPlacement
	}
	return b.resolveUserGatewayPlacement(r, "", netip.Addr{})
}

// ownerL2NetworksForIP returns the isolated L2 attachment IDs (bridge / port
// group) on which ownerID holds ip, plus whether ip itself is explicitly
// placed off the owner's isolated L2 NICs.
type ownerIPPlacement struct {
	exactL2           []string
	possibleL2        []string
	possibleNonL2     bool
	isolatedElsewhere bool
}

func (b *topologyBuilder) ownerL2NetworksForIP(ownerID, ip string) ownerIPPlacement {
	if r, ok := b.byID[ownerID]; ok && r.Proxmox != nil && isHostNodeType(string(CanonicalResourceType(r.Type))) {
		var l2Nets []string
		for _, iface := range allNetworkInterfaces(r) {
			if hostBridge := b.proxmoxHostBridgeNetID(r, iface.Name); hostBridge != "" {
				for _, rawAddr := range iface.Addresses {
					if addr, ok := parseValidIPv4(rawAddr); ok && addr.String() == ip {
						l2Nets = appendUnique(l2Nets, hostBridge)
					}
				}
			}
		}
		if len(l2Nets) > 0 {
			return ownerIPPlacement{exactL2: l2Nets}
		}
	}
	var allL2 []string
	for nid := range b.nodeNetworks[ownerID] {
		if isL2IsolatedNetworkID(nid) {
			allL2 = appendUnique(allL2, nid)
		}
	}
	if nets := b.nodeIPNets[ownerID+"\x00"+ip]; len(nets) > 0 {
		var l2Nets []string
		for nid := range nets {
			if isL2IsolatedNetworkID(nid) {
				l2Nets = appendUnique(l2Nets, nid)
			}
		}
		return ownerIPPlacement{
			exactL2:           l2Nets,
			isolatedElsewhere: len(allL2) > 0 && len(l2Nets) == 0,
		}
	}
	if len(allL2) == 0 {
		return ownerIPPlacement{}
	}
	hasUnbridgedIface := false
	if r, ok := b.byID[ownerID]; ok {
		for _, iface := range allNetworkInterfaces(r) {
			if isHostLocalInterface(iface.Name) {
				continue
			}
			ifaceKey := strings.ToLower(strings.TrimSpace(iface.Name))
			ifaceHasL2 := false
			for nid := range b.nodeIfaceNets[ownerID+"\x00"+ifaceKey] {
				if isL2IsolatedNetworkID(nid) {
					ifaceHasL2 = true
					break
				}
			}
			if !ifaceHasL2 {
				hasUnbridgedIface = true
				break
			}
		}
	}
	// Only a single-L2 owner with no unbridged interfaces has unambiguous
	// placement for an unattributed guest IP. Multi-L2 owners (for example a
	// VMware guest attached to two port groups) keep unknown placement.
	if len(allL2) == 1 && !hasUnbridgedIface {
		return ownerIPPlacement{exactL2: allL2}
	}
	return ownerIPPlacement{
		possibleL2:    allL2,
		possibleNonL2: hasUnbridgedIface,
	}
}

func (b *topologyBuilder) buildGatewayAndDNSLinks() {
	// Index IP ownership strictly within each resource's known site/cluster scope
	// so two sites reusing private RFC1918 addresses never merge onto one router
	// or synthetic gateway.
	scopedIPOwners := make(map[string]map[string]struct{})
	for _, r := range b.raw {
		node, ok := b.nodes[r.ID]
		if !ok || CanonicalResourceType(r.Type) == ResourceTypeNetworkEndpoint {
			continue
		}
		scopes := b.resourceSiteScopes(r.ID)
		if len(scopes) == 0 {
			continue
		}
		for _, scope := range scopes {
			for _, ip := range node.Addresses {
				addToSetMap(scopedIPOwners, scope+"\x00"+ip, node.ID)
			}
		}
	}

	type routeBucket struct {
		scope     string
		placement gatewayPlacement
		ip        string
		users     map[string]struct{}
	}
	gwBuckets := make(map[string]*routeBucket)
	dnsBuckets := make(map[string]*routeBucket)
	addRouteUser := func(m map[string]*routeBucket, scope string, pl gatewayPlacement, ip, userID string) {
		k := scope + "\x00" + pl.key() + "\x00" + ip
		bucket, ok := m[k]
		if !ok {
			cpPl := pl
			cpPl.subnetNetIDs = append([]string(nil), pl.subnetNetIDs...)
			bucket = &routeBucket{scope: scope, placement: cpPl, ip: ip, users: make(map[string]struct{})}
			m[k] = bucket
		} else {
			for _, sub := range pl.subnetNetIDs {
				bucket.placement.subnetNetIDs = appendUnique(bucket.placement.subnetNetIDs, sub)
			}
		}
		bucket.users[userID] = struct{}{}
	}

	for _, r := range b.raw {
		node, ok := b.nodes[r.ID]
		if !ok || r.Agent == nil {
			continue
		}
		scopes := b.resourceSiteScopes(r.ID)
		primaryScope := ""
		if len(scopes) > 0 {
			primaryScope = scopes[0]
		}
		// Preserve reported gateway and DNS addresses (including IPv6 and loopback
		// resolvers) on the node independently of IPv4 gateway/DNS edge eligibility.
		joinedGateway := false
		var gwAddr netip.Addr
		var gwPlacement gatewayPlacement
		for _, gw := range r.Agent.DefaultGateways {
			if reported, ok := canonicalReportedRouteAddr(gw.Address); ok && node.DefaultGateway == "" {
				node.DefaultGateway = reported
			}
			if !joinedGateway && primaryScope != "" {
				if addr, ok := parseValidIPv4(gw.Address); ok {
					gwAddr = addr
					gwPlacement = b.resolveUserGatewayPlacement(r, gw.Interface, addr)
					addRouteUser(gwBuckets, primaryScope, gwPlacement, addr.String(), r.ID)
					joinedGateway = true
				}
			}
		}
		for _, rawDNS := range r.Agent.DNSServers {
			if reported, ok := canonicalReportedRouteAddr(rawDNS); ok {
				node.DNSServers = appendUnique(node.DNSServers, reported)
			}
			if primaryScope != "" {
				if addr, ok := parseValidIPv4(rawDNS); ok {
					dnsPlacement := b.resolveUserDNSPlacement(r, addr, gwAddr, gwPlacement)
					addRouteUser(dnsBuckets, primaryScope, dnsPlacement, addr.String(), r.ID)
				}
			}
		}
	}

	matchCompatibleOwner := func(scope string, pl gatewayPlacement, ip string) (ownerID string, matched bool, ambiguous bool) {
		owners := scopedIPOwners[scope+"\x00"+ip]
		if len(owners) == 0 {
			return "", false, false
		}
		switch pl.kind {
		case "":
			if len(owners) == 1 {
				return soleKey(owners), true, false
			}
			return "", false, true
		case "non-l2":
			// Reject owners whose IP is bound to an isolated VLAN bridge or port
			// group when the client route is explicitly unbridged.
			var compatible []string
			hasPossibleNonL2 := false
			for oid := range owners {
				op := b.ownerL2NetworksForIP(oid, ip)
				if len(op.exactL2) == 0 && len(op.possibleL2) == 0 {
					compatible = append(compatible, oid)
				} else if op.possibleNonL2 {
					hasPossibleNonL2 = true
				}
			}
			if len(compatible) == 1 && !hasPossibleNonL2 {
				return compatible[0], true, false
			}
			return "", false, len(compatible) > 1 || hasPossibleNonL2
		case "unresolved":
			// Missing inventory for the named route interface gives no basis to
			// choose among multiple site owners. Only accept a sole site owner
			// that has no isolated L2 boundary on ip.
			if len(owners) != 1 {
				return "", false, true
			}
			soleOwner := soleKey(owners)
			op := b.ownerL2NetworksForIP(soleOwner, ip)
			if len(op.exactL2) == 0 && len(op.possibleL2) == 0 {
				return soleOwner, true, false
			}
			if len(op.possibleL2) > 0 {
				return "", false, true
			}
			return "", false, false
		case "l2", "l2-or-non-l2":
			candSet := make(map[string]bool, len(pl.l2Nets))
			for _, nid := range pl.l2Nets {
				candSet[nid] = true
			}
			var exactMatches []string
			var possibleMatches []string
			var unscopedL2Matches []string
			for oid := range owners {
				op := b.ownerL2NetworksForIP(oid, ip)
				if len(op.exactL2) > 0 {
					for _, onid := range op.exactL2 {
						if candSet[onid] {
							exactMatches = append(exactMatches, oid)
							break
						}
					}
					continue
				}
				if len(op.possibleL2) > 0 {
					matchedPossible := false
					for _, onid := range op.possibleL2 {
						if candSet[onid] {
							matchedPossible = true
							break
						}
					}
					if matchedPossible || (pl.kind == "l2-or-non-l2" && op.possibleNonL2) {
						possibleMatches = append(possibleMatches, oid)
					}
					continue
				}
				if pl.kind == "l2-or-non-l2" || !op.isolatedElsewhere {
					unscopedL2Matches = append(unscopedL2Matches, oid)
				}
			}
			if len(exactMatches) == 1 {
				if pl.kind == "l2-or-non-l2" && (len(unscopedL2Matches) > 0 || len(possibleMatches) > 0) {
					return "", false, true
				}
				return exactMatches[0], true, false
			}
			if len(exactMatches) > 1 {
				return "", false, true
			}
			if len(possibleMatches) > 0 {
				return "", false, true
			}
			if len(unscopedL2Matches) == 1 {
				if pl.kind == "l2-or-non-l2" || len(owners) == 1 {
					return unscopedL2Matches[0], true, false
				}
				return "", false, true
			}
			return "", false, len(unscopedL2Matches) > 1
		default:
			return "", false, false
		}
	}

	synthGatewayID := func(scope string, pl gatewayPlacement, ip string) string {
		if l2 := pl.singleL2(); l2 != "" {
			return fmt.Sprintf("gateway:%s:%s", l2, ip)
		}
		if len(pl.l2Nets) > 0 {
			return fmt.Sprintf("gateway:%s:%s:%s", scope, pl.key(), ip)
		}
		return fmt.Sprintf("gateway:%s:%s", scope, ip)
	}

	synthGWBucketKeys := make(map[string]bool)
	for _, key := range sortedMapKeys(gwBuckets) {
		bucket := gwBuckets[key]
		users := sortedSetKeys(bucket.users)
		var gwID string
		if ownerID, ok, _ := matchCompatibleOwner(bucket.scope, bucket.placement, bucket.ip); ok {
			gwID = ownerID
		} else {
			gwID = synthGatewayID(bucket.scope, bucket.placement, bucket.ip)
			synthGWBucketKeys[key] = true
			gwNode, exists := b.nodes[gwID]
			if !exists {
				gwNode = &TopologyNode{
					ID:          gwID,
					Name:        "Gateway (" + bucket.ip + ")",
					Type:        "gateway",
					Platform:    "network",
					Status:      "unmonitored",
					Addresses:   []string{bucket.ip},
					Unmonitored: true,
				}
				b.nodes[gwID] = gwNode
			}
			// Apply every bucket's verified L2 and containing-subnet attachments
			// even if an earlier bucket already created gwNode.
			if l2 := bucket.placement.singleL2(); l2 != "" {
				if nw, ok := b.networks[l2]; ok {
					b.attachToNetwork(gwNode, *nw, 0, nil)
				}
			}
			for _, sub := range bucket.placement.subnetNetIDs {
				if nw, ok := b.networks[sub]; ok {
					b.attachToNetwork(gwNode, *nw, 0, nil)
				}
			}
		}
		for _, userID := range users {
			if userID == gwID {
				continue
			}
			b.addEdge(TopologyEdge{
				SourceID:     gwID,
				TargetID:     userID,
				Type:         "gateway_of",
				Direction:    "directed",
				Source:       "agent_gateway",
				EvidenceKind: TopologyEvidenceObserved,
				Detail:       bucket.ip,
				Confidence:   1.0,
			})
		}
	}

	for _, key := range sortedMapKeys(dnsBuckets) {
		bucket := dnsBuckets[key]
		synthGWID := synthGatewayID(bucket.scope, bucket.placement, bucket.ip)
		var dnsID string
		if ownerID, ok, ambiguous := matchCompatibleOwner(bucket.scope, bucket.placement, bucket.ip); ok {
			dnsID = ownerID
		} else if !ambiguous && synthGWBucketKeys[key] {
			if _, ok := b.nodes[synthGWID]; ok {
				dnsID = synthGWID
			} else {
				continue
			}
		} else {
			continue
		}
		for _, userID := range sortedSetKeys(bucket.users) {
			if userID == dnsID {
				continue
			}
			b.addEdge(TopologyEdge{
				SourceID:     dnsID,
				TargetID:     userID,
				Type:         "dns_of",
				Direction:    "directed",
				Source:       "agent_dns",
				EvidenceKind: TopologyEvidenceObserved,
				Detail:       bucket.ip,
				Confidence:   1.0,
			})
		}
	}
}

func (b *topologyBuilder) buildPublishedPortExposures() {
	for _, id := range sortedMapKeys(b.nodes) {
		node := b.nodes[id]
		if len(node.PublishedPorts) == 0 {
			continue
		}
		b.addExposure(TopologyExposure{
			ResourceID:   node.ID,
			ResourceName: node.Name,
			Kind:         "published_port",
			Ports:        append([]string(nil), node.PublishedPorts...),
		})
	}
}

func (b *topologyBuilder) addExposure(exp TopologyExposure) {
	key := exp.Kind + "\x00" + exp.ResourceID + "\x00" + exp.ProxyID + "\x00" + strings.Join(exp.Hosts, ",") + "\x00" + strings.Join(exp.Ports, ",")
	if _, exists := b.exposedSet[key]; exists {
		return
	}
	b.exposedSet[key] = struct{}{}
	b.exposed = append(b.exposed, exp)
}

func (b *topologyBuilder) addEdge(edge TopologyEdge) {
	if edge.SourceID == "" || edge.TargetID == "" || edge.SourceID == edge.TargetID || edge.Type == "" {
		return
	}
	if edge.Direction == "undirected" && edge.SourceID > edge.TargetID {
		edge.SourceID, edge.TargetID = edge.TargetID, edge.SourceID
	}
	if edge.Direction == "" {
		edge.Direction = "directed"
	}
	if edge.EvidenceKind == "" {
		edge.EvidenceKind = TopologyEvidenceObserved
	}
	edge.Confidence = sanitizeConfidence(edge.Confidence)
	key := edge.SourceID + "\x00" + edge.TargetID + "\x00" + edge.Type
	if existing, ok := b.edges[key]; ok {
		if edge.Confidence > existing.Confidence ||
			(edge.Confidence == existing.Confidence && compareEdgeSourcePrecedence(edge.Source, existing.Source) > 0) {
			existing.Confidence = edge.Confidence
			if edge.Source != "" {
				existing.Source = edge.Source
			}
			if edge.EvidenceKind != "" {
				existing.EvidenceKind = edge.EvidenceKind
			}
		}
		existing.Ports = mergeUniqueInts(existing.Ports, edge.Ports)
		existing.Hosts = appendUniqueSlice(existing.Hosts, edge.Hosts)
		if d := strings.TrimSpace(edge.Detail); d != "" {
			addToSetMap(b.edgeDetails, key, d)
			existing.Detail = strings.Join(sortedSetKeys(b.edgeDetails[key]), ", ")
		}
		return
	}
	edge.ID = hashTopologyEdgeID(edge.SourceID, edge.TargetID, edge.Type)
	edge.Ports = mergeUniqueInts(nil, edge.Ports)
	edge.Hosts = normalizeStringSlice(edge.Hosts)
	if d := strings.TrimSpace(edge.Detail); d != "" {
		addToSetMap(b.edgeDetails, key, d)
		edge.Detail = d
	}
	cp := edge
	b.edges[key] = &cp
}

func hashTopologyEdgeID(src, dst, typ string) string {
	sum := sha256.Sum256([]byte(src + "\x00" + dst + "\x00" + typ))
	return "edge_" + hex.EncodeToString(sum[:8])
}

func compareEdgeSourcePrecedence(a, b string) int {
	pa, pb := edgeSourcePriority[a], edgeSourcePriority[b]
	if pa != pb {
		if pa > pb {
			return 1
		}
		return -1
	}
	if a < b {
		return 1
	}
	if a > b {
		return -1
	}
	return 0
}

func (b *topologyBuilder) materialize(now time.Time, opts TopologyOptions, focusID string) TopologySnapshot {
	allowedNodes := make(map[string]bool, len(b.nodes))
	for id := range b.nodes {
		allowedNodes[id] = true
	}

	// 1. Focus resource neighborhood (direct 1-hop dependencies and dependents).
	// Subsequent platform and network filters apply as strict intersection so
	// filtered slices never include nodes outside the requested platform/network.
	if focusID != "" {
		neighbors := map[string]bool{focusID: true}
		for _, e := range b.edges {
			if e.SourceID == focusID {
				neighbors[e.TargetID] = true
			} else if e.TargetID == focusID {
				neighbors[e.SourceID] = true
			}
		}
		allowedNodes = neighbors
	}

	// 2. Platform filter.
	if pf := strings.ToLower(strings.TrimSpace(opts.Platform)); pf != "" {
		for id := range allowedNodes {
			if node, ok := b.nodes[id]; !ok || !strings.EqualFold(node.Platform, pf) {
				delete(allowedNodes, id)
			}
		}
	}

	// 3. Network filter (matches network ID, label, or CIDR, case-insensitive).
	if nf := strings.ToLower(strings.TrimSpace(opts.Network)); nf != "" {
		matchingNets := make(map[string]bool)
		for id, nw := range b.networks {
			if strings.EqualFold(id, nf) ||
				strings.EqualFold(nw.Label, nf) ||
				strings.Contains(strings.ToLower(nw.Label), nf) ||
				strings.Contains(strings.ToLower(nw.CIDR), nf) {
				matchingNets[id] = true
			}
		}
		for id := range allowedNodes {
			matched := false
			for nid := range b.nodeNetworks[id] {
				if matchingNets[nid] {
					matched = true
					break
				}
			}
			if !matched {
				delete(allowedNodes, id)
			}
		}
	}

	// 4. Filter edges.
	relFilter := strings.ToLower(strings.TrimSpace(opts.RelationshipType))
	edges := make([]TopologyEdge, 0, len(b.edges))
	for _, e := range b.edges {
		if !allowedNodes[e.SourceID] || !allowedNodes[e.TargetID] {
			continue
		}
		if focusID != "" && e.SourceID != focusID && e.TargetID != focusID {
			continue
		}
		if relFilter != "" && !strings.EqualFold(e.Type, relFilter) {
			continue
		}
		edges = append(edges, *e)
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].SourceID != edges[j].SourceID {
			return edges[i].SourceID < edges[j].SourceID
		}
		if edges[i].TargetID != edges[j].TargetID {
			return edges[i].TargetID < edges[j].TargetID
		}
		return edges[i].Type < edges[j].Type
	})

	// When relationshipType filter is set, narrow nodes to endpoints of matching edges.
	if relFilter != "" {
		relNodes := make(map[string]bool)
		if focusID != "" && allowedNodes[focusID] {
			relNodes[focusID] = true
		}
		for _, e := range edges {
			relNodes[e.SourceID] = true
			relNodes[e.TargetID] = true
		}
		allowedNodes = relNodes
	}

	nodes := make([]TopologyNode, 0, len(allowedNodes))
	for id := range allowedNodes {
		if node, ok := b.nodes[id]; ok {
			cp := *node
			cp.Networks = sortedSetKeys(b.nodeNetworks[id])
			sort.Strings(cp.Addresses)
			sort.Strings(cp.PublishedPorts)
			sort.Strings(cp.ExposedHosts)
			sort.Strings(cp.Accelerators)
			nodes = append(nodes, cp)
		}
	}
	sort.Slice(nodes, func(i, j int) bool {
		return nodes[i].ID < nodes[j].ID
	})

	// 5. Enforce server-side result bounds so large estates stay within payload budgets.
	limit := opts.Limit
	if limit <= 0 {
		limit = TopologyDefaultLimit
	}
	if limit > TopologyMaxLimit {
		limit = TopologyMaxLimit
	}
	totalNodeCount := len(nodes)
	totalEdgeCount := len(edges)
	truncated := false
	if len(nodes) > limit {
		truncated = true
		if focusID != "" {
			for idx := range nodes {
				if nodes[idx].ID == focusID {
					if idx > 0 {
						focusNode := nodes[idx]
						copy(nodes[1:idx+1], nodes[0:idx])
						nodes[0] = focusNode
					}
					break
				}
			}
		}
		nodes = nodes[:limit]
		sort.Slice(nodes, func(i, j int) bool {
			return nodes[i].ID < nodes[j].ID
		})
		kept := make(map[string]bool, len(nodes))
		for _, n := range nodes {
			kept[n.ID] = true
		}
		allowedNodes = kept
		filteredEdges := make([]TopologyEdge, 0, len(edges))
		for _, e := range edges {
			if kept[e.SourceID] && kept[e.TargetID] {
				filteredEdges = append(filteredEdges, e)
			}
		}
		edges = filteredEdges
	}
	if len(edges) > topologyMaxEdgesCap {
		truncated = true
		edges = edges[:topologyMaxEdgesCap]
	}

	// 6. Build filtered networks and recompute health from per-network
	// interface metrics for distinct surviving members.
	networks := make([]TopologyNetwork, 0, len(b.networks))
	for _, nwID := range sortedMapKeys(b.networks) {
		nw := b.networks[nwID]
		members := make([]string, 0, len(b.networkMembers[nwID]))
		var maxSpeed int64
		downCount := 0
		for _, mid := range sortedSetKeys(b.networkMembers[nwID]) {
			if !allowedNodes[mid] {
				continue
			}
			members = append(members, mid)
			pairKey := nwID + "\x00" + mid
			if speed := b.netNodeSpeed[pairKey]; speed > maxSpeed {
				maxSpeed = speed
			}
			downCount += len(b.netNodeDownIfaces[pairKey])
		}
		if len(members) == 0 {
			continue
		}
		cp := *nw
		cp.MemberCount = len(members)
		cp.MemberIDs = members
		cp.LinkSpeedMbps = maxSpeed
		cp.LinkDownCount = downCount
		networks = append(networks, cp)
	}

	exposed := make([]TopologyExposure, 0, len(b.exposed))
	for _, exp := range b.exposed {
		if !allowedNodes[exp.ResourceID] {
			continue
		}
		exposed = append(exposed, exp)
	}
	sort.Slice(exposed, func(i, j int) bool {
		if exposed[i].ResourceID != exposed[j].ResourceID {
			return exposed[i].ResourceID < exposed[j].ResourceID
		}
		if exposed[i].Kind != exposed[j].Kind {
			return exposed[i].Kind < exposed[j].Kind
		}
		return exposed[i].ProxyID < exposed[j].ProxyID
	})

	summary := TopologySummary{
		FocusResourceID: focusID,
		NodeCount:       len(nodes),
		TotalNodeCount:  totalNodeCount,
		EdgeCount:       len(edges),
		TotalEdgeCount:  totalEdgeCount,
		NetworkCount:    len(networks),
		ExposedCount:    len(exposed),
		Limit:           limit,
		Truncated:       truncated,
	}
	for _, n := range nodes {
		switch {
		case isHostNodeType(n.Type):
			summary.HostCount++
		case isWorkloadNodeType(n.Type):
			summary.WorkloadCount++
		case n.Type == string(ResourceTypeStorage):
			summary.StorageCount++
		case n.Type == string(ResourceTypeNetworkEndpoint):
			summary.CheckCount++
		}
	}

	return TopologySnapshot{
		GeneratedAt: now,
		Summary:     summary,
		Networks:    networks,
		Nodes:       nodes,
		Edges:       edges,
		Exposed:     exposed,
	}
}

func anonymizeTopologySnapshot(snap TopologySnapshot) TopologySnapshot {
	snap.Anonymized = true
	nodeIDMap := make(map[string]string, len(snap.Nodes))
	nodeNameMap := make(map[string]string, len(snap.Nodes))
	netIDMap := make(map[string]string, len(snap.Networks))
	proxyIDMap := make(map[string]string)
	proxyNameMap := make(map[string]string)
	clusterMap := make(map[string]string)
	hostMap := make(map[string]string)
	typeCounters := make(map[string]int)

	labelPrefix := func(nodeType string) string {
		switch nodeType {
		case string(ResourceTypeAgent), string(ResourceTypeK8sNode):
			return "Host"
		case string(ResourceTypeVM):
			return "VM"
		case string(ResourceTypeSystemContainer):
			return "LXC"
		case string(ResourceTypeAppContainer), string(ResourceTypeDockerService):
			return "Container"
		case string(ResourceTypePod):
			return "Pod"
		case string(ResourceTypeK8sIngress):
			return "Ingress"
		case string(ResourceTypeStorage):
			return "Storage"
		case string(ResourceTypePBS):
			return "Backup"
		case string(ResourceTypePMG):
			return "Mail"
		case string(ResourceTypeNetworkEndpoint):
			return "Check"
		case "gateway":
			return "Gateway"
		default:
			return "Node"
		}
	}

	for i, n := range snap.Nodes {
		anonID := fmt.Sprintf("node-%d", i+1)
		prefix := labelPrefix(n.Type)
		typeCounters[prefix]++
		anonName := fmt.Sprintf("%s %d", prefix, typeCounters[prefix])
		nodeIDMap[n.ID] = anonID
		nodeNameMap[n.ID] = anonName
	}

	for i, nw := range snap.Networks {
		netIDMap[nw.ID] = fmt.Sprintf("net-%d", i+1)
	}

	anonHost := func(h string) string {
		h = strings.TrimSpace(h)
		if h == "" {
			return ""
		}
		if existing, ok := hostMap[h]; ok {
			return existing
		}
		val := fmt.Sprintf("service-%d.example.invalid", len(hostMap)+1)
		hostMap[h] = val
		return val
	}

	anonCluster := func(c string) string {
		c = strings.TrimSpace(c)
		if c == "" {
			return ""
		}
		if existing, ok := clusterMap[c]; ok {
			return existing
		}
		val := fmt.Sprintf("cluster-%d", len(clusterMap)+1)
		clusterMap[c] = val
		return val
	}

	anonProxy := func(rawID string) (string, string) {
		if mappedID, ok := nodeIDMap[rawID]; ok {
			return mappedID, nodeNameMap[rawID]
		}
		if mappedID, ok := proxyIDMap[rawID]; ok {
			return mappedID, proxyNameMap[rawID]
		}
		idx := len(proxyIDMap) + 1
		id := fmt.Sprintf("proxy-%d", idx)
		name := fmt.Sprintf("Proxy %d", idx)
		proxyIDMap[rawID] = id
		proxyNameMap[rawID] = name
		return id, name
	}

	if snap.Summary.FocusResourceID != "" {
		if mapped, ok := nodeIDMap[snap.Summary.FocusResourceID]; ok {
			snap.Summary.FocusResourceID = mapped
		} else {
			snap.Summary.FocusResourceID = "node-0"
		}
	}

	for i := range snap.Nodes {
		n := &snap.Nodes[i]
		origID := n.ID
		n.ID = nodeIDMap[origID]
		n.Name = nodeNameMap[origID]
		if n.ParentID != "" {
			origParent := n.ParentID
			if mapped, ok := nodeIDMap[origParent]; ok {
				n.ParentID = mapped
				n.ParentName = nodeNameMap[origParent]
			} else {
				n.ParentID = ""
				n.ParentName = ""
			}
		} else {
			n.ParentName = ""
		}
		if n.Health != nil {
			n.Health = sanitizeAnonymizedHealth(n.Health)
		}
		if n.ClusterID != "" {
			n.ClusterID = anonCluster(n.ClusterID)
		}
		if n.ClusterName != "" {
			n.ClusterName = anonCluster(n.ClusterName)
		}
		if lowerType := strings.ToLower(strings.TrimSpace(n.Type)); knownNodeTypes[lowerType] {
			n.Type = lowerType
		} else {
			n.Type = "unknown"
		}
		if lowerStatus := strings.ToLower(strings.TrimSpace(n.Status)); knownNodeStatuses[lowerStatus] {
			n.Status = lowerStatus
		} else {
			n.Status = "unknown"
		}
		if lowerPlatform := strings.ToLower(strings.TrimSpace(n.Platform)); knownPlatforms[lowerPlatform] {
			n.Platform = lowerPlatform
		} else {
			n.Platform = "unknown"
		}
		if n.Technology != "" {
			if lowerTech := strings.ToLower(strings.TrimSpace(n.Technology)); knownTechnologies[lowerTech] {
				n.Technology = lowerTech
			} else {
				n.Technology = ""
			}
		}
		n.Addresses = nil
		n.DefaultGateway = ""
		n.DNSServers = nil
		n.ComposeProject = ""
		n.Namespace = ""
		n.PublishedPorts = sanitizeAnonymizedPorts(n.PublishedPorts)
		if len(n.Accelerators) > 0 {
			redactedAcc := make([]string, 0, len(n.Accelerators))
			for _, acc := range n.Accelerators {
				redactedAcc = appendUnique(redactedAcc, anonymizeAcceleratorToken(acc))
			}
			sort.Strings(redactedAcc)
			n.Accelerators = redactedAcc
		}
		if len(n.Networks) > 0 {
			mapped := make([]string, 0, len(n.Networks))
			for _, nid := range n.Networks {
				if m, ok := netIDMap[nid]; ok {
					mapped = append(mapped, m)
				}
			}
			n.Networks = mapped
		}
		if len(n.ExposedHosts) > 0 {
			mapped := make([]string, 0, len(n.ExposedHosts))
			for _, h := range n.ExposedHosts {
				mapped = append(mapped, anonHost(h))
			}
			n.ExposedHosts = mapped
		}
	}

	nameByAnonID := make(map[string]string, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nameByAnonID[n.ID] = n.Name
	}
	for i := range snap.Nodes {
		if snap.Nodes[i].ParentID != "" {
			snap.Nodes[i].ParentName = nameByAnonID[snap.Nodes[i].ParentID]
		}
	}

	for i := range snap.Networks {
		nw := &snap.Networks[i]
		nw.ID = netIDMap[nw.ID]
		nw.Label = fmt.Sprintf("Network %d", i+1)
		if lowerKind := strings.ToLower(strings.TrimSpace(nw.Kind)); knownNetworkKinds[lowerKind] {
			nw.Kind = lowerKind
		} else {
			nw.Kind = "unknown"
		}
		nw.CIDR = ""
		nw.Bridge = ""
		nw.VLAN = nil
		mapped := make([]string, 0, len(nw.MemberIDs))
		for _, mid := range nw.MemberIDs {
			if m, ok := nodeIDMap[mid]; ok {
				mapped = append(mapped, m)
			}
		}
		nw.MemberIDs = mapped
		nw.MemberCount = len(mapped)
	}

	for i := range snap.Edges {
		e := &snap.Edges[i]
		if m, ok := nodeIDMap[e.SourceID]; ok {
			e.SourceID = m
		}
		if m, ok := nodeIDMap[e.TargetID]; ok {
			e.TargetID = m
		}
		// Assign sequential export-local edge IDs so raw and anonymized edge
		// IDs cannot be correlated.
		e.ID = fmt.Sprintf("edge-%d", i+1)
		if lowerType := strings.ToLower(strings.TrimSpace(e.Type)); knownEdgeTypes[lowerType] {
			e.Type = lowerType
		} else {
			e.Type = "related_to"
		}
		if lowerDir := strings.ToLower(strings.TrimSpace(e.Direction)); knownEdgeDirections[lowerDir] {
			e.Direction = lowerDir
		} else {
			e.Direction = "directed"
		}
		if lowerEv := strings.ToLower(strings.TrimSpace(e.EvidenceKind)); knownEvidenceKinds[lowerEv] {
			e.EvidenceKind = lowerEv
		} else {
			e.EvidenceKind = TopologyEvidenceInferred
		}
		if !knownEdgeSources[e.Source] {
			e.Source = "resource_relationship"
		}
		if len(e.Hosts) > 0 {
			mapped := make([]string, 0, len(e.Hosts))
			for _, h := range e.Hosts {
				mapped = append(mapped, anonHost(h))
			}
			e.Hosts = mapped
		}
		if len(e.Ports) > 0 {
			parts := make([]string, 0, len(e.Ports))
			for _, p := range e.Ports {
				parts = append(parts, fmt.Sprintf("tcp/%d", p))
			}
			e.Detail = strings.Join(parts, ", ")
		} else {
			e.Detail = ""
		}
	}

	for i := range snap.Exposed {
		exp := &snap.Exposed[i]
		if m, ok := nodeIDMap[exp.ResourceID]; ok {
			exp.ResourceID = m
			exp.ResourceName = nameByAnonID[m]
		} else {
			exp.ResourceID = "node-0"
			exp.ResourceName = "Node 0"
		}
		if exp.ProxyID != "" || exp.ProxyName != "" {
			rawProxyKey := exp.ProxyID
			if rawProxyKey == "" {
				rawProxyKey = "name:" + exp.ProxyName
			}
			exp.ProxyID, exp.ProxyName = anonProxy(rawProxyKey)
		}
		if lowerKind := strings.ToLower(strings.TrimSpace(exp.Kind)); knownExposureKinds[lowerKind] {
			exp.Kind = lowerKind
		} else {
			exp.Kind = "unknown"
		}
		if len(exp.Hosts) > 0 {
			mapped := make([]string, 0, len(exp.Hosts))
			for _, h := range exp.Hosts {
				mapped = append(mapped, anonHost(h))
			}
			exp.Hosts = mapped
		}
		exp.Ports = sanitizeAnonymizedPorts(exp.Ports)
	}

	return snap
}

func anonymizeAcceleratorToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if knownAcceleratorTokens[trimmed] {
		return trimmed
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.Contains(lower, "igpu") || strings.Contains(lower, "quicksync") || strings.Contains(lower, "dri"):
		return "iGPU"
	case strings.Contains(lower, "tpu") || strings.Contains(lower, "coral"):
		return "TPU"
	case strings.Contains(lower, "npu") || strings.Contains(lower, "hailo"):
		return "NPU"
	case strings.Contains(lower, "gpu") || strings.Contains(lower, "nvidia") || strings.Contains(lower, "radeon") || strings.Contains(lower, "geforce") || strings.Contains(lower, "quadro") || strings.Contains(lower, "rtx"):
		return "GPU"
	default:
		return "PCIe"
	}
}

func proxmoxScopes(r Resource) []string {
	if r.Proxmox == nil {
		return nil
	}
	var out []string
	if cid := strings.TrimSpace(r.Proxmox.ClusterID); cid != "" {
		out = appendUnique(out, "cluster:"+cid)
	}
	if inst := strings.TrimSpace(r.Proxmox.Instance); inst != "" {
		out = appendUnique(out, "instance:"+inst)
	}
	return out
}

func isPBSDatastore(r Resource) bool {
	if r.Storage == nil {
		return false
	}
	storageType := strings.TrimSpace(r.Storage.Type)
	return strings.EqualFold(storageType, "pbs") || strings.EqualFold(storageType, "pbs-datastore")
}

func isInferredAvailabilityCorrelation(rel ResourceRelationship) bool {
	if rel.Confidence > 0 && rel.Confidence < 1.0 {
		return true
	}
	if rel.Metadata != nil {
		if rule, ok := rel.Metadata["correlationRule"].(string); ok {
			lower := strings.ToLower(strings.TrimSpace(rule))
			if strings.Contains(lower, "ip") || strings.Contains(lower, "host") || strings.Contains(lower, "auto") {
				return true
			}
		}
	}
	return false
}

func ifaceLinkSpeed(iface NetworkInterface) int64 {
	if iface.SpeedMbps != nil && *iface.SpeedMbps > 0 {
		return *iface.SpeedMbps
	}
	return 0
}

func ifaceLinkDown(iface NetworkInterface) int {
	if iface.LinkUp != nil && !*iface.LinkUp {
		return 1
	}
	return 0
}

func ifaceIdentityKey(iface NetworkInterface) string {
	if name := strings.TrimSpace(iface.Name); name != "" {
		return name
	}
	if mac := strings.TrimSpace(iface.MAC); mac != "" {
		return mac
	}
	return "iface"
}

func perIPLinkTelemetry(r Resource) (map[string]int64, map[string][]string) {
	speeds := make(map[string]int64)
	downIfaces := make(map[string][]string)
	for _, iface := range allNetworkInterfaces(r) {
		if isHostLocalInterface(iface.Name) {
			continue
		}
		s := ifaceLinkSpeed(iface)
		isDown := ifaceLinkDown(iface) > 0
		ifaceKey := ifaceIdentityKey(iface)
		for _, raw := range iface.Addresses {
			addr, ok := parseValidIPv4(raw)
			if !ok {
				continue
			}
			ip := addr.String()
			if s > speeds[ip] {
				speeds[ip] = s
			}
			if isDown {
				downIfaces[ip] = appendUnique(downIfaces[ip], ifaceKey)
			}
		}
	}
	return speeds, downIfaces
}

func sanitizeAnonymizedPorts(ports []string) []string {
	if len(ports) == 0 {
		return nil
	}
	out := make([]string, 0, len(ports))
	for _, raw := range ports {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if portStr, proto, hasProto := strings.Cut(trimmed, "/"); hasProto {
			if _, err := strconv.Atoi(portStr); err != nil {
				continue
			}
			lowerProto := strings.ToLower(strings.TrimSpace(proto))
			if knownPortProtocols[lowerProto] {
				out = appendUnique(out, portStr+"/"+lowerProto)
			} else {
				out = appendUnique(out, portStr)
			}
		} else if _, err := strconv.Atoi(trimmed); err == nil {
			out = appendUnique(out, trimmed)
		}
	}
	sort.Strings(out)
	return out
}

func topologyDisplayName(r Resource) string {
	if r.Canonical != nil && strings.TrimSpace(r.Canonical.DisplayName) != "" {
		return strings.TrimSpace(r.Canonical.DisplayName)
	}
	if strings.TrimSpace(r.Name) != "" {
		return strings.TrimSpace(r.Name)
	}
	return r.ID
}

func topologyPlatform(r Resource) string {
	switch CanonicalResourceType(r.Type) {
	case ResourceTypeNetworkEndpoint:
		return "availability"
	case ResourceTypePBS:
		return "pbs"
	case ResourceTypePMG:
		return "pmg"
	case ResourceTypeK8sCluster, ResourceTypeK8sNode, ResourceTypePod, ResourceTypeK8sIngress:
		return "kubernetes"
	}
	if r.Proxmox != nil {
		return "proxmox"
	}
	if r.VMware != nil {
		return "vmware"
	}
	if r.TrueNAS != nil {
		return "truenas"
	}
	if r.Kubernetes != nil {
		return "kubernetes"
	}
	if r.Agent != nil && (strings.EqualFold(strings.TrimSpace(r.Agent.HostProfile), "unraid") ||
		r.Agent.Unraid != nil ||
		strings.Contains(strings.ToLower(r.Agent.OSName), "unraid")) {
		return "unraid"
	}
	if r.Docker != nil {
		return "docker"
	}
	if r.PBS != nil {
		return "pbs"
	}
	if r.PMG != nil {
		return "pmg"
	}
	if r.Storage != nil && strings.TrimSpace(r.Storage.Platform) != "" {
		return strings.ToLower(strings.TrimSpace(r.Storage.Platform))
	}
	if r.Agent != nil {
		return "host"
	}
	if tech := strings.ToLower(strings.TrimSpace(r.Technology)); tech != "" {
		return tech
	}
	return "unknown"
}

func cloneResourceHealth(in *ResourceHealth) *ResourceHealth {
	if in == nil {
		return nil
	}
	out := &ResourceHealth{
		Verdict: in.Verdict,
	}
	if len(in.Reasons) > 0 {
		out.Reasons = append([]ResourceHealthReason(nil), in.Reasons...)
	}
	return out
}

func sanitizeAnonymizedHealth(in *ResourceHealth) *ResourceHealth {
	if in == nil {
		return nil
	}
	out := &ResourceHealth{
		Verdict: in.Verdict,
	}
	if len(in.Reasons) > 0 {
		out.Reasons = make([]ResourceHealthReason, 0, len(in.Reasons))
		for _, reason := range in.Reasons {
			code := strings.TrimSpace(reason.Code)
			if code == "" {
				continue
			}
			// Keep only bounded safe reason codes under anonymize; strip free-form details.
			out.Reasons = append(out.Reasons, ResourceHealthReason{Code: code})
		}
	}
	return out
}

func isHostNodeType(t string) bool {
	switch t {
	case string(ResourceTypeAgent), string(ResourceTypeK8sNode), string(ResourceTypePBS), string(ResourceTypePMG):
		return true
	default:
		return false
	}
}

func isWorkloadNodeType(t string) bool {
	switch t {
	case string(ResourceTypeVM), string(ResourceTypeSystemContainer), string(ResourceTypeAppContainer), string(ResourceTypeDockerService), string(ResourceTypePod):
		return true
	default:
		return false
	}
}

func hostAliases(r Resource, displayName string) []string {
	var out []string
	add := func(v string) {
		v = strings.ToLower(strings.TrimSpace(v))
		if v != "" {
			out = appendUnique(out, v)
		}
	}
	add(displayName)
	add(r.Name)
	for _, h := range r.Identity.Hostnames {
		add(h)
	}
	if r.Proxmox != nil {
		add(r.Proxmox.NodeName)
		add(r.Proxmox.NodeDisplayName)
		for _, a := range r.Proxmox.NodeAliases {
			add(a)
		}
	}
	if r.Agent != nil {
		add(r.Agent.Hostname)
	}
	if r.Docker != nil {
		add(r.Docker.Hostname)
	}
	return out
}

func allNetworkInterfaces(r Resource) []NetworkInterface {
	var out []NetworkInterface
	if r.Agent != nil {
		out = append(out, r.Agent.NetworkInterfaces...)
	}
	if r.Proxmox != nil {
		out = append(out, r.Proxmox.NetworkInterfaces...)
	}
	return out
}

func isHostLocalInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" || lower == "lo" || lower == "lo0" {
		return true
	}
	for _, pfx := range hostLocalPrefixes {
		if strings.HasPrefix(lower, pfx) {
			return true
		}
	}
	return false
}

func parseValidIPv4(raw string) (netip.Addr, bool) {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '/'); idx >= 0 {
		s = s[:idx]
	}
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.Is4() {
		return netip.Addr{}, false
	}
	if addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() || addr.IsMulticast() {
		return netip.Addr{}, false
	}
	if addr.As4()[0] == 0 {
		return netip.Addr{}, false
	}
	return addr, true
}

func parseValidIPv4Prefix(raw string) (netip.Prefix, bool) {
	s := strings.TrimSpace(raw)
	if !strings.Contains(s, "/") {
		return netip.Prefix{}, false
	}
	pfx, err := netip.ParsePrefix(s)
	if err != nil || !pfx.Addr().Is4() || pfx.Bits() <= 0 || pfx.Bits() > 32 {
		return netip.Prefix{}, false
	}
	if _, ok := parseValidIPv4(pfx.Addr().String()); !ok {
		return netip.Prefix{}, false
	}
	return pfx, true
}

func prefixCoveredByAny(pfx netip.Prefix, candidates []netip.Prefix) bool {
	for _, c := range candidates {
		if c.Contains(pfx.Addr()) && c.Bits() <= pfx.Bits() {
			return true
		}
	}
	return false
}

func addrInAnyPrefix(addr netip.Addr, candidates []netip.Prefix) bool {
	for _, c := range candidates {
		if c.Contains(addr) {
			return true
		}
	}
	return false
}

func extractNonLocalIPv4s(r Resource) []string {
	localIPs := make(map[string]bool)
	var out []string

	for _, iface := range allNetworkInterfaces(r) {
		isLocal := isHostLocalInterface(iface.Name)
		for _, raw := range iface.Addresses {
			addr, ok := parseValidIPv4(raw)
			if !ok {
				continue
			}
			if isLocal {
				localIPs[addr.String()] = true
			} else {
				out = appendUnique(out, addr.String())
			}
		}
	}

	for _, raw := range r.Identity.IPAddresses {
		addr, ok := parseValidIPv4(raw)
		if !ok || localIPs[addr.String()] {
			continue
		}
		out = appendUnique(out, addr.String())
	}

	if r.VMware != nil {
		for _, raw := range r.VMware.GuestIPAddresses {
			if addr, ok := parseValidIPv4(raw); ok && !localIPs[addr.String()] {
				out = appendUnique(out, addr.String())
			}
		}
	}

	if CanonicalResourceType(r.Type) == ResourceTypeNetworkEndpoint && r.Availability != nil && r.Availability.Address != "" {
		if addr, ok := parseValidIPv4(r.Availability.Address); ok {
			out = appendUnique(out, addr.String())
		}
	}

	return out
}

func extractPublishedPorts(r Resource) []string {
	var out []string
	if r.Docker != nil {
		for _, p := range r.Docker.Ports {
			if p.PublicPort > 0 {
				proto := strings.ToLower(strings.TrimSpace(p.Protocol))
				if proto != "" && proto != "tcp" {
					out = appendUnique(out, fmt.Sprintf("%d/%s", p.PublicPort, proto))
				} else {
					out = appendUnique(out, strconv.Itoa(p.PublicPort))
				}
			}
		}
		for _, ep := range r.Docker.EndpointPorts {
			if ep.PublishedPort > 0 {
				proto := strings.ToLower(strings.TrimSpace(ep.Protocol))
				if proto != "" && proto != "tcp" {
					out = appendUnique(out, fmt.Sprintf("%d/%s", ep.PublishedPort, proto))
				} else {
					out = appendUnique(out, strconv.FormatUint(uint64(ep.PublishedPort), 10))
				}
			}
		}
	}
	if r.TrueNAS != nil && r.TrueNAS.App != nil {
		for _, p := range r.TrueNAS.App.UsedPorts {
			proto := strings.ToLower(strings.TrimSpace(p.Protocol))
			for _, hp := range p.HostPorts {
				if hp.HostPort > 0 {
					if proto != "" && proto != "tcp" {
						out = appendUnique(out, fmt.Sprintf("%d/%s", hp.HostPort, proto))
					} else {
						out = appendUnique(out, strconv.Itoa(hp.HostPort))
					}
				}
			}
		}
	}
	return out
}

func extractLinkTelemetry(r Resource) (int64, int) {
	var maxSpeed int64
	downCount := 0
	for _, iface := range allNetworkInterfaces(r) {
		if isHostLocalInterface(iface.Name) {
			continue
		}
		if iface.SpeedMbps != nil && *iface.SpeedMbps > maxSpeed {
			maxSpeed = *iface.SpeedMbps
		}
		if iface.LinkUp != nil && !*iface.LinkUp {
			downCount++
		}
	}
	return maxSpeed, downCount
}

func extractAccelerators(r Resource) []string {
	var out []string
	if r.Proxmox != nil {
		for _, a := range r.Proxmox.Accelerators {
			if trimmed := strings.TrimSpace(a); trimmed != "" {
				out = appendUnique(out, trimmed)
			}
		}
	}
	if r.Docker != nil {
		for _, a := range r.Docker.Accelerators {
			if trimmed := strings.TrimSpace(a); trimmed != "" {
				out = appendUnique(out, trimmed)
			}
		}
		for _, m := range r.Docker.Mounts {
			src := strings.ToLower(strings.TrimSpace(m.Source))
			switch {
			case strings.HasPrefix(src, "/dev/nvidia"):
				out = appendUnique(out, "GPU")
			case strings.HasPrefix(src, "/dev/dri") || strings.HasPrefix(src, "/dev/kfd"):
				out = appendUnique(out, "iGPU")
			case strings.HasPrefix(src, "/dev/apex"):
				out = appendUnique(out, "TPU")
			case strings.HasPrefix(src, "/dev/hailo"):
				out = appendUnique(out, "NPU")
			}
		}
	}
	if r.Agent != nil && r.Agent.Sensors != nil && len(r.Agent.Sensors.GPU) > 0 {
		out = appendUnique(out, "GPU")
	}
	return out
}

func isBackupStorage(r Resource) bool {
	if r.Storage == nil {
		return false
	}
	if strings.EqualFold(r.Storage.Type, "pbs") {
		return true
	}
	if strings.Contains(strings.ToLower(r.Storage.Content), "backup") {
		return true
	}
	for _, ct := range r.Storage.ContentTypes {
		if strings.EqualFold(strings.TrimSpace(ct), "backup") {
			return true
		}
	}
	return false
}

func sameFilesystem(totalA, usedA, totalB, usedB int64) bool {
	if totalA <= 0 || totalB <= 0 {
		return false
	}
	maxTotal := math.Max(float64(totalA), float64(totalB))
	if math.Abs(float64(totalA-totalB))/maxTotal > topologySameFilesystemTolerance {
		return false
	}
	if math.Abs(float64(usedA-usedB))/maxTotal > topologySameFilesystemTolerance {
		return false
	}
	return true
}

func isExternalGuestMount(d DiskInfo) bool {
	mp := strings.TrimSpace(d.Mountpoint)
	if mp == "" || mp == "/" || strings.HasPrefix(mp, "/boot") || strings.HasPrefix(mp, "/snap") {
		return false
	}
	fs := strings.ToLower(strings.TrimSpace(d.Filesystem))
	dev := strings.ToLower(strings.TrimSpace(d.Device))
	if fs == "nfs" || fs == "nfs4" || fs == "cifs" || fs == "smb3" || fs == "fuse.sshfs" || fs == "virtiofs" || fs == "9p" {
		return true
	}
	if strings.HasPrefix(dev, "mp") || strings.Contains(dev, ":/") || strings.HasPrefix(dev, "//") {
		return true
	}
	return false
}

func cleanUnixPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/") {
		return ""
	}
	return path.Clean(trimmed)
}

func isSystemBindPath(clean string) bool {
	if systemBindExact[clean] {
		return true
	}
	for _, pfx := range systemBindPrefixes {
		if strings.HasPrefix(clean, pfx) {
			return true
		}
	}
	return false
}

func pathWithinPrefix(candidate, prefix string) bool {
	if candidate == prefix {
		return true
	}
	return strings.HasPrefix(candidate, strings.TrimRight(prefix, "/")+"/")
}

func extractNamedDockerVolume(src string) string {
	s := strings.TrimSpace(src)
	if s == "" {
		return ""
	}
	if m := dockerVolPathRegex.FindStringSubmatch(s); len(m) >= 2 {
		s = strings.TrimSpace(m[1])
	}
	if s == "" || strings.HasPrefix(s, "/") || hex64Pattern.MatchString(s) {
		return ""
	}
	return s
}

func imageRepoName(image string) string {
	s := strings.TrimSpace(image)
	if s == "" {
		return ""
	}
	if idx := strings.IndexByte(s, '@'); idx >= 0 {
		s = s[:idx]
	}
	if lastSlash := strings.LastIndexByte(s, '/'); lastSlash >= 0 {
		s = s[lastSlash+1:]
	}
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		s = s[:idx]
	}
	return strings.ToLower(strings.TrimSpace(s))
}

type traefikExprKind int

const (
	traefikExprUnknown traefikExprKind = iota
	traefikExprHost
	traefikExprHostRegexp
	traefikExprNot
	traefikExprAnd
	traefikExprOr
)

type traefikExpr struct {
	kind         traefikExprKind
	hosts        []string
	regexps      []*regexp.Regexp
	literalHosts []string
	left         *traefikExpr
	right        *traefikExpr
}

func (e *traefikExpr) collectPositiveHosts(negated bool, out *[]string) {
	if e == nil {
		return
	}
	switch e.kind {
	case traefikExprHost:
		if !negated {
			for _, h := range e.hosts {
				*out = appendUnique(*out, h)
			}
		}
	case traefikExprHostRegexp:
		if !negated {
			for _, h := range e.literalHosts {
				*out = appendUnique(*out, h)
			}
		}
	case traefikExprNot:
		e.left.collectPositiveHosts(!negated, out)
	case traefikExprAnd, traefikExprOr:
		e.left.collectPositiveHosts(negated, out)
		e.right.collectPositiveHosts(negated, out)
	}
}

// matchesHost evaluates whether candidateHost can satisfy this Traefik rule's
// boolean host constraints under De Morgan negation pushdown. Non-Host
// matchers (PathPrefix, HostRegexp, Headers, etc.) remain satisfiable (true)
// under either polarity.
func (e *traefikExpr) matchesHost(candidateHost string, negated bool) bool {
	if e == nil {
		return true
	}
	switch e.kind {
	case traefikExprUnknown:
		return true
	case traefikExprHost:
		matched := false
		for _, h := range e.hosts {
			if h == "*" || strings.EqualFold(h, candidateHost) {
				matched = true
				break
			}
		}
		if negated {
			return !matched
		}
		return matched
	case traefikExprHostRegexp:
		matched := false
		lowerHost := strings.ToLower(candidateHost)
		for _, re := range e.regexps {
			if re.MatchString(lowerHost) {
				matched = true
				break
			}
		}
		if negated {
			return !matched
		}
		return matched
	case traefikExprNot:
		return e.left.matchesHost(candidateHost, !negated)
	case traefikExprAnd:
		if negated {
			return e.left.matchesHost(candidateHost, true) || e.right.matchesHost(candidateHost, true)
		}
		return e.left.matchesHost(candidateHost, false) && e.right.matchesHost(candidateHost, false)
	case traefikExprOr:
		if negated {
			return e.left.matchesHost(candidateHost, true) && e.right.matchesHost(candidateHost, true)
		}
		return e.left.matchesHost(candidateHost, false) || e.right.matchesHost(candidateHost, false)
	default:
		return true
	}
}

const (
	maxTraefikRuleLen   = 8192
	maxTraefikRuleDepth = 64
	maxTraefikRuleNodes = 256
)

type traefikRuleParser struct {
	s       string
	proto   string
	v2      bool
	pos     int
	depth   int
	nodes   int
	invalid bool
}

func (p *traefikRuleParser) newNode(expr *traefikExpr) *traefikExpr {
	p.nodes++
	if p.nodes > maxTraefikRuleNodes {
		p.invalid = true
		return nil
	}
	return expr
}

func (p *traefikRuleParser) skipWS() {
	for p.pos < len(p.s) {
		switch p.s[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *traefikRuleParser) parseOr() *traefikExpr {
	left := p.parseAnd()
	if p.invalid || left == nil {
		p.invalid = true
		return nil
	}
	for {
		p.skipWS()
		if strings.HasPrefix(p.s[p.pos:], "||") {
			p.pos += 2
			right := p.parseAnd()
			if p.invalid || right == nil {
				p.invalid = true
				return nil
			}
			left = p.newNode(&traefikExpr{kind: traefikExprOr, left: left, right: right})
			if p.invalid {
				return nil
			}
			continue
		}
		return left
	}
}

func (p *traefikRuleParser) parseAnd() *traefikExpr {
	left := p.parseNot()
	if p.invalid || left == nil {
		p.invalid = true
		return nil
	}
	for {
		p.skipWS()
		if strings.HasPrefix(p.s[p.pos:], "&&") {
			p.pos += 2
			right := p.parseNot()
			if p.invalid || right == nil {
				p.invalid = true
				return nil
			}
			left = p.newNode(&traefikExpr{kind: traefikExprAnd, left: left, right: right})
			if p.invalid {
				return nil
			}
			continue
		}
		return left
	}
}

func (p *traefikRuleParser) parseNot() *traefikExpr {
	p.skipWS()
	if p.pos < len(p.s) && p.s[p.pos] == '!' {
		if p.depth >= maxTraefikRuleDepth {
			p.invalid = true
			return nil
		}
		p.depth++
		p.pos++
		operand := p.parseNot()
		p.depth--
		if p.invalid || operand == nil {
			p.invalid = true
			return nil
		}
		return p.newNode(&traefikExpr{kind: traefikExprNot, left: operand})
	}
	return p.parsePrimary()
}

func (p *traefikRuleParser) parsePrimary() *traefikExpr {
	p.skipWS()
	if p.pos >= len(p.s) {
		p.invalid = true
		return nil
	}
	if p.s[p.pos] == '(' {
		if p.depth >= maxTraefikRuleDepth {
			p.invalid = true
			return nil
		}
		p.depth++
		p.pos++
		expr := p.parseOr()
		p.depth--
		p.skipWS()
		if p.invalid || expr == nil || p.pos >= len(p.s) || p.s[p.pos] != ')' {
			p.invalid = true
			return nil
		}
		p.pos++
		return expr
	}
	start := p.pos
	if ch := p.s[p.pos]; !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_') {
		p.invalid = true
		return nil
	}
	for p.pos < len(p.s) {
		ch := p.s[p.pos]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			p.pos++
		} else {
			break
		}
	}
	ident := p.s[start:p.pos]
	p.skipWS()
	if ident == "" || p.pos >= len(p.s) || p.s[p.pos] != '(' {
		p.invalid = true
		return nil
	}
	p.pos++ // consume '('
	argStart := p.pos
	depth := 1
	inBacktick := false
	inDouble := false
	escaped := false
	for p.pos < len(p.s) && depth > 0 {
		ch := p.s[p.pos]
		p.pos++
		if inBacktick {
			if ch == '`' {
				inBacktick = false
			}
			continue
		}
		if inDouble {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		switch ch {
		case '`':
			inBacktick = true
		case '"':
			inDouble = true
		case '(':
			depth++
		case ')':
			depth--
		}
	}
	if depth != 0 || inBacktick || inDouble {
		p.invalid = true
		return nil
	}
	argEnd := p.pos - 1
	inner := p.s[argStart:argEnd]
	args, ok := parseTraefikQuotedArgs(inner)
	if !ok || len(args) == 0 {
		p.invalid = true
		return nil
	}
	lowerIdent := strings.ToLower(ident)
	switch p.proto {
	case "tcp":
		switch lowerIdent {
		case "hostsni":
			if !p.v2 && len(args) != 1 {
				p.invalid = true
				return nil
			}
			var hosts []string
			for _, h := range args {
				hosts = appendUnique(hosts, h)
			}
			return p.newNode(&traefikExpr{kind: traefikExprHost, hosts: hosts})
		case "hostsniregexp":
			if !p.v2 && len(args) != 1 {
				p.invalid = true
				return nil
			}
			var compiled []*regexp.Regexp
			var literals []string
			for _, pat := range args {
				re, ok := compileTraefikHostRegexp(pat, p.v2)
				if !ok {
					p.invalid = true
					return nil
				}
				compiled = append(compiled, re)
				if p.v2 && !strings.ContainsAny(pat, "{}") {
					literals = appendUnique(literals, pat)
				}
			}
			return p.newNode(&traefikExpr{kind: traefikExprHostRegexp, regexps: compiled, literalHosts: literals})
		case "clientip":
			if !p.v2 && len(args) != 1 {
				p.invalid = true
				return nil
			}
			for _, arg := range args {
				if _, err := netip.ParseAddr(arg); err != nil {
					if _, err := netip.ParsePrefix(arg); err != nil {
						p.invalid = true
						return nil
					}
				}
			}
			return p.newNode(&traefikExpr{kind: traefikExprUnknown})
		case "alpn":
			if !p.v2 && len(args) != 1 {
				p.invalid = true
				return nil
			}
			return p.newNode(&traefikExpr{kind: traefikExprUnknown})
		default:
			p.invalid = true
			return nil
		}
	case "http":
		switch lowerIdent {
		case "host":
			if !p.v2 && len(args) != 1 {
				p.invalid = true
				return nil
			}
			var hosts []string
			for _, h := range args {
				hosts = appendUnique(hosts, h)
			}
			return p.newNode(&traefikExpr{kind: traefikExprHost, hosts: hosts})
		case "hostregexp":
			if !p.v2 && len(args) != 1 {
				p.invalid = true
				return nil
			}
			var compiled []*regexp.Regexp
			var literals []string
			for _, pat := range args {
				re, ok := compileTraefikHostRegexp(pat, p.v2)
				if !ok {
					p.invalid = true
					return nil
				}
				compiled = append(compiled, re)
				if p.v2 && !strings.ContainsAny(pat, "{}") {
					literals = appendUnique(literals, pat)
				}
			}
			return p.newNode(&traefikExpr{kind: traefikExprHostRegexp, regexps: compiled, literalHosts: literals})
		case "path", "pathprefix":
			if !p.v2 && len(args) != 1 {
				p.invalid = true
				return nil
			}
			for _, arg := range args {
				if !strings.HasPrefix(arg, "/") {
					p.invalid = true
					return nil
				}
			}
		case "pathregexp":
			if p.v2 || len(args) != 1 || !compileTraefikRawRegexp(args[0]) {
				p.invalid = true
				return nil
			}
		case "headers":
			if !p.v2 || len(args) < 2 || len(args)%2 != 0 {
				p.invalid = true
				return nil
			}
		case "header":
			if p.v2 || len(args) != 2 {
				p.invalid = true
				return nil
			}
		case "headersregexp":
			if !p.v2 || len(args) < 2 || len(args)%2 != 0 {
				p.invalid = true
				return nil
			}
			for i := 1; i < len(args); i += 2 {
				if !compileTraefikRawRegexp(args[i]) {
					p.invalid = true
					return nil
				}
			}
		case "headerregexp":
			if p.v2 || len(args) != 2 || !compileTraefikRawRegexp(args[1]) {
				p.invalid = true
				return nil
			}
		case "query":
			if !p.v2 && len(args) > 2 {
				p.invalid = true
				return nil
			}
		case "queryregexp":
			if p.v2 {
				p.invalid = true
				return nil
			}
			// Traefik v3 QueryRegexp takes (key) or (key, pattern); only the
			// second argument is compiled as a regexp, while key is literal.
			if len(args) == 2 {
				if !compileTraefikRawRegexp(args[1]) {
					p.invalid = true
					return nil
				}
			} else if len(args) != 1 {
				p.invalid = true
				return nil
			}
		case "clientip":
			if !p.v2 && len(args) != 1 {
				p.invalid = true
				return nil
			}
			for _, arg := range args {
				if _, err := netip.ParseAddr(arg); err != nil {
					if _, err := netip.ParsePrefix(arg); err != nil {
						p.invalid = true
						return nil
					}
				}
			}
		case "method":
			if !p.v2 && len(args) != 1 {
				p.invalid = true
				return nil
			}
		case "hostheader":
			if !p.v2 {
				p.invalid = true
				return nil
			}
			var hosts []string
			for _, h := range args {
				hosts = appendUnique(hosts, h)
			}
			return p.newNode(&traefikExpr{kind: traefikExprHost, hosts: hosts})
		default:
			p.invalid = true
			return nil
		}
		return p.newNode(&traefikExpr{kind: traefikExprUnknown})
	default:
		p.invalid = true
		return nil
	}
}

// translateTraefikV2HostRegexp converts a Traefik v2 containous/mux host
// template (e.g. "{sub:[a-z]+}.example.com" or "example.com") into an
// anchored, case-insensitive RE2 regexp matching upstream validation rules
// (rejecting unbalanced braces, empty names, and empty patterns such as {sub:}).
func translateTraefikV2HostRegexp(pat string) (string, bool) {
	var b strings.Builder
	b.WriteString("(?i)^")
	for i := 0; i < len(pat); {
		if pat[i] == '}' {
			return "", false
		}
		if pat[i] != '{' {
			b.WriteString(regexp.QuoteMeta(pat[i : i+1]))
			i++
			continue
		}
		// Find matching '}' honoring nested regex quantifiers like {1,3}.
		depth := 1
		k := i + 1
		for k < len(pat) && depth > 0 {
			if pat[k] == '\\' && k+1 < len(pat) {
				k += 2
				continue
			}
			if pat[k] == '{' {
				depth++
			} else if pat[k] == '}' {
				depth--
				if depth == 0 {
					break
				}
			}
			k++
		}
		if depth != 0 {
			return "", false
		}
		inside := pat[i+1 : k]
		name, expr, hasColon := strings.Cut(inside, ":")
		if name == "" {
			return "", false
		}
		if hasColon && expr == "" {
			return "", false
		}
		if !hasColon {
			b.WriteString("[^.]+")
		} else {
			b.WriteString("(?:")
			b.WriteString(expr)
			b.WriteByte(')')
		}
		i = k + 1
	}
	b.WriteByte('$')
	return b.String(), true
}

// parseTraefikQuotedArgs extracts backtick raw string literals and Go
// double-quoted string literals (decoded via strconv.Unquote) from a Traefik
// matcher argument list.
func parseTraefikQuotedArgs(inner string) ([]string, bool) {
	var out []string
	skipWS := func(i int) int {
		for i < len(inner) {
			switch inner[i] {
			case ' ', '\t', '\n', '\r':
				i++
			default:
				return i
			}
		}
		return i
	}
	i := skipWS(0)
	if i >= len(inner) {
		return nil, false
	}
	for i < len(inner) {
		switch inner[i] {
		case '`':
			start := i + 1
			end := strings.IndexByte(inner[start:], '`')
			if end < 0 {
				return nil, false
			}
			val := strings.TrimSpace(inner[start : start+end])
			if val == "" {
				return nil, false
			}
			out = append(out, val)
			i = start + end + 1
		case '"':
			start := i
			i++
			escaped := false
			closed := false
			for i < len(inner) {
				ch := inner[i]
				i++
				if escaped {
					escaped = false
					continue
				}
				if ch == '\\' {
					escaped = true
					continue
				}
				if ch == '"' {
					closed = true
					break
				}
			}
			if !closed {
				return nil, false
			}
			unq, err := strconv.Unquote(inner[start:i])
			if err != nil {
				return nil, false
			}
			val := strings.TrimSpace(unq)
			if val == "" {
				return nil, false
			}
			out = append(out, val)
		default:
			return nil, false
		}
		i = skipWS(i)
		if i >= len(inner) {
			break
		}
		if inner[i] != ',' {
			return nil, false
		}
		i = skipWS(i + 1)
		if i >= len(inner) {
			return nil, false
		}
	}
	return out, len(out) > 0
}

func compileTraefikRawRegexp(raw string) bool {
	if raw == "" || len(raw) > 512 {
		return false
	}
	_, err := regexp.Compile(raw)
	return err == nil
}

func compileTraefikHostRegexp(raw string, v2 bool) (*regexp.Regexp, bool) {
	if raw == "" || len(raw) > 512 {
		return nil, false
	}
	pat := raw
	if v2 {
		var ok bool
		pat, ok = translateTraefikV2HostRegexp(raw)
		if !ok {
			return nil, false
		}
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil, false
	}
	return re, true
}

// isTraefikV2Image reports whether a Traefik container image tag explicitly
// identifies Traefik v2 (for example traefik:v2.11, traefik:2.11, traefik:v2).
func isTraefikV2Image(image string) bool {
	img := strings.TrimSpace(image)
	if at := strings.IndexByte(img, '@'); at >= 0 {
		img = img[:at]
	}
	lastSlash := strings.LastIndexByte(img, '/')
	lastColon := strings.LastIndexByte(img, ':')
	if lastColon <= lastSlash {
		return false
	}
	tag := strings.ToLower(strings.TrimSpace(img[lastColon+1:]))
	tag = strings.TrimPrefix(tag, "v")
	return tag == "2" || strings.HasPrefix(tag, "2.") || strings.HasPrefix(tag, "2-")
}

// traefikNormalizeName mirrors Traefik pkg/provider/configuration.go Normalize:
// split on runs of non-letter/non-number runes and join with a single hyphen,
// preserving case.
func traefikNormalizeName(s string) string {
	fargs := func(c rune) bool {
		return !unicode.IsLetter(c) && !unicode.IsNumber(c)
	}
	return strings.Join(strings.FieldsFunc(s, fargs), "-")
}

func traefikTCPRouterHasTLS(lowerLabels map[string]string, routerName string) bool {
	tlsKey := "traefik.tcp.routers." + routerName + ".tls"
	if val, exists := lowerLabels[tlsKey]; exists {
		if strings.EqualFold(strings.TrimSpace(val), "false") {
			return false
		}
		if strings.EqualFold(strings.TrimSpace(val), "true") {
			return true
		}
	}
	tlsPrefix := tlsKey + "."
	for lk := range lowerLabels {
		if strings.HasPrefix(lk, tlsPrefix) {
			return true
		}
	}
	return false
}

func traefikRouterTargetsContainer(rawLabels map[string]string, lowerLabels map[string]string, ruleKey, containerName, composeProject, composeService string, defaultV2 bool) (proto string, v2 bool, ok bool) {
	segs := strings.Split(ruleKey, ".")
	if len(segs) != 5 || segs[0] != "traefik" || segs[2] != "routers" || segs[3] == "" || segs[4] != "rule" {
		return "", false, false
	}
	proto = segs[1]
	if proto != "http" && proto != "tcp" {
		return "", false, false
	}
	routerName := segs[3]

	// Traefik rejects a TCP router with a named HostSNI rule when TLS is not
	// configured on that router.
	if proto == "tcp" && !traefikTCPRouterHasTLS(lowerLabels, routerName) {
		return "", false, false
	}

	v2 = defaultV2
	syntaxKey := "traefik." + proto + ".routers." + routerName + ".rulesyntax"
	if rawSyntax := strings.TrimSpace(lowerLabels[syntaxKey]); rawSyntax != "" {
		if strings.EqualFold(rawSyntax, "v2") {
			v2 = true
		} else if strings.EqualFold(rawSyntax, "v3") {
			v2 = false
		}
	}

	servicePrefix := "traefik." + proto + ".services."
	definedServices := make(map[string]bool)
	for rawK := range rawLabels {
		trimmedK := strings.TrimSpace(rawK)
		lk := strings.ToLower(trimmedK)
		if !strings.HasPrefix(lk, servicePrefix) {
			continue
		}
		rest := trimmedK[len(servicePrefix):]
		if dot := strings.IndexByte(rest, '.'); dot > 0 {
			definedServices[rest[:dot]] = true
		}
	}

	svcKey := "traefik." + proto + ".routers." + routerName + ".service"
	svcVal := strings.TrimSpace(lowerLabels[svcKey])
	if svcVal == "" {
		// Traefik drops a router with no explicit .service when the container
		// declares multiple services ("too many services").
		return proto, v2, len(definedServices) <= 1
	}
	if at := strings.IndexByte(svcVal, '@'); at >= 0 {
		provider := strings.ToLower(strings.TrimSpace(svcVal[at+1:]))
		if provider != "docker" {
			return "", false, false
		}
		svcVal = strings.TrimSpace(svcVal[:at])
	}
	if svcVal == "" {
		return "", false, false
	}
	if len(definedServices) > 0 {
		return proto, v2, definedServices[svcVal]
	}
	compProj := strings.TrimSpace(composeProject)
	compSvc := strings.TrimSpace(composeService)
	if compProj != "" && compSvc != "" {
		return proto, v2, svcVal == traefikNormalizeName(compSvc+"-"+compProj)
	}
	cleanName := strings.TrimPrefix(strings.TrimSpace(containerName), "/")
	return proto, v2, cleanName != "" && svcVal == traefikNormalizeName(cleanName)
}

func extractTraefikHosts(labels map[string]string, containerName, composeProject, composeService string, defaultV2 bool) []string {
	lowerLabels := make(map[string]string, len(labels))
	for k, v := range labels {
		lk := strings.ToLower(strings.TrimSpace(k))
		lowerLabels[lk] = v
		if lk == "traefik.enable" && strings.EqualFold(strings.TrimSpace(v), "false") {
			return nil
		}
	}
	var hosts []string
	seenHostLower := make(map[string]bool)
	for _, lk := range sortedMapKeys(lowerLabels) {
		v := lowerLabels[lk]
		if !strings.HasPrefix(lk, "traefik.") || !strings.HasSuffix(lk, ".rule") {
			continue
		}
		if len(v) > maxTraefikRuleLen {
			continue
		}
		proto, v2, ok := traefikRouterTargetsContainer(labels, lowerLabels, lk, containerName, composeProject, composeService, defaultV2)
		if !ok {
			continue
		}
		p := &traefikRuleParser{s: v, proto: proto, v2: v2}
		expr := p.parseOr()
		p.skipWS()
		if p.invalid || expr == nil || p.pos != len(p.s) {
			continue
		}
		var candidates []string
		expr.collectPositiveHosts(false, &candidates)
		for _, h := range candidates {
			if h == "" || h == "*" {
				continue
			}
			if expr.matchesHost(h, false) {
				lh := strings.ToLower(h)
				if !seenHostLower[lh] {
					seenHostLower[lh] = true
					hosts = append(hosts, h)
				}
			}
		}
	}
	sort.Strings(hosts)
	return hosts
}

func isCaddyDockerProxyContainer(repo string, d *DockerData) bool {
	if repo == "caddy-docker-proxy" {
		return true
	}
	if repo != "caddy" || d == nil {
		return false
	}
	for _, m := range d.Mounts {
		src := strings.ToLower(strings.TrimSpace(m.Source))
		dst := strings.ToLower(strings.TrimSpace(m.Destination))
		if strings.HasSuffix(src, "/docker.sock") || strings.HasSuffix(dst, "/docker.sock") {
			return true
		}
	}
	return false
}

func isCaddySiteLabel(lk string) bool {
	if lk == "caddy" {
		return true
	}
	if !strings.HasPrefix(lk, "caddy_") || len(lk) <= len("caddy_") {
		return false
	}
	for i := len("caddy_"); i < len(lk); i++ {
		if lk[i] < '0' || lk[i] > '9' {
			return false
		}
	}
	return true
}

var caddyUpstreamsTemplateRegex = regexp.MustCompile(`(?i)\{\{\s*upstreams\b`)

func stripCaddyDirectiveNumbers(seg string) string {
	// Strip optional caddy-docker-proxy numeric ordering prefix (0_directive)
	// and isolation suffix (directive_0).
	i := 0
	for i < len(seg) && seg[i] >= '0' && seg[i] <= '9' {
		i++
	}
	if i > 0 && i < len(seg) && seg[i] == '_' {
		seg = seg[i+1:]
	}
	j := len(seg)
	for j > 0 && seg[j-1] >= '0' && seg[j-1] <= '9' {
		j--
	}
	if j < len(seg) && j > 0 && seg[j-1] == '_' {
		seg = seg[:j-1]
	}
	return seg
}

func isCaddyReverseProxySegment(seg string) bool {
	return stripCaddyDirectiveNumbers(seg) == "reverse_proxy"
}

func isCaddyImportSegment(seg string) bool {
	return stripCaddyDirectiveNumbers(seg) == "import"
}

func caddySiteTargetsContainer(labels map[string]string, sitePrefix string, containerNames []string, containerIPs []string, allowUpstreams bool) bool {
	prefixDot := sitePrefix + "."
	nameSet := make(map[string]bool, len(containerNames))
	for _, name := range containerNames {
		if clean := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(name)), "/"); clean != "" {
			nameSet[clean] = true
		}
	}
	ipSet := make(map[string]bool, len(containerIPs))
	for _, rawIP := range containerIPs {
		s := strings.TrimSpace(rawIP)
		if slash := strings.IndexByte(s, '/'); slash >= 0 {
			s = s[:slash]
		}
		if addr, err := netip.ParseAddr(s); err == nil {
			ipSet[addr.Unmap().String()] = true
		}
	}
	for k, v := range labels {
		lk := strings.ToLower(strings.TrimSpace(k))
		if !strings.HasPrefix(lk, prefixDot) {
			continue
		}
		rest := lk[len(prefixDot):]
		segs := strings.Split(rest, ".")
		if len(segs) == 0 {
			continue
		}
		last := segs[len(segs)-1]
		isRP := isCaddyReverseProxySegment(last) ||
			(len(segs) >= 2 && last == "to" && isCaddyReverseProxySegment(segs[len(segs)-2]))
		if !isRP {
			continue
		}
		if allowUpstreams && caddyUpstreamsTemplateRegex.MatchString(v) {
			return true
		}
		for _, tok := range strings.Fields(v) {
			if tok == "" || strings.HasPrefix(tok, "/") || strings.HasPrefix(tok, "@") || tok == "*" {
				continue
			}
			t := strings.ToLower(strings.TrimSpace(tok))
			for _, scheme := range []string{"https://", "http://", "h2c://"} {
				t = strings.TrimPrefix(t, scheme)
			}
			if idx := strings.IndexByte(t, '/'); idx >= 0 {
				t = t[:idx]
			}
			if strings.HasPrefix(t, "[") {
				if end := strings.IndexByte(t, ']'); end > 1 {
					t = t[1:end]
				}
			} else if idx := strings.LastIndexByte(t, ':'); idx >= 0 {
				t = t[:idx]
			}
			if t == "" {
				continue
			}
			if nameSet[t] {
				return true
			}
			if addr, err := netip.ParseAddr(t); err == nil && ipSet[addr.Unmap().String()] {
				return true
			}
		}
	}
	return false
}

func caddySiteImportsProxySnippet(labels map[string]string, sitePrefix string, proxySnippets map[string]bool) bool {
	if len(proxySnippets) == 0 {
		return false
	}
	prefixDot := sitePrefix + "."
	for k, v := range labels {
		lk := strings.ToLower(strings.TrimSpace(k))
		if !strings.HasPrefix(lk, prefixDot) {
			continue
		}
		segs := strings.Split(lk[len(prefixDot):], ".")
		if len(segs) == 0 || !isCaddyImportSegment(segs[len(segs)-1]) {
			continue
		}
		fields := strings.Fields(v)
		if len(fields) > 0 && proxySnippets[fields[0]] {
			return true
		}
	}
	return false
}

func extractCaddyHosts(labels map[string]string, containerNames []string, containerIPs []string, allowUpstreams bool) []string {
	proxySnippets := make(map[string]bool)
	for k, v := range labels {
		lk := strings.ToLower(strings.TrimSpace(k))
		if !isCaddySiteLabel(lk) {
			continue
		}
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "(") && strings.HasSuffix(trimmed, ")") && len(trimmed) > 2 {
			snippetName := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			if snippetName != "" && caddySiteTargetsContainer(labels, lk, containerNames, containerIPs, allowUpstreams) {
				proxySnippets[snippetName] = true
			}
		}
	}

	var hosts []string
	for k, v := range labels {
		lk := strings.ToLower(strings.TrimSpace(k))
		if !isCaddySiteLabel(lk) {
			continue
		}
		if !caddySiteTargetsContainer(labels, lk, containerNames, containerIPs, allowUpstreams) &&
			!caddySiteImportsProxySnippet(labels, lk, proxySnippets) {
			continue
		}
		for _, token := range strings.FieldsFunc(v, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t'
		}) {
			t := strings.TrimSpace(token)
			if t == "" || strings.HasPrefix(t, "(") || strings.HasSuffix(t, ")") {
				continue
			}
			t = strings.TrimPrefix(t, "https://")
			t = strings.TrimPrefix(t, "http://")
			if idx := strings.IndexByte(t, '/'); idx >= 0 {
				t = t[:idx]
			}
			if strings.HasPrefix(t, "[") {
				end := strings.IndexByte(t, ']')
				if end <= 1 {
					continue
				}
				t = t[1:end]
			} else if idx := strings.IndexByte(t, ':'); idx >= 0 {
				t = t[:idx]
			}
			if t != "" && t != "*" && !strings.Contains(t, "*") {
				hosts = appendUnique(hosts, t)
			}
		}
	}
	sort.Strings(hosts)
	return hosts
}

func labelsMatchSelector(labels, selector map[string]string) bool {
	if len(selector) == 0 {
		return false
	}
	for k, v := range selector {
		val, exists := labels[k]
		if !exists || val != v {
			return false
		}
	}
	return true
}

func extractPortsFromMetadata(meta map[string]any) []int {
	if len(meta) == 0 {
		return nil
	}
	var out []int
	addVal := func(v any) {
		switch n := v.(type) {
		case int:
			if n > 0 {
				out = append(out, n)
			}
		case int64:
			if n > 0 {
				out = append(out, int(n))
			}
		case float64:
			if n > 0 && !math.IsNaN(n) && !math.IsInf(n, 0) && n == math.Trunc(n) {
				out = append(out, int(n))
			}
		}
	}
	if rawPorts, ok := meta["ports"]; ok {
		switch slice := rawPorts.(type) {
		case []int:
			for _, p := range slice {
				addVal(p)
			}
		case []any:
			for _, p := range slice {
				addVal(p)
			}
		}
	}
	if rawPort, ok := meta["port"]; ok {
		addVal(rawPort)
	}
	return mergeUniqueInts(nil, out)
}

func finiteRound1(v float64) (float64, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return math.Round(v*10) / 10, true
}

func sanitizeConfidence(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func addToSetMap(m map[string]map[string]struct{}, key, val string) {
	if val == "" {
		return
	}
	set := m[key]
	if set == nil {
		set = make(map[string]struct{})
		m[key] = set
	}
	set[val] = struct{}{}
}

func soleKey(set map[string]struct{}) string {
	for k := range set {
		return k
	}
	return ""
}

func sortedSetKeys(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedMapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func appendUnique(slice []string, item string) []string {
	item = strings.TrimSpace(item)
	if item == "" {
		return slice
	}
	for _, existing := range slice {
		if existing == item {
			return slice
		}
	}
	return append(slice, item)
}

func appendUniqueSlice(dst, src []string) []string {
	for _, item := range src {
		dst = appendUnique(dst, item)
	}
	return dst
}

func normalizeStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := appendUniqueSlice(nil, in)
	sort.Strings(out)
	return out
}

func mergeUniqueInts(dst, src []int) []int {
	if len(dst) == 0 && len(src) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(dst)+len(src))
	out := make([]int, 0, len(dst)+len(src))
	for _, v := range dst {
		if v > 0 && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	for _, v := range src {
		if v > 0 && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Ints(out)
	return out
}
