package hostagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// pendingRegistrationPulse is a Pulse server whose registration check and
// registration can each be taken down.
type pendingRegistrationPulse struct {
	checkDown    bool
	registerDown bool
	registered   bool
	secrets      []string
}

func (s *pendingRegistrationPulse) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var payload autoRegisterRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, "bad payload", http.StatusBadRequest)
		return
	}
	if payload.CheckRegistration {
		if s.checkDown {
			http.Error(w, "starting", http.StatusServiceUnavailable)
			return
		}
		_, _ = fmt.Fprintf(w, `{"registered":%t,"sourceExists":true,"canRegister":true}`, s.registered)
		return
	}
	if s.registerDown {
		http.Error(w, "starting", http.StatusServiceUnavailable)
		return
	}
	s.registered = true
	s.secrets = append(s.secrets, payload.TokenValue)
	_ = json.NewEncoder(w).Encode(autoRegisterResponse{
		Status: "success", Action: "use_token", Type: string(payload.Type), Source: string(payload.Source),
		Host: payload.Host, NodeID: "node-1", NodeName: "node-1", TokenID: payload.TokenID, TokenValue: payload.TokenValue,
	})
}

// newPendingRegistrationAgent returns an agent on a PVE host and a counter of
// the token secrets Proxmox has issued.
func newPendingRegistrationAgent(t *testing.T, pulse *pendingRegistrationPulse) (*Agent, *int) {
	t.Helper()
	server := httptest.NewServer(pulse)
	t.Cleanup(server.Close)

	issued := 0
	mc := &mockCollector{
		statFn:      os.Stat,
		mkdirAllFn:  os.MkdirAll,
		chmodFn:     os.Chmod,
		writeFileFn: os.WriteFile,
		lookPathFn: func(file string) (string, error) {
			if file == "pvesh" {
				return "/usr/bin/pvesh", nil
			}
			return "", os.ErrNotExist
		},
		commandCombinedOutputFn: func(_ context.Context, name string, arg ...string) (string, error) {
			if name == "pveum" && len(arg) > 2 && arg[1] == "token" && arg[2] == "add" {
				issued++
				return fmt.Sprintf("│ value │ secret-%d │", issued), nil
			}
			return "", nil
		},
	}
	return &Agent{
		cfg:             Config{APIToken: "agent-token"},
		logger:          zerolog.Nop(),
		httpClient:      server.Client(),
		collector:       &uidOverrideCollector{SystemCollector: mc, uid: 0},
		trimmedPulseURL: server.URL,
		hostname:        "node-1",
		reportIP:        "10.0.0.9",
		stateDir:        t.TempDir(),
	}, &issued
}

func runPendingHealthCheck(t *testing.T, agent *Agent) {
	t.Helper()
	for _, destination := range agent.proxmoxDestinations() {
		destination.setup.retryBackoffs = []time.Duration{}
		if _, err := destination.setup.RunHealthCheck(context.Background()); err != nil {
			t.Fatalf("RunHealthCheck: %v", err)
		}
	}
}

func TestProxmoxHealthCheckResendsRotatedTokenAfterFailedRegistration(t *testing.T) {
	pulse := &pendingRegistrationPulse{registerDown: true}
	agent, issued := newPendingRegistrationAgent(t, pulse)
	agent.proxmoxDestinations()[0].setup.markTypeAsRegistered(proxmoxProductPVE)

	runPendingHealthCheck(t, agent)
	runPendingHealthCheck(t, agent)
	if *issued != 1 {
		t.Fatalf("token secrets issued while Pulse was unavailable = %d, want 1", *issued)
	}

	pulse.registerDown = false
	runPendingHealthCheck(t, agent)
	if len(pulse.secrets) != 1 || pulse.secrets[0] != "secret-1" {
		t.Fatalf("secrets registered after Pulse recovered = %v, want the rotated one", pulse.secrets)
	}
	if !agent.proxmoxDestinations()[0].setup.isTypeRegistered(proxmoxProductPVE) {
		t.Fatal("node is not marked as registered after recovery")
	}
}

func TestProxmoxHealthCheckRegistersNodeWhenPulseWasDownAtStartup(t *testing.T) {
	pulse := &pendingRegistrationPulse{checkDown: true}
	agent, issued := newPendingRegistrationAgent(t, pulse)

	agent.runProxmoxSetup(context.Background())
	if *issued != 0 {
		t.Fatalf("token secrets issued before Pulse was reachable = %d, want 0", *issued)
	}

	pulse.checkDown = false
	runPendingHealthCheck(t, agent)
	if len(pulse.secrets) != 1 || *issued != 1 {
		t.Fatalf("registered secrets = %v, issued = %d, want one registration", pulse.secrets, *issued)
	}
}
