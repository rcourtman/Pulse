package proxmox

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"
)

// APIErrorStatus returns the observed HTTP status, never a number quoted in a
// provider's error body. Unknown/local errors have no HTTP-status evidence.
func APIErrorStatus(err error) (int, bool) {
	var response *apiResponseError
	if errors.As(err, &response) && response != nil {
		return response.statusCode, true
	}
	var auth *authHTTPError
	if errors.As(err, &auth) && auth != nil {
		return auth.status, true
	}
	return 0, false
}

const maxStatusLineReason = 200

// APIErrorReason returns what Proxmox itself said about a failed request. It
// puts that in the HTTP status line and leaves the body at {"data":null}. The
// error's own text does not hold it, because callers look for words such as
// "timeout" and "403" in that text. It is meant for display only.
func APIErrorReason(err error) string {
	var response *apiResponseError
	if errors.As(err, &response) && response != nil {
		return response.reason
	}
	return ""
}

func statusLineReason(resp *http.Response) string {
	_, phrase, _ := strings.Cut(resp.Status, " ")
	phrase = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(phrase, ""), func(r rune) bool {
		return unicode.IsSpace(r) || !unicode.IsPrint(r)
	}), " ")
	// The standard phrase only repeats the number.
	if strings.EqualFold(phrase, http.StatusText(resp.StatusCode)) || phrase == fmt.Sprintf("status code %d", resp.StatusCode) {
		return ""
	}
	if runes := []rune(phrase); len(runes) > maxStatusLineReason {
		phrase = string(runes[:maxStatusLineReason])
	}
	return phrase
}
