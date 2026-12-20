// Package featureregistry embeds the same release list used by the web bundle.
package featureregistry

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed src/utils/featureReleases.json
var registry string

// Stage keeps unapproved or missing features in development.
func Stage(name string) string {
	var entries map[string]struct{ Stage, Approval string }
	if json.Unmarshal([]byte(registry), &entries) == nil {
		entry := entries[name]
		if strings.TrimSpace(entry.Approval) != "" && (entry.Stage == "preview" || entry.Stage == "released") {
			return entry.Stage
		}
	}
	return "build"
}
