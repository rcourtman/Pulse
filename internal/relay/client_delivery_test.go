package relay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// newDeliveryTestClient returns a client that serves handler in process, with
// one authenticated, encrypted channel, and the app's side of that channel.
func newDeliveryTestClient(t *testing.T, channelID uint32, handler http.HandlerFunc) (*Client, *ChannelEncryption) {
	t.Helper()
	instanceEnc, appEnc := responseOrderChannel(t)
	logger := zerolog.New(io.Discard)
	state := newRelayChannelState("token")
	state.encryption = instanceEnc
	client := &Client{
		proxy:    NewHTTPProxyWithLocalHandler("127.0.0.1:7655", handler, logger),
		logger:   logger,
		channels: map[uint32]*channelState{channelID: state},
	}
	t.Cleanup(client.proxy.Close)
	return client, appEnc
}

func encryptedRequestFrame(t *testing.T, channelID uint32, appEnc *ChannelEncryption, id, method, path string) Frame {
	t.Helper()
	payload, err := json.Marshal(ProxyRequest{ID: id, Method: method, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := appEnc.Encrypt(payload)
	if err != nil {
		t.Fatal(err)
	}
	return NewFrame(FrameData, channelID, encrypted)
}

func TestClient_LongStreamArrivesWhole(t *testing.T) {
	const events = 1000
	client, appEnc := newDeliveryTestClient(t, 7, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < events; i++ {
			_, _ = fmt.Fprintf(w, "data: %d\n\n", i)
		}
	})
	sendCh := make(chan []byte, sendChBufferSize)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	client.handleData(ctx, encryptedRequestFrame(t, 7, appEnc, "stream", http.MethodPost, "/api/ai/chat"), sendCh, make(chan struct{}, 1), &wg)
	go func() {
		wg.Wait()
		close(sendCh)
	}()

	next, done, queueFilled := 0, false, false
	for data := range sendCh {
		queueFilled = queueFilled || len(sendCh) == cap(sendCh)
		time.Sleep(100 * time.Microsecond)
		frame, err := DecodeFrame(data)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := appEnc.Decrypt(frame.Payload)
		if err != nil {
			t.Fatal(err)
		}
		var resp ProxyResponse
		if err := json.Unmarshal(payload, &resp); err != nil {
			t.Fatal(err)
		}
		if resp.StreamDone {
			done = true
			continue
		}
		if resp.Body == "" {
			continue
		}
		event, _ := base64.StdEncoding.DecodeString(resp.Body)
		if want := fmt.Sprintf("data: %d", next); string(event) != want {
			t.Fatalf("event = %q, want %q", event, want)
		}
		next++
	}
	if next != events || !done {
		t.Fatalf("received %d of %d events, done=%v", next, events, done)
	}
	if queueFilled {
		t.Fatal("the stream left no room in the queue for control frames")
	}
}

func TestClient_ChannelCloseEndsReadsAndKeepsChanges(t *testing.T) {
	for _, tc := range []struct {
		method    string
		wantEnded bool
	}{
		{http.MethodGet, true},
		{http.MethodPost, false},
	} {
		t.Run(tc.method, func(t *testing.T) {
			started := make(chan struct{})
			ended := make(chan struct{})
			client, appEnc := newDeliveryTestClient(t, 7, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				close(started)
				<-r.Context().Done()
				close(ended)
			})
			ctx, cancel := context.WithCancel(context.Background())
			var wg sync.WaitGroup
			defer wg.Wait()
			defer cancel()
			client.handleData(ctx, encryptedRequestFrame(t, 7, appEnc, "1", tc.method, "/api/test"), make(chan []byte, sendChBufferSize), make(chan struct{}, 1), &wg)
			<-started

			closeFrame, err := NewControlFrame(FrameChannelClose, 7, ChannelClosePayload{ChannelID: 7, Reason: "app closed"})
			if err != nil {
				t.Fatal(err)
			}
			client.handleChannelClose(closeFrame)
			wait := 2 * time.Second
			if !tc.wantEnded {
				wait = 100 * time.Millisecond
			}
			gotEnded := false
			select {
			case <-ended:
				gotEnded = true
			case <-time.After(wait):
			}
			if gotEnded != tc.wantEnded {
				t.Fatalf("request ended when its channel closed = %v, want %v", gotEnded, tc.wantEnded)
			}
		})
	}
}
