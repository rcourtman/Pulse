package hostagent

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// smartctlNoDataJSON is a syntactically valid smartctl JSON envelope with no
// usable SMART payload, as produced when a probe addresses a device with the
// wrong -d type.
const smartctlNoDataJSON = `{
	"device": {"name": "/dev/sda", "type": "sat", "protocol": "ATA"}
}`

const smartctlUntypedHealthOnlyJSON = `{
	"device": {"name": "/dev/sda", "type": "scsi", "protocol": "SCSI"},
	"model_name": "WDC_WD80EFPX-68C4ZN0",
	"serial_number": "WD-SAT-TEMP-1",
	"smart_status": {"passed": true}
}`

const smartctlSATTemperatureAttributeJSON = `{
	"device": {"name": "/dev/sda", "type": "sat", "protocol": "ATA"},
	"model_name": "WDC_WD80EFPX-68C4ZN0",
	"serial_number": "WD-SAT-TEMP-1",
	"smart_status": {"passed": true},
	"ata_smart_attributes": {
		"table": [
			{"id": 194, "name": "Temperature_Celsius", "raw": {"value": 0, "string": "32"}}
		]
	}
}`

type fakeDirEntry struct {
	name string
}

func (e fakeDirEntry) Name() string               { return e.name }
func (e fakeDirEntry) IsDir() bool                { return false }
func (e fakeDirEntry) Type() fs.FileMode          { return 0 }
func (e fakeDirEntry) Info() (fs.FileInfo, error) { return nil, nil }

func stubLinuxSysfs(t *testing.T, entries []string, files map[string]string) {
	t.Helper()

	origGOOS := runtimeGOOS
	origReadDir := readDir
	origReadFile := smartctlReadFile
	origEvalSymlinks := smartctlEvalSymlinks
	origNow := timeNow
	t.Cleanup(func() {
		runtimeGOOS = origGOOS
		readDir = origReadDir
		smartctlReadFile = origReadFile
		smartctlEvalSymlinks = origEvalSymlinks
		timeNow = origNow
	})

	// Tests and the code may join paths with the running system's separator.
	byPath := make(map[string]string, len(files))
	for path, content := range files {
		byPath[filepath.ToSlash(path)] = content
	}

	runtimeGOOS = "linux"
	timeNow = func() time.Time { return time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC) }
	readDir = func(string) ([]os.DirEntry, error) {
		dirEntries := make([]os.DirEntry, 0, len(entries))
		for _, name := range entries {
			dirEntries = append(dirEntries, fakeDirEntry{name: name})
		}
		return dirEntries, nil
	}
	smartctlReadFile = func(path string) ([]byte, error) {
		if content, ok := byPath[filepath.ToSlash(path)]; ok {
			return []byte(content), nil
		}
		return nil, fs.ErrNotExist
	}
	smartctlEvalSymlinks = func(string) (string, error) { return "", fs.ErrNotExist }
}

// stubSmartctl replaces package hooks, so its callers must run serially.
func stubSmartctl(t *testing.T, respond func(args []string) ([]byte, error)) {
	t.Helper()
	origRun, origLook := smartRunCommandOutput, execLookPath
	t.Cleanup(func() {
		smartRunCommandOutput = origRun
		execLookPath = origLook
	})
	execLookPath = func(string) (string, error) { return "smartctl", nil }
	smartRunCommandOutput = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		return respond(args)
	}
}

func assertExplicitSATRetry(t *testing.T) {
	t.Helper()
	stubLinuxSysfs(t, []string{"sda"}, nil)

	var attempts [][]string
	stubSmartctl(t, func(args []string) ([]byte, error) {
		attempts = append(attempts, append([]string(nil), args...))
		if len(args) >= 2 && args[0] == "-d" && args[1] == "sat" {
			return []byte(smartctlSATTemperatureAttributeJSON), nil
		}
		if len(args) > 0 && args[0] == "-d" {
			return []byte(smartctlNoDataJSON), nil
		}
		return []byte(smartctlUntypedHealthOnlyJSON), nil
	})

	result, err := collectSMARTTarget(context.Background(), smartctlTarget{Path: "/dev/sda"})
	if err != nil {
		t.Fatalf("collectSMARTTarget error: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("expected untyped attempt then explicit SAT retry, got %v", attempts)
	}
	if attempts[0][0] == "-d" {
		t.Fatalf("first attempt should use smartctl auto-detection, got %v", attempts[0])
	}
	if len(attempts[1]) < 2 || attempts[1][0] != "-d" || attempts[1][1] != "sat" {
		t.Fatalf("second attempt should force -d sat, got %v", attempts[1])
	}
	if result == nil || result.Temperature != 32 || result.Type != "sata" {
		t.Fatalf("expected SAT temperature result, got %#v", result)
	}
}
