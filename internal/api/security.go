package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rcourtman/pulse-go-rewrite/pkg/audit"
	"github.com/rs/zerolog/log"
)

// cspNonceKey is the context key for the per-request CSP nonce.
type cspNonceKey struct{}

// CSPNonceFromContext returns the CSP nonce stored in the request context, or ""
// if none is present (e.g. dev mode).
func CSPNonceFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(cspNonceKey{}).(string); ok {
		return v
	}
	return ""
}

// generateCSPNonce returns a 16-byte (128-bit) base64-encoded cryptographic nonce.
func generateCSPNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand should never fail; if it does, fall back to empty which
		// will leave the CSP without a nonce (equivalent to current behaviour).
		log.Error().Err(err).Msg("CSP nonce generation failed — falling back to unsafe-inline")
		return ""
	}
	return base64.StdEncoding.EncodeToString(b)
}

// Security improvements for Pulse

// generateCSRFToken creates a new CSRF token for a session
func generateCSRFToken(sessionID string) string {
	return GetCSRFStore().GenerateCSRFToken(sessionID)
}

// validateCSRFToken checks if a CSRF token is valid for a session
func validateCSRFToken(sessionID, token string) bool {
	return GetCSRFStore().ValidateCSRFToken(sessionID, token)
}

// CheckCSRF validates CSRF token for state-changing requests
func CheckCSRF(w http.ResponseWriter, r *http.Request) bool {
	// Skip CSRF check for safe methods
	if r.Method == "GET" || r.Method == "HEAD" || r.Method == "OPTIONS" {
		return true
	}

	// CSRF is a defence against browser-auto-attached credentials. The only
	// auto-attached credential we issue is the session cookie, so the session
	// cookie is the ONLY signal for whether CSRF applies. Explicit per-request
	// credentials (X-API-Token, Authorization: Bearer, Authorization: Basic)
	// are NOT a skip-signal: an attacker on a cross-origin page can attach
	// those headers after a CORS preflight while the browser still
	// auto-attaches the victim's session cookie, fully bypassing CSRF. The
	// previous behaviour — early-returning on any Authorization header — is a
	// full CSRF bypass for session-authenticated users and must not return.

	// Get session from cookie. No cookie => purely header-authenticated (or
	// unauthenticated) request that downstream auth will accept or reject on
	// its own merits; CSRF does not apply. A reverse proxy can attach proxy-auth,
	// Basic or API token headers on the browser's behalf, so the router checks the
	// origin of those requests before this runs.
	cookie, err := readSessionCookie(r)
	if err != nil {
		log.Debug().Str("path", loggablePath(r.URL.Path)).Msg("CSRF check skipped: no session cookie")
		return true
	}

	// The token counts only in the X-CSRF-Token header. A page on another
	// origin cannot set that header without passing a CORS preflight, whereas a
	// token in the URL query or a form field travels in a simple request that
	// needs none, and a page on another port of this host can read the
	// pulse_csrf cookie. Reading the header alone also leaves the body unparsed.
	csrfToken := r.Header.Get("X-CSRF-Token")

	// Log CSRF validation attempt for debugging
	log.Debug().
		Str("path", loggablePath(r.URL.Path)).
		Str("method", r.Method).
		Str("session", safePrefixForLog(cookie.Value, 8)+"...").
		Bool("has_csrf_token", csrfToken != "").
		Msg("CSRF validation attempt")

	// No CSRF token means request is not eligible for mutation
	if csrfToken == "" {
		log.Warn().
			Str("path", loggablePath(r.URL.Path)).
			Str("session", safePrefixForLog(cookie.Value, 8)+"...").
			Msg("Missing CSRF token")
		clearCSRFCookie(w, r)
		if newToken := issueNewCSRFCookie(w, r, cookie.Value); newToken != "" {
			w.Header().Set("X-CSRF-Token", newToken)
			log.Debug().Str("new_token", safePrefixForLog(newToken, 8)+"...").Msg("Issued new CSRF token after missing")
		}
		return false
	}

	// Check if the CSRF token validates
	if !validateCSRFToken(cookie.Value, csrfToken) {
		log.Warn().
			Str("path", loggablePath(r.URL.Path)).
			Str("session", safePrefixForLog(cookie.Value, 8)+"...").
			Str("provided_token", safePrefixForLog(csrfToken, 8)+"...").
			Msg("Invalid CSRF token")
		clearCSRFCookie(w, r)
		if newToken := issueNewCSRFCookie(w, r, cookie.Value); newToken != "" {
			w.Header().Set("X-CSRF-Token", newToken)
			log.Debug().Str("new_token", safePrefixForLog(newToken, 8)+"...").Msg("Issued new CSRF token after invalid")
		}
		return false
	}

	log.Debug().
		Str("path", loggablePath(r.URL.Path)).
		Str("session", safePrefixForLog(cookie.Value, 8)+"...").
		Msg("CSRF validation successful")
	return true
}

