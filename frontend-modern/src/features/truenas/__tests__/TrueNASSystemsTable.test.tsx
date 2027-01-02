import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/components/Workloads/StackedMemoryBar', () => ({
  StackedMemoryBar: (props: { detailsLabel?: string }) => (
    <div data-testid="stacked-memory-bar" data-details-label={props.detailsLabel} />
  ),
}));

vi.mock('@/components/shared/responsive', () => ({
  ResponsiveMetricCell: () => <div data-testid="responsive-metric-cell" />,
}));

const activeAlertsRef = vi.hoisted(() => ({ current: {} as Record<string, unknown> }));
const getMetricThresholdsMock = vi.hoisted(() =>
  vi.fn((_scope: string, _metric: string, _ids?: string | string[]) => ({
    warning: 80,
    critical: 85,
  })),
);

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: activeAlertsRef.current }),
}));
vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    detectionEnabled: () => true,
    getMetricThresholds: getMetricThresholdsMock,
  }),
}));

import { TrueNASSystemsTable } from '@/features/truenas/TrueNASSystemsTable';
import type { Resource } from '@/types/resource';
import { temperatureStore } from '@/utils/temperature';

const makeSystem = (overrides: Partial<Resource> & Pick<Resource, 'id'>): Resource =>
  ({
    type: 'agent',
    name: overrides.id,
    displayName: overrides.id,
    status: 'online',
    platformId: 'truenas-1',
    platformType: 'truenas',
    platformScopes: ['truenas'],
    sourceType: 'agent',
    sources: ['agent', 'truenas'],
    lastSeen: 1_700_000_000_000,
    cpu: { current: 12 },
    memory: { current: 40 },
    disk: { current: 55 },
    agent: { osVersion: 'TrueNAS-SCALE-24.10.2' },
    ...overrides,
  }) as Resource;

const compactLabel = (cue: Element | null | undefined) =>
  cue?.querySelector('.platform-table-label-compact')?.textContent;
const fullLabel = (cue: Element | null | undefined) =>
  cue?.querySelector('.platform-table-label-full')?.textContent;

afterEach(() => {
  cleanup();
  temperatureStore.setUnit('celsius');
  activeAlertsRef.current = {};
  getMetricThresholdsMock.mockReset();
  getMetricThresholdsMock.mockImplementation(() => ({ warning: 80, critical: 85 }));
});

