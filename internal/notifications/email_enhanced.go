package notifications

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

type EmailAttachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// loginAuth implements the SMTP LOGIN authentication mechanism.
// Many mail servers (notably Microsoft 365) advertise only AUTH LOGIN
// and reject AUTH PLAIN with "504 5.7.4 Unrecognized authentication type".
type loginAuth struct {
	username, password string
	step               uint8
}

// LoginAuth returns an Auth that implements the LOGIN authentication mechanism.
func LoginAuth(username, password string) smtp.Auth {
	return &loginAuth{username: username, password: password}
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	a.step = 0
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		if a.step != 2 {
			return nil, FailfWithClass(NotificationFailureAuthentication, "SMTP LOGIN ended before credentials were exchanged")
		}
		return nil, nil
	}
	// LOGIN sends username then password. Challenges are opaque display text,
	// not protocol tokens, and must not enter diagnostics or select credentials.
	switch a.step {
	case 0:
		a.step++
		return []byte(a.username), nil
	case 1:
		a.step++
		return []byte(a.password), nil
	default:
		return nil, FailfWithClass(NotificationFailureAuthentication, "SMTP LOGIN received an extra challenge")
	}
}

// plainAuth implements SMTP PLAIN authentication without requiring TLS.
// Go's built-in smtp.PlainAuth refuses to send credentials over unencrypted
// connections to non-localhost hosts. This implementation allows authenticated
// SMTP over unencrypted connections when the user has explicitly configured
// no TLS/STARTTLS — which is a conscious security decision on their part.
type plainAuth struct {
	identity, username, password string
}

func (a *plainAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	resp := []byte(a.identity + "\x00" + a.username + "\x00" + a.password)
	return "PLAIN", resp, nil
}

func (a *plainAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		return nil, FailfWithClass(NotificationFailureAuthentication, "unexpected server challenge")
	}
	return nil, nil
}

func sanitizeEmailHeaderValue(value string) string {
	clean := strings.ReplaceAll(value, "\r", " ")
	clean = strings.ReplaceAll(clean, "\n", " ")
	return strings.TrimSpace(clean)
}

// RFC 2047 encoding keeps non-ASCII host/resource names readable without
// requiring SMTPUTF8. Fold only at spaces (including between encoded words),
// never inside a character or encoded word. Short ASCII subjects are unchanged.
func emailSubjectHeader(subject string) string {
	clean := sanitizeEmailHeaderValue(subject)
	encoded := mime.QEncoding.Encode("UTF-8", clean)
	if encoded == clean && strings.Contains(clean, "=?") {
		// The standard encoder leaves printable ASCII unchanged. A literal
		// encoded-word in a supplied name would then be decoded as syntax by
		// mail clients, changing the identity. Wrap it once, in <=75-byte
		// encoded words. This branch is ASCII-only, so byte cuts are safe.
		var words []string
		for len(clean) > 0 {
			end := min(45, len(clean))
			words = append(words, "=?UTF-8?b?"+base64.StdEncoding.EncodeToString([]byte(clean[:end]))+"?=")
			clean = clean[end:]
		}
		encoded = strings.Join(words, " ")
	}
	var header strings.Builder
	column := len("Subject: ")
	for i, word := range strings.Split(encoded, " ") {
		space := ""
		if i > 0 {
			space = " "
		}
		if column+len(space)+len(word) > 78 {
			space = "\r\n "
			column = 1
		}
		header.WriteString(space)
		header.WriteString(word)
		column += len(word)
		if space == " " {
			column++
		}
	}
	return header.String()
}

type resolvedEmailAddresses struct {
	from    *mail.Address
	to      []*mail.Address
	replyTo *mail.Address
	refused []string
}

func resolveEmailAddress(fieldName, value string) (*mail.Address, error) {
	addr, err := mail.ParseAddress(strings.TrimSpace(value))
	if err != nil {
		return nil, FailfWithClass(NotificationFailureConfiguration, "invalid %s address %q: %w", fieldName, value, err)
	}
	return addr, nil
}