func clearCSRFCookie(w http.ResponseWriter, r *http.Request) {
	if w == nil {
		return
	}
	getBrowserCookiePolicy(r).setClientReadable(w, &http.Cookie{
		Name:     CookieNameCSRF,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: false,
	})
}

// csrfCookieMaxAge bounds the browser pulse_csrf cookie lifetime so it stays
// within the server-side CSRF token TTL (minus a small grace window) and never
// outlives the accompanying session duration when one is known.
func csrfCookieMaxAge(sessionDuration time.Duration) int {
	maxAge := csrfCookieMaxAgeSeconds
	if sessionDuration > 0 {
		if sessionSeconds := int(sessionDuration / time.Second); sessionSeconds > 0 && sessionSeconds < maxAge {
			maxAge = sessionSeconds
		}
	}
	return maxAge
}

func issueNewCSRFCookie(w http.ResponseWriter, r *http.Request, sessionID string) string {
	if w == nil || r == nil {
		return ""
	}
	if strings.TrimSpace(sessionID) == "" {
		return ""
	}
	// The session ID comes straight from the request cookie. Only a live session
	// gets a replacement token: every token is tracked and persisted, so issuing
	// one for a made-up cookie would let unauthenticated requests grow the store.
	if !ValidateSession(sessionID) {
		return ""
	}

	newToken := generateCSRFToken(sessionID)
	if newToken == "" {
		return ""
	}
	getBrowserCookiePolicy(r).setClientReadable(w, &http.Cookie{
		Name:   CookieNameCSRF,
		Value:  newToken,
		Path:   "/",
		MaxAge: csrfCookieMaxAge(0),
	})
	return newToken
}

// Rate Limiting - using existing RateLimiter from ratelimit.go
var (
	// Auth endpoints: 10 attempts per minute
	authLimiter = NewRateLimiter(10, 1*time.Minute)
)

// GetClientIP extracts the client IP from the request
func GetClientIP(r *http.Request) string {
	rawRemoteIP := extractRemoteIP(r.RemoteAddr)
	if rawRemoteIP == "" {
		return ""
	}

	// Only trust proxy headers when the immediate peer is trusted.
	if isTrustedProxyIP(rawRemoteIP) {
		if forwarded, present := forwardedClientIP(r.Header.Values("X-Forwarded-For")); present {
			if forwarded == "" {
				return rawRemoteIP
			}
			return forwarded
		}

		if realIP := strings.TrimSpace(strings.Trim(r.Header.Get("X-Real-IP"), "[]")); realIP != "" && net.ParseIP(realIP) != nil {
			return realIP
		}
	}

	return rawRemoteIP
}

// Failed Login Tracking
type FailedLogin struct {
	Count       int
	LastAttempt time.Time
	LockedUntil time.Time
}

var (
	failedLogins = make(map[string]*FailedLogin)
	failedMu     sync.RWMutex

	maxFailedAttempts = 5
	lockoutDuration   = 15 * time.Minute

	trustedProxyOnce      sync.Once
	trustedProxyCIDRs     []*net.IPNet
	trustedProxyConfigErr error
)

func loadTrustedProxyCIDRs() {
	raw := utils.GetenvTrim("PULSE_TRUSTED_PROXY_CIDRS")
	cidrs, err := parseTrustedProxyCIDRs(raw)
	if err != nil {
		trustedProxyConfigErr = err
		log.Error().Err(err).Msg("Invalid trusted proxy configuration; refusing to trust forwarded headers")
		trustedProxyCIDRs = nil
		return
	}
	trustedProxyCIDRs = cidrs
}

