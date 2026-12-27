package proxmox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

// Proxmox parses datacenter.cfg before it answers, so tag-style arrives as an
// object, with Perl's 1 or "1" for a set boolean.
func TestGetClusterOptionsReadsTagStyleObject(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		body string
		want TagStyle
	}{
		"case-sensitive": {
			body: `{"data":{"allowed-tags":["Production"],"description":"","mac_prefix":"BC:24:11","tag-style":{"case-sensitive":1,"color-map":"Production:000000:FFFFFF;staging:ffaa00","ordering":"config","shape":"full"}}}`,
			want: TagStyle{Colors: map[string]string{"Production": "#000000", "staging": "#ffaa00"}, CaseSensitive: true},
		},
		"case-sensitive as a string": {
			body: `{"data":{"tag-style":{"case-sensitive":"1","color-map":"Production:ff0000"}}}`,
			want: TagStyle{Colors: map[string]string{"Production": "#ff0000"}, CaseSensitive: true},
		},
		"default case": {
			body: `{"data":{"tag-style":{"color-map":"Production:ff0000"}}}`,
			want: TagStyle{Colors: map[string]string{"production": "#ff0000"}},
		},
		"no colours": {
			body: `{"data":{"tag-style":{"shape":"dense"}}}`,
			want: TagStyle{Colors: map[string]string{}},
		},
		"not configured": {
			body: `{"data":{"mac_prefix":"BC:24:11","description":""}}`,
			want: TagStyle{Colors: map[string]string{}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api2/json/cluster/options" {
					http.NotFound(w, r)
					return
				}
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "u@pve!t", TokenValue: "v", Timeout: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			opts, err := client.GetClusterOptions(context.Background())
			if err != nil {
				t.Fatalf("GetClusterOptions: %v", err)
			}
			if got := ParseTagStyle(opts.TagStyle); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("tag style = %+v, want %+v", got, tc.want)
			}
		})
	}
}
