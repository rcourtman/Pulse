package dockeragent

import (
	"context"
	"testing"
	"time"

	swarmtypes "github.com/moby/moby/api/types/swarm"
	systemtypes "github.com/moby/moby/api/types/system"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog"
)

// swarmFixture answers like a manager does: the task list honours the
// desired-state, node and service filters.
func swarmFixture(leader bool, services []swarmtypes.Service, tasks []swarmtypes.Task) *Agent {
	return &Agent{
		logger:        zerolog.Nop(),
		supportsSwarm: true,
		cfg:           Config{SwarmScope: swarmScopeNode, IncludeServices: true, IncludeTasks: true},
		docker: &fakeDockerClient{
			nodeListFn: func(context.Context, dockerNodeListOptions) ([]swarmtypes.Node, error) {
				return []swarmtypes.Node{{
					ID:            "n1",
					Description:   swarmtypes.NodeDescription{Hostname: "manager-1"},
					ManagerStatus: &swarmtypes.ManagerStatus{Leader: leader},
				}}, nil
			},
			serviceListFn: func(context.Context, dockerServiceListOptions) ([]swarmtypes.Service, error) {
				return services, nil
			},
			taskListFn: func(_ context.Context, opts dockerTaskListOptions) ([]swarmtypes.Task, error) {
				matches := func(key, value string) bool {
					wanted := opts.Filters.toClientFilters()[key]
					return len(wanted) == 0 || wanted[value]
				}
				var result []swarmtypes.Task
				for _, task := range tasks {
					if matches("desired-state", string(task.DesiredState)) && matches("node", task.NodeID) && matches("service", task.ServiceID) {
						result = append(result, task)
					}
				}
				return result, nil
			},
		},
	}
}

func swarmService(id string, mode swarmtypes.ServiceMode, running, desired, completed uint64) swarmtypes.Service {
	return swarmtypes.Service{
		ID:            id,
		Spec:          swarmtypes.ServiceSpec{Annotations: swarmtypes.Annotations{Name: id}, Mode: mode},
		ServiceStatus: &swarmtypes.ServiceStatus{RunningTasks: running, DesiredTasks: desired, CompletedTasks: completed},
	}
}

func swarmTask(serviceID, nodeID string, desired, state swarmtypes.TaskState) swarmtypes.Task {
	return swarmtypes.Task{
		ID: serviceID + "-" + nodeID + "-" + string(state), ServiceID: serviceID, NodeID: nodeID, Slot: 1,
		DesiredState: desired, Status: swarmtypes.TaskStatus{State: state},
	}
}

func collectSwarmServiceCounts(agent *Agent) (map[string][3]int, []agentsdocker.Task) {
	info := systemtypes.Info{Swarm: swarmtypes.Info{NodeID: "n1", LocalNodeState: swarmtypes.LocalNodeStateActive, ControlAvailable: true}}
	services, tasks, _, _, _, _ := agent.collectSwarmData(context.Background(), info, nil)
	counts := make(map[string][3]int, len(services))
	for _, service := range services {
		counts[service.Name] = [3]int{service.RunningTasks, service.DesiredTasks, service.CompletedTasks}
	}
	return counts, tasks
}

func TestSwarmLeaderReportsServicesThatRunNowhere(t *testing.T) {
	replicated := swarmtypes.ServiceMode{Replicated: &swarmtypes.ReplicatedService{}}
	services := []swarmtypes.Service{
		swarmService("web", replicated, 1, 3, 0),
		swarmService("bad-image", replicated, 0, 2, 0),
		swarmService("no-node", replicated, 0, 2, 0),
		swarmService("scaled-down", replicated, 0, 0, 0),
	}
	tasks := []swarmtypes.Task{
		swarmTask("web", "n1", swarmtypes.TaskStateRunning, swarmtypes.TaskStateRunning),
		swarmTask("bad-image", "n1", swarmtypes.TaskStateShutdown, swarmtypes.TaskStateRejected),
		swarmTask("no-node", "", swarmtypes.TaskStateRunning, swarmtypes.TaskStatePending),
	}

	counts, reported := collectSwarmServiceCounts(swarmFixture(true, services, tasks))
	want := map[string][3]int{"web": {1, 3, 0}, "bad-image": {0, 2, 0}, "no-node": {0, 2, 0}, "scaled-down": {0, 0, 0}}
	if len(counts) != len(want) {
		t.Fatalf("leader reported %v, want %v", counts, want)
	}
	for name, count := range want {
		if counts[name] != count {
			t.Errorf("%s running/desired/completed = %v, want %v", name, counts[name], count)
		}
	}
	if len(reported) != 1 || reported[0].NodeName != "manager-1" {
		t.Errorf("tasks = %+v, want this node's one task with its node named", reported)
	}

	// Another manager keeps to its own node, or each would raise every alert.
	counts, _ = collectSwarmServiceCounts(swarmFixture(false, services, tasks))
	if len(counts) != 1 || counts["web"] != [3]int{1, 1, 0} {
		t.Errorf("other manager reported %v, want only web 1 of 1", counts)
	}
}

