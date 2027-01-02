import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Resource, ResourceStatus } from '@/types/resource';
import { ProxmoxCephTable } from '../ProxmoxCephTable';

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: {} }),
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({ detectionEnabled: () => true }),
}));

const cluster = (name: string, status: ResourceStatus, healthStatus: string): Resource => ({
  id: name,
  type: 'ceph',
  name,
  displayName: name,
  platformId: 'pve-fixture',
  platformType: 'proxmox-pve',
  sourceType: 'api',
  status,
  lastSeen: 1_700_000_000_000,
  disk: { current: 40, total: 1024, used: 410, free: 614 },
  ceph: {
    healthStatus,
    numMons: 3,
    numMgrs: 2,
    numOsds: 12,
    numOsdsUp: 12,
    numOsdsIn: 12,
    numPGs: 96,
  },
});

const table = (resources: () => Resource[]) => (
  <ProxmoxCephTable
    resources={resources()}
    emptyIcon={<span />}
    emptyTitle="No Ceph clusters"
    emptyDescription="No clusters"
  />
);

describe('Ceph reported health', () => {
  afterEach(cleanup);

  it('puts clusters that need a look on top when Health is pressed', async () => {
    window.localStorage.clear();
    render(() =>
      table(() => [
        cluster('Birch', 'online', 'HEALTH_OK'),
        cluster('Cedar', 'degraded', 'HEALTH_WARN'),
        cluster('Dogwood', 'offline', 'ERR'),
      ]),
    );
    const names = () =>
      screen
        .getAllByRole('button', { name: /details for/ })
        .map((button) => button.getAttribute('aria-label')?.split(' ').pop());
    expect(names()).toEqual(['Birch', 'Cedar', 'Dogwood']);
    await fireEvent.click(screen.getByRole('button', { name: 'Health' }));
    expect(names()).toEqual(['Dogwood', 'Cedar', 'Birch']);
    window.localStorage.clear();
  });

  it('does not count missing or unrecognized health as healthy when topology is present', async () => {
    const resources = [
      cluster('Alder', 'unknown', ''),
      cluster('Birch', 'online', 'HEALTH_OK'),
      cluster('Cedar', 'degraded', 'HEALTH_WARN'),
      cluster('Dogwood', 'offline', 'ERR'),
      cluster('Elm', 'unknown', 'HEALTH_UNRECOGNIZED'),
    ];
    render(() => table(() => resources));
    expect(screen.queryByTestId('proxmox-ceph-stale-notice')).toBeNull();

    const row = (name: string) =>
      within(
        screen.getByRole('button', { name: new RegExp(`details for ${name}$`) }).closest('tr')!,
      );
    expect(row('Alder').getByRole('cell', { name: 'Unknown' })).toBeInTheDocument();
    expect(row('Alder').getByText('40.0%')).toBeInTheDocument();
    expect(row('Elm').getByRole('cell', { name: 'Unknown' })).toHaveAttribute(
      'title',
      'Unknown · HEALTH_UNRECOGNIZED',
    );
    expect(row('Birch').getByRole('cell', { name: 'Healthy' })).toBeInTheDocument();
    expect(row('Cedar').getByRole('cell', { name: 'Warning' })).toBeInTheDocument();
    expect(row('Dogwood').getByRole('cell', { name: 'Critical' })).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: 'Healthy, 1' }));
    expect(screen.getByText('Birch', { exact: true })).toBeInTheDocument();
    for (const name of ['Alder', 'Cedar', 'Dogwood', 'Elm']) {
      expect(screen.queryByText(name, { exact: true })).not.toBeInTheDocument();
    }
    await fireEvent.click(screen.getByRole('button', { name: 'All, 5' }));
    expect(screen.getAllByRole('cell', { name: 'Unknown' })).toHaveLength(2);

    await fireEvent.click(screen.getByRole('button', { name: 'Unknown, 2' }));
    expect(screen.getAllByRole('cell', { name: 'Unknown' })).toHaveLength(2);
    for (const name of ['Birch', 'Cedar', 'Dogwood']) {
      expect(screen.queryByText(name, { exact: true })).not.toBeInTheDocument();
    }
    await fireEvent.input(screen.getByPlaceholderText('Search clusters, pools, FSID'), {
      target: { value: 'Elm' },
    });
    expect(screen.getByRole('button', { name: 'Unknown, 1' })).toBeInTheDocument();
    expect(screen.getByText('Elm', { exact: true })).toBeInTheDocument();
    expect(screen.queryByText('Alder', { exact: true })).not.toBeInTheDocument();
  });

  it('attributes retained Ceph readings to the actual collector, not the registry source key', async () => {
    const collectorFixture = (
      name: string,
      source: string,
      status: 'error' | 'stale',
    ): Resource => {
      const resource = cluster(name, 'online', 'HEALTH_OK');
      return {
        ...resource,
        ceph: {
          ...resource.ceph!,
          poolHealth: {
            scope: 'cluster',
            provider: 'ceph',
            source,
            canonicalState: 'ONLINE',
            severity: 'healthy',
          },
        },
        sourceStatus: { proxmox: { status } },
      };
    };
    render(() =>
      table(() => [
        collectorFixture('agent-cluster', 'host-agent', 'stale'),
        collectorFixture('api-cluster', 'proxmox-api', 'error'),
      ]),
    );

    const stale = screen.getByTestId('proxmox-ceph-stale-notice');
    expect(stale).toHaveTextContent('Last Ceph reading: agent-cluster');
    expect(stale).not.toHaveTextContent('Proxmox');
    const failure = screen.getByTestId('proxmox-ceph-collection-notice');
    expect(failure).toHaveTextContent('Last Ceph reading: api-cluster');
    expect(failure).toHaveTextContent('VE connection in Settings or the host agent');

    await fireEvent.click(screen.getByRole('button', { name: 'Expand details for agent-cluster' }));
    expect(screen.getByTestId('ceph-cluster-drawer-exceptions')).toHaveTextContent(
      'No recent Ceph report · Last collector: Host agent',
    );
  });

  it('updates the same open drawer when a recognized verdict arrives', () => {
    const [resources, setResources] = createSignal([cluster('Alder', 'unknown', ' ')]);
    render(() => table(resources));

    const drawer = screen.getByTestId('ceph-cluster-drawer');
    expect(within(drawer).getByRole('img', { name: 'Unknown' })).toBeInTheDocument();
    setResources([cluster('Alder', 'online', ' HEALTH_OK ')]);
    expect(screen.getByTestId('ceph-cluster-drawer')).toBe(drawer);
    expect(within(drawer).getByRole('img', { name: 'Healthy' })).toBeInTheDocument();
    expect(screen.getByRole('cell', { name: 'Healthy' })).toBeInTheDocument();
  });

  it('tracks in-place healthStatus and name updates in the Health cell title without remounting the row', () => {
    const [resources, setResources] = createSignal<Resource[]>([
      cluster('Alder', 'online', 'HEALTH_OK'),
    ]);
    render(() => table(resources));

    const rowEl = screen.getByRole('button', { name: /details for Alder$/ }).closest('tr')!;
    expect(within(rowEl).getByRole('cell', { name: 'Healthy' })).toHaveAttribute(
      'title',
      'Healthy · HEALTH_OK',
    );

    setResources([cluster('Alder', 'degraded', 'HEALTH_WARN')]);
    expect(screen.getByRole('button', { name: /details for Alder$/ }).closest('tr')).toBe(rowEl);
    expect(within(rowEl).getByRole('cell', { name: 'Warning' })).toHaveAttribute(
      'title',
      'Warning · HEALTH_WARN',
    );

    setResources([
      {
        ...cluster('Alder', 'degraded', 'HEALTH_WARN'),
        name: 'Alder Renamed',
        sourceStatus: {
          proxmox: { status: 'error', error: 'API timeout' },
        },
      },
    ]);
    expect(screen.getByRole('button', { name: /details for Alder Renamed$/ }).closest('tr')).toBe(
      rowEl,
    );
    expect(within(rowEl).getByRole('cell', { name: 'Warning' })).toHaveAttribute(
      'title',
      'Warning · Last reported HEALTH_WARN · Ceph collection error: API timeout',
    );

    setResources([
      {
        ...cluster('Alder', 'offline', 'HEALTH_ERR'),
        name: 'Alder Renamed',
      },
    ]);
    expect(within(rowEl).getByRole('cell', { name: 'Critical' })).toHaveAttribute(
      'title',
      'Critical · HEALTH_ERR',
    );
  });

  it('dates the retained Ceph observations consistently in the banner, row and drawer', async () => {
    vi.useFakeTimers();
    const now = Date.parse('2026-12-05T12:00:00Z');
    vi.setSystemTime(now);
    try {
      const measured = cluster('MeasuredCeph', 'warning', 'HEALTH_OK');
      const health = {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '10h' }],
      } satisfies Resource['health'];
      const failed: Resource = {
        ...measured,
        health,
        sourceStatus: {
          proxmox: {
            status: 'error',
            error: 'Poll timed out',
            lastSeen: new Date(now - 3_600_000).toISOString(),
          },
        },
        ceph: {
          ...measured.ceph!,
          poolHealth: {
            scope: 'cluster',
            provider: 'ceph',
            source: 'host-agent',
            canonicalState: 'ONLINE',
            severity: 'healthy',
            observedAt: new Date(now - 20 * 60_000).toISOString(),
          },
        },
      };
      const quiet: Resource = {
        ...cluster('QuietCeph', 'warning', 'HEALTH_OK'),
        sourceStatus: { proxmox: { status: 'stale' } },
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '18m' }] },
      };
      render(() => table(() => [failed, quiet]));
      const banner = screen.getByTestId('proxmox-ceph-collection-notice-detail');
      expect(banner).toHaveTextContent('Last Ceph reading: MeasuredCeph 20 mins ago.');
      expect(screen.getByTestId('proxmox-ceph-stale-notice-detail')).toHaveTextContent(
        'Last Ceph reading: QuietCeph (no report for 18m).',
      );
      expect(screen.getByText('Poll failed · 20m')).toBeInTheDocument();
      expect(screen.getByText('Stale · 18m')).toBeInTheDocument();
      await fireEvent.click(
        screen.getByRole('button', { name: 'Expand details for MeasuredCeph' }),
      );
      expect(
        within(screen.getByTestId('ceph-cluster-drawer')).getByRole('img', { name: 'Poll failed' }),
      ).toBeInTheDocument();
      expect(screen.getByTestId('ceph-cluster-drawer-exceptions')).toHaveTextContent(
        'Ceph collection error: Poll timed out (last report 20m ago) · Last collector: Host agent',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('marks stale HEALTH_OK clusters as Stale out of Healthy, preserves Critical, and recovers live', async () => {
    const staleHealthy: Resource = {
      ...cluster('StaleEast', 'warning', 'HEALTH_OK'),
      sourceStatus: {
        proxmox: { status: 'error', error: 'Proxmox API session expired (401)' },
      },
    };
    const staleCritical: Resource = {
      ...cluster('StaleWest', 'offline', 'HEALTH_ERR'),
      ceph: {
        ...cluster('StaleWest', 'offline', 'HEALTH_ERR').ceph!,
        healthMessage: '2 osds down',
      },
      sourceStatus: { proxmox: { status: 'stale' } },
    };
    const freshHealthy: Resource = {
      ...cluster('FreshNorth', 'online', 'HEALTH_OK'),
      sourceStatus: { proxmox: { status: 'online' } },
    };

    const [resources, setResources] = createSignal<Resource[]>([
      staleHealthy,
      staleCritical,
      freshHealthy,
    ]);
    render(() => table(resources));

    // Top-level notices separate explicit collection errors (StaleEast) from silent staleness (StaleWest).
    const collectionNotice = screen.getByTestId('proxmox-ceph-collection-notice');
    expect(collectionNotice).toHaveAttribute('role', 'status');
    expect(collectionNotice).toHaveTextContent('Some Ceph cluster collections failed.');
    expect(collectionNotice).toHaveTextContent(
      'Health, monitors, OSDs, pools and capacity are last known. Check the VE connection in Settings or the host agent.',
    );
    expect(screen.getByTestId('proxmox-ceph-collection-notice-detail')).toHaveTextContent(
      'Last Ceph reading: StaleEast (no reading time reported).',
    );

    const staleNotice = screen.getByTestId('proxmox-ceph-stale-notice');
    expect(staleNotice).toHaveAttribute('role', 'status');
    expect(staleNotice).toHaveTextContent('Some Ceph cluster readings are stale.');
    expect(staleNotice).toHaveTextContent(
      'Health, monitors, OSDs, pools and capacity are last known, not current.',
    );
    expect(screen.getByTestId('proxmox-ceph-stale-notice-detail')).toHaveTextContent(
      'Last Ceph reading: StaleWest (no reading time reported).',
    );

    const row = (name: string) =>
      within(
        screen.getByRole('button', { name: new RegExp(`details for ${name}$`) }).closest('tr')!,
      );

    // Failed HEALTH_OK must not read Healthy, shows Poll failed + collection error, keeps retained figures.
    expect(
      row('StaleEast').getByText('Poll failed', { selector: '[data-proxmox-ceph-stale]' }),
    ).toBeInTheDocument();
    expect(row('StaleEast').getByRole('cell', { name: 'Poll failed' })).toHaveAttribute(
      'title',
      'Poll failed · Last reported HEALTH_OK · Ceph collection error: Proxmox API session expired (401)',
    );
    expect(
      row('StaleEast').getByText('Ceph collection error: Proxmox API session expired (401)'),
    ).toBeInTheDocument();
    expect(row('StaleEast').getByText('40.0%')).toBeInTheDocument();

    // Stale HEALTH_ERR preserves Critical verdict and healthMessage alongside Stale data cue.
    expect(row('StaleWest').getByText('Stale data')).toBeInTheDocument();
    expect(row('StaleWest').getByRole('cell', { name: 'Critical' })).toBeInTheDocument();
    expect(row('StaleWest').getByText('2 osds down')).toBeInTheDocument();

    // Filter counts keep failed HEALTH_OK out of Healthy and inside Warning, while Critical stays Critical.
    expect(screen.getByRole('button', { name: 'Healthy, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Warning, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Critical, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Unknown, 0' })).toBeInTheDocument();

    // Filtering to current-only Healthy hides both notices; Warning shows only collection-failure, Critical only stale.
    await fireEvent.click(screen.getByRole('button', { name: 'Healthy, 1' }));
    expect(screen.queryByTestId('proxmox-ceph-collection-notice')).toBeNull();
    expect(screen.queryByTestId('proxmox-ceph-stale-notice')).toBeNull();
    await fireEvent.click(screen.getByRole('button', { name: 'Warning, 1' }));
    expect(screen.getByTestId('proxmox-ceph-collection-notice')).toBeInTheDocument();
    expect(screen.queryByTestId('proxmox-ceph-stale-notice')).toBeNull();
    await fireEvent.click(screen.getByRole('button', { name: 'Critical, 1' }));
    expect(screen.queryByTestId('proxmox-ceph-collection-notice')).toBeNull();
    expect(screen.getByTestId('proxmox-ceph-stale-notice')).toBeInTheDocument();
    await fireEvent.click(screen.getByRole('button', { name: 'All, 3' }));
    expect(screen.getByTestId('proxmox-ceph-collection-notice')).toBeInTheDocument();
    expect(screen.getByTestId('proxmox-ceph-stale-notice')).toBeInTheDocument();

    // Expand failed cluster drawer: header repeats Poll failed and Worth checking surfaces Readings error.
    await fireEvent.click(screen.getByRole('button', { name: 'Expand details for StaleEast' }));
    const drawer = screen.getByTestId('ceph-cluster-drawer');
    expect(within(drawer).getByRole('img', { name: 'Poll failed' })).toBeInTheDocument();
    expect(within(drawer).getByTestId('ceph-cluster-drawer-exceptions')).toHaveTextContent(
      'Ceph collection error: Proxmox API session expired (401)',
    );

    // Live recovery clears Poll failed and restores Healthy on both row and open drawer.
    setResources([
      {
        ...staleHealthy,
        status: 'online',
        sourceStatus: { proxmox: { status: 'online' } },
      },
      staleCritical,
      freshHealthy,
    ]);
    expect(row('StaleEast').queryByText('Poll failed')).toBeNull();
    expect(row('StaleEast').getByRole('cell', { name: 'Healthy' })).toBeInTheDocument();
    expect(within(drawer).getByRole('img', { name: 'Healthy' })).toBeInTheDocument();
    expect(within(drawer).queryByTestId('ceph-cluster-drawer-exceptions')).toBeNull();
    expect(screen.getByRole('button', { name: 'Healthy, 2' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Warning, 0' })).toBeInTheDocument();
    // StaleEast recovered so collection-failure clears, while StaleWest keeps the stale notice visible.
    expect(screen.queryByTestId('proxmox-ceph-collection-notice')).toBeNull();
    expect(screen.getByTestId('proxmox-ceph-stale-notice')).toBeInTheDocument();

    setResources([
      {
        ...staleHealthy,
        status: 'online',
        sourceStatus: { proxmox: { status: 'online' } },
      },
      {
        ...staleCritical,
        status: 'online',
        ceph: { ...staleCritical.ceph!, healthStatus: 'HEALTH_OK', healthMessage: '' },
        sourceStatus: { proxmox: { status: 'online' } },
      },
      freshHealthy,
    ]);
    expect(screen.queryByTestId('proxmox-ceph-stale-notice')).toBeNull();
  });

  it('qualifies backend health-stale clusters with age and keeps pending clusters quiet', async () => {
    const healthStale: Resource = {
      ...cluster('HealthStaleCluster', 'online', 'HEALTH_OK'),
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '14m' }],
      },
    };
    const pending: Resource = {
      ...cluster('PendingCluster', 'online', 'HEALTH_OK'),
      sourceStatus: { proxmox: { status: 'pending' } },
    };

    render(() => table(() => [healthStale, pending]));

    expect(screen.getByTestId('proxmox-ceph-stale-notice')).toBeInTheDocument();
    expect(screen.getByText('Stale · 14m')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Healthy, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Warning, 1' })).toBeInTheDocument();

    const search = screen.getByPlaceholderText('Search clusters, pools, FSID');
    await fireEvent.input(search, { target: { value: 'stale data' } });
    expect(screen.getByText('HealthStaleCluster')).toBeInTheDocument();
    expect(screen.queryByText('PendingCluster')).toBeNull();
  });

  it('names up to three stale clusters longest silence first, ignores linked agent timestamps, and ticks live', async () => {
    vi.useFakeTimers();
    const now = Date.parse('2026-12-05T12:00:00Z');
    vi.setSystemTime(now);
    try {
      const oldestWithOnlineAgent: Resource = {
        ...cluster('ceph-eu', 'warning', 'HEALTH_OK'),
        lastSeen: now - 10_000,
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
          proxmox: { status: 'stale', lastSeen: new Date(now - 4 * 3_600_000).toISOString() },
        },
      };
      const secondOldest: Resource = {
        ...cluster('ceph-us', 'warning', 'HEALTH_WARN'),
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: new Date(now - 2 * 3_600_000).toISOString() },
        },
      };
      const thirdOldest: Resource = {
        ...cluster('ceph-ap', 'warning', 'HEALTH_OK'),
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: new Date(now - 45 * 60_000).toISOString() },
        },
      };
      const fourthReportedAgeOnly: Resource = {
        ...cluster('ceph-dr', 'warning', 'HEALTH_OK'),
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '22m' }],
        },
      };
      const fresh: Resource = {
        ...cluster('ceph-live', 'online', 'HEALTH_OK'),
        sourceStatus: {
          proxmox: { status: 'online', lastSeen: new Date(now - 10_000).toISOString() },
        },
      };

      render(() =>
        table(() => [
          fresh,
          fourthReportedAgeOnly,
          thirdOldest,
          oldestWithOnlineAgent,
          secondOldest,
        ]),
      );

      const detail = screen.getByTestId('proxmox-ceph-stale-notice-detail');
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent(
        'Last Ceph reading: ceph-eu 4 hours ago, ceph-us 2 hours ago, ceph-ap 45 mins ago and 1 more cluster.',
      );

      const row = (name: string) =>
        within(
          screen.getByRole('button', { name: new RegExp(`details for ${name}$`) }).closest('tr')!,
        );
      expect(row('ceph-eu').getByText('Stale · 4h')).toBeInTheDocument();
      expect(row('ceph-eu').getByText('No Ceph report for 4h')).toBeInTheDocument();
      expect(row('ceph-us').getByText('Stale · 2h')).toBeInTheDocument();
      expect(row('ceph-ap').getByText('Stale · 45m')).toBeInTheDocument();
      expect(row('ceph-dr').getByText('Stale · 22m')).toBeInTheDocument();

      // Expand ceph-eu drawer to verify its Readings exception row ticks live with the table.
      await fireEvent.click(screen.getByRole('button', { name: 'Expand details for ceph-eu' }));
      expect(screen.getByTestId('ceph-cluster-drawer-exceptions')).toHaveTextContent(
        'No Ceph report for 4h. Shown figures are last reported values.',
      );

      // Search narrowing to ceph-dr shows its reportedAge fallback and ignores the Go zero-time.
      const search = screen.getByPlaceholderText('Search clusters, pools, FSID');
      await fireEvent.input(search, { target: { value: 'ceph-dr' } });
      expect(screen.getByTestId('proxmox-ceph-stale-notice-detail')).toHaveTextContent(
        'Last Ceph reading: ceph-dr (no report for 22m).',
      );
      expect(row('ceph-dr').getByText('Stale · 22m')).toBeInTheDocument();

      // Clear search and advance the shared relative-time clock by 61 minutes.
      await fireEvent.input(search, { target: { value: '' } });
      vi.advanceTimersByTime(61 * 60_000);
      expect(screen.getByTestId('proxmox-ceph-stale-notice-detail')).toHaveTextContent(
        'Last Ceph reading: ceph-eu 5 hours ago, ceph-us 3 hours ago, ceph-ap 1 hour ago and 1 more cluster.',
      );
      expect(row('ceph-eu').getByText('Stale · 5h')).toBeInTheDocument();
      expect(row('ceph-eu').getByText('No Ceph report for 5h')).toBeInTheDocument();
      expect(row('ceph-us').getByText('Stale · 3h')).toBeInTheDocument();
      expect(row('ceph-ap').getByText('Stale · 1h')).toBeInTheDocument();
      expect(row('ceph-dr').getByText('Stale · 22m')).toBeInTheDocument();
      expect(screen.getByTestId('ceph-cluster-drawer-exceptions')).toHaveTextContent(
        'No Ceph report for 5h. Shown figures are last reported values.',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('separates Ceph collection failures from silent staleness on banners, rows, drawers, and search, and ticks live', async () => {
    vi.useFakeTimers();
    const now = Date.parse('2026-12-06T12:00:00Z');
    vi.setSystemTime(now);
    try {
      const failedEast: Resource = {
        ...cluster('ceph', 'warning', 'HEALTH_OK'),
        id: 'ceph-east',
        platformId: 'pve-east',
        sourceStatus: {
          proxmox: {
            status: 'unauthorized',
            lastSeen: new Date(now - 2 * 3_600_000).toISOString(),
          },
        },
      };
      const failedCritical: Resource = {
        ...cluster('ceph-crit', 'offline', 'HEALTH_ERR'),
        id: 'ceph-crit',
        platformId: 'pve-crit',
        ceph: {
          ...cluster('ceph-crit', 'offline', 'HEALTH_ERR').ceph!,
          healthMessage: '1 mon down',
        },
        sourceStatus: {
          proxmox: {
            status: 'failed',
            lastSeen: new Date(now - 35 * 60_000).toISOString(),
          },
        },
      };
      const staleWest: Resource = {
        ...cluster('ceph', 'warning', 'HEALTH_OK'),
        id: 'ceph-west',
        platformId: 'pve-west',
        sourceStatus: {
          proxmox: {
            status: 'stale',
            lastSeen: new Date(now - 45 * 60_000).toISOString(),
          },
        },
      };

      render(() => table(() => [failedEast, failedCritical, staleWest]));

      const collectionDetail = screen.getByTestId('proxmox-ceph-collection-notice-detail');
      const staleDetail = screen.getByTestId('proxmox-ceph-stale-notice-detail');
      expect(collectionDetail).toHaveAttribute('aria-live', 'off');
      expect(staleDetail).toHaveAttribute('aria-live', 'off');
      expect(collectionDetail).toHaveTextContent(
        'Last Ceph reading: ceph (pve-east) 2 hours ago and ceph-crit 35 mins ago.',
      );
      expect(staleDetail).toHaveTextContent('Last Ceph reading: ceph (pve-west) 45 mins ago.');

      // Failed rows show Poll failed · <age>, preserving Critical on HEALTH_ERR, while quiet rows keep Stale.
      expect(screen.getByText('Poll failed · 2h')).toBeInTheDocument();
      expect(screen.getByText('Poll failed · 35m')).toBeInTheDocument();
      expect(screen.getByText('Stale · 45m')).toBeInTheDocument();
      expect(screen.getByRole('cell', { name: 'Poll failed' })).toBeInTheDocument();
      expect(screen.getByRole('cell', { name: 'Critical' })).toBeInTheDocument();
      expect(screen.getByRole('cell', { name: 'Stale' })).toBeInTheDocument();

      // Search isolates failed polls via "poll failed" and "collection error", while keeping "stale data" coverage.
      const search = screen.getByPlaceholderText('Search clusters, pools, FSID');
      await fireEvent.input(search, { target: { value: 'poll failed' } });
      expect(screen.getByTestId('proxmox-ceph-collection-notice')).toBeInTheDocument();
      expect(screen.queryByTestId('proxmox-ceph-stale-notice')).toBeNull();
      expect(screen.getByText('Poll failed · 2h')).toBeInTheDocument();
      expect(screen.getByText('Poll failed · 35m')).toBeInTheDocument();

      await fireEvent.input(search, { target: { value: 'collection error' } });
      expect(screen.getByTestId('proxmox-ceph-collection-notice')).toBeInTheDocument();
      expect(screen.queryByTestId('proxmox-ceph-stale-notice')).toBeNull();
      expect(screen.getByText('Poll failed · 2h')).toBeInTheDocument();
      expect(screen.getByText('Poll failed · 35m')).toBeInTheDocument();

      await fireEvent.input(search, { target: { value: 'stale data' } });
      expect(screen.getByTestId('proxmox-ceph-collection-notice')).toBeInTheDocument();
      expect(screen.getByTestId('proxmox-ceph-stale-notice')).toBeInTheDocument();

      await fireEvent.input(search, { target: { value: '' } });

      vi.advanceTimersByTime(61 * 60_000);
      expect(screen.getByTestId('proxmox-ceph-collection-notice-detail')).toHaveTextContent(
        'Last Ceph reading: ceph (pve-east) 3 hours ago and ceph-crit 1 hour ago.',
      );
      expect(screen.getByTestId('proxmox-ceph-stale-notice-detail')).toHaveTextContent(
        'Last Ceph reading: ceph (pve-west) 1 hour ago.',
      );
      expect(screen.getByText('Poll failed · 3h')).toBeInTheDocument();
      expect(screen.getByText('Poll failed · 1h')).toBeInTheDocument();
      expect(screen.getByText('Stale · 1h')).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('dims retained metrics on stale or poll-failed Ceph rows while keeping cluster identity, health status, detail, and fresh rows crisp', () => {
    const baseStale = cluster('StaleCluster', 'online', 'HEALTH_OK');
    const staleCluster: Resource = {
      ...baseStale,
      ceph: {
        ...baseStale.ceph!,
        pools: [
          { name: 'rbd', storedBytes: 100, availableBytes: 100, objects: 42, percentUsed: 50 },
        ],
        services: [{ type: 'mon', running: 3, total: 3 }],
      },
      sourceStatus: { proxmox: { status: 'stale' } },
    };
    const baseFresh = cluster('FreshCluster', 'online', 'HEALTH_OK');
    const freshCluster: Resource = {
      ...baseFresh,
      ceph: {
        ...baseFresh.ceph!,
        pools: [
          { name: 'rbd', storedBytes: 100, availableBytes: 100, objects: 42, percentUsed: 50 },
        ],
        services: [{ type: 'mon', running: 3, total: 3 }],
      },
      sourceStatus: { proxmox: { status: 'online' } },
    };

    render(() => table(() => [staleCluster, freshCluster]));

    const staleCells = screen.getByText('StaleCluster').closest('tr')!.querySelectorAll('td');
    // Name, Health stay crisp; Monitors, OSDs, PGs, Pools, Capacity, Services dim; Detail stays crisp.
    expect(staleCells[0].className).not.toContain('last-known-reading');
    expect(staleCells[1].className).not.toContain('last-known-reading');
    for (const idx of [2, 3, 4, 5, 6, 7]) {
      expect(staleCells[idx].className).toContain('last-known-reading');
    }
    expect(staleCells[8].className).not.toContain('last-known-reading');

    const freshCells = screen.getByText('FreshCluster').closest('tr')!.querySelectorAll('td');
    for (let idx = 0; idx < freshCells.length; idx++) {
      expect(freshCells[idx].className).not.toContain('last-known-reading');
    }
  });
});
