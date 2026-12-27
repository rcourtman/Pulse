package unifiedresources

import "testing"

func TestResolveTopLevelSystemsTopLevelSourceMatrix(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name      string
		resources []Resource
		wantCount int
		same      [][2]string
		different [][2]string
	}{
		{
			name: "agent and docker host share one top-level system",
			resources: []Resource{
				topLevelTestAgent("agent-host", "tower.local", "machine-1", "agent-1"),
				topLevelTestDockerHost("docker-host", "tower.local", "docker-runtime-1", "agent-1"),
			},
			wantCount: 1,
			same:      [][2]string{{"agent-host", "docker-host"}},
		},
		{
			name: "agent and docker host share one top-level system when hostnames differ only by fqdn form",
			resources: []Resource{
				topLevelTestAgentWithoutMachineID("agent-host", "qnap.local", "agent-1"),
				topLevelTestDockerHost("docker-host", "qnap", "docker-runtime-1", ""),
			},
			wantCount: 1,
			same:      [][2]string{{"agent-host", "docker-host"}},
		},
		{
			name: "agent and proxmox node share one top-level system",
			resources: []Resource{
				topLevelTestAgent("agent-host", "tower.local", "machine-1", "agent-1"),
				topLevelTestProxmoxNode("proxmox-node", "tower", "proxmox-1", "https://tower.local:8006"),
			},
			wantCount: 1,
			same:      [][2]string{{"agent-host", "proxmox-node"}},
		},
		{
			name: "agent and truenas share one top-level system",
			resources: []Resource{
				topLevelTestAgent("agent-host", "archive.local", "machine-1", "agent-1"),
				topLevelTestTrueNAS("truenas-system", "archive.local"),
			},
			wantCount: 1,
			same:      [][2]string{{"agent-host", "truenas-system"}},
		},
		{
			name: "agent and vmware host share one top-level system",
			resources: []Resource{
				topLevelTestAgent("agent-host", "esxi-01.lab.local", "machine-1", "agent-1"),
				topLevelTestVMwareHost("vmware-host", "esxi-01.lab.local", "vc-1", "machine-1"),
			},
			wantCount: 1,
			same:      [][2]string{{"agent-host", "vmware-host"}},
		},
		{
			name: "agent and pbs share one top-level system",
			resources: []Resource{
				topLevelTestAgent("agent-host", "backup.local", "machine-1", "agent-1"),
				topLevelTestPBS("pbs-system", "backup.local", "pbs-1"),
			},
			wantCount: 1,
			same:      [][2]string{{"agent-host", "pbs-system"}},
		},
		{
			name: "agent and pmg share one top-level system",
			resources: []Resource{
				topLevelTestAgent("agent-host", "mail.local", "machine-1", "agent-1"),
				topLevelTestPMG("pmg-system", "mail.local", "pmg-1"),
			},
			wantCount: 1,
			same:      [][2]string{{"agent-host", "pmg-system"}},
		},
		{
			name: "kubernetes cluster remains separate even when the managing agent id is shared",
			resources: []Resource{
				topLevelTestAgent("agent-host", "cluster-host.local", "machine-1", "agent-1"),
				topLevelTestK8sCluster("cluster-1", "cluster-1", "agent-1", "https://cluster-host.local:6443"),
			},
			wantCount: 2,
			different: [][2]string{{"agent-host", "cluster-1"}},
		},
		{
			name: "equal-priority hostname-only hosts stay separate",
			resources: []Resource{
				topLevelTestAgentWithoutMachineID("host-a", "shared.local", "agent-1"),
				topLevelTestAgentWithoutMachineID("host-b", "shared.local", "agent-2"),
			},
			wantCount: 2,
			different: [][2]string{{"host-a", "host-b"}},
		},
		{
			name: "lower-priority fallback stays separate when host ownership is ambiguous",
			resources: []Resource{
				topLevelTestAgentWithoutMachineID("host-a", "shared.local", "agent-1"),
				topLevelTestAgentWithoutMachineID("host-b", "shared.local", "agent-2"),
				topLevelTestPBS("pbs-a", "shared.local", "pbs-1"),
			},
			wantCount: 3,
			different: [][2]string{
				{"host-a", "host-b"},
				{"host-a", "pbs-a"},
				{"host-b", "pbs-a"},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resolver := ResolveTopLevelSystems(tc.resources)
			if resolver.Count() != tc.wantCount {
				t.Fatalf("ResolveTopLevelSystems() count = %d, want %d", resolver.Count(), tc.wantCount)
			}
			assertTopLevelSystemGroupPairs(t, resolver, tc.same, tc.different)
		})
	}
}

