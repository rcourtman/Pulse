package notifications

import (
	"crypto/sha256"
	"time"
)

// Keep a provider's wait independently of the alert that triggered it. That
// alert may be cancelled or exhaust its attempts before the wait expires.
// The fallback worker key can include destination configuration, so only
// persist a digest. Firings and recoveries share the same worker.
type rateLimitID [sha256.Size]byte

func rateLimitFor(key string) rateLimitID {
	return sha256.Sum256([]byte(key))
}

// Restore before admitting the first worker. Normal queue sweeps can then
// check the in-memory deadlines without reading SQLite for every alert.
func (nq *NotificationQueue) restoreDestinationRateLimits() error {
	rows, err := nq.db.Query(`SELECT destination_hash, retry_at FROM notification_rate_limits WHERE retry_at > ?`, time.Now().Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hash []byte
		var until int64
		if err := rows.Scan(&hash, &until); err != nil {
			return err
		}
		if len(hash) == sha256.Size {
			nq.destinationRateLimits[rateLimitID(hash)] = time.Unix(until, 0)
		}
	}
	return rows.Err()
}

func (nq *NotificationQueue) destinationRateLimited(key string) bool {
	nq.mu.RLock()
	defer nq.mu.RUnlock()
	return nq.destinationRateLimitedNoLock(key)
}

func (nq *NotificationQueue) destinationRateLimitedNoLock(key string) bool {
	return len(nq.destinationRateLimits) > 0 && time.Now().Before(nq.destinationRateLimits[rateLimitFor(key)])
}

func (nq *NotificationQueue) noteDestinationRateLimit(key string, until time.Time) error {
	if key == "" || !until.After(time.Now()) {
		return nil
	}
	id := rateLimitFor(key)
	nq.mu.Lock()
	defer nq.mu.Unlock()
	if !until.After(nq.destinationRateLimits[id]) {
		return nil
	}
	nq.destinationRateLimits[id] = until
	// Save the wait first. Even if the process exits before it can reschedule
	// the sending row, startup must not send it or its siblings too soon.
	_, err := nq.db.Exec(`
		INSERT INTO notification_rate_limits (destination_hash, retry_at) VALUES (?, ?)
		ON CONFLICT(destination_hash) DO UPDATE SET retry_at = excluded.retry_at
	`, id[:], until.Unix())
	return err
}

func (nq *NotificationQueue) clearDestinationRateLimit(key string) error {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	if len(nq.destinationRateLimits) == 0 {
		return nil
	}
	id := rateLimitFor(key)
	// Expired rows are ignored on startup and removed by normal cleanup.
	// Do not put an extra write in the path of a successful delivery.
	until := nq.destinationRateLimits[id]
	delete(nq.destinationRateLimits, id)
	if !time.Now().Before(until) {
		return nil
	}
	_, err := nq.db.Exec(`DELETE FROM notification_rate_limits WHERE destination_hash = ?`, id[:])
	return err
}

func (nq *NotificationQueue) cleanupDestinationRateLimits() error {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	now := time.Now()
	for id, until := range nq.destinationRateLimits {
		if !until.After(now) {
			delete(nq.destinationRateLimits, id)
		}
	}
	_, err := nq.db.Exec(`DELETE FROM notification_rate_limits WHERE retry_at <= ?`, now.Unix())
	return err
}
