package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/actionplanner"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

const (
	patrolUpdateActor         = "pulse_patrol_updates"
	patrolUpdateOriginSurface = "patrol_schedule"
	// patrolUpdateAuthority names a person's schedule in the authorization
	// record, next to Patrol's own modes such as "assisted".
	patrolUpdateAuthority = "standing_instruction"

	dockerUpdateCapability = "update"
)

// patrolUpdateInstaller installs updates for the schedules people set. It uses
// the reviewed update actions and their record; a schedule only replaces the
// click on Approve. A stop for everything, a lock on the resource and the
// license are checked again right before anything changes.
type patrolUpdateInstaller struct {
	orgID     string
	resources *ResourceHandlers
	policy    PatrolActionPolicyProvider
	licensed  func() bool
	// support is what the connected agent says about installing packages.
	support func(agentID string) agentexec.HostPackageUpdateSupport
	// open is false while the organization is suspended or being deleted.
	open func() bool
}

type patrolUpdateTarget struct {
	resource   unified.Resource
	capability string
	// fix and fixHostID say what closes the gap when nothing installs updates.
	fix       ai.PatrolUpdateFix
	fixHostID string
}

// patrolUpdateRegistry adds the machines as Pulse shows them. Pulse can hold a
// Proxmox node and the agent on it as two resources, for one when it reaches
// the node at an address the agent doesn't know. Every page shows them as one
// machine, and Patrol has to as well.
type patrolUpdateRegistry struct {
	*unified.ResourceRegistry
	shown []unified.Resource
	// inside holds the agents linked to each guest, by the guest's id.
	inside map[string]patrolGuestAgents
}

type patrolGuestAgents struct {
	online, silent []unified.Resource
}

func newPatrolUpdateRegistry(registry *unified.ResourceRegistry) *patrolUpdateRegistry {
	return &patrolUpdateRegistry{ResourceRegistry: registry}
}

// machines lists them once per question that Patrol asks.
func (r *patrolUpdateRegistry) machines() []unified.Resource {
	if r.shown == nil {
		r.shown = []unified.Resource{}
		for _, resource := range r.ListForPresentation() {
			if resource.Type == unified.ResourceTypeAgent {
				r.shown = append(r.shown, resource)
			}
		}
	}
	return r.shown
}

// runsProxmox also covers a node and the agent on it that are held as two
// resources, where only one of them says that the machine runs Proxmox.
func (r *patrolUpdateRegistry) runsProxmox(resource unified.Resource) bool {
	if patrolProxmoxMachine(resource) {
		return true
	}
	if resource.Agent == nil || resource.Agent.AgentID == "" {
		return false
	}
	return slices.ContainsFunc(r.machines(), func(machine unified.Resource) bool {
		return machine.Agent != nil && machine.Agent.AgentID == resource.Agent.AgentID && patrolProxmoxMachine(machine)
	})
}

// agentsInside lists the agents that Pulse links to a guest. One that stopped
// reporting counts only when there is no other.
func (r *patrolUpdateRegistry) agentsInside(guest unified.Resource) []unified.Resource {
	online, silent := r.linkedAgents(guest)
	if len(online) > 0 {
		return online
	}
	return silent[:min(len(silent), 1)]
}

// linkedAgents lists them per guest once per question, because finding them
// means reading every agent. A silent agent still matters when deciding whose
// backup to show.
func (r *patrolUpdateRegistry) linkedAgents(guest unified.Resource) (online, silent []unified.Resource) {
	if r.inside == nil {
		r.inside = map[string]patrolGuestAgents{}
		for _, agent := range r.ListByType(unified.ResourceTypeAgent) {
			if agent.Agent == nil {
				continue
			}
			seen := ""
			for _, linked := range []string{agent.Agent.LinkedVMID, agent.Agent.LinkedContainerID} {
				if linked == "" {
					continue
				}
				found, _, ok := r.GetByReference(linked)
				if !ok || found.ID == seen {
					continue
				}
				seen = found.ID
				agents := r.inside[found.ID]
				if agent.Status == unified.StatusOffline {
					agents.silent = append(agents.silent, agent)
				} else {
					agents.online = append(agents.online, agent)
				}
				r.inside[found.ID] = agents
			}
		}
	}
	agents := r.inside[guest.ID]
	return agents.online, agents.silent
}

// target finds what installs updates for a resource, or says why nothing does.
func (i *patrolUpdateInstaller) target(registry *patrolUpdateRegistry, resourceID string) (patrolUpdateTarget, string) {
	resource, _, found := registry.GetByReference(resourceID)
	if !found {
		return patrolUpdateTarget{}, ai.PatrolUpdateGone
	}
	switch resource.Type {
	case unified.ResourceTypeAppContainer:
		if i.resources.containerUpdatesDisabled() {
			return patrolUpdateTarget{}, "Container updates are turned off in Pulse's settings."
		}
		return patrolContainerUpdateTarget(*resource)
	case unified.ResourceTypeAgent:
		if registry.runsProxmox(*resource) {
			return patrolUpdateTarget{}, patrolProxmoxMachineGap
		}
		target, gap := i.installs(patrolMachineUpdateTarget(*resource))
		if target.fixHostID != "" {
			target.fixHostID = resource.ID
		}
		return target, gap
	case unified.ResourceTypeVM, unified.ResourceTypeSystemContainer:
		if agents := registry.agentsInside(*resource); len(agents) > 1 {
			// Pulse links them by name, so one of them may be another machine.
			return patrolUpdateTarget{}, "More than one Pulse agent says it runs in this guest, so Patrol can't tell which one to update."
		} else if len(agents) == 1 {
			if registry.runsProxmox(agents[0]) {
				return patrolUpdateTarget{}, patrolProxmoxGuestGap
			}
			target, gap := i.installs(patrolMachineUpdateTarget(agents[0]))
			if gap != "" && resource.Type == unified.ResourceTypeSystemContainer {
				// The agent on the node may do what the one inside may not.
				if outside, outsideGap := i.installs(patrolGuestContainerUpdateTarget(registry, *resource)); outsideGap == "" {
					return outside, ""
				}
			}
			return target, gap
		}
		if resource.Type == unified.ResourceTypeSystemContainer {
			return i.installs(patrolGuestContainerUpdateTarget(registry, *resource))
		}
		return patrolUpdateTarget{fix: ai.PatrolUpdateFixAgent}, "Install the Pulse agent inside it, and Patrol can keep it updated."
	default:
		return patrolUpdateTarget{}, "Patrol can't update this kind of machine."
	}
}

