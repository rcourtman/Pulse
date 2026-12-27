package protocol

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNegotiationRequiresMissingRouteAndPositiveVersion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                  string
		status, versionStatus int
		body                  string
		want                  Version
	}{
		{"v5", 404, 200, `{"version":"5.1.36"}`, V5},
		{"tag", 404, 200, `{"version":"v5.1.36"}`, V5},
		{"modern", 404, 200, `{"version":"6.11.0"}`, Unified},
		{"malformed", 404, 200, `{"version":"v5.xy.z"}`, Unified},
		{"trailing", 404, 200, `{"version":"5.1.36"}{}`, Unified},
		{"too large", 404, 200, `{"version":"5.1.36"}` + strings.Repeat(" ", 64*1024), Unified},
		{"redirect", 404, 307, `{"version":"5.1.36"}`, Unified},
		{"failed probe", 404, 500, `{"version":"5.1.36"}`, Unified},
		{"accepted", 200, 200, `{"version":"5.1.36"}`, Unified},
		{"unauthenticated", 401, 200, `{"version":"5.1.36"}`, Unified},
		{"forbidden", 403, 200, `{"version":"5.1.36"}`, Unified},
		{"too large payload", 413, 200, `{"version":"5.1.36"}`, Unified},
		{"unavailable", 503, 200, `{"version":"5.1.36"}`, Unified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var probes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/pulse/api/version" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-API-Token") != "" {
					t.Error("version check crossed the configured base or sent a credential")
					w.WriteHeader(500)
					return
				}
				probes.Add(1)
				if tc.versionStatus == 307 {
					w.Header().Set("Location", "/wrong")
				}
				w.WriteHeader(tc.versionStatus)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			var peer Peer
			calls := 0
			resp, got, err := peer.Do(context.Background(), server.Client(), server.URL+"/pulse/", func(p Version) (*http.Response, error) {
				calls++
				if calls == 1 && p != Unified || calls == 2 && p != V5 {
					t.Errorf("call %d used protocol %v", calls, p)
				}
				return &http.Response{StatusCode: tc.status, Body: http.NoBody}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			wantCalls := 1
			if tc.want == V5 {
				wantCalls++
			}
			if resp.StatusCode != tc.status || got != tc.want || calls != wantCalls || (tc.status == 404) != (probes.Load() == 1) {
				t.Errorf("status=%d protocol=%v calls=%d probes=%d", resp.StatusCode, got, calls, probes.Load())
			}
		})
	}
}

func TestProtocolEscapesConfigIdentity(t *testing.T) {
	for p, expected := range map[Version]string{Unified: "agent", V5: "host"} {
		if got := p.ConfigPath("a/b #?"); got != "/api/agents/"+expected+"/a%2Fb%20%23%3F/config" {
			t.Fatalf("wrong config URL %q", got)
		}
	}
}
