package dockeragent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

func emptyContainerList(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
	return nil, nil
}

// pullTestAgent runs an update whose pull returns body and whose pulled tag
// resolves to pulledID. Any stop call is counted: a failed or pointless pull
// must leave the running container alone.
func pullTestAgent(body string, pulledID string, stops *int) *Agent {
	return &Agent{
		docker: &fakeDockerClient{
			containerListFunc: emptyContainerList,
			containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
				return baseInspect(), nil
			},
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader(body)), nil
			},
			imageInspectWithRawFn: func(context.Context, string) (image.InspectResponse, []byte, error) {
				return image.InspectResponse{ID: pulledID}, nil, nil
			},
			containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
				*stops++
				return errors.New("stop reached")
			},
		},
		logger: zerolog.Nop(),
	}
}

func TestUpdateFailsWhenThePullStreamReportsAnError(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"rate limit":     `{"status":"Pulling from library/nginx"}` + "\n" + `{"errorDetail":{"message":"toomanyrequests: You have reached your pull rate limit"},"error":"toomanyrequests"}`,
		"denied":         `{"errorDetail":{"code":401,"message":"pull access denied"}}`,
		"plain error":    `{"error":"manifest unknown"}`,
		"cut off stream": `{"status":"Downloading","progressDetail":{"current":1`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			stops := 0
			result := pullTestAgent(body, "sha256:new", &stops).updateContainerWithProgress(context.Background(), "container1", nil)
			if result.Success || result.ReasonCode != agentexec.ActionRefusalImagePullFailed || !strings.Contains(result.Error, "Failed to pull image") {
				t.Fatalf("result = %+v, want a failed pull", result)
			}
			if stops != 0 || result.BackupCreated || result.RollbackAttempted {
				t.Fatalf("a failed pull touched the container: stops=%d result=%+v", stops, result)
			}
		})
	}
}

func TestUpdateRefusesWhenThePulledImageIsAlreadyRunning(t *testing.T) {
	t.Parallel()
	stops := 0
	result := pullTestAgent(`{"status":"Image is up to date for nginx:latest"}`, baseInspect().Image, &stops).updateContainerWithProgress(context.Background(), "container1", nil)
	if result.Success || result.ReasonCode != agentexec.ActionRefusalImageUnchanged || !strings.Contains(result.Error, "no newer image") {
		t.Fatalf("result = %+v, want an unchanged-image refusal", result)
	}
	if stops != 0 {
		t.Fatalf("an unchanged image stopped the container %d times", stops)
	}
}

func TestUpdateContinuesPastAPullThatChangedTheImage(t *testing.T) {
	t.Parallel()
	stops := 0
	result := pullTestAgent(`{"status":"Downloaded newer image for nginx:latest"}`, "sha256:new", &stops).updateContainerWithProgress(context.Background(), "container1", nil)
	if stops != 1 || result.ReasonCode != agentexec.ActionRefusalContainerStopFailed {
		t.Fatalf("stops=%d result=%+v, want the update to reach the stop step and name it", stops, result)
	}
}

func TestUpdateNamesEachStepThatStopsBeforeAChange(t *testing.T) {
	t.Parallel()
	t.Run("inspect", func(t *testing.T) {
		agent := &Agent{docker: &fakeDockerClient{
			containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
				return containertypes.InspectResponse{}, errors.New("daemon gone")
			},
		}, logger: zerolog.Nop()}
		if got := agent.updateContainerWithProgress(context.Background(), "container1", nil).ReasonCode; got != agentexec.ActionRefusalTargetInspectionUnavailable {
			t.Fatalf("reason = %q", got)
		}
	})
	t.Run("stopped container rename", func(t *testing.T) {
		agent := &Agent{docker: &fakeDockerClient{
			containerListFunc: emptyContainerList,
			containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
				inspect := baseInspect()
				inspect.State = &containertypes.State{Running: false}
				return inspect, nil
			},
			imageInspectWithRawFn: updateTestImage,
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("{}")), nil
			},
			containerRenameFn: func(context.Context, string, string) error { return errors.New("rename failed") },
		}, logger: zerolog.Nop()}
		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if result.ReasonCode != agentexec.ActionRefusalContainerRenameFailed || result.RollbackAttempted {
			t.Fatalf("result = %+v, want a coded rename failure with nothing to roll back", result)
		}
	})
}

