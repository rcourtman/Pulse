package licensing

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// defaultRefreshInterval is the default interval between grant refreshes.
	defaultRefreshInterval = 6 * time.Hour

	// defaultRefreshJitter is the default jitter applied to the refresh interval.
	defaultRefreshJitter = 0.2

	// minRefreshBackoff is the minimum backoff after a failed refresh.
	minRefreshBackoff = 30 * time.Second

	// maxRefreshBackoff is the maximum backoff after consecutive failed refreshes.
	maxRefreshBackoff = 30 * time.Minute

	// maxOverdueRefreshDelay bounds the wait before renewing a grant that was
	// already due for refresh when the loop started.
	maxOverdueRefreshDelay = 5 * time.Second
)

// grantRefreshLoop holds the state for the background grant refresh goroutine.
type grantRefreshLoop struct {
	mu              sync.Mutex
	cancel          context.CancelFunc
	done            chan struct{} // closed when the latest goroutine exits
	running         bool
	refreshInterval time.Duration
	jitterPercent   float64
}

// StartGrantRefresh starts the background grant refresh loop.
// It is safe to call multiple times — only the first call starts the loop.
// The loop runs until StopGrantRefresh is called or the service is cleared.
func (s *Service) StartGrantRefresh(ctx context.Context) {
	s.mu.Lock()
	if s.grantRefresh == nil {
		s.grantRefresh = &grantRefreshLoop{
			refreshInterval: defaultRefreshInterval,
			jitterPercent:   defaultRefreshJitter,
		}
	}
	loop := s.grantRefresh
	s.mu.Unlock()

	loop.mu.Lock()
	defer loop.mu.Unlock()

	if loop.running {
		return
	}

	refreshCtx, cancel := context.WithCancel(ctx)
	loop.cancel = cancel
	loop.running = true
	done := make(chan struct{})
	loop.done = done

	go func() {
		defer func() {
			loop.mu.Lock()
			// A new loop may have been started while this one was stopping.
			if loop.done == done {
				loop.running = false
			}
			loop.mu.Unlock()
			close(done)
		}()
		s.runGrantRefreshLoop(refreshCtx)
	}()

	log.Info().Msg("Grant refresh loop started")
}

// StopGrantRefresh stops the background grant refresh loop and waits for it to exit.
func (s *Service) StopGrantRefresh() {
	s.mu.RLock()
	loop := s.grantRefresh
	s.mu.RUnlock()

	if loop == nil {
		return
	}

	// Wait for this loop only. Waiting for every loop would hang here for hours
	// when another one is started before this one has exited.
	loop.mu.Lock()
	done := loop.done
	if loop.running {
		loop.cancel()
		loop.running = false
	}
	loop.mu.Unlock()
	if done == nil {
		return
	}

	<-done
	log.Info().Msg("Grant refresh loop stopped")
}

// SetRefreshHints updates the refresh interval and jitter from server-provided hints.
func (s *Service) SetRefreshHints(hints RefreshHints) {
	s.mu.Lock()
	if s.grantRefresh == nil {
		s.grantRefresh = &grantRefreshLoop{
			refreshInterval: defaultRefreshInterval,
			jitterPercent:   defaultRefreshJitter,
		}
	}
	loop := s.grantRefresh
	s.mu.Unlock()

	loop.mu.Lock()
	defer loop.mu.Unlock()

	if hints.IntervalSeconds > 0 {
		interval := time.Duration(hints.IntervalSeconds) * time.Second
		// Clamp to [1m, 24h] to prevent tight loops or excessively long intervals.
		if interval < time.Minute {
			interval = time.Minute
		} else if interval > 24*time.Hour {
			interval = 24 * time.Hour
		}
		loop.refreshInterval = interval
	}
	// Accept jitter=0 to disable jitter, but only when the hint is from a real
	// server response (IntervalSeconds > 0 guards against zero-value structs).
	if hints.JitterPercent > 0 || (hints.JitterPercent == 0 && hints.IntervalSeconds > 0) {
		jitter := hints.JitterPercent
		// The server sends jitter as a whole number (e.g. 20 for 20%).
		// Convert to fraction if >= 1 (no valid use case for >=100% jitter).
		if jitter >= 1 {
			jitter = jitter / 100
		}
		if jitter <= 0.5 {
			loop.jitterPercent = jitter
		}
	}
}

