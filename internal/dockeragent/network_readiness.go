package dockeragent

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/distribution/reference"
	ct "github.com/moby/moby/api/types/container"
)

const byparrProbe = `curl "http://127.0.0.1:${PORT}/health"`

func byparrHealthcheck(c *ct.Config) bool {
	if c == nil || c.Healthcheck == nil || !slices.Equal(c.Healthcheck.Test, []string{"CMD-SHELL", byparrProbe}) {
		return false
	}
	ref, err := reference.ParseNormalizedNamed(c.Image)
	return err == nil && ref.Name() == "ghcr.io/thephaseless/byparr"
}

// The shipped curl command returns zero even on HTTP 502. Require the
// application's positive browser result from this start, never a substring
// of an error, the progress meter, or a previous successful check.
func networkReady(in ct.InspectResponse) bool {
	h := in.State.Health
	if h != nil && h.Status != ct.Healthy {
		return false
	}
	if !byparrHealthcheck(in.Config) {
		return true
	}
	if h == nil || len(h.Log) == 0 {
		return false
	}
	last := h.Log[len(h.Log)-1]
	start, err := time.Parse(time.RFC3339Nano, in.State.StartedAt)
	if err != nil || last == nil || last.ExitCode != 0 || last.Start.Before(start) {
		return false
	}
	// curl can flush its progress meter on either side of the response.
	body := last.Output
	first, end := strings.IndexByte(body, '{'), strings.LastIndexByte(body, '}')
	if first < 0 || end <= first {
		return false
	}
	var result struct {
		Msg       string
		Version   string
		UserAgent string
		Detail    json.RawMessage
	}
	return json.Unmarshal([]byte(body[first:end+1]), &result) == nil &&
		result.Msg == "Byparr is working!" && result.Version != "" && result.UserAgent != "" && result.Detail == nil
}

// A refused connection during cold start can push the second Docker
// probe out by fifteen minutes. Wait for that real probe on both update
// and restore. Never change the template or execute a substitute command.
func slowByparrStart(c *ct.Config) bool {
	if !byparrHealthcheck(c) {
		return false
	}
	h := c.Healthcheck
	return h.Interval == 15*time.Minute && h.StartPeriod == 5*time.Second &&
		h.StartInterval == 0 && h.Timeout == 30*time.Second && h.Retries == 3
}

func readinessTimeout(in ct.InspectResponse) time.Duration {
	if slowByparrStart(in.Config) {
		return 17 * time.Minute
	}
	return 2 * time.Minute
}
