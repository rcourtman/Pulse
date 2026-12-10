package hostagent

import (
	"context"
	"os"
	"slices"
	"strconv"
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
			wantPrefix := libvirtStatsArgs
			if len(args) != len(wantPrefix)+2 ||
				!slices.Equal(args[:len(wantPrefix)], wantPrefix) ||
				!slices.Equal(args[len(wantPrefix):], []string{"alpha", "web vm"}) {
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
	); err == nil {
		t.Fatal("expected oversized domain stats to fail")
	}
}

func TestCollectLibvirtInventoryRejectsStaleBalloonStatsAndKeepsRSS(t *testing.T) {
	t.Parallel()
	const virshPath = "/usr/bin/virsh"
	now := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	freshUpdate := now.Add(-10 * time.Second).Unix()
	slightlyAheadUpdate := now.Add(2 * time.Second).Unix()
	staleUpdate := now.Add(-4 * 24 * time.Hour).Unix()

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
			if slices.Equal(args, []string{"--readonly", "list", "--all", "--name"}) {
				return "fresh\nstale\nzero\nahead\n", nil
			}
			return "Domain: 'ahead'\n" +
				"  state.state=1\n" +
				"  balloon.current=20971520\n" +
				"  balloon.maximum=20971520\n" +
				"  balloon.available=20479784\n" +
				"  balloon.usable=14000000\n" +
				"  balloon.last-update=" + int64String(slightlyAheadUpdate) + "\n" +
				"  balloon.rss=20977000\n" +
				"Domain: 'fresh'\n" +
				"  state.state=1\n" +
				"  balloon.current=20971520\n" +
				"  balloon.maximum=20971520\n" +
				"  balloon.available=20479784\n" +
				"  balloon.usable=14246868\n" +
				"  balloon.unused=4499340\n" +
				"  balloon.last-update=" + int64String(freshUpdate) + "\n" +
				"  balloon.rss=20977112\n" +
				"Domain: 'stale'\n" +
				"  state.state=1\n" +
				"  balloon.current=20971520\n" +
				"  balloon.maximum=20971520\n" +
				"  balloon.available=20440560\n" +
				"  balloon.usable=20152332\n" +
				"  balloon.unused=20347612\n" +
				"  balloon.last-update=" + int64String(staleUpdate) + "\n" +
				"  balloon.rss=20978956\n" +
				"Domain: 'zero'\n" +
				"  state.state=1\n" +
				"  balloon.current=8388608\n" +
				"  balloon.maximum=8388608\n" +
				"  balloon.available=8000000\n" +
				"  balloon.usable=7900000\n" +
				"  balloon.last-update=0\n" +
				"  balloon.rss=4194304\n", nil
		},
	}
	agent := &Agent{logger: zerolog.Nop(), collector: collector}
	got := agent.collectLibvirtInventory(context.Background())
	if got == nil || len(got.Domains) != 4 {
		t.Fatalf("inventory = %+v, want 4 domains", got)
	}
	byName := make(map[string]int, len(got.Domains))
	for i, d := range got.Domains {
		byName[d.Name] = i
	}

	ahead := got.Domains[byName["ahead"]]
	if ahead.MemoryAvailableBytes != 20479784*1024 || ahead.MemoryUsableBytes != 14000000*1024 {
		t.Fatalf("slightly ahead balloon stats were dropped: %+v", ahead)
	}

	fresh := got.Domains[byName["fresh"]]
	if fresh.MemoryAvailableBytes != 20479784*1024 ||
		fresh.MemoryUsableBytes != 14246868*1024 ||
		fresh.MemoryUnusedBytes != 4499340*1024 ||
		fresh.MemoryRSSBytes != 20977112*1024 ||
		fresh.MemoryBalloonLastUpdate != freshUpdate {
		t.Fatalf("fresh domain = %+v", fresh)
	}

	stale := got.Domains[byName["stale"]]
	if stale.MemoryAvailableBytes != 0 || stale.MemoryUsableBytes != 0 || stale.MemoryUnusedBytes != 0 {
		t.Fatalf("stale balloon stats were not cleared: %+v", stale)
	}
	if stale.MemoryRSSBytes != 20978956*1024 || stale.MemoryBalloonLastUpdate != staleUpdate {
		t.Fatalf("stale domain lost RSS or last-update metadata: %+v", stale)
	}

	zero := got.Domains[byName["zero"]]
	if zero.MemoryAvailableBytes != 0 || zero.MemoryUsableBytes != 0 || zero.MemoryRSSBytes != 4194304*1024 {
		t.Fatalf("zero last-update domain = %+v", zero)
	}
}

func int64String(v int64) string {
	return strconv.FormatInt(v, 10)
}
