package monitoring

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/require"
)

type deadManRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn deadManRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func deadManResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func newDeadManTestRuntime(t *testing.T, now time.Time, transport http.RoundTripper) *deadManRuntime {
	t.Helper()
	runtime := newDeadManRuntime(t.TempDir())
	runtime.startupAt = now
	runtime.now = func() time.Time { return now }
	runtime.retryDelays = nil
	runtime.client = &http.Client{
		Transport: transport,
		Timeout:   time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return runtime
}

// Single-cycle tests run the same transitions with a synchronous checkpoint
// so they can assert the persisted result immediately. Transport independence
// and shutdown drain are exercised through run.
func (d *deadManRuntime) runCycle(ctx context.Context, configURL func() string, progress func() time.Time) {
	d.runCycleWithCheckpoint(ctx, configURL, progress, d.writeCheckpoint)
}

func TestDeadManRunCycleSendsHealthySignalAndPersistsProgress(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	var request *http.Request
	runtime := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(got *http.Request) (*http.Response, error) {
		request = got
		return deadManResponse(http.StatusOK, "OK"), nil
	}))

	runtime.runCycle(
		context.Background(),
		func() string { return "https://watchdog.example.com/ping/secret-token" },
		func() time.Time { return now.Add(-5 * time.Second) },
	)

	if request == nil || request.Method != http.MethodGet || request.URL.String() != "https://watchdog.example.com/ping/secret-token" {
		t.Fatalf("healthy request = %#v", request)
	}
	status := runtime.statusSnapshot()
	if status.State != "healthy" || status.LastSuccessAt == nil || status.ConsecutiveFailures != 0 {
		t.Fatalf("healthy status = %+v", status)
	}
	persisted, err := loadDeadManState(runtime.statePath)
	if err != nil {
		t.Fatalf("loadDeadManState: %v", err)
	}
	if !persisted.Enabled || persisted.LastHealthyAt.IsZero() || persisted.LastSuccessfulPing.IsZero() {
		t.Fatalf("persisted healthy state = %+v", persisted)
	}
}

func TestDeadManRunCycleRejectsEncodedNonSuccessEndpoint(t *testing.T) {
	t.Parallel()
	for _, suffix := range []string{"%66ail", "st%61rt", "lo%67"} {
		t.Run(suffix, func(t *testing.T) {
			now := time.Date(2026, 9, 8, 3, 0, 0, 0, time.UTC)
			calls := 0
			runtime := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				return deadManResponse(http.StatusOK, "OK"), nil
			}))
			runtime.runCycle(context.Background(),
				func() string { return "https://watchdog.example.com/ping/secret-token/" + suffix },
				func() time.Time { return now })
			if calls != 0 {
				t.Fatalf("invalid endpoint received %d requests", calls)
			}
			status := runtime.statusSnapshot()
			if status.State != "misconfigured" || status.LastSuccessAt != nil {
				t.Fatalf("invalid endpoint status = %+v", status)
			}
			if strings.Contains(status.LastError, "secret-token") {
				t.Fatal("configuration error exposed the destination token")
			}
		})
	}
}

func TestDeadManRunCycleSignalsFailureWhenCanonicalMonitorStalls(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	var method, path, body string
	runtime := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		method = request.Method
		path = request.URL.Path
		data, _ := io.ReadAll(request.Body)
		body = string(data)
		return deadManResponse(http.StatusOK, "OK"), nil
	}))

	runtime.runCycle(
		context.Background(),
		func() string { return "https://watchdog.example.com/ping/secret-token" },
		func() time.Time { return now.Add(-2 * time.Minute) },
	)

	if method != http.MethodPost || path != "/ping/secret-token/fail" || !strings.Contains(body, "monitoring has stopped") {
		t.Fatalf("stalled signal = method %q path %q body %q", method, path, body)
	}
	status := runtime.statusSnapshot()
	if status.State != "monitor_stalled" || status.LastSuccessAt != nil {
		t.Fatalf("stalled status = %+v", status)
	}
}

