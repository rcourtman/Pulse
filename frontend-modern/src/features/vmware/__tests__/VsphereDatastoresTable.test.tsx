import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({ activeAlerts: {} }),
}));

vi.mock('@/components/Workloads/StackedDiskBar', () => ({
  StackedDiskBar: (props: { thresholds?: { warning: number; critical: number } | null }) => (
    <div
      data-testid="stacked-disk-bar"
      data-warning={props.thresholds?.warning}
      data-critical={props.thresholds?.critical}
    />
  ),
}));

import { AlertsAPI } from '@/api/alerts';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { eventBus } from '@/stores/events';
import type { AlertConfig } from '@/types/alerts';
import { VsphereDatastoresTable } from '@/features/vmware/VsphereDatastoresTable';
import type { Resource } from '@/types/resource';

const makeDatastore = (overrides: Partial<Resource> & Pick<Resource, 'id'>): Resource =>
  ({
    type: 'storage',
    name: overrides.id,
    displayName: overrides.id,
    status: 'online',
    platformType: 'vmware-vsphere',
    platformScopes: ['vmware-vsphere'],
    sourceType: 'api',
    disk: { current: 50, used: 5_000_000_000_000, total: 10_000_000_000_000 },
    storage: {
      topology: 'datastore',
      platform: 'vmware-vsphere',
      type: 'vmfs',
      nodes: ['esxi-01.lab.local', 'esxi-02.lab.local'],
      consumerCount: 2,
      topConsumers: [
        { resourceType: 'vm', name: 'warehouse-api-01' },
        { resourceType: 'vm', name: 'etl-batch-01' },
      ],
    },
    vmware: {
      entityType: 'datastore',
      datastoreAccessible: true,
      datastoreType: 'VMFS',
      datacenterName: 'Primary DC',
      datastoreUrl: 'ds:///vmfs/volumes/nvme-primary/',
      vcenterHost: 'vcsa.lab.local',
    },
    ...overrides,
  }) as Resource;

afterEach(() => {
  cleanup();
});

