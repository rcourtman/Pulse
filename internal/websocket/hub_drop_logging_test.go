package websocket

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

type heldDropLog struct {
	entered chan struct{}
	release chan struct{}
}

func (w heldDropLog) Write(p []byte) (int, error) {
	close(w.entered)
	<-w.release
	return len(p), nil
}

func TestSlowClientDropWarningDoesNotHoldHubLock(t *testing.T) {
	tests := []struct {
		name     string
		dispatch func(*Hub)
	}{
		{"global", func(h *Hub) { h.dispatchToClients([]byte("next"), "Dropping full client") }},
		{"tenant", func(h *Hub) { h.dispatchToTenantClients("org1", []byte("next"), "Dropping full client") }},
		{"state delta", func(h *Hub) { h.dispatchCurrentStateSnapshot(map[string]int{"counter": 2}, "org1") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hub := NewHub(nil)
			client := &Client{hub: hub, id: "slow", orgID: "org1", send: make(chan []byte, 1)}
			if _, sent, err := client.queueFullState("initialState", map[string]int{"counter": 1}); err != nil || !sent {
				t.Fatalf("initial state: sent=%v err=%v", sent, err)
			}
			hub.clients[client] = true
			hub.clientsByTenant[client.orgID] = map[*Client]bool{client: true}

			writer := heldDropLog{entered: make(chan struct{}), release: make(chan struct{})}
			original := log.Logger
			log.Logger = zerolog.New(writer).Level(zerolog.WarnLevel)

			done := make(chan struct{})
			go func() {
				defer close(done)
				tt.dispatch(hub)
			}()
			defer func() {
				close(writer.release)
				<-done
				log.Logger = original
			}()

			select {
			case <-writer.entered:
			case <-done:
				t.Fatal("slow-client warning was not written")
			case <-time.After(time.Second):
				t.Fatal("slow-client warning did not reach sink")
			}

			// The monitoring poll cycle's GetClientCount needs this read lock.
			// Fail without waiting for that call when the warning owns the lock.
			if !hub.mu.TryRLock() {
				t.Fatal("blocked slow-client warning holds hub lock needed by poll client count")
			}
			hub.mu.RUnlock()
			if count := hub.GetClientCount(); count != 0 {
				t.Fatalf("poll client count = %d; want 0 after drop", count)
			}
			if count := hub.GetTenantClientCount(client.orgID); count != 0 {
				t.Fatalf("tenant client count = %d; want 0 after drop", count)
			}
			select {
			case <-client.lifecycleSignal():
			default:
				t.Fatal("dropped client lifetime still active")
			}
			if !client.closed.Load() {
				t.Fatal("dropped client send queue still open")
			}
		})
	}
}
