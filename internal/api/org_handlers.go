package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

const (
	orgRequestBodyLimit          = 64 * 1024
	licenseFeatureMultiTenantKey = "multi_tenant"
)

// maxOwnedOrganizations bounds the organizations one user below instance
// administrator may own. An organization is not just its org.json: it gets a
// monitor with its own alert manager, notification manager and stores,
// started when it is first used and again by the report scheduler after every
// restart. Without a bound, any signed-in user could exhaust the server's
// memory with small requests, and the saved organizations would exhaust it
// again on every start.
const maxOwnedOrganizations = 20

// orgOwnershipMu serializes counting a user's organizations and saving the
// one that adds to them, so parallel requests cannot pass the limit together.
var orgOwnershipMu sync.Mutex

var organizationIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

var supportedOrganizationShareResourceTypes = map[string]struct{}{
	"agent":                         {},
	"node":                          {},
	"docker-host":                   {},
	"k8s-cluster":                   {},
	"k8s-node":                      {},
	"truenas":                       {},
	"vm":                            {},
	"system-container":              {},
	"app-container":                 {},
	"oci-container":                 {},
	"pod":                           {},
	"jail":                          {},
	"docker-service":                {},
	"docker-image":                  {},
	"docker-volume":                 {},
	"docker-network":                {},
	"docker-task":                   {},
	"docker-swarm-node":             {},
	"docker-secret":                 {},
	"docker-config":                 {},
	"k8s-deployment":                {},
	"k8s-replicaset":                {},
	"k8s-service":                   {},
	"k8s-namespace":                 {},
	"k8s-statefulset":               {},
	"k8s-daemonset":                 {},
	"k8s-job":                       {},
	"k8s-cronjob":                   {},
	"k8s-ingress":                   {},
	"k8s-endpoint-slice":            {},
	"k8s-network-policy":            {},
	"k8s-persistent-volume":         {},
	"k8s-persistent-volume-claim":   {},
	"k8s-storage-class":             {},
	"k8s-configmap":                 {},
	"k8s-secret":                    {},
	"k8s-serviceaccount":            {},
	"k8s-role":                      {},
	"k8s-cluster-role":              {},
	"k8s-role-binding":              {},
	"k8s-cluster-role-binding":      {},
	"k8s-resource-quota":            {},
	"k8s-limit-range":               {},
	"k8s-pod-disruption-budget":     {},
	"k8s-horizontal-pod-autoscaler": {},
	"k8s-event":                     {},
	"storage":                       {},
	"datastore":                     {},
	"pool":                          {},
	"dataset":                       {},
	"pbs":                           {},
	"pmg":                           {},
	"physical_disk":                 {},
	"network-share":                 {},
	"ceph":                          {},
	"view":                          {},
}

type OrgHandlers struct {
	persistence  *config.MultiTenantPersistence
	mtMonitor    *monitoring.MultiTenantMonitor
	rbacProvider *TenantRBACProvider
	onDelete     func(ctx context.Context, orgID string) error
	hostedMode   bool
	accessPolicy *DefaultAuthorizationChecker
	// Stop writers while their storage and encryption key still exist.
	stopTenantServices func(context.Context, string) error
	// revokeCredentials withdraws the credentials bound to an org ID.
	revokeCredentials func(orgID string) error
}

func NewOrgHandlers(
	persistence *config.MultiTenantPersistence,
	mtMonitor *monitoring.MultiTenantMonitor,
	rbacProvider ...*TenantRBACProvider,
) *OrgHandlers {
	var provider *TenantRBACProvider
	if len(rbacProvider) > 0 {
		provider = rbacProvider[0]
	}

	return &OrgHandlers{
		persistence:  persistence,
		mtMonitor:    mtMonitor,
		rbacProvider: provider,
	}
}

// SetCredentialRevoker configures an optional callback that withdraws the
// credentials bound to an org ID. It runs before an org's data is removed and
// before a free ID is claimed by a new org, and an error aborts either:
// credentials are matched to an org by ID alone and must not pass from one
// holder of an ID to the next.
func (h *OrgHandlers) SetCredentialRevoker(callback func(orgID string) error) {
	if h == nil {
		return
	}
	h.revokeCredentials = callback
}

// SetOnDelete configures an optional callback invoked after org deletion.
func (h *OrgHandlers) SetOnDelete(callback func(ctx context.Context, orgID string) error) {
	if h == nil {
		return
	}
	h.onDelete = callback
}

// SetHostedMode controls whether organization routes should follow hosted
// subscription gating instead of the self-hosted multi-tenant feature gate.
func (h *OrgHandlers) SetHostedMode(enabled bool) {
	if h == nil {
		return
	}
	h.hostedMode = enabled
}

// SetAccessPolicy installs the organization access policy shared with tenant
// selection, so the organization routes decide default-organization access the
// same way.
func (h *OrgHandlers) SetAccessPolicy(policy *DefaultAuthorizationChecker) {
	if h == nil {
		return
	}
	h.accessPolicy = policy
}

// organizationResponse is the list/detail wire projection, not the saved
// organization. Pending invitations have a narrower audience than membership.
type organizationResponse struct {
	ID                  string                          `json:"id"`
	DisplayName         string                          `json:"displayName"`
	Status              models.OrgStatus                `json:"status,omitempty"`
	CreatedAt           time.Time                       `json:"createdAt"`
	OwnerUserID         string                          `json:"ownerUserId,omitempty"`
	OwnerEmail          string                          `json:"ownerEmail,omitempty"`
	Members             []models.OrganizationMember     `json:"members,omitempty"`
	PendingInvitations  []models.OrganizationInvitation `json:"pendingInvitations,omitempty"`
	SharedResources     []models.OrganizationShare      `json:"sharedResources,omitempty"`
	SuspendedAt         *time.Time                      `json:"suspendedAt,omitempty"`
	SuspendReason       string                          `json:"suspendReason,omitempty"`
	DeletionRequestedAt *time.Time                      `json:"deletionRequestedAt,omitempty"`
	RetentionDays       int                             `json:"retentionDays,omitempty"`
	EncryptionKeyID     string                          `json:"encryptionKeyId,omitempty"`
	CanManageMembers    bool                            `json:"canManageMembers,omitempty"`
}

func projectOrganization(org *models.Organization) organizationResponse {
	return organizationResponse{
		ID:                  org.ID,
		DisplayName:         org.DisplayName,
		Status:              org.Status,
		CreatedAt:           org.CreatedAt,
		OwnerUserID:         org.OwnerUserID,
		OwnerEmail:          org.OwnerEmail,
		Members:             org.Members,
		SharedResources:     org.SharedResources,
		SuspendedAt:         org.SuspendedAt,
		SuspendReason:       org.SuspendReason,
		DeletionRequestedAt: org.DeletionRequestedAt,
		RetentionDays:       org.RetentionDays,
		EncryptionKeyID:     org.EncryptionKeyID,
	}
}

type createOrganizationRequest struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

type updateOrganizationRequest struct {
	DisplayName string `json:"displayName"`
}

type inviteMemberRequest struct {
	UserID string                  `json:"userId"`
	Role   models.OrganizationRole `json:"role"`
}

type organizationAccessMutationResponse struct {
	Kind       string                         `json:"kind"`
	Member     *models.OrganizationMember     `json:"member,omitempty"`
	Invitation *models.OrganizationInvitation `json:"invitation,omitempty"`
}

