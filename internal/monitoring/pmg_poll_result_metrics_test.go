package monitoring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestPMGPollMetricsDistinguishPartialCollection(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewPedanticRegistry()
	m := pmgScopeMonitor(allPMGScope())
	m.pollMetrics = newPollMetrics(reg)
	fixture := &pmgScopeFixture{calls: map[string]int{}, fail: "mail"}
	handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
	checkResults := func(want ...string) string {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		handler.ServeHTTP(w, r)
		require.Equal(t, http.StatusOK, w.Code)
		var got []string
		const prefix = `pulse_monitor_poll_total{instance="gateway",instance_type="pmg",result="`
		for line := range strings.SplitSeq(w.Body.String(), "\n") {
			if strings.HasPrefix(line, "pulse_monitor_poll_total{") {
				require.True(t, strings.HasPrefix(line, prefix), "unexpected poll labels: %s", line)
				got = append(got, strings.TrimPrefix(line, prefix))
			}
		}
		t.Logf("scraped PMG results: %v", got)
		require.ElementsMatch(t, want, got)
		return w.Body.String()
	}

	m.pollPMGInstance(t.Context(), "gateway", fixture)
	scrape := checkResults(`partial"} 1`)
	// Reachability is still fresh. Collection coverage is a separate signal.
	require.Contains(t, scrape, `pulse_monitor_poll_last_success_timestamp{instance="gateway",instance_type="pmg"}`)
	require.NotContains(t, scrape, "pulse_monitor_poll_errors_total{")
	status := m.pollStatusMap["pmg::gateway"]
	require.Equal(t, pollReadErrorCategory, status.LastErrorCategory)
	require.Zero(t, status.ConsecutiveFailures)
	require.Nil(t, m.state.GetSnapshot().PMGInstances[0].MailStats)

	// If several member reads fail, record one partial poll, not an event for
	// each read, member, or operation.
	m.pollPMGInstance(t.Context(), "gateway", &pmgManyMemberFixture{members: 8, pmgScopeFixture: *fixture})
	checkResults(`partial"} 2`)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fixture.onVersion = cancel
	m.pollPMGInstance(ctx, "gateway", fixture)
	scrape = checkResults(`partial"} 2`, `error"} 1`)
	require.Contains(t, scrape, `pulse_monitor_poll_errors_total{error_type="canceled",instance="gateway",instance_type="pmg"} 1`)

	fixture.onVersion = nil
	fixture.fail = ""
	m.pollPMGInstance(t.Context(), "gateway", fixture)
	checkResults(`partial"} 2`, `error"} 1`, `success"} 1`)
	require.Empty(t, status.LastErrorCategory)
	require.NotNil(t, m.state.GetSnapshot().PMGInstances[0].MailStats)

	config.Mu.Lock()
	m.config.PMGInstances[0].Disabled = true
	config.Mu.Unlock()
	m.pollPMGInstance(t.Context(), "gateway", fixture)
	checkResults(`partial"} 2`, `error"} 1`, `success"} 1`)
}
