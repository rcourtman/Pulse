package unifiedresources

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func strPtr(s string) *string { return &s }
func int64Ptr(v int64) *int64 { return &v }
func boolPtr(v bool) *bool    { return &v }

func buildSampleTopologyResources() []Resource {
	pveHostID := "pve:node:pve1"
	vmID := "pve:qemu:101"
	dockerHostID := "docker:host:apps"
	traefikID := "docker:container:traefik"
	gluetunID := "docker:container:gluetun"
	qbitID := "docker:container:qbittorrent"
	disabledAppID := "docker:container:disabled-traefik"
	appID := "docker:container:webapp"
	dbID := "docker:container:postgres"
	poolID := "pve:storage:tank"
	backupPoolID := "pbs:storage:backups"
	checkID := "availability:router-check"
	gwCheckID := "availability:gw-ping"
	k8sClusterID := "k8s:cluster:home"
	k8sNodeAgentID := "k8s:node:worker-1"
	k8sPodID := "k8s:pod:grafana"
	k8sSvcID := "k8s:service:grafana"
	k8sIngID := "k8s:ingress:grafana"

	return []Resource{
		{
			ID:         pveHostID,
			Type:       ResourceTypeAgent,
			Technology: "proxmox",
			Name:       "pve1.lan",
			Status:     StatusOnline,
			Identity:   ResourceIdentity{Hostnames: []string{"pve1"}, IPAddresses: []string{"192.168.10.10", "192.168.10.11", "127.0.0.1"}},
			Proxmox: &ProxmoxData{
				NodeName:     "pve1",
				ClusterID:    "homelab",
				ClusterName:  "Homelab",
				Accelerators: []string{"NVIDIA RTX 4090 (homelab-secret)"},
			},
			Agent: &AgentData{
				Hostname: "pve1",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", Addresses: []string{"192.168.10.10/24", "192.168.10.11/24"}, SpeedMbps: int64Ptr(10000), LinkUp: boolPtr(true)},
					{Name: "eth1", Addresses: []string{"192.168.10.12/24"}, LinkUp: boolPtr(false)},
					{Name: "docker0", Addresses: []string{"172.17.0.1/16"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.10.1", Interface: "eth0"}},
				DNSServers:      []string{"192.168.10.1"},
			},
			Metrics: &ResourceMetrics{
				CPU:    &MetricValue{Value: 24.6},
				Memory: &MetricValue{Percent: 51.2},
			},
		},
		{
			ID:         vmID,
			Type:       ResourceTypeVM,
			Technology: "proxmox",
			Name:       "media-vm",
			Status:     StatusOnline,
			ParentID:   strPtr(pveHostID),
			Identity:   ResourceIdentity{IPAddresses: []string{"192.168.30.20"}},
			Proxmox: &ProxmoxData{
				ClusterID: "homelab",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 30, Addresses: []string{"192.168.30.20"}},
				},
				Disks: []DiskInfo{
					{Device: "mp0", Mountpoint: "/mnt/media", Filesystem: "nfs", Total: 10_000_000_000, Used: 5_000_000_000},
				},
			},
			Relationships: []ResourceRelationship{
				{
					SourceID:   vmID,
					TargetID:   dbID,
					Type:       RelCommunicatesWith,
					Confidence: 0.9,
					Active:     true,
					Discoverer: "host_socket_table",
					Metadata:   map[string]any{"ports": []int{5432}},
				},
				{
					SourceID:   vmID,
					TargetID:   appID,
					Type:       RelDependsOn,
					Confidence: 0.9,
					Active:     true,
					Discoverer: "custom-secret-probe-pve1",
				},
			},
		},
		{
			ID:       poolID,
			Type:     ResourceTypeStorage,
			Name:     "tank",
			Status:   StatusOnline,
			ParentID: strPtr(pveHostID),
			Proxmox:  &ProxmoxData{ClusterID: "homelab"},
			Storage: &StorageMeta{
				Type:         "zfspool",
				Path:         "/mnt/tank",
				Nodes:        []string{"pve1"},
				TopConsumers: []StorageConsumerMeta{{ResourceID: vmID}},
			},
			Metrics: &ResourceMetrics{
				Disk: &MetricValue{Total: int64Ptr(10_000_000_000), Used: int64Ptr(5_000_000_000)},
			},
		},
		{
			ID:       backupPoolID,
			Type:     ResourceTypeStorage,
			Name:     "pbs-backups",
			Status:   StatusOnline,
			ParentID: strPtr(pveHostID),
			Storage: &StorageMeta{
				Type:         "pbs",
				Content:      "backup",
				TopConsumers: []StorageConsumerMeta{{ResourceID: vmID}},
			},
			Metrics: &ResourceMetrics{
				Disk: &MetricValue{Total: int64Ptr(10_000_000_000), Used: int64Ptr(5_000_000_000)},
			},
		},
		{
			ID:         dockerHostID,
			Type:       ResourceTypeAgent,
			Technology: "docker",
			Name:       "apps-host",
			Status:     StatusOnline,
			Identity:   ResourceIdentity{IPAddresses: []string{"192.168.10.20"}},
			Docker:     &DockerData{Hostname: "apps-host"},
			Agent: &AgentData{
				Hostname: "apps-host",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", Addresses: []string{"192.168.10.20/24"}, SpeedMbps: int64Ptr(2500), LinkUp: boolPtr(true)},
				},
			},
		},
		{
			ID:       "docker:storage:apps-pool",
			Type:     ResourceTypeStorage,
			Name:     "apps-nvme",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Storage:  &StorageMeta{Type: "dir", Path: "/srv/data"},
		},
		{
			ID:       traefikID,
			Type:     ResourceTypeAppContainer,
			Name:     "edge-traefik-proxy",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				ContainerID: "aaa111222333",
				Image:       "traefik:v3.2",
				Networks:    []DockerNetworkMeta{{Name: "proxy"}},
				Ports:       []DockerPortMeta{{PrivatePort: 443, PublicPort: 443, Protocol: "tcp"}},
			},
		},
		{
			ID:       gluetunID,
			Type:     ResourceTypeAppContainer,
			Name:     "gluetun",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				ContainerID: "bbb444555666",
				Image:       "qmcgaw/gluetun:latest",
				Networks:    []DockerNetworkMeta{{Name: "proxy"}},
			},
		},
		{
			ID:       qbitID,
			Type:     ResourceTypeAppContainer,
			Name:     "qbittorrent",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				ContainerID: "ccc777888999",
				Image:       "lscr.io/linuxserver/qbittorrent:latest",
				NetworkMode: "container:bbb444555666",
				Labels:      map[string]string{"traefik.http.routers.qbit.rule": `Host("qbit.example.com")`},
				Mounts: []DockerMountMeta{
					{Type: "bind", Source: "/srv/data/downloads", Destination: "/downloads"},
				},
			},
		},
		{
			ID:       disabledAppID,
			Type:     ResourceTypeAppContainer,
			Name:     "internal-only",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				ContainerID: "fff111222333",
				Image:       "nginx:alpine",
				Networks:    []DockerNetworkMeta{{Name: "proxy"}},
				Labels: map[string]string{
					"traefik.enable":                   "false",
					"traefik.http.routers.hidden.rule": "Host(`hidden.example.com`)",
				},
			},
		},
		{
			ID:       appID,
			Type:     ResourceTypeAppContainer,
			Name:     "webapp",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				ContainerID:    "ddd111222333",
				Image:          "ghcr.io/example/webapp:1.0",
				ComposeProject: "webstack",
				Networks:       []DockerNetworkMeta{{Name: "proxy"}, {Name: "webstack_default"}},
				Labels:         map[string]string{"traefik.http.routers.web.rule": "Host(`app.example.com`)"},
				Mounts: []DockerMountMeta{
					{Type: "volume", Source: "/var/lib/docker/volumes/shared-assets/_data", Destination: "/assets"},
					{Type: "volume", Source: "extra-vol", Destination: "/extra"},
					{Type: "bind", Source: "/srv/data/downloads", Destination: "/downloads"},
					{Type: "bind", Source: "/dev/dri", Destination: "/dev/dri"},
				},
			},
		},
		{
			ID:       dbID,
			Type:     ResourceTypeAppContainer,
			Name:     "postgres",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				ContainerID:    "eee444555666",
				Image:          "postgres:16-alpine",
				ComposeProject: "webstack",
				Networks:       []DockerNetworkMeta{{Name: "webstack_default"}},
				Mounts: []DockerMountMeta{
					{Type: "volume", Source: "shared-assets", Destination: "/assets"},
					{Type: "volume", Source: "extra-vol", Destination: "/extra"},
				},
			},
		},
		{
			ID:       checkID,
			Type:     ResourceTypeNetworkEndpoint,
			Name:     "pve1 ping",
			Status:   StatusOnline,
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.10.10"}},
			Availability: &AvailabilityData{
				LinkedResourceID: pveHostID,
				Protocol:         "icmp",
				Address:          "192.168.10.10",
			},
		},
		// Availability check probing the unmonitored default gateway must NOT hijack gateway ownership.
		{
			ID:       gwCheckID,
			Type:     ResourceTypeNetworkEndpoint,
			Name:     "router ping",
			Status:   StatusOnline,
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.10.1"}},
			Availability: &AvailabilityData{
				Protocol: "icmp",
				Address:  "192.168.10.1",
			},
		},
		{
			ID:         k8sClusterID,
			Type:       ResourceTypeK8sCluster,
			Name:       "home-k8s",
			Status:     StatusOnline,
			Kubernetes: &K8sData{ClusterID: "home-k8s", ClusterName: "home-k8s"},
		},
		// Merged Kubernetes node agent under k8s-cluster must NOT be dropped.
		{
			ID:         k8sNodeAgentID,
			Type:       ResourceTypeAgent,
			Technology: "kubernetes",
			Name:       "worker-1",
			Status:     StatusOnline,
			ParentID:   strPtr(k8sClusterID),
			Kubernetes: &K8sData{ClusterID: "home-k8s", NodeName: "worker-1"},
			Agent:      &AgentData{Hostname: "worker-1"},
		},
		{
			ID:       k8sPodID,
			Type:     ResourceTypePod,
			Name:     "grafana-0",
			Status:   StatusOnline,
			ParentID: strPtr(k8sNodeAgentID),
			Kubernetes: &K8sData{
				ClusterID: "home-k8s",
				Namespace: "monitoring",
				Labels:    map[string]string{"app": "grafana"},
			},
		},
		{
			ID:       k8sSvcID,
			Type:     ResourceTypeK8sService,
			Name:     "grafana",
			Status:   StatusOnline,
			ParentID: strPtr(k8sClusterID),
			Kubernetes: &K8sData{
				ClusterID:    "home-k8s",
				Namespace:    "monitoring",
				SourceName:   "grafana",
				ServiceType:  "LoadBalancer",
				Selector:     map[string]string{"app": "grafana"},
				ServicePorts: []K8sServicePort{{Port: 443, NodePort: 30300, Protocol: "TCP"}, {Port: 53, NodePort: 30053, Protocol: "UDP"}},
			},
		},
		// Live collector Ingress carries Hosts without ServiceName.
		{
			ID:       k8sIngID,
			Type:     ResourceTypeK8sIngress,
			Name:     "grafana-ingress",
			Status:   StatusOnline,
			ParentID: strPtr(k8sClusterID),
			Kubernetes: &K8sData{
				ClusterID: "home-k8s",
				Namespace: "monitoring",
				Hosts:     []string{"grafana.example.com"},
			},
		},
	}
}

func TestBuildTopology_FullProjectionAndRelationships(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	snap, ok := BuildTopology(buildSampleTopologyResources(), TopologyOptions{Now: fixedNow})
	if !ok {
		t.Fatal("expected topology build to succeed")
	}

	findEdge := func(src, dst, typ string) (TopologyEdge, bool) {
		for _, e := range snap.Edges {
			if e.SourceID == src && e.TargetID == dst && e.Type == typ {
				return e, true
			}
		}
		return TopologyEdge{}, false
	}

	checks := []struct {
		name     string
		src, dst string
		typ      string
		evidence string
	}{
		{"parent runs_on", "pve:qemu:101", "pve:node:pve1", "runs_on", TopologyEvidenceConfigured},
		{"passive tcp peer", "pve:qemu:101", "docker:container:postgres", "communicates_with", TopologyEvidenceObserved},
		{"live storage consumer", "pve:qemu:101", "pve:storage:tank", "stores_on", TopologyEvidenceObserved},
		{"pbs backup protected_by", "pve:qemu:101", "pbs:storage:backups", "protected_by", TopologyEvidenceObserved},
		{"canonical pool->guest mounted_to", "pve:storage:tank", "pve:qemu:101", "mounted_to", TopologyEvidenceInferred},
		{"backup pool correlation", "pbs:storage:backups", "pve:storage:tank", "stores_on", TopologyEvidenceInferred},
		{"docker storage path", "docker:container:qbittorrent", "docker:storage:apps-pool", "stores_on", TopologyEvidenceConfigured},
		{"docker network mode via gluetun", "docker:container:qbittorrent", "docker:container:gluetun", "routes_via", TopologyEvidenceConfigured},
		{"traefik double-quoted route through gluetun", "docker:container:qbittorrent", "docker:container:traefik", "exposed_by", TopologyEvidenceConfigured},
		{"traefik backtick route", "docker:container:webapp", "docker:container:traefik", "exposed_by", TopologyEvidenceConfigured},
		{"compose backend dependency", "docker:container:webapp", "docker:container:postgres", "depends_on", TopologyEvidenceInferred},
		{"shared named volume", "docker:container:postgres", "docker:container:webapp", "shares_volume", TopologyEvidenceConfigured},
		{"shared bind mount", "docker:container:qbittorrent", "docker:container:webapp", "shares_mount", TopologyEvidenceConfigured},
		{"availability check link", "availability:router-check", "pve:node:pve1", "checks", TopologyEvidenceConfigured},
		{"unmonitored gateway not hijacked by ping check", "gateway:cluster:homelab:192.168.10.1", "pve:node:pve1", "gateway_of", TopologyEvidenceObserved},
		{"dns via gateway", "gateway:cluster:homelab:192.168.10.1", "pve:node:pve1", "dns_of", TopologyEvidenceObserved},
	}
	for _, tc := range checks {
		e, found := findEdge(tc.src, tc.dst, tc.typ)
		if !found {
			t.Errorf("missing expected edge %s: %s -[%s]-> %s", tc.name, tc.src, tc.typ, tc.dst)
			continue
		}
		if e.EvidenceKind != tc.evidence {
			t.Errorf("edge %s evidenceKind = %q, want %q", tc.name, e.EvidenceKind, tc.evidence)
		}
	}

	// PBS backup datastore must NOT emit stores_on for a VM backed up to it.
	if _, wrong := findEdge("pve:qemu:101", "pbs:storage:backups", "stores_on"); wrong {
		t.Error("PBS backup consumer must emit protected_by, not stores_on")
	}

	// traefik.enable=false must suppress Traefik exposure.
	if _, wrong := findEdge("docker:container:disabled-traefik", "docker:container:traefik", "exposed_by"); wrong {
		t.Error("container with traefik.enable=false must not emit exposed_by")
	}

	// Deterministic compose precedence + merged shared volume details.
	depEdge, _ := findEdge("docker:container:webapp", "docker:container:postgres", "depends_on")
	if depEdge.Source != "docker_compose" {
		t.Errorf("overlapping compose/network edge source = %q, want docker_compose", depEdge.Source)
	}
	volEdge, _ := findEdge("docker:container:postgres", "docker:container:webapp", "shares_volume")
	if volEdge.Detail != "vol:extra-vol, vol:shared-assets" {
		t.Errorf("merged volume detail = %q, want %q", volEdge.Detail, "vol:extra-vol, vol:shared-assets")
	}

	// Merged Kubernetes node agent must be preserved.
	foundK8sNode := false
	foundPodLBPort := false
	for _, n := range snap.Nodes {
		if n.ID == "k8s:node:worker-1" {
			foundK8sNode = true
		}
		if n.ID == "k8s:pod:grafana" {
			// LoadBalancer prefers service port (443, 53/udp) over nodePort (30300).
			joined := strings.Join(n.PublishedPorts, ",")
			if joined == "443,53/udp" {
				foundPodLBPort = true
			} else {
				t.Errorf("k8s pod LoadBalancer ports = %q, want 443,53/udp", joined)
			}
		}
	}
	if !foundK8sNode {
		t.Error("merged Kubernetes node agent k8s:node:worker-1 was dropped")
	}
	if !foundPodLBPort {
		t.Error("expected LoadBalancer ports on grafana pod")
	}

	// Live collector Ingress exposure without ServiceName must appear directly.
	foundLiveIngress := false
	for _, exp := range snap.Exposed {
		if exp.ResourceID == "k8s:ingress:grafana" && exp.Kind == "kubernetes_ingress" && len(exp.Hosts) == 1 && exp.Hosts[0] == "grafana.example.com" {
			foundLiveIngress = true
		}
	}
	if !foundLiveIngress {
		t.Fatalf("expected live kubernetes_ingress exposure on k8s:ingress:grafana, got %+v", snap.Exposed)
	}

	// Network down-link count must not double-count multi-IP host interfaces.
	foundHomelabSubnet := false
	for _, nw := range snap.Networks {
		if nw.ID == "net:cluster:homelab:192.168.10.0/24" {
			foundHomelabSubnet = true
			if nw.LinkDownCount != 1 {
				t.Errorf("net:cluster:homelab:192.168.10.0/24 LinkDownCount = %d, want 1 (distinct member count)", nw.LinkDownCount)
			}
		}
	}
	if !foundHomelabSubnet {
		t.Fatalf("missing expected net:cluster:homelab:192.168.10.0/24 network")
	}
}

func TestBuildTopology_AnonymizeRedactsFilteredProxyAndRehashesEdges(t *testing.T) {
	t.Parallel()
	res := buildSampleTopologyResources()
	rawSnap, ok := BuildTopology(res, TopologyOptions{RelationshipType: "shares_volume"})
	if !ok {
		t.Fatal("expected raw shares_volume build to succeed")
	}
	anonSnap, ok := BuildTopology(res, TopologyOptions{
		RelationshipType: "shares_volume",
		Anonymize:        true,
	})
	if !ok {
		t.Fatal("expected anonymized shares_volume build to succeed")
	}

	rawBytes, _ := json.Marshal(anonSnap)
	body := string(rawBytes)
	for _, secret := range []string{"edge-traefik-proxy", "docker:container:traefik", "app.example.com", "shared-assets", "extra-vol"} {
		if strings.Contains(body, secret) {
			t.Errorf("filtered anonymized export leaked %q: %s", secret, body)
		}
	}

	// Edge IDs must NOT match raw edge IDs across anonymized exports.
	if len(rawSnap.Edges) > 0 && len(anonSnap.Edges) > 0 && rawSnap.Edges[0].ID == anonSnap.Edges[0].ID {
		t.Errorf("anonymized edge ID %q matches raw edge ID", anonSnap.Edges[0].ID)
	}

	// Full anonymized export must redact free-form accelerator strings and custom discoverers.
	fullAnon, _ := BuildTopology(res, TopologyOptions{Anonymize: true})
	fullBytes, _ := json.Marshal(fullAnon)
	fullBody := string(fullBytes)
	for _, secret := range []string{"RTX 4090", "homelab-secret", "custom-secret-probe", "pve1.lan", "192.168.10"} {
		if strings.Contains(fullBody, secret) {
			t.Errorf("full anonymized export leaked %q", secret)
		}
	}

	// SummaryOnly + Anonymize must clear network memberIds and redact proxies.
	sumAnon, _ := BuildTopology(res, TopologyOptions{SummaryOnly: true, Anonymize: true})
	for _, nw := range sumAnon.Networks {
		if len(nw.MemberIDs) != 0 {
			t.Errorf("summaryOnly network still carried memberIds: %+v", nw)
		}
		if nw.MemberCount == 0 {
			t.Errorf("summaryOnly network lost memberCount: %+v", nw)
		}
	}
	sumBytes, _ := json.Marshal(sumAnon)
	if strings.Contains(string(sumBytes), "edge-traefik-proxy") || strings.Contains(string(sumBytes), "docker:container:traefik") || strings.Contains(string(sumBytes), "pve1") {
		t.Errorf("summaryOnly+anonymize leaked raw names: %s", string(sumBytes))
	}
}

func TestBuildTopology_CombinedFiltersLimitAndNonFiniteFloats(t *testing.T) {
	t.Parallel()
	res := buildSampleTopologyResources()

	// Strict intersection: focusing on Proxmox VM with platform=docker excludes the VM.
	snap, ok := BuildTopology(res, TopologyOptions{ResourceID: "pve:qemu:101", Platform: "docker"})
	if !ok {
		t.Fatal("expected focus on existing resource to succeed")
	}
	for _, n := range snap.Nodes {
		if n.Platform != "docker" {
			t.Errorf("node %s has platform %q despite platform=docker filter", n.ID, n.Platform)
		}
	}

	// Limit truncation bounds nodes and sets Truncated=true.
	limSnap, ok := BuildTopology(res, TopologyOptions{Limit: 3})
	if !ok {
		t.Fatal("expected limited topology to succeed")
	}
	if !limSnap.Summary.Truncated || limSnap.Summary.NodeCount != 3 || limSnap.Summary.TotalNodeCount <= 3 {
		t.Fatalf("expected truncated summary with 3 nodes, got %+v", limSnap.Summary)
	}

	// labelsMatchSelector must require key presence when selector value is empty.
	if labelsMatchSelector(map[string]string{"other": "x"}, map[string]string{"missing": ""}) {
		t.Error("labelsMatchSelector must not match missing key for empty selector value")
	}

	// Non-finite floats must not break JSON serialization.
	nanRes := []Resource{{
		ID:     "agent:nan",
		Type:   ResourceTypeAgent,
		Name:   "nan-host",
		Status: StatusOnline,
		Metrics: &ResourceMetrics{
			CPU:    &MetricValue{Value: math.NaN()},
			Memory: &MetricValue{Percent: math.Inf(1)},
		},
		Relationships: []ResourceRelationship{{
			SourceID:   "agent:nan",
			TargetID:   "agent:peer",
			Type:       RelCommunicatesWith,
			Active:     true,
			Confidence: math.NaN(),
		}},
	}, {
		ID:     "agent:peer",
		Type:   ResourceTypeAgent,
		Name:   "peer-host",
		Status: StatusOnline,
	}}
	nanSnap, ok := BuildTopology(nanRes, TopologyOptions{})
	if !ok {
		t.Fatal("expected build with NaN metrics to succeed")
	}
	if _, err := json.Marshal(nanSnap); err != nil {
		t.Fatalf("marshal snapshot with NaN/Inf inputs failed: %v", err)
	}
}

