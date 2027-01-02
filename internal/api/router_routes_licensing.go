package api

import (
	"net/http"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rcourtman/pulse-go-rewrite/pkg/extensions"
	"github.com/rcourtman/pulse-go-rewrite/pkg/reporting"
)

func (r *Router) registerOrgLicenseRoutesGroup(orgHandlers *OrgHandlers, rbacHandlers *RBACHandlers, auditHandlers *AuditHandlers) {
	// License routes (Pulse Pro)
	r.mux.HandleFunc("/api/license/status", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.licenseHandlers.HandleLicenseStatus)))
	r.mux.HandleFunc("/api/license/features", RequireAuth(r.config, r.licenseHandlers.HandleLicenseFeatures))
	r.mux.HandleFunc("/api/license/activate", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.licenseHandlers.HandleActivateLicense)))
	r.mux.HandleFunc("/api/license/clear", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.licenseHandlers.HandleClearLicense)))
	r.mux.HandleFunc("POST /api/license/trials/companion/request", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.licenseHandlers.HandleRequestCompanionTrial)))
	r.mux.HandleFunc("POST /api/license/trials/companion/confirm", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.licenseHandlers.HandleConfirmCompanionTrial)))
	r.mux.HandleFunc("GET /api/license/runtime-capabilities", RequireAuth(r.config, r.licenseHandlers.HandleRuntimeCapabilities))
	r.mux.HandleFunc("GET /api/license/commercial-posture", RequireAuth(r.config, r.licenseHandlers.HandleCommercialPosture))
	r.mux.HandleFunc("GET /api/license/entitlements", RequireAuth(r.config, r.licenseHandlers.HandleEntitlements))
	r.mux.HandleFunc("GET /api/license/monitored-system-ledger", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleMonitoredSystemLedger)))
	r.mux.HandleFunc("POST /api/license/monitored-system-ledger/explain", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleMonitoredSystemLedgerExplain)))
	r.mux.HandleFunc("POST /api/license/monitored-system-ledger/preview", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleMonitoredSystemLedgerPreview)))

	// Organization routes (multi-tenant foundation)
	r.mux.HandleFunc("GET /api/orgs", RequireAuth(r.config, RequireScope(config.ScopeSettingsRead, orgHandlers.HandleListOrgs)))
	r.mux.HandleFunc("POST /api/orgs", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleCreateOrg)))
	r.mux.HandleFunc("GET /api/orgs/{id}", RequireAuth(r.config, RequireScope(config.ScopeSettingsRead, orgHandlers.HandleGetOrg)))
	r.mux.HandleFunc("PUT /api/orgs/{id}", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleUpdateOrg)))
	r.mux.HandleFunc("DELETE /api/orgs/{id}", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleDeleteOrg)))
	r.mux.HandleFunc("GET /api/orgs/{id}/members", RequireAuth(r.config, RequireScope(config.ScopeSettingsRead, orgHandlers.HandleListMembers)))
	r.mux.HandleFunc("POST /api/orgs/{id}/members", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleInviteMember)))
	r.mux.HandleFunc("DELETE /api/orgs/{id}/members/{userId}", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleRemoveMember)))
	r.mux.HandleFunc("GET /api/orgs/{id}/invitations", RequireAuth(r.config, RequireScope(config.ScopeSettingsRead, orgHandlers.HandleListInvitations)))
	r.mux.HandleFunc("DELETE /api/orgs/{id}/invitations/{userId}", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleRevokeInvitation)))
	r.mux.HandleFunc("GET /api/org-invitations", RequireAuth(r.config, RequireScope(config.ScopeSettingsRead, orgHandlers.HandleListMyInvitations)))
	r.mux.HandleFunc("POST /api/org-invitations/{id}/accept", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleAcceptMyInvitation)))
	r.mux.HandleFunc("DELETE /api/org-invitations/{id}", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleDeclineMyInvitation)))
	r.mux.HandleFunc("GET /api/orgs/{id}/shares", RequireAuth(r.config, RequireScope(config.ScopeSettingsRead, orgHandlers.HandleListShares)))
	r.mux.HandleFunc("GET /api/orgs/{id}/shares/incoming", RequireAuth(r.config, RequireScope(config.ScopeSettingsRead, orgHandlers.HandleListIncomingShares)))
	r.mux.HandleFunc("POST /api/orgs/{id}/shares/incoming/{shareId}/accept", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleAcceptIncomingShare)))
	r.mux.HandleFunc("DELETE /api/orgs/{id}/shares/incoming/{shareId}", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleDeclineIncomingShare)))
	r.mux.HandleFunc("POST /api/orgs/{id}/shares", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleCreateShare)))
	r.mux.HandleFunc("DELETE /api/orgs/{id}/shares/{shareId}", RequireAuth(r.config, RequireScope(config.ScopeSettingsWrite, orgHandlers.HandleDeleteShare)))

	auditAdminEndpoints := resolveAuditAdminEndpoints(
		auditAdminEndpointAdapter{handlers: auditHandlers},
		newAuditAdminRuntime(),
	)

	// Audit log routes (Enterprise feature)
	r.mux.HandleFunc("GET /api/audit", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceAuditLogs, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAuditReadSession(r.config, r.authorizer, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAuditLoggingValue, RequireScope(config.ScopeAuditRead, r.withAuditReadActivity(config.AuditReadActivityList, retainResponseAuthority(r.config, config.ScopeAuditRead, false, responseMediaJSON, auditAdminEndpoints.HandleListEvents))))(w, req)
	}))
	r.mux.HandleFunc("GET /api/audit/", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceAuditLogs, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAuditReadSession(r.config, r.authorizer, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAuditLoggingValue, RequireScope(config.ScopeAuditRead, r.withAuditReadActivity(config.AuditReadActivityList, retainResponseAuthority(r.config, config.ScopeAuditRead, false, responseMediaJSON, auditAdminEndpoints.HandleListEvents))))(w, req)
	}))
	r.mux.HandleFunc("GET /api/audit/{id}/verify", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceAuditLogs, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAuditReadSession(r.config, r.authorizer, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAuditLoggingValue, RequireScope(config.ScopeAuditRead, r.withAuditReadActivity(config.AuditReadActivityVerify, retainResponseAuthority(r.config, config.ScopeAuditRead, false, responseMediaJSON, auditAdminEndpoints.HandleVerifyEvent))))(w, req)
	}))
	r.mux.HandleFunc("GET /api/audit/export", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceAuditLogs, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAuditReadSession(r.config, r.authorizer, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAuditLoggingValue, RequireScope(config.ScopeAuditRead, r.withAuditReadActivity(config.AuditReadActivityExport, retainResponseAuthority(r.config, config.ScopeAuditRead, false, responseMediaAudit, auditAdminEndpoints.HandleExportEvents))))(w, req)
	}))
	r.mux.HandleFunc("GET /api/audit/summary", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceAuditLogs, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAuditReadSession(r.config, r.authorizer, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAuditLoggingValue, RequireScope(config.ScopeAuditRead, r.withAuditReadActivity(config.AuditReadActivitySummary, retainResponseAuthority(r.config, config.ScopeAuditRead, false, responseMediaJSON, auditAdminEndpoints.HandleSummary))))(w, req)
	}))
	r.mux.HandleFunc("GET /api/audit/actions", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceAuditLogs, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAuditReadSession(r.config, r.authorizer, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAuditLoggingValue, RequireScope(config.ScopeAuditRead, r.withAuditReadActivity(config.AuditReadActivityList, retainResponseAuthority(r.config, config.ScopeAuditRead, false, responseMediaJSON, auditHandlers.HandleListUnifiedActionAudits))))(w, req)
	}))
	r.mux.HandleFunc("GET /api/audit/actions/{id}/events", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceAuditLogs, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAuditReadSession(r.config, r.authorizer, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAuditLoggingValue, RequireScope(config.ScopeAuditRead, r.withAuditReadActivity(config.AuditReadActivityList, retainResponseAuthority(r.config, config.ScopeAuditRead, false, responseMediaJSON, auditHandlers.HandleListUnifiedActionLifecycleEvents))))(w, req)
	}))
	r.mux.HandleFunc("GET /api/audit/exports", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceAuditLogs, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAuditReadSession(r.config, r.authorizer, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAuditLoggingValue, RequireScope(config.ScopeAuditRead, r.withAuditReadActivity(config.AuditReadActivityExport, retainResponseAuthority(r.config, config.ScopeAuditRead, false, responseMediaJSON, auditHandlers.HandleListUnifiedExportAudits))))(w, req)
	}))

	// RBAC routes (Phase 2 - Enterprise feature)
	// Roles and assignments decide who is an instance administrator, so an API
	// token needs full access (*) here: a narrower scope, settings:write
	// included, could otherwise grant the admin role and exceed itself.
	// ensureAdminSession already refuses organization-bound tokens.
	r.mux.HandleFunc("/api/admin/roles", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceUsers, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAdminSession(r.config, w, req) || !ensureLastingRoleAuthority(w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureRBACValue, RequireScope(config.ScopeWildcard, rbacHandlers.HandleRoles))(w, req)
	}))
	r.mux.HandleFunc("/api/admin/roles/", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceUsers, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAdminSession(r.config, w, req) || !ensureLastingRoleAuthority(w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureRBACValue, RequireScope(config.ScopeWildcard, rbacHandlers.HandleRoles))(w, req)
	}))
	r.mux.HandleFunc("/api/admin/users", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceUsers, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAdminSession(r.config, w, req) || !ensureLastingRoleAuthority(w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureRBACValue, RequireScope(config.ScopeWildcard, rbacHandlers.HandleGetUsers))(w, req)
	}))
	r.mux.HandleFunc("/api/admin/users/", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceUsers, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAdminSession(r.config, w, req) || !ensureLastingRoleAuthority(w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureRBACValue, RequireScope(config.ScopeWildcard, rbacHandlers.HandleUserRoleActions))(w, req)
	}))
	rbacAdminEndpoints := resolveRBACAdminEndpoints(
		rbacAdminEndpointAdapter{handlers: rbacHandlers},
		newRBACAdminRuntime(rbacHandlers),
	)
	reportingAdminEndpoints := resolveReportingAdminEndpoints(
		reportingAdminEndpointAdapter{handlers: r.reportingHandlers},
		newReportingAdminRuntime(r.reportingHandlers),
	)
	var reportingScheduleEndpoints extensions.ReportingScheduleAdminEndpoints = reportingAdminEndpointAdapter{handlers: r.reportingHandlers}
	if scheduleEndpoints, ok := reportingAdminEndpoints.(extensions.ReportingScheduleAdminEndpoints); ok {
		reportingScheduleEndpoints = scheduleEndpoints
	}
	// RBAC admin operations (Enterprise feature)
	r.mux.HandleFunc("GET /api/admin/rbac/integrity", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceUsers, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAdminSession(r.config, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureRBACValue, RequireScope(config.ScopeWildcard, rbacAdminEndpoints.HandleIntegrityCheck))(w, req)
	}))
	r.mux.HandleFunc("POST /api/admin/rbac/reset-admin", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceUsers, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAdminSession(r.config, w, req) || !ensureLastingRoleAuthority(w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureRBACValue, RequireScope(config.ScopeWildcard, rbacAdminEndpoints.HandleAdminReset))(w, req)
	}))

	// Advanced Reporting routes. They are org-bound: every report reads only
	// the request organization's inventory and metrics store, and schedules
	// live in that organization's config, so an org manager may use them in
	// their own organization.
	// Slow downloads retain the admitted token/session through output, including
	// extension renderers. Withdrawal does not cancel schedules or other work.
	r.mux.HandleFunc("/api/admin/reports/catalog", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceNodes, func(w http.ResponseWriter, req *http.Request) {
		if !ensureOrgAdminSession(r.config, w, req) {
			return
		}
		RequireScope(config.ScopeSettingsRead, reportingAdminEndpoints.HandleGetReportingCatalog)(w, req)
	}))
	r.mux.HandleFunc("/api/admin/reports/generate", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceNodes, func(w http.ResponseWriter, req *http.Request) {
		if !ensureOrgAdminSession(r.config, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAdvancedReportingValue, RequireScope(config.ScopeSettingsRead, retainResponseAuthority(r.config, config.ScopeSettingsRead, false, responseMediaReport, reportingAdminEndpoints.HandleGenerateReport)))(w, req)
	}))
	r.mux.HandleFunc("/api/admin/reports/generate-multi", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceNodes, func(w http.ResponseWriter, req *http.Request) {
		if !ensureOrgAdminSession(r.config, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAdvancedReportingValue, RequireScope(config.ScopeSettingsRead, retainResponseAuthority(r.config, config.ScopeSettingsRead, false, responseMediaReport, reportingAdminEndpoints.HandleGenerateMultiReport)))(w, req)
	}))
	r.mux.HandleFunc("/api/admin/reports/inventory/vms/export", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceNodes, func(w http.ResponseWriter, req *http.Request) {
		if !ensureOrgAdminSession(r.config, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAdvancedReportingValue, RequireScope(config.ScopeSettingsRead, retainResponseAuthority(r.config, config.ScopeSettingsRead, false, responseMediaReport, reportingAdminEndpoints.HandleExportVMInventory)))(w, req)
	}))
	r.mux.HandleFunc("GET /api/admin/reports/schedules", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceNodes, func(w http.ResponseWriter, req *http.Request) {
		if !ensureOrgAdminSession(r.config, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAdvancedReportingValue, RequireScope(config.ScopeSettingsRead, reportingScheduleEndpoints.HandleListReportSchedules))(w, req)
	}))
	r.mux.HandleFunc("POST /api/admin/reports/schedules", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceNodes, func(w http.ResponseWriter, req *http.Request) {
		if !ensureOrgAdminSession(r.config, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAdvancedReportingValue, RequireScope(config.ScopeSettingsWrite, reportingScheduleEndpoints.HandleCreateReportSchedule))(w, req)
	}))
	r.mux.HandleFunc("PUT /api/admin/reports/schedules/{id}", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceNodes, func(w http.ResponseWriter, req *http.Request) {
		if !ensureOrgAdminSession(r.config, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAdvancedReportingValue, RequireScope(config.ScopeSettingsWrite, reportingScheduleEndpoints.HandleUpdateReportSchedule))(w, req)
	}))
	r.mux.HandleFunc("DELETE /api/admin/reports/schedules/{id}", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceNodes, func(w http.ResponseWriter, req *http.Request) {
		if !ensureOrgAdminSession(r.config, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAdvancedReportingValue, RequireScope(config.ScopeSettingsWrite, reportingScheduleEndpoints.HandleDeleteReportSchedule))(w, req)
	}))
	r.mux.HandleFunc("POST /api/admin/reports/schedules/{id}/run", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceNodes, func(w http.ResponseWriter, req *http.Request) {
		if !ensureOrgAdminSession(r.config, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAdvancedReportingValue, RequireScope(config.ScopeSettingsWrite, reportingScheduleEndpoints.HandleRunReportSchedule))(w, req)
	}))

	// Audit Webhook routes
	r.mux.HandleFunc("/api/admin/webhooks/audit", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceAuditLogs, func(w http.ResponseWriter, req *http.Request) {
		if !ensureAdminSession(r.config, w, req) {
			return
		}
		RequireLicenseFeature(r.licenseHandlers, featureAuditLoggingValue, func(w http.ResponseWriter, req *http.Request) {
			if req.Method == http.MethodGet {
				// The answer is the list of saved addresses, which can carry
				// credentials, so reading settings is not enough for a token.
				RequireScope(config.ScopeSettingsRead, RequireScope(config.ScopeSettingsWrite, auditAdminEndpoints.HandleGetWebhooks))(w, req)
			} else {
				RequireScope(config.ScopeSettingsWrite, auditAdminEndpoints.HandleUpdateWebhooks)(w, req)
			}
		})(w, req)
	}))
}

