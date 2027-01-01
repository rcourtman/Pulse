package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/miekg/dns"
	internalsecurity "github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/pkg/tlsutil"
)

// PatrolApp is an app Patrol knows how to ask how it is doing.
type PatrolApp string

const (
	PatrolAppPihole      PatrolApp = "pihole"
	PatrolAppRadarr      PatrolApp = "radarr"
	PatrolAppSonarr      PatrolApp = "sonarr"
	PatrolAppQBittorrent PatrolApp = "qbittorrent"
)

// PatrolAppKind describes an app for the person connecting it.
type PatrolAppKind struct {
	App  PatrolApp `json:"app"`
	Name string    `json:"name"`
	// SecretLabel is what the app calls the secret, SecretHint where to find it.
	SecretLabel   string `json:"secret_label"`
	SecretHint    string `json:"secret_hint"`
	NeedsUsername bool   `json:"needs_username,omitempty"`
	// Instruction is what Patrol can watch once the app is connected.
	Instruction string `json:"instruction"`

	watch PatrolWatchKind
	port  int
	names []string
}

var patrolAppKinds = []PatrolAppKind{
	{
		App: PatrolAppPihole, Name: "Pi-hole", SecretLabel: "App password",
		SecretHint:  "In Pi-hole, open Settings, Web interface / API and choose Configure app password. Needs Pi-hole 6.",
		Instruction: PatrolWatchSpec{Kind: PatrolWatchBlocking}.Brief(),
		watch:       PatrolWatchBlocking, port: 80, names: []string{"pihole", "pi-hole"},
	},
	{
		App: PatrolAppRadarr, Name: "Radarr", SecretLabel: "API key",
		SecretHint:  "In Radarr, open Settings, General.",
		Instruction: PatrolWatchSpec{Kind: PatrolWatchDownloads, Hours: patrolWatchDefaultStuckHours}.Brief(),
		watch:       PatrolWatchDownloads, port: 7878, names: []string{"radarr"},
	},
	{
		App: PatrolAppSonarr, Name: "Sonarr", SecretLabel: "API key",
		SecretHint:  "In Sonarr, open Settings, General.",
		Instruction: PatrolWatchSpec{Kind: PatrolWatchDownloads, Hours: patrolWatchDefaultStuckHours}.Brief(),
		watch:       PatrolWatchDownloads, port: 8989, names: []string{"sonarr"},
	},
	{
		App: PatrolAppQBittorrent, Name: "qBittorrent", SecretLabel: "Password",
		SecretHint:    "The user name and password of qBittorrent's web page.",
		NeedsUsername: true,
		Instruction:   PatrolWatchSpec{Kind: PatrolWatchSeeding}.Brief(),
		watch:         PatrolWatchSeeding, port: 8080, names: []string{"qbittorrent", "qbit"},
	},
}

func PatrolAppKinds() []PatrolAppKind { return append([]PatrolAppKind(nil), patrolAppKinds...) }

func patrolAppKindOf(app PatrolApp) (PatrolAppKind, bool) {
	for _, kind := range patrolAppKinds {
		if kind.App == app {
			return kind, true
		}
	}
	return PatrolAppKind{}, false
}

// PatrolAppErrorCode says why Patrol could not read an app.
type PatrolAppErrorCode string

const (
	PatrolAppInvalid     PatrolAppErrorCode = "invalid"
	PatrolAppUnreachable PatrolAppErrorCode = "unreachable"
	PatrolAppRejected    PatrolAppErrorCode = "rejected"
	PatrolAppUnexpected  PatrolAppErrorCode = "unexpected"
	PatrolAppCertificate PatrolAppErrorCode = "certificate"
)

// PatrolAppError carries a message that is safe to show: it never contains what
// the app answered or the secret.
type PatrolAppError struct {
	Code    PatrolAppErrorCode
	Message string
	// Fingerprint is the certificate that was not trusted, for the person to
	// accept.
	Fingerprint string
}

func (e *PatrolAppError) Error() string { return e.Message }

