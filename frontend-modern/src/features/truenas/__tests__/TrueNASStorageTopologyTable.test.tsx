import { createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';

beforeAll(() => {
  if (typeof globalThis.ResizeObserver === 'undefined') {
    globalThis.ResizeObserver = class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as typeof ResizeObserver;
  }
});

import { AlertsAPI } from '@/api/alerts';
import { WebSocketContext } from '@/contexts/appRuntime';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { eventBus } from '@/stores/events';
import type { AlertConfig } from '@/types/alerts';
import type { Alert } from '@/types/api';
import { temperatureStore } from '@/utils/temperature';

import {
  TrueNASStorageTopologyTable,
  getTrueNASStorageTopologyIndentClass,
} from '@/features/truenas/TrueNASStorageTopologyTable';
import type { Resource } from '@/types/resource';

const makeStorageResource = (overrides: Partial<Resource> & Pick<Resource, 'id'>): Resource =>
  ({
    type: 'storage',
    name: overrides.id,
    displayName: overrides.id,
    status: 'online',
    platformType: 'truenas',
    platformScopes: ['truenas'],
    sourceType: 'api',
    storage: { topology: 'dataset', platform: 'truenas' },
    ...overrides,
  }) as Resource;

afterEach(() => {
  cleanup();
  temperatureStore.setUnit('celsius');
});

describe('TrueNASStorageTopologyTable', () => {
  it('converts both current and last-known disk readings without losing their observation state', async () => {
    const disk = (id: string, state: 'available' | 'unavailable') =>
      makeStorageResource({
        id,
        type: 'physical_disk',
        storage: undefined,
        physicalDisk: {
          devPath: `/dev/${id}`,
          diskType: 'sata',
          temperature: 40,
          collection: {
            temperature: { state, source: 'agent', reason: 'host agent stopped reporting' },
          },
        },
      });
    const resources = [disk('current', 'available'), disk('retained', 'unavailable')];
    temperatureStore.setUnit('fahrenheit');
    const { container } = render(() => (
      <TrueNASStorageTopologyTable
        resources={resources}
        scope={resources}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
        showToolbar={false}
        kindFilter="disks"
      />
    ));

    expect(screen.getAllByText('104.0°F')).toHaveLength(2);
    const retained = container.querySelector('[data-temperature-reading="last-known"]');
    expect(retained).toHaveTextContent('104.0°F, last known');
    expect(retained).toHaveAttribute(
      'title',
      'Last known reading, not current: host agent stopped reporting',
    );
    expect(retained).toHaveClass('text-muted');
    expect(resources.map((resource) => resource.physicalDisk?.temperature)).toEqual([40, 40]);
    temperatureStore.setUnit('celsius');
    expect(await screen.findAllByText('40.0°C')).toHaveLength(2);
    expect(retained).toHaveTextContent('40.0°C, last known');
  });

  it('renders nested dataset depth with distinct row indentation', () => {
    const pool = makeStorageResource({
      id: 'pool-tank',
      name: 'tank',
      storage: { topology: 'pool', platform: 'truenas', path: 'tank' },
    });
    const media = makeStorageResource({
      id: 'dataset-media',
      name: 'tank/media',
      storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/tank/media' },
    });
    const photos = makeStorageResource({
      id: 'dataset-photos',
      name: 'tank/media/photos',
      storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/tank/media/photos' },
    });
    const raw = makeStorageResource({
      id: 'dataset-raw',
      name: 'tank/media/photos/raw',
      storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/tank/media/photos/raw' },
    });
    const resources = [pool, raw, media, photos];

    const { container } = render(() => (
      <TrueNASStorageTopologyTable
        resources={resources}
        scope={resources}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
        showToolbar={false}
      />
    ));

    const mediaRow = container.querySelector('[data-truenas-storage-row="dataset:dataset-media"]');
    const photosRow = container.querySelector(
      '[data-truenas-storage-row="dataset:dataset-photos"]',
    );
    const rawRow = container.querySelector('[data-truenas-storage-row="dataset:dataset-raw"]');
    const headers = [...container.querySelectorAll('thead th')];

    expect(headers[0]).toHaveClass('platform-table-name-column', 'platform-table-mobile-w-30');
    expect(headers[1]).toHaveClass('platform-table-mobile-w-15');
    expect(headers[1]).not.toHaveClass('hidden');
    expect(headers[2]).toHaveClass('platform-table-mobile-w-25');
    expect(headers[3]).toHaveClass('platform-table-mobile-w-15');
    expect(headers[3]).not.toHaveClass('hidden');
    expect(headers[5]).toHaveClass('platform-table-phone-hidden');

    expect(mediaRow).toHaveAttribute('data-truenas-storage-depth', '1');
    expect(photosRow).toHaveAttribute('data-truenas-storage-depth', '2');
    expect(rawRow).toHaveAttribute('data-truenas-storage-depth', '3');
    expect(
      mediaRow
        ?.querySelector('[data-truenas-storage-indent-depth="1"]')
        ?.classList.contains('pl-3'),
    ).toBe(true);
    expect(
      photosRow
        ?.querySelector('[data-truenas-storage-indent-depth="2"]')
        ?.classList.contains('pl-6'),
    ).toBe(true);
    expect(
      rawRow?.querySelector('[data-truenas-storage-indent-depth="3"]')?.classList.contains('pl-8'),
    ).toBe(true);
  });

  it('caps deep indentation at the table-safe depth class', () => {
    expect(getTrueNASStorageTopologyIndentClass(0)).toBe('');
    expect(getTrueNASStorageTopologyIndentClass(1)).toBe('pl-3 sm:pl-7');
    expect(getTrueNASStorageTopologyIndentClass(2)).toBe('pl-6 sm:pl-11');
    expect(getTrueNASStorageTopologyIndentClass(3)).toBe('pl-8 sm:pl-16');
    expect(getTrueNASStorageTopologyIndentClass(8)).toBe('pl-8 sm:pl-16');
  });

  it('separates volumes and physical disks with an accessible one-click scope', async () => {
    const pool = makeStorageResource({
      id: 'pool-tank',
      name: 'tank',
      storage: { topology: 'pool', platform: 'truenas', path: 'tank' },
    });
    const dataset = makeStorageResource({
      id: 'dataset-media',
      name: 'tank/media',
      storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/tank/media' },
    });
    const disk = makeStorageResource({
      id: 'disk-sda',
      type: 'physical_disk',
      name: 'sda',
      storage: undefined,
      physicalDisk: { devPath: '/dev/sda', serial: 'SERIAL-A', diskType: 'ssd', wearout: 68 },
    });
    const resources = [pool, dataset, disk];
    const { container } = render(() => (
      <TrueNASStorageTopologyTable
        resources={resources}
        scope={resources}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
      />
    ));

    expect(screen.getByRole('group', { name: 'Storage type' })).toBeInTheDocument();
    expect(container.querySelectorAll('[data-truenas-storage-row]')).toHaveLength(3);

    await fireEvent.click(screen.getByRole('button', { name: 'Physical disks, 1' }));
    expect(screen.getByRole('button', { name: 'Physical disks, 1' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(container.querySelectorAll('[data-truenas-storage-row]')).toHaveLength(1);
    expect(container.querySelector('[data-truenas-storage-kind="disk"]')).not.toBeNull();
    expect(container.querySelector('[data-truenas-storage-kind="pool"]')).toBeNull();
    expect(screen.getByRole('columnheader', { name: /Endurance/ })).toBeInTheDocument();
    expect(screen.getByText('68% left')).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: /Temp/ })).toHaveClass('table-cell');
    // The status dot and reason line carry health on phones, so the column
    // stays desktop-only even when it is the disk view's main signal.
    expect(screen.getByRole('columnheader', { name: /Health/ })).toHaveClass(
      'platform-table-phone-hidden',
    );

    await fireEvent.click(screen.getByRole('button', { name: 'Volumes, 2' }));
    expect(container.querySelectorAll('[data-truenas-storage-row]')).toHaveLength(2);
    expect(container.querySelector('[data-truenas-storage-kind="pool"]')).not.toBeNull();
    expect(container.querySelector('[data-truenas-storage-kind="dataset"]')).not.toBeNull();
    expect(container.querySelector('[data-truenas-storage-kind="disk"]')).toBeNull();
  });

  it('shows health only for exceptions, with the reason in the Health cell', () => {
    const pool = makeStorageResource({
      id: 'pool-archive',
      name: 'archive',
      status: 'warning',
      incidents: [
        {
          code: 'truenas_volume_status',
          severity: 'warning',
          summary: 'Pool archive is DEGRADED: one member of mirror-0 is faulted.',
        },
        {
          code: 'truenas_smart',
          severity: 'warning',
          summary: 'Device /dev/sdc has SMART test failures.',
        },
      ],
      storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'DEGRADED' },
    });
    const healthy = makeStorageResource({
      id: 'dataset-backups',
      name: 'archive/backups',
      parentId: 'pool-archive',
      storage: { topology: 'dataset', platform: 'truenas' },
    });
    const resources = [pool, healthy];
    const { container } = render(() => (
      <TrueNASStorageTopologyTable
        resources={resources}
        scope={resources}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
        showToolbar={false}
      />
    ));

    const poolRow = container.querySelector('[data-truenas-storage-resource="pool-archive"]');
    const healthyRow = container.querySelector('[data-truenas-storage-resource="dataset-backups"]');
    const health = poolRow?.querySelector('[data-truenas-storage-health="attention"]');
    const visible = [...(health?.querySelectorAll('[aria-hidden="true"]') ?? [])].map(
      (node) => node.textContent,
    );

    // The reason sits in the Health cell on the row's single line. Phones hide
    // that cell, so the name cell carries a phone-only copy.
    expect(health?.closest('td')).toHaveClass('platform-table-phone-hidden');
    expect(visible).toEqual(['Pool archive is DEGRADED: one member of mirror-0 is faulted.', '+1']);
    expect(health?.querySelector('.sr-only')).toHaveTextContent(
      'Attention: Pool archive is DEGRADED: one member of mirror-0 is faulted. Device /dev/sdc has SMART test failures.',
    );
    expect(health).toHaveAttribute(
      'title',
      'Pool archive is DEGRADED: one member of mirror-0 is faulted.\nDevice /dev/sdc has SMART test failures.',
    );
    const phoneReason = poolRow?.querySelector('td .platform-table-phone-only-inline');
    expect(phoneReason?.closest('td')).toBe(poolRow?.querySelector('td'));
    expect(phoneReason).toHaveTextContent(
      'Pool archive is DEGRADED: one member of mirror-0 is faulted.',
    );
    expect(healthyRow?.querySelector('.platform-table-phone-only-inline')).toBeNull();
    expect(healthyRow?.querySelector('[data-truenas-storage-health]')).toBeNull();
    expect(healthyRow).not.toHaveTextContent('Healthy');
  });

  it('flags a disk running hot by its type alert trigger', () => {
    // Disk risk carries no heat, so the table judges it with the alerts
    // store's per-type thresholds (factory here: SATA 55C, NVMe 70C).
    const disk = (id: string, diskType: string, temperature: number) =>
      makeStorageResource({
        id,
        type: 'physical_disk',
        name: id,
        storage: undefined,
        physicalDisk: { devPath: `/dev/${id}`, serial: `serial-${id}`, diskType, temperature },
      });
    const resources = [disk('sda', 'sata', 56), disk('nvme0n1', 'nvme', 63)];
    const { container } = render(() => (
      <TrueNASStorageTopologyTable
        resources={resources}
        scope={resources}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
        showToolbar={false}
      />
    ));

    const hotRow = container.querySelector('[data-truenas-storage-resource="sda"]');
    expect(hotRow?.querySelector('[data-truenas-storage-health="attention"]')).toHaveAttribute(
      'title',
      'Disk temperature is 56°C, at or above its 55°C alert threshold.',
    );
    const warmRow = container.querySelector('[data-truenas-storage-resource="nvme0n1"]');
    expect(warmRow?.querySelector('[data-truenas-storage-health]')).toBeNull();
    // The status dot carries the heat too.
    expect(hotRow?.querySelector('[title="Warning"]')).not.toBeNull();
    expect(warmRow?.querySelector('[title="Online"]')).not.toBeNull();
    // The hot disk sorts ahead of its cooler sibling.
    expect(
      [...container.querySelectorAll('[data-truenas-storage-resource]')].map((row) =>
        row.getAttribute('data-truenas-storage-resource'),
      ),
    ).toEqual(['sda', 'nvme0n1']);
  });

  it('shows a retained disk temperature as last known and sorts it as no reading', async () => {
    // A TrueNAS disk merged with a host agent's row keeps the agent's last
    // reading after the agent stops reporting, under an unavailable state.
    const disk = (id: string, temperature: number, state: 'available' | 'unavailable') =>
      makeStorageResource({
        id,
        type: 'physical_disk',
        name: id,
        storage: undefined,
        physicalDisk: {
          devPath: `/dev/${id}`,
          serial: `serial-${id}`,
          diskType: 'sata',
          temperature,
          collection: {
            temperature: { state, source: 'agent', reason: 'host agent stopped reporting' },
          },
        },
      });
    const resources = [
      disk('sda', 64, 'unavailable'),
      disk('sdb', 41, 'available'),
      disk('sdc', 38, 'available'),
    ];
    const { container } = render(() => (
      <TrueNASStorageTopologyTable
        resources={resources}
        scope={resources}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
        showToolbar={false}
      />
    ));
    const row = (id: string) => container.querySelector(`[data-truenas-storage-resource="${id}"]`);
    const order = () =>
      [...container.querySelectorAll('[data-truenas-storage-resource]')].map((element) =>
        element.getAttribute('data-truenas-storage-resource'),
      );

    try {
      const retained = row('sda')?.querySelector('[data-temperature-reading="last-known"]');
      expect(retained).toHaveTextContent('64.0°C, last known');
      expect(retained).toHaveAttribute(
        'title',
        'Last known reading, not current: host agent stopped reporting',
      );
      expect(retained).toHaveClass('text-muted');
      // 64C is over the factory SATA trigger, but a retained reading is not heat.
      expect(row('sda')?.querySelector('[data-truenas-storage-health]')).toBeNull();
      expect(row('sdb')?.querySelector('[data-temperature-reading="last-known"]')).toBeNull();
      expect(row('sdb')).toHaveTextContent('41.0°C');

      // Hottest first ranks current readings only; the retained one stays last.
      await fireEvent.click(screen.getByRole('columnheader', { name: /Temp/ }));
      expect(order()).toEqual(['sdb', 'sdc', 'sda']);
      await fireEvent.click(screen.getByRole('columnheader', { name: /Temp/ }));
      expect(order()).toEqual(['sdc', 'sdb', 'sda']);
    } finally {
      window.localStorage.clear();
    }
  });

  it('follows a disk temperature trigger the user raised in Alerts', async () => {
    const getConfig = vi.spyOn(AlertsAPI, 'getConfig').mockResolvedValue({
      enabled: true,
      activationState: 'active',
      agentDefaults: { diskTemperature: { trigger: 55, clear: 50 } },
      diskTempByType: {
        nvme: { trigger: 70, clear: 65 },
        sas: { trigger: 65, clear: 60 },
        sata: { trigger: 60, clear: 55 },
      },
    } as unknown as AlertConfig);
    try {
      const resources = [
        makeStorageResource({
          id: 'sda',
          type: 'physical_disk',
          name: 'sda',
          storage: undefined,
          physicalDisk: {
            devPath: '/dev/sda',
            serial: 'serial-sda',
            diskType: 'sata',
            temperature: 56,
          },
        }),
      ];
      const { container } = render(() => (
        <TrueNASStorageTopologyTable
          resources={resources}
          scope={resources}
          emptyIcon={<span />}
          emptyTitle="No storage"
          emptyDescription="No storage"
        />
      ));
      const health = () =>
        container.querySelector(
          '[data-truenas-storage-resource="sda"] [data-truenas-storage-health]',
        );
      expect(health()).toHaveAttribute('data-truenas-storage-health', 'attention');
      expect(screen.getByRole('button', { name: /Attention/ })).toHaveTextContent('1');
      // With the Attention filter on, the storage-type counts judge heat too.
      await fireEvent.click(screen.getByRole('button', { name: /Attention/ }));
      expect(screen.getByRole('button', { name: 'Physical disks, 1' })).toBeInTheDocument();

      await useAlertsActivation().refreshConfig();
      await waitFor(() =>
        expect(screen.getByRole('button', { name: 'Physical disks, 0' })).toBeInTheDocument(),
      );
      // The status filter counts follow the same thresholds.
      expect(screen.getByRole('button', { name: /Attention/ })).toHaveTextContent('0');
    } finally {
      getConfig.mockRestore();
      eventBus.emit('org_switched', 'default');
    }
  });
  it("follows a disk's own override and the TrueNAS-wide value its alert uses", async () => {
    const getConfig = vi.spyOn(AlertsAPI, 'getConfig').mockResolvedValue({
      enabled: true,
      activationState: 'active',
      agentDefaults: { diskTemperature: { trigger: 55, clear: 50 } },
      diskTempByType: {
        nvme: { trigger: 70, clear: 65 },
        sas: { trigger: 65, clear: 60 },
        sata: { trigger: 55, clear: 50 },
      },
      truenasDiskDefaults: { temperature: { trigger: 62, clear: 57 } },
      truenasDiskTemperatureByType: true,
      overrides: { nvme1: { temperature: { trigger: 75, clear: 70 } } },
    } as unknown as AlertConfig);
    try {
      const nvmeDisk = (id: string, temperature: number) =>
        makeStorageResource({
          id,
          type: 'physical_disk',
          name: id,
          storage: undefined,
          physicalDisk: {
            devPath: `/dev/${id}`,
            serial: `serial-${id}`,
            diskType: 'nvme',
            temperature,
          },
        });
      const resources = [nvmeDisk('nvme0', 64), nvmeDisk('nvme1', 72)];
      const { container } = render(() => (
        <TrueNASStorageTopologyTable
          resources={resources}
          scope={resources}
          emptyIcon={<span />}
          emptyTitle="No storage"
          emptyDescription="No storage"
        />
      ));
      const health = (id: string) => {
        const row = container.querySelector(`[data-truenas-storage-resource="${id}"]`);
        if (!row) return 'missing';
        return (
          row
            .querySelector('[data-truenas-storage-health]')
            ?.getAttribute('data-truenas-storage-health') ?? 'healthy'
        );
      };
      // Before the alert configuration loads, the factory NVMe trigger judges.
      expect(health('nvme0')).toBe('healthy');
      expect(health('nvme1')).toBe('attention');
      expect(screen.getByText('64.0°C')).toHaveClass('text-green-700');
      expect(screen.getByText('72.0°C')).toHaveClass('text-red-700');

      await useAlertsActivation().refreshConfig();
      // The TrueNAS-wide 62C now judges nvme0, and nvme1's own 75C override
      // beats it, so the 72C disk that will never alert is not Attention.
      await waitFor(() => expect(health('nvme0')).toBe('attention'));
      expect(health('nvme1')).toBe('healthy');
      expect(screen.getByText('64.0°C')).toHaveClass('text-red-700');
      expect(screen.getByText('72.0°C')).toHaveClass('text-amber-700');
      expect(screen.getByRole('button', { name: /Attention/ })).toHaveTextContent('1');
    } finally {
      getConfig.mockRestore();
      eventBus.emit('org_switched', 'default');
    }
  });
  it('keeps disabled and retained disk temperatures uncolored', async () => {
    const getConfig = vi.spyOn(AlertsAPI, 'getConfig').mockResolvedValue({
      enabled: true,
      activationState: 'active',
      agentDefaults: { diskTemperature: { trigger: 0, clear: 0 } },
      truenasDiskTemperatureByType: true,
    } as unknown as AlertConfig);
    try {
      const resources = [
        makeStorageResource({
          id: 'sda-live',
          type: 'physical_disk',
          name: 'sda',
          storage: undefined,
          physicalDisk: {
            devPath: '/dev/sda',
            serial: 'serial-sda',
            diskType: 'sata',
            temperature: 66,
          },
        }),
        makeStorageResource({
          id: 'sdb-retained',
          type: 'physical_disk',
          name: 'sdb',
          storage: undefined,
          physicalDisk: {
            devPath: '/dev/sdb',
            serial: 'serial-sdb',
            diskType: 'sata',
            temperature: 69,
            collection: {
              temperature: { state: 'unavailable', source: 'agent', reason: 'agent silent' },
            },
          },
        }),
      ];
      render(() => (
        <TrueNASStorageTopologyTable
          resources={resources}
          scope={resources}
          emptyIcon={<span />}
          emptyTitle="No storage"
          emptyDescription="No storage"
        />
      ));

      // Before disabling config loads, the live 66°C SATA disk is red while retained 69°C is muted.
      expect(screen.getByText('66.0°C')).toHaveClass('text-red-700');
      expect(screen.getByText('69.0°C')).not.toHaveClass('text-red-700');
      expect(screen.getByText('69.0°C')).not.toHaveClass('text-green-700');

      await useAlertsActivation().refreshConfig();
      await waitFor(() => expect(screen.getByText('66.0°C')).toHaveClass('text-base-content'));
      expect(screen.getByText('66.0°C')).not.toHaveClass('text-red-700');
      expect(screen.getByText('69.0°C')).not.toHaveClass('text-red-700');
    } finally {
      getConfig.mockRestore();
      eventBus.emit('org_switched', 'default');
    }
  });
  it('counts direct status matches so Healthy + Attention + Offline equals All when a degraded pool has healthy children', () => {
    const degradedPool = makeStorageResource({
      id: 'pool-archive',
      name: 'archive',
      status: 'degraded',
      storage: { topology: 'pool', platform: 'truenas', path: 'archive' },
    });
    const degradedDataset = makeStorageResource({
      id: 'dataset-cold',
      name: 'archive/cold',
      parentId: 'pool-archive',
      status: 'degraded',
      storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/archive/cold' },
    });
    const healthyDataset = makeStorageResource({
      id: 'dataset-backups',
      name: 'archive/backups',
      parentId: 'pool-archive',
      status: 'online',
      storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/archive/backups' },
    });
    const healthyDisk = makeStorageResource({
      id: 'disk-sdd',
      name: 'sdd',
      type: 'physical_disk',
      parentId: 'pool-archive',
      status: 'online',
      storage: undefined,
      physicalDisk: { devPath: '/dev/sdd', diskType: 'hdd' },
    });
    const resources = [degradedPool, degradedDataset, healthyDataset, healthyDisk];

    render(() => (
      <TrueNASStorageTopologyTable
        resources={resources}
        scope={resources}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
      />
    ));

    // All = 4, Healthy = 2 (archive/backups + sdd), Attention = 2 (archive + archive/cold), Offline = 0.
    // The degraded pool must not be double-counted under Healthy even though it appears as context ancestor.
    expect(screen.getAllByRole('button', { name: /^All,\s*4$/i }).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByRole('button', { name: /^Healthy,\s*2$/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Attention,\s*2$/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Offline,\s*0$/i })).toBeInTheDocument();
  });

  it('shows Stale data or Collection error beside impaired storage names and clears it when top-level sourceStatus recovers', () => {
    const stalePool = makeStorageResource({
      id: 'pool-stale',
      name: 'tank',
      status: 'online',
      sourceStatus: { truenas: { status: 'stale' } },
      storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
    });
    const staleOfflinePool = makeStorageResource({
      id: 'pool-offline-stale',
      name: 'vault',
      status: 'offline',
      sourceStatus: { truenas: { status: 'error', error: 'API unreachable' } },
      storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'OFFLINE' },
    });
    const recoveredPool = makeStorageResource({
      id: 'pool-recovered',
      name: 'media',
      status: 'online',
      sourceStatus: { truenas: { status: 'online' } },
      platformData: { sourceStatus: { truenas: { status: 'stale' } } },
      storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
    });
    const resources = [stalePool, staleOfflinePool, recoveredPool];

    const { container } = render(() => (
      <TrueNASStorageTopologyTable
        resources={resources}
        scope={resources}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
      />
    ));

    const row = (id: string) =>
      container.querySelector(`[data-truenas-storage-resource="${id}"]`) as HTMLElement;

    expect(
      row('pool-stale').querySelector('[data-truenas-storage-stale="true"]'),
    ).toHaveTextContent('Stale data');
    // An explicit error status names the failed collection instead of "Stale data".
    expect(
      row('pool-offline-stale').querySelector('[data-truenas-storage-stale="true"]'),
    ).toHaveTextContent(/^Collection error$/);
    expect(
      row('pool-offline-stale').querySelector('[data-truenas-storage-stale="true"]'),
    ).toHaveAttribute('title', 'TrueNAS collection error: API unreachable');
    expect(
      row('pool-offline-stale').querySelector('[data-truenas-storage-health="offline"]'),
    ).not.toBeNull();
    // Under the name on phones, the badge stands for the stale reason and any
    // other reason still shows.
    const phoneReason = (id: string) =>
      row(id).querySelector('.platform-table-phone-only-inline [aria-hidden="true"]');
    expect(phoneReason('pool-stale')).toBeNull();
    expect(phoneReason('pool-offline-stale')).toHaveTextContent('Pool state OFFLINE');
    expect(row('pool-recovered').querySelector('[data-truenas-storage-stale="true"]')).toBeNull();
    expect(row('pool-recovered').querySelector('[data-truenas-storage-health]')).toBeNull();
  });

  it('shows a filter-aware stale-readings notice only when displayed storage items are stale', async () => {
    const stalePool = makeStorageResource({
      id: 'pool-stale',
      name: 'tank',
      status: 'online',
      sourceStatus: { truenas: { status: 'stale' } },
      storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
    });
    const currentPool = makeStorageResource({
      id: 'pool-current',
      name: 'media',
      status: 'online',
      sourceStatus: { truenas: { status: 'online' } },
      storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
    });
    const currentDisk = makeStorageResource({
      id: 'disk-current',
      name: 'sda',
      type: 'physical_disk',
      status: 'online',
      sourceStatus: { truenas: { status: 'online' } },
      storage: undefined,
      physicalDisk: {
        devPath: '/dev/sda',
        diskType: 'sata',
        temperature: 34,
      },
    });
    const resources = [stalePool, currentPool, currentDisk];

    render(() => (
      <TrueNASStorageTopologyTable
        resources={resources}
        scope={resources}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
      />
    ));

    const notice = screen.getByTestId('truenas-storage-stale-notice');
    expect(notice).toHaveAttribute('role', 'status');
    expect(notice).toHaveTextContent('Some TrueNAS storage readings are stale.');
    expect(notice).toHaveTextContent('last successful TrueNAS poll');

    // Status filter to Healthy hides stale pool and hides the notice.
    fireEvent.click(screen.getByRole('button', { name: /^Healthy,\s*2$/i }));
    await waitFor(() => {
      expect(screen.queryByTestId('truenas-storage-stale-notice')).toBeNull();
    });

    // Status filter to Attention shows the stale pool and restores the notice.
    fireEvent.click(screen.getByRole('button', { name: /^Attention,\s*1$/i }));
    await waitFor(() => {
      expect(screen.getByTestId('truenas-storage-stale-notice')).toBeInTheDocument();
    });

    // Reset to All, then filter Storage type to Physical disks (only current disk displayed).
    fireEvent.click(screen.getAllByRole('button', { name: /^All,\s*3$/i })[0]);
    await waitFor(() => {
      expect(screen.getByTestId('truenas-storage-stale-notice')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: /^Physical disks,\s*1$/i }));
    await waitFor(() => {
      expect(screen.queryByTestId('truenas-storage-stale-notice')).toBeNull();
    });

    // Return to Volumes (stale pool displayed) and narrow by search to current pool.
    fireEvent.click(screen.getByRole('button', { name: /^Volumes,\s*2$/i }));
    await waitFor(() => {
      expect(screen.getByTestId('truenas-storage-stale-notice')).toBeInTheDocument();
    });

    const searchInput = screen.getByPlaceholderText('Search TrueNAS pools, datasets, or disks');
    fireEvent.input(searchInput, { target: { value: 'media' } });
    await waitFor(() => {
      expect(screen.queryByTestId('truenas-storage-stale-notice')).toBeNull();
    });

    fireEvent.input(searchInput, { target: { value: '' } });
    await waitFor(() => {
      expect(screen.getByTestId('truenas-storage-stale-notice')).toBeInTheDocument();
    });
  });

  it('omits the stale-readings notice on all-current storage and clears it on live recovery', async () => {
    const staleDisk = makeStorageResource({
      id: 'disk-stale',
      name: 'nvme0n1',
      type: 'physical_disk',
      status: 'online',
      sourceStatus: { truenas: { status: 'stale' } },
      storage: undefined,
      physicalDisk: {
        devPath: '/dev/nvme0n1',
        diskType: 'nvme',
        temperature: 41,
      },
    });
    const currentPool = makeStorageResource({
      id: 'pool-current',
      name: 'media',
      status: 'online',
      sourceStatus: { truenas: { status: 'online' } },
      storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
    });

    const [resources, setResources] = createSignal<Resource[]>([currentPool]);

    render(() => (
      <TrueNASStorageTopologyTable
        resources={resources()}
        scope={resources()}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
      />
    ));

    // All-current storage omits the notice.
    expect(screen.queryByTestId('truenas-storage-stale-notice')).toBeNull();

    // When a stale disk arrives, the notice appears.
    setResources([currentPool, staleDisk]);
    await waitFor(() => {
      expect(screen.getByTestId('truenas-storage-stale-notice')).toBeInTheDocument();
    });

    // When TrueNAS polling recovers, the notice clears.
    setResources([
      currentPool,
      {
        ...staleDisk,
        sourceStatus: { truenas: { status: 'online' } },
      },
    ]);
    await waitFor(() => {
      expect(screen.queryByTestId('truenas-storage-stale-notice')).toBeNull();
    });
  });

  it('qualifies backend health-stale pools and disks and matches stale cues and errors in storage search', async () => {
    const healthStalePool = makeStorageResource({
      id: 'pool-health-stale',
      name: 'tank-archive',
      status: 'online',
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
      storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
    });
    const erroredDisk = makeStorageResource({
      id: 'disk-error',
      name: 'nvme0n1',
      type: 'physical_disk',
      status: 'online',
      sourceStatus: { truenas: { status: 'error', error: 'API key unauthorized' } },
      storage: undefined,
      physicalDisk: {
        devPath: '/dev/nvme0n1',
        diskType: 'nvme',
        health: 'PASSED',
        temperature: 38,
      },
    });
    const freshPool = makeStorageResource({
      id: 'pool-fresh',
      name: 'tank-live',
      status: 'online',
      sourceStatus: { truenas: { status: 'online' } },
      storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
    });
    const resources = [healthStalePool, erroredDisk, freshPool];

    const { container } = render(() => (
      <TrueNASStorageTopologyTable
        resources={resources}
        scope={resources}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
      />
    ));

    expect(screen.getByTestId('truenas-storage-stale-notice')).toBeInTheDocument();
    expect(screen.getByTestId('truenas-storage-collection-notice')).toBeInTheDocument();
    const stalePoolRow = container.querySelector(
      '[data-truenas-storage-resource="pool-health-stale"]',
    );
    expect(stalePoolRow?.querySelector('[data-truenas-storage-stale="true"]')).toHaveTextContent(
      'Stale data',
    );
    expect(
      stalePoolRow?.querySelector('[data-truenas-storage-health="attention"]'),
    ).toHaveAttribute('title', 'No TrueNAS report for 19m — showing the last values received.');

    const searchInput = screen.getByPlaceholderText('Search TrueNAS pools, datasets, or disks');
    fireEvent.input(searchInput, { target: { value: 'stale data' } });
    await waitFor(() => {
      expect(
        container.querySelector('[data-truenas-storage-resource="pool-health-stale"]'),
      ).not.toBeNull();
      expect(
        container.querySelector('[data-truenas-storage-resource="disk-error"]'),
      ).not.toBeNull();
      expect(container.querySelector('[data-truenas-storage-resource="pool-fresh"]')).toBeNull();
      expect(screen.getByTestId('truenas-storage-stale-notice')).toBeInTheDocument();
      expect(screen.getByTestId('truenas-storage-collection-notice')).toBeInTheDocument();
    });

    fireEvent.input(searchInput, { target: { value: 'API key unauthorized' } });
    await waitFor(() => {
      expect(
        container.querySelector('[data-truenas-storage-resource="disk-error"]'),
      ).not.toBeNull();
      expect(
        container.querySelector('[data-truenas-storage-resource="pool-health-stale"]'),
      ).toBeNull();
      expect(screen.queryByTestId('truenas-storage-stale-notice')).toBeNull();
      expect(screen.getByTestId('truenas-storage-collection-notice')).toBeInTheDocument();
    });
  });

  it('names up to three stale TrueNAS systems longest silence first across pools, datasets, and disks, ignores online agent lastSeen, and reacts to filters', async () => {
    const fixedNowMs = Date.parse('2026-12-05T08:00:00Z');
    vi.useFakeTimers();
    vi.setSystemTime(fixedNowMs);
    try {
      const nasEast: Resource = {
        id: 'truenas:agent:system:east',
        type: 'agent',
        name: 'nas-east',
        displayName: 'nas-east',
        status: 'online',
        platformId: 'truenas-east',
        platformType: 'truenas',
        platformScopes: ['truenas'],
        sourceType: 'agent',
        lastSeen: fixedNowMs - 10_000,
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-05T06:00:00Z' },
          agent: { status: 'online', lastSeen: '2026-12-05T07:59:50Z' },
        },
      };
      const nasCore: Resource = {
        id: 'truenas:agent:system:core',
        type: 'agent',
        name: 'nas-core',
        displayName: 'nas-core',
        status: 'online',
        platformId: 'truenas-core',
        platformType: 'truenas',
        platformScopes: ['truenas'],
        sourceType: 'api',
        lastSeen: fixedNowMs - 45 * 60_000,
        sourceStatus: {
          truenas: { status: 'error', error: 'timeout', lastSeen: '2026-12-05T07:15:00Z' },
        },
      };
      const nasLab: Resource = {
        id: 'truenas:agent:system:lab',
        type: 'agent',
        name: 'nas-lab',
        displayName: 'nas-lab',
        status: 'online',
        platformId: 'truenas-lab',
        platformType: 'truenas',
        platformScopes: ['truenas'],
        sourceType: 'api',
        lastSeen: fixedNowMs - 18 * 60_000,
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-05T07:42:00Z' },
        },
      };
      const nasVault: Resource = {
        id: 'truenas:agent:system:vault',
        type: 'agent',
        name: 'nas-vault',
        displayName: 'nas-vault',
        status: 'online',
        platformId: 'truenas-vault',
        platformType: 'truenas',
        platformScopes: ['truenas'],
        sourceType: 'api',
        lastSeen: fixedNowMs - 27 * 60_000,
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '27m' }],
        },
      };
      const nasEdge: Resource = {
        id: 'truenas:agent:system:edge',
        type: 'agent',
        name: 'nas-edge',
        displayName: 'nas-edge',
        status: 'online',
        platformId: 'truenas-edge',
        platformType: 'truenas',
        platformScopes: ['truenas'],
        sourceType: 'api',
        lastSeen: fixedNowMs - 12 * 60_000,
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-05T07:48:00Z' },
        },
      };
      const nasFresh: Resource = {
        id: 'truenas:agent:system:fresh',
        type: 'agent',
        name: 'nas-fresh',
        displayName: 'nas-fresh',
        status: 'online',
        platformId: 'truenas-fresh',
        platformType: 'truenas',
        platformScopes: ['truenas'],
        sourceType: 'api',
        lastSeen: fixedNowMs - 10_000,
        sourceStatus: {
          truenas: { status: 'online', lastSeen: '2026-12-05T07:59:50Z' },
        },
      };

      const eastPool = makeStorageResource({
        id: 'pool-east',
        name: 'tank-east',
        parentId: nasEast.id,
        parentName: 'nas-east',
        lastSeen: fixedNowMs - 10_000,
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-05T06:00:00Z' },
          agent: { status: 'online', lastSeen: '2026-12-05T07:59:50Z' },
        },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });
      const eastDataset = makeStorageResource({
        id: 'ds-east',
        name: 'tank-east/media',
        parentId: eastPool.id,
        parentName: 'tank-east',
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-05T06:00:00Z' },
        },
        storage: { topology: 'dataset', platform: 'truenas', pool: 'tank-east' },
      });
      const eastDisk = makeStorageResource({
        id: 'disk-east',
        name: 'nvme0n1',
        type: 'physical_disk',
        parentId: eastPool.id,
        parentName: 'tank-east',
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-05T06:00:00Z' },
        },
        storage: undefined,
        physicalDisk: {
          devPath: '/dev/nvme0n1',
          diskType: 'nvme',
          health: 'PASSED',
          temperature: 39,
        },
      });
      const corePool = makeStorageResource({
        id: 'pool-core',
        name: 'tank-core',
        parentId: nasCore.id,
        parentName: 'nas-core',
        sourceStatus: {
          truenas: { status: 'error', error: 'timeout', lastSeen: '2026-12-05T07:15:00Z' },
        },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });
      const labPool = makeStorageResource({
        id: 'pool-lab',
        name: 'tank-lab',
        parentId: nasLab.id,
        parentName: 'nas-lab',
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-05T07:42:00Z' },
        },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });
      const vaultPool = makeStorageResource({
        id: 'pool-vault',
        name: 'tank-vault',
        parentId: nasVault.id,
        parentName: 'nas-vault',
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '27m' }],
        },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });
      const edgePool = makeStorageResource({
        id: 'pool-edge',
        name: 'tank-edge',
        parentId: nasEdge.id,
        parentName: 'nas-edge',
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-05T07:48:00Z' },
        },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });
      const freshPool = makeStorageResource({
        id: 'pool-fresh',
        name: 'tank-fresh',
        parentId: nasFresh.id,
        parentName: 'nas-fresh',
        sourceStatus: {
          truenas: { status: 'online', lastSeen: '2026-12-05T07:59:50Z' },
        },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });

      const allResources = [
        nasEast,
        nasCore,
        nasLab,
        nasVault,
        nasEdge,
        nasFresh,
        eastPool,
        eastDataset,
        eastDisk,
        corePool,
        labPool,
        vaultPool,
        edgePool,
        freshPool,
      ];

      render(() => (
        <TrueNASStorageTopologyTable
          resources={allResources}
          scope={allResources}
          emptyIcon={<span />}
          emptyTitle="No storage"
          emptyDescription="No storage"
        />
      ));

      const collectionBanner = screen.getByTestId('truenas-storage-collection-notice');
      expect(collectionBanner).toHaveAttribute('role', 'status');
      expect(collectionBanner).toHaveTextContent('Some TrueNAS storage collections failed.');
      const collectionDetail = screen.getByTestId('truenas-storage-collection-notice-detail');
      expect(collectionDetail).toHaveAttribute('aria-live', 'off');
      expect(collectionDetail).toHaveTextContent('Last TrueNAS reading: nas-core 45 mins ago.');

      const detail = screen.getByTestId('truenas-storage-stale-notice-detail');
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent(
        'Last TrueNAS reading: nas-east 2 hours ago, nas-vault (no report for 27m), nas-lab 18 mins ago and 1 more system.',
      );

      // Switching to Physical disks narrows to nas-east only (hiding the collection-failed banner).
      fireEvent.click(screen.getByRole('button', { name: /Physical disks/i }));
      expect(screen.queryByTestId('truenas-storage-collection-notice')).toBeNull();
      expect(screen.getByTestId('truenas-storage-stale-notice-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-east 2 hours ago.',
      );

      // Returning to All and searching for tank-vault verifies Go zero-time fallback to reportedAge.
      fireEvent.click(screen.getByRole('button', { name: /^All, 8$/i }));
      const searchInput = screen.getByPlaceholderText('Search TrueNAS pools, datasets, or disks');
      fireEvent.input(searchInput, { target: { value: 'tank-vault' } });
      expect(screen.queryByTestId('truenas-storage-collection-notice')).toBeNull();
      expect(screen.getByTestId('truenas-storage-stale-notice-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-vault (no report for 27m).',
      );

      // Searching for the errored pool shows only the collection-failed banner.
      fireEvent.input(searchInput, { target: { value: 'tank-core' } });
      expect(screen.queryByTestId('truenas-storage-stale-notice')).toBeNull();
      expect(screen.getByTestId('truenas-storage-collection-notice-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-core 45 mins ago.',
      );

      // Searching for the fresh pool hides both banners completely.
      fireEvent.input(searchInput, { target: { value: 'tank-fresh' } });
      expect(screen.queryByTestId('truenas-storage-stale-notice')).toBeNull();
      expect(screen.queryByTestId('truenas-storage-collection-notice')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('ticks stale storage row badges and Health cell stale details live in lockstep with the banner', () => {
    const baseNow = Date.UTC(2026, 11, 6, 12, 0, 0);
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: baseNow });
    try {
      const stalePool = makeStorageResource({
        id: 'pool-tick',
        name: 'tank-tick',
        parentName: 'nas-tick',
        lastSeen: baseNow - 5 * 1000,
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(baseNow - 5 * 1000).toISOString() },
          truenas: {
            status: 'stale',
            lastSeen: new Date(baseNow - 25 * 60 * 1000).toISOString(),
          },
        },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });
      const zeroPool = makeStorageResource({
        id: 'pool-zero',
        name: 'tank-zero',
        parentName: 'nas-zero',
        sourceStatus: {
          truenas: {
            status: 'stale',
            lastSeen: '0001-01-01T00:00:00Z',
          },
        },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });

      const { container } = render(() => (
        <TrueNASStorageTopologyTable
          resources={[stalePool, zeroPool]}
          scope={[stalePool, zeroPool]}
          emptyIcon={<span />}
          emptyTitle="No storage"
          emptyDescription="No storage"
          showToolbar={false}
        />
      ));

      const tickRow = container.querySelector('[data-truenas-storage-row="pool:pool-tick"]')!;
      const tickCue = tickRow.querySelector('[data-truenas-storage-stale="true"]');
      const tickHealth = tickRow.querySelector('[data-truenas-storage-health]');
      expect(tickCue).toHaveTextContent('Stale data · 25m');
      expect(tickCue).toHaveAttribute(
        'title',
        'TrueNAS has not updated this recently (last report 25m ago)',
      );
      expect(tickHealth).toHaveTextContent(
        'TrueNAS has not updated this recently (last report 25m ago)',
      );

      const zeroRow = container.querySelector('[data-truenas-storage-row="pool:pool-zero"]')!;
      expect(zeroRow.querySelector('[data-truenas-storage-stale="true"]')).toHaveTextContent(
        /^Stale data$/,
      );

      vi.advanceTimersByTime(60 * 1000);

      expect(tickCue).toHaveTextContent('Stale data · 26m');
      expect(tickCue).toHaveAttribute(
        'title',
        'TrueNAS has not updated this recently (last report 26m ago)',
      );
      expect(tickHealth).toHaveTextContent(
        'TrueNAS has not updated this recently (last report 26m ago)',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('uses WCAG AA endurance contrast classes and recovers from zero-match storage filters', async () => {
    const disks = [
      makeStorageResource({
        id: 'nvme-healthy',
        type: 'physical_disk',
        name: 'nvme0n1',
        displayName: 'nvme0n1',
        storage: undefined,
        physicalDisk: {
          devPath: '/dev/nvme0n1',
          serial: 'SER-HEALTHY',
          diskType: 'nvme',
          wearout: 85,
        },
      }),
      makeStorageResource({
        id: 'nvme-warn',
        type: 'physical_disk',
        name: 'nvme1n1',
        storage: undefined,
        physicalDisk: {
          devPath: '/dev/nvme1n1',
          serial: 'SER-WARN',
          diskType: 'nvme',
          wearout: 35,
        },
      }),
      makeStorageResource({
        id: 'nvme-crit',
        type: 'physical_disk',
        name: 'nvme2n1',
        storage: undefined,
        physicalDisk: {
          devPath: '/dev/nvme2n1',
          serial: 'SER-CRIT',
          diskType: 'nvme',
          wearout: 12,
        },
      }),
    ];

    render(() => (
      <TrueNASStorageTopologyTable
        resources={disks}
        scope={disks}
        emptyIcon={<span />}
        emptyTitle="No storage"
        emptyDescription="No storage"
      />
    ));

    await fireEvent.click(screen.getByRole('button', { name: 'Physical disks, 3' }));

    const enduranceHeader = screen.getByRole('columnheader', { name: /Endurance/ });
    expect(enduranceHeader).toHaveClass('platform-table-mobile-w-25', 'md:w-[10%]');
    const tempHeader = screen.getByRole('columnheader', { name: /Temp/ });
    expect(tempHeader).toHaveClass('platform-table-mobile-w-20', 'md:w-[7%]');

    expect(screen.getByText('85% left')).toHaveClass('text-emerald-700', 'dark:text-emerald-300');
    expect(screen.getByText('35% left')).toHaveClass('text-amber-700', 'dark:text-amber-300');
    expect(screen.getByText('12% left')).toHaveClass('text-red-700', 'dark:text-red-300');

    const search = screen.getByPlaceholderText('Search TrueNAS pools, datasets, or disks');
    await fireEvent.input(search, { target: { value: 'no-such-disk-xyz' } });
    expect(screen.getByText('No storage items match current filters')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
    expect(screen.getByText('nvme0n1')).toBeInTheDocument();
    expect((search as HTMLInputElement).value).toBe('');
  });

  it('separates collection-failed and stale systems with namesake disambiguation, precedence, and independent recovery', async () => {
    const fixedNowMs = Date.parse('2026-12-10T10:00:00Z');
    vi.useFakeTimers();
    vi.setSystemTime(fixedNowMs);
    try {
      const nasEast: Resource = {
        id: 'truenas:agent:system:site-east',
        type: 'agent',
        name: 'nas-01',
        displayName: 'nas-01',
        status: 'online',
        platformId: 'site-east',
        platformType: 'truenas',
        platformScopes: ['truenas'],
        sourceType: 'api',
        lastSeen: fixedNowMs - 2 * 3600_000,
        sourceStatus: {
          truenas: { status: 'unauthorized', lastSeen: '2026-12-10T08:00:00Z' },
        },
      };
      const nasWest: Resource = {
        id: 'truenas:agent:system:site-west',
        type: 'agent',
        name: 'nas-01',
        displayName: 'nas-01',
        status: 'online',
        platformId: 'site-west',
        platformType: 'truenas',
        platformScopes: ['truenas'],
        sourceType: 'api',
        lastSeen: fixedNowMs - 40 * 60_000,
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-10T09:20:00Z' },
        },
      };

      const eastPool = makeStorageResource({
        id: 'pool-east-auth',
        name: 'tank-east',
        parentId: nasEast.id,
        parentName: 'nas-01',
        platformId: 'site-east',
        sourceStatus: {
          truenas: { status: 'unauthorized', lastSeen: '2026-12-10T08:00:00Z' },
        },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });
      const eastDataset = makeStorageResource({
        id: 'ds-east-mixed',
        name: 'tank-east/archive',
        parentId: eastPool.id,
        parentName: 'tank-east',
        platformId: 'site-east',
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-10T07:00:00Z' },
        },
        storage: { topology: 'dataset', platform: 'truenas', pool: 'tank-east' },
      });
      const westPool = makeStorageResource({
        id: 'pool-west-stale',
        name: 'tank-west',
        parentId: nasWest.id,
        parentName: 'nas-01',
        platformId: 'site-west',
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: '2026-12-10T09:20:00Z' },
        },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });

      const [resources, setResources] = createSignal<Resource[]>([
        nasEast,
        nasWest,
        eastPool,
        eastDataset,
        westPool,
      ]);

      render(() => (
        <TrueNASStorageTopologyTable
          resources={resources()}
          scope={resources()}
          emptyIcon={<span />}
          emptyTitle="No storage"
          emptyDescription="No storage"
        />
      ));

      // Collection-failure precedence keeps nas-01 (site-east) in the collection-failed banner with its oldest reading (3 hours ago),
      // while nas-01 (site-west) stays in the stale banner.
      expect(screen.getByTestId('truenas-storage-collection-notice')).toHaveTextContent(
        'Some TrueNAS storage collections failed.',
      );
      expect(screen.getByTestId('truenas-storage-collection-notice-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-01 (site-east) 3 hours ago.',
      );
      expect(screen.getByTestId('truenas-storage-stale-notice')).toHaveTextContent(
        'Some TrueNAS storage readings are stale.',
      );
      expect(screen.getByTestId('truenas-storage-stale-notice-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-01 (site-west) 40 mins ago.',
      );

      // Unauthorized without an error string reports authentication failure in the row Health cell.
      const eastPoolRow = document.querySelector(
        '[data-truenas-storage-resource="pool-east-auth"]',
      );
      expect(
        eastPoolRow?.querySelector('[data-truenas-storage-health="attention"]'),
      ).toHaveAttribute('title', 'TrueNAS authentication failed (last report 2h ago)');

      // Recovering site-east clears only the collection-failed banner and drops disambiguation on site-west.
      setResources([
        { ...nasEast, sourceStatus: { truenas: { status: 'online' } } },
        nasWest,
        { ...eastPool, sourceStatus: { truenas: { status: 'online' } } },
        { ...eastDataset, sourceStatus: { truenas: { status: 'online' } } },
        westPool,
      ]);
      expect(screen.queryByTestId('truenas-storage-collection-notice')).toBeNull();
      expect(screen.getByTestId('truenas-storage-stale-notice-detail')).toHaveTextContent(
        'Last TrueNAS reading: nas-01 40 mins ago.',
      );

      // Recovering site-west clears the stale banner as well.
      setResources([
        { ...nasEast, sourceStatus: { truenas: { status: 'online' } } },
        { ...nasWest, sourceStatus: { truenas: { status: 'online' } } },
        { ...eastPool, sourceStatus: { truenas: { status: 'online' } } },
        { ...eastDataset, sourceStatus: { truenas: { status: 'online' } } },
        { ...westPool, sourceStatus: { truenas: { status: 'online' } } },
      ]);
      expect(screen.queryByTestId('truenas-storage-stale-notice')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('dims retained capacity, disk counts, endurance, and temperatures on stale TrueNAS storage rows and clears on recovery', async () => {
    const fixedNowMs = Date.parse('2026-12-10T10:00:00Z');
    vi.useFakeTimers();
    vi.setSystemTime(fixedNowMs);
    try {
      const stalePool = makeStorageResource({
        id: 'pool-stale',
        name: 'tank-stale',
        platformId: 'nas-stale',
        disk: { current: 64, used: 640 * 1024 ** 3, total: 1000 * 1024 ** 3 },
        sourceStatus: {
          truenas: {
            status: 'error',
            error: 'API timeout',
            lastSeen: '2026-12-10T09:45:00Z',
          },
        },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });
      const staleDisk = makeStorageResource({
        id: 'disk-stale',
        type: 'physical_disk',
        name: 'nvme0n1',
        parentId: 'pool-stale',
        parentName: 'tank-stale',
        platformId: 'nas-stale',
        storage: undefined,
        sourceStatus: {
          truenas: {
            status: 'error',
            error: 'API timeout',
            lastSeen: '2026-12-10T09:45:00Z',
          },
        },
        physicalDisk: {
          devPath: '/dev/nvme0n1',
          diskType: 'nvme',
          sizeBytes: 2 * 1024 ** 4,
          temperature: 41,
          wearout: 88,
          health: 'PASSED',
          storageGroup: 'tank-stale',
        },
      });
      const livePool = makeStorageResource({
        id: 'pool-live',
        name: 'tank-live',
        platformId: 'nas-live',
        disk: { current: 42, used: 420 * 1024 ** 3, total: 1000 * 1024 ** 3 },
        sourceStatus: { truenas: { status: 'online', lastSeen: '2026-12-10T09:59:30Z' } },
        storage: { topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
      });
      const liveDisk = makeStorageResource({
        id: 'disk-live',
        type: 'physical_disk',
        name: 'nvme1n1',
        parentId: 'pool-live',
        parentName: 'tank-live',
        platformId: 'nas-live',
        storage: undefined,
        sourceStatus: { truenas: { status: 'online', lastSeen: '2026-12-10T09:59:30Z' } },
        physicalDisk: {
          devPath: '/dev/nvme1n1',
          diskType: 'nvme',
          sizeBytes: 2 * 1024 ** 4,
          temperature: 36,
          wearout: 94,
          health: 'PASSED',
          storageGroup: 'tank-live',
        },
      });

      const [resources, setResources] = createSignal<Resource[]>([
        stalePool,
        staleDisk,
        livePool,
        liveDisk,
      ]);

      render(() => (
        <TrueNASStorageTopologyTable
          resources={resources()}
          scope={resources()}
          emptyIcon={<span />}
          emptyTitle="No storage"
          emptyDescription="No storage"
        />
      ));

      const stalePoolRow = document.querySelector(
        '[data-truenas-storage-resource="pool-stale"]',
      ) as HTMLElement;
      expect(stalePoolRow).toHaveAttribute('data-truenas-storage-metrics-stale', 'true');
      const stalePoolUsage = stalePoolRow.querySelector('[data-usage-reading="last-known"]');
      expect(stalePoolUsage).toHaveClass('last-known-reading');
      expect(stalePoolUsage).toHaveTextContent(', last known');
      const stalePoolDisks = stalePoolRow.querySelector('[data-disks-reading="last-known"]');
      expect(stalePoolDisks).toHaveClass('last-known-reading');
      expect(stalePoolDisks).toHaveTextContent('1');
      // Identity, stale badge, and Health column stay crisp.
      expect(stalePoolRow.querySelector('[data-truenas-storage-stale="true"]')).not.toHaveClass(
        'last-known-reading',
      );
      expect(stalePoolRow.querySelector('[data-truenas-storage-health]')).not.toHaveClass(
        'last-known-reading',
      );

      const livePoolRow = document.querySelector(
        '[data-truenas-storage-resource="pool-live"]',
      ) as HTMLElement;
      expect(livePoolRow).not.toHaveAttribute('data-truenas-storage-metrics-stale');
      expect(livePoolRow.querySelector('[data-usage-reading="last-known"]')).toBeNull();
      expect(livePoolRow.querySelector('[data-disks-reading="last-known"]')).toBeNull();

      // Switch to Physical disks view to check disk size, endurance, and temperature dimming.
      await fireEvent.click(screen.getByRole('button', { name: /Physical disks/i }));

      const staleDiskRow = document.querySelector(
        '[data-truenas-storage-resource="disk-stale"]',
      ) as HTMLElement;
      expect(staleDiskRow).toHaveAttribute('data-truenas-storage-metrics-stale', 'true');
      expect(staleDiskRow.querySelector('[data-usage-reading="last-known"]')).toHaveClass(
        'last-known-reading',
      );
      const staleEndurance = staleDiskRow.querySelector('[data-endurance-reading="last-known"]');
      expect(staleEndurance).toHaveClass('last-known-reading');
      expect(staleEndurance).toHaveTextContent('88% left');
      const staleTemp = staleDiskRow.querySelector('[data-temperature-reading="last-known"]');
      expect(staleTemp).toHaveClass('last-known-reading');
      expect(staleTemp).toHaveTextContent('41.0°C');
      expect(staleTemp).toHaveTextContent(', last known');

      const liveDiskRow = document.querySelector(
        '[data-truenas-storage-resource="disk-live"]',
      ) as HTMLElement;
      expect(liveDiskRow).not.toHaveAttribute('data-truenas-storage-metrics-stale');
      expect(liveDiskRow.querySelector('[data-usage-reading="last-known"]')).toBeNull();
      expect(liveDiskRow.querySelector('[data-endurance-reading="last-known"]')).toBeNull();
      expect(liveDiskRow.querySelector('[data-temperature-reading="last-known"]')).toBeNull();

      // Live recovery clears all last-known dimming on the disk row.
      setResources([
        { ...stalePool, sourceStatus: { truenas: { status: 'online' } } },
        { ...staleDisk, sourceStatus: { truenas: { status: 'online' } } },
        livePool,
        liveDisk,
      ]);
      const recoveredDiskRow = document.querySelector(
        '[data-truenas-storage-resource="disk-stale"]',
      ) as HTMLElement;
      expect(recoveredDiskRow).not.toHaveAttribute('data-truenas-storage-metrics-stale');
      expect(recoveredDiskRow.querySelector('[data-usage-reading="last-known"]')).toBeNull();
      expect(recoveredDiskRow.querySelector('[data-endurance-reading="last-known"]')).toBeNull();
      expect(recoveredDiskRow.querySelector('[data-temperature-reading="last-known"]')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('colours pool and dataset usage bars against TrueNAS usage defaults and overrides', async () => {
    vi.spyOn(AlertsAPI, 'getConfig').mockResolvedValue({
      enabled: true,
      activationState: 'active',
      hysteresisMargin: 5,
      truenasDefaults: { usage: { trigger: 85, clear: 80 } },
      overrides: {
        'pool-archive': { usage: { trigger: 95, clear: 90 } },
        'dataset-nvme': { usage: { trigger: 70, clear: 65 } },
      },
    } as unknown as AlertConfig);
    await useAlertsActivation().refreshConfig();

    const resources = [
      makeStorageResource({
        id: 'pool-archive',
        name: 'tank-archive',
        disk: { current: 88, used: 880, total: 1000 },
        storage: { topology: 'pool', platform: 'truenas', path: 'tank-archive' },
      }),
      makeStorageResource({
        id: 'pool-default',
        name: 'tank-default',
        disk: { current: 86, used: 860, total: 1000 },
        storage: { topology: 'pool', platform: 'truenas', path: 'tank-default' },
      }),
      makeStorageResource({
        id: 'dataset-nvme',
        name: 'tank-default/nvme',
        disk: { current: 74, used: 740, total: 1000 },
        storage: { topology: 'dataset', platform: 'truenas', path: '/mnt/tank-default/nvme' },
      }),
    ];

    try {
      const { container } = render(() => (
        <TrueNASStorageTopologyTable
          resources={resources}
          scope={resources}
          emptyIcon={<span />}
          emptyTitle="No storage"
          emptyDescription="No storage"
          showToolbar={false}
        />
      ));

      const barFor = (id: string) =>
        container.querySelector(`[data-truenas-storage-resource="${id}"] .progress-fill`);
      expect(barFor('pool-archive')).toHaveClass('bg-metric-normal-bg');
      expect(barFor('pool-default')).toHaveClass('bg-metric-critical-bg');
      expect(barFor('dataset-nvme')).toHaveClass('bg-metric-critical-bg');
    } finally {
      eventBus.emit('org_switched', 'reset');
      vi.restoreAllMocks();
    }
  });

  it('holds warning or critical tone on cooling TrueNAS disks with an open unacknowledged temperature alert', async () => {
    const getConfig = vi.spyOn(AlertsAPI, 'getConfig').mockResolvedValue({
      enabled: true,
      activationState: 'active',
      truenasDiskDefaults: { temperature: { trigger: 62, clear: 57 } },
      truenasDiskTemperatureByType: true,
    } as unknown as AlertConfig);
    await useAlertsActivation().refreshConfig();

    const makeDisk = (id: string, temperature: number) =>
      makeStorageResource({
        id,
        type: 'physical_disk',
        name: id,
        storage: undefined,
        physicalDisk: {
          devPath: `/dev/${id}`,
          serial: `serial-${id}`,
          diskType: 'sata',
          temperature,
        },
      });
    const resources = [makeDisk('disk-warn', 54), makeDisk('disk-ack', 54)];
    const activeAlerts: Record<string, Alert> = {
      'alert-warn': {
        id: 'alert-warn',
        type: 'temperature',
        level: 'warning',
        resourceId: 'disk-warn',
        resourceName: 'disk-warn',
        node: 'truenas-main',
        instance: 'truenas-1',
        message: 'Disk temperature at 54°C',
        value: 54,
        threshold: 62,
        startTime: '2026-12-31T00:00:00Z',
        acknowledged: false,
      },
      'alert-ack': {
        id: 'alert-ack',
        type: 'temperature',
        level: 'critical',
        resourceId: 'disk-ack',
        resourceName: 'disk-ack',
        node: 'truenas-main',
        instance: 'truenas-1',
        message: 'Disk temperature at 54°C',
        value: 54,
        threshold: 62,
        startTime: '2026-12-31T00:00:00Z',
        acknowledged: true,
      },
    };
    try {
      const { container } = render(() => (
        <WebSocketContext.Provider value={{ activeAlerts } as never}>
          <TrueNASStorageTopologyTable
            resources={resources}
            scope={resources}
            emptyIcon={<span />}
            emptyTitle="No storage"
            emptyDescription="No storage"
            showToolbar={false}
            kindFilter="disks"
          />
        </WebSocketContext.Provider>
      ));

      const warnRow = container.querySelector<HTMLElement>(
        '[data-truenas-storage-resource="disk-warn"]',
      )!;
      const ackRow = container.querySelector<HTMLElement>(
        '[data-truenas-storage-resource="disk-ack"]',
      )!;
      expect(
        [...warnRow.querySelectorAll('span')].find((el) => el.textContent === '54.0°C'),
      ).toHaveClass('text-amber-700');
      expect(
        [...ackRow.querySelectorAll('span')].find((el) => el.textContent === '54.0°C'),
      ).toHaveClass('text-green-700');
    } finally {
      getConfig.mockRestore();
      eventBus.emit('org_switched', 'reset');
    }
  });
});