func TestResolveTopLevelSystemsMixedEnvironmentCharacterization(t *testing.T) {
	t.Parallel()
	resolver := ResolveTopLevelSystems([]Resource{
		topLevelTestAgent("agent-host", "tower.local", "machine-1", "agent-1"),
		topLevelTestDockerHost("docker-host", "tower.local", "docker-runtime-1", "agent-1"),
		topLevelTestProxmoxNode("proxmox-node", "tower", "proxmox-1", "https://tower.local:8006"),
		topLevelTestPBS("pbs-system", "tower.local", "pbs-1"),
		topLevelTestPMG("pmg-system", "mail.local", "pmg-1"),
		topLevelTestK8sCluster("cluster-1", "cluster-1", "agent-1", "https://tower.local:6443"),
	})

	if resolver.Count() != 3 {
		t.Fatalf("ResolveTopLevelSystems() count = %d, want 3", resolver.Count())
	}

	assertTopLevelSystemGroupPairs(t, resolver,
		[][2]string{
			{"agent-host", "docker-host"},
			{"agent-host", "proxmox-node"},
			{"agent-host", "pbs-system"},
		},
		[][2]string{
			{"agent-host", "pmg-system"},
			{"agent-host", "cluster-1"},
			{"pbs-system", "cluster-1"},
			{"pmg-system", "cluster-1"},
		},
	)
}

func TestResolveTopLevelSystemsExplainsStandaloneSystem(t *testing.T) {
	t.Parallel()
	resolver := ResolveTopLevelSystems([]Resource{
		topLevelTestAgent("agent-host", "tower.local", "machine-1", "agent-1"),
	})

	records := resolver.records()
	if len(records) != 1 {
		t.Fatalf("expected one monitored-system record, got %d", len(records))
	}

	explanation := records[0].Explanation
	if explanation.Summary == "" {
		t.Fatal("expected standalone monitored system to carry an explanation summary")
	}
	if len(explanation.Reasons) != 1 || explanation.Reasons[0].Kind != "standalone" {
		t.Fatalf("expected standalone explanation reason, got %+v", explanation.Reasons)
	}
	if len(explanation.Surfaces) != 1 || explanation.Surfaces[0].Source != "agent" {
		t.Fatalf("expected one agent surface, got %+v", explanation.Surfaces)
	}
}

func TestResolveTopLevelSystemsExplainsStrongIdentityAndHostnameAttachment(t *testing.T) {
	t.Parallel()
	resolver := ResolveTopLevelSystems([]Resource{
		topLevelTestAgent("agent-host", "tower.local", "machine-1", "agent-1"),
		topLevelTestDockerHost("docker-host", "tower.local", "docker-runtime-1", "agent-1"),
		topLevelTestPBS("pbs-system", "tower.local", "pbs-1"),
	})

	records := resolver.records()
	if len(records) != 1 {
		t.Fatalf("expected one monitored-system record, got %d", len(records))
	}

	reasons := records[0].Explanation.Reasons
	if len(reasons) < 2 {
		t.Fatalf("expected multiple grouping reasons, got %+v", reasons)
	}

	if !hasGroupingReason(reasons, "shared-identity", "agent-id") {
		t.Fatalf("expected shared agent identity reason, got %+v", reasons)
	}
	if !hasGroupingReason(reasons, "exact-host-attachment", "exact-host") {
		t.Fatalf("expected exact hostname attachment reason, got %+v", reasons)
	}
	if len(records[0].Explanation.Surfaces) != 3 {
		t.Fatalf("expected three grouped surfaces, got %+v", records[0].Explanation.Surfaces)
	}
}

func TestResolveTopLevelSystemsOrdersReasonsForSameOwner(t *testing.T) {
	t.Parallel()
	resources := []Resource{
		topLevelTestProxmoxNode("node", "tower.lab", "pve-1", "https://tower.lab:8006"),
		topLevelTestAgent("exact", "tower.lab", "machine-1", "agent-1"),
		topLevelTestAgent("short", "tower", "machine-2", "agent-2"),
	}
	// Both agents attach to the same owner in one pass. Their reasons are
	// different, so deduplication cannot hide a change in order.
	for trial := 0; trial < 64; trial++ {
		resolver := ResolveTopLevelSystems(resources)
		records := resolver.records()
		if len(records) != 1 {
			t.Fatalf("trial %d: got %d records, want one owner", trial, len(records))
		}
		assertTopLevelSystemGroupPairs(t, resolver, [][2]string{{"node", "exact"}, {"node", "short"}}, nil)
		explanation := records[0].Explanation
		if len(explanation.Reasons) != 2 ||
			explanation.Reasons[0].Kind != "exact-host-attachment" ||
			explanation.Reasons[1].Kind != "hostname-form-attachment" {
			t.Fatalf("trial %d: want exact then short hostname attachment, got %+v", trial, explanation.Reasons)
		}
		const wantSummary = "Counts as one monitored system because Pulse merged 3 top-level views into one canonical system using a unique exact hostname attachment and a unique short-vs-FQDN hostname attachment."
		if explanation.Summary != wantSummary {
			t.Fatalf("trial %d: grouping summary = %q, want %q", trial, explanation.Summary, wantSummary)
		}
	}
}

