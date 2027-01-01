package dockeragent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	imagetypes "github.com/moby/moby/api/types/image"
	networktypes "github.com/moby/moby/api/types/network"
	swarmtypes "github.com/moby/moby/api/types/swarm"
	systemtypes "github.com/moby/moby/api/types/system"
	volumetypes "github.com/moby/moby/api/types/volume"
	dockerclient "github.com/moby/moby/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rcourtman/pulse-go-rewrite/internal/hostmetrics"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog"
)

func TestCollectContainerHomeAssistantSupervisorUpdateAlias(t *testing.T) {
	t.Parallel()
	const amd64 = "ghcr.io/home-assistant/amd64-hassio-supervisor"
	const aarch64 = "ghcr.io/home-assistant/aarch64-hassio-supervisor"
	const supervisor = "/hassio_supervisor"
	current := "sha256:" + strings.Repeat("c", 64)
	latest := "sha256:" + strings.Repeat("d", 64)
	for _, tc := range []struct {
		name, containerName, ref string
		runtime                  RuntimeKind
		labels                   map[string]string
		skip                     bool
	}{
		{name: "local tag selected by Supervisor", containerName: supervisor, ref: amd64 + ":latest", skip: true},
		{name: "implicit latest on aarch64", containerName: supervisor, ref: aarch64, skip: true},
		{name: "explicit tag", containerName: supervisor, ref: amd64 + ":2026.11.0"},
		{name: "different name", containerName: "/supervisor-preview", ref: amd64 + ":latest"},
		{name: "different registry", containerName: supervisor, ref: "registry.example/home-assistant/amd64-hassio-supervisor:latest"},
		{name: "different repository", containerName: supervisor, ref: amd64 + "-test:latest"},
		{name: "unrelated HA sibling", containerName: "/homeassistant", ref: "ghcr.io/home-assistant/generic-x86-64-homeassistant:latest"},
		{name: "Compose deployment", containerName: supervisor, ref: amd64 + ":latest", labels: map[string]string{"com.docker.compose.project": "home-lab"}},
		{name: "Podman deployment", containerName: supervisor, ref: amd64 + ":latest", runtime: RuntimePodman},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := tc.runtime
			if runtime == "" {
				runtime = RuntimeDocker
			}
			var imageInspects, manifestRequests int
			checker := NewRegistryChecker(zerolog.Nop())
			checker.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/token") {
					return newStringResponse(http.StatusOK, nil, `{"token":"fixture"}`), nil
				}
				manifestRequests++
				return newStringResponse(http.StatusOK, map[string]string{"Docker-Content-Digest": latest}, ""), nil
			})}
			inspect := baseInspect()
			inspect.Config.Image = tc.ref
			a := &Agent{logger: zerolog.Nop(), runtime: runtime, registryChecker: checker, docker: &fakeDockerClient{
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					return inspect, nil, nil
				},
				containerStatsOneShotFn: func(context.Context, string) (dockerStatsResponseReader, error) {
					return statsReader(t, containertypes.StatsResponse{}), nil
				},
				imageInspectWithRawFn: func(context.Context, string) (imagetypes.InspectResponse, []byte, error) {
					imageInspects++
					repo, _, _ := strings.Cut(tc.ref, ":")
					return imagetypes.InspectResponse{
						RepoDigests: []string{repo + "@" + current},
						RepoTags:    []string{repo + ":2026.11.0", repo + ":latest"},
					}, nil, nil
				},
			}}
			// The list may show an image ID instead of the configured tag.
			imageID := "sha256:" + strings.Repeat("a", 64)
			c, err := a.collectContainer(context.Background(), containertypes.Summary{
				ID: strings.Repeat("b", 64), Names: []string{tc.containerName}, Labels: tc.labels, Image: imageID, ImageID: imageID, State: "running",
			})
			if err != nil {
				t.Fatal(err)
			}
			if c.Name != strings.TrimPrefix(tc.containerName, "/") || c.State != "running" || c.ImageDigest != imageID {
				t.Fatalf("container monitoring lost identity or state: %+v", c)
			}
			summary := summarizeManualUpdateCheckWithDeferred(agentsdocker.Report{Containers: []agentsdocker.Container{c}}, 0)
			if tc.skip {
				if c.Image != tc.ref || c.UpdateStatus != nil || imageInspects != 0 || manifestRequests != 0 {
					t.Fatalf("managed alias: image=%q status=%+v image inspects=%d manifest requests=%d", c.Image, c.UpdateStatus, imageInspects, manifestRequests)
				}
				if summary != "Container update check completed: 0 checked, 0 updates available, 1 skipped" {
					t.Fatalf("manual check claimed a comparison: %s", summary)
				}
				return
			}
			if status := c.UpdateStatus; status == nil || !status.UpdateAvailable || status.CurrentDigest != current || status.LatestDigest != latest ||
				imageInspects != 1 || manifestRequests != 1 {
				t.Fatalf("normal comparison changed: status=%+v image inspects=%d manifest requests=%d", status, imageInspects, manifestRequests)
			}
		})
	}
}

func TestBuildHostSecurityInfoAuthorizationPlugins(t *testing.T) {
	t.Parallel()
	security := buildHostSecurityInfo(systemtypes.Info{
		Plugins: systemtypes.PluginsInfo{
			Authorization: []string{"opa", " audit ", "opa", ""},
		},
	})

	if security == nil {
		t.Fatalf("expected host security info")
	}
	if got := security.AuthorizationPlugins; len(got) != 2 || got[0] != "opa" || got[1] != "audit" {
		t.Fatalf("expected normalized authorization plugins, got %#v", got)
	}
}