// runGrantRefreshLoop is the main refresh goroutine.
func (s *Service) runGrantRefreshLoop(ctx context.Context) {
	consecutiveFailures := 0
	interval := s.firstRefreshDelay(time.Now())

	for ; ; interval = s.nextRefreshInterval(consecutiveFailures) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}

		asked := s.GetActivationState()
		if err := s.refreshGrantOnce(ctx); err != nil {
			if isRevokedActivationError(err) {
				// The server explicitly says this installation or licence is
				// revoked. Clear activation state and revert to free tier.
				log.Warn().Msg("Grant refresh rejected as revoked, clearing activation")
				if s.clearActivationState(asked) {
					return
				}
				// The rejected installation was replaced meanwhile; keep
				// refreshing the new one.
				consecutiveFailures = 0
				continue
			}
			if isSuspendedActivationError(err) {
				consecutiveFailures = 0
				log.Warn().Msg("Grant refresh reports suspended paid access, preserving activation for recovery")
				s.suspendPaidEntitlements(asked)
				continue
			}

			consecutiveFailures++

			var apiErr *LicenseServerError
			if errors.As(err, &apiErr) && apiErr.StatusCode == 401 {
				// A 401 without an explicit revocation code also covers
				// token-not-found, token-expired, and transient server-side
				// auth issues. Keep the licence: the grant's own expiry plus
				// the grace window governs degradation, and recovery happens
				// via a later successful refresh or startup re-exchange.
				log.Warn().
					Str("code", apiErr.Code).
					Msg("Grant refresh got 401 without revocation code, keeping licence and retrying")
			}

			log.Warn().
				Err(err).
				Int("consecutive_failures", consecutiveFailures).
				Dur("next_retry", s.nextRefreshInterval(consecutiveFailures)).
				Msg("Grant refresh failed")
		} else {
			consecutiveFailures = 0
		}
	}
}

// refreshGrantOnce performs a single grant refresh attempt.
func (s *Service) refreshGrantOnce(ctx context.Context) error {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	s.mu.RLock()
	client := s.serverClient
	state := cloneActivationState(s.activationState)
	persistence := s.persistence
	clientVersion := s.clientVersion
	runtimeIdentity := NormalizeRuntimeIdentity(s.runtimeIdentity)
	s.mu.RUnlock()

	if client == nil {
		return fmt.Errorf("license server client not configured")
	}
	if state == nil {
		return fmt.Errorf("no activation state")
	}

	req := RefreshGrantRequest{
		InstallationID:      state.InstallationID,
		InstanceFingerprint: state.InstanceFingerprint,
		CurrentGrantJTI:     state.GrantJTI,
		ClientVersion:       clientVersion,
		Runtime:             CloneRuntimeIdentity(runtimeIdentity),
	}

	resp, err := client.RefreshGrant(ctx, state.InstallationID, state.InstallationToken, req)
	if err != nil {
		return fmt.Errorf("refresh grant: %w", err)
	}

	// Parse and verify the new grant JWT.
	gc, err := verifyAndParseGrantJWT(resp.Grant.JWT)
	if err != nil {
		return fmt.Errorf("parse refreshed grant: %w", err)
	}

	// Update the license from the new grant.
	continuity := ActivationContinuity{}
	if state != nil {
		continuity = normalizeActivationContinuity(state.Continuity)
	}
	lic := grantClaimsToLicenseWithContinuity(gc, resp.Grant.JWT, continuity)

	s.mu.Lock()

	// If activation state was cleared concurrently (e.g. by a revocation event),
	// do not re-install a license. This prevents a race where a bump_license_version
	// refresh overwrites a revocation clear. Likewise, a grant for the previous
	// installation must not replace the one from a key activated meanwhile.
	if !sameInstallation(s.activationState, state) {
		s.mu.Unlock()
		return nil
	}

	s.license = cloneLicense(lic)
	source := NewTokenSource(&s.license.Claims)
	s.evaluator = NewEvaluator(source)

	// Update persisted activation state.
	if s.activationState != nil {
		s.activationState.GrantJWT = resp.Grant.JWT
		s.activationState.GrantJTI = resp.Grant.JTI
		s.activationState.GrantExpiresAt = resp.Grant.ParseExpiresAt()
		s.activationState.LicenseVersion = gc.LicenseVersion
		s.activationState.PaidAccessSuspended = false
		s.activationState.LastRefreshedAt = time.Now().Unix()
		s.activationState.Continuity = continuity
	}

	cb := s.onLicenseChange
	snapshot := cloneLicense(s.license)
	activationCB := s.onActivationStateChange
	stateCopy := cloneActivationState(s.activationState)
	s.mu.Unlock()

	// Apply updated refresh hints from the server (policy may change between refreshes).
	s.SetRefreshHints(resp.RefreshPolicy)

	// Persist the updated activation state.
	if persistence != nil && stateCopy != nil {
		if err := persistence.SaveActivationState(stateCopy); err != nil {
			log.Warn().Err(err).Msg("Failed to persist activation state after grant refresh")
		}
	}

	if cb != nil {
		cb(snapshot)
	}
	if activationCB != nil {
		activationCB(stateCopy)
	}

	log.Info().
		Str("grant_jti", resp.Grant.JTI).
		Str("expires_at", resp.Grant.ExpiresAt).
		Msg("Grant refreshed successfully")

	return nil
}