const (
	patrolAppTimeout          = 10 * time.Second
	patrolAppMaxResponseBytes = 16 << 20
	// patrolAppMaxListBytes is for a list of health problems, and for one item of
	// a queue.
	patrolAppMaxListBytes = 8 << 20
	// A queue page carries far more than Patrol uses, so it can be long. It is read
	// one item at a time.
	patrolAppMaxQueueBytes = 64 << 20
	patrolAppQueuePage     = 200
	// Every item costs memory, however short it is in the answer.
	patrolAppMaxListItems = 1000
	patrolAppMaxTorrents  = 100_000
)

// normalizePatrolAppURL accepts what people paste, such as "192.168.1.5:7878",
// and keeps a base path but nothing after it.
func normalizePatrolAppURL(raw string) (string, error) {
	invalid := &PatrolAppError{Code: PatrolAppInvalid, Message: "Enter the address you open the app at, such as http://192.168.1.5:8080."}
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 {
		return "", invalid
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return "", invalid
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", invalid
	}
	if port := parsed.Port(); port != "" {
		if number, err := strconv.Atoi(port); err != nil || number < 1 || number > 65535 {
			return "", invalid
		}
	}
	clean := url.URL{Scheme: parsed.Scheme, Host: parsed.Host}
	if base := path.Clean("/" + parsed.Path); base != "/" {
		clean.Path = base
	}
	return clean.String(), nil
}

// piholeAddress turns the page people open Pi-hole at, such as
// http://pi.hole/admin, into the address its API is under.
func piholeAddress(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return address
	}
	base, _, found := strings.Cut(parsed.Path+"/", "/admin/")
	if !found {
		return address
	}
	parsed.Path, parsed.RawPath = base, ""
	return parsed.String()
}

// patrolAppClient talks to one app. It is not safe for concurrent use.
type patrolAppClient struct {
	connection PatrolAppConnection
	http       *http.Client
	// session is Pi-hole's session ID. qBittorrent's lives in the cookie jar.
	session string
}

func newPatrolAppClient(connection PatrolAppConnection) *patrolAppClient {
	client := tlsutil.CreateHTTPClientWithTimeout(true, connection.Fingerprint, patrolAppTimeout)
	// A redirect could carry the secret to another server.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if transport, ok := client.Transport.(*http.Transport); ok {
		transport.DialContext = securityutil.NewValidatedOutboundDialer(patrolAppOutbound(connection.OutboundPolicy), patrolAppTimeout)
		if connection.OutboundPolicy != "" {
			// A proxy would connect for us, to an address nothing here checked.
			transport.Proxy = nil
		}
	}
	client.Jar, _ = cookiejar.New(nil)
	return &patrolAppClient{connection: connection, http: client}
}

// patrolAppOutbound says where an app may live. Cloud metadata and link-local
// addresses never qualify. Whoever runs the instance may use the rest,
// including Pulse's own machine. An organization's administrator may not reach
// that machine, nor private networks on Pulse Cloud. A saved policy this
// version doesn't know gets the narrowest rules.
func patrolAppOutbound(policy internalsecurity.ConnectionOutboundPolicy) securityutil.RestrictedOutboundHTTPOptions {
	return securityutil.RestrictedOutboundHTTPOptions{
		AllowLoopback:            policy == "",
		AllowPrivateIPs:          policy == "" || policy == internalsecurity.ConnectionOutboundTenantLAN,
		TreatSpecialUseAsPrivate: true,
	}
}

func (c *patrolAppClient) name() string {
	kind, _ := patrolAppKindOf(c.connection.App)
	return kind.Name
}

func (c *patrolAppClient) do(ctx context.Context, method, endpoint string, header http.Header, body []byte) (int, []byte, error) {
	return c.doLimited(ctx, method, endpoint, header, body, patrolAppMaxResponseBytes)
}

