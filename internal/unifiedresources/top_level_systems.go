package unifiedresources

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// HighConfidenceThreshold is the minimum IdentityMatcher confidence to merge
// two host entries as the same physical machine. Matches at or above this
// threshold (machine-id, DMI UUID, hostname+MAC) are considered safe.
// Lower-confidence matches (hostname-only, IP-only) are left separate.
const HighConfidenceThreshold = 0.90

// TopLevelSystemResolver groups infrastructure resources into canonical
// top-level monitored systems using one shared identity contract.
type TopLevelSystemResolver struct {
	groups          []topLevelSystemResolvedGroup
	resourceToGroup map[string]string
}

type topLevelSystemResolvedGroup struct {
	id             string
	resources      []*Resource
	exactHosts     map[string]struct{}
	exactIPs       map[string]struct{}
	strongIDs      map[string]struct{}
	strongIDList   []string
	priority       int
	attachByHost   bool
	hostsShared    bool
	ipsShared      bool
	strongsShared  bool
	explanation    MonitoredSystemGroupingExplanation
	evidence       []topLevelSystemGroupingEvidence
	explanationSet bool
}

func (g topLevelSystemResolvedGroup) strongIDSet() map[string]struct{} {
	if g.strongIDs != nil {
		return cloneStringSet(g.strongIDs)
	}
	if len(g.strongIDList) == 0 {
		return map[string]struct{}{}
	}
	set := make(map[string]struct{}, len(g.strongIDList))
	for _, key := range g.strongIDList {
		set[key] = struct{}{}
	}
	return set
}

