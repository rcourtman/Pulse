package websocket

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	gorillawebsocket "github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func TestNormalClientCloseIsNotAnError(t *testing.T) {
	t.Parallel()
	normal := &gorillawebsocket.CloseError{
		Code: gorillawebsocket.CloseNormalClosure,
		Text: "Component unmounting",
	}
	if isUnexpectedClientClose(normal) {
		t.Fatal("normal component unmount was classified as an unexpected close")
	}

	policyViolation := &gorillawebsocket.CloseError{
		Code: gorillawebsocket.ClosePolicyViolation,
		Text: "authentication failed",
	}
	if !isUnexpectedClientClose(policyViolation) {
		t.Fatal("policy violation was not classified as an unexpected close")
	}
}

func TestStateBuildStallFollowsCurrentSlotHolder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		hub := NewHub(nil)
		defer hub.Stop()
		if !hub.acquireStateBuildSlot(nil) {
			t.Fatal("first build could not take the slot")
		}
		time.Sleep(30 * time.Second)
		if !hub.StateBuildStalled() {
			t.Fatal("overdue build was not observed")
		}

		acquired := make(chan bool, 1)
		go func() { acquired <- hub.acquireStateBuildSlot(nil) }()
		synctest.Wait()
		if len(acquired) != 0 || !hub.StateBuildStalled() {
			t.Fatal("waiting work entered the occupied slot or hid the first build")
		}

		hub.releaseStateBuildSlot()
		if !<-acquired || hub.StateBuildStalled() {
			t.Fatal("the next build could not start or inherited its predecessor's age")
		}
		time.Sleep(30 * time.Second)
		if !hub.StateBuildStalled() {
			t.Fatal("the next build was not tracked")
		}
		hub.releaseStateBuildSlot()
		if hub.StateBuildStalled() {
			t.Fatal("idle slot retained a stall")
		}
	})
}

// stallEntries decodes the stall watch's entries. A json.Decoder is used
// because a goroutine profile exceeds bufio.Scanner's default line limit.
func (b *lockedLogBuffer) stallEntries(t *testing.T) []map[string]any {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var entries []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(b.buf.Bytes()))
	for decoder.More() {
		var entry map[string]any
		if err := decoder.Decode(&entry); err != nil {
			t.Fatalf("log output is not JSON: %v", err)
		}
		// Ignore unrelated hub output from goroutines outside this test.
		if action, _ := entry["action"].(string); strings.HasPrefix(action, "state_build_stall") {
			entries = append(entries, entry)
		}
	}
	return entries
}

// Not parallel: replaces the global logger.
func TestStateBuildStallWatchLogsHolderStackOncePerOwner(t *testing.T) {
	logs := &lockedLogBuffer{}
	original := log.Logger
	log.Logger = zerolog.New(logs).Level(zerolog.InfoLevel)
	defer func() { log.Logger = original }()

	synctest.Test(t, func(t *testing.T) {
		hub := NewHub(nil)
		done := make(chan struct{})
		go hub.runStateBuildStallWatch(done)
		defer func() {
			hub.Stop()
			<-done
		}()
		expect := func(count int) map[string]any {
			t.Helper()
			synctest.Wait()
			entries := logs.stallEntries(t)
			if len(entries) != count {
				t.Fatalf("got %d stall log entries, want %d: %v", len(entries), count, entries)
			}
			if count == 0 {
				return nil
			}
			return entries[count-1]
		}

		if !hub.acquireStateBuildSlot(nil) {
			t.Fatal("build could not take the slot")
		}
		time.Sleep(29 * time.Second)
		expect(0)
		time.Sleep(6 * time.Second)
		stalled := expect(1)
		profile, _ := stalled["goroutines"].(string)
		if stalled["level"] != "error" || stalled["action"] != "state_build_stalled" ||
			!strings.HasPrefix(profile, "goroutine profile: total") ||
			!strings.Contains(profile, "TestStateBuildStallWatchLogsHolderStackOncePerOwner") {
			t.Fatalf("stall entry lacks the owner's stack: %v", stalled)
		}

		time.Sleep(time.Minute)
		expect(1)

		hub.releaseStateBuildSlot()
		time.Sleep(7 * time.Second)
		if cleared := expect(2); cleared["level"] != "warn" || cleared["action"] != "state_build_stall_cleared" {
			t.Fatalf("release was not logged as cleared: %v", cleared)
		}

		if !hub.acquireStateBuildSlot(nil) {
			t.Fatal("next build could not take the slot")
		}
		time.Sleep(35 * time.Second)
		if repeat := expect(3); repeat["action"] != "state_build_stalled" ||
			repeat["stacks_omitted"] != true || repeat["goroutines"] != nil {
			t.Fatalf("second stall within the rate window carried stacks: %v", repeat)
		}
		hub.releaseStateBuildSlot()

		time.Sleep(time.Hour)
		expect(4)
		if !hub.acquireStateBuildSlot(nil) {
			t.Fatal("later build could not take the slot")
		}
		time.Sleep(35 * time.Second)
		if later := expect(5); later["goroutines"] == nil {
			t.Fatalf("stall after the rate window lacked stacks: %v", later)
		}
		hub.releaseStateBuildSlot()
	})
}

func TestBoundedGoroutineProfileMarksTruncation(t *testing.T) {
	t.Parallel()
	profile := boundedGoroutineProfile(64)
	if !strings.HasPrefix(profile, "goroutine profile: total") ||
		!strings.HasSuffix(profile, "\n[truncated]") || len(profile) != 64+len("\n[truncated]") {
		t.Fatalf("profile was not cut to the limit with a marker: %q", profile)
	}
}

func TestClientSafeSendAndCloseAreSynchronized(t *testing.T) {
	t.Parallel()
	client := &Client{send: make(chan []byte, 1)}
	start := make(chan struct{})
	var senders sync.WaitGroup
	for i := 0; i < 8; i++ {
		senders.Add(1)
		go func() {
			defer senders.Done()
			<-start
			for attempt := 0; attempt < 1_000; attempt++ {
				client.safeSend([]byte("state"))
			}
		}()
	}

	close(start)
	client.closeSend()
	senders.Wait()
	if client.safeSend([]byte("after-close")) {
		t.Fatal("safeSend succeeded after closeSend")
	}
}

func TestClientLifecycleSignalConcurrentInitializationAndClose(t *testing.T) {
	t.Parallel()
	client := &Client{}
	start := make(chan struct{})
	signals := make([]chan struct{}, 32)
	var workers sync.WaitGroup

	for i := range signals {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			<-start
			signals[index] = client.lifecycleSignal()
		}(i)
	}
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			client.closeLifecycle()
		}()
	}

	close(start)
	workers.Wait()

	for i, signal := range signals {
		if signal == nil {
			t.Fatalf("lifecycle signal %d was nil", i)
		}
		if signal != signals[0] {
			t.Fatalf("lifecycle signal %d did not share the client lifecycle", i)
		}
	}
	select {
	case <-signals[0]:
	default:
		t.Fatal("lifecycle signal remained open after closeLifecycle")
	}
}

func TestHubDisconnectedClientsDoNotBuildInitialState(t *testing.T) {
	t.Parallel()
	var stateBuilds atomic.Int64
	hub := NewHub(func(string) interface{} {
		stateBuilds.Add(1)
		return map[string]interface{}{
			"resources": make([]map[string]interface{}, 4_000),
		}
	})
	go hub.Run()
	t.Cleanup(hub.Stop)

	const reconnects = 32
	for i := 0; i < reconnects; i++ {
		client := &Client{
			hub:  hub,
			id:   "disconnected-before-initial-state",
			send: make(chan []byte, 1),
		}
		hub.register <- client
		hub.unregister <- client
	}

	hub.Stop()
	if got := stateBuilds.Load(); got != 0 {
		t.Fatalf("built %d initial states for clients that had already disconnected", got)
	}
}