describe('TrueNASSystemsTable', () => {
  it('does not count inventory it could not read as zero', () => {
    const system = makeSystem({
      id: 'nas',
      truenas: { unread: [{ kind: 'services' }, { kind: 'vms' }, { kind: 'smb-shares' }] },
    });
    render(() => (
      <TrueNASSystemsTable
        systems={[system]}
        scope={[system]}
        emptyIcon={<span />}
        emptyTitle="none"
        emptyDescription="none"
      />
    ));
    const cells = [...document.querySelectorAll('[data-truenas-system-row="nas"] > td')].map(
      (cell) => cell.textContent,
    );
    expect(cells.slice(-3)).toEqual(['—', '— VMs · 0 apps', '—']);
  });

  it('names each inspectable memory record after its own system rather than its connection', () => {
    const systems = [
      makeSystem({ id: 'nas-1', name: 'core-east' }),
      makeSystem({ id: 'nas-2', name: 'core-west' }),
    ];
    const { container } = render(() => (
      <TrueNASSystemsTable
        systems={systems}
        scope={systems}
        emptyIcon={<span />}
        emptyTitle="No systems"
        emptyDescription="No systems"
        showToolbar={false}
      />
    ));
    for (const [id, name] of [
      ['nas-1', 'core-east'],
      ['nas-2', 'core-west'],
    ]) {
      expect(
        container.querySelector(
          `[data-truenas-system-row="${id}"] [data-testid="stacked-memory-bar"]`,
        ),
      ).toHaveAttribute('data-details-label', `Memory composition for ${name}`);
    }
  });

  it('updates both the reading and compact temperature heading with the display preference', async () => {
    temperatureStore.setUnit('celsius');
    const system = makeSystem({ id: 'nas-temperature', temperature: 40 });
    const { container } = render(() => (
      <TrueNASSystemsTable
        systems={[system]}
        scope={[system]}
        emptyIcon={<span />}
        emptyTitle="No systems"
        emptyDescription="No systems"
        showToolbar={false}
      />
    ));
    const temperatureHeader = () =>
      [...container.querySelectorAll('thead th')].find((header) =>
        header.textContent?.includes('Temp'),
      );

    expect(screen.getByText('40.0°C')).toBeInTheDocument();
    expect(temperatureHeader()).toHaveTextContent('°C');
    temperatureStore.setUnit('fahrenheit');
    expect(await screen.findByText('104.0°F')).toBeInTheDocument();
    expect(temperatureHeader()).toHaveTextContent('°F');
    expect(temperatureHeader()).not.toHaveTextContent('°C');
    expect(system.temperature).toBe(40);
    temperatureStore.setUnit('celsius');
    expect(await screen.findByText('40.0°C')).toBeInTheDocument();
    expect(temperatureHeader()).toHaveTextContent('°C');
  });

  it('keeps capacity and temperature in the phone column set', () => {
    const { container } = render(() => (
      <TrueNASSystemsTable
        systems={[makeSystem({ id: 'nas-1' })]}
        scope={[makeSystem({ id: 'nas-1' })]}
        emptyIcon={<span />}
        emptyTitle="No systems"
        emptyDescription="No systems"
        showToolbar={false}
      />
    ));

    const headers = [...container.querySelectorAll('thead th')];
    expect(headers.find((header) => header.textContent?.includes('System'))).toHaveClass(
      'platform-table-mobile-w-30',
    );
    expect(headers.find((header) => header.textContent?.includes('Capacity'))).toHaveClass(
      'platform-table-mobile-w-20',
    );
    // A three-digit Fahrenheit reading and its unit must fit without cutting
    // the value; the name keeps its existing share of the phone table.
    expect(headers.find((header) => header.textContent?.includes('°C'))).toHaveClass(
      'platform-table-mobile-w-20',
    );
  });

  it('treats an impaired TrueNAS source as degraded for the row indicator and health filter', async () => {
    const healthy = makeSystem({ id: 'truenas-healthy', name: 'truenas-healthy' });
    const impaired = makeSystem({
      id: 'truenas-impaired',
      name: 'truenas-impaired',
      platformData: {
        sourceStatus: {
          truenas: { status: 'error' },
        },
      },
    });

    const { container } = render(() => (
      <TrueNASSystemsTable
        systems={[healthy, impaired]}
        scope={[healthy, impaired]}
        emptyIcon={<span />}
        emptyTitle="No systems"
        emptyDescription="No systems"
      />
    ));

    const impairedRow = container.querySelector('[data-truenas-system-row="truenas-impaired"]');
    expect(impairedRow).not.toBeNull();
    expect(impairedRow?.querySelector('[title="degraded"]')).not.toBeNull();
    // An explicit error status is a failed collection, not a quiet source.
    expect(impairedRow?.querySelector('[data-truenas-system-stale="true"]')).toHaveTextContent(
      'Collection error',
    );
    expect(
      container.querySelector(
        '[data-truenas-system-row="truenas-healthy"] [data-truenas-system-stale="true"]',
      ),
    ).toBeNull();
    expect(container.querySelector('[data-truenas-system-row="truenas-healthy"]')).not.toBeNull();

    await fireEvent.click(
      within(screen.getByRole('group', { name: 'Status' })).getByRole('button', {
        name: /^Attention, \d+$/,
      }),
    );

    expect(container.querySelector('[data-truenas-system-row="truenas-impaired"]')).not.toBeNull();
    expect(container.querySelector('[data-truenas-system-row="truenas-healthy"]')).toBeNull();
    expect(screen.getByText('1 of 2 systems')).toBeInTheDocument();
  });
  it("tints a system row for its pools' alerts, which carry the system hostname", () => {
    // TrueNAS pool, dataset, disk and app alerts are keyed on the child
    // resource and name the system in "node". The system's drawer states the
    // same pool problem through its health issue, so the row matches by
    // hostname as well as id; no producer keys a TrueNAS system's alerts on
    // its "agent:" alias.
    activeAlertsRef.current = {
      pool: {
        id: 'pool',
        type: 'truenas-pool-health',
        level: 'warning',
        resourceId: 'storage-archive',
        resourceName: 'archive',
        node: 'truenas-main',
        instance: 'TrueNAS',
        message: 'Pool archive is DEGRADED',
        value: 0,
        threshold: 0,
        startTime: '2026-10-06T10:00:00Z',
        acknowledged: false,
      },
    };

    const { container } = render(() => (
      <TrueNASSystemsTable
        systems={[makeSystem({ id: 'truenas-main' }), makeSystem({ id: 'truenas-backup' })]}
        scope={[makeSystem({ id: 'truenas-main' }), makeSystem({ id: 'truenas-backup' })]}
        emptyIcon={<span />}
        emptyTitle="No systems"
        emptyDescription="No systems"
        showToolbar={false}
      />
    ));

    const row = (id: string) => container.querySelector(`[data-truenas-system-row="${id}"]`);
    expect(row('truenas-main')).toHaveClass('bg-yellow-50');
    expect(row('truenas-backup')).not.toHaveClass('bg-yellow-50');
  });

  it('prefers top-level sourceStatus over stale platformData and preserves offline status while stale', () => {
    const staleOffline = makeSystem({
      id: 'truenas-offline-stale',
      name: 'truenas-offline-stale',
      status: 'offline',
      sourceStatus: { truenas: { status: 'error', error: 'dial tcp timeout' } },
    });
    const recovered = makeSystem({
      id: 'truenas-recovered',
      name: 'truenas-recovered',
      status: 'online',
      sourceStatus: { truenas: { status: 'online' } },
      platformData: { sourceStatus: { truenas: { status: 'stale' } } },
    });

    const { container } = render(() => (
      <TrueNASSystemsTable
        systems={[staleOffline, recovered]}
        scope={[staleOffline, recovered]}
        emptyIcon={<span />}
        emptyTitle="No systems"
        emptyDescription="No systems"
        showToolbar={false}
      />
    ));

    const offlineRow = container.querySelector('[data-truenas-system-row="truenas-offline-stale"]');
    expect(offlineRow?.querySelector('[title="offline"]')).not.toBeNull();
    const staleCue = offlineRow?.querySelector('[data-truenas-system-stale="true"]');
    expect(staleCue).toHaveTextContent('Collection error');
    expect(staleCue).not.toHaveTextContent('Stale');
    expect(staleCue).toHaveAttribute('title', 'TrueNAS collection error: dial tcp timeout');

    const recoveredRow = container.querySelector('[data-truenas-system-row="truenas-recovered"]');
    expect(recoveredRow?.querySelector('[title="online"]')).not.toBeNull();
    expect(recoveredRow?.querySelector('[data-truenas-system-stale="true"]')).toBeNull();
  });

  it('qualifies backend health-stale TrueNAS systems as degraded with report age even when sourceStatus is absent or online', async () => {
    const healthStale = makeSystem({
      id: 'truenas-health-stale',
      name: 'truenas-health-stale',
      status: 'online',
      sourceStatus: { truenas: { status: 'online' } },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
    });
    const fresh = makeSystem({
      id: 'truenas-fresh',
      name: 'truenas-fresh',
      status: 'online',
      sourceStatus: { truenas: { status: 'online' } },
    });

    const { container } = render(() => (
      <TrueNASSystemsTable
        systems={[healthStale, fresh]}
        scope={[healthStale, fresh]}
        emptyIcon={<span />}
        emptyTitle="No systems"
        emptyDescription="No systems"
      />
    ));

    const staleRow = container.querySelector('[data-truenas-system-row="truenas-health-stale"]');
    expect(staleRow?.querySelector('[title="degraded"]')).not.toBeNull();
    const staleCue = staleRow?.querySelector('[data-truenas-system-stale="true"]');
    expect(staleCue).toHaveTextContent('Stale data');
    expect(staleCue).toHaveAttribute(
      'title',
      'No TrueNAS report for 19m — showing the last values received.',
    );

    await fireEvent.click(
      within(screen.getByRole('group', { name: 'Status' })).getByRole('button', {
        name: /^Attention, 1$/,
      }),
    );
    expect(
      container.querySelector('[data-truenas-system-row="truenas-health-stale"]'),
    ).not.toBeNull();
    expect(container.querySelector('[data-truenas-system-row="truenas-fresh"]')).toBeNull();
  });

  it('abbreviates only a quiet source on phones and keeps the age in its own unclipped span', () => {
    const baseNow = Date.UTC(2026, 11, 6, 12, 0, 0);
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: baseNow });
    try {
      const at = (minutes: number) => new Date(baseNow - minutes * 60 * 1000).toISOString();
      const quiet = makeSystem({
        id: 'nas-quiet',
        sourceStatus: { truenas: { status: 'stale', lastSeen: at(45) } },
      });
      const failed = makeSystem({
        id: 'nas-failed',
        sourceStatus: {
          truenas: { status: 'unauthorized', error: 'API key rejected', lastSeen: at(180) },
        },
      });
      const { container } = render(() => (
        <TrueNASSystemsTable
          systems={[quiet, failed]}
          scope={[quiet, failed]}
          emptyIcon={<span />}
          emptyTitle="No systems"
          emptyDescription="No systems"
          showToolbar={false}
        />
      ));
      const cue = (id: string) =>
        container.querySelector(
          `[data-truenas-system-row="${id}"] [data-truenas-system-stale="true"]`,
        );

      expect(compactLabel(cue('nas-quiet'))).toBe('Stale');
      expect(fullLabel(cue('nas-quiet'))).toBe('Stale data');
      expect(cue('nas-quiet')).toHaveTextContent('Stale data · 45m');
      expect(compactLabel(cue('nas-failed'))).toBe('Collection error');
      expect(fullLabel(cue('nas-failed'))).toBe('Collection error');
      expect(cue('nas-failed')).toHaveTextContent('Collection error · 3h');

      // The age sits outside the truncating label and never truncates itself,
      // so a narrow phone name column wraps it rather than clipping it.
      for (const id of ['nas-quiet', 'nas-failed']) {
        const age = cue(id)?.querySelector('.whitespace-nowrap');
        expect(age?.textContent).toMatch(/^· \d+[mh]$/);
        expect(age).not.toHaveClass('truncate');
        expect(cue(id)).not.toHaveClass('truncate');
      }
    } finally {
      vi.useRealTimers();
    }
  });

  it('ticks stale system silence ages live from sourceStatus.truenas.lastSeen and guards Go zero-time and linked-agent lastSeen', () => {
    const baseNow = Date.UTC(2026, 11, 6, 12, 0, 0);
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: baseNow });
    try {
      const staleSystem = makeSystem({
        id: 'nas-ticking',
        name: 'nas-ticking',
        lastSeen: baseNow - 5 * 1000,
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(baseNow - 5 * 1000).toISOString() },
          truenas: {
            status: 'error',
            error: 'API timeout',
            lastSeen: new Date(baseNow - 25 * 60 * 1000).toISOString(),
          },
        },
      });
      const zeroTimeSystem = makeSystem({
        id: 'nas-zero',
        name: 'nas-zero',
        lastSeen: baseNow - 5 * 1000,
        sourceStatus: {
          truenas: {
            status: 'stale',
            lastSeen: '0001-01-01T00:00:00Z',
          },
        },
      });

      const { container } = render(() => (
        <TrueNASSystemsTable
          systems={[staleSystem, zeroTimeSystem]}
          scope={[staleSystem, zeroTimeSystem]}
          emptyIcon={<span />}
          emptyTitle="No systems"
          emptyDescription="No systems"
          showToolbar={false}
        />
      ));

      const tickingCue = container.querySelector(
        '[data-truenas-system-row="nas-ticking"] [data-truenas-system-stale="true"]',
      );
      // A failed collection keeps its whole label on phones as well as the age.
      expect(compactLabel(tickingCue)).toBe('Collection error');
      expect(fullLabel(tickingCue)).toBe('Collection error');
      expect(tickingCue).toHaveTextContent('Collection error · 25m');
      expect(tickingCue).not.toHaveTextContent('Stale');
      expect(tickingCue).toHaveAttribute(
        'title',
        'TrueNAS collection error: API timeout (last report 25m ago)',
      );

      const zeroCue = container.querySelector(
        '[data-truenas-system-row="nas-zero"] [data-truenas-system-stale="true"]',
      );
      expect(zeroCue).toHaveTextContent(/^Stale data$/);
      expect(zeroCue).toHaveAttribute('title', 'TrueNAS has not updated this recently');

      vi.advanceTimersByTime(60 * 1000);

      expect(tickingCue).toHaveTextContent('Collection error · 26m');
      expect(tickingCue).toHaveAttribute(
        'title',
        'TrueNAS collection error: API timeout (last report 26m ago)',
      );
      expect(zeroCue).toHaveTextContent(/^Stale data$/);
    } finally {
      vi.useRealTimers();
    }
  });

  it('recovers from zero-match filters via TrueNASTableFrame Reset filters and toolbar Clear filters', async () => {
    const systems = [makeSystem({ id: 'nas-01', name: 'nas-01' })];
    render(() => (
      <TrueNASSystemsTable
        systems={systems}
        scope={systems}
        emptyIcon={<span />}
        emptyTitle="No systems"
        emptyDescription="No systems"
      />
    ));

    const search = screen.getByPlaceholderText('Search TrueNAS systems');
    await fireEvent.input(search, { target: { value: 'no-such-nas-xyz' } });
    expect(screen.getByText('No systems match current filters')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
    expect(screen.getByText('nas-01')).toBeInTheDocument();
    expect((search as HTMLInputElement).value).toBe('');
  });

  it('aligns multi-source freshness attribution, quiet pending discovery, and stale-row dimming', () => {
    const now = Date.UTC(2026, 11, 21, 15, 55, 0);
    const isoAgo = (ms: number) => new Date(now - ms).toISOString();

    const hybridAgentStale = makeSystem({
      id: 'nas-agent-stale',
      name: 'nas-agent-stale',
      status: 'online',
      sourceStatus: {
        truenas: { status: 'online', lastSeen: isoAgo(15_000) },
        agent: { status: 'stale', lastSeen: isoAgo(19 * 60_000) },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
    });
    const pendingQuiet = makeSystem({
      id: 'nas-pending',
      name: 'nas-pending',
      status: 'online',
      sources: ['truenas'],
      sourceStatus: {
        truenas: { status: 'pending' },
      },
    });
    const authErrWithStaleAgent = makeSystem({
      id: 'nas-auth-err',
      name: 'nas-auth-err',
      status: 'online',
      sourceStatus: {
        truenas: {
          status: 'unauthorized',
          lastSeen: '0001-01-01T00:00:00Z',
          error: 'API key unauthorized',
        },
        agent: { status: 'stale', lastSeen: isoAgo(43 * 60_000) },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '43m' }],
      },
    });
    const staleApiOnly = makeSystem({
      id: 'nas-stale-api',
      name: 'nas-stale-api',
      status: 'online',
      sources: ['truenas'],
      sourceStatus: {
        truenas: { status: 'stale', lastSeen: isoAgo(25 * 60_000) },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '25m' }],
      },
    });
    const hybridLiveAgentErr = makeSystem({
      id: 'nas-hybrid-live-agent',
      name: 'nas-hybrid-live-agent',
      status: 'online',
      sourceStatus: {
        truenas: {
          status: 'error',
          lastSeen: isoAgo(12 * 60_000),
          error: 'websocket read timeout',
        },
        agent: { status: 'online', lastSeen: isoAgo(10_000) },
      },
    });

    const systems = [
      hybridAgentStale,
      pendingQuiet,
      authErrWithStaleAgent,
      staleApiOnly,
      hybridLiveAgentErr,
    ];
    const { container } = render(() => (
      <TrueNASSystemsTable
        systems={systems}
        scope={systems}
        emptyIcon={<span />}
        emptyTitle="No systems"
        emptyDescription="No systems"
        showToolbar={false}
      />
    ));

    const row = (id: string) => container.querySelector(`[data-truenas-system-row="${id}"]`);

    // Healthy TrueNAS + stale linked agent stays online, undimmed, with no stale badge.
    expect(row('nas-agent-stale')?.querySelector('[title="online"]')).not.toBeNull();
    expect(row('nas-agent-stale')?.querySelector('[data-truenas-system-stale="true"]')).toBeNull();
    expect(row('nas-agent-stale')).not.toHaveAttribute('data-truenas-system-metrics-stale');
    expect(row('nas-agent-stale')?.querySelectorAll('td.last-known-reading').length).toBe(0);

    // Initial pending discovery without error stays quiet and undimmed.
    expect(row('nas-pending')?.querySelector('[title="online"]')).not.toBeNull();
    expect(row('nas-pending')?.querySelector('[data-truenas-system-stale="true"]')).toBeNull();
    expect(row('nas-pending')?.querySelectorAll('td.last-known-reading').length).toBe(0);

    // Unauthorized TrueNAS (zero lastSeen) + stale agent keeps plain Collection error without
    // borrowing 43m and dims all 8 metric/inventory cells.
    const authCue = row('nas-auth-err')?.querySelector('[data-truenas-system-stale="true"]');
    expect(authCue).toHaveTextContent(/^Collection error$/);
    expect(authCue).not.toHaveTextContent('43m');
    expect(row('nas-auth-err')).toHaveAttribute('data-truenas-system-metrics-stale', 'all');
    expect(row('nas-auth-err')?.querySelectorAll('td.last-known-reading').length).toBe(8);

    // API-only stale TrueNAS dims all 8 metric/inventory cells.
    expect(row('nas-stale-api')).toHaveAttribute('data-truenas-system-metrics-stale', 'all');
    expect(row('nas-stale-api')?.querySelectorAll('td.last-known-reading').length).toBe(8);

    // Hybrid TrueNAS error with connected live Pulse agent keeps host CPU/Memory/Temp crisp
    // while dimming the 5 TrueNAS-owned columns (Capacity, Inventory, Shares, VMs/Apps, Services).
    expect(row('nas-hybrid-live-agent')).toHaveAttribute(
      'data-truenas-system-metrics-stale',
      'truenas-only',
    );
    expect(row('nas-hybrid-live-agent')?.querySelectorAll('td.last-known-reading').length).toBe(5);
  });

  it('colors live system temperatures against truenas thresholds, holds own alert tone, and leaves stale readings uncolored', () => {
    getMetricThresholdsMock.mockImplementation((_scope, metric, ids) => {
      if (metric === 'temperature' && Array.isArray(ids) && ids.includes('nas-cool-override')) {
        return { warning: 88, critical: 92 };
      }
      return { warning: 80, critical: 85 };
    });
    activeAlertsRef.current = {
      'nas-cooling-temp': {
        id: 'nas-cooling-temp',
        type: 'temperature',
        level: 'critical',
        resourceId: 'nas-cooling',
        resourceName: 'nas-cooling',
        message: 'CPU temperature critical',
        value: 86,
        threshold: 85,
        startTime: new Date().toISOString(),
        acknowledged: false,
      },
      'nas-child-disk-temp': {
        id: 'nas-child-disk-temp',
        type: 'temperature',
        level: 'critical',
        resourceId: 'truenas-disk-sda',
        resourceName: 'sda',
        node: 'nas-child-alert',
        instance: 'truenas',
        message: 'Disk temperature critical',
        value: 60,
        threshold: 55,
        startTime: new Date().toISOString(),
        acknowledged: false,
      },
    };

    const systems = [
      makeSystem({ id: 'nas-hot', temperature: 86 }),
      makeSystem({ id: 'nas-cool-override', temperature: 86 }),
      makeSystem({ id: 'nas-cooling', temperature: 76 }),
      makeSystem({ id: 'nas-child-alert', temperature: 45 }),
      makeSystem({
        id: 'nas-stale',
        sources: ['truenas'],
        temperature: 89,
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: new Date(Date.now() - 25 * 60_000).toISOString() },
        },
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '25m' }] },
      }),
    ];

    const { container } = render(() => (
      <TrueNASSystemsTable
        systems={systems}
        scope={systems}
        emptyIcon={<span />}
        emptyTitle="No systems"
        emptyDescription="No systems"
        showToolbar={false}
      />
    ));

    const tempSpan = (id: string, text: string) =>
      within(container.querySelector(`[data-truenas-system-row="${id}"]`) as HTMLElement).getByText(
        text,
      );

    expect(tempSpan('nas-hot', '86.0°C')).toHaveClass('text-red-700');
    expect(tempSpan('nas-cool-override', '86.0°C')).toHaveClass('text-green-700');
    expect(tempSpan('nas-cooling', '76.0°C')).toHaveClass('text-red-700');
    // A child disk temperature alert must not color the system's CPU temp red.
    expect(tempSpan('nas-child-alert', '45.0°C')).toHaveClass('text-green-700');
    // Stale system readings stay uncolored rather than showing live severity.
    expect(tempSpan('nas-stale', '89.0°C')).not.toHaveClass('text-red-700');
    expect(tempSpan('nas-stale', '89.0°C')).not.toHaveClass('text-green-700');
  });
});
