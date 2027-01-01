import { For, Show, type Component, type JSX } from 'solid-js';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import { ProgressBar } from '@/components/shared/ProgressBar';
import { TableCard } from '@/components/shared/TableCard';
import { TableCardHeader } from '@/components/shared/TableCardHeader';
import { useBreakpoint } from '@/hooks/useBreakpoint';
import type {
  BackupExceptionGroup,
  BackupExceptionTone,
  BackupVerdict,
  BackupVerdictTone,
} from './proxmoxBackupVerdict';
import type { DatastoreJobFailureGroup } from './proxmoxBackupServerJobs';
import type { DisabledBackupCollectionNotice } from './proxmoxBackupCollection';
import type { BackupSourceFreshnessKind } from './proxmoxBackupStaleness';
import { BackupStaleHeaderCue } from './proxmoxBackupsTableShared';

// The Backup health card answers "is everything backed up?" the way the
// Proxmox overview tables do: the protected count sits in the header strip,
// and each posture reason is one single-line row with a count pill and a bar
// for its share of rated targets. Each reason row toggles a Coverage filter
// to exactly those workloads, and a trailing chevron says the row opens
// something; the card owns no filter state itself.

interface CoverageStripProps {
  title: string;
  verdict: BackupVerdict;
  // Inventory context beside the header on desktop and below it on phones.
  tail?: JSX.Element;
  // The rule behind the verdict. Collapsed by default: the counts are the
  // answer, and each workload's own drawer explains its state.
  rule?: JSX.Element;
  isGroupPressed?: (key: string) => boolean;
  onSelectGroup?: (key: string) => void;
  // Failed datastore jobs: problems with the backups' home, not with any
  // guest, so they never count against the protected verdict.
  datastoreProblems?: readonly DatastoreJobFailureGroup[];
  onSelectDatastoreProblem?: () => void;
  // Stale PVE/PBS polling notice; keeps protected counts visible while
  // preventing a reassuring green verdict dot when backup sources stopped reporting.
  staleNotice?: string | null;
  // Protected guests whose own source stopped reporting; the others are
  // current. Left out, every protected guest counts as an old reading.
  retainedProtected?: number;
  staleKind?: BackupSourceFreshnessKind;
  // Disabled backup polling or per-connection backup collection notice; keeps
  // existing counts visible without showing a green "protected" verdict while collection is off.
  collectionDisabledNotice?: DisabledBackupCollectionNotice | null;
}

const TONE_DOT_CLASS: Record<BackupVerdictTone, string> = {
  protected: 'bg-emerald-500',
  attention: 'bg-amber-500',
  unprotected: 'bg-red-500',
  unknown: 'bg-slate-400',
  checking: 'bg-blue-400',
};

type RowTone = BackupExceptionTone | 'protected' | 'retained';

const PILL_BASE =
  'inline-flex min-w-8 justify-center items-center rounded-md px-1.5 py-0.5 text-[11px] font-semibold tabular-nums';

// Bar fills use the metric bar colours every other Pulse bar uses, so the
// same green means the same thing on every page.
const ROW_TONE: Record<RowTone, { dot: string; pill: string; fill: string }> = {
  unprotected: {
    dot: 'bg-red-500',
    pill: 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-300',
    fill: 'bg-metric-critical-bg',
  },
  attention: {
    dot: 'bg-amber-500',
    pill: 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-300',
    fill: 'bg-metric-warning-bg',
  },
  unknown: {
    dot: 'bg-slate-400',
    pill: 'bg-surface-alt text-muted',
    fill: 'bg-slate-400/80',
  },
  protected: {
    dot: 'bg-emerald-500',
    pill: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300',
    fill: 'bg-metric-normal-bg',
  },
  retained: {
    dot: 'bg-amber-500',
    pill: 'bg-surface-alt text-muted',
    fill: 'bg-slate-400/80',
  },
};

// The last track holds the clickable rows' chevron flush right; rows that
// open nothing leave it empty so every row's columns still line up.
const ROW_GRID =
  'grid w-full min-w-0 grid-cols-[0.5rem_minmax(0,1fr)_auto_4rem_0.875rem] items-center gap-x-3 px-3 text-xs sm:grid-cols-[0.5rem_minmax(0,16rem)_3rem_minmax(0,22rem)_minmax(0.875rem,1fr)]';

