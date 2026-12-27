package server

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testBodyIdle = 300 * time.Millisecond

func sendPartialBody(t *testing.T, server *httptest.Server, path string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: pulse\r\nContent-Length: 100\r\n\r\nx", path); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestStalledRequestBodiesAreClosed(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/read", func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err == nil {
			t.Error("a body that never arrived was read without an error")
		}
	})
	mux.HandleFunc("/ignore", func(http.ResponseWriter, *http.Request) {})
	server := httptest.NewServer(withBodyIdleTimeout(mux, testBodyIdle))
	defer server.Close()

	for _, path := range []string{"/read", "/ignore"} {
		conn := sendPartialBody(t, server, path)
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		if _, err := io.ReadAll(conn); err != nil {
			t.Errorf("%s: connection stayed open: %v", path, err)
		}
	}
}

func TestSlowUploadsAndLongResponsesAreKept(t *testing.T) {
	server := httptest.NewServer(withBodyIdleTimeout(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("slow upload ended: %v", err)
		}
		_, _ = fmt.Fprintf(w, "%d\n", len(body))
		_ = http.NewResponseController(w).Flush()
		select {
		case <-r.Context().Done():
			t.Error("a long response was cancelled")
		case <-time.After(3 * testBodyIdle):
		}
		_, _ = io.WriteString(w, "done\n")
	}), testBodyIdle))
	defer server.Close()

	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "POST / HTTP/1.1\r\nHost: pulse\r\nContent-Length: 8\r\n\r\n")
	for range 8 {
		time.Sleep(testBodyIdle / 3)
		_, _ = io.WriteString(conn, "x")
	}
	reader := bufio.NewReader(conn)
	for i := range 2 {
		response, err := http.ReadResponse(reader, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(response.Body); err != nil || !strings.HasSuffix(string(got), "done\n") {
			t.Fatalf("response = %q, %v", got, err)
		}
		if i == 1 {
			break
		}
		// The connection is still good for another request.
		_, _ = io.WriteString(conn, "POST / HTTP/1.1\r\nHost: pulse\r\nContent-Length: 1\r\n\r\nx")
	}
}

// The server starts with the limit in front of everything else.
func TestServersLimitStalledBodies(t *testing.T) {
	for name, handler := range map[string]http.Handler{
		"main":  newHTTPServer("", withGzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { readWholeBody(t, r) }))).Handler,
		"agent": newHTTPServer("", agentIngestHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { readWholeBody(t, r) }))).Handler,
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/agents/agent/report", strings.NewReader("{}"))
		handler.ServeHTTP(httptest.NewRecorder(), request)
		if _, limited := request.Body.(*idleTimeoutBody); !limited {
			t.Errorf("%s server accepts a stalled body", name)
		}
	}
}

func readWholeBody(t *testing.T, r *http.Request) {
	t.Helper()
	if _, err := io.ReadAll(r.Body); err != nil {
		t.Error(err)
	}
}
