import { For, Show, createMemo, type Accessor, type JSX } from 'solid-js';

import { Button } from '@/components/shared/Button';
import {
  InlineDetailPanel,
  compactDetailRows,
  compactDetailSections,
  makeDetailRow,
  type DetailSection,
} from '@/components/shared/DetailSectionTable';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { TableCell, TableHead, TableRow } from '@/components/shared/Table';
import type { StatusIndicator } from '@/utils/status';
import {
  getRecoveryFullDateLabel,
  recoveryDateKeyFromTimestamp,
} from '@/utils/recoveryDatePresentation';
import {
  formatPlatformTableBytesValue,
  getPlatformTableCellClassForKind,
  getPlatformTableHeadClassForKind,
  PlatformTableEmptyState,
  PlatformTableShell,
} from '@/features/platformPage/sharedPlatformPage';
import {
  PlatformResourceDetailToggleButton,
  createPlatformResourceDetailState,
  getPlatformResourceDetailRowInteractionProps,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import { RecordOwnerLink } from '@/features/platformPage/RecordOwnerLink';
import { useObservedElementWidth } from '@/hooks/useObservedElementWidth';

import type { RecoverableArtifact } from './proxmoxBackupRecoveryModel';
import type { RecoverableSortKey } from './proxmoxBackupsTableModel';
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
  RowMetricBar,
  SortableHead,
  retainBackupTableFocus,
  artifactCreatedLabel,
  artifactDateRows,
  artifactStateLabel,
  getBackupWorkloadPVEConnection,
  getBackupWorkloadNodeLabel,
  getBackupWorkloadDisclosureLabel,
  hasMultipleConnections,
} from './proxmoxBackupsTableShared';
import {
  getRecoverableColumns,
  getRecoverableColumnWidthStyle,
  getRecoverableLayoutForContainer,
  type RecoverableColumnId,
} from './proxmoxBackupsTablePresentation';
import { getProxmoxBackupSourcePresentation } from './proxmoxBackupSourcePresentation';
import { proxmoxBackupWorkloadSubject } from './proxmoxBackupWorkloadSubject';
import type { BackupStaleNotice } from './proxmoxBackupStaleness';
import { PlatformWindowedRows } from '@/features/platformPage/PlatformWindowedRows';

// Flat recoverable-artifact table. Parent state owns filtering, sorting, and
// date/source facets; optional day grouping is presentation only.

interface DayGroup {
  key: string;
  label: string;
  items: RecoverableArtifact[];
}

type RecoverableTableItem =
  | { kind: 'day'; key: string; label: string; count: number }
  | { kind: 'artifact'; key: string; artifact: RecoverableArtifact };

function groupByDay(artifacts: readonly RecoverableArtifact[]): DayGroup[] {
  const groups: DayGroup[] = [];
  let current: DayGroup | undefined;
  for (const artifact of artifacts) {
    const key =
      artifact.createdMs === undefined
        ? 'unknown'
        : recoveryDateKeyFromTimestamp(artifact.createdMs);
    if (!current || current.key !== key) {
      current = {
        key,
        label: key === 'unknown' ? 'Unknown date' : getRecoveryFullDateLabel(key),
        items: [],
      };
      groups.push(current);
    }
    current.items.push(artifact);
  }
  return groups;
}

// The drawer dot repeats the row's State badge: the same states, the same colours.
const artifactStateIndicator = (artifact: RecoverableArtifact): StatusIndicator => {
  const label = artifactStateLabel(artifact);
  if (artifact.running) return { variant: 'info', label };
  if (artifact.failed) return { variant: 'danger', label };
  if (artifact.sourceKind === 'snapshot') return { variant: 'info', label };
  if (artifact.verified === true) return { variant: 'success', label };
  if (artifact.verificationFailed) return { variant: 'danger', label };
  if (artifact.verified === false) return { variant: 'warning', label };
  if (artifact.protected) return { variant: 'info', label };
  return { variant: 'muted', label };
};

const artifactVerificationText = (artifact: RecoverableArtifact): string => {
  if (artifact.verified === true) return 'Verified';
  if (artifact.verificationFailed) return 'Failed';
  if (artifact.verified === false) return 'Not verified';
  return artifact.sourceKind === 'snapshot' ? '' : 'Not reported';
};

