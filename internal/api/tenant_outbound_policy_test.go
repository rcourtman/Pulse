package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

// loopbackListener counts connections made to a listener on this server's own
// loopback, standing in for a service that only the instance should reach.
func loopbackListener(t *testing.T) (port int, accepted *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	accepted = &atomic.Int32{}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			conn.Close()
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port, accepted
}

// An organization's owner manages its own connections, but is not the
// instance operator: the routes that make this server connect somewhere must
// not reach the server's own loopback for them. The instance administrator
// still can, so single-tenant installs keep monitoring local services.
func TestTenantAdministratorCannotPointOutboundConnectionsAtLoopback(t *testing.T) {
	router := notificationAuthorityRouter(t)
	port, accepted := loopbackListener(t)
	loopback := "127.0.0.1:" + strconv.Itoa(port)

	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"availability check test", http.MethodPost, "/api/availability-targets/test",
			fmt.Sprintf(`{"name":"loop","targetKind":"service","address":"127.0.0.1","protocol":"tcp","port":%d}`, port)},
		{"availability check over HTTP", http.MethodPost, "/api/availability-targets/test",
			fmt.Sprintf(`{"name":"loop","targetKind":"service","address":"http://%s/api/health","protocol":"http"}`, loopback)},
		{"saved availability check", http.MethodPost, "/api/availability-targets",
			fmt.Sprintf(`{"name":"loop","targetKind":"service","address":"127.0.0.1","protocol":"tcp","port":%d}`, port)},
		{"availability check assigned to an agent", http.MethodPost, "/api/availability-targets",
			fmt.Sprintf(`{"name":"loop","targetKind":"service","address":"127.0.0.1","protocol":"tcp","port":%d,"observationLocationIds":["agent:host-1"]}`, port)},
		{"Proxmox connection test", http.MethodPost, "/api/config/nodes/test-connection",
			fmt.Sprintf(`{"type":"pve","host":"https://%s","tokenName":"root@pam!pulse","tokenValue":"secret"}`, loopback)},
		{"Proxmox credential test", http.MethodPost, "/api/config/nodes/test-config",
			fmt.Sprintf(`{"type":"pbs","host":"https://%s","tokenName":"root@pam!pulse","tokenValue":"secret"}`, loopback)},
		{"Proxmox node", http.MethodPost, "/api/config/nodes",
			fmt.Sprintf(`{"type":"pve","name":"loop","host":"https://%s","tokenName":"root@pam!pulse","tokenValue":"secret"}`, loopback)},
		{"address probe", http.MethodPost, "/api/connections/probe",
			fmt.Sprintf(`{"address":"%s"}`, loopback)},
		{"TrueNAS connection test", http.MethodPost, "/api/truenas/connections/test",
			fmt.Sprintf(`{"name":"loop","host":"127.0.0.1","port":%d,"apiKey":"secret","username":"admin"}`, port)},
		{"vCenter connection test", http.MethodPost, "/api/vmware/connections/test",
			fmt.Sprintf(`{"name":"loop","host":"127.0.0.1","port":%d,"username":"u","password":"p"}`, port)},
		{"app for Patrol to watch", http.MethodPut, "/api/ai/patrol/app",
			fmt.Sprintf(`{"resource_id":"vm-1","app":"radarr","url":"http://%s","secret":"key"}`, loopback)},
		{"SMTP server", http.MethodPut, "/api/notifications/email",
			fmt.Sprintf(`{"enabled":true,"server":"127.0.0.1","port":%d,"from":"a@example.com","to":["b@example.com"]}`, port)},
		{"SMTP test", http.MethodPost, "/api/notifications/test",
			fmt.Sprintf(`{"method":"email","config":{"enabled":true,"server":"127.0.0.1","port":%d,"from":"a@example.com","to":["b@example.com"]}}`, port)},
		{"cloud metadata", http.MethodPost, "/api/availability-targets/test",
			`{"name":"meta","targetKind":"service","address":"169.254.169.254","protocol":"tcp","port":80}`},
		// Names whose host depends on the reader: an IPv6 zone when dialed as
		// written, user information or a port behind a default scheme.
		{"SMTP server with a zone", http.MethodPut, "/api/notifications/email",
			fmt.Sprintf(`{"enabled":true,"server":"::ffff:127.0.0.1%%25@93.184.216.34","port":%d,"from":"a@example.com","to":["b@example.com"]}`, port)},
		{"SMTP test with a zone", http.MethodPost, "/api/notifications/test",
			fmt.Sprintf(`{"method":"email","config":{"enabled":true,"server":"::ffff:127.0.0.1%%25@93.184.216.34","port":%d,"from":"a@example.com","to":["b@example.com"]}}`, port)},
		{"availability check with a zone", http.MethodPost, "/api/availability-targets/test",
			fmt.Sprintf(`{"name":"loop","targetKind":"service","address":"::ffff:127.0.0.1%%25@93.184.216.34","protocol":"tcp","port":%d}`, port)},
		{"vCenter connection test with user information", http.MethodPost, "/api/vmware/connections/test",
			fmt.Sprintf(`{"name":"loop","host":"93.184.216.34:1@127.0.0.1","port":%d,"username":"u","password":"p"}`, port)},
		{"Proxmox credential test behind the default scheme", http.MethodPost, "/api/config/nodes/test-config",
			`{"type":"pbs","host":"localhost://93.184.216.34","tokenName":"root@pam!pulse","tokenValue":"secret"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := notificationAuthorityRequest(t, router, tc.method, tc.path, tc.body, "org-a-owner", "org-a")
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s as tenant owner = %d, want 403: %s", tc.path, rec.Code, rec.Body.String())
			}
		})
	}
	// Give any stray dial a moment to land before asserting none did.
	time.Sleep(50 * time.Millisecond)
	if got := accepted.Load(); got != 0 {
		t.Fatalf("tenant requests reached the loopback listener %d times", got)
	}

	rec := notificationAuthorityRequest(t, router, http.MethodPost, "/api/availability-targets/test",
		fmt.Sprintf(`{"name":"loop","targetKind":"service","address":"127.0.0.1","protocol":"tcp","port":%d}`, port),
		"platform-admin", "default")
	if rec.Code != http.StatusOK {
		t.Fatalf("instance administrator availability test = %d: %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(2 * time.Second)
	for accepted.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if accepted.Load() == 0 {
		t.Fatal("instance administrator availability test never reached the loopback listener")
	}
}

// Private networks are where a tenant's own systems live on a self-hosted
// shared-process install and behind a provider's VPN, so only Pulse Cloud,
// where they can only be the hosting network, closes them.
func TestTenantOutboundPolicyClosesPrivateNetworksOnlyOnPulseCloud(t *testing.T) {
	for _, tc := range []struct {
		name         string
		hosted       string
		provider     string
		allowPrivate bool
	}{
		{"self-hosted", "", "", true},
		{"provider client runtime", "true", "true", true},
		{"Pulse Cloud", "true", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PULSE_HOSTED_MODE", tc.hosted)
			t.Setenv("PULSE_PROVIDER_HOSTED", tc.provider)
			if got := tenantOutboundPolicyForRuntime(); got != (securityutil.TenantOutboundPolicy{AllowPrivateNetworks: tc.allowPrivate}) {
				t.Fatalf("policy = %+v, want AllowPrivateNetworks=%v", got, tc.allowPrivate)
			}
		})
	}
}

// The policy rides on RequireOrgAdmin only for callers without instance
// authority.
func TestRequireOrgAdminAttachesTenantOutboundPolicyOnlyToTenantCallers(t *testing.T) {
	router := notificationAuthorityRouter(t)
	var seen []bool
	probe := RequireOrgAdmin(router.config, func(w http.ResponseWriter, r *http.Request) {
		_, ok := securityutil.TenantOutboundPolicyFromContext(r.Context())
		seen = append(seen, ok)
	})
	router.mux.HandleFunc("/api/test-only/tenant-outbound-policy", probe)

	for _, tc := range []struct {
		user, org string
		want      bool
	}{
		{"org-a-owner", "org-a", true},
		{"platform-admin", "default", false},
	} {
		seen = nil
		rec := notificationAuthorityRequest(t, router, http.MethodPost, "/api/test-only/tenant-outbound-policy", "{}", tc.user, tc.org)
		if rec.Code != http.StatusOK || len(seen) != 1 {
			t.Fatalf("%s in %s: status %d, handler calls %d: %s", tc.user, tc.org, rec.Code, len(seen), rec.Body.String())
		}
		if seen[0] != tc.want {
			t.Fatalf("%s in %s: policy attached = %v, want %v", tc.user, tc.org, seen[0], tc.want)
		}
	}
}

// A blank SMTP server names no destination for the tenant outbound policy to
// judge, and a dialer handed ":port" connects to this machine. Neither a test
// with a blank server nor settings saved with one may reach the loopback.
func TestTenantAdministratorCannotReachLoopbackThroughBlankSMTPServer(t *testing.T) {
	router := notificationAuthorityRouter(t)
	port, accepted := loopbackListener(t)

	for _, server := range []string{"", " ", "\t"} {
		settings := fmt.Sprintf(`{"enabled":true,"server":%q,"port":%d,"from":"a@example.com","to":["b@example.com"]}`, server, port)
		rec := notificationAuthorityRequest(t, router, http.MethodPost, "/api/notifications/test",
			`{"method":"email","config":`+settings+`}`, "org-a-owner", "org-a")
		if rec.Code == http.StatusOK {
			t.Fatalf("test mail through SMTP server %q = %d, want a refusal: %s", server, rec.Code, rec.Body.String())
		}
		notificationAuthorityRequest(t, router, http.MethodPut, "/api/notifications/email", settings, "org-a-owner", "org-a")
		rec = notificationAuthorityRequest(t, router, http.MethodPost, "/api/notifications/test",
			`{"method":"email"}`, "org-a-owner", "org-a")
		if rec.Code == http.StatusOK {
			t.Fatalf("test mail through saved SMTP server %q = %d, want a refusal: %s", server, rec.Code, rec.Body.String())
		}
	}
	// Give any stray dial a moment to land before asserting none did.
	time.Sleep(50 * time.Millisecond)
	if got := accepted.Load(); got != 0 {
		t.Fatalf("blank SMTP server reached the loopback listener %d times", got)
	}
}

// Refusing a blank SMTP server removed the implicit route to a mail relay on
// the Pulse host. The instance operator's route stays: naming the server's own
// loopback explicitly saves and dials it, because the instance administrator
// carries no tenant outbound policy. The alerting Help's upgrade guidance for
// local mail relays depends on this.
func TestInstanceAdministratorCanNameLoopbackSMTPServerExplicitly(t *testing.T) {
	router := notificationAuthorityRouter(t)
	port, accepted := loopbackListener(t)

	settings := fmt.Sprintf(`{"enabled":true,"server":"127.0.0.1","port":%d,"from":"a@example.com","to":["b@example.com"]}`, port)
	rec := notificationAuthorityRequest(t, router, http.MethodPut, "/api/notifications/email", settings, "platform-admin", "default")
	if rec.Code != http.StatusOK {
		t.Fatalf("instance administrator saving a loopback SMTP server = %d: %s", rec.Code, rec.Body.String())
	}

	// The listener closes every connection, so the send itself fails; what
	// matters is that the instance's own relay address was dialed at all.
	notificationAuthorityRequest(t, router, http.MethodPost, "/api/notifications/test",
		`{"method":"email","config":`+settings+`}`, "platform-admin", "default")
	deadline := time.Now().Add(2 * time.Second)
	for accepted.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if accepted.Load() == 0 {
		t.Fatal("instance administrator test mail never reached the loopback SMTP server")
	}
}

// An automatic registration carries a token rather than a signed-in person,
// so the organization it is made for decides its limits.
func TestAutomaticRegistrationCarriesOrganizationOutboundPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, org, hosted string
		want              securityutil.ConnectionOutboundPolicy
	}{
		{"default organization", "default", "", ""},
		{"no organization", "", "", ""},
		{"organization", "org-a", "", securityutil.ConnectionOutboundTenantLAN},
		{"organization on Pulse Cloud", "org-a", "true", securityutil.ConnectionOutboundTenantPublic},
		{"default organization on Pulse Cloud", "default", "true", securityutil.ConnectionOutboundTenantPublic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PULSE_HOSTED_MODE", tc.hosted)
			t.Setenv("PULSE_PROVIDER_HOSTED", "")
			ctx := context.Background()
			if tc.org != "" {
				ctx = context.WithValue(ctx, OrgIDContextKey, tc.org)
			}
			if got := securityutil.ConnectionOutboundPolicyForContext(registrationOutboundContext(ctx)); got != tc.want {
				t.Fatalf("policy = %q, want %q", got, tc.want)
			}
		})
	}
}

// The setup script carries only its token, so the token and not the request
// says which organization a registration is for.
func TestSetupTokenRegistrationFollowsItsOrganizationsPolicy(t *testing.T) {
	port, accepted := loopbackListener(t)
	loopback := fmt.Sprintf("https://127.0.0.1:%d", port)
	for _, tc := range []struct {
		user, org, header string
		want              securityutil.ConnectionOutboundPolicy
	}{
		{"org-a-owner", "org-a", "", securityutil.ConnectionOutboundTenantLAN},
		{"org-a-owner", "org-a", "default", securityutil.ConnectionOutboundTenantLAN},
		{"org-a-owner", "org-a", "org-a", securityutil.ConnectionOutboundTenantLAN},
		{"platform-admin", "default", "", ""},
	} {
		t.Run(tc.org+" named as "+tc.header, func(t *testing.T) {
			router := notificationAuthorityRouter(t)
			rec := notificationAuthorityRequest(t, router, http.MethodPost, "/api/setup-script-url", fmt.Sprintf(`{"type":"pbs","host":%q}`, loopback), tc.user, tc.org)
			var issued struct {
				SetupToken string `json:"setupToken"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &issued); err != nil || issued.SetupToken == "" {
				t.Fatalf("setup token = %d: %s", rec.Code, rec.Body.String())
			}
			before := accepted.Load()
			req := httptest.NewRequest(http.MethodPost, "/api/auto-register", strings.NewReader(fmt.Sprintf(
				`{"type":"pbs","host":%q,"tokenId":"pulse-monitor@pbs!pulse-backup","tokenValue":"secret","serverName":"backup","authToken":%q,"source":"script"}`, loopback, issued.SetupToken)))
			req.Header.Set("Content-Type", "application/json")
			if tc.header != "" {
				req.Header.Set("X-Pulse-Org-ID", tc.header)
			}
			rec = httptest.NewRecorder()
			router.Handler().ServeHTTP(rec, req)
			time.Sleep(50 * time.Millisecond)
			reached := accepted.Load() != before

			// Registering restarts the organization's monitor in the background,
			// so read the saved connection rather than ask for that monitor.
			persistence, err := router.multiTenant.GetPersistence(tc.org)
			if err != nil {
				t.Fatal(err)
			}
			nodes, err := persistence.LoadNodesConfig()
			if err != nil {
				t.Fatal(err)
			}
			if reached != (tc.want == "") {
				t.Fatalf("registration reached this server's own address = %v: %d %s", reached, rec.Code, rec.Body.String())
			}
			if rec.Code != http.StatusOK || len(nodes.PBSInstances) != 1 {
				t.Fatalf("registration = %d: %s; saved %d connections", rec.Code, rec.Body.String(), len(nodes.PBSInstances))
			}
			if got := nodes.PBSInstances[0].OutboundPolicy; got != tc.want {
				t.Fatalf("saved policy = %q, want %q", got, tc.want)
			}
		})
	}
}

