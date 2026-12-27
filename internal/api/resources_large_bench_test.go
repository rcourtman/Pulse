package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// largeFleetSnapshot is 40 Proxmox nodes with 2,500 guests, 40 Docker hosts
// with 1,600 containers and 100 machines running the agent.
func largeFleetSnapshot(now time.Time) *models.State {
	state := models.NewState()
	nodes := make([]models.Node, 40)
	for i := range nodes {
		nodes[i] = models.Node{ID: fmt.Sprintf("pve1:node%d", i), Name: fmt.Sprintf("node%d", i), Instance: "pve1", Status: "online",
			CPU: 0.3, Memory: models.Memory{Usage: 50, Total: 64 << 30, Used: 32 << 30}, Disk: models.Disk{Usage: 40, Total: 500 << 30, Used: 200 << 30}, LastSeen: now}
	}
	state.UpdateNodesForInstance("pve1", nodes)
	vms := make([]models.VM, 1700)
	for i := range vms {
		node := fmt.Sprintf("node%d", i%len(nodes))
		vms[i] = models.VM{ID: fmt.Sprintf("pve1:%s:%d", node, 1000+i), VMID: 1000 + i, Name: fmt.Sprintf("vm-%d", i), Node: node, Instance: "pve1",
			Status: "running", Type: "qemu", CPU: 0.2, Tags: []string{"prod", "team-a"}, IPAddresses: []string{fmt.Sprintf("10.1.%d.%d", i/250, i%250+1)},
			Memory: models.Memory{Usage: 50, Total: 4 << 30, Used: 2 << 30}, Disk: models.Disk{Usage: 30, Total: 50 << 30, Used: 15 << 30}, LastSeen: now}
	}
	state.UpdateVMsForInstance("pve1", vms)
	containers := make([]models.Container, 800)
	for i := range containers {
		node := fmt.Sprintf("node%d", i%len(nodes))
		containers[i] = models.Container{ID: fmt.Sprintf("pve1:%s:%d", node, 5000+i), VMID: 5000 + i, Name: fmt.Sprintf("ct-%d", i), Node: node, Instance: "pve1",
			Status: "running", Type: "lxc", CPU: 0.1, Tags: []string{"prod"},
			Memory: models.Memory{Usage: 50, Total: 2 << 30, Used: 1 << 30}, Disk: models.Disk{Usage: 30, Total: 20 << 30, Used: 6 << 30}, LastSeen: now}
	}
	state.UpdateContainersForInstance("pve1", containers)
	for h := 0; h < 40; h++ {
		host := models.DockerHost{ID: fmt.Sprintf("docker-%d", h), AgentID: fmt.Sprintf("agent-docker-%d", h), Hostname: fmt.Sprintf("docker%d", h),
			DisplayName: fmt.Sprintf("docker%d", h), Status: "online", LastSeen: now, Runtime: "docker"}
		for c := 0; c < 40; c++ {
			host.Containers = append(host.Containers, models.DockerContainer{ID: fmt.Sprintf("%064x", h*1000+c+1), Name: fmt.Sprintf("app-%d-%d", h, c),
				Image: "registry.example/app:1", State: "running", Status: "Up 3 days", CPUPercent: 3, MemoryUsage: 1 << 28, MemoryLimit: 1 << 30,
				Labels:   map[string]string{"com.docker.compose.project": "stack", "com.docker.compose.service": fmt.Sprintf("svc%d", c)},
				Networks: []models.DockerContainerNetworkLink{{Name: "bridge", IPv4: "172.17.0.2"}}})
		}
		state.UpsertDockerHost(host)
	}
	for h := 0; h < 100; h++ {
		state.UpsertHost(models.Host{ID: fmt.Sprintf("host-%d", h), Hostname: fmt.Sprintf("machine%d", h), DisplayName: fmt.Sprintf("machine%d", h),
			Platform: "linux", Status: "online", LastSeen: now, MachineID: fmt.Sprintf("machine-id-%d", h)})
	}
	state.LastUpdate = now
	return state
}

// registryReadingChecker costs a page what the real guest and Docker
// executors do: one registry lookup for the whole pass.
type registryReadingChecker struct{ handlers *ResourceHandlers }

func (c registryReadingChecker) BeginAvailabilityBatch(ctx context.Context) context.Context {
	return withAgentLookupMemo(ctx)
}

func (c registryReadingChecker) CheckActionAvailable(ctx context.Context, req unified.ActionRequest, _ unified.Resource) unified.ResourceActionReadiness {
	_, _ = passRegistry(ctx, c.handlers)
	return unified.ResourceActionReadiness{Name: req.CapabilityName, Available: true}
}

// BenchmarkResourcesLargeFleet serves the resource routes from a real monitor
// and its live resource store. "settled" requests find the generation already
// built; "refreshed" ones each follow a new poll.
func BenchmarkResourcesLargeFleet(b *testing.B) {
	suppressBenchLogs(b)
	state := largeFleetSnapshot(time.Now().UTC())
	adapter := unified.NewMonitorAdapter(nil)
	monitor := &monitoring.Monitor{}
	setBenchUnexportedField(b, monitor, "state", state)
	monitor.SetResourceStore(adapter)
	// Publish only when the benchmark says so, not every two seconds.
	publish := func() {
		adapter.PopulateFromSnapshot(state.GetSnapshot())
		setBenchUnexportedField(b, adapter, "lastRebuiltAt", adapter.LastRebuiltAt().Add(time.Hour))
	}
	publish()

	handlers := NewResourceHandlers(&config.Config{DataPath: b.TempDir()})
	b.Cleanup(func() { _ = handlers.CloseStores() })
	handlers.SetStateProvider(monitor)
	handlers.SetActionAvailabilityChecker(registryReadingChecker{handlers: handlers})
	resources, _ := monitor.UnifiedResourceSnapshot()
	var vmID string
	for _, resource := range resources {
		if resource.Type == unified.ResourceTypeVM {
			vmID = resource.ID
			break
		}
	}
	b.Logf("%d resources", len(resources))

	get := func(path string) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		switch path {
		case "/api/resources/stats":
			handlers.HandleStats(rec, req)
		case "/api/resources/" + vmID:
			handlers.HandleGetResource(rec, req)
		default:
			handlers.HandleListResources(rec, req)
		}
		if rec.Code != http.StatusOK {
			b.Errorf("%s: status %d: %s", path, rec.Code, rec.Body.String())
		}
	}
	for name, path := range map[string]string{
		"page": "/api/resources?limit=100", "vms": "/api/resources?type=vm&limit=100", "one": "/api/resources?page=1&limit=1",
		"stats": "/api/resources/stats", "detail": "/api/resources/" + vmID,
	} {
		b.Run("settled/"+name, func(b *testing.B) {
			get(path)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				get(path)
			}
		})
	}
	for _, readers := range []int{1, 8} {
		b.Run(fmt.Sprintf("refreshed/%d-pages-at-once", readers), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				publish()
				_, _ = monitor.UnifiedResourceSnapshot() // the poll's own cost, not the API's
				b.StartTimer()
				var pages sync.WaitGroup
				for page := 1; page <= readers; page++ {
					pages.Add(1)
					go func() {
						defer pages.Done()
						get(fmt.Sprintf("/api/resources?limit=100&page=%d", page))
					}()
				}
				pages.Wait()
			}
		})
	}
}
