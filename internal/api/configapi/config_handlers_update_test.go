package configapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestHandleUpdateNode(t *testing.T) {
	t.Parallel()
	tempDir, err := os.MkdirTemp("", "pulse-update-node-test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	// Setup initial config with a PVE node
	dummyCfg := &config.Config{
		PVEInstances: []config.PVEInstance{
			{
				Name:       "test-pve-update-target",
				Host:       "10.0.0.1",
				User:       "initial@pam",
				Password:   "initialpass",
				TokenName:  "",
				TokenValue: "",
			},
		},
	}
	dummyCfg.DataPath = tempDir

	handler := newTestConfigHandlers(t, dummyCfg)

	tests := []struct {
		name           string
		nodeID         string
		requestBody    map[string]interface{}
		expectedStatus int
		verifyConfig   func(*testing.T, *config.Config)
	}{
		{
			name:   "success_update_name_only",
			nodeID: "pve-0",
			requestBody: map[string]interface{}{
				"name": "test-renamed-pve",
			},
			expectedStatus: http.StatusOK,
			verifyConfig: func(t *testing.T, c *config.Config) {
				if c.PVEInstances[0].Name != "test-renamed-pve" {
					t.Errorf("expected name 'test-renamed-pve', got '%s'", c.PVEInstances[0].Name)
				}
				// Verify other fields untouched
				if c.PVEInstances[0].Host != "10.0.0.1" {
					t.Errorf("host changed unexpectedly")
				}
			},
		},
		{
			name:   "success_switch_to_token",
			nodeID: "pve-0",
			requestBody: map[string]interface{}{
				"tokenName":  "root@pam!newtoken",
				"tokenValue": "newsecret",
			},
			expectedStatus: http.StatusOK,
			verifyConfig: func(t *testing.T, c *config.Config) {
				node := c.PVEInstances[0]
				if node.TokenName != "root@pam!newtoken" {
					t.Errorf("tokenName not updated")
				}
				if node.TokenValue != "newsecret" {
					t.Errorf("tokenValue not updated")
				}
				if node.Password != "" {
					t.Errorf("password not cleared when switching to token")
				}
			},
		},
		{
			name:   "success_switch_back_to_password",
			nodeID: "pve-0",
			requestBody: map[string]interface{}{
				"user":     "root@pam",
				"password": "newpassword",
			},
			expectedStatus: http.StatusOK,
			verifyConfig: func(t *testing.T, c *config.Config) {
				node := c.PVEInstances[0]
				if node.Password != "newpassword" {
					t.Errorf("password not updated")
				}
				if node.TokenName != "" || node.TokenValue != "" {
					t.Errorf("tokens not cleared when switching to password")
				}
			},
		},
		{
			name:   "fail_invalid_ip_update",
			nodeID: "pve-0",
			requestBody: map[string]interface{}{
				"host": "http:// invalid-url", // Space makes it invalid for url.Parse
			},
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:   "fail_invalid_node_id",
			nodeID: "invalid-id",
			requestBody: map[string]interface{}{
				"name": "wont-work",
			},
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:   "fail_nonexistent_node",
			nodeID: "pve-99",
			requestBody: map[string]interface{}{
				"name": "wont-work",
			},
			expectedStatus: http.StatusNotFound,
		},
		{
			// The unified connections aggregator emits IDs of the form
			// "pve:<name>"; the update endpoint accepts this form and resolves
			// by Name.
			name:   "success_semantic_id_pve_by_name",
			nodeID: "pve:test-renamed-pve",
			requestBody: map[string]interface{}{
				"name": "renamed-via-semantic-id",
			},
			expectedStatus: http.StatusOK,
			verifyConfig: func(t *testing.T, c *config.Config) {
				if c.PVEInstances[0].Name != "renamed-via-semantic-id" {
					t.Errorf("semantic-id update didn't take effect: got %q", c.PVEInstances[0].Name)
				}
			},
		},
		{
			// Previous case just renamed to "renamed-via-semantic-id", so
			// resolving by an outdated name should 404, not 400.
			name:   "fail_semantic_id_unknown_name",
			nodeID: "pve:test-renamed-pve",
			requestBody: map[string]interface{}{
				"name": "wont-work",
			},
			expectedStatus: http.StatusNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, _ := json.Marshal(tt.requestBody)
			req := httptest.NewRequest("PUT", "/api/config/nodes/"+tt.nodeID, bytes.NewBuffer(body))
			w := httptest.NewRecorder()

			handler.HandleUpdateNode(w, req)

			if w.Code != tt.expectedStatus {
				t.Errorf("handler returned wrong status code: got %v want %v", w.Code, tt.expectedStatus)
			}

			if tt.verifyConfig != nil {
				tt.verifyConfig(t, dummyCfg)
			}
		})
	}
}

