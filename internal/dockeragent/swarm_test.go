package dockeragent

import (
	"context"
	"reflect"
	"testing"

	swarmtypes "github.com/moby/moby/api/types/swarm"
	systemtypes "github.com/moby/moby/api/types/system"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func TestServiceMode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		mode swarmtypes.ServiceMode
		want string
	}{
		{
			name: "global mode",
			mode: swarmtypes.ServiceMode{
				Global: &swarmtypes.GlobalService{},
			},
			want: "global",
		},
		{
			name: "replicated mode",
			mode: swarmtypes.ServiceMode{
				Replicated: &swarmtypes.ReplicatedService{},
			},
			want: "replicated",
		},
		{
			name: "replicated-job mode",
			mode: swarmtypes.ServiceMode{
				ReplicatedJob: &swarmtypes.ReplicatedJob{},
			},
			want: "replicated-job",
		},
		{
			name: "global-job mode",
			mode: swarmtypes.ServiceMode{
				GlobalJob: &swarmtypes.GlobalJob{},
			},
			want: "global-job",
		},
		{
			name: "empty mode returns empty string",
			mode: swarmtypes.ServiceMode{},
			want: "",
		},
		{
			name: "multiple modes set returns first match (global takes precedence)",
			mode: swarmtypes.ServiceMode{
				Global:     &swarmtypes.GlobalService{},
				Replicated: &swarmtypes.ReplicatedService{},
			},
			want: "global",
		},
		{
			name: "replicated-job takes precedence over global-job",
			mode: swarmtypes.ServiceMode{
				ReplicatedJob: &swarmtypes.ReplicatedJob{},
				GlobalJob:     &swarmtypes.GlobalJob{},
			},
			want: "replicated-job",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := serviceMode(tt.mode)
			if got != tt.want {
				t.Errorf("serviceMode() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildContainerIndex(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		containers []agentsdocker.Container
		wantKeys   []string
	}{
		{
			name:       "nil containers returns nil",
			containers: nil,
			wantKeys:   nil,
		},
		{
			name:       "empty containers returns nil",
			containers: []agentsdocker.Container{},
			wantKeys:   nil,
		},
		{
			name: "single container with long ID",
			containers: []agentsdocker.Container{
				{ID: "abcdef1234567890"},
			},
			wantKeys: []string{"abcdef1234567890", "abcdef123456"},
		},
		{
			name: "container with exactly 12 char ID",
			containers: []agentsdocker.Container{
				{ID: "abcdef123456"},
			},
			wantKeys: []string{"abcdef123456"},
		},
		{
			name: "container with short ID (less than 12)",
			containers: []agentsdocker.Container{
				{ID: "abc123"},
			},
			wantKeys: []string{"abc123"},
		},
		{
			name: "multiple containers",
			containers: []agentsdocker.Container{
				{ID: "container1234567890"},
				{ID: "another1234567890"},
			},
			wantKeys: []string{
				"container1234567890", "container123",
				"another1234567890", "another12345",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildContainerIndex(tt.containers)

			if tt.wantKeys == nil {
				if got != nil {
					t.Errorf("buildContainerIndex() = %v, want nil", got)
				}
				return
			}

			if got == nil {
				t.Fatal("buildContainerIndex() returned nil, want non-nil")
			}

			for _, key := range tt.wantKeys {
				if _, exists := got[key]; !exists {
					t.Errorf("buildContainerIndex() missing key %q", key)
				}
			}
		})
	}
}

func TestBuildContainerIndexPreservesData(t *testing.T) {
	t.Parallel()
	containers := []agentsdocker.Container{
		{
			ID:    "abcdef1234567890",
			Name:  "mycontainer",
			Image: "nginx:latest",
			State: "running",
		},
	}

	index := buildContainerIndex(containers)

	// Both full ID and short ID should return the same container
	fullContainer, ok := index["abcdef1234567890"]
	if !ok {
		t.Fatal("full ID not found in index")
	}

	shortContainer, ok := index["abcdef123456"]
	if !ok {
		t.Fatal("short ID not found in index")
	}

	if fullContainer.Name != "mycontainer" {
		t.Errorf("full ID container name = %q, want %q", fullContainer.Name, "mycontainer")
	}

	if shortContainer.Name != "mycontainer" {
		t.Errorf("short ID container name = %q, want %q", shortContainer.Name, "mycontainer")
	}

	if fullContainer.Image != shortContainer.Image {
		t.Error("full ID and short ID containers should be identical")
	}
}

func TestLookupContainer(t *testing.T) {
	t.Parallel()
	containers := []agentsdocker.Container{
		{ID: "abcdef1234567890abcd", Name: "container1"},
		{ID: "xyz1234567890xyz12", Name: "container2"},
	}
	index := buildContainerIndex(containers)

	tests := []struct {
		name      string
		index     map[string]agentsdocker.Container
		id        string
		wantName  string
		wantFound bool
	}{
		{
			name:      "nil index returns not found",
			index:     nil,
			id:        "abcdef1234567890",
			wantFound: false,
		},
		{
			name:      "empty index returns not found",
			index:     map[string]agentsdocker.Container{},
			id:        "abcdef1234567890",
			wantFound: false,
		},
		{
			name:      "full ID lookup",
			index:     index,
			id:        "abcdef1234567890abcd",
			wantName:  "container1",
			wantFound: true,
		},
		{
			name:      "short ID lookup (12 chars)",
			index:     index,
			id:        "abcdef123456",
			wantName:  "container1",
			wantFound: true,
		},
		{
			name:      "longer ID truncated to 12 for fallback",
			index:     index,
			id:        "abcdef12345600000000", // different suffix but same first 12
			wantName:  "container1",
			wantFound: true,
		},
		{
			name:      "ID not in index",
			index:     index,
			id:        "notfound1234567890",
			wantFound: false,
		},
		{
			name:      "very short ID not found",
			index:     index,
			id:        "abc",
			wantFound: false,
		},
		{
			name:      "second container by full ID",
			index:     index,
			id:        "xyz1234567890xyz12",
			wantName:  "container2",
			wantFound: true,
		},
		{
			name:      "second container by short ID",
			index:     index,
			id:        "xyz123456789",
			wantName:  "container2",
			wantFound: true,
		},
		{
			name:      "empty ID returns not found",
			index:     index,
			id:        "",
			wantFound: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := lookupContainer(tt.index, tt.id)

			if found != tt.wantFound {
				t.Errorf("lookupContainer() found = %v, want %v", found, tt.wantFound)
			}

			if tt.wantFound && got.Name != tt.wantName {
				t.Errorf("lookupContainer() name = %q, want %q", got.Name, tt.wantName)
			}
		})
	}
}

func TestCopyStringMap(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		source map[string]string
		want   map[string]string
	}{
		{
			name:   "nil map returns nil",
			source: nil,
			want:   nil,
		},
		{
			name:   "empty map returns nil",
			source: map[string]string{},
			want:   nil,
		},
		{
			name: "single entry",
			source: map[string]string{
				"key": "value",
			},
			want: map[string]string{
				"key": "value",
			},
		},
		{
			name: "multiple entries",
			source: map[string]string{
				"key1": "value1",
				"key2": "value2",
				"key3": "value3",
			},
			want: map[string]string{
				"key1": "value1",
				"key2": "value2",
				"key3": "value3",
			},
		},
		{
			name: "empty values",
			source: map[string]string{
				"key": "",
			},
			want: map[string]string{
				"key": "",
			},
		},
		{
			name: "special characters",
			source: map[string]string{
				"key/with/slashes": "value=with=equals",
				"com.docker.label": "test",
			},
			want: map[string]string{
				"key/with/slashes": "value=with=equals",
				"com.docker.label": "test",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := copyStringMap(tt.source)

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("copyStringMap() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCopyStringMapIsDeepCopy(t *testing.T) {
	t.Parallel()
	source := map[string]string{
		"key1": "value1",
		"key2": "value2",
	}

	copied := copyStringMap(source)

	// Modify source
	source["key1"] = "modified"
	source["key3"] = "new"

	// Copied map should be unchanged
	if copied["key1"] != "value1" {
		t.Error("modifying source changed the copy")
	}

	if _, exists := copied["key3"]; exists {
		t.Error("adding to source affected the copy")
	}

	// Modify copy
	copied["key2"] = "also modified"

	// Source should be unchanged (well, it was already modified, but check consistency)
	if source["key2"] != "value2" {
		t.Error("modifying copy changed the source")
	}
}

func TestSwarmTaskCountsRespectServiceIdentity(t *testing.T) {
	t.Parallel()
	// A name-only task can join the local service but cannot identify a manager service.
	spec := swarmtypes.ServiceSpec{Annotations: swarmtypes.Annotations{Name: "web"}}
	agent := &Agent{docker: &fakeDockerClient{
		serviceListFn: func(context.Context, dockerServiceListOptions) ([]swarmtypes.Service, error) {
			return []swarmtypes.Service{
				{ID: "web", Spec: spec, ServiceStatus: &swarmtypes.ServiceStatus{DesiredTasks: 9}},
				{Spec: spec},
			}, nil
		},
		taskListFn: func(context.Context, dockerTaskListOptions) ([]swarmtypes.Task, error) {
			return []swarmtypes.Task{
				{ServiceID: "web", DesiredState: swarmtypes.TaskStateRunning, Status: swarmtypes.TaskStatus{State: swarmtypes.TaskStateRunning}},
				{ServiceID: "web", DesiredState: swarmtypes.TaskStateRunning, Status: swarmtypes.TaskStatus{State: swarmtypes.TaskStateFailed}},
				{DesiredState: swarmtypes.TaskStateRunning},
			}, nil
		},
	}}

	services, tasks, err := agent.collectSwarmDataFromManager(t.Context(), systemtypes.Info{}, swarmScopeNode, false, nil, true, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []agentsdocker.Service{{ID: "web", Name: "web", DesiredTasks: 2, RunningTasks: 1, CompletedTasks: 1}}
	if !reflect.DeepEqual(services, want) {
		t.Fatalf("manager services = %+v, want %+v", services, want)
	}
	want[0].DesiredTasks = 3
	if local := deriveSwarmServicesFromData(tasks, nil); !reflect.DeepEqual(local, want) {
		t.Fatalf("inferred services = %+v, want %+v", local, want)
	}
}

// Docker keeps the stopped containers of earlier tasks after an update, a
// drain or a scale to zero. Counting them as wanted raised "2 of 4 running".
func TestSwarmTaskHistoryIsNotMissingTasks(t *testing.T) {
	t.Parallel()
	task := func(id, state string) agentsdocker.Container {
		return agentsdocker.Container{ID: id, State: state, Labels: map[string]string{
			"com.docker.swarm.service.id": "web", "com.docker.swarm.service.name": "web", "com.docker.swarm.task.id": id,
		}}
	}
	history := []agentsdocker.Container{task("old1", "exited"), task("old2", "dead")}
	info := systemtypes.Info{Swarm: swarmtypes.Info{NodeID: "node", LocalNodeState: swarmtypes.LocalNodeStateActive}}
	agent := &Agent{supportsSwarm: true, cfg: Config{IncludeServices: true, IncludeTasks: true}, docker: &fakeDockerClient{
		serviceListFn: func(context.Context, dockerServiceListOptions) ([]swarmtypes.Service, error) {
			return []swarmtypes.Service{{ID: "web", ServiceStatus: &swarmtypes.ServiceStatus{DesiredTasks: 2}}}, nil
		},
		taskListFn: func(context.Context, dockerTaskListOptions) ([]swarmtypes.Task, error) { return nil, nil },
	}}

	// Worker: two tasks replaced by an update, one running and one starting.
	worker := append([]agentsdocker.Container{task("new1", "running"), task("new2", "created")}, history...)
	services, tasks, _, _, _, _ := agent.collectSwarmData(t.Context(), info, worker)
	if len(tasks) != 2 || len(services) != 1 || services[0].DesiredTasks != 2 || services[0].RunningTasks != 1 {
		t.Fatalf("worker services = %+v, tasks = %+v, want one service with 1 of 2 running", services, tasks)
	}

	// Drained manager: no task is wanted on this node.
	info.Swarm.ControlAvailable = true
	services, tasks, _, _, _, _ = agent.collectSwarmData(t.Context(), info, history)
	if len(services) != 0 || len(tasks) != 0 {
		t.Fatalf("drained manager services = %+v, tasks = %+v, want none", services, tasks)
	}
}

func TestIsTaskCompletedState(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		state string
		want  bool
	}{
		// Completed states
		{name: "completed lowercase", state: "completed", want: true},
		{name: "completed uppercase", state: "COMPLETED", want: true},
		{name: "completed mixed case", state: "Completed", want: true},
		{name: "complete lowercase", state: "complete", want: true},
		{name: "complete uppercase", state: "COMPLETE", want: true},
		{name: "shutdown lowercase", state: "shutdown", want: true},
		{name: "shutdown uppercase", state: "SHUTDOWN", want: true},
		{name: "failed lowercase", state: "failed", want: true},
		{name: "failed uppercase", state: "FAILED", want: true},
		{name: "rejected lowercase", state: "rejected", want: true},
		{name: "rejected uppercase", state: "REJECTED", want: true},

		// Non-completed states
		{name: "running", state: "running", want: false},
		{name: "pending", state: "pending", want: false},
		{name: "starting", state: "starting", want: false},
		{name: "preparing", state: "preparing", want: false},
		{name: "ready", state: "ready", want: false},
		{name: "assigned", state: "assigned", want: false},
		{name: "accepted", state: "accepted", want: false},
		{name: "new", state: "new", want: false},
		{name: "allocated", state: "allocated", want: false},
		{name: "orphaned", state: "orphaned", want: false},
		{name: "remove", state: "remove", want: false},

		// Edge cases
		{name: "empty string", state: "", want: false},
		{name: "whitespace", state: "  ", want: false},
		{name: "unknown state", state: "unknown", want: false},
		{name: "partial match - fail", state: "fail", want: false},
		{name: "partial match - complete (as prefix)", state: "completing", want: false},
		{name: "with leading space", state: " completed", want: false},
		{name: "with trailing space", state: "completed ", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isTaskCompletedState(tt.state)
			if got != tt.want {
				t.Errorf("isTaskCompletedState(%q) = %v, want %v", tt.state, got, tt.want)
			}
		})
	}
}