func (c *patrolAppClient) doLimited(ctx context.Context, method, endpoint string, header http.Header, body []byte, maxBytes int) (int, []byte, error) {
	response, err := c.open(ctx, method, endpoint, header, body)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(maxBytes)+1))
	if err != nil {
		return 0, nil, c.connectionError(err)
	}
	if len(data) > maxBytes {
		return 0, nil, c.tooLong()
	}
	return response.StatusCode, data, nil
}

// open sends a request. The caller closes the answer's body.
func (c *patrolAppClient) open(ctx context.Context, method, endpoint string, header http.Header, body []byte) (*http.Response, error) {
	target, err := internalsecurity.ValidateOutboundFetchURL(ctx, c.connection.URL+endpoint, patrolAppOutbound(c.connection.OutboundPolicy))
	if err != nil {
		return nil, c.connectionError(err)
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, &PatrolAppError{Code: PatrolAppInvalid, Message: "Patrol can't use that address."}
	}
	for key, values := range header {
		request.Header[key] = values
	}
	request.Header.Set("Accept", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return nil, c.connectionError(err)
	}
	switch response.StatusCode {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		// A reverse proxy says this for an app that is gone, and an app itself
		// only while it can't do its work.
		response.Body.Close()
		return nil, &PatrolAppError{Code: PatrolAppUnreachable, Message: "Pulse can't reach " + c.name() + ": the server at its address says it is not available."}
	}
	return response, nil
}

func (c *patrolAppClient) connectionError(err error) error {
	var (
		mismatch  *tlsutil.FingerprintMismatchError
		authority x509.UnknownAuthorityError
		hostname  x509.HostnameError
		invalid   x509.CertificateInvalidError
		verify    *tls.CertificateVerificationError
	)
	// First, because it wraps the others and carries the certificate.
	if errors.As(err, &verify) || errors.As(err, &mismatch) || errors.As(err, &authority) || errors.As(err, &hostname) || errors.As(err, &invalid) {
		result := &PatrolAppError{Code: PatrolAppCertificate, Message: "Pulse doesn't trust " + c.name() + "'s certificate."}
		if mismatch != nil {
			result.Message = c.name() + "'s certificate has changed since it was connected."
			result.Fingerprint = mismatch.Actual
		} else if verify != nil && len(verify.UnverifiedCertificates) > 0 {
			leaf := sha256.Sum256(verify.UnverifiedCertificates[0].Raw)
			result.Fingerprint = hex.EncodeToString(leaf[:])
		}
		return result
	}
	reason := "could not connect"
	var lookup *net.DNSError
	var timeout net.Error
	switch {
	case errors.As(err, &lookup):
		reason = "the name could not be found"
	case errors.As(err, &timeout) && timeout.Timeout():
		reason = "it did not answer in time"
	case strings.Contains(err.Error(), "connection refused"):
		reason = "the connection was refused"
	case strings.Contains(err.Error(), "not allowed"):
		reason = "Patrol may not connect to that address"
	}
	return &PatrolAppError{Code: PatrolAppUnreachable, Message: fmt.Sprintf("Pulse can't reach %s: %s.", c.name(), reason)}
}

func (c *patrolAppClient) rejected() error {
	kind, _ := patrolAppKindOf(c.connection.App)
	what := strings.ToLower(kind.SecretLabel)
	if kind.SecretLabel == "API key" {
		what = kind.SecretLabel
	}
	if kind.NeedsUsername {
		what = "user name or " + what
	}
	return &PatrolAppError{Code: PatrolAppRejected, Message: fmt.Sprintf("%s did not accept the %s.", kind.Name, what)}
}

func (c *patrolAppClient) unexpected() error {
	return &PatrolAppError{Code: PatrolAppUnexpected, Message: "That address answered, but not the way " + c.name() + " does."}
}

func (c *patrolAppClient) tooLong() error {
	return &PatrolAppError{Code: PatrolAppUnexpected, Message: c.name() + " sent more than Patrol can read."}
}

func (c *patrolAppClient) decode(status int, data []byte, into any) error {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return c.rejected()
	}
	if status != http.StatusOK || json.Unmarshal(data, into) != nil {
		return c.unexpected()
	}
	return nil
}

