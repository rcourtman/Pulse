package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/agentbinding"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/deploy"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	unifiedresources "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

// DeployHandlers provides HTTP handlers for cluster agent deployment.
type DeployHandlers struct {
	store      *deploy.Store
	monitor    *monitoring.Monitor
	execServer *agentexec.Server
	// tenantMonitor resolves the request organization's monitor. The router
	// sets it so candidates and preflights never read another organization's
	// cluster nodes; without it the fixed monitor serves every request.
	tenantMonitor func(context.Context) *monitoring.Monitor

	// resolvePublicURL derives the Pulse URL for agent reachability checks.
	resolvePublicURL func(req *http.Request) string

	// config and persistence for token minting/validation in enroll flow.
	config      *config.Config
	persistence *config.ConfigPersistence

	// jobAdmissionMu serializes install-job admission (see HandleCreateJob and
	// HandleRetryJob).
	jobAdmissionMu sync.Mutex
	// Active preflight SSE subscriptions keyed by preflightID.
	sseMu   sync.Mutex
	sseSubs map[string]*deploySSESub
}

// deploySSESub tracks SSE clients for a single preflight job.
type deploySSESub struct {
	clients map[string]chan []byte // clientID -> event channel
	mu      sync.Mutex
}

// NewDeployHandlers creates a DeployHandlers instance.
func NewDeployHandlers(
	store *deploy.Store,
	monitor *monitoring.Monitor,
	execServer *agentexec.Server,
	resolvePublicURL func(req *http.Request) string,
	cfg *config.Config,
	persistence *config.ConfigPersistence,
) *DeployHandlers {
	return &DeployHandlers{
		store:            store,
		monitor:          monitor,
		execServer:       execServer,
		resolvePublicURL: resolvePublicURL,
		config:           cfg,
		persistence:      persistence,
		sseSubs:          make(map[string]*deploySSESub),
	}
}

// SetMonitorResolver makes candidates and preflights read the cluster nodes of
// each request's organization.
func (h *DeployHandlers) SetMonitorResolver(resolve func(context.Context) *monitoring.Monitor) {
	h.tenantMonitor = resolve
}

func (h *DeployHandlers) monitorFor(r *http.Request) *monitoring.Monitor {
	if h.tenantMonitor != nil {
		return h.tenantMonitor(r.Context())
	}
	return h.monitor
}

// --- Candidates ---

// candidateNode is the per-node response in the candidates list.
type candidateNode struct {
	NodeID     string `json:"nodeId"`
	Name       string `json:"name"`
	IP         string `json:"ip,omitempty"`
	HasAgent   bool   `json:"hasAgent"`
	Deployable bool   `json:"deployable"`
	Reason     string `json:"reason,omitempty"`
}

// sourceAgentInfo describes a connected agent that can execute SSH to peers.
type sourceAgentInfo struct {
	AgentID string `json:"agentId"`
	NodeID  string `json:"nodeId"`
	Online  bool   `json:"online"`
}

type candidatesResponse struct {
	ClusterID    string            `json:"clusterId"`
	ClusterName  string            `json:"clusterName"`
	SourceAgents []sourceAgentInfo `json:"sourceAgents"`
	Nodes        []candidateNode   `json:"nodes"`
}

// HandleCandidates returns deployment candidate nodes for a cluster.
// GET /api/clusters/{clusterId}/agent-deploy/candidates
func (h *DeployHandlers) HandleCandidates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	clusterID := extractClusterID(r.URL.Path, "/api/clusters/", "/agent-deploy/candidates")
	if clusterID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_cluster_id", "Cluster ID is required", nil)
		return
	}

	readState := h.monitorFor(r).GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		writeErrorResponse(w, http.StatusServiceUnavailable, "state_unavailable", "Resource state is unavailable", nil)
		return
	}

	// Build connected agents set
	connectedAgents := make(map[string]bool)
	for _, agent := range h.execServer.GetConnectedAgentsForOrganization(GetOrgID(r.Context())) {
		connectedAgents[agent.AgentID] = true
	}

	var (
		clusterName  string
		nodes        []candidateNode
		sourceAgents []sourceAgentInfo
	)
	connections := make(map[string]bool)

	for _, node := range readState.Nodes() {
		if node == nil {
			continue
		}
		if !node.IsClusterMember() {
			continue
		}
		// Match cluster by name (clusterID in URL = cluster name).
		if node.ClusterName() != clusterID {
			continue
		}
		connections[node.Instance()] = true
		if clusterName == "" {
			clusterName = node.ClusterName()
		}

		hasAgent := node.LinkedAgentID() != ""
		cn := candidateNode{
			NodeID:   node.ID(),
			Name:     nodeName(node),
			IP:       h.deployTargetIP(node),
			HasAgent: hasAgent,
		}

		if hasAgent {
			cn.Deployable = false
			cn.Reason = "already_agent"

			// This node has an agent — check if it's a source candidate.
			hostID := node.LinkedAgentID()
			if connectedAgents[hostID] {
				sourceAgents = append(sourceAgents, sourceAgentInfo{
					AgentID: hostID,
					NodeID:  node.ID(),
					Online:  true,
				})
			}
		} else if cn.IP == "" {
			// Preflight would reject the target anyway; say why up front so
			// the UI can point the operator at the member's connection
			// address instead of offering an install that cannot start.
			cn.Deployable = false
			cn.Reason = "no_address"
		} else {
			cn.Deployable = true
		}

		nodes = append(nodes, cn)
	}

	if len(connections) > 1 {
		writeAmbiguousClusterError(w, clusterID)
		return
	}

	resp := candidatesResponse{
		ClusterID:    clusterID,
		ClusterName:  clusterName,
		SourceAgents: sourceAgents,
		Nodes:        nodes,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// --- Preflight ---

type createPreflightRequest struct {
	SourceAgentID string   `json:"sourceAgentId"`
	TargetNodeIDs []string `json:"targetNodeIds"`
	MaxParallel   int      `json:"maxParallel"`
}

type createPreflightResponse struct {
	PreflightID string `json:"preflightId"`
	Status      string `json:"status"`
	EventsURL   string `json:"eventsUrl"`
}

// HandleCreatePreflight creates a preflight job and dispatches to the source agent.
// POST /api/clusters/{clusterId}/agent-deploy/preflights
func (h *DeployHandlers) HandleCreatePreflight(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	clusterID := extractClusterID(r.URL.Path, "/api/clusters/", "/agent-deploy/preflights")
	if clusterID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_cluster_id", "Cluster ID is required", nil)
		return
	}

	var req createPreflightRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_body", "Invalid request body", nil)
		return
	}

	req.SourceAgentID = strings.TrimSpace(req.SourceAgentID)
	if req.SourceAgentID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "missing_source_agent", "sourceAgentId is required", nil)
		return
	}
	if len(req.TargetNodeIDs) == 0 {
		writeErrorResponse(w, http.StatusBadRequest, "missing_targets", "At least one targetNodeIds entry is required", nil)
		return
	}
	if len(req.TargetNodeIDs) > 100 {
		writeErrorResponse(w, http.StatusBadRequest, "too_many_targets", "Maximum 100 targets per preflight", nil)
		return
	}

	// Verify source agent is connected.
	if !h.execServer.IsAgentConnectedForOrganization(resolveTenantOrgID(r), req.SourceAgentID) {
		writeErrorResponse(w, http.StatusConflict, "source_agent_offline", "Source agent is not connected", nil)
		return
	}

	// Resolve cluster nodes from read-state.
	readState := h.monitorFor(r).GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		writeErrorResponse(w, http.StatusServiceUnavailable, "state_unavailable", "Resource state is unavailable", nil)
		return
	}

	clusterName := ""
	sourceNodeID := ""
	nodesByID := make(map[string]*unifiedresources.NodeView)
	connections := make(map[string]bool)
	for _, node := range readState.Nodes() {
		if node == nil {
			continue
		}
		if node.ClusterName() == clusterID && node.IsClusterMember() {
			nodesByID[node.ID()] = node
			connections[node.Instance()] = true
			if clusterName == "" {
				clusterName = node.ClusterName()
			}
			if node.LinkedAgentID() == req.SourceAgentID {
				sourceNodeID = node.ID()
			}
		}
	}

	if len(connections) > 1 {
		writeAmbiguousClusterError(w, clusterID)
		return
	}

	if sourceNodeID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "source_not_in_cluster",
			"Source agent is not linked to a node in this cluster", nil)
		return
	}

	// Build deploy targets from requested node IDs.
	now := time.Now().UTC()
	jobID := generateID("pf")
	maxParallel := agentexec.NormalizeDeployMaxParallel(req.MaxParallel, 2)

	job := &deploy.Job{
		ID:            jobID,
		ClusterID:     clusterID,
		ClusterName:   clusterName,
		SourceAgentID: req.SourceAgentID,
		SourceNodeID:  sourceNodeID,
		OrgID:         resolveTenantOrgID(r),
		Status:        deploy.JobQueued,
		MaxParallel:   maxParallel,
		RetryMax:      0, // preflights don't retry
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	ctx := r.Context()
	if err := h.store.CreateJob(ctx, job); err != nil {
		log.Error().Err(err).Str("job_id", jobID).Msg("Failed to create preflight job")
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to create preflight job", nil)
		return
	}

	var targets []agentexec.DeployPreflightTarget
	for _, nodeID := range req.TargetNodeIDs {
		nodeID = strings.TrimSpace(nodeID)
		node, ok := nodesByID[nodeID]
		if !ok {
			continue // skip nodes not in cluster
		}
		ip := h.deployTargetIP(node)
		if ip == "" {
			continue // skip nodes without a literal IP the agent can reach
		}

		targetID := generateID("tgt")
		target := &deploy.Target{
			ID:        targetID,
			JobID:     jobID,
			NodeID:    nodeID,
			NodeName:  nodeName(node),
			NodeIP:    ip,
			Status:    deploy.TargetPending,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := h.store.CreateTarget(ctx, target); err != nil {
			log.Error().Err(err).Str("target_id", targetID).Msg("Failed to create preflight target")
			continue
		}
		targets = append(targets, agentexec.DeployPreflightTarget{
			TargetID: targetID,
			NodeName: nodeName(node),
			NodeIP:   ip,
		})
	}

	if len(targets) == 0 {
		_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobFailed)
		writeErrorResponse(w, http.StatusBadRequest, "no_valid_targets",
			"None of the requested nodes are valid deployment targets", nil)
		return
	}

	// Resolve Pulse URL for agent reachability.
	pulseURL := h.resolvePublicURL(r)
	if pulseURL == "" {
		_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobFailed)
		writeErrorResponse(w, http.StatusInternalServerError, "no_pulse_url",
			"Cannot determine Pulse URL for agent reachability", nil)
		return
	}

	requestID := generateID("req")
	payload := agentexec.DeployPreflightPayload{
		RequestID:   requestID,
		JobID:       jobID,
		Targets:     targets,
		PulseURL:    pulseURL,
		MaxParallel: maxParallel,
		Timeout:     120,
	}

	// Transition to running.
	_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobRunning)

	// Append job-created event.
	_ = h.store.AppendEvent(ctx, &deploy.Event{
		ID:        generateID("evt"),
		JobID:     jobID,
		Type:      deploy.EventJobCreated,
		Message:   fmt.Sprintf("Preflight started for %d targets", len(targets)),
		CreatedAt: now,
	})

	// Subscribe to progress before sending command to avoid race.
	progressCh := h.execServer.SubscribeDeployProgressForOrganization(job.OrgID, req.SourceAgentID, jobID, 64)

	// Send command to agent.
	if err := h.execServer.SendDeployPreflight(agentCommandContext(ctx), req.SourceAgentID, payload); err != nil {
		h.execServer.UnsubscribeDeployProgressForOrganization(job.OrgID, req.SourceAgentID, jobID)
		_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobFailed)
		log.Error().Err(err).Str("job_id", jobID).Msg("Failed to send preflight command")
		writeErrorResponse(w, http.StatusInternalServerError, "send_failed",
			"Failed to send preflight command to agent", nil)
		return
	}

	// Start background goroutine to process progress events.
	go h.processPreflightProgress(job.OrgID, jobID, req.SourceAgentID, progressCh)

	resp := createPreflightResponse{
		PreflightID: jobID,
		Status:      string(deploy.JobRunning),
		EventsURL:   fmt.Sprintf("/api/agent-deploy/preflights/%s/events", jobID),
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(resp)
}