func TestHubCurrentStateBroadcastsStaySerializedUnderChurn(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)
	hub.coalesceWindow = time.Millisecond
	go hub.Run()
	t.Cleanup(hub.Stop)

	client := &Client{
		hub:  hub,
		id:   "state-broadcast-soak",
		send: make(chan []byte, 128),
	}
	hub.register <- client

	var active, maxActive, builds atomic.Int64
	hub.SetStateGetter(func(string) interface{} {
		builds.Add(1)
		current := active.Add(1)
		for {
			maximum := maxActive.Load()
			if current <= maximum || maxActive.CompareAndSwap(maximum, current) {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
		active.Add(-1)
		return map[string]string{"status": "ok"}
	})

	for i := 0; i < 50; i++ {
		hub.BroadcastCurrentState()
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(250 * time.Millisecond)
	hub.Stop()

	if got := maxActive.Load(); got != 1 {
		t.Fatalf("maximum concurrent current-state builds = %d, want 1", got)
	}
	if got := builds.Load(); got > 10 {
		t.Fatalf("current-state builds = %d for 50 supersedable signals, want at most 10 serialized builds", got)
	}
}

func TestHubInitialAndBroadcastStateBuildsShareSerialization(t *testing.T) {
	t.Parallel()
	var active, maxActive atomic.Int64
	hub := NewHub(func(string) interface{} {
		current := active.Add(1)
		for {
			maximum := maxActive.Load()
			if current <= maximum || maxActive.CompareAndSwap(maximum, current) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		active.Add(-1)
		return map[string]string{"status": "ok"}
	})
	hub.coalesceWindow = time.Millisecond
	go hub.Run()
	t.Cleanup(hub.Stop)

	const clients = 8
	for i := 0; i < clients; i++ {
		hub.register <- &Client{
			hub:  hub,
			id:   "simultaneous-initial-state",
			send: make(chan []byte, 8),
		}
	}
	time.AfterFunc(initialWelcomeDelay+initialStateMessageDelay, hub.BroadcastCurrentState)
	time.Sleep(initialWelcomeDelay + initialStateMessageDelay + 400*time.Millisecond)
	hub.Stop()

	if got := maxActive.Load(); got != 1 {
		t.Fatalf("maximum concurrent initial and broadcast state builds = %d, want 1", got)
	}
}

func TestHubRequestedStateBuildsShareSerialization(t *testing.T) {
	t.Parallel()
	var active, maxActive atomic.Int64
	hub := NewHub(func(string) interface{} {
		current := active.Add(1)
		for {
			maximum := maxActive.Load()
			if current <= maximum || maxActive.CompareAndSwap(maximum, current) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		active.Add(-1)
		return map[string]string{"status": "ok"}
	})
	go hub.Run()
	t.Cleanup(hub.Stop)

	const clients = 8
	registered := make([]*Client, 0, clients)
	for i := 0; i < clients; i++ {
		client := &Client{
			hub:  hub,
			id:   "simultaneous-requested-state",
			send: make(chan []byte, 8),
		}
		hub.register <- client
		registered = append(registered, client)
	}

	var done sync.WaitGroup
	done.Add(len(registered))
	for _, client := range registered {
		go func() {
			defer done.Done()
			hub.sendRequestedState(client)
		}()
	}
	done.Wait()
	hub.Stop()

	if got := maxActive.Load(); got != 1 {
		t.Fatalf("maximum concurrent requested state builds = %d, want 1", got)
	}
}

// requestData is a few bytes and its answer is the whole state. A client that
// keeps asking without taking the previous answer must not make the hub build
// and retain one copy per request.
func TestHubRequestedStateNotStackedForStalledClient(t *testing.T) {
	t.Parallel()
	var builds atomic.Int64
	hub := NewHub(func(string) interface{} {
		builds.Add(1)
		return map[string]string{"status": "ok"}
	})
	// No writer drains this client, as with a peer that has stopped reading.
	client := &Client{hub: hub, id: "stalled-requested-state", send: make(chan []byte, 128)}
	hub.mu.Lock()
	hub.clients[client] = true
	hub.mu.Unlock()

	for i := 0; i < cap(client.send); i++ {
		hub.sendRequestedState(client)
	}
	if got := builds.Load(); got != 1 {
		t.Fatalf("state builds for an unread client = %d, want 1", got)
	}
	if got := len(client.send); got != 1 {
		t.Fatalf("queued full-state frames for an unread client = %d, want 1", got)
	}

	// Once the writer has taken that frame the next request is served.
	client.frameDequeued(<-client.send)
	hub.sendRequestedState(client)
	hub.sendRequestedState(client)
	if got := builds.Load(); got != 2 {
		t.Fatalf("state builds after the writer took the frame = %d, want 2", got)
	}
	if got := len(client.send); got != 1 {
		t.Fatalf("queued full-state frames after the writer took the frame = %d, want 1", got)
	}
}

func TestHubRequestedStateAnsweredAgainForReadingClient(t *testing.T) {
	t.Parallel()
	hub := NewHub(func(string) interface{} {
		return map[string]string{"status": "ok"}
	})
	go hub.Run()
	t.Cleanup(hub.Stop)
	server := httptest.NewServer(http.HandlerFunc(hub.HandleWebSocket))
	t.Cleanup(server.Close)
	conn, _, err := gorillawebsocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"?org_id=default", wsHeadersForHTTP(t, server.URL))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	readType := func(want string) {
		t.Helper()
		for {
			var msg Message
			if err := conn.ReadJSON(&msg); err != nil {
				t.Fatalf("waiting for %s: %v", want, err)
			}
			if msg.Type == want {
				return
			}
		}
	}

	readType("initialState")
	for i := 0; i < 3; i++ {
		if err := conn.WriteJSON(Message{Type: "requestData"}); err != nil {
			t.Fatal(err)
		}
		readType("rawData")
	}
}

func TestIsValidPrivateOrigin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		host     string
		expected bool
	}{
		// Localhost variations
		{"localhost", "localhost", true},
		{"ipv4 loopback", "127.0.0.1", true},
		{"ipv6 loopback", "::1", true},

		// Private IPv4 ranges
		{"10.x.x.x private", "10.0.0.1", true},
		{"10.x.x.x edge", "10.255.255.255", true},
		{"172.16.x.x private", "172.16.0.1", true},
		{"172.31.x.x private", "172.31.255.255", true},
		{"192.168.x.x private", "192.168.1.1", true},
		{"192.168.x.x edge", "192.168.255.255", true},

		// Local domain suffixes
		{"hostname.local", "myhost.local", true},
		{"hostname.lan", "myhost.lan", true},
		{"subdomain.hostname.local", "sub.myhost.local", true},
		{"too many subdomains .local", "a.b.c.d.local", false},

		// Public IPs (should reject)
		{"public IP 8.8.8.8", "8.8.8.8", false},
		{"public IP 1.1.1.1", "1.1.1.1", false},
		{"public IP 203.0.113.1", "203.0.113.1", false},

		// Public domains (should reject)
		{"example.com", "example.com", false},
		{"google.com", "google.com", false},
		{"malicious.attacker.com", "malicious.attacker.com", false},

		// Edge cases
		{"empty string", "", false},
		{"just dot", ".", false},
		{"numbers only", "12345", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := isValidPrivateOrigin(tc.host)
			if result != tc.expected {
				t.Errorf("isValidPrivateOrigin(%q) = %v, want %v", tc.host, result, tc.expected)
			}
		})
	}
}

