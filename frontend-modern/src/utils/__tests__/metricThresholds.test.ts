import { describe, expect, it } from 'vitest';
import {
  DISABLED_METRIC_THRESHOLDS,
  getMetricSeverity,
  getMetricColorClass,
  getMetricColorRgba,
  getMetricTextColorClass,
  getDefaultDisplayMetricThresholds,
  getPulseRelaxedGuestTrigger,
  hasPulseRelaxedGuestTag,
  resolveBackupDisplayThresholds,
  resolveAgentSensorTemperatureThresholds,
  resolveDiskTemperatureDisplayThresholds,
  resolveMetricDisplayThresholds,
  resolveTrueNASDiskTemperatureDisplayThresholds,
  METRIC_THRESHOLDS,
  type MetricType,
} from '@/utils/metricThresholds';
import { getWorstDiskSeverity } from '@/components/Workloads/stackedDiskBarModel';
import {
  hostDiskOverrideResourceId,
  resolveGuestFilesystemDiskThresholds,
  resolveHostFilesystemDiskThresholds,
  resolveProxmoxFilesystemDiskThresholds,
  resolveProxmoxUsageThresholds,
} from '@/utils/resourceThresholds';
import {
  FACTORY_AGENT_DEFAULTS,
  FACTORY_KUBERNETES_DEFAULTS,
  FACTORY_SNAPSHOT_DEFAULTS,
  FACTORY_TRUENAS_DEFAULTS,
  FACTORY_TRUENAS_DISK_DEFAULTS,
  FACTORY_VMWARE_DEFAULTS,
} from '@/utils/alertThresholdDefaults';
import type { Resource } from '@/types/resource';
import type { AlertConfig, HysteresisThreshold } from '@/types/alerts';

