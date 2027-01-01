package truenas

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A failed optional read used to leave an empty list, which reads as "none".
func TestFetchSnapshotNamesInventoryItCouldNotRead(t *testing.T) {
	routes := alertArgsTransport(defaultAPIResponses())
	routes["/api/v2.0/zfs/snapshot"] = apiResponse{body: `[]`}
	routes["/api/v2.0/vm"] = apiResponse{status: http.StatusForbidden, body: `{}`}
	routes["/api/v2.0/sharing/nfs"] = apiResponse{status: http.StatusInternalServerError, body: `{}`}
	routes["/api/v2.0/boot/get_state"] = apiResponse{status: http.StatusForbidden, body: `{}`}
	routes["/api/v2.0/replication"] = apiResponse{status: http.StatusGatewayTimeout, body: `{}`}
	// TrueNAS releases without apps have no such endpoint. That is not a failure.
	delete(routes, "/api/v2.0/app")

	client, err := NewClient(ClientConfig{Host: "http://truenas.invalid", APIKey: "synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.httpClient.Transport = routes
	client.mode = TransportLegacyREST
	snapshot, err := client.FetchSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []UnreadInventory{
		{Kind: "boot-pool", AccessDenied: true},
		{Kind: "vms", AccessDenied: true},
		{Kind: "nfs-shares"},
		{Kind: "replication"},
	}
	if !reflect.DeepEqual(snapshot.Unread, want) {
		t.Fatalf("Unread = %+v, want %+v", snapshot.Unread, want)
	}
	if len(snapshot.Shares) != 1 || len(snapshot.Services) != 2 {
		t.Fatalf("readable inventory lost: %+v %+v", snapshot.Shares, snapshot.Services)
	}

	previous := IsFeatureEnabled()
	SetFeatureEnabled(true)
	t.Cleanup(func() { SetFeatureEnabled(previous) })
	system := FixtureRecords(*copyFixtureSnapshot(snapshot))[0].Resource
	projected := []unifiedresources.TrueNASUnread{
		{Kind: "boot-pool", AccessDenied: true},
		{Kind: "vms", AccessDenied: true},
		{Kind: "nfs-shares"},
		{Kind: "replication"},
	}
	if !reflect.DeepEqual(system.TrueNAS.Unread, projected) {
		t.Fatalf("system Unread = %+v, want %+v", system.TrueNAS.Unread, projected)
	}
}

func TestUnreadInventoryFromRPCErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want []UnreadInventory
	}{
		"read":           {nil, nil},
		"missing method": {&RPCError{Code: -32601, Message: "Method does not exist"}, nil},
		"not authorized": {fmt.Errorf("query: %w", &RPCError{Code: -32001, Reason: "Not authorized", Errname: "EACCES"}), []UnreadInventory{{Kind: "apps", AccessDenied: true}}},
		// Only the method's absence is a release difference.
		"object not found": {&RPCError{Code: -32001, Reason: "Pool not found", Errname: "ENOENT"}, []UnreadInventory{{Kind: "apps"}}},
		"timeout":          {&RPCTransportError{Method: "app.query", Phase: "read", Err: context.DeadlineExceeded}, []UnreadInventory{{Kind: "apps"}}},
	} {
		if got := appendUnread(nil, "apps", tc.err); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}
