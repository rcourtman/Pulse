package alerts

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog/log"
)

type dockerRestartRecord struct {
	count       int
	lastCount   int
	oomKilledAt time.Time               // Last report that found it stopped by an OOM kill
	increases   []dockerRestartIncrease // Track restart-count increases for loop detection
	lastChecked time.Time

	trackedSince time.Time // Start of the unbroken run of reports behind increases
}

// dockerRestartIncrease is how far one report moved a container's restart
// count. The count is whatever the agent reported, so it is kept as a number
// and never as one entry per restart.
type dockerRestartIncrease struct {
	at    time.Time
	count int
}

// dockerInstanceName returns the logical instance name used for Docker alerts.
func dockerInstanceName(host models.DockerHost) string {
	name := strings.TrimSpace(host.DisplayName)
	if name == "" {
		name = strings.TrimSpace(host.Hostname)
	}
	if name == "" {
		return "Docker"
	}
	return fmt.Sprintf("Docker:%s", name)
}

// dockerContainerDisplayName normalizes the container name for alert readability.
func dockerContainerDisplayName(container models.DockerContainer) string {
	name := strings.TrimSpace(container.Name)
	if strings.HasPrefix(name, "/") {
		name = strings.TrimLeft(name, "/")
	}
	if name == "" {
		containerID := strings.TrimSpace(container.ID)
		if len(containerID) > 12 {
			containerID = containerID[:12]
		}
		return containerID
	}
	return name
}

// dockerContainerOverrideKey builds the durable override key for a container:
// host + container *name*. Container IDs change on every recreate (image
// update, compose up), so ID-keyed overrides orphan the moment a container is
// updated; the name is the identity that survives (#1601). Returns "" when
// either part is missing so callers fall back to the legacy ID key.
func dockerContainerOverrideKey(hostID, containerName string) string {
	hostID = strings.TrimSpace(hostID)
	name := strings.TrimLeft(strings.TrimSpace(containerName), "/")
	if hostID == "" || name == "" {
		return ""
	}
	return fmt.Sprintf("docker:%s/%s", hostID, name)
}

// lookupDockerContainerOverrideNoLock resolves a container override,
// preferring the stable host+name key and falling back to the legacy
// container-ID resource ID so pre-migration entries keep working.
// Callers must hold m.mu.
func (m *Manager) lookupDockerContainerOverrideNoLock(hostID, containerName, legacyResourceID string) (ThresholdConfig, bool) {
	if stableKey := dockerContainerOverrideKey(hostID, containerName); stableKey != "" {
		if override, ok := m.config.Overrides[stableKey]; ok {
			return override, true
		}
	}
	if legacyResourceID != "" {
		if override, ok := m.config.Overrides[legacyResourceID]; ok {
			return override, true
		}
	}
	return ThresholdConfig{}, false
}

// dockerNameReferencePrefix marks the name of a Docker container or Swarm
// service that has no ID in the slot of an alert reference that otherwise
// holds the ID. Docker and Swarm IDs never contain a colon, so a name
// reference can never equal an ID reference or the host's own reference.
const dockerNameReferencePrefix = "name:"

// DockerHostResourceID builds the reference of a Docker host's own alerts
// ("docker:<host ID>"). Only the host's connectivity alert uses it. Returns ""
// without a host ID.
func DockerHostResourceID(hostID string) string {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return ""
	}
	return "docker:" + hostID
}

// DockerContainerResourceID builds the reference of a Docker container's
// alerts: "docker:<host ID>/<container ID>". A container reported without an
// ID is referenced by its name, "docker:<host ID>/name:<name>", so it never
// shares its host's reference or another container's. Returns "" for a
// container with neither, which has no identity to alert under. Patrol scope
// resolution registers the same forms as aliases of the collected container.
func DockerContainerResourceID(hostID, containerID, containerName string) string {
	hostID = strings.TrimSpace(hostID)
	ref := strings.TrimSpace(containerID)
	if ref == "" {
		name := strings.TrimLeft(strings.TrimSpace(containerName), "/")
		if hostID == "" || name == "" {
			return ""
		}
		ref = dockerNameReferencePrefix + name
	}
	if hostID == "" {
		return fmt.Sprintf("docker:container/%s", ref)
	}
	return fmt.Sprintf("docker:%s/%s", hostID, ref)
}

func normalizeDockerUpdateTrackingPart(part string) string {
	return strings.ToLower(strings.TrimSpace(part))
}

// dockerUpdateTrackingHostKey builds a stable host identity for Docker update timing.
func dockerUpdateTrackingHostKey(host models.DockerHost) string {
	switch {
	case normalizeDockerUpdateTrackingPart(host.AgentID) != "":
		return "agent:" + normalizeDockerUpdateTrackingPart(host.AgentID)
	case normalizeDockerUpdateTrackingPart(host.TokenID) != "":
		return "token:" + normalizeDockerUpdateTrackingPart(host.TokenID)
	case normalizeDockerUpdateTrackingPart(host.MachineID) != "":
		return "machine:" + normalizeDockerUpdateTrackingPart(host.MachineID)
	case normalizeDockerUpdateTrackingPart(host.Hostname) != "":
		return "hostname:" + normalizeDockerUpdateTrackingPart(host.Hostname)
	case normalizeDockerUpdateTrackingPart(host.ID) != "":
		return "id:" + normalizeDockerUpdateTrackingPart(host.ID)
	case normalizeDockerUpdateTrackingPart(host.DisplayName) != "":
		return "name:" + normalizeDockerUpdateTrackingPart(host.DisplayName)
	default:
		return "unknown-host"
	}
}

// dockerUpdateTrackingContainerKey names what an update is pending for. A
// recreated container has a new ID, so its name and image come first. Another
// image under the same name waits its own delay.
func dockerUpdateTrackingContainerKey(container models.DockerContainer) string {
	image := normalizeDockerUpdateTrackingPart(container.Image)
	name := normalizeDockerUpdateTrackingPart(container.Name)
	name = strings.TrimPrefix(name, "/")
	if name != "" {
		return "name:" + name + "@" + image
	}

	if containerID := normalizeDockerUpdateTrackingPart(container.ID); containerID != "" {
		return "id:" + containerID
	}

	if image != "" {
		return "image:" + image
	}

	return "unknown-container"
}

func dockerUpdateTrackingKey(host models.DockerHost, container models.DockerContainer) string {
	return fmt.Sprintf("docker-update:%s/%s", dockerUpdateTrackingHostKey(host), dockerUpdateTrackingContainerKey(container))
}

func dockerUpdateTrackingHostPrefix(host models.DockerHost) string {
	return fmt.Sprintf("docker-update:%s/", dockerUpdateTrackingHostKey(host))
}

// dockerServiceDisplayName normalizes the service name for alert readability.
func dockerServiceDisplayName(service models.DockerService) string {
	name := strings.TrimSpace(service.Name)
	if name != "" {
		return name
	}
	serviceID := strings.TrimSpace(service.ID)
	if len(serviceID) > 12 {
		serviceID = serviceID[:12]
	}
	if serviceID == "" {
		return "service"
	}
	return serviceID
}

// DockerServiceResourceID builds the reference of a Docker Swarm service's
// alerts: "docker:<host ID>/service/<service ID>". A service reported without
// an ID is referenced by its normalized name, "docker:<host ID>/service/name:<name>",
// so it never shares another service's ID reference. Returns "" for a service
// with neither, which has no identity to alert under. Patrol scope resolution
// registers the same forms as aliases on the owning Docker host record so a
// service alert's resource ID resolves there.
func DockerServiceResourceID(hostID, serviceID, serviceName string) string {
	hostID = strings.TrimSpace(hostID)
	normalizedServiceID := strings.TrimSpace(serviceID)
	if normalizedServiceID == "" {
		name := strings.TrimSpace(serviceName)
		builder := strings.Builder{}
		for _, r := range strings.ToLower(name) {
			switch {
			case r >= 'a' && r <= 'z':
				builder.WriteRune(r)
			case r >= '0' && r <= '9':
				builder.WriteRune(r)
			case r == '-', r == '_':
				builder.WriteRune(r)
			case r == ' ' || r == '/' || r == '\\' || r == ':' || r == '.':
				builder.WriteRune('-')
			}
		}
		normalizedServiceID = strings.Trim(builder.String(), "-_")
		if normalizedServiceID == "" {
			return ""
		}
		if len(normalizedServiceID) > 32 {
			normalizedServiceID = normalizedServiceID[:32]
		}
		normalizedServiceID = dockerNameReferencePrefix + normalizedServiceID
	}
	if hostID == "" {
		return fmt.Sprintf("docker-service:%s", normalizedServiceID)
	}
	return fmt.Sprintf("docker:%s/service/%s", hostID, normalizedServiceID)
}

// matchesDockerIgnoredPrefix reports whether a container name or ID matches
// any entry in the ignore list. A bare entry keeps its historical
// prefix-match semantics. Entries may also use the wildcard forms shared
// with the other ignore lists: "*token" matches a suffix, "*token*" a
// substring, "token*" an explicit prefix.
func matchesDockerIgnoredPrefix(name, id string, prefixes []string) bool {
	if len(prefixes) == 0 {
		return false
	}

	name = strings.ToLower(strings.TrimSpace(name))
	id = strings.ToLower(strings.TrimSpace(id))

	for _, raw := range prefixes {
		pattern := strings.ToLower(strings.TrimSpace(raw))
		// A pattern that is nothing but wildcards would ignore every
		// container, which is what DisableAllDockerContainers is for.
		if pattern == "" || strings.Trim(pattern, "*") == "" {
			continue
		}
		if matchesIgnoredContainerPattern(name, pattern) || matchesIgnoredContainerPattern(id, pattern) {
			return true
		}
	}

	return false
}

func matchesIgnoredContainerPattern(value, pattern string) bool {
	if value == "" {
		return false
	}
	leading := strings.HasPrefix(pattern, "*")
	trailing := strings.HasSuffix(pattern, "*")
	switch {
	case leading && trailing:
		return strings.Contains(value, pattern[1:len(pattern)-1])
	case leading:
		return strings.HasSuffix(value, pattern[1:])
	case trailing:
		return strings.HasPrefix(value, pattern[:len(pattern)-1])
	default:
		return strings.HasPrefix(value, pattern)
	}
}

