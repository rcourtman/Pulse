package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

// dockerImageActionExecutor removes one unused image. It finds the host's
// command session exactly as container actions do.
type dockerImageActionExecutor struct {
	hosts dockerContainerActionExecutor
}

type dockerImageRemoveAgentCommander interface {
	ExecuteDockerImageRemove(context.Context, string, agentexec.DockerImageRemovePayload) (*agentexec.DockerImageRemoveResultPayload, error)
	DockerImageRemovalVersionForOrganization(organizationID, agentID string) int
}

func newDockerImageActionExecutor(resources *ResourceHandlers, agents actionAgentCommander) ActionExecutor {
	if resources == nil || agents == nil {
		return nil
	}
	return dockerImageActionExecutor{hosts: dockerContainerActionExecutor{resources: resources, agents: agents}}
}

func (e dockerImageActionExecutor) ActionHandlerNames() []string {
	return []string{unified.DockerImageRemoveHandler}
}

func (e dockerImageActionExecutor) ActionDispatchOperationKinds() []string {
	return []string{agentexec.DockerImageOperationRemove}
}

func (e dockerImageActionExecutor) CheckActionAvailable(ctx context.Context, req unified.ActionRequest, resource unified.Resource) unified.ResourceActionReadiness {
	name := unified.DockerImageRemoveCapability
	capability, ok := resourceCapabilityByName(resource.Capabilities, name)
	if strings.TrimSpace(req.CapabilityName) != name || !ok || capability.InternalHandler != unified.DockerImageRemoveHandler || resource.Docker == nil {
		return unified.ResourceActionReadiness{}
	}
	if status := strings.ToLower(strings.TrimSpace(resource.SourceStatus[unified.SourceDocker].Status)); status == "stale" || status == "offline" || status == "missing" {
		return unavailableDockerActionReadiness(name, "stale_inventory", "The Docker inventory is out of date.")
	}
	commander, ok := e.hosts.agents.(dockerImageRemoveAgentCommander)
	if !ok {
		return unavailableDockerActionReadiness(name, "typed_operation_unavailable", "Removing images is not available.")
	}
	agentID, err := e.hosts.passDockerCommandAgentID(ctx, resource)
	if err != nil {
		readiness := unavailableDockerActionReadiness(name, actionlifecycle.ReasonCodeCommandAgentDisconnected, "The Pulse agent on this host is not connected for commands.")
		readiness.Detail = err.Error()
		return readiness
	}
	version := memoizedAgentLookup(ctx, agentLookupKey{kind: agentLookupImageRemovalVersion, first: agentID}, func() agentLookupResult {
		return agentLookupResult{version: commander.DockerImageRemovalVersionForOrganization(GetOrgID(ctx), agentID)}
	}).version
	if version != agentexec.DockerImageRemovalProtocolVersion || liveAgentOperationReceiptVersion(ctx, e.hosts.agents, agentID) != operationreceipt.ProtocolVersion {
		return unavailableDockerActionReadiness(name, agentexec.ActionRefusalCapabilityUnavailable, "The Pulse agent on this host cannot remove images. Update the agent.")
	}
	return unified.ResourceActionReadiness{Name: name, Available: true}
}

// CheckActionFeasible asks the agent to run the same checks it repeats right
// before the deletion, so a person is told why before they confirm.
func (e dockerImageActionExecutor) CheckActionFeasible(ctx context.Context, actionID string, req unified.ActionRequest, resource unified.Resource) unified.ResourceActionReadiness {
	if readiness := e.CheckActionAvailable(ctx, req, resource); readiness.Name == "" || !readiness.Available {
		return readiness
	}
	commander, ok := e.hosts.agents.(actionPreflightAgentCommander)
	if !ok {
		return unified.ResourceActionReadiness{}
	}
	agentID, err := e.hosts.connectedDockerCommandAgentID(ctx, resource)
	if err != nil {
		return actionPreflightReadiness(req.CapabilityName, nil, err)
	}
	typed, err := dockerImageRemoveRequest(uuid.NewString(), strings.TrimSpace(actionID), req, resource)
	if err != nil {
		return actionPreflightReadiness(req.CapabilityName, nil, err)
	}
	result, err := commander.PreflightAction(agentCommandContext(ctx), agentID, agentexec.ActionPreflightPayload{
		RequestID: typed.RequestID, ProtocolVersion: agentexec.ActionPreflightProtocolVersion, DockerImage: &typed,
	})
	return actionPreflightReadiness(req.CapabilityName, result, err)
}

func (e dockerImageActionExecutor) BindActionDispatch(ctx context.Context, record unified.ActionAuditRecord, attempt unified.ActionDispatchAttempt) (unified.ActionDispatchAttempt, error) {
	agentID, req, err := e.currentRequest(ctx, record, attempt.ID)
	if err != nil {
		return unified.ActionDispatchAttempt{}, err
	}
	return unified.BindActionDispatchAttempt(attempt, unified.ActionDispatchBinding{OperationKind: req.Operation, OperationVersion: req.OperationVersion, RequestDigest: req.RequestDigest, AgentID: agentID})
}

