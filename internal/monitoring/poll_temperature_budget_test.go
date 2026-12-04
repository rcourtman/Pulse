package monitoring

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/stretchr/testify/require"
)

type pollTemperatureRunner func(context.Context, string, ...string) ([]byte, error)

func (run pollTemperatureRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return run(ctx, name, args...)
}

func TestPVEOptionalTemperatureUsesPollBudget(t *testing.T) {
	const reading = `{"coretemp-isa-0000":{"Package id 0":{"temp1_input":64}}}`
	for _, tc := range []struct {
		name            string
		cancelBefore    bool
		cancelOnSSH     bool
		shortPollBudget bool
		wantCalls       int
		wantTemp        float64
	}{
		{name: "already canceled", cancelBefore: true, wantTemp: 48},
		{name: "canceled during SSH", cancelOnSSH: true, wantCalls: 1, wantTemp: 48},
		{name: "shorter poll deadline", shortPollBudget: true, wantCalls: 1, wantTemp: 64},
		{name: "live poll keeps optional cap", wantCalls: 1, wantTemp: 64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := filepath.Join(t.TempDir(), "fixture-key")
			require.NoError(t, os.WriteFile(key, []byte("not a real SSH key"), 0o600))
			budget := time.Minute
			if tc.shortPollBudget {
				budget = 5 * time.Second
			}
			ctx, cancel := context.WithTimeout(context.Background(), budget)
			defer cancel()
			if tc.cancelBefore {
				cancel()
			}
			calls := 0
			runner := pollTemperatureRunner(func(callCtx context.Context, _ string, _ ...string) ([]byte, error) {
				calls++
				sshDeadline, ok := callCtx.Deadline()
				require.True(t, ok)
				if tc.shortPollBudget {
					pollDeadline, _ := ctx.Deadline()
					require.Equal(t, pollDeadline, sshDeadline)
				} else {
					require.LessOrEqual(t, time.Until(sshDeadline), 10*time.Second)
				}
				if tc.cancelOnSSH {
					cancel()
					// Simulate a runner that would finish with data if
					// its context had been detached from the parent.
					if err := callCtx.Err(); err != nil {
						return nil, err
					}
				}
				return []byte(reading), nil
			})
			m := &Monitor{
				config:        &config.Config{TemperatureMonitoringEnabled: true},
				tempCollector: &TemperatureCollector{sshKeyPath: key, runner: runner},
			}
			node := models.Node{ID: "pve-node", Name: "pve-node", Host: "https://pve.invalid:8006"}
			previous := node
			previous.Temperature = &models.Temperature{
				Available: true, HasCPU: true, CPUPackage: 48, LastUpdate: time.Now().Add(-time.Minute),
			}
			m.collectNodeTemperatureData(ctx, "pve", &config.PVEInstance{Name: "pve"},
				proxmox.Node{Node: node.Name}, &node, []models.Node{previous}, "online")
			require.Equal(t, tc.wantCalls, calls)
			require.NotNil(t, node.Temperature)
			require.Equal(t, tc.wantTemp, node.Temperature.CPUPackage)
			if tc.wantCalls == 0 || tc.cancelOnSSH {
				require.Equal(t, previous.Temperature.LastUpdate, node.Temperature.LastUpdate)
			}
		})
	}
}