func TestCollectStorageUsageDecouplesFullDaemonScanFromLiveTelemetry(t *testing.T) {
	t.Parallel()
	calls := 0
	agent := &Agent{
		logger: zerolog.Nop(),
		docker: &fakeDockerClient{
			diskUsageFn: func(context.Context, dockerDiskUsageOptions) (dockerclient.DiskUsageResult, error) {
				calls++
				if calls > 1 {
					return dockerclient.DiskUsageResult{}, context.DeadlineExceeded
				}
				return dockerclient.DiskUsageResult{
					Containers: dockerclient.ContainersDiskUsage{TotalCount: 47, ActiveCount: 4, TotalSize: 4096},
				}, nil
			},
		},
	}

	firstResult, firstUsage, err := agent.collectStorageUsage(context.Background())
	if err != nil || firstUsage == nil || firstUsage.Containers.TotalCount != 47 {
		t.Fatalf("first storage scan = %#v, %#v, %v", firstResult, firstUsage, err)
	}
	secondResult, secondUsage, err := agent.collectStorageUsage(context.Background())
	if err != nil || secondUsage == nil || secondUsage.Containers.TotalCount != 47 || calls != 1 {
		t.Fatalf("cached storage scan = %#v, %#v, %v; calls=%d, want one daemon scan", secondResult, secondUsage, err, calls)
	}
	if firstUsage == secondUsage {
		t.Fatal("cached storage usage must be returned as an independent value")
	}

	agent.storageUsageMu.Lock()
	agent.storageUsageCache.nextRefresh = time.Now().Add(-time.Second)
	agent.storageUsageMu.Unlock()
	staleResult, staleUsage, err := agent.collectStorageUsage(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) || staleUsage == nil || staleUsage.Containers.TotalCount != 47 || calls != 2 {
		t.Fatalf("failed refresh = %#v, %#v, %v; calls=%d, want one attempt plus retained cache", staleResult, staleUsage, err, calls)
	}
	_, retainedUsage, err := agent.collectStorageUsage(context.Background())
	if err != nil || retainedUsage == nil || retainedUsage.Containers.TotalCount != 47 || calls != 2 {
		t.Fatalf("post-failure cache = %#v, %v; calls=%d, want throttled retained result", retainedUsage, err, calls)
	}
}

func TestCollectStorageUsageThrottlesInitialTransientFailureWithoutRetry(t *testing.T) {
	t.Parallel()
	calls := 0
	agent := &Agent{
		logger: zerolog.Nop(),
		docker: &fakeDockerClient{
			diskUsageFn: func(context.Context, dockerDiskUsageOptions) (dockerclient.DiskUsageResult, error) {
				calls++
				return dockerclient.DiskUsageResult{}, context.DeadlineExceeded
			},
		},
	}

	if _, _, err := agent.collectStorageUsage(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("initial scan error = %v, want deadline", err)
	}
	if _, usage, err := agent.collectStorageUsage(context.Background()); err != nil || usage != nil {
		t.Fatalf("throttled scan = %#v, %v; want no repeated error or data", usage, err)
	}
	if calls != 1 {
		t.Fatalf("DiskUsage calls = %d, want one attempt across the refresh window", calls)
	}
}

// A daemon that needs minutes for a scan keeps working after the agent gives
// up, so repeating it every refresh window kept a NAS busy for nothing (#1729).
func TestCollectStorageUsageBacksOffWhileScansTimeOut(t *testing.T) {
	t.Parallel()
	scanErr := context.DeadlineExceeded
	agent := &Agent{
		logger: zerolog.Nop(),
		docker: &fakeDockerClient{
			diskUsageFn: func(context.Context, dockerDiskUsageOptions) (dockerclient.DiskUsageResult, error) {
				return dockerclient.DiskUsageResult{}, scanErr
			},
		},
	}
	expectWait := func(step string, want time.Duration) {
		t.Helper()
		agent.storageUsageCache.nextRefresh = time.Time{}
		before := time.Now()
		_, _, err := agent.collectStorageUsage(context.Background())
		if !errors.Is(err, scanErr) {
			t.Fatalf("%s: error = %v, want %v", step, err, scanErr)
		}
		got := agent.storageUsageCache.nextRefresh.Sub(before)
		if got < want || got > want+time.Minute {
			t.Fatalf("%s: next scan in %s, want %s", step, got, want)
		}
	}

	for _, want := range []time.Duration{
		15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour,
		4 * time.Hour, 8 * time.Hour, 12 * time.Hour, 12 * time.Hour,
	} {
		expectWait("timed-out scan", want)
	}

	scanErr = nil
	expectWait("completed scan", 15*time.Minute)
	scanErr = context.DeadlineExceeded
	expectWait("first timeout after a completed scan", 15*time.Minute)

	// A refused connection starts no scan, so it does not lengthen the wait.
	scanErr = errors.New("connection refused")
	expectWait("daemon unavailable", 15*time.Minute)
}

// A response can time out in Moby's JSON decoder, after the transport already
// returned 200. Exercise both the live report and that real decoding path.
func TestBuildReportDuringStorageScan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		swap(t, &hostmetricsCollectWithDiskFilters, func(context.Context, []string, []string) (hostmetrics.Snapshot, error) {
			return hostmetrics.Snapshot{}, nil
		})
		var scans, stats int
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			var body string
			switch strings.TrimPrefix(req.URL.Path, "/v1.51") {
			case "/info":
				body = `{"ID":"engine","NCPU":2}`
			case "/containers/json":
				body = `[{"Id":"abcdef012345","Names":["/web"],"State":"running"}]`
			case "/containers/abcdef012345/json":
				body = `{"State":{"Running":true},"Config":{}}`
			case "/containers/abcdef012345/stats":
				stats++
				body = fmt.Sprintf(`{"memory_stats":{"usage":%d,"limit":1024}}`, stats)
			case "/images/json":
				if req.URL.Query().Has("shared-size") {
					t.Error("live inventory requested shared-size calculation")
				}
				body = `[{"Id":"image","SharedSize":-1,"Containers":-1}]`
			case "/volumes":
				body = `{"Volumes":[{"Name":"cache"}]}`
			case "/networks":
				body = `[]`
			case "/system/df":
				scans++
				switch scans {
				case 1:
					// Slow, but still useful if allowed to finish after the report.
					time.Sleep(9 * time.Second)
				case 2, 3:
					r, w := io.Pipe()
					go func() {
						_, _ = io.WriteString(w, `{"Images":[`)
						<-req.Context().Done()
						_ = w.CloseWithError(req.Context().Err())
					}()
					return &http.Response{StatusCode: http.StatusOK, Body: r}, nil
				}
				body = fmt.Sprintf(`{"LayersSize":%d,"Images":[{"Id":"image","SharedSize":%d,"Containers":2}],"Volumes":[{"Name":"cache","UsageData":{"Size":%d,"RefCount":3}}]}`, 100*scans, 10*scans, 20*scans)
			default:
				t.Errorf("unexpected Docker request %s", req.URL.Path)
				return nil, errors.New("unexpected request")
			}
			return newStringResponse(http.StatusOK, nil, body), nil
		})
		cli, err := newMobyDockerClient(dockerclient.WithAPIVersion("1.51"), dockerclient.WithHTTPClient(&http.Client{Transport: transport}))
		if err != nil {
			t.Fatal(err)
		}
		a := &Agent{cfg: Config{AgentID: "nas", IncludeContainers: true, Interval: 5 * time.Second}, docker: cli, logger: zerolog.Nop()}
		defer a.Close()
		start := time.Now()
		polls := 0
		poll := func(at time.Duration, attempts int, snapshot int64) {
			t.Helper()
			time.Sleep(at - time.Since(start))
			before := time.Now()
			report, err := a.buildReport(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			polls++
			if elapsed := time.Since(before); elapsed >= a.cfg.Interval {
				t.Errorf("at %v storage held the live report for %v", at, elapsed)
			}
			if scans != attempts || len(report.Containers) != 1 || report.Containers[0].MemoryUsageBytes != int64(polls) {
				t.Errorf("at %v scans=%d, want %d with fresh container sample %d", at, scans, attempts, polls)
			}
			if snapshot == 0 {
				if report.StorageUsage != nil {
					t.Errorf("at %v reported storage before the first scan finished", at)
				}
				return
			}
			if report.StorageUsage == nil || report.StorageUsage.Images.TotalSizeBytes != 100*snapshot ||
				len(report.Images) != 1 || report.Images[0].SharedSizeBytes != 10*snapshot || report.Images[0].Containers != 2 ||
				len(report.Volumes) != 1 || report.Volumes[0].SizeBytes != 20*snapshot || report.Volumes[0].RefCount != 3 {
				t.Errorf("at %v missing detail from storage snapshot %d", at, snapshot)
			}
		}
		poll(0, 1, 0)
		poll(5*time.Second, 1, 0)
		poll(10*time.Second, 1, 1)
		poll(15*time.Minute, 1, 1) // Fifteen minutes from completion, not launch.
		poll(16*time.Minute, 2, 1)
		poll(16*time.Minute+5*time.Second, 2, 1)
		poll(31*time.Minute, 3, 1)
		poll(46*time.Minute, 3, 1) // Second timeout must double the wait.
		poll(61*time.Minute, 4, 4)
		poll(76*time.Minute, 5, 5) // Success restored ordinary polling.
	})
}

func TestBuildReportStorageRespectsCycleBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		delay := dockerCollectCycleTimeout + time.Millisecond
		swap(t, &hostmetricsCollectWithDiskFilters, func(context.Context, []string, []string) (hostmetrics.Snapshot, error) {
			time.Sleep(delay)
			return hostmetrics.Snapshot{}, nil
		})
		scans := 0
		cli := &fakeDockerClient{
			infoFunc: func(context.Context) (systemtypes.Info, error) {
				return systemtypes.Info{ID: "engine"}, nil
			},
			diskUsageFn: func(ctx context.Context, _ dockerDiskUsageOptions) (dockerclient.DiskUsageResult, error) {
				scans++
				<-ctx.Done()
				return dockerclient.DiskUsageResult{}, ctx.Err()
			},
		}
		a := &Agent{cfg: Config{AgentID: "nas"}, docker: cli, logger: zerolog.Nop()}
		defer a.Close()
		_, err := a.buildReport(t.Context())
		synctest.Wait()
		if !errors.Is(err, errCollectCycleIncomplete) || scans != 0 {
			t.Fatalf("expired cycle started %d scans, err=%v", scans, err)
		}

		delay = 0
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		report, err := a.buildReport(ctx)
		synctest.Wait()
		if err != nil || report.Agent.ID != "nas" || ctx.Err() != nil || scans != 1 {
			t.Fatalf("want one scan and a live report inside the caller budget: scans=%d err=%v", scans, err)
		}
	})
}

func TestCollectStorageUsageCanceledBeforeScan(t *testing.T) {
	calls := 0
	a := &Agent{docker: &fakeDockerClient{diskUsageFn: func(context.Context, dockerDiskUsageOptions) (dockerclient.DiskUsageResult, error) {
		calls++
		return dockerclient.DiskUsageResult{}, nil
	}}}
	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	if _, _, err := a.collectStorageUsage(ctx); !errors.Is(err, context.DeadlineExceeded) || calls != 0 {
		t.Fatalf("expired caller: err=%v calls=%d", err, calls)
	}
	if _, usage, err := a.collectStorageUsage(t.Context()); err != nil || usage == nil || calls != 1 {
		t.Fatalf("an expired caller suppressed the next scan: usage=%v err=%v calls=%d", usage, err, calls)
	}
}

func TestExtractHealthcheckTargetsKeepsOnlyNormalizedURLHosts(t *testing.T) {
	t.Parallel()
	targets := extractHealthcheckTargets([]string{
		"CMD-SHELL",
		"wget -qO- 'http://Dependency-Service:8080/health?token=private' && curl https://user:password@api.internal.example/status",
		"curl http://dependency-service:9090/duplicate",
		"curl 'http://[2001:db8::1]:8080/ready'",
		"printf 'not-a-url secret=value'",
	})

	want := []string{"dependency-service", "api.internal.example", "2001:db8::1"}
	if len(targets) != len(want) {
		t.Fatalf("health-check targets = %#v, want %#v", targets, want)
	}
	for i := range want {
		if targets[i] != want[i] {
			t.Fatalf("health-check target %d = %q, want %q", i, targets[i], want[i])
		}
	}
	joined := strings.Join(targets, " ")
	for _, forbidden := range []string{"token", "private", "user", "password", "/health", "/status"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("health-check targets leaked %q: %q", forbidden, joined)
		}
	}
}

