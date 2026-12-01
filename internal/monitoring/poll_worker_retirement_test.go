package monitoring

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestProcessPollDispatcherReleasesRetiredClaim(t *testing.T) {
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

func TestCanceledPollDispatcherReturnsUnstartedClaim(t *testing.T) {
	for _, scenario := range []string{"live", "removed", "replaced"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				limiter := newPollTaskWorkerLimiter(1)
				if !limiter.acquire(ctx) {
					t.Fatal("could not reserve the process slot")
				}
				var readsMu sync.Mutex
				var reads []time.Time
				readTimes := func() []time.Time {
					readsMu.Lock()
					defer readsMu.Unlock()
					return slices.Clone(reads)
				}
				m := &Monitor{
					taskQueue: NewTaskQueue(),
					pollProviders: map[InstanceType]PollProvider{
						InstanceTypeAvailability: pollProviderAdapter{
							instanceType: InstanceTypeAvailability,
							buildPollTask: func(*Monitor, string) (PollTask, error) {
								return PollTask{Run: func(context.Context) {
									readsMu.Lock()
									defer readsMu.Unlock()
									reads = append(reads, time.Now())
								}}, nil
							},
						},
					},
				}
				m.SetExecutor(newRealExecutor(m))
				task := ScheduledTask{InstanceType: InstanceTypeAvailability, InstanceName: "check", NextRun: start.Add(-time.Second), Interval: time.Minute}
				m.taskQueue.Upsert(task)
				done := make(chan struct{})
				go func() {
					defer close(done)
					m.dispatchTaskWorkers(ctx, limiter)
				}()
				synctest.Wait()
				if m.taskQueue.Size() != 0 || len(readTimes()) != 0 {
					t.Fatal("expected one unstarted claim behind the held process slot")
				}
				// Make cancellation observable before changing the roster; either
				// dispatcher wake ordering must honor removal and replacement.
				cancel()
				want := task
				if scenario != "live" {
					m.taskQueue.Remove(task.InstanceType, task.InstanceName)
				}
				if scenario == "replaced" {
					want.NextRun = start.Add(10 * time.Second)
					m.taskQueue.Upsert(want)
				}
				<-done
				got, queued := m.taskQueue.Get(task.InstanceType, task.InstanceName)
				if times := readTimes(); queued != (scenario != "removed") || (queued && got != want) || len(times) != 0 {
					t.Fatalf("after canceled dispatch: got=%+v queued=%v reads=%v, want task=%+v unless removed", got, queued, times, want)
				}

				limiter.release()
				liveCtx, stop := context.WithCancel(t.Context())
				defer stop()
				go m.dispatchTaskWorkers(liveCtx, limiter)
				synctest.Wait()
				if scenario == "replaced" {
					if times := readTimes(); len(times) != 0 {
						t.Fatalf("replacement ran before its saved deadline: %v", times)
					}
					time.Sleep(time.Until(want.NextRun))
					synctest.Wait()
				}
				times := readTimes()
				if scenario == "removed" {
					if len(times) != 0 {
						t.Fatalf("deleted claim ran: %v", times)
					}
				} else if expected := start.Add(max(0, want.NextRun.Sub(start))); !slices.Equal(times, []time.Time{expected}) {
					t.Fatalf("resumed reads = %v, want one at %v", times, expected)
				}
			})
		})
	}
}

func TestCanceledPollWorkerReturnsClaimWithoutLosingExplicitDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &Monitor{taskQueue: NewTaskQueue()}
		now := time.Now()
		task := ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "site", NextRun: now, Interval: time.Hour}
		m.taskQueue.Upsert(task)
		claimed, ok := m.taskQueue.WaitNext(t.Context())
		if !ok || claimed != task {
			t.Fatalf("claim = %+v, ok = %v", claimed, ok)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		m.executeAndRescheduleTask(ctx, claimed, nil, 0)

		// A periodic plan would tighten an ordinary cadence entry. An
		// explicit deadline returned unstarted must retain its queue intent.
		if got, ok := m.taskQueue.Get(task.InstanceType, task.InstanceName); !ok || got != task {
			t.Fatalf("returned claim = %+v, queued = %v", got, ok)
		}
		requeued := m.taskQueue.entries[taskQueueKey{task.InstanceType, task.InstanceName}]
		if !requeued.keepSchedule {
			t.Fatal("returned claim lost its explicit scheduling intent")
		}
	})
}
