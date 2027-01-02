package dockeragent

import (
	"regexp"
	"strings"
)

var imageIDPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// IsImageID reports whether id is a full immutable image ID.
func IsImageID(id string) bool {
	return imageIDPattern.MatchString(id)
}

// ImageTags drops the placeholder Docker reports for an untagged image.
func ImageTags(repoTags []string) []string {
	tags := make([]string, 0, len(repoTags))
	for _, tag := range repoTags {
		if tag = strings.TrimSpace(tag); tag != "" && tag != "<none>:<none>" {
			tags = append(tags, tag)
		}
	}
	return tags
}
