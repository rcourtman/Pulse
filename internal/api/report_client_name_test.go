package api

import (
	"net"
	"net/http"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/require"
)

// One mail server message, returned as the client sent it.
func captureReportEmail(t *testing.T) (notifications.EmailConfig, <-chan string) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	messages := make(chan string, 1)
	go func() {
		wire, err := listener.Accept()
		if err != nil {
			return
		}
		defer wire.Close()
		_ = wire.SetDeadline(time.Now().Add(10 * time.Second))
		conn := textproto.NewConn(wire)
		_ = conn.PrintfLine("220 localhost")
		for {
			line, err := conn.ReadLine()
			if err != nil {
				return
			}
			if !strings.HasPrefix(line, "DATA") {
				_ = conn.PrintfLine("250 OK")
				continue
			}
			_ = conn.PrintfLine("354 Send message")
			body, err := conn.ReadDotBytes()
			if err != nil {
				return
			}
			messages <- string(body)
			_ = conn.PrintfLine("250 OK")
		}
	}()
	return notifications.EmailConfig{
		Enabled: true, SMTPHost: "127.0.0.1", SMTPPort: listener.Addr().(*net.TCPAddr).Port,
		From: "pulse@example.test", To: []string{"noc@example.test"},
	}, messages
}

func TestScheduledReportEmailNamesTheClient(t *testing.T) {
	t.Setenv("PULSE_TENANT_ID", "t-ACME")
	t.Setenv("PULSE_TENANT_NAME", "Acme Dental")
	h, p, _, ctx, s := reportDeliveryFixture(t)
	cfg, messages := captureReportEmail(t)
	require.NoError(t, p.SaveEmailConfig(cfg))
	require.NoError(t, p.SaveReportScheduleStore(config.ReportScheduleStore{Schedules: []config.ReportSchedule{s}}))
	require.Equal(t, http.StatusOK, runDeliveryRequest(h, ctx, false).Code)
	select {
	case message := <-messages:
		require.Contains(t, message, "Subject: [Acme Dental] Pulse report: "+s.Name)
		require.Contains(t, message, "Your scheduled Pulse report for Acme Dental is ready.")
	case <-time.After(5 * time.Second):
		t.Fatal("no email arrived")
	}
}