func TestHandleUpdateNode_AllowsProjectedNetNewSystemWithoutPaidLimit(t *testing.T) {
	setMaxMonitoredSystemsLicenseForTests(t, 1)

	cfg := &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{{
			Name:       "tower",
			Host:       "https://tower.local:8006",
			TokenName:  "root@pam!pulse",
			TokenValue: "secret",
		}},
	}
	handler := newTestConfigHandlers(t, cfg)

	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{
		{
			SourceID: "host-1",
			Resource: unifiedresources.Resource{
				ID:     "host-1",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "tower.local",
				Status: unifiedresources.StatusOnline,
				Agent: &unifiedresources.AgentData{
					AgentID:   "agent-1",
					Hostname:  "tower.local",
					MachineID: "machine-1",
				},
				Identity: unifiedresources.ResourceIdentity{
					MachineID: "machine-1",
					Hostnames: []string{"tower.local"},
				},
			},
		},
	})
	registry.IngestRecords(unifiedresources.SourceProxmox, []unifiedresources.IngestRecord{
		{
			SourceID: "pve-1",
			Resource: unifiedresources.Resource{
				ID:     "tower-resource",
				Type:   unifiedresources.ResourceTypeAgent,
				Name:   "tower",
				Status: unifiedresources.StatusOnline,
				Proxmox: &unifiedresources.ProxmoxData{
					Instance: "tower",
					NodeName: "tower",
					HostURL:  "https://tower.local:8006",
				},
			},
			Identity: unifiedresources.ResourceIdentity{
				MachineID: "machine-1",
				Hostnames: []string{"tower.local"},
			},
		},
	})
	setUnexportedField(t, handler.defaultMonitor, "resourceStore", monitoring.ResourceStoreInterface(unifiedresources.NewMonitorAdapter(registry)))

	body, _ := json.Marshal(map[string]any{
		"host":       "https://backup.local:8006",
		"tokenName":  "root@pam!pulse",
		"tokenValue": "secret",
	})
	req := httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewBuffer(body))
	rec := httptest.NewRecorder()

	handler.HandleUpdateNode(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected update to remain allowed without monitored-system paid limits, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := cfg.PVEInstances[0].Host; got != "https://backup.local:8006" {
		t.Fatalf("expected update to apply new host without paid limit enforcement, got %q", got)
	}
}

func TestHandleUpdateNode_PreservesPVESecretsAndConnectionFieldsWhenOmitted(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{{
			Name:        "cluster",
			Host:        "https://pve.local:8006",
			GuestURL:    "https://guest.pve.local",
			Fingerprint: "AA:BB:CC",
			TokenName:   "pulse-monitor@pve!pulse-pve-local",
			TokenValue:  "saved-secret",
			VerifySSL:   true,
		}},
	}
	handler := newTestConfigHandlers(t, cfg)

	body, _ := json.Marshal(map[string]any{
		"name":       "cluster-renamed",
		"tokenName":  "pulse-monitor@pve!pulse-pve-local",
		"tokenValue": "********",
	})
	req := httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewBuffer(body))
	rec := httptest.NewRecorder()

	handler.HandleUpdateNode(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected update to succeed, got %d: %s", rec.Code, rec.Body.String())
	}
	node := cfg.PVEInstances[0]
	if node.TokenValue != "saved-secret" {
		t.Fatalf("token value = %q, want preserved saved secret", node.TokenValue)
	}
	if node.GuestURL != "https://guest.pve.local" {
		t.Fatalf("guestURL = %q, want preserved guest URL", node.GuestURL)
	}
	if node.Fingerprint != "AA:BB:CC" {
		t.Fatalf("fingerprint = %q, want preserved fingerprint", node.Fingerprint)
	}
}

