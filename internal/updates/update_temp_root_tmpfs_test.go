package updates

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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
	originalCgroup := updateCgroupAvailable
	updateCgroupAvailable = func() (int64, bool) { return 0, false }
	t.Cleanup(func() { updateCgroupAvailable = originalCgroup })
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

func TestUpdateSpaceWarningDistinguishesMemoryFromDisk(t *testing.T) {
	t.Chdir(t.TempDir())
	workDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	stubUpdateDiskUsage(t, map[string]godisk.UsageStat{
		filepath.Clean(temp): {Fstype: "tmpfs", Free: 1 << 30},
	}, godisk.UsageStat{Fstype: "ext4", Free: 48 << 20})
	updateCgroupAvailable = func() (int64, bool) { return updateMemoryReserveBytes + (32 << 20), true }

	_, err = selectLargestUpdateRootWithSpace(context.Background(), []string{temp, "."}, 128<<20)
	if !errors.Is(err, errNotEnoughUpdateSpace) {
		t.Fatalf("capacity error = %v", err)
	}
	for _, want := range []string{"need 128.0 MiB free", workDir, "48.0 MiB free", temp, "32.0 MiB", "memory", "retry"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "32.0 MiB free") {
		t.Fatalf("memory budget described as free disk space: %v", err)
	}
}

func TestUpdateLocationErrorsDoNotRecommendFreeingDiskSpace(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	writeTestFile(t, file, "not a directory")
	_, err := selectUpdateRootWithSpace(context.Background(), []string{file}, 128<<20)
	if err == nil || !strings.Contains(err.Error(), file) || errors.Is(err, errNotEnoughUpdateSpace) {
		t.Fatalf("expected a location failure independent of capacity, got %v", err)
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

func TestUpdateDownloadHonorsRemainingStagingSpace(t *testing.T) {
	for _, tc := range []struct {
		name, fs, body string
		streamed, fits bool
	}{
		{"declared too large", "tmpfs", "12345", false, false},
		{"streamed too large", "tmpfs", "12345", true, false},
		{"streamed exact fit", "tmpfs", "1234", true, true},
		{"declared exact fit", "ramfs", "1234", false, true},
		{"disk independent of memory", "ext4", "12345", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubUpdateDiskUsage(t, nil, godisk.UsageStat{Fstype: tc.fs, Free: 1 << 30})
			stubUpdateMemoryAvailable(t, uint64(updateMemoryReserveBytes+4))
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				if tc.streamed {
					w.(http.Flusher).Flush()
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			dest := filepath.Join(t.TempDir(), "update.tar.gz")
			n, err := (&Manager{}).downloadFile(t.Context(), server.URL, dest)
			if got := requests.Load(); got != 1 {
				t.Fatalf("expected one download attempt, got %d", got)
			}
			if !tc.fits {
				if !errors.Is(err, errNotEnoughUpdateSpace) || n != 0 {
					t.Fatalf("download = (%d, %v), want a space error", n, err)
				}
				if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("partial download remains: %v", err)
				}
				return
			}
			if err != nil || n != int64(len(tc.body)) {
				t.Fatalf("download = (%d, %v), want complete body", n, err)
			}
			body, err := os.ReadFile(dest)
			if err != nil || string(body) != tc.body {
				t.Fatalf("saved download = %q, %v", body, err)
			}
		})
	}
}

func TestUpdateSpaceKeepsReserveInsideCgroup(t *testing.T) {
	root := t.TempDir()
	stubUpdateDiskUsage(t, nil, godisk.UsageStat{Fstype: "tmpfs", Free: 8 << 30})
	updateCgroupAvailable = func() (int64, bool) { return 160 << 20, true }
	_, err := selectLargestUpdateRootWithSpace(t.Context(), []string{root}, minUpdateTempFreeBytes)
	if !errors.Is(err, errNotEnoughUpdateSpace) {
		t.Fatalf("allowed staging in a cgroup smaller than the reserve: %v", err)
	}

	updateCgroupAvailable = func() (int64, bool) { return 512 << 20, true }
	if got, err := updatePathFreeBytes(t.Context(), root); err != nil || got != 256<<20 {
		t.Fatalf("cgroup-limited space = (%d, %v), want 256 MiB", got, err)
	}
	stubUpdateMemoryAvailable(t, 300<<20)
	if got, err := updatePathFreeBytes(t.Context(), root); err != nil || got != 44<<20 {
		t.Fatalf("host-limited space = (%d, %v), want 44 MiB", got, err)
	}
}

func TestUpdateDownloadNeverWritesIntoReserve(t *testing.T) {
	stubUpdateDiskUsage(t, nil, godisk.UsageStat{Fstype: "tmpfs", Free: 8 << 30})
	updateCgroupAvailable = func() (int64, bool) { return updateMemoryReserveBytes + 4, true }
	for size, wantWritten := range map[int64]int64{5: 0, -1: 4} {
		out, err := os.CreateTemp(t.TempDir(), "update")
		if err != nil {
			t.Fatal(err)
		}
		n, err := copyUpdateDownload(t.Context(), out, strings.NewReader("12345"), size)
		if closeErr := out.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if !errors.Is(err, errNotEnoughUpdateSpace) || n != wantWritten {
			t.Fatalf("size %d wrote %d, %v, want %d and a space error", size, n, err, wantWritten)
		}
		body, err := os.ReadFile(out.Name())
		if err != nil || int64(len(body)) != wantWritten {
			t.Fatalf("size %d saved %d bytes, %v", size, len(body), err)
		}
	}
}