type organizationUserInvitationResponse struct {
	models.OrganizationInvitation
	OrgID          string `json:"orgId"`
	OrgDisplayName string `json:"orgDisplayName"`
}

type createShareRequest struct {
	TargetOrgID  string                  `json:"targetOrgId"`
	ResourceType string                  `json:"resourceType"`
	ResourceID   string                  `json:"resourceId"`
	ResourceName string                  `json:"resourceName"`
	AccessRole   models.OrganizationRole `json:"accessRole"`
}

type incomingOrganizationShare struct {
	models.OrganizationShare
	SourceOrgID   string `json:"sourceOrgId"`
	SourceOrgName string `json:"sourceOrgName"`
}

func (h *OrgHandlers) HandleListOrgs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// A provider client's workspace opens without a subscription, so its users
	// may always read which organizations they belong to. The list names no
	// organization of its own, and the routes that add or change organizations
	// keep the subscription gate.
	providerWorkspaceOpen := h != nil && h.hostedMode && isProviderHostedWorkspaceFromLicensing(hostedRuntimeHomeOrgID())
	if !providerWorkspaceOpen && !h.requireMultiTenantGate(w, r) {
		return
	}
	if h.persistence == nil {
		writeErrorResponse(w, http.StatusServiceUnavailable, "orgs_unavailable", "Organization persistence is not configured", nil)
		return
	}

	orgs, err := h.listReadableOrganizations()
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "list_failed", "Failed to list organizations", nil)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	filtered := make([]organizationResponse, 0, len(orgs))
	for _, org := range orgs {
		if org == nil {
			continue
		}
		normalizeOrganization(org)
		if h.canAccessOrg(r, username, token, org) {
			response := projectOrganization(org)
			// The provider-client directory does not check the subscription;
			// keep that discovery path independent of paid management. Its
			// managers use the gated detail or invitation read instead.
			if !providerWorkspaceOpen && len(org.PendingInvitations) > 0 &&
				h.isOrganizationInvitationManager(r, username, token, org) {
				response.PendingInvitations = org.PendingInvitations
			}
			filtered = append(filtered, response)
		}
	}

	// Clients with no stored selection open the first organization listed,
	// so the organization a request naming none lands in comes first.
	if token == nil && h.accessPolicy != nil {
		if landing := h.accessPolicy.LandingOrgID(r.Context(), username); landing != "" {
			for i, org := range filtered {
				if org.ID == landing {
					copy(filtered[1:i+1], filtered[:i])
					filtered[0] = org
					break
				}
			}
			// A hosted runtime's default organization is a leftover of the
			// shared runtime, not something its customer set up: while it
			// holds nothing, listing it only offers an empty workspace beside
			// theirs. It stays listed once anything was added there.
			if h.hostedMode && landing == hostedRuntimeHomeOrgID() && len(filtered) > 0 && filtered[0].ID == landing && !h.defaultOrgHoldsData() {
				kept := filtered[:0]
				for _, org := range filtered {
					if org.ID != "default" {
						kept = append(kept, org)
					}
				}
				filtered = kept
			}
		}
	}

	writeJSON(w, http.StatusOK, filtered)
}

// defaultOrgHoldsData reports whether the default organization has anything
// someone added: a configured connection, an availability target, or any
// resource reported by an agent or a poller. It answers true whenever it
// cannot tell, so an organization holding data is never hidden.
func (h *OrgHandlers) defaultOrgHoldsData() bool {
	if h.mtMonitor == nil || h.persistence == nil {
		return true
	}
	monitor, ok := h.mtMonitor.PeekMonitor("default")
	if !ok || monitor == nil {
		return true
	}
	if cfg := monitor.GetConfig(); cfg == nil || len(cfg.PVEInstances)+len(cfg.PBSInstances)+len(cfg.PMGInstances) > 0 {
		return true
	}
	persistence, err := h.persistence.GetPersistence("default")
	if err != nil {
		return true
	}
	if vmware, err := persistence.LoadVMwareConfig(); err != nil || len(vmware) > 0 {
		return true
	}
	if truenas, err := persistence.LoadTrueNASConfig(); err != nil || len(truenas) > 0 {
		return true
	}
	if targets, err := persistence.LoadAvailabilityTargets(); err != nil || len(targets) > 0 {
		return true
	}
	if monitor.GetUnifiedReadState() == nil {
		return true
	}
	return len(monitor.GetUnifiedResources()) > 0
}

func (h *OrgHandlers) HandleCreateOrg(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}
	if h.persistence == nil {
		writeErrorResponse(w, http.StatusServiceUnavailable, "orgs_unavailable", "Organization persistence is not configured", nil)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if username == "" {
		writeErrorResponse(w, http.StatusUnauthorized, "authentication_required", "Authentication required", nil)
		return
	}

	var req createOrganizationRequest
	if err := decodeAdminJSONObject(w, r, &req, orgRequestBodyLimit); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return
	}

	req.ID = strings.TrimSpace(req.ID)
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	if !isValidOrganizationID(req.ID) {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_id", "Invalid organization ID", nil)
		return
	}
	if req.DisplayName == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_display_name", "Display name is required", nil)
		return
	}
	orgOwnershipMu.Lock()
	defer orgOwnershipMu.Unlock()
	if h.persistence.OrgExists(req.ID) {
		writeErrorResponse(w, http.StatusConflict, "already_exists", "Organization already exists", nil)
		return
	}
	if !h.admitOrganizationOwner(w, r, username) {
		return
	}

	// Credentials still bound to a free ID belong to an organization that no
	// longer exists (deleted before deletion revoked them, or removed outside
	// the API). They must not carry over to this one.
	if h.revokeCredentials != nil {
		if err := h.revokeCredentials(req.ID); err != nil {
			log.Error().Err(err).Str("org_id", req.ID).Msg("Failed to revoke credentials left bound to organization ID; not creating it")
			writeErrorResponse(w, http.StatusInternalServerError, "create_failed", "Failed to create organization", nil)
			return
		}
	}

	now := time.Now().UTC()
	org := &models.Organization{
		ID:          req.ID,
		DisplayName: req.DisplayName,
		CreatedAt:   now,
		OwnerUserID: username,
		Members: []models.OrganizationMember{
			{
				UserID:  username,
				Role:    models.OrgRoleOwner,
				AddedAt: now,
				AddedBy: username,
			},
		},
	}

	if err := h.saveOrganization(org); err != nil {
		writeOrganizationSaveError(w, err, "create_failed", "Failed to create organization")
		return
	}

	writeJSON(w, http.StatusCreated, org)
}

// listReadableOrganizations lists every organization whose metadata can be
// read. The lists it serves only show a user what they belong to, so one
// damaged organization must not hide all the others from everyone. It is not
// for decisions that need every organization, such as the ownership limit.
func (h *OrgHandlers) listReadableOrganizations() ([]*models.Organization, error) {
	orgIDs, err := h.persistence.ListOrganizationIDs()
	if err != nil {
		return nil, err
	}
	orgs := make([]*models.Organization, 0, len(orgIDs))
	for _, orgID := range orgIDs {
		org, err := h.persistence.LoadOrganization(orgID)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			log.Error().Err(err).Str("org_id", orgID).Msg("Left an organization out of the list because its org.json cannot be read")
			continue
		}
		orgs = append(orgs, org)
	}
	return orgs, nil
}