// installs leaves out an agent that says it cannot install packages. Without
// this, the first update would be what finds out. An agent that is away says
// nothing, and that passes.
func (i *patrolUpdateInstaller) installs(target patrolUpdateTarget, gap string) (patrolUpdateTarget, string) {
	if gap != "" || i.support == nil {
		return target, gap
	}
	subject, found := hostUpdateSubjectOf(target.resource)
	if !found {
		return target, ""
	}
	if support := i.support(subject.agentID); !support.Ready && support.Unavailable != "" {
		return patrolUpdateTarget{}, (&hostPackageUpdateSessionError{support.Unavailable}).reason()
	}
	return target, ""
}

func patrolContainerUpdateTarget(resource unified.Resource) (patrolUpdateTarget, string) {
	docker := resource.Docker
	switch {
	case docker == nil:
		return patrolUpdateTarget{}, "Patrol can't update this container."
	case docker.ComposeSourceRegistered || docker.ComposeUpdate != nil:
		return patrolUpdateTarget{}, "Its updates change a Compose file, so each one needs your review."
	case docker.NetworkUpdate != nil:
		return patrolUpdateTarget{}, "Other containers use its network and update together with it, so each update needs your review."
	case docker.UpdateStatus == nil:
		return patrolUpdateTarget{}, "Pulse has not checked its image for updates yet."
	case strings.TrimSpace(docker.UpdateStatus.Error) != "":
		return patrolUpdateTarget{}, "Pulse can't check its image for updates."
	}
	return patrolUpdateTarget{resource: resource, capability: dockerUpdateCapability}, ""
}

// patrolGuestContainerUpdateTarget covers an LXC container without an agent of
// its own. The agent on its Proxmox node looks inside and installs.
func patrolGuestContainerUpdateTarget(registry *patrolUpdateRegistry, resource unified.Resource) (patrolUpdateTarget, string) {
	const installInside = "Install the Pulse agent inside it, and Patrol can keep it updated."
	if resource.Proxmox == nil {
		return patrolUpdateTarget{fix: ai.PatrolUpdateFixAgent}, installInside
	}
	if updates := resource.Proxmox.PackageUpdates; updates != nil && updates.Supported && resource.Proxmox.PackageUpdateAgentID != "" {
		if gap := ai.PatrolContainerCheckProblem(updates.Error); gap != "" {
			return patrolUpdateTarget{}, gap
		}
		return packageUpdateTarget(resource, updates)
	}
	switch resource.Proxmox.RuntimeStatus {
	case "running":
	case "", "unknown":
		// Proxmox says this about every guest on a node whose status service
		// has stopped, whether or not they run.
		return patrolUpdateTarget{}, "Proxmox isn't saying whether it is running, so Pulse can't check it for updates."
	default:
		return patrolUpdateTarget{}, "Pulse can check it for updates once it is running."
	}
	for _, agent := range registry.machines() {
		if agent.Agent == nil || agent.Proxmox == nil || agent.Proxmox.Instance != resource.Proxmox.Instance || agent.Proxmox.NodeName != resource.Proxmox.NodeName {
			continue
		}
		switch {
		case strings.TrimSpace(agent.Agent.AgentID) == "":
		case !agent.Agent.CommandsEnabled && agent.Status == unified.StatusOffline:
			return patrolUpdateTarget{}, patrolAgentSilentGap(agent.Name)
		case agent.Agent.APTCheckState == "disabled" || agent.Agent.APTCheckState == "disabled-after-upgrade":
			// Needed to see updates at all, and it gives Pulse less than commands do.
			return patrolUpdateTarget{fix: ai.PatrolUpdateFixChecks, fixHostID: agent.ID}, "Checking for updates is turned off on " + agent.Name + "."
		case !agent.Agent.CommandsEnabled:
			return patrolUpdateTarget{fix: ai.PatrolUpdateFixCommands, fixHostID: agent.ID}, actionlifecycle.HostCommandsDisabledReason(agent.Name)
		default:
			return patrolUpdateTarget{}, "Pulse has no update information for it yet. Patrol can keep Debian and Ubuntu containers updated through the Pulse agent on " + agent.Name + "."
		}
	}
	return patrolUpdateTarget{fix: ai.PatrolUpdateFixAgent}, "Install the Pulse agent on its Proxmox machine, or inside it, and Patrol can keep it updated."
}

const patrolProxmoxMachineGap = "Patrol doesn't update Proxmox machines themselves, because Proxmox needs a full upgrade that can also remove packages. Update it in Proxmox, under Updates. Patrol can keep the containers on it updated."

const patrolProxmoxGuestGap = "Patrol doesn't update Proxmox software, because it needs a full upgrade that can also remove packages. Update it on its own Updates page."

