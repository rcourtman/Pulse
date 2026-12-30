import { A } from '@solidjs/router';
import { For, Show, createUniqueId, untrack, type JSX } from 'solid-js';
import { Dynamic } from 'solid-js/web';
import type { LucideIcon } from 'lucide-solid';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import { ProgressBar } from '@/components/shared/ProgressBar';
import { StatusDot } from '@/components/shared/StatusDot';
import type { StatusIndicatorVariant } from '@/utils/status';
import { createSummaryFold } from './summaryFolds';
import type { SummaryNeed, SummaryPool, SummaryTone, SummaryUpkeep } from './summaryModel';

const DOT: Record<SummaryTone, StatusIndicatorVariant> = {
  critical: 'danger',
  warning: 'warning',
  quiet: 'muted',
  off: 'muted',
  ok: 'success',
};

export const TONE_WORDS: Record<SummaryTone, string> = {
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

/** What is fine is as easy to see as what is not. */
export const FACT_LOOK: Record<SummaryTone, string> = {
  critical: 'bg-red-100 text-red-700 dark:bg-red-500/15 dark:text-red-300',
  warning: 'bg-amber-100 text-amber-800 dark:bg-amber-500/15 dark:text-amber-300',
  quiet: 'bg-surface-alt text-muted dark:bg-slate-700/50',
  off: 'bg-surface-alt text-muted dark:bg-slate-700/50',
  ok: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300',
};

/** Room this short is worth seeing even where nobody asked for an alert. */
export const NEARLY_FULL = 90;

/**
 * Colour points at the reading that is wrong, so it follows the open alert and
 * nothing else. Everything without one is as it should be.
 */
export const fillClass = (alarm: SummaryTone | undefined, nearlyFull = false): string =>
  alarm === 'critical'
    ? 'bg-metric-critical-bg'
    : alarm === 'warning' || nearlyFull
      ? 'bg-metric-warning-bg'
      : 'bg-metric-normal-bg';

export const readingTextClass = (alarm: SummaryTone | undefined): string =>
  alarm ? `font-semibold ${toneTextClass(alarm)}` : 'text-muted';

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

/** One outline around rows that belong together, with a line between each. */
export const SUMMARY_PANEL_CLASS =
  'min-w-0 overflow-hidden rounded-xl border border-border bg-surface dark:bg-slate-900/40';

/** The same lines between cells side by side. The panel cuts off the outer ones. */
export const RULED_GRID_CLASS =
  '-mb-px -mr-px grid [&>li]:border-b [&>li]:border-r [&>li]:border-border';

/** The band that names a panel, with the link that belongs to it. */
export function PanelHeading(props: { id?: string; children: JSX.Element; action?: JSX.Element }) {
  return (
    <div class="flex min-h-9 items-center justify-between gap-2 border-b border-border bg-surface-alt px-3 dark:bg-slate-700/40">
      <h2 id={props.id} class="text-sm font-semibold text-heading">
        {props.children}
      </h2>
      {props.action}
    </div>
  );
}

/** One thing with something wrong. `lit` puts a colour behind it, for the few that are worst. */
export function NeedRow(props: { need: SummaryNeed; when?: string; lit: boolean }) {
  const critical = () => props.need.tone === 'critical';
  const [open, setOpen] = createSummaryFold(`issue:${untrack(() => props.need.id)}`);
  return (
    <li>
      <RowLink
        href={props.need.href}
        title={[props.need.text, ...props.need.others].join('\n')}
        class={`grid grid-cols-[0.5rem_minmax(0,1fr)_auto] items-baseline gap-x-2.5 gap-y-0.5 px-3 py-2 text-sm leading-snug [overflow-wrap:anywhere] ${
          props.lit ? 'bg-red-50 dark:bg-red-500/10' : ''
        }`}
      >
        <span class="self-center">
          <ToneDot tone={props.need.tone} />
        </span>
        <span class="min-w-0 font-semibold text-heading">
          {props.need.subject}
          <Show when={props.need.where}>
            <span class="font-normal text-muted"> on {props.need.where}</span>
          </Show>
        </span>
        <span class="text-xs tabular-nums text-muted">{props.when ?? props.need.source}</span>
        <span class="col-span-2 col-start-2 min-w-0 text-sm text-muted">
          <span class={`font-medium ${toneTextClass('critical')}`}>
            {critical() ? 'Critical: ' : ''}
          </span>
          {props.need.text}
        </span>
      </RowLink>
      <Show when={props.need.others.length > 0}>
        <details
          class="group ml-7 text-[13px] text-muted [overflow-wrap:anywhere]"
          open={open()}
          onToggle={(event) => setOpen(event.currentTarget.open)}
        >
          <summary class="flex min-h-9 cursor-pointer list-none items-center gap-1 rounded-md text-blue-700 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 dark:text-blue-300 [&::-webkit-details-marker]:hidden">
            <ChevronRightIcon class="h-3 w-3 group-open:rotate-90" aria-hidden="true" />
            {props.need.others.length} more {props.need.others.length === 1 ? 'issue' : 'issues'}
            <span class="sr-only"> on {props.need.subject}</span>
          </summary>
          <For each={props.need.others}>{(other) => <p class="pb-1.5 pl-4">{other}</p>}</For>
        </details>
      </Show>
    </li>
  );
}

/** The same thing by name alone, where the map has the room. Its title says the rest. */
export function NeedName(props: { need: SummaryNeed }) {
  const where = () => (props.need.where ? ` on ${props.need.where}` : '');
  return (
    <li class="min-w-0">
      <RowLink
        href={props.need.href}
        title={[`${props.need.subject}${where()}`, props.need.text, ...props.need.others].join(
          '\n',
        )}
        class="flex min-h-10 min-w-0 items-center gap-2 rounded-lg px-2.5 text-[13px] sm:min-h-8"
      >
        <ToneDot tone={props.need.tone} />
        <span class="truncate font-medium text-heading">{props.need.subject}</span>
        <span class="sr-only">{`${where()}, ${TONE_WORDS[props.need.tone]}: ${props.need.text}`}</span>
      </RowLink>
    </li>
  );
}

/** One pool: how full it is. What is wrong with it is in the list of what needs you. */
export function PoolRow(props: { pool: SummaryPool }) {
  return (
    <li>
      <RowLink
        href={props.pool.href}
        title={props.pool.note}
        class="flex h-full min-h-10 flex-col justify-end px-3 py-2"
      >
        <span class="flex items-baseline justify-between gap-2 text-xs">
          <span class="min-w-0 leading-snug text-base-content [overflow-wrap:anywhere]">
            {props.pool.name}
            <Show when={props.pool.where}>
              <span class="text-muted"> on {props.pool.where}</span>
            </Show>
            <span class="sr-only">{`, ${props.pool.note ?? TONE_WORDS[props.pool.tone]}, `}</span>
          </span>
          <span
            class={`shrink-0 tabular-nums ${props.pool.alarm ? readingTextClass(props.pool.alarm) : 'text-base-content'}`}
          >
            {props.pool.usedPercent === undefined
              ? 'Size unknown'
              : `${Math.round(props.pool.usedPercent)}%`}
          </span>
        </span>
        <ProgressBar
          value={props.pool.usedPercent ?? 0}
          class="mt-1.5 h-1.5 rounded-full"
          fillClass={fillClass(props.pool.alarm, (props.pool.usedPercent ?? 0) >= NEARLY_FULL)}
        />
      </RowLink>
    </li>
  );
}

/** One whole subject: what it is, how it stands, and the worst of what is not as it should be. */
export function FactRow(props: {
  href: string | null;
  icon: LucideIcon;
  tone: SummaryTone;
  name: string;
  text: JSX.Element;
  /** What is not as it should be, one short line each, worst first. */
  exceptions?: readonly { text: string; tone: SummaryTone }[];
  /** Fold exceptions after the first behind "N more". Defaults to true. */
  foldExceptions?: boolean;
}) {
  const [open, setOpen] = createSummaryFold(`fact:${untrack(() => props.name)}`);
  const restId = createUniqueId();
  const fold = () => props.foldExceptions !== false;
  const shown = () => (fold() ? (props.exceptions ?? []).slice(0, 1) : (props.exceptions ?? []));
  const rest = () => (fold() ? (props.exceptions ?? []).slice(1) : []);
  return (
    <li>
      <RowLink
        href={props.href}
        class={`flex items-start gap-2.5 px-3 pt-2 text-[13px] leading-snug ${
          rest().length > 0 ? '' : 'h-full pb-2'
        }`}
      >
        <span
          class={`mt-0.5 grid h-7 w-7 shrink-0 place-items-center rounded-full ${FACT_LOOK[props.tone]}`}
          aria-hidden="true"
        >
          <Dynamic component={props.icon} class="h-4 w-4" />
        </span>
        <span class="min-w-0 [overflow-wrap:anywhere]">
          <span class="block text-[13px] font-medium text-heading">{props.name} </span>
          <span class="block tabular-nums text-base-content">{props.text}</span>
          <For each={shown()}>
            {(exception) => (
              <span class={`block text-xs tabular-nums ${toneTextClass(exception.tone)}`}>
                {' '}
                {exception.text}
              </span>
            )}
          </For>
        </span>
      </RowLink>
      <Show when={rest().length > 0}>
        <div class="pl-12.5 pr-3 text-xs leading-snug">
          <ul id={restId} class="tabular-nums" hidden={!open()}>
            <For each={rest()}>
              {(exception) => <li class={toneTextClass(exception.tone)}>{exception.text}</li>}
            </For>
          </ul>
          <button
            type="button"
            class="inline-flex min-h-11 items-center gap-1 rounded-sm text-blue-700 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 dark:text-blue-300 sm:min-h-8"
            aria-expanded={open()}
            aria-controls={restId}
            onClick={() => setOpen(!open())}
          >
            <ChevronRightIcon
              class={`h-3 w-3 transition-transform ${open() ? 'rotate-90' : ''}`}
              aria-hidden="true"
            />
            {open() ? 'Show less' : `${rest().length} more`}
            <span class="sr-only"> about {props.name}</span>
          </button>
        </div>
      </Show>
    </li>
  );
}

const UPKEEP_ROW =
  'flex min-h-10 items-baseline gap-x-2 px-3 py-2 text-sm leading-snug [overflow-wrap:anywhere] sm:min-h-9';

function UpkeepThing(props: { thing: SummaryUpkeep['things'][number] }) {
  return (
    <RowLink href={props.thing.href} title={props.thing.text} class={UPKEEP_ROW}>
      <span class="w-3 shrink-0" />
      <span class="min-w-0">
        <span class="font-medium text-heading">{props.thing.name}</span>
        <span class="text-muted">
          {props.thing.where ? ` on ${props.thing.where}` : ''}: {props.thing.text}
        </span>
      </span>
    </RowLink>
  );
}

/** One group of related checks. The same job on several things is one line that opens. */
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
            class={`${UPKEEP_ROW} cursor-pointer list-none hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500 [&::-webkit-details-marker]:hidden`}
          >
            <ChevronRightIcon
              class="h-3 w-3 shrink-0 self-center text-muted transition-transform group-open:rotate-90"
              aria-hidden="true"
            />
            <span class="min-w-0 font-medium text-heading">{props.job.text}</span>
          </summary>
          <ul class="divide-y divide-border border-t border-border">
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