// handleDeployJobStatus serves the shared GET status handler for preflight
// and deploy jobs (both are deploy.Job records in the same store). pathPrefix
// is the route prefix to strip, label the user-facing noun ("Preflight",
// "Job"), logNoun the log vocabulary ("preflight", "deploy").
func (h *DeployHandlers) handleDeployJobStatus(w http.ResponseWriter, r *http.Request, pathPrefix, label, logNoun string) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	jobID := extractPathSuffix(r.URL.Path, pathPrefix)
	if jobID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "missing_id", label+" ID is required", nil)
		return
	}
	// Strip /events suffix if present (shouldn't happen via routing, but be safe).
	jobID = strings.TrimSuffix(jobID, "/events")

	job, err := h.store.GetJob(r.Context(), jobID)
	if err != nil {
		log.Error().Err(err).Str("id", jobID).Msgf("Failed to get %s job", logNoun)
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to get "+strings.ToLower(label), nil)
		return
	}
	if job == nil {
		writeErrorResponse(w, http.StatusNotFound, "not_found", label+" not found", nil)
		return
	}

	// Tenant isolation: verify the job belongs to the caller's org.
	orgID := resolveTenantOrgID(r)
	if job.OrgID != orgID {
		writeErrorResponse(w, http.StatusNotFound, "not_found", label+" not found", nil)
		return
	}

	targets, err := h.store.GetTargetsForJob(r.Context(), jobID)
	if err != nil {
		log.Error().Err(err).Str("id", jobID).Msgf("Failed to get %s targets", strings.ToLower(label))
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to get targets", nil)
		return
	}

	resp := struct {
		*deploy.Job
		Targets []deploy.Target `json:"targets"`
	}{
		Job:     job,
		Targets: targets,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// handleDeployJobEvents streams SSE events for a preflight or deploy job:
// replay persisted events, then live events with heartbeats until the client
// disconnects or the job completes.
func (h *DeployHandlers) handleDeployJobEvents(w http.ResponseWriter, r *http.Request, pathPrefix, label, logNoun string) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Extract the job ID: <pathPrefix>{id}/events
	path := strings.TrimPrefix(r.URL.Path, pathPrefix)
	jobID := strings.TrimSuffix(path, "/events")
	if jobID == "" || jobID == path {
		writeErrorResponse(w, http.StatusBadRequest, "missing_id", label+" ID is required", nil)
		return
	}

	// Verify the job exists.
	job, err := h.store.GetJob(r.Context(), jobID)
	if err != nil {
		log.Error().Err(err).Str("id", jobID).Msgf("Failed to get %s job for SSE", logNoun)
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to get "+strings.ToLower(label), nil)
		return
	}
	if job == nil {
		writeErrorResponse(w, http.StatusNotFound, "not_found", label+" not found", nil)
		return
	}

	// Tenant isolation: verify the job belongs to the caller's org.
	orgID := resolveTenantOrgID(r)
	if job.OrgID != orgID {
		writeErrorResponse(w, http.StatusNotFound, "not_found", label+" not found", nil)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErrorResponse(w, http.StatusInternalServerError, "streaming_unsupported", "Streaming not supported", nil)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	// Register SSE client.
	clientID := generateID("sse")
	eventCh := h.addSSEClient(jobID, clientID)
	defer h.removeSSEClient(jobID, clientID)

	// A job that finished before this client was registered has already closed
	// the streams it knew of, so nothing would end this one.
	if current, err := h.store.GetJob(r.Context(), jobID); err == nil && current != nil {
		job = current
	}

	// Send existing events first (replay).
	events, replayErr := h.store.GetEventsForJob(r.Context(), jobID)
	if replayErr != nil {
		log.Error().Err(replayErr).Str("id", jobID).Msg("Failed to load events for SSE replay")
		// Send an error event so the client knows replay is incomplete.
		fmt.Fprintf(w, "event: error\ndata: {\"message\":\"failed to load event history\"}\n\n")
	}
	for _, evt := range events {
		data, _ := json.Marshal(evt)
		fmt.Fprintf(w, "data: %s\n\n", data)
	}
	flusher.Flush()

	// If job is already terminal, send final status and close.
	if isDeployJobTerminal(job.Status) {
		data, _ := json.Marshal(map[string]string{
			"type":   "job_complete",
			"status": string(job.Status),
		})
		fmt.Fprintf(w, "data: %s\n\n", data)
		flusher.Flush()
		return
	}

	// Stream new events.
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case eventData, ok := <-eventCh:
			if !ok {
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", eventData)
			flusher.Flush()
		case <-heartbeat.C:
			fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		}
	}
}

// HandleGetPreflight returns the current status of a preflight job.
// GET /api/agent-deploy/preflights/{preflightId}
func (h *DeployHandlers) HandleGetPreflight(w http.ResponseWriter, r *http.Request) {
	h.handleDeployJobStatus(w, r, "/api/agent-deploy/preflights/", "Preflight", "preflight")
}

// HandlePreflightEvents streams SSE events for a preflight job.
// GET /api/agent-deploy/preflights/{preflightId}/events
func (h *DeployHandlers) HandlePreflightEvents(w http.ResponseWriter, r *http.Request) {
	h.handleDeployJobEvents(w, r, "/api/agent-deploy/preflights/", "Preflight", "preflight")
}

// --- Progress processing ---

