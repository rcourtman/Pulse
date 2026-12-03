import type { Resource, ResourceAvailabilityMeta } from '@/types/resource';
import { getProbeSourceChipLabel, type ProbeAgentOption } from '@/utils/availabilityProbeAgents';
import type { AvailabilityProbePresentation } from '@/utils/availabilityProbePresentation';
import type { StatusIndicator } from '@/utils/status';

export type AvailabilityCheckAttentionCueKind =
  'stale' | 'freshness-unknown' | 'identity-unresolved';

export interface AvailabilityCheckAttentionCue {
  kind: AvailabilityCheckAttentionCueKind;
  label: string;
  title: string;
}

const AVAILABILITY_ATTENTION_TONE_CLASS = 'text-amber-700 dark:text-amber-300';

const availabilityFor = (resource: Resource): ResourceAvailabilityMeta | undefined =>
  resource.availability ??
  (resource.platformData?.availability as ResourceAvailabilityMeta | undefined);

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