// ValidateTrustedProxyCIDRsFromEnv rejects trusted-proxy wildcard trust ranges at startup.
func ValidateTrustedProxyCIDRsFromEnv() error {
	_, err := parseTrustedProxyCIDRs(utils.GetenvTrim("PULSE_TRUSTED_PROXY_CIDRS"))
	return err
}

func parseTrustedProxyCIDRs(raw string) ([]*net.IPNet, error) {
	if raw == "" {
		return nil, nil
	}

	cidrs := make([]*net.IPNet, 0)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}

		var network *net.IPNet
		if strings.Contains(entry, "/") {
			_, parsedNetwork, parseErr := net.ParseCIDR(entry)
			if parseErr != nil {
				log.Warn().
					Str("cidr", entry).
					Err(parseErr).
					Msg("Ignoring invalid CIDR in PULSE_TRUSTED_PROXY_CIDRS")
				continue
			}
			parsedNetwork.IP = parsedNetwork.IP.Mask(parsedNetwork.Mask)
			network = parsedNetwork
		} else {
			ip := net.ParseIP(entry)
			if ip == nil {
				log.Warn().
					Str("value", entry).
					Msg("Ignoring invalid IP in PULSE_TRUSTED_PROXY_CIDRS")
				continue
			}

			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			mask := net.CIDRMask(bits, bits)
			network = &net.IPNet{IP: ip.Mask(mask), Mask: mask}
		}

		if err := validateTrustedProxyCIDR(entry, network); err != nil {
			return nil, err
		}
		warnBroadTrustedProxyCIDR(entry, network)
		cidrs = append(cidrs, network)
	}

	return cidrs, nil
}

func validateTrustedProxyCIDR(entry string, network *net.IPNet) error {
	if network == nil {
		return nil
	}

	ones, bits := network.Mask.Size()
	if bits <= 0 {
		return nil
	}
	if ones == 0 {
		return fmt.Errorf("PULSE_TRUSTED_PROXY_CIDRS must not include wildcard trust range %q", entry)
	}
	return nil
}

func warnBroadTrustedProxyCIDR(entry string, network *net.IPNet) {
	if network == nil {
		return
	}

	ones, bits := network.Mask.Size()
	switch bits {
	case 32:
		if ones > 0 && ones <= 16 {
			log.Warn().
				Str("cidr", entry).
				Msg("Trusted proxy CIDR is broad; prefer a narrower reverse-proxy range")
		}
	case 128:
		if ones > 0 && ones <= 64 {
			log.Warn().
				Str("cidr", entry).
				Msg("Trusted proxy CIDR is broad; prefer a narrower reverse-proxy range")
		}
	}
}

func extractRemoteIP(remoteAddr string) string {
	if remoteAddr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(remoteAddr, "[]")
}

// forwardedClientIP reads the client address from X-Forwarded-For values sent
// by a trusted proxy. A proxy that appends keeps whatever the client sent on
// the left, so the client is the right-most hop that is not itself a trusted
// proxy; earlier entries are the client's own claims. Several header lines are
// read as one list, in order.
//
// present is false when the header carries no entries at all, so the caller
// can fall back to X-Real-IP. An entry that is not an address stops the walk
// and returns "", because nothing to its left can be attributed; the caller
// then uses the proxy's own address. When every hop is trusted the left-most
// is returned.
func forwardedClientIP(values []string) (ip string, present bool) {
	var hops []string
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			if part = strings.TrimSpace(part); part != "" {
				hops = append(hops, part)
			}
		}
	}
	if len(hops) == 0 {
		return "", false
	}

	leftMost := ""
	for i := len(hops) - 1; i >= 0; i-- {
		hop := parseForwardedHop(hops[i])
		if hop == "" {
			return "", true
		}
		if !isTrustedProxyIP(hop) {
			return hop, true
		}
		leftMost = hop
	}
	return leftMost, true
}

// parseForwardedHop accepts an X-Forwarded-For entry written as an address,
// a bracketed IPv6 address, or either with a port, and returns the address.
func parseForwardedHop(hop string) string {
	if ip := net.ParseIP(strings.Trim(hop, "[]")); ip != nil {
		return ip.String()
	}
	if host, _, err := net.SplitHostPort(hop); err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
	}
	return ""
}

