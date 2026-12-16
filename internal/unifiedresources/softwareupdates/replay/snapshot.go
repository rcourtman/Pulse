//go:build !release

package main

import (
	"fmt"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources/softwareupdates"
	host "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// Hand-normalised public evidence, frozen for this replay only. The time
// window limits the experiment, it is not a vendor statement of validity.
func snapshot() softwareupdates.Snapshot {
	date := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	return softwareupdates.Snapshot{
		AsOf: date, Expires: date.AddDate(0, 0, 1),
		Notices: []softwareupdates.Notice{
			// Debian's OVAL object names the source. Cross-check its binary builds:
			// https://security-tracker.debian.org/tracker/DSA-6714-1
			// https://packages.debian.org/source/trixie/shadow
			{
				ID: "DSA-6714-1", Distribution: "debian", Release: "13", Source: "shadow", Channel: "standard",
				Binaries: []softwareupdates.BinaryFix{
					{Name: "login.defs", From: []string{"1:4.17.4-2", "1:4.17.4-2+deb13u1"}, Fixed: "1:4.17.5-0+deb13u1"},
					{Name: "passwd", From: []string{"1:4.17.4-2", "1:4.17.4-2+deb13u1"}, Fixed: "1:4.17.5-0+deb13u1"},
				},
			},
			// Ubuntu:24.04:LTS, selected affected versions and ecosystem_specific.binaries.
			// https://github.com/canonical/ubuntu-security-notices/blob/20c8221540fcb1c195de9c70df7261016ffd4b74/osv/usn/USN-8625-1.json
			// https://ubuntu.com/security/notices/USN-8625-1
			{
				ID: "USN-8625-1", Distribution: "ubuntu", Release: "24.04", Source: "openssl", Channel: "standard",
				Binaries: []softwareupdates.BinaryFix{
					{Name: "libssl3t64", From: []string{"3.0.13-0ubuntu3.9", "3.0.13-0ubuntu3.11"}, Fixed: "3.0.13-0ubuntu3.12"},
					{Name: "openssl", From: []string{"3.0.13-0ubuntu3.9", "3.0.13-0ubuntu3.11"}, Fixed: "3.0.13-0ubuntu3.12"},
				},
			},
		},
	}
}

func image(release, version string) host.KernelImage {
	return host.KernelImage{Package: "linux-image-" + release, Version: version, Release: release, Architecture: "amd64"}
}

// The reviewed Bookworm sample has consecutive ABI numbers. Preserve
// the exact package versions independently of those numbers.
func bookwormNotice(id, issued, kind, version string, abi int, prior string) softwareupdates.Notice {
	release := func(n int) string { return fmt.Sprintf("6.1.0-%d-amd64", n) }
	return softwareupdates.Notice{
		ID: id, Distribution: "debian", Release: "12", Source: "linux", Channel: "debian-lts",
		DebianLTS: &softwareupdates.DebianLTSRecord{Suite: "bookworm", Kind: kind, FixedVersion: version, Issued: issued},
		KernelFixes: []softwareupdates.KernelFix{{
			Image: image(release(abi), version), FixedSourceVersion: version, BuiltUsing: "linux (= " + version + ")",
			Predecessors: []host.KernelImage{image(release(abi-1), prior)},
		}},
	}
}

// Frozen signed archive records, 16 December 2026. The preceding builds
// demonstrate a transition only. No affected CVE range is inferred.
func kernelSnapshot() softwareupdates.Snapshot {
	s := snapshot()
	s.Notices = []softwareupdates.Notice{
		// Debian LTS tracker records and the corresponding signed amd64
		// builds. The regression between two security fixes is a valid
		// predecessor, but does not establish a security fix of its own.
		// https://www.debian.org/lts/security/
		bookwormNotice("DLA-4665-1", "03 Jul 2026", "security update", "6.1.176-1", 50, "6.1.174-1"),
		bookwormNotice("DLA-4688-1", "18 Jul 2026", "security update", "6.1.177-1", 51, "6.1.176-1"),
		bookwormNotice("DLA-4720-1", "05 Aug 2026", "security update", "6.1.180-1", 52, "6.1.177-1"),
		bookwormNotice("DLA-4777-1", "08 Sep 2026", "security update", "6.1.187-1", 53, "6.1.180-1"),
		bookwormNotice("DLA-4841-1", "17 Oct 2026", "security update", "6.1.190-1", 54, "6.1.187-1"),
		bookwormNotice("DLA-4906-1", "15 Nov 2026", "security update", "6.1.192-1", 55, "6.1.190-1"),
		bookwormNotice("DLA-4906-2", "16 Nov 2026", "regression update", "6.1.192-2", 56, "6.1.192-1"),
		bookwormNotice("DLA-4942-1", "27 Nov 2026", "security update", "6.1.192-3", 57, "6.1.192-2"),
		bookwormNotice("DLA-4974-1", "08 Dec 2026", "security update", "6.1.194-1", 58, "6.1.192-3"),
		bookwormNotice("DLA-4991-1", "16 Dec 2026", "security update", "6.1.195-1", 59, "6.1.194-1"),
		// https://lists.debian.org/debian-security-announce/2026/msg00610.html
		{ID: "DSA-6688-1", Distribution: "debian", Release: "13", Source: "linux", Channel: "standard",
			KernelFixes: []softwareupdates.KernelFix{{
				Image:      image("6.12.121+deb13-amd64", "6.12.121-1"),
				BuiltUsing: "linux (= 6.12.121-1)", FixedSourceVersion: "6.12.121-1",
				Predecessors: []host.KernelImage{image("6.12.118+deb13-amd64", "6.12.118-1")},
			}}},
		// https://ubuntu.com/security/notices/USN-9768-1
		{ID: "USN-9768-1", Distribution: "ubuntu", Release: "24.04", Source: "linux", Channel: "standard",
			KernelFixes: []softwareupdates.KernelFix{{
				Image:      image("6.8.0-155-generic", "6.8.0-155.155"),
				BuiltUsing: "linux (= 6.8.0-155.155)", FixedSourceVersion: "6.8.0-155.155",
				Predecessors: []host.KernelImage{image("6.8.0-151-generic", "6.8.0-151.151")},
			}}},
	}
	return s
}
