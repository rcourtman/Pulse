//go:build !release

package main

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	sw "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources/softwareupdates"
)

// A pair of externally prepared observations for one series at a replay
// instant. The two collectors supply independent advisory record digests.
// This simulation has no signing, publication or catalogue store interface.
type reviewCycle struct {
	Release                   string
	At, Checked, Archive      time.Time
	ValidUntil                *time.Time
	IndexSHA256, PolicySHA256 string
	Complete                  bool
	Records                   []reviewRecord
}

type reviewRecord struct {
	sw.PackageReview
	// An explicit vendor correction for the same source in this series.
	// Revision suffixes alone do not establish supersession.
	Replaces string
}

type decision struct {
	At                                    time.Time
	Fingerprint, Reviewer, Reason, Action string
	Until                                 time.Time
}

type reviewKey struct{ ID, Source string }

type reviewRow struct {
	reviewKey
	State, Reason string
	Since         time.Time
	Fingerprint   string        `json:",omitempty"`
	Decision      *decision     `json:",omitempty"`
	Proposal      *reviewRecord `json:",omitempty"`
	Evidence      *reviewRecord `json:",omitempty"`
}

type reviewCounts struct {
	Pending, Held, Reviewed, Rejected, Carried int
}

type reviewReport struct {
	Counts               reviewCounts
	Release              string
	At, EvidenceDeadline time.Time
	Problem              string
	Items                []reviewRow
}

func reviewInput(path string, dest any) error {
	raw, err := readLocal(path, 16<<20)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, dest); err != nil {
		return err
	}
	// Follow the catalogue's single encoding rule, permitting whitespace.
	// Unknown, duplicated, missing and case-folded fields cannot disappear.
	var compact bytes.Buffer
	encoded, err := json.Marshal(dest)
	if err != nil || json.Compact(&compact, raw) != nil || !bytes.Equal(encoded, compact.Bytes()) {
		return errors.New("expected review JSON in schema order")
	}
	return nil
}

func reviewCommand(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("replay review", flag.ContinueOnError)
	a := flags.String("proposals", "", "proposed package history")
	b := flags.String("evidence", "", "independently reconstructed history")
	d := flags.String("decisions", "", "optional simulated decisions")
	queue := flags.Bool("queue", false, "show the latest unresolved claims only")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *a == "" || *b == "" || *a == *b {
		return errors.New("specify separate -proposals and -evidence files")
	}
	var proposals, evidence []reviewCycle
	var decisions []decision
	if err := reviewInput(*a, &proposals); err != nil {
		return fmt.Errorf("proposals: %w", err)
	}
	if err := reviewInput(*b, &evidence); err != nil {
		return fmt.Errorf("evidence: %w", err)
	}
	if *d != "" {
		if err := reviewInput(*d, &decisions); err != nil {
			return fmt.Errorf("decisions: %w", err)
		}
	}
	reports, err := reviewHistory(proposals, evidence, decisions)
	if err != nil {
		return err
	}
	if *queue {
		return writeQueue(out, reports[len(reports)-1])
	}
	return json.NewEncoder(out).Encode(reports)
}

// The complete report retains both reconstructions. Group the shorter
// work list by advisory without conflating different source decisions.
func writeQueue(out io.Writer, r reviewReport) error {
	var buf strings.Builder
	fmt.Fprintf(&buf, "Offline simulation · %s · %s\n%d pending · %d held · %d reviewed · %d rejected\n", r.Release, r.At.UTC().Format(time.RFC3339), r.Counts.Pending, r.Counts.Held, r.Counts.Reviewed, r.Counts.Rejected)
	if r.Problem != "" {
		fmt.Fprintln(&buf, r.Problem)
	}
	var id string
	for _, row := range r.Items {
		if row.State != "pending" && row.State != "held" {
			continue
		}
		if row.ID != id {
			id = row.ID
			fmt.Fprintf(&buf, "\n%q\n", id)
		}
		fmt.Fprintf(&buf, "  %q · %s since %s", row.Source, row.State, row.Since.UTC().Format(time.RFC3339))
		if row.State == "held" {
			fmt.Fprintf(&buf, " · %s\n", row.Reason)
			continue
		}
		fmt.Fprintf(&buf, " · %s\n", row.Fingerprint)
		for _, build := range row.Proposal.Builds {
			var versions []string
			for _, v := range build.Previous {
				versions = append(versions, v.Version)
			}
			fmt.Fprintf(&buf, "    %s (%s) · %s → %s\n", build.Target.Name, build.Target.Architecture, strings.Join(versions, ", "), build.Target.Version)
		}
	}
	_, err := io.WriteString(out, buf.String())
	return err
}

