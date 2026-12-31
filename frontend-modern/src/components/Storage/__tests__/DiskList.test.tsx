import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AlertsAPI } from '@/api/alerts';
import type { AlertConfig } from '@/types/alerts';
import type { Resource } from '@/types/resource';
import { DiskList } from '@/components/Storage/DiskList';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { eventBus } from '@/stores/events';

vi.mock('@/components/Storage/DiskDrawer', () => ({
  DiskDrawer: (props: { disk: Resource; onClose: () => void }) => (
    <div data-testid="disk-detail">
      {props.disk.id}
      <button type="button" onClick={() => props.onClose()}>
        Close drawer
      </button>
    </div>
  ),
}));

const buildNode = (id: string, name: string): Resource =>
  ({
    id,
    type: 'agent',
    name,
    displayName: name,
    platformId: 'cluster-main',
    platformType: 'proxmox-pve',
    sourceType: 'api',
    status: 'online',
    lastSeen: Date.now(),
    platformData: { proxmox: { instance: 'cluster-main' } },
  }) as unknown as Resource;

const buildDisk = (
  id: string,
  nodeName: string,
  overrides: Partial<Resource['physicalDisk']> = {},
): Resource =>
  ({
    id,
    type: 'physical_disk',
    name: id,
    displayName: id,
    platformId: 'cluster-main',
    platformType: 'proxmox-pve',
    sourceType: 'api',
    status: 'online',
    parentId: `node-${nodeName}`,
    lastSeen: Date.now(),
    metricsTarget: { resourceType: 'disk', resourceId: `agent-${nodeName}:${id}` },
    identity: { hostname: nodeName },
    canonicalIdentity: { hostname: nodeName },
    platformData: {
      proxmox: { nodeName, instance: 'cluster-main' },
    },
    physicalDisk: {
      devPath: `/dev/${id}`,
      model: `Disk ${id}`,
      serial: `SERIAL-${id}`,
      diskType: 'sata',
      sizeBytes: 2_000_000_000_000,
      health: 'PASSED',
      temperature: 41,
      storageRole: 'parity',
      storageGroup: 'Tower Array',
      ...overrides,
    },
  }) as unknown as Resource;