// patrolProxmoxPackages belong to a machine that runs a Proxmox product. Pulse
// may know nothing else about one that is not connected to it.
var patrolProxmoxPackages = []string{"proxmox-ve", "pve-manager", "proxmox-backup-server", "proxmox-mailgateway", "proxmox-mailgateway-container", "pmg-api"}

// patrolProxmoxMachine says whether this machine runs Proxmox itself.
func patrolProxmoxMachine(resource unified.Resource) bool {
	return unified.RunsProxmox(resource)
}

// patrolAgentSilentGap is for a machine that is off. Its last report may be from
// before a restart of Pulse, and then says nothing about what it allows.
func patrolAgentSilentGap(name string) string {
	return "The Pulse agent on " + name + " isn't reporting. Patrol can update it once it is back."
}

func patrolMachineUpdateTarget(resource unified.Resource) (patrolUpdateTarget, string) {
	switch agent := resource.Agent; {
	case agent == nil || !slices.Contains(resource.Sources, unified.SourceAgent):
		// TrueNAS, VMware and others report a machine without a Pulse agent on it.
		return patrolUpdateTarget{}, "Patrol can't update this kind of machine."
	case !agent.CommandsEnabled && resource.Status == unified.StatusOffline:
		return patrolUpdateTarget{}, patrolAgentSilentGap(resource.Name)
	case agent.APTCheckState == "disabled" || agent.APTCheckState == "disabled-after-upgrade":
		return patrolUpdateTarget{fix: ai.PatrolUpdateFixChecks, fixHostID: resource.ID}, "Checking for updates is turned off on " + resource.Name + "."
	case !agent.CommandsEnabled:
		return patrolUpdateTarget{fix: ai.PatrolUpdateFixCommands, fixHostID: resource.ID}, actionlifecycle.HostCommandsDisabledReason(resource.Name)
	case agent.PackageUpdates == nil:
		return patrolUpdateTarget{}, "The Pulse agent has not reported its updates yet."
	case !agent.PackageUpdates.Supported || strings.TrimSpace(agent.PackageUpdates.Manager) != "apt":
		return patrolUpdateTarget{}, "Patrol can install updates on Debian, Ubuntu and other systems that use APT, and this is not one of them."
	}
	if gap := ai.PatrolMachineCheckProblem(resource.Agent.PackageUpdates.Error); gap != "" {
		// A count of zero says nothing when the check itself failed.
		return patrolUpdateTarget{}, gap
	}
	return packageUpdateTarget(resource, resource.Agent.PackageUpdates)
}

func packageUpdateTarget(resource unified.Resource, updates *unified.AgentPackageUpdateMeta) (patrolUpdateTarget, string) {
	for _, pkg := range updates.Packages {
		if slices.Contains(patrolProxmoxPackages, pkg.Name) {
			return patrolUpdateTarget{}, patrolProxmoxGuestGap
		}
	}
	if updates.NeedsRepair {
		return patrolUpdateTarget{}, ai.PatrolPackagesNeedRepair
	}
	if updates.PendingCount == 0 {
		return patrolUpdateTarget{resource: resource, capability: hostPackageCheckCapability}, ""
	}
	return patrolUpdateTarget{resource: resource, capability: hostPackageUpdateCapability}, ""
}

func (t patrolUpdateTarget) waiting() int {
	switch {
	case t.capability != dockerUpdateCapability:
		subject, _ := hostUpdateSubjectOf(t.resource)
		return subject.updates.PendingCount
	case t.resource.Docker.UpdateStatus.UpdateAvailable:
		return 1
	}
	return 0
}

func (i *patrolUpdateInstaller) context(ctx context.Context) context.Context {
	return context.WithValue(ctx, OrgIDContextKey, i.orgID)
}

func (i *patrolUpdateInstaller) UpdateStatus(ctx context.Context, resourceID string) ai.PatrolUpdateStatus {
	ctx = i.context(ctx)
	registry, err := i.resources.buildRegistry(i.orgID)
	if err != nil {
		log.Error().Err(err).Msg("Patrol updates: resources unavailable")
		return ai.PatrolUpdateStatus{Gap: "Pulse can't read its resources right now."}
	}
	status, target := i.status(newPatrolUpdateRegistry(registry), resourceID)
	if status.Gap == "" {
		status.Blocked, status.Passing = i.blocked(ctx, resourceID, target)
	}
	return status
}

// UpdateSubjects lists machines, guests and app containers.
func (i *patrolUpdateInstaller) UpdateSubjects(ctx context.Context) ([]ai.PatrolUpdateSubject, error) {
	built, err := i.resources.buildRegistry(i.orgID)
	if err != nil {
		return nil, err
	}
	registry := newPatrolUpdateRegistry(built)
	subjects := []ai.PatrolUpdateSubject{}
	for _, kind := range []unified.ResourceType{
		unified.ResourceTypeSystemContainer, unified.ResourceTypeVM, unified.ResourceTypeAppContainer, unified.ResourceTypeAgent,
	} {
		resources := registry.machines()
		if kind != unified.ResourceTypeAgent {
			resources = registry.ListByType(kind)
		}
		for _, resource := range resources {
			if resource.Proxmox != nil && resource.Proxmox.Template {
				continue
			}
			status, _ := i.status(registry, resource.ID)
			subjects = append(subjects, ai.PatrolUpdateSubject{
				ResourceID: resource.ID, Name: unified.ResourceDisplayName(resource), Type: string(kind), Status: status,
				Repeats: patrolUpdateAgentInGuest(registry, resource),
			})
		}
	}
	return subjects, nil
}

func patrolUpdateAgentInGuest(registry *patrolUpdateRegistry, resource unified.Resource) bool {
	if resource.Type != unified.ResourceTypeAgent || resource.Agent == nil {
		return false
	}
	for _, linked := range []string{resource.Agent.LinkedVMID, resource.Agent.LinkedContainerID} {
		if linked == "" {
			continue
		}
		if guest, _, found := registry.GetByReference(linked); found && guest.ID != resource.ID {
			return true
		}
	}
	return false
}

