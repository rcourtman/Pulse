package unifiedresources

import (
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func statusFromString(status string) ResourceStatus {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "online", "running", "ok":
		return StatusOnline
	case "offline", "down", "stopped":
		return StatusOffline
	case "warning", "degraded":
		return StatusWarning
	default:
		return StatusUnknown
	}
}

func statusFromGuest(status string) ResourceStatus {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "online":
		return StatusOnline
	case "stopped", "offline", "paused":
		return StatusOffline
	case "warning", "degraded":
		return StatusWarning
	default:
		return StatusUnknown
	}
}

// statusFromStorageState maps the storage-native status vocabulary, which
// includes the "available"/"unavailable" pair PVE storage and PBS datastores
// report, onto a resource status. The second result is false when the string
// is not a storage state the caller can act on.
func statusFromStorageState(status string) (ResourceStatus, bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "online", "running", "available", "active", "ok":
		return StatusOnline, true
	case "warning", "degraded":
		return StatusWarning, true
	case "offline", "down", "unavailable", "error":
		return StatusOffline, true
	}
	return StatusUnknown, false
}

func statusFromStorage(storage models.Storage) ResourceStatus {
	if status, ok := statusFromStorageState(storage.Status); ok {
		return status
	}
	switch strings.ToLower(strings.TrimSpace(storage.Status)) {
	case "disabled", "unknown":
		// Switched off on purpose, or never read. Neither is an outage.
		return StatusUnknown
	}
	if !storage.Active {
		return StatusOffline
	}
	if !storage.Enabled {
		return StatusWarning
	}
	return StatusOnline
}

func statusFromCephHealth(health string) ResourceStatus {
	switch strings.ToUpper(strings.TrimSpace(health)) {
	case "HEALTH_OK", "OK":
		return StatusOnline
	case "HEALTH_WARN", "WARN":
		return StatusWarning
	case "HEALTH_ERR", "ERR":
		return StatusOffline
	default:
		return StatusUnknown
	}
}

func statusFromDockerState(state string) ResourceStatus {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "running":
		return StatusOnline
	case "created", "exited", "dead", "paused":
		return StatusOffline
	case "restarting":
		return StatusWarning
	default:
		return StatusUnknown
	}
}

func statusFromDockerService(service models.DockerService) ResourceStatus {
	desired := service.DesiredTasks
	running := service.RunningTasks
	// Tasks of a job stop once they have done their work.
	if strings.HasSuffix(service.Mode, "-job") {
		running += service.CompletedTasks
	}

	if desired <= 0 {
		if running > 0 || service.CompletedTasks > 0 {
			return StatusOnline
		}
		return StatusUnknown
	}
	if running >= desired {
		return StatusOnline
	}
	if running == 0 {
		return StatusOffline
	}
	return StatusWarning
}

func statusFromDockerTask(task models.DockerTask) ResourceStatus {
	current := strings.ToLower(strings.TrimSpace(task.CurrentState))
	desired := strings.ToLower(strings.TrimSpace(task.DesiredState))
	switch {
	case strings.Contains(current, "running"):
		return StatusOnline
	case strings.Contains(current, "failed"), strings.Contains(current, "rejected"), strings.TrimSpace(task.Error) != "":
		return StatusOffline
	case strings.Contains(current, "pending"), strings.Contains(current, "starting"), strings.Contains(current, "preparing"), strings.Contains(current, "accepted"):
		return StatusWarning
	case desired == "shutdown" || strings.Contains(current, "complete"):
		return StatusOffline
	default:
		return StatusUnknown
	}
}

func statusFromDockerSwarmNode(node models.DockerNode) ResourceStatus {
	state := strings.ToLower(strings.TrimSpace(node.State))
	reachability := strings.ToLower(strings.TrimSpace(node.ManagerReachability))
	availability := strings.ToLower(strings.TrimSpace(node.Availability))

	switch {
	case state == "ready" || state == "active":
		if reachability == "unreachable" || availability == "pause" || availability == "drain" {
			return StatusWarning
		}
		return StatusOnline
	case state == "down" || state == "disconnected":
		return StatusOffline
	case state == "unknown":
		return StatusUnknown
	case reachability == "unreachable":
		return StatusWarning
	default:
		return StatusUnknown
	}
}

func statusFromPBSInstance(instance models.PBSInstance) ResourceStatus {
	primary := strings.ToLower(strings.TrimSpace(instance.Status))
	health := strings.ToLower(strings.TrimSpace(instance.ConnectionHealth))

	switch {
	case primary == "online" || primary == "running" || primary == "ok" || primary == "healthy":
		return StatusOnline
	case primary == "warning" || primary == "degraded":
		return StatusWarning
	case primary == "offline" || primary == "down" || primary == "stopped" || primary == "error":
		return StatusOffline
	}

	switch health {
	case "online", "running", "ok", "healthy", "connected":
		return StatusOnline
	case "warning", "degraded":
		return StatusWarning
	case "offline", "down", "stopped", "error", "disconnected":
		return StatusOffline
	default:
		return StatusUnknown
	}
}

