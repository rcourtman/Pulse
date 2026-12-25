package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rs/zerolog/log"
)

// APIError represents a structured API error response
type APIError struct {
	ErrorMessage string            `json:"error"`
	Code         string            `json:"code,omitempty"`
	StatusCode   int               `json:"status_code"`
	Timestamp    int64             `json:"timestamp"`
	RequestID    string            `json:"request_id,omitempty"`
	Details      map[string]string `json:"details"`
}

const maxIncomingRequestIDLength = 128

func EmptyAPIError() APIError {
	return APIError{}.NormalizeCollections()
}

func (e APIError) NormalizeCollections() APIError {
	if e.Details == nil {
		e.Details = map[string]string{}
	}
	return e
}

// Error implements the error interface
func (e *APIError) Error() string {
	return e.ErrorMessage
}

// ErrorHandler is a middleware that handles panics and errors
func ErrorHandler(next http.Handler) http.Handler {
	return errorHandler(next, func(r *http.Request) string { return normalizeRoute(r.URL.Path) })
}

// errorHandler is ErrorHandler with the caller choosing the route label of the
// HTTP metrics. The label must come from a fixed set when clients choose the
// paths: every new label is a set of metric series kept until the process exits.
func errorHandler(next http.Handler, metricRoute func(*http.Request) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Fix for issue #334: Normalize empty path to "/" before ServeMux processes it
		// This prevents the automatic redirect from "" to "./"
		if r.URL.Path == "" {
			r.URL.Path = "/"
		}

		// Skip error handling for WebSocket endpoints
		if r.Header.Get("Upgrade") == "websocket" {
			next.ServeHTTP(w, r)
			return
		}

		// Add request ID to context, honoring only a bounded safe header value.
		incomingID := sanitizeIncomingRequestID(r.Header.Get("X-Request-ID"))
		ctxWithID, requestID := logging.WithRequestID(r.Context(), incomingID)
		r = r.WithContext(ctxWithID)

		// Create a custom response writer to capture status codes
		rw := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		rw.Header().Set("X-Request-ID", requestID)
		// A body can outlive the credential that admitted its headers.
		r, rw.bodyAuthority = withRequestBodyAuthority(r)

		start := time.Now()
		routeLabel := metricRoute(r)
		method := r.Method

		defer func() {
			elapsed := time.Since(start)
			recordAPIRequest(method, routeLabel, rw.StatusCode(), elapsed)
		}()

		// Recover from panics
		defer func() {
			if err := recover(); err != nil {
				log.Error().
					Interface("error", err).
					Str("path", loggablePath(r.URL.Path)).
					Str("method", r.Method).
					Str("request_id", requestID).
					Bytes("stack", debug.Stack()).
					Msg("Panic recovered in API handler")

				writeErrorResponse(rw, http.StatusInternalServerError, "internal_error",
					"An unexpected error occurred", nil)
			}
		}()

		// Call the next handler
		next.ServeHTTP(rw, r)
		// A handler that wrote nothing must not imply 200 after withdrawal.
		if rw.bodyAuthority.refused() {
			rw.WriteHeader(http.StatusOK)
		}

		// A 5xx is ours to explain, so it warns. A 4xx is the client being told
		// no — an unauthenticated bootstrap request, an RBAC refusal, a probe for
		// an endpoint this build does not serve — and warning on each one meant a
		// correctly behaving instance could never produce a quiet log. Those go to
		// debug; logAuthDenial carries the escalation for refusals that arrive at
		// a rate worth an operator's attention.
		if rw.statusCode >= 400 {
			event := log.Debug()
			if rw.statusCode >= 500 {
				event = log.Warn()
			}
			event.
				Str("path", loggablePath(r.URL.Path)).
				Str("method", r.Method).
				Int("status", rw.statusCode).
				Str("request_id", requestID).
				Msg("Request failed")
		}
	})
}

// writeErrorResponse writes a consistent error response
func writeErrorResponse(w http.ResponseWriter, statusCode int, code, message string, details map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)

	resp := EmptyAPIError()
	resp.ErrorMessage = message
	resp.Code = code
	resp.StatusCode = statusCode
	resp.Timestamp = time.Now().Unix()
	resp.Details = details
	resp = resp.NormalizeCollections()

	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Error().Err(err).Msg("Failed to encode error response")
	}
}

func sanitizeIncomingRequestID(raw string) string {
	requestID := strings.TrimSpace(raw)
	if requestID == "" || len(requestID) > maxIncomingRequestIDLength {
		return ""
	}
	for i := 0; i < len(requestID); i++ {
		b := requestID[i]
		if (b >= 'a' && b <= 'z') ||
			(b >= 'A' && b <= 'Z') ||
			(b >= '0' && b <= '9') ||
			b == '-' || b == '_' || b == '.' || b == ':' {
			continue
		}
		return ""
	}
	return requestID
}

// sanitizeErrorForClient returns a generic, safe message for an internal error.
// The raw error is logged server-side; the client only sees the generic message.
// Use this instead of passing err.Error() to http.Error or writeErrorResponse.
func sanitizeErrorForClient(err error, genericMsg string) string {
	if err != nil {
		log.Error().Err(err).Msg(genericMsg)
	}
	return genericMsg
}

// responseWriter wraps http.ResponseWriter to capture status codes
type responseWriter struct {
	http.ResponseWriter
	statusCode int
	written    bool
	// bodyAuthority is nil for bodyless requests. Once a body read finds the
	// admitted credential withdrawn, an unstarted response becomes the
	// generic 401 and the handler's own output is dropped.
	bodyAuthority *requestBodyAuthority
	refused       bool
}

// Keep ResponseController deadline operations available to streaming handlers.
// Do not expose Unwrap: transports can forward these controls without creating
// an unguarded response-writer escape for callers further inside the chain.
func (rw *responseWriter) SetWriteDeadline(deadline time.Time) error {
	return http.NewResponseController(rw.ResponseWriter).SetWriteDeadline(deadline)
}

func (rw *responseWriter) SetReadDeadline(deadline time.Time) error {
	return http.NewResponseController(rw.ResponseWriter).SetReadDeadline(deadline)
}

func (rw *responseWriter) WriteHeader(code int) {
	if !rw.written {
		if rw.bodyAuthority.refused() {
			rw.statusCode = http.StatusUnauthorized
			rw.written = true
			rw.refused = true
			http.Error(rw.ResponseWriter, "Authentication required", http.StatusUnauthorized)
			return
		}
		rw.statusCode = code
		rw.ResponseWriter.WriteHeader(code)
		rw.written = true
	}
}

func (rw *responseWriter) Write(b []byte) (int, error) {
	if !rw.written {
		rw.WriteHeader(http.StatusOK)
	}
	if rw.refused {
		return 0, io.ErrClosedPipe
	}
	return rw.ResponseWriter.Write(b)
}

func (rw *responseWriter) StatusCode() int {
	if rw == nil {
		return http.StatusInternalServerError
	}
	return rw.statusCode
}

// Hijack implements http.Hijacker interface
func (rw *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := rw.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("ResponseWriter does not implement http.Hijacker")
	}
	return hijacker.Hijack()
}

// Flush implements http.Flusher when the underlying writer supports it.
func (rw *responseWriter) Flush() {
	if flusher, ok := rw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}
