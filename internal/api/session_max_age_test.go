package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSessionInUseEndsAtItsMaximumAge(t *testing.T) {
	store := NewSessionStore(t.TempDir())
	t.Cleanup(store.Shutdown)
	age := func(by time.Duration) {
		store.mu.Lock()
		defer store.mu.Unlock()
		store.sessions[sessionHash("token")].CreatedAt = time.Now().Add(-by)
	}
	store.CreateSession("token", 30*24*time.Hour, "", "", "admin")

	age(10 * 24 * time.Hour)
	require.True(t, store.ValidateAndExtendSession("token"))
	require.WithinDuration(t, time.Now().Add(30*24*time.Hour), store.GetSession("token").ExpiresAt, time.Minute, "an ordinary use renews in full")

	age(sessionMaxAge - time.Hour)
	require.True(t, store.ValidateAndExtendSession("token"))
	require.WithinDuration(t, time.Now().Add(time.Hour), store.GetSession("token").ExpiresAt, time.Minute, "use cannot renew past the maximum")

	age(sessionMaxAge + time.Hour)
	require.False(t, store.ValidateAndExtendSession("token"))
	require.False(t, store.ValidateSession("token"))
}

func TestSavedSessionWithoutASignInTimeStartsItsMaximumAgeWhenLoaded(t *testing.T) {
	now := time.Now()
	const token = "token"
	for name, load := range map[string]func(*SessionStore) int{
		"current format": func(s *SessionStore) int {
			return s.loadHashedSessions([]sessionPersisted{{Key: sessionHash(token), ExpiresAt: now.Add(time.Hour), OriginalDuration: 24 * time.Hour}}, now)
		},
		"raw-token format": func(s *SessionStore) int {
			return s.loadLegacySessions(map[string]*SessionData{token: {ExpiresAt: now.Add(time.Hour), OriginalDuration: 24 * time.Hour}}, now)
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := NewSessionStore(t.TempDir())
			t.Cleanup(store.Shutdown)
			require.Equal(t, 1, load(store))
			require.True(t, store.ValidateAndExtendSession(token))
		})
	}
}
