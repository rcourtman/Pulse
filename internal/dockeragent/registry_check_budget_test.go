package dockeragent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	imagetypes "github.com/moby/moby/api/types/image"
	networktypes "github.com/moby/moby/api/types/network"
	systemtypes "github.com/moby/moby/api/types/system"
	"github.com/rcourtman/pulse-go-rewrite/internal/hostmetrics"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog"
)

// budgetTestAgent lists count exited containers, each on its own image so no
// registry answer is shared through the cache.
func budgetTestAgent(t *testing.T, count int, checker *RegistryChecker) *Agent {
	t.Helper()
	summaries := make([]containertypes.Summary, 0, count)
	for i := 0; i < count; i++ {
		summaries = append(summaries, containertypes.Summary{
			ID:      fmt.Sprintf("container-%d", i),
			Names:   []string{fmt.Sprintf("/app%d", i)},
			Image:   fmt.Sprintf("registry.example.test/team/app%d:1", i),
			ImageID: fmt.Sprintf("sha256:local%d", i),
			State:   "exited",
			Status:  "Exited (0) 1 minute ago",
		})
	}
	byID := make(map[string]containertypes.Summary, count)
	for _, summary := range summaries {
		byID[summary.ID] = summary
	}
	return &Agent{
		logger:           zerolog.Nop(),
		prevContainerCPU: make(map[string]cpuSample),
		registryChecker:  checker,
		docker: &fakeDockerClient{
			containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
				return summaries, nil
			},
			containerInspectWithRawFn: func(_ context.Context, id string, _ bool) (containertypes.InspectResponse, []byte, error) {
				inspect := baseInspect()
				inspect.Name = byID[id].Names[0]
				inspect.Image = byID[id].ImageID
				inspect.State = &containertypes.State{Running: false, Status: "exited"}
				inspect.Config.Image = byID[id].Image
				return inspect, nil, nil
			},
			imageInspectWithRawFn: func(_ context.Context, imageID string) (imagetypes.InspectResponse, []byte, error) {
				name := strings.TrimPrefix(imageID, "sha256:local")
				return imagetypes.InspectResponse{
					ID:           imageID,
					RepoDigests:  []string{"registry.example.test/team/app" + name + "@sha256:old"},
					Architecture: "amd64",
					Os:           "linux",
				}, nil, nil
			},
		},
	}
}

// A registry (or the proxy in front of it) that accepts the request and never
// answers must not hold the collection cycle: lookups past the cycle budget
// are deferred, every container is still reported, and the deferred ones
// carry no update status rather than a false "no update".
func TestCollectContainersDefersRegistryLookupsPastCycleBudget(t *testing.T) {
	t.Parallel()
	var requests atomic.Int64
	checker := NewRegistryChecker(zerolog.Nop())
	checker.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}

	const count = 5
	agent := budgetTestAgent(t, count, checker)
	agent.registryLookupCap = 500 * time.Millisecond
	agent.registryLookupMax = 600 * time.Millisecond

	start := time.Now()
	containers, err := agent.collectContainers(context.Background())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("collectContainers: %v", err)
	}
	if len(containers) != count {
		t.Fatalf("collected %d containers, want all %d despite the stalled registry", len(containers), count)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("collection took %s with a stalled registry; the lookup budget did not bound it", elapsed)
	}

	checkedWithError, deferred := 0, 0
	for _, container := range containers {
		switch {
		case container.UpdateStatus == nil:
			deferred++
		case container.UpdateStatus.Error != "" && !container.UpdateStatus.UpdateAvailable:
			checkedWithError++
		default:
			t.Fatalf("container %s reported %+v from a registry that never answered", container.Name, container.UpdateStatus)
		}
	}
	if checkedWithError == 0 || deferred == 0 || checkedWithError+deferred != count {
		t.Fatalf("checked=%d deferred=%d, want some lookups attempted and the rest deferred", checkedWithError, deferred)
	}
	if got := int(agent.registryDeferred.Load()); got != deferred {
		t.Fatalf("recorded %d deferred lookups, want %d", got, deferred)
	}
	if requests.Load() == 0 {
		t.Fatal("no registry request was attempted")
	}

	summary := summarizeManualUpdateCheckWithDeferred(agentsdocker.Report{Containers: containers}, int(agent.registryDeferred.Load()))
	if !strings.Contains(summary, fmt.Sprintf("%d deferred to the next report", deferred)) || strings.Contains(summary, "skipped") {
		t.Fatalf("manual check summary = %q, want deferred lookups reported as deferred, not skipped", summary)
	}

	// The next cycle answers attempted lookups from the error cache and spends
	// its budget on the ones deferred before, so the host converges.
	containers, err = agent.collectContainers(context.Background())
	if err != nil {
		t.Fatalf("second collectContainers: %v", err)
	}
	nextChecked := 0
	for _, container := range containers {
		if container.UpdateStatus != nil {
			nextChecked++
		}
	}
	if nextChecked <= checkedWithError {
		t.Fatalf("second cycle has %d containers with a status, want more than the first cycle's %d", nextChecked, checkedWithError)
	}
}