func resolveRecipientAddresses(values []string) ([]*mail.Address, error) {
	if len(values) == 0 {
		return nil, FailfWithClass(NotificationFailureConfiguration, "at least one recipient address is required")
	}

	resolved := make([]*mail.Address, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for i, value := range values {
		addr, err := resolveEmailAddress("recipient", value)
		if err != nil {
			return nil, fmt.Errorf("recipient %d: %w", i+1, err)
		}
		// Apply the same case rule as normalizeEmailConfig to the parsed
		// mailbox. Keep the first name for both the To header and envelope.
		key := strings.ToLower(addr.Address)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		resolved = append(resolved, addr)
	}
	return resolved, nil
}

func (e *EnhancedEmailManager) resolveEmailAddresses() (resolvedEmailAddresses, error) {
	from, err := resolveEmailAddress("from", e.config.From)
	if err != nil {
		return resolvedEmailAddresses{}, err
	}

	to, err := resolveRecipientAddresses(e.config.To)
	if err != nil {
		return resolvedEmailAddresses{}, err
	}

	to, refused, err := e.recoveryRecipients.selectRecipients(to)
	if err != nil {
		return resolvedEmailAddresses{}, err
	}

	var replyTo *mail.Address
	if strings.TrimSpace(e.config.ReplyTo) != "" {
		replyTo, err = resolveEmailAddress("reply-to", e.config.ReplyTo)
		if err != nil {
			return resolvedEmailAddresses{}, err
		}
	}

	return resolvedEmailAddresses{
		from:    from,
		to:      to,
		replyTo: replyTo,
		refused: refused,
	}, nil
}

func formatHeaderAddresses(addresses []*mail.Address) string {
	if len(addresses) == 0 {
		return ""
	}

	formatted := make([]string, 0, len(addresses))
	for _, addr := range addresses {
		formatted = append(formatted, addr.String())
	}
	return strings.Join(formatted, ", ")
}

func envelopeRecipients(addresses []*mail.Address) []string {
	recipients := make([]string, 0, len(addresses))
	for _, addr := range addresses {
		recipients = append(recipients, addr.Address)
	}
	return recipients
}

func normalizeEmailBodyLineEndings(body string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	return strings.ReplaceAll(body, "\n", "\r\n")
}

func writeMultipartBodyPart(writer *multipart.Writer, contentType, body string) error {
	headers := make(textproto.MIMEHeader)
	headers.Set("Content-Type", fmt.Sprintf("%s; charset=UTF-8", contentType))
	headers.Set("Content-Transfer-Encoding", "quoted-printable")

	part, err := writer.CreatePart(headers)
	if err != nil {
		return fmt.Errorf("create %s part: %w", contentType, err)
	}

	encoder := quotedprintable.NewWriter(part)
	if _, err := encoder.Write([]byte(normalizeEmailBodyLineEndings(body))); err != nil {
		_ = encoder.Close()
		return fmt.Errorf("encode %s part: %w", contentType, err)
	}
	if err := encoder.Close(); err != nil {
		return fmt.Errorf("finalize %s part: %w", contentType, err)
	}

	return nil
}

// alertThreadMessageID derives a deterministic RFC 5322 message ID for an
// alert incident (alert ID + firing start time). Emails about the incident
// carry it in In-Reply-To/References so clients thread the firing,
// re-notification, and resolved messages together. It is never used as a
// Message-ID: re-notified incidents send multiple emails, and providers that
// de-duplicate on Message-ID would silently drop the repeats.
func alertThreadMessageID(alertID string, startTime time.Time) string {
	sum := sha256.Sum256([]byte(alertID + "|" + strconv.FormatInt(startTime.UnixNano(), 10)))
	return fmt.Sprintf("<pulse-alert-%s@pulse-monitoring>", hex.EncodeToString(sum[:12]))
}

func writeEmailThreadingHeaders(message *bytes.Buffer, threadID string) error {
	threadID = sanitizeEmailHeaderValue(threadID)
	if threadID == "" {
		return nil
	}
	if _, err := fmt.Fprintf(message, "In-Reply-To: %s\r\n", threadID); err != nil {
		return fmt.Errorf("write in-reply-to header: %w", err)
	}
	if _, err := fmt.Fprintf(message, "References: %s\r\n", threadID); err != nil {
		return fmt.Errorf("write references header: %w", err)
	}
	return nil
}

const fallbackSMTPDomain = "pulse.local"

var emailMessageIDFallbackSeq atomic.Uint64

// validSMTPDomain checks whether candidate is a syntactically valid ASCII FQDN
// suitable for RFC 5321 EHLO and RFC 5322 Message-ID headers. Bare hostnames
// (such as "localhost" or a Docker container ID), localhost subdomains, and
// bare IPv4 quads are rejected so strict MTAs do not refuse the session or
// message with 504/501/550 errors.
func validSMTPDomain(candidate string) (string, bool) {
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(candidate), "."))
	if len(domain) == 0 || len(domain) > 253 || !strings.Contains(domain, ".") {
		return "", false
	}
	if domain == "localhost" || domain == "localhost.localdomain" || strings.HasSuffix(domain, ".localhost") {
		return "", false
	}
	labels := strings.Split(domain, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return "", false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return "", false
			}
		}
	}
	// Require at least one letter in the top-level label so bare IPv4 quads
	// (like 127.0.0.1) are not emitted as domain names.
	tld := labels[len(labels)-1]
	hasLetter := false
	for i := 0; i < len(tld); i++ {
		if tld[i] >= 'a' && tld[i] <= 'z' {
			hasLetter = true
			break
		}
	}
	if !hasLetter {
		return "", false
	}
	return domain, true
}

func emailAddressDomain(addr *mail.Address) string {
	if addr == nil {
		return ""
	}
	at := strings.LastIndex(addr.Address, "@")
	if at < 0 || at+1 >= len(addr.Address) {
		return ""
	}
	domain, ok := validSMTPDomain(addr.Address[at+1:])
	if !ok {
		return ""
	}
	return domain
}

func configuredSenderDomain(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil {
		return ""
	}
	return emailAddressDomain(addr)
}

func resolveSMTPEHLOHostname(localHost, fromRaw string) string {
	if domain, ok := validSMTPDomain(localHost); ok {
		return domain
	}
	if domain := configuredSenderDomain(fromRaw); domain != "" {
		return domain
	}
	return fallbackSMTPDomain
}

