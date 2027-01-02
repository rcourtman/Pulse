package api

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A node that was cut off in the middle of a shutdown cannot say whether the
// guest went down. Calling that "failed" tells people that the guest still
// runs. A node that refused before it touched the guest did not fail either:
// nothing ran, and its reason says why.
func TestGapProxmoxGuestActionSeparatesUnknownFromNotRun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*agentexec.ProxmoxGuestLifecycleResultPayload)
		status unified.ActionExecutionStatus
		reason string
	}{
		{
			name: "interrupted after dispatch",
			change: func(r *agentexec.ProxmoxGuestLifecycleResultPayload) {
				r.ExecutionPhase = agentexec.ProxmoxGuestPhaseMutate
				r.Error = "mutation was interrupted after dispatch"
			},
			status: unified.ActionExecutionInconclusive, reason: "possible_partial_effect",
		},
		{
			name: "refused because the guest changed state",
			change: func(r *agentexec.ProxmoxGuestLifecycleResultPayload) {
				r.ExecutionPhase, r.MutationStarted = agentexec.ProxmoxGuestPhasePreflight, false
				r.ReasonCode, r.Error = agentexec.ActionRefusalTargetStateChanged, "guest state changed before dispatch"
			},
			status: unified.ActionExecutionNotRun, reason: agentexec.ActionRefusalTargetStateChanged,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
			h.SetStateProvider(resourceUnifiedSeedProvider{snapshot: models.StateSnapshot{LastUpdate: now}, resources: []unified.Resource{proxmoxGuestActionResource("vm:160", unified.ResourceTypeVM, "running", now)}})
			agents := &fakeProxmoxActionAgentCommander{mutateResult: func(r *agentexec.ProxmoxGuestLifecycleResultPayload) {
				r.MutationCompleted, r.ReadbackRan, r.After = false, false, agentexec.ProxmoxGuestLifecycleSnapshot{}
				tc.change(r)
			}}
			executor := newProxmoxGuestActionExecutor(h, agents, nil)
			record := proxmoxGuestActionRecord("act_vm", "vm:160", "shutdown")
			result, err := executor.ExecuteAction(gapCommittedDispatch(t, executor, record), record)
			if err != nil {
				t.Fatal(err)
			}
			truth := result.ActionResultV2
			if result.Success || truth.Execution.Status != tc.status || truth.Execution.ReasonCode != tc.reason {
				t.Fatalf("success %v, execution %+v", result.Success, truth.Execution)
			}
			if truth.Execution.Summary == "" || truth.Verification.Status == unified.ActionVerificationConfirmed {
				t.Fatalf("result = %+v", truth)
			}
		})
	}
}

type gapGuestObserver func() (proxmoxGuestPostconditionObservation, error)

func (o gapGuestObserver) ObserveProxmoxGuest(context.Context, string, string, string, int, proxmoxGuestKind) (proxmoxGuestPostconditionObservation, error) {
	return o()
}

// Pulse's own look at Proxmox outranks what the node's agent says. A look at
// another guest must therefore never count as proof for this one.
func TestGapProxmoxObservationOfAnotherGuestProvesNothing(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*proxmoxGuestLifecycleSnapshot){
		"another VMID":         func(s *proxmoxGuestLifecycleSnapshot) { s.VMID = 161 },
		"another node":         func(s *proxmoxGuestLifecycleSnapshot) { s.Node = "minipc" },
		"another installation": func(s *proxmoxGuestLifecycleSnapshot) { s.Instance = "work" },
		"a container":          func(s *proxmoxGuestLifecycleSnapshot) { s.Kind = proxmoxGuestCT },
		"the guest itself":     nil,
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now().UTC()
			h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
			h.SetStateProvider(resourceUnifiedSeedProvider{snapshot: models.StateSnapshot{LastUpdate: now}, resources: []unified.Resource{proxmoxGuestActionResource("vm:160", unified.ResourceTypeVM, "running", now)}})
			record := proxmoxGuestActionRecord("act_vm", "vm:160", "shutdown")
			agents := &fakeProxmoxActionAgentCommander{}
			ctx, cancel := context.WithCancel(gapCommittedDispatch(t, newProxmoxGuestActionExecutor(h, agents, nil), record))
			defer cancel()
			observer := gapGuestObserver(func() (proxmoxGuestPostconditionObservation, error) {
				if len(agents.calls) == 0 {
					return proxmoxGuestPostconditionObservation{}, context.DeadlineExceeded
				}
				observation := proxmoxGuestActionObservation(time.Now().UTC().Add(time.Second), "stopped", 0, "proxmox-control-plane:default:homelab")
				if change != nil {
					change(&observation.Snapshot)
				}
				// Ends the wait for a better look.
				cancel()
				return observation, nil
			})
			result, err := newProxmoxGuestActionExecutor(h, agents, observer).ExecuteAction(ctx, record)
			if err != nil {
				t.Fatal(err)
			}
			want := unified.ActionEvidenceAgentAttested
			if change == nil {
				want = unified.ActionEvidenceIndependent
			}
			if got := result.ActionResultV2.Verification.EvidenceClass; got != want {
				t.Fatalf("evidence class = %q, want %q", got, want)
			}
		})
	}
}
