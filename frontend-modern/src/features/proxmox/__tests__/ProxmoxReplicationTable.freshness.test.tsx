import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ReplicationJob } from '@/types/api';
import type { Resource } from '@/types/resource';
import { ProxmoxReplicationTable, getReplicationJobStaleNotice } from '../ProxmoxReplicationTable';

type ReplicationJobWithPoll = ReplicationJob & { lastPolled?: number | string };

const makeNode = (overrides: Partial<Resource> = {}): Resource =>
  ({
    id: 'pve:pve-a',
    name: 'pve-a',
    displayName: 'pve-a',
    type: 'agent',
    platformType: 'proxmox-pve',
    platformId: 'site-a',
    sourceType: 'api',
    sources: ['proxmox'],
    status: 'online',
    lastSeen: Date.parse('2026-11-27T11:59:30Z'),
    proxmox: {
      instance: 'site-a',
      nodeName: 'pve-a',
      connectionHealth: 'healthy',
    },
    sourceStatus: {
      proxmox: {
        status: 'online',
        lastSeen: '2026-11-27T11:59:30Z',
      },
    },
    health: {
      verdict: 'ok',
      reasons: [],
    },
    ...overrides,
  }) as Resource;

const makeJob = (overrides: Partial<ReplicationJobWithPoll> = {}): ReplicationJobWithPoll => ({
  id: 'site-a-100-0',
  instance: 'site-a',
  jobId: '100-0',
  guestId: 100,
  guestName: 'billing-db',
  sourceNode: 'pve-a',
  targetNode: 'pve-b',
  schedule: '*/15',
  enabled: true,
  lastSyncStatus: 'ok',
  lastSyncUnix: Date.parse('2026-11-27T11:40:00Z') / 1000,
  nextSyncUnix: Date.parse('2026-11-27T11:55:00Z') / 1000,
  lastSyncDurationSeconds: 42,
  failCount: 0,
  lastPolled: '2026-11-27T11:42:00Z',
  ...overrides,
});

const mount = (
  jobs: () => ReplicationJob[] | undefined,
  nodes: () => Resource[] | undefined,
  error: () => unknown = () => undefined,
  onRetry: () => void = () => undefined,
) =>
  render(() => (
    <Router>
      <Route
        path="/*"
        component={() => (
          <ProxmoxReplicationTable
            jobs={jobs()}
            nodes={nodes()}
            error={error()}
            onRetry={onRetry}
            emptyIcon={<span />}
            emptyTitle="No replication jobs"
            emptyDescription="Replication jobs appear here."
          />
        )}
      />
    </Router>
  ));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('getReplicationJobStaleNotice', () => {
  it('returns null when owning PVE node is online and fresh', () => {
    expect(getReplicationJobStaleNotice(makeJob(), [makeNode()])).toBeNull();
  });

  it('uses only VE reading timestamps for a failed collection, including connection fallback', () => {
    const now = Date.parse('2026-12-06T12:00:00Z');
    const failedNode = makeNode({
      sources: ['agent', 'proxmox'],
      sourceStatus: {
        agent: { status: 'stale', lastSeen: '2026-12-06T02:00:00Z' },
        proxmox: { status: 'unauthorized', lastSeen: '0001-01-01T00:00:00Z' },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '10h' }] },
    });
    const previousReading = makeNode({
      ...failedNode,
      sourceStatus: {
        ...failedNode.sourceStatus,
        proxmox: { status: 'unauthorized', lastSeen: '2026-12-06T11:42:00Z' },
      },
    });
    const quietPeer = makeNode({
      ...failedNode,
      id: 'pve:pve-b',
      name: 'pve-b',
      proxmox: { instance: 'site-a', nodeName: 'pve-b', connectionHealth: 'stale' },
      sourceStatus: {
        agent: { status: 'stale' },
        proxmox: { status: 'stale' },
      },
    });

    expect(getReplicationJobStaleNotice(makeJob(), [failedNode], now)).toEqual({
      kind: 'collection-error',
      badge: 'Poll failed',
      compactBadge: 'Poll failed',
      detail: 'Proxmox API authentication failed on pve-a — showing the last values received.',
    });
    expect(getReplicationJobStaleNotice(makeJob(), [previousReading], now)).toMatchObject({
      kind: 'collection-error',
      badge: 'Poll failed · 18m',
      compactBadge: 'Poll failed',
      detail:
        'Proxmox API authentication failed on pve-a (last report 18m ago) — showing the last values received.',
    });
    expect(
      getReplicationJobStaleNotice(
        makeJob({ sourceNode: 'missing' }),
        [previousReading, quietPeer],
        now,
      ),
    ).toMatchObject({
      kind: 'collection-error',
      badge: 'Poll failed · 18m',
      compactBadge: 'Poll failed',
    });
  });

  it('surfaces telemetry_stale age and Proxmox source errors for the source node', () => {
    const staleNode = makeNode({
      status: 'warning',
      sourceStatus: {
        proxmox: {
          status: 'stale',
          lastSeen: '2026-11-27T11:42:00Z',
          error: 'API timeout',
        },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '18m' }],
      },
    });
    const notice = getReplicationJobStaleNotice(makeJob(), [staleNode]);
    expect(notice).toEqual({
      kind: 'stale',
      badge: 'Stale · 18m',
      compactBadge: 'Stale',
      detail:
        'No Proxmox report from pve-a for 18m (API timeout) — showing the last values received.',
      error: 'API timeout',
    });
  });

  it('derives live silence ages from sourceStatus.proxmox.lastSeen, guards Go zero-time, and uses oldest instance fallback age', () => {
    const now = Date.parse('2026-12-06T12:00:00Z');
    const lastSeenOnlyNode = makeNode({
      status: 'online',
      lastSeen: now - 5_000,
      sources: ['agent', 'proxmox'],
      proxmox: { instance: 'site-a', nodeName: 'pve-a', connectionHealth: 'stale' },
      sourceStatus: {
        agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
        proxmox: { status: 'stale', lastSeen: new Date(now - 25 * 60_000).toISOString() },
      },
      health: { verdict: 'ok', reasons: [] },
    });
    expect(getReplicationJobStaleNotice(makeJob(), [lastSeenOnlyNode], now)).toEqual({
      kind: 'stale',
      badge: 'Stale · 25m',
      compactBadge: 'Stale',
      detail: 'No Proxmox report from pve-a for 25m — showing the last values received.',
    });
    expect(getReplicationJobStaleNotice(makeJob(), [lastSeenOnlyNode], now + 60_000)).toEqual({
      kind: 'stale',
      badge: 'Stale · 26m',
      compactBadge: 'Stale',
      detail: 'No Proxmox report from pve-a for 26m — showing the last values received.',
    });

    const zeroTimeNode = makeNode({
      proxmox: { instance: 'site-a', nodeName: 'pve-a', connectionHealth: 'stale' },
      sourceStatus: {
        proxmox: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
      },
      health: { verdict: 'ok', reasons: [] },
    });
    expect(getReplicationJobStaleNotice(makeJob(), [zeroTimeNode], now)).toEqual({
      kind: 'stale',
      badge: 'Stale data',
      compactBadge: 'Stale',
      detail: 'No recent Proxmox report from pve-a — showing the last values received.',
    });

    const olderNode = makeNode({
      id: 'pve:pve-a',
      name: 'pve-a',
      proxmox: { instance: 'site-a', nodeName: 'pve-a', connectionHealth: 'stale' },
      sourceStatus: {
        proxmox: { status: 'stale', lastSeen: new Date(now - 3 * 3_600_000).toISOString() },
      },
    });
    const newerErroredNode = makeNode({
      id: 'pve:pve-b',
      name: 'pve-b',
      proxmox: { instance: 'site-a', nodeName: 'pve-b', connectionHealth: 'error' },
      sourceStatus: {
        proxmox: {
          status: 'error',
          error: '502 Bad Gateway',
          lastSeen: new Date(now - 30 * 60_000).toISOString(),
        },
      },
    });
    expect(
      getReplicationJobStaleNotice(
        makeJob({ sourceNode: 'missing-node' }),
        [olderNode, newerErroredNode],
        now,
      ),
    ).toEqual({
      kind: 'collection-error',
      badge: 'Poll failed · 3h',
      compactBadge: 'Poll failed',
      detail:
        'No Proxmox report from site-a for 3h (502 Bad Gateway) — showing the last values received.',
      error: '502 Bad Gateway',
    });
  });

  it('keeps a fresh peer node fresh when another cluster node is stale', () => {
    const staleA = makeNode({
      id: 'pve:pve-a',
      name: 'pve-a',
      proxmox: { instance: 'site-a', nodeName: 'pve-a', connectionHealth: 'stale' },
      sourceStatus: { proxmox: { status: 'stale', lastSeen: '2026-11-27T11:40:00Z' } },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '20m' }] },
    });
    const freshB = makeNode({
      id: 'pve:pve-b',
      name: 'pve-b',
      proxmox: { instance: 'site-a', nodeName: 'pve-b', connectionHealth: 'healthy' },
    });

    expect(
      getReplicationJobStaleNotice(makeJob({ sourceNode: 'pve-a' }), [staleA, freshB]),
    ).not.toBeNull();
    expect(
      getReplicationJobStaleNotice(makeJob({ sourceNode: 'pve-b' }), [staleA, freshB]),
    ).toBeNull();
  });

  it('flags a job when no source node matches and every instance node is stale', () => {
    const staleA = makeNode({
      id: 'pve:pve-a',
      name: 'pve-a',
      proxmox: { instance: 'site-a', nodeName: 'pve-a', connectionHealth: 'error' },
      sourceStatus: {
        proxmox: {
          status: 'error',
          lastSeen: '2026-11-27T11:40:00Z',
          error: '502 Bad Gateway',
        },
      },
    });
    const staleB = makeNode({
      id: 'pve:pve-b',
      name: 'pve-b',
      proxmox: { instance: 'site-a', nodeName: 'pve-b', connectionHealth: 'stale' },
      sourceStatus: { proxmox: { status: 'stale', lastSeen: '2026-11-27T11:40:00Z' } },
    });
    const notice = getReplicationJobStaleNotice(makeJob({ sourceNode: 'pve-missing' }), [
      staleA,
      staleB,
    ]);
    expect(notice?.detail).toContain('site-a');
    expect(notice?.detail).toContain('502 Bad Gateway');
  });

  it('catches stale Proxmox source even when a linked Pulse agent keeps node.status online', () => {
    const linkedOnlineButPveStale = makeNode({
      status: 'online',
      sources: ['agent', 'proxmox'],
      proxmox: { instance: 'site-a', nodeName: 'pve-a', connectionHealth: 'error' },
      sourceStatus: {
        agent: { status: 'online', lastSeen: '2026-11-27T11:59:50Z' },
        proxmox: { status: 'stale', lastSeen: '2026-11-27T11:40:00Z' },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '20m' }] },
    });
    expect(getReplicationJobStaleNotice(makeJob(), [linkedOnlineButPveStale])?.detail).toBe(
      'Proxmox API poll failed on pve-a (last report 20m ago) — showing the last values received.',
    );
  });
});

