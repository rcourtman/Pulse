package api

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

const (
	dockerContainerLifecycleHandler = "docker.container.lifecycle"
	dockerContainerUpdateHandler    = "docker.container.update"
)

// errDockerHostHasNoCommandAgent marks a Docker host Pulse found inside a Proxmox
// guest and reads through the node's agent with pct exec. A typed action runs on
// the daemon local to the agent that receives it, so no session can carry one.
var errDockerHostHasNoCommandAgent = errors.New("docker container command agent is not available: no Pulse agent runs on this Docker host")

type dockerContainerActionExecutor struct {
	resources *ResourceHandlers
	agents    actionAgentCommander
	observer  dockerContainerPostconditionObserver
}

const (
	reasonCodeContainerUpdatesDisabled = "container_updates_disabled"
	containerUpdatesDisabledReason     = "Container updates are turned off in Pulse. An administrator can turn them on in Settings, under General, unless PULSE_DISABLE_DOCKER_UPDATE_ACTIONS sets it."
)

var errContainerUpdatesDisabled = errors.New("container updates are turned off in Pulse")

// containerUpdatesDisabled is the setting that also hides the update buttons.
// It is one setting for the whole install.
func (h *ResourceHandlers) containerUpdatesDisabled() bool {
	if h == nil {
		return false
	}
	config.Mu.RLock()
	defer config.Mu.RUnlock()
	return h.cfg != nil && h.cfg.DisableDockerUpdateActions
}

type dockerContainerPostconditionObservation struct {
	ObserverID  string
	TrustDomain string
	Method      string
	Snapshot    agentexec.DockerContainerObservationSnapshot
	ReceivedAt  time.Time
}

type dockerContainerPostconditionObserver interface {
	ObserveDockerContainer(context.Context, string, string, string, string) (dockerContainerPostconditionObservation, error)
}

type dockerContainerObservationCommander interface {
	ObserveDockerContainer(context.Context, string, agentexec.DockerContainerObservationPayload) (*agentexec.DockerContainerObservationResultPayload, error)
}

type agentDockerContainerPostconditionObserver struct {
	commander dockerContainerObservationCommander
}

func (o agentDockerContainerPostconditionObserver) ObserveDockerContainer(ctx context.Context, actionID, agentID, runtime, containerID string) (dockerContainerPostconditionObservation, error) {
	return o.observe(ctx, actionID, agentID, runtime, containerID, false)
}

func (o agentDockerContainerPostconditionObserver) ObserveDockerNetwork(ctx context.Context, actionID, agentID, id string) (dockerContainerPostconditionObservation, error) {
	return o.observe(ctx, actionID, agentID, "docker", id, true)
}

func (o agentDockerContainerPostconditionObserver) observe(ctx context.Context, actionID, agentID, runtime, containerID string, network bool) (dockerContainerPostconditionObservation, error) {
	result, err := o.commander.ObserveDockerContainer(agentCommandContext(ctx), agentID, agentexec.DockerContainerObservationPayload{
		ActionID: actionID, Runtime: runtime, ContainerID: containerID, Network: network,
	})
	if err != nil {
		return dockerContainerPostconditionObservation{}, err
	}
	if result == nil {
		return dockerContainerPostconditionObservation{}, fmt.Errorf("docker daemon observation unavailable")
	}
	if !result.Observed {
		return dockerContainerPostconditionObservation{}, fmt.Errorf("docker daemon observation unavailable: %s", strings.TrimSpace(result.ReasonCode))
	}
	return dockerContainerPostconditionObservation{
		ObserverID: "docker-daemon:" + agentID, TrustDomain: "docker-daemon:" + agentID,
		Method: "typed_docker_daemon_observation", Snapshot: result.Snapshot, ReceivedAt: time.Now().UTC(),
	}, nil
}

type dockerContainerLifecycleAgentCommander interface {
	ExecuteDockerContainerLifecycle(context.Context, string, agentexec.DockerContainerLifecyclePayload) (*agentexec.DockerContainerLifecycleResultPayload, error)
}

type dockerContainerUpdateAgentCommander interface {
	ExecuteDockerContainerUpdate(context.Context, string, agentexec.DockerContainerUpdatePayload) (*agentexec.DockerContainerUpdateResultPayload, error)
}

func isDockerContainerUpdateOperation(operation string) bool {
	return strings.TrimSpace(operation) == "update"
}

// dockerContainerOperationHandler returns the internal handler a capability
// must advertise for the requested operation, so an update request can never
// ride a lifecycle capability or vice versa.
func dockerContainerOperationHandler(operation string) string {
	if isDockerContainerUpdateOperation(operation) {
		return dockerContainerUpdateHandler
	}
	return dockerContainerLifecycleHandler
}