// Datastore job rows carry full `datastore (server)` context rather than a
// fixed-width share bar. On phones the datastore list sits cleanly beneath the
// job label so multi-server names like `primary-vault (dr-vault)` stay legible.
const DATASTORE_PROBLEM_ROW_GRID =
  'grid w-full min-w-0 grid-cols-[0.5rem_minmax(0,1fr)_auto_0.875rem] items-center gap-x-3 gap-y-0.5 px-3 py-1.5 text-xs sm:min-h-8 sm:grid-cols-[0.5rem_minmax(0,16rem)_3rem_minmax(0,1fr)_0.875rem] sm:gap-y-0 sm:py-1';

const PREVIEW_NAMES = 5;

// Names stay out of the row: a hover title says what a click does and
// previews them, and the filtered Coverage table lists them all.
const previewNames = (group: BackupExceptionGroup, pressed: boolean): string => {
  if (pressed) return 'Clear this filter in Coverage';
  const names = group.rows.slice(0, PREVIEW_NAMES).map((row) => row.workload.label);
  const more = group.rows.length - names.length;
  const listed = more > 0 ? `${names.join(', ')} and ${more} more` : names.join(', ');
  return `Show in Coverage: ${listed}`;
};

const accessibleName = (group: BackupExceptionGroup): string =>
  `${group.rows.length} ${group.label.charAt(0).toLowerCase()}${group.label.slice(1)}`;

const datastoreProblemName = (group: DatastoreJobFailureGroup): string =>
  `${group.label} on ${group.datastores.length} ${
    group.datastores.length === 1 ? 'datastore' : 'datastores'
  }: ${group.datastores.join(', ')}`;

// Same grid as a reason row; the datastore names stand where the share bar
// would, since a datastore is not a share of rated guests.
const DatastoreProblemCells: Component<{ group: DatastoreJobFailureGroup }> = (props) => (
  <>
    <span class={`h-2 w-2 rounded-full ${ROW_TONE.attention.dot}`} aria-hidden="true" />
    <span class="min-w-0 truncate text-left text-base-content">{props.group.label}</span>
    <span class={`${PILL_BASE} ${ROW_TONE.attention.pill}`}>{props.group.datastores.length}</span>
    <span
      class="col-span-2 col-start-2 row-start-2 min-w-0 whitespace-normal wrap-anywhere text-left text-[11px] leading-snug text-muted sm:col-span-1 sm:col-start-4 sm:row-start-1 sm:text-xs"
      data-backup-datastore-names
    >
      {props.group.datastores.join(', ')}
    </span>
  </>
);

const percentOf = (count: number, total: number): number =>
  total > 0 ? Math.round((count / total) * 100) : 0;

const RowCells: Component<{ tone: RowTone; label: string; count: number; total: number }> = (
  props,
) => {
  const share = () => percentOf(props.count, props.total);
  return (
    <>
      <span class={`h-2 w-2 rounded-full ${ROW_TONE[props.tone].dot}`} aria-hidden="true" />
      <span
        class="min-w-0 text-left text-base-content"
        classList={{ 'max-sm:leading-tight sm:truncate': props.tone !== 'retained' }}
      >
        {props.label}
      </span>
      <span class={`${PILL_BASE} ${ROW_TONE[props.tone].pill}`}>{props.count}</span>
      <ProgressBar
        value={share()}
        class="h-4"
        fillClass={ROW_TONE[props.tone].fill}
        label={
          <span class="absolute inset-0 flex items-center justify-center text-[10px] font-semibold leading-none text-base-content">
            {share()}%
          </span>
        }
      />
    </>
  );
};

