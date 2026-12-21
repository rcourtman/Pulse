import type { Resource } from '@/types/resource';
import { normalizeSourcePlatformKey } from '@/utils/sourcePlatforms';
import { asTrimmedString } from '@/utils/stringUtils';

type ResourceSourceHealth = 'connected' | 'impaired' | 'unknown';

type SourceStatusEntry = {
  status?: unknown;
  lastSeen?: unknown;
  error?: unknown;
};

const CONNECTED_SOURCE_STATUSES = new Set(['online', 'running', 'healthy', 'connected', 'ok']);
const QUIET_SOURCE_STATUSES = new Set(['pending', 'unknown']);

export interface UnrelatedImpairedSourceOptions {
  // Also treat an unrelated source that carries an error as impaired, even
  // when its delivery status still reads as connected or quiet.
  countSourceErrors?: boolean;
}

const asRecord = (value: unknown): Record<string, unknown> | undefined =>
  value && typeof value === 'object' ? (value as Record<string, unknown>) : undefined;

const normalizeStatus = (value: unknown): string =>
  typeof value === 'string' ? value.trim().toLowerCase() : '';

const findSourceStatusEntry = (
  sourceStatus: Record<string, unknown> | undefined,
  normalizedSource: string,
): SourceStatusEntry | undefined => {
  if (!sourceStatus) return undefined;

  for (const [key, value] of Object.entries(sourceStatus)) {
    const normalizedKey = normalizeSourcePlatformKey(key) || key.trim().toLowerCase();
    if (normalizedKey !== normalizedSource) continue;
    return asRecord(value) as SourceStatusEntry | undefined;
  }

  return undefined;
};

export const getResourceSourceStatus = (
  resource: Resource,
  source: string,
): SourceStatusEntry | undefined => {
  const normalizedSource = normalizeSourcePlatformKey(source) || source.trim().toLowerCase();
  if (!normalizedSource) return undefined;

  // Prefer the top-level sourceStatus written by live WebSocket and REST
  // adaptation, falling back to platformData.sourceStatus for older fixtures.
  return (
    findSourceStatusEntry(asRecord(resource.sourceStatus), normalizedSource) ??
    findSourceStatusEntry(asRecord(resource.platformData?.sourceStatus), normalizedSource)
  );
};

export const getResourceSourceHealth = (
  resource: Resource,
  source: string,
): ResourceSourceHealth => {
  const status = getResourceSourceStatus(resource, source);
  if (!status) return 'unknown';

  const normalized = normalizeStatus(status.status);
  if (CONNECTED_SOURCE_STATUSES.has(normalized)) return 'connected';
  return 'impaired';
};

export const hasImpairedResourceSource = (resource: Resource, source: string): boolean =>
  getResourceSourceHealth(resource, source) === 'impaired';

// The single rule every page uses to decide whether backend health staleness
// may belong to a source other than the one a notice is about. Keys and the
// target are compared after alias normalization, so `pmg`, `proxmox-pmg`,
// `proxmox`, `pve` and `proxmox-pve` all name their own source and never
// count as unrelated. Quiet pending/unknown entries never count.
export const hasUnrelatedImpairedSourceFor = (
  resource: Resource,
  targetSource: string,
  options: UnrelatedImpairedSourceOptions = {},
): boolean => {
  const normalizedTarget =
    normalizeSourcePlatformKey(targetSource) || targetSource.trim().toLowerCase();
  const checkMap = (sourceStatus: Record<string, unknown> | undefined): boolean => {
    if (!sourceStatus) return false;
    for (const [key, value] of Object.entries(sourceStatus)) {
      const normalizedKey = normalizeSourcePlatformKey(key) || key.trim().toLowerCase();
      if (normalizedKey === normalizedTarget) continue;
      if (!value || typeof value !== 'object') continue;
      const entry = value as { status?: unknown; error?: unknown };
      if (options.countSourceErrors && asTrimmedString(entry.error)) return true;
      const status = typeof entry.status === 'string' ? entry.status.trim().toLowerCase() : '';
      if (status && !CONNECTED_SOURCE_STATUSES.has(status) && !QUIET_SOURCE_STATUSES.has(status)) {
        return true;
      }
    }
    return false;
  };
  return (
    checkMap(resource.sourceStatus as Record<string, unknown> | undefined) ||
    checkMap(
      (resource.platformData?.sourceStatus as Record<string, unknown> | undefined) ?? undefined,
    )
  );
};
