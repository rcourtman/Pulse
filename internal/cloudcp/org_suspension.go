package cloudcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/workspaceorg"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog/log"
)

// An organization's suspension lives in its workspace's own org.json, apart from
// the workspace state in the registry, which account owners can change. Hosted
// workspaces have no administrator sign-in, so only these operator commands reach
// a suspension there. They are deliberately not routes.

const orgSuspensionAttempts = 5

// A workspace from before the shared lock can save over a change it did not see,
// so each change is read back after this long.
var orgSuspensionSettle = 300 * time.Millisecond

// OrgSuspension describes one organization inside a hosted workspace.
type OrgSuspension struct {
	TenantID    string
	OrgID       string
	DisplayName string
	Status      models.OrgStatus
	SuspendedAt *time.Time
	Reason      string
}

// OrgSuspensionList holds every organization found, and what could not be read.
type OrgSuspensionList struct {
	Organizations []OrgSuspension
	Problems      []string
}

// ListOrgSuspensions reads the organizations inside every workspace that still
// has data on this host. An organization that cannot be read is reported rather
// than left out, because it may be suspended.
func ListOrgSuspensions(ctx context.Context, cfg *CPConfig) (*OrgSuspensionList, error) {
	reg, err := openOrgSuspensionRegistry(cfg)
	if err != nil {
		return nil, err
	}
	defer reg.Close()
	tenants, err := reg.List()
	if err != nil {
		return nil, fmt.Errorf("list tenants: %w", err)
	}

	result := &OrgSuspensionList{}
	for _, tenant := range tenants {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		err := listWorkspaceOrgs(cfg, tenant.ID, result)
		running := tenant.State == registry.TenantStateActive || tenant.State == registry.TenantStateSuspended
		if err != nil && (running || !errors.Is(err, os.ErrNotExist)) {
			result.Problems = append(result.Problems, fmt.Sprintf("tenant %s: %v", tenant.ID, err))
		}
	}
	return result, nil
}

func listWorkspaceOrgs(cfg *CPConfig, tenantID string, result *OrgSuspensionList) error {
	workspace, err := workspaceorg.Open(filepath.Join(cfg.TenantsDir(), tenantID))
	if err != nil {
		return err
	}
	defer workspace.Close()
	orgIDs, err := workspace.Names()
	if err != nil {
		return err
	}
	sort.Strings(orgIDs)
	for _, orgID := range orgIDs {
		if orgID == "default" {
			continue
		}
		org, err := workspace.Read(orgID)
		if err == nil {
			switch status := models.NormalizeOrgStatus(org.Status); status {
			case models.OrgStatusActive, models.OrgStatusSuspended, models.OrgStatusPendingDeletion:
			default:
				err = fmt.Errorf("unknown status %q", status)
			}
		}
		if err != nil {
			result.Problems = append(result.Problems, fmt.Sprintf("tenant %s organization %q: %v", tenantID, orgID, err))
			continue
		}
		result.Organizations = append(result.Organizations, describeOrgSuspension(tenantID, org))
	}
	return nil
}

// SuspendOrg suspends an active organization inside a workspace.
func SuspendOrg(ctx context.Context, cfg *CPConfig, tenantID, orgID, reason string) (*OrgSuspension, error) {
	return changeOrgSuspension(ctx, cfg, tenantID, orgID, func(org *models.Organization) error {
		if status := models.NormalizeOrgStatus(org.Status); status != models.OrgStatusActive {
			return fmt.Errorf("organization is %q, not active", status)
		}
		now := time.Now().UTC()
		org.Status, org.SuspendedAt, org.SuspendReason = models.OrgStatusSuspended, &now, strings.TrimSpace(reason)
		return nil
	})
}