func TestCollectDockerNativeInventory(t *testing.T) {
	t.Parallel()
	createdAt := time.Date(2026, 5, 24, 8, 0, 0, 0, time.UTC)
	agent := &Agent{
		logger: zerolog.Nop(),
		docker: &fakeDockerClient{
			imageListFn: func(_ context.Context, opts dockerImageListOptions) ([]imagetypes.Summary, error) {
				if opts.SharedSize {
					t.Fatal("live image inventory must not request shared-size computation")
				}
				return []imagetypes.Summary{{
					ID:          " sha256:image1 ",
					RepoTags:    []string{"repo/app:latest", " "},
					RepoDigests: []string{"repo/app@sha256:abc"},
					Size:        1024,
					SharedSize:  -1,
					Containers:  -1,
					Created:     createdAt.Unix(),
					Labels:      map[string]string{"tier": "web"},
				}}, nil
			},
			volumeListFn: func(context.Context, dockerVolumeListOptions) ([]volumetypes.Volume, error) {
				return []volumetypes.Volume{{
					Name:       " app-data ",
					Driver:     " local ",
					Mountpoint: "/var/lib/docker/volumes/app-data",
					Scope:      " local ",
					Labels:     map[string]string{"backup": "true"},
				}}, nil
			},
			networkListFn: func(context.Context, dockerNetworkListOptions) ([]networktypes.Summary, error) {
				return []networktypes.Summary{{
					Network: networktypes.Network{
						ID:         " net1 ",
						Name:       " app-net ",
						Driver:     " bridge ",
						Scope:      " local ",
						EnableIPv4: true,
						Attachable: true,
						IPAM: networktypes.IPAM{Config: []networktypes.IPAMConfig{{
							Subnet:  netip.MustParsePrefix("10.88.0.0/24"),
							Gateway: netip.MustParseAddr("10.88.0.1"),
						}}},
						Labels:  map[string]string{"env": "prod"},
						Options: map[string]string{"mtu": "1500"},
					},
				}}, nil
			},
			diskUsageFn: func(context.Context, dockerDiskUsageOptions) (dockerclient.DiskUsageResult, error) {
				return dockerclient.DiskUsageResult{
					Images: dockerclient.ImagesDiskUsage{
						TotalCount: 3, ActiveCount: 2, TotalSize: 4096, Reclaimable: 512,
						Items: []imagetypes.Summary{{ID: "sha256:image1", SharedSize: 256, Containers: 2}},
					},
					Volumes: dockerclient.VolumesDiskUsage{
						TotalCount: 1,
						Items: []volumetypes.Volume{{
							Name:      "app-data",
							UsageData: &volumetypes.UsageData{Size: 2048, RefCount: 4},
						}},
					},
				}, nil
			},
		},
	}

	usageResult, storageUsage, err := agent.collectStorageUsage(context.Background())
	if err != nil {
		t.Fatalf("collectStorageUsage: %v", err)
	}
	if storageUsage.Images.TotalCount != 3 || storageUsage.Images.ReclaimableBytes != 512 {
		t.Fatalf("unexpected storage usage: %+v", storageUsage)
	}

	images, err := agent.collectImages(context.Background(), usageResult.Images.Items)
	if err != nil {
		t.Fatalf("collectImages: %v", err)
	}
	if len(images) != 1 || images[0].ID != "sha256:image1" || images[0].CreatedAt != createdAt {
		t.Fatalf("unexpected images: %+v", images)
	}
	if len(images[0].RepoTags) != 1 || images[0].RepoTags[0] != "repo/app:latest" {
		t.Fatalf("expected normalized repo tags, got %#v", images[0].RepoTags)
	}
	if images[0].SharedSizeBytes != 256 || images[0].Containers != 2 {
		t.Fatalf("image storage projection = %+v, want cached shared-size and container counts", images[0])
	}

	volumes, err := agent.collectVolumes(context.Background(), usageResult.Volumes.Items)
	if err != nil {
		t.Fatalf("collectVolumes: %v", err)
	}
	if len(volumes) != 1 || volumes[0].Name != "app-data" || volumes[0].SizeBytes != 2048 || volumes[0].RefCount != 4 {
		t.Fatalf("unexpected volumes: %+v", volumes)
	}

	networks, err := agent.collectNetworks(context.Background())
	if err != nil {
		t.Fatalf("collectNetworks: %v", err)
	}
	if len(networks) != 1 || networks[0].Name != "app-net" || !networks[0].EnableIPv4 || !networks[0].Attachable {
		t.Fatalf("unexpected networks: %+v", networks)
	}
	if len(networks[0].Subnets) != 1 || networks[0].Subnets[0].Subnet != "10.88.0.0/24" || networks[0].Subnets[0].Gateway != "10.88.0.1" {
		t.Fatalf("unexpected network subnets: %+v", networks[0].Subnets)
	}
}