func (e dockerImageActionExecutor) ExecuteAction(ctx context.Context, record unified.ActionAuditRecord) (*unified.ExecutionResult, error) {
	attempt, ok := actionlifecycle.DispatchAttemptFromContext(ctx)
	if !ok || attempt.ActionID != record.ID {
		return nil, fmt.Errorf("committed action dispatch authority is required")
	}
	record, err := unified.NormalizeActionAuditRecord(record)
	if err != nil {
		return nil, err
	}
	agentID, req, err := e.currentRequest(ctx, record, attempt.ID)
	if err != nil {
		return nil, err
	}
	if agentexec.DockerImageRemoveOperationIdentity(agentID, req) != dockerImageAttemptIdentity(attempt) {
		return nil, fmt.Errorf("docker image removal dispatch binding drift")
	}
	commander, ok := e.hosts.agents.(dockerImageRemoveAgentCommander)
	if !ok {
		return nil, fmt.Errorf("typed docker image removal agent is unavailable")
	}
	result, err := commander.ExecuteDockerImageRemove(agentCommandContext(ctx), agentID, req)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, fmt.Errorf("docker image removal agent returned no result")
	}
	if err := agentexec.ValidateDockerImageRemoveResultForRequest(req, *result); err != nil {
		return nil, fmt.Errorf("invalid docker image removal agent result: %w", err)
	}
	return dockerImageRemoveExecutionResult(record.Request.ResourceID, agentID, *result, time.Now().UTC())
}

func (e dockerImageActionExecutor) ReconcileActionDispatch(ctx context.Context, record unified.ActionAuditRecord, attempt unified.ActionDispatchAttempt) (*unified.ExecutionResult, unified.ActionDispatchReceipt, bool, error) {
	querier, ok := e.hosts.agents.(operationReceiptQuerier)
	if !ok {
		return nil, unified.ActionDispatchReceipt{}, false, nil
	}
	identity := dockerImageAttemptIdentity(attempt)
	query, err := querier.QueryAgentOperation(agentCommandContext(ctx), attempt.AgentID, identity)
	if err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	receivedAt := time.Now().UTC()
	terminal := query.Status == operationreceipt.QueryFoundTerminal
	if !terminal && !strandedActionDispatchClassifiable(query.Status) {
		return nil, unified.ActionDispatchReceipt{}, false, nil
	}
	if err := agentexec.ValidateOperationQueryResultForIdentity(query, identity, receivedAt); err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	if !terminal {
		execution, receipt, stranded := strandedActionDispatch(query, record, attempt, receivedAt)
		return execution, receipt, stranded, nil
	}
	result, err := agentexec.DecodeDockerImageRemoveResultPayload(query.Record.Result)
	if err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	if imageID, _ := record.Request.Params[unified.DockerImageIDParam].(string); result.ImageID != imageID {
		return nil, unified.ActionDispatchReceipt{}, false, operationreceipt.ErrBindingConflict
	}
	execution, err := dockerImageRemoveExecutionResult(record.Request.ResourceID, attempt.AgentID, result, receivedAt)
	if err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	return execution, unified.ActionDispatchReceipt{AttemptID: attempt.ID, ActionID: record.ID, TransportRequestID: attempt.ID, ReceivedAt: receivedAt}, true, nil
}

// currentRequest rebuilds the typed request from the live inventory, so an
// image that came into use, changed its tag, or disappeared is refused here
// before the agent is asked.
func (e dockerImageActionExecutor) currentRequest(ctx context.Context, record unified.ActionAuditRecord, requestID string) (string, agentexec.DockerImageRemovePayload, error) {
	registry, err := e.hosts.resources.buildRegistry(GetOrgID(ctx))
	if err != nil {
		return "", agentexec.DockerImageRemovePayload{}, err
	}
	resource, ok := registry.Get(record.Request.ResourceID)
	if !ok || resource == nil {
		return "", agentexec.DockerImageRemovePayload{}, fmt.Errorf("resource %q is no longer present", record.Request.ResourceID)
	}
	if readiness := e.CheckActionAvailable(ctx, record.Request, *resource); !readiness.Available {
		return "", agentexec.DockerImageRemovePayload{}, fmt.Errorf("image %q can no longer be removed: %s", record.Request.ResourceID, readiness.ReasonCode)
	}
	agentID, err := e.hosts.connectedDockerCommandAgentID(ctx, *resource)
	if err != nil {
		return "", agentexec.DockerImageRemovePayload{}, err
	}
	req, err := dockerImageRemoveRequest(requestID, record.ID, record.Request, *resource)
	return agentID, req, err
}

