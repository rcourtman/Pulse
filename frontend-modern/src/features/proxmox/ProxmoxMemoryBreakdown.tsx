import { createMemo, For, Show, type JSX } from 'solid-js';
import ChevronRight from 'lucide-solid/icons/chevron-right';
import TriangleAlert from 'lucide-solid/icons/triangle-alert';
import { getMetricColorRgba, type MetricDisplayThresholds } from '@/utils/metricThresholds';
import { guestOverrideIdCandidates } from '@/features/alerts/guestOverrideIdentity';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { HostShareBar } from '@/components/Workloads/WorkloadHostMemory';
import { TableCell, TableRow } from '@/components/shared/Table';
import { getMemoryObservationPresentation } from '@/utils/memoryObservation';
import { formatBytes } from '@/utils/format';
import { hostBreakdown, type HostGuest } from './proxmoxMemoryBreakdownModel';

function insideVM(item: HostGuest) {
  const { guest } = item;
  const memory = guest.memory;
  if (
    guest.type !== 'vm' ||
    memory?.used == null ||
    !Number.isFinite(memory.used) ||
    memory.used < 0
  )
    return;
  const reading = getMemoryObservationPresentation(memory.current, memory.observation, true, {
    guestKind: 'vm',
    agentStale: guest.agent?.stale,
  });
  if (reading?.state === 'current' && !reading.mayIncludeCache) return formatBytes(memory.used);
}

export interface MemoryOverview {
  entries: HostGuest[];
  thresholds?: MetricDisplayThresholds | null;
  breakdown: ReturnType<typeof hostBreakdown>;
  used?: number;
  total: number;
  name: string;
  nodeId: string;
  expanded: boolean;
  toggle: () => void;
  highlighted?: string | null;
  highlight: (id: string | null) => void;
}

const unassignedPattern =
  'bg-[repeating-linear-gradient(120deg,transparent_0px,transparent_3px,rgba(0,0,0,0.18)_3px,rgba(0,0,0,0.18)_5px)]';
const label = (item: HostGuest) => item.guest.name || `Guest ${item.guest.proxmox?.vmid}`;
const detailsId = (p: MemoryOverview) => 'memory-breakdown-' + p.nodeId;
function escape(event: KeyboardEvent, p: MemoryOverview) {
  if (event.key === 'Escape' && p.expanded) {
    event.stopPropagation();
    p.toggle();
  }
}

export function NodeMemoryBar(props: MemoryOverview & { fallback: JSX.Element }) {
  const split = () =>
    props.total > 0 &&
    props.used !== undefined &&
    props.used <= props.total &&
    props.breakdown.remainder !== undefined &&
    props.breakdown.measured.length > 0;
  const active = createMemo(
    () =>
      props.highlighted && props.breakdown.measured.some((e) => e.guest.id === props.highlighted),
  );
  const summary = () =>
    props.used !== undefined && props.total > 0
      ? formatBytes(props.used) + ' of ' + formatBytes(props.total)
      : 'Memory';
  const percent = () => (100 * (props.used ?? 0)) / props.total;
  const value = () => Math.round(percent()) + '%';
  const fill = () => getMetricColorRgba(percent(), 'memory', props.thresholds);
  return (
    <button
      type="button"
      class="block w-full rounded-sm focus-visible:outline-2 focus-visible:outline-blue-500"
      data-host-memory={props.nodeId}
      aria-expanded={props.expanded}
      aria-controls={props.expanded ? detailsId(props) : undefined}
      aria-label={
        props.name +
        ' memory breakdown, ' +
        summary() +
        (split()
          ? ', ' +
            label(props.breakdown.measured[0]) +
            ' ' +
            formatBytes(props.breakdown.measured[0].bytes!)
          : '')
      }
      title={summary() + ' · Show memory breakdown'}
      onClick={(event) => {
        event.stopPropagation();
        props.toggle();
      }}
      onKeyDown={(e) => escape(e, props)}
    >
      <Show when={split()} fallback={props.fallback}>
        <span
          aria-hidden="true"
          class="relative flex h-4 w-full overflow-hidden rounded-sm bg-surface-hover text-[10px] font-semibold tabular-nums [container-type:inline-size]"
        >
          <For each={props.breakdown.measured}>
            {(item, i) => (
              <span
                data-memory-segment={item.guest.id}
                class="shrink-0 motion-safe:transition-opacity"
                classList={{
                  'opacity-30': !!active() && props.highlighted !== item.guest.id,
                  'shadow-[inset_1px_0_rgba(0,0,0,0.38)]':
                    i() > 0 && item.bytes! / props.total > 0.03,
                }}
                style={{
                  'background-color': fill(),
                  width: (100 * item.bytes!) / props.total + '%',
                }}
              ></span>
            )}
          </For>
          <span
            class={'shrink-0 ' + unassignedPattern}
            classList={{ 'opacity-30': !!active() }}
            style={{
              'background-color': fill(),
              width: (100 * props.breakdown.remainder!) / props.total + '%',
            }}
          />
          <Show when={props.breakdown.measured[0].bytes! / props.total >= 0.15}>
            <span
              class="absolute inset-y-0 left-0 hidden max-w-[calc(100%-2rem)] text-center @min-[110px]:block [container-type:inline-size]"
              style={{ width: (100 * props.breakdown.measured[0].bytes!) / props.total + '%' }}
            >
              <span class="hidden truncate px-1 @min-[46px]:block">
                {label(props.breakdown.measured[0])}
              </span>
            </span>
          </Show>
          <span class="absolute inset-0 flex items-center justify-center @min-[110px]:justify-end @min-[110px]:pr-1">
            {value()}
          </span>
        </span>
      </Show>
    </button>
  );
}

