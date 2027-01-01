package hostagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

// DockerContainerUpdater bridges the typed container update operation to the
// Docker / Podman module's update implementation when the unified agent runs
// both modules. Implementations own pull, backup, recreate, verification, and
// rollback; the error return is reserved for infrastructural refusals (module
// missing, runtime mismatch, preflight drift) as opposed to update failures,
// which arrive inside the outcome.
type DockerContainerUpdater interface {
	TypedContainerUpdatePreflight(ctx context.Context, runtime, containerID, expectedImageDigest string) error
	TypedContainerUpdate(ctx context.Context, runtime, containerID, expectedImageDigest string, progress func(string)) (agentexec.DockerContainerUpdateOutcome, error)
}

type NetworkGroupUpdater interface {
	TypedNetworkUpdatePreflight(context.Context, agentexec.DockerContainerUpdatePayload) error
	TypedNetworkUpdate(context.Context, agentexec.DockerContainerUpdatePayload, string) (agentexec.DockerContainerUpdateOutcome, error)
}

// One development agent may have multiple server sessions on the same engine.
// Group operations exclude both normal updates and lifecycle commands.
var networkUpdateLock sync.RWMutex

func (c *CommandClient) reserveDockerMutation(group bool) func() {
	if !featurerelease.DockerNetworkUpdate() {
		return func() {}
	}
	var release func()
	if group {
		if !networkUpdateLock.TryLock() {
			return nil
		}
		release = networkUpdateLock.Unlock
	} else {
		if !networkUpdateLock.TryRLock() {
			return nil
		}
		release = networkUpdateLock.RUnlock
	}
	if c.stateDir != "" {
		if _, err := os.Lstat(filepath.Join(c.stateDir, docker.NetworkJournal)); !os.IsNotExist(err) {
			release()
			return nil
		}
	}
	return release
}

type ComposeServiceUpdater interface {
	TypedComposeUpdatePreflight(context.Context, agentexec.DockerContainerUpdatePayload) error
	TypedComposeUpdate(context.Context, agentexec.DockerContainerUpdatePayload) (agentexec.DockerContainerUpdateOutcome, error)
}

