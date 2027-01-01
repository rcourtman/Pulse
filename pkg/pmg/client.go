package pmg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/pkg/tlsutil"
	"github.com/rs/zerolog/log"
)

const maxResponseBodyBytes int64 = 8 << 20 // 8 MiB

func readResponseBodyLimited(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxResponseBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxResponseBodyBytes {
		return nil, fmt.Errorf("response body exceeds %d bytes", maxResponseBodyBytes)
	}
	return body, nil
}

type Client struct {
	baseURL    string
	baseAPIURL *url.URL
	httpClient *http.Client
	auth       auth
	config     ClientConfig
	mu         sync.Mutex
}

func (c *Client) apiBaseURL() (*url.URL, error) {
	if c.baseAPIURL != nil {
		return c.baseAPIURL, nil
	}
	baseURL := strings.TrimSpace(c.baseURL)
	if baseURL == "" {
		return nil, fmt.Errorf("base URL is required")
	}
	parsed, err := securityutil.NormalizeHTTPBaseURL(baseURL, "")
	if err != nil {
		return nil, fmt.Errorf("invalid base URL: %w", err)
	}
	c.baseAPIURL = parsed
	return parsed, nil
}

type ClientConfig struct {
	Host        string
	User        string
	Password    string
	TokenName   string
	TokenValue  string
	Fingerprint string
	VerifySSL   bool
	Timeout     time.Duration
	// DialContext, when set, opens every connection to the server and turns off
	// the environment's web proxy. It carries the outbound policy of a
	// connection saved by an organization.
	DialContext tlsutil.DialContextFunc
}

type auth struct {
	user       string
	realm      string
	ticket     string
	csrfToken  string
	tokenName  string
	tokenValue string
	expiresAt  time.Time
}

type apiResponse[T any] struct {
	Data T `json:"data"`
}

type VersionInfo struct {
	Version string `json:"version"`
	Release string `json:"release,omitempty"`
}

type MailStatistics struct {
	Count         flexibleFloat `json:"count"`
	CountIn       flexibleFloat `json:"count_in"`
	CountOut      flexibleFloat `json:"count_out"`
	SpamIn        flexibleFloat `json:"spamcount_in"`
	SpamOut       flexibleFloat `json:"spamcount_out"`
	VirusIn       flexibleFloat `json:"viruscount_in"`
	VirusOut      flexibleFloat `json:"viruscount_out"`
	BouncesIn     flexibleFloat `json:"bounces_in"`
	BouncesOut    flexibleFloat `json:"bounces_out"`
	BytesIn       flexibleFloat `json:"bytes_in"`
	BytesOut      flexibleFloat `json:"bytes_out"`
	GreylistCount flexibleFloat `json:"glcount"`
	JunkIn        flexibleFloat `json:"junk_in"`
	RBLRejects    flexibleFloat `json:"rbl_rejects"`
	Pregreet      flexibleFloat `json:"pregreet_rejects"`
	AvgProcessSec flexibleFloat `json:"avptime"`
}

type MailCountEntry struct {
	Index          flexibleInt   `json:"index"`
	Time           flexibleInt   `json:"time"`
	Count          flexibleFloat `json:"count"`
	CountIn        flexibleFloat `json:"count_in"`
	CountOut       flexibleFloat `json:"count_out"`
	SpamIn         flexibleFloat `json:"spamcount_in"`
	SpamOut        flexibleFloat `json:"spamcount_out"`
	VirusIn        flexibleFloat `json:"viruscount_in"`
	VirusOut       flexibleFloat `json:"viruscount_out"`
	BouncesIn      flexibleFloat `json:"bounces_in"`
	BouncesOut     flexibleFloat `json:"bounces_out"`
	RBLRejects     flexibleFloat `json:"rbl_rejects"`
	PregreetReject flexibleFloat `json:"pregreet_rejects"`
}

type SpamScore struct {
	Level flexibleString `json:"level"` // A number from some gateways, text from others (#7474)
	Count flexibleInt    `json:"count"`
	Ratio flexibleFloat  `json:"ratio"`
}