// admitOrganizationOwner reports whether owner may own one more organization,
// and writes the refusal when not. The limit binds users below instance
// administrator in what they create and what they hand to each other;
// instance administrators set up the organizations of a multi-organization
// instance and may create, receive and hand over any number. The caller holds
// orgOwnershipMu until the organization is saved.
func (h *OrgHandlers) admitOrganizationOwner(w http.ResponseWriter, r *http.Request, owner string) bool {
	if h.accessPolicy != nil && h.accessPolicy.instanceAdmin != nil {
		if h.accessPolicy.instanceAdmin(r.Context(), auth.GetUser(r.Context())) || h.accessPolicy.instanceAdmin(r.Context(), owner) {
			return true
		}
	}
	orgs, err := h.persistence.ListOrganizations()
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "list_failed", "Failed to list organizations", nil)
		return false
	}
	owned := 0
	for _, org := range orgs {
		if org != nil && org.IsOwnerUserID(owner) {
			owned++
		}
	}
	if owned >= maxOwnedOrganizations {
		writeErrorResponse(w, http.StatusConflict, "organization_limit_reached", fmt.Sprintf("A user can own at most %d organizations", maxOwnedOrganizations), nil)
		return false
	}
	return true
}

func (h *OrgHandlers) HandleGetOrg(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	org, err := h.loadOrganization(orgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if !h.canAccessOrg(r, username, token, org) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "User is not a member of the organization", nil)
		return
	}

	response := projectOrganization(org)
	// Only detail advertises the default workspace's out-of-membership
	// instance-admin capability, even when there are no invitations.
	if (org.ID == "default" || len(org.PendingInvitations) > 0) &&
		h.isOrganizationInvitationManager(r, username, token, org) {
		response.PendingInvitations = org.PendingInvitations
		response.CanManageMembers = org.ID == "default"
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *OrgHandlers) HandleUpdateOrg(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	if orgID == "default" {
		writeErrorResponse(w, http.StatusBadRequest, "default_org_immutable", "Default organization cannot be updated", nil)
		return
	}

	org, err := h.loadOrganization(orgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if !org.CanUserIDManage(username) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "Admin role required for this organization", nil)
		return
	}

	var req updateOrganizationRequest
	if err := decodeAdminJSONObject(w, r, &req, orgRequestBodyLimit); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return
	}

	req.DisplayName = strings.TrimSpace(req.DisplayName)
	if req.DisplayName == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_display_name", "Display name is required", nil)
		return
	}

	org.DisplayName = req.DisplayName
	if err := h.saveOrganization(org); err != nil {
		writeOrganizationSaveError(w, err, "update_failed", "Failed to update organization")
		return
	}

	writeJSON(w, http.StatusOK, org)
}

func (h *OrgHandlers) HandleDeleteOrg(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	if orgID == "default" {
		writeErrorResponse(w, http.StatusBadRequest, "default_org_immutable", "Default organization cannot be deleted", nil)
		return
	}

	org, err := h.loadOrganization(orgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if !org.CanUserIDManage(username) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "Admin role required for this organization", nil)
		return
	}
	// SuspendedAt outlasts the status when the administrator schedules a
	// suspended organization for deletion.
	if models.NormalizeOrgStatus(org.Status) == models.OrgStatusSuspended || org.SuspendedAt != nil {
		writeOrgSuspensionHolds(w)
		return
	}

	if h.mtMonitor != nil {
		if err := h.mtMonitor.BeginTenantDeletion(orgID); err != nil {
			log.Error().Err(err).Str("org_id", orgID).Msg("Organization shutdown incomplete; retaining data")
			writeErrorResponse(w, http.StatusServiceUnavailable, "tenant_shutdown_incomplete", "Organization monitoring has not shut down cleanly; its data has been retained", nil)
			return
		}
		defer h.mtMonitor.FinishTenantDeletion(orgID)
	}

	if h.revokeCredentials != nil {
		if err := h.revokeCredentials(orgID); err != nil {
			log.Error().Err(err).Str("org_id", orgID).Msg("Failed to revoke organization credentials; retaining data")
			writeErrorResponse(w, http.StatusInternalServerError, "delete_failed", "Failed to delete organization", nil)
			return
		}
	}

	if h.stopTenantServices != nil {
		if err := h.stopTenantServices(r.Context(), orgID); err != nil {
			log.Error().Err(err).Str("org_id", orgID).Msg("Organization service shutdown incomplete, retaining data")
			writeErrorResponse(w, http.StatusServiceUnavailable, "tenant_shutdown_incomplete", "Organization services have not shut down cleanly, so the data has been retained", nil)
			return
		}
	}

	if err := h.persistence.DeleteOrganization(orgID); err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, errOrgNotFound) {
			writeErrorResponse(w, http.StatusNotFound, "not_found", "Organization not found", nil)
			return
		}
		log.Error().Err(err).Str("org_id", orgID).Msg("Failed to delete organization persistence")
		writeErrorResponse(w, http.StatusInternalServerError, "delete_failed", "Failed to delete organization", nil)
		return
	}

	if h.rbacProvider != nil && h.onDelete == nil {
		_ = h.rbacProvider.RemoveTenant(orgID)
	}
	if mgr := GetTenantAuditManager(); mgr != nil {
		mgr.RemoveTenantLogger(orgID)
	}
	if h.onDelete != nil {
		if err := h.onDelete(r.Context(), orgID); err != nil {
			log.Warn().
				Err(err).
				Str("org_id", orgID).
				Msg("Org deletion cleanup callback failed")
		}
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *OrgHandlers) HandleListMembers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	org, err := h.loadOrganization(orgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if !h.canAccessOrg(r, username, token, org) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "User is not a member of the organization", nil)
		return
	}

	writeJSON(w, http.StatusOK, normalizeOrganizationMembers(org.Members))
}