// patrolAppList is a JSON list that refuses more than patrolAppMaxListItems.
type patrolAppList[T any] []T

func (l *patrolAppList[T]) UnmarshalJSON(data []byte) error {
	*l = nil
	return eachPatrolAppItem(json.NewDecoder(bytes.NewReader(data)), patrolAppMaxListItems, func(item T) { *l = append(*l, item) })
}

// eachPatrolAppItem reads a JSON list one item at a time.
func eachPatrolAppItem[T any](decoder *json.Decoder, limit int, visit func(T)) error {
	start, err := decoder.Token()
	if err != nil {
		return err
	}
	if start == nil {
		return nil
	}
	if start != json.Delim('[') {
		return errors.New("not a list")
	}
	for count := 0; decoder.More(); count++ {
		if count == limit {
			return errors.New("too many items")
		}
		var item T
		if err := decoder.Decode(&item); err != nil {
			return err
		}
		visit(item)
	}
	_, err = decoder.Token()
	return err
}

// patrolAppStream bounds an answer that is decoded while it arrives: the whole
// of it by total, and what has to be in memory at once by item.
type patrolAppStream struct {
	body        io.Reader
	item, total int
	// err is why reading stopped early, which the decoder does not always say.
	err error
}

var errPatrolAppTooLong = errors.New("answer is too long")

func (s *patrolAppStream) Read(p []byte) (int, error) {
	room := min(s.item, s.total)
	if room <= 0 {
		s.err = errPatrolAppTooLong
		return 0, s.err
	}
	n, err := s.body.Read(p[:min(len(p), room)])
	s.item -= n
	s.total -= n
	if err != nil && err != io.EOF {
		s.err = err
	}
	return n, err
}

func (c *patrolAppClient) close() {
	if c.session != "" {
		// Pi-hole allows few sessions at once, so give this one back.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _, _ = c.do(ctx, http.MethodDelete, "/api/auth", http.Header{"X-Ftl-Sid": {c.session}}, nil)
		c.session = ""
	}
	c.http.CloseIdleConnections()
}

// patrolAppReport is what an app said about itself.
type patrolAppReport struct {
	// trouble is a problem that is plain from one answer. Empty when there is none.
	trouble string
	summary string
	// waiting and left describe unfinished downloads, so that a queue that never
	// moves can be told from one that does.
	waiting map[string]float64
}

func (c *patrolAppClient) read(ctx context.Context) (patrolAppReport, error) {
	switch c.connection.App {
	case PatrolAppPihole:
		return c.readPihole(ctx)
	case PatrolAppRadarr, PatrolAppSonarr:
		return c.readArr(ctx)
	case PatrolAppQBittorrent:
		return c.readQBittorrent(ctx)
	default:
		return patrolAppReport{}, &PatrolAppError{Code: PatrolAppInvalid, Message: "Patrol doesn't know that app."}
	}
}

func (c *patrolAppClient) readPihole(ctx context.Context) (patrolAppReport, error) {
	get := func() (int, []byte, error) {
		header := http.Header{}
		if c.session != "" {
			header.Set("X-FTL-SID", c.session)
		}
		return c.do(ctx, http.MethodGet, "/api/dns/blocking", header, nil)
	}
	status, data, err := get()
	if err == nil && status == http.StatusUnauthorized && c.connection.Secret != "" {
		if err = c.loginPihole(ctx); err == nil {
			status, data, err = get()
		}
	}
	if err != nil {
		return patrolAppReport{}, err
	}
	var answer struct {
		Blocking string   `json:"blocking"`
		Timer    *float64 `json:"timer"`
	}
	if err := c.decode(status, data, &answer); err != nil {
		return patrolAppReport{}, err
	}
	report := patrolAppReport{summary: "Blocking is on."}
	switch answer.Blocking {
	case "enabled":
	case "disabled":
		if answer.Timer == nil {
			report.trouble = "Ad blocking is turned off."
			break
		}
		minutes := max(1, int(*answer.Timer/60+0.5))
		report.summary = fmt.Sprintf("Blocking is paused and comes back in about %s.", formatPatrolWatchMinutes(minutes))
	case "failed":
		report.trouble = "Pi-hole says its DNS service has failed."
	default:
		return patrolAppReport{}, c.unexpected()
	}
	switch {
	case !c.connection.AnswersDNS:
		report.summary += " Pulse can't reach its DNS port, so only blocking is checked."
	case !c.answersDNS(ctx):
		// Worse than blocking being off, so this is what to say.
		report.trouble = "Pi-hole has stopped answering DNS questions."
	default:
		report.summary = "DNS is answering. " + report.summary
	}
	return report, nil
}