// CheckDockerHost evaluates Docker host telemetry and container metrics for alerts.
func (m *Manager) CheckDockerHost(host models.DockerHost) {
	if host.ID == "" {
		return
	}

	// Fresh telemetry marks the host as online and clears any offline alert.
	m.HandleDockerHostOnline(host)

	m.mu.RLock()
	alertsEnabled := m.config.Enabled
	disableAllDockerHosts, _ := m.alertPolicyTypeSwitchesNoLock("docker-host")
	ignoredPrefixes := append([]string(nil), m.config.DockerIgnoredContainerPrefixes...)
	m.mu.RUnlock()
	if !alertsEnabled {
		m.interruptAllRunsWhileDisabled()
		return
	}
	if disableAllDockerHosts {
		m.forgetDockerHostContainerMetricRuns(host.ID, "all docker host alerts disabled")
		return
	}

	// What is gone closes before anything new is judged. A recreated container
	// then closes the old alert first and the last message is about the new one.
	seen := make(map[string]struct{}, len(host.Containers)+len(host.Services))
	seenUpdateTracking := make(map[string]struct{}, len(host.Containers))
	evaluations := make([]func(), 0, len(host.Containers)+len(host.Services))
	for _, container := range host.Containers {
		resourceID := DockerContainerResourceID(host.ID, container.ID, container.Name)
		if resourceID == "" {
			// Neither an ID nor a name: nothing identifies its alerts.
			continue
		}
		containerName := dockerContainerDisplayName(container)
		updateTrackingKey := dockerUpdateTrackingKey(host, container)

		if matchesDockerIgnoredPrefix(containerName, container.ID, ignoredPrefixes) {
			log.Debug().
				Str("container", containerName).
				Str("host", host.DisplayName).
				Msg("Skipping Docker container alert evaluation due to ignored prefix")
			m.clearDockerContainerAlerts(host, container, resourceID, updateTrackingKey)
			continue
		}

		seen[resourceID] = struct{}{}
		seenUpdateTracking[updateTrackingKey] = struct{}{}
		evaluations = append(evaluations, func() { m.evaluateDockerContainer(host, container, resourceID) })
	}

	if !host.ServicesUnavailable {
		for _, service := range host.Services {
			resourceID := DockerServiceResourceID(host.ID, service.ID, service.Name)
			if resourceID == "" {
				continue
			}
			seen[resourceID] = struct{}{}
			evaluations = append(evaluations, func() { m.evaluateDockerService(host, service, resourceID) })
		}
	}
	m.holdUnreadDockerResources(host, seen)

	m.carryRecreatedDockerUpdateAges(host, seen)
	m.cleanupDockerContainerAlertsWithTracking(host, seen, seenUpdateTracking, nil)
	for _, evaluate := range evaluations {
		evaluate()
	}
}

// dockerRecreatedAs returns the reported container that took over the name of
// the one the alert is about, under a new container ID.
func dockerRecreatedAs(alert *Alert, host models.DockerHost) (models.DockerContainer, bool) {
	name := strings.TrimSpace(alertMetadataString(alert, "containerName"))
	if name == "" {
		return models.DockerContainer{}, false
	}
	for _, container := range host.Containers {
		if dockerContainerDisplayName(container) == name &&
			DockerContainerResourceID(host.ID, container.ID, container.Name) != alert.ResourceID {
			return container, true
		}
	}
	return models.DockerContainer{}, false
}

// dockerRecreatedResolution tells why the alert of a container that is gone
// closes. It is nil, an ordinary recovery, unless the container was recreated
// and the new one still has the same problem.
func dockerRecreatedResolution(alert *Alert, host models.DockerHost) *AlertResolution {
	container, recreated := dockerRecreatedAs(alert, host)
	if !recreated {
		return nil
	}
	persists := false
	switch alert.Type {
	case "docker-container-update":
		persists = container.UpdateStatus == nil || container.UpdateStatus.Error != "" || container.UpdateStatus.UpdateAvailable
	case "docker-container-health":
		persists = strings.EqualFold(strings.TrimSpace(container.Health), "unhealthy")
	case "docker-container-state":
		persists = !strings.EqualFold(strings.TrimSpace(container.State), "running")
	}
	if !persists {
		return nil
	}
	return &AlertResolution{Reason: AlertResolutionContainerRecreated}
}

// carryRecreatedDockerUpdateAges hands the age of an open update alert to the
// container that replaced its own. The tracking maps do the same while no alert
// is open, but they do not survive a restart. A container without an ID used to
// record its update under its host's reference, and that age is kept too.
func (m *Manager) carryRecreatedDockerUpdateAges(host models.DockerHost, seen map[string]struct{}) {
	prefix := DockerHostResourceID(host.ID) + "/"
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, alert := range m.activeAlerts {
		if alert == nil || alert.Type != "docker-container-update" || alert.StartTime.IsZero() ||
			(!dockerHostOwnsResourceAlert(alert, host, prefix) && !isLegacyDockerHostContainerAlert(alert, host)) {
			continue
		}
		if _, exists := seen[alert.ResourceID]; exists {
			continue
		}
		container, recreated := dockerRecreatedAs(alert, host)
		if image := alertMetadataString(alert, "image"); !recreated || (image != "" && image != container.Image) {
			continue
		}
		key := dockerUpdateTrackingKey(host, container)
		m.dockerUpdateFirstSeenByIdentity[key] = alert.StartTime
		m.dockerUpdateIdentityOwner[key] = host.ID
		m.dockerUpdateLastObserved[key] = time.Now()
	}
}

// holdUnreadDockerResources adds the containers and services that exist but
// could not be read for this report to seen, and holds their open alerts. A
// failed read is not a removal, so nothing about them may close or restart.
func (m *Manager) holdUnreadDockerResources(host models.DockerHost, seen map[string]struct{}) {
	unread := make(map[string]struct{}, len(host.UnreadContainers))
	for _, id := range host.UnreadContainers {
		if strings.TrimSpace(id) == "" {
			continue
		}
		resourceID := DockerContainerResourceID(host.ID, id, "")
		unread[resourceID] = struct{}{}
		seen[resourceID] = struct{}{}
	}
	if len(unread) == 0 && !host.ServicesUnavailable {
		return
	}

	servicePrefix := DockerHostResourceID(host.ID) + "/service/"
	hold := func(resourceID string) bool {
		if host.ServicesUnavailable && strings.HasPrefix(resourceID, servicePrefix) {
			seen[resourceID] = struct{}{}
			return true
		}
		_, held := unread[resourceID]
		return held
	}
	m.holdAlerts(func(alert *Alert) bool {
		return dockerHostOwnsResourceAlert(alert, host, "docker:") && hold(alert.ResourceID)
	})
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, resourceID := range m.core.PendingResourceIDs() {
		hold(resourceID)
	}
	for _, pending := range m.intentPending {
		hold(pending.ResourceID)
	}
}

func (m *Manager) evaluateDockerContainer(host models.DockerHost, container models.DockerContainer, resourceID string) {
	m.mu.RLock()
	disableAllContainers, _ := m.alertPolicyTypeSwitchesNoLock("app-container")
	muted := m.config.DockerMutedContainerHosts[host.ID]
	m.mu.RUnlock()
	if disableAllContainers || muted {
		m.forgetDockerContainerMetricRuns(resourceID, "docker container alerts disabled", "cpu", "memory", "disk")
		return
	}

	containerName := dockerContainerDisplayName(container)
	nodeName := strings.TrimSpace(host.Hostname)
	instanceName := dockerInstanceName(host)
	resourceType := "app-container"
	containerTags := dockerLabelTags(container.Labels)

	// Resolve the metric thresholds while the lock is held: the Docker defaults
	// are fields of m.config, which UpdateConfig replaces, and the override
	// still points into it. applyThresholdOverride clones what it keeps.
	m.mu.RLock()
	overrideConfig, hasOverride := m.lookupDockerContainerOverrideNoLock(host.ID, container.Name, resourceID)
	thresholds := m.dockerContainerDefaultThresholdsNoLock()
	if hasOverride {
		thresholds = m.applyThresholdOverride(thresholds, overrideConfig)
	}
	m.mu.RUnlock()
	if hasOverride && overrideConfig.Disabled {
		// Alerts disabled via override; clear any existing alerts and skip evaluation.
		m.clearDockerContainerAlerts(host, container, resourceID, dockerUpdateTrackingKey(host, container))
		return
	}

	state := strings.ToLower(strings.TrimSpace(container.State))
	if state == "" {
		state = strings.ToLower(strings.TrimSpace(container.Status))
	}

	m.checkDockerContainerOOMKill(host, container, resourceID, containerName, instanceName, nodeName)
	if state != "running" {
		// Running out of memory is why it stopped, so that alert covers both.
		stateID := canonicalDiscreteStateStateID(resourceID, "runtime-state")
		if m.alertOpen(buildCanonicalStateID(resourceID, resourceID+"-oom-kill")) && !m.alertOpen(stateID) {
			m.clearDockerContainerStateAlert(resourceID)
		} else {
			m.checkDockerContainerState(host, container, resourceID, containerName, instanceName, nodeName)
		}
		m.closeStoppedDockerContainerAlerts(resourceID)
	} else {
		if dockerJustRestartedContainer(container) {
			m.holdAlert(canonicalDiscreteStateStateID(resourceID, "runtime-state"))
		} else {
			m.clearDockerContainerStateAlert(resourceID)
		}

		if thresholds.CPU != nil {
			cpuCapacityPercent := models.DockerContainerCPUCapacityPercent(container, host.CPUs)
			cpuMetadata := map[string]interface{}{
				"resourceType":       resourceType,
				"hostId":             host.ID,
				"hostName":           host.DisplayName,
				"hostHostname":       host.Hostname,
				"containerId":        container.ID,
				"containerName":      containerName,
				"image":              container.Image,
				"state":              container.State,
				"status":             container.Status,
				"restartCount":       container.RestartCount,
				"metric":             "cpu",
				"cpuPercent":         cpuCapacityPercent,
				"cpuCapacityPercent": cpuCapacityPercent,
				"cpuRawPercent":      container.CPUPercent,
				"cpuCapacityCores":   host.CPUs,
				"tags":               containerTags,
			}
			spec, err := buildCanonicalMetricSpec(resourceID, containerName, unifiedresources.ResourceTypeAppContainer, "cpu", thresholds.CPU)
			if err != nil {
				log.Warn().
					Err(err).
					Str("resourceID", resourceID).
					Str("container", containerName).
					Msg("Skipping invalid canonical docker container CPU metric spec")
			} else {
				m.checkMetricWithCanonicalSpec(spec, containerName, nodeName, instanceName, resourceType, cpuCapacityPercent, thresholds.CPU, &metricOptions{Metadata: cpuMetadata})
			}
		} else {
			m.clearDockerContainerMetricAlerts(resourceID, "cpu")
		}

		memoryAlertID := canonicalMetricStateID(resourceID, "memory")
		if thresholds.Memory != nil && container.MemoryLimit > 0 && !m.alertOpen(memoryAlertID) &&
			m.alertOpen(buildCanonicalStateID(resourceID, resourceID+"-memory-limit")) {
			// The open limit alert is about the same reading.
			m.forgetDockerContainerMetricRuns(resourceID, "docker container memory limit alert open", "memory")
		} else if thresholds.Memory != nil {
			memMetadata := map[string]interface{}{
				"resourceType":     resourceType,
				"hostId":           host.ID,
				"hostName":         host.DisplayName,
				"hostHostname":     host.Hostname,
				"containerId":      container.ID,
				"containerName":    containerName,
				"image":            container.Image,
				"state":            container.State,
				"status":           container.Status,
				"restartCount":     container.RestartCount,
				"metric":           "memory",
				"memoryPercent":    container.MemoryPercent,
				"memoryUsageBytes": container.MemoryUsage,
				"tags":             containerTags,
			}
			if container.MemoryLimit > 0 {
				memMetadata["memoryLimitBytes"] = container.MemoryLimit
			}
			spec, err := buildCanonicalMetricSpec(resourceID, containerName, unifiedresources.ResourceTypeAppContainer, "memory", thresholds.Memory)
			if err != nil {
				log.Warn().
					Err(err).
					Str("resourceID", resourceID).
					Str("container", containerName).
					Msg("Skipping invalid canonical docker container memory metric spec")
			} else {
				m.checkMetricWithCanonicalSpec(spec, containerName, nodeName, instanceName, resourceType, container.MemoryPercent, thresholds.Memory, &metricOptions{Metadata: memMetadata})
			}
		} else {
			m.clearDockerContainerMetricAlerts(resourceID, "memory")
		}

		if thresholds.Disk != nil {
			totalBytes := container.RootFilesystemBytes
			usedBytes := container.WritableLayerBytes
			if totalBytes > 0 && usedBytes >= 0 {
				diskPercent := (float64(usedBytes) / float64(totalBytes)) * 100
				diskMetadata := map[string]interface{}{
					"resourceType":        resourceType,
					"hostId":              host.ID,
					"hostName":            host.DisplayName,
					"hostHostname":        host.Hostname,
					"containerId":         container.ID,
					"containerName":       containerName,
					"image":               container.Image,
					"state":               container.State,
					"status":              container.Status,
					"restartCount":        container.RestartCount,
					"metric":              "disk",
					"diskPercent":         diskPercent,
					"writableLayerBytes":  usedBytes,
					"rootFilesystemBytes": totalBytes,
					"mountCount":          len(container.Mounts),
					"tags":                containerTags,
				}
				if container.BlockIO != nil {
					diskMetadata["blockIoReadBytes"] = container.BlockIO.ReadBytes
					diskMetadata["blockIoWriteBytes"] = container.BlockIO.WriteBytes
				}
				spec, err := buildCanonicalMetricSpec(resourceID, containerName, unifiedresources.ResourceTypeAppContainer, "disk", thresholds.Disk)
				if err != nil {
					log.Warn().
						Err(err).
						Str("resourceID", resourceID).
						Str("container", containerName).
						Msg("Skipping invalid canonical docker container disk metric spec")
				} else {
					m.checkMetricWithCanonicalSpec(spec, containerName, nodeName, instanceName, resourceType, diskPercent, thresholds.Disk, &metricOptions{Metadata: diskMetadata})
				}
			} else {
				m.clearDockerContainerMetricAlerts(resourceID, "disk")
			}
		} else {
			m.clearDockerContainerMetricAlerts(resourceID, "disk")
		}
	}

	m.checkDockerContainerHealth(host, container, resourceID, containerName, instanceName, nodeName)

	// Docker-specific checks
	m.checkDockerContainerRestartLoop(host, container, resourceID, containerName, instanceName, nodeName)
	m.checkDockerContainerMemoryLimit(host, container, resourceID, containerName, instanceName, nodeName)
	m.checkDockerContainerImageUpdate(host, container, resourceID, containerName, instanceName, nodeName)
}