// processPreflightProgress reads deploy progress events from the agent and
// persists them as deploy events, also broadcasting to SSE clients.
func (h *DeployHandlers) processPreflightProgress(organizationID, jobID, agentID string, ch <-chan agentexec.DeployProgressPayload) {
	defer h.execServer.UnsubscribeDeployProgressForOrganization(organizationID, agentID, jobID)

	ctx := context.Background()

	for progress := range ch {
		// Persist as event.
		evt := &deploy.Event{
			ID:        generateID("evt"),
			JobID:     jobID,
			TargetID:  progress.TargetID,
			Type:      deploy.EventPreflightResult,
			Message:   progress.Message,
			Data:      progress.Data,
			CreatedAt: time.Now().UTC(),
		}
		if err := h.store.AppendEvent(ctx, evt); err != nil {
			log.Error().Err(err).Str("job_id", jobID).Msg("Failed to persist deploy event")
		}

		// Update target status based on progress phase.
		if progress.TargetID != "" {
			h.updateTargetFromProgress(ctx, progress)
		}

		// Broadcast to SSE clients.
		h.broadcastSSE(jobID, evt)

		if progress.Final {
			// Derive final job status from target statuses.
			// For preflights, TargetReady means "passed" (not active).
			finalStatus := derivePreflightJobStatus(ctx, h.store, jobID)
			_ = h.store.UpdateJobStatus(ctx, jobID, finalStatus)

			// Broadcast final status.
			finalEvt := &deploy.Event{
				ID:        generateID("evt"),
				JobID:     jobID,
				Type:      deploy.EventJobStatusChanged,
				Message:   fmt.Sprintf("Preflight completed: %s", finalStatus),
				CreatedAt: time.Now().UTC(),
			}
			_ = h.store.AppendEvent(ctx, finalEvt)
			h.broadcastSSE(jobID, finalEvt)

			// Close SSE channels for this job.
			h.closeSSESub(jobID)
			return
		}
	}

	// Channel closed without final — agent disconnected.
	_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobFailed)
	finalEvt := &deploy.Event{
		ID:        generateID("evt"),
		JobID:     jobID,
		Type:      deploy.EventError,
		Message:   "Source agent disconnected during preflight",
		CreatedAt: time.Now().UTC(),
	}
	_ = h.store.AppendEvent(ctx, finalEvt)
	h.broadcastSSE(jobID, finalEvt)
	h.closeSSESub(jobID)
}

// updateTargetFromProgress maps progress phases to target status transitions.
func (h *DeployHandlers) updateTargetFromProgress(ctx context.Context, p agentexec.DeployProgressPayload) {
	var newStatus deploy.TargetStatus
	var errMsg string

	switch {
	case p.Phase == agentexec.DeployPhasePreflightComplete && p.Status == agentexec.DeployStepOK:
		newStatus = deploy.TargetReady
	case p.Phase == agentexec.DeployPhasePreflightComplete && p.Status == agentexec.DeployStepFailed:
		newStatus = deploy.TargetFailedPermanent
		errMsg = p.Message
	case p.Phase == agentexec.DeployPhasePreflightComplete && p.Status == agentexec.DeployStepSkipped:
		newStatus = deploy.TargetSkippedAgent
	case p.Phase == agentexec.DeployPhasePreflightSSH && p.Status == agentexec.DeployStepStarted:
		newStatus = deploy.TargetPreflighting
	case p.Phase == agentexec.DeployPhasePreflightSSH && p.Status == agentexec.DeployStepFailed:
		newStatus = deploy.TargetFailedPermanent
		errMsg = p.Message
	case p.Phase == agentexec.DeployPhaseCanceled:
		newStatus = deploy.TargetCanceled
	default:
		return // intermediate step, no status change
	}

	if err := h.store.UpdateTargetStatus(ctx, p.TargetID, newStatus, errMsg); err != nil {
		log.Error().Err(err).
			Str("target_id", p.TargetID).
			Str("new_status", string(newStatus)).
			Msg("Failed to update target status from progress")
	}
}

// --- SSE subscription management ---

func (h *DeployHandlers) addSSEClient(jobID, clientID string) chan []byte {
	h.sseMu.Lock()
	defer h.sseMu.Unlock()

	sub, ok := h.sseSubs[jobID]
	if !ok {
		sub = &deploySSESub{clients: make(map[string]chan []byte)}
		h.sseSubs[jobID] = sub
	}

	ch := make(chan []byte, 64)
	sub.mu.Lock()
	sub.clients[clientID] = ch
	sub.mu.Unlock()
	return ch
}

func (h *DeployHandlers) removeSSEClient(jobID, clientID string) {
	h.sseMu.Lock()
	defer h.sseMu.Unlock()
	sub, ok := h.sseSubs[jobID]
	if !ok {
		return
	}

	sub.mu.Lock()
	defer sub.mu.Unlock()
	if ch, exists := sub.clients[clientID]; exists {
		close(ch)
		delete(sub.clients, clientID)
	}
	if len(sub.clients) == 0 {
		delete(h.sseSubs, jobID)
	}
}

func (h *DeployHandlers) broadcastSSE(jobID string, evt *deploy.Event) {
	h.sseMu.Lock()
	sub, ok := h.sseSubs[jobID]
	h.sseMu.Unlock()
	if !ok {
		return
	}

	data, err := json.Marshal(evt)
	if err != nil {
		return
	}

	sub.mu.Lock()
	defer sub.mu.Unlock()
	for _, ch := range sub.clients {
		select {
		case ch <- data:
		default:
			// Drop if client is slow.
		}
	}
}

func (h *DeployHandlers) closeSSESub(jobID string) {
	h.sseMu.Lock()
	sub, ok := h.sseSubs[jobID]
	if ok {
		delete(h.sseSubs, jobID)
	}
	h.sseMu.Unlock()

	if !ok {
		return
	}

	sub.mu.Lock()
	for id, ch := range sub.clients {
		close(ch)
		delete(sub.clients, id)
	}
	sub.mu.Unlock()
}

// --- Bootstrap Enrollment ---

// MintBootstrapTokenForTarget creates a single-use bootstrap token for a deploy target.
// Used by the deploy job creation flow to issue per-target tokens.
func (h *DeployHandlers) MintBootstrapTokenForTarget(req deploy.BootstrapTokenRequest, ownerUserID string) (rawToken string, tokenID string, err error) {
	if req.TTL <= 0 {
		return "", "", fmt.Errorf("TTL must be positive, got %v", req.TTL)
	}

	raw, err := auth.GenerateAPIToken()
	if err != nil {
		return "", "", fmt.Errorf("generate token: %w", err)
	}

	record, err := config.NewAPITokenRecord(raw,
		fmt.Sprintf("deploy-bootstrap:%s:%s", req.JobID, req.TargetID),
		[]string{config.ScopeAgentEnroll})
	if err != nil {
		return "", "", fmt.Errorf("create token record: %w", err)
	}

	exp := time.Now().UTC().Add(req.TTL)
	record.ExpiresAt = &exp
	record.OrgID = req.OrgID
	setAPITokenOwnerUserID(record, ownerUserID)
	if err := mergeAPITokenMetadata(record, req.BuildMetadata()); err != nil {
		return "", "", fmt.Errorf("attach bootstrap token metadata: %w", err)
	}

	config.Mu.Lock()
	var persistErr error
	_ = h.persistence.WithAPITokenWriteLock(func() error {
		if h.persistence != nil {
			if err := h.persistence.SyncPendingRootImportTokensAlreadyLocked(h.config); err != nil {
				persistErr = err
				return nil
			}
		}
		previousTokens := append([]config.APITokenRecord(nil), h.config.APITokens...)
		h.config.UpsertAPIToken(*record)
		if h.persistence != nil {
			if err := h.persistence.SaveAPITokensAlreadyLocked(h.config.APITokens); err != nil {
				if !config.IsDurablePublishSyncError(err) {
					h.config.APITokens = previousTokens
					h.config.SortAPITokens()
				}
				persistErr = err
				return nil
			}
		}
		return nil
	})
	config.Mu.Unlock()
	if persistErr != nil {
		log.Error().Err(persistErr).Msg("Failed to persist bootstrap token")
		return "", "", fmt.Errorf("persist bootstrap token: %w", persistErr)
	}

	return raw, record.ID, nil
}

// enrollRequest matches the design doc Section 3 enrollment payload.
type enrollRequest struct {
	Hostname        string `json:"hostname"`
	FQDN            string `json:"fqdn,omitempty"`
	MachineID       string `json:"machineId,omitempty"`
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	AgentVersion    string `json:"agentVersion"`
	CommandsEnabled bool   `json:"commandsEnabled,omitempty"`
	Proxmox         *struct {
		ClusterName string `json:"clusterName,omitempty"`
		NodeName    string `json:"nodeName,omitempty"`
	} `json:"proxmox,omitempty"`
	DeployJobID string `json:"deployJobId,omitempty"`
}

