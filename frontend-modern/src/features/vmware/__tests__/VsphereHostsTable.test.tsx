import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createSignal } from 'solid-js';

vi.mock('@/components/Workloads/StackedMemoryBar', () => ({
  StackedMemoryBar: () => <div data-testid="stacked-memory-bar" />,
}));

vi.mock('@/components/shared/responsive', () => ({
  ResponsiveMetricCell: () => <div data-testid="responsive-metric-cell" />,
}));

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: {} as Record<string, never> }),
}));
vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    detectionEnabled: () => true,
    getMetricThresholds: () => ({ warning: 80, critical: 85 }),
  }),
}));

import { VsphereHostsTable } from '@/features/vmware/VsphereHostsTable';
import type { Resource } from '@/types/resource';

const makeHost = (overrides: Partial<Resource> & Pick<Resource, 'id'>): Resource =>
  ({
    type: 'agent',
    name: overrides.id,
    displayName: overrides.id,
    status: 'online',
    platformId: 'vmware-1',
    platformType: 'vmware-vsphere',
    platformScopes: ['vmware-vsphere'],
    sourceType: 'api',
    sources: ['vmware-vsphere'],
    lastSeen: 1_700_000_000_000,
    cpu: { current: 12 },
    memory: { current: 40 },
    agent: { osVersion: 'VMware ESXi 8.0.3' },
    vmware: {
      entityType: 'host',
      managedObjectId: overrides.id,
      datacenterName: 'Primary DC',
      clusterName: 'Production',
      powerState: 'poweredOn',
      vcenterHost: 'vcsa.lab.local',
    },
    ...overrides,
  }) as Resource;

afterEach(() => {
  cleanup();
});

