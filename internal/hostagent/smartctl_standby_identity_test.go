package hostagent

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A SATA disk has no device/serial in sysfs, and smartctl answers a sleeping
// disk before it reads its identity. The disk must stay the same one.
func TestSleepingSATADiskKeepsTheSerialItHasAwake(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	const awakeJSON = `{"device":{"name":"/dev/sda","type":"sat","protocol":"ATA"},
		"model_name":"WDC WD80EFZX-68UW8N0","serial_number":"VK0ABCDE",
		"wwn":{"naa":5,"oui":3274,"id":4886718345},
		"smart_status":{"passed":true},"temperature":{"current":31}}`
	page := func(serial string) string { return "\x00\x80\x00" + string(rune(len(serial))) + serial }

	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"cached unit serial": {map[string]string{"/sys/block/sda/device/vpd_pg80": page("            VK0ABCDE")}, "VK0ABCDE"},
		"data after a NUL":   {map[string]string{"/sys/block/sda/device/vpd_pg80": page("VK0ABCDE \x00junk")}, "VK0ABCDE"},
		"USB bridge": {map[string]string{
			"/sys/block/sda/device/vpd_pg80":  page("BRIDGE0001"),
			"/sys/block/sda/device/transport": "usb",
		}, ""},
		"other page": {map[string]string{"/sys/block/sda/device/vpd_pg80": "\x00\x83\x00\x04ABCD"}, ""},
		"not cached": {nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{
				"/sys/block/sda/size":             "15628053168\n",
				"/sys/block/sda/device/model":     "WDC WD80EFZX-68U\n",
				"/sys/block/sda/device/vendor":    "ATA     \n",
				"/sys/block/sda/device/wwid":      "naa.5000cca123456789\n",
				"/sys/block/sda/queue/rotational": "1\n",
			}
			for path, content := range tc.files {
				files[path] = content
			}
			// The agent joins these paths, so on Windows they have backslashes.
			native := make(map[string]string, len(files))
			for path, content := range files {
				native[filepath.FromSlash(path)] = content
			}
			stubLinuxSysfs(t, []string{"sda"}, native)
			origRun, origLook := smartRunCommandOutput, execLookPath
			t.Cleanup(func() { smartRunCommandOutput, execLookPath = origRun, origLook })
			execLookPath = func(string) (string, error) { return "smartctl", nil }

			asleep := false
			smartRunCommandOutput = func(ctx context.Context, _ string, args ...string) ([]byte, error) {
				if len(args) == 1 && args[0] == "--scan" {
					return []byte("/dev/sda -d scsi # /dev/sda, SCSI device\n"), nil
				}
				if asleep {
					return exec.CommandContext(ctx, "sh", "-c", "exit 3").Output()
				}
				return []byte(awakeJSON), nil
			}
			collect := func() models.HostDiskSMART {
				t.Helper()
				disks, err := CollectSMARTLocal(context.Background(), nil)
				if err != nil || len(disks) != 1 {
					t.Fatalf("disks = %+v, err = %v", disks, err)
				}
				if disks[0].Standby != asleep {
					t.Fatalf("standby = %t, want %t", disks[0].Standby, asleep)
				}
				return models.HostDiskSMART{Device: disks[0].Device, Serial: disks[0].Serial, WWN: disks[0].WWN}
			}
			awake := collect()
			asleep = true
			sleeping := collect()
			if sleeping.Serial != tc.want {
				t.Fatalf("sleeping serial = %q, want %q", sleeping.Serial, tc.want)
			}
			if tc.want == "" {
				return
			}
			host := models.Host{ID: "nas"}
			if got, want := unifiedresources.HostSMARTDiskSourceID(host, sleeping), unifiedresources.HostSMARTDiskSourceID(host, awake); got != want {
				t.Errorf("sleeping disk is %q, awake it is %q", got, want)
			}
			if got, want := unifiedresources.HostSMARTDiskMetricID(host, sleeping), unifiedresources.HostSMARTDiskMetricID(host, awake); got != want {
				t.Errorf("sleeping history key is %q, awake it is %q", got, want)
			}
		})
	}
}