func (m *Manager) evaluateDockerService(host models.DockerHost, service models.DockerService, resourceID string) {
	m.mu.RLock()
	disableAllServices, _ := m.alertPolicyTypeSwitchesNoLock("docker-service")
	warnPct := m.config.DockerDefaults.ServiceWarnGapPct
	critPct := m.config.DockerDefaults.ServiceCritGapPct
	overrideConfig, hasOverride := m.config.Overrides[resourceID]
	m.mu.RUnlock()

	if disableAllServices {
		m.clearDockerServiceAlert(resourceID)
		return
	}
	if hasOverride && overrideConfig.Disabled {
		m.clearDockerServiceAlert(resourceID)
		return
	}

	desired := service.DesiredTasks
	running := service.RunningTasks
	// Tasks of a job stop once they have done their work.
	isJob := strings.HasSuffix(service.Mode, "-job")
	if isJob {
		running += service.CompletedTasks
	}
	if desired <= 0 {
		m.clearDockerServiceAlert(resourceID)
		return
	}

	missing := desired - running
	if missing < 0 {
		missing = 0
	}

	percentMissing := 0.0
	if desired > 0 {
		percentMissing = (float64(missing) / float64(desired)) * 100.0
	}

	thresholdValue := 0.0
	serviceName := dockerServiceDisplayName(service)
	instanceName := dockerInstanceName(host)
	nodeName := strings.TrimSpace(host.Hostname)

	metadata := map[string]interface{}{
		"resourceType":   "docker-service",
		"hostId":         host.ID,
		"hostName":       host.DisplayName,
		"hostHostname":   host.Hostname,
		"serviceId":      service.ID,
		"serviceName":    service.Name,
		"stack":          service.Stack,
		"mode":           service.Mode,
		"desiredTasks":   service.DesiredTasks,
		"runningTasks":   service.RunningTasks,
		"completedTasks": service.CompletedTasks,
		"missingTasks":   missing,
		"percentMissing": percentMissing,
		"tags":           dockerLabelTags(service.Labels),
	}
	alertID := fmt.Sprintf("docker-service-health-%s", resourceID)

	if critPct > 0 && percentMissing >= float64(critPct) {
		thresholdValue = float64(critPct)
	} else if warnPct > 0 && percentMissing >= float64(warnPct) {
		thresholdValue = float64(warnPct)
	}

	updateState := ""
	updateMessage := ""
	updateSeverity := AlertLevel("")
	if service.UpdateStatus != nil {
		updateState = strings.ToLower(strings.TrimSpace(service.UpdateStatus.State))
		updateMessage = strings.TrimSpace(service.UpdateStatus.Message)
		switch updateState {
		case "paused", "rollback_started", "rollback_paused":
			updateSeverity = AlertLevelWarning
		case "rollback_failed":
			updateSeverity = AlertLevelCritical
		}
		if service.UpdateStatus.CompletedAt != nil && !service.UpdateStatus.CompletedAt.IsZero() {
			metadata["updateCompletedAt"] = service.UpdateStatus.CompletedAt.UTC()
		}
		if updateState != "" {
			metadata["updateState"] = service.UpdateStatus.State
		}
		if updateMessage != "" {
			metadata["updateMessage"] = updateMessage
		}
	}

	// The two conditions are separate alerts. Close whichever has passed, as
	// the other can keep the service unhealthy for much longer.
	if thresholdValue == 0 {
		m.clearAlert(canonicalServiceGapStateID(resourceID))
	}
	if updateSeverity == "" {
		m.clearAlert(canonicalDiscreteStateStateID(resourceID, "update-state"))
	}

	if thresholdValue == 0 && updateSeverity != "" {
		spec, err := buildCanonicalDiscreteStateSpec(resourceID, serviceName, unifiedresources.ResourceTypeDockerService, updateSeverity, 1, false, "update-state",
			[]string{"paused", "rollback_started", "rollback_paused", "rollback_failed"})
		if err != nil {
			log.Warn().
				Err(err).
				Str("service", serviceName).
				Str("resourceID", resourceID).
				Msg("Skipping invalid canonical docker service update-state spec")
			return
		}

		stateText := map[string]string{
			"paused":           "update paused",
			"rollback_started": "rollback started",
			"rollback_paused":  "rollback paused",
			"rollback_failed":  "rollback failed",
		}[updateState]
		message := fmt.Sprintf("Docker service '%s' %s", serviceName, stateText)
		summary := strings.ToUpper(stateText[:1]) + stateText[1:]
		if updateMessage != "" {
			message = fmt.Sprintf("%s (%s)", message, updateMessage)
			summary = fmt.Sprintf("%s (%s)", summary, updateMessage)
		}

		_, _ = m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
			Spec:                         spec,
			Evidence:                     alertspecs.AlertEvidence{ObservedAt: time.Now(), DiscreteState: &alertspecs.DiscreteStateEvidence{StateKey: "update-state", Observed: updateState}},
			AlertID:                      alertID,
			AlertType:                    "docker-service-health",
			ResourceID:                   resourceID,
			ResourceName:                 serviceName,
			Node:                         nodeName,
			Instance:                     instanceName,
			Message:                      message,
			Summary:                      summary,
			Value:                        percentMissing,
			Threshold:                    0,
			Metadata:                     metadata,
			AddToRecent:                  true,
			AddToHistory:                 true,
			RateLimit:                    true,
			NotifyOnSeverityChange:       true,
			AddToHistoryOnSeverityChange: true,
			DispatchAsync:                true,
		})
		return
	}

	if thresholdValue == 0 {
		return
	}

	spec, err := buildCanonicalServiceGapSpec(resourceID, serviceName, unifiedresources.ResourceTypeDockerService, serviceName, float64(warnPct), float64(critPct), false)
	if err != nil {
		log.Warn().
			Err(err).
			Str("service", serviceName).
			Str("resourceID", resourceID).
			Msg("Skipping invalid canonical docker service gap spec")
		m.clearDockerServiceAlert(resourceID)
		return
	}

	message := fmt.Sprintf("Docker service '%s' is running %d of %d desired tasks", serviceName, service.RunningTasks, service.DesiredTasks)
	summary := fmt.Sprintf("Running %d of %d desired tasks", service.RunningTasks, service.DesiredTasks)
	if isJob {
		message = fmt.Sprintf("Docker job '%s' has %d of %d tasks running or finished", serviceName, running, desired)
		summary = fmt.Sprintf("%d of %d tasks running or finished", running, desired)
	}
	_, _ = m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
		Spec: spec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt: time.Now(),
			ServiceGap: &alertspecs.ServiceGapEvidence{
				Service: serviceName,
				Desired: desired,
				Running: running,
			},
		},
		AlertID:                      alertID,
		AlertType:                    "docker-service-health",
		ResourceID:                   resourceID,
		ResourceName:                 serviceName,
		Node:                         nodeName,
		Instance:                     instanceName,
		Message:                      message,
		Summary:                      summary,
		Value:                        percentMissing,
		Threshold:                    thresholdValue,
		Metadata:                     metadata,
		AddToRecent:                  true,
		AddToHistory:                 true,
		RateLimit:                    true,
		NotifyOnSeverityChange:       true,
		AddToHistoryOnSeverityChange: true,
		DispatchAsync:                true,
	})
}

func (m *Manager) clearDockerServiceAlert(resourceID string) {
	m.clearAlert(canonicalServiceGapStateID(resourceID))
	m.clearAlert(canonicalDiscreteStateStateID(resourceID, "update-state"))
}

