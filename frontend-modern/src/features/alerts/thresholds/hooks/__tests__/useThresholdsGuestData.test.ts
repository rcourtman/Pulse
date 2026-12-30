import { createRoot, createSignal } from 'solid-js';
import { describe, expect, it } from 'vitest';

import type { Resource } from '@/types/resource';
import { guestDiskDeferrals } from '@/components/Workloads/__fixtures__/guestDiskDeferrals';
import type { ThresholdsTableProps } from '../../types';
import { useThresholdsGuestData } from '../useThresholdsGuestData';

const filesystemGuest = (reason = '', power = 'running'): Resource => ({
  id: 'cluster-a:node-1:100',
  name: 'files',
  displayName: 'files',
  type: 'vm',
  status: 'online',
  platformId: 'cluster-a',
  platformType: 'proxmox-pve',
  sourceType: 'api',
  lastSeen: 1,
  proxmox: {
    instance: 'cluster-a',
    node: 'node-1',
    vmid: 100,
    diskStatusReason: reason,
    runtimeStatus: power,
    disks: [
      {
        device: '/dev/vda1',
        mountpoint: '/data',
        type: 'ext4',
        total: 10 * 1024 ** 3,
        used: 9 * 1024 ** 3,
        usage: 90,
      },
    ],
  },
});

function filesystemData(initial: Resource) {
  const [guest, setGuest] = createSignal(initial);
  const props = {
    allGuests: () => [guest()],
    overrides: () => [
      {
        id: 'guest-disk:guest:cluster-a:100/disk:data-dev-vda1',
        name: '/data',
        node: 'files',
        type: 'guestDisk',
        thresholds: { disk: 95 },
      },
    ],
    nodes: [],
    guestDefaults: { disk: 85 },
    backupDefaults: () => ({ enabled: false }),
    snapshotDefaults: () => ({ enabled: false }),
  } as unknown as ThresholdsTableProps;
  return {
    setGuest,
    data: useThresholdsGuestData({ props, editingId: () => null, searchTerm: () => '' }),
  };
}

