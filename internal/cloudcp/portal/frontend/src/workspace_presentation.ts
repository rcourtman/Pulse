import type { PortalWorkspaceSummary } from './types';

export type WorkspaceHealthState = 'healthy' | 'stale' | 'checking' | 'unhealthy';
export type WorkspaceSetupState = 'ready' | 'setup_path' | 'install_agents' | 'configure_outputs' | 'review';
export type WorkspaceSetupStepID = 'workspace' | 'agent' | 'alerts' | 'reports' | 'access';
export type WorkspaceSetupStepTone = 'done' | 'next' | 'pending' | 'blocked' | 'available';
export type WorkspaceAlertState = 'critical' | 'warning' | 'quiet' | 'unknown';
export type WorkspaceAlertBadgeState = 'critical' | 'warning' | 'quiet' | 'unverified' | 'paused' | 'unknown';

// Control-plane health_monitor.go checks active client containers every 60s.
// Five missed intervals (5 minutes) without a fresh timestamp means the last
// healthy verdict is stale rather than current.
export const WORKSPACE_HEALTH_STALE_MS = 5 * 60 * 1000;

export interface WorkspaceSetupStepModel {
  id: WorkspaceSetupStepID;
  title: string;
  detail: string;
  tone: WorkspaceSetupStepTone;
  label: string;
}

export interface WorkspaceSetupGuide {
  title: string;
  description: string;
  primaryAction: 'open' | 'install' | 'outputs' | 'access' | 'review';
  primaryLabel: string;
  diagnostics: string[];
}

function parseTimestampMs(value?: string): number | null {
  if (!value) return null;
  var ms = Date.parse(String(value));
  return Number.isNaN(ms) ? null : ms;
}

export function formatWorkspaceAge(value?: string, now = new Date()): string {
  var timestampMs = parseTimestampMs(value);
  if (timestampMs === null) return '';
  var elapsedMs = Math.max(0, now.getTime() - timestampMs);
  var minutes = Math.floor(elapsedMs / 60000);
  if (minutes < 1) return '<1m';
  if (minutes < 60) return String(minutes) + 'm';
  var hours = Math.floor(minutes / 60);
  if (hours < 24) return String(hours) + 'h';
  var days = Math.floor(hours / 24);
  return String(days) + 'd';
}

export function workspaceHealthCheckAge(workspace: PortalWorkspaceSummary, now = new Date()): string {
  return formatWorkspaceAge(workspace.last_health_check, now);
}

export function workspaceLastAgentAge(workspace: PortalWorkspaceSummary, now = new Date()): string {
  return formatWorkspaceAge(workspace.last_agent_seen_at, now);
}

export function isWorkspaceHealthCheckStale(workspace: PortalWorkspaceSummary, now = new Date()): boolean {
  if (String(workspace.state || '') !== 'active') return false;
  var checkedAt = parseTimestampMs(workspace.last_health_check);
  if (checkedAt === null) return false;
  return now.getTime() - checkedAt > WORKSPACE_HEALTH_STALE_MS;
}

export function workspaceHealthState(workspace: PortalWorkspaceSummary, now = new Date()): WorkspaceHealthState {
  var baseStatus: 'healthy' | 'checking' | 'unhealthy';
  if (workspace.health_status === 'healthy' || workspace.health_status === 'checking' || workspace.health_status === 'unhealthy') {
    baseStatus = workspace.health_status;
  } else if (workspace.healthy) {
    baseStatus = 'healthy';
  } else if (workspace.last_health_check) {
    baseStatus = 'unhealthy';
  } else {
    baseStatus = 'checking';
  }
  if (baseStatus === 'healthy' && isWorkspaceHealthCheckStale(workspace, now)) {
    return 'stale';
  }
  return baseStatus;
}

