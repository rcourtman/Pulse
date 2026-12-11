package logging

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfiguredFileRotationContinuesWithUndrainedStderr(t *testing.T) {
	// The child isolates stderr, environment, and the file fault hook.
	const child = "PULSE_TEST_UNDRAINED_ROTATION_STDERR"
	if os.Getenv(child) != "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConfiguredFileRotationContinuesWithUndrainedStderr$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("rotation subprocess: %v (context: %v)\n%s", err, ctx.Err(), output)
		}
		t.Logf("%s", output)
		return
	}

	t.Setenv(journalLevelPrefixEnv, "true")
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	// Prepare the buffer before arming the deadline; fixture setup (notably
	// under -race) must not consume the time allowed for the first write.
	fill := bytes.Repeat([]byte{'x'}, 2<<20)
	if err := writer.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	n, err := writer.Write(fill)
	if n <= 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("could not fill stderr before rotation: n=%d, err=%v", n, err)
	}
	if err := writer.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	os.Stderr = writer

	path := filepath.Join(t.TempDir(), "pulse.log")
	if err := os.WriteFile(path, bytes.Repeat([]byte{'a'}, int(bytesPerMB)), 0600); err != nil {
		t.Fatal(err)
	}
	expired := path + ".expired"
	injected := make(chan struct{}, 1)
	removeFn = func(name string) error {
		if name != expired {
			return os.Remove(name)
		}
		injected <- struct{}{}
		return errors.New("fixture retention failure")
	}
	logger := Init(Config{Level: "info", Format: "json", FilePath: path, MaxSizeMB: 1, MaxAgeDays: 1})
	// Create the expired entry after Init, so the failure occurs specifically
	// inside rotation after rename and before reopening the active file.
	if err := os.WriteFile(expired, nil, 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(expired, old, old); err != nil {
		t.Fatal(err)
	}
	logger.Info().Msg("rotate now")
	logger.Info().Msg("later admitted record")

	select {
	case <-injected:
	case <-time.After(3 * time.Second):
		t.Fatal("rotation did not attempt to remove the expired file")
	}
	deadline := time.After(3 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
waitForFile:
	for {
		active, err := os.ReadFile(path)
		if err == nil && bytes.Contains(active, []byte("\"message\":\"later admitted record\"")) {
			if !bytes.Contains(active, []byte("\"message\":\"rotate now\"")) ||
				bytes.Contains(active, []byte("fixture retention failure")) ||
				bytes.Contains(active, []byte("<6>")) {
				t.Fatalf("active file did not preserve both ordinary JSON records: %q", active)
			}
			break waitForFile
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("later admitted record did not reach the active file before stderr was released")
		}
	}
	for _, line := range GetBroadcaster().GetHistory() {
		if strings.Contains(line, "fixture retention failure") {
			t.Fatal("file warning leaked to the ordinary live-log stream")
		}
	}
	t.Log("stderr still full: rotation attempted retention, and both unprefixed records reached the reopened active file")

	type drainResult struct {
		data []byte
		err  error
	}
	drained := make(chan drainResult, 1)
	go func() {
		data, err := io.ReadAll(reader)
		drained <- drainResult{data, err}
	}()
	Shutdown()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	result := <-drained
	if result.err != nil {
		t.Fatal(result.err)
	}
	if !bytes.Contains(result.data, []byte("<4>{\"level\":\"warn\"")) ||
		!bytes.Contains(result.data, []byte("fixture retention failure")) {
		t.Fatal("released stderr did not receive the journal-framed retention warning")
	}
	t.Log("after release: the retention warning reached stderr with journal warning priority")
}
