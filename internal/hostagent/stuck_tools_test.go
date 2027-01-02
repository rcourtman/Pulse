package hostagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/boundedexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/diskinventory"
	"github.com/rs/zerolog"
)

// A process that keeps a tool's output open after its deadline stands in for
// the tool itself being unkillable: both keep an unbounded wait from ending.
func TestReportToolsStopWaitingAfterTheirDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell")
	}
	tool := filepath.Join(t.TempDir(), "tool")
	if err := execfile.Write(tool, []byte("#!/bin/sh\nsleep 20 &\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func(context.Context){
		"smartctl": func(ctx context.Context) { _, _ = smartRunCommandOutput(ctx, tool, "smartctl") },
		"ceph":     func(ctx context.Context) { _, _, _ = commandRunner(ctx, tool, "ceph") },
		"zpool":    func(ctx context.Context) { _, _ = zpoolRun(ctx, tool, "zpool") },
		"mdadm":    func(ctx context.Context) { _, _ = mdadmRunCommandOutput(ctx, tool, "mdadm") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			start := time.Now()
			run(ctx)
			if elapsed := time.Since(start); elapsed > 10*time.Second {
				t.Fatalf("waited %v for a tool with a 200ms deadline", elapsed)
			}
		})
	}
}

// stubStuckSMART serves smartctl from respond, which gets the probed device
// ("--scan" for the scan), and starts with no remembered disks.
func stubStuckSMART(t *testing.T, respond func(device string) ([]byte, error)) {
	t.Helper()
	origRun, origLook := smartRunCommandOutput, execLookPath
	reset := func() { smartIdentities.retain(nil) }
	reset()
	t.Cleanup(func() { smartRunCommandOutput, execLookPath = origRun, origLook; reset() })
	execLookPath = func(string) (string, error) { return "smartctl", nil }
	smartRunCommandOutput = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		return respond(args[len(args)-1])
	}
}

