package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/stretchr/testify/mock"
)

// returnedResponse notices writes that arrive after its handler returned. In a
// real server such a write can reach a recycled buffer and end the process.
type returnedResponse struct {
	*httptest.ResponseRecorder
	returned *atomic.Bool
	late     *atomic.Int64
}

func (w returnedResponse) Write(data []byte) (int, error) {
	runtime.Gosched()
	if w.returned.Load() {
		w.late.Add(1)
		return len(data), nil
	}
	return w.ResponseRecorder.Write(data)
}

func TestAssistantStreamsWriteNothingAfterTheyEnd(t *testing.T) {
	previous := chatStreamHeartbeatInterval
	chatStreamHeartbeatInterval = time.Microsecond
	t.Cleanup(func() { chatStreamHeartbeatInterval = previous })

	service := new(MockAIService)
	service.On("IsRunning").Return(true)
	service.On("ExecuteStream", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	chatHandler := newTestAIHandler(&config.Config{}, nil, nil)
	chatHandler.defaultService = service

	for name, serve := range map[string]http.HandlerFunc{
		"chat": chatHandler.HandleChat,
		"execute": func(w http.ResponseWriter, _ *http.Request) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			stream := newLegacyAssistantSSEWriter(w, w.(http.Flusher), http.NewResponseController(w), cancel, false)
			stream.start(ctx)
			defer stream.stop()
			stream.writeTerminalPayload(map[string]string{"type": "done"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			var late atomic.Int64
			for range 300 {
				w := returnedResponse{httptest.NewRecorder(), new(atomic.Bool), &late}
				serve(w, httptest.NewRequest(http.MethodPost, "/api/ai/chat", strings.NewReader(`{"prompt":"hi","session_id":"s"}`)))
				w.returned.Store(true)
				runtime.Gosched()
			}
			if n := late.Load(); n != 0 {
				t.Fatalf("%d writes reached a response whose handler had returned", n)
			}
		})
	}
}
