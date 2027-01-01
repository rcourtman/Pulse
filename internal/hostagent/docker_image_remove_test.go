package hostagent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
)

type stubImageRemover struct {
	stubDockerUpdater
	removal agentexec.DockerImageRemoveOutcome
	err     error
}

func (s stubImageRemover) TypedImageRemovePreflight(context.Context, agentexec.DockerImageRemovePayload) error {
	return s.err
}

func (s stubImageRemover) TypedImageRemove(context.Context, agentexec.DockerImageRemovePayload) (agentexec.DockerImageRemoveOutcome, error) {
	return s.removal, s.err
}

func TestRunDockerImageRemoveReportsFactsTheServerAccepts(t *testing.T) {
	t.Parallel()
	payload := agentexec.DockerImageRemovePayload{RequestID: "request-1", ActionID: "action-1", Runtime: "docker", ImageID: "sha256:" + strings.Repeat("a", 64)}
	if err := agentexec.BindDockerImageRemovePayload(&payload); err != nil {
		t.Fatal(err)
	}
	refusal := agentexec.NewActionPreflightError(agentexec.ActionRefusalDockerImageInUse, errors.New("a container uses the image"))
	for name, test := range map[string]struct {
		updater    DockerContainerUpdater
		version    int
		reasonCode string
		removed    bool
	}{
		"removed":                  {updater: stubImageRemover{removal: agentexec.DockerImageRemoveOutcome{ReadbackRan: true, Removed: true}}, version: 1, removed: true},
		"unconfirmed":              {updater: stubImageRemover{removal: agentexec.DockerImageRemoveOutcome{Error: "no answer"}}, version: 1},
		"refused":                  {updater: stubImageRemover{err: refusal}, version: 1, reasonCode: agentexec.ActionRefusalDockerImageInUse},
		"module without removal":   {updater: stubDockerUpdater{}, reasonCode: agentexec.ActionRefusalCapabilityUnavailable},
		"agent without the module": {reasonCode: agentexec.ActionRefusalCapabilityUnavailable},
	} {
		client := newUpdateTestClient(test.updater)
		if got := client.dockerImageRemovalVersion(); got != test.version {
			t.Errorf("%s: offered version = %d, want %d", name, got, test.version)
		}
		result := client.runDockerImageRemove(context.Background(), payload)
		if err := agentexec.ValidateDockerImageRemoveResultForRequest(payload, result); err != nil {
			t.Errorf("%s: %v (%+v)", name, err, result)
		}
		if result.Removed != test.removed || result.ReasonCode != test.reasonCode || result.MutationStarted != (test.reasonCode == "") {
			t.Errorf("%s: result = %+v", name, result)
		}
		if feasible, reason := client.preflightDockerImageRemove(context.Background(), payload); feasible != (test.reasonCode == "") || reason != test.reasonCode {
			t.Errorf("%s: preflight = %v %q", name, feasible, reason)
		}
	}
	if !allowedActionRunnerMessage(msgTypeDockerImageRemove) {
		t.Error("an action runner drops the request")
	}
}