func TestHasMatchingMonitoredSystemDoesNotMergeKubernetesCandidateBySharedAgentID(t *testing.T) {
	t.Parallel()
	registry := NewRegistry(nil)
	registry.IngestRecords(SourceAgent, []IngestRecord{
		{
			SourceID: "host-1",
			Resource: topLevelTestAgent("host-1", "tower.local", "machine-1", "agent-1"),
		},
	})

	if candidateMatchesMonitoredSystem(registry, MonitoredSystemCandidate{
		Type:     ResourceTypeK8sCluster,
		AgentID:  "agent-1",
		Hostname: "tower.local",
		HostURL:  "https://tower.local:6443",
	}) {
		t.Fatal("expected kubernetes candidate to remain separate from the underlying host")
	}
}

func TestMonitoredSystemCandidateAllowsHostAttachment(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		candidate MonitoredSystemCandidate
		want      bool
	}{
		{
			name: "rejects kubernetes cluster even with host evidence",
			candidate: MonitoredSystemCandidate{
				Type:     ResourceTypeK8sCluster,
				Hostname: "tower.local",
				HostURL:  "https://tower.local:6443",
			},
			want: false,
		},
		{
			name: "rejects non unique ip evidence",
			candidate: MonitoredSystemCandidate{
				Type:    ResourceTypeAgent,
				HostURL: "http://0.0.0.0",
			},
			want: false,
		},
		{
			name: "allows exact hostname for host backed resource",
			candidate: MonitoredSystemCandidate{
				Type:     ResourceTypeAgent,
				Hostname: "tower.local",
			},
			want: true,
		},
		{
			name: "allows routable ip for host backed resource",
			candidate: MonitoredSystemCandidate{
				Type:    ResourceTypeAgent,
				HostURL: "https://10.20.30.40:9443",
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := monitoredSystemCandidateAllowsHostAttachment(tt.candidate); got != tt.want {
				t.Fatalf("monitoredSystemCandidateAllowsHostAttachment() = %v, want %v", got, tt.want)
			}
		})
	}
}

func assertTopLevelSystemGroupPairs(t *testing.T, resolver TopLevelSystemResolver, same, different [][2]string) {
	t.Helper()

	for _, pair := range same {
		left, right := resolver.resourceToGroup[pair[0]], resolver.resourceToGroup[pair[1]]
		if left == "" || right == "" {
			t.Fatalf("expected resolver group ids for %q and %q, got %q and %q", pair[0], pair[1], left, right)
		}
		if left != right {
			t.Fatalf("expected %q and %q to share a group, got %q and %q", pair[0], pair[1], left, right)
		}
	}

	for _, pair := range different {
		left, right := resolver.resourceToGroup[pair[0]], resolver.resourceToGroup[pair[1]]
		if left == "" || right == "" {
			t.Fatalf("expected resolver group ids for %q and %q, got %q and %q", pair[0], pair[1], left, right)
		}
		if left == right {
			t.Fatalf("expected %q and %q to remain separate, both resolved to %q", pair[0], pair[1], left)
		}
	}
}

func hasGroupingReason(
	reasons []MonitoredSystemGroupingReason,
	kind string,
	signal string,
) bool {
	for _, reason := range reasons {
		if reason.Kind == kind && reason.Signal == signal {
			return true
		}
	}
	return false
}

func topLevelTestAgent(id, hostname, machineID, agentID string) Resource {
	resource := topLevelTestAgentWithoutMachineID(id, hostname, agentID)
	resource.Identity.MachineID = machineID
	resource.Agent.MachineID = machineID
	return resource
}

func topLevelTestAgentWithoutMachineID(id, hostname, agentID string) Resource {
	return Resource{
		ID:     id,
		Type:   ResourceTypeAgent,
		Name:   hostname,
		Status: StatusOnline,
		Agent: &AgentData{
			AgentID:  agentID,
			Hostname: hostname,
		},
		Identity: ResourceIdentity{
			Hostnames: []string{hostname},
		},
	}
}