// HandleDockerHostOnline clears offline tracking and alerts for a Docker host.
func (m *Manager) HandleDockerHostOnline(host models.DockerHost) {
	if host.ID == "" {
		return
	}

	resourceID := DockerHostResourceID(host.ID)
	alertID := canonicalConnectivityStateID(resourceID)

	m.mu.Lock()
	exists := m.hasActiveAlertNoLock(alertID)
	// The host was observed online: a healthy observation ends any
	// in-flight offline confirmation run in the core.
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: resourceID, Key: canonicalConnectivitySpecID(resourceID), Matched: false, ObservedAt: m.policyNow()}, reducer.DiscreteRule{})
	m.mu.Unlock()

	if exists {
		m.clearAlert(alertID)
	}
}

// HandleDockerHostRemoved clears all alerts and tracking when a Docker host is
// deleted. Whoever heard about them is told they closed, not that they recovered.
func (m *Manager) HandleDockerHostRemoved(host models.DockerHost) {
	if host.ID == "" {
		return
	}

	m.clearAlertWithResolution(canonicalConnectivityStateID(DockerHostResourceID(host.ID)), &AlertResolution{Reason: AlertResolutionDockerHostRemoved})
	// Reuse the online handler to clear a pending offline confirmation.
	m.HandleDockerHostOnline(host)
	// Drop any container alerts and host-scoped tracking entries.
	m.clearDockerHostContainerAlerts(host)
}

// interruptDockerHostContainerUsageMetricRuns drops pending container CPU,
// memory and writable-layer usage runs and restarts firing recovery runs for
// every container on one Docker host, without opening or resolving anything.
// The first report after the gap starts a fresh run.
func (m *Manager) interruptDockerHostContainerUsageMetricRuns(hostID string) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return
	}
	prefix := DockerHostResourceID(hostID) + "/"
	metrics := []string{"cpu", "memory", "disk"}
	m.mu.Lock()
	containers := make(map[string]struct{})
	if m.core != nil {
		m.core.CollectPendingResourceIDs(containers, func(id string) bool { return strings.HasPrefix(id, prefix) })
	}
	for _, alert := range m.activeAlerts {
		if alert != nil && strings.HasPrefix(alert.ResourceID, prefix) {
			containers[alert.ResourceID] = struct{}{}
		}
	}
	for _, pending := range m.intentPending {
		if strings.HasPrefix(pending.ResourceID, prefix) {
			containers[pending.ResourceID] = struct{}{}
		}
	}
	changed := false
	for container := range containers {
		for _, metric := range metrics {
			changed = m.interruptMetricRunNoLock(container, canonicalMetricSpecID(container, metric), canonicalMetricStateID(container, metric)) || changed
		}
	}
	m.mu.Unlock()
	if changed {
		m.saveActiveAlertsAsync("docker host telemetry expired")
	}
}

// HoldSilentDockerHostAlerts keeps the open alerts of a Docker host that has not
// reported since Pulse started. Only what HandleDockerHostOffline would hold or
// keep refreshing is held, so a disabled check still ages out.
func (m *Manager) HoldSilentDockerHostAlerts(host models.DockerHost) {
	if host.ID == "" {
		return
	}
	resourceID := DockerHostResourceID(host.ID)
	m.mu.RLock()
	enabled := m.config.Enabled
	disableAll, disableOffline := m.alertPolicyTypeSwitchesNoLock("docker-host")
	if override, exists := m.lookupDockerHostOverrideNoLock(host.ID, resourceID); exists {
		disableOffline = disableOffline || override.DisableConnectivity || override.Disabled
	}
	m.mu.RUnlock()
	if !enabled || disableAll {
		return
	}
	m.holdAlerts(func(alert *Alert) bool {
		return dockerHostOwnsResourceAlert(alert, host, resourceID+"/") ||
			(!disableOffline && alert.Type == "docker-host-offline" && alert.ResourceID == resourceID)
	})
}

// HandleDockerHostAwaited treats a silent Docker host's containers as
// HandleDockerHostOffline does, without counting towards its offline alert. It
// is for a host whose agent was just reinstalled.
func (m *Manager) HandleDockerHostAwaited(host models.DockerHost) {
	if host.ID == "" {
		return
	}
	m.interruptDockerHostContainerUsageMetricRuns(host.ID)
	m.mu.RLock()
	enabled := m.config.Enabled
	disabled, _ := m.alertPolicyTypeSwitchesNoLock("docker-host")
	m.mu.RUnlock()
	if enabled && !disabled {
		m.holdDockerHostContainerAlerts(host)
	}
}

func (m *Manager) holdDockerHostContainerAlerts(host models.DockerHost) {
	prefix := DockerHostResourceID(host.ID) + "/"
	m.holdAlerts(func(alert *Alert) bool { return dockerHostOwnsResourceAlert(alert, host, prefix) })
}

// HandleDockerHostOffline raises an alert when a Docker host stops reporting.
// Every pass is also a gap in container usage evidence: container metric runs
// restart whatever the connectivity policy, so no sustained-for or recovery
// delay counts the silence.
func (m *Manager) HandleDockerHostOffline(host models.DockerHost) {
	if host.ID == "" {
		return
	}

	m.interruptDockerHostContainerUsageMetricRuns(host.ID)

	m.mu.RLock()
	if !m.config.Enabled {
		m.mu.RUnlock()
		m.interruptAllRunsWhileDisabled()
		return
	}
	disableAllDockerHosts, disableDockerHostsOffline := m.alertPolicyTypeSwitchesNoLock("docker-host")
	m.mu.RUnlock()

	resourceID := DockerHostResourceID(host.ID)
	alertID := canonicalConnectivityStateID(resourceID)
	instanceName := dockerInstanceName(host)
	nodeName := strings.TrimSpace(host.Hostname)

	var disableConnectivity bool
	m.mu.RLock()
	if override, exists := m.lookupDockerHostOverrideNoLock(host.ID, resourceID); exists {
		disableConnectivity = override.DisableConnectivity || override.Disabled
	}
	m.mu.RUnlock()

	// The host's own override doesn't cover its containers.
	if !disableAllDockerHosts {
		m.holdDockerHostContainerAlerts(host)
	}

	if disableAllDockerHosts || disableDockerHostsOffline || disableConnectivity {
		m.clearDisabledSpecAlert(resourceID, canonicalConnectivitySpecID(resourceID), alertID, "docker host offline disabled")
		return
	}

	spec, err := buildCanonicalConnectivitySpec(resourceID, host.DisplayName, unifiedresources.ResourceType("docker-host"), AlertLevelCritical, 3, false)
	if err != nil {
		log.Warn().
			Err(err).
			Str("dockerHost", host.DisplayName).
			Str("hostID", host.ID).
			Msg("Skipping invalid canonical docker host connectivity spec")
		return
	}

	result, ok := m.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
		Spec:         spec,
		Evidence:     alertspecs.AlertEvidence{ObservedAt: time.Now(), Connectivity: &alertspecs.ConnectivityEvidence{Signal: "status", Connected: false}},
		AlertID:      alertID,
		AlertType:    "docker-host-offline",
		ResourceID:   resourceID,
		ResourceName: host.DisplayName,
		Node:         nodeName,
		Instance:     instanceName,
		Message:      fmt.Sprintf("Docker host '%s' is offline", host.DisplayName),
		Summary:      "Offline",
		Metadata: map[string]interface{}{
			"resourceType": "docker-host",
			"hostId":       host.ID,
			"hostname":     host.Hostname,
			"agentId":      host.AgentID,
			"displayName":  host.DisplayName,
		},
		AddToRecent:   true,
		AddToHistory:  true,
		RateLimit:     true,
		DispatchAsync: false,
	})
	if !ok || result.Transition == nil || result.Transition.Kind != alertspecs.EvaluationTransitionActivated {
		return
	}

	m.mu.RLock()
	alert, _ := m.getActiveAlertNoLock(alertID)
	m.mu.RUnlock()
	if alert != nil {
		if callbacks := m.getAlertForAICallbacks(); len(callbacks) > 0 {
			alertCopy := cloneAlertForOutput(alert)
			m.dispatchCallback(true, func() {
				defer func() {
					if r := recover(); r != nil {
						log.Error().Interface("panic", r).Str("alertID", alertCopy.ID).Msg("panic in AI alert callback")
					}
				}()
				for _, callback := range callbacks {
					callback(alertCopy)
				}
			})
		}
	}

	// A silent host says nothing about its containers, so their alerts stay
	// open until it reports again or is removed. Only runs that need
	// back-to-back reports start over.
	m.mu.Lock()
	intentChanged := m.dropDockerContainerRunsNoLock(resourceID+"/", nil)
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync("docker host offline")
	}
}

func (m *Manager) lookupDockerHostOverrideNoLock(hostID, resourceID string) (ThresholdConfig, bool) {
	// Prefer the Docker-host-scoped key ("docker:<hostID>") so a machine
	// override stored under the shared bare host ID never shadows or silences
	// the Docker runtime (#7546).
	resourceID = strings.TrimSpace(resourceID)
	hostID = strings.TrimSpace(hostID)
	if strings.HasPrefix(hostID, "docker:") {
		hostID = strings.TrimSpace(strings.TrimPrefix(hostID, "docker:"))
	}
	if hostID == "" && resourceID != "" {
		if strings.HasPrefix(resourceID, "docker:") {
			hostID = strings.TrimSpace(strings.TrimPrefix(resourceID, "docker:"))
		} else {
			hostID = resourceID
		}
	}
	if resourceID != "" && resourceID != hostID {
		if override, exists := m.config.Overrides[resourceID]; exists {
			return override, true
		}
	}
	if hostID == "" {
		return ThresholdConfig{}, false
	}
	if scopedID := DockerHostResourceID(hostID); scopedID != "" && scopedID != resourceID {
		if override, exists := m.config.Overrides[scopedID]; exists {
			return override, true
		}
	}
	// Legacy pre-scoping configs stored Docker host connectivity toggles under
	// the bare host ID. A machine's general Disabled switch on that shared bare
	// key belongs to the machine (Container Runtimes have no general Alerts
	// switch), so never inherit Disabled from a bare key.
	if override, exists := m.config.Overrides[hostID]; exists && override.DisableConnectivity {
		return ThresholdConfig{DisableConnectivity: true}, true
	}
	return ThresholdConfig{}, false
}

func (m *Manager) dockerContainerDefaultThresholdsNoLock() ThresholdConfig {
	return ThresholdConfig{
		CPU:    cloneThreshold(&m.config.DockerDefaults.CPU),
		Memory: cloneThreshold(&m.config.DockerDefaults.Memory),
		Disk:   cloneThreshold(&m.config.DockerDefaults.Disk),
	}
}

