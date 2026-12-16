//go:build !release

package softwareupdates

import (
	"strings"
	"testing"
	"time"

	u "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	host "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestKernelEvidence(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	img := func(rel, version string) host.KernelImage {
		return host.KernelImage{Package: "linux-image-" + rel, Release: rel, Version: version, Architecture: "amd64"}
	}
	old := img("6.8.0-151-generic", "6.8.0-151.151")
	fixed := img("6.8.0-155-generic", "6.8.0-155.155")
	later := img("6.8.0-156-generic", "6.8.0-156.156")
	fixture := func() (Snapshot, *u.Resource) {
		f := KernelFix{Image: fixed, FixedSourceVersion: fixed.Version, BuiltUsing: "linux (= " + fixed.Version + ")", Predecessors: []host.KernelImage{old}}
		n := Notice{ID: "USN-9768-1", Distribution: "ubuntu", Release: "24.04", Source: "linux", Channel: "standard", KernelFixes: []KernelFix{f}}
		p := &u.AgentPackageUpdateMeta{Manager: "apt", Supported: true, InventoryHash: "sha256:" + strings.Repeat("b", 64), CheckedAt: now, ObservedAt: now, APTRefreshMarkerAt: now.Add(-time.Hour), KernelInventory: &host.KernelInventory{Images: []host.KernelImage{fixed}}}
		a := &u.AgentData{Platform: "linux", AgentVersion: "dev", Architecture: "amd64", OSName: "ubuntu", OSVersion: "24.04.5", APTCheckState: "enabled", KernelVersion: fixed.Release, PackageUpdates: p}
		return Snapshot{AsOf: now, Expires: now.Add(time.Hour), Notices: []Notice{n}}, &u.Resource{Type: u.ResourceTypeAgent, Agent: a, Status: u.StatusOnline}
	}
	for name, tc := range map[string]struct {
		images    []host.KernelImage
		running   string
		installed bool
		compare   ReleaseComparison
	}{
		"published": {[]host.KernelImage{old}, old.Release, false, ReleaseDiffers},
		"staged":    {[]host.KernelImage{fixed, old}, old.Release, true, ReleaseDiffers},
		"running":   {[]host.KernelImage{old, fixed}, fixed.Release, true, ReleaseMatches},
		"unknown":   {[]host.KernelImage{fixed}, "", true, ReleaseUnknown},
		"unmapped":  {[]host.KernelImage{fixed}, old.Release, true, ReleaseUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			s, r := fixture()
			r.Agent.KernelVersion = tc.running
			r.Agent.PackageUpdates.KernelInventory.Images = tc.images
			got := s.ClassifyKernels(r, now)
			if len(got) != 1 || got[0].Installed != tc.installed || got[0].RunningRelease != tc.compare || got[0].Published != fixed || got[0].Advisory != "USN-9768-1" {
				t.Fatal(got)
			}
			r.Agent.PackageUpdates.KernelInventory = nil
			if s.ClassifyKernels(r, now) != nil {
				t.Fatal("retained inventory after revocation")
			}
		})
	}
	for name, change := range map[string]func(*Notice, *KernelFix, *u.AgentData){
		"unverified": func(_ *Notice, _ *KernelFix, a *u.AgentData) { a.PackageUpdates.KernelInventory.Unverified = true },
		"empty":      func(_ *Notice, _ *KernelFix, a *u.AgentData) { a.PackageUpdates.KernelInventory.Images = nil },
		"ambiguous": func(_ *Notice, _ *KernelFix, a *u.AgentData) {
			a.PackageUpdates.KernelInventory.Images = []host.KernelImage{fixed, fixed}
		},
		"unlisted": func(_ *Notice, _ *KernelFix, a *u.AgentData) {
			a.PackageUpdates.KernelInventory.Images[0].Version += "+local"
		},
		"old fallback": func(_ *Notice, _ *KernelFix, a *u.AgentData) {
			a.PackageUpdates.KernelInventory.Images = []host.KernelImage{old, later}
		},
		"architecture": func(_ *Notice, _ *KernelFix, a *u.AgentData) {
			a.PackageUpdates.KernelInventory.Images[0].Architecture = "arm64"
		},
		"different suite":     func(_ *Notice, _ *KernelFix, a *u.AgentData) { a.OSVersion = "22.04" },
		"PVE":                 func(_ *Notice, _ *KernelFix, a *u.AgentData) { a.KernelVersion = "7.0.14-34-pve" },
		"withdrawn":           func(n *Notice, _ *KernelFix, _ *u.AgentData) { n.Withdrawn = true },
		"vendor":              func(n *Notice, _ *KernelFix, _ *u.AgentData) { n.ID = "DSA-6688-1" },
		"unreviewed channel":  func(n *Notice, _ *KernelFix, _ *u.AgentData) { n.Channel = "esm" },
		"signing source":      func(n *Notice, _ *KernelFix, _ *u.AgentData) { n.Source = "linux-signed" },
		"unconfirmed source":  func(_ *Notice, f *KernelFix, _ *u.AgentData) { f.BuiltUsing = "" },
		"wrong fixed version": func(_ *Notice, f *KernelFix, _ *u.AgentData) { f.FixedSourceVersion = old.Version },
		"different flavour":   func(_ *Notice, f *KernelFix, _ *u.AgentData) { f.Predecessors[0] = img("6.8.0-151-azure", old.Version) },
		"reversed":            func(_ *Notice, f *KernelFix, _ *u.AgentData) { f.Predecessors[0] = later },
		"same build":          func(_ *Notice, f *KernelFix, _ *u.AgentData) { f.Predecessors[0] = fixed },
	} {
		t.Run(name, func(t *testing.T) {
			s, r := fixture()
			change(&s.Notices[0], &s.Notices[0].KernelFixes[0], r.Agent)
			if got := s.ClassifyKernels(r, now); got != nil {
				t.Fatal(got)
			}
		})
	}
	s, r := fixture()
	duplicate := s.Notices[0]
	duplicate.ID = "USN-9768-2"
	s.Notices = append(s.Notices, duplicate)
	if s.ClassifyKernels(r, now) != nil {
		t.Fatal("competing claims")
	}
}
