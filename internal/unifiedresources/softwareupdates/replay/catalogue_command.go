//go:build !release

package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
)

func readLocal(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, errors.New("expected a bounded, nonempty regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != info.Size() {
		return nil, errors.New("local file size changed")
	}
	return data, nil
}

// Historical unsigned example. Never re-date the frozen replay on export.
func specimen(release string) publication {
	s := snapshot()
	p := publication{Schema: catalogueSchema, Release: release, Generation: 1, Issued: s.AsOf, Checked: s.AsOf, Archive: s.AsOf, Expires: s.Expires}
	if release == "12" || release == "13" {
		end := s.Expires
		p.ValidUntil = &end
	}
	for _, n := range append(s.Notices, kernelSnapshot().Notices...) {
		if n.Release == release {
			p.Notices = append(p.Notices, n)
		}
	}
	return p
}

func catalogueCommand(args []string, out io.Writer, clock func() time.Time) error {
	flags := flag.NewFlagSet("replay "+args[0], flag.ContinueOnError)
	var path, pin, reviewer, release, file, signature string
	var minimum int64
	if args[0] != "example" {
		flags.StringVar(&path, "state", "", "private catalogue database")
		flags.StringVar(&pin, "key", "", "trusted catalogue publisher Ed25519 public key in hex")
		flags.StringVar(&reviewer, "review-key", "", "separate trusted reviewer Ed25519 public key in hex for v2")
	}
	if args[0] == "init" || args[0] == "example" {
		flags.StringVar(&release, "release", "", "distribution release")
	}
	if args[0] == "init" {
		flags.Int64Var(&minimum, "minimum", 0, "minimum generation")
	}
	if args[0] == "import" {
		flags.StringVar(&file, "file", "", "local compact JSON catalogue")
		flags.StringVar(&signature, "signature", "", "detached raw Ed25519 signature")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	switch args[0] {
	case "example":
		p := specimen(release)
		if len(p.Notices) == 0 {
			return errors.New("examples available for 12, 13, 22.04 and 24.04")
		}
		data, err := json.Marshal(p)
		if err != nil {
			return err
		}
		_, err = out.Write(data)
		return err
	case "init", "import", "check":
	default:
		return errors.New("expected init, import, check or example")
	}
	key, err := hex.DecodeString(pin)
	if err != nil || len(key) != ed25519.PublicKeySize || path == "" {
		return errors.New("specify -state and -key with a trusted Ed25519 public key")
	}
	keys := catalogueKeys{publisher: key}
	if reviewer != "" {
		keys.reviewer, err = hex.DecodeString(reviewer)
		if err != nil || !keys.valid() {
			return errors.New("specify distinct trusted publisher and reviewer public keys")
		}
	}
	if args[0] == "init" {
		return initializeCatalogue(path, keys, release, minimum)
	}
	store, err := openCatalogue(path, keys)
	if err != nil {
		return err
	}
	defer store.db.Close()
	store.now = clock
	var candidate *signedFile
	if args[0] == "import" {
		body, err := readLocal(file, maxCatalogueSize)
		if err != nil {
			return err
		}
		sig, err := readLocal(signature, ed25519.SignatureSize)
		if err != nil {
			return err
		}
		candidate = &signedFile{body, sig}
	}
	p, now, err := store.current(candidate)
	if err != nil {
		return err
	}
	s := p.snapshot()
	fmt.Fprintf(out, "Release %s · generation %d · %d active notices · expires %s\n", p.Release, p.Generation, len(s.Notices), s.Expires.UTC().Format(time.RFC3339Nano))
	if args[0] == "check" {
		fmt.Fprintln(out, "Synthetic observations only")
		for _, r := range examples(now) {
			if result := s.Classify(&r, now); result != nil && result.MatchedPackages > 0 {
				fmt.Fprintf(out, "%s · %d matched packages\n", r.Name, result.MatchedPackages)
			}
		}
		for _, r := range kernelExamples(now) {
			for _, finding := range s.ClassifyKernels(&r, now) {
				state := "published"
				if finding.Installed {
					state = "installed"
				}
				fmt.Fprintf(out, "%s · %s · %s %s · %s\n", r.Name, finding.Advisory, finding.Published.Package, finding.Published.Version, state)
			}
		}
	}
	return nil
}