func statusFromPMGInstance(instance models.PMGInstance) ResourceStatus {
	primary := strings.ToLower(strings.TrimSpace(instance.Status))
	health := strings.ToLower(strings.TrimSpace(instance.ConnectionHealth))

	switch {
	case primary == "online" || primary == "running" || primary == "ok" || primary == "healthy":
		return StatusOnline
	case primary == "warning" || primary == "degraded":
		return StatusWarning
	case primary == "offline" || primary == "down" || primary == "stopped" || primary == "error":
		return StatusOffline
	}

	switch health {
	case "online", "running", "ok", "healthy", "connected":
		return StatusOnline
	case "warning", "degraded":
		return StatusWarning
	case "offline", "down", "stopped", "error", "disconnected":
		return StatusOffline
	default:
		return StatusUnknown
	}
}

func statusFromKubernetesCluster(cluster models.KubernetesCluster) ResourceStatus {
	switch strings.ToLower(strings.TrimSpace(cluster.Status)) {
	case "online", "running", "ready", "healthy":
		return StatusOnline
	case "warning", "degraded":
		return StatusWarning
	case "offline", "disconnected", "error":
		return StatusOffline
	}

	if len(cluster.Nodes) == 0 {
		return StatusUnknown
	}
	ready := 0
	for _, node := range cluster.Nodes {
		if node.Ready {
			ready++
		}
	}
	switch {
	case ready == len(cluster.Nodes):
		return StatusOnline
	case ready == 0:
		return StatusOffline
	default:
		return StatusWarning
	}
}

func statusFromKubernetesNode(node models.KubernetesNode) ResourceStatus {
	if !node.Ready {
		return StatusOffline
	}
	if node.Unschedulable || len(node.Pressure) > 0 {
		return StatusWarning
	}
	return StatusOnline
}

// KubernetesNodeNotReadyIncidentCode marks a node that Kubernetes calls not ready.
const KubernetesNodeNotReadyIncidentCode = "kubernetes_node_not_ready"

// KubernetesNodePressureIncidentCode marks a node that Kubernetes says is short
// of disk space, memory or process IDs.
const KubernetesNodePressureIncidentCode = "kubernetes_node_pressure"

// kubernetesNodePressureSummary says what a node is short of, or "".
func kubernetesNodePressureSummary(name string, pressure []string) string {
	words := make([]string, 0, len(pressure))
	for _, kind := range pressure {
		switch kind {
		case "disk":
			words = append(words, "disk space")
		case "memory":
			words = append(words, "memory")
		case "pid":
			words = append(words, "process IDs")
		}
	}
	if len(words) == 0 {
		return ""
	}
	list := words[len(words)-1]
	if len(words) > 1 {
		list = strings.Join(words[:len(words)-1], ", ") + " and " + list
	}
	return "Kubernetes says node " + name + " is short of " + list
}

// NodeNotReady reports whether this is a node that Kubernetes calls not ready.
func (d *K8sData) NodeNotReady() bool {
	return d != nil && d.Ready != nil && !*d.Ready
}

// statusWithNodeReadiness keeps a machine whose agent answers from reading
// online while its cluster currently calls the node not ready or under pressure.
func statusWithNodeReadiness(resource *Resource, status ResourceStatus) ResourceStatus {
	if status == StatusOnline && (resource.Kubernetes.NodeNotReady() || resource.Kubernetes != nil && len(resource.Kubernetes.Pressure) > 0) && resource.SourceStatus[SourceK8s].Status == "online" {
		return StatusWarning
	}
	return status
}

func statusFromKubernetesPod(pod models.KubernetesPod) ResourceStatus {
	phase := strings.ToLower(strings.TrimSpace(pod.Phase))
	switch phase {
	case "failed", "succeeded":
		return StatusOffline
	case "running":
		// A healthy running pod has no reason. Terminating and
		// ReadinessGatesNotReady are two that a troubled one has.
		if strings.TrimSpace(pod.Reason) != "" {
			return StatusWarning
		}
		if len(pod.Containers) == 0 {
			return StatusOnline
		}
		for _, container := range pod.Containers {
			if !container.Ready {
				return StatusWarning
			}
			state := strings.ToLower(strings.TrimSpace(container.State))
			if state != "" && state != "running" {
				return StatusWarning
			}
		}
		return StatusOnline
	case "pending", "unknown":
		return StatusWarning
	default:
		return StatusUnknown
	}
}

func statusFromKubernetesDeployment(deployment models.KubernetesDeployment) ResourceStatus {
	desired := deployment.DesiredReplicas
	available := deployment.AvailableReplicas
	if desired <= 0 {
		if available > 0 {
			return StatusOnline
		}
		return StatusUnknown
	}
	if available >= desired {
		// The old pods still serve, but the new version never came up.
		if deployment.Reason != "" {
			return StatusWarning
		}
		return StatusOnline
	}
	if available == 0 {
		return StatusOffline
	}
	return StatusWarning
}

