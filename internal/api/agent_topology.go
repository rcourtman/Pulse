package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

const maxAgentTopologyResponseBytes = 4 << 20

// HandleTopology serves GET /api/agent/topology, returning Pulse's live
// infrastructure topology and verified service dependencies for the
// authenticated organization.
func (h *AgentContextHandler) HandleTopology(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.resources == nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	now := time.Now().UTC()
	opts, parseErr := parseAgentTopologyOptions(r, now)
	if parseErr != "" {
		http.Error(w, parseErr, http.StatusBadRequest)
		return
	}

	orgID := GetOrgID(r.Context())
	registry, err := h.resources.buildRegistry(orgID)
	if err != nil {
		http.Error(w, sanitizeErrorForClient(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	snapshot, ok := unified.BuildTopology(registry.ListForPresentation(), opts)
	if !ok {
		writeJSONError(w, http.StatusNotFound, agentcapabilities.AgentErrCodeResourceNotFound, "Resource not found in live topology")
		return
	}

	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(snapshot); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "topology_encode_failed", "Failed to encode live topology")
		return
	}
	if buf.Len() > maxAgentTopologyResponseBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "topology_response_too_large", "Topology response exceeds maximum size; pass limit, summaryOnly=true, or a narrower filter")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func singleQueryParam(q url.Values, name string) (string, bool, string) {
	vals, ok := q[name]
	if !ok {
		return "", false, ""
	}
	if len(vals) > 1 {
		return "", true, fmt.Sprintf("Duplicate %s query parameter is not allowed", name)
	}
	return strings.TrimSpace(vals[0]), true, ""
}

var allowedAgentTopologyQueryParams = map[string]bool{
	agentcapabilities.ResourceIDArgumentName: true,
	"platform":                               true,
	"network":                                true,
	"relationshipType":                       true,
	"anonymize":                              true,
	"summaryOnly":                            true,
	"limit":                                  true,
}

func parseAgentTopologyOptions(r *http.Request, now time.Time) (unified.TopologyOptions, string) {
	opts := unified.TopologyOptions{Now: now}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return opts, "Invalid query string"
	}
	for key := range q {
		if !allowedAgentTopologyQueryParams[key] {
			return opts, "Unknown query parameter is not allowed"
		}
	}
	if val, _, errMsg := singleQueryParam(q, agentcapabilities.ResourceIDArgumentName); errMsg != "" {
		return opts, errMsg
	} else {
		opts.ResourceID = val
	}
	if val, _, errMsg := singleQueryParam(q, "platform"); errMsg != "" {
		return opts, errMsg
	} else {
		opts.Platform = val
	}
	if val, _, errMsg := singleQueryParam(q, "network"); errMsg != "" {
		return opts, errMsg
	} else {
		opts.Network = val
	}
	if val, _, errMsg := singleQueryParam(q, "relationshipType"); errMsg != "" {
		return opts, errMsg
	} else {
		opts.RelationshipType = val
	}
	if raw, present, errMsg := singleQueryParam(q, "anonymize"); errMsg != "" {
		return opts, errMsg
	} else if present {
		if raw == "" {
			return opts, "Invalid anonymize value: use true or false"
		}
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return opts, "Invalid anonymize value: use true or false"
		}
		opts.Anonymize = parsed
	}
	if raw, present, errMsg := singleQueryParam(q, "summaryOnly"); errMsg != "" {
		return opts, errMsg
	} else if present {
		if raw == "" {
			return opts, "Invalid summaryOnly value: use true or false"
		}
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return opts, "Invalid summaryOnly value: use true or false"
		}
		opts.SummaryOnly = parsed
	}
	if raw, present, errMsg := singleQueryParam(q, "limit"); errMsg != "" {
		return opts, errMsg
	} else if present {
		if raw == "" {
			return opts, "Invalid limit value: use a positive integer"
		}
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			return opts, "Invalid limit value: use a positive integer"
		}
		if parsed > unified.TopologyMaxLimit {
			parsed = unified.TopologyMaxLimit
		}
		opts.Limit = parsed
	}
	return opts, ""
}
