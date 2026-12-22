import {
  getResourceStaleness,
  resolveResourceStaleAge,
} from '@/features/platformPage/resourceStaleness';
import type { Resource, ResourceVMwareMeta } from '@/types/resource';
import { getServerNow } from '@/utils/relativeTimeClock';
import {
  getResourceSourceStatus,
  hasUnrelatedImpairedSourceFor,
} from '@/utils/resourceSourceHealth';
import { asTrimmedString } from '@/utils/stringUtils';
import { buildProviderStaleNotice, type ProviderStaleNotice } from '@/utils/truenasDatasetState';

const CONNECTED_VMWARE_SOURCE_STATUSES = new Set([
  'online',
  'running',
  'healthy',
  'connected',
  'ok',
]);
const QUIET_VMWARE_SOURCE_STATUSES = new Set(['pending', 'unknown']);
const ERROR_VMWARE_SOURCE_STATUSES = new Set(['error', 'failed', 'unauthorized']);

const normalizeStatusToken = (value: unknown): string =>
  typeof value === 'string' ? value.trim().toLowerCase() : '';

export const formatVmwareClusterServices = (meta: ResourceVMwareMeta | undefined): string => {
  const parts: string[] = [];
  if (meta?.clusterHaEnabled !== undefined) {
    parts.push(`HA ${meta.clusterHaEnabled ? 'enabled' : 'disabled'}`);
  }
  if (meta?.clusterDrsEnabled !== undefined) {
    parts.push(`DRS ${meta.clusterDrsEnabled ? 'enabled' : 'disabled'}`);
  }
  return parts.join(' · ');
};

export type VmwareStaleNoticeKind = 'stale' | 'error' | 'degraded';

export type VmwareStaleNotice = ProviderStaleNotice & {
  kind: VmwareStaleNoticeKind;
  age?: string;
  lastReadingMs?: number;
};

// Prefer top-level sourceStatus written by live WebSocket and REST adaptation,
// falling back to platformData.sourceStatus for older fixtures so live recovery
// clears a stale REST copy without waiting for a reload. Pending or unknown
// sightings without an error are not evidence that readings aged out, while
// backend telemetry staleness (health.verdict === 'stale' / telemetry_stale)
// qualifies vSphere rows when no unrelated source explains it.
export const getVmwareStaleNotice = (
  resource: Resource,
  nowMs = getServerNow(),
): VmwareStaleNotice | null => {
  const entry =
    resource.sourceStatus?.vmware ??
    resource.sourceStatus?.['vmware-vsphere'] ??
    getResourceSourceStatus(resource, 'vmware-vsphere');
  const healthStale = getResourceStaleness(resource);
  const reportedAge = healthStale?.age ?? null;
  const hasUnrelatedImpaired = hasUnrelatedImpairedSourceFor(resource, 'vmware-vsphere', {
    countSourceErrors: true,
  });

  if (entry) {
    const status = normalizeStatusToken(entry.status);
    if (CONNECTED_VMWARE_SOURCE_STATUSES.has(status)) return null;
    const error = asTrimmedString(entry.error);
    if (QUIET_VMWARE_SOURCE_STATUSES.has(status) && !error) return null;
    if (status || error) {
      // An explicit vCenter error on an unestablished (pending/unknown/empty)
      // status is an active collection error, never quiet or merely degraded.
      const isUnestablishedError =
        Boolean(error) && (!status || QUIET_VMWARE_SOURCE_STATUSES.has(status));
      const isCollectionError = ERROR_VMWARE_SOURCE_STATUSES.has(status) || isUnestablishedError;
      const notice = buildProviderStaleNotice(
        isUnestablishedError ? { ...entry, status: 'error' } : entry,
        'vCenter',
      );
      if (notice) {
        // Never borrow an unrelated impaired source's aggregate telemetry_stale
        // age onto a vCenter notice that has no valid lastSeen of its own.
        const safeReportedAge = hasUnrelatedImpaired ? null : reportedAge;
        const { age, lastReadingMs } = resolveResourceStaleAge(
          entry.lastSeen,
          safeReportedAge,
          nowMs,
        );
        const detail =
          age && !notice.detail.includes(age)
            ? `${notice.detail} (last report ${age} ago)`
            : notice.detail;
        const kind: VmwareStaleNoticeKind = isCollectionError
          ? 'error'
          : status === 'stale'
            ? 'stale'
            : 'degraded';
        return {
          ...notice,
          detail,
          kind,
          ...(age ? { age } : {}),
          ...(lastReadingMs !== null ? { lastReadingMs } : {}),
        };
      }
    }
  }

  if (!healthStale || hasUnrelatedImpaired) return null;
  const { age } = resolveResourceStaleAge(undefined, reportedAge, nowMs);
  return {
    badge: 'Stale data',
    detail: age
      ? `No vCenter report for ${age} — showing the last values received`
      : 'vCenter has not updated this recently',
    kind: 'stale',
    ...(age ? { age } : {}),
  };
};

export const isVmwareHealthStale = (resource: Resource): boolean =>
  getVmwareStaleNotice(resource)?.kind === 'stale';

export const isVmwareSourceImpaired = (resource: Resource): boolean =>
  getVmwareStaleNotice(resource) !== null;