func (c *patrolAppClient) loginPihole(ctx context.Context) error {
	body, err := json.Marshal(map[string]string{"password": c.connection.Secret})
	if err != nil {
		return c.rejected()
	}
	status, data, err := c.do(ctx, http.MethodPost, "/api/auth", http.Header{"Content-Type": {"application/json"}}, body)
	if err != nil {
		return err
	}
	if status == http.StatusTooManyRequests {
		return &PatrolAppError{Code: PatrolAppUnexpected, Message: "Pi-hole has too many open sessions or sign-ins. Patrol will try again."}
	}
	var answer struct {
		Session struct {
			Valid bool   `json:"valid"`
			SID   string `json:"sid"`
		} `json:"session"`
	}
	if err := c.decode(status, data, &answer); err != nil {
		return err
	}
	if !answer.Session.Valid || answer.Session.SID == "" {
		return c.rejected()
	}
	c.session = answer.Session.SID
	return nil
}

// patrolAppDNSPort is a variable for tests.
var patrolAppDNSPort = "53"

// answersDNS asks the app itself for a name. Any answer counts, also "no such
// name": the question is whether DNS works at all.
func (c *patrolAppClient) answersDNS(ctx context.Context) bool {
	parsed, err := url.Parse(c.connection.URL)
	if err != nil {
		return false
	}
	server := net.JoinHostPort(parsed.Hostname(), patrolAppDNSPort)
	// Not through Go's resolver, which can answer from this machine's hosts file
	// and takes a refusal for silence.
	client := dns.Client{Timeout: 3 * time.Second, Dialer: &net.Dialer{Timeout: 3 * time.Second, ControlContext: func(ctx context.Context, _, address string, _ syscall.RawConn) error {
		// Checked here, on the address the name turned out to have.
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		return securityutil.ValidateOutboundHost(ctx, host, patrolAppOutbound(c.connection.OutboundPolicy))
	}}}
	question := new(dns.Msg).SetQuestion("pi.hole.", dns.TypeA)
	for range 2 {
		if _, _, err := client.ExchangeContext(ctx, question, server); err == nil {
			return true
		}
	}
	return false
}

type patrolArrQueueItem struct {
	ID         int     `json:"id"`
	DownloadID string  `json:"downloadId"`
	Status     string  `json:"status"`
	State      string  `json:"trackedDownloadState"`
	SizeLeft   float64 `json:"sizeleft"`
}

func (c *patrolAppClient) readArrQueue(ctx context.Context, header http.Header) ([]patrolArrQueueItem, error) {
	response, err := c.open(ctx, http.MethodGet, fmt.Sprintf("/api/v3/queue?page=1&pageSize=%d&sortKey=timeleft&sortDirection=ascending", patrolAppQueuePage), header, nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, c.rejected()
	default:
		return nil, c.unexpected()
	}
	stream := &patrolAppStream{body: response.Body, item: patrolAppMaxListBytes, total: patrolAppMaxQueueBytes}
	queue, err := decodeArrQueue(stream)
	switch {
	case stream.err == errPatrolAppTooLong:
		return nil, c.tooLong()
	case stream.err != nil:
		return nil, c.connectionError(stream.err)
	case err != nil:
		return nil, c.unexpected()
	}
	return queue, nil
}

