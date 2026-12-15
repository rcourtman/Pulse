package unifiedresources

import (
	"strings"
	"unicode/utf8"
)

func RefreshCanonicalIdentity(resource *Resource) {
	if resource == nil {
		return
	}

	hostname := canonicalHostname(resource)
	displayName := firstTrimmed(resource.Name, hostname, resource.ID)
	platformID := canonicalPlatformID(resource)
	primaryID := canonicalPrimaryID(resource)
	aliases := canonicalAliases(resource, primaryID, platformID, hostname)

	if displayName == "" && hostname == "" && platformID == "" && primaryID == "" && len(aliases) == 0 {
		resource.Canonical = nil
		return
	}

	supersededIDs := []string{}
	if len(resource.SupersededCanonicalIDs) > 0 {
		supersededIDs = uniqueTrimmed(resource.SupersededCanonicalIDs...)
	}

	resource.Canonical = &CanonicalIdentity{
		DisplayName:   displayName,
		Hostname:      hostname,
		PlatformID:    platformID,
		PrimaryID:     primaryID,
		Aliases:       aliases,
		SupersededIDs: supersededIDs,
	}
}

func canonicalPrimaryID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if nodeID := canonicalProxmoxNodePrimaryID(resource); nodeID != "" {
		return nodeID
	}
	if isDockerChildResource(resource) {
		if id := dockerChildTargetID(resource, resource.MetricsTarget); id != "" {
			return string(CanonicalResourceType(resource.Type)) + ":" + id
		}
		if id := dockerChildTargetID(resource, resource.DiscoveryTarget); id != "" {
			return string(CanonicalResourceType(resource.Type)) + ":" + id
		}
		if identity := canonicalDockerSwarmNodePrimaryID(resource); identity != "" {
			return identity
		}
		return strings.TrimSpace(resource.ID)
	}
	if identity := formatTargetIdentity(resource.MetricsTarget); identity != "" {
		return identity
	}
	if identity := formatTargetIdentity(resource.DiscoveryTarget); identity != "" {
		return identity
	}
	if runtimeID := strings.TrimSpace(canonicalDockerRuntimeID(resource)); runtimeID != "" {
		return "docker-host:" + runtimeID
	}
	if clusterID := strings.TrimSpace(canonicalKubernetesClusterID(resource)); clusterID != "" {
		switch CanonicalResourceType(resource.Type) {
		case ResourceTypeK8sCluster, ResourceTypeK8sNode, ResourceTypePod, ResourceTypeK8sDeployment:
			return "k8s:" + clusterID
		}
	}
	if agentID := strings.TrimSpace(canonicalAgentID(resource)); agentID != "" {
		return "agent:" + agentID
	}
	if instanceID := strings.TrimSpace(canonicalPBSInstanceID(resource)); instanceID != "" {
		return "pbs:" + instanceID
	}
	if instanceID := strings.TrimSpace(canonicalPMGInstanceID(resource)); instanceID != "" {
		return "pmg:" + instanceID
	}
	if identity := canonicalVMwarePrimaryID(resource); identity != "" {
		return identity
	}
	if targetID := strings.TrimSpace(canonicalAvailabilityTargetID(resource)); targetID != "" {
		return "availability:" + targetID
	}
	return strings.TrimSpace(resource.ID)
}

func canonicalProxmoxNodePrimaryID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if CanonicalResourceType(resource.Type) != ResourceTypeAgent || resource.Proxmox == nil {
		return ""
	}
	sourceID := strings.TrimSpace(resource.Proxmox.SourceID)
	if sourceID == "" {
		return ""
	}
	return "node:" + sourceID
}

