package api

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	gorillaws "github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/websocket"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

func TestReleaseNoteImageRouteAuthorization(t *testing.T) {
	const endpoint = "/api/updates/release-notes/assets/v6.6.0/release-note-backups-now.png"
	for _, tc := range []struct {
		name, token string
		scope       string
		status      int
	}{
		{name: "anonymous", status: http.StatusUnauthorized},
		{name: "agent-only token", token: "screenshot-agent-token.12345678", scope: config.ScopeAgentReport, status: http.StatusForbidden},
		{name: "monitoring reader", token: "screenshot-monitor-token.12345678", scope: config.ScopeMonitoringRead, status: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newTestConfigWithTokens(t, newTokenRecord(t, "configured-token.12345678", []string{config.ScopeMonitoringRead}, nil))
			if tc.token != "" {
				cfg = newTestConfigWithTokens(t, newTokenRecord(t, tc.token, []string{tc.scope}, nil))
			}
			router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
			req := httptest.NewRequest(http.MethodGet, endpoint, nil)
			if tc.token != "" {
				req.Header.Set("X-API-Token", tc.token)
			}
			w := httptest.NewRecorder()
			router.Handler().ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
		})
	}
}

// /api/backups/jobs is registered from backup_jobs.go, outside the parsed
// router files, so its authentication and scope are pinned here.
func TestBackupJobsRouteAuthorization(t *testing.T) {
	const endpoint = "/api/backups/jobs"
	for _, tc := range []struct {
		name, token string
		scope       string
		status      int
	}{
		{name: "anonymous", status: http.StatusUnauthorized},
		{name: "agent-only token", token: "jobs-agent-token.12345678", scope: config.ScopeAgentReport, status: http.StatusForbidden},
		// Admitted: with no monitor wired the handler itself answers.
		{name: "monitoring reader", token: "jobs-monitor-token.12345678", scope: config.ScopeMonitoringRead, status: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newTestConfigWithTokens(t, newTokenRecord(t, "configured-token.12345678", []string{config.ScopeMonitoringRead}, nil))
			if tc.token != "" {
				cfg = newTestConfigWithTokens(t, newTokenRecord(t, tc.token, []string{tc.scope}, nil))
			}
			router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
			req := httptest.NewRequest(http.MethodGet, endpoint, nil)
			if tc.token != "" {
				req.Header.Set("X-API-Token", tc.token)
			}
			w := httptest.NewRecorder()
			router.Handler().ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
		})
	}
}

func TestRouterRouteInventory(t *testing.T) {
	literalRoutes, dynamicRoutes, bareLiteralRoutes := parseRouterRoutes(t)

	expectedAll := sliceToSet(t, allRouteAllowlist, "all route allowlist")
	expectedPublic := sliceToSet(t, publicRouteAllowlist, "public route allowlist")
	expectedDynamic := sliceToSet(t, dynamicRouteAllowlist, "dynamic route allowlist")
	expectedBare := sliceToSet(t, bareRouteAllowlist, "bare route allowlist")

	actualAll := sliceToSet(t, literalRoutes, "router routes")
	actualDynamic := sliceToSet(t, dynamicRoutes, "router dynamic routes")
	actualBare := sliceToSet(t, bareLiteralRoutes, "router bare routes")

	if missing := setDifference(actualAll, expectedAll); len(missing) > 0 {
		t.Fatalf("routes missing from allowlist: %s", strings.Join(sortedKeys(missing), ", "))
	}
	if stale := setDifference(expectedAll, actualAll); len(stale) > 0 {
		t.Fatalf("allowlist contains routes not in router.go: %s", strings.Join(sortedKeys(stale), ", "))
	}

	if missing := setDifference(actualDynamic, expectedDynamic); len(missing) > 0 {
		t.Fatalf("dynamic routes missing from allowlist: %s", strings.Join(sortedKeys(missing), ", "))
	}
	if stale := setDifference(expectedDynamic, actualDynamic); len(stale) > 0 {
		t.Fatalf("dynamic allowlist contains routes not in router.go: %s", strings.Join(sortedKeys(stale), ", "))
	}

	if missing := setDifference(expectedPublic, expectedAll); len(missing) > 0 {
		t.Fatalf("public routes missing from full allowlist: %s", strings.Join(sortedKeys(missing), ", "))
	}
	if missing := setDifference(actualBare, expectedBare); len(missing) > 0 {
		t.Fatalf("bare routes missing from allowlist: %s", strings.Join(sortedKeys(missing), ", "))
	}
	if stale := setDifference(expectedBare, actualBare); len(stale) > 0 {
		t.Fatalf("bare allowlist contains routes not registered bare in router.go: %s", strings.Join(sortedKeys(stale), ", "))
	}
	if missing := setDifference(expectedPublic, expectedBare); len(missing) > 0 {
		t.Fatalf("public routes must be registered bare: %s", strings.Join(sortedKeys(missing), ", "))
	}
}