func TestHandleUpdateNode_ClusterEndpointOverrides(t *testing.T) {
	t.Parallel()
	newClusterConfig := func(t *testing.T) *config.Config {
		t.Helper()
		return &config.Config{
			DataPath: t.TempDir(),
			PVEInstances: []config.PVEInstance{{
				Name:        "cluster",
				Host:        "https://pve1.local:8006",
				TokenName:   "root@pam!pulse",
				TokenValue:  "secret",
				IsCluster:   true,
				ClusterName: "homelab",
				ClusterEndpoints: []config.ClusterEndpoint{
					{NodeID: "node/pve1", NodeName: "pve1", Host: "https://pve1.local:8006", IP: "10.0.0.1"},
					{NodeID: "node/pve2", NodeName: "pve2", Host: "https://pve2.local:8006", IP: "192.168.100.2", IPOverride: "10.0.0.2"},
				},
			}},
		}
	}

	update := func(t *testing.T, cfg *config.Config, overrides []map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		handler := newTestConfigHandlers(t, cfg)
		body, _ := json.Marshal(map[string]any{"clusterEndpointOverrides": overrides, "tokenValue": "secret"})
		req := httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewBuffer(body))
		rec := httptest.NewRecorder()
		handler.HandleUpdateNode(rec, req)
		return rec
	}

	t.Run("sets_override_and_leaves_other_members_untouched", func(t *testing.T) {
		cfg := newClusterConfig(t)
		rec := update(t, cfg, []map[string]string{{"nodeName": "pve1", "ipOverride": "10.0.0.11"}})
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		endpoints := cfg.PVEInstances[0].ClusterEndpoints
		if endpoints[0].IPOverride != "10.0.0.11" {
			t.Fatalf("pve1 override = %q, want 10.0.0.11", endpoints[0].IPOverride)
		}
		if endpoints[0].Host != "https://pve1.local:8006" || endpoints[0].IP != "10.0.0.1" {
			t.Fatalf("discovered host/IP changed: %+v", endpoints[0])
		}
		if endpoints[1].IPOverride != "10.0.0.2" {
			t.Fatalf("pve2 override changed unexpectedly: %q", endpoints[1].IPOverride)
		}
	})

	t.Run("empty_value_clears_override", func(t *testing.T) {
		cfg := newClusterConfig(t)
		rec := update(t, cfg, []map[string]string{{"nodeName": "pve2", "ipOverride": ""}})
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		if got := cfg.PVEInstances[0].ClusterEndpoints[1].IPOverride; got != "" {
			t.Fatalf("override not cleared: %q", got)
		}
	})

	t.Run("accepts_hostname_with_port_and_pasted_url", func(t *testing.T) {
		cfg := newClusterConfig(t)
		rec := update(t, cfg, []map[string]string{
			{"nodeName": "pve1", "ipOverride": "mgmt.pve1.lan:8007"},
			{"nodeName": "pve2", "ipOverride": "https://10.0.0.22:8006/"},
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		endpoints := cfg.PVEInstances[0].ClusterEndpoints
		if endpoints[0].IPOverride != "mgmt.pve1.lan:8007" {
			t.Fatalf("pve1 override = %q", endpoints[0].IPOverride)
		}
		if endpoints[1].IPOverride != "10.0.0.22:8006" {
			t.Fatalf("pve2 override = %q, want URL reduced to host:port", endpoints[1].IPOverride)
		}
	})

	t.Run("rejects_unknown_member", func(t *testing.T) {
		cfg := newClusterConfig(t)
		rec := update(t, cfg, []map[string]string{{"nodeName": "pve9", "ipOverride": "10.0.0.9"}})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for unknown member, got %d", rec.Code)
		}
		if got := cfg.PVEInstances[0].ClusterEndpoints[0].IPOverride; got != "" {
			t.Fatalf("config mutated by rejected update: %q", got)
		}
	})

	t.Run("rejects_invalid_address", func(t *testing.T) {
		cfg := newClusterConfig(t)
		rec := update(t, cfg, []map[string]string{{"nodeName": "pve1", "ipOverride": "not a host"}})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid address, got %d", rec.Code)
		}
	})
}

