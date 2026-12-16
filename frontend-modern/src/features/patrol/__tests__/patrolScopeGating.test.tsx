import { Route, Router } from '@solidjs/router';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createRoot, type JSX } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { PatrolAutonomyLevel, PatrolObjective, PatrolSuppressionRule } from '@/api/patrol';
import type { SecurityStatusSettingsCapabilities } from '@/types/config';
import type { Resource } from '@/types/resource';
import { syncSessionCapabilities } from '@/stores/sessionCapabilities';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';

const mocks = vi.hoisted(() => ({
  resources: [] as Resource[],
  getPatrolStatus: vi.fn(),
  getPatrolRunHistory: vi.fn(),
  getPatrolAutonomySettings: vi.fn(),
  triggerPatrolRun: vi.fn(),
  updatePatrolAutonomySettings: vi.fn(),
  createPatrolAutopilotAcknowledgement: vi.fn(),
  revokePatrolAutopilotAcknowledgement: vi.fn(),
  getPatrolObjectives: vi.fn(),
  createPatrolObjective: vi.fn(),
  updatePatrolObjective: vi.fn(),
  deletePatrolObjective: vi.fn(),
  getSuppressionRules: vi.fn(),
  deleteManualSuppressionRule: vi.fn(),
  updateSettings: vi.fn(),
  loadAIRuntimeSettings: vi.fn(),
  syncAIRuntimeSettings: vi.fn(),
  loadRuntimeCapabilities: vi.fn(),
  loadPatrolFindings: vi.fn(),
  loadIntelligenceSummary: vi.fn(),
  loadFindings: vi.fn(),
  loadPendingApprovals: vi.fn(),
}));

vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({
    resources: () => mocks.resources,
    get: () => undefined,
  }),
}));

vi.mock('@/api/patrol', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/patrol')>();
  return {
    ...actual,
    getPatrolStatus: mocks.getPatrolStatus,
    getPatrolRunHistory: mocks.getPatrolRunHistory,
    getPatrolAutonomySettings: mocks.getPatrolAutonomySettings,
    triggerPatrolRun: mocks.triggerPatrolRun,
    updatePatrolAutonomySettings: mocks.updatePatrolAutonomySettings,
    createPatrolAutopilotAcknowledgement: mocks.createPatrolAutopilotAcknowledgement,
    revokePatrolAutopilotAcknowledgement: mocks.revokePatrolAutopilotAcknowledgement,
    getPatrolObjectives: mocks.getPatrolObjectives,
    createPatrolObjective: mocks.createPatrolObjective,
    updatePatrolObjective: mocks.updatePatrolObjective,
    deletePatrolObjective: mocks.deletePatrolObjective,
    getSuppressionRules: mocks.getSuppressionRules,
    deleteManualSuppressionRule: mocks.deleteManualSuppressionRule,
  };
});

vi.mock('@/api/ai', () => ({
  AIAPI: {
    updateSettings: mocks.updateSettings,
  },
}));

vi.mock('@/stores/aiRuntimeState', () => ({
  aiRuntimeSettings: () => null,
  loadAIRuntimeSettings: mocks.loadAIRuntimeSettings,
  syncAIRuntimeSettings: mocks.syncAIRuntimeSettings,
}));

vi.mock('@/stores/license', () => ({
  getRuntimeCapabilityBlock: () => undefined,
  hasFeature: () => true,
  loadRuntimeCapabilities: mocks.loadRuntimeCapabilities,
  runtimeCapabilities: () => undefined,
}));

vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    patrolFindings: [],
    patrolPendingApprovals: [],
    approvalsReadState: 'ready',
    intelligenceSummary: null,
    loadPatrolFindings: mocks.loadPatrolFindings,
    loadIntelligenceSummary: mocks.loadIntelligenceSummary,
    loadFindings: mocks.loadFindings,
    loadPendingApprovals: mocks.loadPendingApprovals,
  },
}));

vi.mock('@/hooks/usePatrolStream', () => ({
  usePatrolStream: () => ({
    isStreaming: () => false,
    phase: () => '',
    currentTool: () => '',
    tokens: () => 0,
  }),
}));

vi.mock('@/components/Settings/ResourcePicker', () => ({
  ResourcePicker: () => <div data-testid="resource-picker" />,
}));

