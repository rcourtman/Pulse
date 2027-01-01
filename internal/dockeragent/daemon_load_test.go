package dockeragent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/rs/zerolog"
)

// countingDaemon is a Docker API on a unix socket that counts each kind of
// request. The first containers are running and the rest have stopped.
type countingDaemon struct {
	mu      sync.Mutex
	calls   map[string]int
	digest  string // digest of every image
	total   int
	running int
}

func (d *countingDaemon) take() map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	calls := d.calls
	d.calls = nil
	return calls
}

func (d *countingDaemon) image(id string) map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return map[string]any{"Id": id, "RepoTags": []string{"registry.invalid/app:1"},
		"RepoDigests": []string{"registry.invalid/app@sha256:" + d.digest}, "Architecture": "amd64", "Os": "linux"}
}

func startCountingDaemon(t *testing.T, apiVersion string, total, running int) (*countingDaemon, dockerClient) {
	t.Helper()
	d := &countingDaemon{digest: "old", total: total, running: running}
	dir, err := os.MkdirTemp("", "pulsedl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "docker.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	version := regexp.MustCompile(`^/v[0-9.]+`)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := version.ReplaceAllString(r.URL.Path, "")
		parts := strings.Split(strings.Trim(path, "/"), "/")
		state := func(id string) string {
			for i := 0; i < d.running; i++ {
				if id == fmt.Sprintf("container-%04d", i) {
					return "running"
				}
			}
			return "exited"
		}
		kind, body := path, any(map[string]any{})
		switch {
		case path == "/info":
			body = map[string]any{"ID": "daemon", "NCPU": 4, "MemTotal": 1 << 30, "ServerVersion": "24.0.2"}
		case path == "/containers/json" || path == "/images/json":
			var rows []any
			for i := 0; i < d.total; i++ {
				id := fmt.Sprintf("container-%04d", i)
				if path == "/images/json" {
					rows = append(rows, d.image("sha256:"+id))
					continue
				}
				rows = append(rows, map[string]any{"Id": id, "Names": []string{"/" + id}, "Image": "registry.invalid/app:1",
					"ImageID": "sha256:" + id, "State": state(id), "Status": state(id)})
			}
			body = rows
		case path == "/networks":
			body = []any{}
		case strings.HasPrefix(path, "/containers/") && parts[2] == "json":
			kind = "inspect"
			reply := map[string]any{"Id": parts[1], "State": map[string]any{"Status": state(parts[1]), "Running": state(parts[1]) == "running"},
				"Config": map[string]any{"Image": "registry.invalid/app:1"}}
			if r.URL.Query().Get("size") != "" {
				kind = "inspect with size"
				reply["SizeRw"], reply["SizeRootFs"] = 5, 50
			}
			body = reply
		case strings.HasPrefix(path, "/containers/"):
			kind = "stats"
		case strings.HasPrefix(path, "/images/"):
			kind, body = "image inspect", d.image(parts[1])
		}
		if path != "/_ping" {
			d.mu.Lock()
			if d.calls == nil {
				d.calls = make(map[string]int)
			}
			d.calls[kind]++
			d.mu.Unlock()
		}
		w.Header().Set("Api-Version", apiVersion)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return d, newTestMobyClient(t, sock)
}

type refusingTransport struct{}

func (refusingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("no registry in this test")
}

func TestReportsAskDockerOnlyForWhatChanges(t *testing.T) {
	for _, apiVersion := range []string{"1.40", "1.43", "1.52"} {
		t.Run(apiVersion, func(t *testing.T) {
			daemon, cli := startCountingDaemon(t, apiVersion, 30, 10)
			checker := NewRegistryChecker(zerolog.Nop())
			checker.httpClient.Transport = refusingTransport{}
			agent := &Agent{
				cfg:              Config{IncludeContainers: true, CollectDiskMetrics: true},
				docker:           cli,
				runtime:          RuntimeDocker,
				logger:           zerolog.Nop(),
				registryChecker:  checker,
				prevContainerCPU: make(map[string]cpuSample),
			}
			report := func() map[string]int {
				t.Helper()
				got, err := agent.buildReport(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if len(got.Containers) != 30 || len(got.Images) != 30 {
					t.Fatalf("report has %d containers and %d images, want 30 of each", len(got.Containers), len(got.Images))
				}
				for _, container := range got.Containers {
					if container.WritableLayerBytes != 5 || container.RootFilesystemBytes != 50 {
						t.Fatalf("%s sizes = %d/%d, want 5/50", container.Name, container.WritableLayerBytes, container.RootFilesystemBytes)
					}
					if container.UpdateStatus == nil || container.UpdateStatus.CurrentDigest == "" {
						t.Fatalf("%s lost its local digest: %+v", container.Name, container.UpdateStatus)
					}
				}
				return daemon.take()
			}
			first := report()
			if first["inspect with size"] != 30 || first["/system/df"] != 1 {
				t.Fatalf("first report calls = %v", first)
			}
			report() // reads the images again: they were not listed before the first read
			for range 3 {
				calls := report()
				want := map[string]int{"/info": 1, "/containers/json": 1, "/images/json": 1, "/volumes": 1, "/networks": 1, "inspect": 10, "stats": 10}
				if fmt.Sprint(calls) != fmt.Sprint(want) {
					t.Fatalf("calls in a later report = %v, want %v", calls, want)
				}
			}

			// A pull can give an image a new digest under the same ID.
			daemon.mu.Lock()
			daemon.digest = "new"
			daemon.mu.Unlock()
			report()
			if calls := report(); calls["image inspect"] != 30 {
				t.Fatalf("image reads after new digests = %d, want 30", calls["image inspect"])
			}
			if local, _ := checker.lastLocalImage("sha256:container-0000"); len(local.digests) != 1 || local.digests[0] != "sha256:new" {
				t.Fatalf("digests after the pull = %v", local.digests)
			}
			// A check someone asks for reads them again too.
			checker.ForceCheck()
			if calls := report(); calls["image inspect"] != 30 {
				t.Fatalf("image reads in a manual check = %d, want 30", calls["image inspect"])
			}
		})
	}
}

func TestDockerCollectCallDoesNotRepeatATimedOutCall(t *testing.T) {
	t.Parallel()
	calls := 0
	_, err := dockerCollectCall(context.Background(), 20*time.Millisecond, 2, func(ctx context.Context) (int, error) {
		calls++
		<-ctx.Done()
		// The Docker client reports a deadline in the middle of a body like this.
		return 0, fmt.Errorf("retrieving disk usage: %v", ctx.Err())
	})
	if !errors.Is(err, context.DeadlineExceeded) || calls != 1 {
		t.Fatalf("calls = %d, error = %v; want one call and a deadline error", calls, err)
	}

	calls = 0
	if _, err = dockerCollectCall(context.Background(), time.Second, 2, func(context.Context) (int, error) {
		calls++
		if calls == 1 {
			return 0, errors.New("connection refused")
		}
		return 1, nil
	}); err != nil || calls != 2 {
		t.Fatalf("calls = %d, error = %v; want a refused connection tried twice", calls, err)
	}
}

func TestSlowImageListKeepsLastListAndWaitsLonger(t *testing.T) {
	t.Parallel()
	calls, slow := 0, false
	agent := &Agent{logger: zerolog.Nop(), docker: &fakeDockerClient{
		imageListFn: func(context.Context, dockerImageListOptions) ([]image.Summary, error) {
			calls++
			if slow {
				return nil, context.DeadlineExceeded
			}
			return []image.Summary{{ID: "sha256:kept"}}, nil
		},
	}}
	collect := func() {
		t.Helper()
		images, err := agent.collectImages(context.Background(), nil)
		if err != nil || len(images) != 1 || images[0].ID != "sha256:kept" {
			t.Fatalf("images = %+v, error = %v; want the last list", images, err)
		}
	}
	collect()
	slow = true
	for _, want := range []time.Duration{1, 2, 4, 8, 15, 15} {
		want *= time.Minute
		agent.imageList.nextTry = time.Time{}
		calls = 0
		before := time.Now()
		collect()
		collect()
		if got := agent.imageList.nextTry.Sub(before); calls != 1 || got < want || got > want+time.Second*30 {
			t.Fatalf("calls = %d, next list in %s; want one call and %s", calls, got, want)
		}
	}
	slow = false
	agent.imageList.nextTry = time.Time{}
	collect()
	if agent.imageList.timeouts != 0 || !agent.imageList.nextTry.IsZero() {
		t.Fatalf("a finished list left the wait in place: %+v", agent.imageList)
	}
}

func TestImageListNeverReadIsNotReportedAsEmpty(t *testing.T) {
	t.Parallel()
	calls := 0
	agent := &Agent{logger: zerolog.Nop(), docker: &fakeDockerClient{
		imageListFn: func(context.Context, dockerImageListOptions) ([]image.Summary, error) {
			calls++
			return nil, context.DeadlineExceeded
		},
	}}
	for range 2 {
		if images, err := agent.collectImages(context.Background(), nil); err == nil || images != nil {
			t.Fatalf("images = %v, error = %v; want an error", images, err)
		}
	}
	if calls != 1 {
		t.Fatalf("list asked %d times, want once", calls)
	}
}

func TestContainerSizeThatTimesOutIsNotAskedAgainNextReport(t *testing.T) {
	t.Parallel()
	withSize := 0
	agent := &Agent{docker: &fakeDockerClient{
		containerInspectWithRawFn: func(_ context.Context, _ string, size bool) (containertypes.InspectResponse, []byte, error) {
			if size {
				withSize++
				return containertypes.InspectResponse{}, nil, context.DeadlineExceeded
			}
			return containertypes.InspectResponse{State: &containertypes.State{Running: true}}, nil, nil
		},
	}}
	summary := containertypes.Summary{ID: "slow", State: "running", Status: "Up"}
	if _, err := agent.inspectContainer(context.Background(), summary, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first read error = %v", err)
	}
	for range 3 {
		if _, err := agent.inspectContainer(context.Background(), summary, true); err != nil {
			t.Fatalf("later read error = %v", err)
		}
	}
	if withSize != 1 {
		t.Fatalf("size asked %d times, want once", withSize)
	}
}
