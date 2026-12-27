package server

import (
	"crypto/tls"
	"io"
	"net/http"
	"time"
)

// requestBodyIdleTimeout is how long a client may send nothing in the middle of
// a request body. A slow upload that keeps moving has no total limit.
const requestBodyIdleTimeout = time.Minute

// withBodyIdleTimeout closes requests whose promised body stops arriving. The
// server cannot use ReadTimeout, which would also end long uploads and streams.
// It must wrap every other handler, because the server itself waits for an
// unread body after a handler returns.
func withBodyIdleTimeout(next http.Handler, idle time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body == nil || r.Body == http.NoBody {
			next.ServeHTTP(w, r)
			return
		}
		body := &idleTimeoutBody{ReadCloser: r.Body, controller: http.NewResponseController(w), idle: idle}
		body.extend()
		r.Body = body
		next.ServeHTTP(w, r)
	})
}

type idleTimeoutBody struct {
	io.ReadCloser
	controller *http.ResponseController
	idle       time.Duration
	complete   bool
}

func (b *idleTimeoutBody) extend() {
	_ = b.controller.SetReadDeadline(time.Now().Add(b.idle))
}

func (b *idleTimeoutBody) Read(p []byte) (int, error) {
	if !b.complete {
		b.extend()
	}
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF && !b.complete {
		// From here the server reads only to notice that the client has gone. A
		// deadline left in place would cancel a long response.
		b.complete = true
		_ = b.controller.SetReadDeadline(time.Time{})
	}
	return n, err
}

// newHTTPServer builds the server for both listeners, so neither can be without
// the limits that end a stalled connection.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           withBodyIdleTimeout(handler, requestBodyIdleTimeout),
		ReadHeaderTimeout: 15 * time.Second,
		WriteTimeout:      0, // Disabled to support SSE/streaming
		IdleTimeout:       120 * time.Second,
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
	}
}