// IsTrustedProxyIP reports whether ipStr belongs to a CIDR in PULSE_TRUSTED_PROXY_CIDRS.
// Exported so the websocket hub can gate X-Forwarded-* trust on the same list.
func IsTrustedProxyIP(ipStr string) bool {
	return isTrustedProxyIP(ipStr)
}

func isTrustedProxyIP(ipStr string) bool {
	ipStr = strings.TrimSpace(strings.Trim(ipStr, "[]"))
	if ipStr == "" {
		return false
	}
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}

	trustedProxyOnce.Do(loadTrustedProxyCIDRs)
	if trustedProxyConfigErr != nil {
		return false
	}
	if len(trustedProxyCIDRs) == 0 {
		return false
	}
	for _, network := range trustedProxyCIDRs {
		if network.Contains(ip) {
			return true
		}
	}

	return false
}

func isPrivateIP(ip string) bool {
	host := extractRemoteIP(ip)
	if host == "" {
		return false
	}

	parsedIP := net.ParseIP(host)
	if parsedIP == nil {
		return false
	}

	if parsedIP.IsLoopback() ||
		parsedIP.IsLinkLocalUnicast() ||
		parsedIP.IsLinkLocalMulticast() {
		return true
	}

	privateRanges := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"127.0.0.0/8",
		"::1/128",
		"fc00::/7",
		"fe80::/10",
	}

	for _, cidr := range privateRanges {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			continue
		}
		if network.Contains(parsedIP) {
			return true
		}
	}

	return false
}

func isTrustedNetwork(ip string, trustedNetworks []string) bool {
	if len(trustedNetworks) == 0 {
		return isPrivateIP(ip)
	}

	host := extractRemoteIP(ip)
	if host == "" {
		return false
	}

	parsedIP := net.ParseIP(host)
	if parsedIP == nil {
		return false
	}

	for _, cidr := range trustedNetworks {
		_, network, err := net.ParseCIDR(strings.TrimSpace(cidr))
		if err != nil {
			continue
		}
		if network.Contains(parsedIP) {
			return true
		}
	}

	return false
}

func init() {
	// Periodically purge expired failedLogins entries to prevent unbounded
	// memory growth from brute-force attempts with many distinct identifiers.
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			cleanupExpiredFailedLogins()
		}
	}()
}

func cleanupExpiredFailedLogins() {
	now := time.Now()
	failedMu.Lock()
	defer failedMu.Unlock()
	for id, f := range failedLogins {
		// Remove entries whose lockout has expired (or were never locked) and
		// haven't had a new attempt in 2x the lockout window.
		if now.After(f.LockedUntil) && now.Sub(f.LastAttempt) > 2*lockoutDuration {
			delete(failedLogins, id)
		}
	}
}

// maxLockoutIdentifierBytes bounds the identifier text the lockout tracker
// keeps. A username reaches it from a request that carries no valid
// credentials, in an Authorization header of up to a megabyte, and an entry
// outlives that request by 2*lockoutDuration. The bound is the longest
// username setup accepts, so genuine usernames and client addresses are
// always tracked, and logged, under their own text.
const maxLockoutIdentifierBytes = maxLocalAuthUsernameRunes * utf8.UTFMax

// lockoutKey returns the key an identifier's failures are tracked under:
// the identifier itself, or a digest of it when it is oversized.
func lockoutKey(identifier string) string {
	if len(identifier) <= maxLockoutIdentifierBytes {
		return identifier
	}
	digest := sha256.Sum256([]byte(identifier))
	return "sha256:" + hex.EncodeToString(digest[:])
}

// RecordFailedLogin tracks failed login attempts
func RecordFailedLogin(identifier string) {
	failedMu.Lock()
	defer failedMu.Unlock()
	recordFailedLoginLocked(identifier)
}

// recordFailedLoginLocked requires failedMu to be held for writing.
func recordFailedLoginLocked(identifier string) {
	identifier = lockoutKey(identifier)
	failed, exists := failedLogins[identifier]
	if !exists {
		failed = &FailedLogin{}
		// Keep a copy: a Basic username is a substring of the request's
		// decoded credentials, and storing it would retain the password and
		// the rest of that buffer for as long as the entry lives.
		failedLogins[strings.Clone(identifier)] = failed
	}

	// An expired lockout reads as no attempts, so it must count as none here
	// too. Otherwise one more mistake locks the account for another period.
	if failed.Count >= maxFailedAttempts && time.Now().After(failed.LockedUntil) {
		failed.Count = 0
		failed.LockedUntil = time.Time{}
	}

	failed.Count++
	failed.LastAttempt = time.Now()

	if failed.Count >= maxFailedAttempts {
		failed.LockedUntil = time.Now().Add(lockoutDuration)
		log.Warn().
			Str("identifier", identifier).
			Int("attempts", failed.Count).
			Time("locked_until", failed.LockedUntil).
			Msg("Account locked due to failed login attempts")
	}
}