func (c *CommandClient) handleDockerContainerUpdate(ctx context.Context, conn *websocket.Conn, payload agentexec.DockerContainerUpdatePayload) {
	identity := agentexec.DockerContainerUpdateOperationIdentity(c.agentID, payload)
	record, admitted, err := c.admitOperation(identity)
	if err != nil {
		c.logger.Warn().Err(err).Str("request_id", payload.RequestID).Msg("Docker update durable admission refused")
		return
	}
	if !admitted {
		if record.State == operationreceipt.StateTerminal {
			c.replayDockerContainerUpdate(conn, record)
		}
		return
	}
	if _, err := c.operationReceipts.MarkStarted(identity); err != nil {
		c.logger.Warn().Err(err).Str("request_id", payload.RequestID).Msg("Docker update durable start refused")
		return
	}
	timeout := time.Duration(payload.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	operationCtx, cancel := context.WithTimeout(ctx, timeout)
	state, _ := c.registerActiveCommand(conn, payload.RequestID, cancel)
	defer c.finishCancellableRequest(conn, payload.RequestID, state)
	defer cancel()

	result := c.runDockerContainerUpdate(operationCtx, payload, c.actionStepReporter(operationCtx, conn, payload.RequestID))
	encoded, err := json.Marshal(result)
	if err != nil {
		return
	}
	if _, err := c.operationReceipts.Complete(identity, operationreceipt.TerminalEnvelope{Kind: agentexec.DockerContainerUpdateReceiptKind, Version: agentexec.DockerContainerUpdateReceiptVersion, Payload: encoded}); err != nil {
		c.logger.Error().Err(err).Str("request_id", payload.RequestID).Msg("Failed to persist docker update terminal receipt")
		return
	}
	c.sendDockerContainerUpdateResult(conn, result)
}

func (c *CommandClient) runDockerContainerUpdate(ctx context.Context, payload agentexec.DockerContainerUpdatePayload, reportStep func(string)) agentexec.DockerContainerUpdateResultPayload {
	started := time.Now()
	result := agentexec.DockerContainerUpdateResultPayload{
		RequestID: payload.RequestID, ActionID: payload.ActionID, Operation: payload.Operation,
		OperationVersion: payload.OperationVersion, RequestDigest: payload.RequestDigest, ContainerID: payload.ContainerID,
		ExecutionPhase: agentexec.DockerContainerPhasePreflight,
	}
	defer func() { result.Duration = time.Since(started).Milliseconds() }()

	if err := agentexec.ValidateDockerContainerUpdatePayload(&payload); err != nil {
		c.logger.Warn().Err(err).Str("request_id", payload.RequestID).Msg("Docker update preflight refused: invalid payload")
		result.ReasonCode = agentexec.ActionRefusalContractInvalid
		result.Error = "typed container update preflight refused"
		return result
	}
	if ctx.Err() != nil {
		result.Error = "container update canceled before mutation dispatch"
		return result
	}
	if c.dockerUpdater == nil {
		c.logger.Warn().Str("request_id", payload.RequestID).Msg("Docker update refused: no docker module bridge wired")
		result.ReasonCode = agentexec.ActionRefusalCapabilityUnavailable
		result.Error = "docker module is not available on this agent"
		return result
	}
	progress := func(step string) {
		c.logger.Info().Str("request_id", payload.RequestID).Str("container_id", payload.ContainerID).Msg(strings.TrimSpace(step))
		reportStep(step)
	}
	var outcome agentexec.DockerContainerUpdateOutcome
	var err error
	release := c.reserveDockerMutation(payload.Network != nil)
	if release == nil {
		result.ReasonCode = agentexec.ActionRefusalTargetPreconditionFailed
		result.Error = "Docker maintenance is active or interrupted. Check docker-network-update.json in the agent state directory before continuing."
		return result
	}
	defer release()
	if payload.Network != nil {
		updater, ok := c.dockerUpdater.(NetworkGroupUpdater)
		if !ok {
			result.ReasonCode = agentexec.ActionRefusalCapabilityUnavailable
			result.Error = "network update support unavailable"
			return result
		}
		outcome, err = updater.TypedNetworkUpdate(ctx, payload, c.stateDir)
	} else if payload.Compose != nil {
		updater, ok := c.dockerUpdater.(ComposeServiceUpdater)
		if !ok {
			result.ReasonCode = agentexec.ActionRefusalCapabilityUnavailable
			result.Error = "agent does not support registered Compose sources"
			return result
		}
		outcome, err = updater.TypedComposeUpdate(ctx, payload)
	} else {
		outcome, err = c.dockerUpdater.TypedContainerUpdate(ctx, payload.Runtime, payload.ContainerID, payload.ExpectedImageDigest, progress)
	}
	if err != nil {
		c.logger.Warn().Err(err).Str("request_id", payload.RequestID).Str("container_id", payload.ContainerID).Msg("Docker update refused before mutation")
		result.ReasonCode = agentexec.ActionPreflightReasonCode(err, agentexec.ActionRefusalTargetPreconditionFailed)
		result.Error = boundDockerUpdateError(err.Error())
		return result
	}

	if outcome.Success || outcome.RolledBack {
		result.Network = payload.Network
	}
	result.NetworkResults = outcome.NetworkResults
	result.ContainerName = outcome.ContainerName
	result.OldImageDigest = outcome.OldImageDigest
	result.NewImageDigest = outcome.NewImageDigest
	result.BackupCreated = outcome.BackupCreated
	result.BackupContainer = outcome.BackupContainer
	result.RollbackAttempted = outcome.RollbackAttempted
	result.RolledBack = outcome.RolledBack
	// The backup rename is the first mutating step the outcome can attest to;
	// failures before it (inspect, pull, stop) leave the tree unmutated.
	result.SourceStage = outcome.SourceStage
	result.ProposalBranch = outcome.ProposalBranch
	result.ProposalCommit = outcome.ProposalCommit
	result.MutationStarted = outcome.SourceMutationStarted || outcome.BackupCreated || outcome.RollbackAttempted || outcome.Success
	if result.MutationStarted {
		result.ExecutionPhase = agentexec.DockerContainerPhaseMutate
	}
	result.NewContainerID = strings.ToLower(strings.TrimSpace(outcome.NewContainerID))
	if !outcome.Success || (result.NewContainerID == "" && result.SourceStage != "git_proposed") {
		result.Error = boundDockerUpdateError(outcome.Error)
		if result.Error == "" {
			result.Error = "container update did not complete"
		}
		// A failure before any change names its step so the server can tell a
		// failed pull from an uncoded refusal; once mutation started the
		// result contract carries no refusal code.
		if !result.MutationStarted && agentexec.IsActionRefusalReasonCode(outcome.ReasonCode) {
			result.ReasonCode = strings.TrimSpace(outcome.ReasonCode)
		}
		return result
	}

	result.MutationCompleted = true
	result.ExecutionPhase = agentexec.DockerContainerPhaseVerify

	// The module verified the replacement (start + stability window) before
	// declaring success; read the replacement state back through the same
	// inspector the lifecycle path uses so the server gets an observation.
	if inspector, ok := c.dockerLifecycle.(*localDockerLifecycleManager); ok && inspector != nil && result.NewContainerID != "" {
		if after, inspectErr := inspector.inspect(ctx, payload.Runtime, result.NewContainerID); inspectErr == nil {
			result.After = after
			result.ReadbackRan = true
		}
	}
	result.ExecutionPhase = agentexec.DockerContainerPhaseComplete
	return result
}

// actionStepReporter tells the server which step an update has reached. The
// container may be stopped at that moment, so the update never waits for the
// connection: steps are sent from their own goroutine and a newer step
// replaces one that has not gone out yet.
func (c *CommandClient) actionStepReporter(ctx context.Context, conn *websocket.Conn, requestID string) func(string) {
	steps := make(chan string, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case step := <-steps:
				encoded, err := json.Marshal(agentexec.ActionProgressPayload{Step: step})
				if err != nil {
					continue
				}
				c.connMu.Lock()
				err = conn.WriteJSON(wsMessage{Type: msgTypeActionProgress, ID: requestID, Timestamp: time.Now(), Payload: encoded})
				c.connMu.Unlock()
				if err != nil {
					c.logger.Debug().Err(err).Str("request_id", requestID).Msg("Could not report the update step")
				}
			}
		}
	}()
	return func(step string) {
		select {
		case <-steps:
		default:
		}
		select {
		case steps <- step:
		default:
		}
	}
}