func TestRouterRouteInventory_VMwarePhase1ExclusionIntegrity(t *testing.T) {
	literalRoutes, _, _ := parseRouterRoutes(t)
	actual := sliceToSet(t, literalRoutes, "router routes")

	forbidden := []string{
		"/api/vmware/hosts",
		"/api/vmware/vms",
		"/api/vmware/datastores",
		"/api/vmware/events",
		"/api/vmware/tasks",
		"/api/vmware/alarms",
	}
	for _, route := range forbidden {
		if _, ok := actual[route]; ok {
			t.Fatalf("vmware phase-1 exclusion failed: unexpected route %q is registered", route)
		}
	}

	var vmwareRoutes []string
	for route := range actual {
		if strings.HasPrefix(route, "/api/vmware/") {
			vmwareRoutes = append(vmwareRoutes, route)
		}
	}
	sort.Strings(vmwareRoutes)

	expected := []string{
		"/api/vmware/connections",
		"/api/vmware/connections/",
		"/api/vmware/connections/preview",
		"/api/vmware/connections/test",
	}
	if strings.Join(vmwareRoutes, ",") != strings.Join(expected, ",") {
		t.Fatalf("vmware phase-1 route family drifted: got %v, want %v", vmwareRoutes, expected)
	}
}

func parseRouterRoutes(t *testing.T) ([]string, []string, []string) {
	t.Helper()

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatalf("failed to locate test file path")
	}
	routerFiles := []string{
		"router.go",
		"router_routes_registration.go",
		"router_routes_ai_relay.go",
		"router_routes_monitoring.go",
		"router_routes_auth_security.go",
		"router_routes_licensing.go",
		"router_routes_cloud.go",
		"router_routes_debug.go",
	}

	fset := token.NewFileSet()

	var literalRoutes []string
	var dynamicRoutes []string
	var bareLiteralRoutes []string
	var found bool

	for _, routerFile := range routerFiles {
		routerPath := filepath.Join(filepath.Dir(file), routerFile)
		fileAST, err := parser.ParseFile(fset, routerPath, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", routerFile, err)
		}

		ast.Inspect(fileAST, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || selector.Sel == nil {
				return true
			}
			if selector.Sel.Name != "Handle" && selector.Sel.Name != "HandleFunc" {
				return true
			}
			if len(call.Args) < 2 {
				return true
			}
			route, isDynamic := routeLiteral(call.Args[0])
			if route == "" {
				return true
			}
			found = true
			if isDynamic {
				dynamicRoutes = append(dynamicRoutes, route)
			} else {
				literalRoutes = append(literalRoutes, route)
				if !isProtectedHandler(call.Args[1]) {
					bareLiteralRoutes = append(bareLiteralRoutes, route)
				}
			}
			return true
		})
	}

	if !found {
		t.Fatalf("no routes found in parsed router files")
	}

	return literalRoutes, dynamicRoutes, bareLiteralRoutes
}

func routeLiteral(expr ast.Expr) (string, bool) {
	switch v := expr.(type) {
	case *ast.BasicLit:
		if v.Kind != token.STRING {
			return "", true
		}
		unquoted, err := strconv.Unquote(v.Value)
		if err != nil {
			unquoted = strings.Trim(v.Value, "`\"'")
		}
		return unquoted, false
	case *ast.Ident:
		return v.Name, true
	case *ast.SelectorExpr:
		return fmt.Sprintf("%s.%s", selectorName(v.X), v.Sel.Name), true
	default:
		return fmt.Sprintf("%T", expr), true
	}
}

func selectorName(expr ast.Expr) string {
	switch v := expr.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		return selectorName(v.X) + "." + v.Sel.Name
	default:
		return ""
	}
}

func isProtectedHandler(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		if isAuthWrapper(fn.Name) {
			return true
		}
	case *ast.SelectorExpr:
		if isAuthWrapper(fn.Sel.Name) {
			return true
		}
	}
	for _, arg := range call.Args {
		if isProtectedHandler(arg) {
			return true
		}
	}
	return false
}

func isAuthWrapper(name string) bool {
	switch name {
	case "RequireAuth", "RequireAdmin", "RequireOrgAdmin", "RequireOrgManager", "RequirePermission", "RequireOrgOwnerOrPlatformAdmin", "RequirePlatformAdmin":
		return true
	case "requireOrgSuspensionAuthority":
		// Shares RequirePlatformAdmin's check and only words the refusal.
		return true
	case "requireSSOManagementPermission":
		// This Router wrapper delegates to RequirePermission for admin/users
		// and retains the request's pre-authentication recovery state. The
		// registered-boundary and recovery-admission tests exercise its auth.
		return true
	default:
		return false
	}
}

func TestRouterProtectedHandlerClassification(t *testing.T) {
	for _, tc := range []struct {
		expression string
		protected  bool
	}{
		{"RequirePermission(config, authorizer, action, resource, handler)", true},
		{"r.requireSSOManagementPermission(handler)", true},
		{"r.requireSSOManagementPermission(RequireLicenseFeature(license, feature, handler))", true},
		{"handler", false},
		{"RequireLicenseFeature(license, feature, handler)", false},
		{"r.requireSSOManagementPermissionExtra(handler)", false},
		{"r.requireSSOManagementConfig(handler)", false},
		{"r.authorizeSSOManagement", false},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			expr, err := parser.ParseExpr(tc.expression)
			if err != nil {
				t.Fatal(err)
			}
			if got := isProtectedHandler(expr); got != tc.protected {
				t.Fatalf("protected handler = %v, want %v", got, tc.protected)
			}
		})
	}
}