func TestDeadManMonitoringFreshnessBoundaries(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 7, 23, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		progress time.Time
		healthy  bool
	}{
		{"missing progress", time.Time{}, false},
		{"current progress", now, true},
		{"freshness limit", now.Add(-deadManMonitoringFreshness), true},
		{"expired progress", now.Add(-deadManMonitoringFreshness - time.Nanosecond), false},
		{"tolerated clock skew", now.Add(5 * time.Second), true},
		{"excessive clock skew", now.Add(5*time.Second + time.Nanosecond), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var method, path string
			attempts := 0
			runtime := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(request *http.Request) (*http.Response, error) {
				attempts++
				method, path = request.Method, request.URL.Path
				return deadManResponse(http.StatusOK, "OK"), nil
			}))
			runtime.runCycle(context.Background(), func() string {
				return "https://watchdog.example.com/ping/test-token"
			}, func() time.Time { return tc.progress })

			wantMethod, wantPath, wantState := http.MethodPost, "/ping/test-token/fail", "monitor_stalled"
			if tc.healthy {
				wantMethod, wantPath, wantState = http.MethodGet, "/ping/test-token", "healthy"
			}
			if attempts != 1 || method != wantMethod || path != wantPath {
				t.Fatalf("signal = %d attempts, %s %s; want one %s %s", attempts, method, path, wantMethod, wantPath)
			}
			status := runtime.statusSnapshot()
			if status.State != wantState || (status.LastSuccessAt != nil) != tc.healthy {
				t.Fatalf("status = %+v; want state %s, healthy success %t", status, wantState, tc.healthy)
			}
		})
	}
}

func TestDeadManRetriesTransientResponsesButNotPermanentRejections(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	t.Run("retries server failures", func(t *testing.T) {
		attempts := 0
		runtime := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
			attempts++
			if attempts < 3 {
				return deadManResponse(http.StatusServiceUnavailable, "unavailable"), nil
			}
			return deadManResponse(http.StatusOK, "OK"), nil
		}))
		runtime.retryDelays = []time.Duration{0, 0}
		runtime.runCycle(context.Background(), func() string {
			return "https://watchdog.example.com/ping/retry-token"
		}, func() time.Time { return now })
		if attempts != 3 || runtime.statusSnapshot().State != "healthy" {
			t.Fatalf("attempts = %d status = %+v", attempts, runtime.statusSnapshot())
		}
	})

	t.Run("does not follow redirects", func(t *testing.T) {
		attempts := 0
		runtime := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
			attempts++
			response := deadManResponse(http.StatusFound, "redirect")
			response.Header.Set("Location", "https://collector.example.net/capture")
			return response, nil
		}))
		runtime.retryDelays = []time.Duration{0, 0}
		runtime.runCycle(context.Background(), func() string {
			return "https://watchdog.example.com/ping/never-forward-this-token"
		}, func() time.Time { return now })
		status := runtime.statusSnapshot()
		if attempts != 1 || status.State != "delivery_failed" || strings.Contains(status.LastError, "never-forward-this-token") {
			t.Fatalf("attempts = %d status = %+v", attempts, status)
		}
	})

	t.Run("rejects deceptive success body", func(t *testing.T) {
		attempts := 0
		runtime := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
			attempts++
			return deadManResponse(http.StatusOK, "Ping not found"), nil
		}))
		runtime.retryDelays = []time.Duration{0, 0}
		runtime.runCycle(context.Background(), func() string {
			return "https://watchdog.example.com/ping/missing-token"
		}, func() time.Time { return now })
		if attempts != 1 || runtime.statusSnapshot().State != "delivery_failed" {
			t.Fatalf("attempts = %d status = %+v", attempts, runtime.statusSnapshot())
		}
	})
}

