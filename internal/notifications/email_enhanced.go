package notifications

import (
	"bytes"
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
	for i, value := range values {
		addr, err := resolveEmailAddress("recipient", value)
		if err != nil {
			return nil, fmt.Errorf("recipient %d: %w", i+1, err)
		}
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

func buildEmailMessageID(from *mail.Address, now time.Time) string {
	domain := emailAddressDomain(from)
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

func buildMultipartEmailMessage(addresses resolvedEmailAddresses, subject, htmlBody, textBody, threadID string, now time.Time) ([]byte, error) {
	var message bytes.Buffer
	var body bytes.Buffer

	multipartWriter := multipart.NewWriter(&body)

	if _, err := fmt.Fprintf(&message, "From: %s\r\n", addresses.from.String()); err != nil {
		return nil, fmt.Errorf("write from header: %w", err)
	}
	if _, err := fmt.Fprintf(&message, "To: %s\r\n", formatHeaderAddresses(addresses.to)); err != nil {
		return nil, fmt.Errorf("write to header: %w", err)
	}
	if addresses.replyTo != nil {
		if _, err := fmt.Fprintf(&message, "Reply-To: %s\r\n", addresses.replyTo.String()); err != nil {
			return nil, fmt.Errorf("write reply-to header: %w", err)
		}
	}
	if _, err := fmt.Fprintf(&message, "Subject: %s\r\n", emailSubjectHeader(subject)); err != nil {
		return nil, fmt.Errorf("write subject header: %w", err)
	}
	if _, err := fmt.Fprintf(&message, "Date: %s\r\n", now.Format(time.RFC1123Z)); err != nil {
		return nil, fmt.Errorf("write date header: %w", err)
	}
	if _, err := fmt.Fprintf(&message, "Message-ID: %s\r\n", buildEmailMessageID(addresses.from, now)); err != nil {
		return nil, fmt.Errorf("write message-id header: %w", err)
	}
	if err := writeEmailThreadingHeaders(&message, threadID); err != nil {
		return nil, err
	}
	if _, err := message.WriteString("MIME-Version: 1.0\r\n"); err != nil {
		return nil, fmt.Errorf("write mime-version header: %w", err)
	}
	if _, err := fmt.Fprintf(&message, "Content-Type: multipart/alternative; boundary=%q\r\n", multipartWriter.Boundary()); err != nil {
		return nil, fmt.Errorf("write content-type header: %w", err)
	}
	if _, err := message.WriteString("X-Mailer: Pulse Monitoring System\r\n\r\n"); err != nil {
		return nil, fmt.Errorf("write x-mailer header: %w", err)
	}

	if err := writeMultipartBodyPart(multipartWriter, "text/plain", textBody); err != nil {
		return nil, err
	}
	if err := writeMultipartBodyPart(multipartWriter, "text/html", htmlBody); err != nil {
		return nil, err
	}
	if err := multipartWriter.Close(); err != nil {
		return nil, fmt.Errorf("close multipart writer: %w", err)
	}

	if _, err := message.Write(body.Bytes()); err != nil {
		return nil, fmt.Errorf("write multipart body: %w", err)
	}

	return message.Bytes(), nil
}

func buildMultipartEmailMessageWithAttachments(addresses resolvedEmailAddresses, subject, htmlBody, textBody string, attachments []EmailAttachment, threadID string, now time.Time) ([]byte, error) {
	if len(attachments) == 0 {
		return buildMultipartEmailMessage(addresses, subject, htmlBody, textBody, threadID, now)
	}

	var message bytes.Buffer
	var body bytes.Buffer
	mixedWriter := multipart.NewWriter(&body)

	if _, err := fmt.Fprintf(&message, "From: %s\r\n", addresses.from.String()); err != nil {
		return nil, fmt.Errorf("write from header: %w", err)
	}
	if _, err := fmt.Fprintf(&message, "To: %s\r\n", formatHeaderAddresses(addresses.to)); err != nil {
		return nil, fmt.Errorf("write to header: %w", err)
	}
	if addresses.replyTo != nil {
		if _, err := fmt.Fprintf(&message, "Reply-To: %s\r\n", addresses.replyTo.String()); err != nil {
			return nil, fmt.Errorf("write reply-to header: %w", err)
		}
	}
	if _, err := fmt.Fprintf(&message, "Subject: %s\r\n", emailSubjectHeader(subject)); err != nil {
		return nil, fmt.Errorf("write subject header: %w", err)
	}
	if _, err := fmt.Fprintf(&message, "Date: %s\r\n", now.Format(time.RFC1123Z)); err != nil {
		return nil, fmt.Errorf("write date header: %w", err)
	}
	if _, err := fmt.Fprintf(&message, "Message-ID: %s\r\n", buildEmailMessageID(addresses.from, now)); err != nil {
		return nil, fmt.Errorf("write message-id header: %w", err)
	}
	if err := writeEmailThreadingHeaders(&message, threadID); err != nil {
		return nil, err
	}
	if _, err := message.WriteString("MIME-Version: 1.0\r\n"); err != nil {
		return nil, fmt.Errorf("write mime-version header: %w", err)
	}
	if _, err := fmt.Fprintf(&message, "Content-Type: multipart/mixed; boundary=%q\r\n", mixedWriter.Boundary()); err != nil {
		return nil, fmt.Errorf("write content-type header: %w", err)
	}
	if _, err := message.WriteString("X-Mailer: Pulse Monitoring System\r\n\r\n"); err != nil {
		return nil, fmt.Errorf("write x-mailer header: %w", err)
	}

	var alternativeBody bytes.Buffer
	alternativeWriter := multipart.NewWriter(&alternativeBody)
	if err := writeMultipartBodyPart(alternativeWriter, "text/plain", textBody); err != nil {
		return nil, err
	}
	if err := writeMultipartBodyPart(alternativeWriter, "text/html", htmlBody); err != nil {
		return nil, err
	}
	if err := alternativeWriter.Close(); err != nil {
		return nil, fmt.Errorf("close alternative writer: %w", err)
	}
	alternativeHeader := textproto.MIMEHeader{}
	alternativeHeader.Set("Content-Type", fmt.Sprintf("multipart/alternative; boundary=%q", alternativeWriter.Boundary()))
	alternativePart, err := mixedWriter.CreatePart(alternativeHeader)
	if err != nil {
		return nil, fmt.Errorf("create alternative part: %w", err)
	}
	if _, err := alternativePart.Write(alternativeBody.Bytes()); err != nil {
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
	config        EmailProviderConfig
	rateLimit     *RateLimiter
	localHostname func() (string, error)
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

// SendEmailWithRetry sends email with retry logic
// Note: When used with the persistent queue, retry behavior is layered:
// - Transport retries (this function): up to MaxRetries+1 attempts with RetryDelay between
// - Queue retries: up to MaxAttempts (default 3) with exponential backoff
// Total attempts = (MaxRetries+1) * MaxAttempts for transient failures.
// Deterministic failures stop at the first attempt in both layers. A full local
// rate window also stops the transport layer and hands the queue the window's
// reset as its retry delay.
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
		return &emailDataReplyError{reply: reply}
	}
	return &EmailAcceptanceUnconfirmedError{Err: err}
}

func (e *EnhancedEmailManager) sendEmailWithOptions(subject, htmlBody, textBody string, attachments []EmailAttachment, threadID string) error {
	var lastErr error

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
			// Pulse's own window refused the send, so no transport attempt was
			// made. Sleeping RetryDelay here would hold a queue worker and then
			// spend another check on the same window. Return the declared
			// rate-limited failure so the queue retries after the reset.
			return fmt.Errorf("email withheld after %d send attempts: %w", attempt, err)
		}

		// Try to send
		err := e.sendEmailOnceWithOptions(subject, htmlBody, textBody, attachments, threadID)
		if err == nil {
			if attempt > 0 {
				log.Info().
					Int("attempt", attempt).
					Msg("email sent successfully after retry")
			}
			return nil
		}

		lastErr = err
		log.Warn().
			Err(err).
			Int("attempt", attempt).
			Str("provider", e.config.Provider).
			Msg("email send attempt failed")

		var unconfirmed *EmailAcceptanceUnconfirmedError
		if errors.As(err, &unconfirmed) || !ClassifyNotificationFailureError(err).Retryable() {
			return fmt.Errorf("email failed after %d attempts: %w", attempt+1, err)
		}
	}

	return fmt.Errorf("email failed after %d attempts: %w", e.config.MaxRetries+1, lastErr)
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
		// The queue retries a rate-limited row after this delay rather than
		// its 1s/2s/4s backoff, which otherwise dead-letters a burst before
		// the one-minute window could reopen. Round up to the next whole
		// second because queued retry times are stored in Unix seconds.
		reset := e.rateLimit.lastSent.Add(time.Minute)
		wait := reset.Truncate(time.Second).Add(time.Second).Sub(now)
		return FailfWithClassAndRetryAfter(NotificationFailureRateLimited, wait,
			"local rate limit exceeded: %d emails per minute", e.config.RateLimit)
	}

	e.rateLimit.sentCount++
	return nil
}

