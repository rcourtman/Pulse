import { Show, type Accessor, type JSX } from 'solid-js';
import { makeDetailRow, type DetailRow } from '@/components/shared/DetailSectionTable';
import { filterChipStatusDot } from '@/components/shared/FilterBar';
import { type FilterOption } from '@/components/shared/FilterButtonGroup';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { MetadataBadge, type MetadataBadgeTone } from '@/components/shared/MetadataBadge';
import { ProgressBar } from '@/components/shared/ProgressBar';
import { TableHead } from '@/components/shared/Table';
import { getTableSortIndicator } from '@/components/shared/tableSortPresentation';
import { WorkloadTypeBadge as SharedWorkloadTypeBadge } from '@/components/shared/WorkloadTypeBadge';
import {
  PlatformTableRelativeTimeValue,
  formatPlatformTableDateTimeValue,
  formatPlatformTableRelativeTimeValue,
} from '@/features/platformPage/sharedPlatformPage';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';

import {
  getRecoveryAgeBand,
  type RecoverableArtifact,
  type RecoveryAgeBand,
  type WorkloadReference,
} from './proxmoxBackupRecoveryModel';
import {
  getProxmoxBackupSourcePresentation,
  type ProxmoxBackupSourceKind,
} from './proxmoxBackupSourcePresentation';
import type {
  CoverageFilterValue,
  RecoverableFilterValue,
  SnapshotFilterValue,
} from './proxmoxBackupsTableModel';

// Shared presentational pieces for the Proxmox backups tabs: filter option
// catalogs and the small row/header components reused across the coverage,
// restore-points, source-detail, and job-history tables. Kept separate from
// the orchestrating ProxmoxBackupsTable so each sub-view can import only what
// it renders.

// A keyed DOM move can blur a retained row control without retiring its owner.
// Both backup views share the same bounded restoration and no-steal rules.
export function retainBackupTableFocus(table: HTMLElement | undefined): void {
  const active = document.activeElement;
  if (!(active instanceof HTMLElement) || !table?.contains(active)) return;
  let redirected = false;
  const cancel = () => {
    redirected = true;
  };
  document.addEventListener('focusin', cancel, true);
  queueMicrotask(() => {
    document.removeEventListener('focusin', cancel, true);
    if (
      !redirected &&
      active.isConnected &&
      table.contains(active) &&
      document.activeElement === document.body
    ) {
      active.focus({ preventScroll: true });
    }
  });
}

const PROXMOX_BACKUP_METADATA_BADGE_PROPS = { size: 'xs', shape: 'rounded' } as const;

export const PROXMOX_BACKUP_COLUMN_LABELS = {
  targetId: 'Target ID',
  created: 'Created',
  details: 'Details',
} as const;

// This is the guest's PVE scope, not the connection reading its backup.
// Unmatched PBS evidence has no known PVE owner; its reader or namespace
// must never fill that gap. Host backups do not imply a PVE guest at all.
export const getBackupWorkloadPVEConnection = (workload: WorkloadReference): string | undefined =>
  workload.type === 'vm' || workload.type === 'ct'
    ? workload.instance?.trim() || 'Not reported'
    : undefined;

// Missing guest placement is explicit in both detail views. Backup repository
// and namespace hints are not PVE nodes; host backups have no guest placement.
export const getBackupWorkloadNodeLabel = (workload: WorkloadReference): string | undefined =>
  workload.node?.trim() ||
  (workload.type === 'vm' || workload.type === 'ct' ? 'Not reported' : undefined);

export const getBackupWorkloadDisclosureLabel = (workload: WorkloadReference): string => {
  const connection = getBackupWorkloadPVEConnection(workload);
  return connection ? `${workload.label} · PVE connection: ${connection}` : workload.label;
};

const recoveryAgeClassByBand: Record<RecoveryAgeBand, string> = {
  current: 'text-emerald-700 dark:text-emerald-300',
  aging: 'text-amber-700 dark:text-amber-300',
  stale: 'text-red-600 dark:text-red-300',
  unknown: 'text-amber-700 dark:text-amber-300',
};

const recoveryAgeTitleByBand: Record<RecoveryAgeBand, string> = {
  current: 'Current backup age',
  aging: 'Aging backup age',
  stale: 'Stale backup age',
  unknown: 'Restore-point date is unavailable or in the future. Its age is unknown.',
};

