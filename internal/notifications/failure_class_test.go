package notifications

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/textproto"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

func TestClassFromHTTPStatus(t *testing.T) {
	t.Parallel()
	cases := map[int]NotificationFailureClass{
		401: NotificationFailureAuthentication,
		403: NotificationFailureAuthentication,
		407: NotificationFailureAuthentication,
		402: NotificationFailureConfiguration,
		408: NotificationFailureConnectivity,
		421: NotificationFailureConnectivity,
		423: NotificationFailureServerError,
		425: NotificationFailureServerError,
		429: NotificationFailureRateLimited,
		400: NotificationFailureRejected,
		404: NotificationFailureRejected,
		413: NotificationFailureRejected,
		422: NotificationFailureRejected,
		500: NotificationFailureServerError,
		502: NotificationFailureServerError,
		503: NotificationFailureServerError,
		200: NotificationFailureUnknown,
	}
	for status, want := range cases {
		if got := ClassFromHTTPStatus(status); got != want {
			t.Errorf("ClassFromHTTPStatus(%d) = %q, want %q", status, got, want)
		}
	}
}

func TestHTTPStatusFromErrorAndPayloadRejectionClassification(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		err            error
		wantStatus     int
		wantHasStatus  bool
		wantPayloadRej bool
	}{
		{
			name:           "HTTP 400 payload rejection",
			err:            FailfWithClassAndHTTPStatus(ClassFromHTTPStatus(400), 400, 0, "webhook returned HTTP 400"),
			wantStatus:     400,
			wantHasStatus:  true,
			wantPayloadRej: true,
		},
		{
			name:           "wrapped HTTP 413 payload rejection",
			err:            fmt.Errorf("ntfy %w", FailfWithClassAndHTTPStatus(ClassFromHTTPStatus(413), 413, 0, "webhook returned HTTP 413")),
			wantStatus:     413,
			wantHasStatus:  true,
			wantPayloadRej: true,
		},
		{
			name:           "HTTP 422 payload rejection",
			err:            FailWithClassAndHTTPStatus(ClassFromHTTPStatus(422), 422, 0, errors.New("unprocessable")),
			wantStatus:     422,
			wantHasStatus:  true,
			wantPayloadRej: true,
		},
		{
			name:           "HTTP 404 endpoint rejection does not split",
			err:            FailfWithClassAndHTTPStatus(ClassFromHTTPStatus(404), 404, 0, "webhook returned HTTP 404"),
			wantStatus:     404,
			wantHasStatus:  true,
			wantPayloadRej: false,
		},
		{
			name:           "HTTP 405 method rejection does not split",
			err:            FailfWithClassAndHTTPStatus(ClassFromHTTPStatus(405), 405, 0, "webhook returned HTTP 405"),
			wantStatus:     405,
			wantHasStatus:  true,
			wantPayloadRej: false,
		},
		{
			name:           "HTTP 410 gone does not split",
			err:            FailfWithClassAndHTTPStatus(ClassFromHTTPStatus(410), 410, 0, "webhook returned HTTP 410"),
			wantStatus:     410,
			wantHasStatus:  true,
			wantPayloadRej: false,
		},
		{
			name:           "HTTP 401 auth error does not split",
			err:            FailfWithClassAndHTTPStatus(ClassFromHTTPStatus(401), 401, 0, "webhook returned HTTP 401"),
			wantStatus:     401,
			wantHasStatus:  true,
			wantPayloadRej: false,
		},
		{
			name:           "HTTP 500 server error does not split",
			err:            FailfWithClassAndHTTPStatus(ClassFromHTTPStatus(500), 500, 0, "webhook returned HTTP 500"),
			wantStatus:     500,
			wantHasStatus:  true,
			wantPayloadRej: false,
		},
		{
			name:           "unstructured rejection prose without HTTP status does not split",
			err:            FailfWithClass(NotificationFailureRejected, "webhook returned HTTP 400"),
			wantStatus:     0,
			wantHasStatus:  false,
			wantPayloadRej: false,
		},
		{
			name:           "local configuration failure does not split",
			err:            FailWithClass(NotificationFailureConfiguration, errors.New("template produced invalid JSON")),
			wantStatus:     0,
			wantHasStatus:  false,
			wantPayloadRej: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, ok := HTTPStatusFromError(tc.err)
			if status != tc.wantStatus || ok != tc.wantHasStatus {
				t.Fatalf("HTTPStatusFromError() = (%d, %v), want (%d, %v)", status, ok, tc.wantStatus, tc.wantHasStatus)
			}
			if got := isWebhookPayloadRejectionError(tc.err); got != tc.wantPayloadRej {
				t.Fatalf("isWebhookPayloadRejectionError() = %v, want %v", got, tc.wantPayloadRej)
			}
		})
	}
}

