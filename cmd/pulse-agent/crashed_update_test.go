//go:build !windows

package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

// main has to look for a crashed update before it does anything that can fail,
// or a version that never gets further can never be undone.
func TestMainPutsBackACrashedUpdate(t *testing.T) {
	if os.Getenv("PULSE_TEST_CRASHED_UPDATE_CHILD") == "1" {
		os.Args = []string{os.Args[0], "--url", "not a url"}
		main()
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	agent := filepath.Join(dir, "pulse-agent")
	record := fmt.Sprintf(`{"previousVersion":"1","version":"2","sha256":"%x","starts":5}`, sha256.Sum256(body))
	for path, data := range map[string][]byte{
		agent:             body,
		agent + ".backup": []byte("#!/bin/sh\necho previous version runs\n"),
		filepath.Join(dir, ".pulse-update-trial.json"): []byte(record),
	} {
		if err := execfile.Write(path, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	child := exec.Command(agent, "-test.run=^TestMainPutsBackACrashedUpdate$")
	child.Env = append(os.Environ(), "PULSE_TEST_CRASHED_UPDATE_CHILD=1")
	if output, err := child.CombinedOutput(); err != nil || !strings.Contains(string(output), "previous version runs") {
		t.Fatalf("restart after too many failed starts = %v\n%s", err, output)
	}
}