// A stored password or token value may be kept while editing the same origin,
// but must never follow an address edit to another server.
// The member list belongs to the address that reported it. After an address
// change it must not merge into another connection to the new address.
func TestHandleUpdateNode_AddressChangeForgetsClusterMembers(t *testing.T) {
	t.Parallel()
	members := func(prefix string) []config.ClusterEndpoint {
		return []config.ClusterEndpoint{
			{NodeID: "node/a", NodeName: "a", Host: "https://" + prefix + "1.local:8006", IP: "10.0.0.1"},
			{NodeID: "node/b", NodeName: "b", Host: "https://" + prefix + "2.local:8006", IP: "10.0.0.2"},
		}
	}
	for name, tc := range map[string]struct {
		host        string
		keepMembers bool
	}{
		"main address of another connection": {host: "https://pve1.local:8006"},
		"member of another connection":       {host: "https://pve2.local:8006"},
		"equivalent spelling":                {host: "https://OTHER1.local:8006/", keepMembers: true},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &config.Config{
				DataPath: t.TempDir(),
				PVEInstances: []config.PVEInstance{
					{Name: "first", Host: "https://pve1.local:8006", TokenName: "root@pam!pulse", TokenValue: "first-secret", IsCluster: true, ClusterName: "homelab", ClusterEndpoints: members("pve")},
					{Name: "second", Host: "https://other1.local:8006", TokenName: "root@pam!pulse", TokenValue: "second-secret", IsCluster: true, ClusterName: "homelab", ClusterEndpoints: members("other")},
				},
			}
			handler := newTestConfigHandlers(t, cfg)
			body, _ := json.Marshal(map[string]any{"host": tc.host, "tokenValue": "entered-again"})
			rec := httptest.NewRecorder()
			handler.HandleUpdateNode(rec, httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-1", bytes.NewBuffer(body)))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			for _, instance := range cfg.PVEInstances {
				for _, member := range instance.ClusterEndpoints {
					if strings.Contains(member.Host, "other") && instance.Host != "https://other1.local:8006" && !tc.keepMembers {
						t.Fatalf("connection to %s holds member %s of the old address", instance.Host, member.Host)
					}
				}
			}
			first := cfg.PVEInstances[0]
			if first.TokenValue != "first-secret" || len(first.ClusterEndpoints) != 2 {
				t.Fatalf("other connection changed: %d members", len(first.ClusterEndpoints))
			}
			if tc.keepMembers && len(cfg.PVEInstances[1].ClusterEndpoints) != 2 {
				t.Fatal("an equivalent address lost its members")
			}
		})
	}
}