func TestClassFromSMTPCode(t *testing.T) {
	t.Parallel()
	// SMTP 5xx is a refusal, not a server fault: only the transient 4xx range
	// means the destination broke.
	cases := map[int]NotificationFailureClass{
		421: NotificationFailureServerError,
		450: NotificationFailureServerError,
		451: NotificationFailureServerError,
		452: NotificationFailureServerError,
		530: NotificationFailureAuthentication,
		535: NotificationFailureAuthentication,
		538: NotificationFailureAuthentication,
		500: NotificationFailureConfiguration,
		501: NotificationFailureConfiguration,
		503: NotificationFailureConfiguration,
		550: NotificationFailureRejected,
		552: NotificationFailureRejected,
		554: NotificationFailureRejected,
		250: NotificationFailureUnknown,
	}
	for code, want := range cases {
		if got := ClassFromSMTPCode(code); got != want {
			t.Errorf("ClassFromSMTPCode(%d) = %q, want %q", code, got, want)
		}
	}
}

// A destination controls its own response body. It must not be able to choose
// the reason code Pulse records and shows the operator.
func TestClassifyNotificationFailureError_ResponseBodyCannotSteerClass(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		status int
		body   string
		want   NotificationFailureClass
	}{
		{"server error body claiming rate limit", 500, `{"error":"rate limit exceeded"}`, NotificationFailureServerError},
		{"server error body claiming unauthorized", 503, `unauthorized`, NotificationFailureServerError},
		{"rejection body mentioning certificate", 404, `no certificate route found`, NotificationFailureRejected},
		{"rejection body mentioning connection refused", 400, `upstream connection refused`, NotificationFailureRejected},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := FailfWithClass(
				ClassFromHTTPStatus(tc.status),
				"webhook returned HTTP %d: %s", tc.status, tc.body,
			)
			if got := ClassifyNotificationFailureError(err); got != tc.want {
				t.Errorf("class = %q, want %q", got, tc.want)
			}
			// The prose classifier is the one that gets this wrong; that is
			// precisely why the declared class has to win.
			if prose := ClassifyNotificationFailure(err.Error()); prose == tc.want {
				t.Logf("prose classifier happened to agree for %q", tc.name)
			}
		})
	}
}

func TestClassifyNotificationFailureError_DeclaredClassSurvivesWrapping(t *testing.T) {
	t.Parallel()
	base := FailWithClass(NotificationFailureConfiguration, errors.New("no Apprise targets configured for CLI delivery"))
	wrapped := fmt.Errorf("apprise CLI send failed: %w", base)
	if got := ClassifyNotificationFailureError(wrapped); got != NotificationFailureConfiguration {
		t.Fatalf("class = %q, want %q", got, NotificationFailureConfiguration)
	}
}

func TestClassifyNotificationFailureError_SMTPReplyCode(t *testing.T) {
	t.Parallel()
	// net/smtp surfaces the server's reply as *textproto.Error. Before this
	// path existed every one of these landed in the unknown bucket.
	cases := []struct {
		code int
		msg  string
		want NotificationFailureClass
	}{
		{550, "5.7.1 Relay access denied", NotificationFailureRejected},
		{535, "5.7.8 Authentication credentials invalid", NotificationFailureAuthentication},
		{451, "4.3.0 Temporary local problem", NotificationFailureServerError},
		{501, "5.5.4 Syntax error in parameters", NotificationFailureConfiguration},
	}
	for _, tc := range cases {
		err := fmt.Errorf("failed to send email: %w", &textproto.Error{Code: tc.code, Msg: tc.msg})
		if got := ClassifyNotificationFailureError(err); got != tc.want {
			t.Errorf("SMTP %d: class = %q, want %q", tc.code, got, tc.want)
		}
	}
}