func sliceToSet(t *testing.T, items []string, name string) map[string]struct{} {
	t.Helper()
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		if _, exists := set[item]; exists {
			t.Fatalf("duplicate entry %q in %s", item, name)
		}
		set[item] = struct{}{}
	}
	return set
}

func setDifference(a, b map[string]struct{}) map[string]struct{} {
	diff := make(map[string]struct{})
	for key := range a {
		if _, ok := b[key]; !ok {
			diff[key] = struct{}{}
		}
	}
	return diff
}

func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

var dynamicRouteAllowlist = []string{
	"agentcapabilities.OperationsLoopStatusCompatibilityPath",
	"agentcapabilities.PatrolControlStatusCapabilityPath",
	"agentcapabilities.RecentChangesCapabilityPath",
	"agentcapabilities.MetricHistoryCapabilityPath",
	"agentcapabilities.TopologyCapabilityPath",
}

var publicRouteAllowlist = []string{
	"/api/health",
	"/api/version",
	"/api/agent/capabilities",
	"/api/agent/version",
	"/api/agent/ws",
	"/api/agent/proxmox-proxy/ws",
	"/api/server/info",
	"/api/security/status",
	"/api/security/validate-bootstrap-token",
	"/api/security/quick-setup",
	"/api/security/recovery",
	"/api/login",
	"/api/public/signup",
	"/api/public/magic-link/request",
	"/api/public/magic-link/verify",
	"/api/cloud/handoff/exchange",
	"/api/ai/oauth/callback",
	"/api/webhooks/stripe",
	"/api/setup-script",
	"/api/config/export",
	"/api/config/import",
	"/api/auto-register",
	"/api/auto-unregister",
	"/auth/cloud-handoff",
	licensePurchaseActivationPath,
	"/install.sh",
	"/install.ps1",
	"/download/pulse-agent",
	"/download/pulse-agent-helper",
	"/download/pulse-agent-runner",
}

var bareRouteAllowlist = []string{
	"/api/agent-deploy/jobs/",
	"/api/agent-deploy/preflights/",
	"/api/agent/capabilities",
	"/api/agent/version",
	"/api/agent/ws",
	"/api/agent/proxmox-proxy/ws",
	"/api/ai/oauth/callback",
	"/api/auto-register",
	"/api/auto-unregister",
	"/api/webhooks/stripe",
	"/api/config/export",
	"/api/config/import",
	"/api/config/nodes",
	"/api/config/nodes/",
	"/api/config/nodes/test-config",
	"/api/config/nodes/test-connection",
	"/api/config/system",
	"/api/connections",
	"/api/connections/probe",
	"/api/availability-targets",
	"/api/availability-targets/docker-suggestions",
	"/api/availability-targets/test",
	"/api/availability-targets/",
	"/api/push/",
	"/api/truenas/connections",
	"/api/truenas/connections/preview",
	"/api/truenas/connections/test",
	"/api/truenas/connections/",
	"/api/vmware/connections",
	"/api/vmware/connections/preview",
	"/api/vmware/connections/test",
	"/api/vmware/connections/",
	"/api/health",
	"/api/login",
	"/api/logout",
	"/api/logs/level",
	"/api/oidc/",
	"/api/security/apply-restart",
	"/api/security/change-password",
	"/api/security/dev/reset-first-run",
	"/api/security/quick-setup",
	"/api/security/recovery",
	"/api/security/regenerate-token",
	"/api/security/reset-lockout",
	"/api/security/status",
	"/api/security/validate-bootstrap-token",
	"/api/security/validate-token",
	"/api/server/info",
	"/api/setup-script",
	"/api/state",
	"/api/state/summary",
	"/api/system/mock-mode",
	"/api/system/ssh-config",
	"/api/system/verify-temperature-ssh",
	"/api/version",
	"/download/pulse-agent",
	"/download/pulse-agent-helper",
	"/download/pulse-agent-runner",
	"/install.ps1",
	"/install.sh",
	"/api/public/signup",
	"/api/public/magic-link/request",
	"/api/public/magic-link/verify",
	"/api/cloud/handoff/exchange",
	"/api/clusters/",
	"/auth/cloud-handoff",
	licensePurchaseActivationPath,
	"/ws",
	"/api/saml/",
}