func digestOK(s string) bool {
	v, err := hex.DecodeString(s)
	return err == nil && len(v) == sha256.Size && strings.Trim(s, "0") != "" && s == strings.ToLower(s)
}

// sameOptionalTime compares optional timestamps by instant. Evidence files
// carry RFC3339 offsets as written, so the same Valid-Until instant can arrive
// in different locations; reflect.DeepEqual would treat those as different.
func sameOptionalTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func (c reviewCycle) window() (time.Time, error) {
	if !supportedSeries(c.Release) || c.At.IsZero() || c.Checked.IsZero() || c.Archive.IsZero() || c.Checked.After(c.At) || c.Archive.After(c.At) ||
		!digestOK(c.IndexSHA256) || !digestOK(c.PolicySHA256) || (c.ValidUntil == nil && (c.Release == "12" || c.Release == "13")) {
		return time.Time{}, errors.New("invalid release, clock or evidence metadata")
	}
	p := publication{Checked: c.Checked, Archive: c.Archive, ValidUntil: c.ValidUntil, Expires: c.At.Add(maxEvidenceAge)}
	return p.deadline(), nil
}

func (c reviewCycle) index() (map[reviewKey]*reviewRecord, error) {
	records := map[reviewKey]*reviewRecord{}
	for i := range c.Records {
		r := &c.Records[i]
		key := reviewKey{r.ID, r.Source}
		if r.ID == "" || len(r.ID) > 64 || r.Source == "" || len(r.Source) > 128 || records[key] != nil || r.Replaces == r.ID {
			return nil, errors.New("invalid or duplicate advisory and source")
		}
		records[key] = r
	}
	return records, nil
}

// Keep all fields affecting the decision, including historical provenance.
// Only the current index digest may change without changing a claim. Each
// cycle must first reconcile that digest against both sets of actual rows.
func normalizeReview(r reviewRecord) reviewRecord {
	r.Builds = slices.Clone(r.Builds)
	for i := range r.Builds {
		b := &r.Builds[i]
		b.Target.IndexSHA256 = ""
		b.Previous = slices.Clone(b.Previous)
		slices.SortFunc(b.Previous, func(a, b sw.ArchivePackage) int { return cmp.Compare(a.Version, b.Version) })
	}
	slices.SortFunc(r.Builds, func(a, b sw.PackageBuild) int { return cmp.Compare(a.Target.Name, b.Target.Name) })
	return r
}

func compareReview(p, e *reviewRecord, a, b reviewCycle) (string, string) {
	if p != nil && p.Withdrawn || e != nil && e.Withdrawn {
		return "", "withdrawal"
	}
	if p == nil && e == nil {
		return "", "missing from both histories"
	}
	if p == nil {
		return "", "missing proposal"
	}
	if e == nil {
		return "", "missing independent evidence"
	}
	if p.AdvisorySHA256 == e.AdvisorySHA256 {
		return "", "same advisory evidence"
	}
	if p.Kind != "security update" || e.Kind != "security update" {
		return "", "check advisory type"
	}
	for _, pair := range []struct {
		r *reviewRecord
		c reviewCycle
	}{{p, a}, {e, b}} {
		if _, ok := pair.r.Bind(pair.c.Release, pair.c.Checked); !ok || pair.r.Builds[0].Target.IndexSHA256 != pair.c.IndexSHA256 {
			return "", "unverified package transition"
		}
	}
	left, right := normalizeReview(*p), normalizeReview(*e)
	proof := right.AdvisorySHA256
	right.AdvisorySHA256 = left.AdvisorySHA256
	if !reflect.DeepEqual(left, right) {
		return "", "conflicting transitions"
	}
	encoded, err := json.Marshal(struct {
		Domain, Release, Policy, Evidence string
		Claim                             reviewRecord
	}{"pulse-review-simulation-v1", a.Release, a.PolicySHA256, proof, left})
	if err != nil {
		return "", "invalid claim encoding"
	}
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:]), ""
}

type selection struct {
	instant     time.Time
	fingerprint string
}

func (row reviewRow) evaluate(a, b reviewCycle, old reviewRow, problem string, replaced bool, pending map[selection]*decision) reviewRow {
	row.Since = a.At
	switch {
	case replaced:
		row.Reason = "superseded"
	case problem != "":
		row.Reason = problem
	default:
		row.Fingerprint, row.Reason = compareReview(row.Proposal, row.Evidence, a, b)
	}
	if row.Reason != "" {
		row.State = "held"
		if row.Reason == old.Reason {
			row.Since = old.Since
		}
	} else {
		row.State = "pending"
		if old.Fingerprint == row.Fingerprint {
			row.Since = old.Since
			if old.Decision != nil {
				if a.At.Before(old.Decision.Until) {
					row.Decision = old.Decision
				} else {
					row.Since = old.Decision.Until
				}
			}
		}
		dk := selection{a.At.UTC(), row.Fingerprint}
		if d := pending[dk]; d != nil {
			row.Decision = d
			delete(pending, dk)
		}
		if row.Decision != nil {
			row.State = "reviewed"
			if row.Decision.Action == "reject" {
				row.State = "rejected"
			}
		}
	}

	return row
}