// status is what the registry alone can tell.
func (i *patrolUpdateInstaller) status(registry *patrolUpdateRegistry, resourceID string) (ai.PatrolUpdateStatus, patrolUpdateTarget) {
	var status ai.PatrolUpdateStatus
	resource, _, found := registry.GetByReference(resourceID)
	if found {
		status.ResourceID = resource.ID
	}
	target, gap := i.target(registry, resourceID)
	if found && (resource.Type == unified.ResourceTypeVM || resource.Type == unified.ResourceTypeSystemContainer) {
		status.Machine.Name = unified.ResourceDisplayName(*resource)
		if resource.Proxmox != nil {
			status.Guest, status.LastBackup = true, resource.Proxmox.LastBackup
			status.Machine.GuestUID = resource.Proxmox.GuestUID
		}
		if agent := target.resource.Agent; agent != nil && target.resource.ID != resource.ID {
			status.Machine.AgentID = agent.AgentID
		}
	}
	if gap != "" {
		status.Gap, status.Fix, status.FixHostID = gap, target.fix, target.fixHostID
		return status, target
	}
	status.Waiting = target.waiting()
	status.CanCheck = target.capability == hostPackageCheckCapability
	if status.CanCheck {
		subject, _ := hostUpdateSubjectOf(target.resource)
		status.StaleLists = subject.updates.StaleLists
		status.LocalLists = ai.PatrolLocalListsOnly(subject.updates)
	}
	if docker := target.resource.Docker; docker != nil && target.capability == dockerUpdateCapability {
		if docker.UpdateStatus.UpdateAvailable {
			status.Image = patrolImageByDigest(docker.Image, docker.UpdateStatus.LatestDigest)
		}
		status.Previous = patrolImageByDigest(docker.Image, docker.UpdateStatus.CurrentDigest)
	}
	if subject, found := hostUpdateSubjectOf(target.resource); found && subject.updates != nil {
		status.CheckedAt = subject.updates.CheckedAt
		status.RebootRequired = subject.updates.RebootRequired
		status.KeptBack = subject.updates.KeptBackCount
		for _, pkg := range subject.updates.Packages {
			status.Packages = append(status.Packages, strings.TrimSpace(pkg.Name+" "+pkg.AvailableVersion))
		}
	}
	if target.resource.Agent != nil && target.resource.Agent.PackageUpdates != nil {
		status.RebootRequired = target.resource.Agent.PackageUpdates.RebootRequired
	}
	status.NeedsPro = !i.licensed()
	return status, target
}

// patrolImageByDigest names an image by what is in it, in a form that
// still means the same image after its tag has moved on.
func patrolImageByDigest(image, digest string) string {
	image, digest = strings.TrimSpace(image), strings.TrimSpace(digest)
	if image == "" || !strings.HasPrefix(digest, "sha256:") || strings.HasPrefix(image, "sha256:") {
		return ""
	}
	image, _, _ = strings.Cut(image, "@")
	if tag := strings.LastIndex(image, ":"); tag > strings.LastIndex(image, "/") {
		image = image[:tag]
	}
	return image + "@" + digest
}

// blocked says what stops an update that could otherwise be installed now.
func (i *patrolUpdateInstaller) blocked(ctx context.Context, resourceID string, target patrolUpdateTarget) (reason string, passing bool) {
	snapshot, err := i.policy(ctx, i.orgID)
	if err != nil {
		return "Pulse can't read its action settings right now.", true
	}
	if snapshot.EmergencyStop {
		return "Somebody stopped all changes.", false
	}
	if _, err := i.permitted(resourceID, target.resource.ID, target.capability, time.Now()); err != nil {
		return "This is set to never be changed automatically.", false
	}
	if target.waiting() == 0 && target.capability != hostPackageCheckCapability {
		return "", false
	}
	catalog, err := i.resources.ActionLifecycle().CapabilityCatalog(ctx, i.orgID, target.resource.ID)
	if err != nil {
		return "Pulse can't check whether this can be updated right now.", true
	}
	for _, refused := range catalog.Refused {
		if refused.Name == target.capability {
			return patrolUpdateRefusal(refused.ReasonCode, refused.Reason), patrolUpdateRefusalPasses(refused.ReasonCode)
		}
	}
	for _, capability := range catalog.Runnable {
		if capability.Name == target.capability {
			return "", false
		}
	}
	return "Pulse is waiting for a fresh report from its agent.", true
}

// permitted applies what the operator set on the resource, and on the agent
// that carries out the update when that is another one.
func (i *patrolUpdateInstaller) permitted(askedID, targetID, capability string, now time.Time) (unified.ResourceOperatorState, error) {
	lifecycle := i.resources.ActionLifecycle()
	state, _, err := lifecycle.ResourceOperatorState(i.orgID, targetID)
	if err != nil {
		return state, err
	}
	state = unified.NormalizeResourceOperatorState(state)
	asked, _, err := lifecycle.ResourceOperatorState(i.orgID, askedID)
	if err != nil {
		return state, err
	}
	if !state.AllowsAutoRemediationAt(capability, now) || !asked.AllowsAutoRemediationAt(capability, now) {
		return state, unified.ErrActionPolicyAuthorizationRevoked
	}
	return state, nil
}

// patrolChangeLocks lets Patrol keep a container locked when it is recreated,
// which gives it another ID.
type patrolChangeLocks struct {
	orgID     string
	resources *ResourceHandlers
}