func TestSwarmJobCountsIncludeFinishedTasks(t *testing.T) {
	number := func(n uint64) *uint64 { return &n }
	job := func(concurrent, total uint64) swarmtypes.ServiceMode {
		return swarmtypes.ServiceMode{ReplicatedJob: &swarmtypes.ReplicatedJob{MaxConcurrent: number(concurrent), TotalCompletions: number(total)}}
	}
	global := swarmtypes.ServiceMode{GlobalJob: &swarmtypes.GlobalJob{}}
	// Counts as `docker service ls` shows them, from ServiceStatus.
	counts, tasks := collectSwarmServiceCounts(swarmFixture(true, []swarmtypes.Service{
		swarmService("finished", job(1, 3), 0, 1, 3),
		swarmService("first-of-four", job(1, 4), 1, 1, 0),
		swarmService("last-one-failing", job(1, 4), 0, 1, 3),
		swarmService("global-finished", global, 0, 0, 2),
		swarmService("global-one-failing", global, 0, 1, 1),
	}, []swarmtypes.Task{
		swarmTask("finished", "n1", swarmtypes.TaskStateComplete, swarmtypes.TaskStateComplete),
		swarmTask("first-of-four", "n1", swarmtypes.TaskStateComplete, swarmtypes.TaskStateRunning),
	}))
	want := map[string][3]int{
		"finished": {0, 3, 3}, "first-of-four": {1, 1, 0}, "last-one-failing": {0, 4, 3},
		"global-finished": {0, 2, 2}, "global-one-failing": {0, 2, 1},
	}
	for name, count := range want {
		if counts[name] != count {
			t.Errorf("%s running/desired/completed = %v, want %v", name, counts[name], count)
		}
	}
	if len(tasks) != 1 || tasks[0].ServiceName != "first-of-four" {
		t.Errorf("tasks = %+v, want only the job task that still runs", tasks)
	}
}

func TestSwarmOneShotTasksThatFinishedAreNotMissing(t *testing.T) {
	oneShot := func(id string, condition swarmtypes.RestartPolicyCondition) swarmtypes.Service {
		service := swarmService(id, swarmtypes.ServiceMode{Replicated: &swarmtypes.ReplicatedService{}}, 0, 1, 0)
		service.Spec.TaskTemplate.RestartPolicy = &swarmtypes.RestartPolicy{Condition: condition}
		return service
	}
	older := swarmTask("failed-last", "n1", swarmtypes.TaskStateShutdown, swarmtypes.TaskStateComplete)
	older.CreatedAt = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	newer := swarmTask("failed-last", "n1", swarmtypes.TaskStateShutdown, swarmtypes.TaskStateFailed)
	newer.CreatedAt = older.CreatedAt.Add(time.Hour)

	counts, _ := collectSwarmServiceCounts(swarmFixture(true, []swarmtypes.Service{
		oneShot("cron", swarmtypes.RestartPolicyConditionNone),
		oneShot("failed-last", swarmtypes.RestartPolicyConditionOnFailure),
		oneShot("always", swarmtypes.RestartPolicyConditionAny),
	}, []swarmtypes.Task{
		swarmTask("cron", "n1", swarmtypes.TaskStateShutdown, swarmtypes.TaskStateComplete),
		older, newer,
		swarmTask("always", "n1", swarmtypes.TaskStateShutdown, swarmtypes.TaskStateComplete),
	}))
	want := map[string][3]int{"cron": {0, 0, 1}, "failed-last": {0, 1, 0}, "always": {0, 1, 0}}
	for name, count := range want {
		if counts[name] != count {
			t.Errorf("%s running/desired/completed = %v, want %v", name, counts[name], count)
		}
	}
}

// A worker has no manager API, so its services come from its containers. Swarm
// leaves the containers of earlier tasks behind, up to five a slot by default.
func TestSwarmWorkerIgnoresContainersOfEarlierTasks(t *testing.T) {
	container := func(id, service, state string) agentsdocker.Container {
		return agentsdocker.Container{ID: id, State: state, Labels: map[string]string{
			"com.docker.swarm.service.id": service, "com.docker.swarm.service.name": service, "com.docker.swarm.task.id": "task-" + id,
		}}
	}
	agent := &Agent{logger: zerolog.Nop(), supportsSwarm: true, hostName: "worker-1", cfg: Config{IncludeServices: true, IncludeTasks: true}}
	info := systemtypes.Info{Swarm: swarmtypes.Info{NodeID: "w1", LocalNodeState: swarmtypes.LocalNodeStateActive}}
	services, tasks, _, _, _, _ := agent.collectSwarmData(context.Background(), info, []agentsdocker.Container{
		container("a", "web", "exited"), container("b", "web", "exited"),
		container("d", "web", "running"), container("e", "one-shot", "exited"),
	})
	if len(services) != 1 || services[0].Name != "web" || services[0].RunningTasks != 1 || services[0].DesiredTasks != 1 {
		t.Errorf("services = %+v, want web 1 of 1", services)
	}
	if len(tasks) != 1 || tasks[0].ID != "task-d" || tasks[0].NodeName != "worker-1" {
		t.Errorf("tasks = %+v, want the running one", tasks)
	}
}

// A container that could not start stays behind as "created". It counts as a
// missing task until the next one takes its place.
func TestWorkerCountsOnlyTheNewestUnstartedContainerOfASlot(t *testing.T) {
	now := time.Now()
	container := func(id, slot, state string, age time.Duration) agentsdocker.Container {
		return agentsdocker.Container{ID: id, State: state, CreatedAt: now.Add(-age), Labels: map[string]string{
			"com.docker.swarm.service.id": "web", "com.docker.swarm.service.name": "web",
			"com.docker.swarm.task.id": id, "com.docker.swarm.task.name": "web." + slot + "." + id,
		}}
	}
	tasks := deriveSwarmTasksFromContainers([]agentsdocker.Container{
		container("a", "1", "created", 3*time.Minute),
		container("b", "1", "created", 2*time.Minute),
		container("c", "1", "running", time.Minute),
		container("d", "2", "created", 2*time.Minute),
		container("e", "2", "created", time.Minute),
	}, systemtypes.Info{})
	services := deriveSwarmServicesFromData(tasks, nil)
	if len(services) != 1 || services[0].RunningTasks != 1 || services[0].DesiredTasks != 2 {
		t.Fatalf("services = %+v, want 1 of 2 running", services)
	}
}