vi.mock('@/utils/toast', () => ({
  showSuccess: vi.fn(),
  showError: vi.fn(),
}));

vi.mock('@/utils/apiClient', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/utils/apiClient')>()),
  getOrgID: () => 'default',
}));

vi.mock('@/components/AI/FindingsPanel', () => ({
  FindingsPanel: (props: {
    patrolModeNudge?: (finding: { severity: string; status: string }) => unknown;
  }) => (
    <div
      data-testid="mock-findings-panel"
      data-has-nudge={String(
        Boolean(props.patrolModeNudge?.({ severity: 'warning', status: 'active' })),
      )}
    />
  ),
}));

vi.mock('@/components/patrol', () => ({
  ApprovalBanner: () => null,
  CountdownTimer: (props: { prefix?: string }) => <span>{props.prefix}10m</span>,
  RunHistoryPanel: () => null,
}));

import { PatrolIntelligenceHeader } from '../PatrolIntelligenceHeader';
import { PatrolIntelligenceBanners } from '../PatrolIntelligenceBanners';
import { PatrolIntelligenceWorkspace } from '../PatrolIntelligenceWorkspace';
import { PatrolObjectivesPanel } from '../PatrolObjectivesPanel';
import { PatrolSuppressionRules } from '../PatrolSuppressionRules';
import {
  usePatrolIntelligenceState,
  type PatrolIntelligenceState,
} from '../usePatrolIntelligenceState';

function makeSettingsCapabilities(
  overrides: Partial<SecurityStatusSettingsCapabilities> = {},
): SecurityStatusSettingsCapabilities {
  return {
    infrastructureRead: false,
    availabilityRead: false,
    pulseIntelligenceRead: false,
    diagnosticsRead: false,
    systemLogsRead: false,
    reportingRead: false,
    systemSettingsRead: false,
    patrolRun: false,
    discoveryRead: false,
    actionApprove: false,
    apiAccessRead: false,
    apiAccessWrite: false,
    authenticationRead: false,
    authenticationWrite: false,
    singleSignOnRead: false,
    singleSignOnWrite: false,
    roles: false,
    users: false,
    auditLog: false,
    auditWebhooksRead: false,
    auditWebhooksWrite: false,
    relayRead: false,
    relayWrite: false,
    billingAdmin: false,
    ...overrides,
  };
}

function setViewerSession() {
  syncSessionCapabilities({ sessionCapabilities: { demoMode: false }, tokenScopes: undefined });
  syncSessionPresentationPolicy({
    presentationPolicy: {
      demoMode: false,
      readOnly: false,
      hideCommercial: false,
      hideUpgrade: false,
    },
  });
  syncSessionSettingsCapabilities({
    requiresAuth: true,
    settingsCapabilities: makeSettingsCapabilities(),
  });
}

function setOrgManagerSession() {
  syncSessionCapabilities({ sessionCapabilities: { demoMode: false }, tokenScopes: undefined });
  syncSessionPresentationPolicy({
    presentationPolicy: {
      demoMode: false,
      readOnly: false,
      hideCommercial: false,
      hideUpgrade: false,
    },
  });
  syncSessionSettingsCapabilities({
    requiresAuth: true,
    settingsCapabilities: makeSettingsCapabilities({
      infrastructureRead: true,
      availabilityRead: true,
      reportingRead: true,
    }),
  });
}

function setDemoReadOnlySession() {
  syncSessionCapabilities({ sessionCapabilities: { demoMode: true }, tokenScopes: undefined });
  syncSessionPresentationPolicy({
    presentationPolicy: {
      demoMode: true,
      readOnly: true,
      hideCommercial: true,
      hideUpgrade: true,
    },
  });
  syncSessionSettingsCapabilities({
    requiresAuth: false,
    settingsCapabilities: undefined,
  });
}

function setAdminSession() {
  syncSessionCapabilities({ sessionCapabilities: { demoMode: false }, tokenScopes: undefined });
  syncSessionPresentationPolicy({
    presentationPolicy: {
      demoMode: false,
      readOnly: false,
      hideCommercial: false,
      hideUpgrade: false,
    },
  });
  syncSessionSettingsCapabilities({
    requiresAuth: true,
    settingsCapabilities: makeSettingsCapabilities({
      infrastructureRead: true,
      availabilityRead: true,
      pulseIntelligenceRead: true,
      diagnosticsRead: true,
      systemLogsRead: true,
      reportingRead: true,
      systemSettingsRead: true,
      patrolRun: true,
      discoveryRead: true,
      actionApprove: true,
    }),
  });
}