func TestHandleUpdateNode_StoredSecretDoesNotFollowAddressChange(t *testing.T) {
	t.Parallel()
	newConfig := func(t *testing.T) *config.Config {
		t.Helper()
		return &config.Config{
			DataPath: t.TempDir(),
			PVEInstances: []config.PVEInstance{{
				Name:        "cluster",
				Host:        "https://pve1.local:8006",
				TokenName:   "root@pam!pulse",
				TokenValue:  "pve-secret",
				IsCluster:   true,
				ClusterName: "homelab",
				ClusterEndpoints: []config.ClusterEndpoint{
					{NodeID: "node/pve1", NodeName: "pve1", Host: "https://pve1.local:8006", IP: "10.0.0.1"},
					{NodeID: "node/pve2", NodeName: "pve2", Host: "https://pve2.local:8006", IP: "192.168.100.2", IPOverride: "10.0.0.2"},
				},
			}},
			PBSInstances: []config.PBSInstance{{
				Name:     "backup",
				Host:     "pbs.local",
				User:     "root@pam",
				Password: "pbs-secret",
			}},
			PMGInstances: []config.PMGInstance{{
				Name:       "mail",
				Host:       "https://pmg.local:8006",
				TokenName:  "root@pam!pulse",
				TokenValue: "pmg-secret",
			}},
		}
	}
	memberOverride := func(nodeName, address string) []map[string]string {
		return []map[string]string{{"nodeName": nodeName, "ipOverride": address}}
	}

	cases := []struct {
		name     string
		nodeID   string
		body     map[string]any
		wantCode int
	}{
		{name: "pve_new_host_without_credential", nodeID: "pve-0", body: map[string]any{"host": "https://elsewhere.example:8006"}, wantCode: http.StatusBadRequest},
		{name: "pve_new_scheme_without_credential", nodeID: "pve-0", body: map[string]any{"host": "http://pve1.local:8006"}, wantCode: http.StatusBadRequest},
		{name: "pve_new_port_without_credential", nodeID: "pve-0", body: map[string]any{"host": "https://pve1.local:8443"}, wantCode: http.StatusBadRequest},
		{name: "pve_new_host_with_redacted_placeholder", nodeID: "pve-0", body: map[string]any{"host": "https://elsewhere.example:8006", "tokenValue": "********"}, wantCode: http.StatusBadRequest},
		{name: "pve_new_host_with_password_ignored_for_stored_token", nodeID: "pve-0", body: map[string]any{"host": "https://elsewhere.example:8006", "tokenName": "root@pam!pulse", "password": "unused"}, wantCode: http.StatusBadRequest},
		{name: "pve_new_member_address_without_credential", nodeID: "pve-0", body: map[string]any{"clusterEndpointOverrides": memberOverride("pve1", "elsewhere.example:8006")}, wantCode: http.StatusBadRequest},
		{name: "pve_changed_member_address_without_credential", nodeID: "pve-0", body: map[string]any{"clusterEndpointOverrides": memberOverride("pve2", "10.0.0.22")}, wantCode: http.StatusBadRequest},
		{name: "pve_changed_member_port_without_credential", nodeID: "pve-0", body: map[string]any{"clusterEndpointOverrides": memberOverride("pve2", "10.0.0.2:8443")}, wantCode: http.StatusBadRequest},
		{name: "pve_member_override_switching_from_ip_to_hostname_without_credential", nodeID: "pve-0", body: map[string]any{"clusterEndpointOverrides": memberOverride("pve1", "pve1.local")}, wantCode: http.StatusBadRequest},
		{name: "pbs_new_host_without_credential", nodeID: "pbs-0", body: map[string]any{"host": "https://elsewhere.example:8007"}, wantCode: http.StatusBadRequest},
		{name: "pmg_new_host_without_credential", nodeID: "pmg-0", body: map[string]any{"host": "https://elsewhere.example:8006"}, wantCode: http.StatusBadRequest},

		{name: "pve_same_host_without_credential", nodeID: "pve-0", body: map[string]any{"name": "renamed", "host": "https://PVE1.local:8006/"}, wantCode: http.StatusOK},
		{name: "pve_same_member_address_without_credential", nodeID: "pve-0", body: map[string]any{"clusterEndpointOverrides": memberOverride("pve2", "10.0.0.2")}, wantCode: http.StatusOK},
		{name: "pve_same_member_address_equivalent_spelling_without_credential", nodeID: "pve-0", body: map[string]any{"clusterEndpointOverrides": memberOverride("pve2", "https://10.0.0.2:8006/")}, wantCode: http.StatusOK},
		{name: "pve_member_override_matching_effective_target_without_credential", nodeID: "pve-0", body: map[string]any{"clusterEndpointOverrides": memberOverride("pve1", "10.0.0.1")}, wantCode: http.StatusOK},
		{name: "pve_cleared_member_address_without_credential", nodeID: "pve-0", body: map[string]any{"clusterEndpointOverrides": memberOverride("pve2", "")}, wantCode: http.StatusOK},
		{name: "pve_new_host_with_token_value", nodeID: "pve-0", body: map[string]any{"host": "https://elsewhere.example:8006", "tokenValue": "entered-again"}, wantCode: http.StatusOK},
		{name: "pve_new_host_with_password", nodeID: "pve-0", body: map[string]any{"host": "https://elsewhere.example:8006", "user": "root@pam", "password": "entered-again"}, wantCode: http.StatusOK},
		{name: "pbs_same_host_in_stored_form_without_credential", nodeID: "pbs-0", body: map[string]any{"host": "pbs.local"}, wantCode: http.StatusOK},
		{name: "pbs_same_host_normalized_without_credential", nodeID: "pbs-0", body: map[string]any{"host": "https://pbs.local:8007"}, wantCode: http.StatusOK},
		{name: "pbs_new_host_with_password", nodeID: "pbs-0", body: map[string]any{"host": "https://elsewhere.example:8007", "user": "root@pam", "password": "entered-again"}, wantCode: http.StatusOK},
		{name: "pmg_new_host_with_token_value", nodeID: "pmg-0", body: map[string]any{"host": "https://elsewhere.example:8006", "tokenValue": "entered-again"}, wantCode: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newConfig(t)
			handler := newTestConfigHandlers(t, cfg)
			body, _ := json.Marshal(tc.body)
			req := httptest.NewRequest(http.MethodPut, "/api/config/nodes/"+tc.nodeID, bytes.NewBuffer(body))
			rec := httptest.NewRecorder()

			handler.HandleUpdateNode(rec, req)

			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.wantCode, rec.Body.String())
			}
			if tc.wantCode == http.StatusOK {
				if pve := cfg.PVEInstances[0]; !strings.EqualFold(pve.Host, "https://pve1.local:8006") && (pve.TokenValue == "pve-secret" || pve.Password == "pve-secret") {
					t.Fatalf("stored PVE secret followed the connection to %q", pve.Host)
				}
				if pbs := cfg.PBSInstances[0]; pbs.Host != "pbs.local" && pbs.Host != "https://pbs.local:8007" && pbs.Password == "pbs-secret" {
					t.Fatalf("stored PBS secret followed the connection to %q", pbs.Host)
				}
				if pmg := cfg.PMGInstances[0]; pmg.Host != "https://pmg.local:8006" && pmg.TokenValue == "pmg-secret" {
					t.Fatalf("stored PMG secret followed the connection to %q", pmg.Host)
				}
				return
			}
			if got := cfg.PVEInstances[0].Host; got != "https://pve1.local:8006" {
				t.Fatalf("refused update changed PVE host to %q", got)
			}
			if got := cfg.PVEInstances[0].ClusterEndpoints[0].IPOverride; got != "" {
				t.Fatalf("refused update set member address %q", got)
			}
			if got := cfg.PVEInstances[0].ClusterEndpoints[1].IPOverride; got != "10.0.0.2" {
				t.Fatalf("refused update changed member address to %q", got)
			}
			if got := cfg.PBSInstances[0].Host; got != "pbs.local" {
				t.Fatalf("refused update changed PBS host to %q", got)
			}
			if got := cfg.PMGInstances[0].Host; got != "https://pmg.local:8006" {
				t.Fatalf("refused update changed PMG host to %q", got)
			}
		})
	}
}

