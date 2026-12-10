package monitoring

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
)

func TestPBSBackupScanProgressOnPrometheusScrape(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const name = "fixture-backup"
		cfg := config.PBSInstance{Name: name, MonitorDatastores: true, MonitorBackups: true}
		m := newPBSHealthAuthorityMonitor([]config.PBSInstance{cfg})
		m.config.EnableBackupPolling = true
		m.config.BackupPollingCycles = 1
		m.setRuntimeContext(t.Context(), nil)
		reg := prometheus.NewPedanticRegistry()
		m.pollMetrics = newPollMetrics(reg)
		handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})

		newClient := func() (*pbs.Client, <-chan struct{}, func()) {
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			transport := proxyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				data := `[]`
				switch strings.TrimPrefix(r.URL.Path, "/api2/json") {
				case "/version":
					data = `{"version":"4.1.0"}`
				case "/nodes/localhost/status":
					data = `{"cpu":0.15,"memory":{"used":100,"total":1000}}`
				case "/admin/datastore":
					data = `[{"store":"archive"}]`
				case "/admin/datastore/archive/status":
					data = `{"status":"available","used":250,"total":1000,"avail":750}`
				case "/admin/datastore/archive/groups":
					close(entered)
					// Model a read that doesn't return on cancellation alone.
					<-release
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"data":` + data + `}`)),
				}, nil
			})
			client, err := pbs.NewClientWithTransport(t.Context(), pbs.ClientConfig{
				Host: "https://fixture.invalid", Timeout: time.Minute,
			}, transport)
			require.NoError(t, err)
			return client, entered, unblock
		}

		scrape := func(phase string, count, age, foreground int) {
			t.Helper()
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
			r.Header.Set("Accept", "text/plain; version=0.0.4")
			handler.ServeHTTP(w, r)
			require.Equal(t, http.StatusOK, w.Code)
			var samples []string
			for line := range strings.SplitSeq(w.Body.String(), "\n") {
				if strings.HasPrefix(line, "pulse_monitor_pbs_backup_scan_") ||
					strings.HasPrefix(line, `pulse_monitor_poll_inflight{instance_type="pbs"}`) ||
					strings.HasPrefix(line, `pulse_monitor_poll_total{instance="fixture-backup",instance_type="pbs"`) {
					samples = append(samples, line)
				}
			}
			want := []string{
				fmt.Sprintf("pulse_monitor_pbs_backup_scan_active %d", count),
				fmt.Sprintf("pulse_monitor_pbs_backup_scan_age_seconds %d", age),
			}
			if foreground > 0 {
				want = append(want, `pulse_monitor_poll_inflight{instance_type="pbs"} 0`,
					fmt.Sprintf(`pulse_monitor_poll_total{instance="fixture-backup",instance_type="pbs",result="success"} %d`, foreground))
			}
			t.Logf("%s: %v", phase, samples)
			require.ElementsMatch(t, want, samples)
		}

		owner := func() *pbsBackupPoll {
			t.Helper()
			m.mu.RLock()
			defer m.mu.RUnlock()
			p := m.pbsBackupPollers[name]
			require.NotNil(t, p)
			return p
		}

		scrape("idle", 0, 0, 0)
		first, firstEntered, releaseFirst := newClient()
		defer releaseFirst()
		m.replacePBSClient(name, first)
		m.pollPBSInstance(t.Context(), name, first)
		old := owner()
		synctest.Wait()
		requireChannelClosed(t, firstEntered, "first history read")
		time.Sleep(3 * time.Second)
		scrape("foreground success, history blocked", 1, 3, 1)

		m.pollPBSInstance(t.Context(), name, first)
		require.Same(t, old, owner(), "a foreground refresh must not stack a scan")
		time.Sleep(4 * time.Second)
		scrape("foreground advanced, oldest scan aged", 1, 7, 2)

		second, secondEntered, releaseSecond := newClient()
		defer releaseSecond()
		m.replacePBSClient(name, second)
		require.ErrorIs(t, old.ctx.Err(), context.Canceled)
		m.pollPBSInstance(t.Context(), name, second)
		current := owner()
		synctest.Wait()
		requireChannelClosed(t, secondEntered, "replacement history read")
		scrape("canceled read still held beside replacement", 2, 7, 3)

		releaseFirst()
		synctest.Wait()
		requireChannelClosed(t, old.done, "old scan cleanup")
		time.Sleep(time.Second)
		scrape("old scan drained, replacement still held", 1, 1, 3)
		releaseSecond()
		synctest.Wait()
		requireChannelClosed(t, current.done, "replacement scan cleanup")
		scrape("drained", 0, 0, 3)
	})
}

func requireChannelClosed(t *testing.T, ch <-chan struct{}, phase string) {
	t.Helper()
	select {
	case <-ch:
	default:
		t.Fatalf("did not observe %s", phase)
	}
}
