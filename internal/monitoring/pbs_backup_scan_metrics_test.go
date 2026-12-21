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
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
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

func TestPBSBackupScanPanicKeepsOwnershipUntilRecoveryReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const name = "fixture-panic"
		cfg := config.PBSInstance{Name: name, MonitorDatastores: true, MonitorBackups: true}
		m := newPBSHealthAuthorityMonitor([]config.PBSInstance{cfg})
		m.config.EnableBackupPolling = true
		reg := prometheus.NewPedanticRegistry()
		m.pollMetrics = newPollMetrics(reg)
		handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})

		read, panicNow := make(chan struct{}), make(chan struct{})
		panicRead := sync.OnceFunc(func() { close(panicNow) })
		client, err := pbs.NewClientWithTransport(t.Context(), pbs.ClientConfig{
			// The fake clock advance below also drains net/http's timer
			// for the synthetic RoundTripper that never returned.
			Host: "https://fixture.invalid", Timeout: time.Second,
		}, proxyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/groups") {
				close(read)
				<-panicNow
				panic("fixture PBS backup read")
			}
			return nil, fmt.Errorf("unexpected PBS route: %s", r.URL.Path)
		}))
		require.NoError(t, err)
		m.replacePBSClient(name, client)

		logEntered, logRelease := make(chan struct{}), make(chan struct{})
		unblockLog := sync.OnceFunc(func() { close(logRelease) })
		defer setPackageTestLogOutput(t, stalledNodeOfflineLog{
			message: `"goroutine":"pollPBSBackups-fixture-panic"`, entered: logEntered, release: logRelease,
		}, zerolog.ErrorLevel)()
		defer unblockLog()
		defer panicRead()

		m.pollPBSBackupsAsync(name, client, &cfg, []models.PBSDatastore{{Name: "archive"}}, nil, nil)
		synctest.Wait()
		requireChannelClosed(t, read, "backup history read")
		m.mu.RLock()
		owner := m.pbsBackupPollers[name]
		m.mu.RUnlock()
		require.NotNil(t, owner)

		panicRead()
		synctest.Wait()
		requireChannelClosed(t, logEntered, "panic recovery diagnostic")
		time.Sleep(7 * time.Second)

		scrape := func(phase string, active, age int) {
			t.Helper()
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			require.Equal(t, http.StatusOK, w.Code)
			var samples []string
			for line := range strings.SplitSeq(w.Body.String(), "\n") {
				if strings.HasPrefix(line, "pulse_monitor_pbs_backup_scan_") {
					samples = append(samples, line)
				}
			}
			t.Logf("%s: %v", phase, samples)
			assert.ElementsMatch(t, []string{
				fmt.Sprintf("pulse_monitor_pbs_backup_scan_active %d", active),
				fmt.Sprintf("pulse_monitor_pbs_backup_scan_age_seconds %d", age),
			}, samples)
		}
		scrape("panic diagnostic held", 1, 7)
		select {
		case <-owner.done:
			t.Error("old worker signaled completion before recovery returned")
		default:
		}
		tryAdmission := func() (*pbsBackupPoll, string) {
			m.mu.RLock()
			last := m.lastPBSBackupPoll[name]
			m.mu.RUnlock()
			return m.beginPBSBackupPoll(name, client, last, time.Now())
		}
		if extra, reason := tryAdmission(); extra != nil {
			m.finishPBSBackupPoll(name, extra)
			t.Error("same client admitted another scan while recovery was held")
		} else {
			require.Equal(t, "a backup scan is already in progress", reason)
		}

		unblockLog()
		synctest.Wait()
		requireChannelClosed(t, owner.done, "backup worker cleanup")
		scrape("recovery returned", 0, 0)
		next, reason := tryAdmission()
		require.NotNil(t, next, "admission after cleanup: %s", reason)
		m.finishPBSBackupPoll(name, next)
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