func TestBuildTopology_AstraV2Regressions(t *testing.T) {
	t.Parallel()
	hostID := "pve:node:node1"
	vmID := "z:pve:qemu:999"
	mixedPoolID := "pve:storage:mixed-local"
	pbsPoolID := "pbs:storage:offsite"
	chkA := "availability:chk-a"
	chkB := "availability:chk-b"
	weirdID := "custom:node:weird"

	resources := []Resource{
		{
			ID:         hostID,
			Type:       ResourceTypeAgent,
			Technology: "proxmox",
			Name:       "node1",
			Status:     StatusOnline,
			Proxmox:    &ProxmoxData{NodeName: "node1", ClusterID: "cls-1", Instance: "pve-inst-1"},
			Agent: &AgentData{
				Hostname: "node1",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", Addresses: []string{"10.1.0.10/24"}, SpeedMbps: int64Ptr(10000), LinkUp: boolPtr(true)},
					{Name: "eth1", Addresses: []string{"10.2.0.10/24"}, SpeedMbps: int64Ptr(1000), LinkUp: boolPtr(false)},
				},
			},
		},
		{
			ID:         vmID,
			Type:       ResourceTypeVM,
			Technology: "proxmox",
			Name:       "z-vm",
			Status:     StatusOnline,
			ParentID:   strPtr(hostID),
		},
		// Mixed-use Proxmox pool (images + backup) MUST emit stores_on, NOT protected_by.
		// Carries Instance only (no ClusterID) and must still resolve node1.
		{
			ID:      mixedPoolID,
			Type:    ResourceTypeStorage,
			Name:    "mixed-local",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{Instance: "pve-inst-1"},
			Storage: &StorageMeta{
				Type:         "zfspool",
				Content:      "images,backup",
				Nodes:        []string{"node1"},
				TopConsumers: []StorageConsumerMeta{{ResourceID: vmID}},
			},
		},
		// PBS datastore MUST emit protected_by.
		{
			ID:     pbsPoolID,
			Type:   ResourceTypeStorage,
			Name:   "offsite",
			Status: StatusOnline,
			Storage: &StorageMeta{
				Type:         "pbs",
				Content:      "backup",
				TopConsumers: []StorageConsumerMeta{{ResourceID: vmID}},
			},
		},
		// Check-to-check link must be ignored.
		{
			ID:           chkA,
			Type:         ResourceTypeNetworkEndpoint,
			Name:         "chk-a",
			Status:       StatusOnline,
			Availability: &AvailabilityData{LinkedResourceID: chkB, Protocol: "icmp"},
		},
		{
			ID:           chkB,
			Type:         ResourceTypeNetworkEndpoint,
			Name:         "chk-b",
			Status:       StatusOnline,
			Availability: &AvailabilityData{Protocol: "icmp"},
			Relationships: []ResourceRelationship{
				{
					SourceID:   chkB,
					TargetID:   hostID,
					Type:       RelChecks,
					Active:     true,
					Confidence: 1.0,
					Discoverer: "availability_attachment",
					Metadata:   map[string]any{"correlationRule": "ip_match"},
				},
			},
		},
		// Free-form technology + custom port protocol for anonymization allowlist test.
		{
			ID:         weirdID,
			Type:       ResourceTypeAppContainer,
			Technology: "secret-internal-platform",
			Name:       "weird-svc",
			Status:     StatusOnline,
			Docker: &DockerData{
				Ports: []DockerPortMeta{{PrivatePort: 8080, PublicPort: 8080, Protocol: "secret-proto"}},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{})
	if !ok {
		t.Fatal("expected build to succeed")
	}

	findEdge := func(src, dst, typ string) (TopologyEdge, bool) {
		for _, e := range snap.Edges {
			if e.SourceID == src && e.TargetID == dst && e.Type == typ {
				return e, true
			}
		}
		return TopologyEdge{}, false
	}

	if _, ok := findEdge(vmID, mixedPoolID, "stores_on"); !ok {
		t.Error("mixed Proxmox images+backup pool must emit stores_on")
	}
	if _, wrong := findEdge(vmID, mixedPoolID, "protected_by"); wrong {
		t.Error("mixed Proxmox images+backup pool must NOT emit protected_by")
	}
	if _, ok := findEdge(vmID, pbsPoolID, "protected_by"); !ok {
		t.Error("PBS datastore must emit protected_by")
	}
	if _, ok := findEdge(mixedPoolID, hostID, "mounted_to"); !ok {
		t.Error("Instance-scoped storage.Nodes failed to resolve ClusterID+Instance host")
	}
	if _, wrong := findEdge(chkA, chkB, "checks"); wrong {
		t.Error("check-to-check link must be suppressed")
	}
	if e, ok := findEdge(chkB, hostID, "checks"); !ok || e.EvidenceKind != TopologyEvidenceInferred {
		t.Errorf("automatic IP correlation check edge = %+v (ok=%v), want inferred", e, ok)
	}

	// Per-network interface speed/down isolation: 10.1.0.0/24 is 10G/0-down, 10.2.0.0/24 is 1G/1-down.
	for _, nw := range snap.Networks {
		switch nw.CIDR {
		case "10.1.0.0/24":
			if nw.LinkSpeedMbps != 10000 || nw.LinkDownCount != 0 {
				t.Errorf("10.1.0.0/24 health = (%d, %d), want (10000, 0)", nw.LinkSpeedMbps, nw.LinkDownCount)
			}
		case "10.2.0.0/24":
			if nw.LinkSpeedMbps != 1000 || nw.LinkDownCount != 1 {
				t.Errorf("10.2.0.0/24 health = (%d, %d), want (1000, 1)", nw.LinkSpeedMbps, nw.LinkDownCount)
			}
		}
	}

	// Focus resource preserved even under limit=1 when lexically last.
	limSnap, ok := BuildTopology(resources, TopologyOptions{ResourceID: vmID, Limit: 1})
	if !ok {
		t.Fatal("expected limited focus build to succeed")
	}
	if len(limSnap.Nodes) != 1 || limSnap.Nodes[0].ID != vmID {
		t.Fatalf("limit=1 focus lost focus node %s: got %+v", vmID, limSnap.Nodes)
	}

	// Anonymization scrubs free-form platform/technology/port-protocol and uses sequential edge IDs.
	anonSnap, ok := BuildTopology(resources, TopologyOptions{Anonymize: true})
	if !ok {
		t.Fatal("expected anonymized build to succeed")
	}
	rawJSON, _ := json.Marshal(anonSnap)
	body := string(rawJSON)
	for _, secret := range []string{"secret-internal-platform", "secret-proto"} {
		if strings.Contains(body, secret) {
			t.Errorf("anonymized topology leaked %q: %s", secret, body)
		}
	}
	for i, e := range anonSnap.Edges {
		if !strings.HasPrefix(e.ID, "edge-") {
			t.Errorf("edge[%d].ID = %q, want sequential edge-N alias", i, e.ID)
		}
	}
}

func TestBuildTopology_AstraV3Regressions(t *testing.T) {
	t.Parallel()
	hostID := "pve:node:dual-down"
	vmWithCopiedCheckID := "pve:qemu:500"
	chkA := "availability:chk-1"
	chkB := "availability:chk-2"

	resources := []Resource{
		{
			ID:     hostID,
			Type:   ResourceTypeAgent,
			Name:   "dual-down",
			Status: StatusOnline,
			Proxmox: &ProxmoxData{
				NodeName:  "dual-down",
				ClusterID: "lab-v3",
			},
			Agent: &AgentData{
				Hostname: "dual-down",
				NetworkInterfaces: []NetworkInterface{
					// Two distinct down interfaces on 10.50.0.0/24 (one with two IPs) => linkDownCount must be 2.
					{Name: "eth1", Addresses: []string{"10.50.0.10/24", "10.50.0.11/24"}, LinkUp: boolPtr(false)},
					{Name: "eth2", Addresses: []string{"10.50.0.12/24"}, LinkUp: boolPtr(false)},
				},
				DefaultGateways: []NetworkGateway{{Address: "10.50.0.1", Interface: "eth1"}},
			},
		},
		// VM carries copied Availability facet pointing at 10.50.0.1: must NOT claim gateway ownership.
		{
			ID:           vmWithCopiedCheckID,
			Type:         ResourceTypeVM,
			Name:         "app-vm",
			Status:       StatusOnline,
			ParentID:     strPtr(hostID),
			Availability: &AvailabilityData{Address: "10.50.0.1", Protocol: "icmp"},
		},
		// Stored RelChecks between two check nodes must be ignored.
		{
			ID:     chkA,
			Type:   ResourceTypeNetworkEndpoint,
			Name:   "chk-1",
			Status: StatusOnline,
			Relationships: []ResourceRelationship{
				{SourceID: chkA, TargetID: chkB, Type: RelChecks, Active: true, Confidence: 1.0, Discoverer: "availability_attachment"},
			},
		},
		{
			ID:     chkB,
			Type:   ResourceTypeNetworkEndpoint,
			Name:   "chk-2",
			Status: StatusOnline,
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{})
	if !ok {
		t.Fatal("expected build to succeed")
	}

	// Distinct down interfaces on 10.50.0.0/24 must be 2 (eth1 + eth2), not 1 or 3.
	foundNet := false
	for _, nw := range snap.Networks {
		if nw.CIDR == "10.50.0.0/24" {
			foundNet = true
			if nw.LinkDownCount != 2 {
				t.Errorf("10.50.0.0/24 LinkDownCount = %d, want 2 (eth1 and eth2)", nw.LinkDownCount)
			}
		}
	}
	if !foundNet {
		t.Fatal("missing 10.50.0.0/24 network")
	}

	// VM must NOT become gateway_of dual-down; unmonitored gateway:10.50.0.1 must own it.
	for _, e := range snap.Edges {
		if e.Type == "gateway_of" && e.SourceID == vmWithCopiedCheckID {
			t.Errorf("VM with copied Availability.Address hijacked gateway_of: %+v", e)
		}
		if e.Type == string(RelChecks) && e.SourceID == chkA && e.TargetID == chkB {
			t.Errorf("stored check-to-check RelChecks edge leaked: %+v", e)
		}
	}
}

func TestBuildTopology_AstraV4Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)

	// Two-site overlapping RFC1918 fixture + unscoped hosts + registry-resolved availability check
	// + K8s ClusterIP/NodePort/Ingress join.
	resources := []Resource{
		// Site A: monitored router at 192.168.1.1 + host in cluster:site-a.
		{
			ID:       "pve:node:site-a-router",
			Type:     ResourceTypeAgent,
			Name:     "site-a-router",
			Status:   StatusOnline,
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.1.1"}},
			Proxmox:  &ProxmoxData{NodeName: "site-a-router", ClusterID: "site-a"},
		},
		{
			ID:       "pve:node:site-a-host",
			Type:     ResourceTypeAgent,
			Name:     "site-a-host",
			Status:   StatusOnline,
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.1.10"}},
			Proxmox:  &ProxmoxData{NodeName: "site-a-host", ClusterID: "site-a"},
			Agent: &AgentData{
				Hostname:        "site-a-host",
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "eth0"}},
				DNSServers:      []string{"192.168.1.1"},
			},
		},
		// Site B: NO monitored router, same 192.168.1.1 gateway in cluster:site-b.
		{
			ID:       "pve:node:site-b-host",
			Type:     ResourceTypeAgent,
			Name:     "site-b-host",
			Status:   StatusOnline,
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.1.20"}},
			Proxmox:  &ProxmoxData{NodeName: "site-b-host", ClusterID: "site-b"},
			Agent: &AgentData{
				Hostname:        "site-b-host",
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "eth0"}},
				DNSServers:      []string{"192.168.1.1"},
			},
		},
		// Unscoped standalone hosts with overlapping 192.168.1.1 gateway: must preserve
		// reported gateway/DNS without linking to site-a-router or collapsing into one shared gateway.
		{
			ID:       "agent:standalone-c",
			Type:     ResourceTypeAgent,
			Name:     "standalone-c",
			Status:   StatusOnline,
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.1.30"}},
			Agent: &AgentData{
				Hostname:        "standalone-c",
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "eth0"}},
				DNSServers:      []string{"192.168.1.53"},
			},
		},
		{
			ID:       "agent:standalone-d",
			Type:     ResourceTypeAgent,
			Name:     "standalone-d",
			Status:   StatusOnline,
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.1.40"}},
			Agent: &AgentData{
				Hostname:        "standalone-d",
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "eth0"}},
			},
		},
		// Held member + primary target + availability check whose raw LinkedResourceID
		// points to the held member while the registry-resolved RelChecks points to primary.
		{
			ID:     "pve:vm:held-member",
			Type:   ResourceTypeVM,
			Name:   "held-member",
			Status: StatusOnline,
		},
		{
			ID:     "pve:vm:canonical-primary",
			Type:   ResourceTypeVM,
			Name:   "canonical-primary",
			Status: StatusOnline,
		},
		{
			ID:     "availability:explicit-check",
			Type:   ResourceTypeNetworkEndpoint,
			Name:   "explicit-check",
			Status: StatusOnline,
			Availability: &AvailabilityData{
				Address:          "10.0.0.5",
				Protocol:         "https",
				Port:             443,
				LinkedResourceID: "pve:vm:held-member",
			},
			Relationships: []ResourceRelationship{
				{
					SourceID:   "availability:explicit-check",
					TargetID:   "pve:vm:canonical-primary",
					Type:       RelChecks,
					Active:     true,
					Confidence: 1.0,
					Discoverer: "availability_attachment",
					Metadata: map[string]any{
						"protocol":        "https",
						"correlationRule": "explicit_resource_link",
					},
				},
			},
		},
		{
			ID:     "availability:inferred-check",
			Type:   ResourceTypeNetworkEndpoint,
			Name:   "inferred-check",
			Status: StatusOnline,
			Availability: &AvailabilityData{
				Address:  "10.0.0.5",
				Protocol: "tcp",
				Port:     80,
			},
			Relationships: []ResourceRelationship{
				{
					SourceID:   "availability:inferred-check",
					TargetID:   "pve:vm:canonical-primary",
					Type:       RelChecks,
					Active:     true,
					Confidence: 0.95,
					Discoverer: "availability_attachment",
					Metadata: map[string]any{
						"protocol":        "tcp",
						"correlationRule": "normalized_ip",
					},
				},
			},
		},
		// K8s Ingress + Service + NodePort + unreferenced ClusterIP verification.
		{
			ID:     "k8s:pod:web-1",
			Type:   ResourceTypePod,
			Name:   "web-1",
			Status: StatusOnline,
			Kubernetes: &K8sData{
				ClusterID: "k8s-a",
				Namespace: "prod",
				Labels:    map[string]string{"app": "web"},
			},
		},
		{
			ID:     "k8s:svc:web-clusterip",
			Type:   ResourceTypeK8sService,
			Name:   "web-clusterip",
			Status: StatusOnline,
			Kubernetes: &K8sData{
				ClusterID:   "k8s-a",
				Namespace:   "prod",
				SourceName:  "web-clusterip",
				ServiceType: "ClusterIP",
				Selector:    map[string]string{"app": "web"},
			},
		},
		{
			ID:     "k8s:svc:web-lb",
			Type:   ResourceTypeK8sService,
			Name:   "web-lb",
			Status: StatusOnline,
			Kubernetes: &K8sData{
				ClusterID:    "k8s-a",
				Namespace:    "prod",
				SourceName:   "web-lb",
				ServiceType:  "LoadBalancer",
				Selector:     map[string]string{"app": "web"},
				ServicePorts: []K8sServicePort{{Port: 8443, Protocol: "TCP"}},
			},
		},
		{
			ID:     "k8s:ing:web",
			Type:   ResourceTypeK8sIngress,
			Name:   "web-ing",
			Status: StatusOnline,
			Kubernetes: &K8sData{
				ClusterID:   "k8s-a",
				Namespace:   "prod",
				ServiceName: "web-lb",
				Hosts:       []string{"web.example.com"},
			},
		},
	}

	snap, found := BuildTopology(resources, TopologyOptions{Now: now})
	if !found {
		t.Fatal("expected topology")
	}

	nodeByID := make(map[string]TopologyNode, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nodeByID[n.ID] = n
	}

	hasEdge := func(src, dst, typ string) (TopologyEdge, bool) {
		for _, e := range snap.Edges {
			if e.SourceID == src && e.TargetID == dst && e.Type == typ {
				return e, true
			}
		}
		return TopologyEdge{}, false
	}

	// Site A resolves to its own monitored router.
	if _, ok := hasEdge("pve:node:site-a-router", "pve:node:site-a-host", "gateway_of"); !ok {
		t.Error("expected site-a-host gateway_of from site-a-router")
	}
	if _, ok := hasEdge("pve:node:site-a-router", "pve:node:site-a-host", "dns_of"); !ok {
		t.Error("expected site-a-host dns_of from site-a-router")
	}
	// Site B MUST NOT link to Site A's router; gets its own scoped synthetic gateway.
	if _, wrong := hasEdge("pve:node:site-a-router", "pve:node:site-b-host", "gateway_of"); wrong {
		t.Error("site-b-host falsely linked to site-a-router across sites")
	}
	if _, ok := hasEdge("gateway:cluster:site-b:192.168.1.1", "pve:node:site-b-host", "gateway_of"); !ok {
		t.Error("expected site-b-host to use scoped synthetic gateway:cluster:site-b:192.168.1.1")
	}
	// Unscoped standalone hosts preserve DefaultGateway & DNSServers without sharing a gateway edge.
	if nodeByID["agent:standalone-c"].DefaultGateway != "192.168.1.1" {
		t.Errorf("standalone-c DefaultGateway = %q, want 192.168.1.1", nodeByID["agent:standalone-c"].DefaultGateway)
	}
	if len(nodeByID["agent:standalone-c"].DNSServers) != 1 || nodeByID["agent:standalone-c"].DNSServers[0] != "192.168.1.53" {
		t.Errorf("standalone-c DNSServers = %v, want [192.168.1.53]", nodeByID["agent:standalone-c"].DNSServers)
	}
	for _, e := range snap.Edges {
		if (e.Type == "gateway_of" || e.Type == "dns_of") && (e.TargetID == "agent:standalone-c" || e.TargetID == "agent:standalone-d") {
			t.Errorf("unscoped standalone host must not assert shared gateway/DNS edge: %+v", e)
		}
	}

	// Availability check: ONLY resolved primary edge exists, with configured provenance.
	if e, ok := hasEdge("availability:explicit-check", "pve:vm:canonical-primary", string(RelChecks)); !ok {
		t.Error("missing resolved availability check edge to canonical-primary")
	} else if e.EvidenceKind != TopologyEvidenceConfigured {
		t.Errorf("explicit check EvidenceKind = %q, want configured", e.EvidenceKind)
	}
	if _, wrong := hasEdge("availability:explicit-check", "pve:vm:held-member", string(RelChecks)); wrong {
		t.Error("raw LinkedResourceID emitted contradicting checks edge to held-member")
	}
	if e, ok := hasEdge("availability:inferred-check", "pve:vm:canonical-primary", string(RelChecks)); !ok {
		t.Error("missing inferred availability check edge")
	} else if e.EvidenceKind != TopologyEvidenceInferred {
		t.Errorf("inferred check EvidenceKind = %q, want inferred", e.EvidenceKind)
	}

	// K8s LoadBalancer port + Ingress exposure still populated cleanly.
	podNode := nodeByID["k8s:pod:web-1"]
	if len(podNode.PublishedPorts) != 1 || podNode.PublishedPorts[0] != "8443" {
		t.Errorf("k8s pod PublishedPorts = %v, want [8443]", podNode.PublishedPorts)
	}
	if len(podNode.ExposedHosts) != 1 || podNode.ExposedHosts[0] != "web.example.com" {
		t.Errorf("k8s pod ExposedHosts = %v, want [web.example.com]", podNode.ExposedHosts)
	}

	// Anonymization scrubs DefaultGateway and DNSServers completely.
	anon, ok := BuildTopology(resources, TopologyOptions{Now: now, Anonymize: true})
	if !ok {
		t.Fatal("expected anonymized topology")
	}
	for _, n := range anon.Nodes {
		if n.DefaultGateway != "" || len(n.DNSServers) > 0 {
			t.Errorf("anonymized node %s leaked DefaultGateway=%q DNSServers=%v", n.ID, n.DefaultGateway, n.DNSServers)
		}
	}
}

func TestBuildTopology_AstraV5Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 20, 30, 0, 0, time.UTC)
	parentA := "pve:node:site-a-host"
	parentB := "pve:node:site-b-host"

	resources := []Resource{
		// Two clusters that share the same display ClusterName ("Homelab") but have
		// distinct persistent ClusterIDs, plus overlapping /16 vs /24 subnets.
		{
			ID:       "pve:node:site-a-router",
			Type:     ResourceTypeAgent,
			Name:     "site-a-router",
			Status:   StatusOnline,
			Identity: ResourceIdentity{IPAddresses: []string{"10.10.0.1"}, ClusterName: "Homelab"},
			Proxmox:  &ProxmoxData{NodeName: "site-a-router", ClusterID: "uuid-site-a"},
		},
		{
			ID:       parentA,
			Type:     ResourceTypeAgent,
			Name:     "site-a-host",
			Status:   StatusOnline,
			Identity: ResourceIdentity{ClusterName: "Homelab"},
			Proxmox:  &ProxmoxData{NodeName: "site-a-host", ClusterID: "uuid-site-a"},
			Agent: &AgentData{
				Hostname: "site-a-host",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", Addresses: []string{"10.10.1.5/16"}},
				},
			},
		},
		// Child VM on site-b carries display ClusterName "Homelab" but inherits
		// persistent ClusterID "uuid-site-b" from parentB.
		{
			ID:       parentB,
			Type:     ResourceTypeAgent,
			Name:     "site-b-host",
			Status:   StatusOnline,
			Identity: ResourceIdentity{ClusterName: "Homelab"},
			Proxmox:  &ProxmoxData{NodeName: "site-b-host", ClusterID: "uuid-site-b"},
			Agent: &AgentData{
				Hostname: "site-b-host",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", Addresses: []string{"10.10.1.20/24"}},
				},
			},
		},
		{
			ID:       "pve:vm:site-b-child",
			Type:     ResourceTypeVM,
			Name:     "site-b-child",
			Status:   StatusOnline,
			ParentID: strPtr(parentB),
			Identity: ResourceIdentity{IPAddresses: []string{"10.10.1.21"}, ClusterName: "Homelab"},
			Agent: &AgentData{
				Hostname:        "site-b-child",
				DefaultGateways: []NetworkGateway{{Address: "10.10.0.1", Interface: "eth0"}},
			},
		},
		// Dual-stack / IPv6 + loopback stub DNS host: reported values must survive on node.
		{
			ID:     "agent:ipv6-stub-host",
			Type:   ResourceTypeAgent,
			Name:   "ipv6-stub-host",
			Status: StatusOnline,
			Agent: &AgentData{
				Hostname:        "ipv6-stub-host",
				DefaultGateways: []NetworkGateway{{Address: "fe80::1", Interface: "eth0"}},
				DNSServers:      []string{"127.0.0.53", "2001:4860:4860::8888", "::1"},
			},
		},
		// Two sites with identical 192.168.50.0/24 CIDR must stay in distinct networks.
		{
			ID:      "pve:node:dup-a",
			Type:    ResourceTypeAgent,
			Name:    "dup-a",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "dup-a", ClusterID: "uuid-site-a"},
			Agent: &AgentData{
				Hostname:          "dup-a",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"192.168.50.10/24"}}},
			},
		},
		{
			ID:      "pve:node:dup-b",
			Type:    ResourceTypeAgent,
			Name:    "dup-b",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "dup-b", ClusterID: "uuid-site-b"},
			Agent: &AgentData{
				Hostname:          "dup-b",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"192.168.50.20/24"}}},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	nodeByID := make(map[string]TopologyNode, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nodeByID[n.ID] = n
	}
	netByID := make(map[string]TopologyNetwork, len(snap.Networks))
	for _, nw := range snap.Networks {
		netByID[nw.ID] = nw
	}

	// 1. site-b-child must NOT link to site-a-router despite matching display ClusterName "Homelab".
	for _, e := range snap.Edges {
		if e.Type == "gateway_of" && e.SourceID == "pve:node:site-a-router" && e.TargetID == "pve:vm:site-b-child" {
			t.Fatalf("site-b-child falsely linked to site-a-router via display ClusterName: %+v", e)
		}
	}

	// 2. IPv6 gateway and loopback/IPv6 DNS resolvers are preserved on TopologyNode.
	v6Node := nodeByID["agent:ipv6-stub-host"]
	if v6Node.DefaultGateway != "fe80::1" {
		t.Errorf("ipv6-stub-host DefaultGateway = %q, want fe80::1", v6Node.DefaultGateway)
	}
	if len(v6Node.DNSServers) != 3 || v6Node.DNSServers[0] != "127.0.0.53" || v6Node.DNSServers[1] != "2001:4860:4860::8888" || v6Node.DNSServers[2] != "::1" {
		t.Errorf("ipv6-stub-host DNSServers = %v, want [127.0.0.53 2001:4860:4860::8888 ::1]", v6Node.DNSServers)
	}

	// 3. site-a-host keeps its own reported /16 subnet (NOT hijacked by site-b's /24).
	siteAHostNets := nodeByID[parentA].Networks
	if len(siteAHostNets) != 1 || netByID[siteAHostNets[0]].CIDR != "10.10.0.0/16" {
		t.Errorf("site-a-host placed in networks %v (first CIDR=%q), want 10.10.0.0/16", siteAHostNets, netByID[siteAHostNets[0]].CIDR)
	}
	// 4. Identical 192.168.50.0/24 across site-a and site-b stay separate networks.
	dupANets := nodeByID["pve:node:dup-a"].Networks
	dupBNets := nodeByID["pve:node:dup-b"].Networks
	if len(dupANets) != 1 || len(dupBNets) != 1 || dupANets[0] == dupBNets[0] {
		t.Errorf("identical CIDRs across two sites collapsed: dup-a=%v dup-b=%v", dupANets, dupBNets)
	}

	// 5. Anonymization clears IPv6 gateway and loopback/IPv6 DNS resolvers.
	anon, ok := BuildTopology(resources, TopologyOptions{Now: now, Anonymize: true})
	if !ok {
		t.Fatal("expected anonymized topology")
	}
	for _, n := range anon.Nodes {
		if n.DefaultGateway != "" || len(n.DNSServers) > 0 {
			t.Errorf("anonymized node %s leaked DefaultGateway=%q DNSServers=%v", n.ID, n.DefaultGateway, n.DNSServers)
		}
	}
}

func TestBuildTopology_AstraV6Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 20, 45, 0, 0, time.UTC)
	parentA := "pve:node:pve-site-a"
	parentB := "pve:node:pve-site-b"

	resources := []Resource{
		// Two Proxmox hosts in distinct persistent clusters whose guest VMs omit
		// ClusterID on the guest itself and both attach to vmbr0 VLAN 20.
		{
			ID:      parentA,
			Type:    ResourceTypeAgent,
			Name:    "pve-site-a",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-site-a", ClusterID: "cluster-alpha"},
		},
		{
			ID:      parentB,
			Type:    ResourceTypeAgent,
			Name:    "pve-site-b",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-site-b", ClusterID: "cluster-beta"},
		},
		{
			ID:       "pve:vm:guest-a",
			Type:     ResourceTypeVM,
			Name:     "guest-a",
			Status:   StatusOnline,
			ParentID: strPtr(parentA),
			Proxmox: &ProxmoxData{
				// Deliberately omits ClusterID on guest; must inherit parentA's cluster-alpha.
				// Also has an unbridged second NIC reporting a /24 CIDR AND a /32 host prefix.
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 20, Addresses: []string{"10.20.0.10/24"}},
					{Name: "net1", Addresses: []string{"10.90.0.10/24"}},
					{Name: "eth2", Addresses: []string{"10.200.1.5/32"}},
				},
			},
		},
		{
			ID:       "pve:vm:guest-b",
			Type:     ResourceTypeVM,
			Name:     "guest-b",
			Status:   StatusOnline,
			ParentID: strPtr(parentB),
			Proxmox: &ProxmoxData{
				// Deliberately omits ClusterID on guest; must inherit parentB's cluster-beta.
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 20, Addresses: []string{"10.20.0.11/24"}},
				},
			},
		},
		// Two standalone agents without site scope: host-1's /16 must NOT hijack host-2's bare IP.
		{
			ID:     "agent:unscoped-1",
			Type:   ResourceTypeAgent,
			Name:   "unscoped-1",
			Status: StatusOnline,
			Agent: &AgentData{
				Hostname:          "unscoped-1",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"10.40.1.5/16"}}},
			},
		},
		{
			ID:       "agent:unscoped-2",
			Type:     ResourceTypeAgent,
			Name:     "unscoped-2",
			Status:   StatusOnline,
			Identity: ResourceIdentity{IPAddresses: []string{"10.40.2.9"}},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}
	nodeByID := make(map[string]TopologyNode, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nodeByID[n.ID] = n
	}
	netByID := make(map[string]TopologyNetwork, len(snap.Networks))
	for _, nw := range snap.Networks {
		netByID[nw.ID] = nw
	}

	// 1. guest-a and guest-b must be placed in distinct cluster-scoped bridges.
	var bridgeA, bridgeB string
	for _, nid := range nodeByID["pve:vm:guest-a"].Networks {
		if netByID[nid].Kind == "bridge" {
			bridgeA = nid
		}
	}
	for _, nid := range nodeByID["pve:vm:guest-b"].Networks {
		if netByID[nid].Kind == "bridge" {
			bridgeB = nid
		}
	}
	if bridgeA == "" || bridgeB == "" || bridgeA == bridgeB {
		t.Fatalf("expected distinct inherited bridge IDs for guest-a (%q) and guest-b (%q)", bridgeA, bridgeB)
	}

	// 2. guest-a must keep its unbridged 10.90.0.0/24 NIC AND its explicit 10.200.1.5/32 host prefix.
	cidrsA := make(map[string]bool)
	for _, nid := range nodeByID["pve:vm:guest-a"].Networks {
		if netByID[nid].CIDR != "" {
			cidrsA[netByID[nid].CIDR] = true
		}
	}
	if !cidrsA["10.90.0.0/24"] {
		t.Errorf("guest-a unbridged second NIC 10.90.0.0/24 was suppressed; got networks=%v cidrs=%v", nodeByID["pve:vm:guest-a"].Networks, cidrsA)
	}
	if !cidrsA["10.200.1.5/32"] {
		t.Errorf("guest-a explicit /32 host prefix 10.200.1.5/32 was discarded or replaced; got networks=%v cidrs=%v", nodeByID["pve:vm:guest-a"].Networks, cidrsA)
	}

	// 3. unscoped-1's /16 must NOT place unscoped-2's bare IP into 10.40.0.0/16.
	u2Nets := nodeByID["agent:unscoped-2"].Networks
	if len(u2Nets) != 1 || netByID[u2Nets[0]].CIDR != "10.40.2.0/24" || netByID[u2Nets[0]].Kind != "range" {
		t.Errorf("unscoped-2 was placed into %v (%+v), want range 10.40.2.0/24", u2Nets, netByID[u2Nets[0]])
	}
}

