package unifiedresources

import (
	"math/bits"
	"strings"
)

const proxmoxLXCDockerHostSourcePrefix = "proxmox-lxc-docker:"

// IsProxmoxLXCDockerHostID reports whether a Docker host or agent ID is the
// synthetic one Pulse gives a host it discovered inside a Proxmox LXC guest. No
// agent reports such a host: the node's agent reads it with pct exec.
func IsProxmoxLXCDockerHostID(id string) bool {
	return strings.HasPrefix(strings.TrimSpace(id), proxmoxLXCDockerHostSourcePrefix)
}

var canonicalPlatformScopeOrder = []string{
	"agent",
	"truenas",
	"proxmox-pve",
	"proxmox-pbs",
	"proxmox-pmg",
	"docker",
	"kubernetes",
	"vmware-vsphere",
	"availability",
}

const (
	scopeBitAgent uint16 = 1 << iota
	scopeBitTrueNAS
	scopeBitProxmoxPVE
	scopeBitProxmoxPBS
	scopeBitProxmoxPMG
	scopeBitDocker
	scopeBitKubernetes
	scopeBitVMware
	scopeBitAvailability
)

// RefreshPlatformScopes derives the canonical platform-page membership for a
// resource. Platform scopes are intentionally separate from the primary display
// platform: runtime resources such as Docker containers can belong to both the
// runtime lens and the platform that owns the host/guest they run on.
func RefreshPlatformScopes(resource *Resource) {
	if resource == nil {
		return
	}

	var mask uint16
	for _, source := range resource.Sources {
		mask |= platformScopeMaskForSource(source)
	}

	mask |= platformScopeMaskForFacets(resource)
	if shouldAddDockerPlatformScope(resource) {
		mask |= scopeBitDocker
	}
	if resource.Docker != nil && IsProxmoxLXCDockerHostID(resource.Docker.HostSourceID) {
		mask |= scopeBitProxmoxPVE | scopeBitDocker
	}

	if mask == 0 {
		resource.PlatformScopes = nil
		return
	}

	count := bits.OnesCount16(mask)
	if len(resource.PlatformScopes) == count {
		matched := true
		idx := 0
		for bit := 0; bit < len(canonicalPlatformScopeOrder); bit++ {
			if mask&(1<<bit) == 0 {
				continue
			}
			if resource.PlatformScopes[idx] != canonicalPlatformScopeOrder[bit] {
				matched = false
				break
			}
			idx++
		}
		if matched {
			return
		}
	}

	scopes := make([]string, 0, count)
	for bit := 0; bit < len(canonicalPlatformScopeOrder); bit++ {
		if mask&(1<<bit) != 0 {
			scopes = append(scopes, canonicalPlatformScopeOrder[bit])
		}
	}
	resource.PlatformScopes = scopes
}

func platformScopeForSource(source DataSource) string {
	switch source {
	case SourceAgent:
		return "agent"
	case SourceProxmox:
		return "proxmox-pve"
	case SourceDocker:
		return "docker"
	case SourcePBS:
		return "proxmox-pbs"
	case SourcePMG:
		return "proxmox-pmg"
	case SourceK8s:
		return "kubernetes"
	case SourceTrueNAS:
		return "truenas"
	case SourceVMware:
		return "vmware-vsphere"
	case SourceAvailability:
		return "availability"
	default:
		return ""
	}
}

func platformScopeMaskForSource(source DataSource) uint16 {
	switch source {
	case SourceAgent:
		return scopeBitAgent
	case SourceProxmox:
		return scopeBitProxmoxPVE
	case SourceDocker:
		return scopeBitDocker
	case SourcePBS:
		return scopeBitProxmoxPBS
	case SourcePMG:
		return scopeBitProxmoxPMG
	case SourceK8s:
		return scopeBitKubernetes
	case SourceTrueNAS:
		return scopeBitTrueNAS
	case SourceVMware:
		return scopeBitVMware
	case SourceAvailability:
		return scopeBitAvailability
	default:
		return 0
	}
}

// Facet readers borrow the caller-owned resource without retaining or mutating
// it, and RefreshPlatformScopes replaces its derived membership slice.
func platformScopeMaskForFacets(resource *Resource) uint16 {
	var mask uint16
	if resource.Agent != nil {
		mask |= scopeBitAgent
	}
	if resource.TrueNAS != nil {
		mask |= scopeBitTrueNAS
	}
	if resource.Proxmox != nil {
		mask |= scopeBitProxmoxPVE
	}
	if resource.PBS != nil {
		mask |= scopeBitProxmoxPBS
	}
	if resource.PMG != nil {
		mask |= scopeBitProxmoxPMG
	}
	if resource.Kubernetes != nil {
		mask |= scopeBitKubernetes
	}
	if resource.VMware != nil {
		mask |= scopeBitVMware
	}
	if hasAvailabilityChecks(resource) || CanonicalResourceType(resource.Type) == ResourceTypeNetworkEndpoint {
		mask |= scopeBitAvailability
	}
	return mask
}

func shouldAddDockerPlatformScope(resource *Resource) bool {
	if resource.Docker == nil {
		return false
	}
	if resource.TrueNAS != nil || hasDataSource(resource.Sources, SourceTrueNAS) {
		return false
	}
	return true
}