func TestDeadManRestartGapIsReportedExternallyAndRecordedInAlertHistory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	startup := time.Now().UTC().Truncate(time.Second)
	endpoint := "https://watchdog.example.com/ping/restart-token"
	previous := deadManPersistedState{
		SchemaVersion:       deadManStateSchemaVersion,
		EndpointFingerprint: deadManEndpointFingerprint(endpoint),
		Enabled:             true,
		StartedAt:           startup.Add(-time.Hour),
		LastHealthyAt:       startup.Add(-5 * time.Minute),
	}
	statePath := dir + "/alerts/deadman-state.json"
	if err := persistDeadManState(statePath, previous); err != nil {
		t.Fatalf("persist previous state: %v", err)
	}

	var method, body string
	runtime := newDeadManRuntime(dir)
	runtime.startupAt = startup
	runtime.now = func() time.Time { return startup }
	runtime.retryDelays = nil
	runtime.client = &http.Client{Transport: deadManRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		method = request.Method
		data, _ := io.ReadAll(request.Body)
		body = string(data)
		return deadManResponse(http.StatusOK, "OK"), nil
	})}
	manager := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
	t.Cleanup(manager.Stop)

	runtime.runCycle(context.Background(), func() string { return endpoint }, func() time.Time { return startup })
	runtime.alertProjection.drain(manager)

	if method != http.MethodPost || !strings.Contains(body, "unexpected shutdown") || !strings.Contains(body, "5m0s") {
		t.Fatalf("restart report = method %q body %q", method, body)
	}
	status := runtime.statusSnapshot()
	if status.LastInterruption == nil || status.LastInterruption.CleanShutdown || status.LastInterruption.DurationSecs != 300 {
		t.Fatalf("restart status = %+v", status)
	}
	history := manager.GetAlertHistory(0)
	found := false
	for _, alert := range history {
		if alert.ID == alerts.SystemAlertID(alerts.DeadManInterruptionAlertType) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("restart interruption missing from alert history: %+v", history)
	}
	stored, err := loadDeadManState(statePath)
	if err != nil {
		t.Fatalf("load restart state: %v", err)
	}
	if stored.LastInterruption == nil || stored.LastInterruption.DurationSecs != 300 {
		t.Fatalf("stored interruption = %+v", stored.LastInterruption)
	}
}

func TestDeadManStopWinsAgainstLaterHeartbeatWrites(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	requests := 0
	runtime := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		mu.Lock()
		requests++
		mu.Unlock()
		return deadManResponse(http.StatusOK, "OK"), nil
	}))
	endpoint := "https://watchdog.example.com/ping/stop-token"
	runtime.runCycle(context.Background(), func() string { return endpoint }, func() time.Time { return now })
	stoppedAt := now.Add(30 * time.Second)
	runtime.stop(stoppedAt, nil)
	runtime.runCycle(context.Background(), func() string { return endpoint }, func() time.Time { return stoppedAt })

	mu.Lock()
	requestCount := requests
	mu.Unlock()
	if requestCount != 1 {
		t.Fatalf("requests after stop = %d, want 1", requestCount)
	}
	stored, err := loadDeadManState(runtime.statePath)
	if err != nil {
		t.Fatalf("load stopped state: %v", err)
	}
	if !stored.StoppedAt.Equal(stoppedAt) {
		t.Fatalf("stoppedAt = %s, want %s", stored.StoppedAt, stoppedAt)
	}
}

func TestDeadManConfigurationChangeCancelsActiveSignalWithoutRecordingFailure(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	started := make(chan struct{})
	finished := make(chan struct{})
	runtime := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		close(started)
		<-request.Context().Done()
		return nil, request.Context().Err()
	}))

	go func() {
		defer close(finished)
		runtime.runCycle(context.Background(), func() string {
			return "https://watchdog.example.com/ping/replaced-token"
		}, func() time.Time { return now })
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("heartbeat request did not start")
	}
	runtime.notifyConfigChanged()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("configuration change did not cancel heartbeat request")
	}
	status := runtime.statusSnapshot()
	if status.ConsecutiveFailures != 0 || status.State == "delivery_failed" {
		t.Fatalf("cancelled replacement recorded a delivery failure: %+v", status)
	}
}

func TestDeadManDialRejectsLoopbackResolution(t *testing.T) {
	t.Parallel()
	connection, err := deadManDialContext(context.Background(), "tcp", "localhost:80")
	if connection != nil {
		_ = connection.Close()
		t.Fatal("loopback watchdog dial unexpectedly succeeded")
	}
	if err == nil {
		t.Fatal("loopback watchdog dial unexpectedly returned no error")
	}
}