describe('VsphereDatastoresTable', () => {
  it('qualifies retained realtime rows without hiding observations or the last reported outage', async () => {
    const stale = { vmware: { status: 'stale' } };
    const east = makeDatastore({ id: 'nvme-east', sourceStatus: stale });
    const unavailable = makeDatastore({ id: 'archive', sourceStatus: stale, status: 'offline' });
    const peer = makeDatastore({ id: 'nvme-west' });
    const [rows, setRows] = createSignal([east, unavailable, peer]);

    render(() => (
      <VsphereDatastoresTable
        datastores={rows()}
        scope={rows()}
        emptyIcon={<span />}
        emptyTitle="No datastores"
        emptyDescription="No datastores"
      />
    ));

    const row = (name: string) => within(screen.getByText(name, { exact: true }).closest('tr')!);
    expect(row('nvme-east').getByText('Stale data')).toBeInTheDocument();
    const phoneReason = (name: string) =>
      screen
        .getByText(name, { exact: true })
        .closest('tr')
        ?.querySelector('.platform-table-phone-only-inline');
    expect(phoneReason('archive')).toHaveTextContent('Last reported inaccessible');
    expect(phoneReason('archive')).toHaveClass('text-red-600');
    expect(phoneReason('nvme-west')).toBeNull();
    expect(phoneReason('nvme-east')).toHaveTextContent('vCenter has not updated this recently');
    expect(row('nvme-east').getByTestId('stacked-disk-bar')).toBeInTheDocument();
    expect(row('archive').getByTitle('Inaccessible')).toHaveClass('bg-red-500');
    expect(row('archive').getByText('Stale data')).toBeInTheDocument();
    expect(row('nvme-west').queryByText('Stale data')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Inaccessible, 1' })).toBeInTheDocument();

    expect(
      screen
        .getByText('archive', { exact: true })
        .closest('tr')
        ?.querySelector('[data-vsphere-health]'),
    ).toHaveAttribute('title', 'Last reported inaccessible');
    expect(
      screen
        .getByText('nvme-east', { exact: true })
        .closest('tr')
        ?.querySelector('[data-vsphere-health]'),
    ).toHaveAttribute('title', 'vCenter has not updated this recently');

    await fireEvent.click(screen.getByRole('button', { name: 'Accessible, 1' }));
    expect(screen.queryByText('nvme-east', { exact: true })).not.toBeInTheDocument();
    expect(row('nvme-west').getByTitle('Online')).toBeInTheDocument();

    setRows([
      {
        ...east,
        sourceStatus: { vmware: { status: 'online' } },
        platformData: { sourceStatus: stale },
      },
      unavailable,
      peer,
    ]);
    expect(row('nvme-east').queryByText('Stale data')).not.toBeInTheDocument();
    expect(row('nvme-east').getByTitle('Online')).toBeInTheDocument();
    expect(phoneReason('nvme-east')).toBeNull();
    expect(screen.getByRole('button', { name: 'Accessible, 2' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
  });

  it('does not turn missing or non-finite capacity into an empty datastore', () => {
    const rows = [
      makeDatastore({ id: 'unread', disk: { current: Number.NaN, total: 1000, used: Number.NaN } }),
      makeDatastore({ id: 'empty', disk: { current: Number.NaN, total: 1000, used: 0 } }),
    ];
    render(() => (
      <VsphereDatastoresTable
        datastores={rows}
        scope={rows}
        emptyIcon={<span />}
        emptyTitle="No datastores"
        emptyDescription="No datastores"
      />
    ));
    const row = (name: string) => within(screen.getByText(name, { exact: true }).closest('tr')!);
    expect(row('unread').getByText('—')).toBeInTheDocument();
    expect(row('unread').queryByTestId('stacked-disk-bar')).not.toBeInTheDocument();
    expect(row('empty').getByTestId('stacked-disk-bar')).toBeInTheDocument();
  });

  it('renders vCenter datastore fields without generic storage protection columns', async () => {
    const nvme = makeDatastore({ id: 'nvme-primary', name: 'nvme-primary' });
    const inaccessible = makeDatastore({
      id: 'edge-cold-iscsi',
      name: 'edge-cold-iscsi',
      status: 'offline',
      vmware: {
        entityType: 'datastore',
        datastoreAccessible: false,
        datastoreType: 'VMFS',
        datacenterName: 'Edge DC',
        datastoreUrl: 'ds:///vmfs/volumes/edge-cold-iscsi/',
      },
    });

    render(() => (
      <VsphereDatastoresTable
        datastores={[nvme, inaccessible]}
        scope={[nvme, inaccessible]}
        emptyIcon={<span />}
        emptyTitle="No datastores"
        emptyDescription="No datastores"
        showToolbar={false}
      />
    ));

    const table = screen.getByRole('table');
    expect(within(table).getByText('Datastore')).toBeInTheDocument();
    expect(within(table).getByText('Type')).toBeInTheDocument();
    expect(within(table).getByText('Capacity')).toBeInTheDocument();
    expect(within(table).getByText('Hosts')).toBeInTheDocument();
    expect(within(table).getByText('VMs')).toBeInTheDocument();
    expect(within(table).queryByText('Protection')).not.toBeInTheDocument();
    expect(within(table).queryByText('Growth (24h)')).not.toBeInTheDocument();
    expect(within(table).queryByRole('columnheader', { name: 'State' })).not.toBeInTheDocument();
    expect(screen.getAllByText('esxi-01.lab.local, esxi-02.lab.local')).toHaveLength(2);
    expect(screen.getAllByText('warehouse-api-01, etl-batch-01')).toHaveLength(2);
    expect(screen.getAllByTestId('stacked-disk-bar').length).toBeGreaterThan(0);

    const row = screen.getByText('nvme-primary').closest('tr');
    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );

    await fireEvent.click(row!);

    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute('aria-expanded', 'true');
  });

  it('says why a datastore is not green and leaves healthy rows blank', () => {
    const vmware = (extra: Record<string, unknown>) =>
      ({ entityType: 'datastore', datastoreAccessible: true, ...extra }) as Resource['vmware'];
    const healthy = makeDatastore({ id: 'nvme-primary' });
    const alarmed = makeDatastore({
      id: 'archive-tier',
      status: 'degraded',
      incidents: [
        {
          provider: 'vmware',
          code: 'vmware_alarm_state',
          severity: 'warning',
          summary: 'Datastore latency above threshold',
        },
      ],
      vmware: vmware({ overallStatus: 'yellow' }),
    });
    const yellow = makeDatastore({
      id: 'edge-cold-iscsi',
      vmware: vmware({ overallStatus: 'yellow' }),
    });
    const maintenance = makeDatastore({
      id: 'edge-warm-nfs',
      vmware: vmware({ maintenanceMode: 'inMaintenance' }),
    });
    const inaccessible = makeDatastore({
      id: 'backup-nfs',
      status: 'offline',
      vmware: vmware({ datastoreAccessible: false }),
    });
    const stale = makeDatastore({
      id: 'edge-vsan',
      platformData: { sourceStatus: { vmware: { status: 'stale' } } },
    });
    const unreachableInMaintenance = makeDatastore({
      id: 'edge-nvme-tier',
      status: 'offline',
      vmware: vmware({ maintenanceMode: 'inMaintenance', datastoreAccessible: false }),
    });
    const all = [
      healthy,
      alarmed,
      yellow,
      maintenance,
      inaccessible,
      stale,
      unreachableInMaintenance,
    ];

    render(() => (
      <VsphereDatastoresTable
        datastores={all}
        scope={all}
        emptyIcon={<span />}
        emptyTitle="No datastores"
        emptyDescription="No datastores"
        showToolbar={false}
      />
    ));

    expect(screen.getByRole('columnheader', { name: /Health/ })).toBeInTheDocument();
    const health = (name: string) =>
      screen.getByText(name).closest('tr')?.querySelector('[data-vsphere-health]');

    expect(health('nvme-primary')).toBeNull();
    expect(health('archive-tier')).toHaveAttribute('title', 'Datastore latency above threshold');
    expect(health('edge-cold-iscsi')).toHaveAttribute('title', 'vCenter health is yellow');
    expect(health('edge-warm-nfs')).toHaveAttribute('title', 'In maintenance mode');
    expect(health('backup-nfs')).toHaveAttribute('data-vsphere-health', 'danger');
    expect(health('backup-nfs')).toHaveAttribute('title', 'vCenter reports it inaccessible');
    expect(health('edge-vsan')).toHaveAttribute('title', 'vCenter has not updated this recently');
    // Maintenance does not hide that vCenter cannot reach the datastore.
    expect(health('edge-nvme-tier')).toHaveAttribute('data-vsphere-health', 'danger');
    expect(health('edge-nvme-tier')).toHaveAttribute(
      'title',
      'vCenter reports it inaccessible\nIn maintenance mode',
    );
    const dot = (name: string) =>
      screen.getByText(name).closest('tr')?.querySelector('span.rounded-full[title]');
    expect(dot('edge-warm-nfs')).toHaveAttribute('title', 'Maintenance');
    expect(dot('nvme-primary')).toHaveAttribute('title', 'Online');
  });

  it('shows a filter-aware stale-readings banner above the table and hides it for current-only views and live recovery', async () => {
    const stale = makeDatastore({
      id: 'nvme-east',
      sourceStatus: { vmware: { status: 'stale', error: 'vCenter poll timed out' } },
    });
    const current = makeDatastore({
      id: 'nvme-west',
      sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
    });
    const [rows, setRows] = createSignal([stale, current]);

    render(() => (
      <VsphereDatastoresTable
        datastores={rows()}
        scope={rows()}
        emptyIcon={<span />}
        emptyTitle="No datastores"
        emptyDescription="No datastores"
      />
    ));

    const banner = () => screen.queryByTestId('vsphere-datastores-stale-banner');
    expect(banner()).toBeInTheDocument();
    expect(banner()).toHaveAttribute('role', 'status');
    expect(banner()).toHaveTextContent('Some vSphere datastore readings are stale.');

    await fireEvent.click(screen.getByRole('button', { name: 'Accessible, 1' }));
    expect(banner()).not.toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: 'All, 2' }));
    expect(banner()).toBeInTheDocument();

    const search = screen.getByPlaceholderText('Search vSphere datastores');
    await fireEvent.input(search, { target: { value: 'nvme-west' } });
    expect(banner()).not.toBeInTheDocument();

    await fireEvent.input(search, { target: { value: 'no-such-datastore' } });
    expect(banner()).not.toBeInTheDocument();

    await fireEvent.input(search, { target: { value: '' } });
    expect(banner()).toBeInTheDocument();

    setRows([
      makeDatastore({ id: 'nvme-east', sourceStatus: { vmware: { status: 'online' } } }),
      current,
    ]);
    expect(banner()).not.toBeInTheDocument();
  });

  it('does not show the stale-readings banner when all datastores have current vCenter readings', () => {
    const rows = [
      makeDatastore({
        id: 'nvme-west',
        sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
      }),
    ];

    render(() => (
      <VsphereDatastoresTable
        datastores={rows}
        scope={rows}
        emptyIcon={<span />}
        emptyTitle="No datastores"
        emptyDescription="No datastores"
      />
    ));

    expect(screen.queryByTestId('vsphere-datastores-stale-banner')).not.toBeInTheDocument();
  });

  it('qualifies backend health-stale datastores, keeps pending sightings quiet, and indexes stale/error text in search', async () => {
    const healthStale = makeDatastore({
      id: 'nvme-health-stale',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '12m' }] },
    });
    const errored = makeDatastore({
      id: 'nfs-errored',
      sourceStatus: {
        vmware: { status: 'error', error: 'vCenter session expired' },
      },
    });
    const pending = makeDatastore({
      id: 'nvme-pending',
      sourceStatus: { vmware: { status: 'pending' } },
    });
    const hybrid = makeDatastore({
      id: 'nvme-hybrid',
      sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '12m' }] },
    });
    const rows = [healthStale, errored, pending, hybrid];

    render(() => (
      <VsphereDatastoresTable
        datastores={rows}
        scope={rows}
        emptyIcon={<span />}
        emptyTitle="No datastores"
        emptyDescription="No datastores"
      />
    ));

    const row = (name: string) => within(screen.getByText(name, { exact: true }).closest('tr')!);
    expect(screen.getByTestId('vsphere-datastores-stale-banner')).toBeInTheDocument();
    expect(row('nvme-health-stale').getByText('Stale data · 12m')).toBeInTheDocument();
    expect(row('nfs-errored').getByText('Collection error')).toBeInTheDocument();
    expect(row('nfs-errored').queryByText(/Stale data/)).not.toBeInTheDocument();
    expect(row('nvme-pending').queryByText('Stale data')).not.toBeInTheDocument();
    expect(row('nvme-pending').getByTitle('Online')).toBeInTheDocument();
    expect(row('nvme-hybrid').queryByText('Stale data')).not.toBeInTheDocument();

    const search = screen.getByPlaceholderText('Search vSphere datastores');
    await fireEvent.input(search, { target: { value: 'session expired' } });
    expect(screen.getByText('nfs-errored', { exact: true })).toBeInTheDocument();
    expect(screen.queryByText('nvme-health-stale', { exact: true })).not.toBeInTheDocument();
    expect(screen.queryByText('nvme-pending', { exact: true })).not.toBeInTheDocument();

    await fireEvent.input(search, { target: { value: 'stale data' } });
    expect(screen.getByText('nvme-health-stale', { exact: true })).toBeInTheDocument();
    expect(screen.getByText('nfs-errored', { exact: true })).toBeInTheDocument();
    expect(screen.queryByText('nvme-pending', { exact: true })).not.toBeInTheDocument();
  });

  it('names stale vCenter connections longest silence first, deduplicates datastores, ticks live, and reacts to filters', async () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 5, 12, 0, 0);
      vi.setSystemTime(now);
      const agoIso = (ms: number) => new Date(now - ms).toISOString();
      const MIN = 60_000;
      const HOUR = 3_600_000;

      const rows = [
        makeDatastore({
          id: 'ds-fresh',
          vmware: {
            entityType: 'datastore',
            datastoreAccessible: true,
            connectionId: 'vc-live',
            connectionName: 'Live vCenter',
            vcenterHost: 'vcsa-live.local',
          },
          sourceStatus: { vmware: { status: 'online', lastSeen: agoIso(5_000) } },
        }),
        makeDatastore({
          id: 'ds-eu-a',
          lastSeen: now - 5_000,
          vmware: {
            entityType: 'datastore',
            datastoreAccessible: true,
            connectionId: 'vc-eu',
            connectionName: 'EU vCenter',
            vcenterHost: 'vcsa-eu.local',
          },
          sourceStatus: {
            vmware: { status: 'stale', lastSeen: agoIso(5 * HOUR) },
            agent: { status: 'online', lastSeen: agoIso(5_000) },
          },
        }),
        makeDatastore({
          id: 'ds-eu-b',
          vmware: {
            entityType: 'datastore',
            datastoreAccessible: true,
            connectionId: 'vc-eu',
            connectionName: 'EU vCenter',
            vcenterHost: 'vcsa-eu.local',
          },
          sourceStatus: { vmware: { status: 'stale', lastSeen: agoIso(3 * HOUR) } },
        }),
        makeDatastore({
          id: 'ds-us',
          vmware: {
            entityType: 'datastore',
            datastoreAccessible: true,
            connectionId: 'vc-us',
            connectionName: 'US vCenter',
            vcenterHost: 'vcsa-us.local',
          },
          sourceStatus: { vmware: { status: 'stale', lastSeen: agoIso(2 * HOUR) } },
        }),
        makeDatastore({
          id: 'ds-ap',
          vmware: {
            entityType: 'datastore',
            datastoreAccessible: true,
            connectionId: 'vc-ap',
            connectionName: 'AP vCenter',
            vcenterHost: 'vcsa-ap.local',
          },
          sourceStatus: { vmware: { status: 'error', lastSeen: agoIso(45 * MIN) } },
        }),
        makeDatastore({
          id: 'ds-dr',
          vmware: {
            entityType: 'datastore',
            datastoreAccessible: true,
            connectionId: 'vc-dr',
            connectionName: 'DR vCenter',
            vcenterHost: 'vcsa-dr.local',
          },
          sourceStatus: { vmware: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '19m' }] },
        }),
      ];

      render(() => (
        <VsphereDatastoresTable
          datastores={rows}
          scope={rows}
          emptyIcon={<span />}
          emptyTitle="No datastores"
          emptyDescription="No datastores"
        />
      ));

      const detail = screen.getByTestId('vsphere-datastores-stale-banner-detail');
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent(
        'Last vCenter reading: EU vCenter 5 hours ago, US vCenter 2 hours ago and DR vCenter (no report for 19m).',
      );
      // AP vCenter reports an explicit collection error, so it is named in the
      // separate collections-failed banner instead of the stale one.
      expect(detail).not.toHaveTextContent('AP vCenter');
      expect(screen.getByTestId('vsphere-datastores-collection-banner')).toHaveTextContent(
        'Some vSphere datastore collections failed.',
      );
      const collectionDetail = screen.getByTestId('vsphere-datastores-collection-banner-detail');
      expect(collectionDetail).toHaveAttribute('aria-live', 'off');
      expect(collectionDetail).toHaveTextContent('Last vCenter reading: AP vCenter 45 mins ago.');
      expect(collectionDetail).not.toHaveTextContent('EU vCenter');
      expect(detail).not.toHaveTextContent('Live vCenter');
      const apRow = within(screen.getByText('ds-ap', { exact: true }).closest('tr')!);
      // The row names the failure like the banner does and keeps the reading age.
      expect(apRow.getByText('Collection error · 45m')).toBeInTheDocument();

      vi.advanceTimersByTime(61 * MIN);
      expect(detail).toHaveTextContent(
        'Last vCenter reading: EU vCenter 6 hours ago, US vCenter 3 hours ago and DR vCenter (no report for 19m).',
      );
      expect(collectionDetail).toHaveTextContent('Last vCenter reading: AP vCenter 1 hour ago.');
      expect(apRow.getByText('Collection error · 1h')).toBeInTheDocument();

      const search = screen.getByPlaceholderText('Search vSphere datastores');
      await fireEvent.input(search, { target: { value: 'ds-dr' } });
      expect(screen.queryByTestId('vsphere-datastores-collection-banner')).not.toBeInTheDocument();
      expect(screen.getByTestId('vsphere-datastores-stale-banner-detail')).toHaveTextContent(
        'Last vCenter reading: DR vCenter (no report for 19m).',
      );
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });

  it('recovers from zero-match filters via inline Reset filters and toolbar Clear filters', async () => {
    const rows = [makeDatastore({ id: 'nvme-primary', name: 'nvme-primary' })];
    render(() => (
      <VsphereDatastoresTable
        datastores={rows}
        scope={rows}
        emptyIcon={<span />}
        emptyTitle="No datastores"
        emptyDescription="No datastores"
      />
    ));

    const search = screen.getByPlaceholderText('Search vSphere datastores');
    await fireEvent.input(search, { target: { value: 'no-such-ds-xyz' } });
    expect(screen.getByText('No datastores match current filters')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
    expect(screen.getByText('nvme-primary')).toBeInTheDocument();
    expect((search as HTMLInputElement).value).toBe('');
  });

  it('dims retained capacity and attachment cells on stale/errored datastores and routes pending errors to the collection-failed banner without borrowing unrelated ages', () => {
    const fresh = makeDatastore({ id: 'nvme-primary', name: 'nvme-primary' });
    const stale = makeDatastore({
      id: 'archive-stale',
      name: 'archive-stale',
      sourceStatus: { vmware: { status: 'stale', lastSeen: '2026-12-22T08:00:00Z' } },
    });
    const pendingErr = makeDatastore({
      id: 'iscsi-pending-err',
      name: 'iscsi-pending-err',
      vmware: {
        ...makeDatastore({ id: 'iscsi-pending-err' }).vmware!,
        connectionId: 'vc-edge',
        connectionName: 'Edge vCenter',
      },
      sourceStatus: {
        vmware: { status: 'pending', error: 'vCenter session expired' },
        agent: { status: 'stale' },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '47m' }] },
    });
    const rows = [fresh, stale, pendingErr];

    const { container } = render(() => (
      <VsphereDatastoresTable
        datastores={rows}
        scope={rows}
        emptyIcon={<span />}
        emptyTitle="No datastores"
        emptyDescription="No datastores"
        showToolbar={false}
      />
    ));

    const dimmedCount = (id: string) =>
      [...container.querySelectorAll(`[data-vsphere-datastore-row="${id}"] td`)].filter((td) =>
        td.className.includes('last-known-reading'),
      ).length;

    expect(dimmedCount('nvme-primary')).toBe(0);
    expect(dimmedCount('archive-stale')).toBe(4);
    expect(dimmedCount('iscsi-pending-err')).toBe(4);
    expect(container.querySelector('[data-vsphere-datastore-row="archive-stale"]')).toHaveAttribute(
      'data-vsphere-datastore-metrics-stale',
      'true',
    );

    const pendingRow = container.querySelector<HTMLElement>(
      '[data-vsphere-datastore-row="iscsi-pending-err"]',
    )!;
    expect(within(pendingRow).getByText('Collection error')).toHaveAttribute(
      'title',
      'vCenter collection error: vCenter session expired',
    );
    expect(within(pendingRow).queryByText(/47m/)).not.toBeInTheDocument();
    expect(screen.getByTestId('vsphere-datastores-collection-banner-detail')).toHaveTextContent(
      'Last vCenter reading: Edge vCenter (no reading time reported).',
    );
    expect(screen.getByTestId('vsphere-datastores-collection-banner-detail')).not.toHaveTextContent(
      '47m',
    );
  });

  it('passes vSphere datastore usage defaults and per-datastore overrides to StackedDiskBar', async () => {
    vi.spyOn(AlertsAPI, 'getConfig').mockResolvedValue({
      enabled: true,
      activationState: 'active',
      hysteresisMargin: 5,
      vmwareDefaults: { usage: { trigger: 85, clear: 80 } },
      overrides: {
        'ds-archive': { usage: { trigger: 95, clear: 90 } },
        'ds-nvme': { usage: { trigger: 70, clear: 65 } },
      },
    } as unknown as AlertConfig);
    await useAlertsActivation().refreshConfig();

    const rows = [
      makeDatastore({ id: 'ds-archive', disk: { current: 88, used: 880, total: 1000 } }),
      makeDatastore({ id: 'ds-default', disk: { current: 86, used: 860, total: 1000 } }),
      makeDatastore({ id: 'ds-nvme', disk: { current: 74, used: 740, total: 1000 } }),
    ];

    try {
      const { container } = render(() => (
        <VsphereDatastoresTable
          datastores={rows}
          scope={rows}
          emptyIcon={<span />}
          emptyTitle="No datastores"
          emptyDescription="No datastores"
          showToolbar={false}
        />
      ));

      const barFor = (id: string) =>
        container.querySelector(
          `[data-vsphere-datastore-row="${id}"] [data-testid="stacked-disk-bar"]`,
        );
      expect(barFor('ds-archive')).toHaveAttribute('data-warning', '90');
      expect(barFor('ds-archive')).toHaveAttribute('data-critical', '95');
      expect(barFor('ds-default')).toHaveAttribute('data-warning', '80');
      expect(barFor('ds-default')).toHaveAttribute('data-critical', '85');
      expect(barFor('ds-nvme')).toHaveAttribute('data-warning', '65');
      expect(barFor('ds-nvme')).toHaveAttribute('data-critical', '70');
    } finally {
      eventBus.emit('org_switched', 'reset');
      vi.restoreAllMocks();
    }
  });
});
