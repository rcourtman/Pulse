package updates

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	godisk "github.com/shirou/gopsutil/v4/disk"
	gomem "github.com/shirou/gopsutil/v4/mem"
)

// stubUpdateDiskUsage replaces the disk usage probe with one keyed by cleaned path.
// Paths not in the table report the fallback stat.
func stubUpdateDiskUsage(t *testing.T, byPath map[string]godisk.UsageStat, fallback godisk.UsageStat) {
	t.Helper()
	original := updateDiskUsage
	updateDiskUsage = func(_ context.Context, path string) (*godisk.UsageStat, error) {
		if stat, ok := byPath[filepath.Clean(path)]; ok {
			return &stat, nil
		}
		stat := fallback
		return &stat, nil
	}
	t.Cleanup(func() { updateDiskUsage = original })
	stubUpdateMemoryAvailable(t, 64<<30)
}

func stubUpdateMemoryAvailable(t *testing.T, available uint64) {
	t.Helper()
	original := updateMemoryUsage
	updateMemoryUsage = func(context.Context) (*gomem.VirtualMemoryStat, error) {
		return &gomem.VirtualMemoryStat{Available: available}, nil
	}
	t.Cleanup(func() { updateMemoryUsage = original })
}

// A 1 GiB container with a nearly full disk: its tmpfs reports the host's
// space, but unpacking there takes the memory Pulse is running in.
func TestPrepareUpdateExtractionDirRefusesTmpfsWithoutEnoughMemory(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	t.Chdir(t.TempDir())
	stubUpdateDiskUsage(t, map[string]godisk.UsageStat{
		"/tmp": {Fstype: "tmpfs", Free: 16 << 30},
	}, godisk.UsageStat{Fstype: "ext4", Free: 590 << 20})
	stubUpdateMemoryAvailable(t, 700<<20)

	_, cleanupDir, err := (&Manager{}).prepareUpdateExtractionDir(context.Background(), dataDir, 797<<20)
	if err == nil {
		_ = os.RemoveAll(cleanupDir)
		t.Fatalf("extraction was staged in memory at %q", cleanupDir)
	}
	if !strings.Contains(err.Error(), "insufficient disk space") {
		t.Fatalf("error = %v, want a disk space error", err)
	}
}

