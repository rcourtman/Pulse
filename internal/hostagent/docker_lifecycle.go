package hostagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
)

var dockerContextNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

const (
	dockerLifecycleHealthPollInterval = 2 * time.Second
	// dockerLifecycleStableInterval is how long a container without a health
	// check must stay up before a start or restart counts as done. Docker
	// acknowledges both before a broken container has had time to crash.
	dockerLifecycleStableInterval = 15 * time.Second
)

type dockerLifecycleManager interface {
	Apply(context.Context, agentexec.DockerContainerLifecyclePayload) agentexec.DockerContainerLifecycleResultPayload
	Preflight(context.Context, agentexec.DockerContainerLifecyclePayload) (bool, string)
}

// DockerNetworkObserver is optional. A single-container or CLI-only
// observer cannot attest to an entire network namespace.
type DockerNetworkObserver interface {
	InspectDockerNetwork(context.Context, string) (agentexec.DockerContainerObservationSnapshot, error)
}

func (m *localDockerLifecycleManager) InspectDockerNetwork(ctx context.Context, id string) (agentexec.DockerContainerObservationSnapshot, error) {
	if observer, ok := m.operator.(DockerNetworkObserver); ok {
		return observer.InspectDockerNetwork(ctx, id)
	}
	return agentexec.DockerContainerObservationSnapshot{}, errors.New("network observation unavailable")
}

func (m *localDockerLifecycleManager) Observe(ctx context.Context, runtime, containerID string) (agentexec.DockerContainerObservationSnapshot, error) {
	snapshot, err := m.inspect(ctx, runtime, containerID)
	if err != nil {
		return agentexec.DockerContainerObservationSnapshot{}, err
	}
	return agentexec.DockerContainerObservationSnapshot{
		ContainerID: snapshot.ContainerID, State: snapshot.State, Running: snapshot.Running, Health: snapshot.Health,
		StartedAt: snapshot.StartedAt, RestartCount: snapshot.RestartCount, ObservedAt: snapshot.ObservedAt,
	}, nil
}

// DockerContainerLifecycleOperator is the narrow bridge from the host command
// channel to the unified agent's connected Docker / Podman module. It keeps
// lifecycle execution on the daemon API and avoids requiring a second runtime
// client executable inside the agent image.
type DockerContainerLifecycleOperator interface {
	InspectDockerContainerLifecycle(context.Context, string, string) (agentexec.DockerContainerLifecycleSnapshot, error)
	MutateDockerContainerLifecycle(context.Context, string, string, string) error
}

type dockerLifecycleCommandRunner func(context.Context, string, ...string) ([]byte, error)

type localDockerLifecycleManager struct {
	run                dockerLifecycleCommandRunner
	operator           DockerContainerLifecycleOperator
	now                func() time.Time
	healthPollInterval time.Duration
	stableInterval     time.Duration
}

func newLocalDockerLifecycleManager(operators ...DockerContainerLifecycleOperator) *localDockerLifecycleManager {
	manager := &localDockerLifecycleManager{
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
		now: time.Now,
	}
	if len(operators) > 0 {
		manager.operator = operators[0]
	}
	return manager
}

