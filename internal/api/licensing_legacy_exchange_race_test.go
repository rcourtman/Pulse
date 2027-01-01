package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	licensetestsupport "github.com/rcourtman/pulse-go-rewrite/pkg/licensing/testsupport"
)

const newerKeyForTest = "ppk_live_newer"

// newLegacyExchangeRaceHandlers saves a v5 license and serves a license server
// whose v5 exchange is answered by exchange, by attempt number from 1. Entering
// newerKeyForTest creates the installation "inst_newer".
func newLegacyExchangeRaceHandlers(t *testing.T, exchange func(attempt int32, answer func(installationID string), refuse func(status int))) (*LicenseHandlers, *pkglicensing.Persistence, *config.FileBillingStore) {
	t.Helper()
	t.Setenv("PULSE_LICENSE_DEV_MODE", "false")
	grantJWT, grantPublicKey, err := licensetestsupport.GenerateGrantJWTForTesting(pkglicensing.GrantClaims{
		LicenseID:      "lic_race",
		LicenseVersion: 1,
		Tier:           "pro",
		State:          "active",
		IssuedAt:       time.Now().Unix(),
		ExpiresAt:      time.Now().Add(72 * time.Hour).Unix(),
	})
	require.NoError(t, err)
	pkglicensing.SetPublicKey(grantPublicKey)
	t.Cleanup(func() { pkglicensing.SetPublicKey(nil) })

	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleTestInstallationStatus(w, r, 1) {
			return
		}
		answer := func(installationID string) {
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(pkglicensing.ActivateInstallationResponse{
				License:      pkglicensing.ActivateResponseLicense{LicenseID: "lic_race", State: "active", Tier: "pro"},
				Installation: pkglicensing.ActivateResponseInstallation{InstallationID: installationID, InstallationToken: "pit_live_" + installationID, Status: "active"},
				Grant:        pkglicensing.GrantEnvelope{JWT: grantJWT, JTI: "grant_" + installationID, ExpiresAt: time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)},
			})
		}
		if r.URL.Path == "/v1/activate" {
			answer("inst_newer")
			return
		}
		exchange(attempts.Add(1), answer, func(status int) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "refused", "message": "refused", "retryable": status >= 500})
		})
	}))
	t.Cleanup(server.Close)
	t.Setenv("PULSE_LICENSE_SERVER_URL", server.URL)

	baseDir := t.TempDir()
	mtp := config.NewMultiTenantPersistence(baseDir)
	cp, err := mtp.GetPersistence("default")
	require.NoError(t, err)
	legacyJWT, err := licensetestsupport.GenerateLicenseForTesting("race@example.com", pkglicensing.TierPro, 365*24*time.Hour)
	require.NoError(t, err)
	persistence, err := pkglicensing.NewPersistence(cp.GetConfigDir())
	require.NoError(t, err)
	require.NoError(t, persistence.Save(legacyJWT))

	h := NewLicenseHandlers(mtp, false)
	h.legacyExchangeRetrySchedule = []time.Duration{time.Millisecond}
	t.Cleanup(h.StopAllBackgroundLoops)
	return h, persistence, config.NewFileBillingStore(baseDir)
}

func requireActiveInstallation(t *testing.T, svc *licenseService, persistence *pkglicensing.Persistence, want string) {
	t.Helper()
	active := svc.GetActivationState()
	require.NotNil(t, active)
	require.Equal(t, want, active.InstallationID, "license in use")
	saved, err := persistence.LoadActivationState()
	require.NoError(t, err)
	require.NotNil(t, saved)
	require.Equal(t, want, saved.InstallationID, "saved license")
}

// A v5 migration that is waiting for the license server must not undo a key
// that was entered meanwhile, whatever the answer is.
func TestLegacyMigrationAnswerKeepsANewerKey(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
	}{
		{"exchanged", 0},
		{"unavailable", http.StatusServiceUnavailable},
		{"rejected", http.StatusUnauthorized},
	} {
		t.Run(test.name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			h, persistence, billing := newLegacyExchangeRaceHandlers(t, func(attempt int32, answer func(string), refuse func(int)) {
				if attempt == 1 {
					refuse(http.StatusServiceUnavailable)
					return
				}
				close(entered)
				<-release
				if test.status != 0 {
					refuse(test.status)
					return
				}
				answer("inst_v5")
			})
			ctx := context.WithValue(context.Background(), OrgIDContextKey, "default")
			svc := h.Service(ctx)
			value, ok := h.legacyExchangeRetries.Load("default")
			require.True(t, ok, "failed exchange was not scheduled again")
			<-entered

			_, err := h.activateLicenseKey(ctx, newerKeyForTest)
			close(release)
			require.NoError(t, err)
			<-value.(*legacyExchangeRetry).done

			requireActiveInstallation(t, svc, persistence, "inst_newer")
			state, err := billing.GetBillingState("default")
			require.NoError(t, err)
			if state != nil {
				require.Nil(t, state.CommercialMigration, "a migration notice is shown beside an active license")
			}
		})
	}
}

// Every page opened right after an upgrade asks for the license. Only one of
// those requests may exchange the v5 license: a second exchange could be
// answered after a newer key was entered and replace it on disk.
func TestFirstRequestsExchangeTheLegacyLicenseOnce(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var exchanges atomic.Int32
	h, persistence, _ := newLegacyExchangeRaceHandlers(t, func(attempt int32, answer func(string), _ func(int)) {
		exchanges.Store(attempt)
		if attempt == 1 {
			close(entered)
			<-release
		}
		answer("inst_v5")
	})
	ctx := context.WithValue(context.Background(), OrgIDContextKey, "default")

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.Service(ctx)
	}()
	<-entered
	second := make(chan struct{})
	go func() {
		defer close(second)
		h.Service(ctx)
	}()
	select {
	case <-second:
		// It did not wait for the first one, so a key can be entered already.
		_, err := h.activateLicenseKey(ctx, newerKeyForTest)
		close(release)
		require.NoError(t, err)
	case <-time.After(200 * time.Millisecond):
		close(release)
		<-second
		_, err := h.activateLicenseKey(ctx, newerKeyForTest)
		require.NoError(t, err)
	}
	wg.Wait()

	requireActiveInstallation(t, h.Service(ctx), persistence, "inst_newer")
	require.EqualValues(t, 1, exchanges.Load(), "v5 license exchanges")
}
