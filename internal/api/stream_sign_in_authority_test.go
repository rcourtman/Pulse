package api

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

const demotedStreamUser = "sso:stream-admin@example.invalid"

// recheckAdminRoleOnEveryWrite removes the reuse window. Call it before the
// router starts, so no open stream is reading the interval.
func recheckAdminRoleOnEveryWrite(t *testing.T) {
	t.Helper()
	previous := adminRoleRecheckInterval
	adminRoleRecheckInterval = 0
	t.Cleanup(func() { adminRoleRecheckInterval = previous })
}

// recheckIdleStreamsQuickly shortens the periodic authority recheck for a test
// that waits one out, and pins the product's bound. Call it first, from a test
// that is not parallel: the interval is restored after the streams are closed.
func recheckIdleStreamsQuickly(t *testing.T) {
	t.Helper()
	previous := streamAuthorityRecheckInterval
	if previous != 15*time.Second {
		t.Fatalf("idle streams are rechecked every %s, want 15s", previous)
	}
	streamAuthorityRecheckInterval = 50 * time.Millisecond
	t.Cleanup(func() { streamAuthorityRecheckInterval = previous })
}

func setStreamUserRole(t *testing.T, manager internalauth.Manager, user, role string) {
	t.Helper()
	if err := manager.UpdateUserRoles(user, []string{role}); err != nil {
		t.Fatal(err)
	}
}

func writeLogLine(t *testing.T, line string) {
	t.Helper()
	if _, err := logging.GetBroadcaster().Write([]byte(line)); err != nil {
		t.Fatal(err)
	}
}

func createStreamSession(t *testing.T, user string) string {
	t.Helper()
	session := "synthetic-" + strings.ReplaceAll(t.Name(), "/", "-") + "-" + user
	GetSessionStore().CreateSession(session, time.Hour, "fixture", "127.0.0.1", user)
	t.Cleanup(func() { GetSessionStore().DeleteSession(session) })
	return session
}

func TestLogStreamEndsWhenAdministratorRoleIsRemoved(t *testing.T) {
	recheckAdminRoleOnEveryWrite(t)
	_, cfg, server := newLogStreamRouter(t)
	config.Mu.Lock()
	cfg.AuthUser = "log-admin"
	config.Mu.Unlock()
	manager := installTestRBACManager(t)
	setStreamUserRole(t, manager, demotedStreamUser, internalauth.RoleAdmin)

	reader := openLogStream(t, server, createStreamSession(t, demotedStreamUser), "session")
	const kept = "line-while-still-administrator"
	writeLogLine(t, kept)
	readLogStreamMarker(t, reader, kept)

	setStreamUserRole(t, manager, demotedStreamUser, internalauth.RoleViewer)
	const withheld = "line-after-losing-administrator"
	writeLogLine(t, withheld)
	wantLogStreamClosed(t, reader, withheld)
}

func openBasicStream(t *testing.T, server *httptest.Server, path, username, password string) *bufio.Reader {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
	req.SetBasicAuth(username, password)
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("stream admission = %d: %s", resp.StatusCode, body)
	}
	return bufio.NewReader(resp.Body)
}

func setStreamPassword(t *testing.T, cfg *config.Config, username, password string) {
	t.Helper()
	hash, err := internalauth.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	config.Mu.Lock()
	cfg.AuthUser, cfg.AuthPass = username, hash
	config.Mu.Unlock()
}

func TestLogStreamEndsWhenThePasswordChanges(t *testing.T) {
	for _, idle := range []bool{false, true} {
		name := "next line"
		if idle {
			// Nothing is logged: the periodic recheck has to end it.
			name = "idle"
		}
		t.Run(name, func(t *testing.T) {
			if idle {
				recheckIdleStreamsQuickly(t)
			}
			_, cfg, server := newLogStreamRouter(t)
			setStreamPassword(t, cfg, "log-admin", "Synthetic-first-pass-1")
			reader := openBasicStream(t, server, "/api/logs/stream", "log-admin", "Synthetic-first-pass-1")
			kept := uniqueLogMarker("line-with-the-current-password")
			writeLogLine(t, kept)
			readLogStreamMarker(t, reader, kept)

			setStreamPassword(t, cfg, "log-admin", "Synthetic-second-pass-2")
			withheld := uniqueLogMarker("line-after-the-password-changed")
			if !idle {
				writeLogLine(t, withheld)
			}
			wantLogStreamClosed(t, reader, withheld)
		})
	}
}

func TestProtectedReadStreamsEndWhenThePersonLosesAccess(t *testing.T) {
	recheckAdminRoleOnEveryWrite(t)
	for _, kind := range protectedReadKinds {
		t.Run(kind+"/role", func(t *testing.T) {
			f := newProtectedReadFixture(t, []string{config.ScopeSettingsRead})
			manager := installTestRBACManager(t)
			setStreamUserRole(t, manager, demotedStreamUser, internalauth.RoleAdmin)
			reader := f.open(t, kind, createStreamSession(t, demotedStreamUser), "session")
			f.emit(kind, "while-administrator")
			readProtectedMarker(t, reader, "while-administrator")

			setStreamUserRole(t, manager, demotedStreamUser, internalauth.RoleViewer)
			f.emit(kind, "after-demotion")
			if kind == "patrol" {
				// Every signed-in user may follow Patrol.
				readProtectedMarker(t, reader, "after-demotion")
				return
			}
			protectedReaderEOF(t, reader, "after-demotion")
		})
		t.Run(kind+"/password", func(t *testing.T) {
			f := newProtectedReadFixture(t, []string{config.ScopeSettingsRead})
			setStreamPassword(t, f.cfg, "stream-admin", "Synthetic-first-pass-1")
			reader := openBasicStream(t, f.server, protectedReadPath(kind), "stream-admin", "Synthetic-first-pass-1")
			f.emit(kind, "with-current-password")
			readProtectedMarker(t, reader, "with-current-password")

			setStreamPassword(t, f.cfg, "stream-admin", "Synthetic-second-pass-2")
			f.emit(kind, "after-password-change")
			protectedReaderEOF(t, reader, "after-password-change")
		})
	}
}