func TestNormalizeForwardedProto(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		proto    string
		fallback string
		expected string
	}{
		// Empty proto returns fallback
		{"empty proto returns fallback", "", "http", "http"},
		{"empty proto returns https fallback", "", "https", "https"},

		// Standard HTTP schemes
		{"http passthrough", "http", "https", "http"},
		{"https passthrough", "https", "http", "https"},
		{"HTTP uppercase", "HTTP", "http", "http"},
		{"HTTPS uppercase", "HTTPS", "http", "https"},

		// WebSocket schemes normalized to HTTP
		{"ws becomes http", "ws", "https", "http"},
		{"wss becomes https", "wss", "http", "https"},
		{"WS uppercase", "WS", "https", "http"},
		{"WSS uppercase", "WSS", "http", "https"},

		// Comma-separated chains (take first)
		{"chain wss,https", "wss,https", "http", "https"},
		{"chain https,wss", "https,wss", "http", "https"},
		{"chain http,wss,https", "http,wss,https", "https", "http"},

		// Whitespace handling
		{"whitespace trimmed", "  https  ", "http", "https"},
		{"whitespace in chain", "  wss , https  ", "http", "https"},

		// Unknown protos pass through
		{"unknown proto", "ftp", "http", "ftp"},
		{"unknown empty after trim", "   ", "http", "http"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := normalizeForwardedProto(tc.proto, tc.fallback)
			if result != tc.expected {
				t.Errorf("normalizeForwardedProto(%q, %q) = %q, want %q", tc.proto, tc.fallback, result, tc.expected)
			}
		})
	}
}

func TestSanitizeValue(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		input    interface{}
		expected interface{}
	}{
		// Normal values pass through
		{"normal float64", float64(42.5), float64(42.5)},
		{"zero float64", float64(0), float64(0)},
		{"negative float64", float64(-100.5), float64(-100.5)},
		{"string", "hello", "hello"},
		{"int via float64", float64(100), float64(100)},
		{"bool true", true, true},
		{"bool false", false, false},
		{"nil", nil, nil},

		// NaN becomes nil
		{"NaN float64", math.NaN(), nil},

		// Inf becomes nil
		{"positive Inf", math.Inf(1), nil},
		{"negative Inf", math.Inf(-1), nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := sanitizeValue(tc.input)

			// Special handling for NaN comparison
			if tc.expected == nil {
				if result != nil {
					t.Errorf("sanitizeValue() = %v, want nil", result)
				}
				return
			}

			if result != tc.expected {
				t.Errorf("sanitizeValue() = %v, want %v", result, tc.expected)
			}
		})
	}
}

func TestSanitizeValue_Map(t *testing.T) {
	t.Parallel()
	input := map[string]interface{}{
		"normal":   float64(42.5),
		"nan":      math.NaN(),
		"inf":      math.Inf(1),
		"negInf":   math.Inf(-1),
		"string":   "test",
		"bool":     true,
		"nilValue": nil,
	}

	result := sanitizeValue(input)
	resultMap, ok := result.(map[string]interface{})
	if !ok {
		t.Fatalf("expected map[string]interface{}, got %T", result)
	}

	// Check normal value preserved
	if resultMap["normal"] != float64(42.5) {
		t.Errorf("normal value = %v, want 42.5", resultMap["normal"])
	}

	// Check NaN/Inf became nil
	if resultMap["nan"] != nil {
		t.Errorf("nan value = %v, want nil", resultMap["nan"])
	}
	if resultMap["inf"] != nil {
		t.Errorf("inf value = %v, want nil", resultMap["inf"])
	}
	if resultMap["negInf"] != nil {
		t.Errorf("negInf value = %v, want nil", resultMap["negInf"])
	}

	// Check other types preserved
	if resultMap["string"] != "test" {
		t.Errorf("string value = %v, want 'test'", resultMap["string"])
	}
	if resultMap["bool"] != true {
		t.Errorf("bool value = %v, want true", resultMap["bool"])
	}
}

func TestSanitizeValue_Slice(t *testing.T) {
	t.Parallel()
	input := []interface{}{
		float64(1.0),
		math.NaN(),
		float64(2.0),
		math.Inf(1),
		"string",
	}

	result := sanitizeValue(input)
	resultSlice, ok := result.([]interface{})
	if !ok {
		t.Fatalf("expected []interface{}, got %T", result)
	}

	if len(resultSlice) != 5 {
		t.Fatalf("slice length = %d, want 5", len(resultSlice))
	}

	if resultSlice[0] != float64(1.0) {
		t.Errorf("resultSlice[0] = %v, want 1.0", resultSlice[0])
	}
	if resultSlice[1] != nil {
		t.Errorf("resultSlice[1] (NaN) = %v, want nil", resultSlice[1])
	}
	if resultSlice[2] != float64(2.0) {
		t.Errorf("resultSlice[2] = %v, want 2.0", resultSlice[2])
	}
	if resultSlice[3] != nil {
		t.Errorf("resultSlice[3] (Inf) = %v, want nil", resultSlice[3])
	}
	if resultSlice[4] != "string" {
		t.Errorf("resultSlice[4] = %v, want 'string'", resultSlice[4])
	}
}

func TestSanitizeValue_NestedMap(t *testing.T) {
	t.Parallel()
	input := map[string]interface{}{
		"outer": map[string]interface{}{
			"inner": map[string]interface{}{
				"nan": math.NaN(),
				"ok":  float64(42),
			},
		},
	}

	result := sanitizeValue(input)
	resultMap := result.(map[string]interface{})
	outer := resultMap["outer"].(map[string]interface{})
	inner := outer["inner"].(map[string]interface{})

	if inner["nan"] != nil {
		t.Errorf("nested nan = %v, want nil", inner["nan"])
	}
	if inner["ok"] != float64(42) {
		t.Errorf("nested ok = %v, want 42", inner["ok"])
	}
}

func TestCloneMetadata(t *testing.T) {
	t.Parallel()
	t.Run("nil input returns nil", func(t *testing.T) {
		result := cloneMetadata(nil)
		if result != nil {
			t.Errorf("cloneMetadata(nil) = %v, want nil", result)
		}
	})

	t.Run("empty map returns empty map", func(t *testing.T) {
		input := map[string]interface{}{}
		result := cloneMetadata(input)
		if result == nil {
			t.Fatal("cloneMetadata(empty) returned nil")
		}
		if len(result) != 0 {
			t.Errorf("cloneMetadata(empty) has length %d, want 0", len(result))
		}
	})

	t.Run("clones simple values", func(t *testing.T) {
		input := map[string]interface{}{
			"string": "hello",
			"int":    42,
			"float":  3.14,
			"bool":   true,
		}
		result := cloneMetadata(input)

		// Verify values copied
		if result["string"] != "hello" {
			t.Errorf("string = %v, want 'hello'", result["string"])
		}
		if result["int"] != 42 {
			t.Errorf("int = %v, want 42", result["int"])
		}
		if result["float"] != 3.14 {
			t.Errorf("float = %v, want 3.14", result["float"])
		}
		if result["bool"] != true {
			t.Errorf("bool = %v, want true", result["bool"])
		}

		// Verify it's a different map
		input["string"] = "modified"
		if result["string"] == "modified" {
			t.Error("cloned map should not be affected by original modifications")
		}
	})

	t.Run("deep clones nested maps", func(t *testing.T) {
		nested := map[string]interface{}{"key": "value"}
		input := map[string]interface{}{
			"nested": nested,
		}
		result := cloneMetadata(input)

		// Modify original nested map
		nested["key"] = "modified"

		// Cloned nested map should be unaffected
		resultNested := result["nested"].(map[string]interface{})
		if resultNested["key"] != "value" {
			t.Errorf("nested key = %v, want 'value' (should not be affected by original)", resultNested["key"])
		}
	})

	t.Run("deep clones slices", func(t *testing.T) {
		slice := []string{"a", "b", "c"}
		input := map[string]interface{}{
			"slice": slice,
		}
		result := cloneMetadata(input)

		// Modify original slice
		slice[0] = "modified"

		// Cloned slice should be unaffected
		resultSlice := result["slice"].([]string)
		if resultSlice[0] != "a" {
			t.Errorf("slice[0] = %v, want 'a' (should not be affected by original)", resultSlice[0])
		}
	})
}