// sendEmailOnce sends a single email.
func (e *EnhancedEmailManager) sendEmailOnce(subject, htmlBody, textBody string) error {
	return e.sendEmailOnceWithOptions(subject, htmlBody, textBody, nil, "")
}

func (e *EnhancedEmailManager) sendEmailOnceWithOptions(subject, htmlBody, textBody string, attachments []EmailAttachment, threadID string) error {
	addresses, err := e.resolveEmailAddresses()
	if err != nil {
		return err
	}

	msg, err := buildMultipartEmailMessageWithAttachments(addresses, subject, htmlBody, textBody, attachments, threadID, time.Now())
	if err != nil {
		return err
	}

	// Send based on provider configuration
	return e.sendViaProviderWithAddresses(msg, addresses)
}

// sendViaProvider sends email using provider-specific settings
func (e *EnhancedEmailManager) sendViaProvider(msg []byte) error {
	addresses, err := e.resolveEmailAddresses()
	if err != nil {
		return err
	}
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
}

func (e *EmailRecipientsRefusedError) Error() string {
	return fmt.Sprintf("the mail server refused %s, other recipients were sent the message: %v",
		strings.Join(e.Recipients, ", "), e.Err)
}
func (e *EmailRecipientsRefusedError) Unwrap() error { return e.Err }