func (e dockerContainerActionExecutor) BindActionDispatch(ctx context.Context, record unified.ActionAuditRecord, attempt unified.ActionDispatchAttempt) (unified.ActionDispatchAttempt, error) {
	if isDockerContainerUpdateOperation(record.Request.CapabilityName) {
		if e.resources.containerUpdatesDisabled() {
			return unified.ActionDispatchAttempt{}, errContainerUpdatesDisabled
		}
		resource, err := e.currentDockerContainerResource(ctx, record.Request.ResourceID, record.Request.CapabilityName)
		if err != nil {
			return unified.ActionDispatchAttempt{}, err
		}
		runtime, err := dockerContainerRuntime(resource)
		if err != nil {
			return unified.ActionDispatchAttempt{}, err
		}
		agentID, err := e.connectedDockerCommandAgentID(ctx, resource)
		if err != nil {
			return unified.ActionDispatchAttempt{}, err
		}
		req, err := dockerContainerUpdateRequest(attempt.ID, record.ID, runtime, resource, record.Request.Params)
		if err != nil {
			return unified.ActionDispatchAttempt{}, err
		}
		return unified.BindActionDispatchAttempt(attempt, unified.ActionDispatchBinding{OperationKind: req.Operation, OperationVersion: req.OperationVersion, RequestDigest: req.RequestDigest, AgentID: agentID})
	}
	operation, err := dockerAgentLifecycleOperation(record.Request.CapabilityName)
	if err != nil {
		return unified.ActionDispatchAttempt{}, err
	}
	resource, err := e.currentDockerContainerResource(ctx, record.Request.ResourceID, record.Request.CapabilityName)
	if err != nil {
		return unified.ActionDispatchAttempt{}, err
	}
	runtime, err := dockerContainerRuntime(resource)
	if err != nil {
		return unified.ActionDispatchAttempt{}, err
	}
	agentID, err := e.connectedDockerCommandAgentID(ctx, resource)
	if err != nil {
		return unified.ActionDispatchAttempt{}, err
	}
	req := dockerContainerLifecycleRequest(attempt.ID, record.ID, operation, runtime, resource)
	if err := agentexec.BindDockerContainerLifecyclePayload(&req); err != nil {
		return unified.ActionDispatchAttempt{}, err
	}
	return unified.BindActionDispatchAttempt(attempt, unified.ActionDispatchBinding{OperationKind: req.Operation, OperationVersion: req.OperationVersion, RequestDigest: req.RequestDigest, AgentID: agentID})
}

func newDockerContainerActionExecutor(resources *ResourceHandlers, agents actionAgentCommander) ActionExecutor {
	if resources == nil || agents == nil {
		return nil
	}
	executor := dockerContainerActionExecutor{resources: resources, agents: agents}
	if commander, ok := agents.(dockerContainerObservationCommander); ok {
		executor.observer = agentDockerContainerPostconditionObserver{commander: commander}
	}
	return executor
}

func (e dockerContainerActionExecutor) ActionHandlerNames() []string {
	return []string{dockerContainerLifecycleHandler, dockerContainerUpdateHandler}
}

func (e dockerContainerActionExecutor) ActionDispatchOperationKinds() []string {
	return []string{
		agentexec.DockerContainerOperationStart,
		agentexec.DockerContainerOperationStop,
		agentexec.DockerContainerOperationRestart,
		agentexec.DockerContainerOperationUpdate,
	}
}

func (e dockerContainerActionExecutor) ExecuteAction(ctx context.Context, record unified.ActionAuditRecord) (*unified.ExecutionResult, error) {
	attempt, ok := actionlifecycle.DispatchAttemptFromContext(ctx)
	if !ok || attempt.ActionID != record.ID {
		return nil, fmt.Errorf("committed action dispatch authority is required")
	}
	record, err := unified.NormalizeActionAuditRecord(record)
	if err != nil {
		return nil, err
	}
	operation := strings.TrimSpace(record.Request.CapabilityName)
	if isDockerContainerUpdateOperation(operation) {
		return e.executeDockerContainerUpdate(ctx, record, attempt)
	}
	if !isDockerContainerLifecycleOperation(operation) {
		return nil, fmt.Errorf("unsupported docker container lifecycle capability %q", operation)
	}

	resource, err := e.currentDockerContainerResource(ctx, record.Request.ResourceID, operation)
	if err != nil {
		return nil, err
	}
	runtime, err := dockerContainerRuntime(resource)
	if err != nil {
		return nil, err
	}
	if dockerContainerRef(resource) == "" {
		return nil, fmt.Errorf("docker container resource %q has no executable container id", record.Request.ResourceID)
	}
	agentID, err := e.connectedDockerCommandAgentID(ctx, resource)
	if err != nil {
		return nil, err
	}

	typedAgents, ok := e.agents.(dockerContainerLifecycleAgentCommander)
	if !ok {
		return nil, fmt.Errorf("typed docker container lifecycle agent is unavailable")
	}
	agentOperation, err := dockerAgentLifecycleOperation(operation)
	if err != nil {
		return nil, err
	}
	req := dockerContainerLifecycleRequest(attempt.ID, record.ID, agentOperation, runtime, resource)
	if err := agentexec.BindDockerContainerLifecyclePayload(&req); err != nil {
		return nil, err
	}
	if agentexec.DockerContainerLifecycleOperationIdentity(agentID, req) != (operationreceipt.Identity{AttemptID: attempt.ID, ActionID: attempt.ActionID, OperationKind: attempt.OperationKind, OperationVersion: attempt.OperationVersion, RequestDigest: attempt.RequestDigest, AgentID: attempt.AgentID}) {
		return nil, fmt.Errorf("docker container lifecycle dispatch binding drift")
	}
	result, err := typedAgents.ExecuteDockerContainerLifecycle(agentCommandContext(ctx), agentID, req)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, fmt.Errorf("docker container lifecycle agent returned no result")
	}
	receivedAt := time.Now().UTC()
	if err := agentexec.ValidateDockerContainerLifecycleResultForRequest(req, *result); err != nil {
		return nil, fmt.Errorf("invalid docker container lifecycle agent result: %w", err)
	}
	var independent *dockerContainerPostconditionObservation
	if e.observer != nil {
		if observation, observeErr := e.observer.ObserveDockerContainer(ctx, record.ID, agentID, runtime, req.ContainerID); observeErr == nil {
			independent = &observation
		}
	}
	return dockerContainerExecutionResult(record.Request.ResourceID, agentID, req, *result, independent, receivedAt)
}

