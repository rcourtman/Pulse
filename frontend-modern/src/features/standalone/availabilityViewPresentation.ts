import type { Resource, ResourceAvailabilityMeta } from '@/types/resource';
import {
  getResourceStaleness,
  hasUnrelatedImpairedSourceFor,
} from '@/features/platformPage/resourceStaleness';
import {
  getSourceLastReadingMs,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import {
  PROBE_AGENT_STALE_LABEL,
  getProbeSourceChipLabel,
  isProbeAgentStaleStatus,
  type ProbeAgentOption,
} from '@/utils/availabilityProbeAgents';
import {
  getAvailabilityProbeEndpointLabel,
  getAvailabilityProbePresentation,
  type AvailabilityProbePresentation,
} from '@/utils/availabilityProbePresentation';
import type { StatusIndicator } from '@/utils/status';
import { asTrimmedString } from '@/utils/stringUtils';

export type AvailabilityCheckAttentionCueKind =
  'stale' | 'freshness-unknown' | 'identity-unresolved';

export interface AvailabilityCheckAttentionCue {
  kind: AvailabilityCheckAttentionCueKind;
  label: string;
  title: string;
}

const AVAILABILITY_ATTENTION_TONE_CLASS = 'text-amber-700 dark:text-amber-300';
const MIN_VALID_TIMESTAMP_MS = Date.UTC(2000, 0, 1);

const availabilityFor = (resource: Resource): ResourceAvailabilityMeta | undefined =>
  resource.availability ??
  (resource.platformData?.availability as ResourceAvailabilityMeta | undefined);

const parseValidTimestampMs = (value: unknown): number | null => {
  if (typeof value === 'number') {
    return Number.isFinite(value) && value >= MIN_VALID_TIMESTAMP_MS ? value : null;
  }
  if (typeof value === 'string' && value.trim()) {
    const ms = Date.parse(value);
    return Number.isFinite(ms) && ms >= MIN_VALID_TIMESTAMP_MS ? ms : null;
  }
  return null;
};

/**
 * Last check timestamp reported by the availability probe itself, ignoring the
 * resource's overall lastSeen so a linked host agent cannot mask a quiet probe.
 */
export const getAvailabilityCheckLastReadingMs = (resource: Resource): number | null => {
  const availability = availabilityFor(resource);
  return (
    parseValidTimestampMs(availability?.lastChecked) ??
    getSourceLastReadingMs(resource, 'availability')
  );
};

/**
 * True when an enabled availability check has stopped receiving fresh probe
 * observations (past its validity window / 2x poll interval, remote probe agent
 * silent, or explicit backend availability staleness).
 */
export const isAvailabilityCheckStale = (
  resource: Resource,
  nowMs = Date.now(),
  probe?: AvailabilityProbePresentation | null,
): boolean => {
  const availability = availabilityFor(resource);
  if (!availability || availability.enabled === false) return false;
  if (
    isProbeAgentStaleStatus({
      outcome: availability.probeOutcome,
      lastError: availability.lastError,
    })
  ) {
    return true;
  }
  const resolvedProbe =
    probe !== undefined ? probe : getAvailabilityProbePresentation(resource, new Date(nowMs));
  if (resolvedProbe?.freshnessLabel === 'stale') return true;
  if (resolvedProbe?.freshnessLabel === 'fresh') return false;
  return (
    getResourceStaleness(resource) !== null &&
    !hasUnrelatedImpairedSourceFor(resource, 'availability', { countSourceErrors: true })
  );
};

const formatStaleCheckName = (
  resource: Resource,
  availability: ResourceAvailabilityMeta | undefined,
  probeAgentOptions: readonly ProbeAgentOption[],
  needsEndpointQualifier: boolean,
): string => {
  const baseName =
    asTrimmedString(resource.name) || asTrimmedString(resource.displayName) || resource.id;
  const qualifiers: string[] = [];
  if (needsEndpointQualifier) {
    const endpoint = getAvailabilityProbeEndpointLabel(availability);
    if (endpoint && endpoint.toLowerCase() !== baseName.toLowerCase()) {
      qualifiers.push(endpoint);
    }
  }
  if ((availability?.locations?.length ?? 0) > 1) {
    const expected = availability?.expectedLocations ?? availability?.locations?.length ?? 0;
    const reporting = availability?.reportingLocations ?? 0;
    if (expected > 0 && reporting < expected) {
      qualifiers.push(`${reporting}/${expected} locations`);
    }
  } else {
    const probeSource = getProbeSourceChipLabel(probeAgentOptions, availability?.probeAgentId);
    if (probeSource) qualifiers.push(probeSource);
  }
  return qualifiers.length > 0 ? `${baseName} (${qualifiers.join(', ')})` : baseName;
};

/**
 * Summarize stale availability checks for the page-level banner, ordered
 * longest silence first (matching staleSourceSummary across other platforms),
 * with remote probe-agent and partial multi-location attribution preserved.
 */
export const summarizeStaleAvailabilityChecks = (
  resources: readonly Resource[],
  nowMs = Date.now(),
  probeAgentOptions: readonly ProbeAgentOption[] = [],
): StaleSourceItem[] => {
  const staleResources = resources.filter((resource) => isAvailabilityCheckStale(resource, nowMs));
  if (staleResources.length === 0) return [];

  const baseNameCounts = new Map<string, number>();
  for (const resource of staleResources) {
    const key = (
      asTrimmedString(resource.name) ||
      asTrimmedString(resource.displayName) ||
      resource.id
    ).toLowerCase();
    baseNameCounts.set(key, (baseNameCounts.get(key) ?? 0) + 1);
  }

  return staleResources
    .map((resource) => {
      const availability = availabilityFor(resource);
      const key = (
        asTrimmedString(resource.name) ||
        asTrimmedString(resource.displayName) ||
        resource.id
      ).toLowerCase();
      return {
        id: resource.id,
        name: formatStaleCheckName(
          resource,
          availability,
          probeAgentOptions,
          (baseNameCounts.get(key) ?? 0) > 1,
        ),
        lastReadingMs: getAvailabilityCheckLastReadingMs(resource),
        reportedAge: getResourceStaleness(resource)?.age ?? null,
      };
    })
    .sort((left, right) => {
      if (left.lastReadingMs === right.lastReadingMs) return left.name.localeCompare(right.name);
      if (left.lastReadingMs === null) return 1;
      if (right.lastReadingMs === null) return -1;
      return left.lastReadingMs - right.lastReadingMs;
    });
};

/**
 * Visible explanation for non-obvious availability warning states (stale
 * readings, unknown freshness on a prior result, or unresolved/ambiguous
 * resource correlation) so rows and Fleet tiles never rely on a hover-only dot
 * while keeping the last measured latency or failure intact.
 */
export const getAvailabilityCheckAttentionCue = (
  resource: Resource,
  probe: AvailabilityProbePresentation | null,
): AvailabilityCheckAttentionCue | null => {
  const availability = availabilityFor(resource);
  if (!availability || !probe) return null;

  if (
    isProbeAgentStaleStatus({
      outcome: availability.probeOutcome,
      lastError: availability.lastError,
    })
  ) {
    return {
      kind: 'stale',
      label: PROBE_AGENT_STALE_LABEL,
      title: probe.detailLabel,
    };
  }

  if (probe.freshnessLabel === 'stale') {
    return {
      kind: 'stale',
      label: 'Stale',
      title: probe.detailLabel,
    };
  }

  if (probe.freshnessLabel === 'freshness unknown' && Boolean(availability.lastChecked)) {
    return {
      kind: 'freshness-unknown',
      label: 'Freshness unknown',
      title: probe.detailLabel,
    };
  }

  if (availability.correlationState === 'ambiguous') {
    return {
      kind: 'identity-unresolved',
      label: 'Ambiguous match',
      title: probe.correlationLabel ?? probe.detailLabel,
    };
  }

  if (availability.correlationState === 'unresolved') {
    return {
      kind: 'identity-unresolved',
      label: 'Identity unresolved',
      title: probe.correlationLabel ?? probe.detailLabel,
    };
  }

  return null;
};

/**
 * Prevent contradictory emerald-green result text next to an amber warning dot
 * when a prior measurement exists without a poll interval or validity window.
 */
export const getAvailabilityCheckResultToneClassName = (
  probe: AvailabilityProbePresentation | null,
  indicator: StatusIndicator,
  availability: ResourceAvailabilityMeta | undefined,
  fallback = '',
): string => {
  if (!probe) return fallback;
  if (
    probe.freshnessLabel === 'freshness unknown' &&
    Boolean(availability?.lastChecked) &&
    indicator.variant === 'warning' &&
    probe.toneClassName.includes('emerald')
  ) {
    return AVAILABILITY_ATTENTION_TONE_CLASS;
  }
  return probe.toneClassName || fallback;
};

export const getAvailabilityProbeSourceLabel = (
  availability: ResourceAvailabilityMeta | undefined,
  probeAgentOptions: readonly ProbeAgentOption[] = [],
): string | undefined => {
  if ((availability?.locations?.length ?? 0) > 1) {
    return `${availability?.reportingLocations ?? 0}/${availability?.expectedLocations ?? availability?.locations?.length ?? 0} locations reporting`;
  }
  return getProbeSourceChipLabel(probeAgentOptions, availability?.probeAgentId) ?? undefined;
};
