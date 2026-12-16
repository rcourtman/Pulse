//go:build !release

package softwareupdates

import (
	"regexp"
	"slices"
	"strings"
	"time"

	deb "github.com/knqyf263/go-deb-version"
	u "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	host "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// KernelFix is one reviewed, signed amd64 image from a distribution security
// archive. FixedSourceVersion comes from the source advisory. BuiltUsing comes
// from the binary index. Ubuntu additionally names the binary in the USN.
// Predecessors are explicit same-series builds, not a CVE affected range.
type KernelFix struct {
	Image              host.KernelImage
	FixedSourceVersion string
	BuiltUsing         string
	Predecessors       []host.KernelImage
}

type ReleaseComparison string

const (
	ReleaseUnknown ReleaseComparison = "unknown"
	ReleaseMatches ReleaseComparison = "matches"
	ReleaseDiffers ReleaseComparison = "differs"
)

// KernelFinding identifies a published build. It says nothing about APT
// availability, effective runtime patching, vulnerability or reboot need.
type KernelFinding struct {
	Advisory       string
	Published      host.KernelImage
	Installed      bool
	RunningRelease ReleaseComparison
}

var (
	bookworm = regexp.MustCompile(`^12(\.[0-9]+)?$`)
	jammy    = regexp.MustCompile(`^22\.04(\.[0-9]+)?$`)
	dsa      = regexp.MustCompile(`^DSA-[0-9]+-[0-9]+$`)
	usn      = regexp.MustCompile(`^USN-[0-9]+-[0-9]+$`)
	// Only the standard generic and Debian amd64 tracks are reviewed.
	// In particular, HWE, cloud, OEM, real-time and PVE are not aliases.
	series = map[string]*regexp.Regexp{
		"12":    regexp.MustCompile(`^6\.1\.[0-9]+(?:-[0-9]+|\+deb12(?:\.[0-9]+)?)-amd64$`),
		"13":    regexp.MustCompile(`^6\.12\.[0-9]+(?:-[0-9]+|\+deb13(?:\.[0-9]+)?)-amd64$`),
		"22.04": regexp.MustCompile(`^5\.15\.0-[0-9]+-generic$`),
		"24.04": regexp.MustCompile(`^6\.8\.0-[0-9]+-generic$`),
	}
)

func kernelRelease(a *u.AgentData) string {
	switch {
	case a.OSName == "debian" && bookworm.MatchString(a.OSVersion):
		return "12"
	case a.OSName == "ubuntu" && jammy.MatchString(a.OSVersion):
		return "22.04"
	}
	return supportedRelease(a)
}

func reviewedImage(i host.KernelImage, track *regexp.Regexp) bool {
	if i.Architecture != "amd64" || i.Package != "linux-image-"+i.Release || !track.MatchString(i.Release) {
		return false
	}
	return !(&host.KernelInventory{Images: []host.KernelImage{i}}).Validated().Unverified
}

func (f KernelFix) valid(track *regexp.Regexp) bool {
	fixed, err := deb.NewVersion(f.Image.Version)
	if err != nil || !reviewedImage(f.Image, track) || f.Image.Version != f.FixedSourceVersion ||
		f.BuiltUsing != "linux (= "+f.FixedSourceVersion+")" {
		return false
	}
	for _, prior := range f.Predecessors {
		v, err := deb.NewVersion(prior.Version)
		if err != nil || !reviewedImage(prior, track) || !v.LessThan(fixed) {
			return false
		}
	}
	return true
}

// An old fallback beside an unreviewed or superseding image is insufficient
// evidence for a predecessor transition.
func (f KernelFix) follows(images []host.KernelImage, track *regexp.Regexp) bool {
	found := false
	for _, i := range images {
		if !track.MatchString(i.Release) {
			continue
		}
		if !slices.Contains(f.Predecessors, i) {
			return false
		}
		found = true
	}
	return found
}

// ClassifyKernels consumes the current server projection only. Ingestion
// requires Report.AllowsKernelInventory before populating KernelInventory.
// Never reconstruct a missing permission from the running release or APT.
// No previous result survives a new evaluation.
func (s Snapshot) ClassifyKernels(r *u.Resource, now time.Time) []KernelFinding {
	a := s.observation(r, now)
	if a == nil || strings.HasSuffix(a.KernelVersion, "-pve") {
		return nil
	}
	release := kernelRelease(a)
	track := series[release]
	inv := a.PackageUpdates.KernelInventory.Validated()
	if track == nil || inv == nil || inv.Unverified {
		return nil
	}
	runningKnown := false
	for _, i := range inv.Images {
		if i.Architecture != "amd64" || strings.HasSuffix(i.Release, "-pve") {
			return nil
		}
		runningKnown = runningKnown || a.KernelVersion == i.Release
	}

	var results []KernelFinding
	// A build claimed by competing notice records needs review. Do not
	// choose whichever arrived first or count a duplicate twice.
	seen := make(map[host.KernelImage]bool)
	for _, n := range s.Notices {
		if n.Distribution != a.OSName || n.Release != release || n.Channel != "standard" ||
			n.Withdrawn || n.Source != "linux" ||
			(a.OSName == "debian" && !dsa.MatchString(n.ID)) ||
			(a.OSName == "ubuntu" && !usn.MatchString(n.ID)) {
			continue
		}
		for _, f := range n.KernelFixes {
			if !f.valid(track) {
				continue
			}
			if seen[f.Image] {
				return nil
			}
			seen[f.Image] = true
			installed := slices.Contains(inv.Images, f.Image)
			if !installed && !f.follows(inv.Images, track) {
				continue
			}
			running := ReleaseUnknown
			if runningKnown {
				running = ReleaseDiffers
				if a.KernelVersion == f.Image.Release {
					running = ReleaseMatches
				}
			}
			results = append(results, KernelFinding{Advisory: n.ID, Published: f.Image, Installed: installed, RunningRelease: running})
		}
	}
	return results
}