func (e dockerContainerActionExecutor) executeDockerContainerUpdate(ctx context.Context, record unified.ActionAuditRecord, attempt unified.ActionDispatchAttempt) (*unified.ExecutionResult, error) {
	operation := strings.TrimSpace(record.Request.CapabilityName)
	resource, err := e.currentDockerContainerResource(ctx, record.Request.ResourceID, operation)
	if err != nil {
		return nil, err
	}
	runtime, err := dockerContainerRuntime(resource)
	if err != nil {
		return nil, err
	}
	if dockerContainerRef(resource) == "" {
		return nil, fmt.Errorf("docker container resource %q has no executable container id", record.Request.ResourceID)
	}
	agentID, err := e.connectedDockerCommandAgentID(ctx, resource)
	if err != nil {
		return nil, err
	}
	typedAgents, ok := e.agents.(dockerContainerUpdateAgentCommander)
	if !ok {
		return nil, fmt.Errorf("typed docker container update agent is unavailable")
	}
	req, err := dockerContainerUpdateRequest(attempt.ID, record.ID, runtime, resource, record.Request.Params)
	if err != nil {
		return nil, err
	}
	if agentexec.DockerContainerUpdateOperationIdentity(agentID, req) != (operationreceipt.Identity{AttemptID: attempt.ID, ActionID: attempt.ActionID, OperationKind: attempt.OperationKind, OperationVersion: attempt.OperationVersion, RequestDigest: attempt.RequestDigest, AgentID: attempt.AgentID}) {
		return nil, fmt.Errorf("docker container update dispatch binding drift")
	}
	result, err := typedAgents.ExecuteDockerContainerUpdate(agentCommandContext(ctx), agentID, req)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, fmt.Errorf("docker container update agent returned no result")
	}
	receivedAt := time.Now().UTC()
	if err := agentexec.ValidateDockerContainerUpdateResultForRequest(req, *result); err != nil {
		return nil, fmt.Errorf("invalid docker container update agent result: %w", err)
	}
	independent := e.observeUpdate(ctx, record.ID, agentID, runtime, *result)
	return dockerContainerUpdateExecutionResult(record.Request.ResourceID, agentID, *result, independent, receivedAt)
}

func dockerContainerUpdateRequest(attemptID, actionID, runtime string, resource unified.Resource, params map[string]any) (agentexec.DockerContainerUpdatePayload, error) {
	if resource.Docker != nil && resource.Docker.NetworkUpdateBlock != "" {
		return agentexec.DockerContainerUpdatePayload{}, resource.Docker.NetworkUpdateBlock
	}
	expectedDigest := ""
	if resource.Docker != nil && resource.Docker.UpdateStatus != nil {
		expectedDigest = strings.ToLower(strings.TrimSpace(resource.Docker.UpdateStatus.CurrentDigest))
	}
	if expectedDigest == "" {
		return agentexec.DockerContainerUpdatePayload{}, fmt.Errorf("resource %q has no current image digest to bind the update against", resource.ID)
	}
	req := agentexec.DockerContainerUpdatePayload{
		RequestID: attemptID, ActionID: actionID, Runtime: runtime,
		ContainerID: dockerContainerRef(resource), ExpectedImageDigest: expectedDigest,
	}
	group := resource.Docker.NetworkUpdate
	_, hasRevision := params["networkRevision"]
	_, hasClients := params["upgradeClients"]
	_, hasNames := params["networkMembers"]
	if group != nil || hasRevision || hasClients || hasNames {
		selected, ok := params["upgradeClients"].(string)
		if !group.Valid(req.ContainerID) || params["networkRevision"] != group.Revision || hasClients && !ok || resource.Docker.ComposeSourceRegistered || resource.Docker.ComposeUpdate != nil || !resource.Docker.UpdateStatus.UpdateAvailable || resource.Docker.UpdateStatus.Error != "" || resource.Docker.UpdateStatus.LatestDigest != group.Members[0].Target || resource.Docker.ImageID != group.Members[0].ImageID || runtime != "docker" {
			return req, fmt.Errorf("VPN group changed or is unavailable. Review it again.")
		}
		review, err := operationreceipt.DigestCanonicalJSON(params["networkMembers"])
		expected, _ := operationreceipt.DigestCanonicalJSON(group.Review())
		if err != nil || review != expected {
			return req, fmt.Errorf("review every member of the VPN group")
		}
		// Leave time for a cold client to reach its next scheduled Docker
		// health check. The per-member readiness deadlines still apply.
		req.Timeout = int((25 * time.Minute).Seconds())
		req.ExpectedImageDigest = group.Members[0].ImageID
		req.Network = &docker.NetworkChange{Group: *group.Clone(), UpgradeClients: selected}
		if !req.Network.Valid(req.ContainerID) {
			return req, fmt.Errorf("invalid client selection")
		}
	}
	change := resource.Docker.ComposeUpdate
	hash, hasHash := params["sourceHash"].(string)
	image, hasImage := params["afterImage"].(string)
	if resource.Docker.ComposeSourceRegistered || change != nil || hasHash || hasImage {
		if !change.Valid() || hash != change.SourceHash || image != change.AfterImage || params["composeRuntime"] != resource.Docker.HostSourceID || params["composeProject"] != change.Project || params["composeService"] != change.Service {
			return req, fmt.Errorf("registered Compose source or image changed; review the service again")
		}
		req.Compose = change.Clone()
	}
	if err := agentexec.BindDockerContainerUpdatePayload(&req); err != nil {
		return agentexec.DockerContainerUpdatePayload{}, err
	}
	return req, nil
}

