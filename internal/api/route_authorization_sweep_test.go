package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// These tables are the only way past TestEveryRegisteredRouteRefusesCallers.
// The test asks the running router for its routes, so a route registered
// anywhere, however it is written, is swept. Each entry says why the caller is
// let in; an entry nothing needs any more fails the test too.

// sweepPublicRoutes answer a caller who has not signed in.
var sweepPublicRoutes = map[string]string{
	"/api/health":                            "liveness probe",
	"/api/version":                           "version probe before sign-in",
	"/api/server/info":                       "installer needs it before it holds a token",
	"/api/agent/version":                     "agents check for updates before they authenticate",
	"/api/agent/capabilities":                "static discovery manifest, no instance data",
	"/api/agent/ws":                          "agent token is checked in the registration message",
	"/api/agent/proxmox-proxy/ws":            "agent token is checked in the registration message",
	"/api/login":                             "signs the caller in",
	"/api/security/status":                   "sign-in page needs it; details are withheld until signed in",
	"/api/security/quick-setup":              "first-run setup checks the bootstrap token or a session itself",
	"/api/security/validate-bootstrap-token": "checks the bootstrap token",
	"/api/security/recovery":                 "checks loopback or a recovery token itself",
	"/api/setup-script":                      "script text only; it asks for a setup token",
	"/api/auto-register":                     "checks the one-time setup token itself",
	"/api/auto-unregister":                   "checks the one-time setup token itself",
	"/api/config/export":                     "runs its own stricter check",
	"/api/config/import":                     "runs its own stricter check",
	"/api/push/":                             "the heartbeat token is in the path",
	"/api/oidc/":                             "sign-in and callback",
	"/api/saml/":                             "sign-in, ACS, metadata and logout",
	"/api/ai/oauth/callback":                 "provider redirect",
	"/api/public/signup":                     "hosted sign-up, 404 elsewhere",
	"/api/cloud/handoff/exchange":            "signed handoff token",
	"/api/webhooks/stripe":                   "signature is checked",
	"/auth/cloud-handoff":                    "signed handoff token",
	"/auth/license-purchase-activate":        "checkout return with a one-time token",
	"/install.sh":                            "installer",
	"/install.ps1":                           "installer",
	"/download/pulse-agent":                  "agent binary",
	"/download/pulse-agent-helper":           "agent binary",
	"/download/pulse-agent-runner":           "agent binary",
}

// sweepUnscopedRoutes answer any valid API token, whatever its scopes.
var sweepUnscopedRoutes = map[string]string{
	"/api/logout":                           "ends the caller's own session",
	"/simple-stats":                         "static page; the data it loads is scoped",
	"/api/license/features":                 "feature flags the app shell needs",
	"GET /api/license/runtime-capabilities": "feature flags the app shell needs",
	"GET /api/license/commercial-posture":   "plan state the app shell needs",
	"GET /api/license/entitlements":         "plan state the app shell needs",
}

const (
	sweepReadOverPost = "reads only; the query is in the body"
	sweepAnyMethod    = "reads only; the handler does not look at the method"
	sweepUsageCounter = "counts a use of a page the caller can see; rejects unknown names"
)

// sweepReadTokenWrites answer a write method from a token holding only read
// scopes.
var sweepReadTokenWrites = map[string]string{
	"/api/admin/reports/generate":                       sweepReadOverPost,
	"/api/admin/reports/generate-multi":                 sweepReadOverPost,
	"/api/availability-history":                         sweepReadOverPost,
	"/api/alerts/":                                      "two previews " + sweepReadOverPost,
	"/api/security/sso/providers/metadata/preview":      sweepReadOverPost,
	"POST /api/license/monitored-system-ledger/explain": sweepReadOverPost,
	"POST /api/license/monitored-system-ledger/preview": sweepReadOverPost,
	"POST /api/onboarding/validate":                     sweepReadOverPost,
	"/api/diagnostics":                                  sweepAnyMethod,
	"/api/logs/download":                                sweepAnyMethod,
	"/api/updates/stream":                               "reads only; the handler takes GET alone",
	"/api/logs/stream":                                  sweepAnyMethod,
	"/debug/pprof":                                      sweepAnyMethod,
	"/debug/pprof/":                                     sweepAnyMethod,
	"/debug/pprof/cmdline":                              sweepAnyMethod,
	"/debug/pprof/profile":                              sweepAnyMethod,
	"/debug/pprof/symbol":                               sweepAnyMethod,
	"/debug/pprof/trace":                                sweepAnyMethod,
	"/simple-stats":                                     sweepAnyMethod,
	"/ws":                                               "not an upgrade request",
	"/api/logout":                                       "ends the caller's own session",
	"POST /api/agent/workflow-prompt-activity":          sweepUsageCounter,
	"POST /api/usage/infrastructure-map":                sweepUsageCounter,
	"POST /api/usage/summary":                           sweepUsageCounter,
	"POST /api/usage/workload-history":                  sweepUsageCounter,
}

