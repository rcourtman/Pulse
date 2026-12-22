import { describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { observeServerDateHeader, resetServerClockOffset } from '@/utils/relativeTimeClock';
import {
  getKubernetesSourceFreshnessNotice,
  getPlatformResourceStaleNotice,
  hasUnrelatedImpairedSourceFor,
  resolveResourceStaleAge,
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
  it('does not infer Docker report silence from resource health without a Docker sighting', () => {
    const resource = makeResource({
      platformType: 'docker',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '43m' }] },
    });
    expect(getPlatformResourceStaleNotice('docker', resource)).toBeNull();
  });

  it('shows unaged Docker silence when the Docker sighting has no usable receipt time', () => {
    const resource = makeResource({
      platformType: 'docker',
      sourceStatus: { docker: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '43m' }] },
    });
    expect(getPlatformResourceStaleNotice('docker', resource)).toEqual({
      label: 'Stale data',
      detail: 'Showing the last Docker report — no fresh update received recently.',
    });
  });

  it('qualifies explicit Docker collection errors with Collection error label and Docker-only live age', () => {
    const now = Date.UTC(2026, 11, 6, 12, 0, 0);
    const eighteenMinsAgo = new Date(now - 18 * 60_000).toISOString();
    const erroredTimed = makeResource({
      platformType: 'docker',
      sourceStatus: {
        docker: { status: 'error', lastSeen: eighteenMinsAgo, error: 'daemon socket timeout' },
        agent: { status: 'online', lastSeen: new Date(now - 10_000).toISOString() },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '55m' }] },
    });
    expect(getPlatformResourceStaleNotice('docker', erroredTimed, now)).toEqual({
      label: 'Collection error',
      detail:
        'Docker collection error — showing the last report received. Last error: daemon socket timeout. Last Docker report: 18m ago',
      age: '18m',
      lastReadingMs: now - 18 * 60_000,
    });
    expect(getPlatformResourceStaleNotice('docker', erroredTimed, now + 60_000)?.age).toBe('19m');

    const unauthorizedZeroTime = makeResource({
      platformType: 'docker',
      sourceStatus: {
        docker: { status: 'unauthorized', lastSeen: '0001-01-01T00:00:00Z' },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '43m' }] },
    });
    expect(getPlatformResourceStaleNotice('docker', unauthorizedZeroTime, now)).toEqual({
      label: 'Collection error',
      detail: 'Docker collection error — showing the last report received.',
    });
  });

  it('qualifies explicit TrueNAS and VMware collection errors as Collection error without borrowing unrelated ages', () => {
    const now = Date.UTC(2026, 11, 6, 12, 0, 0);
    const twentyTwoMinsAgo = new Date(now - 22 * 60_000).toISOString();
    const eighteenMinsAgo = new Date(now - 18 * 60_000).toISOString();

    const trueNASError = makeResource({
      platformType: 'truenas',
      sourceStatus: {
        truenas: {
          status: 'error',
          lastSeen: twentyTwoMinsAgo,
          error: 'websocket handshake timed out',
        },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '22m' }] },
    });
    expect(getPlatformResourceStaleNotice('truenas', trueNASError, now)).toEqual({
      label: 'Collection error',
      detail: 'TrueNAS collection error: websocket handshake timed out (last report 22m ago)',
      age: '22m',
      lastReadingMs: now - 22 * 60_000,
    });
    expect(getPlatformResourceStaleNotice('truenas', trueNASError, now + 60_000)?.age).toBe('23m');

    const trueNASUnauthorizedWithStaleAgent = makeResource({
      platformType: 'truenas',
      sourceStatus: {
        truenas: { status: 'unauthorized', lastSeen: '0001-01-01T00:00:00Z' },
        agent: { status: 'stale', lastSeen: new Date(now - 43 * 60_000).toISOString() },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '43m' }] },
    });
    expect(
      getPlatformResourceStaleNotice('truenas', trueNASUnauthorizedWithStaleAgent, now),
    ).toEqual({
      label: 'Collection error',
      detail: 'TrueNAS authentication failed',
    });

    const vmwareError = makeResource({
      platformType: 'vmware-vsphere',
      sourceStatus: {
        vmware: {
          status: 'failed',
          lastSeen: eighteenMinsAgo,
          error: 'vCenter session expired',
        },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '18m' }] },
    });
    expect(getPlatformResourceStaleNotice('vmware', vmwareError, now)).toEqual({
      label: 'Collection error',
      detail: 'vCenter collection error: vCenter session expired (last report 18m ago)',
      age: '18m',
      lastReadingMs: now - 18 * 60_000,
    });
    expect(getPlatformResourceStaleNotice('vmware', vmwareError, now + 60_000)?.age).toBe('19m');

    const vmwareUnauthorizedWithStaleAgent = makeResource({
      platformType: 'vmware-vsphere',
      sourceStatus: {
        vmware: { status: 'unauthorized', lastSeen: '0001-01-01T00:00:00Z' },
        agent: { status: 'stale', lastSeen: new Date(now - 43 * 60_000).toISOString() },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '43m' }] },
    });
    expect(getPlatformResourceStaleNotice('vmware', vmwareUnauthorizedWithStaleAgent, now)).toEqual(
      {
        label: 'Collection error',
        detail: 'vCenter authentication failed',
      },
    );
  });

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
      age: '19m',
    });
  });

  it('ignores unrelated-source telemetry_stale and quiet pending status on TrueNAS resources', () => {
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
    const pendingQuiet = makeResource({
      sourceStatus: {
        truenas: { status: 'pending' },
      },
    });
    const pendingWithError = makeResource({
      sourceStatus: {
        truenas: { status: 'pending', error: 'dial tcp timeout' },
      },
    });

    expect(getPlatformResourceStaleNotice('truenas', onlineWithStaleAgent)).toBeNull();
    expect(getPlatformResourceStaleNotice('truenas', absentWithStaleAgent)).toBeNull();
    expect(getPlatformResourceStaleNotice('truenas', pendingQuiet)).toBeNull();
    expect(getPlatformResourceStaleNotice('truenas', pendingWithError)).toEqual({
      label: 'Stale data',
      detail: 'TrueNAS has not updated this recently: dial tcp timeout',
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
      age: '14m',
    });
  });

  it('derives live silence ages from provider sourceStatus lastSeen and rejects Go zero-time placeholders', () => {
    const now = Date.UTC(2026, 11, 6, 12, 0, 0);
    const twentyFiveMinsAgo = new Date(now - 25 * 60_000).toISOString();
    const twelveMinsAgo = new Date(now - 12 * 60_000).toISOString();

    expect(resolveResourceStaleAge(twentyFiveMinsAgo, null, now)).toEqual({
      age: '25m',
      lastReadingMs: now - 25 * 60_000,
    });
    expect(resolveResourceStaleAge('0001-01-01T00:00:00Z', null, now)).toEqual({
      age: null,
      lastReadingMs: null,
    });
    expect(resolveResourceStaleAge(twelveMinsAgo, '12m', now + 60_000)).toEqual({
      age: '13m',
      lastReadingMs: now - 12 * 60_000,
    });

    const staleK8s = makeResource({
      platformType: 'kubernetes',
      sourceStatus: {
        kubernetes: { status: 'stale', lastSeen: twentyFiveMinsAgo },
      },
    });
    expect(getPlatformResourceStaleNotice('kubernetes', staleK8s, now)).toEqual({
      label: 'Stale data',
      detail: 'No Kubernetes report for 25m — showing the last values received.',
      age: '25m',
      lastReadingMs: now - 25 * 60_000,
    });
    expect(getPlatformResourceStaleNotice('kubernetes', staleK8s, now + 60_000)?.age).toBe('26m');

    const zeroTimeVmware = makeResource({
      platformType: 'vmware-vsphere',
      sourceStatus: {
        vmware: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
      },
    });
    expect(getPlatformResourceStaleNotice('vmware', zeroTimeVmware, now)).toEqual({
      label: 'Stale data',
      detail: 'vCenter has not updated this recently',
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

  it('treats every alias of the target as its own source, not an unrelated one', () => {
    // Raw keys normalize to canonical platforms (pmg -> proxmox-pmg,
    // proxmox/pve -> proxmox-pve). The target must be compared the same way,
    // or a page asking about `pmg` would count its own stalled PMG poll as
    // an unrelated source and suppress its own stale notice.
    const pmgOwnSourceOnly = makeResource({
      sourceStatus: { pmg: { status: 'paused' } },
      platformData: { sourceStatus: { 'proxmox-pmg': { status: 'paused' } } },
    } as Partial<Resource>);
    const proxmoxOwnAliases = makeResource({
      sourceStatus: { proxmox: { status: 'paused' } },
      platformData: { sourceStatus: { pve: { status: 'paused' } } },
    } as Partial<Resource>);

    expect(hasUnrelatedImpairedSourceFor(pmgOwnSourceOnly, 'pmg')).toBe(false);
    expect(hasUnrelatedImpairedSourceFor(pmgOwnSourceOnly, 'proxmox-pmg')).toBe(false);
    expect(hasUnrelatedImpairedSourceFor(proxmoxOwnAliases, 'proxmox')).toBe(false);
    expect(hasUnrelatedImpairedSourceFor(proxmoxOwnAliases, 'proxmox-pve')).toBe(false);
    // The same entries are unrelated to a different target.
    expect(hasUnrelatedImpairedSourceFor(pmgOwnSourceOnly, 'agent')).toBe(true);
    expect(hasUnrelatedImpairedSourceFor(proxmoxOwnAliases, 'pmg')).toBe(true);
  });

  it('reads the platformData source map and keeps connected entries quiet', () => {
    const legacyMapAgentStale = makeResource({
      sourceStatus: { proxmox: { status: 'online' } },
      platformData: { sourceStatus: { agent: { status: 'stale' } } },
    } as Partial<Resource>);
    const allConnected = makeResource({
      sourceStatus: {
        proxmox: { status: 'online' },
        agent: { status: 'connected' },
        availability: { status: 'unknown' },
      },
    });

    expect(hasUnrelatedImpairedSourceFor(legacyMapAgentStale, 'proxmox')).toBe(true);
    expect(hasUnrelatedImpairedSourceFor(allConnected, 'proxmox')).toBe(false);
  });

  it('counts an unrelated source error only when asked to', () => {
    const onlineDockerWithError = makeResource({
      sourceStatus: {
        agent: { status: 'pending' },
        docker: { status: 'online', error: 'socket permission denied' },
      },
    });
    const ownAgentError = makeResource({
      sourceStatus: { agent: { status: 'online', error: 'heartbeat timed out' } },
    });

    expect(hasUnrelatedImpairedSourceFor(onlineDockerWithError, 'agent')).toBe(false);
    expect(
      hasUnrelatedImpairedSourceFor(onlineDockerWithError, 'agent', { countSourceErrors: true }),
    ).toBe(true);
    expect(hasUnrelatedImpairedSourceFor(ownAgentError, 'agent', { countSourceErrors: true })).toBe(
      false,
    );
  });

  it('defaults silence age resolution to synced server time when the browser clock is skewed', () => {
    const serverMs = Date.parse('2026-12-14T18:49:12.000Z');
    const skewedFastMs = serverMs + 3_600_000;
    vi.useFakeTimers({ now: skewedFastMs });

    try {
      observeServerDateHeader('Mon, 14 Dec 2026 18:49:12 GMT', {
        requestStartedAtMs: skewedFastMs - 20,
        responseReceivedAtMs: skewedFastMs,
      });
      const twentyFiveMinsAgo = new Date(serverMs - 25 * 60_000).toISOString();
      expect(resolveResourceStaleAge(twentyFiveMinsAgo, null).age).toBe('25m');
      const staleK8s = makeResource({
        platformType: 'kubernetes',
        sourceStatus: {
          kubernetes: { status: 'stale', lastSeen: twentyFiveMinsAgo },
        },
      });
      expect(getPlatformResourceStaleNotice('kubernetes', staleK8s)?.age).toBe('25m');
    } finally {
      resetServerClockOffset();
      vi.useRealTimers();
    }
  });

  it('treats pending Kubernetes errors as Collection error and prevents borrowing unrelated stale ages', () => {
    const now = Date.UTC(2026, 11, 22, 6, 30, 0);
    const pendingWithError = makeResource({
      platformType: 'kubernetes',
      sourceStatus: {
        kubernetes: { status: 'pending', error: 'dial tcp 10.0.0.10:6443: connection refused' },
      },
    });
    expect(getKubernetesSourceFreshnessNotice(pendingWithError, now)).toEqual({
      kind: 'error',
      label: 'Collection error',
      detail:
        'Kubernetes collection error — showing the last report received. Last error: dial tcp 10.0.0.10:6443: connection refused',
      error: 'dial tcp 10.0.0.10:6443: connection refused',
    });

    const staleK8sZeroTimeWithStaleAgent = makeResource({
      platformType: 'kubernetes',
      sourceStatus: {
        kubernetes: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        agent: { status: 'stale', lastSeen: new Date(now - 43 * 60_000).toISOString() },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '43m' }] },
    });
    expect(getKubernetesSourceFreshnessNotice(staleK8sZeroTimeWithStaleAgent, now)).toEqual({
      kind: 'stale',
      label: 'Stale data',
      detail: 'Showing the last Kubernetes report — no fresh update received recently.',
    });
  });

  it('classifies unestablished VMware pending/unknown errors as Collection error and ignores unrelated pending-error sources', () => {
    const now = Date.UTC(2026, 11, 22, 8, 30, 0);
    const pendingVmwareError = makeResource({
      platformType: 'vmware-vsphere',
      sourceStatus: {
        vmware: { status: 'pending', error: 'dial tcp 10.0.0.5:443: connection refused' },
        agent: { status: 'stale', lastSeen: new Date(now - 47 * 60_000).toISOString() },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '47m' }] },
    });
    expect(getPlatformResourceStaleNotice('vmware', pendingVmwareError, now)).toEqual({
      label: 'Collection error',
      detail: 'vCenter collection error: dial tcp 10.0.0.5:443: connection refused',
    });

    const unrelatedPendingAgentError = makeResource({
      platformType: 'vmware-vsphere',
      sourceStatus: {
        agent: { status: 'pending', error: 'agent handshake timeout' },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '33m' }] },
    });
    expect(getPlatformResourceStaleNotice('vmware', unrelatedPendingAgentError, now)).toBeNull();
  });
});