type auditAdminEndpointAdapter struct {
	handlers *AuditHandlers
}

var _ extensions.AuditAdminEndpoints = auditAdminEndpointAdapter{}

func (a auditAdminEndpointAdapter) HandleListEvents(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "audit_unavailable", "Audit management is not available", nil)
		return
	}
	a.handlers.HandleListAuditEvents(w, req)
}

func (a auditAdminEndpointAdapter) HandleVerifyEvent(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "audit_unavailable", "Audit management is not available", nil)
		return
	}
	a.handlers.HandleVerifyAuditEvent(w, req)
}

func (a auditAdminEndpointAdapter) HandleExportEvents(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "audit_unavailable", "Audit management is not available", nil)
		return
	}
	a.handlers.HandleExportAuditEvents(w, req)
}

func (a auditAdminEndpointAdapter) HandleSummary(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "audit_unavailable", "Audit management is not available", nil)
		return
	}
	a.handlers.HandleAuditSummary(w, req)
}

func (a auditAdminEndpointAdapter) HandleGetWebhooks(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "audit_unavailable", "Audit management is not available", nil)
		return
	}
	a.handlers.HandleGetWebhooks(w, req)
}

func (a auditAdminEndpointAdapter) HandleUpdateWebhooks(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "audit_unavailable", "Audit management is not available", nil)
		return
	}
	a.handlers.HandleUpdateWebhooks(w, req)
}

