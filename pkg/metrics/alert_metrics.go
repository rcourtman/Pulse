package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

var (
	// Alert lifecycle metrics
	AlertsActive = NewActiveAlertsCollector(alerts.ActiveAlertCounts)

	AlertsFiredTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pulse_alerts_fired_total",
			Help: "Total number of alerts fired by level and type",
		},
		[]string{"level", "type"},
	)

	AlertsResolvedTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pulse_alerts_resolved_total",
			Help: "Total number of alerts resolved by type",
		},
		[]string{"type"},
	)

	AlertsAcknowledgedTotal = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "pulse_alerts_acknowledged_total",
			Help: "Total number of alerts acknowledged",
		},
	)

	AlertDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "pulse_alert_duration_seconds",
			Help:    "Duration of alerts from fire to resolve",
			Buckets: []float64{60, 300, 900, 1800, 3600, 7200, 14400, 28800, 86400}, // 1m to 1d
		},
		[]string{"type"},
	)

	// Suppression and quiet hours metrics
	AlertsSuppressedTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pulse_alerts_suppressed_total",
			Help: "Total number of alerts suppressed by reason",
		},
		[]string{"reason"}, // flapping, rate_limit
	)

	AlertsRateLimitedTotal = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "pulse_alerts_rate_limited_total",
			Help: "Total number of alerts suppressed due to rate limiting",
		},
	)
)

type activeAlertsCollector struct {
	desc   *prometheus.Desc
	counts func() []alerts.ActiveAlertCount
}

// NewActiveAlertsCollector reports open alerts as they are at each scrape.
// Counting openings and recoveries instead would drift with every one missed.
func NewActiveAlertsCollector(counts func() []alerts.ActiveAlertCount) prometheus.Collector {
	return &activeAlertsCollector{
		desc:   prometheus.NewDesc("pulse_alerts_active", "Number of currently active alerts by level and type", []string{"level", "type"}, nil),
		counts: counts,
	}
}

func (c *activeAlertsCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.desc }

func (c *activeAlertsCollector) Collect(ch chan<- prometheus.Metric) {
	for _, count := range c.counts() {
		ch <- prometheus.MustNewConstMetric(c.desc, prometheus.GaugeValue, float64(count.Count), string(count.Level), count.Type)
	}
}

func init() { prometheus.MustRegister(AlertsActive) }

// RecordAlertFired records when an alert is fired
func RecordAlertFired(alert *alerts.Alert) {
	AlertsFiredTotal.WithLabelValues(string(alert.Level), alert.Type).Inc()
}

// RecordAlertResolved records when an alert is resolved
func RecordAlertResolved(alert *alerts.Alert) {
	AlertsResolvedTotal.WithLabelValues(alert.Type).Inc()
	// LastSeen is the last bad reading, which can be long before the recovery.
	AlertDurationSeconds.WithLabelValues(alert.Type).Observe(time.Since(alert.StartTime).Seconds())
}

// RecordAlertAcknowledged records when an alert is acknowledged
func RecordAlertAcknowledged() {
	AlertsAcknowledgedTotal.Inc()
}

// RecordAlertSuppressed records a suppressed alert
func RecordAlertSuppressed(reason string) {
	AlertsSuppressedTotal.WithLabelValues(reason).Inc()
	if reason == "rate_limit" {
		AlertsRateLimitedTotal.Inc()
	}
}
