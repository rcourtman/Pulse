//go:build !release

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	pdb "github.com/rcourtman/pulse-go-rewrite/pkg/db"
)

// This private database is separate from Pulse storage. Never create missing
// state on import or read. A fresh installation needs an explicit trust pin
// and a minimum acceptable generation from outside the publication.
type catalogueStore struct {
	db  *sql.DB
	key ed25519.PublicKey
	now func() time.Time
}

func openCatalogue(path string, key ed25519.PublicKey) (*catalogueStore, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("invalid state file or trusted key")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=rw&_txlock=immediate&_pragma=busy_timeout(5000)"}
	db, err := pdb.OpenSQLite(uri.String())
	if err != nil {
		return nil, err
	}
	return &catalogueStore{db: db, key: bytes.Clone(key), now: time.Now}, nil
}

// A completed commit already closed the transaction. On an interrupted
// write, preserve both the original error and any failure to undo it.
func rollbackCatalogue(tx *sql.Tx, failure *error) {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		*failure = errors.Join(*failure, fmt.Errorf("roll back catalogue transaction: %w", err))
	}
}

func initializeCatalogue(path string, key ed25519.PublicKey, release string, minimum int64) (err error) {
	if !supportedSeries(release) || minimum < 1 || len(key) != ed25519.PublicKeySize || bytes.Equal(key, make([]byte, ed25519.PublicKeySize)) {
		return errors.New("specify a trusted key, supported release and positive minimum generation")
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	s, err := openCatalogue(path, key)
	if err != nil {
		return err
	}
	defer s.db.Close()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer rollbackCatalogue(tx, &err)
	_, err = tx.Exec(`CREATE TABLE catalogue (
		id INTEGER PRIMARY KEY CHECK(id=1), pin BLOB NOT NULL, release TEXT NOT NULL,
		minimum INTEGER NOT NULL, observed TEXT NOT NULL, generation INTEGER NOT NULL,
		digest BLOB, payload BLOB, signature BLOB
	) STRICT`)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO catalogue VALUES(1,?,?,?,?,0,NULL,NULL,NULL)", key, release, minimum, time.Time{}.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	return tx.Commit()
}

type signedFile struct {
	body, signature []byte
}

// Every lookup and import takes the same immediate transaction. Record time
// even on expiry, so a clock reset cannot resurrect an expired generation.
// Only the public catalogue and verification state are stored, never results.
func (s *catalogueStore) current(candidate *signedFile) (result publication, checked time.Time, err error) {
	var empty publication
	tx, err := s.db.Begin()
	if err != nil {
		return empty, time.Time{}, err
	}
	defer rollbackCatalogue(tx, &err)
	now := s.now().UTC()
	var pin, digest, body, sig []byte
	var release, observed string
	var minimum, generation int64
	err = tx.QueryRow(`SELECT pin,release,minimum,observed,generation,digest,payload,signature
		FROM catalogue WHERE id=1 AND length(pin)=32 AND
		(generation=0 AND digest IS NULL AND payload IS NULL AND signature IS NULL OR
		generation>=minimum AND length(digest)=32 AND length(payload) BETWEEN 1 AND ? AND length(signature)=64)`, maxCatalogueSize).
		Scan(&pin, &release, &minimum, &observed, &generation, &digest, &body, &sig)
	if err != nil {
		return empty, now, fmt.Errorf("read trusted state: %w", err)
	}
	last, err := time.Parse(time.RFC3339Nano, observed)
	if err != nil || minimum < 1 || !supportedSeries(release) || !bytes.Equal(pin, s.key) {
		return empty, now, errors.New("invalid state or mismatched public key")
	}
	if now.Before(last) {
		return empty, now, errClock
	}
	var old publication
	if generation != 0 {
		sum := sha256.Sum256(body)
		old, err = verifyPublication(s.key, body, sig, release)
		if err != nil || old.Generation != generation || !bytes.Equal(digest, sum[:]) || old.Issued.After(last) {
			return empty, now, errors.New("stored catalogue failed verification")
		}
	}
	if _, err = tx.Exec("UPDATE catalogue SET observed=? WHERE id=1", now.Format(time.RFC3339Nano)); err != nil {
		return empty, now, err
	}
	active, decision := selectPublication(s.key, release, minimum, old, body, candidate, now)
	if decision == nil && active.Generation != generation {
		sum := sha256.Sum256(candidate.body)
		if _, err = tx.Exec("UPDATE catalogue SET generation=?,digest=?,payload=?,signature=? WHERE id=1",
			active.Generation, sum[:], candidate.body, candidate.signature); err != nil {
			return empty, now, err
		}
	}
	if err = tx.Commit(); err != nil {
		return empty, now, err
	}
	if decision != nil {
		return empty, now, decision
	}
	return active, now, nil
}

func selectPublication(key ed25519.PublicKey, release string, minimum int64, old publication, body []byte, candidate *signedFile, now time.Time) (publication, error) {
	active := old
	if candidate != nil {
		p, err := verifyPublication(key, candidate.body, candidate.signature, release)
		if err != nil {
			return publication{}, err
		}
		if p.Generation < minimum {
			return publication{}, errRollback
		}
		if !bytes.Equal(candidate.body, body) {
			if err := p.supersedes(old); err != nil {
				return publication{}, err
			}
		}
		active = p
	}
	if active.Generation == 0 {
		return publication{}, errEmpty
	}
	if now.Before(active.Issued) {
		return publication{}, errors.New("catalogue issued in the future")
	}
	if !now.Before(active.deadline()) {
		return publication{}, errExpired
	}
	return active, nil
}