type rbacAdminEndpointAdapter struct {
	handlers *RBACHandlers
}

var _ extensions.RBACAdminEndpoints = rbacAdminEndpointAdapter{}

func (a rbacAdminEndpointAdapter) HandleIntegrityCheck(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "rbac_unavailable", "RBAC management is not available", nil)
		return
	}
	a.handlers.HandleRBACIntegrityCheck(w, req)
}

func (a rbacAdminEndpointAdapter) HandleAdminReset(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "rbac_unavailable", "RBAC management is not available", nil)
		return
	}
	a.handlers.HandleRBACAdminReset(w, req)
}

type reportingAdminEndpointAdapter struct {
	handlers *ReportingHandlers
}

var _ extensions.ReportingAdminEndpoints = reportingAdminEndpointAdapter{}
var _ extensions.ReportingScheduleAdminEndpoints = reportingAdminEndpointAdapter{}

func (a reportingAdminEndpointAdapter) HandleGetReportingCatalog(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "reporting_unavailable", "Reporting is not available", nil)
		return
	}
	a.handlers.HandleGetReportingCatalog(w, req)
}

func (a reportingAdminEndpointAdapter) HandleGenerateReport(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "reporting_unavailable", "Reporting is not available", nil)
		return
	}
	a.handlers.HandleGenerateReport(w, req)
}

