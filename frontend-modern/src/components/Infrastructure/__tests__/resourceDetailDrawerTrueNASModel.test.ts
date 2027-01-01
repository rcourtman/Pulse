import { describe, expect, it } from 'vitest';
import { buildTrueNASDetailSections } from '@/components/Infrastructure/resourceDetailDrawerTrueNASModel';
import { isDrawerContentCard } from '@/components/Infrastructure/resourceDetailDrawerOverviewModel';
import type { Resource } from '@/types/resource';

const baseResource = (overrides: Partial<Resource>): Resource =>
  ({
    id: 'truenas-resource',
    type: 'vm',
    name: 'truenas-resource',
    displayName: 'TrueNAS resource',
    platformId: 'truenas-main',
    platformType: 'truenas',
    sourceType: 'api',
    status: 'online',
    ...overrides,
  }) as Resource;

describe('resourceDetailDrawerTrueNASModel', () => {
  it('summarizes native TrueNAS system metadata for the detail drawer', () => {
    const resource = baseResource({
      type: 'agent',
      displayName: 'truenas-main',
      uptime: 42 * 86_400,
      truenas: {
        hostname: 'truenas-main',
        version: 'TrueNAS-SCALE-24.10.2',
        storageRisk: { level: 'warning' },
        storageRiskSummary: 'ZFS pool archive is DEGRADED',
        storagePostureSummary: 'One pool needs attention',
        protectionReduced: true,
        protectionSummary: 'Snapshots are current but replication is degraded',
        services: [
          { id: '1', service: 'smb', enabled: true, state: 'RUNNING', pids: [2418, 2420] },
          { id: '2', service: 'nfs', enabled: true, state: 'RUNNING', pids: [2501] },
          { id: '3', service: 'ssh', enabled: false, state: 'STOPPED' },
          { id: '4', service: 'smartd', enabled: true, state: 'STOPPED' },
        ],
      },
    });

    expect(buildTrueNASDetailSections(resource).map((section) => section.label)).toEqual([
      'System',
      'Storage Health',
      'Services',
    ]);
    expect(buildTrueNASDetailSections(resource)[2]?.rows).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ label: 'Running', value: '2 services' }),
        expect.objectContaining({ label: 'Disabled', value: '1 service' }),
        expect.objectContaining({ label: 'Names', value: 'SMB, NFS, SSH, SMART' }),
      ]),
    );
  });

  it('summarizes native vm.query metadata for the detail drawer', () => {
    const resource = baseResource({
      type: 'vm',
      truenas: {
        vm: {
          name: 'ubuntu-build',
          state: 'RUNNING',
          vcpus: 4,
          memoryBytes: 8 * 1024 ** 3,
          deviceCount: 3,
          diskCount: 1,
          nicCount: 1,
          bootloader: 'UEFI',
          secureBoot: true,
          trustedPlatformModule: true,
        },
      },
    });

    expect(buildTrueNASDetailSections(resource).map((section) => section.label)).toEqual([
      'Compute',
      'Runtime',
      'Devices',
      'Flags',
    ]);
  });

  it("counts a VM's CPUs across its sockets, cores and threads", () => {
    const vmWith = (vcpus: number, cores: number, threads: number) =>
      baseResource({ type: 'vm', truenas: { vm: { state: 'RUNNING', vcpus, cores, threads } } });
    const valueOf = (resource: Resource, label: string) =>
      buildTrueNASDetailSections(resource)
        .flatMap((section) => section.rows)
        .find((item) => item.label === label)?.value;

    // vm.query as TrueNAS returns it for a VM set up as 1 CPU with 4 cores.
    expect(valueOf(vmWith(1, 4, 1), 'vCPU')).toBe('4 vCPU');
    expect(valueOf(vmWith(1, 4, 1), 'Topology')).toBe('4 cores x 1 threads');
    expect(valueOf(vmWith(2, 2, 2), 'vCPU')).toBe('8 vCPU');
    expect(valueOf(vmWith(2, 2, 2), 'Topology')).toBe('2 sockets x 2 cores x 2 threads');
  });

  it('says a stopped VM set to autostart should be running', () => {
    const stoppedOnPurpose = baseResource({
      type: 'vm',
      truenas: { vm: { name: 'ubuntu-build', state: 'STOPPED', vcpus: 2, autostart: false } },
    });
    const shouldRun = baseResource({
      type: 'vm',
      truenas: { vm: { name: 'router', state: 'STOPPED', vcpus: 2, autostart: true } },
    });

    const compute = buildTrueNASDetailSections(shouldRun).find(
      (section) => section.label === 'Compute',
    );
    expect(compute?.rows).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ label: 'Condition', value: 'Should be running' }),
      ]),
    );
    const onPurposeCompute = buildTrueNASDetailSections(stoppedOnPurpose).find(
      (section) => section.label === 'Compute',
    );
    expect(onPurposeCompute?.rows.map((row) => row.label)).not.toContain('Condition');

    // The same rule as the VMs table: libvirt aliases, the resource status
    // when TrueNAS sent no state, and no claim while TrueNAS data is stale.
    const shutOff = baseResource({
      type: 'vm',
      truenas: { vm: { name: 'router', domainState: 'SHUTOFF', autostart: true } },
    });
    const statusOnly = baseResource({
      type: 'vm',
      status: 'offline',
      truenas: { vm: { name: 'router', autostart: true } },
    });
    const stale = baseResource({
      type: 'vm',
      truenas: { vm: { name: 'router', state: 'STOPPED', autostart: true } },
      platformData: { sourceStatus: { truenas: { status: 'stale' } } },
    });
    const conditionOf = (resource: Resource) =>
      buildTrueNASDetailSections(resource)
        .flatMap((section) => section.rows)
        .find((row) => row.label === 'Condition')?.value;
    expect(conditionOf(shutOff)).toBe('Should be running');
    expect(conditionOf(statusOnly)).toBe('Should be running');
    expect(conditionOf(stale)).toBeUndefined();
  });

  it('summarizes native app.query metadata for the detail drawer', () => {
    const resource = baseResource({
      type: 'app-container',
      truenas: {
        app: {
          name: 'nextcloud',
          state: 'RUNNING',
          humanVersion: '29.0.0',
          containerCount: 2,
          upgradeAvailable: true,
          imageUpdatesAvailable: false,
          usedHostIps: ['0.0.0.0'],
          usedPorts: [
            {
              containerPort: 443,
              protocol: 'tcp',
              hostPorts: [{ hostIp: '0.0.0.0', hostPort: 30443 }],
            },
            {
              containerPort: 80,
              protocol: 'tcp',
              hostPorts: [{ hostIp: '0.0.0.0', hostPort: 30080 }],
            },
          ],
          volumes: [{ source: '/mnt/tank/apps/nextcloud', destination: '/data' }],
          images: ['nextcloud:29'],
        },
      },
    });

    expect(buildTrueNASDetailSections(resource).map((section) => section.label)).toEqual([
      'App',
      'Networking',
      'Storage',
    ]);
  });

  it('says an SMB share is not browsable when TrueNAS hides it, and leaves NFS alone', () => {
    const browsable = (protocol: string) =>
      buildTrueNASDetailSections(
        baseResource({
          type: 'network-share',
          truenas: { share: { name: 'Media', protocol, enabled: true, readOnly: false } },
        }),
      )
        .flatMap((section) => section.rows)
        .find((row) => row.label === 'Browsable')?.value;
    expect(browsable('SMB')).toBe('No');
    expect(browsable('NFS')).toBeUndefined();
  });

  it('summarizes native SMB and NFS share metadata for the detail drawer', () => {
    const resource = baseResource({
      type: 'network-share',
      truenas: {
        share: {
          name: 'Media',
          protocol: 'SMB',
          dataset: 'tank/media',
          path: '/mnt/tank/media',
          enabled: true,
          readOnly: false,
          browsable: true,
          accessBasedEnumeration: true,
          auditEnabled: true,
          aliases: ['media'],
        },
      },
    });

    expect(buildTrueNASDetailSections(resource).map((section) => section.label)).toEqual([
      'Share',
      'Access',
      'Clients',
    ]);
  });

  it('summarizes native TrueNAS storage pool metadata for the detail drawer', () => {
    const resource = baseResource({
      type: 'storage',
      displayName: 'archive',
      status: 'degraded',
      platformScopes: ['truenas'],
      disk: {
        current: 35.2,
        used: 25.3 * 1024 ** 4,
        total: 72 * 1024 ** 4,
      },
      childCount: 4,
      storage: {
        type: 'zfs-pool',
        topology: 'pool',
        platform: 'truenas',
        protection: 'zfs',
        zfsPoolState: 'DEGRADED',
        risk: {
          level: 'warning',
          reasons: [
            {
              code: 'zfs_pool_state',
              severity: 'warning',
              summary: 'ZFS pool archive is DEGRADED',
            },
          ],
        },
        riskSummary: 'ZFS pool archive is DEGRADED',
        protectionReduced: true,
        protectionSummary: 'ZFS pool archive is DEGRADED',
      },
    });

    expect(buildTrueNASDetailSections(resource).map((section) => section.label)).toEqual([
      'Storage',
      'Capacity',
      'Health',
    ]);
    expect(buildTrueNASDetailSections(resource)[0]?.rows).toEqual(
      expect.arrayContaining([expect.objectContaining({ label: 'Protection', value: 'ZFS' })]),
    );
  });

  it('renders actionable canonical and native ZFS evidence without inventing a failed disk', () => {
    const resource = baseResource({
      type: 'storage',
      displayName: 'tank',
      status: 'degraded',
      platformScopes: ['truenas'],
      storage: {
        type: 'zfs-pool',
        topology: 'pool',
        vdevLayout: 'mirror',
        platform: 'truenas',
        zfsPoolState: 'DEGRADED',
        poolHealth: {
          scope: 'pool',
          provider: 'truenas',
          nativeId: 'pool-guid',
          canonicalState: 'DEGRADED',
          nativeState: 'DEGRADED',
          severity: 'critical',
          summary: 'Pool tank is degraded with a missing mirror member',
          recommendation: 'Confirm the affected mirror member in TrueNAS before replacement.',
          source: 'pool.query',
          evidenceCodes: ['zfs_pool_state', 'zfs_device_missing'],
        },
        zfsPool: {
          name: 'tank',
          state: 'DEGRADED',
          status: 'Degraded',
          scan: 'RESILVER SCANNING',
          scanDetails: {
            function: 'RESILVER',
            state: 'SCANNING',
            percentage: 33.3,
          },
          readErrors: 1,
          writeErrors: 0,
          checksumErrors: 2,
          devices: [
            {
              name: 'missing',
              type: 'UNAVAIL_DISK',
              role: 'data',
              parent: 'mirror-0',
              path: '/dev/disk/by-partuuid/missing',
              state: 'UNAVAIL',
              readErrors: 1,
              writeErrors: 0,
              checksumErrors: 0,
              missing: true,
            },
          ],
        },
      },
    });

    const sections = buildTrueNASDetailSections(resource);
    const healthRows = sections.find((section) => section.label === 'Health')?.rows;
    // The pool's health is an Overview card: what is wrong and what to do.
    expect(healthRows).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ label: 'State', value: 'DEGRADED', tone: 'warning' }),
        expect.objectContaining({
          label: 'Scan / resilver',
          value: 'Resilver Scanning (33.3%)',
        }),
        expect.objectContaining({
          label: 'ZFS errors',
          value: 'Read 1 · Write 0 · Checksum 2',
        }),
        expect.objectContaining({
          label: 'Affected vdevs',
          value: '/dev/disk/by-partuuid/missing (Data / Unavail Disk): Missing · R 1 W 0 C 0',
        }),
        expect.objectContaining({
          label: 'Recommended',
          value: 'Confirm the affected mirror member in TrueNAS before replacement.',
        }),
      ]),
    );
    // The canonical state repeats the pool state, so it is not shown twice.
    expect(healthRows?.find((row) => row.label === 'Pool health')).toBeUndefined();
    // Evidence codes and native state stay under Details.
    expect(sections.find((section) => section.label === 'Health evidence')?.rows).toEqual([
      expect.objectContaining({ label: 'Native state', value: 'DEGRADED' }),
      expect.objectContaining({ label: 'Evidence', value: 'zfs_pool_state, zfs_device_missing' }),
      expect.objectContaining({ label: 'Evidence source', value: 'pool.query' }),
    ]);
  });

  it('summarizes native TrueNAS physical disk metadata for the detail drawer', () => {
    const resource = baseResource({
      type: 'physical_disk',
      displayName: 'sdc',
      platformScopes: ['truenas'],
      physicalDisk: {
        devPath: '/dev/sdc',
        model: 'WD Red Pro',
        serial: 'WD-WX12A3456',
        diskType: 'sata',
        sizeBytes: 24 * 1024 ** 4,
        health: 'DEGRADED',
        temperature: 39,
        rpm: 7200,
        smart: {
          powerOnHours: 10_240,
          reallocatedSectors: 4,
          pendingSectors: 1,
        },
      },
    });

    expect(buildTrueNASDetailSections(resource).map((section) => section.label)).toEqual([
      'Disk',
      'Health',
      'SMART',
    ]);
  });

  it.each([
    ['sata', 'SATA'],
    ['sas', 'SAS'],
    ['scsi', 'SCSI'],
    ['usb', 'USB'],
    ['nvme', 'NVMe'],
  ])('names a disk of type %s in the drawer', (diskType, label) => {
    const resource = baseResource({
      type: 'physical_disk',
      platformScopes: ['truenas'],
      physicalDisk: { devPath: '/dev/sdc', diskType },
    });
    expect(
      buildTrueNASDetailSections(resource)
        .flatMap((section) => section.rows)
        .find((row) => row.label === 'Type')?.value,
    ).toBe(label);
  });

  it('shows a retained disk temperature as last known, with its reason and no heat tone', () => {
    // A TrueNAS disk merged with a host agent's row keeps the agent's last
    // reading after the agent stops reporting. It is not current, so it must
    // not read as a disk running hot now, nor sit in the summary as a reading.
    const disk = (state: 'available' | 'unavailable') =>
      baseResource({
        type: 'physical_disk',
        displayName: 'sdc',
        platformScopes: ['truenas'],
        physicalDisk: {
          devPath: '/dev/sdc',
          diskType: 'sata',
          sizeBytes: 24 * 1024 ** 4,
          health: 'PASSED',
          temperature: 61,
          collection: {
            temperature: { state, source: 'agent', reason: 'host agent stopped reporting' },
          },
        },
      });
    const sataTrigger = () => ({ warning: 50, critical: 55 });
    const temperatureRow = (resource: Resource) =>
      buildTrueNASDetailSections(resource, sataTrigger)
        .find((section) => section.label === 'Health')
        ?.rows.find((row) => row.label === 'Temperature');

    expect(temperatureRow(disk('unavailable'))).toMatchObject({
      value: '61°C (last known)',
      tone: 'muted',
      title: 'Last known reading, not current: host agent stopped reporting',
    });

    expect(temperatureRow(disk('available'))).toMatchObject({ value: '61°C', tone: 'danger' });
    expect(temperatureRow(disk('available'))?.title).toBeUndefined();
  });

  it('aligns TrueNAS disk temperature tone with critical/warning thresholds, open alerts, and stale polls', () => {
    const thresholds = () => ({ warning: 65, critical: 70 });
    const makeDisk = (temperature: number, extra: Partial<Resource> = {}) =>
      baseResource({
        type: 'physical_disk',
        displayName: 'nvme0n1',
        platformScopes: ['truenas'],
        physicalDisk: {
          devPath: '/dev/nvme0n1',
          diskType: 'nvme',
          health: 'PASSED',
          temperature,
        },
        ...extra,
      });
    const tempRow = (
      resource: Resource,
      openAlert?: 'warning' | 'critical' | null,
      nowMs?: number,
    ) =>
      buildTrueNASDetailSections(resource, thresholds, nowMs, openAlert)
        .find((section) => section.label === 'Health')
        ?.rows.find((row) => row.label === 'Temperature');

    expect(tempRow(makeDisk(72))).toMatchObject({ value: '72°C', tone: 'danger' });
    expect(tempRow(makeDisk(67))).toMatchObject({ value: '67°C', tone: 'warning' });
    expect(tempRow(makeDisk(60))).toMatchObject({ value: '60°C', tone: 'default' });
    // Cooling disk holds open unacknowledged temperature alert severity.
    expect(tempRow(makeDisk(60), 'critical')).toMatchObject({ value: '60°C', tone: 'danger' });
    expect(tempRow(makeDisk(60), 'warning')).toMatchObject({ value: '60°C', tone: 'warning' });
    // Stale TrueNAS disk treats retained temperature as last known with no heat tone.
    const staleDisk = makeDisk(72, {
      sourceStatus: { truenas: { status: 'error', error: 'API timeout' } },
    });
    expect(tempRow(staleDisk, 'critical')).toMatchObject({
      value: '72°C (last known)',
      tone: 'muted',
    });
  });

  it('shows the vdev layout as the storage kind while topology stays the pool discriminator', () => {
    // Regression guard for 599c8e634. `topology` is the cross-provider
    // discriminator ('pool' | 'dataset' | ...); the ZFS layout belongs in
    // `vdevLayout`. The drawer prefers the layout for display but must not
    // depend on it being in `topology`.
    const withLayout = baseResource({
      type: 'storage',
      displayName: 'tank',
      storage: {
        type: 'zfs-pool',
        topology: 'pool',
        vdevLayout: 'raidz2',
        platform: 'truenas',
      },
    } as Partial<Resource>);
    const kindOf = (resource: Resource) =>
      buildTrueNASDetailSections(resource)
        .flatMap((section) => section.rows)
        .find((row) => row.label === 'Kind')?.value;

    expect(kindOf(withLayout)).toBe('Raidz2');

    const withoutLayout = baseResource({
      type: 'storage',
      displayName: 'tank',
      storage: {
        type: 'zfs-pool',
        topology: 'pool',
        platform: 'truenas',
      },
    } as Partial<Resource>);

    expect(kindOf(withoutLayout)).toBe('Pool');
  });

  it('keeps pool health and disk health and SMART as Overview content cards', () => {
    const cards = (resource: Resource) =>
      buildTrueNASDetailSections(resource)
        .filter(isDrawerContentCard)
        .map((section) => section.label);
    const pool = baseResource({
      type: 'storage',
      platformScopes: ['truenas'],
      storage: { type: 'zfs-pool', topology: 'pool', platform: 'truenas', zfsPoolState: 'ONLINE' },
    });
    expect(cards(pool)).toEqual(['Health']);
    // A dataset has no pool health of its own: its state stays in Storage.
    const dataset = baseResource({
      type: 'storage',
      platformScopes: ['truenas'],
      tags: ['truenas', 'dataset', 'zfs', 'state:readonly'],
      storage: { type: 'zfs-dataset', topology: 'dataset', platform: 'truenas' },
    });
    expect(cards(dataset)).toEqual([]);
    expect(
      buildTrueNASDetailSections(dataset)
        .find((section) => section.label === 'Storage')
        ?.rows.map((row) => row.label),
    ).toContain('State');
    // Read-only is a fact, not a fault, so it carries no tone.
    expect(
      buildTrueNASDetailSections(dataset)
        .flatMap((section) => section.rows)
        .find((row) => row.label === 'Read-only'),
    ).toEqual({ label: 'Read-only', value: 'Yes' });
    const disk = baseResource({
      type: 'physical_disk',
      platformScopes: ['truenas'],
      physicalDisk: { devPath: '/dev/sdc', health: 'PASSED', smart: { powerOnHours: 10 } },
    });
    expect(cards(disk)).toEqual(['Health', 'SMART']);
  });

  it('states one storage summary once when several fields repeat it', () => {
    const resource = baseResource({
      type: 'agent',
      truenas: {
        storageRisk: { level: 'warning' },
        storageRiskSummary: 'ZFS pool archive is DEGRADED',
        storagePostureSummary: 'ZFS pool archive is DEGRADED',
        protectionSummary: 'ZFS pool archive is DEGRADED',
      },
    });
    const health = buildTrueNASDetailSections(resource).find(
      (section) => section.label === 'Storage Health',
    );
    expect(
      health?.rows
        .filter((row) => row.value === 'ZFS pool archive is DEGRADED')
        .map((row) => row.label),
    ).toEqual(['Storage summary']);
  });

  it('wraps disk identifiers an operator copies', () => {
    const disk = baseResource({
      type: 'physical_disk',
      platformScopes: ['truenas'],
      physicalDisk: { devPath: '/dev/sdc', serial: 'WD-WX12A3456', wwn: '0x5000c500a1b2c3d4' },
    });
    const identity = buildTrueNASDetailSections(disk).find((section) => section.label === 'Disk');
    expect(identity?.rows.filter((row) => row.wrap).map((row) => row.label)).toEqual([
      'Device',
      'Serial',
      'WWN',
    ]);
  });

  it('drops false-green success tones and surfaces Readings on stale or collection-errored TrueNAS drawers', () => {
    const staleHealth = {
      verdict: 'stale' as const,
      reasons: [{ code: 'telemetry_stale', detail: '19m' }],
    };
    const errorSource = { truenas: { status: 'error', error: 'API key unauthorized' } };

    const staleSystem = baseResource({
      type: 'agent',
      platformScopes: ['truenas'],
      health: staleHealth,
      truenas: {
        hostname: 'nas-archive',
        protectionReduced: false,
        rebuildInProgress: false,
        services: [{ id: '1', service: 'smb', enabled: true, state: 'RUNNING' }],
      },
    });
    const systemSections = buildTrueNASDetailSections(staleSystem);
    expect(systemSections.flatMap((s) => s.rows).some((r) => r.tone === 'success')).toBe(false);
    expect(systemSections[0]?.rows[0]).toMatchObject({
      label: 'Readings',
      value: 'No TrueNAS report for 19m — showing the last values received.',
      tone: 'warning',
    });

    const stalePool = baseResource({
      type: 'storage',
      platformScopes: ['truenas'],
      health: staleHealth,
      storage: {
        type: 'zfs-pool',
        topology: 'pool',
        platform: 'truenas',
        zfsPoolState: 'ONLINE',
        protectionReduced: false,
      },
    });
    const poolSections = buildTrueNASDetailSections(stalePool);
    const poolHealthRows = poolSections.find((s) => s.label === 'Health')?.rows ?? [];
    expect(poolHealthRows).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ label: 'State', value: 'ONLINE', tone: 'default' }),
        expect.objectContaining({ label: 'Protection reduced', value: 'No', tone: 'default' }),
      ]),
    );
    expect(poolSections.flatMap((s) => s.rows).some((r) => r.tone === 'success')).toBe(false);

    const erroredDisk = baseResource({
      type: 'physical_disk',
      platformScopes: ['truenas'],
      sourceStatus: errorSource,
      physicalDisk: { devPath: '/dev/nvme0n1', health: 'PASSED', temperature: 38 },
    });
    const diskSections = buildTrueNASDetailSections(erroredDisk);
    expect(diskSections.find((s) => s.label === 'Health')?.rows).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ label: 'Health', value: 'Passed', tone: 'default' }),
      ]),
    );
    expect(diskSections[0]?.rows[0]).toMatchObject({
      label: 'Readings',
      value: 'TrueNAS collection error: API key unauthorized',
      tone: 'warning',
    });

    const staleApp = baseResource({
      type: 'app-container',
      sourceStatus: errorSource,
      truenas: {
        app: {
          name: 'nextcloud',
          state: 'RUNNING',
          upgradeAvailable: false,
          imageUpdatesAvailable: false,
        },
      },
    });
    const staleVm = baseResource({
      type: 'vm',
      health: staleHealth,
      truenas: { vm: { name: 'debian', state: 'RUNNING' } },
    });
    const staleShare = baseResource({
      type: 'network-share',
      sourceStatus: errorSource,
      truenas: { share: { name: 'media', protocol: 'SMB', enabled: true } },
    });
    for (const resource of [staleApp, staleVm, staleShare]) {
      const rows = buildTrueNASDetailSections(resource).flatMap((s) => s.rows);
      expect(rows.some((r) => r.label === 'Readings' && r.tone === 'warning')).toBe(true);
      expect(rows.some((r) => r.tone === 'success')).toBe(false);
    }

    // Degraded/warning tones remain preserved on stale pools.
    const staleDegradedPool = baseResource({
      type: 'storage',
      platformScopes: ['truenas'],
      sourceStatus: errorSource,
      storage: {
        type: 'zfs-pool',
        topology: 'pool',
        platform: 'truenas',
        zfsPoolState: 'DEGRADED',
        protectionReduced: true,
      },
    });
    const degradedRows = buildTrueNASDetailSections(staleDegradedPool).find(
      (s) => s.label === 'Health',
    )?.rows;
    expect(degradedRows).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ label: 'State', value: 'DEGRADED', tone: 'warning' }),
        expect.objectContaining({ label: 'Protection reduced', value: 'Yes', tone: 'warning' }),
      ]),
    );
  });

  it('derives live-ticking Readings silence age from sourceStatus.truenas.lastSeen and ignores Go zero-time and linked-agent lastSeen', () => {
    const baseNow = Date.UTC(2026, 11, 6, 12, 0, 0);
    const staleSystem = baseResource({
      type: 'agent',
      lastSeen: baseNow - 5 * 1000,
      sourceStatus: {
        agent: { status: 'online', lastSeen: new Date(baseNow - 5 * 1000).toISOString() },
        truenas: {
          status: 'stale',
          lastSeen: new Date(baseNow - 25 * 60 * 1000).toISOString(),
        },
      },
      truenas: { hostname: 'nas-tick', version: 'TrueNAS-SCALE-25.04' },
    });

    const initialRow = buildTrueNASDetailSections(staleSystem, undefined, baseNow)[0]?.rows[0];
    expect(initialRow).toMatchObject({
      label: 'Readings',
      value: 'TrueNAS has not updated this recently (last report 25m ago)',
      tone: 'warning',
    });

    const tickedRow = buildTrueNASDetailSections(staleSystem, undefined, baseNow + 60 * 1000)[0]
      ?.rows[0];
    expect(tickedRow).toMatchObject({
      label: 'Readings',
      value: 'TrueNAS has not updated this recently (last report 26m ago)',
      tone: 'warning',
    });

    const zeroSystem = baseResource({
      type: 'agent',
      lastSeen: baseNow - 5 * 1000,
      sourceStatus: {
        truenas: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
      },
      truenas: { hostname: 'nas-zero', version: 'TrueNAS-SCALE-25.04' },
    });
    expect(buildTrueNASDetailSections(zeroSystem, undefined, baseNow)[0]?.rows[0]).toMatchObject({
      label: 'Readings',
      value: 'TrueNAS has not updated this recently',
      tone: 'warning',
    });
  });

  it('omits false Readings warning and preserves success tones on healthy TrueNAS systems with stale linked agents', () => {
    const hybridHealthy = baseResource({
      type: 'agent',
      sourceStatus: {
        truenas: { status: 'online', lastSeen: '2026-12-21T15:54:45Z' },
        agent: { status: 'stale', lastSeen: '2026-12-21T15:36:00Z' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
      truenas: {
        hostname: 'nas-hybrid-ok',
        version: 'TrueNAS-SCALE-25.04',
        services: [{ id: 'smb', service: 'smb', state: 'RUNNING', enabled: true }],
      },
    });
    const sections = buildTrueNASDetailSections(hybridHealthy);
    const allRows = sections.flatMap((section) => section.rows);
    expect(allRows.find((r) => r.label === 'Readings')).toBeUndefined();
    expect(allRows.find((r) => r.label === 'Running')).toMatchObject({ tone: 'success' });

    const authErrWithStaleAgent = baseResource({
      type: 'agent',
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
      truenas: { hostname: 'nas-auth-err', version: 'TrueNAS-SCALE-25.04' },
    });
    expect(buildTrueNASDetailSections(authErrWithStaleAgent)[0]?.rows[0]).toMatchObject({
      label: 'Readings',
      value: 'TrueNAS collection error: API key unauthorized',
      tone: 'warning',
    });
  });
});