func TestUpdateReportsTheRestartAfterARenameFailureAsARollback(t *testing.T) {
	t.Parallel()
	for name, startErr := range map[string]error{"restored": nil, "not restored": errors.New("start failed")} {
		t.Run(name, func(t *testing.T) {
			agent := &Agent{docker: &fakeDockerClient{
				containerListFunc: emptyContainerList,
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					return baseInspect(), nil
				},
				imageInspectWithRawFn: updateTestImage,
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("{}")), nil
				},
				containerStopFn:   func(context.Context, string, dockerContainerStopOptions) error { return nil },
				containerRenameFn: func(context.Context, string, string) error { return errors.New("rename failed") },
				containerStartFn:  func(context.Context, string, dockerContainerStartOptions) error { return startErr },
			}, logger: zerolog.Nop()}
			result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
			if !result.RollbackAttempted || result.RolledBack != (startErr == nil) || result.ReasonCode != "" {
				t.Fatalf("result = %+v, want the restart reported as a rollback", result)
			}
		})
	}
}

func TestUpdateTreatsAStopThatLeftTheContainerDownAsARollback(t *testing.T) {
	t.Parallel()
	inspects, starts := 0, 0
	agent := &Agent{docker: &fakeDockerClient{
		containerListFunc: emptyContainerList,
		containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
			inspects++
			inspect := baseInspect()
			if inspects > 2 {
				// The stop call timed out, but the daemon had stopped it.
				inspect.State = &containertypes.State{Running: false}
			}
			return inspect, nil
		},
		imageInspectWithRawFn: updateTestImage,
		imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("{}")), nil
		},
		containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
			return errors.New("stop response lost")
		},
		containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
			starts++
			return nil
		},
	}, logger: zerolog.Nop()}
	result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
	if result.ReasonCode != "" || !result.RollbackAttempted || !result.RolledBack || starts != 1 {
		t.Fatalf("starts=%d result=%+v, want the stopped container restarted and reported as a rollback", starts, result)
	}
}

func TestUpdateRestoresTheNameWhenAFailedRenameHappenedAnyway(t *testing.T) {
	t.Parallel()
	inspects := 0
	var renames []string
	agent := &Agent{docker: &fakeDockerClient{
		containerListFunc: emptyContainerList,
		containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
			inspects++
			inspect := baseInspect()
			if inspects > 2 {
				inspect.Name = "/app" + backupContainerMarker + "20261115_120000"
			}
			return inspect, nil
		},
		imageInspectWithRawFn: updateTestImage,
		imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("{}")), nil
		},
		containerStopFn: func(context.Context, string, dockerContainerStopOptions) error { return nil },
		containerRenameFn: func(_ context.Context, _ string, name string) error {
			renames = append(renames, name)
			if len(renames) == 1 {
				return errors.New("rename response lost")
			}
			return nil
		},
		containerStartFn: func(context.Context, string, dockerContainerStartOptions) error { return nil },
	}, logger: zerolog.Nop()}
	result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
	if len(renames) != 2 || renames[1] != "app" {
		t.Fatalf("renames = %v, want the original name restored", renames)
	}
	if result.ReasonCode != "" || !result.RollbackAttempted || !result.RolledBack {
		t.Fatalf("result = %+v, want a reported, successful rollback", result)
	}
}

type staticCredentialSource struct {
	byHost map[string]*registryCredential
}

func (s staticCredentialSource) Lookup(_ context.Context, registry string) *registryCredential {
	return s.byHost[registry]
}

