package configapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/apicontext"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/websocket"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pmg"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rcourtman/pulse-go-rewrite/pkg/tlsutil"
	"github.com/rs/zerolog/log"
)

// errNodeIDNotFound signals that resolveNodeID parsed a well-formed semantic
// ID ("pve:delly") but no matching instance is in the current config. Callers
// distinguish this from malformed IDs so they can emit 404 vs 400.
var errNodeIDNotFound = errors.New("node id not found")

// refuseTenantOutboundDestination answers 403 when the request acts for a
// tenant organization's administrator and destination is an address that
// administrator may not point this server at (see
// securityutil.TenantOutboundPolicy). Instance administrators pass.
func refuseTenantOutboundDestination(w http.ResponseWriter, r *http.Request, destination string) bool {
	if err := securityutil.CheckTenantOutboundDestination(r.Context(), destination); err != nil {
		http.Error(w, securityutil.TenantOutboundRefusalMessage(r.Context(), err), http.StatusForbidden)
		return true
	}
	return false
}

// resolveNodeID accepts either the legacy array-index form ("pve-0") or the
// semantic form the unified connections aggregator emits ("pve:delly") and
// returns (nodeType, slice-index) suitable for indexing into cfg's per-type
// instance slices.
//
// Semantic-form lookup is by Name. Duplicate names are prevented at write
// time; if one somehow sneaks in, the first match wins.
func resolveNodeID(cfg *config.Config, raw string) (string, int, error) {
	if raw == "" {
		return "", 0, fmt.Errorf("empty node id")
	}

	if colonIdx := strings.Index(raw, ":"); colonIdx > 0 {
		nodeType := raw[:colonIdx]
		name := raw[colonIdx+1:]
		if name == "" {
			return "", 0, fmt.Errorf("empty name in node id %q", raw)
		}
		idx, found := findInstanceIndexByName(cfg, nodeType, name)
		if !found {
			return nodeType, 0, errNodeIDNotFound
		}
		return nodeType, idx, nil
	}

	parts := strings.Split(raw, "-")
	if len(parts) != 2 {
		return "", 0, fmt.Errorf("invalid node id %q", raw)
	}
	nodeType := parts[0]
	// The whole suffix has to be the index. Reading only its leading digits
	// would let a mistyped ID such as "pve-7x" change or delete pve-7.
	index, err := strconv.ParseUint(parts[1], 10, 31)
	if err != nil {
		return "", 0, fmt.Errorf("invalid index in node id %q: %w", raw, err)
	}
	return nodeType, int(index), nil
}

func findInstanceIndexByName(cfg *config.Config, nodeType, name string) (int, bool) {
	switch nodeType {
	case "pve":
		for i, inst := range cfg.PVEInstances {
			if inst.Name == name {
				return i, true
			}
		}
	case "pbs":
		for i, inst := range cfg.PBSInstances {
			if inst.Name == name {
				return i, true
			}
		}
	case "pmg":
		for i, inst := range cfg.PMGInstances {
			if inst.Name == name {
				return i, true
			}
		}
	}
	return 0, false
}

