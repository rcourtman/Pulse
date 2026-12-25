package dockeragent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

// Agents up to v6.11.0 keep no record of an update, so one that was cut off can
// only be told from what it left on the host.
func TestRecoverUpdatesCutOffInAnAgentWithoutRecords(t *testing.T) {
	swap(t, &leftoverSettleDelay, 0)
	stamp := time.Date(2026, 1, 2, 4, 5, 6, 0, time.Local)
	at := func(offset time.Duration) string { return stamp.Add(offset).UTC().Format(time.RFC3339Nano) }
	backupName := func(at time.Time) string { return "app" + backupContainerMarker + at.Format("20060102_150405") }

	container := func(id, name, state, img string) containertypes.InspectResponse {
		return containertypes.InspectResponse{
			ID: id, Name: "/" + name, Image: img, Created: at(-time.Hour),
			Config:     &containertypes.Config{Image: "app:1"},
			HostConfig: &containertypes.HostConfig{RestartPolicy: containertypes.RestartPolicy{Name: containertypes.RestartPolicyAlways}},
			State: &containertypes.State{
				Status: containertypes.ContainerState(state), Running: state == "running",
				StartedAt: at(-time.Hour), FinishedAt: at(-200 * time.Millisecond),
			},
		}
	}
	backup := func(change ...func(*containertypes.InspectResponse)) containertypes.InspectResponse {
		c := container("old", backupName(stamp), "exited", "sha256:old")
		for _, f := range change {
			f(&c)
		}
		return c
	}
	replacement := func(state string, change ...func(*containertypes.InspectResponse)) containertypes.InspectResponse {
		c := container("new", "app", state, "sha256:new")
		c.Created = at(300 * time.Millisecond)
		if state == "created" {
			c.State.StartedAt, c.State.FinishedAt = "0001-01-01T00:00:00Z", "0001-01-01T00:00:00Z"
		}
		for _, f := range change {
			f(&c)
		}
		return c
	}
	event := func(id, name string, action events.Action) events.Message {
		return events.Message{Action: action, Actor: events.Actor{ID: id, Attributes: map[string]string{"name": name}}}
	}
	data := func(source string) func(*containertypes.InspectResponse) {
		return func(c *containertypes.InspectResponse) {
			c.Mounts = []containertypes.MountPoint{{Source: source, Destination: "/data", RW: true}}
		}
	}
	other := func(source string, created time.Duration) containertypes.InspectResponse {
		c := container("other", "app2", "running", "sha256:new")
		c.Created = at(created)
		data(source)(&c)
		return c
	}
	stopped := event("old", "app", events.ActionStop)
	renamed := event("old", backupName(stamp), events.ActionRename)
	restored := []string{"rename old app", "policy old always", "start old"}
	replaced := append([]string{"remove new"}, restored...)

	for _, tc := range []struct {
		name       string
		containers []containertypes.InspectResponse
		events     []events.Message
		eventsErr  error
		want       []string
	}{
		{
			name:       "cut off after the rename",
			containers: []containertypes.InspectResponse{backup()},
			events:     []events.Message{stopped, renamed},
			want:       restored,
		},
		{
			name:       "cut off before the replacement started",
			containers: []containertypes.InspectResponse{backup(), replacement("created")},
			events:     []events.Message{stopped, renamed, event("new", "app", events.ActionCreate)},
			want:       replaced,
		},
		{
			name:       "replacement never started and the event log is gone",
			containers: []containertypes.InspectResponse{backup(), replacement("created")},
			want:       replaced,
		},
		{
			name:       "someone runs the service under another name on the same data",
			containers: []containertypes.InspectResponse{backup(data("/srv/app")), other("/srv/app", time.Minute)},
			events:     []events.Message{stopped, renamed, event("other", "app2", events.ActionStart)},
		},
		{
			name:       "newer container with data of its own",
			containers: []containertypes.InspectResponse{backup(data("/srv/app")), other("/srv/other", time.Minute)},
			events:     []events.Message{stopped, renamed, event("other", "app2", events.ActionStart)},
			want:       restored,
		},
		{
			name:       "container that shared the data before the update",
			containers: []containertypes.InspectResponse{backup(data("/srv/app")), other("/srv/app", -time.Minute)},
			events:     []events.Message{stopped, renamed},
			want:       restored,
		},
		{
			name: "Podman 4 shows a replacement that ran as created after the host restarted",
			containers: []containertypes.InspectResponse{
				backup(), replacement("created", func(c *containertypes.InspectResponse) { c.State.StartedAt = at(time.Second) }),
			},
		},
		{
			name:       "replacement removed on purpose after the update",
			containers: []containertypes.InspectResponse{backup()},
			events: []events.Message{
				renamed, event("new", "app", events.ActionCreate), event("new", "app", events.ActionStart), event("new", "app", events.ActionDestroy),
			},
		},
		{
			name:       "name free but the event log does not reach back",
			containers: []containertypes.InspectResponse{backup()},
			events:     []events.Message{event("other", "db", events.ActionStart)},
		},
		{
			name:       "name free and the event log cannot be read",
			containers: []containertypes.InspectResponse{backup()},
			eventsErr:  errdefs.ErrPermissionDenied,
		},
		{
			name:       "update finished",
			containers: []containertypes.InspectResponse{backup(), replacement("running")},
			events:     []events.Message{renamed},
		},
		{
			name:       "replacement ran and was stopped",
			containers: []containertypes.InspectResponse{backup(), replacement("exited")},
			events:     []events.Message{renamed},
		},
		{
			name: "container was not running before the update",
			containers: []containertypes.InspectResponse{
				backup(func(c *containertypes.InspectResponse) { c.State.FinishedAt = at(-time.Minute) }), replacement("created"),
			},
			events: []events.Message{renamed},
		},
		{
			name: "backup was started and stopped by someone",
			containers: []containertypes.InspectResponse{backup(func(c *containertypes.InspectResponse) {
				c.State.StartedAt, c.State.FinishedAt = at(time.Minute), at(2*time.Minute)
			})},
			events: []events.Message{renamed},
		},
		{
			name:       "backup runs",
			containers: []containertypes.InspectResponse{backup(func(c *containertypes.InspectResponse) { c.State.Running, c.State.Status = true, "running" })},
			events:     []events.Message{renamed},
		},
		{
			name:       "name does not carry a backup time",
			containers: []containertypes.InspectResponse{backup(func(c *containertypes.InspectResponse) { c.Name = "/app" + backupContainerMarker + "keep" })},
			events:     []events.Message{renamed},
		},
		{
			name: "swarm task",
			containers: []containertypes.InspectResponse{backup(func(c *containertypes.InspectResponse) {
				c.Config.Labels = map[string]string{"com.docker.swarm.task.id": "t1"}
			})},
			events: []events.Message{renamed},
		},
		{
			name: "someone created a container of their own with the name",
			containers: []containertypes.InspectResponse{
				backup(), replacement("created", func(c *containertypes.InspectResponse) { c.Config.Image = "other:1" }),
			},
			events: []events.Message{renamed},
		},
		{
			name: "container created long after the update",
			containers: []containertypes.InspectResponse{
				backup(), replacement("created", func(c *containertypes.InspectResponse) { c.Created = at(time.Hour) }),
			},
		},
		{
			name: "only the newest of two backups",
			containers: []containertypes.InspectResponse{
				backup(func(c *containertypes.InspectResponse) {
					c.ID, c.Name = "older", "/"+backupName(stamp.Add(-10*time.Minute))
					c.State.FinishedAt = at(-10*time.Minute - time.Second)
				}),
				backup(),
			},
			events: []events.Message{
				event("older", backupName(stamp.Add(-10*time.Minute)), events.ActionRename), event("old", "app", events.ActionStart), stopped, renamed,
			},
			want: restored,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			agent := &Agent{cfg: Config{StateDir: t.TempDir()}, logger: zerolog.Nop(), docker: &fakeDockerClient{
				containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
					var list []containertypes.Summary
					for _, c := range tc.containers {
						created, err := time.Parse(time.RFC3339Nano, c.Created)
						if err != nil {
							t.Error(err)
						}
						list = append(list, containertypes.Summary{ID: c.ID, Names: []string{c.Name}, State: c.State.Status, Created: created.Unix()})
					}
					return list, nil
				},
				containerEventsFn: func(context.Context, time.Time) ([]events.Message, error) { return tc.events, tc.eventsErr },
				imageInspectWithRawFn: func(context.Context, string) (image.InspectResponse, []byte, error) {
					return image.InspectResponse{ID: "sha256:new"}, nil, nil
				},
				containerInspectFn: func(_ context.Context, ref string) (containertypes.InspectResponse, error) {
					for _, c := range tc.containers {
						if c.ID == ref || strings.TrimPrefix(c.Name, "/") == ref {
							return c, nil
						}
					}
					return containertypes.InspectResponse{}, errdefs.ErrNotFound
				},
				containerRemoveFn: func(_ context.Context, id string, opts dockerContainerRemoveOptions) error {
					if opts.RemoveVolumes {
						t.Error("volumes would be deleted")
					}
					calls = append(calls, "remove "+id)
					return nil
				},
				containerRenameFn: func(_ context.Context, id, name string) error {
					calls = append(calls, "rename "+id+" "+name)
					return nil
				},
				setRestartPolicyFn: func(_ context.Context, id string, policy containertypes.RestartPolicy) error {
					calls = append(calls, "policy "+id+" "+string(policy.Name))
					return nil
				},
				containerStartFn: func(_ context.Context, id string, _ dockerContainerStartOptions) error {
					calls = append(calls, "start "+id)
					return nil
				},
			}}

			agent.RecoverInterruptedUpdates(context.Background())
			if !slices.Equal(calls, tc.want) {
				t.Fatalf("calls = %q, want %q", calls, tc.want)
			}
			calls = nil
			agent.RecoverInterruptedUpdates(context.Background())
			if len(calls) != 0 {
				t.Fatalf("looked at the same leftovers again: %q", calls)
			}
		})
	}
}

