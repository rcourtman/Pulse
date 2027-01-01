package dockeragent

import "strings"

// OwnContainerNames drops the names a container holds only because another
// container links to it. Docker lists those beside the container's own name,
// as "/web/db" for `--link database:db` on "web", and sorts them all together,
// so the first name can be the linking container's. A list with no name of the
// container's own is returned as it is.
func OwnContainerNames(names []string) []string {
	own := make([]string, 0, len(names))
	for _, name := range names {
		if trimmed := strings.TrimPrefix(strings.TrimSpace(name), "/"); trimmed != "" && !strings.Contains(trimmed, "/") {
			own = append(own, name)
		}
	}
	if len(own) == 0 {
		return names
	}
	return own
}