// The probe checks the address first and then connects by name, so the
// connection itself has to refuse a name that has moved to this server.
func TestAddressProbeConnectsUnderOutboundPolicy(t *testing.T) {
	port, accepted := loopbackListener(t)
	target := "https://localhost:" + strconv.Itoa(port)
	client, err := probeHTTPClient(securityutil.ConnectionOutboundTenantLAN)
	if err != nil {
		t.Fatal(err)
	}
	if response, err := client.Get(target); err == nil {
		response.Body.Close()
		t.Fatal("an organization's probe reached this server's own address")
	}
	time.Sleep(50 * time.Millisecond)
	if got := accepted.Load(); got != 0 {
		t.Fatalf("an organization's probe connected %d times", got)
	}
	if _, err := probeHTTPClient("unknown"); err == nil {
		t.Fatal("an unknown policy was accepted")
	}
}

func TestSMTPServerRecordsOutboundPolicyWithoutExposingIt(t *testing.T) {
	router := notificationAuthorityRouter(t)
	const body = `{"enabled":false,"server":"192.168.77.10","port":25,"from":"a@example.com","to":["b@example.com"],"outboundPolicy":"%s"}`
	for _, tc := range []struct {
		user, org, submitted string
		want                 securityutil.ConnectionOutboundPolicy
	}{
		{"org-a-owner", "org-a", "", securityutil.ConnectionOutboundTenantLAN},
		{"platform-admin", "default", "tenant-public", ""},
	} {
		rec := notificationAuthorityRequest(t, router, http.MethodPut, "/api/notifications/email", fmt.Sprintf(body, tc.submitted), tc.user, tc.org)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s saved SMTP server = %d: %s", tc.user, rec.Code, rec.Body.String())
		}
		monitor, err := router.mtMonitor.GetMonitor(tc.org)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := monitor.GetConfigPersistence().LoadEmailConfig()
		if err != nil || saved.OutboundPolicy != tc.want {
			t.Fatalf("%s saved policy = %q, %v; want %q", tc.user, saved.OutboundPolicy, err, tc.want)
		}
		if live := monitor.GetNotificationManager().GetEmailConfig().OutboundPolicy; live != tc.want {
			t.Fatalf("%s live policy = %q, want %q", tc.user, live, tc.want)
		}
		rec = notificationAuthorityRequest(t, router, http.MethodGet, "/api/notifications/email", "", tc.user, tc.org)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "outboundPolicy") {
			t.Fatalf("SMTP settings response = %d: %s", rec.Code, rec.Body.String())
		}
	}
}

