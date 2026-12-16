//go:build !release

// Package softwareupdates compares an authorised APT observation with a
// reviewed, offline snapshot. Only the development replay imports it.
package softwareupdates

import (
	"regexp"
	"slices"
	"time"

	deb "github.com/knqyf263/go-deb-version"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// Snapshot is a bounded set of published transitions, not a vulnerability
// database. The replay clock must fall within the snapshot's review window.
type Snapshot struct {
	AsOf, Expires time.Time
	Notices       []Notice
}

// Notice maps a vendor's source release to specific binary builds. Never
// substitute a source version for a missing binary version.
type Notice struct {
	ID, Distribution, Release, Source, Channel string
	Withdrawn                                  bool
	Binaries                                   []BinaryFix
}

type BinaryFix struct {
	Name, Fixed string
	// Only reviewed predecessors in this distribution branch qualify. An
	// arbitrary lower version could be a private rebuild or a different stream.
	From []string
}

// Result belongs to one observation only. A missing match never indicates
// that the machine is secure. Omitted packages have no version evidence.
type Result struct {
	ByAdvisory      map[string][]string
	MatchedPackages int
	Unclassified    int
	Omitted         int
}

var (
	debian13 = regexp.MustCompile(`^13(\.[0-9]+)?$`)
	noble    = regexp.MustCompile(`^24\.04(\.[0-9]+)?$`)
)

func supportedRelease(a *unifiedresources.AgentData) string {
	switch {
	case a.OSName == "debian" && debian13.MatchString(a.OSVersion):
		return "13"
	case a.OSName == "ubuntu" && noble.MatchString(a.OSVersion):
		return "24.04"
	}
	return ""
}

// Classify is stateless. The caller supplies the current authorised resource
// at each evaluation, including after a permission change. A nil result
// withholds all details, even counts from a previously enabled report.
func (s Snapshot) Classify(r *unifiedresources.Resource, now time.Time) *Result {
	if !agentshost.DevelopmentAPTMetadata || r == nil || r.Type != unifiedresources.ResourceTypeAgent || r.Proxmox != nil {
		return nil
	}
	a := r.Agent
	if a == nil || a.APTCheckState != "enabled" ||
		a.AgentVersion != "dev" || a.Platform != "linux" || a.IdentityConflict != nil || a.Stale ||
		r.Status != unifiedresources.StatusOnline || r.Health != nil && r.Health.Verdict == unifiedresources.HealthStale {
		return nil
	}
	if delivery, ok := r.SourceStatus[unifiedresources.SourceAgent]; ok && (delivery.Status != "online" || delivery.Error != "") {
		return nil
	}
	// Only the two reviewed amd64 distribution branches are represented.
	// A Proxmox summary alone cannot identify a Debian binary or its origin.
	release := supportedRelease(a)
	if release == "" || (a.Architecture != "amd64" && a.Architecture != "x86_64") ||
		s.AsOf.IsZero() || now.Before(s.AsOf) || !now.Before(s.Expires) || len(s.Notices) == 0 {
		return nil
	}
	p := a.PackageUpdates
	if !unifiedresources.HostPackageUpdateTelemetryFresh(p, now) || !p.Supported ||
		p.Manager != "apt" || p.Error != "" || !unifiedresources.ValidHostAPTDigest(p.InventoryHash) ||
		p.CheckedAt.After(now) || p.ObservedAt.After(now) || p.APTMetadataIssue != "" ||
		p.APTRefreshMarkerAt.IsZero() || p.APTRefreshMarkerAt.After(p.CheckedAt) ||
		now.Sub(p.APTRefreshMarkerAt) > 24*time.Hour || p.PendingCount < len(p.Packages) || len(p.Packages) > 200 {
		return nil
	}
	// Duplicate IDs might be conflicting revisions or withdrawals. A
	// snapshot must contain a single current record for each notice.
	ids := make(map[string]bool)
	for _, n := range s.Notices {
		if n.ID == "" || ids[n.ID] {
			return nil
		}
		ids[n.ID] = true
	}
	result := &Result{ByAdvisory: make(map[string][]string), Omitted: p.PendingCount - len(p.Packages)}
	seen := make(map[string]bool)
	for _, pkg := range p.Packages {
		if pkg.Name == "" || seen[pkg.Name] {
			return nil
		}
		seen[pkg.Name] = true
		matched := false
		for _, n := range s.Notices {
			if n.Distribution != a.OSName || n.Release != release || !n.matches(pkg) {
				continue
			}
			result.ByAdvisory[n.ID] = append(result.ByAdvisory[n.ID], pkg.Name)
			matched = true
		}
		if matched {
			result.MatchedPackages++
		} else {
			result.Unclassified++
		}
	}
	return result
}

func (n Notice) matches(p unifiedresources.AgentPackageUpdate) bool {
	if n.Withdrawn || n.Channel != "standard" || n.Source == "" {
		return false
	}
	for _, b := range n.Binaries {
		if b.Name != p.Name || b.Fixed != p.AvailableVersion || !slices.Contains(b.From, p.InstalledVersion) {
			continue
		}
		installed, err := deb.NewVersion(p.InstalledVersion)
		if err != nil {
			return false
		}
		fixed, err := deb.NewVersion(b.Fixed)
		return err == nil && installed.LessThan(fixed)
	}
	return false
}