func TestClassifyNotificationFailureError_StructuralNetworkErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want NotificationFailureClass
	}{
		{
			name: "dns failure",
			err:  fmt.Errorf("post webhook: %w", &net.DNSError{Err: "server misbehaving", Name: "hooks.example"}),
			want: NotificationFailureConnectivity,
		},
		{
			name: "context deadline",
			err:  fmt.Errorf("post webhook: %w", context.DeadlineExceeded),
			want: NotificationFailureConnectivity,
		},
		{
			name: "unknown certificate authority",
			err:  fmt.Errorf("post webhook: %w", x509.UnknownAuthorityError{}),
			want: NotificationFailureTLS,
		},
		{
			name: "certificate hostname mismatch",
			err:  fmt.Errorf("post webhook: %w", x509.HostnameError{Host: "hooks.example"}),
			want: NotificationFailureTLS,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyNotificationFailureError(tc.err); got != tc.want {
				t.Errorf("class = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClassifyNotificationFailureError_FallsBackToProse(t *testing.T) {
	t.Parallel()
	err := errors.New("webhook returned HTTP 429 Too Many Requests")
	if got := ClassifyNotificationFailureError(err); got != NotificationFailureRateLimited {
		t.Fatalf("class = %q, want %q", got, NotificationFailureRateLimited)
	}
}

func TestClassifyNotificationFailureError_NilIsUnknown(t *testing.T) {
	t.Parallel()
	if got := ClassifyNotificationFailureError(nil); got != NotificationFailureUnknown {
		t.Fatalf("class = %q, want %q", got, NotificationFailureUnknown)
	}
}

func TestFailWithClassPreservesMessageAndUnwrap(t *testing.T) {
	t.Parallel()
	cause := errors.New("dial tcp 10.0.0.1:465: connect: connection refused")
	err := FailWithClass(NotificationFailureConnectivity, cause)
	if err.Error() != cause.Error() {
		t.Errorf("Error() = %q, want %q", err.Error(), cause.Error())
	}
	if !errors.Is(err, cause) {
		t.Error("wrapped error does not unwrap to its cause")
	}
	if FailWithClass(NotificationFailureConnectivity, nil) != nil {
		t.Error("FailWithClass(nil) should be nil")
	}
}

// The declared class has to survive all the way into the audit row that feeds
// both the operator's delivery health card and the telemetry counters.
func TestRecordAuditErrorPersistsDeclaredClass(t *testing.T) {
	t.Parallel()
	nq, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("NewNotificationQueue: %v", err)
	}
	defer func() { _ = nq.Stop() }()

	now := time.Now().UTC()
	entries := []*QueuedNotification{
		{ID: "body-says-rate-limit", Type: "webhook", Status: QueueStatusDLQ, Attempts: 3, Config: []byte(`{}`), CreatedAt: now},
		{ID: "smtp-refusal", Type: "email", Status: QueueStatusDLQ, Attempts: 3, Config: []byte(`{}`), CreatedAt: now},
	}
	for _, entry := range entries {
		status := entry.Status
		entry.Status = QueueStatusPending
		if err := nq.Enqueue(entry); err != nil {
			t.Fatalf("enqueue %s: %v", entry.ID, err)
		}
		entry.Status = status
	}

	// A 500 whose body says "rate limit" is a server error, not rate limiting.
	bodySteered := FailfWithClass(
		ClassFromHTTPStatus(500),
		"webhook returned HTTP %d: %s", 500, `{"error":"rate limit exceeded"}`,
	)
	if err := nq.RecordAuditError(entries[0], false, bodySteered); err != nil {
		t.Fatalf("record body-steered audit: %v", err)
	}
	smtpRefusal := fmt.Errorf("failed to send email: %w", &textproto.Error{Code: 550, Msg: "5.7.1 Relay access denied"})
	if err := nq.RecordAuditError(entries[1], false, smtpRefusal); err != nil {
		t.Fatalf("record smtp audit: %v", err)
	}

	stats, err := nq.GetTelemetryStats(now.Add(-time.Hour))
	if err != nil {
		t.Fatalf("GetTelemetryStats: %v", err)
	}
	if stats.Failures != 2 {
		t.Fatalf("failures = %d, want 2", stats.Failures)
	}
	if stats.FailureClasses.ServerError != 1 {
		t.Errorf("server_error = %d, want 1", stats.FailureClasses.ServerError)
	}
	if stats.FailureClasses.Rejected != 1 {
		t.Errorf("rejected = %d, want 1 (SMTP 550 is a refusal)", stats.FailureClasses.Rejected)
	}
	if stats.FailureClasses.RateLimited != 0 {
		t.Errorf("rate_limited = %d, want 0: the response body must not set the class", stats.FailureClasses.RateLimited)
	}
	if stats.FailureClasses.Unknown != 0 {
		t.Errorf("unknown = %d, want 0", stats.FailureClasses.Unknown)
	}
}

func TestFailureClassRetryable(t *testing.T) {
	t.Parallel()
	cases := map[NotificationFailureClass]bool{
		NotificationFailureAuthentication: false,
		NotificationFailureConfiguration:  false,
		NotificationFailureRejected:       false,
		NotificationFailureTLS:            false,
		NotificationFailureConnectivity:   true,
		NotificationFailureRateLimited:    true,
		NotificationFailureServerError:    true,
		NotificationFailureUnknown:        true,
		NotificationFailureClass(""):      true,
	}
	for class, want := range cases {
		if got := class.Retryable(); got != want {
			t.Errorf("%q.Retryable() = %v, want %v", class, got, want)
		}
	}
}

// A deterministic failure must dead-letter on the first attempt rather than
// spend the whole ladder re-asking a question that already has an answer.
func TestProcessNotificationDeadLettersDeterministicFailureImmediately(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		sendErr       error
		wantStatus    NotificationQueueStatus
		wantCallCount int
	}{
		{
			name:          "authentication does not retry",
			sendErr:       FailWithClass(NotificationFailureAuthentication, errors.New("smtp 535 authentication failed")),
			wantStatus:    QueueStatusDLQ,
			wantCallCount: 1,
		},
		{
			name:          "configuration does not retry",
			sendErr:       FailWithClass(NotificationFailureConfiguration, errors.New("no Apprise targets configured for CLI delivery")),
			wantStatus:    QueueStatusDLQ,
			wantCallCount: 1,
		},
		{
			name:          "rejection does not retry",
			sendErr:       FailfWithClass(ClassFromHTTPStatus(422), "webhook returned HTTP 422: unprocessable"),
			wantStatus:    QueueStatusDLQ,
			wantCallCount: 1,
		},
		{
			name:          "tls does not retry",
			sendErr:       FailWithClass(NotificationFailureTLS, x509.UnknownAuthorityError{}),
			wantStatus:    QueueStatusDLQ,
			wantCallCount: 1,
		},
		{
			name:          "connectivity still retries",
			sendErr:       FailWithClass(NotificationFailureConnectivity, errors.New("dial tcp: connection refused")),
			wantStatus:    QueueStatusPending,
			wantCallCount: 1,
		},
		{
			name:          "server error still retries",
			sendErr:       FailfWithClass(ClassFromHTTPStatus(503), "webhook returned HTTP 503: unavailable"),
			wantStatus:    QueueStatusPending,
			wantCallCount: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			nq, err := NewNotificationQueue(t.TempDir())
			if err != nil {
				t.Fatalf("NewNotificationQueue: %v", err)
			}
			defer func() { _ = nq.Stop() }()

			futureRetry := time.Now().Add(time.Hour)
			notif := &QueuedNotification{
				ID:          "deterministic-failure",
				Type:        "webhook",
				Status:      QueueStatusPending,
				MaxAttempts: 3,
				Config:      []byte(`{}`),
				NextRetryAt: &futureRetry,
			}
			if err := nq.Enqueue(notif); err != nil {
				t.Fatalf("enqueue: %v", err)
			}

			calls := 0
			nq.SetProcessor(func(*QueuedNotification) error {
				calls++
				return tc.sendErr
			})

			nq.processNotification(notif)

			if calls != tc.wantCallCount {
				t.Errorf("processor calls = %d, want %d", calls, tc.wantCallCount)
			}

			if notif.Status != tc.wantStatus {
				t.Errorf("status = %q, want %q", notif.Status, tc.wantStatus)
			}
			if notif.Attempts != 1 {
				t.Errorf("attempts = %d, want 1 (one delivery attempt was made)", notif.Attempts)
			}

			stats, err := nq.GetQueueStats()
			if err != nil {
				t.Fatalf("GetQueueStats: %v", err)
			}
			if stats[string(tc.wantStatus)] != 1 {
				t.Errorf("persisted queue stats = %#v, want one row in %q", stats, tc.wantStatus)
			}
		})
	}
}

