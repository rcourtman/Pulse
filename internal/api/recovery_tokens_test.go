package api

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const recoveryBindIP = "10.0.0.1"

func TestRecoveryToken_Fields(t *testing.T) {
	t.Parallel()
	now := time.Now()
	expiry := now.Add(time.Hour)
	usedAt := now.Add(30 * time.Minute)
	tokenHash := recoveryTokenHash("abc123token")

	token := RecoveryToken{
		TokenHash: tokenHash,
		CreatedAt: now,
		ExpiresAt: expiry,
		Used:      true,
		UsedAt:    usedAt,
		IP:        "192.168.1.100",
	}

	if token.TokenHash != tokenHash {
		t.Errorf("TokenHash = %q, want %q", token.TokenHash, tokenHash)
	}
	if !token.CreatedAt.Equal(now) {
		t.Errorf("CreatedAt = %v, want %v", token.CreatedAt, now)
	}
	if !token.ExpiresAt.Equal(expiry) {
		t.Errorf("ExpiresAt = %v, want %v", token.ExpiresAt, expiry)
	}
	if !token.Used {
		t.Error("Used = false, want true")
	}
	if !token.UsedAt.Equal(usedAt) {
		t.Errorf("UsedAt = %v, want %v", token.UsedAt, usedAt)
	}
	if token.IP != "192.168.1.100" {
		t.Errorf("IP = %q, want 192.168.1.100", token.IP)
	}
}

func newTestRecoveryStore(t *testing.T) *RecoveryTokenStore {
	t.Helper()
	return &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    t.TempDir(),
		stopCleanup: make(chan struct{}),
	}
}

func TestRecoveryTokenStore_GenerateRecoveryToken(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	token, err := store.GenerateRecoveryToken(time.Hour, recoveryBindIP)
	if err != nil {
		t.Fatalf("GenerateRecoveryToken failed: %v", err)
	}

	// Token should be 64 hex characters (32 bytes)
	if len(token) != 64 {
		t.Errorf("token length = %d, want 64", len(token))
	}

	// Should be valid hex
	if _, err := hex.DecodeString(token); err != nil {
		t.Errorf("token is not valid hex: %v", err)
	}

	// Should be stored
	store.mu.RLock()
	stored, exists := store.tokens[recoveryTokenHash(token)]
	store.mu.RUnlock()

	if !exists {
		t.Fatal("token not found in store")
	}
	if stored.Used {
		t.Error("new token should not be marked as used")
	}
	if stored.ExpiresAt.Before(time.Now()) {
		t.Error("new token should not be expired")
	}
}

func TestRecoveryTokenStore_GenerateRecoveryToken_Uniqueness(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	tokens := make(map[string]bool)
	for i := 0; i < 100; i++ {
		token, err := store.GenerateRecoveryToken(time.Hour, recoveryBindIP)
		if err != nil {
			t.Fatalf("GenerateRecoveryToken failed on iteration %d: %v", i, err)
		}
		if tokens[token] {
			t.Errorf("duplicate token generated: %s", token)
		}
		tokens[token] = true
	}
}

func TestRecoveryTokenStore_GenerateRecoveryToken_ExpiryDurations(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		duration time.Duration
	}{
		{"1 minute", time.Minute},
		{"5 minutes", 5 * time.Minute},
		{"1 hour", time.Hour},
		{"24 hours", 24 * time.Hour},
		{"1 week", 7 * 24 * time.Hour},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestRecoveryStore(t)
			beforeGen := time.Now()

			token, err := store.GenerateRecoveryToken(tc.duration, recoveryBindIP)
			if err != nil {
				t.Fatalf("GenerateRecoveryToken failed: %v", err)
			}

			afterGen := time.Now()

			store.mu.RLock()
			stored := store.tokens[recoveryTokenHash(token)]
			store.mu.RUnlock()

			// ExpiresAt should be approximately beforeGen + duration to afterGen + duration
			expectedMin := beforeGen.Add(tc.duration)
			expectedMax := afterGen.Add(tc.duration)

			if stored.ExpiresAt.Before(expectedMin) || stored.ExpiresAt.After(expectedMax) {
				t.Errorf("ExpiresAt = %v, want between %v and %v", stored.ExpiresAt, expectedMin, expectedMax)
			}
		})
	}
}

