package pulsecli

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/bootstrap"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func TestShowBootstrapTokenUsesBootstrapExitOnMissingToken(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)

	exitCode := 0
	exitFn := func(code int) { exitCode = code }
	bootstrap := &BootstrapDeps{Exit: exitFn}

	output := captureOutput(t, func() {
		ShowBootstrapToken(bootstrap)
	})

	if exitCode != 1 {
		t.Fatalf("exit code = %d, want 1", exitCode)
	}
	if !strings.Contains(output, "NO BOOTSTRAP TOKEN FOUND") {
		t.Fatalf("output = %q", output)
	}
}

func TestShowBootstrapTokenPrintsToken(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	if _, err := bootstrap.Persist(dir, "test-token", time.Now().UTC()); err != nil {
		t.Fatalf("Persist: %v", err)
	}

	output := captureOutput(t, func() {
		ShowBootstrapToken(&BootstrapDeps{})
	})

	if !strings.Contains(output, "test-token") {
		t.Fatalf("output = %q", output)
	}
	if strings.Contains(output, `"level":"debug"`) || strings.Contains(output, "looking for encryption key") {
		t.Fatalf("expected clean CLI output without debug log lines, got: %q", output)
	}
}

func TestShowBootstrapTokenKeepsInternalLogsOutOfTheWay(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	if _, err := bootstrap.Persist(dir, "test-token", time.Now().UTC()); err != nil {
		t.Fatalf("Persist: %v", err)
	}

	var logs bytes.Buffer
	oldLogger, oldLevel := log.Logger, zerolog.GlobalLevel()
	log.Logger = zerolog.New(&logs)
	zerolog.SetGlobalLevel(zerolog.TraceLevel)
	defer func() {
		log.Logger = oldLogger
		zerolog.SetGlobalLevel(oldLevel)
	}()

	captureOutput(t, func() { ShowBootstrapToken(&BootstrapDeps{}) })

	if logs.Len() != 0 {
		t.Fatalf("logs printed around the token: %s", logs.String())
	}
	if zerolog.GlobalLevel() != zerolog.TraceLevel {
		t.Fatalf("global log level not restored: %s", zerolog.GlobalLevel())
	}
}

func captureOutput(t *testing.T, fn func()) string {
	t.Helper()

	oldStdout := os.Stdout
	oldStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	os.Stderr = w
	defer func() {
		os.Stdout = oldStdout
		os.Stderr = oldStderr
	}()

	fn()

	_ = w.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	return buf.String()
}
