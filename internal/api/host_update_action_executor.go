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
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

const (
	hostPackageUpdateActionHandler = "host.package_updates"
	hostPackageUpdateCapability    = "install_os_updates"
	// hostPackageCheckCapability asks the agent for the same operation bound to
	// an empty inventory. The agent refreshes its package lists, and must refuse
	// to install whatever turns up, since nobody has reviewed that.
	hostPackageCheckCapability = "check_os_updates"
)

var hostPackageUpdateInventoryHashPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

type hostUpdateAgentCommander interface {
	ExecuteHostUpdate(ctx context.Context, agentID string, req agentexec.HostUpdatePayload) (*agentexec.HostUpdateResultPayload, error)
	IsAgentConnected(agentID string) bool
}

type operationReceiptQuerier interface {
	QueryAgentOperation(context.Context, string, operationreceipt.Identity) (operationreceipt.QueryResult, error)
}

// hostPackageUpdateSupporter reads what the live session reported.
type hostPackageUpdateSupporter interface {
	HostPackageUpdateSupportForOrganization(organizationID, agentID string) agentexec.HostPackageUpdateSupport
}
type agentOperationReceiptCapability interface{ AgentOperationReceiptVersion(string) int }

func (e hostUpdateActionExecutor) BindActionDispatch(ctx context.Context, record unified.ActionAuditRecord, attempt unified.ActionDispatchAttempt) (unified.ActionDispatchAttempt, error) {
	subject, err := e.currentSubject(ctx, record.Request)
	if err != nil {
		return unified.ActionDispatchAttempt{}, err
	}
	req := agentexec.HostUpdatePayload{RequestID: attempt.ID, ActionID: record.ID, Operation: agentexec.HostUpdateOperationInstall, ExpectedInventoryHash: subject.updates.InventoryHash, ContainerVMID: subject.vmid}
	if err := agentexec.BindHostUpdatePayload(&req); err != nil {
		return unified.ActionDispatchAttempt{}, err
	}
	return unified.BindActionDispatchAttempt(attempt, unified.ActionDispatchBinding{OperationKind: req.Operation, OperationVersion: req.OperationVersion, RequestDigest: req.RequestDigest, AgentID: subject.agentID})
}

// hostUpdateSubject is what gets updated and the agent that does it: the
// agent's own machine, or an LXC container on the Proxmox node it runs on.
type hostUpdateSubject struct {
	agentID string
	vmid    int
	updates *unified.AgentPackageUpdateMeta
}

func hostUpdateSubjectOf(resource unified.Resource) (hostUpdateSubject, bool) {
	switch {
	case resource.Type == unified.ResourceTypeAgent && resource.Agent != nil:
		return hostUpdateSubject{agentID: strings.TrimSpace(resource.Agent.AgentID), updates: resource.Agent.PackageUpdates}, true
	case resource.Type == unified.ResourceTypeSystemContainer && resource.Proxmox != nil && resource.Proxmox.PackageUpdateAgentID != "":
		return hostUpdateSubject{
			agentID: strings.TrimSpace(resource.Proxmox.PackageUpdateAgentID),
			vmid:    resource.Proxmox.VMID,
			updates: resource.Proxmox.PackageUpdates,
		}, true
	}
	return hostUpdateSubject{}, false
}

type hostUpdateActionExecutor struct {
	resources *ResourceHandlers
	agents    hostUpdateAgentCommander
	now       func() time.Time
}

func newHostUpdateActionExecutor(resources *ResourceHandlers, agents hostUpdateAgentCommander) ActionExecutor {
	if resources == nil || agents == nil {
		return nil
	}
	return hostUpdateActionExecutor{resources: resources, agents: agents, now: time.Now}
}

func (e hostUpdateActionExecutor) ActionHandlerNames() []string {
	return []string{hostPackageUpdateActionHandler}
}

func (e hostUpdateActionExecutor) ActionDispatchOperationKinds() []string {
	return []string{agentexec.HostUpdateOperationInstall}
}

func (e hostUpdateActionExecutor) CheckActionAvailable(ctx context.Context, req unified.ActionRequest, resource unified.Resource) unified.ResourceActionReadiness {
	name := strings.TrimSpace(req.CapabilityName)
	if !isHostPackageCapability(name) {
		return unified.ResourceActionReadiness{}
	}
	capability, ok := resourceCapabilityByName(resource.Capabilities, name)
	if !ok || capability.InternalHandler != hostPackageUpdateActionHandler {
		return unified.ResourceActionReadiness{}
	}
	if err := e.validateResource(ctx, resource, name); err != nil {
		return unified.ResourceActionReadiness{
			Name:       name,
			Available:  false,
			ReasonCode: hostUpdateUnavailableReasonCode(err),
			Reason:     hostUpdateUnavailableReason(err, resource),
		}
	}
	return unified.ResourceActionReadiness{Name: name, Available: true}
}

