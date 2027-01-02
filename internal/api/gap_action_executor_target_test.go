package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// gapCommittedDispatch binds an action to the target Pulse sees now, as the
// action service does right before it sends the action.
func gapCommittedDispatch(t *testing.T, executor ActionExecutor, record unified.ActionAuditRecord) context.Context {
	t.Helper()
	attempt, err := unified.NewActionDispatchAttempt(record.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	attempt, err = executor.(actionlifecycle.DispatchBinder).BindActionDispatch(context.Background(), record, attempt)
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	return actionlifecycle.ContextWithCommittedDispatchAttempt(context.Background(), attempt)
}

// An action was approved for one exact target. When that target has changed or
// was replaced by the time the action is sent, nothing may reach the machine.
func TestGapActionIsNotSentToATargetThatChanged(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	startedAt := now.Add(-time.Hour)
	type subject struct {
		resource func() unified.Resource
		record   unified.ActionAuditRecord
		// executor returns what carries the action, and how often it was sent.
		executor func(*ResourceHandlers) (ActionExecutor, func() int)
		changes  map[string]func(*unified.Resource)
	}
	docker := func(h *ResourceHandlers) (ActionExecutor, func() int) {
		agents := &fakeDockerActionAgentCommander{}
		return newDockerContainerActionExecutor(h, agents), func() int { return len(agents.typedCalls) + len(agents.typedUpdateCalls) }
	}
	for name, test := range map[string]subject{
		"container restart": {
			resource: func() unified.Resource {
				r := dockerContainerActionResource("app-container:api", "docker", "running", now)
				r.Docker.StartedAt = &startedAt
				return r
			},
			record: dockerContainerActionRecord("act_restart", "app-container:api", "restart"), executor: docker,
			changes: map[string]func(*unified.Resource){
				"replaced by another container": func(r *unified.Resource) { r.Docker.ContainerID = strings.Repeat("e", 64) },
				"restarted by somebody else":    func(r *unified.Resource) { later := startedAt.Add(time.Minute); r.Docker.StartedAt = &later },
				"stopped by somebody else":      func(r *unified.Resource) { r.Docker.ContainerState = "exited" },
				"answered for by another agent": func(r *unified.Resource) { r.Docker.AgentID = "agent-2" },
			},
		},
		"container update": {
			resource: func() unified.Resource {
				return dockerContainerUpdateActionResource("app-container:api", "docker", now)
			},
			record: dockerContainerActionRecord("act_update", "app-container:api", "update"), executor: docker,
			changes: map[string]func(*unified.Resource){
				"replaced by another container": func(r *unified.Resource) { r.Docker.ContainerID = strings.Repeat("e", 64) },
				"runs another image":            func(r *unified.Resource) { r.Docker.UpdateStatus.CurrentDigest = "sha256:" + strings.Repeat("7", 64) },
				"answered for by another agent": func(r *unified.Resource) { r.Docker.AgentID = "agent-2" },
			},
		},
		"machine update": {
			resource: func() unified.Resource { return hostUpdateActionResource(now) },
			record:   hostUpdateActionRecord("act_packages"),
			executor: func(h *ResourceHandlers) (ActionExecutor, func() int) {
				agents := &fakeHostUpdateAgent{connected: true, result: &agentexec.HostUpdateResultPayload{
					ExecutionPhase: agentexec.HostUpdatePhasePreflight, Verification: agentexec.HostUpdateVerificationInconclusive,
				}}
				return newHostUpdateActionExecutor(h, agents), func() int { return len(agents.requests) }
			},
			changes: map[string]func(*unified.Resource){
				"other updates are waiting": func(r *unified.Resource) {
					r.Agent.PackageUpdates.InventoryHash = "sha256:" + strings.Repeat("e", 64)
				},
				"answered for by another agent": func(r *unified.Resource) { r.Agent.AgentID = "agent-2" },
			},
		},
		"package cache cleanup": {
			resource: func() unified.Resource { return hostStorageCleanupActionResource(now) },
			record:   hostStorageCleanupActionRecord("act_cleanup"),
			executor: func(h *ResourceHandlers) (ActionExecutor, func() int) {
				agents := verifiedHostStorageCleanupAgent()
				return newHostStorageCleanupActionExecutor(h, agents), func() int { return len(agents.requests) }
			},
			changes: map[string]func(*unified.Resource){
				"holds other files": func(r *unified.Resource) {
					r.Agent.StorageCleanup.Fingerprint = "sha256:" + strings.Repeat("e", 64)
				},
				"answered for by another agent": func(r *unified.Resource) { r.Agent.AgentID = "agent-2" },
			},
		},
		"guest shutdown": {
			resource: func() unified.Resource {
				return proxmoxGuestActionResource("vm:160", unified.ResourceTypeVM, "running", now)
			},
			record: proxmoxGuestActionRecord("act_vm", "vm:160", "shutdown"),
			executor: func(h *ResourceHandlers) (ActionExecutor, func() int) {
				agents := &fakeProxmoxActionAgentCommander{agentByHost: map[string]string{"delly": "node-agent-1", "minipc": "node-agent-2"}}
				return newProxmoxGuestActionExecutor(h, agents, nil), func() int { return len(agents.calls) }
			},
			changes: map[string]func(*unified.Resource){
				"already stopped":       func(r *unified.Resource) { r.Status = unified.StatusOffline },
				"has another VMID":      func(r *unified.Resource) { r.Proxmox.VMID = 161 },
				"moved to another node": func(r *unified.Resource) { r.Proxmox.NodeName, r.Proxmox.LinkedAgentID = "minipc", "node-agent-2" },
			},
		},
	} {
		test.changes["unchanged"] = func(*unified.Resource) {}
		for changeName, change := range test.changes {
			t.Run(name+"/"+changeName, func(t *testing.T) {
				h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
				show := func(resource unified.Resource) {
					h.SetStateProvider(resourceUnifiedSeedProvider{snapshot: models.StateSnapshot{LastUpdate: now}, resources: []unified.Resource{resource}})
				}
				show(test.resource())
				executor, sent := test.executor(h)
				ctx := gapCommittedDispatch(t, executor, test.record)
				changed := test.resource()
				change(&changed)
				show(changed)
				// The changed target could take an action of its own, so only the
				// change stands in the way of this one.
				gapCommittedDispatch(t, executor, test.record)
				result, err := executor.ExecuteAction(ctx, test.record)
				if changeName == "unchanged" {
					if err != nil || sent() != 1 {
						t.Fatalf("sent %d times, %v", sent(), err)
					}
					return
				}
				if err == nil || result != nil || sent() != 0 {
					t.Fatalf("sent %d times, result %+v, error %v", sent(), result, err)
				}
			})
		}
	}
}

// Something can protect a target after its action was approved: Proxmox locks
// a guest for a backup, or a Docker host stops taking changes. The page must
// stop offering the action, and one on its way must not go out.
func TestGapActionLeavesProtectedTargetsAlone(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	stale := func(source unified.DataSource) func(*unified.Resource) {
		return func(r *unified.Resource) {
			r.SourceStatus[source] = unified.SourceStatus{Status: "stale", LastSeen: now.Add(-time.Hour)}
		}
	}
	for _, test := range []struct {
		name, action, reason string
		protect              func(*unified.Resource)
	}{
		{"guest locked by a backup", "shutdown", "guest_locked", func(r *unified.Resource) { r.Proxmox.Lock = "backup" }},
		{"guest turned into a template", "shutdown", "template", func(r *unified.Resource) { r.Proxmox.Template = true }},
		{"guest not seen lately", "shutdown", "stale_inventory", stale(unified.SourceProxmox)},
		{"Docker host takes no changes", "restart", "host_policy_blocked", func(r *unified.Resource) {
			r.Docker.Security = &models.DockerHostSecurity{MutatingCommandsBlocked: true, MutatingCommandsBlockedReason: "authorization plugin"}
		}},
		{"Docker host takes no updates", "update", "host_policy_blocked", func(r *unified.Resource) {
			r.Docker.Security = &models.DockerHostSecurity{MutatingCommandsBlocked: true}
		}},
		{"container not seen lately", "restart", "stale_inventory", stale(unified.SourceDocker)},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
			build := func() unified.Resource {
				return dockerContainerUpdateActionResource("app-container:api", "docker", now)
			}
			record := dockerContainerActionRecord("act_protected", "app-container:api", test.action)
			dockerAgents, guestAgents := &fakeDockerActionAgentCommander{}, &fakeProxmoxActionAgentCommander{}
			executor := newDockerContainerActionExecutor(h, dockerAgents)
			if test.action == "shutdown" {
				build = func() unified.Resource {
					return proxmoxGuestActionResource("vm:160", unified.ResourceTypeVM, "running", now)
				}
				record = proxmoxGuestActionRecord("act_protected", "vm:160", test.action)
				executor = newProxmoxGuestActionExecutor(h, guestAgents, nil)
			}
			available := func(resource unified.Resource) unified.ResourceActionReadiness {
				h.SetStateProvider(resourceUnifiedSeedProvider{snapshot: models.StateSnapshot{LastUpdate: now}, resources: []unified.Resource{resource}})
				return executor.(actionlifecycle.AvailabilityChecker).CheckActionAvailable(context.Background(), record.Request, resource)
			}
			if readiness := available(build()); !readiness.Available {
				t.Fatalf("before: %+v", readiness)
			}
			ctx := gapCommittedDispatch(t, executor, record)
			protected := build()
			test.protect(&protected)
			if readiness := available(protected); readiness.Available || readiness.ReasonCode != test.reason || readiness.Reason == "" {
				t.Fatalf("offered: %+v", readiness)
			}
			result, err := executor.ExecuteAction(ctx, record)
			if err == nil || result != nil || len(dockerAgents.typedCalls)+len(dockerAgents.typedUpdateCalls)+len(guestAgents.calls) != 0 {
				t.Fatalf("sent, result %+v, error %v", result, err)
			}
		})
	}
}

