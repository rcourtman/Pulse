package dockeragent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	dockerspec "github.com/moby/docker-image-spec/specs-go/v1"
	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/jsonstream"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

// ContainerUpdateResult captures the outcome of a container update operation.
type ContainerUpdateResult struct {
	Success         bool   `json:"success"`
	ContainerID     string `json:"containerId"`
	OldContainerID  string `json:"oldContainerId,omitempty"`
	NewContainerID  string `json:"newContainerId,omitempty"`
	ContainerName   string `json:"containerName"`
	OldImageDigest  string `json:"oldImageDigest,omitempty"`
	NewImageDigest  string `json:"newImageDigest,omitempty"`
	BackupCreated   bool   `json:"backupCreated"`
	BackupContainer string `json:"backupContainer,omitempty"`
	// RollbackAttempted / RolledBack record compensation truth: whether a
	// failure path tried to restore the original container, and whether the
	// restore itself succeeded.
	RollbackAttempted bool   `json:"rollbackAttempted,omitempty"`
	RolledBack        bool   `json:"rolledBack,omitempty"`
	Error             string `json:"error,omitempty"`
	// ReasonCode names the step that stopped a failed update before it
	// changed the container (agentexec.ActionRefusal* codes). It stays empty
	// on success and once a change has started.
	ReasonCode string `json:"reasonCode,omitempty"`
}

type updateContainerCommandPayload struct {
	ContainerID string `json:"containerId"`
}

func (a *Agent) decodeUpdateContainerPayload(payload map[string]any) (updateContainerCommandPayload, error) {
	var commandPayload updateContainerCommandPayload

	body, err := a.jsonMarshal(payload)
	if err != nil {
		return commandPayload, fmt.Errorf("marshal update command payload: %w", err)
	}

	if err := json.Unmarshal(body, &commandPayload); err != nil {
		return commandPayload, fmt.Errorf("decode update command payload: %w", err)
	}

	commandPayload.ContainerID = strings.TrimSpace(commandPayload.ContainerID)
	if commandPayload.ContainerID == "" {
		return commandPayload, errors.New("missing containerId in payload")
	}

	return commandPayload, nil
}

// sanitizeSharedNamespaceConfig strips settings that the daemon derives from
// the network mode. A container sharing another container's network namespace
// (network_mode: container:<id> / service:<x>) or the host's cannot carry its
// own hostname, ports, links, or DNS options: the daemon rejects the create
// with "conflicting options: ... and the network mode", which would leave the
// update stuck after the backup rename.
func sanitizeSharedNamespaceConfig(config *containertypes.Config, hostConfig *containertypes.HostConfig) {
	if config == nil || hostConfig == nil {
		return
	}
	if !hostConfig.NetworkMode.IsContainer() && !usesHostNetwork(hostConfig) {
		return
	}
	config.Hostname = ""
	config.Domainname = ""
	if hostConfig.NetworkMode.IsContainer() {
		config.ExposedPorts = nil
		hostConfig.PortBindings = nil
		hostConfig.PublishAllPorts = false
		hostConfig.Links = nil
		hostConfig.DNS = nil
		hostConfig.DNSOptions = nil
		hostConfig.DNSSearch = nil
		hostConfig.ExtraHosts = nil
	}
}

// usesHostNetwork reports whether a container is on the host's network. The
// library's own check says no whenever it is compiled for Windows, where an
// agent can manage Linux containers too.
func usesHostNetwork(hostConfig *containertypes.HostConfig) bool {
	return hostConfig.NetworkMode == network.NetworkHost
}

type recreateNetworkAttachment struct {
	name     string
	endpoint *network.EndpointSettings
}

type containerRecreatePlan struct {
	config             *containertypes.Config
	hostConfig         *containertypes.HostConfig
	networkingConfig   *network.NetworkingConfig
	additionalNetworks []recreateNetworkAttachment
}

// buildContainerRecreatePlan turns inspect output into create input. Inspect
// mixes desired configuration with daemon-generated runtime observations, so
// it must not be passed back to ContainerCreate unchanged.
func buildContainerRecreatePlan(inspect containertypes.InspectResponse) (containerRecreatePlan, error) {
	return buildContainerRecreatePlanWithOldImage(inspect, nil)
}

// buildContainerRecreatePlanWithOldImage builds create input while subtracting
// defaults inherited verbatim from the previous image so updates adopt the new
// image's ENV, Labels, Entrypoint, Cmd, WorkingDir, User, StopSignal,
// Healthcheck, ExposedPorts, and Volumes instead of pinning stale values.
func buildContainerRecreatePlanWithOldImage(inspect containertypes.InspectResponse, oldImage *image.InspectResponse) (containerRecreatePlan, error) {
	if inspect.Config == nil {
		return containerRecreatePlan{}, errors.New("inspect response is missing container configuration")
	}
	if inspect.HostConfig == nil {
		return containerRecreatePlan{}, errors.New("inspect response is missing host configuration")
	}

	config := *inspect.Config
	hostConfig := *inspect.HostConfig
	if oldImage != nil && oldImage.Config != nil {
		stripOldImageDefaults(&config, &hostConfig, oldImage.Config)
	}
	if daemonGeneratedHostname(config.Hostname, inspect.ID) {
		config.Hostname = ""
	}
	sanitizeSharedNamespaceConfig(&config, &hostConfig)

	plan := containerRecreatePlan{
		config:     &config,
		hostConfig: &hostConfig,
	}
	if hostConfig.NetworkMode.IsContainer() || usesHostNetwork(&hostConfig) ||
		inspect.NetworkSettings == nil || len(inspect.NetworkSettings.Networks) == 0 {
		return plan, nil
	}

	networkNames := make([]string, 0, len(inspect.NetworkSettings.Networks))
	for name, endpoint := range inspect.NetworkSettings.Networks {
		if strings.TrimSpace(name) == "" || endpoint == nil {
			continue
		}
		networkNames = append(networkNames, name)
	}
	if len(networkNames) == 0 {
		return plan, nil
	}
	sort.Strings(networkNames)

	primaryNetwork := string(hostConfig.NetworkMode)
	if primaryNetwork == "" || primaryNetwork == "default" {
		primaryNetwork = "bridge"
	}
	if _, ok := inspect.NetworkSettings.Networks[primaryNetwork]; !ok {
		primaryNetwork = networkNames[0]
	}

	plan.networkingConfig = &network.NetworkingConfig{
		EndpointsConfig: map[string]*network.EndpointSettings{
			primaryNetwork: desiredEndpointSettings(inspect.NetworkSettings.Networks[primaryNetwork]),
		},
	}
	for _, name := range networkNames {
		if name == primaryNetwork {
			continue
		}
		plan.additionalNetworks = append(plan.additionalNetworks, recreateNetworkAttachment{
			name:     name,
			endpoint: desiredEndpointSettings(inspect.NetworkSettings.Networks[name]),
		})
	}
	return plan, nil
}

// desiredEndpointSettings preserves operator-configurable endpoint settings
// and deliberately drops observed runtime fields such as endpoint IDs,
// gateways, assigned addresses, prefix lengths, and generated DNS names.
func desiredEndpointSettings(endpoint *network.EndpointSettings) *network.EndpointSettings {
	if endpoint == nil {
		return &network.EndpointSettings{}
	}
	mac := append(network.HardwareAddr(nil), endpoint.MacAddress...)
	if macDerivedFromAddress(endpoint) {
		mac = nil
	}
	return &network.EndpointSettings{
		IPAMConfig: endpoint.IPAMConfig.Copy(),
		Links:      append([]string(nil), endpoint.Links...),
		Aliases:    append([]string(nil), endpoint.Aliases...),
		DriverOpts: cloneStringMap(endpoint.DriverOpts),
		GwPriority: endpoint.GwPriority,
		MacAddress: mac,
	}
}