func TestPullReportsFinishedLayersWithoutFloodingTheServer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		stops := 0
		agent := pullTestAgent("", "sha256:new", &stops)
		body, stream := io.Pipe()
		agent.docker.(*fakeDockerClient).imagePullFn = func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
			return body, nil
		}
		go func() {
			defer stream.Close()
			for _, line := range []string{
				`{"status":"Pulling from library/nginx","id":"latest"}`,
				`{"status":"Already exists","id":"a"}`,
				`{"status":"Pulling fs layer","id":"b"}`,
				`{"status":"Pulling fs layer","id":"c"}`,
				`{"status":"Download complete","id":"b"}`,
				`wait`,
				`{"status":"Extracting","id":"b"}`,
				`{"status":"Pull complete","id":"b"}`,
				`{"status":"Pull complete","id":"b"}`,
				`wait`,
				`{"status":"Extracting","id":"c"}`,
				`wait`,
				`{"status":"Extracting","id":"c"}`,
				`{"status":"Pull complete","id":"c"}`,
			} {
				if line == "wait" {
					time.Sleep(pullProgressInterval)
				} else {
					_, _ = io.WriteString(stream, line)
				}
			}
		}()
		var steps []string
		if err := agent.pullUpdateImage(context.Background(), "nginx:latest", func(step string) { steps = append(steps, step) }); err != nil {
			t.Fatal(err)
		}
		want := "Pulling image nginx:latest: 1 of 3 layers done|Pulling image nginx:latest: 2 of 3 layers done|Pulling image nginx:latest: 3 of 3 layers done"
		if got := strings.Join(steps, "|"); got != want {
			t.Fatalf("steps = %q, want %q", got, want)
		}
	})
}

func TestPullUpdateImageForwardsConfiguredRegistryAuth(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		image     string
		registry  string
		cred      *registryCredential
		wantUser  string
		wantPass  string
		wantToken string
	}{
		{
			name:     "username and password",
			image:    "ghcr.io/acme/private:latest",
			registry: "ghcr.io",
			cred:     &registryCredential{Username: "octocat", Secret: "ghp_secret"},
			wantUser: "octocat",
			wantPass: "ghp_secret",
		},
		{
			name:      "identity token",
			image:     "myacr.azurecr.io/app:v2",
			registry:  "myacr.azurecr.io",
			cred:      &registryCredential{Username: "00000000-0000-0000-0000-000000000000", Secret: "oauth-refresh-token", IdentityToken: true},
			wantUser:  "00000000-0000-0000-0000-000000000000",
			wantToken: "oauth-refresh-token",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotAuth string
			checker := &RegistryChecker{
				credentials: staticCredentialSource{byHost: map[string]*registryCredential{tc.registry: tc.cred}},
				logger:      zerolog.Nop(),
			}
			agent := &Agent{
				registryChecker: checker,
				docker: &fakeDockerClient{
					imagePullFn: func(_ context.Context, _ string, opts dockerImagePullOptions) (io.ReadCloser, error) {
						gotAuth = opts.RegistryAuth
						return io.NopCloser(strings.NewReader(`{"status":"Pull complete"}`)), nil
					},
				},
				logger: zerolog.Nop(),
			}

			if err := agent.pullUpdateImage(context.Background(), tc.image, nil); err != nil {
				t.Fatalf("pullUpdateImage failed: %v", err)
			}
			if gotAuth == "" {
				t.Fatal("expected RegistryAuth header on ImagePull")
			}
			decoded, err := base64.URLEncoding.DecodeString(gotAuth)
			if err != nil {
				t.Fatalf("decode RegistryAuth: %v", err)
			}
			var payload struct {
				Username      string `json:"username"`
				Password      string `json:"password"`
				IdentityToken string `json:"identitytoken"`
			}
			if err := json.Unmarshal(decoded, &payload); err != nil {
				t.Fatalf("unmarshal RegistryAuth JSON: %v", err)
			}
			if payload.Username != tc.wantUser || payload.Password != tc.wantPass || payload.IdentityToken != tc.wantToken {
				t.Fatalf("decoded auth = %+v, want user=%q pass=%q token=%q", payload, tc.wantUser, tc.wantPass, tc.wantToken)
			}
		})
	}
}

