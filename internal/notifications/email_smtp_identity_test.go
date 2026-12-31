package notifications

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestValidSMTPDomainAndEHLOHostnameResolution(t *testing.T) {
	t.Parallel()

	t.Run("validSMTPDomain accepts FQDNs and rejects non-FQDN or invalid values", func(t *testing.T) {
		t.Parallel()
		validCases := map[string]string{
			"pulse.example.com":        "pulse.example.com",
			" MAIL.EXAMPLE.COM. ":      "mail.example.com",
			"node-1.sub.example.co.uk": "node-1.sub.example.co.uk",
			"pulse.local":              "pulse.local",
			"xn--bcher-kva.example":    "xn--bcher-kva.example",
			"123.example.com":          "123.example.com",
			"host1.home.arpa":          "host1.home.arpa",
		}
		for input, want := range validCases {
			got, ok := validSMTPDomain(input)
			require.True(t, ok, "expected %q to be valid", input)
			require.Equal(t, want, got)
		}

		longLabel := strings.Repeat("a", 64) + ".example.com"
		longDomain := strings.Repeat("a.", 128) + "com"
		invalidCases := []string{
			"",
			"   ",
			"localhost",
			"localhost.",
			"LOCALHOST",
			"localhost.localdomain",
			"app.localhost",
			"pulse",
			"a8f3d12c9b04",
			"127.0.0.1",
			"192.168.1.50",
			"-bad.example.com",
			"bad-.example.com",
			"bad_host.example.com",
			"has space.example.com",
			"foo..example.com",
			".example.com",
			"[127.0.0.1]",
			longLabel,
			longDomain,
		}
		for _, input := range invalidCases {
			got, ok := validSMTPDomain(input)
			require.False(t, ok, "expected %q to be rejected (got %q)", input, got)
			require.Empty(t, got)
		}
	})

	t.Run("resolveSMTPEHLOHostname prefers FQDN host then From domain then fallback", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name      string
			localHost string
			fromRaw   string
			want      string
		}{
			{
				name:      "valid FQDN hostname wins",
				localHost: "monitor.homelab.example",
				fromRaw:   "Pulse <alerts@ops.example.com>",
				want:      "monitor.homelab.example",
			},
			{
				name:      "bare Docker container ID falls back to From domain",
				localHost: "a8f3d12c9b04",
				fromRaw:   "Pulse <alerts@ops.example.com>",
				want:      "ops.example.com",
			},
			{
				name:      "bare LXC hostname falls back to From domain",
				localHost: "pulse",
				fromRaw:   "alerts@corp.example.org",
				want:      "corp.example.org",
			},
			{
				name:      "localhost.localdomain falls back to From domain",
				localHost: "localhost.localdomain",
				fromRaw:   "alerts@corp.example.org",
				want:      "corp.example.org",
			},
			{
				name:      "bare hostname with non-FQDN From falls back to pulse.local",
				localHost: "pulse",
				fromRaw:   "root@localhost",
				want:      fallbackSMTPDomain,
			},
			{
				name:      "empty hostname and empty From fall back to pulse.local",
				localHost: "",
				fromRaw:   "",
				want:      fallbackSMTPDomain,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				require.Equal(t, tc.want, resolveSMTPEHLOHostname(tc.localHost, tc.fromRaw))
			})
		}
	})
}

