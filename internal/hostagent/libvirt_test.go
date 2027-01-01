package hostagent

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestCollectLibvirtInventoryUsesReadOnlyBoundedBulkStats(t *testing.T) {
	t.Parallel()
	const virshPath = "/usr/bin/virsh"
	now := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	var calls [][]string
	collector := &mockCollector{
		goos:  "linux",
		nowFn: func() time.Time { return now },
		lookPathFn: func(file string) (string, error) {
			if file == "virsh" {
				return virshPath, nil
			}
			return "", os.ErrNotExist
		},
		commandCombinedOutputFn: func(_ context.Context, name string, args ...string) (string, error) {
			if name != virshPath {
				t.Fatalf("command = %q, want %q", name, virshPath)
			}
			calls = append(calls, append([]string(nil), args...))
			if slices.Equal(args, []string{"--readonly", "list", "--all", "--name"}) {
				return "web vm\r\nalpha\nweb vm\n", nil
			}
			if !slices.Equal(args, libvirtStatsArgs) {
				t.Fatalf("unexpected domstats args: %#v", args)
			}
			return `Domain: 'alpha'
  state.state=5
  vcpu.current=2
  balloon.current=1048576
  balloon.maximum=2097152
Domain: 'web vm'
  state.state=1
  cpu.time=3000000000
  vcpu.current=4
  balloon.current=4194304
  balloon.maximum=8388608
  balloon.available=4096000
  balloon.usable=3072000
  balloon.unused=3584000
  net.0.rx.bytes=100
  net.1.rx.bytes=50
  net.0.tx.bytes=80
  block.0.rd.bytes=4096
  block.1.rd.bytes=1024
  block.0.wr.bytes=2048
`, nil
		},
	}
	agent := &Agent{logger: zerolog.Nop(), collector: collector}

	got := agent.collectLibvirtInventory(context.Background())
	if got == nil || len(got.Domains) != 2 {
		t.Fatalf("inventory = %+v, want two domains", got)
	}
	if !got.CollectedAt.Equal(now) || len(calls) != 2 {
		t.Fatalf("inventory metadata = %+v, calls = %#v", got, calls)
	}
	if got.Domains[0].Name != "alpha" ||
		got.Domains[0].State != "shutoff" ||
		got.Domains[0].VCPUs != 2 ||
		got.Domains[0].MemoryCurrentBytes != 1<<30 ||
		got.Domains[0].MemoryMaximumBytes != 2<<30 {
		t.Fatalf("alpha domain = %+v", got.Domains[0])
	}
	web := got.Domains[1]
	if web.Name != "web vm" ||
		web.State != "running" ||
		web.VCPUs != 4 ||
		web.CPUTimeNanoseconds != 3_000_000_000 ||
		web.MemoryAvailableBytes != 4096000*1024 ||
		web.MemoryUsableBytes != 3072000*1024 ||
		web.MemoryUnusedBytes != 3584000*1024 ||
		web.NetworkRXBytes != 150 ||
		web.NetworkTXBytes != 80 ||
		web.DiskReadBytes != 5120 ||
		web.DiskWriteBytes != 2048 {
		t.Fatalf("web domain = %+v", web)
	}
	if web.ID == "" || web.ID == got.Domains[0].ID {
		t.Fatalf("domain IDs are not stable and distinct: %+v", got.Domains)
	}
}

func TestParseLibvirtDomainStatsKeepsListedDomainWhenStatsAreMissing(t *testing.T) {
	t.Parallel()
	got, err := parseLibvirtDomainStats(
		"Domain: 'first'\nstate.state=1\nDomain: 'unexpected'\nstate.state=6\n",
		[]string{"first", "second"},
		time.Now(),
	)
	if err != nil {
		t.Fatalf("parseLibvirtDomainStats: %v", err)
	}
	if len(got) != 2 ||
		got[0].Name != "first" ||
		got[0].State != "running" ||
		got[1].Name != "second" ||
		got[1].State != "unknown" {
		t.Fatalf("domains = %+v", got)
	}
}

func TestLibvirtParsingRejectsUnsafeAndOversizedInput(t *testing.T) {
	t.Parallel()
	names, err := parseLibvirtDomainList("good\n-bad-option\nbad\x00name\n")
	if err != nil {
		t.Fatalf("parseLibvirtDomainList: %v", err)
	}
	if !slices.Equal(names, []string{"good"}) {
		t.Fatalf("names = %#v, want only good", names)
	}
	if _, err := parseLibvirtDomainList(strings.Repeat("x", libvirtMaxListOutputBytes+1)); err == nil {
		t.Fatal("expected oversized domain list to fail")
	}
	if _, err := parseLibvirtDomainStats(
		strings.Repeat("x", libvirtMaxStatsOutputBytes+1),
		[]string{"good"},
		time.Now(),
	); err == nil {
		t.Fatal("expected oversized domain stats to fail")
	}
}