var allRouteAllowlist = []string{
	"/debug/pprof",
	"/debug/pprof/",
	"/debug/pprof/cmdline",
	"/debug/pprof/profile",
	"/debug/pprof/symbol",
	"/debug/pprof/trace",
	"/api/health",
	"/api/monitoring/scheduler/health",
	"/api/state",
	"/api/state/summary",
	"/api/logs/stream",
	"/api/logs/download",
	"/api/logs/level",
	"/api/agents/docker/report",
	"/api/agents/kubernetes/report",
	"/api/agents/action-runner/credential",
	"/api/agents/action-runner/credential/activation",
	"/api/agents/collector/reduce-authority",
	"/api/agents/agent/report",
	"/api/agents/host/report",
	"/api/agents/agent/lookup",
	"/api/agents/host/lookup",
	"/api/agents/agent/uninstall",
	"/api/agents/host/uninstall",
	"/api/agents/agent/unlink",
	"/api/agents/host/unlink",
	"/api/agents/agent/link",
	"/api/agents/host/link",
	"/api/agents/diagnostics",
	"/api/agents/agent/",
	"/api/agents/host/",
	"/api/agents/docker/log-tail",
	"/api/agents/docker/log-tail/result",
	"/api/agents/docker/commands/",
	"/api/agents/docker/runtimes/",
	"/api/agents/docker/containers/update",
	"/api/agents/kubernetes/clusters/",
	"/api/version",
	"/api/storage/",
	"/api/storage-charts",
	"/api/charts",
	"/api/charts/workloads",
	"/api/charts/infrastructure",
	"/api/metrics-store/stats",
	"/api/metrics-store/history",
	"/api/availability-history",
	"/api/diagnostics",
	"/api/diagnostics/docker/prepare-token",
	"/api/config",
	"/api/recovery/points",
	"/api/recovery/series",
	"/api/recovery/facets",
	"/api/recovery/rollups",
	"/api/recovery/postures",
	"/api/resources",
	"/api/resources/storage-incidents",
	"/api/resources/storage-summary",
	"/api/resources/k8s/namespaces",
	"/api/resources/stats",
	"/api/resources/timeline",
	"/api/resources/",
	"/api/resources/{id}/facets",
	"/api/resources/{id}/timeline",
	"/api/resources/{id}/operator-state",
	"/api/resources/{id}/maintenance-verifications",
	"POST /api/resources/{id}/maintenance-verifications/rerun",
	"/api/maintenance-verifications/{reportId}",
	"POST /api/maintenance-verifications/{reportId}/review",
	"/api/agent/resource-context/{id}",
	"/api/agent/resource-capabilities/{id}",
	"/api/agent/fleet-context",
	"/api/agent/capabilities",
	"/api/agent/events",
	"POST /api/actions/plan",
	"GET /api/actions/pending",
	"GET /api/actions",
	"GET /api/actions/{id}",
	"POST /api/actions/{id}/decision",
	"POST /api/actions/{id}/execute",
	"POST /api/actions/{id}/force-fail",
	"POST /api/actions/{id}/refresh",
	"/api/guests/metadata",
	"/api/guests/metadata/",
	"/api/docker/metadata",
	"/api/docker/metadata/",
	"/api/docker/runtimes/metadata",
	"/api/docker/runtimes/metadata/",
	"/api/agents/metadata",
	"/api/agents/metadata/",
	"GET /api/settings/relay",
	"GET /api/settings/relay/status",
	"PUT /api/settings/relay",
	"GET /api/settings/companion",
	"PUT /api/settings/companion",
	"POST /api/settings/companion/test-alert",
	"POST /api/settings/companion/browser-token",
	"DELETE /api/settings/companion/browser-token",
	"GET /api/onboarding/qr",
	"POST /api/onboarding/validate",
	"GET /api/onboarding/deep-link",
	"/api/updates/check",
	"/api/updates/apply",
	"/api/updates/rollback",
	"/api/updates/status",
	"/api/updates/release-notes",
	"/api/updates/release-notes/assets/",
	"/api/updates/stream",
	"/api/updates/plan",
	"/api/updates/pro-runtime",
	"/api/updates/pro-runtime/apply",
	"/api/updates/history",
	"/api/updates/history/entry",
	"/api/infra-updates",
	"/api/infra-updates/summary",
	"/api/infra-updates/check",
	"/api/infra-updates/agent/",
	"/api/infra-updates/",
	"/api/config/nodes",
	"/api/security/validate-bootstrap-token",
	"/api/config/nodes/test-config",
	"/api/config/nodes/test-connection",
	"/api/config/nodes/",
	"/api/connections",
	"GET /api/runtime/inventory-sources",
	"/api/connections/probe",
	"/api/availability-targets",
	"/api/availability-targets/docker-suggestions",
	"/api/availability-targets/test",
	"/api/availability-targets/",
	"/api/push/",
	"/api/truenas/connections",
	"/api/truenas/connections/preview",
	"/api/truenas/connections/test",
	"/api/truenas/connections/",
	"/api/vmware/connections",
	"/api/vmware/connections/preview",
	"/api/vmware/connections/test",
	"/api/vmware/connections/",
	"/api/admin/profiles/",
	"/api/config/system",
	"/api/runtime/branding",
	"/api/runtime/display",
	"/api/system/settings/telemetry-preview",
	"/api/system/settings/telemetry-reset-id",
	"/api/system/mock-mode",
	"/api/license/status",
	"/api/webhooks/stripe",
	"/api/license/features",
	"/api/license/activate",
	"/api/license/clear",
	"POST /api/license/trials/companion/request",
	"POST /api/license/trials/companion/confirm",
	"GET /api/license/runtime-capabilities",
	"GET /api/license/commercial-posture",
	"GET /api/license/entitlements",
	"GET /api/license/monitored-system-ledger",
	"POST /api/license/monitored-system-ledger/explain",
	"POST /api/license/monitored-system-ledger/preview",
	"GET /auth/license-purchase-start",
	"GET /api/orgs",
	"POST /api/orgs",
	"GET /api/orgs/{id}",
	"PUT /api/orgs/{id}",
	"DELETE /api/orgs/{id}",
	"GET /api/orgs/{id}/members",
	"POST /api/orgs/{id}/members",
	"DELETE /api/orgs/{id}/members/{userId}",
	"GET /api/orgs/{id}/invitations",
	"DELETE /api/orgs/{id}/invitations/{userId}",
	"GET /api/org-invitations",
	"POST /api/org-invitations/{id}/accept",
	"DELETE /api/org-invitations/{id}",
	"GET /api/orgs/{id}/shares",
	"GET /api/orgs/{id}/shares/incoming",
	"POST /api/orgs/{id}/shares/incoming/{shareId}/accept",
	"POST /api/orgs/{id}/shares",
	"DELETE /api/orgs/{id}/shares/incoming/{shareId}",
	"DELETE /api/orgs/{id}/shares/{shareId}",
	"GET /api/audit",
	"GET /api/audit/{$}",
	"GET /api/audit/{id}/verify",
	"GET /api/audit/export",
	"GET /api/audit/summary",
	"GET /api/audit/actions",
	"GET /api/audit/actions/{id}/events",
	"GET /api/audit/exports",
	"GET /api/admin/orgs/{id}/billing-state",
	"PUT /api/admin/orgs/{id}/billing-state",
	"POST /api/admin/orgs/{id}/suspend",
	"POST /api/admin/orgs/{id}/unsuspend",
	"POST /api/admin/orgs/{id}/soft-delete",
	"GET /api/hosted/organizations",
	"POST /api/admin/orgs/{id}/agent-install-command",
	"/api/public/signup",
	"/api/public/magic-link/request",
	"/api/public/magic-link/verify",
	"/api/cloud/handoff/exchange",
	"/auth/cloud-handoff",
	licensePurchaseActivationPath,
	"/api/saml/",
	"/api/admin/roles",
	"/api/admin/roles/",
	"/api/admin/users",
	"/api/admin/users/",
	"GET /api/admin/rbac/integrity",
	"POST /api/admin/rbac/reset-admin",
	"/api/admin/reports/generate",
	"/api/admin/reports/generate-multi",
	"/api/admin/reports/catalog",
	"/api/admin/reports/inventory/vms/export",
	"GET /api/admin/reports/schedules",
	"POST /api/admin/reports/schedules",
	"PUT /api/admin/reports/schedules/{id}",
	"DELETE /api/admin/reports/schedules/{id}",
	"POST /api/admin/reports/schedules/{id}/run",
	"/api/admin/webhooks/audit",
	"/api/security/change-password",
	"/api/security/dev/reset-first-run",
	"/api/logout",
	"/api/login",
	"/api/security/reset-lockout",
	"/api/oidc/",
	"/api/security/sso/providers/test",
	"/api/security/sso/providers/metadata/preview",
	"/api/security/sso/providers",
	"/api/security/sso/providers/",
	"/api/security/tokens/relay-mobile",
	"/api/security/tokens",
	"/api/security/tokens/",
	"/api/security/status",
	"/api/security/quick-setup",
	"/api/security/regenerate-token",
	"/api/security/validate-token",
	"/api/security/apply-restart",
	"/api/security/recovery",
	"/api/config/export",
	"/api/config/import",
	"/api/setup-script",
	"/api/setup-script-url",
	"/api/agent-install-command",
	"/api/auto-register",
	"/api/auto-unregister",
	"/api/discover",
	"/api/test-notification",
	"/api/alerts/",
	"/api/notifications/",
	"/api/notifications/dlq",
	"/api/notifications/queue/stats",
	"/api/notifications/dlq/retry",
	"/api/notifications/dlq/delete",
	"/api/notifications/terminal-failures/retry",
	"/api/notifications/terminal-failures/dismiss",
	"/api/system/settings",
	"/api/system/settings/update",
	"/api/system/ssh-config",
	"/api/system/verify-temperature-ssh",
	"/api/settings/ai",
	"/api/settings/ai/update",
	"/api/ai/test",
	"/api/ai/test/{provider}",
	"/api/ai/models",
	"/api/ai/execute",
	"/api/ai/execute/stream",
	"/api/ai/kubernetes/analyze",
	"/api/ai/investigate-alert",
	"/api/ai/run-command",
	"/api/ai/knowledge",
	"/api/ai/knowledge/save",
	"/api/ai/knowledge/delete",
	"/api/ai/knowledge/export",
	"/api/ai/knowledge/import",
	"/api/ai/knowledge/clear",
	"/api/ai/debug/context",
	"/api/ai/agents",
	"/api/ai/cost/summary",
	"/api/ai/cost/reset",
	"/api/ai/cost/export",
	"GET /api/ai/chatgpt",
	"POST /api/ai/chatgpt/start",
	"POST /api/ai/chatgpt/complete",
	"POST /api/ai/chatgpt/sign-out",
	"/api/ai/oauth/start",
	"/api/ai/oauth/exchange",
	"/api/ai/oauth/callback",
	"/api/ai/oauth/disconnect",
	"/api/ai/patrol/status",
	"/api/ai/patrol/stream",
	"/api/ai/patrol/findings",
	"/api/ai/patrol/objectives",
	"/api/ai/patrol/objectives/",
	"/api/ai/patrol/instructions/read",
	"/api/ai/patrol/app",
	"/api/ai/patrol/rounds",
	"/api/ai/patrol/stop",
	"/api/ai/patrol/updates",
	"/api/ai/patrol/attention",
	"/api/ai/patrol/attention/",
	"/api/ai/patrol/history",
	"/api/ai/patrol/run",
	"/api/ai/patrol/preflight",
	"/api/ai/patrol/readiness",
	"/api/ai/patrol/cost-preview",
	"/api/ai/patrol/model-guidance",
	"/api/ai/patrol/acknowledge",
	"/api/ai/patrol/dismiss",
	"/api/ai/patrol/findings/note",
	"/api/ai/patrol/suppress",
	"/api/ai/patrol/snooze",
	"/api/ai/patrol/resolve",
	"/api/ai/patrol/runs",
	"/api/ai/patrol/runs/",
	"/api/ai/patrol/digest",
	"/api/ai/patrol/suppressions",
	"/api/ai/patrol/suppressions/",
	"/api/ai/patrol/dismissed",
	"/api/ai/patrol/autonomy",
	"/api/ai/patrol/autonomy/acknowledgements",
	"/api/ai/patrol/autonomy/acknowledgements/",
	"/api/ai/findings/",
	"/api/ai/intelligence",
	"/api/ai/intelligence/patterns",
	"/api/ai/intelligence/predictions",
	"/api/ai/intelligence/correlations",
	"/api/ai/intelligence/changes",
	"/api/ai/intelligence/baselines",
	"/api/ai/intelligence/remediations",
	"/api/ai/intelligence/anomalies",
	"/api/ai/intelligence/learning",
	"/api/ai/unified/findings",
	"/api/ai/forecast",
	"/api/ai/forecasts/overview",
	"/api/ai/learning/preferences",
	"/api/ai/proxmox/events",
	"/api/ai/proxmox/correlations",
	"/api/ai/remediation/plans",
	"/api/ai/remediation/plan",
	"/api/ai/remediation/approve",
	"/api/ai/remediation/execute",
	"/api/ai/remediation/rollback",
	"/api/ai/circuit/status",
	"/api/ai/incidents",
	"/api/ai/incidents/",
	"/api/ai/status",
	"/api/ai/workflow-prompts/activity",
	"/api/ai/chat",
	"/api/ai/sessions",
	"/api/ai/sessions/",
	"/api/ai/approvals",
	"/api/ai/approvals/",
	"/api/agent/ws",
	"/api/agent/proxmox-proxy/ws",
	"POST /api/agent/workflow-prompt-activity",
	"POST /api/usage/workload-history",
	"POST /api/usage/infrastructure-map",
	"POST /api/usage/summary",
	"/api/agents/agent/enroll",
	"/api/agents/host/enroll",
	"/api/clusters/",
	"/api/agent-deploy/preflights/",
	"/api/agent-deploy/jobs/",
	"/install.sh",
	"/install.ps1",
	"/download/pulse-agent",
	"/download/pulse-agent-helper",
	"/download/pulse-agent-runner",
	"/api/agent/version",
	"/api/server/info",
	"/ws",
	"/simple-stats",
}