func TestCollectSwarmNodesMapsManagerInventory(t *testing.T) {
	t.Parallel()
	createdAt := time.Date(2026, 5, 24, 8, 15, 0, 0, time.UTC)
	updatedAt := createdAt.Add(2 * time.Minute)
	agent := &Agent{
		logger: zerolog.Nop(),
		docker: &fakeDockerClient{
			nodeListFn: func(context.Context, dockerNodeListOptions) ([]swarmtypes.Node, error) {
				return []swarmtypes.Node{{
					ID: " node-1 ",
					Spec: swarmtypes.NodeSpec{
						Role:         swarmtypes.NodeRoleManager,
						Availability: swarmtypes.NodeAvailabilityActive,
						Annotations: swarmtypes.Annotations{
							Labels: map[string]string{"zone": "rack-a"},
						},
					},
					Description: swarmtypes.NodeDescription{
						Hostname: " manager-1 ",
						Platform: swarmtypes.Platform{
							OS:           "linux",
							Architecture: "amd64",
						},
						Resources: swarmtypes.Resources{
							NanoCPUs:    8_000_000_000,
							MemoryBytes: 32 * 1024 * 1024 * 1024,
						},
						Engine: swarmtypes.EngineDescription{
							EngineVersion: "27.5.1",
							Labels:        map[string]string{"engine": "primary"},
						},
					},
					Status: swarmtypes.NodeStatus{
						State:   swarmtypes.NodeStateReady,
						Message: "ready",
						Addr:    "192.0.2.10",
					},
					ManagerStatus: &swarmtypes.ManagerStatus{
						Leader:       true,
						Reachability: swarmtypes.ReachabilityReachable,
						Addr:         "192.0.2.10:2377",
					},
					Meta: swarmtypes.Meta{
						CreatedAt: createdAt,
						UpdatedAt: updatedAt,
					},
				}}, nil
			},
		},
	}

	nodes, err := agent.collectSwarmNodes(context.Background())
	if err != nil {
		t.Fatalf("collectSwarmNodes: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("expected one node, got %+v", nodes)
	}
	node := nodes[0]
	if node.ID != "node-1" || node.Hostname != "manager-1" || node.Role != string(swarmtypes.NodeRoleManager) {
		t.Fatalf("unexpected node identity: %+v", node)
	}
	if node.ManagerReachability != string(swarmtypes.ReachabilityReachable) || node.ManagerAddress != "192.0.2.10:2377" || !node.Leader {
		t.Fatalf("expected manager status to be preserved, got %+v", node)
	}
	if node.EngineVersion != "27.5.1" || node.NanoCPUs != 8_000_000_000 || node.MemoryBytes == 0 {
		t.Fatalf("expected engine capacity to be preserved, got %+v", node)
	}
	if node.Labels["zone"] != "rack-a" || node.EngineLabels["engine"] != "primary" {
		t.Fatalf("expected node labels to be preserved, got labels=%+v engine=%+v", node.Labels, node.EngineLabels)
	}
	if !node.CreatedAt.Equal(createdAt) || node.UpdatedAt == nil || !node.UpdatedAt.Equal(updatedAt) {
		t.Fatalf("expected timestamps to be preserved, got %+v", node)
	}
}

func TestCollectContainer(t *testing.T) {
	t.Parallel()
	logger := zerolog.Nop()

	t.Run("success with running container", func(t *testing.T) {
		stats := containertypes.StatsResponse{
			Read: time.Now(),
			CPUStats: containertypes.CPUStats{
				CPUUsage:    containertypes.CPUUsage{TotalUsage: 200000000},
				SystemUsage: 2000000000,
				OnlineCPUs:  2,
			},
			PreCPUStats: containertypes.CPUStats{
				CPUUsage:    containertypes.CPUUsage{TotalUsage: 100000000},
				SystemUsage: 1000000000,
			},
			MemoryStats: containertypes.MemoryStats{
				Usage: 1000000,
				Limit: 4000000,
				Stats: map[string]uint64{"cache": 200000},
			},
			Networks: map[string]containertypes.NetworkStats{
				"eth0": {RxBytes: 2048, TxBytes: 1024},
				"eth1": {RxBytes: 512, TxBytes: 256},
			},
			BlkioStats: containertypes.BlkioStats{
				IoServiceBytesRecursive: []containertypes.BlkioStatEntry{
					{Op: "Read", Value: 100},
					{Op: "Write", Value: 200},
				},
			},
		}

		sizeRw := int64(1234)
		sizeRoot := int64(5678)
		inspect := baseInspect()
		inspect.SizeRw = &sizeRw
		inspect.SizeRootFs = &sizeRoot
		inspect.State = &containertypes.State{
			Running:   true,
			StartedAt: time.Now().Add(-time.Minute).Format(time.RFC3339Nano),
			Health:    &containertypes.Health{Status: "healthy"},
		}
		inspect.Config.Env = []string{"PASSWORD=secret", "PATH=/bin"}
		inspect.Config.Image = "nginx@sha256:abc123"
		inspect.NetworkSettings.Networks["net1"].IPAddress = netip.MustParseAddr("10.0.0.2")
		inspect.Mounts = []containertypes.MountPoint{
			{Type: "bind", Source: "/data", Destination: "/data", RW: true},
		}

		agent := &Agent{
			cfg: Config{
				CollectDiskMetrics: true,
			},
			runtime:          RuntimePodman,
			logger:           logger,
			prevContainerCPU: make(map[string]cpuSample),
			registryChecker:  NewRegistryChecker(logger),
			docker: &fakeDockerClient{
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					return inspect, nil, nil
				},
				containerStatsOneShotFn: func(context.Context, string) (dockerStatsResponseReader, error) {
					return statsReader(t, stats), nil
				},
			},
		}

		summary := containertypes.Summary{
			ID:      "container-123456",
			Names:   []string{"/app"},
			Image:   "nginx@sha256:abc123",
			ImageID: "sha256:local",
			Created: time.Now().Add(-time.Hour).Unix(),
			State:   "running",
			Status:  "Up",
			Ports: []containertypes.PortSummary{
				{PrivatePort: 80, PublicPort: 8080, Type: "tcp", IP: netip.MustParseAddr("0.0.0.0")},
			},
			Labels: map[string]string{
				"io.podman.annotations.pod.name": "mypod",
			},
		}

		container, err := agent.collectContainer(context.Background(), summary)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if container.Name != "app" {
			t.Fatalf("expected name app, got %q", container.Name)
		}
		if container.Health != "healthy" {
			t.Fatalf("expected health status, got %q", container.Health)
		}
		if container.OOMKilled == nil || *container.OOMKilled {
			t.Fatalf("expected authoritative non-OOM state, got %v", container.OOMKilled)
		}
		if container.BlockIO == nil {
			t.Fatalf("expected block IO to be populated")
		}
		if container.Podman == nil || container.Podman.PodName != "mypod" {
			t.Fatalf("expected podman metadata")
		}
		if container.UpdateStatus == nil {
			t.Fatal("expected update status for digest-pinned image, got nil")
		}
		if container.UpdateStatus.Error == "" {
			t.Fatalf("expected update status for digest-pinned image, got empty error. Status: %+v", container.UpdateStatus)
		}
		if len(container.Networks) == 0 {
			t.Fatalf("expected networks to be populated")
		}
		if container.NetworkRXBytes != 2560 || container.NetworkTXBytes != 1280 {
			t.Fatalf("unexpected network totals: rx=%d tx=%d", container.NetworkRXBytes, container.NetworkTXBytes)
		}
	})

	t.Run("podman interval wins over conflicting compat percentage", func(t *testing.T) {
		epoch := time.Date(2026, 4, 9, 12, 0, 0, 0, time.UTC)
		inspect := baseInspect()
		inspect.State = &containertypes.State{
			Running:   true,
			StartedAt: epoch.Add(-time.Minute).Format(time.RFC3339Nano),
		}

		agent := &Agent{
			runtime: RuntimePodman,
			logger:  logger,
			prevContainerCPU: map[string]cpuSample{
				"container-123456": {
					totalUsage:  100_000_000,
					systemUsage: 1_000_000_000,
					onlineCPUs:  16,
					read:        epoch.Add(-time.Second),
					startedAt:   epoch.Add(-time.Minute),
				},
			},
			docker: &fakeDockerClient{
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					return inspect, nil, nil
				},
				containerStatsOneShotFn: func(context.Context, string) (dockerStatsResponseReader, error) {
					payload := `{
						"read":"2026-04-09T12:00:00Z",
						"cpu_stats":{
							"cpu_usage":{"total_usage":130000000},
							"system_cpu_usage":1010000000,
							"online_cpus":16,
							"cpu":0.32,
							"throttling_data":{}
						},
						"precpu_stats":{},
						"memory_stats":{"usage":1000000,"limit":4000000,"stats":{"cache":200000}},
						"blkio_stats":{"io_service_bytes_recursive":[]}
					}`
					return dockerStatsResponseReader{Body: io.NopCloser(strings.NewReader(payload))}, nil
				},
			},
		}

		container, err := agent.collectContainer(context.Background(), containertypes.Summary{
			ID:      "container-123456",
			Names:   []string{"/app"},
			Image:   "nginx:latest",
			ImageID: "sha256:local",
			Created: time.Now().Add(-time.Hour).Unix(),
			State:   "running",
			Status:  "Up",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if container.CPUPercent != 3 {
			t.Fatalf("expected Podman interval CPU 3%% despite cpu:0.32, got %f", container.CPUPercent)
		}
	})

	t.Run("stopped container clears sample", func(t *testing.T) {
		agent := &Agent{
			logger: logger,
			prevContainerCPU: map[string]cpuSample{
				"container-123456": {totalUsage: 1},
			},
			docker: &fakeDockerClient{
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					inspect := baseInspect()
					inspect.State = &containertypes.State{Running: false}
					return inspect, nil, nil
				},
			},
		}

		summary := containertypes.Summary{ID: "container-123456", Names: []string{"/app"}, State: "exited"}
		if _, err := agent.collectContainer(context.Background(), summary); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, ok := agent.prevContainerCPU["container1"]; ok {
			t.Fatalf("expected sample to be removed")
		}
	})

	t.Run("inspect error", func(t *testing.T) {
		agent := &Agent{
			docker: &fakeDockerClient{
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					return containertypes.InspectResponse{}, nil, errors.New("inspect failed")
				},
			},
			logger: logger,
		}

		if _, err := agent.collectContainer(context.Background(), containertypes.Summary{ID: "container-123456"}); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("stats error", func(t *testing.T) {
		agent := &Agent{
			docker: &fakeDockerClient{
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					inspect := baseInspect()
					inspect.State = &containertypes.State{Running: true}
					return inspect, nil, nil
				},
				containerStatsOneShotFn: func(context.Context, string) (dockerStatsResponseReader, error) {
					return dockerStatsResponseReader{}, errors.New("stats failed")
				},
			},
			logger: logger,
		}

		if _, err := agent.collectContainer(context.Background(), containertypes.Summary{ID: "container-123456"}); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("stats decode error", func(t *testing.T) {
		agent := &Agent{
			docker: &fakeDockerClient{
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					inspect := baseInspect()
					inspect.State = &containertypes.State{Running: true}
					return inspect, nil, nil
				},
				containerStatsOneShotFn: func(context.Context, string) (dockerStatsResponseReader, error) {
					return dockerStatsResponseReader{Body: io.NopCloser(strings.NewReader("{"))}, nil
				},
			},
			logger: logger,
		}

		if _, err := agent.collectContainer(context.Background(), containertypes.Summary{ID: "container-123456"}); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("oversized stats response", func(t *testing.T) {
		agent := &Agent{
			docker: &fakeDockerClient{
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					inspect := baseInspect()
					inspect.State = &containertypes.State{Running: true}
					return inspect, nil, nil
				},
				containerStatsOneShotFn: func(context.Context, string) (dockerStatsResponseReader, error) {
					return dockerStatsResponseReader{
						Body: io.NopCloser(strings.NewReader(strings.Repeat("x", maxContainerStatsBodyBytes+1))),
					}, nil
				},
			},
			logger: logger,
		}

		_, err := agent.collectContainer(context.Background(), containertypes.Summary{ID: "container-123456"})
		if err == nil || !strings.Contains(err.Error(), "response body exceeds") {
			t.Fatalf("collectContainer() error = %v, want response size limit error", err)
		}
	})

	t.Run("uptime negative clamped", func(t *testing.T) {
		future := time.Now().Add(5 * time.Minute).Format(time.RFC3339Nano)
		inspect := baseInspect()
		inspect.State = &containertypes.State{
			Running:   true,
			StartedAt: future,
		}

		stats := containertypes.StatsResponse{
			Read: time.Now(),
			CPUStats: containertypes.CPUStats{
				CPUUsage:    containertypes.CPUUsage{TotalUsage: 100},
				SystemUsage: 1000,
				OnlineCPUs:  1,
			},
			PreCPUStats: containertypes.CPUStats{
				CPUUsage:    containertypes.CPUUsage{TotalUsage: 100},
				SystemUsage: 1000,
			},
		}

		agent := &Agent{
			logger:           logger,
			prevContainerCPU: make(map[string]cpuSample),
			docker: &fakeDockerClient{
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					return inspect, nil, nil
				},
				containerStatsOneShotFn: func(context.Context, string) (dockerStatsResponseReader, error) {
					return statsReader(t, stats), nil
				},
			},
		}

		container, err := agent.collectContainer(context.Background(), containertypes.Summary{ID: "container-123456", Names: []string{"/app"}, State: "running"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if container.UptimeSeconds != 0 {
			t.Fatalf("expected uptime to be clamped to 0, got %d", container.UptimeSeconds)
		}
	})
}

func TestCollectContainers(t *testing.T) {
	t.Parallel()
	logger := zerolog.Nop()

	t.Run("list error", func(t *testing.T) {
		agent := &Agent{
			docker: &fakeDockerClient{
				containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
					return nil, errors.New("list failed")
				},
			},
			logger: logger,
		}

		if _, err := agent.collectContainers(context.Background()); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("filters and prune", func(t *testing.T) {
		agent := &Agent{
			logger:       logger,
			stateFilters: []string{"running"},
			allowedStates: map[string]struct{}{
				"running": {},
			},
			prevContainerCPU: map[string]cpuSample{
				"stale": {totalUsage: 1},
			},
			docker: &fakeDockerClient{
				containerListFunc: func(_ context.Context, opts dockerContainerListOptions) ([]containertypes.Summary, error) {
					if opts.Filters.Len() == 0 {
						t.Fatal("expected filters to be set")
					}
					return []containertypes.Summary{
						{ID: "running1", Names: []string{"/run"}, State: "running"},
						{ID: "exited1", Names: []string{"/exit"}, State: "exited"},
					}, nil
				},
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					return containertypes.InspectResponse{}, nil, errors.New("inspect failed")
				},
			},
		}

		containers, err := agent.collectContainers(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(containers) != 0 {
			t.Fatalf("expected no containers, got %d", len(containers))
		}
		if _, ok := agent.prevContainerCPU["stale"]; ok {
			t.Fatalf("expected stale sample to be pruned")
		}
	})
}

func TestPrimaryTargetAndHTTPClient(t *testing.T) {
	t.Parallel()
	t.Run("primary target empty", func(t *testing.T) {
		agent := &Agent{}
		if target := agent.primaryTarget(); target.URL != "" {
			t.Fatal("expected empty target")
		}
	})

	t.Run("http client selection", func(t *testing.T) {
		secure := &http.Client{}
		insecure := &http.Client{}
		agent := &Agent{
			httpClients: map[bool]*http.Client{
				false: secure,
				true:  insecure,
			},
		}
		if got := agent.httpClientFor(TargetConfig{InsecureSkipVerify: true}); got != insecure {
			t.Fatal("expected insecure client")
		}
		if got := agent.httpClientFor(TargetConfig{InsecureSkipVerify: false}); got != secure {
			t.Fatal("expected secure client")
		}
	})

	t.Run("custom trust client selection", func(t *testing.T) {
		custom := &http.Client{}
		target := TargetConfig{CACertPath: "/etc/pulse/ca.pem", ServerFingerprint: "abc"}
		agent := &Agent{
			httpClients: map[bool]*http.Client{false: {}},
			trustedHTTPClients: map[string]*http.Client{
				targetTrustKey(target): custom,
			},
		}
		if got := agent.httpClientFor(target); got != custom {
			t.Fatal("expected target-specific trust client")
		}
	})

	t.Run("http client fallback", func(t *testing.T) {
		agent := &Agent{
			httpClients: map[bool]*http.Client{},
		}
		got := agent.httpClientFor(TargetConfig{InsecureSkipVerify: true})
		if got == nil {
			t.Fatal("expected fallback client")
		}
	})

	t.Run("http client fallback prefers secure", func(t *testing.T) {
		secure := &http.Client{}
		agent := &Agent{
			httpClients: map[bool]*http.Client{
				false: secure,
			},
		}
		got := agent.httpClientFor(TargetConfig{InsecureSkipVerify: true})
		if got != secure {
			t.Fatal("expected secure fallback client")
		}
	})

	t.Run("http client fallback prefers insecure", func(t *testing.T) {
		insecure := &http.Client{}
		agent := &Agent{
			httpClients: map[bool]*http.Client{
				true: insecure,
			},
		}
		got := agent.httpClientFor(TargetConfig{InsecureSkipVerify: false})
		if got != insecure {
			t.Fatal("expected insecure fallback client")
		}
	})
}

func TestNewHTTPClient(t *testing.T) {
	t.Parallel()
	client := newHTTPClient(true)
	if client.Transport == nil {
		t.Fatal("expected transport")
	}
	transport := client.Transport.(*http.Transport)
	if !transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("expected insecure skip verify true")
	}
}

func TestNewHTTPClientWithTrustRejectsInvalidCABundle(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "invalid-ca.pem")
	if err := os.WriteFile(path, []byte("not a certificate"), 0o600); err != nil {
		t.Fatalf("write invalid CA: %v", err)
	}
	if _, err := newHTTPClientWithTrust(path, false, ""); err == nil {
		t.Fatal("expected invalid custom CA bundle to fail")
	}
}

func TestAgentClose(t *testing.T) {
	t.Parallel()
	closed := false
	agent := &Agent{
		docker: &fakeDockerClient{
			closeFn: func() error {
				closed = true
				return nil
			},
		},
	}

	if err := agent.Close(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !closed {
		t.Fatal("expected docker Close to be called")
	}
}

// An image built or loaded on the host has no RepoDigests, so no registry
// holds it. The agent used to ask Docker Hub anyway and reported the 401 for
// the unknown repository as a failed check on every cycle.
func TestCollectContainerReportsLocallyBuiltImageWithoutRegistryCheck(t *testing.T) {
	t.Parallel()
	inspect := baseInspect()
	inspect.State = &containertypes.State{Running: false, Status: "exited"}
	inspect.Config.Image = "local/proxmox-backup-server:4.2.3-1-20260729"
	summary := containertypes.Summary{
		ID:      "container-pbs",
		Names:   []string{"/pbs"},
		Image:   "local/proxmox-backup-server:4.2.3-1-20260729",
		ImageID: "sha256:pbslocal",
		State:   "exited",
		Status:  "Exited (0) 1 minute ago",
	}

	checker := NewRegistryChecker(zerolog.Nop())
	checker.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Errorf("unexpected registry request to %s", req.URL)
		return nil, errors.New("offline")
	})}
	agent := &Agent{
		logger:           zerolog.Nop(),
		prevContainerCPU: make(map[string]cpuSample),
		registryChecker:  checker,
		docker: &fakeDockerClient{
			containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
				return inspect, nil, nil
			},
			imageInspectWithRawFn: func(context.Context, string) (imagetypes.InspectResponse, []byte, error) {
				return imagetypes.InspectResponse{Architecture: "amd64", Os: "linux"}, nil, nil
			},
		},
	}

	container, err := agent.collectContainer(context.Background(), summary)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	status := container.UpdateStatus
	if status == nil || status.UpdateAvailable || status.Error != localImageUpdateStatus {
		t.Fatalf("locally built image reported %+v, want the %q state", status, localImageUpdateStatus)
	}
}

