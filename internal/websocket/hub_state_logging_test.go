package websocket

import (
	"bytes"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

type blockedStateResultLog struct {
	message []byte
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (w *blockedStateResultLog) Write(p []byte) (int, error) {
	if bytes.Contains(p, w.message) {
		w.once.Do(func() { close(w.entered) })
		<-w.release
	}
	return len(p), nil
}

func TestClientStateResultLoggingDoesNotHoldBuildSlot(t *testing.T) {
	for _, tc := range []struct {
		name, logMessage string
		initial          bool
	}{
		{"initial state sent", "initial state sent", true},
		{"requested state dropped", "Failed to queue requestData state response", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHub(func(string) interface{} { return map[string]int{"counter": 7} })
			first := &Client{hub: h, id: "first", send: make(chan []byte, 2)}
			next := &Client{hub: h, id: "next", send: make(chan []byte, 2)}
			h.clients[first], h.clients[next] = true, true
			writer := &blockedStateResultLog{
				message: []byte(tc.logMessage),
				entered: make(chan struct{}),
				release: make(chan struct{}),
			}
			original := log.Logger
			log.Logger = zerolog.New(writer).Level(zerolog.InfoLevel)

			completed := make(chan struct{})
			nextCompleted := make(chan struct{})
			nextStarted := false
			defer func() {
				close(writer.release)
				<-completed
				if nextStarted {
					<-nextCompleted
				}
				log.Logger = original
			}()
			go func() {
				defer close(completed)
				if tc.initial {
					h.sendInitialState(first)
					return
				}
				first.send <- []byte("queued frame 1")
				first.send <- []byte("queued frame 2")
				h.sendRequestedState(first)
			}()

			select {
			case <-writer.entered:
			case <-completed:
				t.Fatal("first state send finished without reaching the blocked result log")
			case <-time.After(5 * time.Second):
				t.Fatal("first state send did not reach its result log")
			}
			if tc.initial {
				// The next client is waiting on a post-send log, not useful
				// snapshot work: the first already has welcome and initial state.
				assertQueuedStateFrame(t, first, "welcome")
				assertQueuedStateFrame(t, first, "initialState")
			}

			nextStarted = true
			go func() {
				defer close(nextCompleted)
				h.sendRequestedState(next)
			}()
			select {
			case <-nextCompleted:
			case <-time.After(2 * time.Second):
				t.Fatal("another client could not build state while the first result log was blocked")
			}
			assertQueuedStateFrame(t, next, "rawData")
		})
	}
}

func assertQueuedStateFrame(t *testing.T, c *Client, want string) {
	t.Helper()
	select {
	case frame := <-c.send:
		var message Message
		if err := json.Unmarshal(frame, &message); err != nil || message.Type != want {
			t.Fatalf("frame = %q (decode: %v), want %q", frame, err, want)
		}
	default:
		t.Fatalf("no frame queued, want %q", want)
	}
}
