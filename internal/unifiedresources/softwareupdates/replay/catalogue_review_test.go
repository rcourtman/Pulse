//go:build !release

package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sw "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources/softwareupdates"
)

func reviewSpecimen() publication {
	p := specimen("24.04")
	p.Schema = reviewedSchema
	target := sw.ArchivePackage{Suite: "noble-security", Name: "openssl", Architecture: "amd64", Source: "openssl", SourceVersion: "3.0.13-0ubuntu3.18", Version: "3.0.13-0ubuntu3.18", IndexSHA256: strings.Repeat("a", 64)}
	prev := target
	prev.Version = "3.0.13-0ubuntu3.12"
	prev.SourceVersion = prev.Version
	prev.IndexSHA256 = strings.Repeat("b", 64)
	p.Reviews = []sw.PackageReview{{ID: "USN-9466-1", Suite: "noble", Kind: "security update", Published: "2026-12-03", Source: "openssl", FixedSource: target.Version, AdvisorySHA256: strings.Repeat("c", 64),
		Builds: []sw.PackageBuild{{NamedBinary: "openssl", NamedVersion: target.Version, Target: target, Previous: []sw.ArchivePackage{prev}}}}}
	return p
}

func approve(t *testing.T, p publication, publisher ed25519.PublicKey, reviewer ed25519.PrivateKey) publication {
	t.Helper()
	msg, err := p.approvalMessage(publisher)
	if err != nil {
		t.Fatal(err)
	}
	p.Approval = ed25519.Sign(reviewer, msg)
	return p
}

