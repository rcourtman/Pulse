package notifications

import (
	"net"
	"net/http"
	"net/textproto"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// plaintextMailServer takes mail and any login, and does not know STARTTLS. The
// returned function stops it and lists the SMTP commands it was given.
func plaintextMailServer(t *testing.T) (EmailConfig, func() []string) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	var mu sync.Mutex
	var commands []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
			conn := textproto.NewConn(raw)
			_ = conn.PrintfLine("220 localhost ESMTP")
			for {
				line, err := conn.ReadLine()
				if err != nil {
					break
				}
				command, _, _ := strings.Cut(line, " ")
				mu.Lock()
				commands = append(commands, command)
				mu.Unlock()
				switch command {
				case "EHLO":
					_ = conn.PrintfLine("250-localhost\r\n250 AUTH PLAIN")
				case "AUTH":
					_ = conn.PrintfLine("235 OK")
				case "MAIL", "RCPT":
					_ = conn.PrintfLine("250 OK")
				case "DATA":
					_ = conn.PrintfLine("354 Go on")
					_, _ = conn.ReadDotBytes()
					_ = conn.PrintfLine("250 Accepted")
				case "QUIT":
					_ = conn.PrintfLine("221 Bye")
				default:
					_ = conn.PrintfLine("502 Unknown command")
				}
			}
			_ = conn.Close()
		}
	}()
	stop := sync.OnceFunc(func() { _ = listener.Close(); <-done })
	t.Cleanup(stop)
	return EmailConfig{Enabled: true, SMTPHost: "127.0.0.1", SMTPPort: listener.Addr().(*net.TCPAddr).Port,
			From: "pulse@example.test", To: []string{"ops@example.test"}, Username: "user", Password: "password"},
		func() []string {
			stop()
			mu.Lock()
			defer mu.Unlock()
			return commands
		}
}

// With STARTTLS on, a mail server that does not offer encryption must not get
// the password or the message in the clear.
func TestStartTLSNeverFallsBackToAnUnencryptedLogin(t *testing.T) {
	t.Parallel()
	for name, action := range map[string]func(*EnhancedEmailManager) error{
		"delivery":        func(m *EnhancedEmailManager) error { return m.SendEmailWithRetry("test", "<p>test</p>", "test") },
		"connection test": func(m *EnhancedEmailManager) error { return m.TestConnection() },
	} {
		t.Run(name, func(t *testing.T) {
			config, received := plaintextMailServer(t)
			require.NoError(t, action(NewEnhancedEmailManager(EmailProviderConfig{EmailConfig: config})))
			require.Contains(t, received(), "AUTH", "the server must be able to take the login when encryption is off")

			config, received = plaintextMailServer(t)
			require.Error(t, action(NewEnhancedEmailManager(EmailProviderConfig{EmailConfig: config, StartTLS: true})))
			commands := received()
			require.NotContains(t, commands, "AUTH", "the password was sent unencrypted")
			require.NotContains(t, commands, "DATA", "the message was sent unencrypted")
		})
	}
}

// The Apprise API key and alert text go only to a server whose certificate
// checks out, unless the user turned that check off.
func TestAppriseChecksTheServerCertificate(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := newIPv4TLSServer(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	t.Cleanup(server.Close)
	m := newGapManager(t)
	config := AppriseConfig{Enabled: true, Mode: AppriseModeHTTP, ServerURL: server.URL, APIKey: "key"}

	require.Error(t, m.SendTestAppriseWithConfig(config))
	require.Zero(t, requests.Load(), "an untrusted server got the message")

	config.SkipTLSVerify = true
	require.NoError(t, m.SendTestAppriseWithConfig(config))
	require.Equal(t, int32(1), requests.Load())
}

// Taking a range off the private webhook list stops delivery there at once,
// also to a receiver that was reached a moment ago.
func TestRemovedPrivateRangeIsNoLongerReachable(t *testing.T) {
	t.Parallel()
	receiver := newGapReceiver(t)
	for name, ranges := range map[string]string{"cleared": "", "replaced": "10.0.0.0/8"} {
		t.Run(name, func(t *testing.T) {
			m := newGapManager(t)
			hook := WebhookConfig{ID: "ops", Name: "ops", URL: receiver.url + "/ops", Enabled: true}
			require.NoError(t, m.SendTestWebhook(hook))
			require.Len(t, receiver.take()["/ops"], 1)

			require.NoError(t, m.UpdateAllowedPrivateCIDRs(ranges))
			require.Error(t, m.SendTestWebhook(hook))
			require.Error(t, m.ValidateWebhookURL(hook.URL))
			require.Empty(t, receiver.take())
		})
	}
}
