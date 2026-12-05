package monitoring

import (
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/require"
)

const deliveryHealthCheckAgeMetric = "pulse_monitor_notification_delivery_health_check_age_seconds"

func scrapeDeliveryHealthCheckAge(t *testing.T, reg *prometheus.Registry) float64 {
	t.Helper()
	families, err := reg.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() == deliveryHealthCheckAgeMetric {
			require.Len(t, family.GetMetric(), 1, "metric is process-wide")
			sample := family.GetMetric()[0]
			require.Empty(t, sample.GetLabel())
			require.NotNil(t, sample.GetGauge())
			return sample.GetGauge().GetValue()
		}
	}
	t.Fatalf("missing series %s", deliveryHealthCheckAgeMetric)
	return 0
}

func waitForDeliveryHealthCheckAge(t *testing.T, reg *prometheus.Registry, minimum float64) float64 {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		age := scrapeDeliveryHealthCheckAge(t, reg)
		if age >= minimum {
			return age
		}
		if time.Now().After(deadline) {
			t.Fatalf("evaluation waiting for Monitor.mu: scrape age = %gs, want at least %gs", age, minimum)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestNotificationDeliveryHealthCheckAgeAcrossMonitors(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()
	metrics := newPollMetrics(reg)
	require.Zero(t, scrapeDeliveryHealthCheckAge(t, reg))
	newMonitor := func() *Monitor {
		manager := alerts.NewManagerWithDataDir(t.TempDir())
		t.Cleanup(manager.Stop)
		return &Monitor{
			pollMetrics:     metrics,
			alertManager:    manager,
			notificationMgr: &notifications.NotificationManager{},
		}
	}

	// A periodic check can get stuck before it even checks the cadence.
	first := newMonitor()
	first.mu.Lock()
	releaseMonitor := sync.OnceFunc(first.mu.Unlock)
	first.deliveryHealthProjectionMu.Lock()
	releaseFirstProjection := sync.OnceFunc(first.deliveryHealthProjectionMu.Unlock)
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		first.evaluateNotificationDelivery(time.Now())
	}()
	t.Cleanup(func() {
		releaseMonitor()
		releaseFirstProjection()
		<-firstDone
	})

	// Mutex waits use real time. The assertion depends on a rising gauge
	// while that lock is held, not on a guessed goroutine startup delay.
	firstAge := waitForDeliveryHealthCheckAge(t, reg, 0.02)
	firstAgeObserved := time.Now()
	releaseMonitor()
	awaitHealthEvaluationAdmission(t, first)

	// A concurrent queue-health reconciliation uses the same process-wide
	// series, but its younger start cannot replace the first check's age.
	second := newMonitor()
	second.deliveryHealthProjectionMu.Lock()
	releaseSecondProjection := sync.OnceFunc(second.deliveryHealthProjectionMu.Unlock)
	secondStarted := time.Now()
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		second.reconcileNotificationDelivery()
	}()
	t.Cleanup(func() {
		releaseSecondProjection()
		<-secondDone
	})
	awaitHealthEvaluationAdmission(t, second)

	scrapeBegan := time.Now()
	combinedAge := scrapeDeliveryHealthCheckAge(t, reg)
	require.GreaterOrEqual(t, combinedAge, firstAge+scrapeBegan.Sub(firstAgeObserved).Seconds(),
		"the first check retains its start time across the handoff to projection")
	require.Greater(t, combinedAge, scrapeBegan.Sub(secondStarted).Seconds(),
		"the oldest unfinished check determines the process-wide age")
	releaseFirstProjection()
	<-firstDone

	secondAge := scrapeDeliveryHealthCheckAge(t, reg)
	require.Positive(t, secondAge)
	require.LessOrEqual(t, secondAge, time.Since(secondStarted).Seconds(),
		"the second evaluation is the only one still unfinished")
	releaseSecondProjection()
	<-secondDone
	require.Zero(t, scrapeDeliveryHealthCheckAge(t, reg))
	t.Logf("scraped %.3fs before cadence admission, %.3fs for overlapping checks, %.3fs for the younger check alone, and 0s after both returned", firstAge, combinedAge, secondAge)
}

func TestNotificationDeliveryHealthCheckAgeClearsOnThrottle(t *testing.T) {
	reg := prometheus.NewPedanticRegistry()
	m := &Monitor{pollMetrics: newPollMetrics(reg), lastDeliveryHealthCheck: time.Now()}
	last := m.lastDeliveryHealthCheck
	m.mu.Lock()
	releaseMonitor := sync.OnceFunc(m.mu.Unlock)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.evaluateNotificationDelivery(last.Add(time.Second))
	}()
	t.Cleanup(func() {
		releaseMonitor()
		<-done
	})
	waitForDeliveryHealthCheckAge(t, reg, 0.001)
	releaseMonitor()
	<-done
	require.Equal(t, last, m.lastDeliveryHealthCheck, "the periodic evaluation must still be throttled")
	require.Zero(t, scrapeDeliveryHealthCheckAge(t, reg), "an evaluation that returns without reading must not leave a sample aging")
}

func awaitHealthEvaluationAdmission(t *testing.T, m *Monitor) {
	t.Helper()
	require.Eventually(t, func() bool {
		m.mu.RLock()
		defer m.mu.RUnlock()
		return !m.lastDeliveryHealthCheck.IsZero()
	}, 2*time.Second, 5*time.Millisecond, "the check must pass cadence admission")
}
