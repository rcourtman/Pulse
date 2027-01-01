package api

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

// revokeTenantCredentials withdraws every instance API token from an
// organization ID and ends its agent command sessions. It runs when the
// organization is deleted and again before the ID is claimed by a new one.
// Org-bound tokens (agent install tokens included) live in the instance
// inventory, not in the organization's directory, and are matched to an
// organization by ID alone. An ID is free to be claimed again once its
// organization is gone, so a credential that outlived the deletion would be
// valid in whichever organization takes the ID next. A save failure leaves the
// inventory untouched and is returned so the caller can abort the change.
func (r *Router) revokeTenantCredentials(orgID string) error {
	orgID = strings.TrimSpace(orgID)
	if r == nil || r.config == nil || orgID == "" || orgID == "default" {
		return nil
	}

	config.Mu.Lock()
	revoked := 0
	var persistErr error
	_ = r.persistence.WithAPITokenWriteLock(func() error {
		if r.persistence != nil {
			if err := r.persistence.SyncPendingRootImportTokensAlreadyLocked(r.config); err != nil {
				persistErr = fmt.Errorf("refresh imported API tokens: %w", err)
				return nil
			}
		}
		previousTokens := append([]config.APITokenRecord(nil), r.config.APITokens...)
		keptTokens := make([]config.APITokenRecord, 0, len(previousTokens))
		removedHashes := make([]string, 0)
		for _, record := range previousTokens {
			bound := record.GetBoundOrgs()
			remaining := slices.DeleteFunc(slices.Clone(bound), func(boundOrgID string) bool {
				return strings.TrimSpace(boundOrgID) == orgID
			})
			if len(remaining) == len(bound) {
				keptTokens = append(keptTokens, record)
				continue
			}
			revoked++
			narrowed := record.Clone()
			narrowed.OrgIDs = remaining
			if strings.TrimSpace(narrowed.OrgID) == orgID {
				narrowed.OrgID = ""
			}
			if len(remaining) == 0 || tokenActsForInstance(&narrowed) {
				if h := strings.TrimSpace(record.Hash); h != "" {
					removedHashes = append(removedHashes, h)
				}
				continue
			}
			keptTokens = append(keptTokens, narrowed)
		}
		if revoked > 0 {
			// Refuse publication if any surviving record shares a removed record's
			// hash: dropping the removed record would expose the previously shadowed
			// survivor to the deleted tenant's bearer.
			for _, removedHash := range removedHashes {
				for i := range keptTokens {
					if constantTimeStringEqual(strings.TrimSpace(keptTokens[i].Hash), removedHash) {
						persistErr = fmt.Errorf("ambiguous API token hash across surviving records during tenant %q credential revocation", orgID)
						return nil
					}
				}
			}
			r.config.APITokens = keptTokens
			r.config.SortAPITokens()
			if r.persistence != nil {
				if err := r.persistence.SaveAPITokensAlreadyLocked(r.config.APITokens); err != nil {
					if !config.IsDurablePublishSyncError(err) {
						r.config.APITokens = previousTokens
						r.config.SortAPITokens()
					}
					persistErr = fmt.Errorf("persist API token revocation: %w", err)
					return nil
				}
			}
		}
		return nil
	})
	config.Mu.Unlock()
	if persistErr != nil {
		return persistErr
	}

	if revoked > 0 {
		log.Info().
			Str("org_id", orgID).
			Int("tokens", revoked).
			Msg("Revoked API tokens bound to organization ID")
	}

	if r.agentExecServer != nil {
		// Listing revalidates each of the organization's command sessions and
		// closes those whose token is gone.
		r.agentExecServer.GetConnectedAgentsForOrganization(orgID)
	}
	return nil
}

// writePasswordChangeLockedOut refuses a password change from an address that
// has used up its failed attempts at the current password.
func writePasswordChangeLockedOut(w http.ResponseWriter, clientIP string, lockedUntil time.Time) {
	remainingMinutes := int(time.Until(lockedUntil).Minutes())
	if remainingMinutes < 1 {
		remainingMinutes = 1
	}
	log.Warn().
		Str("ip", clientIP).
		Time("locked_until", lockedUntil).
		Msg("Password change blocked - IP locked out")
	writeErrorResponse(w, http.StatusForbidden, "locked_out",
		fmt.Sprintf("Too many failed attempts. Try again in %d minutes.", remainingMinutes), nil)
}

