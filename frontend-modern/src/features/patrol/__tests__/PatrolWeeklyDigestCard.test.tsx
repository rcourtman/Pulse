import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolDigest } from '@/api/patrol';

const apiMocks = vi.hoisted(() => ({ getDigest: vi.fn() }));

vi.mock('@/api/patrol', async (importOriginal) => {
  const original = await importOriginal<typeof import('@/api/patrol')>();
  return {
    ...original,
    getPatrolDigest: (...args: unknown[]) => apiMocks.getDigest(...args),
  };
});

vi.mock('@/components/shared/Button', () => ({
  Button: (props: { children?: unknown; onClick?: () => void; 'aria-label'?: string }) => (
    <button type="button" aria-label={props['aria-label']} onClick={props.onClick}>
      {props.children as never}
    </button>
  ),
  ButtonLink: (props: { href: string; children?: unknown }) => (
    <a href={props.href}>{props.children as never}</a>
  ),
}));

import {
  PatrolWeeklyDigestCard,
  buildDigestTiles,
  describeDigestInvestigationOutcomes,
  describeDigestOpenFindings,
} from '../PatrolWeeklyDigestCard';

const digest = (overrides: Partial<PatrolDigest> = {}): PatrolDigest => ({
  generated_at: '2026-09-01T12:00:00Z',
  window: {
    start: '2026-08-25T12:00:00Z',
    end: '2026-09-01T12:00:00Z',
    days: 7,
    history_complete: true,
  },
  mode: 'approval',
  runs: {
    total: 38,
    scheduled: 34,
    event_triggered: 3,
    manual: 1,
    failed: 0,
    checks: 1520,
    resources_covered: 40,
    last_run_at: '2026-09-01T11:00:00Z',
  },
  findings: {
    new: 12,
    open_by_severity: { critical: 1, warning: 3, watch: 0, info: 0 },
    resolved: 9,
    auto_resolved: 7,
    dismissed: 2,
    suppressed: 0,
  },
  investigations: { total: 4, by_outcome: { fix_verified: 2, needs_attention: 1, resolved: 1 } },
  actions: {
    proposed: 3,
    approved: 2,
    rejected: 0,
    executed: 2,
    verified: 1,
    failed: 0,
    pending: 1,
  },
  alerts: { reviewed: 5 },
  spend: {
    estimated_usd: 1.2345,
    pricing_known: true,
    input_tokens: 4_000_000,
    output_tokens: 200_000,
    calls: 40,
  },
  ...overrides,
});

const inactive = (): PatrolDigest =>
  digest({
    runs: {
      total: 0,
      scheduled: 0,
      event_triggered: 0,
      manual: 0,
      failed: 0,
      checks: 0,
      resources_covered: 0,
    },
    findings: {
      new: 0,
      open_by_severity: { critical: 0, warning: 0, watch: 0, info: 0 },
      resolved: 0,
      auto_resolved: 0,
      dismissed: 0,
      suppressed: 0,
    },
    investigations: { total: 0, by_outcome: {} },
    actions: {
      proposed: 0,
      approved: 0,
      rejected: 0,
      executed: 0,
      verified: 0,
      failed: 0,
      pending: 0,
    },
    alerts: { reviewed: 0 },
    spend: { calls: 0, estimated_usd: 0, pricing_known: true, input_tokens: 0, output_tokens: 0 },
  });

