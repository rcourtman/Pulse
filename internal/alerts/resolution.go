package alerts

import (
	"fmt"
	"strings"
)

// AlertResolutionReason says why an alert closed when the close was not a
// recovery. The close still reaches every resolved consumer, so an incident
// opened from the alert does not stay open on the receiving side, but no
// surface may report the resource as healthy.
type AlertResolutionReason string

const (
	AlertResolutionContainerRuntimeMuted AlertResolutionReason = "container_runtime_muted"
	// AlertResolutionMovedToAgent means a Pulse agent linked to the alert's
	// resource now owns the same metric, so the agent's own alert settings
	// decide whether the condition is still alerted on.
	AlertResolutionMovedToAgent AlertResolutionReason = "moved_to_agent"
	// AlertResolutionReadingCountsCache means the alert rested on a Proxmox
	// reading that counts a VM's reusable cache as used memory.
	AlertResolutionReadingCountsCache AlertResolutionReason = "reading_counts_cache"
	// AlertResolutionDockerHostRemoved means the alert's Docker host was
	// removed from Pulse, so nothing checks the condition any more.
	AlertResolutionDockerHostRemoved AlertResolutionReason = "docker_host_removed"
	// AlertResolutionAgentRemoved means the alert's Pulse agent was removed, so
	// nothing checks the condition any more.
	AlertResolutionAgentRemoved AlertResolutionReason = "agent_removed"
	// AlertResolutionAgentSilent means the alert was only about a storage
	// operation in progress, and its Pulse agent stopped reporting. The
	// operation ends by itself, but nobody saw how.
	AlertResolutionAgentSilent AlertResolutionReason = "agent_silent"
	// AlertResolutionNotChecked means nothing checked the condition for so long
	// that the alert was dropped.
	AlertResolutionNotChecked AlertResolutionReason = "not_checked"
	// AlertResolutionKubernetesGone means the alert's Kubernetes cluster no
	// longer reports the pod or node it was about.
	AlertResolutionKubernetesGone AlertResolutionReason = "kubernetes_gone"
	// AlertResolutionKubernetesClusterRemoved means the alert's Kubernetes
	// cluster was removed from Pulse, so nothing checks the condition any more.
	AlertResolutionKubernetesClusterRemoved AlertResolutionReason = "kubernetes_cluster_removed"
	// AlertResolutionContainerRecreated means the alert's container was
	// recreated and the new one has the same problem, or could not be checked
	// yet. If it has the problem, it gets its own alert.
	AlertResolutionContainerRecreated AlertResolutionReason = "container_recreated"
	// AlertResolutionContainerStopped means the alert was about a running
	// container, and it is not running any more.
	AlertResolutionContainerStopped AlertResolutionReason = "container_stopped"
	// AlertResolutionNoLongerMonitored means the connection, node or availability
	// check the alert was read from is gone, so nothing checks the condition any more.
	AlertResolutionNoLongerMonitored AlertResolutionReason = "no_longer_monitored"
)

// AlertResolution records why an alert closed without its condition being
// observed to clear. A nil resolution is an ordinary recovery.
type AlertResolution struct {
	Reason AlertResolutionReason `json:"reason"`
	// SuccessorResourceID and SuccessorName identify the resource that owns
	// the alert from now on, named the way that resource's own alerts are.
	SuccessorResourceID string `json:"successorResourceId,omitempty"`
	SuccessorName       string `json:"successorName,omitempty"`
}

// Clone returns a copy of the resolution.
func (r *AlertResolution) Clone() *AlertResolution {
	if r == nil {
		return nil
	}
	clone := *r
	return &clone
}

// Outcome is the short form of a close that was not a recovery, for lists
// such as "moved to pve1 (Host Agent)". It is empty for an ordinary recovery.
func (r *AlertResolution) Outcome() string {
	if r == nil {
		return ""
	}
	switch r.Reason {
	case AlertResolutionContainerRuntimeMuted:
		return "muted on this container runtime"
	case AlertResolutionMovedToAgent:
		successor := strings.TrimSpace(r.SuccessorName)
		if successor == "" {
			successor = "its Pulse agent"
		}
		return "moved to " + successor
	case AlertResolutionReadingCountsCache:
		return "closed because the reading may count cached memory"
	case AlertResolutionDockerHostRemoved:
		return "closed because the Docker host was removed from Pulse"
	case AlertResolutionAgentRemoved:
		return "closed because the Pulse agent was removed from Pulse"
	case AlertResolutionAgentSilent:
		return "closed because the Pulse agent stopped reporting"
	case AlertResolutionNotChecked:
		return "closed because Pulse has not been able to check it for 24 hours"
	case AlertResolutionKubernetesGone:
		return "closed because its Kubernetes cluster no longer reports it"
	case AlertResolutionKubernetesClusterRemoved:
		return "closed because the Kubernetes cluster was removed from Pulse"
	case AlertResolutionContainerRecreated:
		return "closed because the container was recreated"
	case AlertResolutionContainerStopped:
		return "closed because the container is not running"
	case AlertResolutionNoLongerMonitored:
		return "closed because Pulse no longer monitors it"
	default:
		return ""
	}
}

// Summary is the one-line account of a close that was not a recovery. It is
// empty for an ordinary recovery.
func (r *AlertResolution) Summary() string {
	return r.Describe("Alert")
}

// Describe is Summary with the alert named by the caller, such as
// "Memory alert", so a message about one of several closes says which one.
func (r *AlertResolution) Describe(subject string) string {
	if r == nil {
		return ""
	}
	if subject = strings.TrimSpace(subject); subject == "" {
		subject = "Alert"
	}
	switch r.Reason {
	case AlertResolutionContainerRuntimeMuted:
		return subject + " closed when container alerts were muted on this runtime."
	case AlertResolutionMovedToAgent:
		return fmt.Sprintf("%s %s. This is not a recovery: check the agent for the current reading.", subject, r.Outcome())
	case AlertResolutionReadingCountsCache:
		return subject + " closed because Proxmox's reading for this VM may count cached memory as used. Set up the QEMU guest agent in the VM to get memory alerts for it."
	case AlertResolutionDockerHostRemoved:
		return subject + " closed because the Docker host was removed from Pulse. This is not a recovery."
	case AlertResolutionAgentRemoved:
		return subject + " closed because the Pulse agent was removed from Pulse. This is not a recovery."
	case AlertResolutionAgentSilent:
		return subject + " closed because the Pulse agent stopped reporting, so Pulse cannot tell whether the operation finished. This is not a recovery."
	case AlertResolutionNotChecked:
		return subject + " closed because Pulse has not been able to check it for 24 hours. This is not a recovery."
	case AlertResolutionKubernetesGone:
		return subject + " closed because the Kubernetes cluster no longer reports this pod or node. This is not a recovery."
	case AlertResolutionKubernetesClusterRemoved:
		return subject + " closed because the Kubernetes cluster was removed from Pulse. This is not a recovery."
	case AlertResolutionContainerRecreated:
		return subject + " closed because the container was recreated. This is not a recovery: if the new container has the same problem, it gets its own alert."
	case AlertResolutionContainerStopped:
		return subject + " closed because the container is not running. This is not a recovery."
	case AlertResolutionNoLongerMonitored:
		return subject + " closed because Pulse no longer monitors it. This is not a recovery."
	default:
		return ""
	}
}
