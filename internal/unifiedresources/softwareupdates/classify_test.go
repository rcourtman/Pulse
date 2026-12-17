//go:build !release

package softwareupdates

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestReviewedPackageEvidence(t *testing.T) {
	checked := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	review := func() PackageReview {
		target := ArchivePackage{Suite: "bookworm-security", Name: "passwd", Architecture: "amd64", Source: "shadow", SourceVersion: "1:4.13.1+dfsg1-0+deb12u1", Version: "1:4.13.1+dfsg1-0+deb12u1", IndexSHA256: strings.Repeat("a", 64)}
		prev := target
		prev.Suite, prev.IndexSHA256 = "bookworm", strings.Repeat("b", 64)
		prev.Version = "1:4.13+dfsg1-1+deb12u2"
		prev.SourceVersion = prev.Version
		return PackageReview{ID: "DLA-4990-1", Suite: "bookworm", Kind: "security update", Published: "2026-12-15", Source: "shadow", FixedSource: target.Version,
			AdvisorySHA256: strings.Repeat("c", 64), Builds: []PackageBuild{{Target: target, Previous: []ArchivePackage{prev}}}}
	}
	n, ok := review().Bind("12", checked)
	proposal := unifiedresources.AgentPackageUpdate{Name: "passwd", InstalledVersion: "1:4.13+dfsg1-1+deb12u2", AvailableVersion: "1:4.13.1+dfsg1-0+deb12u1"}
	if !ok || !n.matches(proposal) || n.DebianLTS == nil || n.DebianLTS.Issued != "15 Dec 2026" {
		t.Fatal(n)
	}
	n.reviewedPackage = false
	if n.matches(proposal) {
		t.Fatal("unreviewed DLA")
	}
	for name, mutate := range map[string]func(*PackageReview){
		"wrong suite":       func(r *PackageReview) { r.Suite = "trixie" },
		"wrong family":      func(r *PackageReview) { r.ID = "DSA-4990-1" },
		"reserved kernel":   func(r *PackageReview) { r.ID = "DLA-4991-1" },
		"regression":        func(r *PackageReview) { r.Kind = "regression update" },
		"later publication": func(r *PackageReview) { r.Published = "2026-12-18" },
		"no provenance":     func(r *PackageReview) { r.AdvisorySHA256 = "" },
		"wrong source":      func(r *PackageReview) { r.Source = "passwd" },
		"unsigned scope":    func(r *PackageReview) { r.Builds[0].Target.Suite = "bookworm-updates" },
		"rebuild":           func(r *PackageReview) { r.Builds[0].Target.SourceVersion += "1" },
		"kernel": func(r *PackageReview) {
			r.Builds[0].Target.Name = "linux-image-amd64"
			r.Builds[0].Previous[0].Name = "linux-image-amd64"
		},
		"duplicate": func(r *PackageReview) { r.Builds = append(r.Builds, r.Builds[0]) },
		"architecture": func(r *PackageReview) {
			r.Builds[0].Target.Architecture = "arm64"
			r.Builds[0].Previous[0].Architecture = "arm64"
		},
		"no earlier build":  func(r *PackageReview) { r.Builds[0].Previous = nil },
		"unrelated history": func(r *PackageReview) { r.Builds[0].Previous[0].Source = "passwd" },
		"same index":        func(r *PackageReview) { r.Builds[0].Previous[0].IndexSHA256 = r.Builds[0].Target.IndexSHA256 },
		"other release":     func(r *PackageReview) { r.Builds[0].Previous[0].Suite = "trixie" },
		"padded version": func(r *PackageReview) {
			v := &r.Builds[0].Previous[0]
			v.Version += " "
			v.SourceVersion = v.Version
		},
		"downgrade": func(r *PackageReview) { v := &r.Builds[0].Previous[0]; v.Version = "2:1"; v.SourceVersion = v.Version },
	} {
		r := review()
		mutate(&r)
		if _, ok := r.Bind("12", checked); ok {
			t.Error(name)
		}
	}
}

func TestLTSRecordsStayOutOfPackageMatches(t *testing.T) {
	// Even a malformed import carrying a non-kernel binary under the
	// standard channel cannot turn a DLA into a pending package count.
	n := Notice{
		ID: "DLA-4991-1", Source: "linux", Channel: "standard",
		DebianLTS: &DebianLTSRecord{Suite: "bookworm", Kind: "security update", FixedVersion: "6.1.195-1", Issued: "16 Dec 2026"},
		Binaries:  []BinaryFix{{Name: "linux-libc-dev", From: []string{"6.1.194-1"}, Fixed: "6.1.195-1"}},
	}
	p := unifiedresources.AgentPackageUpdate{Name: "linux-libc-dev", InstalledVersion: "6.1.194-1", AvailableVersion: "6.1.195-1"}
	if n.matches(p) {
		t.Fatal("LTS record counted as a package proposal")
	}
}

func TestKernelProposalsDoNotBecomePackageFixes(t *testing.T) {
	for _, name := range []string{"linux-generic", "linux-image-generic", "linux-image-6.8.0-155-generic", "proxmox-kernel-7.0", "pve-kernel-6.8"} {
		n := Notice{Channel: "standard", Source: "linux-meta", Binaries: []BinaryFix{{Name: name, Fixed: "2", From: []string{"1"}}}}
		if n.matches(unifiedresources.AgentPackageUpdate{Name: name, InstalledVersion: "1", AvailableVersion: "2"}) {
			t.Fatal(name)
		}
	}
}

func TestBinaryVersionOrder(t *testing.T) {
	for _, tc := range []struct {
		from, fixed string
		want        bool
	}{
		{"1:4.9-1", "1:4.10-1", true},
		{"1.0~rc1-1", "1.0-1", true},
		{"2:1.0-1", "1:9.0-1", false},
		{"2.0-1", "2.0-1", false},
		{"1.0-1", "1.0~rc1-1", false},
		{"broken", "1.0-1", false},
		{"1.0-1", "broken", false},
	} {
		n := Notice{ID: "example", Source: "example", Channel: "standard", Binaries: []BinaryFix{{Name: "example-bin", From: []string{tc.from}, Fixed: tc.fixed}}}
		proposal := unifiedresources.AgentPackageUpdate{Name: "example-bin", InstalledVersion: tc.from, AvailableVersion: tc.fixed}
		if got := n.matches(proposal); got != tc.want {
			t.Errorf("upgrade %s to %s got %t", tc.from, tc.fixed, got)
		}
	}
}