func TestDeterministicWebhookAndLocalConfigurationErrorsClassifyAsConfiguration(t *testing.T) {
	t.Parallel()
	n := &NotificationManager{}

	t.Run("validateWebhookURL policy blocks are non-retryable configuration", func(t *testing.T) {
		for _, raw := range []string{
			"",
			"ftp://hooks.example.test/notify",
			"https://user:pass@hooks.example.test/notify",
			"https://",
			"http://0.0.0.0/notify",
			"http://127.0.0.1/notify",
			"http://169.254.169.254/latest/meta-data",
			"http://192.168.1.50/notify",
		} {
			err := n.ValidateWebhookURL(raw)
			if err == nil {
				t.Fatalf("ValidateWebhookURL(%q) = nil, want error", raw)
			}
			if got := ClassifyNotificationFailureError(err); got != NotificationFailureConfiguration {
				t.Errorf("ValidateWebhookURL(%q) class = %q, want %q (err=%v)", raw, got, NotificationFailureConfiguration, err)
			}
			if isRetryableWebhookError(err) {
				t.Errorf("ValidateWebhookURL(%q) should not be retryable (err=%v)", raw, err)
			}
		}
	})

	t.Run("validateWebhookURL DNS lookup error remains retryable connectivity", func(t *testing.T) {
		dnsMgr := &NotificationManager{
			resolveWebhookIPs: func(context.Context, string) ([]net.IP, error) {
				return nil, &net.DNSError{Err: "server misbehaving", Name: "hooks.example.test", IsTemporary: true}
			},
		}
		err := dnsMgr.ValidateWebhookURL("https://hooks.example.test/notify")
		if err == nil {
			t.Fatal("expected DNS lookup error")
		}
		if got := ClassifyNotificationFailureError(err); got != NotificationFailureConnectivity {
			t.Errorf("DNS error class = %q, want %q (err=%v)", got, NotificationFailureConnectivity, err)
		}
		if !isRetryableWebhookError(err) {
			t.Errorf("DNS error should remain retryable (err=%v)", err)
		}
	})

	t.Run("dial-time SSRF private and unspecified IP blocks are non-retryable configuration", func(t *testing.T) {
		client := n.createSecureWebhookClient(2 * time.Second)
		for _, target := range []string{"http://192.168.1.50:8080/hook", "http://0.0.0.0:8080/hook"} {
			req, err := http.NewRequest(http.MethodPost, target, nil)
			if err != nil {
				t.Fatalf("NewRequest(%q): %v", target, err)
			}
			_, err = client.Do(req)
			if err == nil {
				t.Fatalf("client.Do(%q) = nil, want blocked IP error", target)
			}
			if got := ClassifyNotificationFailureError(err); got != NotificationFailureConfiguration {
				t.Errorf("client.Do(%q) class = %q, want %q (err=%v)", target, got, NotificationFailureConfiguration, err)
			}
			if isRetryableWebhookError(err) {
				t.Errorf("client.Do(%q) should not be retryable (err=%v)", target, err)
			}
		}
	})

	t.Run("same-origin redirect limit exhaustion is non-retryable configuration", func(t *testing.T) {
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/loop", http.StatusFound)
		}))
		defer server.Close()

		redirectMgr := &NotificationManager{}
		if err := redirectMgr.UpdateAllowedPrivateCIDRs("127.0.0.1/32"); err != nil {
			t.Fatal(err)
		}
		client := redirectMgr.createSecureWebhookClient(2 * time.Second)
		_, err := client.Get(server.URL + "/loop")
		if err == nil {
			t.Fatal("expected redirect limit error")
		}
		if got := ClassifyNotificationFailureError(err); got != NotificationFailureConfiguration {
			t.Errorf("redirect limit class = %q, want %q (err=%v)", got, NotificationFailureConfiguration, err)
		}
		if isRetryableWebhookError(err) {
			t.Errorf("redirect limit error should not be retryable (err=%v)", err)
		}
	})

	t.Run("renderWebhookURL and extractTelegramChatID errors are non-retryable configuration", func(t *testing.T) {
		urlCases := []string{
			"",
			"{{.Bad",
			"{{.DoesNotExist}}",
			"{{if false}}https://hooks.example.test{{end}}",
			"not-a-url/{{.Node}}",
		}
		for _, tmpl := range urlCases {
			_, err := renderWebhookURL(tmpl, WebhookPayloadData{Node: "pve1"})
			if err == nil {
				t.Fatalf("renderWebhookURL(%q) = nil, want error", tmpl)
			}
			if got := ClassifyNotificationFailureError(err); got != NotificationFailureConfiguration {
				t.Errorf("renderWebhookURL(%q) class = %q, want %q (err=%v)", tmpl, got, NotificationFailureConfiguration, err)
			}
		}

		chatCases := []string{
			"https://api.telegram.org/bot123/sendMessage",
			"https://api.telegram.org/bot123/sendMessage?chat_id=",
			"https://api.telegram.org/bot123/sendMessage?chat_id=@my-channel",
			"https://api.telegram.org/bot123/sendMessage?chat_id=-abc",
		}
		for _, raw := range chatCases {
			_, err := extractTelegramChatID(raw)
			if err == nil {
				t.Fatalf("extractTelegramChatID(%q) = nil, want error", raw)
			}
			if got := ClassifyNotificationFailureError(err); got != NotificationFailureConfiguration {
				t.Errorf("extractTelegramChatID(%q) class = %q, want %q (err=%v)", raw, got, NotificationFailureConfiguration, err)
			}
		}
	})

	t.Run("disabled resolved webhook, telegram budget tag, and CLI exec errors classify as configuration", func(t *testing.T) {
		err := n.sendResolvedWebhook(WebhookConfig{Enabled: false}, []*alerts.Alert{{ID: "a1"}}, time.Now())
		if got := ClassifyNotificationFailureError(err); got != NotificationFailureConfiguration {
			t.Errorf("disabled webhook class = %q, want %q (err=%v)", got, NotificationFailureConfiguration, err)
		}

		_, err = telegramVisibleUnits([]byte(`{"text":"<b unterminated"}`))
		if got := ClassifyNotificationFailureError(err); got != NotificationFailureConfiguration {
			t.Errorf("unterminated telegram tag class = %q, want %q (err=%v)", got, NotificationFailureConfiguration, err)
		}

		for _, execErr := range []error{
			fmt.Errorf("execute apprise CLI: %w", exec.ErrNotFound),
			fmt.Errorf("execute apprise CLI: %w", syscall.EACCES),
		} {
			if got := ClassifyNotificationFailureError(execErr); got != NotificationFailureConfiguration {
				t.Errorf("exec error %v class = %q, want %q", execErr, got, NotificationFailureConfiguration)
			}
		}
	})

	t.Run("sendWebhookWithRetry stops immediately on SSRF private IP block", func(t *testing.T) {
		retryMgr := &NotificationManager{
			webhookRateLimits: make(map[string]*webhookRateLimit),
		}
		webhook := EnhancedWebhookConfig{
			WebhookConfig: WebhookConfig{
				Name:    "lan-webhook",
				URL:     "http://192.168.1.50:8080/hook",
				Enabled: true,
			},
			RetryEnabled: true,
			RetryCount:   3,
		}
		err := retryMgr.sendWebhookWithRetry(webhook, []byte(`{"ok":true}`), "evt-1")
		if err == nil {
			t.Fatal("expected blocked private IP error")
		}
		if got := ClassifyNotificationFailureError(err); got != NotificationFailureConfiguration {
			t.Errorf("class = %q, want %q (err=%v)", got, NotificationFailureConfiguration, err)
		}
		if !errors.Is(err, err) || len(retryMgr.webhookHistory) != 1 || retryMgr.webhookHistory[0].RetryAttempts != 0 {
			t.Errorf("expected single attempt with 0 retries, history=%+v", retryMgr.webhookHistory)
		}
	})
}

