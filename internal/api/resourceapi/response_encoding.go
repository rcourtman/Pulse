package resourceapi

import (
	"encoding/json"
	"net/http"

	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

// replyBody notes whether any of a reply has been sent. A JSON encoder sends
// nothing until the whole value is encoded, so an untouched body after an error
// means the value could not be encoded and another reply can still be given.
type replyBody struct {
	http.ResponseWriter
	started bool
}

func (b *replyBody) Write(data []byte) (int, error) {
	b.started = true
	return b.ResponseWriter.Write(data)
}

// encodeResources sends value as JSON. It returns an error only when nothing was
// sent. A client that stopped reading is not an error here.
func encodeResources(w http.ResponseWriter, value any) error {
	w.Header().Set("Content-Type", "application/json")
	body := &replyBody{ResponseWriter: w}
	if err := json.NewEncoder(body).Encode(value); err != nil && !body.started {
		return err
	}
	return nil
}

// writeResourceJSON gives an error for a value JSON cannot carry, instead of an
// empty reply marked successful.
func writeResourceJSON(w http.ResponseWriter, value any) {
	if err := encodeResources(w, value); err != nil {
		log.Error().Err(err).Msg("Failed to encode resource response")
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// writeResourceList sends a page of resources. Readings come from monitored
// machines, so one that cannot be encoded is left out and logged rather than
// hiding every other machine on the page.
func writeResourceList(w http.ResponseWriter, response ResourcesResponse) {
	response = response.NormalizeCollections()
	if encodeResources(w, response) == nil {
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