func (m *localDockerLifecycleManager) Apply(ctx context.Context, req agentexec.DockerContainerLifecyclePayload) (result agentexec.DockerContainerLifecycleResultPayload) {
	started := m.currentTime()
	result = agentexec.DockerContainerLifecycleResultPayload{
		RequestID: req.RequestID, ActionID: req.ActionID, Operation: req.Operation,
		OperationVersion: req.OperationVersion, RequestDigest: req.RequestDigest, ContainerID: req.ContainerID,
		ExecutionPhase: agentexec.DockerContainerPhasePreflight,
	}
	defer func() { result.Duration = time.Since(started).Milliseconds() }()
	if err := agentexec.ValidateDockerContainerLifecyclePayload(&req); err != nil {
		result.ReasonCode = agentexec.ActionRefusalContractInvalid
		result.Error = "typed container lifecycle preflight refused"
		return result
	}
	before, err := m.inspect(ctx, req.Runtime, req.ContainerID)
	result.Before = before
	if err != nil {
		result.ReasonCode = agentexec.ActionRefusalTargetInspectionUnavailable
		result.Error = "container preflight inspect unavailable"
		return result
	}
	if !dockerLifecycleBeforeMatches(req, before) {
		result.ReasonCode = agentexec.ActionRefusalTargetStateChanged
		result.Error = "container preflight state no longer matches the request"
		return result
	}

	result.ExecutionPhase = agentexec.DockerContainerPhaseMutate
	result.MutationStarted = true
	verb := strings.TrimSuffix(req.Operation, "_container")
	mutationErr := m.mutate(ctx, req.Runtime, verb, req.ContainerID)
	if mutationErr != nil {
		// A lost acknowledgement does not prove that the daemon did nothing.
		// Reconcile using reads under the original deadline, without retrying
		// the mutation or claiming its execution was acknowledged.
		result.Error = dockerLifecycleMutationError(mutationErr)
		if ctx.Err() != nil {
			return result
		}
	} else {
		result.MutationCompleted = true
	}
	result.ExecutionPhase = agentexec.DockerContainerPhaseVerify
	after, err := m.inspect(ctx, req.Runtime, req.ContainerID)
	result.After = after
	if err != nil {
		if mutationErr == nil {
			result.Error = "container postcondition inspect unavailable"
		}
		return result
	}
	result.ReadbackRan = true
	if dockerLifecycleNeedsStabilityWatch(req, after) && dockerLifecyclePostcondition(req, before, after) {
		after, err = m.watchDockerLifecycleStability(ctx, req, before, after)
		result.After = after
		if err != nil {
			if mutationErr == nil {
				result.Error = err.Error()
			}
			return result
		}
	}
	if dockerLifecyclePostcondition(req, before, after) {
		if result.MutationCompleted {
			result.ExecutionPhase = agentexec.DockerContainerPhaseComplete
		}
		return result
	}
	if dockerLifecycleHealthPending(req, before, after) {
		verifyCtx, cancel := context.WithTimeout(ctx, time.Duration(req.Timeout)*time.Second)
		defer cancel()
		for dockerLifecycleHealthPending(req, before, after) {
			if err := m.waitForDockerLifecycleHealth(verifyCtx); err != nil {
				break
			}
			after, err = m.inspect(verifyCtx, req.Runtime, req.ContainerID)
			if err != nil {
				if mutationErr == nil {
					result.Error = "container postcondition inspect unavailable"
				}
				return result
			}
			result.After = after
			if dockerLifecyclePostcondition(req, before, after) {
				if result.MutationCompleted {
					result.ExecutionPhase = agentexec.DockerContainerPhaseComplete
				}
				return result
			}
		}
	}
	if mutationErr == nil {
		result.Error = "container postcondition did not reach the requested state"
	}
	return result
}

func dockerLifecycleMutationError(err error) string {
	var timeout net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "container lifecycle mutation acknowledgement timed out"
	case errors.Is(err, context.Canceled):
		return "container lifecycle mutation acknowledgement canceled"
	default:
		return "container lifecycle mutation acknowledgement unavailable"
	}
}

func (m *localDockerLifecycleManager) Preflight(ctx context.Context, req agentexec.DockerContainerLifecyclePayload) (bool, string) {
	if err := agentexec.ValidateDockerContainerLifecyclePayload(&req); err != nil {
		return false, agentexec.ActionRefusalContractInvalid
	}
	before, err := m.inspect(ctx, req.Runtime, req.ContainerID)
	if err != nil {
		return false, agentexec.ActionRefusalTargetInspectionUnavailable
	}
	if !dockerLifecycleBeforeMatches(req, before) {
		return false, agentexec.ActionRefusalTargetStateChanged
	}
	return true, ""
}

func (m *localDockerLifecycleManager) command(ctx context.Context, runtime string, args ...string) ([]byte, error) {
	if m == nil || m.run == nil {
		return nil, fmt.Errorf("container runtime command runner unavailable")
	}
	if runtime != "docker" && runtime != "podman" {
		return nil, fmt.Errorf("unsupported container runtime")
	}
	if runtime == "docker" {
		if dockerContext := strings.TrimSpace(os.Getenv("DOCKER_CONTEXT")); dockerContext != "" {
			if !dockerContextNamePattern.MatchString(dockerContext) {
				return nil, fmt.Errorf("invalid Docker context name")
			}
			args = append([]string{"--context", dockerContext}, args...)
		}
	}
	return m.run(ctx, runtime, args...)
}