func (a reportingAdminEndpointAdapter) HandleGenerateMultiReport(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "reporting_unavailable", "Reporting is not available", nil)
		return
	}
	a.handlers.HandleGenerateMultiReport(w, req)
}

func (a reportingAdminEndpointAdapter) HandleExportVMInventory(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "reporting_unavailable", "Reporting is not available", nil)
		return
	}
	a.handlers.HandleExportVMInventory(w, req)
}

func (a reportingAdminEndpointAdapter) HandleListReportSchedules(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "reporting_unavailable", "Reporting is not available", nil)
		return
	}
	a.handlers.HandleListReportSchedules(w, req)
}

func (a reportingAdminEndpointAdapter) HandleCreateReportSchedule(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "reporting_unavailable", "Reporting is not available", nil)
		return
	}
	a.handlers.HandleCreateReportSchedule(w, req)
}

func (a reportingAdminEndpointAdapter) HandleUpdateReportSchedule(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "reporting_unavailable", "Reporting is not available", nil)
		return
	}
	a.handlers.HandleUpdateReportSchedule(w, req)
}

func (a reportingAdminEndpointAdapter) HandleDeleteReportSchedule(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "reporting_unavailable", "Reporting is not available", nil)
		return
	}
	a.handlers.HandleDeleteReportSchedule(w, req)
}

