package remoteconfig

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agentprotocol "github.com/rcourtman/pulse-go-rewrite/internal/agenttarget/protocol"
)

func TestClient_Fetch(t *testing.T) {
	t.Run("successful fetch with full config", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/agents/agent/agent-1/config" {
				t.Errorf("Expected path /api/agents/agent/agent-1/config, got %s", r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if r.Header.Get("Authorization") != "Bearer token-123" {
				t.Errorf("Expected Authorization header 'Bearer token-123', got %s", r.Header.Get("Authorization"))
			}

			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{
				"success": true,
				"agentId": "agent-1",
				"config": {
					"commandsEnabled": true,
					"settings": {
						"interval": "1m",
						"enable_docker": false
					}
				}
			}`))
		}))
		defer ts.Close()

		client := New(Config{
			PulseURL: ts.URL,
			APIToken: "token-123",
			AgentID:  "agent-1",
		})

		settings, commandsEnabled, err := client.Fetch(context.Background())
		if err != nil {
			t.Fatalf("Fetch failed: %v", err)
		}

		if commandsEnabled == nil || *commandsEnabled != true {
			t.Errorf("Expected commandsEnabled=true, got %v", commandsEnabled)
		}

		if settings["interval"] != "1m" {
			t.Errorf("Expected interval='1m', got %v", settings["interval"])
		}
		if settings["enable_docker"] != false {
			t.Errorf("Expected enable_docker=false, got %v", settings["enable_docker"])
		}
	})

	t.Run("signature required without signature", func(t *testing.T) {
		t.Setenv("PULSE_AGENT_CONFIG_SIGNATURE_REQUIRED", "true")
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{
				"success": true,
				"agentId": "agent-1",
				"config": {
					"commandsEnabled": true,
					"settings": {
						"interval": "1m"
					}
				}
			}`))
		}))
		defer ts.Close()

		client := New(Config{
			PulseURL: ts.URL,
			APIToken: "token-123",
			AgentID:  "agent-1",
		})

		_, _, err := client.Fetch(context.Background())
		if err == nil {
			t.Fatal("Expected error, got nil")
		}
		if !strings.Contains(err.Error(), "signature required") {
			t.Fatalf("Expected signature required error, got %v", err)
		}
	})

	t.Run("server error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer ts.Close()

		client := New(Config{PulseURL: ts.URL, APIToken: "t", AgentID: "a"})
		_, _, err := client.Fetch(context.Background())
		if err == nil {
			t.Fatal("Expected error, got nil")
		}
	})

	t.Run("missing agent ID", func(t *testing.T) {
		client := New(Config{PulseURL: "http://localhost", APIToken: "t", AgentID: ""})
		_, _, err := client.Fetch(context.Background())
		if err == nil {
			t.Fatal("Expected error for missing agent ID, got nil")
		}
	})
}

func TestClient_ResolveAgentID(t *testing.T) {
	t.Parallel()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agents/agent/lookup" {
			w.WriteHeader(http.StatusNotFound)
			return
		}

		switch r.URL.Query().Get("hostname") {
		case "known":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"success":true,"agent":{"id":"agent-123"}}`))
		case "unknown":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"success":false}`))
		case "bad":
			w.WriteHeader(http.StatusInternalServerError)
		case "invalid":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`not-json`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := New(Config{
		PulseURL: ts.URL,
		APIToken: "token",
	})

	if got, err := client.resolveAgentID(context.Background(), agentprotocol.Unified); err != nil || got != "" {
		t.Fatalf("expected empty agentID for blank hostname, got %q err=%v", got, err)
	}

	client.cfg.Hostname = "known"
	if got, err := client.resolveAgentID(context.Background(), agentprotocol.Unified); err != nil || got != "agent-123" {
		t.Fatalf("expected agent-123, got %q err=%v", got, err)
	}

	client.cfg.Hostname = "unknown"
	if got, err := client.resolveAgentID(context.Background(), agentprotocol.Unified); err != nil || got != "" {
		t.Fatalf("expected empty agentID, got %q err=%v", got, err)
	}

	client.cfg.Hostname = "bad"
	if _, err := client.resolveAgentID(context.Background(), agentprotocol.Unified); err == nil {
		t.Fatal("expected error for server failure")
	}

	client.cfg.Hostname = "invalid"
	if _, err := client.resolveAgentID(context.Background(), agentprotocol.Unified); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}