func disksByDevice(t *testing.T) map[string]DiskSMART {
	t.Helper()
	disks, err := CollectSMARTLocal(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	byDevice := make(map[string]DiskSMART, len(disks))
	for _, disk := range disks {
		byDevice[disk.Device] = disk
	}
	if len(byDevice) != len(disks) {
		t.Fatalf("duplicate devices in %+v", disks)
	}
	return byDevice
}

func smartJSON(serial string) []byte {
	return fmt.Appendf(nil, `{"model_name":"M","serial_number":%q,"device":{"protocol":"ATA"},`+
		`"smart_status":{"passed":true},"temperature":{"current":41}}`, serial)
}

// The server drops a disk, and its alerts, after a few SMART lists without it.
// A stuck disk must stay listed as itself without a reading, also when it sits
// behind a RAID controller, which only smartctl's scan can list.
func TestStuckDiskStaysListedWithoutReadings(t *testing.T) {
	const member = "bus0 [megaraid,7]"
	stubLinuxSysfs(t, []string{"sda"}, map[string]string{"/sys/block/sda/size": "468862128\n"})
	stuck := map[string]error{}
	probes := map[string]int{}
	stubStuckSMART(t, func(device string) ([]byte, error) {
		probes[device]++
		if err := stuck[device]; err != nil {
			return nil, err
		}
		if device == "--scan" {
			return []byte("/dev/bus0 -d megaraid,7 # member\n"), nil
		}
		return smartJSON("serial-" + filepath.Base(device)), nil
	})

	healthy := disksByDevice(t)
	if len(healthy) != 2 || healthy[member].Temperature != 41 {
		t.Fatalf("healthy disks = %+v", healthy)
	}

	assertUnreadable := func(step string, disk DiskSMART) {
		t.Helper()
		before := healthy[disk.Device]
		if disk.Serial == "" || disk.Serial != before.Serial || disk.Type != before.Type {
			t.Fatalf("%s: disk = %+v, want the identity of %+v", step, disk, before)
		}
		if disk.Health != "UNKNOWN" || disk.Temperature != 0 || disk.Attributes != nil || disk.Standby ||
			disk.Collection == nil || disk.Collection.Temperature.State != diskinventory.FieldUnavailable {
			t.Fatalf("%s: disk = %+v, want its readings to be unavailable", step, disk)
		}
	}

	// The report that finds the disk stuck does not go on to wait for others.
	stuck["/dev/bus0"] = boundedexec.ErrAbandoned
	probes = map[string]int{}
	got := disksByDevice(t)
	assertUnreadable("found stuck", got[member])
	assertUnreadable("deferred", got["sda"])
	if probes["/dev/bus0"] != 1 || probes["/dev/sda"] != 0 {
		t.Fatalf("probes = %v, want one attempt on the stuck disk and none after it", probes)
	}

	// The next one skips the stuck disk and reads the healthy one, even while
	// the scan is stuck as well.
	stuck["/dev/bus0"], stuck["--scan"] = boundedexec.ErrStillStuck, boundedexec.ErrStillStuck
	got = disksByDevice(t)
	assertUnreadable("still stuck", got[member])
	if len(got) != 2 || got["sda"].Temperature != 41 || got["sda"].Health != "PASSED" {
		t.Fatalf("disks = %+v, want the healthy disk read as usual", got)
	}

	clear(stuck)
	if got = disksByDevice(t); got[member].Temperature != 41 || got[member].Health != "PASSED" {
		t.Fatalf("disk after recovery = %+v", got[member])
	}
}

func TestStuckDiskIsUnknownWhenItWasNeverRead(t *testing.T) {
	stubLinuxSysfs(t, []string{"sda"}, map[string]string{"/sys/block/sda/size": "468862128\n"})
	stubStuckSMART(t, func(string) ([]byte, error) { return nil, boundedexec.ErrStillStuck })
	got := disksByDevice(t)
	if len(got) != 1 || got["sda"].Health != "UNKNOWN" ||
		got["sda"].Collection.Temperature.State != diskinventory.FieldUnavailable {
		t.Fatalf("disks = %+v, want sda with unavailable readings", got)
	}
}

func TestStuckPoolLeavesMembershipUnavailable(t *testing.T) {
	origPaths, origStat, origRun := commonZpoolPaths, zpoolStat, zpoolRun
	t.Cleanup(func() { commonZpoolPaths, zpoolStat, zpoolRun = origPaths, origStat, origRun })
	commonZpoolPaths = []string{filepath.Join(t.TempDir(), "zpool")} // absolute on every system
	zpoolStat = func(string) (os.FileInfo, error) { return nil, nil }
	stuckErr := boundedexec.ErrAbandoned
	var asked []string
	zpoolRun = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "list" {
			return []byte("bad\ngood\n"), nil
		}
		pool := args[len(args)-1]
		asked = append(asked, pool)
		if pool == "bad" {
			return nil, stuckErr
		}
		return []byte("config:\n\tNAME STATE\n\tgood ONLINE 0 0 0\n\t  /dev/sdb1 ONLINE 0 0 0\nerrors: none\n"), nil
	}

	if _, err := ZFSDiskPoolMap(context.Background()); !errors.Is(err, boundedexec.ErrAbandoned) || strings.Join(asked, " ") != "bad" {
		t.Fatalf("err = %v after asking %v, want one wait per report", err, asked)
	}

	stuckErr = boundedexec.ErrStillStuck
	agent := &Agent{logger: zerolog.Nop(), collector: &mockCollector{
		goos: "linux",
		smartLocalFn: func(context.Context, []string, *agentshost.UnraidStorage) ([]DiskSMART, error) {
			return []DiskSMART{{Device: "sda"}, {Device: "sdb"}}, nil
		},
	}}
	got := agent.collectSMARTData(context.Background(), nil, nil)
	if len(got) != 2 {
		t.Fatalf("disks = %+v", got)
	}
	if got[0].Pool != "" || got[0].Collection.Pool.State != diskinventory.FieldUnavailable {
		t.Fatalf("sda = %+v, want unavailable pool membership", got[0])
	}
	if got[1].Pool != "good" || got[1].Collection.Pool.State != diskinventory.FieldAvailable {
		t.Fatalf("sdb = %+v, want pool good", got[1])
	}
}
