//go:build !windows

package hostagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func TestCollectLocal_LogsStructuredContextAndIdentityOnlyDiskOnDeviceCollectionFailure(t *testing.T) {
	stubLinuxSysfs(t,
		[]string{"sda"},
		map[string]string{
			"/sys/block/sda/size":         "200\n",
			"/sys/block/sda/device/model": "Troubled Disk\n",
		},
	)

	origRun := smartRunCommandOutput
	origLook := execLookPath
	t.Cleanup(func() {
		smartRunCommandOutput = origRun
		execLookPath = origLook
	})

	execLookPath = func(string) (string, error) { return "smartctl", nil }
	smartRunCommandOutput = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "smartctl" {
			return nil, errors.New("read failed")
		}
		return nil, errors.New("unexpected command: " + name)
	}

	logOutput := captureSmartctlLogs(t)
	results, err := CollectSMARTLocal(context.Background(), nil)
	if err != nil {
		t.Fatalf("CollectSMARTLocal returned unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected failed physical disk to remain visible as identity-only, got %#v", results)
	}
	disk := results[0]
	if disk.Device != "sda" || disk.Model != "Troubled Disk" || disk.SizeBytes != 102400 {
		t.Fatalf("unexpected identity-only disk: %#v", disk)
	}
	if disk.Health != "UNKNOWN" || disk.Temperature != 0 || disk.Attributes != nil {
		t.Fatalf("identity-only disk must not fabricate SMART data: %#v", disk)
	}

	for _, expected := range []string{
		`"component":"smartctl_collector"`,
		`"action":"collect_device_smart_failed"`,
		`"device":"/dev/sda"`,
		`"action":"identity_only_disk"`,
		`"action":"collect_local_complete"`,
	} {
		if !strings.Contains(logOutput.String(), expected) {
			t.Fatalf("expected log output to include %s, got %q", expected, logOutput.String())
		}
	}
}

func TestListBlockDevicesLinux_LogsStructuredContextForExcludedDevice(t *testing.T) {
	origRun := smartRunCommandOutput
	origReadDir := readDir
	t.Cleanup(func() {
		smartRunCommandOutput = origRun
		readDir = origReadDir
	})

	readDir = func(string) ([]os.DirEntry, error) { return nil, errors.New("sysfs unavailable") }
	smartRunCommandOutput = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		data := lsblkJSON{Blockdevices: []lsblkDevice{
			{Name: "sda", Type: "disk", Tran: "sata", Subsystems: "block:scsi:pci"},
		}}
		out, _ := json.Marshal(data)
		return out, nil
	}

	logOutput := captureSmartctlLogs(t)
	devices, err := listBlockDevicesLinux(context.Background(), []string{"sda"})
	if err != nil {
		t.Fatalf("listBlockDevicesLinux returned error: %v", err)
	}
	if len(devices) != 0 {
		t.Fatalf("expected excluded device to be filtered, got %#v", devices)
	}

	for _, expected := range []string{
		`"component":"smartctl_collector"`,
		`"action":"skip_excluded_device"`,
		`"device":"/dev/sda"`,
	} {
		if !strings.Contains(logOutput.String(), expected) {
			t.Fatalf("expected log output to include %s, got %q", expected, logOutput.String())
		}
	}
}

func TestCollectDeviceSMART_LogsStructuredContextWhenDeviceInStandby(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}

	origRun := smartRunCommandOutput
	origLook := execLookPath
	t.Cleanup(func() {
		smartRunCommandOutput = origRun
		execLookPath = origLook
	})

	// Same host-sysfs leak as TestCollectDeviceSMARTStandby: the -n standby
	// guard, and therefore the standby meaning of exit status 3, depends on
	// the probed disk not being a confirmed SSD. Pin it to rotational instead
	// of reading the runner's own /sys/block/sda/queue/rotational.
	stubLinuxSysfs(t, []string{"sda"}, map[string]string{
		"/sys/block/sda/queue/rotational": "1\n",
	})

	execLookPath = func(string) (string, error) { return "smartctl", nil }
	smartRunCommandOutput = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, "sh", "-c", "exit 3").Output()
	}

	logOutput := captureSmartctlLogs(t)
	result, err := collectSMARTTarget(context.Background(), smartctlTarget{Path: "/dev/sda"})
	if err != nil {
		t.Fatalf("collectDeviceSMART returned unexpected error: %v", err)
	}
	if result == nil || !result.Standby {
		t.Fatalf("expected standby result, got %#v", result)
	}

	for _, expected := range []string{
		`"component":"smartctl_collector"`,
		`"action":"device_in_standby"`,
		`"device":"sda"`,
	} {
		if !strings.Contains(logOutput.String(), expected) {
			t.Fatalf("expected log output to include %s, got %q", expected, logOutput.String())
		}
	}
}

func captureSmartctlLogs(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	origLogger := log.Logger
	log.Logger = zerolog.New(&buf).Level(zerolog.DebugLevel).With().Timestamp().Logger()
	t.Cleanup(func() {
		log.Logger = origLogger
	})

	return &buf
}
