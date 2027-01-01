package unifiedresources

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// swarmTwoManagerSnapshot builds a snapshot where two swarm managers report
// the same cluster-scoped objects (service, nodes, secret, config). The
// managers' service views differ slightly (manager-2 lags one running task),
// so an alternating dedupe winner would flip the service status between
// online and warning in addition to re-parenting the swarm node resources.
func swarmTwoManagerSnapshot(m1LastSeen, m2LastSeen time.Time, flipOrder bool) models.StateSnapshot {
	swarmInfo := func(nodeID string) *models.DockerSwarmInfo {
		return &models.DockerSwarmInfo{
			NodeID:           nodeID,
			NodeRole:         "manager",
			LocalState:       "active",
			ControlAvailable: true,
			ClusterID:        "swarm-cluster-1",
			ClusterName:      "prod-swarm",
		}
	}
	nodes := []models.DockerNode{
		{ID: "node-m1", Hostname: "manager-1", Role: "manager", State: "ready", ManagerReachability: "reachable", EngineVersion: "27.0.1"},
		{ID: "node-m2", Hostname: "manager-2", Role: "manager", State: "ready", ManagerReachability: "reachable", EngineVersion: "27.0.1"},
	}
	secrets := []models.DockerSecret{{ID: "secret-1", Name: "db-password"}}
	configs := []models.DockerConfig{{ID: "config-1", Name: "app-config"}}

	serviceSeenByM1 := models.DockerService{
		ID:           "svc-1",
		Name:         "web",
		Image:        "nginx:1.27",
		Mode:         "replicated",
		DesiredTasks: 3,
		RunningTasks: 3,
	}
	serviceSeenByM2 := serviceSeenByM1
	serviceSeenByM2.RunningTasks = 2

	m1 := models.DockerHost{
		ID:       "dockerhost-m1",
		AgentID:  "agent-m1",
		Hostname: "manager-1",
		Status:   "online",
		LastSeen: m1LastSeen,
		Swarm:    swarmInfo("node-m1"),
		Services: []models.DockerService{serviceSeenByM1},
		Nodes:    nodes,
		Secrets:  secrets,
		Configs:  configs,
	}
	m2 := models.DockerHost{
		ID:       "dockerhost-m2",
		AgentID:  "agent-m2",
		Hostname: "manager-2",
		Status:   "online",
		LastSeen: m2LastSeen,
		Swarm:    swarmInfo("node-m2"),
		Services: []models.DockerService{serviceSeenByM2},
		Nodes:    nodes,
		Secrets:  secrets,
		Configs:  configs,
	}

	hosts := []models.DockerHost{m1, m2}
	if flipOrder {
		hosts = []models.DockerHost{m2, m1}
	}
	return models.StateSnapshot{DockerHosts: hosts}
}

// Every state update rebuilds the registry from scratch, and in a
// multi-manager swarm the reporting hosts' LastSeen ordering flips between
// polls. The cluster-scoped dedupe winner must not track that jitter: an
// alternating winner re-parents the swarm node resources and flips the
// service status with the managers' slightly divergent views, writing
// phantom resource_changes rows on every poll.
func TestSwarmClusterScopedDedupe_NoChangeEmissionAcrossLastSeenJitter(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 7, 8, 10, 0, 0, 0, time.UTC)

	build := func(m1LastSeen, m2LastSeen time.Time, flipOrder bool) []Resource {
		rr := NewRegistry(nil)
		rr.IngestSnapshot(swarmTwoManagerSnapshot(m1LastSeen, m2LastSeen, flipOrder))
		return rr.List()
	}

	previous := build(base, base.Add(2*time.Second), false)
	if len(previous) == 0 {
		t.Fatal("expected resources from swarm snapshot, got none")
	}

	for poll := 1; poll <= 6; poll++ {
		offset := time.Duration(poll) * 10 * time.Second
		m1Seen := base.Add(offset)
		m2Seen := base.Add(offset + 2*time.Second)
		flip := poll%2 == 1
		if flip {
			// Alternate which manager reported most recently, well inside
			// the docker stale threshold, and flip snapshot host order too.
			m1Seen, m2Seen = m2Seen, m1Seen
		}
		current := build(m1Seen, m2Seen, flip)

		beforeByID := make(map[string]Resource, len(previous))
		for _, resource := range previous {
			beforeByID[resource.ID] = resource
		}
		afterByID := make(map[string]Resource, len(current))
		for _, resource := range current {
			afterByID[resource.ID] = resource
		}
		union := make(map[string]struct{}, len(beforeByID)+len(afterByID))
		for id := range beforeByID {
			union[id] = struct{}{}
		}
		for id := range afterByID {
			union[id] = struct{}{}
		}

		for id := range union {
			before, beforeOK := beforeByID[id]
			after, afterOK := afterByID[id]
			var beforeResource, afterResource *Resource
			if beforeOK {
				beforeResource = &before
			}
			if afterOK {
				afterResource = &after
			}
			change := buildResourceChangePtr(beforeResource, afterResource, base.Add(offset), nil, SourcePulseDiff, "")
			if change != nil {
				t.Fatalf("poll %d: unexpected %s change for %s: from=%q to=%q reason=%q",
					poll, change.Kind, id, change.From, change.To, change.Reason)
			}
		}
		previous = current
	}
}