// offerRecipients names the recipients to the server. One dead address must not
// keep the message from everybody else, so permanent refusals are returned as
// partial, for the caller to report once the message is sent. A temporary
// refusal still ends the attempt before DATA, so the retry can reach every
// recipient without duplicates.
func offerRecipients(client *smtp.Client, recipients []string) (partial, err error) {
	var refused []string
	var refusal error
	for _, to := range recipients {
		err := client.Rcpt(to)
		if err == nil {
			continue
		}
		err = fmt.Errorf("RCPT TO failed for %s: %w", to, err)
		var reply *textproto.Error
		if !errors.As(err, &reply) {
			if refusal != nil {
				// Some servers hang up after a refusal. The refusal is the reason.
				return nil, refusal
			}
			return nil, err
		}
		if reply.Code < 500 {
			return nil, err
		}
		refused = append(refused, to)
		if refusal == nil {
			refusal = err
		}
	}
	if len(refused) == 0 {
		return nil, nil
	}
	if len(refused) == len(recipients) {
		return nil, refusal
	}
	return FailWithClass(NotificationFailureRejected, &EmailRecipientsRefusedError{Recipients: refused, Err: refusal}), nil
}

// sendTLS sends email over TLS connection
func (e *EnhancedEmailManager) sendTLS(addr string, msg []byte, addresses resolvedEmailAddresses) error {
	tlsConfig := &tls.Config{
		ServerName:         e.config.SMTPHost,
		InsecureSkipVerify: e.config.SkipTLSVerify,
	}

	// Use DialWithDialer with timeout
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
	}
	conn, err := smtpTLSDialWithDialer(dialer, "tcp", addr, tlsConfig)
	if err != nil {
		return fmt.Errorf("TLS dial failed: %w", err)
	}
	defer conn.Close()

	// Set overall connection timeout
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return fmt.Errorf("failed to set connection deadline: %w", err)
	}

	client, err := smtp.NewClient(conn, e.config.SMTPHost)
	if err != nil {
		return fmt.Errorf("SMTP client creation failed: %w", err)
	}
	defer client.Close()

	if err = client.Hello(e.ehloHostname()); err != nil {
		return fmt.Errorf("SMTP EHLO failed: %w", err)
	}

	auth, err := e.negotiateAuth(client)
	if err != nil {
		return fmt.Errorf("SMTP auth negotiation failed: %w", err)
	}
	if auth != nil {
		if err = client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP auth failed: %w", err)
		}
	}

	if err = client.Mail(addresses.from.Address); err != nil {
		return fmt.Errorf("MAIL FROM failed: %w", err)
	}

	partial, err := offerRecipients(client, envelopeRecipients(addresses.to))
	if err != nil {
		return err
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("DATA command failed: %w", err)
	}

	_, err = w.Write(msg)
	if err != nil {
		return fmt.Errorf("message write failed: %w", err)
	}

	err = w.Close()
	if err != nil {
		return fmt.Errorf("message close failed: %w", completedEmailError(err))
	}

	finishAcceptedSMTPSession(client)
	return partial
}

