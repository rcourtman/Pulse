import { Route, Router } from '@solidjs/router';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import type { JSX } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { InvestigationSession } from '@/api/ai';
import type { Investigation } from '@/api/patrol';
import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { PatrolActionReference } from '@/types/actionAudit';
import type { SecurityStatusSettingsCapabilities } from '@/types/config';

const mocks = vi.hoisted(() => ({
  patrolFindings: [] as Array<Record<string, unknown>>,
  findings: [] as Array<Record<string, unknown>>,
  loadFindings: vi.fn(),
  loadPatrolFindings: vi.fn(),
  loadDashboardData: vi.fn(),
  acknowledgeFinding: vi.fn(async () => true),
  resolveFinding: vi.fn(async () => true),
  dismissFinding: vi.fn(async () => true),
  reopenFinding: vi.fn(async () => true),
  snoozeFinding: vi.fn(async () => true),
  setFindingNote: vi.fn(async () => true),
  createSuppressionRuleFromFinding: vi.fn(async () => ({})),
  reinvestigateFinding: vi.fn(async () => ({ success: true, message: 'Started' })),
  getInvestigation: vi.fn<() => Promise<Investigation>>(),
  getAIInvestigation: vi.fn<() => Promise<InvestigationSession>>(),
  getResource: vi.fn(async () => {
    throw new Error('not found');
  }),
  copyToClipboard: vi.fn(async (_text: string) => true),
}));

vi.mock('@/utils/clipboard', () => ({
  copyToClipboard: (text: string) => mocks.copyToClipboard(text),
}));

vi.mock('@/api/patrol', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/patrol')>();
  return {
    ...actual,
    createSuppressionRuleFromFinding: mocks.createSuppressionRuleFromFinding,
    reinvestigateFinding: mocks.reinvestigateFinding,
    getInvestigation: mocks.getInvestigation,
  };
});

vi.mock('@/api/ai', () => ({
  AIAPI: {
    getInvestigation: mocks.getAIInvestigation,
  },
}));

vi.mock('@/api/resources', () => ({
  ResourceAPI: {
    getResource: mocks.getResource,
  },
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    success: vi.fn(),
    warning: vi.fn(),
    error: vi.fn(),
  },
}));

vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({
    get: () => undefined,
  }),
}));

vi.mock('@/components/patrol/InvestigationMessages', () => ({
  InvestigationMessages: () => <div>Mock investigation messages</div>,
}));

vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    get findings() {
      return mocks.findings;
    },
    get findingsLoading() {
      return false;
    },
    get findingsError() {
      return null;
    },
    get patrolFindings() {
      return mocks.patrolFindings;
    },
    get patrolFindingsLoading() {
      return false;
    },
    get patrolFindingsError() {
      return null;
    },
    get findingsNeedingAttention() {
      return [];
    },
    get patrolFindingsNeedingAttention() {
      return [];
    },
    get findingsWithPendingApprovals() {
      return [];
    },
    get patrolFindingsWithPendingApprovals() {
      return [];
    },
    get needsAttentionCount() {
      return 0;
    },
    get patrolNeedsAttentionCount() {
      return 0;
    },
    get pendingApprovalCount() {
      return 0;
    },
    get patrolPendingApprovalCount() {
      return 0;
    },
    get approvalsReadState() {
      return 'ready';
    },
    findingsSignal: () => mocks.findings,
    patrolFindingsSignal: () => mocks.patrolFindings,
    loadFindings: mocks.loadFindings,
    loadPatrolFindings: mocks.loadPatrolFindings,
    loadDashboardData: mocks.loadDashboardData,
    acknowledgeFinding: mocks.acknowledgeFinding,
    resolveFinding: mocks.resolveFinding,
    dismissFinding: mocks.dismissFinding,
    reopenFinding: mocks.reopenFinding,
    snoozeFinding: mocks.snoozeFinding,
    setFindingNote: mocks.setFindingNote,
  },
}));

import { FindingsPanel } from '../FindingsPanel';
import { ApprovalSection } from '@/components/patrol/ApprovalSection';
import { InvestigationSection } from '@/components/patrol/InvestigationSection';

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

function setSessionState(options: {
  readOnly?: boolean;
  requiresAuth?: boolean;
  tokenScopes?: string[];
  capabilities?: Partial<SecurityStatusSettingsCapabilities>;
}) {
  syncSessionPresentationPolicy({
    requiresAuth: options.requiresAuth ?? true,
    tokenScopes: options.tokenScopes,
    sessionCapabilities: { demoMode: Boolean(options.readOnly) },
    presentationPolicy: {
      demoMode: Boolean(options.readOnly),
      readOnly: Boolean(options.readOnly),
      hideCommercial: Boolean(options.readOnly),
      hideUpgrade: Boolean(options.readOnly),
    },
    settingsCapabilities:
      options.requiresAuth === false
        ? undefined
        : makeSettingsCapabilities(options.capabilities ?? {}),
  });
}

