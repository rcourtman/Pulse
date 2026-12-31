package notifications

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/textproto"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Delivery failure classification is authoritative where the sender knows the
// answer and heuristic only where it does not.
//
// The original classifier read the class out of the error prose. That is wrong
// in two ways that both showed up in fleet telemetry. It cannot see failures
// whose text carries no recognised token, which is why `unknown` became the
// modal bucket; and the prose it reads includes the destination's own response
// body, so a third party can steer the reason code by putting "rate limit" or
// "unauthorized" in the body of a 500. A declared class removes both: the
// sender states what happened, and the text is only consulted when nobody did.

// NotificationFailureError carries the delivery failure class its sender
// already knew, so the class never has to be inferred from the message, plus
// any bounded server-provided retry delay (such as HTTP 429/503 Retry-After)
// and structured HTTP status code when the destination returned an HTTP reply.
type NotificationFailureError struct {
	Class      NotificationFailureClass
	Err        error
	RetryAfter time.Duration
	HTTPStatus int
	// MaxAttempts lowers the retry budget when a repeat can reach recipients
	// that already got the message. Zero keeps the ordinary budget.
	MaxAttempts int
}

func (e *NotificationFailureError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return string(e.Class)
	}
	return e.Err.Error()
}

func (e *NotificationFailureError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// FailWithClass labels err with an authoritative delivery failure class.
// A nil err yields nil so callers can wrap unconditionally.
func FailWithClass(class NotificationFailureClass, err error) error {
	if err == nil {
		return nil
	}
	return &NotificationFailureError{Class: class, Err: err}
}

// FailfWithClass builds a labelled failure from a format string. The format
// arguments may include destination response text; that text is preserved for
// the operator-facing audit row but can no longer influence the class.
func FailfWithClass(class NotificationFailureClass, format string, args ...any) error {
	return &NotificationFailureError{Class: class, Err: fmt.Errorf(format, args...)}
}

// FailfWithClassAndRetryAfter builds a labelled failure carrying an optional
// positive retry delay supplied by the destination.
func FailfWithClassAndRetryAfter(class NotificationFailureClass, retryAfter time.Duration, format string, args ...any) error {
	if retryAfter < 0 {
		retryAfter = 0
	}
	return &NotificationFailureError{Class: class, Err: fmt.Errorf(format, args...), RetryAfter: retryAfter}
}

// FailWithClassAndHTTPStatus labels err with an authoritative delivery failure
// class, the receiver's HTTP status code, and an optional positive retry delay.
func FailWithClassAndHTTPStatus(class NotificationFailureClass, httpStatus int, retryAfter time.Duration, err error) error {
	if err == nil {
		return nil
	}
	if retryAfter < 0 {
		retryAfter = 0
	}
	return &NotificationFailureError{Class: class, Err: err, RetryAfter: retryAfter, HTTPStatus: httpStatus}
}

// FailfWithClassAndHTTPStatus builds a labelled failure carrying the receiver's
// HTTP status code and an optional positive retry delay.
func FailfWithClassAndHTTPStatus(class NotificationFailureClass, httpStatus int, retryAfter time.Duration, format string, args ...any) error {
	if retryAfter < 0 {
		retryAfter = 0
	}
	return &NotificationFailureError{Class: class, Err: fmt.Errorf(format, args...), RetryAfter: retryAfter, HTTPStatus: httpStatus}
}

// HTTPStatusFromError extracts the first positive HTTP status code carried by
// any NotificationFailureError in err's unwrap chain.
func HTTPStatusFromError(err error) (int, bool) {
	for current := err; current != nil; {
		var failureErr *NotificationFailureError
		if !errors.As(current, &failureErr) {
			break
		}
		if failureErr.HTTPStatus > 0 {
			return failureErr.HTTPStatus, true
		}
		current = failureErr.Unwrap()
	}
	return 0, false
}

// Only bisect messages the receiver explicitly refused. In particular, an
// unavailable Apprise target may mean other targets already got the batch.
func isGroupedPayloadRejection(notificationType string, err error) bool {
	kind, _ := normalizeQueueType(notificationType)
	switch kind {
	case "webhook", "apprise":
		return isWebhookPayloadRejectionError(err)
	case "email":
		var verdict *emailDataReplyError
		return errors.As(err, &verdict) && ClassifyNotificationFailureError(err) == NotificationFailureRejected
	default:
		return false
	}
}

// isWebhookPayloadRejectionError reports whether err is a structured HTTP
// payload rejection (400 Bad Request, 413 Request Entity Too Large, or 422
// Unprocessable Entity) classified as NotificationFailureRejected. Endpoint
// errors such as 404/405/410 and local configuration failures return false so
// bad destinations never fan out split batches.
func isWebhookPayloadRejectionError(err error) bool {
	if ClassifyNotificationFailureError(err) != NotificationFailureRejected {
		return false
	}
	status, ok := HTTPStatusFromError(err)
	if !ok {
		return false
	}
	return status == http.StatusBadRequest ||
		status == http.StatusRequestEntityTooLarge ||
		status == http.StatusUnprocessableEntity
}

// RetryAfterFromError extracts the largest positive server-provided retry
// delay carried by any NotificationFailureError in err's unwrap chain.
func RetryAfterFromError(err error) (time.Duration, bool) {
	var best time.Duration
	for current := err; current != nil; {
		var failureErr *NotificationFailureError
		if !errors.As(current, &failureErr) {
			break
		}
		if failureErr.RetryAfter > best {
			best = failureErr.RetryAfter
		}
		current = failureErr.Unwrap()
	}
	return best, best > 0
}

// attemptBudget returns how many attempts a delivery that failed with err gets.
func attemptBudget(err error, ordinary int) int {
	for current := err; current != nil; {
		var failureErr *NotificationFailureError
		if !errors.As(current, &failureErr) {
			break
		}
		if failureErr.MaxAttempts > 0 && failureErr.MaxAttempts < ordinary {
			return failureErr.MaxAttempts
		}
		current = failureErr.Unwrap()
	}
	return ordinary
}

// Local decoding/rendering errors can include private configuration or alert
// content. Retain their causes without putting that prose in diagnostics.
type notificationConfigurationError struct {
	message string
	cause   error
}

func (e *notificationConfigurationError) Error() string {
	return e.message + " (configuration details withheld)"
}
func (e *notificationConfigurationError) Unwrap() error { return e.cause }

func failNotificationConfiguration(message string, cause error) error {
	return FailWithClass(NotificationFailureConfiguration, &notificationConfigurationError{message: message, cause: cause})
}

// ClassFromHTTPStatus maps an HTTP response status to its delivery class.
// Status codes are the destination's own structured verdict, so they outrank
// anything the response body happens to say.
func ClassFromHTTPStatus(status int) NotificationFailureClass {
	switch status {
	case 401, 403, 407:
		return NotificationFailureAuthentication
	case 402:
		return NotificationFailureConfiguration
	case 408, 421:
		return NotificationFailureConnectivity
	case 423, 425:
		// The webhook transport already retries locked/too-early responses.
		// These temporary receiver conditions must retain the queue's retry
		// budget too, rather than becoming terminal request rejections.
		return NotificationFailureServerError
	case 429:
		return NotificationFailureRateLimited
	}
	switch {
	case status >= 500 && status <= 599:
		return NotificationFailureServerError
	case status >= 400 && status <= 499:
		return NotificationFailureRejected
	default:
		return NotificationFailureUnknown
	}
}

// ClassFromSMTPCode maps an SMTP reply code to its delivery class.
//
// SMTP 5xx is not the HTTP 5xx meaning: a 550 is the destination refusing the
// message, not the destination breaking. Only the transient 4xx replies are a
// server-side fault, and the 5xx range splits between our credentials, our
// command, and the recipient.
func ClassFromSMTPCode(code int) NotificationFailureClass {
	switch code {
	case 530, 534, 535, 538:
		return NotificationFailureAuthentication
	case 500, 501, 502, 503, 504:
		// Syntax, bad sequence, or an unimplemented command: the session Pulse
		// built does not match what this server accepts.
		return NotificationFailureConfiguration
	}
	switch {
	case code >= 400 && code <= 499:
		// Transient negative completion. The server responded and asked for
		// this to be tried again later.
		return NotificationFailureServerError
	case code >= 500 && code <= 599:
		return NotificationFailureRejected
	default:
		return NotificationFailureUnknown
	}
}

// isCertificateOrRecordTLSError reports structured x509/TLS certificate and
// protocol-record errors that cannot succeed on retry with the same endpoint.
func isCertificateOrRecordTLSError(err error) bool {
	var certVerifyErr *tls.CertificateVerificationError
	var unknownAuthorityErr x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	var certInvalidErr x509.CertificateInvalidError
	var recordHeaderErr tls.RecordHeaderError
	return errors.As(err, &certVerifyErr) ||
		errors.As(err, &unknownAuthorityErr) ||
		errors.As(err, &hostnameErr) ||
		errors.As(err, &certInvalidErr) ||
		errors.As(err, &recordHeaderErr)
}

// ClassifyNotificationFailureError determines the delivery failure class for a
// send error. It prefers what the sender declared, then what Go's own error
// types prove, and only then falls back to reading the message text.
func ClassifyNotificationFailureError(err error) NotificationFailureClass {
	if err == nil {
		return NotificationFailureUnknown
	}

	var declared *NotificationFailureError
	if errors.As(err, &declared) && declared.Class != "" {
		return declared.Class
	}

	// Losing the final DATA acknowledgement leaves SMTP acceptance unknown.
	// That explicit uncertainty must not become an ordinary connection verdict
	// merely because the retained cause is EOF or another network error.
	var unconfirmed *EmailAcceptanceUnconfirmedError
	if errors.As(err, &unconfirmed) {
		return NotificationFailureUnknown
	}

	// An SMTP reply code is the mail server's structured verdict. net/smtp
	// surfaces it as *textproto.Error however deeply it is wrapped.
	var protoErr *textproto.Error
	if errors.As(err, &protoErr) {
		return ClassFromSMTPCode(protoErr.Code)
	}

	// Certificate and handshake failures, before the generic network checks:
	// a verification failure is also reachable through a dial.
	if isCertificateOrRecordTLSError(err) {
		return NotificationFailureTLS
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return NotificationFailureConnectivity
	}

	if errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.ETIMEDOUT) ||
		errors.Is(err, syscall.EPIPE) {
		return NotificationFailureConnectivity
	}

	// A failed network operation remains connectivity evidence even when its
	// cause has no recognised prose or the sender's stage mentions AUTH/TLS.
	// Structured SMTP replies and certificate failures have already won above.
	var operationErr *net.OpError
	if errors.As(err, &operationErr) {
		// Go's TCP TLS alerts have an unexported cause inside net.OpError.
		// Retain their native TLS diagnosis, inspecting the cause rather than
		// a sender's AUTH/TLS stage text around an ordinary connection error.
		for cause := operationErr.Err; cause != nil; cause = errors.Unwrap(cause) {
			if strings.HasPrefix(cause.Error(), "tls:") {
				return NotificationFailureTLS
			}
		}
		return NotificationFailureConnectivity
	}

	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return NotificationFailureConnectivity
	}

	// Local executable lookup or permission errors (for example Apprise CLI)
	// cannot succeed on retry until the host configuration is fixed.
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, syscall.EACCES) {
		return NotificationFailureConfiguration
	}

	return ClassifyNotificationFailure(err.Error())
}