describe('VsphereHostsTable', () => {
  it('hides the normal power column on phones while retaining VM count and uptime', () => {
    const { container } = render(() => (
      <VsphereHostsTable
        hosts={[makeHost({ id: 'host-1' })]}
        scope={[makeHost({ id: 'host-1' })]}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    const headers = [...container.querySelectorAll('thead th')];
    expect(headers.find((header) => header.textContent?.includes('Host'))).toHaveClass(
      'platform-table-mobile-w-30',
    );
    expect(headers.find((header) => header.textContent?.includes('Power'))).toHaveClass(
      'hidden',
      'md:table-cell',
    );
    expect(headers.find((header) => header.textContent?.includes('Up'))).toHaveClass('w-[16%]');
  });

  it('shows only exceptional power states beside the host name on phones', () => {
    const poweredOn = makeHost({ id: 'host-on' });
    const poweredOff = makeHost({
      id: 'host-off',
      vmware: { ...makeHost({ id: 'host-off' }).vmware!, powerState: 'poweredOff' },
    });
    const suspended = makeHost({
      id: 'host-suspended',
      vmware: { ...makeHost({ id: 'host-suspended' }).vmware!, powerState: 'suspended' },
    });
    const unknown = makeHost({
      id: 'host-unknown',
      vmware: { ...makeHost({ id: 'host-unknown' }).vmware!, powerState: undefined },
    });

    const { container } = render(() => (
      <VsphereHostsTable
        hosts={[poweredOn, poweredOff, suspended, unknown]}
        scope={[poweredOn, poweredOff, suspended, unknown]}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    expect(
      container.querySelector(
        '[data-vsphere-host-row="host-on"] [data-vsphere-host-power-exception]',
      ),
    ).toBeNull();
    expect(
      container.querySelector(
        '[data-vsphere-host-row="host-off"] [data-vsphere-host-power-exception="off"]',
      ),
    ).toHaveTextContent('Off');
    expect(
      container.querySelector(
        '[data-vsphere-host-row="host-suspended"] [data-vsphere-host-power-exception="suspended"]',
      ),
    ).toHaveTextContent('Suspended');
    expect(
      container.querySelector(
        '[data-vsphere-host-row="host-unknown"] [data-vsphere-host-power-exception="unknown"]',
      ),
    ).toHaveTextContent('Unknown');
  });

  it('treats an impaired vSphere source as degraded for the row indicator and health filter', async () => {
    const healthy = makeHost({ id: 'host-healthy', name: 'esxi-healthy.lab.local' });
    const impaired = makeHost({
      id: 'host-impaired',
      name: 'esxi-impaired.lab.local',
      platformData: {
        sourceStatus: {
          vmware: { status: 'offline' },
        },
      },
    });

    const { container } = render(() => (
      <VsphereHostsTable
        hosts={[healthy, impaired]}
        scope={[healthy, impaired]}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
      />
    ));

    const impairedRow = container.querySelector('[data-vsphere-host-row="host-impaired"]');
    expect(impairedRow).not.toBeNull();
    expect(impairedRow?.querySelector('[title="degraded"]')).not.toBeNull();
    expect(container.querySelector('[data-vsphere-host-row="host-healthy"]')).not.toBeNull();

    await fireEvent.click(
      within(screen.getByRole('group', { name: 'Status' })).getByRole('button', {
        name: /^Attention, \d+$/,
      }),
    );

    expect(container.querySelector('[data-vsphere-host-row="host-impaired"]')).not.toBeNull();
    expect(container.querySelector('[data-vsphere-host-row="host-healthy"]')).toBeNull();
    expect(screen.getByText('1 of 2 hosts')).toBeInTheDocument();
  });

  it('shows Stale data on live stale hosts, preserves offline danger, and clears on live recovery', () => {
    const stale = { vmware: { status: 'stale', error: 'vCenter poll timed out' } };
    const staleHost = makeHost({
      id: 'host-stale',
      name: 'esxi-stale.lab.local',
      sourceStatus: stale,
    });
    const offlineStale = makeHost({
      id: 'host-offline',
      name: 'esxi-offline.lab.local',
      status: 'offline',
      sourceStatus: stale,
      vmware: { ...staleHost.vmware!, powerState: 'poweredOff' },
    });
    const healthyHost = makeHost({ id: 'host-fresh', name: 'esxi-fresh.lab.local' });
    const unknownStale = makeHost({
      id: 'host-unknown',
      sourceStatus: stale,
      vmware: { ...staleHost.vmware!, powerState: undefined },
    });
    const [hosts, setHosts] = createSignal([staleHost, offlineStale, healthyHost, unknownStale]);

    const { container } = render(() => (
      <VsphereHostsTable
        hosts={hosts()}
        scope={hosts()}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    const row = (id: string) => within(container.querySelector(`[data-vsphere-host-row="${id}"]`)!);
    expect(row('host-stale').getByText('Stale data')).toHaveAttribute(
      'title',
      'vCenter has not updated this recently: vCenter poll timed out',
    );
    expect(row('host-stale').getByTitle('degraded')).toHaveClass('bg-amber-500');
    expect(row('host-stale').getByText('Last reported').closest('td')).toHaveTextContent('On');
    expect(row('host-stale').getByText('Last power: On')).toHaveClass('md:hidden');
    expect(row('host-stale').getByTitle('poweredOn')).not.toHaveClass('bg-emerald-500');
    expect(row('host-stale').getByTestId('responsive-metric-cell')).toBeInTheDocument();
    expect(row('host-stale').getByTestId('stacked-memory-bar')).toBeInTheDocument();

    expect(row('host-offline').getByText('Stale data')).toBeInTheDocument();
    expect(row('host-offline').getByTitle('offline')).toHaveClass('bg-red-500');
    expect(row('host-offline').getByText('Last reported').closest('td')).toHaveTextContent('Off');
    expect(row('host-offline').getByTitle('poweredOff')).toHaveClass('bg-red-500');
    expect(row('host-offline').getByText('Last power: Off')).toHaveClass('text-red-800');
    expect(row('host-unknown').queryByText(/Last reported|Last power:/)).not.toBeInTheDocument();
    expect(row('host-unknown').getByTitle('Power state: Unknown')).toHaveTextContent('Unknown');
    expect(row('host-fresh').queryByText('Stale data')).not.toBeInTheDocument();
    expect(row('host-fresh').getByTitle('poweredOn')).toHaveClass('bg-emerald-500');

    setHosts([
      {
        ...staleHost,
        sourceStatus: { vmware: { status: 'online' } },
        platformData: { sourceStatus: stale },
      },
      offlineStale,
      healthyHost,
      unknownStale,
    ]);

    expect(row('host-stale').queryByText('Stale data')).not.toBeInTheDocument();
    expect(row('host-stale').queryByText(/Last reported|Last power:/)).not.toBeInTheDocument();
    expect(row('host-stale').getByTitle('poweredOn')).toHaveClass('bg-emerald-500');
    expect(row('host-stale').getByTitle('online')).toHaveClass('bg-emerald-500');
  });
  it('shows the vCenter column by connection name only when several vCenters are connected', () => {
    const lab = makeHost({ id: 'host-1' });
    lab.vmware = { ...lab.vmware!, connectionId: 'vc-lab', connectionName: 'Lab vCenter' };
    const edge = makeHost({ id: 'host-2' });
    edge.vmware = {
      ...edge.vmware!,
      connectionId: 'vc-edge',
      connectionName: 'Edge vCenter',
      vcenterHost: 'vcsa-edge.lab.local',
    };

    const single = render(() => (
      <VsphereHostsTable
        hosts={[lab]}
        scope={[lab]}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));
    expect(screen.queryByRole('columnheader', { name: /vCenter/ })).not.toBeInTheDocument();
    single.unmount();

    render(() => (
      <VsphereHostsTable
        hosts={[lab, edge]}
        scope={[lab, edge]}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));
    expect(screen.getByRole('columnheader', { name: /vCenter/ })).toBeInTheDocument();
    expect(screen.getByText('Edge vCenter')).toHaveAttribute('title', 'vcsa-edge.lab.local');
    expect(screen.getByText('Lab vCenter')).toBeInTheDocument();
  });

  it('counts VMs per vCenter when two vCenters reuse a host object ID', () => {
    const host = (id: string, connectionId: string) =>
      makeHost({
        id,
        vmware: { ...makeHost({ id }).vmware!, managedObjectId: 'host-12', connectionId },
      });
    const vm = (id: string, connectionId: string) =>
      ({
        ...makeHost({ id }),
        type: 'vm',
        vmware: { entityType: 'vm', managedObjectId: id, runtimeHostId: 'host-12', connectionId },
      }) as Resource;
    const hosts = [host('esxi-lab', 'vc-lab'), host('esxi-edge', 'vc-edge')];
    const { container } = render(() => (
      <VsphereHostsTable
        hosts={hosts}
        scope={[...hosts, vm('vm-1', 'vc-lab'), vm('vm-2', 'vc-lab'), vm('vm-3', 'vc-edge')]}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    const vmsColumn = [...container.querySelectorAll('thead th')].findIndex((header) =>
      header.textContent?.includes('VMs'),
    );
    const vmCount = (id: string) =>
      container.querySelectorAll(`[data-vsphere-host-row="${id}"] > td`)[vmsColumn]?.textContent;
    expect(vmCount('esxi-lab')).toBe('2');
    expect(vmCount('esxi-edge')).toBe('1');
  });

  it('narrows the VMs from a row click and keeps the drawer on the chevron', () => {
    const host = makeHost({ id: 'esxi-01' });
    const onShow = vi.fn();
    const [selectedId, setSelectedId] = createSignal<string | null>(null);
    const { container } = render(() => (
      <VsphereHostsTable
        hosts={[host]}
        scope={[host]}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
        showToolbar={false}
        vmScope={{ sectionId: 'vsphere-vms-section', selectedHostId: selectedId, onShow }}
      />
    ));

    const row = container.querySelector('[data-vsphere-host-row="esxi-01"]')!;
    const chevron = row.querySelector('[data-row-action="true"]')!;
    expect(chevron).not.toHaveClass('sr-only');

    fireEvent.click(row);
    expect(onShow).toHaveBeenCalledWith(host);
    expect(chevron).toHaveAttribute('aria-expanded', 'false');

    const nameButton = screen.getByRole('button', { name: 'Show VMs on esxi-01' });
    expect(nameButton).toHaveAttribute('aria-controls', 'vsphere-vms-section');
    fireEvent.click(nameButton);
    expect(onShow).toHaveBeenCalledTimes(2);

    setSelectedId('esxi-01');
    expect(row).toHaveAttribute('data-summary-row-active', 'true');
    expect(nameButton).toHaveAttribute('aria-pressed', 'true');

    fireEvent.click(chevron);
    expect(chevron).toHaveAttribute('aria-expanded', 'true');
    expect(onShow).toHaveBeenCalledTimes(2);
  });

  it('opens the drawer from a row click where nothing is scoped', () => {
    const host = makeHost({ id: 'esxi-02' });
    const { container } = render(() => (
      <VsphereHostsTable
        hosts={[host]}
        scope={[host]}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    expect(screen.queryByRole('button', { name: /^Show VMs on/ })).toBeNull();
    const row = container.querySelector('[data-vsphere-host-row="esxi-02"]')!;
    fireEvent.click(row);
    expect(row.querySelector('[data-row-action="true"]')).toHaveAttribute('aria-expanded', 'true');
  });

  it('qualifies backend health-stale and collection-errored hosts, keeps pending and agent-only hosts healthy, and indexes error text in search', async () => {
    const healthStale = makeHost({
      id: 'host-health-stale',
      name: 'esxi-health-stale.lab.local',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '14m' }] },
    });
    const errored = makeHost({
      id: 'host-errored',
      name: 'esxi-errored.lab.local',
      sourceStatus: {
        vmware: { status: 'error', error: 'dial tcp 10.0.0.5:443: i/o timeout' },
      },
    });
    const pending = makeHost({
      id: 'host-pending',
      name: 'esxi-pending.lab.local',
      sourceStatus: { vmware: { status: 'pending' } },
    });
    const hybrid = makeHost({
      id: 'host-hybrid',
      name: 'esxi-hybrid.lab.local',
      sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '14m' }] },
    });
    const hosts = [healthStale, errored, pending, hybrid];

    const { container } = render(() => (
      <VsphereHostsTable
        hosts={hosts}
        scope={hosts}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
      />
    ));

    const row = (id: string) => within(container.querySelector(`[data-vsphere-host-row="${id}"]`)!);
    expect(row('host-health-stale').getByText('Stale data · 14m')).toHaveAttribute(
      'title',
      'No vCenter report for 14m — showing the last values received',
    );
    expect(row('host-health-stale').getByTitle('degraded')).toHaveClass('bg-amber-500');
    expect(row('host-health-stale').getByText('Last reported')).toBeInTheDocument();

    expect(row('host-errored').getByText('Collection error')).toHaveAttribute(
      'title',
      'vCenter collection error: dial tcp 10.0.0.5:443: i/o timeout',
    );
    expect(row('host-errored').getByTitle('degraded')).toHaveClass('bg-amber-500');

    expect(row('host-pending').queryByText(/Stale data|Collection error/)).not.toBeInTheDocument();
    expect(row('host-pending').getByTitle('online')).toHaveClass('bg-emerald-500');

    expect(row('host-hybrid').queryByText(/Stale data|Collection error/)).not.toBeInTheDocument();
    expect(row('host-hybrid').getByTitle('online')).toHaveClass('bg-emerald-500');

    const search = screen.getByPlaceholderText('Search ESXi hosts');
    await fireEvent.input(search, { target: { value: 'i/o timeout' } });
    expect(container.querySelector('[data-vsphere-host-row="host-errored"]')).not.toBeNull();
    expect(container.querySelector('[data-vsphere-host-row="host-health-stale"]')).toBeNull();
    expect(container.querySelector('[data-vsphere-host-row="host-pending"]')).toBeNull();

    await fireEvent.input(search, { target: { value: 'collection error' } });
    expect(container.querySelector('[data-vsphere-host-row="host-errored"]')).not.toBeNull();
    expect(container.querySelector('[data-vsphere-host-row="host-hybrid"]')).toBeNull();
  });

  it('ticks vSphere host stale cues live from sourceStatus.vmware.lastSeen and ignores Go zero-time', () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 6, 12, 0, 0);
      vi.setSystemTime(now);
      const staleHost = makeHost({
        id: 'host-live-stale',
        name: 'esxi-live-stale.lab.local',
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
          vmware: { status: 'stale', lastSeen: new Date(now - 25 * 60_000).toISOString() },
        },
      });
      const zeroTimeHost = makeHost({
        id: 'host-zero-stale',
        name: 'esxi-zero-stale.lab.local',
        sourceStatus: {
          vmware: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
      });

      const { container } = render(() => (
        <VsphereHostsTable
          hosts={[staleHost, zeroTimeHost]}
          scope={[staleHost, zeroTimeHost]}
          emptyIcon={<span />}
          emptyTitle="No hosts"
          emptyDescription="No hosts"
          showToolbar={false}
        />
      ));

      const staleRow = within(
        container.querySelector('[data-vsphere-host-row="host-live-stale"]')!,
      );
      const zeroRow = within(container.querySelector('[data-vsphere-host-row="host-zero-stale"]')!);
      expect(staleRow.getByText('Stale data · 25m')).toHaveAttribute(
        'title',
        'vCenter has not updated this recently (last report 25m ago)',
      );
      expect(zeroRow.getByText('Stale data')).toHaveAttribute(
        'title',
        'vCenter has not updated this recently',
      );

      vi.advanceTimersByTime(60_000);
      expect(staleRow.getByText('Stale data · 26m')).toHaveAttribute(
        'title',
        'vCenter has not updated this recently (last report 26m ago)',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('recovers from zero-match search and status filters via Reset filters and toolbar Clear filters', async () => {
    const hosts = [makeHost({ id: 'esxi-01', name: 'esxi-01.lab.local' })];
    render(() => (
      <VsphereHostsTable
        hosts={hosts}
        scope={hosts}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
      />
    ));

    const search = screen.getByPlaceholderText('Search ESXi hosts');
    await fireEvent.input(search, { target: { value: 'no-such-host-xyz' } });
    expect(screen.getByText('No hosts match current filters')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
    expect(screen.getByText('esxi-01.lab.local')).toBeInTheDocument();
    expect((search as HTMLInputElement).value).toBe('');
  });

  it('dims retained metrics on stale and pending-error ESXi hosts while keeping live hybrid Pulse Agent host metrics undimmed', () => {
    const healthy = makeHost({ id: 'host-fresh', name: 'esxi-fresh.lab.local' });
    const stale = makeHost({
      id: 'host-stale',
      name: 'esxi-stale.lab.local',
      sourceStatus: { vmware: { status: 'stale', lastSeen: '2026-12-22T08:00:00Z' } },
    });
    const pendingError = makeHost({
      id: 'host-pending-err',
      name: 'esxi-pending-err.lab.local',
      sourceStatus: {
        vmware: { status: 'pending', error: 'dial tcp 10.0.0.5:443: connection refused' },
        agent: { status: 'stale' },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '47m' }] },
    });
    const hybrid = makeHost({
      id: 'host-hybrid',
      name: 'esxi-hybrid.lab.local',
      sourceStatus: {
        vmware: { status: 'stale', lastSeen: '2026-12-22T08:00:00Z' },
        agent: { status: 'connected', lastSeen: '2026-12-22T08:25:00Z' },
      },
      agent: { osVersion: 'VMware ESXi 8.0.3', stale: false },
    });
    const hosts = [healthy, stale, pendingError, hybrid];

    const { container } = render(() => (
      <VsphereHostsTable
        hosts={hosts}
        scope={hosts}
        emptyIcon={<span />}
        emptyTitle="No hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    const dimmedCount = (id: string) =>
      [...container.querySelectorAll(`[data-vsphere-host-row="${id}"] td`)].filter((td) =>
        td.className.includes('last-known-reading'),
      ).length;

    expect(container.querySelector('[data-vsphere-host-row="host-fresh"]')).not.toHaveAttribute(
      'data-vsphere-host-metrics-stale',
    );
    expect(dimmedCount('host-fresh')).toBe(0);

    expect(container.querySelector('[data-vsphere-host-row="host-stale"]')).toHaveAttribute(
      'data-vsphere-host-metrics-stale',
      'all',
    );
    expect(dimmedCount('host-stale')).toBe(5);

    const pendingRow = container.querySelector<HTMLElement>(
      '[data-vsphere-host-row="host-pending-err"]',
    )!;
    expect(pendingRow).toHaveAttribute('data-vsphere-host-metrics-stale', 'all');
    expect(dimmedCount('host-pending-err')).toBe(5);
    expect(within(pendingRow).getByText('Collection error')).toHaveAttribute(
      'title',
      'vCenter collection error: dial tcp 10.0.0.5:443: connection refused',
    );
    expect(within(pendingRow).queryByText(/47m/)).not.toBeInTheDocument();

    expect(container.querySelector('[data-vsphere-host-row="host-hybrid"]')).toHaveAttribute(
      'data-vsphere-host-metrics-stale',
      'vcenter-only',
    );
    expect(dimmedCount('host-hybrid')).toBe(2);
  });
});