type emailMessageIdentity struct {
	threadID  string
	queuedKey string
}

func (id emailMessageIdentity) messageID(from *mail.Address, now time.Time) string {
	domain := emailAddressDomain(from)
	// A retry retransmits the same message. The incident thread also
	// includes independent reminders and the recovery.
	if id.queuedKey != "" {
		if domain == "" {
			domain = fallbackSMTPDomain
		}
		return fmt.Sprintf("<%s@%s>", id.queuedKey, domain)
	}
	if domain == "" {
		host, _ := os.Hostname()
		domain = resolveSMTPEHLOHostname(host, "")
	}
	var randomBytes [8]byte
	var token string
	if _, err := rand.Read(randomBytes[:]); err == nil {
		token = hex.EncodeToString(randomBytes[:])
	} else {
		token = strconv.FormatUint(emailMessageIDFallbackSeq.Add(1), 16)
	}
	return fmt.Sprintf("<%d.%s@%s>", now.UnixNano(), token, domain)
}

func writeEmailMessageHeaders(message *bytes.Buffer, addresses resolvedEmailAddresses, subject, contentType string, id emailMessageIdentity, now time.Time) error {
	if _, err := fmt.Fprintf(message, "From: %s\r\n", addresses.from.String()); err != nil {
		return fmt.Errorf("write from header: %w", err)
	}
	if _, err := fmt.Fprintf(message, "To: %s\r\n", formatHeaderAddresses(addresses.to)); err != nil {
		return fmt.Errorf("write to header: %w", err)
	}
	if addresses.replyTo != nil {
		if _, err := fmt.Fprintf(message, "Reply-To: %s\r\n", addresses.replyTo.String()); err != nil {
			return fmt.Errorf("write reply-to header: %w", err)
		}
	}
	if _, err := fmt.Fprintf(message, "Subject: %s\r\n", emailSubjectHeader(subject)); err != nil {
		return fmt.Errorf("write subject header: %w", err)
	}
	if _, err := fmt.Fprintf(message, "Date: %s\r\n", now.Format(time.RFC1123Z)); err != nil {
		return fmt.Errorf("write date header: %w", err)
	}
	if _, err := fmt.Fprintf(message, "Message-ID: %s\r\n", id.messageID(addresses.from, now)); err != nil {
		return fmt.Errorf("write message-id header: %w", err)
	}
	if err := writeEmailThreadingHeaders(message, id.threadID); err != nil {
		return err
	}
	if _, err := message.WriteString("MIME-Version: 1.0\r\n"); err != nil {
		return fmt.Errorf("write mime-version header: %w", err)
	}
	if _, err := fmt.Fprintf(message, "Content-Type: %s\r\n", contentType); err != nil {
		return fmt.Errorf("write content-type header: %w", err)
	}
	if _, err := message.WriteString("X-Mailer: Pulse Monitoring System\r\n\r\n"); err != nil {
		return fmt.Errorf("write x-mailer header: %w", err)
	}
	return nil
}

func buildAlternativeBody(textBody, htmlBody string) (string, []byte, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writeMultipartBodyPart(writer, "text/plain", textBody); err != nil {
		return "", nil, err
	}
	if err := writeMultipartBodyPart(writer, "text/html", htmlBody); err != nil {
		return "", nil, err
	}
	if err := writer.Close(); err != nil {
		return "", nil, fmt.Errorf("close multipart writer: %w", err)
	}
	return writer.Boundary(), body.Bytes(), nil
}

func buildMultipartEmailMessage(addresses resolvedEmailAddresses, subject, htmlBody, textBody string, id emailMessageIdentity, now time.Time) ([]byte, error) {
	boundary, body, err := buildAlternativeBody(textBody, htmlBody)
	if err != nil {
		return nil, err
	}
	var message bytes.Buffer
	if err := writeEmailMessageHeaders(&message, addresses, subject, fmt.Sprintf("multipart/alternative; boundary=%q", boundary), id, now); err != nil {
		return nil, err
	}
	if _, err := message.Write(body); err != nil {
		return nil, fmt.Errorf("write multipart body: %w", err)
	}
	return message.Bytes(), nil
}