// The daemon may not answer yet when the agent starts.
func TestLeftoversAreCheckedOnceTheDaemonAnswers(t *testing.T) {
	lists := 0
	agent := &Agent{cfg: Config{StateDir: t.TempDir()}, logger: zerolog.Nop(), docker: &fakeDockerClient{
		containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
			if lists++; lists == 1 {
				return nil, errdefs.ErrInvalidArgument
			}
			return nil, nil
		},
	}}
	for range 3 {
		agent.RecoverInterruptedUpdates(context.Background())
	}
	if lists != 2 {
		t.Fatalf("listed %d times, want a retry after the failure and none after the answer", lists)
	}
}

// Replacing itself restarts the agent, which would break off a container update.
func TestContainerUpdateAndSelfUpdateExcludeEachOther(t *testing.T) {
	stopErr := errors.New("stop here")
	for _, updatingItself := range []bool{false, true} {
		maintenance := &sync.RWMutex{}
		if updatingItself {
			maintenance.Lock()
		}
		stops := 0
		agent := &Agent{cfg: Config{Maintenance: maintenance}, logger: zerolog.Nop(), docker: updatableContainer(func() error {
			stops++
			if maintenance.TryLock() {
				t.Error("the agent could have restarted during the update")
			}
			return stopErr
		})}
		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if updatingItself {
			if stops != 0 || result.ReasonCode != agentexec.ActionRefusalTargetPreconditionFailed || result.Error != errAgentUpdatingItself.Error() {
				t.Fatalf("stops = %d, result = %+v; want a refusal before any change", stops, result)
			}
			continue
		}
		if stops == 0 {
			t.Fatalf("the update did not run: %+v", result)
		}
		if !maintenance.TryLock() {
			t.Fatal("the agent can no longer update itself")
		}
	}
}

