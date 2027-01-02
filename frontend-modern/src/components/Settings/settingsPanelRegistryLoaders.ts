import { lazy } from '@/utils/lazyView';

export const SETTINGS_PANEL_REGISTRY_LOADERS = {
  AvailabilitySettingsPanel: lazy(() =>
    import('./AvailabilitySettingsPanel').then((m) => ({ default: m.AvailabilitySettingsPanel })),
  ),
  APIAccessPanel: lazy(() =>
    import('./APIAccessPanel').then((m) => ({ default: m.APIAccessPanel })),
  ),
  CloudCompanionPanel: lazy(() =>
    import('./CloudCompanionPanel').then((m) => ({ default: m.CloudCompanionPanel })),
  ),
  DiagnosticsPanel: lazy(() =>
    import('./DiagnosticsPanel').then((m) => ({ default: m.DiagnosticsPanel })),
  ),
  DataHandlingPanel: lazy(() =>
    import('./DataHandlingPanel').then((m) => ({ default: m.DataHandlingPanel })),
  ),
  AuditLogPanel: lazy(() => import('./AuditLogPanel')),
  AuditWebhookPanel: lazy(() =>
    import('./AuditWebhookPanel').then((m) => ({ default: m.AuditWebhookPanel })),
  ),
  BillingAdminPanel: lazy(() => import('./BillingAdminPanel')),
  InfrastructureWorkspace: lazy(() =>
    import('./InfrastructureWorkspace').then((m) => ({ default: m.InfrastructureWorkspace })),
  ),
  NetworkSettingsPanel: lazy(() =>
    import('./NetworkSettingsPanel').then((m) => ({ default: m.NetworkSettingsPanel })),
  ),
  OrganizationAccessPanel: lazy(() => import('./OrganizationAccessPanel')),
  OrganizationBillingPanel: lazy(() => import('./OrganizationBillingPanel')),
  OrganizationOverviewPanel: lazy(() => import('./OrganizationOverviewPanel')),
  OrganizationSharingPanel: lazy(() => import('./OrganizationSharingPanel')),
  RecoverySettingsPanel: lazy(() =>
    import('./RecoverySettingsPanel').then((m) => ({ default: m.RecoverySettingsPanel })),
  ),
  ReportingPanel: lazy(() =>
    import('./ReportingPanel').then((m) => ({ default: m.ReportingPanel })),
  ),
  RelaySettingsPanel: lazy(() =>
    import('./RelaySettingsPanel').then((m) => ({ default: m.RelaySettingsPanel })),
  ),
  RolesPanel: lazy(() => import('./RolesPanel')),
  SecurityAuthPanel: lazy(() =>
    import('./SecurityAuthPanel').then((m) => ({ default: m.SecurityAuthPanel })),
  ),
  SecurityOverviewPanel: lazy(() =>
    import('./SecurityOverviewPanel').then((m) => ({ default: m.SecurityOverviewPanel })),
  ),
  SystemLogsPanel: lazy(() =>
    import('./SystemLogsPanel').then((m) => ({ default: m.SystemLogsPanel })),
  ),
  UpdatesSettingsPanel: lazy(() =>
    import('./UpdatesSettingsPanel').then((m) => ({ default: m.UpdatesSettingsPanel })),
  ),
  UserAssignmentsPanel: lazy(() => import('./UserAssignmentsPanel')),
} as const;
