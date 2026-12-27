package unifiedresources

import (
	"sort"
	"strings"
)

// Exact production grouping before pass-local owner indexes at
// 70c71ad5b8baa519a6ae5ab255a78d9d5187300e. Keep the immediate-parent
// algorithm for cost comparisons, not the older broad matcher reference.

func resolveTopLevelSystemsBeforeOwnerIndex(resources []Resource) TopLevelSystemResolver {
	if len(resources) == 0 {
		return TopLevelSystemResolver{
			groups:          nil,
			resourceToGroup: map[string]string{},
		}
	}

	nodes := make([]topLevelSystemNode, 0, len(resources))
	for i := range resources {
		node := buildTopLevelSystemNode(&resources[i])
		if node.resource == nil {
			continue
		}
		nodes = append(nodes, node)
	}
	if len(nodes) == 0 {
		return TopLevelSystemResolver{
			groups:          nil,
			resourceToGroup: map[string]string{},
		}
	}

	parent := make([]int, len(nodes))
	for i := range parent {
		parent[i] = i
	}
	groupEvidence := make(map[int][]topLevelSystemGroupingEvidence, len(nodes))

	find := func(id int) int {
		for parent[id] != id {
			parent[id] = parent[parent[id]]
			id = parent[id]
		}
		return id
	}

	union := func(left, right int, evidence topLevelSystemGroupingEvidence) {
		leftRoot := find(left)
		rightRoot := find(right)
		if leftRoot == rightRoot {
			return
		}
		if existing := groupEvidence[leftRoot]; len(existing) > 0 {
			groupEvidence[rightRoot] = append(groupEvidence[rightRoot], existing...)
			delete(groupEvidence, leftRoot)
		}
		parent[leftRoot] = rightRoot
		if evidence.kind != "" {
			groupEvidence[rightRoot] = append(groupEvidence[rightRoot], evidence)
		}
	}

	strongIDOwners := make(map[string]int)
	for i := range nodes {
		for _, strongID := range topLevelSystemOrderedStrongIDs(nodes[i].strongIDs) {
			if existing, ok := strongIDOwners[strongID]; ok {
				union(i, existing, topLevelSystemStrongIDEvidence(nodes[i].resource, nodes[existing].resource, strongID))
				continue
			}
			strongIDOwners[strongID] = i
		}
	}

	matcher := NewIdentityMatcher()
	nodeIDByMatcherID := make(map[string]int, len(nodes))
	for i := range nodes {
		matcherID := topLevelSystemMatcherID(i)
		nodeIDByMatcherID[matcherID] = i
		matcher.Add(matcherID, nodes[i].identity)
	}
	for i := range nodes {
		matches := matcher.findCandidatesAtLeast(nodes[i].identity, HighConfidenceThreshold)
		for _, match := range matches {
			if match.Confidence < HighConfidenceThreshold {
				continue
			}
			existingIndex, ok := nodeIDByMatcherID[match.ID]
			if !ok || existingIndex == i {
				continue
			}
			union(i, existingIndex, topLevelSystemIdentityMatchEvidence(nodes[i].resource, nodes[existingIndex].resource, match.Reason))
		}
	}

	for {
		initialGroups := buildTopLevelSystemReferenceGroups(nodes, parent, groupEvidence)
		bestPriority := int(^uint(0) >> 1)
		for _, group := range initialGroups {
			if group.priority < bestPriority {
				bestPriority = group.priority
			}
		}
		hostOwners, ipOwners := buildTopLevelSystemFallbackOwners(initialGroups)
		hostFormOwners := buildTopLevelSystemHostFormOwners(initialGroups)
		attached := false

		for groupRoot := range nodes {
			group, ok := initialGroups[groupRoot]
			if !ok || !group.attachByHost || group.priority <= bestPriority {
				continue
			}
			target, ok := uniqueBetterTopLevelSystemTargetBeforeOwnerIndex(groupRoot, group, hostOwners, ipOwners, hostFormOwners, initialGroups)
			if !ok {
				continue
			}
			union(groupRoot, target.root, target.evidence)
			attached = true
		}

		if !attached {
			finalGroups := buildTopLevelSystemReferenceGroups(nodes, parent, groupEvidence)
			orderedGroups := make([]topLevelSystemReferenceGroup, 0, len(finalGroups))
			for _, group := range finalGroups {
				orderedGroups = append(orderedGroups, group)
			}
			sort.Slice(orderedGroups, func(i, j int) bool {
				if orderedGroups[i].priority != orderedGroups[j].priority {
					return orderedGroups[i].priority < orderedGroups[j].priority
				}
				if len(orderedGroups[i].resources) == 0 || len(orderedGroups[j].resources) == 0 {
					return orderedGroups[i].id < orderedGroups[j].id
				}
				left := monitoredSystemDisplayName(orderedGroups[i].resources, preferredMonitoredSystemResource(orderedGroups[i].resources))
				right := monitoredSystemDisplayName(orderedGroups[j].resources, preferredMonitoredSystemResource(orderedGroups[j].resources))
				if left == right {
					return orderedGroups[i].id < orderedGroups[j].id
				}
				return left < right
			})

			resourceToGroup := make(map[string]string, len(nodes))
			for _, group := range orderedGroups {
				for _, resource := range group.resources {
					if resource == nil || strings.TrimSpace(resource.ID) == "" {
						continue
					}
					resourceToGroup[strings.TrimSpace(resource.ID)] = group.id
				}
			}

			return TopLevelSystemResolver{
				groups:          resolvedReferenceGroups(orderedGroups),
				resourceToGroup: resourceToGroup,
			}
		}
	}
}

