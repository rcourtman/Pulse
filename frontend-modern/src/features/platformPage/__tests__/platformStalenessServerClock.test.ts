import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { buildVMwareDetailSections } from '@/components/Infrastructure/resourceDetailDrawerVmwareModel';
import { resolveDockerStaleAge } from '@/features/docker/dockerPageModel';
import { buildInfrastructureMapModel } from '@/features/infrastructureMap/infrastructureMapModel';
import { getKubernetesSourceFreshnessNotice } from '@/features/kubernetes/kubernetesPageModel';
import { getCephClusterStaleNotice } from '@/features/proxmox/proxmoxCephClusterDrawerModel';
import { getMailGatewayStaleNotice } from '@/features/proxmox/ProxmoxMailGatewayDrawer';
import {
  getAvailabilityCheckAttentionCue,
  getAvailabilityCheckStatusIndicator,
  isAvailabilityCheckStale,
  summarizeStaleAvailabilityChecks,
} from '@/features/standalone/availabilityViewPresentation';
import { getPhysicalDiskStaleAge } from '@/features/storageBackups/diskPresentation';
import type { StorageRecord } from '@/features/storageBackups/models';
import {
  getStoragePoolStaleAge,
  getStoragePoolStaleDetail,
  getStoragePoolStateTitle,
} from '@/features/storageBackups/rowPresentation';
import { getTrueNASProtectionStaleNotice } from '@/features/truenas/truenasPageModel';
import { getVmwareDatastoreIssue, getVmwareNetworkIssue } from '@/features/vmware/vmwarePageModel';
import type { RecoveryPoint } from '@/types/recovery';
import type { Resource } from '@/types/resource';
import { observeServerDateHeader, resetServerClockOffset } from '@/utils/relativeTimeClock';
import { getTrueNASStaleNotice } from '@/utils/truenasDatasetState';
import { getVmwareStaleNotice } from '@/utils/vmwareDisplay';

const SERVER_NOW_MS = Date.parse('2026-12-15T18:49:12Z');
const FAST_BROWSER_NOW_MS = SERVER_NOW_MS + 3_600_000;