export const ARCHIVE_STATUS_FILTERS: FilterOption<
  'all' | 'protected' | 'verified' | 'unverified'
>[] = [
  { value: 'all', label: 'All' },
  {
    value: 'protected',
    label: 'Protected',
    tone: 'info',
    leading: filterChipStatusDot('bg-blue-500'),
  },
  {
    value: 'verified',
    label: 'Verified',
    tone: 'success',
    leading: filterChipStatusDot('bg-emerald-500'),
  },
  {
    value: 'unverified',
    label: 'Unverified',
    tone: 'warning',
    leading: filterChipStatusDot('bg-amber-500'),
  },
];

export const PBS_STATUS_FILTERS: FilterOption<'all' | 'protected' | 'verified' | 'unverified'>[] = [
  { value: 'all', label: 'All' },
  {
    value: 'protected',
    label: 'Protected',
    tone: 'info',
    leading: filterChipStatusDot('bg-blue-500'),
  },
  {
    value: 'verified',
    label: 'Verified',
    tone: 'success',
    leading: filterChipStatusDot('bg-emerald-500'),
  },
  {
    value: 'unverified',
    label: 'Unverified',
    tone: 'warning',
    leading: filterChipStatusDot('bg-amber-500'),
  },
];

export const TASK_STATUS_FILTERS: FilterOption<'all' | 'ok' | 'failed' | 'running'>[] = [
  { value: 'all', label: 'All' },
  { value: 'ok', label: 'OK', tone: 'success', leading: filterChipStatusDot('bg-emerald-500') },
  { value: 'failed', label: 'Failed', tone: 'danger', leading: filterChipStatusDot('bg-red-500') },
  { value: 'running', label: 'Running', tone: 'info', leading: filterChipStatusDot('bg-blue-500') },
];

export const COVERAGE_FILTERS: FilterOption<CoverageFilterValue>[] = [
  { value: 'all', label: 'All' },
  {
    value: 'attention',
    label: 'Attention',
    tone: 'warning',
    leading: filterChipStatusDot('bg-amber-500'),
  },
  {
    value: 'protected',
    label: 'Protected',
    tone: 'success',
    leading: filterChipStatusDot('bg-emerald-500'),
  },
  {
    value: 'unprotected',
    label: 'Unprotected',
    tone: 'danger',
    leading: filterChipStatusDot('bg-red-500'),
  },
  {
    value: 'unknown',
    label: 'Unknown',
    leading: filterChipStatusDot('bg-base-content/40'),
  },
];

const recoverableSourceFilterOption = (
  value: ProxmoxBackupSourceKind,
): FilterOption<RecoverableFilterValue> => {
  const presentation = getProxmoxBackupSourcePresentation(value);
  return {
    value,
    label: presentation.filterLabel,
    ariaLabel: presentation.filterAriaLabel,
    compactLabel: presentation.compactFilterLabel,
    title: presentation.filterTitle,
    tone: 'info',
    leading: filterChipStatusDot(presentation.timelineSwatchClassName),
  };
};

export const RECOVERABLE_FILTERS: FilterOption<RecoverableFilterValue>[] = [
  { value: 'all', label: 'All' },
  recoverableSourceFilterOption('pbs'),
  recoverableSourceFilterOption('archive'),
  recoverableSourceFilterOption('snapshot'),
  {
    value: 'verified',
    label: 'Verified',
    tone: 'success',
    leading: filterChipStatusDot('bg-emerald-500'),
  },
  {
    value: 'unverified',
    label: 'Unverified',
    tone: 'warning',
    leading: filterChipStatusDot('bg-amber-500'),
  },
];

export const SNAPSHOT_FILTERS: FilterOption<SnapshotFilterValue>[] = [
  { value: 'all', label: 'All' },
  {
    value: 'recent',
    label: 'Recent ≤30d',
    tone: 'success',
    leading: filterChipStatusDot('bg-emerald-500'),
  },
  {
    value: 'stale',
    label: 'Stale >30d',
    tone: 'warning',
    leading: filterChipStatusDot('bg-amber-500'),
  },
  {
    value: 'with-ram',
    label: 'With RAM',
    tone: 'info',
    leading: filterChipStatusDot('bg-violet-500'),
  },
];

