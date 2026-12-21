//go:build !release

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testKeys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	key, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key, priv
}

func sign(t *testing.T, priv ed25519.PrivateKey, p publication) *signedFile {
	t.Helper()
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return &signedFile{body, ed25519.Sign(priv, body)}
}

func TestCatalogueAuthentication(t *testing.T) {
	key, priv := testKeys(t)
	other, _ := testKeys(t)
	f := sign(t, priv, specimen("24.04"))
	for name, change := range map[string]func(*publication){
		"wrong schema":            func(p *publication) { p.Schema = "other" },
		"wrong release":           func(p *publication) { p.Release = "22.04" },
		"empty":                   func(p *publication) { p.Notices = nil },
		"duplicate":               func(p *publication) { p.Notices = append(p.Notices, p.Notices[0]) },
		"misjoined kernel":        func(p *publication) { p.Notices[1].ID = "USN-6704-1" },
		"altered signing version": func(p *publication) { p.Notices[2].KernelFixes[0].Image.Version += "1" },
		"misjoined package":       func(p *publication) { p.Notices[0].ID = "USN-9999-1" },
		"forged package":          func(p *publication) { p.Notices[0].Binaries[0].Fixed = "9.0" },
		"unknown withdrawal":      func(p *publication) { p.Notices[0].Withdrawn = true; p.Notices[0].Source = "unrelated" },
		"unpublished kernel": func(p *publication) {
			p.Notices = p.Notices[1:]
			p.Checked = p.Issued.AddDate(0, -1, 0)
			p.Issued = p.Checked
			p.Expires = p.Checked.Add(time.Hour)
			p.Archive = p.Checked
		},
		"zero generation":    func(p *publication) { p.Generation = 0 },
		"invalid lifetime":   func(p *publication) { p.Expires = p.Issued },
		"excessive lifetime": func(p *publication) { p.Expires = p.Issued.Add(25 * time.Hour) },
		"future check":       func(p *publication) { p.Checked = p.Issued.Add(time.Second) },
		"future archive":     func(p *publication) { p.Archive = p.Issued.Add(time.Second) },
		"missing check":      func(p *publication) { p.Checked = time.Time{} },
		"missing archive":    func(p *publication) { p.Archive = time.Time{} },
		"expired archive":    func(p *publication) { p.ValidUntil = &p.Issued },
	} {
		t.Run(name, func(t *testing.T) {
			p := specimen("24.04")
			change(&p)
			bad := sign(t, priv, p)
			if _, err := verifyPublication(catalogueKeys{publisher: key}, bad.body, bad.signature, "24.04"); err == nil {
				t.Fatal("signed invalid record accepted")
			}
		})
	}
	for _, prefix := range []string{`{"extra":1,`, `{"generation":2,`, `{"Generation":2,`} {
		data := append([]byte(prefix), f.body[1:]...)
		if _, err := verifyPublication(catalogueKeys{publisher: key}, data, ed25519.Sign(priv, data), "24.04"); err == nil {
			t.Fatal(prefix)
		}
	}
	if _, err := verifyPublication(catalogueKeys{publisher: other}, f.body, f.signature, "24.04"); err == nil {
		t.Fatal("untrusted key")
	}
	for _, b := range [][]byte{nil, f.body[:20], append(bytes.Clone(f.body), ' '), make([]byte, maxCatalogueSize+1)} {
		if _, err := verifyPublication(catalogueKeys{publisher: key}, b, f.signature, "24.04"); err == nil {
			t.Fatal("invalid bytes")
		}
	}
	p := specimen("13")
	p.ValidUntil = nil
	bad := sign(t, priv, p)
	if _, err := verifyPublication(catalogueKeys{publisher: key}, bad.body, bad.signature, "13"); err == nil {
		t.Fatal("missing Debian expiry")
	}
}

func TestCatalogueDeadlines(t *testing.T) {
	key, priv := testKeys(t)
	for _, limit := range []string{"publication", "reconciliation", "archive", "valid-until"} {
		t.Run(limit, func(t *testing.T) {
			p := specimen("13")
			p.Issued = p.Issued.Add(23 * time.Hour)
			p.Checked, p.Archive = p.Issued, p.Issued
			p.Expires = p.Issued.Add(24 * time.Hour)
			archiveExpiry := p.Expires
			p.ValidUntil = &archiveExpiry
			cutoff := p.Issued.Add(time.Hour)
			switch limit {
			case "publication":
				p.Expires = cutoff
			case "reconciliation":
				p.Checked = p.Issued.Add(-23 * time.Hour)
			case "archive":
				p.Archive = p.Issued.Add(-23 * time.Hour)
			case "valid-until":
				p.ValidUntil = &cutoff
			}
			f := sign(t, priv, p)
			for _, now := range []time.Time{p.Issued.Add(-1), p.Issued, cutoff.Add(-1), cutoff, cutoff.Add(1)} {
				got, err := selectPublication(catalogueKeys{publisher: key}, p.Release, 1, publication{}, nil, f, now)
				want := !now.Before(p.Issued) && now.Before(cutoff)
				if (err == nil) != want || want && !got.deadline().Equal(cutoff) {
					t.Fatalf("%s: %v", now, err)
				}
			}
		})
	}
}