func TestBuildTopology_AstraV7Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 20, 50, 0, 0, time.UTC)
	esxiVC1 := "vmware:host:esxi-1"
	esxiVC2 := "vmware:host:esxi-2"
	pveHost := "pve:node:pve-br"

	resources := []Resource{
		// 1. VMware port group: direct ConnectionID ("vc1") and parent-inherited
		// ConnectionID ("vc1") must resolve to the SAME port group ID, while
		// a guest on "vc2" stays separate.
		{
			ID:     esxiVC1,
			Type:   ResourceTypeAgent,
			Name:   "esxi-1",
			Status: StatusOnline,
			VMware: &VMwareData{ConnectionID: "vc1"},
		},
		{
			ID:       "vmware:vm:direct-vc1",
			Type:     ResourceTypeVM,
			Name:     "direct-vc1",
			Status:   StatusOnline,
			ParentID: strPtr(esxiVC1),
			VMware: &VMwareData{
				ConnectionID:    "vc1",
				NetworkAdapters: []VMwareNetworkAdapterData{{NetworkName: "Prod"}},
			},
		},
		{
			ID:       "vmware:vm:inherited-vc1",
			Type:     ResourceTypeVM,
			Name:     "inherited-vc1",
			Status:   StatusOnline,
			ParentID: strPtr(esxiVC1),
			// Also carries Kubernetes.ClusterID; must still inherit esxiVC1's vc1
			// for its VMware port group instead of splitting onto k8s scope.
			Kubernetes: &K8sData{ClusterID: "k8s-on-vc1"},
			VMware: &VMwareData{
				NetworkAdapters: []VMwareNetworkAdapterData{{NetworkName: "Prod"}},
			},
		},
		{
			ID:     esxiVC2,
			Type:   ResourceTypeAgent,
			Name:   "esxi-2",
			Status: StatusOnline,
			VMware: &VMwareData{ConnectionID: "vc2"},
		},
		{
			ID:       "vmware:vm:other-vc2",
			Type:     ResourceTypeVM,
			Name:     "other-vc2",
			Status:   StatusOnline,
			ParentID: strPtr(esxiVC2),
			VMware: &VMwareData{
				ConnectionID:    "vc2",
				NetworkAdapters: []VMwareNetworkAdapterData{{NetworkName: "Prod"}},
			},
		},
		// 2. Addressless bridge on net0 beside unbridged net1 reporting a bare IPv4
		// that belongs to a known subnet in the same site.
		{
			ID:      pveHost,
			Type:    ResourceTypeAgent,
			Name:    "pve-br",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-br", ClusterID: "site-br"},
			Agent: &AgentData{
				Hostname:          "pve-br",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"10.70.0.1/24"}}},
			},
		},
		{
			ID:       "pve:vm:mixed-nic",
			Type:     ResourceTypeVM,
			Name:     "mixed-nic",
			Status:   StatusOnline,
			ParentID: strPtr(pveHost),
			Proxmox: &ProxmoxData{
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 10},
					{Name: "net1", Addresses: []string{"10.70.0.42"}},
				},
			},
		},
		// 3. Independent unscoped agents reporting identical CIDRs and identical /24 bare IPs
		// must NOT collapse into one shared network.
		{
			ID:     "agent:solo-cidr-a",
			Type:   ResourceTypeAgent,
			Name:   "solo-cidr-a",
			Status: StatusOnline,
			Agent: &AgentData{
				Hostname:          "solo-cidr-a",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"192.168.77.10/24"}}},
			},
		},
		{
			ID:     "agent:solo-cidr-b",
			Type:   ResourceTypeAgent,
			Name:   "solo-cidr-b",
			Status: StatusOnline,
			Agent: &AgentData{
				Hostname:          "solo-cidr-b",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"192.168.77.20/24"}}},
			},
		},
		{
			ID:       "agent:solo-bare-a",
			Type:     ResourceTypeAgent,
			Name:     "solo-bare-a",
			Status:   StatusOnline,
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.88.10"}},
		},
		{
			ID:       "agent:solo-bare-b",
			Type:     ResourceTypeAgent,
			Name:     "solo-bare-b",
			Status:   StatusOnline,
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.88.20"}},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}
	nodeByID := make(map[string]TopologyNode, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nodeByID[n.ID] = n
	}
	netByID := make(map[string]TopologyNetwork, len(snap.Networks))
	for _, nw := range snap.Networks {
		netByID[nw.ID] = nw
	}

	// 1. Direct & inherited vc1 guests share one port group; vc2 stays separate.
	directPG := nodeByID["vmware:vm:direct-vc1"].Networks
	inheritedPG := nodeByID["vmware:vm:inherited-vc1"].Networks
	otherPG := nodeByID["vmware:vm:other-vc2"].Networks
	if len(directPG) != 1 || len(inheritedPG) != 1 || directPG[0] != inheritedPG[0] {
		t.Fatalf("expected direct-vc1 (%v) and inherited-vc1 (%v) to share one port group", directPG, inheritedPG)
	}
	if len(otherPG) != 1 || otherPG[0] == directPG[0] {
		t.Fatalf("expected other-vc2 (%v) to stay separate from vc1 (%v)", otherPG, directPG)
	}

	// 2. mixed-nic keeps both bridge vmbr0 VLAN 10 AND unbridged net1 placed onto site-br's 10.70.0.0/24.
	var hasBridge, hasSubnet bool
	for _, nid := range nodeByID["pve:vm:mixed-nic"].Networks {
		nw := netByID[nid]
		if nw.Kind == "bridge" && nw.Bridge == "vmbr0" {
			hasBridge = true
		}
		if nw.Kind == "subnet" && nw.CIDR == "10.70.0.0/24" {
			hasSubnet = true
		}
	}
	if !hasBridge || !hasSubnet {
		t.Errorf("mixed-nic networks = %v (hasBridge=%v hasSubnet=%v), want both bridge and 10.70.0.0/24 subnet", nodeByID["pve:vm:mixed-nic"].Networks, hasBridge, hasSubnet)
	}

	// 3. Independent unscoped agents stay in separate networks for both identical CIDRs and bare /24s.
	cidrA := nodeByID["agent:solo-cidr-a"].Networks
	cidrB := nodeByID["agent:solo-cidr-b"].Networks
	if len(cidrA) != 1 || len(cidrB) != 1 || cidrA[0] == cidrB[0] {
		t.Errorf("independent unscoped CIDR agents merged: a=%v b=%v", cidrA, cidrB)
	}
	bareA := nodeByID["agent:solo-bare-a"].Networks
	bareB := nodeByID["agent:solo-bare-b"].Networks
	if len(bareA) != 1 || len(bareB) != 1 || bareA[0] == bareB[0] {
		t.Errorf("independent unscoped bare-IP agents merged: a=%v b=%v", bareA, bareB)
	}
}

func TestBuildTopology_AstraV8Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 20, 55, 0, 0, time.UTC)
	hvID := "pve:node:docker-hv"

	resources := []Resource{
		// 1 & 2. Hypervisor running Docker with bridge 172.18.0.0/16, hosting:
		//  - vm-same-mac: Proxmox addressless bridge net0 (MAC aa:bb:cc:dd:ee:01) +
		//    agent eth0 with SAME MAC and bare IP 10.60.0.10 (must stay 1 attachment) +
		//    agent eth1 with DISTINCT MAC aa:bb:cc:dd:ee:02 and IP 10.61.0.10/24 (preserved).
		//  - vm-overlap-lan: VM with non-bridged real LAN 172.18.0.50/16 overlapping the
		//    hypervisor's Docker subnet (must NOT be suppressed by hypervisor Docker bridge).
		{
			ID:      hvID,
			Type:    ResourceTypeAgent,
			Name:    "docker-hv",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "docker-hv", ClusterID: "site-v8"},
			Agent: &AgentData{
				Hostname: "docker-hv",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", Addresses: []string{"10.60.0.1/24"}},
				},
			},
		},
		{
			ID:       "docker:network:hv-bridge",
			Type:     ResourceTypeDockerNetwork,
			Name:     "hv-bridge",
			Status:   StatusOnline,
			ParentID: strPtr(hvID),
			Docker: &DockerData{
				Driver:  "bridge",
				Subnets: []DockerNetworkSubnetMeta{{Subnet: "172.18.0.0/16"}},
			},
		},
		{
			ID:       "pve:vm:same-mac",
			Type:     ResourceTypeVM,
			Name:     "same-mac-vm",
			Status:   StatusOnline,
			ParentID: strPtr(hvID),
			Proxmox: &ProxmoxData{
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "AA:BB:CC:DD:EE:01", Bridge: "vmbr0", VLAN: 10},
				},
			},
			Agent: &AgentData{
				Hostname: "same-mac-vm",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:bb:cc:dd:ee:01", Addresses: []string{"10.60.0.10"}},
					{Name: "eth1", MAC: "aa:bb:cc:dd:ee:02", Addresses: []string{"10.61.0.10/24"}},
				},
			},
		},
		{
			ID:       "pve:vm:overlap-lan",
			Type:     ResourceTypeVM,
			Name:     "overlap-lan-vm",
			Status:   StatusOnline,
			ParentID: strPtr(hvID),
			Agent: &AgentData{
				Hostname: "overlap-lan-vm",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", Addresses: []string{"172.18.0.50/16"}},
				},
			},
		},
		// 3. Traefik proxy + containers on a shared Docker network: one with ONLY
		//    negated Host matcher, one with (Host(public) || Host(admin)) && !Host(admin).
		{
			ID:       "docker:container:traefik-v8",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik",
			Status:   StatusOnline,
			ParentID: strPtr(hvID),
			Docker: &DockerData{
				Image:    "traefik:v3.2",
				Networks: []DockerNetworkMeta{{Name: "proxy-net"}},
			},
		},
		{
			ID:       "docker:container:negated-only",
			Type:     ResourceTypeAppContainer,
			Name:     "negated-only",
			Status:   StatusOnline,
			ParentID: strPtr(hvID),
			Docker: &DockerData{
				Image:    "nginx:latest",
				Networks: []DockerNetworkMeta{{Name: "proxy-net"}},
				Labels: map[string]string{
					"traefik.http.routers.neg.rule": "HostRegexp(`{host:.+}`) && !Host(`admin.example.com`)",
				},
			},
		},
		{
			ID:       "docker:container:mixed-rule",
			Type:     ResourceTypeAppContainer,
			Name:     "mixed-rule",
			Status:   StatusOnline,
			ParentID: strPtr(hvID),
			Docker: &DockerData{
				Image:    "nginx:latest",
				Networks: []DockerNetworkMeta{{Name: "proxy-net"}},
				Labels: map[string]string{
					"traefik.http.routers.mix.rule": "(Host(`public.example.com`) || Host(`admin.example.com`)) && !Host(`admin.example.com`) && !(Host(`secret.example.com`) || Host(`internal.example.com`))",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}
	nodeByID := make(map[string]TopologyNode, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nodeByID[n.ID] = n
	}
	netByID := make(map[string]TopologyNetwork, len(snap.Networks))
	for _, nw := range snap.Networks {
		netByID[nw.ID] = nw
	}

	// 1. MAC dedup: same-mac-vm must have bridge vmbr0 + eth1's 10.61.0.0/24 ONLY (NO 10.60.0.0/24 duplicate for eth0).
	sameMacNets := nodeByID["pve:vm:same-mac"].Networks
	if len(sameMacNets) != 2 {
		t.Fatalf("same-mac-vm Networks = %v (len %d), want 2 (bridge + distinct-MAC eth1 subnet)", sameMacNets, len(sameMacNets))
	}
	for _, nid := range sameMacNets {
		if netByID[nid].CIDR == "10.60.0.0/24" {
			t.Errorf("same-mac-vm duplicated bridged MAC onto subnet 10.60.0.0/24: %v", sameMacNets)
		}
	}

	// 2. Hypervisor Docker bridge 172.18.0.0/16 must NOT suppress overlap-lan-vm's 172.18.0.0/16 LAN.
	overlapNets := nodeByID["pve:vm:overlap-lan"].Networks
	if len(overlapNets) != 1 || netByID[overlapNets[0]].CIDR != "172.18.0.0/16" {
		t.Errorf("overlap-lan-vm Networks = %v, want 172.18.0.0/16 preserved", overlapNets)
	}

	// 3. Negated Traefik hosts must NOT produce exposures or exposed_by edges,
	//    and mixed-rule MUST produce both exposure and exposed_by for ONLY public.example.com.
	foundMixedExposure := false
	for _, exp := range snap.Exposed {
		if exp.ResourceID == "docker:container:negated-only" {
			t.Errorf("negated-only Traefik rule produced exposure: %+v", exp)
		}
		if exp.ResourceID == "docker:container:mixed-rule" && exp.Kind == "traefik" {
			foundMixedExposure = true
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "public.example.com" {
				t.Errorf("mixed-rule exposure hosts = %v, want [public.example.com]", exp.Hosts)
			}
		}
		for _, h := range exp.Hosts {
			if h == "admin.example.com" || h == "secret.example.com" || h == "internal.example.com" {
				t.Errorf("negated Traefik host %q leaked into exposure: %+v", h, exp)
			}
		}
	}
	if !foundMixedExposure {
		t.Fatal("expected traefik exposure for mixed-rule container")
	}
	foundMixedEdge := false
	for _, e := range snap.Edges {
		if e.Type == string(RelExposedBy) && e.SourceID == "docker:container:negated-only" {
			t.Errorf("negated-only Traefik rule produced exposed_by edge: %+v", e)
		}
		if e.Type == string(RelExposedBy) && e.SourceID == "docker:container:mixed-rule" && e.TargetID == "docker:container:traefik-v8" {
			foundMixedEdge = true
			if len(e.Hosts) != 1 || e.Hosts[0] != "public.example.com" {
				t.Errorf("mixed-rule exposed_by hosts = %v, want [public.example.com]", e.Hosts)
			}
		}
	}
	if !foundMixedEdge {
		t.Fatal("expected exposed_by edge from mixed-rule to traefik-v8")
	}
}

func TestBuildTopology_AstraV9Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 21, 5, 0, 0, time.UTC)
	esxiA := "vmware:host:esxi-a"
	esxiB := "vmware:host:esxi-b"
	pveTrunk := "pve:node:trunk-host"

	resources := []Resource{
		// 1. Multi-vCenter Kubernetes cluster: router monitored ONLY on vc-a,
		//    both guests share Kubernetes.ClusterID "shared-k8s" and gateway 10.99.0.1.
		//    Guest on vc-b must NOT acquire gateway_of from vc-a's router!
		{
			ID:     esxiA,
			Type:   ResourceTypeAgent,
			Name:   "esxi-a",
			Status: StatusOnline,
			VMware: &VMwareData{ConnectionID: "vc-a"},
		},
		{
			ID:       "vmware:vm:router-vca",
			Type:     ResourceTypeVM,
			Name:     "router-vca",
			Status:   StatusOnline,
			ParentID: strPtr(esxiA),
			Identity: ResourceIdentity{IPAddresses: []string{"10.99.0.1"}},
			VMware:   &VMwareData{ConnectionID: "vc-a"},
		},
		{
			ID:         "vmware:vm:k8s-vca",
			Type:       ResourceTypeVM,
			Name:       "k8s-vca",
			Status:     StatusOnline,
			ParentID:   strPtr(esxiA),
			Kubernetes: &K8sData{ClusterID: "shared-k8s"},
			VMware: &VMwareData{
				NetworkAdapters: []VMwareNetworkAdapterData{{NetworkName: "K8sNet", MACAddress: "aa:bb:cc:00:00:01"}},
			},
			Agent: &AgentData{
				Hostname: "k8s-vca",
				NetworkInterfaces: []NetworkInterface{
					// Same MAC as VMware adapter with down link + 10G speed: must merge telemetry into port group!
					{Name: "eth0", MAC: "aa:bb:cc:00:00:01", Addresses: []string{"10.99.0.10/24"}, SpeedMbps: int64Ptr(10000), LinkUp: boolPtr(false)},
				},
				DefaultGateways: []NetworkGateway{{Address: "10.99.0.1", Interface: "eth0"}},
			},
		},
		{
			ID:     esxiB,
			Type:   ResourceTypeAgent,
			Name:   "esxi-b",
			Status: StatusOnline,
			VMware: &VMwareData{ConnectionID: "vc-b"},
		},
		{
			ID:         "vmware:vm:k8s-vcb",
			Type:       ResourceTypeVM,
			Name:       "k8s-vcb",
			Status:     StatusOnline,
			ParentID:   strPtr(esxiB),
			Kubernetes: &K8sData{ClusterID: "shared-k8s"},
			Agent: &AgentData{
				Hostname:        "k8s-vcb",
				DefaultGateways: []NetworkGateway{{Address: "10.99.0.1", Interface: "eth0"}},
			},
		},
		// 2. Proxmox trunk bridge + guest VLAN subinterface sharing the same MAC.
		{
			ID:      pveTrunk,
			Type:    ResourceTypeAgent,
			Name:    "trunk-host",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "trunk-host", ClusterID: "site-trunk"},
			Agent: &AgentData{
				Hostname:          "trunk-host",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"192.168.40.1/24"}}},
			},
		},
		{
			ID:       "pve:vm:vlan-guest",
			Type:     ResourceTypeVM,
			Name:     "vlan-guest",
			Status:   StatusOnline,
			ParentID: strPtr(pveTrunk),
			Proxmox: &ProxmoxData{
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:bb:cc:11:22:33", Bridge: "vmbr0", VLAN: 0},
				},
			},
			Agent: &AgentData{
				Hostname: "vlan-guest",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:bb:cc:11:22:33", Addresses: []string{"192.168.40.10/24"}},
					{Name: "eth0.20", MAC: "aa:bb:cc:11:22:33", Addresses: []string{"192.168.20.10/24"}},
				},
			},
		},
		// 3. LAN-backed Docker macvlan network + container whose IP lives ONLY in Docker.Networks.
		{
			ID:       "docker:network:lan-macvlan",
			Type:     ResourceTypeDockerNetwork,
			Name:     "lan-macvlan",
			Status:   StatusOnline,
			ParentID: strPtr(pveTrunk),
			Docker: &DockerData{
				Driver:  "macvlan",
				Subnets: []DockerNetworkSubnetMeta{{Subnet: "192.168.40.0/24", Gateway: "192.168.40.1"}},
			},
		},
		{
			ID:       "docker:container:pihole-lan",
			Type:     ResourceTypeAppContainer,
			Name:     "pihole-lan",
			Status:   StatusOnline,
			ParentID: strPtr(pveTrunk),
			Identity: ResourceIdentity{Hostnames: []string{"pihole-lan"}},
			Docker: &DockerData{
				Image:    "pihole/pihole:latest",
				Networks: []DockerNetworkMeta{{Name: "lan-macvlan", IPv4: "192.168.40.53"}},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}
	nodeByID := make(map[string]TopologyNode, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nodeByID[n.ID] = n
	}
	netByID := make(map[string]TopologyNetwork, len(snap.Networks))
	for _, nw := range snap.Networks {
		netByID[nw.ID] = nw
	}

	// 1. k8s-vca resolves gateway to router-vca; k8s-vcb MUST NOT link to router-vca!
	foundVCA := false
	for _, e := range snap.Edges {
		if e.Type == "gateway_of" && e.SourceID == "vmware:vm:router-vca" && e.TargetID == "vmware:vm:k8s-vca" {
			foundVCA = true
		}
		if e.Type == "gateway_of" && e.SourceID == "vmware:vm:router-vca" && e.TargetID == "vmware:vm:k8s-vcb" {
			t.Fatalf("k8s-vcb on vc-b falsely linked to router-vca on vc-a via shared Kubernetes.ClusterID: %+v", e)
		}
	}
	if !foundVCA {
		t.Error("expected k8s-vca to resolve gateway_of from router-vca")
	}

	// 2. VMware port group merged same-MAC guest link telemetry (down count 1, speed 10000).
	pgID := "pg:vmware:vc-a:K8sNet"
	pg, ok := netByID[pgID]
	if !ok {
		t.Fatalf("missing expected VMware port group %s", pgID)
	}
	if pg.LinkDownCount != 1 || pg.LinkSpeedMbps != 10000 {
		t.Errorf("VMware port group %s telemetry = (down=%d, speed=%d), want (1, 10000)", pgID, pg.LinkDownCount, pg.LinkSpeedMbps)
	}

	// 3. Trunk guest preserves eth0.20's 192.168.20.0/24 subnet while deduplicating base eth0 onto vmbr0.
	var hasBridge, hasVLAN20, hasDup40 bool
	for _, nid := range nodeByID["pve:vm:vlan-guest"].Networks {
		nw := netByID[nid]
		if nw.Kind == "bridge" && nw.Bridge == "vmbr0" {
			hasBridge = true
		}
		if nw.Kind == "subnet" && nw.CIDR == "192.168.20.0/24" {
			hasVLAN20 = true
		}
		if nw.Kind == "subnet" && nw.CIDR == "192.168.40.0/24" {
			hasDup40 = true
		}
	}
	if !hasBridge || !hasVLAN20 || hasDup40 {
		t.Errorf("vlan-guest networks = %v (bridge=%v vlan20=%v dup40=%v), want bridge+vlan20 without dup40", nodeByID["pve:vm:vlan-guest"].Networks, hasBridge, hasVLAN20, hasDup40)
	}

	// 4. macvlan Docker container gets its LAN IP and joins trunk-host's 192.168.40.0/24 subnet.
	pihole := nodeByID["docker:container:pihole-lan"]
	if len(pihole.Addresses) != 1 || pihole.Addresses[0] != "192.168.40.53" {
		t.Errorf("pihole-lan Addresses = %v, want [192.168.40.53]", pihole.Addresses)
	}
	if len(pihole.Networks) != 1 || pihole.Networks[0] != "net:cluster:site-trunk:192.168.40.0/24" {
		t.Errorf("pihole-lan Networks = %v, want [net:cluster:site-trunk:192.168.40.0/24]", pihole.Networks)
	}
	// Filtering by network 192.168.40.0/24 must include pihole-lan!
	filtered, ok := BuildTopology(resources, TopologyOptions{Now: now, Network: "192.168.40.0/24"})
	if !ok {
		t.Fatal("expected filtered topology")
	}
	foundPihole := false
	for _, n := range filtered.Nodes {
		if n.ID == "docker:container:pihole-lan" {
			foundPihole = true
		}
	}
	if !foundPihole {
		t.Error("macvlan container pihole-lan missing from network=192.168.40.0/24 filtered topology")
	}
}

func TestBuildTopology_AstraV10Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 21, 15, 0, 0, time.UTC)
	pveParent := "pve:node:pve-v10"

	resources := []Resource{
		// 1 & 2. Proxmox parent carrying BOTH ClusterID ("cluster-v10") and Instance ("pve-inst-10"),
		//        plus a monitored router VM carrying ONLY Instance ("pve-inst-10") owning 10.100.0.1,
		//        plus a QEMU guest with collector-shaped eth0 + same-MAC eth0.20 both stamped vmbr0 VLAN 0.
		{
			ID:      pveParent,
			Type:    ResourceTypeAgent,
			Name:    "pve-v10",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-v10", ClusterID: "cluster-v10", Instance: "pve-inst-10"},
			Agent: &AgentData{
				Hostname:          "pve-v10",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"10.100.0.10/24"}}},
				DefaultGateways:   []NetworkGateway{{Address: "10.100.0.1", Interface: "eth0"}},
				DNSServers:        []string{"10.100.0.1"},
			},
		},
		{
			ID:       "pve:vm:router-vm",
			Type:     ResourceTypeVM,
			Name:     "opnsense-router",
			Status:   StatusOnline,
			ParentID: strPtr(pveParent),
			Identity: ResourceIdentity{IPAddresses: []string{"10.100.0.1"}},
			// Deliberately omits ClusterID and sets only Instance: must still match parent's cluster-v10!
			Proxmox: &ProxmoxData{Instance: "pve-inst-10"},
		},
		{
			ID:       "pve:vm:qemu-trunk-guest",
			Type:     ResourceTypeVM,
			Name:     "qemu-trunk-guest",
			Status:   StatusOnline,
			ParentID: strPtr(pveParent),
			Proxmox: &ProxmoxData{
				Instance: "pve-inst-10",
				// Exact shape produced by applyVMNICConfig for a guest VLAN subinterface on a trunk:
				// both eth0 and eth0.20 carry the same MAC, Bridge="vmbr0", VLAN=0.
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:bb:cc:dd:ee:10", Bridge: "vmbr0", VLAN: 0, Addresses: []string{"10.100.0.20"}},
					{Name: "eth0.20", MAC: "aa:bb:cc:dd:ee:10", Bridge: "vmbr0", VLAN: 0, Addresses: []string{"10.100.20.20"}},
				},
			},
		},
		// 3 & 4. Running Traefik proxy + running app with !HostRegexp exclusion + exited/stopped app.
		{
			ID:       "docker:container:traefik-v10",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v10",
			Status:   StatusOnline,
			ParentID: strPtr(pveParent),
			Docker: &DockerData{
				Image:          "traefik:v3.2",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge"}},
			},
		},
		{
			ID:       "docker:container:regexp-app",
			Type:     ResourceTypeAppContainer,
			Name:     "regexp-app",
			Status:   StatusOnline,
			ParentID: strPtr(pveParent),
			Docker: &DockerData{
				Image:          "nginx:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge"}},
				Labels: map[string]string{
					"traefik.http.routers.app.rule": "(Host(`public.v10.example.com`) || Host(`admin.v10.example.com`)) && !HostRegexp(`^admin[.]`)",
				},
			},
		},
		{
			ID:       "docker:container:stopped-app",
			Type:     ResourceTypeAppContainer,
			Name:     "stopped-app",
			Status:   StatusOffline,
			ParentID: strPtr(pveParent),
			Docker: &DockerData{
				Image:          "nginx:latest",
				ContainerState: "exited",
				Networks:       []DockerNetworkMeta{{Name: "edge"}},
				Labels: map[string]string{
					"traefik.http.routers.stopped.rule": "Host(`stopped.v10.example.com`)",
				},
			},
		},
		// 5. Case-sensitive Docker networks: macvlan "LAN" vs bridge "lan" on the same host.
		{
			ID:       "docker:network:LAN",
			Type:     ResourceTypeDockerNetwork,
			Name:     "LAN",
			Status:   StatusOnline,
			ParentID: strPtr(pveParent),
			Docker: &DockerData{
				Driver:  "macvlan",
				Subnets: []DockerNetworkSubnetMeta{{Subnet: "10.100.0.0/24"}},
			},
		},
		{
			ID:       "docker:network:lan",
			Type:     ResourceTypeDockerNetwork,
			Name:     "lan",
			Status:   StatusOnline,
			ParentID: strPtr(pveParent),
			Docker: &DockerData{
				Driver:  "bridge",
				Subnets: []DockerNetworkSubnetMeta{{Subnet: "172.22.0.0/16"}},
			},
		},
		{
			ID:       "docker:container:bridge-only-lower",
			Type:     ResourceTypeAppContainer,
			Name:     "bridge-only-lower",
			Status:   StatusOnline,
			ParentID: strPtr(pveParent),
			Identity: ResourceIdentity{Hostnames: []string{"bridge-only-lower"}},
			Docker: &DockerData{
				Image:    "alpine:latest",
				Networks: []DockerNetworkMeta{{Name: "lan", IPv4: "172.22.0.53"}},
			},
		},
		{
			ID:       "docker:container:macvlan-upper",
			Type:     ResourceTypeAppContainer,
			Name:     "macvlan-upper",
			Status:   StatusOnline,
			ParentID: strPtr(pveParent),
			Identity: ResourceIdentity{Hostnames: []string{"macvlan-upper"}},
			Docker: &DockerData{
				Image:    "alpine:latest",
				Networks: []DockerNetworkMeta{{Name: "LAN", IPv4: "10.100.0.53"}},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}
	nodeByID := make(map[string]TopologyNode, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nodeByID[n.ID] = n
	}
	netByID := make(map[string]TopologyNetwork, len(snap.Networks))
	for _, nw := range snap.Networks {
		netByID[nw.ID] = nw
	}

	// 1. Collector-shaped QEMU trunk guest preserves BOTH vmbr0 (VLAN 0) AND vmbr0 VLAN 20.
	var hasUntagged, hasVLAN20 bool
	for _, nid := range nodeByID["pve:vm:qemu-trunk-guest"].Networks {
		nw := netByID[nid]
		if nw.Kind == "bridge" && nw.Bridge == "vmbr0" && nw.VLAN == nil {
			hasUntagged = true
		}
		if nw.Kind == "bridge" && nw.Bridge == "vmbr0" && nw.VLAN != nil && *nw.VLAN == 20 {
			hasVLAN20 = true
		}
	}
	if !hasUntagged || !hasVLAN20 {
		t.Errorf("qemu-trunk-guest networks = %v (untagged=%v vlan20=%v), want both vmbr0 and vmbr0 VLAN 20", nodeByID["pve:vm:qemu-trunk-guest"].Networks, hasUntagged, hasVLAN20)
	}

	// 2. Monitored router VM (Instance-only) resolves as gateway_of and dns_of pve-v10 (no synthetic gateway).
	var foundGW, foundDNS bool
	for _, e := range snap.Edges {
		if e.Type == "gateway_of" && e.SourceID == "pve:vm:router-vm" && e.TargetID == pveParent {
			foundGW = true
		}
		if e.Type == "dns_of" && e.SourceID == "pve:vm:router-vm" && e.TargetID == pveParent {
			foundDNS = true
		}
		if (e.Type == "gateway_of" || e.Type == "dns_of") && strings.HasPrefix(e.SourceID, "gateway:") && e.TargetID == pveParent {
			t.Errorf("pve-v10 fell back to synthetic gateway despite monitored router VM: %+v", e)
		}
	}
	if !foundGW || !foundDNS {
		t.Errorf("expected monitored router-vm to own gateway_of (%v) and dns_of (%v) for pve-v10", foundGW, foundDNS)
	}

	// 3. Traefik !HostRegexp excludes admin.v10.example.com and publishes ONLY public.v10.example.com.
	foundRegexpExp := false
	for _, exp := range snap.Exposed {
		if exp.ResourceID == "docker:container:regexp-app" && exp.Kind == "traefik" {
			foundRegexpExp = true
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "public.v10.example.com" {
				t.Errorf("regexp-app exposure hosts = %v, want [public.v10.example.com]", exp.Hosts)
			}
		}
		if exp.ResourceID == "docker:container:stopped-app" {
			t.Errorf("stopped container emitted live Traefik exposure: %+v", exp)
		}
	}
	if !foundRegexpExp {
		t.Fatal("missing expected Traefik exposure for regexp-app")
	}
	foundRegexpEdge := false
	for _, e := range snap.Edges {
		if e.Type == string(RelExposedBy) && e.SourceID == "docker:container:regexp-app" && e.TargetID == "docker:container:traefik-v10" {
			foundRegexpEdge = true
			if len(e.Hosts) != 1 || e.Hosts[0] != "public.v10.example.com" {
				t.Errorf("regexp-app exposed_by hosts = %v, want [public.v10.example.com]", e.Hosts)
			}
		}
		if e.Type == string(RelExposedBy) && e.SourceID == "docker:container:stopped-app" {
			t.Errorf("stopped container emitted live exposed_by edge: %+v", e)
		}
	}
	if !foundRegexpEdge {
		t.Fatal("missing expected exposed_by edge for regexp-app")
	}

	// 5. Case-sensitive Docker network names: bridge-only "lan" container has NO LAN address,
	//    while macvlan "LAN" container gets 10.100.0.53 and joins 10.100.0.0/24.
	bridgeOnly := nodeByID["docker:container:bridge-only-lower"]
	if len(bridgeOnly.Addresses) != 0 || len(bridgeOnly.Networks) != 0 {
		t.Errorf("bridge-only 'lan' container leaked addresses=%v networks=%v (case collision with macvlan 'LAN')", bridgeOnly.Addresses, bridgeOnly.Networks)
	}
	macvlanUpper := nodeByID["docker:container:macvlan-upper"]
	if len(macvlanUpper.Addresses) != 1 || macvlanUpper.Addresses[0] != "10.100.0.53" {
		t.Errorf("macvlan 'LAN' container addresses = %v, want [10.100.0.53]", macvlanUpper.Addresses)
	}
	if len(macvlanUpper.Networks) != 1 || macvlanUpper.Networks[0] != "net:cluster:cluster-v10:10.100.0.0/24" {
		t.Errorf("macvlan 'LAN' container networks = %v, want [net:cluster:cluster-v10:10.100.0.0/24]", macvlanUpper.Networks)
	}
}

