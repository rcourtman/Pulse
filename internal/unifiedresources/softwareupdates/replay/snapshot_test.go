//go:build !release

package main

import (
	"testing"
	"time"
)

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
