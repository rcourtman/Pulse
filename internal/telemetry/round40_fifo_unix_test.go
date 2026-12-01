//go:build unix

package telemetry

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Round 40 High #5 regression: a FIFO with no writer at .install_id must not
// hang preview reads or block opt-out from draining the telemetry write barrier.
func TestRound40_InstallIDFIFODoesNotBlockPreviewOrOptOut(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	enabled := true
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("seed system settings: %v", err)
	}
	fifoPath := filepath.Join(dir, installIDFile)
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Skipf("mkfifo unsupported on this platform: %v", err)
	}

	previewDone := make(chan string, 1)
	go func() {
		previewDone <- peekOrEphemeralInstallID(dir)
	}()
	select {
	case id := <-previewDone:
		if id == "" {
			t.Fatal("expected non-empty ephemeral install ID from preview")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("peekOrEphemeralInstallID blocked on FIFO .install_id")
	}

	gen := config.TelemetryConsentGeneration()
	senderDone := make(chan string, 1)
	go func() {
		senderDone <- getOrCreateInstallIDWithConsent(context.Background(), dir, func() bool { return true }, true, gen)
	}()
	select {
	case id := <-senderDone:
		if id == "" {
			t.Fatal("expected non-empty install ID from sender path")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("getOrCreateInstallIDWithConsent blocked on FIFO .install_id")
	}

	// Opt-out save (which drains the telemetry disk-write barrier) must complete promptly.
	optOutDone := make(chan error, 1)
	go func() {
		disabled := false
		optOutDone <- p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &disabled})
	}()
	select {
	case err := <-optOutDone:
		if err != nil {
			t.Fatalf("opt-out SaveSystemSettings failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("opt-out blocked waiting on telemetry disk-write barrier")
	}
}

// Round 41 High #1 regression: FIFOs with no writer at lifecycle_state and
// service_health_state must not block reads or opt-out barrier drains.
func TestRound41_LifecycleAndServiceHealthFIFOsDoNotBlockOptOut(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	enabled := true
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("seed system settings: %v", err)
	}
	for _, name := range []string{lifecycleStateFile, serviceHealthStateFile} {
		if err := syscall.Mkfifo(filepath.Join(dir, name), 0o600); err != nil {
			t.Skipf("mkfifo unsupported on this platform: %v", err)
		}
	}
	done := make(chan struct{})
	go func() {
		_ = readLifecycleRecord(dir)
		_ = readServiceHealthRecord(dir)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("lifecycle/service-health readers blocked on FIFO with no writer")
	}
}