// Docker's containerd image store lists a RepoDigest for an image that was
// only ever built here, and none for a pulled image whose tag has moved on
// while a container still runs it. Both used to read as the opposite.
func TestCollectContainerReadsImageOriginFromContainerdStore(t *testing.T) {
	t.Parallel()
	const running = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	const published = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	pulled := &imagetypes.Identity{Pull: []imagetypes.PullIdentity{{Repository: "registry.example.com/app"}}}
	built := &imagetypes.Identity{Build: []imagetypes.BuildIdentity{{Ref: "abc"}}}
	builtAndPushed := &imagetypes.Identity{Build: built.Build, Pull: pulled.Pull}
	for _, tc := range []struct {
		name        string
		image       string
		identity    *imagetypes.Identity
		repoDigests []string
		wantUpdate  bool
		wantError   string
	}{
		{"built here", "myapp:1", built, []string{"myapp@" + running}, false, localImageUpdateStatus},
		{"built and pushed in one step", "registry.example.com/app:1", built, []string{"registry.example.com/app@" + running}, true, ""},
		{"built here and pushed", "registry.example.com/app:1", builtAndPushed, []string{"registry.example.com/app@" + running}, true, ""},
		{"pulled and still tagged", "registry.example.com/app:1", pulled, []string{"registry.example.com/app@" + running}, true, ""},
		{"pulled and left untagged by a newer pull", "registry.example.com/app:1", pulled, nil, true, ""},
		{"untagged with no recorded origin", "registry.example.com/app:1", nil, nil, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inspect := baseInspect()
			inspect.State = &containertypes.State{Running: false, Status: "exited"}
			inspect.Config.Image = tc.image
			checker := NewRegistryChecker(zerolog.Nop())
			checker.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				header := http.Header{}
				header.Set("Docker-Content-Digest", published)
				header.Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
				return &http.Response{StatusCode: http.StatusOK, Header: header, Body: http.NoBody, Request: req}, nil
			})}
			agent := &Agent{
				logger:           zerolog.Nop(),
				prevContainerCPU: make(map[string]cpuSample),
				registryChecker:  checker,
				docker: &fakeDockerClient{
					containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
						return inspect, nil, nil
					},
					imageInspectWithRawFn: func(context.Context, string) (imagetypes.InspectResponse, []byte, error) {
						return imagetypes.InspectResponse{
							ID: running, Architecture: "amd64", Os: "linux", RepoDigests: tc.repoDigests,
							Descriptor: &ocispec.Descriptor{Digest: running}, Identity: tc.identity,
						}, nil, nil
					},
				},
			}
			container, err := agent.collectContainer(context.Background(), containertypes.Summary{
				ID: "container-app", Names: []string{"/app"}, Image: running, ImageID: running, State: "exited",
			})
			if err != nil {
				t.Fatal(err)
			}
			status := container.UpdateStatus
			if status == nil || status.UpdateAvailable != tc.wantUpdate || status.Error != tc.wantError {
				t.Fatalf("status = %+v, want update %v and error %q", status, tc.wantUpdate, tc.wantError)
			}
			if tc.wantUpdate && (status.CurrentDigest != running || status.LatestDigest != published) {
				t.Fatalf("digests = %s to %s, want %s to %s", status.CurrentDigest, status.LatestDigest, running, published)
			}
		})
	}
}