func TestRecoveryTokenStore_ValidateRecoveryTokenConstantTime_ValidToken(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	token, err := store.GenerateRecoveryToken(time.Hour, recoveryBindIP)
	if err != nil {
		t.Fatalf("GenerateRecoveryToken failed: %v", err)
	}

	// Validate token
	if !store.ValidateRecoveryTokenConstantTime(token, recoveryBindIP) {
		t.Error("ValidateRecoveryTokenConstantTime returned false for valid token")
	}

	// Check it's marked as used
	store.mu.RLock()
	stored := store.tokens[recoveryTokenHash(token)]
	store.mu.RUnlock()

	if !stored.Used {
		t.Error("token should be marked as used after validation")
	}
	if stored.IP != recoveryBindIP {
		t.Errorf("IP = %q, want %s", stored.IP, recoveryBindIP)
	}
	if stored.UsedAt.IsZero() {
		t.Error("UsedAt should be set")
	}
}

func TestRecoveryTokenStore_ValidateRecoveryTokenConstantTime_RejectsDifferentIP(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	token, err := store.GenerateRecoveryToken(time.Hour, recoveryBindIP)
	if err != nil {
		t.Fatalf("GenerateRecoveryToken failed: %v", err)
	}

	if store.ValidateRecoveryTokenConstantTime(token, "10.0.0.2") {
		t.Fatal("ValidateRecoveryTokenConstantTime should reject a different client IP")
	}
	if store.IsRecoveryTokenValidConstantTime(token, "10.0.0.2") {
		t.Fatal("IsRecoveryTokenValidConstantTime should reject a different client IP")
	}
}

func TestRecoveryTokenStore_IsRecoveryTokenValidConstantTime_DoesNotConsume(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	token, err := store.GenerateRecoveryToken(time.Hour, recoveryBindIP)
	if err != nil {
		t.Fatalf("GenerateRecoveryToken failed: %v", err)
	}

	if !store.IsRecoveryTokenValidConstantTime(token, recoveryBindIP) {
		t.Fatal("IsRecoveryTokenValidConstantTime returned false for valid token")
	}

	store.mu.RLock()
	stored := store.tokens[recoveryTokenHash(token)]
	store.mu.RUnlock()
	if stored.Used {
		t.Fatal("IsRecoveryTokenValidConstantTime must not mark token as used")
	}

	if !store.ValidateRecoveryTokenConstantTime(token, recoveryBindIP) {
		t.Fatal("ValidateRecoveryTokenConstantTime should still succeed after non-consuming check")
	}
}

func TestRecoveryTokenStore_IsRecoveryTokenValidConstantTime_InvalidOrUsed(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	if store.IsRecoveryTokenValidConstantTime("missing-token", recoveryBindIP) {
		t.Fatal("IsRecoveryTokenValidConstantTime returned true for missing token")
	}

	token, err := store.GenerateRecoveryToken(time.Hour, recoveryBindIP)
	if err != nil {
		t.Fatalf("GenerateRecoveryToken failed: %v", err)
	}
	if !store.ValidateRecoveryTokenConstantTime(token, recoveryBindIP) {
		t.Fatal("ValidateRecoveryTokenConstantTime should succeed")
	}
	if store.IsRecoveryTokenValidConstantTime(token, recoveryBindIP) {
		t.Fatal("IsRecoveryTokenValidConstantTime returned true for used token")
	}
}

func TestRecoveryTokenStore_ValidateRecoveryTokenConstantTime_InvalidToken(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	// Generate a valid token but try to validate with a different one
	_, err := store.GenerateRecoveryToken(time.Hour, recoveryBindIP)
	if err != nil {
		t.Fatalf("GenerateRecoveryToken failed: %v", err)
	}

	if store.ValidateRecoveryTokenConstantTime("nonexistent-token", recoveryBindIP) {
		t.Error("ValidateRecoveryTokenConstantTime returned true for invalid token")
	}
}

