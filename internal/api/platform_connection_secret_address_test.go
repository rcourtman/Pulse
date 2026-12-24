package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/vmware"
	"github.com/stretchr/testify/require"
)

type secretAddressCase struct {
	name    string
	body    map[string]any
	refused bool
}

func requireSecretAddressRefusal(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "validation_error", body.Code)
	require.Contains(t, body.Error, "Changing the connection address requires entering the password")
}

func TestTrueNASSavedSecretsStayWithTheirAddress(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)

	cases := []secretAddressCase{
		{name: "host with secret omitted", body: map[string]any{"host": "other.local"}, refused: true},
		{name: "host with secret masked", body: map[string]any{"host": "other.local", "apiKey": "********"}, refused: true},
		{name: "host with secret null", body: map[string]any{"host": "other.local", "apiKey": nil}, refused: true},
		{name: "host while disabling", body: map[string]any{"host": "other.local", "enabled": false}, refused: true},
		{name: "port", body: map[string]any{"port": 8443}, refused: true},
		{name: "scheme flag", body: map[string]any{"port": 443, "useHttps": false}, refused: true},
		{name: "scheme in host", body: map[string]any{"host": "http://nas.local", "port": 443}, refused: true},
		{name: "host with secret entered", body: map[string]any{"host": "other.local", "apiKey": "entered"}},
		{name: "host with same secret entered", body: map[string]any{"host": "other.local", "apiKey": "saved-key"}},
		{name: "respelled address", body: map[string]any{"host": "HTTPS://NAS.local:443/", "port": 443}},
		{name: "other edits", body: map[string]any{"name": "renamed", "insecureSkipVerify": true, "monitorPools": false}},
		{name: "disable", body: map[string]any{"enabled": false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, persistence, _ := newTrueNASHandlersForTest(t, nil)
			stored := config.TrueNASInstance{ID: "alpha", Name: "nas", Host: "nas.local", APIKey: "saved-key", Username: "pulse", UseHTTPS: true, Enabled: true}
			require.NoError(t, persistence.SaveTrueNASConfig([]config.TrueNASInstance{stored}))
			dials := 0
			handler.newClient = func(truenas.ClientConfig) (trueNASClient, error) {
				dials++
				return &fakeTrueNASClient{}, nil
			}
			body := marshalTrueNASRequest(t, tc.body)
			run := func(handle http.HandlerFunc, method, suffix string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				handle(rec, httptest.NewRequest(method, "/api/truenas/connections/alpha"+suffix, bytes.NewReader(body)))
				return rec
			}
			test := run(handler.HandleTestSavedConnection, http.MethodPost, "/test")
			preview := run(handler.HandlePreviewSavedConnection, http.MethodPost, "/preview")
			update := run(handler.HandleUpdate, http.MethodPut, "")

			saved, err := persistence.LoadTrueNASConfig()
			require.NoError(t, err)
			if tc.refused {
				requireSecretAddressRefusal(t, test)
				requireSecretAddressRefusal(t, preview)
				requireSecretAddressRefusal(t, update)
				require.Zero(t, dials)
				require.Equal(t, "nas.local", saved[0].Host)
				require.True(t, saved[0].Enabled)
				return
			}
			require.Equal(t, http.StatusOK, test.Code, test.Body.String())
			require.Equal(t, 1, dials)
			require.NotContains(t, preview.Body.String(), "connection address")
			require.Equal(t, http.StatusOK, update.Code, update.Body.String())
			want := "saved-key"
			if entered, ok := tc.body["apiKey"].(string); ok {
				want = entered
			}
			require.Equal(t, want, saved[0].APIKey)
		})
	}
}

// A connection disabled with a secret kept for its old address must not send it
// to a new one once enabled, and can be enabled again without the secret.
func TestTrueNASDisabledConnectionKeepsSecretWithAddress(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)
	handler, persistence, _ := newTrueNASHandlersForTest(t, nil)
	require.NoError(t, persistence.SaveTrueNASConfig([]config.TrueNASInstance{
		{ID: "alpha", Host: "nas.local", Password: "saved", Username: "pulse", UseHTTPS: true},
	}))
	put := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.HandleUpdate(rec, httptest.NewRequest(http.MethodPut, "/api/truenas/connections/alpha", strings.NewReader(body)))
		return rec
	}
	requireSecretAddressRefusal(t, put(`{"host":"other.local"}`))
	require.Equal(t, http.StatusOK, put(`{"name":"renamed"}`).Code)
	require.Equal(t, http.StatusOK, put(`{"enabled":true}`).Code)
}