func TestBuildEmailMessageIDUsesFQDNAndStaysUnique(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 19, 18, 30, 0, 123456789, time.UTC)
	from, err := mail.ParseAddress("Pulse Alerts <alerts@ops.example.com>")
	require.NoError(t, err)
	to, err := mail.ParseAddress("oncall@ops.example.com")
	require.NoError(t, err)
	addresses := resolvedEmailAddresses{from: from, to: []*mail.Address{to}}
	threadID := alertThreadMessageID("alert-1", now.Add(-time.Minute))

	for _, withAttachment := range []bool{false, true} {
		label := "multipart-alternative"
		if withAttachment {
			label = "multipart-mixed"
		}
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			var attachments []EmailAttachment
			if withAttachment {
				attachments = []EmailAttachment{{
					Filename:    "report.txt",
					ContentType: "text/plain",
					Data:        []byte("synthetic report"),
				}}
			}

			firstRaw, err := buildMultipartEmailMessageWithAttachments(addresses, "Alert", "<p>body</p>", "body", attachments, emailMessageIdentity{threadID: threadID}, now)
			require.NoError(t, err)
			secondRaw, err := buildMultipartEmailMessageWithAttachments(addresses, "Alert", "<p>body</p>", "body", attachments, emailMessageIdentity{threadID: threadID}, now)
			require.NoError(t, err)

			firstMsg, err := mail.ReadMessage(bytes.NewReader(firstRaw))
			require.NoError(t, err)
			secondMsg, err := mail.ReadMessage(bytes.NewReader(secondRaw))
			require.NoError(t, err)

			firstID := firstMsg.Header.Get("Message-ID")
			secondID := secondMsg.Header.Get("Message-ID")
			require.True(t, strings.HasPrefix(firstID, "<") && strings.HasSuffix(firstID, "@ops.example.com>"), "got %q", firstID)
			require.True(t, strings.HasPrefix(secondID, "<") && strings.HasSuffix(secondID, "@ops.example.com>"), "got %q", secondID)
			require.NotContains(t, firstID, "@pulse-monitoring")
			require.NotEqual(t, firstID, secondID, "same-timestamp sends must not share a Message-ID")
			require.NotEqual(t, threadID, firstID)
			require.Equal(t, threadID, firstMsg.Header.Get("In-Reply-To"))
			require.Equal(t, threadID, firstMsg.Header.Get("References"))
		})
	}

	t.Run("non-FQDN From address still yields an FQDN Message-ID", func(t *testing.T) {
		t.Parallel()
		localFrom, err := mail.ParseAddress("root@localhost")
		require.NoError(t, err)
		msgID := (emailMessageIdentity{}).messageID(localFrom, now)
		require.True(t, strings.HasPrefix(msgID, "<") && strings.HasSuffix(msgID, ">"), "got %q", msgID)
		inner := strings.TrimSuffix(strings.TrimPrefix(msgID, "<"), ">")
		_, domain, ok := strings.Cut(inner, "@")
		require.True(t, ok, "got %q", msgID)
		_, valid := validSMTPDomain(domain)
		require.True(t, valid, "expected valid FQDN domain in %q", msgID)
		require.NotEqual(t, "pulse-monitoring", domain)
	})
}

func TestQueuedEmailMessageIDFollowsTheDeliveryAcrossAttempts(t *testing.T) {
	t.Parallel()
	cfg, trace := strictSMTPReceiver(t, "plain", "", 0)
	at := time.Now().UTC().Add(-time.Hour)
	first := &alerts.Alert{ID: "database", StartTime: at, Level: alerts.AlertLevelWarning, ResourceName: "db"}
	second := &alerts.Alert{ID: "cache", StartTime: at, Level: alerts.AlertLevelWarning, ResourceName: "cache"}
	send := func(queueID string, event notificationEvent, members ...*alerts.Alert) mail.Header {
		t.Helper()
		// Do not share any manager state across attempts.
		manager := &NotificationManager{}
		job := notificationDeliveryJob{
			Type: "email", Event: event, QueueID: queueID, EmailConfig: &cfg.EmailConfig,
			Alerts: members, ResolvedAt: at.Add(time.Minute),
		}
		require.NoError(t, manager.sendAlertEmail(job))
		_, _, messages, _ := trace.snapshot()
		require.NotEmpty(t, messages)
		msg, err := mail.ReadMessage(bytes.NewReader(messages[len(messages)-1]))
		require.NoError(t, err)
		return msg.Header
	}

	firing := send("original", eventAlert, first)
	id := firing.Get("Message-ID")
	require.True(t, strings.HasSuffix(id, "@ops.example.test>"))
	require.NotContains(t, id, "original")
	require.NotContains(t, id, first.ID)
	require.Equal(t, id, send("original", eventAlert, first).Get("Message-ID"))
	thread := alertThreadMessageID(first.ID, at)
	require.Equal(t, thread, firing.Get("References"))
	require.NotEqual(t, id, thread)
	reminder := send("reminder", eventAlert, first)
	recovery := send("recovery", eventResolved, first)
	require.Equal(t, thread, reminder.Get("In-Reply-To"))
	require.Equal(t, thread, recovery.Get("In-Reply-To"))
	require.NotEqual(t, id, reminder.Get("Message-ID"))
	require.NotEqual(t, id, recovery.Get("Message-ID"))
	require.NotEqual(t, reminder.Get("Message-ID"), recovery.Get("Message-ID"))
	require.Equal(t, recovery.Get("Message-ID"), send("recovery", eventResolved, first).Get("Message-ID"))

	group := send("batch", eventAlert, first, second)
	require.Empty(t, group.Get("References"))
	require.Equal(t, group.Get("Message-ID"), send("batch", eventAlert, second, first).Get("Message-ID"))
	require.NotEqual(t, group.Get("Message-ID"), send("batch", eventAlert, first).Get("Message-ID"))
	later := *first
	later.StartTime = at.Add(time.Nanosecond)
	require.NotEqual(t, id, send("original", eventAlert, &later).Get("Message-ID"))
	higher := *first
	higher.Level = alerts.AlertLevelCritical
	require.NotEqual(t, id, send("original", eventAlert, &higher).Get("Message-ID"))
	require.NotEqual(t, send("", eventAlert, first).Get("Message-ID"), send("", eventAlert, first).Get("Message-ID"))
}