func TestCloneMetadataValue(t *testing.T) {
	t.Parallel()
	t.Run("clones map[string]interface{}", func(t *testing.T) {
		input := map[string]interface{}{"key": "value"}
		result := cloneMetadataValue(input)
		resultMap := result.(map[string]interface{})

		input["key"] = "modified"
		if resultMap["key"] != "value" {
			t.Error("cloned map should not be affected by original")
		}
	})

	t.Run("clones map[string]string", func(t *testing.T) {
		input := map[string]string{"key": "value"}
		result := cloneMetadataValue(input)

		// map[string]string gets converted to map[string]interface{}
		resultMap := result.(map[string]interface{})
		if resultMap["key"] != "value" {
			t.Errorf("key = %v, want 'value'", resultMap["key"])
		}
	})

	t.Run("clones []interface{}", func(t *testing.T) {
		input := []interface{}{"a", "b", "c"}
		result := cloneMetadataValue(input)
		resultSlice := result.([]interface{})

		input[0] = "modified"
		if resultSlice[0] != "a" {
			t.Error("cloned slice should not be affected by original")
		}
	})

	t.Run("clones []string", func(t *testing.T) {
		input := []string{"a", "b", "c"}
		result := cloneMetadataValue(input)
		resultSlice := result.([]string)

		input[0] = "modified"
		if resultSlice[0] != "a" {
			t.Error("cloned string slice should not be affected by original")
		}
	})

	t.Run("clones []int", func(t *testing.T) {
		input := []int{1, 2, 3}
		result := cloneMetadataValue(input)
		resultSlice := result.([]int)

		input[0] = 999
		if resultSlice[0] != 1 {
			t.Error("cloned int slice should not be affected by original")
		}
	})

	t.Run("clones []float64", func(t *testing.T) {
		input := []float64{1.1, 2.2, 3.3}
		result := cloneMetadataValue(input)
		resultSlice := result.([]float64)

		input[0] = 999.9
		if resultSlice[0] != 1.1 {
			t.Error("cloned float64 slice should not be affected by original")
		}
	})

	t.Run("primitives returned as-is", func(t *testing.T) {
		// Primitives are immutable, so returning as-is is fine
		if cloneMetadataValue("string") != "string" {
			t.Error("string should pass through")
		}
		if cloneMetadataValue(42) != 42 {
			t.Error("int should pass through")
		}
		if cloneMetadataValue(3.14) != 3.14 {
			t.Error("float should pass through")
		}
		if cloneMetadataValue(true) != true {
			t.Error("bool should pass through")
		}
		if cloneMetadataValue(nil) != nil {
			t.Error("nil should pass through")
		}
	})
}

func TestCloneAlert(t *testing.T) {
	t.Parallel()
	t.Run("nil alert returns empty alert", func(t *testing.T) {
		result := cloneAlert(nil)
		if result.ID != "" {
			t.Error("cloneAlert(nil) should return empty alert")
		}
	})

	t.Run("clones basic fields", func(t *testing.T) {
		now := time.Now()
		original := &alerts.Alert{
			ID:         "alert-123",
			Type:       "cpu",
			Level:      alerts.AlertLevelWarning,
			ResourceID: "vm/100",
			Message:    "CPU high",
			Value:      85.5,
			StartTime:  now,
		}

		result := cloneAlert(original)

		if result.ID != "alert-123" {
			t.Errorf("ID = %v, want alert-123", result.ID)
		}
		if result.Type != "cpu" {
			t.Errorf("Type = %v, want cpu", result.Type)
		}
		if result.Level != alerts.AlertLevelWarning {
			t.Errorf("Level = %v, want AlertLevelWarning", result.Level)
		}
		if result.ResourceID != "vm/100" {
			t.Errorf("ResourceID = %v, want vm/100", result.ResourceID)
		}
		if result.Message != "CPU high" {
			t.Errorf("Message = %v, want 'CPU high'", result.Message)
		}
		if result.Value != 85.5 {
			t.Errorf("Value = %v, want 85.5", result.Value)
		}
	})

	t.Run("deep clones AckTime", func(t *testing.T) {
		ackTime := time.Now()
		original := &alerts.Alert{
			ID:      "alert-123",
			AckTime: &ackTime,
		}

		result := cloneAlert(original)

		// Verify AckTime is cloned
		if result.AckTime == nil {
			t.Fatal("AckTime should not be nil")
		}
		if result.AckTime == original.AckTime {
			t.Error("AckTime should be a different pointer")
		}
		if !result.AckTime.Equal(*original.AckTime) {
			t.Error("AckTime values should be equal")
		}
	})

	t.Run("deep clones EscalationTimes", func(t *testing.T) {
		original := &alerts.Alert{
			ID:              "alert-123",
			EscalationTimes: []time.Time{time.Now(), time.Now().Add(time.Hour)},
		}

		result := cloneAlert(original)

		if len(result.EscalationTimes) != 2 {
			t.Fatalf("EscalationTimes length = %d, want 2", len(result.EscalationTimes))
		}

		// Modify original
		original.EscalationTimes[0] = time.Now().Add(24 * time.Hour)

		// Clone should be unaffected
		if result.EscalationTimes[0].Equal(original.EscalationTimes[0]) {
			t.Error("cloned EscalationTimes should not be affected by original modifications")
		}
	})

	t.Run("deep clones Metadata", func(t *testing.T) {
		original := &alerts.Alert{
			ID: "alert-123",
			Metadata: map[string]interface{}{
				"key": "value",
				"nested": map[string]interface{}{
					"inner": "data",
				},
			},
		}

		result := cloneAlert(original)

		// Modify original metadata
		original.Metadata["key"] = "modified"

		// Clone should be unaffected
		if result.Metadata["key"] != "value" {
			t.Error("cloned Metadata should not be affected by original modifications")
		}
	})
}

func TestCloneAlertData(t *testing.T) {
	t.Parallel()
	t.Run("handles *alerts.Alert", func(t *testing.T) {
		original := &alerts.Alert{ID: "alert-123", Message: "test"}
		result := cloneAlertData(original)

		cloned, ok := result.(alerts.Alert)
		if !ok {
			t.Fatalf("expected alerts.Alert, got %T", result)
		}
		if cloned.ID != "alert-123" {
			t.Errorf("ID = %v, want alert-123", cloned.ID)
		}
	})

	t.Run("handles alerts.Alert value", func(t *testing.T) {
		original := alerts.Alert{ID: "alert-456", Message: "test"}
		result := cloneAlertData(original)

		cloned, ok := result.(alerts.Alert)
		if !ok {
			t.Fatalf("expected alerts.Alert, got %T", result)
		}
		if cloned.ID != "alert-456" {
			t.Errorf("ID = %v, want alert-456", cloned.ID)
		}
	})

	t.Run("returns other types unchanged", func(t *testing.T) {
		// Strings, maps, etc. that aren't alerts should pass through
		result := cloneAlertData("not an alert")
		if result != "not an alert" {
			t.Errorf("non-alert data should pass through unchanged")
		}
	})
}

func TestNewHub(t *testing.T) {
	t.Parallel()
	stateGetter := func(orgID string) interface{} {
		return map[string]string{"status": "ok"}
	}

	hub := NewHub(stateGetter)

	if hub == nil {
		t.Fatal("NewHub returned nil")
	}

	if hub.clients == nil {
		t.Error("clients map should be initialized")
	}
	if hub.broadcast == nil {
		t.Error("broadcast channel should be initialized")
	}
	if hub.broadcastSeq == nil {
		t.Error("broadcastSeq channel should be initialized")
	}
	if hub.register == nil {
		t.Error("register channel should be initialized")
	}
	if hub.unregister == nil {
		t.Error("unregister channel should be initialized")
	}
	if hub.stopChan == nil {
		t.Error("stopChan should be initialized")
	}
	if hub.getState == nil {
		t.Error("getState should be set")
	}
	if len(hub.allowedOrigins) != 0 {
		t.Error("allowedOrigins should be empty by default")
	}
	if hub.coalesceWindow != 100*time.Millisecond {
		t.Errorf("coalesceWindow = %v, want 100ms", hub.coalesceWindow)
	}
}