func TestCatalogueCommand(t *testing.T) {
	key, priv := testKeys(t)
	dir := t.TempDir()
	state := filepath.Join(dir, "catalogue #1.db")
	input, sig := filepath.Join(dir, "catalogue.json"), filepath.Join(dir, "catalogue.sig")
	now := snapshot().AsOf.Add(time.Hour)
	run := func(cmd string, args ...string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		a := append([]string{cmd, "-state", state, "-key", hex.EncodeToString(key)}, args...)
		err := catalogueCommand(a, &out, func() time.Time { return now })
		return out.String(), err
	}
	var sample bytes.Buffer
	if err := catalogueCommand([]string{"example", "-release", "24.04"}, &sample, time.Now); err != nil {
		t.Fatal(err)
	}
	body := sample.String()
	var err error
	if err = os.WriteFile(input, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	writeSig := func(data []byte) {
		if err := os.WriteFile(sig, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	apply := func() error { _, err := run("import", "-file", input, "-signature", sig); return err }
	writeSig(ed25519.Sign(priv, []byte(body)))
	if apply() == nil {
		t.Fatal("implicit trust on first use")
	}
	init := func() error { _, err := run("init", "-release", "24.04", "-minimum", "1"); return err }
	if err = init(); err != nil {
		t.Fatal(err)
	}
	if init() == nil {
		t.Fatal("overwrote state")
	}
	if _, err = run("check"); !errors.Is(err, errEmpty) {
		t.Fatal(err)
	}
	if err = apply(); err != nil {
		t.Fatal(err)
	}
	writeSig(make([]byte, 63))
	if apply() == nil {
		t.Fatal("short signature")
	}
	writeSig(make([]byte, 64))
	if apply() == nil {
		t.Fatal("invalid signature")
	}
	out, err := run("check")
	if err != nil || !strings.Contains(out, "6.8.0-56.58+1") || !strings.Contains(out, "matched packages") || strings.Contains(out, "revoked") {
		t.Fatal(out, err)
	}
	now = snapshot().Expires
	if out, err = run("check"); !errors.Is(err, errExpired) || out != "" {
		t.Fatal(out, err)
	}
	now = now.Add(-time.Minute)
	if _, err = run("check"); !errors.Is(err, errClock) {
		t.Fatal(err)
	}
	if err = os.WriteFile(input, make([]byte, maxCatalogueSize+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = readLocal(input, maxCatalogueSize); err == nil {
		t.Fatal("oversized file")
	}
}

func TestImportedCatalogueConsent(t *testing.T) {
	key, priv := testKeys(t)
	for _, release := range []string{"12", "13", "22.04", "24.04"} {
		p := specimen(release)
		f := sign(t, priv, p)
		verified, err := verifyPublication(catalogueKeys{publisher: key}, f.body, f.signature, release)
		if err != nil {
			t.Fatal(release, err)
		}
		s := verified.snapshot()
		now := s.AsOf.Add(time.Hour)
		img := s.Notices[len(s.Notices)-1].KernelFixes[0].Image
		index := 0
		if strings.Contains(release, ".") {
			index = 2
		}
		r := kernelExamples(now)[index]
		a := r.Agent
		a.OSVersion = release
		a.KernelVersion = img.Release
		inv := a.PackageUpdates.KernelInventory
		inv.Images = append(inv.Images[:0], img)
		check := func(want bool) {
			t.Helper()
			if got := s.ClassifyKernels(&r, now); (len(got) > 0) != want {
				t.Fatalf("%s: %v", release, got)
			}
		}
		check(true)
		a.PackageUpdates.KernelInventory = nil
		check(false)
		a.PackageUpdates.KernelInventory = inv
		check(true)
		a.APTCheckState = "disabled"
		check(false)
		a.APTCheckState = "enabled"
		a.AgentVersion = "6.12.0"
		check(false)
		a.AgentVersion = "dev"
		a.PackageUpdates.APTRefreshMarkerAt = now.Add(-25 * time.Hour)
		check(false)
	}
}