// handleChangePassword handles password change requests
func (r *Router) handleChangePassword(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		writeErrorResponse(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"Only POST method is allowed", nil)
		return
	}

	// SECURITY: Require authentication before allowing password change attempts
	// This prevents brute-force attacks on the current password
	if !CheckAuth(r.config, w, req) {
		log.Warn().
			Str("ip", req.RemoteAddr).
			Str("path", loggablePath(req.URL.Path)).
			Msg("Unauthenticated password change attempt blocked")
		// CheckAuth already wrote the error response
		return
	}

	// Apply rate limiting to password change attempts to prevent brute-force
	clientIP := GetClientIP(req)
	if !authLimiter.allowResponse(w, clientIP) {
		log.Warn().
			Str("ip", clientIP).
			Msg("Rate limit exceeded for password change")
		writeErrorResponse(w, http.StatusTooManyRequests, "rate_limited",
			"Too many password change attempts. Please try again later.", nil)
		return
	}

	// Check lockout status for the client IP and for the account whose password
	// the request tests, as sign-in does. Failures counted per address alone
	// let a caller spread guesses over addresses past the account lockout.
	config.Mu.RLock()
	cfgSnap := r.config.DeepCopy()
	config.Mu.RUnlock()
	initialAuthUser := ""
	proxyAuthSecret := ""
	configPathSnap := ""
	dataPathSnap := ""
	if cfgSnap != nil {
		initialAuthUser = cfgSnap.AuthUser
		proxyAuthSecret = cfgSnap.ProxyAuthSecret
		configPathSnap = cfgSnap.ConfigPath
		dataPathSnap = cfgSnap.DataPath
	}
	_, userLockedUntil, userLocked := GetLockoutInfo(initialAuthUser)
	_, ipLockedUntil, ipLocked := GetLockoutInfo(clientIP)
	if userLocked || ipLocked {
		lockedUntil := userLockedUntil
		if ipLocked && ipLockedUntil.After(lockedUntil) {
			lockedUntil = ipLockedUntil
		}
		writePasswordChangeLockedOut(w, clientIP, lockedUntil)
		return
	}

	// Check if using proxy auth and if so, verify admin status
	if proxyAuthSecret != "" {
		if valid, username, isAdmin := CheckProxyAuth(cfgSnap, req); valid {
			if !isAdmin {
				// User is authenticated but not an admin
				log.Warn().
					Str("ip", req.RemoteAddr).
					Str("path", loggablePath(req.URL.Path)).
					Str("method", req.Method).
					Str("username", username).
					Msg("Non-admin user attempted to change password")

				// Return forbidden error
				writeErrorResponse(w, http.StatusForbidden, "forbidden",
					"Admin privileges required", nil)
				return
			}
		}
	}

	// Hold session and API token callers to the same rule the proxy branch
	// above applies. Knowing the current password is the real gate on the
	// change itself, so this is not an escalation, but without it any
	// authenticated non-admin session, or any API token whatever its scopes,
	// could probe the admin password one guess at a time and read the answer
	// from the 401. ensureSettingsWriteScope asks an admin session of session
	// callers and settings:write of tokens, and is a no-op when the request
	// carries neither, so the Basic Auth flow is unaffected.
	if !ensureSettingsWriteScope(r.config, w, req) {
		log.Warn().
			Str("ip", req.RemoteAddr).
			Str("path", loggablePath(req.URL.Path)).
			Msg("Caller without instance settings authority attempted to change password")
		return
	}

	// Parse request
	var changeReq struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}

	if err := decodeSecurityRequestBody(w, req, &changeReq); err != nil {
		writeErrorResponse(w, securityRequestErrorStatus(err), "invalid_request",
			"Invalid request body", nil)
		return
	}

	// Validate new password complexity
	if err := auth.ValidatePasswordComplexity(changeReq.NewPassword); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_password",
			err.Error(), nil)
		return
	}

	// Verify current password matches
	// When behind a proxy with Basic Auth, the proxy may overwrite the Authorization header
	// So we verify the current password from the JSON body instead

	// First, validate that currentPassword was provided
	if changeReq.CurrentPassword == "" {
		writeErrorResponse(w, http.StatusUnauthorized, "unauthorized",
			"Current password required", nil)
		return
	}

	// Check if we should use Basic Auth header or JSON body for verification
	// If there's an Authorization header AND it's not from a proxy, use it
	authHeader := req.Header.Get("Authorization")
	useAuthHeader := false
	username := initialAuthUser // Default to configured username

	if authHeader != "" {
		const basicPrefix = "Basic "
		if strings.HasPrefix(authHeader, basicPrefix) {
			decoded, err := base64.StdEncoding.DecodeString(authHeader[len(basicPrefix):])
			if err == nil {
				parts := strings.SplitN(string(decoded), ":", 2)
				if len(parts) == 2 {
					config.Mu.RLock()
					curAuthUser := r.config.AuthUser
					curAuthPass := r.config.AuthPass
					config.Mu.RUnlock()
					// Check if this looks like Pulse credentials (matching username)
					if constantTimeStringEqual(parts[0], curAuthUser) {
						// This is likely from Pulse's own auth, not a proxy
						username = parts[0]
						useAuthHeader = true
						// Verify the password from the header matches
						if !auth.CheckPasswordHash(parts[1], curAuthPass) {
							log.Warn().
								Str("ip", req.RemoteAddr).
								Str("username", username).
								Msg("Failed password change attempt - incorrect current password in auth header")
							if lockedUntil, locked := RecordLoginAttempt(false, curAuthUser, clientIP); locked {
								writePasswordChangeLockedOut(w, clientIP, lockedUntil)
								return
							}
							writeErrorResponse(w, http.StatusUnauthorized, "unauthorized",
								"Current password is incorrect", nil)
							return
						}
					}
					// If username doesn't match, this is likely proxy auth - ignore it
				}
			}
		}
	}

	config.Mu.RLock()
	verifiedAuthUser := r.config.AuthUser
	verifiedAuthPass := r.config.AuthPass
	config.Mu.RUnlock()

	// If we didn't use the auth header, or need to double-check, verify from JSON body
	if !useAuthHeader || changeReq.CurrentPassword != "" {
		// Verify current password from JSON body
		if !auth.CheckPasswordHash(changeReq.CurrentPassword, verifiedAuthPass) {
			log.Warn().
				Str("ip", req.RemoteAddr).
				Str("username", username).
				Msg("Failed password change attempt - incorrect current password")
			if lockedUntil, locked := RecordLoginAttempt(false, verifiedAuthUser, clientIP); locked {
				writePasswordChangeLockedOut(w, clientIP, lockedUntil)
				return
			}
			writeErrorResponse(w, http.StatusUnauthorized, "unauthorized",
				"Current password is incorrect", nil)
			return
		}
	}

	// The lockout check above ran before the current password was hashed, so
	// guesses sent together all passed it. One that was still being verified
	// when the account or address reached its limit is refused even though it
	// is right, as RecordLoginAttempt refuses the wrong ones.
	if lockedUntil, locked := RecordLoginAttempt(true, verifiedAuthUser, clientIP); locked {
		writePasswordChangeLockedOut(w, clientIP, lockedUntil)
		return
	}

	// Hash the new password before storing
	hashedPassword, err := auth.HashPassword(changeReq.NewPassword)
	if err != nil {
		log.Error().Err(err).Msg("Failed to hash new password")
		writeErrorResponse(w, http.StatusInternalServerError, "hash_error",
			"Failed to process new password", nil)
		return
	}

	// Check if we're running in Docker
	isDocker := os.Getenv("PULSE_DOCKER") == "true"

	buildRotatedAuthEnvContent := func(existingContent []byte, exists bool, currentAuthUser string) ([]byte, error) {
		if !exists {
			return []byte(fmt.Sprintf(`# Auto-generated by Pulse password change
# Generated on %s
PULSE_AUTH_USER='%s'
PULSE_AUTH_PASS='%s'
`, time.Now().Format(time.RFC3339), currentAuthUser, hashedPassword)), nil
		}
		var b strings.Builder
		foundPass := false
		scanner := bufio.NewScanner(strings.NewReader(string(existingContent)))
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" || strings.HasPrefix(line, "#") {
				b.WriteString(line)
				b.WriteByte('\n')
				continue
			}
			if strings.HasPrefix(line, "PULSE_AUTH_PASS=") {
				fmt.Fprintf(&b, "PULSE_AUTH_PASS='%s'\n", hashedPassword)
				foundPass = true
			} else {
				b.WriteString(line)
				b.WriteByte('\n')
			}
		}
		if scanErr := scanner.Err(); scanErr != nil {
			return nil, fmt.Errorf("parse existing .env file: %w", scanErr)
		}
		if !foundPass {
			fmt.Fprintf(&b, "PULSE_AUTH_PASS='%s'\n", hashedPassword)
		}
		return []byte(b.String()), nil
	}

	if isDocker {
		// For Docker, update the .env file in the data directory.
		// Lock all candidate auth env paths (preferred + fallback) in sorted order
		// and hold through live config.Mu publication so concurrent password
		// changes, imports, resets, and watcher reloads serialize in one order
		// (authEnvMu -> config.Mu) and never reverse disk vs memory state.
		unlockEnv := config.LockAuthEnvFiles(resolveAuthEnvWritePaths(configPathSnap, dataPathSnap)...)

		config.Mu.RLock()
		currentAuthUser := r.config.AuthUser
		currentAuthPass := r.config.AuthPass
		config.Mu.RUnlock()
		if currentAuthPass != verifiedAuthPass {
			unlockEnv()
			writeErrorResponse(w, http.StatusUnauthorized, "unauthorized",
				"Current password is incorrect", nil)
			return
		}

		// Read, merge, and publish the exact selected .env file while holding authEnvMu.
		envPath, err := updateAuthEnvFile(configPathSnap, dataPathSnap, func(existing []byte, exists bool) ([]byte, error) {
			return buildRotatedAuthEnvContent(existing, exists, currentAuthUser)
		})
		if err != nil {
			unlockEnv()
			log.Error().Err(err).Msg("Failed to update .env file")
			writeErrorResponse(w, http.StatusInternalServerError, "config_error",
				"Failed to save new password", nil)
			return
		}
		_ = envPath

		config.Mu.Lock()
		r.config.AuthPass = hashedPassword
		// Keep process env aligned with the rotated .env file so subsequent
		// config.LoadWithoutLoggingInit() reloads (which use non-overwriting
		// godotenv.Load) never reinstate the pre-rotation startup password hash.
		_ = os.Setenv("PULSE_AUTH_PASS", hashedPassword)
		config.AdvanceAuthEnvRevision()
		config.Mu.Unlock()
		unlockEnv()

		log.Info().Msg("Password changed successfully in Docker environment")

		// Invalidate all sessions for the username captured in the successful transaction.
		InvalidateUserSessions(currentAuthUser)
		InvalidateRecoverySessions()

		// Audit log
		LogAuditEventForTenant(GetOrgID(req.Context()), "password_change", currentAuthUser, GetClientIP(req), req.URL.Path, true, "Password changed (Docker)")

		// Return success with Docker-specific message
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"message": "Password changed successfully. Please restart your Docker container to apply changes.",
		})

	} else {
		// For non-Docker (systemd/manual), save to .env file.
		unlockEnv := config.LockAuthEnvFiles(resolveAuthEnvWritePaths(configPathSnap, dataPathSnap)...)

		config.Mu.RLock()
		currentAuthUser := r.config.AuthUser
		currentAuthPass := r.config.AuthPass
		config.Mu.RUnlock()
		if currentAuthPass != verifiedAuthPass {
			unlockEnv()
			writeErrorResponse(w, http.StatusUnauthorized, "unauthorized",
				"Current password is incorrect", nil)
			return
		}

		// Read, merge, and publish the exact selected .env file while holding authEnvMu.
		_, err := updateAuthEnvFile(configPathSnap, dataPathSnap, func(existing []byte, exists bool) ([]byte, error) {
			return buildRotatedAuthEnvContent(existing, exists, currentAuthUser)
		})
		if err != nil {
			unlockEnv()
			log.Error().Err(err).Msg("Failed to write .env file")
			writeErrorResponse(w, http.StatusInternalServerError, "config_error",
				"Failed to save new password. You may need to update the password manually.", nil)
			return
		}

		config.Mu.Lock()
		r.config.AuthPass = hashedPassword
		// Keep process env aligned with the rotated .env file so subsequent
		// config.LoadWithoutLoggingInit() reloads never reinstate the old hash.
		_ = os.Setenv("PULSE_AUTH_PASS", hashedPassword)
		config.AdvanceAuthEnvRevision()
		config.Mu.Unlock()
		unlockEnv()

		// The user name stays: an older .env may not repeat it.
		retireGeneratedSystemdCredentials(currentAuthUser, hashedPassword, "PULSE_AUTH_PASS")

		log.Info().Msg("Password changed successfully")

		// Invalidate all sessions for the username captured in the successful transaction.
		InvalidateUserSessions(currentAuthUser)
		InvalidateRecoverySessions()

		// Audit log
		LogAuditEventForTenant(GetOrgID(req.Context()), "password_change", currentAuthUser, GetClientIP(req), req.URL.Path, true, "Password changed")

		// Detect service name for restart instructions
		serviceName := detectServiceName()

		// Return success with manual restart instructions
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":         true,
			"message":         fmt.Sprintf("Password changed. Restart the service to apply: sudo systemctl restart %s", serviceName),
			"requiresRestart": true,
			"serviceName":     serviceName,
		})
	}
}

