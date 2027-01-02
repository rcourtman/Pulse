package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/sys/windows/svc"
)

// The host module cannot start with a CA file that is missing, as on a drive
// that is not mounted yet.
func TestWindowsServiceFailureLeavesTheExitCodeToTheServiceManager(t *testing.T) {
	ws := &windowsService{
		cfg: Config{
			PulseURL:          "https://127.0.0.1:1",
			APIToken:          "fixture",
			Interval:          time.Minute,
			AgentID:           "fixture",
			StateDir:          t.TempDir(),
			CACertPath:        filepath.Join(t.TempDir(), "missing.pem"),
			EnableHost:        true,
			DisableAutoUpdate: true,
		},
		logger: zerolog.Nop(),
	}
	changes := make(chan svc.Status, 8)
	if specific, code := ws.Execute(nil, make(chan svc.ChangeRequest), changes); !specific || code == 0 {
		t.Fatalf("exit = %v, %d, want a failure", specific, code)
	}
	close(changes)
	for status := range changes {
		if status.State == svc.Stopped {
			t.Fatal("reported Stopped without the exit code, so Windows does not restart the service")
		}
	}
}
