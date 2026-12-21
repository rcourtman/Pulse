//go:build !release

package main

import (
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

// Pick earlier observed images explicitly. The advisory and archive tables
// supply the target, including signing revisions that differ from linux.
func kernelSnapshot() softwareupdates.Snapshot {
	s := snapshot()
	s.Notices = nil
	add := func(release, id string, earlier ...host.KernelImage) {
		if n, ok := softwareupdates.ReviewedKernelNotice(release, id, earlier...); ok {
			s.Notices = append(s.Notices, n)
		}
	}
	add("12", "DLA-4665-1", image("6.1.0-49-amd64", "6.1.174-1"))
	add("12", "DLA-4688-1", image("6.1.0-50-amd64", "6.1.176-1"))
	add("12", "DLA-4720-1", image("6.1.0-51-amd64", "6.1.177-1"))
	add("12", "DLA-4777-1", image("6.1.0-52-amd64", "6.1.180-1"))
	add("12", "DLA-4841-1", image("6.1.0-53-amd64", "6.1.187-1"))
	add("12", "DLA-4906-1", image("6.1.0-54-amd64", "6.1.190-1"))
	// DLA-4906-2 is a regression update. Its image is a valid predecessor.
	add("12", "DLA-4942-1", image("6.1.0-56-amd64", "6.1.192-2"))
	add("12", "DLA-4974-1", image("6.1.0-57-amd64", "6.1.192-3"))
	add("12", "DLA-4991-1", image("6.1.0-58-amd64", "6.1.194-1"))
	add("13", "DSA-6688-1", image("6.12.118+deb13-amd64", "6.12.118-1"))
	add("22.04", "USN-6686-1")
	add("24.04", "USN-9768-1", image("6.8.0-151-generic", "6.8.0-151.151"))
	add("24.04", "USN-6816-1")
	add("24.04", "USN-7383-1", image("6.8.0-55-generic", "6.8.0-55.57"))
	add("24.04", "USN-7449-1", image("6.8.0-57-generic", "6.8.0-57.59"))
	return s
}
