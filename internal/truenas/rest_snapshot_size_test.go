package truenas

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// REST returns every property of every snapshot. A system with 3,000 snapshots
// answers with about 7 MB.
func TestFetchSnapshotRESTReadsThousandsOfSnapshots(t *testing.T) {
	var properties []string
	for _, name := range []string{
		"type", "creation", "used", "referenced", "compressratio", "devices", "exec", "setuid", "createtxg",
		"xattr", "version", "utf8only", "normalization", "casesensitivity", "nbmand", "guid", "primarycache",
		"secondarycache", "defer_destroy", "userrefs", "mlslabel", "refcompressratio", "written",
		"logicalreferenced", "volsize", "encryption",
	} {
		value := `"` + name + `"`
		if name == "creation" {
			value = "1707400000"
		}
		properties = append(properties, fmt.Sprintf(`%q:{"value":%s,"rawvalue":%q,"parsed":%s,"source":null,"source_info":null}`, name, value, strings.Trim(value, `"`), value))
	}
	const count = 3000
	var body strings.Builder
	body.WriteByte('[')
	for i := range count {
		if i > 0 {
			body.WriteByte(',')
		}
		name := fmt.Sprintf("tank/apps@auto-%04d", i)
		fmt.Fprintf(&body, `{"id":%q,"name":%q,"pool":"tank","type":"SNAPSHOT","snapshot_name":"auto-%04d","dataset":"tank/apps","createtxg":"1","properties":{%s}}`, name, name, i, strings.Join(properties, ","))
	}
	body.WriteByte(']')

	responses := defaultAPIResponses()
	responses["/api/v2.0/zfs/snapshot"] = apiResponse{body: body.String()}
	server := newMockServer(t, responses, nil)
	t.Cleanup(server.Close)

	client := mustClientForServer(t, server.URL, ClientConfig{APIKey: "api-key"})
	snapshot, err := client.FetchSnapshot(context.Background())
	if err != nil {
		t.Fatalf("FetchSnapshot() error = %v", err)
	}
	for _, unread := range snapshot.Unread {
		if unread.Kind == "snapshots" {
			t.Errorf("a %d byte snapshot list was reported as unreadable", body.Len())
		}
	}
	if len(snapshot.ZFSSnapshots) != count {
		t.Fatalf("got %d snapshots, want %d", len(snapshot.ZFSSnapshots), count)
	}
}
