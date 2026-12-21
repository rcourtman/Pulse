package config

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/rcourtman/pulse-go-rewrite/internal/license/entitlements"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeTestEncryptionKey writes a deterministic 32-byte base64-encoded key to .encryption.key.
func writeTestEncryptionKey(t *testing.T, dir string) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	encoded := base64.StdEncoding.EncodeToString(key)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".encryption.key"), []byte(encoded), 0o600))
}

func TestBillingState_IntegrityOnSave(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)

	now := int64(1700000000)
	endsAt := int64(1701209600)
	state := &entitlements.BillingState{
		Capabilities:      []string{"relay", "ai_autofix"},
		SubscriptionState: entitlements.SubStateTrial,
		PlanVersion:       "trial",
		TrialStartedAt:    &now,
		TrialEndsAt:       &endsAt,
	}

	require.NoError(t, store.SaveBillingState("default", state))

	// Verify the integrity field was set on the struct.
	assert.NotEmpty(t, state.Integrity, "integrity should be set on state after save")

	// Verify the integrity field is persisted in the JSON file.
	data, err := os.ReadFile(filepath.Join(dir, "billing.json"))
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	assert.NotEmpty(t, raw["integrity"], "integrity field should be present in billing.json")
}

func TestBillingState_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)

	now := int64(1700000000)
	endsAt := int64(1701209600)
	state := &entitlements.BillingState{
		Capabilities:      []string{"relay", "ai_autofix"},
		SubscriptionState: entitlements.SubStateTrial,
		PlanVersion:       "trial",
		TrialStartedAt:    &now,
		TrialEndsAt:       &endsAt,
	}

	require.NoError(t, store.SaveBillingState("default", state))

	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded)

	assert.Equal(t, entitlements.SubStateTrial, loaded.SubscriptionState)
	assert.ElementsMatch(t, []string{"relay", "ai_autofix"}, loaded.Capabilities)
	assert.Equal(t, now, *loaded.TrialStartedAt)
	assert.Equal(t, endsAt, *loaded.TrialEndsAt)
}

func TestBillingState_InvalidOrgIDsRejected(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store := NewFileBillingStore(dir)

	invalidIDs := []string{
		"",
		".",
		"..",
		"../bad",
		"bad/..",
		"bad/../evil",
		"bad org",
		"bad\torg",
		"bad\norg",
		"bad\\org",
		"bad:org",
		strings.Repeat("a", 65),
	}

	for _, orgID := range invalidIDs {
		err := store.SaveBillingState(orgID, &entitlements.BillingState{})
		require.Error(t, err, "SaveBillingState should reject orgID %q", orgID)

		_, err = store.GetBillingState(orgID)
		require.Error(t, err, "GetBillingState should reject orgID %q", orgID)
	}

	if _, err := os.Stat(filepath.Join(dir, "orgs")); !os.IsNotExist(err) {
		t.Fatalf("unexpected orgs directory state after invalid org IDs: %v", err)
	}
}

func TestBillingState_NonDefaultOrgUsesCanonicalStoragePath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	rawBaseDir := filepath.Join(root, "billing") + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "billing"
	expectedBaseDir := filepath.Clean(rawBaseDir)
	store := NewFileBillingStore("  " + rawBaseDir + "  ")

	state := &entitlements.BillingState{
		Capabilities:      []string{"relay"},
		SubscriptionState: entitlements.SubStateTrial,
	}
	require.NoError(t, store.SaveBillingState("acme.prod-1", state))

	billingPath := filepath.Join(expectedBaseDir, "orgs", "acme.prod-1", "billing.json")
	require.FileExists(t, billingPath)

	loaded, err := store.GetBillingState("acme.prod-1")
	require.NoError(t, err)
	require.NotNil(t, loaded)
	assert.Contains(t, loaded.Capabilities, "relay")
}