func TestRecoveryTokenStore_ValidateRecoveryTokenConstantTime_ExpiredToken(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	// Create an already-expired token directly
	expiredToken := "abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234"
	expiredHash := recoveryTokenHash(expiredToken)
	store.mu.Lock()
	store.tokens[expiredHash] = &RecoveryToken{
		TokenHash: expiredHash,
		CreatedAt: time.Now().Add(-2 * time.Hour),
		ExpiresAt: time.Now().Add(-time.Hour), // Expired
		Used:      false,
		IP:        recoveryBindIP, // Otherwise refused for its address, not its age
	}
	store.mu.Unlock()

	if store.ValidateRecoveryTokenConstantTime(expiredToken, recoveryBindIP) {
		t.Error("ValidateRecoveryTokenConstantTime returned true for expired token")
	}
}

func TestRecoveryTokenStore_ValidateRecoveryTokenConstantTime_UsedToken(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	token, err := store.GenerateRecoveryToken(time.Hour, recoveryBindIP)
	if err != nil {
		t.Fatalf("GenerateRecoveryToken failed: %v", err)
	}

	// Use the token
	if !store.ValidateRecoveryTokenConstantTime(token, recoveryBindIP) {
		t.Fatal("first validation should succeed")
	}

	// Try to use again
	if store.ValidateRecoveryTokenConstantTime(token, "10.0.0.2") {
		t.Error("ValidateRecoveryTokenConstantTime returned true for already-used token")
	}
}

func TestRecoveryTokenStore_ValidateRecoveryTokenConstantTime_EmptyStore(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	if store.ValidateRecoveryTokenConstantTime("any-token", recoveryBindIP) {
		t.Error("ValidateRecoveryTokenConstantTime returned true on empty store")
	}
}

func TestRecoveryTokenStore_ValidateRecoveryTokenConstantTime_ConcurrentUse(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	token, err := store.GenerateRecoveryToken(time.Hour, recoveryBindIP)
	if err != nil {
		t.Fatalf("GenerateRecoveryToken failed: %v", err)
	}

	// Try to use token concurrently from multiple goroutines
	const numGoroutines = 100
	results := make(chan bool, numGoroutines)
	var wg sync.WaitGroup

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			result := store.ValidateRecoveryTokenConstantTime(token, recoveryBindIP)
			results <- result
		}(i)
	}

	wg.Wait()
	close(results)

	// Count successes - only 1 should succeed
	successes := 0
	for result := range results {
		if result {
			successes++
		}
	}

	if successes != 1 {
		t.Errorf("concurrent validation successes = %d, want exactly 1", successes)
	}
}

func TestRecoveryTokenStore_Cleanup(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	// Add tokens: one valid, one expired, one used long ago
	validToken := "valid123valid123valid123valid123valid123valid123valid123valid123"
	expiredToken := "expired1expired1expired1expired1expired1expired1expired1expired1"
	usedOldToken := "usedold1usedold1usedold1usedold1usedold1usedold1usedold1usedold1"
	validHash := recoveryTokenHash(validToken)
	expiredHash := recoveryTokenHash(expiredToken)
	usedOldHash := recoveryTokenHash(usedOldToken)

	store.mu.Lock()
	store.tokens[validHash] = &RecoveryToken{
		TokenHash: validHash,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(time.Hour),
		Used:      false,
	}
	store.tokens[expiredHash] = &RecoveryToken{
		TokenHash: expiredHash,
		CreatedAt: time.Now().Add(-2 * time.Hour),
		ExpiresAt: time.Now().Add(-time.Hour),
		Used:      false,
	}
	store.tokens[usedOldHash] = &RecoveryToken{
		TokenHash: usedOldHash,
		CreatedAt: time.Now().Add(-48 * time.Hour),
		ExpiresAt: time.Now().Add(-47 * time.Hour),
		Used:      true,
		UsedAt:    time.Now().Add(-25 * time.Hour), // Used more than 24 hours ago
	}
	store.mu.Unlock()

	// Run cleanup
	store.cleanup()

	store.mu.RLock()
	_, validExists := store.tokens[validHash]
	_, expiredExists := store.tokens[expiredHash]
	_, usedOldExists := store.tokens[usedOldHash]
	store.mu.RUnlock()

	if !validExists {
		t.Error("valid token was incorrectly removed during cleanup")
	}
	if expiredExists {
		t.Error("expired token was not removed during cleanup")
	}
	if usedOldExists {
		t.Error("old used token was not removed during cleanup")
	}
}