func (e dockerContainerActionExecutor) ReconcileActionDispatch(ctx context.Context, record unified.ActionAuditRecord, attempt unified.ActionDispatchAttempt) (*unified.ExecutionResult, unified.ActionDispatchReceipt, bool, error) {
	querier, ok := e.agents.(operationReceiptQuerier)
	if !ok {
		return nil, unified.ActionDispatchReceipt{}, false, nil
	}
	identity := operationreceipt.Identity{AttemptID: attempt.ID, ActionID: attempt.ActionID, OperationKind: attempt.OperationKind, OperationVersion: attempt.OperationVersion, RequestDigest: attempt.RequestDigest, AgentID: attempt.AgentID}
	query, err := querier.QueryAgentOperation(agentCommandContext(ctx), attempt.AgentID, identity)
	if err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	receivedAt := time.Now().UTC()
	if query.Status != operationreceipt.QueryFoundTerminal {
		if !strandedActionDispatchClassifiable(query.Status) {
			return nil, unified.ActionDispatchReceipt{}, false, nil
		}
		if err := agentexec.ValidateOperationQueryResultForIdentity(query, identity, receivedAt); err != nil {
			return nil, unified.ActionDispatchReceipt{}, false, err
		}
		result, receipt, stranded := strandedActionDispatch(query, record, attempt, receivedAt)
		return result, receipt, stranded, nil
	}
	if err := agentexec.ValidateOperationQueryResultForIdentity(query, identity, receivedAt); err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	if attempt.OperationKind == agentexec.DockerContainerOperationUpdate {
		result, err := agentexec.DecodeDockerContainerUpdateResultPayload(query.Record.Result)
		if err != nil {
			return nil, unified.ActionDispatchReceipt{}, false, err
		}
		independent := e.observeUpdate(ctx, record.ID, attempt.AgentID, e.dockerObservationRuntime(ctx, record), result)
		execution, err := dockerContainerUpdateExecutionResult(record.Request.ResourceID, attempt.AgentID, result, independent, receivedAt)
		if err != nil {
			return nil, unified.ActionDispatchReceipt{}, false, err
		}
		receipt := unified.ActionDispatchReceipt{AttemptID: attempt.ID, ActionID: record.ID, TransportRequestID: attempt.ID, ReceivedAt: receivedAt}
		return execution, receipt, true, nil
	}
	result, err := agentexec.DecodeDockerContainerLifecycleResultPayload(query.Record.Result)
	if err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	req := agentexec.DockerContainerLifecyclePayload{RequestID: attempt.ID, ActionID: record.ID, Operation: attempt.OperationKind, OperationVersion: attempt.OperationVersion, RequestDigest: attempt.RequestDigest, Runtime: "docker", ContainerID: result.ContainerID, ExpectedState: result.Before.State, ExpectedStartedAt: result.Before.StartedAt}
	var independent *dockerContainerPostconditionObservation
	if e.observer != nil {
		if observation, observeErr := e.observer.ObserveDockerContainer(ctx, record.ID, attempt.AgentID, e.dockerObservationRuntime(ctx, record), result.ContainerID); observeErr == nil {
			independent = &observation
		}
	}
	execution, err := dockerContainerExecutionResult(record.Request.ResourceID, attempt.AgentID, req, result, independent, receivedAt)
	if err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	receipt := unified.ActionDispatchReceipt{AttemptID: attempt.ID, ActionID: record.ID, TransportRequestID: attempt.ID, ReceivedAt: receivedAt}
	return execution, receipt, true, nil
}

func (e dockerContainerActionExecutor) dockerObservationRuntime(ctx context.Context, record unified.ActionAuditRecord) string {
	if e.resources != nil {
		if registry, err := e.resources.buildRegistry(GetOrgID(ctx)); err == nil {
			if resource, ok := registry.Get(record.Request.ResourceID); ok && resource != nil {
				if runtime, runtimeErr := dockerContainerRuntime(*resource); runtimeErr == nil {
					return runtime
				}
			}
		}
	}
	// Older durable attempts did not retain runtime separately. Docker is the
	// compatibility default; a Podman target with no current resource fails
	// the observation safely and retains agent-attested truth.
	return "docker"
}

func (e dockerContainerActionExecutor) CheckActionAvailable(ctx context.Context, req unified.ActionRequest, resource unified.Resource) unified.ResourceActionReadiness {
	operation := strings.TrimSpace(req.CapabilityName)
	capability, ok := findDockerLifecycleCapability(resource.Capabilities, operation)
	if !ok || capability.InternalHandler != dockerContainerOperationHandler(operation) {
		return unified.ResourceActionReadiness{}
	}
	readiness := unified.ResourceActionReadiness{Name: operation, Available: true}
	if isDockerContainerUpdateOperation(operation) && e.resources.containerUpdatesDisabled() {
		return unavailableDockerActionReadiness(operation, reasonCodeContainerUpdatesDisabled, containerUpdatesDisabledReason)
	}
	if e.agents == nil {
		return unavailableDockerActionReadiness(operation, "command_agent_unavailable", "Docker / Podman command execution is not available.")
	}
	if isDockerContainerUpdateOperation(operation) {
		if resource.Docker != nil && resource.Docker.NetworkUpdateBlock != "" {
			return unavailableDockerActionReadiness(operation, agentexec.ActionRefusalDockerNetworkShared, resource.Docker.NetworkUpdateBlock.Error())
		}
		if _, ok := e.agents.(dockerContainerUpdateAgentCommander); !ok {
			return unavailableDockerActionReadiness(operation, "typed_operation_unavailable", "Typed Docker / Podman update execution is not available.")
		}
	} else if _, ok := e.agents.(dockerContainerLifecycleAgentCommander); !ok {
		return unavailableDockerActionReadiness(operation, "typed_operation_unavailable", "Typed Docker / Podman lifecycle execution is not available.")
	}
	if _, err := e.executableDockerContainerResource(ctx, resource, operation); err != nil {
		return unavailableDockerActionReadiness(operation, dockerActionUnavailableReasonCode(err), dockerActionUnavailableReason(err))
	}
	agentID, connectErr := e.passDockerCommandAgentID(ctx, resource)
	if errors.Is(connectErr, errDockerHostHasNoCommandAgent) {
		return unavailableDockerActionReadiness(operation, "no_command_agent", "Pulse sees this guest's containers through its Proxmox node and cannot control them from there. Install the Pulse agent inside the guest to manage them.")
	}
	if connectErr != nil {
		// No command session can mean two things with two fixes. An agent that
		// reports commands off was installed for monitoring only: nothing is
		// broken, and the refusal carries the step that enables them.
		// The update recovery docs test reads the disconnected code and reason
		// from this line, so both stay literal here.
		readiness := unavailableDockerActionReadiness(operation, "command_agent_disconnected", "Docker / Podman command agent is not connected.")
		if e.dockerHostCommandsDisabled(ctx, resource) {
			readiness = unavailableDockerActionReadiness(operation, actionlifecycle.ReasonCodeHostCommandsDisabled, passHostCommandsDisabledRefusal(ctx, dockerContainerHostName(resource)))
		}
		readiness.Detail = connectErr.Error()
		return readiness
	}
	if liveAgentOperationReceiptVersion(ctx, e.agents, agentID) != operationreceipt.ProtocolVersion {
		return unavailableDockerActionReadiness(operation, "operation_receipt_unsupported", "The Pulse agent on this host cannot run reviewed actions: it is on an older version, or its durable state directory is unavailable. Update the agent, or check the agent logs if it is already current, then retry.")
	}
	if isDockerContainerUpdateOperation(operation) {
		if group := resource.Docker.NetworkUpdate; group != nil {
			if !e.networkGroupAvailable(ctx, resource, group, req.Params) {
				return unavailableDockerActionReadiness(operation, agentexec.ActionRefusalDockerNetworkShared, "The VPN group changed or a client cannot be managed. Refresh before reviewing it.")
			}
		} else if users := e.dockerNetworkDependents(ctx, resource); len(users) > 0 {
			return unavailableDockerActionReadiness(operation, agentexec.ActionRefusalDockerNetworkShared,
				fmt.Sprintf("Replacing %s alone would disconnect containers that use its network (%s). Update %s on the host and recreate those containers against its new network.", resource.Name, strings.Join(users, ", "), resource.Name))
		}
	}
	return readiness
}