func TestBuildTopology_AstraV11Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 21, 25, 0, 0, time.UTC)
	pveID := "pve:node:pve-v11"

	resources := []Resource{
		// 1. Isolated VLANs within one cluster sharing 192.168.1.1:
		//    - router-v10 owns 192.168.1.1 on vmbr0 VLAN 10
		//    - guest-v10 on vmbr0 VLAN 10 must link gateway_of -> router-v10
		//    - guest-v20 on vmbr0 VLAN 20 must NOT link to router-v10; gets VLAN 20 synthetic gateway
		//    - guest-v30 on vmbr0 VLAN 30 must get a SEPARATE synthetic gateway from guest-v20
		{
			ID:      pveID,
			Type:    ResourceTypeAgent,
			Name:    "pve-v11",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-v11", ClusterID: "cluster-v11"},
		},
		{
			ID:       "pve:vm:router-v10",
			Type:     ResourceTypeVM,
			Name:     "router-v10",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v11",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:11:00:00:00:10", Bridge: "vmbr0", VLAN: 10, Addresses: []string{"192.168.1.1"}},
				},
			},
		},
		{
			ID:       "pve:vm:guest-v10",
			Type:     ResourceTypeVM,
			Name:     "guest-v10",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v11",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:11:00:00:00:11", Bridge: "vmbr0", VLAN: 10},
				},
			},
			Agent: &AgentData{
				Hostname: "guest-v10",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:11:00:00:00:11", Addresses: []string{"192.168.1.10/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "eth0"}},
			},
		},
		{
			ID:       "pve:vm:guest-v20",
			Type:     ResourceTypeVM,
			Name:     "guest-v20",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v11",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:11:00:00:00:20", Bridge: "vmbr0", VLAN: 20},
				},
			},
			Agent: &AgentData{
				Hostname: "guest-v20",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:11:00:00:00:20", Addresses: []string{"192.168.1.20/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "eth0"}},
			},
		},
		{
			ID:       "pve:vm:guest-v30",
			Type:     ResourceTypeVM,
			Name:     "guest-v30",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v11",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:11:00:00:00:30", Bridge: "vmbr0", VLAN: 30},
				},
			},
			Agent: &AgentData{
				Hostname: "guest-v30",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:11:00:00:00:30", Addresses: []string{"192.168.1.30/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "eth0"}},
			},
		},
		// 2 & 3. Traefik proxy sharing gluetun's network namespace (container:gluetun-v11),
		//        reaching an app on gluetun's "edge" network with double-quoted escaped !HostRegexp.
		{
			ID:       "docker:container:gluetun-v11",
			Type:     ResourceTypeAppContainer,
			Name:     "gluetun-v11",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Docker: &DockerData{
				Image:          "qmcgaw/gluetun:latest",
				ContainerID:    "gluetun1111111111",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge"}},
			},
		},
		{
			ID:       "docker:container:traefik-via-gluetun",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-via-gluetun",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Docker: &DockerData{
				Image:          "traefik:v3.2",
				ContainerState: "running",
				NetworkMode:    "container:gluetun-v11",
			},
		},
		{
			ID:       "docker:container:dq-regexp-app",
			Type:     ResourceTypeAppContainer,
			Name:     "dq-regexp-app",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Docker: &DockerData{
				Image:          "nginx:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge"}},
				Labels: map[string]string{
					// Double-quoted Go string literals with escaped backslashes:
					"traefik.http.routers.dq.rule": `(Host("public.v11.example.com") || Host("admin.v11.example.com")) && !HostRegexp("^admin\\.v11\\.example\\.com$")`,
				},
			},
		},
		// 4. Caddy proxy + app carrying caddy_ingress_network=edge.prod alongside caddy=app.v11.example.com.
		{
			ID:       "docker:container:caddy-v11",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-v11",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Docker: &DockerData{
				Image:          "lucaslorentz/caddy-docker-proxy:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge.prod"}},
			},
		},
		{
			ID:       "docker:container:caddy-app",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-app",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Docker: &DockerData{
				Image:          "nginx:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge.prod"}},
				Labels: map[string]string{
					"caddy":                 "app.v11.example.com",
					"caddy.reverse_proxy":   "{{upstreams 8080}}",
					"caddy_0":               "alt.v11.example.com",
					"caddy_0.reverse_proxy": "{{upstreams 8081}}",
					"caddy_ingress_network": "edge.prod",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	// 1. VLAN gateway disambiguation.
	gwFor := make(map[string]string)
	for _, e := range snap.Edges {
		if e.Type == "gateway_of" {
			gwFor[e.TargetID] = e.SourceID
		}
	}
	if gwFor["pve:vm:guest-v10"] != "pve:vm:router-v10" {
		t.Errorf("guest-v10 gateway = %q, want pve:vm:router-v10", gwFor["pve:vm:guest-v10"])
	}
	if gwFor["pve:vm:guest-v20"] == "pve:vm:router-v10" || gwFor["pve:vm:guest-v20"] == "" {
		t.Errorf("guest-v20 gateway = %q, must NOT link to router-v10 and must have its own synthetic gateway", gwFor["pve:vm:guest-v20"])
	}
	if gwFor["pve:vm:guest-v30"] == "pve:vm:router-v10" || gwFor["pve:vm:guest-v30"] == "" || gwFor["pve:vm:guest-v30"] == gwFor["pve:vm:guest-v20"] {
		t.Errorf("guest-v30 gateway = %q, want distinct synthetic gateway from guest-v20 (%q)", gwFor["pve:vm:guest-v30"], gwFor["pve:vm:guest-v20"])
	}

	// 2 & 3. Traefik via gluetun reaches dq-regexp-app AND double-quoted !HostRegexp excludes admin.v11.example.com.
	foundDQExp, foundDQEdge := false, false
	for _, exp := range snap.Exposed {
		if exp.ResourceID == "docker:container:dq-regexp-app" && exp.Kind == "traefik" {
			foundDQExp = true
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "public.v11.example.com" {
				t.Errorf("dq-regexp-app exposure hosts = %v, want [public.v11.example.com]", exp.Hosts)
			}
		}
	}
	for _, e := range snap.Edges {
		if e.Type == string(RelExposedBy) && e.SourceID == "docker:container:dq-regexp-app" && e.TargetID == "docker:container:traefik-via-gluetun" {
			foundDQEdge = true
			if len(e.Hosts) != 1 || e.Hosts[0] != "public.v11.example.com" {
				t.Errorf("dq-regexp-app exposed_by hosts = %v, want [public.v11.example.com]", e.Hosts)
			}
		}
	}
	if !foundDQExp || !foundDQEdge {
		t.Fatalf("expected traefik-via-gluetun exposure (%v) and exposed_by edge (%v) for dq-regexp-app", foundDQExp, foundDQEdge)
	}

	// 4. Caddy emits ONLY site labels (caddy, caddy_0), never caddy_ingress_network (edge.prod).
	foundCaddyExp, foundCaddyEdge := false, false
	for _, exp := range snap.Exposed {
		if exp.ResourceID == "docker:container:caddy-app" && exp.Kind == "caddy" {
			foundCaddyExp = true
			if len(exp.Hosts) != 2 || exp.Hosts[0] != "alt.v11.example.com" || exp.Hosts[1] != "app.v11.example.com" {
				t.Errorf("caddy-app exposure hosts = %v, want [alt.v11.example.com app.v11.example.com]", exp.Hosts)
			}
		}
	}
	for _, e := range snap.Edges {
		if e.Type == string(RelExposedBy) && e.SourceID == "docker:container:caddy-app" && e.TargetID == "docker:container:caddy-v11" {
			foundCaddyEdge = true
			if len(e.Hosts) != 2 || e.Hosts[0] != "alt.v11.example.com" || e.Hosts[1] != "app.v11.example.com" {
				t.Errorf("caddy-app exposed_by hosts = %v, want [alt.v11.example.com app.v11.example.com]", e.Hosts)
			}
		}
	}
	if !foundCaddyExp || !foundCaddyEdge {
		t.Fatalf("expected caddy-v11 exposure (%v) and exposed_by edge (%v) for caddy-app", foundCaddyExp, foundCaddyEdge)
	}
}

func TestBuildTopology_AstraV12Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 21, 35, 0, 0, time.UTC)
	pveID := "pve:node:pve-v12"

	resources := []Resource{
		{
			ID:      pveID,
			Type:    ResourceTypeAgent,
			Name:    "pve-v12",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-v12", ClusterID: "cluster-v12"},
		},
		// 1. Dual-homed VM: default gateway on VLAN 10 (10.10.0.1), directly connected
		//    monitored DNS server on VLAN 20 (10.20.0.53).
		{
			ID:       "pve:vm:dns-v20",
			Type:     ResourceTypeVM,
			Name:     "dns-v20",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v12",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:12:00:00:00:53", Bridge: "vmbr0", VLAN: 20, Addresses: []string{"10.20.0.53"}},
				},
			},
		},
		{
			ID:       "pve:vm:dual-homed-client",
			Type:     ResourceTypeVM,
			Name:     "dual-homed-client",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v12",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:12:00:00:00:10", Bridge: "vmbr0", VLAN: 10},
					{Name: "net1", MAC: "aa:12:00:00:00:20", Bridge: "vmbr0", VLAN: 20},
				},
			},
			Agent: &AgentData{
				Hostname: "dual-homed-client",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:12:00:00:00:10", Addresses: []string{"10.10.0.15/24"}},
					{Name: "eth1", MAC: "aa:12:00:00:00:20", Addresses: []string{"10.20.0.15/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "10.10.0.1", Interface: "eth0"}},
				DNSServers:      []string{"10.20.0.53"},
			},
		},
		// 2. Multi-homed router with 192.168.1.1 on an UNBRIDGED NIC and a separate NIC
		//    on VLAN 20 (10.20.0.2): must NOT claim gateway ownership for VLAN 20 guest
		//    reporting gateway 192.168.1.1!
		{
			ID:       "pve:vm:unbridged-router",
			Type:     ResourceTypeVM,
			Name:     "unbridged-router",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v12",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:12:00:00:00:99", Bridge: "vmbr0", VLAN: 20, Addresses: []string{"10.20.0.2"}},
				},
			},
			Agent: &AgentData{
				Hostname: "unbridged-router",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth1", MAC: "aa:12:00:00:00:98", Addresses: []string{"192.168.1.1/24"}},
				},
			},
		},
		{
			ID:       "pve:vm:vlan20-guest",
			Type:     ResourceTypeVM,
			Name:     "vlan20-guest",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v12",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:12:00:00:00:21", Bridge: "vmbr0", VLAN: 20},
				},
			},
			Agent: &AgentData{
				Hostname: "vlan20-guest",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:12:00:00:00:21", Addresses: []string{"192.168.1.25/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "eth0"}},
			},
		},
		// 4. Host-network Traefik proxy + isolated app with network_mode: none.
		{
			ID:       "docker:container:traefik-hostnet",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-hostnet",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Docker: &DockerData{
				Image:          "traefik:v3.2",
				ContainerState: "running",
				NetworkMode:    "host",
			},
		},
		{
			ID:       "docker:container:isolated-none-app",
			Type:     ResourceTypeAppContainer,
			Name:     "isolated-none-app",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Docker: &DockerData{
				Image:          "nginx:latest",
				ContainerState: "running",
				NetworkMode:    "none",
				Labels: map[string]string{
					"traefik.http.routers.none.rule": "Host(`isolated.v12.example.com`)",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	// 1. Dual-homed client resolves dns_of from dns-v20 on VLAN 20 despite default route on VLAN 10.
	foundDNS20 := false
	for _, e := range snap.Edges {
		if e.Type == "dns_of" && e.SourceID == "pve:vm:dns-v20" && e.TargetID == "pve:vm:dual-homed-client" {
			foundDNS20 = true
		}
	}
	if !foundDNS20 {
		t.Error("dual-homed client lost dns_of edge to monitored dns-v20 on VLAN 20")
	}

	// 2. Multi-homed router with 192.168.1.1 on unbridged NIC must NOT claim VLAN 20 gateway.
	expectedSynthGW := "gateway:bridge:cluster:cluster-v12:vmbr0:20:192.168.1.1"
	foundV20GW := false
	for _, e := range snap.Edges {
		if e.Type == "gateway_of" && e.TargetID == "pve:vm:vlan20-guest" {
			if e.SourceID == "pve:vm:unbridged-router" {
				t.Fatalf("unbridged NIC on multi-homed router falsely claimed VLAN 20 gateway_of: %+v", e)
			}
			if e.SourceID == expectedSynthGW {
				foundV20GW = true
			}
		}
	}
	if !foundV20GW {
		t.Errorf("expected vlan20-guest gateway_of from %s", expectedSynthGW)
	}

	// 3. Filtering by "vmbr0 VLAN 20" retains BOTH vlan20-guest, its synthetic gateway, and the gateway_of edge.
	filtered, ok := BuildTopology(resources, TopologyOptions{Now: now, Network: "vmbr0 VLAN 20"})
	if !ok {
		t.Fatal("expected VLAN 20 filtered topology")
	}
	fNodes := make(map[string]bool, len(filtered.Nodes))
	for _, n := range filtered.Nodes {
		fNodes[n.ID] = true
	}
	if !fNodes["pve:vm:vlan20-guest"] || !fNodes[expectedSynthGW] {
		t.Errorf("VLAN 20 filtered nodes missing guest (%v) or synthetic gateway (%v)", fNodes["pve:vm:vlan20-guest"], fNodes[expectedSynthGW])
	}
	foundFilteredEdge := false
	for _, e := range filtered.Edges {
		if e.Type == "gateway_of" && e.SourceID == expectedSynthGW && e.TargetID == "pve:vm:vlan20-guest" {
			foundFilteredEdge = true
		}
	}
	if !foundFilteredEdge {
		t.Error("VLAN 20 filtered topology dropped synthetic gateway_of edge")
	}

	// 4. Host-network Traefik must NOT expose an app running in network_mode: none.
	for _, exp := range snap.Exposed {
		if exp.ResourceID == "docker:container:isolated-none-app" {
			t.Errorf("network_mode:none app emitted exposure via host-network proxy: %+v", exp)
		}
	}
	for _, e := range snap.Edges {
		if e.Type == string(RelExposedBy) && e.SourceID == "docker:container:isolated-none-app" {
			t.Errorf("network_mode:none app emitted exposed_by edge via host-network proxy: %+v", e)
		}
	}
}

func TestBuildTopology_AstraV13Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 21, 40, 0, 0, time.UTC)
	pveID := "pve:node:pve-v13"

	resources := []Resource{
		{
			ID:      pveID,
			Type:    ResourceTypeAgent,
			Name:    "pve-v13",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-v13", ClusterID: "cluster-v13"},
		},
		// 1 & 2. VM with bridged eth0 on VLAN 20 AND unbridged eth1 on 192.168.55.10/24
		//        reporting default route via eth1 (192.168.55.1) and directly-connected
		//        DNS 192.168.55.53, while an unrelated monitored DNS server holds
		//        192.168.55.53 on isolated VLAN 30.
		{
			ID:       "pve:vm:vlan30-dns",
			Type:     ResourceTypeVM,
			Name:     "vlan30-dns",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v13",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:13:00:00:00:30", Bridge: "vmbr0", VLAN: 30, Addresses: []string{"192.168.55.53"}},
				},
			},
		},
		{
			ID:       "pve:vm:unbridged-gw-client",
			Type:     ResourceTypeVM,
			Name:     "unbridged-gw-client",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v13",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:13:00:00:00:20", Bridge: "vmbr0", VLAN: 20},
				},
			},
			Agent: &AgentData{
				Hostname: "unbridged-gw-client",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:13:00:00:00:20", Addresses: []string{"10.20.0.10/24"}},
					{Name: "eth1", MAC: "aa:13:00:00:00:21", Addresses: []string{"192.168.55.10/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.55.1", Interface: "eth1"}},
				DNSServers:      []string{"192.168.55.53"},
			},
		},
		// 3. Trunk router combining Proxmox (eth0 + eth0.20 on same MAC) and Agent
		//    (eth0 with native IP 10.99.0.1/24): native IP must stay on VLAN 0 only,
		//    NOT acquire VLAN 20 placement and hijack a VLAN 20 guest's gateway!
		{
			ID:       "pve:vm:trunk-router-combined",
			Type:     ResourceTypeVM,
			Name:     "trunk-router-combined",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v13",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:13:00:00:00:01", Bridge: "vmbr0", VLAN: 0},
					{Name: "eth0.20", MAC: "aa:13:00:00:00:01", Bridge: "vmbr0", VLAN: 0, Addresses: []string{"10.20.0.1"}},
				},
			},
			Agent: &AgentData{
				Hostname: "trunk-router-combined",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:13:00:00:00:01", Addresses: []string{"10.99.0.1/24"}},
				},
			},
		},
		{
			ID:       "pve:vm:vlan20-reusing-native-gw",
			Type:     ResourceTypeVM,
			Name:     "vlan20-reusing-native-gw",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v13",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:13:00:00:00:99", Bridge: "vmbr0", VLAN: 20},
				},
			},
			Agent: &AgentData{
				Hostname: "vlan20-reusing-native-gw",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:13:00:00:00:99", Addresses: []string{"10.99.0.50/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "10.99.0.1", Interface: "eth0"}},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	// 1. Named unbridged gateway eth1 must NOT inherit eth0's VLAN 20 bridge!
	filteredV20, ok := BuildTopology(resources, TopologyOptions{Now: now, Network: "vmbr0 VLAN 20"})
	if !ok {
		t.Fatal("expected VLAN 20 filtered topology")
	}
	for _, n := range filteredV20.Nodes {
		if strings.Contains(n.ID, "192.168.55.1") {
			t.Errorf("unbridged eth1 synthetic gateway leaked into vmbr0 VLAN 20: %+v", n)
		}
	}

	// 2. Unbridged directly-connected DNS 192.168.55.53 must NOT link to isolated VLAN 30 DNS server!
	for _, e := range snap.Edges {
		if e.Type == "dns_of" && e.SourceID == "pve:vm:vlan30-dns" && e.TargetID == "pve:vm:unbridged-gw-client" {
			t.Fatalf("unbridged DNS address falsely matched isolated VLAN 30 DNS server: %+v", e)
		}
	}

	// 3. Trunk router's native eth0 IP (10.99.0.1) must NOT acquire VLAN 20 placement and hijack vlan20-reusing-native-gw!
	for _, e := range snap.Edges {
		if e.Type == "gateway_of" && e.SourceID == "pve:vm:trunk-router-combined" && e.TargetID == "pve:vm:vlan20-reusing-native-gw" {
			t.Fatalf("trunk router native eth0 IP falsely claimed VLAN 20 gateway_of: %+v", e)
		}
	}
}

func TestBuildTopology_AstraV14Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 21, 50, 0, 0, time.UTC)
	pveID := "pve:node:pve-v14"

	resources := []Resource{
		// 1. Proxmox host reporting 192.168.1.10/24 on vmbr0 with default gateway 192.168.1.1
		//    on vmbr0, plus a monitored router VM on untagged vmbr0 holding 192.168.1.1:
		//    host MUST resolve gateway_of from the monitored router VM!
		{
			ID:      pveID,
			Type:    ResourceTypeAgent,
			Name:    "pve-v14",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-v14", ClusterID: "cluster-v14"},
			Agent: &AgentData{
				Hostname: "pve-v14",
				NetworkInterfaces: []NetworkInterface{
					{Name: "vmbr0", Addresses: []string{"192.168.1.10/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "vmbr0"}},
			},
		},
		{
			ID:       "pve:vm:vmbr0-router",
			Type:     ResourceTypeVM,
			Name:     "vmbr0-router",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v14",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:14:00:00:00:01", Bridge: "vmbr0", VLAN: 0, Addresses: []string{"192.168.1.1"}},
				},
			},
		},
		// 2. Named gateway interface eth1 with missing address inventory on a VM whose
		//    only recorded bridge is eth0 on VLAN 20: gateway must NOT inherit VLAN 20!
		{
			ID:       "pve:vm:unresolved-named-gw",
			Type:     ResourceTypeVM,
			Name:     "unresolved-named-gw",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v14",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:14:00:00:00:20", Bridge: "vmbr0", VLAN: 20},
				},
			},
			Agent: &AgentData{
				Hostname: "unresolved-named-gw",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:14:00:00:00:20", Addresses: []string{"10.20.0.10/24"}},
					// eth1 has no addresses in inventory!
				},
				DefaultGateways: []NetworkGateway{{Address: "10.88.0.1", Interface: "eth1"}},
			},
		},
		// 3. Ambiguous directly-connected DNS across VLAN 10 and VLAN 20 (both cover
		//    10.77.0.53/24) while the site's sole monitored DNS owner is isolated on VLAN 30:
		//    must NOT emit dns_of from VLAN 30!
		{
			ID:       "pve:vm:vlan30-only-dns",
			Type:     ResourceTypeVM,
			Name:     "vlan30-only-dns",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v14",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:14:00:00:00:30", Bridge: "vmbr0", VLAN: 30, Addresses: []string{"10.77.0.53"}},
				},
			},
		},
		{
			ID:       "pve:vm:ambiguous-dns-client",
			Type:     ResourceTypeVM,
			Name:     "ambiguous-dns-client",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v14",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:14:00:00:00:10", Bridge: "vmbr0", VLAN: 10},
					{Name: "net1", MAC: "aa:14:00:00:00:11", Bridge: "vmbr0", VLAN: 20},
				},
			},
			Agent: &AgentData{
				Hostname: "ambiguous-dns-client",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:14:00:00:00:10", Addresses: []string{"10.77.0.10/24"}},
					{Name: "eth1", MAC: "aa:14:00:00:00:11", Addresses: []string{"10.77.0.20/24"}},
				},
				DNSServers: []string{"10.77.0.53"},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	// 1. Proxmox host pve-v14 resolves gateway_of from monitored vmbr0-router (NOT synthetic).
	foundHostGW := false
	for _, e := range snap.Edges {
		if e.Type == "gateway_of" && e.TargetID == pveID {
			if e.SourceID == "pve:vm:vmbr0-router" {
				foundHostGW = true
			} else {
				t.Errorf("pve-v14 resolved unexpected gateway %q instead of pve:vm:vmbr0-router", e.SourceID)
			}
		}
	}
	if !foundHostGW {
		t.Error("expected Proxmox host pve-v14 to resolve gateway_of from monitored vmbr0-router on untagged vmbr0")
	}

	// 2. Unresolved named gateway eth1 (10.88.0.1) must NOT inherit eth0's VLAN 20 bridge!
	filteredV20, ok := BuildTopology(resources, TopologyOptions{Now: now, Network: "vmbr0 VLAN 20"})
	if !ok {
		t.Fatal("expected VLAN 20 filtered topology")
	}
	for _, n := range filteredV20.Nodes {
		if strings.Contains(n.ID, "10.88.0.1") {
			t.Errorf("unresolved named gateway eth1 leaked into vmbr0 VLAN 20: %+v", n)
		}
	}

	// 3. Ambiguous directly-connected DNS (VLAN 10 & VLAN 20) must NOT link to isolated VLAN 30 DNS!
	for _, e := range snap.Edges {
		if e.Type == "dns_of" && e.SourceID == "pve:vm:vlan30-only-dns" && e.TargetID == "pve:vm:ambiguous-dns-client" {
			t.Fatalf("ambiguous VLAN 10/20 DNS falsely matched isolated VLAN 30 server: %+v", e)
		}
	}
}

