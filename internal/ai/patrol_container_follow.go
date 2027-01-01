package ai

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/crypto"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

const (
	patrolContainerFollowInterval = time.Minute
	patrolContainerDocumentV1     = 1
)

// A Docker container that is recreated, as every image update does, comes back
// as a new resource. To the person who gave Patrol an instruction it is still
// the same container, so Patrol remembers its host and name and moves the
// instruction over.
type patrolContainerIdentity struct {
	ResourceID string `json:"resource_id"`
	HostID     string `json:"host_id"`
	Name       string `json:"name"`
}

type patrolContainerDocument struct {
	Version    int                       `json:"version"`
	Containers []patrolContainerIdentity `json:"containers"`
}

type patrolContainerFollower struct {
	mu       sync.Mutex
	nextLook time.Time
	known    map[string]patrolContainerIdentity
	file     *crypto.SealedFile
}

func newPatrolContainerFollower() *patrolContainerFollower {
	return &patrolContainerFollower{known: make(map[string]patrolContainerIdentity)}
}

func openPatrolContainerFollower(dataDir string) (*patrolContainerFollower, error) {
	document := patrolContainerDocument{Version: patrolContainerDocumentV1}
	file, err := crypto.OpenSealedFile(dataDir, "ai_patrol_containers.enc", &document)
	if err != nil {
		return nil, err
	}
	follower := newPatrolContainerFollower()
	follower.file = file
	for _, container := range document.Containers {
		follower.known[canonicalPatrolScopeToken(container.ResourceID)] = container
	}
	return follower, nil
}

func patrolContainerIdentityOf(resource unifiedresources.Resource) (patrolContainerIdentity, bool) {
	if resource.Type != unifiedresources.ResourceTypeAppContainer || resource.Docker == nil {
		return patrolContainerIdentity{}, false
	}
	identity := patrolContainerIdentity{
		ResourceID: resource.ID,
		HostID:     strings.TrimSpace(resource.Docker.HostSourceID),
		Name:       strings.TrimSpace(resource.Name),
	}
	return identity, identity.HostID != "" && identity.Name != ""
}

// moved updates what is known about the referenced containers and returns the
// ones that came back under a new ID, by their old ID.
func (f *patrolContainerFollower) moved(references []string, resources map[string]unifiedresources.Resource) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	next := make(map[string]patrolContainerIdentity, len(references))
	moved := make(map[string]string)
	for _, reference := range references {
		key := canonicalPatrolScopeToken(reference)
		if resource, present := resources[key]; present {
			if identity, ok := patrolContainerIdentityOf(resource); ok {
				next[key] = identity
			}
			continue
		}
		old, known := f.known[key]
		if !known {
			continue
		}
		next[key] = old
		var matches []string
		for _, resource := range resources {
			if identity, ok := patrolContainerIdentityOf(resource); ok && identity.HostID == old.HostID && identity.Name == old.Name {
				matches = append(matches, resource.ID)
			}
		}
		// Two containers with one name leave open which one was meant.
		if len(matches) == 1 {
			moved[reference] = matches[0]
			// An update that fails brings the old one back, maybe before the
			// next look.
			next[canonicalPatrolScopeToken(matches[0])] = patrolContainerIdentity{ResourceID: matches[0], HostID: old.HostID, Name: old.Name}
		}
	}
	f.keep(next)
	return moved
}

// remember learns a container without waiting for the next look. An update can
// replace it before that, and then nothing says which one it was.
func (f *patrolContainerFollower) remember(resource unifiedresources.Resource) {
	identity, ok := patrolContainerIdentityOf(resource)
	if !ok {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	next := maps.Clone(f.known)
	next[canonicalPatrolScopeToken(resource.ID)] = identity
	f.keep(next)
}

// forget ends the following of a container that is gone for good.
func (f *patrolContainerFollower) forget(resourceID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	next := maps.Clone(f.known)
	delete(next, canonicalPatrolScopeToken(resourceID))
	f.keep(next)
}

func (f *patrolContainerFollower) nameOf(resourceID string) string {
	if f == nil {
		return ""
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.known[canonicalPatrolScopeToken(resourceID)].Name
}

// keep saves what is known about the containers. The caller holds the lock.
func (f *patrolContainerFollower) keep(next map[string]patrolContainerIdentity) {
	if patrolContainersEqual(f.known, next) {
		return
	}
	document := patrolContainerDocument{Version: patrolContainerDocumentV1}
	for _, container := range next {
		document.Containers = append(document.Containers, container)
	}
	slices.SortFunc(document.Containers, func(a, b patrolContainerIdentity) int { return strings.Compare(a.ResourceID, b.ResourceID) })
	if err := f.file.Save(document); err != nil {
		log.Error().Err(err).Msg("Patrol: failed to remember the containers it looks after")
	}
	f.known = next
}

// PatrolChangeLocks holds what people set to never be changed automatically.
// The API layer provides it.
type PatrolChangeLocks interface {
	// Locked lists the resources that have such a lock.
	Locked() ([]string, error)
	// Carry puts the lock of one resource, if it has one, on another too.
	Carry(from, to string, now time.Time) error
}

func (p *PatrolService) SetChangeLocks(locks PatrolChangeLocks) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.changeLocks = locks
}

func patrolContainersEqual(a, b map[string]patrolContainerIdentity) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if other, found := b[key]; !found || other != value {
			return false
		}
	}
	return true
}

