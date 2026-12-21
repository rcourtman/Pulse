package monitoring

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestCanceledUnstartedPollRetainsQueueIntent(t *testing.T) {
	t.Parallel()
	for _, boundary := range []string{"waiting for process slot", "dequeued before provider"} {
		for _, edit := range []string{"periodic", "explicit", "retry", "removed", "replaced"} {
			t.Run(boundary+"/"+edit, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx := t.Context()
					oldCtx, cancel := context.WithCancel(ctx)
					defer cancel()
					limiter := newPollTaskWorkerLimiter(1)
					start := time.Now()
					builds, reads := 0, 0
					m := &Monitor{
						taskQueue: NewTaskQueue(),
						pollProviders: map[InstanceType]PollProvider{
							InstanceTypePVE: pollProviderAdapter{
								instanceType: InstanceTypePVE,
								buildPollTask: func(*Monitor, string) (PollTask, error) {
									builds++
									return PollTask{Run: func(context.Context) { reads++ }}, nil
								},
							},
						},
					}
					m.SetExecutor(newRealExecutor(m))
					task := ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "fixture", NextRun: start.Add(-time.Second), Interval: time.Minute}
					switch edit {
					case "explicit":
						m.taskQueue.Upsert(task)
					case "retry":
						m.taskQueue.upsertPlan(task, 0)
						claim, ok := m.taskQueue.WaitNext(ctx)
						if !ok {
							t.Fatal("could not set up retry")
						}
						m.taskQueue.completeClaim(claim, task, pollAfterBackoff)
					default:
						m.taskQueue.upsertPlan(task, 0)
					}

					var settle func()
					if boundary == "waiting for process slot" {
						if !limiter.acquire(ctx) {
							t.Fatal("could not hold process slot")
						}
						defer limiter.release()
						done := make(chan struct{})
						go func() {
							defer close(done)
							m.dispatchTaskWorkers(oldCtx, limiter)
						}()
						synctest.Wait()
						settle = func() { <-done }
					} else {
						claim, ok := m.taskQueue.WaitNext(oldCtx)
						if !ok {
							t.Fatal("could not claim task before canceling")
						}
						settle = func() { m.executeAndRescheduleTask(oldCtx, claim, nil, 0) }
					}
					if m.taskQueue.Size() != 0 || builds != 0 {
						t.Fatal("task was not held in the unstarted claim")
					}
					want := task
					switch edit {
					case "removed":
						m.taskQueue.Remove(task.InstanceType, task.InstanceName)
					case "replaced":
						m.taskQueue.Remove(task.InstanceType, task.InstanceName)
						want.NextRun = start.Add(10 * time.Second)
						m.taskQueue.Upsert(want)
					}
					cancel()
					settle()
					if builds != 0 || reads != 0 {
						t.Fatalf("canceled work reached provider: builds=%d reads=%d", builds, reads)
					}

					got, queued := m.taskQueue.Get(task.InstanceType, task.InstanceName)
					if edit == "removed" {
						if queued {
							t.Fatalf("removed work returned to queue: %+v", got)
						}
						return
					}
					if !queued || got != want {
						t.Fatalf("queue after cancellation: %+v (queued=%v), want %+v", got, queued, want)
					}
					// Replanning must still allow a periodic update, but must
					// not replace an explicit slot or an admitted retry.
					plan := want
					plan.Metadata.ChangeHash = "new plan"
					m.taskQueue.upsertPlan(plan, 0)
					if edit == "periodic" {
						want.Metadata = plan.Metadata
					}
					if edit == "replaced" {
						time.Sleep(time.Until(want.NextRun))
					}
					got, ok := m.taskQueue.WaitNext(ctx)
					if !ok || got != want {
						t.Fatalf("live worker got %+v (claimed=%v), want %+v", got, ok, want)
					}
					m.executeAndRescheduleTask(ctx, got, nil, 0)
					if builds != 1 || reads != 1 {
						t.Fatalf("live work should run once: builds=%d reads=%d", builds, reads)
					}
				})
			})
		}
	}
}