func (h *ConfigHandlers) handleGetNodes(w http.ResponseWriter, r *http.Request) {
	// Check if mock mode is enabled
	if mock.IsMockEnabled() {
		// Return mock nodes for settings page
		mockNodes := []NodeResponse{}

		// Get ReadState from the monitor to extract node information.
		monitor := h.getMonitor(r.Context())
		readState := monitor.GetUnifiedReadState()

		type mockNode struct {
			Name     string
			Instance string
			Status   string
		}
		type mockPBS struct {
			Name string
			Host string
		}
		type mockPMG struct {
			Name string
			Host string
		}

		var clusterNodes []mockNode
		var standaloneNodes []mockNode
		var pbsEntries []mockPBS
		var pmgEntries []mockPMG

		if readState != nil {
			for _, nv := range readState.Nodes() {
				mn := mockNode{
					Name:     nv.Name(),
					Instance: nv.Instance(),
					Status:   string(nv.Status()),
				}
				if mn.Instance == "mock-cluster" {
					clusterNodes = append(clusterNodes, mn)
				} else {
					standaloneNodes = append(standaloneNodes, mn)
				}
			}
			for _, pbsView := range readState.PBSInstances() {
				pbsEntries = append(pbsEntries, mockPBS{Name: pbsView.Name(), Host: pbsView.Hostname()})
			}
			for _, pmgView := range readState.PMGInstances() {
				pmgEntries = append(pmgEntries, mockPMG{Name: pmgView.Name(), Host: pmgView.Hostname()})
			}
		}

		// If we have cluster nodes, create ONE config entry for the cluster
		if len(clusterNodes) > 0 {
			// Build cluster endpoints for cluster nodes only
			var clusterEndpoints []config.ClusterEndpoint
			for i, n := range clusterNodes {
				clusterEndpoints = append(clusterEndpoints, config.ClusterEndpoint{
					NodeName: n.Name,
					Host:     fmt.Sprintf("192.168.0.%d:8006", 100+i),
					Online:   n.Status == "online", // Set Online based on node status
				})
			}

			// Create a single cluster entry (representing the cluster config)
			clusterNode := NodeResponse{
				ID:                   generateNodeID("pve", 0),
				Type:                 "pve",
				Name:                 "mock-cluster",        // The cluster name
				Host:                 "198.51.100.100:8006", // Primary entry point
				User:                 "root@pam",
				HasPassword:          true,
				TokenName:            "pulse",
				HasToken:             true,
				Fingerprint:          "",
				VerifySSL:            false,
				MonitorVMs:           true,
				MonitorContainers:    true,
				MonitorStorage:       true,
				MonitorBackups:       true,
				MonitorPhysicalDisks: nil, // nil = enabled by default
				Status:               "connected",
				IsCluster:            true,
				ClusterName:          "mock-cluster",
				ClusterEndpoints:     toClusterEndpointResponses(clusterEndpoints), // All cluster nodes
			}.NormalizeCollections()
			mockNodes = append(mockNodes, clusterNode)
		}

		// Add standalone nodes as individual entries
		for i, node := range standaloneNodes {
			standaloneNode := NodeResponse{
				ID:                   generateNodeID("pve", len(mockNodes)+i),
				Type:                 "pve",
				Name:                 node.Name,                               // Use the actual node name
				Host:                 fmt.Sprintf("192.168.0.%d:8006", 150+i), // Different IP range for standalone
				User:                 "root@pam",
				HasPassword:          true,
				TokenName:            "pulse",
				HasToken:             true,
				Fingerprint:          "",
				VerifySSL:            false,
				MonitorVMs:           true,
				MonitorContainers:    true,
				MonitorStorage:       true,
				MonitorBackups:       true,
				MonitorPhysicalDisks: nil, // nil = enabled by default
				Status:               "connected",
				IsCluster:            false, // Not part of a cluster
				ClusterName:          "",
				ClusterEndpoints:     nil,
			}.NormalizeCollections()
			mockNodes = append(mockNodes, standaloneNode)
		}

		// Add mock PBS instances
		for i, pbs := range pbsEntries {
			verificationExpected := true
			pbsNode := NodeResponse{
				ID:                   generateNodeID("pbs", i),
				Type:                 "pbs",
				Name:                 pbs.Name,
				Host:                 pbs.Host,
				User:                 "pulse@pbs",
				HasPassword:          false,
				TokenName:            "pulse",
				HasToken:             true,
				Fingerprint:          "",
				VerifySSL:            false,
				MonitorBackups:       true,
				MonitorDatastores:    true,
				MonitorSyncJobs:      true,
				MonitorVerifyJobs:    true,
				MonitorPruneJobs:     true,
				MonitorGarbageJobs:   true,
				VerificationExpected: &verificationExpected,
				Status:               "connected", // Always connected in mock mode
			}.NormalizeCollections()
			mockNodes = append(mockNodes, pbsNode)
		}

		// Add mock PMG instances
		for i, pmg := range pmgEntries {
			pmgNode := NodeResponse{
				ID:          generateNodeID("pmg", i),
				Type:        "pmg",
				Name:        pmg.Name,
				Host:        pmg.Host,
				User:        "root@pam",
				HasPassword: true,
				TokenName:   "pulse",
				HasToken:    true,
				Fingerprint: "",
				VerifySSL:   false,
				Status:      "connected", // Always connected in mock mode
			}.NormalizeCollections()
			mockNodes = append(mockNodes, pmgNode)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(mockNodes)
		return
	}

	nodes := h.GetAllNodesForAPI(r.Context())
	if nodes == nil {
		http.Error(w, "Configuration is temporarily unavailable", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(nodes)
}

func (h *ConfigHandlers) handleAddNode(w http.ResponseWriter, r *http.Request) {
	// Prevent node modifications in mock mode
	if mock.IsMockEnabled() {
		http.Error(w, "Cannot modify nodes in mock mode. Please disable mock mode first: /opt/pulse/scripts/toggle-mock.sh off", http.StatusForbidden)
		return
	}

	// Limit request body to 32KB to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)

	var pendingPVE []config.PVEInstance
	var pendingPBS []config.PBSInstance
	var pendingPMG []config.PMGInstance
	var req NodeConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		log.Error().Err(err).Msg("Failed to decode add node request")
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	req.normalizeTokenAliases()
	req.Name = strings.TrimSpace(req.Name)

	log.Info().
		Str("type", req.Type).
		Str("name", req.Name).
		Str("host", req.Host).
		Str("user", req.User).
		Str("tokenName", req.TokenName).
		Bool("hasTokenValue", req.TokenValue != "").
		Msg("Add node request received")

	// Validate required fields
	if req.Name == "" {
		http.Error(w, "Name is required", http.StatusBadRequest)
		return
	}

	if req.Type == "" {
		http.Error(w, "Type is required", http.StatusBadRequest)
		return
	}

	if req.Host == "" {
		http.Error(w, "Host is required", http.StatusBadRequest)
		return
	}

	// Validate host format (IP address or hostname with optional port)
	host, port, err := extractHostAndPort(req.Host)
	if err != nil {
		message := "Invalid host format"
		if errors.Is(err, errInvalidNodeScheme) {
			message = err.Error()
		}
		http.Error(w, message, http.StatusBadRequest)
		return
	}

	// If it looks like an IP address, validate it strictly
	// Check if it starts with a digit (likely an IP)
	if len(host) > 0 && (host[0] >= '0' && host[0] <= '9') {
		// Likely an IP address, validate strictly
		if !validateIPAddress(host) {
			http.Error(w, "Invalid IP address", http.StatusBadRequest)
			return
		}
	} else if strings.Contains(host, ":") && strings.Contains(host, "[") {
		// IPv6 address with brackets
		ipv6 := strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
		if !validateIPAddress(ipv6) {
			http.Error(w, "Invalid IPv6 address", http.StatusBadRequest)
			return
		}
	} else if req.Type == "pbs" {
		// Validate as hostname - no spaces or special characters
		if strings.ContainsAny(host, " /\\<>|\"'`;") {
			http.Error(w, "Invalid hostname", http.StatusBadRequest)
			return
		}
	}

	// Validate port if provided
	if port != "" && !validatePort(port) {
		http.Error(w, "Invalid port number", http.StatusBadRequest)
		return
	}

	if req.Type != "pve" && req.Type != "pbs" && req.Type != "pmg" {
		http.Error(w, "Invalid node type", http.StatusBadRequest)
		return
	}

	// Check for authentication
	hasAuth := (req.User != "" && req.Password != "") || (req.TokenName != "" && req.TokenValue != "")
	if !hasAuth {
		http.Error(w, "Authentication credentials required", http.StatusBadRequest)
		return
	}

	normalizedHost, err := normalizeNodeHost(req.Host, req.Type)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if refuseTenantOutboundDestination(w, r, normalizedHost) {
		return
	}
	outboundPolicy := securityutil.ConnectionOutboundPolicyForContext(r.Context())

	if err := validateNodePollingFields(req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Check for duplicate nodes by HOST URL (not name!)
	// Different physical hosts can share the same hostname (Issue #891).
	// We disambiguate names later, but Host URLs must be unique.
	if nodeHostConfigured(h.getConfig(r.Context()), req.Type, normalizedHost) {
		http.Error(w, nodeHostConfiguredMessage, http.StatusConflict)
		return
	}

	// Everything below that reads the saved connections and writes them back
	// takes a turn, so that two connections added together are both kept. The
	// turn starts only after the new server was contacted, which can be slow.
	release := func() {}
	defer func() { release() }()
	beginEdit := func() bool {
		persistence := h.getPersistence(r.Context())
		if persistence == nil {
			http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
			return false
		}
		releaseEdit, err := h.acquireNodeEdit(r.Context(), persistence.DataDir())
		if err != nil {
			http.Error(w, "Request canceled", http.StatusRequestTimeout)
			return false
		}
		release = releaseEdit
		// The same server can have been added while this request waited.
		if nodeHostConfigured(h.getConfig(r.Context()), req.Type, normalizedHost) {
			http.Error(w, nodeHostConfiguredMessage, http.StatusConflict)
			return false
		}
		return true
	}

	disabled := req.Enabled != nil && !*req.Enabled

	// Add to appropriate list
	if req.Type == "pve" {
		if req.Password != "" && req.TokenName == "" && req.TokenValue == "" {
			req.User = normalizePVEUser(req.User)
		}
		host := normalizedHost

		// Check if node is part of a cluster (skip for test/invalid IPs)
		var isCluster bool
		var clusterName string
		var clusterEndpoints []config.ClusterEndpoint

		// Skip cluster detection for obviously test/invalid IPs
		skipClusterDetection := strings.Contains(req.Host, "192.168.77.") ||
			strings.Contains(req.Host, "192.168.88.") ||
			strings.Contains(req.Host, "test-") ||
			strings.Contains(req.Name, "test-") ||
			strings.Contains(req.Name, "persist-") ||
			strings.Contains(req.Name, "concurrent-")

		if !skipClusterDetection {
			verifySSL := false
			if req.VerifySSL != nil {
				verifySSL = *req.VerifySSL
			}
			clientConfig := config.CreateProxmoxConfigFromFields(host, req.User, req.Password, req.TokenName, req.TokenValue, req.Fingerprint, verifySSL)
			clientConfig.DialContext = config.ConnectionDialContext(outboundPolicy)
			isCluster, clusterName, clusterEndpoints = detectPVECluster(clientConfig, req.Name, nil)
		}
		if !beginEdit() {
			return
		}

		// CLUSTER DEDUPLICATION: If this node is part of a cluster, merge it
		// only when endpoint and TLS evidence identify an existing cluster.
		// Cluster names and private addresses can repeat across organizations.
		if isCluster && clusterName != "" {
			candidateCluster := config.PVEInstance{
				Name:             req.Name,
				Host:             host,
				Fingerprint:      req.Fingerprint,
				IsCluster:        true,
				ClusterName:      clusterName,
				ClusterEndpoints: clusterEndpoints,
			}
			for i := range h.getConfig(r.Context()).PVEInstances {
				existingInstance := &h.getConfig(r.Context()).PVEInstances[i]
				if config.PVEClusterInstancesShareIdentity(*existingInstance, candidateCluster) {
					if isSetupKeyRequest(r) {
						http.Error(w, pveNodeAlreadyMonitoredMessage, http.StatusConflict)
						return
					}
					// An endpoint merge does not apply collection settings. Never
					// report success while the cluster would keep polling guests.
					if req.DisableGuestAgentReads != nil && *req.DisableGuestAgentReads && !existingInstance.DisableGuestAgentReads {
						http.Error(w, "Turn off guest agent readings on the existing Proxmox cluster connection first", http.StatusConflict)
						return
					}
					// Strong identity evidence confirms this is another view
					// of the existing cluster, so merge its endpoints.
					log.Info().
						Str("cluster", clusterName).
						Str("existingInstance", existingInstance.Name).
						Str("newNode", req.Name).
						Msg("New node belongs to already-configured cluster - merging as endpoint instead of creating duplicate")

					// Merge any new endpoints from the detected cluster
					existingEndpointMap := make(map[string]bool)
					for _, ep := range existingInstance.ClusterEndpoints {
						existingEndpointMap[ep.NodeName] = true
					}
					// Members this server reports are not added to a connection that
					// may reach more addresses than the person adding it. Monitoring
					// learns new members from that connection's own server.
					mergeReportedMembers := outboundPolicy == "" || existingInstance.OutboundPolicy != ""
					for _, newEp := range clusterEndpoints {
						if mergeReportedMembers && !existingEndpointMap[newEp.NodeName] {
							existingInstance.ClusterEndpoints = append(existingInstance.ClusterEndpoints, newEp)
							log.Info().
								Str("cluster", clusterName).
								Str("endpoint", newEp.NodeName).
								Msg("Added new endpoint to existing cluster")
						}
					}

					// Save the updated configuration
					if h.getPersistence(r.Context()) != nil {
						h.normalizePVEConfigState(r.Context())
						if err := h.getPersistence(r.Context()).SaveNodesConfig(h.getConfig(r.Context()).PVEInstances, h.getConfig(r.Context()).PBSInstances, h.getConfig(r.Context()).PMGInstances); err != nil {
							log.Warn().Err(err).Msg("Failed to persist cluster endpoint merge")
						}
					}

					// Reload the monitor to pick up the updated endpoints
					if err := h.reloadMonitor(r.Context()); err != nil {
						log.Warn().Err(err).Msg("Failed to reload monitor after cluster merge")
					}

					// Return success - the cluster is now updated with new endpoints
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(map[string]interface{}{
						"success":        true,
						"merged":         true,
						"cluster":        clusterName,
						"existingNode":   existingInstance.Name,
						"message":        fmt.Sprintf("Node merged into existing cluster '%s' (already configured as '%s')", clusterName, existingInstance.Name),
						"totalEndpoints": len(existingInstance.ClusterEndpoints),
					})
					return
				}
			}
		}

		if isCluster {
			log.Info().
				Str("cluster", clusterName).
				Int("endpoints", len(clusterEndpoints)).
				Msg("Detected new Proxmox cluster, auto-discovering all nodes")
		}

		// Use sensible defaults for boolean fields if not provided
		verifySSL := false
		if req.VerifySSL != nil {
			verifySSL = *req.VerifySSL
		}
		monitorVMs := true // Default to true
		if req.MonitorVMs != nil {
			monitorVMs = *req.MonitorVMs
		}
		monitorContainers := true // Default to true
		if req.MonitorContainers != nil {
			monitorContainers = *req.MonitorContainers
		}
		monitorStorage := true // Default to true
		if req.MonitorStorage != nil {
			monitorStorage = *req.MonitorStorage
		}
		monitorBackups := true // Default to true
		if req.MonitorBackups != nil {
			monitorBackups = *req.MonitorBackups
		}
		includeNodes, err := validateAndNormalizePVENodeFilterList("includeNodes", req.IncludeNodes)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		excludeNodes, err := validateAndNormalizePVENodeFilterList("excludeNodes", req.ExcludeNodes)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		// Disambiguate name if duplicate hostnames exist (Issue #891)
		displayName := h.disambiguateNodeName(r.Context(), req.Name, host, "pve")

		pve := config.PVEInstance{
			Name:                         displayName,
			Host:                         host, // Use normalized host
			GuestURL:                     req.GuestURL,
			User:                         req.User,
			Password:                     req.Password,
			TokenName:                    req.TokenName,
			TokenValue:                   req.TokenValue,
			Fingerprint:                  req.Fingerprint,
			OutboundPolicy:               outboundPolicy,
			VerifySSL:                    verifySSL,
			VerifySSLExplicit:            req.VerifySSL != nil,
			MonitorVMs:                   monitorVMs,
			MonitorContainers:            monitorContainers,
			MonitorStorage:               monitorStorage,
			MonitorBackups:               monitorBackups,
			MonitorPhysicalDisks:         req.MonitorPhysicalDisks,
			PhysicalDiskPollingMinutes:   0,
			TemperatureMonitoringEnabled: req.TemperatureMonitoringEnabled,
			IsCluster:                    isCluster,
			ClusterName:                  clusterName,
			ClusterEndpoints:             clusterEndpoints,
			IncludeNodes:                 includeNodes,
			ExcludeNodes:                 excludeNodes,
			Disabled:                     disabled,
		}
		if req.PhysicalDiskPollingMinutes != nil {
			pve.PhysicalDiskPollingMinutes = *req.PhysicalDiskPollingMinutes
		}
		if req.PhysicalDiskAgentOnly != nil {
			pve.PhysicalDiskAgentOnly = *req.PhysicalDiskAgentOnly
		}
		if req.DisableGuestAgentReads != nil {
			pve.DisableGuestAgentReads = *req.DisableGuestAgentReads
		}

		if isSetupKeyRequest(r) && pveInstanceWouldMerge(h.getConfig(r.Context()).PVEInstances, pve) {
			http.Error(w, pveNodeAlreadyMonitoredMessage, http.StatusConflict)
			return
		}
		pendingPVE = append(clonePVEInstancesForStaging(h.getConfig(r.Context()).PVEInstances), pve)
		if normalized, changed := config.ConsolidatePVEInstances(pendingPVE); changed {
			pendingPVE = normalized
		}
		config.EnsurePVEClusterNodeIdentities(pendingPVE)

		if isCluster {
			log.Info().
				Str("cluster", clusterName).
				Int("endpoints", len(clusterEndpoints)).
				Msg("Added Proxmox cluster with auto-discovered endpoints")
		}
	} else if req.Type == "pbs" {
		host := normalizedHost

		// Parse PBS authentication details
		var pbsUser string
		var pbsPassword string
		var pbsTokenName string
		var pbsTokenValue string

		// Determine authentication method
		if req.TokenName != "" && req.TokenValue != "" {
			// Using token authentication - don't store user/password
			pbsTokenName = req.TokenName
			pbsTokenValue = req.TokenValue
			// Token name might contain the full format (user@realm!tokenname)
			// The backend PBS client will parse this
		} else if req.Password != "" {
			// Using password authentication - try to create a token via API
			// This enables turnkey setup for Docker/containerized PBS
			pulseURL := h.resolveConfigAgentInstallBaseURL(r, h.getConfig(r.Context()))
			if pulseURL == "" {
				writeConfigAgentInstallBaseURLUnavailable(w)
				return
			}
			pbsUser = req.User
			if pbsUser != "" && !strings.Contains(pbsUser, "@") {
				pbsUser = pbsUser + "@pbs" // Default to @pbs realm if not specified
			}

			log.Info().
				Str("host", host).
				Str("user", pbsUser).
				Msg("PBS: Attempting turnkey token creation via API")

			// Try to create a token using the provided credentials. The login
			// carries the operator's password, so it must honor the same TLS
			// policy (Verify SSL or pinned fingerprint) as the saved connection.
			pbsClient, err := pbs.NewClient(pbs.ClientConfig{
				Host:        host,
				User:        pbsUser,
				Password:    req.Password,
				VerifySSL:   req.VerifySSL != nil && *req.VerifySSL,
				Fingerprint: req.Fingerprint,
				DialContext: config.ConnectionDialContext(outboundPolicy),
			})

			if err != nil {
				log.Warn().Err(err).Str("host", host).Msg("PBS: Failed to connect for token creation, falling back to password auth")
				// Fallback to password auth
				pbsPassword = req.Password
			} else {
				tokenName := buildPulseMonitorTokenName(pulseURL)

				tokenID, tokenSecret, err := pbsClient.SetupMonitoringAccess(context.Background(), tokenName)
				if err != nil {
					log.Warn().Err(err).Str("host", host).Msg("PBS: Failed to create token via API, falling back to password auth")
					// Fallback to password auth
					pbsPassword = req.Password
				} else {
					// Successfully created token - use it instead of password
					pbsTokenName = tokenID
					pbsTokenValue = tokenSecret
					pbsUser = "" // Clear password auth fields
					pbsPassword = ""
					log.Info().
						Str("host", host).
						Str("tokenID", tokenID).
						Msg("PBS: Successfully created monitoring token via API")
				}
			}
		}

		// Use sensible defaults for boolean fields if not provided
		verifySSL := false
		if req.VerifySSL != nil {
			verifySSL = *req.VerifySSL
		}
		monitorBackups := true // Default to true for PBS
		if req.MonitorBackups != nil {
			monitorBackups = *req.MonitorBackups
		}
		monitorDatastores := true // Default to true for PBS
		if req.MonitorDatastores != nil {
			monitorDatastores = *req.MonitorDatastores
		}
		monitorSyncJobs := true // Default to true for PBS
		if req.MonitorSyncJobs != nil {
			monitorSyncJobs = *req.MonitorSyncJobs
		}
		monitorVerifyJobs := true // Default to true for PBS
		if req.MonitorVerifyJobs != nil {
			monitorVerifyJobs = *req.MonitorVerifyJobs
		}
		monitorPruneJobs := true // Default to true for PBS
		if req.MonitorPruneJobs != nil {
			monitorPruneJobs = *req.MonitorPruneJobs
		}
		monitorGarbageJobs := true // Default to true for PBS
		if req.MonitorGarbageJobs != nil {
			monitorGarbageJobs = *req.MonitorGarbageJobs
		}
		var verificationExpected *bool
		if req.VerificationExpected != nil {
			v := *req.VerificationExpected
			verificationExpected = &v
		}

		// Disambiguate name if duplicate hostnames exist (Issue #891)
		if !beginEdit() {
			return
		}
		pbsDisplayName := h.disambiguateNodeName(r.Context(), req.Name, host, "pbs")

		pbs := config.PBSInstance{
			Name:                         pbsDisplayName,
			Host:                         host,
			GuestURL:                     req.GuestURL,
			User:                         pbsUser,
			Password:                     pbsPassword,
			TokenName:                    pbsTokenName,
			TokenValue:                   pbsTokenValue,
			Fingerprint:                  req.Fingerprint,
			OutboundPolicy:               outboundPolicy,
			VerifySSL:                    verifySSL,
			VerifySSLExplicit:            req.VerifySSL != nil,
			MonitorBackups:               monitorBackups,
			MonitorDatastores:            monitorDatastores,
			MonitorSyncJobs:              monitorSyncJobs,
			MonitorVerifyJobs:            monitorVerifyJobs,
			MonitorPruneJobs:             monitorPruneJobs,
			MonitorGarbageJobs:           monitorGarbageJobs,
			VerificationExpected:         verificationExpected,
			ExcludeDatastores:            req.ExcludeDatastores,
			TemperatureMonitoringEnabled: req.TemperatureMonitoringEnabled,
			Disabled:                     disabled,
		}
		pendingPBS = append(slices.Clone(h.getConfig(r.Context()).PBSInstances), pbs)
	} else if req.Type == "pmg" {
		host := normalizedHost

		var pmgUser string
		var pmgPassword string
		var pmgTokenName string
		var pmgTokenValue string

		if req.TokenName != "" && req.TokenValue != "" {
			pmgTokenName = req.TokenName
			pmgTokenValue = req.TokenValue
		} else if req.Password != "" {
			pmgUser = req.User
			pmgPassword = req.Password
			if pmgUser != "" && !strings.Contains(pmgUser, "@") {
				pmgUser = pmgUser + "@pmg"
			}
		}

		// Use sensible defaults for boolean fields if not provided
		verifySSL := false
		if req.VerifySSL != nil {
			verifySSL = *req.VerifySSL
		}

		// Check if any monitoring flags are explicitly set to true
		anyMonitoringEnabled := (req.MonitorMailStats != nil && *req.MonitorMailStats) ||
			(req.MonitorQueues != nil && *req.MonitorQueues) ||
			(req.MonitorQuarantine != nil && *req.MonitorQuarantine) ||
			(req.MonitorDomainStats != nil && *req.MonitorDomainStats)

		// Default MonitorMailStats to true if no monitoring is explicitly enabled
		monitorMailStats := true // Default to true
		if req.MonitorMailStats != nil {
			monitorMailStats = *req.MonitorMailStats
		} else if anyMonitoringEnabled {
			monitorMailStats = false // Don't default to true if other monitoring is enabled
		}

		monitorQueues := false
		if req.MonitorQueues != nil {
			monitorQueues = *req.MonitorQueues
		}
		monitorQuarantine := false
		if req.MonitorQuarantine != nil {
			monitorQuarantine = *req.MonitorQuarantine
		}
		monitorDomainStats := false
		if req.MonitorDomainStats != nil {
			monitorDomainStats = *req.MonitorDomainStats
		}

		// Disambiguate name if duplicate hostnames exist (Issue #891)
		if !beginEdit() {
			return
		}
		pmgDisplayName := uniqueNodeName(req.Name, host, otherNodeNames(h.getConfig(r.Context()), "pmg", -1))

		pmgInstance := config.PMGInstance{
			Name:                         pmgDisplayName,
			Host:                         host,
			GuestURL:                     req.GuestURL,
			User:                         pmgUser,
			Password:                     pmgPassword,
			TokenName:                    pmgTokenName,
			TokenValue:                   pmgTokenValue,
			Fingerprint:                  req.Fingerprint,
			OutboundPolicy:               outboundPolicy,
			VerifySSL:                    verifySSL,
			MonitoringConfigured:         true,
			MonitorMailStats:             monitorMailStats,
			MonitorQueues:                monitorQueues,
			MonitorQuarantine:            monitorQuarantine,
			MonitorDomainStats:           monitorDomainStats,
			TemperatureMonitoringEnabled: req.TemperatureMonitoringEnabled,
			Disabled:                     disabled,
		}
		pendingPMG = append(append([]config.PMGInstance(nil), h.getConfig(r.Context()).PMGInstances...), pmgInstance)
	}

	// Save first and publish second, so that a connection that could not be
	// saved is not monitored until the next restart and then gone.
	if pendingPVE == nil {
		h.normalizePVEConfigState(r.Context())
	}
	pveToSave := h.getConfig(r.Context()).PVEInstances
	if pendingPVE != nil {
		pveToSave = pendingPVE
	}
	pbsToSave := h.getConfig(r.Context()).PBSInstances
	if pendingPBS != nil {
		pbsToSave = pendingPBS
	}
	pmgToSave := h.getConfig(r.Context()).PMGInstances
	if pendingPMG != nil {
		pmgToSave = pendingPMG
	}
	if err := h.getPersistence(r.Context()).SaveNodesConfig(pveToSave, pbsToSave, pmgToSave); err != nil {
		log.Error().Err(err).Msg("Failed to save nodes configuration")
		http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
		return
	}

	if cfg := h.getConfig(r.Context()); cfg != nil {
		config.Mu.Lock()
		cfg.PVEInstances = pveToSave
		cfg.PBSInstances = pbsToSave
		cfg.PMGInstances = pmgToSave
		config.Mu.Unlock()
	}

	// Reload monitor with new configuration
	if err := h.reloadMonitor(r.Context()); err != nil {
		log.Error().Err(err).Msg("Failed to reload monitor")
		http.Error(w, "Configuration saved but failed to apply changes", http.StatusInternalServerError)
		return
	}

	h.runtimeDependencies().AuditEvent(apicontext.OrgID(r.Context()), "node_added", h.runtimeDependencies().AuthUsername(h.getConfig(r.Context()), r), h.runtimeDependencies().ClientIP(r), r.URL.Path, true,
		fmt.Sprintf("Added %s node %q", req.Type, req.Name))

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"status": "success"})
}

// HandleTestConnection tests a node connection without saving

// nodeTestOutcomeRecorder captures the status a node connection test responded
// with, so the outcome can be tallied once without threading a result through
// every branch of the handler.
type nodeTestOutcomeRecorder struct {
	http.ResponseWriter
	status int
}

func newNodeTestOutcomeRecorder(w http.ResponseWriter) *nodeTestOutcomeRecorder {
	return &nodeTestOutcomeRecorder{ResponseWriter: w, status: http.StatusOK}
}

func (rec *nodeTestOutcomeRecorder) WriteHeader(status int) {
	rec.status = status
	rec.ResponseWriter.WriteHeader(status)
}

// failed reports whether the test resolved to anything other than success. The
// success paths write a body without an explicit status, which is why the
// recorder starts at 200.
func (rec *nodeTestOutcomeRecorder) failed() bool {
	return rec.status < 200 || rec.status >= 300
}

// recordNodeTestOutcome tallies one node connection test for telemetry. The
// tally is advisory, so a write failure is logged and never surfaced to the
// caller: a broken counter must not break a connection test.
func (h *ConfigHandlers) recordNodeTestOutcome(ctx context.Context, failed bool) {
	if h == nil || mock.IsMockEnabled() {
		return
	}
	h.stateMu.RLock()
	rootPersistence := h.defaultPersistence
	mtPersistence := h.mtPersistence
	h.stateMu.RUnlock()
	orgID := strings.TrimSpace(apicontext.OrgID(ctx))
	var persistence *config.ConfigPersistence
	if orgID == "" || orgID == "default" {
		persistence = rootPersistence
	} else if mtPersistence != nil {
		if p, err := mtPersistence.GetPersistenceReadOnly(orgID); err == nil {
			persistence = p
		}
	}
	if persistence == nil {
		return
	}
	if rootPersistence == nil {
		rootPersistence = persistence
	}
	gen := config.TelemetryConsentGeneration()
	if _, err := persistence.RecordNodeTestOutcomeWithRootConsent(rootPersistence, failed, time.Now(), gen); err != nil {
		log.Warn().Err(err).Msg("Failed to record node connection test outcome")
	}
}

func (h *ConfigHandlers) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	// Limit request body to 32KB to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)

	var req NodeConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		log.Error().Err(err).Msg("Failed to decode test connection request")
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	req.normalizeTokenAliases()

	log.Info().
		Str("type", req.Type).
		Str("name", req.Name).
		Str("host", req.Host).
		Str("user", req.User).
		Str("tokenName", req.TokenName).
		Bool("hasTokenValue", req.TokenValue != "").
		Msg("Test connection request received")

	// Parse token format if needed
	user := req.User
	tokenName := req.TokenName

	// If tokenName contains the full format (user@realm!tokenname), parse it
	if strings.Contains(req.TokenName, "!") {
		parts := strings.Split(req.TokenName, "!")
		if len(parts) == 2 {
			user = parts[0]
			tokenName = parts[1]
		}
	}
	// If user field contains the full format, extract just the user part
	if strings.Contains(user, "!") {
		parts := strings.Split(user, "!")
		if len(parts) >= 1 {
			user = parts[0]
		}
	}

	log.Info().
		Str("parsedUser", user).
		Str("parsedTokenName", tokenName).
		Msg("Parsed authentication details")

	// Validate request
	if req.Host == "" {
		http.Error(w, "Host is required", http.StatusBadRequest)
		return
	}

	// Auto-generate name if not provided for test
	if req.Name == "" {
		// Extract hostname from URL
		host := strings.TrimPrefix(strings.TrimPrefix(req.Host, "http://"), "https://")
		// Remove port
		if colonIndex := strings.Index(host, ":"); colonIndex != -1 {
			host = host[:colonIndex]
		}
		req.Name = host
	}

	if req.Type != "pve" && req.Type != "pbs" && req.Type != "pmg" {
		http.Error(w, "Invalid node type", http.StatusBadRequest)
		return
	}

	proxyAgentID := ""
	if req.ProxyAgentID != nil {
		proxyAgentID = strings.TrimSpace(*req.ProxyAgentID)
		if len(proxyAgentID) > 128 || strings.ContainsAny(proxyAgentID, "\x00\r\n") {
			http.Error(w, "Invalid proxyAgentId", http.StatusBadRequest)
			return
		}
	}
	useAgentProxy := proxyAgentID != "" && (req.Type == "pve" || req.Type == "pbs")

	// Check for authentication (optional when proxying through an agent that holds its own local read-only token)
	hasAuth := useAgentProxy || (user != "" && req.Password != "") || (tokenName != "" && req.TokenValue != "")
	if !hasAuth {
		http.Error(w, "Authentication credentials required", http.StatusBadRequest)
		return
	}

	normalizedHost, err := normalizeNodeHost(req.Host, req.Type)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !useAgentProxy && refuseTenantOutboundDestination(w, r, normalizedHost) {
		return
	}

	// Past this point the request carries a target and credentials, so it is a
	// real attempt by someone to reach a node. Requests that never carried them
	// are rejected above and stay out of the tally, which is what keeps an
	// incomplete form from counting as a node that could not be reached. A host
	// string that turns out to be unusable still counts: the attempt was made
	// and it failed.
	testRecorder := newNodeTestOutcomeRecorder(w)
	w = testRecorder
	defer func() { h.recordNodeTestOutcome(r.Context(), testRecorder.failed()) }()

	if useAgentProxy {
		transport := h.agentProxyTransport(r.Context(), proxyAgentID, req.Type)
		if transport == nil {
			http.Error(w, "Agent proxy transport unavailable", http.StatusBadGateway)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		if req.Type == "pve" {
			clientCfg := proxmox.ClientConfig{
				Host:    "https://127.0.0.1:8006",
				Timeout: 10 * time.Second,
			}
			tempClient, err := proxmox.NewClientWithTransport(ctx, clientCfg, transport)
			if err != nil {
				http.Error(w, sanitizeErrorMessage(err, "create_client"), http.StatusBadRequest)
				return
			}
			nodes, err := tempClient.GetNodes(ctx)
			if err != nil {
				http.Error(w, sanitizeErrorMessage(err, "connection"), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"status":       "success",
				"message":      fmt.Sprintf("Nodes reported via agent proxy: %d.", len(nodes)),
				"nodeCount":    len(nodes),
				"proxyAgentId": proxyAgentID,
			})
			return
		}
		pbsCfg := pbs.ClientConfig{
			Host:    "https://127.0.0.1:8007",
			Timeout: 10 * time.Second,
		}
		tempClient, err := pbs.NewClientWithTransport(ctx, pbsCfg, transport)
		if err != nil {
			http.Error(w, sanitizeErrorMessage(err, "create_client"), http.StatusBadRequest)
			return
		}
		version, err := tempClient.GetVersion(ctx)
		if err != nil {
			http.Error(w, sanitizeErrorMessage(err, "connection"), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"status":       "success",
			"message":      fmt.Sprintf("PBS connected via agent proxy (version %s).", version.Version),
			"proxyAgentId": proxyAgentID,
		})
		return
	}

	dialContext := config.ConnectionDialContext(securityutil.ConnectionOutboundPolicyForContext(r.Context()))

	// Test connection based on type
	if req.Type == "pve" {
		host := normalizedHost

		// Create a temporary client
		authUser := req.User
		if req.Password != "" && req.TokenName == "" && req.TokenValue == "" {
			authUser = normalizePVEUser(authUser)
			req.User = authUser
		}
		verifySSL := false
		if req.VerifySSL != nil {
			verifySSL = *req.VerifySSL
		}
		clientConfig := proxmox.ClientConfig{
			Host:        host,
			User:        authUser,
			Password:    req.Password,
			TokenName:   req.TokenName, // Pass the full token ID
			TokenValue:  req.TokenValue,
			VerifySSL:   verifySSL,
			Fingerprint: req.Fingerprint,
			DialContext: dialContext,
		}

		tempClient, err := proxmox.NewClient(clientConfig)
		if err != nil {
			http.Error(w, sanitizeErrorMessage(err, "create_client"), http.StatusBadRequest)
			return
		}

		// Try to get nodes to test connection
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		nodes, err := tempClient.GetNodes(ctx)
		if err != nil {
			http.Error(w, sanitizeErrorMessage(err, "connection"), http.StatusBadRequest)
			return
		}

		isCluster, _, clusterEndpoints := detectPVECluster(clientConfig, req.Name, nil)

		response := map[string]interface{}{
			"status":    "success",
			"message":   fmt.Sprintf("Nodes reported: %d. Polling not tested.", len(nodes)),
			"isCluster": isCluster,
			"nodeCount": len(nodes),
		}

		if isCluster {
			response["clusterNodeCount"] = len(clusterEndpoints)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	} else if req.Type == "pbs" {
		host := normalizedHost

		log.Info().
			Str("processedHost", host).
			Msg("PBS host after port processing")

		// PBS test connection
		// Parse PBS authentication details
		pbsUser := user
		pbsTokenName := tokenName

		// Handle different token input formats
		if req.TokenName != "" && req.TokenValue != "" {
			// Check if token name contains the full format (user@realm!tokenname)
			if strings.Contains(req.TokenName, "!") {
				// Token name is in full format, leave it as is
				// The PBS client will parse it
			} else if pbsUser != "" && !strings.Contains(pbsUser, "@") {
				// User provided separately without realm, add default realm
				pbsUser = pbsUser + "@pbs"
			}
		} else if pbsUser != "" && !strings.Contains(pbsUser, "@") {
			// Password auth: ensure user has realm
			pbsUser = pbsUser + "@pbs" // Default to @pbs realm if not specified
		}

		verifySSL := false
		if req.VerifySSL != nil {
			verifySSL = *req.VerifySSL
		}
		clientConfig := pbs.ClientConfig{
			Host:        host,
			User:        pbsUser,
			Password:    req.Password,
			TokenName:   pbsTokenName,
			TokenValue:  req.TokenValue,
			VerifySSL:   verifySSL,
			Fingerprint: req.Fingerprint,
			DialContext: dialContext,
		}

		tempClient, err := pbs.NewClient(clientConfig)
		if err != nil {
			http.Error(w, sanitizeErrorMessage(err, "create_client"), http.StatusBadRequest)
			return
		}

		// Try to get datastores to test connection
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		datastores, err := tempClient.GetDatastores(ctx)
		if err != nil {
			http.Error(w, sanitizeErrorMessage(err, "connection"), http.StatusBadRequest)
			return
		}

		response := map[string]interface{}{
			"status":         "success",
			"message":        fmt.Sprintf("Successfully connected. Found %d datastore(s)", len(datastores)),
			"datastoreCount": len(datastores),
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	} else {
		host := normalizedHost

		verifySSL := false
		if req.VerifySSL != nil {
			verifySSL = *req.VerifySSL
		}
		clientConfig := config.CreatePMGConfigFromFields(host, req.User, req.Password, req.TokenName, req.TokenValue, req.Fingerprint, verifySSL)
		clientConfig.DialContext = dialContext

		if req.Password != "" && req.TokenName == "" && req.TokenValue == "" {
			if clientConfig.User != "" && !strings.Contains(clientConfig.User, "@") {
				clientConfig.User = clientConfig.User + "@pmg"
			}
		} else if req.TokenName != "" && req.TokenValue != "" {
			if user != "" {
				normalizedUser := user
				if !strings.Contains(normalizedUser, "@") {
					normalizedUser = normalizedUser + "@pmg"
				}
				clientConfig.User = normalizedUser
			}
		}

		tempClient, err := pmg.NewClient(clientConfig)
		if err != nil {
			http.Error(w, sanitizeErrorMessage(err, "create_client"), http.StatusBadRequest)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		version, err := tempClient.GetVersion(ctx)
		if err != nil {
			http.Error(w, sanitizeErrorMessage(err, "connection"), http.StatusBadRequest)
			return
		}

		versionLabel := ""
		if version != nil && strings.TrimSpace(version.Version) != "" {
			versionLabel = strings.TrimSpace(version.Version)
			if strings.TrimSpace(version.Release) != "" {
				versionLabel = versionLabel + "-" + strings.TrimSpace(version.Release)
			}
		}

		// Test actual metrics endpoints to ensure monitoring will work
		warnings := []string{}

		// Test mail statistics endpoint (core PMG functionality)
		if _, err := tempClient.GetMailStatistics(ctx, "day"); err != nil {
			warnings = append(warnings, "Mail statistics endpoint unavailable - check user permissions")
			log.Warn().Err(err).Msg("PMG connection test: mail statistics check failed")
		}

		// Test cluster status endpoint
		if _, err := tempClient.GetClusterStatus(ctx, true); err != nil {
			warnings = append(warnings, "Cluster status endpoint unavailable")
			log.Warn().Err(err).Msg("PMG connection test: cluster status check failed")
		}

		// Test quarantine endpoint
		if _, err := tempClient.GetQuarantineStatus(ctx, "spam"); err != nil {
			warnings = append(warnings, "Quarantine endpoint unavailable")
			log.Warn().Err(err).Msg("PMG connection test: quarantine check failed")
		}

		message := "Connected to PMG instance"
		if versionLabel != "" {
			message = fmt.Sprintf("Connected to PMG instance (version %s)", versionLabel)
		}
		if len(warnings) > 0 {
			message += " (some metrics may be unavailable - check logs for details)"
		}

		response := map[string]interface{}{
			"status":  "success",
			"message": message,
		}

		if version != nil {
			if version.Version != "" {
				response["version"] = strings.TrimSpace(version.Version)
			}
			if version.Release != "" {
				response["release"] = strings.TrimSpace(version.Release)
			}
		}

		if len(warnings) > 0 {
			response["warnings"] = warnings
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}
}

const nodeHostConfiguredMessage = "A node with this host URL already exists"

// nodeHostConfigured reports whether a connection of nodeType already uses host.
func nodeHostConfigured(cfg *config.Config, nodeType, host string) bool {
	switch nodeType {
	case "pve":
		return slices.ContainsFunc(cfg.PVEInstances, func(node config.PVEInstance) bool { return node.Host == host })
	case "pbs":
		return slices.ContainsFunc(cfg.PBSInstances, func(node config.PBSInstance) bool { return node.Host == host })
	case "pmg":
		return slices.ContainsFunc(cfg.PMGInstances, func(node config.PMGInstance) bool { return node.Host == host })
	}
	return false
}

// otherNodeNames lists the names of every connection of nodeType except the
// one at index skip.
func otherNodeNames(cfg *config.Config, nodeType string, skip int) []string {
	var names []string
	add := func(i int, name string) {
		if i != skip {
			names = append(names, name)
		}
	}
	switch nodeType {
	case "pve":
		for i, node := range cfg.PVEInstances {
			add(i, node.Name)
		}
	case "pbs":
		for i, node := range cfg.PBSInstances {
			add(i, node.Name)
		}
	case "pmg":
		for i, node := range cfg.PMGInstances {
			add(i, node.Name)
		}
	}
	return names
}

// maxPhysicalDiskPollingMinutes is a week. A longer wait would mean the disks
// are in effect never read again, and far longer ones overflow the timer.
const maxPhysicalDiskPollingMinutes = 7 * 24 * 60

// validateNodePollingFields rejects polling values that would be saved and
// then not do what was asked.
func validateNodePollingFields(req NodeConfigRequest) error {
	if minutes := req.PhysicalDiskPollingMinutes; minutes != nil && (*minutes < 0 || *minutes > maxPhysicalDiskPollingMinutes) {
		return fmt.Errorf("physicalDiskPollingMinutes must be between 0 and %d (0 uses the default)", maxPhysicalDiskPollingMinutes)
	}
	return nil
}

// errNodePasswordNeedsUser refuses a password for a connection that has no
// saved user name, which could never sign in.
var errNodePasswordNeedsUser = errors.New("a password also needs user")

func applyPVEAuthUpdate(updated *config.PVEInstance, req NodeConfigRequest) error {
	tokenNameProvided := req.TokenName != ""
	tokenValueProvided := req.TokenValue != ""

	switch {
	case tokenNameProvided && tokenValueProvided:
		updated.TokenName = req.TokenName
		updated.TokenValue = req.TokenValue
		updated.Password = ""
		if req.User != "" {
			updated.User = req.User
		}
	case tokenValueProvided:
		if strings.TrimSpace(updated.TokenName) == "" {
			return fmt.Errorf("token value requires an existing token ID or tokenName")
		}
		updated.TokenValue = req.TokenValue
		updated.Password = ""
		if req.User != "" {
			updated.User = req.User
		}
	case tokenNameProvided:
		if strings.TrimSpace(updated.TokenValue) == "" {
			return fmt.Errorf("tokenName without tokenValue cannot enable token authentication")
		}
		if updated.TokenName != "" && req.TokenName != updated.TokenName {
			return fmt.Errorf("tokenName changes require a new tokenValue")
		}
		updated.TokenName = req.TokenName
		updated.Password = ""
		if req.User != "" {
			updated.User = req.User
		}
	case req.Password != "":
		if req.User != "" {
			updated.User = normalizePVEUser(req.User)
		} else if updated.User != "" {
			updated.User = normalizePVEUser(updated.User)
		}
		if strings.TrimSpace(updated.User) == "" {
			return errNodePasswordNeedsUser
		}
		updated.Password = req.Password
		updated.TokenName = ""
		updated.TokenValue = ""
	default:
		if req.User != "" && updated.Password != "" && updated.TokenName == "" && updated.TokenValue == "" {
			updated.User = normalizePVEUser(req.User)
		} else if updated.User != "" {
			updated.User = normalizePVEUser(updated.User)
		}
	}

	return nil
}

func applyPBSAuthUpdate(updated *config.PBSInstance, req NodeConfigRequest) error {
	tokenNameProvided := req.TokenName != ""
	tokenValueProvided := req.TokenValue != ""

	switch {
	case tokenNameProvided && tokenValueProvided:
		updated.TokenName = req.TokenName
		updated.TokenValue = req.TokenValue
		updated.User = ""
		updated.Password = ""
	case tokenValueProvided:
		if strings.TrimSpace(updated.TokenName) == "" {
			return fmt.Errorf("token value requires an existing token ID or tokenName")
		}
		updated.TokenValue = req.TokenValue
		updated.User = ""
		updated.Password = ""
	case tokenNameProvided:
		if strings.TrimSpace(updated.TokenValue) == "" {
			return fmt.Errorf("tokenName without tokenValue cannot enable token authentication")
		}
		if updated.TokenName != "" && req.TokenName != updated.TokenName {
			return fmt.Errorf("tokenName changes require a new tokenValue")
		}
		updated.TokenName = req.TokenName
		updated.User = ""
		updated.Password = ""
	case req.Password != "":
		if req.User != "" {
			updated.User = normalizePBSUser(req.User)
		}
		if strings.TrimSpace(updated.User) == "" {
			return errNodePasswordNeedsUser
		}
		updated.Password = req.Password
		updated.TokenName = ""
		updated.TokenValue = ""
	default:
		if req.User != "" && updated.Password != "" && updated.TokenName == "" && updated.TokenValue == "" {
			updated.User = normalizePBSUser(req.User)
		}
	}

	return nil
}

func applyPMGAuthUpdate(updated *config.PMGInstance, req NodeConfigRequest) error {
	tokenNameProvided := req.TokenName != ""
	tokenValueProvided := req.TokenValue != ""

	switch {
	case tokenNameProvided && tokenValueProvided:
		updated.TokenName = req.TokenName
		updated.TokenValue = req.TokenValue
		updated.User = ""
		updated.Password = ""
	case tokenValueProvided:
		if strings.TrimSpace(updated.TokenName) == "" {
			return fmt.Errorf("token value requires an existing token ID or tokenName")
		}
		updated.TokenValue = req.TokenValue
		updated.User = ""
		updated.Password = ""
	case tokenNameProvided:
		if strings.TrimSpace(updated.TokenValue) == "" {
			return fmt.Errorf("tokenName without tokenValue cannot enable token authentication")
		}
		if updated.TokenName != "" && req.TokenName != updated.TokenName {
			return fmt.Errorf("tokenName changes require a new tokenValue")
		}
		updated.TokenName = req.TokenName
		updated.User = ""
		updated.Password = ""
	case req.Password != "":
		if req.User != "" {
			updated.User = normalizePMGUser(req.User)
		}
		if strings.TrimSpace(updated.User) == "" {
			return errNodePasswordNeedsUser
		}
		updated.Password = req.Password
		updated.TokenName = ""
		updated.TokenValue = ""
	default:
		if req.User != "" && updated.Password != "" && updated.TokenName == "" && updated.TokenValue == "" {
			updated.User = normalizePMGUser(req.User)
		}
	}

	return nil
}

func normalizePBSUser(user string) string {
	user = strings.TrimSpace(user)
	if user == "" || strings.Contains(user, "@") {
		return user
	}
	return user + "@pbs"
}

func normalizePMGUser(user string) string {
	user = strings.TrimSpace(user)
	if user == "" || strings.Contains(user, "@") {
		return user
	}
	return user + "@pmg"
}

// HandleUpdateNode updates an existing node
// normalizeClusterEndpointIPOverride validates a user-supplied per-member
// connection address and returns the canonical stored form. Empty clears the
// override. Accepts an IP or hostname, optionally with a port; a pasted URL
// is reduced to its host[:port]. The stored value stays scheme-less and a
// bare IPv6 address stays unbracketed because clusterEndpointEffectiveURL
// builds the URL (and re-brackets) at poll time.
func normalizeClusterEndpointIPOverride(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}

	if strings.Contains(value, "://") {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Host == "" {
			return "", fmt.Errorf("invalid connection address")
		}
		value = parsed.Host
	}
	if strings.ContainsAny(value, "/\\?#@ \t") {
		return "", fmt.Errorf("invalid connection address")
	}

	host := value
	port := ""
	if splitHost, splitPort, err := net.SplitHostPort(value); err == nil {
		if _, perr := strconv.ParseUint(splitPort, 10, 16); perr != nil {
			return "", fmt.Errorf("invalid connection address")
		}
		host = splitHost
		port = splitPort
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return "", fmt.Errorf("invalid connection address")
	}

	if net.ParseIP(host) == nil && !isPlausibleHostname(host) {
		return "", fmt.Errorf("invalid connection address")
	}
	if port != "" {
		return net.JoinHostPort(host, port), nil
	}
	return host, nil
}

func isPlausibleHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for _, r := range label {
			if r != '-' && r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
				return false
			}
		}
	}
	return true
}

// applyClusterEndpointOverrides returns a copy of endpoints with the
// requested per-member IPOverride values applied. Members not named in
// overrides are left untouched; naming an unknown member is an error so a
// stale UI cannot silently no-op.
func applyClusterEndpointOverrides(endpoints []config.ClusterEndpoint, overrides []ClusterEndpointOverrideRequest) ([]config.ClusterEndpoint, error) {
	result := append([]config.ClusterEndpoint(nil), endpoints...)
	for _, override := range overrides {
		nodeName := strings.TrimSpace(override.NodeName)
		if nodeName == "" {
			return nil, fmt.Errorf("cluster member name is required")
		}
		value, err := normalizeClusterEndpointIPOverride(override.IPOverride)
		if err != nil {
			return nil, fmt.Errorf("invalid connection address for cluster member %q: enter an IP or hostname, optionally with a port", nodeName)
		}
		found := false
		for i := range result {
			if strings.EqualFold(strings.TrimSpace(result[i].NodeName), nodeName) {
				result[i].IPOverride = value
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown cluster member %q", nodeName)
		}
	}
	return result, nil
}

// clearMovedClusterEndpointChecks keeps Pulse's last observation tied to the
// configured target, not just the member name. Saving an address is not a check.
// An editor update keeps the same rows and order; discovery owns that inventory.
func clearMovedClusterEndpointChecks(previous config.PVEInstance, updated *config.PVEInstance) {
	for i := range updated.ClusterEndpoints {
		old := previous.ClusterEndpoints[i]
		next := &updated.ClusterEndpoints[i]
		if old.IPOverride == next.IPOverride && previous.VerifySSL == updated.VerifySSL {
			continue
		}
		// Compare configured dial targets, before discovery-policy filtering.
		// There is no DNS lookup: aliases are separate destinations, while case
		// and equivalent port spelling do not invalidate an observation.
		oldURL := monitoring.PVEClusterEndpointURL(old, previous.VerifySSL, config.DiscoveryConfig{})
		newURL := monitoring.PVEClusterEndpointURL(*next, updated.VerifySSL, config.DiscoveryConfig{})
		if oldURL == newURL {
			continue
		}
		oldKey, oldValid := proxmox.ClusterEndpointIdentity(oldURL)
		newKey, newValid := proxmox.ClusterEndpointIdentity(newURL)
		if oldValid && newValid && oldKey == newKey {
			continue
		}
		next.PulseReachable = nil
		next.LastPulseCheck = nil
		next.PulseError = ""
	}
}

func applyClusterNodeDisplayNameOverrides(instance config.PVEInstance, overrides []ClusterNodeDisplayNameOverrideRequest) (config.PVEInstance, error) {
	instance.ClusterEndpoints = append([]config.ClusterEndpoint(nil), instance.ClusterEndpoints...)
	instance.ClusterNodeIdentities = append([]config.PVEClusterNodeIdentity(nil), instance.ClusterNodeIdentities...)
	seen := make(map[string]struct{}, len(overrides))
	for _, override := range overrides {
		identityID := strings.TrimSpace(override.NodeIdentity)
		if identityID == "" {
			return instance, fmt.Errorf("cluster node identity is required")
		}
		if _, duplicate := seen[identityID]; duplicate {
			return instance, fmt.Errorf("cluster node identity %q was provided more than once", identityID)
		}
		seen[identityID] = struct{}{}

		displayName, err := config.NormalizePVEClusterNodeDisplayName(override.DisplayName)
		if err != nil {
			return instance, fmt.Errorf("display name for cluster node %q %w", identityID, err)
		}

		found := false
		for idx := range instance.ClusterNodeIdentities {
			if instance.ClusterNodeIdentities[idx].ID != identityID {
				continue
			}
			instance.ClusterNodeIdentities[idx].DisplayName = displayName
			found = true
			break
		}
		if !found {
			return instance, fmt.Errorf("unknown cluster node identity %q", identityID)
		}
	}
	return instance, nil
}

// Stored passwords and token values may be kept while editing the same origin,
// but must never follow an address edit. Otherwise a caller who cannot read a
// credential could have it sent to a server of their choice.
const nodeAddressChangeNeedsCredentialMessage = "Changing the connection address requires entering the password or token value again"

// nodeUpdateKeepsStoredSecret reports whether the connection an update
// produces still carries a password or token value the request did not supply.
func nodeUpdateKeepsStoredSecret(req NodeConfigRequest, password, tokenValue string) bool {
	return (password != "" && password != req.Password) || (tokenValue != "" && tokenValue != req.TokenValue)
}

// nodeHostChanged reports whether updatedHost, already normalized for
// nodeType, is a different scheme, host or port than the stored host.
func nodeHostChanged(nodeType, storedHost, updatedHost string) bool {
	if updatedHost == storedHost {
		return false
	}
	stored, err := normalizeNodeHost(storedHost, nodeType)
	return err != nil || !strings.EqualFold(stored, updatedHost)
}

// clusterEndpointAddressChanged reports whether an update points a cluster
// member at a new effective connection address. Clearing an override is not
// an address edit: the member falls back to the address its own cluster
// reported. Equivalent URL spellings or an override that keeps the member's
// current effective dial target do not move the destination.
func clusterEndpointAddressChanged(stored, updated config.PVEInstance) bool {
	for i, endpoint := range updated.ClusterEndpoints {
		if endpoint.IPOverride == "" {
			continue
		}
		if i >= len(stored.ClusterEndpoints) {
			return true
		}
		oldURL := monitoring.PVEClusterEndpointURL(stored.ClusterEndpoints[i], stored.VerifySSL, config.DiscoveryConfig{})
		newURL := monitoring.PVEClusterEndpointURL(endpoint, updated.VerifySSL, config.DiscoveryConfig{})
		oldKey, oldValid := proxmox.ClusterEndpointIdentity(oldURL)
		newKey, newValid := proxmox.ClusterEndpointIdentity(newURL)
		if !oldValid || !newValid || oldKey != newKey {
			return true
		}
	}
	return false
}

// becameDirectConnection reports whether an edit makes Pulse connect to an
// address that only an agent connected to before. The saved address was never
// checked against an organization's limits then, so it counts as a new one.
func becameDirectConnection(savedAgentID, updatedAgentID string) bool {
	return strings.TrimSpace(savedAgentID) != "" && strings.TrimSpace(updatedAgentID) == ""
}

// updatedOutboundPolicy returns the outbound policy an edited connection keeps.
// An organization's administrator sets their own policy with an address they
// choose, and leaves an instance-managed connection alone when they change
// something else. An instance administrator who submits the address vouches
// for it, which clears an organization's policy.
func updatedOutboundPolicy(ctx context.Context, saved securityutil.ConnectionOutboundPolicy, hostSubmitted, addressChanged bool) securityutil.ConnectionOutboundPolicy {
	policy := securityutil.ConnectionOutboundPolicyForContext(ctx)
	switch {
	case policy == "" && hostSubmitted:
		return ""
	case policy != "" && (addressChanged || saved != ""):
		return policy
	}
	return saved
}

// savedConnectionDialContext returns the dial function for a request that
// contacts a saved connection: the requesting person's policy when they have
// one, and otherwise the policy the connection was saved under.
func savedConnectionDialContext(ctx context.Context, saved securityutil.ConnectionOutboundPolicy) tlsutil.DialContextFunc {
	if policy := securityutil.ConnectionOutboundPolicyForContext(ctx); policy != "" {
		return config.ConnectionDialContext(policy)
	}
	return config.ConnectionDialContext(saved)
}

func (h *ConfigHandlers) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	// Prevent node modifications in mock mode
	if mock.IsMockEnabled() {
		http.Error(w, "Cannot modify nodes in mock mode", http.StatusForbidden)
		return
	}

	nodeID := strings.TrimPrefix(r.URL.Path, "/api/config/nodes/")
	if nodeID == "" {
		http.Error(w, "Node ID required", http.StatusBadRequest)
		return
	}

	// Limit request body to 32KB to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)

	var pendingPMG []config.PMGInstance
	var pendingPVE []config.PVEInstance
	var pendingPBS []config.PBSInstance
	var req NodeConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	req.normalizeTokenAliases()
	req.Name = strings.TrimSpace(req.Name)
	if err := validateNodePollingFields(req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	persistence := h.getPersistence(ctx)
	if persistence == nil {
		http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
		return
	}
	release, err := h.acquireNodeEdit(ctx, persistence.DataDir())
	if err != nil {
		return
	}
	defer release()
	if ctx.Err() != nil {
		return
	}
	if mock.IsMockEnabled() {
		http.Error(w, "Cannot modify nodes in mock mode", http.StatusForbidden)
		return
	}
	currentPersistence := h.getPersistence(ctx)
	if currentPersistence == nil || currentPersistence.DataDir() != persistence.DataDir() {
		http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
		return
	}
	persistence = currentPersistence

	// Debug: Log the received temperatureMonitoringEnabled value
	log.Info().
		Str("nodeID", nodeID).
		Interface("temperatureMonitoringEnabled", req.TemperatureMonitoringEnabled).
		Msg("Received node update request")

	nodeType, index, err := resolveNodeID(h.getConfig(r.Context()), nodeID)
	if err != nil {
		if errors.Is(err, errNodeIDNotFound) {
			http.Error(w, "Node not found", http.StatusNotFound)
		} else {
			http.Error(w, "Invalid node ID", http.StatusBadRequest)
		}
		return
	}

	// Update the node
	if nodeType == "pve" && index < len(h.getConfig(r.Context()).PVEInstances) {
		pve := &h.getConfig(r.Context()).PVEInstances[index]
		current := pve.DeepCopy()
		normalizedCurrent := []config.PVEInstance{current}
		config.EnsurePVEClusterNodeIdentities(normalizedCurrent)
		current = normalizedCurrent[0]
		updated := current

		if req.ProxyAgentID != nil {
			proxyID := strings.TrimSpace(*req.ProxyAgentID)
			if len(proxyID) > 128 || strings.ContainsAny(proxyID, "\x00\r\n") {
				http.Error(w, "Invalid proxyAgentId", http.StatusBadRequest)
				return
			}
			updated.ProxyAgentID = proxyID
		}

		if req.Host != "" {
			host, err := normalizeNodeHost(req.Host, nodeType)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if updated.ProxyAgentID == "" && refuseTenantOutboundDestination(w, r, host) {
				return
			}
			updated.Host = host
		}

		if req.hasGuestURLField() {
			updated.GuestURL = req.GuestURL
		}

		if len(req.ClusterEndpointOverrides) > 0 {
			for _, override := range req.ClusterEndpointOverrides {
				if strings.TrimSpace(override.IPOverride) != "" && refuseTenantOutboundDestination(w, r, override.IPOverride) {
					return
				}
			}
			endpoints, err := applyClusterEndpointOverrides(updated.ClusterEndpoints, req.ClusterEndpointOverrides)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			updated.ClusterEndpoints = endpoints
		}
		if len(req.ClusterNodeDisplayNameOverrides) > 0 {
			updated, err = applyClusterNodeDisplayNameOverrides(updated, req.ClusterNodeDisplayNameOverrides)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}

		if req.Name != "" && req.Name != current.Name {
			updated.Name = uniqueNodeName(req.Name, updated.Host, otherNodeNames(h.getConfig(r.Context()), nodeType, index))
		}

		if err := applyPVEAuthUpdate(&updated, req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.hasFingerprintField() {
			updated.Fingerprint = req.Fingerprint
		}
		if req.VerifySSL != nil {
			updated.VerifySSL = *req.VerifySSL
			updated.VerifySSLExplicit = true
		}
		if nodeUpdateKeepsStoredSecret(req, updated.Password, updated.TokenValue) &&
			(nodeHostChanged(nodeType, current.Host, updated.Host) || clusterEndpointAddressChanged(current, updated)) {
			http.Error(w, nodeAddressChangeNeedsCredentialMessage, http.StatusBadRequest)
			return
		}
		if req.MonitorVMs != nil {
			updated.MonitorVMs = *req.MonitorVMs
		}
		if req.MonitorContainers != nil {
			updated.MonitorContainers = *req.MonitorContainers
		}
		if req.MonitorStorage != nil {
			updated.MonitorStorage = *req.MonitorStorage
		}
		if req.MonitorBackups != nil {
			updated.MonitorBackups = *req.MonitorBackups
		}
		if req.MonitorPhysicalDisks != nil {
			updated.MonitorPhysicalDisks = req.MonitorPhysicalDisks
		}
		if req.PhysicalDiskPollingMinutes != nil {
			updated.PhysicalDiskPollingMinutes = *req.PhysicalDiskPollingMinutes
		}
		if req.PhysicalDiskAgentOnly != nil {
			updated.PhysicalDiskAgentOnly = *req.PhysicalDiskAgentOnly
		}
		if req.DisableGuestAgentReads != nil {
			updated.DisableGuestAgentReads = *req.DisableGuestAgentReads
		}
		if req.includeNodesSet || req.IncludeNodes != nil {
			includeNodes, err := validateAndNormalizePVENodeFilterList("includeNodes", req.IncludeNodes)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			updated.IncludeNodes = includeNodes
		}
		if req.excludeNodesSet || req.ExcludeNodes != nil {
			excludeNodes, err := validateAndNormalizePVENodeFilterList("excludeNodes", req.ExcludeNodes)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			updated.ExcludeNodes = excludeNodes
		}
		if req.TemperatureMonitoringEnabled != nil {
			updated.TemperatureMonitoringEnabled = req.TemperatureMonitoringEnabled
		}
		if req.Enabled != nil {
			updated.Disabled = !*req.Enabled
		}

		updated, err = applyPVEEndpointTrustUpdates(updated, req, h.getConfig(r.Context()).Discovery)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		clearMovedClusterEndpointChecks(current, &updated)
		nowDirect := becameDirectConnection(current.ProxyAgentID, updated.ProxyAgentID)
		if nowDirect && refuseTenantOutboundDestination(w, r, updated.Host) {
			return
		}
		addressChanged := nowDirect || nodeHostChanged(nodeType, current.Host, updated.Host) || clusterEndpointAddressChanged(current, updated)
		updated.OutboundPolicy = updatedOutboundPolicy(ctx, current.OutboundPolicy, req.Host != "", addressChanged)
		if nodeHostChanged(nodeType, current.Host, updated.Host) {
			// The member list came from the old address. Keeping it could let this
			// connection merge its members, and the servers they name, into another
			// connection to the new address. Discovery relearns the members there.
			updated.IsCluster = false
			updated.ClusterName = ""
			updated.ClusterEndpoints = nil
		}
		pendingPVE = make([]config.PVEInstance, len(h.getConfig(r.Context()).PVEInstances))
		for i, instance := range h.getConfig(r.Context()).PVEInstances {
			pendingPVE[i] = instance.DeepCopy()
		}
		pendingPVE[index] = updated
	} else if nodeType == "pbs" && index < len(h.getConfig(r.Context()).PBSInstances) {
		current := h.getConfig(r.Context()).PBSInstances[index]
		updated := current

		if req.ProxyAgentID != nil {
			proxyID := strings.TrimSpace(*req.ProxyAgentID)
			if len(proxyID) > 128 || strings.ContainsAny(proxyID, "\x00\r\n") {
				http.Error(w, "Invalid proxyAgentId", http.StatusBadRequest)
				return
			}
			updated.ProxyAgentID = proxyID
		}

		if req.Host != "" {
			host, err := normalizeNodeHost(req.Host, nodeType)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if updated.ProxyAgentID == "" && refuseTenantOutboundDestination(w, r, host) {
				return
			}
			updated.Host = host
		}

		if req.hasGuestURLField() {
			updated.GuestURL = req.GuestURL
		}

		if req.Name != "" && req.Name != current.Name {
			updated.Name = uniqueNodeName(req.Name, updated.Host, otherNodeNames(h.getConfig(r.Context()), nodeType, index))
		}

		if err := applyPBSAuthUpdate(&updated, req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if nodeUpdateKeepsStoredSecret(req, updated.Password, updated.TokenValue) && nodeHostChanged(nodeType, current.Host, updated.Host) {
			http.Error(w, nodeAddressChangeNeedsCredentialMessage, http.StatusBadRequest)
			return
		}

		if req.hasFingerprintField() {
			updated.Fingerprint = req.Fingerprint
		}
		if req.VerifySSL != nil {
			updated.VerifySSL = *req.VerifySSL
			updated.VerifySSLExplicit = true
		}
		if req.MonitorBackups != nil {
			updated.MonitorBackups = *req.MonitorBackups
		}
		if req.MonitorDatastores != nil {
			updated.MonitorDatastores = *req.MonitorDatastores
		}
		if req.MonitorSyncJobs != nil {
			updated.MonitorSyncJobs = *req.MonitorSyncJobs
		}
		if req.MonitorVerifyJobs != nil {
			updated.MonitorVerifyJobs = *req.MonitorVerifyJobs
		}
		if req.MonitorPruneJobs != nil {
			updated.MonitorPruneJobs = *req.MonitorPruneJobs
		}
		if req.MonitorGarbageJobs != nil {
			updated.MonitorGarbageJobs = *req.MonitorGarbageJobs
		}
		if req.VerificationExpected != nil {
			v := *req.VerificationExpected
			updated.VerificationExpected = &v
		}
		if req.TemperatureMonitoringEnabled != nil {
			updated.TemperatureMonitoringEnabled = req.TemperatureMonitoringEnabled
		}
		// Update datastore exclusion list
		if req.ExcludeDatastores != nil {
			updated.ExcludeDatastores = req.ExcludeDatastores
		}
		if req.Enabled != nil {
			updated.Disabled = !*req.Enabled
		}

		nowDirect := becameDirectConnection(current.ProxyAgentID, updated.ProxyAgentID)
		if nowDirect && refuseTenantOutboundDestination(w, r, updated.Host) {
			return
		}
		updated.OutboundPolicy = updatedOutboundPolicy(ctx, current.OutboundPolicy, req.Host != "", nowDirect || nodeHostChanged(nodeType, current.Host, updated.Host))
		pendingPBS = append([]config.PBSInstance(nil), h.getConfig(r.Context()).PBSInstances...)
		pendingPBS[index] = updated
	} else if nodeType == "pmg" && index < len(h.getConfig(r.Context()).PMGInstances) {
		pmgInst := &h.getConfig(r.Context()).PMGInstances[index]
		current := *pmgInst
		updated := current

		if req.Host != "" {
			host, err := normalizeNodeHost(req.Host, nodeType)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if refuseTenantOutboundDestination(w, r, host) {
				return
			}
			updated.Host = host
		}

		if req.hasGuestURLField() {
			updated.GuestURL = req.GuestURL
		}

		if req.Name != "" && req.Name != current.Name {
			updated.Name = uniqueNodeName(req.Name, updated.Host, otherNodeNames(h.getConfig(r.Context()), nodeType, index))
		}

		if err := applyPMGAuthUpdate(&updated, req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if nodeUpdateKeepsStoredSecret(req, updated.Password, updated.TokenValue) && nodeHostChanged(nodeType, current.Host, updated.Host) {
			http.Error(w, nodeAddressChangeNeedsCredentialMessage, http.StatusBadRequest)
			return
		}

		if req.hasFingerprintField() {
			updated.Fingerprint = req.Fingerprint
		}
		if req.VerifySSL != nil {
			updated.VerifySSL = *req.VerifySSL
		}
		if req.MonitorMailStats != nil || req.MonitorQueues != nil ||
			req.MonitorQuarantine != nil || req.MonitorDomainStats != nil {
			// Materialise the effective legacy default before applying a partial
			// patch. An unrelated false flag must not silently turn mail stats off.
			updated.MonitorMailStats = current.MailStatsEnabled()
			updated.MonitoringConfigured = true
		}

		if req.MonitorMailStats != nil {
			updated.MonitorMailStats = *req.MonitorMailStats
		}
		if req.MonitorQueues != nil {
			updated.MonitorQueues = *req.MonitorQueues
		}
		if req.MonitorQuarantine != nil {
			updated.MonitorQuarantine = *req.MonitorQuarantine
		}
		if req.MonitorDomainStats != nil {
			updated.MonitorDomainStats = *req.MonitorDomainStats
		}
		if req.TemperatureMonitoringEnabled != nil {
			updated.TemperatureMonitoringEnabled = req.TemperatureMonitoringEnabled
		}
		if req.Enabled != nil {
			updated.Disabled = !*req.Enabled
		}

		updated.OutboundPolicy = updatedOutboundPolicy(ctx, current.OutboundPolicy, req.Host != "", nodeHostChanged(nodeType, current.Host, updated.Host))
		pendingPMG = append([]config.PMGInstance(nil), h.getConfig(r.Context()).PMGInstances...)
		pendingPMG[index] = updated
	} else {
		http.Error(w, "Node not found", http.StatusNotFound)
		return
	}

	// Save configuration to disk using our persistence instance
	pveToSave := h.getConfig(r.Context()).PVEInstances
	if pendingPVE != nil {
		if normalized, changed := config.ConsolidatePVEInstances(pendingPVE); changed {
			pendingPVE = normalized
		}
		config.EnsurePVEClusterNodeIdentities(pendingPVE)
		pveToSave = pendingPVE
	} else {
		h.normalizePVEConfigState(r.Context())
		pveToSave = h.getConfig(r.Context()).PVEInstances
	}
	pmgToSave := h.getConfig(r.Context()).PMGInstances
	if pendingPMG != nil {
		pmgToSave = pendingPMG
	}
	pbsToSave := h.getConfig(ctx).PBSInstances
	if pendingPBS != nil {
		pbsToSave = pendingPBS
	}
	if err := persistence.SaveNodesConfig(pveToSave, pbsToSave, pmgToSave); err != nil {
		log.Error().Err(err).Msg("Failed to save nodes configuration")
		http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
		return
	}
	if cfg := h.getConfig(r.Context()); cfg != nil {
		config.Mu.Lock()
		if pendingPVE != nil {
			cfg.PVEInstances = pendingPVE
		}
		if pendingPBS != nil {
			cfg.PBSInstances = pendingPBS
		}
		if pendingPMG != nil {
			cfg.PMGInstances = pendingPMG
		}
		config.Mu.Unlock()
	}

	// IMPORTANT: Preserve alert overrides when updating nodes
	// This fixes issue #440 where PBS alert thresholds were being reset
	// Alert overrides are stored separately from node configuration
	// and must be explicitly preserved during node updates
	if h.getMonitor(r.Context()) != nil {
		// Load current alert configuration to preserve overrides
		alertConfig, err := h.getPersistence(r.Context()).LoadAlertConfig()
		if err == nil && alertConfig != nil {
			// For PBS nodes, we need to handle ID mapping
			// PBS monitoring uses "pbs-<name>" but config uses "pbs-<index>"
			// We need to preserve overrides by the monitoring ID
			if nodeType == "pbs" && index < len(h.getConfig(r.Context()).PBSInstances) {
				pbsName := h.getConfig(r.Context()).PBSInstances[index].Name
				monitoringID := "pbs-" + pbsName

				// Check if there are overrides for this PBS node
				if alertConfig.Overrides != nil {
					if _, exists := alertConfig.Overrides[monitoringID]; exists {
						log.Debug().
							Str("nodeID", nodeID).
							Str("monitoringID", monitoringID).
							Str("pbsName", pbsName).
							Msg("Preserving PBS alert overrides using monitoring ID")
					}
				}
			}

			// Apply the alert configuration to preserve all overrides
			h.getMonitor(r.Context()).GetAlertManager().UpdateConfig(*alertConfig)
			log.Debug().
				Str("nodeID", nodeID).
				Str("nodeType", nodeType).
				Msg("Preserved alert overrides after node update")
		}
	}

	// Reload monitor with new configuration
	if err := h.reloadMonitor(r.Context()); err != nil {
		log.Error().Err(err).Msg("Failed to reload monitor")
		http.Error(w, "Configuration saved but failed to apply changes", http.StatusInternalServerError)
		return
	}

	// Trigger discovery refresh after adding node
	if h.getMonitor(r.Context()) != nil && h.getMonitor(r.Context()).GetDiscoveryService() != nil {
		log.Info().Msg("Triggering discovery refresh after adding node")
		h.getMonitor(r.Context()).GetDiscoveryService().ForceRefresh()
	}

	h.runtimeDependencies().AuditEvent(apicontext.OrgID(r.Context()), "node_updated", h.runtimeDependencies().AuthUsername(h.getConfig(r.Context()), r), h.runtimeDependencies().ClientIP(r), r.URL.Path, true,
		fmt.Sprintf("Updated node %s", nodeID))

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "success"})
}

func mergeDiscoveredClusterEndpointConfiguration(existing, discovered []config.ClusterEndpoint) []config.ClusterEndpoint {
	merged := append([]config.ClusterEndpoint(nil), discovered...)
	used := make(map[int]struct{}, len(existing))
	for idx := range merged {
		matchUnique := func(predicate func(config.ClusterEndpoint) bool) int {
			match := -1
			for existingIdx, candidate := range existing {
				if _, alreadyUsed := used[existingIdx]; alreadyUsed || !predicate(candidate) {
					continue
				}
				if match >= 0 {
					return -1
				}
				match = existingIdx
			}
			return match
		}
		match := -1
		if merged[idx].NativeNodeID != 0 {
			match = matchUnique(func(candidate config.ClusterEndpoint) bool {
				return candidate.NativeNodeID != 0 && candidate.NativeNodeID == merged[idx].NativeNodeID
			})
		}
		if match < 0 && merged[idx].NodeName != "" {
			match = matchUnique(func(candidate config.ClusterEndpoint) bool {
				return strings.EqualFold(strings.TrimSpace(candidate.NodeName), strings.TrimSpace(merged[idx].NodeName))
			})
		}
		if match < 0 && merged[idx].IP != "" {
			match = matchUnique(func(candidate config.ClusterEndpoint) bool {
				return strings.TrimSpace(candidate.IP) == strings.TrimSpace(merged[idx].IP)
			})
		}
		if match < 0 && merged[idx].Host != "" {
			match = matchUnique(func(candidate config.ClusterEndpoint) bool {
				return strings.EqualFold(strings.TrimSpace(candidate.Host), strings.TrimSpace(merged[idx].Host))
			})
		}
		if match < 0 {
			continue
		}
		used[match] = struct{}{}
		old := existing[match]
		merged[idx].NodeIdentity = old.NodeIdentity
		if merged[idx].NativeNodeID == 0 {
			merged[idx].NativeNodeID = old.NativeNodeID
		}
		if merged[idx].IPOverride == "" {
			merged[idx].IPOverride = old.IPOverride
		}
		if merged[idx].GuestURL == "" {
			merged[idx].GuestURL = old.GuestURL
		}
		if merged[idx].Fingerprint == "" {
			merged[idx].Fingerprint = old.Fingerprint
		}
	}
	return merged
}

// HandleDeleteNode deletes a node

func (h *ConfigHandlers) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	log.Info().Msg("HandleDeleteNode called")

	// Prevent node modifications in mock mode
	if mock.IsMockEnabled() {
		http.Error(w, "Cannot modify nodes in mock mode", http.StatusForbidden)
		return
	}

	nodeID := strings.TrimPrefix(r.URL.Path, "/api/config/nodes/")
	if nodeID == "" {
		http.Error(w, "Node ID required", http.StatusBadRequest)
		return
	}

	// Numbered IDs shift when a connection is removed, so the ID has to be read
	// in the same turn that removes it.
	persistence := h.getPersistence(r.Context())
	if persistence == nil {
		http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
		return
	}
	release, err := h.acquireNodeEdit(r.Context(), persistence.DataDir())
	if err != nil {
		http.Error(w, "Request canceled", http.StatusRequestTimeout)
		return
	}
	defer release()

	cfg := h.getConfig(r.Context())
	nodeType, index, err := resolveNodeID(cfg, nodeID)
	if err != nil {
		if errors.Is(err, errNodeIDNotFound) {
			http.Error(w, "Node not found", http.StatusNotFound)
		} else {
			http.Error(w, "Invalid node ID", http.StatusBadRequest)
		}
		return
	}

	log.Debug().
		Str("nodeID", nodeID).
		Str("nodeType", nodeType).
		Int("index", index).
		Int("pveCount", len(cfg.PVEInstances)).
		Int("pbsCount", len(cfg.PBSInstances)).
		Int("pmgCount", len(cfg.PMGInstances)).
		Msg("Attempting to delete node")

	var deletedNodeHost string

	// Save without the node first, and stop using it only once that is done.
	pveToSave, pbsToSave, pmgToSave := cfg.PVEInstances, cfg.PBSInstances, cfg.PMGInstances
	if nodeType == "pve" && index < len(cfg.PVEInstances) {
		deletedNodeHost = cfg.PVEInstances[index].Host
		log.Info().Str("nodeID", nodeID).Int("index", index).Msg("Deleting PVE node")
		pveToSave = slices.Delete(slices.Clone(cfg.PVEInstances), index, index+1)
	} else if nodeType == "pbs" && index < len(cfg.PBSInstances) {
		deletedNodeHost = cfg.PBSInstances[index].Host
		log.Info().Str("nodeID", nodeID).Int("index", index).Msg("Deleting PBS node")
		pbsToSave = slices.Delete(slices.Clone(cfg.PBSInstances), index, index+1)
	} else if nodeType == "pmg" && index < len(cfg.PMGInstances) {
		deletedNodeHost = cfg.PMGInstances[index].Host
		log.Info().Str("nodeID", nodeID).Int("index", index).Msg("Deleting PMG node")
		pmgToSave = slices.Delete(slices.Clone(cfg.PMGInstances), index, index+1)
	} else {
		log.Warn().
			Str("nodeID", nodeID).
			Str("nodeType", nodeType).
			Int("index", index).
			Int("pveCount", len(cfg.PVEInstances)).
			Int("pbsCount", len(cfg.PBSInstances)).
			Int("pmgCount", len(cfg.PMGInstances)).
			Msg("Node not found for deletion")
		http.Error(w, "Node not found", http.StatusNotFound)
		return
	}

	// Save configuration to disk using our persistence instance
	if err := persistence.SaveNodesConfigAllowEmpty(pveToSave, pbsToSave, pmgToSave); err != nil {
		log.Error().Err(err).Msg("Failed to save nodes configuration")
		http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
		return
	}
	config.Mu.Lock()
	cfg.PVEInstances, cfg.PBSInstances, cfg.PMGInstances = pveToSave, pbsToSave, pmgToSave
	config.Mu.Unlock()

	// Immediately trigger discovery scan BEFORE reloading monitor
	// Capture node type for cleanup
	var deletedNodeType string = nodeType

	// deletedNodeHost already captured before removal when available

	// Reload monitor with new configuration
	if err := h.reloadMonitor(r.Context()); err != nil {
		log.Error().Err(err).Msg("Failed to reload monitor")
		http.Error(w, "Configuration saved but failed to apply changes", http.StatusInternalServerError)
		return
	}

	// Broadcast node deletion to refresh the frontend
	if h.wsHub != nil {
		// Send a node_deleted message to trigger a refresh of the nodes list
		h.wsHub.BroadcastMessageToTenant(apicontext.OrgID(r.Context()), websocket.Message{
			Type: "node_deleted",
			Data: map[string]interface{}{
				"nodeType": nodeType,
			},
			Timestamp: time.Now().Format(time.RFC3339),
		})
		log.Info().Msg("Broadcasted node deletion event")

		// Trigger a full discovery scan in the background to update the discovery cache
		// This ensures the next time discovery modal is opened, it shows fresh results
		go func() {
			// Short delay to let the monitor stabilize
			time.Sleep(500 * time.Millisecond)

			// Trigger full discovery refresh
			if h.getMonitor(r.Context()) != nil && h.getMonitor(r.Context()).GetDiscoveryService() != nil {
				h.getMonitor(r.Context()).GetDiscoveryService().ForceRefresh()
				log.Info().Msg("Triggered background discovery refresh after node deletion")
			}
		}()
	}

	if deletedNodeType == "pve" && deletedNodeHost != "" {
	}

	h.runtimeDependencies().AuditEvent(apicontext.OrgID(r.Context()), "node_deleted", h.runtimeDependencies().AuthUsername(h.getConfig(r.Context()), r), h.runtimeDependencies().ClientIP(r), r.URL.Path, true,
		fmt.Sprintf("Deleted %s node %s", nodeType, nodeID))

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "success"})
}

// HandleRefreshClusterNodes re-detects cluster membership and updates endpoints
// This handles the case where nodes are added to a Proxmox cluster after initial configuration

func (h *ConfigHandlers) handleRefreshClusterNodes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if ctx.Err() != nil {
		return
	}
	// Prevent modifications in mock mode
	if mock.IsMockEnabled() {
		http.Error(w, "Cannot refresh cluster in mock mode", http.StatusForbidden)
		return
	}

	// Path format: /api/config/nodes/{id}/refresh-cluster
	path := strings.TrimPrefix(r.URL.Path, "/api/config/nodes/")
	path = strings.TrimSuffix(path, "/refresh-cluster")
	nodeID := path

	if nodeID == "" {
		http.Error(w, "Node ID required", http.StatusBadRequest)
		return
	}

	cfg, persistence, _ := h.getContextState(ctx)
	if cfg == nil || persistence == nil {
		http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
		return
	}
	config.Mu.RLock()
	nodeType, index, err := resolveNodeID(cfg, nodeID)
	var original config.PVEInstance
	found := err == nil && nodeType == "pve" && index >= 0 && index < len(cfg.PVEInstances)
	if found {
		original = cfg.PVEInstances[index].DeepCopy()
	}
	config.Mu.RUnlock()
	if err != nil {
		if errors.Is(err, errNodeIDNotFound) {
			http.Error(w, "Node not found", http.StatusNotFound)
		} else {
			http.Error(w, "Invalid node ID", http.StatusBadRequest)
		}
		return
	}

	// Only PVE nodes can have clusters
	if nodeType != "pve" {
		http.Error(w, "Only PVE nodes can be cluster members", http.StatusBadRequest)
		return
	}

	if !found {
		http.Error(w, "Node not found", http.StatusNotFound)
		return
	}

	if refuseTenantOutboundDestination(w, r, original.Host) {
		return
	}

	// Create client config for cluster detection. The saved address keeps the
	// endpoint pin polling enforces for it.
	clientConfig := config.CreateProxmoxConfig(&original)
	clientConfig.DialContext = savedConnectionDialContext(ctx, original.OutboundPolicy)
	fingerprint, err := monitoring.PVEEndpointFingerprint(original, clientConfig.Host, cfg.Discovery)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	clientConfig.Fingerprint = fingerprint

	// Force cluster re-detection (ignore existing endpoints)
	isCluster, clusterName, clusterEndpoints := h.detectPVEClusterContext(ctx, clientConfig, original.Name, clusterEndpointsWithSavedTrust(original, cfg.Discovery))
	if ctx.Err() != nil {
		return
	}

	if !isCluster {
		http.Error(w, "Node is not part of a cluster", http.StatusBadRequest)
		return
	}

	if len(clusterEndpoints) == 0 {
		http.Error(w, "Could not detect cluster nodes", http.StatusInternalServerError)
		return
	}

	// Discovery is read-only. Do not stage a whole-file save until we have the
	// same-config write turn and can read changes the previous writer applied.
	release, err := h.acquireNodeEdit(ctx, persistence.DataDir())
	if err != nil {
		return
	}
	defer release()
	if ctx.Err() != nil {
		return
	}
	if mock.IsMockEnabled() {
		http.Error(w, "Cannot refresh cluster in mock mode", http.StatusForbidden)
		return
	}

	currentConfig, currentPersistence, _ := h.getContextState(ctx)
	if currentConfig == nil || currentPersistence == nil || currentPersistence.DataDir() != persistence.DataDir() {
		http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
		return
	}
	cfg, persistence = currentConfig, currentPersistence
	config.Mu.RLock()
	nodeType, index, err = resolveNodeID(cfg, nodeID)
	if err != nil || nodeType != "pve" || index < 0 || index >= len(cfg.PVEInstances) ||
		!sameClusterDiscoveryInput(&cfg.PVEInstances[index], original, clientConfig) {
		config.Mu.RUnlock()
		http.Error(w, "Node was removed or changed during cluster refresh", http.StatusConflict)
		return
	}
	pending := make([]config.PVEInstance, len(cfg.PVEInstances))
	for i := range cfg.PVEInstances {
		pending[i] = cfg.PVEInstances[i].DeepCopy()
	}
	pbs, pmg := cfg.PBSInstances, cfg.PMGInstances
	config.Mu.RUnlock()

	pve := &pending[index]
	oldEndpointCount := len(pve.ClusterEndpoints)
	newEndpointCount := len(clusterEndpoints)

	// Update cluster info
	pve.IsCluster = true
	if clusterName != "" && !strings.EqualFold(clusterName, "unknown cluster") {
		pve.ClusterName = clusterName
	}
	pve.ClusterEndpoints = mergeDiscoveredClusterEndpointConfiguration(pve.ClusterEndpoints, clusterEndpoints)

	if normalized, changed := config.ConsolidatePVEInstances(pending); changed {
		pending = normalized
	}
	config.EnsurePVEClusterNodeIdentities(pending)
	// This is the last cancellation check before admitting the save. Once
	// admitted, finish persistence and apply even if the caller disconnects.
	if ctx.Err() != nil {
		return
	}
	if err := persistence.SaveNodesConfig(pending, pbs, pmg); err != nil {
		log.Error().Err(err).Msg("Failed to save nodes configuration after cluster refresh")
		http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
		return
	}
	config.Mu.Lock()
	cfg.PVEInstances = pending
	config.Mu.Unlock()

	log.Info().
		Str("instance", pve.Name).
		Str("cluster", pve.ClusterName).
		Int("old_endpoints", oldEndpointCount).
		Int("new_endpoints", newEndpointCount).
		Msg("Refreshed cluster membership")

	// A saved change and a completed runtime reload are different outcomes.
	reloadErr := h.reloadMonitor(r.Context())
	if reloadErr != nil {
		log.Error().Err(reloadErr).Msg("Failed to reload monitor after cluster refresh")
	}

	// The saved inventory changed even when monitoring could not reload it.
	if h.wsHub != nil {
		h.wsHub.BroadcastMessageToTenant(apicontext.OrgID(r.Context()), websocket.Message{
			Type: "nodes_updated",
			Data: map[string]interface{}{
				"nodeType": "pve",
				"action":   "cluster_refresh",
			},
			Timestamp: time.Now().Format(time.RFC3339),
		})
	}

	if reloadErr != nil {
		http.Error(w, "Cluster configuration saved, but monitoring could not apply it. Read the saved connection before retrying.", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":       "success",
		"clusterName":  pve.ClusterName,
		"oldNodeCount": oldEndpointCount,
		"newNodeCount": newEndpointCount,
		"nodesAdded":   newEndpointCount - oldEndpointCount,
		"clusterNodes": toClusterEndpointResponses(pve.ClusterEndpoints, pve.ClusterNodeIdentities),
	})
}

