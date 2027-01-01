package api

import (
	"net/http"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
)

// writeAgentContextError answers an agent read with the stable error envelope
// its siblings use, so a client can branch on the code instead of the text.
func writeAgentContextError(w http.ResponseWriter, status int, message string) {
	switch status {
	case http.StatusBadRequest:
		writeJSONError(w, status, agentcapabilities.AgentErrCodeInvalidRequest, message)
	case http.StatusNotFound:
		writeJSONError(w, status, agentcapabilities.AgentErrCodeResourceNotFound, message)
	case http.StatusMethodNotAllowed:
		writeJSONError(w, status, "method_not_allowed", message)
	case http.StatusServiceUnavailable:
		writeJSONError(w, status, "resource_inventory_unavailable", message)
	default:
		writeJSONError(w, status, "internal_error", message)
	}
}
