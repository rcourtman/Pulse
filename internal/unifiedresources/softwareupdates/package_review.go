//go:build !release

package softwareupdates

import (
	"regexp"
	"strings"
	"time"

	deb "github.com/knqyf263/go-deb-version"
)

// PackageReview holds selected fields from a vendor notice and separately
// verified archive indexes. The reviewer attests to extraction and provenance.
// Digests identify the original inputs for audit. They cannot authenticate them.
type PackageReview struct {
	ID, Suite, Kind, Published, Source, FixedSource, AdvisorySHA256 string
	Withdrawn                                                       bool
	Builds                                                          []PackageBuild
}

type PackageBuild struct {
	// Ubuntu names the fixed binary in the notice. Debian names the source.
	NamedBinary, NamedVersion string
	Target                    ArchivePackage
	Previous                  []ArchivePackage
}

type ArchivePackage struct {
	Suite, Name, Architecture, Source, SourceVersion, Version, IndexSHA256 string
}

var (
	packageName    = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{1,127}$`)
	packageVersion = regexp.MustCompile(`^([0-9]+:)?[0-9][0-9A-Za-z.+~-]{0,254}$`)
	indexDigest    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func ordinaryPackage(name string) bool {
	return packageName.MatchString(name) && name != "linux" && !strings.HasPrefix(name, "linux-") &&
		!strings.HasPrefix(name, "pve-") && !strings.HasPrefix(name, "proxmox-")
}

func validDigest(v string) bool {
	return indexDigest.MatchString(v) && strings.Trim(v, "0") != ""
}

// Bind derives the transition from the two inputs. This first experiment
// accepts only same-version source and binary builds on the main amd64 index.
func (r PackageReview) Bind(release string, checked time.Time) (Notice, bool) {
	date, err := time.Parse(time.DateOnly, r.Published)
	if err != nil || date.IsZero() || date.After(checked) || r.Kind != "security update" || !validDigest(r.AdvisorySHA256) ||
		!ordinaryPackage(r.Source) || len(r.Builds) == 0 {
		return Notice{}, false
	}
	for k := range kernelAdvisories {
		if k.id == r.ID {
			return Notice{}, false
		}
	}
	n := Notice{ID: r.ID, Release: release, Source: r.Source, Channel: "standard", Withdrawn: r.Withdrawn}
	switch {
	case release == "12" && r.Suite == "bookworm" && dla.MatchString(r.ID):
		n.Distribution, n.Channel = "debian", "debian-lts"
		n.DebianLTS = &DebianLTSRecord{Suite: r.Suite, Kind: r.Kind, FixedVersion: r.FixedSource, Issued: date.Format("02 Jan 2006")}
	case release == "13" && r.Suite == "trixie" && dsa.MatchString(r.ID):
		n.Distribution = "debian"
	case (release == "22.04" && r.Suite == "jammy" || release == "24.04" && r.Suite == "noble") && usn.MatchString(r.ID):
		n.Distribution = "ubuntu"
	default:
		return Notice{}, false
	}
	seen := make(map[string]bool)
	for _, build := range r.Builds {
		target := build.Target
		if seen[target.Name] || target.IndexSHA256 != r.Builds[0].Target.IndexSHA256 ||
			!validDigest(target.IndexSHA256) || target.Suite != r.Suite+"-security" || target.Source != r.Source ||
			target.SourceVersion != r.FixedSource || target.Version != target.SourceVersion || !ordinaryPackage(target.Name) ||
			(target.Architecture != "amd64" && target.Architecture != "all") {
			return Notice{}, false
		}
		if n.Distribution == "ubuntu" {
			if build.NamedBinary != target.Name || build.NamedVersion != target.Version {
				return Notice{}, false
			}
		} else if build.NamedBinary != "" || build.NamedVersion != "" {
			return Notice{}, false
		}
		fix, ok := build.transition(r.Suite)
		if !ok {
			return Notice{}, false
		}
		seen[target.Name] = true
		n.Binaries = append(n.Binaries, fix)
	}
	n.reviewedPackage = true
	return n, true
}

func (b PackageBuild) transition(suite string) (BinaryFix, bool) {
	t := b.Target
	if !packageVersion.MatchString(t.Version) || strings.HasSuffix(t.Version, "-") {
		return BinaryFix{}, false
	}
	fixed, err := deb.NewVersion(t.Version)
	if err != nil || len(b.Previous) == 0 {
		return BinaryFix{}, false
	}
	fix := BinaryFix{Name: t.Name, Fixed: t.Version}
	seen := make(map[string]bool)
	for _, prev := range b.Previous {
		if !packageVersion.MatchString(prev.Version) || strings.HasSuffix(prev.Version, "-") {
			return BinaryFix{}, false
		}
		v, err := deb.NewVersion(prev.Version)
		if err != nil || !v.LessThan(fixed) || seen[prev.Version] || prev.Name != t.Name || prev.Source != t.Source ||
			prev.Architecture != t.Architecture || prev.SourceVersion != prev.Version ||
			!validDigest(prev.IndexSHA256) || prev.IndexSHA256 == t.IndexSHA256 ||
			(prev.Suite != suite && prev.Suite != suite+"-security" && prev.Suite != suite+"-updates") {
			return BinaryFix{}, false
		}
		seen[prev.Version] = true
		fix.From = append(fix.From, prev.Version)
	}
	return fix, true
}