export function workspaceStatusCopy(workspace: PortalWorkspaceSummary, now = new Date()): string {
  var status = workspaceHealthState(workspace, now);
  var state = String(workspace.state || '');
  var checkAge = workspaceHealthCheckAge(workspace, now);
  if (state === 'suspended') return 'This workspace is suspended.';
  if (state === 'failed') return 'This workspace is in a failed state.';
  if (state === 'canceled') return 'This workspace is canceled. Review billing before continuing setup.';
  if (state !== 'active') return 'This workspace is ' + (state || 'in an unknown state') + '. Review its state before continuing setup.';
  if (status === 'stale') {
    return checkAge
      ? 'Last health check was healthy ' + checkAge + ' ago. Health checks have stopped updating.'
      : 'Health checks have stopped updating.';
  }
  if (status === 'healthy') {
    return checkAge
      ? 'Latest health check is healthy (' + checkAge + ' ago).'
      : 'Latest health check is healthy.';
  }
  if (status === 'unhealthy') {
    return checkAge
      ? 'Latest health check is unhealthy (' + checkAge + ' ago).'
      : 'Latest health check is unhealthy.';
  }
  return 'Latest health check is still pending.';
}

export function workspaceHealthLabel(workspace: PortalWorkspaceSummary, now = new Date()): string {
  var status = workspaceHealthState(workspace, now);
  var checkAge = workspaceHealthCheckAge(workspace, now);
  if (status === 'stale') {
    return checkAge ? 'Stale · ' + checkAge : 'Stale';
  }
  if (status === 'healthy') return 'Healthy';
  if (status === 'unhealthy') return 'Unhealthy';
  return 'Checking';
}

export function workspaceHealthTitle(workspace: PortalWorkspaceSummary, now = new Date()): string {
  var status = workspaceHealthState(workspace, now);
  var checkAge = workspaceHealthCheckAge(workspace, now);
  if (status === 'stale') {
    return checkAge
      ? 'Last health check was healthy ' + checkAge + ' ago (stale)'
      : 'Health check is stale';
  }
  if (status === 'healthy') {
    return checkAge ? 'Healthy · checked ' + checkAge + ' ago' : 'Healthy';
  }
  if (status === 'unhealthy') {
    return checkAge ? 'Unhealthy · checked ' + checkAge + ' ago' : 'Unhealthy';
  }
  return 'Health check pending';
}

export function workspaceRowNote(workspace: PortalWorkspaceSummary, now = new Date()): string {
  var status = workspaceHealthState(workspace, now);
  var state = String(workspace.state || '');
  if (state === 'suspended') return 'Suspended';
  if (state === 'failed') return 'Failed';
  if (state !== 'active') return state === 'canceled' ? 'Canceled' : 'Review state';
  if (status === 'checking') return 'Health check pending';
  if (status === 'stale') {
    var checkAge = workspaceHealthCheckAge(workspace, now);
    return checkAge ? 'Health check stale (' + checkAge + ' ago)' : 'Health check stale';
  }
  if (status === 'unhealthy') return 'Unhealthy';
  var setup = workspaceSetupState(workspace, now);
  if (setup === 'ready') return 'Ready';
  if (setup === 'install_agents') return 'Install first agent';
  if (setup === 'configure_outputs') return 'Configure alerts and reports';
  if (setup === 'setup_path') return 'Setup path ready';
  if (setup === 'review') return 'Review';
  return 'Ready';
}

function hasNumber(value: unknown): boolean {
  return typeof value === 'number' && Number.isFinite(value);
}

export function workspaceActiveAlertState(workspace: PortalWorkspaceSummary): WorkspaceAlertState {
  if (!hasNumber(workspace.active_critical_alert_count) || !hasNumber(workspace.active_warning_alert_count)) {
    return 'unknown';
  }
  if (Number(workspace.active_critical_alert_count) > 0) return 'critical';
  if (Number(workspace.active_warning_alert_count) > 0) return 'warning';
  return 'quiet';
}

export function workspaceActiveAlertLabel(workspace: PortalWorkspaceSummary): string {
  var state = workspaceActiveAlertState(workspace);
  if (state === 'unknown') return 'No alert data yet';
  var critical = Number(workspace.active_critical_alert_count || 0);
  var warning = Number(workspace.active_warning_alert_count || 0);
  if (state === 'quiet') return '0 active alerts';
  var parts = [];
  if (critical > 0) parts.push(String(critical) + ' critical');
  if (warning > 0) parts.push(String(warning) + ' warning');
  return parts.join(', ');
}

export function workspaceActiveAlertsUpdatedLabel(workspace: PortalWorkspaceSummary, now = new Date()): string {
  var age = formatWorkspaceAge(workspace.active_alerts_updated_at, now);
  if (!age) return 'no alert data yet';
  return 'as of ' + age + ' ago';
}

