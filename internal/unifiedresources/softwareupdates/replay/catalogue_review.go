//go:build !release

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"slices"

	sw "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources/softwareupdates"
)

const reviewedSchema = "pulse-offline-advisories-v2"
const approvalDomain = "pulse-offline-package-review-v1\x00"

// Both pins come from outside the file. A single pin selects the frozen v1
// format. A pair always requires both signatures, including on withdrawals.
type catalogueKeys struct {
	publisher, reviewer ed25519.PublicKey
}

func (k catalogueKeys) valid() bool {
	valid := func(key ed25519.PublicKey) bool {
		return len(key) == ed25519.PublicKeySize && len(bytes.Trim(key, "\x00")) > 0 &&
			!(key[0] == 1 && len(bytes.Trim(key[1:], "\x00")) == 0)
	}
	return valid(k.publisher) && (k.reviewer == nil || valid(k.reviewer) && !bytes.Equal(k.reviewer, k.publisher))
}

// Fixed widths distinguish the existing single pin from the ordered pair.
func (k catalogueKeys) pin() []byte {
	return slices.Concat([]byte(k.publisher), []byte(k.reviewer))
}

// Cover the entire selection, its freshness window and generation. Binding
// the publisher and a distinct domain prevents transferring an approval.
func (p publication) approvalMessage(publisher ed25519.PublicKey) ([]byte, error) {
	p.Approval = nil
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return slices.Concat([]byte(approvalDomain), []byte(publisher), b), nil
}

func (p *publication) verifyReview(k catalogueKeys) error {
	if k.reviewer == nil {
		if p.Schema != catalogueSchema || p.Reviews != nil || p.Approval != nil {
			return errors.New("expected a frozen v1 catalogue")
		}
		return nil
	}
	message, err := p.approvalMessage(k.publisher)
	if err != nil || p.Schema != reviewedSchema || !ed25519.Verify(k.reviewer, message, p.Approval) {
		return errors.New("missing or invalid independent catalogue approval")
	}
	frozen := snapshot()
	var activeIndex string
	for _, r := range p.Reviews {
		for _, n := range frozen.Notices {
			if r.ID == n.ID {
				return errors.New("cannot replace a frozen package advisory")
			}
		}
		n, ok := r.Bind(p.Release, p.Checked)
		if !ok {
			return errors.New("unverified package transition")
		}
		if !n.Withdrawn {
			digest := r.Builds[0].Target.IndexSHA256
			if activeIndex != "" && activeIndex != digest {
				return errors.New("conflicting active package indexes")
			}
			activeIndex = digest
		}
		p.derived = append(p.derived, n)
	}
	return nil
}

// Keep wire claims and derived records separate. Derived records are built
// only during verification, including on every read from the private store.
func (p publication) records() []sw.Notice {
	return slices.Concat(p.Notices, p.derived)
}