// ClearFailedLogins resets failed login counter on successful login
func ClearFailedLogins(identifier string) {
	identifier = lockoutKey(identifier)
	failedMu.Lock()
	defer failedMu.Unlock()
	delete(failedLogins, identifier)
}

// GetLockoutInfo returns lockout information for an identifier
func GetLockoutInfo(identifier string) (attempts int, lockedUntil time.Time, isLocked bool) {
	failedMu.RLock()
	defer failedMu.RUnlock()
	return lockoutInfoLocked(identifier)
}

// lockoutInfoLocked requires failedMu to be held.
func lockoutInfoLocked(identifier string) (attempts int, lockedUntil time.Time, isLocked bool) {
	identifier = lockoutKey(identifier)
	failed, exists := failedLogins[identifier]
	if !exists {
		return 0, time.Time{}, false
	}

	// Check if lockout has expired
	if time.Now().After(failed.LockedUntil) && failed.Count >= maxFailedAttempts {
		// Lockout expired, treat as no attempts
		return 0, time.Time{}, false
	}

	isLocked = failed.Count >= maxFailedAttempts && time.Now().Before(failed.LockedUntil)
	return failed.Count, failed.LockedUntil, isLocked
}

// RecordLoginAttempt counts the outcome of a password check against every
// identifier it was made under (the username, the client address) and reports
// whether the attempt has to be refused as locked out instead.
//
// Verifying a password takes long enough that any number of attempts can pass
// GetLockoutInfo before the first of them has failed. The limit is therefore
// decided here, in one step with the counting: once an identifier is locked,
// an attempt that was still being verified is over the limit whatever its
// result, and the caller must answer it exactly as it answers a locked
// account. Otherwise a failure is counted against each identifier and a
// success clears them.
func RecordLoginAttempt(success bool, identifiers ...string) (lockedUntil time.Time, locked bool) {
	failedMu.Lock()
	defer failedMu.Unlock()

	for _, identifier := range identifiers {
		if identifier == "" {
			continue
		}
		if _, until, isLocked := lockoutInfoLocked(identifier); isLocked {
			locked = true
			if until.After(lockedUntil) {
				lockedUntil = until
			}
		}
	}
	if locked {
		return lockedUntil, true
	}

	for _, identifier := range identifiers {
		if identifier == "" {
			continue
		}
		if success {
			delete(failedLogins, lockoutKey(identifier))
		} else {
			recordFailedLoginLocked(identifier)
		}
	}
	return time.Time{}, false
}

// ResetLockout manually resets lockout for an identifier (admin function)
func ResetLockout(identifier string) {
	identifier = lockoutKey(identifier)
	failedMu.Lock()
	defer failedMu.Unlock()
	delete(failedLogins, identifier)

	log.Info().
		Str("identifier", identifier).
		Msg("Lockout manually reset")
}