// ConnectionIssue identifies the first check for a connection failure.
// Direct tests and the attempt log must use the underlying error, never
// receiver text or a redacted error string.
func (class NotificationFailureClass) ConnectionIssue(err error) string {
	if class != NotificationFailureConnectivity {
		return ""
	}
	// HTTP 408 and 421 are connection failures too. A truncated error
	// body does not override a rejection that the server already sent.
	if status, ok := HTTPStatusFromError(err); ok && (status < 200 || status >= 300) {
		return ""
	}
	var dns *net.DNSError
	var transport net.Error
	switch {
	case errors.As(err, &dns):
		// The resolver itself might have timed out or refused the request.
		return "dns"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, syscall.ETIMEDOUT),
		errors.As(err, &transport) && transport.Timeout():
		return "timeout"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		return "interrupted"
	default:
		return ""
	}
}

// Retryable reports whether another delivery attempt could plausibly succeed.
//
// Authentication, configuration, rejection, and TLS certificate or handshake
// mismatches are verdicts about the destination setup or request itself: the
// same payload, sent again to the same destination with the same credentials
// and TLS settings, gets the same answer. Retrying them spends attempts, delays
// the dead letter the operator needs to see, and learns nothing. Connectivity
// (including transient EOF/reset/timeout drops), rate limiting, and server
// errors describe conditions that clear on their own, and an unclassified
// failure is retried because nothing proves it will not succeed.
//
// This generalises to every destination type the decision webhook delivery
// already made for HTTP 4xx in isRetryableWebhookError.
//
// A dead letter is not the end of the road: once the operator fixes the
// credentials, certificate, or configuration, RetryTerminalFailures returns
// retained terminal failures to the queue with a fresh budget.
func (class NotificationFailureClass) Retryable() bool {
	switch class {
	case NotificationFailureAuthentication,
		NotificationFailureConfiguration,
		NotificationFailureRejected,
		NotificationFailureTLS:
		return false
	default:
		return true
	}
}
