package configapi

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

// An archive is its submitter's input: a tenant administrator's import is held
// to the addresses that administrator may enter on the settings routes, in
// whichever section of the archive they appear and however they are spelled.
func TestCheckTenantImportHoldsArchiveDestinationsToTenantOutboundPolicy(t *testing.T) {
	t.Parallel()
	instance := context.Background()
	selfHosted := securityutil.WithTenantOutboundPolicy(context.Background(), securityutil.TenantOutboundPolicy{AllowPrivateNetworks: true})
	cloud := securityutil.WithTenantOutboundPolicy(context.Background(), securityutil.TenantOutboundPolicy{})

	pve := func(host string, members ...config.ClusterEndpoint) config.ExportData {
		return config.ExportData{Nodes: config.NodesConfig{PVEInstances: []config.PVEInstance{{Name: "pve", Host: host, IsCluster: len(members) > 0, ClusterEndpoints: members}}}}
	}
	pbs := func(host string) config.ExportData {
		return config.ExportData{Nodes: config.NodesConfig{PBSInstances: []config.PBSInstance{{Name: "pbs", Host: host}}}}
	}
	pmg := func(host string) config.ExportData {
		return config.ExportData{Nodes: config.NodesConfig{PMGInstances: []config.PMGInstance{{Name: "pmg", Host: host}}}}
	}
	smtp := func(host string) config.ExportData {
		return config.ExportData{Email: notifications.EmailConfig{SMTPHost: host}}
	}
	watchdog := func(pingURL string) config.ExportData {
		return config.ExportData{DeadMan: notifications.DeadManConfig{PingURL: pingURL}}
	}
	const allowed = "https://192.168.1.20:8006"
	// A label longer than 63 bytes is not a DNS name, so the resolver reports
	// it as not found without asking a server: a member name with no record.
	unresolvedMember := "https://" + strings.Repeat("n", 64) + ":8006"

	for _, tc := range []struct {
		name    string
		ctx     context.Context
		archive config.ExportData
		refused bool
	}{
		{"instance administrator, loopback everywhere", instance, pve("https://127.0.0.1:8006", config.ClusterEndpoint{Host: "https://127.0.0.1:8006", IP: "127.0.0.1", IPOverride: "169.254.169.254"}), false},
		{"instance administrator, loopback SMTP", instance, smtp("127.0.0.1"), false},
		{"instance administrator, private watchdog", instance, watchdog("http://192.168.1.40:8000/ping/abc"), false},

		{"PVE on loopback", selfHosted, pve("https://127.0.0.1:8006"), true},
		{"PVE on loopback without scheme or port", selfHosted, pve("127.0.0.1"), true},
		{"PVE on IPv6 loopback", selfHosted, pve("https://[::1]:8006"), true},
		{"PVE host that only reads as another address", selfHosted, pve("localhost://192.168.1.20:8006"), true},
		{"PVE behind userinfo", selfHosted, pve("https://192.168.1.20:8006@127.0.0.1:8006"), true},
		{"PBS on loopback", selfHosted, pbs("http://127.0.0.1:9922"), true},
		{"PBS on cloud metadata", selfHosted, pbs("http://169.254.169.254"), true},
		{"PMG on loopback", selfHosted, pmg("https://127.0.0.1:8006"), true},
		{"SMTP on loopback", selfHosted, smtp("127.0.0.1"), true},
		{"cluster member host on loopback", selfHosted, pve(allowed, config.ClusterEndpoint{NodeName: "pve2", Host: "http://127.0.0.1:9922"}), true},
		{"cluster member IP on loopback", selfHosted, pve(allowed, config.ClusterEndpoint{NodeName: "pve2", IP: "127.0.0.1"}), true},
		{"cluster member IP as a URL", selfHosted, pve(allowed, config.ClusterEndpoint{NodeName: "pve2", IP: "http://192.168.1.21:8006"}), true},
		{"cluster member IP behind userinfo", selfHosted, pve(allowed, config.ClusterEndpoint{NodeName: "pve2", IP: "192.168.1.21:80@127.0.0.1"}), true},
		{"cluster member override on link-local", selfHosted, pve(allowed, config.ClusterEndpoint{NodeName: "pve2", IP: "192.168.1.21", IPOverride: "169.254.169.254:80"}), true},
		{"watchdog on loopback", selfHosted, watchdog("http://127.0.0.1:8000/ping/abc"), true},
		{"watchdog on cloud metadata", selfHosted, watchdog("http://169.254.169.254/latest/meta-data"), true},
		{"watchdog behind userinfo", selfHosted, watchdog("https://192.168.1.40@127.0.0.1/ping/abc"), true},
		{"private address on Pulse Cloud", cloud, pve(allowed), true},
		{"private watchdog on Pulse Cloud", cloud, watchdog("http://192.168.1.40:8000/ping/abc"), true},
		{"ULA watchdog on Pulse Cloud", cloud, watchdog("http://[fd00::40]:8000/ping/abc"), true},
		{"private cluster member on Pulse Cloud", cloud, pve("https://93.184.216.34:8006", config.ClusterEndpoint{NodeName: "pve2", IP: "10.0.0.5"}), true},

		{"nothing to connect to", selfHosted, config.ExportData{}, false},
		{"private addresses on a self-hosted install", selfHosted, pve(allowed, config.ClusterEndpoint{NodeName: "pve2", Host: "https://192.168.1.21:8006", IP: "192.168.1.21", IPOverride: "10.0.0.5:8006"}), false},
		{"PBS, PMG and SMTP on private addresses", selfHosted, config.ExportData{
			Nodes: config.NodesConfig{PBSInstances: []config.PBSInstance{{Name: "pbs", Host: "192.168.1.30"}}, PMGInstances: []config.PMGInstance{{Name: "pmg", Host: "https://192.168.1.31:8006"}}},
			Email: notifications.EmailConfig{SMTPHost: "192.168.1.32"},
		}, false},
		{"cluster member name without a DNS record", selfHosted, pve(allowed, config.ClusterEndpoint{NodeName: "pve2", Host: unresolvedMember, IP: "192.168.1.21"}), false},
		{"private watchdog on a self-hosted install", selfHosted, watchdog("http://192.168.1.40:8000/ping/abc"), false},
		{"public address on Pulse Cloud", cloud, pve("https://93.184.216.34:8006"), false},
		{"public watchdog on Pulse Cloud", cloud, watchdog("https://93.184.216.34/ping/abc"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkTenantImport(tc.ctx, &tc.archive, config.NewConfigPersistence(t.TempDir()))
			if !tc.refused {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			var refusal *importRefusal
			if !errors.As(err, &refusal) {
				t.Fatalf("err = %v, want an import refusal", err)
			}
			if !errors.Is(err, securityutil.ErrTenantOutboundDestination) {
				t.Fatalf("refusal %v does not wrap ErrTenantOutboundDestination", err)
			}
		})
	}
}

// The tolerance for a cluster member's node name is for that name only. An
// address an administrator enters is refused when it does not resolve, as it
// is on the settings routes.
func TestCheckTenantImportRefusesEnteredNamesThatDoNotResolve(t *testing.T) {
	t.Parallel()
	ctx := securityutil.WithTenantOutboundPolicy(context.Background(), securityutil.TenantOutboundPolicy{AllowPrivateNetworks: true})
	unresolved := strings.Repeat("n", 64)
	for name, archive := range map[string]config.ExportData{
		"PVE host": {Nodes: config.NodesConfig{PVEInstances: []config.PVEInstance{{Name: "pve", Host: "https://" + unresolved + ":8006"}}}},
		"PBS host": {Nodes: config.NodesConfig{PBSInstances: []config.PBSInstance{{Name: "pbs", Host: "https://" + unresolved + ":8007"}}}},
		"cluster member override": {Nodes: config.NodesConfig{PVEInstances: []config.PVEInstance{{Name: "pve", Host: "https://192.168.1.20:8006",
			ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "pve2", IPOverride: unresolved}}}}}},
		"SMTP server": {Email: notifications.EmailConfig{SMTPHost: unresolved}},
	} {
		if err := checkTenantImport(ctx, &archive, config.NewConfigPersistence(t.TempDir())); err == nil {
			t.Errorf("%s that does not resolve was admitted", name)
		}
	}
}