func TestOrganizationKeepsInstanceManagedSMTPServer(t *testing.T) {
	router := notificationAuthorityRouter(t)
	monitor, err := router.mtMonitor.GetMonitor("org-a")
	if err != nil {
		t.Fatal(err)
	}
	manager := monitor.GetNotificationManager()
	for _, tc := range []struct {
		server      string
		saved, want securityutil.ConnectionOutboundPolicy
	}{
		{"192.168.77.10", "", ""},
		{"192.168.77.11", "", securityutil.ConnectionOutboundTenantLAN},
		{"192.168.77.10", securityutil.ConnectionOutboundTenantPublic, securityutil.ConnectionOutboundTenantLAN},
	} {
		if err := manager.SetEmailConfig(notifications.EmailConfig{SMTPHost: "192.168.77.10", SMTPPort: 25, From: "a@example.com", To: []string{"b@example.com"}, OutboundPolicy: tc.saved}); err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf(`{"enabled":false,"server":%q,"port":25,"from":"a@example.com","to":["c@example.com"]}`, tc.server)
		if rec := notificationAuthorityRequest(t, router, http.MethodPut, "/api/notifications/email", body, "org-a-owner", "org-a"); rec.Code != http.StatusOK {
			t.Fatalf("save = %d: %s", rec.Code, rec.Body.String())
		}
		if got := manager.GetEmailConfig().OutboundPolicy; got != tc.want {
			t.Fatalf("%s over %q = %q, want %q", tc.server, tc.saved, got, tc.want)
		}
	}
}
