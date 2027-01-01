package notifications

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	strictjson "sigs.k8s.io/json"
)

// maxNotificationRetryAfter bounds destination-supplied Retry-After and
// X-RateLimit-Reset-After hints so a misconfigured or hostile receiver cannot
// defer an alert indefinitely.
const maxNotificationRetryAfter = 15 * time.Minute

// Pushover requires at least five seconds between attempts for the same
// message after a connection failure, a lost reply or a server error.
// https://pushover.net/api#response
func webhookRetryMinimum(service string) time.Duration {
	if service == "pushover" {
		return 5 * time.Second
	}
	return 0
}

func parseNotificationRetryAfterSeconds(raw string) (time.Duration, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, false
	}
	secs, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 {
		return 0, false
	}
	if secs >= maxNotificationRetryAfter.Seconds() {
		return maxNotificationRetryAfter, true
	}
	return time.Duration(math.Ceil(secs)) * time.Second, true
}

// parseNotificationRetryAfter parses bounded retry-delay headers from HTTP
// 429/503 responses without reading or logging any response body or echoing
// raw header text.
func parseNotificationRetryAfter(headers http.Header, statusCode int, now time.Time) (time.Duration, bool) {
	if headers == nil {
		return 0, false
	}
	if statusCode != http.StatusTooManyRequests && statusCode != http.StatusServiceUnavailable {
		return 0, false
	}
	if raw := strings.TrimSpace(headers.Get("Retry-After")); raw != "" {
		if delay, ok := parseNotificationRetryAfterSeconds(raw); ok {
			return delay, true
		}
		if retryAt, err := http.ParseTime(raw); err == nil {
			delay := retryAt.Sub(now)
			if delay > 0 {
				return min(max(delay, time.Second), maxNotificationRetryAfter), true
			}
		}
	}
	if statusCode == http.StatusTooManyRequests {
		if delay, ok := parseNotificationRetryAfterSeconds(headers.Get("X-RateLimit-Reset-After")); ok {
			return delay, true
		}
	}
	return 0, false
}

// Microsoft Teams connectors answer HTTP 200 even when they could not post the
// message, and say so only in the body.
var teamsConnectorFailure = []byte("Webhook message delivery failed with error")

const webhookVerdictBytes = 4 << 10

// A receiver can send the entire application receipt but close before the
// advertised HTTP length. A 200 alone or an echoed request is not a receipt.
func webhookReceiptLimit(service string) int64 {
	switch service {
	case "discord", "telegram", "ntfy", "gotify":
		// These services return the posted message. A long alert with
		// JSON escaping can take tens of KiB, even within service limits.
		return 64 << 10
	case "pushover", "slack", "apprise":
		return webhookVerdictBytes
	}
	return 0
}

func confirmsWebhookSend(service string, body []byte) bool {
	switch service {
	case "slack":
		return bytes.Equal(bytes.TrimSpace(body), []byte("ok"))
	case "apprise":
		// Both notify endpoints return an explicit null error and an array
		// of log entries. The text of a log entry is never a verdict.
		var result struct {
			Error   json.RawMessage `json:"error"`
			Details [][]string      `json:"details"`
		}
		problems, err := strictjson.UnmarshalStrict(body, &result)
		if err != nil || len(problems) != 0 || string(result.Error) != "null" || result.Details == nil {
			return false
		}
		for _, entry := range result.Details {
			if len(entry) != 3 {
				return false
			}
		}
		return true
	case "discord":
		// A webhook that waits for confirmation gets the posted message,
		// including the webhook's own ID as the author.
		var message struct {
			ID        uint64 `json:"id,string"`
			ChannelID uint64 `json:"channel_id,string"`
			WebhookID uint64 `json:"webhook_id,string"`
			Author    struct {
				ID uint64 `json:"id,string"`
			} `json:"author"`
			Code      json.RawMessage `json:"code"`
			Error     json.RawMessage `json:"error"`
			Errors    json.RawMessage `json:"errors"`
			ErrorCode json.RawMessage `json:"error_code"`
		}
		problems, err := strictjson.UnmarshalStrict(body, &message, strictjson.DisallowDuplicateFields)
		return err == nil && len(problems) == 0 && message.ID > 0 && message.ChannelID > 0 &&
			message.WebhookID > 0 && message.WebhookID == message.Author.ID &&
			message.Code == nil && message.Error == nil && message.Errors == nil && message.ErrorCode == nil
	}
	var reply struct {
		Status int  `json:"status"`
		OK     bool `json:"ok"`
		Result struct {
			MessageID int64 `json:"message_id"`
		} `json:"result"`
		Event     string          `json:"event"`
		ID        json.RawMessage `json:"id"`
		Error     json.RawMessage `json:"error"`
		Errors    json.RawMessage `json:"errors"`
		ErrorCode json.RawMessage `json:"error_code"`
	}
	// Permit service-specific metadata but never choose between two
	// conflicting copies of a field. No part of the reply leaves this call.
	problems, err := strictjson.UnmarshalStrict(body, &reply, strictjson.DisallowDuplicateFields)
	if err != nil || len(problems) != 0 || reply.Error != nil || reply.Errors != nil || reply.ErrorCode != nil {
		return false
	}
	switch service {
	case "pushover":
		return reply.Status == 1
	case "telegram":
		return reply.OK && reply.Result.MessageID > 0
	case "ntfy":
		var id string
		return reply.Event == "message" && json.Unmarshal(reply.ID, &id) == nil && strings.TrimSpace(id) != ""
	case "gotify":
		var id int64
		return json.Unmarshal(reply.ID, &id) == nil && id > 0
	}
	return false
}