// Canonical row metric bar — same shape as Storage's usage bar, Ceph's
// pool usage bar, and Workloads' MetricBar: a full-cell-width
// ProgressBar with the value text overlaid on top of the fill. The
// shared `ProgressBar` primitive (foreignObject-based fill that clips
// the label) is the one source of truth for this pattern in Pulse, so
// the Backups tabs read identically to the rest of the app.
export function RowMetricBar(props: {
  valuePct: number;
  fillClass: string;
  label: string;
  tooltip?: string;
}) {
  return (
    <div
      class="metric-text relative h-4 w-full min-w-20 overflow-hidden"
      title={props.tooltip ?? props.label}
    >
      <ProgressBar
        value={props.valuePct}
        class="h-full"
        fillClass={props.fillClass}
        label={
          <span class="absolute inset-0 flex items-center justify-center text-[10px] font-medium leading-none text-base-content tabular-nums">
            <span class="max-w-full truncate px-1 text-center">{props.label}</span>
          </span>
        }
      />
    </div>
  );
}

// Phone columns are too narrow for "18h ago", so the compact form drops the
// suffix ("18h", "now") and keeps the full age band and timestamp on hover.
export function formatCompactBackupAge(createdAt: string, now?: number): string {
  const relative = formatPlatformTableRelativeTimeValue(createdAt, { now });
  if (relative === 'just now') return 'now';
  return relative.replace(/ ago$/, '');
}

export function ProxmoxBackupAgeText(props: { artifact: RecoverableArtifact; compact?: boolean }) {
  // Backup rows stay mounted while an artifact's creation time never changes,
  // so the age and its freshness band both read the shared clock.
  const now = useRelativeTimeNow();
  const band = () => getRecoveryAgeBand(props.artifact.createdMs, now());
  const title = () => {
    if (band() === 'unknown') return recoveryAgeTitleByBand.unknown;
    const parts = [recoveryAgeTitleByBand[band()], props.artifact.createdAt].filter(Boolean);
    return parts.join(' · ');
  };

  return (
    <span
      class={`font-semibold tabular-nums ${recoveryAgeClassByBand[band()]}`}
      classList={{ 'text-[10px]': props.compact && band() === 'unknown' }}
      title={title()}
      aria-label={band() === 'unknown' ? `Unknown age. ${title()}` : undefined}
    >
      <Show when={band() !== 'unknown'} fallback="Unknown">
        <Show
          when={props.compact}
          fallback={<PlatformTableRelativeTimeValue value={props.artifact.createdAt} />}
        >
          {formatCompactBackupAge(props.artifact.createdAt, now())}
        </Show>
      </Show>
    </span>
  );
}

// A restore point's date as a person reads it. Coverage and By date share this
// so one point never reads two ways.
export const artifactCreatedLabel = (artifact: Pick<RecoverableArtifact, 'createdMs'>): string =>
  artifact.createdMs === undefined
    ? 'Unknown'
    : formatPlatformTableDateTimeValue(artifact.createdMs, {
        dateTimeFormat: { year: 'numeric', second: '2-digit', timeZoneName: 'short' },
      });

// A usable date reads as Created, with the provider's exact value on hover.
// Unknown would hide what the source sent, so only an unusable or missing date
// needs its literal text.
export const artifactDateRows = (artifact: RecoverableArtifact): Array<DetailRow | null> => [
  makeDetailRow(PROXMOX_BACKUP_COLUMN_LABELS.created, artifactCreatedLabel(artifact), {
    tone: artifact.createdMs === undefined ? 'warning' : undefined,
    ...(artifact.createdMs !== undefined && artifact.createdAt
      ? { title: artifact.createdAt }
      : {}),
  }),
  artifact.createdMs === undefined
    ? makeDetailRow('Reported date', artifact.createdAt || 'Not reported', { wrap: true })
    : null,
];

// Short state label for a recoverable artifact, paired with ArtifactStateBadge
// for colour. Prune retention is not verification or workload protection.
export function artifactStateLabel(artifact: RecoverableArtifact): string {
  if (artifact.sourceKind === 'snapshot') {
    return getProxmoxBackupSourcePresentation('snapshot').stateFallbackLabel;
  }
  // Runtime/terminal incompleteness outranks every completed-artifact state.
  if (artifact.running) return 'Running';
  if (artifact.failed) return 'Failed';
  if (artifact.verified === true) return 'Verified';
  if (artifact.verified === false) return 'Unverified';
  if (artifact.protected) return 'Kept';
  return getProxmoxBackupSourcePresentation(artifact.sourceKind).stateFallbackLabel;
}