// SecurityHeadersWithConfig applies security headers with embedding configuration.
// When devMode is false, a per-request cryptographic nonce is generated and used
// in script-src / style-src instead of 'unsafe-inline'/'unsafe-eval'.
// When devMode is true, 'unsafe-inline' and 'unsafe-eval' are kept so Vite HMR works.
func SecurityHeadersWithConfig(next http.Handler, allowEmbedding bool, allowedOrigins string, devMode bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Generate a per-request nonce in production mode and store it in context
		// so downstream handlers (e.g. serveIndexWithNonce) can inject it into HTML.
		var nonce string
		if !devMode {
			nonce = generateCSPNonce()
			if nonce != "" {
				ctx := context.WithValue(r.Context(), cspNonceKey{}, nonce)
				r = r.WithContext(ctx)
			}
		}

		// Configure clickjacking protection based on embedding settings
		if allowEmbedding {
			// When embedding is allowed, don't set X-Frame-Options header
			// frame-ancestors CSP directive controls allowed embed origins below
			// Security note: User explicitly enabled this for iframe embedding
		} else {
			// Deny all embedding when not explicitly allowed
			w.Header().Set("X-Frame-Options", "DENY")
		}

		// Prevent MIME type sniffing
		w.Header().Set("X-Content-Type-Options", "nosniff")

		// Disable legacy XSS auditor — it is removed from modern browsers and
		// can introduce vulnerabilities in older ones.  CSP provides XSS protection.
		w.Header().Set("X-XSS-Protection", "0")

		// Build Content Security Policy.
		// In production, use nonce-based directives — browsers that support nonces
		// (CSP Level 2+) automatically ignore 'unsafe-inline' when a nonce is present,
		// so we omit 'unsafe-inline' entirely.
		// In dev mode, keep 'unsafe-inline'/'unsafe-eval' for Vite HMR scripts.
		var scriptSrc, styleSrc string
		if devMode {
			scriptSrc = "script-src 'self' 'unsafe-inline' 'unsafe-eval'"
			styleSrc = "style-src 'self' 'unsafe-inline'"
		} else {
			if nonce != "" {
				scriptSrc = "script-src 'self' 'nonce-" + nonce + "'"
				styleSrc = "style-src 'self' 'nonce-" + nonce + "'"
			} else {
				// Fallback if nonce generation failed — keep unsafe-inline so the
				// app still works, though with weaker CSP protection.
				scriptSrc = "script-src 'self' 'unsafe-inline' 'unsafe-eval'"
				styleSrc = "style-src 'self' 'unsafe-inline'"
			}
		}

		cspDirectives := []string{
			"default-src 'self'",
			// Pulse has no HTML base element. default-src does not constrain
			// one injected into a document, which could redirect relative links.
			"base-uri 'none'",
			scriptSrc,
			styleSrc,
			"img-src 'self' data: blob:",
			"connect-src 'self' ws: wss:", // WebSocket support
			"font-src 'self' data:",
		}

		// Add frame-ancestors based on embedding settings
		if allowEmbedding {
			if allowedOrigins != "" {
				// Parse comma-separated origins and add them to frame-ancestors
				origins := strings.Split(allowedOrigins, ",")
				frameAncestors := "frame-ancestors 'self'"
				for _, origin := range origins {
					origin = strings.TrimSpace(origin)
					if origin != "" {
						frameAncestors += " " + origin
					}
				}
				cspDirectives = append(cspDirectives, frameAncestors)
			} else {
				// Default to self-only when embedding is enabled but no specific origins configured.
				// This prevents clickjacking while still allowing same-origin iframes.
				cspDirectives = append(cspDirectives, "frame-ancestors 'self'")
			}
		} else {
			// Deny all embedding
			cspDirectives = append(cspDirectives, "frame-ancestors 'none'")
		}

		// Upgrade HTTP sub-resource requests to HTTPS when the page is served over HTTPS
		if shouldSetHSTS(r) {
			cspDirectives = append(cspDirectives, "upgrade-insecure-requests")
		}

		w.Header().Set("Content-Security-Policy", strings.Join(cspDirectives, "; "))

		// Referrer Policy
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

		// Permissions Policy (formerly Feature Policy)
		w.Header().Set("Permissions-Policy", "geolocation=(), microphone=(), camera=(), payment=(), usb=(), magnetometer=(), gyroscope=(), accelerometer=()")

		// Enable HSTS only for requests known to be HTTPS.
		// Forwarded proto is trusted only when the direct peer is a trusted proxy.
		if shouldSetHSTS(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains; preload")
		}

		next.ServeHTTP(w, r)
	})
}

func shouldSetHSTS(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}

	peerIP := extractRemoteIP(r.RemoteAddr)
	if !isTrustedProxyIP(peerIP) {
		return false
	}

	proto := strings.ToLower(firstForwardedValue(r.Header.Get("X-Forwarded-Proto")))
	if proto == "" {
		proto = strings.ToLower(firstForwardedValue(r.Header.Get("X-Forwarded-Scheme")))
	}
	return proto == "https"
}

// LogAuditEvent logs security-relevant events using the audit package.
// This function delegates to the configured audit.Logger, allowing enterprise
// versions to provide persistent storage and signing.
// For tenant-aware logging, use LogAuditEventForTenant instead.
func LogAuditEvent(event string, user string, ip string, path string, success bool, details string) {
	audit.Log(event, user, ip, path, success, details)
}