// sendStartTLS sends email using STARTTLS
func (e *EnhancedEmailManager) sendStartTLS(addr string, msg []byte, addresses resolvedEmailAddresses) error {
	// Use DialTimeout to prevent hanging on unreachable servers
	conn, err := smtpDialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return fmt.Errorf("TCP dial failed: %w", err)
	}
	defer conn.Close()

	// Set overall connection timeout
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return fmt.Errorf("failed to set connection deadline: %w", err)
	}

	client, err := smtp.NewClient(conn, e.config.SMTPHost)
	if err != nil {
		return fmt.Errorf("SMTP client creation failed: %w", err)
	}
	defer client.Close()

	if err = client.Hello(e.ehloHostname()); err != nil {
		return fmt.Errorf("SMTP EHLO failed: %w", err)
	}

	// STARTTLS
	tlsConfig := &tls.Config{
		ServerName:         e.config.SMTPHost,
		InsecureSkipVerify: e.config.SkipTLSVerify,
	}

	if err = client.StartTLS(tlsConfig); err != nil {
		return fmt.Errorf("STARTTLS failed: %w", err)
	}

	// Negotiate auth after STARTTLS — the server re-advertises capabilities
	// and we can now see what AUTH mechanisms are available
	auth, err := e.negotiateAuth(client)
	if err != nil {
		return fmt.Errorf("SMTP auth negotiation failed: %w", err)
	}
	if auth != nil {
		if err = client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP auth failed: %w", err)
		}
	}

	if err = client.Mail(addresses.from.Address); err != nil {
		return fmt.Errorf("MAIL FROM failed: %w", err)
	}

	partial, err := offerRecipients(client, envelopeRecipients(addresses.to))
	if err != nil {
		return err
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("DATA command failed: %w", err)
	}

	_, err = w.Write(msg)
	if err != nil {
		return fmt.Errorf("message write failed: %w", err)
	}

	err = w.Close()
	if err != nil {
		return fmt.Errorf("message close failed: %w", completedEmailError(err))
	}

	finishAcceptedSMTPSession(client)
	return partial
}