// handleLogout handles logout requests
func (r *Router) handleLogout(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		writeErrorResponse(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"Only POST method is allowed", nil)
		return
	}

	r.clearSession(w, req)

	// Audit log logout (use admin as username since we have single user for now)
	LogAuditEventForTenant(GetOrgID(req.Context()), "logout", "admin", GetClientIP(req), req.URL.Path, true, "User logged out")

	log.Info().
		Str("user", "admin").
		Str("ip", GetClientIP(req)).
		Msg("User logged out")

	// Return success
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Successfully logged out",
	})
}

func (r *Router) establishSession(w http.ResponseWriter, req *http.Request, username string) error {
	// Invalidate any pre-existing session to prevent session fixation attacks.
	InvalidateOldSessionFromRequest(req)

	token := generateSessionToken()
	if token == "" {
		return fmt.Errorf("failed to generate session token")
	}

	userAgent := req.Header.Get("User-Agent")
	clientIP := GetClientIP(req)
	GetSessionStore().CreateSession(token, 24*time.Hour, userAgent, clientIP, username)

	if username != "" {
		TrackUserSession(username, token)
	}

	csrfToken := generateCSRFToken(token)
	cookiePolicy := getBrowserCookiePolicy(req)

	cookiePolicy.setHTTPOnly(w, &http.Cookie{
		Name:     sessionCookieName(cookiePolicy.secure),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		MaxAge:   86400,
	})

	cookiePolicy.setClientReadable(w, &http.Cookie{
		Name:   CookieNameCSRF,
		Value:  csrfToken,
		Path:   "/",
		MaxAge: csrfCookieMaxAge(24 * time.Hour),
	})

	return nil
}