describe('ProxmoxReplicationTable stale-reading presentation', () => {
  const nowMs = Date.parse('2026-11-27T12:00:00Z');

  it('keeps the latest readable jobs and open details when a refresh fails', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(nowMs);
    const [error, setError] = createSignal<Error>();
    const onRetry = vi.fn();
    mount(
      () => [
        makeJob(),
        makeJob({
          id: 'site-a-101-0',
          jobId: '101-0',
          guestId: 101,
          guestName: 'worker-queue',
          lastSyncStatus: 'error',
          failCount: 2,
          error: 'Last send failed',
        }),
      ],
      () => [makeNode()],
      error,
      onRetry,
    );

    await fireEvent.click(
      screen.getByRole('button', { name: 'Expand details for replication job 100-0' }),
    );
    const detail = screen.getByTestId('replication-job-detail');
    expect(within(detail).getByRole('row', { name: /^Next sync / })).toHaveTextContent(
      '5m overdue',
    );

    setError(new Error('Could not read jobs'));
    const banner = screen.getByTestId('proxmox-replication-retained-notice');
    expect(within(banner).getByRole('status')).toHaveTextContent('Showing the last snapshot.');
    expect(screen.queryByTestId('proxmox-replication-stale-notice')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Healthy, 0' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Stale, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Failed, 1' })).toBeInTheDocument();
    const failedRow = screen.getByText('101 (worker-queue)').closest('tr')!;
    expect(within(failedRow).getByText('Failed')).toBeInTheDocument();
    expect(within(failedRow).getByText('Stale data')).toBeInTheDocument();
    expect(within(failedRow).getByText('Last send failed')).toBeInTheDocument();
    expect(screen.getByTestId('replication-job-detail')).toBe(detail);
    expect(within(detail).getByRole('row', { name: /^Last reported / })).toHaveTextContent(
      'Healthy',
    );
    expect(within(detail).getByRole('row', { name: /^Last scheduled sync / })).toHaveTextContent(
      '5m ago',
    );
    expect(screen.queryByText(/overdue/)).not.toBeInTheDocument();

    fireEvent.input(screen.getByPlaceholderText('Search jobs, guests, nodes'), {
      target: { value: 'does not match' },
    });
    expect(screen.getByText('No replication jobs match current filters')).toBeInTheDocument();
    expect(banner).toBeInTheDocument();
    const refresh = within(banner).getByRole('button', { name: 'Refresh replication jobs' });
    await fireEvent.click(refresh);
    expect(onRetry).toHaveBeenCalledOnce();

    setError(undefined);
    expect(banner).not.toBeInTheDocument();
    expect(screen.getByPlaceholderText('Search jobs, guests, nodes')).toHaveValue('does not match');
    fireEvent.input(screen.getByPlaceholderText('Search jobs, guests, nodes'), {
      target: { value: '' },
    });
    expect(screen.getByRole('button', { name: 'Healthy, 1' })).toBeInTheDocument();
    const healthyRow = screen.getAllByText('100 (billing-db)')[0].closest('tr')!;
    expect(within(healthyRow).getByText('5m overdue')).toBeVisible();
  });

  it.each([401, 403])('withdraws even retained rows on HTTP %s', (status) => {
    const [error, setError] = createSignal<Error>();
    mount(
      () => [makeJob()],
      () => [makeNode()],
      error,
    );
    expect(screen.getByText('100 (billing-db)')).toBeInTheDocument();
    setError(Object.assign(new Error('Replication access refused'), { status }));
    expect(screen.getByText('Could not load replication jobs')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeInTheDocument();
    expect(screen.queryByText('100 (billing-db)')).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxmox-replication-retained-notice')).not.toBeInTheDocument();
  });

  it.each([undefined, []])(
    'does not turn a failed read without jobs into an empty result',
    (jobs) => {
      mount(
        () => jobs,
        () => [],
        () => new Error('Could not read jobs'),
      );
      expect(screen.getByText('Could not load replication jobs')).toBeInTheDocument();
      expect(screen.queryByText('No replication jobs')).not.toBeInTheDocument();
      expect(screen.queryByTestId('proxmox-replication-retained-notice')).not.toBeInTheDocument();
    },
  );

  it('moves stale healthy jobs to Stale, keeps Failed jobs Failed, and clears on recovery', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(nowMs);
    const staleNodeA = makeNode({
      id: 'pve:pve-a',
      name: 'pve-a',
      status: 'warning',
      proxmox: { instance: 'site-a', nodeName: 'pve-a', connectionHealth: 'stale' },
      sourceStatus: {
        proxmox: { status: 'stale', lastSeen: '2026-11-27T11:42:00Z' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '18m' }],
      },
    });
    const freshNodeB = makeNode({
      id: 'pve:pve-b',
      name: 'pve-b',
      proxmox: { instance: 'site-a', nodeName: 'pve-b', connectionHealth: 'healthy' },
    });

    const jobs: ReplicationJobWithPoll[] = [
      makeJob({
        id: 'site-a-100-0',
        jobId: '100-0',
        guestId: 100,
        guestName: 'billing-db',
        sourceNode: 'pve-a',
        targetNode: 'pve-b',
        lastSyncStatus: 'ok',
        failCount: 0,
        lastPolled: '2026-11-27T11:42:00Z',
      }),
      makeJob({
        id: 'site-a-101-0',
        jobId: '101-0',
        guestId: 101,
        guestName: 'worker-queue',
        sourceNode: 'pve-a',
        targetNode: 'pve-b',
        lastSyncStatus: 'error',
        failCount: 2,
        error: 'zfs send failed: exit code 255',
        lastPolled: '2026-11-27T11:42:00Z',
      }),
      makeJob({
        id: 'site-a-102-0',
        jobId: '102-0',
        guestId: 102,
        guestName: 'edge-proxy',
        sourceNode: 'pve-b',
        targetNode: 'pve-a',
        lastSyncStatus: 'ok',
        failCount: 0,
        lastPolled: '2026-11-27T11:59:30Z',
      }),
    ];

    const [nodeSignal, setNodeSignal] = createSignal<Resource[]>([staleNodeA, freshNodeB]);
    mount(() => jobs, nodeSignal);

    // Top-level stale notice qualifies displayed replication readings when any visible job is stale.
    const tableStaleNotice = screen.getByTestId('proxmox-replication-stale-notice');
    expect(tableStaleNotice).toHaveAttribute('role', 'status');
    expect(tableStaleNotice).toHaveTextContent('Some replication job readings are stale.');
    expect(tableStaleNotice).toHaveTextContent(
      'Affected status, sync times, duration, and failure counts reflect the last successful Proxmox poll, not current conditions.',
    );

    // Filter chips separate fresh Healthy (1), Stale (1), and Failed (1).
    expect(screen.getByRole('button', { name: 'All, 3' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Healthy, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Stale, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Failed, 1' })).toBeInTheDocument();

    // Filtering to current-only Healthy hides the top-level stale notice; Failed keeps it visible.
    await fireEvent.click(screen.getByRole('button', { name: 'Healthy, 1' }));
    expect(screen.queryByTestId('proxmox-replication-stale-notice')).toBeNull();
    await fireEvent.click(screen.getByRole('button', { name: 'Failed, 1' }));
    expect(screen.getByTestId('proxmox-replication-stale-notice')).toBeInTheDocument();
    await fireEvent.click(screen.getByRole('button', { name: 'All, 3' }));
    expect(screen.getByTestId('proxmox-replication-stale-notice')).toBeInTheDocument();

    const billingRow = screen.getByText('100 (billing-db)').closest('tr')!;
    expect(within(billingRow).getByText('Stale · 18m')).toBeInTheDocument();
    expect(within(billingRow).queryByText('Healthy')).not.toBeInTheDocument();
    expect(within(billingRow).getByText('5m ago')).toBeInTheDocument();
    expect(within(billingRow).queryByText(/overdue/)).not.toBeInTheDocument();

    const failedRow = screen.getByText('101 (worker-queue)').closest('tr')!;
    expect(within(failedRow).getByText('Failed')).toBeInTheDocument();
    expect(within(failedRow).getByText('Stale · 18m')).toBeInTheDocument();
    expect(within(failedRow).getByText('5m ago')).toBeInTheDocument();
    expect(within(failedRow).queryByText(/overdue/)).not.toBeInTheDocument();

    const freshRow = screen.getByText('102 (edge-proxy)').closest('tr')!;
    expect(within(freshRow).getByText('Healthy')).toBeInTheDocument();
    expect(within(freshRow).queryByText(/Stale/)).not.toBeInTheDocument();
    expect(within(freshRow).getByText('5m overdue')).toHaveClass('text-red-600');

    // Expand stale healthy job drawer: warning notice, Last reported, Last scheduled sync, Last polled.
    await fireEvent.click(
      screen.getByRole('button', { name: 'Expand details for replication job 100-0' }),
    );
    const panel = screen.getByTestId('replication-job-detail');
    expect(within(panel).getByRole('img', { name: 'Stale · 18m' })).toBeInTheDocument();
    const drawerNotice = within(panel).getByTestId('replication-job-stale-notice');
    expect(drawerNotice).toHaveTextContent(
      'Stale data. No Proxmox report from pve-a for 18m — showing the last values received.',
    );
    expect(drawerNotice.querySelector('[aria-live="off"]')).toHaveTextContent(
      'No Proxmox report from pve-a for 18m — showing the last values received.',
    );
    expect(within(panel).getByRole('row', { name: /^Last reported / })).toHaveTextContent(
      'Healthy',
    );
    expect(within(panel).getByRole('row', { name: /^Last scheduled sync / })).toHaveTextContent(
      '5m ago',
    );
    expect(within(panel).queryByText(/overdue/)).not.toBeInTheDocument();
    expect(within(panel).getByRole('row', { name: /^Last polled / })).toHaveTextContent('18m ago');

    // Searching "stale" matches both stale jobs (Stale data and Failed + Stale), not fresh peer.
    const searchInput = screen.getByPlaceholderText('Search jobs, guests, nodes');
    fireEvent.input(searchInput, { target: { value: 'stale' } });
    expect(screen.getByRole('button', { name: 'All, 2' })).toBeInTheDocument();
    expect(screen.getAllByText('100 (billing-db)').length).toBeGreaterThan(0);
    expect(screen.getByText('101 (worker-queue)')).toBeInTheDocument();
    expect(screen.queryByText('102 (edge-proxy)')).not.toBeInTheDocument();
    fireEvent.input(searchInput, { target: { value: '' } });

    // Select Stale chip, then recover pve-a live: chip stays mounted with focus and count 0,
    // and open drawer clears its stale banner.
    const staleChip = screen.getByRole('button', { name: 'Stale, 1' });
    staleChip.focus();
    await fireEvent.click(staleChip);
    expect(screen.getAllByText('100 (billing-db)').length).toBeGreaterThan(0);
    expect(screen.queryByText('102 (edge-proxy)')).not.toBeInTheDocument();

    const recoveredNodeA = makeNode({
      id: 'pve:pve-a',
      name: 'pve-a',
      proxmox: { instance: 'site-a', nodeName: 'pve-a', connectionHealth: 'healthy' },
    });
    setNodeSignal([recoveredNodeA, freshNodeB]);

    expect(screen.getByRole('button', { name: 'Stale, 0' })).toBe(staleChip);
    expect(staleChip).toHaveFocus();
    expect(screen.getByRole('button', { name: 'Healthy, 2' })).toBeInTheDocument();
    expect(screen.queryByTestId('replication-job-stale-notice')).not.toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: 'All, 3' }));
    expect(screen.queryByRole('button', { name: /^Stale,/ })).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxmox-replication-stale-notice')).toBeNull();
    expect(
      within(screen.getAllByText('100 (billing-db)')[0].closest('tr')!).getByText('Healthy'),
    ).toBeInTheDocument();
  });

  it('uses compact Stale label in phone layout without losing Failed visibility', () => {
    vi.spyOn(Date, 'now').mockReturnValue(nowMs);
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(360);
    const staleNodeA = makeNode({
      status: 'warning',
      proxmox: { instance: 'site-a', nodeName: 'pve-a', connectionHealth: 'stale' },
      sourceStatus: { proxmox: { status: 'stale', lastSeen: '2026-11-27T11:42:00Z' } },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '18m' }] },
    });

    mount(
      () => [
        makeJob({ id: 'site-a-100-0', jobId: '100-0', guestId: 100, guestName: 'billing-db' }),
        makeJob({
          id: 'site-a-101-0',
          jobId: '101-0',
          guestId: 101,
          guestName: 'worker-queue',
          lastSyncStatus: 'error',
          failCount: 2,
        }),
      ],
      () => [staleNodeA],
    );

    const billingRow = screen.getByText('100 billing-db').closest('tr')!;
    expect(screen.getByTestId('proxmox-replication-stale-notice')).toBeInTheDocument();
    expect(within(billingRow).getByText('Stale')).toBeInTheDocument();
    expect(within(billingRow).queryByText('Stale data')).not.toBeInTheDocument();
    expect(within(billingRow).getByText('5m ago')).toBeInTheDocument();
    expect(within(billingRow).queryByText(/late/)).not.toBeInTheDocument();

    const failedRow = screen.getByText('101 worker-queue').closest('tr')!;
    expect(within(failedRow).getByText('Failed')).toBeInTheDocument();
    expect(within(failedRow).getByText('Stale')).toBeInTheDocument();
    expect(within(failedRow).getByText('5m ago')).toBeInTheDocument();
    expect(within(failedRow).queryByText(/late/)).not.toBeInTheDocument();
  });

  it('qualifies stale future schedules without sounding elapsed and restores live tones on recovery', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(nowMs);
    const staleNodeA = makeNode({
      id: 'pve:pve-a',
      name: 'pve-a',
      status: 'warning',
      proxmox: { instance: 'site-a', nodeName: 'pve-a', connectionHealth: 'stale' },
      sourceStatus: { proxmox: { status: 'stale', lastSeen: '2026-11-27T11:42:00Z' } },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '18m' }] },
    });
    const freshNodeB = makeNode({
      id: 'pve:pve-b',
      name: 'pve-b',
      proxmox: { instance: 'site-a', nodeName: 'pve-b', connectionHealth: 'healthy' },
    });
    const jobs: ReplicationJobWithPoll[] = [
      makeJob({
        id: 'site-a-100-0',
        jobId: '100-0',
        guestId: 100,
        guestName: 'billing-db',
        sourceNode: 'pve-a',
        nextSyncUnix: Date.parse('2026-11-27T11:55:00Z') / 1000,
      }),
      makeJob({
        id: 'site-a-101-0',
        jobId: '101-0',
        guestId: 101,
        guestName: 'analytics-db',
        sourceNode: 'pve-a',
        nextSyncUnix: Date.parse('2026-11-27T12:03:00Z') / 1000,
      }),
      makeJob({
        id: 'site-a-103-0',
        jobId: '103-0',
        guestId: 103,
        guestName: 'edge-proxy',
        sourceNode: 'pve-b',
        nextSyncUnix: Date.parse('2026-11-27T11:55:00Z') / 1000,
      }),
    ];
    const [nodeSignal, setNodeSignal] = createSignal<Resource[]>([staleNodeA, freshNodeB]);
    mount(() => jobs, nodeSignal);

    const pastRow = screen.getByText('100 (billing-db)').closest('tr')!;
    const pastNext = within(pastRow).getByText('5m ago');
    expect(pastNext).not.toHaveClass('text-red-600');
    expect(pastNext).toHaveAttribute(
      'aria-label',
      'Last scheduled 5m ago. Sync completion is unconfirmed while readings are stale.',
    );

    const futureRow = screen.getByText('101 (analytics-db)').closest('tr')!;
    const futureNext = within(futureRow).getByText('in 3m');
    expect(futureNext).not.toHaveClass('text-amber-700');
    expect(futureNext).toHaveAttribute(
      'aria-label',
      'Scheduled in 3m as last reported. Schedule may have changed while readings are stale.',
    );

    const freshRow = screen.getByText('103 (edge-proxy)').closest('tr')!;
    expect(within(freshRow).getByText('5m overdue')).toHaveClass('text-red-600');

    await fireEvent.click(
      screen.getByRole('button', { name: 'Expand details for replication job 101-0' }),
    );
    const futureDetail = screen.getByTestId('replication-job-detail');
    expect(
      within(futureDetail).getByText('Last synced 20m ago · scheduled in 3m'),
    ).toBeInTheDocument();
    expect(within(futureDetail).getByRole('row', { name: /^Next sync / })).toHaveTextContent(
      'in 3m (last read)',
    );
    expect(
      within(futureDetail).queryByRole('row', { name: /^Last scheduled sync / }),
    ).not.toBeInTheDocument();

    setNodeSignal([
      makeNode({
        id: 'pve:pve-a',
        name: 'pve-a',
        proxmox: { instance: 'site-a', nodeName: 'pve-a', connectionHealth: 'healthy' },
      }),
      freshNodeB,
    ]);

    expect(within(pastRow).getByText('5m overdue')).toHaveClass('text-red-600');
    expect(within(futureRow).getByText('in 3m')).toHaveClass('text-amber-700');
    expect(
      within(futureDetail).getByText('Last synced 20m ago · next sync in 3m'),
    ).toBeInTheDocument();
    expect(within(futureDetail).getByRole('row', { name: /^Next sync / })).toHaveTextContent(
      /^Next sync\s*in 3m$/,
    );
  });

  it('deduplicates stale replication sources per Proxmox node, caps at three longest silence first, and ticks live', async () => {
    vi.useFakeTimers();
    const now = Date.parse('2026-12-05T12:00:00Z');
    vi.setSystemTime(now);
    try {
      const nodeEu = makeNode({
        id: 'pve:pve-eu-01',
        name: 'pve-eu-01',
        lastSeen: now - 10_000,
        sources: ['agent', 'proxmox'],
        proxmox: { instance: 'site-eu', nodeName: 'pve-eu-01', connectionHealth: 'stale' },
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
          proxmox: { status: 'stale', lastSeen: new Date(now - 5 * 3_600_000).toISOString() },
        },
      });
      const nodeUs = makeNode({
        id: 'pve:pve-us-01',
        name: 'pve-us-01',
        proxmox: { instance: 'site-us', nodeName: 'pve-us-01', connectionHealth: 'stale' },
        sourceStatus: {
          proxmox: {
            status: 'stale',
            lastSeen: new Date(now - 2 * 3_600_000).toISOString(),
          },
        },
      });
      const nodeAp = makeNode({
        id: 'pve:pve-ap-01',
        name: 'pve-ap-01',
        proxmox: { instance: 'site-ap', nodeName: 'pve-ap-01', connectionHealth: 'stale' },
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: new Date(now - 40 * 60_000).toISOString() },
        },
      });
      const nodeDr = makeNode({
        id: 'pve:pve-dr-01',
        name: 'pve-dr-01',
        proxmox: { instance: 'site-dr', nodeName: 'pve-dr-01', connectionHealth: 'stale' },
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '25m' }],
        },
      });
      const nodeLive = makeNode({
        id: 'pve:pve-live',
        name: 'pve-live',
        proxmox: { instance: 'site-live', nodeName: 'pve-live', connectionHealth: 'healthy' },
        sourceStatus: {
          proxmox: { status: 'online', lastSeen: new Date(now - 10_000).toISOString() },
        },
      });

      // Two jobs share pve-eu-01 and must deduplicate into one named node entry.
      const jobs: ReplicationJobWithPoll[] = [
        makeJob({
          id: 'eu-100-0',
          instance: 'site-eu',
          jobId: '100-0',
          guestId: 100,
          guestName: 'eu-db',
          sourceNode: 'pve-eu-01',
        }),
        makeJob({
          id: 'eu-101-0',
          instance: 'site-eu',
          jobId: '101-0',
          guestId: 101,
          guestName: 'eu-api',
          sourceNode: 'pve-eu-01',
        }),
        makeJob({
          id: 'us-200-0',
          instance: 'site-us',
          jobId: '200-0',
          guestId: 200,
          guestName: 'us-app',
          sourceNode: 'pve-us-01',
        }),
        makeJob({
          id: 'ap-300-0',
          instance: 'site-ap',
          jobId: '300-0',
          guestId: 300,
          guestName: 'ap-web',
          sourceNode: 'pve-ap-01',
        }),
        makeJob({
          id: 'dr-400-0',
          instance: 'site-dr',
          jobId: '400-0',
          guestId: 400,
          guestName: 'dr-vault',
          sourceNode: 'pve-dr-01',
        }),
        makeJob({
          id: 'live-500-0',
          instance: 'site-live',
          jobId: '500-0',
          guestId: 500,
          guestName: 'live-proxy',
          sourceNode: 'pve-live',
        }),
      ];

      mount(
        () => jobs,
        () => [nodeLive, nodeDr, nodeAp, nodeUs, nodeEu],
      );

      const detail = screen.getByTestId('proxmox-replication-stale-notice-detail');
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent(
        'Last Proxmox reading: pve-eu-01 5 hours ago, pve-us-01 2 hours ago, pve-ap-01 40 mins ago and 1 more node.',
      );

      // Search narrowing to dr-vault displays only pve-dr-01 with its reportedAge fallback.
      const search = screen.getByPlaceholderText('Search jobs, guests, nodes');
      await fireEvent.input(search, { target: { value: 'dr-vault' } });
      expect(screen.getByTestId('proxmox-replication-stale-notice-detail')).toHaveTextContent(
        'Last Proxmox reading: pve-dr-01 (no report for 25m).',
      );

      // Clear search and advance the shared clock by 61 minutes.
      await fireEvent.input(search, { target: { value: '' } });
      vi.advanceTimersByTime(61 * 60_000);
      expect(screen.getByTestId('proxmox-replication-stale-notice-detail')).toHaveTextContent(
        'Last Proxmox reading: pve-eu-01 6 hours ago, pve-us-01 3 hours ago, pve-ap-01 1 hour ago and 1 more node.',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('uses the oldest Proxmox reading across an all-stale instance when a job falls back to instance scope', () => {
    vi.useFakeTimers();
    const now = Date.parse('2026-12-05T12:00:00Z');
    vi.setSystemTime(now);
    try {
      const nodeA = makeNode({
        id: 'pve:site-dr-a',
        name: 'dr-a',
        proxmox: { instance: 'site-dr', nodeName: 'dr-a', connectionHealth: 'stale' },
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: new Date(now - 3 * 3_600_000).toISOString() },
        },
      });
      const nodeB = makeNode({
        id: 'pve:site-dr-b',
        name: 'dr-b',
        proxmox: { instance: 'site-dr', nodeName: 'dr-b', connectionHealth: 'error' },
        sourceStatus: {
          proxmox: {
            status: 'error',
            error: '502 Bad Gateway',
            lastSeen: new Date(now - 30 * 60_000).toISOString(),
          },
        },
      });
      const jobs: ReplicationJobWithPoll[] = [
        makeJob({
          id: 'dr-900-0',
          instance: 'site-dr',
          jobId: '900-0',
          guestId: 900,
          guestName: 'dr-core',
          sourceNode: 'missing-node',
        }),
      ];

      mount(
        () => jobs,
        () => [nodeA, nodeB],
      );

      expect(screen.getByTestId('proxmox-replication-collection-notice')).toHaveTextContent(
        'Some replication job collections failed.',
      );
      expect(screen.getByTestId('proxmox-replication-collection-notice-detail')).toHaveTextContent(
        'Last Proxmox reading: site-dr 3 hours ago.',
      );
      expect(screen.queryByTestId('proxmox-replication-stale-notice')).toBeNull();
      const row = screen.getByText('900 (dr-core)').closest('tr')!;
      expect(within(row).getByText('Poll failed · 3h')).toBeInTheDocument();

      vi.advanceTimersByTime(61 * 60_000);
      expect(screen.getByTestId('proxmox-replication-collection-notice-detail')).toHaveTextContent(
        'Last Proxmox reading: site-dr 4 hours ago.',
      );
      expect(within(row).getByText('Poll failed · 4h')).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('ticks stale row badges, failed-job stale cues, and open job drawer notices live in lockstep with the banner', async () => {
    vi.useFakeTimers();
    const now = Date.parse('2026-12-06T12:00:00Z');
    vi.setSystemTime(now);
    try {
      const nodeProd = makeNode({
        id: 'pve:pve-prod-01',
        name: 'pve-prod-01',
        lastSeen: now - 5_000,
        sources: ['agent', 'proxmox'],
        proxmox: { instance: 'site-a', nodeName: 'pve-prod-01', connectionHealth: 'stale' },
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
          proxmox: { status: 'stale', lastSeen: new Date(now - 25 * 60_000).toISOString() },
        },
        health: { verdict: 'ok', reasons: [] },
      });
      const nodeEdge = makeNode({
        id: 'pve:pve-edge-01',
        name: 'pve-edge-01',
        proxmox: { instance: 'site-a', nodeName: 'pve-edge-01', connectionHealth: 'error' },
        sourceStatus: {
          proxmox: {
            status: 'error',
            error: 'API timeout',
            lastSeen: new Date(now - 18 * 60_000).toISOString(),
          },
        },
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '18m' }] },
      });
      const jobs: ReplicationJobWithPoll[] = [
        makeJob({
          id: 'site-a-101-0',
          jobId: '101-0',
          guestId: 101,
          guestName: 'billing-db',
          sourceNode: 'pve-prod-01',
        }),
        makeJob({
          id: 'site-a-102-0',
          jobId: '102-0',
          guestId: 102,
          guestName: 'edge-gateway',
          sourceNode: 'pve-edge-01',
          lastSyncStatus: 'error',
          failCount: 2,
          error: 'zfs send failed',
        }),
      ];

      mount(
        () => jobs,
        () => [nodeProd, nodeEdge],
      );

      const billingRow = screen.getByText('101 (billing-db)').closest('tr')!;
      const edgeRow = screen.getByText('102 (edge-gateway)').closest('tr')!;
      expect(within(billingRow).getByText('Stale · 25m')).toBeInTheDocument();
      expect(within(edgeRow).getByText('Failed')).toBeInTheDocument();
      expect(within(edgeRow).getByText('Poll failed · 18m')).toBeInTheDocument();

      await fireEvent.click(
        screen.getByRole('button', { name: 'Expand details for replication job 101-0' }),
      );
      const drawer = screen.getByTestId('replication-job-detail');
      expect(within(drawer).getByRole('img', { name: 'Stale · 25m' })).toBeInTheDocument();
      const drawerNotice = within(drawer).getByTestId('replication-job-stale-notice');
      expect(drawerNotice.querySelector('[aria-live="off"]')).toHaveTextContent(
        'No Proxmox report from pve-prod-01 for 25m — showing the last values received.',
      );

      vi.advanceTimersByTime(60_000);

      expect(screen.getByTestId('proxmox-replication-stale-notice-detail')).toHaveTextContent(
        'Last Proxmox reading: pve-prod-01 26 mins ago.',
      );
      expect(screen.getByTestId('proxmox-replication-collection-notice-detail')).toHaveTextContent(
        'Last Proxmox reading: pve-edge-01 19 mins ago.',
      );
      expect(within(billingRow).getByText('Stale · 26m')).toBeInTheDocument();
      expect(within(edgeRow).getByText('Poll failed · 19m')).toBeInTheDocument();
      expect(within(drawer).getByRole('img', { name: 'Stale · 26m' })).toBeInTheDocument();
      expect(drawerNotice.querySelector('[aria-live="off"]')).toHaveTextContent(
        'No Proxmox report from pve-prod-01 for 26m — showing the last values received.',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('separates replication collection failures from silent staleness, disambiguates namesakes, and clears each banner independently', async () => {
    vi.useFakeTimers();
    const now = Date.parse('2026-12-06T12:00:00Z');
    vi.setSystemTime(now);
    try {
      const failedEast = makeNode({
        id: 'pve:site-east:pve1',
        name: 'pve1',
        sources: ['proxmox', 'agent'],
        proxmox: { instance: 'site-east', nodeName: 'pve1', connectionHealth: 'unauthorized' },
        sourceStatus: {
          proxmox: {
            status: 'unauthorized',
            lastSeen: '0001-01-01T00:00:00Z',
          },
          agent: { status: 'stale', lastSeen: new Date(now - 3 * 3_600_000).toISOString() },
        },
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '3h' }] },
      });
      const staleWest = makeNode({
        id: 'pve:site-west:pve1',
        name: 'pve1',
        proxmox: { instance: 'site-west', nodeName: 'pve1', connectionHealth: 'stale' },
        sourceStatus: {
          proxmox: {
            status: 'stale',
            lastSeen: new Date(now - 45 * 60_000).toISOString(),
          },
        },
      });
      const freshLive = makeNode({
        id: 'pve:site-live:pve2',
        name: 'pve2',
        proxmox: { instance: 'site-live', nodeName: 'pve2', connectionHealth: 'healthy' },
        sourceStatus: {
          proxmox: {
            status: 'online',
            lastSeen: new Date(now - 10_000).toISOString(),
          },
        },
      });
      const jobs: ReplicationJobWithPoll[] = [
        makeJob({
          id: 'east-100-0',
          instance: 'site-east',
          jobId: '100-0',
          guestId: 100,
          guestName: 'east-db',
          sourceNode: 'pve1',
        }),
        makeJob({
          id: 'west-200-0',
          instance: 'site-west',
          jobId: '200-0',
          guestId: 200,
          guestName: 'west-web',
          sourceNode: 'pve1',
        }),
        makeJob({
          id: 'live-300-0',
          instance: 'site-live',
          jobId: '300-0',
          guestId: 300,
          guestName: 'live-api',
          sourceNode: 'pve2',
        }),
      ];

      const [nodes, setNodes] = createSignal<Resource[]>([failedEast, staleWest, freshLive]);
      mount(() => jobs, nodes);

      const collectionBanner = screen.getByTestId('proxmox-replication-collection-notice');
      expect(collectionBanner).toHaveAttribute('role', 'status');
      expect(collectionBanner).toHaveTextContent('Some replication job collections failed.');
      expect(collectionBanner).toHaveTextContent(
        'Affected status, sync times, duration, and failure counts reflect the last values received before polling failed. Check the affected Proxmox VE connections in Settings.',
      );
      expect(screen.getByTestId('proxmox-replication-collection-notice-detail')).toHaveTextContent(
        'Last Proxmox reading: pve1 (site-east) (no reading time reported).',
      );

      const staleBanner = screen.getByTestId('proxmox-replication-stale-notice');
      expect(staleBanner).toHaveAttribute('role', 'status');
      expect(staleBanner).toHaveTextContent('Some replication job readings are stale.');
      expect(screen.getByTestId('proxmox-replication-stale-notice-detail')).toHaveTextContent(
        'Last Proxmox reading: pve1 (site-west) 45 mins ago.',
      );

      // Search narrowing to east-db hides the stale banner; filtering to Healthy hides both.
      const search = screen.getByPlaceholderText('Search jobs, guests, nodes');
      await fireEvent.input(search, { target: { value: 'east-db' } });
      expect(screen.getByTestId('proxmox-replication-collection-notice')).toBeInTheDocument();
      expect(screen.queryByTestId('proxmox-replication-stale-notice')).toBeNull();

      await fireEvent.input(search, { target: { value: '' } });
      await fireEvent.click(screen.getByRole('button', { name: 'Healthy, 1' }));
      expect(screen.queryByTestId('proxmox-replication-collection-notice')).toBeNull();
      expect(screen.queryByTestId('proxmox-replication-stale-notice')).toBeNull();

      await fireEvent.click(screen.getByRole('button', { name: 'All, 3' }));
      expect(screen.getByTestId('proxmox-replication-collection-notice')).toBeInTheDocument();
      expect(screen.getByTestId('proxmox-replication-stale-notice')).toBeInTheDocument();

      // Live recovery of failedEast clears only the collection-failure banner.
      setNodes([
        {
          ...failedEast,
          proxmox: { instance: 'site-east', nodeName: 'pve1', connectionHealth: 'healthy' },
          sourceStatus: {
            proxmox: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
          },
        },
        staleWest,
        freshLive,
      ]);
      expect(screen.queryByTestId('proxmox-replication-collection-notice')).toBeNull();
      expect(screen.getByTestId('proxmox-replication-stale-notice-detail')).toHaveTextContent(
        'Last Proxmox reading: pve1 45 mins ago.',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('shows Poll failed on failed-poll rows, drawers, phone layouts, and search without hiding quiet stale controls', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(nowMs);
    const failedNode = makeNode({
      id: 'pve:pve-fail',
      name: 'pve-fail',
      proxmox: { instance: 'site-a', nodeName: 'pve-fail', connectionHealth: 'error' },
      sourceStatus: {
        proxmox: {
          status: 'error',
          error: 'API token rejected',
          lastSeen: new Date(nowMs - 15 * 60_000).toISOString(),
        },
      },
    });
    const failedNoTimeNode = makeNode({
      id: 'pve:pve-auth',
      name: 'pve-auth',
      proxmox: { instance: 'site-a', nodeName: 'pve-auth', connectionHealth: 'unauthorized' },
      sourceStatus: {
        proxmox: {
          status: 'unauthorized',
          lastSeen: '0001-01-01T00:00:00Z',
        },
      },
    });
    const staleNode = makeNode({
      id: 'pve:pve-stale',
      name: 'pve-stale',
      proxmox: { instance: 'site-a', nodeName: 'pve-stale', connectionHealth: 'stale' },
      sourceStatus: {
        proxmox: {
          status: 'stale',
          lastSeen: new Date(nowMs - 25 * 60_000).toISOString(),
        },
      },
    });
    const jobs: ReplicationJobWithPoll[] = [
      makeJob({
        id: 'site-a-200-0',
        jobId: '200-0',
        guestId: 200,
        guestName: 'poll-fail-db',
        sourceNode: 'pve-fail',
        lastSyncStatus: 'ok',
        failCount: 0,
      }),
      makeJob({
        id: 'site-a-201-0',
        jobId: '201-0',
        guestId: 201,
        guestName: 'poll-fail-broken',
        sourceNode: 'pve-auth',
        lastSyncStatus: 'error',
        failCount: 3,
        error: 'target dataset busy',
      }),
      makeJob({
        id: 'site-a-202-0',
        jobId: '202-0',
        guestId: 202,
        guestName: 'quiet-stale-web',
        sourceNode: 'pve-stale',
        lastSyncStatus: 'ok',
        failCount: 0,
      }),
    ];

    mount(
      () => jobs,
      () => [failedNode, failedNoTimeNode, staleNode],
    );

    const pollFailRow = screen.getByText('200 (poll-fail-db)').closest('tr')!;
    expect(within(pollFailRow).getByText('Poll failed · 15m')).toBeInTheDocument();
    expect(within(pollFailRow).queryByText(/Stale/)).not.toBeInTheDocument();

    const failedJobRow = screen.getByText('201 (poll-fail-broken)').closest('tr')!;
    expect(within(failedJobRow).getByText('Failed')).toBeInTheDocument();
    expect(within(failedJobRow).getByText('Poll failed')).toBeInTheDocument();

    const quietStaleRow = screen.getByText('202 (quiet-stale-web)').closest('tr')!;
    expect(within(quietStaleRow).getByText('Stale · 25m')).toBeInTheDocument();
    expect(within(quietStaleRow).queryByText(/Poll failed/)).not.toBeInTheDocument();

    // Expanding the poll-failed job leads the drawer status and warning with Poll failed.
    await fireEvent.click(
      screen.getByRole('button', { name: 'Expand details for replication job 200-0' }),
    );
    const drawer = screen.getByTestId('replication-job-detail');
    expect(within(drawer).getByRole('img', { name: 'Poll failed · 15m' })).toBeInTheDocument();
    expect(within(drawer).getByTestId('replication-job-stale-notice')).toHaveTextContent(
      'Poll failed. No Proxmox report from pve-fail for 15m (API token rejected) — showing the last values received.',
    );

    // Expanding the Failed job on an auth-failed source keeps Failed header and Poll failed. notice.
    await fireEvent.click(
      screen.getByRole('button', { name: 'Expand details for replication job 201-0' }),
    );
    const failedDrawer = screen.getByTestId('replication-job-detail');
    expect(within(failedDrawer).getByRole('img', { name: 'Failed' })).toBeInTheDocument();
    expect(within(failedDrawer).getByTestId('replication-job-stale-notice')).toHaveTextContent(
      'Poll failed. Proxmox API authentication failed on pve-auth — showing the last values received.',
    );

    // Searching "poll failed" narrows to collection-failed jobs only; "stale" matches all three.
    const search = screen.getByPlaceholderText('Search jobs, guests, nodes');
    fireEvent.input(search, { target: { value: 'poll failed' } });
    expect(screen.getByRole('button', { name: 'All, 2' })).toBeInTheDocument();
    expect(screen.getByText('200 (poll-fail-db)')).toBeInTheDocument();
    expect(screen.getAllByText('201 (poll-fail-broken)').length).toBeGreaterThan(0);
    expect(screen.queryByText('202 (quiet-stale-web)')).not.toBeInTheDocument();

    fireEvent.input(search, { target: { value: 'stale' } });
    expect(screen.getByRole('button', { name: 'All, 3' })).toBeInTheDocument();
    expect(screen.getByText('200 (poll-fail-db)')).toBeInTheDocument();
    expect(screen.getAllByText('201 (poll-fail-broken)').length).toBeGreaterThan(0);
    expect(screen.getByText('202 (quiet-stale-web)')).toBeInTheDocument();

    // Compact phone layout shows Poll failed for failed polls and Stale for quiet staleness.
    cleanup();
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(360);
    mount(
      () => jobs,
      () => [failedNode, failedNoTimeNode, staleNode],
    );

    const phonePollFailRow = screen.getByText('200 poll-fail-db').closest('tr')!;
    expect(within(phonePollFailRow).getByText('Poll failed')).toBeInTheDocument();
    expect(within(phonePollFailRow).queryByText('Stale')).not.toBeInTheDocument();

    const phoneFailedJobRow = screen.getByText('201 poll-fail-broken').closest('tr')!;
    expect(within(phoneFailedJobRow).getByText('Failed')).toBeInTheDocument();
    expect(within(phoneFailedJobRow).getByText('Poll failed')).toBeInTheDocument();

    const phoneStaleRow = screen.getByText('202 quiet-stale-web').closest('tr')!;
    expect(within(phoneStaleRow).getByText('Stale')).toBeInTheDocument();
    expect(within(phoneStaleRow).queryByText('Poll failed')).not.toBeInTheDocument();
  });

  it('dims retained replication schedule and sync telemetry cells on stale rows while keeping fresh rows and identity crisp', () => {
    vi.spyOn(Date, 'now').mockReturnValue(nowMs);
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1280);
    const staleNode = makeNode({
      id: 'pve:pve-stale-dim',
      name: 'pve-stale-dim',
      proxmox: { instance: 'site-dim', nodeName: 'pve-stale-dim', connectionHealth: 'stale' },
      sourceStatus: {
        proxmox: { status: 'stale', lastSeen: new Date(nowMs - 20 * 60_000).toISOString() },
      },
    });
    const freshNode = makeNode({
      id: 'pve:pve-fresh-dim',
      name: 'pve-fresh-dim',
      proxmox: { instance: 'site-dim', nodeName: 'pve-fresh-dim', connectionHealth: 'healthy' },
      sourceStatus: {
        proxmox: { status: 'online', lastSeen: new Date(nowMs - 10_000).toISOString() },
      },
    });
    const staleJob = makeJob({
      id: 'site-dim-300-0',
      jobId: '300-0',
      instance: 'site-dim',
      guestName: 'stale-dim-db',
      guestId: 300,
      sourceNode: 'pve-stale-dim',
      targetNode: 'pve-fresh-dim',
    });
    const freshJob = makeJob({
      id: 'site-dim-301-0',
      jobId: '301-0',
      instance: 'site-dim',
      guestName: 'fresh-dim-web',
      guestId: 301,
      sourceNode: 'pve-fresh-dim',
      targetNode: 'pve-stale-dim',
    });

    mount(
      () => [staleJob, freshJob],
      () => [staleNode, freshNode],
    );

    const staleCells = screen.getByText('300 (stale-dim-db)').closest('tr')!.querySelectorAll('td');
    // Guest, Status, Job, Direction stay crisp; Schedule, Last Sync, Next Sync, Duration, Fails dim; Error stays crisp.
    for (const idx of [0, 1, 2, 3]) {
      expect(staleCells[idx].className).not.toContain('opacity-50');
    }
    for (const idx of [4, 5, 6, 7, 8]) {
      expect(staleCells[idx].className).toContain('opacity-50');
    }
    expect(staleCells[9].className).not.toContain('opacity-50');

    const freshCells = screen
      .getByText('301 (fresh-dim-web)')
      .closest('tr')!
      .querySelectorAll('td');
    for (let idx = 0; idx < freshCells.length; idx++) {
      expect(freshCells[idx].className).not.toContain('opacity-50');
    }
  });
});
