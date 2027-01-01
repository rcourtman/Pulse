package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rs/zerolog/log"
)

const (
	hostMetadataAgentBasePath = "/api/agents/metadata"
	maxHostDisplayNameLength  = 100
)

func hostMetadataPathParts(path string) (agentID string, isCollection bool, ok bool) {
	switch {
	case path == hostMetadataAgentBasePath || path == hostMetadataAgentBasePath+"/":
		return "", true, true
	case strings.HasPrefix(path, hostMetadataAgentBasePath+"/"):
		return strings.TrimPrefix(path, hostMetadataAgentBasePath+"/"), false, true
	default:
		return "", false, false
	}
}

// HostMetadataHandler handles agent metadata operations.
type HostMetadataHandler struct {
	mtPersistence *config.MultiTenantPersistence
	storeResolver func(context.Context) *config.HostMetadataStore
}

// NewHostMetadataHandler creates a new host metadata handler
func NewHostMetadataHandler(mtPersistence *config.MultiTenantPersistence) *HostMetadataHandler {
	return &HostMetadataHandler{
		mtPersistence: mtPersistence,
	}
}

// SetStoreResolver makes API reads and writes use the active monitor's store.
// The persistence-backed store remains the initialization/test fallback.
func (h *HostMetadataHandler) SetStoreResolver(
	resolver func(context.Context) *config.HostMetadataStore,
) {
	h.storeResolver = resolver
}

func (h *HostMetadataHandler) getStore(ctx context.Context) *config.HostMetadataStore {
	if h != nil && h.storeResolver != nil {
		if store := h.storeResolver(ctx); store != nil {
			return store
		}
	}
	orgID := "default"
	if ctx != nil {
		if requestOrgID := GetOrgID(ctx); requestOrgID != "" {
			orgID = requestOrgID
		}
	}
	p, _ := h.mtPersistence.GetPersistence(orgID)
	return p.GetHostMetadataStore()
}

// Store returns the underlying metadata store for default tenant
func (h *HostMetadataHandler) Store() *config.HostMetadataStore {
	return h.getStore(context.Background())
}

// HandleGetMetadata retrieves metadata for a specific agent or all agents.
func (h *HostMetadataHandler) HandleGetMetadata(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	hostID, isCollection, ok := hostMetadataPathParts(r.URL.Path)
	if !ok {
		http.Error(w, "Invalid request path", http.StatusBadRequest)
		return
	}

	if isCollection {
		// Get all metadata (projected to public fields only; internal credential
		// pins are never exposed over the monitoring API).
		w.Header().Set("Content-Type", "application/json")
		store := h.getStore(r.Context())
		allMeta := store.GetAll()
		publicAll := make(map[string]*config.HostMetadata, len(allMeta))
		for id, meta := range allMeta {
			publicAll[id] = meta.PublicView()
		}
		json.NewEncoder(w).Encode(publicAll)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	if hostID != "" {
		// Get specific agent metadata (projected to public fields only).
		store := h.getStore(r.Context())
		meta := store.Get(hostID)
		if meta == nil {
			// Return empty metadata instead of 404
			json.NewEncoder(w).Encode(&config.HostMetadata{ID: hostID})
		} else {
			json.NewEncoder(w).Encode(meta.PublicView())
		}
	} else {
		// This shouldn't happen with current routing, but handle it anyway
		http.Error(w, "Invalid request path", http.StatusBadRequest)
	}
}

// HandleUpdateMetadata updates metadata for an agent.
func (h *HostMetadataHandler) HandleUpdateMetadata(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	hostID, isCollection, ok := hostMetadataPathParts(r.URL.Path)
	if !ok || isCollection || hostID == "" || hostID == "metadata" {
		http.Error(w, "Agent ID required", http.StatusBadRequest)
		return
	}

	var incoming config.HostMetadata
	fields, decoded := decodeBoundedMetadataPatch(w, r, &incoming)
	if !decoded {
		return
	}

	metadataPatchMu.Lock()
	unlockPatches := sync.OnceFunc(metadataPatchMu.Unlock)
	defer unlockPatches()
	store := h.getStore(r.Context())
	meta := store.Get(hostID)
	if meta == nil {
		meta = &config.HostMetadata{ID: hostID}
	}
	meta.ID = hostID
	if metadataPatchHasField(fields, "customDisplayName") {
		name := strings.TrimSpace(incoming.CustomDisplayName)
		if utf8.RuneCountInString(name) > maxHostDisplayNameLength || strings.ContainsFunc(name, unicode.IsControl) {
			http.Error(w, "Name must be one line of at most 100 characters", http.StatusBadRequest)
			return
		}
		meta.CustomDisplayName = name
	}
	if metadataPatchHasField(fields, "customUrl") {
		if errMsg := validateCustomURL(incoming.CustomURL); errMsg != "" {
			http.Error(w, errMsg, http.StatusBadRequest)
			return
		}
		meta.CustomURL = incoming.CustomURL
	}
	if metadataPatchHasField(fields, "description") {
		meta.Description = incoming.Description
	}
	if metadataPatchHasField(fields, "tags") {
		meta.Tags = cloneStringSlice(incoming.Tags)
	}
	if metadataPatchHasField(fields, "notes") {
		meta.Notes = cloneStringSlice(incoming.Notes)
	}

	// commandsEnabled lives in this record but is the administrator's command
	// policy, owned by PATCH /api/agents/agent/{id}/config. A value sent here is
	// ignored and the store keeps its own.
	if err := store.SetUserMetadata(hostID, meta); err != nil {
		log.Error().Err(err).Str("hostID", hostID).Msg("Failed to save host metadata")
		http.Error(w, metadataSaveErrorMessage(err), http.StatusInternalServerError)
		return
	}

	unlockPatches()

	log.Info().Str("hostID", hostID).Str("url", meta.CustomURL).Msg("Updated host metadata")

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(meta.PublicView())
}

// HandleDeleteMetadata removes metadata for an agent.
func (h *HostMetadataHandler) HandleDeleteMetadata(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	hostID, isCollection, ok := hostMetadataPathParts(r.URL.Path)
	if !ok || isCollection || hostID == "" || hostID == "metadata" {
		http.Error(w, "Agent ID required", http.StatusBadRequest)
		return
	}
	store := h.getStore(r.Context())
	if err := store.DeleteUserMetadata(hostID); err != nil {
		log.Error().Err(err).Str("hostID", hostID).Msg("Failed to delete host metadata")
		http.Error(w, "Failed to delete metadata", http.StatusInternalServerError)
		return
	}

	log.Info().Str("hostID", hostID).Msg("Deleted host metadata")

	w.WriteHeader(http.StatusNoContent)
}
