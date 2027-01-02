import type { PortalWorkspaceSummary } from './types';
import { getPortalServerDate } from './server_clock';

export type PortalWorkspaceAction = 'suspend' | 'resume' | 'delete';
export type WorkspaceHealthState = 'paused' | 'healthy' | 'stale' | 'checking' | 'unhealthy';
export type WorkspaceSetupState = 'ready' | 'setup_path' | 'install_agents' | 'configure_outputs' | 'review';
export type WorkspaceSetupStepID = 'workspace' | 'agent' | 'alerts' | 'reports' | 'access';
export type WorkspaceSetupStepTone = 'done' | 'next' | 'pending' | 'blocked' | 'available';
export type WorkspaceAlertState = 'critical' | 'warning' | 'quiet' | 'unknown';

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

// Pausing is the workspace state an owner or admin sets here. A suspension is set
// on the server and refuses the client's people and agents.
export function isWorkspaceSuspended(workspace: PortalWorkspaceSummary): boolean {
  return workspace.org_status === 'suspended' || workspace.org_status === 'pending_deletion';
}

export function workspaceStateLabel(workspace: PortalWorkspaceSummary): string {
  var state = String(workspace.state || '');
  if (state === 'active' || state === 'suspended') {
    if (workspace.org_status === 'suspended') return 'Suspended';
    if (workspace.org_status === 'pending_deletion') return 'Deletion requested';
    return state === 'active' ? 'Active' : 'Paused';
  }
  return state.charAt(0).toUpperCase() + state.slice(1);
}

export function workspaceActions(workspace: PortalWorkspaceSummary): PortalWorkspaceAction[] {
  if (workspace.state === 'active') return ['suspend'];
  if (workspace.state === 'suspended') return ['resume', 'delete'];
  if (workspace.state === 'failed') return ['delete'];
  return [];
}

export function workspaceActionConfirmation(action: PortalWorkspaceAction, entity: string, name: string): string {
  if (action === 'suspend') {
    return 'Pause ' + entity + ' "' + name + '"?\n\nIt can\'t be opened from here, and health checks and upgrades stop until you resume it. Its agents keep reporting and it can still send alerts.';
  }
  if (action === 'resume') return 'Resume ' + entity + ' "' + name + '"?';
  return 'Delete ' + entity + ' "' + name + '"?\n\nIts monitoring stops now. You can\'t undo this here. Remove its agents from their machines too.';
}

function suspendedCopy(workspace: PortalWorkspaceSummary, entity: string): string {
  return workspace.org_status === 'pending_deletion'
    ? 'Deletion was requested inside this ' + entity + '. Its people and agents are refused.'
    : 'This ' + entity + ' is suspended. Its people and agents are refused, and its data is kept.';
}

export function workspaceParkedCopy(workspace: PortalWorkspaceSummary, entity: string): string {
  if (isWorkspaceSuspended(workspace)) return suspendedCopy(workspace, entity);
  if (workspace.state === 'suspended') return 'This ' + entity + ' is paused. Health checks and upgrades are off. Its agents keep reporting.';
  return '';
}

function parseTimestampMs(value?: string): number | null {
  if (!value) return null;
  var ms = Date.parse(String(value));
  return Number.isNaN(ms) ? null : ms;
}

export function formatWorkspaceAge(value?: string, now = getPortalServerDate()): string {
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

export function workspaceHealthCheckAge(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): string {
  return formatWorkspaceAge(workspace.last_health_check, now);
}

export function workspaceLastAgentAge(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): string {
  return formatWorkspaceAge(workspace.last_agent_seen_at, now);
}

export function isWorkspaceHealthCheckStale(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): boolean {
  if (String(workspace.state || '') !== 'active') return false;
  var checkedAt = parseTimestampMs(workspace.last_health_check);
  if (checkedAt === null) return false;
  return now.getTime() - checkedAt > WORKSPACE_HEALTH_STALE_MS;
}

export function workspaceHealthState(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): WorkspaceHealthState {
  // Only active workspaces are checked, so an older result says nothing now.
  if (workspace.state === 'suspended') return 'paused';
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

export function workspaceStatusCopy(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): string {
  var status = workspaceHealthState(workspace, now);
  var state = String(workspace.state || '');
  var checkAge = workspaceHealthCheckAge(workspace, now);
  var parked = workspaceParkedCopy(workspace, 'workspace');
  if (parked) return parked;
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

export function workspaceHealthLabel(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): string {
  var status = workspaceHealthState(workspace, now);
  var checkAge = workspaceHealthCheckAge(workspace, now);
  if (status === 'stale') {
    return checkAge ? 'Stale · ' + checkAge : 'Stale';
  }
  if (status === 'paused') return 'Not checked';
  if (status === 'healthy') return 'Healthy';
  if (status === 'unhealthy') return 'Unhealthy';
  return 'Checking';
}

export function workspaceHealthTitle(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): string {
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
  if (status === 'paused') return 'Not checked while paused';
  return 'Health check pending';
}

export function workspaceRowNote(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): string {
  var status = workspaceHealthState(workspace, now);
  var state = String(workspace.state || '');
  if (state === 'suspended' || (state === 'active' && isWorkspaceSuspended(workspace))) return workspaceStateLabel(workspace);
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

export function workspaceActiveAlertsUpdatedLabel(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): string {
  var age = formatWorkspaceAge(workspace.active_alerts_updated_at, now);
  if (!age) return 'no alert data yet';
  return 'as of ' + age + ' ago';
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

export function workspaceSetupState(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): WorkspaceSetupState {
  var state = String(workspace.state || '');
  var health = workspaceHealthState(workspace, now);
  if (state !== 'active' || isWorkspaceSuspended(workspace) || health === 'unhealthy' || health === 'stale') return 'review';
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

export function workspaceSetupLabel(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): string {
  switch (workspaceSetupState(workspace, now)) {
    case 'ready':
      return 'Ready';
    case 'install_agents':
      return 'Install agent';
    case 'configure_outputs':
      return 'Configure outputs';
    case 'review':
      return isWorkspaceSuspended(workspace) || workspace.state === 'suspended' ? 'On hold' : 'Review';
    default:
      return 'Setup path';
  }
}

export function workspaceSetupNextStep(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): string {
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

export function workspaceSetupDiagnostics(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): string[] {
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

export function workspaceSetupGuide(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): WorkspaceSetupGuide {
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

export function workspaceSetupSteps(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): WorkspaceSetupStepModel[] {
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

export function workspaceGuidanceCopy(workspace: PortalWorkspaceSummary, now = getPortalServerDate()): string {
  var status = workspaceHealthState(workspace, now);
  var state = String(workspace.state || '');
  if (isWorkspaceSuspended(workspace)) {
    return 'This is set on the server that runs Pulse, not here. Resuming does not lift it.';
  }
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
    return 'The latest health check is unhealthy. Review the current state before pausing or deleting this workspace.';
  }
  if (state === 'suspended') {
    return 'Resume it to open it and restart health checks and upgrades. Delete it if the client has left.';
  }
  return 'Review the current workspace state before taking action on this workspace.';
}