func buildTopLevelSystemFallbackOwners(
	groups map[int]topLevelSystemReferenceGroup,
) (map[string]map[int]struct{}, map[string]map[int]struct{}) {
	hostOwners := make(map[string]map[int]struct{})
	ipOwners := make(map[string]map[int]struct{})
	for groupRoot, group := range groups {
		for host := range group.exactHosts {
			bucket := hostOwners[host]
			if bucket == nil {
				bucket = make(map[int]struct{})
				hostOwners[host] = bucket
			}
			bucket[groupRoot] = struct{}{}
		}
		for ip := range group.exactIPs {
			bucket := ipOwners[ip]
			if bucket == nil {
				bucket = make(map[int]struct{})
				ipOwners[ip] = bucket
			}
			bucket[groupRoot] = struct{}{}
		}
	}
	return hostOwners, ipOwners
}

func buildTopLevelSystemHostFormOwners(
	groups map[int]topLevelSystemReferenceGroup,
) map[string]map[int]struct{} {
	owners := make(map[string]map[int]struct{})
	add := func(key string, root int) {
		if key == "" {
			return
		}
		bucket := owners[key]
		if bucket == nil {
			bucket = make(map[int]struct{})
			owners[key] = bucket
		}
		bucket[root] = struct{}{}
	}
	for groupRoot, group := range groups {
		for host := range group.exactHosts {
			comparable := normalizeComparableHostname(host)
			if comparable == "" {
				continue
			}
			add(comparable, groupRoot)
			if short := NormalizeHostname(comparable); short != "" && short != comparable {
				add(short, groupRoot)
			}
		}
	}
	return owners
}