func decodeArrQueue(stream *patrolAppStream) ([]patrolArrQueueItem, error) {
	decoder := json.NewDecoder(stream)
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return nil, errors.New("not a queue")
	}
	var queue []patrolArrQueueItem
	var total *int
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		switch key {
		case "totalRecords":
			err = decoder.Decode(&total)
		case "records":
			err = eachPatrolAppItem(decoder, patrolAppMaxListItems-len(queue), func(item patrolArrQueueItem) {
				queue = append(queue, item)
				stream.item = patrolAppMaxListBytes
			})
		default:
			var other json.RawMessage
			err = decoder.Decode(&other)
		}
		if err != nil {
			return nil, err
		}
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("more than a queue")
	}
	if total == nil {
		return nil, errors.New("no total")
	}
	return queue, nil
}

func (c *patrolAppClient) readArr(ctx context.Context) (patrolAppReport, error) {
	header := http.Header{"X-Api-Key": {c.connection.Secret}}
	status, data, err := c.doLimited(ctx, http.MethodGet, "/api/v3/health", header, nil, patrolAppMaxListBytes)
	if err != nil {
		return patrolAppReport{}, err
	}
	var health patrolAppList[struct {
		Source  string `json:"source"`
		Type    string `json:"type"`
		Message string `json:"message"`
	}]
	if err := c.decode(status, data, &health); err != nil {
		return patrolAppReport{}, err
	}
	queue, err := c.readArrQueue(ctx, header)
	if err != nil {
		return patrolAppReport{}, err
	}

	report := patrolAppReport{waiting: make(map[string]float64)}
	for _, item := range health {
		if item.Type != "error" {
			continue
		}
		switch {
		case strings.HasPrefix(item.Source, "DownloadClient"):
			report.trouble = c.name() + " can't use its download client."
		case strings.HasPrefix(item.Source, "Indexer"):
			report.trouble = c.name() + " has no working indexer to search."
		case strings.HasPrefix(item.Source, "RootFolder"):
			report.trouble = c.name() + " can't find the folder it saves to."
		default:
			continue
		}
		break
	}
	for _, item := range queue {
		switch item.Status {
		case "paused", "delay":
			continue
		case "downloadClientUnavailable":
			report.trouble = c.name() + " can't reach its download client."
		}
		key := item.DownloadID
		if key == "" {
			key = strconv.Itoa(item.ID)
		}
		// Sonarr lists a season once per episode with the same download.
		report.waiting[key+"\x00"+item.Status+"\x00"+item.State] = item.SizeLeft
	}
	switch count := len(report.waiting); count {
	case 0:
		report.summary = "Nothing is waiting to download."
	case 1:
		report.summary = "1 download in progress."
	default:
		report.summary = fmt.Sprintf("%d downloads in progress.", count)
	}
	return report, nil
}

func (c *patrolAppClient) loginQBittorrent(ctx context.Context) error {
	form := url.Values{"username": {c.connection.Username}, "password": {c.connection.Secret}}
	header := http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"},
		"Referer":      {c.connection.URL},
	}
	status, data, err := c.do(ctx, http.MethodPost, "/api/v2/auth/login", header, []byte(form.Encode()))
	if err != nil {
		return err
	}
	switch {
	case status == http.StatusNoContent, status == http.StatusOK && strings.HasPrefix(string(data), "Ok"):
		return nil
	case status == http.StatusForbidden && strings.Contains(string(data), "banned"):
		// The user name and password may well be right.
		return &PatrolAppError{Code: PatrolAppRejected, Message: "qBittorrent has banned Pulse's address for a while after too many failed sign-ins."}
	case status == http.StatusUnauthorized, status == http.StatusForbidden, status == http.StatusOK && strings.HasPrefix(string(data), "Fail"):
		return c.rejected()
	default:
		return c.unexpected()
	}
}

// patrolTorrentCount counts qBittorrent's torrents without keeping the list.
type patrolTorrentCount struct{ finished, seeding, broken int }

