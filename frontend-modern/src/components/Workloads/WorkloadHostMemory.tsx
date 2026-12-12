import { createContext, Show, type Accessor } from 'solid-js';
import { getMetricColorRgba, type MetricDisplayThresholds } from '@/utils/metricThresholds';
import { formatBytes } from '@/utils/format';

export interface HostMemoryShare {
  bytes: number;
  capacity: number;
  warning?: string;
  // Severity follows the guest's own limit, independent of the length on the host scale.
  guestPercent?: number;
}

export interface WorkloadHostMemory {
  shares: Accessor<ReadonlyMap<string, HostMemoryShare>>;
  width: Accessor<number | undefined | null>;
  highlighted: Accessor<string | null>;
  highlight: (id: string | null) => void;
}

// A host measurement has its own provenance. Never replace guest telemetry
// in the shared workload object, history, alerts or the guest drawer.
export const WorkloadHostMemoryContext = createContext<WorkloadHostMemory>();

export function HostShareBar(props: {
  share?: HostMemoryShare;
  thresholds?: MetricDisplayThresholds | null;
}) {
  return (
    <Show
      when={props.share}
      fallback={
        <span
          class="block text-center text-muted"
          title="Host reading unavailable"
          aria-label="Host reading unavailable"
        >
          -
        </span>
      }
    >
      {(reading) => {
        const percent = () => (reading().bytes / reading().capacity) * 100;
        const value = () => formatBytes(reading().bytes, reading().bytes >= 1024 ** 3 ? 1 : 0);
        const label = () =>
          [
            value() + ' of ' + formatBytes(reading().capacity) + ' host RAM',
            reading().guestPercent !== undefined
              ? Math.round(reading().guestPercent!) + '% of guest RAM'
              : undefined,
            reading().warning,
          ]
            .filter(Boolean)
            .join(' · ');
        return (
          <div
            role="img"
            data-host-share={reading().bytes}
            aria-label={label()}
            title={label()}
            class="relative flex h-4 w-full items-center justify-center overflow-hidden rounded-sm bg-surface-hover text-[10px] font-semibold tabular-nums [container-type:inline-size]"
          >
            <span
              aria-hidden="true"
              class="absolute inset-y-0 left-0 bg-slate-400/50"
              style={{
                width: percent() + '%',
                'background-color':
                  reading().guestPercent === undefined
                    ? undefined
                    : getMetricColorRgba(reading().guestPercent!, 'memory', props.thresholds),
              }}
            />
            <span class="relative whitespace-nowrap">
              {percent() > 0 && percent() < 1 ? '<1' : Math.round(percent())}%
              <span class="hidden @min-[90px]:inline"> · {value()}</span>
            </span>
          </div>
        );
      }}
    </Show>
  );
}

// Keep both tracks on the same horizontal axis. Redistribute each side
// using its normal column weights, including when inventory columns disappear.
// Custom layouts and manually resized columns keep their own sizing.
export function memoryComparisonWidths<T extends string>(
  width: number | null | undefined,
  ids: readonly T[],
  column: (id: T) => string | number | undefined,
) {
  const at = ids.indexOf('memory' as T);
  if (!width || width < 640 || at <= 0 || at === ids.length - 1 || ids.length > 10) return;
  const widths = new Map<T, string>();
  const distribute = (group: readonly T[], percent: number) => {
    const weights = group.map((id) => Number.parseFloat(String(column(id))) || 1);
    const sum = weights.reduce((total, n) => total + n, 0);
    group.forEach((id, i) => widths.set(id, (weights[i] / sum) * percent + '%'));
  };
  distribute(ids.slice(0, at), 43);
  widths.set(ids[at], '24%');
  distribute(ids.slice(at + 1), 33);
  return widths;
}