func (r *Router) establishRecoverySession(w http.ResponseWriter, req *http.Request, username string) error {
	InvalidateOldSessionFromRequest(req)

	token := generateSessionToken()
	if token == "" {
		return fmt.Errorf("failed to generate recovery session token")
	}

	userAgent := req.Header.Get("User-Agent")
	clientIP := normalizeRecoveryBindingIP(GetClientIP(req))
	if clientIP == "" {
		return fmt.Errorf("recovery session requires a client IP")
	}

	GetSessionStore().CreateRecoverySession(token, 24*time.Hour, userAgent, clientIP, username)

	csrfToken := generateCSRFToken(token)
	cookiePolicy := getBrowserCookiePolicy(req)

	cookiePolicy.setHTTPOnly(w, &http.Cookie{
		Name:     sessionCookieName(cookiePolicy.secure),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		MaxAge:   86400,
	})

	cookiePolicy.setClientReadable(w, &http.Cookie{
		Name:   CookieNameCSRF,
		Value:  csrfToken,
		Path:   "/",
		MaxAge: csrfCookieMaxAge(24 * time.Hour),
	})

	return nil
}

// establishOIDCSession creates a session with OIDC token information for refresh token support.
func (r *Router) establishOIDCSession(w http.ResponseWriter, req *http.Request, username, displayUsername string, oidcTokens *OIDCTokenInfo) error {
	// Invalidate any pre-existing session to prevent session fixation attacks.
	InvalidateOldSessionFromRequest(req)

	token := generateSessionToken()
	if token == "" {
		return fmt.Errorf("failed to generate session token")
	}

	userAgent := req.Header.Get("User-Agent")
	clientIP := GetClientIP(req)

	// Create session with OIDC tokens (including principal and display label for restart survival)
	GetSessionStore().CreateOIDCSessionWithDisplayName(token, 24*time.Hour, userAgent, clientIP, username, displayUsername, oidcTokens)

	if username != "" {
		TrackUserSession(username, token)
	}

	csrfToken := generateCSRFToken(token)
	cookiePolicy := getBrowserCookiePolicy(req)

	cookiePolicy.setHTTPOnly(w, &http.Cookie{
		Name:     sessionCookieName(cookiePolicy.secure),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		MaxAge:   86400,
	})

	cookiePolicy.setClientReadable(w, &http.Cookie{
		Name:   CookieNameCSRF,
		Value:  csrfToken,
		Path:   "/",
		MaxAge: csrfCookieMaxAge(24 * time.Hour),
	})

	return nil
}