type strictSMTPTrace struct {
	mu          sync.Mutex
	ehloHosts   []string
	authMechs   []string
	messages    [][]byte
	connections int
}

func (tr *strictSMTPTrace) snapshot() (ehloHosts, authMechs []string, messages [][]byte, connections int) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	ehloHosts = append([]string(nil), tr.ehloHosts...)
	authMechs = append([]string(nil), tr.authMechs...)
	messages = make([][]byte, len(tr.messages))
	for i, m := range tr.messages {
		messages[i] = append([]byte(nil), m...)
	}
	return ehloHosts, authMechs, messages, tr.connections
}

// strictSMTPReceiver mirrors Postfix's reject_non_fqdn_helo_hostname and
// RFC 5322 Message-ID checks, refusing EHLO localhost or bare hostnames with
// 504 5.5.2 and refusing non-FQDN Message-ID headers with 550 5.7.1.
func strictSMTPReceiver(t *testing.T, mode, authLine string, ehloReplyCode int) (EmailProviderConfig, *strictSMTPTrace) {
	t.Helper()
	certificate := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	tlsConfig := certificate.TLS.Clone()
	certificate.Close()

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)

	trace := &strictSMTPTrace{}
	var sessions sync.WaitGroup
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			raw, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			trace.mu.Lock()
			trace.connections++
			trace.mu.Unlock()

			sessions.Add(1)
			go func() {
				defer sessions.Done()
				defer raw.Close()
				_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
				wire := raw
				if mode == "TLS" {
					wire = tls.Server(raw, tlsConfig)
				}
				conn := textproto.NewConn(wire)
				if conn.PrintfLine("220 strict.mx.example.test ESMTP") != nil {
					return
				}
				upgraded := mode == "TLS"
				for {
					line, readErr := conn.ReadLine()
					if readErr != nil {
						return
					}
					command, argument, _ := strings.Cut(line, " ")
					switch strings.ToUpper(command) {
					case "EHLO", "HELO":
						host := strings.TrimSpace(argument)
						trace.mu.Lock()
						trace.ehloHosts = append(trace.ehloHosts, host)
						trace.mu.Unlock()
						if ehloReplyCode != 0 {
							_ = conn.PrintfLine("%d EHLO rejected by policy", ehloReplyCode)
							continue
						}
						if _, ok := validSMTPDomain(host); !ok {
							_ = conn.PrintfLine("504 5.5.2 <%s>: Helo command rejected: need fully-qualified hostname", host)
							continue
						}
						if mode == "STARTTLS" && !upgraded {
							if conn.PrintfLine("250-strict.mx.example.test\r\n250 STARTTLS") != nil {
								return
							}
						} else if authLine != "" {
							if conn.PrintfLine("250-strict.mx.example.test\r\n250 %s", authLine) != nil {
								return
							}
						} else {
							if conn.PrintfLine("250 strict.mx.example.test") != nil {
								return
							}
						}
					case "STARTTLS":
						if upgraded {
							_ = conn.PrintfLine("503 Already using TLS")
							continue
						}
						if conn.PrintfLine("220 Ready for TLS") != nil {
							return
						}
						conn = textproto.NewConn(tls.Server(raw, tlsConfig))
						upgraded = true
					case "AUTH":
						mech, initial, _ := strings.Cut(argument, " ")
						trace.mu.Lock()
						trace.authMechs = append(trace.authMechs, mech)
						trace.mu.Unlock()
						switch mech {
						case "PLAIN":
							if !strings.Contains(authLine, "PLAIN") {
								_ = conn.PrintfLine("504 5.7.4 Unrecognized authentication type")
								continue
							}
							decoded, decErr := base64.StdEncoding.DecodeString(initial)
							if decErr != nil || string(decoded) != "\x00synthetic-user\x00synthetic-password" {
								_ = conn.PrintfLine("535 Authentication failed")
								continue
							}
							_ = conn.PrintfLine("235 Authentication succeeded")
						case "LOGIN":
							if !strings.Contains(authLine, "LOGIN") {
								_ = conn.PrintfLine("504 5.7.4 Unrecognized authentication type")
								continue
							}
							if conn.PrintfLine("334 VXNlcm5hbWU6") != nil {
								return
							}
							uLine, uErr := conn.ReadLine()
							if uErr != nil {
								return
							}
							if conn.PrintfLine("334 UGFzc3dvcmQ6") != nil {
								return
							}
							pLine, pErr := conn.ReadLine()
							if pErr != nil {
								return
							}
							uBytes, _ := base64.StdEncoding.DecodeString(uLine)
							pBytes, _ := base64.StdEncoding.DecodeString(pLine)
							if string(uBytes) != "synthetic-user" || string(pBytes) != "synthetic-password" {
								_ = conn.PrintfLine("535 Authentication failed")
								continue
							}
							_ = conn.PrintfLine("235 Authentication succeeded")
						default:
							_ = conn.PrintfLine("504 5.7.4 Unrecognized authentication type")
						}
					case "MAIL", "RCPT":
						if conn.PrintfLine("250 OK") != nil {
							return
						}
					case "DATA":
						if conn.PrintfLine("354 End data with <CR><LF>.<CR><LF>") != nil {
							return
						}
						body, dataErr := conn.ReadDotBytes()
						if dataErr != nil {
							return
						}
						parsed, parseErr := mail.ReadMessage(bytes.NewReader(body))
						if parseErr != nil {
							_ = conn.PrintfLine("550 5.7.1 Unparseable message")
							continue
						}
						msgID := strings.TrimSpace(parsed.Header.Get("Message-ID"))
						inner := strings.TrimSuffix(strings.TrimPrefix(msgID, "<"), ">")
						_, domain, hasAt := strings.Cut(inner, "@")
						if !hasAt || !strings.HasPrefix(msgID, "<") || !strings.HasSuffix(msgID, ">") {
							_ = conn.PrintfLine("550 5.7.1 Message-ID header is invalid")
							continue
						}
						if _, validDomain := validSMTPDomain(domain); !validDomain {
							_ = conn.PrintfLine("550 5.7.1 Message-ID domain must be a valid FQDN")
							continue
						}
						trace.mu.Lock()
						trace.messages = append(trace.messages, body)
						trace.mu.Unlock()
						if conn.PrintfLine("250 Queued") != nil {
							return
						}
					case "QUIT":
						_ = conn.PrintfLine("221 Bye")
						return
					default:
						_ = conn.PrintfLine("500 Unknown command")
						return
					}
				}
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
		sessions.Wait()
	})

	host, portText, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	port, err := strconv.Atoi(portText)
	require.NoError(t, err)

	username, password := "", ""
	if authLine != "" {
		username = "synthetic-user"
		password = "synthetic-password"
	}

	return EmailProviderConfig{
		EmailConfig: EmailConfig{
			SMTPHost: host,
			SMTPPort: port,
			From:     "Pulse <alerts@ops.example.test>",
			To:       []string{"oncall@ops.example.test"},
			Username: username,
			Password: password,
			TLS:      mode == "TLS",
			StartTLS: mode == "STARTTLS",
		},
		StartTLS:      mode == "STARTTLS",
		AuthRequired:  authLine != "",
		SkipTLSVerify: mode != "plain",
		MaxRetries:    2,
		RetryDelay:    0,
	}, trace
}