func TestBillingState_EncryptsHostedEntitlementSecretsAtRest(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)
	state := &entitlements.BillingState{
		EntitlementJWT:          "lease.jwt.value",
		EntitlementRefreshToken: "etr_test_default",
	}

	require.NoError(t, store.SaveBillingState("default", state))

	rawData, err := os.ReadFile(filepath.Join(dir, "billing.json"))
	require.NoError(t, err)
	assert.False(t, bytes.Contains(rawData, []byte("lease.jwt.value")), "billing.json must not contain the raw entitlement lease JWT")
	assert.False(t, bytes.Contains(rawData, []byte("etr_test_default")), "billing.json must not contain the raw entitlement refresh token")

	var rawState entitlements.BillingState
	require.NoError(t, json.Unmarshal(rawData, &rawState))
	require.NotEmpty(t, rawState.EntitlementJWT)
	assert.NotEqual(t, "lease.jwt.value", rawState.EntitlementJWT)
	require.NotEmpty(t, rawState.EntitlementRefreshToken)
	assert.NotEqual(t, "etr_test_default", rawState.EntitlementRefreshToken)

	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded)
	assert.Equal(t, "lease.jwt.value", loaded.EntitlementJWT)
	assert.Equal(t, "etr_test_default", loaded.EntitlementRefreshToken)
}

func TestBillingState_MigratesPlaintextHostedEntitlementSecretsOnLoad(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	legacy := entitlements.BillingState{
		EntitlementJWT:          "lease.jwt.value",
		EntitlementRefreshToken: "etr_test_default",
	}
	data, err := json.Marshal(legacy)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "billing.json"), data, 0o600))

	store := NewFileBillingStore(dir)
	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded)
	assert.Equal(t, "lease.jwt.value", loaded.EntitlementJWT)
	assert.Equal(t, "etr_test_default", loaded.EntitlementRefreshToken)

	rewritten, err := os.ReadFile(filepath.Join(dir, "billing.json"))
	require.NoError(t, err)
	assert.False(t, bytes.Contains(rewritten, []byte("lease.jwt.value")), "plaintext entitlement lease JWT should be rewritten out of billing.json")
	assert.False(t, bytes.Contains(rewritten, []byte("etr_test_default")), "plaintext refresh token should be rewritten out of billing.json")

	var rawState entitlements.BillingState
	require.NoError(t, json.Unmarshal(rewritten, &rawState))
	require.NotEmpty(t, rawState.EntitlementJWT)
	assert.NotEqual(t, "lease.jwt.value", rawState.EntitlementJWT)
	require.NotEmpty(t, rawState.EntitlementRefreshToken)
	assert.NotEqual(t, "etr_test_default", rawState.EntitlementRefreshToken)
}

func TestBillingState_GetBillingStateResolvesEntitlementLease(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	embeddedBefore := pkglicensing.EmbeddedPublicKey
	pkglicensing.EmbeddedPublicKey = ""
	t.Cleanup(func() { pkglicensing.EmbeddedPublicKey = embeddedBefore })
	t.Setenv(pkglicensing.TrialActivationPublicKeyEnvVar, base64.StdEncoding.EncodeToString(pub))

	store := NewFileBillingStore(dir)
	now := time.Now().UTC()
	trialState := pkglicensing.BuildTrialBillingState(now, []string{"ai_autofix"})
	lease, err := pkglicensing.SignEntitlementLeaseToken(priv, pkglicensing.EntitlementLeaseClaims{
		OrgID:             "default",
		InstanceHost:      "pulse.example.com",
		PlanVersion:       trialState.PlanVersion,
		SubscriptionState: trialState.SubscriptionState,
		Capabilities:      append([]string(nil), trialState.Capabilities...),
		TrialStartedAt:    trialState.TrialStartedAt,
		TrialEndsAt:       trialState.TrialEndsAt,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(time.Unix(*trialState.TrialEndsAt, 0).UTC()),
		},
	})
	require.NoError(t, err)

	state := &entitlements.BillingState{
		EntitlementJWT: lease,
		TrialStartedAt: trialState.TrialStartedAt,
	}
	require.NoError(t, store.SaveBillingState("default", state))

	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded)
	assert.Equal(t, entitlements.SubStateTrial, loaded.SubscriptionState)
	assert.Contains(t, loaded.Capabilities, "ai_autofix")
	require.NotNil(t, loaded.TrialStartedAt)
	assert.Equal(t, *trialState.TrialStartedAt, *loaded.TrialStartedAt)
	require.NotNil(t, loaded.TrialEndsAt)
	assert.Equal(t, *trialState.TrialEndsAt, *loaded.TrialEndsAt)
}

