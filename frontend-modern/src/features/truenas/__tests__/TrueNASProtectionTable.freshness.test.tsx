import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal, type JSX } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { TrueNASProtectionTable } from '@/features/truenas/TrueNASProtectionTable';
import {
  buildTrueNASProtectionPosture,
  buildTrueNASProtectionStaleNoticeMap,
  filterTrueNASProtectionPoints,
  getTrueNASProtectionStaleNotice,
  sortTrueNASProtectionPoints,
} from '@/features/truenas/truenasPageModel';
import type { RecoveryPoint } from '@/types/recovery';
import type { Resource } from '@/types/resource';

const renderInRouter = (component: () => JSX.Element) =>
  render(() => (
    <Router>
      <Route path="/*" component={component} />
    </Router>
  ));

const makeSystem = (overrides: Partial<Resource> & Pick<Resource, 'id'>): Resource =>
  ({
    type: 'agent',
    name: overrides.id,
    displayName: overrides.name ?? overrides.id,
    status: 'online',
    platformId: 'truenas-primary',
    platformType: 'truenas',
    platformScopes: ['truenas'],
    sourceType: 'agent',
    sources: ['agent', 'truenas'],
    lastSeen: 1_700_000_000_000,
    ...overrides,
  }) as Resource;

const makePoint = (
  point: Partial<RecoveryPoint> & Pick<RecoveryPoint, 'id' | 'kind' | 'mode'>,
): RecoveryPoint => ({
  outcome: 'success',
  platform: 'truenas',
  startedAt: '2026-11-27T12:00:00Z',
  completedAt: '2026-11-27T12:05:00Z',
  ...point,
});

afterEach(() => {
  cleanup();
  localStorage.clear();
});