func (l patrolChangeLocks) Locked() ([]string, error) {
	store, err := l.resources.getStore(l.orgID)
	if err != nil {
		return nil, err
	}
	states, err := store.ListResourceOperatorStates()
	if err != nil {
		return nil, err
	}
	var locked []string
	for _, state := range states {
		if state.BlocksRemediation() {
			locked = append(locked, state.CanonicalID)
		}
	}
	return locked, nil
}

func (l patrolChangeLocks) Carry(from, to string, now time.Time) error {
	store, err := l.resources.getStore(l.orgID)
	if err != nil {
		return err
	}
	from, to = unified.CanonicalResourceID(from), unified.CanonicalResourceID(to)
	old, found, err := store.GetResourceOperatorState(from)
	if err != nil {
		return err
	}
	current, exists, err := store.GetResourceOperatorState(to)
	if err != nil {
		return err
	}
	if next, changed := unified.CarryRemediationLock(to, current, exists, old, found, now); changed {
		return store.SetResourceOperatorState(next)
	}
	return nil
}

// patrolUpdatePlanTries is how often Patrol plans one update before it waits for
// its next try. Pulse refuses a plan when anything about the resource changed
// since, and a busy one changes all the time.
const patrolUpdatePlanTries = 5

func (i *patrolUpdateInstaller) InstallUpdates(ctx context.Context, plan ai.PatrolUpdatePlan, request ai.PatrolUpdateRequest) ai.PatrolUpdateRun {
	ctx = i.context(ctx)
	id := request.ID
	for try := 2; ; try++ {
		run, outdated := i.installUpdates(ctx, plan, request)
		if !outdated || try > patrolUpdatePlanTries || ctx.Err() != nil {
			return run
		}
		// Nobody approved that particular plan. The schedule allows whatever is
		// waiting, so plan it again from what Pulse sees now.
		request.ID, request.ActionID = fmt.Sprintf("%s:%d", id, try), ""
	}
}

// installUpdates makes one plan and carries it out. It also says whether the
// plan was refused, before anything started, because it was no longer current.
func (i *patrolUpdateInstaller) installUpdates(ctx context.Context, plan ai.PatrolUpdatePlan, request ai.PatrolUpdateRequest) (ai.PatrolUpdateRun, bool) {
	actionID := request.ActionID
	if actionID == "" {
		planned, err := i.plan(ctx, plan, request)
		if err == nil {
			err = request.Planned(planned)
		}
		if err != nil {
			return patrolUpdateRun(unified.ActionAuditRecord{ID: planned}, err, request.CheckOnly), false
		}
		actionID = planned
	}
	lifecycle := i.resources.ActionLifecycle()
	record, err := lifecycle.ExecuteUnderPolicy(ctx, i.orgID, actionID, patrolUpdateActor,
		func(ctx context.Context, record unified.ActionAuditRecord, now time.Time) (unified.ActionPolicyAuthorizationLease, string, error) {
			return i.authorize(ctx, plan, record, now, request)
		})
	if record.ID == "" {
		// An error can come without the record. What it says decides whether
		// anything may have been changed, so read it.
		current, found, readErr := lifecycle.Get(i.orgID, actionID)
		if readErr != nil {
			log.Error().Err(readErr).Str("action_id", actionID).Msg("Patrol updates: action record unavailable")
			return ai.PatrolUpdateRun{At: time.Now().UTC(), ActionID: actionID, State: ai.PatrolUpdateRunning, Summary: "Pulse can't read the record of this update right now."}, false
		}
		if found {
			record = current
		}
	}
	outdated := errors.Is(err, unified.ErrActionPlanDrift) && record.State == unified.ActionStateFailed
	return patrolUpdateRun(record, err, request.CheckOnly || record.Request.CapabilityName == hostPackageCheckCapability), outdated
}

func (i *patrolUpdateInstaller) plan(ctx context.Context, plan ai.PatrolUpdatePlan, request ai.PatrolUpdateRequest) (string, error) {
	registry, err := i.resources.buildRegistry(i.orgID)
	if err != nil {
		return "", err
	}
	status, target := i.status(newPatrolUpdateRegistry(registry), plan.ResourceID)
	if status.Gap != "" {
		return "", &patrolUpdateGapError{status.Gap}
	}
	if len(request.Contents) > 0 && !slices.Equal(request.Contents, status.Contents()) {
		// Something new came in, which may have gone wrong on another machine.
		return "", &patrolUpdateGapError{patrolUpdateNotDone(request.CheckOnly) + patrolUpdateListChanged}
	}
	if request.CheckOnly != (target.capability == hostPackageCheckCapability) {
		return "", &patrolUpdateGapError{patrolUpdateNotDone(request.CheckOnly) + patrolUpdateListChanged}
	}
	proposal := aicontracts.ActionProposal{ResourceID: target.resource.ID, CapabilityName: target.capability}
	broker := &patrolActionBroker{orgID: i.orgID, lifecycle: i.resources.ActionLifecycle, policy: i.policy}
	factors, _ := broker.planPolicyFactors(ctx, proposal, time.Now().UTC())
	planned, err := i.resources.ActionLifecycle().PlanWithOptions(ctx, i.orgID, unified.ActionRequest{
		RequestID:      request.ID,
		ResourceID:     target.resource.ID,
		CapabilityName: target.capability,
		Reason:         patrolUpdateReason(plan, time.Now()),
		RequestedBy:    patrolUpdateActor,
	}, actionlifecycle.PlanOptions{
		RequireOperatorSensitiveParams: true,
		Actor: unified.ActionActor{
			SubjectID: patrolUpdateActor, Kind: unified.ActionActorService,
			CredentialID: "service:patrol-update-schedule", OrgID: i.orgID,
		},
		Origin:        &unified.ActionOrigin{Surface: patrolUpdateOriginSurface},
		PolicyFactors: factors,
		TTL:           actionplanner.DefaultPatrolPlanTTL,
	})
	return planned.ActionID, err
}

