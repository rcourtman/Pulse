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

	"github.com/distribution/reference"
	ct "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

// The provider's own VPN probe, rather than a generic running check, must
// succeed both before the outage and before any client is allowed to start.
func vpnProvider(in ct.InspectResponse) bool {
	if in.Config == nil || in.HostConfig == nil || in.Config.Healthcheck == nil || in.HostConfig.NetworkMode != network.NetworkBridge {
		return false
	}
	name, err := reference.ParseNormalizedNamed(in.Config.Image)
	if err != nil || name.Name() != "docker.io/qmcgaw/gluetun" {
		return false
	}
	switch strings.Join(in.Config.Healthcheck.Test, " ") {
	case "CMD /gluetun-entrypoint healthcheck", "CMD-SHELL /gluetun-entrypoint healthcheck":
	default:
		return false
	}
	for _, item := range in.Config.Env {
		k, v, _ := strings.Cut(item, "=")
		if k == "FIREWALL" && !slices.Contains([]string{"on", "true", "enabled", "yes", "1"}, strings.ToLower(v)) {
			return false
		}
	}
	return true
}

func networkMember(in ct.InspectResponse, target string) (docker.NetworkMember, error) {
	var m docker.NetworkMember
	if in.Config == nil || in.HostConfig == nil || in.State == nil || in.ID == "" || in.Name == "" || in.Image == "" {
		return m, errors.New("incomplete inspection")
	}
	h, s, l := in.HostConfig, in.State, in.Config.Labels
	if l["net.unraid.docker.managed"] != "dockerman" || l["com.docker.compose.service"] != "" || l["io.podman.compose.project"] != "" || l["com.docker.compose.project"] != "" || l["com.docker.swarm.service.id"] != "" ||
		h.Privileged || h.AutoRemove || len(anonymousVolumeDestinations(in)) != 0 || !slices.Contains([]string{"no", "", "unless-stopped"}, string(h.RestartPolicy.Name)) ||
		s.Paused || s.Dead || s.Restarting || (!s.Running && s.Status != "exited" && s.Status != "created") || (s.Running && s.Health != nil && s.Health.Status != ct.Healthy) {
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
	return docker.NetworkMember{ID: in.ID, Name: strings.TrimPrefix(in.Name, "/"), Image: in.Config.Image, ImageID: in.Image, Target: target, Running: s.Running, RestartPolicy: containerRestartPolicyName(h), ConfigHash: fmt.Sprintf("sha256:%x", sha256.Sum256(b))}, nil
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
		if err == nil {
			root.NetworkUpdate = group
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
	if err != nil || !vpnProvider(root) || root.ID != id || root.State == nil || root.State.Health == nil || root.State.Health.Status != ct.Healthy {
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
		digest, ok := target(in.ID)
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
	if !group.Valid(id) {
		return nil, nil, errors.New("invalid VPN group")
	}
	return group, inspections, nil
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
	if err != nil || live.Revision != req.Network.Group.Revision {
		return nil, agentexec.NewActionPreflightError(agentexec.ActionRefusalTargetStateChanged, errors.New("VPN membership, health or configuration changed. Review the group again."))
	}
	return inspections, nil
}

func (a *Agent) TypedNetworkUpdatePreflight(ctx context.Context, req agentexec.DockerContainerUpdatePayload) error {
	_, err := a.reviewedGroup(ctx, req)
	return err
}