func (g topLevelSystemResolvedGroup) groupingExplanation() MonitoredSystemGroupingExplanation {
	if g.explanationSet {
		return g.explanation
	}
	return topLevelSystemGroupingExplanation(g, g.evidence)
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

type topLevelSystemGroupingEvidence struct {
	kind     string
	signal   string
	value    string
	fromType string
	toType   string
}

type topLevelSystemFallbackTarget struct {
	root     int
	evidence topLevelSystemGroupingEvidence
}

type topLevelSystemStringSlab struct {
	buf []string
}

func (s *topLevelSystemStringSlab) allocSlice(values []string) []string {
	if len(values) == 0 {
		return emptyTopLevelStrings
	}
	rem := cap(s.buf) - len(s.buf)
	if len(values) > rem {
		s.buf = make([]string, 0, max(cap(s.buf), max(len(values)*4, 256)))
	}
	start := len(s.buf)
	end := start + len(values)
	s.buf = s.buf[:end]
	dst := s.buf[start:end:end]
	copy(dst, values)
	return dst
}

var emptyTopLevelStrings = []string{}

type topLevelSystemFastNode struct {
	resource     *Resource
	identity     ResourceIdentity
	strongIDs    []string
	exactHosts   []string
	exactIPs     []string
	priority     int
	attachByHost bool
}

type topLevelSystemFastGroup struct {
	root         int
	resources    []*Resource
	exactHosts   []string
	exactIPs     []string
	strongIDs    []string
	priority     int
	attachByHost bool
}

type topLevelSystemFastFallbackIndex struct {
	hosts     map[string][]int
	ips       map[string][]int
	hostForms map[string][]int
}

func mergeSortedUniqueStrings(dst, src []string) []string {
	if len(src) == 0 {
		return dst
	}
	if len(dst) == 0 {
		return src
	}
	out := make([]string, 0, len(dst)+len(src))
	i, j := 0, 0
	for i < len(dst) && j < len(src) {
		if dst[i] < src[j] {
			out = append(out, dst[i])
			i++
		} else if src[j] < dst[i] {
			out = append(out, src[j])
			j++
		} else {
			out = append(out, dst[i])
			i++
			j++
		}
	}
	out = append(out, dst[i:]...)
	out = append(out, src[j:]...)
	return out
}

func mergeSortedStrongIDs(dst, src []string) []string {
	if len(src) == 0 {
		return dst
	}
	if len(dst) == 0 {
		return src
	}
	out := make([]string, 0, len(dst)+len(src))
	i, j := 0, 0
	for i < len(dst) && j < len(src) {
		if dst[i] == src[j] {
			out = append(out, dst[i])
			i++
			j++
		} else if topLevelSystemStrongIDLess(dst[i], src[j]) {
			out = append(out, dst[i])
			i++
		} else {
			out = append(out, src[j])
			j++
		}
	}
	out = append(out, dst[i:]...)
	out = append(out, src[j:]...)
	return out
}

func dedupSortedStrings(values []string) []string {
	if len(values) <= 1 {
		return values
	}
	w := 1
	for i := 1; i < len(values); i++ {
		if values[i] != values[w-1] {
			values[w] = values[i]
			w++
		}
	}
	return values[:w]
}

func collectTopLevelStrongIDs(resource *Resource, slab *topLevelSystemStringSlab) []string {
	var stack [16]string
	list := stack[:0]
	add := func(prefix, raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		list = append(list, prefix+trimmed)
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
	if len(list) == 0 {
		return nil
	}
	slices.SortFunc(list, func(a, b string) int {
		if a == b {
			return 0
		}
		if topLevelSystemStrongIDLess(a, b) {
			return -1
		}
		return 1
	})
	return slab.allocSlice(dedupSortedStrings(list))
}

func collectTopLevelExactHosts(resource *Resource, slab *topLevelSystemStringSlab) []string {
	var stack [16]string
	list := stack[:0]
	add := func(candidate string) {
		if normalized := topLevelSystemNormalizeHost(candidate); normalized != "" {
			list = append(list, normalized)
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
	if len(list) == 0 {
		return nil
	}
	slices.Sort(list)
	return slab.allocSlice(dedupSortedStrings(list))
}

func collectTopLevelExactIPs(resource *Resource, slab *topLevelSystemStringSlab) []string {
	var stack [16]string
	list := stack[:0]
	addIP := func(candidate string) {
		if normalized := NormalizeIP(candidate); normalized != "" && !isNonUniqueIP(normalized) {
			list = append(list, normalized)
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
	if len(list) == 0 {
		return nil
	}
	slices.Sort(list)
	return slab.allocSlice(dedupSortedStrings(list))
}

func appendUniqueTrimmedSortedExtra(existing, sortedExtra []string, slab *topLevelSystemStringSlab) []string {
	if len(existing) == 0 && len(sortedExtra) == 0 {
		return emptyTopLevelStrings
	}
	if len(existing)+len(sortedExtra) <= 16 {
		var buf [16]string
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
		for _, v := range sortedExtra {
			add(v)
		}
		return slab.allocSlice(buf[:n])
	}
	values := make([]string, 0, len(existing)+len(sortedExtra))
	values = append(values, existing...)
	values = append(values, sortedExtra...)
	return slab.allocSlice(uniqueStrings(values))
}

func buildTopLevelSystemFastNodes(resources []Resource) []topLevelSystemFastNode {
	slab := topLevelSystemStringSlab{buf: make([]string, 0, len(resources)*8)}
	nodes := make([]topLevelSystemFastNode, 0, len(resources))
	for i := range resources {
		resource := &resources[i]
		if resource == nil {
			continue
		}
		exactHosts := collectTopLevelExactHosts(resource, &slab)
		exactIPs := collectTopLevelExactIPs(resource, &slab)
		identity := resource.Identity
		identity.Hostnames = appendUniqueTrimmedSortedExtra(identity.Hostnames, exactHosts, &slab)
		identity.IPAddresses = appendUniqueTrimmedSortedExtra(identity.IPAddresses, exactIPs, &slab)
		minHost, minIP := "", ""
		if len(exactHosts) > 0 {
			minHost = exactHosts[0]
		}
		if len(exactIPs) > 0 {
			minIP = exactIPs[0]
		}
		nodes = append(nodes, topLevelSystemFastNode{
			resource:     resource,
			identity:     identity,
			strongIDs:    collectTopLevelStrongIDs(resource, &slab),
			exactHosts:   exactHosts,
			exactIPs:     exactIPs,
			priority:     monitoredSystemResourcePriority(resource),
			attachByHost: monitoredSystemAllowsHostAttachmentMinValues(resource.Type, minHost, minIP, len(exactHosts) > 0 || len(exactIPs) > 0),
		})
	}
	return nodes
}

func buildTopLevelSystemFastGroups(nodes []topLevelSystemFastNode, parent []int, rootToSlot []int) []topLevelSystemFastGroup {
	find := func(id int) int {
		for parent[id] != id {
			parent[id] = parent[parent[id]]
			id = parent[id]
		}
		return id
	}
	for i := range rootToSlot {
		rootToSlot[i] = -1
	}
	resSlab := make([]*Resource, len(nodes))
	groups := make([]topLevelSystemFastGroup, 0, len(nodes))
	for i := range nodes {
		root := find(i)
		slot := rootToSlot[root]
		if slot < 0 {
			rootToSlot[root] = len(groups)
			resSlab[i] = nodes[i].resource
			groups = append(groups, topLevelSystemFastGroup{
				root:         root,
				resources:    resSlab[i : i+1 : i+1],
				exactHosts:   nodes[i].exactHosts,
				exactIPs:     nodes[i].exactIPs,
				strongIDs:    nodes[i].strongIDs,
				priority:     nodes[i].priority,
				attachByHost: nodes[i].attachByHost,
			})
			continue
		}
		group := &groups[slot]
		group.resources = append(group.resources, nodes[i].resource)
		if nodes[i].priority < group.priority {
			group.priority = nodes[i].priority
		}
		if nodes[i].attachByHost {
			group.attachByHost = true
		}
		group.exactHosts = mergeSortedUniqueStrings(group.exactHosts, nodes[i].exactHosts)
		group.exactIPs = mergeSortedUniqueStrings(group.exactIPs, nodes[i].exactIPs)
		group.strongIDs = mergeSortedStrongIDs(group.strongIDs, nodes[i].strongIDs)
	}
	return groups
}

func buildTopLevelSystemFastFallbackIndex(groups []topLevelSystemFastGroup) topLevelSystemFastFallbackIndex {
	minPriority, maxPriority := 0, 0
	havePriority := false
	for i := range groups {
		p := groups[i].priority
		if !havePriority {
			minPriority = p
			maxPriority = p
			havePriority = true
			continue
		}
		if p < minPriority {
			minPriority = p
		} else if p > maxPriority {
			maxPriority = p
		}
	}
	if !havePriority || minPriority == maxPriority {
		return topLevelSystemFastFallbackIndex{}
	}
	var slots []int
	for slot := range groups {
		if groups[slot].priority < maxPriority {
			slots = append(slots, slot)
		}
	}
	slices.SortFunc(slots, func(a, b int) int {
		if groups[a].priority != groups[b].priority {
			return cmp.Compare(groups[a].priority, groups[b].priority)
		}
		return cmp.Compare(groups[a].root, groups[b].root)
	})
	index := topLevelSystemFastFallbackIndex{
		hosts:     make(map[string][]int, len(slots)),
		ips:       make(map[string][]int, len(slots)),
		hostForms: make(map[string][]int, len(slots)*2),
	}
	slabChunkCap := max(len(slots)*3, 4)
	var slab []int
	add := func(owners map[string][]int, key string, slot int) {
		bucket, exists := owners[key]
		if !exists {
			if len(slab) == cap(slab) {
				slab = make([]int, 0, slabChunkCap)
			}
			idx := len(slab)
			slab = append(slab, slot)
			owners[key] = slab[idx : idx+1 : idx+1]
			return
		}
		if len(bucket) == 0 || bucket[len(bucket)-1] != slot {
			owners[key] = append(bucket, slot)
		}
	}
	for _, slot := range slots {
		group := groups[slot]
		for _, host := range group.exactHosts {
			add(index.hosts, host, slot)
			comparable := normalizeComparableHostname(host)
			if comparable != "" {
				add(index.hostForms, comparable, slot)
				if short := NormalizeHostname(comparable); short != "" {
					add(index.hostForms, short, slot)
				}
			}
		}
		for _, ip := range group.exactIPs {
			add(index.ips, ip, slot)
		}
	}
	return index
}

func topLevelSystemShortFormHostMatchSlice(leftOrdered, rightOrdered []string) (string, bool) {
	if len(leftOrdered) == 0 || len(rightOrdered) == 0 {
		return "", false
	}
	for _, left := range leftOrdered {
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

func topLevelSystemFastAttachmentEvidence(
	fromGroup topLevelSystemFastGroup,
	toGroup topLevelSystemFastGroup,
	kind, signal, value string,
) topLevelSystemGroupingEvidence {
	return topLevelSystemGroupingEvidence{
		kind:     kind,
		signal:   signal,
		value:    strings.TrimSpace(value),
		fromType: monitoredSystemType(preferredMonitoredSystemResource(fromGroup.resources)),
		toType:   monitoredSystemType(preferredMonitoredSystemResource(toGroup.resources)),
	}
}

func uniqueBetterTopLevelSystemFastTarget(
	groupSlot int,
	group topLevelSystemFastGroup,
	index topLevelSystemFastFallbackIndex,
	groups []topLevelSystemFastGroup,
) (topLevelSystemFallbackTarget, bool) {
	var target topLevelSystemFallbackTarget
	found := false
	targetSlot := -1
	for _, host := range group.exactHosts {
		for _, candSlot := range index.hosts[host] {
			if groups[candSlot].priority >= group.priority {
				break
			}
			if candSlot == groupSlot {
				continue
			}
			if found && targetSlot != candSlot {
				return topLevelSystemFallbackTarget{}, false
			}
			if !found {
				targetSlot = candSlot
				target = topLevelSystemFallbackTarget{
					root:     groups[candSlot].root,
					evidence: topLevelSystemFastAttachmentEvidence(group, groups[candSlot], "exact-host-attachment", "exact-host", host),
				}
				found = true
			}
		}
	}
	var seenStack [8]int
	seenCount := 0
	var seenMap map[int]struct{}
	markSeen := func(slot int) bool {
		if seenMap != nil {
			if _, ok := seenMap[slot]; ok {
				return false
			}
			seenMap[slot] = struct{}{}
			return true
		}
		for _, prev := range seenStack[:seenCount] {
			if prev == slot {
				return false
			}
		}
		if seenCount < len(seenStack) {
			seenStack[seenCount] = slot
			seenCount++
			return true
		}
		seenMap = make(map[int]struct{}, len(seenStack)+4)
		for _, prev := range seenStack {
			seenMap[prev] = struct{}{}
		}
		seenMap[slot] = struct{}{}
		return true
	}
	for _, host := range group.exactHosts {
		comparable := normalizeComparableHostname(host)
		if comparable == "" {
			continue
		}
		forms := [2]string{comparable, NormalizeHostname(comparable)}
		for i, form := range forms {
			if form == "" || (i == 1 && form == comparable) {
				continue
			}
			for _, candSlot := range index.hostForms[form] {
				if groups[candSlot].priority >= group.priority {
					break
				}
				if candSlot == groupSlot || (found && targetSlot == candSlot) {
					continue
				}
				if !markSeen(candSlot) {
					continue
				}
				if value, ok := topLevelSystemShortFormHostMatchSlice(group.exactHosts, groups[candSlot].exactHosts); ok {
					if found {
						return topLevelSystemFallbackTarget{}, false
					}
					targetSlot = candSlot
					target = topLevelSystemFallbackTarget{
						root:     groups[candSlot].root,
						evidence: topLevelSystemFastAttachmentEvidence(group, groups[candSlot], "hostname-form-attachment", "short-hostname", value),
					}
					found = true
				}
			}
		}
	}
	for _, ip := range group.exactIPs {
		for _, candSlot := range index.ips[ip] {
			if groups[candSlot].priority >= group.priority {
				break
			}
			if candSlot == groupSlot {
				continue
			}
			if found && targetSlot != candSlot {
				return topLevelSystemFallbackTarget{}, false
			}
			if !found {
				targetSlot = candSlot
				target = topLevelSystemFallbackTarget{
					root:     groups[candSlot].root,
					evidence: topLevelSystemFastAttachmentEvidence(group, groups[candSlot], "exact-ip-attachment", "exact-ip", ip),
				}
				found = true
			}
		}
	}
	return target, found
}

func topLevelSystemFastGroupID(group topLevelSystemFastGroup) string {
	if len(group.strongIDs) > 0 {
		return group.strongIDs[0]
	}
	if len(group.exactHosts) > 0 {
		return "host:" + group.exactHosts[0]
	}
	if len(group.exactIPs) > 0 {
		return "ip:" + group.exactIPs[0]
	}
	preferred := preferredMonitoredSystemResource(group.resources)
	if preferred != nil {
		if resourceID := strings.TrimSpace(preferred.ID); resourceID != "" {
			return "resource:" + resourceID
		}
	}
	return "resource:unknown"
}

func parseTopLevelSystemMatcherID(matcherID string) (int, bool) {
	const prefix = "top-level-system:"
	if !strings.HasPrefix(matcherID, prefix) {
		return 0, false
	}
	idx, err := strconv.Atoi(matcherID[len(prefix):])
	if err != nil || idx < 0 {
		return 0, false
	}
	return idx, true
}

// ResolveTopLevelSystems builds the shared top-level system grouping used by
// monitored-system counting and connected-infrastructure inventory surfaces.
func ResolveTopLevelSystems(resources []Resource) TopLevelSystemResolver {
	if len(resources) == 0 {
		return TopLevelSystemResolver{
			groups:          nil,
			resourceToGroup: map[string]string{},
		}
	}

	nodes := buildTopLevelSystemFastNodes(resources)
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
	groupEvidence := make([][]topLevelSystemGroupingEvidence, len(nodes))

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
			groupEvidence[leftRoot] = nil
		}
		parent[leftRoot] = rightRoot
		if evidence.kind != "" {
			groupEvidence[rightRoot] = append(groupEvidence[rightRoot], evidence)
		}
	}

	strongIDOwners := make(map[string]int, len(nodes)*3)
	for i := range nodes {
		for _, strongID := range nodes[i].strongIDs {
			if existing, ok := strongIDOwners[strongID]; ok {
				union(i, existing, topLevelSystemStrongIDEvidence(nodes[i].resource, nodes[existing].resource, strongID))
				continue
			}
			strongIDOwners[strongID] = i
		}
	}

	matcher := NewIdentityMatcher()
	for i := range nodes {
		matcher.Add(topLevelSystemMatcherID(i), nodes[i].identity)
	}
	for i := range nodes {
		matches := matcher.findCandidatesAtLeast(nodes[i].identity, HighConfidenceThreshold)
		for _, match := range matches {
			if match.Confidence < HighConfidenceThreshold {
				continue
			}
			existingIndex, ok := parseTopLevelSystemMatcherID(match.ID)
			if !ok || existingIndex >= len(nodes) || existingIndex == i {
				continue
			}
			union(i, existingIndex, topLevelSystemIdentityMatchEvidence(nodes[i].resource, nodes[existingIndex].resource, match.Reason))
		}
	}

	rootToSlot := make([]int, len(nodes))
	for {
		fastGroups := buildTopLevelSystemFastGroups(nodes, parent, rootToSlot)
		bestPriority := int(^uint(0) >> 1)
		for i := range fastGroups {
			if fastGroups[i].priority < bestPriority {
				bestPriority = fastGroups[i].priority
			}
		}
		hasAttachCandidate := false
		for i := range fastGroups {
			if fastGroups[i].attachByHost && fastGroups[i].priority > bestPriority {
				hasAttachCandidate = true
				break
			}
		}

		attached := false
		if hasAttachCandidate {
			ownerIndex := buildTopLevelSystemFastFallbackIndex(fastGroups)
			// Roots are node indices. Visit them in node order so sibling
			// attachments append their evidence to a shared owner consistently.
			for groupRoot := range nodes {
				slot := rootToSlot[groupRoot]
				if slot < 0 {
					continue
				}
				group := fastGroups[slot]
				if !group.attachByHost || group.priority <= bestPriority {
					continue
				}
				target, ok := uniqueBetterTopLevelSystemFastTarget(slot, group, ownerIndex, fastGroups)
				if !ok {
					continue
				}
				union(groupRoot, target.root, target.evidence)
				attached = true
			}
		}

		if !attached {
			orderedGroups := make([]topLevelSystemResolvedGroup, 0, len(fastGroups))
			displayNames := make([]string, 0, len(fastGroups))
			for i := range fastGroups {
				fg := fastGroups[i]
				name := ""
				if len(fg.resources) > 0 {
					name = monitoredSystemDisplayName(fg.resources, preferredMonitoredSystemResource(fg.resources))
				}
				orderedGroups = append(orderedGroups, topLevelSystemResolvedGroup{
					id:           topLevelSystemFastGroupID(fg),
					resources:    fg.resources,
					strongIDList: fg.strongIDs,
					priority:     fg.priority,
					attachByHost: fg.attachByHost,
					evidence:     groupEvidence[fg.root],
				})
				displayNames = append(displayNames, name)
			}
			sort.Sort(topLevelSystemGroupSort{groups: orderedGroups, displayNames: displayNames})

			resourceToGroup := make(map[string]string, len(nodes))
			for _, group := range orderedGroups {
				for _, resource := range group.resources {
					if resource == nil {
						continue
					}
					if resourceID := strings.TrimSpace(resource.ID); resourceID != "" {
						resourceToGroup[resourceID] = group.id
					}
				}
			}

			return TopLevelSystemResolver{
				groups:          orderedGroups,
				resourceToGroup: resourceToGroup,
			}
		}
	}
}

// GroupIDForResource returns the canonical top-level system group id for a
// resource, or empty when the resource was not part of this resolver.
func (r TopLevelSystemResolver) GroupIDForResource(resource Resource) string {
	return r.resourceToGroup[strings.TrimSpace(resource.ID)]
}

// Count returns the number of grouped top-level monitored systems.
func (r TopLevelSystemResolver) Count() int {
	return len(r.groups)
}

func (r TopLevelSystemResolver) records() []MonitoredSystemRecord {
	records := make([]MonitoredSystemRecord, 0, len(r.groups))
	for _, group := range r.groups {
		records = append(records, monitoredSystemRecordForResolvedGroup(group))
	}
	return records
}

func buildTopLevelSystemResolvedGroups(
	nodes []topLevelSystemNode,
	parent []int,
	groupEvidence map[int][]topLevelSystemGroupingEvidence,
) map[int]topLevelSystemResolvedGroup {
	return buildTopLevelSystemResolvedGroupsState(nodes, parent, groupEvidence, true)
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

type topLevelSystemGroupSort struct {
	groups       []topLevelSystemResolvedGroup
	displayNames []string
}

func (s topLevelSystemGroupSort) Len() int { return len(s.groups) }
func (s topLevelSystemGroupSort) Less(i, j int) bool {
	if s.groups[i].priority != s.groups[j].priority {
		return s.groups[i].priority < s.groups[j].priority
	}
	if len(s.groups[i].resources) == 0 || len(s.groups[j].resources) == 0 || s.displayNames[i] == s.displayNames[j] {
		return s.groups[i].id < s.groups[j].id
	}
	return s.displayNames[i] < s.displayNames[j]
}
func (s topLevelSystemGroupSort) Swap(i, j int) {
	s.groups[i], s.groups[j] = s.groups[j], s.groups[i]
	s.displayNames[i], s.displayNames[j] = s.displayNames[j], s.displayNames[i]
}

func buildTopLevelSystemResolvedGroupsState(
	nodes []topLevelSystemNode,
	parent []int,
	groupEvidence map[int][]topLevelSystemGroupingEvidence,
	finalize bool,
) map[int]topLevelSystemResolvedGroup {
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
	groupList := make([]topLevelSystemResolvedGroup, 0, len(nodes))
	groupRoots := make([]int, 0, len(nodes))
	for i := range nodes {
		root := find(i)
		slot := rootSlot[root]
		if slot < 0 {
			rootSlot[root] = len(groupList)
			groupRoots = append(groupRoots, root)
			resSlab[i] = nodes[i].resource
			groupList = append(groupList, topLevelSystemResolvedGroup{
				resources:     resSlab[i : i+1 : i+1],
				exactHosts:    nodes[i].exactHosts,
				exactIPs:      nodes[i].exactIPs,
				strongIDs:     nodes[i].strongIDs,
				priority:      nodes[i].priority,
				attachByHost:  nodes[i].attachByHost,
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

	groups := make(map[int]topLevelSystemResolvedGroup, len(groupList))
	for idx, root := range groupRoots {
		group := groupList[idx]
		if finalize {
			group.id = topLevelSystemGroupID(group)
			group.explanation = topLevelSystemGroupingExplanation(group, groupEvidence[root])
			group.explanationSet = true
		}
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

// When adding a new top-level monitored-system source, update:
// - topLevelSystemStrongIDs
// - topLevelSystemExactHosts
// - topLevelSystemExactIPs
// - monitoredSystemCandidateStrongIDs when candidate matching is exposed
// - TestResolveTopLevelSystemsTopLevelSourceMatrix
// - TestResolveTopLevelSystemsMixedEnvironmentCharacterization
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

var preformattedTopLevelMatcherIDs = func() [2048]string {
	var ids [2048]string
	for i := range ids {
		ids[i] = "top-level-system:" + strconv.Itoa(i)
	}
	return ids
}()

func topLevelSystemMatcherID(index int) string {
	if index >= 0 && index < len(preformattedTopLevelMatcherIDs) {
		return preformattedTopLevelMatcherIDs[index]
	}
	return "top-level-system:" + strconv.Itoa(index)
}

// A fallback pass sees an immutable group snapshot, even while union updates
// the parents for the next pass. Order each owner bucket by priority once so
// queries visit only better owners, without filtering and sorting it again.
// The index is local to this pass: identity/metadata changes cannot reuse it.
type topLevelSystemFallbackIndex struct {
	hosts     map[string][]int
	ips       map[string][]int
	hostForms map[string][]int
}

func buildTopLevelSystemFallbackIndex(groups map[int]topLevelSystemResolvedGroup) topLevelSystemFallbackIndex {
	minPriority := 0
	maxPriority := 0
	havePriority := false
	for _, group := range groups {
		if !havePriority {
			minPriority = group.priority
			maxPriority = group.priority
			havePriority = true
			continue
		}
		if group.priority < minPriority {
			minPriority = group.priority
		} else if group.priority > maxPriority {
			maxPriority = group.priority
		}
	}
	if !havePriority || minPriority == maxPriority {
		return topLevelSystemFallbackIndex{}
	}
	var roots []int
	for root, group := range groups {
		// A maximum-priority root cannot be better than any query in this
		// snapshot. Omit it only from the temporary candidate index, never
		// from the groups, complete inventory or output.
		if group.priority < maxPriority {
			roots = append(roots, root)
		}
	}
	sort.Slice(roots, func(i, j int) bool {
		if groups[roots[i]].priority != groups[roots[j]].priority {
			return groups[roots[i]].priority < groups[roots[j]].priority
		}
		return roots[i] < roots[j]
	})
	index := topLevelSystemFallbackIndex{
		hosts:     make(map[string][]int, len(roots)),
		ips:       make(map[string][]int, len(roots)),
		hostForms: make(map[string][]int, len(roots)*2),
	}
	slabChunkCap := max(len(roots)*3, 4)
	var slab []int
	add := func(owners map[string][]int, key string, root int) {
		bucket, exists := owners[key]
		if !exists {
			// Allocate the common single-owner slice from one shared slab with
			// cap==1 so a second distinct owner cleanly promotes to its own slice.
			if len(slab) == cap(slab) {
				slab = make([]int, 0, slabChunkCap)
			}
			idx := len(slab)
			slab = append(slab, root)
			owners[key] = slab[idx : idx+1 : idx+1]
			return
		}
		// All aliases of one root are added together, so a last-entry check
		// deduplicates its comparable/short forms without a per-key set.
		if len(bucket) == 0 || bucket[len(bucket)-1] != root {
			owners[key] = append(bucket, root)
		}
	}
	for _, root := range roots {
		group := groups[root]
		for host := range group.exactHosts {
			add(index.hosts, host, root)
			comparable := normalizeComparableHostname(host)
			if comparable != "" {
				add(index.hostForms, comparable, root)
				if short := NormalizeHostname(comparable); short != "" {
					add(index.hostForms, short, root)
				}
			}
		}
		for ip := range group.exactIPs {
			add(index.ips, ip, root)
		}
	}
	return index
}

func uniqueBetterTopLevelSystemTarget(
	groupRoot int,
	group topLevelSystemResolvedGroup,
	index topLevelSystemFallbackIndex,
	groups map[int]topLevelSystemResolvedGroup,
) (topLevelSystemFallbackTarget, bool) {
	var target topLevelSystemFallbackTarget
	found := false
	hosts := topLevelSystemSortedSet(group.exactHosts)
	for _, host := range hosts {
		for _, targetRoot := range index.hosts[host] {
			if groups[targetRoot].priority >= group.priority {
				break
			}
			if targetRoot == groupRoot {
				continue
			}
			if found && target.root != targetRoot {
				// A second distinct qualifying root is ambiguity, regardless
				// of evidence kind or priority. Never pick the first/best one.
				return topLevelSystemFallbackTarget{}, false
			}
			if !found {
				target = topLevelSystemFallbackTarget{root: targetRoot, evidence: topLevelSystemAttachmentEvidence(
					group, groups[targetRoot], "exact-host-attachment", "exact-host", host,
				)}
				found = true
			}
		}
	}
	// The form index is only a candidate filter. Distinct FQDNs sharing a
	// short name still need the full pairwise hostname-equivalence check.
	var seen map[int]struct{}
	for _, host := range hosts {
		comparable := normalizeComparableHostname(host)
		if comparable == "" {
			continue
		}
		forms := [2]string{comparable, NormalizeHostname(comparable)}
		for i, form := range forms {
			if form == "" || (i == 1 && form == comparable) {
				continue
			}
			for _, targetRoot := range index.hostForms[form] {
				if groups[targetRoot].priority >= group.priority {
					break
				}
				if targetRoot == groupRoot || (found && target.root == targetRoot) {
					continue
				}
				if seen == nil {
					seen = make(map[int]struct{}, 4)
				} else if _, ok := seen[targetRoot]; ok {
					continue
				}
				seen[targetRoot] = struct{}{}
				if value, ok := topLevelSystemShortFormHostMatchValue(group.exactHosts, groups[targetRoot].exactHosts); ok {
					if found {
						return topLevelSystemFallbackTarget{}, false
					}
					target = topLevelSystemFallbackTarget{root: targetRoot, evidence: topLevelSystemAttachmentEvidence(
						group, groups[targetRoot], "hostname-form-attachment", "short-hostname", value,
					)}
					found = true
				}
			}
		}
	}
	for _, ip := range topLevelSystemSortedSet(group.exactIPs) {
		for _, targetRoot := range index.ips[ip] {
			if groups[targetRoot].priority >= group.priority {
				break
			}
			if targetRoot == groupRoot {
				continue
			}
			if found && target.root != targetRoot {
				return topLevelSystemFallbackTarget{}, false
			}
			if !found {
				target = topLevelSystemFallbackTarget{root: targetRoot, evidence: topLevelSystemAttachmentEvidence(
					group, groups[targetRoot], "exact-ip-attachment", "exact-ip", ip,
				)}
				found = true
			}
		}
	}
	return target, found
}

func monitoredSystemResourceAllowsHostAttachment(resource *Resource) bool {
	if resource == nil {
		return false
	}
	if CanonicalResourceType(resource.Type) == ResourceTypeK8sCluster {
		return false
	}
	hosts := topLevelSystemExactHosts(resource)
	ips := topLevelSystemExactIPs(resource)
	return monitoredSystemAllowsHostAttachmentFromSets(resource.Type, hosts, ips)
}

func monitoredSystemAllowsHostAttachmentFromSets(resourceType ResourceType, hosts, ips map[string]struct{}) bool {
	if len(hosts) == 0 && len(ips) == 0 {
		return false
	}
	return monitoredSystemAllowsHostAttachmentMinValues(resourceType, topLevelSystemMinSetValue(hosts), topLevelSystemMinSetValue(ips), true)
}

func monitoredSystemAllowsHostAttachmentMinValues(resourceType ResourceType, minHost, minIP string, hasAny bool) bool {
	canonicalType := CanonicalResourceType(resourceType)
	if canonicalType == ResourceTypeK8sCluster || !hasAny {
		return false
	}
	return monitoredSystemCandidateAllowsHostAttachment(MonitoredSystemCandidate{
		Type:     canonicalType,
		Hostname: minHost,
		HostURL:  minIP,
	})
}

func monitoredSystemCandidateAllowsHostAttachment(candidate MonitoredSystemCandidate) bool {
	if CanonicalResourceType(candidate.Type) == ResourceTypeK8sCluster {
		return false
	}
	for _, raw := range []string{
		candidate.Hostname,
		extractHostname(candidate.HostURL),
	} {
		if normalizedIP := NormalizeIP(raw); normalizedIP != "" {
			if !isNonUniqueIP(normalizedIP) {
				return true
			}
			continue
		}
		if topLevelSystemNormalizeHost(raw) != "" {
			return true
		}
	}
	return false
}

func topLevelSystemGroupID(group topLevelSystemResolvedGroup) string {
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

func topLevelSystemStrongIDLess(left, right string) bool {
	leftPrefix, leftValue := topLevelSystemSplitStrongID(left)
	rightPrefix, rightValue := topLevelSystemSplitStrongID(right)
	leftPrio := topLevelSystemStrongIDPriority(leftPrefix)
	rightPrio := topLevelSystemStrongIDPriority(rightPrefix)
	if leftPrio != rightPrio {
		return leftPrio < rightPrio
	}
	if leftValue != rightValue {
		return leftValue < rightValue
	}
	return left < right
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

func topLevelSystemStrongIDPriority(prefix string) int {
	switch prefix {
	case "machine":
		return 0
	case "agent":
		return 1
	case "primary":
		return 2
	case "proxmox":
		return 3
	case "vmware-host":
		return 4
	case "docker":
		return 5
	case "pbs":
		return 6
	case "pmg":
		return 7
	case "k8s":
		return 8
	case "resource":
		return 9
	default:
		return 99
	}
}

func topLevelSystemSplitStrongID(value string) (string, string) {
	prefix, rest, ok := strings.Cut(value, ":")
	if !ok {
		return value, ""
	}
	return prefix, rest
}

func topLevelSystemGroupingExplanation(
	group topLevelSystemResolvedGroup,
	evidence []topLevelSystemGroupingEvidence,
) MonitoredSystemGroupingExplanation {
	reasons := topLevelSystemGroupingReasons(evidence)
	if len(reasons) == 0 {
		return monitoredSystemStandaloneExplanation(group.resources)
	}

	return normalizeMonitoredSystemGroupingExplanation(MonitoredSystemGroupingExplanation{
		Summary:  topLevelSystemGroupingSummary(group.resources, reasons),
		Reasons:  reasons,
		Surfaces: monitoredSystemGroupingSurfaces(group.resources),
	})
}

func topLevelSystemGroupingReasons(
	evidence []topLevelSystemGroupingEvidence,
) []MonitoredSystemGroupingReason {
	reasons := make([]MonitoredSystemGroupingReason, 0, len(evidence))
	seen := make(map[string]struct{}, len(evidence))
	for _, item := range evidence {
		reason := topLevelSystemReasonFromEvidence(item)
		if reason.Summary == "" {
			continue
		}
		key := reason.Kind + "\x00" + reason.Signal + "\x00" + reason.Summary
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		reasons = append(reasons, reason)
	}
	if reasons == nil {
		return []MonitoredSystemGroupingReason{}
	}
	return reasons
}

func topLevelSystemReasonFromEvidence(
	evidence topLevelSystemGroupingEvidence,
) MonitoredSystemGroupingReason {
	switch evidence.kind {
	case "shared-identity":
		return MonitoredSystemGroupingReason{
			Kind:    evidence.kind,
			Signal:  evidence.signal,
			Summary: topLevelSystemMergedViewSummary(evidence.fromType, evidence.toType, topLevelSystemStrongIDBasis(evidence.signal)),
		}
	case "identity-match":
		return MonitoredSystemGroupingReason{
			Kind:    evidence.kind,
			Signal:  evidence.signal,
			Summary: topLevelSystemMergedViewSummary(evidence.fromType, evidence.toType, topLevelSystemIdentityMatchBasis(evidence.signal)),
		}
	case "exact-host-attachment":
		return MonitoredSystemGroupingReason{
			Kind:    evidence.kind,
			Signal:  evidence.signal,
			Summary: topLevelSystemAttachmentSummary(evidence.fromType, evidence.toType, "a unique exact hostname match", evidence.value),
		}
	case "hostname-form-attachment":
		return MonitoredSystemGroupingReason{
			Kind:    evidence.kind,
			Signal:  evidence.signal,
			Summary: topLevelSystemAttachmentSummary(evidence.fromType, evidence.toType, "a unique short-vs-FQDN hostname match", evidence.value),
		}
	case "exact-ip-attachment":
		return MonitoredSystemGroupingReason{
			Kind:    evidence.kind,
			Signal:  evidence.signal,
			Summary: topLevelSystemAttachmentSummary(evidence.fromType, evidence.toType, "a unique exact IP match", evidence.value),
		}
	default:
		return MonitoredSystemGroupingReason{}
	}
}

func topLevelSystemGroupingSummary(
	resources []*Resource,
	reasons []MonitoredSystemGroupingReason,
) string {
	bases := make([]string, 0, len(reasons))
	seen := make(map[string]struct{}, len(reasons))
	for _, reason := range reasons {
		basis := topLevelSystemReasonBasis(reason)
		if basis == "" {
			continue
		}
		if _, ok := seen[basis]; ok {
			continue
		}
		seen[basis] = struct{}{}
		bases = append(bases, basis)
	}
	if len(bases) > 3 {
		bases = append(bases[:2], "other canonical identity signals")
	}
	return fmt.Sprintf(
		"Counts as one monitored system because Pulse merged %d top-level views into one canonical system using %s.",
		topLevelSystemMaxInt(2, len(monitoredSystemGroupingSurfaces(resources))),
		topLevelSystemHumanList(bases),
	)
}

func topLevelSystemReasonBasis(reason MonitoredSystemGroupingReason) string {
	switch reason.Kind {
	case "shared-identity":
		return topLevelSystemStrongIDBasis(reason.Signal)
	case "identity-match":
		return topLevelSystemIdentityMatchBasis(reason.Signal)
	case "exact-host-attachment":
		return "a unique exact hostname attachment"
	case "hostname-form-attachment":
		return "a unique short-vs-FQDN hostname attachment"
	case "exact-ip-attachment":
		return "a unique exact IP attachment"
	default:
		return ""
	}
}

func topLevelSystemStrongIDEvidence(
	left *Resource,
	right *Resource,
	strongID string,
) topLevelSystemGroupingEvidence {
	prefix, _ := topLevelSystemSplitStrongID(strongID)
	return topLevelSystemGroupingEvidence{
		kind:     "shared-identity",
		signal:   topLevelSystemStrongIDSignal(prefix),
		value:    strongID,
		fromType: monitoredSystemType(left),
		toType:   monitoredSystemType(right),
	}
}

func topLevelSystemIdentityMatchEvidence(
	left *Resource,
	right *Resource,
	reason string,
) topLevelSystemGroupingEvidence {
	return topLevelSystemGroupingEvidence{
		kind:     "identity-match",
		signal:   strings.TrimSpace(reason),
		value:    strings.TrimSpace(reason),
		fromType: monitoredSystemType(left),
		toType:   monitoredSystemType(right),
	}
}

func topLevelSystemAttachmentEvidence(
	fromGroup topLevelSystemResolvedGroup,
	toGroup topLevelSystemResolvedGroup,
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

func topLevelSystemPreferredGroupType(group topLevelSystemResolvedGroup) string {
	return monitoredSystemType(preferredMonitoredSystemResource(group.resources))
}

func topLevelSystemStrongIDSignal(prefix string) string {
	switch prefix {
	case "machine":
		return "machine-id"
	case "agent":
		return "agent-id"
	case "primary":
		return "canonical-primary-id"
	case "proxmox":
		return "proxmox-source-id"
	case "docker":
		return "docker-host-id"
	case "pbs":
		return "pbs-instance-id"
	case "pmg":
		return "pmg-instance-id"
	case "k8s":
		return "kubernetes-cluster-id"
	case "resource":
		return "resource-id"
	default:
		return strings.TrimSpace(prefix)
	}
}

func topLevelSystemStrongIDBasis(signal string) string {
	switch signal {
	case "machine-id":
		return "shared machine identity"
	case "agent-id":
		return "shared agent identity"
	case "canonical-primary-id":
		return "shared canonical primary identity"
	case "proxmox-source-id":
		return "shared Proxmox source identity"
	case "docker-host-id":
		return "shared Docker host identity"
	case "pbs-instance-id":
		return "shared PBS instance identity"
	case "pmg-instance-id":
		return "shared PMG instance identity"
	case "kubernetes-cluster-id":
		return "shared Kubernetes cluster identity"
	case "resource-id":
		return "shared canonical resource identity"
	default:
		return "shared canonical identity"
	}
}

func topLevelSystemIdentityMatchBasis(signal string) string {
	switch signal {
	case "dmi_uuid":
		return "high-confidence DMI identity"
	case "hostname+mac":
		return "shared hostname and MAC identity"
	default:
		return "high-confidence canonical identity"
	}
}

func topLevelSystemMergedViewSummary(leftType, rightType, basis string) string {
	leftLabel := monitoredSystemGroupingTypeLabel(leftType)
	rightLabel := monitoredSystemGroupingTypeLabel(rightType)
	if leftLabel == "" || rightLabel == "" || leftLabel == rightLabel {
		return "Merged top-level views using " + basis + "."
	}
	labels := []string{leftLabel, rightLabel}
	sort.Slice(labels, func(i, j int) bool {
		return strings.ToLower(labels[i]) < strings.ToLower(labels[j])
	})
	return fmt.Sprintf("Merged %s and %s views using %s.", labels[0], labels[1], basis)
}

func topLevelSystemAttachmentSummary(fromType, toType, basis, value string) string {
	fromLabel := monitoredSystemGroupingTypeLabel(fromType)
	if fromLabel == "" {
		fromLabel = "top-level view"
	}
	toLabel := monitoredSystemGroupingTypeLabel(toType)
	if toLabel == "" {
		toLabel = "canonical system"
	}
	if trimmed := strings.TrimSpace(value); trimmed != "" {
		return fmt.Sprintf("Attached %s to %s using %s on %s.", fromLabel, toLabel, basis, trimmed)
	}
	return fmt.Sprintf("Attached %s to %s using %s.", fromLabel, toLabel, basis)
}

func topLevelSystemHumanList(values []string) string {
	filtered := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			filtered = append(filtered, trimmed)
		}
	}
	switch len(filtered) {
	case 0:
		return "canonical identity signals"
	case 1:
		return filtered[0]
	case 2:
		return filtered[0] + " and " + filtered[1]
	default:
		return strings.Join(filtered[:len(filtered)-1], ", ") + ", and " + filtered[len(filtered)-1]
	}
}

// Discard ineligible equal/worse-priority peers before allocating and sorting
// candidate lists. They could never win the existing attachment rule.

func topLevelSystemMaxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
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

func topLevelSystemNormalizeHost(value string) string {
	return normalizeComparableHostname(value)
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

func topLevelSystemHostMatchValue(left, right string) string {
	left = topLevelSystemNormalizeHost(left)
	right = topLevelSystemNormalizeHost(right)
	if left == "" {
		return right
	}
	if right == "" {
		return left
	}
	if left == right {
		return left
	}

	leftShort := NormalizeHostname(left)
	rightShort := NormalizeHostname(right)
	if left == leftShort && right != rightShort {
		return right
	}
	if right == rightShort && left != leftShort {
		return left
	}
	if len(left) >= len(right) {
		return left
	}
	return right
}

func canonicalVMwareHostname(resource Resource) string {
	if resource.VMware == nil {
		return ""
	}
	return firstTrimmed(firstIdentityHostname(resource.Identity), resource.Name)
}
