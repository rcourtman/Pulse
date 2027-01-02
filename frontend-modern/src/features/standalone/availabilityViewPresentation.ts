import type { Resource, ResourceAvailabilityMeta } from '@/types/resource';
import { getServerNow } from '@/utils/relativeTimeClock';
import {
  getResourceStaleness,
  hasUnrelatedImpairedSourceFor,
} from '@/features/platformPage/resourceStaleness';
import {
  compareStaleSourceItems,
  getSourceLastReadingMs,
  resolveStaleSourceAge,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import {
  PROBE_AGENT_STALE_ERROR,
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
import { formatRelativeTime } from '@/utils/format';
import { getResourceSourceStatus } from '@/utils/resourceSourceHealth';
import { compareNatural } from '@/utils/naturalCompare';
import type { StatusIndicator } from '@/utils/status';
import { asTrimmedString } from '@/utils/stringUtils';
import {
  buildStandalonePostureSummary,
  getStandaloneResourceStatusIndicator,
} from './standalonePageModel';
import { parseStandaloneTimestampMs } from './standaloneStaleness';

type AvailabilityCheckAttentionCueKind = 'stale' | 'freshness-unknown' | 'identity-unresolved';

export interface AvailabilityCheckAttentionCue {
  kind: AvailabilityCheckAttentionCueKind;
  label: string;
  /** Live-ticking compact silence age (e.g. "25m") when stale. */
  age?: string | null;
  /** Static lead sentence for role="status" drawer notices. */
  drawerLead?: string;
  /** Ticking detail text rendered inside aria-live="off" in open check drawers. */
  drawerDetail?: string;
  title: string;
}

export const formatAvailabilityAttentionCueLabel = (cue: AvailabilityCheckAttentionCue): string =>
  cue.age ? `${cue.label} · ${cue.age}` : cue.label;

const AVAILABILITY_ATTENTION_TONE_CLASS = 'text-amber-700 dark:text-amber-300';

export const availabilityFor = (resource: Resource): ResourceAvailabilityMeta | undefined =>
  resource.availability ??
  (resource.platformData?.availability as ResourceAvailabilityMeta | undefined);

/**
 * Last check timestamp reported by the availability probe itself, ignoring the
 * resource's overall lastSeen so a linked host agent cannot mask a quiet probe.
 */
export const getAvailabilityCheckLastReadingMs = (resource: Resource): number | null => {
  const availability = availabilityFor(resource);
  return (
    parseStandaloneTimestampMs(availability?.lastChecked) ??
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
  nowMs = getServerNow(),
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

const checkDisplayName = (resource: Resource): string =>
  asTrimmedString(resource.name) || asTrimmedString(resource.displayName) || resource.id;

const formatStaleCheckName = (
  resource: Resource,
  availability: ResourceAvailabilityMeta | undefined,
  probeAgentOptions: readonly ProbeAgentOption[],
  needsEndpointQualifier: boolean,
): string => {
  const baseName = checkDisplayName(resource);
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
  nowMs = getServerNow(),
  probeAgentOptions: readonly ProbeAgentOption[] = [],
): StaleSourceItem[] => {
  const staleResources = resources.filter((resource) => isAvailabilityCheckStale(resource, nowMs));
  if (staleResources.length === 0) return [];

  const baseNameCounts = new Map<string, number>();
  for (const resource of staleResources) {
    const key = checkDisplayName(resource).toLowerCase();
    baseNameCounts.set(key, (baseNameCounts.get(key) ?? 0) + 1);
  }

  return staleResources
    .map((resource) => {
      const availability = availabilityFor(resource);
      const key = checkDisplayName(resource).toLowerCase();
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
    .sort((left, right) => compareStaleSourceItems(left, right, nowMs));
};

/**
 * Status dot and health bucket for an availability check, keeping explicit
 * offline/down states distinct while elevating silent remote probe agents and
 * backend-stale checks out of Healthy so rows, tiles, and filters match the
 * page-level stale banner.
 */
export const getAvailabilityCheckStatusIndicator = (
  resource: Resource,
  nowMs = getServerNow(),
  probe?: AvailabilityProbePresentation | null,
): StatusIndicator => {
  const base = getStandaloneResourceStatusIndicator(resource, nowMs);
  if (base.variant === 'danger') return base;
  if (isAvailabilityCheckStale(resource, nowMs, probe)) {
    return { variant: 'warning', label: 'Stale' };
  }
  return base;
};

const buildAvailabilityStaleCueFields = (
  resource: Resource,
  availability: ResourceAvailabilityMeta,
  nowMs: number,
  isProbeAgentStale: boolean,
) => {
  const lastReadingMs = getAvailabilityCheckLastReadingMs(resource);
  const age = resolveStaleSourceAge(
    lastReadingMs,
    getResourceStaleness(resource)?.age ?? null,
    nowMs,
  );
  const rawError =
    asTrimmedString(getResourceSourceStatus(resource, 'availability')?.error) ??
    asTrimmedString(availability.lastError);
  const error = rawError && rawError !== PROBE_AGENT_STALE_ERROR ? rawError : undefined;
  const rel =
    lastReadingMs !== null
      ? formatRelativeTime(lastReadingMs, { compact: true, emptyText: '', now: nowMs })
      : '';
  const lastReport = rel
    ? `Last check ${rel}.`
    : age
      ? `No check reading for ${age}.`
      : 'No check time reported.';
  const drawerLead = isProbeAgentStale ? `${PROBE_AGENT_STALE_LABEL}.` : 'Readings are stale.';
  const drawerDetail = `${lastReport} Showing last known result.${error ? ` Last error: ${error}.` : ''}`;
  return {
    ...(age ? { age } : {}),
    drawerLead,
    drawerDetail,
    title: `${drawerLead} ${drawerDetail}`,
  };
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
  nowMs = getServerNow(),
): AvailabilityCheckAttentionCue | null => {
  const availability = availabilityFor(resource);
  // A paused check says so as its result, and a new one has nothing to be stale.
  if (!availability || availability.enabled === false) return null;

  if (
    isProbeAgentStaleStatus({
      outcome: availability.probeOutcome,
      lastError: availability.lastError,
    })
  ) {
    return {
      kind: 'stale',
      label: PROBE_AGENT_STALE_LABEL,
      ...buildAvailabilityStaleCueFields(resource, availability, nowMs, true),
    };
  }

  if (probe?.freshnessLabel === 'stale' || isAvailabilityCheckStale(resource, nowMs, probe)) {
    return {
      kind: 'stale',
      label: 'Stale',
      ...buildAvailabilityStaleCueFields(resource, availability, nowMs, false),
    };
  }

  if (!probe) return null;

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
 * when a prior measurement is stale or lacks a poll interval or validity window.
 */
export const getAvailabilityCheckResultToneClassName = (
  probe: AvailabilityProbePresentation | null,
  indicator: StatusIndicator,
  availability: ResourceAvailabilityMeta | undefined,
  fallback = '',
  isStale = false,
): string => {
  if (!probe) return fallback;
  if (
    (isStale ||
      (probe.freshnessLabel === 'freshness unknown' && Boolean(availability?.lastChecked))) &&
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

/**
 * The one group a check is shown under: the name its owner gave it, or else
 * the first tag of the workload it is attached to. One group per check keeps
 * the counts true and an outage from reading as several.
 */
export const getAvailabilityCheckGroupLabel = (resource: Resource): string => {
  const availability = availabilityFor(resource);
  return (
    asTrimmedString(availability?.group) ??
    availability?.linkedTags?.map(asTrimmedString).find(Boolean) ??
    ''
  );
};

export interface AvailabilityCheckGroupHeading {
  label: string;
  count: number;
  /** The group's worst state, for its dot. */
  variant: StatusIndicator['variant'];
  /** What needs attention in it, in the page summary's words. */
  summary: string;
}

export interface AvailabilityCheckGroup {
  id: string;
  heading: AvailabilityCheckGroupHeading;
  checks: Resource[];
}

/**
 * Splits checks into groups, keeping the order they arrive in within each.
 * Groups with a problem lead, as checks with one do, then groups go by name.
 * Checks without a group come last among their equals.
 */
export const groupAvailabilityChecks = (
  checks: readonly Resource[],
  nowMs: number,
  leadingCheckId?: string,
): AvailabilityCheckGroup[] => {
  const groups = new Map<string, Resource[]>();
  for (const check of checks) {
    // Proxmox stores tags in lower case, so "Media" and "media" are one group.
    const key = getAvailabilityCheckGroupLabel(check).toLowerCase();
    const members = groups.get(key);
    if (members) members.push(check);
    else groups.set(key, [check]);
  }

  return [...groups]
    .map(([key, members]) => {
      const counts = buildStandalonePostureSummary(members, nowMs);
      // A typed name keeps its spelling over a tag's.
      const typed = members.filter((check) => asTrimmedString(availabilityFor(check)?.group));
      const label = (typed.length > 0 ? typed : members)
        .map(getAvailabilityCheckGroupLabel)
        .sort()[0];
      const variant: StatusIndicator['variant'] =
        counts.critical > 0
          ? 'danger'
          : counts.warning > 0
            ? 'warning'
            : counts.unknown > 0 || counts.normal === 0
              ? 'muted'
              : 'success';
      const summary =
        [
          counts.critical > 0 && `${counts.critical} offline`,
          counts.warning > 0 &&
            `${counts.warning} ${counts.warning === 1 ? 'needs' : 'need'} attention`,
          counts.unknown > 0 && `${counts.unknown} unknown`,
          counts.paused && `${counts.paused} paused`,
        ]
          .filter(Boolean)
          .join(' · ') || 'All healthy';
      return {
        group: {
          id: `availability-group:${key}`,
          heading: { label: label || 'Ungrouped', count: members.length, variant, summary },
          checks: members,
        },
        leads: members.some((check) => check.id === leadingCheckId),
        rank: counts.critical > 0 ? 0 : counts.warning > 0 ? 1 : 2,
        ungrouped: key === '',
      };
    })
    .sort(
      (left, right) =>
        Number(right.leads) - Number(left.leads) ||
        left.rank - right.rank ||
        Number(left.ungrouped) - Number(right.ungrouped) ||
        compareNatural(left.group.heading.label, right.group.heading.label),
    )
    .map(({ group }) => group);
};
