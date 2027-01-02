package hostagent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestParseZpoolStatusMembers(t *testing.T) {
	t.Parallel()
	output := `  pool: tank
 state: ONLINE
  scan: none requested
config:

	NAME                                          STATE     READ WRITE CKSUM
	tank                                          ONLINE       0     0     0
	  mirror-0                                    ONLINE       0     0     0
	    /dev/disk/by-id/ata-Samsung_SSD_870_EVO_1TB_S5Y2NX0R500001Z-part3  ONLINE       0     0     0
	    /dev/disk/by-id/ata-Samsung_SSD_870_EVO_1TB_S5Y2NX0R500002Z-part3  ONLINE       0     0     0
	logs
	  /dev/nvme0n1p1                              ONLINE       0     0     0
	cache
	  /dev/sdc                                    ONLINE       0     0     0

errors: No known data errors
`

	got := parseZpoolStatusMembers("tank", output)
	want := []string{
		"/dev/disk/by-id/ata-Samsung_SSD_870_EVO_1TB_S5Y2NX0R500001Z-part3",
		"/dev/disk/by-id/ata-Samsung_SSD_870_EVO_1TB_S5Y2NX0R500002Z-part3",
		"/dev/nvme0n1p1",
		"/dev/sdc",
	}
	if len(got) != len(want) {
		t.Fatalf("member count: got %d (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("member[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestParseZpoolStatusMembersSkipsPoolAndVdevKeywords(t *testing.T) {
	t.Parallel()
	output := `config:

	NAME        STATE     READ WRITE CKSUM
	rpool       ONLINE       0     0     0
	  raidz2-0  ONLINE       0     0     0
	    sda     ONLINE       0     0     0
	    sdb     ONLINE       0     0     0
	    sdc     ONLINE       0     0     0
	  spares
	    sdd     AVAIL
errors: No known data errors
`
	got := parseZpoolStatusMembers("rpool", output)
	want := []string{"sda", "sdb", "sdc", "sdd"}
	if len(got) != len(want) {
		t.Fatalf("member count: got %d (%v), want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("member[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestNormalizeZFSMemberKeysCoverage(t *testing.T) {
	t.Parallel()
	got := normalizeZFSMemberKeys("/dev/disk/by-id/ata-Samsung_SSD_870_EVO_1TB_S5Y2NX0R500001Z-part3")
	expected := []string{
		"/dev/disk/by-id/ata-samsung_ssd_870_evo_1tb_s5y2nx0r500001z-part3",
		"ata-samsung_ssd_870_evo_1tb_s5y2nx0r500001z-part3",
		"ata-samsung_ssd_870_evo_1tb_s5y2nx0r500001z",
		"s5y2nx0r500001z",
	}
	gotSet := map[string]struct{}{}
	for _, k := range got {
		gotSet[k] = struct{}{}
	}
	for _, want := range expected {
		if _, ok := gotSet[want]; !ok {
			t.Fatalf("missing key %q in %v", want, got)
		}
	}
}

func TestNormalizeZFSMemberKeysNVMeEUI(t *testing.T) {
	t.Parallel()
	got := normalizeZFSMemberKeys("/dev/disk/by-id/nvme-eui.0025385b91501234-part3")
	expected := []string{
		"/dev/disk/by-id/nvme-eui.0025385b91501234-part3",
		"nvme-eui.0025385b91501234-part3",
		"nvme-eui.0025385b91501234",
		"0025385b91501234",
	}
	gotSet := map[string]struct{}{}
	for _, k := range got {
		gotSet[k] = struct{}{}
	}
	for _, want := range expected {
		if _, ok := gotSet[want]; !ok {
			t.Fatalf("missing key %q in %v", want, got)
		}
	}
}

func TestNormalizeZFSMemberKeysNVMeNamespaceSuffix(t *testing.T) {
	t.Parallel()
	// systemd nvme by-id links may carry a trailing _<n> namespace suffix; the
	// serial key must be the real serial, not the namespace digit (#1540).
	got := normalizeZFSMemberKeys(
		"/dev/disk/by-id/nvme-Samsung_SSD_990_PRO_4TB_S7DPNF0Y316714T_1-part1",
	)
	gotSet := map[string]struct{}{}
	for _, k := range got {
		gotSet[k] = struct{}{}
	}
	if _, ok := gotSet["s7dpnf0y316714t"]; !ok {
		t.Fatalf("missing serial key in %v", got)
	}
}

func TestPoolForSMARTEntryMatchesEUIWWN(t *testing.T) {
	t.Parallel()
	pools := map[string]string{}
	for _, key := range normalizeZFSMemberKeys("/dev/disk/by-id/nvme-eui.0025385b91501234-part3") {
		pools[key] = "local-zfs"
	}
	cases := []agentshost.DiskSMART{
		{Device: "/dev/nvme1n1", WWN: "eui.0025385B91501234"},
		{Device: "/dev/nvme1n1", WWN: "0x0025385b91501234"},
	}
	for _, entry := range cases {
		if got := poolForSMARTEntry(pools, entry); got != "local-zfs" {
			t.Fatalf("poolForSMARTEntry(WWN=%q) = %q, want local-zfs", entry.WWN, got)
		}
	}
}

// Proxmox adds a SAS disk to a pool by the link udev names after its WWN,
// scsi-3<wwn>, and the kernel reports that WWN as naa.<wwn>.
func TestPoolForSMARTEntryMatchesSASLink(t *testing.T) {
	t.Parallel()
	pools := map[string]string{}
	for _, key := range normalizeZFSMemberKeys("/dev/disk/by-id/scsi-35000c500a0000001-part1") {
		pools[key] = "tank"
	}
	for _, wwn := range []string{"naa.5000c500a0000001", "0x5000C500A0000001"} {
		if got := poolForSMARTEntry(pools, agentshost.DiskSMART{Device: "sdc", Serial: "ZC10ABCD", WWN: wwn}); got != "tank" {
			t.Errorf("poolForSMARTEntry(WWN=%q) = %q, want tank", wwn, got)
		}
	}
	if got := poolForSMARTEntry(pools, agentshost.DiskSMART{Device: "sdd", WWN: "naa.5000c500a0000002"}); got != "" {
		t.Errorf("another disk matched pool %q", got)
	}
}

// annotateFakeZpools runs pool collection and SMART annotation against zpool
// output with one member per pool.
func annotateFakeZpools(t *testing.T, members map[string]string, disks []agentshost.DiskSMART) []agentshost.DiskSMART {
	t.Helper()
	origPaths, origStat, origRun := commonZpoolPaths, zpoolStat, zpoolRun
	t.Cleanup(func() { commonZpoolPaths, zpoolStat, zpoolRun = origPaths, origStat, origRun })
	commonZpoolPaths = []string{filepath.Join(t.TempDir(), "zpool")} // absolute on every system
	zpoolStat = func(string) (os.FileInfo, error) { return nil, nil }
	zpoolRun = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "list" {
			names := make([]string, 0, len(members))
			for name := range members {
				names = append(names, name)
			}
			return []byte(strings.Join(names, "\n") + "\n"), nil
		}
		pool := args[len(args)-1]
		return []byte("config:\n\tNAME STATE\n\t" + pool + " ONLINE 0 0 0\n\t  " + members[pool] + " ONLINE 0 0 0\nerrors: none\n"), nil
	}
	pools, err := ZFSDiskPoolMap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	result := append([]agentshost.DiskSMART(nil), disks...)
	annotateSMARTWithZFSPools(result, pools)
	return result
}

// The number in ada1 is the disk, not a partition.
func TestZFSPoolsOnWholeFreeBSDDisks(t *testing.T) {
	members := map[string]string{"tank": "/dev/ada1", "backup": "/dev/ada2", "boot": "/dev/ada0p3"}
	want := map[string]string{"ada0": "boot", "ada1": "tank", "ada2": "backup", "ada5": ""}
	// Map order used to decide the pool, so one pass could be right by luck.
	for range 50 {
		disks := annotateFakeZpools(t, members, []agentshost.DiskSMART{{Device: "ada0"}, {Device: "ada1"}, {Device: "ada2"}, {Device: "ada5"}})
		for _, disk := range disks {
			if disk.Pool != want[disk.Device] {
				t.Fatalf("%s is shown in pool %q, want %q", disk.Device, disk.Pool, want[disk.Device])
			}
		}
	}
}

func TestStripZFSPartitionSuffix(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"sda":                  "sda",
		"sda3":                 "sda",
		"nvme0n1":              "nvme0n1",
		"nvme0n1p1":            "nvme0n1",
		"nvme10n1p3":           "nvme10n1",
		"xvda2":                "xvda",
		"ada1":                 "ada1",
		"ada0p3":               "ada0",
		"ata-Foo_SERIAL-part3": "ata-Foo_SERIAL",
		"":                     "",
	}
	for in, want := range cases {
		if got := stripZFSPartitionSuffix(in); got != want {
			t.Fatalf("stripZFSPartitionSuffix(%q) = %q, want %q", in, got, want)
		}
	}
}

// TrueNAS builds pools on partition UUIDs, and others use WWN or controller
// path links. None of these names the disk.
func TestZFSDiskPoolMapFollowsDeviceLinks(t *testing.T) {
	origPaths, origStat, origRun, origResolve := commonZpoolPaths, zpoolStat, zpoolRun, resolveZFSMemberLink
	t.Cleanup(func() {
		commonZpoolPaths, zpoolStat, zpoolRun, resolveZFSMemberLink = origPaths, origStat, origRun, origResolve
	})
	commonZpoolPaths = []string{filepath.Join(t.TempDir(), "zpool")} // absolute on every system
	zpoolStat = func(string) (os.FileInfo, error) { return nil, nil }
	zpoolRun = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "list" {
			return []byte("tank\n"), nil
		}
		return []byte(`  pool: tank
config:

	NAME                                                            STATE     READ WRITE CKSUM
	tank                                                            ONLINE       0     0     0
	  raidz1-0                                                      ONLINE       0     0     0
	    /dev/disk/by-partuuid/8a5e1f2c-93a1-4f0e-b7a4-2b9a1c0d3e4f  ONLINE       0     0     0
	    /dev/disk/by-id/wwn-0x5000c500a1b2c3d4-part1                ONLINE       0     0     0
	    /dev/disk/by-partuuid/00000000-dead-4f0e-b7a4-2b9a1c0d3e4f  UNAVAIL      0     0     0

errors: No known data errors
`), nil
	}
	resolveZFSMemberLink = func(path string) (string, error) {
		switch path {
		case "/dev/disk/by-partuuid/8a5e1f2c-93a1-4f0e-b7a4-2b9a1c0d3e4f":
			return "/dev/sda2", nil
		case "/dev/disk/by-id/wwn-0x5000c500a1b2c3d4-part1":
			return "/dev/nvme0n1p1", nil
		}
		return "", os.ErrNotExist
	}

	pools, err := ZFSDiskPoolMap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, device := range []string{"sda", "nvme0n1"} {
		if pools[device] != "tank" {
			t.Errorf("%s pool = %q, want tank", device, pools[device])
		}
	}
}
