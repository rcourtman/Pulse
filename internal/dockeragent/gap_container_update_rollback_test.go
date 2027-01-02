package dockeragent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

const (
	gapOriginalID    = "container1"
	gapReplacementID = "replacement1"
	gapNewImage      = "sha256:new0000000000"
)

// gapDaemon is a small in-memory container daemon. It keeps the state each call
// leaves behind, so a test can look at what the user ends up with instead of at
// the calls that led there.
type gapDaemon struct {
	mu         sync.Mutex
	containers map[string]*containertypes.InspectResponse
	// fail refuses a call such as "rename app" or "start replacement1".
	fail map[string]error
	// before runs ahead of a call, without the lock.
	before map[string]func()
}

func newGapDaemon(running bool, policy containertypes.RestartPolicyMode) *gapDaemon {
	original := baseInspect()
	original.State = &containertypes.State{Status: containertypes.StateExited, StartedAt: "2026-01-02T03:04:05Z", FinishedAt: "2026-01-02T03:10:05Z"}
	if running {
		original.State = &containertypes.State{Status: containertypes.StateRunning, Running: true, StartedAt: "2026-01-02T03:04:05Z"}
	}
	original.HostConfig.RestartPolicy.Name = policy
	return &gapDaemon{
		containers: map[string]*containertypes.InspectResponse{original.ID: &original},
		fail:       map[string]error{},
		before:     map[string]func(){},
	}
}

func (d *gapDaemon) find(ref string) (*containertypes.InspectResponse, error) {
	for id, c := range d.containers {
		if id == ref || strings.TrimPrefix(c.Name, "/") == ref {
			return c, nil
		}
	}
	return nil, errdefs.ErrNotFound
}

// call runs one daemon operation on a container.
func (d *gapDaemon) call(name, ref string, change func(*containertypes.InspectResponse) error) error {
	if hook := d.before[name]; hook != nil {
		hook()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.fail[name]; err != nil {
		return err
	}
	c, err := d.find(ref)
	if err != nil {
		return err
	}
	return change(c)
}

func copyInspect(c *containertypes.InspectResponse) containertypes.InspectResponse {
	out := *c
	state, host := *c.State, *c.HostConfig
	out.State, out.HostConfig = &state, &host
	return out
}

func (d *gapDaemon) edit(t *testing.T, ref string, change func(*containertypes.InspectResponse)) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	c, err := d.find(ref)
	if err != nil {
		t.Fatalf("container %s: %v", ref, err)
	}
	change(c)
}

func (d *gapDaemon) get(ref string) (containertypes.InspectResponse, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c, err := d.find(ref)
	if err != nil {
		return containertypes.InspectResponse{}, false
	}
	return copyInspect(c), true
}

func (d *gapDaemon) clone() *gapDaemon {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := &gapDaemon{containers: map[string]*containertypes.InspectResponse{}, fail: map[string]error{}, before: map[string]func(){}}
	for id, c := range d.containers {
		dup := copyInspect(c)
		out.containers[id] = &dup
	}
	return out
}

func (d *gapDaemon) client() *fakeDockerClient {
	return &fakeDockerClient{
		containerListFunc:     emptyContainerList,
		imageInspectWithRawFn: updateTestImage,
		imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("{}")), nil
		},
		containerInspectFn: func(_ context.Context, ref string) (containertypes.InspectResponse, error) {
			var out containertypes.InspectResponse
			err := d.call("inspect "+ref, ref, func(c *containertypes.InspectResponse) error {
				out = copyInspect(c)
				return nil
			})
			return out, err
		},
		containerStopFn: func(_ context.Context, id string, _ dockerContainerStopOptions) error {
			return d.call("stop "+id, id, func(c *containertypes.InspectResponse) error {
				c.State.Running, c.State.Status = false, containertypes.StateExited
				c.State.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
				return nil
			})
		},
		containerRenameFn: func(_ context.Context, id, name string) error {
			return d.call("rename "+name, id, func(c *containertypes.InspectResponse) error {
				if _, err := d.find(name); err == nil {
					return errdefs.ErrConflict
				}
				c.Name = "/" + name
				return nil
			})
		},
		setRestartPolicyFn: func(_ context.Context, id string, policy containertypes.RestartPolicy) error {
			return d.call("policy "+id, id, func(c *containertypes.InspectResponse) error {
				c.HostConfig.RestartPolicy = policy
				return nil
			})
		},
		containerCreateFn: func(_ context.Context, config *containertypes.Config, _ *containertypes.HostConfig, _ *network.NetworkingConfig, _ *v1.Platform, name string) (containertypes.CreateResponse, error) {
			if hook := d.before["create"]; hook != nil {
				hook()
			}
			d.mu.Lock()
			defer d.mu.Unlock()
			if err := d.fail["create"]; err != nil {
				return containertypes.CreateResponse{}, err
			}
			if _, err := d.find(name); err == nil {
				return containertypes.CreateResponse{}, errdefs.ErrConflict
			}
			d.containers[gapReplacementID] = &containertypes.InspectResponse{
				ID: gapReplacementID, Name: "/" + name, Image: gapNewImage, Config: config,
				HostConfig: &containertypes.HostConfig{},
				State:      &containertypes.State{Status: containertypes.StateCreated},
			}
			return containertypes.CreateResponse{ID: gapReplacementID}, nil
		},
		containerStartFn: func(_ context.Context, id string, _ dockerContainerStartOptions) error {
			return d.call("start "+id, id, func(c *containertypes.InspectResponse) error {
				c.State.Running, c.State.Status = true, containertypes.StateRunning
				c.State.StartedAt = "2026-01-02T04:00:00Z"
				return nil
			})
		},
		containerRemoveFn: func(_ context.Context, id string, _ dockerContainerRemoveOptions) error {
			return d.call("remove "+id, id, func(c *containertypes.InspectResponse) error {
				delete(d.containers, c.ID)
				return nil
			})
		},
	}
}