// ClusterStatusEntry omits PMG's cluster id (cid): Pulse never reads it, and
// PMG 9 sends it as a string, which failed the whole cluster read (#2960).
type ClusterStatusEntry struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	IP          string `json:"ip"`
	Fingerprint string `json:"fingerprint"`

	// PMG merges the member's own /nodes/{node}/status into its entry. When it
	// cannot read that status it sends only ConnError in its place.
	ConnError string          `json:"conn_error"`
	InSync    *flexibleInt    `json:"insync"` // 0 once the last database sync is over 3 minutes old
	Uptime    flexibleInt     `json:"uptime"`
	LoadAvg   []flexibleFloat `json:"loadavg"` // 1, 5 and 15 minutes
	CPU       *flexibleFloat  `json:"cpu"`     // 0 to 1; null until PMG has two readings to compare
	Memory    *NodeCapacity   `json:"memory"`
	RootFS    *NodeCapacity   `json:"rootfs"`
}

// NodeCapacity is a node's memory or root filesystem, in bytes.
type NodeCapacity struct {
	Used  flexibleInt `json:"used"`
	Total flexibleInt `json:"total"`
}

// valid reports whether used and total can be shown as a percentage.
func (c *NodeCapacity) valid() bool {
	return c != nil && c.Total.Int64() > 0 && c.Used.Int64() >= 0 && c.Used.Int64() <= c.Total.Int64()
}

// CPUUsage is the share of the member's CPUs in use, or nil if PMG sent none.
func (e ClusterStatusEntry) CPUUsage() *float64 {
	if e.CPU == nil {
		return nil
	}
	usage := e.CPU.Float64()
	if math.IsNaN(usage) || usage < 0 || usage > 1 {
		return nil
	}
	return &usage
}

// MemoryBytes returns the member's used and total memory, or zeros if PMG sent none.
func (e ClusterStatusEntry) MemoryBytes() (used, total int64) {
	if !e.Memory.valid() {
		return 0, 0
	}
	return e.Memory.Used.Int64(), e.Memory.Total.Int64()
}

// RootDiskBytes returns the used and total space of the member's root
// filesystem, or zeros if PMG sent none.
func (e ClusterStatusEntry) RootDiskBytes() (used, total int64) {
	if !e.RootFS.valid() {
		return 0, 0
	}
	return e.RootFS.Used.Int64(), e.RootFS.Total.Int64()
}

// Status is the member's condition as PMG reports it. Type is only its role
// ("master", "node", or "-" without a cluster).
func (e ClusterStatusEntry) Status() string {
	switch {
	case strings.TrimSpace(e.ConnError) != "":
		return "unreachable"
	case e.InSync != nil && *e.InSync == 0:
		return "degraded"
	default:
		return "online"
	}
}

type QuarantineStatus struct {
	Count     flexibleInt   `json:"count"`
	AvgBytes  flexibleFloat `json:"avgbytes"`
	AvgSpam   flexibleFloat `json:"avgspam,omitempty"`
	Megabytes flexibleFloat `json:"mbytes"`
}

// QueueStatusEntry summarises one node's Postfix queues. PMG has no single
// queue-summary endpoint, so GetQueueStatus assembles it from qshape.
type QueueStatusEntry struct {
	Active    flexibleInt `json:"active"`
	Deferred  flexibleInt `json:"deferred"`
	Hold      flexibleInt `json:"hold"`
	Incoming  flexibleInt `json:"incoming"`
	OldestAge flexibleInt `json:"oldest_age,omitempty"` // Lower bound, in seconds, on the oldest active, deferred or incoming message

	oldestAgeMaxMinutes int64
	oldestAgeBounded    bool
	countLowerBound     int64
	totalCountObserved  bool
	deferredObserved    bool
	holdObserved        bool
}

// OldestAgeUpperMinutes returns the greatest possible whole-minute age of the
// oldest active, deferred or incoming entry (zero if all three are empty).
// A missing, inconsistent or open-ended observation may have no upper bound.
func (q QueueStatusEntry) OldestAgeUpperMinutes() (int64, bool) {
	return q.oldestAgeMaxMinutes, q.oldestAgeBounded
}