func TestBuildTopology_AstraV15Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 21, 55, 0, 0, time.UTC)
	pveID := "pve:node:pve-v15"

	resources := []Resource{
		// 1. Proxmox host with vmbr0 + router VM on untagged vmbr0: filtering by exact
		//    bridge ID "bridge:cluster:cluster-v15:vmbr0:0" must retain BOTH endpoints and edge.
		{
			ID:      pveID,
			Type:    ResourceTypeAgent,
			Name:    "pve-v15",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-v15", ClusterID: "cluster-v15"},
			Agent: &AgentData{
				Hostname: "pve-v15",
				NetworkInterfaces: []NetworkInterface{
					{Name: "vmbr0", Addresses: []string{"192.168.1.10/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "vmbr0"}},
			},
		},
		{
			ID:       "pve:vm:vmbr0-router-v15",
			Type:     ResourceTypeVM,
			Name:     "vmbr0-router-v15",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v15",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:15:00:00:00:01", Bridge: "vmbr0", VLAN: 0, Addresses: []string{"192.168.1.1"}},
				},
			},
		},
		// 2. Disjoint multi-VLAN candidate sets ({10,20} vs {30,40}) reporting the same
		//    gateway and DNS IP 10.66.0.1 through unnamed routes must receive DISTINCT
		//    synthetic gateways and DNS edges (never collapsing).
		{
			ID:       "pve:vm:pair-10-20",
			Type:     ResourceTypeVM,
			Name:     "pair-10-20",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v15",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 10},
					{Name: "net1", Bridge: "vmbr0", VLAN: 20},
				},
			},
			Agent: &AgentData{
				Hostname:        "pair-10-20",
				DefaultGateways: []NetworkGateway{{Address: "10.66.0.1"}},
				DNSServers:      []string{"10.66.0.1"},
			},
		},
		{
			ID:       "pve:vm:pair-30-40",
			Type:     ResourceTypeVM,
			Name:     "pair-30-40",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v15",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 30},
					{Name: "net1", Bridge: "vmbr0", VLAN: 40},
				},
			},
			Agent: &AgentData{
				Hostname:        "pair-30-40",
				DefaultGateways: []NetworkGateway{{Address: "10.66.0.1"}},
				DNSServers:      []string{"10.66.0.1"},
			},
		},
		// 3. Unresolved named gateway interface eth9 when TWO site owners report 10.77.0.1
		//    (one on VLAN 30, one with no recorded bridge): must NOT guess the non-bridge
		//    owner; must fall back to a synthetic gateway.
		{
			ID:       "pve:vm:owner-v30",
			Type:     ResourceTypeVM,
			Name:     "owner-v30",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v15",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 30, Addresses: []string{"10.77.0.1"}},
				},
			},
		},
		{
			ID:       "pve:vm:owner-unbridged",
			Type:     ResourceTypeVM,
			Name:     "owner-unbridged",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Identity: ResourceIdentity{IPAddresses: []string{"10.77.0.1"}},
			Proxmox:  &ProxmoxData{ClusterID: "cluster-v15"},
		},
		{
			ID:       "pve:vm:unresolved-eth9-client",
			Type:     ResourceTypeVM,
			Name:     "unresolved-eth9-client",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox:  &ProxmoxData{ClusterID: "cluster-v15"},
			Agent: &AgentData{
				Hostname:        "unresolved-eth9-client",
				DefaultGateways: []NetworkGateway{{Address: "10.77.0.1", Interface: "eth9"}},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	// 1. Exact untagged bridge filter retains pve-v15, vmbr0-router-v15, and gateway_of edge.
	filtered, ok := BuildTopology(resources, TopologyOptions{Now: now, Network: "bridge:cluster:cluster-v15:vmbr0:0"})
	if !ok {
		t.Fatal("expected vmbr0:0 filtered topology")
	}
	fNodes := make(map[string]bool, len(filtered.Nodes))
	for _, n := range filtered.Nodes {
		fNodes[n.ID] = true
	}
	if !fNodes[pveID] || !fNodes["pve:vm:vmbr0-router-v15"] {
		t.Fatalf("vmbr0:0 filtered nodes missing host (%v) or router (%v)", fNodes[pveID], fNodes["pve:vm:vmbr0-router-v15"])
	}
	foundBridgeGWEdge := false
	for _, e := range filtered.Edges {
		if e.Type == "gateway_of" && e.SourceID == "pve:vm:vmbr0-router-v15" && e.TargetID == pveID {
			foundBridgeGWEdge = true
		}
	}
	if !foundBridgeGWEdge {
		t.Error("vmbr0:0 filtered topology dropped pve-v15 <- vmbr0-router-v15 gateway_of edge")
	}

	// 2. Disjoint multi-VLAN candidate sets ({10,20} vs {30,40}) get distinct synthetic gateways & DNS sources.
	gwByTarget := make(map[string]string)
	dnsByTarget := make(map[string]string)
	for _, e := range snap.Edges {
		if e.Type == "gateway_of" {
			gwByTarget[e.TargetID] = e.SourceID
		}
		if e.Type == "dns_of" {
			dnsByTarget[e.TargetID] = e.SourceID
		}
	}
	gw1020 := gwByTarget["pve:vm:pair-10-20"]
	gw3040 := gwByTarget["pve:vm:pair-30-40"]
	if gw1020 == "" || gw3040 == "" || gw1020 == gw3040 {
		t.Errorf("disjoint multi-VLAN synthetic gateways collapsed: pair-10-20=%q pair-30-40=%q", gw1020, gw3040)
	}
	if dnsByTarget["pve:vm:pair-10-20"] != gw1020 || dnsByTarget["pve:vm:pair-30-40"] != gw3040 {
		t.Errorf("multi-VLAN DNS fallback mismatched gateways: dns1020=%q dns3040=%q", dnsByTarget["pve:vm:pair-10-20"], dnsByTarget["pve:vm:pair-30-40"])
	}

	// 3. Unresolved named eth9 with two site owners (VLAN 30 + unbridged) must stay synthetic.
	eth9GW := gwByTarget["pve:vm:unresolved-eth9-client"]
	if !strings.HasPrefix(eth9GW, "gateway:") {
		t.Errorf("unresolved eth9 guessed monitored owner %q instead of synthetic gateway", eth9GW)
	}
}

func TestBuildTopology_AstraV16Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 22, 0, 0, 0, time.UTC)
	pveID := "pve:node:pve-v16"

	resources := []Resource{
		// 1. Host on 192.168.10.10/24 reporting unmonitored gateway 192.168.10.1 on eth0:
		//    filtering by exact subnet ID must retain host, synthetic gateway, and gateway_of edge.
		{
			ID:      pveID,
			Type:    ResourceTypeAgent,
			Name:    "pve-v16",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-v16", ClusterID: "cluster-v16"},
			Agent: &AgentData{
				Hostname: "pve-v16",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", Addresses: []string{"192.168.10.10/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.10.1", Interface: "eth0"}},
			},
		},
		// 2. Client with one VLAN 10 NIC + one unbridged NIC reporting an UNNAMED default
		//    route to 10.50.0.1 while routers on BOTH VLAN 10 and unbridged network own 10.50.0.1:
		//    must NOT falsely prefer the VLAN 10 router.
		{
			ID:       "pve:vm:router-vlan10",
			Type:     ResourceTypeVM,
			Name:     "router-vlan10",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v16",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 10, Addresses: []string{"10.50.0.1"}},
				},
			},
		},
		{
			ID:       "pve:vm:router-unbridged",
			Type:     ResourceTypeVM,
			Name:     "router-unbridged",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox:  &ProxmoxData{ClusterID: "cluster-v16"},
			Agent: &AgentData{
				Hostname: "router-unbridged",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", Addresses: []string{"10.50.0.1/24"}},
				},
			},
		},
		{
			ID:       "pve:vm:unnamed-multihomed",
			Type:     ResourceTypeVM,
			Name:     "unnamed-multihomed",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v16",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:16:00:00:00:10", Bridge: "vmbr0", VLAN: 10},
				},
			},
			Agent: &AgentData{
				Hostname: "unnamed-multihomed",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:16:00:00:00:10", Addresses: []string{"10.50.0.10/24"}},
					{Name: "eth1", MAC: "aa:16:00:00:00:11", Addresses: []string{"10.50.0.11/24"}},
				},
				// Unnamed default route: both router-vlan10 and router-unbridged fit.
				DefaultGateways: []NetworkGateway{{Address: "10.50.0.1"}},
			},
		},
		// 3. Routed cross-VLAN DNS: client on VLAN 10 (10.10.0.10/24) using sole monitored
		//    DNS server 10.20.0.53 on VLAN 20 (routed via default gateway 10.10.0.1), plus
		//    ambiguous off-subnet DNS 10.30.0.53 owned by two servers in the site.
		{
			ID:       "pve:vm:dns-vlan20-sole",
			Type:     ResourceTypeVM,
			Name:     "dns-vlan20-sole",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v16",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 20, Addresses: []string{"10.20.0.53"}},
				},
			},
		},
		{
			ID:       "pve:vm:dns-dup-1",
			Type:     ResourceTypeVM,
			Name:     "dns-dup-1",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v16",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 20, Addresses: []string{"10.30.0.53"}},
				},
			},
		},
		{
			ID:       "pve:vm:dns-dup-2",
			Type:     ResourceTypeVM,
			Name:     "dns-dup-2",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v16",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 30, Addresses: []string{"10.30.0.53"}},
				},
			},
		},
		{
			ID:       "pve:vm:vlan10-routed-dns-client",
			Type:     ResourceTypeVM,
			Name:     "vlan10-routed-dns-client",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v16",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:16:00:00:00:20", Bridge: "vmbr0", VLAN: 10},
				},
			},
			Agent: &AgentData{
				Hostname: "vlan10-routed-dns-client",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:16:00:00:00:20", Addresses: []string{"10.10.0.10/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "10.10.0.1", Interface: "eth0"}},
				DNSServers:      []string{"10.20.0.53", "10.30.0.53"},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	// 1. Exact subnet filter keeps pve-v16, its synthetic gateway, and the gateway_of edge.
	filteredSub, ok := BuildTopology(resources, TopologyOptions{Now: now, Network: "net:cluster:cluster-v16:192.168.10.0/24"})
	if !ok {
		t.Fatal("expected subnet filtered topology")
	}
	subNodes := make(map[string]bool, len(filteredSub.Nodes))
	for _, n := range filteredSub.Nodes {
		subNodes[n.ID] = true
	}
	expectedSubGW := "gateway:cluster:cluster-v16:192.168.10.1"
	if !subNodes[pveID] || !subNodes[expectedSubGW] {
		t.Fatalf("subnet filter missing host (%v) or synthetic gateway %s (%v)", subNodes[pveID], expectedSubGW, subNodes[expectedSubGW])
	}
	foundSubGWEdge := false
	for _, e := range filteredSub.Edges {
		if e.Type == "gateway_of" && e.SourceID == expectedSubGW && e.TargetID == pveID {
			foundSubGWEdge = true
		}
	}
	if !foundSubGWEdge {
		t.Error("subnet filter dropped synthetic gateway_of edge")
	}

	// 2. Unnamed multihomed client must NOT pick router-vlan10 or router-unbridged when both fit,
	//    and MUST retain a synthetic gateway_of edge.
	foundUnnamedSynth := false
	for _, e := range snap.Edges {
		if e.Type == "gateway_of" && e.TargetID == "pve:vm:unnamed-multihomed" {
			if e.SourceID == "pve:vm:router-vlan10" || e.SourceID == "pve:vm:router-unbridged" {
				t.Errorf("unnamed multihomed route guessed monitored router %q when both fit", e.SourceID)
			}
			if strings.HasPrefix(e.SourceID, "gateway:") {
				foundUnnamedSynth = true
			}
		}
	}
	if !foundUnnamedSynth {
		t.Error("expected synthetic gateway_of edge for unnamed-multihomed client")
	}

	// 3. Routed cross-VLAN DNS resolves to sole monitored dns-vlan20-sole, while ambiguous 10.30.0.53 emits no dns_of.
	foundRoutedDNS := false
	for _, e := range snap.Edges {
		if e.Type == "dns_of" && e.TargetID == "pve:vm:vlan10-routed-dns-client" {
			if e.SourceID == "pve:vm:dns-vlan20-sole" {
				foundRoutedDNS = true
			}
			if e.SourceID == "pve:vm:dns-dup-1" || e.SourceID == "pve:vm:dns-dup-2" {
				t.Errorf("ambiguous off-subnet DNS guessed %q", e.SourceID)
			}
		}
	}
	if !foundRoutedDNS {
		t.Error("routed cross-VLAN DNS client lost dns_of edge to sole monitored dns-vlan20-sole")
	}
}

func TestBuildTopology_AstraV17Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 22, 10, 0, 0, time.UTC)
	pveID := "pve:node:pve-v17"

	resources := []Resource{
		// 1. Two hosts on the same /24 (192.168.60.0/24) using the same unmonitored
		//    gateway 192.168.60.1: host-unnamed omits Interface (sorts first), host-named
		//    names eth0. Exact subnet filter must retain BOTH hosts, gateway, and both edges.
		{
			ID:      "pve:node:host-unnamed",
			Type:    ResourceTypeAgent,
			Name:    "host-unnamed",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "host-unnamed", ClusterID: "cluster-v17"},
			Agent: &AgentData{
				Hostname:          "host-unnamed",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"192.168.60.10/24"}}},
				DefaultGateways:   []NetworkGateway{{Address: "192.168.60.1"}},
			},
		},
		{
			ID:      "pve:node:host-named",
			Type:    ResourceTypeAgent,
			Name:    "host-named",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "host-named", ClusterID: "cluster-v17"},
			Agent: &AgentData{
				Hostname:          "host-named",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"192.168.60.11/24"}}},
				DefaultGateways:   []NetworkGateway{{Address: "192.168.60.1", Interface: "eth0"}},
			},
		},
		// 2. Proxmox host reporting 192.168.61.10/24 on vmbr0 with unmonitored gateway
		//    192.168.61.1 (with a guest attached to untagged vmbr0 so the bridge exists):
		//    filtering by EITHER the bridge ID OR the exact /24 subnet ID must keep the gateway!
		{
			ID:      pveID,
			Type:    ResourceTypeAgent,
			Name:    "pve-v17",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-v17", ClusterID: "cluster-v17"},
			Agent: &AgentData{
				Hostname:          "pve-v17",
				NetworkInterfaces: []NetworkInterface{{Name: "vmbr0", Addresses: []string{"192.168.61.10/24"}}},
				DefaultGateways:   []NetworkGateway{{Address: "192.168.61.1", Interface: "vmbr0"}},
			},
		},
		{
			ID:       "pve:vm:vmbr0-guest",
			Type:     ResourceTypeVM,
			Name:     "vmbr0-guest",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v17",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 0, Addresses: []string{"192.168.61.20"}},
				},
			},
		},
		// 3. Unnamed client with VLAN 10 NIC + unbridged NIC; next hop 10.62.0.1 is owned
		//    by an unbridged router AND a second router isolated on VLAN 30: must select
		//    the sole compatible unbridged router!
		{
			ID:       "pve:vm:router-unbridged-v17",
			Type:     ResourceTypeVM,
			Name:     "router-unbridged-v17",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox:  &ProxmoxData{ClusterID: "cluster-v17"},
			Agent: &AgentData{
				Hostname:          "router-unbridged-v17",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"10.62.0.1/24"}}},
			},
		},
		{
			ID:       "pve:vm:router-vlan30-v17",
			Type:     ResourceTypeVM,
			Name:     "router-vlan30-v17",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v17",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 30, Addresses: []string{"10.62.0.1"}},
				},
			},
		},
		{
			ID:       "pve:vm:unnamed-compat-client",
			Type:     ResourceTypeVM,
			Name:     "unnamed-compat-client",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v17",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:17:00:00:00:10", Bridge: "vmbr0", VLAN: 10},
				},
			},
			Agent: &AgentData{
				Hostname: "unnamed-compat-client",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:17:00:00:00:10", Addresses: []string{"10.62.10.5/24"}},
					{Name: "eth1", MAC: "aa:17:00:00:00:11", Addresses: []string{"10.62.0.5/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "10.62.0.1"}},
			},
		},
		// 4. Ambiguous routed DNS 10.63.0.53 (owned by two servers) PLUS a third client
		//    reporting 10.63.0.53 as its gateway through an unresolved named interface
		//    (which creates gateway:cluster:cluster-v17:10.63.0.53): routed DNS client
		//    MUST emit ZERO dns_of edges for 10.63.0.53!
		{
			ID:       "pve:vm:dns-a-v17",
			Type:     ResourceTypeVM,
			Name:     "dns-a-v17",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID:         "cluster-v17",
				NetworkInterfaces: []NetworkInterface{{Name: "net0", Bridge: "vmbr0", VLAN: 20, Addresses: []string{"10.63.0.53"}}},
			},
		},
		{
			ID:       "pve:vm:dns-b-v17",
			Type:     ResourceTypeVM,
			Name:     "dns-b-v17",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID:         "cluster-v17",
				NetworkInterfaces: []NetworkInterface{{Name: "net0", Bridge: "vmbr0", VLAN: 30, Addresses: []string{"10.63.0.53"}}},
			},
		},
		{
			ID:       "pve:vm:unresolved-gw-on-dns-ip",
			Type:     ResourceTypeVM,
			Name:     "unresolved-gw-on-dns-ip",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox:  &ProxmoxData{ClusterID: "cluster-v17"},
			Agent: &AgentData{
				Hostname:        "unresolved-gw-on-dns-ip",
				DefaultGateways: []NetworkGateway{{Address: "10.63.0.53", Interface: "eth9"}},
			},
		},
		{
			ID:       "pve:vm:routed-ambig-dns-client",
			Type:     ResourceTypeVM,
			Name:     "routed-ambig-dns-client",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID:         "cluster-v17",
				NetworkInterfaces: []NetworkInterface{{Name: "net0", MAC: "aa:17:00:00:00:40", Bridge: "vmbr0", VLAN: 10}},
			},
			Agent: &AgentData{
				Hostname:          "routed-ambig-dns-client",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", MAC: "aa:17:00:00:00:40", Addresses: []string{"10.10.0.40/24"}}},
				DefaultGateways:   []NetworkGateway{{Address: "10.10.0.1", Interface: "eth0"}},
				DNSServers:        []string{"10.63.0.53"},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	// 1. Two-client /24 filter retains gateway + BOTH host edges.
	f60, ok := BuildTopology(resources, TopologyOptions{Now: now, Network: "net:cluster:cluster-v17:192.168.60.0/24"})
	if !ok {
		t.Fatal("expected 192.168.60.0/24 filtered topology")
	}
	gw60 := "gateway:cluster:cluster-v17:192.168.60.1"
	var gotUnnamedEdge, gotNamedEdge bool
	for _, e := range f60.Edges {
		if e.Type == "gateway_of" && e.SourceID == gw60 && e.TargetID == "pve:node:host-unnamed" {
			gotUnnamedEdge = true
		}
		if e.Type == "gateway_of" && e.SourceID == gw60 && e.TargetID == "pve:node:host-named" {
			gotNamedEdge = true
		}
	}
	if !gotUnnamedEdge || !gotNamedEdge {
		t.Errorf("192.168.60.0/24 filter lost gateway_of edges: unnamed=%v named=%v", gotUnnamedEdge, gotNamedEdge)
	}

	// 2. Proxmox host vmbr0 unmonitored gateway survives BOTH bridge filter AND exact /24 subnet filter.
	gw61 := "gateway:bridge:cluster:cluster-v17:vmbr0:0:192.168.61.1"
	for _, netFilter := range []string{"bridge:cluster:cluster-v17:vmbr0:0", "net:cluster:cluster-v17:192.168.61.0/24"} {
		f, ok := BuildTopology(resources, TopologyOptions{Now: now, Network: netFilter})
		if !ok {
			t.Fatalf("expected filtered topology for %s", netFilter)
		}
		found := false
		for _, e := range f.Edges {
			if e.Type == "gateway_of" && e.SourceID == gw61 && e.TargetID == pveID {
				found = true
			}
		}
		if !found {
			t.Errorf("filter %s dropped pve-v17 <- %s gateway_of edge", netFilter, gw61)
		}
	}

	// 3. Unnamed multihomed client picks sole compatible unbridged router despite excluded VLAN 30 router.
	foundCompatRouter := false
	for _, e := range snap.Edges {
		if e.Type == "gateway_of" && e.TargetID == "pve:vm:unnamed-compat-client" {
			if e.SourceID == "pve:vm:router-unbridged-v17" {
				foundCompatRouter = true
			} else {
				t.Errorf("unnamed-compat-client picked unexpected gateway %q", e.SourceID)
			}
		}
	}
	if !foundCompatRouter {
		t.Error("unnamed-compat-client failed to select sole compatible router-unbridged-v17")
	}

	// 4. Ambiguous routed DNS 10.63.0.53 emits ZERO dns_of edges (never reuses unrelated synthetic gateway).
	for _, e := range snap.Edges {
		if e.Type == "dns_of" && e.TargetID == "pve:vm:routed-ambig-dns-client" {
			t.Fatalf("ambiguous routed DNS emitted false dns_of edge: %+v", e)
		}
	}
}

func TestBuildTopology_AstraV18Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 22, 15, 0, 0, time.UTC)

	resources := []Resource{
		// 1. Single scoped host on 192.168.70.10/24 with UNNAMED default route AND DNS
		//    both set to unmonitored 192.168.70.1: BOTH gateway_of and dns_of must
		//    originate at the same synthetic gateway node!
		{
			ID:      "pve:node:unnamed-gw-dns",
			Type:    ResourceTypeAgent,
			Name:    "unnamed-gw-dns",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "unnamed-gw-dns", ClusterID: "cluster-v18"},
			Agent: &AgentData{
				Hostname:          "unnamed-gw-dns",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"192.168.70.10/24"}}},
				DefaultGateways:   []NetworkGateway{{Address: "192.168.70.1"}},
				DNSServers:        []string{"192.168.70.1"},
			},
		},
		// 2. Two named unbridged clients in the same site sharing unmonitored gateway
		//    192.168.71.1, one reporting /24 and the other /25: BOTH verified subnet IDs
		//    must be attached to the synthetic gateway so filtering by EITHER exact subnet
		//    retains that client's gateway_of edge!
		{
			ID:      "pve:node:sub24-client",
			Type:    ResourceTypeAgent,
			Name:    "sub24-client",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "sub24-client", ClusterID: "cluster-v18"},
			Agent: &AgentData{
				Hostname:          "sub24-client",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"192.168.71.10/24"}}},
				DefaultGateways:   []NetworkGateway{{Address: "192.168.71.1", Interface: "eth0"}},
			},
		},
		{
			ID:      "pve:node:sub25-client",
			Type:    ResourceTypeAgent,
			Name:    "sub25-client",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "sub25-client", ClusterID: "cluster-v18"},
			Agent: &AgentData{
				Hostname:          "sub25-client",
				NetworkInterfaces: []NetworkInterface{{Name: "eth0", Addresses: []string{"192.168.71.20/25"}}},
				DefaultGateways:   []NetworkGateway{{Address: "192.168.71.1", Interface: "eth0"}},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	// 1. Unnamed default route + same-IP DNS share the same synthetic gateway node.
	expectedGW70 := "gateway:cluster:cluster-v18:192.168.70.1"
	var gotGW70, gotDNS70 bool
	for _, e := range snap.Edges {
		if e.TargetID == "pve:node:unnamed-gw-dns" && e.SourceID == expectedGW70 {
			if e.Type == "gateway_of" {
				gotGW70 = true
			}
			if e.Type == "dns_of" {
				gotDNS70 = true
			}
		}
	}
	if !gotGW70 || !gotDNS70 {
		t.Errorf("unnamed-gw-dns expected both gateway_of (%v) and dns_of (%v) from %s", gotGW70, gotDNS70, expectedGW70)
	}

	// 2. Both /24 and /25 exact subnet filters retain their client's gateway_of edge.
	expectedGW71 := "gateway:cluster:cluster-v18:192.168.71.1"
	for _, tc := range []struct {
		netFilter string
		clientID  string
	}{
		{"net:cluster:cluster-v18:192.168.71.0/24", "pve:node:sub24-client"},
		{"net:cluster:cluster-v18:192.168.71.0/25", "pve:node:sub25-client"},
	} {
		f, ok := BuildTopology(resources, TopologyOptions{Now: now, Network: tc.netFilter})
		if !ok {
			t.Fatalf("expected filtered topology for %s", tc.netFilter)
		}
		found := false
		for _, e := range f.Edges {
			if e.Type == "gateway_of" && e.SourceID == expectedGW71 && e.TargetID == tc.clientID {
				found = true
			}
		}
		if !found {
			t.Errorf("filter %s dropped %s <- %s gateway_of edge", tc.netFilter, tc.clientID, expectedGW71)
		}
	}
}

