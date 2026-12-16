//go:build !release

package softwareupdates

import (
	"strings"
	"testing"
	"time"

	u "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	host "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestKernelCatalogueIntegrity(t *testing.T) {
	// Pin reviewed input counts so dropping a record from both tables
	// cannot silently reduce the scope of the replay.
	if len(kernelAdvisories) != 207 || len(kernelArchive) != 268 {
		t.Fatalf("unexpected review scope: %d publications, %d images", len(kernelAdvisories), len(kernelArchive))
	}
	seen := make(map[kernelBinaryKey]string)
	for k := range kernelAdvisories {
		n, ok := ReviewedKernelNotice(k.release, k.id)
		if !ok {
			t.Fatalf("missing or ambiguous archive record for %+v", k)
		}
		issued := kernelEvidenceByID[k].issued
		if !ReviewedKernelRecord(n, issued) || ReviewedKernelRecord(n, issued.Add(-time.Second)) {
			t.Fatalf("invalid reconciliation boundary for %+v", k)
		}
		image := n.KernelFixes[0].Image
		key := kernelBinaryKey{k.release, image.Package, image.Version}
		if id, duplicate := seen[key]; duplicate {
			t.Fatalf("%s and %s claim %+v", id, k.id, key)
		}
		seen[key] = k.id
	}
}

// Pair each real advisory with every other real archive build on the
// same release. The incorrect payload is internally consistent, including
// the source reference and (where present) LTS fixed version.
func TestRejectMisjoinedKernelNotices(t *testing.T) {
	checked := 0
	for k := range kernelAdvisories {
		n, ok := ReviewedKernelNotice(k.release, k.id)
		if !ok {
			t.Fatal(k)
		}
		now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		if k.release == "11" {
			now = time.Date(2026, 8, 31, 12, 0, 0, 0, time.UTC)
		}
		s := Snapshot{AsOf: now, Expires: now.Add(time.Hour), Notices: []Notice{n}}
		correct := n.KernelFixes[0].Image
		r := kernelObservation(n, correct, now)
		if len(s.ClassifyKernels(r, now)) != 1 {
			t.Fatal("missing positive control", k)
		}
		for binary, source := range kernelArchive {
			if binary.release != k.release || (binary.packageName == correct.Package && binary.version == correct.Version) {
				continue
			}
			wrong := host.KernelImage{Package: binary.packageName, Version: binary.version,
				Release: strings.TrimPrefix(binary.packageName, "linux-image-"), Architecture: "amd64"}
			n.KernelFixes[0] = KernelFix{Image: wrong, FixedSourceVersion: source, BuiltUsing: "linux (= " + source + ")"}
			if n.DebianLTS != nil {
				n.DebianLTS.FixedVersion = source
			}
			r.Agent.KernelVersion = wrong.Release
			r.Agent.PackageUpdates.KernelInventory.Images[0] = wrong
			if got := s.ClassifyKernels(r, now); got != nil {
				t.Fatalf("%+v accepted %+v: %+v", k, binary, got)
			}
			checked++
		}
	}
	t.Logf("rejected %d incorrect advisory and build pairings", checked)
}

func TestKernelEvidenceRequiresUniqueArchiveLink(t *testing.T) {
	key := kernelAdvisoryKey{"13", "DSA-6688-1"}
	correct := kernelBinaryKey{"13", "linux-image-6.12.121+deb13-amd64", "6.12.121-1"}
	pub := kernelAdvisories[key]
	if _, ok := bindKernelEvidence(key, pub, nil); ok {
		t.Fatal("missing archive")
	}
	archive := map[kernelBinaryKey]string{correct: "6.12.118-1"}
	if _, ok := bindKernelEvidence(key, pub, archive); ok {
		t.Fatal("different Built-Using")
	}
	archive[correct] = pub.sourceVersion
	if _, ok := bindKernelEvidence(key, pub, archive); !ok {
		t.Fatal("valid Debian source rejected")
	}
	archive[kernelBinaryKey{"13", "linux-image-6.12.121+deb13.1-amd64", correct.version}] = pub.sourceVersion
	if _, ok := bindKernelEvidence(key, pub, archive); ok {
		t.Fatal("ambiguous source-only mapping")
	}
	key = kernelAdvisoryKey{"24.04", "USN-7383-1"}
	pub = kernelAdvisories[key]
	if _, ok := bindKernelEvidence(key, pub, map[kernelBinaryKey]string{{"24.04", pub.packageName, pub.sourceVersion}: pub.sourceVersion}); ok {
		t.Fatal("substitution of source version for named binary")
	}
	pub.packageName, pub.binaryVersion = "", ""
	if _, ok := bindKernelEvidence(key, pub, kernelArchive); ok {
		t.Fatal("Ubuntu notice without a named binary")
	}
}

func kernelObservation(n Notice, img host.KernelImage, now time.Time) *u.Resource {
	p := &u.AgentPackageUpdateMeta{Manager: "apt", Supported: true, InventoryHash: "sha256:" + strings.Repeat("a", 64), CheckedAt: now, ObservedAt: now, APTRefreshMarkerAt: now.Add(-time.Hour), KernelInventory: &host.KernelInventory{Images: []host.KernelImage{img}}}
	a := &u.AgentData{Platform: "linux", OSName: n.Distribution, OSVersion: n.Release, Architecture: "amd64", AgentVersion: "dev", APTCheckState: "enabled", KernelVersion: img.Release, PackageUpdates: p}
	return &u.Resource{Type: u.ResourceTypeAgent, Status: u.StatusOnline, Agent: a}
}

func TestKernelNoticeCannotCertifyItself(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ release, id, otherID string }{
		{"12", "DSA-5492-1", "DSA-5593-1"},
		{"13", "DSA-6688-1", "DSA-6652-1"},
		{"12", "DLA-4991-1", "DLA-4974-1"},
		{"22.04", "USN-6686-1", "USN-6704-1"},
		{"24.04", "USN-7383-1", "USN-7449-1"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			n, ok := ReviewedKernelNotice(tc.release, tc.id)
			if !ok {
				t.Fatal(tc.id)
			}
			other, ok := ReviewedKernelNotice(tc.release, tc.otherID)
			if !ok {
				t.Fatal(tc.otherID)
			}
			r := kernelObservation(n, n.KernelFixes[0].Image, now)
			s := Snapshot{AsOf: now, Expires: now.Add(time.Hour), Notices: []Notice{n}}
			if len(s.ClassifyKernels(r, now)) != 1 {
				t.Fatal("missing baseline")
			}
			// Swap the whole consistent payload, including any LTS metadata,
			// beneath a real but unrelated ID from the same release.
			other.ID = n.ID
			s.Notices[0] = other
			wrong := other.KernelFixes[0].Image
			r = kernelObservation(other, wrong, now)
			if got := s.ClassifyKernels(r, now); got != nil {
				t.Fatal("misjoined identity", got)
			}
			s.Notices[0] = n
			issued := kernelEvidenceByID[kernelAdvisoryKey{tc.release, tc.id}].issued
			s.AsOf = issued.Add(-time.Second)
			r = kernelObservation(n, n.KernelFixes[0].Image, now)
			if got := s.ClassifyKernels(r, now); got != nil {
				t.Fatal("future notice", got)
			}
			s.AsOf = now
			// An arbitrary but well-formed older image must not establish a transition.
			prior := n.KernelFixes[0].Image
			prior.Version = "1.0-1"
			n.KernelFixes[0].Predecessors = []host.KernelImage{prior}
			r = kernelObservation(n, prior, now)
			if got := s.ClassifyKernels(r, now); got != nil {
				t.Fatal("unreviewed predecessor", got)
			}
			n.KernelFixes[0].Image.Version = "1.0-1"
			fresh, ok := ReviewedKernelNotice(tc.release, tc.id)
			if !ok || fresh.KernelFixes[0].Image == prior || len(fresh.KernelFixes[0].Predecessors) != 0 {
				t.Fatal("caller modified frozen evidence")
			}
		})
	}
	if _, ok := ReviewedKernelNotice("12", "DLA-4906-2"); ok {
		t.Fatal("regression accepted")
	}
}

