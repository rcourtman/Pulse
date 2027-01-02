package hostagent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

// The -n standby guard exists to avoid spinning up sleeping rotational disks.
// SSDs have nothing to spin up, and some SATA SSDs answer CHECK POWER MODE
// with a bogus standby state that permanently hides their SMART data (#1516),
// so confirmed non-rotational devices must be probed without the guard.
func TestSmartctlArgsStandbyGuard(t *testing.T) {
	origGOOS := runtimeGOOS
	origReadFile := smartctlReadFile
	t.Cleanup(func() {
		runtimeGOOS = origGOOS
		smartctlReadFile = origReadFile
	})

	rotationalByDevice := map[string]string{}
	smartctlReadFile = func(path string) ([]byte, error) {
		for device, value := range rotationalByDevice {
			if path == fmt.Sprintf("/sys/block/%s/queue/rotational", device) {
				return []byte(value + "\n"), nil
			}
		}
		return nil, fs.ErrNotExist
	}

	hasStandbyGuard := func(args []string) bool {
		for i, arg := range args {
			if arg == "-n" && i+1 < len(args) && strings.HasPrefix(args[i+1], "standby,") {
				return true
			}
		}
		return false
	}

	tests := []struct {
		name       string
		goos       string
		device     string
		deviceType string
		rotational map[string]string
		wantGuard  bool
	}{
		{
			name:       "linux ssd drops guard",
			goos:       "linux",
			device:     "/dev/sda",
			deviceType: "sat",
			rotational: map[string]string{"sda": "0"},
			wantGuard:  false,
		},
		{
			name:       "linux hdd keeps guard",
			goos:       "linux",
			device:     "/dev/sdb",
			deviceType: "sat",
			rotational: map[string]string{"sdb": "1"},
			wantGuard:  true,
		},
		{
			name:       "unreadable sysfs keeps guard",
			goos:       "linux",
			device:     "/dev/sdc",
			deviceType: "",
			rotational: map[string]string{},
			wantGuard:  true,
		},
		{
			name:       "multiplexed member keeps guard even when array is non-rotational",
			goos:       "linux",
			device:     "/dev/sda",
			deviceType: "megaraid,7",
			rotational: map[string]string{"sda": "0"},
			wantGuard:  true,
		},
		{
			name:       "non-linux keeps guard",
			goos:       "freebsd",
			device:     "/dev/ada0",
			deviceType: "sat",
			rotational: map[string]string{"ada0": "0"},
			wantGuard:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runtimeGOOS = tc.goos
			rotationalByDevice = tc.rotational

			args := smartctlArgs(tc.device, tc.deviceType)
			if got := hasStandbyGuard(args); got != tc.wantGuard {
				t.Fatalf("smartctlArgs(%q, %q) standby guard = %v, want %v (args %v)",
					tc.device, tc.deviceType, got, tc.wantGuard, args)
			}
			// The probe flags and device must survive in both shapes.
			joined := strings.Join(args, " ")
			for _, required := range []string{"-i", "-A", "-H", "--json=o", tc.device} {
				if !strings.Contains(joined, required) {
					t.Fatalf("smartctlArgs(%q, %q) missing %q in %v", tc.device, tc.deviceType, required, args)
				}
			}
		})
	}
}

func TestLinuxNonRotationalBlockDeviceUsesLinuxSysfsPath(t *testing.T) {
	origGOOS := runtimeGOOS
	origReadFile := smartctlReadFile
	t.Cleanup(func() {
		runtimeGOOS = origGOOS
		smartctlReadFile = origReadFile
	})

	runtimeGOOS = "linux"
	smartctlReadFile = func(got string) ([]byte, error) {
		const want = "/sys/block/sda/queue/rotational"
		if got != want {
			t.Fatalf("sysfs path = %q, want %q", got, want)
		}
		return []byte("0\n"), nil
	}

	if !linuxNonRotationalBlockDevice("/dev/sda") {
		t.Fatal("expected Linux /dev/sda to resolve as a confirmed non-rotational device")
	}
}

