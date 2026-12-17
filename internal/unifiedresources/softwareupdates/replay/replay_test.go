//go:build !release

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	u "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources/softwareupdates"
)

func TestReviewOnlyCommand(t *testing.T) {
	a, b := reviewFixture(2)
	dir := t.TempDir()
	write := func(name string, v any) string {
		p := filepath.Join(dir, name)
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	d := firstReview(t, a, b)
	args := []string{"review", "-proposals", write("proposals", a), "-evidence", write("evidence", b), "-decisions", write("decisions", []decision{d})}
	var out bytes.Buffer
	if err := runReplay(args, &out); err != nil {
		t.Fatal(err)
	}
	var got []reviewReport
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got) != 2 || got[1].Counts.Carried != 1 || got[1].Items[0].ID != "USN-9466-1" {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err := runReplay(append(args[:5:5], "-queue"), &out); err != nil || !bytes.Contains(out.Bytes(), []byte("1 pending")) || !bytes.Contains(out.Bytes(), []byte(d.Fingerprint)) || !bytes.Contains(out.Bytes(), []byte("3.0.13-0ubuntu3.12 → 3.0.13-0ubuntu3.18")) {
		t.Fatal(err, out.String())
	}
	for _, extra := range []string{"-state", "-signature", "-key"} {
		out.Reset()
		if err := runReplay(append(args, extra, filepath.Join(dir, "forbidden")), &out); err == nil || out.Len() != 0 {
			t.Fatal(extra)
		}
	}
	if err := os.WriteFile(args[2], []byte(`[{"Release":"12","Release":"13"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runReplay(args, &out); err == nil || out.Len() != 0 {
		t.Fatal("ambiguous evidence")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 3 {
		t.Fatal(entries, err)
	}
}

func TestOfflineReplay(t *testing.T) {
	s := snapshot()
	now := s.AsOf.Add(14 * time.Hour)
	reports := examples(now)
	want := []*softwareupdates.Result{
		{ByAdvisory: map[string][]string{"DSA-6714-1": {"login.defs", "passwd"}}, MatchedPackages: 2},
		{ByAdvisory: map[string][]string{"USN-8625-1": {"libssl3t64", "openssl"}}, MatchedPackages: 2, Unclassified: 1},
		nil,
	}
	for i := range reports {
		got := s.Classify(&reports[i], now)
		if !reflect.DeepEqual(got, want[i]) {
			t.Errorf("%s got %+v, want %+v", reports[i].Name, got, want[i])
		}
	}
}

func TestConsentAndEvidence(t *testing.T) {
	now := snapshot().AsOf.Add(time.Hour)
	for name, change := range map[string]func(*u.Resource){
		"no agent":         func(r *u.Resource) { r.Agent = nil },
		"unknown consent":  func(r *u.Resource) { r.Agent.APTCheckState = "" },
		"legacy automatic": func(r *u.Resource) { r.Agent.APTCheckState = "automatic" },
		"upgrade":          func(r *u.Resource) { r.Agent.APTCheckState = "disabled-after-upgrade" },
		"unsupported":      func(r *u.Resource) { r.Agent.APTCheckState = "unsupported" },
		"release agent":    func(r *u.Resource) { r.Agent.AgentVersion = "v6.11.0" },
		"stale agent":      func(r *u.Resource) { r.Agent.Stale = true },
		"offline":          func(r *u.Resource) { r.Status = u.StatusOffline },
		"stale health":     func(r *u.Resource) { r.Health = &u.ResourceHealth{Verdict: u.HealthStale} },
		"stale delivery": func(r *u.Resource) {
			r.SourceStatus = map[u.DataSource]u.SourceStatus{u.SourceAgent: {Status: "stale"}}
		},
		"conflicting identity": func(r *u.Resource) { r.Agent.IdentityConflict = &models.HostIdentityConflict{} },
		"other architecture":   func(r *u.Resource) { r.Agent.Architecture = "arm64" },
		"wrong OS":             func(r *u.Resource) { r.Agent.OSName = "ubuntu" },
		"different release":    func(r *u.Resource) { r.Agent.OSVersion = "12.9" },
		"unknown release":      func(r *u.Resource) { r.Agent.OSVersion = "13-custom" },
		"Proxmox counts":       func(r *u.Resource) { r.Proxmox = &u.ProxmoxData{PendingUpdates: 2} },
		"missing report":       func(r *u.Resource) { r.Agent.PackageUpdates = nil },
		"missing hash":         func(r *u.Resource) { r.Agent.PackageUpdates.InventoryHash = "" },
		"failed simulation":    func(r *u.Resource) { r.Agent.PackageUpdates.Error = "failed" },
		"not supported":        func(r *u.Resource) { r.Agent.PackageUpdates.Supported = false },
		"not APT":              func(r *u.Resource) { r.Agent.PackageUpdates.Manager = "rpm" },
		"future":               func(r *u.Resource) { r.Agent.PackageUpdates.CheckedAt = now.Add(time.Minute) },
		"expired check": func(r *u.Resource) {
			r.Agent.PackageUpdates.CheckedAt = now.Add(-u.HostPackageUpdateFreshness - time.Second)
		},
		"no observation":          func(r *u.Resource) { r.Agent.PackageUpdates.ObservedAt = time.Time{} },
		"no marker":               func(r *u.Resource) { r.Agent.PackageUpdates.APTRefreshMarkerAt = time.Time{} },
		"marker after simulation": func(r *u.Resource) { r.Agent.PackageUpdates.APTRefreshMarkerAt = now },
		"old marker":              func(r *u.Resource) { r.Agent.PackageUpdates.APTRefreshMarkerAt = now.Add(-24*time.Hour - time.Second) },
		"incomplete scan":         func(r *u.Resource) { r.Agent.PackageUpdates.APTMetadataIssue = "incomplete" },
		"impossible count":        func(r *u.Resource) { r.Agent.PackageUpdates.PendingCount = 1 },
		"duplicate proposal":      func(r *u.Resource) { p := r.Agent.PackageUpdates.Packages; p[1] = p[0] },
	} {
		t.Run(name, func(t *testing.T) {
			r := examples(now)[0]
			change(&r)
			if got := snapshot().Classify(&r, now); got != nil {
				t.Fatalf("expected no classification, got %+v", got)
			}
			r = kernelExamples(now)[1]
			r.Agent.PackageUpdates.Packages = examples(now)[0].Agent.PackageUpdates.Packages
			r.Agent.PackageUpdates.PendingCount = 2
			change(&r)
			if got := kernelSnapshot().ClassifyKernels(&r, now); got != nil {
				t.Fatal(got)
			}
		})
	}
}

func TestKernelExamples(t *testing.T) {
	s := kernelSnapshot()
	now := s.AsOf.Add(time.Hour)
	want := []struct {
		id        string
		installed bool
		running   softwareupdates.ReleaseComparison
	}{
		{"DSA-6688-1", false, softwareupdates.ReleaseDiffers},
		{"DSA-6688-1", true, softwareupdates.ReleaseDiffers},
		{"USN-9768-1", true, softwareupdates.ReleaseMatches},
		{"DLA-4991-1", true, softwareupdates.ReleaseMatches},
		{"USN-7383-1", true, softwareupdates.ReleaseMatches},
		{}, {},
		{"USN-6686-1", true, softwareupdates.ReleaseMatches},
	}
	examples := kernelExamples(now)
	if len(examples) != len(want) {
		t.Fatal("unexpected replay sample count")
	}
	for i, r := range examples {
		got := s.ClassifyKernels(&r, now)
		w := want[i]
		if w.id == "" {
			if got != nil {
				t.Fatal(r.Name, got)
			}
			continue
		}
		if len(got) != 1 || got[0].Advisory != w.id || got[0].Installed != w.installed || got[0].RunningRelease != w.running {
			t.Fatal(r.Name, got)
		}
		out := s.Classify(&r, now)
		if r.Agent.OSVersion == "12" || r.Agent.OSVersion == "22.04" {
			if out != nil {
				t.Fatal("kernel evidence must stay separate from package support")
			}
		} else if out == nil || out.MatchedPackages != 0 || len(out.ByAdvisory) != 0 {
			t.Fatal(out)
		}
	}
}

func TestRevocationAndDestinations(t *testing.T) {
	s := snapshot()
	now := s.AsOf.Add(time.Hour)
	primary := examples(now)[0]
	observer := examples(now)[0]
	result := s.Classify(&primary, now)
	if result == nil || result.MatchedPackages != 2 {
		t.Fatal("missing baseline")
	}
	// Model delivery to two independently authorised destinations. The
	// revoked facet deliberately retains old inventory to catch cache reuse.
	primary.Agent.APTCheckState = "disabled"
	if s.Classify(&primary, now) != nil {
		t.Fatal("revoked inventory disclosed")
	}
	if !reflect.DeepEqual(s.Classify(&observer, now), result) {
		t.Fatal("unrelated destination changed")
	}
	observer.Agent.APTCheckState = "disabled"
	if s.Classify(&observer, now) != nil {
		t.Fatal("revoked observer still sees matches")
	}
}

func TestWithholdAmbiguousVersions(t *testing.T) {
	s := snapshot()
	now := s.AsOf.Add(time.Hour)
	for _, tc := range []struct{ name, pkg, installed, candidate string }{
		{"private build", "openssl", "3.0.13-0ubuntu3.11+local1", "3.0.13-0ubuntu3.12"},
		{"repacked", "openssl", "3.0.13-0ubuntu3.11", "3.0.13-0ubuntu3.12+local1"},
		{"superseding", "openssl", "3.0.13-0ubuntu3.11", "3.0.13-0ubuntu3.13"},
		{"ESM", "openssl", "3.0.13-0ubuntu3.11", "3.0.13-0ubuntu3.12+esm1"},
		{"PVE rebuild", "openssl", "3.0.13-0ubuntu3.11", "3.0.13-0ubuntu3.12+pve1"},
		{"already fixed", "openssl", "3.0.13-0ubuntu3.12", "3.0.13-0ubuntu3.12"},
		{"missing version", "openssl", "", "3.0.13-0ubuntu3.12"},
		{"unmapped binary", "libssl-doc", "3.0.13-0ubuntu3.11", "3.0.13-0ubuntu3.12"},
		{"multiarch", "openssl:i386", "3.0.13-0ubuntu3.11", "3.0.13-0ubuntu3.12"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := examples(now)[1]
			p := r.Agent.PackageUpdates
			p.PendingCount = 1
			p.Packages = []u.AgentPackageUpdate{{Name: tc.pkg, InstalledVersion: tc.installed, AvailableVersion: tc.candidate}}
			got := s.Classify(&r, now)
			if got == nil || got.Unclassified != 1 || got.MatchedPackages != 0 || len(got.ByAdvisory) != 0 {
				t.Fatalf("unexpected match %+v", got)
			}
		})
	}
}

func TestCoverage(t *testing.T) {
	s := snapshot()
	now := s.AsOf.Add(time.Hour)
	r := examples(now)[0]
	p := r.Agent.PackageUpdates
	// A held package absent from the simulation must never be inferred.
	p.Packages = p.Packages[:1]
	for len(p.Packages) < 200 {
		p.Packages = append(p.Packages, u.AgentPackageUpdate{Name: fmt.Sprintf("other-%d", len(p.Packages))})
	}
	p.PendingCount = 213
	got := s.Classify(&r, now)
	if got == nil || got.MatchedPackages != 1 || got.Unclassified != 199 || got.Omitted != 13 || !reflect.DeepEqual(got.ByAdvisory["DSA-6714-1"], []string{"login.defs"}) {
		t.Fatalf("coverage %+v", got)
	}
	p.Packages = nil
	p.PendingCount = 0
	if got := s.Classify(&r, now); got == nil || len(got.ByAdvisory) > 0 || got.MatchedPackages != 0 {
		t.Fatal("empty simulation implied a fix")
	}
}
