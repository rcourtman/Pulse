import { createMemo } from 'solid-js';
import { formatSpeed } from '@/utils/format';
import type { IOEmphasis } from './guestRowModel';

const KIB = 1024;
const MIB = 1024 ** 2;

type WorkloadIORateBand = 'below-1k' | 'from-1k' | 'from-1m' | 'from-10m';

// Rate bands describe how busy one direction is, never pressure or an alert
// threshold. Boundaries use formatSpeed's 1024-based units so a value shown as
// "1.00 MB/s" is always in the 1 MB/s band. Each direction is judged alone,
// including 0 B/s (< 1 KB/s) so a quiet direction never inherits its partner's
// outlier weight.
export function getWorkloadIORateBand(value: number): WorkloadIORateBand | null {
  if (!Number.isFinite(value) || value < 0) return null;
  if (value >= 10 * MIB) return 'from-10m';
  if (value >= MIB) return 'from-1m';
  if (value >= KIB) return 'from-1k';
  return 'below-1k';
}

// High-contrast non-alert hues (teal for >= 1 MB/s, indigo for >= 10 MB/s)
// paired with escalating font weight so the two high bands are unmistakable
// from each other, from the emerald/orange and blue/amber direction glyphs,
// and without colour vision.
export const WORKLOAD_IO_RATE_BAND_CLASS: Record<WorkloadIORateBand, string> = {
  'below-1k': 'text-muted',
  'from-1k': 'text-base-content',
  'from-1m': 'text-teal-700 dark:text-teal-300 font-semibold',
  'from-10m': 'text-indigo-700 dark:text-indigo-300 font-bold',
};

export function WorkloadIORateValue(props: {
  value: number;
  peerValue?: number;
  relativeEmphasis: IOEmphasis;
  colorByRate?: boolean;
  stale?: boolean;
  /** Names the measurer in the tooltip when it is not the row's platform. */
  sourceNote?: string;
}) {
  // A stale reading keeps its last value and the row's stale cue; it is not
  // current activity, so it keeps the default outlier presentation.
  const band = createMemo(() =>
    props.colorByRate && !props.stale ? getWorkloadIORateBand(props.value) : null,
  );
  const peer = () =>
    typeof props.peerValue === 'number' && Number.isFinite(props.peerValue) ? props.peerValue : 0;
  const isDominantDirection = () => props.value > 0 && props.value >= peer();

  const className = createMemo(() => {
    const current = band();
    if (!current) return props.relativeEmphasis.className;
    // In a quiet cluster (both directions under 1 MB/s), keep top-outlier
    // weight on the busy direction while leaving < 1 KB/s (and 0 B/s) muted.
    if (
      current === 'from-1k' &&
      props.relativeEmphasis.showOutlierHint &&
      isDominantDirection() &&
      peer() < MIB
    ) {
      return props.relativeEmphasis.className;
    }
    return WORKLOAD_IO_RATE_BAND_CLASS[current];
  });

  const title = () => {
    const parts = [formatSpeed(props.value)];
    const showOutlier =
      props.relativeEmphasis.showOutlierHint &&
      (!props.colorByRate || props.stale || isDominantDirection());
    if (showOutlier) parts.push('(Top outlier)');
    if (props.sourceNote) parts.push(`(${props.sourceNote})`);
    if (props.colorByRate && props.stale) parts.push('(Stale reading, not coloured by rate)');
    return parts.join(' ');
  };

  return (
    <span
      class={`block min-w-0 overflow-hidden text-ellipsis whitespace-nowrap ${className()}`}
      data-io-band={band() ?? undefined}
      title={title()}
    >
      {formatSpeed(props.value)}
    </span>
  );
}