describe('useThresholdsGuestData guest filesystems', () => {
  it.each(guestDiskDeferrals)(
    'distinguishes retained and unavailable %s readings without losing alert settings',
    (reason, message) => {
      createRoot((dispose) => {
        const { data, setGuest } = filesystemData(filesystemGuest(`prev-${reason}`));
        expect(data.guestDisksWithOverrides()).toEqual([
          expect.objectContaining({
            id: 'cluster-a:node-1:100-disk-data-dev-vda1',
            overrideStorageId: 'guest-disk:guest:cluster-a:100/disk:data-dev-vda1',
            subtitle: 'Last known 9.0 / 10.0 GB · 90.0%',
            readingMessage: `Using last known disk stats. ${message}`,
            thresholds: { disk: 95 },
            hasOverride: true,
          }),
        ]);
        setGuest(filesystemGuest(reason));
        expect(data.guestDisksWithOverrides()[0]).toMatchObject({
          subtitle: 'Usage unavailable',
          readingMessage: message,
          thresholds: { disk: 95 },
        });
        setGuest(filesystemGuest());
        expect(data.guestDisksWithOverrides()[0]).toMatchObject({
          subtitle: '9.0 / 10.0 GB · 90.0%',
          readingMessage: undefined,
          thresholds: { disk: 95 },
        });
        dispose();
      });
    },
  );

  it('uses native power state ahead of an online carrier and keeps restart deferral until a fresh zero', () => {
    createRoot((dispose) => {
      const { data, setGuest } = filesystemData(filesystemGuest('', 'stopped'));
      expect(data.guestDisksWithOverrides()[0]).toMatchObject({
        subtitle: 'Usage unavailable',
        readingMessage: 'Guest filesystem stats unavailable while the VM is stopped.',
      });
      setGuest(filesystemGuest('prev-agent-busy'));
      expect(data.guestDisksWithOverrides()[0].subtitle).toContain('Last known');
      const fresh = filesystemGuest();
      fresh.proxmox!.disks![0].used = 0;
      fresh.proxmox!.disks![0].usage = 0;
      setGuest(fresh);
      expect(data.guestDisksWithOverrides()[0]).toMatchObject({
        subtitle: '0.0 / 10.0 GB · 0.0%',
        readingMessage: undefined,
      });
      dispose();
    });
  });

  it('does not make LXC platform storage or native QGA filesystems stale because of another producer', () => {
    createRoot((dispose) => {
      const initial = filesystemGuest('prev-agent-busy', 'stopped');
      initial.type = 'system-container';
      const { data, setGuest } = filesystemData(initial);
      expect(data.guestDisksWithOverrides()[0]).toMatchObject({
        subtitle: '9.0 / 10.0 GB · 90.0%',
        readingMessage: undefined,
      });
      const native = filesystemGuest();
      native.agent = { stale: true };
      setGuest(native);
      expect(data.guestDisksWithOverrides()[0]).toMatchObject({
        subtitle: '9.0 / 10.0 GB · 90.0%',
        readingMessage: undefined,
      });
      dispose();
    });
  });

  it('explains a missing reading while keeping its saved override and identity editable', () => {
    createRoot((dispose) => {
      const initial = filesystemGuest('vm-locked');
      initial.proxmox!.disks = [];
      const { data } = filesystemData(initial);
      expect(data.guestDisksWithOverrides()[0]).toMatchObject({
        id: 'guest-disk:guest:cluster-a:100/disk:data-dev-vda1',
        overrideStorageId: 'guest-disk:guest:cluster-a:100/disk:data-dev-vda1',
        subtitle: 'Usage unavailable',
        readingMessage: 'No current filesystem reading. Saved alert settings are retained.',
        thresholds: { disk: 95 },
      });
      dispose();
    });
  });

  it('uses bounded read guidance rather than leaking an unknown provider reason', () => {
    createRoot((dispose) => {
      const { data } = filesystemData(filesystemGuest('private provider text'));
      expect(data.guestDisksWithOverrides()[0].subtitle).toBe('Usage unavailable');
      expect(data.guestDisksWithOverrides()[0].readingMessage).toContain('The cause is unknown');
      expect(data.guestDisksWithOverrides()[0].readingMessage).not.toContain(
        'private provider text',
      );
      dispose();
    });
  });

  it('projects QEMU guest-agent filesystems with stable override identities', () => {
    createRoot((dispose) => {
      const props = {
        allGuests: () => [
          {
            id: 'cluster-a:node-1:100',
            name: 'flatcar',
            platformId: 'cluster-a',
            status: 'online',
            type: 'vm',
            lastSeen: 1,
            proxmox: {
              instance: 'cluster-a',
              node: 'node-1',
              vmid: 100,
              disks: [
                {
                  device: '/dev/vda1',
                  free: 3,
                  mountpoint: '/boot',
                  total: 100,
                  type: 'ext4',
                  usage: 97,
                  used: 97,
                },
              ],
            },
          },
        ],
        backupDefaults: () => ({ enabled: false }),
        guestDefaults: { disk: 85 },
        nodes: [],
        overrides: () => [
          {
            id: 'guest-disk:guest:cluster-a:100/disk:boot-dev-vda1',
            name: '/boot',
            type: 'guestDisk',
            disabled: true,
            thresholds: {},
          },
        ],
        snapshotDefaults: () => ({ enabled: false }),
      } as unknown as ThresholdsTableProps;

      const data = useThresholdsGuestData({
        props,
        editingId: () => null,
        searchTerm: () => '',
      });

      expect(data.guestDisksWithOverrides()).toEqual([
        expect.objectContaining({
          id: 'cluster-a:node-1:100-disk-boot-dev-vda1',
          overrideStorageId: 'guest-disk:guest:cluster-a:100/disk:boot-dev-vda1',
          name: '/boot',
          node: 'flatcar',
          type: 'guestDisk',
          disabled: true,
          hasOverride: true,
          defaults: { disk: 85 },
        }),
      ]);
      expect(Object.keys(data.guestDisksGroupedByGuest())).toEqual(['flatcar · cluster-a/100']);
      dispose();
    });
  });

  it('projects filesystems whose serialized usage was omitted without crashing', () => {
    createRoot((dispose) => {
      const props = {
        allGuests: () => [
          {
            id: 'cluster-a:node-1:101',
            name: 'files',
            platformId: 'cluster-a',
            status: 'online',
            type: 'ct',
            lastSeen: 1,
            proxmox: {
              instance: 'cluster-a',
              node: 'node-1',
              vmid: 101,
              // The unified resources payload drops zero-valued numerics, so
              // an untouched filesystem arrives with no usage/used fields.
              disks: [
                {
                  device: 'rootfs',
                  mountpoint: '/',
                  total: 107374182400,
                  type: 'ext4',
                },
                {
                  device: 'mp0',
                  mountpoint: '/data',
                  total: 214748364800,
                  used: 107374182400,
                  free: 107374182400,
                  type: 'ext4',
                },
              ],
            },
          },
        ],
        backupDefaults: () => ({ enabled: false }),
        guestDefaults: { disk: 85 },
        nodes: [],
        overrides: () => [],
        snapshotDefaults: () => ({ enabled: false }),
      } as unknown as ThresholdsTableProps;

      const data = useThresholdsGuestData({
        props,
        editingId: () => null,
        searchTerm: () => '',
      });

      expect(data.guestDisksWithOverrides()).toEqual([
        expect.objectContaining({
          name: '/',
          subtitle: '0.0 / 100.0 GB · 0.0%',
        }),
        expect.objectContaining({
          name: '/data',
          subtitle: '100.0 / 200.0 GB · 50.0%',
        }),
      ]);
      dispose();
    });
  });

  it('keeps a persisted filesystem override visible after its guest disappears', () => {
    createRoot((dispose) => {
      const props = {
        allGuests: () => [],
        backupDefaults: () => ({ enabled: false }),
        guestDefaults: { disk: 85 },
        nodes: [],
        overrides: () => [
          {
            id: 'guest-disk:guest:cluster-a:100/disk:boot',
            name: '/boot',
            node: 'flatcar',
            type: 'guestDisk',
            thresholds: { disk: 99 },
          },
        ],
        snapshotDefaults: () => ({ enabled: false }),
      } as unknown as ThresholdsTableProps;

      const data = useThresholdsGuestData({
        props,
        editingId: () => null,
        searchTerm: () => '',
      });

      expect(data.guestDisksWithOverrides()).toEqual([
        expect.objectContaining({
          id: 'guest-disk:guest:cluster-a:100/disk:boot',
          name: '/boot',
          node: 'flatcar',
          status: 'unknown',
          thresholds: { disk: 99 },
        }),
      ]);
      dispose();
    });
  });
});

