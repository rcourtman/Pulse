package remoteconfig

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func gapSigningKey(t *testing.T) (string, ed25519.PrivateKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(public), private
}

// gapSignedResponse is a genuinely signed config that keeps commands off.
func gapSignedResponse(t *testing.T, key ed25519.PrivateKey, issued, expires time.Time) Response {
	t.Helper()
	commands := false
	settings := map[string]interface{}{"interval": "1m", "enable_docker": true}
	signature, err := SignConfigPayload(SignedConfigPayload{
		AgentID: "agent-1", IssuedAt: issued, ExpiresAt: expires, CommandsEnabled: &commands, Settings: settings,
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	resp := Response{Success: true, AgentID: "agent-1"}
	resp.Config.CommandsEnabled = &commands
	resp.Config.Settings = settings
	resp.Config.IssuedAt = issued
	resp.Config.ExpiresAt = expires
	resp.Config.Signature = signature
	return resp
}

func gapFetch(t *testing.T, resp Response) (map[string]interface{}, *bool, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()
	return New(Config{PulseURL: server.URL, APIToken: "token", AgentID: "agent-1"}).Fetch(context.Background())
}

// Whoever can alter the answer on its way to the agent must not be able to turn
// on remote commands, change a setting, or make an old config last longer.
func TestGapAlteredSignedConfigIsRefused(t *testing.T) {
	public, private := gapSigningKey(t)
	t.Setenv("PULSE_AGENT_CONFIG_PUBLIC_KEYS", public)
	now := time.Now().UTC()

	if settings, commands, err := gapFetch(t, gapSignedResponse(t, private, now, now.Add(5*time.Minute))); err != nil || commands == nil || *commands || settings["interval"] != "1m" {
		t.Fatalf("unaltered config = %v, %v, %v, want it accepted", settings, commands, err)
	}

	on := true
	for name, alter := range map[string]func(*Response){
		"commands turned on":  func(r *Response) { r.Config.CommandsEnabled = &on },
		"commands removed":    func(r *Response) { r.Config.CommandsEnabled = nil },
		"setting changed":     func(r *Response) { r.Config.Settings["interval"] = "24h" },
		"setting added":       func(r *Response) { r.Config.Settings["disable_auto_update"] = true },
		"setting removed":     func(r *Response) { delete(r.Config.Settings, "enable_docker") },
		"expiry extended":     func(r *Response) { r.Config.ExpiresAt = now.Add(24 * time.Hour) },
		"issue date advanced": func(r *Response) { r.Config.IssuedAt = now.Add(time.Second) },
	} {
		t.Run(name, func(t *testing.T) {
			resp := gapSignedResponse(t, private, now, now.Add(5*time.Minute))
			alter(&resp)
			if settings, commands, err := gapFetch(t, resp); err == nil || settings != nil || commands != nil {
				t.Fatalf("altered config = %v, %v, %v, want nothing but an error", settings, commands, err)
			}
		})
	}
}

// While a signing key is being replaced, agents trust both keys. Neither may be
// ignored, and a key that is no longer listed must stop working.
func TestGapSigningKeyRotation(t *testing.T) {
	oldPublic, oldPrivate := gapSigningKey(t)
	newPublic, newPrivate := gapSigningKey(t)
	now := time.Now().UTC()
	for _, tc := range []struct {
		name, trusted string
		key           ed25519.PrivateKey
		accepted      bool
	}{
		{"old key during rotation", oldPublic + ", " + newPublic, oldPrivate, true},
		{"new key during rotation", oldPublic + ", " + newPublic, newPrivate, true},
		{"old key afterwards", newPublic, oldPrivate, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PULSE_AGENT_CONFIG_PUBLIC_KEYS", tc.trusted)
			_, _, err := gapFetch(t, gapSignedResponse(t, tc.key, now, now.Add(5*time.Minute)))
			if (err == nil) != tc.accepted {
				t.Fatalf("Fetch error = %v, want accepted = %v", err, tc.accepted)
			}
		})
	}
}

// Home servers rarely have exact clocks. A machine that is a minute off must
// still get its settings.
func TestGapSignedConfigToleratesSmallClockDifference(t *testing.T) {
	public, private := gapSigningKey(t)
	t.Setenv("PULSE_AGENT_CONFIG_PUBLIC_KEYS", public)
	now := time.Now().UTC()
	for name, resp := range map[string]Response{
		"agent clock behind": gapSignedResponse(t, private, now.Add(time.Minute), now.Add(6*time.Minute)),
		"agent clock ahead":  gapSignedResponse(t, private, now.Add(-6*time.Minute), now.Add(-time.Minute)),
	} {
		t.Run(name, func(t *testing.T) {
			if settings, _, err := gapFetch(t, resp); err != nil || settings["interval"] != "1m" {
				t.Fatalf("config = %v, %v, want it accepted", settings, err)
			}
		})
	}
}