func (d *gapDaemon) agent(stateDir string) *Agent {
	return &Agent{cfg: Config{StateDir: stateDir}, logger: zerolog.Nop(), docker: d.client(), newTimerFn: immediateTimer}
}

// requireOriginal checks that the user has the container from before the update:
// its own name, state and restart policy, and no replacement beside it.
func (d *gapDaemon) requireOriginal(t *testing.T, running bool, policy containertypes.RestartPolicyMode) {
	t.Helper()
	app, ok := d.get("app")
	if !ok || app.ID != gapOriginalID || app.State.Running != running || app.HostConfig.RestartPolicy.Name != policy {
		t.Fatalf("container app = id %q state %+v policy %+v, want the original with running=%v policy=%q", app.ID, app.State, app.HostConfig, running, policy)
	}
	if _, left := d.get(gapReplacementID); left {
		t.Fatal("the failed replacement was left behind")
	}
}

func readGapRecord(a *Agent) (record updateRecord, err error) {
	data, err := os.ReadFile(a.updateRecordPath(gapOriginalID))
	if err != nil {
		return record, err
	}
	return record, json.Unmarshal(data, &record)
}

// An update that fails at any point after the stop must hand the user the exact
// container they had. A container that was stopped on purpose must not come up,
// and one with the policy "always" must still come back after a host restart.
func TestGapFailedUpdateLeavesTheOriginalAsItWas(t *testing.T) {
	swap(t, &sleepFn, func(time.Duration) {})
	for _, tc := range []struct {
		name    string
		fail    string
		running bool
	}{
		{"running, create refused", "create", true},
		{"running, replacement does not start", "start " + gapReplacementID, true},
		{"stopped, create refused", "create", false},
		{"stopped, replacement cannot be read", "inspect " + gapReplacementID, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			daemon := newGapDaemon(tc.running, containertypes.RestartPolicyAlways)
			daemon.fail[tc.fail] = errors.New("refused by the daemon")
			result := daemon.agent(t.TempDir()).updateContainerWithProgress(context.Background(), "app", nil)
			if result.Success || !result.RollbackAttempted || !result.RolledBack {
				t.Fatalf("result = %+v, want a failed update that was rolled back", result)
			}
			daemon.requireOriginal(t, tc.running, containertypes.RestartPolicyAlways)
		})
	}
}

// When putting the old container back fails too, the user must be told so, and
// the agent must finish the job once the daemon cooperates again. Otherwise the
// service stays down until someone notices.
func TestGapFailedRollbackIsReportedAndFinishedLater(t *testing.T) {
	swap(t, &sleepFn, func(time.Duration) {})
	for _, step := range []string{"remove " + gapReplacementID, "rename app", "start " + gapOriginalID} {
		t.Run(step, func(t *testing.T) {
			daemon := newGapDaemon(true, containertypes.RestartPolicyAlways)
			broken := errors.New("the daemon is not well")

			// This step alone is enough to leave the user without what they had.
			alone := newGapDaemon(true, containertypes.RestartPolicyAlways)
			alone.fail["start "+gapReplacementID] = broken
			alone.fail[step] = broken
			if result := alone.agent(t.TempDir()).updateContainerWithProgress(context.Background(), gapOriginalID, nil); !result.RollbackAttempted || result.RolledBack {
				t.Errorf("result = %+v, want a rollback that is reported as not done", result)
			}

			daemon.fail["start "+gapReplacementID] = broken
			daemon.fail["start "+gapOriginalID] = broken
			daemon.fail[step] = broken
			agent := daemon.agent(t.TempDir())

			result := agent.updateContainerWithProgress(context.Background(), gapOriginalID, nil)
			if result.Success || !result.RollbackAttempted || result.RolledBack {
				t.Fatalf("result = %+v, want a rollback that is reported as not done", result)
			}

			daemon.fail = map[string]error{}
			agent.RecoverInterruptedUpdates(context.Background())
			daemon.requireOriginal(t, true, containertypes.RestartPolicyAlways)
		})
	}
}