func TestIssue1653OldSmartctlRetriesWithoutJSON(t *testing.T) {
	originalRun := smartRunCommandOutput
	originalLookPath := execLookPath
	t.Cleanup(func() {
		smartRunCommandOutput = originalRun
		execLookPath = originalLookPath
	})

	execLookPath = func(string) (string, error) { return "/usr/sbin/smartctl", nil }
	var calls [][]string
	smartRunCommandOutput = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls = append(calls, slices.Clone(args))
		if slices.Contains(args, "--json=o") {
			return nil, errors.New("smartctl: unrecognized option '--json=o'")
		}
		return []byte(strings.Join([]string{
			"Device Model: Synology SATA Disk",
			"Serial Number: DSM1653",
			"SMART overall-health self-assessment test result: PASSED",
			"194 Temperature_Celsius 0x0022 100 100 000 Old_age Always - 31",
		}, "\n")), nil
	}

	result, err := collectSMARTTarget(context.Background(), smartctlTarget{Path: "/dev/sata1"})
	if err != nil {
		t.Fatalf("collectSMARTTarget() error = %v", err)
	}
	if result.Serial != "DSM1653" || result.Temperature != 31 || result.Health != "PASSED" {
		t.Fatalf("legacy text result = %+v", result)
	}
	if len(calls) != 2 || !slices.Contains(calls[0], "--json=o") || slices.Contains(calls[1], "--json=o") {
		t.Fatalf("smartctl calls = %v, want JSON attempt followed by text-compatible retry", calls)
	}
}

func TestIssue1653DSMDeviceGetsSATRetry(t *testing.T) {
	originalGOOS := runtimeGOOS
	t.Cleanup(func() { runtimeGOOS = originalGOOS })
	runtimeGOOS = "linux"

	attempts := smartctlProbeAttempts(smartctlTarget{Path: "/dev/sata7"})
	if len(attempts) < 2 {
		t.Fatalf("smartctlProbeAttempts(/dev/sata7) = %v, want untyped and SAT probes", attempts)
	}
	foundSAT := false
	for _, args := range attempts {
		for i := 0; i+1 < len(args); i++ {
			if args[i] == "-d" && args[i+1] == "sat" {
				foundSAT = true
			}
		}
	}
	if !foundSAT {
		t.Fatalf("smartctlProbeAttempts(/dev/sata7) = %v, want -d sat retry", attempts)
	}
}

func TestIssue1653SmartctlPathOverride(t *testing.T) {
	configuredPath := filepath.Join(t.TempDir(), "smartctl")
	t.Setenv("PULSE_SMARTCTL_PATH", configuredPath)
	originalLookPath := execLookPath
	t.Cleanup(func() { execLookPath = originalLookPath })
	execLookPath = func(string) (string, error) {
		return "", errors.New("PATH lookup must not run")
	}

	path, err := resolveSmartctlPath()
	if err != nil {
		t.Fatalf("resolveSmartctlPath() error = %v", err)
	}
	if path != configuredPath {
		t.Fatalf("resolveSmartctlPath() = %q", path)
	}
}

func TestIssue1653StandbyOSIsRecognized(t *testing.T) {
	t.Parallel()
	fallback := parseSMARTTextFallback("Device is in STANDBY (OS) mode")
	if !fallback.Standby {
		t.Fatal("STANDBY (OS) text was not recognized")
	}
}

func TestIssue1653CommandErrorIncludesStderr(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is unavailable")
	}
	_, err := runCommandOutputLimited(
		context.Background(),
		1024,
		"sh",
		"-c",
		"printf 'smartctl: unrecognized option --json=o' >&2; exit 2",
	)
	if err == nil || !strings.Contains(err.Error(), "unrecognized option") {
		t.Fatalf("runCommandOutputLimited() error = %v, want captured stderr", err)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("wrapped error %T does not preserve exec.ExitError", err)
	}
}