describe('DiskList', () => {
  const renderDiskList = (props: {
    disks: Resource[];
    nodes: Resource[];
    selectedNode: string | null;
    searchTerm: string;
    getDiskAlertResourceIds?: (disk: Resource) => string[];
    hasActiveFilters?: boolean;
    onResetFilters?: () => void;
  }) =>
    render(() => {
      const [selectedDiskId, setSelectedDiskId] = createSignal<string | null>(null);
      return (
        <DiskList
          disks={props.disks}
          getDiskAlertResourceIds={props.getDiskAlertResourceIds}
          nodes={props.nodes}
          selectedNode={props.selectedNode}
          searchTerm={props.searchTerm}
          selectedDiskId={selectedDiskId()}
          onSelectedDiskChange={setSelectedDiskId}
          hasActiveFilters={props.hasActiveFilters}
          onResetFilters={props.onResetFilters}
        />
      );
    });

  afterEach(() => {
    cleanup();
  });

  it('shows a retained temperature as last known, not as a live threshold reading', async () => {
    const withTemperature = (collection: NonNullable<Resource['physicalDisk']>['collection']) =>
      buildDisk('sda', 'tower', { diskType: 'sata', temperature: 72, collection });
    const [disks, setDisks] = createSignal([
      withTemperature({ temperature: { state: 'available', source: 'host_agent' } }),
    ]);
    const view = render(() => (
      <DiskList
        disks={disks()}
        nodes={[]}
        selectedNode={null}
        searchTerm=""
        selectedDiskId={null}
        onSelectedDiskChange={() => {}}
      />
    ));
    const reading = () =>
      view.container.querySelector<HTMLElement>(
        '[data-row-id="sda"] td[data-storage-column="temp"] [data-temperature-reading]',
      )!;

    expect(reading()).toHaveAttribute('data-temperature-reading', 'current');
    expect(reading()).toHaveClass('text-red-700');
    expect(reading()).not.toHaveAttribute('title');
    expect(reading()).toHaveTextContent(/^72°C$/);

    // The same row, retained after its host agent stopped reporting.
    setDisks([
      withTemperature({
        temperature: {
          state: 'unavailable',
          source: 'host_agent',
          reason: 'host agent stopped reporting',
        },
      }),
    ]);
    await waitFor(() =>
      expect(reading()).toHaveAttribute('data-temperature-reading', 'last-known'),
    );
    expect(reading()).toHaveClass('text-muted');
    expect(reading().className).not.toMatch(/text-(red|amber|green)-/);
    expect(reading()).toHaveAttribute(
      'title',
      'Last known reading, not current: host agent stopped reporting',
    );
    expect(reading()).toHaveTextContent('72°C, last known');

    // A source that predates collection state still reads as current.
    setDisks([withTemperature(undefined)]);
    await waitFor(() => expect(reading()).toHaveAttribute('data-temperature-reading', 'current'));
    expect(reading()).toHaveClass('text-red-700');
  });

  it('refreshes keyed disk rows without losing the expanded detail or keyboard focus', async () => {
    const initial = buildDisk('sda', 'tower', { diskType: 'ssd', wearout: 96 });
    const [disks, setDisks] = createSignal([initial]);
    const [selectedDiskId, setSelectedDiskId] = createSignal<string | null>('sda');
    const view = render(() => (
      <DiskList
        disks={disks()}
        nodes={[]}
        selectedNode={null}
        searchTerm=""
        selectedDiskId={selectedDiskId()}
        onSelectedDiskChange={setSelectedDiskId}
      />
    ));
    const row = view.container.querySelector('[data-row-id="sda"]')!;
    const detail = screen.getByTestId('disk-detail');
    const disclosure = within(row as HTMLElement).getByRole('button');
    disclosure.focus();
    const initialControls = disclosure.getAttribute('aria-controls');

    setDisks([
      {
        ...buildDisk('sda', 'archive', {
          model: 'Replacement SSD',
          devPath: '/dev/sdz',
          diskType: 'ssd',
          wearout: 4,
          sizeBytes: 4_000_000_000_000,
          temperature: 63,
          storageRole: 'cache_pool',
          storageGroup: 'Archive Pool',
          health: 'FAILED',
          risk: {
            level: 'critical',
            reasons: [{ code: 'smart-failed', severity: 'critical', summary: 'SMART failed.' }],
          },
        }),
        metricsTarget: { resourceType: 'disk', resourceId: 'disk:archive:sdz' },
      },
    ]);

    await waitFor(() =>
      expect(within(row as HTMLElement).getByText('Replace Now')).toBeInTheDocument(),
    );
    for (const text of [
      'Replacement SSD',
      '/dev/sdz',
      'archive',
      'Cache Pool',
      'Archive Pool',
      '4%',
      '63°C',
    ]) {
      expect(within(row as HTMLElement).getByText(text)).toBeInTheDocument();
    }
    expect(within(row as HTMLElement).getByText('SMART failed.')).toBeVisible();
    expect(disclosure).toHaveAccessibleName('Collapse Replacement SSD · /dev/sdz · archive');
    expect(within(row as HTMLElement).getByText('Replace Now')).toHaveAttribute(
      'title',
      'SMART failed.',
    );
    expect(within(row as HTMLElement).getByText('3.64 TB')).toBeInTheDocument();
    expect(screen.queryByText('Healthy')).not.toBeInTheDocument();
    expect(screen.queryByText('96%')).not.toBeInTheDocument();
    expect(view.container.querySelector('[data-row-id="sda"]')).toBe(row);
    expect(screen.getByTestId('disk-detail')).toBe(detail);
    expect(document.activeElement).toBe(disclosure);
    expect(disclosure.getAttribute('aria-label')).toContain('Replacement SSD');
    expect(row).toHaveAttribute('data-summary-series-id', 'disk:archive:sdz');
    expect(disclosure.getAttribute('aria-controls')).not.toBe(initialControls);
    expect(
      view.container.querySelector('[data-inline-detail-for="disk:archive:sdz"]'),
    ).not.toBeNull();
    expect(document.getElementById(disclosure.getAttribute('aria-controls')!)).not.toBeNull();
  });

  it('removes obsolete readings and fault styling when a keyed snapshot stops reporting them', async () => {
    const [disks, setDisks] = createSignal([
      buildDisk('sda', 'tower', {
        health: 'FAILED',
        diskType: 'ssd',
        wearout: 4,
        temperature: 63,
        risk: {
          level: 'critical',
          reasons: [{ code: 'smart-failed', severity: 'critical', summary: 'SMART failed.' }],
        },
      }),
    ]);
    const view = render(() => (
      <DiskList
        disks={disks()}
        nodes={[]}
        selectedNode={null}
        searchTerm=""
        selectedDiskId={null}
        onSelectedDiskChange={() => {}}
      />
    ));
    const row = view.container.querySelector('[data-row-id="sda"]')!;
    expect(within(row as HTMLElement).getByText('Replace Now')).toHaveClass('text-red-700');
    setDisks([
      buildDisk('sda', 'tower', {
        health: 'UNKNOWN',
        diskType: '',
        wearout: -1,
        temperature: 0,
        sizeBytes: 0,
        storageRole: '',
        storageGroup: '',
        model: '',
        devPath: '',
      }),
    ]);
    await waitFor(() =>
      expect(within(row as HTMLElement).getByText('Unknown')).toBeInTheDocument(),
    );
    for (const text of ['Replace Now', 'SMART failed.', '4%', '63°C', 'Parity', 'Tower Array']) {
      expect(within(row as HTMLElement).queryByText(text)).not.toBeInTheDocument();
    }
    expect(within(row as HTMLElement).getByText('Unknown')).not.toHaveClass('text-red-700');
    expect(within(row as HTMLElement).getByText('sda')).toBeInTheDocument();
    for (const column of ['temp', 'life', 'size', 'device', 'role', 'parent']) {
      expect(row.querySelector(`td[data-storage-column="${column}"]`)).toHaveTextContent('—');
    }
    expect(view.container.querySelector('[data-row-id="sda"]')).toBe(row);
  });

  it('keeps the attention filter and row health consistent during live updates and recovery', async () => {
    const [disks, setDisks] = createStore({ items: [buildDisk('sda', 'tower')] });
    const [healthFilter, setHealthFilter] = createSignal<'all' | 'attention'>('all');
    const view = render(() => (
      <DiskList
        disks={disks.items}
        nodes={[]}
        selectedNode={null}
        searchTerm=""
        healthFilter={healthFilter()}
        selectedDiskId={null}
        onSelectedDiskChange={() => {}}
      />
    ));
    const row = view.container.querySelector('[data-row-id="sda"]');
    setDisks(
      'items',
      reconcile([buildDisk('sda', 'tower', { smart: { pendingSectors: 2 }, temperature: 52 })]),
    );
    await waitFor(() => expect(screen.getByText('Needs Attention')).toBeInTheDocument());
    expect(view.container.querySelector('[data-row-id="sda"]')).toBe(row);
    setHealthFilter('attention');
    expect(screen.getByText('Needs Attention')).toBeInTheDocument();
    setDisks('items', reconcile([buildDisk('sda', 'tower')]));
    await waitFor(() => expect(screen.getByText('No disks need attention')).toBeInTheDocument());
    setHealthFilter('all');
    await waitFor(() => expect(screen.getByText('Healthy')).toBeInTheDocument());
    expect(screen.queryByText('52°C')).not.toBeInTheDocument();
  });

  it.each([
    [354, 'disk'],
    [810, 'disk'],
    [1240, 'device'],
  ] as const)('distinguishes identical models by device and host at %i px', (width, column) => {
    const size = vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(width);
    try {
      const model = 'Mirror SSD';
      const { container } = renderDiskList({
        disks: [
          buildDisk('c', 'rack-bravo', { model, devPath: '/dev/sda' }),
          buildDisk('b', 'rack-alpha', { model, devPath: '/dev/sdb' }),
          buildDisk('a', 'rack-alpha', { model, devPath: '/dev/sda' }),
        ],
        nodes: [],
        selectedNode: null,
        searchTerm: '',
      });
      const grouped = width === 354;
      if (grouped) {
        expect(screen.getByRole('columnheader', { name: 'Disk / Host' })).toHaveAttribute(
          'colspan',
          '2',
        );
      } else {
        expect(screen.getByRole('columnheader', { name: 'Disk' })).toBeInTheDocument();
        expect(screen.getByRole('columnheader', { name: 'Host' })).toBeInTheDocument();
      }
      const rows = [...container.querySelectorAll<HTMLElement>('[data-row-id]')];
      expect(rows.map((row) => row.dataset.rowId)).toEqual(['a', 'b', 'c']);
      for (const [index, row] of rows.entries()) {
        const host = index === 2 ? 'rack-bravo' : 'rack-alpha';
        const device = index === 1 ? '/dev/sdb' : '/dev/sda';
        const cells = within(row);
        expect(cells.getByText(device).closest('td')).toHaveAttribute(
          'data-storage-column',
          column,
        );
        expect(cells.getByText(host)).not.toHaveClass('truncate');
        expect(cells.getByText(host).closest('td')).toHaveAttribute(
          'data-storage-column',
          grouped ? 'disk' : 'host',
        );
        expect(cells.getByRole('button')).toHaveAccessibleName(
          `Expand ${model} · ${device} · ${host}`,
        );
        expect(cells.getByText('Healthy')).toBeVisible();
        expect(row.querySelector('[data-disk-health-reason]')).toBeNull();
      }

      const action = within(rows[1]).getByRole('button');
      action.focus();
      fireEvent.keyDown(action, { key: 'Enter' });
      expect(screen.getByTestId('disk-detail')).toHaveTextContent('b');
      expect(action).toHaveAccessibleName('Collapse Mirror SSD · /dev/sdb · rack-alpha');
      fireEvent.keyDown(action, { key: ' ' });
      expect(screen.queryByTestId('disk-detail')).toBeNull();
      expect(action).toHaveFocus();
    } finally {
      size.mockRestore();
    }
  });

  it('uses the reported serial, WWN or inventory name when a device path is missing', () => {
    const base = { model: 'Mirror SSD', devPath: '', serial: '', health: 'UNKNOWN' };
    renderDiskList({
      disks: [
        buildDisk('bay1', 'tower', { ...base, serial: 'SN-001' }),
        buildDisk('bay2', 'tower', { ...base, wwn: '5000c50000000002' }),
        buildDisk('bay3', 'tower', base),
        buildDisk('/dev/sdz', 'tower', { model: '', devPath: '/dev/sdz' }),
      ],
      nodes: [],
      selectedNode: null,
      searchTerm: '',
    });
    // The inventory name itself can be the path on disks with no reported model.
    expect(screen.getByText('/dev/sdz')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Expand /dev/sdz · tower' })).toBeVisible();
    for (const identity of ['Serial SN-001', 'WWN 5000c50000000002', 'bay3']) {
      const row = screen.getByText(identity).closest('tr')!;
      expect(within(row).getByRole('button')).toHaveAccessibleName(
        `Expand Mirror SSD · ${identity} · tower`,
      );
      expect(within(row).getByText('Unknown')).toBeVisible();
      expect(row.querySelector('[data-disk-health-reason]')).toBeNull();
    }
  });

  it('keeps the verdict separate from its visible reason in the operational grid', () => {
    renderDiskList({
      disks: [
        buildDisk('sda', 'tower', {
          risk: {
            level: 'warning',
            reasons: [
              {
                code: 'pending-sectors',
                severity: 'warning',
                summary: 'Pending sectors detected.',
              },
            ],
          },
        }),
      ],
      nodes: [buildNode('node-tower', 'tower')],
      selectedNode: null,
      searchTerm: '',
    });

    expect(screen.getByRole('columnheader', { name: 'Disk / Host' })).toHaveAttribute(
      'colspan',
      '2',
    );
    expect(screen.getByRole('table')).toHaveAttribute('data-storage-table', 'physical-disks');
    expect(screen.getByRole('table')).toHaveAttribute('data-storage-layout', 'compact');
    expect(screen.getByRole('columnheader', { name: 'Device' })).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Device' })).toHaveAttribute(
      'data-storage-column',
      'device',
    );
    expect(screen.queryByRole('columnheader', { name: 'Host' })).toBeNull();
    expect(screen.getByRole('columnheader', { name: 'SSD life remaining' })).toBeInTheDocument();
    expect(screen.queryByRole('columnheader', { name: 'Source' })).not.toBeInTheDocument();
    expect(screen.getByText('Disk sda')).toBeInTheDocument();
    expect(screen.getByText('/dev/sda')).toBeInTheDocument();
    expect(screen.getByText('tower')).toBeInTheDocument();
    expect(screen.getByText('Parity')).toBeInTheDocument();
    expect(screen.getByText('Tower Array')).toBeInTheDocument();
    expect(screen.getByText('Needs Attention')).toBeInTheDocument();
    const reason = screen.getByText('Pending sectors detected.');
    expect(reason).toBeVisible();
    expect(reason.closest('td')).toHaveAttribute('data-storage-column', 'disk');
    expect(screen.getByText('Needs Attention').closest('td')).not.toHaveTextContent(
      reason.textContent!,
    );
    expect(screen.queryByTestId('disk-detail')).toBeNull();
    expect(screen.getByText('Needs Attention')).toHaveAttribute(
      'title',
      'Pending sectors detected.',
    );
  });

  it('says a disk that is only hot is running hot, not due for replacement', () => {
    const view = renderDiskList({
      disks: [
        buildDisk('sda', 'pve3', {
          model: 'Crucial MX500 2TB',
          diskType: 'sata',
          wearout: 95,
          temperature: 56,
        }),
        buildDisk('sdb', 'pve3', {
          temperature: 72,
          smart: { pendingSectors: 2 },
          risk: {
            level: 'critical',
            reasons: [
              {
                code: 'pending_sectors',
                severity: 'critical',
                summary: 'Pending sectors detected (2)',
              },
            ],
          },
        }),
        buildDisk('nvme0n1', 'pve3', {
          model: 'Samsung 990 PRO',
          diskType: 'nvme',
          temperature: 63,
        }),
      ],
      nodes: [buildNode('node-pve3', 'pve3')],
      selectedNode: null,
      searchTerm: '',
    });

    const rows = Array.from(view.container.querySelectorAll('[data-row-id]'));
    // The disk that needs replacing sorts above the one that needs cooling.
    expect(rows.map((row) => row.getAttribute('data-row-id'))).toEqual(['sdb', 'sda', 'nvme0n1']);
    const hotRow = within(rows[1] as HTMLElement);
    expect(hotRow.queryByText('Replace Now')).not.toBeInTheDocument();
    expect(hotRow.getByText('Running Hot')).toHaveClass(
      'platform-table-label-full',
      'text-red-700',
    );
    expect(hotRow.getByText('Running Hot')).toHaveAttribute(
      'title',
      'Disk temperature is 56°C, at or above its 55°C alert threshold.',
    );
    expect(
      hotRow.getByText('Disk temperature is 56°C, at or above its 55°C alert threshold.'),
    ).toBeVisible();
    expect(hotRow.getByText('Hot')).toHaveClass('platform-table-label-compact', 'text-red-700');
    // The Temp cell beside it reads red too: the same SATA alert trigger.
    expect(hotRow.getByText('56°C')).toHaveClass('text-red-700');
    const failingRow = within(rows[0] as HTMLElement);
    expect(failingRow.getByText('Replace Now')).toHaveAttribute(
      'title',
      'Pending sectors detected (2)',
    );
    // An NVMe at 63C is under its 70C trigger and its 65C warning colour.
    const nvmeRow = within(rows[2] as HTMLElement);
    expect(nvmeRow.getByText('Healthy')).toBeInTheDocument();
    expect(nvmeRow.getByText('63°C')).toHaveClass('text-green-700');
  });

  it('follows a disk from warm to hot and back to healthy', async () => {
    const [disks, setDisks] = createStore({
      items: [buildDisk('sda', 'pve3', { temperature: 52 })],
    });
    const [healthFilter, setHealthFilter] = createSignal<'all' | 'critical'>('all');
    const view = render(() => (
      <DiskList
        disks={disks.items}
        nodes={[]}
        selectedNode={null}
        searchTerm=""
        healthFilter={healthFilter()}
        selectedDiskId={null}
        onSelectedDiskChange={() => {}}
      />
    ));
    const row = () => view.container.querySelector('[data-row-id="sda"]') as HTMLElement | null;
    // Warm: the Temp cell warns in amber, the verdict stays Healthy.
    expect(within(row()!).getByText('52°C')).toHaveClass('text-amber-700');
    expect(within(row()!).getByText('Healthy')).toBeInTheDocument();
    setHealthFilter('critical');
    await waitFor(() => expect(row()).toBeNull());

    setDisks('items', reconcile([buildDisk('sda', 'pve3', { temperature: 56 })]));
    await waitFor(() => expect(row()).not.toBeNull());
    expect(within(row()!).getByText('Running Hot')).toHaveClass('text-red-700');

    setHealthFilter('all');
    setDisks('items', reconcile([buildDisk('sda', 'pve3', { temperature: 41 })]));
    await waitFor(() => expect(within(row()!).getByText('Healthy')).toBeInTheDocument());
    expect(within(row()!).queryByText('Running Hot')).not.toBeInTheDocument();
  });

  it('judges heat by the NVMe trigger the user raised in Alerts', async () => {
    const getConfig = vi.spyOn(AlertsAPI, 'getConfig').mockResolvedValue({
      enabled: true,
      activationState: 'active',
      agentDefaults: { diskTemperature: { trigger: 55, clear: 50 } },
      diskTempByType: {
        nvme: { trigger: 75, clear: 70 },
        sas: { trigger: 65, clear: 60 },
        sata: { trigger: 55, clear: 50 },
      },
    } as unknown as AlertConfig);
    try {
      const view = renderDiskList({
        disks: [buildDisk('nvme0n1', 'pve3', { diskType: 'nvme', temperature: 72 })],
        nodes: [],
        selectedNode: null,
        searchTerm: '',
      });
      const row = () =>
        within(view.container.querySelector('[data-row-id="nvme0n1"]') as HTMLElement);
      // Factory thresholds until the user's configuration loads: 72C passes
      // the 70C NVMe trigger.
      expect(row().getByText('Running Hot')).toBeInTheDocument();
      expect(row().getByText('72°C')).toHaveClass('text-red-700');

      await useAlertsActivation().refreshConfig();
      await waitFor(() => expect(row().getByText('Healthy')).toBeInTheDocument());
      expect(row().getByText('72°C')).toHaveClass('text-amber-700');
    } finally {
      getConfig.mockRestore();
      eventBus.emit('org_switched', 'default');
    }
  });

  it('judges each disk by the Disk Temp override of the machine that reports it', async () => {
    const getConfig = vi.spyOn(AlertsAPI, 'getConfig').mockResolvedValue({
      enabled: true,
      activationState: 'active',
      agentDefaults: { diskTemperature: { trigger: 55, clear: 50 } },
      diskTempByType: { nvme: { trigger: 70, clear: 65 } },
      overrides: {
        'host-pve3': { diskTemperature: { trigger: 80, clear: 75 } },
        'host-pve5': { disabled: true },
      },
    } as unknown as AlertConfig);
    try {
      const view = renderDiskList({
        disks: [
          buildDisk('nvme-pve3', 'pve3', { diskType: 'nvme', temperature: 72 }),
          buildDisk('nvme-pve4', 'pve4', { diskType: 'nvme', temperature: 72 }),
          buildDisk('nvme-pve5', 'pve5', { diskType: 'nvme', temperature: 72 }),
        ],
        nodes: [],
        selectedNode: null,
        searchTerm: '',
        getDiskAlertResourceIds: (disk) => [`host-${disk.parentId?.replace('node-', '')}`],
      });
      const row = (id: string) =>
        within(view.container.querySelector(`[data-row-id="${id}"]`) as HTMLElement);

      await useAlertsActivation().refreshConfig();
      // pve3's 80C override puts 72C under its warning band: healthy and green.
      await waitFor(() => expect(row('nvme-pve3').getByText('Healthy')).toBeInTheDocument());
      expect(row('nvme-pve3').getByText('72°C')).toHaveClass('text-green-700');
      // pve4 has no override, so the 70C NVMe trigger judges its disk.
      expect(row('nvme-pve4').getByText('Running Hot')).toBeInTheDocument();
      expect(row('nvme-pve4').getByText('72°C')).toHaveClass('text-red-700');
      // pve5's alerts are switched off, so its disk is never judged hot.
      expect(row('nvme-pve5').queryByText('Running Hot')).not.toBeInTheDocument();
      expect(row('nvme-pve5').getByText('Healthy')).toBeInTheDocument();
    } finally {
      getConfig.mockRestore();
      eventBus.emit('org_switched', 'default');
    }
  });

  it('renders SSD life and falls back to the Proxmox usage string under the Usage header', () => {
    renderDiskList({
      disks: [
        buildDisk('sda', 'tower', {
          diskType: 'ssd',
          wearout: 96,
          storageGroup: '',
          used: 'ZFS',
          storageRole: '',
        }),
      ],
      nodes: [buildNode('node-tower', 'tower')],
      selectedNode: null,
      searchTerm: '',
    });

    expect(screen.getByText('96%')).toBeInTheDocument();
    expect(screen.getByText('ZFS')).toBeInTheDocument();
  });

  it('filters disks by search term and supports row expansion', () => {
    renderDiskList({
      disks: [buildDisk('sda', 'tower'), buildDisk('sdb', 'tower', { model: 'Cache SSD' })],
      nodes: [buildNode('node-tower', 'tower')],
      selectedNode: null,
      searchTerm: 'cache',
    });

    expect(screen.queryByText('Disk sda')).not.toBeInTheDocument();
    expect(screen.getByText('Cache SSD')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Cache SSD'));
    expect(screen.getByTestId('disk-detail')).toHaveTextContent('sdb');
  });

  it('opens the disk drawer in the shared inline detail row its disclosure controls', () => {
    const [selectedDiskId, setSelectedDiskId] = createSignal<string | null>(null);
    const onSelectedDiskChange = vi.fn((id: string | null) => setSelectedDiskId(id));
    render(() => (
      <DiskList
        disks={[buildDisk('sda', 'tower')]}
        nodes={[]}
        selectedNode={null}
        searchTerm=""
        selectedDiskId={selectedDiskId()}
        onSelectedDiskChange={onSelectedDiskChange}
      />
    ));

    const row = document.querySelector('[data-row-id="sda"]') as HTMLElement;
    const disclosure = within(row).getByRole('button');
    fireEvent.click(disclosure);
    const drawer = screen.getByTestId('disk-detail');
    const cell = drawer.closest('td')!;
    expect(cell.id).toBe(disclosure.getAttribute('aria-controls'));
    expect(cell.closest('tr')).toHaveAttribute(
      'data-inline-detail-for',
      row.getAttribute('data-summary-series-id'),
    );
    // The shared detail row caps its content to the table width on phones.
    expect(drawer.parentElement).toHaveClass('max-w-[100cqi]');

    fireEvent.click(within(drawer).getByRole('button', { name: 'Close drawer' }));
    expect(onSelectedDiskChange).toHaveBeenLastCalledWith(null);
    expect(screen.queryByTestId('disk-detail')).toBeNull();
  });

  it('renders canonical Settings Infrastructure guidance for empty physical disks', () => {
    renderDiskList({
      disks: [],
      nodes: [buildNode('node-tower', 'tower')],
      selectedNode: null,
      searchTerm: '',
    });

    expect(screen.getByText('Physical disk monitoring requirements:')).toBeInTheDocument();
    expect(
      screen.getByText(
        'Enable "Monitor physical disk health (SMART)" in Settings → Infrastructure for the Proxmox node',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Settings → Infrastructure → Proxmox/)).not.toBeInTheDocument();

    cleanup();
    renderDiskList({
      disks: [],
      nodes: [],
      selectedNode: null,
      searchTerm: '',
    });

    expect(
      screen.getByText(
        'No Proxmox nodes configured. Add Proxmox VE in Settings → Infrastructure to monitor physical disks.',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Add a Proxmox VE cluster in Settings/)).not.toBeInTheDocument();
  });

  it('keeps api-backed TrueNAS disks on the canonical physical-disk surface even without hardware ids', () => {
    renderDiskList({
      disks: [
        {
          ...buildDisk('sda', 'truenas-main', {
            model: 'Seagate IronWolf',
            serial: '',
            wwn: '',
          }),
          platformType: 'truenas',
          metricsTarget: { resourceType: 'disk', resourceId: 'disk:truenas-main:sda' },
          sourceType: 'api',
          identity: { hostname: 'truenas-main' },
          canonicalIdentity: { hostname: 'truenas-main' },
          platformData: {
            sources: ['truenas'],
            physicalDisk: {
              serial: '',
              wwn: '',
            },
          },
        } as Resource,
      ],
      nodes: [
        {
          ...buildNode('truenas-main', 'truenas-main'),
          platformType: 'truenas',
        } as Resource,
      ],
      selectedNode: null,
      searchTerm: '',
    });

    expect(screen.getByText('truenas-main')).toBeInTheDocument();
    fireEvent.click(screen.getByText('Seagate IronWolf'));
    expect(screen.getByTestId('disk-detail')).toHaveTextContent('sda');
  });

  it('uses the Usage column header and prefers human-readable Proxmox node display names', () => {
    const disk = {
      ...buildDisk('nvme0', 'pve20', {
        model: 'Crucial MX500 2TB',
        storageGroup: '',
        used: 'ext4',
      }),
      parentId: 'agent-research-d',
      parentName: 'Research D',
      proxmox: {
        nodeName: 'pve20',
        nodeDisplayName: 'Research D',
        instance: 'Research',
      },
    } as unknown as Resource;
    const node = {
      ...buildNode('agent-research-d', 'Research D'),
      proxmox: { nodeName: 'pve20', nodeDisplayName: 'Research D', instance: 'Research' },
    } as unknown as Resource;

    renderDiskList({
      disks: [disk],
      nodes: [node],
      selectedNode: null,
      searchTerm: '',
    });

    expect(screen.getByRole('columnheader', { name: 'Usage' })).toBeInTheDocument();
    expect(screen.queryByRole('columnheader', { name: /Belongs/i })).toBeNull();
    const hostCell = screen.getByText('Research D');
    expect(hostCell).toBeInTheDocument();
    expect(hostCell).toHaveAttribute('title', 'Research D (pve20)');
    expect(screen.queryByText('pve20')).toBeNull();
    expect(screen.getByText('ext4')).toBeInTheDocument();
  });

  it('shows the underlying host when two machines share an alias and device path', () => {
    const drive = (host: string) => ({
      ...buildDisk(host, host, { model: 'Mirror SSD', devPath: '/dev/sda' }),
      parentName: 'Research',
    });
    const a = drive('pve20');
    const [disks, setDisks] = createSignal<Resource[]>([a, drive('pve21')]);
    renderDiskList({
      get disks() {
        return disks();
      },
      nodes: [],
      selectedNode: null,
      searchTerm: '',
    });
    for (const host of ['pve20', 'pve21']) {
      const label = `Research (${host})`;
      const row = screen.getByText(label).closest('tr')!;
      expect(row).toHaveAttribute('data-row-id', host);
      expect(within(row).getByRole('button')).toHaveAccessibleName(
        `Expand Mirror SSD · /dev/sda · ${label}`,
      );
    }
    setDisks([a]);
    expect(screen.getByText('Research')).toHaveAttribute('title', 'Research (pve20)');
  });

  it('distinguishes the same node name and device path on separate instances', () => {
    const instances = ['east', 'west'];
    renderDiskList({
      disks: instances.map((instance) => ({
        ...buildDisk(instance, 'pve', { model: 'Mirror SSD', devPath: '/dev/sda' }),
        platformData: { proxmox: { nodeName: 'pve', instance } },
      })),
      nodes: [],
      selectedNode: null,
      searchTerm: '',
    });
    for (const instance of instances) {
      const host = `pve (${instance})`;
      const row = screen.getByText(host).closest('tr')!;
      expect(row).toHaveAttribute('data-row-id', instance);
      expect(within(row).getByRole('button')).toHaveAccessibleName(
        `Expand Mirror SSD · /dev/sda · ${host}`,
      );
    }
  });

  it('surfaces Poll failed and Stale health with last-known metrics, preserves faults with inline cues, and clears on recovery', async () => {
    const failedPollDisk = {
      ...buildDisk('sda', 'pve-failed', {
        model: 'Samsung 870 EVO',
        diskType: 'ssd',
        wearout: 94,
        temperature: 68,
        health: 'PASSED',
      }),
      sourceStatus: {
        proxmox: {
          status: 'error',
          lastSeen: Date.now() - 15 * 60_000,
          error: 'Proxmox poll timed out',
        },
      },
    } as unknown as Resource;
    const failedPollFaultedDisk = {
      ...buildDisk('sdc', 'pve-failed', {
        model: 'Seagate Exos',
        diskType: 'hdd',
        temperature: 45,
        health: 'FAILED',
      }),
      sourceStatus: {
        proxmox: {
          status: 'failed',
          lastSeen: Date.now() - 15 * 60_000,
          error: 'smartctl failed',
        },
      },
    } as unknown as Resource;
    const staleFaultedDisk = {
      ...buildDisk('sdb', 'pve-stale', {
        model: 'WDC Archive',
        diskType: 'hdd',
        temperature: 46,
        health: 'FAILED',
      }),
      sourceStatus: {
        proxmox: {
          status: 'stale',
          lastSeen: Date.now() - 15 * 60_000,
        },
      },
    } as unknown as Resource;

    const [disks, setDisks] = createSignal<Resource[]>([
      failedPollDisk,
      failedPollFaultedDisk,
      staleFaultedDisk,
    ]);
    const view = render(() => (
      <DiskList
        disks={disks()}
        nodes={[]}
        selectedNode={null}
        searchTerm=""
        selectedDiskId={null}
        onSelectedDiskChange={() => {}}
      />
    ));

    const sdaRow = view.container.querySelector<HTMLElement>('[data-row-id="sda"]')!;
    expect(within(sdaRow).getByText('Poll failed · 15m')).toBeInTheDocument();
    expect(sdaRow.querySelector('[data-disk-stale-cue]')).toBeNull();
    expect(within(sdaRow).getByText('Proxmox poll timed out')).toBeVisible();
    expect(sdaRow).not.toHaveTextContent('alert threshold');
    const sdaTemp = sdaRow.querySelector<HTMLElement>('[data-temperature-reading]')!;
    expect(sdaTemp).toHaveAttribute('data-temperature-reading', 'last-known');
    expect(sdaTemp).toHaveAttribute('title', expect.stringContaining('Poll failed.'));
    expect(sdaTemp).toHaveAttribute('title', expect.stringContaining('Proxmox poll timed out'));
    const sdaLife = sdaRow.querySelector<HTMLElement>('[data-life-reading]')!;
    expect(sdaLife).toHaveAttribute('data-life-reading', 'last-known');
    expect(sdaLife).toHaveTextContent('94%, last known');

    const sdcRow = view.container.querySelector<HTMLElement>('[data-row-id="sdc"]')!;
    expect(within(sdcRow).getByText('Replace Now')).toBeInTheDocument();
    expect(sdcRow.querySelector('[data-disk-stale-cue]')).toHaveTextContent('Poll failed · 15m');
    expect(within(sdcRow).getByText('Disk health has degraded to a critical state.')).toBeVisible();

    const sdbRow = view.container.querySelector<HTMLElement>('[data-row-id="sdb"]')!;
    expect(within(sdbRow).getByText('Replace Now')).toBeInTheDocument();
    expect(sdbRow.querySelector('[data-disk-stale-cue]')).toHaveTextContent('Stale data · 15m');

    // Live recovery restores live verdict, temperature, and wearout styling.
    setDisks([
      {
        ...failedPollDisk,
        physicalDisk: { ...failedPollDisk.physicalDisk!, temperature: 36 },
        sourceStatus: { proxmox: { status: 'online', lastSeen: Date.now() } },
      } as unknown as Resource,
      {
        ...failedPollFaultedDisk,
        sourceStatus: { proxmox: { status: 'online', lastSeen: Date.now() } },
      } as unknown as Resource,
      {
        ...staleFaultedDisk,
        sourceStatus: { proxmox: { status: 'online', lastSeen: Date.now() } },
      } as unknown as Resource,
    ]);
    await waitFor(() => expect(within(sdaRow).getByText('Healthy')).toBeInTheDocument());
    expect(sdaRow.querySelector('[data-temperature-reading]')).toHaveAttribute(
      'data-temperature-reading',
      'current',
    );
    expect(sdaRow.querySelector('[data-life-reading]')).toHaveAttribute(
      'data-life-reading',
      'current',
    );
    expect(sdaRow).not.toHaveTextContent('Proxmox poll timed out');
    expect(sdcRow.querySelector('[data-disk-stale-cue]')).toBeNull();
    expect(sdbRow.querySelector('[data-disk-stale-cue]')).toBeNull();
  });

  it('ticks stale disk row silence ages live and falls back to backend reportedAge on Go zero-time', async () => {
    vi.useFakeTimers();
    try {
      const baseNow = Date.parse('2026-12-06T12:00:00Z');
      vi.setSystemTime(baseNow);

      const timedClear = {
        ...buildDisk('nvme0', 'pve-prod', {
          model: 'Samsung 990 PRO',
          diskType: 'nvme',
          wearout: 94,
          temperature: 42,
          health: 'PASSED',
        }),
        lastSeen: baseNow,
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '25m' }] },
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: new Date(baseNow - 25 * 60_000).toISOString() },
          agent: { status: 'online', lastSeen: new Date(baseNow).toISOString() },
        },
      } as unknown as Resource;
      const timedFailed = {
        ...buildDisk('sdb-fail', 'pve-edge', {
          model: 'WDC Red Pro',
          diskType: 'hdd',
          temperature: 45,
          health: 'FAILED',
        }),
        lastSeen: baseNow,
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: new Date(baseNow - 12 * 60_000).toISOString() },
        },
      } as unknown as Resource;
      const zeroReported = {
        ...buildDisk('sdc-zero', 'truenas-01', {
          model: 'Seagate Exos',
          diskType: 'hdd',
          temperature: 39,
          health: 'PASSED',
        }),
        lastSeen: baseNow,
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '18m' }] },
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
          agent: { status: 'online', lastSeen: new Date(baseNow).toISOString() },
        },
      } as unknown as Resource;
      const zeroNoAge = {
        ...buildDisk('sdd-zero', 'pve-dr', {
          model: 'HGST Ultrastar',
          diskType: 'hdd',
          temperature: 37,
          health: 'PASSED',
        }),
        lastSeen: baseNow,
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
          agent: { status: 'online', lastSeen: new Date(baseNow).toISOString() },
        },
      } as unknown as Resource;

      const view = render(() => (
        <DiskList
          disks={[timedClear, timedFailed, zeroReported, zeroNoAge]}
          nodes={[]}
          selectedNode={null}
          searchTerm=""
          selectedDiskId={null}
          onSelectedDiskChange={() => {}}
        />
      ));

      const clearRow = view.container.querySelector<HTMLElement>('[data-row-id="nvme0"]')!;
      const failedRow = view.container.querySelector<HTMLElement>('[data-row-id="sdb-fail"]')!;
      const reportedRow = view.container.querySelector<HTMLElement>('[data-row-id="sdc-zero"]')!;
      const noAgeRow = view.container.querySelector<HTMLElement>('[data-row-id="sdd-zero"]')!;

      expect(within(clearRow).getByText('Stale · 25m')).toBeInTheDocument();
      expect(within(clearRow).getByText('25m')).toBeInTheDocument();
      expect(failedRow.querySelector('[data-disk-stale-cue]')).toHaveTextContent(
        'Stale data · 12m',
      );
      expect(within(reportedRow).getByText('Stale · 18m')).toBeInTheDocument();
      expect(within(noAgeRow).getByText('Stale')).toBeInTheDocument();
      expect(noAgeRow.textContent).not.toContain('Stale ·');

      await vi.advanceTimersByTimeAsync(60_000);
      expect(within(clearRow).getByText('Stale · 26m')).toBeInTheDocument();
      expect(within(clearRow).getByText('26m')).toBeInTheDocument();
      expect(clearRow).not.toHaveTextContent('25m');
      expect(failedRow.querySelector('[data-disk-stale-cue]')).toHaveTextContent(
        'Stale data · 13m',
      );
      expect(clearRow.querySelector('[data-temperature-reading]')).toHaveAttribute(
        'title',
        expect.stringContaining('26 mins ago'),
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('renders an inline Reset filters button on zero-match filtered states and omits it when genuinely empty', () => {
    const onResetFilters = vi.fn();
    renderDiskList({
      disks: [buildDisk('sda', 'pve1', { model: 'Samsung 870 EVO' })],
      nodes: [buildNode('node-pve1', 'pve1')],
      selectedNode: null,
      searchTerm: 'nonexistent-disk-xyz',
      hasActiveFilters: true,
      onResetFilters,
    });

    expect(screen.getByText('No disks match these filters')).toBeInTheDocument();
    const resetButton = screen.getByRole('button', { name: 'Reset filters' });
    fireEvent.click(resetButton);
    expect(onResetFilters).toHaveBeenCalledTimes(1);

    cleanup();
    renderDiskList({
      disks: [],
      nodes: [buildNode('node-pve1', 'pve1')],
      selectedNode: null,
      searchTerm: '',
      hasActiveFilters: false,
      onResetFilters,
    });

    expect(screen.queryByRole('button', { name: 'Reset filters' })).not.toBeInTheDocument();
    expect(screen.getByText('Physical disk monitoring requirements:')).toBeInTheDocument();
  });

  it('does not treat a locked platform source scope as an active user filter when no disks exist', () => {
    const [healthFilter, setHealthFilter] = createSignal<'all' | 'warning'>('warning');
    const [hasActiveFilters, setHasActiveFilters] = createSignal(true);
    render(() => (
      <DiskList
        disks={[]}
        nodes={[buildNode('node-pve1', 'pve1')]}
        selectedNode={null}
        sourceFilter="proxmox-all"
        sourceFilterLocked={true}
        healthFilter={healthFilter()}
        searchTerm=""
        selectedDiskId={null}
        onSelectedDiskChange={() => {}}
        hasActiveFilters={hasActiveFilters()}
        onResetFilters={() => {
          setHealthFilter('all');
          setHasActiveFilters(false);
        }}
      />
    ));

    expect(screen.getByText('No physical disks found')).toBeInTheDocument();
    expect(screen.queryByText('Physical disk monitoring requirements:')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));

    expect(screen.queryByRole('button', { name: 'Reset filters' })).not.toBeInTheDocument();
    expect(screen.getByText('Physical disk monitoring requirements:')).toBeInTheDocument();
  });

  it('judges TrueNAS disks by TrueNAS-wide and per-disk overrides even when agent alerts are disabled', async () => {
    const getConfig = vi.spyOn(AlertsAPI, 'getConfig').mockResolvedValue({
      enabled: true,
      activationState: 'active',
      agentDefaults: { disabled: true, diskTemperature: { trigger: 55, clear: 50 } },
      diskTempByType: { nvme: { trigger: 70, clear: 65 }, sata: { trigger: 55, clear: 50 } },
      truenasDiskDefaults: { temperature: { trigger: 62, clear: 57 } },
      truenasDiskTemperatureByType: true,
      overrides: { 'tn-nvme-override': { temperature: { trigger: 75, clear: 70 } } },
    } as unknown as AlertConfig);
    try {
      const makeTrueNASDisk = (id: string, temperature: number): Resource => ({
        ...buildDisk(id, 'truenas-01', { diskType: 'nvme', temperature }),
        platformType: 'truenas',
        sources: ['truenas'],
      });
      const view = render(() => (
        <DiskList
          disks={[makeTrueNASDisk('tn-nvme-wide', 64), makeTrueNASDisk('tn-nvme-override', 72)]}
          nodes={[]}
          selectedNode={null}
          searchTerm=""
          selectedDiskId={null}
          onSelectedDiskChange={() => {}}
        />
      ));

      await useAlertsActivation().refreshConfig();
      const wideRow = view.container.querySelector<HTMLElement>('[data-row-id="tn-nvme-wide"]')!;
      const overrideRow = view.container.querySelector<HTMLElement>(
        '[data-row-id="tn-nvme-override"]',
      )!;

      await waitFor(() => expect(within(wideRow).getByText('Running Hot')).toBeInTheDocument());
      expect(wideRow.querySelector('[data-temperature-reading]')).toHaveClass('text-red-700');
      expect(within(overrideRow).getByText('Healthy')).toBeInTheDocument();
      expect(overrideRow.querySelector('[data-temperature-reading]')).toHaveClass('text-amber-700');
    } finally {
      getConfig.mockRestore();
      eventBus.emit('org_switched', 'default');
    }
  });

  it('holds warning or critical temperature tone while an unacknowledged disk temperature alert stays open', () => {
    const disks = [
      buildDisk('sda', 'pve1', { diskType: 'sata', temperature: 48 }),
      buildDisk('sdb', 'pve1', { diskType: 'sata', temperature: 48 }),
      buildDisk('sdc', 'pve1', { diskType: 'sata', temperature: 48 }),
    ];
    const alertsByDisk: Record<
      string,
      Array<{
        id: string;
        type: string;
        level: 'warning' | 'critical';
        resourceId: string;
        resourceName: string;
        node: string;
        instance: string;
        message: string;
        value: number;
        threshold: number;
        startTime: string;
        acknowledged: boolean;
      }>
    > = {
      sda: [
        {
          id: 'alert-warn',
          type: 'diskTemperature',
          level: 'warning',
          resourceId: 'agent:pve1/disk_temp:sda',
          resourceName: 'Disk sda',
          node: 'pve1',
          instance: 'cluster-main',
          message: 'Disk temperature at 48°C',
          value: 48,
          threshold: 55,
          startTime: '2026-12-31T00:00:00Z',
          acknowledged: false,
        },
      ],
      sdb: [
        {
          id: 'alert-ack',
          type: 'diskTemperature',
          level: 'critical',
          resourceId: 'agent:pve1/disk_temp:sdb',
          resourceName: 'Disk sdb',
          node: 'pve1',
          instance: 'cluster-main',
          message: 'Disk temperature at 48°C',
          value: 48,
          threshold: 55,
          startTime: '2026-12-31T00:00:00Z',
          acknowledged: true,
        },
      ],
      sdc: [
        {
          id: 'alert-health',
          type: 'disk-health',
          level: 'critical',
          resourceId: 'sdc',
          resourceName: 'Disk sdc',
          node: 'pve1',
          instance: 'cluster-main',
          message: 'SMART error',
          value: 1,
          threshold: 0,
          startTime: '2026-12-31T00:00:00Z',
          acknowledged: false,
        },
      ],
    };
    const view = render(() => (
      <DiskList
        disks={disks}
        getDiskAlerts={(disk) => alertsByDisk[disk.id] ?? []}
        nodes={[]}
        selectedNode={null}
        searchTerm=""
        selectedDiskId={null}
        onSelectedDiskChange={() => {}}
      />
    ));

    expect(
      view.container.querySelector('[data-row-id="sda"] [data-temperature-reading]'),
    ).toHaveClass('text-amber-700');
    expect(
      view.container.querySelector('[data-row-id="sdb"] [data-temperature-reading]'),
    ).toHaveClass('text-green-700');
    expect(
      view.container.querySelector('[data-row-id="sdc"] [data-temperature-reading]'),
    ).toHaveClass('text-green-700');
  });
});