func (t *patrolTorrentCount) UnmarshalJSON(data []byte) error {
	type torrent struct {
		State    string  `json:"state"`
		Progress float64 `json:"progress"`
	}
	return eachPatrolAppItem(json.NewDecoder(bytes.NewReader(data)), patrolAppMaxTorrents, func(item torrent) {
		switch item.State {
		case "error", "missingFiles":
			t.broken++
		case "uploading", "stalledUP", "forcedUP", "queuedUP", "checkingUP":
			t.finished++
			t.seeding++
		case "moving", "checkingResumeData":
			// qBittorrent carries on with these by itself when it is done.
			if item.Progress >= 1 {
				t.finished++
				t.seeding++
			}
		default:
			if item.Progress >= 1 {
				t.finished++
			}
		}
	})
}

func (c *patrolAppClient) readQBittorrent(ctx context.Context) (patrolAppReport, error) {
	const torrentsPath = "/api/v2/torrents/info"
	status, data, err := c.do(ctx, http.MethodGet, torrentsPath, nil, nil)
	if err == nil && (status == http.StatusForbidden || status == http.StatusUnauthorized) {
		if err = c.loginQBittorrent(ctx); err == nil {
			status, data, err = c.do(ctx, http.MethodGet, torrentsPath, nil, nil)
		}
	}
	if err != nil {
		return patrolAppReport{}, err
	}
	var torrents patrolTorrentCount
	if err := c.decode(status, data, &torrents); err != nil {
		return patrolAppReport{}, err
	}
	status, data, err = c.do(ctx, http.MethodGet, "/api/v2/transfer/info", nil, nil)
	if err != nil {
		return patrolAppReport{}, err
	}
	var transfer struct {
		Connection string `json:"connection_status"`
	}
	if err := c.decode(status, data, &transfer); err != nil {
		return patrolAppReport{}, err
	}

	finished, seeding, broken := torrents.finished, torrents.seeding, torrents.broken
	report := patrolAppReport{summary: fmt.Sprintf("%d of %d finished torrents are seeding.", seeding, finished)}
	if finished == 0 {
		report.summary = "There are no finished torrents to seed."
	}
	switch {
	case transfer.Connection == "disconnected":
		report.trouble = "qBittorrent has no network connection."
	case broken == 1:
		report.trouble = "1 torrent has an error or is missing its files."
	case broken > 1:
		report.trouble = fmt.Sprintf("%d torrents have errors or are missing their files.", broken)
	case finished > 0 && seeding == 0:
		report.trouble = "None of the finished torrents are seeding."
	}
	return report, nil
}

// suggestPatrolApp guesses which app a resource runs and where it answers. host
// is the machine a Docker container runs on.
func suggestPatrolApp(resource, host unifiedresources.Resource) (PatrolApp, string) {
	text := strings.ToLower(resource.Name)
	if resource.Docker != nil {
		text += " " + strings.ToLower(resource.Docker.Image)
	}
	for _, kind := range patrolAppKinds {
		for _, name := range kind.names {
			if !strings.Contains(text, name) {
				continue
			}
			if resource.Type != unifiedresources.ResourceTypeAppContainer {
				return kind.App, patrolAppURLAt(resource, kind.port)
			}
			if resource.Docker != nil {
				for _, port := range resource.Docker.Ports {
					if port.PrivatePort == kind.port && port.PublicPort > 0 && port.Protocol != "udp" {
						return kind.App, patrolAppURLAt(host, port.PublicPort)
					}
				}
			}
			return kind.App, ""
		}
	}
	return "", ""
}

func patrolAppURLAt(resource unifiedresources.Resource, port int) string {
	for _, address := range resource.Identity.IPAddresses {
		ip := net.ParseIP(strings.TrimSpace(address))
		if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		if port == 80 {
			return "http://" + ip.String()
		}
		return "http://" + net.JoinHostPort(ip.String(), strconv.Itoa(port))
	}
	return ""
}
