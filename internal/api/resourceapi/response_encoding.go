package resourceapi

import (
	"bytes"
	"encoding/json"
	"net/http"

	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

// writeResourceJSON encodes the whole reply before sending any of it, so a value
// JSON cannot carry gives an error instead of an empty reply marked successful.
func writeResourceJSON(w http.ResponseWriter, value any) {
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(value); err != nil {
		log.Error().Err(err).Msg("Failed to encode resource response")
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	writeEncodedResources(w, body.Bytes())
}

// writeResourceList sends a page of resources. Readings come from monitored
// machines, so one that cannot be encoded is left out and logged rather than
// hiding every other machine on the page.
func writeResourceList(w http.ResponseWriter, response ResourcesResponse) {
	response = response.NormalizeCollections()
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(response); err == nil {
		writeEncodedResources(w, body.Bytes())
		return
	}

	kept := make([]unified.Resource, 0, len(response.Data))
	for _, resource := range response.Data {
		if _, err := json.Marshal(resource); err != nil {
			log.Error().Err(err).Str("resource_id", resource.ID).Msg("Leaving out a resource that cannot be encoded")
			continue
		}
		kept = append(kept, resource)
	}
	response.Data = kept
	writeResourceJSON(w, response)
}

func writeEncodedResources(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}
