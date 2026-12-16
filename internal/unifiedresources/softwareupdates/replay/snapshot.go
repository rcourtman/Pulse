//go:build !release

package main

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources/softwareupdates"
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
			// https://github.com/canonical/ubuntu-security-notices/blob/main/osv/usn/USN-8625-1.json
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
