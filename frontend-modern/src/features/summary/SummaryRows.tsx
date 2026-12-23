import { A } from '@solidjs/router';
import { For, Show, createUniqueId, untrack, type JSX } from 'solid-js';
import { Dynamic } from 'solid-js/web';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import { ProgressBar } from '@/components/shared/ProgressBar';
import { StatusDot } from '@/components/shared/StatusDot';
import { namePatrolThings } from '@/features/patrol/patrolRoundsPresentation';
import type { StatusIndicatorVariant } from '@/utils/status';
import { getMetricColorClass, type MetricType } from '@/utils/metricThresholds';
import { formatTemperature } from '@/utils/temperature';
import { createSummaryFold } from './summaryFolds';
import {
  isSummaryProblem,
  type SummaryGuest,
  type SummaryHost,
  type SummaryTone,
  type SummaryUpkeep,
} from './summaryModel';

const READING_WORDS: Record<MetricType, string> = { cpu: 'CPU', memory: 'memory', disk: 'disk' };

const DOT: Record<SummaryTone, StatusIndicatorVariant> = {
  critical: 'danger',
  warning: 'warning',
  quiet: 'muted',
  off: 'muted',
  ok: 'success',
};

const TONE_WORDS: Record<SummaryTone, string> = {
  critical: 'critical',
  warning: 'needs attention',
  quiet: 'no recent reading',
  off: 'off',
  ok: 'healthy',
};

export const toneTextClass = (tone: SummaryTone): string =>
  tone === 'critical'
    ? 'text-red-700 dark:text-red-300'
    : tone === 'warning'
      ? 'text-amber-800 dark:text-amber-300'
      : 'text-muted';

/** A dot nobody has to tell apart by colour: its row says the same in words. */
export function ToneDot(props: { tone: SummaryTone }) {
  return (
    <Show
      when={props.tone !== 'off'}
      fallback={
        <span class="h-2 w-2 shrink-0 rounded-full border border-slate-400" aria-hidden="true" />
      }
    >
      <StatusDot variant={DOT[props.tone]} size="sm" />
    </Show>
  );
}

/**
 * One line in the side column: a name, a value, and what is wrong underneath
 * so neither has to give way to it.
 */
export function RailRow(props: {
  href: string | null;
  tone: SummaryTone;
  name: string;
  where?: string;
  note?: string;
  children?: JSX.Element;
}) {
  return (
    <li>
      <RowLink
        href={props.href}
        title={props.note}
        class="grid min-h-9 grid-cols-[0.5rem_minmax(0,1fr)_auto] content-center items-center gap-x-2 rounded-sm px-1 text-xs sm:min-h-6"
      >
        <ToneDot tone={props.tone} />
        <span class="min-w-0 truncate text-base-content">
          {props.name}
          <Show when={props.where}>
            <span class="text-muted"> on {props.where}</span>
          </Show>
        </span>
        <span class="flex items-center gap-1.5 text-[11px] tabular-nums text-muted">
          {props.children}
        </span>
        <Show when={props.note}>
          <span
            class={`col-span-2 col-start-2 truncate pb-1 text-[11px] ${toneTextClass(props.tone)}`}
          >
            {props.note}
          </span>
        </Show>
      </RowLink>
    </li>
  );
}

const UPKEEP_ROW =
  'grid min-h-9 grid-cols-[0.75rem_minmax(0,1fr)] content-center items-baseline gap-x-2 rounded-sm px-1 py-1 text-xs sm:min-h-6 sm:grid-cols-[0.75rem_14rem_minmax(0,1fr)] sm:py-0.5 lg:grid-cols-[0.75rem_20rem_minmax(0,1fr)] xl:grid-cols-[0.75rem_26rem_minmax(0,1fr)]';

function UpkeepThing(props: { thing: SummaryUpkeep['things'][number] }) {
  return (
    <RowLink href={props.thing.href} title={props.thing.text} class={UPKEEP_ROW}>
      <span class="col-start-2 min-w-0 truncate font-medium text-base-content">
        {props.thing.name}
        <Show when={props.thing.where}>
          <span class="font-normal text-muted"> on {props.thing.where}</span>
        </Show>
      </span>
      <span class="col-start-2 min-w-0 sm:col-start-3 sm:truncate">{props.thing.text}</span>
    </RowLink>
  );
}

