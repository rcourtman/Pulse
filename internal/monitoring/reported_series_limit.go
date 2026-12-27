package monitoring

import (
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// Container and pod IDs are text from an agent's own report, and each new
	// one starts chart series and rate counters that outlive it. Even a build
	// server that starts a container every ten seconds stays below this many
	// a day. Clusters are larger and replace pods more often.
	maxDockerSeriesPerAgent     = 10_000
	maxKubernetesSeriesPerAgent = 50_000
	reportedSeriesWindow        = 24 * time.Hour
	maxReportedSeriesIDLength   = 1024
)

// reportedSeriesLimiter bounds how many different containers or pods one agent
// can have charts and rates for. The zero value is ready to use.
type reportedSeriesLimiter struct {
	mu     sync.Mutex
	owners map[string]*reportedSeriesOwner
}

type reportedSeriesOwner struct {
	lastSeen map[string]time.Time
	// nextSweep limits full scans while the owner stays at its limit.
	nextSweep time.Time
	warned    bool
}

// reportedSeriesOwnerKey names what a limit applies to. The report chooses its
// own machine identity, so only the token it arrived with ties reports
// together. The identity is all there is when reports need no token.
func reportedSeriesOwnerKey(kind, tokenID, identity string) string {
	if tokenID != "" {
		return kind + ":token:" + tokenID
	}
	return kind + ":id:" + identity
}

// admit reports whether samples of this series may be kept. One already
// followed always is. A new one is refused while its owner has limit others
// seen within the window.
func (l *reportedSeriesLimiter) admit(ownerKey, seriesID string, limit int, now time.Time) bool {
	if len(seriesID) > maxReportedSeriesIDLength {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	owner := l.owners[ownerKey]
	if owner == nil {
		if l.owners == nil {
			l.owners = make(map[string]*reportedSeriesOwner)
		}
		owner = &reportedSeriesOwner{lastSeen: make(map[string]time.Time)}
		l.owners[ownerKey] = owner
	}
	if _, followed := owner.lastSeen[seriesID]; !followed && len(owner.lastSeen) >= limit {
		if !now.Before(owner.nextSweep) {
			owner.nextSweep = now.Add(time.Minute)
			owner.forgetBefore(now.Add(-reportedSeriesWindow))
		}
		if len(owner.lastSeen) >= limit {
			if !owner.warned {
				owner.warned = true
				log.Warn().Str("source", ownerKey).Int("limit", limit).
					Msg("An agent reported more different containers or pods in a day than Pulse keeps charts for; new ones have no history for now")
			}
			return false
		}
	}
	owner.lastSeen[seriesID] = now
	return true
}

func (o *reportedSeriesOwner) forgetBefore(cutoff time.Time) {
	before := len(o.lastSeen)
	for id, seen := range o.lastSeen {
		if seen.Before(cutoff) {
			delete(o.lastSeen, id)
		}
	}
	if len(o.lastSeen) < before {
		o.warned = false
	}
}

// prune drops series outside the window, and owners with none left.
func (l *reportedSeriesLimiter) prune(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, owner := range l.owners {
		owner.forgetBefore(now.Add(-reportedSeriesWindow))
		if len(owner.lastSeen) == 0 {
			delete(l.owners, key)
		}
	}
}