func TestBillingState_TamperDetection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)

	now := int64(1700000000)
	endsAt := int64(1701209600)
	state := &entitlements.BillingState{
		Capabilities:      []string{"relay"},
		SubscriptionState: entitlements.SubStateTrial,
		TrialStartedAt:    &now,
		TrialEndsAt:       &endsAt,
	}

	require.NoError(t, store.SaveBillingState("default", state))

	// Confirm valid state loads.
	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded)

	// Tamper: change trial_ends_at in the JSON file.
	billingPath := filepath.Join(dir, "billing.json")
	data, err := os.ReadFile(billingPath)
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	raw["trial_ends_at"] = float64(1800000000) // tampered value
	tampered, err := json.Marshal(raw)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(billingPath, tampered, 0o600))

	// Tampered state should be treated as nonexistent.
	loaded, err = store.GetBillingState("default")
	require.NoError(t, err)
	assert.Nil(t, loaded, "tampered billing state should be treated as nonexistent")
}

func TestBillingState_TamperDetection_CapabilitiesModified(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)

	now := int64(1700000000)
	endsAt := int64(1701209600)
	state := &entitlements.BillingState{
		Capabilities:      []string{"relay"},
		SubscriptionState: entitlements.SubStateTrial,
		TrialStartedAt:    &now,
		TrialEndsAt:       &endsAt,
	}

	require.NoError(t, store.SaveBillingState("default", state))

	// Tamper: add a capability.
	billingPath := filepath.Join(dir, "billing.json")
	data, err := os.ReadFile(billingPath)
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	raw["capabilities"] = []interface{}{"relay", "ai_autofix", "multi_tenant"}
	tampered, err := json.Marshal(raw)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(billingPath, tampered, 0o600))

	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	assert.Nil(t, loaded, "state with injected capabilities should be treated as nonexistent")
}

func TestBillingState_MigrationFromUnsignedState(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	// Write a billing.json without an integrity field (simulates pre-upgrade state).
	now := int64(1700000000)
	endsAt := int64(1701209600)
	state := entitlements.BillingState{
		Capabilities:      []string{"relay"},
		SubscriptionState: entitlements.SubStateTrial,
		TrialStartedAt:    &now,
		TrialEndsAt:       &endsAt,
	}
	data, err := json.Marshal(state)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "billing.json"), data, 0o600))

	store := NewFileBillingStore(dir)

	// First read should trigger migration and return valid state.
	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded)
	assert.Equal(t, entitlements.SubStateTrial, loaded.SubscriptionState)
	assert.NotEmpty(t, loaded.Integrity, "integrity should be computed during migration")

	// Verify integrity was persisted to file.
	fileData, err := os.ReadFile(filepath.Join(dir, "billing.json"))
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(fileData, &raw))
	assert.NotEmpty(t, raw["integrity"], "integrity should be persisted to billing.json after migration")

	// Subsequent reads should pass verification without re-migration.
	loaded2, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded2)
	assert.Equal(t, loaded.Integrity, loaded2.Integrity)
}

func TestBillingState_NoKeyGracefulDegradation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	// No .encryption.key written — key is missing.

	store := NewFileBillingStore(dir)

	now := int64(1700000000)
	endsAt := int64(1701209600)
	state := &entitlements.BillingState{
		Capabilities:      []string{"relay"},
		SubscriptionState: entitlements.SubStateTrial,
		TrialStartedAt:    &now,
		TrialEndsAt:       &endsAt,
	}

	// Save should succeed without a key (no integrity computed).
	require.NoError(t, store.SaveBillingState("default", state))
	assert.Empty(t, state.Integrity, "integrity should not be set when no key is available")

	// Load should succeed and return the state without integrity checks.
	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded)
	assert.Equal(t, entitlements.SubStateTrial, loaded.SubscriptionState)
	assert.Empty(t, loaded.Integrity)
}

func TestBillingState_SaveCanonicalizesCloudPlanContract(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)
	state := &entitlements.BillingState{
		PlanVersion: "cloud-v1",
		Limits: map[string]int64{
			pkglicensing.MaxMonitoredSystemsLicenseGateKey: 999,
			"max_nodes": 5,
		},
	}

	require.NoError(t, store.SaveBillingState("default", state))

	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded)
	assert.Equal(t, "cloud_starter", loaded.PlanVersion)
	assert.NotContains(t, loaded.Limits, pkglicensing.MaxMonitoredSystemsLicenseGateKey)
	assert.NotContains(t, loaded.Limits, "max_nodes")

	data, err := os.ReadFile(filepath.Join(dir, "billing.json"))
	require.NoError(t, err)

	var raw map[string]any
	require.NoError(t, json.Unmarshal(data, &raw))
	assert.Equal(t, "cloud_starter", raw["plan_version"])
	rawLimits, ok := raw["limits"].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, rawLimits, pkglicensing.MaxMonitoredSystemsLicenseGateKey)
	assert.NotContains(t, rawLimits, "max_nodes")
}