func canonicalAliases(resource *Resource, primaryID, platformID, hostname string) []string {
	// Every resource offers about two dozen optional alias candidates.
	// uniqueTrimmed copies the survivors into its own slice, so gather the
	// candidates on the stack instead of allocating and twice regrowing a
	// throwaway slice for each resource on every ingest (#2199). Unusually
	// long hostname or superseded-ID lists still fall back to the heap.
	var scratch [32]string
	values := append(scratch[:0], resource.SupersededCanonicalIDs...)
	if isDockerChildResource(resource) {
		// Docker placement identifies the command host, not the collected
		// object. Indexing that host on every child makes the real host's
		// otherwise unique hostname and agent ID ambiguous.
		values = append(values, primaryID)
		if CanonicalResourceType(resource.Type) == ResourceTypeDockerSwarmNode {
			values = append(values, canonicalDockerNodeID(resource), canonicalDockerNodeName(resource))
		}
		values = append(values,
			dockerChildTargetID(resource, resource.MetricsTarget),
			dockerChildTargetID(resource, resource.DiscoveryTarget),
			platformID, hostname, resource.Name, resource.Identity.MachineID, resource.ID,
		)
		return uniqueTrimmed(append(values, resource.Identity.Hostnames...)...)
	}
	values = append(values,
		primaryID,
		targetResourceID(resource.MetricsTarget),
		targetAgentID(resource.DiscoveryTarget),
		targetResourceID(resource.DiscoveryTarget),
		canonicalDockerNodeID(resource),
		canonicalDockerNodeName(resource),
		canonicalDockerRuntimeID(resource),
		canonicalKubernetesClusterID(resource),
		canonicalAgentID(resource),
		canonicalPBSInstanceID(resource),
		canonicalPMGInstanceID(resource),
		canonicalVMwareManagedObjectID(resource),
		canonicalVMwareHostUUID(resource),
		canonicalAvailabilityTargetID(resource),
		canonicalAvailabilityAddress(resource),
		platformID,
		hostname,
		strings.TrimSpace(resource.Identity.MachineID),
		strings.TrimSpace(resource.ID),
	)
	values = append(values, resource.Identity.Hostnames...)
	// Alert evaluation references host-agent resources as "agent:{hostID}"
	// (see alerts.hostResourceID). A merged PVE-node + pulse-agent resource
	// takes "node:..." as its primary ID, so the prefixed agent ref must be
	// indexed explicitly or per-resource policy lookups miss (#1497).
	if agentID := strings.TrimSpace(canonicalAgentID(resource)); agentID != "" {
		values = append(values, "agent:"+agentID)
	}
	if resource.Proxmox != nil {
		// Only the node owns its node identity. Guests and storage inherit
		// the parent's NodeIdentity and NodeAliases for presentation and
		// search, but as aliases they would make every child answer to the
		// node's alert resource ID, so one node alert painted every guest.
		if CanonicalResourceType(resource.Type) == ResourceTypeAgent {
			values = append(
				values,
				strings.TrimSpace(resource.Proxmox.NodeIdentity),
				strings.TrimSpace(resource.Proxmox.NodeName),
			)
			values = append(values, resource.Proxmox.NodeAliases...)
		}
		// PVE disk alerts predate the unified resource registry and retain a
		// path-shaped resource reference. Resolve it to this exact physical
		// disk so a UI mute reaches both new and restored occurrences (#2112).
		if CanonicalResourceType(resource.Type) == ResourceTypePhysicalDisk && resource.PhysicalDisk != nil &&
			strings.TrimSpace(resource.Proxmox.Instance) != "" && strings.TrimSpace(resource.Proxmox.NodeName) != "" &&
			strings.TrimSpace(resource.PhysicalDisk.DevPath) != "" {
			values = append(values, ProxmoxPhysicalDiskAlertResourceID(
				resource.Proxmox.Instance, resource.Proxmox.NodeName, resource.PhysicalDisk.DevPath,
			))
		}
	}

	return uniqueTrimmed(values...)
}

