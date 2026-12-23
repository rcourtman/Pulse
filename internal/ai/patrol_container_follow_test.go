package ai

import (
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
