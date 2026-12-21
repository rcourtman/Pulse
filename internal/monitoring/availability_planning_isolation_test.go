package monitoring

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/stretchr/testify/require"
)

func TestLocalAvailabilityPollReadsAllowSavedNodeRead(t *testing.T) {
	const targetID = "fixture-check"
	provider := availabilityPollProvider{}
	for _, tc := range []struct {
		name string
		read func(*Monitor) error
	}{
		{"planning", func(m *Monitor) error {
			roster := provider.pollPlanningRoster(m)
			if len(roster) != 1 || roster[0].name != targetID {
				return fmt.Errorf("planner roster did not contain %q: %v", targetID, roster)
			}
			return nil
		}},
		{"breaker membership", func(m *Monitor) error {
			roster, err := provider.listInstancesForCleanup(m)
			if err != nil {
				return err
			}
			if len(roster) != 1 || roster[0] != targetID {
				return fmt.Errorf("cleanup roster did not contain %q: %v", targetID, roster)
			}
			return nil
		}},
		{"dispatch", func(m *Monitor) error {
			task, err := provider.BuildPollTask(m, targetID)
			if err != nil {
				return err
			}
			if task.InstanceName != targetID || task.Run == nil {
				return fmt.Errorf("dispatch did not construct a poll for %q", targetID)
			}
			return nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), "no-legacy-key"))
			p := config.NewConfigPersistence(t.TempDir())
			require.NoError(t, p.SaveNodesConfig(
				[]config.PVEInstance{{Name: "fixture-pve"}},
				[]config.PBSInstance{{Name: "fixture-pbs"}}, nil,
			))
			require.NoError(t, p.SaveAvailabilityTargets([]config.AvailabilityTarget{{
				ID: targetID, Enabled: true, Protocol: config.AvailabilityProbeHTTPS, Address: "https://fixture.invalid",
			}}))

			entered, release := make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			defer resume()
			p.SetFileSystem(&trackingCleanupCatalog{beforeRead: func() {
				close(entered)
				<-release
			}})
			m := &Monitor{configPersist: p}
			availability := make(chan error, 1)
			go func() { availability <- tc.read(m) }()
			select {
			case <-entered:
			case err := <-availability:
				t.Fatalf("Availability did not reach the held catalog: %v", err)
			case <-time.After(3 * time.Second):
				t.Fatal("Availability did not start reading the catalog")
			}

			// Use a real deadline rather than synctest: lock contention
			// across the persistence RWMutex is not durably blocked.
			nodes := make(chan error, 1)
			go func() {
				saved, err := p.LoadNodesConfig()
				if err == nil && (len(saved.PVEInstances) != 1 || saved.PVEInstances[0].Name != "fixture-pve" ||
					len(saved.PBSInstances) != 1 || saved.PBSInstances[0].Name != "fixture-pbs") {
					err = fmt.Errorf("the saved PVE/PBS roster was not read back")
				}
				nodes <- err
			}()
			select {
			case err := <-nodes:
				require.NoError(t, err)
			case <-time.After(3 * time.Second):
				t.Error("saved PVE/PBS configuration read was blocked by held Availability catalog")
				resume()
				select {
				case err := <-nodes:
					require.NoError(t, err, "PVE/PBS read after releasing the catalog")
				case <-time.After(3 * time.Second):
					t.Error("PVE/PBS read did not finish after release")
				}
			}
			resume()
			select {
			case err := <-availability:
				require.NoError(t, err)
			case <-time.After(3 * time.Second):
				t.Error("Availability read did not finish after release")
			}
		})
	}
}

