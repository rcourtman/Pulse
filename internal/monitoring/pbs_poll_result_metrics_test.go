package monitoring

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
)

func TestPBSPollMetricsDistinguishPartialCollection(t *testing.T) {
	t.Parallel()
	const (
		version   = "/version"
		node      = "/nodes/localhost/status"
		stores    = "/admin/datastore"
		detail    = "/admin/datastore/backups/status"
		namespace = "/admin/datastore/backups/namespace"
		verify    = "/admin/verify"
	)
	for _, tt := range []struct {
		name   string
		faults map[string]int
		empty  bool
		want   string
	}{
		{name: "datastore inventory", faults: map[string]int{stores: 503}, want: "partial"},
		{name: "datastore status", faults: map[string]int{detail: 503}, want: "partial"},
		{name: "namespace inventory", faults: map[string]int{namespace: 403}, want: "partial"},
		{name: "job inventory", faults: map[string]int{verify: 503}, want: "partial"},
		{name: "node metrics read error", faults: map[string]int{node: 503}, want: "partial"},
		{name: "several read failures count once", faults: map[string]int{detail: 503, namespace: 403, verify: 503, node: 503}, want: "partial"},
		{name: "version fallback", faults: map[string]int{version: 403}, want: "success"},
		{name: "expected optional endpoint limits", faults: map[string]int{node: 403, namespace: 404}, want: "success"},
		{name: "readable empty datastore inventory", empty: true, want: "success"},
		{name: "no reachable connection", faults: map[string]int{version: 503, stores: 503}, want: "error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// Both polls use the same client and exporter. Clearing the
			// fixture's faults proves recovery without resetting counters.
			var healthy atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := strings.TrimPrefix(r.URL.Path, "/api2/json")
				if !healthy.Load() {
					if code := tt.faults[path]; code != 0 {
						http.Error(w, http.StatusText(code), code)
						return
					}
				}
				switch path {
				case version:
					fmt.Fprint(w, `{"data":{"version":"4.2.0"}}`)
				case node:
					fmt.Fprint(w, `{"data":{"cpu":0.2,"memory":{"used":512,"total":1024},"uptime":120}}`)
				case stores:
					if tt.empty {
						fmt.Fprint(w, `{"data":[]}`)
						return
					}
					fmt.Fprint(w, `{"data":[{"store":"backups"}]}`)
				case detail:
					fmt.Fprint(w, `{"data":{"status":"available","used":250,"total":1000,"avail":750}}`)
				default:
					fmt.Fprint(w, `{"data":[]}`)
				}
			}))
			t.Cleanup(server.Close)
			client, err := pbs.NewClient(pbs.ClientConfig{
				Host: server.URL, TokenName: "pulse@pbs!fixture", TokenValue: "synthetic", Timeout: 5 * time.Second,
			})
			require.NoError(t, err)
			m := newPBSHealthAuthorityMonitor([]config.PBSInstance{
				{Name: "backup", Host: server.URL, MonitorDatastores: true, MonitorVerifyJobs: true},
			})
			reg := prometheus.NewPedanticRegistry()
			m.pollMetrics = newPollMetrics(reg)
			handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
			assertScrape := func(want ...string) string {
				t.Helper()
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
				require.Equal(t, http.StatusOK, w.Code)
				const prefix = `pulse_monitor_poll_total{instance="backup",instance_type="pbs",result="`
				var got []string
				for line := range strings.SplitSeq(w.Body.String(), "\n") {
					if strings.HasPrefix(line, "pulse_monitor_poll_total{") {
						require.True(t, strings.HasPrefix(line, prefix), "unexpected poll labels: %s", line)
						got = append(got, strings.TrimPrefix(line, prefix))
					}
				}
				t.Logf("scraped PBS results: %v", got)
				require.ElementsMatch(t, want, got)
				return w.Body.String()
			}

			m.pollPBSInstance(t.Context(), "backup", client)
			first := tt.want + `"} 1`
			scrape := assertScrape(first)
			status := m.pollStatusMap["pbs::backup"]
			require.NotNil(t, status)
			if tt.want == "error" {
				require.Equal(t, 1, status.ConsecutiveFailures)
				require.NotContains(t, scrape, "pulse_monitor_poll_last_success_timestamp{")
			} else {
				require.Zero(t, status.ConsecutiveFailures)
				require.False(t, status.LastSuccess.IsZero())
				require.Contains(t, scrape, `pulse_monitor_poll_last_success_timestamp{instance="backup",instance_type="pbs"}`)
				require.NotContains(t, scrape, "pulse_monitor_poll_errors_total{")
				require.Equal(t, "online", pbsInstanceByName(t, m.state.GetSnapshot(), "backup").Status)
			}

			healthy.Store(true)
			m.pollPBSInstance(t.Context(), "backup", client)
			if tt.want == "success" {
				assertScrape(`success"} 2`)
			} else {
				assertScrape(first, `success"} 1`)
			}
			require.Zero(t, m.pollStatusMap["pbs::backup"].ConsecutiveFailures)
		})
	}
}