// HandleEnroll processes bootstrap token enrollment from freshly-deployed agents.
// POST /api/agents/agent/enroll
func (h *DeployHandlers) HandleEnroll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 1. Decode request body.
	var req enrollRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_body", "Invalid request body", nil)
		return
	}
	req.Hostname = strings.TrimSpace(req.Hostname)
	if req.Hostname == "" {
		writeErrorResponse(w, http.StatusBadRequest, "missing_hostname", "hostname is required", nil)
		return
	}

	// 2. Get bootstrap token from context (set by RequireAuth middleware).
	bootstrapToken := getAPITokenRecordFromRequest(r)
	if bootstrapToken == nil {
		writeErrorResponse(w, http.StatusUnauthorized, "no_token", "Bootstrap token required", nil)
		return
	}

	// 3. Validate token binding metadata.
	meta := bootstrapToken.Metadata
	if meta == nil {
		writeErrorResponse(w, http.StatusForbidden, "invalid_token", "Token is not a bootstrap deploy token", nil)
		return
	}
	jobID := meta[deploy.MetaKeyJobID]
	targetID := meta[deploy.MetaKeyTargetID]
	expectedNode := meta[deploy.MetaKeyExpectedNode]

	if jobID == "" || targetID == "" {
		writeErrorResponse(w, http.StatusForbidden, "invalid_token", "Token missing deploy binding", nil)
		return
	}

	// 4. Validate node name binding (if set).
	if expectedNode != "" && req.Hostname != expectedNode {
		proxmoxMatch := false
		if req.Proxmox != nil && req.Proxmox.NodeName == expectedNode {
			proxmoxMatch = true
		}
		if !proxmoxMatch {
			writeErrorResponse(w, http.StatusForbidden, "binding_mismatch",
				fmt.Sprintf("Token bound to node %q, got hostname %q", expectedNode, req.Hostname), nil)
			return
		}
	}

	// 5. Verify deploy target exists and is in correct state.
	ctx := r.Context()
	target, err := h.store.GetTarget(ctx, targetID)
	if err != nil || target == nil {
		writeErrorResponse(w, http.StatusNotFound, "target_not_found", "Deploy target not found", nil)
		return
	}
	if !target.AwaitsEnrollment() {
		writeErrorResponse(w, http.StatusConflict, "invalid_target_state",
			fmt.Sprintf("Target is in state %q, expected enrolling or installing", target.Status), nil)
		return
	}

	// 6. Verify target belongs to the job referenced in the token.
	if target.JobID != jobID {
		writeErrorResponse(w, http.StatusForbidden, "binding_mismatch",
			"Token job binding does not match target", nil)
		return
	}

	// 7. Prepare the long-lived, host-bound runtime token before consuming the
	// bootstrap token. The credential is not admitted to live state until the
	// atomic replacement below succeeds.
	runtimeRaw, err := auth.GenerateAPIToken()
	if err != nil {
		log.Error().Err(err).Msg("Failed to generate runtime token during enroll")
		writeErrorResponse(w, http.StatusInternalServerError, "token_error", "Failed to generate runtime token", nil)
		return
	}
	runtimeScopes := []string{
		config.ScopeAgentReport, config.ScopeAgentConfigRead,
		config.ScopeDockerReport, config.ScopeKubernetesReport,
	}
	if req.CommandsEnabled {
		runtimeScopes = append(runtimeScopes, config.ScopeAgentExec)
	}
	runtimeRecord, err := config.NewAPITokenRecord(runtimeRaw,
		fmt.Sprintf("agent:%s", req.Hostname),
		runtimeScopes)
	if err != nil {
		log.Error().Err(err).Msg("Failed to create runtime token record during enroll")
		writeErrorResponse(w, http.StatusInternalServerError, "token_error", "Failed to create runtime token", nil)
		return
	}
	boundOrgs := bootstrapToken.GetBoundOrgs()
	if len(boundOrgs) > 1 {
		writeErrorResponse(w, http.StatusUnauthorized, "invalid_token",
			"Bootstrap token has ambiguous organization binding", nil)
		return
	}
	effectiveOrg := strings.TrimSpace(bootstrapToken.OrgID)
	if len(boundOrgs) == 1 {
		effectiveOrg = strings.TrimSpace(boundOrgs[0])
	}
	runtimeRecord.OrgID = effectiveOrg
	runtimeRecord.OrgIDs = nil
	// Bind the runtime token to the deployed node's hostname only. The
	// agent's identity is the machine-derived ID its reports carry, which
	// Pulse acknowledges and the agent persists, so the first command-channel
	// registration backfills that ID. Enrollment used to invent
	// agent-<hostname> here and bind to it, which pinned the command channel
	// to an identity the agent abandons after its first acknowledged report.
	runtimeRecord.Metadata = map[string]string{
		"bound_hostname":               req.Hostname,
		"deploy_job_id":                jobID,
		agentExecBindingVersionKey:     agentExecBindingVersion,
		agentbinding.DeployIdentityKey: agentbinding.DeployIdentityAgent,
	}
	setAPITokenOwnerUserID(runtimeRecord, apiTokenOwnerUserID(*bootstrapToken))

	// 8. Replace the single-use bootstrap token with the runtime token in one
	// persisted transition. Holding the config lock through persistence prevents
	// concurrent enrollment from consuming the same token and prevents unrelated
	// token mutations from being omitted from the saved snapshot.
	config.Mu.Lock()
	var (
		consumedErr         bool
		invalidBootstrapErr bool
		persistErr          error
	)
	_ = h.persistence.WithAPITokenWriteLock(func() error {
		if h.persistence != nil {
			if err := h.persistence.SyncPendingRootImportTokensAlreadyLocked(h.config); err != nil {
				persistErr = err
				return nil
			}
		}
		h.config.SortAPITokens()
		var live *config.APITokenRecord
		liveIdx := -1
		hashMatches := 0
		for i := range h.config.APITokens {
			candidate := &h.config.APITokens[i]
			if !constantTimeStringEqual(candidate.Hash, bootstrapToken.Hash) {
				continue
			}
			hashMatches++
			if hashMatches > 1 {
				// Fail closed when multiple records share the bootstrap hash so
				// consuming one record never exposes a shadowed record to the old bearer.
				invalidBootstrapErr = true
				return nil
			}
			if candidate.ID != bootstrapToken.ID {
				invalidBootstrapErr = true
				return nil
			}
			live = candidate
			liveIdx = i
		}
		if live == nil || liveIdx < 0 {
			for i := range h.config.APITokens {
				if h.config.APITokens[i].ID == bootstrapToken.ID {
					invalidBootstrapErr = true
					return nil
				}
			}
			consumedErr = true
			return nil
		}
		// Reject ambiguous duplicate IDs before mutating the inventory so enrollment
		// can never delete an unrelated credential carrying the same ID.
		for j := range h.config.APITokens {
			if j != liveIdx && h.config.APITokens[j].ID == bootstrapToken.ID {
				invalidBootstrapErr = true
				return nil
			}
		}
		if live.Hash != bootstrapToken.Hash ||
			live.IsExpired() ||
			!live.HasScope(config.ScopeAgentEnroll) ||
			live.OrgID != bootstrapToken.OrgID ||
			!slices.Equal(live.GetBoundOrgs(), bootstrapToken.GetBoundOrgs()) ||
			apiTokenOwnerUserID(*live) != apiTokenOwnerUserID(*bootstrapToken) ||
			live.Metadata[deploy.MetaKeyJobID] != jobID ||
			live.Metadata[deploy.MetaKeyTargetID] != targetID ||
			live.Metadata[deploy.MetaKeyExpectedNode] != expectedNode {
			invalidBootstrapErr = true
			return nil
		}
		previousTokens := append([]config.APITokenRecord(nil), h.config.APITokens...)
		// Consume the exact validated index rather than scanning by ID.
		h.config.APITokens = append(h.config.APITokens[:liveIdx], h.config.APITokens[liveIdx+1:]...)
		h.config.SortAPITokens()
		h.config.UpsertAPIToken(*runtimeRecord)
		if h.persistence != nil {
			if err := h.persistence.SaveAPITokensAlreadyLocked(h.config.APITokens); err != nil {
				if !config.IsDurablePublishSyncError(err) {
					h.config.APITokens = previousTokens
					h.config.SortAPITokens()
				}
				persistErr = err
				return nil
			}
		}
		return nil
	})
	config.Mu.Unlock()
	if invalidBootstrapErr {
		writeErrorResponse(w, http.StatusUnauthorized, "invalid_token",
			"Bootstrap token is no longer valid for this enrollment", nil)
		return
	}
	if consumedErr {
		writeErrorResponse(w, http.StatusConflict, "token_already_consumed",
			"Bootstrap token has already been used", nil)
		return
	}
	if persistErr != nil {
		log.Error().Err(persistErr).Msg("Failed to persist deploy enrollment token replacement")
		writeErrorResponse(w, http.StatusInternalServerError, "token_persistence_error",
			"Failed to persist enrollment credentials", nil)
		return
	}

	// 9. Update target status to VERIFYING.
	_ = h.store.UpdateTargetStatus(ctx, targetID, deploy.TargetVerifying, "")

	// 10. Append enroll event.
	enrollEvt := &deploy.Event{
		ID:        generateID("evt"),
		JobID:     jobID,
		TargetID:  targetID,
		Type:      deploy.EventEnrollComplete,
		Message:   fmt.Sprintf("Agent enrolled from %s", req.Hostname),
		CreatedAt: time.Now().UTC(),
	}
	_ = h.store.AppendEvent(ctx, enrollEvt)

	// 11. Broadcast to SSE clients.
	h.broadcastSSE(jobID, enrollEvt)

	// 12. Return runtime token + config to agent.
	resp := map[string]any{
		"runtimeToken":   runtimeRaw,
		"runtimeTokenId": runtimeRecord.ID,
		"reportInterval": "30s",
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(resp)
}

// --- Deploy Jobs ---

type createJobRequest struct {
	SourceAgentID string   `json:"sourceAgentId"`
	PreflightID   string   `json:"preflightId"`
	TargetNodeIDs []string `json:"targetNodeIds"`
	Mode          string   `json:"mode"`
	MaxParallel   int      `json:"maxParallel"`
	RetryPolicy   *struct {
		MaxAttempts int `json:"maxAttempts"`
	} `json:"retryPolicy,omitempty"`
}

type createJobSkip struct {
	NodeID string `json:"nodeId"`
	Reason string `json:"reason"`
}

