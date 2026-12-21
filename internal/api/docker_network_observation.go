package api

import (
	"context"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
)

// Dispatch and receipt recovery must request the same independent evidence.
// The daemon gets only the provider ID, never the executor's list of clients.
func (e dockerContainerActionExecutor) observeUpdate(ctx context.Context, actionID, agentID, runtime string, result agentexec.DockerContainerUpdateResultPayload) *dockerContainerPostconditionObservation {
	if e.observer == nil {
		return nil
	}
	var observation dockerContainerPostconditionObservation
	var err error
	switch {
	case result.MutationCompleted && result.NewContainerID != "":
		observation, err = e.observer.ObserveDockerContainer(ctx, actionID, agentID, runtime, result.NewContainerID)
	case !result.MutationCompleted && result.RollbackAttempted && result.ContainerID != "":
		if result.OperationVersion == agentexec.DockerNetworkUpdateOperationVersion {
			observer, ok := e.observer.(interface {
				ObserveDockerNetwork(context.Context, string, string, string) (dockerContainerPostconditionObservation, error)
			})
			if !ok || !result.RolledBack {
				return nil
			}
			observation, err = observer.ObserveDockerNetwork(ctx, actionID, agentID, result.ContainerID)
		} else {
			observation, err = e.observer.ObserveDockerContainer(ctx, actionID, agentID, runtime, result.ContainerID)
		}
	default:
		return nil
	}
	if err != nil {
		return nil
	}
	return &observation
}

// Original IDs bind immutable create settings. Start times (and thus the
// configuration fingerprints) change during recovery. Compare mutable
// restart policies and the observed topology explicitly.
func restoredNetworkMatches(result agentexec.DockerContainerUpdateResultPayload, s agentexec.DockerContainerObservationSnapshot) bool {
	if result.Network == nil || !result.Network.Valid(result.ContainerID) || !result.RolledBack ||
		s.ContainerID != result.ContainerID || !s.Running || s.State != "running" || s.Health != agentexec.DockerContainerHealthHealthy ||
		!s.Network.ValidObservation(result.ContainerID) || len(s.Network.Members) != len(result.Network.Group.Members) {
		return false
	}
	for i, actual := range s.Network.Members {
		want := result.Network.Group.Members[i]
		if actual.ID != want.ID || actual.Name != want.Name || actual.ImageID != want.ImageID || actual.Image != want.Image ||
			actual.Running != want.Running || actual.StartupRuntime != want.StartupRuntime || actual.RestartPolicy != want.RestartPolicy {
			return false
		}
	}
	return true
}
