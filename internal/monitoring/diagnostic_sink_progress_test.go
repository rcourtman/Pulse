package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rs/zerolog/log"
)

// Exercise the configured process logger, not the monitoring package's test
// sink. Use a subprocess to isolate global logging and an OS pipe with a live
// reader descriptor but no draining process, as with a stalled log collector.
func TestPBSReadingsAndAlertsAdvanceWithUndrainedStderr(t *testing.T) {
	const child = "PULSE_TEST_PBS_UNDRAINED_STDERR"
	if os.Getenv(child) != "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPBSReadingsAndAlertsAdvanceWithUndrainedStderr$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("undrained stderr control: %v (context: %v)\n%s", err, ctx.Err(), output)
		}
		t.Logf("%s", output)
		return
	}

	fixture := newPBSHealthTestServer(t)
	instance := config.PBSInstance{Name: "fixture-pbs", Host: fixture.server.URL, MonitorDatastores: true}
	monitor := newPBSHealthAuthorityMonitor([]config.PBSInstance{instance})
	client := newPBSHealthTestClient(t, instance.Host)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	if err := writer.SetWriteDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if n, err := writer.WriteString(strings.Repeat("x", 2<<20)); n <= 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("could not saturate stderr pipe: n=%d, err=%v", n, err)
	}
	if err := writer.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}

	// Install the process logger before constructing the alert manager,
	// whose constructor starts producers.
	original := os.Stderr
	os.Stderr = writer
	log.Logger = logging.Init(logging.Config{Format: "json", Level: "debug", Component: "fixture"})
	os.Stderr = original

	// Include only fixed fixture records for comparison through the real logs
	// panel. Both controls start with exactly the same visible history.
	const seed = `{"level":"info","message":"Fixture log stream ready"}`
	_, _ = logging.GetBroadcaster().Write([]byte(seed))
	projectDiagnostics := func() {
		lines := []string{seed}
		for _, line := range logging.GetBroadcaster().GetHistory() {
			if strings.Contains(line, `"message":"Got PBS datastores"`) {
				// Normalize timestamps while preserving the actual event
				// level, instance, message and count from the logger.
				var fields map[string]any
				if err := json.Unmarshal([]byte(line), &fields); err != nil {
					t.Fatal(err)
				}
				delete(fields, "time")
				payload, err := json.Marshal(fields)
				if err != nil {
					t.Fatal(err)
				}
				lines = append(lines, string(payload))
			}
		}
		payload, err := json.Marshal(lines)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("PBS_DIAGNOSTIC_LINES=%s", payload)
	}

	// All application work must finish while the reader remains undrained.
	// On failure close the pipe before joining the worker, without pretending
	// the unblocked completion met the assertion.
	dataDir := t.TempDir()
	done := make(chan struct{})
	go func() {
		defer close(done)
		manager := alerts.NewManagerWithDataDir(dataDir)
		defer manager.Stop()
		manager.UpdateConfig(alerts.AlertConfig{
			Enabled: true, ActivationState: alerts.ActivationActive,
			TimeThresholds: map[string]int{"pbs": 0},
			PBSDefaults: alerts.ThresholdConfig{
				Memory: &alerts.HysteresisThreshold{Trigger: 40, Clear: 30},
			},
		})
		monitor.alertManager = manager
		monitor.pollPBSInstance(t.Context(), instance.Name, client)
		readings := monitor.state.GetSnapshot().PBSInstances
		if len(readings) != 1 {
			t.Errorf("held sink prevented PBS publication, got %d rows", len(readings))
			return
		}
		projected := readings[0]
		firing := manager.GetActiveAlerts()
		if projected.Status != "online" || projected.NodeMetricsUnavailable || projected.Memory != 50 ||
			len(firing) != 1 || firing[0].Type != "memory" {
			t.Errorf("held sink prevented firing observation: status=%q memory=%v active=%d",
				projected.Status, projected.Memory, len(firing))
			return
		}

		fixture.setMode(pbsHealthTestLowMemory)
		monitor.pollPBSInstance(t.Context(), instance.Name, client)
		readings = monitor.state.GetSnapshot().PBSInstances
		if len(readings) != 1 {
			t.Errorf("held sink prevented recovery publication, got %d rows", len(readings))
			return
		}
		projected = readings[0]
		resolved := manager.GetResolvedAlert(firing[0].ID)
		if projected.NodeMetricsUnavailable || projected.Memory != 100.0/1024*100 ||
			len(manager.GetActiveAlerts()) != 0 || resolved == nil ||
			!resolved.LastSeen.After(firing[0].LastSeen) {
			t.Errorf("held sink prevented fresh recovery observation: memory=%v resolved=%v",
				projected.Memory, resolved != nil)
		}
	}()
	select {
	case <-done:
		projectDiagnostics()
		if !t.Failed() {
			t.Log("while stderr stayed full: PBS memory advanced 50% -> 9.765625%, firing alert resolved")
		}
	case <-time.After(3 * time.Second):
		projectDiagnostics()
		_ = reader.Close()
		<-done
		t.Error("PBS polling or alert evaluation did not finish before the log pipe was released")
	}
	_ = writer.Close()
	logging.Shutdown()
}