func boundDockerUpdateError(message string) string {
	// JSON writes each byte that is not text as three, and a result whose error
	// is then over the limit is refused. Replace those before the cut, and never
	// cut inside a character.
	message = strings.ToValidUTF8(strings.TrimSpace(message), "\uFFFD")
	if len(message) > 1024 {
		message = strings.ToValidUTF8(message[:1024], "")
	}
	return message
}

func (c *CommandClient) sendDockerContainerUpdateResult(conn *websocket.Conn, result agentexec.DockerContainerUpdateResultPayload) {
	encoded, err := json.Marshal(result)
	if err != nil {
		return
	}
	msg := wsMessage{Type: msgTypeDockerContainerUpdateResult, ID: result.RequestID, Timestamp: time.Now(), Payload: encoded}
	c.connMu.Lock()
	err = conn.WriteJSON(msg)
	c.connMu.Unlock()
	if err != nil {
		c.logger.Error().Err(err).Str("request_id", result.RequestID).Msg("Failed to send docker update result")
	}
}

func (c *CommandClient) replayDockerContainerUpdate(conn *websocket.Conn, record operationreceipt.Record) {
	var result agentexec.DockerContainerUpdateResultPayload
	if err := json.Unmarshal(record.Result, &result); err == nil {
		c.sendDockerContainerUpdateResult(conn, result)
	}
}
