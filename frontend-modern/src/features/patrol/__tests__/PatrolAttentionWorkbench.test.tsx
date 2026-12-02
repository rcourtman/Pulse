import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  AttentionItem,
  AttentionItemDetail,
  AttentionListResponse,
  AttentionSummary,
} from '@/api/patrolAttention';
import { RELATIVE_TIME_TICK_MS } from '@/utils/relativeTimeClock';

const apiMocks = vi.hoisted(() => ({
  getList: vi.fn(),
  getDetail: vi.fn(),
  getSummary: vi.fn(),
  acknowledge: vi.fn(),
  unacknowledge: vi.fn(),
  suppress: vi.fn(),
  unsuppress: vi.fn(),
  planAction: vi.fn(),
  getAction: vi.fn(),
  dismissFinding: vi.fn(),
  resolveFinding: vi.fn(),
  reopenFinding: vi.fn(),
  loadPatrolFindings: vi.fn(),
  createRule: vi.fn(),
}));

// The registry resolves the subject to the platform page that shows it; by
// default it cannot, so the item's own type decides.
const getResource = vi.hoisted(() => vi.fn());
vi.mock('@/api/resources', () => ({ ResourceAPI: { getResource } }));

vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    dismissFinding: (...args: unknown[]) => apiMocks.dismissFinding(...args),
    resolveFinding: (...args: unknown[]) => apiMocks.resolveFinding(...args),
    reopenFinding: (...args: unknown[]) => apiMocks.reopenFinding(...args),
    loadPatrolFindings: (...args: unknown[]) => apiMocks.loadPatrolFindings(...args),
    get patrolFindings() {
      return [];
    },
  },
}));

vi.mock('@/api/patrol', async (importOriginal) => {
  const original = await importOriginal<typeof import('@/api/patrol')>();
  return {
    ...original,
    createSuppressionRuleFromFinding: (...args: unknown[]) => apiMocks.createRule(...args),
  };
});

vi.mock('@/api/patrolAttention', async (importOriginal) => {
  const original = await importOriginal<typeof import('@/api/patrolAttention')>();
  return {
    ...original,
    getPatrolAttention: (...args: unknown[]) => apiMocks.getList(...args),
    getPatrolAttentionDetail: (...args: unknown[]) => apiMocks.getDetail(...args),
    getPatrolAttentionSummary: (...args: unknown[]) => apiMocks.getSummary(...args),
    acknowledgePatrolAttention: (...args: unknown[]) => apiMocks.acknowledge(...args),
    unacknowledgePatrolAttention: (...args: unknown[]) => apiMocks.unacknowledge(...args),
    suppressPatrolAttention: (...args: unknown[]) => apiMocks.suppress(...args),
    unsuppressPatrolAttention: (...args: unknown[]) => apiMocks.unsuppress(...args),
    planPatrolAttentionAction: (...args: unknown[]) => apiMocks.planAction(...args),
  };
});

vi.mock('@/api/resourceActions', () => ({
  ResourceActionsAPI: {
    getAction: (...args: unknown[]) => apiMocks.getAction(...args),
  },
}));

vi.mock('@/features/actions/ActionReviewDialog', async () => {
  const { Show } = await import('solid-js');
  return {
    ActionReviewDialog: (props: {
      detail: { audit?: { id?: string } } | null;
      onClose: () => void;
      onChanged: (next: { audit?: { id?: string } }) => Promise<void> | void;
      showResourceLink?: boolean;
    }) => (
      <Show when={props.detail}>
        {(value) => (
          <div
            role="dialog"
            aria-label="Governed action review"
            data-resource-link={props.showResourceLink ? 'shown' : 'hidden'}
          >
            <span>{value().audit?.id}</span>
            <button type="button" onClick={() => void props.onChanged(value())}>
              Complete action
            </button>
            <button type="button" onClick={props.onClose}>
              Close action review
            </button>
          </div>
        )}
      </Show>
    ),
  };
});

import {
  getAttentionSuppressionExpiryLabel,
  getDistinctPatrolImpact,
  getPatrolDecisionDisplayTitle,
  PatrolAttentionWorkbench,
  sortPatrolAttentionDecisions,
} from '../PatrolAttentionWorkbench';
import { patrolAttentionStore } from '@/stores/patrolAttention';
import type { UnifiedFinding } from '@/stores/aiIntelligence';

const evaluatedAt = '2026-07-19T08:00:00Z';

const summary = (overrides: Partial<AttentionSummary> = {}): AttentionSummary => ({
  activeCount: 0,
  openCount: 0,
  acknowledgedCount: 0,
  suppressedCount: 0,
  uncertainCount: 0,
  resolvedCount: 0,
  calm: true,
  coverageState: 'current',
  evaluatedAt,
  ...overrides,
});

const item = (overrides: Partial<AttentionItem> = {}): AttentionItem => ({
  id: 'record-1',
  operationalRecordId: 'record-1',
  subjectResourceId: 'pve:vm:101',
  subjectResourceName: 'Database VM',
  subjectResourceType: 'vm',
  kind: 'disk',
  title: 'Disk pressure on Database VM',
  plainLanguageSummary: 'The database disk is nearly full.',
  severity: 'critical',
  state: 'open',
  firstObservedAt: '2026-07-19T07:00:00Z',
  lastObservedAt: evaluatedAt,
  evidenceFreshness: 'fresh',
  evidenceCompleteness: 'complete',
  impact: 'Writes may fail.',
  protectionPosture: {
    subjectResourceId: 'pve:vm:101',
    state: 'attention',
    freshness: 'current',
    verification: 'unverified',
    coverage: 'complete',
    providerStates: [],
    repositoryResourceIds: [],
    evidenceIds: [],
    explanation: 'The latest backup has not been verified.',
    evaluatedAt,
  },
  relatedResources: [{ resourceId: 'pbs:datastore:main' }],
  recommendedNextStep: 'Free disk space or expand the volume.',
  availableActions: [],
  verificationState: 'not_available',
  ...overrides,
});

const mirroredFinding = (overrides: Partial<UnifiedFinding> = {}): UnifiedFinding => ({
  id: 'finding-1',
  source: 'ai-patrol',
  resourceId: 'pve:vm:101',
  resourceName: 'Database VM',
  resourceType: 'vm',
  category: 'capacity',
  severity: 'warning',
  title: 'Disk on Database VM is 95% full',
  description: 'The root volume has been filling for a week.',
  detectedAt: '2026-07-19T07:00:00Z',
  status: 'active',
  mirrorsAlertId: 'record-1',
  mirrorsAlertType: 'disk',
  ...overrides,
});

const listResponse = (
  items: AttentionItem[],
  responseSummary: AttentionSummary,
): AttentionListResponse => ({
  data: items,
  summary: responseSummary,
  meta: { page: 1, limit: 50, total: items.length, totalPages: items.length ? 1 : 0 },
});

const detail = (value: AttentionItem): AttentionItemDetail => ({
  item: value,
  operationalRecord: {
    id: value.operationalRecordId,
    canonicalSpecId: 'disk-pressure',
    subjectResourceId: value.subjectResourceId,
    state: value.state,
    severity: value.severity,
    firstObservedAt: value.firstObservedAt,
    lastObservedAt: value.lastObservedAt,
    stateChangedAt: value.lastObservedAt,
    evidenceIds: ['evidence-1'],
    causeKey: 'disk-pressure:pve:vm:101',
    relatedResourceIds: value.relatedResources.map((resource) => resource.resourceId),
    impactSummary: value.impact,
    recommendedNextStep: value.recommendedNextStep,
  },
  timeline: [
    {
      id: 'transition-1',
      operationalRecordId: value.operationalRecordId,
      from: 'observing',
      to: 'open',
      at: value.firstObservedAt,
      cause: 'detector_decision',
      causeKey: 'disk-pressure:pve:vm:101',
      evidenceIds: ['evidence-1'],
    },
  ],
  evidence: [
    {
      id: 'evidence-1',
      source: { provider: 'pve', collector: 'resource-monitor' },
      subject: { resourceId: value.subjectResourceId },
      observedAt: value.lastObservedAt,
      ingestedAt: value.lastObservedAt,
      completeness: 'complete',
      confidence: 'confirmed',
      permissions: 'sufficient',
    },
  ],
});

