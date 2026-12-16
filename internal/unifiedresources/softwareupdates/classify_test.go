//go:build !release

package softwareupdates

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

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
