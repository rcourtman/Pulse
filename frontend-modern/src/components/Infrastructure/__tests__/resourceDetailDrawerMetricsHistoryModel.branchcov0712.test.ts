import { describe, expect, it } from 'vitest';

import {
  getResourceMetricsHistoryCurrentMetrics,
  getResourceMetricsHistoryDeferredMetrics,
  getResourceMetricsHistoryGroups,
  getResourceMetricsHistoryTarget,
} from '@/components/Infrastructure/resourceDetailDrawerMetricsHistoryModel';
import type { MetricsHistoryTargetResourceType, Resource } from '@/types/resource';
import { guestDiskDeferrals } from '@/components/Workloads/__fixtures__/guestDiskDeferrals';

// Minimal valid Resource fixture; mirrors the baseResource() convention used by
// sibling branchcov tests in this directory.
const baseResource = (overrides: Partial<Resource>): Resource => ({
  id: 'agent-1',
  type: 'agent',
  name: 'host-1',
  displayName: 'Host 1',
  platformId: 'host-1',
  platformType: 'agent',
  sourceType: 'hybrid',
  status: 'online',
  lastSeen: 1_700_000_000_000,
  ...overrides,
});

describe('vSphere datastore History capacity provenance', () => {
  const quiet = baseResource({
    type: 'storage',
    platformType: 'vmware-vsphere',
    sourceStatus: { vmware: { status: 'stale' } },
    disk: { current: 78.125, used: 400, total: 512 },
  });

  it('moves the retained value to last known and restores current usage after the next poll', () => {
    expect(getResourceMetricsHistoryCurrentMetrics(quiet).usage).toBeUndefined();
    expect(getResourceMetricsHistoryDeferredMetrics(quiet).usage).toEqual({
      lastKnownValue: 78.125,
      message: 'vCenter has not updated this datastore recently.',
    });
    const fresh = {
      ...quiet,
      disk: { current: 56.64, used: 290, total: 512 },
      sourceStatus: { vmware: { status: 'online' } },
      platformData: { sourceStatus: quiet.sourceStatus },
    };
    // When both are valid, the byte pair is more precise than current.
    expect(getResourceMetricsHistoryCurrentMetrics(fresh).usage).toBe((290 / 512) * 100);
    expect(getResourceMetricsHistoryDeferredMetrics(fresh).usage).toBeUndefined();
  });

  it('does not invent zero for a missing reading or defer usage because another source is stale', () => {
    expect(
      getResourceMetricsHistoryDeferredMetrics({ ...quiet, disk: undefined }).usage.lastKnownValue,
    ).toBeUndefined();
    const unrelated = { ...quiet, sourceStatus: { availability: { status: 'stale' } } };
    expect(getResourceMetricsHistoryCurrentMetrics(unrelated).usage).toBe(78.125);
    expect(getResourceMetricsHistoryDeferredMetrics(unrelated).usage).toBeUndefined();
  });

  it('defers retained ESXi host metrics while vCenter is stale and restores live readings on recovery', () => {
    const staleHost = baseResource({
      id: 'esxi-01',
      type: 'agent',
      platformType: 'vmware-vsphere',
      sourceStatus: { vmware: { status: 'stale' } },
      cpu: { current: 42 },
      memory: { current: 64, used: 64, total: 100 },
      network: { rxBytes: 1200, txBytes: 800 },
    });

    expect(getResourceMetricsHistoryCurrentMetrics(staleHost)).toMatchObject({
      cpu: undefined,
      memory: undefined,
      netin: undefined,
      netout: undefined,
    });
    expect(getResourceMetricsHistoryDeferredMetrics(staleHost)).toMatchObject({
      cpu: { lastKnownValue: 42, message: 'vCenter has not updated this host recently.' },
      memory: { lastKnownValue: 64, message: 'vCenter has not updated this host recently.' },
      netin: { lastKnownValue: 1200, message: 'vCenter has not updated this host recently.' },
      netout: { lastKnownValue: 800, message: 'vCenter has not updated this host recently.' },
    });

    const recoveredHost = {
      ...staleHost,
      sourceStatus: { vmware: { status: 'online' } },
      platformData: { sourceStatus: staleHost.sourceStatus },
    };
    expect(getResourceMetricsHistoryCurrentMetrics(recoveredHost)).toMatchObject({
      cpu: 42,
      memory: 64,
      netin: 1200,
      netout: 800,
    });
    expect(getResourceMetricsHistoryDeferredMetrics(recoveredHost).cpu).toBeUndefined();
    expect(getResourceMetricsHistoryDeferredMetrics(recoveredHost).memory).toBeUndefined();
  });
});

