package api

import (
	"regexp"

	"github.com/rcourtman/pulse-go-rewrite/pkg/secretredact"
)

var pushTokenInPath = regexp.MustCompile(`(/api/+push/+)[^/]+`)

// loggablePath returns a request path for the log. A push check's address
// contains the token that lets a job report to it, so that part is hidden.
func loggablePath(path string) string {
	return pushTokenInPath.ReplaceAllString(path, "${1}"+secretredact.Placeholder)
}