func TestDeadManDialRejectsPulseInterfaceAddress(t *testing.T) {
	t.Parallel()
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatalf("enumerate local interfaces: %v", err)
	}
	for _, address := range addresses {
		ip, _, err := net.ParseCIDR(address.String())
		if err != nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			continue
		}
		connection, dialErr := deadManDialContext(context.Background(), "tcp", net.JoinHostPort(ip.String(), "80"))
		if connection != nil {
			_ = connection.Close()
			t.Fatalf("same-host watchdog dial to %s unexpectedly succeeded", ip)
		}
		if dialErr == nil {
			t.Fatalf("same-host watchdog dial to %s unexpectedly returned no error", ip)
		}
		return
	}
	t.Skip("no non-loopback interface address available")
}

func TestDeadManDeliveryRecoveryDoesNotClearMonitoringStall(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 8, 1, 0, 0, 0, time.UTC)
	responseStatus := http.StatusServiceUnavailable
	attempts := 0
	runtime := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		attempts++
		return deadManResponse(responseStatus, "OK"), nil
	}))
	runtime.retryDelays = []time.Duration{0, 0}
	manager := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
	t.Cleanup(manager.Stop)
	progress := now.Add(-2 * time.Minute)
	cycle := func() {
		runtime.runCycle(context.Background(), func() string {
			return "https://watchdog.example.com/ping/test-token"
		}, func() time.Time { return progress })
		runtime.alertProjection.drain(manager)
	}
	assertActive := func(alertType string, want bool) {
		t.Helper()
		found := false
		for _, alert := range manager.GetActiveAlerts() {
			if alert.ID == alerts.SystemAlertID(alertType) {
				found = true
			}
		}
		if found != want {
			t.Fatalf("active %s = %t; want %t", alertType, found, want)
		}
	}
	for failedCycles := 1; failedCycles <= 3; failedCycles++ {
		cycle()
		status := runtime.statusSnapshot()
		if status.ConsecutiveFailures != failedCycles || status.State != "monitor_stalled" || status.LastSuccessAt != nil {
			t.Fatalf("after %d failed cycles: %+v", failedCycles, status)
		}
		if attempts != failedCycles*3 {
			t.Fatalf("attempts = %d; want %d", attempts, failedCycles*3)
		}
		assertActive(alerts.DeadManDeliveryAlertType, failedCycles == 3)
		assertActive(alerts.DeadManMonitoringStalledAlertType, true)
	}

	// Accepting a failure signal repairs delivery, not the stalled monitor.
	responseStatus = http.StatusOK
	cycle()
	status := runtime.statusSnapshot()
	if status.ConsecutiveFailures != 0 || status.State != "monitor_stalled" || status.LastSuccessAt != nil {
		t.Fatalf("after delivery recovery: %+v", status)
	}
	assertActive(alerts.DeadManDeliveryAlertType, false)
	assertActive(alerts.DeadManMonitoringStalledAlertType, true)

	progress = now
	cycle()
	status = runtime.statusSnapshot()
	if status.State != "healthy" || status.LastSuccessAt == nil || status.ConsecutiveFailures != 0 {
		t.Fatalf("after monitor recovery: %+v", status)
	}
	assertActive(alerts.DeadManDeliveryAlertType, false)
	assertActive(alerts.DeadManMonitoringStalledAlertType, false)
}

func holdDeadManAlertManager(t *testing.T, manager *alerts.Manager) func() {
	t.Helper()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	manager.SetOperatorIntentContextResolver(func(string, time.Time) (alerts.OperatorIntentContext, bool) {
		enterOnce.Do(func() { close(entered) })
		<-release
		return alerts.OperatorIntentContext{}, false
	})
	go func() {
		defer close(done)
		// The preview invokes its resolver while holding the real manager
		// lock; no timing guess or replacement for the manager is needed.
		_, _ = manager.PreviewIntentPolicy(alerts.AlertIntentPolicyPreviewRequest{
			ResourceID: "vm:fixture", ResourceType: "vm",
			Signal: string(alerts.AlertIntentSignalOffline), ConditionActive: true,
		})
	}()
	unblock := func() {
		releaseOnce.Do(func() { close(release) })
		<-done
	}
	t.Cleanup(unblock)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("fixture could not hold alert manager")
	}
	return unblock
}