func TestHub_SetAllowedOrigins(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)

	origins := []string{"http://localhost:3000", "https://example.com"}
	hub.SetAllowedOrigins(origins)

	hub.mu.RLock()
	defer hub.mu.RUnlock()

	if len(hub.allowedOrigins) != 2 {
		t.Errorf("allowedOrigins length = %d, want 2", len(hub.allowedOrigins))
	}
	if hub.allowedOrigins[0] != "http://localhost:3000" {
		t.Errorf("allowedOrigins[0] = %v, want http://localhost:3000", hub.allowedOrigins[0])
	}
}

func TestHub_SetAllowedOrigins_DefensiveCopy(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)
	origins := []string{"http://localhost:3000", "https://example.com"}

	hub.SetAllowedOrigins(origins)
	origins[0] = "https://mutated.example.com"

	hub.mu.RLock()
	defer hub.mu.RUnlock()

	if hub.allowedOrigins[0] != "http://localhost:3000" {
		t.Fatalf("allowedOrigins leaked caller mutation, got %q", hub.allowedOrigins[0])
	}
}

func TestHub_SetStateGetter(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)

	if hub.getState != nil {
		t.Error("getState should be nil initially when passed nil")
	}

	newGetter := func(orgID string) interface{} {
		return "new state:" + orgID
	}
	hub.SetStateGetter(newGetter)

	hub.mu.RLock()
	if hub.getState == nil {
		hub.mu.RUnlock()
		t.Error("getState should be set after SetStateGetter")
		return
	}
	hub.mu.RUnlock()
	if got := hub.getStateForClient(&Client{orgID: ""}); got != "new state:default" {
		t.Fatalf("default tenant state = %v, want %q", got, "new state:default")
	}
	if got := hub.getStateForClient(&Client{orgID: "org-123"}); got != "new state:org-123" {
		t.Fatalf("tenant state = %v, want %q", got, "new state:org-123")
	}
}

func TestHub_GetClientCount(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)

	if hub.GetClientCount() != 0 {
		t.Error("client count should be 0 initially")
	}

	// Manually add clients (bypassing register channel for unit test)
	hub.mu.Lock()
	hub.clients[&Client{id: "client-1"}] = true
	hub.clients[&Client{id: "client-2"}] = true
	hub.mu.Unlock()

	if hub.GetClientCount() != 2 {
		t.Errorf("client count = %d, want 2", hub.GetClientCount())
	}
}

func TestMessage_Fields(t *testing.T) {
	t.Parallel()
	msg := Message{
		Type:      "test",
		Data:      map[string]string{"key": "value"},
		Timestamp: "2024-01-01T00:00:00Z",
	}

	if msg.Type != "test" {
		t.Errorf("Type = %v, want test", msg.Type)
	}
	if msg.Timestamp != "2024-01-01T00:00:00Z" {
		t.Errorf("Timestamp = %v, want 2024-01-01T00:00:00Z", msg.Timestamp)
	}
}

func TestHub_CheckOrigin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		origin         string
		host           string
		allowedOrigins []string
		forwardedProto string
		forwardedHost  string
		remoteAddr     string // Simulated peer IP for CSWSH checks
		expected       bool
	}{
		// Browser-facing hub requires an explicit Origin header.
		{
			name:     "no origin header",
			origin:   "",
			host:     "localhost:8080",
			expected: false,
		},

		// Same-origin requests
		{
			name:     "same origin http",
			origin:   "http://localhost:8080",
			host:     "localhost:8080",
			expected: true,
		},
		{
			name:     "same host allowed when proxy preserves host but terminates tls upstream",
			origin:   "https://tenant.example.com",
			host:     "tenant.example.com",
			expected: true,
		},
		{
			name:     "same host with non-default port allowed when proxy preserves host",
			origin:   "https://tenant.example.com:8443",
			host:     "tenant.example.com:8443",
			expected: true,
		},
		{
			name:           "same origin with forwarded proto https",
			origin:         "https://example.com",
			host:           "example.com",
			forwardedProto: "https",
			expected:       true,
		},
		{
			name:          "same origin with forwarded host",
			origin:        "http://proxy.example.com",
			host:          "backend:8080",
			forwardedHost: "proxy.example.com",
			expected:      true,
		},

		// Wildcard allowed origins
		{
			name:           "wildcard allows any origin",
			origin:         "https://evil.com",
			host:           "localhost:8080",
			allowedOrigins: []string{"*"},
			expected:       true,
		},

		// Explicit allowed origins
		{
			name:           "explicit allowed origin matches",
			origin:         "https://app.example.com",
			host:           "localhost:8080",
			allowedOrigins: []string{"https://app.example.com"},
			expected:       true,
		},
		{
			name:           "explicit allowed origin no match",
			origin:         "https://other.example.com",
			host:           "localhost:8080",
			allowedOrigins: []string{"https://app.example.com"},
			expected:       false,
		},
		{
			name:           "multiple allowed origins - match second",
			origin:         "https://second.example.com",
			host:           "localhost:8080",
			allowedOrigins: []string{"https://first.example.com", "https://second.example.com"},
			expected:       true,
		},

		// Private network fallback (no allowed origins configured)
		// Note: remoteAddr must be private for CSWSH protection to allow
		{
			name:       "private IP 192.168.x.x allowed when no origins configured",
			origin:     "http://192.168.1.100:3000",
			host:       "localhost:8080",
			remoteAddr: "192.168.1.100:54321",
			expected:   true,
		},
		{
			name:       "private IP 10.x.x.x allowed when no origins configured",
			origin:     "http://10.0.0.50:3000",
			host:       "localhost:8080",
			remoteAddr: "10.0.0.50:54321",
			expected:   true,
		},
		{
			name:       "localhost allowed when no origins configured",
			origin:     "http://localhost:3000",
			host:       "localhost:8080",
			remoteAddr: "127.0.0.1:54321",
			expected:   true,
		},
		{
			name:       "127.0.0.1 allowed when no origins configured",
			origin:     "http://127.0.0.1:3000",
			host:       "localhost:8080",
			remoteAddr: "127.0.0.1:54321",
			expected:   true,
		},
		{
			name:       ".local domain allowed when no origins configured",
			origin:     "http://myserver.local:3000",
			host:       "localhost:8080",
			remoteAddr: "192.168.1.50:54321",
			expected:   true,
		},
		{
			name:       ".lan domain allowed when no origins configured",
			origin:     "http://myserver.lan:3000",
			host:       "localhost:8080",
			remoteAddr: "192.168.1.50:54321",
			expected:   true,
		},
		{
			name:     "public IP rejected when no origins configured",
			origin:   "http://8.8.8.8:3000",
			host:     "localhost:8080",
			expected: false,
		},
		{
			name:     "public domain rejected when no origins configured",
			origin:   "https://evil.example.com",
			host:     "localhost:8080",
			expected: false,
		},

		// HTTPS origin stripping
		{
			name:       "https origin with private IP",
			origin:     "https://192.168.1.50:443",
			host:       "localhost:8080",
			remoteAddr: "192.168.1.50:54321",
			expected:   true,
		},

		// Forwarded proto normalization
		{
			name:           "wss forwarded proto normalized to https",
			origin:         "https://example.com",
			host:           "example.com",
			forwardedProto: "wss",
			expected:       true,
		},
		{
			name:           "ws forwarded proto normalized to http",
			origin:         "http://example.com",
			host:           "example.com",
			forwardedProto: "ws",
			expected:       true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hub := NewHub(nil)
			if len(tc.allowedOrigins) > 0 {
				hub.SetAllowedOrigins(tc.allowedOrigins)
			}

			// When tests use forwarded headers, set a trusted proxy checker
			// so the hub trusts X-Forwarded-* from this peer.
			if tc.forwardedProto != "" || tc.forwardedHost != "" {
				hub.SetTrustedProxyChecker(func(ip string) bool { return true })
			}

			req := &http.Request{
				Host:       tc.host,
				Header:     make(http.Header),
				RemoteAddr: tc.remoteAddr,
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.forwardedProto != "" {
				req.Header.Set("X-Forwarded-Proto", tc.forwardedProto)
			}
			if tc.forwardedHost != "" {
				req.Header.Set("X-Forwarded-Host", tc.forwardedHost)
			}

			result := hub.checkOrigin(req)
			if result != tc.expected {
				t.Errorf("checkOrigin() = %v, want %v", result, tc.expected)
			}
		})
	}
}