func buildMultipartEmailMessageWithAttachments(addresses resolvedEmailAddresses, subject, htmlBody, textBody string, attachments []EmailAttachment, id emailMessageIdentity, now time.Time) ([]byte, error) {
	if len(attachments) == 0 {
		return buildMultipartEmailMessage(addresses, subject, htmlBody, textBody, id, now)
	}

	var message bytes.Buffer
	var body bytes.Buffer
	mixedWriter := multipart.NewWriter(&body)
	if err := writeEmailMessageHeaders(&message, addresses, subject, fmt.Sprintf("multipart/mixed; boundary=%q", mixedWriter.Boundary()), id, now); err != nil {
		return nil, err
	}

	altBoundary, altBody, err := buildAlternativeBody(textBody, htmlBody)
	if err != nil {
		return nil, err
	}
	alternativeHeader := textproto.MIMEHeader{}
	alternativeHeader.Set("Content-Type", fmt.Sprintf("multipart/alternative; boundary=%q", altBoundary))
	alternativePart, err := mixedWriter.CreatePart(alternativeHeader)
	if err != nil {
		return nil, fmt.Errorf("create alternative part: %w", err)
	}
	if _, err := alternativePart.Write(altBody); err != nil {
		return nil, fmt.Errorf("write alternative part: %w", err)
	}

	for _, attachment := range attachments {
		if len(attachment.Data) == 0 {
			continue
		}
		filename := sanitizeEmailHeaderValue(strings.TrimSpace(attachment.Filename))
		if filename == "" {
			filename = "attachment"
		}
		contentType := strings.TrimSpace(attachment.ContentType)
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		header := textproto.MIMEHeader{}
		header.Set("Content-Type", fmt.Sprintf("%s; name=%q", contentType, filename))
		header.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		header.Set("Content-Transfer-Encoding", "base64")
		part, err := mixedWriter.CreatePart(header)
		if err != nil {
			return nil, fmt.Errorf("create attachment part: %w", err)
		}
		encoder := base64.NewEncoder(base64.StdEncoding, newBase64LineWriter(part))
		if _, err := encoder.Write(attachment.Data); err != nil {
			_ = encoder.Close()
			return nil, fmt.Errorf("encode attachment: %w", err)
		}
		if err := encoder.Close(); err != nil {
			return nil, fmt.Errorf("close attachment encoder: %w", err)
		}
	}

	if err := mixedWriter.Close(); err != nil {
		return nil, fmt.Errorf("close mixed writer: %w", err)
	}
	if _, err := message.Write(body.Bytes()); err != nil {
		return nil, fmt.Errorf("write multipart body: %w", err)
	}
	return message.Bytes(), nil
}

type base64LineWriter struct {
	w         io.Writer
	count     int
	lineBreak [2]byte
}

func newBase64LineWriter(w io.Writer) *base64LineWriter {
	return &base64LineWriter{w: w, lineBreak: [2]byte{'\r', '\n'}}
}

// Write complete line segments rather than allocating and dispatching once per
// encoded byte. Keep the line separator on the writer too, so wrapping a large
// report needs no temporary allocation per byte or line. A full final line has
// no trailing CRLF until another byte arrives, including across Write calls.
func (w *base64LineWriter) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		if w.count == 76 {
			n, err := w.w.Write(w.lineBreak[:])
			if err != nil {
				return written, err
			}
			if n != len(w.lineBreak) {
				return written, io.ErrShortWrite
			}
			w.count = 0
		}
		length := min(76-w.count, len(p))
		n, err := w.w.Write(p[:length])
		w.count += n
		written += n
		if err != nil {
			return written, err
		}
		if n != length {
			return written, io.ErrShortWrite
		}
		p = p[n:]
	}
	return written, nil
}

// negotiateAuth queries the server for supported AUTH mechanisms after EHLO
// and returns the best smtp.Auth to use. Prefers PLAIN, falls back to LOGIN.
// Also recognises legacy "250-AUTH=LOGIN" / "250-AUTH=PLAIN LOGIN" lines that
// net/smtp stores under "AUTH=LOGIN" or "AUTH=PLAIN" because it splits EHLO
// keywords on ASCII space only.
// Returns nil if auth is not configured.
func (e *EnhancedEmailManager) negotiateAuth(client *smtp.Client) (smtp.Auth, error) {
	username := resolveProviderUsername(e.config)
	if !e.config.AuthRequired || username == "" || e.config.Password == "" {
		return nil, nil
	}

	hasAuth, mechanismsRaw := client.Extension("AUTH")
	var supportsPlain, supportsLogin bool
	scanMechanisms := func(raw string) {
		for _, mechanism := range strings.Fields(strings.ToUpper(raw)) {
			switch mechanism {
			case "PLAIN":
				supportsPlain = true
			case "LOGIN":
				supportsLogin = true
			}
		}
	}
	scanMechanisms(mechanismsRaw)

	if !hasAuth {
		if ok, extra := client.Extension("AUTH=PLAIN"); ok {
			hasAuth = true
			supportsPlain = true
			scanMechanisms(extra)
		}
		if ok, extra := client.Extension("AUTH=LOGIN"); ok {
			hasAuth = true
			supportsLogin = true
			scanMechanisms(extra)
		}
	}

	if supportsPlain {
		return &plainAuth{"", username, e.config.Password}, nil
	}
	if supportsLogin {
		return LoginAuth(username, e.config.Password), nil
	}

	if !hasAuth || strings.TrimSpace(mechanismsRaw) == "" {
		return &plainAuth{"", username, e.config.Password}, nil
	}

	return nil, FailfWithClass(NotificationFailureConfiguration, "SMTP authentication mechanisms: none are supported (PLAIN, LOGIN)")
}

func resolveProviderUsername(config EmailProviderConfig) string {
	if config.Username != "" {
		return config.Username
	}
	switch config.Provider {
	case "SendGrid":
		return "apikey"
	case "Postmark":
		return config.Password
	case "SparkPost":
		return "SMTP_Injection"
	case "Resend":
		return "resend"
	}
	return ""
}

// EnhancedEmailManager extends email functionality with provider support
type EnhancedEmailManager struct {
	config             EmailProviderConfig
	rateLimit          *RateLimiter
	localHostname      func() (string, error)
	queuedMessageKey   string
	recoveryRecipients emailRecipientSet
}