func TestRecoveryTokenStore_Cleanup_RemovesExpiredEvenIfRecentlyUsed(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	// Add a token that's expired but was used recently (less than 24 hours ago)
	// Per the cleanup logic: removes if expired OR used more than 24 hours ago
	// So an expired token will be removed even if recently used
	recentlyUsedToken := "recent1recent1recent1recent1recent1recent1recent1recent1recent1r"
	recentlyUsedHash := recoveryTokenHash(recentlyUsedToken)

	store.mu.Lock()
	store.tokens[recentlyUsedHash] = &RecoveryToken{
		TokenHash: recentlyUsedHash,
		CreatedAt: time.Now().Add(-2 * time.Hour),
		ExpiresAt: time.Now().Add(-time.Hour), // Expired
		Used:      true,
		UsedAt:    time.Now().Add(-time.Hour), // Used 1 hour ago (within 24 hours)
	}
	store.mu.Unlock()

	store.cleanup()

	store.mu.RLock()
	_, exists := store.tokens[recentlyUsedHash]
	store.mu.RUnlock()

	// Cleanup removes expired tokens regardless of when they were used
	if exists {
		t.Error("expired token should be removed during cleanup even if recently used")
	}
}

func TestRecoveryTokenStore_Cleanup_KeepsUnexpiredUsedTokens(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	// A used token that hasn't expired yet and was used recently should be kept
	usedNotExpiredToken := "usednot1usednot1usednot1usednot1usednot1usednot1usednot1usednot1"
	usedNotExpiredHash := recoveryTokenHash(usedNotExpiredToken)

	store.mu.Lock()
	store.tokens[usedNotExpiredHash] = &RecoveryToken{
		TokenHash: usedNotExpiredHash,
		CreatedAt: time.Now().Add(-time.Hour),
		ExpiresAt: time.Now().Add(time.Hour), // Not expired
		Used:      true,
		UsedAt:    time.Now().Add(-time.Hour), // Used 1 hour ago
	}
	store.mu.Unlock()

	store.cleanup()

	store.mu.RLock()
	_, exists := store.tokens[usedNotExpiredHash]
	store.mu.RUnlock()

	if !exists {
		t.Error("used but not expired token should be kept during cleanup")
	}
}

func TestRecoveryTokenStore_Persistence_Save(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	store := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    tmpDir,
		stopCleanup: make(chan struct{}),
	}

	// Generate a token (which triggers save)
	token, err := store.GenerateRecoveryToken(time.Hour, recoveryBindIP)
	if err != nil {
		t.Fatalf("GenerateRecoveryToken failed: %v", err)
	}

	// Verify file was created
	tokensFile := filepath.Join(tmpDir, "recovery_tokens.json")
	if _, err := os.Stat(tokensFile); os.IsNotExist(err) {
		t.Fatal("recovery_tokens.json was not created")
	}

	// Read the file and verify content is persisted without the raw token
	data, err := os.ReadFile(tokensFile)
	if err != nil {
		t.Fatalf("failed to read recovery_tokens.json: %v", err)
	}

	// Token should appear in the JSON (at least partially)
	if len(data) == 0 {
		t.Error("recovery_tokens.json is empty")
	}

	if containsTokenSubstring(string(data), token[:16]) {
		t.Error("raw recovery token must not appear in persisted file")
	}
	if !containsTokenSubstring(string(data), recoveryTokenHash(token)[:16]) {
		t.Error("hashed recovery token not found in persisted file")
	}
}