/** A job that can wait. The same job on several things is one line that opens. */
export function UpkeepRow(props: { job: SummaryUpkeep }) {
  const [open, setOpen] = createSummaryFold(`upkeep:${untrack(() => props.job.id)}`);
  return (
    <li data-check={props.job.id}>
      <Show
        when={props.job.things.length > 1}
        fallback={<For each={props.job.things}>{(thing) => <UpkeepThing thing={thing} />}</For>}
      >
        <details
          class="group"
          open={open()}
          onToggle={(event) => setOpen(event.currentTarget.open)}
        >
          <summary
            class={`${UPKEEP_ROW} cursor-pointer list-none hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500 sm:grid-cols-[0.75rem_minmax(0,1fr)]! [&::-webkit-details-marker]:hidden`}
          >
            <ChevronRightIcon
              class="h-3 w-3 self-center text-muted transition-transform group-open:rotate-90"
              aria-hidden="true"
            />
            <span class="min-w-0 sm:truncate">
              <span class="font-medium text-base-content">{props.job.text}</span>
              <span class="text-muted group-open:hidden">
                : {namePatrolThings(props.job.things.map((thing) => thing.name))}
              </span>
            </span>
          </summary>
          <ul class="pb-1">
            <For each={props.job.things}>
              {(thing) => (
                <li>
                  <UpkeepThing thing={thing} />
                </li>
              )}
            </For>
          </ul>
        </details>
      </Show>
    </li>
  );
}

/** The whole row opens the page that already exists for the thing, when one does. */
export function RowLink(props: {
  href: string | null;
  class: string;
  title?: string;
  children: JSX.Element;
}) {
  return (
    <Dynamic
      component={props.href ? A : 'div'}
      {...(props.href ? { href: props.href } : {})}
      title={props.title}
      class={`${props.class} ${
        props.href
          ? 'hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500'
          : ''
      }`}
    >
      {props.children}
    </Dynamic>
  );
}

/** The columns have headings only sighted people see, so each number says its own to a reader. */
function Reading(props: { metric: MetricType; value?: number }) {
  return (
    <span class="flex items-center justify-end gap-1 text-[11px] tabular-nums text-muted">
      <Show when={props.value !== undefined} fallback={<span aria-hidden="true">-</span>}>
        <span class="sr-only">{`, ${READING_WORDS[props.metric]} `}</span>
        <ProgressBar
          value={props.value!}
          class="hidden h-1.5 min-w-0 flex-1 sm:block"
          fillClass={getMetricColorClass(props.value!, props.metric)}
        />
        <span class="w-8 shrink-0 text-right">{Math.round(props.value!)}%</span>
      </Show>
    </span>
  );
}

const ROW_COLUMNS =
  'grid grid-cols-[0.5rem_minmax(0,1fr)_2.25rem_2.25rem_2.25rem] items-center gap-x-2 px-2 sm:grid-cols-[0.5rem_minmax(0,1fr)_4rem_4rem_4rem]';

/** Some things have no load to show, such as a Swarm service. Three dashes would say nothing. */
const hasReadings = (row: SummaryGuest): boolean =>
  row.cpu !== undefined || row.memory !== undefined || row.disk !== undefined;

/** What the dot's colour and the bars say, for people who can't see them. */
function SpokenState(props: { row: SummaryGuest }) {
  return <span class="sr-only">{`, ${props.row.note ?? TONE_WORDS[props.row.tone]}`}</span>;
}