describe('useThresholdsGuestData VMs without memory alerts', () => {
  const vm = (
    name: string,
    source: string,
    extra: { osName?: string; state?: string; type?: Resource['type'] } = {},
  ): Resource => ({
    id: `cluster-a:node-1:${name}`,
    name,
    displayName: name,
    type: extra.type ?? 'vm',
    status: 'online',
    platformId: 'cluster-a',
    platformType: 'proxmox-pve',
    sourceType: 'api',
    lastSeen: 1,
    memory: {
      current: 60,
      observation: {
        state: extra.state ?? 'current',
        source,
        observedAt: new Date(Date.now() - 1000).toISOString(),
      },
    },
    proxmox: { instance: 'cluster-a', node: 'node-1', osName: extra.osName },
  });
  const names = (guests: Resource[], memory = 85, overrides: unknown[] = []) =>
    createRoot((dispose) => {
      const props = {
        allGuests: () => guests,
        overrides: () => overrides,
        nodes: [],
        guestDefaults: { memory },
        backupDefaults: () => ({ enabled: false }),
        snapshotDefaults: () => ({ enabled: false }),
      } as unknown as ThresholdsTableProps;
      const result = useThresholdsGuestData({
        props,
        editingId: () => null,
        searchTerm: () => 'nothing matches this',
      }).cachedMemoryVMNames();
      dispose();
      return result;
    });

  it('names the VMs the alert engine skips, whatever the search box says', () => {
    expect(
      names([
        vm('web', 'cluster-resources'),
        vm('app', 'status-mem', { osName: 'Ubuntu' }),
        vm('win', 'status-mem', { osName: 'Microsoft Windows Server 2022' }),
        vm('agent', 'agent'),
        vm('qga', 'guest-agent-meminfo'),
        vm('old', 'status-mem', { state: 'last-known' }),
        vm('lxc', 'cluster-resources', { type: 'system-container' }),
      ]),
    ).toEqual(['app', 'web']);
  });

  it('follows the engine for an agent-only Windows VM and a slow browser clock', () => {
    const windows = vm('win', 'status-mem');
    windows.agent = { osName: 'Microsoft Windows 11 Pro', stale: true };
    const ahead = vm('ahead', 'status-mem');
    ahead.memory!.observation!.observedAt = new Date(Date.now() + 30_000).toISOString();
    expect(names([windows, ahead])).toEqual(['ahead', 'win']);
  });

  it('leaves out VMs whose memory alerts are off anyway', () => {
    const guest = vm('app', 'status-mem');
    expect(names([guest], 0)).toEqual([]);
    expect(names([guest], 85, [{ id: guest.id, disabled: true, thresholds: {} }])).toEqual([]);
    expect(names([guest], 0, [{ id: guest.id, thresholds: { memory: 90 } }])).toEqual(['app']);
  });
});