// handleLogin handles login requests and provides detailed feedback about lockouts
func (r *Router) handleLogin(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		writeErrorResponse(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"Only POST method is allowed", nil)
		return
	}

	// Parse request
	var loginReq struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		RememberMe bool   `json:"rememberMe"`
	}

	if err := decodeSecurityRequestBody(w, req, &loginReq); err != nil {
		writeErrorResponse(w, securityRequestErrorStatus(err), "invalid_request",
			"Invalid request body", nil)
		return
	}

	clientIP := GetClientIP(req)

	// Check if account is locked out before attempting login
	_, userLockedUntil, userLocked := GetLockoutInfo(loginReq.Username)
	_, ipLockedUntil, ipLocked := GetLockoutInfo(clientIP)

	if userLocked || ipLocked {
		lockedUntil := userLockedUntil
		if ipLocked && ipLockedUntil.After(lockedUntil) {
			lockedUntil = ipLockedUntil
		}
		writeLoginLockedOut(w, req, loginReq.Username, clientIP, lockedUntil)
		return
	}

	// Check rate limiting
	if !authLimiter.allowResponse(w, clientIP) {
		LogAuditEventForTenant(GetOrgID(req.Context()), "login", loginReq.Username, clientIP, req.URL.Path, false, "Rate limited")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "rate_limit",
			"message": "Too many requests. Please wait before trying again.",
		})
		return
	}

	// Verify credentials (or accept any credentials when admin bypass is enabled)
	config.Mu.RLock()
	cfgAuthUser := r.config.AuthUser
	cfgAuthPass := r.config.AuthPass
	config.Mu.RUnlock()
	credentialsValid := constantTimeStringEqual(loginReq.Username, cfgAuthUser) && auth.CheckPasswordHash(loginReq.Password, cfgAuthPass)
	effectiveUsername := loginReq.Username
	if adminBypassEnabled() {
		credentialsValid = true
		effectiveUsername = "admin"
	}
	// The lockout check above ran before the password was hashed, so attempts
	// sent together all passed it. Count this one in the same step that asks
	// whether the limit was reached meanwhile: if it was, the attempt is
	// refused whatever its result. A success clears the failed attempts.
	if lockedUntil, locked := RecordLoginAttempt(credentialsValid, loginReq.Username, clientIP); locked {
		writeLoginLockedOut(w, req, loginReq.Username, clientIP, lockedUntil)
		return
	}
	if credentialsValid {
		// Invalidate any pre-existing session to prevent session fixation attacks.
		InvalidateOldSessionFromRequest(req)

		// Create session
		token := generateSessionToken()
		if token == "" {
			writeErrorResponse(w, http.StatusInternalServerError, "session_error",
				"Failed to create session", nil)
			return
		}

		// Store session persistently with appropriate duration (including username for restart survival)
		userAgent := req.Header.Get("User-Agent")
		sessionDuration := 24 * time.Hour
		if loginReq.RememberMe {
			sessionDuration = 30 * 24 * time.Hour // 30 days
		}
		GetSessionStore().CreateSession(token, sessionDuration, userAgent, clientIP, effectiveUsername)

		// Track session for user (in-memory for fast lookups)
		TrackUserSession(effectiveUsername, token)

		// Generate CSRF token
		csrfToken := generateCSRFToken(token)

		// Get appropriate cookie settings based on proxy detection
		cookiePolicy := getBrowserCookiePolicy(req)

		// Set cookie MaxAge to match session duration
		cookieMaxAge := int(sessionDuration.Seconds())

		// Set session cookie
		cookiePolicy.setHTTPOnly(w, &http.Cookie{
			Name:     sessionCookieName(cookiePolicy.secure),
			Value:    token,
			Path:     "/",
			HttpOnly: true,
			MaxAge:   cookieMaxAge,
		})

		// Set CSRF cookie (not HttpOnly so JS can read it)
		cookiePolicy.setClientReadable(w, &http.Cookie{
			Name:   CookieNameCSRF,
			Value:  csrfToken,
			Path:   "/",
			MaxAge: csrfCookieMaxAge(sessionDuration),
		})

		// Audit log successful login
		LogAuditEventForTenant(GetOrgID(req.Context()), "login", effectiveUsername, clientIP, req.URL.Path, true, "Successful login")

		// Return success
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"message": "Successfully logged in",
		})
	} else {
		// Failed login, counted by RecordLoginAttempt above
		LogAuditEventForTenant(GetOrgID(req.Context()), "login", loginReq.Username, clientIP, req.URL.Path, false, "Invalid credentials")

		// Get updated attempt counts
		newUserAttempts, _, _ := GetLockoutInfo(loginReq.Username)
		newIPAttempts, _, _ := GetLockoutInfo(clientIP)

		// Use the higher count for warning
		attempts := newUserAttempts
		if newIPAttempts > attempts {
			attempts = newIPAttempts
		}

		// Prepare response with attempt information
		remaining := maxFailedAttempts - attempts

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)

		if remaining > 0 {
			attemptWord := "attempts"
			if remaining == 1 {
				attemptWord = "attempt"
			}
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":       "invalid_credentials",
				"message":     fmt.Sprintf("Invalid username or password. You have %d %s remaining.", remaining, attemptWord),
				"attempts":    attempts,
				"remaining":   remaining,
				"maxAttempts": maxFailedAttempts,
			})
		} else {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":           "invalid_credentials",
				"message":         "Invalid username or password. Account is now locked for 15 minutes.",
				"locked":          true,
				"lockoutDuration": "15 minutes",
			})
		}
	}
}