// CountObservations returns the sum of observed counts and their completeness
// separately from the existing numeric projection. A complete total requires
// a count from all four live qshape rows.
func (q QueueStatusEntry) CountObservations() (subtotal int64, total, deferred, hold bool) {
	return q.countLowerBound, q.totalCountObserved, q.deferredObserved, q.holdObserved
}

type queueShapeTotalCount struct {
	flexibleInt
	observed bool
}

func (c *queueShapeTotalCount) UnmarshalJSON(data []byte) error {
	if err := c.flexibleInt.UnmarshalJSON(data); err != nil {
		return err
	}
	// Keep existing count decoding, but a defaulted null/blank or a
	// non-integer value is not evidence that every entry is accounted for.
	raw := string(data)
	if strings.HasPrefix(raw, `"`) {
		raw, _ = strconv.Unquote(raw)
	}
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	c.observed = err == nil && n >= 0 && n == c.Int64()
	return nil
}

// queueShapeRow is one row of PMG's qshape output. Counts are recipients, and
// each bucket holds entries older than the previous bucket's limit and younger
// than its own, in minutes; 1280m+ has no upper limit.
type queueShapeRow struct {
	Domain  string               `json:"domain"`
	Total   queueShapeTotalCount `json:"total"`
	B5      flexibleInt          `json:"5m"`
	B10     flexibleInt          `json:"10m"`
	B20     flexibleInt          `json:"20m"`
	B40     flexibleInt          `json:"40m"`
	B80     flexibleInt          `json:"80m"`
	B160    flexibleInt          `json:"160m"`
	B320    flexibleInt          `json:"320m"`
	B640    flexibleInt          `json:"640m"`
	B1280   flexibleInt          `json:"1280m"`
	B1280Up flexibleInt          `json:"1280m+"`
}

func (r queueShapeRow) ageBoundsMinutes() (lower, upper int64, bounded bool) {
	buckets := []struct {
		count flexibleInt
		limit int64 // Exclusive upper limit; zero only for the open-ended bucket.
	}{
		{r.B5, 5}, {r.B10, 10}, {r.B20, 20}, {r.B40, 40}, {r.B80, 80},
		{r.B160, 160}, {r.B320, 320}, {r.B640, 640}, {r.B1280, 1280}, {r.B1280Up, 0},
	}
	var previousLimit int64
	remaining, bounded := r.Total.Int64(), r.Total.observed
	for _, b := range buckets {
		count := b.count.Int64()
		if count > 0 {
			lower, upper = previousLimit, b.limit-1
		}
		// Without a matching total, other entries could be older than the
		// last observed bucket. Subtract to avoid overflow when checking it.
		if count < 0 || count > remaining {
			bounded = false
		} else {
			remaining -= count
		}
		previousLimit = b.limit
	}
	return lower, upper, bounded && remaining == 0 && upper >= 0
}

// DomainStatisticsEntry represents aggregated statistics for a single domain.
// PMG reports every figure per direction, in as the receiving domain and out
// as the sending one, and never a combined figure.
type DomainStatisticsEntry struct {
	Domain   string        `json:"domain"`
	CountIn  flexibleFloat `json:"count_in"`
	CountOut flexibleFloat `json:"count_out"`
	SpamIn   flexibleFloat `json:"spamcount_in"`
	SpamOut  flexibleFloat `json:"spamcount_out"`
	VirusIn  flexibleFloat `json:"viruscount_in"`
	VirusOut flexibleFloat `json:"viruscount_out"`
	BytesIn  flexibleFloat `json:"bytes_in"`
	BytesOut flexibleFloat `json:"bytes_out"`
}

// BackupEntry represents a PMG configuration backup stored on a node.
type BackupEntry struct {
	Filename  string      `json:"filename"`
	Size      flexibleInt `json:"size"`
	Timestamp flexibleInt `json:"timestamp"`
}

// RelayDomainEntry represents a relay domain configured in PMG.
type RelayDomainEntry struct {
	Domain  string `json:"domain"`
	Comment string `json:"comment,omitempty"`
}

