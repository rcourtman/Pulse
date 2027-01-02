package configapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Two sites called pve behind one gateway differ only by port. They got the same
// name, so each overwrote the other's readings (#891).
func TestUniqueConnectionNameBehindOneGateway(t *testing.T) {
	t.Parallel()
	existing := []connectionName{
		{"px1", "https://10.0.1.100:8006"},
		{"px3", "https://gateway.example:8005"},
		{"px3 (gateway.example)", "https://gateway.example:8006"},
		{"px4", "https://10.0.4.1:8006"},
		{"px4 (10.0.4.4)", "https://10.0.4.2:8006"},
		{"px4 (10.0.4.4:8006)", "https://10.0.4.3:8006"},
	}
	for _, tc := range []struct{ name, host, want string }{
		{"px2", "https://10.0.1.100:8006", "px2"},
		{"px1", "https://10.0.1.100:8006", "px1"},
		{"PX1", "https://10.0.2.100:8006", "PX1 (10.0.2.100)"},
		{"px3", "https://gateway.example:8007", "px3 (gateway.example:8007)"},
		{"px3", "https://gateway.example:8006", "px3 (gateway.example)"}, // registers again
		{"px4", "https://10.0.4.4:8006", "px4 (10.0.4.4) 2"},
		{"", "https://10.0.4.4:8006", ""},
	} {
		if got := uniqueConnectionName(tc.name, tc.host, existing); got != tc.want {
			t.Errorf("%q at %s = %q, want %q", tc.name, tc.host, got, tc.want)
		}
	}
}

func TestUpdateNodeRefusesNameOfAnotherConnection(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{
			{Name: "pve", Host: "https://10.0.1.10:8006", TokenName: "a@pve!t", TokenValue: "a"},
			{Name: "pve (10.0.2.10)", Host: "https://10.0.2.10:8006", TokenName: "a@pve!t", TokenValue: "b"},
		},
		PBSInstances: []config.PBSInstance{
			{Name: "pbs", Host: "https://10.0.1.11:8007", TokenName: "a@pbs!t", TokenValue: "a"},
			{Name: "pbs2", Host: "https://10.0.2.11:8007", TokenName: "a@pbs!t", TokenValue: "b"},
		},
		PMGInstances: []config.PMGInstance{
			{Name: "pmg", Host: "https://10.0.1.12:8006", User: "root@pam", Password: "a"},
			{Name: "pmg2", Host: "https://10.0.2.12:8006", User: "root@pam", Password: "b"},
		},
	}
	h := newTestConfigHandlers(t, cfg)
	rename := func(id, name string) int {
		body, _ := json.Marshal(map[string]string{"type": id[:3], "name": name})
		rec := httptest.NewRecorder()
		h.HandleUpdateNode(rec, httptest.NewRequest(http.MethodPut, "/api/config/nodes/"+id, bytes.NewReader(body)))
		return rec.Code
	}
	for id, name := range map[string]string{"pve-1": "PVE", "pbs-1": "pbs", "pmg-1": "pmg"} {
		if code := rename(id, name); code != http.StatusConflict {
			t.Errorf("rename %s to %q = %d, want 409", id, name, code)
		}
	}
	if code := rename("pve-0", "PVE"); code != http.StatusOK {
		t.Errorf("changing a connection's own name case = %d, want 200", code)
	}
	if code := rename("pve-1", "office"); code != http.StatusOK || cfg.PVEInstances[1].Name != "office" {
		t.Errorf("rename to a free name = %d, name %q", code, cfg.PVEInstances[1].Name)
	}
}