describe('PatrolWeeklyDigestCard', () => {
  beforeEach(() => apiMocks.getDigest.mockReset());
  afterEach(cleanup);

  it.each(['success', 'error'])(
    'reports initial layout readiness once after %s, never on refresh',
    async (outcome) => {
      let finish!: (value: PatrolDigest) => void;
      let fail!: (error: Error) => void;
      apiMocks.getDigest.mockReturnValueOnce(
        new Promise<PatrolDigest>((resolve, reject) => {
          finish = resolve;
          fail = reject;
        }),
      );
      const onInitialLoad = vi.fn();
      render(() => <PatrolWeeklyDigestCard onInitialLoad={onInitialLoad} />);
      expect(screen.getByText('Adding up this week…')).toBeInTheDocument();
      expect(onInitialLoad).not.toHaveBeenCalled();
      if (outcome === 'success') finish(digest());
      else fail(new Error('Summary unavailable'));
      await waitFor(() => expect(onInitialLoad).toHaveBeenCalledTimes(1));
      expect(screen.queryByText('Adding up this week…')).not.toBeInTheDocument();
      apiMocks.getDigest.mockResolvedValue(digest());
      document.dispatchEvent(new Event('visibilitychange'));
      await screen.findByText('Patrol runs');
      expect(onInitialLoad).toHaveBeenCalledTimes(1);
    },
  );

  it('reports readiness once for the latest read even when the first read finishes late', async () => {
    let reject!: (error: Error) => void;
    apiMocks.getDigest
      .mockReturnValueOnce(new Promise<PatrolDigest>((_, fail) => (reject = fail)))
      .mockResolvedValueOnce(digest());
    const ready = vi.fn();
    render(() => <PatrolWeeklyDigestCard onInitialLoad={ready} />);
    document.dispatchEvent(new Event('visibilitychange'));
    await screen.findByText('38');
    expect(ready).toHaveBeenCalledTimes(1);
    reject(new Error('late failure'));
    await Promise.resolve();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(ready).toHaveBeenCalledTimes(1);
  });

  it('does not report readiness to an unmounted Activity view', async () => {
    let finish!: (value: PatrolDigest) => void;
    apiMocks.getDigest.mockReturnValueOnce(
      new Promise<PatrolDigest>((resolve) => {
        finish = resolve;
      }),
    );
    const onInitialLoad = vi.fn();
    render(() => <PatrolWeeklyDigestCard onInitialLoad={onInitialLoad} />);
    cleanup();
    finish(digest());
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(onInitialLoad).not.toHaveBeenCalled();
  });

  it('adds up the week in customer terms and links pending fixes to Actions', async () => {
    apiMocks.getDigest.mockResolvedValue(digest());

    render(() => <PatrolWeeklyDigestCard />);

    expect(await screen.findByText('Patrol runs')).toBeInTheDocument();
    expect(apiMocks.getDigest).toHaveBeenCalledWith(7);
    expect(screen.getAllByRole('term').map((term) => term.textContent)).toEqual([
      'New issues',
      'Issues resolved',
      'Fixes run',
      'Investigated',
      'Patrol runs',
      'Estimated spend',
    ]);
    expect(screen.getByText('38')).toBeInTheDocument();
    expect(screen.getByText('1520 checks. Up to 40 resources per run.')).toBeInTheDocument();
    expect(screen.getByText('5 alerts looked into.')).toBeInTheDocument();
    expect(screen.getByText('New issues')).toBeInTheDocument();
    expect(screen.getByText('4 still open (1 critical, 3 warning).')).toBeInTheDocument();
    expect(screen.getByText('7 cleared by Patrol on its own.')).toBeInTheDocument();
    expect(screen.getByText('2 dismissed by you.')).toBeInTheDocument();
    expect(screen.getByText('1 needs you,')).toBeInTheDocument();
    expect(screen.getByText('2 fixed and verified,')).toBeInTheDocument();
    expect(screen.getByText('1 resolved.')).toBeInTheDocument();
    expect(screen.getByText('1 of 2 verified afterwards.')).toBeInTheDocument();
    const pendingLink = screen.getByText('1 fix waiting for your approval');
    expect(pendingLink.closest('a')).toHaveAttribute('href', '/actions');
    expect(screen.getByText('$1.23')).toBeInTheDocument();
    expect(screen.getByText('40 model calls.')).toBeInTheDocument();
    // The page header already states the mode sentence; the card must not repeat it.
    expect(screen.queryByText(/every change waits for your approval/)).not.toBeInTheDocument();
    expect(screen.getByText(/Last 7 days/)).toBeInTheDocument();
    // Forensic vocabulary stays out of the customer summary.
    expect(screen.queryByText(/evidence class/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/verdict/i)).not.toBeInTheDocument();
  });

  it('says plainly when Patrol has not run and when history is cut short', async () => {
    apiMocks.getDigest.mockResolvedValueOnce(digest({ runs: inactive().runs }));
    render(() => <PatrolWeeklyDigestCard />);
    expect(await screen.findByText('Patrol has not run in the last 7 days')).toBeInTheDocument();
    expect(screen.queryByText('Patrol runs')).not.toBeInTheDocument();
    // Approvals, usage and investigations are read independently of run history.
    expect(screen.getByRole('link', { name: '1 fix waiting for your approval' })).toHaveAttribute(
      'href',
      '/actions',
    );
    expect(screen.getByText('1 needs you,')).toBeVisible();
    expect(screen.getByText('$1.23')).toBeVisible();
    cleanup();

    apiMocks.getDigest.mockResolvedValueOnce(
      digest({
        window: {
          start: '2026-08-25T12:00:00Z',
          end: '2026-09-01T12:00:00Z',
          days: 7,
          history_complete: false,
          history_since: '2026-08-29T08:00:00Z',
        },
      }),
    );
    render(() => <PatrolWeeklyDigestCard />);
    expect(
      await screen.findByText(/Last 7 days\. Runs since .*older runs are no longer kept/),
    ).toBeVisible();
  });

  it('reports a failed load with role="alert" and Retry without pretending the week was empty', async () => {
    apiMocks.getDigest.mockRejectedValueOnce(new Error('digest offline'));
    apiMocks.getDigest.mockResolvedValueOnce(digest());
    render(() => <PatrolWeeklyDigestCard />);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent("This week's summary is unavailable");
    expect(alert).toHaveTextContent('digest offline');
    expect(screen.queryByText(/Patrol has not run/)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText('Patrol runs')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('keeps tile copy honest for watch-only installs and unknown pricing', () => {
    const tiles = buildDigestTiles(
      digest({
        mode: 'monitor',
        investigations: { total: 0, by_outcome: {} },
        actions: {
          proposed: 0,
          approved: 0,
          rejected: 0,
          executed: 0,
          verified: 0,
          failed: 0,
          pending: 0,
        },
        spend: {
          estimated_usd: 0.5,
          pricing_known: false,
          input_tokens: 1,
          output_tokens: 1,
          calls: 3,
        },
      }),
    );
    const byId = Object.fromEntries(tiles.map((tile) => [tile.id, tile]));
    expect(byId.investigated.details).toEqual([
      'Patrol is watch only, so it reports issues without investigating them.',
    ]);
    expect(byId.actions.details).toEqual(['Patrol is watch only, so no fixes were proposed.']);
    expect(byId.spend.value).toBe('$0.50 (partial)');
    expect(byId.spend.details).toEqual([
      '3 model calls.',
      'Some calls used a model with no known price.',
    ]);
    expect(describeDigestOpenFindings(digest({ findings: { ...digest().findings, new: 0 } }))).toBe(
      '4 still open (1 critical, 3 warning).',
    );
    expect(
      describeDigestOpenFindings(
        digest({
          findings: {
            ...digest().findings,
            open_by_severity: { critical: 0, warning: 0, watch: 0, info: 0 },
          },
        }),
      ),
    ).toBe('None still open.');
    expect(
      describeDigestInvestigationOutcomes({ resolved: 3, fix_failed: 1, cannot_fix: 2 }),
    ).toEqual(['1 fix failed', '2 could not fix']);
  });

  it('does not present failed or unconfirmed work as successful', () => {
    const base = digest();
    const tiles = buildDigestTiles(
      digest({
        runs: { ...base.runs, failed: 3 },
        findings: {
          ...base.findings,
          new: 0,
          open_by_severity: { critical: 0, warning: 0, watch: 0, info: 0 },
        },
        actions: { ...base.actions, pending: 0, verified: 0, failed: 2 },
        investigations: { total: 3, by_outcome: { needs_attention: 1, fix_failed: 1, failed: 1 } },
      }),
    );
    expect(tiles.map((tile) => tile.tone)).not.toContain('positive');
    const byId = Object.fromEntries(tiles.map((tile) => [tile.id, tile]));
    expect(byId.new.details).toEqual(['No new issues recorded.']);
    expect(byId.actions).toMatchObject({ value: '2', tone: 'attention' });
    expect(byId.actions.details).toContain('2 actions failed.');
    expect(byId.investigated.details).toContain('1 ended with an error.');
    const unconfirmed = buildDigestTiles(digest({ actions: { ...base.actions, pending: 0 } }));
    expect(unconfirmed.find((tile) => tile.id === 'actions')?.tone).not.toBe('positive');
  });

  it.each([undefined, 'not a date'])(
    'keeps incomplete history explicit with a missing start (%s)',
    async (since) => {
      apiMocks.getDigest.mockResolvedValue(
        digest({
          window: { ...digest().window, history_complete: false, history_since: since },
          findings: { ...digest().findings, new: 0 },
          actions: { ...digest().actions, pending: 2 },
        }),
      );
      render(() => <PatrolWeeklyDigestCard />);
      expect(await screen.findByText(/partial run history/i)).toBeVisible();
      expect(screen.getByText('4 still open (1 critical, 3 warning).')).toBeVisible();
      expect(
        screen.getByRole('link', { name: '2 fixes waiting for your approval' }),
      ).toHaveAttribute('href', '/actions');
    },
  );

  it.each([
    [0, false, 'Unknown'],
    [0.002, true, '<$0.01'],
    [0, true, '$0.00'],
  ] as const)('distinguishes recorded cost %s with pricing known %s', (amount, known, expected) => {
    const spend = { ...digest().spend, estimated_usd: amount, pricing_known: known };
    expect(buildDigestTiles(digest({ spend })).find((tile) => tile.id === 'spend')?.value).toBe(
      expected,
    );
  });

  it('shows only the empty message when no activity is recorded', async () => {
    apiMocks.getDigest.mockResolvedValueOnce(inactive());
    render(() => <PatrolWeeklyDigestCard />);
    expect(await screen.findByText('Patrol has not run in the last 7 days')).toBeVisible();
    expect(screen.queryByRole('term')).toBeNull();
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('keeps recorded approvals separate from current mode and execution', async () => {
    const current = inactive();
    current.actions.proposed = 2;
    current.actions.approved = 1;
    apiMocks.getDigest.mockResolvedValueOnce(current);
    render(() => <PatrolWeeklyDigestCard effectiveAutonomyMode="monitor" />);
    expect(await screen.findByText('Fixes run')).toBeVisible();
    expect(screen.getByText('0')).toBeVisible();
    expect(screen.getByText('2 proposed.')).toBeVisible();
    expect(screen.getByText('1 approved.')).toBeVisible();
    expect(screen.queryByText(/no fixes were proposed/)).toBeNull();
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('keeps keyboard focus on the approval link during automatic refresh', async () => {
    apiMocks.getDigest
      .mockResolvedValueOnce(digest())
      .mockResolvedValueOnce(digest({ actions: { ...digest().actions, pending: 2 } }));
    render(() => <PatrolWeeklyDigestCard />);
    (await screen.findByRole('link')).focus();
    document.dispatchEvent(new Event('visibilitychange'));
    expect(
      await screen.findByRole('link', { name: '2 fixes waiting for your approval' }),
    ).toHaveFocus();
    const pendingOnly = inactive();
    pendingOnly.actions.pending = 1;
    apiMocks.getDigest.mockResolvedValueOnce(pendingOnly);
    document.dispatchEvent(new Event('visibilitychange'));
    expect(
      await screen.findByRole('link', { name: '1 fix waiting for your approval' }),
    ).toHaveFocus();
    expect(screen.getAllByRole('term')).toHaveLength(1);
    apiMocks.getDigest.mockResolvedValueOnce(digest());
    document.dispatchEvent(new Event('visibilitychange'));
    await screen.findByText('Patrol runs');
    expect(screen.getByRole('link')).toHaveFocus();
  });

  it('treats an empty response as a read failure and keeps the previous digest', async () => {
    apiMocks.getDigest.mockResolvedValueOnce(digest()).mockResolvedValueOnce(null);
    render(() => <PatrolWeeklyDigestCard />);
    await screen.findByText('38');
    document.dispatchEvent(new Event('visibilitychange'));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Showing the last available summary.',
    );
    expect(screen.getByText('38')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible();
  });

  it('identifies retained numbers after a failed refresh and recovers on Retry', async () => {
    apiMocks.getDigest
      .mockResolvedValueOnce(digest())
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce(digest({ actions: { ...digest().actions, pending: 0 } }));
    render(() => <PatrolWeeklyDigestCard />);
    await screen.findByRole('link');
    fireEvent.click(screen.getByRole('button', { name: /Refresh/ }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Showing the last available summary.',
    );
    expect(screen.getByText('offline')).toBeVisible();
    expect(screen.getByText('$1.23')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(screen.getByText('38')).toBeVisible();
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('withdraws retained data on denial even when an older request succeeds later', async () => {
    let finish!: (value: PatrolDigest) => void;
    apiMocks.getDigest
      .mockResolvedValueOnce(digest())
      .mockReturnValueOnce(new Promise<PatrolDigest>((resolve) => (finish = resolve)))
      .mockRejectedValueOnce(Object.assign(new Error('No access'), { status: 403 }));
    render(() => <PatrolWeeklyDigestCard />);
    await screen.findByRole('link');
    document.dispatchEvent(new Event('visibilitychange'));
    fireEvent.click(screen.getByRole('button', { name: /Refresh/ }));
    await screen.findByRole('alert');
    expect(screen.queryByRole('link')).toBeNull();
    finish(digest());
    await Promise.resolve();
    expect(screen.getByRole('alert')).toHaveTextContent('No access');
    expect(screen.queryByText('$1.23')).toBeNull();
  });

  it('counts a finding closed by a verified fix as resolved', () => {
    // A week whose only issue Patrol fixed read "Issues resolved 0" beside
    // "1 fixed and verified".
    const base = digest();
    const resolved = buildDigestTiles(
      digest({
        findings: {
          ...base.findings,
          resolved: 1,
          auto_resolved: 0,
          dismissed: 0,
          suppressed: 0,
          fixed: 1,
        },
      }),
    ).find((tile) => tile.id === 'resolved');
    expect(resolved?.value).toBe('1');
    expect(resolved?.details).toEqual(['1 closed by a fix Pulse ran and verified.']);
    expect(resolved?.tone).toBe('positive');
  });

  it('reads a server without the fixed count as none', () => {
    const base = digest();
    expect(base.findings.fixed).toBeUndefined();
    const resolved = buildDigestTiles(
      digest({
        findings: {
          ...base.findings,
          resolved: 0,
          auto_resolved: 0,
          dismissed: 0,
          suppressed: 0,
        },
      }),
    ).find((tile) => tile.id === 'resolved');
    expect(resolved?.details).toEqual(['No issues were resolved this period.']);
  });

  it('names unclassified and interrupted runs in the email order', () => {
    // A run with no readable conclusion still needs a read, so it ranks just
    // after timeouts; an interrupted run Patrol retries ranks last.
    expect(
      describeDigestInvestigationOutcomes({ interrupted: 2, unclassified: 3, resolved: 1 }),
    ).toEqual(['3 finished without a clear conclusion', '1 resolved']);
    expect(
      describeDigestInvestigationOutcomes({ interrupted: 2, timed_out: 1, unclassified: 3 }),
    ).toEqual(['1 timed out', '3 finished without a clear conclusion']);
    expect(describeDigestInvestigationOutcomes({ interrupted: 2 })).toEqual([
      '2 interrupted by a restart',
    ]);
  });

  it('shows an unclassified week on the Investigated tile', async () => {
    apiMocks.getDigest.mockResolvedValue(
      digest({ investigations: { total: 5, by_outcome: { unclassified: 4, interrupted: 1 } } }),
    );
    render(() => <PatrolWeeklyDigestCard />);

    expect(await screen.findByText('4 finished without a clear conclusion,')).toBeInTheDocument();
    expect(screen.getByText('1 interrupted by a restart.')).toBeInTheDocument();
  });

  it('names runs that ended with an error between timeouts and unclear runs', () => {
    expect(
      describeDigestInvestigationOutcomes({ unclassified: 3, failed: 2, interrupted: 1 }),
    ).toEqual(['2 ended with an error', '3 finished without a clear conclusion']);
    expect(describeDigestInvestigationOutcomes({ failed: 1, timed_out: 2 })).toEqual([
      '2 timed out',
      '1 ended with an error',
    ]);
  });

  it('never says nothing was investigated under a non-zero count', () => {
    const investigated = (
      investigations: PatrolDigest['investigations'],
      mode: PatrolDigest['mode'] = 'approval',
    ) =>
      buildDigestTiles(digest({ mode, investigations })).find((tile) => tile.id === 'investigated');
    // A run whose outcome has no wording on the card still happened.
    expect(investigated({ total: 3, by_outcome: { unknown: 3 } })).toMatchObject({
      value: '3',
      details: [],
    });
    expect(investigated({ total: 2, by_outcome: { unknown: 2 } }, 'monitor')?.details).toEqual([]);
    expect(investigated({ total: 0, by_outcome: {} })?.details).toEqual([
      'No investigations recorded.',
    ]);
  });

  it('respects the effective locked Watch only mode even when the backend digest reports approval', async () => {
    apiMocks.getDigest.mockResolvedValueOnce(
      digest({
        mode: 'approval',
        investigations: { total: 0, by_outcome: {} },
        actions: {
          proposed: 0,
          approved: 0,
          rejected: 0,
          executed: 0,
          verified: 0,
          failed: 0,
          pending: 0,
        },
      }),
    );

    render(() => <PatrolWeeklyDigestCard effectiveAutonomyMode="monitor" />);

    expect(
      await screen.findByText(
        'Patrol is watch only, so it reports issues without investigating them.',
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText('Patrol is watch only, so no fixes were proposed.'),
    ).toBeInTheDocument();
    expect(screen.queryByText('No fixes were needed.')).not.toBeInTheDocument();
  });

  it('ticks Last run relative age live without refetching', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
    vi.setSystemTime(new Date('2026-09-01T11:01:40Z'));
    try {
      apiMocks.getDigest.mockResolvedValueOnce(
        digest({
          runs: {
            ...digest().runs,
            last_run_at: '2026-09-01T11:00:00Z',
          },
        }),
      );

      render(() => <PatrolWeeklyDigestCard />);
      expect(await screen.findByText('Last run 1 min ago.')).toBeInTheDocument();

      vi.advanceTimersByTime(30_000);
      expect(await screen.findByText('Last run 2 mins ago.')).toBeInTheDocument();
      expect(apiMocks.getDigest).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });
});