// NewClient creates a new PMG (Proxmox Mail Gateway) API client.
func NewClient(cfg ClientConfig) (*Client, error) {
	return NewClientWithContext(context.Background(), cfg)
}

// NewClientWithContext binds initial password authentication to its caller.
// Later polling remains independent of this construction context.
func NewClientWithContext(ctx context.Context, cfg ClientConfig) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 60 * time.Second
	}

	if !strings.HasPrefix(cfg.Host, "http://") && !strings.HasPrefix(cfg.Host, "https://") {
		cfg.Host = "https://" + cfg.Host
	}

	baseHostURL, err := securityutil.NormalizeHTTPBaseURL(cfg.Host, "")
	if err != nil {
		return nil, fmt.Errorf("invalid PMG host: %w", err)
	}
	// Logs must use validated input: a refused host can contain credentials.
	if baseHostURL.Scheme == "http" {
		log.Warn().Str("host", baseHostURL.String()).Msg("Using HTTP for PMG connection - consider enabling HTTPS")
	}
	baseAPIURL := securityutil.AppendURLPath(baseHostURL, "api2", "json")

	var user, realm string

	if cfg.TokenName != "" && cfg.TokenValue != "" {
		if strings.Contains(cfg.TokenName, "!") {
			parts := strings.Split(cfg.TokenName, "!")
			if len(parts) == 2 && strings.Contains(parts[0], "@") {
				userParts := strings.Split(parts[0], "@")
				if len(userParts) == 2 {
					user = userParts[0]
					realm = userParts[1]
					cfg.TokenName = parts[1]
				}
			}
		}
		if user == "" && cfg.User != "" {
			user = cfg.User
			if strings.Contains(cfg.User, "@") {
				parts := strings.Split(cfg.User, "@")
				if len(parts) == 2 {
					user = parts[0]
					realm = parts[1]
				}
			}
		}
		if realm == "" {
			realm = "pmg"
		}
	} else {
		parts := strings.Split(cfg.User, "@")
		if len(parts) == 2 {
			user = parts[0]
			realm = parts[1]
		} else {
			user = cfg.User
			realm = "pmg"
		}
	}

	httpClient := tlsutil.CreateHTTPClientWithDialer(cfg.VerifySSL, cfg.Fingerprint, cfg.Timeout, cfg.DialContext)

	client := &Client{
		baseURL:    baseAPIURL.String(),
		baseAPIURL: baseAPIURL,
		httpClient: httpClient,
		config:     cfg,
		auth: auth{
			user:       user,
			realm:      realm,
			tokenName:  cfg.TokenName,
			tokenValue: cfg.TokenValue,
		},
	}

	if cfg.Password != "" && cfg.TokenName == "" {
		if err := client.authenticate(ctx); err != nil {
			// A cancelled caller can still receive the server's reply to the
			// abandoned login (for example an empty response written after TLS
			// close_notify). Report the cancellation rather than that artefact.
			if ctxErr := ctx.Err(); ctxErr != nil && !errors.Is(err, ctxErr) {
				err = fmt.Errorf("%w: %w", ctxErr, err)
			}
			return nil, securityutil.WrapSignInError("authentication failed", err)
		}
	}

	return client, nil
}