func canonicalPlatformID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if isDockerChildResource(resource) {
		return firstTrimmed(
			dockerChildTargetID(resource, resource.MetricsTarget),
			dockerChildTargetID(resource, resource.DiscoveryTarget),
			resource.Name, resource.ID,
		)
	}
	return firstTrimmed(
		canonicalProxmoxNodeName(resource),
		canonicalAgentHostname(resource),
		canonicalDockerHostname(resource),
		canonicalPBSHostname(resource),
		canonicalPMGHostname(resource),
		canonicalTrueNASHostname(resource),
		canonicalAvailabilityAddress(resource),
		canonicalKubernetesPlatformID(resource),
		resource.Name,
		resource.ID,
	)
}

func canonicalHostname(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if isDockerChildResource(resource) {
		return firstIdentityHostname(resource.Identity)
	}
	return firstTrimmed(
		firstIdentityHostname(resource.Identity),
		canonicalAgentHostname(resource),
		canonicalDockerHostname(resource),
		canonicalPBSHostname(resource),
		canonicalPMGHostname(resource),
		canonicalTrueNASHostname(resource),
		canonicalAvailabilityAddress(resource),
	)
}

func isDockerChildResource(resource *Resource) bool {
	if resource == nil {
		return false
	}
	if resource.Docker == nil {
		return false
	}
	switch CanonicalResourceType(resource.Type) {
	case ResourceTypeAppContainer, ResourceTypeDockerService, ResourceTypeDockerImage,
		ResourceTypeDockerVolume, ResourceTypeDockerNetwork, ResourceTypeDockerTask,
		ResourceTypeDockerSwarmNode, ResourceTypeDockerSecret, ResourceTypeDockerConfig:
		return true
	}
	return false
}

func dockerChildTargetID(resource *Resource, target interface {
	GetResourceType() string
	GetResourceID() string
}) string {
	if target == nil || CanonicalResourceType(ResourceType(target.GetResourceType())) != CanonicalResourceType(resource.Type) {
		return ""
	}
	id := targetResourceID(target)
	// A container's history key carries its Docker host
	// (DockerContainerMetricID). Its identity stays the container ID.
	if resource.Docker != nil {
		if containerID := strings.TrimSpace(resource.Docker.ContainerID); containerID != "" &&
			id == DockerContainerMetricID(resource.Docker.HostSourceID, containerID) {
			return containerID
		}
	}
	return id
}

func canonicalProxmoxNodeName(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(resource.Proxmox.NodeName)
}

func canonicalAgentHostname(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.Agent == nil {
		return ""
	}
	return strings.TrimSpace(resource.Agent.Hostname)
}

func canonicalDockerHostname(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.Docker == nil {
		return ""
	}
	return strings.TrimSpace(resource.Docker.Hostname)
}

func canonicalPBSHostname(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.PBS == nil {
		return ""
	}
	return strings.TrimSpace(resource.PBS.Hostname)
}

func canonicalPMGHostname(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.PMG == nil {
		return ""
	}
	return strings.TrimSpace(resource.PMG.Hostname)
}

func canonicalTrueNASHostname(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.TrueNAS == nil {
		return ""
	}
	return strings.TrimSpace(resource.TrueNAS.Hostname)
}

func canonicalAvailabilityTargetID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.Availability == nil {
		return ""
	}
	return strings.TrimSpace(resource.Availability.TargetID)
}

func canonicalAvailabilityAddress(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.Availability == nil {
		return ""
	}
	return strings.TrimSpace(resource.Availability.Address)
}

func canonicalKubernetesPlatformID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.Kubernetes == nil {
		return ""
	}
	return firstTrimmed(
		resource.Kubernetes.NodeName,
		resource.Kubernetes.ClusterName,
		resource.Kubernetes.SourceName,
		resource.Kubernetes.Context,
		resource.Kubernetes.ClusterID,
	)
}