function makeActivePatrolFindings(): Array<Record<string, unknown>> {
  return [
    {
      id: 'finding-swap',
      source: 'ai-patrol',
      resourceId: 'vm:pve-01:101',
      resourceName: 'web-prod-01',
      resourceType: 'vm',
      category: 'performance',
      severity: 'warning',
      title: 'Sustained swap pressure',
      description: 'Swap usage increased steadily.',
      impact: 'Interactive requests may stall.',
      detectedAt: '2026-12-16T14:00:00Z',
      lastSeenAt: '2026-12-16T14:15:00Z',
      status: 'active',
      userNote: 'Checked with app team.',
    },
    {
      id: 'finding-provider',
      source: 'ai-patrol',
      resourceId: 'ai-service',
      resourceName: 'Pulse Patrol Service',
      resourceType: 'service',
      category: 'reliability',
      severity: 'warning',
      title: 'Pulse Patrol: Provider connection issue',
      description: 'Pulse Patrol could not complete provider analysis.',
      detectedAt: '2026-12-16T14:00:00Z',
      lastSeenAt: '2026-12-16T14:15:00Z',
      status: 'active',
    },
  ];
}

function renderWithRouter(ui: () => JSX.Element) {
  return render(() => (
    <Router>
      <Route path="/" component={ui} />
    </Router>
  ));
}

function makeActionReference(state: PatrolActionReference['state']): PatrolActionReference {
  return {
    action_id: 'act-1',
    proposal_id: 'prop-1',
    resource_id: 'agent:docker-01',
    capability_name: 'restart',
    state,
    plan: {
      actionId: 'act-1',
      requestId: 'prop-1',
      allowed: true,
      requiresApproval: state === 'pending_approval',
      approvalPolicy: state === 'pending_approval' ? 'admin' : 'none',
      rollbackAvailable: false,
      planHash: 'sha256:plan-1',
      message: 'Restart container',
    },
  };
}

