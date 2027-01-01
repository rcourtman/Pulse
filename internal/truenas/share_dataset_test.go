package truenas

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// Releases before 26 name no dataset on a share, so Pulse works it out from the
// path. The path can be a nested dataset or a plain directory.
func TestFetchSnapshotFindsTheDatasetThatHoldsAShare(t *testing.T) {
	responses := defaultAPIResponses()
	var datasets []string
	for _, name := range []string{"tank", "tank/media", "tank/media/films", "tank/media/tv"} {
		datasets = append(datasets, fmt.Sprintf(`{"id":%q,"name":%q,"pool":"tank","used":{"parsed":1},"available":{"parsed":2},"readonly":{"parsed":false},"mountpoint":"/mnt/%s"}`, name, name, name))
	}
	responses["/api/v2.0/pool/dataset"] = apiResponse{body: "[" + strings.Join(datasets, ",") + "]"}
	responses["/api/v2.0/sharing/smb"] = apiResponse{body: `[
		{"id":1,"purpose":"DEFAULT_SHARE","path":"/mnt/tank/media/films","path_suffix":"","home":false,"name":"Films","comment":"","ro":false,"browsable":true,"abe":false,"enabled":true,"locked":false},
		{"id":2,"path":"/mnt/tank/scans/inbox","name":"Scans","comment":"","ro":false,"browsable":true,"abe":false,"enabled":true,"locked":false},
		{"id":3,"path":"/mnt/tank/media/","name":"Media","comment":"","ro":false,"browsable":true,"abe":false,"enabled":true,"locked":false}
	]`}
	responses["/api/v2.0/sharing/nfs"] = apiResponse{body: `[
		{"id":1,"path":"/mnt/tank/media/tv","aliases":[],"comment":"","networks":[],"hosts":[],"ro":false,"maproot_user":null,"security":[],"enabled":true,"locked":false},
		{"id":2,"path":"/mnt/tank/media/films/hd","aliases":[],"comment":"","networks":[],"hosts":[],"ro":false,"maproot_user":null,"security":[],"enabled":true,"locked":false},
		{"id":3,"paths":["/mnt/tank/media/tv","/mnt/tank/media/tv/kids"],"comment":"","networks":[],"hosts":[],"ro":false,"security":[],"enabled":true,"locked":false}
	]`}
	server := newMockServer(t, responses, nil)
	t.Cleanup(server.Close)

	client := mustClientForServer(t, server.URL, ClientConfig{APIKey: "api-key"})
	snapshot, err := client.FetchSnapshot(context.Background())
	if err != nil {
		t.Fatalf("FetchSnapshot() error = %v", err)
	}
	want := []struct{ name, dataset string }{
		{"Films", "tank/media/films"},
		{"Scans", "tank"},
		{"Media", "tank/media"},
		{"tank/media/tv", "tank/media/tv"},
		{"tank/media/films", "tank/media/films"},
		{"tank/media/tv", "tank/media/tv"},
	}
	if len(snapshot.Shares) != len(want) {
		t.Fatalf("got %d shares, want %d", len(snapshot.Shares), len(want))
	}
	for i, share := range snapshot.Shares {
		if share.Name != want[i].name || share.Dataset != want[i].dataset {
			t.Errorf("share %s: name %q dataset %q, want %q %q", share.Path, share.Name, share.Dataset, want[i].name, want[i].dataset)
		}
	}
}