func TestBuildTopology_AstraV19Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 22, 20, 0, 0, time.UTC)
	pveID := "pve:node:pve-v19"

	resources := []Resource{
		{
			ID:      pveID,
			Type:    ResourceTypeAgent,
			Name:    "pve-v19",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "pve-v19", ClusterID: "cluster-v19"},
		},
		// 1. VLAN 20 client reporting 192.168.1.1 as BOTH gateway and DNS while the
		//    site's sole monitored owner of 192.168.1.1 is on isolated VLAN 10:
		//    VLAN 20 client must get BOTH gateway_of and dns_of from its VLAN 20
		//    synthetic gateway, and NEITHER edge from the VLAN 10 router!
		{
			ID:       "pve:vm:router-vlan10-v19",
			Type:     ResourceTypeVM,
			Name:     "router-vlan10-v19",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v19",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", Bridge: "vmbr0", VLAN: 10, Addresses: []string{"192.168.1.1"}},
				},
			},
		},
		{
			ID:       "pve:vm:vlan20-gw-dns-client",
			Type:     ResourceTypeVM,
			Name:     "vlan20-gw-dns-client",
			Status:   StatusOnline,
			ParentID: strPtr(pveID),
			Proxmox: &ProxmoxData{
				ClusterID: "cluster-v19",
				NetworkInterfaces: []NetworkInterface{
					{Name: "net0", MAC: "aa:19:00:00:00:20", Bridge: "vmbr0", VLAN: 20},
				},
			},
			Agent: &AgentData{
				Hostname: "vlan20-gw-dns-client",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:19:00:00:00:20", Addresses: []string{"192.168.1.20/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "eth0"}},
				DNSServers:      []string{"192.168.1.1"},
			},
		},
		// 2. Single interface eth0 carrying nested prefixes /24 and /25 with unnamed
		//    gateway 192.168.71.1: longest-prefix /25 must be preserved so an exact
		//    /25 filter keeps the synthetic gateway and gateway_of edge!
		{
			ID:      "pve:node:nested-prefix-host",
			Type:    ResourceTypeAgent,
			Name:    "nested-prefix-host",
			Status:  StatusOnline,
			Proxmox: &ProxmoxData{NodeName: "nested-prefix-host", ClusterID: "cluster-v19"},
			Agent: &AgentData{
				Hostname: "nested-prefix-host",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", Addresses: []string{"192.168.71.150/24", "192.168.71.20/25"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.71.1"}},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	// 1. VLAN 20 client gets BOTH gateway_of and dns_of from VLAN 20 synthetic gateway, neither from VLAN 10 router.
	expectedV20GW := "gateway:bridge:cluster:cluster-v19:vmbr0:20:192.168.1.1"
	var gotV20GW, gotV20DNS bool
	for _, e := range snap.Edges {
		if e.TargetID == "pve:vm:vlan20-gw-dns-client" {
			if e.SourceID == "pve:vm:router-vlan10-v19" {
				t.Fatalf("vlan20 client received %s from isolated VLAN 10 router: %+v", e.Type, e)
			}
			if e.SourceID == expectedV20GW && e.Type == "gateway_of" {
				gotV20GW = true
			}
			if e.SourceID == expectedV20GW && e.Type == "dns_of" {
				gotV20DNS = true
			}
		}
	}
	if !gotV20GW || !gotV20DNS {
		t.Errorf("vlan20-gw-dns-client expected both gateway_of (%v) and dns_of (%v) from %s", gotV20GW, gotV20DNS, expectedV20GW)
	}

	// 2. Exact /25 subnet filter retains nested-prefix-host's synthetic gateway and gateway_of edge.
	f25, ok := BuildTopology(resources, TopologyOptions{Now: now, Network: "net:cluster:cluster-v19:192.168.71.0/25"})
	if !ok {
		t.Fatal("expected /25 filtered topology")
	}
	expectedNestedGW := "gateway:cluster:cluster-v19:192.168.71.1"
	foundNestedEdge := false
	for _, e := range f25.Edges {
		if e.Type == "gateway_of" && e.SourceID == expectedNestedGW && e.TargetID == "pve:node:nested-prefix-host" {
			foundNestedEdge = true
		}
	}
	if !foundNestedEdge {
		t.Error("exact /25 filter dropped nested-prefix-host <- synthetic gateway_of edge")
	}
}

func TestBuildTopology_AstraV20Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 22, 30, 0, 0, time.UTC)

	// 1. Anonymization must map unexpected node.Status, node.Type, network.Kind,
	//    edge.Type/Direction/EvidenceKind, and exposure.Kind to fixed labels so
	//    hostnames/secrets never survive in anonymized output.
	leakSecret := "secret-db-01.corp.internal"
	anonResources := []Resource{
		{
			ID:     "host:anon-a",
			Type:   ResourceTypeAgent,
			Name:   "anon-a",
			Status: ResourceStatus("custom-status-" + leakSecret),
			Agent:  &AgentData{Hostname: "anon-a"},
			Relationships: []ResourceRelationship{
				{
					SourceID: "host:anon-a",
					TargetID: "host:anon-b",
					Type:     RelationshipType("custom_rel_" + leakSecret),
					Active:   true,
				},
			},
		},
		{
			ID:     "host:anon-b",
			Type:   ResourceTypeAgent,
			Name:   "anon-b",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "anon-b"},
		},
	}
	anonSnap, ok := BuildTopology(anonResources, TopologyOptions{Now: now, Anonymize: true})
	if !ok {
		t.Fatal("expected anonymized topology")
	}
	rawAnon, err := json.Marshal(anonSnap)
	if err != nil {
		t.Fatalf("marshal anonymized topology: %v", err)
	}
	if strings.Contains(string(rawAnon), leakSecret) {
		t.Fatalf("anonymized topology leaked unexpected status/edgeType: %s", string(rawAnon))
	}
	var foundUnknownStatus, foundFallbackEdge bool
	for _, n := range anonSnap.Nodes {
		if n.Status == "unknown" {
			foundUnknownStatus = true
		}
	}
	for _, e := range anonSnap.Edges {
		if e.Type == "related_to" {
			foundFallbackEdge = true
		}
	}
	if !foundUnknownStatus || !foundFallbackEdge {
		t.Errorf("expected fixed anonymization fallbacks: status=%v edge=%v", foundUnknownStatus, foundFallbackEdge)
	}
	directAnon := anonymizeTopologySnapshot(TopologySnapshot{
		Networks: []TopologyNetwork{{ID: "n1", Label: "N1", Kind: "kind-" + leakSecret}},
		Nodes:    []TopologyNode{{ID: "a", Name: "A", Type: "type-" + leakSecret, Platform: "plat-" + leakSecret, Status: "stat-" + leakSecret}},
		Edges:    []TopologyEdge{{ID: "e1", SourceID: "a", TargetID: "a", Type: "rel-" + leakSecret, Direction: "dir-" + leakSecret, EvidenceKind: "ev-" + leakSecret}},
		Exposed:  []TopologyExposure{{ResourceID: "a", ResourceName: "A", Kind: "exp-" + leakSecret}},
	})
	rawDirect, err := json.Marshal(directAnon)
	if err != nil {
		t.Fatalf("marshal direct anonymized topology: %v", err)
	}
	if strings.Contains(string(rawDirect), leakSecret) {
		t.Fatalf("direct anonymization leaked secret: %s", string(rawDirect))
	}
	if directAnon.Nodes[0].Type != "unknown" || directAnon.Nodes[0].Status != "unknown" ||
		directAnon.Networks[0].Kind != "unknown" || directAnon.Edges[0].Type != "related_to" ||
		directAnon.Edges[0].Direction != "directed" || directAnon.Edges[0].EvidenceKind != TopologyEvidenceInferred ||
		directAnon.Exposed[0].Kind != "unknown" {
		t.Errorf("unexpected direct anonymization fallback values: %+v", directAnon)
	}

	// 2. Multi-portgroup VMware guest with an unattributed guest IP must NOT win
	//    an exact gateway/DNS match on either port group, while a single-portgroup
	//    VMware guest and an explicitly attributed owner still resolve cleanly.
	vmwHostID := "vmware:host:esxi-v20"
	vmwResources := []Resource{
		{
			ID:     vmwHostID,
			Type:   ResourceTypeAgent,
			Name:   "esxi-v20",
			Status: StatusOnline,
			VMware: &VMwareData{ConnectionID: "vc-v20"},
		},
		{
			ID:       "vmware:vm:dual-pg-unattributed",
			Type:     ResourceTypeVM,
			Name:     "dual-pg-unattributed",
			Status:   StatusOnline,
			ParentID: strPtr(vmwHostID),
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.1.1"}},
			VMware: &VMwareData{
				ConnectionID: "vc-v20",
				NetworkAdapters: []VMwareNetworkAdapterData{
					{NetworkName: "pg-vlan10", MACAddress: "aa:20:00:00:01:10"},
					{NetworkName: "pg-vlan20", MACAddress: "aa:20:00:00:01:20"},
				},
			},
		},
		{
			ID:       "vmware:vm:client-pg10",
			Type:     ResourceTypeVM,
			Name:     "client-pg10",
			Status:   StatusOnline,
			ParentID: strPtr(vmwHostID),
			VMware: &VMwareData{
				ConnectionID: "vc-v20",
				NetworkAdapters: []VMwareNetworkAdapterData{
					{NetworkName: "pg-vlan10", MACAddress: "aa:20:00:00:02:10"},
				},
			},
			Agent: &AgentData{
				Hostname: "client-pg10",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:20:00:00:02:10", Addresses: []string{"192.168.1.10/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "eth0"}},
				DNSServers:      []string{"192.168.1.1"},
			},
		},
		{
			ID:       "vmware:vm:client-pg20",
			Type:     ResourceTypeVM,
			Name:     "client-pg20",
			Status:   StatusOnline,
			ParentID: strPtr(vmwHostID),
			VMware: &VMwareData{
				ConnectionID: "vc-v20",
				NetworkAdapters: []VMwareNetworkAdapterData{
					{NetworkName: "pg-vlan20", MACAddress: "aa:20:00:00:02:20"},
				},
			},
			Agent: &AgentData{
				Hostname: "client-pg20",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:20:00:00:02:20", Addresses: []string{"192.168.1.20/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.1.1", Interface: "eth0"}},
				DNSServers:      []string{"192.168.1.1"},
			},
		},
		{
			ID:       "vmware:vm:single-pg-router30",
			Type:     ResourceTypeVM,
			Name:     "single-pg-router30",
			Status:   StatusOnline,
			ParentID: strPtr(vmwHostID),
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.30.1"}},
			VMware: &VMwareData{
				ConnectionID: "vc-v20",
				NetworkAdapters: []VMwareNetworkAdapterData{
					{NetworkName: "pg-vlan30", MACAddress: "aa:20:00:00:03:01"},
				},
			},
		},
		{
			ID:       "vmware:vm:client-pg30",
			Type:     ResourceTypeVM,
			Name:     "client-pg30",
			Status:   StatusOnline,
			ParentID: strPtr(vmwHostID),
			VMware: &VMwareData{
				ConnectionID: "vc-v20",
				NetworkAdapters: []VMwareNetworkAdapterData{
					{NetworkName: "pg-vlan30", MACAddress: "aa:20:00:00:03:30"},
				},
			},
			Agent: &AgentData{
				Hostname: "client-pg30",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:20:00:00:03:30", Addresses: []string{"192.168.30.30/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.30.1", Interface: "eth0"}},
				DNSServers:      []string{"192.168.30.1"},
			},
		},
	}
	vmwSnap, ok := BuildTopology(vmwResources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected vmware topology")
	}
	var gotSinglePG30GW, gotSinglePG30DNS bool
	for _, e := range vmwSnap.Edges {
		if e.SourceID == "vmware:vm:dual-pg-unattributed" && (e.Type == "gateway_of" || e.Type == "dns_of") {
			t.Fatalf("multi-portgroup VMware VM with unattributed IP falsely won %s edge: %+v", e.Type, e)
		}
		if e.SourceID == "vmware:vm:single-pg-router30" && e.TargetID == "vmware:vm:client-pg30" {
			if e.Type == "gateway_of" {
				gotSinglePG30GW = true
			}
			if e.Type == "dns_of" {
				gotSinglePG30DNS = true
			}
		}
	}
	if !gotSinglePG30GW || !gotSinglePG30DNS {
		t.Errorf("single-portgroup VMware router expected gateway_of (%v) and dns_of (%v)", gotSinglePG30GW, gotSinglePG30DNS)
	}

	// 3. Incomplete or syntactically invalid Traefik router rules must NOT emit
	//    live exposures or exposed_by edges, while valid rules still work.
	dockerHostID := "docker:host:v20"
	traefikResources := []Resource{
		{
			ID:     dockerHostID,
			Type:   ResourceTypeAgent,
			Name:   "docker-v20",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v20"},
		},
		{
			ID:       "docker:container:traefik-v20",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v20",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "traefik:v3.2",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v20"}},
			},
		},
		{
			ID:       "docker:container:malformed-rules",
			Type:     ResourceTypeAppContainer,
			Name:     "malformed-rules",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v20"}},
				Labels: map[string]string{
					"traefik.http.routers.r1.rule": "Host(`dangling-and.example.com`) &&",
					"traefik.http.routers.r2.rule": "Host(`dangling-or.example.com`) ||",
					"traefik.http.routers.r3.rule": "(Host(`unclosed.example.com`)",
					"traefik.http.routers.r4.rule": "Host(`trailing.example.com`) PathPrefix(`/`)",
					"traefik.http.routers.r5.rule": "Host(`bad-regexp.example.com`) && !HostRegexp(`[unclosed`)",
					"traefik.http.routers.r6.rule": "Host(`dangling-not.example.com`) && !",
				},
			},
		},
		{
			ID:       "docker:container:valid-rule",
			Type:     ResourceTypeAppContainer,
			Name:     "valid-rule",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v20"}},
				Labels: map[string]string{
					"traefik.http.routers.ok.rule": "Host(`good.v20.example.com`) && PathPrefix(`/api`)",
				},
			},
		},
	}
	tSnap, ok := BuildTopology(traefikResources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected traefik topology")
	}
	var gotValidExp, gotValidEdge bool
	for _, exp := range tSnap.Exposed {
		if exp.ResourceID == "docker:container:malformed-rules" {
			t.Fatalf("malformed Traefik rule emitted live exposure: %+v", exp)
		}
		if exp.ResourceID == "docker:container:valid-rule" && exp.Kind == "traefik" && len(exp.Hosts) == 1 && exp.Hosts[0] == "good.v20.example.com" {
			gotValidExp = true
		}
	}
	for _, e := range tSnap.Edges {
		if e.SourceID == "docker:container:malformed-rules" && e.Type == string(RelExposedBy) {
			t.Fatalf("malformed Traefik rule emitted exposed_by edge: %+v", e)
		}
		if e.SourceID == "docker:container:valid-rule" && e.TargetID == "docker:container:traefik-v20" && e.Type == string(RelExposedBy) {
			gotValidEdge = true
		}
	}
	if !gotValidExp || !gotValidEdge {
		t.Errorf("valid Traefik rule expected exposure (%v) and exposed_by edge (%v)", gotValidExp, gotValidEdge)
	}
}

func TestBuildTopology_AstraV21Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 22, 40, 0, 0, time.UTC)

	// 1. Traefik non-host matchers with malformed arguments (e.g. PathPrefix(,))
	//    must invalidate the rule and emit neither exposures nor exposed_by edges.
	dockerHostID := "docker:host:v21"
	dockerResources := []Resource{
		{
			ID:     dockerHostID,
			Type:   ResourceTypeAgent,
			Name:   "docker-v21",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v21"},
		},
		{
			ID:       "docker:container:traefik-v21",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v21",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "traefik:v3.2",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v21"}},
			},
		},
		{
			ID:       "docker:container:traefik-bad-matcher",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-bad-matcher",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v21"}},
				Labels: map[string]string{
					"traefik.http.routers.bad1.rule": "Host(`bad-comma.v21.example.com`) && PathPrefix(,)",
					"traefik.http.routers.bad2.rule": "Host(`bad-empty.v21.example.com`) && PathPrefix()",
					"traefik.http.routers.bad3.rule": "Host(`bad-unquoted.v21.example.com`) && PathPrefix(/api)",
				},
			},
		},
		// 3. Caddy site labels without reverse_proxy targeting the container
		//    (caddy.respond or external reverse_proxy) must NOT emit exposed_by;
		//    only sites targeting this container emit exposures/edges.
		{
			ID:       "docker:container:caddy-v21",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-v21",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "lucaslorentz/caddy-docker-proxy:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v21"}},
			},
		},
		{
			ID:       "docker:container:caddy-respond-only",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-respond-only",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "alpine:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v21"}},
				Labels: map[string]string{
					"caddy":         "static.v21.example.com",
					"caddy.respond": "ok 200",
				},
			},
		},
		{
			ID:       "docker:container:caddy-remote-target",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-remote-target",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "alpine:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v21"}},
				Labels: map[string]string{
					"caddy":               "remote.v21.example.com",
					"caddy.reverse_proxy": "10.99.99.99:8080",
				},
			},
		},
		{
			ID:       "docker:container:caddy-mixed-sites",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-mixed-sites",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v21"}},
				Labels: map[string]string{
					"caddy":               "live.v21.example.com",
					"caddy.reverse_proxy": "{{upstreams 8080}}",
					"caddy_0":             "static-alt.v21.example.com",
					"caddy_0.respond":     "ok 200",
				},
			},
		},
	}
	dSnap, ok := BuildTopology(dockerResources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected docker topology")
	}
	var gotMixedCaddyExp, gotMixedCaddyEdge bool
	for _, exp := range dSnap.Exposed {
		switch exp.ResourceID {
		case "docker:container:traefik-bad-matcher", "docker:container:caddy-respond-only", "docker:container:caddy-remote-target":
			t.Fatalf("unexpected live exposure for %s: %+v", exp.ResourceID, exp)
		case "docker:container:caddy-mixed-sites":
			if exp.Kind == "caddy" {
				gotMixedCaddyExp = true
				if len(exp.Hosts) != 1 || exp.Hosts[0] != "live.v21.example.com" {
					t.Errorf("caddy-mixed-sites exposure hosts = %v, want [live.v21.example.com]", exp.Hosts)
				}
			}
		}
	}
	for _, e := range dSnap.Edges {
		if e.Type == string(RelExposedBy) {
			switch e.SourceID {
			case "docker:container:traefik-bad-matcher", "docker:container:caddy-respond-only", "docker:container:caddy-remote-target":
				t.Fatalf("unexpected exposed_by edge for %s: %+v", e.SourceID, e)
			case "docker:container:caddy-mixed-sites":
				if e.TargetID == "docker:container:caddy-v21" {
					gotMixedCaddyEdge = true
					if len(e.Hosts) != 1 || e.Hosts[0] != "live.v21.example.com" {
						t.Errorf("caddy-mixed-sites edge hosts = %v, want [live.v21.example.com]", e.Hosts)
					}
				}
			}
		}
	}
	if !gotMixedCaddyExp || !gotMixedCaddyEdge {
		t.Errorf("caddy-mixed-sites expected exposure (%v) and exposed_by (%v)", gotMixedCaddyExp, gotMixedCaddyEdge)
	}

	// 2. Single-port-group VMware router with an unattributed guest IP plus a
	//    reported loopback/host-local interface (lo, docker0) must still win
	//    monitored gateway_of and dns_of links for clients on its port group.
	esxiID := "vmware:host:esxi-v21"
	vmwResources := []Resource{
		{
			ID:     esxiID,
			Type:   ResourceTypeAgent,
			Name:   "esxi-v21",
			Status: StatusOnline,
			VMware: &VMwareData{ConnectionID: "vc-v21"},
		},
		{
			ID:       "vmware:vm:router-lo-v21",
			Type:     ResourceTypeVM,
			Name:     "router-lo-v21",
			Status:   StatusOnline,
			ParentID: strPtr(esxiID),
			Identity: ResourceIdentity{IPAddresses: []string{"192.168.40.1"}},
			VMware: &VMwareData{
				ConnectionID: "vc-v21",
				NetworkAdapters: []VMwareNetworkAdapterData{
					{NetworkName: "pg-vlan40", MACAddress: "aa:21:00:00:00:01"},
				},
			},
			Agent: &AgentData{
				Hostname: "router-lo-v21",
				NetworkInterfaces: []NetworkInterface{
					{Name: "lo", Addresses: []string{"127.0.0.1/8"}},
					{Name: "docker0", Addresses: []string{"172.17.0.1/16"}},
				},
			},
		},
		{
			ID:       "vmware:vm:client-v21",
			Type:     ResourceTypeVM,
			Name:     "client-v21",
			Status:   StatusOnline,
			ParentID: strPtr(esxiID),
			VMware: &VMwareData{
				ConnectionID: "vc-v21",
				NetworkAdapters: []VMwareNetworkAdapterData{
					{NetworkName: "pg-vlan40", MACAddress: "aa:21:00:00:00:10"},
				},
			},
			Agent: &AgentData{
				Hostname: "client-v21",
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", MAC: "aa:21:00:00:00:10", Addresses: []string{"192.168.40.10/24"}},
				},
				DefaultGateways: []NetworkGateway{{Address: "192.168.40.1", Interface: "eth0"}},
				DNSServers:      []string{"192.168.40.1"},
			},
		},
	}
	vSnap, ok := BuildTopology(vmwResources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected vmware topology")
	}
	var gotGW, gotDNS bool
	for _, e := range vSnap.Edges {
		if e.SourceID == "vmware:vm:router-lo-v21" && e.TargetID == "vmware:vm:client-v21" {
			if e.Type == "gateway_of" {
				gotGW = true
			}
			if e.Type == "dns_of" {
				gotDNS = true
			}
		}
	}
	if !gotGW || !gotDNS {
		t.Errorf("router-lo-v21 expected monitored gateway_of (%v) and dns_of (%v) despite lo/docker0 interfaces", gotGW, gotDNS)
	}
}

func TestBuildTopology_AstraV22Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 22, 50, 0, 0, time.UTC)
	dockerHostID := "docker:host:v22"

	resources := []Resource{
		{
			ID:     dockerHostID,
			Type:   ResourceTypeAgent,
			Name:   "docker-v22",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v22"},
		},
		{
			ID:       "docker:container:caddy-v22",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-v22",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "lucaslorentz/caddy-docker-proxy:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v22", IPv4: "172.18.0.2"}},
			},
		},
		// 1. Caddy app whose bridge IP 172.18.0.5 appears ONLY in Docker.Networks
		//    (not in Identity.IPAddresses) using explicit IP reverse_proxy.
		{
			ID:       "docker:container:caddy-bridge-ip",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-bridge-ip",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v22", IPv4: "172.18.0.5"}},
				Labels: map[string]string{
					"caddy":               "bridge-ip.v22.example.com",
					"caddy.reverse_proxy": "172.18.0.5:8080",
				},
			},
		},
		// 2. Caddy suffix-numbered directive reverse_proxy_0.
		{
			ID:       "docker:container:caddy-suffix-num",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-suffix-num",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v22", IPv4: "172.18.0.6"}},
				Labels: map[string]string{
					"caddy":                 "suffix.v22.example.com",
					"caddy.reverse_proxy_0": "{{upstreams 8080}}",
				},
			},
		},
		{
			ID:       "docker:container:traefik-v22",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v22",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "traefik:v3.2",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v22", IPv4: "172.18.0.3"}},
			},
		},
		// 3. Traefik PathPrefix("api") without leading slash must be rejected.
		{
			ID:       "docker:container:traefik-bad-prefix",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-bad-prefix",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v22"}},
				Labels: map[string]string{
					"traefik.http.routers.bad.rule": `Host("badprefix.v22.example.com") && PathPrefix("api")`,
				},
			},
		},
		// 4. Traefik router targeting api@internal must NOT be attributed to this app,
		//    while a sibling router targeting this container's own service MUST be kept.
		{
			ID:       "docker:container:traefik-mixed-svc",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-mixed-svc",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v22"}},
				Labels: map[string]string{
					"traefik.http.routers.dash.rule":                         `Host("dash.v22.example.com")`,
					"traefik.http.routers.dash.service":                      "api@internal",
					"traefik.http.routers.app.rule":                          `Host("app.v22.example.com") && PathPrefix("/v1")`,
					"traefik.http.routers.app.service":                       "own-svc@docker",
					"traefik.http.services.own-svc.loadbalancer.server.port": "8080",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	var gotBridgeIPExp, gotBridgeIPEdge bool
	var gotSuffixExp, gotSuffixEdge bool
	var gotTraefikOwnExp, gotTraefikOwnEdge bool

	for _, exp := range snap.Exposed {
		switch exp.ResourceID {
		case "docker:container:caddy-bridge-ip":
			if exp.Kind == "caddy" && len(exp.Hosts) == 1 && exp.Hosts[0] == "bridge-ip.v22.example.com" {
				gotBridgeIPExp = true
			}
		case "docker:container:caddy-suffix-num":
			if exp.Kind == "caddy" && len(exp.Hosts) == 1 && exp.Hosts[0] == "suffix.v22.example.com" {
				gotSuffixExp = true
			}
		case "docker:container:traefik-bad-prefix":
			t.Fatalf("PathPrefix without leading slash emitted live exposure: %+v", exp)
		case "docker:container:traefik-mixed-svc":
			if exp.Kind == "traefik" {
				if len(exp.Hosts) != 1 || exp.Hosts[0] != "app.v22.example.com" {
					t.Fatalf("traefik-mixed-svc exposure hosts = %v, want [app.v22.example.com]", exp.Hosts)
				}
				gotTraefikOwnExp = true
			}
		}
	}
	for _, e := range snap.Edges {
		if e.Type != string(RelExposedBy) {
			continue
		}
		switch e.SourceID {
		case "docker:container:caddy-bridge-ip":
			if e.TargetID == "docker:container:caddy-v22" {
				gotBridgeIPEdge = true
			}
		case "docker:container:caddy-suffix-num":
			if e.TargetID == "docker:container:caddy-v22" {
				gotSuffixEdge = true
			}
		case "docker:container:traefik-bad-prefix":
			t.Fatalf("PathPrefix without leading slash emitted exposed_by edge: %+v", e)
		case "docker:container:traefik-mixed-svc":
			if e.TargetID == "docker:container:traefik-v22" {
				if len(e.Hosts) != 1 || e.Hosts[0] != "app.v22.example.com" {
					t.Fatalf("traefik-mixed-svc edge hosts = %v, want [app.v22.example.com]", e.Hosts)
				}
				gotTraefikOwnEdge = true
			}
		}
	}

	if !gotBridgeIPExp || !gotBridgeIPEdge {
		t.Errorf("caddy-bridge-ip expected exposure (%v) and exposed_by (%v)", gotBridgeIPExp, gotBridgeIPEdge)
	}
	if !gotSuffixExp || !gotSuffixEdge {
		t.Errorf("caddy-suffix-num expected exposure (%v) and exposed_by (%v)", gotSuffixExp, gotSuffixEdge)
	}
	if !gotTraefikOwnExp || !gotTraefikOwnEdge {
		t.Errorf("traefik-mixed-svc expected exposure (%v) and exposed_by (%v)", gotTraefikOwnExp, gotTraefikOwnEdge)
	}
}

