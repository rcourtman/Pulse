package ai

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

const patrolSilentResourceNames = 10

// patrolSilentResourcesSection tells a run which rows are old. When Pulse loses
// a Proxmox API or an agent it keeps the last report of everything behind it,
// so a guest nobody has heard from for hours still reads as running.
func patrolSilentResourcesSection(snap patrolRuntimeState, scopedSet map[string]bool, now time.Time) string {
	if snap.unifiedResourceProvider == nil {
		return ""
	}
	type silent struct {
		names []string
		// newest is the last report from any of them.
		newest time.Time
	}
	byType := make(map[unifiedresources.ResourceType]*silent)
	for _, resource := range snap.unifiedResourceProvider.GetAll() {
		if !patrolRoundCovers(resource) || !seedIsInScope(scopedSet, resource.ID) || !patrolRoundGoneQuiet(resource) {
			continue
		}
		found := byType[resource.Type]
		if found == nil {
			found = &silent{}
			byType[resource.Type] = found
		}
		found.names = append(found.names, patrolWatchResourceName(resource))
		if resource.LastSeen.After(found.newest) {
			found.newest = resource.LastSeen
		}
	}
	if len(byType) == 0 {
		return ""
	}

	types := make([]unifiedresources.ResourceType, 0, len(byType))
	for resourceType := range byType {
		types = append(types, resourceType)
	}
	slices.SortFunc(types, func(a, b unifiedresources.ResourceType) int { return cmp.Compare(a, b) })

	var sb strings.Builder
	sb.WriteString("# No Fresh Data\n")
	sb.WriteString("Pulse has stopped receiving reports about these resources. Their status and readings elsewhere here are the last ones received, not how they are now. ")
	sb.WriteString("Silence alone does not show whether they stopped or Pulse lost its connection to them, and many at once usually share one cause.\n")
	for _, resourceType := range types {
		found := byType[resourceType]
		slices.Sort(found.names)
		names := found.names
		more := ""
		if len(names) > patrolSilentResourceNames {
			more = fmt.Sprintf(" and %d more", len(names)-patrolSilentResourceNames)
			names = names[:patrolSilentResourceNames]
		}
		sb.WriteString(fmt.Sprintf("- %s (%d), last report %s: %s%s\n",
			resourceType, len(found.names), seedFormatTimeAgo(now, found.newest), strings.Join(names, ", "), more))
	}
	sb.WriteString("\n")
	return sb.String()
}

// patrolConnectionKeys names the connections the resources in a state are read
// through, the way the monitor spells them.
func patrolConnectionKeys(snap patrolRuntimeState) map[string]bool {
	keys := make(map[string]bool)
	add := func(prefix, name string) {
		if name = strings.TrimSpace(name); name != "" {
			keys[prefix+name] = true
		}
	}
	for _, node := range snap.Nodes {
		add("", node.Instance)
	}
	for _, vm := range snap.VMs {
		add("", vm.Instance)
	}
	for _, container := range snap.Containers {
		add("", container.Instance)
	}
	for _, storage := range snap.Storage {
		add("", storage.Instance)
	}
	for _, disk := range snap.PhysicalDisks {
		add("", disk.Instance)
	}
	for _, pbs := range snap.PBSInstances {
		add("pbs-", pbs.Name)
	}
	for _, pmg := range snap.PMGInstances {
		add("pmg-", pmg.Name)
	}
	for _, host := range snap.Hosts {
		add("host-", host.ID)
	}
	for _, host := range snap.DockerHosts {
		add("docker-", host.ID)
	}
	for _, cluster := range snap.KubernetesClusters {
		add("kubernetes-", cluster.ID)
	}
	return keys
}