func TestBillingState_GrandfatheredRecurringSelfHostedPlanStaysUncapped(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)
	state := &entitlements.BillingState{
		PlanVersion:       "v5_pro_monthly_grandfathered",
		SubscriptionState: entitlements.SubStateActive,
		Limits: map[string]int64{
			pkglicensing.MaxMonitoredSystemsLicenseGateKey: 10,
			"max_guests": 5,
			"max_nodes":  99,
		},
	}

	require.NoError(t, store.SaveBillingState("default", state))

	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded)
	assert.Equal(t, "v5_pro_monthly_grandfathered", loaded.PlanVersion)
	assert.NotContains(t, loaded.Limits, pkglicensing.MaxMonitoredSystemsLicenseGateKey)
	assert.NotContains(t, loaded.Limits, "max_guests")
	assert.NotContains(t, loaded.Limits, "max_nodes")

	data, err := os.ReadFile(filepath.Join(dir, "billing.json"))
	require.NoError(t, err)

	var raw map[string]any
	require.NoError(t, json.Unmarshal(data, &raw))
	rawLimits, ok := raw["limits"].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, rawLimits, pkglicensing.MaxMonitoredSystemsLicenseGateKey)
	assert.NotContains(t, rawLimits, "max_guests")
	assert.NotContains(t, rawLimits, "max_nodes")
}

func TestBillingState_CapabilityOrderIndependent(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)

	now := int64(1700000000)
	endsAt := int64(1701209600)

	// Save with capabilities in one order.
	state := &entitlements.BillingState{
		Capabilities:      []string{"relay", "ai_autofix", "multi_tenant"},
		SubscriptionState: entitlements.SubStateTrial,
		TrialStartedAt:    &now,
		TrialEndsAt:       &endsAt,
	}
	require.NoError(t, store.SaveBillingState("default", state))
	hmac1 := state.Integrity

	// Save with capabilities in reverse order — HMAC should be identical.
	state2 := &entitlements.BillingState{
		Capabilities:      []string{"multi_tenant", "ai_autofix", "relay"},
		SubscriptionState: entitlements.SubStateTrial,
		TrialStartedAt:    &now,
		TrialEndsAt:       &endsAt,
	}
	require.NoError(t, store.SaveBillingState("default", state2))

	assert.Equal(t, hmac1, state2.Integrity, "HMAC should be independent of capability ordering")
}

func TestBillingState_AllFieldsSurviveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)

	now := int64(1700000000)
	endsAt := int64(1701209600)
	extendedAt := int64(1700500000)

	state := &entitlements.BillingState{
		Capabilities:         []string{"relay", "ai_autofix"},
		Limits:               map[string]int64{pkglicensing.MaxMonitoredSystemsLicenseGateKey: 50, "max_hosts": 100},
		MetersEnabled:        []string{"active_agents", "api_calls"},
		PlanVersion:          "pro-v2",
		SubscriptionState:    entitlements.SubStateActive,
		TrialStartedAt:       &now,
		TrialEndsAt:          &endsAt,
		TrialExtendedAt:      &extendedAt,
		StripeCustomerID:     "cus_123",
		StripeSubscriptionID: "sub_456",
		StripePriceID:        "price_789",
	}

	require.NoError(t, store.SaveBillingState("default", state))
	assert.NotEmpty(t, state.Integrity, "integrity should be set after save")

	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded)

	// Every field must survive save → reload → HMAC verify.
	assert.ElementsMatch(t, []string{"relay", "ai_autofix"}, loaded.Capabilities)
	assert.Equal(t, map[string]int64{"max_hosts": 100}, loaded.Limits)
	assert.ElementsMatch(t, []string{"active_agents", "api_calls"}, loaded.MetersEnabled)
	assert.Equal(t, "pro-v2", loaded.PlanVersion)
	assert.Equal(t, entitlements.SubStateActive, loaded.SubscriptionState)
	assert.Equal(t, now, *loaded.TrialStartedAt)
	assert.Equal(t, endsAt, *loaded.TrialEndsAt)
	assert.Equal(t, extendedAt, *loaded.TrialExtendedAt)
	assert.Equal(t, "cus_123", loaded.StripeCustomerID)
	assert.Equal(t, "sub_456", loaded.StripeSubscriptionID)
	assert.Equal(t, "price_789", loaded.StripePriceID)
	assert.Equal(t, state.Integrity, loaded.Integrity)
}