describe('useThresholdsGuestData guest search', () => {
  const guest = (vmid: number, name: string, node: string, instance = 'cluster-a'): Resource => ({
    id: `${instance}:${node}:${vmid}`,
    name,
    displayName: name,
    type: 'vm',
    status: 'online',
    platformId: instance,
    platformType: 'proxmox-pve',
    sourceType: 'api',
    lastSeen: 1,
    proxmox: { instance, node, vmid },
  });

  it('picks from the rows it already has, and follows guest and setting changes', () => {
    createRoot((dispose) => {
      const [guests, setGuests] = createSignal([
        guest(110, 'web10', 'pve1'),
        guest(102, 'web2', 'pve2'),
        guest(201, 'mail', 'backup-node', 'site-b'),
      ]);
      const [overrides, setOverrides] = createSignal<unknown[]>([]);
      const [search, setSearch] = createSignal('');
      const [editing, setEditing] = createSignal<string | null>(null);
      const data = useThresholdsGuestData({
        props: {
          allGuests: guests,
          overrides,
          nodes: [],
          guestDefaults: { cpu: 80 },
          backupDefaults: () => ({ enabled: false }),
          snapshotDefaults: () => ({ enabled: false }),
        } as unknown as ThresholdsTableProps,
        editingId: editing,
        searchTerm: search,
      });
      const shown = () => data.guestsFlat().map((row) => row.name);

      expect(shown()).toEqual(['web2', 'web10', 'mail']);
      const web2 = data.guestsFlat()[0];

      setSearch('WEB');
      expect(shown()).toEqual(['web2', 'web10']);
      expect(Object.keys(data.guestsGroupedByNode())).toEqual(['cluster-a']);
      expect(data.guestsFlat()[0]).toBe(web2);
      setSearch('201');
      expect(shown()).toEqual(['mail']);
      setSearch('backup-n');
      expect(shown()).toEqual(['mail']);
      setSearch('nothing');
      expect(data.guestsGroupedByNode()).toEqual({});

      setSearch('web');
      setOverrides([{ id: 'cluster-a:pve2:102', type: 'guest', thresholds: { cpu: 95 } }]);
      expect(data.guestsFlat()[0]).toMatchObject({ hasOverride: true, thresholds: { cpu: 95 } });
      setGuests([guest(103, 'web3', 'pve1')]);
      expect(shown()).toEqual(['web3']);

      // Rows hold still while one is being edited, and catch up afterwards.
      setEditing('cluster-a:pve1:103');
      setGuests([guest(104, 'web4', 'pve1')]);
      expect(shown()).toEqual(['web3']);
      setEditing(null);
      expect(shown()).toEqual(['web4']);
      dispose();
    });
  });

  it('resolves backup.inheritEnabled against live backupDefaults while keeping explicit guest switches pinned', () => {
    createRoot((dispose) => {
      const [backupEnabled, setBackupEnabled] = createSignal(true);
      const guests = [
        {
          id: 'cluster-a:pve1:101',
          name: 'explicit-on',
          displayName: 'explicit-on',
          type: 'vm',
          status: 'running',
          platformId: 'cluster-a',
          platformType: 'proxmox-pve',
          sourceType: 'api',
          lastSeen: 1,
          proxmox: { instance: 'cluster-a', node: 'pve1', vmid: 101 },
        },
        {
          id: 'cluster-a:pve1:102',
          name: 'display-only',
          displayName: 'display-only',
          type: 'vm',
          status: 'running',
          platformId: 'cluster-a',
          platformType: 'proxmox-pve',
          sourceType: 'api',
          lastSeen: 1,
          proxmox: { instance: 'cluster-a', node: 'pve1', vmid: 102 },
        },
      ] as unknown as Resource[];

      const data = useThresholdsGuestData({
        props: {
          allGuests: () => guests,
          overrides: () => [
            {
              id: 'guest:cluster-a:101',
              type: 'guest',
              thresholds: {},
              backup: { enabled: true, warningDays: 0, criticalDays: 0 },
            },
            {
              id: 'guest:cluster-a:102',
              type: 'guest',
              thresholds: {},
              backup: {
                inheritEnabled: true,
                enabled: true,
                warningDays: 0,
                criticalDays: 0,
                excludeFromCoverage: true,
              },
            },
          ],
          nodes: [],
          guestDefaults: { cpu: 80 },
          backupDefaults: () => ({ enabled: backupEnabled(), warningDays: 7, criticalDays: 14 }),
          snapshotDefaults: () => ({ enabled: false }),
        } as unknown as ThresholdsTableProps,
        editingId: () => null,
        searchTerm: () => '',
      });

      const byName = () =>
        Object.fromEntries(data.guestsFlat().map((row) => [row.name, row.backup?.enabled]));

      expect(byName()).toEqual({ 'display-only': true, 'explicit-on': true });

      setBackupEnabled(false);
      expect(byName()).toEqual({ 'display-only': false, 'explicit-on': true });

      setBackupEnabled(true);
      expect(byName()).toEqual({ 'display-only': true, 'explicit-on': true });
      dispose();
    });
  });
});