const artifactStateTone = (artifact: RecoverableArtifact): MetadataBadgeTone => {
  if (artifact.running) return 'info';
  if (artifact.failed) return 'danger';
  if (artifact.sourceKind === 'snapshot') return 'indigo';
  if (artifact.verified === true) return 'success';
  if (artifact.verified === false) return 'warning';
  if (artifact.protected) return 'info';
  return 'muted';
};

export function ArtifactStateBadge(props: { artifact: RecoverableArtifact; label: string }) {
  // Coverage reconciles same-ID points in place. Derive tone inside the
  // reactive JSX so new verification/activity evidence cannot retain a
  // mounted badge's old health cue while its wording changes.
  return (
    <MetadataBadge
      {...PROXMOX_BACKUP_METADATA_BADGE_PROPS}
      tone={artifactStateTone(props.artifact)}
      title={
        props.artifact.protected
          ? 'Kept when pruning. This does not establish verification or workload protection.'
          : undefined
      }
    >
      {props.label}
    </MetadataBadge>
  );
}

// Table rows keep the label on one line; a drawer passes `wrap` so a long
// snapshot or archive name stays readable on a phone, which cannot hover.
export function ArtifactSourceBadge(props: { artifact: RecoverableArtifact; wrap?: boolean }) {
  const presentation = () => getProxmoxBackupSourcePresentation(props.artifact.sourceKind);
  const title = () => props.artifact.sourceTitle ?? presentation().sourceTitle;

  return (
    <MetadataBadge
      {...PROXMOX_BACKUP_METADATA_BADGE_PROPS}
      tone={presentation().badgeTone}
      title={title()}
      wrap={props.wrap}
    >
      {props.artifact.sourceLabel}
    </MetadataBadge>
  );
}

// True when the listed values name more than one distinct connection, so a
// connection label would tell same-named workloads or repositories apart.
// Undefined means the row has no such connection at all (a host backup).
export const hasMultipleConnections = (values: readonly (string | undefined)[]): boolean =>
  new Set(values.filter((value) => value !== undefined).map((value) => value.trim())).size > 1;

// A provider kind and a repository name do not identify a backup's origin:
// separate connections can both contain "main". Drawers wrap the full
// connection. Table rows stay on one line and name the connection only when
// the rows span more than one, since a single connection disambiguates nothing.
export function ArtifactSourceIdentity(props: {
  artifact: RecoverableArtifact;
  wrap?: boolean;
  showConnection?: boolean;
}) {
  const connection = () => props.artifact.locationConnection || 'Unknown connection';
  return (
    <Show
      when={props.wrap}
      fallback={
        <div class="flex min-w-0 items-center gap-1.5" title={`Connection: ${connection()}`}>
          <ArtifactSourceBadge artifact={props.artifact} />
          <Show when={props.showConnection}>
            <span class="min-w-0 truncate text-muted" data-backup-source-connection>
              <span class="sr-only">Connection: </span>
              {connection()}
            </span>
          </Show>
        </div>
      }
    >
      <ArtifactSourceWrappedIdentity artifact={props.artifact} connection={connection()} />
    </Show>
  );
}

function ArtifactSourceWrappedIdentity(props: {
  artifact: RecoverableArtifact;
  connection: string;
}) {
  const connection = () => props.connection;
  return (
    <div class="min-w-0 space-y-0.5">
      <ArtifactSourceBadge artifact={props.artifact} wrap />
      <span
        class="block whitespace-normal text-muted leading-snug wrap-anywhere"
        title={`Connection: ${connection()}`}
        data-backup-source-connection
      >
        <span class="sr-only">Connection: </span>
        {connection()}
      </span>
    </div>
  );
}

const proxmoxBackupWorkloadBadgeType = (
  type: WorkloadReference['type'],
): string | null | undefined => {
  if (type === 'ct') return 'system-container';
  if (type === 'host') return 'agent';
  return type === 'unknown' ? undefined : type;
};

const proxmoxBackupWorkloadBadgeTitle = (type: WorkloadReference['type']): string | undefined => {
  if (type === 'host') return 'Host backup';
  return undefined;
};

export function ProxmoxBackupWorkloadTypeBadge(props: {
  type: WorkloadReference['type'];
  label: string;
}) {
  return (
    <SharedWorkloadTypeBadge
      type={proxmoxBackupWorkloadBadgeType(props.type)}
      label={props.label}
      title={proxmoxBackupWorkloadBadgeTitle(props.type)}
    />
  );
}

