//go:build !release

package main

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources/softwareupdates"
	host "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestCatalogueSpecimensKeepOneRelease(t *testing.T) {
	for _, tc := range []struct{ release, id string }{
		{"12", "DLA-4991-1"}, {"13", "DSA-6688-1"}, {"22.04", "USN-6686-1"}, {"24.04", "USN-7383-1"},
	} {
		p := specimen(tc.release)
		found := false
		for _, n := range p.Notices {
			if n.Release != tc.release || !reviewed(n, p.Checked) {
				t.Fatalf("unexpected record %s for %s", n.ID, tc.release)
			}
			if n.ID == tc.id {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing %s from %s", tc.id, tc.release)
		}
	}
}

func TestReviewedSigningRebuildHistory(t *testing.T) {
	s := kernelSnapshot()
	now := s.AsOf.Add(time.Hour)
	r := kernelExamples(now)[2]
	for _, tc := range []struct{ release, version, id string }{
		{"6.8.0-55-generic", "6.8.0-55.57", "USN-7383-1"},
		{"6.8.0-57-generic", "6.8.0-57.59", "USN-7449-1"},
	} {
		r.Agent.KernelVersion = tc.release
		r.Agent.PackageUpdates.KernelInventory.Images = []host.KernelImage{image(tc.release, tc.version)}
		got := s.ClassifyKernels(&r, now)
		if len(got) != 1 || got[0].Installed || got[0].Advisory != tc.id || got[0].RunningRelease != softwareupdates.ReleaseDiffers {
			t.Fatal(tc.id, got)
		}
	}
	// Same release string as the signed image. Neither revision guessing
	// nor an inference from a running release is permitted.
	r.Agent.KernelVersion = "6.8.0-56-generic"
	r.Agent.PackageUpdates.KernelInventory.Images = []host.KernelImage{image(r.Agent.KernelVersion, "6.8.0-56.58")}
	if got := s.ClassifyKernels(&r, now); got != nil {
		t.Fatal(got)
	}
}

func TestBookwormKernelHistory(t *testing.T) {
	s := kernelSnapshot()
	r := kernelExamples(s.AsOf)[3]
	r.Agent.OSVersion = "12.13"
	for _, tc := range []struct{ release, version, installed, successor string }{
		{"6.1.0-36-amd64", "6.1.139-1", "", ""},
		{"6.1.0-49-amd64", "6.1.174-1", "", "DLA-4665-1"},
		{"6.1.0-50-amd64", "6.1.176-1", "DLA-4665-1", "DLA-4688-1"},
		{"6.1.0-51-amd64", "6.1.177-1", "DLA-4688-1", "DLA-4720-1"},
		{"6.1.0-52-amd64", "6.1.180-1", "DLA-4720-1", "DLA-4777-1"},
		{"6.1.0-53-amd64", "6.1.187-1", "DLA-4777-1", "DLA-4841-1"},
		{"6.1.0-54-amd64", "6.1.190-1", "DLA-4841-1", "DLA-4906-1"},
		{"6.1.0-55-amd64", "6.1.192-1", "DLA-4906-1", ""},
		{"6.1.0-56-amd64", "6.1.192-2", "", "DLA-4942-1"},
		{"6.1.0-57-amd64", "6.1.192-3", "DLA-4942-1", "DLA-4974-1"},
		{"6.1.0-58-amd64", "6.1.194-1", "DLA-4974-1", "DLA-4991-1"},
		{"6.1.0-59-amd64", "6.1.195-1", "DLA-4991-1", ""},
	} {
		r.Agent.KernelVersion = tc.release
		r.Agent.PackageUpdates.KernelInventory.Images = []host.KernelImage{image(tc.release, tc.version)}
		want := map[bool]string{true: tc.installed, false: tc.successor}
		for _, f := range s.ClassifyKernels(&r, s.AsOf) {
			if f.Advisory != want[f.Installed] || (f.RunningRelease == softwareupdates.ReleaseMatches) != f.Installed {
				t.Fatalf("%s unexpected finding %+v", tc.release, f)
			}
			delete(want, f.Installed)
		}
		if want[true] != "" || want[false] != "" {
			t.Fatalf("%s missing findings %v", tc.release, want)
		}
	}
}