const (
	sweepViewerTriage = "documented: any signed-in user may triage and annotate"
	sweepOrgHandler   = "the handler applies the organization role"
	sweepRetired      = "retired endpoint, never acts"
)

// sweepViewerWrites answer a write method from a signed-in organization viewer.
var sweepViewerWrites = map[string]string{
	"/api/agents/metadata/":                                    sweepViewerTriage,
	"/api/docker/metadata/":                                    sweepViewerTriage,
	"/api/docker/runtimes/metadata/":                           sweepViewerTriage,
	"/api/guests/metadata/":                                    sweepViewerTriage,
	"/api/alerts/":                                             sweepViewerTriage + "; policy changes are refused",
	"/api/ai/patrol/acknowledge":                               sweepViewerTriage,
	"/api/ai/patrol/dismiss":                                   sweepViewerTriage,
	"/api/ai/patrol/resolve":                                   sweepViewerTriage,
	"/api/ai/patrol/snooze":                                    sweepViewerTriage,
	"/api/resources/{id}/operator-state":                       sweepViewerTriage + "; remediation policy is refused",
	"POST /api/resources/{id}/maintenance-verifications/rerun": sweepViewerTriage,
	"POST /api/maintenance-verifications/{reportId}/review":    sweepViewerTriage,
	"/api/ai/findings/":                                        "the one live write is refused; the other is retired",
	"/api/ai/remediation/plan":                                 sweepRetired,
	"/api/ai/remediation/approve":                              sweepRetired,
	"/api/ai/chat":                                             "the caller's own Assistant session",
	"/api/ai/sessions":                                         "the caller's own Assistant session",
	"/api/ai/patrol/stream":                                    sweepAnyMethod,
	"/api/agents/agent/enroll":                                 "needs the one-time deployment token; rejected after the body check",
	"/api/agents/host/enroll":                                  "needs the one-time deployment token; rejected after the body check",
	"/api/ai/sessions/":                                        "the caller's own Assistant session",
	"/api/ai/status":                                           sweepAnyMethod,
	"/api/ai/workflow-prompts/activity":                        sweepUsageCounter,
	"POST /api/agent/workflow-prompt-activity":                 sweepUsageCounter,
	"POST /api/usage/infrastructure-map":                       sweepUsageCounter,
	"POST /api/usage/summary":                                  sweepUsageCounter,
	"POST /api/usage/workload-history":                         sweepUsageCounter,
	"/api/availability-history":                                sweepReadOverPost,
	"POST /api/license/monitored-system-ledger/explain":        sweepReadOverPost,
	"POST /api/license/monitored-system-ledger/preview":        sweepReadOverPost,
	"/simple-stats":                                            sweepAnyMethod,
	"/ws":                                                      "not an upgrade request",
	"/api/logout":                                              "ends the caller's own session",
	"/api/agents/action-runner/credential/activation":          "needs the runner's own token; rejected after the body check",
	"POST /api/orgs":                                           sweepOrgHandler,
	"POST /api/org-invitations/{id}/accept":                    sweepOrgHandler,
	"DELETE /api/org-invitations/{id}":                         sweepOrgHandler,
}

