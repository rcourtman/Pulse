import { Route, Router, useLocation } from '@solidjs/router';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal, onMount, type JSX } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { patrolRoundsStore } from '@/stores/patrolRounds';
import * as policy from '@/stores/sessionPresentationPolicy';
import * as releases from '@/utils/featureReleases';
import { setKioskMode } from '@/utils/url';
import { PatrolIntelligenceSurface } from '../PatrolIntelligenceSurface';
import { PatrolIntroduction } from '../PatrolIntroduction';
import * as access from '../patrolSessionAccess';

const patrolState = vi.hoisted(() => ({
  setupOnly: false,
  enabled: true,
  autonomyLevel: 'approval' as 'monitor' | 'approval' | 'assisted' | 'full',
  autoFixLocked: false,
  lastDigestEffectiveMode: undefined as string | undefined,
  approvalCount: (): number => 0,
  activeAlerts: 1,
  aiOn: true as boolean | null,
  offeredWithoutAI: true,
  canManage: true,
  deferInitialLoads: false,
  finishDigest: undefined as (() => void) | undefined,
  finishRecentWork: undefined as (() => void) | undefined,
}));

vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    get patrolPendingApprovals() {
      return Array.from({ length: patrolState.approvalCount() });
    },
    patrolFindings: [],
  },
}));

vi.mock('../usePatrolIntelligenceState', () => ({
  usePatrolIntelligenceState: () => ({
    shouldShowPatrolSetupOnly: () => patrolState.setupOnly,
    patrolEnabledLocal: () => patrolState.enabled,
    autonomyLevel: () => patrolState.autonomyLevel,
    autoFixLocked: () => patrolState.autoFixLocked,
    setActiveTab: vi.fn(),
    setSelectedRun: vi.fn(),
    setFindingsFilterOverride: vi.fn(),
  }),
}));

vi.mock('@/stores/aiAvailability', () => ({
  aiAvailabilityStore: {
    get enabled() {
      return patrolState.aiOn;
    },
  },
}));

vi.mock('@/stores/patrolAvailability', () => ({
  patrolIsOffered: () => patrolState.aiOn || patrolState.offeredWithoutAI,
}));

vi.mock('../patrolSessionAccess', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../patrolSessionAccess')>()),
  sessionCanManagePatrolSettings: () => patrolState.canManage,
}));

vi.mock('../PatrolPageHeader', () => ({ PatrolPageHeader: () => <h1>Patrol</h1> }));
vi.mock('../PatrolUpdatesPanel', () => ({
  PatrolUpdatesPanel: () => {
    const location = useLocation();
    return (
      <button type="button" data-search={location.search}>
        Updates
      </button>
    );
  },
}));
vi.mock('@/components/patrol', () => ({ ApprovalBanner: () => <div>Approvals</div> }));
vi.mock('@/components/AI/FindingsPanel', () => ({
  FindingsPanel: (props: { reviewOnly?: boolean; filterFindingIds?: string[] }) => (
    <div data-testid="finding-review" data-only={String(props.reviewOnly)}>
      {props.filterFindingIds?.join()}
    </div>
  ),
}));
vi.mock('../PatrolLogPanel', () => ({
  PatrolLogPanel: () => <div>Patrol log</div>,
  PatrolHandledPanel: () => <div>Update attempts in the last 7 days</div>,
}));
vi.mock('../PatrolRoundsPanel', () => ({
  PatrolRoundsPanel: (props: { review?: (finding: { id: string }) => JSX.Element }) => (
    <div>
      <h2>Needs you</h2>
      {props.review?.({ id: 'f1' })}
    </div>
  ),
}));
vi.mock('../PatrolChecksPanel', () => ({
  PatrolChecksPanel: () => <div>What Patrol checks</div>,
}));

vi.mock('../PatrolIntelligenceHeader', () => ({
  PatrolIntelligenceHeader: () => <div>Patrol header</div>,
}));

vi.mock('../PatrolIntelligenceBanners', () => ({
  PatrolIntelligenceBanners: () => <div>Patrol banners</div>,
}));