func (h *OrgHandlers) HandleInviteMember(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	if orgID == "default" {
		h.handleAddDefaultOrgMember(w, r)
		return
	}

	org, err := h.loadOrganization(orgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if !org.CanUserIDManage(username) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "Admin role required for this organization", nil)
		return
	}

	var req inviteMemberRequest
	if err := decodeAdminJSONObject(w, r, &req, orgRequestBodyLimit); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return
	}

	req.UserID = strings.TrimSpace(req.UserID)
	if req.UserID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_user", "Member user ID is required", nil)
		return
	}
	if req.Role == "" {
		req.Role = models.OrgRoleViewer
	}
	req.Role = models.NormalizeOrganizationRole(req.Role)
	if !models.IsValidOrganizationRole(req.Role) {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_role", "Role must be owner, admin, editor, or viewer", nil)
		return
	}

	// Owner transfer is allowed only by the current owner.
	if req.Role == models.OrgRoleOwner && username != org.OwnerUserID {
		writeErrorResponse(w, http.StatusForbidden, "owner_required", "Only the organization owner can transfer ownership", nil)
		return
	}
	// The current owner cannot be demoted through member updates.
	if req.UserID == org.OwnerUserID && req.Role != models.OrgRoleOwner {
		writeErrorResponse(w, http.StatusBadRequest, "owner_role_immutable", "Use an ownership transfer to change the owner's role", nil)
		return
	}

	now := time.Now().UTC()
	memberIndex := findOrganizationMemberIndex(org.Members, req.UserID)
	invitationIndex := findOrganizationInvitationIndex(org.PendingInvitations, req.UserID)

	// Ownership transfer: demote old owner to admin and promote target user to owner.
	if req.Role == models.OrgRoleOwner && req.UserID != org.OwnerUserID {
		if memberIndex < 0 {
			writeErrorResponse(w, http.StatusBadRequest, "owner_transfer_requires_member", "Ownership can only be transferred to an existing member", nil)
			return
		}
		if authErr := validateFreshBrowserSession(r, username, "transfer ownership", privilegedBrowserSessionMaxAge); authErr != nil {
			writeErrorResponse(w, authErr.Status, authErr.Code, authErr.Message, nil)
			return
		}
		// A transfer counts against the new owner like a creation, or a
		// user could keep creating organizations and handing them on.
		orgOwnershipMu.Lock()
		defer orgOwnershipMu.Unlock()
		if !h.admitOrganizationOwner(w, r, req.UserID) {
			return
		}
		for i := range org.Members {
			if org.Members[i].UserID == org.OwnerUserID {
				org.Members[i].Role = models.OrgRoleAdmin
				org.Members[i].AddedBy = username
				if org.Members[i].AddedAt.IsZero() {
					org.Members[i].AddedAt = now
				}
				break
			}
		}
		org.OwnerUserID = req.UserID
	}

	if memberIndex >= 0 {
		org.Members[memberIndex].Role = req.Role
		org.Members[memberIndex].AddedBy = username
		if org.Members[memberIndex].AddedAt.IsZero() {
			org.Members[memberIndex].AddedAt = now
		}
		if invitationIndex >= 0 {
			org.PendingInvitations = append(org.PendingInvitations[:invitationIndex], org.PendingInvitations[invitationIndex+1:]...)
		}
	} else {
		if enforceUserLimitForMemberAdd(w, r.Context(), org) {
			return
		}
		invitation := models.OrganizationInvitation{
			UserID:    req.UserID,
			Role:      req.Role,
			InvitedAt: now,
			InvitedBy: username,
		}
		if invitationIndex >= 0 {
			org.PendingInvitations[invitationIndex].Role = req.Role
			org.PendingInvitations[invitationIndex].InvitedBy = username
			if org.PendingInvitations[invitationIndex].InvitedAt.IsZero() {
				org.PendingInvitations[invitationIndex].InvitedAt = now
			}
		} else {
			org.PendingInvitations = append(org.PendingInvitations, invitation)
		}
		if err := h.saveOrganization(org); err != nil {
			writeOrganizationSaveError(w, err, "invite_failed", "Failed to update organization members")
			return
		}

		writeJSON(w, http.StatusAccepted, organizationAccessMutationResponse{
			Kind:       "invitation",
			Invitation: organizationInvitationPointer(org.PendingInvitations, req.UserID),
		})
		return
	}

	if err := h.saveOrganization(org); err != nil {
		writeOrganizationSaveError(w, err, "invite_failed", "Failed to update organization members")
		return
	}

	writeJSON(w, http.StatusOK, organizationAccessMutationResponse{
		Kind:   "member",
		Member: organizationMemberPointer(org.Members, req.UserID),
	})
}

func (h *OrgHandlers) HandleRemoveMember(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	memberUserID := strings.TrimSpace(r.PathValue("userId"))
	if memberUserID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_user", "Member user ID is required", nil)
		return
	}
	if orgID == "default" {
		h.handleRemoveDefaultOrgMember(w, r, memberUserID)
		return
	}

	org, err := h.loadOrganization(orgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if !org.CanUserIDManage(username) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "Admin role required for this organization", nil)
		return
	}
	if memberUserID == org.OwnerUserID {
		writeErrorResponse(w, http.StatusBadRequest, "owner_role_immutable", "Organization owner cannot be removed", nil)
		return
	}

	nextMembers := make([]models.OrganizationMember, 0, len(org.Members))
	removed := false
	for _, member := range org.Members {
		if member.UserID == memberUserID {
			removed = true
			continue
		}
		nextMembers = append(nextMembers, member)
	}
	if !removed {
		writeErrorResponse(w, http.StatusNotFound, "member_not_found", "Member not found", nil)
		return
	}

	org.Members = nextMembers
	if err := h.saveOrganization(org); err != nil {
		writeOrganizationSaveError(w, err, "member_remove_failed", "Failed to update organization members")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *OrgHandlers) HandleListInvitations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	org, err := h.loadOrganization(orgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if organizationTokenAuthenticated(username, token) {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if !h.canManageOrganizationInvitations(r, username, org) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "Admin role required for this organization", nil)
		return
	}

	invitations := normalizeOrganizationInvitations(org.PendingInvitations, org.Members)
	if invitations == nil {
		// An organization with no pending invitations lists none, not null;
		// the access panel rejects a list that is not an array.
		invitations = []models.OrganizationInvitation{}
	}
	writeJSON(w, http.StatusOK, invitations)
}

func (h *OrgHandlers) HandleRevokeInvitation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	userID := strings.TrimSpace(r.PathValue("userId"))
	if userID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_user", "Invitation user ID is required", nil)
		return
	}

	org, err := h.loadOrganization(orgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if !org.CanUserIDManage(username) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "Admin role required for this organization", nil)
		return
	}

	index := findOrganizationInvitationIndex(org.PendingInvitations, userID)
	if index < 0 {
		writeErrorResponse(w, http.StatusNotFound, "invitation_not_found", "Invitation not found", nil)
		return
	}

	org.PendingInvitations = append(org.PendingInvitations[:index], org.PendingInvitations[index+1:]...)
	if err := h.saveOrganization(org); err != nil {
		writeOrganizationSaveError(w, err, "invite_failed", "Failed to update organization invitations")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *OrgHandlers) HandleListMyInvitations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}
	if h.persistence == nil {
		writeErrorResponse(w, http.StatusServiceUnavailable, "orgs_unavailable", "Organization persistence is not configured", nil)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if username == "" {
		writeErrorResponse(w, http.StatusUnauthorized, "authentication_required", "Authentication required", nil)
		return
	}

	orgs, err := h.listReadableOrganizations()
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "list_failed", "Failed to list organizations", nil)
		return
	}

	invitations := make([]organizationUserInvitationResponse, 0)
	for _, org := range orgs {
		if org == nil {
			continue
		}
		normalizeOrganization(org)
		if invitation, ok := organizationInvitationForUser(org.PendingInvitations, username); ok {
			invitations = append(invitations, organizationUserInvitationResponse{
				OrganizationInvitation: invitation,
				OrgID:                  org.ID,
				OrgDisplayName:         org.DisplayName,
			})
		}
	}
	sort.Slice(invitations, func(i, j int) bool {
		if invitations[i].OrgID == invitations[j].OrgID {
			return invitations[i].InvitedAt.Before(invitations[j].InvitedAt)
		}
		return invitations[i].OrgID < invitations[j].OrgID
	})

	writeJSON(w, http.StatusOK, invitations)
}