func TestHub_CheckOrigin_XForwardedScheme(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)
	hub.SetTrustedProxyChecker(func(ip string) bool { return true })

	req := &http.Request{
		Host:   "example.com",
		Header: make(http.Header),
	}
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("X-Forwarded-Scheme", "https")

	result := hub.checkOrigin(req)
	if !result {
		t.Error("checkOrigin should allow same-origin with X-Forwarded-Scheme")
	}
}

func TestHub_CheckOrigin_UntrustedProxyIgnoresForwarded(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)
	// No trusted proxy checker set — forwarded headers should be ignored

	req := &http.Request{
		Host:       "backend:8080",
		Header:     make(http.Header),
		RemoteAddr: "10.0.0.5:12345",
	}
	req.Header.Set("Origin", "http://proxy.example.com")
	req.Header.Set("X-Forwarded-Host", "proxy.example.com")

	result := hub.checkOrigin(req)
	if result {
		t.Error("checkOrigin should reject forwarded headers from untrusted peers")
	}
}

func TestBroadcastCurrentStateEnqueuesLazyStateRequest(t *testing.T) {
	t.Parallel()
	getterCalls := 0
	hub := NewHub(func(orgID string) interface{} {
		getterCalls++
		return map[string]string{"org": orgID}
	})

	hub.BroadcastCurrentState()

	msg := <-hub.broadcastSeq
	if msg.Type != "rawData" {
		t.Fatalf("message type = %q, want rawData", msg.Type)
	}
	if _, ok := msg.Data.(stateBroadcastRequest); !ok {
		t.Fatalf("message data = %T, want stateBroadcastRequest", msg.Data)
	}
	if getterCalls != 0 {
		t.Fatalf("state getter called before coalesced flush: %d", getterCalls)
	}

	data, ok := hub.marshalBroadcastMessage(msg, "")
	if !ok {
		t.Fatal("expected lazy state request to marshal")
	}
	if getterCalls != 1 {
		t.Fatalf("state getter calls after marshal = %d, want 1", getterCalls)
	}

	var decoded Message
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal broadcast message: %v", err)
	}
	payload := decoded.Data.(map[string]interface{})
	if payload["org"] != "default" {
		t.Fatalf("lazy state org = %v, want default", payload["org"])
	}
}

func TestBroadcastCurrentStateToTenantResolvesTenantState(t *testing.T) {
	t.Parallel()
	var requestedOrg string
	hub := NewHub(func(orgID string) interface{} {
		requestedOrg = orgID
		return map[string]string{"org": orgID}
	})

	hub.BroadcastCurrentStateToTenant("org-123")

	tb := <-hub.tenantBroadcast
	if tb.OrgID != "org-123" {
		t.Fatalf("tenant broadcast org = %q, want org-123", tb.OrgID)
	}
	if _, ok := tb.Message.Data.(stateBroadcastRequest); !ok {
		t.Fatalf("tenant message data = %T, want stateBroadcastRequest", tb.Message.Data)
	}

	data, ok := hub.marshalBroadcastMessage(tb.Message, tb.OrgID)
	if !ok {
		t.Fatal("expected tenant lazy state request to marshal")
	}
	if requestedOrg != "org-123" {
		t.Fatalf("state getter org = %q, want org-123", requestedOrg)
	}

	var decoded Message
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal tenant broadcast message: %v", err)
	}
	payload := decoded.Data.(map[string]interface{})
	if payload["org"] != "org-123" {
		t.Fatalf("lazy tenant state org = %v, want org-123", payload["org"])
	}
}

// startStateBroadcastHarness runs the sequencer and state worker for hub and
// registers one client, optionally in a tenant.
func startStateBroadcastHarness(t *testing.T, hub *Hub, orgID string) *Client {
	t.Helper()
	client := &Client{hub: hub, send: make(chan []byte, 16), id: "state-rate-client", orgID: orgID}
	hub.mu.Lock()
	hub.clients[client] = true
	if orgID != "" {
		if hub.clientsByTenant[orgID] == nil {
			hub.clientsByTenant[orgID] = make(map[*Client]bool)
		}
		hub.clientsByTenant[orgID][client] = true
	}
	hub.mu.Unlock()
	sequencerDone := make(chan struct{})
	go func() {
		hub.runBroadcastSequencer()
		close(sequencerDone)
	}()
	go hub.runStateBroadcastWorker()
	t.Cleanup(func() {
		close(hub.stopChan)
		<-sequencerDone
		<-hub.stateBroadcastDone
	})
	return client
}

func receiveStateValue(t *testing.T, client *Client, within time.Duration) (string, bool) {
	t.Helper()
	select {
	case data := <-client.send:
		var msg Message
		if err := json.Unmarshal(data, &msg); err != nil {
			t.Fatalf("unmarshal message: %v", err)
		}
		payload, _ := msg.Data.(map[string]interface{})
		value, _ := payload["value"].(string)
		return value, true
	case <-time.After(within):
		return "", false
	}
}

// Every accepted agent report requests a state broadcast, and each broadcast
// rebuilds the full frontend state. Broadcasts to one audience are spaced by
// stateBroadcastInterval and carry the latest state (#2199).
func TestStateBroadcastsSpacedByInterval(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)
	hub.coalesceWindow = 5 * time.Millisecond
	hub.stateBroadcastInterval = 300 * time.Millisecond
	client := startStateBroadcastHarness(t, hub, "")

	hub.broadcastSeq <- Message{Type: "rawData", Data: map[string]string{"value": "first"}}
	if value, ok := receiveStateValue(t, client, time.Second); !ok || value != "first" {
		t.Fatalf("first broadcast = %q (received %v), want an immediate first broadcast", value, ok)
	}
	start := time.Now()
	for _, value := range []string{"second", "third", "fourth"} {
		hub.broadcastSeq <- Message{Type: "rawData", Data: map[string]string{"value": value}}
	}
	if value, ok := receiveStateValue(t, client, 150*time.Millisecond); ok {
		t.Fatalf("broadcast %q arrived %v after the previous one, inside the interval", value, time.Since(start))
	}
	if value, ok := receiveStateValue(t, client, 2*time.Second); !ok || value != "fourth" {
		t.Fatalf("spaced broadcast = %q (received %v), want the latest state", value, ok)
	}
	if value, ok := receiveStateValue(t, client, 100*time.Millisecond); ok {
		t.Fatalf("burst produced a second spaced broadcast %q", value)
	}
}

// A signal arriving while a broadcast is due must not push it back. With the
// earlier restart-on-signal debounce, signals closer together than the window
// postponed every broadcast until they stopped.
func TestStateBroadcastNotStarvedBySteadySignals(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)
	hub.coalesceWindow = 60 * time.Millisecond
	hub.stateBroadcastInterval = 0
	client := startStateBroadcastHarness(t, hub, "")

	stop := time.After(600 * time.Millisecond)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	received := 0
	for streaming := true; streaming; {
		select {
		case <-ticker.C:
			hub.broadcastSeq <- Message{Type: "rawData", Data: map[string]string{"value": "tick"}}
		case <-client.send:
			received++
		case <-stop:
			streaming = false
		}
	}
	if received == 0 {
		t.Fatal("no state broadcast while signals kept arriving every 10 ms")
	}
}