func uniqueBetterTopLevelSystemTargetBeforeOwnerIndex(
	groupRoot int,
	group topLevelSystemReferenceGroup,
	hostOwners map[string]map[int]struct{},
	ipOwners map[string]map[int]struct{},
	hostFormOwners map[string]map[int]struct{},
	groups map[int]topLevelSystemReferenceGroup,
) (topLevelSystemFallbackTarget, bool) {
	targets := make(map[int]topLevelSystemGroupingEvidence)
	candidateRoots := make(map[int]struct{})
	for host := range group.exactHosts {
		comparable := normalizeComparableHostname(host)
		if comparable == "" {
			continue
		}
		for root := range hostFormOwners[comparable] {
			if root != groupRoot && groups[root].priority < group.priority {
				candidateRoots[root] = struct{}{}
			}
		}
		if short := NormalizeHostname(comparable); short != "" && short != comparable {
			for root := range hostFormOwners[short] {
				if root != groupRoot && groups[root].priority < group.priority {
					candidateRoots[root] = struct{}{}
				}
			}
		}
	}

	for _, host := range topLevelSystemSortedSet(group.exactHosts) {
		for _, targetRoot := range topLevelSystemBetterRoots(hostOwners[host], groups, group.priority) {
			if targetRoot == groupRoot {
				continue
			}
			if groups[targetRoot].priority >= group.priority {
				continue
			}
			if _, ok := targets[targetRoot]; !ok {
				targets[targetRoot] = topLevelSystemAttachmentEvidence(
					group,
					groups[targetRoot],
					"exact-host-attachment",
					"exact-host",
					host,
				)
			}
		}
	}
	for _, targetRoot := range topLevelSystemSortedRoots(candidateRoots) {
		if targetRoot == groupRoot {
			continue
		}
		if groups[targetRoot].priority >= group.priority {
			continue
		}
		if _, ok := targets[targetRoot]; ok {
			continue
		}
		if value, ok := topLevelSystemShortFormHostMatchValue(group.exactHosts, groups[targetRoot].exactHosts); ok {
			targets[targetRoot] = topLevelSystemAttachmentEvidence(
				group,
				groups[targetRoot],
				"hostname-form-attachment",
				"short-hostname",
				value,
			)
		}
	}
	for _, ip := range topLevelSystemSortedSet(group.exactIPs) {
		for _, targetRoot := range topLevelSystemBetterRoots(ipOwners[ip], groups, group.priority) {
			if targetRoot == groupRoot {
				continue
			}
			if groups[targetRoot].priority >= group.priority {
				continue
			}
			if _, ok := targets[targetRoot]; !ok {
				targets[targetRoot] = topLevelSystemAttachmentEvidence(
					group,
					groups[targetRoot],
					"exact-ip-attachment",
					"exact-ip",
					ip,
				)
			}
		}
	}

	if len(targets) != 1 {
		return topLevelSystemFallbackTarget{}, false
	}
	for targetRoot, evidence := range targets {
		return topLevelSystemFallbackTarget{
			root:     targetRoot,
			evidence: evidence,
		}, true
	}
	return topLevelSystemFallbackTarget{}, false
}