// Receivers can echo credentials, alert content or arbitrary provider text.
// Keep only bounded byte counts and structured delivery facts, not a copy of
// the body that another caller could put in logs, history or a Test response.
func readWebhookResponse(resp *http.Response, service string) (*webhookHTTPResult, error) {
	result := &webhookHTTPResult{statusCode: resp.StatusCode, headers: resp.Header.Clone()}
	var err error
	body := io.LimitReader(resp.Body, WebhookMaxResponseSize)
	// Other receivers can echo arbitrary alert text in a successful reply.
	// Only the configured connector can give that text a delivery meaning.
	var start bytes.Buffer
	teamsSuccess := (service == "teams" || service == "teams-adaptive") && resp.StatusCode >= 200 && resp.StatusCode < 300
	telegramLimit := service == "telegram" && resp.StatusCode == http.StatusTooManyRequests
	var receiptLimit int64
	if resp.StatusCode == http.StatusOK && resp.ContentLength > 0 &&
		!resp.Uncompressed && resp.Header.Get("Content-Encoding") == "" {
		receiptLimit = webhookReceiptLimit(service)
	}
	limit := receiptLimit
	if teamsSuccess || telegramLimit {
		limit = webhookVerdictBytes
	}
	if limit > 0 {
		result.responseBytes, err = io.CopyN(&start, body, limit)
	}
	if errors.Is(err, io.EOF) {
		err = nil
	} else if err == nil {
		var rest int64
		rest, err = io.Copy(io.Discard, body)
		result.responseBytes += rest
	}
	result.responseLimitReached = result.responseBytes == WebhookMaxResponseSize
	result.responseIncomplete = err != nil
	if receiptLimit > 0 && errors.Is(err, io.ErrUnexpectedEOF) && result.responseBytes < resp.ContentLength &&
		result.responseBytes == int64(start.Len()) && confirmsWebhookSend(service, start.Bytes()) {
		return result, nil
	}
	retryAfter, _ := parseNotificationRetryAfter(result.headers, resp.StatusCode, time.Now())
	// The Bot API can give the flood-control wait in seconds instead of a
	// header. Only trust complete, bounded JSON and never shorten a header wait.
	if telegramLimit && err == nil && result.responseBytes <= webhookVerdictBytes {
		var reply struct {
			Parameters struct {
				RetryAfter int64 `json:"retry_after"`
			} `json:"parameters"`
		}
		if json.Unmarshal(start.Bytes(), &reply) == nil && reply.Parameters.RetryAfter > 0 {
			seconds := min(reply.Parameters.RetryAfter, int64(maxNotificationRetryAfter/time.Second))
			retryAfter = max(retryAfter, time.Duration(seconds)*time.Second)
		}
	}
	if err != nil {
		// Preserve identity and classification before hiding the error prose.
		// A body-read error can itself contain the receiver's private text.
		class := ClassifyNotificationFailureError(err)
		httpStatus := 0
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			class = ClassFromHTTPStatus(resp.StatusCode)
			httpStatus = resp.StatusCode
		}
		return result, FailWithClassAndHTTPStatus(class, httpStatus, retryAfter, &webhookResponseReadError{status: resp.StatusCode, cause: err})
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, FailfWithClassAndHTTPStatus(ClassFromHTTPStatus(resp.StatusCode), resp.StatusCode, retryAfter,
			"webhook returned HTTP %d: %s (response body withheld)", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	if teamsSuccess && bytes.Contains(start.Bytes(), teamsConnectorFailure) {
		return result, FailfWithClass(NotificationFailureServerError, "Microsoft Teams reported that it did not post the message (response body withheld)")
	}
	return result, nil
}

type webhookResponseReadError struct {
	status int
	cause  error
}

func (e *webhookResponseReadError) Error() string {
	if e.status < 200 || e.status >= 300 {
		return fmt.Sprintf("webhook returned HTTP %d: failed to read response body (details withheld)", e.status)
	}
	return "failed to read webhook response body (details withheld)"
}

func (e *webhookResponseReadError) Unwrap() error { return e.cause }

func (r *webhookHTTPResult) responseSummary() string {
	if r.responseBytes == 0 && !r.responseIncomplete {
		return ""
	}
	suffix := ""
	if r.responseIncomplete {
		suffix = "; read incomplete"
	} else if r.responseLimitReached {
		// Reaching the cap is not proof that the body exceeded it.
		suffix = "; read limit reached"
	}
	return fmt.Sprintf("Response body withheld (%d bytes read%s)", r.responseBytes, suffix)
}