func isHostPackageCapability(name string) bool {
	return name == hostPackageUpdateCapability || name == hostPackageCheckCapability
}

func (e hostUpdateActionExecutor) CheckActionFeasible(ctx context.Context, actionID string, req unified.ActionRequest, resource unified.Resource) unified.ResourceActionReadiness {
	if readiness := e.CheckActionAvailable(ctx, req, resource); readiness.Name == "" || !readiness.Available {
		return readiness
	}
	commander, ok := e.agents.(actionPreflightAgentCommander)
	if !ok {
		return unified.ResourceActionReadiness{}
	}
	subject, ok := hostUpdateSubjectOf(resource)
	if !ok {
		return unified.ResourceActionReadiness{}
	}
	typed := agentexec.HostUpdatePayload{
		RequestID: uuid.NewString(), ActionID: strings.TrimSpace(actionID), Operation: agentexec.HostUpdateOperationInstall,
		ExpectedInventoryHash: subject.updates.InventoryHash, ContainerVMID: subject.vmid,
	}
	if err := agentexec.BindHostUpdatePayload(&typed); err != nil {
		return actionPreflightReadiness(req.CapabilityName, nil, err)
	}
	preflight := agentexec.ActionPreflightPayload{RequestID: typed.RequestID, ProtocolVersion: agentexec.ActionPreflightProtocolVersion, HostUpdate: &typed}
	result, err := commander.PreflightAction(agentCommandContext(ctx), subject.agentID, preflight)
	return actionPreflightReadiness(req.CapabilityName, result, err)
}

func (e hostUpdateActionExecutor) ExecuteAction(ctx context.Context, record unified.ActionAuditRecord) (*unified.ExecutionResult, error) {
	attempt, ok := actionlifecycle.DispatchAttemptFromContext(ctx)
	if !ok || attempt.ActionID != record.ID {
		return nil, fmt.Errorf("committed action dispatch authority is required")
	}
	record, err := unified.NormalizeActionAuditRecord(record)
	if err != nil {
		return nil, err
	}
	if !isHostPackageCapability(strings.TrimSpace(record.Request.CapabilityName)) {
		return nil, fmt.Errorf("unsupported host update capability %q", record.Request.CapabilityName)
	}
	subject, err := e.currentSubject(ctx, record.Request)
	if err != nil {
		return nil, err
	}
	agentID := subject.agentID
	req := agentexec.HostUpdatePayload{
		RequestID:             attempt.ID,
		ActionID:              record.ID,
		Operation:             agentexec.HostUpdateOperationInstall,
		ExpectedInventoryHash: subject.updates.InventoryHash,
		ContainerVMID:         subject.vmid,
		Timeout:               900,
	}
	if err := agentexec.BindHostUpdatePayload(&req); err != nil {
		return nil, err
	}
	if agentexec.HostUpdateOperationIdentity(agentID, req) != (operationreceipt.Identity{AttemptID: attempt.ID, ActionID: attempt.ActionID, OperationKind: attempt.OperationKind, OperationVersion: attempt.OperationVersion, RequestDigest: attempt.RequestDigest, AgentID: attempt.AgentID}) {
		return nil, fmt.Errorf("host update dispatch binding drift")
	}
	result, err := e.agents.ExecuteHostUpdate(agentCommandContext(ctx), agentID, req)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, fmt.Errorf("host update agent returned no result")
	}
	receivedAt := e.currentTime()
	if err := agentexec.ValidateHostUpdateResultForRequestAt(req, *result, receivedAt); err != nil {
		return nil, fmt.Errorf("invalid host update agent result: %w", err)
	}

	beforeBound := result.Before.InventoryHash == subject.updates.InventoryHash
	if hostPackageCheckFoundUpdates(record.Request.CapabilityName, result) {
		beforeBound = true
	}
	output := hostPackageResultSummary(record.Request.CapabilityName, *result)
	return hostAPTExecutionResult(record.Request.ResourceID, agentID, agentexec.HostUpdateOperationInstall, output, result.ReasonCode, result.Success, result.MutationStarted, result.Verification, beforeBound, true, result.HealthChecked, result.PackageManagerHealthy, result.RecoveryRequired, result.Before.CheckedAt, result.After.CheckedAt, receivedAt, receivedAt)
}

