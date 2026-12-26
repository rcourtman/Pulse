// Package protocol negotiates the reporting and remote configuration
// namespace for an existing agent when a Pulse server rolls back to v5.
package protocol

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

const (
	namespace  = "/api/agents/agent"
	ReportPath = namespace + "/report"
	LookupPath = namespace + "/lookup"
)

// Version selects both the namespace and the wire format for one exchange.
type Version uint8

const (
	Unified Version = iota
	V5
)

// Only these three operations participate in negotiation. Enrolment, command
// authority, updates and credential lifecycle always use their own contracts.
func (p Version) path(canonical string) string {
	if p == V5 {
		return "/api/agents/host" + strings.TrimPrefix(canonical, namespace)
	}
	return canonical
}

func (p Version) ReportPath() string { return p.path(ReportPath) }
func (p Version) LookupPath() string { return p.path(LookupPath) }
func (p Version) ConfigPath(id string) string {
	return p.path(namespace + "/" + url.PathEscape(id) + "/config")
}

// Peer belongs to one destination. The hint only changes when to check the
// version. It never authorizes a v5 request without current evidence.
type Peer struct {
	checkVersionFirst atomic.Bool
}

// Do starts on the unified route. Only a missing route and a positive version
// check permit a second request. While on v5, check first to avoid a failed
// report every interval and switch back on the first report after an upgrade.
// A missing route's response body is discarded before probing so a client
// with one connection per host can make progress.
func (p *Peer) Do(ctx context.Context, client *http.Client, base string, request func(Version) (*http.Response, error)) (*http.Response, Version, error) {
	checked := p.checkVersionFirst.Load()
	if checked && isV5(ctx, client, base) {
		resp, err := request(V5)
		return resp, V5, err
	}
	if checked {
		p.checkVersionFirst.Store(false)
	}

	resp, err := request(Unified)
	if err != nil || resp.StatusCode != http.StatusNotFound || checked {
		return resp, Unified, err
	}
	_ = resp.Body.Close()
	resp.Body = http.NoBody
	if !isV5(ctx, client, base) {
		return resp, Unified, nil
	}
	p.checkVersionFirst.Store(true)
	resp, err = request(V5)
	return resp, V5, err
}

func isV5(ctx context.Context, client *http.Client, base string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/version", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Cache-Control", "no-cache")
	// The version is public. Use the configured TLS transport, without the
	// report's token or cookies and without following any redirect.
	probe := *client
	probe.Jar = nil
	resp, err := securityutil.DoAgentControlPlaneRequest(&probe, req)
	if err != nil {
		return false
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return false
	}
	if securityutil.LimitResponseBody(resp, 64*1024) != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	var info struct {
		Version string `json:"version"`
	}
	if err != nil || json.Unmarshal(body, &info) != nil {
		return false
	}
	version, err := agentidentity.Version(info.Version)
	return err == nil && strings.HasPrefix(version, "v5.")
}
