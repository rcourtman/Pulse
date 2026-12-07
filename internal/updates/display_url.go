package updates

import (
	"errors"
	"net/url"
	"strings"
)

// displayURL returns rawURL without its query string, fragment or userinfo.
// Pulse Pro downloads use short-lived signed URLs whose query string is the
// credential, and update errors are shown in the browser, kept in update
// history and written to the log. Host and path are enough to tell which
// artifact failed.
func displayURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		if cut := strings.IndexAny(trimmed, "?#"); cut >= 0 {
			return trimmed[:cut]
		}
		return trimmed
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return parsed.String()
}

// withDisplayURL rewrites a net/http client error, whose message quotes the
// full request URL, so that it carries only displayURL. The wrapped cause is
// kept, so errors.Is and errors.As still see timeouts and cancellations.
func withDisplayURL(err error) error {
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		return err
	}
	return &url.Error{Op: urlErr.Op, URL: displayURL(urlErr.URL), Err: urlErr.Err}
}
