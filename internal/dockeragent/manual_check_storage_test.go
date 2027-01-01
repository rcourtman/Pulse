package dockeragent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/moby/moby/client"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog"
)

// A manual update check that starts a slow storage scan finishes before it.
func TestManualUpdateCheckLetsTheStorageScanFinish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &Agent{logger: zerolog.Nop(), docker: &fakeDockerClient{diskUsageFn: func(ctx context.Context, _ dockerDiskUsageOptions) (client.DiskUsageResult, error) {
			select {
			case <-time.After(10 * time.Second):
				return client.DiskUsageResult{Images: client.ImagesDiskUsage{TotalCount: 7}}, nil
			case <-ctx.Done():
				return client.DiskUsageResult{}, ctx.Err()
			}
		}}}
		defer a.Close()
		a.manualCheckCollect = func(ctx context.Context) (agentsdocker.Report, error) {
			_, _, err := a.collectStorageUsage(ctx)
			return agentsdocker.Report{}, err
		}
		a.ensureAsyncLifecycle()
		a.executeManualUpdateCheck(a.asyncCtx, TargetConfig{}, "check")
		time.Sleep(15 * time.Second)
		if _, usage, err := a.collectStorageUsage(t.Context()); err != nil || usage == nil || usage.Images.TotalCount != 7 {
			t.Fatalf("usage = %v, err = %v, want the finished scan", usage, err)
		}
	})
}
