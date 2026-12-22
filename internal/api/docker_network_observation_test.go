//go:build !release

package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func TestDockerNetworkRollbackObservation(t *testing.T) {
	now := time.Now().UTC()
	hash := "sha256:" + strings.Repeat("1", 64)
	group := docker.NetworkGroup{}
	for i, name := range []string{"gluetun", "byparr", "prowlarr", "qbittorrent"} {
		m := docker.NetworkMember{ID: strings.Repeat(string("abcd"[i]), 64), Name: name, Image: name + ":latest", ImageID: hash, ConfigHash: hash, RestartPolicy: "unless-stopped", Running: i != 2}
		if i == 0 {
			m.Target = hash
		} else {
			m.StartupRuntime = docker.GluetunRuntime
		}
		group.Members = append(group.Members, m)
	}
	group.Revision = group.Fingerprint()
	facts := agentexec.DockerContainerUpdateResultPayload{OperationVersion: agentexec.DockerNetworkUpdateOperationVersion, Operation: "update", ActionID: "vpn-action", RequestID: "attempt", ContainerID: group.Members[0].ID, MutationStarted: true, RollbackAttempted: true, RolledBack: true, Network: &docker.NetworkChange{Group: group}}
	commander := &observingDockerActionAgentCommander{}
	e := dockerContainerActionExecutor{observer: agentDockerContainerPostconditionObserver{commander}}
	obs := e.observeUpdate(context.Background(), facts.ActionID, "agent", "docker", facts)
	if len(commander.observations) != 1 || !commander.observations[0].Network || obs == nil {
		t.Fatal("did not request independent group observation")
	}
	check := func(t *testing.T, want unified.ActionCompensationStatus) {
		t.Helper()
		result, err := dockerContainerUpdateExecutionResult("app-container:vpn", "agent", facts, obs, now)
		if err != nil {
			t.Fatal(err)
		}
		truth := result.ActionResultV2.Compensation
		if truth.Status != want || want == unified.ActionCompensationSucceeded && (truth.Verification.EvidenceClass != unified.ActionEvidenceIndependent || truth.RestoredState == nil) {
			t.Fatalf("unexpected rollback evidence: %+v", truth)
		}
	}
	check(t, unified.ActionCompensationInconclusive)
	live := group.Clone()
	live.Members[0].Target = ""
	live.Members[1].ConfigHash = "sha256:" + strings.Repeat("2", 64)
	live.Revision = live.Fingerprint()
	obs.Snapshot.Network = live
	check(t, unified.ActionCompensationSucceeded)
	for name, change := range map[string]func(*docker.NetworkGroup){
		"policy":   func(g *docker.NetworkGroup) { g.Members[2].RestartPolicy = "no" },
		"stopped":  func(g *docker.NetworkGroup) { g.Members[2].Running = true },
		"identity": func(g *docker.NetworkGroup) { g.Members[1].ID = strings.Repeat("e", 64) },
		"image":    func(g *docker.NetworkGroup) { g.Members[1].ImageID = "sha256:" + strings.Repeat("5", 64) },
		"missing":  func(g *docker.NetworkGroup) { g.Members = g.Members[:3] },
		"runtime":  func(g *docker.NetworkGroup) { g.Members[1].StartupRuntime = "" },
		"extra": func(g *docker.NetworkGroup) {
			m := g.Members[1]
			m.ID = strings.Repeat("f", 64)
			m.Name = "six"
			g.Members = append(g.Members, m)
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := live.Clone()
			change(g)
			g.Revision = g.Fingerprint()
			obs.Snapshot.Network = g
			check(t, unified.ActionCompensationInconclusive)
		})
	}
	obs.Snapshot.Network = live
	obs.TrustDomain = "agent:agent"
	check(t, unified.ActionCompensationInconclusive)
	obs.TrustDomain = "docker-daemon:agent"
	obs.Snapshot.ObservedAt = now.Add(-time.Hour)
	check(t, unified.ActionCompensationInconclusive)
}