type createJobResponse struct {
	JobID           string          `json:"jobId"`
	AcceptedTargets []string        `json:"acceptedTargets"`
	SkippedTargets  []createJobSkip `json:"skippedTargets"`
	EventsURL       string          `json:"eventsUrl"`
}

// HandleCreateJob creates a deploy install job from preflight results.
// POST /api/clusters/{clusterId}/agent-deploy/jobs
func (h *DeployHandlers) HandleCreateJob(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	clusterID := extractClusterID(r.URL.Path, "/api/clusters/", "/agent-deploy/jobs")
	if clusterID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_cluster_id", "Cluster ID is required", nil)
		return
	}

	var req createJobRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_body", "Invalid request body", nil)
		return
	}

	req.SourceAgentID = strings.TrimSpace(req.SourceAgentID)
	if req.SourceAgentID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "missing_source_agent", "sourceAgentId is required", nil)
		return
	}
	req.PreflightID = strings.TrimSpace(req.PreflightID)
	if req.PreflightID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "missing_preflight_id", "preflightId is required", nil)
		return
	}
	if len(req.TargetNodeIDs) == 0 {
		writeErrorResponse(w, http.StatusBadRequest, "missing_targets", "At least one targetNodeIds entry is required", nil)
		return
	}

	// Verify source agent is connected.
	if !h.execServer.IsAgentConnectedForOrganization(resolveTenantOrgID(r), req.SourceAgentID) {
		writeErrorResponse(w, http.StatusConflict, "source_agent_offline", "Source agent is not connected", nil)
		return
	}

	ctx := r.Context()
	orgID := resolveTenantOrgID(r)

	// Verify preflight exists and belongs to same org.
	pfJob, err := h.store.GetJob(ctx, req.PreflightID)
	if err != nil {
		log.Error().Err(err).Str("preflight_id", req.PreflightID).Msg("Failed to get preflight job")
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to get preflight job", nil)
		return
	}
	if pfJob == nil {
		writeErrorResponse(w, http.StatusNotFound, "preflight_not_found", "Preflight job not found", nil)
		return
	}
	if pfJob.OrgID != orgID {
		writeErrorResponse(w, http.StatusNotFound, "preflight_not_found", "Preflight job not found", nil)
		return
	}
	if pfJob.Status != deploy.JobSucceeded && pfJob.Status != deploy.JobPartialSuccess {
		writeErrorResponse(w, http.StatusConflict, "preflight_not_passed",
			fmt.Sprintf("Preflight is in state %q, expected succeeded or partial_success", pfJob.Status), nil)
		return
	}

	// Verify cluster and source agent consistency.
	if pfJob.ClusterID != clusterID {
		writeErrorResponse(w, http.StatusBadRequest, "cluster_mismatch",
			"Preflight cluster does not match request cluster", nil)
		return
	}
	if pfJob.SourceAgentID != req.SourceAgentID {
		writeErrorResponse(w, http.StatusBadRequest, "source_agent_mismatch",
			"Preflight source agent does not match request source agent", nil)
		return
	}
	// Hold admission from the active-job check through the new job's insert,
	// so two concurrent requests cannot both pass and start overlapping
	// installs. The deploy store is this server's own SQLite file, so an
	// in-process lock serializes every admission against it.
	h.jobAdmissionMu.Lock()
	defer h.jobAdmissionMu.Unlock()
	if h.refuseDuringActiveInstall(w, r, orgID, clusterID) {
		return
	}

	// Get preflight targets — filter requested nodeIDs against Ready targets.
	pfTargets, err := h.store.GetTargetsForJob(ctx, req.PreflightID)
	if err != nil {
		log.Error().Err(err).Str("preflight_id", req.PreflightID).Msg("Failed to get preflight targets")
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to get preflight targets", nil)
		return
	}

	// Build lookup of preflight targets by node ID.
	pfTargetByNode := make(map[string]*deploy.Target)
	for i := range pfTargets {
		pfTargetByNode[pfTargets[i].NodeID] = &pfTargets[i]
	}

	// Deduplicate requested nodes while preserving request order.
	seen := make(map[string]bool, len(req.TargetNodeIDs))
	var orderedNodeIDs []string
	for _, nid := range req.TargetNodeIDs {
		nid = strings.TrimSpace(nid)
		if nid != "" && !seen[nid] {
			seen[nid] = true
			orderedNodeIDs = append(orderedNodeIDs, nid)
		}
	}

	// Filter: only accept targets that passed preflight (Ready state).
	// Order is preserved from the request so license truncation is deterministic.
	var acceptedPfTargets []*deploy.Target
	var skipped []createJobSkip
	for _, nodeID := range orderedNodeIDs {
		pfTgt, ok := pfTargetByNode[nodeID]
		if !ok {
			skipped = append(skipped, createJobSkip{NodeID: nodeID, Reason: "not_in_preflight"})
			continue
		}
		if pfTgt.Status != deploy.TargetReady {
			skipped = append(skipped, createJobSkip{NodeID: nodeID, Reason: fmt.Sprintf("preflight_status_%s", pfTgt.Status)})
			continue
		}
		acceptedPfTargets = append(acceptedPfTargets, pfTgt)
	}

	if len(acceptedPfTargets) == 0 {
		writeErrorResponse(w, http.StatusConflict, "no_eligible_targets",
			"No targets are eligible for deployment", nil)
		return
	}

	// Create deploy job.
	now := time.Now().UTC()
	jobID := generateID("dep")
	maxParallel := agentexec.NormalizeDeployMaxParallel(req.MaxParallel, 2)

	retryMax := 3
	if req.RetryPolicy != nil && req.RetryPolicy.MaxAttempts > 0 {
		retryMax = req.RetryPolicy.MaxAttempts
	}

	job := &deploy.Job{
		ID:            jobID,
		ClusterID:     clusterID,
		ClusterName:   pfJob.ClusterName,
		SourceAgentID: req.SourceAgentID,
		SourceNodeID:  pfJob.SourceNodeID,
		OrgID:         orgID,
		Status:        deploy.JobQueued,
		MaxParallel:   maxParallel,
		RetryMax:      retryMax,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	if err := h.store.CreateJob(ctx, job); err != nil {
		log.Error().Err(err).Str("job_id", jobID).Msg("Failed to create deploy job")
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to create deploy job", nil)
		return
	}

	// Resolve Pulse URL for install commands.
	pulseURL := h.resolvePublicURL(r)
	if pulseURL == "" {
		_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobFailed)
		writeErrorResponse(w, http.StatusInternalServerError, "no_pulse_url",
			"Cannot determine Pulse URL for agent installation", nil)
		return
	}

	// Create targets and mint bootstrap tokens.
	var installTargets []agentexec.DeployInstallTarget
	var acceptedNodeIDs []string
	for _, pfTgt := range acceptedPfTargets {
		targetID := generateID("tgt")
		arch := h.getTargetArchFromPreflight(ctx, req.PreflightID, pfTgt.NodeID)

		target := &deploy.Target{
			ID:        targetID,
			JobID:     jobID,
			NodeID:    pfTgt.NodeID,
			NodeName:  pfTgt.NodeName,
			NodeIP:    pfTgt.NodeIP,
			Arch:      arch,
			Status:    deploy.TargetPending,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := h.store.CreateTarget(ctx, target); err != nil {
			log.Error().Err(err).Str("target_id", targetID).Msg("Failed to create deploy target")
			continue
		}

		// Mint bootstrap token for this target.
		rawToken, _, err := h.MintBootstrapTokenForTarget(deploy.BootstrapTokenRequest{
			ClusterID:     clusterID,
			NodeID:        pfTgt.NodeID,
			ExpectedNode:  pfTgt.NodeName,
			JobID:         jobID,
			TargetID:      targetID,
			SourceAgentID: req.SourceAgentID,
			OrgID:         orgID,
			TTL:           30 * time.Minute,
		}, apiTokenOwnerUserIDForRequest(h.config, r))
		if err != nil {
			log.Error().Err(err).Str("target_id", targetID).Msg("Failed to mint bootstrap token")
			_ = h.store.UpdateTargetStatus(ctx, targetID, deploy.TargetFailedPermanent, "failed to mint bootstrap token")
			continue
		}

		installTargets = append(installTargets, agentexec.DeployInstallTarget{
			TargetID:       targetID,
			NodeName:       pfTgt.NodeName,
			NodeIP:         pfTgt.NodeIP,
			Arch:           arch,
			BootstrapToken: rawToken,
		})
		acceptedNodeIDs = append(acceptedNodeIDs, pfTgt.NodeID)
	}

	if len(installTargets) == 0 {
		_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobFailed)
		writeErrorResponse(w, http.StatusInternalServerError, "target_setup_failed",
			"Failed to set up any deployment targets", nil)
		return
	}

	// Transition to running.
	_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobRunning)

	// Append job-created event.
	_ = h.store.AppendEvent(ctx, &deploy.Event{
		ID:        generateID("evt"),
		JobID:     jobID,
		Type:      deploy.EventJobCreated,
		Message:   fmt.Sprintf("Deploy started for %d targets", len(installTargets)),
		CreatedAt: now,
	})

	requestID := generateID("req")
	payload := agentexec.DeployInstallPayload{
		RequestID:   requestID,
		JobID:       jobID,
		Targets:     installTargets,
		PulseURL:    pulseURL,
		MaxParallel: maxParallel,
		Timeout:     300,
	}

	// Subscribe to progress before sending command.
	progressCh := h.execServer.SubscribeDeployProgressForOrganization(orgID, req.SourceAgentID, jobID, 64)

	// Send install command to agent.
	if err := h.execServer.SendDeployInstall(agentCommandContext(ctx), req.SourceAgentID, payload); err != nil {
		h.execServer.UnsubscribeDeployProgressForOrganization(orgID, req.SourceAgentID, jobID)
		_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobFailed)
		// Mark pending targets as failed so they're eligible for retry.
		for _, it := range installTargets {
			_ = h.store.UpdateTargetStatus(ctx, it.TargetID, deploy.TargetFailedRetryable, "dispatch failed")
		}
		log.Error().Err(err).Str("job_id", jobID).Msg("Failed to send install command")
		writeErrorResponse(w, http.StatusInternalServerError, "send_failed",
			"Failed to send install command to agent", nil)
		return
	}

	// Start background goroutine to process progress events.
	go h.processInstallProgress(orgID, jobID, req.SourceAgentID, job.RetryMax, progressCh)

	resp := createJobResponse{
		JobID:           jobID,
		AcceptedTargets: acceptedNodeIDs,
		SkippedTargets:  skipped,
		EventsURL:       fmt.Sprintf("/api/agent-deploy/jobs/%s/events", jobID),
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(resp)
}

