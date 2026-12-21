//go:build !release

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	sw "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources/softwareupdates"
)

const (
	catalogueSchema  = "pulse-offline-advisories-v1"
	maxCatalogueSize = 1 << 20
	maxEvidenceAge   = 24 * time.Hour
)

var (
	errExpired  = errors.New("catalogue evidence expired")
	errRollback = errors.New("catalogue generation or evidence moved backwards")
	errClock    = errors.New("catalogue clock moved backwards")
	errEmpty    = errors.New("no catalogue imported")
)

// A complete, single-series publication. These times are attestations by
// the separately trusted reviewer. Import time never refreshes them.
type publication struct {
	Schema     string             `json:"schema"`
	Release    string             `json:"release"`
	Generation int64              `json:"generation"`
	Issued     time.Time          `json:"issued"`
	Expires    time.Time          `json:"expires"`
	Checked    time.Time          `json:"advisoriesChecked"`
	Archive    time.Time          `json:"archiveDate"`
	ValidUntil *time.Time         `json:"archiveValidUntil,omitempty"`
	Notices    []sw.Notice        `json:"notices"`
	Reviews    []sw.PackageReview `json:"reviews,omitempty"`
	Approval   []byte             `json:"approval,omitempty"`
	derived    []sw.Notice
}

func (p publication) deadline() time.Time {
	end := p.Expires
	if p.ValidUntil != nil && p.ValidUntil.Before(end) {
		end = *p.ValidUntil
	}
	for _, limit := range []time.Time{p.Checked.Add(maxEvidenceAge), p.Archive.Add(maxEvidenceAge)} {
		if limit.Before(end) {
			end = limit
		}
	}
	return end
}

func (p publication) snapshot() sw.Snapshot {
	s := sw.Snapshot{AsOf: p.Issued, Expires: p.deadline()}
	for _, n := range p.records() {
		if !n.Withdrawn {
			s.Notices = append(s.Notices, n)
		}
	}
	return s
}

func supportedSeries(release string) bool {
	switch release {
	case "12", "13", "22.04", "24.04":
		return true
	}
	return false
}

// Authenticate the exact bytes before decoding. Requiring the unique compact
// encoding also rejects duplicate, unknown and case-folded fields. Expired
// documents are still verified to preserve history across offline periods.
func verifyPublication(keys catalogueKeys, body, signature []byte, release string) (publication, error) {
	var p publication
	if len(body) == 0 || len(body) > maxCatalogueSize || !keys.valid() ||
		!ed25519.Verify(keys.publisher, body, signature) {
		return p, errors.New("invalid catalogue size or signature")
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return publication{}, fmt.Errorf("invalid catalogue: %w", err)
	}
	encoded, err := json.Marshal(p)
	if err != nil || !bytes.Equal(encoded, body) || !supportedSeries(release) ||
		p.Release != release || p.Generation < 1 || len(p.Notices)+len(p.Reviews) == 0 || len(p.Notices)+len(p.Reviews) > 256 {
		return publication{}, errors.New("invalid catalogue encoding, scope or generation")
	}
	if p.Issued.IsZero() || p.Checked.IsZero() || p.Archive.IsZero() || p.Checked.After(p.Issued) ||
		p.Archive.After(p.Issued) || p.Expires.After(p.Issued.Add(maxEvidenceAge)) ||
		((release == "12" || release == "13") && p.ValidUntil == nil) || !p.Issued.Before(p.deadline()) {
		return publication{}, errors.New("invalid catalogue evidence window")
	}
	if err := p.verifyReview(keys); err != nil {
		return publication{}, err
	}
	seen := make(map[string]bool)
	for _, n := range p.Notices {
		if n.Release != release || seen[n.ID] || !reviewed(n, p.Checked) {
			return publication{}, errors.New("unreviewed or duplicate advisory")
		}
		seen[n.ID] = true
	}
	for _, n := range p.derived {
		if seen[n.ID] {
			return publication{}, errors.New("duplicate reviewed advisory")
		}
		seen[n.ID] = true
	}
	return p, nil
}

// A valid signature cannot invent a package transition or join an unrelated
// kernel build to a real ID. Withdrawals retain the record they invalidate.
func reviewed(n sw.Notice, checked time.Time) bool {
	n.Withdrawn = false
	if len(n.KernelFixes) != 0 {
		return sw.ReviewedKernelRecord(n, checked)
	}
	reference := snapshot()
	if checked.Before(reference.AsOf) {
		return false
	}
	for _, known := range reference.Notices {
		if reflect.DeepEqual(n, known) {
			return true
		}
	}
	return false
}

func (p publication) supersedes(old publication) error {
	if p.Generation <= old.Generation || p.Issued.Before(old.Issued) ||
		p.Checked.Before(old.Checked) || p.Archive.Before(old.Archive) {
		return errRollback
	}
	if p.Archive.Equal(old.Archive) {
		if old.ValidUntil != nil && (p.ValidUntil == nil || p.ValidUntil.After(*old.ValidUntil)) {
			return errors.New("unchanged archive cannot extend its validity")
		}
		if p.Checked.Equal(old.Checked) && p.deadline().After(old.deadline()) {
			return errors.New("unchanged evidence cannot extend the deadline")
		}
	}
	next := make(map[string]sw.Notice, len(p.Notices))
	for _, n := range p.records() {
		next[n.ID] = n
	}
	for _, n := range old.records() {
		replacement, found := next[n.ID]
		if !found || n.Withdrawn && !replacement.Withdrawn {
			return errors.New("missing prior advisory or reinstated withdrawal")
		}
		if len(n.Binaries) > 0 {
			n.Withdrawn = replacement.Withdrawn
			if !reflect.DeepEqual(n, replacement) {
				return errors.New("changed package binding for a prior advisory")
			}
		}
	}
	return nil
}
