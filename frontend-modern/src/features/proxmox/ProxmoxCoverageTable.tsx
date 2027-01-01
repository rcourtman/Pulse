import {
  For,
  Show,
  createEffect,
  createMemo,
  createResource,
  createSignal,
  on,
  type Accessor,
  type JSX,
} from 'solid-js';

import { isFeatureAvailable } from '@/utils/featureReleases';
import { Button } from '@/components/shared/Button';
import {
  InlineDetailPanel,
  DetailSectionTable,
  compactDetailRows,
  compactDetailSections,
  makeDetailRow,
  type DetailSection,
  type DetailValueTone,
} from '@/components/shared/DetailSectionTable';
import { ResourceDetailDrawerSupportDisclosure } from '@/components/Infrastructure/ResourceDetailDrawerSupportDisclosure';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { StatusDot } from '@/components/shared/StatusDot';
import { TableCell, TableHead, TableRow } from '@/components/shared/Table';
import {
  formatPlatformTableBytesValue,
  formatPlatformTableDateTimeValue,
  getPlatformTableCellClassForKind,
  getPlatformTableHeadClassForKind,
  PlatformDetailTable,
  PlatformDetailTableBody,
  PlatformDetailTableHeader,
  PlatformTableEmptyState,
  PlatformTableLoadingState,
  PlatformTableShell,
} from '@/features/platformPage/sharedPlatformPage';
import {
  getPlatformResourceDetailRowInteractionProps,
  PlatformResourceDetailToggleButton,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import { RecordOwnerLink } from '@/features/platformPage/RecordOwnerLink';
import type { StatusIndicatorVariant } from '@/utils/status';
import { useObservedElementWidth } from '@/hooks/useObservedElementWidth';
import { parseBackupTimestampMs } from '@/utils/backupTimestamp';

import {
  getWorkloadRecoveryPostureLabel,
  type WorkloadCoverageRow,
  type CoverageTask,
  type RecoverableArtifact,
} from './proxmoxBackupRecoveryModel';
import { proxmoxBackupWorkloadSubject } from './proxmoxBackupWorkloadSubject';
import { formatDurationFromSeconds, type CoverageSortKey } from './proxmoxBackupsTableModel';
import {
  ArtifactSourceIdentity,
  ArtifactStateBadge,
  BackupStaleDrawerNotice,
  BackupStaleRowCue,
  NO_USABLE_SIZE_NOTE,
  PROXMOX_BACKUP_COLUMN_LABELS,
  SIZE_IN_PROGRESS_NOTE,
  ProxmoxBackupAgeText,
  ProxmoxBackupWorkloadTypeBadge,
  SortableHead,
  retainBackupTableFocus,
  artifactDateRows,
  artifactStateLabel,
  getBackupWorkloadPVEConnection,
  hasMultipleConnections,
  getBackupWorkloadNodeLabel,
  getBackupWorkloadDisclosureLabel,
} from './proxmoxBackupsTableShared';
import {
  getCoverageColumns,
  getCoverageColumnWidthStyle,
  getCoverageLayoutForContainer,
  isCoverageEvidenceColumnVisible,
  selectCoverageRestoreEvidence,
  selectCoverageTaskEvidence,
  COVERAGE_TASK_EVIDENCE_PAGE_SIZE,
  COVERAGE_RESTORE_EVIDENCE_PAGE_SIZE,
  type CoverageColumnId,
} from './proxmoxBackupsTablePresentation';
import {
  backupExceptionGroupKey,
  backupExceptionGroupLabel,
  compactBackupReasonLabel,
  unprotectedBackupReason,
} from './proxmoxBackupVerdict';
import type { BackupStaleNotice } from './proxmoxBackupStaleness';
import { PlatformWindowedRows } from '@/features/platformPage/PlatformWindowedRows';

// Each evidence column is already named by its header, so an empty cell says
// "None" instead of restating the source ("No PVE backup file"). The long form
// truncated at most widths and stays available as the hover title.
const COVERAGE_EMPTY_LABEL = 'None';
const COVERAGE_NO_BACKUP_TITLE = 'No PBS backup or PVE backup file';
// Matches the posture engine's own wording for a snapshot-only subject.
const COVERAGE_SNAPSHOT_ONLY_TITLE =
  'No PBS backup or PVE backup file. A guest snapshot is not a separate backup, so it does not count.';
const COVERAGE_HISTORY_UNKNOWN_TITLE =
  'No completed backup is visible in the current list. Missing entries do not mean no backups exist. Expand this row to inspect the evidence.';

// Provider quality supports the backup-age fallback, not absence of every
// restore point. In particular, complete PVE backup enumeration says nothing
// about an unread snapshot list or the posture's retained snapshot evidence.
// A fulfilled raw request and the posture colour cannot establish that either.
const hasCompleteBackupHistory = (row: WorkloadCoverageRow): boolean => {
  const posture = row.protectionPosture;
  const providers = posture?.providerStates ?? [];
  return (
    (posture?.coverage === 'complete' || posture?.coverage === 'none') &&
    providers.length > 0 &&
    providers.every(
      (provider) =>
        provider.historyCompleteness === 'complete' && provider.permissions === 'sufficient',
    )
  );
};

function CoverageAgeFallback(props: {
  unknown?: boolean;
  historyUnknown?: boolean;
  emptyTitle: string;
  compact?: boolean;
}) {
  const unknown = () => props.unknown || props.historyUnknown;
  const title = () =>
    props.unknown
      ? 'One or more completed restore-point dates are unavailable or in the future. The latest point is unknown. Expand this row to inspect the evidence.'
      : props.historyUnknown
        ? COVERAGE_HISTORY_UNKNOWN_TITLE
        : props.emptyTitle;
  return (
    <span
      class={unknown() ? 'font-semibold text-amber-700 dark:text-amber-300' : 'text-muted'}
      classList={{ 'text-[10px]': unknown() && props.compact }}
      title={title()}
      aria-label={unknown() ? `Unknown age. ${title()}` : undefined}
    >
      {unknown() ? 'Unknown' : COVERAGE_EMPTY_LABEL}
    </span>
  );
}

const coveragePostureVariant = (
  posture: WorkloadCoverageRow['posture'],
): StatusIndicatorVariant => {
  if (posture === 'protected') return 'success';
  if (posture === 'unprotected') return 'danger';
  if (posture === 'attention') return 'warning';
  if (posture === 'checking') return 'info';
  return 'muted';
};

// Colour marks the exception, not the baseline: healthy rows keep neutral text
// (the green dot already signals "fine"), while attention/danger words take an
// amber/red tone so a mixed fleet is scannable at a glance. Matches the
// datastore-usage tones on the Backup servers table and the status-word colour
// pattern in the Replication table.
const statusWordToneClass = (variant: StatusIndicatorVariant): string => {
  if (variant === 'danger') return 'text-red-600 dark:text-red-300';
  if (variant === 'warning') return 'text-amber-700 dark:text-amber-300';
  return 'text-base-content';
};

const statusDetailTone = (variant: StatusIndicatorVariant): DetailValueTone | undefined => {
  if (variant === 'danger') return 'danger';
  if (variant === 'warning') return 'warning';
  return undefined;
};

// The fallback for a row with no reason this build can name.
const compactPostureLabel = (posture: WorkloadCoverageRow['posture']): string => {
  switch (posture) {
    case 'protected':
      return 'Protected';
    case 'attention':
      return 'Attn.';
    case 'unprotected':
      return 'Unprot.';
    case 'excluded':
      return 'Excluded';
    case 'checking':
      return 'Check';
    case 'not-evaluated':
      return 'N/A';
    default:
      return 'Unknown';
  }
};

const taskWordVariant = (label: string): StatusIndicatorVariant => {
  if (label === 'Failed') return 'danger';
  if (label === 'OK') return 'success';
  return 'warning';
};

const providerLabel = (provider: string): string => {
  if (provider === 'proxmox-pbs') return 'Proxmox Backup Server';
  if (provider === 'proxmox-pve') return 'Proxmox VE';
  return provider;
};

const evidenceQualityLabel = (value: string): string => {
  if (!value) return 'Unknown';
  return value.charAt(0).toUpperCase() + value.slice(1);
};

const providerEvidenceSourceLabel = (source: string | undefined): string => {
  switch (source?.trim()) {
    case 'pbs-backup-enumeration':
      return 'PBS backup inventory';
    case 'pve-backup-enumeration':
      return 'PVE backup inventory';
    case 'legacy-recovery-point':
      return 'Retained restore point';
    default:
      return source?.trim() || 'Unknown';
  }
};

const unmatchedBackupsNote = (count: number): string =>
  count === 1 ? '1 unmatched backup has this VMID.' : `${count} unmatched backups have this VMID.`;

const postureExplanation = (
  row: WorkloadCoverageRow,
  guestMatchingUnavailable: boolean | undefined,
): string => {
  const unmatched = row.unmatchedPBSEntries
    ? ` ${unmatchedBackupsNote(row.unmatchedPBSEntries)}`
    : '';
  if (row.protectionPosture?.explanation) return `${row.protectionPosture.explanation}${unmatched}`;
  if (row.posture === 'excluded') {
    return `This resource is excluded from Recovery Coverage.${unmatched}`;
  }
  if (row.posture === 'checking') return "Pulse is checking this guest's backups.";
  if (row.posture === 'not-evaluated') {
    if (guestMatchingUnavailable && row.isOrphaned)
      return 'Pulse could not check for a matching guest without the workload inventory.';
    const guests = row.sameVmidGuestLabels ?? [];
    return guests.length > 0
      ? `Guests with this VMID: ${guests.join(', ')}. Pulse cannot tell which one this backup belongs to, so it is not counted. A PBS namespace named after each connection can settle it.`
      : 'This backup does not match a guest Pulse currently monitors, so it is not rated.';
  }
  return `Pulse cannot tell yet whether this guest is backed up.${unmatched}`;
};

const TASK_ORDER_NOTICE =
  'Task start times do not establish which task ran last. Possible latest tasks are listed below without a time order.';

function CompactCoverageJob(props: { task?: CoverageTask }) {
  const reported = () => props.task?.label.trim() || 'Unknown';
  const label = () => {
    if (!props.task) return 'Order unclear';
    switch (reported()) {
      case 'Failed':
      case 'OK':
        return reported();
      case 'Running':
        return 'In flight';
      default:
        return reported().toLowerCase() === 'unknown' ? 'State unclear' : 'Other';
    }
  };
  const tone = () => {
    switch (taskWordVariant(reported())) {
      case 'danger':
        return 'text-red-700 dark:text-red-300';
      case 'success':
        return 'text-emerald-700 dark:text-emerald-300';
      default:
        return 'text-amber-800 dark:text-amber-300';
    }
  };
  // The existing narrow Job column fits short words on two lines without
  // borrowing from the adjacent workload name or independent backup age.
  return (
    <span
      class={`block text-center text-[10px] font-medium leading-tight tracking-tight whitespace-normal ${tone()}`}
      title={props.task ? `Latest task: ${reported()}` : TASK_ORDER_NOTICE}
    >
      <span class="sr-only">
        Latest task: {reported()}
        {!props.task ? `. ${TASK_ORDER_NOTICE}` : ''}
      </span>
      <span aria-hidden="true">{label()}</span>
    </span>
  );
}

// Keep the assessment's clocks independent of the currently visible artifacts.
// Use explicit UTC instants, not relative ages which could imply a fresh read
// or turn the evaluation time into a backup completion time.
const assessmentTimeRow = (label: string, value: string | null | undefined) => {
  const ms = parseBackupTimestampMs(value ?? undefined);
  const display =
    ms === undefined
      ? value
        ? 'Unknown'
        : 'Not reported'
      : formatPlatformTableDateTimeValue(ms, {
          dateTimeFormat: {
            year: 'numeric',
            month: 'short',
            day: '2-digit',
            hour: '2-digit',
            minute: '2-digit',
            second: '2-digit',
            timeZone: 'UTC',
            timeZoneName: 'short',
          },
        });
  return makeDetailRow(label, display, {
    layout: 'stacked',
    wrap: true,
    tone: ms === undefined ? 'muted' : undefined,
    valueContent:
      ms === undefined ? undefined : (
        <time dateTime={value!} class="block whitespace-normal text-left tabular-nums">
          {display}
        </time>
      ),
  });
};

function coverageTaskStatusDetail(task: CoverageTask): string {
  const reported = task.status.trim();
  const word = reported.toLowerCase();
  if (task.label === 'Running' && !reported) return 'Running · no verdict';
  if (task.label === 'Unknown' && (word === 'running' || word === 'active')) {
    return `Unknown · last: ${reported}`;
  }
  if (task.label === 'Running' && word === 'active') return `Running · reported ${reported}`;
  return task.label;
}

const buildCoverageTaskSection = (task: CoverageTask, label: string): DetailSection => ({
  label,
  rows: compactDetailRows([
    makeDetailRow('Status', coverageTaskStatusDetail(task), {
      tone: statusDetailTone(taskWordVariant(task.label)),
      wrap: true,
    }),
    makeDetailRow(
      'Started',
      task.startedMs === undefined ? 'Unknown' : formatPlatformTableDateTimeValue(task.startedMs),
      { tone: task.startedMs === undefined ? 'warning' : undefined },
    ),
    makeDetailRow(
      'Duration',
      task.durationUnknown
        ? 'Unknown'
        : task.durationSeconds === undefined
          ? 'Not reported'
          : task.durationSeconds === 0
            ? '0s'
            : formatDurationFromSeconds(task.durationSeconds),
      { tone: task.durationUnknown ? 'warning' : undefined },
    ),
    makeDetailRow(
      'Error',
      task.error?.trim() || (task.label === 'Failed' ? 'Not reported' : undefined),
      {
        tone: 'danger',
        valueContent: (
          <span class="block whitespace-pre-wrap text-left font-normal leading-snug wrap-anywhere">
            {task.error?.trim() || 'Not reported'}
          </span>
        ),
      },
    ),
    makeDetailRow('Task connection', task.instance || 'Not reported', { wrap: true }),
    makeDetailRow('Task node', task.node || 'Not reported', { wrap: true }),
    makeDetailRow('Task ID', task.id, { wrap: true }),
  ]),
  footerContent: (
    <>
      <Show when={task.durationUnknown}>
        <p class="whitespace-normal text-[11px] leading-snug text-muted wrap-anywhere">
          The reported timestamps or running status do not establish a completed duration.
        </p>
      </Show>
      <p class="whitespace-normal text-[11px] leading-snug text-muted wrap-anywhere">
        Connection and node are where the task ran.
      </p>
      <p class="whitespace-normal text-[11px] leading-snug text-muted wrap-anywhere">
        A task result doesn't prove a restore works.
      </p>
    </>
  ),
});

function CoverageTaskCandidates(props: { tasks: readonly CoverageTask[] }) {
  const [limit, setLimit] = createSignal(COVERAGE_TASK_EVIDENCE_PAGE_SIZE);
  const [retainControl, setRetainControl] = createSignal(false);
  createEffect(() => {
    if (props.tasks.length > COVERAGE_TASK_EVIDENCE_PAGE_SIZE) setRetainControl(true);
  });
  const preview = createMemo(() => selectCoverageTaskEvidence(props.tasks, limit()));
  const counts = createMemo(() => {
    const tasks = props.tasks;
    return [
      ['Failed', tasks.filter((task) => task.label === 'Failed').length],
      ['Running', tasks.filter((task) => task.label === 'Running').length],
      ['OK', tasks.filter((task) => task.label === 'OK').length],
      [
        'Other status',
        tasks.filter((task) => !['Failed', 'Running', 'OK'].includes(task.label)).length,
      ],
      ['With error text', tasks.filter((task) => task.error?.trim()).length],
      ['Unknown start', tasks.filter((task) => task.startedMs === undefined).length],
    ]
      .filter(([, count]) => count)
      .map(([label, count]) => `${label}: ${count}`)
      .join(' · ');
  });
  return (
    <Show when={props.tasks.length > 0 || retainControl()}>
      <div class="@container/task-evidence min-w-0 space-y-2" data-coverage-task-candidates>
        <p class="text-[11px] text-muted whitespace-normal wrap-anywhere" role="status">
          Showing {preview().length} of {props.tasks.length} possible latest tasks.
          <Show when={props.tasks.length === 0}> No uncertain tasks remain in this read.</Show>
        </p>
        <Show when={props.tasks.length > 0}>
          <p class="text-[11px] text-muted whitespace-normal wrap-anywhere">{counts()}</p>
          <Show when={props.tasks.length > preview().length}>
            <p class="text-[11px] text-muted whitespace-normal wrap-anywhere">
              The preview samples outcomes and known or unknown starts. Full counts include tasks
              outside the preview. It is not a time order.
            </p>
          </Show>
        </Show>
        {/* Outside rebuilt detail sections: the same control keeps keyboard focus
            through expansion, polling, exhaustion and candidate withdrawal. */}
        <Show when={retainControl()}>
          <button
            type="button"
            class={`min-h-10 rounded-sm px-2 py-1 text-xs font-medium focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 ${
              preview().length < props.tasks.length
                ? 'text-blue-600 hover:bg-surface-hover dark:text-blue-400'
                : 'cursor-default text-muted'
            }`}
            aria-disabled={preview().length >= props.tasks.length}
            onClick={() => {
              if (preview().length < props.tasks.length)
                setLimit(preview().length + COVERAGE_TASK_EVIDENCE_PAGE_SIZE);
            }}
          >
            <Show
              when={preview().length < props.tasks.length}
              fallback={<>All {preview().length} possible latest tasks shown</>}
            >
              Show{' '}
              {Math.min(COVERAGE_TASK_EVIDENCE_PAGE_SIZE, props.tasks.length - preview().length)}{' '}
              more possible latest tasks
            </Show>
          </button>
        </Show>
        <Show when={props.tasks.length > 0}>
          <DetailSectionTable
            wrapValues
            sections={[
              {
                label: 'Task order',
                // The literal Unknown value is always a renderable detail row.
                rows: [makeDetailRow('Latest task', 'Unknown', { tone: 'warning' })!],
                footerContent: (
                  <p class="whitespace-normal text-[11px] leading-snug text-muted wrap-anywhere">
                    {TASK_ORDER_NOTICE}
                  </p>
                ),
              },
            ]}
          />
          {/* Keep existing cards when another page is revealed. Rebuilding one
              large sections array would recreate every previous task as well. */}
          <div class="grid min-w-0 grid-cols-1 gap-2 @min-[48rem]/task-evidence:grid-cols-2 @min-[64rem]/task-evidence:grid-cols-3">
            <For each={preview()}>
              {(task) => (
                <div class="min-w-0" data-coverage-task-card={task.id}>
                  <DetailSectionTable
                    wrapValues
                    sections={[
                      buildCoverageTaskSection(
                        task,
                        `Possible latest task ${props.tasks.indexOf(task) + 1}`,
                      ),
                    ]}
                  />
                </div>
              )}
            </For>
          </div>
        </Show>
      </div>
    </Show>
  );
}

// Provider outcomes can come from an inventory observation or a retained point.
// The rollup may keep a newer point's outcome beside an older observation's
// source, so neither "Job" nor "Collection" accurately names every outcome.
// Keep its reported value, identify the source, and leave actual task/point
// states in their own sections. Provider quality explains a posture, not a job.
const buildCoverageDetailSections = (row: WorkloadCoverageRow): DetailSection[] =>
  compactDetailSections([
    {
      label: 'Workload',
      rows: compactDetailRows([
        makeDetailRow('Type', row.workload.typeLabel),
        makeDetailRow(PROXMOX_BACKUP_COLUMN_LABELS.targetId, row.workload.vmid),
        makeDetailRow('Node', getBackupWorkloadNodeLabel(row.workload)),
        makeDetailRow('PVE connection', getBackupWorkloadPVEConnection(row.workload), {
          wrap: true,
        }),
      ]),
    },
    row.protectionPosture
      ? {
          label: 'Protection assessment',
          rows: compactDetailRows([
            assessmentTimeRow('Evaluated', row.protectionPosture.evaluatedAt),
            assessmentTimeRow(
              'Latest successful point',
              row.protectionPosture.lastSuccessfulPointAt,
            ),
            assessmentTimeRow('Last verified', row.protectionPosture.lastVerifiedAt),
          ]),
          footerContent: (
            <p class="whitespace-normal text-[11px] leading-snug text-muted wrap-anywhere">
              From the server assessment, independent of this filtered list. Evaluated isn't a
              backup time, and Last verified doesn't prove a restore works.
            </p>
          ),
        }
      : null,
    row.latestTask ? buildCoverageTaskSection(row.latestTask, 'Latest task') : null,
    {
      label: 'Provider evidence',
      rows: compactDetailRows(
        (row.protectionPosture?.providerStates ?? []).map((provider) => {
          const optionalVerification =
            provider.provider === 'proxmox-pbs' && provider.verificationExpected === false;
          return makeDetailRow(
            providerLabel(provider.provider),
            [
              `Scope ${provider.scope?.trim() || 'Unknown'}`,
              `Source ${providerEvidenceSourceLabel(provider.source)}`,
              `Reported outcome ${evidenceQualityLabel(provider.jobState)}`,
              `History ${evidenceQualityLabel(provider.historyCompleteness)}`,
              `Access ${evidenceQualityLabel(provider.permissions)}`,
              ...(optionalVerification ? ['Verification Optional'] : []),
            ].join(' · '),
            {
              layout: 'stacked',
              valueContent: (
                <span class="block space-y-1 text-left font-normal leading-snug">
                  <span class="block whitespace-normal wrap-anywhere">
                    Scope {provider.scope?.trim() || 'Unknown'}
                  </span>
                  <span class="block whitespace-normal wrap-anywhere">
                    Source {providerEvidenceSourceLabel(provider.source)}
                  </span>
                  <span class="flex flex-wrap gap-x-3">
                    <span>Reported outcome {evidenceQualityLabel(provider.jobState)}</span>
                    <span>History {evidenceQualityLabel(provider.historyCompleteness)}</span>
                    <span>Access {evidenceQualityLabel(provider.permissions)}</span>
                    <Show when={optionalVerification}>
                      <span>Verification Optional</span>
                    </Show>
                  </span>
                </span>
              ),
            },
          );
        }),
      ),
      footerContent: row.protectionPosture?.providerStates.length ? (
        <p class="whitespace-normal text-[11px] leading-snug text-muted wrap-anywhere">
          What Pulse could read from inventory and restore points. Reported outcome isn't a backup
          job result.
        </p>
      ) : undefined,
    },
  ]);

function BackupAvailabilityComparison(props: { task: CoverageTask; newestBackupMs?: number }) {
  // Reading a pending resource would suspend the table and detach the focused
  // disclosure. Keep the evidence visible while this optional module loads.
  const [comparison] = createResource(() => import('./BackupAvailabilityComparison'));
  return (
    <Show when={!comparison.loading && comparison()?.default} keyed>
      {(Comparison) => <Comparison {...props} />}
    </Show>
  );
}

// Several points can share a reader, location and rounded age. Tapping a point
// shows what tells it apart, in the same shape as its By date record.
function coverageRestorePointDetails(artifact: RecoverableArtifact) {
  const hasSize = () => Boolean(artifact.size && artifact.size > 0);
  return (
    <div class="min-w-0 whitespace-normal" data-coverage-evidence-detail>
      <DetailSectionTable
        wrapValues
        sections={[
          {
            label: 'Restore point',
            rows: compactDetailRows([
              makeDetailRow('Connection', artifact.locationConnection || 'Not reported', {
                wrap: true,
                valueContent: (
                  <span class="wrap-anywhere" data-backup-source-connection>
                    {artifact.locationConnection || 'Not reported'}
                  </span>
                ),
              }),
              makeDetailRow('Location', artifact.location, { wrap: true }),
              ...artifactDateRows(artifact),
              makeDetailRow(
                'Size',
                hasSize()
                  ? formatPlatformTableBytesValue(artifact.size)
                  : artifact.running
                    ? 'In progress'
                    : 'Unknown size',
                {
                  tone: hasSize() ? undefined : 'muted',
                },
              ),
              makeDetailRow('Identifier', artifact.nativeId, { wrap: true }),
              makeDetailRow('Metadata', artifact.detailTitle || artifact.detail, { wrap: true }),
            ]),
            footerContent: hasSize() ? undefined : (
              <p class="whitespace-normal text-[11px] leading-snug text-muted wrap-anywhere">
                {artifact.running ? SIZE_IN_PROGRESS_NOTE : NO_USABLE_SIZE_NOTE}
              </p>
            ),
          },
        ]}
      />
    </div>
  );
}

// "Workload coverage" table: one row per workload answering "does this have a
// backup?" across PBS snapshots / PVE backup files / guest snapshots, each
// expanding to its restore evidence. Presentational — the parent owns the
// filtered+sorted memo, shared filters, and the expansion set. table-fixed + a
// colgroup keeps the columns from ballooning; the inner evidence table stays
// content-sized. The name cell retains the guest's connection at every width;
// Type / Target ID fold beside the name when their columns are hidden. The
// guest's connection is independent of its restore-evidence reader below.
export function ProxmoxCoverageTable(props: {
  rows: WorkloadCoverageRow[];
  // Every row before search and filters, to tell namesakes apart. A filter
  // that leaves one of two namesakes must not change how that row is named.
  identityRows?: readonly WorkloadCoverageRow[];
  hasAnyRows: boolean;
  /** The first assessment is still loading, so a protection filter cannot match yet. */
  protectionFilterPending?: boolean;
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
  sortKey: Accessor<CoverageSortKey>;
  sortDirection: Accessor<'asc' | 'desc'>;
  onSort: (key: CoverageSortKey) => void;
  /** The one workload whose drawer is open, across the live and unmatched tables. */
  expandedKey: string | null;
  onToggleExpand: (key: string) => void;
  // The task column auto-hides when no workload has task history. Per-source
  // ages (PBS snapshot, PVE file, guest snapshot) live in the row expansion.
  showTaskColumn: boolean;
  /** A pending/failed inventory or posture read cannot establish the latest point or absence. */
  historyReadIncomplete?: boolean;
  /** An unread workload inventory cannot establish that a backup has no matching guest. */
  guestMatchingUnavailable?: boolean;
  /** Resolved restore-evidence filter; assessments and tasks remain workload-wide. */
  evidenceLocationLabel?: string;
  layoutWidth?: Accessor<number | null | undefined>;
  /** Name each row's PVE connection; defaults to whether the rows span several. */
  showWorkloadConnection?: boolean;
  /** Register focus retention with each row/detail's own cleanup owner. */
  retainInspectionFocus?: (content: HTMLElement) => void;
  /** Backend-authoritative stale PVE/PBS notice affecting this workload row. */
  staleNoticeForRow?: (row: WorkloadCoverageRow) => BackupStaleNotice | null;
  /** Toggle intentional Recovery Coverage exclusion for a live workload. */
  onToggleExclude?: (row: WorkloadCoverageRow, excluded: boolean) => void;
  /** Row key currently persisting a Recovery Coverage exclusion change. */
  savingExclusionKey?: string | null;
  /** Latest Recovery Coverage exclusion save error scoped to one row. */
  exclusionError?: { key: string; message: string } | null;
  /** Resets active parent filters directly from the zero-match empty state. */
  onResetFilters?: () => void;
}) {
  const [evidenceLimit, setEvidenceLimit] = createSignal(COVERAGE_RESTORE_EVIDENCE_PAGE_SIZE);
  // There is one open workload. Keep its deliberate preview expansion across
  // polling, but start bounded again when a different row is opened or closed.
  const [openPoints, setOpenPoints] = createSignal<ReadonlySet<string>>(new Set());
  const [moreDetails, setMoreDetails] = createSignal(false);
  const togglePoint = (id: string) =>
    setOpenPoints((current) => {
      const next = new Set(current);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  createEffect(
    on(
      () => props.expandedKey,
      () => {
        setEvidenceLimit(COVERAGE_RESTORE_EVIDENCE_PAGE_SIZE);
        setOpenPoints(new Set<string>());
        setMoreDetails(false);
      },
    ),
  );
  let coverageElement: HTMLDivElement | undefined;
  // Keyed rendering retains the same row nodes, but moving those nodes in the
  // native DOM can still blur a disclosure or detail link to BODY. Capture only
  // this table's owned focus before the sorted list reconciles. Never replace
  // the sort order or refocus a removed row, another route, or a user choice.
  const renderedRows = createMemo<readonly WorkloadCoverageRow[]>((previous) => {
    const rows = props.rows;
    if (previous.some((row, index) => row.key !== rows[index]?.key)) {
      retainBackupTableFocus(coverageElement);
    }
    return rows;
  }, []);
  const observedWidth = useObservedElementWidth();
  const containerWidth = () => props.layoutWidth?.() ?? observedWidth.width();
  const layoutMode = createMemo(() => {
    const width = containerWidth();
    return typeof width === 'number' && width > 0 ? getCoverageLayoutForContainer(width) : 'full';
  });
  // The first layout with a Node column still needs the smaller gutters
  // to fit full protection and task labels beside their dots.
  const narrow = () => layoutMode() === 'compact' || layoutMode() === 'basic';
  const cellGap = () => (narrow() ? 'gap-1' : 'gap-2');
  const showWorkloadConnection = createMemo(
    () =>
      props.showWorkloadConnection ??
      hasMultipleConnections(props.rows.map((row) => getBackupWorkloadPVEConnection(row.workload))),
  );
  // Keep compact rows short unless the VM ID and connection distinguish
  // namesakes. The disclosure label and drawer always carry both.
  const sharedNames = createMemo(() => {
    const counts = new Map<string, number>();
    for (const row of props.identityRows ?? props.rows) {
      const name = (row.workload.name || row.workload.label).trim().toLowerCase();
      counts.set(name, (counts.get(name) ?? 0) + 1);
    }
    return new Set([...counts].filter(([, count]) => count > 1).map(([name]) => name));
  });
  const showIdentityBesideName = (row: WorkloadCoverageRow): boolean =>
    layoutMode() !== 'compact' ||
    sharedNames().has((row.workload.name || row.workload.label).trim().toLowerCase());
  const visibleColumns = createMemo(() =>
    getCoverageColumns(layoutMode(), {
      task: props.showTaskColumn,
    }),
  );
  const visibleColumnIds = createMemo(() => visibleColumns().map((column) => column.id));
  const columnVisible = (column: CoverageColumnId) => visibleColumnIds().includes(column);
  const columnCount = () => visibleColumns().length;
  // Full uncertainty words must fit even beside a Job column at 320px. Numeric
  // ages were short enough for the usual gutters; compact ages use that space.
  const ageCellClass = (kind: 'text' | 'numeric-value') =>
    `${layoutMode() === 'compact' ? `pl-0 pr-0.5 py-1 ${kind === 'numeric-value' ? 'text-right' : ''}` : getPlatformTableCellClassForKind(kind)} text-base-content`;

  return (
    <Show
      when={props.rows.length > 0}
      fallback={
        <Show
          when={!props.protectionFilterPending}
          fallback={
            <PlatformTableLoadingState
              title="Checking backups"
              description="Matching guests appear here when the check finishes."
            />
          }
        >
          <PlatformTableEmptyState
            icon={props.emptyIcon}
            title={
              !props.hasAnyRows
                ? props.emptyTitle
                : 'No workload coverage rows match current filters'
            }
            description={
              !props.hasAnyRows
                ? props.emptyDescription
                : 'Adjust the search or filters to see more workloads.'
            }
            actions={
              props.hasAnyRows && props.onResetFilters ? (
                <Button variant="secondary" size="sm" onClick={props.onResetFilters}>
                  Reset filters
                </Button>
              ) : undefined
            }
          />
        </Show>
      }
    >
      <div
        ref={(element) => {
          coverageElement = element;
          observedWidth.setElement(element);
        }}
        data-proxmox-backups-table="coverage"
        data-proxmox-backups-layout={layoutMode()}
      >
        <PlatformTableShell
          tableClass="min-w-0 table-fixed text-xs"
          colgroup={
            <colgroup>
              <For each={visibleColumns()}>
                {(column) => (
                  <col
                    style={getCoverageColumnWidthStyle(
                      column.id,
                      layoutMode(),
                      visibleColumnIds(),
                      containerWidth() ?? undefined,
                    )}
                    data-proxmox-backups-column={column.id}
                  />
                )}
              </For>
            </colgroup>
          }
          header={
            <>
              <SortableHead
                label="Workload"
                sortKey="workload"
                currentSort={props.sortKey}
                direction={props.sortDirection}
                onSort={props.onSort}
                align="left"
                headClass={`${getPlatformTableHeadClassForKind('name')} platform-table-mobile-w-30`}
              />
              <Show when={columnVisible('type')}>
                <TableHead class={getPlatformTableHeadClassForKind('text')}>Type</TableHead>
              </Show>
              <Show when={columnVisible('targetId')}>
                <TableHead class={getPlatformTableHeadClassForKind('text')}>
                  {PROXMOX_BACKUP_COLUMN_LABELS.targetId}
                </TableHead>
              </Show>
              <Show when={columnVisible('node')}>
                <TableHead class={getPlatformTableHeadClassForKind('text')}>Node</TableHead>
              </Show>
              <SortableHead
                label={layoutMode() === 'compact' ? 'Status' : 'Protection'}
                sortKey="posture"
                currentSort={props.sortKey}
                direction={props.sortDirection}
                onSort={props.onSort}
                align="left"
                headClass={getPlatformTableHeadClassForKind('text')}
              />
              <SortableHead
                label={
                  layoutMode() === 'compact'
                    ? 'Age'
                    : layoutMode() === 'basic'
                      ? 'Backup'
                      : 'Last backup'
                }
                sortKey="latest"
                currentSort={props.sortKey}
                direction={props.sortDirection}
                onSort={props.onSort}
                align="right"
                headClass={getPlatformTableHeadClassForKind('numeric-value')}
              />
              <Show when={columnVisible('task')}>
                <SortableHead
                  label={layoutMode() === 'compact' ? 'Job' : 'Task'}
                  sortKey="task"
                  currentSort={props.sortKey}
                  direction={props.sortDirection}
                  onSort={props.onSort}
                  align="left"
                  headClass={getPlatformTableHeadClassForKind('text')}
                />
              </Show>
            </>
          }
          body={
            <>
              <PlatformWindowedRows
                items={renderedRows}
                keyExtractor={(row) => row.key}
                colSpan={columnCount()}
                estimatedRowHeight={44}
                reserveScrollExtent
              >
                {(row) => {
                  const isExpanded = () => props.expandedKey === row.key;
                  const staleNotice = () => props.staleNoticeForRow?.(row) ?? null;
                  const effectivePostureVariant = (): StatusIndicatorVariant => {
                    const base = coveragePostureVariant(row.posture);
                    return staleNotice() && base === 'success' ? 'warning' : base;
                  };
                  const explanation = () => postureExplanation(row, props.guestMatchingUnavailable);
                  const workloadReason = () => {
                    if (row.posture === 'unprotected') return unprotectedBackupReason(row);
                    const key = backupExceptionGroupKey(row);
                    // Both future dates display as "Bad date" in compact Status.
                    // Name the affected date without requiring a hover or expansion.
                    if (
                      layoutMode() === 'compact' &&
                      key !== 'backup-future-dated' &&
                      key !== 'verification-future-dated'
                    )
                      return null;
                    return key && key !== row.posture ? backupExceptionGroupLabel(key, null) : null;
                  };
                  const evidence = createMemo(() =>
                    selectCoverageRestoreEvidence(row.artifacts, evidenceLimit()),
                  );
                  const undatedCount = () =>
                    row.artifacts.filter((artifact) => artifact.createdMs === undefined).length;
                  const backupHistoryComplete = () =>
                    !props.historyReadIncomplete && hasCompleteBackupHistory(row);
                  // Keep the observed age when evidence is missing or narrowed,
                  // without calling it the latest backup across all locations.
                  const backupAgeIsListedOnly = () =>
                    Boolean(props.evidenceLocationLabel) || !backupHistoryComplete();
                  const detailRowId = () => `proxmox-coverage-evidence-${row.key}`;
                  const evidenceColumnCount = () =>
                    3 +
                    (isCoverageEvidenceColumnVisible(layoutMode(), 'location') ? 1 : 0) +
                    (isCoverageEvidenceColumnVisible(layoutMode(), 'size') ? 1 : 0);
                  return (
                    <>
                      <TableRow
                        ref={(row) => props.retainInspectionFocus?.(row)}
                        {...getPlatformResourceDetailRowInteractionProps({
                          expanded: isExpanded(),
                          onToggle: () => props.onToggleExpand(row.key),
                        })}
                        data-proxmox-backup-row="coverage"
                      >
                        <TableCell
                          class={`${getPlatformTableCellClassForKind('name')} text-base-content ${narrow() ? '!pl-1 !pr-0.5' : ''}`}
                        >
                          <div class={`flex min-w-0 items-center ${cellGap()}`}>
                            <PlatformResourceDetailToggleButton
                              expanded={isExpanded()}
                              resourceLabel={getBackupWorkloadDisclosureLabel(row.workload)}
                              controlsId={detailRowId()}
                              hideWhenRowTappableOnMobile={false}
                              onToggle={() => props.onToggleExpand(row.key)}
                            />
                            <div class="min-w-0 flex-1">
                              <div class="flex min-w-0 items-baseline gap-1">
                                {/* Let a short connection keep its width beside a long name. */}
                                <span
                                  class="min-w-3 max-w-fit flex-1 truncate font-semibold"
                                  title={row.workload.label}
                                >
                                  {row.workload.name || row.workload.label}
                                </span>
                                <Show
                                  when={
                                    showIdentityBesideName(row) &&
                                    !columnVisible('targetId') &&
                                    row.workload.name &&
                                    row.workload.name.trim() !==
                                      `${row.workload.typeLabel} ${row.workload.vmid}` &&
                                    (row.workload.type === 'vm' || row.workload.type === 'ct')
                                  }
                                >
                                  <span class="shrink-0 text-[10px] text-muted">
                                    {row.workload.typeLabel} {row.workload.vmid}
                                  </span>
                                </Show>
                                <Show
                                  when={
                                    showIdentityBesideName(row) &&
                                    showWorkloadConnection() &&
                                    getBackupWorkloadPVEConnection(row.workload)
                                  }
                                >
                                  {(connection) => (
                                    <span
                                      class="min-w-0 max-w-1/3 truncate text-[10px] text-muted"
                                      title={`PVE connection: ${connection()}`}
                                      data-backup-workload-connection
                                    >
                                      <span class="sr-only">PVE: </span>
                                      {connection()}
                                    </span>
                                  )}
                                </Show>
                              </div>
                              <Show when={workloadReason()}>
                                {(reason) => (
                                  <span class="block whitespace-normal break-words text-[11px] leading-tight text-muted">
                                    {reason()}
                                  </span>
                                )}
                              </Show>
                            </div>
                          </div>
                        </TableCell>
                        <Show when={columnVisible('type')}>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                          >
                            <ProxmoxBackupWorkloadTypeBadge
                              type={row.workload.type}
                              label={row.workload.typeLabel}
                            />
                          </TableCell>
                        </Show>
                        <Show when={columnVisible('targetId')}>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} text-muted font-mono text-[11px] tabular-nums`}
                          >
                            {row.workload.vmid || '—'}
                          </TableCell>
                        </Show>
                        <Show when={columnVisible('node')}>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                          >
                            <Show
                              when={row.workload.node}
                              fallback={<span class="text-muted">—</span>}
                            >
                              {(node) => (
                                <span class="block truncate" title={node()}>
                                  {node()}
                                </span>
                              )}
                            </Show>
                          </TableCell>
                        </Show>
                        <TableCell
                          class={`${getPlatformTableCellClassForKind('text')} ${
                            narrow() ? '!pl-1 !pr-0.5' : ''
                          }`}
                        >
                          <div class={`flex items-center ${cellGap()}`}>
                            <StatusDot
                              size="sm"
                              variant={effectivePostureVariant()}
                              title={staleNotice()?.detail ?? explanation()}
                              ariaHidden
                            />
                            <div class="min-w-0">
                              <span
                                title={explanation()}
                                class={`block text-[11px] font-medium whitespace-normal ${statusWordToneClass(
                                  effectivePostureVariant(),
                                )}`}
                              >
                                <Show
                                  when={layoutMode() === 'compact'}
                                  fallback={getWorkloadRecoveryPostureLabel(row.posture)}
                                >
                                  <span class="sr-only">
                                    {getWorkloadRecoveryPostureLabel(row.posture)}: {explanation()}
                                  </span>
                                  <span
                                    aria-hidden="true"
                                    classList={{
                                      'text-[10px] tracking-tight': row.posture === 'unprotected',
                                    }}
                                  >
                                    {row.posture === 'unprotected'
                                      ? getWorkloadRecoveryPostureLabel(row.posture)
                                      : (compactBackupReasonLabel(row) ??
                                        compactPostureLabel(row.posture))}
                                  </span>
                                </Show>
                              </span>
                              <BackupStaleRowCue
                                notice={staleNotice()}
                                compact={layoutMode() === 'compact'}
                                attr="coverage"
                              />
                            </div>
                          </div>
                        </TableCell>
                        <TableCell class={ageCellClass('numeric-value')}>
                          <Show
                            when={row.latestBackup}
                            fallback={
                              <CoverageAgeFallback
                                unknown={row.ageUnknown?.backup}
                                historyUnknown={
                                  !backupHistoryComplete() ||
                                  Boolean(row.protectionPosture?.lastSuccessfulPointAt)
                                }
                                compact={layoutMode() === 'compact'}
                                emptyTitle={
                                  row.snapshotCount > 0
                                    ? COVERAGE_SNAPSHOT_ONLY_TITLE
                                    : COVERAGE_NO_BACKUP_TITLE
                                }
                              />
                            }
                          >
                            {(artifact) => (
                              <>
                                <ProxmoxBackupAgeText
                                  artifact={artifact()}
                                  compact={layoutMode() === 'compact'}
                                />
                                <Show when={backupAgeIsListedOnly()}>
                                  <span class="block text-[10px] leading-tight whitespace-normal text-muted">
                                    <span aria-hidden="true">Listed only</span>
                                    <span class="sr-only">from the available list only</span>
                                  </span>
                                </Show>
                              </>
                            )}
                          </Show>
                        </TableCell>
                        <Show when={columnVisible('task')}>
                          <TableCell
                            class={`${
                              narrow()
                                ? 'px-0 py-1 text-[11px]'
                                : getPlatformTableCellClassForKind('text')
                            } text-base-content`}
                          >
                            <Show
                              when={layoutMode() !== 'compact'}
                              fallback={
                                <Show
                                  when={row.latestTask || row.taskCandidates?.length}
                                  fallback={<span class="block text-center text-muted">—</span>}
                                >
                                  <CompactCoverageJob task={row.latestTask} />
                                </Show>
                              }
                            >
                              <Show
                                when={row.latestTask}
                                fallback={
                                  <Show
                                    when={!row.taskCandidates?.length}
                                    fallback={
                                      <div
                                        class={`flex items-center justify-center ${cellGap()} sm:justify-start`}
                                        title={TASK_ORDER_NOTICE}
                                      >
                                        <StatusDot size="sm" variant="warning" ariaHidden />
                                        <span class="text-amber-700 dark:text-amber-300">
                                          <span class="sr-only">Latest task: </span>Unknown
                                        </span>
                                      </div>
                                    }
                                  >
                                    <span class="text-muted" title="No recent task">
                                      {COVERAGE_EMPTY_LABEL}
                                    </span>
                                  </Show>
                                }
                              >
                                {(task) => (
                                  <div class={`flex items-center ${cellGap()}`}>
                                    <StatusDot
                                      size="sm"
                                      variant={taskWordVariant(task().label)}
                                      title={task().label}
                                      ariaHidden
                                    />
                                    <span
                                      class={`whitespace-normal wrap-anywhere ${statusWordToneClass(
                                        taskWordVariant(task().label),
                                      )}`}
                                    >
                                      {task().label}
                                    </span>
                                  </div>
                                )}
                              </Show>
                            </Show>
                          </TableCell>
                        </Show>
                      </TableRow>
                      <Show when={isExpanded()}>
                        <InlineDetailTableRow
                          ref={(row) => props.retainInspectionFocus?.(row)}
                          cellId={detailRowId()}
                          class=""
                          colspan={columnCount()}
                          data-inline-detail-for={row.key}
                        >
                          <InlineDetailPanel
                            testId="proxmox-coverage-detail"
                            detailFor={row.key}
                            title={row.workload.name || row.workload.label}
                            status={{
                              variant: effectivePostureVariant(),
                              label: staleNotice()
                                ? `${getWorkloadRecoveryPostureLabel(row.posture)} · ${staleNotice()!.badge}`
                                : getWorkloadRecoveryPostureLabel(row.posture),
                            }}
                            summary={explanation()}
                            actions={
                              <div class="flex flex-wrap items-center gap-2">
                                <Show
                                  when={
                                    props.onToggleExclude &&
                                    !row.isOrphaned &&
                                    Boolean(row.workload.resourceId)
                                  }
                                >
                                  <Button
                                    variant="secondary"
                                    size="sm"
                                    disabled={props.savingExclusionKey != null}
                                    aria-busy={
                                      props.savingExclusionKey === row.key ? 'true' : undefined
                                    }
                                    data-coverage-exclude-toggle={
                                      row.posture === 'excluded' ? 'include' : 'exclude'
                                    }
                                    onClick={() =>
                                      props.onToggleExclude?.(row, row.posture !== 'excluded')
                                    }
                                  >
                                    {props.savingExclusionKey === row.key
                                      ? 'Saving…'
                                      : row.posture === 'excluded'
                                        ? 'Include in coverage'
                                        : 'Exclude from coverage'}
                                  </Button>
                                  <Show
                                    when={
                                      props.savingExclusionKey != null &&
                                      props.savingExclusionKey !== row.key
                                    }
                                  >
                                    <span role="status" class="text-xs text-muted">
                                      Saving another row…
                                    </span>
                                  </Show>
                                </Show>
                                <RecordOwnerLink
                                  subject={proxmoxBackupWorkloadSubject(row.workload)}
                                />
                              </div>
                            }
                            sections={[]}
                            onClose={() => props.onToggleExpand(row.key)}
                          >
                            <Show when={props.exclusionError?.key === row.key}>
                              <InlineNotice
                                tone="warning"
                                role="alert"
                                class="text-xs whitespace-normal wrap-anywhere"
                                data-coverage-exclusion-error
                              >
                                {props.exclusionError!.message}
                              </InlineNotice>
                            </Show>
                            <BackupStaleDrawerNotice
                              notice={staleNotice()}
                              lead={
                                staleNotice()?.kind === 'collection-error'
                                  ? 'Poll failed.'
                                  : 'Readings are stale.'
                              }
                              attr="coverage"
                            />
                            <Show when={row.latestTask?.label === 'Failed'}>
                              <InlineNotice
                                tone="warning"
                                role="status"
                                class="text-xs whitespace-normal wrap-anywhere"
                                data-coverage-failed-task
                              >
                                Last backup job failed:{' '}
                                {row.latestTask?.error?.trim() || 'no error reported'}
                              </InlineNotice>
                            </Show>
                            <Show
                              when={
                                isFeatureAvailable('backupAvailability') &&
                                row.latestTask?.label !== 'Running' &&
                                row.latestTask
                              }
                            >
                              {(task) => (
                                <BackupAvailabilityComparison
                                  task={task()}
                                  newestBackupMs={row.latestBackup?.createdMs}
                                />
                              )}
                            </Show>
                            <Show when={row.latestBackup}>
                              {(backup) => (
                                <p
                                  class="flex min-w-0 flex-wrap items-baseline gap-x-1.5 gap-y-0.5 text-xs text-muted"
                                  data-coverage-newest-backup
                                >
                                  <span>
                                    {backupAgeIsListedOnly()
                                      ? 'Newest listed backup'
                                      : 'Newest backup'}
                                  </span>
                                  <ProxmoxBackupAgeText artifact={backup()} />
                                  <span class="min-w-0 text-base-content wrap-anywhere">
                                    {backup().location}
                                  </span>
                                </p>
                              )}
                            </Show>
                            <Show when={props.evidenceLocationLabel}>
                              {(label) => (
                                <InlineNotice
                                  tone="info"
                                  role="note"
                                  aria-label="Restore point scope"
                                  class="text-xs whitespace-normal wrap-anywhere"
                                >
                                  Restore points: {label()}. Protection assessments and task history
                                  cover the whole workload, not just this location.
                                </InlineNotice>
                              )}
                            </Show>
                            <div class="overflow-hidden rounded-sm border border-border bg-surface">
                              <Show
                                when={evidence().length > 0}
                                fallback={
                                  <InlineNotice
                                    tone={
                                      row.posture === 'unprotected' || row.posture === 'attention'
                                        ? 'warning'
                                        : 'info'
                                    }
                                    role="status"
                                    class="text-xs"
                                  >
                                    {!backupHistoryComplete()
                                      ? 'Restore-point history is not confirmed complete. Missing entries do not mean no backups exist.'
                                      : 'No restore-point details are visible in the current list. The protection status above may use previously recorded evidence.'}
                                  </InlineNotice>
                                }
                              >
                                <div class="flex items-center justify-between gap-2 bg-surface-alt px-2 py-1 text-[10px] font-semibold uppercase tracking-wide text-muted">
                                  <span>Restore points</span>
                                  <Show when={row.artifacts.length > evidence().length}>
                                    <span class="normal-case tracking-normal">
                                      Showing {evidence().length} of {row.artifacts.length}
                                    </span>
                                  </Show>
                                </div>
                                <Show when={undatedCount() > 0}>
                                  <p class="px-2 py-2 text-[11px] leading-snug text-amber-700 dark:text-amber-300 whitespace-normal wrap-anywhere">
                                    {undatedCount()}{' '}
                                    {undatedCount() === 1 ? 'entry has' : 'entries have'} an
                                    unavailable or future date. These entries cannot be placed in
                                    time.
                                    <Show when={row.artifacts.length > evidence().length}>
                                      {' '}
                                      The preview includes a sample from each affected source and
                                      state.
                                    </Show>
                                  </p>
                                </Show>
                                <PlatformDetailTable class="table-fixed text-[11px]">
                                  <PlatformDetailTableHeader>
                                    <TableHead class={getPlatformTableHeadClassForKind('name')}>
                                      Source
                                    </TableHead>
                                    <Show
                                      when={isCoverageEvidenceColumnVisible(
                                        layoutMode(),
                                        'location',
                                      )}
                                    >
                                      <TableHead class={getPlatformTableHeadClassForKind('text')}>
                                        Location
                                      </TableHead>
                                    </Show>
                                    <TableHead
                                      class={getPlatformTableHeadClassForKind('numeric-value')}
                                    >
                                      {PROXMOX_BACKUP_COLUMN_LABELS.created}
                                    </TableHead>
                                    <Show
                                      when={isCoverageEvidenceColumnVisible(layoutMode(), 'size')}
                                    >
                                      <TableHead
                                        class={getPlatformTableHeadClassForKind('numeric-value')}
                                      >
                                        Size
                                      </TableHead>
                                    </Show>
                                    <TableHead class={getPlatformTableHeadClassForKind('badge')}>
                                      State
                                    </TableHead>
                                  </PlatformDetailTableHeader>
                                  <PlatformDetailTableBody class="divide-border-subtle">
                                    <For each={evidence()}>
                                      {(artifact) => {
                                        const open = () => openPoints().has(artifact.id);
                                        return (
                                          <>
                                            <TableRow
                                              {...getPlatformResourceDetailRowInteractionProps({
                                                expanded: open(),
                                                onToggle: () => togglePoint(artifact.id),
                                              })}
                                              data-coverage-evidence-point={artifact.id}
                                            >
                                              <TableCell
                                                class={getPlatformTableCellClassForKind('name')}
                                              >
                                                <div class="flex min-w-0 items-center gap-1.5">
                                                  <PlatformResourceDetailToggleButton
                                                    expanded={open()}
                                                    resourceLabel={`${artifact.sourceLabel} ${artifact.nativeId}`}
                                                    hideWhenRowTappableOnMobile={false}
                                                    onToggle={() => togglePoint(artifact.id)}
                                                  />
                                                  <div class="shrink-0">
                                                    <ArtifactSourceIdentity artifact={artifact} />
                                                  </div>
                                                </div>
                                              </TableCell>
                                              <Show
                                                when={isCoverageEvidenceColumnVisible(
                                                  layoutMode(),
                                                  'location',
                                                )}
                                              >
                                                <TableCell
                                                  class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                                                >
                                                  <span
                                                    class="block truncate"
                                                    title={artifact.location}
                                                    data-coverage-evidence-location
                                                  >
                                                    {artifact.location}
                                                  </span>
                                                </TableCell>
                                              </Show>
                                              <TableCell
                                                class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                                              >
                                                <ProxmoxBackupAgeText artifact={artifact} />
                                              </TableCell>
                                              <Show
                                                when={isCoverageEvidenceColumnVisible(
                                                  layoutMode(),
                                                  'size',
                                                )}
                                              >
                                                <TableCell
                                                  class={`${getPlatformTableCellClassForKind('numeric-value')} tabular-nums text-base-content`}
                                                >
                                                  {artifact.size && artifact.size > 0
                                                    ? formatPlatformTableBytesValue(artifact.size)
                                                    : artifact.running
                                                      ? 'In progress'
                                                      : 'Unknown size'}
                                                </TableCell>
                                              </Show>
                                              <TableCell
                                                class={getPlatformTableCellClassForKind('badge')}
                                              >
                                                <ArtifactStateBadge
                                                  artifact={artifact}
                                                  label={artifactStateLabel(artifact)}
                                                />
                                              </TableCell>
                                            </TableRow>
                                            <Show when={open()}>
                                              <TableRow>
                                                <TableCell
                                                  class="whitespace-normal"
                                                  colspan={evidenceColumnCount()}
                                                >
                                                  {coverageRestorePointDetails(artifact)}
                                                </TableCell>
                                              </TableRow>
                                            </Show>
                                          </>
                                        );
                                      }}
                                    </For>
                                  </PlatformDetailTableBody>
                                </PlatformDetailTable>
                              </Show>
                              <Show
                                when={
                                  row.artifacts.length > COVERAGE_RESTORE_EVIDENCE_PAGE_SIZE ||
                                  evidenceLimit() > COVERAGE_RESTORE_EVIDENCE_PAGE_SIZE
                                }
                              >
                                <div class="border-t border-border px-2 py-2">
                                  <button
                                    type="button"
                                    class={`min-h-10 rounded-sm px-2 py-1 text-xs font-medium focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 ${
                                      evidence().length < row.artifacts.length
                                        ? 'text-blue-600 hover:bg-surface-hover dark:text-blue-400'
                                        : 'cursor-default text-muted'
                                    }`}
                                    aria-disabled={evidence().length >= row.artifacts.length}
                                    onClick={() => {
                                      if (evidence().length < row.artifacts.length)
                                        setEvidenceLimit(
                                          evidence().length + COVERAGE_RESTORE_EVIDENCE_PAGE_SIZE,
                                        );
                                    }}
                                  >
                                    <Show
                                      when={evidence().length < row.artifacts.length}
                                      fallback={
                                        <>
                                          All {evidence().length} restore{' '}
                                          {evidence().length === 1 ? 'point' : 'points'} shown
                                        </>
                                      }
                                    >
                                      Show{' '}
                                      {Math.min(
                                        COVERAGE_RESTORE_EVIDENCE_PAGE_SIZE,
                                        row.artifacts.length - evidence().length,
                                      )}{' '}
                                      more restore points
                                    </Show>
                                  </button>
                                </div>
                              </Show>
                            </div>
                            <ResourceDetailDrawerSupportDisclosure
                              title="More details"
                              expanded={moreDetails()}
                              onToggle={() => setMoreDetails((value) => !value)}
                              showLabel="Show"
                              hideLabel="Hide"
                              contentClass="mt-2 space-y-3"
                              dataTestId="coverage-more-details"
                              accessibleSubject="more details"
                              contentId={`${detailRowId()}-more`}
                            >
                              <DetailSectionTable
                                sections={buildCoverageDetailSections(row)}
                                wrapValues
                              />
                              <CoverageTaskCandidates tasks={row.taskCandidates ?? []} />
                            </ResourceDetailDrawerSupportDisclosure>
                          </InlineDetailPanel>
                        </InlineDetailTableRow>
                      </Show>
                    </>
                  );
                }}
              </PlatformWindowedRows>
            </>
          }
        />
      </div>
    </Show>
  );
}