// rememberContainers is for resources that were just given to Patrol, or that
// Patrol is about to update.
func (p *PatrolService) rememberContainers(resourceIDs ...string) {
	p.mu.RLock()
	follower := p.containerFollower
	p.mu.RUnlock()
	if follower == nil || len(resourceIDs) == 0 {
		return
	}
	resources := p.watchResources()
	for _, id := range resourceIDs {
		if resource, found := resources[canonicalPatrolScopeToken(id)]; found {
			follower.remember(resource)
		}
	}
}

// followContainers moves instructions, app connections and update schedules to
// containers that were recreated, and keeps them locked if they were.
func (p *PatrolService) followContainers(now time.Time) {
	p.mu.RLock()
	follower, objectives, apps, updates, locks := p.containerFollower, p.objectiveStore, p.appStore, p.updatePlans, p.changeLocks
	p.mu.RUnlock()
	if follower == nil || objectives == nil {
		return
	}
	follower.mu.Lock()
	due := !patrolStillWaits(now, follower.nextLook, patrolContainerFollowInterval)
	if due {
		follower.nextLook = now.Add(patrolContainerFollowInterval)
	}
	follower.mu.Unlock()
	if !due {
		return
	}

	saved := objectives.List(true, now)
	var references []string
	for _, objective := range saved {
		references = append(references, objective.Scope.ResourceIDs...)
	}
	references = append(references, apps.resourceIDs()...)
	for _, plan := range updates.List() {
		references = append(references, plan.ResourceID)
	}
	var locked []string
	if locks != nil {
		var err error
		if locked, err = locks.Locked(); err != nil {
			// A schedule must not arrive without the lock that holds it back.
			log.Error().Err(err).Msg("Patrol: can't tell which containers are locked, so it follows none for now")
			return
		}
	}
	onlyLocked := make(map[string]bool)
	for _, id := range locked {
		if !slices.Contains(references, id) {
			onlyLocked[id] = true
		}
	}
	references = append(references, locked...)
	if len(references) == 0 {
		return
	}
	slices.Sort(references)
	references = slices.Compact(references)

	resources := p.watchResources()
	for from, to := range follower.moved(references, resources) {
		if locks != nil {
			if err := locks.Carry(from, to, now); err != nil {
				log.Error().Err(err).Msg("Patrol: failed to keep a recreated container locked")
				continue
			}
		}
		if onlyLocked[from] {
			// The old container keeps its lock in case it comes back. Carrying it
			// again would undo a person who lifts it from the new one.
			follower.forget(from)
			continue
		}
		p.moveInstructions(saved, from, to, now)
		p.moveLog(from, to)
		if err := updates.move(from, to); err != nil {
			log.Error().Err(err).Msg("Patrol: failed to move an update schedule to a recreated container")
		}
		p.moveUpdateFindings(from, to)
		p.resolveSettledUpdateFindings()
		if err := apps.move(from, to); err != nil {
			log.Error().Err(err).Msg("Patrol: failed to move an app connection to a recreated container")
			continue
		}
		p.appRuntime.forget(from)
	}
}

func (p *PatrolService) moveInstructions(objectives []PatrolObjective, from, to string, now time.Time) {
	store := p.GetObjectiveStore()
	for _, objective := range objectives {
		if !slices.Contains(objective.Scope.ResourceIDs, from) {
			continue
		}
		scope := slices.Clone(objective.Scope.ResourceIDs)
		scope[slices.Index(scope, from)] = to
		slices.Sort(scope)
		scope = slices.Compact(scope)
		current, found := store.Get(objective.ID, now)
		if !found || !slices.Equal(current.Scope.ResourceIDs, objective.Scope.ResourceIDs) {
			continue
		}
		updated, err := store.Update(objective.ID, UpdatePatrolObjectiveInput{ExpectedRevision: current.Revision, ResourceIDs: &scope, Actor: "patrol"}, now)
		if err != nil {
			log.Error().Err(err).Str("objective_id", objective.ID).Msg("Patrol: failed to move an instruction to a recreated container")
			continue
		}
		p.InstallWatch(updated, now)
	}
}
