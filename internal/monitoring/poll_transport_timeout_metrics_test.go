package monitoring

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	monitorerrors "github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
)

func TestPollTransportTimeoutsOnPrometheusScrape(t *testing.T) {
	// Produce a real socket-level deadline without a listener, DNS, or any
	// elapsed-time assumption. No request context timed out.
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	if err := conn.SetReadDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	var buf [1]byte
	_, readErr := conn.Read(buf[:])
	var networkErr net.Error
	if !errors.As(readErr, &networkErr) || !networkErr.Timeout() || errors.Is(readErr, context.DeadlineExceeded) {
		t.Fatalf("expected a network deadline distinct from a context deadline, got %v", readErr)
	}

	registry := prometheus.NewPedanticRegistry()
	metrics := newPollMetrics(registry)
	now := time.Now()
	for _, err := range []error{
		readErr,
		&net.DNSError{Err: "fixture DNS timeout", IsTimeout: true},
		&net.DNSError{Err: "fixture name not found", IsNotFound: true},
		errors.Join(context.Canceled, readErr), // Caller cancellation still wins.
	} {
		metrics.RecordResult(PollResult{
			InstanceType: "pbs", InstanceName: "archive",
			Error:     monitorerrors.WrapConnectionError("get_pbs_version", "archive", err),
			StartTime: now, EndTime: now,
		})
		metrics.RecordNodeResult(NodePollResult{
			InstanceType: "pve", InstanceName: "estate", NodeName: "node",
			Error:     monitorerrors.WrapAPIError("node_status", "estate", err, 0),
			StartTime: now, EndTime: now,
		})
	}

	response := httptest.NewRecorder()
	promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("scrape returned %d: %s", response.Code, response.Body)
	}
	var samples []string
	for line := range strings.SplitSeq(response.Body.String(), "\n") {
		if strings.HasPrefix(line, "pulse_monitor_poll_errors_total{") ||
			strings.HasPrefix(line, "pulse_monitor_node_poll_errors_total{") {
			samples = append(samples, line)
		}
	}
	want := []string{
		`pulse_monitor_node_poll_errors_total{error_type="api",instance="estate",instance_type="pve",node="node"} 1`,
		`pulse_monitor_node_poll_errors_total{error_type="canceled",instance="estate",instance_type="pve",node="node"} 1`,
		`pulse_monitor_node_poll_errors_total{error_type="timeout",instance="estate",instance_type="pve",node="node"} 2`,
		`pulse_monitor_poll_errors_total{error_type="canceled",instance="archive",instance_type="pbs"} 1`,
		`pulse_monitor_poll_errors_total{error_type="connection",instance="archive",instance_type="pbs"} 1`,
		`pulse_monitor_poll_errors_total{error_type="timeout",instance="archive",instance_type="pbs"} 2`,
	}
	if got, expected := strings.Join(samples, "\n"), strings.Join(want, "\n"); got != expected {
		t.Fatalf("poll failure samples:\n%s\nwant:\n%s", got, expected)
	}
	t.Logf("Prometheus samples:\n%s", strings.Join(samples, "\n"))
}