export function workspaceAlertSnapshotContext(workspace: PortalWorkspaceSummary, now = new Date()): string {
  var state = String(workspace.state || '');
  if (state === 'suspended') return 'workspace suspended';
  if (state === 'failed') return 'workspace failed';
  if (state === 'canceled') return 'workspace canceled';
  if (state !== 'active') return 'workspace ' + (state || 'inactive');
  var health = workspaceHealthState(workspace, now);
  if (health === 'stale') return 'health check stale';
  if (health === 'unhealthy') return 'health check unhealthy';
  if (health === 'checking') return 'health check pending';
  return '';
}

export function workspaceActiveAlertBadgeState(workspace: PortalWorkspaceSummary, now = new Date()): WorkspaceAlertBadgeState {
  var state = workspaceActiveAlertState(workspace);
  if (state !== 'quiet') return state;
  if (String(workspace.state || '') !== 'active') return 'paused';
  var health = workspaceHealthState(workspace, now);
  if (health === 'stale' || health === 'unhealthy' || health === 'checking') {
    return 'unverified';
  }
  return 'quiet';
}

export function workspaceActiveAlertBadgeLabel(workspace: PortalWorkspaceSummary, now = new Date()): string {
  var badgeState = workspaceActiveAlertBadgeState(workspace, now);
  if (badgeState === 'unknown') return '-';
  if (badgeState === 'unverified' || badgeState === 'paused') return 'Last: 0 alerts';
  return workspaceActiveAlertLabel(workspace);
}

export function workspaceActiveAlertTitle(workspace: PortalWorkspaceSummary, now = new Date()): string {
  var state = workspaceActiveAlertState(workspace);
  if (state === 'unknown') return 'No alert data yet';
  var base = workspaceActiveAlertLabel(workspace);
  var updated = workspaceActiveAlertsUpdatedLabel(workspace, now);
  var context = workspaceAlertSnapshotContext(workspace, now);
  if (context) {
    return 'Last recorded: ' + base + ' · ' + updated + ' (' + context + ')';
  }
  return base + ' · ' + updated;
}

export function workspaceActiveAlertsFactCopy(workspace: PortalWorkspaceSummary, now = new Date()): string {
  var state = workspaceActiveAlertState(workspace);
  if (state === 'unknown') return 'No alert data yet';
  var label = workspaceActiveAlertBadgeLabel(workspace, now);
  var age = formatWorkspaceAge(workspace.active_alerts_updated_at, now);
  return age ? label + ' · ' + age + ' ago' : label;
}

function positiveCount(value: unknown): boolean {
  return hasNumber(value) && Number(value) > 0;
}

function zeroCount(value: unknown): boolean {
  return hasNumber(value) && Number(value) <= 0;
}

function explicitSetupStatus(workspace: PortalWorkspaceSummary): WorkspaceSetupState | '' {
  var value = String(workspace.setup_status || '');
  if (
    value === 'ready' ||
    value === 'setup_path' ||
    value === 'install_agents' ||
    value === 'configure_outputs' ||
    value === 'review'
  ) {
    return value;
  }
  return '';
}

export function workspaceSetupState(workspace: PortalWorkspaceSummary, now = new Date()): WorkspaceSetupState {
  var state = String(workspace.state || '');
  var health = workspaceHealthState(workspace, now);
  if (state !== 'active' || health === 'unhealthy' || health === 'stale') return 'review';
  if (health === 'checking') return 'setup_path';

  var knowsAgentCount = hasNumber(workspace.agent_count);
  var knowsAlertCount = hasNumber(workspace.alert_route_count);
  var knowsReportCount = hasNumber(workspace.report_schedule_count);
  var hasAgents = positiveCount(workspace.agent_count);
  var hasAlerts = positiveCount(workspace.alert_route_count);
  var hasReports = positiveCount(workspace.report_schedule_count);

  if (knowsAgentCount && !hasAgents) return 'install_agents';
  if (hasAgents && ((knowsAlertCount && !hasAlerts) || (knowsReportCount && !hasReports))) {
    return 'configure_outputs';
  }
  if (hasAgents && (!knowsAlertCount || hasAlerts) && (!knowsReportCount || hasReports)) {
    return 'ready';
  }
  var explicit = explicitSetupStatus(workspace);
  if (explicit) return explicit;
  return 'setup_path';
}