func TestTenantStateBroadcastsSpacedByInterval(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)
	hub.coalesceWindow = 5 * time.Millisecond
	hub.stateBroadcastInterval = 300 * time.Millisecond
	client := startStateBroadcastHarness(t, hub, "acme")

	send := func(value string) {
		hub.tenantBroadcast <- TenantBroadcast{OrgID: "acme", Message: Message{Type: "rawData", Data: map[string]string{"value": value}}}
	}
	send("first")
	if value, ok := receiveStateValue(t, client, time.Second); !ok || value != "first" {
		t.Fatalf("first tenant broadcast = %q (received %v)", value, ok)
	}
	send("second")
	send("third")
	if value, ok := receiveStateValue(t, client, 150*time.Millisecond); ok {
		t.Fatalf("tenant broadcast %q arrived inside the interval", value)
	}
	if value, ok := receiveStateValue(t, client, 2*time.Second); !ok || value != "third" {
		t.Fatalf("spaced tenant broadcast = %q (received %v), want the latest state", value, ok)
	}
}

func TestHubGlobalEventBoundary(t *testing.T) {
	t.Parallel()
	for _, messageType := range []string{
		"discovery_started", "discovery_server_found", "discovery_progress",
		"discovery_update", "discovery_complete", "node_auto_registered",
		"nodes_changed", "node_deleted", "nodes_updated", "alert", "alertResolved",
		"custom", "future_tenant_event",
	} {
		t.Run(messageType, func(t *testing.T) {
			hub := NewHub(nil)
			go hub.Run()
			t.Cleanup(hub.Stop)
			registerTenantTestClient(t, hub, "client-a", "org-a")
			other := registerTenantTestClient(t, hub, "client-b", "org-b")
			hub.BroadcastMessage(Message{
				Type: messageType,
				Data: map[string]string{"orgId": "org-a", "subnet": "192.0.2.0/24"},
			})
			assertNoClientMessage(t, other, 50*time.Millisecond)
		})
	}
}

func TestHubTenantEventDelivery(t *testing.T) {
	t.Parallel()
	for _, orgID := range []string{"org-a", "default", ""} {
		t.Run("org="+orgID, func(t *testing.T) {
			hub := NewHub(nil)
			go hub.Run()
			t.Cleanup(hub.Stop)
			owner := registerTenantTestClient(t, hub, "owner", normalizeOrgID(orgID))
			second := registerTenantTestClient(t, hub, "second", normalizeOrgID(orgID))
			other := registerTenantTestClient(t, hub, "other", "org-b")
			otherOrgID := "default"
			if normalizeOrgID(orgID) == "default" {
				otherOrgID = "org-a"
			}
			otherOrg := registerTenantTestClient(t, hub, "other-org", otherOrgID)
			for _, messageType := range []string{
				"discovery_started", "discovery_server_found", "discovery_progress",
				"discovery_update", "discovery_complete", "node_auto_registered",
				"nodes_changed", "node_deleted", "nodes_updated",
			} {
				want := Message{Type: messageType, Data: map[string]interface{}{"host": "192.0.2.10"}, Timestamp: "event-time"}
				hub.BroadcastMessageToTenant(orgID, want)
				for _, client := range []*Client{owner, second} {
					if got := readClientMessage(t, client, time.Second); !reflect.DeepEqual(got, want) {
						t.Fatalf("event changed: got %#v, want %#v", got, want)
					}
				}
			}
			// Discovery retains its existing custom envelope on the wire.
			for _, messageType := range []string{"discovery_started", "discovery_server_found", "discovery_progress", "discovery_update", "discovery_complete"} {
				hub.BroadcastToTenant(orgID, Message{Type: messageType})
				for _, client := range []*Client{owner, second} {
					got := readClientMessage(t, client, time.Second)
					payload, ok := got.Data.(map[string]interface{})
					if got.Type != "custom" || !ok || payload["type"] != messageType || got.Timestamp == "" {
						t.Fatalf("custom event changed: %#v", got)
					}
				}
			}
			assertNoClientMessage(t, other, 50*time.Millisecond)
			assertNoClientMessage(t, otherOrg, 50*time.Millisecond)
		})
	}
}

func TestHubEmptyOrgEventsBelongToDefaultTenant(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)
	go hub.Run()
	t.Cleanup(hub.Stop)
	owner := registerTenantTestClient(t, hub, "legacy", "")
	other := registerTenantTestClient(t, hub, "other", "org-b")
	hub.BroadcastAlertToTenant("", map[string]string{"id": "one"})
	hub.BroadcastAlertResolvedToTenant("", "one")
	hub.BroadcastToTenant("", map[string]string{"host": "192.0.2.10"})
	for _, want := range []string{"alert", "alertResolved", "custom"} {
		if got := readClientMessage(t, owner, time.Second); got.Type != want {
			t.Fatalf("got %q, want %q", got.Type, want)
		}
	}
	assertNoClientMessage(t, other, 50*time.Millisecond)
}

func TestHubInstanceEventsReachAllTenants(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)
	go hub.Run()
	t.Cleanup(hub.Stop)
	clients := []*Client{
		registerTenantTestClient(t, hub, "a", "org-a"),
		registerTenantTestClient(t, hub, "b", "org-b"),
		registerTenantTestClient(t, hub, "default", "default"),
	}
	for _, messageType := range []string{"ping", "settingsUpdate", "update:progress"} {
		hub.BroadcastMessage(Message{Type: messageType})
		for _, client := range clients {
			if got := readClientMessage(t, client, time.Second); got.Type != messageType {
				t.Fatalf("got %q, want %q", got.Type, messageType)
			}
		}
	}
}

// Queue all frames before starting the real writer. Revalidation only around
// the outer select would admit the second/third frame through its flush loop.
func TestClientWriterRevalidatesEveryQueuedFrame(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer close(done)
		conn, err := (&gorillawebsocket.Upgrader{}).Upgrade(w, req, nil)
		if err != nil {
			t.Error(err)
			return
		}
		client := &Client{conn: conn, send: make(chan []byte, 3), authorizeWrite: func() bool {
			return calls.Add(1) == 1
		}}
		client.send <- []byte("admitted-frame")
		client.send <- []byte("queued-after-withdrawal-1")
		client.send <- []byte("queued-after-withdrawal-2")
		client.writePump()
	}))
	defer server.Close()
	conn, _, err := gorillawebsocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, first, err := conn.ReadMessage()
	if err != nil || string(first) != "admitted-frame" {
		t.Fatalf("first frame = %q, %v", first, err)
	}
	_, second, err := conn.ReadMessage()
	var closed *gorillawebsocket.CloseError
	if !errors.As(err, &closed) || closed.Code != gorillawebsocket.ClosePolicyViolation || closed.Text != "Monitoring access ended" {
		t.Fatalf("queued write after withdrawal = %q, %v", second, err)
	}
	<-done
	if calls.Load() != 2 {
		t.Fatalf("authorization calls = %d, want one for each attempted data frame", calls.Load())
	}
}

type synctestPipeHalf struct {
	mu       sync.Mutex
	buf      []byte
	closed   bool
	readable chan struct{}
}

func newSynctestPipeHalf() *synctestPipeHalf {
	return &synctestPipeHalf{readable: make(chan struct{}, 1)}
}

func (h *synctestPipeHalf) write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return 0, io.ErrClosedPipe
	}
	h.buf = append(h.buf, p...)
	select {
	case h.readable <- struct{}{}:
	default:
	}
	return len(p), nil
}

func (h *synctestPipeHalf) close() {
	h.mu.Lock()
	if !h.closed {
		h.closed = true
		close(h.readable)
	}
	h.mu.Unlock()
}

type synctestPipeConn struct {
	rx            *synctestPipeHalf
	tx            *synctestPipeHalf
	deadlineMu    sync.Mutex
	readDeadline  time.Time
	deadlineReset chan struct{}
	closed        atomic.Bool
}