func TestUbuntuNamedSigningRebuilds(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ id, release, source, binary string }{
		{"USN-6816-1", "6.8.0-35-generic", "6.8.0-35.35", "6.8.0-35.35+1"},
		{"USN-7383-1", "6.8.0-56-generic", "6.8.0-56.58", "6.8.0-56.58+1"},
		{"USN-7449-1", "6.8.0-58-generic", "6.8.0-58.60", "6.8.0-58.60+1"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			img := host.KernelImage{Architecture: "amd64", Package: "linux-image-" + tc.release, Release: tc.release, Version: tc.binary}
			n, ok := ReviewedKernelNotice("24.04", tc.id)
			if !ok || n.KernelFixes[0].Image != img || n.KernelFixes[0].FixedSourceVersion != tc.source {
				t.Fatal(n)
			}
			r := kernelObservation(n, img, now)
			s := Snapshot{AsOf: now, Expires: now.Add(time.Hour), Notices: []Notice{n}}
			got := s.ClassifyKernels(r, now)
			if len(got) != 1 || got[0].Published != img || !got[0].Installed || got[0].RunningRelease != ReleaseMatches {
				t.Fatal(got)
			}
			for _, v := range []string{tc.source, tc.source + "+2", tc.binary + "+local"} {
				other := img
				other.Version = v
				r = kernelObservation(n, other, now)
				if s.ClassifyKernels(r, now) != nil {
					t.Fatal("release alone matched", v)
				}
				s.Notices[0].KernelFixes[0].Image = other
				if s.ClassifyKernels(r, now) != nil {
					t.Fatal("forged named binary", v)
				}
				s.Notices[0].KernelFixes[0].Image = img
			}
			r = kernelObservation(n, img, now)
			s.Notices[0].KernelFixes[0].FixedSourceVersion = tc.binary
			s.Notices[0].KernelFixes[0].BuiltUsing = "linux (= " + tc.binary + ")"
			if s.ClassifyKernels(r, now) != nil {
				t.Fatal("signed revision used as source")
			}
		})
	}
}