// A dated feed can contain many points for the same workload. Name the point,
// not just its owner: source, repository scope and native ID also distinguish
// tied/unknown dates without inventing an order or using an unstable row index.
const artifactDisclosureLabel = (artifact: RecoverableArtifact): string =>
  [
    getBackupWorkloadDisclosureLabel(artifact.workload),
    getProxmoxBackupSourcePresentation(artifact.sourceKind).detailFallbackLabel,
    `Created: ${artifactCreatedLabel(artifact)}`,
    `Backup connection: ${artifact.locationConnection || 'Not reported'}`,
    `Location: ${artifact.location}`,
    `Identifier: ${artifact.nativeId}`,
  ].join(' · ');

// State badges report provider evidence, not a tested recovery. Keep those
// limits beside the open point's state, where keyboard and touch readers can
// read them without hovering a badge or leaving for workload coverage.
const artifactEvidenceLimit = (artifact: RecoverableArtifact): string => {
  if (artifact.sourceKind === 'snapshot' && artifact.running) {
    return `Proxmox has not finished ${artifact.snapState === 'delete' ? 'deleting' : 'creating'} this guest snapshot, so it cannot be rolled back to. If no snapshot task is running, the task was interrupted.`;
  }
  if (artifact.sourceKind === 'snapshot') {
    return "This guest snapshot shares the guest's storage. It is not a separate backup and does not count towards backup protection.";
  }
  if (artifact.running) {
    return 'This backup is incomplete and may still be in progress. It is not a completed restore point.';
  }
  if (artifact.failed) {
    return 'No current writer is reported for this incomplete backup. It is not a completed restore point.';
  }
  if (artifact.verified === true) {
    return "Verified is the provider's reported backup check, not a tested restore.";
  }
  if (artifact.verificationFailed) {
    return 'Proxmox Backup Server checked this backup and the check failed. Some of its data may be missing or damaged, so a restore may not work.';
  }
  return artifact.verified === false
    ? 'This backup is not reported as verified. Its presence does not establish a successful restore.'
    : 'Backup verification is not reported. Its presence does not establish a successful restore.';
};

// Size and provider identifiers remain progressive detail. Workload and
// repository identity must also be readable before choosing a point on a phone.
const buildRecoverableDetailSections = (artifact: RecoverableArtifact): DetailSection[] => {
  const source = getProxmoxBackupSourcePresentation(artifact.sourceKind);
  const hasSize = artifact.size && artifact.size > 0;
  return compactDetailSections([
    {
      label: 'Restore point',
      rows: compactDetailRows([
        makeDetailRow('Source', source.detailFallbackLabel, {
          title: artifact.sourceTitle ?? source.sourceTitle,
        }),
        makeDetailRow('Connection', artifact.locationConnection || 'Not reported', { wrap: true }),
        makeDetailRow('Location', artifact.location, { wrap: true }),
        ...artifactDateRows(artifact),
        makeDetailRow(
          'Size',
          hasSize
            ? formatPlatformTableBytesValue(artifact.size)
            : artifact.running
              ? 'In progress'
              : 'Unknown size',
          { tone: hasSize ? undefined : 'muted' },
        ),
      ]),
      footerContent: (
        <Show when={!hasSize}>
          <p class="whitespace-normal text-[11px] leading-snug text-muted wrap-anywhere">
            {artifact.running ? SIZE_IN_PROGRESS_NOTE : NO_USABLE_SIZE_NOTE}
          </p>
        </Show>
      ),
    },
    {
      label: 'State',
      rows: compactDetailRows([
        makeDetailRow('State', artifactStateLabel(artifact)),
        makeDetailRow('Verification', artifactVerificationText(artifact), {
          tone: artifact.verificationFailed
            ? 'danger'
            : artifact.verified === false
              ? 'warning'
              : undefined,
        }),
        makeDetailRow('Prune protection', artifact.protected ? 'Kept when pruning' : ''),
      ]),
      footerContent: (
        <div
          role="note"
          aria-label="Recovery evidence limits"
          class="space-y-1 whitespace-normal text-[11px] leading-snug text-muted wrap-anywhere"
        >
          <p>{artifactEvidenceLimit(artifact)}</p>
          <Show when={artifact.protected}>
            <p>
              Kept when pruning is a retention setting, not verification or workload protection.
            </p>
          </Show>
          <Show when={artifact.workload.type === 'vm' || artifact.workload.type === 'ct'}>
            <p>
              Backup and snapshot records do not establish that the guest has thawed or that its
              filesystems accept writes.
            </p>
          </Show>
        </div>
      ),
    },
    {
      label: 'Workload',
      rows: compactDetailRows([
        makeDetailRow('Type', artifact.workload.typeLabel),
        makeDetailRow(PROXMOX_BACKUP_COLUMN_LABELS.targetId, artifact.workload.vmid),
        makeDetailRow('Node', getBackupWorkloadNodeLabel(artifact.workload)),
        makeDetailRow('PVE connection', getBackupWorkloadPVEConnection(artifact.workload), {
          wrap: true,
        }),
      ]),
    },
    {
      label: PROXMOX_BACKUP_COLUMN_LABELS.details,
      rows: compactDetailRows([
        makeDetailRow('Identifier', artifact.nativeId, { wrap: true }),
        makeDetailRow('Metadata', artifact.detailTitle || artifact.detail, { wrap: true }),
      ]),
    },
  ]);
};