// LiftOrgSuspension lets a suspended organization's members back in. With
// cancelDeletion it also rescues one that is waiting to be deleted, which an owner
// could request while suspended before workspaces refused it.
func LiftOrgSuspension(ctx context.Context, cfg *CPConfig, tenantID, orgID string, cancelDeletion bool) (*OrgSuspension, error) {
	return changeOrgSuspension(ctx, cfg, tenantID, orgID, func(org *models.Organization) error {
		switch status := models.NormalizeOrgStatus(org.Status); {
		case status == models.OrgStatusSuspended:
		case status == models.OrgStatusPendingDeletion && cancelDeletion:
			org.DeletionRequestedAt, org.RetentionDays = nil, 0
		case status == models.OrgStatusPendingDeletion:
			return errors.New("organization is waiting to be deleted, and lifting needs --cancel-deletion to keep it")
		default:
			return fmt.Errorf("organization is %q, not suspended", status)
		}
		org.Status, org.SuspendedAt, org.SuspendReason = models.OrgStatusActive, nil, ""
		return nil
	})
}

func changeOrgSuspension(ctx context.Context, cfg *CPConfig, tenantID, orgID string, change func(*models.Organization) error) (*OrgSuspension, error) {
	tenantID, orgID = strings.TrimSpace(tenantID), strings.TrimSpace(orgID)
	if tenantID == "" {
		return nil, errors.New("tenant id is required")
	}
	if orgID == "" {
		orgID = tenantID
	}
	if orgID == "default" {
		return nil, errors.New("the default organization has no suspension")
	}
	reg, err := openOrgSuspensionRegistry(cfg)
	if err != nil {
		return nil, err
	}
	defer reg.Close()
	tenant, err := reg.Get(tenantID)
	if err != nil {
		return nil, fmt.Errorf("get tenant %s: %w", tenantID, err)
	}
	if tenant == nil {
		return nil, fmt.Errorf("tenant %s not found", tenantID)
	}
	workspace, err := workspaceorg.Open(filepath.Join(cfg.TenantsDir(), tenant.ID))
	if err != nil {
		return nil, fmt.Errorf("tenant %s: %w", tenantID, err)
	}
	defer workspace.Close()

	for attempt := 1; ; attempt++ {
		var previous, want models.OrgStatus
		err := workspace.Update(ctx, orgID, func(org *models.Organization) (bool, error) {
			previous = models.NormalizeOrgStatus(org.Status)
			err := change(org)
			want = org.Status
			return true, err
		})
		if err != nil {
			return nil, fmt.Errorf("tenant %s organization %q: %w", tenantID, orgID, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(orgSuspensionSettle):
		}
		org, err := workspace.Read(orgID)
		if err == nil && models.NormalizeOrgStatus(org.Status) != want {
			if attempt < orgSuspensionAttempts {
				continue
			}
			err = workspaceorg.ErrChanged
		}
		if err != nil {
			return nil, fmt.Errorf("tenant %s organization %q: check the change: %w", tenantID, orgID, err)
		}
		log.Info().
			Str("audit_event", "cp_org_suspension").
			Str("tenant_id", tenantID).
			Str("org_id", orgID).
			Str("old_status", string(previous)).
			Str("new_status", string(want)).
			Str("reason", org.SuspendReason).
			Msg("Organization suspension changed by an operator")
		result := describeOrgSuspension(tenantID, org)
		return &result, nil
	}
}

func openOrgSuspensionRegistry(cfg *CPConfig) (*registry.TenantRegistry, error) {
	if cfg == nil {
		return nil, errors.New("control plane config is required")
	}
	reg, err := registry.NewTenantRegistry(cfg.ControlPlaneDir())
	if err != nil {
		return nil, fmt.Errorf("open tenant registry: %w", err)
	}
	return reg, nil
}

func describeOrgSuspension(tenantID string, org *models.Organization) OrgSuspension {
	return OrgSuspension{
		TenantID:    tenantID,
		OrgID:       org.ID,
		DisplayName: org.DisplayName,
		Status:      models.NormalizeOrgStatus(org.Status),
		SuspendedAt: org.SuspendedAt,
		Reason:      org.SuspendReason,
	}
}