// Cache hits cost no budget, and an unspent budget changes nothing.
func TestCollectContainersRegistryBudgetLeavesFastLookupsAlone(t *testing.T) {
	t.Parallel()
	checker := NewRegistryChecker(zerolog.Nop())
	checker.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Errorf("unexpected registry request to %s", req.URL)
		return nil, errors.New("offline")
	})}
	const count = 3
	for i := 0; i < count; i++ {
		registry, repository, tag := parseImageReference(fmt.Sprintf("registry.example.test/team/app%d:1", i))
		checker.cacheDigestResult(registry+"/"+repository+":"+tag+"|amd64/linux/", "sha256:new", "sha256:new")
	}
	agent := budgetTestAgent(t, count, checker)

	containers, err := agent.collectContainers(context.Background())
	if err != nil {
		t.Fatalf("collectContainers: %v", err)
	}
	if len(containers) != count {
		t.Fatalf("collected %d containers, want %d", len(containers), count)
	}
	for _, container := range containers {
		if status := container.UpdateStatus; status == nil || !status.UpdateAvailable || status.Error != "" {
			t.Fatalf("container %s update status = %+v, want the cached available update", container.Name, status)
		}
	}
	if got := agent.registryDeferred.Load(); got != 0 {
		t.Fatalf("deferred %d lookups with an unspent budget", got)
	}
}

// When the cycle context ends partway through the container walk, the
// containers after that point fail on the dead context. Reporting the partial
// list as the full inventory would delete them in Pulse, so the walk fails.
func TestCollectContainersFailsWhenCycleEndsMidWalk(t *testing.T) {
	t.Parallel()
	checker := NewRegistryChecker(zerolog.Nop())
	checker.SetEnabled(false)
	agent := budgetTestAgent(t, 4, checker)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := agent.docker.(*fakeDockerClient)
	inspect := fake.containerInspectWithRawFn
	fake.containerInspectWithRawFn = func(callCtx context.Context, id string, size bool) (containertypes.InspectResponse, []byte, error) {
		if id == "container-1" {
			cancel()
		}
		if err := callCtx.Err(); err != nil {
			return containertypes.InspectResponse{}, nil, err
		}
		return inspect(callCtx, id, size)
	}

	containers, err := agent.collectContainers(ctx)
	if !errors.Is(err, errCollectCycleIncomplete) || !errors.Is(err, context.Canceled) {
		t.Fatalf("collectContainers error = %v, want an incomplete-cycle error wrapping the context error", err)
	}
	if containers != nil {
		t.Fatalf("returned %d containers from an incomplete walk", len(containers))
	}
	if isDockerDaemonUnavailable(err) {
		t.Fatalf("incomplete cycle %v was classified as a lost daemon and would force a runtime reconnect", err)
	}
}

// A section collected after the cycle deadline comes back empty and would be
// omitted from the report, which Pulse reads as "none left"; the build fails
// instead so the previous inventory stays.
func TestBuildReportFailsWhenCycleEndsBeforeInventoryCompletes(t *testing.T) {
	swap(t, &hostmetricsCollectWithDiskFilters, func(context.Context, []string, []string) (hostmetrics.Snapshot, error) {
		return hostmetrics.Snapshot{}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent := &Agent{
		cfg: Config{AgentID: "docker-agent-1", Interval: 30 * time.Second},
		docker: &fakeDockerClient{
			infoFunc: func(context.Context) (systemtypes.Info, error) {
				return systemtypes.Info{ID: "daemon", ServerVersion: "24.0.0"}, nil
			},
			networkListFn: func(callCtx context.Context, _ dockerNetworkListOptions) ([]networktypes.Summary, error) {
				cancel()
				return nil, callCtx.Err()
			},
		},
		logger: zerolog.Nop(),
	}

	report, err := agent.buildReport(ctx)
	if !errors.Is(err, errCollectCycleIncomplete) || !errors.Is(err, context.Canceled) {
		t.Fatalf("buildReport error = %v, want an incomplete-cycle error", err)
	}
	if report.Agent.ID != "" {
		t.Fatalf("buildReport returned a report (%+v) for an incomplete cycle", report.Agent)
	}
}

func TestRegistryCheckBudgetNilIsUnlimited(t *testing.T) {
	t.Parallel()
	var budget *registryCheckBudget
	ctx := context.Background()
	checkCtx, cancel, ok := budget.begin(ctx)
	defer cancel()
	if !ok || checkCtx != ctx {
		t.Fatal("nil budget must run the lookup on the caller's context")
	}
	if budget.deferredCount() != 0 {
		t.Fatal("nil budget reported deferred lookups")
	}
}