// macDerivedFromAddress reports whether Docker made the MAC address from an IP
// address that it also picked, as it did up to version 27. Asking for that MAC
// fixes it, so once the container gets another IP address, the next one to get
// this address has the same MAC on the same network.
func macDerivedFromAddress(endpoint *network.EndpointSettings) bool {
	if !endpoint.IPAddress.Is4() || endpoint.IPAMConfig != nil && endpoint.IPAMConfig.IPv4Address.IsValid() {
		return false
	}
	ip := endpoint.IPAddress.As4()
	return slices.Equal(endpoint.MacAddress, append(network.HardwareAddr{0x02, 0x42}, ip[:]...))
}

func daemonGeneratedHostname(hostname, containerID string) bool {
	hostname = strings.ToLower(strings.TrimSpace(hostname))
	containerID = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(containerID)), "sha256:")
	if hostname == "" || containerID == "" {
		return false
	}
	return hostname == containerID || (len(hostname) == 12 && strings.HasPrefix(containerID, hostname))
}

func stripOldImageDefaults(config *containertypes.Config, hostConfig *containertypes.HostConfig, oldImg *dockerspec.DockerOCIImageConfig) {
	if config == nil || oldImg == nil {
		return
	}

	if len(config.Env) > 0 && len(oldImg.Env) > 0 {
		oldEnv := make(map[string]struct{}, len(oldImg.Env))
		for _, entry := range oldImg.Env {
			oldEnv[entry] = struct{}{}
		}
		filtered := make([]string, 0, len(config.Env))
		for _, entry := range config.Env {
			if _, inherited := oldEnv[entry]; inherited {
				continue
			}
			filtered = append(filtered, entry)
		}
		if len(filtered) == 0 {
			config.Env = nil
		} else {
			config.Env = filtered
		}
	}

	if len(config.Labels) > 0 && len(oldImg.Labels) > 0 {
		cloned := make(map[string]string, len(config.Labels))
		for k, v := range config.Labels {
			if oldVal, inherited := oldImg.Labels[k]; inherited && oldVal == v {
				continue
			}
			cloned[k] = v
		}
		if len(cloned) == 0 {
			config.Labels = nil
		} else {
			config.Labels = cloned
		}
	}

	stripInheritedCommand(config, oldImg)
	if oldImg.WorkingDir != "" && config.WorkingDir == oldImg.WorkingDir {
		config.WorkingDir = ""
	}
	if oldImg.User != "" && config.User == oldImg.User {
		config.User = ""
	}
	if oldImg.StopSignal != "" && config.StopSignal == oldImg.StopSignal {
		config.StopSignal = ""
	}
	if oldImg.Healthcheck != nil && healthchecksEqual(config.Healthcheck, oldImg.Healthcheck) {
		config.Healthcheck = nil
	}

	if len(config.ExposedPorts) > 0 && len(oldImg.ExposedPorts) > 0 {
		cloned := make(network.PortSet, len(config.ExposedPorts))
		for port, marker := range config.ExposedPorts {
			if _, inherited := oldImg.ExposedPorts[port.String()]; inherited {
				if hostConfig == nil || len(hostConfig.PortBindings[port]) == 0 {
					continue
				}
			}
			cloned[port] = marker
		}
		if len(cloned) == 0 {
			config.ExposedPorts = nil
		} else {
			config.ExposedPorts = cloned
		}
	}

	if len(config.Volumes) > 0 && len(oldImg.Volumes) > 0 {
		cloned := make(map[string]struct{}, len(config.Volumes))
		for path, marker := range config.Volumes {
			if _, inherited := oldImg.Volumes[path]; inherited {
				continue
			}
			cloned[path] = marker
		}
		if len(cloned) == 0 {
			config.Volumes = nil
		} else {
			config.Volumes = cloned
		}
	}
}

// stripInheritedCommand drops the entrypoint and command the container took
// from its old image. Docker fills in an image's command only for a container
// that also takes the image's entrypoint, so a container with an entrypoint of
// its own keeps its command even when the text matches the image's. Dropping
// it would start the entrypoint with no arguments.
func stripInheritedCommand(config *containertypes.Config, oldImg *dockerspec.DockerOCIImageConfig) {
	if !slices.Equal(config.Entrypoint, oldImg.Entrypoint) {
		if len(config.Entrypoint) == 0 {
			// The image's entrypoint was switched off. Inspect reports that as
			// no entrypoint, which create reads as "use the image's". A single
			// empty string is how the API asks for none.
			config.Entrypoint = []string{""}
		}
		return
	}
	if len(config.Cmd) == 0 && len(oldImg.Cmd) > 0 {
		// The same entrypoint was set by hand, which is the only way the
		// image's command goes missing. Keep it so the command stays away.
		return
	}
	config.Entrypoint = nil
	if slices.Equal(config.Cmd, oldImg.Cmd) {
		config.Cmd = nil
	}
}

// inheritPodmanEntrypoint leaves the entrypoint to the new image. Podman lists
// an entrypoint only when the container was given its own, so none there means
// the image's is in use, not that it was switched off as on Docker.
func inheritPodmanEntrypoint(config *containertypes.Config, oldImage *image.InspectResponse) {
	config.Entrypoint = nil
	if oldImage != nil && oldImage.Config != nil && slices.Equal(config.Cmd, oldImage.Config.Cmd) {
		config.Cmd = nil
	}
}

// daemonHostname returns the daemon's host name when a container on the host's
// network needs it, and "" when it is not needed or not known.
func (a *Agent) daemonHostname(ctx context.Context, inspect containertypes.InspectResponse) string {
	if inspect.HostConfig == nil || !usesHostNetwork(inspect.HostConfig) {
		return ""
	}
	info, err := dockerCallWithRetry(ctx, dockerCleanupCallTimeout, a.docker.Info)
	if err != nil {
		a.logger.Debug().Err(err).Msg("Could not read the daemon's host name")
		return ""
	}
	return strings.TrimSpace(info.Name)
}

// keepHostNetworkHostname gives a container on the host's network the hostname
// it was created with. Inspect shows the host's name when none was set, so only
// a different one is known to be the container's own.
func keepHostNetworkHostname(config *containertypes.Config, inspect containertypes.InspectResponse, hostName string) {
	if hostName == "" || inspect.Config.Hostname == "" || inspect.HostConfig.UTSMode.IsHost() {
		return
	}
	full := inspect.Config.Hostname
	if inspect.Config.Domainname != "" {
		full += "." + inspect.Config.Domainname
	}
	if strings.EqualFold(inspect.Config.Hostname, hostName) || strings.EqualFold(full, hostName) {
		return
	}
	config.Hostname = inspect.Config.Hostname
	config.Domainname = inspect.Config.Domainname
}

func healthchecksEqual(a, b *containertypes.HealthConfig) bool {
	if a == nil || b == nil {
		return a == b
	}
	return slices.Equal(a.Test, b.Test) &&
		a.Interval == b.Interval &&
		a.Timeout == b.Timeout &&
		a.StartPeriod == b.StartPeriod &&
		a.StartInterval == b.StartInterval &&
		a.Retries == b.Retries
}