// #5422: a 1 GiB Proxmox LXC whose tmpfs /tmp reports the host's 16 GiB while
// the root disk has 3.4 GiB free. Staging must land on disk, not in RAM.
func TestCreateUpdateTempDirAvoidsTmpfsThatReportsMoreSpace(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)

	stubUpdateDiskUsage(t, map[string]godisk.UsageStat{
		filepath.Clean(dataDir): {Fstype: "ext4", Free: 3400 << 20},
		"/tmp":                  {Fstype: "tmpfs", Free: 16 << 30},
	}, godisk.UsageStat{Fstype: "ext4", Free: 3400 << 20})

	manager := &Manager{}
	tempDir, err := manager.createUpdateTempDir(context.Background(), minUpdateTempFreeBytes)
	if err != nil {
		t.Fatalf("createUpdateTempDir error: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tempDir) })

	if !strings.HasPrefix(filepath.Clean(tempDir), filepath.Join(filepath.Clean(dataDir), "pulse-update-")) {
		t.Fatalf("expected staging on disk-backed %q, got %q", dataDir, tempDir)
	}
}

// The extraction fallback for a full download root must also pick disk over a
// larger memory-backed root.
func TestPrepareUpdateExtractionDirFallbackSkipsMemoryBackedRoot(t *testing.T) {
	dataDir := t.TempDir()
	downloadTempDir := filepath.Join(dataDir, "pulse-update-download")
	if err := os.MkdirAll(downloadTempDir, 0755); err != nil {
		t.Fatalf("mkdir downloadTempDir: %v", err)
	}
	t.Setenv("PULSE_DATA_DIR", dataDir)
	// The working directory is the last staging candidate; keep it disposable.
	workDir := t.TempDir()
	t.Chdir(workDir)

	stubUpdateDiskUsage(t, map[string]godisk.UsageStat{
		filepath.Clean(downloadTempDir): {Fstype: "ext4", Free: 50 << 20},
		filepath.Clean(dataDir):         {Fstype: "ext4", Free: 50 << 20},
		"/tmp":                          {Fstype: "ramfs", Free: 8 << 30},
		".":                             {Fstype: "xfs", Free: 1 << 30},
		filepath.Clean(workDir):         {Fstype: "xfs", Free: 1 << 30},
	}, godisk.UsageStat{Fstype: "ext4", Free: 50 << 20})

	manager := &Manager{}
	extractDir, cleanupDir, err := manager.prepareUpdateExtractionDir(context.Background(), downloadTempDir, 180<<20)
	if err != nil {
		t.Fatalf("prepareUpdateExtractionDir error: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(cleanupDir) })

	if filepath.Dir(cleanupDir) != "." || !strings.HasPrefix(filepath.Base(cleanupDir), "pulse-update-") {
		t.Fatalf("expected extraction in the disk-backed working directory, got %q", cleanupDir)
	}
	if extractDir != filepath.Join(cleanupDir, "extracted") {
		t.Fatalf("extractDir = %q, want %q", extractDir, filepath.Join(cleanupDir, "extracted"))
	}
}

func TestSelectUpdateRootFallsBackToMemoryBackedRootWhenNoDiskFits(t *testing.T) {
	diskRoot := t.TempDir()
	memRoot := t.TempDir()

	stubUpdateDiskUsage(t, map[string]godisk.UsageStat{
		filepath.Clean(diskRoot): {Fstype: "ext4", Free: 64 << 20},
		filepath.Clean(memRoot):  {Fstype: "TMPFS", Free: 2 << 30},
	}, godisk.UsageStat{})

	for name, selectFn := range map[string]func(context.Context, []string, int64) (string, error){
		"largest":   selectLargestUpdateRootWithSpace,
		"first-fit": selectUpdateRootWithSpace,
	} {
		got, err := selectFn(context.Background(), []string{diskRoot, memRoot}, 128<<20)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", name, err)
		}
		if filepath.Clean(got) != filepath.Clean(memRoot) {
			t.Fatalf("%s: expected memory-backed fallback %q, got %q", name, memRoot, got)
		}
	}
}

func TestSelectUpdateRootPrefersDiskEvenWhenListedAfterMemoryRoot(t *testing.T) {
	memRoot := t.TempDir()
	smallDisk := t.TempDir()
	largeDisk := t.TempDir()

	stubUpdateDiskUsage(t, map[string]godisk.UsageStat{
		filepath.Clean(memRoot):   {Fstype: "tmpfs", Free: 32 << 30},
		filepath.Clean(smallDisk): {Fstype: "ext4", Free: 200 << 20},
		filepath.Clean(largeDisk): {Fstype: "zfs", Free: 900 << 20},
	}, godisk.UsageStat{})

	roots := []string{memRoot, smallDisk, largeDisk}
	got, err := selectLargestUpdateRootWithSpace(context.Background(), roots, 128<<20)
	if err != nil {
		t.Fatalf("largest: unexpected error: %v", err)
	}
	if filepath.Clean(got) != filepath.Clean(largeDisk) {
		t.Fatalf("largest: expected largest disk root %q, got %q", largeDisk, got)
	}

	got, err = selectUpdateRootWithSpace(context.Background(), roots, 128<<20)
	if err != nil {
		t.Fatalf("first-fit: unexpected error: %v", err)
	}
	if filepath.Clean(got) != filepath.Clean(smallDisk) {
		t.Fatalf("first-fit: expected first disk root %q, got %q", smallDisk, got)
	}
}

func TestSelectUpdateRootReportsAllCandidatesWhenNothingFits(t *testing.T) {
	diskRoot := t.TempDir()
	memRoot := t.TempDir()

	stubUpdateDiskUsage(t, map[string]godisk.UsageStat{
		filepath.Clean(diskRoot): {Fstype: "ext4", Free: 10 << 20},
		filepath.Clean(memRoot):  {Fstype: "tmpfs", Free: 20 << 20},
	}, godisk.UsageStat{})

	_, err := selectLargestUpdateRootWithSpace(context.Background(), []string{diskRoot, memRoot}, 128<<20)
	if err == nil {
		t.Fatal("expected an error when no root has enough space")
	}
	for _, want := range []string{diskRoot, memRoot, "need 128.0 MiB free"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err.Error(), want)
		}
	}
}

func TestIsMemoryBackedFilesystem(t *testing.T) {
	t.Parallel()
	for fstype, want := range map[string]bool{
		"tmpfs": true, "ramfs": true, " TmpFS ": true,
		"ext4": false, "xfs": false, "zfs": false, "overlay": false, "": false,
	} {
		if got := isMemoryBackedFilesystem(fstype); got != want {
			t.Errorf("isMemoryBackedFilesystem(%q) = %v, want %v", fstype, got, want)
		}
	}
}