describe('platform staleness and freshness wrappers default to getServerNow()', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(FAST_BROWSER_NOW_MS);
    resetServerClockOffset();
    observeServerDateHeader(new Date(SERVER_NOW_MS).toUTCString(), {
      requestStartedAtMs: FAST_BROWSER_NOW_MS - 20,
      responseReceivedAtMs: FAST_BROWSER_NOW_MS,
    });
  });

  afterEach(() => {
    resetServerClockOffset();
    vi.useRealTimers();
  });

  it('keeps live availability checks fresh under +1h browser skew when nowMs is omitted', () => {
    const liveCheck = {
      id: 'avail-live',
      type: 'network-endpoint',
      name: 'status.example',
      status: 'online',
      lastSeen: SERVER_NOW_MS - 15_000,
      platformType: 'availability',
      sources: ['availability'],
      availability: {
        targetId: 'avail-live',
        protocol: 'https',
        address: 'status.example',
        port: 443,
        enabled: true,
        available: true,
        lastChecked: new Date(SERVER_NOW_MS - 15_000).toISOString(),
        pollIntervalSeconds: 30,
        evidence: { validUntil: new Date(SERVER_NOW_MS + 45_000).toISOString() },
      },
    } as Resource;

    expect(isAvailabilityCheckStale(liveCheck)).toBe(false);
    expect(summarizeStaleAvailabilityChecks([liveCheck])).toEqual([]);
    expect(getAvailabilityCheckStatusIndicator(liveCheck).label).not.toBe('Stale');
    expect(getAvailabilityCheckAttentionCue(liveCheck, null)).toBeNull();
  });

  it('anchors storage pool and physical disk stale ages to server wall time', () => {
    const observedAt = SERVER_NOW_MS - 10 * 60_000;
    const stalePool = {
      id: 'pool-1',
      name: 'tank',
      status: 'online',
      freshness: 'stale',
      freshnessObservedAt: observedAt,
      observedAt,
    } as unknown as StorageRecord;

    expect(getStoragePoolStaleAge(stalePool)).toBe('10m');
    expect(getStoragePoolStaleDetail(stalePool)).toContain('10 mins ago');
    expect(getStoragePoolStateTitle(stalePool)).toContain('10 mins ago');

    expect(
      getPhysicalDiskStaleAge({
        freshness: 'stale',
        observedAt,
      }),
    ).toBe('10m');
  });

  it('anchors Docker, Kubernetes, PMG, and Ceph stale-age helpers to server wall time', () => {
    const tenMinAgo = SERVER_NOW_MS - 10 * 60_000;
    const tenMinAgoIso = new Date(tenMinAgo).toISOString();

    expect(resolveDockerStaleAge(tenMinAgo, null)).toBe('10m');

    const staleK8s = {
      id: 'k8s-cluster-1',
      type: 'k8s-cluster',
      name: 'prod-k8s',
      status: 'degraded',
      lastSeen: tenMinAgo,
      platformType: 'kubernetes',
      sources: ['kubernetes'],
      sourceStatus: {
        kubernetes: { status: 'stale', lastSeen: tenMinAgoIso },
      },
    } as unknown as Resource;
    expect(getKubernetesSourceFreshnessNotice(staleK8s)?.age).toBe('10m');

    const stalePmg = {
      id: 'pmg-1',
      type: 'pmg',
      name: 'mail-gw',
      status: 'degraded',
      lastSeen: tenMinAgo,
      platformType: 'proxmox-pmg',
      sources: ['pmg'],
      sourceStatus: {
        pmg: { status: 'stale', lastSeen: tenMinAgoIso },
      },
    } as unknown as Resource;
    expect(getMailGatewayStaleNotice(stalePmg)?.age).toBe('10m');

    const staleCeph = {
      id: 'ceph-1',
      type: 'ceph-cluster',
      name: 'ceph-prod',
      status: 'degraded',
      lastSeen: tenMinAgo,
      platformType: 'proxmox-pve',
      sources: ['proxmox'],
      sourceStatus: {
        proxmox: { status: 'stale', lastSeen: tenMinAgoIso },
      },
    } as unknown as Resource;
    expect(getCephClusterStaleNotice(staleCeph)?.badge).toContain('10m');
    expect(getCephClusterStaleNotice(staleCeph)?.detail).toContain('10m');
  });

  it('anchors VMware and TrueNAS stale-notice helpers to server wall time', () => {
    const tenMinAgo = SERVER_NOW_MS - 10 * 60_000;
    const tenMinAgoIso = new Date(tenMinAgo).toISOString();

    const staleVmwareDs = {
      id: 'ds-1',
      type: 'datastore',
      name: 'vsan-01',
      status: 'degraded',
      lastSeen: tenMinAgo,
      platformType: 'vmware-vsphere',
      sources: ['vmware-vsphere'],
      sourceStatus: {
        'vmware-vsphere': { status: 'stale', lastSeen: tenMinAgoIso },
      },
      vmware: { accessible: false },
    } as unknown as Resource;
    expect(getVmwareStaleNotice(staleVmwareDs)?.age).toBe('10m');
    expect(getVmwareDatastoreIssue(staleVmwareDs)?.staleDetail).toContain('10m');

    const staleVmwareNet = {
      id: 'net-1',
      type: 'network',
      name: 'vlan-10',
      status: 'offline',
      lastSeen: tenMinAgo,
      platformType: 'vmware-vsphere',
      sources: ['vmware-vsphere'],
      sourceStatus: {
        'vmware-vsphere': { status: 'stale', lastSeen: tenMinAgoIso },
      },
      vmware: {},
    } as unknown as Resource;
    expect(getVmwareNetworkIssue(staleVmwareNet)?.staleDetail).toContain('10m');

    const sections = buildVMwareDetailSections('datastore', staleVmwareDs.vmware, staleVmwareDs);
    expect(JSON.stringify(sections)).toContain('10m');

    const staleTrueNAS = {
      id: 'tn-1',
      type: 'host',
      name: 'truenas-01',
      displayName: 'truenas-01',
      status: 'degraded',
      lastSeen: tenMinAgo,
      platformType: 'truenas',
      platformId: 'tn-conn-1',
      sources: ['truenas'],
      sourceStatus: {
        truenas: { status: 'stale', lastSeen: tenMinAgoIso },
      },
      truenas: { hostname: 'truenas-01' },
    } as unknown as Resource;
    expect(getTrueNASStaleNotice(staleTrueNAS)?.age).toBe('10m');

    const point = {
      id: 'rp-1',
      provider: 'truenas',
      providerScope: 'tn-conn-1',
      details: { connectionId: 'tn-conn-1' },
    } as unknown as RecoveryPoint;
    expect(getTrueNASProtectionStaleNotice(point, [staleTrueNAS])?.age).toBe('10m');
  });

  it('evaluates Infrastructure Map certificate expiry against server wall time instead of skewed Date.now()', () => {
    // Certificate expires 30m after SERVER_NOW_MS: valid under server time (expiring soon),
    // whereas raw +1h Date.now() would falsely classify it as Cert expired.
    const endpoint = {
      id: 'ep-cert',
      type: 'network-endpoint',
      name: 'tls.example',
      status: 'online',
      lastSeen: SERVER_NOW_MS - 10_000,
      platformType: 'availability',
      sources: ['availability'],
      availability: {
        targetId: 'ep-cert',
        protocol: 'https',
        address: 'tls.example',
        port: 443,
        enabled: true,
        available: true,
        certificateMonitoring: true,
        certificateExpiryWarningDays: 30,
        certificate: {
          trustStatus: 'valid',
          notAfter: new Date(SERVER_NOW_MS + 30 * 60_000).toISOString(),
        },
      },
    } as unknown as Resource;

    const model = buildInfrastructureMapModel([endpoint]);
    const allItems = model.blocks
      .flatMap((block) => (block.kind === 'group' ? block.group.hosts : [block.host]))
      .flatMap((host) => host.sections)
      .flatMap((section) => section.items);
    const item = allItems.find((entry) => entry.id === 'ep-cert');
    expect(item?.certWarning).toBe('Cert expiring soon');
  });
});