func (h *OrgHandlers) HandleAcceptMyInvitation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	org, err := h.loadOrganization(orgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if username == "" {
		writeErrorResponse(w, http.StatusUnauthorized, "authentication_required", "Authentication required", nil)
		return
	}

	if memberIndex := findOrganizationMemberIndex(org.Members, username); memberIndex >= 0 {
		if invitationIndex := findOrganizationInvitationIndex(org.PendingInvitations, username); invitationIndex >= 0 {
			org.PendingInvitations = append(org.PendingInvitations[:invitationIndex], org.PendingInvitations[invitationIndex+1:]...)
			if err := h.saveOrganization(org); err != nil {
				writeOrganizationSaveError(w, err, "invite_accept_failed", "Failed to update organization membership")
				return
			}
		}
		writeJSON(w, http.StatusOK, organizationAccessMutationResponse{
			Kind:   "member",
			Member: organizationMemberPointer(org.Members, username),
		})
		return
	}

	invitationIndex := findOrganizationInvitationIndex(org.PendingInvitations, username)
	if invitationIndex < 0 {
		writeErrorResponse(w, http.StatusNotFound, "invitation_not_found", "Invitation not found", nil)
		return
	}
	if enforceUserLimitForMemberAdd(w, r.Context(), org) {
		return
	}

	invitation := org.PendingInvitations[invitationIndex]
	now := time.Now().UTC()
	org.Members = append(org.Members, models.OrganizationMember{
		UserID:  username,
		Role:    invitation.Role,
		AddedAt: now,
		AddedBy: invitation.InvitedBy,
	})
	org.PendingInvitations = append(org.PendingInvitations[:invitationIndex], org.PendingInvitations[invitationIndex+1:]...)
	if err := h.saveOrganization(org); err != nil {
		writeOrganizationSaveError(w, err, "invite_accept_failed", "Failed to update organization membership")
		return
	}

	writeJSON(w, http.StatusOK, organizationAccessMutationResponse{
		Kind:   "member",
		Member: organizationMemberPointer(org.Members, username),
	})
}

func (h *OrgHandlers) HandleDeclineMyInvitation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	org, err := h.loadOrganization(orgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if username == "" {
		writeErrorResponse(w, http.StatusUnauthorized, "authentication_required", "Authentication required", nil)
		return
	}

	invitationIndex := findOrganizationInvitationIndex(org.PendingInvitations, username)
	if invitationIndex < 0 {
		writeErrorResponse(w, http.StatusNotFound, "invitation_not_found", "Invitation not found", nil)
		return
	}

	org.PendingInvitations = append(org.PendingInvitations[:invitationIndex], org.PendingInvitations[invitationIndex+1:]...)
	if err := h.saveOrganization(org); err != nil {
		writeOrganizationSaveError(w, err, "invite_decline_failed", "Failed to update organization invitations")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *OrgHandlers) HandleListShares(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	orgID := strings.TrimSpace(r.PathValue("id"))
	org, err := h.loadOrganization(orgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if !h.canAccessOrg(r, username, token, org) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "User is not a member of the organization", nil)
		return
	}

	writeJSON(w, http.StatusOK, normalizeOrganizationShares(org.SharedResources))
}

func (h *OrgHandlers) HandleListIncomingShares(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}
	if h.persistence == nil {
		writeErrorResponse(w, http.StatusServiceUnavailable, "orgs_unavailable", "Organization persistence is not configured", nil)
		return
	}

	targetOrgID := strings.TrimSpace(r.PathValue("id"))
	targetOrg, err := h.loadOrganization(targetOrgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if !h.canAccessOrg(r, username, token, targetOrg) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "User is not a member of the organization", nil)
		return
	}
	targetRole := organizationRoleForUser(targetOrg, username)
	canManageTargetOrg := targetOrg.CanUserIDManage(username)

	orgs, err := h.persistence.ListOrganizations()
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "list_failed", "Failed to list organizations", nil)
		return
	}

	incoming := make([]incomingOrganizationShare, 0)
	for _, sourceOrg := range orgs {
		if sourceOrg == nil || sourceOrg.ID == targetOrgID {
			continue
		}
		for _, share := range normalizeOrganizationShares(sourceOrg.SharedResources) {
			if share.TargetOrgID != targetOrgID {
				continue
			}
			if share.Status == models.OrganizationShareStatusPending {
				if !canManageTargetOrg {
					continue
				}
			} else if !models.OrganizationRoleAtLeast(targetRole, share.AccessRole) {
				continue
			}
			incoming = append(incoming, incomingOrganizationShare{
				OrganizationShare: share,
				SourceOrgID:       sourceOrg.ID,
				SourceOrgName:     sourceOrg.DisplayName,
			})
		}
	}

	writeJSON(w, http.StatusOK, incoming)
}

func (h *OrgHandlers) HandleAcceptIncomingShare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	targetOrgID := strings.TrimSpace(r.PathValue("id"))
	shareID := strings.TrimSpace(r.PathValue("shareId"))
	if shareID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_share", "Share ID is required", nil)
		return
	}

	targetOrg, err := h.loadOrganization(targetOrgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if !targetOrg.CanUserIDManage(username) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "Admin role required for the target organization", nil)
		return
	}

	sourceOrg, shareIndex, share, err := h.findIncomingShare(targetOrgID, shareID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	share.Status = models.OrganizationShareStatusAccepted
	share.AcceptedAt = time.Now().UTC()
	share.AcceptedBy = username
	sourceOrg.SharedResources[shareIndex] = share

	if err := h.saveOrganization(sourceOrg); err != nil {
		writeOrganizationSaveError(w, err, "share_accept_failed", "Failed to accept incoming share")
		return
	}

	writeJSON(w, http.StatusOK, share)
}