function makeMockState(
  overrides: {
    autonomyLevel?: PatrolAutonomyLevel;
    setupOnly?: boolean;
    defaultModeApplied?: boolean;
    blocked?: boolean;
    readinessWarning?: boolean;
  } = {},
) {
  const autonomy = overrides.autonomyLevel ?? 'approval';
  return {
    activeTab: () => 'findings',
    autonomyLevel: () => autonomy,
    requestedAutonomyLevel: () => autonomy,
    defaultModeApplied: () => overrides.defaultModeApplied ?? false,
    autopilotStatus: () => null,
    autopilotDialogOpen: () => false,
    setAutopilotDialogOpen: vi.fn(),
    acknowledgeAndActivateAutopilot: vi.fn(),
    revokeAutopilot: vi.fn(),
    autoFixLocked: () => false,
    autoFixCapabilityBlock: () => undefined,
    licenseRuntimeIdentity: () => undefined,
    patrolRunHistory: { value: () => [], loading: () => false },
    displayRunHistory: () => [],
    patrolStatus: () => ({
      runtime_state: overrides.blocked ? 'blocked' : 'active',
      running: false,
      enabled: true,
      last_patrol_at: '2026-12-16T07:00:00Z',
      last_duration_ms: 1000,
      resources_checked: 6,
      findings_count: 0,
      error_count: 0,
      healthy: true,
      interval_ms: 3600000,
      fixed_count: 0,
      summary: { critical: 0, warning: 0, watch: 0, info: 0 },
    }),
    patrolReadiness: () =>
      overrides.setupOnly
        ? {
            status: 'not_ready',
            ready: false,
            cause: 'provider_not_configured',
            summary: 'Connect an AI provider before Patrol can run.',
            checks: [],
          }
        : overrides.readinessWarning
          ? {
              status: 'warning',
              ready: true,
              cause: 'model_slow',
              summary: 'Model latency is elevated.',
              checks: [],
            }
          : null,
    patrolPreflight: () => null,
    patrolLoadError: () => '',
    blockedCause: () => (overrides.blocked ? 'budget_exhausted' : ''),
    blockedReason: () => (overrides.blocked ? 'Monthly AI budget reached.' : ''),
    blockedAt: () => (overrides.blocked ? '2026-12-16T07:00:00Z' : ''),
    showBlockedBanner: () => overrides.blocked ?? false,
    showReadinessBanner: () => overrides.readinessWarning ?? false,
    runtimeState: () => (overrides.blocked ? 'blocked' : 'active'),
    canTriggerPatrol: () => true,
    triggerPatrolDisabledReason: () => '',
    isTriggeringPatrol: () => false,
    manualRunRequested: () => false,
    patrolStream: {
      isStreaming: () => false,
      phase: () => '',
      currentTool: () => '',
      tokens: () => 0,
    },
    patrolEnabledLocal: () => true,
    isTogglingPatrol: () => false,
    isUpdatingAutonomy: () => false,
    shouldShowPatrolSetupOnly: () => overrides.setupOnly ?? false,
    findingsTabBadgeCount: () => 0,
    findingsTabBadgeFindings: () => [],
    findingsFilterOverride: () => undefined,
    selectedRun: () => null,
    selectedRunFindingIds: () => undefined,
    selectedRunHasFindingsSnapshot: () => undefined,
    selectedRunScopeResourceIds: () => undefined,
    intelligenceSummary: () => null,
    historicalRegressionCount: () => 0,
    setActiveTab: vi.fn(),
    setFindingsFilterOverride: vi.fn(),
    setSelectedRun: vi.fn(),
    handleRefreshPatrol: vi.fn(),
    handleRunPatrol: vi.fn(),
    handleTogglePatrol: vi.fn(),
    handleAutonomyChange: vi.fn(),
  } as unknown as PatrolIntelligenceState;
}

