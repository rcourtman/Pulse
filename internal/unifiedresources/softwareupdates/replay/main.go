//go:build !release

// Command replay runs the development experiment on fixed examples. No
// credentials, agent, Pulse server, live inventory or external feed is used.
package main

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	host "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func runReplay(args []string, out io.Writer) error {
	if args[0] == "review" {
		return reviewCommand(args[1:], out)
	}
	return catalogueCommand(args, out, time.Now)
}

func main() {
	if len(os.Args) > 1 {
		if err := runReplay(os.Args[1:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	now := time.Date(2026, 12, 16, 14, 20, 0, 0, time.UTC)
	fmt.Println("Offline APT advisory replay · 16 December 2026 · selected updates only")
	catalog := snapshot()
	samples := examples(now)
	for i := range samples {
		sample := &samples[i]
		result := catalog.Classify(sample, now)
		if result == nil {
			fmt.Printf("%s · classification withheld\n", sample.Name)
			continue
		}
		fmt.Printf("%s · packages matched %d · advisories %d · unclassified %d · omitted %d\n",
			sample.Name, result.MatchedPackages, len(result.ByAdvisory), result.Unclassified, result.Omitted)
		for _, id := range slices.Sorted(maps.Keys(result.ByAdvisory)) {
			fmt.Printf("  %s  %s\n", id, strings.Join(result.ByAdvisory[id], ", "))
		}
	}
	fmt.Println("Offline kernel examples · published images only")
	kernels := kernelSnapshot()
	for _, sample := range kernelExamples(now) {
		findings := kernels.ClassifyKernels(&sample, now)
		if len(findings) == 0 {
			fmt.Printf("%s · classification withheld\n", sample.Name)
		}
		for _, k := range findings {
			state := "published"
			if k.Installed {
				state = "installed"
			}
			fmt.Printf("%s · %s · %s %s %s · running release %s\n", sample.Name, k.Advisory, k.Published.Package, k.Published.Version, state, k.RunningRelease)
		}
	}
}

// Model the server's consent boundary with synthetic local report settings.
func kernelExamples(now time.Time) []unifiedresources.Resource {
	makeReport := func(name string, idx int, grant bool, running string, images ...host.KernelImage) unifiedresources.Resource {
		r := examples(now)[idx]
		r.Name = name
		r.Agent.KernelVersion = running
		p := r.Agent.PackageUpdates
		p.PendingCount, p.Packages = 0, nil
		var report host.Report
		report.Agent.Version = r.Agent.AgentVersion
		report.Host.APTChecksEnabled = new(r.Agent.APTCheckState == "enabled")
		report.Host.KernelInventoryEnabled = grant
		if report.AllowsKernelInventory() {
			p.KernelInventory = (&host.KernelInventory{Images: images}).Validated()
		}
		return r
	}
	old := image("6.12.118+deb13-amd64", "6.12.118-1")
	fixed := image("6.12.121+deb13-amd64", "6.12.121-1")
	ubuntu := image("6.8.0-155-generic", "6.8.0-155.155")
	lts := image("6.1.0-59-amd64", "6.1.195-1")
	bookworm := makeReport("Debian LTS image", 0, true, lts.Release, lts)
	bookworm.Agent.OSVersion = "12"
	rebuilt := image("6.8.0-56-generic", "6.8.0-56.58+1")
	jammyImage := image("5.15.0-100-generic", "5.15.0-100.110")
	jammy := makeReport("Ubuntu 22.04 image", 1, true, jammyImage.Release, jammyImage)
	jammy.Agent.OSVersion = "22.04"
	return []unifiedresources.Resource{
		makeReport("Earlier Debian image", 0, true, old.Release, old),
		makeReport("Both Debian images", 0, true, old.Release, old, fixed),
		makeReport("Ubuntu image", 1, true, ubuntu.Release, ubuntu),
		bookworm,
		makeReport("Ubuntu signing rebuild", 1, true, rebuilt.Release, rebuilt),
		makeReport("Inventory revoked", 1, false, ubuntu.Release, ubuntu),
		makeReport("APT revoked", 2, true, fixed.Release, fixed),
		jammy,
	}
}

// Only the Debian package transitions were observed in the lab. All
// identities, timing, digest and consent fields below are controlled inputs.
func examples(now time.Time) []unifiedresources.Resource {
	machine := func(name, os, release string, packages ...unifiedresources.AgentPackageUpdate) unifiedresources.Resource {
		return unifiedresources.Resource{
			Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline, Name: name,
			Agent: &unifiedresources.AgentData{
				Platform: "linux", Architecture: "x86_64", OSName: os, OSVersion: release,
				AgentVersion: "dev", APTCheckState: "enabled",
				PackageUpdates: &unifiedresources.AgentPackageUpdateMeta{
					Supported: true, Manager: "apt", PendingCount: len(packages), Packages: packages,
					InventoryHash: "sha256:" + strings.Repeat("a", 64),
					CheckedAt:     now.Add(-time.Minute), ObservedAt: now, APTRefreshMarkerAt: now.Add(-time.Hour),
				},
			},
		}
	}
	debian := machine("Debian 13 lab replay", "debian", "13.8",
		unifiedresources.AgentPackageUpdate{Name: "login.defs", InstalledVersion: "1:4.17.4-2+deb13u1", AvailableVersion: "1:4.17.5-0+deb13u1"},
		unifiedresources.AgentPackageUpdate{Name: "passwd", InstalledVersion: "1:4.17.4-2+deb13u1", AvailableVersion: "1:4.17.5-0+deb13u1"})
	ubuntu := machine("Ubuntu 24.04 example", "ubuntu", "24.04",
		unifiedresources.AgentPackageUpdate{Name: "libssl3t64", InstalledVersion: "3.0.13-0ubuntu3.11", AvailableVersion: "3.0.13-0ubuntu3.12"},
		unifiedresources.AgentPackageUpdate{Name: "openssl", InstalledVersion: "3.0.13-0ubuntu3.11", AvailableVersion: "3.0.13-0ubuntu3.12"},
		unifiedresources.AgentPackageUpdate{Name: "example-private", InstalledVersion: "1.0", AvailableVersion: "2.0"})
	revoked := machine("After revocation", "debian", "13.8", debian.Agent.PackageUpdates.Packages...)
	revoked.Agent.APTCheckState = "disabled"
	return []unifiedresources.Resource{debian, ubuntu, revoked}
}
