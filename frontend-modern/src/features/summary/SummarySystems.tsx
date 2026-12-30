import { For, Show, createUniqueId, untrack, type JSX } from 'solid-js';
import ChevronDownIcon from 'lucide-solid/icons/chevron-down';
import { ProgressBar } from '@/components/shared/ProgressBar';
import { resolveMapAppLogo } from '@/features/infrastructureMap/infrastructureMapCatalogue';
import { mapTileLetters } from '@/features/infrastructureMap/infrastructureMapLayout';
import { getPlatformIcon, type PlatformIconKey } from '@/features/platformPage/platformIcon';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { formatTemperature } from '@/utils/temperature';
import {
  NEARLY_FULL,
  RowLink,
  TONE_WORDS,
  ToneDot,
  fillClass,
  readingTextClass,
  toneTextClass,
} from './SummaryRows';
import { createSummaryFold } from './summaryFolds';
import { isSummaryProblem, type SummaryGuest, type SummaryHost } from './summaryModel';

type Metric = 'cpu' | 'memory' | 'disk';
const METRICS: readonly Metric[] = ['cpu', 'memory', 'disk'];
const METRIC_LABEL: Record<Metric, string> = { cpu: 'CPU', memory: 'Memory', disk: 'Disk' };

const PLATFORM_LOOK: Partial<
  Record<SummaryHost['kind'], { icon: PlatformIconKey; class: string }>
> = {
  proxmox: { icon: 'proxmox', class: 'text-orange-600 dark:text-orange-400' },
  docker: { icon: 'docker', class: 'text-sky-600 dark:text-sky-400' },
  kubernetes: { icon: 'kubernetes', class: 'text-blue-600 dark:text-blue-400' },
  truenas: { icon: 'truenas', class: 'text-sky-600 dark:text-sky-400' },
  vmware: { icon: 'vmware', class: 'text-teal-600 dark:text-teal-400' },
};
const PLAIN_LOOK = { icon: 'standalone', class: 'text-muted' } as const;

/** A light brand colour takes a dark mark, as on the Map. */
const markOn = (hex: string): string => {
  const channel = (start: number) => parseInt(hex.slice(start, start + 2), 16) / 255;
  return 0.2126 * channel(0) + 0.7152 * channel(2) + 0.0722 * channel(4) > 0.62
    ? '#0f172a'
    : '#ffffff';
};

/** The Map's tile for a thing that runs: its logo, or its initials. */
export function AppTile(props: { guest: SummaryGuest }) {
  const logo = () => resolveMapAppLogo(props.guest.icon);
  return (
    <span
      class="relative block h-6 w-6 shrink-0"
      title={
        isSummaryProblem(props.guest.tone) && props.guest.note
          ? `${props.guest.name}: ${props.guest.note}`
          : props.guest.name
      }
      aria-hidden="true"
    >
      <svg viewBox="0 0 24 24" class={`h-6 w-6 ${props.guest.off ? 'opacity-50' : ''}`}>
        <Show
          when={logo()}
          fallback={
            <>
              <rect width="24" height="24" rx="6" class="fill-slate-300 dark:fill-slate-600" />
              <text
                x="12"
                y="15.8"
                text-anchor="middle"
                font-size="10"
                font-weight="600"
                class="fill-slate-700 dark:fill-slate-100"
              >
                {mapTileLetters(props.guest.name)}
              </text>
            </>
          }
        >
          {(mark) => (
            <>
              <rect width="24" height="24" rx="6" fill={`#${mark().hex}`} />
              <path
                transform="translate(5 5) scale(0.5833)"
                d={mark().d}
                fill={markOn(mark().hex)}
              />
            </>
          )}
        </Show>
      </svg>
      <Show when={isSummaryProblem(props.guest.tone)}>
        <span class="absolute -right-1.5 -top-1.5 rounded-full bg-surface p-px">
          <ToneDot tone={props.guest.tone} />
        </span>
      </Show>
    </span>
  );
}

/** What a thing's colours and bars say, for people who can't see them. */
const spoken = (row: SummaryGuest): string =>
  [
    row.note ?? TONE_WORDS[row.tone],
    ...METRICS.flatMap((metric) => {
      const value = row[metric];
      return value === undefined
        ? []
        : [`${metric === 'cpu' ? 'CPU' : metric} ${Math.round(value)}%`];
    }),
  ].join(', ');