describe('TrueNAS protection freshness model', () => {
  it('isolates DR clones sharing a hostname by connectionId', () => {
    const stalePrimary = makeSystem({
      id: 'truenas:agent:system:conn-primary',
      name: 'truenas',
      displayName: 'truenas-primary',
      platformId: 'conn-primary',
      agent: { agentId: 'conn-primary', hostname: 'truenas' },
      truenas: { hostname: 'truenas' },
      sourceStatus: {
        truenas: { status: 'error', error: 'websocket read timeout' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '18m' }],
      },
    });
    const healthyDr = makeSystem({
      id: 'truenas:agent:system:conn-dr',
      name: 'truenas',
      displayName: 'truenas-dr',
      platformId: 'conn-dr',
      agent: { agentId: 'conn-dr', hostname: 'truenas' },
      truenas: { hostname: 'truenas' },
      sourceStatus: {
        truenas: { status: 'online' },
      },
    });

    const primarySnap = makePoint({
      id: 'snap-primary',
      kind: 'snapshot',
      mode: 'snapshot',
      details: { connectionId: 'conn-primary', hostname: 'truenas', dataset: 'tank/apps' },
    });
    const drSnap = makePoint({
      id: 'snap-dr',
      kind: 'snapshot',
      mode: 'snapshot',
      details: { connectionId: 'conn-dr', hostname: 'truenas', dataset: 'vault/apps' },
    });
    const unknownConnSnap = makePoint({
      id: 'snap-unknown',
      kind: 'snapshot',
      mode: 'snapshot',
      details: { connectionId: 'conn-other', hostname: 'truenas', dataset: 'other/apps' },
    });

    const primaryNotice = getTrueNASProtectionStaleNotice(primarySnap, [stalePrimary, healthyDr]);
    expect(primaryNotice).toEqual(
      expect.objectContaining({
        badge: 'Collection error',
        kind: 'collection-error',
        systemName: 'truenas-primary',
        age: '18m',
        detail: 'TrueNAS collection error: websocket read timeout (last report 18m ago)',
      }),
    );
    expect(getTrueNASProtectionStaleNotice(drSnap, [stalePrimary, healthyDr])).toBeNull();
    expect(getTrueNASProtectionStaleNotice(unknownConnSnap, [stalePrimary, healthyDr])).toBeNull();
  });

  it('does not treat a live degraded ZFS pool as stale when TrueNAS polling is healthy', () => {
    const degradedLiveSystem = makeSystem({
      id: 'truenas:agent:system:conn-live',
      name: 'nas-live',
      status: 'degraded',
      agent: { agentId: 'conn-live', hostname: 'nas-live' },
      truenas: { hostname: 'nas-live' },
      sourceStatus: { truenas: { status: 'online' } },
    });
    const snap = makePoint({
      id: 'snap-live',
      kind: 'snapshot',
      mode: 'snapshot',
      details: { connectionId: 'conn-live', hostname: 'nas-live', dataset: 'tank/media' },
    });

    expect(getTrueNASProtectionStaleNotice(snap, [degradedLiveSystem])).toBeNull();
  });

  it('ignores unrelated stale agents and quiet pending TrueNAS systems without borrowing unrelated ages', () => {
    const hybridAgentStale = makeSystem({
      id: 'truenas:agent:system:conn-hybrid',
      name: 'nas-hybrid',
      platformId: 'conn-hybrid',
      agent: { agentId: 'conn-hybrid', hostname: 'nas-hybrid' },
      truenas: { hostname: 'nas-hybrid' },
      sourceStatus: {
        truenas: { status: 'online', lastSeen: '2026-12-21T15:54:45Z' },
        agent: { status: 'stale', lastSeen: '2026-12-21T15:36:00Z' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
    });
    const pendingSystem = makeSystem({
      id: 'truenas:agent:system:conn-pending',
      name: 'nas-pending',
      platformId: 'conn-pending',
      agent: { agentId: 'conn-pending', hostname: 'nas-pending' },
      truenas: { hostname: 'nas-pending' },
      sourceStatus: { truenas: { status: 'pending' } },
    });
    const authErrWithStaleAgent = makeSystem({
      id: 'truenas:agent:system:conn-auth',
      name: 'nas-auth',
      platformId: 'conn-auth',
      agent: { agentId: 'conn-auth', hostname: 'nas-auth' },
      truenas: { hostname: 'nas-auth' },
      sourceStatus: {
        truenas: {
          status: 'unauthorized',
          lastSeen: '0001-01-01T00:00:00Z',
          error: 'API key unauthorized',
        },
        agent: { status: 'stale', lastSeen: '2026-12-21T15:12:00Z' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '43m' }],
      },
    });

    const systems = [hybridAgentStale, pendingSystem, authErrWithStaleAgent];
    const hybridSnap = makePoint({
      id: 'snap-hybrid',
      kind: 'snapshot',
      mode: 'snapshot',
      details: { connectionId: 'conn-hybrid', hostname: 'nas-hybrid', dataset: 'tank/live' },
    });
    const pendingSnap = makePoint({
      id: 'snap-pending',
      kind: 'snapshot',
      mode: 'snapshot',
      details: { connectionId: 'conn-pending', hostname: 'nas-pending', dataset: 'tank/init' },
    });
    const authSnap = makePoint({
      id: 'snap-auth',
      kind: 'snapshot',
      mode: 'snapshot',
      details: { connectionId: 'conn-auth', hostname: 'nas-auth', dataset: 'tank/auth' },
    });

    expect(getTrueNASProtectionStaleNotice(hybridSnap, systems)).toBeNull();
    expect(getTrueNASProtectionStaleNotice(pendingSnap, systems)).toBeNull();
    expect(getTrueNASProtectionStaleNotice(authSnap, systems)).toEqual(
      expect.objectContaining({
        badge: 'Collection error',
        kind: 'collection-error',
        detail: 'TrueNAS collection error: API key unauthorized',
      }),
    );
    expect(getTrueNASProtectionStaleNotice(authSnap, systems)?.age).toBeUndefined();
  });

  it('detects backend telemetry_stale and offline systems even when sourceStatus is absent', () => {
    const telemetryStale = makeSystem({
      id: 'agent:nas-telemetry',
      name: 'nas-telemetry',
      truenas: { hostname: 'nas-telemetry' },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '24m' }],
      },
    });
    const offlineSystem = makeSystem({
      id: 'agent:nas-offline',
      name: 'nas-offline',
      status: 'offline',
      truenas: { hostname: 'nas-offline' },
    });

    const telemetryPoint = makePoint({
      id: 'pt-telemetry',
      kind: 'snapshot',
      mode: 'snapshot',
      display: { nodeHostLabel: 'nas-telemetry', itemLabel: 'tank/db' },
    });
    const offlinePoint = makePoint({
      id: 'pt-offline',
      kind: 'snapshot',
      mode: 'snapshot',
      details: { hostname: 'nas-offline', dataset: 'tank/backups' },
    });

    expect(
      getTrueNASProtectionStaleNotice(telemetryPoint, [telemetryStale, offlineSystem]),
    ).toEqual(
      expect.objectContaining({
        badge: 'Stale data',
        kind: 'stale',
        systemName: 'nas-telemetry',
        age: '24m',
        detail: 'No TrueNAS report from nas-telemetry for 24m',
      }),
    );
    expect(getTrueNASProtectionStaleNotice(offlinePoint, [telemetryStale, offlineSystem])).toEqual(
      expect.objectContaining({
        badge: 'Stale data',
        systemName: 'nas-offline',
        detail: 'TrueNAS system nas-offline is offline in Pulse',
      }),
    );
  });

  it('excludes stale success/running from Healthy/Running and ranks stale first', () => {
    const staleNas = makeSystem({
      id: 'truenas:agent:system:conn-stale',
      name: 'nas-east',
      agent: { agentId: 'conn-stale', hostname: 'nas-east' },
      truenas: { hostname: 'nas-east' },
      sourceStatus: { truenas: { status: 'error', error: 'dial tcp timeout' } },
    });
    const freshNas = makeSystem({
      id: 'truenas:agent:system:conn-fresh',
      name: 'nas-west',
      agent: { agentId: 'conn-fresh', hostname: 'nas-west' },
      truenas: { hostname: 'nas-west' },
      sourceStatus: { truenas: { status: 'online' } },
    });

    const freshOk = makePoint({
      id: 'fresh-ok',
      kind: 'snapshot',
      mode: 'snapshot',
      completedAt: '2026-11-27T13:00:00Z',
      details: { connectionId: 'conn-fresh', hostname: 'nas-west', dataset: 'west/ok' },
    });
    const staleOk = makePoint({
      id: 'stale-ok',
      kind: 'snapshot',
      mode: 'snapshot',
      completedAt: '2026-11-27T11:00:00Z',
      details: { connectionId: 'conn-stale', hostname: 'nas-east', dataset: 'east/ok' },
    });
    const staleRunning = makePoint({
      id: 'stale-running',
      kind: 'backup',
      mode: 'remote',
      outcome: 'running',
      startedAt: '2026-11-27T10:30:00Z',
      completedAt: undefined,
      details: { connectionId: 'conn-stale', hostname: 'nas-east', taskName: 'rep-east' },
    });
    const staleFailed = makePoint({
      id: 'stale-failed',
      kind: 'backup',
      mode: 'remote',
      outcome: 'failed',
      completedAt: '2026-11-27T10:00:00Z',
      details: { connectionId: 'conn-stale', hostname: 'nas-east', taskName: 'rep-fail' },
    });

    const points = [freshOk, staleOk, staleRunning, staleFailed];
    const staleMap = buildTrueNASProtectionStaleNoticeMap(points, [staleNas, freshNas]);
    const posture = buildTrueNASProtectionPosture(points, staleMap);

    expect(posture).toEqual({
      healthy: 1,
      stale: 3,
      warning: 0,
      failed: 1,
      running: 0,
      unknown: 0,
      attention: 3,
    });

    const sorted = sortTrueNASProtectionPoints(points, staleMap);
    expect(sorted.map((p) => p.id)).toEqual([
      'stale-failed',
      'stale-ok',
      'stale-running',
      'fresh-ok',
    ]);

    expect(filterTrueNASProtectionPoints(points, '', 'success', staleMap).map((p) => p.id)).toEqual(
      ['fresh-ok'],
    );
    expect(filterTrueNASProtectionPoints(points, '', 'running', staleMap)).toEqual([]);
    expect(filterTrueNASProtectionPoints(points, '', 'stale', staleMap).map((p) => p.id)).toEqual([
      'stale-ok',
      'stale-running',
      'stale-failed',
    ]);
    expect(
      filterTrueNASProtectionPoints(points, '', 'attention', staleMap).map((p) => p.id),
    ).toEqual(['stale-ok', 'stale-running', 'stale-failed']);
    expect(filterTrueNASProtectionPoints(points, '', 'failed', staleMap).map((p) => p.id)).toEqual([
      'stale-failed',
    ]);
    expect(
      filterTrueNASProtectionPoints(points, 'dial tcp timeout', 'all', staleMap).map((p) => p.id),
    ).toEqual(['stale-ok', 'stale-running', 'stale-failed']);
  });
});

