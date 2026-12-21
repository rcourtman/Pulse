package audit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestConsoleLogger_Log(t *testing.T) {
	t.Parallel()
	logger := NewConsoleLogger()

	event := Event{
		ID:        "test-id-123",
		Timestamp: time.Now(),
		EventType: "login",
		User:      "testuser",
		IP:        "192.168.1.100",
		Path:      "/api/login",
		Success:   true,
		Details:   "Basic auth login",
	}

	err := logger.Record(event)
	if err != nil {
		t.Errorf("ConsoleLogger.Log() returned error: %v", err)
	}
}

func TestConsoleLogger_Log_Failed(t *testing.T) {
	t.Parallel()
	logger := NewConsoleLogger()

	event := Event{
		ID:        "test-id-456",
		Timestamp: time.Now(),
		EventType: "login",
		User:      "baduser",
		IP:        "10.0.0.5",
		Path:      "/api/login",
		Success:   false,
		Details:   "Invalid credentials",
	}

	err := logger.Record(event)
	if err != nil {
		t.Errorf("ConsoleLogger.Log() returned error: %v", err)
	}
}

func TestConsoleLogger_Query(t *testing.T) {
	t.Parallel()
	logger := NewConsoleLogger()

	events, err := logger.Query(QueryFilter{})
	if err != nil {
		t.Errorf("ConsoleLogger.Query() returned error: %v", err)
	}

	if len(events) != 0 {
		t.Errorf("ConsoleLogger.Query() should return empty slice, got %d events", len(events))
	}
}

func TestConsoleLogger_Count(t *testing.T) {
	t.Parallel()
	logger := NewConsoleLogger()

	count, err := logger.Count(QueryFilter{})
	if err != nil {
		t.Errorf("ConsoleLogger.Count() returned error: %v", err)
	}

	if count != 0 {
		t.Errorf("ConsoleLogger.Count() should return 0, got %d", count)
	}
}

func TestConsoleLogger_Close(t *testing.T) {
	t.Parallel()
	logger := NewConsoleLogger()

	err := logger.Close()
	if err != nil {
		t.Errorf("ConsoleLogger.Close() returned error: %v", err)
	}
}

func TestConsoleLogger_Webhooks(t *testing.T) {
	t.Parallel()
	logger := NewConsoleLogger()

	if urls := logger.GetWebhookURLs(); len(urls) != 0 {
		t.Fatalf("expected no webhook URLs, got %v", urls)
	}

	if err := logger.UpdateWebhookURLs([]string{"https://example.com"}); err != nil {
		t.Fatalf("UpdateWebhookURLs returned error: %v", err)
	}
}

func TestAppendRealtimeAuditDetailFields(t *testing.T) {
	t.Parallel()
	const details = "Authorization header token=top-secret"

	sum := sha256.Sum256([]byte(details))
	expected := hex.EncodeToString(sum[:])
	var buf bytes.Buffer
	logger := appendRealtimeAuditDetailFields(zerolog.New(&buf).With(), details).Logger()
	logger.Info().Str("check", "value").Msg("audit")

	var payload map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if _, ok := payload["details"]; ok {
		t.Fatalf("expected raw details to be omitted, got %v", payload["details"])
	}
	if payload["details_redacted"] != true {
		t.Fatalf("expected details_redacted=true, got %v", payload["details_redacted"])
	}
	if payload["details_sha256"] != expected {
		t.Fatalf("details_sha256=%v, want %s", payload["details_sha256"], expected)
	}
}

func TestAppendRealtimeAuditIdentityFieldsOmitsRawIdentity(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	event := Event{User: "alice@example.com", IP: "192.0.2.10", Path: "/api/login"}
	logger := appendRealtimeAuditIdentityFields(zerolog.New(&buf).With(), event).Logger()
	logger.Info().Msg("audit")

	output := buf.String()
	if strings.Contains(output, event.User) || strings.Contains(output, event.IP) {
		t.Fatalf("realtime audit output exposed raw identity: %s", output)
	}
	if !strings.Contains(output, `"user_present":true`) || !strings.Contains(output, `"ip_present":true`) {
		t.Fatalf("realtime audit output omitted presence markers: %s", output)
	}
}

func TestSetLogger_GetLogger(t *testing.T) {
	loggerMu.RLock()
	origLogger := globalLogger
	loggerMu.RUnlock()
	t.Cleanup(func() {
		SetLogger(origLogger)
	})

	// Create a custom logger for testing
	customLogger := NewConsoleLogger()

	SetLogger(customLogger)

	got := GetLogger()
	if got != customLogger {
		t.Error("GetLogger() did not return the logger set by SetLogger()")
	}
}

func TestGetLogger_DefaultsToConsole(t *testing.T) {
	// Reset global state for this test
	loggerMu.Lock()
	origLogger := globalLogger
	globalLogger = nil
	loggerOnce = sync.Once{}
	loggerMu.Unlock()
	t.Cleanup(func() {
		loggerMu.Lock()
		globalLogger = origLogger
		loggerOnce = sync.Once{}
		loggerMu.Unlock()
	})

	logger := GetLogger()
	if logger == nil {
		t.Error("GetLogger() returned nil")
	}

	_, ok := logger.(*ConsoleLogger)
	if !ok {
		t.Error("GetLogger() should return ConsoleLogger by default")
	}
}