// handleUpdateContainerCommand handles the update_container command from Pulse.
func (a *Agent) handleUpdateContainerCommand(ctx context.Context, target TargetConfig, command agentsdocker.Command) error {
	commandPayload, err := a.decodeUpdateContainerPayload(command.Payload)
	if err != nil {
		a.logger.Error().Err(err).Msg("Update command missing or invalid containerId in payload")
		if err := a.sendCommandAck(ctx, target, command.ID, agentsdocker.CommandStatusFailed, "Missing containerId in payload"); err != nil {
			a.logger.Error().
				Err(err).
				Str("commandID", command.ID).
				Str("target", target.URL).
				Msg("Failed to send failure acknowledgement")
		}
		return nil
	}
	containerID := commandPayload.ContainerID

	a.logger.Info().
		Str("commandID", command.ID).
		Str("containerId", containerID).
		Msg("Received update_container command from Pulse")

	// Send acknowledgement that we're starting the update
	if err := a.sendCommandAck(ctx, target, command.ID, agentsdocker.CommandStatusAcknowledged, "Starting container update"); err != nil {
		a.logger.Error().
			Err(err).
			Str("commandID", command.ID).
			Str("containerId", containerID).
			Str("target", target.URL).
			Msg("Failed to send acknowledgement to Pulse")
		return nil
	}

	// Create a progress callback to send step updates to Pulse
	progressFn := func(step string) {
		// Send progress update (using "in_progress" status with step message)
		if err := a.sendCommandAck(ctx, target, command.ID, agentsdocker.CommandStatusInProgress, step); err != nil {
			a.logger.Warn().
				Err(err).
				Str("commandID", command.ID).
				Str("containerId", containerID).
				Str("target", target.URL).
				Str("step", step).
				Msg("Failed to send progress update")
		}
	}

	// Perform the update with progress tracking
	result := a.updateContainerWithProgress(ctx, containerID, progressFn)

	// Send completion status
	status := agentsdocker.CommandStatusCompleted
	message := fmt.Sprintf("Container %s updated successfully", result.ContainerName)
	if !result.Success {
		status = agentsdocker.CommandStatusFailed
		message = result.Error
	}

	var payload map[string]any
	if result.Success && result.OldContainerID != "" && result.NewContainerID != "" && result.OldContainerID != result.NewContainerID {
		payload = map[string]any{
			"oldContainerId": result.OldContainerID,
			"newContainerId": result.NewContainerID,
		}
	}

	if payload != nil {
		err = a.sendCommandAckWithPayload(ctx, target, command.ID, status, message, payload)
	} else {
		err = a.sendCommandAck(ctx, target, command.ID, status, message)
	}
	if err != nil {
		a.logger.Error().
			Err(err).
			Str("commandID", command.ID).
			Str("containerId", containerID).
			Str("target", target.URL).
			Str("status", status).
			Msg("Failed to send completion acknowledgement to Pulse")
	}

	return nil
}