func (m *localDockerLifecycleManager) mutate(ctx context.Context, runtime, operation, containerID string) error {
	if m != nil && m.operator != nil {
		return m.operator.MutateDockerContainerLifecycle(ctx, runtime, operation, containerID)
	}
	_, err := m.command(ctx, runtime, operation, containerID)
	return err
}

func (m *localDockerLifecycleManager) inspect(ctx context.Context, runtime, containerID string) (agentexec.DockerContainerLifecycleSnapshot, error) {
	if m != nil && m.operator != nil {
		return m.operator.InspectDockerContainerLifecycle(ctx, runtime, containerID)
	}
	const format = `{{json .State}}`
	raw, err := m.command(ctx, runtime, "inspect", "--format", format, containerID)
	if err != nil {
		return agentexec.DockerContainerLifecycleSnapshot{}, err
	}
	var state struct {
		Status       string `json:"Status"`
		Running      bool   `json:"Running"`
		StartedAt    string `json:"StartedAt"`
		RestartCount int    `json:"RestartCount"`
		Health       *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &state); err != nil {
		return agentexec.DockerContainerLifecycleSnapshot{}, fmt.Errorf("decode container state: %w", err)
	}
	startedAt := time.Time{}
	if value := strings.TrimSpace(state.StartedAt); value != "" && !strings.HasPrefix(value, "0001-") {
		startedAt, err = time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return agentexec.DockerContainerLifecycleSnapshot{}, fmt.Errorf("decode container start time: %w", err)
		}
	}
	// Docker exposes RestartCount at the inspect root. Query it separately to
	// keep the state envelope bounded and avoid persisting labels or config.
	restartRaw, restartErr := m.command(ctx, runtime, "inspect", "--format", `{{.RestartCount}}`, containerID)
	if restartErr == nil {
		if count, parseErr := strconv.Atoi(strings.TrimSpace(string(restartRaw))); parseErr == nil && count >= 0 {
			state.RestartCount = count
		}
	}
	health := agentexec.DockerContainerHealthNone
	if state.Health != nil {
		health = strings.ToLower(strings.TrimSpace(state.Health.Status))
		if !agentexec.IsDockerContainerHealth(health) {
			return agentexec.DockerContainerLifecycleSnapshot{}, fmt.Errorf("container inspect returned unsupported health status")
		}
	}
	return agentexec.DockerContainerLifecycleSnapshot{
		ContainerID: strings.ToLower(containerID), State: strings.ToLower(strings.TrimSpace(state.Status)), Running: state.Running,
		Health: health, StartedAt: startedAt.UTC(), RestartCount: state.RestartCount, ObservedAt: m.currentTime(),
	}, nil
}

func (m *localDockerLifecycleManager) currentTime() time.Time {
	if m != nil && m.now != nil {
		return m.now().UTC()
	}
	return time.Now().UTC()
}

func dockerLifecycleBeforeMatches(req agentexec.DockerContainerLifecyclePayload, before agentexec.DockerContainerLifecycleSnapshot) bool {
	if req.Operation == agentexec.DockerContainerOperationStart {
		// Even an exact match for a stale or malformed plan must never
		// compete with Docker's own restart or claim its recovery.
		if before.StartBlocked || before.Running {
			return false
		}
		switch strings.ToLower(before.State) {
		case "created", "exited", "dead", "stopped":
		default:
			return false
		}
	}
	if !strings.EqualFold(req.ContainerID, before.ContainerID) {
		return false
	}
	// A container in a restart loop has a new state and start time every few
	// seconds. Neither changes what stopping this exact container means, so
	// they must not refuse the one action that ends the loop.
	if req.Operation == agentexec.DockerContainerOperationStop &&
		dockerLifecycleStoppableState(req.ExpectedState) && dockerLifecycleStoppableState(before.State) {
		return true
	}
	if !strings.EqualFold(req.ExpectedState, before.State) {
		return false
	}
	if !req.ExpectedStartedAt.IsZero() && !req.ExpectedStartedAt.Equal(before.StartedAt) {
		return false
	}
	return true
}

