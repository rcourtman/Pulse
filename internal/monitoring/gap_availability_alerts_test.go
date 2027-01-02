package monitoring

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	pkgmetrics "github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

const gapUnreachableCode = "availability_unreachable"

// newGapAvailabilityMonitor saves the checks and wires the path a probe result
// takes in production: status, resource store, alert manager and history.
func newGapAvailabilityMonitor(t *testing.T, targets ...config.AvailabilityTarget) *Monitor {
	t.Helper()
	mustSetMockEnabled(t, false)
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	if err := persistence.SaveAvailabilityTargets(targets); err != nil {
		t.Fatal(err)
	}
	manager := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(manager.Stop)
	alertConfig := manager.GetConfig()
	alertConfig.Enabled, alertConfig.ActivationState = true, alerts.ActivationActive
	manager.UpdateConfig(alertConfig)
	m := &Monitor{
		state: models.NewState(), config: &config.Config{DataPath: dir}, configPersist: persistence,
		alertManager: manager, taskQueue: NewTaskQueue(),
		pollStatusMap: map[string]*pollStatus{}, failureCounts: map[string]int{},
		lastOutcome: map[string]taskOutcome{}, circuitBreakers: map[string]*circuitBreaker{},
	}
	m.SetLicenseChecker(func(string) bool { return true })
	m.SetResourceStore(unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil)))
	return m
}

func gapAvailabilityTarget(id string, change func(*config.AvailabilityTarget)) config.AvailabilityTarget {
	target := config.NewAvailabilityTarget()
	target.ID, target.Name, target.Address = id, id, "192.0.2.30"
	target.Protocol, target.Enabled, target.FailureThreshold = config.AvailabilityProbeICMP, true, 2
	if change != nil {
		change(&target)
	}
	return config.NormalizeAvailabilityTarget(target)
}

func (m *Monitor) gapPublish() {
	m.updateResourceStore(m.currentStateWithScope())
}

// gapUnreachableAlerts maps each check that has an open unreachable alert to it.
func gapUnreachableAlerts(t *testing.T, m *Monitor) map[string]alerts.Alert {
	t.Helper()
	open := map[string]alerts.Alert{}
	for _, alert := range m.alertManager.GetActiveAlerts() {
		if alert.Metadata["incidentCode"] != gapUnreachableCode {
			continue
		}
		id, _ := alert.Metadata["incidentNativeID"].(string)
		if _, twice := open[id]; twice {
			t.Fatalf("check %q has two open unreachable alerts", id)
		}
		open[id] = alert
	}
	return open
}

// A web server that goes down must alert once it has failed as often as the
// check says, and only once, and the alert must end when the server answers.
func TestGapLocalCheckAlertsAtItsThresholdOnceAndRecovers(t *testing.T) {
	var down atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)
	host, portText, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText)
	target := gapAvailabilityTarget("web", func(target *config.AvailabilityTarget) {
		target.Protocol, target.Address, target.Port = config.AvailabilityProbeHTTP, host, port
	})
	m := newGapAvailabilityMonitor(t, target)
	poll := func() map[string]alerts.Alert {
		t.Helper()
		m.pollAvailabilityTarget(context.Background(), target)
		return gapUnreachableAlerts(t, m)
	}

	if open := poll(); len(open) != 0 {
		t.Fatalf("alerts while the server answers = %+v", open)
	}
	down.Store(true)
	if open := poll(); len(open) != 0 {
		t.Fatalf("one failure below the threshold of two alerted: %+v", open)
	}
	first, raised := poll()["web"]
	if !raised {
		t.Fatal("the server failed twice in a row and nobody was told")
	}
	again, open := poll()["web"]
	if !open || again.ID != first.ID || !again.StartTime.Equal(first.StartTime) {
		t.Fatalf("a further failure replaced the alert: before %+v, after %+v", first, again)
	}
	down.Store(false)
	if open := poll(); len(open) != 0 {
		t.Fatalf("alert still open after the server answered: %+v", open)
	}
	down.Store(true)
	if open := poll(); len(open) != 0 {
		t.Fatalf("failures from before the recovery still count: %+v", open)
	}
}

