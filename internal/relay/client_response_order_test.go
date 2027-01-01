package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
)

func responseOrderChannel(t *testing.T) (instance, app *ChannelEncryption) {
	t.Helper()
	instancePriv, err := GenerateEphemeralKeyPair()
	if err != nil {
		t.Fatalf("instance key pair: %v", err)
	}
	appPriv, err := GenerateEphemeralKeyPair()
	if err != nil {
		t.Fatalf("app key pair: %v", err)
	}
	instance, err = DeriveChannelKeys(instancePriv, appPriv.PublicKey(), true)
	if err != nil {
		t.Fatalf("instance channel keys: %v", err)
	}
	app, err = DeriveChannelKeys(appPriv, instancePriv.PublicKey(), false)
	if err != nil {
		t.Fatalf("app channel keys: %v", err)
	}
	return instance, app
}

// assertResponsesReadable reads queued DATA frames as the app would: in the
// order they were queued, refusing any nonce older than one already seen.
func assertResponsesReadable(t *testing.T, app *ChannelEncryption, sendCh <-chan []byte, want int) {
	t.Helper()
	answered := make(map[string]struct{}, want)
	for i := 0; i < want; i++ {
		var raw []byte
		select {
		case raw = <-sendCh:
		default:
			t.Fatalf("queued %d responses, want %d", i, want)
		}
		frame, err := DecodeFrame(raw)
		if err != nil {
			t.Fatalf("decode frame %d: %v", i, err)
		}
		plain, err := app.Decrypt(frame.Payload)
		if err != nil {
			t.Fatalf("app refused response %d of %d: %v", i+1, want, err)
		}
		var resp ProxyResponse
		if err := json.Unmarshal(plain, &resp); err != nil {
			t.Fatalf("unmarshal response %d: %v", i, err)
		}
		answered[resp.ID] = struct{}{}
	}
	if len(answered) != want {
		t.Fatalf("answered %d requests, want %d", len(answered), want)
	}
}

// The app drops a response whose nonce is older than one it already read, so
// responses must be queued in the order in which their nonces were assigned.
func TestClient_ConcurrentResponsesStayReadable(t *testing.T) {
	t.Parallel()
	const (
		rounds   = 10
		requests = 48
	)

	// Hold every response until the whole batch is in flight, so that all
	// handlers encrypt and queue at the same moment.
	var mu sync.Mutex
	arrived, release := 0, make(chan struct{})
	largeBody := strings.Repeat("x", 40*1024)
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gate := release
		arrived++
		if arrived == requests {
			close(release)
			arrived, release = 0, make(chan struct{})
		}
		mu.Unlock()
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
		if strings.HasSuffix(r.URL.Path, "/large") {
			_, _ = io.WriteString(w, largeBody)
		}
	})

	logger := zerolog.New(io.Discard)
	proxy := NewHTTPProxyWithLocalHandler("127.0.0.1:1", api, logger)
	defer proxy.Close()

	for round := 0; round < rounds; round++ {
		instance, app := responseOrderChannel(t)
		client := &Client{
			proxy:  proxy,
			logger: logger,
			channels: map[uint32]*channelState{
				7: {apiToken: "valid-token", authenticated: true, encryption: instance},
			},
		}
		sendCh := make(chan []byte, 2*requests) // handlers wait when it is nearly full
		limiter := make(chan struct{}, requests)
		var handlers sync.WaitGroup
		for i := 0; i < requests; i++ {
			path := "/api/small"
			if i%2 == 0 {
				path = "/api/large"
			}
			request, err := json.Marshal(ProxyRequest{ID: fmt.Sprintf("req-%d", i), Method: http.MethodGet, Path: path})
			if err != nil {
				t.Fatalf("marshal request: %v", err)
			}
			encrypted, err := app.Encrypt(request)
			if err != nil {
				t.Fatalf("encrypt request: %v", err)
			}
			client.handleData(context.Background(), NewFrame(FrameData, 7, encrypted), sendCh, limiter, &handlers)
		}
		handlers.Wait()
		assertResponsesReadable(t, app, sendCh, requests)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// A refused request is answered from the read pump while handlers are still
// answering earlier ones. The log line is where the other response gets in.
func TestClient_RefusalsDoNotOvertakeOtherResponses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		refuse func(*Client, []byte, *ChannelEncryption, chan<- []byte)
	}{
		{"overloaded", func(c *Client, p []byte, enc *ChannelEncryption, sendCh chan<- []byte) {
			c.handleOverloadedData(7, p, enc, sendCh)
		}},
		{"rate limited", func(c *Client, p []byte, enc *ChannelEncryption, sendCh chan<- []byte) {
			c.handleRateLimitedData(7, p, enc, sendCh)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			instance, app := responseOrderChannel(t)
			sendCh := make(chan []byte, 2)
			client := &Client{}
			interrupted := false
			client.logger = zerolog.New(writerFunc(func(p []byte) (int, error) {
				if !interrupted {
					interrupted = true
					tc.refuse(client, []byte(`{"id":"second"}`), instance, sendCh)
				}
				return len(p), nil
			}))
			client.proxy = NewHTTPProxy("127.0.0.1:1", zerolog.New(io.Discard))
			defer client.proxy.Close()

			tc.refuse(client, []byte(`{"id":"first"}`), instance, sendCh)
			assertResponsesReadable(t, app, sendCh, 2)
		})
	}
}