// A failed image inspect leaves the local digest unknown. Comparing an empty
// digest reported "no update available", which the server treats as an
// affirmative clear, so a pending update alert resolved and re-fired a whole
// delay later (#2353). The last good inspect of the same image ID stands in;
// without one the status stays unknown.
func TestCollectContainerKeepsUpdateStatusWhenImageInspectFails(t *testing.T) {
	t.Parallel()
	const imageID = "sha256:mongo7local"
	inspect := baseInspect()
	inspect.State = &containertypes.State{Running: false, Status: "exited"}
	inspect.Config.Image = "mongo:7"
	summary := containertypes.Summary{
		ID:      "container-mongo",
		Names:   []string{"/unifi-db"},
		Image:   imageID, // The daemon lists only the old ID after the tag moves.
		ImageID: imageID,
		State:   "exited",
		Status:  "Exited (0) 1 minute ago",
	}

	newChecker := func(t *testing.T) *RegistryChecker {
		checker := NewRegistryChecker(zerolog.Nop())
		checker.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			t.Errorf("unexpected registry request to %s", req.URL)
			return nil, errors.New("offline")
		})}
		registry, repository, tag := parseImageReference("mongo:7")
		checker.cacheDigestResult(registry+"/"+repository+":"+tag+"|amd64/linux/", "sha256:new", "sha256:new")
		// A failed inspect also loses the platform; seed that lookup too so the
		// registry answer is available offline, as it would be in production.
		checker.cacheDigestResult(registry+"/"+repository+":"+tag+"|//", "sha256:new", "sha256:new")
		return checker
	}
	inspectFails := false
	newAgent := func(checker *RegistryChecker) *Agent {
		return &Agent{
			logger:           zerolog.Nop(),
			prevContainerCPU: make(map[string]cpuSample),
			registryChecker:  checker,
			docker: &fakeDockerClient{
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					return inspect, nil, nil
				},
				imageInspectWithRawFn: func(context.Context, string) (imagetypes.InspectResponse, []byte, error) {
					if inspectFails {
						return imagetypes.InspectResponse{}, nil, context.DeadlineExceeded
					}
					return imagetypes.InspectResponse{
						RepoDigests:  []string{"docker.io/library/mongo@sha256:old"},
						Architecture: "amd64",
						Os:           "linux",
					}, nil, nil
				},
			},
		}
	}

	checker := newChecker(t)
	agent := newAgent(checker)
	container, err := agent.collectContainer(context.Background(), summary)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if status := container.UpdateStatus; status == nil || !status.UpdateAvailable || status.CurrentDigest != "sha256:old" {
		t.Fatalf("baseline update status = %+v, want an available update from sha256:old", status)
	}

	if container.Image != "mongo:7" {
		t.Fatalf("image = %q, want configured tag after the registry tag moved", container.Image)
	}
	inspectFails = true
	container, err = agent.collectContainer(context.Background(), summary)
	if err != nil {
		t.Fatalf("collect with failed image inspect: %v", err)
	}
	if status := container.UpdateStatus; status == nil || !status.UpdateAvailable || status.Error != "" || status.CurrentDigest != "sha256:old" {
		t.Fatalf("failed image inspect reported %+v, want the same available update", status)
	}

	// A fresh agent has no earlier inspect to fall back on.
	container, err = newAgent(newChecker(t)).collectContainer(context.Background(), summary)
	if err != nil {
		t.Fatalf("collect without a remembered image: %v", err)
	}
	if container.UpdateStatus != nil {
		t.Fatalf("unknown local digest reported %+v, want no update status", container.UpdateStatus)
	}

	// Images no longer used by a collected container are forgotten.
	checker.pruneLocalImages(map[string]struct{}{"sha256:other": {}})
	if _, ok := checker.lastLocalImage(imageID); ok {
		t.Fatal("pruned image digests are still remembered")
	}
}