func sameClusterDiscoveryInput(current *config.PVEInstance, original config.PVEInstance, _ proxmox.ClientConfig) bool {
	return current.Name == original.Name && current.IsCluster == original.IsCluster && current.ClusterName == original.ClusterName &&
		config.SamePVEClient(current, &original) &&
		maps.Equal(current.TLSFingerprintOverrides, original.TLSFingerprintOverrides) &&
		slices.EqualFunc(current.ClusterEndpoints, original.ClusterEndpoints, func(a, b config.ClusterEndpoint) bool {
			// Ordinary polling may update reachability while discovery is
			// running. Only membership, saved destinations and trust matter
			// to reusing the result. Merge it into the current inventory.
			return a.NodeID == b.NodeID && a.NodeIdentity == b.NodeIdentity && a.NativeNodeID == b.NativeNodeID &&
				a.NodeName == b.NodeName && a.Host == b.Host && a.IP == b.IP && a.IPOverride == b.IPOverride &&
				a.GuestURL == b.GuestURL && a.Fingerprint == b.Fingerprint
		})
}

// HandleTestNodeConfig tests a node connection from provided configuration

func (h *ConfigHandlers) handleTestNodeConfig(w http.ResponseWriter, r *http.Request) {
	// Limit request body to 32KB to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)

	var req NodeConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	req.normalizeTokenAliases()
	if refuseTenantOutboundDestination(w, r, req.Host) {
		return
	}
	dialContext := config.ConnectionDialContext(securityutil.ConnectionOutboundPolicyForContext(r.Context()))

	var testResult map[string]interface{}

	if req.Type == "pve" {
		// Create a temporary client to test connection
		authUser := req.User
		if req.Password != "" && req.TokenName == "" && req.TokenValue == "" {
			authUser = normalizePVEUser(authUser)
			req.User = authUser
		}
		verifySSL := false
		if req.VerifySSL != nil {
			verifySSL = *req.VerifySSL
		}
		clientConfig := proxmox.ClientConfig{
			Host:        req.Host,
			User:        authUser,
			Password:    req.Password,
			TokenName:   req.TokenName,
			TokenValue:  req.TokenValue,
			VerifySSL:   verifySSL,
			Fingerprint: req.Fingerprint,
			DialContext: dialContext,
		}
		client, err := proxmox.NewClient(clientConfig)
		if err != nil {
			testResult = map[string]interface{}{
				"status":  "error",
				"message": sanitizeErrorMessage(err, "create_client"),
			}
		} else {
			// Test connection by getting nodes list
			startTime := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			if nodes, err := client.GetNodes(ctx); err != nil {
				testResult = map[string]interface{}{
					"status":  "error",
					"message": sanitizeErrorMessage(err, "connection"),
				}
			} else {
				latency := time.Since(startTime).Milliseconds()
				testResult = map[string]interface{}{
					"status":  "success",
					"message": fmt.Sprintf("Connected to PVE cluster with %d nodes", len(nodes)),
					"latency": latency,
				}
			}
		}
	} else if req.Type == "pbs" {
		testResult = testProxmoxBackupConnection(req, dialContext)
	} else if req.Type == "pmg" {
		testResult = testProxmoxMailGatewayConnection(req, dialContext)
	} else {
		http.Error(w, "Invalid node type", http.StatusBadRequest)
		return
	}

	// Return appropriate HTTP status based on test result
	w.Header().Set("Content-Type", "application/json")
	if testResult["status"] == "error" {
		w.WriteHeader(http.StatusBadRequest)
	}
	json.NewEncoder(w).Encode(testResult)
}

