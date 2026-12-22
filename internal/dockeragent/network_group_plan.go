package dockeragent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	ct "github.com/moby/moby/api/types/container"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func networkMember(in ct.InspectResponse, target string) (docker.NetworkMember, error) {
	var m docker.NetworkMember
	if in.Config == nil || in.HostConfig == nil || in.State == nil || in.ID == "" || in.Name == "" || in.Image == "" {
		return m, errors.New("incomplete inspection")
	}
	h, s, l := in.HostConfig, in.State, in.Config.Labels
	if l["net.unraid.docker.managed"] != "dockerman" || l["com.docker.compose.service"] != "" || l["io.podman.compose.project"] != "" || l["com.docker.compose.project"] != "" || l["com.docker.swarm.service.id"] != "" ||
		h.Privileged || h.AutoRemove || len(anonymousVolumeDestinations(in)) != 0 || !slices.Contains([]string{"no", "", "unless-stopped"}, string(h.RestartPolicy.Name)) ||
		s.Paused || s.Dead || s.Restarting || (!s.Running && s.Status != "exited" && s.Status != "created") || (s.Running && !networkReady(in)) {
		return m, errors.New("unsupported owner, restart policy, storage or container state")
	}
	if h.NetworkMode.IsContainer() {
		for _, cap := range h.CapAdd {
			switch strings.TrimPrefix(strings.ToUpper(string(cap)), "CAP_") {
			case "ALL", "NET_ADMIN", "SYS_ADMIN":
				return m, errors.New("client may alter the VPN network")
			}
		}
	}
	// Keep create configuration local. Include activity and attachment changes
	// so a restart or an operator edit invalidates the approved review.
	// Docker assembles the mount list from a map. Enumeration order
	// must not invalidate a review between two identical inspections.
	mounts := slices.Clone(in.Mounts)
	slices.SortFunc(mounts, func(a, b ct.MountPoint) int { return strings.Compare(a.Destination, b.Destination) })
	b, err := json.Marshal([]any{in.Config, h, s.StartedAt, s.FinishedAt, mounts, in.NetworkSettings})
	if err != nil {
		return m, err
	}
	runtime := ""
	if h.Runtime == docker.GluetunRuntime {
		if !h.NetworkMode.IsContainer() {
			return m, errors.New("VPN runtime is only for clients")
		}
		runtime = h.Runtime
	}
	return docker.NetworkMember{StartupRuntime: runtime, ID: in.ID, Name: strings.TrimPrefix(in.Name, "/"), Image: in.Config.Image, ImageID: in.Image, Target: target, Running: s.Running, RestartPolicy: containerRestartPolicyName(h), ConfigHash: fmt.Sprintf("sha256:%x", sha256.Sum256(b))}, nil
}

func refusedVPNStart(in ct.InspectResponse) bool {
	return in.State != nil && in.State.Status == "exited" && !in.State.Running && !in.State.Restarting &&
		in.HostConfig != nil && in.HostConfig.Runtime == docker.GluetunRuntime &&
		strings.Contains(in.State.Error, docker.GluetunStartRefusal)
}