func TestBillingState_LegacyHMACMigration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)

	now := int64(1700000000)
	endsAt := int64(1701209600)

	state := &entitlements.BillingState{
		Capabilities:      []string{"relay"},
		Limits:            map[string]int64{pkglicensing.MaxMonitoredSystemsLicenseGateKey: 10},
		PlanVersion:       "trial",
		SubscriptionState: entitlements.SubStateTrial,
		TrialStartedAt:    &now,
		TrialEndsAt:       &endsAt,
	}

	// Compute a legacy HMAC (without Limits in payload) and write directly to disk.
	hmacKey, err := store.loadHMACKey()
	require.NoError(t, err)
	state.Integrity = billingIntegrityLegacy(state, hmacKey)

	data, err := json.Marshal(state)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "billing.json"), data, 0o600))

	// Load should succeed: legacy HMAC is recognized and auto-migrated.
	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded, "state with legacy HMAC should not be treated as tampered")
	assert.Equal(t, entitlements.SubStateTrial, loaded.SubscriptionState)

	// Verify the HMAC was re-signed with the new format.
	newHMAC := billingIntegrity(loaded, hmacKey)
	assert.Equal(t, newHMAC, loaded.Integrity, "HMAC should be migrated to new format")
}

func TestBillingState_OverflowGrantedAtIncludedInHMAC(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)

	now := int64(1700000000)
	state := &entitlements.BillingState{
		Capabilities:      []string{},
		SubscriptionState: entitlements.SubStateTrial,
		PlanVersion:       "trial",
		OverflowGrantedAt: &now,
	}

	require.NoError(t, store.SaveBillingState("default", state))

	// Tamper: change overflow_granted_at in the JSON file.
	billingPath := filepath.Join(dir, "billing.json")
	fileData, err := os.ReadFile(billingPath)
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(fileData, &raw))
	raw["overflow_granted_at"] = float64(1600000000) // backdated to extend overflow window
	tampered, err := json.Marshal(raw)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(billingPath, tampered, 0o600))

	// Tampered overflow_granted_at should be detected.
	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	assert.Nil(t, loaded, "state with tampered overflow_granted_at should be treated as nonexistent")
}

func TestBillingState_OverflowSurvivesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)

	now := int64(1700000000)
	state := &entitlements.BillingState{
		Capabilities:      []string{"relay"},
		SubscriptionState: entitlements.SubStateTrial,
		PlanVersion:       "trial",
		OverflowGrantedAt: &now,
	}

	require.NoError(t, store.SaveBillingState("default", state))

	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	require.NotNil(t, loaded)
	require.NotNil(t, loaded.OverflowGrantedAt, "OverflowGrantedAt should survive round trip")
	assert.Equal(t, now, *loaded.OverflowGrantedAt)
}

func TestBillingState_LimitsIncludedInHMAC(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), ".encryption.key"))
	writeTestEncryptionKey(t, dir)

	store := NewFileBillingStore(dir)

	now := int64(1700000000)
	endsAt := int64(1701209600)

	state := &entitlements.BillingState{
		Capabilities:      []string{"relay"},
		Limits:            map[string]int64{pkglicensing.MaxMonitoredSystemsLicenseGateKey: 10},
		PlanVersion:       "trial",
		SubscriptionState: entitlements.SubStateTrial,
		TrialStartedAt:    &now,
		TrialEndsAt:       &endsAt,
	}

	require.NoError(t, store.SaveBillingState("default", state))

	// Tamper: change limits in the JSON file.
	billingPath := filepath.Join(dir, "billing.json")
	fileData, err := os.ReadFile(billingPath)
	require.NoError(t, err)

	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(fileData, &raw))
	raw["limits"] = map[string]interface{}{pkglicensing.MaxMonitoredSystemsLicenseGateKey: float64(9999)}
	tampered, err := json.Marshal(raw)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(billingPath, tampered, 0o600))

	// Tampered limits should be detected.
	loaded, err := store.GetBillingState("default")
	require.NoError(t, err)
	assert.Nil(t, loaded, "state with tampered limits should be treated as nonexistent")
}