func (e hostUpdateActionExecutor) ReconcileActionDispatch(ctx context.Context, record unified.ActionAuditRecord, attempt unified.ActionDispatchAttempt) (*unified.ExecutionResult, unified.ActionDispatchReceipt, bool, error) {
	identity := operationreceipt.Identity{AttemptID: attempt.ID, ActionID: attempt.ActionID, OperationKind: attempt.OperationKind, OperationVersion: attempt.OperationVersion, RequestDigest: attempt.RequestDigest, AgentID: attempt.AgentID}
	querier, ok := e.agents.(operationReceiptQuerier)
	if !ok {
		return nil, unified.ActionDispatchReceipt{}, false, nil
	}
	query, err := querier.QueryAgentOperation(agentCommandContext(ctx), attempt.AgentID, identity)
	if err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	receivedAt := e.currentTime()
	if query.Status != operationreceipt.QueryFoundTerminal {
		if !strandedActionDispatchClassifiable(query.Status) {
			return nil, unified.ActionDispatchReceipt{}, false, nil
		}
		if err := agentexec.ValidateOperationQueryResultForIdentity(query, identity, receivedAt); err != nil {
			return nil, unified.ActionDispatchReceipt{}, false, err
		}
		execution, receipt, stranded := strandedActionDispatch(query, record, attempt, receivedAt)
		return execution, receipt, stranded, nil
	}
	if err := agentexec.ValidateOperationQueryResultForIdentity(query, identity, receivedAt); err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	result, err := agentexec.DecodeHostUpdateResultPayload(query.Record.Result)
	if err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	req := agentexec.HostUpdatePayload{RequestID: attempt.ID, ActionID: record.ID, Operation: attempt.OperationKind, OperationVersion: attempt.OperationVersion, RequestDigest: attempt.RequestDigest, ExpectedInventoryHash: result.Before.InventoryHash}
	if err := agentexec.ValidateHostUpdateResultForRequest(req, result); err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	hostPackageCheckFoundUpdates(record.Request.CapabilityName, &result)
	output := hostPackageResultSummary(record.Request.CapabilityName, result)
	execution, buildErr := hostAPTExecutionResult(record.Request.ResourceID, attempt.AgentID, attempt.OperationKind, output, result.ReasonCode, result.Success, result.MutationStarted, result.Verification, true, true, result.HealthChecked, result.PackageManagerHealthy, result.RecoveryRequired, result.Before.CheckedAt, result.After.CheckedAt, query.Record.TerminalAt, receivedAt)
	if buildErr != nil {
		return nil, unified.ActionDispatchReceipt{}, false, buildErr
	}
	receipt := unified.ActionDispatchReceipt{AttemptID: attempt.ID, ActionID: record.ID, TransportRequestID: attempt.ID, ReceivedAt: receivedAt}
	return execution, receipt, true, nil
}

// hostPackageCheckFoundUpdates turns the agent's refusal to install updates
// that a check found into what it means for the check: it worked.
func hostPackageCheckFoundUpdates(capability string, result *agentexec.HostUpdateResultPayload) bool {
	if strings.TrimSpace(capability) != hostPackageCheckCapability || result.Success || result.MutationStarted ||
		result.ReasonCode != agentexec.ActionRefusalPackageInventoryChanged {
		return false
	}
	result.Success, result.ReasonCode = true, ""
	result.Verification = agentexec.HostUpdateVerificationVerified
	return true
}

func hostPackageResultSummary(capability string, result agentexec.HostUpdateResultPayload) string {
	if strings.TrimSpace(capability) != hostPackageCheckCapability {
		return hostUpdateResultSummary(result)
	}
	if !result.Success {
		if cause := packageRefreshCause(result.ReasonCode); cause != "" {
			return "Some package lists could not be refreshed, and the others show no updates. " + cause
		}
		switch result.ReasonCode {
		case agentexec.ActionRefusalPackageIndexRefreshFailed:
			return "Some package lists could not be refreshed, and the others show no updates. Check that this machine can reach its package repositories, then try again."
		case agentexec.ActionRefusalPackageManagerBusy:
			return "Another package manager is running on this machine, such as its own daily update. Wait a few minutes, then try again."
		}
		return hostUpdateResultSummary(result)
	}
	switch waiting := result.After.PendingCount; waiting {
	case 0:
		return "Package lists refreshed. No updates are waiting."
	case 1:
		return "Package lists refreshed. 1 update is waiting. Nothing was installed."
	default:
		return fmt.Sprintf("Package lists refreshed. %d updates are waiting. Nothing was installed.", waiting)
	}
}