function Meter(props: { metric: Metric; row: SummaryGuest; label?: boolean }) {
  const alarm = () => props.row.alarms?.[props.metric];
  const value = () => props.row[props.metric];
  return (
    <span class="min-w-0 flex-1">
      <span class="flex items-baseline justify-between gap-1 text-xs tabular-nums">
        <span class="truncate text-muted">{props.label ? METRIC_LABEL[props.metric] : ''}</span>
        <span class={alarm() ? readingTextClass(alarm()) : 'text-base-content'}>
          {value() === undefined ? '-' : `${Math.round(value()!)}%`}
        </span>
      </span>
      <ProgressBar
        value={value() ?? 0}
        class="mt-1 h-1.5 rounded-full"
        fillClass={fillClass(alarm(), props.metric === 'disk' && (value() ?? 0) >= NEARLY_FULL)}
      />
    </span>
  );
}

/** Some things have no load to show, such as a Swarm service. */
export const hasReadings = (row: SummaryGuest): boolean =>
  METRICS.some((metric) => row[metric] !== undefined);

function GuestRow(props: { guest: SummaryGuest }) {
  const problem = () => isSummaryProblem(props.guest.tone);
  return (
    <li class="break-inside-avoid">
      <RowLink
        href={props.guest.href}
        title={problem() ? props.guest.note : undefined}
        class="flex min-h-10 flex-wrap items-center gap-2 rounded-lg px-2 py-1.5 text-sm"
      >
        <AppTile guest={props.guest} />
        <span class="min-w-0 flex-1 basis-28 leading-tight">
          <span
            class={`block [overflow-wrap:anywhere] ${props.guest.off ? 'text-muted' : 'text-base-content'}`}
          >
            {props.guest.name}
            <Show when={props.guest.where}>
              <span class="text-muted"> in {props.guest.where}</span>
            </Show>
          </span>
          <Show when={problem()}>
            <span
              class={`block [overflow-wrap:anywhere] text-xs ${toneTextClass(props.guest.tone)}`}
              aria-hidden="true"
            >
              {props.guest.note}
            </span>
          </Show>
          <span class="sr-only">
            , {props.guest.off && !problem() ? 'off' : spoken(props.guest)}
          </span>
        </span>
        <span class="ml-auto flex shrink-0 gap-2 text-xs tabular-nums" aria-hidden="true">
          <Show when={!props.guest.off} fallback={<span class="text-muted">Off</span>}>
            <Show when={hasReadings(props.guest)}>
              <For each={METRICS}>
                {(metric) => (
                  <span class="w-10">
                    <Meter metric={metric} row={props.guest} />
                  </span>
                )}
              </For>
            </Show>
          </Show>
        </span>
      </RowLink>
    </li>
  );
}

