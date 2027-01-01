package licensing

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func replacementActivation(t *testing.T) *ActivateInstallationResponse {
	t.Helper()
	expiresAt := time.Now().Add(72 * time.Hour)
	return &ActivateInstallationResponse{
		License: ActivateResponseLicense{LicenseID: "lic_new", State: "active", Tier: "pro"},
		Installation: ActivateResponseInstallation{
			InstallationID:    "inst_new",
			InstallationToken: "pit_live_new",
			Status:            "active",
		},
		Grant: GrantEnvelope{
			JWT: makeTestGrantJWT(t, &GrantClaims{
				LicenseID:      "lic_new",
				InstallationID: "inst_new",
				LicenseVersion: 1,
				Tier:           "pro",
				State:          "active",
				IssuedAt:       time.Now().Unix(),
				ExpiresAt:      expiresAt.Unix(),
			}),
			JTI:       "grt_new",
			ExpiresAt: expiresAt.UTC().Format(time.RFC3339),
		},
	}
}

// activateReplacement stands in for an administrator entering another key
// while a background request for the previous installation is in flight.
func activateReplacement(t *testing.T, svc *Service, persistence *Persistence) {
	t.Helper()
	if _, err := svc.applyActivationResponse(replacementActivation(t), "fp-status", "", persistence, ActivationContinuity{}); err != nil {
		t.Fatalf("apply replacement activation: %v", err)
	}
}

func requireReplacementActive(t *testing.T, svc *Service) {
	t.Helper()
	state := svc.GetActivationState()
	if state == nil {
		t.Fatal("new activation was cleared by an answer about the previous installation")
	}
	if state.InstallationID != "inst_new" || state.GrantJTI != "grt_new" || state.LicenseVersion != 1 || state.PaidAccessSuspended {
		t.Fatalf("new activation was altered by an answer about the previous installation: id=%s grant=%s version=%d suspended=%v",
			state.InstallationID, state.GrantJTI, state.LicenseVersion, state.PaidAccessSuspended)
	}
	if lic := svc.Current(); lic == nil || lic.Claims.LicenseID != "lic_new" {
		t.Fatalf("current license is not the newly activated one: %+v", lic)
	}
}

func TestGrantRefreshDiscardsAnswerForReplacedActivation(t *testing.T) {
	setupTestPublicKey(t)
	oldGrant := makeTestGrantJWT(t, &GrantClaims{
		LicenseID:      "lic_status",
		InstallationID: "inst_status",
		LicenseVersion: 2,
		Tier:           "pro",
		State:          "active",
		IssuedAt:       time.Now().Unix(),
		ExpiresAt:      time.Now().Add(72 * time.Hour).Unix(),
	})
	entered := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		json.NewEncoder(w).Encode(RefreshGrantResponse{Grant: GrantEnvelope{
			JWT: oldGrant, JTI: "grt_old_refreshed", ExpiresAt: time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339),
		}})
	}))
	defer server.Close()

	persistence, err := NewPersistence(t.TempDir())
	if err != nil {
		t.Fatalf("NewPersistence: %v", err)
	}
	svc := NewService()
	svc.SetPersistence(persistence)
	svc.SetLicenseServerClient(NewLicenseServerClient(server.URL))
	svc.mu.Lock()
	svc.activationState = testInstallationStatusState(1)
	svc.mu.Unlock()

	result := make(chan error, 1)
	go func() { result <- svc.refreshGrantOnce(context.Background()) }()
	<-entered
	activateReplacement(t, svc, persistence)
	close(release)
	if err := <-result; err != nil {
		t.Fatalf("refreshGrantOnce: %v", err)
	}

	requireReplacementActive(t, svc)
	saved, err := persistence.LoadActivationState()
	if err != nil {
		t.Fatalf("LoadActivationState: %v", err)
	}
	if saved == nil || saved.InstallationID != "inst_new" || saved.GrantJTI != "grt_new" {
		t.Fatalf("saved activation is not the new one: %+v", saved)
	}
}