// Approval is tenant-wide. Check command eligibility and inventory for
// every affected resource, including clients hidden by the current table.
func (e dockerContainerActionExecutor) networkGroupAvailable(ctx context.Context, root unified.Resource, g *docker.NetworkGroup, params map[string]any) bool {
	if !g.Valid(root.Docker.ContainerID) || root.Docker.ComposeSourceRegistered || root.Docker.ComposeUpdate != nil {
		return false
	}
	if len(params) != 0 {
		if _, err := dockerContainerUpdateRequest("review", "review", "docker", root, params); err != nil {
			return false
		}
	}
	users := e.dockerNetworkDependents(ctx, root)
	if len(users) != len(g.Members)-1 {
		return false
	}
	registry, _ := e.dockerReadinessRegistry(ctx)
	if registry == nil {
		return false
	}
	siblings := map[string]string{}
	for _, v := range registry.DockerContainers() {
		if v.HostSourceID() == root.Docker.HostSourceID {
			siblings[v.ContainerID()] = v.ID()
		}
	}
	for i, m := range g.Members {
		r, ok := registry.Get(siblings[m.ID])
		if !ok || r == nil || r.Docker == nil || r.Docker.AgentID != root.Docker.AgentID || r.Docker.TokenID != root.Docker.TokenID || r.Docker.ImageID != m.ImageID || r.Name != m.Name || r.Docker.ComposeSourceRegistered || r.Docker.ComposeUpdate != nil {
			return false
		}
		if i == 0 {
			if r.ID != root.ID {
				return false
			}
			continue
		}
		if users[i-1] != m.Name || r.Docker.NetworkMode != "container:"+root.Docker.ContainerID {
			return false
		}
		op := "start"
		if m.Running {
			op = "stop"
		}
		if _, err := e.executableDockerContainerResource(ctx, *r, op); err != nil {
			return false
		}
		if m.Target != "" {
			u := r.Docker.UpdateStatus
			if u == nil || !u.UpdateAvailable || u.Error != "" || u.LatestDigest != m.Target {
				return false
			}
			if _, err := e.executableDockerContainerResource(ctx, *r, "update"); err != nil {
				return false
			}
		}
	}
	return true
}

func (e dockerContainerActionExecutor) CheckActionFeasible(ctx context.Context, actionID string, req unified.ActionRequest, resource unified.Resource) unified.ResourceActionReadiness {
	if readiness := e.CheckActionAvailable(ctx, req, resource); readiness.Name == "" || !readiness.Available {
		return readiness
	}
	commander, ok := e.agents.(actionPreflightAgentCommander)
	if !ok {
		return unified.ResourceActionReadiness{}
	}
	runtime, err := dockerContainerRuntime(resource)
	if err != nil {
		return actionPreflightReadiness(req.CapabilityName, nil, err)
	}
	agentID, err := e.connectedDockerCommandAgentID(ctx, resource)
	if err != nil {
		return actionPreflightReadiness(req.CapabilityName, nil, err)
	}
	requestID := uuid.NewString()
	preflight := agentexec.ActionPreflightPayload{RequestID: requestID, ProtocolVersion: agentexec.ActionPreflightProtocolVersion}
	if isDockerContainerUpdateOperation(req.CapabilityName) {
		typed, bindErr := dockerContainerUpdateRequest(requestID, actionID, runtime, resource, req.Params)
		if bindErr != nil {
			return actionPreflightReadiness(req.CapabilityName, nil, bindErr)
		}
		preflight.DockerUpdate = &typed
	} else {
		operation, operationErr := dockerAgentLifecycleOperation(req.CapabilityName)
		if operationErr != nil {
			return actionPreflightReadiness(req.CapabilityName, nil, operationErr)
		}
		typed := dockerContainerLifecycleRequest(requestID, actionID, operation, runtime, resource)
		if bindErr := agentexec.BindDockerContainerLifecyclePayload(&typed); bindErr != nil {
			return actionPreflightReadiness(req.CapabilityName, nil, bindErr)
		}
		preflight.DockerLifecycle = &typed
	}
	result, err := commander.PreflightAction(agentCommandContext(ctx), agentID, preflight)
	return actionPreflightReadiness(req.CapabilityName, result, err)
}