describe('canonical drawer History honours selected guest observation provenance', () => {
  const resource = (
    state: string,
    value = 25,
    observedAt: string | undefined = '2026-10-04T12:00:00Z',
  ) =>
    baseResource({
      type: 'vm',
      platformType: 'proxmox-pve',
      memory: { current: value, observation: { state, source: 'guest-agent-meminfo', observedAt } },
      disk: { current: 50 },
      cpu: { current: 10 },
      network: { rxBytes: 0, txBytes: 200 },
      proxmox: { diskStatusReason: 'prev-vm-locked' },
    });

  it.each(['vm', 'system-container'] as const)(
    'retains %s memory with its original time, not Last seen',
    (type) => {
      const value = {
        ...resource('last-known'),
        type,
        lastSeen: Date.parse('2026-10-05T00:00:00Z'),
      };
      expect(getResourceMetricsHistoryCurrentMetrics(value)).toMatchObject({
        memory: undefined,
        cpu: 10,
        netin: 0,
      });
      expect(getResourceMetricsHistoryDeferredMetrics(value).memory).toMatchObject({
        lastKnownValue: 25,
        message: expect.stringContaining('2026-10-04 12:00:00 UTC'),
      });
      expect(getResourceMetricsHistoryDeferredMetrics(value).memory.message).not.toContain(
        '2026-10-05',
      );
      // Container disk usage is not a QEMU guest-agent filesystem read.
      expect(getResourceMetricsHistoryCurrentMetrics(value).disk).toBe(
        type === 'vm' ? undefined : 50,
      );
    },
  );

  it('qualifies a retained Proxmox listing reading by the guest kind', () => {
    const listing = (type: 'vm' | 'system-container') => {
      const value = { ...resource('last-known'), type };
      value.memory!.observation!.source = 'cluster-resources';
      return getResourceMetricsHistoryDeferredMetrics(value).memory.message;
    };
    // A QEMU listing counts the guest's cache; a container's has it removed.
    expect(listing('vm')).toContain('cached memory the VM can reuse');
    expect(listing('system-container')).not.toContain('cached memory');
    expect(listing('system-container')).toContain('Source: Proxmox.');
  });

  it.each(['vm', 'system-container'] as const)(
    'keeps %s agent freshness independent of provider memory interpretation',
    (type) => {
      const value = { ...resource('current', 0), type, agent: { stale: false } };
      value.memory!.observation!.source = 'agent';
      expect(getResourceMetricsHistoryCurrentMetrics(value).memory).toBe(0);
      value.agent.stale = true;
      expect(getResourceMetricsHistoryCurrentMetrics(value).memory).toBeUndefined();
      expect(getResourceMetricsHistoryDeferredMetrics(value).memory).toMatchObject({
        lastKnownValue: 0,
        message: expect.stringContaining('stopped reporting'),
      });
      expect(getResourceMetricsHistoryDeferredMetrics(value).memory.message).toContain(
        '2026-10-04 12:00:00 UTC',
      );
      expect(getResourceMetricsHistoryDeferredMetrics(value).memory.message).toContain(
        'Last known.',
      );

      // A stale supplemental agent cannot invalidate Proxmox's independent
      // reading or change the VM/LXC distinction of a listing measurement.
      value.memory!.observation!.source = 'cluster-resources';
      expect(getResourceMetricsHistoryCurrentMetrics(value).memory).toBe(0);
      value.memory!.observation!.state = 'last-known';
      const message = getResourceMetricsHistoryDeferredMetrics(value).memory.message;
      expect(message).not.toContain('stopped reporting');
      expect(message.includes('cached memory the VM can reuse')).toBe(type === 'vm');
    },
  );

  it.each([-1, 101, NaN, Infinity])('withdraws invalid retained memory %s', (value) => {
    expect(
      getResourceMetricsHistoryDeferredMetrics(resource('last-known', value)).memory.lastKnownValue,
    ).toBeUndefined();
    expect(
      getResourceMetricsHistoryCurrentMetrics(resource('last-known', value)).memory,
    ).toBeUndefined();
  });

  it.each([undefined, 'invalid', '0001-01-01T00:00:00Z', '2999-01-01T00:00:00Z'])(
    'does not promote unusable current timestamps %s',
    (observedAt) => {
      const value = resource('current');
      value.memory!.observation!.observedAt = observedAt;
      expect(getResourceMetricsHistoryCurrentMetrics(value).memory).toBeUndefined();
      expect(getResourceMetricsHistoryDeferredMetrics(value).memory).toMatchObject({
        lastKnownValue: 25,
        valueLabel: 'freshness unknown',
      });
      expect(getResourceMetricsHistoryDeferredMetrics(value).memory.message).toContain(
        'Observation time unknown.',
      );
      expect(getResourceMetricsHistoryDeferredMetrics(value).memory.message).not.toMatch(
        /invalid|2999|0001/,
      );
    },
  );

  it('retains a legitimate linked-agent filesystem zero without calling it current', () => {
    const value = resource('current', 0);
    value.disk = { current: 0, used: 0, total: 100 };
    value.proxmox = { runtimeStatus: 'running', diskStatusReason: '' };
    value.agent = { stale: true, disks: [{ mountpoint: '/', used: 0, total: 100, free: 100 }] };
    expect(getResourceMetricsHistoryCurrentMetrics(value)).toMatchObject({
      disk: undefined,
      usage: undefined,
      memory: 0,
    });
    expect(getResourceMetricsHistoryDeferredMetrics(value).disk).toEqual({
      lastKnownValue: 0,
      message: 'Using last known disk stats. The Pulse Agent in this guest stopped reporting.',
    });
  });

  it('keeps unavailable, true zero and independent current memory distinct from disk deferral', () => {
    expect(
      getResourceMetricsHistoryDeferredMetrics(resource('unavailable', 0)).memory.lastKnownValue,
    ).toBeUndefined();
    expect(
      getResourceMetricsHistoryDeferredMetrics(resource('last-known', 0)).memory.lastKnownValue,
    ).toBe(0);
    expect(getResourceMetricsHistoryCurrentMetrics(resource('current', 0)).memory).toBe(0);
    expect(getResourceMetricsHistoryDeferredMetrics(resource('current', 0)).memory).toBeUndefined();
    expect(
      getResourceMetricsHistoryDeferredMetrics(resource('current', 0)).disk.lastKnownValue,
    ).toBe(50);
  });

  it('qualifies unannotated Proxmox memory but leaves unrelated platforms unchanged', () => {
    const value = resource('current');
    delete value.memory!.observation;
    expect(getResourceMetricsHistoryCurrentMetrics(value).memory).toBeUndefined();
    expect(getResourceMetricsHistoryDeferredMetrics(value).memory.valueLabel).toBe(
      'freshness unknown',
    );
    const vsphere = { ...value, platformType: 'vmware-vsphere' as const };
    expect(getResourceMetricsHistoryCurrentMetrics(vsphere)).toMatchObject({
      memory: 25,
      disk: 50,
    });
    expect(getResourceMetricsHistoryDeferredMetrics(vsphere)).toEqual({});
    const scoped = { ...vsphere, platformScopes: ['proxmox-pve'] };
    expect(getResourceMetricsHistoryCurrentMetrics(scoped).memory).toBeUndefined();
    const agent = {
      ...resource('last-known'),
      type: 'agent' as const,
      platformType: 'agent' as const,
    };
    expect(getResourceMetricsHistoryDeferredMetrics(agent).memory.lastKnownValue).toBe(25);
    expect(getResourceMetricsHistoryDeferredMetrics(agent).disk).toBeUndefined();
  });

  it('does not echo unrecognised source or state text', () => {
    const value = resource('private raw state');
    value.memory!.observation!.source = 'private raw source';
    expect(getResourceMetricsHistoryDeferredMetrics(value).memory).toMatchObject({
      valueLabel: 'freshness unknown',
      message: expect.stringContaining('Unknown source'),
    });
    expect(getResourceMetricsHistoryDeferredMetrics(value).memory.message).not.toContain(
      'private raw',
    );
  });

  it.each(guestDiskDeferrals)(
    'qualifies both retained and unavailable filesystem %s readings',
    (reason, message) => {
      const value = resource('current');
      value.proxmox!.diskStatusReason = `prev-${reason}`;
      expect(getResourceMetricsHistoryCurrentMetrics(value).disk).toBeUndefined();
      expect(getResourceMetricsHistoryDeferredMetrics(value).disk).toEqual({
        lastKnownValue: 50,
        message: `Using last known disk stats. ${message}`,
      });
      value.proxmox!.diskStatusReason = reason;
      expect(getResourceMetricsHistoryDeferredMetrics(value).disk).toEqual({
        lastKnownValue: undefined,
        message,
      });
      value.proxmox!.diskStatusReason = '';
      expect(getResourceMetricsHistoryDeferredMetrics(value).disk).toBeUndefined();
      expect(getResourceMetricsHistoryCurrentMetrics(value).disk).toBe(50);
    },
  );

  it.each(['stopped', ' STOPPED ', 'offline'])(
    'withdraws native %s VM disk carriers before considering a retained read reason',
    (runtimeStatus) => {
      for (const diskStatusReason of ['', 'prev-agent-busy']) {
        const value = resource('current', 0);
        value.proxmox = { runtimeStatus, diskStatusReason };
        expect(getResourceMetricsHistoryCurrentMetrics(value)).toMatchObject({
          disk: undefined,
          usage: undefined,
          memory: 0,
          cpu: 10,
          netin: 0,
        });
        expect(getResourceMetricsHistoryDeferredMetrics(value).disk).toEqual({
          lastKnownValue: undefined,
          message: 'Guest filesystem stats unavailable while the VM is stopped.',
        });
        value.lastSeen += 3600000;
        expect(getResourceMetricsHistoryDeferredMetrics(value).disk.lastKnownValue).toBeUndefined();
      }
    },
  );

  it('uses native running state over canonical offline, keeping accepted zero current', () => {
    const value = resource('current');
    value.status = 'offline';
    value.proxmox = { runtimeStatus: ' RUNNING ', diskStatusReason: '' };
    value.disk = { current: 0 };
    expect(getResourceMetricsHistoryCurrentMetrics(value)).toMatchObject({ disk: 0, usage: 0 });
    expect(getResourceMetricsHistoryDeferredMetrics(value).disk).toBeUndefined();
    value.proxmox.diskStatusReason = 'vm-stopped';
    expect(getResourceMetricsHistoryCurrentMetrics(value).disk).toBeUndefined();
    expect(getResourceMetricsHistoryDeferredMetrics(value).disk.lastKnownValue).toBeUndefined();
  });

  it.each([undefined, '', '   '])(
    'uses canonical offline only when native state is absent (%s)',
    (runtimeStatus) => {
      const value = resource('current');
      value.status = 'offline';
      value.proxmox = { runtimeStatus };
      expect(getResourceMetricsHistoryCurrentMetrics(value).disk).toBeUndefined();
      expect(getResourceMetricsHistoryDeferredMetrics(value).disk.message).toContain(
        'VM is stopped',
      );
    },
  );

  it('honours native power for a VM with Proxmox among its platform scopes', () => {
    const value = resource('current');
    value.platformType = 'agent';
    value.platformScopes = ['agent', 'proxmox-pve'];
    value.proxmox = { runtimeStatus: 'stopped' };
    expect(getResourceMetricsHistoryCurrentMetrics(value).disk).toBeUndefined();
    expect(getResourceMetricsHistoryDeferredMetrics(value).disk.lastKnownValue).toBeUndefined();
  });

  it.each(['system-container', 'storage', 'physical_disk', 'agent'] as const)(
    'does not apply VM filesystem power/read rules to independent %s metrics',
    (type) => {
      const value = resource('current');
      value.type = type;
      value.status = 'offline';
      value.proxmox = { runtimeStatus: 'stopped', diskStatusReason: 'prev-agent-busy' };
      expect(getResourceMetricsHistoryCurrentMetrics(value)).toMatchObject({ disk: 50, usage: 50 });
      expect(getResourceMetricsHistoryDeferredMetrics(value).disk).toBeUndefined();
    },
  );

  it('leaves a vSphere-only VM independent of Proxmox power/read metadata', () => {
    const value = resource('current');
    value.platformType = 'vmware-vsphere';
    value.platformScopes = ['vmware-vsphere'];
    value.status = 'offline';
    value.proxmox = { runtimeStatus: 'stopped', diskStatusReason: 'prev-agent-busy' };
    expect(getResourceMetricsHistoryCurrentMetrics(value)).toMatchObject({ disk: 50, usage: 50 });
    expect(getResourceMetricsHistoryDeferredMetrics(value).disk).toBeUndefined();
  });
});

