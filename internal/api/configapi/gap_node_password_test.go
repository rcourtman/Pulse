package configapi

import (
	"net/http"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Changing only the password must keep the user name. Without it Pulse can no
// longer sign in to that server.
func TestPasswordOnlyChangeKeepsUserName(t *testing.T) {
	cfg := &config.Config{
		DataPath:     t.TempDir(),
		PVEInstances: []config.PVEInstance{{Name: "pve", Host: "https://192.0.2.10:8006", User: "pulse@pve", Password: "old"}},
		PBSInstances: []config.PBSInstance{{Name: "pbs", Host: "https://192.0.2.20:8007", User: "pulse@pbs", Password: "old"}},
		PMGInstances: []config.PMGInstance{{Name: "pmg", Host: "https://192.0.2.30:8006", User: "pulse@pmg", Password: "old"}},
	}
	h := newTestConfigHandlers(t, cfg)
	for _, id := range []string{"pve-0", "pbs-0", "pmg-0"} {
		gapNodeRequest(t, h, http.MethodPut, id, `{"password":"new"}`, http.StatusOK)
	}
	saved := gapSavedNodes(t, cfg)
	for id, got := range map[string][2]string{
		"pve": {saved.PVEInstances[0].User, saved.PVEInstances[0].Password},
		"pbs": {saved.PBSInstances[0].User, saved.PBSInstances[0].Password},
		"pmg": {saved.PMGInstances[0].User, saved.PMGInstances[0].Password},
	} {
		if want := [2]string{"pulse@" + id, "new"}; got != want {
			t.Errorf("%s sign-in after a password change = %q, want %q", id, got, want)
		}
	}
}
