import { For, Show } from 'solid-js';
import ServerIcon from 'lucide-solid/icons/server';
import BoxIcon from 'lucide-solid/icons/box';
import { FilterButtonGroup } from '@/components/shared/FilterButtonGroup';
import { StatusDot } from '@/components/shared/StatusDot';
import type { Bucket, CoverageFilter, UpdateKind, updateCoverage } from './model';

const categories = [
  ['machines', 'Machines', ServerIcon],
  ['images', 'Container images', BoxIcon],
] as const;

const outcomes = [
  ['pending', 'With updates', 'Changed', 'info'],
  ['reported', 'None reported', 'Unchanged', 'success'],
  ['unknown', 'Needs checking', 'Needs checking', 'warning'],
  ['excluded', 'Off or not set up', 'Excluded', 'muted'],
] as const;

const buttonClass =
  'rounded-md hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-blue-500 aria-pressed:bg-blue-50 aria-pressed:text-blue-700 dark:aria-pressed:bg-blue-900/30 dark:aria-pressed:text-blue-300';

export function UpdateCoverage(props: {
  coverage: ReturnType<typeof updateCoverage>;
  filter: CoverageFilter;
  onSelect: (filter: CoverageFilter) => void;
}) {
  const selection = () => (typeof props.filter === 'object' ? props.filter : undefined);
  function selected(kind: UpdateKind, bucket?: Bucket) {
    return selection()?.kind === kind && selection()?.bucket === bucket;
  }
  function toggle(kind: UpdateKind, bucket?: Bucket) {
    props.onSelect(selected(kind, bucket) ? undefined : { kind, bucket });
  }

  return (
    <div class="grid divide-y divide-border xl:grid-flow-col xl:auto-cols-fr xl:divide-x xl:divide-y-0">
      <For each={categories}>
        {([kind, title, Icon]) => {
          const counts = () => props.coverage[kind];
          const current = () => counts().pending + counts().reported;
          const eligible = () => current() + counts().unknown;
          const total = () => eligible() + counts().excluded;
          const machines = kind === 'machines';
          return (
            <Show when={total() || selection()?.kind === kind}>
              <div
                role="group"
                aria-label={title}
                class="@container min-w-0 space-y-1 py-1 first:pt-0 last:pb-0 sm:py-2 xl:px-3 xl:py-0 xl:first:pl-0 xl:last:pr-0"
              >
                <button
                  type="button"
                  class={buttonClass + ' w-full px-1.5 py-1.5 text-left max-sm:min-h-11'}
                  aria-pressed={selected(kind)}
                  onClick={() => toggle(kind)}
                >
                  <span class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
                    <span class="inline-flex items-center gap-1.5 text-xs font-medium">
                      <Icon class="size-4 text-muted" aria-hidden="true" />
                      {title}
                    </span>
                    <span class="text-xs tabular-nums text-muted">
                      <Show when={eligible()} fallback={total() ? 'All excluded' : 'No matches'}>
                        Checked{' '}
                        <span class="text-base-content">
                          {current()} of {eligible()}
                        </span>
                      </Show>
                    </span>
                  </span>
                  <span
                    aria-hidden="true"
                    class="mt-2 block h-1 overflow-hidden rounded-full bg-surface-alt"
                  >
                    <span
                      class="block h-full rounded-full bg-blue-500 dark:bg-blue-400"
                      style={{ width: (eligible() ? (100 * current()) / eligible() : 0) + '%' }}
                    />
                  </span>
                </button>
                <FilterButtonGroup<Bucket | ''>
                  ariaLabel="Report status"
                  variant="compact"
                  class="w-full max-sm:grid max-sm:overflow-visible
                    max-sm:@min-[10.5rem]:grid-cols-2 max-sm:@min-[20.5rem]:grid-cols-4
                    max-sm:[&>button]:gap-0.5 max-sm:[&>button]:px-0.5
                    max-sm:[&>button>span]:block max-sm:[&>button>span]:whitespace-normal
                    max-sm:text-balance max-sm:wrap-anywhere
                    max-sm:[&_.tabular-nums]:ms-1 max-sm:[&_.tabular-nums]:text-xs
                    sm:flex-wrap sm:[&>button]:grow sm:@max-[36rem]:[&>button]:basis-[46%]"
                  value={selection()?.kind === kind ? (selection()?.bucket ?? '') : ''}
                  onChange={(bucket) => bucket && toggle(kind, bucket)}
                  options={outcomes.map(([bucket, machineLabel, imageLabel, tone]) => {
                    const label = machines ? machineLabel : imageLabel;
                    const count = counts()[bucket] + (machines ? props.coverage.linked[bucket] : 0);
                    // Without any current evidence, a zero could read as an all-clear.
                    const unavailable =
                      !current() && (bucket === 'pending' || bucket === 'reported');
                    return {
                      value: bucket,
                      label,
                      compactLabel: label,
                      // Otherwise the group's name and the shown label and count say it.
                      ariaLabel: unavailable ? label + ' unknown' : undefined,
                      disabled: !count && !selected(kind, bucket),
                      leading: !unavailable && (
                        <StatusDot variant={count ? tone : 'muted'} size="xs" />
                      ),
                      count: unavailable ? undefined : count,
                      visualLabel: unavailable ? label + ' –' : undefined,
                    };
                  })}
                />
                <Show
                  when={
                    machines && (props.coverage.linked.unknown || props.coverage.linked.excluded)
                  }
                >
                  <p class="text-xs text-muted">
                    A container can appear in more than one filter when its agent and its Proxmox
                    node report different results.
                  </p>
                </Show>
              </div>
            </Show>
          );
        }}
      </For>
    </div>
  );
}