func (c *Client) authenticate(ctx context.Context) error {
	username := c.auth.user
	if username != "" && !strings.Contains(username, "@") {
		username = username + "@" + c.auth.realm
	}

	payload := map[string]string{
		"username": username,
		"password": c.config.Password,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	baseAPIURL, err := c.apiBaseURL()
	if err != nil {
		return err
	}
	req, err := securityutil.NewRelativeRequestWithContext(ctx, http.MethodPost, baseAPIURL, "/access/ticket", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if err := c.handleAuthResponse(resp); err != nil {
		if shouldFallbackToForm(err) {
			return c.authenticateForm(ctx, username, c.config.Password)
		}
		return err
	}

	return nil
}

func (c *Client) authenticateForm(ctx context.Context, username, password string) error {
	data := url.Values{
		"username": {username},
		"password": {password},
	}

	baseAPIURL, err := c.apiBaseURL()
	if err != nil {
		return err
	}
	req, err := securityutil.NewRelativeRequestWithContext(ctx, http.MethodPost, baseAPIURL, "/access/ticket", strings.NewReader(data.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return c.handleAuthResponse(resp)
}

func (c *Client) handleAuthResponse(resp *http.Response) error {
	if resp.StatusCode != http.StatusOK {
		body, err := readResponseBodyLimited(resp.Body)
		if err != nil {
			return &authHTTPError{status: resp.StatusCode, body: err.Error()}
		}
		return &authHTTPError{status: resp.StatusCode, body: string(body)}
	}
	if err := securityutil.LimitResponseBody(resp, maxResponseBodyBytes); err != nil {
		return err
	}

	var result struct {
		Data struct {
			Ticket              string `json:"ticket"`
			CSRFPreventionToken string `json:"CSRFPreventionToken"`
		} `json:"data"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.auth.ticket = result.Data.Ticket
	c.auth.csrfToken = result.Data.CSRFPreventionToken
	c.auth.expiresAt = time.Now().Add(90 * time.Minute)

	return nil
}

type authHTTPError struct {
	status int
	body   string
}

// HTTPStatusCode is the status the server answered the login with.
func (e *authHTTPError) HTTPStatusCode() int { return e.status }

// answered reports whether the login itself was judged. The web server hands
// logins to a separate daemon and refuses bad credentials with 401. While that
// daemon is down it answers 595 to 599 on its own, which says nothing about them.
func (e *authHTTPError) answered() bool { return e.status < 595 || e.status > 599 }

func (e *authHTTPError) Error() string {
	if e.status == http.StatusUnauthorized || e.status == http.StatusForbidden {
		return fmt.Sprintf("authentication failed (status %d): %s", e.status, e.body)
	}
	if !e.answered() {
		return fmt.Sprintf("sign-in service unavailable (status %d): %s", e.status, e.body)
	}
	return fmt.Sprintf("authentication failed: %s", e.body)
}

func shouldFallbackToForm(err error) bool {
	if authErr, ok := err.(*authHTTPError); ok {
		switch authErr.status {
		case http.StatusBadRequest, http.StatusUnsupportedMediaType:
			return true
		}
	}
	return false
}

func (c *Client) ensureAuth(ctx context.Context) error {
	if c.config.Password == "" {
		return nil
	}

	c.mu.Lock()
	tokenAuthEnabled := c.auth.tokenName != ""
	expiresAt := c.auth.expiresAt
	c.mu.Unlock()

	if tokenAuthEnabled {
		return nil
	}

	if time.Now().After(expiresAt) {
		// Re-authentication must happen without holding c.mu because authenticate()
		// updates auth state through handleAuthResponse(), which also acquires c.mu.
		if err := c.authenticate(ctx); err != nil {
			return securityutil.WrapSignInError("re-authentication failed", err)
		}
	}

	return nil
}

func (c *Client) request(ctx context.Context, method, path string, params url.Values, body io.Reader, contentType string) (*http.Response, error) {
	if err := c.ensureAuth(ctx); err != nil {
		return nil, err
	}

	baseAPIURL, err := c.apiBaseURL()
	if err != nil {
		return nil, err
	}
	req, err := securityutil.NewRelativeRequestWithContext(ctx, method, baseAPIURL, path, body)
	if err != nil {
		return nil, err
	}

	if params != nil {
		req.URL.RawQuery = params.Encode()
	}

	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	c.mu.Lock()
	tokenName := c.auth.tokenName
	tokenValue := c.auth.tokenValue
	ticket := c.auth.ticket
	csrf := c.auth.csrfToken
	user := c.auth.user
	realm := c.auth.realm
	c.mu.Unlock()

	if tokenName != "" && tokenValue != "" {
		authHeader := fmt.Sprintf("PMGAPIToken=%s@%s!%s:%s", user, realm, tokenName, tokenValue)
		req.Header.Set("Authorization", authHeader)
	} else if ticket != "" {
		req.Header.Set("Cookie", "PMGAuthCookie="+ticket)
		if method != http.MethodGet && csrf != "" {
			req.Header.Set("CSRFPreventionToken", csrf)
		}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		body, err := readResponseBodyLimited(resp.Body)
		if err != nil {
			return nil, err
		}
		apiErr := fmt.Errorf("API error %d: %s", resp.StatusCode, string(body))
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("authentication error: %w", apiErr)
		}
		return nil, apiErr
	}

	if err := securityutil.LimitResponseBody(resp, maxResponseBodyBytes); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) getJSON(ctx context.Context, path string, params url.Values, out interface{}) error {
	resp, err := c.request(ctx, http.MethodGet, path, params, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	decoder := json.NewDecoder(resp.Body)
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}

	return nil
}

// GetVersion returns version information for the PMG instance.
func (c *Client) GetVersion(ctx context.Context) (*VersionInfo, error) {
	var resp apiResponse[*VersionInfo]
	if err := c.getJSON(ctx, "/version", nil, &resp); err != nil {
		return nil, err
	}
	if resp.Data == nil {
		return nil, fmt.Errorf("PMG GetVersion response missing data")
	}
	return resp.Data, nil
}

// GetToday returns the start and end of the gateway's current day for the
// statistics reads, as PMG's own statistics page requests it. Without a range
// PMG uses the last 24 hours, but rounds both ends down to local midnight, so
// it answers with yesterday.
func (c *Client) GetToday(ctx context.Context) (start, end int64, err error) {
	var resp apiResponse[struct {
		Time      flexibleInt `json:"time"`
		LocalTime flexibleInt `json:"localtime"`
	}]
	if err := c.getJSON(ctx, "/nodes/localhost/time", nil, &resp); err != nil {
		return 0, 0, err
	}
	now, local := resp.Data.Time.Int64(), resp.Data.LocalTime.Int64()
	if now <= 0 || local <= 0 {
		return 0, 0, fmt.Errorf("PMG GetToday response missing time")
	}
	// PMG applies its current UTC offset to the whole range, so midnight must
	// use that offset too, even when the clocks changed since. It reads the two
	// clocks one after the other, so they can straddle a second.
	offset := int64((time.Duration(local-now) * time.Second).Round(time.Minute) / time.Second)
	const day = 24 * 60 * 60
	start = (now+offset)/day*day - offset
	return start, start + day, nil
}

// statisticsRange leaves out a zero start or end, so PMG applies its default.
func statisticsRange(startTimeUnix, endTimeUnix int64) url.Values {
	params := url.Values{}
	if startTimeUnix > 0 {
		params.Set("starttime", fmt.Sprintf("%d", startTimeUnix))
	}
	if endTimeUnix > 0 {
		params.Set("endtime", fmt.Sprintf("%d", endTimeUnix))
	}
	return params
}

// GetMailStatistics returns the gateway's mail totals for a time range.
func (c *Client) GetMailStatistics(ctx context.Context, startTimeUnix, endTimeUnix int64) (*MailStatistics, error) {
	var resp apiResponse[*MailStatistics]
	if err := c.getJSON(ctx, "/statistics/mail", statisticsRange(startTimeUnix, endTimeUnix), &resp); err != nil {
		return nil, err
	}
	if resp.Data == nil {
		return nil, fmt.Errorf("PMG GetMailStatistics response missing data")
	}
	return resp.Data, nil
}

func (c *Client) GetMailCount(ctx context.Context, timespanSeconds int) ([]MailCountEntry, error) {
	params := url.Values{}
	if timespanSeconds > 0 {
		params.Set("timespan", fmt.Sprintf("%d", timespanSeconds))
	}

	var resp apiResponse[[]MailCountEntry]
	if err := c.getJSON(ctx, "/statistics/mailcount", params, &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

// GetSpamScores returns how many mails had each spam score in a time range.
func (c *Client) GetSpamScores(ctx context.Context, startTimeUnix, endTimeUnix int64) ([]SpamScore, error) {
	var resp apiResponse[[]SpamScore]
	if err := c.getJSON(ctx, "/statistics/spamscores", statisticsRange(startTimeUnix, endTimeUnix), &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

func (c *Client) GetClusterStatus(ctx context.Context, listSingle bool) ([]ClusterStatusEntry, error) {
	params := url.Values{}
	if listSingle {
		params.Set("list_single_node", "1")
	}
	var resp apiResponse[[]ClusterStatusEntry]
	if err := c.getJSON(ctx, "/config/cluster/status", params, &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

func (c *Client) GetQuarantineStatus(ctx context.Context, category string) (*QuarantineStatus, error) {
	path := fmt.Sprintf("/quarantine/%sstatus", category)
	var resp apiResponse[*QuarantineStatus]
	if err := c.getJSON(ctx, path, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Data == nil {
		return nil, fmt.Errorf("PMG GetQuarantineStatus response missing data")
	}
	return resp.Data, nil
}

// GetQueueStatus reads each Postfix queue's TOTAL row from qshape. The
// /postfix/queue path is only a directory index of queue names (#2960).
func (c *Client) GetQueueStatus(ctx context.Context, node string) (*QueueStatusEntry, error) {
	status := &QueueStatusEntry{oldestAgeBounded: true, totalCountObserved: true}
	queues := []struct {
		name     string
		count    *flexibleInt
		observed *bool
		ageless  bool
	}{
		{name: "active", count: &status.Active},
		{name: "deferred", count: &status.Deferred, observed: &status.deferredObserved},
		// Held mail waits for an operator by design, so its age is not a delivery delay.
		{name: "hold", count: &status.Hold, observed: &status.holdObserved, ageless: true},
		{name: "incoming", count: &status.Incoming},
	}
	path := fmt.Sprintf("/nodes/%s/postfix/qshape", url.PathEscape(node))
	for _, queue := range queues {
		var resp apiResponse[[]queueShapeRow]
		if err := c.getJSON(ctx, path, url.Values{"queue": {queue.name}}, &resp); err != nil {
			return nil, fmt.Errorf("%s queue: %w", queue.name, err)
		}
		total, ok := queueShapeTotal(resp.Data)
		if !ok {
			return nil, fmt.Errorf("PMG GetQueueStatus %s queue response missing TOTAL row", queue.name)
		}
		*queue.count = total.Total.flexibleInt
		if total.Total.observed {
			status.countLowerBound += total.Total.Int64()
		}
		if queue.observed != nil {
			*queue.observed = total.Total.observed
		}
		status.totalCountObserved = status.totalCountObserved && total.Total.observed
		if !queue.ageless {
			lower, upper, bounded := total.ageBoundsMinutes()
			status.OldestAge = max(status.OldestAge, flexibleInt(lower*60))
			status.oldestAgeMaxMinutes = max(status.oldestAgeMaxMinutes, upper)
			status.oldestAgeBounded = status.oldestAgeBounded && bounded
		}
	}
	return status, nil
}

func queueShapeTotal(rows []queueShapeRow) (queueShapeRow, bool) {
	for _, row := range rows {
		if row.Domain == "TOTAL" {
			return row, true
		}
	}
	return queueShapeRow{}, false
}

// ListBackups returns configuration backup archives available on a PMG node.
func (c *Client) ListBackups(ctx context.Context, node string) ([]BackupEntry, error) {
	path := fmt.Sprintf("/nodes/%s/backup", url.PathEscape(node))
	var resp apiResponse[[]BackupEntry]
	if err := c.getJSON(ctx, path, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

// ListRelayDomains returns relay domains configured on the PMG instance.
func (c *Client) ListRelayDomains(ctx context.Context) ([]RelayDomainEntry, error) {
	var resp apiResponse[[]RelayDomainEntry]
	if err := c.getJSON(ctx, "/config/domains", nil, &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

// GetDomainStatistics returns per-domain statistics for a time range.
func (c *Client) GetDomainStatistics(ctx context.Context, startTimeUnix, endTimeUnix int64) ([]DomainStatisticsEntry, error) {
	var resp apiResponse[[]DomainStatisticsEntry]
	if err := c.getJSON(ctx, "/statistics/domains", statisticsRange(startTimeUnix, endTimeUnix), &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}