func TestProcessPollDispatcherReleasesRetiredClaim(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		readd bool
	}{
		{name: "deleted"},
		{name: "re-added", readd: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				limiter := newPollTaskWorkerLimiter(1)
				if !limiter.acquire(ctx) {
					t.Fatal("could not reserve the process slot")
				}
				start := time.Now()
				var builds, reads []string
				build := func(_ *Monitor, name string) (PollTask, error) {
					builds = append(builds, name)
					return PollTask{Run: func(context.Context) { reads = append(reads, name) }}, nil
				}
				m := &Monitor{
					taskQueue: NewTaskQueue(),
					pollProviders: map[InstanceType]PollProvider{
						InstanceTypeAvailability: pollProviderAdapter{instanceType: InstanceTypeAvailability, buildPollTask: build},
						InstanceTypePVE:          pollProviderAdapter{instanceType: InstanceTypePVE, buildPollTask: build},
					},
				}
				m.SetExecutor(newRealExecutor(m))
				retired := ScheduledTask{InstanceType: InstanceTypeAvailability, InstanceName: "check", NextRun: start, Interval: time.Minute}
				m.taskQueue.Upsert(retired)
				go m.dispatchTaskWorkers(ctx, limiter)
				synctest.Wait()
				if m.taskQueue.Size() != 0 || len(builds) != 0 {
					t.Fatalf("expected a claim waiting for the held slot, got queue=%d builds=%v", m.taskQueue.Size(), builds)
				}

				// A confirmed catalog removal can retire the claim even while
				// another monitor holds every process slot.
				peer := ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "peer", NextRun: start, Interval: time.Minute}
				m.taskQueue.Upsert(peer)
				m.taskQueue.refreshAvailabilitySchedule(nil)
				if tc.readd {
					replacement := retired
					replacement.NextRun = start.Add(10 * time.Second)
					m.taskQueue.Upsert(replacement)
				}
				synctest.Wait()
				if _, queued := m.taskQueue.Get(peer.InstanceType, peer.InstanceName); queued {
					t.Error("dispatcher still holds the retired claim instead of claiming the live peer")
				}
				if len(builds) != 0 {
					t.Fatalf("provider setup started without a process slot: %v", builds)
				}

				limiter.release()
				synctest.Wait()
				if !slices.Equal(builds, []string{"peer"}) || !slices.Equal(reads, []string{"peer"}) {
					t.Errorf("old claim reached provider setup or displaced the live peer: builds=%v reads=%v", builds, reads)
				}
				if !tc.readd {
					if _, queued := m.taskQueue.Get(retired.InstanceType, retired.InstanceName); queued {
						t.Error("deleted check returned to the queue")
					}
					return
				}
				replacement, queued := m.taskQueue.Get(retired.InstanceType, retired.InstanceName)
				if !queued || replacement.NextRun.Sub(start) != 10*time.Second {
					t.Fatalf("explicit replacement lost its due time: %+v, queued=%v", replacement, queued)
				}
				time.Sleep(time.Until(replacement.NextRun))
				synctest.Wait()
				if !slices.Equal(builds, []string{"peer", "check"}) || !slices.Equal(reads, []string{"peer", "check"}) {
					t.Errorf("replacement did not run once at its due time: builds=%v reads=%v", builds, reads)
				}
			})
		})
	}
}

// Hold a claim between dequeue and execution, without relying on a goroutine
// happening to lose a race to the settings refresh.
func TestRetiredPollClaimDoesNotEnterProvider(t *testing.T) {
	t.Parallel()
	for _, readd := range []bool{false, true} {
		name := "deleted"
		if readd {
			name = "re-added"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				start := time.Now()
				var builds, reads []string
				build := func(_ *Monitor, name string) (PollTask, error) {
					builds = append(builds, name)
					return PollTask{Run: func(context.Context) { reads = append(reads, name) }}, nil
				}
				m := &Monitor{
					taskQueue: NewTaskQueue(),
					pollProviders: map[InstanceType]PollProvider{
						InstanceTypeAvailability: pollProviderAdapter{instanceType: InstanceTypeAvailability, buildPollTask: build},
						InstanceTypePVE:          pollProviderAdapter{instanceType: InstanceTypePVE, buildPollTask: build},
					},
				}
				m.SetExecutor(newRealExecutor(m))

				check := ScheduledTask{InstanceType: InstanceTypeAvailability, InstanceName: "check", NextRun: start, Interval: time.Minute}
				m.taskQueue.Upsert(check)
				claimed, ok := m.taskQueue.WaitNext(ctx)
				if !ok || claimed != check {
					t.Fatalf("expected the original claim, got %+v, claimed=%v", claimed, ok)
				}
				m.taskQueue.refreshAvailabilitySchedule(nil)
				replacement := check
				replacement.NextRun = start.Add(10 * time.Second)
				if readd {
					m.taskQueue.refreshAvailabilitySchedule(map[string]ScheduledTask{"check": replacement})
				}

				m.executeAndRescheduleTask(ctx, claimed, nil, 0)
				if len(builds) != 0 || len(reads) != 0 {
					t.Fatalf("retired claim reached provider setup or the read: builds=%v reads=%v", builds, reads)
				}
				queued, ok := m.taskQueue.Get(check.InstanceType, check.InstanceName)
				if ok != readd || (ok && queued != replacement) {
					t.Fatalf("wanted replacement=%v at its saved cadence, got %+v, queued=%v", readd, queued, ok)
				}

				peer := ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "peer", NextRun: start, Interval: time.Minute}
				m.taskQueue.Upsert(peer)
				claimed, ok = m.taskQueue.WaitNext(ctx)
				if !ok || claimed != peer || !time.Now().Equal(start) {
					t.Fatalf("expected the live peer to be due immediately, got %+v, claimed=%v", claimed, ok)
				}
				m.executeAndRescheduleTask(ctx, claimed, nil, 0)
				m.taskQueue.Remove(peer.InstanceType, peer.InstanceName)
				if !slices.Equal(builds, []string{"peer"}) || !slices.Equal(reads, []string{"peer"}) {
					t.Errorf("expected only the live peer now: builds=%v reads=%v", builds, reads)
				}
				if !readd {
					return
				}
				claimed, ok = m.taskQueue.WaitNext(ctx)
				if !ok || claimed != replacement || !time.Now().Equal(replacement.NextRun) {
					t.Fatalf("expected replacement at its own deadline, got %+v, claimed=%v", claimed, ok)
				}
				m.executeAndRescheduleTask(ctx, claimed, nil, 0)
				want := []string{"peer", "check"}
				if !slices.Equal(builds, want) || !slices.Equal(reads, want) {
					t.Errorf("expected %v after the replacement deadline: builds=%v reads=%v", want, builds, reads)
				}
			})
		})
	}
}