func TestRecoveryTokenStore_Persistence_Load(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// Create first store and generate token
	store1 := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    tmpDir,
		stopCleanup: make(chan struct{}),
	}

	token, err := store1.GenerateRecoveryToken(time.Hour, recoveryBindIP)
	if err != nil {
		t.Fatalf("GenerateRecoveryToken failed: %v", err)
	}

	// Create second store and load
	store2 := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    tmpDir,
		stopCleanup: make(chan struct{}),
	}
	store2.load()

	// Token should be loaded and valid
	store2.mu.RLock()
	loaded, exists := store2.tokens[recoveryTokenHash(token)]
	store2.mu.RUnlock()

	if !exists {
		t.Fatal("token was not loaded from disk")
	}
	if loaded.Used {
		t.Error("loaded token should not be marked as used")
	}
}

func TestRecoveryTokenStore_Load_MigratesLegacyFormat(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	rawToken := "abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234abcd1234"
	legacyJSON := `{
		"` + rawToken + `": {
			"token": "` + rawToken + `",
			"created_at": "2026-03-15T12:00:00Z",
			"expires_at": "2099-03-15T13:00:00Z",
			"used": false,
			"ip": "` + recoveryBindIP + `"
		}
	}`
	tokensFile := filepath.Join(tmpDir, "recovery_tokens.json")
	if err := os.WriteFile(tokensFile, []byte(legacyJSON), 0600); err != nil {
		t.Fatalf("failed to write legacy recovery_tokens.json: %v", err)
	}

	store := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    tmpDir,
		stopCleanup: make(chan struct{}),
	}
	store.load()

	if !store.IsRecoveryTokenValidConstantTime(rawToken, recoveryBindIP) {
		t.Fatal("legacy recovery token should validate after migration load")
	}

	savedData, err := os.ReadFile(tokensFile)
	if err != nil {
		t.Fatalf("failed to read migrated recovery_tokens.json: %v", err)
	}
	if containsTokenSubstring(string(savedData), rawToken[:16]) {
		t.Fatal("migrated recovery_tokens.json must not contain the raw recovery token")
	}

	var persisted []*RecoveryToken
	if err := json.Unmarshal(savedData, &persisted); err != nil {
		t.Fatalf("migrated recovery_tokens.json must be canonical hashed format: %v", err)
	}
	if len(persisted) != 1 {
		t.Fatalf("migrated recovery_tokens.json entries = %d, want 1", len(persisted))
	}
	if persisted[0].TokenHash != recoveryTokenHash(rawToken) {
		t.Fatalf("migrated token hash = %q, want %q", persisted[0].TokenHash, recoveryTokenHash(rawToken))
	}
}

func TestRecoveryTokenStore_Persistence_FilterExpiredOnLoad(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// Create store with an expired token
	store1 := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    tmpDir,
		stopCleanup: make(chan struct{}),
	}

	expiredToken := "expired1expired1expired1expired1expired1expired1expired1expired1"
	expiredHash := recoveryTokenHash(expiredToken)
	store1.mu.Lock()
	store1.tokens[expiredHash] = &RecoveryToken{
		TokenHash: expiredHash,
		CreatedAt: time.Now().Add(-2 * time.Hour),
		ExpiresAt: time.Now().Add(-time.Hour), // Expired
		Used:      false,
	}
	if err := store1.saveUnsafe(); err != nil {
		store1.mu.Unlock()
		t.Fatal(err)
	}
	store1.mu.Unlock()

	// Create second store and load
	store2 := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    tmpDir,
		stopCleanup: make(chan struct{}),
	}
	store2.load()

	// Expired token should not be loaded
	store2.mu.RLock()
	_, exists := store2.tokens[expiredHash]
	store2.mu.RUnlock()

	if exists {
		t.Error("expired token should not be loaded from disk")
	}
}

