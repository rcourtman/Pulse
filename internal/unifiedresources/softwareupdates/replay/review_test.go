//go:build !release

package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func reviewFixture(count int) ([]reviewCycle, []reviewCycle) {
	build := func(n int, proof string) reviewCycle {
		p := reviewSpecimen()
		at := p.Issued.Add(time.Duration(n) * time.Hour)
		r := reviewRecord{PackageReview: p.Reviews[0]}
		r.AdvisorySHA256 = strings.Repeat(proof, 64)
		index := strings.Repeat(string("acdef7"[n]), 64)
		r.Builds[0].Target.IndexSHA256 = index
		return reviewCycle{Release: p.Release, At: at, Checked: at, Archive: at, IndexSHA256: index, PolicySHA256: strings.Repeat("9", 64), Complete: true, Records: []reviewRecord{r}}
	}
	var a, b []reviewCycle
	for i := 0; i < count; i++ {
		a = append(a, build(i, "4"))
		b = append(b, build(i, "5"))
	}
	return a, b
}

func firstReview(t *testing.T, a, b []reviewCycle) decision {
	t.Helper()
	reports, err := reviewHistory(a[:1], b[:1], nil)
	if err != nil || reports[0].Counts.Pending != 1 {
		t.Fatal(reports, err)
	}
	row := reports[0].Items[0]
	return decision{At: a[0].At, Fingerprint: row.Fingerprint, Reviewer: "test reviewer", Reason: "replay control", Action: "accept", Until: a[0].At.Add(3 * time.Hour)}
}

func TestReviewDecisionLifetime(t *testing.T) {
	a, b := reviewFixture(4)
	d := firstReview(t, a, b)
	for _, action := range []string{"accept", "reject"} {
		d.Action = action
		reports, err := reviewHistory(a, b, []decision{d})
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"accept": "reviewed", "reject": "rejected"}[action]
		for i, r := range reports {
			if i == 3 {
				if r.Counts.Pending != 1 || r.Items[0].Decision != nil || !r.Items[0].Since.Equal(d.Until) {
					t.Fatal("approval expired", r)
				}
			} else if r.Items[0].State != want || (r.Counts.Carried > 0) != (i > 0) {
				t.Fatal(i, r)
			}
		}
	}
	for _, mutate := range []func(*decision){
		func(d *decision) { d.Fingerprint = "unrelated" }, func(d *decision) { d.At = d.At.Add(time.Second) },
		func(d *decision) { d.Until = d.At }, func(d *decision) { d.Reviewer = "" }, func(d *decision) { d.Reason = "" }, func(d *decision) { d.Action = "publish" },
	} {
		bad := d
		mutate(&bad)
		if got, err := reviewHistory(a, b, []decision{bad}); err == nil || got != nil {
			t.Fatal(bad)
		}
	}
	if _, err := reviewHistory(a, b, []decision{d, d}); err == nil {
		t.Fatal("duplicate decision")
	}
}

func TestReviewInterruptions(t *testing.T) {
	for name, change := range map[string]func(*reviewCycle){
		"partial":                func(c *reviewCycle) { c.Complete = false },
		"gap":                    func(c *reviewCycle) { c.Records = nil },
		"withdrawn":              func(c *reviewCycle) { c.Records[0].Withdrawn = true },
		"regression":             func(c *reviewCycle) { c.Records[0].Kind = "regression update" },
		"not independent":        func(c *reviewCycle) { c.Records[0].AdvisorySHA256 = strings.Repeat("4", 64) },
		"unverified predecessor": func(c *reviewCycle) { c.Records[0].Builds[0].Previous = nil },
		"different predecessor": func(c *reviewCycle) {
			x := &c.Records[0].Builds[0].Previous[0]
			x.SourceVersion = "1.0"
			x.Version = "1.0"
		},
		"incorrect index":   func(c *reviewCycle) { c.Records[0].Builds[0].Target.IndexSHA256 = strings.Repeat("d", 64) },
		"different policy":  func(c *reviewCycle) { c.PolicySHA256 = strings.Repeat("2", 64) },
		"different archive": func(c *reviewCycle) { c.IndexSHA256 = strings.Repeat("e", 64) },
	} {
		t.Run(name, func(t *testing.T) {
			a, b := reviewFixture(3)
			d := firstReview(t, a, b)
			change(&b[1])
			reports, err := reviewHistory(a, b, []decision{d})
			if err != nil || reports[1].Counts.Held != 1 || reports[1].Items[0].Decision != nil || reports[2].Counts.Pending != 1 {
				t.Fatal(reports, err)
			}
		})
	}
}