func (m *Manager) dockerContainerStatePolicyNoLock(override ThresholdConfig, hasOverride bool) (bool, AlertLevel) {
	disableConnectivity := m.config.DockerDefaults.StateDisableConnectivity
	severity := NormalizePoweredOffSeverity(m.config.DockerDefaults.StatePoweredOffSeverity)
	if hasOverride {
		// Same rule as applyThresholdOverride: an override turns state
		// alerts back on over a disabled default only when it carries the
		// row's own severity. DisableConnectivity is a plain bool, so an
		// override saved for a CPU or memory threshold alone reads false
		// here, and used to re-enable state alerts the operator had turned
		// off for every container.
		if override.DisableConnectivity {
			disableConnectivity = true
		} else if override.PoweredOffSeverity != "" {
			disableConnectivity = false
		}
		if override.PoweredOffSeverity != "" {
			severity = NormalizePoweredOffSeverity(override.PoweredOffSeverity)
		}
	}
	return disableConnectivity, severity
}

func (m *Manager) checkDockerContainerState(host models.DockerHost, container models.DockerContainer, resourceID, containerName, instanceName, nodeName string) {
	alertID := fmt.Sprintf("docker-container-state-%s", resourceID)

	m.mu.RLock()
	override, hasOverride := m.lookupDockerContainerOverrideNoLock(host.ID, container.Name, resourceID)
	disableConnectivity, severity := m.dockerContainerStatePolicyNoLock(override, hasOverride)
	m.mu.RUnlock()

	if disableConnectivity {
		m.clearDockerContainerStateAlert(resourceID)
		return
	}

	// A container that finished its work is not a stopped service. The
	// row's own severity still wins: an operator who chose one for this
	// container asked to hear whenever it is not running.
	ownSeverity := hasOverride && override.PoweredOffSeverity != ""
	if !ownSeverity && DockerContainerFinishedJob(container) {
		m.clearDockerContainerStateAlert(resourceID)
		return
	}

	observedState := strings.ToLower(strings.TrimSpace(container.State))
	if observedState == "" {
		observedState = "unknown"
	}

	spec, err := buildCanonicalDiscreteStateSpec(resourceID, containerName, unifiedresources.ResourceTypeAppContainer, severity, 2, false, "runtime-state",
		[]string{"created", "restarting", "removing", "paused", "exited", "dead", "unknown"})
	if err != nil {
		log.Warn().
			Err(err).
			Str("resourceID", resourceID).
			Str("container", containerName).
			Msg("Skipping invalid canonical docker container state spec")
		return
	}

	condition := describeDockerContainerState(container)
	summary := strings.TrimPrefix(strings.TrimPrefix(condition, "is "), "was ")
	_, _ = m.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
		Spec: spec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt: time.Now(),
			DiscreteState: &alertspecs.DiscreteStateEvidence{
				StateKey: "runtime-state",
				Observed: observedState,
			},
		},
		AlertID:       alertID,
		AlertType:     "docker-container-state",
		ResourceID:    resourceID,
		ResourceName:  containerName,
		Node:          nodeName,
		Instance:      instanceName,
		Message:       fmt.Sprintf("Docker container '%s' %s", containerName, condition),
		Summary:       capitalizeFirst(summary),
		Metadata:      dockerContainerAlertMetadata(host, container, containerName),
		AddToRecent:   true,
		AddToHistory:  true,
		DispatchAsync: true,
	})
}

// describeDockerContainerState words a state alert from the state itself.
// Docker's status line counts ("Exited (137) 4 minutes ago", "Up 2 hours
// (Paused)"), so it is out of date in history and notifications, and the agent
// sends it empty when the state changed while the container was being read.
func describeDockerContainerState(container models.DockerContainer) string {
	switch state := strings.ToLower(strings.TrimSpace(container.State)); state {
	case "exited":
		return fmt.Sprintf("exited with code %d", container.ExitCode)
	case "restarting":
		if container.OOMKilled != nil && *container.OOMKilled {
			return "is restarting after running out of memory"
		}
		if container.StartedAt == nil {
			// The agent could not read the container's details, so the exit
			// code is missing rather than 0.
			return "is restarting"
		}
		return fmt.Sprintf("is restarting after exiting with code %d", container.ExitCode)
	case "created":
		return "was created but has not started"
	case "removing":
		return "is being removed"
	case "":
		if status := strings.TrimSpace(container.Status); status != "" {
			return "is " + status
		}
		return "is in an unknown state"
	default:
		return "is " + state
	}
}

// dockerFinishedJobMaxRun is the longest a container may have run and still
// read as a finished job. Jobs run for seconds or minutes and services for
// days, so the exact value matters little; it has to sit between the two.
const dockerFinishedJobMaxRun = time.Hour

// DockerContainerFinishedJob reports whether an exited container ended
// its own work and is meant to stay down: it exited with code 0, was not
// OOM killed, ran for less than dockerFinishedJobMaxRun, and has a restart
// policy that leaves a clean exit alone ("no" or "on-failure"). Migrations,
// init steps and scheduled jobs end this way.
//
// Under "always" or "unless-stopped" Docker restarts a clean exit, so an
// exited container there was stopped by someone and still alerts. An empty
// policy means the agent did not report one (an agent older than the field),
// and that container keeps alerting too: exit code 0 alone cannot tell a
// finished job from a service that was stopped gracefully.
//
// The run time is what separates a job from a service that has no restart
// policy. Such a service exits 0 when Docker shuts down for a host reboot and
// then stays down, which is an outage the operator needs to hear about. A
// container whose start or finish time is unknown is not called finished.
//
// It is exported because the answer means no state alert will ever fire for
// the container, and Patrol must know that before it treats the stopped state
// as something an alert already covers.
func DockerContainerFinishedJob(container models.DockerContainer) bool {
	if strings.ToLower(strings.TrimSpace(container.State)) != "exited" {
		return false
	}
	if container.ExitCode != 0 {
		return false
	}
	if container.OOMKilled != nil && *container.OOMKilled {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(container.RestartPolicy)) {
	case "no", "on-failure":
	default:
		return false
	}
	if container.StartedAt == nil || container.FinishedAt == nil ||
		container.StartedAt.IsZero() || container.FinishedAt.IsZero() {
		return false
	}
	ran := container.FinishedAt.Sub(*container.StartedAt)
	return ran >= 0 && ran < dockerFinishedJobMaxRun
}

// dockerCrashLoopMinUptime is how long a container that Docker restarted has to
// run before that counts as a recovery. Docker waits up to a minute between
// restarts, so a crash loop is running in many of its reports.
const dockerCrashLoopMinUptime = 5 * time.Minute

// dockerJustRestartedContainer reports a running container that Docker itself
// restarted a moment ago. Docker sets the count back to 0 when a person starts
// or restarts the container. A report without a start time has no uptime either.
func dockerJustRestartedContainer(container models.DockerContainer) bool {
	return DockerRestartedMomentsAgo(container.RestartCount, container.StartedAt, container.UptimeSeconds)
}

// DockerRestartedMomentsAgo is that rule for a running container, for callers
// that hold only its readings.
func DockerRestartedMomentsAgo(restartCount int, startedAt *time.Time, uptimeSeconds int64) bool {
	return restartCount > 0 && startedAt != nil &&
		time.Duration(uptimeSeconds)*time.Second < dockerCrashLoopMinUptime
}

func (m *Manager) clearDockerContainerAlerts(host models.DockerHost, container models.DockerContainer, resourceID, updateTrackingKey string) {
	m.clearDockerContainerStateAlert(resourceID)
	m.clearDockerContainerHealthAlert(resourceID)
	m.clearDockerContainerMetricAlerts(resourceID)
	for _, alertID := range []string{
		fmt.Sprintf("docker-container-restart-loop-%s", resourceID),
		buildCanonicalStateID(resourceID, resourceID+"-restart-loop"),
		fmt.Sprintf("docker-container-oom-%s", resourceID),
		buildCanonicalStateID(resourceID, resourceID+"-oom-kill"),
		fmt.Sprintf("docker-container-memory-limit-%s", resourceID),
		buildCanonicalStateID(resourceID, resourceID+"-memory-limit"),
		fmt.Sprintf("docker-container-update-%s", resourceID),
		buildCanonicalStateID(resourceID, resourceID+"-image-update"),
	} {
		m.clearAlert(alertID)
	}
	m.mu.Lock()
	delete(m.dockerRestartTracking, resourceID)
	m.mu.Unlock()
	m.clearDockerContainerUpdateTracking(resourceID, updateTrackingKey)
}

func (m *Manager) clearDockerContainerStateAlert(resourceID string) {
	m.clearAlert(canonicalDiscreteStateStateID(resourceID, "runtime-state"))
}

func dockerContainerAlertMetadata(host models.DockerHost, container models.DockerContainer, containerName string) map[string]interface{} {
	return map[string]interface{}{
		"resourceType":  "app-container",
		"hostId":        host.ID,
		"hostName":      host.DisplayName,
		"hostHostname":  host.Hostname,
		"containerId":   container.ID,
		"containerName": containerName,
		"image":         container.Image,
		"state":         container.State,
		"status":        container.Status,
		"tags":          dockerLabelTags(container.Labels),
	}
}

const (
	maxDockerLabelTags     = 64
	maxDockerLabelTagBytes = 256
)

func dockerLabelTags(labels map[string]string) []string {
	if len(labels) == 0 {
		return nil
	}

	tags := make([]string, 0, min(len(labels), maxDockerLabelTags))
	for rawKey, rawValue := range labels {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			continue
		}
		value := strings.TrimSpace(rawValue)
		tag := key
		if value != "" {
			tag = key + ":" + value
		}
		if len(tag) > maxDockerLabelTagBytes {
			tag = strings.ToValidUTF8(tag[:maxDockerLabelTagBytes], "")
		}
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	if len(tags) > maxDockerLabelTags {
		tags = tags[:maxDockerLabelTags]
	}
	return tags
}

