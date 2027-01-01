import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { VsphereNetworksTable } from '@/features/vmware/VsphereNetworksTable';
import type { Resource } from '@/types/resource';

vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({ activeAlerts: {} }),
}));

const makeNetwork = (overrides: Partial<Resource> & Pick<Resource, 'id'>): Resource =>
  ({
    type: 'network',
    name: overrides.id,
    displayName: overrides.id,
    status: 'online',
    platformType: 'vmware-vsphere',
    platformScopes: ['vmware-vsphere'],
    sourceType: 'api',
    vmware: {
      entityType: 'network',
      managedObjectId: 'network-101',
      networkType: 'STANDARD_PORTGROUP',
      datacenterName: 'Primary DC',
      folderName: 'Networks',
      vcenterHost: 'vcsa.lab.local',
      networkHostNames: ['esxi-01.lab.local', 'esxi-02.lab.local'],
      networkVmNames: ['warehouse-api-01', 'etl-batch-01'],
      overallStatus: 'green',
    },
    ...overrides,
  }) as Resource;

afterEach(() => {
  cleanup();
});

describe('VsphereNetworksTable', () => {
  it('counts and sorts attached VMs by reference without hiding their display names', async () => {
    const network = (id: string, networkVmIds?: string[], networkVmNames?: string[]) =>
      makeNetwork({ id, vmware: { entityType: 'network', networkVmIds, networkVmNames } });
    const networks = [
      network('Names only', undefined, ['gateway-a', 'gateway-b']),
      network('IDs only', ['vm-104']),
      network('Same-name VMs', ['vm-101', 'vm-102', 'vm-103'], ['app-01']),
      network('No attachments'),
    ];

    render(() => (
      <VsphereNetworksTable
        networks={networks}
        scope={networks}
        emptyIcon={<span />}
        emptyTitle="No networks"
        emptyDescription="No networks"
        showToolbar={false}
      />
    ));

    const row = (name: string) => within(screen.getByText(name, { exact: true }).closest('tr')!);
    expect(row('Same-name VMs').getByRole('cell', { name: '3' })).toBeInTheDocument();
    expect(row('Same-name VMs').getByText('app-01')).toBeInTheDocument();
    expect(row('Names only').getByRole('cell', { name: '2' })).toBeInTheDocument();
    expect(row('IDs only').getByRole('cell', { name: '1' })).toBeInTheDocument();
    expect(row('No attachments').getByRole('cell', { name: '0' })).toBeInTheDocument();

    const vmHeader = screen.getByRole('columnheader', { name: 'VMs' });
    await fireEvent.click(within(vmHeader).getByRole('button'));
    expect(vmHeader).toHaveAttribute('aria-sort', 'descending');
    expect(
      [...screen.getByRole('table').querySelectorAll('[data-vsphere-network-row]')].map((element) =>
        element.getAttribute('data-vsphere-network-row'),
      ),
    ).toEqual(['Same-name VMs', 'Names only', 'IDs only', 'No attachments']);
  });

  it('renders vCenter network topology as a table', async () => {
    const vmNetwork = makeNetwork({ id: 'VM Network', name: 'VM Network' });
    const edgeStateful = makeNetwork({
      id: 'Edge Stateful',
      name: 'Edge Stateful',
      status: 'degraded',
      vmware: {
        entityType: 'network',
        managedObjectId: 'network-302',
        networkType: 'DISTRIBUTED_PORTGROUP',
        datacenterName: 'Edge DC',
        networkHostNames: ['esxi-06.lab.local'],
        networkVmNames: ['mariadb-replica-01'],
        activeAlarmCount: 1,
      },
    });

    render(() => (
      <VsphereNetworksTable
        networks={[vmNetwork, edgeStateful]}
        scope={[vmNetwork, edgeStateful]}
        emptyIcon={<span />}
        emptyTitle="No networks"
        emptyDescription="No networks"
        showToolbar={false}
      />
    ));

    const table = screen.getByRole('table');
    expect(within(table).getByText('Network')).toBeInTheDocument();
    expect(within(table).getByText('Type')).toBeInTheDocument();
    expect(within(table).getByText('Hosts')).toBeInTheDocument();
    expect(within(table).getByText('Connected VMs')).toBeInTheDocument();
    expect(within(table).queryByRole('columnheader', { name: 'State' })).not.toBeInTheDocument();
    // vCenter's raw enums (STANDARD_PORTGROUP / DISTRIBUTED_PORTGROUP) are
    // mapped to operator-friendly labels matching the names vCenter uses
    // in its own UI; the raw enum is no longer surfaced.
    expect(screen.getByText('Standard port group')).toBeInTheDocument();
    expect(screen.getByText('vDS port group')).toBeInTheDocument();
    expect(screen.getByText('esxi-01.lab.local, esxi-02.lab.local')).toBeInTheDocument();
    expect(screen.getByText('warehouse-api-01, etl-batch-01')).toBeInTheDocument();

    const row = screen.getByText('VM Network').closest('tr');
    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );

    await fireEvent.click(row!);

    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute('aria-expanded', 'true');
  });

  it('says why an amber network needs attention and leaves healthy rows blank', () => {
    const healthy = makeNetwork({ id: 'VM Network' });
    const alarmed = makeNetwork({
      id: 'Edge Stateful',
      status: 'degraded',
      incidents: [
        {
          provider: 'vmware',
          code: 'vmware_alarm_state',
          severity: 'warning',
          summary: 'Network packet loss above threshold',
        },
      ],
      vmware: { entityType: 'network', overallStatus: 'yellow', activeAlarmCount: 1 },
    });
    const countedOnly = makeNetwork({
      id: 'Utility Network',
      vmware: { entityType: 'network', activeAlarmCount: 2 },
    });
    const red = makeNetwork({
      id: 'Archive Network',
      vmware: { entityType: 'network', overallStatus: 'red' },
    });

    render(() => (
      <VsphereNetworksTable
        networks={[healthy, alarmed, countedOnly, red]}
        scope={[healthy, alarmed, countedOnly, red]}
        emptyIcon={<span />}
        emptyTitle="No networks"
        emptyDescription="No networks"
        showToolbar={false}
      />
    ));

    expect(screen.getByRole('columnheader', { name: /Health/ })).toBeInTheDocument();
    const health = (name: string) =>
      screen.getByText(name).closest('tr')?.querySelector('[data-vsphere-health]');

    expect(health('VM Network')).toBeNull();
    // The alarm's own name explains the dot; vCenter's yellow adds nothing.
    expect(health('Edge Stateful')).toHaveAttribute('data-vsphere-health', 'warning');
    expect(health('Edge Stateful')).toHaveAttribute('title', 'Network packet loss above threshold');
    expect(health('Utility Network')).toHaveAttribute('title', '2 active vCenter alarms');
    // The dot reads from the same classification as the reason, even when the
    // resource status is still online.
    const dot = (name: string) =>
      screen.getByText(name).closest('tr')?.querySelector('span.rounded-full[title]');
    expect(dot('Utility Network')).toHaveAttribute('title', 'Attention');
    expect(dot('Archive Network')).toHaveClass('bg-red-500');
    expect(dot('VM Network')).toHaveAttribute('title', 'Online');
    expect(health('Archive Network')).toHaveAttribute('data-vsphere-health', 'danger');
    expect(health('Archive Network')).toHaveAttribute('title', 'vCenter health is red');
  });

  it('qualifies stale realtime networks, preserves offline severity, and clears on live recovery', async () => {
    const stale = { vmware: { status: 'error', error: 'vCenter session expired' } };
    const quiet = makeNetwork({ id: 'Edge Trunk', sourceStatus: stale });
    const down = makeNetwork({ id: 'Backup VLAN', status: 'offline', sourceStatus: stale });
    const fresh = makeNetwork({ id: 'VM Network' });
    const [networks, setNetworks] = createSignal([quiet, down, fresh]);

    render(() => (
      <VsphereNetworksTable
        networks={networks()}
        scope={networks()}
        emptyIcon={<span />}
        emptyTitle="No networks"
        emptyDescription="No networks"
      />
    ));

    const row = (name: string) => within(screen.getByText(name, { exact: true }).closest('tr')!);
    // An explicit vCenter collection failure is named as such on the row,
    // matching the collections-failed banner above the table.
    expect(row('Edge Trunk').getByText('Collection error')).toBeInTheDocument();
    expect(row('Edge Trunk').queryByText('Stale data')).not.toBeInTheDocument();
    const phoneReason = (name: string) =>
      screen
        .getByText(name, { exact: true })
        .closest('tr')
        ?.querySelector('.platform-table-phone-only-inline');
    expect(phoneReason('Backup VLAN')).toHaveTextContent('Last reported offline');
    expect(phoneReason('Backup VLAN')).toHaveClass('text-red-600');
    expect(phoneReason('VM Network')).toBeNull();
    expect(phoneReason('Edge Trunk')).toHaveTextContent(
      'vCenter collection error: vCenter session expired',
    );
    expect(row('Backup VLAN').getByText('Collection error')).toBeInTheDocument();
    expect(row('Backup VLAN').getByTitle('Attention')).toHaveClass('bg-red-500');
    expect(
      screen.getByText('Backup VLAN').closest('tr')?.querySelector('[data-vsphere-health]'),
    ).toHaveAttribute(
      'title',
      'Last reported offline\nvCenter collection error: vCenter session expired',
    );
    expect(row('VM Network').queryByText('Stale data')).not.toBeInTheDocument();

    expect(
      screen
        .getByText('Edge Trunk', { exact: true })
        .closest('tr')
        ?.querySelector('[data-vsphere-health]'),
    ).toHaveAttribute('title', 'vCenter collection error: vCenter session expired');

    await fireEvent.click(screen.getByRole('button', { name: 'Healthy, 1' }));
    expect(screen.queryByText('Edge Trunk', { exact: true })).not.toBeInTheDocument();

    setNetworks([
      {
        ...quiet,
        sourceStatus: { vmware: { status: 'online' } },
        platformData: { sourceStatus: stale },
      },
      down,
      fresh,
    ]);

    expect(row('Edge Trunk').queryByText('Collection error')).not.toBeInTheDocument();
    expect(row('Edge Trunk').getByTitle('Online')).toBeInTheDocument();
    expect(phoneReason('Edge Trunk')).toBeNull();
    expect(screen.getByRole('button', { name: 'Healthy, 2' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
  });

  it('shows a filter-aware stale-readings banner above the table and hides it for current-only views and live recovery', async () => {
    const stale = makeNetwork({
      id: 'Edge Trunk',
      sourceStatus: { vmware: { status: 'stale', error: 'vCenter session expired' } },
    });
    const current = makeNetwork({
      id: 'VM Network',
      sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
    });
    const [networks, setNetworks] = createSignal([stale, current]);

    render(() => (
      <VsphereNetworksTable
        networks={networks()}
        scope={networks()}
        emptyIcon={<span />}
        emptyTitle="No networks"
        emptyDescription="No networks"
      />
    ));

    const banner = () => screen.queryByTestId('vsphere-networks-stale-banner');
    expect(banner()).toBeInTheDocument();
    expect(banner()).toHaveAttribute('role', 'status');
    expect(banner()).toHaveTextContent('Some vSphere network readings are stale.');

    await fireEvent.click(screen.getByRole('button', { name: 'Healthy, 1' }));
    expect(banner()).not.toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: 'All, 2' }));
    expect(banner()).toBeInTheDocument();

    const search = screen.getByPlaceholderText('Search vSphere networks');
    await fireEvent.input(search, { target: { value: 'VM Network' } });
    expect(banner()).not.toBeInTheDocument();

    await fireEvent.input(search, { target: { value: 'no-such-network' } });
    expect(banner()).not.toBeInTheDocument();

    await fireEvent.input(search, { target: { value: '' } });
    expect(banner()).toBeInTheDocument();

    setNetworks([
      makeNetwork({ id: 'Edge Trunk', sourceStatus: { vmware: { status: 'online' } } }),
      current,
    ]);
    expect(banner()).not.toBeInTheDocument();
  });

  it('does not show the stale-readings banner when all networks have current vCenter readings', () => {
    const networks = [
      makeNetwork({
        id: 'VM Network',
        sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
      }),
    ];

    render(() => (
      <VsphereNetworksTable
        networks={networks}
        scope={networks}
        emptyIcon={<span />}
        emptyTitle="No networks"
        emptyDescription="No networks"
      />
    ));

    expect(screen.queryByTestId('vsphere-networks-stale-banner')).not.toBeInTheDocument();
  });

  it('qualifies backend health-stale networks, keeps pending sightings quiet, and matches error text in search', async () => {
    const healthStale = makeNetwork({
      id: 'Core VLAN',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '11m' }] },
    });
    const errored = makeNetwork({
      id: 'Edge Trunk',
      sourceStatus: {
        vmware: { status: 'error', error: 'vCenter session expired' },
      },
    });
    const pending = makeNetwork({
      id: 'Pending VLAN',
      sourceStatus: { vmware: { status: 'pending' } },
    });
    const networks = [healthStale, errored, pending];

    render(() => (
      <VsphereNetworksTable
        networks={networks}
        scope={networks}
        emptyIcon={<span />}
        emptyTitle="No networks"
        emptyDescription="No networks"
      />
    ));

    const row = (name: string) => within(screen.getByText(name, { exact: true }).closest('tr')!);
    expect(screen.getByTestId('vsphere-networks-stale-banner')).toBeInTheDocument();
    expect(row('Core VLAN').getByText('Stale data · 11m')).toBeInTheDocument();
    expect(row('Edge Trunk').getByText('Collection error')).toBeInTheDocument();
    expect(row('Pending VLAN').queryByText('Stale data')).not.toBeInTheDocument();
    expect(row('Pending VLAN').getByTitle('Online')).toBeInTheDocument();

    const search = screen.getByPlaceholderText('Search vSphere networks');
    await fireEvent.input(search, { target: { value: 'session expired' } });
    expect(screen.getByText('Edge Trunk', { exact: true })).toBeInTheDocument();
    expect(screen.queryByText('Core VLAN', { exact: true })).not.toBeInTheDocument();
    expect(screen.queryByText('Pending VLAN', { exact: true })).not.toBeInTheDocument();
  });

  it('names stale vCenter connections longest silence first, deduplicates networks, ticks live, and reacts to filters', async () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 5, 12, 0, 0);
      vi.setSystemTime(now);
      const agoIso = (ms: number) => new Date(now - ms).toISOString();
      const MIN = 60_000;
      const HOUR = 3_600_000;

      const networks = [
        makeNetwork({
          id: 'VM Network',
          vmware: {
            entityType: 'network',
            connectionId: 'vc-live',
            connectionName: 'Live vCenter',
            vcenterHost: 'vcsa-live.local',
          },
          sourceStatus: { vmware: { status: 'online', lastSeen: agoIso(5_000) } },
        }),
        makeNetwork({
          id: 'Prod Trunk A',
          lastSeen: now - 5_000,
          vmware: {
            entityType: 'network',
            connectionId: 'vc-eu',
            connectionName: 'EU vCenter',
            vcenterHost: 'vcsa-eu.local',
          },
          sourceStatus: {
            vmware: { status: 'stale', lastSeen: agoIso(4 * HOUR) },
            agent: { status: 'online', lastSeen: agoIso(5_000) },
          },
        }),
        makeNetwork({
          id: 'Prod Trunk B',
          vmware: {
            entityType: 'network',
            connectionId: 'vc-eu',
            connectionName: 'EU vCenter',
            vcenterHost: 'vcsa-eu.local',
          },
          sourceStatus: { vmware: { status: 'stale', lastSeen: agoIso(2 * HOUR) } },
        }),
        makeNetwork({
          id: 'US vDS',
          vmware: {
            entityType: 'network',
            connectionId: 'vc-us',
            connectionName: 'US vCenter',
            vcenterHost: 'vcsa-us.local',
          },
          sourceStatus: { vmware: { status: 'stale', lastSeen: agoIso(90 * MIN) } },
        }),
        makeNetwork({
          id: 'AP Edge VLAN',
          vmware: {
            entityType: 'network',
            connectionId: 'vc-ap',
            connectionName: 'AP vCenter',
            vcenterHost: 'vcsa-ap.local',
          },
          sourceStatus: { vmware: { status: 'error', lastSeen: agoIso(35 * MIN) } },
        }),
        makeNetwork({
          id: 'DR Backup VLAN',
          vmware: {
            entityType: 'network',
            connectionId: 'vc-dr',
            connectionName: 'DR vCenter',
            vcenterHost: 'vcsa-dr.local',
          },
          sourceStatus: { vmware: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '15m' }] },
        }),
      ];

      render(() => (
        <VsphereNetworksTable
          networks={networks}
          scope={networks}
          emptyIcon={<span />}
          emptyTitle="No networks"
          emptyDescription="No networks"
        />
      ));

      const detail = screen.getByTestId('vsphere-networks-stale-banner-detail');
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent(
        'Last vCenter reading: EU vCenter 4 hours ago, US vCenter 1 hour ago and DR vCenter (no report for 15m).',
      );
      // AP vCenter reports an explicit collection error, so it is named in the
      // separate collections-failed banner instead of the stale one.
      expect(detail).not.toHaveTextContent('AP vCenter');
      expect(screen.getByTestId('vsphere-networks-collection-banner')).toHaveTextContent(
        'Some vSphere network collections failed.',
      );
      const collectionDetail = screen.getByTestId('vsphere-networks-collection-banner-detail');
      expect(collectionDetail).toHaveAttribute('aria-live', 'off');
      expect(collectionDetail).toHaveTextContent('Last vCenter reading: AP vCenter 35 mins ago.');
      expect(collectionDetail).not.toHaveTextContent('EU vCenter');
      expect(detail).not.toHaveTextContent('Live vCenter');
      const apRow = within(screen.getByText('AP Edge VLAN', { exact: true }).closest('tr')!);
      // The row names the failure like the banner does and keeps the reading age.
      expect(apRow.getByText('Collection error · 35m')).toBeInTheDocument();

      vi.advanceTimersByTime(61 * MIN);
      expect(detail).toHaveTextContent(
        'Last vCenter reading: EU vCenter 5 hours ago, US vCenter 2 hours ago and DR vCenter (no report for 15m).',
      );
      expect(collectionDetail).toHaveTextContent('Last vCenter reading: AP vCenter 1 hour ago.');
      expect(apRow.getByText('Collection error · 1h')).toBeInTheDocument();

      const search = screen.getByPlaceholderText('Search vSphere networks');
      await fireEvent.input(search, { target: { value: 'DR Backup VLAN' } });
      expect(screen.queryByTestId('vsphere-networks-collection-banner')).not.toBeInTheDocument();
      expect(screen.getByTestId('vsphere-networks-stale-banner-detail')).toHaveTextContent(
        'Last vCenter reading: DR vCenter (no report for 15m).',
      );
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });

  it('recovers from zero-match filters via inline Reset filters and toolbar Clear filters', async () => {
    const rows = [makeNetwork({ id: 'VM Network', name: 'VM Network' })];
    render(() => (
      <VsphereNetworksTable
        networks={rows}
        scope={rows}
        emptyIcon={<span />}
        emptyTitle="No networks"
        emptyDescription="No networks"
      />
    ));

    const search = screen.getByPlaceholderText('Search vSphere networks');
    await fireEvent.input(search, { target: { value: 'no-such-net-xyz' } });
    expect(screen.getByText('No networks match current filters')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
    expect(screen.getByText('VM Network')).toBeInTheDocument();
    expect((search as HTMLInputElement).value).toBe('');
  });

  it('dims retained host and VM attachment cells on stale/errored networks and routes pending errors to the collection-failed banner without borrowing unrelated ages', () => {
    const fresh = makeNetwork({ id: 'VM Network', name: 'VM Network' });
    const stale = makeNetwork({
      id: 'Edge Trunk',
      name: 'Edge Trunk',
      sourceStatus: { vmware: { status: 'stale', lastSeen: '2026-12-22T08:00:00Z' } },
    });
    const pendingErr = makeNetwork({
      id: 'Storage VLAN',
      name: 'Storage VLAN',
      vmware: {
        ...makeNetwork({ id: 'Storage VLAN' }).vmware!,
        connectionId: 'vc-edge',
        connectionName: 'Edge vCenter',
      },
      sourceStatus: {
        vmware: { status: 'pending', error: 'vCenter auth token expired' },
        agent: { status: 'stale' },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '47m' }] },
    });
    const rows = [fresh, stale, pendingErr];

    const { container } = render(() => (
      <VsphereNetworksTable
        networks={rows}
        scope={rows}
        emptyIcon={<span />}
        emptyTitle="No networks"
        emptyDescription="No networks"
        showToolbar={false}
      />
    ));

    const dimmedCount = (id: string) =>
      [...container.querySelectorAll(`[data-vsphere-network-row="${id}"] td`)].filter((td) =>
        td.className.includes('last-known-reading'),
      ).length;

    expect(dimmedCount('VM Network')).toBe(0);
    expect(dimmedCount('Edge Trunk')).toBe(3);
    expect(dimmedCount('Storage VLAN')).toBe(3);
    expect(container.querySelector('[data-vsphere-network-row="Edge Trunk"]')).toHaveAttribute(
      'data-vsphere-network-metrics-stale',
      'true',
    );

    const pendingRow = container.querySelector<HTMLElement>(
      '[data-vsphere-network-row="Storage VLAN"]',
    )!;
    expect(within(pendingRow).getByText('Collection error')).toHaveAttribute(
      'title',
      'vCenter collection error: vCenter auth token expired',
    );
    expect(within(pendingRow).queryByText(/47m/)).not.toBeInTheDocument();
    expect(screen.getByTestId('vsphere-networks-collection-banner-detail')).toHaveTextContent(
      'Last vCenter reading: Edge vCenter (no reading time reported).',
    );
    expect(screen.getByTestId('vsphere-networks-collection-banner-detail')).not.toHaveTextContent(
      '47m',
    );
  });
});