func TestCollectLibvirtInventoryFallsBackToQemuSystemURI(t *testing.T) {
	t.Parallel()
	const virshPath = "/usr/bin/virsh"
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var calls [][]string
	collector := &mockCollector{
		goos:  "linux",
		nowFn: func() time.Time { return now },
		lookPathFn: func(file string) (string, error) {
			if file == "virsh" {
				return virshPath, nil
			}
			return "", os.ErrNotExist
		},
		commandCombinedOutputFn: func(_ context.Context, _ string, args ...string) (string, error) {
			calls = append(calls, append([]string(nil), args...))
			if slices.Equal(args, []string{"--readonly", "list", "--all", "--name"}) {
				// Simulate non-root default qemu:///session returning no VMs.
				return "\n", nil
			}
			if slices.Equal(args, []string{"--readonly", "-c", "qemu:///system", "list", "--all", "--name"}) {
				return "home-assistant\n", nil
			}
			wantStats := append([]string{"-c", "qemu:///system"}, libvirtStatsArgs...)
			if !slices.Equal(args, wantStats) {
				t.Fatalf("unexpected domstats args: %#v, want %#v", args, wantStats)
			}
			return "Domain: 'home-assistant'\n  state.state=1\n  vcpu.current=2\n", nil
		},
	}
	agent := &Agent{logger: zerolog.Nop(), collector: collector}

	got := agent.collectLibvirtInventory(context.Background())
	if got == nil || len(got.Domains) != 1 || got.Domains[0].Name != "home-assistant" || got.Domains[0].State != "running" {
		t.Fatalf("inventory = %+v, want home-assistant from qemu:///system", got)
	}
	if len(calls) != 3 {
		t.Fatalf("calls = %d, want 3 (default list, qemu:///system list, domstats)", len(calls))
	}
}

// A VM without a balloon stats period keeps the memory reading taken at boot,
// which must not be reported as what the guest uses now.
func TestParseLibvirtDomainStatsDropsStaleBalloonStats(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	stamp := func(age time.Duration) string {
		return fmt.Sprintf("  balloon.last-update=%d\n", now.Add(-age).Unix())
	}
	for _, tt := range []struct {
		name, lastUpdate string
		wantKept         bool
	}{
		{"fresh", stamp(10 * time.Second), true},
		{"slightly ahead", stamp(-2 * time.Second), true},
		{"not reported by this libvirt", "", true},
		{"taken at boot four days ago", stamp(4 * 24 * time.Hour), false},
		{"far in the future", stamp(-time.Hour), false},
		{"never updated", "  balloon.last-update=0\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseLibvirtDomainStats("Domain: 'vm'\n"+
				"  state.state=1\n"+
				tt.lastUpdate+
				"  balloon.current=8388608\n"+
				"  balloon.maximum=8388608\n"+
				"  balloon.available=8000000\n"+
				"  balloon.usable=7900000\n"+
				"  balloon.unused=7000000\n", []string{"vm"}, now)
			if err != nil || len(got) != 1 {
				t.Fatalf("got %+v, %v", got, err)
			}
			vm := got[0]
			kept := vm.MemoryAvailableBytes != 0 && vm.MemoryUsableBytes != 0 && vm.MemoryUnusedBytes != 0
			dropped := vm.MemoryAvailableBytes == 0 && vm.MemoryUsableBytes == 0 && vm.MemoryUnusedBytes == 0
			if (tt.wantKept && !kept) || (!tt.wantKept && !dropped) {
				t.Fatalf("guest counters = %+v, want kept=%v", vm, tt.wantKept)
			}
			if vm.MemoryMaximumBytes != 8388608*1024 {
				t.Fatalf("the VM's size must stay: %+v", vm)
			}
		})
	}
}

// virsh 10.0 output for a stopped domain named "2" beside a running "web"
// whose ID is 2. `virsh domstats 2 web` answers with "web" twice.
func TestCollectLibvirtInventoryReadsADomainNamedLikeAnID(t *testing.T) {
	t.Parallel()
	const (
		web = "Domain: 'web'\n  state.state=1\n  state.reason=1\n  vcpu.current=1\n  net.0.rx.bytes=700\n\n"
		two = "Domain: '2'\n  state.state=5\n  state.reason=0\n  vcpu.current=1\n\n"
	)
	agent := &Agent{logger: zerolog.Nop(), collector: &mockCollector{
		goos:       "linux",
		lookPathFn: func(string) (string, error) { return "/usr/bin/virsh", nil },
		commandCombinedOutputFn: func(_ context.Context, _ string, args ...string) (string, error) {
			switch {
			case slices.Contains(args, "list"):
				return "web\n2\n\n", nil
			case slices.Contains(args, "2"):
				return web + web, nil
			default:
				return two + web, nil
			}
		},
	}}
	got := agent.collectLibvirtInventory(context.Background())
	if got == nil || len(got.Domains) != 2 {
		t.Fatalf("inventory = %+v, want two domains", got)
	}
	if two := got.Domains[0]; two.Name != "2" || two.State != "shutoff" {
		t.Errorf("domain 2 = %+v, want it shut off", two)
	}
	if web := got.Domains[1]; web.State != "running" || web.NetworkRXBytes != 700 {
		t.Errorf("domain web = %+v, want it running with 700 bytes received", web)
	}
}