func setupIssue6451Smartctl(t *testing.T, mode string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX smartctl test double")
	}
	stubLinuxSysfs(t, []string{"sdb"}, map[string]string{
		"/sys/block/sdb/size":             "3907029168",
		"/sys/block/sdb/device/model":     "Fixture NAS HDD",
		"/sys/block/sdb/device/serial":    "FIXTURE-HDD",
		"/sys/block/sdb/queue/rotational": "1",
	})
	dir := t.TempDir()
	executable := filepath.Join(dir, "smartctl")
	probeLog := filepath.Join(dir, "probes")
	t.Setenv("PULSE_SMARTCTL_PATH", executable)
	t.Setenv("PULSE_TEST_SMARTCTL_PROBE_LOG", probeLog)
	t.Setenv("PULSE_TEST_SMARTCTL_MODE", mode)
	if err := execfile.Write(executable, []byte(`#!/bin/sh
if [ "$*" = "--scan" ]; then
  printf '%s\n' '/dev/sdb -d scsi # /dev/sdb, SCSI device'
  exit 0
fi
printf '%s\n' "$*" >> "$PULSE_TEST_SMARTCTL_PROBE_LOG"
case " $* " in
  *" -n standby,3 "*) guard=custom ;;
  *" -n standby "*) guard=plain ;;
  *) printf '%s\n' 'test double: missing standby guard' >&2; exit 1 ;;
esac
reject_custom_guard() {
  printf '%s\n' '=======> INVALID ARGUMENT TO -n: standby,3' '=======> VALID ARGUMENTS ARE: never, sleep, standby, idle <======='
  exit 1
}
if [ "$PULSE_TEST_SMARTCTL_MODE" = "device-open" ]; then
  printf '%s\n' 'Smartctl open device: /dev/sdb failed: Permission denied' >&2
  exit 2
fi
if [ "$PULSE_TEST_SMARTCTL_MODE" = "guard-first" ] && [ "$guard" = "custom" ]; then
  reject_custom_guard >&2
fi
case " $* " in
  *" --json=o "*) printf '%s\n' "smartctl: unrecognized option '--json=o'" >&2; exit 1 ;;
esac
if [ "$guard" = "custom" ]; then
  reject_custom_guard
fi
case "$PULSE_TEST_SMARTCTL_MODE" in
  standby) printf '%s\n' 'Device is in STANDBY mode, exit(2)'; exit 2 ;;
  legacy-open-failure) exit 2 ;;
esac
printf '%s\n' 'Device Model: Fixture NAS HDD' 'Serial Number: FIXTURE-HDD' \
  'SMART overall-health self-assessment test result: PASSED' \
  'ID# ATTRIBUTE_NAME          FLAG     VALUE WORST THRESH TYPE      UPDATED  WHEN_FAILED RAW_VALUE' \
  '  5 Reallocated_Sector_Ct   0x0033   200   200   140    Pre-fail  Always       -       0' \
  '  9 Power_On_Hours          0x0032   077   077   000    Old_age   Always       -       16951 (223 173 0)' \
  ' 12 Power_Cycle_Count       0x0032   100   100   000    Old_age   Always       -       42' \
  '194 Temperature_Celsius     0x0022   100   100   000    Old_age   Always       -       31' \
  '197 Current_Pending_Sector  0x0032   200   200   000    Old_age   Always   In_the_past 8' \
  '198 Offline_Uncorrectable   0x0030   100   253   000    Old_age   Offline      -       2' \
  '199 UDMA_CRC_Error_Count    0x0032   200   200   000    Old_age   Always       -       5'
`), 0700); err != nil {
		t.Fatal(err)
	}
	return probeLog
}

func TestIssue6451LegacySMARTStandbyGuard(t *testing.T) {
	for _, tc := range []struct {
		mode          string
		wantActive    bool
		wantStandby   bool
		wantFirstArgs []string
	}{
		{"json-first", true, false, []string{"standby,3 -i -A -H --json=o", "standby,3 -i -A -H", "standby -i -A -H"}},
		{"guard-first", true, false, []string{"standby,3 -i -A -H --json=o", "standby -i -A -H --json=o", "standby -i -A -H"}},
		{"standby", false, true, []string{"standby,3 -i -A -H --json=o", "standby,3 -i -A -H", "standby -i -A -H"}},
		{"legacy-open-failure", false, false, nil},
		{"device-open", false, false, nil},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			probeLog := setupIssue6451Smartctl(t, tc.mode)
			disks, err := CollectSMARTLocal(context.Background(), nil)
			if err != nil || len(disks) != 1 {
				t.Fatalf("CollectSMARTLocal() = %+v, %v; want one disk", disks, err)
			}
			disk := disks[0]
			if tc.wantActive {
				if disk.Temperature != 31 || disk.Health != "PASSED" || disk.Serial != "FIXTURE-HDD" ||
					disk.Collection == nil || disk.Collection.Temperature.Source != "smartctl_text" {
					t.Fatalf("legacy disk lost SMART readings: %+v", disk)
				}
			} else if disk.Temperature != 0 || disk.Health == "PASSED" {
				t.Fatalf("no-data device unexpectedly reports active SMART readings: %+v", disk)
			}
			if disk.Standby != tc.wantStandby {
				t.Fatalf("standby = %v, want %v for %+v", disk.Standby, tc.wantStandby, disk)
			}

			probes, err := os.ReadFile(probeLog)
			if err != nil {
				t.Fatal(err)
			}
			calls := strings.Split(strings.TrimSpace(string(probes)), "\n")
			for _, call := range calls {
				if !strings.Contains(call, " -n standby ") && !strings.Contains(" "+call, " -n standby,3 ") &&
					!strings.HasPrefix(call, "-n standby ") {
					t.Errorf("probe lost the standby guard: %s", call)
				}
				if tc.mode == "device-open" &&
					(!strings.Contains(" "+call, " -n standby,3 ") || !strings.Contains(call, "--json=o")) {
					t.Errorf("unrelated error changed probe options: %s", call)
				}
			}
			if tc.wantFirstArgs != nil {
				want := make([]string, 0, len(tc.wantFirstArgs))
				for _, args := range tc.wantFirstArgs {
					want = append(want, "-d scsi -n "+args+" /dev/sdb")
				}
				if !slices.Equal(calls, want) {
					t.Fatalf("probe sequence = %q, want %q", calls, want)
				}
			}
		})
	}
}

