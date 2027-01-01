package hostagent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
)

// DockerImageRemover removes one unused image through the connected Docker
// module. An error means that nothing was deleted.
type DockerImageRemover interface {
	TypedImageRemovePreflight(context.Context, agentexec.DockerImageRemovePayload) error
	TypedImageRemove(context.Context, agentexec.DockerImageRemovePayload) (agentexec.DockerImageRemoveOutcome, error)
}

func (c *CommandClient) dockerImageRemovalVersion() int {
	if _, ok := c.dockerUpdater.(DockerImageRemover); !ok {
		return 0
	}
	return agentexec.DockerImageRemovalProtocolVersion
}

func (c *CommandClient) preflightDockerImageRemove(ctx context.Context, payload agentexec.DockerImageRemovePayload) (bool, string) {
	remover, ok := c.dockerUpdater.(DockerImageRemover)
	if !ok {
		return false, agentexec.ActionRefusalCapabilityUnavailable
	}
	release := c.reserveDockerMutation(false)
	if release == nil {
		return false, agentexec.ActionRefusalDockerUpdateRunning
	}
	defer release()
	if err := remover.TypedImageRemovePreflight(ctx, payload); err != nil {
		return false, agentexec.ActionPreflightReasonCode(err, agentexec.ActionRefusalTargetPreconditionFailed)
	}
	return true, ""
}

func (c *CommandClient) handleDockerImageRemove(ctx context.Context, conn *websocket.Conn, payload agentexec.DockerImageRemovePayload) {
	identity := agentexec.DockerImageRemoveOperationIdentity(c.agentID, payload)
	record, admitted, err := c.admitOperation(identity)
	if err != nil {
		c.logger.Warn().Err(err).Str("request_id", payload.RequestID).Msg("Docker image removal durable admission refused")
		return
	}
	if !admitted {
		if record.State == operationreceipt.StateTerminal {
			var result agentexec.DockerImageRemoveResultPayload
			if err := json.Unmarshal(record.Result, &result); err == nil {
				c.sendDockerImageRemoveResult(conn, result)
			}
		}
		return
	}
	if _, err := c.operationReceipts.MarkStarted(identity); err != nil {
		c.logger.Warn().Err(err).Str("request_id", payload.RequestID).Msg("Docker image removal durable start refused")
		return
	}
	operationCtx, cancel := context.WithTimeout(ctx, time.Duration(payload.Timeout)*time.Second)
	state, _ := c.registerActiveCommand(conn, payload.RequestID, cancel)
	defer c.finishCancellableRequest(conn, payload.RequestID, state)
	defer cancel()

	result := c.runDockerImageRemove(operationCtx, payload)
	encoded, err := json.Marshal(result)
	if err != nil {
		return
	}
	if _, err := c.operationReceipts.Complete(identity, operationreceipt.TerminalEnvelope{Kind: agentexec.DockerImageRemoveReceiptKind, Version: agentexec.DockerImageRemoveReceiptVersion, Payload: encoded}); err != nil {
		c.logger.Error().Err(err).Str("request_id", payload.RequestID).Msg("Failed to persist docker image removal terminal receipt")
		return
	}
	c.sendDockerImageRemoveResult(conn, result)
}

func (c *CommandClient) runDockerImageRemove(ctx context.Context, payload agentexec.DockerImageRemovePayload) agentexec.DockerImageRemoveResultPayload {
	started := time.Now()
	result := agentexec.DockerImageRemoveResultPayload{
		RequestID: payload.RequestID, ActionID: payload.ActionID, Operation: payload.Operation,
		OperationVersion: payload.OperationVersion, RequestDigest: payload.RequestDigest, ImageID: payload.ImageID,
	}
	refuse := func(reasonCode string) agentexec.DockerImageRemoveResultPayload {
		result.ReasonCode = reasonCode
		result.Duration = time.Since(started).Milliseconds()
		return result
	}
	remover, ok := c.dockerUpdater.(DockerImageRemover)
	if !ok {
		return refuse(agentexec.ActionRefusalCapabilityUnavailable)
	}
	release := c.reserveDockerMutation(false)
	if release == nil {
		return refuse(agentexec.ActionRefusalDockerUpdateRunning)
	}
	defer release()
	outcome, err := remover.TypedImageRemove(ctx, payload)
	if err != nil {
		c.logger.Warn().Err(err).Str("request_id", payload.RequestID).Str("image_id", payload.ImageID).Msg("Docker image was not removed")
		return refuse(agentexec.ActionPreflightReasonCode(err, agentexec.ActionRefusalTargetPreconditionFailed))
	}
	result.MutationStarted = true
	result.ReadbackRan = outcome.ReadbackRan
	result.Removed = outcome.Removed
	result.Error = outcome.Error
	result.Duration = time.Since(started).Milliseconds()
	if outcome.Removed {
		c.logger.Info().Str("request_id", payload.RequestID).Str("image_id", payload.ImageID).Msg("Docker image removed")
	}
	return result
}

func (c *CommandClient) sendDockerImageRemoveResult(conn *websocket.Conn, result agentexec.DockerImageRemoveResultPayload) {
	encoded, err := json.Marshal(result)
	if err != nil {
		return
	}
	msg := wsMessage{Type: msgTypeDockerImageRemoveResult, ID: result.RequestID, Timestamp: time.Now(), Payload: encoded}
	c.connMu.Lock()
	err = conn.WriteJSON(msg)
	c.connMu.Unlock()
	if err != nil {
		c.logger.Error().Err(err).Str("request_id", result.RequestID).Msg("Failed to send docker image removal result")
	}
}
