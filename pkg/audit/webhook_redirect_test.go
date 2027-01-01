package audit

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

type redirectingReceiver struct {
	status   int
	received []string
}

func (r *redirectingReceiver) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}
	if req.URL.Path == "/hook" {
		response.StatusCode = r.status
		response.Header.Set("Location", "/hook/")
		return response, nil
	}
	r.received = append(r.received, string(body))
	return response, nil
}

// Following a 301, 302 or 303 turns the event into an empty GET. That must be
// reported as a failure. A 307 or 308 repeats the event itself.
func TestAuditWebhookRedirectNeverCountsAnEmptyRequestAsDelivery(t *testing.T) {
	original := resolveWebhookIPs
	defer func() { resolveWebhookIPs = original }()
	resolveWebhookIPs = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	event := Event{ID: "event-1", EventType: "login", Timestamp: time.Now()}
	for _, status := range []int{301, 302, 303, 307, 308} {
		w := NewWebhookDelivery(nil)
		receiver := &redirectingReceiver{status: status}
		w.client.Transport = receiver
		err := w.deliver(context.Background(), "https://siem.example.com/hook", event)
		if status >= 307 {
			if err != nil || len(receiver.received) != 1 || !strings.Contains(receiver.received[0], "event-1") {
				t.Errorf("%d: err = %v, received %q, want the event", status, err, receiver.received)
			}
			continue
		}
		if err == nil || len(receiver.received) != 0 {
			t.Errorf("%d: err = %v, received %q, want a failed delivery and no second request", status, err, receiver.received)
		}
	}
}