func (e *EnhancedEmailManager) queued() bool {
	return e.queuedMessageKey != ""
}

func (e *EnhancedEmailManager) ehloHostname() string {
	hostFn := e.localHostname
	if hostFn == nil {
		hostFn = os.Hostname
	}
	host, _ := hostFn()
	return resolveSMTPEHLOHostname(host, e.config.From)
}

var (
	smtpDialTimeout       = net.DialTimeout
	smtpTLSDialWithDialer = tls.DialWithDialer
)

const smtpConnectTimeout = 10 * time.Second

// dialSMTP opens the connection to the SMTP server under the policy its
// settings were saved with.
func (e *EnhancedEmailManager) dialSMTP(addr string) (net.Conn, error) {
	dial := e.config.OutboundPolicy.DialContext(smtpConnectTimeout, nil)
	if dial == nil {
		return smtpDialTimeout("tcp", addr, smtpConnectTimeout)
	}
	ctx, cancel := context.WithTimeout(context.Background(), smtpConnectTimeout)
	defer cancel()
	return dial(ctx, "tcp", addr)
}

// dialSMTPTLS is dialSMTP followed by a TLS handshake.
func (e *EnhancedEmailManager) dialSMTPTLS(addr string, tlsConfig *tls.Config) (net.Conn, error) {
	if e.config.OutboundPolicy == "" {
		return smtpTLSDialWithDialer(&net.Dialer{Timeout: smtpConnectTimeout}, "tcp", addr, tlsConfig)
	}
	rawConn, err := e.dialSMTP(addr)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), smtpConnectTimeout)
	defer cancel()
	conn := tls.Client(rawConn, tlsConfig)
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	return conn, nil
}

// RateLimiter implements a simple rate limiter
type RateLimiter struct {
	mu        sync.Mutex
	rate      int
	lastSent  time.Time
	sentCount int
}

// NewEnhancedEmailManager creates an enhanced email manager
func NewEnhancedEmailManager(config EmailProviderConfig) *EnhancedEmailManager {
	config.EmailConfig = copyEmailConfig(config.EmailConfig)
	if config.Provider == "" {
		config.Provider = config.EmailConfig.Provider
	}
	// Provider defaults (for example SendGrid's "apikey") are credentials too.
	// Delivery and connection tests must make the same authentication decision
	// as validation and negotiateAuth, without rewriting the saved username.
	config.AuthRequired = config.AuthRequired || (resolveProviderUsername(config) != "" && config.Password != "")
	return &EnhancedEmailManager{
		config: config,
		rateLimit: &RateLimiter{
			rate: config.RateLimit,
		},
	}
}

// SendEmailWithRetry retries transient failures up to MaxRetries times.
// Queued alerts use zero transport retries so each transaction gets its own
// queue verdict and the worker can serve other mail during backoff.
func (e *EnhancedEmailManager) SendEmailWithRetry(subject, htmlBody, textBody string) error {
	return e.sendEmailWithOptions(subject, htmlBody, textBody, nil, "")
}

// SendEmailThreaded is SendEmailWithRetry plus an incident thread ID emitted
// as In-Reply-To/References so clients thread the incident's emails together.
func (e *EnhancedEmailManager) SendEmailThreaded(subject, htmlBody, textBody, threadID string) error {
	return e.sendEmailWithOptions(subject, htmlBody, textBody, nil, threadID)
}

func (e *EnhancedEmailManager) SendEmailWithAttachments(subject, htmlBody, textBody string, attachments []EmailAttachment) error {
	return e.sendEmailWithOptions(subject, htmlBody, textBody, attachments, "")
}

// ValidateConfiguration checks delivery inputs without contacting the server or
// sending mail. Authentication and connectivity are established by a real send.
func (e *EnhancedEmailManager) ValidateConfiguration() error {
	if strings.TrimSpace(e.config.SMTPHost) == "" || e.config.SMTPPort < 1 || e.config.SMTPPort > 65535 {
		return FailfWithClass(NotificationFailureConfiguration, "configure an SMTP server and valid port in email notification settings")
	}
	username := resolveProviderUsername(e.config)
	if (username == "") != (e.config.Password == "") || (e.config.AuthRequired && username == "") {
		return FailfWithClass(NotificationFailureConfiguration, "complete the email notification credentials")
	}
	if _, err := e.resolveEmailAddresses(); err != nil {
		return FailfWithClass(NotificationFailureConfiguration, "configure valid sender and recipient email addresses")
	}
	return nil
}

// EmailAcceptanceUnconfirmedError means the connection ended while waiting for
// the completed-message verdict. SMTP may already have accepted the message.
// Callers must not assume failure is proof that another send is duplicate-free.
type EmailAcceptanceUnconfirmedError struct{ Err error }

func (e *EmailAcceptanceUnconfirmedError) Error() string {
	return "mail server acceptance could not be confirmed"
}
func (e *EmailAcceptanceUnconfirmedError) Unwrap() error { return e.Err }

// emailRefusalError describes the step the relay rejected. The reply text
// alone cannot establish whether the relay had seen any recipients or data.
type emailRefusalError struct {
	step  string
	cause error
}