func TestPreferDockerSwarmHost(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 7, 8, 10, 0, 0, 0, time.UTC)
	threshold := 120 * time.Second

	host := func(id string, lastSeen time.Time, controlAvailable bool) models.DockerHost {
		return models.DockerHost{
			ID:       id,
			LastSeen: lastSeen,
			Swarm:    &models.DockerSwarmInfo{ClusterID: "swarm-cluster-1", ControlAvailable: controlAvailable},
		}
	}

	manager := host("host-b", base, true)
	fresherWorker := host("host-a", base.Add(60*time.Second), false)
	if !preferDockerSwarmHost(manager, fresherWorker, threshold) {
		t.Error("control-available manager should beat a fresher worker")
	}
	if preferDockerSwarmHost(fresherWorker, manager, threshold) {
		t.Error("fresher worker should not beat a control-available manager")
	}

	// Freshness jitter inside the stale threshold must not decide: the
	// lowest host ID wins from either direction.
	a := host("host-a", base, true)
	bFresher := host("host-b", base.Add(30*time.Second), true)
	if !preferDockerSwarmHost(a, bFresher, threshold) {
		t.Error("lowest host ID should win when freshness jitter is inside the stale threshold")
	}
	if preferDockerSwarmHost(bFresher, a, threshold) {
		t.Error("higher host ID should lose when freshness jitter is inside the stale threshold")
	}

	// Once the gap exceeds the stale threshold the fresher host wins even
	// with the higher ID: the other manager has genuinely gone quiet.
	bWellFresher := host("host-b", base.Add(threshold+time.Second), true)
	if !preferDockerSwarmHost(bWellFresher, a, threshold) {
		t.Error("host beyond the stale threshold should lose to the fresher host")
	}
	if preferDockerSwarmHost(a, bWellFresher, threshold) {
		t.Error("stale host should not beat a host fresher by more than the stale threshold")
	}
}

// The leader's agent counts a service across the cluster, other agents only on
// their own node, so the leader's count is the one to show.
func TestSwarmServiceUsesLeaderCounts(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name       string
		leaderSeen time.Time
		want       ResourceStatus
	}{
		{name: "leader reporting", leaderSeen: now, want: StatusWarning},
		{name: "leader gone quiet", leaderSeen: now.Add(-time.Hour), want: StatusOnline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := swarmTwoManagerSnapshot(now, tc.leaderSeen, false)
			for i := range snapshot.DockerHosts {
				nodes := append([]models.DockerNode(nil), snapshot.DockerHosts[i].Nodes...)
				nodes[1].Leader = true
				snapshot.DockerHosts[i].Nodes = nodes
			}
			rr := NewRegistry(nil)
			rr.IngestSnapshot(snapshot)
			for _, resource := range rr.List() {
				if resource.Type == ResourceTypeDockerService && resource.Status != tc.want {
					t.Errorf("service status = %q (%d of %d), want %q", resource.Status, resource.Docker.RunningTasks, resource.Docker.DesiredTasks, tc.want)
				}
			}
		})
	}
}

// Docker does not tell a worker which cluster it is in. Its node and services
// are still the ones the manager lists.
func TestSwarmWorkerSharesItsManagersCluster(t *testing.T) {
	now := time.Now().UTC()
	snapshot := swarmTwoManagerSnapshot(now, now, false)
	worker := models.DockerNode{ID: "node-w1", Hostname: "worker-1", Role: "worker", State: "ready", Availability: "drain", EngineVersion: "27.0.1"}
	for i := range snapshot.DockerHosts {
		snapshot.DockerHosts[i].Nodes = append(append([]models.DockerNode(nil), snapshot.DockerHosts[i].Nodes...), worker)
	}
	ownView := worker
	ownView.State, ownView.Availability = "active", ""
	snapshot.DockerHosts = append(snapshot.DockerHosts, models.DockerHost{
		ID: "dockerhost-a-w1", AgentID: "agent-w1", Hostname: "worker-1", Status: "online", LastSeen: now,
		Swarm:    &models.DockerSwarmInfo{NodeID: "node-w1", NodeRole: "worker", LocalState: "active"},
		Nodes:    []models.DockerNode{ownView},
		Services: []models.DockerService{{ID: "svc-1", Name: "web", Image: "nginx:1.27", DesiredTasks: 1, RunningTasks: 1}},
	})

	rr := NewRegistry(nil)
	rr.IngestSnapshot(snapshot)
	var nodes, services int
	for _, resource := range rr.List() {
		switch resource.Type {
		case ResourceTypeDockerSwarmNode:
			nodes++
			if resource.Docker.NodeID == "node-w1" && resource.Docker.Availability != "drain" {
				t.Errorf("worker availability = %q, want the manager's drain", resource.Docker.Availability)
			}
		case ResourceTypeDockerService:
			services++
			if resource.Docker.DesiredTasks != 3 {
				t.Errorf("service desired = %d, want the manager's 3", resource.Docker.DesiredTasks)
			}
		}
	}
	if nodes != 3 || services != 1 {
		t.Errorf("got %d nodes and %d services, want 3 and 1", nodes, services)
	}
	if snapshot.DockerHosts[2].Swarm.ClusterID != "" {
		t.Error("ingest changed the caller's snapshot")
	}
}

func TestStatusFromDockerServiceFinishedTasks(t *testing.T) {
	for _, tc := range []struct {
		name    string
		service models.DockerService
		want    ResourceStatus
	}{
		{"job finished", models.DockerService{Mode: "replicated-job", DesiredTasks: 3, CompletedTasks: 3}, StatusOnline},
		{"global job finished", models.DockerService{Mode: "global-job", CompletedTasks: 1}, StatusOnline},
		{"job part failed", models.DockerService{Mode: "replicated-job", DesiredTasks: 4, CompletedTasks: 3}, StatusWarning},
		{"job failed", models.DockerService{Mode: "replicated-job", DesiredTasks: 2}, StatusOffline},
		{"one-shot finished", models.DockerService{Mode: "replicated", CompletedTasks: 1}, StatusOnline},
		{"scaled to 0", models.DockerService{Mode: "replicated"}, StatusUnknown},
	} {
		if got := statusFromDockerService(tc.service); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
}