func (m *Manager) checkDockerContainerHealth(host models.DockerHost, container models.DockerContainer, resourceID, containerName, instanceName, nodeName string) {
	// Docker retains the last health-check result after a container stops (and
	// while health checks are suspended in other non-running states). That
	// persisted value is no longer live health evidence; the runtime-state alert
	// owns the non-running condition.
	state := strings.ToLower(strings.TrimSpace(container.State))
	if state == "restarting" {
		// Between two tries it is neither healthy nor stopped.
		m.holdAlert(buildCanonicalStateID(resourceID, resourceID+"-health"))
		return
	}
	if state != "" && state != "running" {
		m.clearAlertWithResolution(buildCanonicalStateID(resourceID, resourceID+"-health"), &AlertResolution{Reason: AlertResolutionContainerStopped})
		return
	}

	health := strings.ToLower(strings.TrimSpace(container.Health))
	if health == "starting" && dockerJustRestartedContainer(container) {
		m.holdAlert(buildCanonicalStateID(resourceID, resourceID+"-health"))
		return
	}
	if health == "" || health == "none" || health == "healthy" || health == "starting" {
		m.clearDockerContainerHealthAlert(resourceID)
		return
	}

	alertID := fmt.Sprintf("docker-container-health-%s", resourceID)
	spec, err := buildCanonicalHealthAssessmentSpec(resourceID+"-health", resourceID, containerName, unifiedresources.ResourceTypeAppContainer, "docker-container-health", nil, false)
	if err != nil {
		log.Warn().
			Err(err).
			Str("resourceID", resourceID).
			Str("container", containerName).
			Msg("Skipping invalid canonical docker container health spec")
		return
	}

	severity := alertspecs.AlertSeverityWarning
	if health == "unhealthy" {
		severity = alertspecs.AlertSeverityCritical
	}

	metadata := dockerContainerAlertMetadata(host, container, containerName)
	metadata["health"] = container.Health

	// The agent says why the last health check failed, as a reason code. The
	// text is stable while the reason is, so the alert does not change on
	// every report; the failing streak stays out of it for that reason.
	message := fmt.Sprintf("Docker container '%s' health is %s", containerName, container.Health)
	summary := fmt.Sprintf("Health is %s", container.Health)
	if why := container.HealthProbe.Describe(); why != "" && health == "unhealthy" {
		message += " (health check: " + why + ")"
		summary += " (" + why + ")"
		metadata["healthProbeReason"] = container.HealthProbe.Reason
	}

	_, _ = m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
		Spec: spec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt: time.Now(),
			HealthAssessment: &alertspecs.HealthAssessmentEvidence{
				Signal:   "docker-container-health",
				Severity: severity,
				Codes:    []string{health},
			},
		},
		AlertID:                      alertID,
		AlertType:                    "docker-container-health",
		ResourceID:                   resourceID,
		ResourceName:                 containerName,
		Node:                         nodeName,
		Instance:                     instanceName,
		Message:                      message,
		Summary:                      summary,
		Metadata:                     metadata,
		AddToRecent:                  true,
		AddToHistory:                 true,
		DispatchAsync:                false,
		NotifyOnSeverityChange:       true,
		AddToHistoryOnSeverityChange: true,
	})

	log.Warn().
		Str("container", containerName).
		Str("host", host.DisplayName).
		Str("health", container.Health).
		Msg("Docker container health alert raised")
}

// closeStoppedDockerContainerAlerts closes the usage alerts of a container that
// is not running. The usage is gone, but not because the problem was solved.
func (m *Manager) closeStoppedDockerContainerAlerts(resourceID string) {
	for _, metric := range []string{"cpu", "memory", "disk"} {
		m.clearAlertWithResolution(canonicalMetricStateID(resourceID, metric), &AlertResolution{Reason: AlertResolutionContainerStopped})
	}
	m.forgetDockerContainerMetricRuns(resourceID, "docker container not running")
}

func (m *Manager) alertOpen(alertID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, open := m.getActiveAlertNoLock(alertID)
	return open
}

func (m *Manager) clearDockerContainerHealthAlert(resourceID string) {
	m.clearAlert(buildCanonicalStateID(resourceID, resourceID+"-health"))
}

// checkDockerContainerRestartLoop detects containers stuck in a restart loop
func (m *Manager) checkDockerContainerRestartLoop(host models.DockerHost, container models.DockerContainer, resourceID, containerName, instanceName, nodeName string) {
	alertID := fmt.Sprintf("docker-container-restart-loop-%s", resourceID)
	now := time.Now()

	m.mu.Lock()
	if m.config.DockerMutedContainerHosts[host.ID] {
		m.mu.Unlock()
		return
	}

	// NormalizeDockerDefaults owns the factory values; 0 here is the
	// operator's Off, so either one set to 0 turns restart-loop alerts off.
	restartThreshold := m.config.DockerDefaults.RestartCount
	timeWindow := m.config.DockerDefaults.RestartWindow
	if restartThreshold <= 0 || timeWindow <= 0 {
		delete(m.dockerRestartTracking, resourceID)
		m.mu.Unlock()
		m.clearAlert(buildCanonicalStateID(resourceID, resourceID+"-restart-loop"))
		return
	}

	// Docker never reports a negative count. Reading one as zero keeps every
	// increase positive and their sum within the latest reported count.
	restartCount := max(container.RestartCount, 0)

	record, exists := m.dockerRestartTracking[resourceID]
	if !exists {
		record = &dockerRestartRecord{
			count:       restartCount,
			lastCount:   restartCount,
			increases:   []dockerRestartIncrease{},
			lastChecked: now,

			trackedSince: now,
		}
		m.dockerRestartTracking[resourceID] = record
		m.mu.Unlock()
		return
	}

	// Docker starts the count again at 0 when someone starts or restarts the
	// container, so a lower count is that many restarts since. A report without
	// a start time carries no inspected count and says nothing about restarts.
	if restartCount < record.lastCount && container.StartedAt != nil {
		record.lastCount = 0
	}
	if container.OOMKilled != nil && *container.OOMKilled {
		record.oomKilledAt = now
	}

	// If restart count increased, track it
	if restartCount > record.lastCount {
		record.increases = append(record.increases, dockerRestartIncrease{at: now, count: restartCount - record.lastCount})
		record.lastCount = restartCount
	}

	// Clean up old restarts outside the window
	cutoff := now.Add(-time.Duration(timeWindow) * time.Second)
	sawWholeWindow := !record.trackedSince.After(cutoff)
	var recentIncreases []dockerRestartIncrease
	recentCount := 0
	for _, increase := range record.increases {
		if increase.at.After(cutoff) {
			recentIncreases = append(recentIncreases, increase)
			recentCount += increase.count
		}
	}
	record.increases = recentIncreases
	record.lastChecked = now
	oomKilled := record.oomKilledAt.After(cutoff)

	m.mu.Unlock()

	// Check if we have a restart loop
	if recentCount > restartThreshold {
		spec, err := buildCanonicalSeverityThresholdSpec(resourceID+"-restart-loop", resourceID, containerName, unifiedresources.ResourceTypeAppContainer, "restart-count-window", 0, float64(restartThreshold+1), false)
		if err != nil {
			log.Warn().
				Err(err).
				Str("resourceID", resourceID).
				Str("container", containerName).
				Msg("Skipping invalid canonical docker container restart loop spec")
			return
		}

		metadata := dockerContainerAlertMetadata(host, container, containerName)
		metadata["restartCount"] = container.RestartCount
		metadata["recentRestarts"] = recentCount

		// The OOM kill alert needs a report that finds the container stopped. A
		// loop's reports mostly find it running, so its alert names the cause.
		cause := "restart loop detected"
		if oomKilled {
			cause = "restart loop, killed for running out of memory"
			metadata["oomKilled"] = true
		}

		_, _ = m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
			Spec: spec,
			Evidence: alertspecs.AlertEvidence{
				ObservedAt: now,
				SeverityThreshold: &alertspecs.SeverityThresholdEvidence{
					Metric:    "restart-count-window",
					Direction: alertspecs.ThresholdDirectionAbove,
					Observed:  float64(recentCount),
				},
			},
			AlertID:      alertID,
			AlertType:    "docker-container-restart-loop",
			ResourceID:   resourceID,
			ResourceName: containerName,
			Node:         nodeName,
			Instance:     instanceName,
			Message:      fmt.Sprintf("Docker container '%s' has restarted %d times in the last %d minutes (%s)", containerName, recentCount, timeWindow/60, cause),
			Summary:      fmt.Sprintf("Restarted %d times in the last %d minutes (%s)", recentCount, timeWindow/60, cause),
			Metadata:     metadata,
			AddToRecent:  true,
			AddToHistory: true,
		})

		log.Warn().
			Str("container", containerName).
			Str("host", host.DisplayName).
			Int("restarts", recentCount).
			Msg("Docker container restart loop detected")
	} else if recentCount == 0 && sawWholeWindow {
		// The loop has stopped once a whole window passes without a restart.
		// A count that dips to the limit is a slower loop, and one Pulse only
		// just began to follow, after its own restart or the host's silence,
		// says nothing yet.
		m.clearAlert(buildCanonicalStateID(resourceID, resourceID+"-restart-loop"))
	} else {
		m.holdAlert(buildCanonicalStateID(resourceID, resourceID+"-restart-loop"))
	}
}

// checkDockerContainerOOMKill detects when the runtime explicitly reports that
// a container was killed due to out of memory.
func (m *Manager) checkDockerContainerOOMKill(host models.DockerHost, container models.DockerContainer, resourceID, containerName, instanceName, nodeName string) {
	alertID := fmt.Sprintf("docker-container-oom-%s", resourceID)

	state := strings.ToLower(strings.TrimSpace(container.State))
	if (state == "exited" || state == "dead") && container.OOMKilled != nil && *container.OOMKilled {
		spec, err := buildCanonicalHealthAssessmentSpec(resourceID+"-oom-kill", resourceID, containerName, unifiedresources.ResourceTypeAppContainer, "docker-container-exit", []string{"oom-kill"}, false)
		if err != nil {
			log.Warn().
				Err(err).
				Str("resourceID", resourceID).
				Str("container", containerName).
				Msg("Skipping invalid canonical docker container OOM spec")
			return
		}

		metadata := dockerContainerAlertMetadata(host, container, containerName)
		metadata["exitCode"] = container.ExitCode
		metadata["oomKilled"] = true
		metadata["memoryUsageBytes"] = container.MemoryUsage
		metadata["memoryLimitBytes"] = container.MemoryLimit

		_, _ = m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
			Spec: spec,
			Evidence: alertspecs.AlertEvidence{
				ObservedAt: time.Now(),
				HealthAssessment: &alertspecs.HealthAssessmentEvidence{
					Signal:   "docker-container-exit",
					Severity: alertspecs.AlertSeverityCritical,
					Codes:    []string{"oom-kill"},
				},
			},
			AlertID:      alertID,
			AlertType:    "docker-container-oom-kill",
			ResourceID:   resourceID,
			ResourceName: containerName,
			Node:         nodeName,
			Instance:     instanceName,
			Message:      fmt.Sprintf("Docker container '%s' was killed due to out of memory (OOM)", containerName),
			Summary:      "Killed due to out of memory (OOM)",
			Metadata:     metadata,
			AddToRecent:  true,
			AddToHistory: true,
		})

		log.Error().
			Str("container", containerName).
			Str("host", host.DisplayName).
			Int64("memoryUsage", container.MemoryUsage).
			Int64("memoryLimit", container.MemoryLimit).
			Msg("Docker container OOM killed")
	} else if state == "restarting" || (state == "running" && dockerJustRestartedContainer(container)) {
		m.holdAlert(buildCanonicalStateID(resourceID, resourceID+"-oom-kill"))
	} else {
		// Unknown reports from older agents and explicit false reports both fail
		// closed. Exit code 137 proves SIGKILL only; it is not OOM evidence.
		m.clearAlert(buildCanonicalStateID(resourceID, resourceID+"-oom-kill"))
	}
}