describe('getResourceMetricsHistoryTarget branch coverage', () => {
  it('returns the metricsTarget pair when both resourceType and resourceId resolve', () => {
    // TRUE arm of `if (metricsType && metricsId)`.
    const resource = baseResource({
      metricsTarget: { resourceType: 'pod', resourceId: 'pod-7' },
    });
    expect(getResourceMetricsHistoryTarget(resource)).toStrictEqual({
      resourceType: 'pod',
      resourceId: 'pod-7',
    });
  });

  it('preserves a canonical API-only Proxmox node target', () => {
    const resource = baseResource({
      metricsTarget: { resourceType: 'node', resourceId: 'pve1-node1' },
    });
    expect(getResourceMetricsHistoryTarget(resource)).toStrictEqual({
      resourceType: 'node',
      resourceId: 'pve1-node1',
    });
  });

  it('trims whitespace around metricsTarget fields before returning them', () => {
    // Drives asTrimmedString's "non-empty after trim -> return trimmed" arm for
    // both fields, then the TRUE arm of the `metricsType && metricsId` guard.
    const resource = baseResource({
      metricsTarget: {
        resourceType: '  vm  ' as MetricsHistoryTargetResourceType,
        resourceId: '  vm-9  ',
      },
    });
    expect(getResourceMetricsHistoryTarget(resource)).toStrictEqual({
      resourceType: 'vm',
      resourceId: 'vm-9',
    });
  });

  it('falls through the metricsTarget branch when resourceId is empty/whitespace', () => {
    // asTrimmedString('   ') -> undefined, so metricsId is falsy ->
    // FALSE arm of `metricsType && metricsId`. Non-agent type then hits the
    // final `return null`.
    const resource = baseResource({
      type: 'vm',
      metricsTarget: { resourceType: 'vm', resourceId: '   ' },
    });
    expect(getResourceMetricsHistoryTarget(resource)).toBeNull();
  });

  it('falls through the metricsTarget branch when resourceType is empty string', () => {
    // metricsType falsy -> FALSE arm of the guard even though resourceId is set.
    const resource = baseResource({
      type: 'pod',
      metricsTarget: {
        resourceType: '' as MetricsHistoryTargetResourceType,
        resourceId: 'pod-1',
      },
    });
    expect(getResourceMetricsHistoryTarget(resource)).toBeNull();
  });

  it('treats a non-string metricsTarget.resourceType as undefined', () => {
    // typeof !== 'string' -> asTrimmedString returns undefined -> guard FALSE.
    // The cast is required because resourceType is typed as a string union.
    const resource = baseResource({
      type: 'pod',
      metricsTarget: {
        resourceType: 42 as unknown as MetricsHistoryTargetResourceType,
        resourceId: 'pod-1',
      },
    });
    expect(getResourceMetricsHistoryTarget(resource)).toBeNull();
  });

  it('synthesizes an agent target from resource.id when metricsTarget is absent', () => {
    // TRUE arm of `resource.type === 'agent'` AND TRUE arm of the
    // `resourceId ? {...} : null` ternary.
    const resource = baseResource({ type: 'agent', id: 'host-42' });
    expect(getResourceMetricsHistoryTarget(resource)).toStrictEqual({
      resourceType: 'agent',
      resourceId: 'host-42',
    });
  });

  it('returns null for an agent whose id trims to empty', () => {
    // TRUE arm of `resource.type === 'agent'` but asTrimmedString('   ') is
    // undefined -> FALSE arm of the ternary.
    const resource = baseResource({ type: 'agent', id: '   ' });
    expect(getResourceMetricsHistoryTarget(resource)).toBeNull();
  });

  it('returns null for a non-agent resource with no metricsTarget', () => {
    // FALSE arm of `resource.type === 'agent'` -> final `return null`.
    const resource = baseResource({ type: 'vm' });
    expect(getResourceMetricsHistoryTarget(resource)).toBeNull();
  });
});

