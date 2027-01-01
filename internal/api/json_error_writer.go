package api

import (
	"bytes"
	"mime"
	"net/http"
	"strings"
)

// maxConvertedErrorBytes bounds the plain-text message kept for conversion.
// Handler messages are a sentence or two.
const maxConvertedErrorBytes = 8 << 10

func isAPIPath(path string) bool {
	return path == "/api" || strings.HasPrefix(path, "/api/")
}

func routeAnswersErrorsInJSON(path string) bool {
	for _, route := range jsonErrorRoutes {
		if path == route || strings.HasPrefix(path, strings.TrimSuffix(route, "/")+"/") {
			return true
		}
	}
	return false
}

// jsonErrorWriter turns a plain-text error into the JSON error body API
// clients parse, keeping its status, headers and message. Everything else
// passes through unbuffered. The owner must call finish after the handler.
type jsonErrorWriter struct {
	http.ResponseWriter
	status      int
	converting  bool
	wroteHeader bool
	message     bytes.Buffer
}

func (w *jsonErrorWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	if status >= http.StatusOK {
		w.wroteHeader = true
	}
	if status >= http.StatusBadRequest {
		mediaType, _, _ := mime.ParseMediaType(w.Header().Get("Content-Type"))
		if mediaType == "text/plain" {
			w.status = status
			w.converting = true
			return
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *jsonErrorWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if !w.converting {
		return w.ResponseWriter.Write(p)
	}
	if room := maxConvertedErrorBytes - w.message.Len(); room > 0 {
		w.message.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// Flush keeps streaming possible. An error held for conversion is written by
// finish.
func (w *jsonErrorWriter) Flush() {
	if w.converting {
		return
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		w.wroteHeader = true
		flusher.Flush()
	}
}

func (w *jsonErrorWriter) finish() {
	if !w.converting {
		return
	}
	w.converting = false
	message := strings.TrimSpace(strings.ToValidUTF8(w.message.String(), ""))
	if message == "404 page not found" {
		w.Header().Del("Content-Length")
		writeUnknownAPIRoute(w.ResponseWriter)
		return
	}
	if message == "" {
		message = http.StatusText(w.status)
	}
	w.Header().Del("Content-Length")
	writeErrorResponse(w.ResponseWriter, w.status, errorCodeForStatus(w.status), message, nil)
}

func errorCodeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "invalid_request"
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusConflict:
		return "conflict"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusServiceUnavailable:
		return "service_unavailable"
	}
	if status >= http.StatusInternalServerError {
		return "internal_error"
	}
	return "request_failed"
}

// writeUnknownAPIRoute answers a path under /api that no route serves, and a
// route that must look as if it did not exist.
func writeUnknownAPIRoute(w http.ResponseWriter) {
	writeErrorResponse(w, http.StatusNotFound, "not_found", "API endpoint not found", nil)
}
