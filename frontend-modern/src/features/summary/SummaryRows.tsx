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
  type SummaryPool,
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

const needYou = (count: number): string =>
  count === 1 ? '1 needs you' : `${count.toLocaleString()} need you`;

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

/** One pool: how full it is. What is wrong with it is in the list of what needs you. */
export function PoolRow(props: { pool: SummaryPool }) {
  return (
    <li>
      <RowLink
        href={props.pool.href}
        title={props.pool.note}
        class="grid min-h-9 grid-cols-[0.5rem_minmax(0,1fr)_auto] items-center gap-x-2 rounded-sm px-1 text-xs sm:min-h-6"
      >
        <ToneDot tone={props.pool.tone} />
        <span class="min-w-0 truncate text-base-content">
          {props.pool.name}
          <Show when={props.pool.where}>
            <span class="text-muted"> on {props.pool.where}</span>
          </Show>
          <span class="sr-only">{`, ${props.pool.note ?? TONE_WORDS[props.pool.tone]}, `}</span>
        </span>
        <span class="flex items-center gap-1.5 text-[11px] tabular-nums text-muted">
          <Show when={props.pool.usedPercent !== undefined} fallback="Size unknown">
            <span class="w-12 shrink-0">
              <ProgressBar
                value={props.pool.usedPercent!}
                class="h-1.5"
                fillClass={getMetricColorClass(props.pool.usedPercent!, 'disk')}
              />
            </span>
            <span class="w-8 text-right">{Math.round(props.pool.usedPercent!)}%</span>
          </Show>
        </span>
      </RowLink>
    </li>
  );
}

/** One whole subject in one line: what it is, and how it stands. */
export function FactRow(props: {
  href: string | null;
  tone: SummaryTone;
  name: string;
  text: JSX.Element;
  /** What is not as it should be, one short line each. */
  exceptions?: readonly { text: string; tone: SummaryTone }[];
}) {
  return (
    <li>
      <RowLink
        href={props.href}
        class="grid min-h-9 grid-cols-[0.5rem_5.5rem_minmax(0,1fr)] content-center items-baseline gap-x-2 rounded-sm px-1 py-1 text-xs sm:min-h-6 sm:py-0.5"
      >
        <span class="flex h-4 items-center self-start">
          <ToneDot tone={props.tone} />
        </span>
        <span class="font-medium text-base-content">{props.name} </span>
        <span class="min-w-0 tabular-nums text-base-content">{props.text}</span>
        <For each={props.exceptions ?? []}>
          {(exception) => (
            <span class={`col-start-3 min-w-0 tabular-nums ${toneTextClass(exception.tone)}`}>
              {exception.text}
            </span>
          )}
        </For>
      </RowLink>
    </li>
  );
}

const UPKEEP_ROW =
  'grid min-h-9 grid-cols-[0.75rem_minmax(0,1fr)] content-center items-baseline gap-x-2 rounded-sm px-1 py-1 text-xs sm:min-h-6 sm:grid-cols-[0.75rem_14rem_minmax(0,1fr)] sm:py-0.5 xl:grid-cols-[0.75rem_20rem_minmax(0,1fr)]';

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
    <li class="break-inside-avoid">
      <RowLink
        href={props.guest.href}
        title={problem() ? props.guest.note : undefined}
        class="grid min-h-9 grid-cols-[0.5rem_minmax(0,1fr)_2.25rem_2.25rem_2.25rem] items-center gap-x-2 rounded-sm px-2 text-xs sm:min-h-6 sm:grid-cols-[0.5rem_minmax(0,1fr)_3.5rem_3.5rem_3.5rem]"
      >
        <ToneDot tone={props.guest.off && !problem() ? 'off' : props.guest.tone} />
        <span
          class={`min-w-0 truncate ${!props.guest.off && !hasReadings(props.guest) ? 'col-span-4' : ''}`}
        >
          <span class={props.guest.off ? 'text-muted' : 'text-base-content'}>
            {props.guest.name}
          </span>
          <Show when={props.guest.where}>
            <span class="text-muted"> in {props.guest.where}</span>
          </Show>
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

// A phone has a second line for what runs on the host. Wider, it is a column.
const HOST_COLUMNS =
  'col-start-1 row-start-1 grid grid-cols-[0.5rem_minmax(0,1fr)_2.25rem_2.25rem_2.25rem] items-center gap-x-2 px-2 sm:grid-cols-[0.5rem_minmax(0,5fr)_minmax(0,6fr)_2.5rem_4rem_4rem_4rem] xl:grid-cols-[0.5rem_minmax(0,5fr)_minmax(0,6fr)_2.5rem_5rem_5rem_5rem] 2xl:grid-cols-[0.5rem_minmax(0,5fr)_minmax(0,6fr)_2.5rem_7rem_7rem_7rem]';