export function workspaceSetupLabel(workspace: PortalWorkspaceSummary, now = new Date()): string {
  switch (workspaceSetupState(workspace, now)) {
    case 'ready':
      return 'Ready';
    case 'install_agents':
      return 'Install agent';
    case 'configure_outputs':
      return 'Configure outputs';
    case 'review':
      return 'Review';
    default:
      return 'Setup path';
  }
}

export function workspaceSetupNextStep(workspace: PortalWorkspaceSummary, now = new Date()): string {
  switch (workspaceSetupState(workspace, now)) {
    case 'ready':
      return 'Open the workspace when you need to work inside this client boundary.';
    case 'install_agents':
      return 'Install the first agent from this workspace so client data lands in the isolated workspace boundary.';
    case 'configure_outputs':
      return 'Configure alert routing and reports before treating the client workspace as ready.';
    case 'review':
      return 'Review the workspace state before continuing setup.';
    default:
      return 'Open the workspace or install agents from the workspace-bound setup path.';
  }
}

export function workspaceIdentityCopy(workspace: PortalWorkspaceSummary): string {
  return 'Client workspace boundary: ' + workspace.display_name + '. Hostnames can repeat across clients because agents, alerts, and reports stay scoped to this workspace.';
}

export function workspaceSetupDiagnostics(workspace: PortalWorkspaceSummary, now = new Date()): string[] {
  var setup = workspaceSetupState(workspace, now);
  var diagnostics: string[] = [];
  if (setup === 'ready') {
    diagnostics.push('Reporting agent, enabled alert route, and enabled report schedule are present.');
    return diagnostics;
  }
  if (setup === 'review') {
    diagnostics.push(workspaceStatusCopy(workspace, now));
    return diagnostics;
  }

  if (zeroCount(workspace.agent_count)) {
    if (positiveCount(workspace.unused_agent_token_count) || positiveCount(workspace.agent_token_count)) {
      diagnostics.push('Agent install token exists, but no reporting agent has checked in yet.');
    } else {
      diagnostics.push('No reporting agent has checked in yet.');
    }
  }

  if (positiveCount(workspace.agent_count) && zeroCount(workspace.alert_route_count)) {
    diagnostics.push(
      positiveCount(workspace.disabled_alert_route_count)
        ? 'Alert route configuration exists, but no route is enabled.'
        : 'No enabled alert route is configured yet.',
    );
  }

  if (positiveCount(workspace.agent_count) && zeroCount(workspaceReportScheduleCount(workspace))) {
    diagnostics.push(
      positiveCount(workspace.disabled_report_schedule_count)
        ? 'Report schedule exists, but no schedule is enabled.'
        : 'No enabled report schedule is configured yet.',
    );
  }

  if (!diagnostics.length) {
    diagnostics.push(workspaceSetupNextStep(workspace, now));
  }
  return diagnostics;
}

function workspaceReportScheduleCount(workspace: PortalWorkspaceSummary): unknown {
  return workspace.report_schedule_count;
}

export function workspaceSetupGuide(workspace: PortalWorkspaceSummary, now = new Date()): WorkspaceSetupGuide {
  var setup = workspaceSetupState(workspace, now);
  if (setup === 'ready') {
    return {
      title: 'Ready',
      description: 'Agents, alert routing and reports are set up. Send a test alert and generate a report to check they arrive.',
      primaryAction: 'open',
      primaryLabel: 'Open workspace',
      diagnostics: workspaceSetupDiagnostics(workspace, now),
    };
  }
  if (setup === 'review') {
    return {
      title: 'Review workspace state',
      description: 'Resolve the workspace state before continuing client setup.',
      primaryAction: 'review',
      primaryLabel: 'Review workspace',
      diagnostics: workspaceSetupDiagnostics(workspace, now),
    };
  }
  if (setup === 'install_agents') {
    return {
      title: 'Install the first agent',
      description: 'Start inside this isolated client workspace so the first reporting token and future hostnames stay scoped to the client.',
      primaryAction: 'install',
      primaryLabel: 'Install agents',
      diagnostics: workspaceSetupDiagnostics(workspace, now),
    };
  }
  if (setup === 'configure_outputs') {
    var needsAlerts = zeroCount(workspace.alert_route_count);
    var needsReports = zeroCount(workspaceReportScheduleCount(workspace));
    return {
      title: needsAlerts && needsReports ? 'Configure alerts and reports' : needsAlerts ? 'Configure alert routes' : 'Schedule reports',
      description: 'Finish the output side before this workspace leaves onboarding.',
      primaryAction: 'outputs',
      primaryLabel: workspaceOutputsActionLabel(workspace),
      diagnostics: workspaceSetupDiagnostics(workspace, now),
    };
  }
  return {
    title: 'Follow the setup path',
    description: 'Open the client workspace and continue the next setup task from there.',
    primaryAction: 'install',
    primaryLabel: 'Open setup',
    diagnostics: workspaceSetupDiagnostics(workspace, now),
  };
}