// HandleGetJob returns the current status of a deploy job.
// GET /api/agent-deploy/jobs/{jobId}
func (h *DeployHandlers) HandleGetJob(w http.ResponseWriter, r *http.Request) {
	h.handleDeployJobStatus(w, r, "/api/agent-deploy/jobs/", "Job", "deploy")
}

// HandleJobEvents streams SSE events for a deploy job.
// GET /api/agent-deploy/jobs/{jobId}/events
func (h *DeployHandlers) HandleJobEvents(w http.ResponseWriter, r *http.Request) {
	h.handleDeployJobEvents(w, r, "/api/agent-deploy/jobs/", "Job", "deploy")
}

// HandleCancelJob cancels a running deploy job.
// POST /api/agent-deploy/jobs/{jobId}/cancel
func (h *DeployHandlers) HandleCancelJob(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Extract job ID: /api/agent-deploy/jobs/{id}/cancel
	path := strings.TrimPrefix(r.URL.Path, "/api/agent-deploy/jobs/")
	jobID := strings.TrimSuffix(path, "/cancel")
	if jobID == "" || jobID == path {
		writeErrorResponse(w, http.StatusBadRequest, "missing_id", "Job ID is required", nil)
		return
	}

	ctx := r.Context()
	job, err := h.store.GetJob(ctx, jobID)
	if err != nil {
		log.Error().Err(err).Str("id", jobID).Msg("Failed to get deploy job for cancel")
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to get job", nil)
		return
	}
	if job == nil {
		writeErrorResponse(w, http.StatusNotFound, "not_found", "Job not found", nil)
		return
	}

	orgID := resolveTenantOrgID(r)
	if job.OrgID != orgID {
		writeErrorResponse(w, http.StatusNotFound, "not_found", "Job not found", nil)
		return
	}

	if job.Status != deploy.JobRunning {
		writeErrorResponse(w, http.StatusConflict, "not_running",
			fmt.Sprintf("Job is in state %q, only running jobs can be canceled", job.Status), nil)
		return
	}

	// Transition to canceling. A job that finished since the check above stays
	// finished: nothing would ever end its cancellation.
	canceling, err := h.store.StartCanceling(ctx, jobID)
	if err != nil {
		log.Error().Err(err).Str("job_id", jobID).Msg("Failed to mark deploy job as canceling")
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to cancel job", nil)
		return
	}
	if !canceling {
		writeErrorResponse(w, http.StatusConflict, "not_running", "Job has already finished", nil)
		return
	}

	// Send cancel to source agent.
	cancelPayload := agentexec.DeployCancelPayload{
		RequestID: generateID("req"),
		JobID:     jobID,
	}
	if err := h.execServer.SendDeployCancel(agentCommandContext(ctx), job.SourceAgentID, cancelPayload); err != nil {
		log.Error().Err(err).Str("job_id", jobID).Msg("Failed to send cancel command")
		// Don't fail the request — the agent may have already disconnected.
		// processInstallProgress will handle the channel close.
	}

	// Append cancel event.
	_ = h.store.AppendEvent(ctx, &deploy.Event{
		ID:        generateID("evt"),
		JobID:     jobID,
		Type:      deploy.EventJobStatusChanged,
		Message:   "Cancel requested",
		CreatedAt: time.Now().UTC(),
	})

	// Return current state.
	job.Status = deploy.JobCanceling
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(job)
}

type retryJobRequest struct {
	TargetIDs []string `json:"targetIds,omitempty"`
}

// HandleRetryJob retries failed targets in a terminal deploy job.
// POST /api/agent-deploy/jobs/{jobId}/retry
func (h *DeployHandlers) HandleRetryJob(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Extract job ID: /api/agent-deploy/jobs/{id}/retry
	path := strings.TrimPrefix(r.URL.Path, "/api/agent-deploy/jobs/")
	jobID := strings.TrimSuffix(path, "/retry")
	if jobID == "" || jobID == path {
		writeErrorResponse(w, http.StatusBadRequest, "missing_id", "Job ID is required", nil)
		return
	}

	var req retryJobRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			// EOF means empty body (e.g. chunked with no data) — treat as "retry all".
			if !errors.Is(err, io.EOF) {
				writeErrorResponse(w, http.StatusBadRequest, "invalid_body", "Invalid request body", nil)
				return
			}
		}
	}

	// One retry or new job at a time: the progress of a job has a single
	// reader, so two retries of one job would take it from each other.
	h.jobAdmissionMu.Lock()
	defer h.jobAdmissionMu.Unlock()

	ctx := r.Context()
	job, err := h.store.GetJob(ctx, jobID)
	if err != nil {
		log.Error().Err(err).Str("id", jobID).Msg("Failed to get deploy job for retry")
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to get job", nil)
		return
	}
	if job == nil {
		writeErrorResponse(w, http.StatusNotFound, "not_found", "Job not found", nil)
		return
	}

	orgID := resolveTenantOrgID(r)
	if job.OrgID != orgID {
		writeErrorResponse(w, http.StatusNotFound, "not_found", "Job not found", nil)
		return
	}

	if !isDeployJobTerminal(job.Status) {
		writeErrorResponse(w, http.StatusConflict, "not_terminal",
			fmt.Sprintf("Job is in state %q, only terminal jobs can be retried", job.Status), nil)
		return
	}

	// Verify source agent is connected.
	if !h.execServer.IsAgentConnectedForOrganization(orgID, job.SourceAgentID) {
		writeErrorResponse(w, http.StatusConflict, "source_agent_offline", "Source agent is not connected", nil)
		return
	}

	if h.refuseDuringActiveInstall(w, r, orgID, job.ClusterID) {
		return
	}

	// Load targets.
	targets, err := h.store.GetTargetsForJob(ctx, jobID)
	if err != nil {
		log.Error().Err(err).Str("id", jobID).Msg("Failed to get job targets for retry")
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to get targets", nil)
		return
	}

	// Filter to retryable failed targets.
	requestedIDs := make(map[string]bool, len(req.TargetIDs))
	for _, id := range req.TargetIDs {
		requestedIDs[strings.TrimSpace(id)] = true
	}

	var retryTargets []deploy.Target
	for _, t := range targets {
		if t.Status != deploy.TargetFailedRetryable && t.Status != deploy.TargetFailedPermanent {
			continue
		}
		if t.Attempts >= job.RetryMax {
			continue
		}
		if len(requestedIDs) > 0 && !requestedIDs[t.ID] {
			continue
		}
		retryTargets = append(retryTargets, t)
	}

	if len(retryTargets) == 0 {
		writeErrorResponse(w, http.StatusConflict, "nothing_to_retry",
			"No eligible targets to retry (all succeeded or exceeded max attempts)", nil)
		return
	}

	// Reset targets to pending.
	retryIDs := make([]string, len(retryTargets))
	for i, t := range retryTargets {
		retryIDs[i] = t.ID
	}
	resetCount, err := h.store.ResetTargetsForRetry(ctx, retryIDs)
	if err != nil {
		log.Error().Err(err).Str("job_id", jobID).Msg("Failed to reset targets for retry")
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to reset targets", nil)
		return
	}
	if resetCount == 0 {
		writeErrorResponse(w, http.StatusConflict, "nothing_to_retry",
			"No targets were in a retryable state", nil)
		return
	}

	// Transition job back to running.
	_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobRunning)

	// Resolve Pulse URL.
	pulseURL := h.resolvePublicURL(r)
	if pulseURL == "" {
		_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobFailed)
		// Mark reset targets back to failed_retryable so they remain retryable.
		for _, id := range retryIDs {
			_ = h.store.UpdateTargetStatus(ctx, id, deploy.TargetFailedRetryable, "dispatch failed: no Pulse URL")
		}
		writeErrorResponse(w, http.StatusInternalServerError, "no_pulse_url",
			"Cannot determine Pulse URL for agent installation", nil)
		return
	}

	// Mint fresh bootstrap tokens and build install targets.
	var installTargets []agentexec.DeployInstallTarget
	for _, t := range retryTargets {
		rawToken, _, err := h.MintBootstrapTokenForTarget(deploy.BootstrapTokenRequest{
			ClusterID:     job.ClusterID,
			NodeID:        t.NodeID,
			ExpectedNode:  t.NodeName,
			JobID:         jobID,
			TargetID:      t.ID,
			SourceAgentID: job.SourceAgentID,
			OrgID:         orgID,
			TTL:           30 * time.Minute,
		}, apiTokenOwnerUserIDForRequest(h.config, r))
		if err != nil {
			log.Error().Err(err).Str("target_id", t.ID).Msg("Failed to mint retry bootstrap token")
			_ = h.store.UpdateTargetStatus(ctx, t.ID, deploy.TargetFailedPermanent, "failed to mint bootstrap token for retry")
			continue
		}

		arch := t.Arch
		if arch == "" {
			arch = "amd64"
		}
		installTargets = append(installTargets, agentexec.DeployInstallTarget{
			TargetID:       t.ID,
			NodeName:       t.NodeName,
			NodeIP:         t.NodeIP,
			Arch:           arch,
			BootstrapToken: rawToken,
		})
	}

	if len(installTargets) == 0 {
		_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobFailed)
		writeErrorResponse(w, http.StatusInternalServerError, "retry_setup_failed",
			"Failed to set up any retry targets", nil)
		return
	}

	// Append retry event.
	_ = h.store.AppendEvent(ctx, &deploy.Event{
		ID:        generateID("evt"),
		JobID:     jobID,
		Type:      deploy.EventJobStatusChanged,
		Message:   fmt.Sprintf("Retry started for %d targets", len(installTargets)),
		CreatedAt: time.Now().UTC(),
	})

	requestID := generateID("req")
	payload := agentexec.DeployInstallPayload{
		RequestID:   requestID,
		JobID:       jobID,
		Targets:     installTargets,
		PulseURL:    pulseURL,
		MaxParallel: job.MaxParallel,
		Timeout:     300,
	}

	// Subscribe and send.
	progressCh := h.execServer.SubscribeDeployProgressForOrganization(orgID, job.SourceAgentID, jobID, 64)
	if err := h.execServer.SendDeployInstall(agentCommandContext(ctx), job.SourceAgentID, payload); err != nil {
		h.execServer.UnsubscribeDeployProgressForOrganization(orgID, job.SourceAgentID, jobID)
		_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobFailed)
		// Mark retried targets back to failed so they can be retried again.
		for _, it := range installTargets {
			_ = h.store.UpdateTargetStatus(ctx, it.TargetID, deploy.TargetFailedRetryable, "dispatch failed")
		}
		log.Error().Err(err).Str("job_id", jobID).Msg("Failed to send retry install command")
		writeErrorResponse(w, http.StatusInternalServerError, "send_failed",
			"Failed to send retry command to agent", nil)
		return
	}

	go h.processInstallProgress(orgID, jobID, job.SourceAgentID, job.RetryMax, progressCh)

	resp := map[string]any{
		"jobId":        jobID,
		"retryTargets": len(installTargets),
		"status":       "running",
		"eventsUrl":    fmt.Sprintf("/api/agent-deploy/jobs/%s/events", jobID),
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(resp)
}