// writeLoginLockedOut refuses a login for a username or address that has used
// up its failed attempts.
func writeLoginLockedOut(w http.ResponseWriter, req *http.Request, username, clientIP string, lockedUntil time.Time) {
	remainingMinutes := int(time.Until(lockedUntil).Minutes())
	if remainingMinutes < 1 {
		remainingMinutes = 1
	}

	if lockoutRefusals.due(clientIP, lockedUntil, time.Now()) {
		LogAuditEventForTenant(GetOrgID(req.Context()), "login", username, clientIP, req.URL.Path, false, "Account locked")
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"error":            "account_locked",
		"message":          fmt.Sprintf("Too many failed attempts. Account is locked for %d more minutes.", remainingMinutes),
		"lockedUntil":      lockedUntil.Format(time.RFC3339),
		"remainingMinutes": remainingMinutes,
	})
}

// handleResetLockout allows administrators to manually reset account lockouts
func (r *Router) handleResetLockout(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		writeErrorResponse(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"Only POST method is allowed", nil)
		return
	}

	// Use RequireAdmin to ensure proper admin checks (including proxy auth) for session users
	RequireAdmin(r.config, func(w http.ResponseWriter, req *http.Request) {
		if !ensureSettingsWriteScope(r.config, w, req) {
			return
		}

		// Parse request
		var resetReq struct {
			Identifier string `json:"identifier"` // Can be username or IP
		}

		if err := decodeSecurityRequestBody(w, req, &resetReq); err != nil {
			writeErrorResponse(w, securityRequestErrorStatus(err), "invalid_request",
				"Invalid request body", nil)
			return
		}

		// Lockouts are recorded under the exact name or address, so only the
		// check trims it: a blank one names no account.
		if strings.TrimSpace(resetReq.Identifier) == "" {
			writeErrorResponse(w, http.StatusBadRequest, "missing_identifier",
				"Identifier (username or IP) is required", nil)
			return
		}

		// Reset the lockout
		ResetLockout(resetReq.Identifier)

		// Also clear failed login attempts
		ClearFailedLogins(resetReq.Identifier)

		// Audit log the reset
		LogAuditEventForTenant(GetOrgID(req.Context()), "lockout_reset", "admin", GetClientIP(req), req.URL.Path, true,
			fmt.Sprintf("Lockout reset for: %s", resetReq.Identifier))

		log.Info().
			Str("identifier", resetReq.Identifier).
			Str("reset_by", "admin").
			Str("ip", GetClientIP(req)).
			Msg("Account lockout manually reset")

		// Return success
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"message": fmt.Sprintf("Lockout reset for %s", resetReq.Identifier),
		})
	})(w, req)
}