// Only a refusal from our enrolled runtime distinguishes a failed start
// from an operator's deliberate stop. Never send the daemon error to Pulse.
func (a *Agent) vpnStart(ctx context.Context, in ct.InspectResponse) docker.VPNStart {
	if !featurerelease.DockerNetworkUpdate() || a.runtime != RuntimeDocker || !refusedVPNStart(in) {
		return ""
	}
	client, err := networkMember(in, "")
	if err != nil || client.StartupRuntime != docker.GluetunRuntime || strings.Contains(in.Name, backupContainerMarker) {
		return docker.VPNUnavailable
	}
	id, ok := strings.CutPrefix(string(in.HostConfig.NetworkMode), "container:")
	if !ok || len(id) != 64 || id == in.ID {
		return docker.VPNUnavailable
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if !a.gluetunRuntimeAvailable(probe) {
		return docker.VPNUnavailable
	}
	root, err := a.docker.ContainerInspect(probe, id)
	if err != nil || root.ID != id || root.Name != "/gluetun" || !docker.GluetunProvider(root) || root.State == nil {
		return docker.VPNUnavailable
	}
	s := root.State
	if !s.Running || s.Status != "running" || s.Health == nil || s.Health.Status != ct.Healthy || s.Paused || s.Restarting || s.Dead {
		return docker.VPNWaiting
	}
	if _, err := networkMember(root, ""); err != nil {
		return docker.VPNUnavailable
	}
	if !a.liveTunnel(probe, root) {
		return docker.VPNWaiting
	}
	// Docker may have started the client itself during the TLS check.
	// A new attempt, a changed attachment or a cleared refusal invalidates
	// the stopped-client review, even if the provider stayed healthy.
	current, err := a.docker.ContainerInspect(probe, client.ID)
	if err != nil || probe.Err() != nil || !refusedVPNStart(current) || current.RestartCount != in.RestartCount {
		return docker.VPNUnavailable
	}
	again, err := networkMember(current, "")
	if err != nil || again != client {
		return docker.VPNUnavailable
	}
	return docker.VPNReady
}

// Re-read after the handshake. A healthy replacement with the same
// name or a restarted process cannot inherit evidence from the old VPN.
func (a *Agent) liveTunnel(ctx context.Context, root ct.InspectResponse, clients ...int) bool {
	s := root.State
	if s == nil || !s.Running || s.Paused || s.Dead || s.Restarting || s.Health == nil || s.Health.Status != ct.Healthy || !docker.GluetunProvider(root) ||
		!a.docker.CheckGluetunPath(ctx, s.Pid, clients...) {
		return false
	}
	again, err := a.docker.ContainerInspect(ctx, root.ID)
	if err != nil || again.ID != root.ID || again.Name != root.Name || !docker.GluetunProvider(again) || again.State == nil || ctx.Err() != nil {
		return false
	}
	current := again.State
	return current.Pid == s.Pid && current.StartedAt == s.StartedAt && current.Running && !current.Paused && !current.Restarting && !current.Dead && current.Health != nil && current.Health.Status == ct.Healthy
}

func (a *Agent) projectNetworkGroups(ctx context.Context, rows []docker.Container) {
	if a.runtime != RuntimeDocker {
		return
	}
	byID := map[string]*docker.Container{}
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}
	for i := range rows {
		root := &rows[i]
		if root.ComposeSourceRegistered || root.UpdateStatus == nil || !root.UpdateStatus.UpdateAvailable || root.UpdateStatus.Error != "" || !strings.Contains(root.Image, "qmcgaw/gluetun") {
			continue
		}
		inspect, cancel := context.WithTimeout(ctx, 8*time.Second)
		group, _, err := a.inspectNetworkGroup(inspect, root.ID, func(id string) (string, bool) {
			r := byID[id]
			if r == nil || r.ComposeSourceRegistered {
				return "", false
			}
			if u := r.UpdateStatus; u != nil && u.UpdateAvailable && u.Error == "" {
				return u.LatestDigest, true
			}
			return "", true
		})
		cancel()
		var block docker.NetworkUpdateBlock
		root.NetworkUpdate, root.NetworkUpdateBlock = nil, ""
		if err == nil {
			root.NetworkUpdate = group
		} else if errors.As(err, &block) {
			root.NetworkUpdateBlock = block
		}
	}
}

// Rebuild membership from the daemon, including stopped and filtered clients.
// Only direct, immutable container references are eligible on Unraid.
func (a *Agent) inspectNetworkGroup(ctx context.Context, id string, target func(string) (string, bool)) (*docker.NetworkGroup, []ct.InspectResponse, error) {
	if !featurerelease.DockerNetworkUpdate() || a.runtime != RuntimeDocker || a.docker == nil {
		return nil, nil, errors.New("group updates unavailable")
	}
	list, err := a.docker.ContainerList(ctx, dockerContainerListOptions{All: true})
	if err != nil {
		return nil, nil, err
	}
	deps := make(docker.NetworkDependents)
	ids := map[string]string{}
	for _, item := range list {
		if len(item.Names) == 0 || item.ID == "" {
			return nil, nil, errors.New("incomplete Docker inventory")
		}
		name := strings.TrimPrefix(item.Names[0], "/")
		ids[name] = item.ID
		deps.Add(item.ID, name, item.HostConfig.NetworkMode)
	}
	root, err := a.docker.ContainerInspect(ctx, id)
	if err != nil || !docker.GluetunProvider(root) || root.ID != id || root.State == nil || root.State.Health == nil || root.State.Health.Status != ct.Healthy {
		return nil, nil, errors.New("Gluetun VPN health is unavailable")
	}
	name := strings.TrimPrefix(root.Name, "/")
	users := deps.For(id, name)
	if len(users) == 0 || len(users) > 15 || ids[name] != id {
		return nil, nil, errors.New("no supported VPN group")
	}
	group := &docker.NetworkGroup{}
	var inspections []ct.InspectResponse
	for index, n := range append([]string{name}, users...) {
		in := root
		if index != 0 {
			in, err = a.docker.ContainerInspect(ctx, ids[n])
			if err != nil || in.HostConfig == nil || string(in.HostConfig.NetworkMode) != "container:"+id || len(deps.For(ids[n], n)) != 0 {
				return nil, nil, errors.New("unsupported shared network relationship")
			}
		}
		var digest string
		ok := true
		if target != nil {
			digest, ok = target(in.ID)
		}
		if !ok || in.ID != ids[n] || in.Name != "/"+n || strings.Contains(n, backupContainerMarker) {
			return nil, nil, errors.New("network membership changed")
		}
		m, err := networkMember(in, digest)
		if err != nil {
			return nil, nil, err
		}
		group.Members = append(group.Members, m)
		inspections = append(inspections, in)
	}
	group.Revision = group.Fingerprint()
	if target == nil && !group.ValidObservation(id) || target != nil && !group.Valid(id) {
		return nil, nil, errors.New("invalid VPN group")
	}
	if group.Members[1].StartupRuntime != "" && !a.gluetunRuntimeAvailable(ctx) {
		return nil, nil, errors.New("Gluetun startup runtime unavailable")
	}
	var clients []int
	for _, in := range inspections[1:] {
		if in.State.Running {
			clients = append(clients, in.State.Pid)
		}
	}
	if !a.liveTunnel(ctx, root, clients...) {
		return nil, nil, errors.New("cannot verify traffic through the shared VPN tunnel")
	}
	// Observation and recovery must still work when ownership changes.
	if target != nil {
		if err := checkNetworkOwnership("/", group.Members); err != nil {
			return nil, nil, err
		}
	}
	return group, inspections, nil
}