func TestUpdateRechecksBeforeStopping(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, reason string }{
		{"missing image ID", agentexec.ActionRefusalTargetInspectionUnavailable},
		{"image inspection failed", agentexec.ActionRefusalTargetInspectionUnavailable},
		{"new client", agentexec.ActionRefusalDockerNetworkShared},
		{"lost daemon", agentexec.ActionRefusalTargetInspectionUnavailable},
		{"restarted", agentexec.ActionRefusalTargetStateChanged},
		{"renamed", agentexec.ActionRefusalTargetStateChanged},
		{"stopped", agentexec.ActionRefusalTargetStateChanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stops := 0
			agent := pullTestAgent("{}", "sha256:new", &stops)
			client := agent.docker.(*fakeDockerClient)
			pulled := false
			client.imagePullFn = func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				pulled = true
				return io.NopCloser(strings.NewReader("{}")), nil
			}
			client.imageInspectWithRawFn = func(ctx context.Context, ref string) (image.InspectResponse, []byte, error) {
				if pulled {
					switch tc.name {
					case "missing image ID":
						return image.InspectResponse{}, nil, nil
					case "image inspection failed":
						return image.InspectResponse{}, nil, errors.New("image unavailable")
					}
				}
				return updateTestImage(ctx, ref)
			}
			client.containerInspectFn = func(context.Context, string) (containertypes.InspectResponse, error) {
				r := baseInspect()
				if pulled {
					switch tc.name {
					case "lost daemon":
						return r, errors.New("daemon gone")
					case "restarted":
						r.State.StartedAt = "2026-01-01T00:00:00Z"
					case "renamed":
						r.Name = "/different"
					case "stopped":
						r.State.Running = false
					}
				}
				return r, nil
			}
			client.containerListFunc = func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
				if pulled && tc.name == "new client" {
					dep := containertypes.Summary{ID: "client", Names: []string{"/client"}}
					dep.HostConfig.NetworkMode = "container:app"
					return []containertypes.Summary{dep}, nil
				}
				return nil, nil
			}
			result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
			if !pulled || stops != 0 || result.Success || result.BackupCreated || result.RollbackAttempted || result.ReasonCode != tc.reason {
				t.Fatalf("stops=%d result=%+v, want %s without mutation", stops, result, tc.reason)
			}
		})
	}
}

// A container's own stop timeout is the time its process needs to finish
// writing. Stopping it sooner kills a database in the middle of a flush.
func TestUpdateGivesTheContainerItsOwnStopTimeout(t *testing.T) {
	seconds := func(v int) *int { return &v }
	for name, tc := range map[string]struct {
		configured *int
		want       int
	}{
		"not set":               {nil, 30},
		"shorter than default":  {seconds(5), 30},
		"longer than default":   {seconds(180), 180},
		"unlimited is capped":   {seconds(-1), 300},
		"an hour is capped too": {seconds(3600), 300},
	} {
		t.Run(name, func(t *testing.T) {
			inspect := baseInspect()
			inspect.Config.StopTimeout = tc.configured
			var got int
			var callTime time.Duration
			agent := &Agent{logger: zerolog.Nop(), docker: &fakeDockerClient{
				containerListFunc: emptyContainerList,
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					return inspect, nil
				},
				imageInspectWithRawFn: updateTestImage,
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("{}")), nil
				},
				containerStopFn: func(ctx context.Context, _ string, opts dockerContainerStopOptions) error {
					got = *opts.Timeout
					deadline, _ := ctx.Deadline()
					callTime = time.Until(deadline)
					return errors.New("end of test")
				},
			}}
			agent.updateContainerWithProgress(context.Background(), "container1", nil)
			if got != tc.want {
				t.Fatalf("stopped with a %ds timeout, want %ds", got, tc.want)
			}
			if callTime <= time.Duration(tc.want)*time.Second {
				t.Fatalf("the stop call gives up after %s, before the container's %ds", callTime, tc.want)
			}
		})
	}
}