// LogAuditEventForTenant logs security-relevant events to a tenant-specific audit log.
// Uses the TenantLoggerManager to route events to the correct tenant's audit database.
func LogAuditEventForTenant(orgID, event, user, ip, path string, success bool, details string) {
	manager := GetTenantAuditManager()
	if manager == nil {
		// Fall back to global logger
		audit.Log(event, user, ip, path, success, details)
		return
	}
	if err := manager.Log(orgID, event, user, ip, path, success, details); err != nil {
		// If tenant logging fails, fall back to global logger
		audit.Log(event, user, ip, path, success, details)
	}
}

// global tenant audit manager
var (
	tenantAuditManager   *audit.TenantLoggerManager
	tenantAuditManagerMu sync.RWMutex
)

// SetTenantAuditManager sets the global tenant audit manager.
func SetTenantAuditManager(manager *audit.TenantLoggerManager) {
	tenantAuditManagerMu.Lock()
	defer tenantAuditManagerMu.Unlock()
	tenantAuditManager = manager
}

// GetTenantAuditManager returns the global tenant audit manager.
func GetTenantAuditManager() *audit.TenantLoggerManager {
	tenantAuditManagerMu.RLock()
	defer tenantAuditManagerMu.RUnlock()
	return tenantAuditManager
}

// Session Management Improvements
var (
	allSessions = make(map[string][]string) // user -> []sessionIDs
	sessionsMu  sync.RWMutex
)

// maxSessionsPerUser limits concurrent sessions to prevent session accumulation.
const maxSessionsPerUser = 10

// sessionWithdrawal separates the live tracking/authority boundary from disk
// publication. Never save while holding sessionsMu: unrelated requests need it
// for username attribution. Each store selects its fresh snapshot under its own
// persistence mutex, so an older queued save cannot restore withdrawn state.
type sessionWithdrawal struct {
	sessions *SessionStore
	csrf     *CSRFTokenStore
}

func (w sessionWithdrawal) save() {
	if w.sessions != nil {
		w.sessions.save()
	}
	if w.csrf != nil {
		w.csrf.save()
	}
}

// TrackUserSession tracks which sessions belong to which user.
// When the limit is exceeded, the oldest sessions are evicted.
func TrackUserSession(user, sessionID string) {
	withdrawal := func() sessionWithdrawal {
		sessionsMu.Lock()
		defer sessionsMu.Unlock()
		return trackUserSessionLocked(user, sessionID)
	}()
	withdrawal.save()
}

// trackUserSessionLocked updates tracking and both live stores before releasing
// sessionsMu. Its caller must save any withdrawal only after releasing that lock.
func trackUserSessionLocked(user, sessionID string) sessionWithdrawal {
	var withdrawal sessionWithdrawal

	if allSessions[user] == nil {
		allSessions[user] = []string{}
	}

	// Add the new session
	allSessions[user] = append(allSessions[user], sessionID)

	// If near the limit, prune stale session IDs (already deleted via logout/
	// rotation/expiry) before evicting valid sessions.
	if len(allSessions[user]) > maxSessionsPerUser {
		store := GetSessionStore()
		alive := make([]string, 0, len(allSessions[user]))
		for _, sid := range allSessions[user] {
			if store.ValidateSession(sid) {
				alive = append(alive, sid)
			}
		}
		allSessions[user] = alive

		// After pruning stale entries, evict oldest if still over the limit
		if len(allSessions[user]) > maxSessionsPerUser {
			excess := allSessions[user][:len(allSessions[user])-maxSessionsPerUser]
			keys := make([]string, 0, len(excess))
			for _, oldSID := range excess {
				keys = append(keys, sessionHash(oldSID))
			}
			withdrawal = sessionWithdrawal{sessions: store, csrf: GetCSRFStore()}
			withdrawal.sessions.removeSessionKeys(keys)
			withdrawal.csrf.removeSessionKeys(keys)
			allSessions[user] = allSessions[user][len(allSessions[user])-maxSessionsPerUser:]
		}
	}
	return withdrawal
}

// trackedSessionUsernameLocked requires sessionsMu for reading or writing.
func trackedSessionUsernameLocked(sessionID string) string {
	for user, sessions := range allSessions {
		for _, sid := range sessions {
			if sid == sessionID {
				return user
			}
		}
	}
	return ""
}