func (e *emailRefusalError) Error() string { return e.cause.Error() }
func (e *emailRefusalError) Unwrap() error { return e.cause }

func emailRefusalAt(step string, err error) error {
	var reply *textproto.Error
	if errors.As(err, &reply) && ClassFromSMTPCode(reply.Code) == NotificationFailureRejected {
		return &emailRefusalError{step: step, cause: err}
	}
	return err
}

// EmailRefusal reports the refused command and reply for tests and queued
// attempts. A partial delivery has its own result.
func (class NotificationFailureClass) EmailRefusal(err error) (step, detail string) {
	var refusal *emailRefusalError
	if class == NotificationFailureRejected && errors.As(err, &refusal) {
		return refusal.step, refusal.Error()
	}
	return "", ""
}

// A negative reply after the terminating dot rejects this message. The same
// code during MAIL or RCPT says nothing about the contents of the batch.
type emailDataReplyError struct{ reply *textproto.Error }

func (e *emailDataReplyError) Error() string {
	return fmt.Sprintf("mail server declined the message (SMTP %d)", e.reply.Code)
}
func (e *emailDataReplyError) Unwrap() error { return e.reply }

func completedEmailError(err error) error {
	var reply *textproto.Error
	if errors.As(err, &reply) {
		return emailRefusalAt("message", &emailDataReplyError{reply: reply})
	}
	return &EmailAcceptanceUnconfirmedError{Err: err}
}

func (e *EnhancedEmailManager) sendEmailWithOptions(subject, htmlBody, textBody string, attachments []EmailAttachment, threadID string) error {
	// Reject invalid envelope/server config before spending a rate-limit slot.
	if _, err := e.resolveEmailAddresses(); err != nil {
		return e.attemptError(1, err)
	}
	if _, err := e.smtpServerAddress(); err != nil {
		return e.attemptError(1, err)
	}

	var lastErr error
	// Direct delivery shares the rate window, never the refused recipients
	// of another message.
	delivery := *e
	for attempt := 0; attempt <= e.config.MaxRetries; attempt++ {
		if attempt > 0 {
			delay := time.Duration(e.config.RetryDelay) * time.Second
			log.Debug().
				Int("attempt", attempt).
				Dur("delay", delay).
				Msg("retrying email send after delay")
			time.Sleep(delay)
		}

		// Check rate limit
		if err := e.checkRateLimit(); err != nil {
			if e.queued() {
				return err
			}
			// Direct sends have no queue row to hold; return immediately rather
			// than sleeping RetryDelay inside the same exhausted window.
			return fmt.Errorf("email withheld after %d send attempts: %w", attempt, err)
		}

		// Try to send
		err := delivery.sendEmailOnceWithOptions(subject, htmlBody, textBody, attachments, threadID)
		if err == nil {
			if attempt > 0 {
				log.Info().
					Int("attempt", attempt).
					Msg("email sent successfully after retry")
			}
			return nil
		}

		if someEmailRecipientsRefused(err) {
			// The accepted addresses have their copy. Report the refused subset
			// without describing the whole transaction as failed.
			return err
		}
		if remaining := remainingEmailRecipients(err); remaining != "" {
			delivery.recoveryRecipients = remaining
		}
		lastErr = err
		log.Warn().
			Err(err).
			Int("attempt", attempt).
			Str("provider", e.config.Provider).
			Msg("email send attempt failed")

		var unconfirmed *EmailAcceptanceUnconfirmedError
		if errors.As(err, &unconfirmed) || !ClassifyNotificationFailureError(err).Retryable() {
			return e.attemptError(attempt+1, err)
		}
	}

	return e.attemptError(e.config.MaxRetries+1, lastErr)
}

// Direct callers need the local retry count. A single queued transaction
// has no way to tell whether this is the first attempt or the eighth.
func (e *EnhancedEmailManager) attemptError(attempts int, err error) error {
	if e.queued() {
		return err
	}
	if attempts == 1 {
		return fmt.Errorf("email failed after 1 attempt: %w", err)
	}
	return fmt.Errorf("email failed after %d attempts: %w", attempts, err)
}

// checkRateLimit enforces rate limiting
func (e *EnhancedEmailManager) checkRateLimit() error {
	if e.config.RateLimit <= 0 {
		return nil // No rate limit
	}

	e.rateLimit.mu.Lock()
	defer e.rateLimit.mu.Unlock()

	now := time.Now()
	if now.Sub(e.rateLimit.lastSent) >= time.Minute {
		// Reset counter after a minute
		e.rateLimit.sentCount = 0
		e.rateLimit.lastSent = now
	}

	if e.rateLimit.sentCount >= e.config.RateLimit {
		reset := e.rateLimit.lastSent.Add(time.Minute)
		if e.queued() {
			return &webhookRateHold{retryAt: reset}
		}
		wait := reset.Truncate(time.Second).Add(time.Second).Sub(now)
		return FailfWithClassAndRetryAfter(NotificationFailureRateLimited, wait,
			"local rate limit exceeded: %d emails per minute", e.config.RateLimit)
	}

	e.rateLimit.sentCount++
	return nil
}