func TestClassifyNotificationFailure_StdlibHTTPAndTransportErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		msg  string
		want NotificationFailureClass
	}{
		{"https to http endpoint", "Post \"https://192.168.1.50:8080/hook\": http: server gave HTTP response to HTTPS client", NotificationFailureTLS},
		{"idle connection closed", "Post \"https://hooks.example.test\": http: server closed idle connection", NotificationFailureConnectivity},
		{"http2 connection lost", "Post \"https://hooks.example.test\": http2: client connection lost", NotificationFailureConnectivity},
		{"http2 goaway", "Post \"https://hooks.example.test\": http2: server sent GOAWAY and closed the session", NotificationFailureConnectivity},
		{"closed network connection", "read tcp 10.0.0.2:54321->10.0.0.1:443: use of closed network connection", NotificationFailureConnectivity},
		{"malformed http response", "Post \"http://192.168.1.50:8443/hook\": net/http: malformed HTTP response \"\\x15\\x03\\x01\"", NotificationFailureConnectivity},
		{"unsupported scheme", "Post \"gopher://hooks.example.test\": unsupported protocol scheme \"gopher\"", NotificationFailureConfiguration},
		{"legacy private IP block prose", "blocked private IP: 192.168.1.50", NotificationFailureConfiguration},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyNotificationFailure(tc.msg); got != tc.want {
				t.Errorf("ClassifyNotificationFailure(%q) = %q, want %q", tc.msg, got, tc.want)
			}
		})
	}
}