// GetSessionUsername returns the username associated with a session ID
func GetSessionUsername(sessionID string) string {
	sessionsMu.RLock()
	user := trackedSessionUsernameLocked(sessionID)
	sessionsMu.RUnlock()
	if user != "" {
		return user
	}

	var withdrawal sessionWithdrawal
	user = func() string {
		sessionsMu.Lock()
		defer sessionsMu.Unlock()
		if user := trackedSessionUsernameLocked(sessionID); user != "" {
			return user
		}
		// Select and cache together: a session copied before revocation must
		// not be reintroduced into tracking after its live authority was removed.
		if session := GetSessionStore().GetSession(sessionID); session != nil && session.Username != "" {
			withdrawal = trackUserSessionLocked(session.Username, sessionID)
			return session.Username
		}
		return ""
	}()
	withdrawal.save()
	return user
}

// GetSessionDisplayUsername returns the human-readable label associated with a
// session, falling back to the stable principal for older sessions.
func GetSessionDisplayUsername(sessionID string) string {
	if session := GetSessionStore().GetSession(sessionID); session != nil {
		if session.DisplayUsername != "" {
			return session.DisplayUsername
		}
		return session.Username
	}
	return ""
}

// InvalidateRecoverySessions ends every recovery session. A recovery session
// administers Pulse without a password, so it must not outlive the sign-in
// change it was opened to make.
func InvalidateRecoverySessions() {
	withdrawal := sessionWithdrawal{sessions: GetSessionStore(), csrf: GetCSRFStore()}
	withdrawal.csrf.removeSessionKeys(withdrawal.sessions.removeRecoverySessions())
	withdrawal.save()
}

// InvalidateUserSessions invalidates all sessions for a user (e.g., on password change)
func InvalidateUserSessions(user string) {
	withdrawal := sessionWithdrawal{sessions: GetSessionStore(), csrf: GetCSRFStore()}
	count := func() int {
		sessionsMu.Lock()
		defer sessionsMu.Unlock()
		sessionIDs := allSessions[user]
		sessionKeys := withdrawal.sessions.removeSessionsForUser(user)
		seenKeys := make(map[string]struct{}, len(sessionKeys)+len(sessionIDs))
		for _, key := range sessionKeys {
			seenKeys[key] = struct{}{}
		}
		for _, sid := range sessionIDs {
			key := sessionHash(sid)
			if _, ok := seenKeys[key]; !ok {
				sessionKeys = append(sessionKeys, key)
				seenKeys[key] = struct{}{}
			}
		}
		withdrawal.csrf.removeSessionKeys(sessionKeys)
		delete(allSessions, user)
		return len(sessionKeys)
	}()
	// Save BOTH stores even with no live matches: a concurrent revocation may
	// already have withdrawn them but still be waiting for either disk save.
	withdrawal.save()

	log.Info().
		Str("user", user).
		Int("sessions_invalidated", count).
		Msg("Invalidated all user sessions")
}

// UntrackUserSession removes all occurrences of a session from a user's session list
// (used for single session logout, not password change which clears all)
func UntrackUserSession(user, sessionID string) {
	sessionsMu.Lock()
	defer sessionsMu.Unlock()

	sessions := allSessions[user]
	filtered := sessions[:0]
	for _, sid := range sessions {
		if sid != sessionID {
			filtered = append(filtered, sid)
		}
	}
	allSessions[user] = filtered
}

// InvalidateOldSessionFromRequest destroys any pre-existing session cookie to
// prevent session fixation attacks. Call this before creating a new session.
// It deletes the session from the persistent store, its CSRF token, and
// removes it from the in-memory user session tracking map.
func InvalidateOldSessionFromRequest(r *http.Request) {
	cookie, err := readSessionCookie(r)
	if err != nil || cookie.Value == "" {
		return
	}
	oldToken := cookie.Value

	// Remove from persistent store
	GetSessionStore().DeleteSession(oldToken)
	GetCSRFStore().DeleteCSRFToken(oldToken)

	// Remove from in-memory tracking so GetSessionUsername won't resolve it
	user := GetSessionUsername(oldToken)
	if user != "" {
		UntrackUserSession(user, oldToken)
	}
}