// InspectDockerNetwork reconstructs the complete live inventory without
// consulting the transaction, its journal, or the expected member list.
func (a *Agent) InspectDockerNetwork(ctx context.Context, id string) (agentexec.DockerContainerObservationSnapshot, error) {
	var snapshot agentexec.DockerContainerObservationSnapshot
	first, _, err := a.inspectNetworkGroup(ctx, id, nil)
	if err != nil {
		return snapshot, err
	}
	group, inspected, err := a.inspectNetworkGroup(ctx, id, nil)
	if err != nil || group.Revision != first.Revision {
		return snapshot, errors.New("network group changed during observation")
	}
	started, err := time.Parse(time.RFC3339Nano, inspected[0].State.StartedAt)
	if err != nil {
		return snapshot, errors.New("cannot verify VPN start time")
	}
	root, err := a.InspectDockerContainerLifecycle(ctx, "docker", id)
	if err != nil || root.StartedAt.IsZero() || !root.StartedAt.Equal(started) ||
		!root.Running || root.State != "running" || root.Health != agentexec.DockerContainerHealthHealthy {
		return snapshot, errors.New("VPN changed during observation")
	}
	return agentexec.DockerContainerObservationSnapshot{
		ContainerID: id, State: root.State, Running: root.Running, Health: root.Health,
		StartedAt: root.StartedAt, RestartCount: root.RestartCount, ObservedAt: root.ObservedAt, Network: group,
	}, nil
}

func (a *Agent) reviewedGroup(ctx context.Context, req agentexec.DockerContainerUpdatePayload) ([]ct.InspectResponse, error) {
	if agentexec.ValidateDockerContainerUpdatePayload(&req) != nil || req.Network == nil {
		return nil, errors.New("invalid group request")
	}
	targets := map[string]string{}
	for _, m := range req.Network.Group.Members {
		targets[m.ID] = m.Target
	}
	live, inspections, err := a.inspectNetworkGroup(ctx, req.ContainerID, func(id string) (string, bool) { d, ok := targets[id]; return d, ok })
	var block docker.NetworkUpdateBlock
	if errors.As(err, &block) {
		return nil, agentexec.NewActionPreflightError(agentexec.ActionRefusalDockerNetworkShared, block)
	}
	if err != nil || live.Revision != req.Network.Group.Revision {
		return nil, agentexec.NewActionPreflightError(agentexec.ActionRefusalTargetStateChanged, errors.New("VPN membership, health or configuration changed. Review the group again."))
	}
	return inspections, nil
}

func (a *Agent) TypedNetworkUpdatePreflight(ctx context.Context, req agentexec.DockerContainerUpdatePayload) error {
	_, err := a.reviewedGroup(ctx, req)
	return err
}

// A label or a runtime name alone is not proof of daemon registration.
// The reviewed host administrator owns both this path and the daemon.
func (a *Agent) gluetunRuntimeAvailable(ctx context.Context) bool {
	info, err := a.docker.Info(ctx)
	if err != nil || info.OSType != "linux" || info.DefaultRuntime == docker.GluetunRuntime {
		return false
	}
	rt, ok := info.Runtimes[docker.GluetunRuntime]
	return ok && rt.Path == docker.GluetunRuntimePath && len(rt.Args) == 0 && rt.Type == "" && len(rt.Options) == 0
}
