package proxmox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCanListBackupsFollowsProxmoxVolumeRights(t *testing.T) {
	for name, tc := range map[string]struct {
		storage, guests string
		status          int
		want, wantErr   bool
	}{
		"storage administrator":        {storage: `{"Datastore.Allocate":1}`, want: true},
		"without propagation":          {storage: `{"Datastore.Allocate":0}`, want: true},
		"auditor":                      {storage: `{"Datastore.Audit":1}`, guests: `{"VM.Audit":1}`},
		"space but no guest rights":    {storage: `{"Datastore.AllocateSpace":1}`, guests: `{"VM.Audit":1}`},
		"space and guest backup":       {storage: `{"Datastore.AllocateSpace":1}`, guests: `{"VM.Backup":1}`, want: true},
		"guest backup stops at parent": {storage: `{"Datastore.AllocateSpace":1}`, guests: `{"VM.Backup":0}`},
		"no permissions endpoint":      {status: http.StatusNotImplemented, want: true},
		"server error":                 {status: http.StatusInternalServerError, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api2/json/access/permissions" {
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
					return
				}
				path, granted := r.URL.Query().Get("path"), tc.storage
				if path == "/vms" {
					granted = tc.guests
				} else if path != "/storage/local" {
					t.Errorf("unexpected path %q", path)
				}
				_, _ = w.Write([]byte(`{"data":{"` + path + `":` + granted + `}}`))
			}))
			defer server.Close()
			client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "u@pve!t", TokenValue: "x"})
			if err != nil {
				t.Fatal(err)
			}
			got, err := client.CanListBackups(context.Background(), "local")
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Fatalf("CanListBackups = %v, %v; want %v, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
	// Proxmox answers a path with no rights at all with an empty object.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer server.Close()
	client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "u@pve!t", TokenValue: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := client.CanListBackups(context.Background(), "local"); got || err != nil {
		t.Fatalf("no rights: CanListBackups = %v, %v", got, err)
	}
}