func (e *EnhancedEmailManager) sendEmailOnceWithOptions(subject, htmlBody, textBody string, attachments []EmailAttachment, threadID string) error {
	addresses, err := e.resolveEmailAddresses()
	if err != nil {
		return err
	}

	id := emailMessageIdentity{threadID: threadID, queuedKey: e.queuedMessageKey}
	msg, err := buildMultipartEmailMessageWithAttachments(addresses, subject, htmlBody, textBody, attachments, id, time.Now())
	if err != nil {
		return err
	}

	// Send based on provider configuration
	return e.sendViaProviderWithAddresses(msg, addresses)
}

// Port 465 selects implicit TLS even when the explicit TLS flag is unset.
// Connection tests and delivery must use the same transport decision.
func (e *EnhancedEmailManager) usesImplicitTLS() bool {
	return e.config.TLS || e.config.SMTPPort == 465
}

// smtpServerAddress is the address every SMTP connection dials. A blank server
// is refused rather than joined with the port: net.Dial reads ":25" as this
// machine, so an unset server would reach whatever listens on the Pulse
// server's own loopback, which the tenant outbound policy keeps from
// organization administrators.
func (e *EnhancedEmailManager) smtpServerAddress() (string, error) {
	if strings.TrimSpace(e.config.SMTPHost) == "" {
		return "", FailfWithClass(NotificationFailureConfiguration, "configure an SMTP server in email notification settings")
	}
	return net.JoinHostPort(e.config.SMTPHost, strconv.Itoa(e.config.SMTPPort)), nil
}

func (e *EnhancedEmailManager) sendViaProviderWithAddresses(msg []byte, addresses resolvedEmailAddresses) error {
	addr, err := e.smtpServerAddress()
	if err != nil {
		return err
	}

	// Provider-specific usernames are resolved in negotiateAuth without
	// mutating the shared config struct.

	// Send with TLS configuration — auth is negotiated after connection
	if e.usesImplicitTLS() {
		return e.sendTLS(addr, msg, addresses)
	} else if e.config.StartTLS {
		return e.sendStartTLS(addr, msg, addresses)
	} else {
		return e.sendPlain(addr, msg, addresses)
	}
}

// EmailRecipientsRefusedError means the server accepted the message for at
// least one recipient and permanently refused the listed ones. Sending again
// would only duplicate the message for the recipients that already have it.
type EmailRecipientsRefusedError struct {
	Recipients []string
	Err        error
	accepted   emailRecipientSet
}

func (e *EmailRecipientsRefusedError) Error() string {
	return fmt.Sprintf("the mail server refused %s, other recipients were sent the message: %v",
		strings.Join(e.Recipients, ", "), e.Err)
}
func (e *EmailRecipientsRefusedError) Unwrap() error { return e.Err }

// Collect only permanent RCPT refusals. No address has received a
// message until the relay accepts the body.
type smtpRefusals struct {
	addresses []string
	first     error
}

func (f *smtpRefusals) offer(client *smtp.Client, recipients []string) error {
	for _, to := range recipients {
		err := client.Rcpt(to)
		if err == nil {
			continue
		}
		err = fmt.Errorf("RCPT TO failed for %s: %w", to, err)
		var reply *textproto.Error
		if !errors.As(err, &reply) || ClassFromSMTPCode(reply.Code) != NotificationFailureRejected {
			return err
		}
		f.addresses = append(f.addresses, to)
		if f.first == nil {
			f.first = err
		}
	}
	if len(f.addresses) == len(recipients) {
		return f.first
	}
	return nil
}

// A relay can hang up immediately after refusing an address. The next
// RCPT or DATA command discovers the disconnect. DATA has not begun, so
// the ordinary retry can still reach everyone else without a duplicate.
type interruptedEmailEnvelope struct {
	cause     error
	remaining emailRecipientSet
}

func (e *interruptedEmailEnvelope) Error() string {
	return "The mail server disconnected after refusing an address, before Pulse sent the message."
}
func (e *interruptedEmailEnvelope) Unwrap() error { return e.cause }

func remainingEmailRecipients(err error) emailRecipientSet {
	var interrupted *interruptedEmailEnvelope
	if errors.As(err, &interrupted) {
		return interrupted.remaining
	}
	return ""
}

func (e *EnhancedEmailManager) beforeEmailBody(recipients []string, refused smtpRefusals, err error) error {
	if refused.first == nil || ClassifyNotificationFailureError(err) != NotificationFailureConnectivity {
		return err
	}
	if !e.queued() && e.config.MaxRetries == 0 {
		// A manual test reports the refused address without a second connection.
		return emailRefusalAt("recipient", refused.first)
	}
	return &interruptedEmailEnvelope{cause: err, remaining: e.recoveryRecipients.afterRefusals(recipients, refused.addresses)}
}

func (e *EnhancedEmailManager) dialSMTPTransport(addr string, implicitTLS bool) (net.Conn, error) {
	if implicitTLS {
		conn, err := e.dialSMTPTLS(addr, &tls.Config{
			ServerName:         e.config.SMTPHost,
			InsecureSkipVerify: e.config.SkipTLSVerify,
		})
		if err != nil {
			return nil, fmt.Errorf("TLS dial failed: %w", err)
		}
		return conn, nil
	}
	conn, err := e.dialSMTP(addr)
	if err != nil {
		return nil, fmt.Errorf("TCP dial failed: %w", err)
	}
	return conn, nil
}