func TestVMwareSavedPasswordStaysWithItsAddress(t *testing.T) {
	setVMwareFeatureForTest(t, true)
	setMockModeForTest(t, false)

	cases := []secretAddressCase{
		{name: "host with password omitted", body: map[string]any{"host": "other.local"}, refused: true},
		{name: "host with password masked", body: map[string]any{"host": "other.local", "password": "********"}, refused: true},
		{name: "host while disabling", body: map[string]any{"host": "other.local", "enabled": false}, refused: true},
		{name: "port", body: map[string]any{"port": 8443}, refused: true},
		{name: "port in host", body: map[string]any{"host": "vc.local:8443"}, refused: true},
		{name: "scheme", body: map[string]any{"host": "http://vc.local"}, refused: true},
		{name: "host with password entered", body: map[string]any{"host": "other.local", "password": "entered"}},
		{name: "respelled address", body: map[string]any{"host": "HTTPS://VC.local/", "port": 443}},
		{name: "other edits", body: map[string]any{"name": "renamed", "username": "operator"}},
		{name: "disable", body: map[string]any{"enabled": false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, persistence := newVMwareHandlersForTest(t)
			monitor, _, _ := newTestMonitor(t)
			handler.getMonitor = func(context.Context) *monitoring.Monitor { return monitor }
			// No saved port: records from older versions use the default.
			stored := config.VMwareVCenterInstance{ID: "alpha", Name: "vc", Host: "vc.local", Username: "pulse", Password: "saved-password", Enabled: true}
			require.NoError(t, persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{stored}))
			dials := 0
			handler.newClient = func(vmware.ClientConfig) (vmwareClient, error) {
				dials++
				return &fakeVMwareClient{}, nil
			}
			handler.previewRecords = func(context.Context, config.VMwareVCenterInstance) ([]unifiedresources.IngestRecord, error) {
				dials++
				return nil, nil
			}
			body := marshalVMwareRequest(t, tc.body)
			run := func(handle http.HandlerFunc, method, suffix string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				handle(rec, httptest.NewRequest(method, "/api/vmware/connections/alpha"+suffix, bytes.NewReader(body)))
				return rec
			}
			test := run(handler.HandleTestSavedConnection, http.MethodPost, "/test")
			preview := run(handler.HandlePreviewSavedConnection, http.MethodPost, "/preview")
			update := run(handler.HandleUpdate, http.MethodPut, "")

			saved, err := persistence.LoadVMwareConfig()
			require.NoError(t, err)
			if tc.refused {
				requireSecretAddressRefusal(t, test)
				requireSecretAddressRefusal(t, preview)
				requireSecretAddressRefusal(t, update)
				require.Zero(t, dials)
				require.Equal(t, "vc.local", saved[0].Host)
				return
			}
			require.Equal(t, http.StatusOK, test.Code, test.Body.String())
			require.NotContains(t, preview.Body.String(), "connection address")
			require.Equal(t, http.StatusOK, update.Code, update.Body.String())
			want := "saved-password"
			if entered, ok := tc.body["password"].(string); ok {
				want = entered
			}
			require.Equal(t, want, saved[0].Password)
		})
	}
}

// Older versions could save an address the client refuses. It can still be
// renamed or disabled without the password.
func TestSavedConnectionWithUnreadableAddressStaysEditable(t *testing.T) {
	storedVM := config.VMwareVCenterInstance{Host: "http://vc.local", Password: "saved"}
	updatedVM := storedVM.Redacted()
	normalizeVMwareInstance(&updatedVM)
	require.NoError(t, preserveVMwareSecrets(&updatedVM, storedVM))
	require.Equal(t, "saved", updatedVM.Password)

	storedNAS := config.TrueNASInstance{Host: "https://nas.local/ui", APIKey: "saved", UseHTTPS: true}
	updatedNAS := storedNAS.Redacted()
	require.NoError(t, preserveTrueNASSecrets(&updatedNAS, storedNAS))
	updatedNAS = storedNAS.Redacted()
	updatedNAS.Host = "https://other.local/ui"
	require.ErrorIs(t, preserveTrueNASSecrets(&updatedNAS, storedNAS), errTrueNASAddressNeedsSecret)
}

func TestSSOClientSecretStaysWithItsIssuer(t *testing.T) {
	for _, tc := range []struct {
		name, issuer, secret string
		refused              bool
	}{
		{name: "lookalike host", issuer: "https://İdp.example.test/oidc", refused: true},
		{name: "other host", issuer: "https://other.example.test/oidc", refused: true},
		{name: "other path", issuer: "https://idp.example.test/other", refused: true},
		{name: "other port", issuer: "https://idp.example.test:8443/oidc", refused: true},
		{name: "plain http", issuer: "http://idp.example.test/oidc", refused: true},
		{name: "other host with secret entered", issuer: "https://other.example.test/oidc", secret: "entered"},
		{name: "respelled", issuer: "HTTPS://IDP.example.test:443/oidc/"},
		{name: "unchanged", issuer: "https://idp.example.test/oidc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, original := seedUnrepresentedSSO(t, config.SSOProviderTypeOIDC)
			payload := map[string]any{"name": "Renamed", "type": "oidc", "oidc": map[string]any{
				"issuerUrl": tc.issuer, "clientId": "pulse", "clientSecret": tc.secret,
			}}
			rec := ssoUpdateRequest(r, original.ID, bytes.NewReader(ssoUpdateJSON(t, payload)))
			saved, err := r.persistence.LoadSSOConfig()
			require.NoError(t, err)
			oidc := saved.GetProvider(original.ID).OIDC
			if tc.refused {
				require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), "requires entering the client secret again")
				require.Equal(t, original.OIDC.IssuerURL, oidc.IssuerURL)
				return
			}
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			want := original.OIDC.ClientSecret
			if tc.secret != "" {
				want = tc.secret
			}
			require.Equal(t, want, oidc.ClientSecret)
		})
	}
}
