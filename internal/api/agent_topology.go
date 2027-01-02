package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

const defaultTopologyConsentLookupTimeout = 250 * time.Millisecond

var (
	topologyConsentLookupSlots = make(chan struct{}, 8)
	topologyPostWriteSlots     = make(chan struct{}, 8)
)

func sampleTopologyConsentDetailedBounded(ctx context.Context, timeout time.Duration, detailed func() (uint64, bool, bool), simple func() (uint64, bool)) (uint64, bool, bool, bool) {
	if detailed == nil {
		gen, enabled, timedOut := sampleTopologyConsentBounded(ctx, timeout, simple)
		return gen, enabled, false, timedOut
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return 0, false, false, true
	}
	select {
	case topologyConsentLookupSlots <- struct{}{}:
	default:
		return 0, false, false, true
	}
	type result struct {
		gen           uint64
		enabled       bool
		indeterminate bool
	}
	ch := make(chan result, 1)
	go func() {
		defer func() { <-topologyConsentLookupSlots }()
		gen, enabled, indet := detailed()
		ch <- result{gen: gen, enabled: enabled, indeterminate: indet}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res.gen, res.enabled, res.indeterminate, false
	case <-ctx.Done():
		return 0, false, false, true
	case <-timer.C:
		return 0, false, false, true
	}
}

func sampleTopologyConsentBounded(ctx context.Context, timeout time.Duration, sampler func() (uint64, bool)) (gen uint64, enabled bool, timedOut bool) {
	if sampler == nil || ctx.Err() != nil {
		return 0, false, false
	}
	if timeout <= 0 {
		timeout = defaultTopologyConsentLookupTimeout
	}
	lookupCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	select {
	case topologyConsentLookupSlots <- struct{}{}:
	case <-lookupCtx.Done():
		return 0, false, ctx.Err() == nil
	}

	type sampleResult struct {
		gen     uint64
		enabled bool
	}
	ch := make(chan sampleResult, 1)
	go func() {
		defer func() { <-topologyConsentLookupSlots }()
		g, en := sampler()
		ch <- sampleResult{gen: g, enabled: en}
	}()

	select {
	case <-lookupCtx.Done():
		return 0, false, ctx.Err() == nil
	case res := <-ch:
		return res.gen, res.enabled, false
	}
}

const maxAgentTopologyResponseBytes = 4 << 20

