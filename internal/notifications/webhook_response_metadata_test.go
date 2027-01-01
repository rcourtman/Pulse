package notifications

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestWebhookResponseMetadataBoundAndSummary(t *testing.T) {
	t.Parallel()
	for _, size := range []int{0, 1, WebhookMaxResponseSize - 1, WebhookMaxResponseSize, WebhookMaxResponseSize + 1000} {
		for _, code := range []int{200, 403} {
			t.Run(fmt.Sprintf("%d/%d", code, size), func(t *testing.T) {
				body := &trackedWebhookResponse{reader: strings.NewReader(strings.Repeat("x", size))}
				result, err := readWebhookResponse(&http.Response{StatusCode: code,
					Header: http.Header{"Retry-After": {"42"}}, Body: body}, "generic")
				wantBytes := int64(min(size, WebhookMaxResponseSize))
				if (err == nil) != (code == 200) || body.read != wantBytes || result.responseBytes != wantBytes ||
					result.responseLimitReached != (size >= WebhookMaxResponseSize) || result.responseIncomplete ||
					result.statusCode != code || result.headers.Get("Retry-After") != "42" {
					t.Fatalf("response metadata/verdict/bound changed: result=%+v err=%v bytes=%d", result, err, body.read)
				}
				wantSummary := ""
				if size > 0 {
					suffix := ""
					if size >= WebhookMaxResponseSize {
						suffix = "; read limit reached"
					}
					wantSummary = fmt.Sprintf("Response body withheld (%d bytes read%s)", wantBytes, suffix)
				}
				if summary := result.responseSummary(); summary != wantSummary {
					t.Errorf("Test summary = %q; want %q", summary, wantSummary)
				}
			})
		}
	}
}

func TestWebhookResponseMetadataIncompleteSummary(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"", webhookResponsePrivateText} {
		body := &trackedWebhookResponse{reader: strings.NewReader(text), cause: io.ErrUnexpectedEOF}
		result, err := readWebhookResponse(&http.Response{StatusCode: 200, Header: make(http.Header), Body: body}, "generic")
		if !errors.Is(err, io.ErrUnexpectedEOF) || !result.responseIncomplete || result.responseBytes != int64(len(text)) ||
			result.responseSummary() != fmt.Sprintf("Response body withheld (%d bytes read; read incomplete)", len(text)) {
			t.Fatalf("incomplete response lost cause or Test summary: result=%+v err=%v", result, err)
		}
	}
}