func TestSavedAvailabilityRosterCannotStarveNewProxmoxPolls(t *testing.T) {
	for _, mode := range []string{"fixed", "adaptive"} {
		t.Run(mode, func(t *testing.T) {
			var release chan struct{}
			persistence, catalog := trackingCleanupPersistence(t, func() { <-release })
			synctest.Test(t, func(t *testing.T) {
				release = make(chan struct{})
				defer close(release)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()

				pveReads := 0
				m := newScheduleFixture(ctx, mode == "adaptive", func(context.Context) ([]proxmox.Node, error) {
					pveReads++
					return []proxmox.Node{{Node: scheduleFixtureNode, Status: "online", CPU: 0.42, Uptime: 36000}}, nil
				})
				m.configPersist = persistence

				pbsPolls := 0
				const pbsID = "fixture-pbs-ready-later"
				pbsProvider := testPollProvider{
					providerType: InstanceTypePBS, interval: scheduleFixtureCadence,
					buildPollTask: func(string) (PollTask, error) {
						return PollTask{Run: func(context.Context) { pbsPolls++ }}, nil
					},
				}
				m.pollProviders = map[InstanceType]PollProvider{InstanceTypePBS: pbsProvider}

				go m.poll(ctx, nil)
				synctest.Wait()
				if reads := catalog.reads.Load(); reads != 1 {
					t.Fatalf("first cycle made %d Availability catalog reads, want 1 held read", reads)
				}
				task, queued := m.taskQueue.Get(InstanceTypePVE, scheduleFixtureNode)
				if !queued || task.NextRun.After(time.Now()) {
					t.Fatalf("new PVE connection was not due while the Availability catalog read was held: %+v (queued %t)", task, queued)
				}

				// Make a second provider's connection ready after the original
				// disk read has stalled, not just before the first plan.
				m.mu.Lock()
				pbsProvider.instances = []string{pbsID}
				m.pollProviders[InstanceTypePBS] = pbsProvider
				m.mu.Unlock()
				for cycle := range 3 {
					go m.poll(ctx, nil)
					synctest.Wait()
					for range 2 {
						dueCtx, stop := context.WithTimeout(ctx, time.Second)
						task, ok := m.taskQueue.WaitNext(dueCtx)
						stop()
						if !ok {
							t.Fatalf("cycle %d did not admit both Proxmox polls while the saved catalog was blocked", cycle+1)
						}
						m.executeAndRescheduleTask(ctx, task, nil, 0)
					}
					node, ok := breakerFixtureNode(m, scheduleFixtureNode)
					if !ok || node.CPU != 0.42 || pveReads != cycle+1 || pbsPolls != cycle+1 {
						t.Fatalf("cycle %d did not apply PVE and run PBS: node=%+v, PVE reads=%d, PBS polls=%d", cycle+1, node, pveReads, pbsPolls)
					}
					time.Sleep(scheduleFixtureCadence)
				}
				if reads := catalog.reads.Load(); reads != 1 {
					t.Fatalf("repeated ticks admitted %d reads behind the already blocked Availability catalog", reads)
				}
			})
		})
	}
}

func TestCanceledAvailabilityPlanDropsLateRoster(t *testing.T) {
	target := probeAgentTarget("fixture-check", "")
	persistence, _ := trackingCleanupPersistence(t, nil, target)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		m := newScheduleFixture(ctx, true, nil)
		m.configPersist = persistence
		held, release := make(chan struct{}), make(chan struct{})
		resume := sync.OnceFunc(func() { close(release) })
		defer resume()
		if err := m.RegisterPollProvider(heldAvailabilityRoster{hold: sync.OnceFunc(func() {
			close(held)
			<-release
		})}); err != nil {
			t.Fatal(err)
		}

		go m.poll(ctx, nil)
		<-held
		synctest.Wait()
		if m.activePollCount != 0 {
			t.Error("the ordinary cycle still owns a slot")
		}
		cancel()
		resume()
		synctest.Wait()
		if task, ok := m.taskQueue.Get(InstanceTypeAvailability, target.ID); ok {
			t.Errorf("canceled Availability plan queued %+v", task)
		}
		if task, ok := m.scheduler.LastScheduled(InstanceTypeAvailability, target.ID); ok {
			t.Errorf("canceled Availability plan cached %+v", task)
		}
		// A normal catalog read can run at the next eligible invocation.
		m.planScheduledPolls(t.Context(), time.Now())
		synctest.Wait()
		if _, ok := m.taskQueue.Get(InstanceTypeAvailability, target.ID); !ok {
			t.Fatal("the next eligible plan did not admit the saved Availability target")
		}
	})
}