// isRevokedActivationError reports whether err is a license-server response that
// explicitly indicates the installation or licence has been revoked. Only
// these codes justify wiping local activation state; any other 401 (token
// not found, token expired, malformed body) keeps the licence and relies on
// grant-expiry grace instead.
func isRevokedActivationError(err error) bool {
	var apiErr *LicenseServerError
	if !errors.As(err, &apiErr) || (apiErr.StatusCode != 401 && apiErr.StatusCode != 403) {
		return false
	}
	switch strings.ToUpper(strings.TrimSpace(apiErr.Code)) {
	case "TOKEN_REVOKED", "INSTALLATION_REVOKED", "LICENSE_REVOKED":
		return true
	}
	return false
}

// isSuspendedActivationError reports an authoritative non-grantable state
// that must remove paid capabilities without deleting the installation token.
// Keeping the scoped credential allows automatic recovery after billing or
// cancellation recovery returns the license to a grantable state.
func isSuspendedActivationError(err error) bool {
	var apiErr *LicenseServerError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusForbidden &&
		strings.EqualFold(strings.TrimSpace(apiErr.Code), "LICENSE_SUSPENDED")
}

// sameInstallation reports whether two activation states hold the same
// installation credential. A server answer applies only to the installation
// that asked, and another key can be activated while the request is in flight.
func sameInstallation(current, asked *ActivationState) bool {
	return current != nil && asked != nil &&
		current.InstallationID == asked.InstallationID &&
		current.InstallationToken == asked.InstallationToken
}

// suspendPaidEntitlements immediately returns the runtime to Community while
// preserving activation state and its installation-scoped recovery authority.
// It does nothing when the suspended installation is no longer the active one.
func (s *Service) suspendPaidEntitlements(suspended *ActivationState) {
	s.mu.Lock()
	if !sameInstallation(s.activationState, suspended) {
		s.mu.Unlock()
		return
	}
	changed := s.license != nil || s.evaluator != nil || !s.activationState.PaidAccessSuspended
	s.activationState.PaidAccessSuspended = true
	s.license = nil
	s.evaluator = nil
	cb := s.onLicenseChange
	activationCB := s.onActivationStateChange
	stateCopy := cloneActivationState(s.activationState)
	persistence := s.persistence
	s.mu.Unlock()
	if !changed {
		return
	}
	if persistence != nil {
		if err := persistence.SaveActivationState(stateCopy); err != nil {
			log.Warn().Err(err).Msg("Failed to persist suspended paid-access state")
		}
	}
	if cb != nil {
		cb(nil)
	}
	if activationCB != nil {
		activationCB(stateCopy)
	}
}

// clearActivationState clears the activation state and reverts to free tier.
// Called when the license server indicates the installation is revoked. It
// reports false, and changes nothing, when another installation has replaced
// the revoked one.
func (s *Service) clearActivationState(revoked *ActivationState) bool {
	s.mu.Lock()
	if s.activationState != nil && !sameInstallation(s.activationState, revoked) {
		s.mu.Unlock()
		return false
	}
	// Cancel in the same step, so that the loops of a later activation are
	// not cancelled as well.
	s.cancelActivationLoopsLocked()
	persistence := s.persistence
	s.activationState = nil
	s.license = nil
	s.evaluator = nil
	cb := s.onLicenseChange
	activationCB := s.onActivationStateChange
	s.mu.Unlock()

	if persistence != nil {
		if err := persistence.ClearActivationState(); err != nil {
			log.Warn().Err(err).Msg("Failed to clear activation state file after revocation")
		}
	}

	if cb != nil {
		cb(nil)
	}
	if activationCB != nil {
		activationCB(nil)
	}
	return true
}

