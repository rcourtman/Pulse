import { createSignal } from 'solid-js';
import { fireEvent, render, screen, within } from '@solidjs/testing-library';
import { describe, expect, it, vi } from 'vitest';
import { DiskDrawer } from '@/components/Storage/DiskDrawer';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';

const historySpy = vi.fn();

// The drawer charts with the shared drawer history component; its own suite
// covers the charts. This stub records what the disk asks it to draw.
vi.mock('@/components/Workloads/GuestDrawerHistory', () => ({
  GuestDrawerHistory: (props: {
    target: { resourceType: string; resourceId: string } | null;
    range: string;
    enabled?: boolean;
    groups?: Array<{ id: string; series: Array<{ metric: string }> }>;
  }) => {
    historySpy(props);
    return (
      <div
        data-testid="drawer-history"
        data-enabled={String(props.enabled !== false)}
        data-range={props.range}
        data-metrics={props.groups
          ?.flatMap((group) => group.series.map((series) => series.metric))
          .join(',')}
      >
        {props.target?.resourceType}:{props.target?.resourceId}
      </div>
    );
  },
}));

vi.mock('@/components/Infrastructure/ResourceOperatorStateSection', () => ({
  ResourceOperatorStateSection: (props: { resourceId: string; resourceType?: string }) => (
    <div data-testid="operator-state">
      {props.resourceType}:{props.resourceId}
    </div>
  ),
}));

const buildDisk = (overrides: Partial<NonNullable<Resource['physicalDisk']>> = {}): Resource =>
  ({
    id: 'disk-1',
    type: 'physical_disk',
    name: 'disk-1',
    displayName: 'Archive HDD',
    platformId: 'cluster-main',
    platformType: 'proxmox-pve',
    sourceType: 'api',
    status: 'online',
    lastSeen: Date.now(),
    metricsTarget: { resourceType: 'disk', resourceId: 'agent-tower:sda' },
    identity: { hostname: 'tower' },
    canonicalIdentity: { hostname: 'tower' },
    platformData: {
      proxmox: { nodeName: 'tower', instance: 'cluster-main' },
    },
    physicalDisk: {
      devPath: '/dev/sda',
      model: 'Archive HDD',
      serial: 'SERIAL-WITH-A-VERY-LONG-IDENTIFIER-0123456789',
      diskType: 'hdd',
      health: 'PASSED',
      temperature: 42,
      sizeBytes: 4_000_000_000_000,
      smart: { powerOnHours: 100, reallocatedSectors: 0, pendingSectors: 0 },
      ...overrides,
    },
  }) as unknown as Resource;

const alert = (overrides: Partial<Alert> = {}): Alert => ({
  id: 'alert-1',
  type: 'disk-health',
  level: 'critical',
  resourceId: 'cluster-main:tower:disk:dev-sda',
  resourceName: 'Archive HDD (/dev/sda)',
  node: 'tower',
  instance: 'cluster-main',
  message: 'Disk health check failed',
  value: 0,
  threshold: 0,
  startTime: '2026-10-20T00:00:00Z',
  acknowledged: false,
  ...overrides,
});

const renderDrawer = (
  disk: () => Resource,
  props: { alerts?: Alert[]; onClose?: () => void } = {},
) =>
  render(() => (
    <DiskDrawer disk={disk()} alerts={props.alerts} onClose={props.onClose ?? (() => {})} />
  ));