// The agent or the host can go down at any point of an update. What is on disk
// at that moment must be enough for the next start to bring the service back.
func TestGapUpdateCutOffHalfwayIsUndoneByTheNextAgent(t *testing.T) {
	swap(t, &sleepFn, func(time.Duration) {})
	for _, step := range []string{"create", "start " + gapReplacementID} {
		t.Run(step, func(t *testing.T) {
			daemon := newGapDaemon(true, containertypes.RestartPolicyAlways)
			stateDir := t.TempDir()
			agent := daemon.agent(stateDir)
			checked := false
			daemon.before[step] = func() {
				// Everything up to here has happened, nothing after it will.
				checked = true
				frozen := daemon.clone()
				next := frozen.agent(stateDir)
				next.leftoversChecked.Store(true) // only the record may be used
				record, err := readGapRecord(agent)
				if err != nil {
					t.Errorf("no usable update record at %q: %v", step, err)
					return
				}
				defer func() {
					if err := agent.saveUpdateRecord(record); err != nil {
						t.Error(err)
					}
				}()
				next.RecoverInterruptedUpdates(context.Background())
				frozen.requireOriginal(t, true, containertypes.RestartPolicyAlways)
			}
			if result := agent.updateContainerWithProgress(context.Background(), gapOriginalID, nil); !result.Success {
				t.Fatalf("update failed: %s", result.Error)
			}
			agent.asyncWG.Wait()
			if !checked {
				t.Fatalf("the update never reached %q", step)
			}
			if _, err := readGapRecord(agent); err == nil {
				t.Fatal("a finished update left a record that a later start would act on")
			}
		})
	}
}

// Five minutes after an update the old container is deleted. If the new one has
// died or turned unhealthy by then, the old one is the user's only way back.
func TestGapOldContainerIsKeptWhenTheNewOneFailsLater(t *testing.T) {
	swap(t, &sleepFn, func(time.Duration) {})
	for _, tc := range []struct {
		name   string
		change func(*containertypes.InspectResponse)
		kept   bool
	}{
		{"healthy", func(c *containertypes.InspectResponse) {
			c.State.Health = &containertypes.Health{Status: containertypes.Healthy}
		}, false},
		{"stopped", func(c *containertypes.InspectResponse) { c.State.Running = false }, true},
		{"restarting", func(c *containertypes.InspectResponse) { c.State.Restarting = true }, true},
		{"unhealthy", func(c *containertypes.InspectResponse) {
			c.State.Health = &containertypes.Health{Status: containertypes.Unhealthy}
		}, true},
		{"health unknown yet", func(c *containertypes.InspectResponse) {
			c.State.Health = &containertypes.Health{Status: containertypes.Starting}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			daemon := newGapDaemon(true, containertypes.RestartPolicyAlways)
			agent := daemon.agent(t.TempDir())
			elapsed := make(chan struct{})
			agent.newTimerFn = func(time.Duration) *time.Timer {
				<-elapsed
				return time.NewTimer(0)
			}
			result := agent.updateContainerWithProgress(context.Background(), gapOriginalID, nil)
			if !result.Success {
				t.Fatalf("update failed: %s", result.Error)
			}
			backup, ok := daemon.get(gapOriginalID)
			if !ok || backup.State.Running || backup.HostConfig.RestartPolicy.Name == containertypes.RestartPolicyAlways {
				t.Fatalf("old container = %+v policy %+v, want it kept, stopped and not started with the daemon", backup.State, backup.HostConfig)
			}
			daemon.edit(t, gapReplacementID, tc.change)
			close(elapsed)
			agent.asyncWG.Wait()
			if _, kept := daemon.get(gapOriginalID); kept != tc.kept {
				t.Fatalf("old container kept = %v, want %v", kept, tc.kept)
			}
		})
	}
}

// Two people (or a retry) updating the same container at once must not both
// stop, rename and recreate it.
func TestGapSecondUpdateOfTheSameContainerIsRefused(t *testing.T) {
	swap(t, &sleepFn, func(time.Duration) {})
	daemon := newGapDaemon(true, containertypes.RestartPolicyDisabled)
	agent := daemon.agent(t.TempDir())
	calls := 0
	var second ContainerUpdateResult
	daemon.before["stop "+gapOriginalID] = func() {
		if calls++; calls == 1 {
			second = agent.updateContainerWithProgress(context.Background(), "app", nil)
		}
	}
	first := agent.updateContainerWithProgress(context.Background(), gapOriginalID, nil)
	agent.asyncWG.Wait()
	if !first.Success {
		t.Fatalf("first update failed: %s", first.Error)
	}
	if second.Success || second.BackupCreated || second.ReasonCode != agentexec.ActionRefusalTargetStateChanged || calls != 1 {
		t.Fatalf("second update = %+v after %d stops, want it refused before any change", second, calls)
	}
	if app, ok := daemon.get("app"); !ok || app.Image != gapNewImage || !app.State.Running {
		t.Fatalf("container app = %+v, want the updated one running", app)
	}
}