// updateContainerWithProgress performs the actual container update operation with progress reporting.
// This is the core logic that:
// 1. Inspects the current container configuration
// 2. Pulls the latest image
// 3. Stops and renames the old container (for backup)
// 4. Creates a new container with the same config
// 5. Starts the new container
// 6. Cleans up on success or rolls back on failure
//
// The progressFn callback is called at each step to report progress to Pulse.
func (a *Agent) updateContainerWithProgress(ctx context.Context, containerID string, progressFn func(step string)) ContainerUpdateResult {
	updateCtx, cancel := context.WithTimeout(ctx, dockerUpdateOverallTimeout)
	defer cancel()
	ctx = updateCtx

	result := ContainerUpdateResult{
		ContainerID:    containerID,
		OldContainerID: containerID,
	}

	// Helper to report progress (handles nil progressFn)
	reportProgress := func(step string) {
		if progressFn != nil {
			progressFn(step)
		}
	}

	// 1. Inspect the current container to get its full configuration
	inspect, err := dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
		return a.docker.ContainerInspect(callCtx, containerID)
	})
	if err != nil {
		result.Error = fmt.Sprintf("Failed to inspect container: %v", annotateDockerConnectionError(err))
		result.ReasonCode = agentexec.ActionRefusalTargetInspectionUnavailable
		a.logger.Error().Err(err).Str("containerId", containerID).Msg("Failed to inspect container for update")
		return result
	}

	if inspect.Config != nil && a.registeredComposeOwner(inspect.Config.Labels) {
		result.Error = "Review the registered Compose service source before updating this container."
		result.ReasonCode = agentexec.ActionRefusalTargetPreconditionFailed
		return result
	}
	result.ContainerName = strings.TrimPrefix(inspect.Name, "/")
	result.OldImageDigest = inspect.Image
	wasRunning := inspect.State != nil && inspect.State.Running

	// Reject updates for backup containers (created during previous updates)
	if strings.Contains(result.ContainerName, backupContainerMarker) {
		result.Error = "Cannot update backup containers - these are temporary and should be cleaned up"
		result.ReasonCode = agentexec.ActionRefusalTargetPreconditionFailed
		a.logger.Warn().
			Str("container", result.ContainerName).
			Msg("Rejecting update request for backup container")
		return result
	}

	if inspect.Config == nil || inspect.HostConfig == nil || inspect.State == nil ||
		inspect.ID == "" || inspect.Image == "" || inspect.Config.Image == "" || result.ContainerName == "" {
		result.Error = "Failed to prepare container recreation: incomplete container inspection"
		result.ReasonCode = agentexec.ActionRefusalTargetInspectionUnavailable
		return result
	}
	// A caller can supply a name or short ID. Only the daemon's full ID
	// identifies the same original across rename, rollback and cleanup.
	containerID = inspect.ID
	result.OldContainerID = containerID
	result.ContainerID = containerID
	imageName := inspect.Config.Image
	oldImage := a.inspectOldContainerImage(ctx, inspect.Image)

	if err := a.checkDirectUpdateSafety(ctx, inspect); err != nil {
		result.Error = err.Error()
		result.ReasonCode = agentexec.ActionPreflightReasonCode(err, agentexec.ActionRefusalTargetPreconditionFailed)
		a.logger.Warn().Err(err).Str("container", result.ContainerName).Msg("Rejecting unsafe direct container update")
		return result
	}

	a.logger.Info().
		Str("container", result.ContainerName).
		Str("image", imageName).
		Bool("wasRunning", wasRunning).
		Msg("Starting container update")

	// 2. Pull the latest image
	reportProgress(fmt.Sprintf("Pulling image %s...", imageName))
	a.logger.Info().Str("image", imageName).Msg("Pulling latest image")

	platform := a.emulatedPlatform(ctx, inspect, oldImage)
	if err := a.pullPlatformImage(ctx, imageName, platform, reportProgress); err != nil {
		result.Error = fmt.Sprintf("Failed to pull image %s: %v", imageName, annotateDockerConnectionError(err))
		result.ReasonCode = agentexec.ActionRefusalImagePullFailed
		a.logger.Error().Err(err).Str("image", imageName).Msg("Failed to pull latest image")
		return result
	}

	a.logger.Info().Str("image", imageName).Msg("Successfully pulled latest image")

	// A pull that leaves the tag on the image the container already runs has
	// nothing to replace. Recreating anyway restarts the service and reports
	// an update that never happened, so stop here before touching it.
	pulledImageID, err := a.pulledImageID(ctx, imageName)
	if err != nil {
		result.Error = fmt.Sprintf("Could not verify the pulled image %s: %v", imageName, err)
		result.ReasonCode = agentexec.ActionRefusalTargetInspectionUnavailable
		return result
	}
	if strings.EqualFold(pulledImageID, strings.TrimSpace(inspect.Image)) {
		result.Error = fmt.Sprintf("The registry has no newer image for %s; the container already runs it", imageName)
		result.ReasonCode = agentexec.ActionRefusalImageUnchanged
		a.logger.Warn().Str("container", result.ContainerName).Str("image", imageName).Msg("Update skipped: pulled image matches the running image")
		return result
	}

	// Pulls can take minutes. The original may have restarted or acquired
	// network clients since review. Use the live configuration for recreation
	// and refuse a change of identity or lifecycle before the first write.
	current, err := dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
		return a.docker.ContainerInspect(callCtx, containerID)
	})
	if err != nil || current.State == nil || current.Config == nil || current.HostConfig == nil {
		result.Error = "Could not verify the original container after the image pull"
		result.ReasonCode = agentexec.ActionRefusalTargetInspectionUnavailable
		return result
	}
	if current.ID != inspect.ID || current.Name != inspect.Name || current.Image != inspect.Image ||
		current.Config.Image != imageName || current.State.Running != wasRunning || current.State.StartedAt != inspect.State.StartedAt ||
		current.State.FinishedAt != inspect.State.FinishedAt || current.State.Restarting || current.State.Paused || current.State.Dead {
		result.Error = "Container changed during the image pull. Review its current state before retrying."
		result.ReasonCode = agentexec.ActionRefusalTargetStateChanged
		return result
	}
	if err := a.checkDirectUpdateSafety(ctx, current); err != nil {
		result.Error = err.Error()
		result.ReasonCode = agentexec.ActionPreflightReasonCode(err, agentexec.ActionRefusalTargetPreconditionFailed)
		return result
	}
	recreatePlan, err := buildContainerRecreatePlanWithOldImage(current, oldImage)
	if err != nil {
		result.Error = fmt.Sprintf("Failed to prepare container recreation: %v", err)
		result.ReasonCode = agentexec.ActionRefusalTargetPreconditionFailed
		return result
	}
	if a.runtime == RuntimePodman && len(current.Config.Entrypoint) == 0 {
		inheritPodmanEntrypoint(recreatePlan.config, oldImage)
	}
	keepHostNetworkHostname(recreatePlan.config, current, a.daemonHostname(ctx, current))

	if !a.beginContainerUpdate(containerID) {
		result.Error = "Another update of this container is still in progress"
		result.ReasonCode = agentexec.ActionRefusalTargetStateChanged
		return result
	}
	defer a.endContainerUpdate(containerID)
	release, ok := a.holdSelfUpdate()
	if !ok {
		result.Error = errAgentUpdatingItself.Error()
		result.ReasonCode = agentexec.ActionRefusalTargetPreconditionFailed
		return result
	}
	defer release()
	record := updateRecord{
		OriginalID: containerID, Name: result.ContainerName, WasRunning: wasRunning,
		StartedAt: current.State.StartedAt, RestartPolicy: current.HostConfig.RestartPolicy, NewImageID: pulledImageID,
		StopDeadline: stopDeadline(current.Config),
	}
	if err := a.saveUpdateRecord(record); err != nil {
		a.logger.Warn().Err(err).Msg("Could not record the container update; it cannot be recovered if the agent stops halfway")
	}
	// A rollback that did not succeed keeps its record, so it is tried again.
	// So does a stop the daemon may still carry out.
	stopMayFollow := false
	defer func() {
		if stopMayFollow {
			return
		}
		if result.Success || !result.RollbackAttempted || result.RolledBack {
			a.removeUpdateRecord(containerID)
			return
		}
		record.RollbackIncomplete = true
		if err := a.saveUpdateRecord(record); err != nil {
			a.logger.Warn().Err(err).Msg("Could not add the incomplete rollback to the update record")
		}
	}()

	// 3. Stop the current container (only if it was running).
	if wasRunning {
		reportProgress(fmt.Sprintf("Stopping container %s...", result.ContainerName))
		stopTimeout := updateStopGraceSeconds(current.Config)
		// The daemon answers only after the container has stopped, so the
		// call has to outlast the time the container is given.
		stopCallTimeout := dockerUpdateCallTimeout + time.Duration(stopTimeout)*time.Second
		_, err = dockerCallWithRetry(ctx, stopCallTimeout, func(callCtx context.Context) (struct{}, error) {
			err := a.docker.ContainerStop(callCtx, containerID, dockerContainerStopOptions{Timeout: &stopTimeout})
			return struct{}{}, err
		})
		if err != nil {
			result.Error = fmt.Sprintf("Failed to stop container: %v", annotateDockerConnectionError(err))
			a.logger.Error().Err(err).Str("container", result.ContainerName).Msg("Failed to stop container")
			a.settleFailedStop(ctx, containerID, &result)
			if stopMayFollow = !result.RollbackAttempted && stopOutcomeUnknown(ctx, err); stopMayFollow {
				record.StopDeadline = stopDeadline(current.Config)
				if err := a.saveUpdateRecord(record); err != nil {
					a.logger.Warn().Err(err).Msg("Could not extend the container update record after a stop was cut off")
				}
			}
			return result
		}

		a.logger.Info().Str("container", result.ContainerName).Msg("Container stopped")
	}

	a.keepBackupStopped(ctx, containerID, record.RestartPolicy)
	defer func() {
		if !result.Success {
			a.restoreRestartPolicy(ctx, containerID, record.RestartPolicy)
		}
	}()

	// 4. Rename the old container for backup
	backupName := result.ContainerName + backupContainerMarker + nowFn().Format("20060102_150405")
	_, err = dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (struct{}, error) {
		err := a.docker.ContainerRename(callCtx, containerID, backupName)
		return struct{}{}, err
	})
	if err != nil {
		result.Error = fmt.Sprintf("Failed to rename container for backup: %v", annotateDockerConnectionError(err))
		a.logger.Error().Err(err).Str("container", result.ContainerName).Msg("Failed to rename container for backup")
		a.settleFailedRename(ctx, containerID, result.ContainerName, wasRunning, &result)
		return result
	}

	result.BackupCreated = true
	result.BackupContainer = backupName
	a.logger.Info().Str("backup", backupName).Msg("Container renamed for backup")

	reportProgress(fmt.Sprintf("Creating new container %s...", result.ContainerName))

	// 5. Create a new container with the normalized desired configuration.
	createResp, err := dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (containertypes.CreateResponse, error) {
		return a.docker.ContainerCreate(
			callCtx,
			recreatePlan.config,
			recreatePlan.hostConfig,
			recreatePlan.networkingConfig,
			platform,
			result.ContainerName,
		)
	})
	if err != nil {
		result.Error = fmt.Sprintf("Failed to create new container: %v", annotateDockerConnectionError(err))
		a.logger.Error().Err(err).Str("container", result.ContainerName).Msg("Failed to create new container")
		// Rollback: rename backup back to original name
		result.RollbackAttempted = true
		if unanswered := a.unansweredReplacement(ctx, result.ContainerName, containerID, pulledImageID); unanswered != "" {
			result.RolledBack = a.rollbackRemoveRenameAndRestart(ctx, unanswered, backupName, result.ContainerName, containerID, wasRunning)
			return result
		}
		result.RolledBack = a.rollbackRenameAndRestart(ctx, backupName, result.ContainerName, containerID, wasRunning)
		return result
	}

	newContainerID := createResp.ID
	result.NewContainerID = newContainerID
	result.ContainerID = newContainerID
	a.logger.Info().Str("newContainerId", newContainerID).Msg("New container created")
	record.ReplacementID = newContainerID
	if err := a.saveUpdateRecord(record); err != nil {
		a.logger.Warn().Err(err).Msg("Could not add the new container to the update record")
	}

	// 6. Restore every additional network before starting the replacement.
	for _, attachment := range recreatePlan.additionalNetworks {
		reportProgress(fmt.Sprintf("Connecting container %s to network %s...", result.ContainerName, attachment.name))
		_, err := dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (struct{}, error) {
			err := a.docker.NetworkConnect(callCtx, attachment.name, newContainerID, attachment.endpoint)
			return struct{}{}, err
		})
		if err != nil {
			result.Error = fmt.Sprintf("Failed to connect new container to network %s: %v", attachment.name, annotateDockerConnectionError(err))
			a.logger.Error().Err(err).Str("network", attachment.name).Str("container", result.ContainerName).Msg("Failed to restore container network attachment")
			result.RollbackAttempted = true
			result.RolledBack = a.rollbackRemoveRenameAndRestart(ctx, newContainerID, backupName, result.ContainerName, containerID, wasRunning)
			return result
		}
	}

	// Create with the configured tag so future updates retain it. Check the
	// immutable image ID before starting anything in case another pull moved
	// that tag while we were stopping and backing up the original.
	created, err := dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
		return a.docker.ContainerInspect(callCtx, newContainerID)
	})
	if err != nil || !strings.EqualFold(created.Image, pulledImageID) {
		result.Error = "Replacement image differs from the image pulled for this update"
		if err != nil {
			result.Error = fmt.Sprintf("Could not verify the replacement image: %v", err)
		}
		result.RollbackAttempted = true
		result.RolledBack = a.rollbackRemoveRenameAndRestart(ctx, newContainerID, backupName, result.ContainerName, containerID, wasRunning)
		return result
	}

	// 7. Start and verify the new container only if the original was running.
	if wasRunning {
		reportProgress(fmt.Sprintf("Starting container %s...", result.ContainerName))
		_, err = dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (struct{}, error) {
			err := a.docker.ContainerStart(callCtx, newContainerID, dockerContainerStartOptions{})
			return struct{}{}, err
		})
		if err != nil {
			result.Error = fmt.Sprintf("Failed to start new container: %v", annotateDockerConnectionError(err))
			a.logger.Error().Err(err).Str("container", result.ContainerName).Msg("Failed to start new container")
			// Rollback: remove new container, rename backup back
			result.RollbackAttempted = true
			result.RolledBack = a.rollbackRemoveRenameAndRestart(ctx, newContainerID, backupName, result.ContainerName, containerID, wasRunning)
			return result
		}

		a.logger.Info().Str("container", result.ContainerName).Msg("New container started, verifying stability...")

		// 8. Verify container stability
		reportProgress("Verifying container stability...")
		// Wait a few seconds to ensure it doesn't crash immediately
		sleepFn(5 * time.Second)
	}

	verifyInspect, err := dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
		return a.docker.ContainerInspect(callCtx, newContainerID)
	})
	keepsRestarting := false
	if err == nil && wasRunning {
		verifyInspect, keepsRestarting, err = a.watchReplacement(ctx, newContainerID, verifyInspect, reportProgress)
	}
	if err == nil && verifyInspect.State == nil {
		err = errors.New("missing replacement state")
	}
	if err != nil {
		result.Error = fmt.Sprintf("Failed to inspect new container: %v", annotateDockerConnectionError(err))
		a.logger.Error().Err(err).Str("container", result.ContainerName).Msg("Failed to inspect new container")
		result.RollbackAttempted = true
		result.RolledBack = a.rollbackRemoveRenameAndRestart(ctx, newContainerID, backupName, result.ContainerName, containerID, wasRunning)
		return result
	}

	if wasRunning {
		// Check if running. Docker keeps Running set while a crashed
		// container waits to be restarted, so restarting counts as a crash.
		if !verifyInspect.State.Running || verifyInspect.State.Restarting || keepsRestarting {
			exitCode := verifyInspect.State.ExitCode
			stateErr := strings.TrimSpace(verifyInspect.State.Error)
			failureDetail := a.captureReplacementFailureDetail(ctx, newContainerID, verifyInspect)
			result.Error = formatReplacementCrashError(exitCode, stateErr, failureDetail)
			if keepsRestarting {
				// The exit code reads 0 while the next attempt runs.
				result.Error = "New container keeps restarting"
				if failureDetail != "" {
					result.Error += ": " + failureDetail
				}
			}
			a.logger.Error().
				Str("container", result.ContainerName).
				Int("exitCode", exitCode).
				Str("detail", failureDetail).
				Msg("New container crashed, rolling back")
			// Rollback
			result.RollbackAttempted = true
			result.RolledBack = a.rollbackRemoveRenameAndRestart(ctx, newContainerID, backupName, result.ContainerName, containerID, wasRunning)
			return result
		}

		// Check health if available
		if replacementUnhealthy(verifyInspect) {
			failureDetail := a.captureReplacementFailureDetail(ctx, newContainerID, verifyInspect)
			if failureDetail != "" {
				result.Error = fmt.Sprintf("New container reported unhealthy status (%s)", failureDetail)
			} else {
				result.Error = "New container reported unhealthy status"
			}
			a.logger.Error().
				Str("container", result.ContainerName).
				Str("detail", failureDetail).
				Msg("New container unhealthy, rolling back")
			// Rollback
			result.RollbackAttempted = true
			result.RolledBack = a.rollbackRemoveRenameAndRestart(ctx, newContainerID, backupName, result.ContainerName, containerID, wasRunning)
			return result
		}
	}

	result.NewImageDigest = verifyInspect.Image

	// 9. Schedule cleanup of backup container after a delay.
	// Re-verify the replacement is still present and healthy before removing
	// the backup so a delayed crash cannot leave the host without a restore point.
	a.runAsync(func(asyncCtx context.Context) {
		if !a.waitForAsyncDelay(5 * time.Minute) {
			return
		}
		if !a.replacementReadyForBackupCleanup(asyncCtx, newContainerID, wasRunning) {
			a.logger.Warn().
				Str("backup", backupName).
				Str("replacement", newContainerID).
				Msg("Retaining backup container because replacement is not verified healthy")
			return
		}
		if !a.backupReadyForRemoval(asyncCtx, containerID, backupName, inspect.State.StartedAt) {
			a.logger.Warn().Str("backup", backupName).Msg("Retaining backup because its identity or state changed")
			return
		}
		if err := a.docker.ContainerRemove(asyncCtx, containerID, dockerContainerRemoveOptions{}); err != nil {
			a.logger.Warn().Err(err).Str("backup", backupName).Msg("Failed to cleanup backup container")
		} else {
			a.logger.Info().Str("backup", backupName).Msg("Backup container cleaned up")
		}
	})

	result.Success = true
	a.logger.Info().
		Str("container", result.ContainerName).
		Str("oldDigest", shortDigest(result.OldImageDigest)).
		Str("newDigest", shortDigest(result.NewImageDigest)).
		Msg("Container update completed successfully")

	return result
}