func TestDeadManSignalsAndRecoversWhileAlertManagerIsBlocked(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	endpoint := "https://watchdog.example.com/ping/fixture"
	dir := t.TempDir()
	statePath := dir + "/alerts/deadman-state.json"
	require.NoError(t, persistDeadManState(statePath, deadManPersistedState{
		SchemaVersion: deadManStateSchemaVersion, EndpointFingerprint: deadManEndpointFingerprint(endpoint),
		Enabled: true, StartedAt: start.Add(-time.Hour), LastHealthyAt: start.Add(-5 * time.Minute),
	}))
	type signal struct {
		method, path, body string
	}
	received := make(chan signal, 4)
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		received <- signal{r.Method, r.URL.Path, string(body)}
		w.WriteHeader(http.StatusOK)
	}))
	defer receiver.Close()
	fixtureURL, err := url.Parse(receiver.URL)
	require.NoError(t, err)

	d := newDeadManRuntime(dir)
	d.startupAt = start
	d.interval = time.Hour // Step explicitly through the same run loop via its wake channel.
	var clock, progress atomic.Int64
	progress.Store(int64(-2 * time.Minute))
	d.now = func() time.Time { return start.Add(time.Duration(clock.Load())) }
	d.retryDelays = nil
	d.client = &http.Client{Timeout: time.Second, Transport: deadManRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		// Only the test transport routes the validated fixture URL to the
		// disposable receiver. Production DNS, TLS and host policy are intact.
		if r.URL.Host != "watchdog.example.com" || r.URL.Scheme != "https" {
			t.Errorf("unexpected fixture authority: %s", r.URL.Host)
			return deadManResponse(http.StatusBadRequest, ""), nil
		}
		c := r.Clone(r.Context())
		c.Host = ""
		c.URL.Host = fixtureURL.Host
		return receiver.Client().Transport.RoundTrip(c)
	})}
	manager := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
	t.Cleanup(manager.Stop)
	unblock := holdDeadManAlertManager(t, manager)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.run(ctx, func() string { return endpoint }, func() time.Time { return start.Add(time.Duration(progress.Load())) }, manager)
	}()
	defer func() {
		cancel()
		unblock()
		<-done
	}()
	expect := func(path, body string) {
		t.Helper()
		select {
		case item := <-received:
			require.Equal(t, http.MethodPost, item.method)
			require.Equal(t, path, item.path)
			require.Contains(t, item.body, body)
			require.NotContains(t, item.body, "fixture")
		case <-time.After(3 * time.Second):
			t.Fatalf("external watchdog did not receive %s while the manager lock was held", path)
		}
	}
	expect("/ping/fixture/fail", "monitoring has stopped")
	clock.Store(int64(time.Minute))
	d.wake <- struct{}{}
	expect("/ping/fixture/fail", "monitoring has stopped")
	clock.Store(int64(2 * time.Minute))
	progress.Store(clock.Load())
	d.wake <- struct{}{}
	expect("/ping/fixture", "previous unexpected shutdown")
	recoveredAt := start.Add(2 * time.Minute)
	require.Eventually(t, func() bool {
		s := d.statusSnapshot()
		return s.State == "healthy" && s.LastSuccessAt != nil && s.LastSuccessAt.Equal(recoveredAt)
	}, 3*time.Second, time.Millisecond)

	// Cancellation stops sends first, but the watchdog must not release the
	// store while its one projection worker still owns accepted updates.
	cancel()
	require.Eventually(t, func() bool {
		d.alertProjection.mu.Lock()
		defer d.alertProjection.mu.Unlock()
		return d.alertProjection.closed
	}, 3*time.Second, time.Millisecond)
	select {
	case <-done:
		t.Fatal("watchdog released ownership during active projection")
	default:
	}
	unblock()
	<-done
	require.Empty(t, manager.GetActiveAlerts())
	var restartRecords int
	for _, entry := range manager.GetAlertHistory(0) {
		if entry.ID == alerts.SystemAlertID(alerts.DeadManInterruptionAlertType) {
			restartRecords++
		}
	}
	require.Equal(t, 1, restartRecords, "the first healthy report must not erase local restart history")
	stored, err := loadDeadManState(statePath)
	require.NoError(t, err)
	require.NotNil(t, stored.LastInterruption)
	require.EqualValues(t, 300, stored.LastInterruption.DurationSecs)
	require.True(t, stored.LastSuccessfulPing.Equal(recoveredAt))
}