func (h *OrgHandlers) HandleDeclineIncomingShare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	targetOrgID := strings.TrimSpace(r.PathValue("id"))
	shareID := strings.TrimSpace(r.PathValue("shareId"))
	if shareID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_share", "Share ID is required", nil)
		return
	}

	targetOrg, err := h.loadOrganization(targetOrgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if !targetOrg.CanUserIDManage(username) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "Admin role required for the target organization", nil)
		return
	}

	sourceOrg, shareIndex, _, err := h.findIncomingShare(targetOrgID, shareID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	nextShares := make([]models.OrganizationShare, 0, len(sourceOrg.SharedResources)-1)
	for i, share := range normalizeOrganizationShares(sourceOrg.SharedResources) {
		if i == shareIndex {
			continue
		}
		nextShares = append(nextShares, share)
	}
	sourceOrg.SharedResources = nextShares

	if err := h.saveOrganization(sourceOrg); err != nil {
		writeOrganizationSaveError(w, err, "share_decline_failed", "Failed to remove incoming share")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *OrgHandlers) HandleCreateShare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	sourceOrgID := strings.TrimSpace(r.PathValue("id"))
	sourceOrg, err := h.loadOrganization(sourceOrgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if !sourceOrg.CanUserIDManage(username) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "Admin role required for this organization", nil)
		return
	}

	var req createShareRequest
	if err := decodeAdminJSONObject(w, r, &req, orgRequestBodyLimit); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return
	}

	req.TargetOrgID = strings.TrimSpace(req.TargetOrgID)
	req.ResourceType = normalizeOrganizationShareResourceType(req.ResourceType)
	req.ResourceID = strings.TrimSpace(req.ResourceID)
	req.ResourceName = strings.TrimSpace(req.ResourceName)
	req.AccessRole = models.NormalizeOrganizationRole(req.AccessRole)
	if req.AccessRole == "" {
		req.AccessRole = models.OrgRoleViewer
	}

	if req.TargetOrgID == "" || !isValidOrganizationID(req.TargetOrgID) {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_target_org", "Valid target organization ID is required", nil)
		return
	}
	if req.TargetOrgID == sourceOrgID {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_target_org", "Target organization must differ from source organization", nil)
		return
	}
	if req.ResourceType == "" || req.ResourceID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_resource", "Resource type and resource ID are required", nil)
		return
	}
	if isUnsupportedOrganizationShareResourceType(req.ResourceType) {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_resource", fmt.Sprintf("unsupported resource type %q", req.ResourceType), nil)
		return
	}
	if !models.IsValidOrganizationRole(req.AccessRole) || req.AccessRole == models.OrgRoleOwner {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_access_role", "Access role must be admin, editor, or viewer", nil)
		return
	}

	if _, err := h.loadOrganization(req.TargetOrgID); err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	normalizedShares := normalizeOrganizationShares(sourceOrg.SharedResources)
	for i := range normalizedShares {
		if normalizedShares[i].TargetOrgID == req.TargetOrgID &&
			normalizedShares[i].ResourceType == req.ResourceType &&
			normalizedShares[i].ResourceID == req.ResourceID {
			now := time.Now().UTC()
			acceptedUnchanged := normalizedShares[i].Status == models.OrganizationShareStatusAccepted &&
				normalizedShares[i].AccessRole == req.AccessRole
			normalizedShares[i].AccessRole = req.AccessRole
			normalizedShares[i].ResourceName = req.ResourceName
			if !acceptedUnchanged {
				normalizedShares[i].Status = models.OrganizationShareStatusPending
				normalizedShares[i].AcceptedAt = time.Time{}
				normalizedShares[i].AcceptedBy = ""
				normalizedShares[i].CreatedBy = username
				normalizedShares[i].CreatedAt = now
			} else if normalizedShares[i].CreatedAt.IsZero() {
				normalizedShares[i].CreatedAt = now
			}
			if normalizedShares[i].CreatedBy == "" {
				normalizedShares[i].CreatedBy = username
			}
			sourceOrg.SharedResources = normalizedShares
			if err := h.saveOrganization(sourceOrg); err != nil {
				writeOrganizationSaveError(w, err, "share_create_failed", "Failed to save organization share")
				return
			}
			writeJSON(w, http.StatusOK, normalizedShares[i])
			return
		}
	}

	share := models.OrganizationShare{
		ID:           generateOrganizationShareID(),
		TargetOrgID:  req.TargetOrgID,
		ResourceType: req.ResourceType,
		ResourceID:   req.ResourceID,
		ResourceName: req.ResourceName,
		AccessRole:   req.AccessRole,
		Status:       models.OrganizationShareStatusPending,
		CreatedAt:    time.Now().UTC(),
		CreatedBy:    username,
	}
	sourceOrg.SharedResources = append(normalizedShares, share)

	if err := h.saveOrganization(sourceOrg); err != nil {
		writeOrganizationSaveError(w, err, "share_create_failed", "Failed to save organization share")
		return
	}

	writeJSON(w, http.StatusCreated, share)
}

func (h *OrgHandlers) HandleDeleteShare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.requireMultiTenantGate(w, r) {
		return
	}

	sourceOrgID := strings.TrimSpace(r.PathValue("id"))
	shareID := strings.TrimSpace(r.PathValue("shareId"))
	if shareID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_share", "Share ID is required", nil)
		return
	}

	sourceOrg, err := h.loadOrganization(sourceOrgID)
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}

	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return
	}
	if !sourceOrg.CanUserIDManage(username) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "Admin role required for this organization", nil)
		return
	}

	shares := normalizeOrganizationShares(sourceOrg.SharedResources)
	nextShares := make([]models.OrganizationShare, 0, len(shares))
	removed := false
	for _, share := range shares {
		if share.ID == shareID {
			removed = true
			continue
		}
		nextShares = append(nextShares, share)
	}
	if !removed {
		writeErrorResponse(w, http.StatusNotFound, "share_not_found", "Organization share not found", nil)
		return
	}

	sourceOrg.SharedResources = nextShares
	if err := h.saveOrganization(sourceOrg); err != nil {
		writeOrganizationSaveError(w, err, "share_delete_failed", "Failed to delete organization share")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var (
	errOrgNotFound   = errors.New("organization not found")
	errShareNotFound = errors.New("organization share not found")
)

func (h *OrgHandlers) loadOrganization(orgID string) (*models.Organization, error) {
	if !isValidOrganizationID(orgID) {
		return nil, errOrgNotFound
	}
	if h.persistence == nil {
		return nil, errors.New("organization persistence is not configured")
	}
	if orgID != "default" && !h.persistence.OrgExists(orgID) {
		return nil, errOrgNotFound
	}

	org, err := h.persistence.LoadOrganization(orgID)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, errOrgNotFound
	}
	if org.ID == "" {
		org.ID = orgID
	}
	if strings.TrimSpace(org.DisplayName) == "" {
		org.DisplayName = org.ID
	}
	normalizeOrganization(org)
	return org, nil
}

func (h *OrgHandlers) requireMultiTenantGate(w http.ResponseWriter, r *http.Request) bool {
	if h != nil && h.hostedMode {
		orgID := GetOrgID(r.Context())
		checkCtx := context.WithValue(r.Context(), OrgIDContextKey, orgID)
		if !isHostedSubscriptionValid(checkCtx) {
			writeHostedSubscriptionRequiredError(w)
			return false
		}
		return true
	}

	if !IsMultiTenantEnabled() {
		writeMultiTenantDisabledError(w)
		return false
	}
	if !hasMultiTenantFeatureForContext(r.Context()) {
		WriteLicenseRequired(w, licenseFeatureMultiTenantKey, "Multi-tenant access requires an Enterprise license")
		return false
	}
	return true
}

func (h *OrgHandlers) canAccessOrg(r *http.Request, username string, token *config.APITokenRecord, org *models.Organization) bool {
	if org == nil {
		return false
	}
	if token != nil {
		return token.CanAccessOrg(org.ID)
	}
	if username == "" {
		return false
	}
	if org.ID == "default" {
		if h.accessPolicy == nil {
			return true
		}
		return h.accessPolicy.userDefaultOrgAccess(r.Context(), username).Allowed
	}
	return org.CanUserIDAccess(username)
}

// defaultOrgMembersManaged reports whether the default organization has a
// member list: only in shared-process multi-organization mode, where the
// default organization is not open to every signed-in user.
func (h *OrgHandlers) defaultOrgMembersManaged() bool {
	return h.accessPolicy != nil && h.accessPolicy.defaultOrgRestricted()
}

// canManageDefaultOrgMembers reports whether the session user may change the
// default organization's members. That is instance administration: a member
// of the default organization, whatever their role, cannot grant access to
// the instance's own estate.
func (h *OrgHandlers) canManageDefaultOrgMembers(r *http.Request, username string) bool {
	if !h.defaultOrgMembersManaged() || h.accessPolicy.instanceAdmin == nil {
		return false
	}
	return h.accessPolicy.instanceAdmin(r.Context(), username)
}

func organizationTokenAuthenticated(username string, token *config.APITokenRecord) bool {
	return token != nil || strings.HasPrefix(username, "token:")
}

func (h *OrgHandlers) isOrganizationInvitationManager(r *http.Request, username string, token *config.APITokenRecord, org *models.Organization) bool {
	return !organizationTokenAuthenticated(username, token) && h.canManageOrganizationInvitations(r, username, org)
}

