package providers

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/pkg/secretredact"
)

// maxMaskedErrorBytes is far above any real error message.
const maxMaskedErrorBytes = 1 << 20

// keyMaskingTransport removes the credential a request was sent with from an
// error response to it. Some providers and proxies repeat the request in their
// error text, which Pulse logs and shows.
type keyMaskingTransport struct {
	base http.RoundTripper
	// extraHeaders names the operator's own request headers, whose values can
	// be secrets too.
	extraHeaders []string
}

// maskKeysInErrors applies keyMaskingTransport to a provider's client.
func maskKeysInErrors(client *http.Client) *http.Client {
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.Transport = &keyMaskingTransport{base: base}
	return client
}

func (t *keyMaskingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp.StatusCode < http.StatusBadRequest || resp.Body == nil {
		return resp, err
	}
	credentials := requestCredentials(req, t.extraHeaders)
	if len(credentials) == 0 {
		return resp, nil
	}

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxMaskedErrorBytes))
	closeErr := resp.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("read error response: %w", readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close error response: %w", closeErr)
	}
	for _, credential := range credentials {
		body = bytes.ReplaceAll(body, []byte(credential), []byte(secretredact.Placeholder))
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Del("Content-Length")
	return resp, nil
}

// CloseIdleConnections keeps http.Client.CloseIdleConnections working.
func (t *keyMaskingTransport) CloseIdleConnections() {
	if closer, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func requestCredentials(req *http.Request, extraHeaders []string) []string {
	var found []string
	add := func(value string) {
		// Local servers often take a dummy key such as "x". Hiding a short one
		// would garble the message, which Pulse also reads to decide on a retry.
		if value = strings.TrimSpace(value); len(value) >= 8 {
			found = append(found, value)
		}
	}
	add(req.Header.Get("x-api-key"))
	add(req.Header.Get(geminiAPIKeyHeader))
	for _, name := range extraHeaders {
		value := req.Header.Get(name)
		add(value)
		if _, token, ok := strings.Cut(value, " "); ok {
			add(token)
		}
	}
	if _, password, ok := req.BasicAuth(); ok {
		add(password)
	}
	if _, value, ok := strings.Cut(req.Header.Get("Authorization"), " "); ok {
		add(value)
	}
	return found
}