func TestRecoveryTokenStore_Persistence_KeepRecentlyUsedOnLoad(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// Create store with a recently used (but expired) token
	store1 := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    tmpDir,
		stopCleanup: make(chan struct{}),
	}

	recentToken := "recent1recent1recent1recent1recent1recent1recent1recent1recent1r"
	recentHash := recoveryTokenHash(recentToken)
	store1.mu.Lock()
	store1.tokens[recentHash] = &RecoveryToken{
		TokenHash: recentHash,
		CreatedAt: time.Now().Add(-2 * time.Hour),
		ExpiresAt: time.Now().Add(-time.Hour), // Expired
		Used:      true,
		UsedAt:    time.Now().Add(-time.Hour), // Used within 24 hours
	}
	if err := store1.saveUnsafe(); err != nil {
		store1.mu.Unlock()
		t.Fatal(err)
	}
	store1.mu.Unlock()

	// Create second store and load
	store2 := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    tmpDir,
		stopCleanup: make(chan struct{}),
	}
	store2.load()

	// Recently used token should be loaded for audit trail
	store2.mu.RLock()
	_, exists := store2.tokens[recentHash]
	store2.mu.RUnlock()

	if !exists {
		t.Error("recently used token should be loaded from disk for audit trail")
	}
}

func TestRecoveryTokenStore_Load_MissingFile(t *testing.T) {
	t.Parallel()
	store := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    t.TempDir(), // Empty directory
		stopCleanup: make(chan struct{}),
	}

	// Should not panic
	store.load()

	store.mu.RLock()
	count := len(store.tokens)
	store.mu.RUnlock()

	if count != 0 {
		t.Errorf("store should be empty after loading missing file, got %d tokens", count)
	}
}

func TestRecoveryTokenStore_Load_InvalidJSON(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// Write invalid JSON
	tokensFile := filepath.Join(tmpDir, "recovery_tokens.json")
	if err := os.WriteFile(tokensFile, []byte("{invalid json}"), 0600); err != nil {
		t.Fatalf("failed to write invalid JSON: %v", err)
	}

	store := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    tmpDir,
		stopCleanup: make(chan struct{}),
	}

	// Should not panic
	store.load()

	store.mu.RLock()
	count := len(store.tokens)
	store.mu.RUnlock()

	if count != 0 {
		t.Errorf("store should be empty after loading invalid JSON, got %d tokens", count)
	}
}

func TestRecoveryTokenStore_Load_ReadError(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// Create a directory where the tokens file should be - reading it will fail
	tokensPath := filepath.Join(tmpDir, "recovery_tokens.json")
	if err := os.Mkdir(tokensPath, 0755); err != nil {
		t.Fatalf("failed to create directory: %v", err)
	}

	store := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    tmpDir,
		stopCleanup: make(chan struct{}),
	}

	// Should not panic and should log error
	store.load()

	store.mu.RLock()
	count := len(store.tokens)
	store.mu.RUnlock()

	if count != 0 {
		t.Errorf("store should be empty after read error, got %d tokens", count)
	}
}

func TestRecoveryTokenStore_StopCleanup(t *testing.T) {
	t.Parallel()
	store := newTestRecoveryStore(t)

	// Start cleanup routine
	done := make(chan struct{})
	go func() {
		store.cleanupRoutine()
		close(done)
	}()

	// Stop it
	close(store.stopCleanup)

	// Wait for routine to exit (with timeout)
	select {
	case <-done:
		// Success
	case <-time.After(time.Second):
		t.Error("cleanupRoutine did not stop within timeout")
	}
}