// canManageOrganizationInvitations applies the invitation-list role rule
// after session admission. The default workspace uses instance administration,
// not a role stored in its member list.
func (h *OrgHandlers) canManageOrganizationInvitations(r *http.Request, username string, org *models.Organization) bool {
	if org.ID == "default" {
		return h.canManageDefaultOrgMembers(r, username)
	}
	return org.CanUserIDManage(username)
}

func organizationRoleForUser(org *models.Organization, username string) models.OrganizationRole {
	if org == nil || strings.TrimSpace(username) == "" {
		return ""
	}
	if org.IsOwnerUserID(username) {
		return models.OrgRoleOwner
	}
	return org.GetMemberRoleByUserID(username)
}

func (h *OrgHandlers) writeLoadOrgError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errOrgNotFound):
		writeErrorResponse(w, http.StatusNotFound, "not_found", "Organization not found", nil)
	case errors.Is(err, errShareNotFound):
		writeErrorResponse(w, http.StatusNotFound, "share_not_found", "Organization share not found", nil)
	default:
		writeErrorResponse(w, http.StatusInternalServerError, "org_load_failed", "Failed to load organization", nil)
	}
}

func normalizeOrganization(org *models.Organization) {
	if org == nil {
		return
	}
	org.Members = normalizeOrganizationMembers(org.Members)
	if strings.TrimSpace(org.OwnerUserID) == "" {
		org.PendingInvitations = normalizeOrganizationInvitations(org.PendingInvitations, org.Members)
		org.SharedResources = normalizeOrganizationShares(org.SharedResources)
		return
	}
	foundOwner := false
	for i := range org.Members {
		if org.Members[i].UserID == org.OwnerUserID {
			org.Members[i].Role = models.OrgRoleOwner
			foundOwner = true
			break
		}
	}
	if !foundOwner {
		org.Members = append(org.Members, models.OrganizationMember{
			UserID:  org.OwnerUserID,
			Role:    models.OrgRoleOwner,
			AddedAt: time.Now().UTC(),
			AddedBy: org.OwnerUserID,
		})
	}
	org.PendingInvitations = normalizeOrganizationInvitations(org.PendingInvitations, org.Members)
	org.SharedResources = normalizeOrganizationShares(org.SharedResources)
}

func normalizeOrganizationMembers(members []models.OrganizationMember) []models.OrganizationMember {
	normalized := make([]models.OrganizationMember, 0, len(members))
	for _, member := range members {
		member.UserID = strings.TrimSpace(member.UserID)
		if member.UserID == "" {
			continue
		}
		member.Role = models.NormalizeOrganizationRole(member.Role)
		if !models.IsValidOrganizationRole(member.Role) {
			member.Role = models.OrgRoleViewer
		}
		normalized = append(normalized, member)
	}
	return normalized
}

func normalizeOrganizationInvitations(invites []models.OrganizationInvitation, members []models.OrganizationMember) []models.OrganizationInvitation {
	if len(invites) == 0 {
		return nil
	}
	memberSet := make(map[string]struct{}, len(members))
	for _, member := range members {
		memberSet[strings.TrimSpace(member.UserID)] = struct{}{}
	}

	normalized := make([]models.OrganizationInvitation, 0, len(invites))
	for _, invite := range invites {
		invite.UserID = strings.TrimSpace(invite.UserID)
		if invite.UserID == "" {
			continue
		}
		if _, exists := memberSet[invite.UserID]; exists {
			continue
		}
		invite.Role = models.NormalizeOrganizationRole(invite.Role)
		if !models.IsValidOrganizationRole(invite.Role) || invite.Role == models.OrgRoleOwner {
			continue
		}
		invite.InvitedBy = strings.TrimSpace(invite.InvitedBy)
		normalized = append(normalized, invite)
	}
	return normalized
}

func normalizeOrganizationShares(shares []models.OrganizationShare) []models.OrganizationShare {
	normalized := make([]models.OrganizationShare, 0, len(shares))
	for _, share := range shares {
		share.ID = strings.TrimSpace(share.ID)
		if share.ID == "" {
			share.ID = generateOrganizationShareID()
		}
		share.TargetOrgID = strings.TrimSpace(share.TargetOrgID)
		share.ResourceType = normalizeOrganizationShareResourceType(share.ResourceType)
		share.ResourceID = strings.TrimSpace(share.ResourceID)
		share.ResourceName = strings.TrimSpace(share.ResourceName)
		share.AccessRole = models.NormalizeOrganizationRole(share.AccessRole)
		if share.AccessRole == models.OrgRoleOwner || !models.IsValidOrganizationRole(share.AccessRole) {
			share.AccessRole = models.OrgRoleViewer
		}
		share.Status = models.NormalizeOrganizationShareStatus(share.Status)
		if !models.IsValidOrganizationShareStatus(share.Status) {
			share.Status = models.OrganizationShareStatusAccepted
		}
		share.AcceptedBy = strings.TrimSpace(share.AcceptedBy)
		if share.Status != models.OrganizationShareStatusAccepted {
			share.AcceptedAt = time.Time{}
			share.AcceptedBy = ""
		}
		if share.TargetOrgID == "" || share.ResourceType == "" || share.ResourceID == "" {
			continue
		}
		// Unsupported resource-type entries are invalid in v6 and should not be retained.
		if isUnsupportedOrganizationShareResourceType(share.ResourceType) {
			continue
		}
		normalized = append(normalized, share)
	}
	return normalized
}

func (h *OrgHandlers) findIncomingShare(targetOrgID, shareID string) (*models.Organization, int, models.OrganizationShare, error) {
	if h.persistence == nil {
		return nil, -1, models.OrganizationShare{}, errors.New("organization persistence is not configured")
	}

	orgs, err := h.persistence.ListOrganizations()
	if err != nil {
		return nil, -1, models.OrganizationShare{}, err
	}

	for _, sourceOrg := range orgs {
		if sourceOrg == nil || sourceOrg.ID == targetOrgID {
			continue
		}
		normalizeOrganization(sourceOrg)
		for i, share := range sourceOrg.SharedResources {
			if share.ID == shareID && share.TargetOrgID == targetOrgID {
				return sourceOrg, i, share, nil
			}
		}
	}

	return nil, -1, models.OrganizationShare{}, errShareNotFound
}

func findOrganizationMemberIndex(members []models.OrganizationMember, userID string) int {
	for i := range members {
		if members[i].UserID == userID {
			return i
		}
	}
	return -1
}

func findOrganizationInvitationIndex(invitations []models.OrganizationInvitation, userID string) int {
	for i := range invitations {
		if invitations[i].UserID == userID {
			return i
		}
	}
	return -1
}

func organizationMemberPointer(members []models.OrganizationMember, userID string) *models.OrganizationMember {
	memberIndex := findOrganizationMemberIndex(members, userID)
	if memberIndex < 0 {
		return nil
	}
	member := members[memberIndex]
	return &member
}

func organizationInvitationPointer(invitations []models.OrganizationInvitation, userID string) *models.OrganizationInvitation {
	invitationIndex := findOrganizationInvitationIndex(invitations, userID)
	if invitationIndex < 0 {
		return nil
	}
	invitation := invitations[invitationIndex]
	return &invitation
}

func organizationInvitationForUser(invitations []models.OrganizationInvitation, userID string) (models.OrganizationInvitation, bool) {
	invitationIndex := findOrganizationInvitationIndex(invitations, userID)
	if invitationIndex < 0 {
		return models.OrganizationInvitation{}, false
	}
	return invitations[invitationIndex], true
}