// nodeConnectionTestTLSOptions overrides only the temporary probe's TLS policy.
// Pointers distinguish omitted settings from explicitly disabling verification
// or clearing a saved fingerprint. Credentials remain server-side.
type nodeConnectionTestTLSOptions struct {
	VerifySSL   *bool   `json:"verifySSL"`
	Fingerprint *string `json:"fingerprint"`
	Endpoint    string  `json:"endpoint,omitempty"`
}

func (o nodeConnectionTestTLSOptions) apply(verifySSL bool, fingerprint string) (bool, string) {
	if o.VerifySSL != nil {
		verifySSL = *o.VerifySSL
	}
	if o.Fingerprint != nil {
		fingerprint = *o.Fingerprint
	}
	return verifySSL, fingerprint
}

// HandleTestNode tests saved credentials with optional, non-persistent TLS edits.

func (h *ConfigHandlers) handleTestNode(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/config/nodes/")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[1] != "test" {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	nodeID := parts[0]

	nodeType, index, err := resolveNodeID(h.getConfig(r.Context()), nodeID)
	if err != nil {
		if errors.Is(err, errNodeIDNotFound) {
			http.Error(w, "Node not found", http.StatusNotFound)
		} else {
			http.Error(w, "Invalid node ID", http.StatusBadRequest)
		}
		return
	}

	var tlsOptions nodeConnectionTestTLSOptions
	if r.Body != nil {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&tlsOptions); err != nil {
			if !errors.Is(err, io.EOF) {
				http.Error(w, "Invalid request body", http.StatusBadRequest)
				return
			}
		} else if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}
	}

	if nodeType != "pve" && tlsOptions.Endpoint != "" {
		http.Error(w, "Endpoint selection is only supported for PVE", http.StatusBadRequest)
		return
	}

	// Find the node to test
	var testResult map[string]interface{}

	if nodeType == "pve" && index < len(h.getConfig(r.Context()).PVEInstances) {
		pve := h.getConfig(r.Context()).PVEInstances[index].DeepCopy()
		endpoint, fingerprint, trustErr := pveConnectionTestTrust(pve, tlsOptions, h.getConfig(r.Context()).Discovery)
		if trustErr != nil {
			http.Error(w, trustErr.Error(), http.StatusBadRequest)
			return
		}
		if refuseTenantOutboundDestination(w, r, endpoint) {
			return
		}
		verifySSL, _ := tlsOptions.apply(pve.VerifySSL, pve.Fingerprint)

		// Create a temporary client to test connection
		authUser := pve.User
		if pve.TokenName == "" && pve.TokenValue == "" {
			authUser = normalizePVEUser(authUser)
		}
		clientConfig := proxmox.ClientConfig{
			Host:        endpoint,
			User:        authUser,
			Password:    pve.Password,
			TokenName:   pve.TokenName,
			TokenValue:  pve.TokenValue,
			VerifySSL:   verifySSL,
			Fingerprint: fingerprint,
			DialContext: savedConnectionDialContext(r.Context(), pve.OutboundPolicy),
		}
		client, err := proxmox.NewClient(clientConfig)
		if err != nil {
			testResult = map[string]interface{}{
				"status":  "error",
				"message": sanitizeErrorMessage(err, "create_client"),
			}
		} else {
			// Test connection by getting nodes list
			startTime := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			if nodes, err := client.GetNodes(ctx); err != nil {
				testResult = map[string]interface{}{
					"status":  "error",
					"message": sanitizeErrorMessage(err, "connection"),
				}
			} else {
				latency := time.Since(startTime).Milliseconds()
				testResult = map[string]interface{}{
					"status":  "success",
					"message": fmt.Sprintf("Connected to this PVE endpoint (%d nodes reported). Other endpoints and background collection were not tested.", len(nodes)),
					"latency": latency,
				}
			}
		}
	} else if nodeType == "pbs" && index < len(h.getConfig(r.Context()).PBSInstances) {
		pbsInstance := h.getConfig(r.Context()).PBSInstances[index]
		if refuseTenantOutboundDestination(w, r, pbsInstance.Host) {
			return
		}
		verifySSL, fingerprint := tlsOptions.apply(pbsInstance.VerifySSL, pbsInstance.Fingerprint)

		// Create a temporary client to test connection
		clientConfig := pbs.ClientConfig{
			Host:        pbsInstance.Host,
			User:        pbsInstance.User,
			Password:    pbsInstance.Password,
			TokenName:   pbsInstance.TokenName,
			TokenValue:  pbsInstance.TokenValue,
			VerifySSL:   verifySSL,
			Fingerprint: fingerprint,
			DialContext: savedConnectionDialContext(r.Context(), pbsInstance.OutboundPolicy),
		}
		client, err := pbs.NewClient(clientConfig)
		if err != nil {
			testResult = map[string]interface{}{
				"status":  "error",
				"message": sanitizeErrorMessage(err, "create_client"),
			}
		} else {
			// Test connection by getting datastores
			startTime := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			if _, err := client.GetDatastores(ctx); err != nil {
				testResult = map[string]interface{}{
					"status":  "error",
					"message": sanitizeErrorMessage(err, "connection"),
				}
			} else {
				latency := time.Since(startTime).Milliseconds()
				testResult = map[string]interface{}{
					"status":  "success",
					"message": "Connected to PBS",
					"latency": latency,
				}
			}
		}
	} else if nodeType == "pmg" && index < len(h.getConfig(r.Context()).PMGInstances) {
		pmgInstance := h.getConfig(r.Context()).PMGInstances[index]
		if refuseTenantOutboundDestination(w, r, pmgInstance.Host) {
			return
		}

		clientConfig := config.CreatePMGConfig(&pmgInstance)
		clientConfig.DialContext = savedConnectionDialContext(r.Context(), pmgInstance.OutboundPolicy)
		clientConfig.VerifySSL, clientConfig.Fingerprint = tlsOptions.apply(clientConfig.VerifySSL, clientConfig.Fingerprint)
		if pmgInstance.Password != "" && pmgInstance.TokenName == "" && pmgInstance.TokenValue == "" {
			if clientConfig.User != "" && !strings.Contains(clientConfig.User, "@") {
				clientConfig.User = clientConfig.User + "@pmg"
			}
		}

		client, err := pmg.NewClient(clientConfig)
		if err != nil {
			testResult = map[string]interface{}{
				"status":  "error",
				"message": sanitizeErrorMessage(err, "create_client"),
			}
		} else {
			startTime := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			if version, err := client.GetVersion(ctx); err != nil {
				testResult = map[string]interface{}{
					"status":  "error",
					"message": sanitizeErrorMessage(err, "connection"),
				}
			} else {
				latency := time.Since(startTime).Milliseconds()
				versionLabel := ""
				if version != nil && strings.TrimSpace(version.Version) != "" {
					versionLabel = strings.TrimSpace(version.Version)
					if strings.TrimSpace(version.Release) != "" {
						versionLabel = versionLabel + "-" + strings.TrimSpace(version.Release)
					}
				}

				message := "Connected to PMG instance"
				if versionLabel != "" {
					message = fmt.Sprintf("Connected to PMG instance (version %s)", versionLabel)
				}

				testResult = map[string]interface{}{
					"status":  "success",
					"message": message,
					"latency": latency,
				}

				if version != nil {
					if version.Version != "" {
						testResult["version"] = strings.TrimSpace(version.Version)
					}
					if version.Release != "" {
						testResult["release"] = strings.TrimSpace(version.Release)
					}
				}
			}
		}
	} else {
		testResult = map[string]interface{}{
			"status":  "error",
			"message": "Node not found",
		}
	}

	// Return appropriate HTTP status based on test result
	w.Header().Set("Content-Type", "application/json")
	if testResult["status"] == "error" {
		w.WriteHeader(http.StatusBadRequest)
	}
	json.NewEncoder(w).Encode(testResult)
}