// authorize is asked while the action service holds its admission lock, so
// nothing it checks can change before the update starts.
func (i *patrolUpdateInstaller) authorize(ctx context.Context, plan ai.PatrolUpdatePlan, record unified.ActionAuditRecord, now time.Time, request ai.PatrolUpdateRequest) (unified.ActionPolicyAuthorizationLease, string, error) {
	var none unified.ActionPolicyAuthorizationLease
	revoked := unified.ErrActionPolicyAuthorizationRevoked
	if !i.licensed() || request.Allowed == nil || !request.Allowed(now) || (i.open != nil && !i.open()) {
		return none, "", revoked
	}
	// The ID can belong to another machine by now, or another agent can answer
	// for it. The schedule was made for the one that was there.
	registry, err := i.resources.buildRegistry(i.orgID)
	if err != nil {
		return none, "", err
	}
	current, target := i.status(newPatrolUpdateRegistry(registry), plan.ResourceID)
	if target.resource.ID != record.Request.ResourceID || !plan.Machine.Same(current.Machine) {
		return none, "", revoked
	}
	// A plan can outlive the backup it was based on, including across a restart.
	if plan.BackupDays > 0 && record.Request.CapabilityName != hostPackageCheckCapability {
		if request.BackupGap == nil {
			return none, "", revoked
		}
		if gap := request.BackupGap(ctx, current, now); gap != "" {
			return none, "", fmt.Errorf("%w: %w", revoked, &patrolUpdateGapError{gap})
		}
	}
	snapshot, err := i.policy(ctx, i.orgID)
	if err != nil {
		return none, "", err
	}
	if snapshot.EmergencyStop {
		return none, "", revoked
	}
	resourceID, name := record.Request.ResourceID, record.Request.CapabilityName
	state, err := i.permitted(plan.ResourceID, resourceID, name, now)
	if err != nil {
		return none, "", err
	}
	capabilities, err := i.resources.ActionLifecycle().DeclaredCapabilities(ctx, i.orgID, resourceID)
	if err != nil {
		return none, "", err
	}
	capability, found := resourceCapabilityByName(capabilities, name)
	if !found || unified.NormalizeActionAutoAuthorizationClass(capability.AutoAuthorization) == unified.AutoAuthorizeNever {
		return none, "", revoked
	}
	expiresAt := now.Add(time.Minute)
	if planned := record.Plan.ExpiresAt; !planned.IsZero() && planned.Before(expiresAt) {
		expiresAt = planned
	}
	lease := unified.ActionPolicyAuthorizationLease{
		Version: 1, OrgID: i.orgID, ActionID: record.ID, ResourceID: resourceID, CapabilityName: name,
		PlanHash: record.Plan.PlanHash, CapabilityPolicyVersion: record.Plan.PolicyVersion,
		AutoAuthorization: unified.NormalizeActionAutoAuthorizationClass(capability.AutoAuthorization), ApprovalPolicy: capability.MinimumApprovalLevel,
		TenantPolicyVersion: policySnapshotVersion(snapshot), EffectiveAutonomyLevel: patrolUpdateAuthority, LicenseAllowsAutoFix: true,
		FullModeUnlocked: snapshot.FullModeUnlocked, ResourcePolicyVersion: resourcePolicyVersion(state),
		CapabilityNames: append([]string(nil), state.AutoRemediationPolicy.CapabilityNames...), Window: state.AutoRemediationPolicy.Window,
		IssuedAt: now.UTC(), ExpiresAt: expiresAt.UTC(),
	}
	lease.Digest = unified.ActionPolicyAuthorizationDigest(lease)
	return lease, patrolUpdateReason(plan, now), nil
}

func patrolUpdateReason(plan ai.PatrolUpdatePlan, now time.Time) string {
	if by, asked := plan.AskedBy(now); asked {
		if by == "" {
			by = "An administrator"
		}
		return by + " asked Patrol to update this now."
	}
	who := strings.TrimSpace(plan.CreatedBy)
	if who == "" {
		who = "An administrator"
	}
	return fmt.Sprintf("%s asked Patrol to keep this updated %s.", who, plan.Schedule())
}

type patrolUpdateGapError struct{ gap string }

func (e *patrolUpdateGapError) Error() string { return e.gap }