// sweepViewerSettingsReads need settings:read from a token, yet answer a
// signed-in organization viewer. Token scopes do not bind sessions, so a
// settings route behind RequireAuth alone would otherwise be open to viewers.
var sweepViewerSettingsReads = map[string]string{
	"GET /api/orgs":                      "the caller's own organizations",
	"GET /api/orgs/{id}":                 sweepOrgHandler,
	"GET /api/orgs/{id}/members":         sweepOrgHandler,
	"GET /api/orgs/{id}/shares":          sweepOrgHandler,
	"GET /api/orgs/{id}/shares/incoming": sweepOrgHandler,
	"GET /api/org-invitations":           "the caller's own invitations",
}

// sweepSubroutes names paths that a prefix route tells apart itself.
var sweepSubroutes = map[string][]string{
	"/api/alerts/": {
		"GET config", "PUT config", "GET active", "GET history", "DELETE history", "GET incidents",
		"POST incidents/note", "POST activate", "PUT deadman/config", "PUT intent-policies", "POST backup-preview",
		"POST intent-policies/preview", "POST history/durability/acknowledgement", "POST acknowledge",
		"POST unacknowledge", "POST snooze", "POST unsnooze", "POST clear", "POST bulk/acknowledge", "POST bulk/clear",
	},
	"/api/notifications/": {
		"GET email", "PUT email", "GET apprise", "PUT apprise", "GET webhooks", "POST webhooks", "POST webhooks/test",
		"PUT webhooks/x1", "DELETE webhooks/x1", "GET health", "GET delivery-log", "POST test", "GET rehearsals",
		"POST rehearsals",
	},
	"/api/agents/agent/":            {"GET x1/config", "PATCH x1/config", "POST x1/allow-reenroll"},
	"/api/agents/host/":             {"GET x1/config", "PATCH x1/config", "POST x1/allow-reenroll"},
	"/api/ai/findings/":             {"GET x1/investigation", "GET x1/investigation/messages", "POST x1/reinvestigate", "POST x1/reapprove"},
	"/api/ai/sessions/":             {"GET x1/messages", "POST x1/abort"},
	"/api/ai/approvals/":            {"POST x1/approve", "POST x1/deny"},
	"/api/security/tokens/":         {"POST x1/rotate"},
	"/api/availability-targets/":    {"POST x1/test"},
	"/api/truenas/connections/":     {"POST x1/test", "POST x1/preview"},
	"/api/vmware/connections/":      {"POST x1/test", "POST x1/preview"},
	"/api/config/nodes/":            {"POST x1/test", "POST x1/refresh-cluster"},
	"/api/clusters/":                {"GET x1/agent-deploy/candidates", "POST x1/agent-deploy/preflights", "POST x1/agent-deploy/jobs"},
	"/api/agent-deploy/preflights/": {"GET x1/events"},
	"/api/agent-deploy/jobs/":       {"GET x1/events", "POST x1/cancel", "POST x1/retry"},
}

type sweepProbe struct {
	pattern, method, path string
	// asset marks a path ending like a script, which the router's first check
	// takes for the public frontend. Only the route's own check guards it.
	asset bool
}

func (p sweepProbe) write() bool { return p.method != http.MethodGet }

// registeredPatterns reads the patterns out of the router's mux, which offers
// no way to list them. If a Go release changes the mux, this fails loudly:
// the caller checks the result against the written inventory.
func registeredPatterns(mux *http.ServeMux) []string {
	var patterns []string
	var walk func(reflect.Value)
	walk = func(node reflect.Value) {
		if pattern := node.FieldByName("pattern"); !pattern.IsNil() {
			patterns = append(patterns, pattern.Elem().FieldByName("str").String())
		}
		for _, name := range []string{"multiChild", "emptyChild"} {
			if child := node.FieldByName(name); !child.IsNil() {
				walk(child.Elem())
			}
		}
		children := node.FieldByName("children")
		if few := children.FieldByName("s"); few.Len() > 0 {
			for i := range few.Len() {
				walk(few.Index(i).FieldByName("value").Elem())
			}
		}
		for entries := children.FieldByName("m").MapRange(); entries.Next(); {
			walk(entries.Value().Elem())
		}
	}
	walk(reflect.ValueOf(mux).Elem().FieldByName("tree"))
	slices.Sort(patterns)
	return patterns
}

