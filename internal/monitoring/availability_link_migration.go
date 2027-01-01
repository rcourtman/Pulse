package monitoring

import (
	"slices"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

// migrateAvailabilityLinksToCanonicalIDs loads the availability target
// configuration, re-homes explicit links whose resource reference was retired
// by a canonical-ID succession or a guest live migration, and persists the
// result. Runs on the same cadence as the alert override migration; once
// every link references a live canonical ID it is a cheap no-op.
func (m *Monitor) migrateAvailabilityLinksToCanonicalIDs(resources []unifiedresources.Resource) {
	if m == nil || m.configPersist == nil || len(resources) == 0 {
		return
	}
	targets, err := m.configPersist.LoadAvailabilityTargets()
	if err != nil || len(targets) == 0 {
		return
	}
	if _, changed := migrateAvailabilityLinkedResources(targets, resources); !changed {
		return
	}
	// An operator may have saved a check since the load above. Migrate the list
	// as it is now rather than writing the older one back over it.
	if err := m.configPersist.UpdateAvailabilityTargets(func(saved []config.AvailabilityTarget) ([]config.AvailabilityTarget, error) {
		migrated, _ := migrateAvailabilityLinkedResources(saved, resources)
		return migrated, nil
	}); err != nil {
		log.Error().Err(err).Msg("failed to persist canonical availability link migration")
		return
	}
	log.Info().Msg("migrated availability links to current canonical resource IDs")
}

// migrateAvailabilityLinkedResources re-homes explicit availability links
// written under a retired canonical resource ID (or under a node-scoped guest
// source ID) onto the resource's current canonical ID. The explicit link is
// documented as authoritative and fail-closed, so only provider-declared
// persistence keys participate: a superseded canonical ID declared by exactly
// one live resource, a Proxmox guest source reference whose instance+VMID
// matches exactly one live guest, or the host and name Pulse remembered of a
// linked container while it was there. Address or hostname coincidences never
// migrate a link.
//
// The returned slice shares unmodified entries with the input; the boolean
// reports whether any link changed.
func migrateAvailabilityLinkedResources(targets []config.AvailabilityTarget, resources []unifiedresources.Resource) ([]config.AvailabilityTarget, bool) {
	if len(targets) == 0 || len(resources) == 0 {
		return targets, false
	}

	hasLink := false
	for _, target := range targets {
		if strings.TrimSpace(target.LinkedResourceID) != "" || target.DockerPort != nil {
			hasLink = true
			break
		}
	}
	if !hasLink {
		return targets, false
	}

	liveIDs := make(map[string]struct{}, len(resources))
	successors := make(map[string]string)
	ambiguous := make(map[string]struct{})
	guestIDsByKey := make(map[string][]string)
	// A check created from a published container port names its host and
	// container. Docker keeps a container name unique per host, so one live
	// namesake on that host is the container the check belongs to.
	type dockerContainerCandidate struct {
		id    string
		ports []unifiedresources.DockerPortMeta
	}
	containersByKey := make(map[string][]dockerContainerCandidate)
	containersByID := make(map[string]config.AvailabilityLinkedContainer)

	for _, resource := range resources {
		currentID := unifiedresources.CanonicalResourceID(resource.ID)
		if currentID == "" {
			continue
		}
		liveIDs[currentID] = struct{}{}

		for _, supersededID := range resource.SupersededCanonicalIDs {
			oldID := unifiedresources.CanonicalResourceID(supersededID)
			if oldID == "" || oldID == currentID {
				continue
			}
			if existing, ok := successors[oldID]; ok && existing != currentID {
				delete(successors, oldID)
				ambiguous[oldID] = struct{}{}
				continue
			}
			if _, conflict := ambiguous[oldID]; conflict {
				continue
			}
			successors[oldID] = currentID
		}

		if resource.Docker != nil && unifiedresources.CanonicalResourceType(resource.Type) == unifiedresources.ResourceTypeAppContainer {
			if key := dockerContainerLinkKey(resource.Docker.HostSourceID, resource.Name); key != "" {
				containersByKey[key] = append(containersByKey[key], dockerContainerCandidate{id: currentID, ports: resource.Docker.Ports})
				containersByID[currentID] = config.AvailabilityLinkedContainer{
					ResourceID: currentID,
					HostID:     strings.TrimSpace(resource.Docker.HostSourceID),
					Name:       config.NormalizeDockerContainerName(resource.Name),
				}
			}
		}

		if resource.Proxmox != nil && resource.Proxmox.VMID > 0 {
			switch unifiedresources.CanonicalResourceType(resource.Type) {
			case unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer:
				key := unifiedresources.ProxmoxGuestIdentityKey(resource.Proxmox.Instance, resource.Proxmox.VMID)
				if key != "" {
					guestIDsByKey[key] = append(guestIDsByKey[key], currentID)
				}
			}
		}
	}

	changed := false
	out := targets
	edit := func(i int) *config.AvailabilityTarget {
		if !changed {
			out = slices.Clone(targets)
			changed = true
		}
		return &out[i]
	}
	for i, target := range targets {
		linkedID := strings.TrimSpace(target.LinkedResourceID)
		if linkedID == "" && target.DockerPort == nil {
			continue
		}
		if _, live := liveIDs[linkedID]; live {
			// Remember a linked container by name while it is there. A check made
			// from a published port already carries its own source.
			if container, ok := containersByID[linkedID]; ok && target.DockerPort == nil &&
				(target.LinkedContainer == nil || *target.LinkedContainer != container) {
				edit(i).LinkedContainer = &container
			}
			continue
		}

		newID := successors[linkedID]
		if newID == "" && target.DockerPort != nil {
			// The container was recreated under a new Docker ID. Follow the
			// name on the same host, but only while the namesake still
			// publishes the port this check connects to: recreated with a
			// different port, the old endpoint may now belong to something
			// else. Two namesakes fail closed.
			key := dockerContainerLinkKey(target.DockerPort.HostID, target.DockerPort.ContainerName)
			if candidates := containersByKey[key]; key != "" && len(candidates) == 1 &&
				dockerPortStillPublished(candidates[0].ports, target.DockerPort.PrivatePort, target.Port) {
				newID = candidates[0].id
			}
		}
		if known := target.LinkedContainer; newID == "" && target.DockerPort == nil && known != nil && known.ResourceID == linkedID {
			// Somebody linked this check to the container itself, so it goes
			// wherever the container goes. Two namesakes fail closed.
			key := dockerContainerLinkKey(known.HostID, known.Name)
			if candidates := containersByKey[key]; key != "" && len(candidates) == 1 {
				newID = candidates[0].id
			}
		}
		if newID == "" && linkedID != "" {
			if instance, _, vmid, ok := unifiedresources.ParseProxmoxGuestSourceID(linkedID); ok {
				// Node segment deliberately ignored: the link must follow the
				// guest across live migrations. Ambiguity fails closed.
				if candidates := guestIDsByKey[unifiedresources.ProxmoxGuestIdentityKey(instance, vmid)]; len(candidates) == 1 {
					newID = candidates[0]
				}
			}
		}
		if newID == "" || newID == linkedID {
			continue
		}

		moved := edit(i)
		moved.LinkedResourceID = newID
		if container, ok := containersByID[newID]; ok && moved.LinkedContainer != nil {
			moved.LinkedContainer = &container
		}
	}
	return out, changed
}

func dockerContainerLinkKey(hostID, containerName string) string {
	hostID = strings.TrimSpace(hostID)
	containerName = config.NormalizeDockerContainerName(containerName)
	if hostID == "" || containerName == "" {
		return ""
	}
	return hostID + "\x00" + containerName
}

func dockerPortStillPublished(ports []unifiedresources.DockerPortMeta, privatePort, publicPort int) bool {
	for _, port := range ports {
		protocol := strings.ToLower(strings.TrimSpace(port.Protocol))
		if port.PrivatePort == privatePort && port.PublicPort == publicPort && (protocol == "" || protocol == "tcp") {
			return true
		}
	}
	return false
}
