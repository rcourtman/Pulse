package actionlifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionplanner"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Removing an image deletes data that Pulse cannot restore. Only a signed-in
// person may plan, approve, or run it.
func TestImageRemovalNeedsAPersonAtEveryStep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	resource := testResource(time.Now().UTC(), unified.ApprovalAdmin)
	resource.Capabilities[0].Name = unified.DockerImageRemoveCapability
	// Even a capability that wrongly allows automation stays with a person.
	resource.Capabilities[0].AutoAuthorization = unified.AutoAuthorizeElevated
	env := newServiceEnv(t, resource)
	request := restartRequest()
	request.CapabilityName = unified.DockerImageRemoveCapability

	for _, kind := range []unified.ActionActorKind{unified.ActionActorService, unified.ActionActorPolicy, unified.ActionActorAPIToken} {
		actor := testActionActor("pulse_assistant", "default")
		actor.Kind = kind
		if _, err := env.service.Plan(ctx, "default", request, actor); !errors.Is(err, actionplanner.ErrCapabilityNotFound) {
			t.Errorf("%s planned an image removal: %v", kind, err)
		}
	}
	catalog, err := env.service.CapabilityCatalog(ctx, "default", resource.ID)
	if err != nil || len(catalog.Runnable) != 0 || len(catalog.Refused) != 0 {
		t.Fatalf("Patrol was told about image removal: %+v err=%v", catalog, err)
	}

	plan, err := env.service.Plan(ctx, "default", request, testActionActor("operator", "default"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.ExecuteUnderPolicy(ctx, "default", plan.ActionID, "pulse_patrol_policy", func(_ context.Context, record unified.ActionAuditRecord, at time.Time) (unified.ActionPolicyAuthorizationLease, string, error) {
		return policyTestLease(record, at), "bounded policy", nil
	}); !errors.Is(err, ErrApprovalActorNotHuman) {
		t.Errorf("policy ran an image removal: %v", err)
	}

	token := testActionActor("script", "default")
	token.Kind = unified.ActionActorAPIToken
	decision := testActionDecision(t, env.service, "default", plan.ActionID, unified.ActionApprovalRecord{Actor: "operator", Outcome: unified.OutcomeApproved})
	byToken := decision
	byToken.Actor, byToken.Evidence.Actor, byToken.Evidence.Method = token, token, unified.MethodAPIToken
	if _, err := env.service.Decide(ctx, "default", plan.ActionID, byToken); !errors.Is(err, ErrApprovalActorNotHuman) {
		t.Errorf("a token approved an image removal: %v", err)
	}
	if _, err := env.service.Decide(ctx, "default", plan.ActionID, decision); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Execute(ctx, "default", plan.ActionID, token, "run"); !errors.Is(err, ErrApprovalActorNotHuman) {
		t.Errorf("a token ran an image removal: %v", err)
	}
	if env.executor.calls != 0 {
		t.Fatalf("executor calls = %d before a person ran it", env.executor.calls)
	}
	if _, err := env.service.Execute(ctx, "default", plan.ActionID, testActionActor("operator", "default"), "run"); err != nil {
		t.Fatal(err)
	}
	if env.executor.calls != 1 {
		t.Fatalf("executor calls = %d, want 1", env.executor.calls)
	}
}