vi.mock('../PatrolAttentionWorkbench', () => ({
  PatrolAttentionWorkbench: (props: {
    onOpenFindings?: (item: Record<string, unknown>) => void;
  }) => (
    <button
      type="button"
      onClick={() =>
        props.onOpenFindings?.({
          subjectResourceId: 'vm-101',
          subjectResourceName: 'Database VM',
        })
      }
    >
      Open scoped finding options
    </button>
  ),
}));

vi.mock('../PatrolIntelligenceWorkspace', () => ({
  PatrolIntelligenceWorkspace: (props: {
    findingResourceId?: string;
    findingResourceName?: string;
  }) => (
    <div
      data-testid="patrol-workspace"
      data-resource-id={props.findingResourceId ?? ''}
      data-resource-name={props.findingResourceName ?? ''}
    />
  ),
}));

vi.mock('../PatrolObjectivesPanel', () => ({
  PatrolObjectivesPanel: () => <button type="button">Objectives</button>,
}));

vi.mock('../PatrolRecentWorkPanel', () => ({
  PatrolRecentWorkPanel: (props: { onInitialLoad?: () => void }) => {
    onMount(() => {
      patrolState.finishRecentWork = props.onInitialLoad;
      if (!patrolState.deferInitialLoads) props.onInitialLoad?.();
    });
    return <div>Recent work</div>;
  },
}));

vi.mock('../PatrolWeeklyDigestCard', () => ({
  PatrolWeeklyDigestCard: (props: {
    onInitialLoad?: () => void;
    effectiveAutonomyMode?: string;
  }) => {
    patrolState.lastDigestEffectiveMode = props.effectiveAutonomyMode;
    onMount(() => {
      patrolState.finishDigest = props.onInitialLoad;
      if (!patrolState.deferInitialLoads) props.onInitialLoad?.();
    });
    return <div data-digest-mode={props.effectiveAutonomyMode ?? ''}>This week</div>;
  },
}));

vi.mock('@/stores/actionInbox', () => ({
  actionInboxStore: { pendingActionCount: 0 },
}));

vi.mock('@/stores/patrolAttention', () => ({
  patrolAttentionStore: {
    summary: () => ({ activeCount: patrolState.activeAlerts }),
    select: vi.fn(),
  },
}));

vi.mock('@/components/shared/Button', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/components/shared/Button')>()),
  Button: (props: { 'aria-label'?: string; onClick?: () => void; children?: JSX.Element }) => (
    <button type="button" aria-label={props['aria-label']} onClick={() => props.onClick?.()}>
      {props.children}
    </button>
  ),
}));

vi.mock('@/components/shared/MetadataBadge', () => ({
  MetadataBadge: (props: { children?: JSX.Element }) => <span>{props.children}</span>,
}));

const renderSurface = () =>
  render(() => (
    <Router>
      <Route path="*" component={PatrolIntelligenceSurface} />
    </Router>
  ));

const openAlertReview = () =>
  fireEvent.click(screen.getByRole('button', { name: 'Review alerts with Patrol' }));

const completedRound = () =>
  vi.spyOn(patrolRoundsStore, 'rounds').mockReturnValue({
    enabled: true,
    completed_at: '2026-12-27T09:00:00Z',
    total: 1,
    attention: 0,
    checks: [],
    resources: [],
  });

const introduction = () => screen.queryByRole('region', { name: 'Meet Patrol' });

