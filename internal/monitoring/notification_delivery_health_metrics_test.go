package monitoring

import (
	"sync"
	"testing"
	"testing/synctest"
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

func TestNotificationDeliveryHealthCheckAgeAcrossMonitors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := prometheus.NewPedanticRegistry()
		metrics := newPollMetrics(reg)
		first := &Monitor{pollMetrics: metrics}
		second := &Monitor{pollMetrics: metrics}
		scrape := func(wantSeconds float64) {
			t.Helper()
			// Scraping an unfinished check must not acquire Monitor.mu
			// or the projection lock already held by the check itself.
			first.mu.Lock()
			defer first.mu.Unlock()
			require.Equal(t, wantSeconds, scrapeDeliveryHealthCheckAge(t, reg))
		}
		startCheck := func(m *Monitor) func() {
			manager := alerts.NewManagerWithDataDir(t.TempDir())
			t.Cleanup(manager.Stop)
			reading, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			go func() {
				defer close(done)
				m.projectNotificationDeliveryHealth(manager, func() notifications.DeliveryHealth {
					close(reading)
					<-release
					return notifications.ClassifyQueueHealth(nil)
				})
			}()
			stop := sync.OnceFunc(func() {
				close(release)
				<-done
			})
			t.Cleanup(stop)
			<-reading
			return stop
		}

		scrape(0)
		stopFirst := startCheck(first)
		time.Sleep(20 * time.Second)
		scrape(20)
		stopSecond := startCheck(second)
		time.Sleep(10 * time.Second)
		scrape(30)
		stopFirst()
		scrape(10)
		stopSecond()
		scrape(0)
		t.Log("scrape ages: idle=0s, held=20s and 30s, younger check alone=10s, completed=0s")
	})
}