describe('Patrol findings, investigation, and action scope gating', () => {
  beforeEach(() => {
    resetCreateNonSuspendingQueryCacheForTest();
    vi.clearAllMocks();
    mocks.patrolFindings = makeActivePatrolFindings();
    mocks.findings = makeActivePatrolFindings();
    setSessionState({ requiresAuth: false, readOnly: false });
  });

  afterEach(() => {
    cleanup();
    window.history.replaceState({}, '', '/');
  });

  it('non-admin viewer keeps triage without notes, suppression rules, investigation triggers, or Settings links', async () => {
    setSessionState({ requiresAuth: true, capabilities: {} });

    renderWithRouter(() => <FindingsPanel findingsSource="patrol" autonomyLevel="approval" />);

    expect(screen.queryByRole('link', { name: 'Check Patrol model' })).toBeNull();
    expect(
      screen.getByRole('button', { name: 'Finding options for Sustained swap pressure' }),
    ).toBeInTheDocument();

    fireEvent.click(
      screen.getByRole('button', { name: 'Review issue for Sustained swap pressure' }),
    );
    const review = screen.getByRole('complementary', { name: 'Review Sustained swap pressure' });

    // Existing saved note stays readable, without an Edit note button.
    expect(within(review).getByText('Checked with app team.')).toBeInTheDocument();
    expect(within(review).queryByRole('button', { name: /Edit note/i })).toBeNull();
    expect(within(review).queryByRole('button', { name: 'Investigate' })).toBeNull();

    // Open Resolve or dismiss menu: triage stays, Add Note and Create rule from this are withheld.
    fireEvent.click(within(review).getByText('Resolve or dismiss'));
    expect(within(review).getByRole('button', { name: 'Acknowledge' })).toBeInTheDocument();
    expect(within(review).getByRole('button', { name: 'Mark resolved' })).toBeInTheDocument();
    expect(within(review).queryByRole('button', { name: 'Add Note' })).toBeNull();
    expect(within(review).queryByRole('button', { name: 'Create rule from this' })).toBeNull();

    // Dismissing hides the free-text dismissal note input and submits an empty note.
    fireEvent.click(within(review).getByRole('button', { name: 'Dismiss: Later' }));
    expect(within(review).queryByLabelText('Optional dismissal note')).toBeNull();
    // A dismissal that could not be saved keeps the panel open.
    mocks.dismissFinding.mockResolvedValueOnce(false);
    fireEvent.click(within(review).getByRole('button', { name: 'Confirm Dismiss' }));
    await waitFor(() => {
      expect(mocks.dismissFinding).toHaveBeenCalledWith('finding-swap', 'will_fix_later', '');
    });
    await waitFor(() =>
      expect(within(review).getByRole('button', { name: 'Confirm Dismiss' })).toBeEnabled(),
    );
    fireEvent.click(within(review).getByRole('button', { name: 'Confirm Dismiss' }));
    await waitFor(() =>
      expect(within(review).queryByRole('button', { name: 'Confirm Dismiss' })).toBeNull(),
    );
  });

  it('org manager keeps Create rule from this while withholding action-authority notes, Investigate, and AI Settings links', () => {
    setSessionState({
      requiresAuth: true,
      capabilities: {
        infrastructureRead: true,
        actionApprove: false,
        pulseIntelligenceRead: false,
      },
    });

    renderWithRouter(() => <FindingsPanel findingsSource="patrol" autonomyLevel="approval" />);

    expect(screen.queryByRole('link', { name: 'Check Patrol model' })).toBeNull();
    fireEvent.click(
      screen.getByRole('button', { name: 'Review issue for Sustained swap pressure' }),
    );
    const review = screen.getByRole('complementary', { name: 'Review Sustained swap pressure' });
    fireEvent.click(within(review).getByText('Resolve or dismiss'));

    expect(
      within(review).getByRole('button', { name: 'Create rule from this' }),
    ).toBeInTheDocument();
    expect(within(review).queryByRole('button', { name: 'Add Note' })).toBeNull();
    expect(within(review).queryByRole('button', { name: 'Investigate' })).toBeNull();
  });

  it('read-only demo session hides all finding mutations and offers a direct Copy summary button', async () => {
    setSessionState({ requiresAuth: false, readOnly: true });

    renderWithRouter(() => <FindingsPanel findingsSource="patrol" autonomyLevel="approval" />);

    expect(screen.queryByRole('link', { name: 'Check Patrol model' })).toBeNull();
    expect(
      screen.queryByRole('button', { name: 'Finding options for Sustained swap pressure' }),
    ).toBeNull();

    fireEvent.click(
      screen.getByRole('button', { name: 'Review issue for Sustained swap pressure' }),
    );
    const review = screen.getByRole('complementary', { name: 'Review Sustained swap pressure' });

    expect(within(review).getByText('Checked with app team.')).toBeInTheDocument();
    expect(within(review).queryByRole('button', { name: /Edit note/i })).toBeNull();
    expect(within(review).queryByRole('button', { name: 'Investigate' })).toBeNull();
    expect(within(review).queryByText('Resolve or dismiss')).toBeNull();

    const copyBtn = within(review).getByRole('button', { name: 'Copy summary' });
    fireEvent.click(copyBtn);
    await waitFor(() => {
      expect(mocks.copyToClipboard).toHaveBeenCalledTimes(1);
    });
  });

  it('API token without ai:execute hides Patrol triage, inline row buttons, and suppression-rule creation', () => {
    setSessionState({
      requiresAuth: true,
      tokenScopes: ['settings:read', 'monitoring:read'],
      capabilities: { infrastructureRead: true, pulseIntelligenceRead: true },
    });

    // Unified findings source checks inline quick buttons too.
    renderWithRouter(() => <FindingsPanel findingsSource="unified" autonomyLevel="approval" />);

    expect(
      screen.queryByRole('button', { name: /Acknowledge Sustained swap pressure/i }),
    ).toBeNull();
    expect(screen.queryByRole('button', { name: /Snooze Sustained swap pressure/i })).toBeNull();
    expect(screen.queryByRole('button', { name: /Dismiss Sustained swap pressure/i })).toBeNull();

    fireEvent.click(
      screen.getByRole('button', { name: 'View details for Sustained swap pressure' }),
    );
    expect(screen.queryByText('Resolve or dismiss')).toBeNull();
    expect(screen.getByRole('button', { name: 'Copy summary' })).toBeInTheDocument();
  });

  it('full instance admin keeps Investigate, Edit note, dismissal note, Create rule, and Open AI Settings intact', () => {
    setSessionState({
      requiresAuth: true,
      capabilities: {
        infrastructureRead: true,
        pulseIntelligenceRead: true,
        actionApprove: true,
        patrolRun: true,
      },
    });

    renderWithRouter(() => <FindingsPanel findingsSource="patrol" autonomyLevel="approval" />);

    expect(screen.getByRole('link', { name: 'Check Patrol model' })).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole('button', { name: 'Review issue for Sustained swap pressure' }),
    );
    const review = screen.getByRole('complementary', { name: 'Review Sustained swap pressure' });

    expect(within(review).getByRole('button', { name: 'Investigate' })).toBeInTheDocument();
    expect(
      within(review).getByRole('button', { name: 'Edit note for Sustained swap pressure' }),
    ).toBeInTheDocument();

    fireEvent.click(within(review).getByText('Resolve or dismiss'));
    expect(
      within(review).getByRole('button', { name: 'Create rule from this' }),
    ).toBeInTheDocument();
    fireEvent.click(within(review).getByRole('button', { name: 'Dismiss: Later' }));
    expect(within(review).getByLabelText('Optional dismissal note')).toBeInTheDocument();
  });

  it('InvestigationSection gates Re-investigate and Get install command while preserving commands-off diagnosis', async () => {
    mocks.getInvestigation.mockResolvedValue({
      id: 'inv-1',
      finding_id: 'finding-inv',
      session_id: 'sess-1',
      status: 'needs_attention',
      outcome: 'cannot_fix',
      started_at: '2026-12-16T14:00:00Z',
      turn_count: 3,
      summary: 'Commands are disabled on docker-01.',
      commands_disabled: {
        host_resource_id: 'agent:docker-01',
        host_name: 'docker-01',
        reason: 'Commands are disabled.',
        step: 'Re-run the install command with command access ticked.',
      },
    });

    // Non-admin viewer: keeps commands-off handover text, hides Re-investigate and Get install command link.
    setSessionState({ requiresAuth: true, capabilities: {} });
    const viewerRender = renderWithRouter(() => (
      <InvestigationSection findingId="finding-inv" investigationStatus="completed" />
    ));

    const handover = await screen.findByTestId('patrol-commands-off-handover');
    expect(handover).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Re-investigate/i })).toBeNull();
    expect(within(handover).queryByRole('link', { name: 'Get install command' })).toBeNull();
    viewerRender.unmount();

    // Org manager: keeps Get install command link, still hides Re-investigate.
    resetCreateNonSuspendingQueryCacheForTest();
    setSessionState({ requiresAuth: true, capabilities: { infrastructureRead: true } });
    const managerRender = renderWithRouter(() => (
      <InvestigationSection findingId="finding-inv" investigationStatus="completed" />
    ));
    const managerHandover = await screen.findByTestId('patrol-commands-off-handover');
    expect(
      within(managerHandover).getByRole('link', { name: 'Get install command' }),
    ).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Re-investigate/i })).toBeNull();
    managerRender.unmount();

    // Admin: keeps both Re-investigate and Get install command link.
    resetCreateNonSuspendingQueryCacheForTest();
    setSessionState({
      requiresAuth: true,
      capabilities: { infrastructureRead: true, actionApprove: true },
    });
    renderWithRouter(() => (
      <InvestigationSection findingId="finding-inv" investigationStatus="completed" />
    ));
    const adminHandover = await screen.findByTestId('patrol-commands-off-handover');
    expect(
      within(adminHandover).getByRole('link', { name: 'Get install command' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Re-investigate/i })).toBeInTheDocument();
  });

  it('ApprovalSection labels open actions View action for non-approvers and read-only sessions while keeping Review and approve for approvers', async () => {
    const onReviewAction = vi.fn();
    mocks.getAIInvestigation.mockResolvedValue({
      id: 'inv-act',
      finding_id: 'finding-act',
      session_id: 'sess-act',
      status: 'completed',
      started_at: '2026-12-16T14:00:00Z',
      turn_count: 2,
      outcome: 'fix_queued',
      action: makeActionReference('pending_approval'),
    });

    // Non-admin viewer
    setSessionState({ requiresAuth: true, capabilities: {} });
    const viewerRender = renderWithRouter(() => (
      <ApprovalSection
        findingId="finding-act"
        hasAction
        investigationOutcome="fix_queued"
        onReviewAction={onReviewAction}
      />
    ));
    const viewBtn = await screen.findByRole('button', { name: 'View action' });
    expect(screen.queryByRole('button', { name: 'Review and approve' })).toBeNull();
    fireEvent.click(viewBtn);
    await waitFor(() => {
      expect(onReviewAction).toHaveBeenCalledWith('act-1');
    });
    viewerRender.unmount();

    // Admin / approver
    resetCreateNonSuspendingQueryCacheForTest();
    setSessionState({ requiresAuth: true, capabilities: { actionApprove: true } });
    renderWithRouter(() => (
      <ApprovalSection
        findingId="finding-act"
        hasAction
        investigationOutcome="fix_queued"
        onReviewAction={onReviewAction}
      />
    ));
    expect(await screen.findByRole('button', { name: 'Review and approve' })).toBeInTheDocument();
  });
});