func TestLTSRequiresSourceEvidence(t *testing.T) {
	for name, mutate := range map[string]func(*softwareupdates.Notice){
		"bare identifier":   func(n *softwareupdates.Notice) { n.DebianLTS = nil },
		"regression":        func(n *softwareupdates.Notice) { n.DebianLTS.Kind = "regression update" },
		"unknown kind":      func(n *softwareupdates.Notice) { n.DebianLTS.Kind = "" },
		"wrong suite":       func(n *softwareupdates.Notice) { n.DebianLTS.Suite = "bullseye" },
		"wrong source":      func(n *softwareupdates.Notice) { n.Source = "linux-6.12" },
		"wrong channel":     func(n *softwareupdates.Notice) { n.Channel = "standard" },
		"wrong family":      func(n *softwareupdates.Notice) { n.ID = "DSA-4991-1" },
		"broken ID":         func(n *softwareupdates.Notice) { n.ID = "DLA-4991" },
		"future":            func(n *softwareupdates.Notice) { n.DebianLTS.Issued = "17 Dec 2026" },
		"undated":           func(n *softwareupdates.Notice) { n.DebianLTS.Issued = "" },
		"withdrawn":         func(n *softwareupdates.Notice) { n.Withdrawn = true },
		"different version": func(n *softwareupdates.Notice) { n.DebianLTS.FixedVersion = "6.1.194-1" },
		"unverified build":  func(n *softwareupdates.Notice) { n.KernelFixes[0].BuiltUsing = "" },
	} {
		t.Run(name, func(t *testing.T) {
			s := kernelSnapshot()
			r := kernelExamples(s.AsOf)[3]
			for i := range s.Notices {
				if s.Notices[i].ID == "DLA-4991-1" {
					mutate(&s.Notices[i])
				}
			}
			if got := s.ClassifyKernels(&r, s.AsOf); got != nil {
				t.Fatal(got)
			}
		})
	}
}

func TestSnapshotBoundaries(t *testing.T) {
	s := snapshot()
	for _, now := range []time.Time{s.AsOf.Add(-time.Second), s.Expires} {
		if kernelSnapshot().ClassifyKernels(&kernelExamples(now)[0], now) != nil {
			t.Fatal("expired kernel snapshot")
		}
		report := examples(now)[0]
		if s.Classify(&report, now) != nil {
			t.Fatal("snapshot used outside review window")
		}
	}
	now := s.AsOf
	report := examples(now)[1]
	report.Agent.OSVersion = "24.04.5"
	if r := s.Classify(&report, now); r == nil || r.MatchedPackages != 2 {
		t.Fatal("point release did not match")
	}
	for _, tc := range []string{"withdrawn", "ESM", "missing source", "other release", "other distribution", "no binary mapping"} {
		t.Run(tc, func(t *testing.T) {
			changed := snapshot()
			n := &changed.Notices[1]
			switch tc {
			case "withdrawn":
				n.Withdrawn = true
			case "ESM":
				n.Channel = "esm"
			case "missing source":
				n.Source = ""
			case "other release":
				n.Release = "22.04"
			case "other distribution":
				n.Distribution = "debian"
			case "no binary mapping":
				n.Binaries = nil
			}
			got := changed.Classify(&report, now)
			if got == nil || len(got.ByAdvisory) != 0 || got.Unclassified != 3 {
				t.Fatalf("unexpected classification %+v", got)
			}
		})
	}
}

func TestDistinctNoticesAndWithdrawals(t *testing.T) {
	s := snapshot()
	now := s.AsOf
	report := examples(now)[0]
	second := s.Notices[0]
	second.ID = "another-notice"
	s.Notices = append(s.Notices, second)
	got := s.Classify(&report, now)
	if got == nil || len(got.ByAdvisory) != 2 || got.MatchedPackages != 2 {
		t.Fatalf("double counted packages %+v", got)
	}
	second.Withdrawn = true
	s.Notices = append(s.Notices, second)
	if s.Classify(&report, now) != nil {
		t.Fatal("conflicting revisions should invalidate the snapshot")
	}
}
