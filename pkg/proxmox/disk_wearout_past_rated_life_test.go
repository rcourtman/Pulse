package proxmox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// PVE::Diskmanage computes a drive's wearout as 100 minus the percentage used
// smartctl prints, and drives keep counting past 100% once their rated life is
// spent. At 101% used that is -1, a real reading and not an absent one.
func TestGetDisksReadsLifePastRatedEndurance(t *testing.T) {
	for _, tc := range []struct {
		wearout string
		want    int
	}{
		{"0", 0},
		{"-1", 0},
		{"-1.5", 0},
		{"-155", 0},
		{`"N/A"`, wearoutUnknown},
	} {
		t.Run(tc.wearout, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"data":[{"devpath":"/dev/nvme0n1","model":"NVME MODEL 1","vendor":"unknown","serial":"unknown","wwn":"unknown","type":"nvme","health":"PASSED","wearout":%s,"size":512000,"rpm":0,"gpt":0,"osdid":-1,"osdid-list":null}]}`, tc.wearout)
			}))
			defer server.Close()

			client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "root@pam!t", TokenValue: "s"})
			if err != nil {
				t.Fatal(err)
			}
			disks, err := client.GetDisks(context.Background(), "pve1")
			if err != nil || len(disks) != 1 {
				t.Fatalf("GetDisks = %v, %v", disks, err)
			}
			if disks[0].Wearout != tc.want {
				t.Fatalf("wearout = %d, want %d", disks[0].Wearout, tc.want)
			}
		})
	}
}