func canonicalAgentID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.Agent != nil {
		if id := strings.TrimSpace(resource.Agent.AgentID); id != "" {
			return id
		}
	}
	if resource.Kubernetes != nil {
		if id := strings.TrimSpace(resource.Kubernetes.AgentID); id != "" {
			return id
		}
	}
	if resource.DiscoveryTarget != nil {
		if id := strings.TrimSpace(resource.DiscoveryTarget.AgentID); id != "" {
			return id
		}
	}
	return ""
}

func canonicalDockerRuntimeID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.Docker != nil {
		if id := strings.TrimSpace(resource.Docker.HostSourceID); id != "" {
			return id
		}
	}
	return ""
}

func canonicalDockerSwarmNodePrimaryID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if CanonicalResourceType(resource.Type) != ResourceTypeDockerSwarmNode || resource.Docker == nil {
		return ""
	}
	nodeID := firstTrimmed(resource.Docker.NodeID, resource.Docker.NodeName, resource.Name)
	if nodeID == "" {
		return ""
	}
	scope := firstTrimmed(dockerSwarmClusterKeyFromMeta(resource.Docker.Swarm), resource.Docker.HostSourceID)
	if scope == "" {
		return "docker-swarm-node:" + nodeID
	}
	return "docker-swarm-node:" + scope + ":" + nodeID
}

func canonicalDockerNodeID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.Docker == nil {
		return ""
	}
	return strings.TrimSpace(resource.Docker.NodeID)
}

func canonicalDockerNodeName(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.Docker == nil {
		return ""
	}
	return strings.TrimSpace(resource.Docker.NodeName)
}

func canonicalKubernetesClusterID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.Kubernetes == nil {
		return ""
	}
	return firstTrimmed(resource.Kubernetes.ClusterID)
}

func canonicalPBSInstanceID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.PBS == nil {
		return ""
	}
	return strings.TrimSpace(resource.PBS.InstanceID)
}

func canonicalPMGInstanceID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.PMG == nil {
		return ""
	}
	return strings.TrimSpace(resource.PMG.InstanceID)
}

func canonicalVMwarePrimaryID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.VMware == nil {
		return ""
	}
	managedObjectID := strings.TrimSpace(resource.VMware.ManagedObjectID)
	if managedObjectID == "" {
		return ""
	}
	entityType := strings.TrimSpace(resource.VMware.EntityType)
	if entityType == "" {
		entityType = string(CanonicalResourceType(resource.Type))
	}
	connectionID := strings.TrimSpace(resource.VMware.ConnectionID)
	if connectionID != "" {
		return "vmware:" + connectionID + ":" + entityType + ":" + managedObjectID
	}
	return "vmware:" + entityType + ":" + managedObjectID
}

func canonicalVMwareManagedObjectID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.VMware == nil {
		return ""
	}
	return strings.TrimSpace(resource.VMware.ManagedObjectID)
}

func canonicalVMwareHostUUID(resource *Resource) string {
	if resource == nil {
		return ""
	}
	if resource.VMware == nil {
		return ""
	}
	return strings.TrimSpace(resource.VMware.HostUUID)
}