describe('TrueNASProtectionTable stale-reading UI', () => {
  it('surfaces stale events truthfully and clears them on live recovery', async () => {
    const staleNas = makeSystem({
      id: 'truenas:agent:system:conn-east',
      name: 'nas-east',
      displayName: 'nas-east',
      agent: { agentId: 'conn-east', hostname: 'nas-east' },
      truenas: { hostname: 'nas-east' },
      sourceStatus: { truenas: { status: 'error', error: 'API connection refused' } },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '14m' }],
      },
    });
    const freshNas = makeSystem({
      id: 'truenas:agent:system:conn-west',
      name: 'nas-west',
      displayName: 'nas-west',
      agent: { agentId: 'conn-west', hostname: 'nas-west' },
      truenas: { hostname: 'nas-west' },
      sourceStatus: { truenas: { status: 'online' } },
    });

    const points: RecoveryPoint[] = [
      makePoint({
        id: 'snap-east-ok',
        kind: 'snapshot',
        mode: 'snapshot',
        outcome: 'success',
        display: { itemLabel: 'tank/billing', nodeHostLabel: 'nas-east' },
        details: {
          connectionId: 'conn-east',
          hostname: 'nas-east',
          dataset: 'tank/billing',
          snapshot: 'auto-20261127-1200',
        },
      }),
      makePoint({
        id: 'rep-east-running',
        kind: 'backup',
        mode: 'remote',
        outcome: 'running',
        completedAt: undefined,
        display: { itemLabel: 'tank/media', nodeHostLabel: 'nas-east' },
        details: {
          connectionId: 'conn-east',
          hostname: 'nas-east',
          taskName: 'replicate-media',
          lastState: 'RUNNING',
        },
      }),
      makePoint({
        id: 'rep-east-failed',
        kind: 'backup',
        mode: 'remote',
        outcome: 'failed',
        display: { itemLabel: 'tank/archive', nodeHostLabel: 'nas-east' },
        details: {
          connectionId: 'conn-east',
          hostname: 'nas-east',
          taskName: 'replicate-archive',
          lastState: 'FAILED',
        },
      }),
      makePoint({
        id: 'snap-west-ok',
        kind: 'snapshot',
        mode: 'snapshot',
        outcome: 'success',
        display: { itemLabel: 'vault/docs', nodeHostLabel: 'nas-west' },
        details: {
          connectionId: 'conn-west',
          hostname: 'nas-west',
          dataset: 'vault/docs',
          snapshot: 'auto-20261127-1205',
        },
      }),
    ];

    const [systems, setSystems] = createSignal<Resource[]>([staleNas, freshNas]);

    renderInRouter(() => (
      <TrueNASProtectionTable
        points={points}
        systems={systems()}
        emptyIcon={<span />}
        emptyTitle="No protection"
        emptyDescription="No protection"
      />
    ));

    // Filter chips: 1 fresh Healthy, 3 Stale, 3 Attention, 1 Failed, 0 Running
    expect(screen.getByRole('button', { name: 'All, 4' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Attention, 3' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Stale, 3' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Healthy, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Failed, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Running, 0' })).toBeInTheDocument();

    // Stale healthy row on a failed collection shows an amber Collection error badge
    // in Outcome, keeping the whole label on phones, and no redundant cue under Dataset
    const staleOkRow = document.querySelector('[data-truenas-protection-row="snap-east-ok"]')!;
    expect(staleOkRow).toHaveAttribute('data-truenas-protection-stale', 'true');
    const staleOkBadge = staleOkRow.querySelector('[data-truenas-protection-stale-badge="true"]');
    expect(staleOkBadge).toHaveTextContent('Collection error · 14m');
    expect(staleOkBadge).not.toHaveTextContent('Stale');
    expect(staleOkBadge?.querySelector('.platform-table-label-compact')).toHaveTextContent(
      /^Collection error$/,
    );
    expect(staleOkRow.querySelector('[data-truenas-protection-stale-cue="true"]')).toBeNull();

    // Stale failed row preserves red Failed badge AND shows amber Collection error cue under Dataset
    const staleFailedRow = document.querySelector(
      '[data-truenas-protection-row="rep-east-failed"]',
    )!;
    expect(staleFailedRow).toHaveAttribute('data-truenas-protection-stale', 'true');
    expect(
      staleFailedRow.querySelector('[data-truenas-protection-stale-cue="true"]'),
    ).toHaveTextContent('Collection error · 14m');
    expect(staleFailedRow.querySelectorAll('td')[5]).toHaveTextContent('Failed');

    // Stale running row preserves Running text without pulsing dot and shows amber Collection error cue
    const staleRunningRow = document.querySelector(
      '[data-truenas-protection-row="rep-east-running"]',
    )!;
    expect(staleRunningRow).toHaveAttribute('data-truenas-protection-stale', 'true');
    expect(
      staleRunningRow.querySelector('[data-truenas-protection-stale-cue="true"]'),
    ).toHaveTextContent('Collection error · 14m');
    expect(staleRunningRow.querySelector('.animate-pulse')).toBeNull();

    // Fresh row stays Healthy without stale cues
    const freshRow = document.querySelector('[data-truenas-protection-row="snap-west-ok"]')!;
    expect(freshRow).not.toHaveAttribute('data-truenas-protection-stale');
    expect(freshRow.querySelectorAll('td')[5]).toHaveTextContent('Healthy');

    // Open stale healthy detail drawer: shows amber InlineNotice, Status: Collection error, Last reported: Healthy
    await fireEvent.click(staleOkRow);
    const detail = within(screen.getByTestId('truenas-protection-detail'));
    const staleNotice = detail.getByTestId('truenas-protection-stale-notice');
    expect(staleNotice).toHaveTextContent('Readings from nas-east may be out of date.');
    expect(staleNotice).toHaveTextContent(
      'TrueNAS collection error: API connection refused (last report 14m ago)',
    );
    expect(detail.getByText('Status', { exact: true }).closest('tr')).toHaveTextContent(
      'Collection error · 14m',
    );
    expect(detail.getByText('Last reported', { exact: true }).closest('tr')).toHaveTextContent(
      'Healthy',
    );

    // Filter to Stale then recover live over WebSocket: Stale chip stays visible at 0 while active
    await fireEvent.click(screen.getByRole('button', { name: 'Stale, 3' }));
    expect(document.querySelectorAll('[data-truenas-protection-row]')).toHaveLength(3);

    setSystems([
      makeSystem({
        ...staleNas,
        sourceStatus: { truenas: { status: 'online' } },
        health: { verdict: 'ok', reasons: [] },
      }),
      freshNas,
    ]);

    expect(screen.getByRole('button', { name: 'Stale, 0' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Healthy, 2' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Running, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Attention, 1' })).toBeInTheDocument();

    // Switching back to All removes the Stale chip and clears the open drawer stale banner
    await fireEvent.click(screen.getByRole('button', { name: 'All, 4' }));
    expect(screen.queryByRole('button', { name: /^Stale,/ })).not.toBeInTheDocument();
    expect(screen.queryByTestId('truenas-protection-stale-notice')).not.toBeInTheDocument();
    expect(
      within(screen.getByTestId('truenas-protection-detail'))
        .getByText('Outcome', { exact: true })
        .closest('tr'),
    ).toHaveTextContent('Healthy');
  });

  it('shows a filter-aware stale banner above the table and clears it on filter narrowing or live recovery', async () => {
    const staleNas = makeSystem({
      id: 'truenas:agent:system:conn-east',
      name: 'nas-east',
      displayName: 'nas-east',
      agent: { agentId: 'conn-east', hostname: 'nas-east' },
      truenas: { hostname: 'nas-east' },
      sourceStatus: { truenas: { status: 'stale', error: 'API connection refused' } },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '14m' }],
      },
    });
    const freshNas = makeSystem({
      id: 'truenas:agent:system:conn-west',
      name: 'nas-west',
      displayName: 'nas-west',
      agent: { agentId: 'conn-west', hostname: 'nas-west' },
      truenas: { hostname: 'nas-west' },
      sourceStatus: { truenas: { status: 'online' } },
    });

    const points: RecoveryPoint[] = [
      makePoint({
        id: 'snap-east-ok',
        kind: 'snapshot',
        mode: 'snapshot',
        outcome: 'success',
        display: { itemLabel: 'tank/billing', nodeHostLabel: 'nas-east' },
        details: {
          connectionId: 'conn-east',
          hostname: 'nas-east',
          dataset: 'tank/billing',
          snapshot: 'auto-20261127-1200',
        },
      }),
      makePoint({
        id: 'rep-east-failed',
        kind: 'backup',
        mode: 'remote',
        outcome: 'failed',
        display: { itemLabel: 'tank/archive', nodeHostLabel: 'nas-east' },
        details: {
          connectionId: 'conn-east',
          hostname: 'nas-east',
          taskName: 'replicate-archive',
          lastState: 'FAILED',
        },
      }),
      makePoint({
        id: 'snap-west-ok',
        kind: 'snapshot',
        mode: 'snapshot',
        outcome: 'success',
        display: { itemLabel: 'vault/docs', nodeHostLabel: 'nas-west' },
        details: {
          connectionId: 'conn-west',
          hostname: 'nas-west',
          dataset: 'vault/docs',
          snapshot: 'auto-20261127-1205',
        },
      }),
    ];

    const [systems, setSystems] = createSignal<Resource[]>([staleNas, freshNas]);

    renderInRouter(() => (
      <TrueNASProtectionTable
        points={points}
        systems={systems()}
        emptyIcon={<span />}
        emptyTitle="No protection"
        emptyDescription="No protection"
      />
    ));

    // All view includes stale rows -> banner is visible with role="status"
    const banner = screen.getByTestId('truenas-protection-stale-banner');
    expect(banner).toHaveAttribute('role', 'status');
    expect(banner).toHaveTextContent('Some TrueNAS protection readings are stale.');
    expect(banner).toHaveTextContent(
      'Affected snapshot and replication outcomes reflect the last successful TrueNAS poll. Newer runs or failures may be missing.',
    );

    // Narrowing to Healthy (current-only) hides the banner
    await fireEvent.click(screen.getByRole('button', { name: 'Healthy, 1' }));
    expect(screen.queryByTestId('truenas-protection-stale-banner')).toBeNull();

    // Switching to Stale or Failed restores the banner
    await fireEvent.click(screen.getByRole('button', { name: 'Stale, 2' }));
    expect(screen.getByTestId('truenas-protection-stale-banner')).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: 'Failed, 1' }));
    expect(screen.getByTestId('truenas-protection-stale-banner')).toBeInTheDocument();

    // Returning to All and narrowing search to the fresh system hides the banner
    await fireEvent.click(screen.getByRole('button', { name: 'All, 3' }));
    expect(screen.getByTestId('truenas-protection-stale-banner')).toBeInTheDocument();

    const searchInput = screen.getByPlaceholderText('Search snapshots or replication');
    await fireEvent.input(searchInput, { target: { value: 'vault/docs' } });
    expect(screen.queryByTestId('truenas-protection-stale-banner')).toBeNull();

    // Searching with no matches also hides the banner
    await fireEvent.input(searchInput, { target: { value: 'nonexistent-dataset' } });
    expect(screen.queryByTestId('truenas-protection-stale-banner')).toBeNull();

    // Clearing search restores the banner; live recovery clears it without reload
    await fireEvent.input(searchInput, { target: { value: '' } });
    expect(screen.getByTestId('truenas-protection-stale-banner')).toBeInTheDocument();

    setSystems([
      makeSystem({
        ...staleNas,
        sourceStatus: { truenas: { status: 'online' } },
        health: { verdict: 'ok', reasons: [] },
      }),
      freshNas,
    ]);
    expect(screen.queryByTestId('truenas-protection-stale-banner')).toBeNull();
  });

  it('omits the table stale banner when all systems are current and preserves refresh error coexistence', () => {
    const freshNas = makeSystem({
      id: 'truenas:agent:system:conn-west',
      name: 'nas-west',
      displayName: 'nas-west',
      agent: { agentId: 'conn-west', hostname: 'nas-west' },
      truenas: { hostname: 'nas-west' },
      sourceStatus: { truenas: { status: 'online' } },
    });
    const staleNas = makeSystem({
      id: 'truenas:agent:system:conn-east',
      name: 'nas-east',
      displayName: 'nas-east',
      agent: { agentId: 'conn-east', hostname: 'nas-east' },
      truenas: { hostname: 'nas-east' },
      sourceStatus: { truenas: { status: 'stale' } },
    });

    const points: RecoveryPoint[] = [
      makePoint({
        id: 'snap-west-ok',
        kind: 'snapshot',
        mode: 'snapshot',
        outcome: 'success',
        display: { itemLabel: 'vault/docs', nodeHostLabel: 'nas-west' },
        details: { connectionId: 'conn-west', hostname: 'nas-west', dataset: 'vault/docs' },
      }),
      makePoint({
        id: 'snap-east-ok',
        kind: 'snapshot',
        mode: 'snapshot',
        outcome: 'success',
        display: { itemLabel: 'tank/billing', nodeHostLabel: 'nas-east' },
        details: { connectionId: 'conn-east', hostname: 'nas-east', dataset: 'tank/billing' },
      }),
    ];

    const [systems, setSystems] = createSignal<Resource[]>([
      freshNas,
      makeSystem({ ...staleNas, sourceStatus: { truenas: { status: 'online' } } }),
    ]);
    const [error, setError] = createSignal<Error | undefined>(undefined);

    renderInRouter(() => (
      <TrueNASProtectionTable
        points={points}
        systems={systems()}
        error={error()}
        emptyIcon={<span />}
        emptyTitle="No protection"
        emptyDescription="No protection"
      />
    ));

    expect(screen.queryByTestId('truenas-protection-stale-banner')).toBeNull();
    expect(screen.queryByRole('alert', { name: 'Protection refresh failed' })).toBeNull();

    // Both refresh failure and stale TrueNAS source render together without suppressing either
    setSystems([freshNas, staleNas]);
    setError(new Error('503 Service Unavailable'));

    expect(screen.getByRole('alert', { name: 'Protection refresh failed' })).toBeInTheDocument();
    expect(screen.getByTestId('truenas-protection-stale-banner')).toBeInTheDocument();
  });

  it('names up to three stale TrueNAS systems longest silence first, ignores online agent lastSeen and zero-time, deduplicates rows per system, and reacts to filters', async () => {
    const fixedNowMs = Date.parse('2026-12-05T08:00:00Z');
    vi.useFakeTimers();
    vi.setSystemTime(fixedNowMs);
    try {
      const nasEast = makeSystem({
        id: 'truenas:agent:system:conn-east',
        name: 'nas-east',
        displayName: 'nas-east',
        agent: { agentId: 'conn-east', hostname: 'nas-east' },
        truenas: { hostname: 'nas-east' },
        lastSeen: fixedNowMs - 10_000,
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-05T06:00:00Z' },
          agent: { status: 'online', lastSeen: '2026-12-05T07:59:50Z' },
        },
      });
      const nasCore = makeSystem({
        id: 'truenas:agent:system:conn-core',
        name: 'nas-core',
        displayName: 'nas-core',
        agent: { agentId: 'conn-core', hostname: 'nas-core' },
        truenas: { hostname: 'nas-core' },
        sourceStatus: {
          truenas: { status: 'error', error: 'dial timeout', lastSeen: '2026-12-05T07:15:00Z' },
        },
      });
      const nasLab = makeSystem({
        id: 'truenas:agent:system:conn-lab',
        name: 'nas-lab',
        displayName: 'nas-lab',
        agent: { agentId: 'conn-lab', hostname: 'nas-lab' },
        truenas: { hostname: 'nas-lab' },
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-05T07:42:00Z' },
        },
      });
      const nasVault = makeSystem({
        id: 'truenas:agent:system:conn-vault',
        name: 'nas-vault',
        displayName: 'nas-vault',
        agent: { agentId: 'conn-vault', hostname: 'nas-vault' },
        truenas: { hostname: 'nas-vault' },
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '31m' }],
        },
      });
      const nasEdge = makeSystem({
        id: 'truenas:agent:system:conn-edge',
        name: 'nas-edge',
        displayName: 'nas-edge',
        agent: { agentId: 'conn-edge', hostname: 'nas-edge' },
        truenas: { hostname: 'nas-edge' },
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-05T07:50:00Z' },
        },
      });
      const nasFresh = makeSystem({
        id: 'truenas:agent:system:conn-fresh',
        name: 'nas-fresh',
        displayName: 'nas-fresh',
        agent: { agentId: 'conn-fresh', hostname: 'nas-fresh' },
        truenas: { hostname: 'nas-fresh' },
        sourceStatus: {
          truenas: { status: 'online', lastSeen: '2026-12-05T07:59:50Z' },
        },
      });

      const points: RecoveryPoint[] = [
        makePoint({
          id: 'snap-east-1',
          kind: 'snapshot',
          mode: 'snapshot',
          outcome: 'success',
          display: { itemLabel: 'tank/billing', nodeHostLabel: 'nas-east' },
          details: { connectionId: 'conn-east', hostname: 'nas-east', dataset: 'tank/billing' },
        }),
        makePoint({
          id: 'rep-east-2',
          kind: 'backup',
          mode: 'remote',
          outcome: 'failed',
          display: { itemLabel: 'tank/archive', nodeHostLabel: 'nas-east' },
          details: { connectionId: 'conn-east', hostname: 'nas-east', taskName: 'rep-east' },
        }),
        makePoint({
          id: 'snap-core-1',
          kind: 'snapshot',
          mode: 'snapshot',
          outcome: 'success',
          display: { itemLabel: 'core/apps', nodeHostLabel: 'nas-core' },
          details: { connectionId: 'conn-core', hostname: 'nas-core', dataset: 'core/apps' },
        }),
        makePoint({
          id: 'snap-lab-1',
          kind: 'snapshot',
          mode: 'snapshot',
          outcome: 'success',
          display: { itemLabel: 'lab/vms', nodeHostLabel: 'nas-lab' },
          details: { connectionId: 'conn-lab', hostname: 'nas-lab', dataset: 'lab/vms' },
        }),
        makePoint({
          id: 'snap-vault-1',
          kind: 'snapshot',
          mode: 'snapshot',
          outcome: 'success',
          display: { itemLabel: 'vault/cold', nodeHostLabel: 'nas-vault' },
          details: { connectionId: 'conn-vault', hostname: 'nas-vault', dataset: 'vault/cold' },
        }),
        makePoint({
          id: 'snap-edge-1',
          kind: 'snapshot',
          mode: 'snapshot',
          outcome: 'success',
          display: { itemLabel: 'edge/media', nodeHostLabel: 'nas-edge' },
          details: { connectionId: 'conn-edge', hostname: 'nas-edge', dataset: 'edge/media' },
        }),
        makePoint({
          id: 'snap-fresh-1',
          kind: 'snapshot',
          mode: 'snapshot',
          outcome: 'success',
          display: { itemLabel: 'fresh/docs', nodeHostLabel: 'nas-fresh' },
          details: { connectionId: 'conn-fresh', hostname: 'nas-fresh', dataset: 'fresh/docs' },
        }),
      ];

      renderInRouter(() => (
        <TrueNASProtectionTable
          points={points}
          systems={[nasEast, nasCore, nasLab, nasVault, nasEdge, nasFresh]}
          emptyIcon={<span />}
          emptyTitle="No protection"
          emptyDescription="No protection"
        />
      ));

      const collectionBanner = screen.getByTestId('truenas-protection-collection-banner');
      expect(collectionBanner).toHaveAttribute('role', 'status');
      expect(collectionBanner).toHaveTextContent('Some TrueNAS protection collections failed.');
      const collectionDetail = screen.getByTestId('truenas-protection-collection-banner-detail');
      expect(collectionDetail).toHaveAttribute('aria-live', 'off');
      expect(collectionDetail).toHaveTextContent('Last TrueNAS reading: nas-core 45 mins ago.');

      const detail = screen.getByTestId('truenas-protection-stale-banner-detail');
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent(
        'Last TrueNAS reading: nas-east 2 hours ago, nas-vault (no report for 31m), nas-lab 18 mins ago and 1 more system.',
      );

      // Searching for vault/cold narrows the detail line and exercises Go zero-time fallback.
      const searchInput = screen.getByPlaceholderText('Search snapshots or replication');
      await fireEvent.input(searchInput, { target: { value: 'vault/cold' } });
      expect(screen.queryByTestId('truenas-protection-collection-banner')).toBeNull();
      expect(screen.getByTestId('truenas-protection-stale-banner-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-vault (no report for 31m).',
      );

      // Searching for core/apps isolates the collection-failed banner.
      await fireEvent.input(searchInput, { target: { value: 'core/apps' } });
      expect(screen.queryByTestId('truenas-protection-stale-banner')).toBeNull();
      expect(screen.getByTestId('truenas-protection-collection-banner-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-core 45 mins ago.',
      );

      // Narrowing to fresh/docs hides both banners.
      await fireEvent.input(searchInput, { target: { value: 'fresh/docs' } });
      expect(screen.queryByTestId('truenas-protection-stale-banner')).toBeNull();
      expect(screen.queryByTestId('truenas-protection-collection-banner')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('ticks stale protection badges, Failed+Stale cues, and open drawer notices live with aria-live="off"', async () => {
    const baseNow = Date.UTC(2026, 11, 6, 12, 0, 0);
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: baseNow });
    try {
      const staleNas = makeSystem({
        id: 'truenas:agent:system:conn-tick',
        name: 'nas-tick',
        displayName: 'nas-tick',
        agent: { agentId: 'conn-tick', hostname: 'nas-tick' },
        truenas: { hostname: 'nas-tick' },
        lastSeen: baseNow - 5 * 1000,
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(baseNow - 5 * 1000).toISOString() },
          truenas: {
            status: 'error',
            error: 'API connection refused',
            lastSeen: new Date(baseNow - 25 * 60 * 1000).toISOString(),
          },
        },
      });
      const okPoint = makePoint({
        id: 'snap-tick-ok',
        kind: 'snapshot',
        mode: 'snapshot',
        outcome: 'success',
        display: { itemLabel: 'tank/apps', nodeHostLabel: 'nas-tick' },
        details: { connectionId: 'conn-tick', hostname: 'nas-tick', dataset: 'tank/apps' },
      });
      const failedPoint = makePoint({
        id: 'rep-tick-failed',
        kind: 'backup',
        mode: 'remote',
        outcome: 'failed',
        display: { itemLabel: 'tank/archive', nodeHostLabel: 'nas-tick' },
        details: { connectionId: 'conn-tick', hostname: 'nas-tick', taskName: 'rep-archive' },
      });

      renderInRouter(() => (
        <TrueNASProtectionTable
          points={[okPoint, failedPoint]}
          systems={[staleNas]}
          emptyIcon={<span />}
          emptyTitle="No protection"
          emptyDescription="No protection"
        />
      ));

      const okRow = document.querySelector('[data-truenas-protection-row="snap-tick-ok"]')!;
      const failedRow = document.querySelector('[data-truenas-protection-row="rep-tick-failed"]')!;
      expect(okRow.querySelector('[data-truenas-protection-stale-badge="true"]')).toHaveTextContent(
        'Collection error · 25m',
      );
      expect(
        failedRow.querySelector('[data-truenas-protection-stale-cue="true"]'),
      ).toHaveTextContent('Collection error · 25m');

      await fireEvent.click(okRow);
      const detail = within(screen.getByTestId('truenas-protection-detail'));
      const drawerNotice = detail.getByTestId('truenas-protection-stale-notice');
      expect(drawerNotice).toHaveTextContent(
        'TrueNAS collection error: API connection refused (last report 25m ago).',
      );
      expect(drawerNotice.querySelector('p[aria-live="off"]')).toHaveTextContent(
        'TrueNAS collection error: API connection refused (last report 25m ago).',
      );
      expect(detail.getByText('Status', { exact: true }).closest('tr')).toHaveTextContent(
        'Collection error · 25m',
      );

      vi.advanceTimersByTime(60 * 1000);

      expect(okRow.querySelector('[data-truenas-protection-stale-badge="true"]')).toHaveTextContent(
        'Collection error · 26m',
      );
      expect(
        failedRow.querySelector('[data-truenas-protection-stale-cue="true"]'),
      ).toHaveTextContent('Collection error · 26m');
      expect(drawerNotice.querySelector('p[aria-live="off"]')).toHaveTextContent(
        'TrueNAS collection error: API connection refused (last report 26m ago).',
      );
      expect(detail.getByText('Status', { exact: true }).closest('tr')).toHaveTextContent(
        'Collection error · 26m',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('separates collection-failed and stale protection banners with namesake disambiguation and independent live recovery', async () => {
    const fixedNowMs = Date.parse('2026-12-10T10:00:00Z');
    vi.useFakeTimers();
    vi.setSystemTime(fixedNowMs);
    try {
      const nasEast = makeSystem({
        id: 'truenas:agent:system:conn-east',
        name: 'nas-01',
        displayName: 'nas-01',
        platformId: 'site-east',
        agent: { agentId: 'conn-east', hostname: 'nas-01' },
        truenas: { hostname: 'nas-01' },
        sourceStatus: {
          truenas: { status: 'unauthorized', lastSeen: '2026-12-10T07:00:00Z' },
        },
      });
      const nasWest = makeSystem({
        id: 'truenas:agent:system:conn-west',
        name: 'nas-01',
        displayName: 'nas-01',
        platformId: 'site-west',
        agent: { agentId: 'conn-west', hostname: 'nas-01' },
        truenas: { hostname: 'nas-01' },
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-10T09:15:00Z' },
        },
      });
      const nasFresh = makeSystem({
        id: 'truenas:agent:system:conn-live',
        name: 'nas-live',
        displayName: 'nas-live',
        platformId: 'site-live',
        agent: { agentId: 'conn-live', hostname: 'nas-live' },
        truenas: { hostname: 'nas-live' },
        sourceStatus: {
          truenas: { status: 'online', lastSeen: '2026-12-10T09:59:50Z' },
        },
      });

      const points: RecoveryPoint[] = [
        makePoint({
          id: 'snap-east',
          kind: 'snapshot',
          mode: 'snapshot',
          outcome: 'success',
          display: { itemLabel: 'tank/billing', nodeHostLabel: 'nas-01' },
          details: { connectionId: 'conn-east', hostname: 'nas-01', dataset: 'tank/billing' },
        }),
        makePoint({
          id: 'rep-west',
          kind: 'backup',
          mode: 'remote',
          outcome: 'failed',
          display: { itemLabel: 'vault/archive', nodeHostLabel: 'nas-01' },
          details: { connectionId: 'conn-west', hostname: 'nas-01', taskName: 'rep-archive' },
        }),
        makePoint({
          id: 'snap-live',
          kind: 'snapshot',
          mode: 'snapshot',
          outcome: 'success',
          display: { itemLabel: 'live/docs', nodeHostLabel: 'nas-live' },
          details: { connectionId: 'conn-live', hostname: 'nas-live', dataset: 'live/docs' },
        }),
      ];

      const [systems, setSystems] = createSignal<Resource[]>([nasEast, nasWest, nasFresh]);

      renderInRouter(() => (
        <TrueNASProtectionTable
          points={points}
          systems={systems()}
          emptyIcon={<span />}
          emptyTitle="No protection"
          emptyDescription="No protection"
        />
      ));

      expect(screen.getByTestId('truenas-protection-collection-banner')).toHaveTextContent(
        'Some TrueNAS protection collections failed.',
      );
      expect(screen.getByTestId('truenas-protection-collection-banner-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-01 (site-east) 3 hours ago.',
      );
      expect(screen.getByTestId('truenas-protection-stale-banner')).toHaveTextContent(
        'Some TrueNAS protection readings are stale.',
      );
      expect(screen.getByTestId('truenas-protection-stale-banner-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-01 (site-west) 45 mins ago.',
      );

      // Clicking Failed shows only rep-west (stale), hiding the collection-failed banner.
      await fireEvent.click(screen.getByRole('button', { name: 'Failed, 1' }));
      expect(screen.queryByTestId('truenas-protection-collection-banner')).toBeNull();
      expect(screen.getByTestId('truenas-protection-stale-banner-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-01 45 mins ago.',
      );

      // Returning to All restores both banners; recovering site-east clears only the collection-failed banner.
      await fireEvent.click(screen.getByRole('button', { name: 'All, 3' }));
      expect(screen.getByTestId('truenas-protection-collection-banner')).toBeInTheDocument();
      setSystems([
        { ...nasEast, sourceStatus: { truenas: { status: 'online' } } },
        nasWest,
        nasFresh,
      ]);
      expect(screen.queryByTestId('truenas-protection-collection-banner')).toBeNull();
      expect(screen.getByTestId('truenas-protection-stale-banner-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-01 45 mins ago.',
      );

      // Recovering site-west clears the stale banner as well.
      setSystems([
        { ...nasEast, sourceStatus: { truenas: { status: 'online' } } },
        { ...nasWest, sourceStatus: { truenas: { status: 'online' } } },
        nasFresh,
      ]);
      expect(screen.queryByTestId('truenas-protection-stale-banner')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('dims retained Completed and Size values on stale TrueNAS protection rows and clears on recovery', () => {
    const staleNas = makeSystem({
      id: 'truenas:agent:system:conn-east',
      name: 'nas-east',
      displayName: 'nas-east',
      agent: { agentId: 'conn-east', hostname: 'nas-east' },
      truenas: { hostname: 'nas-east' },
      sourceStatus: {
        truenas: {
          status: 'error',
          error: 'API timeout',
          lastSeen: '2026-11-27T11:40:00Z',
        },
      },
    });
    const freshNas = makeSystem({
      id: 'truenas:agent:system:conn-west',
      name: 'nas-west',
      displayName: 'nas-west',
      agent: { agentId: 'conn-west', hostname: 'nas-west' },
      truenas: { hostname: 'nas-west' },
      sourceStatus: { truenas: { status: 'online' } },
    });
    const points: RecoveryPoint[] = [
      makePoint({
        id: 'snap-stale',
        kind: 'snapshot',
        mode: 'snapshot',
        outcome: 'success',
        sizeBytes: 4 * 1024 ** 3,
        completedAt: '2026-11-27T11:30:00Z',
        display: { itemLabel: 'tank/billing', nodeHostLabel: 'nas-east' },
        details: { connectionId: 'conn-east', hostname: 'nas-east', dataset: 'tank/billing' },
      }),
      makePoint({
        id: 'snap-live',
        kind: 'snapshot',
        mode: 'snapshot',
        outcome: 'success',
        sizeBytes: 2 * 1024 ** 3,
        completedAt: '2026-11-27T11:55:00Z',
        display: { itemLabel: 'vault/docs', nodeHostLabel: 'nas-west' },
        details: { connectionId: 'conn-west', hostname: 'nas-west', dataset: 'vault/docs' },
      }),
    ];

    const [systems, setSystems] = createSignal<Resource[]>([staleNas, freshNas]);
    renderInRouter(() => (
      <TrueNASProtectionTable
        points={points}
        systems={systems()}
        emptyIcon={<span />}
        emptyTitle="No protection"
        emptyDescription="No protection"
      />
    ));

    const staleRow = document.querySelector(
      '[data-truenas-protection-row="snap-stale"]',
    ) as HTMLElement;
    expect(staleRow).toHaveAttribute('data-truenas-protection-stale', 'true');
    const staleCompleted = staleRow.querySelector('[data-completed-reading="last-known"]');
    expect(staleCompleted).toHaveClass('opacity-50');
    expect(staleCompleted).toHaveTextContent(', last known');
    const staleSize = staleRow.querySelector('[data-size-reading="last-known"]');
    expect(staleSize).toHaveClass('opacity-50');
    expect(staleSize).toHaveTextContent(', last known');

    const liveRow = document.querySelector(
      '[data-truenas-protection-row="snap-live"]',
    ) as HTMLElement;
    expect(liveRow).not.toHaveAttribute('data-truenas-protection-stale');
    expect(liveRow.querySelector('[data-completed-reading="last-known"]')).toBeNull();
    expect(liveRow.querySelector('[data-size-reading="last-known"]')).toBeNull();

    setSystems([{ ...staleNas, sourceStatus: { truenas: { status: 'online' } } }, freshNas]);
    expect(staleRow.querySelector('[data-completed-reading="last-known"]')).toBeNull();
    expect(staleRow.querySelector('[data-size-reading="last-known"]')).toBeNull();
  });
});