const (
	// siblingInspectTimeout bounds one look at another container before an
	// update.
	siblingInspectTimeout           = 3 * time.Second
	dockerUpdateMinStopGraceSeconds = 30
	// dockerUpdateMaxStopGraceSeconds keeps a very long or unlimited stop
	// timeout from using up the time the rest of the update needs.
	dockerUpdateMaxStopGraceSeconds = 5 * 60
)

// updateStopGraceSeconds is how long a container gets to shut down before the
// daemon kills it. A container with a longer stop timeout, such as a database
// that has to flush to disk, gets its own time.
func updateStopGraceSeconds(config *containertypes.Config) int {
	if config == nil || config.StopTimeout == nil {
		return dockerUpdateMinStopGraceSeconds
	}
	if *config.StopTimeout < 0 {
		// Docker reads a negative timeout as "wait for as long as it takes".
		return dockerUpdateMaxStopGraceSeconds
	}
	return min(max(*config.StopTimeout, dockerUpdateMinStopGraceSeconds), dockerUpdateMaxStopGraceSeconds)
}

// settleFailedStop decides what a failed stop left behind. The call can fail
// after the daemon already stopped the container (a timeout or a lost
// response), so the failure counts as changing nothing only when the container
// is seen still running. Otherwise the service may be down, and starting it
// again is a rollback whose outcome the result reports.
func (a *Agent) settleFailedStop(ctx context.Context, containerID string, result *ContainerUpdateResult) {
	rbCtx, cancel := rollbackContext(ctx)
	defer cancel()
	inspect, err := dockerCallWithRetry(rbCtx, dockerUpdateRollbackTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
		return a.docker.ContainerInspect(callCtx, containerID)
	})
	if err == nil && inspect.State != nil && inspect.State.Running {
		result.ReasonCode = agentexec.ActionRefusalContainerStopFailed
		return
	}
	result.RollbackAttempted = true
	if startErr := a.startOriginalContainer(rbCtx, containerID); startErr != nil {
		a.logger.Warn().Err(startErr).Str("container", result.ContainerName).Msg("Rollback step failed: restart original container after stop failure")
		return
	}
	result.RolledBack = true
}

// stopOutcomeUnknown reports whether a stop failed without an answer from the
// daemon: the update was cancelled, the call timed out or the connection broke.
// The daemon carries on with a stop it was asked for.
func stopOutcomeUnknown(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || isTransientDockerError(err)
}

// settleFailedRename decides what a failed backup rename left behind. The
// rename itself may have happened before its response was lost, so the
// container's current name is read back: a renamed container gets its
// original name back, a stopped one is started again, and only a container
// that was neither renamed nor stopped counts as unchanged.
func (a *Agent) settleFailedRename(ctx context.Context, containerID, originalName string, wasRunning bool, result *ContainerUpdateResult) {
	rbCtx, cancel := rollbackContext(ctx)
	defer cancel()
	inspect, err := dockerCallWithRetry(rbCtx, dockerUpdateRollbackTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
		return a.docker.ContainerInspect(callCtx, containerID)
	})
	renamed := err != nil || strings.TrimPrefix(inspect.Name, "/") != originalName
	if !renamed && !wasRunning {
		result.ReasonCode = agentexec.ActionRefusalContainerRenameFailed
		return
	}
	result.RollbackAttempted = true
	restored := true
	if renamed {
		_, renameErr := dockerCallWithRetry(rbCtx, dockerUpdateRollbackTimeout, func(callCtx context.Context) (struct{}, error) {
			return struct{}{}, a.docker.ContainerRename(callCtx, containerID, originalName)
		})
		if renameErr != nil {
			restored = false
			a.logger.Warn().Err(renameErr).Str("container", originalName).Msg("Rollback step failed: restore original name after backup rename failure")
		}
	}
	if wasRunning {
		if startErr := a.startOriginalContainer(rbCtx, containerID); startErr != nil {
			restored = false
			a.logger.Warn().Err(startErr).Str("container", originalName).Msg("Rollback step failed: restart original container after backup rename failure")
		}
	}
	result.RolledBack = restored
}

