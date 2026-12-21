//go:build !release

package softwareupdates

import (
	"strings"
	"testing"
	"time"

	u "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	host "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// Historical Debian 11 LTS sample. Pair adjacent signed amd64 builds
// observed in the Debian security archive through 31 August 2026.
// ID, date and kind are tracker inputs. The last two fields come from
// the independently published debian-lts-announce messages.
// https://snapshot.debian.org/archive/debian-security/
// https://lists.debian.org/debian-lts-announce/
func TestHistoricalLTSTransitions(t *testing.T) {
	now := time.Date(2026, 8, 31, 12, 0, 0, 0, time.UTC)
	image := func(rel, v string) host.KernelImage {
		return host.KernelImage{Package: "linux-image-" + rel, Release: rel, Architecture: "amd64", Version: v}
	}
	for _, tc := range []struct {
		prior, priorVersion, target, version string
		id, issued, kind                     string
		announcement, reference              string
	}{
		{"5.10.0-32-amd64", "5.10.223-1", "5.10.0-33-amd64", "5.10.226-1", "DLA-3912-1", "07 Oct 2024", "security update", "DLA-3912-1", "security"},
		{"5.10.0-33-amd64", "5.10.226-1", "5.10.0-34-amd64", "5.10.234-1", "DLA-4075-1", "01 Mar 2025", "security update", "DLA-4075-1", "security"},
		{"5.10.0-34-amd64", "5.10.234-1", "5.10.0-35-amd64", "5.10.237-1", "DLA-4178-1", "25 May 2025", "security update", "DLA-4178-1", "security"},
		{"5.10.0-35-amd64", "5.10.237-1", "5.10.0-36-amd64", "5.10.244-1", "DLA-4327-1", "13 Oct 2025", "security update", "DLA-4327-1", "security"},
		{"5.10.0-36-amd64", "5.10.244-1", "5.10.0-37-amd64", "5.10.247-1", "DLA-4404-1", "12 Dec 2025", "security update", "DLA-4404-1", "security"},
		{"5.10.0-37-amd64", "5.10.247-1", "5.10.0-38-amd64", "5.10.249-1", "DLA-4475-1", "10 Feb 2026", "security update", "DLA-4475-1", "security"},
		{"5.10.0-38-amd64", "5.10.249-1", "5.10.0-43-amd64", "5.10.251-5", "DLA-4587-1", "16 May 2026", "security update", "DLA-4587-1", "security"},
		{"5.10.0-43-amd64", "5.10.251-5", "5.10.0-44-amd64", "5.10.257-1", "DLA-4606-1", "29 May 2026", "security update", "DLA-4606-1", "security"},
		{"5.10.0-44-amd64", "5.10.257-1", "5.10.0-45-amd64", "5.10.259-1", "DLA-4664-1", "03 Jul 2026", "security update", "DLA-4664-1", "security"},
		{"5.10.0-45-amd64", "5.10.259-1", "5.10.0-46-amd64", "5.10.262-1", "DLA-4717-1", "05 Aug 2026", "security update", "DLA-4717-1", "security"},
		{"5.10.0-38-amd64", "5.10.249-1", "5.10.0-39-amd64", "5.10.251-1", "DLA-4498-1", "13 Mar 2026", "security update", "DLA-4498-1", "security"},
		{"5.10.0-39-amd64", "5.10.251-1", "5.10.0-41-amd64", "5.10.251-3", "DLA-4560-1", "02 May 2026", "security update", "DLA-4560-1", "security"},
		{"5.10.0-41-amd64", "5.10.251-3", "5.10.0-42-amd64", "5.10.251-4", "DLA-4572-1", "08 May 2026", "security update", "DLA-4572-1", "security"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			old, fixed := image(tc.prior, tc.priorVersion), image(tc.target, tc.version)
			s := Snapshot{AsOf: now, Expires: now.Add(24 * time.Hour)}
			if tc.id != "" {
				f := KernelFix{Image: fixed, FixedSourceVersion: tc.version, BuiltUsing: "linux (= " + tc.version + ")", Predecessors: []host.KernelImage{old}}
				s.Notices = []Notice{{ID: tc.id, Distribution: "debian", Release: "11", Channel: "debian-lts", Source: "linux", KernelFixes: []KernelFix{f},
					DebianLTS: &DebianLTSRecord{Suite: "bullseye", Kind: tc.kind, FixedVersion: tc.version, Issued: tc.issued}}}
			}
			p := &u.AgentPackageUpdateMeta{Manager: "apt", Supported: true, InventoryHash: "sha256:" + strings.Repeat("a", 64), CheckedAt: now, ObservedAt: now, APTRefreshMarkerAt: now.Add(-time.Hour)}
			a := &u.AgentData{Platform: "linux", OSName: "debian", OSVersion: "11.11", Architecture: "amd64", AgentVersion: "dev", APTCheckState: "enabled", PackageUpdates: p}
			r := &u.Resource{Type: u.ResourceTypeAgent, Status: u.StatusOnline, Agent: a}
			check := func(running string, installed bool, state ReleaseComparison, images ...host.KernelImage) {
				t.Helper()
				p.KernelInventory = &host.KernelInventory{Images: images}
				a.KernelVersion = running
				got := s.ClassifyKernels(r, now)
				if tc.reference != "security" {
					if len(got) > 0 {
						t.Fatalf("unconfirmed finding: %+v", got)
					}
					return
				}
				if len(got) != 1 || got[0].Advisory != tc.announcement || got[0].Published != fixed || got[0].Installed != installed || got[0].RunningRelease != state {
					t.Fatalf("running %s, got %+v, expected %s", running, got, tc.announcement)
				}
			}
			check(old.Release, false, ReleaseDiffers, old)
			check(old.Release, true, ReleaseDiffers, old, fixed)
			check(fixed.Release, true, ReleaseMatches, fixed)
			check("", true, ReleaseUnknown, fixed)
			p.KernelInventory = nil
			if s.ClassifyKernels(r, now) != nil {
				t.Fatal("inventory revoked")
			}
			p.KernelInventory = &host.KernelInventory{Images: []host.KernelImage{fixed}}
			a.APTCheckState = "disabled"
			if s.ClassifyKernels(r, now) != nil {
				t.Fatal("APT revoked")
			}
			a.APTCheckState = "enabled"
			p.APTRefreshMarkerAt = now.Add(-25 * time.Hour)
			if s.ClassifyKernels(r, now) != nil {
				t.Fatal("expired metadata")
			}
			later := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
			p.CheckedAt, p.ObservedAt, p.APTRefreshMarkerAt = later, later, later
			if s.ClassifyKernels(r, later) != nil {
				t.Fatal("historical replay after LTS ended")
			}
		})
	}
}
