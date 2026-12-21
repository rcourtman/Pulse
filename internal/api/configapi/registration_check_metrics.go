package configapi

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

type registrationCheckPromMetrics struct {
	inflight  *prometheus.GaugeVec
	responses *prometheus.CounterVec
}

var registrationCheckMetrics = func() registrationCheckPromMetrics {
	metrics := registrationCheckPromMetrics{
		inflight: promauto.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pulse_monitor_proxmox_registration_check_inflight",
			Help: "Authenticated Proxmox registration checks in canonical handling, including those waiting for the registration lock.",
		}, []string{"instance_type"}),
		responses: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "pulse_monitor_proxmox_registration_check_responses_total",
			Help: "Proxmox registration check responses written without an encoding or write error, regardless of the registration result.",
		}, []string{"instance_type"}),
	}
	// Publish measured zeroes even on installations that have not seen a check.
	// Only the two validated canonical types can reach the instrumentation.
	for _, kind := range []string{"pve", "pbs"} {
		metrics.inflight.WithLabelValues(kind)
		metrics.responses.WithLabelValues(kind)
	}
	return metrics
}()