// Replay from scratch. Only an explicit decision on this exact cycle can
// resolve a pending claim. A hold breaks continuity even if the same bytes
// reappear. A rejected or expired decision can never turn into acceptance.
func reviewHistory(proposals, evidence []reviewCycle, decisions []decision) ([]reviewReport, error) {
	if len(proposals) == 0 || len(proposals) != len(evidence) || len(proposals) > 366 {
		return nil, errors.New("expected paired review cycles")
	}
	pending := map[selection]*decision{}
	for i := range decisions {
		d := &decisions[i]
		k := selection{d.At.UTC(), d.Fingerprint}
		if pending[k] != nil || len(d.Reviewer) > 128 || len(d.Reason) > 512 || strings.TrimSpace(d.Reviewer) == "" || strings.TrimSpace(d.Reason) == "" || !d.At.Before(d.Until) || (d.Action != "accept" && d.Action != "reject") {
			return nil, errors.New("invalid or duplicate simulated decision")
		}
		pending[k] = d
	}
	prior := map[reviewKey]reviewRow{}
	replaced := map[reviewKey]bool{}
	total := 0
	var results []reviewReport
	for i, a := range proposals {
		b := evidence[i]
		if a.Release != proposals[0].Release || a.Release != b.Release || !a.At.Equal(b.At) {
			return nil, errors.New("unpaired review scope or time")
		}
		for _, history := range [][]reviewCycle{proposals, evidence} {
			if i > 0 {
				c, prev := history[i], history[i-1]
				if !c.At.After(prev.At) || c.Checked.Before(prev.Checked) || c.Archive.Before(prev.Archive) ||
					c.Archive.Equal(prev.Archive) && (c.IndexSHA256 != prev.IndexSHA256 || !sameOptionalTime(c.ValidUntil, prev.ValidUntil)) {
					return nil, errRollback
				}
			}
		}
		end, err := a.window()
		if err != nil {
			return nil, err
		}
		other, err := b.window()
		if err != nil {
			return nil, err
		}
		if other.Before(end) {
			end = other
		}
		report := reviewReport{Release: a.Release, At: a.At, EvidenceDeadline: end, Items: []reviewRow{}}
		switch {
		case !a.Complete || !b.Complete:
			report.Problem = "incomplete reconciliation"
		case !a.At.Before(end):
			report.Problem = "expired evidence"
		case a.PolicySHA256 != b.PolicySHA256 || a.IndexSHA256 != b.IndexSHA256 || !a.Archive.Equal(b.Archive) || !sameOptionalTime(a.ValidUntil, b.ValidUntil):
			report.Problem = "archive or policy mismatch"
		}
		left, err := a.index()
		if err != nil {
			return nil, err
		}
		right, err := b.index()
		if err != nil {
			return nil, err
		}
		keys := map[reviewKey]bool{}
		for k := range prior {
			keys[k] = true
		}
		for _, records := range []map[reviewKey]*reviewRecord{left, right} {
			for k, r := range records {
				keys[k] = true
				if r.Replaces != "" {
					replaced[reviewKey{r.Replaces, r.Source}] = true
				}
			}
		}
		total += len(keys)
		if len(keys) > 4096 || total > 50000 {
			return nil, errors.New("review history exceeds claim limit")
		}
		order := slices.SortedFunc(maps.Keys(keys), func(x, y reviewKey) int { return cmp.Or(cmp.Compare(x.ID, y.ID), cmp.Compare(x.Source, y.Source)) })
		for _, k := range order {
			old := prior[k]
			pair := reviewRow{reviewKey: k, Proposal: left[k], Evidence: right[k]}
			row := pair.evaluate(a, b, old, report.Problem, replaced[k], pending)
			switch row.State {
			case "held":
				report.Counts.Held++
			case "pending":
				report.Counts.Pending++
			case "reviewed":
				report.Counts.Reviewed++
			case "rejected":
				report.Counts.Rejected++
			}
			if row.Decision != nil && row.Decision == old.Decision {
				report.Counts.Carried++
			}
			prior[k] = row
			report.Items = append(report.Items, row)
		}
		results = append(results, report)
	}
	if len(pending) > 0 {
		return nil, errors.New("decision does not match a reviewable claim at that time")
	}
	return results, nil
}