func TestBuildTopology_AstraV23Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 22, 55, 0, 0, time.UTC)
	dockerHostID := "docker:host:v23"

	resources := []Resource{
		{
			ID:     dockerHostID,
			Type:   ResourceTypeAgent,
			Name:   "docker-v23",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v23"},
		},
		{
			ID:       "docker:container:traefik-v23",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v23",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "traefik:v3.2",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v23"}},
			},
		},
		// 1. Malformed overlapping label "traefik.http.routers.rule" MUST NOT panic
		//    and must preserve the rest of the topology graph.
		{
			ID:       "docker:container:malformed-label-app",
			Type:     ResourceTypeAppContainer,
			Name:     "malformed-label-app",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v23"}},
				Labels: map[string]string{
					"traefik.http.routers.rule": "Host(`panic.v23.example.com`)",
				},
			},
		},
		// 2. Omitted .service when container declares two services must be dropped
		//    (Traefik rejects ambiguous multi-service routers).
		{
			ID:       "docker:container:multi-svc-omitted",
			Type:     ResourceTypeAppContainer,
			Name:     "multi-svc-omitted",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v23"}},
				Labels: map[string]string{
					"traefik.http.routers.r1.rule":                        "Host(`ambig.v23.example.com`)",
					"traefik.http.services.svc1.loadbalancer.server.port": "8080",
					"traefik.http.services.svc2.loadbalancer.server.port": "8081",
				},
			},
		},
		// 3. Compose service web in project shop: Traefik auto-names its default
		//    service "web-shop", NOT bare "web".
		{
			ID:       "docker:container:compose-web",
			Type:     ResourceTypeAppContainer,
			Name:     "shop-web-1",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v23"}},
				Labels: map[string]string{
					"com.docker.compose.project":       "shop",
					"com.docker.compose.service":       "web",
					"traefik.http.routers.bad.rule":    "Host(`wrong-svc.v23.example.com`)",
					"traefik.http.routers.bad.service": "web@docker",
					"traefik.http.routers.ok.rule":     "Host(`right-svc.v23.example.com`)",
					"traefik.http.routers.ok.service":  "web-shop@docker",
				},
			},
		},
		// 4. Unknown/misspelled matcher name rejected; PathRegexp with \p{L} kept.
		{
			ID:       "docker:container:matcher-app",
			Type:     ResourceTypeAppContainer,
			Name:     "matcher-app",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v23"}},
				Labels: map[string]string{
					"traefik.http.routers.typo.rule":    "Host(`typo.v23.example.com`) && PathPrefx(`/api`)",
					"traefik.http.routers.unicode.rule": "Host(`unicode.v23.example.com`) && PathRegexp(`^/\\p{L}+$`) ",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	var gotComposeExp, gotComposeEdge bool
	var gotUnicodeExp, gotUnicodeEdge bool

	for _, exp := range snap.Exposed {
		switch exp.ResourceID {
		case "docker:container:malformed-label-app", "docker:container:multi-svc-omitted":
			t.Fatalf("unexpected exposure for %s: %+v", exp.ResourceID, exp)
		case "docker:container:compose-web":
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "right-svc.v23.example.com" {
				t.Fatalf("compose-web exposure hosts = %v, want [right-svc.v23.example.com]", exp.Hosts)
			}
			gotComposeExp = true
		case "docker:container:matcher-app":
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "unicode.v23.example.com" {
				t.Fatalf("matcher-app exposure hosts = %v, want [unicode.v23.example.com]", exp.Hosts)
			}
			gotUnicodeExp = true
		}
	}
	for _, e := range snap.Edges {
		if e.Type != string(RelExposedBy) {
			continue
		}
		switch e.SourceID {
		case "docker:container:malformed-label-app", "docker:container:multi-svc-omitted":
			t.Fatalf("unexpected exposed_by edge for %s: %+v", e.SourceID, e)
		case "docker:container:compose-web":
			if e.TargetID == "docker:container:traefik-v23" && len(e.Hosts) == 1 && e.Hosts[0] == "right-svc.v23.example.com" {
				gotComposeEdge = true
			}
		case "docker:container:matcher-app":
			if e.TargetID == "docker:container:traefik-v23" && len(e.Hosts) == 1 && e.Hosts[0] == "unicode.v23.example.com" {
				gotUnicodeEdge = true
			}
		}
	}

	if !gotComposeExp || !gotComposeEdge {
		t.Errorf("compose-web expected exposure (%v) and exposed_by (%v)", gotComposeExp, gotComposeEdge)
	}
	if !gotUnicodeExp || !gotUnicodeEdge {
		t.Errorf("matcher-app expected exposure (%v) and exposed_by (%v)", gotUnicodeExp, gotUnicodeEdge)
	}
}

func TestBuildTopology_AstraV24Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 23, 0, 0, 0, time.UTC)
	dockerHostID := "docker:host:v24"

	deepParens := strings.Repeat("(", 2000) + "Host(`deep-parens.v24.example.com`)" + strings.Repeat(")", 2000)
	deepNots := strings.Repeat("!", 2000) + "Host(`deep-not.v24.example.com`)"

	resources := []Resource{
		{
			ID:     dockerHostID,
			Type:   ResourceTypeAgent,
			Name:   "docker-v24",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v24"},
		},
		{
			ID:       "docker:container:traefik-v24",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v24",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "traefik:v3.2",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v24"}},
			},
		},
		// 1. Deeply nested parens/negations must fail safely without stack overflow.
		{
			ID:       "docker:container:deep-rule-app",
			Type:     ResourceTypeAppContainer,
			Name:     "deep-rule-app",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v24"}},
				Labels: map[string]string{
					"traefik.http.routers.r1.rule": deepParens,
					"traefik.http.routers.r2.rule": deepNots,
				},
			},
		},
		// 2. Compose service web_api in project shop normalizes to web-api-shop.
		{
			ID:       "docker:container:compose-norm-app",
			Type:     ResourceTypeAppContainer,
			Name:     "shop-web_api-1",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v24"}},
				Labels: map[string]string{
					"com.docker.compose.project":       "shop",
					"com.docker.compose.service":       "web_api",
					"traefik.http.routers.raw.rule":    "Host(`raw-svc.v24.example.com`)",
					"traefik.http.routers.raw.service": "web_api-shop@docker",
					"traefik.http.routers.ok.rule":     "Host(`norm-svc.v24.example.com`)",
					"traefik.http.routers.ok.service":  "web-api-shop@docker",
				},
			},
		},
		// 3. Protocol-specific matchers and 1-arg QueryRegexp("preview").
		{
			ID:       "docker:container:proto-matcher-app",
			Type:     ResourceTypeAppContainer,
			Name:     "proto-matcher-app",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v24"}},
				Labels: map[string]string{
					"traefik.http.routers.badhttp.rule": "HostSNI(`badhttp.v24.example.com`)",
					"traefik.tcp.routers.badtcp.rule":   "Host(`badtcp.v24.example.com`)",
					"traefik.udp.routers.badudp.rule":   "Host(`badudp.v24.example.com`)",
					"traefik.http.routers.qre.rule":     `Host("qre.v24.example.com") && QueryRegexp("preview")`,
					"traefik.tcp.routers.sni.rule":      `HostSNI("sni.v24.example.com")`,
					"traefik.tcp.routers.sni.tls":       "true",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	var gotNormExp, gotNormEdge bool
	var gotProtoExp, gotProtoEdge bool

	for _, exp := range snap.Exposed {
		switch exp.ResourceID {
		case "docker:container:deep-rule-app":
			t.Fatalf("deeply nested rule emitted exposure: %+v", exp)
		case "docker:container:compose-norm-app":
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "norm-svc.v24.example.com" {
				t.Fatalf("compose-norm-app exposure hosts = %v, want [norm-svc.v24.example.com]", exp.Hosts)
			}
			gotNormExp = true
		case "docker:container:proto-matcher-app":
			want := []string{"qre.v24.example.com", "sni.v24.example.com"}
			if len(exp.Hosts) != len(want) || exp.Hosts[0] != want[0] || exp.Hosts[1] != want[1] {
				t.Fatalf("proto-matcher-app exposure hosts = %v, want %v", exp.Hosts, want)
			}
			gotProtoExp = true
		}
	}
	for _, e := range snap.Edges {
		if e.Type != string(RelExposedBy) {
			continue
		}
		switch e.SourceID {
		case "docker:container:deep-rule-app":
			t.Fatalf("deeply nested rule emitted exposed_by edge: %+v", e)
		case "docker:container:compose-norm-app":
			if e.TargetID == "docker:container:traefik-v24" && len(e.Hosts) == 1 && e.Hosts[0] == "norm-svc.v24.example.com" {
				gotNormEdge = true
			}
		case "docker:container:proto-matcher-app":
			if e.TargetID == "docker:container:traefik-v24" && len(e.Hosts) == 2 && e.Hosts[0] == "qre.v24.example.com" && e.Hosts[1] == "sni.v24.example.com" {
				gotProtoEdge = true
			}
		}
	}

	if !gotNormExp || !gotNormEdge {
		t.Errorf("compose-norm-app expected exposure (%v) and exposed_by (%v)", gotNormExp, gotNormEdge)
	}
	if !gotProtoExp || !gotProtoEdge {
		t.Errorf("proto-matcher-app expected exposure (%v) and exposed_by (%v)", gotProtoExp, gotProtoEdge)
	}
}

func TestBuildTopology_AstraV25Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 23, 10, 0, 0, time.UTC)
	dockerHostID := "docker:host:v25"

	resources := []Resource{
		{
			ID:     dockerHostID,
			Type:   ResourceTypeAgent,
			Name:   "docker-v25",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v25"},
		},
		{
			ID:       "docker:container:traefik-v25",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v25",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "traefik:v3.2",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v25"}},
			},
		},
		// 1. TCP HostSNI routers require TLS (absent or tls=false rejected; tls=true / tls.passthrough=true accepted).
		{
			ID:       "docker:container:tcp-tls-app",
			Type:     ResourceTypeAppContainer,
			Name:     "tcp-tls-app",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v25"}},
				Labels: map[string]string{
					"traefik.tcp.routers.notls.rule":              `HostSNI("notls.v25.example.com")`,
					"traefik.tcp.routers.tlsfalse.rule":           `HostSNI("tlsfalse.v25.example.com")`,
					"traefik.tcp.routers.tlsfalse.tls":            "false",
					"traefik.tcp.routers.tlspass.rule":            `HostSNI("tlspass.v25.example.com")`,
					"traefik.tcp.routers.tlspass.tls.passthrough": "true",
				},
			},
		},
		// 2. Compose service web--api in project shop collapses to web-api-shop.
		{
			ID:       "docker:container:double-hyphen-app",
			Type:     ResourceTypeAppContainer,
			Name:     "shop-web--api-1",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v25"}},
				Labels: map[string]string{
					"com.docker.compose.project":       "shop",
					"com.docker.compose.service":       "web--api",
					"traefik.http.routers.ok.rule":     `Host("collapsed.v25.example.com")`,
					"traefik.http.routers.ok.service":  "web-api-shop@docker",
					"traefik.http.routers.bad.rule":    `Host("uncollapsed.v25.example.com")`,
					"traefik.http.routers.bad.service": "web--api-shop@docker",
				},
			},
		},
		// 3. v3 Host multi-arg arity rejected; 1-arg QueryRegexp("preview[") literal key kept.
		{
			ID:       "docker:container:v3-arity-app",
			Type:     ResourceTypeAppContainer,
			Name:     "v3-arity-app",
			Status:   StatusOnline,
			ParentID: strPtr(dockerHostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v25"}},
				Labels: map[string]string{
					"traefik.http.routers.multi.rule": `Host("a.v25.example.com", "b.v25.example.com")`,
					"traefik.http.routers.qkey.rule":  `Host("qkey.v25.example.com") && QueryRegexp("preview[")`,
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	wantHosts := map[string]string{
		"docker:container:tcp-tls-app":       "tlspass.v25.example.com",
		"docker:container:double-hyphen-app": "collapsed.v25.example.com",
		"docker:container:v3-arity-app":      "qkey.v25.example.com",
	}
	seenExp := map[string]bool{}
	seenEdge := map[string]bool{}

	for _, exp := range snap.Exposed {
		if want, ok := wantHosts[exp.ResourceID]; ok {
			if len(exp.Hosts) != 1 || exp.Hosts[0] != want {
				t.Fatalf("%s exposure hosts = %v, want [%s]", exp.ResourceID, exp.Hosts, want)
			}
			seenExp[exp.ResourceID] = true
		}
	}
	for _, e := range snap.Edges {
		if e.Type != string(RelExposedBy) {
			continue
		}
		if want, ok := wantHosts[e.SourceID]; ok && e.TargetID == "docker:container:traefik-v25" {
			if len(e.Hosts) != 1 || e.Hosts[0] != want {
				t.Fatalf("%s edge hosts = %v, want [%s]", e.SourceID, e.Hosts, want)
			}
			seenEdge[e.SourceID] = true
		}
	}

	for id := range wantHosts {
		if !seenExp[id] || !seenEdge[id] {
			t.Errorf("%s expected exposure (%v) and exposed_by (%v)", id, seenExp[id], seenEdge[id])
		}
	}
}

func TestBuildTopology_AstraV26Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 23, 20, 0, 0, time.UTC)

	// 1. Traefik v2.11 proxy defaults to v2 syntax (multi-arg Host and Headers allowed).
	hostV2 := "docker:host:v26-v2"
	// 2. Traefik v3.2 proxy rejects v2-only Headers, evaluates HostRegexp case-sensitively,
	//    and compares normalized default service names case-sensitively.
	hostV3 := "docker:host:v26-v3"

	resources := []Resource{
		{
			ID:     hostV2,
			Type:   ResourceTypeAgent,
			Name:   "docker-v26-v2",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v26-v2"},
		},
		{
			ID:       "docker:container:traefik-v2-proxy",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v2-proxy",
			Status:   StatusOnline,
			ParentID: strPtr(hostV2),
			Docker: &DockerData{
				Image:          "traefik:v2.11",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v2"}},
			},
		},
		{
			ID:       "docker:container:v2-multi-host-app",
			Type:     ResourceTypeAppContainer,
			Name:     "v2-multi-host-app",
			Status:   StatusOnline,
			ParentID: strPtr(hostV2),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v2"}},
				Labels: map[string]string{
					"traefik.http.routers.r1.rule": `Host("a.v26.example.com", "b.v26.example.com") && Headers("X-Env", "prod")`,
				},
			},
		},
		{
			ID:     hostV3,
			Type:   ResourceTypeAgent,
			Name:   "docker-v26-v3",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v26-v3"},
		},
		{
			ID:       "docker:container:traefik-v3-proxy",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v3-proxy",
			Status:   StatusOnline,
			ParentID: strPtr(hostV3),
			Docker: &DockerData{
				Image:          "traefik:v3.2",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v3"}},
			},
		},
		{
			ID:       "docker:container:v3-semantics-app",
			Type:     ResourceTypeAppContainer,
			Name:     "Web_API",
			Status:   StatusOnline,
			ParentID: strPtr(hostV3),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v3"}},
				Labels: map[string]string{
					// v2-only Headers rejected under v3
					"traefik.http.routers.badhdr.rule": `Host("badhdr.v26.example.com") && Headers("X-Env", "prod")`,
					// case-sensitive HostRegexp("^APP") does NOT exclude lowercase app.v26.example.com under v3
					"traefik.http.routers.case.rule": `Host("app.v26.example.com") && !HostRegexp("^APP") && Header("X-Env", "prod")`,
					// lowercased service ref does NOT match case-preserved Web-API
					"traefik.http.routers.wrongcase.rule":    `Host("wrongcase.v26.example.com")`,
					"traefik.http.routers.wrongcase.service": "web-api@docker",
					// exact-case normalized service ref matches Web-API
					"traefik.http.routers.rightcase.rule":    `Host("rightcase.v26.example.com")`,
					"traefik.http.routers.rightcase.service": "Web-API@docker",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	wantV2 := []string{"a.v26.example.com", "b.v26.example.com"}
	wantV3 := []string{"app.v26.example.com", "rightcase.v26.example.com"}
	var gotV2Exp, gotV2Edge, gotV3Exp, gotV3Edge bool

	for _, exp := range snap.Exposed {
		switch exp.ResourceID {
		case "docker:container:v2-multi-host-app":
			if len(exp.Hosts) != 2 || exp.Hosts[0] != wantV2[0] || exp.Hosts[1] != wantV2[1] {
				t.Fatalf("v2-multi-host-app exposure hosts = %v, want %v", exp.Hosts, wantV2)
			}
			gotV2Exp = true
		case "docker:container:v3-semantics-app":
			if len(exp.Hosts) != 2 || exp.Hosts[0] != wantV3[0] || exp.Hosts[1] != wantV3[1] {
				t.Fatalf("v3-semantics-app exposure hosts = %v, want %v", exp.Hosts, wantV3)
			}
			gotV3Exp = true
		}
	}
	for _, e := range snap.Edges {
		if e.Type != string(RelExposedBy) {
			continue
		}
		switch e.SourceID {
		case "docker:container:v2-multi-host-app":
			if e.TargetID == "docker:container:traefik-v2-proxy" && len(e.Hosts) == 2 && e.Hosts[0] == wantV2[0] && e.Hosts[1] == wantV2[1] {
				gotV2Edge = true
			}
		case "docker:container:v3-semantics-app":
			if e.TargetID == "docker:container:traefik-v3-proxy" && len(e.Hosts) == 2 && e.Hosts[0] == wantV3[0] && e.Hosts[1] == wantV3[1] {
				gotV3Edge = true
			}
		}
	}
	if !gotV2Exp || !gotV2Edge {
		t.Errorf("v2-multi-host-app expected exposure (%v) and exposed_by (%v)", gotV2Exp, gotV2Edge)
	}
	if !gotV3Exp || !gotV3Edge {
		t.Errorf("v3-semantics-app expected exposure (%v) and exposed_by (%v)", gotV3Exp, gotV3Edge)
	}
}

func TestBuildTopology_AstraV27Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 23, 25, 0, 0, time.UTC)
	hostV2 := "docker:host:v27-v2"
	hostV3 := "docker:host:v27-v3"

	resources := []Resource{
		{
			ID:     hostV2,
			Type:   ResourceTypeAgent,
			Name:   "docker-v27-v2",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v27-v2"},
		},
		{
			ID:       "docker:container:traefik-v2-v27",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v2-v27",
			Status:   StatusOnline,
			ParentID: strPtr(hostV2),
			Docker: &DockerData{
				Image:          "traefik:v2.11",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v27-v2"}},
			},
		},
		{
			ID:       "docker:container:v2-matchers-app",
			Type:     ResourceTypeAppContainer,
			Name:     "v2-matchers-app",
			Status:   StatusOnline,
			ParentID: strPtr(hostV2),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v27-v2"}},
				Labels: map[string]string{
					// Valid v2 HostHeader + multi-pair Headers
					"traefik.http.routers.hh.rule": `HostHeader("hh.v27.example.com") && Headers("X-A", "1", "X-B", "2")`,
					// v3-only PathRegexp and QueryRegexp rejected in v2
					"traefik.http.routers.badpr.rule": `Host("badpr.v27.example.com") && PathRegexp("^/v1")`,
					"traefik.http.routers.badqr.rule": `Host("badqr.v27.example.com") && QueryRegexp("k=v")`,
					// v2 HostRegexp template is anchored and escapes literal dots:
					// "notexample.com" MUST NOT match HostRegexp("example.com")
					"traefik.http.routers.tmpl.rule": `Host("notexample.com") && HostRegexp("example.com")`,
				},
			},
		},
		{
			ID:     hostV3,
			Type:   ResourceTypeAgent,
			Name:   "docker-v27-v3",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v27-v3"},
		},
		{
			ID:       "docker:container:traefik-v3-v27",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v3-v27",
			Status:   StatusOnline,
			ParentID: strPtr(hostV3),
			Docker: &DockerData{
				Image:          "traefik:v3.2",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v27-v3"}},
			},
		},
		{
			ID:       "docker:container:v3-case-host-app",
			Type:     ResourceTypeAppContainer,
			Name:     "v3-case-host-app",
			Status:   StatusOnline,
			ParentID: strPtr(hostV3),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v27-v3"}},
				Labels: map[string]string{
					// Host("APP.v27.example.com") && HostRegexp("^APP") is unsatisfiable
					// in Traefik v3 because hostnames are lowercased before matching.
					"traefik.http.routers.unsat.rule": `Host("APP.v27.example.com") && HostRegexp("^APP")`,
					// Whereas HostRegexp("^app") DOES match lowercased APP.v27.example.com.
					"traefik.http.routers.sat.rule": `Host("APP.v27.example.com") && HostRegexp("^app")`,
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	var gotV2Exp, gotV2Edge, gotV3Exp, gotV3Edge bool
	for _, exp := range snap.Exposed {
		switch exp.ResourceID {
		case "docker:container:v2-matchers-app":
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "hh.v27.example.com" {
				t.Fatalf("v2-matchers-app exposure hosts = %v, want [hh.v27.example.com]", exp.Hosts)
			}
			gotV2Exp = true
		case "docker:container:v3-case-host-app":
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "APP.v27.example.com" {
				t.Fatalf("v3-case-host-app exposure hosts = %v, want [APP.v27.example.com]", exp.Hosts)
			}
			gotV3Exp = true
		}
	}
	for _, e := range snap.Edges {
		if e.Type != string(RelExposedBy) {
			continue
		}
		switch e.SourceID {
		case "docker:container:v2-matchers-app":
			if e.TargetID == "docker:container:traefik-v2-v27" && len(e.Hosts) == 1 && e.Hosts[0] == "hh.v27.example.com" {
				gotV2Edge = true
			}
		case "docker:container:v3-case-host-app":
			if e.TargetID == "docker:container:traefik-v3-v27" && len(e.Hosts) == 1 && e.Hosts[0] == "APP.v27.example.com" {
				gotV3Edge = true
			}
		}
	}
	if !gotV2Exp || !gotV2Edge {
		t.Errorf("v2-matchers-app expected exposure (%v) and exposed_by (%v)", gotV2Exp, gotV2Edge)
	}
	if !gotV3Exp || !gotV3Edge {
		t.Errorf("v3-case-host-app expected exposure (%v) and exposed_by (%v)", gotV3Exp, gotV3Edge)
	}

	// Verify unsatisfiable uppercase HostRegexp alone emits zero exposures.
	unsatOnly := []Resource{
		resources[3],
		resources[4],
		{
			ID:       "docker:container:v3-unsat-only",
			Type:     ResourceTypeAppContainer,
			Name:     "v3-unsat-only",
			Status:   StatusOnline,
			ParentID: strPtr(hostV3),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v27-v3"}},
				Labels: map[string]string{
					"traefik.http.routers.unsat.rule": `Host("APP.v27.example.com") && HostRegexp("^APP")`,
				},
			},
		},
	}
	unsatSnap, ok := BuildTopology(unsatOnly, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}
	if len(unsatSnap.Exposed) != 0 {
		t.Fatalf("unsatisfiable Host(APP) && HostRegexp(^APP) emitted exposures: %+v", unsatSnap.Exposed)
	}
}

func TestBuildTopology_AstraV28Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 23, 30, 0, 0, time.UTC)
	hostV2 := "docker:host:v28-v2"

	resources := []Resource{
		{
			ID:     hostV2,
			Type:   ResourceTypeAgent,
			Name:   "docker-v28-v2",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v28-v2"},
		},
		{
			ID:       "docker:container:traefik-v2-v28",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v2-v28",
			Status:   StatusOnline,
			ParentID: strPtr(hostV2),
			Docker: &DockerData{
				Image:          "traefik:v2.11",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v28"}},
			},
		},
		{
			ID:       "docker:container:v2-template-app",
			Type:     ResourceTypeAppContainer,
			Name:     "v2-template-app",
			Status:   StatusOnline,
			ParentID: strPtr(hostV2),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v28"}},
				Labels: map[string]string{
					// Valid v2 case-insensitive HostRegexp template
					"traefik.http.routers.ok.rule": `Host("app.v28.example.com") && HostRegexp("APP.V28.EXAMPLE.COM")`,
					// Malformed v2 templates rejected by containous/mux
					"traefik.http.routers.empty.rule":  `Host("empty.v28.example.com") && HostRegexp("{sub:}.v28.example.com")`,
					"traefik.http.routers.unbal.rule":  `Host("unbal.v28.example.com") && HostRegexp("{sub.v28.example.com")`,
					"traefik.http.routers.noname.rule": `Host("noname.v28.example.com") && HostRegexp("{:[a-z]+}.example.com")`,
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	var gotExp, gotEdge bool
	for _, exp := range snap.Exposed {
		if exp.ResourceID == "docker:container:v2-template-app" {
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "app.v28.example.com" {
				t.Fatalf("v2-template-app exposure hosts = %v, want [app.v28.example.com]", exp.Hosts)
			}
			gotExp = true
		}
	}
	for _, e := range snap.Edges {
		if e.Type == string(RelExposedBy) && e.SourceID == "docker:container:v2-template-app" && e.TargetID == "docker:container:traefik-v2-v28" {
			if len(e.Hosts) != 1 || e.Hosts[0] != "app.v28.example.com" {
				t.Fatalf("v2-template-app edge hosts = %v, want [app.v28.example.com]", e.Hosts)
			}
			gotEdge = true
		}
	}
	if !gotExp || !gotEdge {
		t.Errorf("v2-template-app expected exposure (%v) and exposed_by (%v)", gotExp, gotEdge)
	}
}

func TestBuildTopology_AstraV29Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 23, 35, 0, 0, time.UTC)
	hostID := "docker:host:v29"

	resources := []Resource{
		{
			ID:     hostID,
			Type:   ResourceTypeAgent,
			Name:   "docker-v29",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v29"},
		},
		{
			ID:       "docker:container:traefik-v2-v29",
			Type:     ResourceTypeAppContainer,
			Name:     "traefik-v2-v29",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "traefik:v2.11",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v29"}},
			},
		},
		{
			ID:       "docker:container:v2-regex-app",
			Type:     ResourceTypeAppContainer,
			Name:     "v2-regex-app",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v29"}},
				Labels: map[string]string{
					// Duplicate placeholder names inside one v2 template are valid in containous/mux
					"traefik.http.routers.dup.rule": `Host("a.b.example.com") && HostRegexp("{x}.{x}.example.com")`,
					// Literal-only v2 HostRegexp identifies one exact host without needing Host()
					"traefik.http.routers.lit.rule": `HostRegexp("literal.v29.example.com")`,
				},
			},
		},
		{
			ID:       "docker:container:caddy-v29",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-v29",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "lucaslorentz/caddy-docker-proxy:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v29"}},
			},
		},
		// Single-label Caddy site (http://grafana) with upstream proxy must be exported.
		{
			ID:       "docker:container:grafana-v29",
			Type:     ResourceTypeAppContainer,
			Name:     "grafana-v29",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "grafana/grafana:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v29"}},
				Labels: map[string]string{
					"caddy":               "http://grafana",
					"caddy.reverse_proxy": "{{upstreams 3000}}",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	wantV2 := []string{"a.b.example.com", "literal.v29.example.com"}
	var gotV2Exp, gotV2Edge, gotCaddyExp, gotCaddyEdge bool
	for _, exp := range snap.Exposed {
		switch exp.ResourceID {
		case "docker:container:v2-regex-app":
			if len(exp.Hosts) != 2 || exp.Hosts[0] != wantV2[0] || exp.Hosts[1] != wantV2[1] {
				t.Fatalf("v2-regex-app exposure hosts = %v, want %v", exp.Hosts, wantV2)
			}
			gotV2Exp = true
		case "docker:container:grafana-v29":
			if exp.Kind == "caddy" && len(exp.Hosts) == 1 && exp.Hosts[0] == "grafana" {
				gotCaddyExp = true
			}
		}
	}
	for _, e := range snap.Edges {
		if e.Type != string(RelExposedBy) {
			continue
		}
		switch e.SourceID {
		case "docker:container:v2-regex-app":
			if e.TargetID == "docker:container:traefik-v2-v29" && len(e.Hosts) == 2 && e.Hosts[0] == wantV2[0] && e.Hosts[1] == wantV2[1] {
				gotV2Edge = true
			}
		case "docker:container:grafana-v29":
			if e.TargetID == "docker:container:caddy-v29" && len(e.Hosts) == 1 && e.Hosts[0] == "grafana" {
				gotCaddyEdge = true
			}
		}
	}
	if !gotV2Exp || !gotV2Edge {
		t.Errorf("v2-regex-app expected exposure (%v) and exposed_by (%v)", gotV2Exp, gotV2Edge)
	}
	if !gotCaddyExp || !gotCaddyEdge {
		t.Errorf("grafana-v29 expected caddy exposure (%v) and exposed_by (%v)", gotCaddyExp, gotCaddyEdge)
	}
}