func (e dockerContainerActionExecutor) currentDockerContainerResource(ctx context.Context, resourceID, operation string) (unified.Resource, error) {
	if e.resources == nil {
		return unified.Resource{}, fmt.Errorf("resource handler unavailable")
	}
	registry, err := e.resources.buildRegistry(GetOrgID(ctx))
	if err != nil {
		return unified.Resource{}, err
	}
	resource, ok := registry.Get(resourceID)
	if !ok || resource == nil {
		return unified.Resource{}, fmt.Errorf("resource %q is no longer present", resourceID)
	}
	if isDockerContainerUpdateOperation(operation) && resource.Docker != nil && resource.Docker.NetworkUpdate != nil && !e.networkGroupAvailable(ctx, *resource, resource.Docker.NetworkUpdate, nil) {
		return unified.Resource{}, fmt.Errorf("VPN group is no longer available")
	}
	return e.executableDockerContainerResource(ctx, *resource, operation)
}

func (e dockerContainerActionExecutor) executableDockerContainerResource(_ context.Context, resource unified.Resource, operation string) (unified.Resource, error) {
	if resource.Type != unified.ResourceTypeAppContainer || resource.Docker == nil {
		return unified.Resource{}, fmt.Errorf("resource %q is not a Docker or Podman container", resource.ID)
	}
	if status := resource.SourceStatus[unified.SourceDocker]; strings.EqualFold(strings.TrimSpace(status.Status), "stale") || strings.EqualFold(strings.TrimSpace(status.Status), "offline") || strings.EqualFold(strings.TrimSpace(status.Status), "missing") {
		return unified.Resource{}, fmt.Errorf("docker inventory for resource %q is %s", resource.ID, status.Status)
	}
	if resource.Docker.Security != nil && resource.Docker.Security.MutatingCommandsBlocked {
		reason := strings.TrimSpace(resource.Docker.Security.MutatingCommandsBlockedReason)
		if reason == "" {
			reason = "Docker daemon-mutating commands are disabled for this host"
		}
		return unified.Resource{}, fmt.Errorf("docker container lifecycle action is blocked by host policy: %s", reason)
	}
	if capability, ok := findDockerLifecycleCapability(resource.Capabilities, operation); !ok {
		return unified.Resource{}, fmt.Errorf("resource %q does not currently advertise %s capability", resource.ID, operation)
	} else if capability.InternalHandler != dockerContainerOperationHandler(operation) {
		return unified.Resource{}, fmt.Errorf("resource %q advertises %s through unsupported handler %q", resource.ID, operation, capability.InternalHandler)
	}
	if dockerContainerRef(resource) == "" {
		return unified.Resource{}, fmt.Errorf("docker container resource %q has no executable container id", resource.ID)
	}
	return resource, nil
}

func (e dockerContainerActionExecutor) connectedDockerCommandAgentID(ctx context.Context, resource unified.Resource) (string, error) {
	if e.agents == nil {
		return "", fmt.Errorf("docker container command agent is not connected: no agent command server is configured")
	}
	if resource.Docker == nil {
		return "", fmt.Errorf("docker resource metadata missing")
	}
	if unified.IsProxmoxLXCDockerHostID(resource.Docker.AgentID) {
		return "", errDockerHostHasNoCommandAgent
	}
	tokenID := strings.TrimSpace(resource.Docker.TokenID)
	tokenAgentID, _ := commandAgentForToken(ctx, e.agents, tokenID)
	tokenAgentID = strings.TrimSpace(tokenAgentID)
	if tokenID != "" && e.dockerTokenHasAmbiguousHosts(ctx, tokenID, strings.TrimSpace(resource.Docker.AgentID), tokenAgentID != "") {
		return "", fmt.Errorf("docker container command agent is not connected: enrollment token %s is reporting multiple Docker hosts for this identity", tokenID)
	}
	if tokenAgentID != "" && tokenAgentID == strings.TrimSpace(resource.Docker.AgentID) {
		return tokenAgentID, nil
	}
	// Telemetry retains its last-seen token ID across enrollment-token rotation.
	// A token miss may therefore use the live admission only when its tenant,
	// agent ID, and hostname all match this resource. Never degrade this to an
	// ID-only or hostname-only lookup: either could select a different identity.
	// That agent ID and hostname are only what the Docker report said, and a report
	// proves no more than that its sender holds the report token. So they select
	// a session only when Pulse itself ties the report token to that session.
	// Otherwise any token that may report could write another machine's identity
	// and have this action run there. Such a resource is refused outright: the
	// token's own session below is not on the machine the resource names either.
	if tokenID != "" {
		if agentID, ok := commandAgentForIdentity(ctx, e.agents, resource.Docker.AgentID, resource.Docker.Hostname); ok {
			if e.dockerReportTokenReachesCommandSession(ctx, tokenID, agentID, resource.Docker.Hostname) {
				return strings.TrimSpace(agentID), nil
			}
			return "", fmt.Errorf("docker container command agent is not connected: enrollment token %s reported this container, but the live command session of the exact agent %q and hostname %q identity neither holds that token nor is an action runner whose host agent reports under it", tokenID, strings.TrimSpace(resource.Docker.AgentID), strings.TrimSpace(resource.Docker.Hostname))
		}
		// The report token finds this resource's agent even when its session registered
		// under the commandAgentId Pulse acknowledged, not the ID its Docker module
		// reports. A token alone does not name a machine, because a module on another
		// machine can report under it, so that session must also hold this hostname.
		// Another machine can hold the name too, which is why the resource's own
		// session goes first above.
		if tokenAgentID != "" {
			if _, ok := commandAgentForIdentity(ctx, e.agents, tokenAgentID, resource.Docker.Hostname); ok {
				return tokenAgentID, nil
			}
		}
		return "", fmt.Errorf("docker container command agent is not connected: no live command session on this host matches enrollment token %s or the exact agent %q and hostname %q identity", tokenID, strings.TrimSpace(resource.Docker.AgentID), strings.TrimSpace(resource.Docker.Hostname))
	}
	// With no token, only the resource's own agent ID identifies its session. A
	// hostname cannot: another machine's agent can hold the same name (#2681).
	if agentID := strings.TrimSpace(resource.Docker.AgentID); agentID != "" && isAgentCommandConnected(ctx, e.agents, agentID) {
		return agentID, nil
	}
	return "", fmt.Errorf("docker container command agent is not connected: no live command session for agent %q", strings.TrimSpace(resource.Docker.AgentID))
}