func TestRegisteredTestNotificationStaysWithRequestOrganization(t *testing.T) {
	SetMultiTenantEnabled(true)
	t.Cleanup(func() { SetMultiTenantEnabled(false) })
	t.Setenv("PULSE_DEV", "true")
	for _, orgID := range []string{"org-a", "default", ""} {
		t.Run("org="+orgID, func(t *testing.T) {
			const writeToken = "notification-write.12345678"
			const readToken = "notification-read.12345678"
			writer := newTokenRecord(t, writeToken, []string{config.ScopeSettingsWrite}, nil)
			reader := newTokenRecord(t, readToken, []string{config.ScopeSettingsRead}, nil)
			writer.OrgID, reader.OrgID = orgID, orgID
			cfg := newTestConfigWithTokens(t, writer, reader)
			if orgID != "" && orgID != "default" {
				if err := os.MkdirAll(filepath.Join(cfg.DataPath, "orgs", orgID), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			hub := websocket.NewHub(nil)
			go hub.Run()
			t.Cleanup(hub.Stop)
			server := httptest.NewServer(http.HandlerFunc(hub.HandleWebSocket))
			t.Cleanup(server.Close)
			connect := func(org string) *gorillaws.Conn {
				t.Helper()
				conn, _, err := gorillaws.DefaultDialer.Dial(
					"ws"+strings.TrimPrefix(server.URL, "http")+"?org_id="+org,
					http.Header{"Origin": {server.URL}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { conn.Close() })
				deadline := time.Now().Add(time.Second)
				for hub.GetTenantClientCount(org) == 0 {
					if time.Now().After(deadline) {
						t.Fatalf("client for %q did not register", org)
					}
					time.Sleep(time.Millisecond)
				}
				return conn
			}
			ownerOrg := orgID
			if ownerOrg == "" {
				ownerOrg = "default"
			}
			owner, other := connect(ownerOrg), connect("org-b")
			monitors := monitoring.NewMultiTenantMonitor(cfg, config.NewMultiTenantPersistence(cfg.DataPath), nil)
			t.Cleanup(monitors.Stop)
			router := newTestRouter(t, cfg, nil, monitors, hub, nil, "1.0.0")
			for _, tc := range []struct {
				method, token string
				status        int
			}{
				{http.MethodPost, "", http.StatusUnauthorized},
				{http.MethodPost, readToken, http.StatusForbidden},
				{http.MethodGet, writeToken, http.StatusMethodNotAllowed},
				{http.MethodPost, writeToken, http.StatusOK},
			} {
				req := httptest.NewRequest(tc.method, "/api/test-notification", nil)
				req.Header.Set("X-API-Token", tc.token)
				if orgID != "" {
					req.Header.Set("X-Pulse-Org-ID", orgID)
				}
				rec := httptest.NewRecorder()
				router.Handler().ServeHTTP(rec, req)
				if rec.Code != tc.status {
					t.Fatalf("%s notification status = %d, want %d: %s", tc.method, rec.Code, tc.status, rec.Body.String())
				}
				if tc.status == http.StatusOK {
					var response map[string]string
					if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || response["status"] != "notification sent" {
						t.Fatalf("notification response = %s, decode error = %v", rec.Body.String(), err)
					}
				}
			}
			if err := owner.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			var event websocket.Message
			if err := owner.ReadJSON(&event); err != nil {
				t.Fatalf("read owning organization's notification: %v", err)
			}
			data, ok := event.Data.(map[string]interface{})
			if event.Type != "node_auto_registered" || !ok || data["host"] != "test-node.example.com" || data["hasToken"] != true || event.Timestamp == "" {
				t.Fatalf("notification payload = %#v", event)
			}
			for _, conn := range []*gorillaws.Conn{owner, other} {
				if err := conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
					t.Fatal(err)
				}
				if _, data, err := conn.ReadMessage(); err == nil {
					t.Fatalf("unexpected extra or cross-organization notification: %s", data)
				} else if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
					t.Fatalf("expected open idle connection, got %v", err)
				}
			}
		})
	}
}

// The test notification reaches only the request organization's clients, so
// the route is org-bound: a manager of that organization may send it, a viewer
// may not.
func TestRegisteredTestNotificationAdmitsRequestOrganizationManagers(t *testing.T) {
	SetMultiTenantEnabled(true)
	t.Cleanup(func() { SetMultiTenantEnabled(false) })
	t.Setenv("PULSE_DEV", "true")

	hashed, err := internalauth.HashPassword("Password!1")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	dataDir := t.TempDir()
	cfg := &config.Config{DataPath: dataDir, ConfigPath: dataDir, AuthUser: "platform-admin", AuthPass: hashed}
	mtp := config.NewMultiTenantPersistence(dataDir)
	if err := mtp.SaveOrganization(&models.Organization{
		ID:          "org-a",
		DisplayName: "Org A",
		OwnerUserID: "org-owner",
		Members: []models.OrganizationMember{
			{UserID: "org-owner", Role: models.OrgRoleOwner, AddedAt: time.Now()},
			{UserID: "org-viewer", Role: models.OrgRoleViewer, AddedAt: time.Now()},
		},
	}); err != nil {
		t.Fatalf("save organization: %v", err)
	}
	hub := websocket.NewHub(nil)
	go hub.Run()
	t.Cleanup(hub.Stop)
	monitors := monitoring.NewMultiTenantMonitor(cfg, mtp, nil)
	t.Cleanup(monitors.Stop)
	router := newTestRouter(t, cfg, nil, monitors, hub, nil, "1.0.0")

	for _, tc := range []struct {
		user   string
		status int
	}{
		{"org-owner", http.StatusOK},
		{"org-viewer", http.StatusForbidden},
	} {
		session := "test-notification-" + tc.user + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
		GetSessionStore().CreateSession(session, time.Hour, "agent", "127.0.0.1", tc.user)
		req := httptest.NewRequest(http.MethodPost, "/api/test-notification", nil)
		req.Header.Set("X-CSRF-Token", generateCSRFToken(session))
		req.Header.Set("X-Pulse-Org-ID", "org-a")
		req.AddCookie(&http.Cookie{Name: cookieNameSession, Value: session})
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("%s test notification status = %d, want %d: %s", tc.user, rec.Code, tc.status, rec.Body.String())
		}
	}
}