func TestPatrolStreamWithholdsToolOutputAfterDemotion(t *testing.T) {
	f := newProtectedReadFixture(t, []string{config.ScopeAIExecute})
	manager := installTestRBACManager(t)
	setStreamUserRole(t, manager, demotedStreamUser, internalauth.RoleAdmin)
	reader := f.open(t, "patrol", createStreamSession(t, demotedStreamUser), "session")
	toolEnd := func(id, output string) {
		f.patrol.DebugBroadcastStreamEvent(ai.PatrolStreamEvent{Type: "tool_end", ToolID: id, ToolOutput: output})
	}
	toolEnd("first-tool", "host-output-while-administrator")
	readProtectedMarker(t, reader, "host-output-while-administrator")

	setStreamUserRole(t, manager, demotedStreamUser, internalauth.RoleViewer)
	// The sign-in settings can change while events flow.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			config.Mu.Lock()
			f.cfg.AuthUser = "stream-admin"
			config.Mu.Unlock()
		}
	}()
	defer func() { <-done }()
	toolEnd("second-tool", "host-output-after-demotion")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("Patrol stream ended for a signed-in user: %v", err)
		}
		if strings.Contains(line, "host-output-after-demotion") {
			t.Fatal("tool output reached a reader who may no longer see it")
		}
		if strings.Contains(line, "second-tool") {
			return
		}
	}
}

func TestMonitoringSocketAuthorizationEndsWhenThePasswordChanges(t *testing.T) {
	cfg := &config.Config{}
	setStreamPassword(t, cfg, "admin", "Synthetic-first-pass-1")
	req := httptest.NewRequest(http.MethodGet, "/ws", nil)
	req.SetBasicAuth("admin", "Synthetic-first-pass-1")
	if !CheckAuth(cfg, httptest.NewRecorder(), req) {
		t.Fatal("current password refused")
	}
	allowed := monitoringWebSocketAuthorization(cfg, req)
	if allowed == nil || !allowed() {
		t.Fatal("socket must start allowed")
	}
	setStreamPassword(t, cfg, "admin", "Synthetic-second-pass-2")
	if allowed() {
		t.Fatal("socket kept its access after the password changed")
	}
}

func TestAdminRoleRevalidatorFollowsOrganizationRole(t *testing.T) {
	installTestRBACManager(t)
	enableSharedMultiOrgForTest(t)
	recheckAdminRoleOnEveryWrite(t)
	persistence, checker := newOrgAccessFixture(t, false)
	saveRole := func(role models.OrganizationRole) *models.Organization {
		t.Helper()
		org, err := persistence.LoadOrganization("acme")
		if err != nil {
			t.Fatal(err)
		}
		for i := range org.Members {
			if org.Members[i].UserID == "bob" {
				org.Members[i].Role = role
			}
		}
		if err := persistence.SaveOrganization(org); err != nil {
			t.Fatal(err)
		}
		return org
	}
	cfg := &config.Config{AuthUser: orgAccessTestAdmin}
	open := func(rule streamAdminRule) func() bool {
		t.Helper()
		org := saveRole(models.OrgRoleAdmin)
		req := httptest.NewRequest(http.MethodGet, "/api/agent-deploy/jobs/x/events", nil)
		req.AddCookie(&http.Cookie{Name: cookieNameSession, Value: createStreamSession(t, "bob")})
		ctx := context.WithValue(req.Context(), OrgIDContextKey, "acme")
		ctx = context.WithValue(ctx, OrgContextKey, org)
		return adminRoleRevalidator(cfg, req.WithContext(withOrgAccessChecker(ctx, checker)), rule)
	}

	orgAdmin := open(streamForOrgAdmin)
	if !orgAdmin() || !orgAdmin() {
		t.Fatal("an organization administrator keeps their organization's streams")
	}
	if open(streamForInstanceAdmin)() {
		t.Fatal("an organization administrator is not an instance administrator")
	}
	saveRole(models.OrgRoleViewer)
	if orgAdmin() {
		t.Fatal("stream kept going after the organization role was removed")
	}
	saveRole(models.OrgRoleAdmin)
	if orgAdmin() {
		t.Fatal("an ended stream must stay ended")
	}
}

func TestAdminRoleRevalidatorReusesAGrantBriefly(t *testing.T) {
	manager := installTestRBACManager(t)
	setStreamUserRole(t, manager, demotedStreamUser, internalauth.RoleAdmin)
	req := httptest.NewRequest(http.MethodGet, "/api/logs/stream", nil)
	req.AddCookie(&http.Cookie{Name: cookieNameSession, Value: createStreamSession(t, demotedStreamUser)})
	allowed := adminRoleRevalidator(&config.Config{AuthUser: "admin"}, req, streamForInstanceAdmin)
	if !allowed() {
		t.Fatal("administrator refused")
	}
	setStreamUserRole(t, manager, demotedStreamUser, internalauth.RoleViewer)
	if !allowed() {
		t.Fatal("a granted check should be reused within the interval")
	}
	if adminRoleRevalidator(&config.Config{}, req, streamForSignedIn) != nil {
		t.Fatal("a route without an administrator rule must not get one")
	}
}
