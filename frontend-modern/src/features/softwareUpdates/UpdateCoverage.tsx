import { For, Show } from 'solid-js';
import ServerIcon from 'lucide-solid/icons/server';
import BoxIcon from 'lucide-solid/icons/box';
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
  ['excluded', 'Off or excluded', 'Excluded', 'muted'],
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
    <div class="grid divide-y divide-border lg:grid-flow-col lg:auto-cols-fr lg:divide-x lg:divide-y-0">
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
                class="min-w-0 py-2 first:pt-0 last:pb-0 lg:px-3 lg:py-0 lg:first:pl-0 lg:last:pr-0"
              >
                <button
                  type="button"
                  class={buttonClass + ' w-full px-1.5 py-1.5 text-left'}
                  aria-pressed={selected(kind)}
                  onClick={() => toggle(kind)}
                >
                  <span class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
                    <span class="inline-flex items-center gap-1.5 text-sm font-semibold">
                      <Icon class="size-4 text-muted" aria-hidden="true" />
                      {title}
                    </span>
                    <span class="text-xs tabular-nums text-muted">
                      <Show when={eligible()} fallback={total() ? 'All excluded' : 'No matches'}>
                        Current reports{' '}
                        <strong class="text-base-content">
                          {current()} of {eligible()}
                        </strong>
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
                <div class="grid grid-cols-4 gap-0.5">
                  <For each={outcomes}>
                    {([bucket, machineLabel, imageLabel, tone]) => {
                      const label = machines ? machineLabel : imageLabel;
                      const count = () => counts()[bucket];
                      // Without any current evidence, a zero could read as an all-clear.
                      const unavailable = () =>
                        !current() && (bucket === 'pending' || bucket === 'reported');
                      return (
                        <button
                          type="button"
                          class={
                            buttonClass +
                            ' flex min-h-11 flex-col items-center gap-0.5 px-0.5 py-1 disabled:cursor-default disabled:hover:bg-transparent'
                          }
                          aria-pressed={selected(kind, bucket)}
                          aria-label={
                            title + ', ' + label + ' ' + (unavailable() ? 'unknown' : count())
                          }
                          disabled={!count() && !selected(kind, bucket)}
                          onClick={() => toggle(kind, bucket)}
                        >
                          <span class="inline-flex items-center gap-1.5 text-base font-semibold tabular-nums">
                            <Show when={!unavailable()} fallback="–">
                              <StatusDot variant={count() ? tone : 'muted'} size="xs" />
                              {count()}
                            </Show>
                          </span>
                          <span class="text-xs text-muted">{label}</span>
                        </button>
                      );
                    }}
                  </For>
                </div>
              </div>
            </Show>
          );
        }}
      </For>
    </div>
  );
}