func TestNormalizeClusterEndpointIPOverride(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "", want: ""},
		{in: "  ", want: ""},
		{in: "10.0.0.5", want: "10.0.0.5"},
		{in: "10.0.0.5:8006", want: "10.0.0.5:8006"},
		{in: "node1.lan", want: "node1.lan"},
		{in: "node1.lan:8006", want: "node1.lan:8006"},
		{in: "fe80::1", want: "fe80::1"},
		{in: "[fe80::1]", want: "fe80::1"},
		{in: "[fe80::1]:8006", want: "[fe80::1]:8006"},
		{in: "https://10.0.0.5:8006/", want: "10.0.0.5:8006"},
		{in: "http://node1.lan", want: "node1.lan"},
		{in: "not a host", wantErr: true},
		{in: "node1.lan/path", wantErr: true},
		{in: "node1.lan:notaport", wantErr: true},
		{in: "user@node1.lan", wantErr: true},
	}
	for _, tc := range cases {
		got, err := normalizeClusterEndpointIPOverride(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("normalizeClusterEndpointIPOverride(%q) = %q, want error", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("normalizeClusterEndpointIPOverride(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("normalizeClusterEndpointIPOverride(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHandleUpdateNode_RejectsTokenNameChangeWithoutNewSecret(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{{
			Name:       "cluster",
			Host:       "https://pve.local:8006",
			TokenName:  "pulse-monitor@pve!old",
			TokenValue: "saved-secret",
		}},
	}
	handler := newTestConfigHandlers(t, cfg)

	body, _ := json.Marshal(map[string]any{
		"tokenName": "pulse-monitor@pve!new",
	})
	req := httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewBuffer(body))
	rec := httptest.NewRecorder()

	handler.HandleUpdateNode(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected token-name-only change to fail, got %d: %s", rec.Code, rec.Body.String())
	}
	node := cfg.PVEInstances[0]
	if node.TokenName != "pulse-monitor@pve!old" || node.TokenValue != "saved-secret" {
		t.Fatalf("token auth changed after rejected update: %+v", node)
	}
}

func TestHandleUpdateNode_RejectsTokenNameWithoutPreservedSecret(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{{
			Name:     "cluster",
			Host:     "https://pve.local:8006",
			User:     "root@pam",
			Password: "saved-password",
		}},
	}
	handler := newTestConfigHandlers(t, cfg)

	body, _ := json.Marshal(map[string]any{
		"tokenName": "pulse-monitor@pve!new",
	})
	req := httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewBuffer(body))
	rec := httptest.NewRecorder()

	handler.HandleUpdateNode(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected token auth without a secret to fail, got %d: %s", rec.Code, rec.Body.String())
	}
	node := cfg.PVEInstances[0]
	if node.Password != "saved-password" || node.TokenName != "" || node.TokenValue != "" {
		t.Fatalf("password auth changed after rejected update: %+v", node)
	}
}

func TestHandleUpdateNode_UserOnlyEditDoesNotClearProxmoxTokenAuth(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{
		DataPath: t.TempDir(),
		PBSInstances: []config.PBSInstance{{
			Name:           "backup",
			Host:           "https://pbs.local:8007",
			User:           "",
			Password:       "",
			TokenName:      "pulse-monitor@pbs!pulse-pbs-local",
			TokenValue:     "pbs-secret",
			MonitorBackups: false,
		}},
		PMGInstances: []config.PMGInstance{{
			Name:             "mail",
			Host:             "https://pmg.local:8006",
			User:             "",
			Password:         "",
			TokenName:        "pulse-monitor@pmg!pulse-pmg-local",
			TokenValue:       "pmg-secret",
			MonitorMailStats: false,
		}},
	}
	handler := newTestConfigHandlers(t, cfg)

	for _, tc := range []struct {
		name   string
		nodeID string
	}{
		{name: "pbs", nodeID: "pbs-0"},
		{name: "pmg", nodeID: "pmg-0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, _ := json.Marshal(map[string]any{
				"user": "someone",
			})
			req := httptest.NewRequest(http.MethodPut, "/api/config/nodes/"+tc.nodeID, bytes.NewBuffer(body))
			rec := httptest.NewRecorder()

			handler.HandleUpdateNode(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected update to succeed, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}

	pbs := cfg.PBSInstances[0]
	if pbs.TokenName != "pulse-monitor@pbs!pulse-pbs-local" || pbs.TokenValue != "pbs-secret" || pbs.User != "" || pbs.Password != "" {
		t.Fatalf("PBS token auth changed after user-only edit: %+v", pbs)
	}
	if pbs.MonitorBackups {
		t.Fatalf("PBS monitor backups should preserve false when omitted")
	}

	pmg := cfg.PMGInstances[0]
	if pmg.TokenName != "pulse-monitor@pmg!pulse-pmg-local" || pmg.TokenValue != "pmg-secret" || pmg.User != "" || pmg.Password != "" {
		t.Fatalf("PMG token auth changed after user-only edit: %+v", pmg)
	}
	if pmg.MonitorMailStats {
		t.Fatalf("PMG monitor mail stats should preserve false when omitted")
	}
}

// TestHandleUpdateNodePreservesDisabledVerifySSLThroughConsolidation covers
// #2140 end to end through the reported save path: an operator disables
// "Verify SSL certificate" on a cluster that also has an overlapping
// auto-registered standalone entry, saves, and reopens Manage. The save runs
// normalizePVEConfigState, which folds the standalone into the cluster; the
// disabled setting must survive that consolidation.
func TestHandleUpdateNodePreservesDisabledVerifySSLThroughConsolidation(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	cfg := &config.Config{
		DataPath: tempDir,
		PVEInstances: []config.PVEInstance{
			{
				Name:        "homelab",
				ClusterName: "cluster-A",
				IsCluster:   true,
				VerifySSL:   true,
				ClusterEndpoints: []config.ClusterEndpoint{
					{NodeName: "minipc", Host: "https://10.0.0.5:8006"},
				},
			},
			{
				Name:        "minipc-standalone",
				Host:        "10.0.0.5",
				Fingerprint: "fp-standalone",
				TokenName:   "pulse@pve!token",
				TokenValue:  "secret",
				VerifySSL:   true,
				Source:      "agent",
			},
		},
	}
	handler := newTestConfigHandlers(t, cfg)

	body, _ := json.Marshal(map[string]any{"verifySSL": false})
	req := httptest.NewRequest(http.MethodPut, "/api/config/nodes/pve-0", bytes.NewBuffer(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateNode(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(cfg.PVEInstances) != 1 {
		t.Fatalf("instances = %d, want 1 after consolidation", len(cfg.PVEInstances))
	}
	if cfg.PVEInstances[0].VerifySSL {
		t.Fatalf("save re-enabled the disabled VerifySSL through consolidation (#2140)")
	}

	nodes := handler.GetAllNodesForAPI(req.Context())
	if len(nodes) != 1 {
		t.Fatalf("nodes = %d, want 1", len(nodes))
	}
	if nodes[0].VerifySSL {
		t.Fatalf("GET projection VerifySSL = true, want false after disabling (#2140)")
	}
}