// cancelActivationLoopsLocked requests shutdown without waiting. It is safe to call
// from either background loop and avoids cross-loop wait deadlocks during an
// authoritative revocation clear. The caller holds s.mu.
func (s *Service) cancelActivationLoopsLocked() {
	refreshLoop := s.grantRefresh
	statusLoop := s.installationStatus
	if refreshLoop != nil {
		refreshLoop.mu.Lock()
		if refreshLoop.running && refreshLoop.cancel != nil {
			refreshLoop.cancel()
			refreshLoop.running = false
		}
		refreshLoop.mu.Unlock()
	}
	if statusLoop != nil {
		statusLoop.mu.Lock()
		if statusLoop.running && statusLoop.cancel != nil {
			statusLoop.cancel()
			statusLoop.running = false
			statusLoop.nextCheckAt = time.Time{}
		}
		statusLoop.mu.Unlock()
	}
}

// firstRefreshDelay returns how long a starting loop waits before its first
// refresh. The interval counts from the last successful refresh, not from
// process start, so an installation that never runs for a whole interval at a
// time still renews its grant.
func (s *Service) firstRefreshDelay(now time.Time) time.Duration {
	interval := s.nextRefreshInterval(0)

	s.mu.RLock()
	var lastRefreshedAt int64
	if s.activationState != nil {
		lastRefreshedAt = s.activationState.LastRefreshedAt
	}
	s.mu.RUnlock()

	if lastRefreshedAt <= 0 {
		return interval
	}
	elapsed := now.Sub(time.Unix(lastRefreshedAt, 0))
	if elapsed < 0 {
		// The clock moved back since the last refresh.
		return interval
	}
	if elapsed < interval {
		return interval - elapsed
	}
	// Overdue. Spread the request a little so that many installations coming
	// back together do not all call at once.
	return min(interval, time.Duration(rand.Float64()*float64(maxOverdueRefreshDelay)))
}

// nextRefreshInterval calculates the next refresh delay with jitter and backoff.
func (s *Service) nextRefreshInterval(consecutiveFailures int) time.Duration {
	s.mu.RLock()
	loop := s.grantRefresh
	s.mu.RUnlock()

	if loop == nil {
		return defaultRefreshInterval
	}

	loop.mu.Lock()
	interval := loop.refreshInterval
	jitter := loop.jitterPercent
	loop.mu.Unlock()

	if consecutiveFailures > 0 {
		// Exponential backoff: 30s, 60s, 120s, ..., capped at 30m.
		backoff := minRefreshBackoff * (1 << min(consecutiveFailures-1, 10))
		if backoff > maxRefreshBackoff {
			backoff = maxRefreshBackoff
		}
		return backoff
	}

	// Apply jitter: interval ± jitter%.
	jitterRange := float64(interval) * jitter
	offset := (rand.Float64()*2 - 1) * jitterRange
	return interval + time.Duration(offset)
}

// verifyAndParseGrantJWT verifies the Ed25519 signature on a grant JWT and
// extracts the GrantClaims. Follows the same verification pattern as
// ValidateLicense() in service.go.
func verifyAndParseGrantJWT(token string) (*GrantClaims, error) {
	parts := splitJWT(token)
	if len(parts) != 3 {
		return nil, fmt.Errorf("invalid grant JWT: expected 3 parts, got %d", len(parts))
	}

	// Decode signature.
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("decode grant signature: %w", err)
	}

	// Verify signature (same pattern as ValidateLicense).
	devMode := isLicenseValidationDevMode()
	signedData := []byte(parts[0] + "." + parts[1])
	key := currentPublicKey()

	if len(key) > 0 {
		if !ed25519.Verify(key, signedData, signature) {
			return nil, ErrSignatureInvalid
		}
	} else if !devMode {
		return nil, fmt.Errorf("%w: grant signature verification required", ErrNoPublicKey)
	}
	// If devMode and no public key, skip signature verification (for testing only).

	// Decode and parse payload.
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("decode grant payload: %w", err)
	}

	var gc GrantClaims
	if err := json.Unmarshal(payload, &gc); err != nil {
		return nil, fmt.Errorf("unmarshal grant claims: %w", err)
	}

	if gc.LicenseID == "" {
		return nil, fmt.Errorf("grant missing license ID")
	}
	if gc.Tier == "" {
		return nil, fmt.Errorf("grant missing tier")
	}

	return &gc, nil
}

// splitJWT splits a JWT string into its three parts.
func splitJWT(token string) []string {
	var parts []string
	start := 0
	for i := 0; i < len(token); i++ {
		if token[i] == '.' {
			parts = append(parts, token[start:i])
			start = i + 1
		}
	}
	parts = append(parts, token[start:])
	return parts
}