// processInstallProgress reads install progress events from the agent and
// persists them as deploy events, also broadcasting to SSE clients.
func (h *DeployHandlers) processInstallProgress(organizationID, jobID, agentID string, retryMax int, ch <-chan agentexec.DeployProgressPayload) {
	defer h.execServer.UnsubscribeDeployProgressForOrganization(organizationID, agentID, jobID)

	ctx := context.Background()

	for progress := range ch {
		// Persist as event.
		evt := &deploy.Event{
			ID:        generateID("evt"),
			JobID:     jobID,
			TargetID:  progress.TargetID,
			Type:      deploy.EventInstallOutput,
			Message:   progress.Message,
			Data:      progress.Data,
			CreatedAt: time.Now().UTC(),
		}
		if err := h.store.AppendEvent(ctx, evt); err != nil {
			log.Error().Err(err).Str("job_id", jobID).Msg("Failed to persist install event")
		}

		// Update target status based on install phase.
		if progress.TargetID != "" {
			h.updateTargetFromInstallProgress(ctx, progress, retryMax)
		}

		// Broadcast to SSE clients.
		h.broadcastSSE(jobID, evt)

		if progress.Final {
			// Derive final job status from target statuses.
			// Use install-specific derivation that treats failed_retryable as terminal.
			targets, err := h.store.GetTargetsForJob(ctx, jobID)
			if err != nil {
				log.Error().Err(err).Str("job_id", jobID).Msg("Failed to get targets for job status derivation")
				_ = h.store.UpdateJobStatus(ctx, jobID, deploy.JobFailed)
			} else {
				finalStatus := deriveInstallJobStatus(targets)
				_ = h.store.UpdateJobStatus(ctx, jobID, finalStatus)

				// Broadcast final status.
				finalEvt := &deploy.Event{
					ID:        generateID("evt"),
					JobID:     jobID,
					Type:      deploy.EventJobStatusChanged,
					Message:   fmt.Sprintf("Deploy completed: %s", finalStatus),
					CreatedAt: time.Now().UTC(),
				}
				_ = h.store.AppendEvent(ctx, finalEvt)
				h.broadcastSSE(jobID, finalEvt)
			}

			// Close SSE channels.
			h.closeSSESub(jobID)
			return
		}
	}

	// Channel closed without final — agent disconnected.
	finalEvt, err := h.store.FailInterruptedJob(ctx, jobID, "Source agent disconnected during install")
	if err != nil {
		log.Error().Err(err).Str("job_id", jobID).Msg("Failed to close deploy job after its source agent disconnected")
	} else {
		h.broadcastSSE(jobID, finalEvt)
	}
	h.closeSSESub(jobID)
}

// updateTargetFromInstallProgress maps install progress phases to target status transitions.
func (h *DeployHandlers) updateTargetFromInstallProgress(ctx context.Context, p agentexec.DeployProgressPayload, retryMax int) {
	var newStatus deploy.TargetStatus
	var errMsg string

	switch {
	case p.Phase == agentexec.DeployPhaseInstallTransfer && p.Status == agentexec.DeployStepStarted:
		newStatus = deploy.TargetInstalling
	case p.Phase == agentexec.DeployPhaseInstallExecute && p.Status == agentexec.DeployStepFailed:
		// Check attempt count to decide retryable vs permanent.
		target, err := h.store.GetTarget(ctx, p.TargetID)
		if err != nil || target == nil {
			newStatus = deploy.TargetFailedRetryable
		} else if target.Attempts+1 >= retryMax {
			newStatus = deploy.TargetFailedPermanent
		} else {
			newStatus = deploy.TargetFailedRetryable
		}
		errMsg = p.Message
		// Increment attempts.
		_ = h.store.IncrementTargetAttempts(ctx, p.TargetID)
	case p.Phase == agentexec.DeployPhaseInstallEnrollWait && p.Status == agentexec.DeployStepStarted:
		newStatus = deploy.TargetEnrolling
	case p.Phase == agentexec.DeployPhaseInstallEnrollWait && p.Status == agentexec.DeployStepFailed:
		newStatus = deploy.TargetFailedRetryable
		errMsg = p.Message
		_ = h.store.IncrementTargetAttempts(ctx, p.TargetID)
	case p.Phase == agentexec.DeployPhaseInstallComplete && p.Status == agentexec.DeployStepFailed:
		newStatus = deploy.TargetFailedRetryable
		errMsg = p.Message
		_ = h.store.IncrementTargetAttempts(ctx, p.TargetID)
	case p.Phase == agentexec.DeployPhaseInstallComplete && p.Status == agentexec.DeployStepOK:
		// Don't change status here — target remains in 'enrolling' until
		// the enrollment endpoint transitions it to 'succeeded'. The source
		// agent fires this event immediately without waiting for enrollment.
		return
	case p.Phase == agentexec.DeployPhaseCanceled:
		newStatus = deploy.TargetCanceled
	default:
		return // intermediate step, no status change
	}

	if err := h.store.UpdateTargetStatus(ctx, p.TargetID, newStatus, errMsg); err != nil {
		log.Error().Err(err).
			Str("target_id", p.TargetID).
			Str("new_status", string(newStatus)).
			Msg("Failed to update target status from install progress")
	}
}

// getTargetArchFromPreflight extracts the architecture from preflight events for a given node.
func (h *DeployHandlers) getTargetArchFromPreflight(ctx context.Context, preflightJobID string, nodeID string) string {
	events, err := h.store.GetEventsForJob(ctx, preflightJobID)
	if err != nil {
		return "amd64"
	}

	// Get preflight targets to map target IDs to node IDs.
	pfTargets, err := h.store.GetTargetsForJob(ctx, preflightJobID)
	if err != nil {
		return "amd64"
	}

	targetIDForNode := ""
	for _, t := range pfTargets {
		if t.NodeID == nodeID {
			targetIDForNode = t.ID
			// Also check if arch was stored on the target directly.
			if t.Arch != "" {
				return t.Arch
			}
			break
		}
	}

	if targetIDForNode == "" {
		return "amd64"
	}

	// Look through events for preflight_complete with arch data.
	for _, evt := range events {
		if evt.TargetID != targetIDForNode {
			continue
		}
		if evt.Type != deploy.EventPreflightResult || evt.Data == "" {
			continue
		}
		var result agentexec.PreflightResultData
		if err := json.Unmarshal([]byte(evt.Data), &result); err == nil && result.Arch != "" {
			return result.Arch
		}
	}

	return "amd64"
}