export function workspaceSetupSteps(workspace: PortalWorkspaceSummary, now = new Date()): WorkspaceSetupStepModel[] {
  var setup = workspaceSetupState(workspace, now);
  var state = String(workspace.state || '');
  var isActive = state === 'active';
  var hasAgents = positiveCount(workspace.agent_count) || setup === 'configure_outputs' || setup === 'ready';
  var hasAlerts = positiveCount(workspace.alert_route_count);
  var hasReports = positiveCount(workspaceReportScheduleCount(workspace));

  return [
    {
      id: 'workspace',
      title: 'Create workspace',
      detail: 'Separate client boundary created.',
      tone: state ? 'done' : 'pending',
      label: state ? 'Done' : 'Pending',
    },
    {
      id: 'agent',
      title: 'Install first agent',
      detail: 'First reporting agent checks in inside this workspace.',
      tone: hasAgents ? 'done' : setup === 'review' || !isActive ? 'blocked' : 'next',
      label: hasAgents ? 'Done' : setup === 'review' || !isActive ? 'Review' : 'Next',
    },
    {
      id: 'alerts',
      title: 'Configure alert routes',
      detail: 'Enabled notification route exists for this client.',
      tone: hasAlerts ? 'done' : setup === 'review' ? 'blocked' : isActive && hasAgents ? 'next' : 'pending',
      label: hasAlerts ? 'Done' : setup === 'review' ? 'Review' : isActive && hasAgents ? 'Next' : 'Pending',
    },
    {
      id: 'reports',
      title: 'Schedule reports',
      detail: 'Enabled report schedule exists for client reporting.',
      tone: hasReports ? 'done' : setup === 'review' ? 'blocked' : isActive && hasAgents && hasAlerts ? 'next' : 'pending',
      label: hasReports ? 'Done' : setup === 'review' ? 'Review' : isActive && hasAgents && hasAlerts ? 'Next' : 'Pending',
    },
    {
      id: 'access',
      title: 'Review access',
      detail: 'Anyone added to Access can see every client, so add your own staff only.',
      tone: 'available',
      label: 'Available',
    },
  ];
}

const WORKSPACE_ALERTS_TARGET_PATH = '/alerts/notifications';
const WORKSPACE_REPORTS_TARGET_PATH = '/settings/support/reporting';

function workspaceNeedsAlertRoutes(workspace: PortalWorkspaceSummary): boolean {
  return zeroCount(workspace.alert_route_count);
}

export function workspaceOutputsTargetPath(workspace: PortalWorkspaceSummary): string {
  return workspaceNeedsAlertRoutes(workspace) ? WORKSPACE_ALERTS_TARGET_PATH : WORKSPACE_REPORTS_TARGET_PATH;
}

export function workspaceOutputsActionLabel(workspace: PortalWorkspaceSummary): string {
  return workspaceNeedsAlertRoutes(workspace) ? 'Set up alerts' : 'Open reports';
}

export function workspaceGuidanceCopy(workspace: PortalWorkspaceSummary, now = new Date()): string {
  var status = workspaceHealthState(workspace, now);
  var state = String(workspace.state || '');
  if (state === 'active' && status === 'healthy') {
    return workspaceSetupNextStep(workspace, now);
  }
  if (state === 'active' && status === 'stale') {
    return 'Health checks have stopped updating. Review the workspace runtime before relying on this status or taking destructive action.';
  }
  if (state === 'active' && status === 'checking') {
    return 'This workspace is active. The latest health check is still pending, but the workspace can still own agent install commands.';
  }
  if (status === 'unhealthy') {
    return 'The latest health check is unhealthy. Review the current state before suspending or deleting this workspace.';
  }
  if (state === 'suspended') {
    return 'This workspace is suspended. The remaining destructive action here is deletion.';
  }
  return 'Review the current workspace state before taking action on this workspace.';
}