func TestActivationLoopsKeepActivationThatReplacedARejectedOne(t *testing.T) {
	setupTestPublicKey(t)
	for _, code := range []string{"INSTALLATION_REVOKED", "LICENSE_SUSPENDED"} {
		for _, loopName := range []string{"status", "refresh"} {
			t.Run(loopName+"/"+code, func(t *testing.T) {
				entered := make(chan struct{})
				release := make(chan struct{})
				settled := make(chan struct{})
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != "Bearer pit_live_status" {
						// The loop went on to serve the new installation.
						select {
						case <-settled:
						default:
							close(settled)
						}
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					close(entered)
					<-release
					w.WriteHeader(http.StatusForbidden)
					json.NewEncoder(w).Encode(map[string]any{"code": code, "message": "rejected"})
				}))
				defer server.Close()

				svc := NewService()
				svc.SetLicenseServerClient(NewLicenseServerClient(server.URL))
				svc.mu.Lock()
				svc.activationState = testInstallationStatusState(1)
				svc.mu.Unlock()

				var loopSettled func() bool
				if loopName == "status" {
					svc.StartInstallationStatusPoll(context.Background())
					defer svc.StopInstallationStatusPoll()
					loop := svc.installationStatus
					// Either the loop ended or it scheduled its next check.
					loopSettled = func() bool {
						loop.mu.Lock()
						defer loop.mu.Unlock()
						return !loop.running || !loop.nextCheckAt.IsZero()
					}
				} else {
					setImmediateGrantRefreshLoop(t, svc)
					svc.StartGrantRefresh(context.Background())
					defer svc.StopGrantRefresh()
					loop := svc.grantRefresh
					loopSettled = func() bool {
						select {
						case <-settled:
							return true
						default:
						}
						loop.mu.Lock()
						defer loop.mu.Unlock()
						return !loop.running
					}
				}
				<-entered
				activateReplacement(t, svc, nil)
				close(release)
				waitForCondition(t, time.Second, loopSettled, "loop did not handle the rejection")
				requireReplacementActive(t, svc)
			})
		}
	}
}

func TestStopGrantRefreshDoesNotWaitForARestartedLoop(t *testing.T) {
	setupTestPublicKey(t)
	grant := makeTestGrantJWT(t, &GrantClaims{
		LicenseID:      "lic_status",
		InstallationID: "inst_status",
		LicenseVersion: 2,
		Tier:           "pro",
		State:          "active",
		IssuedAt:       time.Now().Unix(),
		ExpiresAt:      time.Now().Add(72 * time.Hour).Unix(),
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(RefreshGrantResponse{
			Grant:         GrantEnvelope{JWT: grant, JTI: "grt_2", ExpiresAt: time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)},
			RefreshPolicy: RefreshHints{IntervalSeconds: 3600},
		})
	}))
	defer server.Close()

	svc := NewService()
	svc.SetLicenseServerClient(NewLicenseServerClient(server.URL))
	svc.mu.Lock()
	svc.activationState = testInstallationStatusState(1)
	svc.mu.Unlock()
	entered := make(chan struct{})
	release := make(chan struct{})
	svc.SetLicenseChangeCallback(func(*License) {
		close(entered)
		<-release
	})
	setImmediateGrantRefreshLoop(t, svc)
	svc.StartGrantRefresh(context.Background())
	<-entered

	loop := svc.grantRefresh
	stopped := make(chan struct{})
	go func() {
		svc.StopGrantRefresh()
		close(stopped)
	}()
	waitForCondition(t, time.Second, func() bool {
		loop.mu.Lock()
		defer loop.mu.Unlock()
		return !loop.running
	}, "stop did not reach the running loop")
	svc.StartGrantRefresh(context.Background())
	close(release)

	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("stop waited for the loop that was started after it")
	}
	loop.mu.Lock()
	running := loop.running
	loop.mu.Unlock()
	if !running {
		t.Fatal("the finished loop marked its successor as stopped")
	}
	svc.StopGrantRefresh()
}