func TestAgentCollectImageRepoDigestsIncludesEveryLocalDigest(t *testing.T) {
	t.Parallel()
	agent := &Agent{
		docker: &fakeDockerClient{
			imageInspectWithRawFn: func(context.Context, string) (imagetypes.InspectResponse, []byte, error) {
				return imagetypes.InspectResponse{
					RepoDigests: []string{
						"docker.io/library/postgres@sha256:44c4",
						"docker.io/library/postgres@sha256:cf78",
					},
					Architecture: "amd64",
					Os:           "linux",
				}, nil, nil
			},
		},
		logger: zerolog.New(io.Discard),
	}

	digests, arch, os, _ := agent.getImageRepoDigests(context.Background(), "image-id", "postgres:16.15-alpine3.24")
	if len(digests) != 2 || digests[0] != "sha256:44c4" || digests[1] != "sha256:cf78" {
		t.Fatalf("digests = %v, want both local RepoDigests", digests)
	}
	if arch != "amd64" || os != "linux" {
		t.Fatalf("platform = %q/%q, want amd64/linux", arch, os)
	}
}

func TestBuildReportKeepsInventoryListsTheDaemonFailedToReturn(t *testing.T) {
	swap(t, &hostmetricsCollectWithDiskFilters, func(context.Context, []string, []string) (hostmetrics.Snapshot, error) {
		return hostmetrics.Snapshot{}, nil
	})
	failing := false
	read := func() error {
		if failing {
			return errors.New("daemon busy")
		}
		return nil
	}
	agent := &Agent{
		cfg:    Config{AgentID: "docker-agent-1", Interval: 30 * time.Second},
		logger: zerolog.Nop(),
		docker: &fakeDockerClient{
			infoFunc: func(context.Context) (systemtypes.Info, error) {
				return systemtypes.Info{ID: "daemon", Name: "host"}, nil
			},
			imageListFn: func(context.Context, dockerImageListOptions) ([]imagetypes.Summary, error) {
				return []imagetypes.Summary{{ID: "sha256:image1"}}, read()
			},
			volumeListFn: func(context.Context, dockerVolumeListOptions) ([]volumetypes.Volume, error) {
				return []volumetypes.Volume{{Name: "data"}}, read()
			},
			networkListFn: func(context.Context, dockerNetworkListOptions) ([]networktypes.Summary, error) {
				return []networktypes.Summary{{Network: networktypes.Network{ID: "net1"}}}, read()
			},
		},
	}
	for _, failing = range []bool{false, true} {
		report, err := agent.buildReport(context.Background())
		if err != nil {
			t.Fatalf("buildReport() failed: %v", err)
		}
		if len(report.Images) != 1 || len(report.Volumes) != 1 || len(report.Networks) != 1 {
			t.Fatalf("daemon failing=%v: images=%d volumes=%d networks=%d, want 1 of each",
				failing, len(report.Images), len(report.Volumes), len(report.Networks))
		}
	}
}
