package relay

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rs/zerolog"
)

func TestCompanionClientAutoSyncAndChunkedHTTPProxy(t *testing.T) {
	t.Parallel()
	largeBody := bytes.Repeat([]byte("PULSE-COMPANION-PAYLOAD-"), 5000) // ~120KB > 64KB frame

	var gotProxySecret, gotCookie string
	localHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotProxySecret = r.Header.Get("X-Proxy-Secret")
		gotCookie = r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "application/javascript")
		w.Header().Set("Set-Cookie", "pulse_session=ok; Path=/; HttpOnly")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(largeBody)
	})

	var mu sync.Mutex
	var receivedCfg *CompanionConfigPayload
	var receivedChunks []CompanionHTTPResponse
	doneCh := make(chan struct{})

	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		// 1. Read REGISTER and reply REGISTER_ACK
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		regFrame, err := DecodeFrame(msg)
		if err != nil || regFrame.Type != FrameRegister {
			return
		}
		ackFrame, _ := NewControlFrame(FrameRegisterAck, 0, RegisterAckPayload{
			InstanceID:   "relay_companion_test",
			SessionToken: "sess-1",
			ExpiresAt:    time.Now().Add(time.Hour).Unix(),
		})
		ackBytes, _ := EncodeFrame(ackFrame)
		_ = conn.WriteMessage(websocket.BinaryMessage, ackBytes)

		// 2. Read auto-synced COMPANION_CONFIG and reply COMPANION_STATUS
		_, msg, err = conn.ReadMessage()
		if err != nil {
			return
		}
		cfgFrame, err := DecodeFrame(msg)
		if err != nil || cfgFrame.Type != FrameCompanionConfig {
			return
		}
		var cfgPayload CompanionConfigPayload
		_ = UnmarshalControlPayload(cfgFrame.Payload, &cfgPayload)
		mu.Lock()
		receivedCfg = &cfgPayload
		mu.Unlock()

		statusFrame, _ := NewControlFrame(FrameCompanionStatus, 0, CompanionStatusPayload{
			InstanceID:           "relay_companion_test",
			WatchdogEnabled:      cfgPayload.WatchdogEnabled,
			GraceSeconds:         cfgPayload.GraceSeconds,
			WebhookConfigured:    cfgPayload.WebhookURL != "",
			State:                "online",
			BrowserRemoteEnabled: cfgPayload.BrowserRemoteEnabled,
			BrowserRemoteBaseURL: "https://relay.pulserelay.pro/remote/relay_companion_test/",
		})
		statusBytes, _ := EncodeFrame(statusFrame)
		_ = conn.WriteMessage(websocket.BinaryMessage, statusBytes)

		// 3. Send COMPANION_HTTP request and collect chunked responses
		httpReqFrame, _ := NewControlFrame(FrameCompanionHTTP, 0, CompanionHTTPRequest{
			ID:     "req-large-1",
			Method: http.MethodGet,
			Path:   "/assets/index.js",
			Headers: map[string][]string{
				"Cookie":         {"pulse_session=user-cookie"},
				"X-Proxy-Secret": {"must-be-stripped"},
			},
		})
		httpReqBytes, _ := EncodeFrame(httpReqFrame)
		_ = conn.WriteMessage(websocket.BinaryMessage, httpReqBytes)

		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			f, err := DecodeFrame(msg)
			if err != nil || f.Type != FrameCompanionHTTP {
				continue
			}
			var chunk CompanionHTTPResponse
			if err := UnmarshalControlPayload(f.Payload, &chunk); err != nil {
				continue
			}
			mu.Lock()
			receivedChunks = append(receivedChunks, chunk)
			mu.Unlock()
			if chunk.Done {
				close(doneCh)
				return
			}
		}
	}))
	defer relaySrv.Close()

	wsURL := "ws" + strings.TrimPrefix(relaySrv.URL, "http")
	client := NewClient(Config{
		Enabled:   true,
		ServerURL: wsURL,
		Companion: CompanionConfig{
			WatchdogEnabled:      true,
			GraceSeconds:         180,
			WebhookURL:           "https://ntfy.sh/test-topic",
			WebhookFormat:        "ntfy",
			InstanceLabel:        "Lab Pulse",
			BrowserRemoteEnabled: true,
		},
	}, ClientDeps{
		LicenseTokenFunc: func() string { return "test-license-token" },
		TokenValidator:   func(string) bool { return true },
		LocalAddr:        "127.0.0.1:7655",
		LocalHandler:     localHandler,
	}, zerolog.Nop())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = client.Run(ctx) }()

	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for chunked COMPANION_HTTP response")
	}

	// Wait briefly for COMPANION_STATUS processing
	deadline := time.Now().Add(time.Second)
	for client.CompanionStatus() == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	client.Close()

	mu.Lock()
	defer mu.Unlock()
	if receivedCfg == nil || !receivedCfg.WatchdogEnabled || receivedCfg.GraceSeconds != 180 {
		t.Fatalf("unexpected auto-synced config: %+v", receivedCfg)
	}
	status := client.CompanionStatus()
	if status == nil || status.State != "online" || !status.BrowserRemoteEnabled {
		t.Fatalf("unexpected stored companion status: %+v", status)
	}
	if len(receivedChunks) < 3 {
		t.Fatalf("expected multi-chunk response (>=3 chunks), got %d", len(receivedChunks))
	}
	var assembled bytes.Buffer
	for i, c := range receivedChunks {
		if i == 0 && c.Status != http.StatusOK {
			t.Fatalf("first chunk status = %d, want 200", c.Status)
		}
		if c.Body != "" {
			decoded, err := base64.StdEncoding.DecodeString(c.Body)
			if err != nil {
				t.Fatalf("decode chunk %d: %v", i, err)
			}
			assembled.Write(decoded)
		}
	}
	if !bytes.Equal(assembled.Bytes(), largeBody) {
		t.Fatalf("assembled body length %d != want %d", assembled.Len(), len(largeBody))
	}
	if gotProxySecret != "" {
		t.Errorf("X-Proxy-Secret leaked to local handler: %q", gotProxySecret)
	}
	if gotCookie != "pulse_session=user-cookie" {
		t.Errorf("expected Cookie forwarded, got %q", gotCookie)
	}
}

func TestCompanionHTTPFailClosedWhenDisabled(t *testing.T) {
	t.Parallel()
	proxy := NewHTTPProxyWithLocalHandler("127.0.0.1:7655", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("local handler should not be invoked when browser remote access is disabled")
	}), zerolog.Nop())
	defer proxy.Close()

	client := &Client{
		proxy:  proxy,
		logger: zerolog.Nop(),
		companionCfg: CompanionConfig{
			BrowserRemoteEnabled: false,
		},
	}

	reqFrame, _ := NewControlFrame(FrameCompanionHTTP, 0, CompanionHTTPRequest{
		ID:     "req-blocked",
		Method: http.MethodGet,
		Path:   "/",
	})
	sendCh := make(chan []byte, 4)
	limiter := make(chan struct{}, 2)
	var wg sync.WaitGroup
	client.handleCompanionHTTPFrame(context.Background(), reqFrame, sendCh, limiter, &wg)
	wg.Wait()

	select {
	case raw := <-sendCh:
		out, err := DecodeFrame(raw)
		if err != nil {
			t.Fatalf("decode response frame: %v", err)
		}
		var resp CompanionHTTPResponse
		if err := UnmarshalControlPayload(out.Payload, &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if resp.Status != http.StatusForbidden || !resp.Done {
			t.Fatalf("expected 403 Done response, got %+v", resp)
		}
	default:
		t.Fatal("expected immediate 403 response frame")
	}
}
