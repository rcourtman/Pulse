package monitoring

import (
	"sync"
	"time"
)

// maxPollRetryDelay is the longest a failing connection waits before Pulse
// tries it again. It bounds how long a server that has come back is still shown
// offline, so keep it short: an ordinary reboot spends several retries.
const maxPollRetryDelay = time.Minute

// maxRefusedRetryDelay applies while a server refuses Pulse's credentials.
// Each retry can be a login attempt, and a lockout policy may count them.
const maxRefusedRetryDelay = 5 * time.Minute

type breakerState int

const (
	breakerClosed breakerState = iota
	breakerOpen
	breakerHalfOpen
)

type circuitBreaker struct {
	mu                sync.Mutex
	state             breakerState
	failureCount      int
	openedAt          time.Time
	lastAttempt       time.Time
	retryInterval     time.Duration
	baseRetryInterval time.Duration
	maxDelay          time.Duration
	openThreshold     int
	halfOpenWindow    time.Duration
	stateSince        time.Time
	lastTransition    time.Time
	refusedUntil      time.Time // set while the server refuses the credentials
}

func newCircuitBreaker(openThreshold int, retryInterval, maxDelay, halfOpenWindow time.Duration) *circuitBreaker {
	if openThreshold <= 0 {
		openThreshold = 3
	}
	if retryInterval <= 0 {
		retryInterval = 5 * time.Second
	}
	if maxDelay <= 0 {
		maxDelay = maxPollRetryDelay
	}
	if halfOpenWindow <= 0 {
		halfOpenWindow = 30 * time.Second
	}
	now := time.Now()
	return &circuitBreaker{
		state:             breakerClosed,
		retryInterval:     retryInterval,
		baseRetryInterval: retryInterval,
		maxDelay:          maxDelay,
		openThreshold:     openThreshold,
		halfOpenWindow:    halfOpenWindow,
		stateSince:        now,
		lastTransition:    now,
	}
}

func (b *circuitBreaker) allow(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case breakerClosed:
		return true
	case breakerOpen:
		if now.Sub(b.openedAt) >= b.retryInterval {
			b.state = breakerHalfOpen
			b.lastAttempt = now
			b.stateSince = now
			b.lastTransition = now
			return true
		}
		return false
	case breakerHalfOpen:
		if now.Sub(b.lastAttempt) >= b.halfOpenWindow {
			b.lastAttempt = now
			return true
		}
		return false
	default:
		return true
	}
}

func (b *circuitBreaker) recordSuccess() {
	b.mu.Lock()
	defer b.mu.Unlock()

	// Circuit breaker thresholds are based on consecutive failures.
	// Any successful operation should reset the failure streak.
	b.failureCount = 0
	b.refusedUntil = time.Time{}

	if b.state != breakerClosed {
		now := time.Now()
		b.state = breakerClosed
		b.retryInterval = b.baseRetryInterval
		b.stateSince = now
		b.lastTransition = now
	}
}

func (b *circuitBreaker) recordFailure(now time.Time) {
	b.recordFailureWithin(now, b.maxDelay, false)
}

// recordRefusal records a failure caused by refused credentials, whose retry
// may wait longer than the breaker's own limit.
func (b *circuitBreaker) recordRefusal(now time.Time) {
	b.recordFailureWithin(now, maxRefusedRetryDelay, true)
}

// holdsRefusedLogin reports whether repeated refusals mean the next login
// should still wait. The loop that creates missing clients asks this, because
// creating a client logs in and does not go through allow.
func (b *circuitBreaker) holdsRefusedLogin(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.failureCount >= b.openThreshold && now.Before(b.refusedUntil)
}

func (b *circuitBreaker) recordFailureWithin(now time.Time, maxDelay time.Duration, refused bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refusedUntil = time.Time{}
	if refused {
		b.refusedUntil = now.Add(maxRefusedRetryDelay)
	}
	b.failureCount++
	b.lastAttempt = now

	switch b.state {
	case breakerHalfOpen:
		b.trip(now, maxDelay)
	case breakerClosed:
		if b.failureCount >= b.openThreshold {
			b.trip(now, maxDelay)
		}
	}
}

func (b *circuitBreaker) trip(now time.Time, maxDelay time.Duration) {
	b.state = breakerOpen
	// Saturate before doubling. Shifting a time.Duration first can wrap it
	// negative (or to zero after enough failures), defeating the retry fence
	// even though the result is subsequently compared with maxDelay.
	delay := b.retryInterval
	for remaining := b.failureCount; remaining > 0; remaining-- {
		if delay > maxDelay/2 {
			delay = maxDelay
			break
		}
		delay *= 2
	}
	if delay > maxDelay {
		delay = maxDelay
	}
	b.retryInterval = delay
	b.openedAt = now
	b.stateSince = now
	b.lastTransition = now
}

// BreakerSnapshot represents the current state of a circuit breaker.
type BreakerSnapshot struct {
	Instance string    `json:"instance"`
	Type     string    `json:"type"`
	State    string    `json:"state"`
	Failures int       `json:"failures"`
	RetryAt  time.Time `json:"retryAt,omitempty"`
}

// State returns a snapshot of the circuit breaker state for API exposure.
func (b *circuitBreaker) State() (state string, failures int, retryAt time.Time) {
	state, failures, retryAt, _, _ = b.stateDetails()
	return
}

func (b *circuitBreaker) stateDetails() (state string, failures int, retryAt time.Time, since time.Time, lastTransition time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case breakerClosed:
		state = "closed"
	case breakerOpen:
		state = "open"
		retryAt = b.openedAt.Add(b.retryInterval)
	case breakerHalfOpen:
		state = "half_open"
		retryAt = b.lastAttempt.Add(b.halfOpenWindow)
	default:
		state = "unknown"
	}

	return state, b.failureCount, retryAt, b.stateSince, b.lastTransition
}