// With two places watching a service, one failing path is a path problem. The
// outage alert is for when nobody can reach it, and one path that gets through
// again ends it.
func TestGapTwoLocationCheckAlertsOnlyWhenNobodyReachesIt(t *testing.T) {
	target := gapAvailabilityTarget("api", func(target *config.AvailabilityTarget) {
		target.ObservationLocationIDs = []string{
			config.AvailabilityObservationLocationLocal, config.AvailabilityAgentObservationLocationID("edge"),
		}
	})
	m := newGapAvailabilityMonitor(t, target)
	now := time.Now().UTC()
	local := func(up bool) {
		outcome, err := AvailabilityProbeReachable, error(nil)
		if !up {
			outcome, err = AvailabilityProbeUnreachable, errors.New("timeout")
		}
		m.applyAvailabilityObservationDetailed(target, "local", now, time.Millisecond, outcome, outcome, nil, err, nil, "", time.Time{})
		m.gapPublish()
	}
	edge := func(outcome AvailabilityProbeOutcome) {
		m.applyProbeAvailabilityResultsAt("edge", []ProbeAvailabilityResult{{TargetID: "api", Outcome: outcome, CheckedAt: now}}, now)
	}

	local(true)
	for range 3 {
		edge(AvailabilityProbeUnreachable)
	}
	if open := gapUnreachableAlerts(t, m); len(open) != 0 {
		t.Fatalf("alerted although Pulse still reaches the service: %+v", open)
	}
	local(false)
	if open := gapUnreachableAlerts(t, m); len(open) != 0 {
		t.Fatalf("alerted while one path is below its threshold: %+v", open)
	}
	local(false)
	if _, open := gapUnreachableAlerts(t, m)["api"]; !open {
		t.Fatal("no path reaches the service and nobody was told")
	}
	edge(AvailabilityProbeReachable)
	if open := gapUnreachableAlerts(t, m); len(open) != 0 {
		t.Fatalf("alert still open although one path gets through: %+v", open)
	}
}

// When the machine that runs a check goes quiet, nothing is known about the
// checked service. Its open outage alert must not close as a recovery.
func TestGapSilentProbeAgentLeavesTheOutageAlertOpen(t *testing.T) {
	target := gapAvailabilityTarget("nas", func(target *config.AvailabilityTarget) {
		target.ObservationLocationIDs = []string{config.AvailabilityAgentObservationLocationID("edge")}
	})
	m := newGapAvailabilityMonitor(t, target)
	report := func(outcome AvailabilityProbeOutcome, receivedAt time.Time) {
		m.applyProbeAvailabilityResultsAt("edge", []ProbeAvailabilityResult{{TargetID: "nas", Outcome: outcome, CheckedAt: receivedAt}}, receivedAt)
	}
	now := time.Now().UTC()
	report(AvailabilityProbeUnreachable, now)
	report(AvailabilityProbeUnreachable, now)
	before, raised := gapUnreachableAlerts(t, m)["nas"]
	if !raised {
		t.Fatal("setup: the failing check did not alert")
	}

	// The last report the agent managed to send is older than the check allows.
	report(AvailabilityProbeUnreachable, now.Add(-24*time.Hour))
	if status := m.AvailabilityStatusSnapshot()["nas"]; status.Outcome != string(AvailabilityProbeIndeterminate) {
		t.Fatalf("setup: the silent agent's result still counts as current: %+v", status)
	}
	m.gapPublish()
	after, open := gapUnreachableAlerts(t, m)["nas"]
	if !open || after.ID != before.ID {
		t.Fatalf("the outage alert closed because its probe went silent: %+v", m.alertManager.GetActiveAlerts())
	}

	report(AvailabilityProbeReachable, time.Now().UTC())
	if open := gapUnreachableAlerts(t, m); len(open) != 0 {
		t.Fatalf("alert still open after a fresh pass: %+v", open)
	}
}