func generateOrganizationShareID() string {
	return "shr-" + strconv.FormatInt(time.Now().UTC().UnixNano(), 36)
}

func normalizeOrganizationShareResourceType(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func isUnsupportedOrganizationShareResourceType(resourceType string) bool {
	_, ok := supportedOrganizationShareResourceTypes[strings.ToLower(strings.TrimSpace(resourceType))]
	return !ok
}

func writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Error().Err(err).Msg("Failed to encode JSON response")
	}
}

func isValidOrganizationID(orgID string) bool {
	if orgID == "" || orgID == "." || orgID == ".." {
		return false
	}
	if filepath.Base(orgID) != orgID {
		return false
	}
	return organizationIDPattern.MatchString(orgID)
}

// loadDefaultOrganizationMembers strictly loads the default organization's
// metadata for a membership change. A missing org.json starts an empty member
// list; any other failure stops the change rather than overwriting a file
// that could not be read.
func (h *OrgHandlers) loadDefaultOrganizationMembers() (*models.Organization, error) {
	if h.persistence == nil {
		return nil, errors.New("organization persistence is not configured")
	}
	org, err := h.persistence.LoadOrganizationStrict("default")
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		org = &models.Organization{ID: "default", DisplayName: "default"}
	}
	if org == nil {
		return nil, errOrgNotFound
	}
	org.ID = "default"
	if strings.TrimSpace(org.DisplayName) == "" {
		org.DisplayName = org.ID
	}
	normalizeOrganization(org)
	return org, nil
}

// requireDefaultOrgMemberManager admits an instance administrator to change
// the default organization's members, and only in multi-organization mode.
func (h *OrgHandlers) requireDefaultOrgMemberManager(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !h.defaultOrgMembersManaged() {
		writeErrorResponse(w, http.StatusBadRequest, "default_org_immutable", "Default organization members cannot be managed", nil)
		return "", false
	}
	username := auth.GetUser(r.Context())
	token := getAPITokenRecordFromRequest(r)
	if token != nil || strings.HasPrefix(username, "token:") {
		writeErrorResponse(w, http.StatusForbidden, "session_required", "Session-based user authentication is required", nil)
		return "", false
	}
	if username == "" {
		writeErrorResponse(w, http.StatusUnauthorized, "authentication_required", "Authentication required", nil)
		return "", false
	}
	if !h.canManageDefaultOrgMembers(r, username) {
		writeErrorResponse(w, http.StatusForbidden, "access_denied", "Instance administrator required to manage default organization members", nil)
		return "", false
	}
	return username, true
}

// handleAddDefaultOrgMember grants a user access to the default organization.
// An instance administrator's grant takes effect at once rather than as an
// invitation. Default-organization members are viewers: instance RBAC roles
// govern what they can do, and membership never confers organization
// management.
func (h *OrgHandlers) handleAddDefaultOrgMember(w http.ResponseWriter, r *http.Request) {
	username, ok := h.requireDefaultOrgMemberManager(w, r)
	if !ok {
		return
	}

	var req inviteMemberRequest
	if err := decodeAdminJSONObject(w, r, &req, orgRequestBodyLimit); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return
	}
	req.UserID = strings.TrimSpace(req.UserID)
	if req.UserID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_user", "Member user ID is required", nil)
		return
	}
	if req.Role == "" {
		req.Role = models.OrgRoleViewer
	}
	if models.NormalizeOrganizationRole(req.Role) != models.OrgRoleViewer {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_role", "Default organization members are viewers; instance roles control what they can do", nil)
		return
	}

	defaultOrgMembershipMu.Lock()
	defer defaultOrgMembershipMu.Unlock()
	org, err := h.loadDefaultOrganizationMembers()
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}
	if findOrganizationMemberIndex(org.Members, req.UserID) >= 0 {
		writeJSON(w, http.StatusOK, organizationAccessMutationResponse{
			Kind:   "member",
			Member: organizationMemberPointer(org.Members, req.UserID),
		})
		return
	}
	if enforceUserLimitForMemberAdd(w, r.Context(), org) {
		return
	}

	org.Members = append(org.Members, models.OrganizationMember{
		UserID:  req.UserID,
		Role:    models.OrgRoleViewer,
		AddedAt: time.Now().UTC(),
		AddedBy: username,
	})
	if index := findOrganizationInvitationIndex(org.PendingInvitations, req.UserID); index >= 0 {
		org.PendingInvitations = append(org.PendingInvitations[:index], org.PendingInvitations[index+1:]...)
	}
	if err := h.persistence.SaveOrganization(org); err != nil {
		writeOrganizationSaveError(w, err, "invite_failed", "Failed to update organization members")
		return
	}
	log.Info().
		Str("org_id", "default").
		Str("user_id", req.UserID).
		Str("granted_by", username).
		Msg("Granted default organization access")

	writeJSON(w, http.StatusOK, organizationAccessMutationResponse{
		Kind:   "member",
		Member: organizationMemberPointer(org.Members, req.UserID),
	})
}

// handleRemoveDefaultOrgMember revokes a user's default-organization access.
// Open WebSocket and SSE reads re-check the policy and end within
// orgAccessRecheckInterval.
func (h *OrgHandlers) handleRemoveDefaultOrgMember(w http.ResponseWriter, r *http.Request, memberUserID string) {
	username, ok := h.requireDefaultOrgMemberManager(w, r)
	if !ok {
		return
	}

	defaultOrgMembershipMu.Lock()
	defer defaultOrgMembershipMu.Unlock()
	org, err := h.loadDefaultOrganizationMembers()
	if err != nil {
		h.writeLoadOrgError(w, err)
		return
	}
	index := findOrganizationMemberIndex(org.Members, memberUserID)
	if index < 0 {
		writeErrorResponse(w, http.StatusNotFound, "member_not_found", "Member not found", nil)
		return
	}
	org.Members = append(org.Members[:index], org.Members[index+1:]...)
	if org.OwnerUserID == memberUserID {
		// Ownership of the default organization is not an access grant to
		// keep; normalization would otherwise restore the member row.
		org.OwnerUserID = ""
	}
	if err := h.persistence.SaveOrganization(org); err != nil {
		writeOrganizationSaveError(w, err, "member_remove_failed", "Failed to update organization members")
		return
	}
	log.Info().
		Str("org_id", "default").
		Str("user_id", memberUserID).
		Str("revoked_by", username).
		Msg("Revoked default organization access")

	w.WriteHeader(http.StatusNoContent)
}

// saveOrganization refuses an obsolete complete snapshot, including the default
// organization. Merging just its members would still overwrite newer pending
// invitations, shares or lifecycle decisions. A conflict requires a fresh read
// and intentional action; it never replays a write or recreates a grant.
func (h *OrgHandlers) saveOrganization(org *models.Organization) error {
	return h.persistence.SaveOrganization(org)
}

func writeOrganizationSaveError(w http.ResponseWriter, err error, code, message string) {
	if errors.Is(err, config.ErrOrganizationChanged) {
		writeErrorResponse(w, http.StatusConflict, "organization_changed", "Organization changed while this action was pending. Reload and review it before trying again.", nil)
		return
	}
	writeErrorResponse(w, http.StatusInternalServerError, code, message, nil)
}