/** Keep the workload count visible even when the host runs hundreds of guests. */
export function SystemCard(props: {
  host: SummaryHost;
  open: boolean;
  /** It is the only one, so it takes the whole row. */
  only: boolean;
  /** The systems have the width of the page to themselves. */
  roomy: boolean;
}) {
  const listId = createUniqueId();
  const [open, setOpen] = createSummaryFold(
    `host:${untrack(() => props.host.id)}`,
    () => props.open,
  );
  const look = () => PLATFORM_LOOK[props.host.kind] ?? PLAIN_LOOK;
  const icon = (): JSX.Element =>
    getPlatformIcon(look().icon)({ class: `h-5 w-5 ${look().class}` });
  /** Instead of what runs on it, when Pulse does not currently know. */
  const silence = () =>
    props.host.off ? 'Offline' : props.host.tone === 'quiet' ? 'No recent reading' : null;
  const spokenStatus = () => {
    const status = silence();
    if (!status) return spoken(props.host);
    const { note, tone } = props.host;
    if (!isSummaryProblem(tone) || !note) return status;
    return note.replace(/[.!?]+$/, '').toLowerCase() === status.toLowerCase()
      ? status
      : `${status}, ${note}`;
  };
  const temperature = () =>
    props.host.temperatureC !== undefined ? formatTemperature(props.host.temperatureC) : '';
  /** What runs on it, and what should but doesn't. Trouble first, so it is never folded away. */
  const tileable = () => {
    const wrong = props.host.guests.filter((guest) => isSummaryProblem(guest.tone));
    return [
      ...wrong,
      ...props.host.guests.filter((guest) => !guest.off && !isSummaryProblem(guest.tone)),
    ];
  };
  const now = useRelativeTimeNow();
  const tiles = () => tileable().slice(0, 3);
  const trouble = () =>
    props.host.troubled
      ? `${props.host.troubled} ${props.host.troubled === 1 ? 'needs' : 'need'} attention`
      : '';
  const spans = () => props.only || (open() && props.host.guests.length > 0);

  return (
    <li
      class={`relative flex min-w-0 flex-col gap-2 rounded-xl border border-border bg-surface px-3 py-2.5 sm:gap-2.5 sm:p-3 dark:bg-slate-900/40 ${
        spans() ? 'sm:col-span-full' : ''
      }`}
      data-testid="summary-host"
    >
      <div class="flex items-center gap-2.5">
        <span
          class={`grid h-8 w-8 shrink-0 place-items-center rounded-lg sm:h-9 sm:w-9 bg-surface-alt dark:bg-slate-700/50 ${silence() ? 'opacity-50' : ''}`}
          aria-hidden="true"
        >
          {icon()}
        </span>
        <span class="min-w-0 flex-1 leading-tight">
          {/* The name opens the system's page, and the whole card is its target. */}
          <RowLink
            href={props.host.href}
            title={isSummaryProblem(props.host.tone) ? props.host.note : undefined}
            class="block text-sm font-semibold text-heading [overflow-wrap:anywhere] after:absolute after:inset-0 after:rounded-xl hover:bg-transparent! hover:after:ring-1 hover:after:ring-blue-500/50"
          >
            {props.host.name}
            <span class="sr-only">
              {` ${props.host.platform}, ${spokenStatus()}${
                temperature() ? `, ${temperature()}` : ''
              }`}
            </span>
          </RowLink>
          <span class="block truncate text-xs text-muted" aria-hidden="true">
            {props.host.platform}
          </span>
        </span>
        <span class="flex shrink-0 items-center gap-2 text-xs tabular-nums" aria-hidden="true">
          <span class={readingTextClass(props.host.alarms?.temperature)}>{temperature()}</span>
          <ToneDot tone={props.host.tone} />
        </span>
      </div>

      <Show when={silence()}>
        <div class="my-auto text-sm">
          <span class={`font-medium ${toneTextClass(props.host.tone)}`}>{silence()}</span>
          <Show when={props.host.lastSeenMs}>
            {(seen) => (
              <span class="ml-2 text-xs text-muted">
                Last seen {formatRelativeTime(seen(), { compact: true, now: now() })}
              </span>
            )}
          </Show>
        </div>
      </Show>
      <Show when={props.host.contents && !silence()}>
        <button
          type="button"
          class="relative z-1 -m-1 flex min-h-8 items-center gap-1 rounded-md p-1 text-left text-xs text-muted hover:bg-surface-hover hover:text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500"
          aria-expanded={open()}
          aria-controls={listId}
          onClick={() => setOpen(!open())}
        >
          <Show when={!open()}>
            <For each={tiles()}>{(guest) => <AppTile guest={guest} />}</For>
          </Show>
          <span class="min-w-0 flex-1 pl-1.5 leading-snug">
            {props.host.contents}
            <Show when={trouble()}>
              <span
                class={`block font-medium ${toneTextClass(props.host.guests.some((guest) => guest.tone === 'critical') ? 'critical' : 'warning')}`}
              >
                {trouble()}
              </span>
            </Show>
            <span class="sr-only"> on {props.host.name}</span>
          </span>
          <ChevronDownIcon
            class={`h-4 w-4 shrink-0 transition-transform ${open() ? 'rotate-180' : ''}`}
            aria-hidden="true"
          />
        </button>
      </Show>

      <Show when={hasReadings(props.host) && !silence()}>
        <div
          class="mt-auto grid grid-cols-[1fr_1.25fr_1fr] gap-3 lg:gap-2 xl:gap-3"
          aria-hidden="true"
        >
          <For each={METRICS}>{(metric) => <Meter metric={metric} row={props.host} label />}</For>
        </div>
      </Show>

      <Show when={!silence() && open() && props.host.guests.some(hasReadings)}>
        <p class="-mb-1.5 px-1 text-right text-xs text-muted" aria-hidden="true">
          CPU, memory, disk
        </p>
      </Show>
      <ul
        id={listId}
        aria-label={`On ${props.host.name}`}
        class={`relative z-1 -mx-1 columns-1 gap-4 md:columns-2 ${props.roomy ? 'xl:columns-3' : '2xl:columns-3'}`}
        hidden={!!silence() || !open() || props.host.guests.length === 0}
      >
        <Show when={!silence() && open()}>
          <For each={props.host.guests}>{(guest) => <GuestRow guest={guest} />}</For>
        </Show>
      </ul>
    </li>
  );
}
