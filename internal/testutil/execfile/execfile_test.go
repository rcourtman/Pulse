//go:build linux

package execfile

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// Parallel tests in one process keep forking while another writes a script and
// runs it straight away.
func TestWrittenScriptRunsWhileOthersFork(t *testing.T) {
	trueTool, err := exec.LookPath("true")
	if err != nil {
		t.Skip("needs the true command")
	}
	dir := t.TempDir()
	stop := make(chan struct{})
	var forking sync.WaitGroup
	for range 4 {
		forking.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					_ = exec.Command(trueTool).Run()
				}
			}
		})
	}
	defer forking.Wait()
	defer close(stop)
	// A body that takes a while to write makes the unprotected window wide.
	body := append([]byte("#!/bin/sh\nexit 0\n"), make([]byte, 2<<20)...)
	for i := range 25 {
		path := filepath.Join(dir, "script")
		if err := Write(path, body, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := exec.Command(path).Run(); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}