// packageRefreshCause says why package lists could not be refreshed and what
// helps, or nothing where the agent only knows that they could not.
func packageRefreshCause(reasonCode string) string {
	switch reasonCode {
	case agentexec.ActionRefusalPackageRefreshDNS:
		return "It couldn't look up the address of a package server. Check its DNS settings."
	case agentexec.ActionRefusalPackageRefreshUnreachable:
		return "It couldn't connect to a package server. Check its network connection and any proxy or firewall."
	case agentexec.ActionRefusalPackageRefreshRejected:
		return "A package server refused the request or no longer has these packages. Check the package sources set up on it."
	case agentexec.ActionRefusalPackageRefreshUntrusted:
		return "It doesn't trust the signature of a package source. That source's signing key may be missing or expired."
	case agentexec.ActionRefusalPackageRefreshDiskFull:
		return "Its disk is full."
	}
	return ""
}

func hostUpdateResultSummary(result agentexec.HostUpdateResultPayload) string {
	health := "unknown"
	if result.HealthChecked {
		health = "unhealthy"
		if result.PackageManagerHealthy {
			health = "healthy"
		}
	}
	return fmt.Sprintf("APT package updates: phase=%s; %d pending before, %d pending after; package manager health: %s; recovery required: %t; reboot required: %t", result.ExecutionPhase, result.Before.PendingCount, result.After.PendingCount, health, result.RecoveryRequired, result.After.RebootRequired)
}

func (e hostUpdateActionExecutor) currentSubject(ctx context.Context, req unified.ActionRequest) (hostUpdateSubject, error) {
	if e.resources == nil {
		return hostUpdateSubject{}, fmt.Errorf("resource handler unavailable")
	}
	registry, err := e.resources.buildRegistry(GetOrgID(ctx))
	if err != nil {
		return hostUpdateSubject{}, err
	}
	resource, ok := registry.Get(req.ResourceID)
	if !ok || resource == nil {
		return hostUpdateSubject{}, fmt.Errorf("resource %q is no longer present", req.ResourceID)
	}
	if err := e.validateResource(ctx, *resource, strings.TrimSpace(req.CapabilityName)); err != nil {
		return hostUpdateSubject{}, err
	}
	subject, _ := hostUpdateSubjectOf(*resource)
	return subject, nil
}

func (e hostUpdateActionExecutor) validateResource(ctx context.Context, resource unified.Resource, name string) error {
	subject, ok := hostUpdateSubjectOf(resource)
	if !ok {
		return fmt.Errorf("resource is not an agent-managed host")
	}
	capability, ok := resourceCapabilityByName(resource.Capabilities, name)
	if !ok || capability.InternalHandler != hostPackageUpdateActionHandler {
		return fmt.Errorf("host does not currently advertise typed OS updates")
	}
	if name == hostPackageUpdateCapability && unified.RunsProxmox(resource) {
		return errHostUpdateProxmoxMachine
	}
	// A container's updates come from its node's agent, whose live session
	// answers for commands and receipts below.
	if resource.Agent != nil && subject.vmid == 0 {
		if !resource.Agent.CommandsEnabled {
			return fmt.Errorf("host command operations are disabled")
		}
		if resource.Agent.OperationReceiptVersion != operationreceipt.ProtocolVersion {
			return fmt.Errorf("durable operation receipt protocol is unsupported")
		}
	}
	status := subject.updates
	if status == nil || !status.Supported || strings.TrimSpace(status.Manager) != "apt" {
		return fmt.Errorf("host package manager is unsupported")
	}
	if strings.TrimSpace(status.Error) != "" {
		return fmt.Errorf("host package update inventory has an error")
	}
	if !hostPackageUpdateInventoryHashPattern.MatchString(strings.TrimSpace(status.InventoryHash)) {
		return fmt.Errorf("host package update inventory fingerprint is invalid")
	}
	if !unified.HostPackageUpdateTelemetryFresh(status, e.currentTime()) {
		return fmt.Errorf("host package update inventory is stale")
	}
	if name == hostPackageUpdateCapability && status.PendingCount <= 0 {
		return fmt.Errorf("host has no pending package updates")
	}
	if name == hostPackageCheckCapability && status.PendingCount != 0 {
		return fmt.Errorf("host already has package updates waiting")
	}
	agentID := subject.agentID
	if agentID == "" || e.agents == nil || !isAgentCommandConnected(ctx, e.agents, agentID) {
		return fmt.Errorf("host command agent is disconnected")
	}
	if liveAgentOperationReceiptVersion(ctx, e.agents, agentID) != operationreceipt.ProtocolVersion {
		return fmt.Errorf("live durable operation receipt protocol is unsupported")
	}
	if agents, ok := e.agents.(hostPackageUpdateSupporter); ok {
		if support := agents.HostPackageUpdateSupportForOrganization(GetOrgID(ctx), agentID); !support.Ready || (subject.vmid != 0 && !support.Containers) {
			return &hostPackageUpdateSessionError{support.Unavailable}
		}
	}
	return nil
}