export const ProxmoxBackupsCoverageStrip: Component<CoverageStripProps> = (props) => {
  const { isAtLeast } = useBreakpoint();
  const asides = () =>
    [
      props.verdict.checking > 0 ? `${props.verdict.checking} checking` : null,
      props.verdict.notEvaluated > 0 ? `${props.verdict.notEvaluated} not evaluated` : null,
    ].filter(Boolean) as string[];
  const excludedCount = () => props.verdict.excluded ?? 0;
  const rated = () => props.verdict.rated;
  const retained = () =>
    props.staleNotice
      ? Math.min(props.retainedProtected ?? props.verdict.protected, props.verdict.protected)
      : 0;
  const current = () => props.verdict.protected - retained();
  const staleAdjustedTone = (): BackupVerdictTone =>
    props.staleNotice && props.verdict.tone === 'protected' ? 'attention' : props.verdict.tone;
  const effectiveTone = (): BackupVerdictTone => {
    const tone = staleAdjustedTone();
    return props.collectionDisabledNotice && tone === 'protected' ? 'attention' : tone;
  };

  return (
    <TableCard data-coverage-strip>
      <TableCardHeader
        title={
          <span class="inline-flex max-w-full flex-wrap items-center gap-x-2 gap-y-1">
            <span class="whitespace-nowrap">{props.title}</span>
            <span
              class="inline-flex min-w-0 items-center gap-1.5 normal-case tracking-normal"
              data-backup-verdict={effectiveTone()}
            >
              <span
                class={`h-2 w-2 shrink-0 rounded-full ${TONE_DOT_CLASS[effectiveTone()]}`}
                aria-hidden="true"
              />
              <span class="sr-only">
                {props.staleNotice
                  ? `${props.verdict.headline} (${props.staleKind === 'collection-error' ? 'poll failed' : 'stale data'})`
                  : props.collectionDisabledNotice
                    ? `${props.verdict.headline} (${props.collectionDisabledNotice.shortCue.toLowerCase()})`
                    : props.verdict.headline}
              </span>
              <Show
                when={rated() > 0}
                fallback={
                  <span class="font-medium text-base-content" aria-hidden="true">
                    {props.verdict.headline}
                  </span>
                }
              >
                <span aria-hidden="true">
                  <span class="font-semibold tabular-nums text-base-content">
                    {props.verdict.protected} / {rated()}
                  </span>{' '}
                  <span class="font-medium">
                    protected<Show when={asides().length > 0}> (rated only)</Show>
                  </span>
                </span>
              </Show>
            </span>
            <BackupStaleHeaderCue
              notice={props.staleNotice}
              kind={props.staleKind}
              attr="verdict"
            />
            <Show when={props.collectionDisabledNotice}>
              {(notice) => (
                <span
                  class="whitespace-nowrap text-[11px] font-medium normal-case tracking-normal text-amber-800 dark:text-amber-300"
                  title={`${notice().headline} ${notice().body}`}
                  data-backup-verdict-collection-off=""
                >
                  · {notice().shortCue}
                </span>
              )}
            </Show>
            {/* These targets are outside the protected ratio. Keep their
                counts visible on phones too, without widening the card. */}
            <For each={asides()}>
              {(aside) => (
                <span class="whitespace-nowrap font-medium normal-case tracking-normal text-muted">
                  · {aside}
                </span>
              )}
            </For>
            <Show when={excludedCount() > 0 && (rated() > 0 || asides().length > 0)}>
              <span
                class="whitespace-nowrap font-medium normal-case tracking-normal text-muted"
                data-backup-excluded-count
              >
                · {excludedCount()} excluded
              </span>
            </Show>
          </span>
        }
        actions={
          <Show when={isAtLeast('sm') && props.tail}>
            <span class="text-[10px] font-medium text-muted">{props.tail}</span>
          </Show>
        }
      />
      {/* Completion, running/failed entries and unmatched backups qualify the
          inventory, not the protected ratio. Keep that context visible without
          squeezing the verdict or hiding it behind a disclosure on phones. */}
      <Show when={!isAtLeast('sm') && props.tail}>
        <div
          class="border-b border-border px-3 py-1 text-[10px] font-medium text-muted"
          data-backup-inventory-summary
        >
          {props.tail}
        </div>
      </Show>
      <Show when={rated() > 0}>
        <ul class="divide-y divide-border" aria-label="Backups that are not protected">
          <For each={props.verdict.exceptions}>
            {(group) => {
              const pressed = () => props.isGroupPressed?.(group.key) ?? false;
              return (
                <li class="flex" data-backup-exception={group.key}>
                  <Show
                    when={props.onSelectGroup}
                    fallback={
                      <span class={`${ROW_GRID} h-8`}>
                        <RowCells
                          tone={group.tone}
                          label={group.label}
                          count={group.rows.length}
                          total={rated()}
                        />
                      </span>
                    }
                  >
                    {(onSelect) => (
                      <button
                        type="button"
                        class={`${ROW_GRID} group/reason h-8 hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 ${
                          pressed() ? 'bg-blue-50 dark:bg-blue-900/30' : ''
                        }`}
                        aria-pressed={pressed()}
                        aria-label={accessibleName(group)}
                        title={previewNames(group, pressed())}
                        onClick={() => onSelect()(group.key)}
                      >
                        <RowCells
                          tone={group.tone}
                          label={group.label}
                          count={group.rows.length}
                          total={rated()}
                        />
                        <ChevronRightIcon
                          class={`h-3.5 w-3.5 justify-self-end ${
                            pressed()
                              ? 'text-blue-600 dark:text-blue-400'
                              : 'text-muted group-hover/reason:text-base-content'
                          }`}
                          aria-hidden="true"
                        />
                      </button>
                    )}
                  </Show>
                </li>
              );
            }}
          </For>
        </ul>
        <Show when={props.verdict.protected > 0}>
          <div class={`${ROW_GRID} min-h-8 border-t border-border py-1`} data-backup-protected-row>
            <Show
              when={current() > 0}
              fallback={
                <RowCells
                  tone="retained"
                  label="Protected at last read"
                  count={retained()}
                  total={rated()}
                />
              }
            >
              <RowCells
                tone={props.collectionDisabledNotice ? 'retained' : 'protected'}
                label={props.collectionDisabledNotice?.coverageProtectedLabel ?? 'Protected'}
                count={current()}
                total={rated()}
              />
            </Show>
          </div>
        </Show>
        <Show when={current() > 0 && retained() > 0}>
          <div class={`${ROW_GRID} min-h-8 border-t border-border py-1`} data-backup-retained-row>
            <RowCells
              tone="retained"
              label="Protected at last read"
              count={retained()}
              total={rated()}
            />
          </div>
        </Show>
      </Show>
      <Show when={(props.datastoreProblems?.length ?? 0) > 0}>
        {/* A heading keeps these apart from the guest counts above them. */}
        <div
          class="border-t border-border px-3 pt-2 pb-0.5 text-[10px] font-semibold uppercase tracking-wide text-muted"
          aria-hidden="true"
        >
          Datastore jobs
        </div>
        <ul class="divide-y divide-border" aria-label="Datastores with failed jobs">
          <For each={props.datastoreProblems}>
            {(group) => (
              <li class="flex" data-backup-datastore-problem={group.family}>
                <Show
                  when={props.onSelectDatastoreProblem}
                  fallback={
                    <span class={DATASTORE_PROBLEM_ROW_GRID} title={datastoreProblemName(group)}>
                      <DatastoreProblemCells group={group} />
                    </span>
                  }
                >
                  {(onSelect) => (
                    <button
                      type="button"
                      class={`${DATASTORE_PROBLEM_ROW_GRID} group/reason hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500`}
                      aria-label={datastoreProblemName(group)}
                      title={`Show in Backup servers: ${group.datastores.join(', ')}`}
                      onClick={() => onSelect()()}
                    >
                      <DatastoreProblemCells group={group} />
                      <ChevronRightIcon
                        class="col-start-4 row-start-1 h-3.5 w-3.5 justify-self-end text-muted group-hover/reason:text-base-content sm:col-start-5"
                        aria-hidden="true"
                      />
                    </button>
                  )}
                </Show>
              </li>
            )}
          </For>
        </ul>
      </Show>
      <Show when={props.rule}>
        <details
          class="group border-t border-border px-3 py-1.5 text-[11px] text-muted"
          data-coverage-strip-rule
        >
          <summary class="-my-1 inline-flex cursor-pointer list-none items-center gap-1 rounded-sm py-1 hover:text-base-content focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 [&::-webkit-details-marker]:hidden">
            <ChevronRightIcon
              class="h-3 w-3 transition-transform group-open:rotate-90"
              aria-hidden="true"
            />
            What the counts mean
          </summary>
          <p class="mt-1 leading-4">{props.rule}</p>
        </details>
      </Show>
    </TableCard>
  );
};