func TestRecoveryTokenStore_SaveUnsafe_MkdirAllError(t *testing.T) {
	t.Parallel()
	// Create a file where the directory should be - MkdirAll will fail
	tmpDir := t.TempDir()
	blockedPath := filepath.Join(tmpDir, "blocked")

	// Create a file at the path where dataPath should be
	if err := os.WriteFile(blockedPath, []byte("blocking file"), 0644); err != nil {
		t.Fatalf("failed to create blocking file: %v", err)
	}

	store := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    blockedPath, // This is a file, not a directory
		stopCleanup: make(chan struct{}),
	}

	// Add a token to save
	store.tokens[recoveryTokenHash("testtoken")] = &RecoveryToken{
		TokenHash: recoveryTokenHash("testtoken"),
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(time.Hour),
		Used:      false,
	}

	if err := store.saveUnsafe(); err == nil {
		t.Fatal("saveUnsafe must report persistence failure")
	}

	// Verify the blocking file still exists (wasn't overwritten)
	data, err := os.ReadFile(blockedPath)
	if err != nil {
		t.Fatalf("blocking file was removed: %v", err)
	}
	if string(data) != "blocking file" {
		t.Error("blocking file was modified")
	}
}

func TestRecoveryTokenStore_SaveUnsafe_WriteFileError(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("Skipping permission test running as root")
	}
	// Create a read-only directory to prevent file creation
	tmpDir := t.TempDir()
	readOnlyDir := filepath.Join(tmpDir, "readonly")

	if err := os.Mkdir(readOnlyDir, 0755); err != nil {
		t.Fatalf("failed to create readonly dir: %v", err)
	}

	store := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    readOnlyDir,
		stopCleanup: make(chan struct{}),
	}

	// Add a token
	store.tokens[recoveryTokenHash("testtoken")] = &RecoveryToken{
		TokenHash: recoveryTokenHash("testtoken"),
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(time.Hour),
		Used:      false,
	}

	// Make directory read-only after it exists (MkdirAll succeeds, WriteFile fails)
	if err := os.Chmod(readOnlyDir, 0555); err != nil {
		t.Fatalf("failed to make dir readonly: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(readOnlyDir, 0755) // Restore for cleanup
	})

	if err := store.saveUnsafe(); err == nil {
		t.Fatal("saveUnsafe must report persistence failure")
	}

	// Verify no file was created
	tokensFile := filepath.Join(readOnlyDir, "recovery_tokens.json")
	if _, err := os.Stat(tokensFile); err == nil {
		t.Error("tokens file should not exist after write failure")
	}
}

func TestRecoveryTokenStore_SaveUnsafe_RenameError(t *testing.T) {
	t.Parallel()
	// This test ensures rename errors are handled.
	// Creating a rename error is tricky - we'll create a directory at the target path
	tmpDir := t.TempDir()

	// Create a directory at the exact path where recovery_tokens.json should go
	tokensFilePath := filepath.Join(tmpDir, "recovery_tokens.json")
	if err := os.Mkdir(tokensFilePath, 0755); err != nil {
		t.Fatalf("failed to create blocking directory: %v", err)
	}

	store := &RecoveryTokenStore{
		tokens:      make(map[string]*RecoveryToken),
		dataPath:    tmpDir,
		stopCleanup: make(chan struct{}),
	}

	// Add a token
	store.tokens[recoveryTokenHash("testtoken")] = &RecoveryToken{
		TokenHash: recoveryTokenHash("testtoken"),
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(time.Hour),
		Used:      false,
	}

	if err := store.saveUnsafe(); err == nil {
		t.Fatal("saveUnsafe must report rename failure")
	}

	// The blocking directory should still exist (rename failed)
	info, err := os.Stat(tokensFilePath)
	if err != nil {
		t.Fatalf("blocking directory was removed: %v", err)
	}
	if !info.IsDir() {
		t.Error("blocking directory was replaced with a file")
	}
}

// Helper function
func containsTokenSubstring(s, substr string) bool {
	if len(substr) == 0 {
		return true
	}
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestRecoveryTokenStore_StartupRegularInventoryLink(t *testing.T) {
	testAuthInventoryRegularLink(t, "recovery_tokens")
}
