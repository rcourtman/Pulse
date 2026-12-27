package websocket

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func dialSharedFrameClient(t *testing.T, server *httptest.Server, org string, compressed bool) *websocket.Conn {
	t.Helper()
	dialer := websocket.Dialer{EnableCompression: compressed}
	conn, _, err := dialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"?org_id="+org, http.Header{"Origin": {server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func readFrameOfType(t *testing.T, conn *websocket.Conn, want string) []byte {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("waiting for %s: %v", want, err)
		}
		var message Message
		if err := json.Unmarshal(data, &message); err != nil {
			t.Fatal(err)
		}
		if message.Type == want {
			return data
		}
	}
}

// Dashboards that connect together share one initial state and later deltas,
// whether or not they negotiated compression, and keep their organization's.
func TestDashboardsShareInitialStateAndDeltas(t *testing.T) {
	var builds, sequence atomic.Int64
	sequence.Store(1)
	hub := NewHub(func(orgID string) interface{} {
		builds.Add(1)
		state := benchmarkFrontendState(200)
		state.LastUpdate = sequence.Load()
		state.Resources = append([]models.ResourceFrontend(nil), state.Resources...)
		state.Resources[0].Name = orgID
		state.Resources[0].LastSeen = sequence.Load()
		return state
	})
	go hub.Run()
	server := httptest.NewServer(http.HandlerFunc(hub.HandleWebSocket))
	defer hub.Stop()
	defer server.Close()

	// Hold the build slot so that every client is waiting when it is released.
	if !hub.acquireStateBuildSlot(nil) {
		t.Fatal("state build slot unavailable")
	}
	conns := []*websocket.Conn{
		dialSharedFrameClient(t, server, "default", true),
		dialSharedFrameClient(t, server, "default", true),
		dialSharedFrameClient(t, server, "default", false),
	}
	other := dialSharedFrameClient(t, server, "other", true)
	deadline := time.Now().Add(20 * time.Second)
	for {
		hub.initialStateMu.Lock()
		waiting := len(hub.initialStateWaiting["default"]) + len(hub.initialStateWaiting["other"])
		hub.initialStateMu.Unlock()
		if waiting == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d clients waiting, want 4", waiting)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Changed after they asked: the shared state must be built after this.
	sequence.Store(2)
	hub.releaseStateBuildSlot()

	first := readFrameOfType(t, conns[0], "initialState")
	for _, conn := range conns[1:] {
		if !bytes.Equal(first, readFrameOfType(t, conn, "initialState")) {
			t.Fatal("clients received different initial states")
		}
	}
	if !bytes.Contains(first, []byte(`"lastUpdate":2`)) || !bytes.Contains(first, []byte(`"name":"default"`)) {
		t.Fatal("initial state is stale or belongs to another organization")
	}
	if !bytes.Contains(readFrameOfType(t, other, "initialState"), []byte(`"name":"other"`)) {
		t.Fatal("organization received another organization's state")
	}
	if got := builds.Load(); got != 2 {
		t.Fatalf("built the state %d times for two organizations, want 2", got)
	}

	sequence.Store(3)
	hub.BroadcastCurrentStateToTenant("default")
	delta := readFrameOfType(t, conns[0], "rawData")
	if !bytes.Contains(delta, []byte(`"lastSeen":3`)) {
		t.Fatalf("delta does not carry the new reading: %s", delta)
	}
	for _, conn := range conns[1:] {
		if !bytes.Equal(delta, readFrameOfType(t, conn, "rawData")) {
			t.Fatal("clients received different deltas")
		}
	}

	hub.mu.RLock()
	defer hub.mu.RUnlock()
	for client := range hub.clients {
		client.sharedFrames.Range(func(_, _ any) bool {
			t.Error("a written frame is still retained")
			return false
		})
	}
}

// A client that leaves while waiting must not be served or remembered, and
// must not take the state away from the others.
func TestInitialStateWaiterThatLeavesIsForgotten(t *testing.T) {
	hub := NewHub(func(string) interface{} { return benchmarkFrontendState(2) })
	gone := &Client{id: "gone", orgID: "default", send: make(chan []byte, 1)}
	departed := &Client{id: "departed", orgID: "default", send: make(chan []byte, 1)}
	stays := &Client{id: "stays", orgID: "default", send: make(chan []byte, 1)}
	hub.clients[stays] = true
	hub.awaitInitialState(gone)
	hub.awaitInitialState(departed)
	hub.awaitInitialState(stays)
	hub.forgetInitialState(gone)

	// The departed client's turn still serves the one that stayed.
	results := hub.buildAndQueueInitialStates(departed)
	if len(results) != 2 || results[0].registered || !results[1].sent {
		t.Fatalf("results = %+v", results)
	}
	if len(gone.send) != 0 || len(departed.send) != 0 || len(stays.send) != 1 {
		t.Fatal("state went to the wrong clients")
	}
	if results := hub.buildAndQueueInitialStates(stays); results != nil || len(stays.send) != 1 {
		t.Fatal("a served client was served twice")
	}
	if len(hub.initialStateWaiting) != 0 {
		t.Fatal("waiting list was not emptied")
	}
}
