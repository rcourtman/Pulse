package ai

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func dockerContainerForFollow(id, host, name string) unifiedresources.Resource {
	return unifiedresources.Resource{
		ID: id, Name: name, Type: unifiedresources.ResourceTypeAppContainer, Status: unifiedresources.StatusOnline,
		Docker: &unifiedresources.DockerData{HostSourceID: host, ContainerID: id},
	}
}

func byIDForFollow(resources ...unifiedresources.Resource) map[string]unifiedresources.Resource {
	result := make(map[string]unifiedresources.Resource)
	for _, resource := range resources {
		result[canonicalPatrolScopeToken(resource.ID)] = resource
	}
	return result
}

func TestPatrolInstructionFollowsARecreatedContainer(t *testing.T) {
	h := newWatchHarness(t)
	h.resource = dockerContainerForFollow("radarr-1", "nas", "radarr")
	objective := h.watch("Tell me if it stops running")
	h.check(objective)

	h.resource = dockerContainerForFollow("radarr-2", "nas", "radarr")
	h.now = h.now.Add(6 * time.Minute)
	h.patrol.sweepObjectives(h.now, false)

	moved, found := h.store.Get(objective.ID, h.now)
	if !found || len(moved.Scope.ResourceIDs) != 1 || moved.Scope.ResourceIDs[0] != "radarr-2" {
		t.Fatalf("instruction did not follow the container: %+v", moved.Scope)
	}
	if reading := h.check(moved); reading.State != PatrolWatchOK {
		t.Fatalf("watch after the move: %+v", reading)
	}
	if open := h.open(); len(open) != 0 {
		t.Fatalf("a recreated container was reported as a problem: %+v", open[0])
	}
}

func TestPatrolContainerFollowerOnlyFollowsTheSameContainer(t *testing.T) {
	old := dockerContainerForFollow("a", "nas", "radarr")
	for name, now := range map[string]map[string]unifiedresources.Resource{
		"gone":         byIDForFollow(),
		"other host":   byIDForFollow(dockerContainerForFollow("b", "pi", "radarr")),
		"other name":   byIDForFollow(dockerContainerForFollow("b", "nas", "sonarr")),
		"two of them":  byIDForFollow(dockerContainerForFollow("b", "nas", "radarr"), dockerContainerForFollow("c", "nas", "radarr")),
		"never missed": byIDForFollow(old, dockerContainerForFollow("b", "nas", "radarr")),
	} {
		follower := newPatrolContainerFollower()
		follower.moved([]string{"a"}, byIDForFollow(old))
		if moved := follower.moved([]string{"a"}, now); len(moved) != 0 {
			t.Errorf("%s: moved %v", name, moved)
		}
	}
}

func TestPatrolContainerFollowerSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	follower, err := openPatrolContainerFollower(dir)
	if err != nil {
		t.Fatal(err)
	}
	follower.moved([]string{"a"}, byIDForFollow(dockerContainerForFollow("a", "nas", "radarr")))
	reopened, err := openPatrolContainerFollower(dir)
	if err != nil {
		t.Fatal(err)
	}
	if moved := reopened.moved([]string{"a"}, byIDForFollow(dockerContainerForFollow("b", "nas", "radarr"))); moved["a"] != "b" {
		t.Fatalf("moved = %v", moved)
	}
}