func TestSMTPEHLORejectsLocalhostAcrossTransportsAndConnectionTest(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"plain", "TLS", "STARTTLS"} {
		t.Run(mode+"/docker-bare-hostname", func(t *testing.T) {
			t.Parallel()
			cfg, trace := strictSMTPReceiver(t, mode, "AUTH PLAIN", 0)
			manager := NewEnhancedEmailManager(cfg)
			manager.localHostname = func() (string, error) { return "a8f3d12c9b04", nil }

			require.NoError(t, manager.TestConnection())
			require.NoError(t, manager.SendEmailWithRetry("Strict MTA test 1", "<p>hello</p>", "hello"))
			require.NoError(t, manager.SendEmailWithRetry("Strict MTA test 2", "<p>hello</p>", "hello"))

			ehloHosts, _, messages, _ := trace.snapshot()
			wantEHLOs := 3
			if mode == "STARTTLS" {
				// Pre-STARTTLS and post-STARTTLS EHLO on every connection.
				wantEHLOs = 6
			}
			require.Len(t, ehloHosts, wantEHLOs)
			for _, host := range ehloHosts {
				require.Equal(t, "ops.example.test", host)
			}
			require.Len(t, messages, 2)

			firstMsg, err := mail.ReadMessage(bytes.NewReader(messages[0]))
			require.NoError(t, err)
			secondMsg, err := mail.ReadMessage(bytes.NewReader(messages[1]))
			require.NoError(t, err)
			require.NotEqual(t, firstMsg.Header.Get("Message-ID"), secondMsg.Header.Get("Message-ID"))
			require.True(t, strings.HasSuffix(firstMsg.Header.Get("Message-ID"), "@ops.example.test>"))
		})
	}

	t.Run("valid FQDN local hostname is sent in EHLO while Message-ID keeps sender domain", func(t *testing.T) {
		t.Parallel()
		cfg, trace := strictSMTPReceiver(t, "plain", "", 0)
		manager := NewEnhancedEmailManager(cfg)
		manager.localHostname = func() (string, error) { return "pulse.homelab.example", nil }

		require.NoError(t, manager.SendEmailWithRetry("FQDN host test", "<p>ok</p>", "ok"))
		require.NoError(t, manager.SendEmailWithAttachments("FQDN attachment test", "<p>ok</p>", "ok", []EmailAttachment{{
			Filename:    "report.csv",
			ContentType: "text/csv",
			Data:        []byte("host,status\nnode1,ok\n"),
		}}))

		ehloHosts, _, messages, _ := trace.snapshot()
		require.Equal(t, []string{"pulse.homelab.example", "pulse.homelab.example"}, ehloHosts)
		require.Len(t, messages, 2)
		firstParsed, err := mail.ReadMessage(bytes.NewReader(messages[0]))
		require.NoError(t, err)
		secondParsed, err := mail.ReadMessage(bytes.NewReader(messages[1]))
		require.NoError(t, err)
		require.True(t, strings.HasSuffix(firstParsed.Header.Get("Message-ID"), "@ops.example.test>"))
		require.True(t, strings.HasSuffix(secondParsed.Header.Get("Message-ID"), "@ops.example.test>"))
		require.NotEqual(t, firstParsed.Header.Get("Message-ID"), secondParsed.Header.Get("Message-ID"))
	})

	t.Run("EHLO policy failures retain SMTP failure classification and retry bounds", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			code        int
			wantClass   NotificationFailureClass
			wantAttempt int
		}{
			{"permanent 504 stops on first attempt", 504, NotificationFailureConfiguration, 1},
			{"transient 421 exhausts retry budget", 421, NotificationFailureServerError, 3},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				cfg, trace := strictSMTPReceiver(t, "plain", "", tc.code)
				manager := NewEnhancedEmailManager(cfg)
				manager.localHostname = func() (string, error) { return "pulse.homelab.example", nil }

				err := manager.SendEmailWithRetry("EHLO failure test", "<p>ok</p>", "ok")
				require.Error(t, err)
				require.Equal(t, tc.wantClass, ClassifyNotificationFailureError(err))
				_, _, _, conns := trace.snapshot()
				require.Equal(t, tc.wantAttempt, conns)
			})
		}
	})
}

func TestSMTPNegotiatesLegacyAuthEqualsAdvertisements(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		authLine string
		wantMech string
	}{
		{
			name:     "AUTH=LOGIN only selects LOGIN",
			authLine: "AUTH=LOGIN",
			wantMech: "LOGIN",
		},
		{
			name:     "AUTH=PLAIN LOGIN prefers PLAIN",
			authLine: "AUTH=PLAIN LOGIN",
			wantMech: "PLAIN",
		},
		{
			name:     "AUTH=LOGIN PLAIN prefers PLAIN",
			authLine: "AUTH=LOGIN PLAIN",
			wantMech: "PLAIN",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, trace := strictSMTPReceiver(t, "STARTTLS", tc.authLine, 0)
			manager := NewEnhancedEmailManager(cfg)
			manager.localHostname = func() (string, error) { return "pulse", nil }

			require.NoError(t, manager.TestConnection())
			require.NoError(t, manager.SendEmailWithRetry("Legacy AUTH= test", "<p>ok</p>", "ok"))

			_, mechs, messages, _ := trace.snapshot()
			require.Equal(t, []string{tc.wantMech, tc.wantMech}, mechs)
			require.Len(t, messages, 1)
		})
	}
}
