package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	monerrors "github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// A server that reboots must not stay offline in Pulse long after it is back.
// Runs the ordinary planner, worker, backoff and breaker against outages that
// end at different points of the retry sequence.
func TestReturningServerIsReadAgainWithinAMinute(t *testing.T) {
	for _, outage := range []time.Duration{20 * time.Second, 75 * time.Second, 3 * time.Minute, time.Hour} {
		t.Run(outage.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()

				const cadence = 10 * time.Second
				var down atomic.Bool
				var goodReads atomic.Int32
				m := newScheduleFixture(ctx, false, func(context.Context) ([]proxmox.Node, error) {
					if down.Load() {
						return nil, context.DeadlineExceeded
					}
					goodReads.Add(1)
					return []proxmox.Node{{Node: scheduleFixtureNode, Status: "online", CPU: 0.2, Uptime: 60}}, nil
				})
				// A non-default port keeps the timeout from trying the HTTPS port.
				m.config.PVEInstances[0].Host = "https://fixture-pve.invalid:9443"
				m.config.PVEPollingInterval = cadence
				m.deadLetterQueue = NewTaskQueue()
				m.circuitBreakers = make(map[string]*circuitBreaker)
				m.backoffCfg = backoffConfig{Initial: 5 * time.Second, Multiplier: 2, Jitter: 0.2, Max: maxPollRetryDelay}

				go m.taskWorker(ctx, 0)
				go func() {
					ticker := time.NewTicker(cadence)
					defer ticker.Stop()
					for {
						m.poll(ctx, nil)
						select {
						case <-ctx.Done():
							return
						case <-ticker.C:
						}
					}
				}()
				time.Sleep(25 * time.Second)
				synctest.Wait()
				if goodReads.Load() == 0 {
					t.Fatal("the fixture server was never read")
				}

				down.Store(true)
				time.Sleep(outage)
				synctest.Wait()
				down.Store(false)
				before := goodReads.Load()
				returned := time.Now()
				for goodReads.Load() == before {
					if time.Since(returned) > 10*time.Minute {
						t.Fatal("the server was not read again within 10 minutes")
					}
					time.Sleep(time.Second)
					synctest.Wait()
				}
				if wait := time.Since(returned); wait > time.Minute+cadence {
					t.Fatalf("read again %v after it came back, want about a minute at most", wait)
				}
			})
		})
	}
}

// Retrying a refused login every minute could lock the account Pulse uses. A
// server that is down or still starting is not refusing anything, although the
// clients word those failures as failed logins too.
func TestOnlyRefusedCredentialsKeepTheLongerRetryDelay(t *testing.T) {
	login := func(status int) error {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		if status == 0 {
			server.Close()
		} else {
			defer server.Close()
		}
		_, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, User: "pulse@pve", Password: "wrong"})
		if err == nil {
			t.Fatal("the fixture login did not fail")
		}
		return monerrors.WrapConnectionError("poll_nodes", "pve", fmt.Errorf("re-authentication failed: %w", err))
	}
	// A cluster rewrites the reason of each endpoint before reporting it.
	cluster := func(cfg proxmox.ClientConfig, statuses ...int) error {
		var endpoints []string
		for _, status := range statuses {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if status == 0 {
					panic(http.ErrAbortHandler) // drop the connection
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			endpoints = append(endpoints, server.URL)
		}
		_, err := proxmox.NewClusterClient("cluster", cfg, endpoints, nil).GetNodes(t.Context())
		if err == nil {
			t.Fatal("the fixture cluster was read")
		}
		return monerrors.WrapConnectionError("poll_nodes", "pve", err)
	}
	password := proxmox.ClientConfig{User: "pulse@pve", Password: "wrong"}
	token := proxmox.ClientConfig{TokenName: "pulse@pve!monitor", TokenValue: "wrong"}
	for _, tc := range []struct {
		name string
		err  error
		want time.Duration
	}{
		{"password refused", login(http.StatusUnauthorized), maxRefusedRetryDelay},
		{"token refused", fmt.Errorf("API error 401 (Unauthorized): Invalid credentials or token"), maxRefusedRetryDelay},
		{"server down at login", login(0), maxPollRetryDelay},
		{"server starting at login", login(http.StatusServiceUnavailable), maxPollRetryDelay},
		{"start-up page at login", login(http.StatusOK), maxPollRetryDelay},
		{"service behind the web server down", fmt.Errorf("API error 595: Proxmox could not reach the node or service that handles this request"), maxPollRetryDelay},
		{"connection named like a refusal", monerrors.WrapConnectionError("poll_nodes", "rack-403", fmt.Errorf("API error 502: bad gateway")), maxPollRetryDelay},
		{"cluster password refused", cluster(password, 401, 401), maxRefusedRetryDelay},
		{"cluster token refused", cluster(token, 401, 401), maxRefusedRetryDelay},
		{"cluster password refused by its one running server", cluster(password, 0, 401), maxRefusedRetryDelay},
		{"cluster starting at login", cluster(password, 595, 503), maxPollRetryDelay},
		{"cluster dropping logins", cluster(password, 0, 0), maxPollRetryDelay},
		{"cluster starting, read with a token", cluster(token, 595, 595), maxPollRetryDelay},
		{"timeout", context.DeadlineExceeded, maxPollRetryDelay},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Monitor{pollStatusMap: make(map[string]*pollStatus)}
			breaker := m.ensureBreaker(schedulerKey(InstanceTypePVE, "pve"))
			for range 6 {
				m.recordTaskResult(InstanceTypePVE, "pve", tc.err)
				breaker.allow(time.Now().Add(time.Hour)) // admit the next retry
			}
			if got := breaker.retryInterval; got != tc.want {
				t.Fatalf("longest wait = %v, want %v", got, tc.want)
			}
		})
	}
}

// Creating a client logs in, so a password refused when Pulse starts must not
// be sent again every minute. A server that was only down keeps the short wait.
func TestRefusedStartupLoginIsNotRepeatedEveryMinute(t *testing.T) {
	old := newProxmoxClientFunc
	t.Cleanup(func() { newProxmoxClientFunc = old })
	for name, tc := range map[string]struct {
		err      error
		min, max int
	}{
		"refused": {fmt.Errorf("API error 401 (Unauthorized): Invalid credentials or token"), 4, 7},
		"down":    {context.DeadlineExceeded, 15, 20},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				attempts := 0
				newProxmoxClientFunc = func(context.Context, proxmox.ClientConfig) (PVEClientInterface, error) {
					attempts++
					return nil, tc.err
				}
				m := newPMGStartupTestMonitor(nil)
				m.config.PVEInstances = []config.PVEInstance{{Name: "pve", Host: "https://pve.example.invalid"}}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan struct{})
				go func() {
					defer close(done)
					m.retryFailedConnections(ctx)
				}()
				time.Sleep(15 * time.Minute)
				synctest.Wait()
				cancel()
				<-done
				if attempts < tc.min || attempts > tc.max {
					t.Fatalf("%d logins in 15 minutes, want %d to %d", attempts, tc.min, tc.max)
				}
			})
		})
	}
}