func dockerLifecycleStoppableState(state string) bool {
	state = strings.ToLower(strings.TrimSpace(state))
	return state == "running" || state == "restarting"
}

func dockerLifecyclePostcondition(req agentexec.DockerContainerLifecyclePayload, before, after agentexec.DockerContainerLifecycleSnapshot) bool {
	if !strings.EqualFold(req.ContainerID, after.ContainerID) {
		return false
	}
	switch req.Operation {
	case agentexec.DockerContainerOperationStart:
		return after.Running && after.State == "running" && agentexec.DockerContainerHealthAllowsVerifiedRunningState(after.Health)
	case agentexec.DockerContainerOperationStop:
		return !after.Running && after.State == "exited"
	case agentexec.DockerContainerOperationRestart:
		return after.Running && after.State == "running" && !after.StartedAt.IsZero() && after.StartedAt.After(before.StartedAt) && agentexec.DockerContainerHealthAllowsVerifiedRunningState(after.Health)
	default:
		return false
	}
}

func dockerLifecycleHealthPending(req agentexec.DockerContainerLifecyclePayload, before, after agentexec.DockerContainerLifecycleSnapshot) bool {
	health := strings.ToLower(strings.TrimSpace(after.Health))
	if health != agentexec.DockerContainerHealthStarting && health != agentexec.DockerContainerHealthUnhealthy {
		return false
	}
	switch req.Operation {
	case agentexec.DockerContainerOperationStart:
		return after.Running && after.State == "running"
	case agentexec.DockerContainerOperationRestart:
		return after.Running && after.State == "running" && !after.StartedAt.IsZero() && after.StartedAt.After(before.StartedAt)
	default:
		return false
	}
}

// dockerLifecycleNeedsStabilityWatch reports whether "running" is all Docker can
// say about a started container. A passing health check already says more.
func dockerLifecycleNeedsStabilityWatch(req agentexec.DockerContainerLifecyclePayload, after agentexec.DockerContainerLifecycleSnapshot) bool {
	return req.Operation != agentexec.DockerContainerOperationStop &&
		strings.EqualFold(strings.TrimSpace(after.Health), agentexec.DockerContainerHealthNone)
}

// watchDockerLifecycleStability follows a started container until it stays up
// for a whole interval, stops, or restarts a second time. One restart is
// allowed: an image may restart itself once to finish an upgrade. It returns
// the latest state and an error when the container did not settle.
func (m *localDockerLifecycleManager) watchDockerLifecycleStability(ctx context.Context, req agentexec.DockerContainerLifecyclePayload, before, after agentexec.DockerContainerLifecycleSnapshot) (agentexec.DockerContainerLifecycleSnapshot, error) {
	interval := dockerLifecycleStableInterval
	if m != nil && m.stableInterval > 0 {
		interval = m.stableInterval
	}
	for restarts := 0; ; restarts++ {
		if err := waitDockerLifecycleInterval(ctx, interval); err != nil {
			return after, errors.New("container postcondition did not reach the requested state")
		}
		next, err := m.inspect(ctx, req.Runtime, req.ContainerID)
		if err != nil {
			return after, errors.New("container postcondition inspect unavailable")
		}
		previous := after
		after = next
		if !dockerLifecyclePostcondition(req, before, after) {
			return after, errors.New("container did not stay up")
		}
		if after.StartedAt.Equal(previous.StartedAt) {
			return after, nil
		}
		if restarts > 0 {
			return after, errors.New(agentexec.DockerContainerKeepsRestartingError)
		}
	}
}

func (m *localDockerLifecycleManager) waitForDockerLifecycleHealth(ctx context.Context) error {
	interval := dockerLifecycleHealthPollInterval
	if m != nil && m.healthPollInterval > 0 {
		interval = m.healthPollInterval
	}
	return waitDockerLifecycleInterval(ctx, interval)
}

func waitDockerLifecycleInterval(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