// checkDockerContainerMemoryLimit alerts when container approaches its memory limit
func (m *Manager) checkDockerContainerMemoryLimit(host models.DockerHost, container models.DockerContainer, resourceID, containerName, instanceName, nodeName string) {
	// Only check if container is running and has a memory limit
	state := strings.ToLower(strings.TrimSpace(container.State))
	if state != "" && state != "running" {
		m.clearAlertWithResolution(buildCanonicalStateID(resourceID, resourceID+"-memory-limit"), &AlertResolution{Reason: AlertResolutionContainerStopped})
		return
	}
	if state != "running" || container.MemoryLimit <= 0 {
		m.clearAlert(buildCanonicalStateID(resourceID, resourceID+"-memory-limit"))
		return
	}

	alertID := fmt.Sprintf("docker-container-memory-limit-%s", resourceID)

	// Get config values with defaults
	m.mu.RLock()
	warnThreshold := float64(m.config.DockerDefaults.MemoryWarnPct)
	criticalThreshold := float64(m.config.DockerDefaults.MemoryCriticalPct)
	m.mu.RUnlock()
	// NormalizeDockerDefaults owns the factory values; 0 here is the
	// operator's Off for that level.
	if warnThreshold <= 0 && criticalThreshold <= 0 {
		m.clearAlert(buildCanonicalStateID(resourceID, resourceID+"-memory-limit"))
		return
	}

	// Calculate percentage of limit used
	limitPercent := (float64(container.MemoryUsage) / float64(container.MemoryLimit)) * 100

	// An open memory alert is about the same reading. A second alert only adds
	// something when it is the more severe one.
	if !m.alertOpen(buildCanonicalStateID(resourceID, resourceID+"-memory-limit")) {
		m.mu.RLock()
		memory, open := m.getActiveAlertNoLock(canonicalMetricStateID(resourceID, "memory"))
		covered := open && (memory.Level == AlertLevelCritical || criticalThreshold <= 0 || limitPercent < criticalThreshold)
		m.mu.RUnlock()
		if covered {
			return
		}
	}

	activation := warnThreshold
	if activation <= 0 {
		activation = criticalThreshold
	}
	recovery := activation - 5
	spec, err := buildCanonicalSeverityThresholdSpecWithRecovery(resourceID+"-memory-limit", resourceID, containerName, unifiedresources.ResourceTypeAppContainer, "memory-limit-percent", warnThreshold, criticalThreshold, &recovery, false)
	if err != nil {
		log.Warn().
			Err(err).
			Str("resourceID", resourceID).
			Str("container", containerName).
			Msg("Skipping invalid canonical docker container memory limit spec")
		return
	}

	metadata := dockerContainerAlertMetadata(host, container, containerName)
	metadata["memoryUsageBytes"] = container.MemoryUsage
	metadata["memoryLimitBytes"] = container.MemoryLimit
	metadata["limitPercent"] = limitPercent

	_, _ = m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
		Spec: spec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt: time.Now(),
			SeverityThreshold: &alertspecs.SeverityThresholdEvidence{
				Metric:    "memory-limit-percent",
				Direction: alertspecs.ThresholdDirectionAbove,
				Observed:  limitPercent,
			},
		},
		AlertID:      alertID,
		AlertType:    "docker-container-memory-limit",
		ResourceID:   resourceID,
		ResourceName: containerName,
		Node:         nodeName,
		Instance:     instanceName,
		Message:      fmt.Sprintf("Docker container '%s' is using %.1f%% of its memory limit (%d MB / %d MB)", containerName, limitPercent, container.MemoryUsage/(1024*1024), container.MemoryLimit/(1024*1024)),
		Summary:      fmt.Sprintf("Using %.1f%% of its memory limit (%d MB / %d MB)", limitPercent, container.MemoryUsage/(1024*1024), container.MemoryLimit/(1024*1024)),
		Metadata:     metadata,
		AddToRecent:  true,
		AddToHistory: true,
	})

	if limitPercent >= warnThreshold {
		log.Warn().
			Str("container", containerName).
			Str("host", host.DisplayName).
			Float64("limitPercent", limitPercent).
			Msg("Docker container approaching memory limit")
	}
}

func (m *Manager) forgetDockerContainerMetricRuns(resourceID, saveReason string, metrics ...string) {
	if resourceID == "" {
		return
	}
	if len(metrics) == 0 {
		metrics = []string{"cpu", "memory", "disk"}
	}
	m.mu.Lock()
	now := m.policyNow()
	intentChanged := false
	for _, metric := range metrics {
		if m.forgetSpecNoLock(resourceID, canonicalMetricSpecID(resourceID, metric), canonicalMetricStateID(resourceID, metric), now) {
			intentChanged = true
		}
	}
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync(saveReason)
	}
}

func (m *Manager) forgetDockerHostContainerMetricRuns(hostID, saveReason string) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return
	}
	prefix := DockerHostResourceID(hostID) + "/"
	metrics := []string{"cpu", "memory", "disk"}
	m.mu.Lock()
	containers := make(map[string]struct{})
	if m.core != nil {
		m.core.CollectPendingResourceIDs(containers, func(id string) bool { return strings.HasPrefix(id, prefix) })
	}
	for _, alert := range m.activeAlerts {
		if alert != nil && strings.HasPrefix(alert.ResourceID, prefix) {
			containers[alert.ResourceID] = struct{}{}
		}
	}
	for _, pending := range m.intentPending {
		if strings.HasPrefix(pending.ResourceID, prefix) {
			containers[pending.ResourceID] = struct{}{}
		}
	}
	now := m.policyNow()
	intentChanged := false
	for container := range containers {
		for _, metric := range metrics {
			if m.forgetSpecNoLock(container, canonicalMetricSpecID(container, metric), canonicalMetricStateID(container, metric), now) {
				intentChanged = true
			}
		}
	}
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync(saveReason)
	}
}

func (m *Manager) clearDockerContainerMetricAlerts(resourceID string, metrics ...string) {
	if len(metrics) == 0 {
		metrics = []string{"cpu", "memory", "disk"}
	}
	for _, metric := range metrics {
		m.clearAlert(canonicalMetricStateID(resourceID, metric))
	}
	m.forgetDockerContainerMetricRuns(resourceID, "docker container metrics cleared", metrics...)
}

func (m *Manager) forgetDockerUpdateIdentityNoLock(key string) {
	delete(m.dockerUpdateFirstSeenByIdentity, key)
	delete(m.dockerUpdateIdentityOwner, key)
	delete(m.dockerUpdateLastObserved, key)
}

func (m *Manager) clearDockerContainerUpdateTracking(resourceID, trackingKey string) {
	m.mu.Lock()
	delete(m.dockerUpdateFirstSeen, resourceID)
	delete(m.dockerUpdateLastObserved, resourceID)
	if trackingKey != "" {
		m.forgetDockerUpdateIdentityNoLock(trackingKey)
	}
	m.mu.Unlock()
}

func dockerUpdateTrackingKeyFromAlert(alert *Alert) string {
	if alert == nil || alert.Metadata == nil {
		return ""
	}

	metadataString := func(key string) string {
		value, ok := alert.Metadata[key]
		if !ok || value == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(value))
	}

	host := models.DockerHost{
		ID:          metadataString("hostId"),
		DisplayName: metadataString("hostName"),
		Hostname:    metadataString("hostHostname"),
	}
	container := models.DockerContainer{
		ID:    metadataString("containerId"),
		Name:  metadataString("containerName"),
		Image: metadataString("image"),
	}

	if host.ID == "" && host.DisplayName == "" && host.Hostname == "" &&
		container.ID == "" && container.Name == "" && container.Image == "" {
		return ""
	}

	return dockerUpdateTrackingKey(host, container)
}

func (m *Manager) clearDockerContainerUpdateStateLocked(alert *Alert) {
	if alert == nil {
		return
	}

	if alert.ResourceID != "" {
		delete(m.dockerUpdateFirstSeen, alert.ResourceID)
		delete(m.dockerUpdateLastObserved, alert.ResourceID)
	}
	if trackingKey := dockerUpdateTrackingKeyFromAlert(alert); trackingKey != "" {
		m.forgetDockerUpdateIdentityNoLock(trackingKey)
	}
}

func (m *Manager) clearDockerContainerUpdateAlertsLocked(cleared []string) []string {
	toClear := make([]string, 0)
	for storageKey, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		alertID := effectiveAlertID(alert, storageKey)
		if alert.Type != "docker-container-update" && !strings.HasPrefix(alertID, "docker-container-update-") {
			continue
		}
		m.clearDockerContainerUpdateStateLocked(alert)
		toClear = append(toClear, alertID)
	}
	return m.resolveConfigClearsNoLock(cleared, toClear...)
}

func (m *Manager) shouldResolveDockerContainerUpdateAlertLocked(alert *Alert) bool {
	if alert == nil {
		return false
	}

	if allDisabled, _ := m.alertPolicyTypeSwitchesNoLock("app-container"); allDisabled || m.config.DockerDefaults.UpdateAlertDelayHours < 0 {
		m.clearDockerContainerUpdateStateLocked(alert)
		return true
	}

	containerName := strings.TrimSpace(alert.ResourceName)
	containerID := ""
	hostID := ""
	if alert.Metadata != nil {
		if value, ok := alert.Metadata["containerName"].(string); ok && containerName == "" {
			containerName = value
		}
		if value, ok := alert.Metadata["containerId"].(string); ok {
			containerID = value
		}
		if value, ok := alert.Metadata["hostId"].(string); ok {
			hostID = value
		}
	}

	if override, exists := m.lookupDockerContainerOverrideNoLock(hostID, containerName, alert.ResourceID); exists && override.Disabled {
		m.clearDockerContainerUpdateStateLocked(alert)
		return true
	}
	if matchesDockerIgnoredPrefix(containerName, containerID, m.config.DockerIgnoredContainerPrefixes) {
		m.clearDockerContainerUpdateStateLocked(alert)
		return true
	}

	return false
}

func (m *Manager) touchDockerContainerUpdateAlert(alertID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if alert, exists := m.getActiveAlertNoLock(alertID); exists && alert != nil {
		alert.LastSeen = time.Now()
	}
}