func TestBuildTopology_AstraV30Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 23, 40, 0, 0, time.UTC)
	hostID := "docker:host:v30"

	resources := []Resource{
		{
			ID:     hostID,
			Type:   ResourceTypeAgent,
			Name:   "docker-v30",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v30"},
		},
		{
			ID:       "docker:container:caddy-v30",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-v30",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "lucaslorentz/caddy-docker-proxy:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v30"}},
			},
		},
		// 1. Caddy snippet declaration (backend) must NOT emit an exposure or edge.
		{
			ID:       "docker:container:caddy-snippet-only",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-snippet-only",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v30"}},
				Labels: map[string]string{
					"caddy":               "(backend)",
					"caddy.reverse_proxy": "{{upstreams 8080}}",
				},
			},
		},
		// 2. Bracketed IPv6 Caddy site address must export the clean IPv6 host.
		{
			ID:       "docker:container:caddy-ipv6-site",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-ipv6-site",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v30"}},
				Labels: map[string]string{
					"caddy":               "http://[2001:db8::1]:8080",
					"caddy.reverse_proxy": "{{upstreams 8080}}",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	var gotIPv6Exp, gotIPv6Edge bool
	for _, exp := range snap.Exposed {
		if exp.ResourceID == "docker:container:caddy-snippet-only" {
			t.Fatalf("Caddy snippet emitted live exposure: %+v", exp)
		}
		if exp.ResourceID == "docker:container:caddy-ipv6-site" {
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "2001:db8::1" {
				t.Fatalf("caddy-ipv6-site exposure hosts = %v, want [2001:db8::1]", exp.Hosts)
			}
			gotIPv6Exp = true
		}
	}
	for _, e := range snap.Edges {
		if e.Type != string(RelExposedBy) {
			continue
		}
		if e.SourceID == "docker:container:caddy-snippet-only" {
			t.Fatalf("Caddy snippet emitted exposed_by edge: %+v", e)
		}
		if e.SourceID == "docker:container:caddy-ipv6-site" && e.TargetID == "docker:container:caddy-v30" {
			if len(e.Hosts) != 1 || e.Hosts[0] != "2001:db8::1" {
				t.Fatalf("caddy-ipv6-site edge hosts = %v, want [2001:db8::1]", e.Hosts)
			}
			gotIPv6Edge = true
		}
	}
	if !gotIPv6Exp || !gotIPv6Edge {
		t.Errorf("caddy-ipv6-site expected exposure (%v) and exposed_by (%v)", gotIPv6Exp, gotIPv6Edge)
	}
}

func TestBuildTopology_AstraV31Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 23, 45, 0, 0, time.UTC)
	hostID := "docker:host:v31"

	resources := []Resource{
		{
			ID:     hostID,
			Type:   ResourceTypeAgent,
			Name:   "docker-v31",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v31"},
		},
		{
			ID:       "docker:container:caddy-v31",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-v31",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "lucaslorentz/caddy-docker-proxy:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v31"}},
			},
		},
		// 1. caddy_ingress_network naming a network the app has left suppresses {{upstreams}}.
		{
			ID:       "docker:container:caddy-stale-ingress",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-stale-ingress",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v31"}},
				Labels: map[string]string{
					"caddy":                 "stale.v31.example.com",
					"caddy.reverse_proxy":   "{{upstreams 8080}}",
					"caddy_ingress_network": "retired-net",
				},
			},
		},
		// 2. Site importing a local proxy snippet emits the site host (and not the snippet name).
		{
			ID:       "docker:container:caddy-import-snippet",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-import-snippet",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v31"}},
				Labels: map[string]string{
					"caddy":               "(backend)",
					"caddy.reverse_proxy": "{{upstreams 8080}}",
					"caddy_0":             "imported.v31.example.com",
					"caddy_0.import":      "backend",
				},
			},
		},
		// 3. Compose service-name upstream web:8080 resolves on a shared user-defined network.
		{
			ID:       "docker:container:caddy-compose-dns",
			Type:     ResourceTypeAppContainer,
			Name:     "shop-web-1",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v31"}},
				Labels: map[string]string{
					"com.docker.compose.project": "shop",
					"com.docker.compose.service": "web",
					"caddy":                      "composedns.v31.example.com",
					"caddy.reverse_proxy":        "web:8080",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	var gotImportExp, gotImportEdge, gotComposeExp, gotComposeEdge bool
	for _, exp := range snap.Exposed {
		switch exp.ResourceID {
		case "docker:container:caddy-stale-ingress":
			t.Fatalf("stale caddy_ingress_network emitted exposure: %+v", exp)
		case "docker:container:caddy-import-snippet":
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "imported.v31.example.com" {
				t.Fatalf("caddy-import-snippet exposure hosts = %v, want [imported.v31.example.com]", exp.Hosts)
			}
			gotImportExp = true
		case "docker:container:caddy-compose-dns":
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "composedns.v31.example.com" {
				t.Fatalf("caddy-compose-dns exposure hosts = %v, want [composedns.v31.example.com]", exp.Hosts)
			}
			gotComposeExp = true
		}
	}
	for _, e := range snap.Edges {
		if e.Type != string(RelExposedBy) {
			continue
		}
		switch e.SourceID {
		case "docker:container:caddy-stale-ingress":
			t.Fatalf("stale caddy_ingress_network emitted exposed_by edge: %+v", e)
		case "docker:container:caddy-import-snippet":
			if e.TargetID == "docker:container:caddy-v31" && len(e.Hosts) == 1 && e.Hosts[0] == "imported.v31.example.com" {
				gotImportEdge = true
			}
		case "docker:container:caddy-compose-dns":
			if e.TargetID == "docker:container:caddy-v31" && len(e.Hosts) == 1 && e.Hosts[0] == "composedns.v31.example.com" {
				gotComposeEdge = true
			}
		}
	}
	if !gotImportExp || !gotImportEdge {
		t.Errorf("caddy-import-snippet expected exposure (%v) and exposed_by (%v)", gotImportExp, gotImportEdge)
	}
	if !gotComposeExp || !gotComposeEdge {
		t.Errorf("caddy-compose-dns expected exposure (%v) and exposed_by (%v)", gotComposeExp, gotComposeEdge)
	}
}

func TestBuildTopology_AstraV32Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 23, 50, 0, 0, time.UTC)
	hostID := "docker:host:v32"

	resources := []Resource{
		{
			ID:     hostID,
			Type:   ResourceTypeAgent,
			Name:   "docker-v32",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v32"},
		},
		{
			ID:       "docker:container:caddy-public",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-public",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "lucaslorentz/caddy-docker-proxy:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "public-v32"}},
			},
		},
		{
			ID:       "docker:container:caddy-private",
			Type:     ResourceTypeAppContainer,
			Name:     "caddy-private",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "lucaslorentz/caddy-docker-proxy:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "private-v32"}},
			},
		},
		// 1. App attached to both public-v32 and private-v32 with caddy_ingress_network=public-v32
		//    must disambiguate to caddy-public.
		{
			ID:       "docker:container:dual-caddy-app",
			Type:     ResourceTypeAppContainer,
			Name:     "dual-caddy-app",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "public-v32"}, {Name: "private-v32"}},
				Labels: map[string]string{
					"caddy":                 "dual.v32.example.com",
					"caddy.reverse_proxy":   "{{upstreams 8080}}",
					"caddy_ingress_network": "public-v32",
				},
			},
		},
		// 2. Case-sensitive Caddy snippet imports: importing "backend" (static) must NOT match "(Backend)" (proxy).
		{
			ID:       "docker:container:snippet-case-app",
			Type:     ResourceTypeAppContainer,
			Name:     "snippet-case-app",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "public-v32"}},
				Labels: map[string]string{
					"caddy":               "(Backend)",
					"caddy.reverse_proxy": "{{upstreams 8080}}",
					"caddy_0":             "(backend)",
					"caddy_0.respond":     "ok 200",
					"caddy_1":             "static-lower.v32.example.com",
					"caddy_1.import":      "backend",
					"caddy_2":             "proxy-upper.v32.example.com",
					"caddy_2.import":      "Backend",
				},
			},
		},
		// 3. Container sharing gluetun's network namespace has no Compose DNS alias of its own ("web").
		{
			ID:       "docker:container:gluetun-v32",
			Type:     ResourceTypeAppContainer,
			Name:     "shop-gluetun-1",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "qmcgaw/gluetun:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "public-v32"}},
				Labels: map[string]string{
					"com.docker.compose.project": "shop",
					"com.docker.compose.service": "gluetun",
				},
			},
		},
		{
			ID:       "docker:container:sidecar-web-v32",
			Type:     ResourceTypeAppContainer,
			Name:     "shop-web-1",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				NetworkMode:    "container:shop-gluetun-1",
				Labels: map[string]string{
					"com.docker.compose.project": "shop",
					"com.docker.compose.service": "web",
					"caddy":                      "bad-alias.v32.example.com",
					"caddy.reverse_proxy":        "web:8080",
					"caddy_0":                    "good-gluetun.v32.example.com",
					"caddy_0.reverse_proxy":      "gluetun:8080",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	want := map[string]string{
		"docker:container:dual-caddy-app":   "dual.v32.example.com",
		"docker:container:snippet-case-app": "proxy-upper.v32.example.com",
		"docker:container:sidecar-web-v32":  "good-gluetun.v32.example.com",
	}
	gotExp := map[string]bool{}
	gotEdge := map[string]bool{}
	for _, exp := range snap.Exposed {
		if w, ok := want[exp.ResourceID]; ok {
			if len(exp.Hosts) != 1 || exp.Hosts[0] != w {
				t.Fatalf("%s exposure hosts = %v, want [%s]", exp.ResourceID, exp.Hosts, w)
			}
			gotExp[exp.ResourceID] = true
		}
	}
	for _, e := range snap.Edges {
		if e.Type != string(RelExposedBy) {
			continue
		}
		if w, ok := want[e.SourceID]; ok {
			if e.TargetID != "docker:container:caddy-public" {
				t.Fatalf("%s exposed_by target = %s, want caddy-public", e.SourceID, e.TargetID)
			}
			if len(e.Hosts) != 1 || e.Hosts[0] != w {
				t.Fatalf("%s edge hosts = %v, want [%s]", e.SourceID, e.Hosts, w)
			}
			gotEdge[e.SourceID] = true
		}
	}
	for id := range want {
		if !gotExp[id] || !gotEdge[id] {
			t.Errorf("%s expected exposure (%v) and exposed_by (%v)", id, gotExp[id], gotEdge[id])
		}
	}
}

func TestBuildTopology_AstraV33Regressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 23, 55, 0, 0, time.UTC)
	hostID := "docker:host:v33"

	resources := []Resource{
		{
			ID:     hostID,
			Type:   ResourceTypeAgent,
			Name:   "docker-v33",
			Status: StatusOnline,
			Agent:  &AgentData{Hostname: "docker-v33"},
		},
		{
			ID:       "docker:container:real-cdp-v33",
			Type:     ResourceTypeAppContainer,
			Name:     "real-cdp-v33",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "lucaslorentz/caddy-docker-proxy:latest",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v33"}},
			},
		},
		// Stock caddy:2 static server without docker.sock must NOT be counted as a
		// caddy-docker-proxy instance.
		{
			ID:       "docker:container:static-caddy-v33",
			Type:     ResourceTypeAppContainer,
			Name:     "static-caddy-v33",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "caddy:2-alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v33"}},
			},
		},
		{
			ID:       "docker:container:labeled-app-v33",
			Type:     ResourceTypeAppContainer,
			Name:     "labeled-app-v33",
			Status:   StatusOnline,
			ParentID: strPtr(hostID),
			Docker: &DockerData{
				Image:          "nginx:alpine",
				ContainerState: "running",
				Networks:       []DockerNetworkMeta{{Name: "edge-v33"}},
				Labels: map[string]string{
					"caddy":               "app.v33.example.com",
					"caddy.reverse_proxy": "{{upstreams 8080}}",
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}

	var gotExp, gotEdge bool
	for _, exp := range snap.Exposed {
		if exp.ResourceID == "docker:container:labeled-app-v33" {
			if exp.ProxyID != "docker:container:real-cdp-v33" {
				t.Fatalf("exposure ProxyID = %q, want real-cdp-v33", exp.ProxyID)
			}
			if len(exp.Hosts) != 1 || exp.Hosts[0] != "app.v33.example.com" {
				t.Fatalf("exposure hosts = %v, want [app.v33.example.com]", exp.Hosts)
			}
			gotExp = true
		}
	}
	for _, e := range snap.Edges {
		if e.Type == string(RelExposedBy) && e.SourceID == "docker:container:labeled-app-v33" {
			if e.TargetID != "docker:container:real-cdp-v33" {
				t.Fatalf("exposed_by TargetID = %q, want real-cdp-v33", e.TargetID)
			}
			gotEdge = true
		}
	}
	if !gotExp || !gotEdge {
		t.Errorf("labeled-app-v33 expected exposure (%v) and exposed_by (%v) via real-cdp-v33", gotExp, gotEdge)
	}
}

func TestBuildTopologyPreservesUnraidPlatformHealthAndParentName(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	resources := []Resource{
		{
			ID:       "agent:tower",
			Type:     ResourceTypeAgent,
			Name:     "Tower",
			Status:   StatusWarning,
			LastSeen: now,
			Sources:  []DataSource{SourceAgent, SourceDocker},
			Health: &ResourceHealth{
				Verdict: HealthAttention,
				Reasons: []ResourceHealthReason{{Code: "warning_alert", Detail: "Tower Array 82%"}},
			},
			Agent: &AgentData{
				Hostname:    "Tower",
				HostProfile: "unraid",
				OSName:      "Unraid",
			},
			Docker: &DockerData{DockerVersion: "27.3.1"},
		},
		{
			ID:         "vm:tower-ubuntu",
			Type:       ResourceTypeVM,
			Name:       "ubuntu-dev",
			ParentName: "Tower",
			Status:     StatusOnline,
			LastSeen:   now,
			Sources:    []DataSource{SourceAgent},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}
	var gotTower, gotVM *TopologyNode
	for i := range snap.Nodes {
		switch snap.Nodes[i].ID {
		case "agent:tower":
			gotTower = &snap.Nodes[i]
		case "vm:tower-ubuntu":
			gotVM = &snap.Nodes[i]
		}
	}
	if gotTower == nil || gotTower.Platform != "unraid" {
		t.Fatalf("tower node = %+v, want platform=unraid", gotTower)
	}
	if gotTower.Health == nil || gotTower.Health.Verdict != HealthAttention || len(gotTower.Health.Reasons) != 1 {
		t.Fatalf("tower health = %+v, want attention with 1 reason", gotTower.Health)
	}
	if gotVM == nil || gotVM.ParentName != "Tower" {
		t.Fatalf("vm node = %+v, want ParentName=Tower", gotVM)
	}

	anon, ok := BuildTopology(resources, TopologyOptions{Now: now, Anonymize: true})
	if !ok {
		t.Fatal("expected anonymized topology")
	}
	var sawAnonUnraid bool
	for _, node := range anon.Nodes {
		if node.Type == string(ResourceTypeAgent) {
			if node.Platform != "unraid" {
				t.Fatalf("anonymized unraid host platform = %q, want unraid: %+v", node.Platform, node)
			}
			sawAnonUnraid = true
		}
		if node.Health != nil {
			for _, r := range node.Health.Reasons {
				if r.Detail != "" {
					t.Fatalf("anonymized health reason detail leaked: %+v", r)
				}
			}
		}
		if node.ParentName == "Tower" {
			t.Fatalf("anonymized node leaked ParentName=Tower: %+v", node)
		}
	}
	if !sawAnonUnraid {
		t.Fatalf("expected anonymized unraid host node in %+v", anon.Nodes)
	}
}

func TestBuildTopologyDeduplicatesProxmoxLXCDockerHostOntoGuest(t *testing.T) {
	now := time.Date(2026, 12, 10, 17, 0, 0, 0, time.UTC)
	pveID := "pve:delly"
	guestID := "pve:delly:ct:105"
	dockHostID := "docker:host:proxmox-lxc-docker:homelab:delly:105"
	resources := []Resource{
		{
			ID:       pveID,
			Type:     ResourceTypeAgent,
			Name:     "delly",
			Status:   StatusOnline,
			LastSeen: now,
			Proxmox:  &ProxmoxData{NodeName: "delly"},
		},
		{
			ID:       guestID,
			Type:     ResourceTypeSystemContainer,
			Name:     "frigate-ct",
			Status:   StatusOnline,
			ParentID: &pveID,
			LastSeen: now,
			Proxmox:  &ProxmoxData{SourceID: "homelab:delly:105", NodeName: "delly"},
		},
		{
			ID:       dockHostID,
			Type:     "docker-host",
			Name:     "frigate-ct",
			Status:   StatusOnline,
			LastSeen: now,
			Docker:   &DockerData{HostSourceID: "proxmox-lxc-docker:homelab:delly:105"},
		},
		{
			ID:       "docker:frigate/app",
			Type:     ResourceTypeAppContainer,
			Name:     "frigate",
			Status:   StatusOnline,
			ParentID: &dockHostID,
			LastSeen: now,
			Docker:   &DockerData{Image: "ghcr.io/blakeblackshear/frigate:stable"},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology")
	}
	var gotContainer *TopologyNode
	for i := range snap.Nodes {
		if snap.Nodes[i].ID == dockHostID {
			t.Fatalf("expected proxmox-lxc-docker host %q to be deduplicated, got %+v", dockHostID, snap.Nodes[i])
		}
		if snap.Nodes[i].ID == "docker:frigate/app" {
			gotContainer = &snap.Nodes[i]
		}
	}
	if gotContainer == nil {
		t.Fatalf("expected container node in %+v", snap.Nodes)
	}
	if gotContainer.ParentID != guestID || gotContainer.ParentName != "frigate-ct" {
		t.Fatalf("container parent = (%q, %q), want (%q, %q)", gotContainer.ParentID, gotContainer.ParentName, guestID, "frigate-ct")
	}
	var foundRunsOn bool
	for _, e := range snap.Edges {
		if e.SourceID == "docker:frigate/app" && e.TargetID == guestID && e.Type == string(RelRunsOn) {
			foundRunsOn = true
		}
	}
	if !foundRunsOn {
		t.Fatalf("expected runs_on edge from container to enclosing Proxmox guest, edges=%+v", snap.Edges)
	}

	// Focusing on the folded docker-host ID resolves cleanly to the enclosing guest neighborhood.
	focused, ok := BuildTopology(resources, TopologyOptions{Now: now, ResourceID: dockHostID})
	if !ok || focused.Summary.NodeCount < 2 {
		t.Fatalf("expected focused topology for folded host ID, ok=%v summary=%+v", ok, focused.Summary)
	}
}

// A probed Docker host keeps the ID it was found under. Its guest's ID changes
// with the node the guest runs on.
func TestBuildTopologyFoldsProbedDockerHostAfterGuestMovesNode(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	nodesFor := func(sourceID string) []TopologyNode {
		snap, ok := BuildTopology([]Resource{
			{ID: "ct-105", Type: ResourceTypeSystemContainer, Name: "frigate", Status: StatusOnline, LastSeen: now, Proxmox: &ProxmoxData{SourceID: sourceID}},
			{ID: "dock-105", Type: ResourceTypeAgent, Name: "frigate", Status: StatusOnline, LastSeen: now, Docker: &DockerData{HostSourceID: "proxmox-lxc-docker:homelab:delly:105"}},
		}, TopologyOptions{Now: now})
		if !ok {
			t.Fatal("expected topology")
		}
		return snap.Nodes
	}
	if got := nodesFor("homelab:minipc:105"); len(got) != 1 || got[0].ID != "ct-105" {
		t.Fatalf("moved guest: nodes = %+v, want only ct-105", got)
	}
	if got := nodesFor("office:delly:105"); len(got) != 2 {
		t.Fatalf("guest of another connection: nodes = %+v, want both", got)
	}
}

func TestBuildTopology_PBSDatastoreTypeAndSwarmPorts(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	hostID := "pve:node:pve1"
	vmID := "pve:qemu:101"
	pbsID := "pbs:datastore:offsite"
	swarmHostID := "docker:host:swarm-mgr"
	swarmSvcID := "docker:service:api"

	resources := []Resource{
		{
			ID:         hostID,
			Type:       ResourceTypeAgent,
			Technology: "proxmox",
			Name:       "pve1",
			Status:     StatusOnline,
			LastSeen:   now,
			Proxmox:    &ProxmoxData{NodeName: "pve1"},
		},
		{
			ID:         vmID,
			Type:       ResourceTypeVM,
			Technology: "proxmox",
			Name:       "app-vm",
			Status:     StatusOnline,
			ParentID:   &hostID,
			LastSeen:   now,
			Proxmox:    &ProxmoxData{NodeName: "pve1", VMID: 101},
		},
		{
			ID:         pbsID,
			Type:       ResourceTypeStorage,
			Technology: "pbs",
			Name:       "offsite",
			Status:     StatusOnline,
			LastSeen:   now,
			Storage: &StorageMeta{
				Type: "pbs-datastore",
				TopConsumers: []StorageConsumerMeta{
					{ResourceID: vmID, ResourceType: ResourceTypeVM, Name: "app-vm", DiskCount: 1},
				},
			},
		},
		{
			ID:       swarmHostID,
			Type:     ResourceTypeAgent,
			Name:     "swarm-mgr",
			Status:   StatusOnline,
			LastSeen: now,
			Docker:   &DockerData{Hostname: "swarm-mgr"},
		},
		{
			ID:       swarmSvcID,
			Type:     ResourceTypeDockerService,
			Name:     "api",
			Status:   StatusOnline,
			ParentID: &swarmHostID,
			LastSeen: now,
			Docker: &DockerData{
				ServiceName: "api",
				EndpointPorts: []DockerServicePortMeta{
					{PublishedPort: 8443, TargetPort: 8080, Protocol: "tcp"},
					{PublishedPort: 51820, TargetPort: 51820, Protocol: "udp"},
				},
			},
		},
	}

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected topology snapshot")
	}

	var foundProtectedBy bool
	for _, e := range snap.Edges {
		if e.SourceID == vmID && e.TargetID == pbsID && e.Type == string(RelProtectedBy) {
			foundProtectedBy = true
		}
		if e.SourceID == vmID && e.TargetID == pbsID && e.Type == string(RelStoresOn) {
			t.Fatalf("native pbs-datastore emitted stores_on instead of protected_by: %+v", e)
		}
	}
	if !foundProtectedBy {
		t.Fatalf("expected protected_by edge from %q to %q, edges=%+v", vmID, pbsID, snap.Edges)
	}

	var svcNode *TopologyNode
	for i := range snap.Nodes {
		if snap.Nodes[i].ID == swarmSvcID {
			svcNode = &snap.Nodes[i]
			break
		}
	}
	if svcNode == nil {
		t.Fatalf("expected Swarm service node %q in topology", swarmSvcID)
	}
	if len(svcNode.PublishedPorts) != 2 || svcNode.PublishedPorts[0] != "51820/udp" || svcNode.PublishedPorts[1] != "8443" {
		t.Fatalf("Swarm PublishedPorts = %v, want [51820/udp 8443]", svcNode.PublishedPorts)
	}
}

func TestBuildTopology_StorageUsesFullConsumerIDsAndFallsBackToTopConsumers(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()

	hostID := "pve:node:pve1"
	pbsFullID := "pbs:storage:backups-full"
	pbsFallbackID := "pbs:storage:backups-fallback"
	poolFullID := "pve:storage:tank-full"

	resources := []Resource{
		{
			ID:       hostID,
			Type:     ResourceTypeAgent,
			Name:     "pve1",
			Status:   StatusOnline,
			LastSeen: now,
			Proxmox:  &ProxmoxData{NodeName: "pve1"},
		},
	}

	allGuestIDs := make([]string, 0, 8)
	topFive := make([]StorageConsumerMeta, 0, 5)
	for i := 1; i <= 8; i++ {
		id := fmt.Sprintf("pve:qemu:%d", 100+i)
		allGuestIDs = append(allGuestIDs, id)
		if i <= 5 {
			topFive = append(topFive, StorageConsumerMeta{
				ResourceID:   id,
				ResourceType: ResourceTypeVM,
				Name:         fmt.Sprintf("vm-%d", i),
				DiskCount:    1,
			})
		}
		resources = append(resources, Resource{
			ID:       id,
			Type:     ResourceTypeVM,
			Name:     fmt.Sprintf("vm-%d", i),
			Status:   StatusOnline,
			ParentID: &hostID,
			LastSeen: now,
			Proxmox:  &ProxmoxData{NodeName: "pve1", VMID: 100 + i},
		})
	}

	resources = append(resources,
		Resource{
			ID:         pbsFullID,
			Type:       ResourceTypeStorage,
			Technology: "pbs",
			Name:       "backups-full",
			Status:     StatusOnline,
			LastSeen:   now,
			Storage: &StorageMeta{
				Type:          "pbs-datastore",
				ConsumerCount: len(allGuestIDs),
				ConsumerIDs:   allGuestIDs,
				TopConsumers:  topFive,
			},
		},
		Resource{
			ID:         pbsFallbackID,
			Type:       ResourceTypeStorage,
			Technology: "pbs",
			Name:       "backups-fallback",
			Status:     StatusOnline,
			LastSeen:   now,
			Storage: &StorageMeta{
				Type:         "pbs-datastore",
				TopConsumers: topFive[:2],
			},
		},
		Resource{
			ID:       poolFullID,
			Type:     ResourceTypeStorage,
			Name:     "tank-full",
			Status:   StatusOnline,
			LastSeen: now,
			Storage: &StorageMeta{
				Type:          "zfspool",
				Content:       "images",
				ConsumerCount: len(allGuestIDs),
				ConsumerIDs:   allGuestIDs,
				TopConsumers:  topFive,
			},
		},
	)

	snap, ok := BuildTopology(resources, TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected BuildTopology to succeed")
	}

	protectedFull := make(map[string]bool)
	protectedFallback := make(map[string]bool)
	storedFull := make(map[string]bool)
	for _, e := range snap.Edges {
		switch {
		case e.TargetID == pbsFullID && e.Type == string(RelProtectedBy):
			protectedFull[e.SourceID] = true
		case e.TargetID == pbsFallbackID && e.Type == string(RelProtectedBy):
			protectedFallback[e.SourceID] = true
		case e.TargetID == poolFullID && e.Type == string(RelStoresOn):
			storedFull[e.SourceID] = true
		}
	}

	if len(protectedFull) != len(allGuestIDs) {
		t.Fatalf("PBS full protected_by count = %d, want %d", len(protectedFull), len(allGuestIDs))
	}
	if len(storedFull) != len(allGuestIDs) {
		t.Fatalf("pool full stores_on count = %d, want %d", len(storedFull), len(allGuestIDs))
	}
	for _, id := range allGuestIDs {
		if !protectedFull[id] {
			t.Errorf("missing protected_by edge for %q", id)
		}
		if !storedFull[id] {
			t.Errorf("missing stores_on edge for %q", id)
		}
	}
	if len(protectedFallback) != 2 || !protectedFallback[allGuestIDs[0]] || !protectedFallback[allGuestIDs[1]] {
		t.Fatalf("PBS TopConsumers fallback protected_by = %v, want first 2 guests", protectedFallback)
	}
}