// initSMTPClient takes ownership of conn and runs deadline, EHLO, optional
// STARTTLS, and authentication so delivery and connection tests share one path.
func (e *EnhancedEmailManager) initSMTPClient(conn net.Conn, startTLS bool) (*smtp.Client, error) {
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("failed to set connection deadline: %w", err)
	}
	client, err := smtp.NewClient(conn, e.config.SMTPHost)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("SMTP client creation failed: %w", err)
	}
	if err = client.Hello(e.ehloHostname()); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("SMTP EHLO failed: %w", err)
	}
	if startTLS {
		if err = client.StartTLS(&tls.Config{
			ServerName:         e.config.SMTPHost,
			InsecureSkipVerify: e.config.SkipTLSVerify,
		}); err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("STARTTLS failed: %w", err)
		}
	}
	auth, err := e.negotiateAuth(client)
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("SMTP auth negotiation failed: %w", err)
	}
	if auth != nil {
		if err = client.Auth(auth); err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("SMTP auth failed: %w", err)
		}
	}
	return client, nil
}

func (e *EnhancedEmailManager) sendTLS(addr string, msg []byte, addresses resolvedEmailAddresses) error {
	conn, err := e.dialSMTPTransport(addr, true)
	if err != nil {
		return err
	}
	return e.sendSMTPTransaction(conn, false, msg, addresses)
}

func (e *EnhancedEmailManager) sendStartTLS(addr string, msg []byte, addresses resolvedEmailAddresses) error {
	conn, err := e.dialSMTPTransport(addr, false)
	if err != nil {
		return err
	}
	return e.sendSMTPTransaction(conn, true, msg, addresses)
}

func (e *EnhancedEmailManager) sendPlain(addr string, msg []byte, addresses resolvedEmailAddresses) error {
	conn, err := e.dialSMTPTransport(addr, false)
	if err != nil {
		return err
	}
	return e.sendSMTPTransaction(conn, false, msg, addresses)
}

// sendSMTPTransaction owns conn. On all three transports the final DATA
// reply settles the transaction, including partial recipient acceptance.
func (e *EnhancedEmailManager) sendSMTPTransaction(conn net.Conn, startTLS bool, msg []byte, addresses resolvedEmailAddresses) error {
	client, err := e.initSMTPClient(conn, startTLS)
	if err != nil {
		return err
	}
	accepted := false
	defer func() {
		if accepted {
			finishAcceptedSMTPSession(client, conn)
		} else {
			_ = client.Close()
		}
	}()

	if err = client.Mail(addresses.from.Address); err != nil {
		return emailRefusalAt("sender", fmt.Errorf("MAIL FROM failed: %w", err))
	}

	recipients := envelopeRecipients(addresses.to)
	var refused smtpRefusals
	if err := refused.offer(client, recipients); err != nil {
		return e.beforeEmailBody(recipients, refused, emailRefusalAt("recipient", err))
	}

	w, err := client.Data()
	if err != nil {
		failure := emailRefusalAt("message", fmt.Errorf("DATA command failed: %w", err))
		return e.beforeEmailBody(recipients, refused, failure)
	}

	_, err = w.Write(msg)
	if err != nil {
		return fmt.Errorf("message write failed: %w", err)
	}

	err = w.Close()
	if err != nil {
		return completedEmailError(err)
	}

	accepted = true
	if len(addresses.refused) == 0 && refused.first == nil {
		log.Info().Int("recipientCount", len(addresses.to)).Msg("email notification sent successfully")
		return nil
	}
	if refused.first == nil {
		refused.first = errors.New("recipient refused on an earlier attempt")
	}
	return FailWithClass(NotificationFailureRejected, &EmailRecipientsRefusedError{
		Recipients: append(addresses.refused, refused.addresses...),
		Err:        refused.first,
		accepted:   e.recoveryRecipients.afterRefusals(recipients, refused.addresses).asReceipt(),
	})
}

// Limit both the number of sessions kept for a courtesy reply and their
// lifetime. A server that never answers QUIT must not hold a queue worker
// or leave accepted mail eligible for replay at the next restart.
var smtpQuitSlots = make(chan struct{}, 8)

func finishAcceptedSMTPSession(client *smtp.Client, conn net.Conn) {
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	select {
	case smtpQuitSlots <- struct{}{}:
		go func() {
			defer func() { <-smtpQuitSlots }()
			if err := client.Quit(); err != nil {
				// Never copy a cleanup response into diagnostics or delivery state.
				_ = client.Close()
			}
		}()
	default:
		// Still send QUIT, but do not retain more connections for its reply.
		_ = client.Text.PrintfLine("QUIT")
		_ = client.Close()
	}
}

// TestConnection tests the email server connection
func (e *EnhancedEmailManager) TestConnection() error {
	addr, err := e.smtpServerAddress()
	if err != nil {
		return err
	}
	conn, err := e.dialSMTPTransport(addr, e.usesImplicitTLS())
	if err != nil {
		return err
	}
	client, err := e.initSMTPClient(conn, e.config.StartTLS && !e.usesImplicitTLS())
	if err != nil {
		return err
	}
	defer client.Close()
	return client.Quit()
}