// checkDockerContainerImageUpdate checks if an image update has been pending for too long
func (m *Manager) checkDockerContainerImageUpdate(host models.DockerHost, container models.DockerContainer, resourceID, containerName, instanceName, nodeName string) {
	alertID := fmt.Sprintf("docker-container-update-%s", resourceID)
	canonicalAlertID := buildCanonicalStateID(resourceID, resourceID+"-image-update")
	updateTrackingKey := dockerUpdateTrackingKey(host, container)

	// Check if update detection is enabled
	m.mu.RLock()
	delayHours := m.config.DockerDefaults.UpdateAlertDelayHours
	m.mu.RUnlock()

	// The Supervisor alias is not monitored for registry updates. Retire
	// an occurrence (and its pending age) created on older code, not just
	// stop asserting it. A missing or failed check for an eligible image
	// below is still unknown and does not clear its alert.
	supervisorAlias := host.Runtime == "docker" && !container.ComposeSourceRegistered &&
		agentsdocker.UsesHomeAssistantSupervisorAlias(container.Name, container.Image, container.Labels)
	if delayHours < 0 || supervisorAlias {
		m.clearAlert(canonicalAlertID)
		m.clearDockerContainerUpdateTracking(resourceID, updateTrackingKey)
		return
	}

	// Reports refresh tracking activity even when the registry result is cached
	// or unavailable. Do not create a pending condition from unknown evidence.
	m.mu.Lock()
	if _, exists := m.dockerUpdateFirstSeen[resourceID]; exists {
		m.dockerUpdateLastObserved[resourceID] = time.Now()
	}
	if _, exists := m.dockerUpdateFirstSeenByIdentity[updateTrackingKey]; exists {
		m.dockerUpdateLastObserved[updateTrackingKey] = time.Now()
	}
	m.mu.Unlock()

	// Check if this container has an update status reported
	if container.UpdateStatus == nil {
		// Missing update status means the condition is unknown, not resolved.
		// Preserve any active alert and first-seen tracking until we see an affirmative clear.
		m.touchDockerContainerUpdateAlert(canonicalAlertID)
		return
	}

	// Check for errors in update detection (don't alert on errors)
	if container.UpdateStatus.Error != "" {
		// A failed update check cannot confirm the pending update has been resolved.
		m.touchDockerContainerUpdateAlert(canonicalAlertID)
		return
	}

	// "No update" is a comparison result only when the agent knew the local
	// digest. Agents before #2353 compared an empty digest after a failed image
	// inspect and reported no update, which resolved a pending alert and
	// restarted its delay. Without a current digest the result is unknown.
	if !container.UpdateStatus.UpdateAvailable && strings.TrimSpace(container.UpdateStatus.CurrentDigest) == "" {
		m.touchDockerContainerUpdateAlert(canonicalAlertID)
		return
	}

	// Check if an update is available
	if !container.UpdateStatus.UpdateAvailable {
		// No update available - clear tracking and alert
		m.clearAlert(canonicalAlertID)
		m.clearDockerContainerUpdateTracking(resourceID, updateTrackingKey)
		return
	}

	// Update is available - track when we first saw it
	m.mu.Lock()
	if m.config.DockerMutedContainerHosts[host.ID] {
		m.mu.Unlock()
		return
	}
	firstSeen, exists := m.dockerUpdateFirstSeenByIdentity[updateTrackingKey]
	if !exists {
		firstSeen, exists = m.dockerUpdateFirstSeen[resourceID]
	}
	// Tracking maps are process-local, but an active occurrence survives a
	// restart. Its start is the original pending age, not a new delay window.
	// Otherwise positive reports return below-threshold without refreshing
	// LastSeen, and hourly cleanup can resolve a still-asserted update.
	if active, ok := m.getActiveAlertNoLock(canonicalAlertID); ok && active != nil &&
		active.Type == "docker-container-update" && active.ResourceID == resourceID &&
		!active.StartTime.IsZero() {
		firstSeen, exists = active.StartTime, true
	}
	if !exists {
		firstSeen = time.Now()
	}
	m.dockerUpdateFirstSeen[resourceID] = firstSeen
	m.dockerUpdateFirstSeenByIdentity[updateTrackingKey] = firstSeen
	m.dockerUpdateIdentityOwner[updateTrackingKey] = host.ID
	m.dockerUpdateLastObserved[resourceID] = time.Now()
	m.dockerUpdateLastObserved[updateTrackingKey] = time.Now()
	m.mu.Unlock()

	// Check if we've exceeded the delay threshold
	pendingDuration := time.Since(firstSeen)
	threshold := time.Duration(delayHours) * time.Hour
	if pendingDuration < threshold {
		// Not yet time to alert
		log.Debug().
			Str("container", containerName).
			Str("host", host.DisplayName).
			Str("image", container.Image).
			Dur("pending", pendingDuration).
			Dur("threshold", threshold).
			Msg("Container update pending but below alert threshold")
		return
	}

	// Create or update the alert
	pendingHours := int(pendingDuration.Hours())
	pendingFor := pendingUpdateAge(pendingHours)
	spec, err := buildCanonicalSeverityThresholdSpec(resourceID+"-image-update", resourceID, containerName, unifiedresources.ResourceTypeAppContainer, "image-update-hours", float64(delayHours), 0, false)
	if err != nil {
		log.Warn().
			Err(err).
			Str("resourceID", resourceID).
			Str("container", containerName).
			Msg("Skipping invalid canonical docker container update spec")
		return
	}

	metadata := dockerContainerAlertMetadata(host, container, containerName)
	metadata["currentDigest"] = container.UpdateStatus.CurrentDigest
	metadata["latestDigest"] = container.UpdateStatus.LatestDigest
	metadata["lastChecked"] = container.UpdateStatus.LastChecked
	metadata["firstSeen"] = firstSeen
	metadata["pendingHours"] = pendingHours
	metadata["thresholdHours"] = delayHours

	_, _ = m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
		Spec: spec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt: time.Now(),
			SeverityThreshold: &alertspecs.SeverityThresholdEvidence{
				Metric:    "image-update-hours",
				Direction: alertspecs.ThresholdDirectionAbove,
				Observed:  pendingDuration.Hours(),
			},
		},
		AlertID:           alertID,
		AlertType:         "docker-container-update",
		ResourceID:        resourceID,
		ResourceName:      containerName,
		Node:              nodeName,
		Instance:          instanceName,
		Message:           fmt.Sprintf("Docker container '%s' has an image update available for %s", containerName, pendingFor),
		Summary:           "Image update available for " + pendingFor,
		StartTimeOverride: firstSeen,
		Metadata:          metadata,
		AddToRecent:       true,
		AddToHistory:      true,
	})

	log.Warn().
		Str("container", containerName).
		Str("host", host.DisplayName).
		Str("image", container.Image).
		Int("pendingHours", pendingHours).
		Msg("Docker container has pending image update")
}

func pendingUpdateAge(hours int) string {
	switch {
	case hours == 1:
		return "1 hour"
	case hours < 48:
		return fmt.Sprintf("%d hours", hours)
	default:
		return fmt.Sprintf("%d days", hours/24)
	}
}

// isLegacyDockerHostContainerAlert reports an alert that a container without
// an ID on this host raised under the host's own reference, before such
// containers had a reference of their own. Only the host's connectivity alert
// belongs there, so no producer refreshes these. The recorded host and empty
// container ID must match too: an alert restored with a resource ID cut short
// at a "::" in another host's ID ("<base>::<suffix>") can carry this host's
// reference.
func isLegacyDockerHostContainerAlert(alert *Alert, host models.DockerHost) bool {
	hostRef := DockerHostResourceID(host.ID)
	return alert != nil && hostRef != "" && alert.ResourceID == hostRef && alert.Type != "docker-host-offline" &&
		alertMetadataString(alert, "hostId") == strings.TrimSpace(host.ID) && alertMetadataString(alert, "containerId") == ""
}

// dockerHostOwnsResourceAlert reports whether an alert under this host's
// container and service references ("docker:<host ID>/...") belongs to the
// host. The reference alone does not settle that: a host ID is whatever the
// agent reported and may contain "/", so every reference of a host "a/service"
// also starts the way the service references of host "a" do. Each Docker alert
// records the host it was raised for, and one recorded for another host is
// that host's to clear. Alerts stored without a recorded host are matched by
// reference only.
func dockerHostOwnsResourceAlert(alert *Alert, host models.DockerHost, prefix string) bool {
	if alert == nil || !strings.HasPrefix(alert.ResourceID, prefix) {
		return false
	}
	recordedHostID := alertMetadataString(alert, "hostId")
	return recordedHostID == "" || recordedHostID == strings.TrimSpace(host.ID)
}

// dropDockerContainerRunsNoLock forgets the in-flight confirmation runs, intent
// holds and restart counts of a host's containers and services, except those in
// seen. Nothing observes them any more, so no closing observation would end
// them. It leaves open alerts alone and reports whether an intent hold changed.
func (m *Manager) dropDockerContainerRunsNoLock(prefix string, seen map[string]struct{}) bool {
	unseen := func(resourceID string) bool {
		_, exists := seen[resourceID]
		return !exists && strings.HasPrefix(resourceID, prefix)
	}
	for _, resourceID := range m.core.PendingResourceIDs() {
		if unseen(resourceID) {
			m.core.DropPendingForResource(resourceID)
		}
	}
	intentChanged := false
	for key, pending := range m.intentPending {
		if unseen(pending.ResourceID) {
			intentChanged = m.clearIntentPendingNoLock(key) || intentChanged
		}
	}
	for resourceID := range m.dockerRestartTracking {
		if unseen(resourceID) {
			delete(m.dockerRestartTracking, resourceID)
		}
	}
	return intentChanged
}

func (m *Manager) cleanupDockerContainerAlertsWithTracking(host models.DockerHost, seen map[string]struct{}, seenUpdateTracking map[string]struct{}, resolution *AlertResolution) {
	prefix := fmt.Sprintf("docker:%s/", strings.TrimSpace(host.ID))
	updateTrackingPrefix := dockerUpdateTrackingHostPrefix(host)

	m.mu.Lock()
	toClear := make(map[string]*AlertResolution)
	for storageKey, alert := range m.activeAlerts {
		alertID := effectiveAlertID(alert, storageKey)
		if isLegacyDockerHostContainerAlert(alert, host) {
			toClear[alertID] = resolution
			continue
		}
		if !dockerHostOwnsResourceAlert(alert, host, prefix) {
			continue
		}
		if _, exists := seen[alert.ResourceID]; exists {
			continue
		}
		toClear[alertID] = resolution
		if resolution == nil {
			toClear[alertID] = dockerRecreatedResolution(alert, host)
		}
	}
	intentChanged := m.dropDockerContainerRunsNoLock(prefix, seen)
	// Cleanup update tracking for removed containers
	for resourceID := range m.dockerUpdateFirstSeen {
		if strings.HasPrefix(resourceID, prefix) {
			if _, exists := seen[resourceID]; !exists {
				delete(m.dockerUpdateFirstSeen, resourceID)
				delete(m.dockerUpdateLastObserved, resourceID)
			}
		}
	}
	// Pending updates are tracked by name, which an unread container's report
	// lacks. The hourly cleanup drops the ones that stay unseen.
	if seenUpdateTracking != nil && len(host.UnreadContainers) == 0 {
		for trackingKey := range m.dockerUpdateFirstSeenByIdentity {
			if !strings.HasPrefix(trackingKey, updateTrackingPrefix) {
				continue
			}
			if _, exists := seenUpdateTracking[trackingKey]; !exists {
				m.forgetDockerUpdateIdentityNoLock(trackingKey)
			}
		}
	}
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync("removed docker container pending intent cleared")
	}

	for alertID, reason := range toClear {
		m.clearAlertWithResolution(alertID, reason)
	}
}

func (m *Manager) clearDockerHostContainerAlerts(host models.DockerHost) {
	m.cleanupDockerContainerAlertsWithTracking(host, nil, map[string]struct{}{}, &AlertResolution{Reason: AlertResolutionDockerHostRemoved})
}