func TestCatalogueReviewRoles(t *testing.T) {
	publisher, signer := testKeys(t)
	reviewer, independent := testKeys(t)
	other, third := testKeys(t)
	pins := catalogueKeys{publisher, reviewer}
	verify := func(p publication, pins catalogueKeys, priv ed25519.PrivateKey) error {
		f := sign(t, priv, p)
		_, err := verifyPublication(pins, f.body, f.signature, p.Release)
		return err
	}
	good := approve(t, reviewSpecimen(), publisher, independent)
	if err := verify(good, pins, signer); err != nil {
		t.Fatal(err)
	}
	if verify(good, catalogueKeys{publisher: publisher}, signer) == nil || verify(specimen("24.04"), pins, signer) == nil ||
		verify(good, catalogueKeys{other, reviewer}, third) == nil || verify(good, pins, third) == nil ||
		verify(approve(t, reviewSpecimen(), publisher, signer), pins, signer) == nil {
		t.Fatal("crossed key roles or schema")
	}
	for name, change := range map[string]func(*publication){
		"missing":    func(p *publication) { p.Approval = nil },
		"retime":     func(p *publication) { p.Issued = p.Issued.Add(time.Minute) },
		"replay":     func(p *publication) { p.Generation++ },
		"expiry":     func(p *publication) { p.Expires = p.Expires.Add(-time.Minute) },
		"withdrawal": func(p *publication) { p.Reviews[0].Withdrawn = true },
		"history": func(p *publication) {
			v := &p.Reviews[0].Builds[0].Previous[0]
			v.SourceVersion = "1.0"
			v.Version = "1.0"
		},
		"drop":          func(p *publication) { p.Reviews = nil },
		"other records": func(p *publication) { p.Notices = p.Notices[1:] },
		"provenance":    func(p *publication) { p.Reviews[0].AdvisorySHA256 = strings.Repeat("f", 64) },
	} {
		p := approve(t, reviewSpecimen(), publisher, independent)
		change(&p)
		if err := verify(p, pins, signer); err == nil || !strings.Contains(err.Error(), "approval") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, change := range map[string]func(*publication){
		"missing USN binary": func(p *publication) { p.Reviews[0].Builds[0].NamedBinary = "" },
		"wrong USN version":  func(p *publication) { p.Reviews[0].Builds[0].NamedVersion += "1" },
		"duplicate ID":       func(p *publication) { p.Reviews = append(p.Reviews, p.Reviews[0]) },
		"frozen ID":          func(p *publication) { p.Notices = nil; p.Reviews[0].ID = "USN-8625-1" },
		"kernel ID":          func(p *publication) { p.Reviews[0].ID = "USN-7383-1" },
		"kernel change":      func(p *publication) { p.Notices[1].KernelFixes[0].Image.Version += "1" },
		"mixed indexes": func(p *publication) {
			r := reviewSpecimen().Reviews[0]
			r.ID = "USN-9000-1"
			r.Builds[0].Target.IndexSHA256 = strings.Repeat("d", 64)
			p.Reviews = append(p.Reviews, r)
		},
	} {
		p := reviewSpecimen()
		change(&p)
		if err := verify(approve(t, p, publisher, independent), pins, signer); err == nil {
			t.Error(name)
		}
	}
}

func TestCatalogueAdditionalPackageSeries(t *testing.T) {
	publisher, signer := testKeys(t)
	reviewer, independent := testKeys(t)
	for _, tc := range []struct {
		release, suite, id, published, previous, fixed string
	}{
		{"12", "bookworm", "DLA-4859-1", "2026-10-26", "3.0.20-1~deb12u2", "3.0.22-1~deb12u2"},
		{"13", "trixie", "DSA-6682-1", "2026-12-04", "3.5.9-1~deb13u1", "3.5.10-1~deb13u1"},
		{"22.04", "jammy", "USN-9466-1", "2026-12-03", "3.0.2-0ubuntu1.8", "3.0.2-0ubuntu1.31"},
	} {
		t.Run(tc.suite, func(t *testing.T) {
			p := specimen(tc.release)
			p.Schema, p.Notices, p.Reviews = reviewedSchema, nil, reviewSpecimen().Reviews
			r := &p.Reviews[0]
			r.ID, r.Suite, r.Published, r.FixedSource = tc.id, tc.suite, tc.published, tc.fixed
			b := &r.Builds[0]
			b.Target.Suite, b.Target.Version, b.Target.SourceVersion = tc.suite+"-security", tc.fixed, tc.fixed
			prev := &b.Previous[0]
			prev.Suite, prev.Version, prev.SourceVersion = tc.suite, tc.previous, tc.previous
			idx := 0
			if tc.suite == "jammy" {
				idx = 1
				prev.Suite = tc.suite + "-updates"
				b.NamedVersion = tc.fixed
			} else {
				b.NamedBinary, b.NamedVersion = "", ""
			}
			f := sign(t, signer, approve(t, p, publisher, independent))
			verified, err := verifyPublication(catalogueKeys{publisher, reviewer}, f.body, f.signature, tc.release)
			if err != nil {
				t.Fatal(err)
			}
			s := verified.snapshot()
			host := examples(p.Issued)[idx]
			host.Agent.OSVersion = tc.release + ".1"
			u := host.Agent.PackageUpdates
			u.PendingCount, u.Packages = 1, u.Packages[:1]
			proposal := &u.Packages[0]
			proposal.Name, proposal.InstalledVersion, proposal.AvailableVersion = "openssl", tc.previous, tc.fixed
			if got := s.Classify(&host, p.Issued); got == nil || got.MatchedPackages != 1 || len(got.ByAdvisory[tc.id]) != 1 {
				t.Fatal(got)
			}
			host.Agent.APTCheckState = ""
			if s.Classify(&host, p.Issued) != nil {
				t.Fatal("missing consent")
			}
		})
	}
}

func TestCatalogueIndependentReviewLifecycle(t *testing.T) {
	publisher, signer := testKeys(t)
	reviewer, independent := testKeys(t)
	other, _ := testKeys(t)
	keys := catalogueKeys{publisher, reviewer}
	path := filepath.Join(t.TempDir(), "state.db")
	init := func(k catalogueKeys) error {
		return catalogueCommand([]string{"init", "-state", path, "-key", hex.EncodeToString(k.publisher), "-review-key", hex.EncodeToString(k.reviewer), "-release", "24.04", "-minimum", "1"}, nil, time.Now)
	}
	if init(catalogueKeys{publisher, publisher}) == nil || init(catalogueKeys{publisher, make([]byte, 32)}) == nil {
		t.Fatal("invalid review pin")
	}
	if err := init(keys); err != nil {
		t.Fatal(err)
	}
	p := reviewSpecimen()
	now := p.Issued.Add(time.Hour)
	open := func(k catalogueKeys) *catalogueStore {
		s, err := openCatalogue(path, k)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.db.Close() })
		s.now = func() time.Time { return now }
		return s
	}
	publish := func() *signedFile { return sign(t, signer, approve(t, p, publisher, independent)) }
	s := open(keys)
	first := publish()
	if _, _, err := s.current(first); err != nil {
		t.Fatal(err)
	}
	for _, k := range []catalogueKeys{{publisher, nil}, {publisher, other}, {reviewer, publisher}} {
		if _, _, err := open(k).current(nil); err == nil {
			t.Fatal("replaced or removed pin")
		}
	}
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	s = open(keys)
	check := func(want int) {
		t.Helper()
		loaded, _, err := s.current(nil)
		if err != nil {
			t.Fatal(err)
		}
		snapshot := loaded.snapshot()
		r := examples(now)[1]
		a := r.Agent
		updates := a.PackageUpdates
		updates.Packages = updates.Packages[:1]
		updates.PendingCount = 1
		proposal := &updates.Packages[0]
		proposal.Name, proposal.InstalledVersion, proposal.AvailableVersion = "openssl", "3.0.13-0ubuntu3.12", "3.0.13-0ubuntu3.18"
		if result := snapshot.Classify(&r, now); result == nil || result.MatchedPackages != want || len(result.ByAdvisory["USN-9466-1"]) != want {
			t.Fatal(result)
		}
		proposal.InstalledVersion = "3.0.13-0ubuntu3.10"
		if result := snapshot.Classify(&r, now); result == nil || result.MatchedPackages != 0 {
			t.Fatal(result)
		}
		a.APTCheckState = "disabled"
		if snapshot.Classify(&r, now) != nil {
			t.Fatal("disclosed after withdrawal")
		}
	}
	check(1)
	p.Generation++
	p.Reviews = nil
	if _, _, err := s.current(publish()); err == nil {
		t.Fatal("dropped reviewed ID")
	}
	p.Reviews = reviewSpecimen().Reviews
	v := &p.Reviews[0].Builds[0].Previous[0]
	v.Version, v.SourceVersion = "1.1", "1.1"
	if _, _, err := s.current(publish()); err == nil {
		t.Fatal("rebound known ID")
	}
	check(1)
	p.Reviews = reviewSpecimen().Reviews
	p.Reviews[0].Withdrawn = true
	if _, _, err := s.current(publish()); err != nil {
		t.Fatal(err)
	}
	check(0)
	p.Generation++
	p.Reviews[0].Withdrawn = false
	if _, _, err := s.current(publish()); err == nil {
		t.Fatal("revived withdrawal")
	}
	if _, _, err := s.current(first); !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
	now = p.deadline()
	if _, _, err := s.current(nil); !errors.Is(err, errExpired) {
		t.Fatal(err)
	}
	// Even with a matching digest and a valid publisher signature, reads
	// reconstruct and check the independent approval before trusting history.
	p.Generation = 2
	p.Reviews[0].Withdrawn = true
	bad := sign(t, signer, p)
	sum := sha256.Sum256(bad.body)
	if _, err := s.db.Exec("UPDATE catalogue SET payload=?,signature=?,digest=?", bad.body, bad.signature, sum[:]); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.current(nil); err == nil || !strings.Contains(err.Error(), "stored catalogue failed verification") {
		t.Fatal(err)
	}
}