export function ProxmoxMemoryBreakdown(
  props: MemoryOverview & { columns: number; composition: JSX.Element },
) {
  const issue = () => props.breakdown.issues[0];
  const activation = useAlertsActivation();
  return (
    <Show when={issue() || props.expanded}>
      <TableRow data-memory-breakdown={props.nodeId}>
        <TableCell colspan={props.columns} class="p-0">
          <div class="sticky left-0 max-w-[100cqi] whitespace-normal bg-surface-alt text-xs lg:static">
            <Show when={issue()}>
              {(item) => (
                <button
                  type="button"
                  class="flex min-h-11 w-full flex-wrap items-center gap-x-2 gap-y-1 bg-amber-50 px-2 py-1 text-left font-medium text-amber-900 hover:bg-amber-100 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 sm:min-h-7 sm:pl-10 dark:bg-amber-950/30 dark:text-amber-300 dark:hover:bg-amber-950/60"
                  aria-expanded={props.expanded}
                  aria-controls={props.expanded ? detailsId(props) : undefined}
                  onClick={props.toggle}
                  onKeyDown={(e) => escape(e, props)}
                >
                  <TriangleAlert aria-hidden="true" class="h-3.5 w-3.5 shrink-0" />
                  <span class="max-w-40 truncate font-semibold">{label(item())}</span>
                  <Show when={item().issue?.limitReading}>
                    {(reading) => <span class="tabular-nums">{reading()}</span>}
                  </Show>
                  <span>{item().issue?.reason}</span>
                  <Show when={props.breakdown.issues.length > 1}>
                    +{props.breakdown.issues.length - 1} more
                  </Show>
                  <ChevronRight
                    aria-hidden="true"
                    class={'h-3.5 w-3.5 ' + (props.expanded ? 'rotate-90' : '')}
                  />
                </button>
              )}
            </Show>
            <Show when={props.expanded}>
              <div id={detailsId(props)} class="space-y-2 p-3 sm:px-0">
                <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-muted tabular-nums sm:pl-10 sm:pr-3">
                  <strong class="text-base-content">{props.name}</strong>
                  <Show when={props.breakdown.measured.length} fallback="Guest usage unavailable">
                    <span>Guests {formatBytes(props.breakdown.total)}</span>
                  </Show>
                  <Show when={props.breakdown.remainder !== undefined}>
                    <span class="inline-flex items-center gap-1">
                      <span
                        aria-hidden="true"
                        class={'h-2.5 w-3 rounded-sm bg-slate-400 ' + unassignedPattern}
                      />
                      Unattributed {formatBytes(props.breakdown.remainder!)}
                    </span>
                  </Show>
                  <Show when={props.used !== undefined && props.total >= props.used}>
                    <span>Free {formatBytes(props.total - props.used!)}</span>
                  </Show>
                  <Show
                    when={props.composition}
                    fallback={
                      <Show when={props.used !== undefined && props.total > 0}>
                        <span>
                          {formatBytes(props.used!)} / {formatBytes(props.total)}
                        </span>
                      </Show>
                    }
                  >
                    {(bar) => <div class="w-44 max-w-full">{bar()}</div>}
                  </Show>
                </div>
                <For each={props.entries}>
                  {(item) => (
                    <div
                      class="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)] items-center gap-x-3 gap-y-1 sm:grid-cols-[43%_24%_33%] sm:gap-x-0"
                      onPointerEnter={(e) => {
                        if (e.pointerType === 'mouse') props.highlight(item.guest.id);
                      }}
                      onPointerLeave={() => props.highlight(null)}
                    >
                      <span class="min-w-0 font-medium [overflow-wrap:anywhere] sm:pl-10">
                        {label(item)}{' '}
                        <span class="whitespace-nowrap text-muted">
                          · {item.guest.type === 'vm' ? 'VM' : 'LXC'} {item.guest.proxmox?.vmid}
                        </span>
                      </span>
                      <div class="sm:px-2">
                        <Show
                          when={item.bytes !== undefined}
                          fallback={<span class="text-muted">Host reading unavailable</span>}
                        >
                          <Show
                            when={props.total > 0 && item.bytes! <= props.total}
                            fallback={<span>{formatBytes(item.bytes!)}</span>}
                          >
                            <HostShareBar
                              thresholds={activation.getMetricThresholds(
                                'guest',
                                'memory',
                                guestOverrideIdCandidates(item.guest),
                                item.guest.tags,
                              )}
                              share={{
                                bytes: item.bytes!,
                                capacity: props.total,
                                guestPercent: item.guestPercent,
                                warning: item.issue?.reason,
                              }}
                            />
                          </Show>
                        </Show>
                      </div>
                      <span class="col-span-full empty:hidden text-muted sm:col-auto sm:px-2">
                        <Show when={insideVM(item)}>{(bytes) => <>{bytes()} inside VM</>}</Show>
                        <Show when={item.issue}>
                          {(warning) => (
                            <span class="text-amber-800 dark:text-amber-300">
                              {' '}
                              {warning().reason} · {warning().detail}
                            </span>
                          )}
                        </Show>
                      </span>
                    </div>
                  )}
                </For>
                <Show when={props.used !== undefined && props.breakdown.remainder === undefined}>
                  <p class="text-muted">
                    Guest readings exceed the node total. Shared memory and sampling times can
                    affect the totals.
                  </p>
                </Show>
              </div>
            </Show>
          </div>
        </TableCell>
      </TableRow>
    </Show>
  );
}