function GuestRow(props: { guest: SummaryGuest }) {
  const problem = () => isSummaryProblem(props.guest.tone);
  return (
    <li>
      <RowLink
        href={props.guest.href}
        title={problem() ? props.guest.note : undefined}
        class={`${ROW_COLUMNS} min-h-9 text-xs sm:min-h-6`}
      >
        <ToneDot tone={props.guest.tone} />
        <span
          class={`min-w-0 truncate ${!props.guest.off && !hasReadings(props.guest) ? 'col-span-4' : ''}`}
        >
          <span class={props.guest.off ? 'text-muted' : 'text-base-content'}>
            {props.guest.name}
          </span>
          <Show
            when={problem()}
            fallback={
              <Show when={!props.guest.off}>
                <SpokenState row={props.guest} />
              </Show>
            }
          >
            <span class="sr-only">, </span>
            <span class={`ml-1.5 ${toneTextClass(props.guest.tone)}`}>{props.guest.note}</span>
          </Show>
        </span>
        <Show
          when={!props.guest.off}
          fallback={<span class="col-span-3 text-right text-[11px] text-muted">Off</span>}
        >
          <Show when={hasReadings(props.guest)}>
            <Reading metric="cpu" value={props.guest.cpu} />
            <Reading metric="memory" value={props.guest.memory} />
            <Reading metric="disk" value={props.guest.disk} />
          </Show>
        </Show>
      </RowLink>
    </li>
  );
}

/**
 * One host and what runs on it. Healthy guests can fold into the host's own
 * line. One with a problem is always listed.
 */
export function HostCard(props: { host: SummaryHost; fold: boolean }) {
  const listId = createUniqueId();
  const [open, setOpen] = createSummaryFold(
    `host:${untrack(() => props.host.id)}`,
    () => !props.fold,
  );
  const shown = () =>
    open() ? props.host.guests : props.host.guests.filter((guest) => isSummaryProblem(guest.tone));
  const canFold = () => props.host.guests.some((guest) => !isSummaryProblem(guest.tone));
  const facts = () =>
    props.host.temperatureC !== undefined ? formatTemperature(props.host.temperatureC) : '';

  return (
    <section
      class="mb-2 break-inside-avoid rounded-md border border-border bg-surface py-1"
      data-testid="summary-host"
    >
      <RowLink
        href={props.host.href}
        class={`${ROW_COLUMNS} min-h-9 text-sm font-semibold sm:min-h-6`}
      >
        <ToneDot tone={props.host.tone} />
        <span class="min-w-0 truncate text-base-content">
          {props.host.name}
          <SpokenState row={props.host} />
        </span>
        <Show when={hasReadings(props.host)}>
          <Reading metric="cpu" value={props.host.cpu} />
          <Reading metric="memory" value={props.host.memory} />
          <Reading metric="disk" value={props.host.disk} />
        </Show>
      </RowLink>
      <div
        class={`${ROW_COLUMNS} text-[11px] text-muted`}
        hidden={!hasReadings(props.host) && !facts() && !props.host.contents}
      >
        <span />
        <div class="flex min-w-0 items-center gap-x-2">
          <Show when={facts()}>
            <span class="shrink-0">{facts()}</span>
          </Show>
          <Show when={props.host.contents}>
            <Show when={canFold()} fallback={<span class="truncate">{props.host.contents}</span>}>
              <button
                type="button"
                class="min-h-7 min-w-0 truncate rounded-sm text-blue-700 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:min-h-6 dark:text-blue-300"
                aria-expanded={open()}
                aria-controls={listId}
                aria-label={`${props.host.contents} on ${props.host.name}`}
                onClick={() => setOpen(!open())}
              >
                {props.host.contents}
              </button>
            </Show>
          </Show>
        </div>
        <For each={hasReadings(props.host) ? ['CPU', 'Mem', 'Disk'] : []}>
          {(label) => (
            <span class="text-right" aria-hidden="true">
              {label}
            </span>
          )}
        </For>
      </div>
      <Show when={props.host.note}>
        <p class={`px-2 pl-6 text-[11px] ${toneTextClass(props.host.tone)}`}>{props.host.note}</p>
      </Show>
      <ul id={listId} aria-label={`On ${props.host.name}`} hidden={shown().length === 0}>
        <For each={shown()}>{(guest) => <GuestRow guest={guest} />}</For>
      </ul>
    </section>
  );
}
