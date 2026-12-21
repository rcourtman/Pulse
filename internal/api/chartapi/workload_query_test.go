package chartapi

import (
	"net/url"
	"strings"
	"testing"
)

func TestParseWorkloadChartsQueryParamsMatchesURLParseQuery(t *testing.T) {
	t.Parallel()

	cases := []string{
		"",
		"range=4h",
		"range=24h&node=pve1&maxPoints=120",
		"range=1h&range=7d&node=%20node-2%20&maxPoints=50",
		"range=&range=4h&node=node+a",
		"range&node&foo=bar&maxPoints=abc",
		"a=1;b=2&range=4h",
	}

	for _, raw := range cases {
		gotRange, gotNode, gotMax := parseWorkloadChartsQueryParams(raw)
		q, _ := url.ParseQuery(raw)
		wantRange, wantNode, wantMax := q.Get("range"), strings.TrimSpace(q.Get("node")), q.Get("maxPoints")
		if gotRange != wantRange || gotNode != wantNode || gotMax != wantMax {
			t.Fatalf("raw=%q: got (%q,%q,%q), want (%q,%q,%q)", raw, gotRange, gotNode, gotMax, wantRange, wantNode, wantMax)
		}
	}
}

func TestParseWorkloadChartsQueryParamsZeroAllocs(t *testing.T) {
	allocs := testing.AllocsPerRun(100, func() {
		r, n, m := parseWorkloadChartsQueryParams("range=4h&node=node-1&maxPoints=240")
		if r != "4h" || n != "node-1" || m != "240" {
			t.Fatalf("unexpected result: %q %q %q", r, n, m)
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs for clean query, got %.1f", allocs)
	}
}
