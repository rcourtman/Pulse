package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestInvalidStartupLoggingConfigDoesNotWaitForStderr(t *testing.T) {
	const child = "PULSE_TEST_INVALID_STARTUP_LOGGING"
	mode := os.Getenv(child)
	if mode == "" {
		for _, mode := range []string{"format", "level"} {
			t.Run(mode, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInvalidStartupLoggingConfigDoesNotWaitForStderr$", "-test.v")
				cmd.Env = append(os.Environ(), child+"="+mode)
				output, err := cmd.CombinedOutput()
				t.Logf("%s", output)
				if err != nil {
					t.Fatalf("startup subprocess: %v (context: %v)", err, ctx.Err())
				}
			})
		}
		return
	}

	t.Setenv(journalLevelPrefixEnv, "true")
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	fill := bytes.Repeat([]byte{'x'}, 2<<20)
	if err := writer.SetWriteDeadline(time.Now().Add(250 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if n, err := writer.Write(fill); n <= 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("could not fill stderr: n=%d, err=%v", n, err)
	}
	if err := writer.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	os.Stderr = writer

	// Start with a configured logger, matching server bootstrap, then
	// supply the loaded configuration and an independent rolling file.
	Init(Config{Format: "json", Level: "info"})
	path := filepath.Join(t.TempDir(), "pulse.log")
	cfg := Config{Format: "json", Level: "debug", FilePath: path}
	wantLevel := zerolog.DebugLevel
	var wantWarning string
	switch mode {
	case "format":
		cfg.Format = "fixture-format"
		wantWarning = `logging: invalid format "fixture-format"; using "json"`
	case "level":
		cfg.Level = "fixture-level"
		wantLevel = zerolog.InfoLevel
		wantWarning = `logging: invalid level "fixture-level"; using "info"`
	default:
		t.Fatalf("unknown test mode %q", mode)
	}

	const after = "startup continued with stderr held"
	initialized := make(chan struct{})
	go func() {
		logger := Init(cfg)
		logger.Info().Msg(after)
		close(initialized)
	}()
	select {
	case <-initialized:
	case <-time.After(2 * time.Second):
		t.Fatal("logging initialization did not finish before stderr was released")
	}
	if got := zerolog.GlobalLevel(); got != wantLevel {
		t.Fatalf("effective level = %v, want %v", got, wantLevel)
	}
	fileDeadline := time.After(2 * time.Second)
	for {
		body, err := os.ReadFile(path)
		if err == nil && bytes.Contains(body, []byte(after)) {
			var record struct{ Message string }
			if err := json.Unmarshal(body, &record); err != nil || record.Message != after {
				t.Fatalf("rolling file must contain only the ordinary unprefixed record: %q (%v)", body, err)
			}
			break
		}
		select {
		case <-fileDeadline:
			t.Fatal("rolling file did not receive startup record")
		case <-time.After(10 * time.Millisecond):
		}
	}
	for _, line := range GetBroadcaster().GetHistory() {
		if bytes.Contains([]byte(line), []byte("fixture-"+mode)) {
			t.Fatal("stderr-only config warning reached the live log history")
		}
	}
	t.Logf("stderr still full: invalid %s fell back, initialization returned, and rolling file received the ordinary record", mode)

	type readback struct {
		data []byte
		err  error
	}
	drained := make(chan readback, 1)
	go func() {
		data, err := io.ReadAll(reader)
		drained <- readback{data, err}
	}()
	Shutdown()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	result := <-drained
	if result.err != nil {
		t.Fatal(result.err)
	}
	found := false
	for line := range bytes.SplitSeq(bytes.TrimLeft(result.data, "x"), []byte{'\n'}) {
		if !bytes.HasPrefix(line, []byte("<4>")) {
			continue
		}
		var warning struct{ Message string }
		if err := json.Unmarshal(line[len("<4>"):], &warning); err == nil && warning.Message == wantWarning {
			found = true
		}
	}
	if !found || !bytes.Contains(result.data, []byte(after)) {
		t.Fatal("released stderr did not deliver the framed configuration warning and ordinary record")
	}
	t.Logf("stderr released: invalid %s warning delivered with journal priority 4", mode)
}