func sweepProbes(patterns []string) []sweepProbe {
	var probes []sweepProbe
	for _, pattern := range patterns {
		methods := []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
		path := pattern
		if method, rest, ok := strings.Cut(pattern, " "); ok {
			methods, path = []string{method}, rest
		}
		// The viewer's own organization, so an organization route answers about
		// the role rather than about an unknown organization.
		path = strings.Replace(path, "/orgs/{id}", "/orgs/org-a", 1)
		for strings.Contains(path, "{") {
			open, end := strings.Index(path, "{"), strings.Index(path, "}")
			path = path[:open] + "x1" + path[end+1:]
		}
		add := func(method, path string, asset bool) {
			probes = append(probes, sweepProbe{pattern: pattern, method: method, path: path, asset: asset})
		}
		for _, method := range methods {
			if strings.HasSuffix(path, "/") {
				add(method, path+"x1", false)
				add(method, path+"x1.js", true)
			} else {
				add(method, path, false)
			}
		}
		for _, subroute := range sweepSubroutes[pattern] {
			method, rest, _ := strings.Cut(subroute, " ")
			add(method, path+rest, false)
		}
	}
	return probes
}

func TestEveryRegisteredRouteRefusesCallers(t *testing.T) {
	// The agent deployment routes exist only beside a monitor.
	organizations := notificationAuthorityRouter(t)
	monitor, state, _ := newTestMonitor(t)
	syncTestResourceStore(t, monitor, state)
	router := newTestRouter(t, organizations.config, monitor, organizations.mtMonitor, nil, nil, "1.0.0")
	const (
		orgToken  = "sweep-org-a-everything.12345678"
		readToken = "sweep-read-only.12345678"
		noneToken = "sweep-no-scope.12345678"
	)
	orgRecord := newTokenRecord(t, orgToken, []string{config.ScopeWildcard}, nil)
	orgRecord.OrgID = "org-a"
	config.Mu.Lock()
	router.config.APITokens = []config.APITokenRecord{
		orgRecord,
		newTokenRecord(t, readToken, []string{
			config.ScopeMonitoringRead, config.ScopeSettingsRead, config.ScopeAuditRead, config.ScopeAgentConfigRead,
		}, nil),
		newTokenRecord(t, noneToken, []string{"sweep:nothing"}, nil),
	}
	router.config.SortAPITokens()
	config.Mu.Unlock()

	patterns := registeredPatterns(router.mux)
	registered := sliceToSet(t, patterns, "registered patterns")
	for _, pattern := range allRouteAllowlist {
		// Registered only by a hosted runtime.
		if strings.HasPrefix(pattern, "/api/public/magic-link/") {
			continue
		}
		if _, ok := registered[pattern]; !ok {
			t.Errorf("%s is in the route inventory but was not found in the running router", pattern)
		}
	}
	for pattern := range sweepSubroutes {
		if _, ok := registered[pattern]; !ok {
			t.Errorf("sweepSubroutes names %s, which is not registered", pattern)
		}
	}
	probes := sweepProbes(patterns)

	// Nothing a handler starts for an admitted probe may outlive the probe or
	// reach the network.
	ended, end := context.WithCancel(context.Background())
	end()
	sent := 0
	send := func(t *testing.T, probe sweepProbe, sign func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		body := ""
		if probe.write() {
			body = "{}"
		}
		req := httptest.NewRequest(probe.method, probe.path, strings.NewReader(body)).WithContext(ended)
		req.Header.Set("Content-Type", "application/json")
		// A new address each time, so the rate limits never answer instead.
		sent++
		req.RemoteAddr = fmt.Sprintf("198.18.%d.%d:4000", sent/250, sent%250+1)
		if sign != nil {
			sign(req)
		}
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		if rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "CSRF") || rec.Code == http.StatusTooManyRequests {
			t.Fatalf("%s %s was stopped before the check under test: %d %s", probe.method, probe.path, rec.Code, rec.Body.String())
		}
		return rec
	}
	token := func(raw, org string) func(*http.Request) {
		return func(req *http.Request) {
			req.Header.Set("X-API-Token", raw)
			if org != "" {
				req.Header.Set("X-Pulse-Org-ID", org)
			}
		}
	}
	session, csrf, sessions := "", "", 0
	viewer := func(org string) func(*http.Request) {
		return func(req *http.Request) {
			// One session serves until a probe signs it out.
			if session == "" || !ValidateSession(session) {
				sessions++
				session = fmt.Sprintf("sweep-viewer-%d", sessions)
				GetSessionStore().CreateSession(session, time.Hour, "agent", "127.0.0.1", "org-a-viewer")
				csrf = generateCSRFToken(session)
			}
			req.AddCookie(&http.Cookie{Name: cookieNameSession, Value: session})
			req.AddCookie(&http.Cookie{Name: CookieNameCSRF, Value: csrf})
			req.Header.Set("X-CSRF-Token", csrf)
			req.Header.Set("X-Pulse-Org-ID", org)
		}
	}

	// sweep sends each selected probe and reports the ones let in without an
	// entry in allowed, and the entries no probe needed.
	sweep := func(t *testing.T, allowed map[string]string, pick func(sweepProbe) bool, sign func(*http.Request), refused func(sweepProbe, *httptest.ResponseRecorder) bool) {
		t.Helper()
		used := map[string]bool{}
		swept := 0
		for _, probe := range probes {
			if !pick(probe) {
				continue
			}
			swept++
			rec := send(t, probe, sign)
			if refused(probe, rec) {
				continue
			}
			used[probe.pattern] = true
			if allowed[probe.pattern] == "" {
				t.Errorf("%s %s (route %q) let this caller in: %d %.200s", probe.method, probe.path, probe.pattern, rec.Code, rec.Body.String())
			}
		}
		if swept == 0 {
			t.Fatal("no route was swept")
		}
		for pattern := range allowed {
			if !used[pattern] {
				t.Errorf("%q is listed as let in, but no probe got in; remove it", pattern)
			}
		}
	}
	protected := func(probe sweepProbe) bool { return sweepPublicRoutes[probe.pattern] == "" }
	dispatchMiss := func(rec *httptest.ResponseRecorder) bool {
		return rec.Code == http.StatusMethodNotAllowed ||
			rec.Code == http.StatusNotFound && strings.TrimSpace(rec.Body.String()) == "Not found"
	}
	denied := func(probe sweepProbe, rec *httptest.ResponseRecorder) bool {
		return rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized || dispatchMiss(rec)
	}

	t.Run("not signed in", func(t *testing.T) {
		sweep(t, sweepPublicRoutes, func(probe sweepProbe) bool {
			// Three probes run git or read build output to answer.
			return protected(probe) || probe.write() || probe.pattern == "/api/health"
		}, nil, func(probe sweepProbe, rec *httptest.ResponseRecorder) bool {
			return rec.Code == http.StatusUnauthorized || probe.asset && protected(probe) && dispatchMiss(rec)
		})
	})
	t.Run("token without a usable scope", func(t *testing.T) {
		sweep(t, sweepUnscopedRoutes, protected, token(noneToken, ""), denied)
	})
	t.Run("read-only token writing", func(t *testing.T) {
		sweep(t, sweepReadTokenWrites, func(probe sweepProbe) bool { return protected(probe) && probe.write() }, token(readToken, ""), denied)
	})
	t.Run("viewer writing", func(t *testing.T) {
		sweep(t, sweepViewerWrites, func(probe sweepProbe) bool { return protected(probe) && probe.write() }, viewer("org-a"), denied)
	})
	t.Run("viewer reading settings", func(t *testing.T) {
		sweep(t, sweepViewerSettingsReads, func(probe sweepProbe) bool {
			if !protected(probe) || probe.write() {
				return false
			}
			rec := send(t, probe, token(noneToken, ""))
			return strings.Contains(rec.Body.String(), `"requiredScope":"settings:`)
		}, viewer("org-a"), denied)
	})
	everything := func(probe sweepProbe) bool { return !strings.HasPrefix(probe.path, "/install") || probe.write() }
	onlyForbidden := func(_ sweepProbe, rec *httptest.ResponseRecorder) bool { return rec.Code == http.StatusForbidden }
	for _, caller := range []struct {
		name string
		sign func(*http.Request)
	}{
		{"token of another organization", token(orgToken, "org-b")},
		{"organization token on the default organization", token(orgToken, "default")},
		{"viewer of another organization", viewer("org-b")},
	} {
		t.Run(caller.name, func(t *testing.T) { sweep(t, nil, everything, caller.sign, onlyForbidden) })
	}
}
