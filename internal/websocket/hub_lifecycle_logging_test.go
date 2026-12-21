package websocket

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	gorillawebsocket "github.com/gorilla/websocket"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

type lockedLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

type capturedLogLine struct {
	Level   string `json:"level"`
	Message string `json:"message"`
	Client  string `json:"client"`
	Agent   string `json:"userAgent"`
}

func (b *lockedLogBuffer) lines(t *testing.T) []capturedLogLine {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []capturedLogLine
	scanner := bufio.NewScanner(bytes.NewReader(b.buf.Bytes()))
	for scanner.Scan() {
		var line capturedLogLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", scanner.Text(), err)
		}
		out = append(out, line)
	}
	return out
}

// A browser tab that loads a page and navigates away is the most common
// connection there is. At the default Info level it must leave one line per
// state change in the journal and System Logs, not a page of plumbing, and a
// normal close must not be reported as a warning.
func TestNormalDashboardConnectionLogsOnlyStateChanges(t *testing.T) {
	logs := &lockedLogBuffer{}
	original := log.Logger
	log.Logger = zerolog.New(logs).Level(zerolog.DebugLevel)
	t.Cleanup(func() { log.Logger = original })

	hub := NewHub(func(string) interface{} { return map[string]string{"status": "ok"} })
	go hub.Run()
	t.Cleanup(hub.Stop)
	server := httptest.NewServer(http.HandlerFunc(hub.HandleWebSocket))
	t.Cleanup(server.Close)

	agent := fmt.Sprintf("lifecycle-log-test-%d", time.Now().UnixNano())
	headers := wsHeadersForHTTP(t, server.URL)
	headers.Set("User-Agent", agent)
	conn, _, err := gorillawebsocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"?org_id=default", headers)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		var msg Message
		if err := conn.ReadJSON(&msg); err != nil {
			t.Fatalf("waiting for initial state: %v", err)
		}
		if msg.Type == "initialState" {
			break
		}
	}

	// Wait for sendInitialState to finish logging "initial state sent" after
	// releasing the state-build slot; otherwise the immediate CloseNormalClosure
	// below can let readPump log "webSocket closed" first on contended runners.
	clientID := ""
	initialStateDeadline := time.Now().Add(10 * time.Second)
	for {
		initialStateLogged := false
		for _, line := range logs.lines(t) {
			if line.Message == "webSocket client created" && line.Agent == "" && clientID == "" {
				clientID = line.Client
			}
			if clientID != "" && line.Client == clientID && line.Message == "initial state sent" {
				initialStateLogged = true
			}
		}
		if initialStateLogged {
			break
		}
		if time.Now().After(initialStateDeadline) {
			t.Fatalf("initial state sent log did not arrive; captured %+v", logs.lines(t))
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The frontend closes with 1000 when a page component unmounts.
	if err := conn.WriteMessage(gorillawebsocket.CloseMessage,
		gorillawebsocket.FormatCloseMessage(gorillawebsocket.CloseNormalClosure, "Component unmounting")); err != nil {
		t.Fatal(err)
	}
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}

	// Both pumps log their "exiting" line as their final read of the global
	// logger. Waiting for both lines orders those reads before the t.Cleanup
	// that restores log.Logger; nothing else waits for the pump goroutines.
	deadline := time.Now().Add(10 * time.Second)
	for {
		writerDone, readerDone := false, false
		for _, line := range logs.lines(t) {
			if line.Client != clientID {
				continue
			}
			switch line.Message {
			case "writePump exiting":
				writerDone = true
			case "readPump exiting":
				readerDone = true
			}
		}
		if writerDone && readerDone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("client pumps did not exit; captured %+v", logs.lines(t))
		}
		time.Sleep(10 * time.Millisecond)
	}

	var visible []string
	for _, line := range logs.lines(t) {
		if line.Client != clientID && line.Agent != agent {
			continue
		}
		if line.Level == "debug" {
			continue
		}
		visible = append(visible, line.Level+": "+line.Message)
	}
	want := []string{
		"info: webSocket client connected",
		"info: initial state sent",
		"info: webSocket closed",
		"info: webSocket client disconnected",
	}
	if strings.Join(visible, "\n") != strings.Join(want, "\n") {
		t.Fatalf("Info-and-above lines for one normal page visit:\n%s\nwant:\n%s",
			strings.Join(visible, "\n"), strings.Join(want, "\n"))
	}
}

func TestCloseMessageFailureLevel(t *testing.T) {
	logs := &lockedLogBuffer{}
	original := log.Logger
	log.Logger = zerolog.New(logs).Level(zerolog.DebugLevel)
	t.Cleanup(func() { log.Logger = original })

	logCloseMessageFailure("c1", gorillawebsocket.ErrCloseSent)
	logCloseMessageFailure("c2", fmt.Errorf("write: %w", net.ErrClosed))
	logCloseMessageFailure("c3", errors.New("write tcp: broken pipe"))

	levels := map[string]string{}
	for _, line := range logs.lines(t) {
		levels[line.Client] = line.Level
	}
	if levels["c1"] != "debug" || levels["c2"] != "debug" {
		t.Fatalf("expected close already in progress to be debug, got %v", levels)
	}
	if levels["c3"] != "warn" {
		t.Fatalf("expected an unexpected close write failure to stay a warning, got %v", levels)
	}
}
