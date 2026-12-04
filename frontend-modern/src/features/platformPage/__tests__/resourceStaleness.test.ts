import { describe, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import {
  getPlatformResourceStaleNotice,
  hasUnrelatedImpairedSourceFor,
} from '@/features/platformPage/resourceStaleness';

const makeResource = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'res-1',
  type: 'agent',
  name: 'resource-1',
  displayName: 'resource-1',
  platformType: 'truenas',
  platformId: 'plat-1',
  sourceType: 'api',
  status: 'online',
  lastSeen: Date.now(),
  ...overrides,
});

describe('getPlatformResourceStaleNotice', () => {
  it('preserves TrueNAS Stale data fallback when sourceStatus.truenas is online and health is telemetry_stale', () => {
    const onlineHealthStale = makeResource({
      sourceStatus: {
        truenas: { status: 'online' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
    });

    expect(getPlatformResourceStaleNotice('truenas', onlineHealthStale)).toEqual({
      label: 'Stale data',
      detail: 'No TrueNAS report for 19m — showing the last values received.',
    });
  });

  it('preserves TrueNAS Stale data fallback even when an unrelated source is impaired', () => {
    const onlineWithStaleAgent = makeResource({
      sourceStatus: {
        truenas: { status: 'online' },
        agent: { status: 'stale' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
    });
    const absentWithStaleAgent = makeResource({
      sourceStatus: {
        agent: { status: 'stale' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
    });

    expect(getPlatformResourceStaleNotice('truenas', onlineWithStaleAgent)).toEqual({
      label: 'Stale data',
      detail: 'No TrueNAS report for 19m — showing the last values received.',
    });
    expect(getPlatformResourceStaleNotice('truenas', absentWithStaleAgent)).toEqual({
      label: 'Stale data',
      detail: 'No TrueNAS report for 19m — showing the last values received.',
    });
  });

  it('keeps VMware online and unrelated-source gates active while qualifying pure health-stale vSphere resources', () => {
    const vmwareOnlineHybrid = makeResource({
      platformType: 'vmware-vsphere',
      sourceStatus: {
        vmware: { status: 'online' },
        agent: { status: 'stale' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '14m' }],
      },
    });
    const vmwareUnrelatedAgentStale = makeResource({
      platformType: 'vmware-vsphere',
      sourceStatus: {
        agent: { status: 'stale' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '14m' }],
      },
    });
    const vmwarePureHealthStale = makeResource({
      platformType: 'vmware-vsphere',
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '14m' }],
      },
    });
    const vmwarePendingQuiet = makeResource({
      platformType: 'vmware-vsphere',
      sourceStatus: {
        vmware: { status: 'pending' },
      },
    });

    expect(getPlatformResourceStaleNotice('vmware', vmwareOnlineHybrid)).toBeNull();
    expect(getPlatformResourceStaleNotice('vmware', vmwareUnrelatedAgentStale)).toBeNull();
    expect(getPlatformResourceStaleNotice('vmware', vmwarePendingQuiet)).toBeNull();
    expect(getPlatformResourceStaleNotice('vmware', vmwarePureHealthStale)).toEqual({
      label: 'Stale data',
      detail: 'No vCenter report for 14m — showing the last values received.',
    });
  });

  it('detects unrelated impaired sources while ignoring the target source and quiet pending entries', () => {
    const agentImpairedOnly = makeResource({
      sourceStatus: {
        agent: { status: 'stale' },
      },
    });
    const targetOnlyImpaired = makeResource({
      sourceStatus: {
        'proxmox-pbs': { status: 'error' },
        agent: { status: 'pending' },
      },
    });

    expect(hasUnrelatedImpairedSourceFor(agentImpairedOnly, 'pbs')).toBe(true);
    expect(hasUnrelatedImpairedSourceFor(agentImpairedOnly, 'agent')).toBe(false);
    expect(hasUnrelatedImpairedSourceFor(targetOnlyImpaired, 'pbs')).toBe(false);
  });
});