type completionCadenceProvider struct {
	pollProviderAdapter
	readCadence func() time.Duration
}

func (p completionCadenceProvider) FixedInstanceInterval(*Monitor, string) time.Duration {
	return p.readCadence()
}

func TestProcessPollWorkerSkipsRetiredSuccessor(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"retired monitor", "removed target", "replaced target"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				oldCtx, retireMonitor := context.WithCancel(ctx)
				defer retireMonitor()
				limiter := newPollTaskWorkerLimiter(1)
				releasePoll := make(chan struct{})
				releaseCadence := make(chan struct{})
				defer close(releaseCadence)

				var polls, cadenceReads, peerPolls int
				provider := completionCadenceProvider{
					pollProviderAdapter: pollProviderAdapter{
						instanceType: InstanceTypeAvailability,
						buildPollTask: func(*Monitor, string) (PollTask, error) {
							return PollTask{Run: func(context.Context) {
								polls++
								if polls == 1 {
									<-releasePoll
								}
							}}, nil
						},
					},
					readCadence: func() time.Duration {
						cadenceReads++
						if polls == 1 {
							<-releaseCadence
						}
						return time.Minute
					},
				}
				peerProvider := pollProviderAdapter{
					instanceType: InstanceTypePVE,
					buildPollTask: func(*Monitor, string) (PollTask, error) {
						return PollTask{Run: func(context.Context) { peerPolls++ }}, nil
					},
				}
				old := &Monitor{
					taskQueue: NewTaskQueue(),
					pollProviders: map[InstanceType]PollProvider{
						InstanceTypeAvailability: provider,
						InstanceTypePVE:          peerProvider,
					},
				}
				old.SetExecutor(nil)
				start := time.Now()
				check := ScheduledTask{InstanceType: InstanceTypeAvailability, InstanceName: "check", NextRun: start, Interval: time.Minute}
				old.taskQueue.Upsert(check)
				go old.dispatchTaskWorkers(oldCtx, limiter)
				synctest.Wait()
				if polls != 1 {
					close(releasePoll)
					t.Fatalf("original poll did not enter its read: polls=%d", polls)
				}

				active := old
				switch scenario {
				case "retired monitor":
					retireMonitor()
					active = &Monitor{
						taskQueue:     NewTaskQueue(),
						pollProviders: map[InstanceType]PollProvider{InstanceTypePVE: peerProvider},
					}
					active.SetExecutor(nil)
					go active.dispatchTaskWorkers(ctx, limiter)
				case "removed target", "replaced target":
					old.taskQueue.refreshAvailabilitySchedule(nil)
				}
				replacement := check
				replacement.NextRun = start.Add(10 * time.Second)
				if scenario == "replaced target" {
					old.taskQueue.refreshAvailabilitySchedule(map[string]ScheduledTask{"check": replacement})
				}
				peer := ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "peer", NextRun: start, Interval: time.Minute}
				active.taskQueue.Upsert(peer)
				synctest.Wait()
				if peerPolls != 0 {
					t.Error("retirement released the process slot before the admitted read returned")
				}

				close(releasePoll)
				synctest.Wait()
				if cadenceReads != 0 || peerPolls != 1 {
					t.Fatalf("after retired read returned: cadence reads=%d, peer polls=%d; want 0, 1", cadenceReads, peerPolls)
				}
				if !time.Now().Equal(start) {
					t.Fatal("the due peer did not run immediately")
				}
				queued, ok := old.taskQueue.Get(check.InstanceType, check.InstanceName)
				if wantReplacement := scenario == "replaced target"; ok != wantReplacement || (ok && queued != replacement) {
					t.Fatalf("unexpected successor: %+v, queued=%v", queued, ok)
				}
				if ok {
					time.Sleep(time.Until(queued.NextRun))
					synctest.Wait()
					if polls != 2 || cadenceReads != 1 {
						t.Fatalf("live replacement did not poll and read its cadence once: polls=%d, cadence reads=%d", polls, cadenceReads)
					}
					next, ok := old.taskQueue.Get(check.InstanceType, check.InstanceName)
					if !ok || !next.NextRun.Equal(replacement.NextRun.Add(time.Minute)) {
						t.Fatalf("live replacement cadence lost: next=%+v, queued=%v", next, ok)
					}
				}
			})
		})
	}
}