// unansweredReplacement returns the replacement a failed create left behind. The
// daemon can have made it before its answer was lost, and it then holds the name
// the original has to get back. As in recovery, it is known by its image and by
// never having been started.
func (a *Agent) unansweredReplacement(ctx context.Context, name, originalID, imageID string) string {
	rbCtx, cancel := rollbackContext(ctx)
	defer cancel()
	holder, err := dockerCallWithRetry(rbCtx, dockerCleanupCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
		return a.docker.ContainerInspect(callCtx, name)
	})
	if err != nil || holder.ID == originalID || holder.Image != imageID || holder.State == nil || holder.State.Status != containertypes.StateCreated {
		return ""
	}
	return holder.ID
}

func (a *Agent) startOriginalContainer(ctx context.Context, containerID string) error {
	_, err := dockerCallWithRetry(ctx, dockerUpdateRollbackTimeout, func(callCtx context.Context) (struct{}, error) {
		return struct{}{}, a.docker.ContainerStart(callCtx, containerID, dockerContainerStartOptions{})
	})
	return err
}

// pullUpdateImage downloads the image and waits for the daemon to finish.
// The daemon reports most pull failures (rate limits, denied access, missing
// manifests) inside the progress stream rather than as the call's error, and
// a stream cut off by the timeout ends early without one, so the stream is
// read to its end and both are treated as a failed pull.
//
// A pull is the long part of most updates, so progress, when given, hears how
// many layers are done. Runtimes that do not report finished layers say nothing.
func (a *Agent) pullUpdateImage(ctx context.Context, imageName string, progress func(string)) error {
	return a.pullPlatformImage(ctx, imageName, nil, progress)
}

// pullPlatformImage is pullUpdateImage for a given platform, or for the one the
// daemon picks when that is nil.
func (a *Agent) pullPlatformImage(ctx context.Context, imageName string, platform *v1.Platform, progress func(string)) error {
	pullCtx, cancel := context.WithTimeout(ctx, dockerImagePullTimeout)
	defer cancel()
	registryAuth := ""
	if a.registryChecker != nil {
		registryAuth = a.registryChecker.PullRegistryAuth(pullCtx, imageName)
	}
	body, err := a.docker.ImagePull(pullCtx, imageName, dockerImagePullOptions{RegistryAuth: registryAuth, Platform: platform})
	if err != nil {
		return err
	}
	defer body.Close()
	decoder := json.NewDecoder(body)
	layers := map[string]bool{} // layer ID -> done
	done, reported, reportedAt := 0, 0, time.Now()
	for {
		// errorDetail is the structured form; the plain error string is the
		// older field some daemons and API-compatible runtimes send alone.
		var message struct {
			ErrorDetail *jsonstream.Error `json:"errorDetail,omitempty"`
			Error       string            `json:"error,omitempty"`
			ID          string            `json:"id"`
			Status      string            `json:"status"`
		}
		if err := decoder.Decode(&message); err != nil {
			if errors.Is(err, io.EOF) {
				// A deadline can close the stream between messages, which
				// reads as a clean end.
				return pullCtx.Err()
			}
			if ctxErr := pullCtx.Err(); ctxErr != nil {
				return ctxErr
			}
			return fmt.Errorf("read pull progress: %w", err)
		}
		if message.ErrorDetail != nil || strings.TrimSpace(message.Error) != "" {
			text := strings.TrimSpace(message.Error)
			if message.ErrorDetail != nil && strings.TrimSpace(message.ErrorDetail.Message) != "" {
				text = strings.TrimSpace(message.ErrorDetail.Message)
			}
			if text == "" {
				text = "the daemon reported a pull failure"
			}
			return errors.New(text)
		}
		switch message.Status {
		case "Pulling fs layer":
			if _, known := layers[message.ID]; !known {
				layers[message.ID] = false
			}
		case "Already exists", "Pull complete":
			if !layers[message.ID] {
				layers[message.ID] = true
				done++
			}
		}
		if progress != nil && done != reported && time.Since(reportedAt) >= pullProgressInterval {
			reported, reportedAt = done, time.Now()
			progress(fmt.Sprintf("Pulling image %s: %d of %d layers done", imageName, done, len(layers)))
		}
	}
}

// emulatedPlatform returns the platform of a container that runs under
// emulation, which means it was asked for by name (--platform). Left to itself,
// the daemon would pull the image for its own processor. It returns nil for a
// container the processor can run, because the daemon may have picked that.
func (a *Agent) emulatedPlatform(ctx context.Context, inspect containertypes.InspectResponse, oldImage *image.InspectResponse) *v1.Platform {
	platform := &v1.Platform{}
	if descriptor := inspect.ImageManifestDescriptor; descriptor != nil && descriptor.Platform != nil {
		// The image itself can hold several platforms here.
		platform.OS, platform.Architecture = descriptor.Platform.OS, descriptor.Platform.Architecture
	} else if oldImage != nil {
		platform.OS, platform.Architecture = oldImage.Os, oldImage.Architecture
	}
	if platform.OS == "" || platform.Architecture == "" {
		return nil
	}
	info, err := dockerCallWithRetry(ctx, dockerCleanupCallTimeout, a.docker.Info)
	if err != nil {
		a.logger.Debug().Err(err).Msg("Could not read the daemon's platform")
		return nil
	}
	var native []string
	switch machine := strings.ToLower(strings.TrimSpace(info.Architecture)); machine {
	case "x86_64", "amd64":
		native = []string{"amd64", "386"}
	case "aarch64", "arm64":
		native = []string{"arm64", "arm"}
	case "armv7l", "armv6l", "armv8l", "armhf", "arm":
		native = []string{"arm"}
	case "i386", "i586", "i686", "386":
		native = []string{"386"}
	case "riscv64", "ppc64le", "s390x":
		native = []string{machine}
	default:
		return nil
	}
	if slices.Contains(native, platform.Architecture) {
		return nil
	}
	// The variant is left out: images often state one that their list does not.
	return platform
}

func (a *Agent) inspectOldContainerImage(ctx context.Context, imageID string) *image.InspectResponse {
	imageID = strings.TrimSpace(imageID)
	if a == nil || a.docker == nil || imageID == "" {
		return nil
	}
	inspected, err := dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (image.InspectResponse, error) {
		resp, _, err := a.docker.ImageInspectWithRaw(callCtx, imageID)
		return resp, err
	})
	if err != nil {
		a.logger.Debug().Err(err).Str("imageId", imageID).Msg("Could not inspect previous image defaults before container recreate")
		return nil
	}
	return &inspected
}

// A successful pull stream alone does not identify the image to run.
func (a *Agent) pulledImageID(ctx context.Context, imageName string) (string, error) {
	return dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (string, error) {
		inspect, _, err := a.docker.ImageInspectWithRaw(callCtx, imageName)
		id := strings.TrimSpace(inspect.ID)
		if err == nil && id == "" {
			err = errors.New("missing image ID")
		}
		return id, err
	})
}

const (
	// dockerUpdateRestartRecheckDelay is how long a replacement must run without
	// a restart before the update counts as done. It outlasts the pause Docker
	// leaves before its next restart attempt this early in a crash loop.
	dockerUpdateRestartRecheckDelay = 15 * time.Second
	dockerUpdateHealthPollInterval  = 2 * time.Second
	// Docker's default probe settles unhealthy after three 30s intervals, so
	// this covers default health checks without holding the update open
	// indefinitely. A check still starting at the cap is reported as such.
	dockerUpdateHealthSettleCap = 3 * time.Minute
)