const HOST_CONTENTS =
  'col-span-4 col-start-2 row-start-2 min-w-0 truncate text-[11px] sm:col-span-1 sm:col-start-3 sm:row-start-1 sm:text-xs';

export function HostHeadings() {
  return (
    <div class="grid text-[11px] text-muted" aria-hidden="true">
      <div class={HOST_COLUMNS}>
        <span class="col-start-3 hidden sm:block" />
        <span class="hidden text-right sm:block">Temp</span>
        <span class="col-start-3 text-right sm:col-start-5">CPU</span>
        <span class="text-right">
          <span class="sm:hidden">Mem</span>
          <span class="hidden sm:inline">Memory</span>
        </span>
        <span class="text-right">Disk</span>
      </div>
    </div>
  );
}

/**
 * One host in one line. What runs on it opens underneath. Anything wrong with
 * either is already in the list of what needs you, so here it is only counted.
 */
export function HostRow(props: { host: SummaryHost; open: boolean }) {
  const listId = createUniqueId();
  const [open, setOpen] = createSummaryFold(
    `host:${untrack(() => props.host.id)}`,
    () => props.open,
  );
  /** Instead of what runs on it, when Pulse does not currently know. */
  const silence = () =>
    props.host.off ? 'Offline' : props.host.tone === 'quiet' ? 'No recent reading' : null;
  const temperature = () =>
    props.host.temperatureC !== undefined ? formatTemperature(props.host.temperatureC) : '';

  return (
    <li class="border-t border-border-subtle" data-testid="summary-host">
      <div class="grid">
        <RowLink
          href={props.host.href}
          title={isSummaryProblem(props.host.tone) ? props.host.note : undefined}
          class={`${HOST_COLUMNS} py-1 text-xs sm:min-h-7 sm:py-0`}
        >
          <ToneDot tone={props.host.tone} />
          {/* One line high: beside a long name the platform wraps out of sight, never cut short. */}
          <span class="flex h-4 min-w-0 flex-wrap items-center gap-x-1.5 overflow-hidden">
            <span class="max-w-full truncate font-semibold text-base-content">
              {props.host.name}
            </span>
            <span class="text-[11px] leading-4 text-muted"> {props.host.platform}</span>
            <SpokenState row={props.host} />
          </span>
          {/* On a phone this holds the second line, where the button below sits. */}
          <span
            class={`${HOST_CONTENTS} text-muted ${
              silence() || props.host.contents ? 'min-h-6 content-center sm:min-h-0' : ''
            }`}
          >
            <Show when={silence()}>
              <span aria-hidden="true">{silence()}</span>
            </Show>
          </span>
          <span class="hidden text-right text-[11px] tabular-nums text-muted sm:block">
            <Show when={temperature()}>
              <span class="sr-only">, </span>
              {temperature()}
            </Show>
          </span>
          <Show when={hasReadings(props.host)}>
            <Reading metric="cpu" value={props.host.cpu} />
            <Reading metric="memory" value={props.host.memory} />
            <Reading metric="disk" value={props.host.disk} />
          </Show>
        </RowLink>
        <Show when={props.host.contents && !silence()}>
          <div class={`${HOST_COLUMNS} pointer-events-none py-1 sm:py-0`}>
            {/* Holds the first line open on a phone, so the button lands on the second. */}
            <span class="row-start-1 text-xs sm:hidden">&nbsp;</span>
            <button
              type="button"
              class={`${HOST_CONTENTS} pointer-events-auto flex min-h-6 max-w-full items-center gap-1 justify-self-start rounded-sm text-muted hover:text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500`}
              aria-expanded={open()}
              aria-controls={listId}
              aria-label={`${props.host.contents}${
                props.host.troubled ? `, ${needYou(props.host.troubled)}` : ''
              }, on ${props.host.name}`}
              onClick={() => setOpen(!open())}
            >
              <ChevronRightIcon
                class={`h-3 w-3 shrink-0 transition-transform ${open() ? 'rotate-90' : ''}`}
                aria-hidden="true"
              />
              <span class="truncate">
                {props.host.contents}
                <Show when={props.host.troubled > 0}>
                  <span class={toneTextClass('warning')}>
                    {`, ${needYou(props.host.troubled)}`}
                  </span>
                </Show>
              </span>
            </button>
          </div>
        </Show>
      </div>
      <ul
        id={listId}
        aria-label={`On ${props.host.name}`}
        class="columns-1 gap-4 pb-1 pl-3 2xl:columns-3 xl:columns-2"
        hidden={!open() || props.host.guests.length === 0}
      >
        <Show when={open()}>
          <For each={props.host.guests}>{(guest) => <GuestRow guest={guest} />}</For>
        </Show>
      </ul>
    </li>
  );
}
