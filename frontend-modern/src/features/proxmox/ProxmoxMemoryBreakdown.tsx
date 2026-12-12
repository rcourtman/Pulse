import { createMemo, createSignal, For, Show } from 'solid-js';
import ChevronRight from 'lucide-solid/icons/chevron-right';
import TriangleAlert from 'lucide-solid/icons/triangle-alert';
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

export function ProxmoxMemoryBreakdown(props: {
  entries: HostGuest[];
  used?: number;
  name: string;
  nodeId: string;
  columns: number;
}) {
  const [expanded, setExpanded] = createSignal(false);
  const breakdown = createMemo(() => hostBreakdown(props.entries, props.used));
  const label = (item: HostGuest) => item.guest.name || `Guest ${item.guest.proxmox?.vmid}`;
  const compact = (n: number) => formatBytes(n, n >= 1024 ** 3 ? 1 : 0);
  const colors = ['bg-blue-500', 'bg-teal-500', 'bg-violet-400', 'bg-slate-400'];
  const balanceLabel = () => (breakdown().missing ? 'Unattributed' : 'Host & other');
  const segments = createMemo(() => {
    const { measured, otherGuests, remainder } = breakdown();
    const segments = measured
      .slice(0, 2)
      .map((item, i) => ({ name: label(item), bytes: item.bytes!, color: colors[i] }));
    if (measured.length > 2)
      segments.push({
        name: '+' + (measured.length - 2) + (measured.length === 3 ? ' guest' : ' guests'),
        bytes: otherGuests,
        color: colors[2],
      });
    if (remainder && measured.length)
      segments.push({ name: balanceLabel(), bytes: remainder, color: colors[3] });
    return segments;
  });
  const warning = (item: HostGuest | undefined, withName = false) => (
    <Show when={item && item === breakdown().issues[0] && item.issue}>
      {(issue) => (
        <span class="inline-flex min-w-0 max-w-full flex-wrap items-center gap-x-1 font-medium text-amber-800 dark:text-amber-300">
          <TriangleAlert aria-hidden="true" class="h-3.5 w-3.5 shrink-0" />
          <Show when={withName}>
            <span class="max-w-36 truncate">{label(item!)}</span>
          </Show>
          <span>{issue().reason}</span>
          <Show when={breakdown().issues.length > 1}>
            <span>+{breakdown().issues.length - 1} more</span>
          </Show>
        </span>
      )}
    </Show>
  );
  const detailsId = () => `memory-breakdown-${props.nodeId}`;
  return (
    <TableRow data-memory-breakdown={props.nodeId}>
      <TableCell colspan={props.columns} class="p-0">
        <div class="sticky left-0 max-w-[100cqi] whitespace-normal bg-surface-alt text-xs lg:static">
          <button
            type="button"
            class="flex min-h-11 w-full items-center gap-2 px-2 text-left hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 sm:min-h-7 sm:pl-10"
            aria-expanded={expanded()}
            aria-controls={detailsId()}
            onClick={() => setExpanded(!expanded())}
            onKeyDown={(event) => {
              if (event.key === 'Escape' && expanded()) {
                event.stopPropagation();
                setExpanded(false);
              }
            }}
          >
            <span class="sr-only">{props.name} host </span>
            <span class="shrink-0 text-[10px] font-semibold uppercase tracking-wide text-muted">
              RAM
            </span>
            <Show when={props.used && breakdown().remainder !== undefined && segments().length}>
              <span
                aria-hidden="true"
                class="hidden h-1.5 w-28 shrink-0 overflow-hidden rounded-full sm:flex"
              >
                <For each={segments()}>
                  {(segment) => (
                    <span
                      class={segment.color}
                      style={{ width: `${(100 * segment.bytes) / props.used!}%` }}
                    />
                  )}
                </For>
              </span>
            </Show>
            <span class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 py-1">
              <For
                each={segments()}
                fallback={<span class="text-muted">Guest usage unavailable</span>}
              >
                {(segment, i) => (
                  <span class="inline-flex min-w-0 max-w-full flex-wrap items-center gap-1">
                    <span
                      aria-hidden="true"
                      class={`h-2 w-2 shrink-0 rounded-sm ${segment.color}`}
                    />
                    <span class="max-w-36 truncate text-muted">{segment.name}</span>
                    <span class="shrink-0 whitespace-nowrap font-medium tabular-nums">
                      {compact(segment.bytes)}
                    </span>
                    {i() < 2 && warning(breakdown().measured[i()])}
                  </span>
                )}
              </For>
              <Show
                when={
                  breakdown().issues[0] &&
                  !breakdown().measured.slice(0, 2).includes(breakdown().issues[0])
                }
              >
                {warning(breakdown().issues[0], true)}
              </Show>
            </span>
            <ChevronRight
              aria-hidden="true"
              class={`h-3.5 w-3.5 shrink-0 text-muted ${expanded() ? 'rotate-90' : ''}`}
            />
          </button>
          <div id={detailsId()} hidden={!expanded()}>
            <Show when={expanded()}>
              <div class="space-y-1 px-3 pb-2 text-muted sm:pl-10">
                <For each={props.entries}>
                  {(item, i) => (
                    <div class="flex min-w-0 flex-wrap items-baseline gap-x-2">
                      <span class="inline-flex min-w-0 max-w-full items-center gap-1.5">
                        <span
                          aria-hidden="true"
                          class={`h-2 w-2 shrink-0 rounded-sm ${item.bytes === undefined ? 'bg-slate-400' : colors[Math.min(i(), 2)]}`}
                        />
                        <span class="min-w-0 font-medium text-base-content [overflow-wrap:anywhere]">
                          {label(item)}{' '}
                          <span class="whitespace-nowrap">
                            · {item.guest.type === 'vm' ? 'VM' : 'LXC'} {item.guest.proxmox?.vmid}
                          </span>
                        </span>
                      </span>
                      <span class="whitespace-nowrap tabular-nums">
                        {item.bytes === undefined
                          ? 'Host reading unavailable'
                          : (item.issue?.limitReading ?? formatBytes(item.bytes))}
                      </span>
                      <Show when={insideVM(item)}>
                        {(bytes) => <span>· {bytes()} inside VM</span>}
                      </Show>
                      <Show when={item.issue}>
                        {(issue) => <span class="break-words">{issue().detail}</span>}
                      </Show>
                    </div>
                  )}
                </For>
                <Show when={breakdown().remainder !== undefined && breakdown().measured.length > 0}>
                  <div>
                    {balanceLabel()} · {formatBytes(breakdown().remainder!)} including host
                    processes and any unmeasured usage
                  </div>
                </Show>
                <Show when={props.used !== undefined && breakdown().remainder === undefined}>
                  <div>
                    Guest readings exceed the node total. Shared memory and sampling times can
                    affect the totals.
                  </div>
                </Show>
                <Show when={props.entries.some((e) => e.guest.type === 'vm')}>
                  <div>VM figures show RAM used on the host. Usage inside the VM can be lower.</div>
                </Show>
              </div>
            </Show>
          </div>
        </div>
      </TableCell>
    </TableRow>
  );
}
