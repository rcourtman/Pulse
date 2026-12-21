//go:build !release

package main

import (
	"crypto/ed25519"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func testStore(t *testing.T, path string, key ed25519.PublicKey, now *time.Time) *catalogueStore {
	t.Helper()
	s, err := openCatalogue(path, catalogueKeys{publisher: key})
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return *now }
	t.Cleanup(func() { s.db.Close() })
	return s
}

func TestCatalogueLifecycle(t *testing.T) {
	key, priv := testKeys(t)
	path := filepath.Join(t.TempDir(), "state.db")
	if err := initializeCatalogue(path, catalogueKeys{publisher: key}, "24.04", 2); err != nil {
		t.Fatal(err)
	}
	p := specimen("24.04")
	now := p.Issued.Add(time.Hour)
	s := testStore(t, path, key, &now)
	check := func(f *signedFile, generation int64, want error) publication {
		t.Helper()
		got, _, err := s.current(f)
		if !errors.Is(err, want) || got.Generation != generation {
			t.Fatalf("generation %d, err %v, want %d, %v", got.Generation, err, generation, want)
		}
		return got
	}
	check(sign(t, priv, p), 0, errRollback)
	check(nil, 0, errEmpty)
	p.Generation = 2
	v2 := sign(t, priv, p)
	check(v2, 2, nil)
	now = now.Add(time.Hour)
	if !check(v2, 2, nil).deadline().Equal(p.Expires) {
		t.Fatal("import extended lifetime")
	}
	p.Notices[0].Withdrawn = true
	check(sign(t, priv, p), 0, errRollback)
	p.Generation = 3
	v3 := sign(t, priv, p)
	check(v3, 3, nil)
	check(v2, 0, errRollback)
	withdrawn := check(nil, 3, nil).snapshot()
	r := examples(now)[1]
	if got := withdrawn.Classify(&r, now); got == nil || got.MatchedPackages != 0 {
		t.Fatal("withdrawn finding", got)
	}
	p.Generation = 4
	p.Notices[0].Withdrawn = false
	if _, _, err := s.current(sign(t, priv, p)); err == nil {
		t.Fatal("revived withdrawal")
	}
	p.Notices[0].Withdrawn = true
	partial := p
	partial.Notices = partial.Notices[1:]
	if _, _, err := s.current(sign(t, priv, partial)); err == nil {
		t.Fatal("silently dropped advisory")
	}
	check(nil, 3, nil)
	now = p.Expires
	check(nil, 0, errExpired)
	check(v3, 0, errExpired)
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	s = testStore(t, path, key, &now)
	now = now.Add(-time.Minute)
	check(nil, 0, errClock)
	now = p.Expires
	check(v2, 0, errRollback)
	p.Checked, p.Archive, p.Issued = now, now, now
	p.Expires = now.Add(time.Hour)
	for i := range p.Notices {
		p.Notices[i].Withdrawn = true
	}
	active := check(sign(t, priv, p), 4, nil)
	if len(active.snapshot().Notices) != 0 {
		t.Fatal("withdrawals left active evidence")
	}
	check(nil, 4, nil)
}

func TestCatalogueRejectsStaleReplacement(t *testing.T) {
	old := specimen("24.04")
	old.Issued = old.Issued.Add(time.Hour)
	end := old.Issued.Add(time.Hour)
	old.ValidUntil = &end
	for name, change := range map[string]func(*publication){
		"older check":     func(p *publication) { p.Checked = p.Checked.Add(-time.Minute) },
		"older archive":   func(p *publication) { p.Archive = p.Archive.Add(-time.Minute) },
		"older issue":     func(p *publication) { p.Issued = p.Issued.Add(-time.Minute) },
		"removed expiry":  func(p *publication) { p.ValidUntil = nil },
		"extended expiry": func(p *publication) { p.ValidUntil = &p.Expires },
	} {
		p := old
		p.Generation++
		change(&p)
		if p.supersedes(old) == nil {
			t.Fatal(name)
		}
	}
	old.ValidUntil = nil
	old.Expires = end
	p := old
	p.Generation++
	p.Expires = p.Expires.Add(time.Hour)
	if p.supersedes(old) == nil {
		t.Fatal("renewed stale evidence")
	}
}

func TestCatalogueAtomicReplacement(t *testing.T) {
	key, priv := testKeys(t)
	path := filepath.Join(t.TempDir(), "state.db")
	if err := initializeCatalogue(path, catalogueKeys{publisher: key}, "13", 1); err != nil {
		t.Fatal(err)
	}
	p := specimen("13")
	now := p.Issued.Add(time.Hour)
	s := testStore(t, path, key, &now)
	if _, _, err := s.current(sign(t, priv, p)); err != nil {
		t.Fatal(err)
	}
	other, _ := testKeys(t)
	if _, _, err := testStore(t, path, other, &now).current(nil); err == nil {
		t.Fatal("changed pin")
	}
	if _, err := s.db.Exec("CREATE TRIGGER fail BEFORE UPDATE OF generation ON catalogue BEGIN SELECT RAISE(ABORT,'simulated interruption'); END"); err != nil {
		t.Fatal(err)
	}
	p.Generation++
	beforeFailure := now
	now = now.Add(time.Hour)
	if _, _, err := s.current(sign(t, priv, p)); err == nil {
		t.Fatal("expected write failure")
	}
	// Reopen at the last committed time. A partial clock update would now
	// reject the original, still-current document as a clock rollback.
	now = beforeFailure
	reopened := testStore(t, path, key, &now)
	if old, _, err := reopened.current(nil); err != nil || old.Generation != 1 {
		t.Fatal(old.Generation, err)
	}
	if _, err := s.db.Exec("DROP TRIGGER fail"); err != nil {
		t.Fatal(err)
	}
	// Competing signed bytes for the same new version cannot both commit.
	a := sign(t, priv, p)
	p.Notices[0].Withdrawn = true
	b := sign(t, priv, p)
	second := testStore(t, path, key, &now)
	errs := make(chan error, 2)
	for store, file := range map[*catalogueStore]*signedFile{s: a, second: b} {
		go func() { _, _, err := store.current(file); errs <- err }()
	}
	first, last := <-errs, <-errs
	if !((first == nil && errors.Is(last, errRollback)) || (last == nil && errors.Is(first, errRollback))) {
		t.Fatal(first, last)
	}
	if got, _, err := s.current(nil); err != nil || got.Generation != 2 {
		t.Fatal(got.Generation, err)
	}
	if _, err := s.db.Exec("UPDATE catalogue SET signature=zeroblob(64)"); err != nil {
		t.Fatal(err)
	}
	if got, _, err := s.current(nil); err == nil || got.Generation != 0 {
		t.Fatal("corrupt state reused")
	}
	if _, _, err := s.current(a); err == nil {
		t.Fatal("silently reset trusted history")
	}
}
