package api

import (
	"sync"
	"time"
)

// maxLockoutRefusals bounds the addresses remembered between refusals.
const maxLockoutRefusals = 4096

// lockoutRefusalTracker decides which refused sign-ins during a lockout are
// recorded. The failures that caused the lockout are each audited. What follows
// is refused without checking the password, costs the caller nothing to repeat,
// and would otherwise add a log line and an audit row for every request.
//
// It is keyed by address and not by username, which the caller can change on
// each request.
type lockoutRefusalTracker struct {
	mu    sync.Mutex
	until map[string]time.Time
}

func newLockoutRefusalTracker() *lockoutRefusalTracker {
	return &lockoutRefusalTracker{until: make(map[string]time.Time)}
}

var lockoutRefusals = newLockoutRefusalTracker()

// due reports whether this is the first refusal for the address during its
// current lockout. When too many addresses are remembered, a new one is not
// recorded: the lockout itself already is.
func (t *lockoutRefusalTracker) due(clientIP string, lockedUntil, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	if until, seen := t.until[clientIP]; seen && now.Before(until) {
		return false
	}
	if _, seen := t.until[clientIP]; !seen && len(t.until) >= maxLockoutRefusals {
		for address, until := range t.until {
			if !now.Before(until) {
				delete(t.until, address)
			}
		}
		if len(t.until) >= maxLockoutRefusals {
			return false
		}
	}
	t.until[clientIP] = lockedUntil
	return true
}