// The Docker daemon's own answer outranks the agent's. An answer about another
// container, or from before the action, must not decide how this one went.
func TestGapDockerObservationOfAnotherContainerProvesNothing(t *testing.T) {
	now := time.Now().UTC()
	id := strings.Repeat("a", 64)
	facts := agentexec.DockerContainerLifecycleResultPayload{
		ActionID: "act_stop", ContainerID: id, MutationStarted: true, MutationCompleted: true, ReadbackRan: true, ExecutionPhase: agentexec.DockerContainerPhaseComplete,
		Before: agentexec.DockerContainerLifecycleSnapshot{ContainerID: id, State: "running", Running: true, ObservedAt: now.Add(-2 * time.Second)},
		After:  agentexec.DockerContainerLifecycleSnapshot{ContainerID: id, State: "exited", ObservedAt: now.Add(-time.Second)},
	}
	request := agentexec.DockerContainerLifecyclePayload{ActionID: "act_stop", Operation: agentexec.DockerContainerOperationStop, ContainerID: id}
	for name, test := range map[string]struct {
		container  string
		observedAt time.Time
		want       unified.ActionVerificationStatus
	}{
		"this container":         {id, now, unified.ActionVerificationContradicted},
		"another container":      {strings.Repeat("b", 64), now, unified.ActionVerificationConfirmed},
		"from before the action": {id, now.Add(-time.Minute), unified.ActionVerificationConfirmed},
		"from an hour ago":       {id, now.Add(-time.Hour), unified.ActionVerificationConfirmed},
	} {
		t.Run(name, func(t *testing.T) {
			observation := &dockerContainerPostconditionObservation{
				ObserverID: "docker-daemon:agent-1", TrustDomain: "docker-daemon:agent-1", Method: "typed_docker_daemon_observation", ReceivedAt: now,
				Snapshot: agentexec.DockerContainerObservationSnapshot{ContainerID: test.container, State: "running", Running: true, ObservedAt: test.observedAt},
			}
			result, err := dockerContainerExecutionResult("app-container:api", "agent-1", request, facts, observation, now)
			if err != nil {
				t.Fatal(err)
			}
			if got := result.ActionResultV2.Verification.Status; got != test.want {
				t.Fatalf("verification = %q, want %q", got, test.want)
			}
		})
	}
}