// Sortable column header — matches the shared active-only table pattern.
// Clicking an inactive column sorts it with the supplied default direction;
// clicking the active column flips direction.
// Buttons reset text-transform and letter-spacing, so a sortable header has to
// restate the header casing or it renders in sentence case beside its
// uppercase non-sortable neighbours.
const SORT_BUTTON_CLASS =
  'inline-flex min-w-0 max-w-full items-center gap-1 rounded-xs uppercase tracking-[inherit] outline-hidden transition-colors hover:text-base-content focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 focus-visible:ring-offset-surface';

export function SortableHead<K extends string>(props: {
  label: string;
  sortKey: K;
  currentSort: Accessor<K>;
  direction: Accessor<'asc' | 'desc'>;
  onSort: (key: K) => void;
  align?: 'left' | 'right' | 'center';
  headClass: string;
}) {
  const isActive = () => props.currentSort() === props.sortKey;
  const buttonAlignClass = () => {
    if (props.align === 'right') return 'justify-end';
    if (props.align === 'center') return 'justify-center';
    return 'justify-start';
  };
  const ariaLabel = () => {
    if (!isActive()) return `Sort by ${props.label}`;
    return `Sort by ${props.label} ${props.direction() === 'asc' ? 'descending' : 'ascending'}`;
  };
  return (
    <TableHead
      class={props.headClass}
      aria-sort={
        isActive() ? (props.direction() === 'asc' ? 'ascending' : 'descending') : undefined
      }
    >
      <button
        type="button"
        class={`${SORT_BUTTON_CLASS} ${buttonAlignClass()} w-full`}
        onClick={() => props.onSort(props.sortKey)}
        aria-label={ariaLabel()}
        title={ariaLabel()}
      >
        <span class="min-w-0 truncate">{props.label}</span>
        {getTableSortIndicator(isActive(), props.direction())}
      </button>
    </TableHead>
  );
}

export const NO_USABLE_SIZE_NOTE =
  'No usable size was reported. Unknown does not mean this restore point is empty.';
export const SIZE_IN_PROGRESS_NOTE = 'Size will be reported after the backup finishes.';

export function BackupStaleHeaderCue(props: {
  notice?: string | null;
  kind?: 'stale' | 'collection-error';
  attr: 'verdict' | 'jobs';
}) {
  return (
    <Show when={props.notice}>
      {(notice) => (
        <span
          class="whitespace-nowrap text-[11px] font-medium normal-case tracking-normal text-amber-800 dark:text-amber-300"
          title={notice()}
          data-backup-verdict-stale={props.attr === 'verdict' ? '' : undefined}
          data-backup-jobs-stale={props.attr === 'jobs' ? '' : undefined}
        >
          {props.kind === 'collection-error' ? '· Poll failed' : '· Stale data'}
        </span>
      )}
    </Show>
  );
}

export function BackupStaleRowCue(props: {
  notice: { badge: string; compactBadge: string; detail: string } | null;
  compact: boolean;
  attr: 'coverage' | 'recoverable';
}) {
  return (
    <Show when={props.notice}>
      {(notice) => (
        <span
          class="block whitespace-normal text-[10px] font-medium leading-tight text-amber-800 dark:text-amber-300"
          title={notice().detail}
          data-coverage-stale-cue={props.attr === 'coverage' ? '' : undefined}
          data-recoverable-stale-cue={props.attr === 'recoverable' ? '' : undefined}
        >
          {props.compact ? notice().compactBadge : notice().badge}
        </span>
      )}
    </Show>
  );
}

export function BackupStaleDrawerNotice(props: {
  notice?: { detail: string } | null;
  lead: string;
  attr: 'coverage' | 'recoverable';
}): JSX.Element {
  return (
    <Show when={props.notice}>
      {(notice) => (
        <InlineNotice
          tone="warning"
          role="status"
          class="text-xs whitespace-normal wrap-anywhere"
          data-coverage-stale-notice={props.attr === 'coverage' ? '' : undefined}
          data-recoverable-stale-notice={props.attr === 'recoverable' ? '' : undefined}
        >
          <span class="font-medium">{props.lead}</span>{' '}
          <span aria-live="off">{notice().detail}</span>
        </InlineNotice>
      )}
    </Show>
  );
}