// smartctl 6.5 prints the attribute table only as text, so a NAS disk that is
// read through the text fallback must still report its wear counters.
func TestIssue6451LegacySMARTTextKeepsAttributes(t *testing.T) {
	setupIssue6451Smartctl(t, "json-first")
	disks, err := CollectSMARTLocal(context.Background(), nil)
	if err != nil || len(disks) != 1 || disks[0].Attributes == nil {
		t.Fatalf("CollectSMARTLocal() = %+v, %v; want one disk with attributes", disks, err)
	}
	attrs := disks[0].Attributes
	for name, reading := range map[string]struct {
		got  *int64
		want int64
	}{
		"reallocated sectors":   {attrs.ReallocatedSectors, 0},
		"power-on hours":        {attrs.PowerOnHours, 16951},
		"power cycles":          {attrs.PowerCycles, 42},
		"pending sectors":       {attrs.PendingSectors, 8},
		"offline uncorrectable": {attrs.OfflineUncorrectable, 2},
		"CRC errors":            {attrs.UDMACRCErrors, 5},
	} {
		if reading.got == nil || *reading.got != reading.want {
			t.Errorf("%s = %v, want %d", name, reading.got, reading.want)
		}
	}
	if attrs.PercentageUsed != nil || attrs.AvailableSpare != nil || attrs.MediaErrors != nil {
		t.Errorf("NVMe-only counters were invented: %+v", attrs)
	}
}

func TestIssue6451TextWithoutAttributeTableReportsNone(t *testing.T) {
	t.Parallel()
	result, err := parseSMARTTextOutput(strings.Join([]string{
		"Vendor:               Fixture",
		"SMART Health Status: OK",
		"Current Drive Temperature:     31 C",
		"  5 not an attribute row",
	}, "\n"), smartctlTarget{Path: "/dev/sdb", DeviceType: "scsi"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Attributes != nil {
		t.Fatalf("attributes = %+v, want none", result.Attributes)
	}
}

// The text path knows the same Kingston A400 exception as the JSON path: its
// attribute 231 holds the life left in the raw value, not the normalised one.
func TestIssue6451TextKeepsKingstonA400LifeReading(t *testing.T) {
	t.Parallel()
	read := func(model string) *int {
		result, err := parseSMARTTextOutput(strings.Join([]string{
			"Device Model:     " + model,
			"SMART overall-health self-assessment test result: PASSED",
			"231 SSD_Life_Left           0x0000   001   001   000    Old_age   Offline      -       98",
		}, "\n"), smartctlTarget{Path: "/dev/sda", DeviceType: "sat"})
		if err != nil || result.Attributes == nil {
			t.Fatalf("result = %+v, %v", result, err)
		}
		return result.Attributes.PercentageUsed
	}
	if used := read("KINGSTON SA400S37240G"); used == nil || *used != 2 {
		t.Errorf("Kingston A400 percentage used = %v, want 2", used)
	}
	if used := read("Fixture SSD"); used != nil {
		t.Errorf("other SSD percentage used = %d, want none", *used)
	}
}