// updatableContainer is a running container with a newer image to update to.
func updatableContainer(stop func() error) *fakeDockerClient {
	return &fakeDockerClient{
		containerListFunc:     emptyContainerList,
		containerInspectFn:    func(context.Context, string) (containertypes.InspectResponse, error) { return baseInspect(), nil },
		imageInspectWithRawFn: updateTestImage,
		imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("{}")), nil
		},
		containerStopFn: func(context.Context, string, dockerContainerStopOptions) error { return stop() },
	}
}

// Podman reads its event log only until the end time, so asking up to now can
// lose the latest events, and with them the proof that a name was used.
func TestContainerEventsLeavesTheDaemonTimeToReadItsLog(t *testing.T) {
	var until string
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		until = r.URL.Query().Get("until")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"Type":"container","Action":"rename","Actor":{"ID":"old","Attributes":{"name":"b"}}}`+"\n"+
			`{"Type":"container","Action":"create","Actor":{"ID":"new","Attributes":{"name":"app"}}}`+"\n")
	}))
	defer daemon.Close()
	cli, err := newMobyDockerClient(client.WithHost("tcp://"+daemon.Listener.Addr().String()), client.WithAPIVersion("1.44"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	messages, err := cli.ContainerEvents(context.Background(), now.Add(-time.Minute))
	if err != nil || len(messages) != 2 || messages[0].Action != events.ActionRename || messages[1].Actor.ID != "new" {
		t.Fatalf("messages = %+v, error = %v", messages, err)
	}
	seconds, _, _ := strings.Cut(until, ".")
	end, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil || end <= now.Unix() {
		t.Fatalf("until = %q, want a time after %d", until, now.Unix())
	}
}

// Leftovers have no record, so the runner must look for them without one.
func TestWatchInterruptedUpdatesFindsLeftoversWithoutARecord(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	listed := false
	stateDir := t.TempDir()
	agent := &Agent{cfg: Config{StateDir: stateDir}, logger: zerolog.Nop(), docker: &fakeDockerClient{
		containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
			listed = true
			cancel()
			return nil, nil
		},
	}}
	WatchInterruptedUpdates(ctx, agent, "docker", stateDir, &agent.logger)
	if !listed {
		t.Fatal("the runner never looked for leftovers")
	}
}