func statusFromKubernetesReplicaSet(replicaSet models.KubernetesReplicaSet) ResourceStatus {
	return statusFromReplicaAvailability(replicaSet.DesiredReplicas, replicaSet.ReadyReplicas)
}

func statusFromKubernetesStatefulSet(statefulSet models.KubernetesStatefulSet) ResourceStatus {
	return statusFromReplicaAvailability(statefulSet.DesiredReplicas, statefulSet.ReadyReplicas)
}

func statusFromKubernetesDaemonSet(daemonSet models.KubernetesDaemonSet) ResourceStatus {
	desired := daemonSet.DesiredNumberScheduled
	ready := daemonSet.NumberReady
	if daemonSet.NumberMisscheduled > 0 || daemonSet.NumberUnavailable > 0 {
		if ready > 0 {
			return StatusWarning
		}
		return StatusOffline
	}
	return statusFromReplicaAvailability(desired, ready)
}

func statusFromKubernetesJob(job models.KubernetesJob) ResourceStatus {
	// A Job keeps its failed-pod count after a retry succeeds, so completion
	// decides before failures do. While pods are active the Job is working, and
	// a failure means it is on a retry, not that it gave up.
	if job.CompletionTime != nil {
		return StatusOnline
	}
	switch strings.ToLower(job.Phase) {
	case "failed":
		return StatusOffline
	case "suspended":
		// Suspending a Job is a choice, like suspending a CronJob.
		return StatusUnknown
	case "running":
		// No pod is active while Kubernetes waits between two attempts.
		if job.Failed > 0 {
			return StatusWarning
		}
		return StatusOnline
	}
	if job.Active > 0 {
		if job.Failed > 0 {
			return StatusWarning
		}
		return StatusOnline
	}
	if job.Failed > 0 {
		return StatusOffline
	}
	if job.Succeeded > 0 {
		return StatusOnline
	}
	return StatusUnknown
}

func statusFromKubernetesCronJob(cronJob models.KubernetesCronJob) ResourceStatus {
	// Suspending a CronJob is a choice, like scaling a Deployment to 0.
	if cronJob.Suspend {
		return StatusUnknown
	}
	return StatusOnline
}

func statusFromKubernetesEndpointSlice(slice models.KubernetesEndpointSlice) ResourceStatus {
	if slice.EndpointCount <= 0 {
		return StatusUnknown
	}
	if slice.ReadyEndpointCount <= 0 {
		return StatusWarning
	}
	return StatusOnline
}

func statusFromKubernetesPhase(phase string) ResourceStatus {
	switch strings.ToLower(strings.TrimSpace(phase)) {
	case "active", "bound", "available":
		return StatusOnline
	case "pending", "released":
		return StatusWarning
	case "failed", "lost", "terminating":
		return StatusOffline
	default:
		return StatusUnknown
	}
}

// statusFromKubernetesVolumePhase covers volumes and claims. Deleting one that
// is in use leaves it working until its last pod is gone, so it is not down.
func statusFromKubernetesVolumePhase(phase string) ResourceStatus {
	if strings.EqualFold(strings.TrimSpace(phase), "terminating") {
		return StatusWarning
	}
	return statusFromKubernetesPhase(phase)
}

func statusFromKubernetesPersistentVolumeClaim(claim models.KubernetesPersistentVolumeClaim) ResourceStatus {
	// The storage class creates the volume once a pod uses the claim, so an
	// unused claim is Pending by design.
	if strings.EqualFold(claim.Phase, "pending") && claim.Reason == "WaitForFirstConsumer" {
		return StatusUnknown
	}
	return statusFromKubernetesVolumePhase(claim.Phase)
}

func statusFromKubernetesEvent(event models.KubernetesEvent) ResourceStatus {
	if strings.EqualFold(strings.TrimSpace(event.EventType), "warning") {
		return StatusWarning
	}
	return StatusOnline
}

func statusFromKubernetesPodDisruptionBudget(budget models.KubernetesPodDisruptionBudget) ResourceStatus {
	if budget.ExpectedPods <= 0 {
		return StatusUnknown
	}
	if budget.CurrentHealthy >= budget.DesiredHealthy {
		return StatusOnline
	}
	if budget.CurrentHealthy <= 0 {
		return StatusOffline
	}
	return StatusWarning
}

func statusFromKubernetesHorizontalPodAutoscaler(autoscaler models.KubernetesHorizontalPodAutoscaler) ResourceStatus {
	if autoscaler.Reason != "" {
		return StatusWarning
	}
	if autoscaler.MaxReplicas > 0 && autoscaler.DesiredReplicas > autoscaler.MaxReplicas {
		return StatusWarning
	}
	if autoscaler.DesiredReplicas > 0 && autoscaler.CurrentReplicas <= 0 {
		return StatusOffline
	}
	return StatusOnline
}

func statusFromReplicaAvailability(desired, ready int32) ResourceStatus {
	if desired <= 0 {
		if ready > 0 {
			return StatusOnline
		}
		return StatusUnknown
	}
	if ready >= desired {
		return StatusOnline
	}
	if ready == 0 {
		return StatusOffline
	}
	return StatusWarning
}