describe('getResourceMetricsHistoryCurrentMetrics branch coverage', () => {
  it('does not supply a current fallback while a saved agent awaits its first report', () => {
    const waiting = baseResource({
      status: 'unknown',
      sourceStatus: { agent: { status: 'pending' } },
      cpu: { current: 12 },
      memory: { current: 25 },
      disk: { current: 30 },
    });
    expect(getResourceMetricsHistoryCurrentMetrics(waiting)).toEqual({});
    expect(getResourceMetricsHistoryTarget(waiting)).not.toBeNull();
  });
  it('returns every metric as a finite number when the resource is fully populated', () => {
    // All finiteMetric calls take the "finite number -> return value" arm;
    // memory/disk ternaries take the TRUE arm and getMemoryPercent/getDiskPercent
    // take their `(used/total)*100` arms.
    const resource = baseResource({
      cpu: { current: 12.5 },
      memory: { current: 0, total: 100, used: 30 },
      disk: { current: 0, total: 200, used: 80 },
      network: { rxBytes: 1000, txBytes: 2000 },
      diskIO: { readRate: 3000, writeRate: 4000 },
    });
    expect(getResourceMetricsHistoryCurrentMetrics(resource)).toStrictEqual({
      cpu: 12.5,
      memory: 30, // (30 / 100) * 100
      disk: 40, // (80 / 200) * 100
      usage: 40,
      netin: 1000,
      netout: 2000,
      diskread: 3000,
      diskwrite: 4000,
      temperature: undefined,
      smart_temp: undefined,
      gpu: undefined,
      gpu_memory: undefined,
      gpu_temperature: undefined,
    });
  });

  it('returns undefined for every field when no metric objects are present', () => {
    // Every optional chain short-circuits to undefined; memory/disk ternaries
    // take the FALSE arm because `resource.memory`/`resource.disk` are falsy.
    const resource = baseResource({});
    expect(getResourceMetricsHistoryCurrentMetrics(resource)).toStrictEqual({
      cpu: undefined,
      memory: undefined,
      disk: undefined,
      usage: undefined,
      netin: undefined,
      netout: undefined,
      diskread: undefined,
      diskwrite: undefined,
      temperature: undefined,
      smart_temp: undefined,
      gpu: undefined,
      gpu_memory: undefined,
      gpu_temperature: undefined,
    });
  });

  it('uses memory.current when total/used are absent', () => {
    // getMemoryPercent: `memory.total && memory.used` is falsy -> returns current.
    const resource = baseResource({ memory: { current: 45.5 } });
    expect(getResourceMetricsHistoryCurrentMetrics(resource).memory).toBe(45.5);
  });

  it('uses disk.current when total/used are absent', () => {
    // getDiskPercent: `disk.total && disk.used` is falsy -> returns current.
    const resource = baseResource({ disk: { current: 67 } });
    expect(getResourceMetricsHistoryCurrentMetrics(resource).disk).toBe(67);
  });

  it('coerces a NaN memory.current to undefined via finiteMetric', () => {
    // getMemoryPercent returns NaN; finiteMetric: typeof === 'number' but
    // Number.isFinite is FALSE -> undefined.
    const resource = baseResource({ memory: { current: Number.NaN } });
    expect(getResourceMetricsHistoryCurrentMetrics(resource).memory).toBeUndefined();
  });

  it('coerces a NaN disk.current to undefined via finiteMetric', () => {
    const resource = baseResource({ disk: { current: Number.NaN } });
    expect(getResourceMetricsHistoryCurrentMetrics(resource).disk).toBeUndefined();
  });

  it('coerces an Infinity cpu.current to undefined via finiteMetric', () => {
    const resource = baseResource({
      cpu: { current: Number.POSITIVE_INFINITY },
    });
    expect(getResourceMetricsHistoryCurrentMetrics(resource).cpu).toBeUndefined();
  });

  it('coerces a NaN cpu.current to undefined via finiteMetric', () => {
    const resource = baseResource({ cpu: { current: Number.NaN } });
    expect(getResourceMetricsHistoryCurrentMetrics(resource).cpu).toBeUndefined();
  });

  it('coerces a non-number cpu.current (malformed payload) to undefined', () => {
    // finiteMetric: `typeof value === 'number'` is FALSE -> undefined.
    // Cast required because ResourceMetric.current is typed as number.
    const resource = baseResource({
      cpu: { current: 'busy' as unknown as number },
    });
    expect(getResourceMetricsHistoryCurrentMetrics(resource).cpu).toBeUndefined();
  });

  it('coerces non-finite network and diskIO rates to undefined', () => {
    const resource = baseResource({
      network: { rxBytes: Number.NaN, txBytes: Number.NEGATIVE_INFINITY },
      diskIO: {
        readRate: Number.POSITIVE_INFINITY,
        writeRate: Number.NaN,
      },
    });
    expect(getResourceMetricsHistoryCurrentMetrics(resource)).toStrictEqual({
      cpu: undefined,
      memory: undefined,
      disk: undefined,
      usage: undefined,
      netin: undefined,
      netout: undefined,
      diskread: undefined,
      diskwrite: undefined,
      temperature: undefined,
      smart_temp: undefined,
      gpu: undefined,
      gpu_memory: undefined,
      gpu_temperature: undefined,
    });
  });

  it('returns bounded aggregate GPU fallbacks and GPU history groups', () => {
    const resource = baseResource({
      agent: {
        sensors: {
          gpu: [
            {
              id: '0',
              name: 'NVIDIA A6000',
              utilizationPercent: 80,
              memoryUsedBytes: 24,
              memoryTotalBytes: 48,
              temperatureCelsius: 70,
            },
            {
              id: '1',
              utilizationPercent: 101,
              memoryUsedBytes: 7,
              memoryTotalBytes: 8,
              temperatureCelsius: 151,
            },
          ],
        },
      },
    });

    const metrics = getResourceMetricsHistoryCurrentMetrics(resource);
    expect(metrics.gpu).toBe(80);
    expect(metrics.gpu_memory).toBe(87.5);
    expect(metrics.gpu_temperature).toBe(70);
    expect(getResourceMetricsHistoryGroups(resource).map((group) => group.id)).toEqual(
      expect.arrayContaining(['thermals', 'gpu-utilization', 'gpu-thermal']),
    );
  });

  it('uses canonical host groups and current CPU temperature for an Unraid machine', () => {
    const resource = baseResource({
      platformType: 'unraid',
      temperature: 57.5,
    });

    expect(getResourceMetricsHistoryGroups(resource).map((group) => group.id)).toEqual([
      'utilization',
      'network',
      'disk-io',
      'thermals',
    ]);
    expect(getResourceMetricsHistoryCurrentMetrics(resource).temperature).toBe(57.5);
  });

  it('uses canonical host and GPU groups for an explicit Docker host target', () => {
    const resource = baseResource({
      type: 'docker-host',
      metricsTarget: { resourceType: 'docker-host', resourceId: 'nebula-1-mock' },
      agent: {
        sensors: {
          gpu: [{ id: '0', name: 'NVIDIA A6000', utilizationPercent: 72 }],
        },
      },
    });

    expect(getResourceMetricsHistoryGroups(resource).map((group) => group.id)).toEqual([
      'utilization',
      'network',
      'disk-io',
      'thermals',
      'gpu-utilization',
      'gpu-thermal',
    ]);
  });

  it('keeps workload history groups free of host-only thermals', () => {
    const resource = baseResource({
      type: 'vm',
      metricsTarget: { resourceType: 'vm', resourceId: 'vm-101' },
      temperature: 44,
    });

    expect(getResourceMetricsHistoryGroups(resource).map((group) => group.id)).toEqual([
      'utilization',
      'network',
      'disk-io',
    ]);
  });

  it('uses only canonical capacity history for storage targets', () => {
    const resource = baseResource({
      type: 'storage',
      metricsTarget: { resourceType: 'storage', resourceId: 'pool:tank' },
      disk: { current: 0, used: 30, total: 100 },
    });

    expect(getResourceMetricsHistoryGroups(resource)).toStrictEqual([
      {
        id: 'capacity',
        label: 'Capacity',
        unit: '%',
        series: [{ metric: 'usage', label: 'Used', unit: '%', color: '#22c55e' }],
      },
    ]);
    expect(getResourceMetricsHistoryCurrentMetrics(resource).usage).toBe(30);
  });

  it('uses canonical activity, throughput, and SMART temperature history for disk targets', () => {
    const resource = baseResource({
      type: 'storage',
      metricsTarget: { resourceType: 'disk', resourceId: 'SERIAL-1' },
      disk: { current: 17 },
      diskIO: { readRate: 1024, writeRate: 2048 },
      temperature: 41,
    });

    expect(getResourceMetricsHistoryGroups(resource).map((group) => group.id)).toEqual([
      'disk-activity',
      'disk-io',
      'disk-thermal',
    ]);
    expect(
      getResourceMetricsHistoryGroups(resource).flatMap((group) =>
        group.series.map((series) => series.metric),
      ),
    ).toEqual(['disk', 'diskread', 'diskwrite', 'smart_temp']);
    expect(getResourceMetricsHistoryCurrentMetrics(resource)).toMatchObject({
      disk: 17,
      diskread: 1024,
      diskwrite: 2048,
      smart_temp: 41,
    });
  });

  it('offers a retained physical disk temperature only as last known, with its reason', () => {
    // useUnifiedResources copies physicalDisk.temperature onto the resource.
    // A disk in standby keeps its last reading under an unavailable state, so
    // with no history points the chart must not label it current.
    const disk = (state?: 'available' | 'unavailable', temperature = 47) =>
      baseResource({
        type: 'physical_disk',
        metricsTarget: { resourceType: 'disk', resourceId: 'SERIAL-1' },
        temperature,
        physicalDisk: {
          devPath: '/dev/sdb',
          temperature,
          collection: state
            ? { temperature: { state, source: 'smartctl', reason: 'disk is in standby' } }
            : undefined,
        },
      });

    expect(getResourceMetricsHistoryCurrentMetrics(disk('unavailable'))).toMatchObject({
      smart_temp: undefined,
      temperature: undefined,
    });
    expect(getResourceMetricsHistoryDeferredMetrics(disk('unavailable')).smart_temp).toEqual({
      lastKnownValue: 47,
      message: 'Last known reading, not current: disk is in standby.',
    });
    // An unavailable state with no retained reading has nothing to offer.
    expect(getResourceMetricsHistoryCurrentMetrics(disk('unavailable', 0)).smart_temp).toBe(
      undefined,
    );
    expect(getResourceMetricsHistoryDeferredMetrics(disk('unavailable', 0)).smart_temp).toBe(
      undefined,
    );

    for (const current of [disk('available'), disk()]) {
      expect(getResourceMetricsHistoryCurrentMetrics(current).smart_temp).toBe(47);
      expect(getResourceMetricsHistoryDeferredMetrics(current).smart_temp).toBeUndefined();
    }

    // Websocket rows carry the reading only on physicalDisk, beside its state.
    const websocketRow = (state: 'available' | 'unavailable') => {
      const row = disk(state);
      delete row.temperature;
      return row;
    };
    expect(getResourceMetricsHistoryCurrentMetrics(websocketRow('available')).smart_temp).toBe(47);
    expect(
      getResourceMetricsHistoryCurrentMetrics(websocketRow('unavailable')).smart_temp,
    ).toBeUndefined();
    expect(
      getResourceMetricsHistoryDeferredMetrics(websocketRow('unavailable')).smart_temp,
    ).toMatchObject({ lastKnownValue: 47 });

    // A top-level value never stands in for the disk's own missing reading,
    // which the disk's collection state could not qualify.
    const unpaired = disk('available');
    delete unpaired.physicalDisk!.temperature;
    expect(getResourceMetricsHistoryCurrentMetrics(unpaired).smart_temp).toBeUndefined();
  });

  it('uses the source-aware host subset for API-only Proxmox node targets', () => {
    const resource = baseResource({
      type: 'agent',
      metricsTarget: { resourceType: 'node', resourceId: 'pve1-node1' },
    });

    expect(getResourceMetricsHistoryGroups(resource).map((group) => group.id)).toEqual([
      'utilization',
      'network',
      'thermals',
    ]);
  });

  it('advances deferred-metrics stale silence ages with nowMs across TrueNAS, vSphere, and Standalone resources', () => {
    const baseNow = Date.UTC(2026, 11, 6, 12, 0, 0);
    const staleAt = new Date(baseNow - 25 * 60 * 1000).toISOString();

    const staleTrueNas = baseResource({
      type: 'storage',
      platformType: 'truenas',
      platformScopes: ['truenas'],
      disk: { used: 50, total: 100, free: 50, current: 50 },
      sourceStatus: { truenas: { status: 'stale', lastSeen: staleAt } },
      storage: { topology: 'pool', platform: 'truenas' },
    });
    expect(getResourceMetricsHistoryDeferredMetrics(staleTrueNas, baseNow).usage?.message).toBe(
      'TrueNAS has not updated this recently (last report 25m ago).',
    );
    expect(
      getResourceMetricsHistoryDeferredMetrics(staleTrueNas, baseNow + 60 * 1000).usage?.message,
    ).toBe('TrueNAS has not updated this recently (last report 26m ago).');

    const staleVsphereHost = baseResource({
      type: 'agent',
      platformType: 'vmware-vsphere',
      cpu: { current: 42 },
      memory: { used: 64, total: 100, current: 64 },
      sourceStatus: { vmware: { status: 'stale', lastSeen: staleAt } },
      vmware: { connectionName: 'vcenter-01' },
    });
    expect(getResourceMetricsHistoryDeferredMetrics(staleVsphereHost, baseNow).cpu?.message).toBe(
      'vCenter has not updated this host recently (last report 25m ago).',
    );
    expect(
      getResourceMetricsHistoryDeferredMetrics(staleVsphereHost, baseNow + 60 * 1000).cpu?.message,
    ).toBe('vCenter has not updated this host recently (last report 26m ago).');

    const staleStandaloneMachine = baseResource({
      type: 'agent',
      platformType: 'generic',
      cpu: { current: 18 },
      memory: { used: 30, total: 100, current: 30 },
      sourceStatus: { agent: { status: 'stale', lastSeen: staleAt } },
      agent: { hostname: 'box-1', stale: true, lastReportAt: staleAt },
    });
    expect(
      getResourceMetricsHistoryDeferredMetrics(staleStandaloneMachine, baseNow).cpu?.message,
    ).toContain('Last report 25m ago.');
    expect(
      getResourceMetricsHistoryDeferredMetrics(staleStandaloneMachine, baseNow + 60 * 1000).cpu
        ?.message,
    ).toContain('Last report 26m ago.');
  });

  it('emits the memory ternary FALSE arm as undefined when memory is explicitly absent but disk is present', () => {
    // Mixes a present disk (TRUE arm) with an absent memory (FALSE arm) to prove
    // the two ternaries are evaluated independently.
    const resource = baseResource({ disk: { current: 18 } });
    const result = getResourceMetricsHistoryCurrentMetrics(resource);
    expect(result.memory).toBeUndefined();
    expect(result.disk).toBe(18);
  });
});
