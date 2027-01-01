package sensors

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

type raplFixture struct{ dir, name, before, after string }

func collectRAPLFixture(t *testing.T, domains []raplFixture) *PowerData {
	t.Helper()
	original := raplBasePath
	raplBasePath = t.TempDir()
	t.Cleanup(func() { raplBasePath = original })
	write := func(dir, file, value string) {
		if err := os.WriteFile(filepath.Join(raplBasePath, dir, file), []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, domain := range domains {
		if err := os.MkdirAll(filepath.Join(raplBasePath, domain.dir), 0o700); err != nil {
			t.Fatal(err)
		}
		write(domain.dir, "name", domain.name)
		write(domain.dir, "energy_uj", domain.before)
		write(domain.dir, "max_energy_range_uj", "262143328850")
	}
	data, err := collectWithEnergyUpdate(t, collectRAPL, func(*testing.T) {
		for _, domain := range domains {
			write(domain.dir, "energy_uj", domain.after)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The hardware counter is 32 bits wide, which is about 262 kJ: a CPU that draws
// 100 W wraps it every 44 minutes.
func TestCollectRAPLCounterWrap(t *testing.T) {
	data := collectRAPLFixture(t, []raplFixture{
		{"intel-rapl:0", "package-0", "262142328850", "4000000"},
	})
	if math.Abs(data.PackageWatts-50) > 1e-6 {
		t.Fatalf("package power = %v W, want 50", data.PackageWatts)
	}
}

func TestCollectRAPLCountsEverySocketAndOnlyCores(t *testing.T) {
	data := collectRAPLFixture(t, []raplFixture{
		{"intel-rapl:0", "package-0", "0", "8000000"},
		{"intel-rapl:0/intel-rapl:0:0", "core", "0", "3000000"},
		{"intel-rapl:0/intel-rapl:0:1", "uncore", "0", "1000000"},
		{"intel-rapl:0/intel-rapl:0:2", "dram", "0", "500000"},
		{"intel-rapl:1", "package-1", "0", "6000000"},
		{"intel-rapl:1/intel-rapl:1:0", "core", "0", "2000000"},
		{"intel-rapl:1/intel-rapl:1:2", "dram", "0", "400000"},
	})
	if math.Abs(data.PackageWatts-140) > 1e-6 || math.Abs(data.CoreWatts-50) > 1e-6 || math.Abs(data.DRAMWatts-9) > 1e-6 {
		t.Fatalf("package/core/DRAM = %v/%v/%v W, want 140/50/9", data.PackageWatts, data.CoreWatts, data.DRAMWatts)
	}
}

// Everything in /sys/class/hwmon is a link to the device's directory.
func TestFindAMDEnergyHwmonFollowsSysfsLinks(t *testing.T) {
	original := hwmonBasePath
	hwmonBasePath = t.TempDir()
	t.Cleanup(func() { hwmonBasePath = original })
	device := t.TempDir()
	if err := os.WriteFile(filepath.Join(device, "name"), []byte("amd_energy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(hwmonBasePath, "hwmon3")
	if err := os.Symlink(device, link); err != nil {
		t.Fatal(err)
	}
	if got, err := findAMDEnergyHwmon(); err != nil || got != link {
		t.Fatalf("hwmon = %q, %v, want %q", got, err, link)
	}
}
