import { For, Show, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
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
    ' to ' +
    (day === last ? '' : last + ' · ') +
    time.format(span.end)
  );
}

const states = {
  reachable: ['Reachable', 'bg-emerald-600 dark:bg-emerald-400'],
  unreachable: ['Unreachable', 'bg-red-600 dark:bg-red-400'],
  unknown: ['No reading', 'bg-slate-300 dark:bg-slate-600'],
  indeterminate: ['Inconclusive', 'bg-amber-500'],
  changed: ['Earlier check definition', 'bg-violet-500'],
} as const;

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
      <strong role="status" class="text-sm text-base-content">
        {props.result.headline}
      </strong>
      <Show when={props.result.firstFailure}>
        {(failure) => (
          <p>Observed failure · {period(failure())}. Timing alone cannot establish the cause.</p>
        )}
      </Show>
      <Show when={props.result.changed}>
        <p>The check configuration changed. Earlier readings are excluded from the comparison.</p>
      </Show>
      <Show when={props.result.incomplete}>
        <p>Part of the backup has no conclusive reading from the current check.</p>
      </Show>
      <div
        class="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 gap-y-1.5 tabular-nums"
        aria-hidden="true"
      >
        <span>Backup</span>
        <div class="relative h-2.5 rounded-sm bg-surface-alt">
          <div
            class="absolute inset-y-0 min-w-px rounded-sm bg-blue-600 dark:bg-blue-400"
            style={position(props.task)}
          />
        </div>
        <span>Check</span>
        <div class="relative h-2.5 overflow-hidden rounded-sm bg-surface-alt">
          <For each={props.result.segments}>
            {(part) => (
              <div class={'absolute inset-y-0 ' + states[part.state][1]} style={position(part)} />
            )}
          </For>
        </div>
        <span />
        <div class="flex justify-between text-[11px] text-muted">
          <span>{time.format(props.result.bounds.start)}</span>
          <span>{time.format(props.result.bounds.end)}</span>
        </div>
      </div>
      <div class="flex flex-wrap gap-x-3 gap-y-1">
        <For each={legend()}>
          {(state) => (
            <span class="inline-flex items-center gap-1.5">
              <span class={'size-2 rounded-sm ' + states[state][1]} />
              {states[state][0]}
            </span>
          )}
        </For>
      </div>
      <details>
        <summary class="cursor-pointer font-medium text-base-content">Check intervals</summary>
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
  const choices = createMemo(() =>
    resources()
      .filter(isAgentlessAvailabilityResource)
      .flatMap((resource) => {
        const check = availabilityFor(resource);
        if (!check?.targetId) return [];
        const endpoint = getAvailabilityProbeEndpointLabel(check);
        return [
          {
            id: resource.id,
            target: check.targetId,
            label: [resource.name, getAvailabilityProbeMethodLabel(check), endpoint]
              .filter(Boolean)
              .join(' · '),
          },
        ];
      })
      .sort((a, b) => a.label.localeCompare(b.label)),
  );
  const [selection, select] = createSignal('');
  const selected = createMemo(() => choices().find((item) => item.id === selection()));
  const target = createMemo(() => selected()?.target);
  const [retry, refresh] = createSignal(0);
  const start = createMemo(() => props.task.start);
  const end = createMemo(() => props.task.end);
  const [result, setResult] = createSignal<Comparison>();
  const [message, setMessage] = createSignal('');
  const [failed, setFailed] = createSignal(false);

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
        <FormSelect
          label="Availability check"
          density="compact"
          fieldClass="min-w-0 max-w-lg"
          value={selection()}
          onChange={(event) => select(event.currentTarget.value)}
        >
          <option value="">Choose a check</option>
          <For each={choices()}>{(item) => <option value={item.id}>{item.label}</option>}</For>
        </FormSelect>
        <Show when={selected()}>
          {(item) => (
            <>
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
              <Show when={result()}>
                {(data) => <Timeline task={props.task} result={data()} />}
              </Show>
              <A
                class="w-fit font-medium text-blue-700 underline dark:text-blue-300"
                href={buildAvailabilityCheckPath(item().id)}
              >
                Inspect check in Availability
              </A>
            </>
          )}
        </Show>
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
        <div class="grid w-full min-w-0 gap-3 rounded-md border border-border bg-surface p-3 leading-5">
          <Show when={span()} fallback={<p>{String(timing())}</p>}>
            {(recorded) => (
              <>
                <p class="tabular-nums">
                  <strong>Guest backup · {props.task.label}</strong> · {period(recorded())} (
                  {time.resolvedOptions().timeZone})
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