// TestConnection tests the email server connection
func (e *EnhancedEmailManager) TestConnection() error {
	addr, err := e.smtpServerAddress()
	if err != nil {
		return err
	}

	// Try to connect
	var conn net.Conn

	if e.usesImplicitTLS() {
		tlsConfig := &tls.Config{
			ServerName:         e.config.SMTPHost,
			InsecureSkipVerify: e.config.SkipTLSVerify,
		}
		dialer := &net.Dialer{
			Timeout: 10 * time.Second,
		}
		conn, err = smtpTLSDialWithDialer(dialer, "tcp", addr, tlsConfig)
	} else {
		conn, err = smtpDialTimeout("tcp", addr, 10*time.Second)
	}

	if err != nil {
		return fmt.Errorf("connection failed: %w", err)
	}
	defer conn.Close()

	// Bound handshake/auth commands so TestConnection cannot hang indefinitely.
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return fmt.Errorf("failed to set connection deadline: %w", err)
	}

	client, err := smtp.NewClient(conn, e.config.SMTPHost)
	if err != nil {
		return fmt.Errorf("SMTP handshake failed: %w", err)
	}
	defer client.Close()

	if err = client.Hello(e.ehloHostname()); err != nil {
		return fmt.Errorf("SMTP EHLO failed: %w", err)
	}

	// Test STARTTLS if configured
	if e.config.StartTLS && !e.usesImplicitTLS() {
		tlsConfig := &tls.Config{
			ServerName:         e.config.SMTPHost,
			InsecureSkipVerify: e.config.SkipTLSVerify,
		}
		if err = client.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("STARTTLS failed: %w", err)
		}
	}

	// Test authentication if configured
	auth, authErr := e.negotiateAuth(client)
	if authErr != nil {
		return fmt.Errorf("auth negotiation failed: %w", authErr)
	}
	if auth != nil {
		if err = client.Auth(auth); err != nil {
			return fmt.Errorf("authentication failed: %w", err)
		}
	}

	return client.Quit()
}

// sendPlain sends email over plain SMTP connection with timeout
func (e *EnhancedEmailManager) sendPlain(addr string, msg []byte, addresses resolvedEmailAddresses) error {
	// Use DialTimeout to prevent hanging on unreachable servers
	conn, err := smtpDialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return fmt.Errorf("TCP dial failed: %w", err)
	}
	defer conn.Close()

	// Set overall connection timeout
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return fmt.Errorf("failed to set connection deadline: %w", err)
	}

	client, err := smtp.NewClient(conn, e.config.SMTPHost)
	if err != nil {
		return fmt.Errorf("SMTP client creation failed: %w", err)
	}
	defer client.Close()

	if err = client.Hello(e.ehloHostname()); err != nil {
		return fmt.Errorf("SMTP EHLO failed: %w", err)
	}

	auth, err := e.negotiateAuth(client)
	if err != nil {
		return fmt.Errorf("SMTP auth negotiation failed: %w", err)
	}
	if auth != nil {
		if err = client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP auth failed: %w", err)
		}
	}

	if err = client.Mail(addresses.from.Address); err != nil {
		return fmt.Errorf("MAIL FROM failed: %w", err)
	}

	partial, err := offerRecipients(client, envelopeRecipients(addresses.to))
	if err != nil {
		return err
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("DATA command failed: %w", err)
	}

	_, err = w.Write(msg)
	if err != nil {
		return fmt.Errorf("message write failed: %w", err)
	}

	err = w.Close()
	if err != nil {
		return fmt.Errorf("message close failed: %w", completedEmailError(err))
	}

	finishAcceptedSMTPSession(client)
	return partial
}

// The successful final DATA reply has transferred responsibility for the
// message to the server. QUIT is session cleanup, not another delivery verdict:
// returning its error would resend an accepted message at either retry layer.
// Missing or rejected DATA replies still take the ordinary failure path.
func finishAcceptedSMTPSession(client *smtp.Client) {
	if err := client.Quit(); err != nil {
		// Reply text may contain private provider details; keep this diagnostic
		// fixed and separate from the successful delivery audit.
		log.Debug().Msg("SMTP session cleanup failed after message acceptance")
	}
}
