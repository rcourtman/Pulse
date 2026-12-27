package proxmox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// PVE::API2::APT pushes a missing dependency each time an update needs it, so
// two updates that need the same new library list that library twice.
func TestGetNodePendingUpdatesListsSharedNewDependencyOnce(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api2/json/nodes/pve1/apt/update" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":[
			{"Package":"qemu-server","Title":"Qemu Server Tools","Origin":"Proxmox","Section":"admin","Arch":"amd64","Priority":"optional","Version":"9.1.2","OldVersion":"9.0.30"},
			{"Package":"libnew-perl","Title":"New library","Origin":"Proxmox","Section":"perl","Arch":"all","Priority":"optional","Version":"1.0.1"},
			{"Package":"pve-container","Title":"Container tools","Origin":"Proxmox","Section":"perl","Arch":"all","Priority":"optional","Version":"6.0.18","OldVersion":"6.0.13"},
			{"Package":"libnew-perl","Title":"New library","Origin":"Proxmox","Section":"perl","Arch":"all","Priority":"optional","Version":"1.0.1"},
			{"Package":"libc6","Title":"GNU C Library","Origin":"Debian","Section":"libs","Arch":"amd64","Priority":"optional","Version":"2.41-13","OldVersion":"2.41-12"},
			{"Package":"libc6","Title":"GNU C Library","Origin":"Debian","Section":"libs","Arch":"i386","Priority":"optional","Version":"2.41-13","OldVersion":"2.41-12"}
		]}`))
	}))
	defer server.Close()
	client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	packages, err := client.GetNodePendingUpdates(context.Background(), "pve1")
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 5 {
		t.Fatalf("got %d updates, want 5: the new library is one package: %+v", len(packages), packages)
	}
}