const RecoverableArtifactDetail = (props: {
  artifact: RecoverableArtifact;
  staleNotice?: BackupStaleNotice | null;
  onClose: () => void;
}): JSX.Element => {
  const source = () => getProxmoxBackupSourcePresentation(props.artifact.sourceKind);
  const status = (): StatusIndicator => {
    const base = artifactStateIndicator(props.artifact);
    if (!props.staleNotice) return base;
    return {
      variant: base.variant === 'danger' ? 'danger' : 'warning',
      label: `${base.label} · ${props.staleNotice.badge}`,
    };
  };
  return (
    <InlineDetailPanel
      testId="proxmox-recoverable-detail"
      detailFor={props.artifact.id}
      title={props.artifact.workload.name || props.artifact.workload.label}
      status={status()}
      summary={[source().detailFallbackLabel, props.artifact.location].filter(Boolean).join(' in ')}
      actions={<RecordOwnerLink subject={proxmoxBackupWorkloadSubject(props.artifact.workload)} />}
      sections={buildRecoverableDetailSections(props.artifact)}
      onClose={props.onClose}
    >
      <BackupStaleDrawerNotice
        notice={props.staleNotice}
        lead={
          props.staleNotice?.kind === 'collection-error'
            ? 'Poll failed.'
            : 'Source telemetry is stale.'
        }
        attr="recoverable"
      />
    </InlineDetailPanel>
  );
};

