//go:build !release

package softwareupdates

import (
	"reflect"
	"slices"
	"strings"
	"time"

	host "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// The trust boundary is the reviewed offline snapshot in kernel_data.go.
// A Notice can select a record but cannot supply evidence for its own ID.
type kernelAdvisoryKey struct {
	release, id string
}

type kernelPublication struct {
	issued, sourceVersion string
	// Debian names the source. A USN must additionally name the binary.
	packageName, binaryVersion string
}

type kernelBinaryKey struct {
	release, packageName, version string
}

type kernelEvidence struct {
	image         host.KernelImage
	sourceVersion string
	issued        time.Time
}

// Join the two frozen inputs once. A source-only record is usable only
// when it resolves to one standard signed image on the reviewed track.
func bindKernelEvidence(key kernelAdvisoryKey, pub kernelPublication, archive map[kernelBinaryKey]string) (kernelEvidence, bool) {
	issued, err := time.Parse(time.DateOnly, pub.issued)
	track := series[key.release]
	if err != nil || track == nil || pub.sourceVersion == "" {
		return kernelEvidence{}, false
	}
	ubuntu := key.release == "22.04" || key.release == "24.04"
	if ubuntu {
		if !usn.MatchString(key.id) || pub.packageName == "" || pub.binaryVersion == "" {
			return kernelEvidence{}, false
		}
	} else if pub.packageName != "" || pub.binaryVersion != "" ||
		!(dsa.MatchString(key.id) && key.release != "11" || dla.MatchString(key.id) && key.release != "13") {
		return kernelEvidence{}, false
	}

	var image host.KernelImage
	for binary, builtUsing := range archive {
		if binary.release != key.release || builtUsing != pub.sourceVersion {
			continue
		}
		if ubuntu && (binary.packageName != pub.packageName || binary.version != pub.binaryVersion) {
			continue
		}
		if image.Package != "" {
			return kernelEvidence{}, false
		}
		image = host.KernelImage{Package: binary.packageName, Version: binary.version, Architecture: "amd64",
			Release: strings.TrimPrefix(binary.packageName, "linux-image-")}
	}
	if !reviewedImage(image, track) || (!ubuntu && image.Version != pub.sourceVersion) {
		return kernelEvidence{}, false
	}
	return kernelEvidence{image, pub.sourceVersion, issued}, true
}

var kernelEvidenceByID = func() map[kernelAdvisoryKey]kernelEvidence {
	index := make(map[kernelAdvisoryKey]kernelEvidence, len(kernelAdvisories))
	for key, pub := range kernelAdvisories {
		if evidence, ok := bindKernelEvidence(key, pub, kernelArchive); ok {
			index[key] = evidence
		}
	}
	return index
}()

// ReviewedKernelRecord checks a complete candidate against both frozen inputs.
// A publication must already exist at the advisory reconciliation time.
func ReviewedKernelRecord(n Notice, checked time.Time) bool {
	if len(n.KernelFixes) != 1 {
		return false
	}
	e, ok := kernelEvidenceByID[kernelAdvisoryKey{n.Release, n.ID}]
	if !ok || e.issued.After(checked) {
		return false
	}
	known, ok := ReviewedKernelNotice(n.Release, n.ID, n.KernelFixes[0].Predecessors...)
	return ok && reflect.DeepEqual(n, known)
}

// ReviewedKernelNotice returns a detached copy for a development replay.
// The caller selects explicit earlier images. No version range is inferred.
func ReviewedKernelNotice(release, id string, predecessors ...host.KernelImage) (Notice, bool) {
	e, ok := kernelEvidenceByID[kernelAdvisoryKey{release, id}]
	if !ok {
		return Notice{}, false
	}
	f := KernelFix{
		Image: e.image, FixedSourceVersion: e.sourceVersion, BuiltUsing: "linux (= " + e.sourceVersion + ")",
		Predecessors: slices.Clone(predecessors),
	}
	if !e.accepts(f, release) {
		return Notice{}, false
	}
	n := Notice{ID: id, Distribution: "debian", Release: release, Channel: "standard", Source: "linux", KernelFixes: []KernelFix{f}}
	if usn.MatchString(id) {
		n.Distribution = "ubuntu"
	} else if dla.MatchString(id) {
		suite := "bookworm"
		if release == "11" {
			suite = "bullseye"
		}
		n.Channel = "debian-lts"
		n.DebianLTS = &DebianLTSRecord{Suite: suite, Kind: "security update", FixedVersion: e.sourceVersion, Issued: e.issued.Format("02 Jan 2006")}
	}
	return n, true
}