func TestDeadManConfigurationSaveDoesNotWaitForAlertProjection(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	receiving, cancelled := make(chan struct{}), make(chan struct{})
	d := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		close(receiving)
		<-req.Context().Done()
		close(cancelled)
		return nil, req.Context().Err()
	}))
	am := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
	t.Cleanup(am.Stop)
	unblock := holdDeadManAlertManager(t, am)
	endpoint := "https://watchdog.example.com/ping/fixture"
	persistence := config.NewConfigPersistence(t.TempDir())
	m := &Monitor{
		alertManager: am, configPersist: persistence, deadMan: d,
		deadManConfig: notifications.DeadManConfig{PingURL: endpoint},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cycleDone := make(chan struct{})
	go func() {
		defer close(cycleDone)
		d.runCycle(ctx, func() string { return m.deadManConfigSnapshot().PingURL }, func() time.Time { return now })
	}()
	select {
	case <-receiving:
	case <-time.After(3 * time.Second):
		t.Fatal("initial request did not start")
	}
	saveDone := make(chan error, 1)
	go func() { saveDone <- m.UpdateDeadManConfig(notifications.DeadManConfig{}) }()
	select {
	case err := <-saveDone:
		require.NoError(t, err)
	case <-time.After(3 * time.Second):
		unblock()
		<-saveDone
		t.Fatal("saving removal was held by the alert manager")
	}
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("removed endpoint's request was not cancelled")
	}
	<-cycleDone
	require.Zero(t, m.DeadManStatus().ConsecutiveFailures)
	require.Equal(t, "disabled", m.DeadManStatus().State)
	saved, err := persistence.LoadDeadManConfig()
	require.NoError(t, err)
	require.Empty(t, saved.PingURL)
}

func TestDeadManSupersededSnapshotDoesNotSend(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	d := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Error("a superseded configuration must not initiate a request")
		return deadManResponse(http.StatusOK, "OK"), nil
	}))
	d.runCycle(context.Background(), func() string {
		// The saved config changes after the cycle has begun reading its
		// snapshot but before it has ever admitted a request to transport.
		d.notifyConfigChanged()
		return "https://watchdog.example.com/ping/old-fixture"
	}, func() time.Time { return now })
	require.Nil(t, d.statusSnapshot().LastAttemptAt)
}

func TestDeadManSupersededProgressCannotQueueAStall(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	d := newDeadManTestRuntime(t, now, deadManRoundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("a removed destination must not receive a request")
		return deadManResponse(http.StatusOK, ""), nil
	}))
	endpoint := "https://watchdog.example.com/ping/fixture"
	m := &Monitor{deadMan: d, configPersist: config.NewConfigPersistence(t.TempDir()),
		deadManConfig: notifications.DeadManConfig{PingURL: endpoint}}
	d.runCycle(context.Background(), func() string { return m.deadManConfigSnapshot().PingURL }, func() time.Time {
		// The old cycle already has a destination and is still reading
		// progress when the operator completes removal.
		require.NoError(t, m.UpdateDeadManConfig(notifications.DeadManConfig{}))
		return now.Add(-2 * time.Minute)
	})
	require.Equal(t, "disabled", m.DeadManStatus().State)
	for _, update := range d.alertProjection.pending {
		require.False(t, update.alertType == alerts.DeadManMonitoringStalledAlertType && update.raise != nil,
			"cancelled cycle queued an obsolete stall after saved removal")
	}
}

func TestDeadManDialRejectsCloudMetadataDestinations(t *testing.T) {
	t.Parallel()
	for _, address := range []string{
		"169.254.169.254:80",
		"168.63.129.16:80",
		"100.100.100.200:80",
		"[fd00:ec2::254]:80",
		"[64:ff9b::a83f:8110]:80",
		"metadata.google.internal:80",
		"METADATA.GOOG.:80",
	} {
		connection, err := deadManDialContext(context.Background(), "tcp", address)
		if connection != nil {
			_ = connection.Close()
			t.Fatalf("watchdog dial to %s unexpectedly succeeded", address)
		}
		if err == nil || !strings.Contains(err.Error(), "cloud metadata") {
			t.Fatalf("watchdog dial to %s: error %v, want a cloud metadata refusal", address, err)
		}
	}
}
