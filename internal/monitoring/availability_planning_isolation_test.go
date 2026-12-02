package monitoring

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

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
