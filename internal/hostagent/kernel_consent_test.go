package hostagent

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog"
	gohost "github.com/shirou/gopsutil/v4/host"
)

func kernelFixture() *host.KernelInventory {
	return &host.KernelInventory{Images: []host.KernelImage{{Package: "linux-image-6.8.0-31-generic", Version: "6.8.0-31.31", Architecture: "amd64", Release: "6.8.0-31-generic"}}}
}

func TestKernelInventoryConsentAndCache(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		apt, kernel   bool
	}{
		{"default", "dev", false, false}, {"APT only", "dev", true, false}, {"kernel only", "dev", false, true},
		{"dual opt in", "dev", true, true}, {"release agent", "6.12.0", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := New(Config{StateDir: t.TempDir(), APIToken: "fixture", AgentVersion: tc.version, EnableAPTUpdateChecks: tc.apt,
				EnableKernelInventory: tc.kernel, LogLevel: zerolog.Disabled, RunOnce: true,
				Collector: &mockCollector{hostInfoFn: func(context.Context) (*gohost.InfoStat, error) {
					return &gohost.InfoStat{HostID: "fixture", Hostname: "fixture", Platform: "ubuntu", KernelVersion: "running"}, nil
				}}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { a.stopCommandClient(true) })
			a.storageCleanup = nil
			want := tc.apt && tc.kernel && DevelopmentPackageInspection(tc.version)
			if (a.packageUpdates != nil) != tc.apt || a.kernelInventoryEnabled() != want {
				t.Fatal("wrong consent")
			}
			calls := 0
			now := time.Now()
			if tc.apt {
				mgr := a.packageUpdates.(*packageUpdateInspector).manager
				if (mgr.kernelInventory != nil) != want {
					t.Fatal("wrong inventory authority")
				}
				mgr.now = func() time.Time { return now }
				mgr.aptMetadata = nil
				mgr.lookPath = func(string) (string, error) { return "/fixture", nil }
				mgr.stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
				mgr.run = func(context.Context, []string, string, ...string) packageUpdateCommandResult {
					return packageUpdateCommandResult{}
				}
				if want {
					mgr.kernelInventory = func(context.Context) *host.KernelInventory {
						calls++
						if calls > 1 {
							return &host.KernelInventory{Unverified: true}
						}
						return kernelFixture()
					}
				}
			}
			for i := 0; i < 3; i++ {
				if i == 2 {
					now = now.Add(packageUpdateCacheTTL)
				}
				r, err := a.buildReport(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				s := r.Host.PackageUpdates
				if r.Host.KernelInventoryEnabled != want || (s != nil) != tc.apt || r.Host.KernelVersion != "running" {
					t.Fatal("unexpected report")
				}
				if s == nil {
					continue
				}
				if (s.KernelInventory != nil) != want || s.PendingCount != 0 || s.Error != "" || s.InventoryHash != aptUpgradeInventoryHash("") {
					t.Fatal("changed ordinary APT result")
				}
				if !want {
					continue
				}
				k := s.KernelInventory
				if i < 2 {
					if calls != 1 || len(k.Images) != 1 || k.Images[0].Release != "6.8.0-31-generic" {
						t.Fatalf("cache %+v calls %d", k, calls)
					}
					k.Images[0].Release = "mutation"
				} else if calls != 2 || !k.Unverified || len(k.Images) != 0 {
					t.Fatal("failed refresh retained stale images")
				}
			}
		})
	}
}

func TestKernelInventoryQueueConsent(t *testing.T) {
	for _, tc := range []struct {
		name, version, oldVersion string
		apt, kernel, oldKernel    bool
		oldAPT                    *bool
	}{
		{"both allowed", "dev", "dev", true, true, true, new(true)},
		{"kernel revoked", "dev", "dev", true, false, true, new(true)},
		{"APT revoked", "dev", "dev", false, true, true, new(true)},
		{"missing prior kernel consent", "dev", "dev", true, true, false, new(true)},
		{"missing prior APT consent", "dev", "dev", true, true, true, nil},
		{"prior denial", "dev", "dev", true, true, true, new(false)},
		{"changed build", "6.12.0", "dev", true, true, true, new(true)},
		{"prior release", "dev", "6.12.0", true, true, true, new(true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Agent{agentVersion: tc.version, stateDir: t.TempDir(), logger: zerolog.Nop(), cfg: Config{EnableAPTUpdateChecks: tc.apt, EnableKernelInventory: tc.kernel},
				reportBuffer: utils.New[host.Report](2), observerReporters: []*observerReporter{{target: ObserverTarget{ID: "second"}, reportBuffer: utils.New[host.Report](2)}}}
			r := host.Report{Agent: host.AgentInfo{Version: tc.oldVersion}, Host: host.HostInfo{APTChecksEnabled: tc.oldAPT, KernelInventoryEnabled: tc.oldKernel,
				PackageUpdates: &host.PackageUpdateStatus{Manager: "apt", Supported: true, PendingCount: 1, KernelInventory: kernelFixture()}}}
			a.reportBuffer.Push(r)
			a.observerReporters[0].reportBuffer.Push(r)
			a.persistBuffer()
			a.persistObserverBuffers()
			a.reportBuffer.Pop()
			a.observerReporters[0].reportBuffer.Pop()
			a.loadPersistedBuffer()
			a.loadPersistedObserverBuffers()
			want := tc.name == "both allowed" && DevelopmentPackageInspection("dev")
			for _, queue := range []*utils.Queue[host.Report]{a.reportBuffer, a.observerReporters[0].reportBuffer} {
				got, ok := queue.Pop()
				status := got.Host.PackageUpdates
				if !ok || got.Host.KernelInventoryEnabled != want || (status != nil) != tc.apt || (status != nil && (status.KernelInventory != nil) != want) {
					t.Fatalf("wrong replay %+v", got.Host)
				}
			}
		})
	}
}