// Two services on one machine share its address. Only the one that is down may
// alert, and the other passing must not end that alert.
func TestGapTwoChecksOfOneAddressAlertSeparately(t *testing.T) {
	checkOnPort := func(id string, port int) config.AvailabilityTarget {
		return gapAvailabilityTarget(id, func(target *config.AvailabilityTarget) {
			target.Protocol, target.Port, target.FailureThreshold = config.AvailabilityProbeTCP, port, 1
		})
	}
	web, ssh := checkOnPort("web", 443), checkOnPort("ssh", 22)
	m := newGapAvailabilityMonitor(t, web, ssh)
	observe := func(target config.AvailabilityTarget, up bool) {
		outcome, err := AvailabilityProbeReachable, error(nil)
		if !up {
			outcome, err = AvailabilityProbeUnreachable, errors.New("connection refused")
		}
		m.applyAvailabilityObservationDetailed(target, target.ID, time.Now().UTC(), time.Millisecond, outcome, outcome, nil, err, nil, "", time.Time{})
		m.gapPublish()
	}

	observe(web, false)
	observe(ssh, true)
	open := gapUnreachableAlerts(t, m)
	if _, down := open["web"]; !down || len(open) != 1 {
		t.Fatalf("open outage alerts = %+v, want only the web check's", open)
	}
	observe(ssh, false)
	if open := gapUnreachableAlerts(t, m); len(open) != 2 {
		t.Fatalf("open outage alerts = %+v, want both checks'", open)
	}
	observe(web, true)
	open = gapUnreachableAlerts(t, m)
	if _, down := open["ssh"]; !down || len(open) != 1 {
		t.Fatalf("open outage alerts = %+v, want only the ssh check's", open)
	}
}

// The uptime page reads the stored observations. A failure filed as a pass, or
// under another check, would show uptime that never was.
func TestGapAvailabilityHistoryKeepsEachChecksOwnOutcomes(t *testing.T) {
	up := gapAvailabilityTarget("up", nil)
	down := gapAvailabilityTarget("down", nil)
	shared := gapAvailabilityTarget("shared", func(target *config.AvailabilityTarget) {
		target.ObservationLocationIDs = []string{
			config.AvailabilityObservationLocationLocal, config.AvailabilityAgentObservationLocationID("edge"),
		}
	})
	m := newGapAvailabilityMonitor(t, up, down, shared)
	store, err := pkgmetrics.NewStore(pkgmetrics.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	m.metricsStore = store

	at := time.Now().UTC().Add(-time.Minute)
	m.applyAvailabilityObservationDetailed(up, "up-1", at, 12*time.Millisecond, AvailabilityProbeReachable, AvailabilityProbeReachable, nil, nil, nil, "", time.Time{})
	m.applyAvailabilityObservationDetailed(down, "down-1", at, 30*time.Millisecond, AvailabilityProbeUnreachable, AvailabilityProbeUnreachable, nil, errors.New("timeout"), nil, "", time.Time{})
	// Pulse reaches the shared service and the second place does not, so the
	// service was up the whole time.
	m.applyAvailabilityObservationDetailed(shared, "shared-1", at, 8*time.Millisecond, AvailabilityProbeReachable, AvailabilityProbeReachable, nil, nil, nil, "", time.Time{})
	m.applyAvailabilityObservationDetailed(shared, "shared-2", at.Add(time.Second), 30*time.Millisecond, AvailabilityProbeUnreachable, AvailabilityProbeUnreachable, nil, errors.New("timeout"), nil, "edge", at.Add(time.Second))
	store.Flush()

	history, err := store.QueryAvailabilityHistory([]string{"up", "down", "shared"}, at.Add(-time.Minute), time.Now().UTC(), 120)
	if err != nil {
		t.Fatal(err)
	}
	for id, wantUp := range map[string]bool{"up": true, "down": false, "shared": true} {
		summary := history[id].Summary
		if (summary.ReachableSeconds > 0) != wantUp || (summary.UnreachableSeconds > 0) == wantUp {
			t.Errorf("%s: reachable %v s, unreachable %v s, want up = %t", id, summary.ReachableSeconds, summary.UnreachableSeconds, wantUp)
		}
	}
}