func TestReviewChangesRequireNewDecision(t *testing.T) {
	for _, name := range []string{"new evidence", "new policy", "changed history"} {
		a, b := reviewFixture(2)
		d := firstReview(t, a, b)
		switch name {
		case "new evidence":
			b[1].Records[0].AdvisorySHA256 = strings.Repeat("6", 64)
		case "new policy":
			a[1].PolicySHA256, b[1].PolicySHA256 = strings.Repeat("2", 64), strings.Repeat("2", 64)
		case "changed history":
			for _, c := range []reviewCycle{a[1], b[1]} {
				v := &c.Records[0].Builds[0].Previous[0]
				v.Version, v.SourceVersion = "3.0.13-0ubuntu3.11", "3.0.13-0ubuntu3.11"
			}
		}
		reports, err := reviewHistory(a, b, []decision{d})
		if err != nil || reports[1].Counts.Pending != 1 || reports[1].Items[0].Fingerprint == d.Fingerprint {
			t.Fatal(name, reports, err)
		}
	}
}

func TestReviewScopeCorrectionsAndMissingClaims(t *testing.T) {
	a, b := reviewFixture(3)
	d := firstReview(t, a, b)
	for _, series := range [][]reviewCycle{a, b} {
		for i := 1; i < len(series); i++ {
			c := &series[i]
			extra := c.Records[0]
			extra.Source = "another-source"
			extra.Builds = append(extra.Builds[:0:0], extra.Builds...)
			x := &extra.Builds[0]
			x.Previous = append(x.Previous[:0:0], x.Previous...)
			x.Target.Source, x.Previous[0].Source = extra.Source, extra.Source
			x.Target.Name, x.NamedBinary, x.Previous[0].Name = "another", "another", "another"
			c.Records = append(c.Records, extra)
			if i == 1 {
				correction := c.Records[0]
				correction.Replaces, correction.ID, correction.Kind = correction.ID, "USN-9466-2", "incomplete fix"
				c.Records = append(c.Records, correction)
			}
		}
	}
	rows, err := reviewHistory(a, b, []decision{d})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows[1:] {
		if r.Counts.Held != 2 || r.Counts.Pending != 1 || r.Items[0].Source != "another-source" || r.Items[1].Reason != "superseded" {
			t.Fatal(r)
		}
	}
	a[1].Records = a[1].Records[:1]
	rows, err = reviewHistory(a, b, nil)
	if err != nil || rows[1].Items[0].Reason != "missing proposal" {
		t.Fatal(err, rows)
	}
}

func TestReviewFreshnessAndOrder(t *testing.T) {
	a, b := reviewFixture(2)
	d := firstReview(t, a, b)
	cutoff := a[0].At.Add(maxEvidenceAge)
	for _, s := range [][]reviewCycle{a, b} {
		s[1].At = cutoff
		s[1].Archive = cutoff
		s[1].Checked = cutoff
	}
	b[1].Checked = b[0].Checked
	rows, err := reviewHistory(a, b, []decision{d})
	if err != nil || rows[1].Problem != "expired evidence" || !rows[1].EvidenceDeadline.Equal(cutoff) {
		t.Fatal(err, rows)
	}
	b[1].Checked = cutoff
	for _, s := range [][]reviewCycle{a, b} {
		s[1].ValidUntil = &cutoff
	}
	rows, err = reviewHistory(a, b, nil)
	if err != nil || rows[1].Problem != "expired evidence" {
		t.Fatal(err, rows)
	}
	b[1].Archive = b[0].Archive
	if _, err := reviewHistory(a, b, nil); !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
	a, b = reviewFixture(2)
	b[1].Checked = b[1].At.Add(time.Second)
	if _, err := reviewHistory(a, b, nil); err == nil {
		t.Fatal("future reconciliation")
	}
	a, b = reviewFixture(2)
	b[1].Records = append(b[1].Records, b[1].Records[0])
	if rows, err := reviewHistory(a, b, nil); err == nil || rows != nil {
		t.Fatal("ambiguous cycle")
	}
}
