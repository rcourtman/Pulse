package hostagent

import (
	"context"
	"errors"
	"testing"
)

// The kernel lists an eMMC chip's boot areas as block devices of their own.
func TestCollectSMARTListsAnEMMCChipOnce(t *testing.T) {
	stubLinuxSysfs(t,
		[]string{"mmcblk0", "mmcblk0boot0", "mmcblk0boot1"},
		map[string]string{
			"/sys/block/mmcblk0/size":      "122142720\n",
			"/sys/block/mmcblk0boot0/size": "8192\n",
			"/sys/block/mmcblk0boot1/size": "8192\n",
		},
	)
	origRun, origLook := smartRunCommandOutput, execLookPath
	t.Cleanup(func() { smartRunCommandOutput, execLookPath = origRun, origLook })
	execLookPath = func(string) (string, error) { return "smartctl", nil }
	smartRunCommandOutput = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if len(args) == 1 && args[0] == "--scan" {
			return nil, nil
		}
		return nil, errors.New("exit status 1")
	}

	disks, err := CollectSMARTLocal(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, disk := range disks {
		names = append(names, disk.Device)
	}
	if len(names) != 1 || names[0] != "mmcblk0" {
		t.Fatalf("disks = %v, want only mmcblk0", names)
	}
}