func TestAgentEventTokenLifecycleDeleteThroughHTTP(t *testing.T) {
	router, cfg, server := newAgentLifecycleRouter(t, time.Hour)
	primary := openAgentLifecycleStream(t, server, agentEventLifecycleToken, "header")
	id := cfg.APITokens[0].ID
	req, _ := http.NewRequest(http.MethodDelete, server.URL+"/api/security/tokens/"+id, nil)
	req.Header.Set("X-API-Token", agentEventControlToken)
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("real token deletion = %d: %s", resp.StatusCode, body)
	}
	persisted, err := router.persistence.LoadAPITokens()
	if err != nil || len(persisted) != 1 || persisted[0].ID == id {
		t.Fatalf("revocation was not persisted: %v, %d tokens", err, len(persisted))
	}
	router.agentEventBroadcaster.PublishFindingCreated("", AgentEventFindingCreatedPayload{FindingID: "after-durable-revoke"})
	primary.wantClosed(t)

	req, _ = http.NewRequest(http.MethodGet, server.URL+"/api/agent/events", nil)
	req.Header.Set("X-API-Token", agentEventLifecycleToken)
	resp, err = server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked reconnect = %d, want 401", resp.StatusCode)
	}
}

func TestAgentHistoryPreservesAdmittedReaders(t *testing.T) {
	for _, kind := range []string{"monitoring", "executor", "wildcard", "scope_added", "session", "proxy"} {
		t.Run(kind, func(t *testing.T) {
			scopes := []string{config.ScopeMonitoringRead, config.ScopeSettingsRead}
			private := kind != "monitoring" && kind != "scope_added"
			if kind == "executor" {
				scopes = append(scopes, config.ScopeAIExecute)
			} else if kind == "wildcard" {
				scopes = []string{config.ScopeWildcard}
			}
			f := newHistoryAuthorityFixture(t, scopes)
			raw, transport := historyAuthorityToken, "bearer"
			if kind == "session" {
				raw, transport = "history-authority-unchanged-session", "session"
				GetSessionStore().CreateSession(raw, time.Hour, "fixture", "127.0.0.1", f.router.config.AuthUser)
				t.Cleanup(func() { GetSessionStore().DeleteSession(raw) })
			} else if kind == "proxy" {
				transport = "proxy"
			}
			control := f.begin(t, historyAuthorityControl, "header")
			primary := f.begin(t, raw, transport)
			config.Mu.Lock()
			if kind == "session" || kind == "proxy" {
				f.router.config.RemoveAPIToken(f.router.config.APITokens[0].ID)
			} else {
				f.router.config.APITokens[0].Scopes = []string{config.ScopeMonitoringRead}
				if private || kind == "scope_added" {
					f.router.config.APITokens[0].Scopes = append(f.router.config.APITokens[0].Scopes, config.ScopeAIExecute)
				}
			}
			config.Mu.Unlock()
			f.provider.unblock()
			readHistoryAuthorityResult(t, primary, http.StatusOK, private)
			readHistoryAuthorityResult(t, control, http.StatusOK, true)
			if f.stored(t) != f.original {
				t.Error("read rewrote canonical history")
			}
		})
	}
}

