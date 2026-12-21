import { For, Show, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import ArrowUpRight from 'lucide-solid/icons/arrow-up-right';
import CheckCircle from 'lucide-solid/icons/check-circle';
import CircleAlert from 'lucide-solid/icons/circle-alert';
import CircleHelp from 'lucide-solid/icons/circle-help';
import { A } from '@solidjs/router';
import { AvailabilityHistoryAPI } from '@/api/availabilityHistory';
import { Button } from '@/components/shared/Button';
import { FormSelect } from '@/components/shared/FormSelect';
import { isAgentlessAvailabilityResource } from '@/features/standalone/standalonePageModel';
import { availabilityFor } from '@/features/standalone/availabilityViewPresentation';
import { useUnifiedResources } from '@/hooks/useUnifiedResources';
import { buildAvailabilityCheckPath } from '@/routing/resourceLinks';
import {
  getAvailabilityProbeEndpointLabel,
  getAvailabilityProbeMethodLabel,
} from '@/utils/availabilityProbePresentation';
import type { CoverageTask } from './proxmoxBackupRecoveryModel';
import {
  backupWindow,
  compareAvailability,
  type BackupWindow,
  type Comparison,
} from './backupAvailability';

const time = new Intl.DateTimeFormat(undefined, {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});
const date = new Intl.DateTimeFormat(undefined, {
  day: 'numeric',
  month: 'short',
  year: 'numeric',
});
function period(span: BackupWindow) {
  const day = date.format(span.start);
  const last = date.format(span.end);
  return (
    day +
    ' · ' +
    time.format(span.start) +
    '–' +
    (day === last ? '' : last + ' · ') +
    time.format(span.end)
  );
}

const states = {
  reachable: ['Reachable', 'bg-emerald-600 dark:bg-emerald-400'],
  unreachable: [
    'Unreachable',
    'z-20 bg-red-600 dark:bg-red-400 bg-[repeating-linear-gradient(135deg,transparent_0_3px,rgba(255,255,255,0.45)_3px_5px)]',
  ],
  unknown: [
    'No reading',
    'z-10 bg-slate-300 dark:bg-slate-600 bg-[repeating-linear-gradient(90deg,transparent_0_4px,rgba(255,255,255,0.65)_4px_6px)]',
  ],
  indeterminate: [
    'Inconclusive',
    'z-10 bg-amber-500 bg-[repeating-linear-gradient(0deg,transparent_0_3px,rgba(255,255,255,0.5)_3px_5px)]',
  ],
  changed: [
    'Previous settings',
    'z-10 bg-violet-500 bg-[repeating-linear-gradient(45deg,transparent_0_3px,rgba(255,255,255,0.5)_3px_5px)]',
  ],
} as const;

const summary = {
  during: 'Check failed during backup',
  before: 'Check failed before backup only',
  after: 'Check failed after backup only',
  both: 'Check failed before and after backup',
  clear: 'Reachable',
  incomplete: 'Incomplete readings',
} satisfies Record<Comparison['timing'], string>;

function Timeline(props: { task: BackupWindow; result: Comparison }) {
  const position = (span: BackupWindow) => {
    const { start, end } = props.result.bounds;
    return {
      left: ((span.start - start) / (end - start)) * 100 + '%',
      width: ((span.end - span.start) / (end - start)) * 100 + '%',
    };
  };
  const legend = createMemo(() => [...new Set(props.result.segments.map((part) => part.state))]);
  return (
    <div class="grid min-w-0 gap-2" data-testid="backup-availability-result">
      <div role="status" class="flex flex-wrap items-center gap-2">
        <strong class="inline-flex items-center gap-1.5 text-sm text-base-content">
          <Show
            when={props.result.timing !== 'incomplete'}
            fallback={<CircleHelp aria-hidden="true" class="size-4 shrink-0 text-muted" />}
          >
            <Show
              when={props.result.timing === 'clear'}
              fallback={
                <CircleAlert
                  aria-hidden="true"
                  class="size-4 shrink-0 text-red-600 dark:text-red-400"
                />
              }
            >
              <CheckCircle
                aria-hidden="true"
                class="size-4 shrink-0 text-emerald-600 dark:text-emerald-400"
              />
            </Show>
          </Show>
          {props.result.timing === 'incomplete' && props.result.carried && !props.result.readings
            ? 'No reading during backup'
            : summary[props.result.timing]}
          <Show when={props.result.timing === 'clear'}>
            <span class="font-normal text-muted">
              · {props.result.readings} {props.result.readings === 1 ? 'reading' : 'readings'}
            </span>
          </Show>
        </strong>
        <Show when={props.result.timing === 'during' && props.result.incomplete}>
          <span class="text-muted">Partial readings</span>
        </Show>
      </div>
      <div
        class="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 gap-y-1.5 tabular-nums"
        aria-hidden="true"
      >
        <span>Backup</span>
        <div class="relative isolate h-3 rounded-sm bg-surface-alt">
          <div
            class="absolute inset-y-0 min-w-px rounded-sm bg-blue-600 dark:bg-blue-400"
            style={position(props.task)}
          />
        </div>
        <span>Check</span>
        <div class="relative isolate h-3 rounded-sm bg-surface-alt">
          <div
            class="absolute -top-5 bottom-0 min-w-px border-x border-dashed border-blue-600/60 dark:border-blue-400/70"
            style={position(props.task)}
          />
          <div class="absolute inset-0 overflow-hidden rounded-sm">
            <For each={props.result.segments}>
              {(part) => (
                <div
                  class={'absolute inset-y-0 min-w-px ' + states[part.state][1]}
                  style={position(part)}
                />
              )}
            </For>
          </div>
        </div>
        <span />
        <div class="flex justify-between text-[11px] text-muted">
          <span>{time.format(props.result.bounds.start)}</span>
          <span>{time.format(props.result.bounds.end)}</span>
        </div>
      </div>
      <Show when={legend().length !== 1 || legend()[0] !== 'reachable'}>
        <div class="flex flex-wrap gap-x-3 gap-y-1">
          <For each={legend()}>
            {(state) => (
              <span class="isolate inline-flex items-center gap-1.5">
                <span class={'h-2.5 w-4 rounded-sm ' + states[state][1]} />
                {states[state][0]}
              </span>
            )}
          </For>
        </div>
      </Show>
      <details>
        <summary class="cursor-pointer font-medium text-base-content">Check intervals</summary>
        <div class="mt-1 space-y-1 text-muted">
          <p>
            {time.resolvedOptions().timeZone} · Backup {period(props.task)}
          </p>
          <Show when={props.result.carried}>
            <p>Earlier readings do not confirm the check state during the backup.</p>
          </Show>
          <Show when={props.result.changed}>
            <p>Check configuration changed. Earlier readings are excluded.</p>
          </Show>
          <Show when={props.result.segments.some((part) => part.state === 'unreachable')}>
            <p>Timing alone cannot establish the cause.</p>
          </Show>
        </div>
        <ul class="mt-1 grid max-h-44 gap-1 overflow-auto tabular-nums">
          <For each={props.result.segments}>
            {(part) => (
              <li>
                {states[part.state][0]} · {period(part)}
              </li>
            )}
          </For>
        </ul>
      </details>
    </div>
  );
}

function CheckPicker(props: { task: BackupWindow }) {
  const { resources, loading, error, refetch } = useUnifiedResources({
    query: 'source=availability&type=network-endpoint',
    cacheKey: 'backup-availability-checks',
    initialHydration: 'prefer-ws-then-rest',
  });
  const choices = createMemo(() => {
    const counts = new Map<string, number>();
    const items = resources()
      .filter(isAgentlessAvailabilityResource)
      .flatMap((resource) => {
        const check = availabilityFor(resource);
        if (!check?.targetId) return [];
        const label = [resource.name, getAvailabilityProbeMethodLabel(check)]
          .filter(Boolean)
          .join(' · ');
        counts.set(label, (counts.get(label) ?? 0) + 1);
        return [
          {
            id: resource.id,
            target: check.targetId,
            label,
            endpoint: getAvailabilityProbeEndpointLabel(check),
          },
        ];
      });
    return items
      .map((item) => ({
        ...item,
        label:
          counts.get(item.label) === 1 || !item.endpoint
            ? item.label
            : [item.label, item.endpoint].join(' · '),
      }))
      .sort((a, b) => a.label.localeCompare(b.label));
  });
  const [selection, select] = createSignal('');
  const selected = createMemo(() => choices().find((item) => item.id === selection()));
  const target = createMemo(() => selected()?.target);
  const [retry, refresh] = createSignal(0);
  const start = createMemo(() => props.task.start);
  const end = createMemo(() => props.task.end);
  const [result, setResult] = createSignal<Comparison>();
  const [message, setMessage] = createSignal('');
  const [failed, setFailed] = createSignal(false);
  let picker: HTMLSelectElement | undefined;
  let panel: HTMLDivElement | undefined;

  // Keep a newly selected check and its chart together. A late response must
  // not pull someone back after they moved on or scrolled past the picker.
  createEffect(() => {
    if (!result()) return;
    const frame = requestAnimationFrame(() => {
      if (!picker || document.activeElement !== picker) return;
      const { top, bottom } = picker.getBoundingClientRect();
      if (top >= 0 && bottom <= window.innerHeight) {
        panel?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      }
    });
    onCleanup(() => cancelAnimationFrame(frame));
  });

  createEffect(() => {
    const id = target();
    retry();
    setResult(undefined);
    setMessage('');
    setFailed(false);
    if (!id) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    const task = { start: start(), end: end() };
    setMessage('Loading readings…');
    void AvailabilityHistoryAPI.window(id, task.start, task.end, controller.signal)
      .then((response) => {
        if (controller.signal.aborted) return;
        const issue = response.targets.find((item) => item.targetId === id)?.error;
        if (issue) {
          setMessage(issue.message);
          return;
        }
        setResult(compareAvailability(task, id, response));
        setMessage('');
      })
      .catch(() => {
        if (controller.signal.aborted) return;
        setMessage('Could not load check history.');
        setFailed(true);
      });
  });
  return (
    <Show
      when={!error()}
      fallback={
        <div>
          Could not load checks.{' '}
          <Button size="xs" onClick={() => void refetch()}>
            Retry
          </Button>
        </div>
      }
    >
      <Show
        when={choices().length}
        fallback={
          <p role="status">
            {loading() ? 'Loading checks…' : 'No availability checks to compare.'}
          </p>
        }
      >
        <div
          ref={panel}
          class="grid min-w-0 scroll-mb-16 items-start gap-3 @2xl/comparison:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] @2xl/comparison:gap-6"
        >
          <FormSelect
            ref={picker}
            label="Availability check"
            density="compact"
            fieldClass="min-w-0 max-w-lg"
            selectClass="text-ellipsis"
            help={
              <Show when={selected()}>
                {(item) => (
                  <A
                    class="inline-flex max-w-full items-start gap-1 text-blue-700 hover:underline dark:text-blue-300"
                    href={buildAvailabilityCheckPath(item().id)}
                    title="Inspect check in Availability"
                  >
                    <span class="min-w-0">
                      {item().endpoint || 'Inspect check in Availability'}
                    </span>
                    <ArrowUpRight class="size-3.5 shrink-0" aria-hidden="true" />
                  </A>
                )}
              </Show>
            }
            helpClass="whitespace-normal wrap-anywhere"
            value={selection()}
            onChange={(event) => select(event.currentTarget.value)}
          >
            <option value="">Choose a check</option>
            <For each={choices()}>{(item) => <option value={item.id}>{item.label}</option>}</For>
          </FormSelect>
          <Show when={selected()}>
            <Show when={message()}>
              <p role="status">
                {message()}{' '}
                <Show when={failed()}>
                  <Button size="xs" onClick={() => refresh((n) => n + 1)}>
                    Retry
                  </Button>
                </Show>
              </p>
            </Show>
            <Show when={result()}>{(data) => <Timeline task={props.task} result={data()} />}</Show>
          </Show>
        </div>
      </Show>
    </Show>
  );
}

export default function BackupAvailabilityComparison(props: {
  task: CoverageTask;
  newestBackupMs?: number;
}) {
  const [open, setOpen] = createSignal(false);
  const timing = createMemo(() => backupWindow(props.task, props.newestBackupMs));
  const span = createMemo(() => {
    const value = timing();
    return typeof value === 'string' ? undefined : value;
  });
  let toggle!: HTMLButtonElement;
  return (
    <div
      class="grid min-w-0 justify-items-start gap-2 text-xs whitespace-normal wrap-anywhere"
      onKeyDown={(event) => {
        if (event.key === 'Escape' && open()) {
          event.stopPropagation();
          setOpen(false);
          toggle.focus();
        }
      }}
    >
      <Button
        ref={toggle}
        variant="outline"
        size="sm"
        aria-expanded={open()}
        onClick={() => setOpen(!open())}
      >
        {open() ? 'Close comparison' : 'Compare availability'}
      </Button>
      <Show when={open()}>
        <div class="@container/comparison grid w-full min-w-0 gap-3 rounded-md border border-border bg-surface p-3 leading-5">
          <Show when={span()} fallback={<p>{String(timing())}</p>}>
            {(recorded) => (
              <>
                <p class="tabular-nums">
                  <strong>Backup · {props.task.label}</strong> · {period(recorded())}
                </p>
                <CheckPicker task={recorded()} />
              </>
            )}
          </Show>
        </div>
      </Show>
    </div>
  );
}