const renderInRouter = (component: () => JSX.Element) =>
  render(() => (
    <Router>
      <Route path="*" component={component} />
    </Router>
  ));

const SAMPLE_OBJECTIVE: PatrolObjective = {
  id: 'obj-1',
  brief: 'Keep database backups current',
  optional_context: '',
  scope: { resource_ids: ['vm-101'] },
  status: 'active',
  coverage: {
    state: 'covered',
    reason_code: 'observer_healthy',
    summary: 'Monitored via PBS backup status.',
  },
  revision: 2,
  created_at: '2026-12-10T00:00:00Z',
  updated_at: '2026-12-15T00:00:00Z',
};

const SAMPLE_RULE: PatrolSuppressionRule = {
  id: 'rule_vm-101_backup_1',
  resource_id: 'vm-101',
  resource_name: 'db-primary',
  category: 'backup',
  description: 'Off-site replication handles backups',
  created_from: 'manual',
  created_at: '2026-12-12T00:00:00Z',
};

describe('Patrol session-scope and read-only gating', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.resources = [];
    mocks.getPatrolStatus.mockResolvedValue({
      runtime_state: 'active',
      running: false,
      enabled: false,
      last_duration_ms: 0,
      resources_checked: 4,
      findings_count: 0,
      error_count: 0,
      healthy: true,
      interval_ms: 3600000,
      fixed_count: 0,
      summary: { critical: 0, warning: 0, watch: 0, info: 0 },
    });
    mocks.getPatrolRunHistory.mockResolvedValue([]);
    mocks.getPatrolAutonomySettings.mockResolvedValue({
      requested_autonomy_level: 'approval',
      effective_autonomy_level: 'approval',
      default_mode_applied: false,
      investigation_budget: 15,
      investigation_timeout_sec: 300,
      autopilot_acknowledgement: { code: 'not_requested', active: false, currentVersion: 1 },
    });
    mocks.getPatrolObjectives.mockResolvedValue([SAMPLE_OBJECTIVE]);
    mocks.getSuppressionRules.mockResolvedValue([SAMPLE_RULE]);
    mocks.loadAIRuntimeSettings.mockResolvedValue({ patrol_enabled: true });
    mocks.loadRuntimeCapabilities.mockResolvedValue(undefined);
    mocks.loadPatrolFindings.mockResolvedValue(undefined);
    mocks.loadIntelligenceSummary.mockResolvedValue(undefined);
    mocks.loadFindings.mockResolvedValue(undefined);
    mocks.loadPendingApprovals.mockResolvedValue(undefined);
  });

  afterEach(() => {
    cleanup();
    setAdminSession();
  });

  it('skips admin-only Patrol reads on mount for non-admin viewers and refuses mutations', async () => {
    setViewerSession();

    let state!: PatrolIntelligenceState;
    const dispose = createRoot((fn) => {
      state = usePatrolIntelligenceState();
      return fn;
    });

    await waitFor(() => expect(mocks.getPatrolStatus).toHaveBeenCalled());
    await waitFor(() => expect(state.patrolEnabledLocal()).toBe(false));

    expect(mocks.loadAIRuntimeSettings).not.toHaveBeenCalled();
    expect(mocks.getPatrolAutonomySettings).not.toHaveBeenCalled();
    expect(mocks.loadPendingApprovals).not.toHaveBeenCalled();
    expect(state.patrolLoadError()).toBe('');
    expect(state.canTriggerPatrol()).toBe(false);

    await state.handleTogglePatrol();
    await state.handleRunPatrol();
    await state.handleAutonomyChange('approval');
    await state.acknowledgeAndActivateAutopilot();
    await state.revokeAutopilot();

    expect(mocks.updateSettings).not.toHaveBeenCalled();
    expect(mocks.triggerPatrolRun).not.toHaveBeenCalled();
    expect(mocks.updatePatrolAutonomySettings).not.toHaveBeenCalled();
    expect(mocks.createPatrolAutopilotAcknowledgement).not.toHaveBeenCalled();
    expect(mocks.revokePatrolAutopilotAcknowledgement).not.toHaveBeenCalled();

    dispose();
  });

  it('hides Patrol header mutations, settings links, and fabricated mode badges for non-admin viewers', () => {
    setViewerSession();
    renderInRouter(() => (
      <PatrolIntelligenceHeader state={makeMockState({ defaultModeApplied: true })} />
    ));

    expect(screen.getByText('Watching your infrastructure')).toBeInTheDocument();
    expect(
      screen.getByText('Patrol monitors your infrastructure and brings current issues to you.'),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Watch only:/)).toBeNull();
    expect(screen.queryByRole('switch', { name: 'Toggle Patrol' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Check now' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open Patrol settings' })).toBeNull();
    expect(screen.queryByText('Mode and automation')).toBeNull();
    expect(screen.queryByText('Ask first')).toBeNull();
    expect(screen.queryByTestId('patrol-default-mode-notice')).toBeNull();
  });

  it('keeps truthful mode badge and read-only description while hiding mutations in read-only demo mode', () => {
    setDemoReadOnlySession();
    renderInRouter(() => (
      <PatrolIntelligenceHeader state={makeMockState({ autonomyLevel: 'approval' })} />
    ));

    expect(screen.getByText('Watching your infrastructure')).toBeInTheDocument();
    expect(screen.getByText('Ask first')).toBeInTheDocument();
    expect(screen.getByText('Patrol mode')).toBeInTheDocument();
    expect(screen.queryByRole('switch', { name: 'Toggle Patrol' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Check now' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open Patrol settings' })).toBeNull();
    expect(screen.queryByText('Mode and automation')).toBeNull();
  });

  it('keeps Patrol banners truthful while hiding dead Settings links for viewers', () => {
    setViewerSession();
    renderInRouter(() => <PatrolIntelligenceBanners state={makeMockState({ blocked: true })} />);

    expect(screen.getByText('Patrol paused')).toBeInTheDocument();
    expect(screen.getByText('Monthly AI budget reached.')).toBeInTheDocument();
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('withholds PatrolSetupPanel and watch-only mode nudge for non-admin viewers', () => {
    setViewerSession();
    renderInRouter(() => (
      <PatrolIntelligenceWorkspace state={makeMockState({ setupOnly: true })} />
    ));

    expect(screen.getByText('Patrol cannot run yet')).toBeInTheDocument();
    expect(screen.queryByTestId('patrol-setup-panel')).toBeNull();
    expect(screen.queryByRole('link')).toBeNull();
    expect(
      screen.getByText('An administrator can connect a model and finish Patrol setup in Settings.'),
    ).toBeInTheDocument();

    cleanup();
    renderInRouter(() => (
      <PatrolIntelligenceWorkspace state={makeMockState({ autonomyLevel: 'monitor' })} />
    ));
    expect(screen.getByTestId('mock-findings-panel')).toHaveAttribute('data-has-nudge', 'false');
  });

  it('keeps PatrolObjectivesPanel readable while hiding create/edit/pause/delete controls for viewers', async () => {
    setViewerSession();
    render(() => <PatrolObjectivesPanel />);

    expect(await screen.findByText('Keep database backups current')).toBeInTheDocument();
    expect(screen.getByText('Watching in background')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Add objective' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Pause' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull();

    cleanup();
    mocks.getPatrolObjectives.mockResolvedValueOnce([]);
    render(() => <PatrolObjectivesPanel />);
    expect(await screen.findByText('No protected outcomes configured yet')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Keep my critical services available' }),
    ).toBeNull();
  });

  it('hides Remove rule in PatrolSuppressionRules for viewers while preserving it for org managers', async () => {
    setViewerSession();
    render(() => <PatrolSuppressionRules />);
    const details = document.getElementById('patrol-suppression-rules') as HTMLDetailsElement;
    details.open = true;
    fireEvent(details, new Event('toggle'));

    expect(await screen.findByText('Rule ID: rule_vm-101_backup_1')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Remove rule for/ })).toBeNull();

    cleanup();
    setOrgManagerSession();
    render(() => <PatrolSuppressionRules />);
    const managerDetails = document.getElementById(
      'patrol-suppression-rules',
    ) as HTMLDetailsElement;
    managerDetails.open = true;
    fireEvent(managerDetails, new Event('toggle'));

    expect(
      await screen.findByRole('button', { name: 'Remove rule for db-primary, backup' }),
    ).toBeInTheDocument();
  });
});