// --- Helpers ---

// extractClusterID extracts a cluster ID from a path like /api/clusters/{id}/agent-deploy/...
func extractClusterID(path, prefix, suffix string) string {
	path = strings.TrimPrefix(path, prefix)
	idx := strings.Index(path, suffix)
	if idx < 0 {
		idx = strings.Index(path, "/")
		if idx < 0 {
			return strings.TrimSpace(path)
		}
	}
	return strings.TrimSpace(path[:idx])
}

// extractPathSuffix extracts the part after a prefix, e.g. /api/foo/bar -> bar
func extractPathSuffix(path, prefix string) string {
	s := strings.TrimPrefix(path, prefix)
	// Remove trailing slashes and nested paths.
	if idx := strings.Index(s, "/"); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

// deployTargetIP returns the literal IP the source agent should SSH to for a
// cluster member, or "" when Pulse knows of none. The agent only accepts
// literal IPs (validateNodeIP guards the SSH command against injection), but
// Pulse often discovers members by name, so the API URL can carry a hostname
// such as "pve-b" that would fail preflight. Mirror the monitor's endpoint
// precedence: a literal IP in the API URL first, then the cluster endpoint's
// effective IP (the operator override, else the address Proxmox reports).
func (h *DeployHandlers) deployTargetIP(node *unifiedresources.NodeView) string {
	if node == nil {
		return ""
	}
	if host := nodeIP(node.HostURL()); net.ParseIP(host) != nil {
		return host
	}
	if endpoint, ok := h.clusterEndpointForNode(node); ok {
		if ip := strings.TrimSpace(endpoint.EffectiveIP()); net.ParseIP(ip) != nil {
			return ip
		}
	}
	return ""
}

// clusterEndpointForNode finds the configured cluster endpoint for a member,
// matching the PVE connection by exact instance name and the endpoint by
// Proxmox node name. There is deliberately no cluster-name fallback: two
// sites can share a cluster name, and a wrong match would send a source agent
// privileged SSH work against another site's address.
func (h *DeployHandlers) clusterEndpointForNode(node *unifiedresources.NodeView) (config.ClusterEndpoint, bool) {
	if h == nil || h.config == nil || node == nil {
		return config.ClusterEndpoint{}, false
	}
	memberName := strings.TrimSpace(node.NodeName())
	if memberName == "" {
		memberName = strings.TrimSpace(node.Name())
	}
	instance := node.Instance()
	if memberName == "" || instance == "" {
		return config.ClusterEndpoint{}, false
	}
	config.Mu.RLock()
	defer config.Mu.RUnlock()
	for _, inst := range h.config.PVEInstances {
		if !inst.IsCluster || inst.Name != instance {
			continue
		}
		for _, endpoint := range inst.ClusterEndpoints {
			if strings.EqualFold(strings.TrimSpace(endpoint.NodeName), memberName) {
				return endpoint, true
			}
		}
	}
	return config.ClusterEndpoint{}, false
}

// writeAmbiguousClusterError refuses a deploy request whose cluster name is
// reported by more than one Proxmox connection. The deploy routes are keyed
// on the cluster name, so serving such a request would merge two sites'
// members and could send a source agent to the other site's addresses.
func writeAmbiguousClusterError(w http.ResponseWriter, clusterID string) {
	writeErrorResponse(w, http.StatusConflict, "ambiguous_cluster",
		fmt.Sprintf("More than one Proxmox connection reports a cluster named %q, so Pulse cannot tell which nodes to install on. Use the installer for these nodes instead.", clusterID),
		nil)
}

// deployActiveWindow bounds how long an unfinished install job blocks the next
// one on the same cluster. A job whose source agent vanished mid-run can stay
// "running" in the store and must not lock the cluster out indefinitely.
const deployActiveWindow = 30 * time.Minute

// activeDeployJobForCluster returns the ID of a recent install job on the
// cluster that has not finished, so overlapping installs (a reopened dialog,
// a second tab) are refused instead of racing over the same targets.
// Callers must hold jobAdmissionMu so the check and the new job's insert are
// atomic with respect to a concurrent request for the same cluster.
func (h *DeployHandlers) activeDeployJobForCluster(ctx context.Context, orgID, clusterID string) (string, error) {
	jobs, err := h.store.UnfinishedJobsForCluster(ctx, orgID, clusterID)
	if err != nil {
		return "", err
	}
	cutoff := time.Now().Add(-deployActiveWindow)
	for _, job := range jobs {
		// Preflights share the jobs table; only install jobs conflict. A retry
		// runs under the old job, so count from when the job last started.
		if strings.HasPrefix(job.ID, "dep_") && !job.UpdatedAt.Before(cutoff) {
			return job.ID, nil
		}
	}
	return "", nil
}

// refuseDuringActiveInstall answers the request and returns true when the
// cluster already has an install running. Callers must hold jobAdmissionMu.
func (h *DeployHandlers) refuseDuringActiveInstall(w http.ResponseWriter, r *http.Request, orgID, clusterID string) bool {
	activeJobID, err := h.activeDeployJobForCluster(r.Context(), orgID, clusterID)
	if err != nil {
		log.Error().Err(err).Str("cluster_id", clusterID).Msg("Failed to check for an active deploy job")
		writeErrorResponse(w, http.StatusInternalServerError, "store_error", "Failed to check for an active deploy job", nil)
		return true
	}
	if activeJobID != "" {
		writeErrorResponse(w, http.StatusConflict, "deploy_in_progress",
			"An agent install is already running on this cluster. Wait for it to finish, then try again.",
			map[string]string{"jobId": activeJobID})
		return true
	}
	return false
}

// nodeIP extracts the hostname/IP from a node host URL (e.g. "https://198.51.100.2:8006" -> "198.51.100.2").
func nodeIP(hostURL string) string {
	raw := strings.TrimSpace(hostURL)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return ""
	}
	host := parsed.Hostname() // strips port
	return host
}

func nodeName(node *unifiedresources.NodeView) string {
	if node == nil {
		return ""
	}
	if name := strings.TrimSpace(node.NodeName()); name != "" {
		return name
	}
	return strings.TrimSpace(node.Name())
}

// generateID creates a prefixed unique ID.
func generateID(prefix string) string {
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

// isDeployJobTerminal returns true if the job status is terminal.
func isDeployJobTerminal(s deploy.JobStatus) bool {
	switch s {
	case deploy.JobSucceeded, deploy.JobPartialSuccess, deploy.JobFailed, deploy.JobCanceled:
		return true
	}
	return false
}

// deriveInstallJobStatus computes the final install job status from target statuses.
// Unlike DeriveStatus, this treats TargetFailedRetryable as terminal (the agent
// has finished its work and signaled Final=true, so all targets are settled).
// TargetEnrolling is treated as succeeded because the source agent fires
// install_complete/ok immediately without waiting for async enrollment.
func deriveInstallJobStatus(targets []deploy.Target) deploy.JobStatus {
	if len(targets) == 0 {
		return deploy.JobSucceeded
	}

	var succeeded, failed int
	for _, t := range targets {
		switch t.Status {
		case deploy.TargetSucceeded, deploy.TargetVerifying, deploy.TargetEnrolling:
			// enrolling = install completed, enrollment is async and expected to succeed
			succeeded++
		case deploy.TargetFailedPermanent, deploy.TargetFailedRetryable,
			deploy.TargetSkippedAgent, deploy.TargetCanceled:
			failed++
		// pending/installing — shouldn't happen at Final but treat as incomplete
		default:
			failed++
		}
	}

	total := len(targets)
	if succeeded == total {
		return deploy.JobSucceeded
	}
	if succeeded > 0 {
		return deploy.JobPartialSuccess
	}
	return deploy.JobFailed
}

// derivePreflightJobStatus computes the final job status from target statuses.
// Unlike DeriveStatus, this treats TargetReady as "passed" (preflight success)
// and TargetSkippedAgent as neutral success (not a failure).
func derivePreflightJobStatus(ctx context.Context, store *deploy.Store, jobID string) deploy.JobStatus {
	targets, err := store.GetTargetsForJob(ctx, jobID)
	if err != nil {
		log.Error().Err(err).Str("job_id", jobID).Msg("Failed to get targets for job status derivation")
		return deploy.JobFailed
	}
	if len(targets) == 0 {
		return deploy.JobSucceeded
	}

	var succeeded, failed int
	for _, t := range targets {
		switch t.Status {
		case deploy.TargetReady, deploy.TargetSucceeded, deploy.TargetSkippedAgent:
			succeeded++
		case deploy.TargetFailedPermanent, deploy.TargetFailedRetryable:
			failed++
		}
	}

	total := len(targets)
	if succeeded == total {
		return deploy.JobSucceeded
	}
	if failed == total {
		return deploy.JobFailed
	}
	if succeeded > 0 {
		return deploy.JobPartialSuccess
	}
	return deploy.JobFailed
}