// agentLookupDockerReportSession memoizes one report token's answer for one
// session for a pass, as agentLookupHostCommandsDisabled below does.
const agentLookupDockerReportSession agentLookupKind = 102

// dockerReportTokenReachesCommandSession reports whether Pulse itself ties a
// Docker report's token to the command session that the report's agent ID and
// hostname name. Both are copied from the report body, so on their own they say
// nothing about which machine sent the report. Two ties count.
//
// The session was admitted under the report token. That is one token behind
// several sessions, which the token lookup refuses to choose between.
//
// Or the session is an action runner, and the host agent Pulse resolved under
// that agent ID and hostname reports with the report token. A runner holds a
// credential of its own, which an operator issued for that host agent, and the
// monitoring collector beside it is what reports.
//
// A full-trust agent reports with the credential its own session holds, so a
// report under any other token is not that agent's, and no host agent row makes
// it so. The row a rotated token leaves behind is such a report. It stays
// refused until it ages out, and the row the agent reports under its new token
// is found by that token.
func (e dockerContainerActionExecutor) dockerReportTokenReachesCommandSession(ctx context.Context, tokenID, agentID, hostname string) bool {
	tokenID = strings.TrimSpace(tokenID)
	agentID = strings.TrimSpace(agentID)
	hostname = strings.TrimSpace(hostname)
	if tokenID == "" || agentID == "" || hostname == "" {
		return false
	}
	return memoizedAgentLookup(ctx, agentLookupKey{kind: agentLookupDockerReportSession, first: tokenID, second: agentID + "\x00" + hostname}, func() agentLookupResult {
		scoped, ok := e.agents.(scopedActionAdmissionAgentCommander)
		if !ok {
			return agentLookupResult{}
		}
		admission, found := scoped.GetAgentAdmissionForIdentityForOrganization(GetOrgID(ctx), agentID, hostname)
		if !found {
			return agentLookupResult{}
		}
		if strings.TrimSpace(admission.TokenID) == tokenID {
			return agentLookupResult{ok: true}
		}
		if strings.TrimSpace(admission.RuntimeRole) != agentexec.RuntimeRoleActionRunner {
			return agentLookupResult{}
		}
		return agentLookupResult{ok: e.hostAgentReportsUnderToken(ctx, tokenID, agentID, hostname)}
	}).ok
}

// hostAgentReportsUnderToken reports whether the host agent Pulse resolved under
// this agent ID and hostname reports with the given token. Pulse resolves a host
// agent's ID itself, so the row is its own record of which token reports for
// that machine.
func (e dockerContainerActionExecutor) hostAgentReportsUnderToken(ctx context.Context, tokenID, agentID, hostname string) bool {
	registry, _ := e.dockerReadinessRegistry(ctx)
	if registry == nil {
		return false
	}
	for _, host := range registry.Hosts() {
		if host != nil && strings.TrimSpace(host.AgentID()) == agentID &&
			strings.TrimSpace(host.TokenID()) == tokenID &&
			unified.HostnamesEquivalent(host.Hostname(), hostname) {
			return true
		}
	}
	return false
}

// dockerTokenHasAmbiguousHosts reports whether the report token currently owns
// more than one Docker host for this agent identity, or more than one Docker
// host behind a single token-bound command session. A second host row under the
// same token must not borrow the real host's session to act on containers
// outside the operator lock on the real container resource.
func (e dockerContainerActionExecutor) dockerTokenHasAmbiguousHosts(ctx context.Context, tokenID, agentID string, singleTokenSession bool) bool {
	if tokenID == "" {
		return false
	}
	registry, batch := e.dockerReadinessRegistry(ctx)
	if registry == nil {
		return false
	}
	if batch == nil {
		return indexDockerReportHosts(registry.DockerReportIdentities(), tokenID).ambiguous(tokenID, agentID, singleTokenSession)
	}
	if batch.reportHosts == nil {
		batch.reportHosts = indexDockerReportHosts(registry.DockerReportIdentities(), "")
	}
	return batch.reportHosts.ambiguous(tokenID, agentID, singleTokenSession)
}

// agentLookupHostCommandsDisabled memoizes one host's answer for a pass. It sits
// apart from the session lookups in action_executor.go, which it does not use.
const agentLookupHostCommandsDisabled agentLookupKind = 100