func newSynctestPipePair() (net.Conn, net.Conn) {
	a2b := newSynctestPipeHalf()
	b2a := newSynctestPipeHalf()
	return &synctestPipeConn{rx: b2a, tx: a2b, deadlineReset: make(chan struct{}, 1)},
		&synctestPipeConn{rx: a2b, tx: b2a, deadlineReset: make(chan struct{}, 1)}
}

func (c *synctestPipeConn) Read(p []byte) (int, error) {
	for {
		c.rx.mu.Lock()
		if len(c.rx.buf) > 0 {
			n := copy(p, c.rx.buf)
			c.rx.buf = c.rx.buf[n:]
			if len(c.rx.buf) > 0 {
				select {
				case c.rx.readable <- struct{}{}:
				default:
				}
			}
			c.rx.mu.Unlock()
			return n, nil
		}
		if c.rx.closed {
			c.rx.mu.Unlock()
			return 0, io.EOF
		}
		c.rx.mu.Unlock()

		c.deadlineMu.Lock()
		dl := c.readDeadline
		c.deadlineMu.Unlock()

		var timer *time.Timer
		var timerCh <-chan time.Time
		if !dl.IsZero() {
			wait := time.Until(dl)
			if wait <= 0 {
				return 0, os.ErrDeadlineExceeded
			}
			timer = time.NewTimer(wait)
			timerCh = timer.C
		}

		select {
		case _, ok := <-c.rx.readable:
			if timer != nil {
				timer.Stop()
			}
			if !ok {
				continue
			}
		case <-c.deadlineReset:
			if timer != nil {
				timer.Stop()
			}
		case <-timerCh:
			return 0, os.ErrDeadlineExceeded
		}
	}
}

func (c *synctestPipeConn) Write(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	return c.tx.write(p)
}

func (c *synctestPipeConn) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	c.tx.close()
	c.rx.close()
	return nil
}

func (c *synctestPipeConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 80}
}

func (c *synctestPipeConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 80}
}

func (c *synctestPipeConn) SetDeadline(t time.Time) error { return c.SetReadDeadline(t) }
func (c *synctestPipeConn) SetReadDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	c.readDeadline = t
	c.deadlineMu.Unlock()
	select {
	case c.deadlineReset <- struct{}{}:
	default:
	}
	return nil
}
func (c *synctestPipeConn) SetWriteDeadline(time.Time) error { return nil }

type synctestPipeListener struct {
	acceptCh chan net.Conn
	closed   chan struct{}
	once     sync.Once
}

func newSynctestPipeListener() *synctestPipeListener {
	return &synctestPipeListener{
		acceptCh: make(chan net.Conn),
		closed:   make(chan struct{}),
	}
}

func (l *synctestPipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.acceptCh:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *synctestPipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *synctestPipeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 80}
}

func (l *synctestPipeListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	clientConn, serverConn := newSynctestPipePair()
	select {
	case l.acceptCh <- serverConn:
		return clientConn, nil
	case <-l.closed:
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, ctx.Err()
	}
}

func TestClientWriterRevalidatesIdleConnection(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		done := make(chan struct{})
		listener := newSynctestPipeListener()
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			defer close(done)
			conn, err := (&gorillawebsocket.Upgrader{}).Upgrade(w, req, nil)
			if err != nil {
				t.Error(err)
				return
			}
			client := &Client{conn: conn, send: make(chan []byte), authorizeWrite: func() bool {
				calls.Add(1)
				return false
			}}
			// No data or inbound request triggers this writer: its actual existing
			// 30-second ping must revalidate before sending any keepalive.
			client.writePump()
		}))
		server.Listener = listener
		server.Start()
		defer server.Close()

		dialer := gorillawebsocket.Dialer{NetDialContext: listener.DialContext}
		conn, _, err := dialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err := conn.SetReadDeadline(time.Now().Add(45 * time.Second)); err != nil {
			t.Fatal(err)
		}
		_, body, err := conn.ReadMessage()
		var closed *gorillawebsocket.CloseError
		if !errors.As(err, &closed) || closed.Code != gorillawebsocket.ClosePolicyViolation || closed.Text != "Monitoring access ended" {
			t.Fatalf("idle withdrawal = %q, %v", body, err)
		}
		<-done
		if calls.Load() != 1 {
			t.Fatalf("idle authorization calls = %d, want 1", calls.Load())
		}
	})
}

type contextOrgAuthChecker struct {
	allow    bool
	calls    int
	lastOrg  string
	lastUser string
	sawCtx   bool
}

func (c *contextOrgAuthChecker) CanAccessOrg(string, interface{}, string) bool {
	panic("the hub must prefer the context-aware check")
}

func (c *contextOrgAuthChecker) CanAccessOrgContext(ctx context.Context, userID string, _ interface{}, orgID string) bool {
	c.calls++
	c.lastOrg = orgID
	c.lastUser = userID
	c.sawCtx = ctx != nil && auth.GetUser(ctx) == userID
	return c.allow
}

// In multi-organization mode the default organization is not open to every
// signed-in user, so the hub checks it like any other organization.
func TestHandleWebSocket_ChecksDefaultOrgForSignedInUsers(t *testing.T) {
	setAuditLogger(t, &testAuditLogger{})
	hub := NewHub(nil)
	checker := &contextOrgAuthChecker{allow: false}
	hub.SetOrgAuthChecker(checker)

	req := httptest.NewRequest(http.MethodGet, "http://example.com/ws", nil)
	req.Header.Set("X-Pulse-Org-ID", "default")
	req = req.WithContext(auth.WithUser(req.Context(), "bob"))
	rec := httptest.NewRecorder()
	hub.HandleWebSocket(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403", rec.Code)
	}
	if checker.calls != 1 || checker.lastOrg != "default" || checker.lastUser != "bob" || !checker.sawCtx {
		t.Fatalf("unexpected check: %+v", checker)
	}
}

// An installation without authentication has no principal to check.
func TestHandleWebSocket_SkipsDefaultOrgCheckWithoutPrincipal(t *testing.T) {
	t.Parallel()
	hub := NewHub(nil)
	checker := &contextOrgAuthChecker{allow: false}
	hub.SetOrgAuthChecker(checker)

	req := httptest.NewRequest(http.MethodGet, "http://example.com/ws", nil)
	req.Header.Set("X-Pulse-Org-ID", "default")
	rec := httptest.NewRecorder()
	hub.HandleWebSocket(rec, req)

	if checker.calls != 0 {
		t.Fatalf("default org without a principal must not be checked, got %d calls", checker.calls)
	}
	if rec.Code == http.StatusForbidden {
		t.Fatal("unauthenticated installation must not be refused by the org check")
	}
}

func TestClientWriterDistinguishesMembershipFromAuthenticationWithdrawal(t *testing.T) {
	t.Parallel()
	for _, authValid := range []bool{true, false} {
		t.Run(fmt.Sprint(authValid), func(t *testing.T) {
			var orgChecks atomic.Int32
			done := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(done)
				conn, err := (&gorillawebsocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				c := &Client{conn: conn, send: make(chan []byte, 2), authorizeWrite: func() bool { return authValid }, authorizeOrganization: func() bool { orgChecks.Add(1); return false }}
				c.send <- []byte("private queued frame")
				c.send <- []byte("private queued tail")
				c.writePump()
			}))
			defer server.Close()
			conn, _, err := gorillawebsocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, body, err := conn.ReadMessage()
			var closed *gorillawebsocket.CloseError
			code, reason := gorillawebsocket.ClosePolicyViolation, "Monitoring access ended"
			if authValid {
				code, reason = CloseOrganizationAccessEnded, "Organization access ended"
			}
			if !errors.As(err, &closed) || closed.Code != code || closed.Text != reason {
				t.Fatalf("queued frame = %s %v", body, err)
			}
			<-done
			if !authValid && orgChecks.Load() != 0 {
				t.Fatal("organization denial masked authentication failure")
			}
		})
	}
}