// HandleTopology serves GET /api/agent/topology, returning Pulse's live
// infrastructure topology and verified service dependencies for the
// authenticated organization.
func (h *AgentContextHandler) HandleTopology(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAgentContextError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if h.resources == nil {
		writeAgentContextError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	now := time.Now().UTC()
	opts, parseErr := parseAgentTopologyOptions(r, now)
	if parseErr != "" {
		writeAgentContextError(w, http.StatusBadRequest, parseErr)
		return
	}

	orgID := GetOrgID(r.Context())
	registry, provenance, err := h.resources.buildRegistryWithProvenance(orgID)
	if err != nil {
		writeAgentContextError(w, http.StatusInternalServerError, sanitizeErrorForClient(err, "Internal server error"))
		return
	}

	resources := unified.AttachResourceHealth(
		registry.ListForPresentation(),
		unified.BindResourceHealthAlertOwners(h.resources.resourceHealthAlerts(orgID), registry),
		now,
	)
	snapshot, ok := unified.BuildTopology(resources, opts)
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
		writeJSONError(w, http.StatusRequestEntityTooLarge, "topology_response_too_large", "Topology response exceeds the maximum size. Use limit, summaryOnly=true, or a narrower filter.")
		return
	}

	liveEligible := provenance.LiveTelemetryEligible()
	shouldSampleConsent := (h.topologyReadObserver != nil || h.topologyReadObserverWithConsentGen != nil) &&
		liveEligible &&
		(h.topologyFastEligibilityChecker == nil || h.topologyFastEligibilityChecker(r)) &&
		(h.topologyFastConsentChecker == nil || h.topologyFastConsentChecker())
	var (
		consentGenBefore       uint64
		consentTimedOut        bool
		consentIndeterminate   bool
		apiTokensGenBefore     = config.APITokensGeneration()
		orgMembershipGenBefore = config.OrgMembershipGeneration()
	)
	consentedBefore := true
	if shouldSampleConsent && (h.topologyConsentSamplerDetailed != nil || h.topologyConsentSampler != nil) {
		consentGenBefore, consentedBefore, consentIndeterminate, consentTimedOut = sampleTopologyConsentDetailedBounded(
			r.Context(), defaultTopologyConsentLookupTimeout, h.topologyConsentSamplerDetailed, h.topologyConsentSampler,
		)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	n, writeErr := w.Write(buf.Bytes())
	if writeErr == nil && n == buf.Len() && r.Context().Err() == nil && (h.topologyReadObserver != nil || h.topologyReadObserverWithConsentGen != nil) {
		completedAt := time.Now().UTC()
		if consentTimedOut || consentIndeterminate {
			// Pre-write consent was never affirmatively established (disk
			// system.json may already hold an opt-out or an import fence is
			// active); omit the read without persisting any loss watermark.
			return
		}
		if !shouldSampleConsent || !consentedBefore {
			// Fast path: request is already known ineligible or unconsented.
			return
		}
		if h.topologyFastConsentChecker != nil && !h.topologyFastConsentChecker() {
			// Consent was revoked in memory while writing the response body;
			// discard without queuing a marker or loss watermark.
			return
		}
		var (
			needsOrgMembershipCheck bool
			completionToken         *config.APITokenRecord
			completionOrgID         string
			tokenLockContended      bool
			deferredTokenReq        *http.Request
		)
		if h.topologyCompletionTokenFastChecker != nil {
			fastRes := h.topologyCompletionTokenFastChecker(r, completedAt)
			if fastRes.lockContended {
				tokenLockContended = true
				deferredTokenReq = fastRes.deferredReq
			} else {
				if !fastRes.eligible {
					return
				}
				needsOrgMembershipCheck = fastRes.needsOrgMembershipCheck
				completionToken = fastRes.cloned
				completionOrgID = fastRes.orgID
			}
		} else if h.topologyCompletionTokenChecker != nil && !h.topologyCompletionTokenChecker(r, completedAt) {
			// Token expired before response completion; discard without
			// consuming a post-write slot or recording a saturation/timeout loss.
			return
		}
		// Move post-write consent re-verification and disk marker persistence
		// completely off the HTTP response path so tokenResponseWriter (which
		// omits http.Flusher) delivers 200 OK immediately, and use an
		// independently bounded context so client disconnect after w.Write
		// cannot silently drop a completed read.
		select {
		case topologyPostWriteSlots <- struct{}{}:
		default:
			if h.topologyDegradedNotifier != nil {
				h.topologyDegradedNotifier(completedAt, consentGenBefore)
			}
			return
		}
		// Freeze synchronous completion eligibility and surface attribution so
		// the background worker never re-evaluates live token inventories after
		// completion or touches the live *http.Request.
		surface := strings.TrimSpace(r.Header.Get(agentcapabilities.AgentSurfaceHeader))
		cli := surface == agentcapabilities.AgentSurfacePulseCLI
		mcp := surface == agentcapabilities.AgentSurfacePulseMCP
		var snapshotReq *http.Request
		if h.topologyReadObserverWithConsentGen == nil {
			snapshotReq = r.Clone(context.WithoutCancel(r.Context()))
		}
		anonymized := opts.Anonymize
		recordAt := completedAt
		var endPending func()
		if h.topologyPendingBegin != nil {
			resolvedNow, doneFn := h.topologyPendingBegin(completedAt)
			if !resolvedNow.IsZero() {
				recordAt = resolvedNow
			}
			endPending = doneFn
		}
		h.topologyObserverWG.Add(1)
		go func() {
			defer func() {
				if endPending != nil {
					endPending()
				}
				<-topologyPostWriteSlots
				h.topologyObserverWG.Done()
			}()
			consented := true
			if h.topologyFastConsentChecker != nil && !h.topologyFastConsentChecker() {
				return
			}
			if h.topologyConsentSamplerDetailed != nil || h.topologyConsentSampler != nil {
				consentGenAfter, consentedAfter, afterIndeterminate, afterTimedOut := sampleTopologyConsentDetailedBounded(
					context.Background(), defaultTopologyConsentLookupTimeout, h.topologyConsentSamplerDetailed, h.topologyConsentSampler,
				)
				if afterTimedOut || (afterIndeterminate && consentGenBefore == consentGenAfter) {
					if h.topologyDegradedNotifier != nil {
						h.topologyDegradedNotifier(recordAt, consentGenBefore)
					}
					return
				}
				consented = consentedAfter && consentGenBefore == consentGenAfter
			}
			if !consented {
				return
			}
			if tokenLockContended {
				if h.topologyCompletionTokenBoundedChecker == nil || deferredTokenReq == nil {
					if h.topologyDegradedNotifier != nil {
						h.topologyDegradedNotifier(recordAt, consentGenBefore)
					}
					return
				}
				boundedRes, timedOut := h.topologyCompletionTokenBoundedChecker(context.Background(), deferredTokenReq, recordAt)
				if timedOut || boundedRes.lockContended {
					if h.topologyDegradedNotifier != nil {
						h.topologyDegradedNotifier(recordAt, consentGenBefore)
					}
					return
				}
				if !boundedRes.eligible {
					// Because config.Mu or mtm.mu was write-locked across response
					// completion, a post-lock ineligibility (unless caused purely by
					// deterministic token expiry at completion time) cannot distinguish
					// revocation before vs after body acceptance. Account for the
					// uncertainty explicitly instead of silently undercounting.
					if !boundedRes.expiredAtCompletion && h.topologyDegradedNotifier != nil {
						h.topologyDegradedNotifier(recordAt, consentGenBefore)
					}
					return
				}
				// Medium #8: If the API token inventory revision advanced across
				// body completion while deferred lookup waited on locks, a token
				// could have been withdrawn during completion and restored before
				// the worker ran. Mark uncertainty rather than overcounting.
				if config.APITokensGeneration() != apiTokensGenBefore {
					if h.topologyDegradedNotifier != nil {
						h.topologyDegradedNotifier(recordAt, consentGenBefore)
					}
					return
				}
				needsOrgMembershipCheck = boundedRes.needsOrgMembershipCheck
				completionToken = boundedRes.cloned
				completionOrgID = boundedRes.orgID
			}
			if needsOrgMembershipCheck && h.topologyOrgMembershipBoundedChecker != nil {
				allowed, indeterminate, timedOut := h.topologyOrgMembershipBoundedChecker(context.Background(), completionToken, completionOrgID)
				if timedOut || indeterminate || !allowed || config.OrgMembershipGeneration() != orgMembershipGenBefore {
					// Owner membership verification runs asynchronously after
					// response completion. A post-completion denial OR an org
					// membership revision change spanning completion cannot prove
					// exact completion-time authority (withdraw-then-restore).
					// Mark the day degraded instead of under- or overcounting.
					if h.topologyDegradedNotifier != nil {
						h.topologyDegradedNotifier(recordAt, consentGenBefore)
					}
					return
				}
			}
			if h.topologyReadObserverWithConsentGen != nil {
				h.topologyReadObserverWithConsentGen(recordAt, cli, mcp, anonymized, consentGenBefore)
			} else if h.topologyReadObserver != nil {
				h.topologyReadObserver(snapshotReq, recordAt, true, anonymized, liveEligible)
			}
		}()
	}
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
