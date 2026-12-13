import { describe, expect, it } from 'vitest';

import {
  formatWorkspaceAge,
  isWorkspaceHealthCheckStale,
  workspaceActiveAlertBadgeLabel,
  workspaceActiveAlertBadgeState,
  workspaceActiveAlertsFactCopy,
  workspaceActiveAlertsUpdatedLabel,
  workspaceActiveAlertTitle,
  workspaceGuidanceCopy,
  workspaceHealthLabel,
  workspaceHealthState,
  workspaceHealthTitle,
  workspaceIdentityCopy,
  workspaceLastAgentAge,
  workspaceRowNote,
  workspaceSetupDiagnostics,
  workspaceOutputsTargetPath,
  workspaceSetupGuide,
  workspaceSetupLabel,
  workspaceSetupNextStep,
  workspaceSetupSteps,
  workspaceSetupState,
  workspaceStatusCopy,
} from './workspace_presentation';
import type { PortalWorkspaceSummary } from './types';

function createWorkspace(overrides: Partial<PortalWorkspaceSummary> = {}): PortalWorkspaceSummary {
  return {
    id: 'ws_1',
    display_name: 'Alpha Workspace',
    state: 'active',
    healthy: true,
    health_status: 'healthy',
    ...overrides,
  };
}

describe('workspace presentation', function() {
  it('derives consistent literal copy for healthy, pending, unhealthy, and suspended workspaces', function() {
    var healthy = createWorkspace({ setup_status: 'ready' });
    var checking = createWorkspace({ healthy: false, health_status: 'checking' });
    var unhealthy = createWorkspace({ healthy: false, health_status: 'unhealthy' });
    var suspended = createWorkspace({ state: 'suspended', health_status: 'healthy' });

    expect(workspaceHealthState(healthy)).toBe('healthy');
    expect(workspaceStatusCopy(healthy)).toBe('Latest health check is healthy.');
    expect(workspaceHealthLabel(healthy)).toBe('Healthy');
    expect(workspaceRowNote(healthy)).toBe('Ready');

    expect(workspaceHealthState(checking)).toBe('checking');
    expect(workspaceStatusCopy(checking)).toBe('Latest health check is still pending.');
    expect(workspaceHealthLabel(checking)).toBe('Checking');
    expect(workspaceRowNote(checking)).toBe('Health check pending');

    expect(workspaceHealthState(unhealthy)).toBe('unhealthy');
    expect(workspaceStatusCopy(unhealthy)).toBe('Latest health check is unhealthy.');
    expect(workspaceHealthLabel(unhealthy)).toBe('Unhealthy');
    expect(workspaceRowNote(unhealthy)).toBe('Unhealthy');

    expect(workspaceStatusCopy(suspended)).toBe('This workspace is suspended.');
    expect(workspaceRowNote(suspended)).toBe('Suspended');
  });

  it('uses literal setup guidance instead of commentary', function() {
    expect(workspaceGuidanceCopy(createWorkspace({ setup_status: 'ready' }))).toBe('Open the workspace when you need to work inside this client boundary.');
    expect(workspaceGuidanceCopy(createWorkspace())).toBe('Open the workspace or install agents from the workspace-bound setup path.');
    expect(workspaceGuidanceCopy(createWorkspace({ healthy: false, health_status: 'checking' }))).toBe('This workspace is active. The latest health check is still pending, but the workspace can still own agent install commands.');
    expect(workspaceGuidanceCopy(createWorkspace({ healthy: false, health_status: 'unhealthy' }))).toBe('The latest health check is unhealthy. Review the current state before suspending or deleting this workspace.');
    expect(workspaceGuidanceCopy(createWorkspace({ state: 'suspended', health_status: 'healthy' }))).toBe('This workspace is suspended. The remaining destructive action here is deletion.');
  });

  it('derives setup state from explicit status and optional setup counts', function() {
    expect(workspaceSetupState(createWorkspace())).toBe('setup_path');
    expect(workspaceSetupLabel(createWorkspace())).toBe('Setup path');
    expect(workspaceRowNote(createWorkspace())).toBe('Setup path ready');
    expect(workspaceSetupNextStep(createWorkspace({ setup_status: 'install_agents' }))).toBe('Install the first agent from this workspace so client data lands in the isolated workspace boundary.');
    expect(workspaceSetupState(createWorkspace({ agent_count: 0 }))).toBe('install_agents');
    expect(workspaceSetupState(createWorkspace({ setup_status: 'setup_path', agent_count: 0 }))).toBe('install_agents');
    expect(workspaceSetupState(createWorkspace({ agent_count: 1, alert_route_count: 0, report_schedule_count: 0 }))).toBe('configure_outputs');
    expect(workspaceSetupState(createWorkspace({ agent_count: 1, alert_route_count: 1, report_schedule_count: 1 }))).toBe('ready');
    expect(workspaceSetupState(createWorkspace({ state: 'failed', healthy: false, health_status: 'unhealthy' }))).toBe('review');
  });

  it('explains setup blockers from backend-owned diagnostic facts', function() {
    var install = createWorkspace({
      agent_count: 0,
      agent_token_count: 1,
      unused_agent_token_count: 1,
      alert_route_count: 0,
      report_schedule_count: 0,
    });
    expect(workspaceSetupGuide(install).title).toBe('Install the first agent');
    expect(workspaceSetupGuide(install).primaryAction).toBe('install');
    expect(workspaceSetupDiagnostics(install)).toContain('Agent install token exists, but no reporting agent has checked in yet.');
    expect(workspaceIdentityCopy(install)).toContain('Hostnames can repeat across clients');

    var outputs = createWorkspace({
      agent_count: 1,
      alert_route_count: 0,
      disabled_alert_route_count: 1,
      report_schedule_count: 0,
      disabled_report_schedule_count: 1,
    });
    expect(workspaceSetupGuide(outputs).title).toBe('Configure alerts and reports');
    expect(workspaceSetupGuide(outputs).primaryAction).toBe('outputs');
    expect(workspaceSetupDiagnostics(outputs)).toContain('Alert route configuration exists, but no route is enabled.');
    expect(workspaceSetupDiagnostics(outputs)).toContain('Report schedule exists, but no schedule is enabled.');
  });

  it('sends the outputs step to whichever output is still missing', function() {
    var needsAlerts = createWorkspace({ agent_count: 1, alert_route_count: 0, report_schedule_count: 1 });
    expect(workspaceSetupGuide(needsAlerts).title).toBe('Configure alert routes');
    expect(workspaceSetupGuide(needsAlerts).primaryLabel).toBe('Set up alerts');
    expect(workspaceOutputsTargetPath(needsAlerts)).toBe('/alerts/notifications');

    var needsBoth = createWorkspace({ agent_count: 1, alert_route_count: 0, report_schedule_count: 0 });
    expect(workspaceSetupGuide(needsBoth).primaryLabel).toBe('Set up alerts');
    expect(workspaceOutputsTargetPath(needsBoth)).toBe('/alerts/notifications');

    var needsReports = createWorkspace({ agent_count: 1, alert_route_count: 1, report_schedule_count: 0 });
    expect(workspaceSetupGuide(needsReports).title).toBe('Schedule reports');
    expect(workspaceSetupGuide(needsReports).primaryLabel).toBe('Open reports');
    expect(workspaceOutputsTargetPath(needsReports)).toBe('/settings/support/reporting');
  });

  it('does not offer the account roster as client access', function() {
    var access = workspaceSetupSteps(createWorkspace({ agent_count: 1 })).find(function(step) {
      return step.id === 'access';
    });
    expect(access?.detail).toContain('every client');
    expect(access?.detail).not.toContain('client users');
  });

  it('builds a guided setup step model from the same readiness rules', function() {
    var steps = workspaceSetupSteps(createWorkspace({
      agent_count: 1,
      alert_route_count: 1,
      report_schedule_count: 0,
    }));

    expect(steps.map(function(step) { return step.id; })).toEqual(['workspace', 'agent', 'alerts', 'reports', 'access']);
    expect(steps.find(function(step) { return step.id === 'agent'; })?.tone).toBe('done');
    expect(steps.find(function(step) { return step.id === 'alerts'; })?.tone).toBe('done');
    expect(steps.find(function(step) { return step.id === 'reports'; })?.tone).toBe('next');
  });

  it('flags active workspaces with stale health checks instead of showing false green', function() {
    var now = new Date('2026-12-13T12:00:00Z');
    var fresh = createWorkspace({
      setup_status: 'ready',
      agent_count: 3,
      alert_route_count: 1,
      report_schedule_count: 1,
      last_health_check: '2026-12-13T11:58:00Z',
    });
    var stale = createWorkspace({
      setup_status: 'ready',
      agent_count: 3,
      alert_route_count: 1,
      report_schedule_count: 1,
      last_health_check: '2026-12-13T11:42:00Z',
    });
    var oldUnhealthy = createWorkspace({
      healthy: false,
      health_status: 'unhealthy',
      last_health_check: '2026-12-13T11:00:00Z',
    });
    var oldSuspended = createWorkspace({
      state: 'suspended',
      healthy: true,
      health_status: 'healthy',
      last_health_check: '2026-12-10T12:00:00Z',
    });

    expect(isWorkspaceHealthCheckStale(fresh, now)).toBe(false);
    expect(workspaceHealthState(fresh, now)).toBe('healthy');
    expect(workspaceHealthLabel(fresh, now)).toBe('Healthy');
    expect(workspaceHealthTitle(fresh, now)).toBe('Healthy · checked 2m ago');
    expect(workspaceStatusCopy(fresh, now)).toBe('Latest health check is healthy (2m ago).');
    expect(workspaceSetupState(fresh, now)).toBe('ready');

    expect(isWorkspaceHealthCheckStale(stale, now)).toBe(true);
    expect(workspaceHealthState(stale, now)).toBe('stale');
    expect(workspaceHealthLabel(stale, now)).toBe('Stale · 18m');
    expect(workspaceHealthTitle(stale, now)).toBe('Last health check was healthy 18m ago (stale)');
    expect(workspaceStatusCopy(stale, now)).toBe('Last health check was healthy 18m ago. Health checks have stopped updating.');
    expect(workspaceRowNote(stale, now)).toBe('Health check stale (18m ago)');
    expect(workspaceSetupState(stale, now)).toBe('review');
    expect(workspaceSetupDiagnostics(stale, now)).toContain('Last health check was healthy 18m ago. Health checks have stopped updating.');
    expect(workspaceGuidanceCopy(stale, now)).toContain('Health checks have stopped updating.');

    expect(workspaceHealthState(oldUnhealthy, now)).toBe('unhealthy');
    expect(workspaceHealthLabel(oldUnhealthy, now)).toBe('Unhealthy');
    expect(workspaceHealthTitle(oldUnhealthy, now)).toBe('Unhealthy · checked 1h ago');

    expect(isWorkspaceHealthCheckStale(oldSuspended, now)).toBe(false);
    expect(workspaceHealthState(oldSuspended, now)).toBe('healthy');
  });

  it('formats relative ages concisely across minutes, hours, and days', function() {
    var now = new Date('2026-12-13T12:00:00Z');
    expect(formatWorkspaceAge('2026-12-13T11:59:30Z', now)).toBe('<1m');
    expect(formatWorkspaceAge('2026-12-13T11:46:00Z', now)).toBe('14m');
    expect(formatWorkspaceAge('2026-12-12T18:00:00Z', now)).toBe('18h');
    expect(formatWorkspaceAge('2026-12-10T12:00:00Z', now)).toBe('3d');
    expect(formatWorkspaceAge('', now)).toBe('');

    expect(workspaceActiveAlertsUpdatedLabel(createWorkspace({ active_alerts_updated_at: '2026-12-12T18:00:00Z' }), now)).toBe('as of 18h ago');
    expect(workspaceActiveAlertsUpdatedLabel(createWorkspace({ active_alerts_updated_at: '2026-12-10T12:00:00Z' }), now)).toBe('as of 3d ago');
    expect(workspaceLastAgentAge(createWorkspace({ last_agent_seen_at: '2026-12-13T11:38:00Z' }), now)).toBe('22m');
  });

  it('qualifies zero-alert snapshots on stale, unhealthy, and non-active workspaces while preserving live incidents', function() {
    var now = new Date('2026-12-13T12:00:00Z');
    var healthyQuiet = createWorkspace({
      active_critical_alert_count: 0,
      active_warning_alert_count: 0,
      active_alerts_updated_at: '2026-12-13T11:56:00Z',
      last_health_check: '2026-12-13T11:59:00Z',
    });
    var healthyCritical = createWorkspace({
      active_critical_alert_count: 2,
      active_warning_alert_count: 1,
      active_alerts_updated_at: '2026-12-13T11:55:00Z',
      last_health_check: '2026-12-13T11:59:00Z',
    });
    var staleQuiet = createWorkspace({
      active_critical_alert_count: 0,
      active_warning_alert_count: 0,
      active_alerts_updated_at: '2026-12-12T18:00:00Z',
      last_health_check: '2026-12-13T11:42:00Z',
    });
    var staleCritical = createWorkspace({
      active_critical_alert_count: 2,
      active_warning_alert_count: 0,
      active_alerts_updated_at: '2026-12-13T11:35:00Z',
      last_health_check: '2026-12-13T11:42:00Z',
    });
    var unhealthyQuiet = createWorkspace({
      healthy: false,
      health_status: 'unhealthy',
      active_critical_alert_count: 0,
      active_warning_alert_count: 0,
      active_alerts_updated_at: '2026-12-13T08:00:00Z',
      last_health_check: '2026-12-13T11:59:00Z',
    });
    var suspendedQuiet = createWorkspace({
      state: 'suspended',
      healthy: false,
      health_status: 'unhealthy',
      active_critical_alert_count: 0,
      active_warning_alert_count: 0,
      active_alerts_updated_at: '2026-12-01T08:00:00Z',
      last_health_check: '2026-12-01T08:00:00Z',
    });
    var unknown = createWorkspace();

    expect(workspaceActiveAlertBadgeState(healthyQuiet, now)).toBe('quiet');
    expect(workspaceActiveAlertBadgeLabel(healthyQuiet, now)).toBe('0 active alerts');
    expect(workspaceActiveAlertTitle(healthyQuiet, now)).toBe('0 active alerts · as of 4m ago');
    expect(workspaceActiveAlertsFactCopy(healthyQuiet, now)).toBe('0 active alerts · 4m ago');

    expect(workspaceActiveAlertBadgeState(healthyCritical, now)).toBe('critical');
    expect(workspaceActiveAlertBadgeLabel(healthyCritical, now)).toBe('2 critical, 1 warning');
    expect(workspaceActiveAlertTitle(healthyCritical, now)).toBe('2 critical, 1 warning · as of 5m ago');
    expect(workspaceActiveAlertsFactCopy(healthyCritical, now)).toBe('2 critical, 1 warning · 5m ago');

    expect(workspaceActiveAlertBadgeState(staleQuiet, now)).toBe('unverified');
    expect(workspaceActiveAlertBadgeLabel(staleQuiet, now)).toBe('Last: 0 alerts');
    expect(workspaceActiveAlertTitle(staleQuiet, now)).toBe('Last recorded: 0 active alerts · as of 18h ago (health check stale)');
    expect(workspaceActiveAlertsFactCopy(staleQuiet, now)).toBe('Last: 0 alerts · 18h ago');

    expect(workspaceActiveAlertBadgeState(staleCritical, now)).toBe('critical');
    expect(workspaceActiveAlertBadgeLabel(staleCritical, now)).toBe('2 critical');
    expect(workspaceActiveAlertTitle(staleCritical, now)).toBe('Last recorded: 2 critical · as of 25m ago (health check stale)');
    expect(workspaceActiveAlertsFactCopy(staleCritical, now)).toBe('2 critical · 25m ago');

    expect(workspaceActiveAlertBadgeState(unhealthyQuiet, now)).toBe('unverified');
    expect(workspaceActiveAlertBadgeLabel(unhealthyQuiet, now)).toBe('Last: 0 alerts');
    expect(workspaceActiveAlertTitle(unhealthyQuiet, now)).toBe('Last recorded: 0 active alerts · as of 4h ago (health check unhealthy)');

    expect(workspaceActiveAlertBadgeState(suspendedQuiet, now)).toBe('paused');
    expect(workspaceActiveAlertBadgeLabel(suspendedQuiet, now)).toBe('Last: 0 alerts');
    expect(workspaceActiveAlertTitle(suspendedQuiet, now)).toBe('Last recorded: 0 active alerts · as of 12d ago (workspace suspended)');

    expect(workspaceActiveAlertBadgeState(unknown, now)).toBe('unknown');
    expect(workspaceActiveAlertBadgeLabel(unknown, now)).toBe('-');
    expect(workspaceActiveAlertTitle(unknown, now)).toBe('No alert data yet');
    expect(workspaceActiveAlertsFactCopy(unknown, now)).toBe('No alert data yet');
  });
});