export function ProxmoxRecoverableTable(props: {
  artifacts: RecoverableArtifact[];
  hasAnyArtifacts: boolean;
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
  /** Replaces the generic no-match copy when a filter has a better explanation. */
  filteredEmptyTitle?: string;
  filteredEmptyDescription?: string;
  sortKey: Accessor<RecoverableSortKey>;
  sortDirection: Accessor<'asc' | 'desc'>;
  onSort: (key: RecoverableSortKey) => void;
  sizeMaxBytes: number;
  groupByDay?: boolean;
  layoutWidth?: Accessor<number | null | undefined>;
  /** Name each row's PVE connection; defaults to whether the rows span several. */
  showWorkloadConnection?: boolean;
  /** Name each row's backup source connection; defaults to whether the rows span several. */
  showSourceConnection?: boolean;
  /** Register focus retention with each row/detail's own cleanup owner. */
  retainInspectionFocus?: (content: HTMLElement) => void;
  /** Backend-authoritative stale PVE/PBS notice affecting this restore point. */
  staleNoticeForArtifact?: (artifact: RecoverableArtifact) => BackupStaleNotice | null;
  /** Resets active parent filters directly from the zero-match empty state. */
  onResetFilters?: () => void;
  /** Optional label for the empty-state reset control. */
  resetFiltersLabel?: string;
}) {
  let table: HTMLDivElement | undefined;
  const observedWidth = useObservedElementWidth();
  const layoutMode = createMemo(() => {
    const width = props.layoutWidth?.() ?? observedWidth.width();
    return typeof width === 'number' && width > 0
      ? getRecoverableLayoutForContainer(width)
      : 'full';
  });
  const visibleColumns = createMemo(() => getRecoverableColumns(layoutMode()));
  // Connection labels appear only when they tell rows apart. The page decides
  // over the whole inventory so labels do not come and go as filters narrow it.
  const showWorkloadConnection = createMemo(
    () =>
      props.showWorkloadConnection ??
      hasMultipleConnections(
        props.artifacts.map((artifact) => getBackupWorkloadPVEConnection(artifact.workload)),
      ),
  );
  const showSourceConnection = createMemo(
    () =>
      props.showSourceConnection ??
      hasMultipleConnections(props.artifacts.map((artifact) => artifact.locationConnection ?? '')),
  );
  const columnVisible = (column: RecoverableColumnId) =>
    visibleColumns().some((candidate) => candidate.id === column);
  const showDayGroups = () => props.groupByDay && props.sortKey() === 'created';
  const tableItems = createMemo<RecoverableTableItem[]>(() => {
    // Moving a retained keyed row between date groups can blur its control in
    // real browsers. Restore only owned, still-mounted focus lost by this move.
    retainBackupTableFocus(table);
    if (!showDayGroups()) {
      return props.artifacts.map((item) => ({
        kind: 'artifact',
        key: item.id,
        artifact: item,
      }));
    }

    return groupByDay(props.artifacts).flatMap((group) => [
      { kind: 'day' as const, key: group.key, label: group.label, count: group.items.length },
      ...group.items.map((item) => ({
        kind: 'artifact' as const,
        key: item.id,
        artifact: item,
      })),
    ]);
  });
  const drawer = createPlatformResourceDetailState({ idPrefix: 'proxmox-recoverable-detail' });

  const renderRow = (artifact: RecoverableArtifact): JSX.Element => {
    const staleNotice = () => props.staleNoticeForArtifact?.(artifact) ?? null;
    return (
      <>
        <TableRow
          ref={(row) => props.retainInspectionFocus?.(row)}
          {...getPlatformResourceDetailRowInteractionProps({
            expanded: drawer.isExpanded(artifact),
            onToggle: () => drawer.toggle(artifact),
            class: 'hover:bg-surface-hover',
          })}
          data-proxmox-backup-row="recoverable"
        >
          <TableCell class={`${getPlatformTableCellClassForKind('name')} text-base-content`}>
            {/* One line at every width: source, connection and location live in
              their own columns or the drawer, never stacked under the name. */}
            <div class="flex min-w-0 items-center gap-2">
              <PlatformResourceDetailToggleButton
                expanded={drawer.isExpanded(artifact)}
                resourceLabel={artifactDisclosureLabel(artifact)}
                controlsId={drawer.detailRowId(artifact)}
                hideWhenRowTappableOnMobile={false}
                class="my-0"
                onToggle={() => drawer.toggle(artifact)}
              />
              <div class="flex min-w-0 flex-1 items-baseline gap-1.5">
                <span
                  class={
                    showWorkloadConnection() && getBackupWorkloadPVEConnection(artifact.workload)
                      ? 'max-w-[72%] shrink-0 truncate font-semibold'
                      : 'truncate font-semibold'
                  }
                  title={artifact.workload.label}
                >
                  {artifact.workload.name || artifact.workload.label}
                </span>
                <Show when={!columnVisible('targetId') && artifact.workload.vmid}>
                  <span class="shrink-0 text-[10px] text-muted">
                    {artifact.workload.typeLabel} {artifact.workload.vmid}
                  </span>
                </Show>
                <Show
                  when={
                    showWorkloadConnection() && getBackupWorkloadPVEConnection(artifact.workload)
                  }
                >
                  {(connection) => (
                    <span
                      class="min-w-0 truncate text-[10px] text-muted"
                      title={`PVE connection: ${connection()}`}
                      data-backup-workload-connection
                    >
                      <span class="sr-only">PVE: </span>
                      {connection()}
                    </span>
                  )}
                </Show>
              </div>
            </div>
          </TableCell>
          <Show when={columnVisible('type')}>
            <TableCell class={`${getPlatformTableCellClassForKind('text')} text-base-content`}>
              <ProxmoxBackupWorkloadTypeBadge
                type={artifact.workload.type}
                label={artifact.workload.typeLabel}
              />
            </TableCell>
          </Show>
          <Show when={columnVisible('targetId')}>
            <TableCell
              class={`${getPlatformTableCellClassForKind('text')} text-muted font-mono text-[11px] tabular-nums`}
            >
              {artifact.workload.vmid || '—'}
            </TableCell>
          </Show>
          <Show when={columnVisible('source')}>
            <TableCell class={`${getPlatformTableCellClassForKind('text')} text-base-content`}>
              <ArtifactSourceIdentity artifact={artifact} showConnection={showSourceConnection()} />
            </TableCell>
          </Show>
          <Show when={columnVisible('location')}>
            <TableCell class={`${getPlatformTableCellClassForKind('text')} text-base-content`}>
              <span class="block truncate" title={artifact.location}>
                {artifact.location}
              </span>
            </TableCell>
          </Show>
          <TableCell
            class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
          >
            <ProxmoxBackupAgeText artifact={artifact} compact={layoutMode() === 'compact'} />
          </TableCell>
          <Show when={columnVisible('size')}>
            <TableCell
              class={`${getPlatformTableCellClassForKind('metric-bar')} text-base-content`}
            >
              <Show
                when={artifact.size && artifact.size > 0}
                fallback={
                  <span class="text-muted">
                    {artifact.running ? 'In progress' : 'Unknown size'}
                  </span>
                }
              >
                <RowMetricBar
                  valuePct={
                    props.sizeMaxBytes > 0 && artifact.size
                      ? (artifact.size / props.sizeMaxBytes) * 100
                      : 0
                  }
                  fillClass="bg-blue-500/40 dark:bg-blue-500/40"
                  label={formatPlatformTableBytesValue(artifact.size)}
                  tooltip={`${formatPlatformTableBytesValue(artifact.size)} (relative to largest artifact in view)`}
                />
              </Show>
            </TableCell>
          </Show>
          <TableCell class={`${getPlatformTableCellClassForKind('text')} text-base-content`}>
            <div class="min-w-0">
              <ArtifactStateBadge artifact={artifact} label={artifactStateLabel(artifact)} />
              <BackupStaleRowCue
                notice={staleNotice()}
                compact={layoutMode() === 'compact'}
                attr="recoverable"
              />
            </div>
          </TableCell>
          <Show when={columnVisible('details')}>
            <TableCell class={`${getPlatformTableCellClassForKind('text')} text-base-content`}>
              <span class="block truncate" title={artifact.detailTitle ?? artifact.detail}>
                {artifact.detail || '—'}
              </span>
            </TableCell>
          </Show>
        </TableRow>
        <Show when={drawer.isExpanded(artifact)}>
          <InlineDetailTableRow
            ref={(row) => props.retainInspectionFocus?.(row)}
            cellId={drawer.detailRowId(artifact)}
            class=""
            colspan={visibleColumns().length}
            data-inline-detail-for={artifact.id}
          >
            <RecoverableArtifactDetail
              artifact={artifact}
              staleNotice={staleNotice()}
              onClose={() => drawer.close(artifact)}
            />
          </InlineDetailTableRow>
        </Show>
      </>
    );
  };

  return (
    <Show
      when={props.artifacts.length > 0}
      fallback={
        <PlatformTableEmptyState
          icon={props.emptyIcon}
          title={
            !props.hasAnyArtifacts
              ? props.emptyTitle
              : (props.filteredEmptyTitle ?? 'No recoverable artifacts match current filters')
          }
          description={
            !props.hasAnyArtifacts
              ? props.emptyDescription
              : (props.filteredEmptyDescription ??
                'Adjust the search or filters to see more artifacts.')
          }
          actions={
            props.hasAnyArtifacts && props.onResetFilters ? (
              <Button variant="secondary" size="sm" onClick={props.onResetFilters}>
                {props.resetFiltersLabel ?? 'Reset filters'}
              </Button>
            ) : undefined
          }
        />
      }
    >
      <div
        ref={(element) => {
          table = element;
          observedWidth.setElement(element);
        }}
        data-proxmox-backups-table="recoverable"
        data-proxmox-backups-layout={layoutMode()}
      >
        <PlatformTableShell
          tableClass="min-w-0 table-fixed text-xs"
          colgroup={
            <colgroup>
              <For each={visibleColumns()}>
                {(column) => (
                  <col
                    style={getRecoverableColumnWidthStyle(column.id, layoutMode())}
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
                headClass={getPlatformTableHeadClassForKind('name')}
              />
              <Show when={columnVisible('type')}>
                <TableHead class={getPlatformTableHeadClassForKind('text')}>Type</TableHead>
              </Show>
              <Show when={columnVisible('targetId')}>
                <TableHead class={getPlatformTableHeadClassForKind('text')}>
                  {PROXMOX_BACKUP_COLUMN_LABELS.targetId}
                </TableHead>
              </Show>
              <Show when={columnVisible('source')}>
                <SortableHead
                  label="Source"
                  sortKey="source"
                  currentSort={props.sortKey}
                  direction={props.sortDirection}
                  onSort={props.onSort}
                  align="left"
                  headClass={getPlatformTableHeadClassForKind('text')}
                />
              </Show>
              <Show when={columnVisible('location')}>
                <SortableHead
                  label={layoutMode() === 'compact' ? 'Loc' : 'Location'}
                  sortKey="location"
                  currentSort={props.sortKey}
                  direction={props.sortDirection}
                  onSort={props.onSort}
                  align="left"
                  headClass={getPlatformTableHeadClassForKind('text')}
                />
              </Show>
              <SortableHead
                label={layoutMode() === 'compact' ? 'Age' : PROXMOX_BACKUP_COLUMN_LABELS.created}
                sortKey="created"
                currentSort={props.sortKey}
                direction={props.sortDirection}
                onSort={props.onSort}
                align="right"
                headClass={getPlatformTableHeadClassForKind('numeric-value')}
              />
              <Show when={columnVisible('size')}>
                <SortableHead
                  label="Size"
                  sortKey="size"
                  currentSort={props.sortKey}
                  direction={props.sortDirection}
                  onSort={props.onSort}
                  align="center"
                  headClass={getPlatformTableHeadClassForKind('metric-bar')}
                />
              </Show>
              <SortableHead
                label="State"
                sortKey="state"
                currentSort={props.sortKey}
                direction={props.sortDirection}
                onSort={props.onSort}
                align="left"
                headClass={getPlatformTableHeadClassForKind('text')}
              />
              <Show when={columnVisible('details')}>
                <TableHead class={getPlatformTableHeadClassForKind('text')}>
                  {PROXMOX_BACKUP_COLUMN_LABELS.details}
                </TableHead>
              </Show>
            </>
          }
          body={
            <>
              <PlatformWindowedRows
                items={tableItems}
                keyExtractor={(item) => `${item.kind}:${item.key}`}
                colSpan={visibleColumns().length}
                estimatedRowHeight={44}
                reserveScrollExtent
              >
                {(item) => (
                  <Show
                    when={item.kind === 'artifact' ? item.artifact : undefined}
                    fallback={
                      <TableRow data-proxmox-backup-row="day">
                        {/* Cell-level background is reliable across table layout engines. */}
                        <TableCell
                          colspan={visibleColumns().length}
                          class="border-t border-border bg-surface-alt px-3 py-1.5 text-[11px] font-semibold uppercase tracking-[0.14em] text-base-content"
                        >
                          {item.kind === 'day' ? item.label : ''}{' '}
                          <span class="ml-2 normal-case tracking-normal text-muted">
                            {item.kind === 'day' ? item.count : 0}{' '}
                            {item.kind === 'day' && item.count === 1 ? 'entry' : 'entries'}
                          </span>
                        </TableCell>
                      </TableRow>
                    }
                  >
                    {(artifact) => renderRow(artifact())}
                  </Show>
                )}
              </PlatformWindowedRows>
            </>
          }
        />
      </div>
    </Show>
  );
}