func dockerImageRemoveRequest(requestID, actionID string, request unified.ActionRequest, resource unified.Resource) (agentexec.DockerImageRemovePayload, error) {
	imageID, _ := request.Params[unified.DockerImageIDParam].(string)
	if resource.Docker == nil || imageID == "" || imageID != resource.Docker.ImageID {
		return agentexec.DockerImageRemovePayload{}, fmt.Errorf("the reviewed image is not the one on this resource")
	}
	payload := agentexec.DockerImageRemovePayload{
		RequestID: requestID, ActionID: actionID, Runtime: "docker", ImageID: imageID,
		ExpectedTag: strings.Join(docker.ImageTags(resource.Docker.RepoTags), " "),
	}
	if err := agentexec.BindDockerImageRemovePayload(&payload); err != nil {
		return agentexec.DockerImageRemovePayload{}, err
	}
	return payload, agentexec.ValidateDockerImageRemovePayload(&payload)
}

func dockerImageAttemptIdentity(attempt unified.ActionDispatchAttempt) operationreceipt.Identity {
	return operationreceipt.Identity{AttemptID: attempt.ID, ActionID: attempt.ActionID, OperationKind: attempt.OperationKind, OperationVersion: attempt.OperationVersion, RequestDigest: attempt.RequestDigest, AgentID: attempt.AgentID}
}

// dockerImageRefusalReason says why the agent left an image in place.
func dockerImageRefusalReason(reasonCode string) string {
	switch reasonCode {
	case agentexec.ActionRefusalDockerImageInUse:
		return "A container on this host uses this image. It may be stopped. Remove the container first."
	case agentexec.ActionRefusalDockerImageKeptForRollback:
		return "Pulse is keeping this image so that it can undo a recent container update. You can usually remove it about 30 minutes after the update."
	case agentexec.ActionRefusalDockerImageSeveralNames:
		return "This image has more than one name. Remove the names you do not need on the host first."
	case agentexec.ActionRefusalDockerImageHasChildren:
		return "Another image on this host is built on this one. Remove that image first."
	case agentexec.ActionRefusalDockerUpdateRunning:
		return "A container update is running on this host, or was interrupted. Try again when it is finished."
	case agentexec.ActionRefusalTargetStateChanged:
		return "The image changed or is no longer on this host."
	case agentexec.ActionRefusalTargetInspectionUnavailable:
		return "The agent could not check whether a container uses this image."
	default:
		return "The agent could not remove this image safely."
	}
}

func dockerImageRemoveExecutionResult(resourceID, agentID string, facts agentexec.DockerImageRemoveResultPayload, receivedAt time.Time) (*unified.ExecutionResult, error) {
	execution := unified.ActionExecutionTruth{Status: unified.ActionExecutionNotRun, ReasonCode: actionPreflightReasonCode(facts.ReasonCode), Summary: "Nothing was removed. " + dockerImageRefusalReason(facts.ReasonCode)}
	verification := unified.ActionVerificationTruth{Status: unified.ActionVerificationInconclusive, EvidenceClass: unified.ActionEvidenceNone, ReasonCode: "agent_readback_unavailable", Summary: "The agent did not check the image afterwards."}
	summary := fmt.Sprintf("Docker image %s: removal requested=%t; gone=%t", shortDockerDigest(facts.ImageID), facts.MutationStarted, facts.Removed)
	if facts.MutationStarted {
		execution = unified.ActionExecutionTruth{Status: unified.ActionExecutionInconclusive, ReasonCode: "possible_partial_effect", Summary: facts.Error + "."}
	}
	if facts.Removed {
		execution = unified.ActionExecutionTruth{Status: unified.ActionExecutionSucceeded, Summary: "Docker removed the image."}
	}
	if facts.ReadbackRan {
		evidence, err := unified.NormalizeActionEvidence(unified.ActionEvidence{
			Version: unified.ActionEvidenceVersion, ID: facts.Operation + "-agent-readback", ObserverID: agentID,
			ObserverKind: "unified_agent", ObserverTrustDomain: "agent:" + agentID, ExecutorTrustDomain: "agent:" + agentID,
			Method: "typed_image_read_after_write", SubjectID: resourceID, ObservedAt: receivedAt, ReceivedAt: receivedAt, Summary: summary,
		})
		if err != nil {
			return nil, fmt.Errorf("normalize docker image removal evidence: %w", err)
		}
		verification = unified.ActionVerificationTruth{Status: unified.ActionVerificationContradicted, EvidenceClass: unified.ActionEvidenceAgentAttested, ReasonCode: "postcondition_contradicted", Summary: "The image is still on this host.", Evidence: []unified.ActionEvidence{evidence}}
		if facts.Removed {
			verification.Status, verification.ReasonCode = unified.ActionVerificationConfirmed, ""
			verification.Summary = "The image is no longer on this host."
		}
	}
	projected, _, err := unified.ApplyActionResultV2(&unified.ExecutionResult{Output: summary}, unified.ActionResultV2{
		Version: unified.ActionResultV2Version, Execution: execution, Verification: verification,
		Compensation: unified.ActionCompensationTruth{Support: unified.ActionCompensationUnavailable, Status: unified.ActionCompensationNotAvailable, Summary: "Pulse cannot bring a removed image back. Pull or build it again."},
	})
	if err != nil {
		return nil, fmt.Errorf("apply canonical docker image removal truth: %w", err)
	}
	projected.Verification = unified.LegacyActionVerificationFromV2(*projected.ActionResultV2)
	return projected, nil
}
