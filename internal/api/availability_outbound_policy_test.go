package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

func TestTenantAvailabilitySavesStampPolicyAndIgnoreForgedMetadata(t *testing.T) {
	router := notificationAuthorityRouter(t)
	tenant, err := config.NewMultiTenantPersistence(router.config.DataPath).GetPersistence("org-a")
	if err != nil {
		t.Fatal(err)
	}
	body := func(policy string) string {
		return `{"id":"policy-check","name":"check","address":"93.184.216.34","protocol":"tcp","port":443,"outboundPolicy":` + policy + `}`
	}
	requireStamped := func(step string, code, want int, response string) {
		t.Helper()
		if code != want {
			t.Fatalf("%s = %d: %s", step, code, response)
		}
		if strings.Contains(response, "outboundPolicy") {
			t.Fatalf("%s returned the saved policy: %s", step, response)
		}
		targets, err := tenant.LoadAvailabilityTargets()
		if err != nil || len(targets) != 1 {
			t.Fatalf("%s saved %v, %v", step, targets, err)
		}
		if got := targets[0].OutboundPolicy; got != securityutil.ConnectionOutboundTenantLAN {
			t.Fatalf("%s saved policy %q", step, got)
		}
	}
	rec := notificationAuthorityRequest(t, router, http.MethodPost, "/api/availability-targets", body(`""`), "org-a-owner", "org-a")
	requireStamped("add", rec.Code, http.StatusCreated, rec.Body.String())
	for _, forged := range []string{`null`, `""`, `"instance"`} {
		rec = notificationAuthorityRequest(t, router, http.MethodPut, "/api/availability-targets/policy-check", body(forged), "org-a-owner", "org-a")
		requireStamped("update with "+forged, rec.Code, http.StatusOK, rec.Body.String())
	}
	rec = notificationAuthorityRequest(t, router, http.MethodGet, "/api/availability-targets", "", "org-a-owner", "org-a")
	requireStamped("list", rec.Code, http.StatusOK, rec.Body.String())
}