func TestWebhookShortResponseNeedsACompleteServiceReceipt(t *testing.T) {
	t.Parallel()
	receipt := `{"status":1}`
	for _, tc := range []struct {
		name, service, body string
	}{
		{"partial", "pushover", "{"},
		{"unfinished", "telegram", `{"ok":true,"result":{"message_id":42}`},
		{"no message", "telegram", `{"ok":true,"result":{}}`},
		{"not posted", "telegram", `{"ok":false,"result":{"message_id":7}}`},
		{"duplicate", "telegram", `{"ok":false,"\u006fk":true,"result":{"message_id":1}}`},
		{"conflict", "telegram", `{"ok":true,"result":{"message_id":7},"error_code":400}`},
		{"errors", "pushover", `{"status":1,"errors":["failed"]}`},
		{"rejected", "pushover", `{"status":0}`},
		{"second object", "pushover", receipt + receipt},
		{"oversized prefix", "pushover", receipt + strings.Repeat(" ", webhookVerdictBytes)},
		{"different service", "gotify", receipt},
		{"missing ID", "gotify", `{"id":0}`},
		{"error", "gotify", `{"id":1,"error":"failed"}`},
		{"not a message", "ntfy", `{"event":"keepalive","id":"test"}`},
		{"empty ID", "ntfy", `{"event":"message","id":" "}`},
		{"echo", "slack", `{"text":"ok"}`},
		{"prefix", "slack", "ok but failed"},
		{"no body", "discord", ""},
		{"no contract", "generic", "ok"},
		{"other API", "apprise", `{"success":true}`},
		{"apprise missing error", "apprise", `{"details":[]}`},
		{"apprise missing logs", "apprise", `{"error":null}`},
		{"apprise invalid log", "apprise", `{"error":null,"details":[["INFO"]]}`},
		{"apprise null details", "apprise", `{"error":null,"details":null}`},
		{"apprise failed", "apprise", `{"error":"not delivered","details":[]}`},
		{"apprise duplicate", "apprise", `{"error":"failed","error":null,"details":[]}`},
		{"apprise conflict", "apprise", `{"error":null,"details":[],"success":false}`},
		{"apprise partial", "apprise", `{"error":null,"details":[`},
		{"discord empty message", "discord", `{"id":"321"}`},
		{"discord zero channel", "discord", `{"id":"321","channel_id":"0","webhook_id":"987","author":{"id":"987"},"type":0}`},
		{"discord invalid id", "discord", `{"id":"bad","channel_id":"654","webhook_id":"987","author":{"id":"987"},"type":0}`},
		{"discord conflicting author", "discord", `{"id":"321","channel_id":"654","webhook_id":"986","author":{"id":"987"},"type":0}`},
		{"discord api error", "discord", `{"code":50035,"id":"321","channel_id":"654","webhook_id":"987","author":{"id":"987"},"type":0}`},
		{"discord duplicate", "discord", `{"id":"0","id":"321","channel_id":"654","webhook_id":"987","author":{"id":"987"},"type":0}`},
		{"echo of another service", "generic", `{"id":"321","channel_id":"654","webhook_id":"987","author":{"id":"987"},"type":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &trackedWebhookResponse{reader: strings.NewReader(tc.body), cause: io.ErrUnexpectedEOF}
			result, err := readWebhookResponse(&http.Response{
				StatusCode: http.StatusOK, ContentLength: int64(len(tc.body) + 8), Body: body,
			}, tc.service)
			if !errors.Is(err, io.ErrUnexpectedEOF) || !result.responseIncomplete ||
				result.responseBytes != int64(len(tc.body)) || !ClassifyNotificationFailureError(err).Retryable() {
				t.Fatalf("lost incomplete response: %+v, %v", result, err)
			}
		})
	}
}

func TestWebhookReceiptKeepsStatusAndReadMetadata(t *testing.T) {
	t.Parallel()
	private := fmt.Sprintf(`{"status":1,"request":%q}`, webhookResponsePrivateText)
	n := int64(len(private))
	for _, tc := range []struct {
		name                string
		status              int
		length              int64
		cause               error
		compressed, success bool
	}{
		{"confirmed", 200, n + 8, io.ErrUnexpectedEOF, false, true},
		{"timeout", 200, n + 8, errors.New("timeout"), false, false},
		{"unknown length", 200, -1, io.ErrUnexpectedEOF, false, false},
		{"decompression", 200, n + 8, io.ErrUnexpectedEOF, true, false},
		{"different status", 202, n + 8, io.ErrUnexpectedEOF, false, false},
		{"unauthorized", 401, n + 8, io.ErrUnexpectedEOF, false, false},
		{"rate limited", 429, n + 8, io.ErrUnexpectedEOF, false, false},
		{"unavailable", 503, n + 8, io.ErrUnexpectedEOF, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &trackedWebhookResponse{reader: strings.NewReader(private), cause: tc.cause}
			result, err := readWebhookResponse(&http.Response{
				StatusCode: tc.status, Header: http.Header{"Retry-After": {"27"}},
				ContentLength: tc.length, Body: body, Uncompressed: tc.compressed,
			}, "pushover")
			want := fmt.Sprintf("Response body withheld (%d bytes read; read incomplete)", n)
			if (err == nil) != tc.success || !result.responseIncomplete || result.responseBytes != n ||
				result.statusCode != tc.status || result.responseSummary() != want {
				t.Fatalf("receipt changed response status or metadata: %+v, %v", result, err)
			}
			if err != nil && (!errors.Is(err, tc.cause) || strings.Contains(err.Error(), webhookResponsePrivateText)) {
				t.Fatalf("lost cause or exposed response: %v", err)
			}
			if tc.status >= 400 && ClassifyNotificationFailureError(err) != ClassFromHTTPStatus(tc.status) {
				t.Fatalf("reclassified rejection: %v", err)
			}
			if tc.status == 429 || tc.status == 503 {
				if delay, ok := RetryAfterFromError(err); !ok || delay.Seconds() != 27 {
					t.Fatalf("lost retry hint: %v", delay)
				}
			}
		})
	}
}