func topLevelSystemSortedRoots(values map[int]struct{}) []int {
	out := make([]int, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Ints(out)
	return out
}

func topLevelSystemBetterRoots(values map[int]struct{}, groups map[int]topLevelSystemReferenceGroup, priority int) []int {
	var out []int
	for root := range values {
		if groups[root].priority < priority {
			out = append(out, root)
		}
	}
	sort.Ints(out)
	return out
}

// topLevelSystemReferenceGroup keeps the set-based membership the reference
// grouping works on beside the group it resolves to.
type topLevelSystemReferenceGroup struct {
	topLevelSystemResolvedGroup
	exactHosts    map[string]struct{}
	exactIPs      map[string]struct{}
	strongIDs     map[string]struct{}
	hostsShared   bool
	ipsShared     bool
	strongsShared bool
}

func resolvedReferenceGroups(groups []topLevelSystemReferenceGroup) []topLevelSystemResolvedGroup {
	resolved := make([]topLevelSystemResolvedGroup, 0, len(groups))
	for _, group := range groups {
		resolved = append(resolved, group.topLevelSystemResolvedGroup)
	}
	return resolved
}

type topLevelSystemNode struct {
	resource     *Resource
	identity     ResourceIdentity
	strongIDs    map[string]struct{}
	exactHosts   map[string]struct{}
	exactIPs     map[string]struct{}
	priority     int
	attachByHost bool
}

func mergeTopLevelSet(dst map[string]struct{}, shared *bool, src map[string]struct{}) map[string]struct{} {
	if len(src) == 0 {
		return dst
	}
	if len(dst) == 0 {
		*shared = true
		return src
	}
	if *shared {
		cloned := make(map[string]struct{}, len(dst)+len(src))
		for k := range dst {
			cloned[k] = struct{}{}
		}
		dst = cloned
		*shared = false
	}
	for k := range src {
		dst[k] = struct{}{}
	}
	return dst
}

func buildTopLevelSystemReferenceGroups(
	nodes []topLevelSystemNode,
	parent []int,
	groupEvidence map[int][]topLevelSystemGroupingEvidence,
) map[int]topLevelSystemReferenceGroup {
	find := func(id int) int {
		for parent[id] != id {
			parent[id] = parent[parent[id]]
			id = parent[id]
		}
		return id
	}

	rootSlot := make([]int, len(nodes))
	for i := range rootSlot {
		rootSlot[i] = -1
	}
	resSlab := make([]*Resource, len(nodes))
	groupList := make([]topLevelSystemReferenceGroup, 0, len(nodes))
	groupRoots := make([]int, 0, len(nodes))
	for i := range nodes {
		root := find(i)
		slot := rootSlot[root]
		if slot < 0 {
			rootSlot[root] = len(groupList)
			groupRoots = append(groupRoots, root)
			resSlab[i] = nodes[i].resource
			groupList = append(groupList, topLevelSystemReferenceGroup{
				topLevelSystemResolvedGroup: topLevelSystemResolvedGroup{
					resources:    resSlab[i : i+1 : i+1],
					priority:     nodes[i].priority,
					attachByHost: nodes[i].attachByHost,
				},
				exactHosts:    nodes[i].exactHosts,
				exactIPs:      nodes[i].exactIPs,
				strongIDs:     nodes[i].strongIDs,
				hostsShared:   len(nodes[i].exactHosts) > 0,
				ipsShared:     len(nodes[i].exactIPs) > 0,
				strongsShared: len(nodes[i].strongIDs) > 0,
			})
			continue
		}
		group := &groupList[slot]
		group.resources = append(group.resources, nodes[i].resource)
		if nodes[i].priority < group.priority {
			group.priority = nodes[i].priority
		}
		if nodes[i].attachByHost {
			group.attachByHost = true
		}
		group.exactHosts = mergeTopLevelSet(group.exactHosts, &group.hostsShared, nodes[i].exactHosts)
		group.exactIPs = mergeTopLevelSet(group.exactIPs, &group.ipsShared, nodes[i].exactIPs)
		group.strongIDs = mergeTopLevelSet(group.strongIDs, &group.strongsShared, nodes[i].strongIDs)
	}

	groups := make(map[int]topLevelSystemReferenceGroup, len(groupList))
	for idx, root := range groupRoots {
		group := groupList[idx]
		group.id = topLevelSystemGroupID(group)
		group.strongIDList = topLevelSystemOrderedStrongIDs(group.strongIDs)
		group.evidence = groupEvidence[root]
		groups[root] = group
	}

	return groups
}

func appendUniqueTrimmedSet(existing []string, extra map[string]struct{}) []string {
	if len(existing) == 0 && len(extra) == 0 {
		return []string{}
	}
	// Fast stack-backed dedup for the common small-cardinality case.
	if len(existing)+len(extra) <= 8 {
		var buf [8]string
		n := 0
		add := func(v string) {
			v = strings.TrimSpace(v)
			if v == "" {
				return
			}
			for _, prev := range buf[:n] {
				if prev == v {
					return
				}
			}
			buf[n] = v
			n++
		}
		for _, v := range existing {
			add(v)
		}
		if len(extra) == 1 {
			for v := range extra {
				add(v)
			}
		} else if len(extra) > 1 {
			for _, v := range topLevelSystemSortedSet(extra) {
				add(v)
			}
		}
		if n == 0 {
			return []string{}
		}
		out := make([]string, n)
		copy(out, buf[:n])
		return out
	}
	values := make([]string, 0, len(existing)+len(extra))
	values = append(values, existing...)
	values = append(values, topLevelSystemSortedSet(extra)...)
	return uniqueStrings(values)
}

func buildTopLevelSystemNode(resource *Resource) topLevelSystemNode {
	if resource == nil {
		return topLevelSystemNode{}
	}

	exactHosts := topLevelSystemExactHosts(resource)
	exactIPs := topLevelSystemExactIPs(resource)
	identity := resource.Identity
	identity.MACAddresses = cloneStringSlice(identity.MACAddresses)
	identity.Hostnames = appendUniqueTrimmedSet(identity.Hostnames, exactHosts)
	identity.IPAddresses = appendUniqueTrimmedSet(identity.IPAddresses, exactIPs)

	return topLevelSystemNode{
		resource:     resource,
		identity:     identity,
		strongIDs:    topLevelSystemStrongIDs(resource),
		exactHosts:   exactHosts,
		exactIPs:     exactIPs,
		priority:     monitoredSystemResourcePriority(resource),
		attachByHost: monitoredSystemAllowsHostAttachmentFromSets(resource.Type, exactHosts, exactIPs),
	}
}

func topLevelSystemStrongIDs(resource *Resource) map[string]struct{} {
	if resource == nil {
		return nil
	}
	var ids map[string]struct{}
	add := func(prefix, raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		if ids == nil {
			ids = make(map[string]struct{}, 4)
		}
		ids[prefix+trimmed] = struct{}{}
	}

	if canonical := resource.Canonical; canonical != nil {
		add("primary:", canonical.PrimaryID)
	}
	add("resource:", resource.ID)
	add("machine:", resource.Identity.MachineID)
	if resource.Agent != nil {
		add("agent:", resource.Agent.AgentID)
	}
	if resource.Docker != nil {
		add("docker:", resource.Docker.HostSourceID)
		add("agent:", resource.Docker.AgentID)
	}
	if resource.Proxmox != nil {
		add("proxmox:", resource.Proxmox.SourceID)
	}
	if resource.PBS != nil {
		add("pbs:", resource.PBS.InstanceID)
	}
	if resource.PMG != nil {
		add("pmg:", resource.PMG.InstanceID)
	}
	if resource.Kubernetes != nil {
		add("k8s:", resource.Kubernetes.ClusterID)
	}
	if resource.VMware != nil {
		add("vmware-host:", resource.VMware.HostUUID)
	}

	return ids
}

func topLevelSystemExactHosts(resource *Resource) map[string]struct{} {
	if resource == nil {
		return nil
	}
	var hosts map[string]struct{}
	add := func(candidate string) {
		if normalized := topLevelSystemNormalizeHost(candidate); normalized != "" {
			if hosts == nil {
				hosts = make(map[string]struct{}, 4)
			}
			hosts[normalized] = struct{}{}
		}
	}
	if resource.Agent != nil {
		add(canonicalAgentHostname(resource))
	}
	if resource.Docker != nil {
		add(canonicalDockerHostname(resource))
	}
	if resource.PBS != nil {
		add(canonicalPBSHostname(resource))
		add(extractHostname(strings.TrimSpace(resource.PBS.HostURL)))
	}
	if resource.PMG != nil {
		add(canonicalPMGHostname(resource))
	}
	if resource.TrueNAS != nil {
		add(canonicalTrueNASHostname(resource))
	}
	if resource.VMware != nil {
		add(canonicalVMwareHostname(*resource))
	}
	if resource.Proxmox != nil {
		add(canonicalProxmoxNodeName(resource))
		add(extractHostname(strings.TrimSpace(resource.Proxmox.HostURL)))
	}
	if resource.Kubernetes != nil {
		add(extractHostname(strings.TrimSpace(resource.Kubernetes.Server)))
	}
	if resource.Canonical != nil {
		add(strings.TrimSpace(resource.Canonical.Hostname))
	}
	return hosts
}

func topLevelSystemExactIPs(resource *Resource) map[string]struct{} {
	if resource == nil {
		return nil
	}
	var ips map[string]struct{}
	addIP := func(candidate string) {
		if normalized := NormalizeIP(candidate); normalized != "" && !isNonUniqueIP(normalized) {
			if ips == nil {
				ips = make(map[string]struct{}, 2)
			}
			ips[normalized] = struct{}{}
		}
	}
	for _, candidate := range resource.Identity.IPAddresses {
		addIP(candidate)
	}
	if resource.Proxmox != nil {
		if raw := strings.TrimSpace(resource.Proxmox.HostURL); raw != "" {
			addIP(extractHostname(raw))
		}
	}
	if resource.PBS != nil {
		if raw := strings.TrimSpace(resource.PBS.HostURL); raw != "" {
			addIP(extractHostname(raw))
		}
	}
	if resource.Kubernetes != nil {
		if raw := strings.TrimSpace(resource.Kubernetes.Server); raw != "" {
			addIP(extractHostname(raw))
		}
	}
	return ips
}

func monitoredSystemAllowsHostAttachmentFromSets(resourceType ResourceType, hosts, ips map[string]struct{}) bool {
	if len(hosts) == 0 && len(ips) == 0 {
		return false
	}
	return monitoredSystemAllowsHostAttachmentMinValues(resourceType, topLevelSystemMinSetValue(hosts), topLevelSystemMinSetValue(ips), true)
}

func topLevelSystemGroupID(group topLevelSystemReferenceGroup) string {
	if bestStrongID := topLevelSystemBestStrongID(group.strongIDs); bestStrongID != "" {
		return bestStrongID
	}

	if minHost := topLevelSystemMinSetValue(group.exactHosts); minHost != "" {
		return "host:" + minHost
	}
	if minIP := topLevelSystemMinSetValue(group.exactIPs); minIP != "" {
		return "ip:" + minIP
	}

	preferred := preferredMonitoredSystemResource(group.resources)
	if preferred != nil {
		if resourceID := strings.TrimSpace(preferred.ID); resourceID != "" {
			return "resource:" + resourceID
		}
	}
	return "resource:unknown"
}

func topLevelSystemBestStrongID(values map[string]struct{}) string {
	best := ""
	for value := range values {
		if best == "" || topLevelSystemStrongIDLess(value, best) {
			best = value
		}
	}
	return best
}

func topLevelSystemOrderedStrongIDs(values map[string]struct{}) []string {
	ordered := topLevelSystemSortedSet(values)
	if len(ordered) > 1 {
		sort.SliceStable(ordered, func(i, j int) bool {
			return topLevelSystemStrongIDLess(ordered[i], ordered[j])
		})
	}
	return ordered
}

func topLevelSystemAttachmentEvidence(
	fromGroup topLevelSystemReferenceGroup,
	toGroup topLevelSystemReferenceGroup,
	kind string,
	signal string,
	value string,
) topLevelSystemGroupingEvidence {
	return topLevelSystemGroupingEvidence{
		kind:     kind,
		signal:   signal,
		value:    strings.TrimSpace(value),
		fromType: topLevelSystemPreferredGroupType(fromGroup),
		toType:   topLevelSystemPreferredGroupType(toGroup),
	}
}

func topLevelSystemPreferredGroupType(group topLevelSystemReferenceGroup) string {
	return monitoredSystemType(preferredMonitoredSystemResource(group.resources))
}

func topLevelSystemMinSetValue(values map[string]struct{}) string {
	minVal := ""
	first := true
	for value := range values {
		if first || value < minVal {
			minVal = value
			first = false
		}
	}
	return minVal
}

func topLevelSystemSortedSet(values map[string]struct{}) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func topLevelSystemShortFormHostMatchValue(
	leftHosts map[string]struct{},
	rightHosts map[string]struct{},
) (string, bool) {
	if len(leftHosts) == 0 || len(rightHosts) == 0 {
		return "", false
	}
	rightOrdered := topLevelSystemSortedSet(rightHosts)
	for _, left := range topLevelSystemSortedSet(leftHosts) {
		for _, right := range rightOrdered {
			if left == right {
				continue
			}
			if HostnamesEquivalent(left, right) {
				return topLevelSystemHostMatchValue(left, right), true
			}
		}
	}
	return "", false
}
