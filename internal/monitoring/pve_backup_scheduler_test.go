package monitoring

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

type scheduledBackupLifecycleClient struct{ backupLifecycleClient }

func (c *scheduledBackupLifecycleClient) GetNodes(context.Context) ([]proxmox.Node, error) {
	return []proxmox.Node{{Node: "node-a", Status: "online"}}, nil
}

func TestPVEBackupLifecycleSchedulerLeavesBackgroundOwnerAlive(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	release := make(chan struct{})
	var readCtx context.Context
	c := &scheduledBackupLifecycleClient{backupLifecycleClient: backupLifecycleClient{label: "scheduled", read: func(ctx context.Context, phase string) {
		if phase == "tasks" {
			readCtx = ctx
			close(started)
			<-release
		}
	}}}
	// This scheduler also performs ordinary node reads. Supply the complete
	// existing no-op adapter for methods the focused backup fake does not own,
	// rather than forwarding those methods through a nil embedded interface.
	c.mockPVEClientExtra.mockPVEClient.PVEClientInterface = &stubPVEClient{}
	m := newReplicationLifecycleMonitor(t, c, false)
	m.config.EnableBackupPolling = true
	m.config.BackupPollingCycles = 1
	m.config.PVEInstances[0].MonitorBackups = true
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.setRuntimeContext(runCtx, nil)
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	runReplicationCycle(m)
	waitReplication(t, started, "scheduled backup read")
	require.NoError(t, readCtx.Err(), "finished core-cycle context canceled its background scan")
	m.mu.RLock()
	owner := m.pveBackupPolls["site-a"]
	m.mu.RUnlock()
	require.NotNil(t, owner)
	cancel()
	require.Error(t, readCtx.Err(), "runtime cancellation did not reach the background owner")
	close(release)
	released = true
	waitReplication(t, owner.done, "scheduled backup completion")
	m.mu.RLock()
	remaining := m.pveBackupPolls["site-a"]
	m.mu.RUnlock()
	require.Nil(t, remaining)
	require.Empty(t, m.state.GetSnapshot().PVEBackups.BackupTasks, "canceled scheduler published late tasks")
	// The stopped runtime remains stopped even if another ordinary cycle is due.
	m.mu.Lock()
	m.lastPVEBackupPoll["site-a"] = time.Time{}
	m.mu.Unlock()
	scheduleBackupLifecycle(m, c)
	m.mu.RLock()
	remaining = m.pveBackupPolls["site-a"]
	m.mu.RUnlock()
	require.Nil(t, remaining)
}

func TestBackupPollCompletionRespectsSavedCadence(t *testing.T) {
	for _, provider := range []InstanceType{InstanceTypePVE, InstanceTypePBS} {
		for _, tc := range []struct {
			name    string
			update  func(*Monitor)
			catchUp bool
		}{
			{"shortened", func(m *Monitor) { m.SetBackupPollingInterval(time.Minute) }, true},
			{"re-enabled", func(m *Monitor) {
				m.SetBackupPollingEnabled(false)
				m.SetBackupPollingEnabled(true)
			}, true},
			{"lengthened", func(m *Monitor) { m.SetBackupPollingInterval(2 * time.Hour) }, false},
			{"unchanged", func(*Monitor) {}, false},
		} {
			t.Run(string(provider)+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					release := make(chan struct{})
					unblock := sync.OnceFunc(func() { close(release) })
					defer unblock()

					var m *Monitor
					var poll func()
					var scans func() int
					switch provider {
					case InstanceTypePVE:
						var reads atomic.Int32
						client := &backupLifecycleClient{label: "cadence", read: func(_ context.Context, phase string) {
							if phase == "tasks" {
								reads.Add(1)
								<-release
							}
						}}
						m = newBackupLifecycleMonitor(client, "qemu")
						poll = func() { scheduleBackupLifecycle(m, client) }
						scans = func() int { return int(reads.Load()) }
					case InstanceTypePBS:
						const name = "pbs-cadence"
						m = &Monitor{config: &config.Config{EnableBackupPolling: true}, recoveryIngestRunning: true}
						client := &pbs.Client{}
						m.replacePBSClient(name, client)
						completions := make(chan []byte, 4)
						logger := zerolog.New(heldPBSCompletionLog{entered: completions, release: release}).Level(zerolog.InfoLevel)
						cfg := &config.PBSInstance{Name: name, MonitorBackups: true, MonitorDatastores: true}
						poll = func() {
							m.pollPBSBackupsAsyncWithLogger(name, client, cfg, nil, nil, errors.New("fixture discovery unavailable"), &logger)
						}
						scans = func() int { return len(completions) }
					}
					m.config.BackupPollingInterval = time.Hour
					poll()
					synctest.Wait()
					if got := scans(); got != 1 {
						t.Fatalf("initial scan count = %d, want 1", got)
					}

					tc.update(m)
					poll()
					synctest.Wait()
					if got := scans(); got != 1 {
						t.Fatalf("settings change stacked a scan before the old one finished: count = %d", got)
					}

					unblock()
					synctest.Wait()
					poll()
					synctest.Wait()
					want := 1
					if tc.catchUp {
						want = 2
					}
					if got := scans(); got != want {
						t.Errorf("next ordinary poll after completion: scan count = %d, want %d", got, want)
					}
					poll()
					synctest.Wait()
					if got := scans(); got != want {
						t.Errorf("repeat poll must honour the new cadence: scan count = %d, want %d", got, want)
					}
				})
			})
		}
	}
}