// patrolUpdateRun says what happened. Only a record that shows nothing was
// changed may be tried again without a person.
func patrolUpdateRun(record unified.ActionAuditRecord, err error, checkOnly bool) ai.PatrolUpdateRun {
	notDone := patrolUpdateNotDone(checkOnly)
	run := ai.PatrolUpdateRun{At: time.Now().UTC(), ActionID: record.ID}
	switch record.State {
	case unified.ActionStateExecuting:
		run.State, run.Summary = ai.PatrolUpdateRunning, "Installing updates."
		if record.Request.CapabilityName == hostPackageCheckCapability {
			run.Summary = "Looking for new updates."
		}
		return run
	case unified.ActionStateCompleted, unified.ActionStateFailed:
		if err != nil {
			break
		}
		result := unified.CanonicalActionResultV2(record)
		switch {
		case result.Execution.Status == unified.ActionExecutionNotRun:
			run.State, run.Summary = ai.PatrolUpdateSkipped, notDone+patrolUpdateRefusal(result.Execution.ReasonCode, result.Execution.Summary)
		case record.Request.CapabilityName == hostPackageUpdateCapability &&
			result.Execution.Status == unified.ActionExecutionInconclusive && result.Execution.ReasonCode != reasonPackagePartialEffect:
			// A missing receipt says nothing about what dpkg finished.
			run.State = ai.PatrolUpdateFailed
			run.Summary = "Patrol can't tell whether the updates finished. Check the package history on the machine before you let Patrol carry on."
		case result.Execution.Status != unified.ActionExecutionSucceeded:
			run.State, run.Summary = ai.PatrolUpdateFailed, result.Execution.Summary
			if record.Request.CapabilityName == hostPackageUpdateCapability {
				run.Summary = "Installing the updates failed partway. Check the machine: the Pulse agent's log there has the details."
			}
		case result.Verification.Status == unified.ActionVerificationContradicted:
			run.State, run.Summary = ai.PatrolUpdateFailed, "The update ran, but the check afterwards failed. "+result.Verification.Summary
		case result.Verification.ReasonCode == reasonPackageRecoveryRequired:
			run.State, run.Summary = ai.PatrolUpdateFailed, "The updates went in, but the package manager may need repair. Check the machine: the Pulse agent's log there has the details."
		default:
			run.State, run.Summary = ai.PatrolUpdateInstalled, "Updates installed."
			if record.Request.CapabilityName == hostPackageCheckCapability {
				run.State, run.Summary = ai.PatrolUpdateChecked, "Looked for new updates."
			}
			if record.Request.CapabilityName == dockerUpdateCapability {
				run.Summary = "Updated to the latest image."
			}
		}
		return run
	}
	run.State = ai.PatrolUpdateSkipped
	var gap *patrolUpdateGapError
	var refused *actionlifecycle.AvailabilityRefusedError
	switch {
	case errors.As(err, &gap):
		run.Summary = gap.gap
	case errors.As(err, &refused) && refused.Readiness.Reason != "":
		run.Summary = notDone + patrolUpdateRefusal(refused.Readiness.ReasonCode, refused.Readiness.Reason)
	case errors.Is(err, unified.ErrActionPolicyAuthorizationRevoked), errors.Is(err, unified.ErrActionEmergencyStop):
		run.Summary = notDone + "It was no longer allowed when it was about to start."
	default:
		log.Warn().Err(err).Str("action_id", record.ID).Msg("Patrol updates: not installed")
		run.Summary = notDone + "Something about it changed while Patrol was getting ready."
	}
	return run
}

const patrolUpdateListChanged = "The list of updates changed while Patrol was preparing them."

func patrolUpdateNotDone(checkOnly bool) string {
	if checkOnly {
		return "Patrol could not look for new updates. "
	}
	return "Not installed. "
}

// patrolUpdateRefusal says in plain words why a machine changed nothing. The
// reasons on record are written for a person who approves an action.
func patrolUpdateRefusal(reasonCode, recorded string) string {
	if cause := packageRefreshCause(reasonCode); cause != "" {
		return "The machine couldn't refresh its package lists. " + cause
	}
	switch reasonCode {
	case agentexec.ActionRefusalPackageIndexRefreshFailed:
		return "The machine couldn't refresh its package lists. The Pulse agent's log there has the details."
	case agentexec.ActionRefusalPackageInventoryChanged:
		return patrolUpdateListChanged
	case agentexec.ActionRefusalPackageManagerBusy:
		return "The Pulse agent was busy with other package work."
	case agentexec.ActionRefusalPackageInstallNotStarted:
		return aptInstallNotStarted
	case agentexec.ActionRefusalPackageManagerUnhealthy:
		return "Its package manager reports a problem, such as a half-installed package, that needs fixing first."
	case agentexec.ActionRefusalPackagePreflightTimedOut:
		return "The machine took too long to answer."
	case actionPreflightUnavailable:
		return "The Pulse agent on the machine did not answer in time."
	case agentexec.ActionRefusalPackagePreflightFailed:
		return "Its package manager couldn't work out what to install."
	}
	return strings.TrimSuffix(recorded, " Refresh the plan before approving it.")
}

// patrolUpdateRefusalPasses is true for a refusal that a moment can end.
func patrolUpdateRefusalPasses(reasonCode string) bool {
	switch reasonCode {
	case actionlifecycle.ReasonCodeCommandAgentDisconnected, actionPreflightUnavailable,
		agentexec.ActionRefusalPackagePreflightTimedOut, agentexec.ActionRefusalPackageManagerBusy,
		agentexec.ActionRefusalPackageInventoryChanged:
		return true
	}
	return false
}

type patrolUpdateView struct {
	Status ai.PatrolUpdateStatus `json:"status"`
	Plan   *ai.PatrolUpdatePlan  `json:"plan,omitempty"`
}

type patrolUpdateRequest struct {
	ResourceID  string   `json:"resource_id"`
	Days        []string `json:"days"`
	StartMinute int      `json:"start_minute"`
	EndMinute   int      `json:"end_minute"`
	Timezone    string   `json:"timezone"`
	BackupDays  int      `json:"backup_days"`
	Revision    uint64   `json:"revision"`
	// First is for the machine that gets updates before the others do.
	First bool `json:"first"`
	// CarryOn lets Patrol go on after it stopped, on the machine that is there now.
	CarryOn bool `json:"carry_on"`
}