func topLevelTestDockerHost(id, hostname, runtimeID, agentID string) Resource {
	return Resource{
		ID:     id,
		Type:   ResourceTypeAgent,
		Name:   hostname,
		Status: StatusOnline,
		Docker: &DockerData{
			HostSourceID: runtimeID,
			AgentID:      agentID,
			Hostname:     hostname,
		},
		Identity: ResourceIdentity{
			Hostnames: []string{hostname},
		},
	}
}

func topLevelTestProxmoxNode(id, nodeName, sourceID, hostURL string) Resource {
	return Resource{
		ID:     id,
		Type:   ResourceTypeAgent,
		Name:   nodeName,
		Status: StatusOnline,
		Proxmox: &ProxmoxData{
			SourceID: sourceID,
			NodeName: nodeName,
			HostURL:  hostURL,
		},
	}
}

func topLevelTestTrueNAS(id, hostname string) Resource {
	return Resource{
		ID:     id,
		Type:   ResourceTypeAgent,
		Name:   hostname,
		Status: StatusOnline,
		TrueNAS: &TrueNASData{
			Hostname: hostname,
		},
		Identity: ResourceIdentity{
			Hostnames: []string{hostname},
		},
	}
}

func topLevelTestVMwareHost(id, hostname, connectionID, hostUUID string) Resource {
	return Resource{
		ID:     id,
		Type:   ResourceTypeAgent,
		Name:   hostname,
		Status: StatusOnline,
		VMware: &VMwareData{
			ConnectionID:    connectionID,
			ManagedObjectID: id,
			EntityType:      "host",
			HostUUID:        hostUUID,
		},
		Identity: ResourceIdentity{
			DMIUUID:   hostUUID,
			Hostnames: []string{hostname},
		},
	}
}

func topLevelTestPBS(id, hostname, instanceID string) Resource {
	return Resource{
		ID:     id,
		Type:   ResourceTypePBS,
		Name:   hostname,
		Status: StatusOnline,
		PBS: &PBSData{
			InstanceID: instanceID,
			Hostname:   hostname,
			HostURL:    "https://" + hostname + ":8007",
		},
	}
}

func topLevelTestPMG(id, hostname, instanceID string) Resource {
	return Resource{
		ID:     id,
		Type:   ResourceTypePMG,
		Name:   hostname,
		Status: StatusOnline,
		PMG: &PMGData{
			InstanceID: instanceID,
			Hostname:   hostname,
		},
	}
}

func topLevelTestK8sCluster(id, clusterID, agentID, server string) Resource {
	return Resource{
		ID:     id,
		Type:   ResourceTypeK8sCluster,
		Name:   clusterID,
		Status: StatusOnline,
		Kubernetes: &K8sData{
			ClusterID:   clusterID,
			ClusterName: clusterID,
			AgentID:     agentID,
			Server:      server,
		},
		Identity: ResourceIdentity{
			Hostnames: []string{clusterID, extractHostname(server)},
		},
	}
}

func TestResolveTopLevelSystemsRebuildsOwnerIndexAtEveryPassAndCall(t *testing.T) {
	t.Parallel()
	platform := topLevelTestProxmoxNode("platform", "alpha.lab", "pve-source", "https://beta.lab:8006")
	platform.Identity.IPAddresses = []string{"192.0.2.8"}
	bridge := topLevelTestDockerHost("bridge", "beta.lab", "bridge-runtime", "")
	bridge.Identity.IPAddresses = []string{"192.0.2.8"}
	leaf := topLevelTestAgent("leaf", "gamma.lab", "leaf-machine", "leaf-agent")
	leaf.Identity.IPAddresses = []string{"192.0.2.8"}
	resources := []Resource{platform, bridge, leaf, topLevelTestK8sCluster("cluster", "cluster-id", "", "https://alpha.lab:6443")}
	// The agent's IP initially matches two distinct better-priority groups.
	// Docker can attach to the platform, but that does not change the first
	// pass's candidate snapshot. A fresh pass must then admit the agent's now
	// unique IP attachment while keeping the Kubernetes cluster apart.
	resolver := ResolveTopLevelSystems(resources)
	if resolver.Count() != 2 {
		t.Fatalf("stale pass index or excluded cluster attachment: %d groups", resolver.Count())
	}
	assertTopLevelSystemGroupPairs(t, resolver, [][2]string{{"platform", "bridge"}, {"platform", "leaf"}}, [][2]string{{"platform", "cluster"}})
	resources[2].Identity.IPAddresses = []string{"192.0.2.9"}
	next := ResolveTopLevelSystems(resources)
	if next.Count() != 3 {
		t.Fatalf("index reused across identity changes: %d groups", next.Count())
	}
	assertTopLevelSystemGroupPairs(t, next, [][2]string{{"platform", "bridge"}}, [][2]string{{"platform", "leaf"}, {"platform", "cluster"}})
}