func (a *Agent) updateHealthSettleCap() time.Duration {
	if a.healthSettleCap > 0 {
		return a.healthSettleCap
	}
	return dockerUpdateHealthSettleCap
}

// replacementRunning reports whether a replacement is up. Docker keeps Running
// set while a crashed container waits to be restarted.
func replacementRunning(inspect containertypes.InspectResponse) bool {
	return inspect.State != nil && inspect.State.Running && !inspect.State.Restarting
}

func replacementUnhealthy(inspect containertypes.InspectResponse) bool {
	return inspect.State != nil && inspect.State.Health != nil && inspect.State.Health.Status == "unhealthy"
}

func replacementHealthStarting(inspect containertypes.InspectResponse) bool {
	return replacementRunning(inspect) && inspect.State.Health != nil &&
		strings.EqualFold(strings.TrimSpace(string(inspect.State.Health.Status)), "starting")
}

// watchReplacement follows a started replacement until a whole interval passes
// without a restart, or until it stops, turns unhealthy or keeps restarting.
// One early look misses a replacement that crashes after a few seconds, and one
// its restart policy brings straight back. An image may restart itself once to
// finish an upgrade, so only a second restart counts as a failure. Restarts
// before the first look are forgiven if they stop there.
func (a *Agent) watchReplacement(ctx context.Context, containerID string, inspect containertypes.InspectResponse, reportProgress func(string)) (containertypes.InspectResponse, bool, error) {
	allowedRestarts := max(1, inspect.RestartCount)
	for replacementRunning(inspect) && !replacementUnhealthy(inspect) && inspect.RestartCount <= allowedRestarts {
		var err error
		restarts := inspect.RestartCount
		if replacementHealthStarting(inspect) {
			// Docker reports "starting" until the first probe passes, which
			// with the default 30s interval is long after the first look, so
			// an unhealthy replacement would otherwise never be rolled back.
			reportProgress("Waiting for container health check...")
			inspect, err = a.waitForReplacementHealth(ctx, containerID, inspect, allowedRestarts)
			if err != nil {
				return inspect, false, err
			}
			if replacementHealthStarting(inspect) && inspect.RestartCount == restarts {
				// The wait ran out without a restart. It was longer than the
				// interval below, so there is nothing more to learn from that.
				break
			}
			continue
		}
		reportProgress("Checking that the container stays up...")
		sleepFn(dockerUpdateRestartRecheckDelay)
		inspect, err = dockerCallWithRetry(ctx, dockerCleanupCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
			return a.docker.ContainerInspect(callCtx, containerID)
		})
		if err != nil {
			return inspect, false, err
		}
		if inspect.RestartCount == restarts {
			break
		}
	}
	return inspect, inspect.RestartCount > allowedRestarts, nil
}

// waitForReplacementHealth polls a started replacement until its health check
// leaves "starting", the container stops running or restarts more often than
// allowed, or the settle cap elapses, returning the latest inspect for the caller's crash and health
// checks. Inspects run under the settle cap, so reaching it mid-inspect ends
// the wait rather than failing the update; the poll count also bounds the
// loop when sleepFn does not sleep.
func (a *Agent) waitForReplacementHealth(ctx context.Context, containerID string, inspect containertypes.InspectResponse, allowedRestarts int) (containertypes.InspectResponse, error) {
	settleCap := a.updateHealthSettleCap()
	settleCtx, cancel := context.WithTimeout(ctx, settleCap)
	defer cancel()
	for polls := int(settleCap / dockerUpdateHealthPollInterval); polls > 0 && replacementHealthStarting(inspect) && inspect.RestartCount <= allowedRestarts; polls-- {
		if settleCtx.Err() != nil {
			break
		}
		sleepFn(dockerUpdateHealthPollInterval)
		next, err := dockerCallWithRetry(settleCtx, dockerUpdateCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
			return a.docker.ContainerInspect(callCtx, containerID)
		})
		if err != nil {
			if ctx.Err() == nil && settleCtx.Err() != nil {
				break
			}
			return inspect, err
		}
		inspect = next
	}
	return inspect, nil
}

func rollbackContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), dockerUpdateRollbackTimeout)
}

func (a *Agent) rollbackRenameAndRestart(ctx context.Context, backupName, originalName, originalID string, restart bool) bool {
	rbCtx, cancel := rollbackContext(ctx)
	defer cancel()
	restored := true
	if err := a.docker.ContainerRename(rbCtx, originalID, originalName); err != nil {
		restored = false
		a.logger.Warn().
			Err(err).
			Str("backup", backupName).
			Str("container", originalName).
			Msg("Rollback step failed: restore original container name")
	}
	if restart {
		if err := a.docker.ContainerStart(rbCtx, originalID, dockerContainerStartOptions{}); err != nil {
			restored = false
			a.logger.Warn().
				Err(err).
				Str("container", originalName).
				Msg("Rollback step failed: restart original container")
		}
	}
	return restored
}

func (a *Agent) rollbackRemoveRenameAndRestart(ctx context.Context, newContainerID, backupName, originalName, originalID string, restart bool) bool {
	rbCtx, cancel := rollbackContext(ctx)
	defer cancel()
	restored := true
	if err := a.docker.ContainerRemove(rbCtx, newContainerID, dockerContainerRemoveOptions{Force: true}); err != nil {
		restored = false
		a.logger.Warn().
			Err(err).
			Str("containerId", newContainerID).
			Msg("Rollback step failed: remove replacement container")
	}
	return a.rollbackRenameAndRestart(rbCtx, backupName, originalName, originalID, restart) && restored
}

const (
	replacementFailureLogLines    = 15
	replacementFailureDetailBytes = 512
)

func formatReplacementCrashError(exitCode int, stateErr, failureDetail string) string {
	base := fmt.Sprintf("New container crashed after starting (exit code %d)", exitCode)
	switch {
	case stateErr != "" && failureDetail != "":
		return fmt.Sprintf("%s: %s (logs: %s)", base, stateErr, failureDetail)
	case stateErr != "":
		return fmt.Sprintf("%s: %s", base, stateErr)
	case failureDetail != "":
		return fmt.Sprintf("%s: %s", base, failureDetail)
	default:
		return base
	}
}

// captureReplacementFailureDetail grabs bounded, secret-redacted health probe
// output or container logs from a failed replacement before rollback deletes it.
func (a *Agent) captureReplacementFailureDetail(ctx context.Context, containerID string, inspect containertypes.InspectResponse) string {
	if a == nil || a.docker == nil {
		return ""
	}
	parts := make([]string, 0, 2)
	if inspect.State != nil && inspect.State.Health != nil && len(inspect.State.Health.Log) > 0 {
		last := inspect.State.Health.Log[len(inspect.State.Health.Log)-1]
		if last != nil && strings.TrimSpace(last.Output) != "" {
			if lines, _, _ := prepareFailureLogLines(last.Output); len(lines) > 0 {
				parts = append(parts, "healthcheck: "+strings.Join(lastNonEmptyLines(lines, 3), " | "))
			}
		}
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), failureLogReadTimeout)
	defer cancel()
	if stream, err := a.docker.ContainerLogTail(readCtx, containerID, replacementFailureLogLines); err == nil && stream != nil {
		tty := inspect.Config != nil && inspect.Config.Tty
		raw, _, _ := readFailureLogStream(stream, tty)
		_ = stream.Close()
		if lines, _, _ := prepareFailureLogLines(raw); len(lines) > 0 {
			if tail := lastNonEmptyLines(lines, 4); len(tail) > 0 {
				parts = append(parts, strings.Join(tail, " | "))
			}
		}
	}
	detail := strings.TrimSpace(strings.Join(parts, " / "))
	if len(detail) > replacementFailureDetailBytes {
		detail = "..." + strings.TrimSpace(detail[len(detail)-replacementFailureDetailBytes+3:])
	}
	return detail
}

func lastNonEmptyLines(lines []string, max int) []string {
	nonEmpty := make([]string, 0, len(lines))
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			nonEmpty = append(nonEmpty, trimmed)
		}
	}
	if len(nonEmpty) > max {
		nonEmpty = nonEmpty[len(nonEmpty)-max:]
	}
	return nonEmpty
}

