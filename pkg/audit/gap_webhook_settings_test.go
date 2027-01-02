package audit

import (
	"reflect"
	"testing"
)

// Webhook addresses must come back exactly as saved. A comma is valid in an
// address, and splitting on it would send audit events to a wrong address.
func TestAuditWebhookAddressesSurviveRestart(t *testing.T) {
	for name, urls := range map[string][]string{
		"plain":       {"https://hooks.example.com/a", "https://hooks.example.com/b"},
		"with commas": {"https://hooks.example.com/a?tags=audit,pulse", "https://hooks.example.com/b"},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := t.TempDir()
			logger := openGapAudit(t, SQLiteLoggerConfig{DataDir: dataDir})
			if err := logger.UpdateWebhookURLs(urls); err != nil {
				t.Fatal(err)
			}
			if err := logger.Close(); err != nil {
				t.Fatal(err)
			}
			reopened := openGapAudit(t, SQLiteLoggerConfig{DataDir: dataDir})
			if got := reopened.GetWebhookURLs(); !reflect.DeepEqual(got, urls) {
				t.Fatalf("addresses after restart = %q, want %q", got, urls)
			}
		})
	}
}

// Installs that saved their addresses before this format keep them.
func TestAuditWebhookAddressesFromOlderVersionsLoad(t *testing.T) {
	dataDir := t.TempDir()
	logger := openGapAudit(t, SQLiteLoggerConfig{DataDir: dataDir})
	if _, err := logger.db.Exec(`INSERT INTO audit_config (key, value, updated_at)
		VALUES ('webhook_urls', 'https://a.example.com/x,https://b.example.com/y', 0)`); err != nil {
		t.Fatal(err)
	}
	if err := logger.Close(); err != nil {
		t.Fatal(err)
	}
	want := []string{"https://a.example.com/x", "https://b.example.com/y"}
	if got := openGapAudit(t, SQLiteLoggerConfig{DataDir: dataDir}).GetWebhookURLs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("addresses = %q, want %q", got, want)
	}
}
