//go:build !release

package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func TestDockerNetworkUpdateReview(t *testing.T) {
	r := dockerContainerUpdateActionResource("app-container:vpn", "docker", time.Now())
	r.Docker.ContainerID = strings.Repeat("a", 64)
	hash := "sha256:" + strings.Repeat("1", 64)
	r.Docker.ImageID = hash
	target := r.Docker.UpdateStatus.LatestDigest
	g := &docker.NetworkGroup{Members: []docker.NetworkMember{
		{ID: r.Docker.ContainerID, Name: "vpn", Running: true, ImageID: hash, Image: "qmcgaw/gluetun", ConfigHash: hash, RestartPolicy: "unless-stopped", Target: target},
		{ID: strings.Repeat("b", 64), Name: "app", Running: true, ImageID: hash, Image: "app:latest", ConfigHash: hash, RestartPolicy: "no", Target: target},
	}}
	g.Revision = g.Fingerprint()
	r.Docker.NetworkUpdate = g
	params := map[string]any{"networkMembers": g.Review(), "networkRevision": g.Revision, "upgradeClients": "app"}
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &params); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	r.Name, r.Docker.HostSourceID = "vpn", "tower"
	client := dockerContainerUpdateActionResource("app-container:app", "docker", now)
	client.Name, client.Docker.HostSourceID = "app", "tower"
	client.Docker.ContainerID = g.Members[1].ID
	client.Docker.ImageID = hash
	client.Docker.NetworkMode = "container:" + r.Docker.ContainerID
	client.Capabilities[0].Name = "stop"
	h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
	t.Cleanup(func() { _ = h.CloseStores() })
	agents := &fakeDockerActionAgentCommander{connected: map[string]bool{"agent-1": true}}
	e := newDockerContainerActionExecutor(h, agents).(dockerContainerActionExecutor)
	check := func(want bool, resources ...unified.Resource) {
		t.Helper()
		h.SetStateProvider(resourceUnifiedSeedProvider{snapshot: models.StateSnapshot{LastUpdate: now}, resources: resources})
		if got := e.networkGroupAvailable(context.Background(), r, g, params); got != want {
			t.Fatalf("group availability %v want %v", got, want)
		}
	}
	check(true, r, client)
	r.Docker.NetworkUpdateBlock = docker.CASelected
	ready := e.CheckActionAvailable(context.Background(), unified.ActionRequest{CapabilityName: "update"}, r)
	if ready.Available || ready.Reason != docker.CASelected.Error() {
		t.Fatalf("missing CA refusal: %+v", ready)
	}
	for _, p := range []map[string]any{nil, params} {
		if _, err := dockerContainerUpdateRequest("attempt", "action", "docker", r, p); err != docker.CASelected {
			t.Fatalf("CA refusal bypassed: %v", err)
		}
	}
	r.Docker.NetworkUpdateBlock = ""
	check(false, r)
	client.Docker.AgentID = "different"
	check(false, r, client)
	client.Docker.AgentID = r.Docker.AgentID
	client.Capabilities = client.Capabilities[1:]
	check(false, r, client)
	req, err := dockerContainerUpdateRequest("attempt", "action", "docker", r, params)
	if err != nil || req.Network == nil || req.Network.UpgradeClients != "app" || req.ExpectedImageDigest != hash {
		t.Fatalf("review: %v", err)
	}
	reject := func() {
		t.Helper()
		if _, err := dockerContainerUpdateRequest("attempt", "action", "docker", r, params); err == nil {
			t.Fatal("unreviewed update accepted")
		}
	}
	params["networkMembers"] = "vpn"
	reject()
	params["networkMembers"] = g.Review()
	params["upgradeClients"] = "ghost"
	reject()
	delete(params, "upgradeClients")
	r.Docker.ComposeSourceRegistered = true
	reject()
	r.Docker.ComposeSourceRegistered = false
	g.Members[1].Running = false
	g.Revision = g.Fingerprint()
	reject()
	if !req.Network.Group.Members[1].Running {
		t.Fatal("request shares mutable inventory")
	}
	r.Docker.NetworkUpdate = nil
	reject()
}

func TestDockerNetworkUpdateEvidence(t *testing.T) {
	now := time.Now().UTC()
	facts := agentexec.DockerContainerUpdateResultPayload{
		OperationVersion: agentexec.DockerNetworkUpdateOperationVersion, Operation: "update", ActionID: "vpn-action", RequestID: "attempt",
		ContainerID: strings.Repeat("a", 64), NewContainerID: strings.Repeat("b", 64), MutationStarted: true, MutationCompleted: true, ReadbackRan: true,
		NetworkResults: []agentexec.DockerNetworkReadback{{Health: "healthy", Running: true}, {Running: true}},
		After:          agentexec.DockerContainerLifecycleSnapshot{ContainerID: strings.Repeat("b", 64), State: "running", Running: true, ObservedAt: now},
	}
	observer := &dockerContainerPostconditionObservation{ObserverID: "observer", Method: "docker_api_inspect", TrustDomain: "daemon:external", ReceivedAt: now, Snapshot: agentexec.DockerContainerObservationSnapshot{ContainerID: facts.NewContainerID, State: "running", Running: true, ObservedAt: now, Health: "healthy"}}
	result, err := dockerContainerUpdateExecutionResult("app-container:vpn", "agent-1", facts, observer, now)
	if err != nil {
		t.Fatal(err)
	}
	if v := result.ActionResultV2.Verification; v.Status != unified.ActionVerificationConfirmed || v.EvidenceClass != unified.ActionEvidenceAgentAttested {
		t.Fatalf("group verification: %+v", v)
	}
	observer.Snapshot.Health = "unhealthy"
	result, err = dockerContainerUpdateExecutionResult("app-container:vpn", "agent-1", facts, observer, now)
	if err != nil || result.ActionResultV2.Verification.Status != unified.ActionVerificationContradicted {
		t.Fatalf("unhealthy provider failed to contradict the result: %v", err)
	}
}
