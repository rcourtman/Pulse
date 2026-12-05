package monitoring

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func TestAgentReportApplyAgeOnPrometheusScrape(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := prometheus.NewPedanticRegistry()
		// Monitors on the same server share the process Prometheus registry.
		metrics := newPollMetrics(reg)
		first := Monitor{pollMetrics: metrics}
		second := Monitor{pollMetrics: metrics}
		handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
		scrape := func(want string) {
			t.Helper()
			request := httptest.NewRequest("GET", "/metrics", nil)
			request.Header.Set("Accept", "text/plain; version=0.0.4")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != 200 {
				t.Fatalf("scrape status %d", response.Code)
			}
			const prefix = "pulse_monitor_agent_report_apply_age_seconds"
			var got []string
			for line := range strings.SplitSeq(response.Body.String(), "\n") {
				if strings.HasPrefix(line, prefix) {
					got = append(got, line)
				}
			}
			if len(got) != 1 || got[0] != prefix+" "+want {
				t.Fatalf("apply age samples = %q, want one unlabelled sample of %s seconds", got, want)
			}
		}

		scrape("0")
		finishFirst := first.trackAgentReportApply()
		time.Sleep(4 * time.Minute)

		// A blocked host lifecycle lock must not stop the scrape. A report
		// on a different monitor can complete without clearing the old one.
		first.hostAgentLifecycleMu.Lock()
		scrape("240")
		finishSecond := second.trackAgentReportApply()
		time.Sleep(time.Second)
		scrape("241")
		finishSecond(true)
		scrape("241")
		first.hostAgentLifecycleMu.Unlock()

		finishThird := second.trackAgentReportApply()
		time.Sleep(time.Second)
		finishFirst(false)
		scrape("1")
		finishThird(true)
		scrape("0")
	})
}