// Resolve the backup name again, then remove only the original ID without
// force. A later start, even followed by a stop, belongs to the operator.
func (a *Agent) backupReadyForRemoval(ctx context.Context, id, name, startedAt string) bool {
	backup, err := dockerCallWithRetry(ctx, dockerCleanupCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
		return a.docker.ContainerInspect(callCtx, name)
	})
	return err == nil && backup.ID == id && strings.TrimPrefix(backup.Name, "/") == name &&
		backup.State != nil && !backup.State.Running && !backup.State.Restarting && backup.State.StartedAt == startedAt
}

func (a *Agent) replacementReadyForBackupCleanup(ctx context.Context, newContainerID string, wasRunning bool) bool {
	if a == nil || a.docker == nil || strings.TrimSpace(newContainerID) == "" {
		return false
	}
	inspect, err := dockerCallWithRetry(ctx, dockerCleanupCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
		return a.docker.ContainerInspect(callCtx, newContainerID)
	})
	if err != nil || inspect.State == nil {
		return false
	}
	if !wasRunning {
		return true
	}
	if !inspect.State.Running || inspect.State.Restarting {
		return false
	}
	if inspect.State.Health != nil && (inspect.State.Health.Status == containertypes.Unhealthy || inspect.State.Health.Status == containertypes.Starting) {
		return false
	}
	return true
}

// checkDirectUpdateSafety refuses direct container recreation up front when
// stopping or recreating the container in place cannot be done safely:
// AutoRemove containers vanish on stop before backup, anonymous volumes would
// be replaced by empty volumes, and containers sharing this container's network
// namespace (network_mode: container:<id|name>), joined to its processes or IPC,
// or linked to it (--link) would be orphaned.
func (a *Agent) checkDirectUpdateSafety(ctx context.Context, inspect containertypes.InspectResponse) error {
	name := strings.TrimPrefix(strings.TrimSpace(inspect.Name), "/")
	if name == "" {
		name = shortDigest(inspect.ID)
	}
	if inspect.HostConfig != nil && inspect.HostConfig.AutoRemove {
		return agentexec.NewActionPreflightError(
			agentexec.ActionRefusalDockerRemovedOnStop,
			fmt.Errorf("cannot update %s in place because AutoRemove is enabled. Stopping it would remove the container before backup", name),
		)
	}
	if anonTargets := anonymousVolumeDestinations(inspect); len(anonTargets) > 0 {
		return agentexec.NewActionPreflightError(
			agentexec.ActionRefusalDockerUnnamedVolume,
			fmt.Errorf("cannot update %s in place because it uses anonymous volume data (%s). Recreating it would orphan that data in a new volume", name, strings.Join(anonTargets, ", ")),
		)
	}
	dependents, err := a.sharedNetworkDependents(ctx, inspect.ID, name)
	if err != nil {
		return agentexec.NewActionPreflightError(
			agentexec.ActionRefusalTargetInspectionUnavailable,
			fmt.Errorf("cannot inspect sibling containers for network dependencies before updating %s: %v", name, annotateDockerConnectionError(err)),
		)
	}
	if len(dependents) > 0 {
		return agentexec.NewActionPreflightError(
			agentexec.ActionRefusalDockerNetworkShared,
			fmt.Errorf("cannot update %s in place because other containers share its network (%s). Recreating it would disconnect them", name, strings.Join(dependents, ", ")),
		)
	}
	if dependents := a.sharedProcessDependents(ctx, inspect.ID, name); len(dependents) > 0 {
		return agentexec.NewActionPreflightError(
			agentexec.ActionRefusalTargetPreconditionFailed,
			fmt.Errorf("cannot update %s in place because other containers share its processes or memory (%s). They could not start again after it is replaced", name, strings.Join(dependents, ", ")),
		)
	}
	return nil
}

// sharedProcessDependents returns the containers that joined this one with
// --pid or --ipc container:<id>. Docker binds them to its ID as it does with a
// network, but only an inspect of each container shows it. A container that
// cannot be read is passed over, so one that hangs does not block updates.
func (a *Agent) sharedProcessDependents(ctx context.Context, targetID, targetName string) []string {
	listCtx, cancel := context.WithTimeout(ctx, dockerContainerListCallTimeout)
	defer cancel()
	list, err := a.docker.ContainerList(listCtx, dockerContainerListOptions{All: true})
	if err != nil {
		a.logger.Debug().Err(err).Msg("Could not list containers that may share another one's processes")
		return nil
	}
	dependents := make(agentsdocker.NetworkDependents)
	for _, sibling := range list {
		if sibling.ID == targetID || isBackupContainer(sibling.Names) {
			continue
		}
		callCtx, cancel := context.WithTimeout(listCtx, siblingInspectTimeout)
		inspect, err := a.docker.ContainerInspect(callCtx, sibling.ID)
		cancel()
		if err != nil || inspect.HostConfig == nil {
			continue
		}
		name := listedContainerName(sibling.Names)
		dependents.Add(sibling.ID, name, string(inspect.HostConfig.PidMode))
		dependents.Add(sibling.ID, name, string(inspect.HostConfig.IpcMode))
	}
	return dependents.For(targetID, targetName)
}

func anonymousVolumeDestinations(inspect containertypes.InspectResponse) []string {
	if len(inspect.Mounts) == 0 {
		return nil
	}
	explicitTargets := make(map[string]struct{})
	if inspect.HostConfig != nil {
		for _, bind := range inspect.HostConfig.Binds {
			parts := strings.Split(bind, ":")
			if len(parts) >= 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
				// Docker keeps a trailing slash here ("pgdata:/data/") but not
				// in the mount it reports back.
				explicitTargets[path.Clean(strings.TrimSpace(parts[1]))] = struct{}{}
			}
		}
		for _, m := range inspect.HostConfig.Mounts {
			if strings.TrimSpace(m.Source) != "" && strings.TrimSpace(m.Target) != "" {
				explicitTargets[path.Clean(strings.TrimSpace(m.Target))] = struct{}{}
			}
		}
	}
	seen := make(map[string]struct{})
	targets := make([]string, 0)
	for _, m := range inspect.Mounts {
		if m.Type != mount.TypeVolume {
			continue
		}
		dest := strings.TrimSpace(m.Destination)
		if dest == "" {
			continue
		}
		dest = path.Clean(dest)
		if _, explicit := explicitTargets[dest]; explicit {
			continue
		}
		if _, dup := seen[dest]; dup {
			continue
		}
		seen[dest] = struct{}{}
		targets = append(targets, dest)
	}
	sort.Strings(targets)
	return targets
}

func (a *Agent) sharedNetworkDependents(ctx context.Context, targetID, targetName string) ([]string, error) {
	if a == nil || a.docker == nil {
		return nil, nil
	}
	list, err := dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) ([]containertypes.Summary, error) {
		return a.docker.ContainerList(callCtx, dockerContainerListOptions{All: true})
	})
	if err != nil {
		return nil, err
	}
	dependents := make(agentsdocker.NetworkDependents)
	var linked []string
	for _, sibling := range list {
		if sibling.ID == targetID {
			linked = linkingContainers(sibling.Names)
		}
		if isBackupContainer(sibling.Names) {
			continue
		}
		dependents.Add(sibling.ID, listedContainerName(sibling.Names), sibling.HostConfig.NetworkMode)
	}
	names := append(dependents.For(targetID, targetName), linked...)
	sort.Strings(names)
	return slices.Compact(names), nil
}

// linkingContainers returns the containers started with --link to the one
// listed under names. Docker binds a link to the container, not to its name, so
// they would follow the stopped original and not start again.
func linkingContainers(names []string) []string {
	var linking []string
	for _, name := range names {
		parent, _, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(name), "/"), "/")
		if ok && parent != "" && !strings.Contains(parent, backupContainerMarker) {
			linking = append(linking, parent)
		}
	}
	return linking
}

func shortDigest(digest string) string {
	const digestPreviewLen = 12
	if len(digest) <= digestPreviewLen {
		return digest
	}
	return digest[:digestPreviewLen]
}