func (a reportingAdminEndpointAdapter) HandleRunReportSchedule(w http.ResponseWriter, req *http.Request) {
	if a.handlers == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "reporting_unavailable", "Reporting is not available", nil)
		return
	}
	a.handlers.HandleRunReportSchedule(w, req)
}

func newRBACAdminRuntime(handlers *RBACHandlers) extensions.RBACAdminRuntime {
	return extensions.RBACAdminRuntime{
		GetRequestOrgID:       GetOrgID,
		IsValidOrganizationID: isValidOrganizationID,
		GetClientIP:           GetClientIP,
		ValidateRecoveryToken: func(token, clientIP string) bool {
			store := GetRecoveryTokenStore()
			if store == nil {
				return false
			}
			return store.ValidateRecoveryTokenConstantTime(token, clientIP)
		},
		VerifyIntegrity: func(orgID string) (extensions.RBACIntegrityResult, error) {
			if handlers == nil || handlers.rbacProvider == nil {
				return extensions.RBACIntegrityResult{}, extensions.ErrRBACUnavailable
			}
			result := VerifyRBACIntegrity(handlers.rbacProvider, orgID)
			return extensions.RBACIntegrityResult(result), nil
		},
		ResetAdminRole: func(orgID, username string) error {
			if handlers == nil || handlers.rbacProvider == nil {
				return extensions.ErrRBACUnavailable
			}
			return ResetAdminRole(handlers.rbacProvider, orgID, username)
		},
		WriteError: writeErrorResponse,
	}
}

func newAuditAdminRuntime() extensions.AuditAdminRuntime {
	return extensions.AuditAdminRuntime{
		GetRequestOrgID:    GetOrgID,
		ResolveLogger:      getLoggerForOrg,
		IsPersistentLogger: isPersistentLogger,
		ValidateWebhookURL: validateWebhookURL,
		WriteError:         writeErrorResponse,
	}
}

func newReportingAdminRuntime(handlers *ReportingHandlers) extensions.ReportingAdminRuntime {
	runtime := extensions.ReportingAdminRuntime{
		GetEngine:        reporting.GetEngine,
		GetRequestOrgID:  GetOrgID,
		SanitizeFilename: sanitizeFilename,
		WriteError:       writeErrorResponse,
	}

	if handlers == nil {
		return runtime
	}

	runtime.GetStateSnapshot = handlers.getRuntimeStateSnapshot
	runtime.ListBackupsForResource = handlers.listBackupsForReport

	return runtime
}