describe('DiskDrawer', () => {
  it('heads the drawer with the disk model and the Health cell verdict, and collapses', () => {
    const onClose = vi.fn();
    renderDrawer(() => buildDisk({ health: 'FAILED' }), { onClose });

    expect(screen.getByRole('heading', { level: 2, name: 'Archive HDD' })).toBeInTheDocument();
    const dot = screen.getByLabelText('Replace Now');
    expect(dot.className).toContain('red');

    fireEvent.click(screen.getByRole('button', { name: 'Collapse Archive HDD details' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('omits the attention section when healthy, and lists the disk alerts first when active', () => {
    const [alerts, setAlerts] = createSignal<Alert[]>([]);
    render(() => <DiskDrawer disk={buildDisk()} alerts={alerts()} onClose={() => {}} />);
    expect(screen.queryByTestId('drawer-attention-section')).toBeNull();
    expect(screen.queryByTestId('drawer-no-attention')).toBeNull();

    setAlerts([alert()]);
    expect(screen.queryByTestId('drawer-no-attention')).toBeNull();
    expect(screen.getByTestId('drawer-attention-section')).toHaveTextContent(
      'Disk health check failed',
    );
  });

  it('lifts the health verdict and out-of-range SMART attributes into Worth checking', () => {
    renderDrawer(() =>
      buildDisk({
        health: 'FAILED',
        smart: { powerOnHours: 100, reallocatedSectors: 8, pendingSectors: 2 },
      }),
    );

    const worth = screen.getByTestId('disk-drawer-exceptions');
    expect(worth).toHaveTextContent('Replace Now: Disk health has degraded to a critical state.');
    expect(within(worth).getByText('Reallocated Sectors')).toBeInTheDocument();
    expect(within(worth).getByText('Pending Sectors')).toBeInTheDocument();
    // Lifted facts move rather than repeat in Details.
    const details = screen.getByTestId('disk-technical-details');
    expect(within(details).queryByText('Reallocated Sectors')).toBeNull();
    expect(within(details).getByText('Power-On Time')).toBeInTheDocument();
  });

  it('does not restate a health verdict that one of the disk alerts already states', () => {
    renderDrawer(() => buildDisk({ health: 'FAILED' }), { alerts: [alert()] });

    expect(screen.getByTestId('drawer-attention-section')).toHaveTextContent(
      'Disk health check failed',
    );
    expect(screen.queryByTestId('disk-drawer-exceptions')).toBeNull();
    // The verdict stays in the SMART health card instead.
    expect(screen.getByTestId('disk-drawer-health')).toHaveTextContent('Replace Now');
  });

  it('shows no Worth checking for a healthy disk and keeps the health card in front', () => {
    renderDrawer(() => buildDisk());
    expect(screen.queryByTestId('disk-drawer-exceptions')).toBeNull();
    const card = screen.getByTestId('disk-drawer-health-card');
    expect(within(card).getByText('Healthy')).toBeInTheDocument();
    expect(within(card).getByText('42°C')).toBeInTheDocument();
  });

  it('charts temperature, I/O and wear for the disk at the drawer default range', async () => {
    historySpy.mockClear();
    renderDrawer(() => buildDisk());
    const chart = await screen.findByTestId('drawer-history');
    expect(chart).toHaveTextContent('disk:agent-tower:sda');
    expect(chart).toHaveAttribute('data-range', '24h');
    expect(chart).toHaveAttribute(
      'data-metrics',
      'smart_temp,diskread,diskwrite,disk,smart_reallocated_sectors',
    );
    expect(historySpy).toHaveBeenLastCalledWith(
      expect.objectContaining({
        currentMetrics: expect.objectContaining({ smart_temp: 42, smart_reallocated_sectors: 0 }),
      }),
    );
    // No section of its own called History, and no Live I/O section.
    expect(screen.queryByText('History')).toBeNull();
    expect(screen.queryByText('Live I/O (30m)')).toBeNull();
    expect(screen.queryByRole('combobox', { name: 'Disk history range' })).toBeNull();
  });

  it('leaves I/O panels out, and says why, where the collector cannot read per-disk I/O', async () => {
    renderDrawer(() =>
      buildDisk({
        diskType: 'nvme',
        smart: { percentageUsed: 12, availableSpare: 97 },
        collection: {
          temperature: {
            state: 'unavailable',
            source: 'smartctl',
            reason: 'collection deadline exceeded',
          },
          io: {
            state: 'unsupported',
            source: 'controller',
            reason: 'per-member counters unavailable',
          },
        },
      }),
    );
    expect(await screen.findByTestId('drawer-history')).toHaveAttribute(
      'data-metrics',
      'smart_temp,smart_percentage_used,smart_available_spare',
    );
    const notices = screen.getByTestId('disk-drawer-notices');
    expect(notices).toHaveTextContent(
      'Temperature is temporarily unavailable: collection deadline exceeded',
    );
    expect(notices).toHaveTextContent('Disk I/O is unsupported: per-member counters unavailable');
    // A retained reading is labelled last known, with no health tone.
    const card = screen.getByTestId('disk-drawer-health-card');
    expect(within(card).getByText('Last known temperature')).toBeInTheDocument();
    expect(within(card).getByText('42°C').closest('td')).toHaveClass('text-muted');
    expect(historySpy).toHaveBeenLastCalledWith(
      expect.objectContaining({
        deferredMetrics: { smart_temp: expect.objectContaining({ lastKnownValue: 42 }) },
      }),
    );
  });

  it('charts the stored disk-family catalog when current SMART and temperature disappear', async () => {
    historySpy.mockClear();
    const [disk, setDisk] = createSignal(buildDisk());
    renderDrawer(disk);
    const chart = await screen.findByTestId('drawer-history');
    const groups = historySpy.mock.lastCall![0].groups;

    // The disk's family, not its latest readings, picks the panels.
    setDisk(
      buildDisk({
        smart: undefined,
        temperature: undefined,
        collection: { io: { state: 'unsupported' } },
      }),
    );
    expect(screen.getByTestId('drawer-history')).toBe(chart);
    expect(chart).toHaveTextContent('disk:agent-tower:sda');
    expect(chart).toHaveAttribute('data-metrics', 'smart_temp,smart_reallocated_sectors');
    // No current reading is invented for a missing field.
    expect(historySpy).toHaveBeenLastCalledWith(
      expect.objectContaining({
        currentMetrics: {
          smart_temp: undefined,
          smart_reallocated_sectors: undefined,
          smart_percentage_used: undefined,
          smart_available_spare: undefined,
        },
      }),
    );

    // A matching snapshot keeps the very same panels, so no chart remounts.
    setDisk(buildDisk({ temperature: 65 }));
    expect(historySpy.mock.lastCall![0].groups).toBe(groups);
  });

  it('keeps a standalone temperature visible through same-disk snapshot replacement', () => {
    const [disk, setDisk] = createSignal(buildDisk({ smart: undefined }));
    renderDrawer(disk);
    const drawer = screen.getByTestId('disk-drawer');
    const card = () => screen.getByTestId('disk-drawer-health-card');

    // Temperature only: shown without the extended SMART object, and no
    // counters are invented for it.
    expect(within(card()).getByText('Temperature')).toBeInTheDocument();
    expect(within(card()).getByText('42°C')).toBeInTheDocument();
    expect(screen.queryByTestId('disk-drawer-notices')).toBeNull();
    expect(screen.queryByText('Power-On Time')).toBeNull();
    expect(screen.queryByText('Reallocated Sectors')).toBeNull();
    expect(screen.queryByTestId('disk-drawer-smart-attributes')).toBeNull();

    // Hot: the new reading replaces the old one and the verdict says so.
    setDisk(buildDisk({ smart: undefined, temperature: 65 }));
    expect(within(card()).getByText('65°C')).toBeInTheDocument();
    expect(screen.queryByText('42°C')).toBeNull();
    expect(screen.getByLabelText('Running Hot')).toBeInTheDocument();
    expect(screen.getByTestId('disk-drawer-exceptions')).toHaveTextContent('Running Hot');

    // Missing: no temperature row, and the accessible unavailable message.
    setDisk(buildDisk({ smart: undefined, temperature: 0 }));
    expect(within(card()).queryByText('Temperature')).toBeNull();
    expect(screen.queryByText(/°C/)).toBeNull();
    expect(screen.getByTestId('disk-drawer-notices')).toHaveAttribute('role', 'status');
    expect(screen.getByTestId('disk-drawer-notices')).toHaveTextContent(
      'Detailed SMART attributes are not available for this disk.',
    );

    // Extended SMART: the temperature returns beside the reported counters.
    setDisk(buildDisk());
    expect(within(card()).getByText('42°C')).toBeInTheDocument();
    expect(screen.queryByTestId('disk-drawer-notices')).toBeNull();
    const details = screen.getByTestId('disk-technical-details');
    expect(within(details).getByText('Power-On Time')).toBeInTheDocument();
    expect(within(details).getByText('Reallocated Sectors')).toBeInTheDocument();
    // The same drawer stayed mounted throughout.
    expect(screen.getByTestId('disk-drawer')).toBe(drawer);
  });

  it('states plainly when a disk reports no SMART detail at all', () => {
    renderDrawer(() => buildDisk({ smart: undefined, temperature: undefined }));
    expect(screen.getByTestId('disk-drawer-notices')).toHaveTextContent(
      'Detailed SMART attributes are not available for this disk.',
    );
  });

  it('keeps identity in a closed Details disclosure, wrapping the values operators copy', () => {
    renderDrawer(() => buildDisk());
    const details = screen.getByTestId('disk-technical-details') as HTMLDetailsElement;
    expect(details.tagName).toBe('DETAILS');
    expect(details.open).toBe(false);
    const serial = within(details).getByText('SERIAL-WITH-A-VERY-LONG-IDENTIFIER-0123456789');
    expect(serial).toHaveClass('whitespace-normal');
    expect(serial).not.toHaveClass('truncate');
    expect(within(details).getByText('/dev/sda')).toBeInTheDocument();
    expect(screen.getByTestId('disk-drawer-facts')).toHaveTextContent('HDD · 3.64 TB');
  });

  it('pauses the charts while Manage shows the disk operator state', async () => {
    renderDrawer(() => buildDisk());
    expect(await screen.findByTestId('drawer-history')).toHaveAttribute('data-enabled', 'true');
    expect(screen.queryByRole('tab', { name: 'History' })).toBeNull();
    fireEvent.click(screen.getByRole('tab', { name: 'Manage' }));
    expect(screen.getByTestId('operator-state')).toHaveTextContent('physical_disk:disk-1');
    expect(screen.getByTestId('drawer-history')).toHaveAttribute('data-enabled', 'false');
  });

  it('shows the Poll failed notice without duplicating Worth checking, preserves faults, and clears on recovery', () => {
    const failedPollHealthy = {
      ...buildDisk({ diskType: 'ssd', wearout: 94, temperature: 44 }),
      sourceStatus: {
        proxmox: {
          status: 'error',
          lastSeen: Date.now() - 18 * 60_000,
          error: 'Proxmox node unreachable',
        },
      },
    } as unknown as Resource;
    const [disk, setDisk] = createSignal<Resource>(failedPollHealthy);
    renderDrawer(disk);

    expect(screen.getByLabelText('Poll failed').className).toContain('amber');
    const notice = screen.getByTestId('disk-drawer-stale-notice');
    expect(notice).toHaveTextContent('Poll failed. Retained last-known disk readings.');
    expect(notice.textContent).not.toContain('Poll failed. Poll failed.');
    expect(notice).toHaveTextContent('Proxmox node unreachable');
    expect(screen.queryByTestId('disk-drawer-exceptions')).toBeNull();
    const card = screen.getByTestId('disk-drawer-health-card');
    expect(within(card).getByText('Poll failed')).toBeInTheDocument();
    expect(within(card).getByText('Last known temperature')).toBeInTheDocument();

    // A failing disk with a failed poll keeps Replace Now in Worth checking alongside the Poll failed banner.
    setDisk({
      ...failedPollHealthy,
      physicalDisk: { ...failedPollHealthy.physicalDisk!, health: 'FAILED' },
    } as unknown as Resource);
    expect(screen.getByLabelText('Replace Now').className).toContain('red');
    expect(screen.getByTestId('disk-drawer-stale-notice')).toHaveTextContent('Poll failed.');
    expect(screen.getByTestId('disk-drawer-exceptions')).toHaveTextContent('Replace Now');

    // A quiet stale source keeps Stale and Stale data.
    setDisk({
      ...failedPollHealthy,
      sourceStatus: {
        proxmox: {
          status: 'stale',
          lastSeen: Date.now() - 18 * 60_000,
        },
      },
    } as unknown as Resource);
    expect(screen.getByLabelText('Stale').className).toContain('amber');
    expect(screen.getByTestId('disk-drawer-stale-notice')).toHaveTextContent('Stale data.');
    expect(
      within(screen.getByTestId('disk-drawer-health-card')).getByText('Stale'),
    ).toBeInTheDocument();

    // Live recovery clears the stale banner and returns live temperature framing.
    setDisk({
      ...failedPollHealthy,
      sourceStatus: { proxmox: { status: 'online', lastSeen: Date.now() } },
    } as unknown as Resource);
    expect(screen.queryByTestId('disk-drawer-stale-notice')).toBeNull();
    expect(screen.getByLabelText('Healthy').className).toContain('emerald');
    expect(
      within(screen.getByTestId('disk-drawer-health-card')).getByText('Temperature'),
    ).toBeInTheDocument();
  });

  it('ticks the open disk drawer stale notice live and honors backend reportedAge on Go zero-time', async () => {
    vi.useFakeTimers();
    try {
      const baseNow = Date.parse('2026-12-06T12:00:00Z');
      vi.setSystemTime(baseNow);

      const timedStale = {
        ...buildDisk({ temperature: 42, health: 'PASSED' }),
        lastSeen: baseNow,
        sourceStatus: {
          proxmox: {
            status: 'stale',
            lastSeen: new Date(baseNow - 25 * 60_000).toISOString(),
            error: 'PVE poll stalled',
          },
          agent: { status: 'online', lastSeen: new Date(baseNow).toISOString() },
        },
      } as unknown as Resource;
      const [disk, setDisk] = createSignal<Resource>(timedStale);
      renderDrawer(disk);

      const notice = screen.getByTestId('disk-drawer-stale-notice');
      expect(notice).toHaveTextContent('Last successful refresh 25 mins ago.');
      expect(notice.querySelector('[aria-live="off"]')).toHaveTextContent(
        'Last successful refresh 25 mins ago.',
      );

      await vi.advanceTimersByTimeAsync(60_000);
      expect(notice).toHaveTextContent('Last successful refresh 26 mins ago.');

      // Go zero-time timestamp falls back to backend reportedAge without dropping the age.
      setDisk({
        ...buildDisk({ temperature: 40, health: 'PASSED' }),
        lastSeen: baseNow,
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '18m' }] },
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
          agent: { status: 'online', lastSeen: new Date(baseNow).toISOString() },
        },
      } as unknown as Resource);
      expect(notice).toHaveTextContent('Last successful refresh 18m ago.');
    } finally {
      vi.useRealTimers();
    }
  });

  it('withholds live-sourced chart replies when physical disk telemetry is stale or poll-failed', () => {
    historySpy.mockClear();
    const [disk, setDisk] = createSignal<Resource>({
      ...buildDisk(),
      sourceStatus: {
        proxmox: { status: 'failed', error: 'smartctl timeout', lastSeen: '2026-12-14T17:40:00Z' },
      },
    } as unknown as Resource);
    render(() => <DiskDrawer disk={disk()} onClose={() => {}} />);

    expect(historySpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ liveReadingsAvailable: false }),
    );

    setDisk(buildDisk());
    expect(historySpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ liveReadingsAvailable: true }),
    );
  });
});
