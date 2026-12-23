//go:build unix

package config

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Medium #3 / Round 40 Low #1 regression: readLimitedRegularFileFS must reject
// a FIFO with no writer immediately without blocking indefinitely (in a Unix
// build-tagged file so Windows builds compile cleanly).
func TestRound39_ReadLimitedRegularFileRejectsFIFOWithNoWriter(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "system.json")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Skipf("mkfifo unsupported on this platform: %v", err)
	}
	p := NewConfigPersistence(dir)
	done := make(chan error, 1)
	go func() {
		_, err := p.LoadSystemSettingsForConsent()
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected LoadSystemSettingsForConsent to reject FIFO system.json")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("LoadSystemSettingsForConsent blocked on FIFO with no writer")
	}
}

// Round 41 High #1 regression: a FIFO with no writer at reporting_activity.json
// must not block reportingActivitySnapshot (which holds the telemetry disk-write
// barrier) or prevent an opt-out SaveSystemSettings from draining that barrier.
func TestRound41_ReportingActivityFIFODoesNotBlockSnapshotOrOptOut(t *testing.T) {
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	enabled := true
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("seed system settings: %v", err)
	}
	fifoPath := filepath.Join(dir, reportingActivityFile)
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Skipf("mkfifo unsupported on this platform: %v", err)
	}

	gen := TelemetryConsentGeneration()
	snapDone := make(chan error, 1)
	go func() {
		_, err := p.reportingActivitySnapshot(time.Now().UTC(), false, true, gen)
		snapDone <- err
	}()
	select {
	case err := <-snapDone:
		if err == nil {
			t.Fatal("expected reportingActivitySnapshot to reject FIFO reporting_activity.json")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reportingActivitySnapshot blocked on FIFO reporting_activity.json")
	}

	optOutDone := make(chan error, 1)
	go func() {
		disabled := false
		optOutDone <- p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &disabled})
	}()
	select {
	case err := <-optOutDone:
		if err != nil {
			t.Fatalf("opt-out SaveSystemSettings failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("opt-out blocked draining telemetry disk-write barrier after FIFO reporting_activity read")
	}
}

// Round 42 High #1 regression: external-agent, workflow-prompt, browser map
// activity, and workload-history activity recorders must never block on read
// FIFOs or pre-existing predictable .tmp FIFOs while holding the root activity
// barrier, and opt-out barrier drain must complete promptly.
func TestRound42_AllActivityRecordersResistReadAndTmpFIFOsAndAllowOptOut(t *testing.T) {
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	enabled := true
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("seed system settings: %v", err)
	}

	fifos := []string{
		p.externalAgentActivityFile,
		p.workflowPromptActivityFile,
		p.infrastructureMapActivityTallyPath(),
		p.infrastructureMapActivityTallyPath() + ".tmp",
		summaryActivityTally.path(p),
		summaryActivityTally.path(p) + ".tmp",
		p.workloadHistoryActivityTallyPath(),
		p.workloadHistoryActivityTallyPath() + ".tmp",
	}
	for _, fp := range fifos {
		if err := syscall.Mkfifo(fp, 0o600); err != nil {
			t.Skipf("mkfifo unsupported on this platform: %v", err)
		}
	}

	gen := TelemetryConsentGeneration()
	now := time.Now().UTC()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = p.RecordExternalAgentActivityWithRootConsent(p, ExternalAgentActivityRecord{
			Timestamp: now,
			Surface:   ExternalAgentActivitySurfacePulseMCP,
			Activity:  ExternalAgentActivityFleetContext,
		}, gen)
		_, _ = p.RecordWorkflowPromptActivityWithRootConsent(p, WorkflowPromptActivityRecord{
			Timestamp:  now,
			Surface:    WorkflowPromptActivitySurfacePulseMCP,
			PromptName: "investigate",
		}, gen)
		_, _ = p.RecordInfrastructureMapActivityWithRootConsent(p, InfrastructureMapActivityOpen, now, gen)
		_, _ = p.RecordSummaryActivityWithRootConsent(p, SummaryActivityOpen, now, gen)
		_, _ = p.RecordWorkloadHistoryActivityWithRootConsent(p, WorkloadHistoryActivityPreview, now, gen)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("activity recorders blocked on read or .tmp FIFO with no writer")
	}

	optOutDone := make(chan error, 1)
	go func() {
		disabled := false
		optOutDone <- p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &disabled})
	}()
	select {
	case err := <-optOutDone:
		if err != nil {
			t.Fatalf("opt-out SaveSystemSettings failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("opt-out blocked draining root activity barrier after FIFO recorders")
	}
}

// Round 43 High #6 regression: FIFO files at truenas.enc or api_tokens.json
// must fail promptly instead of stalling c.mu or config.Mu indefinitely.
func TestRound43_TrueNASAndAPITokenFIFOsDoNotBlockLockedReaders(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	for _, fp := range []string{p.trueNASFile, p.apiTokensFile} {
		if err := syscall.Mkfifo(fp, 0o600); err != nil {
			t.Skipf("mkfifo unsupported: %v", err)
		}
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := p.LoadTrueNASConfigReadOnly(); err == nil {
			t.Errorf("expected error reading FIFO truenas.enc")
		}
		_ = p.WithAPITokenWriteLock(func() error {
			if _, err := p.LoadAPITokensAlreadyLocked(); err == nil {
				t.Errorf("expected error reading FIFO api_tokens.json")
			}
			return nil
		})
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("LoadTrueNASConfigReadOnly or LoadAPITokensAlreadyLocked blocked on FIFO")
	}
}

// Round 44 High #7 regression: FIFO files at webhooks.enc, legacy webhooks.json,
// or ai_findings.json must fail promptly without stalling c.mu.RLock().
func TestRound44_WebhookLegacyWebhookAndAIFindingsFIFOsDoNotBlockLockedReaders(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	legacyWebhooks := filepath.Join(dir, "webhooks.json")
	for _, fp := range []string{p.webhookFile, legacyWebhooks, p.aiFindingsFile} {
		if err := syscall.Mkfifo(fp, 0o600); err != nil {
			t.Skipf("mkfifo unsupported: %v", err)
		}
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := p.LoadWebhooksReadOnly(); err == nil {
			t.Errorf("expected error reading FIFO webhooks.enc")
		}
		_ = os.Remove(p.webhookFile)
		// Now webhooks.enc is absent, so legacy webhooks.json FIFO is probed.
		_, _ = p.LoadWebhooksReadOnly()
		if _, err := p.LoadAIFindingsReadOnly(); err == nil {
			t.Errorf("expected error reading FIFO ai_findings.json")
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("LoadWebhooksReadOnly or LoadAIFindingsReadOnly blocked on FIFO")
	}
}