var errHostUpdateProxmoxMachine = errors.New("machines that run Proxmox need a full upgrade")

// hostPackageUpdateSessionError is a connected agent that cannot install
// package updates, with the reason it gave.
type hostPackageUpdateSessionError struct{ unavailable string }

func (e *hostPackageUpdateSessionError) Error() string {
	return "the connected agent cannot install package updates"
}

func (e *hostPackageUpdateSessionError) reason() string {
	switch e.unavailable {
	case "":
		return "The Pulse agent on this machine is too old to install updates. Update the agent."
	case agentexec.ProxmoxGuestStartUnavailableNotSystemdService:
		return "The Pulse agent installs updates only when it runs as the pulse-agent systemd service, and on this machine it does not."
	default:
		return "The Pulse agent on this machine could not set up the protected environment it installs updates in. That needs systemd and D-Bus. The agent's log says what went wrong."
	}
}

func (e hostUpdateActionExecutor) currentTime() time.Time {
	if e.now != nil {
		return e.now().UTC()
	}
	return time.Now().UTC()
}

func hostUpdateUnavailableReasonCode(err error) string {
	if err == nil {
		return "unavailable"
	}
	var session *hostPackageUpdateSessionError
	if errors.As(err, &session) {
		return "package_updates_unavailable"
	}
	if errors.Is(err, errHostUpdateProxmoxMachine) {
		return "proxmox_full_upgrade_required"
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "not an agent-managed host"):
		return "unsupported_resource"
	case strings.Contains(message, "disabled"):
		return actionlifecycle.ReasonCodeHostCommandsDisabled
	case strings.Contains(message, "receipt protocol"):
		return "operation_receipt_unsupported"
	case strings.Contains(message, "unsupported"):
		return "unsupported_package_manager"
	case strings.Contains(message, "inventory") && strings.Contains(message, "error"):
		return "package_inventory_error"
	case strings.Contains(message, "fingerprint"):
		return "invalid_package_inventory"
	case strings.Contains(message, "stale"):
		return "stale_package_inventory"
	case strings.Contains(message, "no pending"):
		return "no_pending_updates"
	case strings.Contains(message, "already has"):
		return "updates_already_waiting"
	case strings.Contains(message, "disconnected"):
		return actionlifecycle.ReasonCodeCommandAgentDisconnected
	default:
		return "capability_unavailable"
	}
}

func hostUpdateUnavailableReason(err error, resource unified.Resource) string {
	var session *hostPackageUpdateSessionError
	if errors.As(err, &session) {
		return session.reason()
	}
	switch hostUpdateUnavailableReasonCode(err) {
	case "proxmox_full_upgrade_required":
		return "Pulse doesn't install updates on machines that run Proxmox, because Proxmox needs a full upgrade that can also remove packages. Update it in Proxmox, under Updates."
	case "unsupported_resource":
		return "This resource is not an agent-managed host."
	case actionlifecycle.ReasonCodeHostCommandsDisabled:
		return actionlifecycle.HostCommandsDisabledRefusal(resource.Name)
	case "operation_receipt_unsupported":
		return "The Pulse agent on this host cannot run reviewed actions: it is on an older version, or its durable state directory is unavailable. Update the agent, or check the agent logs if it is already current, then retry."
	case "unsupported_package_manager":
		return "This host does not expose a supported package manager."
	case "package_inventory_error":
		return "Pulse could not inspect the host's package update state."
	case "invalid_package_inventory":
		return "The host package inventory cannot be verified safely."
	case "stale_package_inventory":
		return "The host package inventory is too old to update safely."
	case "no_pending_updates":
		return "The host has no pending standard package updates."
	case "updates_already_waiting":
		return "Updates are already waiting."
	case actionlifecycle.ReasonCodeCommandAgentDisconnected:
		return "The Pulse agent on this machine is not connected."
	default:
		return "Typed host package updates are not currently available."
	}
}
