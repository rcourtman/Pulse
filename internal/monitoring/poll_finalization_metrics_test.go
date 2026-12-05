package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestMonitorPollInflightIncludesResultFinalization(t *testing.T) {
	for _, kind := range []InstanceType{InstanceTypePBS, InstanceTypePMG} {
		t.Run(string(kind), func(t *testing.T) {
			const name = "fixture"
			reg := prometheus.NewPedanticRegistry()
			m := &Monitor{
				config:        &config.Config{PBSInstances: []config.PBSInstance{{Name: name}}},
				state:         models.NewState(),
				pollMetrics:   newPollMetrics(reg),
				pollStatusMap: make(map[string]*pollStatus),
			}
			handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
			scrapeInflight := func() string {
				w := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
				r.Header.Set("Accept", "text/plain; version=0.0.4")
				handler.ServeHTTP(w, r)
				require.Equal(t, http.StatusOK, w.Code)
				series := fmt.Sprintf("pulse_monitor_poll_inflight{instance_type=%q} ", kind)
				for line := range strings.SplitSeq(w.Body.String(), "\n") {
					if strings.HasPrefix(line, series) {
						return line
					}
				}
				t.Fatalf("missing series %q", series)
				return ""
			}

			key := schedulerKey(kind, name)
			breaker := m.ensureBreaker(key)
			breaker.mu.Lock()
			// Cancellation drives a real failure through both finalizers without
			// a provider connection. Hold breaker accounting after the result
			// reaches the poll ledger, then check the live scrape independently.
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				if kind == InstanceTypePBS {
					m.pollPBSInstance(ctx, name, nil)
				} else {
					m.pollPMGInstance(ctx, name, nil)
				}
			}()
			holding := true
			defer func() {
				if holding {
					breaker.mu.Unlock()
				}
				<-done
			}()

			require.Eventually(t, func() bool {
				m.mu.RLock()
				defer m.mu.RUnlock()
				status := m.pollStatusMap[key]
				return status != nil && status.ConsecutiveFailures == 1
			}, 5*time.Second, 5*time.Millisecond, "poll did not reach failure accounting")
			select {
			case <-done:
				t.Fatal("poll finished while breaker accounting was blocked")
			default:
			}
			held := scrapeInflight()
			breaker.mu.Unlock()
			holding = false
			<-done

			returned := scrapeInflight()
			t.Logf("during result finalization: %s; after return: %s", held, returned)
			require.Equal(t, fmt.Sprintf("pulse_monitor_poll_inflight{instance_type=%q} 1", kind), held)
			require.Equal(t, fmt.Sprintf("pulse_monitor_poll_inflight{instance_type=%q} 0", kind), returned)
		})
	}
}