describe('metricThresholds', () => {
  describe('linked Proxmox usage thresholds', () => {
    const node = {
      id: 'registry',
      sources: ['agent', 'proxmox'],
      agent: { agentId: 'machine' },
      proxmox: { sourceId: 'cluster-pve' },
    } as Resource;
    const ids = ['machine', 'cluster-pve', 'registry', 'agent:machine'];
    const limit = (trigger: number) => ({ trigger, clear: trigger - 5 });
    const config: AlertConfig = {
      enabled: true,
      guestDefaults: {},
      storageDefault: limit(85),
      agentDefaults: { cpu: limit(90), memory: limit(85) },
      nodeDefaults: { cpu: limit(80), memory: limit(95) },
      overrides: {
        registry: { memory: { trigger: 75, clear: 69 } },
        machine: { memory: limit(55) },
        'agent:machine': { cpu: limit(92) },
      },
    };

    it('uses scoped CPU and inherits memory with its own clear point, not the shadowed bare row', () => {
      expect(resolveProxmoxUsageThresholds(config, node, 'cpu', ids)).toEqual({
        critical: 92,
        warning: 87,
      });
      expect(resolveProxmoxUsageThresholds(config, node, 'memory', ids)).toEqual({
        critical: 75,
        warning: 69,
      });
    });

    it('keeps group defaults, node-first and Machine-first saves distinct', () => {
      const registry = { memory: limit(75) };
      const own = { memory: limit(96) };
      for (const overrides of [
        { registry, 'agent:machine': own },
        { 'agent:machine': own, registry },
      ]) {
        const saved = { ...config, overrides };
        expect(resolveProxmoxUsageThresholds(saved, node, 'cpu', ids)?.critical).toBe(90);
        expect(resolveProxmoxUsageThresholds(saved, node, 'memory', ids)?.critical).toBe(96);
      }
      expect(
        resolveProxmoxUsageThresholds(
          { ...config, overrides: { registry, machine: own } },
          node,
          'memory',
          ids,
        )?.critical,
      ).toBe(96);
      expect(
        resolveProxmoxUsageThresholds({ ...config, overrides: {} }, node, 'memory', ids)?.critical,
      ).toBe(85);
    });

    it('returns unevaluated metrics to the node without borrowing Machine limits', () => {
      for (const n of [
        { ...node, agent: { ...node.agent, stale: true } },
        { ...node, sourceStatus: { agent: { status: 'offline' } } },
      ]) {
        expect(resolveProxmoxUsageThresholds(config, n, 'cpu', ids)?.critical).toBe(80);
      }
      expect(
        resolveProxmoxUsageThresholds({ ...config, disableAllAgents: true }, node, 'cpu', ids)
          ?.critical,
      ).toBe(80);
      const off = {
        ...config,
        overrides: { ...config.overrides, 'agent:machine': { cpu: limit(0), memory: limit(96) } },
      };
      expect(resolveProxmoxUsageThresholds(off, node, 'cpu', ids)?.critical).toBe(80);
      expect(resolveProxmoxUsageThresholds(off, node, 'memory', ids)?.critical).toBe(96);
      const api = {
        ...node,
        memory: { current: 83, observation: { state: 'current', source: 'proxmox' } },
      };
      expect(resolveProxmoxUsageThresholds(off, api, 'memory', ids)?.critical).toBe(75);
    });

    it('resolves linked disk thresholds without mixing a partial Machine override with the node', () => {
      const withDisk = {
        ...node,
        agent: {
          ...node.agent,
          disks: [{ mountpoint: '/', device: '/dev/sda2', total: 100, used: 88 }],
        },
      } as Resource;
      const diskConfig: AlertConfig = {
        ...config,
        agentDefaults: { ...config.agentDefaults, disk: limit(85) },
        nodeDefaults: { ...config.nodeDefaults, disk: limit(80) },
        overrides: {
          registry: { disk: limit(95) },
          machine: { disk: limit(60) },
          'agent:machine': { cpu: limit(92) },
        },
      };

      // Partial Machine override stops disk inheritance from the node; agent default wins.
      expect(resolveProxmoxUsageThresholds(diskConfig, withDisk, 'disk', ids)).toEqual({
        critical: 85,
        warning: 80,
      });

      // Explicit scoped Machine disk override beats both node override and agent default.
      const scopedDisk = {
        ...diskConfig,
        overrides: {
          ...diskConfig.overrides,
          'agent:machine': { disk: { trigger: 94, clear: 88 } },
        },
      };
      expect(resolveProxmoxUsageThresholds(scopedDisk, withDisk, 'disk', ids)).toEqual({
        critical: 94,
        warning: 88,
      });

      // Without any Machine override, the linked node's disk override applies; with no overrides
      // at all, the agent default applies rather than the node default.
      expect(
        resolveProxmoxUsageThresholds(
          { ...diskConfig, overrides: { registry: { disk: limit(95) } } },
          withDisk,
          'disk',
          ids,
        )?.critical,
      ).toBe(95);
      expect(
        resolveProxmoxUsageThresholds({ ...diskConfig, overrides: {} }, withDisk, 'disk', ids)
          ?.critical,
      ).toBe(85);

      // Missing disks, unmeasured root summary disk, stale/disabled agent, or Off agent disk
      // return disk evaluation to the node without borrowing legacy bare Machine overrides.
      const unmeasuredRoot = {
        ...node,
        agent: {
          ...node.agent,
          disks: [
            { mountpoint: '/', device: '/dev/sda2', total: 100, used: -1 },
            { mountpoint: '/data', device: '/dev/sdb1', total: 100, used: 50 },
          ],
        },
      } as Resource;
      for (const fallbackNode of [
        node,
        unmeasuredRoot,
        { ...withDisk, agent: { ...withDisk.agent, stale: true } },
      ]) {
        expect(resolveProxmoxUsageThresholds(diskConfig, fallbackNode, 'disk', ids)?.critical).toBe(
          95,
        );
      }
      const diskOff = {
        ...diskConfig,
        overrides: {
          registry: { disk: limit(95) },
          'agent:machine': { disk: limit(0) },
        },
      };
      expect(resolveProxmoxUsageThresholds(diskOff, withDisk, 'disk', ids)?.critical).toBe(95);
      expect(
        resolveProxmoxUsageThresholds(
          {
            ...diskConfig,
            agentDefaults: { ...diskConfig.agentDefaults, disk: limit(0) },
            overrides: { machine: { disk: limit(60) } },
          },
          { ...withDisk, agent: { ...withDisk.agent, stale: true } },
          'disk',
          ids,
        )?.critical,
      ).toBe(80);
    });
  });

  describe('per-filesystem disk thresholds', () => {
    const limit = (trigger: number, clear = trigger - 5): HysteresisThreshold => ({
      trigger,
      clear,
    });

    it('builds canonical host filesystem override IDs matching backend sanitization', () => {
      expect(hostDiskOverrideResourceId('host-1', { mountpoint: '/', device: '/dev/sda2' })).toBe(
        'agent:host-1/disk:unknown',
      );
      expect(
        hostDiskOverrideResourceId('agent:host-1', {
          mountpoint: '/mnt/NVMe_Data',
          device: '/dev/nvme0n1p1',
        }),
      ).toBe('agent:host-1/disk:mnt-nvme-data');
      expect(hostDiskOverrideResourceId('host-1', { mountpoint: '', device: '/dev/vdb1' })).toBe(
        'agent:host-1/disk:dev-vdb1',
      );
    });

    it('resolves host filesystem overrides, disablement, and NVMe diskFillByType', () => {
      const baseConfig = {
        enabled: true,
        hysteresisMargin: 5,
        agentDefaults: { disk: limit(90, 85) },
        diskFillByType: { nvme: limit(92, 87), sata: limit(90, 85), hdd: limit(85, 80) },
        overrides: {
          'agent:host-1/disk:boot': { disk: limit(70, 65) },
          'agent:host-1/disk:mnt-archive': { disabled: true },
          'agent:host-1/disk:mnt-zero': { disk: limit(0, 0) },
        },
      } as unknown as AlertConfig;

      // Per-mount override wins over host default and NVMe diskFillByType
      expect(
        resolveHostFilesystemDiskThresholds(baseConfig, ['host-1'], {
          mountpoint: '/boot',
          device: '/dev/nvme0n1p1',
        }),
      ).toEqual({ warning: 65, critical: 70 });

      // Explicitly disabled mount returns DISABLED_METRIC_THRESHOLDS (normal severity even at 99%)
      const disabled = resolveHostFilesystemDiskThresholds(baseConfig, ['host-1'], {
        mountpoint: '/mnt/archive',
        device: '/dev/sda1',
      });
      expect(disabled).toEqual(DISABLED_METRIC_THRESHOLDS);
      expect(getMetricSeverity(99, 'disk', disabled)).toBe('normal');

      expect(
        resolveHostFilesystemDiskThresholds(baseConfig, ['host-1'], {
          mountpoint: '/mnt/zero',
          device: '/dev/sdb1',
        }),
      ).toEqual(DISABLED_METRIC_THRESHOLDS);

      // NVMe device without host disk override inherits diskFillByType.nvme (92/87)
      expect(
        resolveHostFilesystemDiskThresholds(baseConfig, ['host-1'], {
          mountpoint: '/mnt/fast',
          device: '/dev/nvme0n1p2',
        }),
      ).toEqual({ warning: 87, critical: 92 });

      // Non-NVMe device falls back to host default (90/85)
      expect(
        resolveHostFilesystemDiskThresholds(baseConfig, ['host-1'], {
          mountpoint: '/srv/data',
          device: '/dev/sda2',
        }),
      ).toEqual({ warning: 85, critical: 90 });

      // Explicit host-level disk override beats diskFillByType.nvme
      const hostOverridden = {
        ...baseConfig,
        overrides: {
          ...baseConfig.overrides,
          'agent:host-1': { disk: limit(80, 75) },
        },
      } as unknown as AlertConfig;
      expect(
        resolveHostFilesystemDiskThresholds(hostOverridden, ['host-1'], {
          mountpoint: '/mnt/fast',
          device: '/dev/nvme0n1p2',
        }),
      ).toEqual({ warning: 75, critical: 80 });

      // Disabling the host or all Machines alerts suppresses per-mount overrides too (#7984 parity).
      for (const disabledConfig of [
        { ...baseConfig, disableAllAgents: true },
        { ...baseConfig, agentDefaults: { ...baseConfig.agentDefaults, disabled: true } },
        {
          ...baseConfig,
          overrides: { ...baseConfig.overrides, 'agent:host-1': { disabled: true } },
        },
      ] as AlertConfig[]) {
        expect(
          resolveHostFilesystemDiskThresholds(disabledConfig, ['host-1'], {
            mountpoint: '/boot',
            device: '/dev/nvme0n1p1',
          }),
        ).toEqual(DISABLED_METRIC_THRESHOLDS);
      }
    });

    it('resolves linked Proxmox node filesystems and hands disabled summary disk back to node policy', () => {
      const node = {
        id: 'pve1',
        sources: ['agent', 'proxmox'],
        proxmox: { sourceId: 'registry' },
        agent: {
          agentId: 'machine',
          disks: [
            { mountpoint: '/', device: '/dev/sda2', total: 100, used: 50 },
            { mountpoint: '/mnt/nvme', device: '/dev/nvme0n1p1', total: 100, used: 90 },
            { mountpoint: '/mnt/archive', device: '/dev/sdb1', total: 100, used: 96 },
          ],
        },
      } as unknown as Resource;
      const config = {
        enabled: true,
        hysteresisMargin: 5,
        nodeDefaults: { disk: limit(80, 75) },
        agentDefaults: { disk: limit(88, 83) },
        diskFillByType: { nvme: limit(92, 87) },
        overrides: {
          registry: { disk: limit(95, 90) },
          'agent:machine/disk:unknown': { disabled: true },
          'agent:machine/disk:mnt-archive': { disabled: true },
        },
      } as unknown as AlertConfig;

      // Disabling the summary disk (/) hands evaluation back to CheckNode (registry override 95/90)
      expect(
        resolveProxmoxFilesystemDiskThresholds(config, node, ['machine', 'registry'], {
          mountpoint: '/',
          device: '/dev/sda2',
        }),
      ).toEqual({ warning: 90, critical: 95 });

      // Disabling a non-summary mount (/mnt/archive) stays disabled (CheckNode never checks it)
      expect(
        resolveProxmoxFilesystemDiskThresholds(config, node, ['machine', 'registry'], {
          mountpoint: '/mnt/archive',
          device: '/dev/sdb1',
        }),
      ).toEqual(DISABLED_METRIC_THRESHOLDS);

      // Without a Machine override, linked node disk override (95/90) applies over diskFillByType
      expect(
        resolveProxmoxFilesystemDiskThresholds(config, node, ['machine', 'registry'], {
          mountpoint: '/mnt/nvme',
          device: '/dev/nvme0n1p1',
        }),
      ).toEqual({ warning: 90, critical: 95 });

      // Without any node or machine disk override, NVMe diskFillByType (92/87) applies
      const noHostOverride = {
        ...config,
        overrides: { 'agent:machine/disk:mnt-archive': { disabled: true } },
      } as unknown as AlertConfig;
      expect(
        resolveProxmoxFilesystemDiskThresholds(noHostOverride, node, ['machine', 'registry'], {
          mountpoint: '/mnt/nvme',
          device: '/dev/nvme0n1p1',
        }),
      ).toEqual({ warning: 87, critical: 92 });
    });

    it('resolves guest filesystem overrides ahead of guest defaults and pulse-relaxed', () => {
      const guest = { id: 'pve1:node1:108', instance: 'pve1', node: 'node1', vmid: 108 };
      const config = {
        enabled: true,
        hysteresisMargin: 5,
        guestDefaults: { disk: limit(90, 85) },
        overrides: {
          'guest-disk:guest:pve1:108/disk:boot-dev-vda1': { disk: limit(70, 65) },
          'guest-disk:guest:pve1:108/disk:mnt-media-dev-vdb1': { disabled: true },
        },
      } as unknown as AlertConfig;

      // Per-filesystem override beats pulse-relaxed
      expect(
        resolveGuestFilesystemDiskThresholds(
          config,
          guest,
          { mountpoint: '/boot', device: '/dev/vda1' },
          ['pulse-relaxed'],
        ),
      ).toEqual({ warning: 65, critical: 70 });

      // Disabled guest filesystem returns DISABLED_METRIC_THRESHOLDS
      expect(
        resolveGuestFilesystemDiskThresholds(
          config,
          guest,
          { mountpoint: '/mnt/media', device: '/dev/vdb1' },
          ['pulse-relaxed'],
        ),
      ).toEqual(DISABLED_METRIC_THRESHOLDS);

      // Unoverridden filesystem falls back to guest policy including pulse-relaxed (95/85)
      expect(
        resolveGuestFilesystemDiskThresholds(
          config,
          guest,
          { mountpoint: '/', device: '/dev/vda2' },
          ['pulse-relaxed'],
        ),
      ).toEqual({ warning: 85, critical: 95 });

      // Global, family-default, or guest-level disablement disables all guest filesystems,
      // beating per-filesystem overrides just as CheckGuest exits early.
      const bootDisk = { mountpoint: '/boot', device: '/dev/vda1' };
      const allDisabled = resolveGuestFilesystemDiskThresholds(
        { ...config, disableAllGuests: true },
        guest,
        bootDisk,
      );
      expect(allDisabled).toEqual(DISABLED_METRIC_THRESHOLDS);
      expect(getMetricSeverity(99, 'disk', allDisabled)).toBe('normal');

      expect(
        resolveGuestFilesystemDiskThresholds(
          { ...config, guestDefaults: { ...config.guestDefaults, disabled: true } },
          guest,
          bootDisk,
        ),
      ).toEqual(DISABLED_METRIC_THRESHOLDS);

      expect(
        resolveGuestFilesystemDiskThresholds(
          {
            ...config,
            overrides: {
              ...config.overrides,
              'guest:pve1:108': { disabled: true },
            },
          },
          guest,
          bootDisk,
        ),
      ).toEqual(DISABLED_METRIC_THRESHOLDS);
    });

    it('picks worst severity across measured disks under per-disk thresholds', () => {
      const disks = [
        { mountpoint: '/boot', total: 100, used: 74 },
        { mountpoint: '/mnt/archive', total: 100, used: 96 },
      ];
      expect(
        getWorstDiskSeverity(disks, (disk) =>
          disk.mountpoint === '/boot' ? { warning: 65, critical: 70 } : DISABLED_METRIC_THRESHOLDS,
        ),
      ).toBe('critical');
      expect(
        getWorstDiskSeverity(disks, (disk) =>
          disk.mountpoint === '/boot' ? { warning: 80, critical: 90 } : DISABLED_METRIC_THRESHOLDS,
        ),
      ).toBe('normal');
    });
  });

  describe('getMetricSeverity', () => {
    describe('cpu', () => {
      const metric: MetricType = 'cpu';

      it('returns normal for value below warning threshold', () => {
        expect(getMetricSeverity(50, metric)).toBe('normal');
        expect(getMetricSeverity(0, metric)).toBe('normal');
        expect(getMetricSeverity(79, metric)).toBe('normal');
      });

      it('returns warning for value at or above warning threshold', () => {
        expect(getMetricSeverity(80, metric)).toBe('warning');
        expect(getMetricSeverity(85, metric)).toBe('warning');
        expect(getMetricSeverity(89, metric)).toBe('warning');
      });

      it('returns critical for value at or above critical threshold', () => {
        expect(getMetricSeverity(90, metric)).toBe('critical');
        expect(getMetricSeverity(95, metric)).toBe('critical');
        expect(getMetricSeverity(100, metric)).toBe('critical');
      });
    });

    describe('memory', () => {
      const metric: MetricType = 'memory';

      it('returns normal for value below warning threshold', () => {
        expect(getMetricSeverity(50, metric)).toBe('normal');
        expect(getMetricSeverity(74, metric)).toBe('normal');
      });

      it('returns warning for value at or above warning threshold', () => {
        expect(getMetricSeverity(75, metric)).toBe('warning');
        expect(getMetricSeverity(80, metric)).toBe('warning');
      });

      it('returns critical for value at or above critical threshold', () => {
        expect(getMetricSeverity(85, metric)).toBe('critical');
        expect(getMetricSeverity(100, metric)).toBe('critical');
      });
    });

    describe('disk', () => {
      const metric: MetricType = 'disk';

      it('returns normal for value below warning threshold', () => {
        expect(getMetricSeverity(50, metric)).toBe('normal');
        expect(getMetricSeverity(79, metric)).toBe('normal');
      });

      it('returns warning for value at or above warning threshold', () => {
        expect(getMetricSeverity(80, metric)).toBe('warning');
        expect(getMetricSeverity(89, metric)).toBe('warning');
      });

      it('returns critical for value at or above critical threshold', () => {
        expect(getMetricSeverity(90, metric)).toBe('critical');
        expect(getMetricSeverity(100, metric)).toBe('critical');
      });
    });

    describe('temperature', () => {
      it('uses configured display thresholds instead of static frontend cutoffs', () => {
        const thresholds = { warning: 80, critical: 85 };

        expect(getMetricSeverity(76, 'temperature', thresholds)).toBe('normal');
        expect(getMetricSeverity(80, 'temperature', thresholds)).toBe('warning');
        expect(getMetricSeverity(85, 'temperature', thresholds)).toBe('critical');
      });
    });
  });

  describe('getMetricColorClass', () => {
    it('returns correct class for normal severity', () => {
      const result = getMetricColorClass(50, 'cpu');
      expect(result).toContain('bg-metric-normal-bg');
    });

    it('returns correct class for warning severity', () => {
      const result = getMetricColorClass(85, 'cpu');
      expect(result).toContain('bg-metric-warning-bg');
    });

    it('returns correct class for critical severity', () => {
      const result = getMetricColorClass(95, 'cpu');
      expect(result).toContain('bg-metric-critical-bg');
    });
  });

  describe('getMetricColorRgba', () => {
    it('returns green for normal severity', () => {
      const result = getMetricColorRgba(50, 'cpu');
      expect(result).toBe('rgba(34, 197, 94, 0.6)');
    });

    it('returns yellow for warning severity', () => {
      const result = getMetricColorRgba(85, 'cpu');
      expect(result).toBe('rgba(234, 179, 8, 0.6)');
    });

    it('returns red for critical severity', () => {
      const result = getMetricColorRgba(95, 'cpu');
      expect(result).toBe('rgba(239, 68, 68, 0.6)');
    });
  });

  describe('getMetricTextColorClass', () => {
    it('returns muted for normal severity', () => {
      const result = getMetricTextColorClass(50, 'cpu');
      expect(result).toContain('text-muted');
    });

    it('returns yellow for warning severity', () => {
      const result = getMetricTextColorClass(85, 'cpu');
      expect(result).toContain('text-yellow-600');
    });

    it('returns red for critical severity', () => {
      const result = getMetricTextColorClass(95, 'cpu');
      expect(result).toContain('text-red-600');
    });
  });

  describe('METRIC_THRESHOLDS', () => {
    it('has correct values for cpu', () => {
      expect(METRIC_THRESHOLDS.cpu).toEqual({ warning: 80, critical: 90 });
    });

    it('has correct values for memory', () => {
      expect(METRIC_THRESHOLDS.memory).toEqual({ warning: 75, critical: 85 });
    });

    it('has correct values for disk', () => {
      expect(METRIC_THRESHOLDS.disk).toEqual({ warning: 80, critical: 90 });
    });
  });

  describe('alert-backed display thresholds', () => {
    it('derives guest display thresholds from alert trigger and clear defaults', () => {
      expect(getDefaultDisplayMetricThresholds('temperature', 'node')).toEqual({
        warning: 75,
        critical: 80,
      });
      expect(getDefaultDisplayMetricThresholds('diskTemperature')).toEqual({
        warning: 50,
        critical: 55,
      });
    });

    it('resolves configured defaults and resource override candidates', () => {
      const config = {
        enabled: true,
        guestDefaults: {
          cpu: { trigger: 82, clear: 77 },
        },
        nodeDefaults: {},
        storageDefault: { trigger: 85, clear: 80 },
        overrides: {
          'guest:cluster-a:100': {
            cpu: { trigger: 95, clear: 90 },
          },
        },
      } as AlertConfig;

      expect(resolveMetricDisplayThresholds(config, 'guest', 'cpu', 'missing')).toEqual({
        warning: 77,
        critical: 82,
      });
      expect(
        resolveMetricDisplayThresholds(config, 'guest', 'cpu', [
          'cluster-a:node-a:100',
          'guest:cluster-a:100',
        ]),
      ).toEqual({
        warning: 90,
        critical: 95,
      });
    });

    it('resolves kubernetes, truenas, and vmware scope defaults with factory fallbacks', () => {
      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        storageDefault: { trigger: 85, clear: 80 },
        kubernetesDefaults: {
          memory: { trigger: 92, clear: 87 },
        },
        overrides: {
          'k8s:prod:node:worker-01': {
            cpu: { trigger: 97, clear: 94 },
          },
        },
      } as AlertConfig;

      expect(resolveMetricDisplayThresholds(config, 'kubernetes', 'memory')).toEqual({
        warning: 87,
        critical: 92,
      });
      expect(
        resolveMetricDisplayThresholds(config, 'kubernetes', 'cpu', ['k8s:prod:node:worker-01']),
      ).toEqual({
        warning: 94,
        critical: 97,
      });
      // No configured defaults: factory platform defaults apply, not the
      // hardcoded METRIC_THRESHOLDS display constants.
      expect(resolveMetricDisplayThresholds(config, 'truenas', 'disk')).toEqual({
        warning: 80,
        critical: 85,
      });
      expect(resolveMetricDisplayThresholds(config, 'vmware', 'memory')).toEqual({
        warning: 80,
        critical: 85,
      });
    });

    it('does not treat external notification activation as detector state', () => {
      const config = {
        enabled: true,
        activationState: 'pending_review',
        guestDefaults: {
          cpu: { trigger: 88, clear: 82 },
        },
        nodeDefaults: {},
        storageDefault: { trigger: 85, clear: 80 },
        overrides: {},
      } as AlertConfig;

      expect(resolveMetricDisplayThresholds(config, 'guest', 'cpu')).toEqual({
        warning: 82,
        critical: 88,
      });

      config.activationState = 'snoozed';
      expect(resolveMetricDisplayThresholds(config, 'guest', 'cpu')).toEqual({
        warning: 82,
        critical: 88,
      });
    });

    it('uses default display coloring when alert thresholds are disabled', () => {
      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        storageDefault: { trigger: 85, clear: 80 },
        overrides: {
          'guest:cluster-a:100': {
            disk: { trigger: -1, clear: 0 },
          },
        },
      } as AlertConfig;

      expect(
        resolveMetricDisplayThresholds(config, 'guest', 'disk', 'guest:cluster-a:100'),
      ).toBeNull();
      expect(getMetricColorClass(99, 'disk', null)).toContain('bg-metric-critical-bg');
    });

    describe('pulse-relaxed guests', () => {
      const relaxedConfig = (overrides: AlertConfig['overrides'] = {}) =>
        ({
          enabled: true,
          guestDefaults: {
            cpu: { trigger: 80, clear: 75 },
            memory: { trigger: 85, clear: 80 },
            disk: { trigger: 90, clear: 85 },
          },
          nodeDefaults: {},
          storageDefault: { trigger: 85, clear: 80 },
          overrides,
        }) as AlertConfig;

      it('turns critical where the relaxed alert fires, keeping the configured clear', () => {
        const config = relaxedConfig();
        const tags = ['batch', 'pulse-relaxed'];

        // applyRelaxedGuestThresholds lifts the trigger and keeps a clear
        // below it, so the warning band starts at the configured clear.
        expect(resolveMetricDisplayThresholds(config, 'guest', 'cpu', [], tags)).toEqual({
          warning: 75,
          critical: 95,
        });
        expect(resolveMetricDisplayThresholds(config, 'guest', 'memory', [], tags)).toEqual({
          warning: 80,
          critical: 92,
        });
        expect(resolveMetricDisplayThresholds(config, 'guest', 'disk', [], tags)).toEqual({
          warning: 85,
          critical: 95,
        });

        // 88% memory raises no alert below the 92% relaxed trigger, so the
        // bar must not read critical; untagged, the same reading does.
        const relaxedMemory = resolveMetricDisplayThresholds(config, 'guest', 'memory', [], tags);
        expect(getMetricSeverity(88, 'memory', relaxedMemory)).toBe('warning');
        expect(getMetricSeverity(92, 'memory', relaxedMemory)).toBe('critical');
        const plainMemory = resolveMetricDisplayThresholds(config, 'guest', 'memory', []);
        expect(getMetricSeverity(88, 'memory', plainMemory)).toBe('critical');
      });

      it('matches the tag the way the backend parses it', () => {
        const config = relaxedConfig();
        expect(hasPulseRelaxedGuestTag([' Pulse-Relaxed '])).toBe(true);
        expect(hasPulseRelaxedGuestTag(['pulse-relaxed-later', 'relaxed'])).toBe(false);
        expect(hasPulseRelaxedGuestTag(null)).toBe(false);
        expect(
          resolveMetricDisplayThresholds(config, 'guest', 'cpu', [], [' PULSE-RELAXED ']),
        ).toEqual({ warning: 75, critical: 95 });
        expect(resolveMetricDisplayThresholds(config, 'guest', 'cpu', [], ['relaxed'])).toEqual({
          warning: 75,
          critical: 80,
        });
      });

      it('keeps higher overrides and Off thresholds, and floors unset ones', () => {
        const config = relaxedConfig({
          'guest:cluster-a:100': {
            cpu: { trigger: 97, clear: 90 },
            memory: { trigger: -1, clear: 0 },
          },
        });
        const ids = ['guest:cluster-a:100'];
        const tags = ['pulse-relaxed'];

        expect(resolveMetricDisplayThresholds(config, 'guest', 'cpu', ids, tags)).toEqual({
          warning: 90,
          critical: 97,
        });
        // Relaxing never turns on an alert the config switched off.
        expect(resolveMetricDisplayThresholds(config, 'guest', 'memory', ids, tags)).toBeNull();

        const unset = { ...relaxedConfig(), guestDefaults: {} } as AlertConfig;
        expect(resolveMetricDisplayThresholds(unset, 'guest', 'memory', [], tags)).toEqual({
          warning: 87,
          critical: 92,
        });
        expect(resolveMetricDisplayThresholds(null, 'guest', 'disk', [], tags)).toEqual({
          warning: 90,
          critical: 95,
        });
      });

      it('fills a missing clear before lifting, and moves a clear the trigger passes', () => {
        const config = relaxedConfig({
          'guest:cluster-a:101': {
            cpu: { trigger: 85 } as HysteresisThreshold,
            // Legacy overrides stored a bare trigger number.
            memory: 90 as unknown as HysteresisThreshold,
            disk: { trigger: 93, clear: 96 },
          },
        });
        const ids = ['guest:cluster-a:101'];
        const tags = ['pulse-relaxed'];

        expect(resolveMetricDisplayThresholds(config, 'guest', 'cpu', ids, tags)).toEqual({
          warning: 80,
          critical: 95,
        });
        expect(resolveMetricDisplayThresholds(config, 'guest', 'memory', ids, tags)).toEqual({
          warning: 85,
          critical: 92,
        });
        expect(resolveMetricDisplayThresholds(config, 'guest', 'disk', ids, tags)).toEqual({
          warning: 90,
          critical: 95,
        });
      });

      it('fills a missing clear five below the trigger whatever the hysteresis margin', () => {
        // ensureHysteresisThreshold uses a fixed 5, not hysteresisMargin.
        const config = {
          ...relaxedConfig({
            'guest:cluster-a:102': {
              cpu: { trigger: 85 } as HysteresisThreshold,
              memory: 90 as unknown as HysteresisThreshold,
            },
          }),
          hysteresisMargin: 10,
        } as AlertConfig;
        const ids = ['guest:cluster-a:102'];
        const tags = ['pulse-relaxed'];

        expect(resolveMetricDisplayThresholds(config, 'guest', 'cpu', ids, tags)).toEqual({
          warning: 80,
          critical: 95,
        });
        expect(resolveMetricDisplayThresholds(config, 'guest', 'memory', ids, tags)).toEqual({
          warning: 85,
          critical: 92,
        });
      });

      it('relaxes only guest CPU, memory and disk', () => {
        const config = {
          ...relaxedConfig(),
          dockerDefaults: { cpu: { trigger: 80, clear: 75 } },
        } as AlertConfig;
        const tags = ['pulse-relaxed'];

        expect(resolveMetricDisplayThresholds(config, 'docker', 'cpu', [], tags)).toEqual({
          warning: 75,
          critical: 80,
        });
        expect(resolveMetricDisplayThresholds(config, 'node', 'cpu', [], tags)).toEqual({
          warning: 75,
          critical: 80,
        });
      });

      it('derives the relaxed trigger from the configured one', () => {
        expect(getPulseRelaxedGuestTrigger('cpu', 80)).toBe(95);
        expect(getPulseRelaxedGuestTrigger('memory', 85)).toBe(92);
        expect(getPulseRelaxedGuestTrigger('disk', 97)).toBe(97);
        expect(getPulseRelaxedGuestTrigger('disk', undefined)).toBe(95);
        expect(getPulseRelaxedGuestTrigger('cpu', 0)).toBeNull();
        expect(getPulseRelaxedGuestTrigger('cpu', -1)).toBeNull();
      });
    });

    it('honors disabled docker defaults and storage usage aliases', () => {
      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        dockerDefaults: {
          cpu: { trigger: 0, clear: 0 },
          memory: { trigger: 0, clear: 0 },
          disk: { trigger: 0, clear: 0 },
        },
        storageDefault: { trigger: 92, clear: 86 },
        overrides: {},
      } as AlertConfig;

      expect(resolveMetricDisplayThresholds(config, 'docker', 'cpu')).toBeNull();
      expect(resolveMetricDisplayThresholds(config, 'storage', 'usage')).toEqual({
        warning: 86,
        critical: 92,
      });
    });

    it('resolves disk temperature display thresholds per disk type', () => {
      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        agentDefaults: {
          diskTemperature: { trigger: 55, clear: 50 },
        },
        diskTempByType: {
          nvme: { trigger: 72, clear: 66 },
          sas: { trigger: 65, clear: 60 },
          sata: { trigger: 55, clear: 50 },
        },
        storageDefault: { trigger: 85, clear: 80 },
        overrides: {
          'host-1': {
            diskTemperature: { trigger: 80, clear: 75 },
          },
        },
      } as AlertConfig;

      // Per-type map wins over the global agent default.
      expect(resolveDiskTemperatureDisplayThresholds(config, 'nvme')).toEqual({
        warning: 66,
        critical: 72,
      });
      expect(resolveDiskTemperatureDisplayThresholds(config, 'NVMe')).toEqual({
        warning: 66,
        critical: 72,
      });
      // Unknown types fall back to the global agent default.
      expect(resolveDiskTemperatureDisplayThresholds(config, 'scsi')).toEqual({
        warning: 50,
        critical: 55,
      });
      expect(resolveDiskTemperatureDisplayThresholds(config, undefined)).toEqual({
        warning: 50,
        critical: 55,
      });
      // An explicit host override beats the per-type map, mirroring the backend.
      expect(resolveDiskTemperatureDisplayThresholds(config, 'nvme', 'host-1')).toEqual({
        warning: 75,
        critical: 80,
      });
    });

    it('switches every disk type off with the agent disk temperature default', () => {
      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        agentDefaults: { diskTemperature: { trigger: 0, clear: 0 } },
        diskTempByType: {
          nvme: { trigger: 70, clear: 65 },
          sata: { trigger: 55, clear: 50 },
        },
        storageDefault: { trigger: 85, clear: 80 },
        overrides: { 'host-1': { diskTemperature: { trigger: 80, clear: 75 } } },
      } as AlertConfig;
      expect(resolveDiskTemperatureDisplayThresholds(config, 'nvme')).toBeNull();
      expect(resolveDiskTemperatureDisplayThresholds(config, 'sata')).toBeNull();
      expect(resolveDiskTemperatureDisplayThresholds(config, '')).toBeNull();
      // An explicit host override still applies, as CheckHost applies it.
      expect(resolveDiskTemperatureDisplayThresholds(config, 'nvme', 'host-1')).toEqual({
        warning: 75,
        critical: 80,
      });
    });

    it('judges a disk by the alert overrides of the machine that reports it', () => {
      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        agentDefaults: { diskTemperature: { trigger: 55, clear: 50 } },
        diskTempByType: { nvme: { trigger: 70, clear: 65 } },
        storageDefault: { trigger: 85, clear: 80 },
        overrides: {
          'host-raised': { diskTemperature: { trigger: 80, clear: 75 } },
          'host-memory-only': { memory: { trigger: 95, clear: 90 } },
          'host-off': { disabled: true },
        },
      } as AlertConfig;
      // The machine's first matching key decides, as CheckHost's chain does.
      expect(
        resolveDiskTemperatureDisplayThresholds(config, 'nvme', [
          'agent:host-raised',
          'host-raised',
        ]),
      ).toEqual({ warning: 75, critical: 80 });
      expect(resolveDiskTemperatureDisplayThresholds(config, 'nvme', ['host-memory-only'])).toEqual(
        {
          warning: 65,
          critical: 70,
        },
      );
      expect(resolveDiskTemperatureDisplayThresholds(config, 'nvme', ['host-plain'])).toEqual({
        warning: 65,
        critical: 70,
      });
      // A host whose alerts are switched off raises no disk temperature alert,
      // so none of its disks is judged hot.
      expect(resolveDiskTemperatureDisplayThresholds(config, 'nvme', ['host-off'])).toBeNull();
      // An agent default or global Machines switch that turns off all host alerts does the same.
      for (const agentsOff of [
        { ...config, agentDefaults: { ...config.agentDefaults, disabled: true } },
        { ...config, disableAllAgents: true },
      ] as AlertConfig[]) {
        expect(
          resolveDiskTemperatureDisplayThresholds(agentsOff, 'nvme', ['host-raised']),
        ).toBeNull();
      }
    });

    it('resolves scoped agent:<id> overrides ahead of legacy bare keys for Machine display thresholds (#7546)', () => {
      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        agentDefaults: {
          cpu: { trigger: 80, clear: 75 },
          diskTemperature: { trigger: 55, clear: 50 },
        },
        diskTempByType: { nvme: { trigger: 70, clear: 65 } },
        storageDefault: { trigger: 85, clear: 80 },
        overrides: {
          'unified-box-1': {
            cpu: { trigger: 90, clear: 85 },
            diskTemperature: { trigger: 65, clear: 60 },
          },
          'agent:unified-box-1': {
            cpu: { trigger: 65, clear: 60 },
            diskTemperature: { trigger: 78, clear: 73 },
          },
          'agent:scoped-only': {
            cpu: { trigger: 72, clear: 67 },
            disabled: true,
          },
        },
      } as AlertConfig;

      // Bare host IDs from Machines/Docker tables still resolve scoped agent:<id> overrides first.
      expect(resolveMetricDisplayThresholds(config, 'agent', 'cpu', ['unified-box-1'])).toEqual({
        warning: 60,
        critical: 65,
      });
      expect(resolveMetricDisplayThresholds(config, 'agent', 'cpu', ['scoped-only'])).toEqual({
        warning: 67,
        critical: 72,
      });
      expect(resolveDiskTemperatureDisplayThresholds(config, 'nvme', ['unified-box-1'])).toEqual({
        warning: 73,
        critical: 78,
      });
      expect(resolveDiskTemperatureDisplayThresholds(config, 'nvme', ['scoped-only'])).toBeNull();
    });

    it('judges a TrueNAS disk by the tiers its temperature alert resolves', () => {
      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        agentDefaults: { diskTemperature: { trigger: 55, clear: 50 } },
        diskTempByType: {
          nvme: { trigger: 70, clear: 65 },
          sata: { trigger: 55, clear: 50 },
        },
        storageDefault: { trigger: 85, clear: 80 },
        overrides: {
          'disk-raised': { temperature: { trigger: 75, clear: 70 } },
          'disk-off-value': { temperature: { trigger: 0, clear: 0 } },
          'disk-minus-one': { temperature: { trigger: -1, clear: 0 } },
          'disk-muted': { disabled: true },
          'disk-note-only': { note: 'spare shelf' },
          'disk-agent-key': { diskTemperature: { trigger: 80, clear: 75 } },
        },
      } as AlertConfig;
      const resolve = (cfg: AlertConfig, diskType: string, id: string) =>
        resolveTrueNASDiskTemperatureDisplayThresholds(cfg, diskType, id);

      // Without a TrueNAS-wide value each disk follows its type's policy.
      expect(resolve(config, 'nvme', 'disk-plain')).toEqual({ warning: 65, critical: 70 });
      expect(resolve(config, 'SATA', 'disk-plain')).toEqual({ warning: 50, critical: 55 });
      // An empty or unknown type, or one with no entry, takes the Disk Temp
      // default, as the backend's per-type lookup does.
      expect(resolve(config, '', 'disk-plain')).toEqual({ warning: 50, critical: 55 });
      expect(resolve(config, 'scsi', 'disk-plain')).toEqual({ warning: 50, critical: 55 });
      expect(resolve(config, 'sas', 'disk-plain')).toEqual({ warning: 50, critical: 55 });

      // The disk's own temperature override beats the type, raising or
      // switching it off; an override that mutes the disk's alerts is off too.
      expect(resolve(config, 'nvme', 'disk-raised')).toEqual({ warning: 70, critical: 75 });
      expect(resolve(config, 'nvme', 'disk-off-value')).toBeNull();
      expect(resolve(config, 'nvme', 'disk-minus-one')).toBeNull();
      expect(resolve(config, 'nvme', 'disk-muted')).toBeNull();
      // An override without a temperature, or with only the agent disk
      // temperature metric, leaves the default tiers.
      expect(resolve(config, 'nvme', 'disk-note-only')).toEqual({ warning: 65, critical: 70 });
      expect(resolve(config, 'nvme', 'disk-agent-key')).toEqual({ warning: 65, critical: 70 });
      expect(resolveTrueNASDiskTemperatureDisplayThresholds(config, 'nvme', null)).toEqual({
        warning: 65,
        critical: 70,
      });

      // A TrueNAS-wide value replaces the type's policy for every disk, and a
      // disk override still beats it. Zero switches it off.
      const trueNASWide = {
        ...config,
        truenasDiskDefaults: { temperature: { trigger: 62, clear: 57 } },
      } as AlertConfig;
      expect(resolve(trueNASWide, 'nvme', 'disk-plain')).toEqual({ warning: 57, critical: 62 });
      expect(resolve(trueNASWide, 'sata', 'disk-plain')).toEqual({ warning: 57, critical: 62 });
      expect(resolve(trueNASWide, 'nvme', 'disk-raised')).toEqual({ warning: 70, critical: 75 });
      const trueNASOff = {
        ...config,
        truenasDiskDefaults: { temperature: { trigger: 0, clear: 0 } },
      } as AlertConfig;
      expect(resolve(trueNASOff, 'nvme', 'disk-plain')).toBeNull();
      expect(resolve(trueNASOff, 'nvme', 'disk-raised')).toEqual({ warning: 70, critical: 75 });
      // An empty TrueNAS Disks entry is unset: the type's policy applies.
      const trueNASUnset = { ...config, truenasDiskDefaults: {} } as AlertConfig;
      expect(resolve(trueNASUnset, 'nvme', 'disk-plain')).toEqual({ warning: 65, critical: 70 });
      // TrueNAS Disks defaults or global TrueNAS disablement skip every disk, overrides included.
      for (const trueNASMuted of [
        {
          ...config,
          truenasDiskDefaults: { disabled: true, temperature: { trigger: 62, clear: 57 } },
        },
        { ...config, disableAllTrueNAS: true },
      ] as AlertConfig[]) {
        expect(resolve(trueNASMuted, 'nvme', 'disk-plain')).toBeNull();
        expect(resolve(trueNASMuted, 'nvme', 'disk-raised')).toBeNull();
      }
    });

    it('suppresses native host sensor temperature thresholds when host or Machines alerts are off', () => {
      const sensorId = 'coretemp-isa-0000/Package id 0';
      const sensorHex = Array.from(new TextEncoder().encode(sensorId))
        .map((byte) => byte.toString(16).padStart(2, '0'))
        .join('');
      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        agentDefaults: {},
        storageDefault: { trigger: 85, clear: 80 },
        overrides: {
          [`agent:host-1/sensor:${sensorHex}`]: { temperature: { trigger: 80, clear: 75 } },
        },
      } as AlertConfig;

      expect(resolveAgentSensorTemperatureThresholds(config, 'host-1', sensorId)).toEqual({
        warning: 75,
        critical: 80,
      });
      expect(
        resolveAgentSensorTemperatureThresholds(
          { ...config, disableAllAgents: true },
          'host-1',
          sensorId,
        ),
      ).toBeNull();
      expect(
        resolveAgentSensorTemperatureThresholds(
          { ...config, agentDefaults: { disabled: true } },
          'host-1',
          sensorId,
        ),
      ).toBeNull();
      expect(
        resolveAgentSensorTemperatureThresholds(
          { ...config, overrides: { ...config.overrides, 'agent:host-1': { disabled: true } } },
          'host-1',
          sensorId,
        ),
      ).toBeNull();
      expect(
        resolveAgentSensorTemperatureThresholds(
          { ...config, overrides: { ...config.overrides, 'host-1': { disabled: true } } },
          'agent:host-1',
          sensorId,
        ),
      ).toBeNull();
    });

    it('reaches a TrueNAS disk only through the agent Disk Temp value', () => {
      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {},
        agentDefaults: { diskTemperature: { trigger: 55, clear: 50 } },
        diskTempByType: { nvme: { trigger: 70, clear: 65 } },
        storageDefault: { trigger: 85, clear: 80 },
        overrides: {},
      } as AlertConfig;
      // No host agent reports a TrueNAS disk, so the agent default's alert
      // switch leaves it judged.
      const agentsMuted = {
        ...config,
        agentDefaults: { ...config.agentDefaults, disabled: true },
      } as AlertConfig;
      expect(resolveTrueNASDiskTemperatureDisplayThresholds(agentsMuted, 'nvme', 'd')).toEqual({
        warning: 65,
        critical: 70,
      });
      // A switched-off Disk Temp default switches the per-type tier off, but a
      // TrueNAS-wide value still applies.
      const diskTempOff = {
        ...config,
        agentDefaults: { diskTemperature: { trigger: 0, clear: 0 } },
      } as AlertConfig;
      expect(resolveTrueNASDiskTemperatureDisplayThresholds(diskTempOff, 'nvme', 'd')).toBeNull();
      expect(
        resolveTrueNASDiskTemperatureDisplayThresholds(
          { ...diskTempOff, truenasDiskDefaults: { temperature: { trigger: 60, clear: 55 } } },
          'nvme',
          'd',
        ),
      ).toEqual({ warning: 55, critical: 60 });
      // Without config, the factory per-type triggers apply.
      expect(resolveTrueNASDiskTemperatureDisplayThresholds(null, 'nvme', 'd')).toEqual({
        warning: 65,
        critical: 70,
      });
    });

    it('falls back to seeded per-type disk temperature defaults without config', () => {
      expect(resolveDiskTemperatureDisplayThresholds(null, 'nvme')).toEqual({
        warning: 65,
        critical: 70,
      });
      expect(resolveDiskTemperatureDisplayThresholds(null, 'sas')).toEqual({
        warning: 60,
        critical: 65,
      });
      expect(resolveDiskTemperatureDisplayThresholds(null, 'sata')).toEqual({
        warning: 50,
        critical: 55,
      });
      expect(resolveDiskTemperatureDisplayThresholds(null, '')).toEqual({
        warning: 50,
        critical: 55,
      });
    });

    it('resolves node temperature display thresholds from configured alert defaults', () => {
      const config = {
        enabled: true,
        guestDefaults: {},
        nodeDefaults: {
          temperature: { trigger: 85, clear: 80 },
        },
        storageDefault: { trigger: 85, clear: 80 },
        overrides: {},
      } as AlertConfig;

      expect(resolveMetricDisplayThresholds(config, 'node', 'temperature')).toEqual({
        warning: 80,
        critical: 85,
      });
    });

    it('keeps snapshot factory defaults carrying size thresholds disabled at zero', () => {
      // The size pair must exist on the factory config so the thresholds
      // editor and the save payload round-trip them; 0 means size-based
      // snapshot alerts are off until an operator enables them.
      expect(FACTORY_SNAPSHOT_DEFAULTS).toEqual({
        enabled: false,
        warningDays: 30,
        criticalDays: 45,
        warningSizeGiB: 0,
        criticalSizeGiB: 0,
      });
    });

    it('keeps Kubernetes, TrueNAS, and vSphere factory defaults explicit for alert configuration', () => {
      expect(FACTORY_KUBERNETES_DEFAULTS).toEqual({
        cpu: 80,
        memory: 85,
        disk: 90,
        diskRead: -1,
        diskWrite: -1,
        networkIn: -1,
        networkOut: -1,
      });
      expect(FACTORY_TRUENAS_DEFAULTS).toMatchObject({
        cpu: 80,
        memory: 85,
        disk: 85,
        usage: 85,
        temperature: 80,
      });
      expect(FACTORY_TRUENAS_DISK_DEFAULTS).toEqual({ temperature: undefined });
      expect(FACTORY_VMWARE_DEFAULTS).toEqual({
        cpu: 80,
        memory: 85,
        disk: 90,
        usage: 85,
        diskRead: -1,
        diskWrite: -1,
        networkIn: -1,
        networkOut: -1,
      });
    });

    it('keeps SMART display defaults aligned with host alert evaluation', () => {
      expect(FACTORY_AGENT_DEFAULTS).toMatchObject({
        smartHealthFailure: 1,
        smartReallocated: 1,
        smartPending: 1,
        smartUncorrectable: 1,
        smartMediaErrors: 1,
        smartCrcErrorDelta: 1,
        smartLifeWarning: 10,
        smartLifeCritical: 5,
        smartSpareWarning: 20,
        smartSpareCritical: 10,
      });
    });
  });

  describe('resolveBackupDisplayThresholds', () => {
    const config = {
      backupDefaults: {
        enabled: true,
        warningDays: 7,
        criticalDays: 14,
        freshHours: 24,
        staleHours: 72,
      },
      overrides: {
        'pve1:node1:101': {
          backup: {
            enabled: true,
            warningDays: 0,
            criticalDays: 0,
            freshHours: 192,
            staleHours: 216,
          },
        },
        'pve1:node1:102': {
          backup: { enabled: true, warningDays: 0, criticalDays: 0, freshHours: 168 },
        },
        'pve1:node1:103': { backup: { enabled: false, warningDays: 0, criticalDays: 0 } },
      },
    } as unknown as AlertConfig;

    it('uses the global Fresh and Stale Hours when the guest has no backup limits', () => {
      for (const ids of [undefined, ['pve1:node1:999'], ['pve1:node1:103']]) {
        expect(resolveBackupDisplayThresholds(config, ids)).toEqual({
          freshHours: 24,
          staleHours: 72,
          freshHoursFromOverride: false,
          staleHoursFromOverride: false,
        });
      }
    });

    it("uses the guest's own backup override, found by any of its override keys", () => {
      expect(resolveBackupDisplayThresholds(config, ['pve1-node1-101', 'pve1:node1:101'])).toEqual({
        freshHours: 192,
        staleHours: 216,
        freshHoursFromOverride: true,
        staleHoursFromOverride: true,
      });
    });

    it('says when a guest was left out of Recovery Coverage', () => {
      const excluded = {
        ...config,
        overrides: {
          'guest:pve1:103': {
            backup: { enabled: true, warningDays: 0, criticalDays: 0, excludeFromCoverage: true },
          },
        },
      } as unknown as AlertConfig;
      expect(resolveBackupDisplayThresholds(excluded, 'guest:pve1:103').excludedFromCoverage).toBe(
        true,
      );
      expect(
        resolveBackupDisplayThresholds(excluded, 'guest:pve2:103').excludedFromCoverage,
      ).toBeUndefined();
    });

    it('inherits an unset limit and never leaves Stale Hours below Fresh Hours', () => {
      // Fresh Hours from the override is past the global Stale Hours (72).
      expect(resolveBackupDisplayThresholds(config, 'pve1:node1:102')).toEqual({
        freshHours: 168,
        staleHours: 168,
        freshHoursFromOverride: true,
        staleHoursFromOverride: false,
      });
    });

    it('falls back to 24 and 72 hours without a usable config', () => {
      expect(resolveBackupDisplayThresholds(null)).toEqual({
        freshHours: 24,
        staleHours: 72,
        freshHoursFromOverride: false,
        staleHoursFromOverride: false,
      });
    });
  });
});