func firstIdentityHostname(identity ResourceIdentity) string {
	for _, hostname := range identity.Hostnames {
		if trimmed := strings.TrimSpace(hostname); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func formatTargetIdentity(target interface {
	GetResourceType() string
	GetResourceID() string
}) string {
	if target == nil {
		return ""
	}
	resourceType := string(CanonicalResourceType(ResourceType(strings.TrimSpace(target.GetResourceType()))))
	resourceID := strings.TrimSpace(target.GetResourceID())
	if resourceType == "" || resourceID == "" {
		return ""
	}
	return resourceType + ":" + resourceID
}

func targetResourceID(target interface{ GetResourceID() string }) string {
	if target == nil {
		return ""
	}
	return strings.TrimSpace(target.GetResourceID())
}

func targetAgentID(target interface{ GetAgentID() string }) string {
	if target == nil {
		return ""
	}
	return strings.TrimSpace(target.GetAgentID())
}

func firstTrimmed(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func scanLowerASCIIHash(s string) (ascii, hasUpper bool, hash uint32) {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			return false, false, 0
		}
		if c >= 'A' && c <= 'Z' {
			hasUpper = true
			c += 'a' - 'A'
		}
		h = (h ^ uint32(c)) * 16777619
	}
	if h == 0 {
		h = 1
	}
	return true, hasUpper, h
}

func equalLowerASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func uniqueTrimmed(values ...string) []string {
	// Canonical aliases usually contain only a handful of non-empty unique
	// identities among many optional inputs. Keep small ASCII vocabularies
	// stack-only without allocating lowercase key strings or maps, and size
	// the returned slice to the exact deduplicated count.
	var smallAliases [24]string
	var smallKeys [24]string
	var smallHashes [24]uint32
	var smallCount int
	var hasNonASCII bool
	var seen map[string]struct{}
	var aliases []string
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if seen != nil {
			key := strings.ToLower(trimmed)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			aliases = append(aliases, trimmed)
			continue
		}

		ascii, hasUpper, h := scanLowerASCIIHash(trimmed)
		var key string
		duplicate := false
		if ascii {
			for i := 0; i < smallCount; i++ {
				prevHash := smallHashes[i]
				if prevHash == h {
					if !hasUpper && smallKeys[i] != "" {
						if smallKeys[i] == trimmed {
							duplicate = true
							break
						}
					} else if equalLowerASCII(smallAliases[i], trimmed) {
						duplicate = true
						break
					}
				} else if hasNonASCII && prevHash == 0 && equalLowerASCII(smallKeys[i], trimmed) {
					duplicate = true
					break
				}
			}
		} else {
			hasNonASCII = true
			key = strings.ToLower(trimmed)
			for i := 0; i < smallCount; i++ {
				prevKey := smallKeys[i]
				if prevKey == "" {
					prevKey = strings.ToLower(smallAliases[i])
					smallKeys[i] = prevKey
				}
				if prevKey == key {
					duplicate = true
					break
				}
			}
		}
		if duplicate {
			continue
		}
		if smallCount < len(smallAliases) {
			smallAliases[smallCount] = trimmed
			smallHashes[smallCount] = h
			if !ascii {
				smallKeys[smallCount] = key
			} else if !hasUpper {
				smallKeys[smallCount] = trimmed
			}
			smallCount++
			continue
		}

		seen = make(map[string]struct{}, min(len(values), 64))
		for i := 0; i < smallCount; i++ {
			prevKey := smallKeys[i]
			if prevKey == "" {
				prevKey = strings.ToLower(smallAliases[i])
			}
			seen[prevKey] = struct{}{}
		}
		aliases = make([]string, smallCount, min(len(values), 32))
		copy(aliases, smallAliases[:smallCount])
		if key == "" {
			if ascii && !hasUpper {
				key = trimmed
			} else {
				key = strings.ToLower(trimmed)
			}
		}
		seen[key] = struct{}{}
		aliases = append(aliases, trimmed)
	}
	if seen != nil {
		return aliases
	}
	if smallCount == 0 {
		return []string{}
	}
	out := make([]string, smallCount)
	copy(out, smallAliases[:smallCount])
	return out
}

func (target *DiscoveryTarget) GetResourceType() string {
	if target == nil {
		return ""
	}
	return target.ResourceType
}

func (target *DiscoveryTarget) GetAgentID() string {
	if target == nil {
		return ""
	}
	return target.AgentID
}

func (target *DiscoveryTarget) GetResourceID() string {
	if target == nil {
		return ""
	}
	return target.ResourceID
}

func (target *MetricsTarget) GetResourceType() string {
	if target == nil {
		return ""
	}
	return target.ResourceType
}

func (target *MetricsTarget) GetResourceID() string {
	if target == nil {
		return ""
	}
	return target.ResourceID
}