// dockerHostCommandsDisabled reports whether the container's host runs a Pulse
// agent that is reporting with command execution off. The host row carries the
// agent's own report, so this reads it and never infers it from a missing
// session. An unknown host answers false and the refusal stays "not connected".
func (e dockerContainerActionExecutor) dockerHostCommandsDisabled(ctx context.Context, resource unified.Resource) bool {
	if e.resources == nil || resource.ParentID == nil {
		return false
	}
	hostID := unified.CanonicalResourceID(*resource.ParentID)
	if hostID == "" {
		return false
	}
	return memoizedAgentLookup(ctx, agentLookupKey{kind: agentLookupHostCommandsDisabled, first: hostID}, func() agentLookupResult {
		registry, _ := e.dockerReadinessRegistry(ctx)
		if registry == nil {
			return agentLookupResult{}
		}
		host, ok := registry.Get(hostID)
		return agentLookupResult{ok: ok && actionlifecycle.HostCommandsDisabled(host)}
	}).ok
}

func dockerContainerHostName(resource unified.Resource) string {
	if name := strings.TrimSpace(resource.ParentName); name != "" {
		return name
	}
	if resource.Docker != nil {
		return strings.TrimSpace(resource.Docker.Hostname)
	}
	return ""
}

func unavailableDockerActionReadiness(operation, reasonCode, reason string) unified.ResourceActionReadiness {
	return unified.ResourceActionReadiness{
		Name:       strings.TrimSpace(operation),
		Available:  false,
		ReasonCode: strings.TrimSpace(reasonCode),
		Reason:     strings.TrimSpace(reason),
	}
}

func dockerActionUnavailableReasonCode(err error) string {
	if err == nil {
		return "unavailable"
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "not a docker or podman container"):
		return "unsupported_resource"
	case strings.Contains(message, "inventory") && (strings.Contains(message, "stale") || strings.Contains(message, "offline") || strings.Contains(message, "missing")):
		return "stale_inventory"
	case strings.Contains(message, "blocked by host policy"):
		return "host_policy_blocked"
	case strings.Contains(message, "does not currently advertise"):
		return "capability_unavailable"
	case strings.Contains(message, "unsupported handler"):
		return "unsupported_handler"
	default:
		return "unavailable"
	}
}

func dockerActionUnavailableReason(err error) string {
	switch dockerActionUnavailableReasonCode(err) {
	case "unsupported_resource":
		return "Resource is not a Docker or Podman container."
	case "stale_inventory":
		return "Docker / Podman inventory is not fresh enough to run lifecycle actions."
	case "host_policy_blocked":
		return "Docker / Podman host policy blocks mutating lifecycle actions."
	case "capability_unavailable":
		return "Pulse does not currently advertise a fresh command capability for this container."
	case "unsupported_handler":
		return "This container action is not routed through the supported lifecycle executor."
	default:
		return "Docker / Podman lifecycle action is not currently available."
	}
}

func findDockerLifecycleCapability(capabilities []unified.ResourceCapability, operation string) (unified.ResourceCapability, bool) {
	operation = strings.TrimSpace(operation)
	for _, capability := range capabilities {
		if strings.TrimSpace(capability.Name) == operation {
			return capability, true
		}
	}
	return unified.ResourceCapability{}, false
}

func dockerContainerRuntime(resource unified.Resource) (string, error) {
	if resource.Docker == nil {
		return "", fmt.Errorf("docker resource metadata missing")
	}
	switch strings.ToLower(strings.TrimSpace(firstNonEmpty(resource.Docker.Runtime, resource.Technology))) {
	case "docker":
		return "docker", nil
	case "podman":
		return "podman", nil
	default:
		return "", fmt.Errorf("unsupported container runtime %q", firstNonEmpty(resource.Docker.Runtime, resource.Technology))
	}
}

// dockerContainerFullIDPattern is a container ID as Docker and Podman assign it
// and the agent reports it: all 64 characters, in lower case.
var dockerContainerFullIDPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// dockerContainerRef returns the container ID a typed action is sent with, or
// "" when the resource does not carry one that names a single container. The
// resource ID, and with it the operator's lock and limits, is derived from the
// reported ID exactly as it is spelled, while the typed payload lower-cases it
// and the daemon also resolves a prefix. Only the full lower-case ID is spelled
// one way, so any other spelling is refused: it would be a second resource,
// without the operator's row, for a container that already has one.
func dockerContainerRef(resource unified.Resource) string {
	if resource.Docker == nil {
		return ""
	}
	if ref := strings.TrimSpace(resource.Docker.ContainerID); dockerContainerFullIDPattern.MatchString(ref) {
		return ref
	}
	return ""
}

func dockerAgentLifecycleOperation(operation string) (string, error) {
	switch strings.TrimSpace(operation) {
	case "start", agentexec.DockerContainerOperationStart:
		return agentexec.DockerContainerOperationStart, nil
	case "stop", agentexec.DockerContainerOperationStop:
		return agentexec.DockerContainerOperationStop, nil
	case "restart", agentexec.DockerContainerOperationRestart:
		return agentexec.DockerContainerOperationRestart, nil
	default:
		return "", fmt.Errorf("unsupported docker container lifecycle capability %q", operation)
	}
}

func dockerContainerLifecycleRequest(attemptID, actionID, operation, runtime string, resource unified.Resource) agentexec.DockerContainerLifecyclePayload {
	startedAt := time.Time{}
	if resource.Docker != nil && resource.Docker.StartedAt != nil {
		startedAt = resource.Docker.StartedAt.UTC()
	}
	return agentexec.DockerContainerLifecyclePayload{
		RequestID: attemptID, ActionID: actionID, Operation: operation, Runtime: runtime,
		ContainerID: dockerContainerRef(resource), ExpectedState: strings.ToLower(strings.TrimSpace(resource.Docker.ContainerState)), ExpectedStartedAt: startedAt, Timeout: 120,
	}
}

func isDockerContainerLifecycleOperation(operation string) bool {
	switch strings.TrimSpace(operation) {
	case "start", "stop", "restart":
		return true
	default:
		return false
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}