describe('PatrolIntelligenceSurface finding handoff', () => {
  beforeEach(() => {
    window.history.replaceState(null, '', '/patrol');
  });

  afterEach(() => {
    cleanup();
    setKioskMode(false);
    localStorage.removeItem('pulse-introduced-patrolWithoutAI');
    patrolState.setupOnly = false;
    patrolState.enabled = true;
    patrolState.autonomyLevel = 'approval';
    patrolState.autoFixLocked = false;
    patrolState.lastDigestEffectiveMode = undefined;
    patrolState.approvalCount = () => 0;
    patrolState.activeAlerts = 1;
    patrolState.aiOn = true;
    patrolState.offeredWithoutAI = true;
    patrolState.canManage = true;
    patrolState.deferInitialLoads = false;
    patrolState.finishDigest = undefined;
    patrolState.finishRecentWork = undefined;
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('puts the one-time introduction above approvals and the finding review', () => {
    completedRound();
    renderSurface();
    const review = screen.getByTestId('finding-review');
    const intro = screen.getByRole('region', { name: 'Meet Patrol' });
    expect(screen.getByRole('tabpanel', { name: 'Overview' })).toContainElement(intro);
    expect(screen.getByText('Approvals')).toAppearBefore(review);
    expect(intro).toAppearBefore(screen.getByText('Approvals'));
    const checks = screen.getByText('What Patrol checks');
    expect(review).toAppearBefore(checks);
    expect(checks).toAppearBefore(screen.getByText('Update attempts in the last 7 days'));
    expect(checks).toAppearBefore(screen.getByRole('region', { name: 'More Patrol can do' }));
    expect(screen.getByRole('link', { name: 'Give Patrol an instruction' })).toHaveAttribute(
      'href',
      '/patrol/protection',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(introduction()).toBeNull();
    cleanup();
    renderSurface();
    expect(introduction()).toBeNull();
    expect(screen.getByTestId('finding-review')).toBeInTheDocument();
  });

  it('keeps the introduction without an instruction link for a viewer', () => {
    completedRound();
    vi.spyOn(access, 'sessionCanManagePatrolObjectives').mockReturnValue(false);
    renderSurface();
    expect(introduction()).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Give Patrol an instruction' })).toBeNull();
  });

  it.each(['keyboard', 'pointer'])(
    'opens the instructions tab once by %s and focuses it',
    async (via) => {
      completedRound();
      renderSurface();
      const link = screen.getByRole('link', { name: 'Give Patrol an instruction' });
      const tab = screen.getByRole('tab', { name: 'Your instructions' });
      const push = vi.spyOn(window.history, 'pushState');
      const scrollTo = vi.spyOn(window, 'scrollTo');
      const focus = vi.spyOn(tab, 'focus');
      if (via === 'keyboard') {
        link.focus();
        // jsdom does not synthesize the link's default click on Enter.
        if (fireEvent.keyDown(link, { key: 'Enter' })) link.click();
      } else {
        fireEvent.click(link, { detail: 1 });
      }
      await vi.waitFor(() => expect(window.location.pathname).toBe('/patrol/protection'));
      expect(tab).toHaveFocus();
      // The tab may be above a long list of findings. Let native focus reveal it.
      expect(focus).toHaveBeenCalledExactlyOnceWith();
      expect(tab).toHaveAttribute('aria-selected', 'true');
      expect(push).toHaveBeenCalledTimes(1);
      expect(scrollTo).not.toHaveBeenCalled();
      expect(introduction()).toBeNull();
      fireEvent.keyDown(tab, { key: 'Home' });
      await vi.waitFor(() => expect(introduction()).toBeInTheDocument());
      expect(screen.getByRole('tab', { name: 'Overview' })).toHaveFocus();
    },
  );

  it('ignores modified, non-primary and already handled instruction clicks', async () => {
    completedRound();
    renderSurface();
    const link = screen.getByRole('link', { name: 'Give Patrol an instruction' });
    link.focus();
    for (const click of [
      { ctrlKey: true },
      { metaKey: true },
      { shiftKey: true },
      { altKey: true },
      { button: 1 },
    ]) {
      let prevented: boolean | undefined;
      // Observe the event after the router, then stop jsdom from following the link.
      window.addEventListener(
        'click',
        (event) => {
          prevented = event.defaultPrevented;
          event.preventDefault();
        },
        { once: true },
      );
      fireEvent.click(link, click);
      expect(prevented).toBe(false);
    }
    link.addEventListener('click', (event) => event.preventDefault(), { once: true });
    link.click();
    await Promise.resolve();
    expect(link).toHaveFocus();
    expect(window.location.pathname).toBe('/patrol');
  });

  it('keeps the standalone introduction link navigable without a workspace callback', async () => {
    completedRound();
    render(() => (
      <Router>
        <Route path="*" component={PatrolIntroduction} />
      </Router>
    ));
    screen.getByRole('link', { name: 'Give Patrol an instruction' }).click();
    await vi.waitFor(() => expect(window.location.pathname).toBe('/patrol/protection'));
  });

  it('leaves unrelated focus alone when the route changes to Your instructions', async () => {
    completedRound();
    renderSurface();
    const overview = screen.getByRole('tab', { name: 'Overview' });
    overview.focus();
    window.history.replaceState(null, '', '/patrol/protection?keep-updated=security_updates');
    window.dispatchEvent(new PopStateEvent('popstate'));
    await screen.findByRole('tabpanel', { name: 'Your instructions' });
    expect(overview).toHaveFocus();
    expect(introduction()).toBeNull();
  });

  it.each([
    ['kiosk', () => setKioskMode(true)],
    ['read-only', () => vi.spyOn(policy, 'presentationPolicyIsReadOnly').mockReturnValue(true)],
    ['unreleased', () => vi.spyOn(releases, 'isFeatureAvailable').mockReturnValue(false)],
  ] as const)('keeps findings without the introduction when %s', (_, restrict) => {
    completedRound();
    restrict();
    renderSurface();
    expect(introduction()).toBeNull();
    expect(screen.getByTestId('finding-review')).toBeInTheDocument();
  });

  it('keeps the introduction on Overview as the keyboard moves between tabs', async () => {
    completedRound();
    renderSurface();
    const [overview, instructions, activity] = screen.getAllByRole('tab');
    const move = async (key: string, target: HTMLElement) => {
      fireEvent.keyDown(screen.getByRole('tab', { selected: true }), { key });
      await vi.waitFor(() => expect(target).toHaveFocus());
      expect(target).toHaveAttribute('aria-selected', 'true');
      expect(target).toHaveAttribute('tabindex', '0');
      expect(screen.getByRole('tabpanel')).toHaveAttribute('aria-labelledby', target.id);
    };
    overview.focus();
    await move('ArrowRight', instructions);
    expect(introduction()).toBeNull();
    expect(screen.getByText('Updates')).toAppearBefore(screen.getByText('Objectives'));
    await move('End', activity);
    expect(introduction()).toBeNull();
    await move('ArrowRight', overview);
    expect(introduction()).toBeInTheDocument();
    await move('ArrowLeft', activity);
    await move('Home', overview);
    expect(introduction()).toBeInTheDocument();
  });

  it('keeps updates first and preserves both controls and focus as the security handoff changes', async () => {
    const path = '/patrol/protection';
    window.history.replaceState(null, '', path);
    renderSurface();
    const updates = screen.getByText('Updates');
    const objectives = screen.getByText('Objectives');
    expect(updates).toAppearBefore(objectives);
    const changeQuery = async (query: string, focused: HTMLElement) => {
      focused.focus();
      window.history.replaceState(null, '', path + query);
      window.dispatchEvent(new PopStateEvent('popstate'));
      await vi.waitFor(() => expect(updates).toHaveAttribute('data-search', query));
      expect(screen.getByText('Updates')).toBe(updates);
      expect(screen.getByText('Objectives')).toBe(objectives);
      expect(updates).toAppearBefore(objectives);
      expect(focused).toHaveFocus();
    };
    await changeQuery('?keep-updated=security_updates', objectives);
    await changeQuery('', updates);
  });

  it('leaves out the general guidance above a concrete approval handoff', () => {
    const [count, setCount] = createSignal(1);
    patrolState.approvalCount = count;
    window.history.replaceState(null, '', '/patrol/activity');
    renderSurface();
    fireEvent.click(screen.getByRole('button', { name: /^Everything Patrol found/ }));
    expect(screen.queryByText(/Finding options on an open problem/)).not.toBeInTheDocument();
    expect(screen.getByTestId('patrol-workspace')).toBeInTheDocument();
    setCount(0);
    expect(screen.getByText(/Finding options on an open problem/)).toBeInTheDocument();
  });

  it("lists Patrol's own findings and offers the alert review apart from them", () => {
    patrolState.activeAlerts = 58;
    renderSurface();

    expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByTestId('finding-review')).toHaveTextContent('f1');
    expect(screen.getByTestId('finding-review')).toHaveAttribute('data-only', 'true');
    // One list. The one with filters and history is in Activity.
    expect(screen.queryByTestId('patrol-workspace')).not.toBeInTheDocument();
    expect(screen.getByText('Look into 58 active alerts')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Open scoped finding options' }),
    ).not.toBeInTheDocument();

    openAlertReview();
    expect(screen.getByRole('button', { name: 'Open scoped finding options' })).toBeInTheDocument();
    expect(screen.queryByText('Needs you')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Back to Patrol findings' }));
    expect(screen.getByText('Needs you')).toBeInTheDocument();
  });

  it('opens the alert review for a linked alert and drops the link when it closes', async () => {
    completedRound();
    window.history.replaceState(null, '', '/patrol?attention=chosen');
    renderSurface();

    expect(introduction()).toBeNull();
    expect(screen.getByRole('button', { name: 'Open scoped finding options' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Back to Patrol findings' }));
    await vi.waitFor(() => expect(window.location.search).toBe(''));
    expect(screen.getByText('Needs you')).toBeInTheDocument();
    expect(introduction()).toBeInTheDocument();
  });

  it('keeps setup and the alert review reachable when Patrol is off', () => {
    patrolState.setupOnly = true;
    patrolState.enabled = false;

    renderSurface();

    expect(screen.getByTestId('patrol-workspace').closest('.pointer-events-none')).toBeNull();
    expect(screen.getByTestId('patrol-workspace').closest('.opacity-50')).toBeNull();
    openAlertReview();
    expect(screen.getByRole('button', { name: 'Open scoped finding options' })).toBeInTheDocument();
    expect(patrolState.enabled).toBe(false);
  });

  it('keeps the selected decision resource in context and lets the operator broaden the list', async () => {
    renderSurface();
    openAlertReview();

    fireEvent.click(screen.getByRole('button', { name: 'Open scoped finding options' }));

    await vi.waitFor(() =>
      expect(screen.getByRole('tab', { name: 'Activity' })).toHaveAttribute(
        'aria-selected',
        'true',
      ),
    );
    expect(window.location.pathname).toBe('/patrol/activity');
    expect(screen.getByText(/Showing Patrol findings for Database VM/i)).toBeInTheDocument();
    expect(screen.getByTestId('patrol-workspace')).toHaveAttribute('data-resource-id', 'vm-101');
    expect(screen.getByTestId('patrol-workspace')).toHaveAttribute(
      'data-resource-name',
      'Database VM',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Show all finding options' }));

    expect(screen.getByTestId('patrol-workspace')).toHaveAttribute('data-resource-id', '');
    expect(screen.getByTestId('patrol-workspace')).toHaveAttribute('data-resource-name', '');
    expect(screen.queryByText(/Showing Patrol findings for Database VM/i)).not.toBeInTheDocument();
  });

  it('opens the workspace view named by the route and routes each tab change', async () => {
    window.history.replaceState(null, '', '/patrol/activity');
    renderSurface();

    expect(screen.getByRole('tab', { name: 'Activity' })).toHaveAttribute('aria-selected', 'true');

    fireEvent.click(screen.getByRole('tab', { name: 'Your instructions' }));
    await vi.waitFor(() => expect(window.location.pathname).toBe('/patrol/protection'));
    expect(screen.getByRole('tab', { name: 'Your instructions' })).toHaveAttribute(
      'aria-selected',
      'true',
    );

    fireEvent.click(screen.getByRole('tab', { name: 'Overview' }));
    await vi.waitFor(() => expect(window.location.pathname).toBe('/patrol'));
  });

  it('offers the shortcut only when activity grows long, without moving focus on load', () => {
    let measure!: () => void;
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback: () => void) {
          measure = callback;
        }
        observe() {}
        disconnect() {}
      },
    );
    patrolState.aiOn = false;
    window.history.replaceState(null, '', '/patrol/activity');
    renderSurface();
    const activity = screen.getByRole('tab', { name: 'Activity' });
    activity.focus();
    const jump = () => screen.queryByRole('button', { name: /jump to approvals/i });
    expect(jump()).toBeNull();
    const records = screen.getByText('Patrol log').parentElement!;
    const height = vi.spyOn(records, 'clientHeight', 'get').mockReturnValue(window.innerHeight);
    measure();
    expect(jump()).toBeVisible();
    expect(activity).toHaveFocus();
    height.mockReturnValue(0);
    measure();
    expect(jump()).toBeNull();
    expect(activity).toHaveFocus();
  });

  it('jumps past the Activity log to the existing controls without navigating', async () => {
    window.history.replaceState(null, '', '/patrol/activity');
    renderSurface();
    const actions = screen.getByRole('link', { name: 'Actions and approvals' });
    const findings = screen.getByRole('button', { name: 'Everything Patrol found' });
    const rules = document.getElementById('patrol-suppression-rules');
    const log = screen.getByText('Patrol log');
    expect(actions).toHaveAttribute('href', '/actions');
    const jump = screen.getByRole('button', {
      name: /jump to approvals, findings, history and rules/i,
    });
    expect(jump).toAppearBefore(log);
    expect(actions).toAppearBefore(findings);
    expect(rules?.querySelector('summary')).toHaveTextContent('What Patrol ignores for good');
    expect(rules).not.toHaveAttribute('open');
    expect(log).toAppearBefore(screen.getByText('This week'));
    expect(screen.getByText('This week')).toAppearBefore(screen.getByText('Recent work'));
    expect(screen.getByText('Recent work')).toAppearBefore(actions);
    fireEvent.click(jump);
    await vi.waitFor(() => expect(actions).toHaveFocus());
    expect(window.location.pathname + window.location.hash).toBe('/patrol/activity');
    expect(findings).toHaveAttribute('aria-expanded', 'false');
    expect(
      document.getElementById('patrol-operational-records')?.closest('details'),
    ).not.toHaveAttribute('open');
  });

  it('focuses the opened records without taking their controls out of the tab order', async () => {
    window.history.replaceState(null, '', '/patrol/activity');
    renderSurface();
    const findings = screen.getByRole('button', { name: 'Everything Patrol found' });
    const panel = document.getElementById('patrol-operational-records');
    expect(findings).toHaveAttribute('aria-controls', panel?.id);
    fireEvent.click(findings);
    await vi.waitFor(() => expect(panel).toHaveFocus());
    expect(findings).toHaveAttribute('aria-expanded', 'true');
    const disclosure = panel?.closest('details');
    expect(disclosure).toHaveAttribute('open');
    expect(disclosure).not.toHaveAttribute('tabindex', '-1');
    expect(disclosure?.querySelector('summary')).not.toBeVisible();
    expect(screen.getByRole('region', { name: 'Everything Patrol found' })).toBe(panel);
    fireEvent.click(findings);
    expect(findings).toHaveAttribute('aria-expanded', 'false');
    expect(disclosure).not.toHaveAttribute('open');
  });

  it('lands the finding handoff on the findings panel without a scroll to the top', async () => {
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => {});
    const scrollIntoView = vi.fn();
    HTMLElement.prototype.scrollIntoView = scrollIntoView;
    renderSurface();
    openAlertReview();

    fireEvent.click(screen.getByRole('button', { name: 'Open scoped finding options' }));

    await vi.waitFor(() => expect(scrollIntoView).toHaveBeenCalled());
    expect(scrollTo).not.toHaveBeenCalled();
    scrollTo.mockRestore();
  });

  const deferHandoff = async (target: 'findings' | 'review' = 'findings') => {
    patrolState.deferInitialLoads = true;
    const scrollIntoView = vi.fn();
    HTMLElement.prototype.scrollIntoView = scrollIntoView;
    const frames = new Map<number, FrameRequestCallback>();
    let nextFrame = 0;
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
      frames.set(++nextFrame, callback);
      return nextFrame;
    });
    vi.spyOn(window, 'cancelAnimationFrame').mockImplementation((id) => {
      frames.delete(id);
    });
    const flushFrames = () => {
      const callbacks = [...frames.values()];
      frames.clear();
      callbacks.forEach((callback) => callback(0));
    };
    if (target === 'review') window.history.replaceState(null, '', '/patrol/activity');
    renderSurface();
    if (target === 'review') {
      fireEvent.click(screen.getByRole('button', { name: /jump to approvals/i }));
      await vi.waitFor(() =>
        expect(screen.getByRole('link', { name: 'Actions and approvals' })).toHaveFocus(),
      );
    } else {
      openAlertReview();
      fireEvent.click(screen.getByRole('button', { name: 'Open scoped finding options' }));
      await vi.waitFor(() => expect(scrollIntoView).toHaveBeenCalledTimes(1));
      expect(document.activeElement?.id).toBe('patrol-operational-records');
    }
    scrollIntoView.mockClear();
    return { scrollIntoView, flushFrames };
  };

  it('keeps the shortcut aligned through late reads until the user moves on', async () => {
    const { scrollIntoView, flushFrames } = await deferHandoff('review');
    patrolState.finishDigest?.();
    flushFrames();
    expect(scrollIntoView.mock.instances).toEqual([
      screen.getByRole('link', { name: 'Actions and approvals' }),
    ]);
    const findings = screen.getByRole('button', { name: 'Everything Patrol found' });
    fireEvent.keyDown(document, { key: 'Tab' });
    findings.focus();
    patrolState.finishRecentWork?.();
    flushFrames();
    expect(scrollIntoView).toHaveBeenCalledTimes(1);
    expect(findings).toHaveFocus();
  });

  it.each(['digest', 'recent work'])(
    'keeps the target aligned as each initial read settles, with %s first',
    async (first) => {
      const { scrollIntoView, flushFrames } = await deferHandoff();
      const finishes =
        first === 'digest'
          ? [patrolState.finishDigest, patrolState.finishRecentWork]
          : [patrolState.finishRecentWork, patrolState.finishDigest];
      finishes[0]?.();
      flushFrames();
      expect(scrollIntoView).toHaveBeenCalledTimes(1);
      finishes[1]?.();
      flushFrames();
      expect(scrollIntoView).toHaveBeenCalledTimes(2);
      expect(scrollIntoView.mock.instances[0]).toBe(
        document.getElementById('patrol-operational-records'),
      );
      // Later refresh notifications cannot restart a completed handoff.
      finishes.forEach((finish) => finish?.());
      flushFrames();
      expect(scrollIntoView).toHaveBeenCalledTimes(2);
    },
  );

  it.each(['pointerdown', 'touchstart', 'wheel', 'keydown'])(
    'does not reclaim scroll after %s',
    async (event) => {
      const { scrollIntoView, flushFrames } = await deferHandoff();
      document.dispatchEvent(new Event(event));
      patrolState.finishDigest?.();
      patrolState.finishRecentWork?.();
      flushFrames();
      expect(scrollIntoView).not.toHaveBeenCalled();
    },
  );

  it('cancels a ready alignment when the operator navigates away before its frame', async () => {
    const { scrollIntoView, flushFrames } = await deferHandoff();
    patrolState.finishDigest?.();
    patrolState.finishRecentWork?.();
    fireEvent.click(screen.getByRole('tab', { name: 'Your instructions' }));
    await vi.waitFor(() => expect(window.location.pathname).toBe('/patrol/protection'));
    flushFrames();
    expect(scrollIntoView).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('tab', { name: 'Activity' }));
    await vi.waitFor(() => expect(window.location.pathname).toBe('/patrol/activity'));
    patrolState.finishDigest?.();
    patrolState.finishRecentWork?.();
    flushFrames();
    expect(scrollIntoView).not.toHaveBeenCalled();
  });

  it('cancels pending alignment on unmount', async () => {
    const { scrollIntoView, flushFrames } = await deferHandoff();
    patrolState.finishDigest?.();
    patrolState.finishRecentWork?.();
    cleanup();
    flushFrames();
    expect(scrollIntoView).not.toHaveBeenCalled();
  });

  it('restores the live Inbox selection on return and never a closed one', async () => {
    window.history.replaceState(null, '', '/patrol?attention=chosen');
    renderSurface();

    fireEvent.click(screen.getByRole('tab', { name: 'Activity' }));
    await vi.waitFor(() => expect(window.location.pathname).toBe('/patrol/activity'));
    expect(window.location.search).toBe('');

    fireEvent.click(screen.getByRole('tab', { name: 'Overview' }));
    await vi.waitFor(() => expect(window.location.pathname).toBe('/patrol'));
    expect(window.location.search).toBe('?attention=chosen');

    // The workbench closes a selection by writing history directly, which the
    // router does not see. The next round trip must follow the real address.
    window.history.replaceState(null, '', '/patrol');
    fireEvent.click(screen.getByRole('tab', { name: 'Activity' }));
    await vi.waitFor(() => expect(window.location.pathname).toBe('/patrol/activity'));
    fireEvent.click(screen.getByRole('tab', { name: 'Overview' }));
    await vi.waitFor(() => expect(window.location.pathname).toBe('/patrol'));
    expect(window.location.search).toBe('');
  });

  it('works without AI and moves focus to setup only when asked to connect', async () => {
    patrolState.aiOn = false;
    renderSurface();

    expect(screen.getByText('Needs you')).toBeInTheDocument();
    expect(screen.getByText('What Patrol checks')).toBeInTheDocument();
    expect(screen.queryByText('Patrol header')).not.toBeInTheDocument();
    expect(screen.queryByTestId('patrol-workspace')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Review alerts with Patrol' })).toBeNull();

    const connect = screen.getByRole('button', { name: 'Connect AI' });
    connect.focus();
    fireEvent.click(connect);
    await vi.waitFor(() =>
      expect(screen.getByRole('region', { name: 'Patrol setup' })).toHaveFocus(),
    );
    // Straight to choosing a model, whatever Patrol has found by then.
    expect(screen.getByTestId('patrol-workspace')).toBeInTheDocument();
    expect(screen.queryByText('Patrol header')).not.toBeInTheDocument();
    expect(screen.queryByTestId('patrol-ai-offer')).not.toBeInTheDocument();
  });

  it('does not move focus when setup is already requested by the address', async () => {
    patrolState.aiOn = false;
    window.history.replaceState(null, '', '/patrol#connect-ai');
    renderSurface();
    const overview = screen.getByRole('tab', { name: 'Overview' });
    overview.focus();
    await Promise.resolve();
    expect(screen.getByRole('region', { name: 'Patrol setup' })).toBeVisible();
    expect(overview).toHaveFocus();
  });

  it('opens on connecting AI in a build that shows Patrol only with AI on', () => {
    patrolState.aiOn = false;
    patrolState.offeredWithoutAI = false;
    renderSurface();
    expect(screen.getByTestId('patrol-workspace')).toBeInTheDocument();
    expect(screen.queryByTestId('patrol-ai-offer')).not.toBeInTheDocument();
  });

  it('does not offer AI to someone who cannot set it up', () => {
    patrolState.aiOn = false;
    patrolState.canManage = false;
    renderSurface();
    expect(screen.queryByTestId('patrol-ai-offer')).not.toBeInTheDocument();
  });

  it('passes monitor effective mode to PatrolWeeklyDigestCard when autonomy is locked', () => {
    patrolState.autonomyLevel = 'approval';
    patrolState.autoFixLocked = true;
    window.history.replaceState(null, '', '/patrol/activity');

    renderSurface();

    expect(patrolState.lastDigestEffectiveMode).toBe('monitor');
  });
});