// Apprise command-line targets run as the server, so a tenant administrator's
// archive cannot introduce them. Restoring the targets an instance
// administrator already saved adds nothing and stays possible.
func TestCheckTenantImportKeepsAppriseCommandLineTargetsWithInstanceAdministrators(t *testing.T) {
	t.Parallel()
	tenant := securityutil.WithTenantOutboundPolicy(context.Background(), securityutil.TenantOutboundPolicy{AllowPrivateNetworks: true})
	cli := notifications.AppriseConfig{Enabled: true, Mode: notifications.AppriseModeCLI, Targets: []string{"json://127.0.0.1:9922/chosen-by-tenant"}}
	api := notifications.AppriseConfig{Enabled: true, Mode: notifications.AppriseModeHTTP, ServerURL: "https://apprise.example.com", Targets: cli.Targets}

	for _, tc := range []struct {
		name    string
		ctx     context.Context
		saved   *notifications.AppriseConfig
		archive notifications.AppriseConfig
		refused bool
	}{
		{"instance administrator", context.Background(), nil, cli, false},
		{"new command-line targets", tenant, nil, cli, true},
		{"command-line mode by default", tenant, nil, notifications.AppriseConfig{Targets: cli.Targets}, true},
		{"other command-line targets than saved", tenant, &notifications.AppriseConfig{Mode: notifications.AppriseModeCLI, Targets: []string{"mailto://ops@example.com"}}, cli, true},
		{"targets saved for an API server", tenant, &api, cli, true},
		{"command-line targets already saved", tenant, &cli, cli, false},
		{"API server", tenant, nil, api, false},
		{"command line without targets", tenant, nil, notifications.AppriseConfig{Enabled: true, Mode: notifications.AppriseModeCLI}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := config.NewConfigPersistence(t.TempDir())
			if tc.saved != nil {
				if err := saved.SaveAppriseConfig(*tc.saved); err != nil {
					t.Fatal(err)
				}
			}
			err := checkTenantImport(tc.ctx, &config.ExportData{Apprise: tc.archive}, saved)
			var refusal *importRefusal
			if tc.refused != errors.As(err, &refusal) {
				t.Fatalf("err = %v, want refusal = %v", err, tc.refused)
			}
		})
	}
}