// testProxmoxPlatformConnection runs the shared PBS/PMG node connection
// probe: build a client from the request credentials, exercise one read
// endpoint with a 10s timeout, and report latency. connect returns the
// platform-specific probe call.
func testProxmoxPlatformConnection(req NodeConfigRequest, successMsg string, connect func(verifySSL bool) (func(context.Context) error, error)) map[string]interface{} {
	verifySSL := false
	if req.VerifySSL != nil {
		verifySSL = *req.VerifySSL
	}
	probe, err := connect(verifySSL)
	if err != nil {
		return map[string]interface{}{
			"status":  "error",
			"message": sanitizeErrorMessage(err, "create_client"),
		}
	}

	startTime := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := probe(ctx); err != nil {
		return map[string]interface{}{
			"status":  "error",
			"message": sanitizeErrorMessage(err, "connection"),
		}
	}
	latency := time.Since(startTime).Milliseconds()
	return map[string]interface{}{
		"status":  "success",
		"message": successMsg,
		"latency": latency,
	}
}

func testProxmoxBackupConnection(req NodeConfigRequest, dialContext tlsutil.DialContextFunc) map[string]interface{} {
	return testProxmoxPlatformConnection(req, "Connected to PBS instance", func(verifySSL bool) (func(context.Context) error, error) {
		client, err := pbs.NewClient(pbs.ClientConfig{
			Host:        req.Host,
			User:        req.User,
			Password:    req.Password,
			TokenName:   req.TokenName,
			TokenValue:  req.TokenValue,
			VerifySSL:   verifySSL,
			Fingerprint: req.Fingerprint,
			DialContext: dialContext,
		})
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) error {
			_, err := client.GetDatastores(ctx)
			return err
		}, nil
	})
}

func testProxmoxMailGatewayConnection(req NodeConfigRequest, dialContext tlsutil.DialContextFunc) map[string]interface{} {
	return testProxmoxPlatformConnection(req, "Connected to PMG instance", func(verifySSL bool) (func(context.Context) error, error) {
		client, err := pmg.NewClient(pmg.ClientConfig{
			Host:        req.Host,
			User:        req.User,
			Password:    req.Password,
			TokenName:   req.TokenName,
			TokenValue:  req.TokenValue,
			VerifySSL:   verifySSL,
			Fingerprint: req.Fingerprint,
			DialContext: dialContext,
		})
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) error {
			_, err := client.GetVersion(ctx)
			return err
		}, nil
	})
}
