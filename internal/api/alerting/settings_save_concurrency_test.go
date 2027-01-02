package alerting

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// stalledBody is a request body whose client sends nothing until another
// request has been answered.
type stalledBody struct {
	io.Reader
	once      sync.Once
	meanwhile func()
}

func (b *stalledBody) Read(p []byte) (int, error) {
	b.once.Do(b.meanwhile)
	return b.Reader.Read(p)
}

func TestStalledNotificationSaveDoesNotBlockOtherSaves(t *testing.T) {
	t.Parallel()
	for name, save := range map[string]func(*NotificationHandlers) http.HandlerFunc{
		"email":          func(h *NotificationHandlers) http.HandlerFunc { return h.UpdateEmailConfig },
		"apprise":        func(h *NotificationHandlers) http.HandlerFunc { return h.UpdateAppriseConfig },
		"create webhook": func(h *NotificationHandlers) http.HandlerFunc { return h.CreateWebhook },
		"update webhook": func(h *NotificationHandlers) http.HandlerFunc { return h.UpdateWebhook },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := NewNotificationHandlers(nil, nil)
			body := &stalledBody{Reader: strings.NewReader("not json"), meanwhile: func() {
				answered := make(chan struct{})
				go func() {
					defer close(answered)
					h.DeleteWebhook(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/api/notifications/webhooks/other", nil))
				}()
				select {
				case <-answered:
				case <-time.After(10 * time.Second):
					t.Error("another save waited for a client that had not finished sending its request")
				}
			}}
			response := httptest.NewRecorder()
			save(h)(response, httptest.NewRequest(http.MethodPut, "/api/notifications/webhooks/slow", body))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
			}
		})
	}
}