// The External watchdog is pinged from the Pulse server, so a tenant
// administrator's backup cannot carry a ping URL that PUT /api/alerts/deadman
// would refuse them. The refusal comes before staging: the saved watchdog is
// left as it was, while the same archive still restores on a self-hosted
// install where private networks are allowed.
func TestTenantImportRefusesPrivateWatchdogWithoutPersisting(t *testing.T) {
	t.Parallel()
	const (
		passphrase = "synthetic-watchdog-import-passphrase"
		saved      = "https://93.184.216.34/ping/saved"
		private    = "http://192.168.1.40:8000/ping/archived"
	)
	source := config.NewConfigPersistence(t.TempDir())
	if err := source.SaveDeadManConfig(notifications.DeadManConfig{PingURL: private}); err != nil {
		t.Fatal(err)
	}
	archive, err := source.ExportConfig(passphrase)
	if err != nil {
		t.Fatal(err)
	}

	importAs := func(ctx context.Context) (string, error) {
		t.Helper()
		destination := config.NewConfigPersistence(t.TempDir())
		if err := destination.SaveDeadManConfig(notifications.DeadManConfig{PingURL: saved}); err != nil {
			t.Fatal(err)
		}
		importErr := destination.ImportConfigWithOptions(archive, passphrase, config.ImportOptions{
			Validate: func(data *config.ExportData) error { return checkTenantImport(ctx, data, destination) },
		})
		current, err := destination.LoadDeadManConfig()
		if err != nil {
			t.Fatal(err)
		}
		return current.PingURL, importErr
	}

	cloud := securityutil.WithTenantOutboundPolicy(context.Background(), securityutil.TenantOutboundPolicy{})
	pingURL, err := importAs(cloud)
	var refusal *importRefusal
	if !errors.As(err, &refusal) || !errors.Is(err, securityutil.ErrTenantOutboundDestination) {
		t.Fatalf("Pulse Cloud tenant import err = %v, want a tenant outbound refusal", err)
	}
	if !strings.Contains(refusal.message, "External watchdog") {
		t.Errorf("refusal %q does not name the External watchdog", refusal.message)
	}
	if pingURL != saved {
		t.Errorf("refused import left watchdog %q, want the saved %q", pingURL, saved)
	}

	selfHosted := securityutil.WithTenantOutboundPolicy(context.Background(), securityutil.TenantOutboundPolicy{AllowPrivateNetworks: true})
	if pingURL, err := importAs(selfHosted); err != nil || pingURL != private {
		t.Errorf("self-hosted tenant import = %q, %v; want %q restored", pingURL, err, private)
	}
}