func TestMetricHistoryPreservesAdmittedReaders(t *testing.T) {
	for _, entry := range []string{"chart", "agent"} {
		for _, kind := range []string{"monitoring", "execution_removed", "scope_added", "wildcard", "session", "proxy"} {
			t.Run(entry+"/"+kind, func(t *testing.T) {
				scopes := []string{config.ScopeMonitoringRead, config.ScopeSettingsRead}
				if kind == "execution_removed" {
					scopes = append(scopes, config.ScopeAIExecute)
				}
				if kind == "wildcard" {
					scopes = []string{config.ScopeWildcard}
				}
				f := newMetricAuthorityFixture(t, entry, scopes)
				raw, transport := metricAuthorityToken, "bearer"
				if kind == "session" {
					raw, transport = "metric-authority-unchanged-session", "session"
					GetSessionStore().CreateSession(raw, time.Hour, "fixture", "127.0.0.1", f.router.config.AuthUser)
					t.Cleanup(func() { GetSessionStore().DeleteSession(raw) })
				} else if kind == "proxy" {
					transport = "proxy"
				}
				control := f.begin(t, metricAuthorityControl, "header")
				primary := f.begin(t, raw, transport)
				config.Mu.Lock()
				if kind == "session" || kind == "proxy" {
					f.router.config.RemoveAPIToken(f.router.config.APITokens[0].ID)
				} else {
					f.router.config.APITokens[0].Scopes = []string{config.ScopeMonitoringRead}
					if kind == "scope_added" {
						f.router.config.APITokens[0].Scopes = append(f.router.config.APITokens[0].Scopes, config.ScopeAIExecute)
					}
				}
				config.Mu.Unlock()
				f.provider.unblock()
				readMetricAuthorityResult(t, primary, http.StatusOK)
				readMetricAuthorityResult(t, control, http.StatusOK)
			})
		}
	}
}