func TestPatrolAppConnectionMovesWithItsContainer(t *testing.T) {
	store := NewInMemoryPatrolAppStore()
	if err := store.change(func(apps map[string]PatrolAppConnection) error {
		apps["a"] = PatrolAppConnection{ResourceID: "a"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.move("a", "b"); err != nil {
		t.Fatal(err)
	}
	if _, found := store.Get("a"); found {
		t.Fatal("the old container kept the connection")
	}
	if connection, found := store.Get("b"); !found || connection.ResourceID != "b" {
		t.Fatalf("connection = %+v, %v", connection, found)
	}
}

// Right after its update a container is gone for a moment, and comes back under
// another ID. The log still has to say which one it was, and lead there.
func TestPatrolUpdateLogFollowsItsContainer(t *testing.T) {
	h := newUpdateHarness(t, func(p *PatrolUpdatePlan) { p.ResourceID = "radarr-1" })
	h.resource = dockerContainerForFollow("radarr-1", "nas", "radarr")
	h.patrol.followContainers(h.now)
	install := h.installer.run
	h.installer.run = func(request PatrolUpdateRequest) PatrolUpdateRun {
		h.resource = dockerContainerForFollow("other", "nas", "sonarr")
		return install(request)
	}
	h.sweep(0)
	if entry := h.patrol.Log()[0]; entry.Name != "radarr" || entry.ResourceID != "radarr-1" {
		t.Fatalf("while it is gone: %+v", entry)
	}
	h.resource = dockerContainerForFollow("radarr-2", "nas", "radarr")
	h.patrol.followContainers(h.now.Add(2 * patrolContainerFollowInterval))
	if entry := h.patrol.Log()[0]; entry.ResourceID != "radarr-2" {
		t.Fatalf("once it is back: %+v", entry)
	}
}

func TestPatrolKeepsAScheduleWhoseContainerIsReplacedBeforeTheNextLook(t *testing.T) {
	h := newUpdateHarness(t, func(p *PatrolUpdatePlan) { p.ResourceID = "radarr-1" })
	h.resource = dockerContainerForFollow("radarr-1", "nas", "radarr")
	// The last look was a moment ago, before anybody saved the schedule.
	h.patrol.followContainers(h.now)
	h.patrol.containerFollower.known = map[string]patrolContainerIdentity{}
	plan := h.plans.List()[0]
	if _, err := h.patrol.SaveUpdatePlan(plan, h.now); err != nil {
		t.Fatal(err)
	}
	h.resource = dockerContainerForFollow("radarr-2", "nas", "radarr")
	h.patrol.followContainers(h.now.Add(patrolContainerFollowInterval))
	if plans := h.patrol.GetUpdatePlanStore().List(); len(plans) != 1 || plans[0].ResourceID != "radarr-2" {
		t.Fatalf("plans = %+v", plans)
	}
}

func TestPatrolNamesAContainerWhileItIsBeingReplaced(t *testing.T) {
	h := newUpdateHarness(t, func(p *PatrolUpdatePlan) { p.ResourceID = "radarr-1" })
	h.resource = dockerContainerForFollow("radarr-1", "nas", "radarr")
	h.patrol.rememberContainers("radarr-1")
	h.resource = dockerContainerForFollow("other", "nas", "sonarr")
	h.installer.status = PatrolUpdateStatus{Gap: PatrolUpdateGone}
	h.patrol.SetUpdateInstaller(h.installer)
	h.patrol.updatesFrom = time.Time{}
	look := func(updated time.Duration) PatrolUpdateSubject {
		if err := h.plans.record("radarr-1", func(p *PatrolUpdatePlan) {
			p.LastRun = &PatrolUpdateRun{At: time.Now().Add(-updated), State: PatrolUpdateInstalled}
		}); err != nil {
			t.Fatal(err)
		}
		subjects, err := h.patrol.UpdateSubjects(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		at := slices.IndexFunc(subjects, func(s PatrolUpdateSubject) bool { return s.ResourceID == "radarr-1" })
		return subjects[at]
	}
	if subject := look(time.Minute); subject.Name != "radarr" || !subject.Status.Passing || !strings.Contains(subject.Status.Gap, "waiting for it") {
		t.Fatalf("right after its update: %+v", subject)
	}
	if subject := look(24 * time.Hour); subject.Name != "radarr" || subject.Status.Passing || subject.Status.Gap != PatrolUpdateGone {
		t.Fatalf("a day later: %+v", subject)
	}
}

type fakeChangeLocks struct {
	locked map[string]bool
	err    error
}

func (l *fakeChangeLocks) Locked() ([]string, error) {
	return slices.Collect(maps.Keys(l.locked)), l.err
}

func (l *fakeChangeLocks) Carry(from, to string, _ time.Time) error {
	if l.locked[from] {
		l.locked[to] = true
	}
	return l.err
}

// Somebody locked a container and then updated it by hand. Its schedule comes
// along, so the lock that holds the schedule back has to as well.
func TestPatrolKeepsARecreatedContainerLocked(t *testing.T) {
	h := newUpdateHarness(t, func(p *PatrolUpdatePlan) { p.ResourceID = "radarr-1" })
	h.resource = dockerContainerForFollow("radarr-1", "nas", "radarr")
	locks := &fakeChangeLocks{locked: map[string]bool{"radarr-1": true}}
	h.patrol.SetChangeLocks(locks)
	look := func() string {
		h.now = h.now.Add(patrolContainerFollowInterval)
		h.patrol.followContainers(h.now)
		return h.plans.List()[0].ResourceID
	}
	look()

	h.resource = dockerContainerForFollow("radarr-2", "nas", "radarr")
	locks.err = errors.New("disk full")
	if on := look(); on != "radarr-1" {
		t.Fatalf("the schedule went to %s without its lock", on)
	}
	locks.err = nil
	if on := look(); on != "radarr-2" || !locks.locked["radarr-2"] {
		t.Fatalf("schedule on %s, locks %v", on, locks.locked)
	}
}

func TestPatrolFollowsALockOnItsOwnOnce(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.resource = dockerContainerForFollow("postgres-1", "nas", "postgres")
	locks := &fakeChangeLocks{locked: map[string]bool{"postgres-1": true}}
	h.patrol.SetChangeLocks(locks)
	look := func() {
		h.now = h.now.Add(patrolContainerFollowInterval)
		h.patrol.followContainers(h.now)
	}
	look()
	h.resource = dockerContainerForFollow("postgres-2", "nas", "postgres")
	look()
	if !locks.locked["postgres-2"] {
		t.Fatal("the recreated container lost its lock")
	}
	delete(locks.locked, "postgres-2")
	look()
	if locks.locked["postgres-2"] {
		t.Fatal("a lock that somebody lifted came back")
	}
	if !locks.locked["postgres-1"] {
		t.Fatal("the old container lost its lock, and an update that is rolled back brings it back")
	}
}

// A new image that turns out unhealthy is there for a moment, and then the
// container it replaced comes back.
func TestPatrolInstructionSurvivesAnUpdateThatIsRolledBack(t *testing.T) {
	h := newWatchHarness(t)
	h.resource = dockerContainerForFollow("radarr-1", "nas", "radarr")
	objective := h.watch("Tell me if it stops running")
	for _, id := range []string{"radarr-1", "radarr-2", "radarr-1"} {
		h.resource = dockerContainerForFollow(id, "nas", "radarr")
		h.now = h.now.Add(patrolContainerFollowInterval)
		h.patrol.followContainers(h.now)
		if now, _ := h.store.Get(objective.ID, h.now); now.Scope.ResourceIDs[0] != id {
			t.Fatalf("the instruction is on %v, the container is %s", now.Scope.ResourceIDs, id)
		}
	}
}

// Recreating a container by hand after its update failed doesn't let Patrol
// carry on, so somebody still has to see that it stopped.
func TestPatrolStoppedUpdatesStayVisibleOnARecreatedContainer(t *testing.T) {
	h := newUpdateHarness(t, func(p *PatrolUpdatePlan) { p.ResourceID = "radarr-1" })
	h.resource = dockerContainerForFollow("radarr-1", "nas", "radarr")
	h.installer.run = func(PatrolUpdateRequest) PatrolUpdateRun {
		return PatrolUpdateRun{State: PatrolUpdateFailed, Summary: "The new image did not start."}
	}
	h.sweep(0)
	h.resource = dockerContainerForFollow("radarr-2", "nas", "radarr")
	h.patrol.followContainers(h.now.Add(patrolContainerFollowInterval))
	plan := h.plans.List()[0]
	if plan.ResourceID != "radarr-2" || !plan.Stopped {
		t.Fatalf("plan = %+v", plan)
	}
	if open := h.open(); len(open) != 1 || open[0].ResourceID != "radarr-2" || len(h.findings) != 1 {
		t.Fatalf("open findings = %+v, notified %d times", open, len(h.findings))
	}
	plan.CarryOn = true
	if _, err := h.patrol.SaveUpdatePlan(plan, h.now); err != nil {
		t.Fatal(err)
	}
	if open := h.open(); len(open) != 0 {
		t.Fatalf("still open after carrying on: %+v", open[0])
	}
}