describe('PatrolAttentionWorkbench', () => {
  beforeEach(() => {
    getResource.mockReset();
    getResource.mockRejectedValue(new Error('Resource not found'));
    window.history.replaceState({}, '', '/patrol');
    patrolAttentionStore.clear();
    apiMocks.getList.mockReset();
    apiMocks.getDetail.mockReset();
    apiMocks.getSummary.mockReset();
    apiMocks.acknowledge.mockReset();
    apiMocks.unacknowledge.mockReset();
    apiMocks.suppress.mockReset();
    apiMocks.unsuppress.mockReset();
    apiMocks.planAction.mockReset();
    apiMocks.getAction.mockReset();
    apiMocks.dismissFinding.mockReset();
    apiMocks.resolveFinding.mockReset();
    apiMocks.reopenFinding.mockReset();
    apiMocks.loadPatrolFindings.mockReset();
    apiMocks.createRule.mockReset();
  });

  afterEach(() => {
    cleanup();
    patrolAttentionStore.clear();
  });

  const renderWorkbench = (
    workbenchProps: Partial<Parameters<typeof PatrolAttentionWorkbench>[0]> = {},
  ) =>
    render(() => (
      <Router>
        <Route
          path="/patrol"
          component={() => (
            <PatrolAttentionWorkbench
              autonomyLevel="approval"
              patrolCheckState="ready"
              {...workbenchProps}
            />
          )}
        />
      </Router>
    ));

  it('ages the retained empty-view evaluation without another list read', async () => {
    const start = Date.parse('2026-10-10T12:00:00Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    const calm = summary({ evaluatedAt: new Date(start - 60_000).toISOString() });
    apiMocks.getList.mockResolvedValue(listResponse([], calm));
    try {
      renderWorkbench();
      expect(await screen.findByText(/Checked 1m ago/)).toBeInTheDocument();
      // Hold the existing input at the loader boundary, independently of
      // the workbench's ordinary 30-second polling timer.
      const held = vi.spyOn(patrolAttentionStore, 'load').mockResolvedValue(undefined);
      vi.advanceTimersByTime(60_000);
      expect(screen.getByText(/Checked 2m ago/)).toBeInTheDocument();
      expect(apiMocks.getList).toHaveBeenCalledOnce();
      expect(calm.evaluatedAt).toBe(new Date(start - 60_000).toISOString());
      held.mockRestore();
    } finally {
      cleanup();
      vi.restoreAllMocks();
      vi.useRealTimers();
    }
  });

  it('ages list, detail and flapping-window observations without repeating an operation', async () => {
    const start = Date.parse('2026-10-10T12:00:00Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    const active = item({
      lastObservedAt: new Date(start - 60_000).toISOString(),
      flapping: {
        transitionCount: 11,
        windowHours: 24,
        firstTransitionAt: new Date(start - 10 * 60_000).toISOString(),
        lastTransitionAt: new Date(start - 2 * 60_000).toISOString(),
      },
    });
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    try {
      renderWorkbench();
      const row = await screen.findByRole('button', { name: /Database VM · Disk pressure/ });
      expect(row).not.toHaveAttribute('aria-label');
      expect(row).toHaveAccessibleName(
        'Critical Flapping · 11 changes in 24h Database VM · Disk pressure The database disk is nearly full. Last seen 1m ago',
      );
      fireEvent.click(row);
      const detailRegion = await screen.findByRole('complementary', {
        name: 'Database VM · Disk pressure',
      });
      await waitFor(() => expect(detailRegion).toHaveTextContent('Last seen 1m ago'));
      fireEvent.click(screen.getByText('Evidence and history'));
      expect(detailRegion).toHaveTextContent(/first 10m ago.*latest 2m ago/);
      const held = vi.spyOn(patrolAttentionStore, 'load').mockResolvedValue(undefined);
      vi.advanceTimersByTime(60_000);
      expect(row).toHaveAccessibleName(
        'Critical Flapping · 11 changes in 24h Database VM · Disk pressure The database disk is nearly full. Last seen 2m ago',
      );
      expect(detailRegion).toHaveTextContent('Last seen 2m ago');
      expect(detailRegion).toHaveTextContent(/first 11m ago.*latest 3m ago/);
      expect(apiMocks.getList).toHaveBeenCalledOnce();
      expect(apiMocks.getDetail).toHaveBeenCalledOnce();
      expect(apiMocks.planAction).not.toHaveBeenCalled();
      expect(apiMocks.acknowledge).not.toHaveBeenCalled();
      expect(active.evidenceFreshness).toBe('fresh');
      held.mockRestore();
    } finally {
      cleanup();
      vi.restoreAllMocks();
      vi.useRealTimers();
    }
  });

  it('renders a plain trustworthy calm state without a proof strip', async () => {
    const calm = summary({ evaluatedAt: new Date(Date.now() - 24 * 60 * 60 * 1000).toISOString() });
    apiMocks.getList.mockResolvedValue(listResponse([], calm));
    renderWorkbench();

    expect(
      await screen.findByRole('heading', { name: 'Nothing needs you right now' }),
    ).toBeInTheDocument();
    expect(screen.getByText(/No active issues found/i)).toBeInTheDocument();
    expect(screen.queryByText(/trust score/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/auto-resolved/i)).not.toBeInTheDocument();

    expect(screen.getByText(/Checked 1d ago/i)).toBeInTheDocument();
    apiMocks.getList.mockResolvedValue(
      listResponse(
        [],
        summary({ evaluatedAt: new Date(Date.now() - 10 * 24 * 60 * 60 * 1000).toISOString() }),
      ),
    );
    await patrolAttentionStore.load('active');

    await waitFor(() => expect(screen.getByText(/Checked 10d ago/i)).toBeInTheDocument());
  });

  it('keeps lifecycle filters out of the primary decision surface', async () => {
    const attentionSummary = summary({
      activeCount: 1,
      openCount: 1,
      acknowledgedCount: 2,
      suppressedCount: 3,
      uncertainCount: 4,
      resolvedCount: 5,
      calm: false,
    });
    apiMocks.getList.mockResolvedValue(listResponse([item()], attentionSummary));
    renderWorkbench();

    expect(
      await screen.findByRole('heading', { name: '1 decision needs you' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Start review' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Database VM · Disk pressure/ })).toBeInTheDocument();
    expect(screen.queryByText("Today's Patrol briefing")).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Decision inbox' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Review this decision' })).not.toBeInTheDocument();
    expect(screen.queryByText('Open', { exact: true })).not.toBeInTheDocument();
    expect(screen.queryByText('Review', { exact: true })).not.toBeInTheDocument();
    expect(screen.queryByRole('group', { name: 'Attention state' })).not.toBeInTheDocument();
    expect(screen.queryByRole('combobox', { name: 'Attention state' })).not.toBeInTheDocument();
    expect(apiMocks.getList).toHaveBeenCalledWith('active');
  });

  it('surfaces pending governed approvals beside current Patrol decisions', async () => {
    const attentionSummary = summary({ activeCount: 1, openCount: 1, calm: false });
    apiMocks.getList.mockResolvedValue(listResponse([item()], attentionSummary));

    render(() => (
      <Router>
        <Route
          path="/patrol"
          component={() => <PatrolAttentionWorkbench pendingActionCount={2} />}
        />
      </Router>
    ));

    expect(await screen.findByRole('link', { name: 'Review 2 approvals' })).toHaveAttribute(
      'href',
      '/actions',
    );
    expect(screen.getByRole('button', { name: 'Refresh Patrol attention' })).toBeInTheDocument();
  });

  it('does not interrupt assisted mode for safe eligible work', async () => {
    const safeWork = item({
      availableActions: [
        {
          targetResourceId: 'pve:vm:101',
          capability: 'cleanup_disk',
          kind: 'cleanup',
          label: 'Clean safe temporary files',
          mode: 'execute',
          risk: 'low',
          approval: 'not-required',
          eligibility: 'eligible',
          reasons: [],
          evidenceIds: ['evidence-1'],
          expectedPostcondition: 'Disk use returns below the warning threshold.',
          verificationPolicy: 'disk-pressure',
          requiresApproval: false,
        },
      ],
      verificationState: 'pending',
    });
    apiMocks.getList.mockResolvedValue(
      listResponse([safeWork], summary({ activeCount: 1, openCount: 1, calm: false })),
    );

    render(() => (
      <Router>
        <Route
          path="/patrol"
          component={() => (
            <PatrolAttentionWorkbench
              autonomyLevel="assisted"
              autonomyLocked={false}
              patrolCheckState="ready"
            />
          )}
        />
      </Router>
    ));

    expect(
      await screen.findByRole('heading', { name: 'Nothing needs you right now' }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        /1 other current issue is continuing without a decision under Safe auto-fix/i,
      ),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /Database VM · Disk pressure/ }),
    ).not.toBeInTheDocument();
  });

  it('keeps a long decision queue compact until the operator asks for all of it', async () => {
    const decisions = Array.from({ length: 7 }, (_, index) =>
      item({ id: `record-${index + 1}`, title: `Decision ${index + 1}` }),
    );
    apiMocks.getList.mockResolvedValue(
      listResponse(decisions, summary({ activeCount: 7, openCount: 7, calm: false })),
    );
    renderWorkbench();

    const showAll = await screen.findByRole('button', { name: 'Show all 7 decisions' });
    expect(screen.getAllByRole('button', { name: /Decision \d/ })).toHaveLength(5);

    fireEvent.click(showAll);
    expect(screen.getAllByRole('button', { name: /Decision \d/ })).toHaveLength(7);
    expect(screen.getByRole('button', { name: 'Show fewer decisions' })).toBeInTheDocument();
  });

  it('orders the operator queue by severity, actionable decisions, and freshest evidence', () => {
    const action = {
      targetResourceId: 'pve:vm:101',
      capability: 'expand_disk',
      kind: 'storage',
      label: 'Expand disk',
      mode: 'execute' as const,
      risk: 'medium',
      approval: 'required' as const,
      eligibility: 'eligible' as const,
      reasons: [],
      evidenceIds: ['evidence-1'],
      expectedPostcondition: 'Disk pressure clears.',
      verificationPolicy: 'disk-pressure',
      requiresApproval: true,
    };
    const decisions = [
      item({ id: 'warning', severity: 'warning', lastObservedAt: '2026-07-19T09:00:00Z' }),
      item({ id: 'critical-old', lastObservedAt: '2026-07-19T07:30:00Z' }),
      item({
        id: 'critical-action',
        lastObservedAt: '2026-07-19T07:00:00Z',
        availableActions: [action],
      }),
      item({ id: 'critical-new', lastObservedAt: '2026-07-19T08:30:00Z' }),
    ].map((attentionItem) => ({ item: attentionItem, reason: 'Review this issue.' }));

    expect(sortPatrolAttentionDecisions(decisions).map((decision) => decision.item.id)).toEqual([
      'critical-action',
      'critical-new',
      'critical-old',
      'warning',
    ]);
  });

  it('leads generated decision titles with the resource and removes repeated impact copy', () => {
    const active = item({
      plainLanguageSummary: 'The database disk is nearly full.',
      impact: 'The database disk is nearly full.',
    });

    expect(getPatrolDecisionDisplayTitle(active)).toBe('Database VM · Disk pressure');
    expect(getDistinctPatrolImpact(active)).toBe('');
    expect(getDistinctPatrolImpact(item())).toBe('Writes may fail.');
  });

  it('opens deepest typed evidence, protection, and timeline detail from one queue item', async () => {
    const active = item();
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    renderWorkbench();

    const openButton = await screen.findByRole('button', {
      name: /Database VM · Disk pressure/,
    });
    fireEvent.click(openButton);

    const detailRegion = await screen.findByRole('complementary', {
      name: 'Database VM · Disk pressure',
    });
    expect(within(detailRegion).getByText('Writes may fail.')).toBeInTheDocument();
    expect(within(detailRegion).getByText('Evidence and history')).toBeInTheDocument();
    expect(within(detailRegion).getByRole('button', { name: 'Copy ID' })).toBeInTheDocument();
    expect(within(detailRegion).queryByText('pve:vm:101')).not.toBeInTheDocument();
    expect(
      within(detailRegion).getByText(/latest backup has not been verified/i),
    ).toBeInTheDocument();
    expect(within(detailRegion).getByText('Proxmox VE')).toBeInTheDocument();
    expect(within(detailRegion).getByText('Observing to Open')).toBeInTheDocument();
    expect(
      within(detailRegion).getByRole('button', { name: 'Back to list of Patrol attention' }),
    ).toHaveTextContent('Back to list');
    expect(
      within(detailRegion).getByRole('button', { name: 'Close attention detail' }),
    ).toHaveClass('h-8', 'w-8');
    expect(within(detailRegion).getByRole('button', { name: 'Mark reviewed' })).toHaveClass(
      'min-h-11',
      'sm:min-h-0',
    );
    expect(within(detailRegion).getByRole('link', { name: 'Open resource' })).toHaveClass(
      'min-h-11',
      'sm:min-h-0',
    );
    // An unresolved Proxmox VM opens the Proxmox workloads with it selected,
    // not the standalone Machines page that lists only agent hosts.
    expect(within(detailRegion).getByRole('link', { name: 'Open resource' })).toHaveAttribute(
      'href',
      '/proxmox/overview?resource=pve%3Avm%3A101',
    );
    expect(window.location.search).toBe('?attention=record-1');
  });

  it('opens the subject on the page of the platform the registry says reports it', async () => {
    // An ESXi host's alert names an agent-type subject; Machines never shows it.
    const active = item({
      subjectResourceId: 'agent-b602',
      subjectResourceName: 'esxi-07.lab.local',
      subjectResourceType: 'agent',
    });
    getResource.mockResolvedValue({
      id: 'agent-b602',
      type: 'agent',
      name: 'esxi-07.lab.local',
      sources: ['vmware'],
    });
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    renderWorkbench();

    fireEvent.click(await screen.findByRole('button', { name: /Disk pressure on Database VM/ }));
    const link = await screen.findByRole('link', { name: 'Open resource' });
    await waitFor(() => expect(link).toHaveAttribute('href', '/vmware/overview'));
    expect(getResource).toHaveBeenCalledWith('agent-b602', expect.anything());
  });

  it('keeps the open detail transition, evidence and acknowledgement ages moving', async () => {
    vi.useFakeTimers({
      toFake: ['Date', 'setInterval', 'clearInterval'],
      now: Date.parse('2026-07-19T08:10:00Z'),
    });
    const active = item({ state: 'acknowledged' });
    const opened = detail(active);
    opened.timeline[0].at = '2026-07-19T08:03:00Z';
    opened.evidence[0].observedAt = '2026-07-19T08:05:00Z';
    opened.operationalRecord.acknowledgement = { by: 'admin', at: '2026-07-19T08:07:00Z' };
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, acknowledgedCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(opened);

    try {
      renderWorkbench();
      fireEvent.click(await screen.findByRole('button', { name: /Database VM · Disk pressure/ }));
      const detailRegion = await screen.findByRole('complementary', {
        name: 'Database VM · Disk pressure',
      });
      await waitFor(() => expect(detailRegion).toHaveTextContent('7m ago'));
      expect(detailRegion).toHaveTextContent('5m ago');
      expect(detailRegion).toHaveTextContent('3m ago');

      // The detail is not re-read: its records never change and only the
      // clock moves.
      vi.advanceTimersByTime(2 * 60 * 2 * RELATIVE_TIME_TICK_MS);

      expect(detailRegion).not.toHaveTextContent(/[357]m ago/);
      expect(detailRegion.textContent?.match(/2h ago/g)?.length).toBeGreaterThanOrEqual(3);
      expect(apiMocks.getDetail).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it('counts down to when a suppressed issue returns to active attention', async () => {
    vi.useFakeTimers({
      toFake: ['Date', 'setInterval', 'clearInterval'],
      now: Date.parse('2026-07-19T08:10:00Z'),
    });
    const suppressed = item({ state: 'suppressed' });
    const suppressedDetail = detail(suppressed);
    // A 24-hour suppression set just now.
    suppressedDetail.operationalRecord.suppression = {
      at: '2026-07-19T08:10:00Z',
      by: 'operator',
      reason: 'Planned storage maintenance',
      expiresAt: '2026-07-20T08:10:00Z',
    };
    const handled = summary({ suppressedCount: 1 });
    apiMocks.getList.mockImplementation((scope: string) =>
      Promise.resolve(listResponse(scope === 'all' ? [suppressed] : [], handled)),
    );
    apiMocks.getDetail.mockResolvedValue(suppressedDetail);

    try {
      renderWorkbench();
      fireEvent.click(await screen.findByRole('button', { name: 'Reviewed and suppressed (1)' }));
      fireEvent.click(await screen.findByRole('button', { name: /Database VM · Disk pressure/ }));
      const detailRegion = await screen.findByRole('complementary', {
        name: 'Database VM · Disk pressure',
      });
      const expiry = await within(detailRegion).findByText(/Returns to active attention/);
      expect(expiry).toHaveTextContent('Returns to active attention in 1d.');
      expect(expiry).toHaveAttribute('title', expect.stringMatching(/^Suppressed until /));

      // The detail is not re-read: its suppression never changes and only the
      // clock moves.
      vi.advanceTimersByTime(4 * 60 * 60 * 1000);
      expect(expiry).toHaveTextContent('Returns to active attention in 20h.');

      vi.setSystemTime(Date.parse('2026-07-20T07:30:00Z'));
      vi.advanceTimersByTime(RELATIVE_TIME_TICK_MS);
      expect(expiry).toHaveTextContent('Returns to active attention in 40m.');

      vi.setSystemTime(Date.parse('2026-07-20T08:11:00Z'));
      vi.advanceTimersByTime(RELATIVE_TIME_TICK_MS);
      expect(expiry).toHaveTextContent('Suppression has ended.');
      expect(detailRegion).not.toHaveTextContent('just now');
      expect(apiMocks.getDetail).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it('says a reviewed issue stays reviewed when its suppression ends', () => {
    const now = Date.parse('2026-07-19T08:10:00Z');
    // Expiry restores Acknowledged for a reviewed alert, which is not active
    // attention, so only an unreviewed issue "returns to active attention".
    expect(getAttentionSuppressionExpiryLabel('2026-07-20T08:10:00Z', true, now)).toBe(
      'Suppression ends in 1d. It stays reviewed.',
    );
    expect(getAttentionSuppressionExpiryLabel('2026-07-19T11:10:00Z', false, now)).toBe(
      'Returns to active attention in 3h.',
    );
    expect(getAttentionSuppressionExpiryLabel('2026-07-19T08:00:00Z', true, now)).toBe(
      'Suppression has ended.',
    );
    expect(getAttentionSuppressionExpiryLabel('not a date', false, now)).toBe('');
  });

  it('keeps the detail header and queue controls pinned while a long decision scrolls', async () => {
    const active = item();
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    renderWorkbench();

    fireEvent.click(await screen.findByRole('button', { name: /Database VM · Disk pressure/ }));
    const detailRegion = await screen.findByRole('complementary', {
      name: 'Database VM · Disk pressure',
    });
    const header = within(detailRegion)
      .getByRole('button', { name: 'Back to list of Patrol attention' })
      .closest('div.sticky');
    expect(header).toHaveClass('top-0', 'bg-surface/95');

    // overflow-hidden would make the inbox section the sticky scroll container,
    // so on phones the header scrolled away with the page; overflow-clip keeps the
    // rounded-corner clipping without creating a scroll container.
    const inbox = screen.getByRole('region', { name: 'Patrol decision inbox' });
    expect(inbox).toHaveClass('overflow-clip', 'rounded-xl');
    expect(inbox).not.toHaveClass('overflow-hidden');
  });

  it('uses plain scan-row language while keeping unknown trust metadata in detail', async () => {
    const unknownTrust = item({
      state: 'unknown',
      evidenceFreshness: 'unknown',
      evidenceCompleteness: 'complete',
      protectionPosture: {
        ...item().protectionPosture!,
        state: 'unknown',
        explanation: 'Pulse has not received enough protection evidence to classify this resource.',
        providerStates: [
          {
            provider: 'pbs',
            source: 'recovery-points',
            scope: 'primary',
            jobState: 'unknown',
            historyCompleteness: 'complete',
            permissions: 'sufficient',
            evidenceIds: [],
            verificationExpected: true,
          },
        ],
      },
    });
    apiMocks.getList.mockResolvedValue(
      listResponse([unknownTrust], summary({ activeCount: 1, uncertainCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(unknownTrust));
    renderWorkbench();

    const row = await screen.findByRole('button', { name: /Database VM · Disk pressure/ });
    expect(within(row).queryByText(/Evidence/)).not.toBeInTheDocument();
    expect(within(row).queryByText(/timing/i)).not.toBeInTheDocument();
    expect(within(row).queryByText('Unknown / Complete')).not.toBeInTheDocument();
    expect(within(row).queryByText(/Protection/)).not.toBeInTheDocument();

    fireEvent.click(row);

    const detailRegion = await screen.findByRole('complementary', {
      name: 'Database VM · Disk pressure',
    });
    expect(within(detailRegion).getByText('Evidence recorded')).toBeInTheDocument();
    expect(within(detailRegion).getByText('Protection status unavailable')).toBeInTheDocument();
    expect(within(detailRegion).getByText('Job status unavailable')).toBeInTheDocument();
    expect(within(detailRegion).getByText('History: Complete')).toBeInTheDocument();
    expect(
      within(detailRegion).getByText(/not received enough protection evidence/i),
    ).toBeInTheDocument();
  });

  it('keeps repeated evidence observations available without overwhelming the default detail', async () => {
    const active = item();
    const expandedDetail = detail(active);
    expandedDetail.evidence = Array.from({ length: 5 }, (_, index) => ({
      ...expandedDetail.evidence[0],
      id: `evidence-${index + 1}`,
      observedAt: new Date(Date.parse(active.lastObservedAt) - index * 60_000).toISOString(),
    }));
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(expandedDetail);
    renderWorkbench();

    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );

    const detailRegion = await screen.findByRole('complementary', {
      name: 'Database VM · Disk pressure',
    });
    expect(within(detailRegion).getByText('5 observations')).toBeInTheDocument();
    expect(
      within(detailRegion).queryByText('Showing the latest 3 of 5 observations.'),
    ).not.toBeInTheDocument();
    expect(within(detailRegion).getByText('Show 2 older observations')).toBeInTheDocument();
  });

  it('does not turn partial coverage and an empty queue into a healthy claim', async () => {
    apiMocks.getList.mockResolvedValue(
      listResponse([], summary({ coverageState: 'partial', calm: true })),
    );
    renderWorkbench();

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'No items in this view' })).toBeInTheDocument();
    });
    expect(screen.getByText(/protection context is incomplete/i)).toBeInTheDocument();
    expect(
      screen.queryByRole('heading', { name: 'Nothing needs you right now' }),
    ).not.toBeInTheDocument();
  });

  it('marks an item reviewed and advances through the decision queue', async () => {
    const active = item();
    const next = item({ id: 'record-2', title: 'Database replication is delayed' });
    const reviewed = item({ state: 'acknowledged' });
    let isReviewed = false;
    apiMocks.getList.mockImplementation((filter: string) => {
      if (!isReviewed) {
        return Promise.resolve(
          listResponse([active, next], summary({ activeCount: 2, openCount: 2, calm: false })),
        );
      }
      const responseSummary = summary({
        activeCount: 1,
        openCount: 1,
        acknowledgedCount: 1,
        calm: false,
      });
      return Promise.resolve(
        filter === 'all'
          ? listResponse([reviewed, next], responseSummary)
          : listResponse([next], responseSummary),
      );
    });
    apiMocks.getDetail.mockImplementation((itemId: string) =>
      Promise.resolve(detail(itemId === active.id ? (isReviewed ? reviewed : active) : next)),
    );
    apiMocks.acknowledge.mockImplementation(() => {
      isReviewed = true;
      return Promise.resolve({ success: true });
    });
    apiMocks.unacknowledge.mockImplementation(() => {
      isReviewed = false;
      return Promise.resolve({ success: true });
    });
    renderWorkbench();

    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );
    expect(await screen.findByText('Decision 1 of 2')).toBeInTheDocument();
    expect(screen.getByTitle('Previous decision')).toBeDisabled();
    expect(screen.getByTitle('Next decision')).toBeEnabled();

    fireEvent.click(screen.getByTitle('Next decision'));
    expect(
      await screen.findByRole('complementary', { name: 'Database replication is delayed' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Decision 2 of 2')).toBeInTheDocument();
    expect(screen.getByTitle('Previous decision')).toBeEnabled();
    expect(screen.getByTitle('Next decision')).toBeDisabled();

    fireEvent.click(screen.getByTitle('Previous decision'));
    expect(
      await screen.findByRole('complementary', { name: 'Database VM · Disk pressure' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Decision 1 of 2')).toBeInTheDocument();
    fireEvent.click(await screen.findByRole('button', { name: 'Mark reviewed' }));

    await waitFor(() => expect(apiMocks.acknowledge).toHaveBeenCalledWith('record-1'));
    expect(await screen.findByRole('status')).toHaveTextContent(
      'Marked reviewed. 1 decision remains.',
    );
    expect(
      await screen.findByRole('complementary', { name: 'Database replication is delayed' }),
    ).toBeInTheDocument();
    expect(window.location.search).toBe('?attention=record-2');

    fireEvent.click(screen.getByRole('button', { name: 'Review handled issues' }));
    expect(
      await screen.findByRole('heading', { name: '1 reviewed or suppressed issue' }),
    ).toBeInTheDocument();
    expect(apiMocks.getList).toHaveBeenLastCalledWith('all');
    expect(screen.getByText('Reviewed', { exact: true })).toBeInTheDocument();

    fireEvent.click(
      screen.getByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Return to decision inbox' }));

    await waitFor(() => expect(apiMocks.unacknowledge).toHaveBeenCalledWith('record-1'));
    expect(await screen.findByRole('status')).toHaveTextContent(
      'Returned to decision inbox. No other handled issues remain.',
    );
    expect(
      screen.getByRole('heading', { name: 'No reviewed or suppressed issues' }),
    ).toBeInTheDocument();
  });

  it('requires an explicit reason and bounded duration before temporary suppression', async () => {
    const active = item();
    const suppressed = item({ state: 'suppressed' });
    const suppressedDetail = detail(suppressed);
    suppressedDetail.operationalRecord.suppression = {
      at: evaluatedAt,
      by: 'operator',
      reason: 'Planned storage maintenance',
      expiresAt: '2026-07-20T08:00:00Z',
    };
    apiMocks.getList
      .mockResolvedValueOnce(
        listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
      )
      .mockResolvedValue(
        listResponse([], summary({ activeCount: 0, suppressedCount: 1, calm: true })),
      );
    apiMocks.getDetail.mockResolvedValueOnce(detail(active)).mockResolvedValue(suppressedDetail);
    apiMocks.suppress.mockResolvedValue({ success: true });
    renderWorkbench();

    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Suppress temporarily' }));

    const submit = screen.getByRole('button', { name: 'Suppress temporarily' });
    expect(submit).toBeDisabled();
    expect(submit).toHaveClass('min-h-11', 'sm:min-h-0');
    expect(screen.getByRole('button', { name: 'Cancel' })).toHaveClass('min-h-11', 'sm:min-h-0');
    expect(
      screen.getByRole('combobox', {
        name: 'Return it to active attention after',
      }),
    ).toHaveClass('min-h-11', 'sm:min-h-9');
    fireEvent.input(
      screen.getByRole('textbox', {
        name: 'Why is this safe to hide from active attention?',
      }),
      { target: { value: 'Planned storage maintenance' } },
    );
    fireEvent.change(
      screen.getByRole('combobox', {
        name: 'Return it to active attention after',
      }),
      { target: { value: String(60 * 60 * 1000) } },
    );
    fireEvent.click(submit);

    await waitFor(() => {
      expect(apiMocks.suppress).toHaveBeenCalledWith(
        'record-1',
        'Planned storage maintenance',
        expect.any(String),
      );
    });
    expect(await screen.findByRole('status')).toHaveTextContent(
      'Suppressed temporarily. Your decision inbox is clear.',
    );
    expect(screen.getByRole('button', { name: 'Review handled issues' })).toBeInTheDocument();
    expect(
      await screen.findByRole('heading', { name: 'Nothing needs you right now' }),
    ).toBeInTheDocument();
  });

  it('keeps a reviewed issue reviewed when its suppression ends early', async () => {
    // Ending the suppression restores Acknowledged, not active attention, so
    // nothing on the way in or out may promise the decision inbox.
    const reviewed = item({ state: 'acknowledged' });
    const suppressed = item({ state: 'suppressed' });
    const acknowledgement = { at: evaluatedAt, by: 'admin' };
    const reviewedDetail = detail(reviewed);
    reviewedDetail.operationalRecord.acknowledgement = acknowledgement;
    const suppressedDetail = detail(suppressed);
    suppressedDetail.operationalRecord.acknowledgement = acknowledgement;
    suppressedDetail.operationalRecord.suppression = {
      at: evaluatedAt,
      by: 'admin',
      reason: 'Planned storage maintenance',
      expiresAt: '2026-07-20T08:00:00Z',
    };
    let isSuppressed = false;
    apiMocks.getList.mockImplementation((filter: string) => {
      const responseSummary = summary(
        isSuppressed ? { suppressedCount: 1 } : { acknowledgedCount: 1 },
      );
      return Promise.resolve(
        listResponse(
          filter === 'all' ? [isSuppressed ? suppressed : reviewed] : [],
          responseSummary,
        ),
      );
    });
    apiMocks.getDetail.mockImplementation(() =>
      Promise.resolve(isSuppressed ? suppressedDetail : reviewedDetail),
    );
    apiMocks.suppress.mockImplementation(() => {
      isSuppressed = true;
      return Promise.resolve({ success: true });
    });
    apiMocks.unsuppress.mockImplementation(() => {
      isSuppressed = false;
      return Promise.resolve({ success: true });
    });
    renderWorkbench();

    fireEvent.click(await screen.findByRole('button', { name: 'Reviewed and suppressed (1)' }));
    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Suppress temporarily' }));
    expect(
      screen.queryByRole('combobox', { name: 'Return it to active attention after' }),
    ).not.toBeInTheDocument();
    fireEvent.input(
      screen.getByRole('textbox', {
        name: 'Why is this safe to hide from active attention?',
      }),
      { target: { value: 'Planned storage maintenance' } },
    );
    fireEvent.change(screen.getByRole('combobox', { name: 'End suppression after' }), {
      target: { value: String(60 * 60 * 1000) },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Suppress temporarily' }));
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent(
        'Suppressed temporarily. 1 handled issue remains.',
      ),
    );

    const endSuppression = await screen.findByRole('button', { name: 'End suppression' });
    expect(
      screen.queryByRole('button', { name: 'Return to active attention' }),
    ).not.toBeInTheDocument();
    fireEvent.click(endSuppression);

    await waitFor(() => expect(apiMocks.unsuppress).toHaveBeenCalledWith('record-1'));
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent(
        'Suppression ended. It stays reviewed. 1 handled issue remains.',
      ),
    );
    expect(screen.getByRole('status')).not.toHaveTextContent('decision inbox');
    expect(
      screen.getByRole('heading', { name: '1 reviewed or suppressed issue' }),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole('button', { name: 'Return to decision inbox' }),
    ).toBeInTheDocument();
  });

  it('returns an unreviewed issue to the decision inbox when its suppression ends early', async () => {
    const active = item();
    const suppressed = item({ state: 'suppressed' });
    const suppressedDetail = detail(suppressed);
    suppressedDetail.operationalRecord.suppression = {
      at: evaluatedAt,
      by: 'admin',
      reason: 'Planned storage maintenance',
      expiresAt: '2026-07-20T08:00:00Z',
    };
    let isSuppressed = true;
    apiMocks.getList.mockImplementation((filter: string) => {
      if (isSuppressed) {
        return Promise.resolve(
          listResponse(filter === 'all' ? [suppressed] : [], summary({ suppressedCount: 1 })),
        );
      }
      return Promise.resolve(
        listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
      );
    });
    apiMocks.getDetail.mockImplementation(() =>
      Promise.resolve(isSuppressed ? suppressedDetail : detail(active)),
    );
    apiMocks.unsuppress.mockImplementation(() => {
      isSuppressed = false;
      return Promise.resolve({ success: true });
    });
    renderWorkbench();

    fireEvent.click(await screen.findByRole('button', { name: 'Reviewed and suppressed (1)' }));
    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );
    const returnToAttention = await screen.findByRole('button', {
      name: 'Return to active attention',
    });
    expect(screen.queryByRole('button', { name: 'End suppression' })).not.toBeInTheDocument();
    fireEvent.click(returnToAttention);

    await waitFor(() => expect(apiMocks.unsuppress).toHaveBeenCalledWith('record-1'));
    expect(await screen.findByRole('status')).toHaveTextContent(
      'Returned to decision inbox. No other handled issues remain.',
    );
    expect(
      screen.getByRole('heading', { name: 'No reviewed or suppressed issues' }),
    ).toBeInTheDocument();
  });

  it('announces the state the reload reports when the review changed after the detail loaded', async () => {
    // The detail still carries the acknowledgement, but the review was removed
    // elsewhere, so ending the suppression reopens the issue.
    const active = item();
    const suppressed = item({ state: 'suppressed' });
    const staleDetail = detail(suppressed);
    staleDetail.operationalRecord.acknowledgement = { at: evaluatedAt, by: 'admin' };
    staleDetail.operationalRecord.suppression = {
      at: evaluatedAt,
      by: 'admin',
      reason: 'Planned storage maintenance',
      expiresAt: '2026-07-20T08:00:00Z',
    };
    let isSuppressed = true;
    apiMocks.getList.mockImplementation((filter: string) =>
      Promise.resolve(
        isSuppressed
          ? listResponse(filter === 'all' ? [suppressed] : [], summary({ suppressedCount: 1 }))
          : listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
      ),
    );
    apiMocks.getDetail.mockImplementation(() =>
      Promise.resolve(isSuppressed ? staleDetail : detail(active)),
    );
    apiMocks.unsuppress.mockImplementation(() => {
      isSuppressed = false;
      return Promise.resolve({ success: true });
    });
    renderWorkbench();

    fireEvent.click(await screen.findByRole('button', { name: 'Reviewed and suppressed (1)' }));
    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );
    fireEvent.click(await screen.findByRole('button', { name: 'End suppression' }));

    await waitFor(() => expect(apiMocks.unsuppress).toHaveBeenCalledWith('record-1'));
    expect(await screen.findByRole('status')).toHaveTextContent(
      'Returned to decision inbox. No other handled issues remain.',
    );
  });

  it('offers every lasting Patrol decision on the finding that mirrors the alert', async () => {
    const active = item();
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    apiMocks.dismissFinding.mockResolvedValue(true);
    render(() => (
      <Router>
        <Route
          path="/patrol"
          component={() => <PatrolAttentionWorkbench findings={() => [mirroredFinding()]} />}
        />
      </Router>
    ));

    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );

    expect(await screen.findByText('Lasting decisions')).toBeInTheDocument();
    expect(screen.getByText(/Patrol also raised/i)).toHaveTextContent(
      'Disk on Database VM is 95% full',
    );
    const decisions = within(screen.getByRole('list', { name: 'Lasting decisions' }));
    for (const label of [
      'Remember as expected',
      'Dismiss: Not an issue',
      'Dismiss: Later',
      'Create rule',
    ]) {
      expect(decisions.getByRole('button', { name: label })).toBeInTheDocument();
    }
    expect(decisions.getByText(/stops raising it unless it gets worse/i)).toHaveTextContent(
      /Lasts until you reopen the finding/i,
    );
    expect(decisions.getByText(/Hides this for 7 days/i)).toBeInTheDocument();
    expect(
      decisions.getByText(/Permanent rule for this resource and category/i),
    ).toBeInTheDocument();
    // The temporary controls say so in one line instead of hiding it behind a toggle.
    expect(screen.getByText(/Both of these are short-term/i)).toBeInTheDocument();
    expect(screen.queryByText('More ways to manage this issue')).not.toBeInTheDocument();

    fireEvent.click(decisions.getByRole('button', { name: 'Remember as expected' }));
    const form = screen.getByRole('form', { name: 'Confirm Remember as expected' });
    fireEvent.input(within(form).getByLabelText(/Note for Patrol/i), {
      target: { value: 'This VM is a cold standby.' },
    });
    fireEvent.click(within(form).getByRole('button', { name: 'Confirm: Remember as expected' }));

    await waitFor(() =>
      expect(apiMocks.dismissFinding).toHaveBeenCalledWith(
        'finding-1',
        'expected_behavior',
        'This VM is a cold standby.',
      ),
    );
    expect(await screen.findByRole('status')).toHaveTextContent(/Remember as expected saved/i);
  });

  it('requires a written reason before creating a permanent rule from the detail', async () => {
    const active = item();
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    apiMocks.createRule.mockResolvedValue({ success: true, message: 'ok', rule: { id: 'r1' } });
    apiMocks.loadPatrolFindings.mockResolvedValue(undefined);
    render(() => (
      <Router>
        <Route
          path="/patrol"
          component={() => <PatrolAttentionWorkbench findings={() => [mirroredFinding()]} />}
        />
      </Router>
    ));
    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );
    const decisions = within(await screen.findByRole('list', { name: 'Lasting decisions' }));
    fireEvent.click(decisions.getByRole('button', { name: 'Create rule' }));

    const form = screen.getByRole('form', { name: 'Confirm Create rule' });
    const confirm = within(form).getByRole('button', { name: 'Confirm: Create rule' });
    expect(confirm).toBeDisabled();
    fireEvent.input(within(form).getByLabelText(/Why this rule/i), {
      target: { value: 'Archive volume is meant to run near full.' },
    });
    expect(confirm).not.toBeDisabled();
    fireEvent.click(confirm);

    await waitFor(() =>
      expect(apiMocks.createRule).toHaveBeenCalledWith({
        resourceId: 'pve:vm:101',
        resourceName: 'Database VM',
        category: 'capacity',
        description: 'Archive volume is meant to run near full.',
      }),
    );
    expect(apiMocks.loadPatrolFindings).toHaveBeenCalled();
    expect(await screen.findByRole('status')).toHaveTextContent(/Rule created/i);
    expect(screen.getByRole('link', { name: 'Manage suppression rules' })).toHaveAttribute(
      'href',
      '/patrol/activity#patrol-suppression-rules',
    );
  });

  it('shows the remembered decision and a reopen path instead of re-offering it', async () => {
    const active = item();
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    apiMocks.reopenFinding.mockResolvedValue(true);
    render(() => (
      <Router>
        <Route
          path="/patrol"
          component={() => (
            <PatrolAttentionWorkbench
              findings={() => [
                mirroredFinding({
                  status: 'dismissed',
                  dismissedReason: 'expected_behavior',
                  userNote: 'Cold standby.',
                }),
              ]}
            />
          )}
        />
      </Router>
    ));
    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );

    expect(await screen.findByText(/Remembered as expected/i)).toBeInTheDocument();
    expect(screen.getByText(/Note: Cold standby/i)).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Lasting decisions' })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Reopen finding' }));
    await waitFor(() => expect(apiMocks.reopenFinding).toHaveBeenCalledWith('finding-1'));
  });

  it('explains that an alert with no Patrol finding has nothing for Patrol to remember', async () => {
    const active = item();
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    const onOpenFindings = vi.fn();
    render(() => (
      <Router>
        <Route
          path="/patrol"
          component={() => (
            <PatrolAttentionWorkbench findings={() => []} onOpenFindings={onOpenFindings} />
          )}
        />
      </Router>
    ));
    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );

    expect(await screen.findByText(/nothing for Patrol to remember here/i)).toHaveTextContent(
      /turn it off for Database VM under alert thresholds/i,
    );
    expect(screen.queryByRole('list', { name: 'Lasting decisions' })).not.toBeInTheDocument();
    // The thresholds open on the subject's platform tab, searched to it,
    // instead of the top of every threshold section.
    expect(screen.getByRole('link', { name: 'Adjust alert thresholds' })).toHaveAttribute(
      'href',
      '/alerts/thresholds/proxmox?q=Database+VM',
    );
    // With no open finding on the resource the scoped list would be empty.
    expect(
      screen.queryByRole('button', { name: 'Browse Patrol findings for this resource' }),
    ).not.toBeInTheDocument();
  });

  it('offers lasting decisions only for the finding that restates this alert, not a sibling alert on the same resource', async () => {
    // Two filesystem alerts on one host share the host's resource ID and kind.
    const active = item();
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    render(() => (
      <Router>
        <Route
          path="/patrol"
          component={() => (
            <PatrolAttentionWorkbench
              findings={() => [
                mirroredFinding({
                  id: 'finding-other-disk',
                  title: 'Disk /backup on Database VM is 92% full',
                  mirrorsAlertId: 'record-2',
                }),
              ]}
            />
          )}
        />
      </Router>
    ));
    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );

    expect(await screen.findByText(/keeps it separate from this alert/i)).toHaveTextContent(
      'Patrol also raised Disk /backup on Database VM is 92% full for this resource',
    );
    expect(screen.queryByRole('list', { name: 'Lasting decisions' })).not.toBeInTheDocument();
  });

  it('names Patrol findings on the same resource that do not restate the alert and opens them', async () => {
    const active = item();
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    const onOpenFindings = vi.fn();
    const [findings, setFindings] = createSignal<UnifiedFinding[]>([
      mirroredFinding({
        id: 'finding-restarts',
        category: 'reliability',
        title: 'Database VM restarted three times today',
        mirrorsAlertId: undefined,
        mirrorsAlertType: undefined,
      }),
      mirroredFinding({ id: 'finding-resolved', status: 'resolved', mirrorsAlertId: undefined }),
      mirroredFinding({
        id: 'finding-elsewhere',
        resourceId: 'pve:vm:102',
        mirrorsAlertId: undefined,
      }),
    ]);
    render(() => (
      <Router>
        <Route
          path="/patrol"
          component={() => (
            <PatrolAttentionWorkbench findings={findings} onOpenFindings={onOpenFindings} />
          )}
        />
      </Router>
    ));
    fireEvent.click(
      await screen.findByRole('button', {
        name: /Database VM · Disk pressure/,
      }),
    );

    expect(await screen.findByText(/keeps it separate from this alert/i)).toHaveTextContent(
      'Patrol also raised Database VM restarted three times today for this resource',
    );
    expect(screen.queryByText(/has not raised a finding/i)).not.toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Lasting decisions' })).not.toBeInTheDocument();
    fireEvent.click(
      screen.getByRole('button', { name: 'Browse Patrol findings for this resource' }),
    );
    expect(onOpenFindings).toHaveBeenCalledWith(active);

    setFindings((current) => [
      ...current,
      mirroredFinding({
        id: 'finding-io',
        title: 'Database VM disk latency is high',
        mirrorsAlertId: undefined,
      }),
    ]);
    expect(await screen.findByText(/keeps them separate from this alert/i)).toHaveTextContent(
      'Patrol also raised 2 findings for this resource',
    );
  });

  it("leads the item with Patrol's answer and opens its waiting fix in the shared review", async () => {
    const active = item();
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    apiMocks.getAction.mockResolvedValue({ audit: { id: 'act-db-start' } });
    apiMocks.loadPatrolFindings.mockResolvedValue(undefined);
    const onOpenFindings = vi.fn();
    const withFix = mirroredFinding({
      id: 'finding-db',
      title: 'Database VM cannot reach its storage',
      mirrorsAlertId: undefined,
      mirrorsAlertType: undefined,
      investigationStatus: 'completed',
      investigationRecord: {
        id: 'record-1',
        finding_id: 'finding-db',
        subject: { resource_id: 'pve:vm:101' },
        trigger: { detected_at: '2026-07-19T07:00:00Z' },
        status: 'completed',
        evidence: [],
        verification: [],
        rollback: [],
        tools_used: [],
        started_at: '2026-07-19T07:01:00Z',
        conclusion:
          '### Root Cause\nThe storage VM is stopped.\n\n### Conclusion\nNEEDS_ATTENTION: The storage VM is stopped. Start it.',
        action: {
          action_id: 'act-db-start',
          resource_id: 'pve:vm:200',
          capability_name: 'start',
          state: 'pending_approval',
          plan: {
            actionId: 'act-db-start',
            requestId: 'proposal-db-start',
            allowed: true,
            requiresApproval: true,
            approvalPolicy: 'admin',
            rollbackAvailable: false,
          },
        },
      },
    });
    render(() => (
      <Router>
        <Route
          path="/patrol"
          component={() => (
            <PatrolAttentionWorkbench findings={() => [withFix]} onOpenFindings={onOpenFindings} />
          )}
        />
      </Router>
    ));

    // The row says a fix is waiting before the item is opened.
    expect(await screen.findByTestId('patrol-attention-row-finding')).toHaveTextContent(
      'Fix ready to approve',
    );
    fireEvent.click(await screen.findByRole('button', { name: /Database VM · Disk pressure/ }));

    const answer = within(await screen.findByTestId('patrol-attention-finding'));
    expect(answer.getByText('Database VM cannot reach its storage')).toBeInTheDocument();
    expect(answer.getByText('The storage VM is stopped. Start it.')).toBeInTheDocument();
    // The item's generic advice steps aside for Patrol's answer.
    expect(screen.queryByText('Next step')).not.toBeInTheDocument();

    fireEvent.click(answer.getByRole('button', { name: 'Review and approve' }));
    const review = await screen.findByRole('dialog', { name: 'Governed action review' });
    expect(review).toHaveTextContent('act-db-start');
    expect(apiMocks.getAction).toHaveBeenCalledWith('act-db-start');

    fireEvent.click(within(review).getByRole('button', { name: 'Complete action' }));
    await waitFor(() => expect(apiMocks.loadPatrolFindings).toHaveBeenCalled());

    // The detail re-reads after the action changed, so find the answer again.
    fireEvent.click(within(review).getByRole('button', { name: 'Close action review' }));
    fireEvent.click(
      within(await screen.findByTestId('patrol-attention-finding')).getByRole('button', {
        name: 'Open the full finding',
      }),
    );
    expect(onOpenFindings).toHaveBeenCalledWith(active);
  });

  it('keeps the generic next step when Patrol has no finding on the item', async () => {
    const active = item({ recommendedNextStep: 'Check the disk before making changes.' });
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(active));
    render(() => (
      <Router>
        <Route path="/patrol" component={() => <PatrolAttentionWorkbench findings={() => []} />} />
      </Router>
    ));
    fireEvent.click(await screen.findByRole('button', { name: /Database VM · Disk pressure/ }));

    expect(await screen.findByText('Check the disk before making changes.')).toBeInTheDocument();
    expect(screen.queryByTestId('patrol-attention-finding')).not.toBeInTheDocument();
    expect(screen.queryByTestId('patrol-attention-row-finding')).not.toBeInTheDocument();
  });

  it('collapses a flapping item into one label and a summarised timeline', async () => {
    const flapping = item({
      id: 'record-flap',
      operationalRecordId: 'record-flap',
      kind: 'docker-container-state',
      title: 'Docker container state on shlink-web-clientX',
      subjectResourceName: 'shlink-web-clientX',
      severity: 'warning',
      flapping: {
        transitionCount: 11,
        windowHours: 24,
        firstTransitionAt: '2026-07-18T09:00:00Z',
        lastTransitionAt: '2026-07-19T07:30:00Z',
      },
    });
    const flappingDetail = detail(flapping);
    flappingDetail.timeline = Array.from({ length: 11 }, (_, index) => ({
      id: `flap-${index}`,
      operationalRecordId: 'record-flap',
      from: index % 2 === 0 ? 'open' : 'resolved',
      to: index % 2 === 0 ? 'resolved' : 'open',
      at: `2026-07-18T${String(9 + index).padStart(2, '0')}:00:00Z`,
      cause: index % 2 === 0 ? 'recovery_evidence' : 'detector_decision',
      causeKey: 'runtime-state',
      evidenceIds: [],
    }));
    apiMocks.getList.mockResolvedValue(
      listResponse([flapping], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(flappingDetail);
    renderWorkbench();

    const row = await screen.findByRole('button', {
      name: /shlink-web-clientX · Docker container state/,
    });
    expect(within(row).getByText('Flapping · 11 changes in 24h')).toBeInTheDocument();
    fireEvent.click(row);

    expect(
      await screen.findByText(/switched between open and resolved 11 times in the last day/i),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByText('Evidence and history'));
    expect(screen.getByText(/11 open\/resolved changes in the last 24 hours/i)).toBeInTheDocument();
    expect(screen.getByText('Show all 11 transitions')).toBeInTheDocument();
  });

  it('shows an alert handed to its Pulse agent as moved, not recovered', async () => {
    const reason =
      'Alert moved to pve1 (Host Agent). This is not a recovery: check the agent for the current reading.';
    const moved = item({
      id: 'record-moved',
      operationalRecordId: 'record-moved',
      subjectResourceId: 'pve1',
      subjectResourceName: 'pve1',
      subjectResourceType: 'node',
      kind: 'memory',
      title: 'Memory on pve1',
      plainLanguageSummary: 'Memory usage at 95%',
      severity: 'warning',
      state: 'resolved',
      protectionPosture: undefined,
    });
    const movedDetail = detail(moved);
    movedDetail.timeline = [
      ...movedDetail.timeline,
      {
        id: 'transition-moved',
        operationalRecordId: 'record-moved',
        from: 'open',
        to: 'resolved',
        at: '2026-07-19T07:45:00Z',
        cause: 'ownership_transferred',
        causeKey: 'memory:pve1',
        evidenceIds: ['evidence-handover'],
        reason,
      },
    ];
    window.history.replaceState({}, '', '/patrol?attention=record-moved');
    apiMocks.getList.mockResolvedValue(listResponse([], summary()));
    apiMocks.getDetail.mockResolvedValue(movedDetail);
    renderWorkbench();

    const panel = await screen.findByRole('complementary', { name: 'pve1 · Memory' });
    expect(await within(panel).findByText('Moved')).toBeInTheDocument();
    expect(within(panel).queryByText('Resolved')).not.toBeInTheDocument();
    // The account sits under the summary, outside the collapsed history.
    const summaryLine = within(panel).getByText('Memory usage at 95%');
    expect(summaryLine.nextElementSibling).toHaveTextContent(reason);
    expect(summaryLine.nextElementSibling?.closest('details')).toBeNull();

    fireEvent.click(within(panel).getByText('Evidence and history'));
    expect(within(panel).getByText('Open to Resolved')).toBeInTheDocument();
    expect(within(panel).getByText(/Ownership transferred/)).toBeInTheDocument();
    expect(within(panel).queryByText(/Recovery evidence/)).not.toBeInTheDocument();
  });

  it('opens the canonical governed action review from an eligible attention item', async () => {
    const actionOffer = {
      targetResourceId: 'docker:host-1/container-1',
      capability: 'restart',
      kind: 'container_restart',
      label: 'Restart this container',
      mode: 'plan' as const,
      risk: 'low' as const,
      approval: 'required' as const,
      eligibility: 'eligible' as const,
      reasons: ['fresh_confirmed_unhealthy_container'],
      evidenceIds: ['evidence-1'],
      expectedPostcondition: 'The same container is observed running after the restart.',
      verificationPolicy: 'Pulse requires a fresh container readback.',
      requiresApproval: true,
    };
    const active = item({
      subjectResourceId: 'docker:host-1/container-1',
      subjectResourceName: 'API container',
      subjectResourceType: 'app-container',
      kind: 'docker-container-health',
      title: 'API container is unhealthy',
      availableActions: [actionOffer],
    });
    const completed = item({
      ...active,
      availableActions: [{ ...actionOffer, actionId: 'act-attention-restart' }],
      verificationState: 'succeeded',
    });
    apiMocks.getList.mockResolvedValue(
      listResponse([active], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail
      .mockResolvedValueOnce(detail(active))
      .mockResolvedValueOnce(detail(completed));
    apiMocks.planAction.mockResolvedValue({ actionId: 'act-attention-restart' });
    apiMocks.getAction.mockResolvedValue({ audit: { id: 'act-attention-restart' } });
    renderWorkbench();

    fireEvent.click(
      await screen.findByRole('button', {
        name: /API container is unhealthy/,
      }),
    );
    const trigger = await screen.findByRole('button', { name: 'Review and approve' });
    expect(
      screen.getByText(/explicit review and approval before Pulse sends anything/i),
    ).toBeInTheDocument();
    fireEvent.click(trigger);

    await waitFor(() => {
      expect(apiMocks.planAction).toHaveBeenCalledWith('record-1', 'restart');
      expect(apiMocks.getAction).toHaveBeenCalledWith('act-attention-restart');
    });
    // Patrol holds this review in memory and already links its subject, so
    // the review must not offer a resource link that Back could not return from.
    expect(await screen.findByRole('dialog', { name: 'Governed action review' })).toHaveAttribute(
      'data-resource-link',
      'hidden',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Complete action' }));
    const currentTrigger = await screen.findByRole('button', { name: 'Review action' });
    expect(currentTrigger).not.toBe(trigger);
    expect(screen.getByText(/recorded the action result below/i)).toBeInTheDocument();
    expect(screen.getByText(/action postcondition was confirmed/i)).toBeInTheDocument();
    expect(screen.queryByText(/container is healthy/i)).not.toBeInTheDocument();
    expect(
      screen.queryByText(/explicit review and approval before Pulse sends anything/i),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Close action review' }));
    await waitFor(() => expect(currentTrigger).toHaveFocus());
  });

  it('uses review-issue wording in Watch only mode and paginates beyond the 50-item first page', async () => {
    const firstPage = Array.from({ length: 50 }, (_, index) =>
      item({
        id: `record-${index + 1}`,
        operationalRecordId: `record-${index + 1}`,
        title: `Alert item ${index + 1}`,
        subjectResourceName: `host-${index + 1}`,
      }),
    );
    const secondPage = Array.from({ length: 16 }, (_, index) =>
      item({
        id: `record-${51 + index}`,
        operationalRecordId: `record-${51 + index}`,
        title: `Alert item ${51 + index}`,
        subjectResourceName: `host-${51 + index}`,
      }),
    );
    const fullSummary = summary({ activeCount: 66, openCount: 66, calm: false });

    apiMocks.getList.mockImplementation((_filter: string, page?: number) => {
      if (page === 2) {
        return Promise.resolve({
          data: secondPage,
          summary: fullSummary,
          meta: { page: 2, limit: 50, total: 66, totalPages: 2 },
        });
      }
      return Promise.resolve({
        data: firstPage,
        summary: fullSummary,
        meta: { page: 1, limit: 50, total: 66, totalPages: 2 },
      });
    });

    renderWorkbench({ autonomyLevel: 'approval', autonomyLocked: true });

    expect(await screen.findByRole('heading', { name: '66 issues to review' })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: /decisions need you/i })).not.toBeInTheDocument();
    expect(screen.getByTestId('patrol-attention-pagination-summary')).toHaveTextContent(
      'Showing 5 of 66 issues (50 loaded)',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Show 50 of 66 issues' }));
    expect(screen.getByTestId('patrol-attention-pagination-summary')).toHaveTextContent(
      'Showing 50 of 66 issues (50 loaded)',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Load more (16 remaining)' }));

    await waitFor(() => expect(apiMocks.getList).toHaveBeenCalledWith('active', 2, 50));
    expect(await screen.findByRole('button', { name: /Alert item 66/ })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Load more/ })).not.toBeInTheDocument();
  });

  it('does not show green calm reassurance when Patrol requires setup, is off, or has quiet work while non-ready', async () => {
    const calm = summary({ evaluatedAt: new Date(Date.now() - 60_000).toISOString() });
    apiMocks.getList.mockResolvedValue(listResponse([], calm));

    renderWorkbench({ patrolCheckState: 'setup_required' });
    expect(
      await screen.findByRole('heading', { name: 'No items in your Inbox' }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/Finish Patrol setup above before Patrol can check your environment/i),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('heading', { name: 'Nothing needs you right now' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByText(/Checked /i)).not.toBeInTheDocument();

    cleanup();
    renderWorkbench({ patrolCheckState: 'off' });
    expect(
      await screen.findByRole('heading', { name: 'No items in your Inbox' }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/No open alert items right now\. Patrol is off\./i),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('heading', { name: 'Nothing needs you right now' }),
    ).not.toBeInTheDocument();

    cleanup();
    const quietItem = item({
      id: 'att-quiet-off',
      title: 'Background safe task',
      availableActions: [
        {
          actionId: 'act-safe',
          targetResourceId: 'vm-101',
          capability: 'service.restart',
          kind: 'command',
          label: 'Restart safe service',
          mode: 'execute',
          risk: 'low',
          approval: 'not-required',
          eligibility: 'eligible',
          reasons: [],
          evidenceIds: [],
          expectedPostcondition: 'Service resumes cleanly.',
          verificationPolicy: 'Confirm healthy heartbeat.',
          requiresApproval: false,
        },
      ],
    });
    apiMocks.getList.mockResolvedValue(
      listResponse([quietItem], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    renderWorkbench({ autonomyLevel: 'assisted', patrolCheckState: 'failed' });
    expect(
      await screen.findByRole('heading', { name: 'No items in your Inbox' }),
    ).toBeInTheDocument();
    expect(screen.getByText(/The last Patrol check did not complete/i)).toBeInTheDocument();
    expect(
      screen.queryByRole('heading', { name: 'Nothing needs you right now' }),
    ).not.toBeInTheDocument();
  });

  it('omits protection status in the detail strip when the item carries no protection posture', async () => {
    const plainItem = item({ id: 'att-plain', title: 'Sustained CPU load' });
    delete (plainItem as { protectionPosture?: unknown }).protectionPosture;
    apiMocks.getList.mockResolvedValue(
      listResponse([plainItem], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(plainItem));

    renderWorkbench();

    fireEvent.click(await screen.findByRole('button', { name: /Sustained CPU load/i }));
    const detailRegion = await screen.findByRole('complementary', { name: /Sustained CPU load/i });
    expect(
      within(detailRegion).queryByText('Protection status unavailable'),
    ).not.toBeInTheDocument();
  });

  it('offers Mark resolved and lasting decisions directly on a patrol_finding item without self-referential copy or nested clipping', async () => {
    const directItem = item({
      id: 'finding-direct-99',
      operationalRecordId: 'finding-direct-99',
      kind: 'patrol_finding',
      subjectResourceId: 'node:pve-main',
      subjectResourceName: 'pve-main',
      title: 'Sustained CPU load on pve-main',
      plainLanguageSummary: 'CPU stayed above 85% for 25 minutes.',
    });
    const ownFinding: UnifiedFinding = {
      id: 'finding-direct-99',
      source: 'ai-patrol',
      severity: 'warning',
      category: 'reliability',
      resourceId: 'node:pve-main',
      resourceName: 'pve-main',
      resourceType: 'node',
      title: 'Sustained CPU load on pve-main',
      description: 'CPU stayed above 85% for 25 minutes.',
      detectedAt: directItem.firstObservedAt,
      status: 'active',
    };
    let resolved = false;
    apiMocks.resolveFinding.mockImplementation(async () => {
      resolved = true;
      return true;
    });
    apiMocks.getList.mockImplementation(async () =>
      resolved
        ? listResponse([], summary({ activeCount: 0, openCount: 0, resolvedCount: 1, calm: true }))
        : listResponse([directItem], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(directItem));

    renderWorkbench({ findings: () => (resolved ? [] : [ownFinding]) });
    fireEvent.click(await screen.findByRole('button', { name: /Sustained CPU load/i }));

    const detailRegion = await screen.findByRole('complementary', {
      name: /Sustained CPU load/i,
    });
    expect(detailRegion.parentElement).not.toHaveClass('lg:max-h-208');
    expect(
      within(detailRegion).queryByText(/keeps it separate from this alert/i),
    ).not.toBeInTheDocument();
    expect(within(detailRegion).queryByTestId('patrol-attention-finding')).not.toBeInTheDocument();
    expect(
      within(detailRegion).getByText(/Decide how Patrol should handle this finding going forward/i),
    ).toBeInTheDocument();

    fireEvent.click(within(detailRegion).getByRole('button', { name: 'Mark resolved' }));
    fireEvent.input(within(detailRegion).getByLabelText(/Note for Patrol \(optional\)/i), {
      target: { value: 'Restarted stalled backup worker' },
    });
    fireEvent.click(within(detailRegion).getByRole('button', { name: 'Confirm: Mark resolved' }));

    await vi.waitFor(() =>
      expect(apiMocks.resolveFinding).toHaveBeenCalledWith(
        'finding-direct-99',
        'Restarted stalled backup worker',
      ),
    );
    await vi.waitFor(() =>
      expect(
        screen.queryByRole('complementary', { name: /Sustained CPU load/i }),
      ).not.toBeInTheDocument(),
    );
    expect(await screen.findByRole('status')).toHaveTextContent(
      /Marked resolved\. Your decision inbox is clear\./i,
    );
  });

  it('reloads attention list and detail when reopening a remembered finding', async () => {
    const directItem = item({
      id: 'finding-direct-101',
      operationalRecordId: 'finding-direct-101',
      kind: 'patrol_finding',
      subjectResourceId: 'node:pve-main',
      subjectResourceName: 'pve-main',
      title: 'Expected nightly scrub load',
      plainLanguageSummary: 'Nightly scrub uses high IO.',
    });
    const dismissedFinding: UnifiedFinding = {
      id: 'finding-direct-101',
      source: 'ai-patrol',
      severity: 'warning',
      category: 'performance',
      resourceId: 'node:pve-main',
      resourceName: 'pve-main',
      resourceType: 'node',
      title: 'Expected nightly scrub load',
      description: 'Nightly scrub uses high IO.',
      detectedAt: directItem.firstObservedAt,
      status: 'dismissed',
      dismissedReason: 'expected_behavior',
    };
    apiMocks.reopenFinding.mockResolvedValue(true);
    apiMocks.getList.mockResolvedValue(
      listResponse([directItem], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(directItem));

    renderWorkbench({ findings: () => [dismissedFinding] });
    fireEvent.click(await screen.findByRole('button', { name: /Expected nightly scrub load/i }));

    const detailRegion = await screen.findByRole('complementary', {
      name: /Expected nightly scrub load/i,
    });
    const listCallsBefore = apiMocks.getList.mock.calls.length;
    const detailCallsBefore = apiMocks.getDetail.mock.calls.length;

    fireEvent.click(within(detailRegion).getByRole('button', { name: 'Reopen finding' }));

    await vi.waitFor(() =>
      expect(apiMocks.reopenFinding).toHaveBeenCalledWith('finding-direct-101'),
    );
    await vi.waitFor(() =>
      expect(apiMocks.getList.mock.calls.length).toBeGreaterThan(listCallsBefore),
    );
    await vi.waitFor(() =>
      expect(apiMocks.getDetail.mock.calls.length).toBeGreaterThan(detailCallsBefore),
    );
  });

  it('surfaces an error if Mark resolved fails instead of pretending it succeeded', async () => {
    const directItem = item({
      id: 'finding-direct-100',
      operationalRecordId: 'finding-direct-100',
      kind: 'patrol_finding',
      subjectResourceId: 'node:pve-main',
      subjectResourceName: 'pve-main',
      title: 'Backup job overdue on pve-main',
      plainLanguageSummary: 'No completed backup for 3 days.',
    });
    const ownFinding: UnifiedFinding = {
      id: 'finding-direct-100',
      source: 'ai-patrol',
      severity: 'warning',
      category: 'backup',
      resourceId: 'node:pve-main',
      resourceName: 'pve-main',
      resourceType: 'node',
      title: 'Backup job overdue on pve-main',
      description: 'No completed backup for 3 days.',
      detectedAt: directItem.firstObservedAt,
      status: 'active',
    };
    apiMocks.resolveFinding.mockResolvedValue(false);
    apiMocks.getList.mockResolvedValue(
      listResponse([directItem], summary({ activeCount: 1, openCount: 1, calm: false })),
    );
    apiMocks.getDetail.mockResolvedValue(detail(directItem));

    renderWorkbench({ findings: () => [ownFinding] });
    fireEvent.click(await screen.findByRole('button', { name: /Backup job overdue/i }));

    const detailRegion = await screen.findByRole('complementary', {
      name: /Backup job overdue/i,
    });
    fireEvent.click(within(detailRegion).getByRole('button', { name: 'Mark resolved' }));
    fireEvent.click(within(detailRegion).getByRole('button', { name: 'Confirm: Mark resolved' }));

    await vi.waitFor(() =>
      expect(apiMocks.resolveFinding).toHaveBeenCalledWith('finding-direct-100', undefined),
    );
    expect(await within(detailRegion).findByRole('alert')).toHaveTextContent(
      /Patrol could not resolve this finding/i,
    );
  });
});