// HandlePatrolUpdates reads and changes the schedule on which Patrol keeps one
// resource updated.
func (h *AISettingsHandler) HandlePatrolUpdates(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	patrol := h.patrolServiceForRequest(r)
	if patrol == nil || patrol.GetUpdatePlanStore() == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "patrol_updates_unavailable", "Patrol is unavailable")
		return
	}
	audit := func(event string, err error, detail string) {
		LogAuditEventForTenant(GetOrgID(r.Context()), event, auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, err == nil, detail)
	}
	resourceID := strings.TrimSpace(r.URL.Query().Get("resource_id"))
	switch r.Method {
	case http.MethodGet:
		if resourceID == "" {
			subjects, err := patrol.UpdateSubjects(r.Context())
			if err != nil {
				log.Error().Err(err).Msg("Patrol updates: resources unavailable")
				writeJSONError(w, http.StatusServiceUnavailable, "patrol_updates_unavailable", "Pulse can't read its resources right now.")
				return
			}
			stopped, untilRestart := h.patrolChangesStopped(GetOrgID(r.Context()))
			writePatrolObjectiveJSON(w, http.StatusOK, map[string]any{"resources": subjects, "stopped": stopped, "stopped_until_restart": untilRestart})
			return
		}
	case http.MethodPut:
		var request patrolUpdateRequest
		if err := decodePatrolObjectiveRequest(w, r, &request); err != nil {
			writeJSONError(w, http.StatusBadRequest, "patrol_updates_invalid", "Invalid request")
			return
		}
		resourceID = strings.TrimSpace(request.ResourceID)
		status, available := patrol.UpdateStatus(r.Context(), resourceID)
		switch {
		case !available:
			writeJSONError(w, http.StatusServiceUnavailable, "patrol_updates_unavailable", "Patrol is unavailable")
			return
		case status.Gap != "":
			writeJSONError(w, http.StatusUnprocessableEntity, "patrol_updates_not_possible", status.Gap)
			return
		case status.NeedsPro:
			WriteLicenseRequired(w, ai.FeatureAIAutoFix, "Installing updates on a schedule is part of Pulse Pro.")
			return
		case request.BackupDays > 0 && !status.Guest:
			writeJSONError(w, http.StatusUnprocessableEntity, "patrol_updates_invalid", "Pulse only knows about backups of Proxmox VMs and containers, so it can't require one here.")
			return
		}
		resourceID = status.ResourceID
		plan := ai.PatrolUpdatePlan{
			ResourceID: resourceID, Days: request.Days, StartMinute: request.StartMinute, EndMinute: request.EndMinute,
			Timezone: request.Timezone, BackupDays: request.BackupDays, Revision: request.Revision,
			CreatedBy: auth.GetUser(r.Context()), Machine: status.Machine, First: request.First, CarryOn: request.CarryOn,
		}
		saved, err := patrol.SaveUpdatePlan(plan, time.Now())
		detail := "Keep " + resourceID + " updated"
		if err == nil {
			detail += " " + saved.Schedule()
			if request.CarryOn {
				detail += ", and carry on"
			}
		}
		audit("patrol_updates_scheduled", err, detail)
		if err != nil {
			writePatrolUpdateError(w, err)
			return
		}
	case http.MethodPost:
		var request struct {
			ResourceID string `json:"resource_id"`
			Revision   uint64 `json:"revision"`
		}
		if err := decodePatrolObjectiveRequest(w, r, &request); err != nil {
			writeJSONError(w, http.StatusBadRequest, "patrol_updates_invalid", "Invalid request")
			return
		}
		resourceID = strings.TrimSpace(request.ResourceID)
		status, _ := patrol.UpdateStatus(r.Context(), resourceID)
		if status.NeedsPro {
			WriteLicenseRequired(w, ai.FeatureAIAutoFix, "Installing updates with Patrol is part of Pulse Pro.")
			return
		}
		if stopped, _ := h.patrolChangesStopped(GetOrgID(r.Context())); stopped {
			writeJSONError(w, http.StatusConflict, "patrol_changes_stopped", "Somebody stopped all changes. Allow them again first.")
			return
		}
		if status.ResourceID != "" {
			resourceID = status.ResourceID
		}
		err := patrol.UpdateNow(resourceID, auth.GetUser(r.Context()), request.Revision, time.Now())
		audit("patrol_updates_asked", err, "Update "+resourceID+" now")
		if err != nil {
			writePatrolUpdateError(w, err)
			return
		}
	case http.MethodDelete:
		if resourceID == "" {
			writeJSONError(w, http.StatusBadRequest, "patrol_updates_invalid", "A resource is required")
			return
		}
		err := patrol.DeleteUpdatePlan(r.Context(), resourceID)
		audit("patrol_updates_unscheduled", err, "Stop keeping "+resourceID+" updated")
		if err != nil {
			writePatrolUpdateError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		w.Header().Set("Allow", "GET, PUT, POST, DELETE")
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
		return
	}
	status, available := patrol.UpdateStatus(r.Context(), resourceID)
	if !available {
		writeJSONError(w, http.StatusServiceUnavailable, "patrol_updates_unavailable", "Patrol is unavailable")
		return
	}
	view := patrolUpdateView{Status: status}
	plan, found := patrol.GetUpdatePlanStore().Get(resourceID)
	if !found && status.ResourceID != "" {
		plan, found = patrol.GetUpdatePlanStore().Get(status.ResourceID)
	}
	if found {
		view.Plan = &plan
	}
	writePatrolObjectiveJSON(w, http.StatusOK, view)
}

func writePatrolUpdateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ai.ErrPatrolUpdatePlanInvalid):
		writeJSONError(w, http.StatusUnprocessableEntity, "patrol_updates_invalid", strings.TrimPrefix(err.Error(), ai.ErrPatrolUpdatePlanInvalid.Error()+": "))
	case errors.Is(err, ai.ErrPatrolUpdatePlanConflict):
		writeJSONError(w, http.StatusConflict, "patrol_updates_conflict", err.Error())
	default:
		log.Error().Err(err).Msg("Patrol update schedule could not be saved")
		writeJSONError(w, http.StatusInternalServerError, "patrol_updates_not_saved", "Pulse could not save that. Try again.")
	}
}
