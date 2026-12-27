package pbs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// monitoringAccessPBS answers like the PBS access API: ACLs change only through
// PUT /access/acl, and an unknown method on a path is a 404.
type monitoringAccessPBS struct {
	acls map[string]bool
}

func (p *monitoringAccessPBS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const token = "pulse-monitor@pbs!pulse"
	switch r.Method + " " + r.URL.Path {
	case "POST /api2/json/access/users":
		_, _ = w.Write([]byte(`{"data":null}`))
	case "PUT /api2/json/access/acl":
		p.acls[r.FormValue("path")+" "+r.FormValue("role")+" "+r.FormValue("auth-id")] = true
		_, _ = w.Write([]byte(`{"data":null}`))
	case "POST /api2/json/access/users/pulse-monitor@pbs/token/pulse":
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"tokenid": token, "value": "secret"}})
	default:
		http.Error(w, fmt.Sprintf("Path '%s' not found.", r.URL.Path), http.StatusNotFound)
	}
}

func TestSetupMonitoringAccessUsesPBSACLMethod(t *testing.T) {
	pbs := &monitoringAccessPBS{acls: map[string]bool{}}
	client, server := newTestClient(t, pbs.ServeHTTP)
	defer server.Close()

	id, secret, err := client.SetupMonitoringAccess(context.Background(), "pulse")
	if err != nil {
		t.Fatalf("SetupMonitoringAccess: %v", err)
	}
	if id != "pulse-monitor@pbs!pulse" || secret != "secret" {
		t.Fatalf("token = %q %q", id, secret)
	}
	for _, authID := range []string{"pulse-monitor@pbs", id} {
		if !pbs.acls["/ Audit "+authID] {
			t.Errorf("no Audit role for %s: %v", authID, pbs.acls)
		}
	}
}
