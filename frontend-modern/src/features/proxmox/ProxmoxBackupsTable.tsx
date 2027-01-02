import {
  For,
  Show,
  createEffect,
  createMemo,
  createSignal,
  onCleanup,
  untrack,
  type Component,
  type JSX,
} from 'solid-js';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import { A, useLocation, useNavigate, useSearchParams } from '@solidjs/router';
import {
  getRecoveryFilterDateLabel,
  recoveryDateKeyFromTimestamp,
} from '@/utils/recoveryDatePresentation';
import type { BackupJobsDaySelection } from './ProxmoxBackupJobsCard';
import { FilterBar, type FilterDef, type FilterSelectOption } from '@/components/shared/FilterBar';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { findWindowedPageScrollContainer } from '@/components/shared/windowedPageScroll';
import { useBreakpoint } from '@/hooks/useBreakpoint';
import { useProtectionPostures } from '@/hooks/useProtectionPostures';
import { createNonSuspendingQuery } from '@/hooks/createNonSuspendingQuery';
import {
  buildProxmoxBackupsPath,
  PROXMOX_BACKUPS_DEFAULT_VIEW,
  PROXMOX_BACKUPS_INSPECTION_STATE,
  PROXMOX_BACKUPS_PATH,
  PROXMOX_BACKUPS_QUERY_PARAMS,
  type ProxmoxBackupsView,
} from '@/routing/resourceLinks';
import { apiFetch, getOrgID } from '@/utils/apiClient';
import { AlertsAPI } from '@/api/alerts';
import { getAPIReadAccessErrorMessage } from '@/utils/apiAccessError';
import { eventBus } from '@/stores/events';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { useAlertsActivation } from '@/stores/alertsActivation';
import {
  sessionCanAccessAlertPolicyConfiguration,
  sessionCanReadInfrastructureSettings,
  sessionCanReadSystemSettings,
  sessionCanWriteAlertPolicy,
} from '@/stores/sessionSettingsCapabilities';
import {
  PlatformErrorState,
  PlatformResourceCounter,
  PlatformSectionTabs,
  PlatformTableLoadingState,
} from '@/features/platformPage/sharedPlatformPage';
import {
  describeStaleSourceItems,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import {
  getServerNow,
  useRelativeTimeNow,
  useServerClockOffsetMs,
} from '@/utils/relativeTimeClock';
import type {
  Alert,
  BackupTask,
  GuestSnapshot,
  PBSBackup,
  PBSBackupsPayload,
  PVEBackupsPayload,
  StorageBackup,
} from '@/types/api';
import type { Resource } from '@/types/resource';
import {
  isCompletedRecoveryArtifact,
  buildProxmoxBackupRecoveryModel,
  describeIncompleteArtifacts,
  restorePointCountNoun,
  coverageRowMatchesSearch,
  selectWorkloadRecoveryArtifacts,
  recoverableArtifactMatchesSearch,
  type RecoverableArtifact,
  type WorkloadCoverageRow,
} from './proxmoxBackupRecoveryModel';
import {
  COVERAGE_SORT_DEFAULT_DIRECTION,
  RECOVERABLE_SORT_DEFAULT_DIRECTION,
  cmpNumber,
  cmpString,
  type CoverageFilterValue,
  type CoverageSortKey,
  type RecoverableFilterValue,
  type RecoverableSortKey,
} from './proxmoxBackupsTableModel';
import { getBackupPostureRuleText } from './proxmoxBackupsTablePresentation';
import {
  COVERAGE_FILTERS,
  RECOVERABLE_FILTERS,
  artifactStateLabel,
  getBackupWorkloadPVEConnection,
  hasMultipleConnections,
} from './proxmoxBackupsTableShared';
import { getProxmoxBackupSourcePresentation } from './proxmoxBackupSourcePresentation';
import { ProxmoxBackupsCoverageStrip } from './ProxmoxBackupsCoverageStrip';
import { buildCoverageExclusionAlertConfig } from './proxmoxBackupCoverageExclusion';
import {
  backupExceptionGroupKey,
  backupExceptionGroupLabel,
  buildBackupVerdict,
} from './proxmoxBackupVerdict';
import {
  collectUnreadBackupSources,
  describeUnreadBackupSources,
} from './proxmoxBackupUnreadSources';
import {
  collectStaleBackupSources,
  collectStaleWorkloadNotices,
  describeStaleBackupSources,
  getArtifactStaleNotice,
  getCoverageRowStaleNotice,
  hasStaleTextMatch,
  toStaleBackupSourceItems,
  type BackupSourceFreshnessKind,
} from './proxmoxBackupStaleness';
import { ProxmoxBackupServersTable } from './ProxmoxBackupServersTable';
import { collectDatastoreJobFailures } from './proxmoxBackupServerJobs';
import { ProxmoxCoverageTable } from './ProxmoxCoverageTable';
import { resolveBackupLocationFilter } from './proxmoxBackupLocation';
import { ProxmoxRecoverableTable } from './ProxmoxRecoverableTable';
import {
  describeDisabledBackupCollection,
  summarizeDisabledBackupCollection,
} from './proxmoxBackupCollection';
import {
  BackupInventoryFormatError,
  parsePBSBackupInventory,
  parsePVEBackupInventory,
  readBackupInventoryJSON,
} from './proxmoxBackupInventory';

// One backups surface, two operator views: a chronological recoverable-artifact
// feed for "what ran when", and a guest coverage table for "what is protected".

type BackupView = ProxmoxBackupsView;

// Coverage leads: "are my guests backed up?" is the question most visits ask.
const BACKUP_VIEW_TABS: readonly { id: BackupView; label: string }[] = [
  { id: 'coverage', label: 'Coverage' },
  { id: 'date', label: 'By date' },
];

const BACKUP_INVENTORY_POLL_MS = 30_000;

const EMPTY_PVE_BACKUPS: PVEBackupsPayload = {
  backupTasks: [],
  storageBackups: [],
  guestSnapshots: [],
};
const EMPTY_PBS_BACKUPS: PBSBackupsPayload = { backups: [] };
const BACKUP_READ_NOTICE_CLASS =
  'rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-100';
const BACKUP_RETRY_BUTTON_CLASS =
  'min-h-10 shrink-0 rounded-md border border-current px-3 font-medium hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 aria-disabled:opacity-50';
const PROVIDER_HISTORY_GAP_DESCRIPTION =
  'Check the backup list in Proxmox. Some backups may not appear here.';

// Names the affected Proxmox VE nodes and PBS servers and the age of each
// one's last backup reading, longest silence first, so operators see at a
// glance which source went quiet without hovering header cues or rows. Ticks
// on the shared relative clock; aria-live="off" prevents the outer
// role="status" notice from re-announcing on every tick.
const BackupStaleReadingDetail = (props: {
  items: readonly StaleSourceItem[];
  testId?: string;
}) => {
  const now = useRelativeTimeNow();
  const detail = () =>
    describeStaleSourceItems(props.items, now(), {
      sourceLabel: 'backup',
      moreNoun: ['more source', 'more sources'],
    });

  return (
    <Show when={detail()}>
      {(text) => (
        <p
          class="mt-1 text-xs font-medium leading-5"
          aria-live="off"
          data-testid={props.testId ?? 'proxmox-backups-stale-banner-detail'}
        >
          {text()}
        </p>
      )}
    </Show>
  );
};

async function fetchPVEBackups(signal: AbortSignal): Promise<PVEBackupsPayload> {
  const response = await apiFetch('/api/backups/pve', { signal });
  if (!response.ok) {
    throw Object.assign(new Error(`Failed to load PVE backups (${response.status})`), {
      status: response.status,
    });
  }
  return parsePVEBackupInventory(await readBackupInventoryJSON(response));
}

async function fetchPBSBackups(signal: AbortSignal): Promise<PBSBackupsPayload> {
  const response = await apiFetch('/api/backups/pbs', { signal });
  if (!response.ok) {
    throw Object.assign(new Error(`Failed to load PBS backups (${response.status})`), {
      status: response.status,
    });
  }
  return parsePBSBackupInventory(await readBackupInventoryJSON(response));
}

export type BackupResourceReadIssue = {
  scope: 'workloads' | 'servers';
  loading: () => boolean;
  retry: () => Promise<unknown>;
};

export const ProxmoxBackupsTable: Component<{
  emptyIcon: JSX.Element;
  workloads?: readonly Resource[];
  servers?: readonly Resource[];
  /** The page could read one resource snapshot but not the other. */
  resourceReadIssue?: BackupResourceReadIssue;
  // A page-owned summary beside Backup health (the backup jobs card). It owns
  // its own read, so the table's inventory reads stay PVE plus PBS. The table
  // owns the day filter that the summary's bars choose.
  summaryAside?: (days: BackupJobsDaySelection) => JSX.Element;
  // Page-owned live alert lookup, for the backup servers' fill forecast.
  datastoreAlerts?: (resourceIds: string[]) => Alert[];
}> = (props) => {
  let inspection: HTMLDivElement | undefined;
  let restorePoints: HTMLDivElement | undefined;
  // Recovering a read removes its notice (or the whole-inventory error).
  // Hand off only focus owned by that retiring content, never focus the
  // operator has moved elsewhere or focus after leaving this surface.
  const retainInspectionFocus = (content: HTMLElement, preferInventoryRetry = false): void => {
    onCleanup(() => {
      if (!content.contains(document.activeElement)) return;
      queueMicrotask(() => {
        if (!inspection?.isConnected || document.activeElement !== document.body) return;
        const activeView = inspection.querySelector<HTMLElement>(
          'nav[aria-label="Backup views"] [aria-current="page"]',
        );
        const retry = preferInventoryRetry
          ? inspection.querySelector<HTMLButtonElement>('button[data-backup-inventory-retry]')
          : null;
        (retry ?? activeView ?? inspection).focus({ preventScroll: true });
      });
    });
  };
  const retainRecoveryFocus = (content: HTMLElement) => retainInspectionFocus(content);
  // A failed read can retire an entire point, filtered workload, chart or
  // inspection body, including the disclosure that would normally take focus
  // back from its drawer. Restore only focus owned by that retiring evidence.
  const retainEvidenceFocus = (content: HTMLElement) => retainInspectionFocus(content, true);
  const workloadInventoryUnavailable = () => props.resourceReadIssue?.scope === 'workloads';

  // Independent read owners contain source failures and replace pending reads
  // on org changes/disposal. Refresh while mounted at the same bounded cadence
  // as protection posture; no cross-route inventory cache or per-row reads.
  const backups = createNonSuspendingQuery({
    source: () => 'pve',
    fetcher: (_source, signal) => fetchPVEBackups(signal),
    initialValue: EMPTY_PVE_BACKUPS,
    pollMs: BACKUP_INVENTORY_POLL_MS,
  });
  const pbsBackups = createNonSuspendingQuery({
    source: () => 'pbs',
    fetcher: (_source, signal) => fetchPBSBackups(signal),
    initialValue: EMPTY_PBS_BACKUPS,
    pollMs: BACKUP_INVENTORY_POLL_MS,
  });
  const inventorySources = [
    { label: 'PVE', query: backups },
    { label: 'PBS', query: pbsBackups },
  ];
  const inventoryTransportIncomplete = () =>
    inventorySources.some(({ query }) => !query.resolvedOnce() || Boolean(query.error()));
  const hasReadableInventory = () =>
    inventorySources.some(({ query }) => query.resolvedOnce() && !query.error());
  const allInventoriesFailed = () => inventorySources.every(({ query }) => Boolean(query.error()));
  // Something to show: a readable inventory, or a failure notice to explain.
  const inventoryShown = () =>
    hasReadableInventory() || inventorySources.some(({ query }) => Boolean(query.error()));
  const retryAllInventories = () => {
    if (inventorySources.some(({ query }) => query.loading())) return;
    void Promise.all([backups.refetch(), pbsBackups.refetch(), protectionPostures.refetch()]);
  };
  const { isMobile } = useBreakpoint();
  const location = useLocation<typeof PROXMOX_BACKUPS_INSPECTION_STATE>();
  let inspectionArrivalHandled = false;
  createEffect(() => {
    if (inspectionArrivalHandled || location.state?.focusBackupInspection !== true) return;
    // The dialog first restores focus to its trigger; the tab switch then
    // hides that trigger. Wait for that render before resuming inspection.
    const frame = requestAnimationFrame(() => {
      inspectionArrivalHandled = true;
      const active = document.activeElement;
      if (
        inspection?.isConnected &&
        (active === document.body || active?.closest('[aria-hidden="true"]'))
      ) {
        inspection.focus({ preventScroll: true });
      }
    });
    onCleanup(() => cancelAnimationFrame(frame));
  });
  const protectionPostures = useProtectionPostures(() =>
    (props.workloads ?? []).map((workload) => workload.id),
  );
  // A successful Pulse inventory response can contain retained or empty rows
  // while a Proxmox collector could not enumerate all of its history. Use an
  // explicit provider observation, not the workload's overall verdict (which
  // can still be protected) or a legacy point with unknown history.
  const providerHistoryGaps = createMemo(() => {
    let incomplete = false;
    const pbsReaders = new Set<string>();
    for (const posture of protectionPostures.postures()) {
      for (const { provider, source, scope, historyCompleteness } of posture.providerStates) {
        if (provider !== 'proxmox-pve' && provider !== 'proxmox-pbs') continue;
        if (historyCompleteness !== 'partial' && historyCompleteness !== 'unavailable') continue;
        incomplete = true;
        // The observation is for the exact configured reader. Unread scope
        // names can be omitted or capped, so they are not a datastore allowlist.
        if (provider === 'proxmox-pbs' && source === 'pbs-backup-enumeration')
          pbsReaders.add(scope);
      }
    }
    return { incomplete, pbsReaders };
  });
  const disabledCollection = createMemo(() =>
    summarizeDisabledBackupCollection(
      backups.resolvedOnce() && !backups.error() ? backups.value().collection : undefined,
      pbsBackups.resolvedOnce() && !pbsBackups.error() ? pbsBackups.value().collection : undefined,
    ),
  );
  const disabledCollectionNotice = createMemo(() =>
    describeDisabledBackupCollection(disabledCollection()),
  );
  const canOpenRecoverySettings = () =>
    !presentationPolicyIsReadOnly() && sessionCanReadSystemSettings();
  const canOpenInfrastructureSettings = () =>
    !presentationPolicyIsReadOnly() && sessionCanReadInfrastructureSettings();
  const alertsActivation = useAlertsActivation();
  // The same test the server uses to skip backup alerts altogether: the default
  // is off and no guest has its own turned on. An unread config says nothing.
  const backupAlertsOff = () => {
    const config = alertsActivation.config();
    return (
      config?.enabled === true &&
      config.backupDefaults?.enabled === false &&
      !Object.values(config.overrides ?? {}).some(
        (override) => !override?.backup?.inheritEnabled && override?.backup?.enabled,
      )
    );
  };
  const canOpenBackupAlertSettings = () =>
    !presentationPolicyIsReadOnly() && sessionCanAccessAlertPolicyConfiguration();
  const canManageCoverageExclusion = () =>
    !presentationPolicyIsReadOnly() && sessionCanWriteAlertPolicy();
  const [savingExclusionKey, setSavingExclusionKey] = createSignal<string | null>(null);
  const [exclusionError, setExclusionError] = createSignal<{
    key: string;
    message: string;
  } | null>(null);
  let exclusionScopeVersion = 0;
  let exclusionDisposed = false;
  const unsubscribeExclusionOrgSwitch = eventBus.on('org_switched', () => {
    exclusionScopeVersion += 1;
    setSavingExclusionKey(null);
    setExclusionError(null);
  });
  onCleanup(() => {
    exclusionDisposed = true;
    exclusionScopeVersion += 1;
    unsubscribeExclusionOrgSwitch();
  });
  const handleToggleCoverageExclusion = async (
    row: WorkloadCoverageRow,
    nextExcluded: boolean,
  ): Promise<void> => {
    // Each PUT replaces the entire overrides map. Don't let another row read
    // the old map while this change is being saved and refreshed, and bind
    // both read and write to the active organization so a switch cannot copy
    // overrides into another organization.
    if (
      exclusionDisposed ||
      !canManageCoverageExclusion() ||
      row.isOrphaned ||
      !row.workload.resourceId ||
      savingExclusionKey() !== null
    ) {
      return;
    }
    const expectedOrg = getOrgID() || 'default';
    const version = exclusionScopeVersion;
    const isCurrentScope = () =>
      !exclusionDisposed &&
      version === exclusionScopeVersion &&
      (getOrgID() || 'default') === expectedOrg;
    const requestOptions = { expectedOrgID: expectedOrg, retry: false } as const;
    setSavingExclusionKey(row.key);
    setExclusionError((current) => (current?.key === row.key ? null : current));
    try {
      const { overrides } = buildCoverageExclusionAlertConfig(
        await AlertsAPI.getConfig({ ...requestOptions, cache: 'no-store' }),
        row.workload,
        nextExcluded,
      );
      if (!isCurrentScope()) return;
      await AlertsAPI.updateConfig({ overrides }, requestOptions);
      if (!isCurrentScope()) return;
      await Promise.all([protectionPostures.refetch(), alertsActivation.refreshConfig()]);
    } catch (error) {
      if (!isCurrentScope()) return;
      const detail =
        error instanceof Error && error.message.trim()
          ? error.message.trim()
          : 'Try again after verifying alert-policy permissions.';
      setExclusionError({
        key: row.key,
        message: `Could not update Recovery Coverage exclusion. ${detail}`,
      });
    } finally {
      if (isCurrentScope()) setSavingExclusionKey(null);
    }
  };
  // The protection read also carries provider completeness evidence. A
  // failed or first pending read can leave both inventories readable without
  // telling us whether the collector missed anything. Do not invent a
  // provider gap, or treat the absence of that evidence as a complete list.
  const restorePointListIssue = createMemo(() => {
    if (inventoryTransportIncomplete()) {
      const cause = 'Some backup sources are still loading or unavailable.';
      return {
        kind: 'inventory',
        title: 'Backup inventory is incomplete',
        description: `${cause} Missing restore points do not mean no backups exist.`,
        dayDescription: cause,
      } as const;
    }
    if (providerHistoryGaps().incomplete) {
      return {
        kind: 'provider',
        title: 'Backup list incomplete',
        description: PROVIDER_HISTORY_GAP_DESCRIPTION,
      } as const;
    }
    if (workloadInventoryUnavailable()) {
      return {
        kind: 'workload-inventory',
        title: 'Backup list not confirmed',
        description:
          'Pulse cannot check backup coverage without the workload inventory. Missing restore points do not mean no backups exist.',
      } as const;
    }
    if (protectionPostures.response.error) {
      return {
        kind: 'protection-unavailable',
        title: 'Backup list not confirmed',
        description:
          'Retry protection status or check the backup list in Proxmox. Missing restore points do not mean no backups exist.',
      } as const;
    }
    if (
      !protectionPostures.resolvedOnce() &&
      props.workloads?.some(({ id }) => Boolean(id.trim()))
    ) {
      return {
        kind: 'protection-pending',
        title: 'Backup list not confirmed',
        description:
          'Pulse is still checking protection status. Missing restore points do not mean no backups exist.',
      } as const;
    }
    const disabled = disabledCollection();
    if (disabled.pollingDisabled) {
      return {
        kind: 'collection-disabled',
        title: 'Backup polling is turned off',
        description:
          'Pulse is not polling Proxmox VE or PBS backups. Missing restore points do not mean no backups exist.',
      } as const;
    }
    if (disabled.hasDisabledCollection) {
      return {
        kind: 'collection-disabled',
        title: 'Backup collection is turned off for some connections',
        description:
          'Pulse is not collecting backups from every configured Proxmox connection. Missing restore points do not mean no backups exist.',
      } as const;
    }
    return null;
  });
  const qualifyRestorePointCounts = () => restorePointListIssue() !== null;
  // One unreadable storage limits every guest's coverage on its connection;
  // say which one once, where the operator can act on it.
  const unreadBackupSourcesNotice = createMemo(() =>
    describeUnreadBackupSources(
      collectUnreadBackupSources(protectionPostures.postureByResourceID().values()),
    ),
  );
  const baseStaleBackupSources = createMemo(() =>
    collectStaleBackupSources(props.servers, props.workloads),
  );
  const baseStaleWorkloadNotices = createMemo(() => collectStaleWorkloadNotices(props.workloads));
  const hasTimestampedStaleBackupSource = createMemo(
    () =>
      baseStaleBackupSources().some((source) => source.lastReadingMs !== null) ||
      Array.from(baseStaleWorkloadNotices().values()).some(
        (source) => source.lastReadingMs !== null,
      ),
  );
  const readStaleNow = createMemo<() => number | undefined>(() =>
    hasTimestampedStaleBackupSource() ? useRelativeTimeNow() : () => undefined,
  );
  const staleBackupSources = createMemo(() => {
    const nowMs = readStaleNow()();
    return nowMs === undefined
      ? baseStaleBackupSources()
      : collectStaleBackupSources(props.servers, props.workloads, nowMs);
  });
  const collectionErrorBackupSources = createMemo(() =>
    staleBackupSources().filter((source) => source.kind === 'collection-error'),
  );
  const staleOnlyBackupSources = createMemo(() =>
    staleBackupSources().filter((source) => source.kind === 'stale'),
  );
  const collectionErrorBackupSourceItems = createMemo(() =>
    toStaleBackupSourceItems(collectionErrorBackupSources(), staleBackupSources()),
  );
  const staleBackupSourceItems = createMemo(() =>
    toStaleBackupSourceItems(staleOnlyBackupSources(), staleBackupSources()),
  );
  const staleWorkloadNotices = createMemo(() => {
    const nowMs = readStaleNow()();
    return nowMs === undefined
      ? baseStaleWorkloadNotices()
      : collectStaleWorkloadNotices(props.workloads, nowMs);
  });
  const staleBackupSourcesNotice = createMemo(() =>
    describeStaleBackupSources(staleBackupSources(), readStaleNow()()),
  );
  const staleBackupHeaderKind = createMemo<BackupSourceFreshnessKind | undefined>(() =>
    collectionErrorBackupSources().length > 0
      ? 'collection-error'
      : staleOnlyBackupSources().length > 0
        ? 'stale'
        : undefined,
  );
  const coverageRowStaleNotice = (row: WorkloadCoverageRow) =>
    getCoverageRowStaleNotice(row, staleBackupSources(), staleWorkloadNotices(), readStaleNow()());
  const artifactStaleNotice = (artifact: RecoverableArtifact) =>
    getArtifactStaleNotice(artifact, staleBackupSources(), readStaleNow()());

  // Saved views persist the current route query, so every filter and the active
  // backup workspace must share one URL owner. View changes also clear the
  // incompatible per-view facet in the same navigation so hidden Posture,
  // Source, or day filters cannot survive behind the other workspace.
  const [searchParams, setSearchParams] = useSearchParams();
  const queryValue = (key: string): string => {
    const value = searchParams[key];
    return typeof value === 'string' ? value : '';
  };
  const search = (): string => queryValue(PROXMOX_BACKUPS_QUERY_PARAMS.query);
  const setSearch = (value: string): void =>
    setSearchParams({ [PROXMOX_BACKUPS_QUERY_PARAMS.query]: value || null }, { replace: true });
  const routeView = (): BackupView | null => {
    const normalizedPath = location.pathname.replace(/\/+$/, '');
    if (!normalizedPath.startsWith(`${PROXMOX_BACKUPS_PATH}/`)) return null;
    const segment = normalizedPath.slice(`${PROXMOX_BACKUPS_PATH}/`.length).split('/')[0];
    return segment === 'date' || segment === 'coverage' ? segment : null;
  };
  const legacyQueryView = (): BackupView | null => {
    const value = queryValue(PROXMOX_BACKUPS_QUERY_PARAMS.view);
    return value === 'date' || value === 'coverage' ? value : null;
  };
  const coverageFilter = (): CoverageFilterValue => {
    const value = queryValue(PROXMOX_BACKUPS_QUERY_PARAMS.posture);
    return value === 'attention' ||
      value === 'protected' ||
      value === 'unprotected' ||
      value === 'unknown' ||
      value === 'excluded'
      ? value
      : 'all';
  };
  // A posture choice replaces an exception group: combined they would only
  // narrow to an empty list.
  const setCoverageFilter = (value: CoverageFilterValue): void =>
    setSearchParams(
      {
        [PROXMOX_BACKUPS_QUERY_PARAMS.posture]: value === 'all' ? null : value,
        [PROXMOX_BACKUPS_QUERY_PARAMS.reason]: null,
      },
      { replace: true },
    );
  // An exception group selected from the Backup health verdict.
  const exceptionFilter = (): string | null =>
    queryValue(PROXMOX_BACKUPS_QUERY_PARAMS.reason).trim() || null;
  const recoverableFilter = (): RecoverableFilterValue => {
    const value = queryValue(PROXMOX_BACKUPS_QUERY_PARAMS.source);
    return value === 'pbs' ||
      value === 'archive' ||
      value === 'snapshot' ||
      value === 'verified' ||
      value === 'unverified'
      ? value
      : 'all';
  };
  const setRecoverableFilter = (value: RecoverableFilterValue): void =>
    setSearchParams(
      {
        [PROXMOX_BACKUPS_QUERY_PARAMS.source]: value === 'all' ? null : value,
      },
      { replace: true },
    );
  const nodeFilter = (): string => queryValue(PROXMOX_BACKUPS_QUERY_PARAMS.node);
  const setNodeFilter = (value: string): void =>
    setSearchParams({ [PROXMOX_BACKUPS_QUERY_PARAMS.node]: value || null }, { replace: true });
  const nodeMatches = (node: string | undefined): boolean => {
    const selected = nodeFilter();
    return !selected || node === selected;
  };

  const locationFilter = (): string => queryValue(PROXMOX_BACKUPS_QUERY_PARAMS.location);
  const setLocationFilter = (value: string): void =>
    setSearchParams({ [PROXMOX_BACKUPS_QUERY_PARAMS.location]: value || null }, { replace: true });
  const locationMatches = (artifact: RecoverableArtifact): boolean => {
    const selected = locationFilter();
    return (
      !selected ||
      Boolean(locationSelection().key && artifact.locationKey === locationSelection().key)
    );
  };

  // Type scope normalizes vm/qemu and ct/lxc to a canonical token before
  // comparing, since the recovery model keeps PBS-native ct internally.
  const typeFilter = (): string => queryValue(PROXMOX_BACKUPS_QUERY_PARAMS.type);
  const setTypeFilter = (value: string): void =>
    setSearchParams({ [PROXMOX_BACKUPS_QUERY_PARAMS.type]: value || null }, { replace: true });
  const canonicalGuestType = (raw: string | undefined): string => {
    const t = (raw ?? '').toLowerCase();
    if (t === 'vm' || t === 'qemu') return 'vm';
    if (t === 'ct' || t === 'lxc') return 'ct';
    if (t === 'host') return 'host';
    return 'other';
  };
  const typeMatches = (raw: string | undefined): boolean => {
    const selected = typeFilter();
    return !selected || canonicalGuestType(raw) === selected;
  };
  const typeFilterOptions: FilterSelectOption[] = [
    { value: '', label: 'All types' },
    { value: 'vm', label: 'VMs' },
    { value: 'ct', label: 'LXCs' },
    { value: 'host', label: 'Hosts' },
  ];

  const [coverageSortKey, setCoverageSortKey] = createSignal<CoverageSortKey>('posture');
  const [coverageSortDirection, setCoverageSortDirection] = createSignal<'asc' | 'desc'>('asc');
  // One workload drawer at a time, across live and separately listed backup groups.
  const [expandedCoverageKey, setExpandedCoverageKey] = createSignal<string | null>(null);
  // VM/LXC evidence without an assigned live identity is collapsed by default.
  // A missing workload read leaves that identity unchecked, not unmatched.
  const [showOrphaned, setShowOrphaned] = createSignal(false);

  // Chronological feed sort.
  const [recoverableSortKey, setRecoverableSortKey] = createSignal<RecoverableSortKey>('created');
  const [recoverableSortDirection, setRecoverableSortDirection] = createSignal<'asc' | 'desc'>(
    'desc',
  );

  const handleCoverageSort = (key: CoverageSortKey) => {
    if (coverageSortKey() === key) {
      setCoverageSortDirection(coverageSortDirection() === 'asc' ? 'desc' : 'asc');
    } else {
      setCoverageSortKey(key);
      setCoverageSortDirection(COVERAGE_SORT_DEFAULT_DIRECTION[key]);
    }
  };
  const handleRecoverableSort = (key: RecoverableSortKey) => {
    if (recoverableSortKey() === key) {
      setRecoverableSortDirection(recoverableSortDirection() === 'asc' ? 'desc' : 'asc');
    } else {
      setRecoverableSortKey(key);
      setRecoverableSortDirection(RECOVERABLE_SORT_DEFAULT_DIRECTION[key]);
    }
  };
  const toggleCoverageExpansion = (key: string) => {
    setExclusionError((current) => (current && current.key !== key ? null : current));
    setExpandedCoverageKey((current) => (current === key ? null : key));
  };

  // Retain readable observations while a retry is pending, but never treat a
  // settled failed read as a complete inventory or expose its old artifacts.
  const pbsArtifacts = createMemo<PBSBackup[]>(() =>
    pbsBackups.error() ? [] : (pbsBackups.value().backups ?? []),
  );
  const snapshots = createMemo<GuestSnapshot[]>(() =>
    backups.error() ? [] : (backups.value().guestSnapshots ?? []),
  );
  const archives = createMemo<StorageBackup[]>(() =>
    backups.error() ? [] : (backups.value().storageBackups ?? []),
  );
  const tasks = createMemo<BackupTask[]>(() =>
    backups.error() ? [] : (backups.value().backupTasks ?? []),
  );

  const serverClockOffsetMs = useServerClockOffsetMs();
  // Share the observation moment anchored to live server wall time, refreshing
  // it when inventory or the synced server clock offset updates. A newly
  // completed backup or active task must not look "future" or falsely aged out
  // relative to page mount or a skewed workstation clock.
  const nowMs = createMemo(() => {
    pbsArtifacts();
    archives();
    snapshots();
    tasks();
    serverClockOffsetMs();
    return getServerNow();
  });

  const recoveryModel = createMemo(() =>
    buildProxmoxBackupRecoveryModel({
      workloads: props.workloads ?? [],
      pbsBackups: pbsArtifacts(),
      archives: archives(),
      snapshots: snapshots(),
      tasks: tasks(),
      nowMs: nowMs(),
      protectionPostures: protectionPostures.postureByResourceID(),
      protectionPosturesResolved: protectionPostures.resolvedOnce(),
    }),
  );

  const locationSelection = createMemo(() =>
    resolveBackupLocationFilter(locationFilter(), recoveryModel().recoverableArtifacts),
  );
  // A location narrows restore evidence, not the server's workload assessment
  // or task history. Name only a resolved inventory location, never URL text.
  const evidenceLocationLabel = createMemo(() => {
    const key = locationSelection().key;
    return key
      ? recoveryModel().recoverableArtifacts.find((artifact) => artifact.locationKey === key)
          ?.locationLabel
      : undefined;
  });

  // Node options for the scope filter: the distinct nodes across the workload
  // set, "All nodes" first. PBS snapshots carry no node, so this scopes the
  // node-bearing rows only.
  const nodeOptions = createMemo<FilterSelectOption[]>(() => {
    const nodes = new Set<string>();
    for (const row of recoveryModel().coverageRows) {
      const node = row.workload.node?.trim();
      if (node) nodes.add(node);
    }
    return [
      { value: '', label: 'All nodes' },
      ...[...nodes]
        .sort((a, b) => a.localeCompare(b))
        .map((node) => ({ value: node, label: node })),
    ];
  });

  const locationOptions = createMemo<FilterSelectOption[]>(() => {
    const locations = new Map<string, string>();
    for (const artifact of recoveryModel().recoverableArtifacts) {
      if (artifact.locationKey && artifact.locationLabel) {
        locations.set(artifact.locationKey, artifact.locationLabel);
      }
    }
    return [
      { value: '', label: 'All backup locations' },
      ...[...locations]
        .sort((a, b) => a[1].localeCompare(b[1]))
        .map(([value, label]) => ({ value, label })),
    ];
  });

  // The task column auto-hides when no workload has task history (computed
  // over the full set so it does not flicker as filters change).
  const coverageHasTask = createMemo(() =>
    recoveryModel().coverageRows.some((row) =>
      Boolean(row.latestTask || row.taskCandidates?.length),
    ),
  );

  // Connection labels in rows tell namesakes apart. Decide over the whole
  // inventory so they do not appear and vanish as filters narrow the list.
  const showWorkloadConnection = createMemo(() =>
    hasMultipleConnections(
      recoveryModel().coverageRows.map((row) => getBackupWorkloadPVEConnection(row.workload)),
    ),
  );
  const showSourceConnection = createMemo(() =>
    hasMultipleConnections(
      recoveryModel().recoverableArtifacts.map((artifact) => artifact.locationConnection ?? ''),
    ),
  );

  const coverageRowsForLocation = createMemo<WorkloadCoverageRow[]>(() => {
    const selected = locationFilter();
    if (!selected) return recoveryModel().coverageRows;
    return recoveryModel().coverageRows.flatMap((row) => {
      const artifacts = row.artifacts.filter(locationMatches);
      if (artifacts.length === 0) return [];
      return [
        {
          ...row,
          artifacts,
          ...selectWorkloadRecoveryArtifacts(artifacts, nowMs()),
          pbsCount: artifacts.filter((artifact) => artifact.sourceKind === 'pbs').length,
          archiveCount: artifacts.filter((artifact) => artifact.sourceKind === 'archive').length,
          snapshotCount: artifacts.filter((artifact) => artifact.sourceKind === 'snapshot').length,
        },
      ];
    });
  });

  // Results that arrive while a row is open would re-sort that row away from the
  // reader, and out of the drawn part of a long list. Keep the order they opened
  // it in until they close it or choose another sort or filter.
  let coverageOrder = { view: '', index: new Map<string, number>() };
  let openedRowBefore: { row: Element; top: number } | undefined;
  const holdCoverageOrder = (list: WorkloadCoverageRow[], view: string): void => {
    const held = coverageOrder.index;
    const openedKey = untrack(expandedCoverageKey) ?? '';
    openedRowBefore = undefined;
    if (coverageOrder.view === view && held.has(openedKey)) {
      // Rows that were not listed before keep their sorted order at the end.
      list.sort((a, b) => (held.get(a.key) ?? held.size) - (held.get(b.key) ?? held.size));
      const row = document
        .getElementById(`proxmox-coverage-evidence-${openedKey}`)
        ?.closest('tr')?.previousElementSibling;
      const rect = row?.getBoundingClientRect();
      if (row && rect && rect.bottom > 0 && rect.top < window.innerHeight) {
        openedRowBefore = { row, top: rect.top };
      }
    }
    coverageOrder = { view, index: new Map(list.map((row, index) => [row.key, index])) };
  };

  const filteredCoverageRows = createMemo(() => {
    const term = search().trim().toLowerCase();
    const filter = coverageFilter();
    const exception = exceptionFilter();
    const list = coverageRowsForLocation().filter((row) => {
      if (!nodeMatches(row.workload.node)) return false;
      if (!typeMatches(row.workload.type)) return false;
      if (filter !== 'all' && row.posture !== filter) return false;
      if (exception && backupExceptionGroupKey(row) !== exception) return false;
      if (coverageRowMatchesSearch(row, term)) return true;
      return hasStaleTextMatch(coverageRowStaleNotice(row), term);
    });
    const sortKey = coverageSortKey();
    const direction = coverageSortDirection();
    list.sort((a, b) => {
      switch (sortKey) {
        case 'posture':
          return cmpNumber(a.postureRank, b.postureRank, direction);
        case 'workload':
          return cmpString(a.workload.label, b.workload.label, direction);
        case 'latest':
          return cmpNumber(a.latestBackup?.createdMs, b.latestBackup?.createdMs, direction);
        case 'task':
          return cmpNumber(a.latestTask?.startedMs, b.latestTask?.startedMs, direction);
      }
    });
    holdCoverageOrder(
      list,
      JSON.stringify([
        sortKey,
        direction,
        term,
        filter,
        exception,
        locationFilter(),
        nodeFilter(),
        typeFilter(),
      ]),
    );
    return list;
  });
  // The health summary above the list grows with the same results. Scroll by as
  // much as it pushed the opened row, if the reader could see that row.
  createEffect(() => {
    filteredCoverageRows();
    const before = openedRowBefore;
    if (!before) return;
    queueMicrotask(() => {
      if (!before.row.isConnected) return;
      const moved = before.row.getBoundingClientRect().top - before.top;
      if (Math.abs(moved) < 1) return;
      const scroller = findWindowedPageScrollContainer(before.row as HTMLElement) ?? window;
      scroller.scrollBy({ top: moved, behavior: 'instant' });
    });
  });

  // The main table is the user's active backup targets: live inventory guests
  // plus first-class host backups. Orphaned VM/LXC backup records are partitioned
  // out into their own collapsed section so they don't dominate the top of the
  // list with nameless rows.
  const liveCoverageRows = createMemo(() =>
    filteredCoverageRows().filter((row) => !row.isOrphaned),
  );
  const orphanedCoverageRows = createMemo(() =>
    filteredCoverageRows().filter((row) => row.isOrphaned),
  );
  const liveTotalCount = createMemo(
    () => recoveryModel().coverageRows.filter((row) => !row.isOrphaned).length,
  );
  const visibleLiveCount = createMemo(() => liveCoverageRows().length);
  const orphanedTotalCount = createMemo(
    () => recoveryModel().coverageRows.filter((row) => row.isOrphaned).length,
  );
  // One group can hold many backups of the same unmatched guest.
  const unmatchedSummary = () =>
    `${orphanedTotalCount()} unmatched backup ${orphanedTotalCount() === 1 ? 'group' : 'groups'}`;
  const unassessedMatchingSummary = () => {
    const count = orphanedTotalCount();
    return count > 0
      ? `${count} backup ${count === 1 ? 'group' : 'groups'} · Guest matching not assessed`
      : 'Guest matching not assessed';
  };

  // The verdict rates active backup targets only. Records without a live
  // guest match (including an unread inventory) cannot rate a guest.
  const backupVerdict = createMemo(() => {
    const verdict = buildBackupVerdict(recoveryModel().coverageRows, protectionPostures.policy());
    return workloadInventoryUnavailable() && verdict.rated === 0
      ? { ...verdict, headline: 'Guest protection not assessed' }
      : verdict;
  });
  // Same per-row rule as the Coverage cue, read without the ticking ages.
  const retainedProtectedCount = createMemo(() => {
    const sources = baseStaleBackupSources();
    const workloads = baseStaleWorkloadNotices();
    if (sources.length === 0 && workloads.size === 0) return 0;
    return recoveryModel().coverageRows.filter(
      (row) =>
        !row.isOrphaned &&
        row.posture === 'protected' &&
        getCoverageRowStaleNotice(row, sources, workloads) !== null,
    ).length;
  });
  // A protection filter has nothing to match until the first assessment lands.
  const protectionFilterPending = (): boolean =>
    backupVerdict().checking > 0 && (coverageFilter() !== 'all' || exceptionFilter() !== null);
  const datastoreJobFailures = createMemo(() => collectDatastoreJobFailures(props.servers ?? []));
  const view = (): BackupView => routeView() ?? legacyQueryView() ?? PROXMOX_BACKUPS_DEFAULT_VIEW;

  const backupViewPath = (next: BackupView): string => {
    const params = new URLSearchParams(location.search);
    params.delete(PROXMOX_BACKUPS_QUERY_PARAMS.view);
    if (next === 'date') {
      params.delete(PROXMOX_BACKUPS_QUERY_PARAMS.posture);
      params.delete(PROXMOX_BACKUPS_QUERY_PARAMS.reason);
    } else {
      params.delete(PROXMOX_BACKUPS_QUERY_PARAMS.source);
      params.delete(PROXMOX_BACKUPS_QUERY_PARAMS.day);
    }
    const query = params.toString();
    return `${buildProxmoxBackupsPath(next)}${query ? `?${query}` : ''}`;
  };
  // Each exception group in the health strip toggles a Coverage filter to its
  // workloads. From the date view a group opens Coverage already filtered.
  const navigate = useNavigate();
  // Old bookmarks can enter without a view segment; give them the default
  // view's route so the URL names what the page shows.
  createEffect(() => {
    if (location.pathname.replace(/\/+$/, '') !== PROXMOX_BACKUPS_PATH || legacyQueryView()) {
      return;
    }
    navigate(`${backupViewPath(view())}${location.hash}`, { replace: true, scroll: false });
  });
  const exceptionGroupPressed = (key: string): boolean =>
    view() === 'coverage' && exceptionFilter() === key;
  // Restore points sit below the summary and the backup servers. On a phone an
  // exception tap would otherwise filter a list the reader cannot see, so
  // bring it into view; when it already shows, leave the page where it is.
  // A failed datastore job points at its row in Backup servers, which sits
  // right below the summary; bring it into view the same way.
  let backupServers: HTMLDivElement | undefined;
  const revealBackupServers = (): void => {
    if (!backupServers?.isConnected || typeof backupServers.scrollIntoView !== 'function') return;
    const reduceMotion =
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    backupServers.scrollIntoView({ block: 'start', behavior: reduceMotion ? 'auto' : 'smooth' });
  };
  // `visiblePx` is how much of the list must already show to stay put.
  const revealRestorePoints = (visiblePx = 96): void => {
    queueMicrotask(() => {
      const target = restorePoints;
      if (!target?.isConnected || typeof target.scrollIntoView !== 'function') return;
      if (target.getBoundingClientRect().top < window.innerHeight - visiblePx) return;
      const reduceMotion =
        typeof window.matchMedia === 'function' &&
        window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      target.scrollIntoView({ block: 'start', behavior: reduceMotion ? 'auto' : 'smooth' });
    });
  };
  const selectExceptionGroup = (key: string): void => {
    const next = exceptionGroupPressed(key) ? null : key;
    if (next) revealRestorePoints();
    if (routeView() === 'coverage') {
      setSearchParams(
        {
          [PROXMOX_BACKUPS_QUERY_PARAMS.reason]: next,
          [PROXMOX_BACKUPS_QUERY_PARAMS.posture]: null,
        },
        { replace: true },
      );
      return;
    }
    // By date, or the bare path before its redirect: land on the Coverage
    // route with the group applied.
    const target = new URL(backupViewPath('coverage'), 'https://pulse.invalid');
    target.searchParams.delete(PROXMOX_BACKUPS_QUERY_PARAMS.posture);
    if (next) target.searchParams.set(PROXMOX_BACKUPS_QUERY_PARAMS.reason, next);
    else target.searchParams.delete(PROXMOX_BACKUPS_QUERY_PARAMS.reason);
    navigate(`${target.pathname}${target.search}`);
  };
  // A day chosen on the Backup jobs bars narrows the restore points. Coverage has
  // no dates, so choosing one from there opens By date, as a health group opens
  // Coverage.
  const selectedDateKey = (): string | null => {
    if (view() !== 'date') return null;
    const value = queryValue(PROXMOX_BACKUPS_QUERY_PARAMS.day);
    return /^\d{4}-\d{2}-\d{2}$/.test(value) ? value : null;
  };
  const setSelectedDateKey = (value: string | null): void =>
    setSearchParams({ [PROXMOX_BACKUPS_QUERY_PARAMS.day]: value }, { replace: true });
  // Tabs and filters alone take about 180px, so a click must leave rows showing
  // for it to read as "the table below changed".
  const DAY_REVEAL_VISIBLE_PX = 320;
  const selectBackupDay = (date: string, options: { reveal: boolean }): void => {
    const next = selectedDateKey() === date ? null : date;
    if (next && options.reveal) revealRestorePoints(DAY_REVEAL_VISIBLE_PX);
    if (routeView() === 'date') {
      setSelectedDateKey(next);
      return;
    }
    const target = new URL(backupViewPath('date'), 'https://pulse.invalid');
    if (next) target.searchParams.set(PROXMOX_BACKUPS_QUERY_PARAMS.day, next);
    navigate(`${target.pathname}${target.search}`);
  };
  const backupViewTabs = createMemo(() =>
    BACKUP_VIEW_TABS.map((tab) => ({ ...tab, path: backupViewPath(tab.id) })),
  );

  // Recoverable artifact feed: PBS snapshots, PVE backup files, and guest
  // snapshot rows, narrowed by every inventory facet.
  const scopedRecoverableArtifacts = createMemo(() => {
    const term = search().trim().toLowerCase();
    const filter = recoverableFilter();
    return recoveryModel().recoverableArtifacts.filter((artifact) => {
      if (!nodeMatches(artifact.workload.node)) return false;
      if (!typeMatches(artifact.workload.type)) return false;
      if (!locationMatches(artifact)) return false;
      if (
        (filter === 'pbs' || filter === 'archive' || filter === 'snapshot') &&
        artifact.sourceKind !== filter
      ) {
        return false;
      }
      if (filter === 'verified' && artifact.verified !== true) return false;
      if (filter === 'unverified' && artifact.verified !== false) return false;
      if (recoverableArtifactMatchesSearch(artifact, term)) return true;
      return hasStaleTextMatch(artifactStaleNotice(artifact), term);
    });
  });

  // Count only entries that clearing the day would reveal. An unknown date
  // isn't evidence for or against any particular day.
  const undatedEntryCount = createMemo(() =>
    scopedRecoverableArtifacts().reduce(
      (count, artifact) => (artifact.createdMs === undefined ? count + 1 : count),
      0,
    ),
  );

  const filteredRecoverableArtifacts = createMemo(() => {
    const dateKey = selectedDateKey();
    const list = scopedRecoverableArtifacts().filter(
      (artifact) =>
        !dateKey ||
        (artifact.createdMs !== undefined &&
          recoveryDateKeyFromTimestamp(artifact.createdMs) === dateKey),
    );
    const sortKey = recoverableSortKey();
    const direction = recoverableSortDirection();
    list.sort((a, b) => {
      switch (sortKey) {
        case 'workload':
          return cmpString(a.workload.label, b.workload.label, direction);
        case 'source':
          return cmpString(a.sourceLabel, b.sourceLabel, direction);
        case 'location':
          return cmpString(a.location, b.location, direction);
        case 'created':
          return cmpNumber(a.createdMs, b.createdMs, direction);
        case 'size':
          return cmpNumber(a.size, b.size, direction);
        case 'state':
          return cmpString(artifactStateLabel(a), artifactStateLabel(b), direction);
      }
    });
    return list;
  });

  const recoverableSizeMaxBytes = createMemo(() => {
    let max = 0;
    for (const artifact of filteredRecoverableArtifacts()) {
      if (artifact.size && artifact.size > max) max = artifact.size;
    }
    return max;
  });

  // The list also holds running and failed entries, which are not restore
  // points yet. Count them apart so the total matches Backup health.
  const visibleCompletedCount = createMemo(
    () => filteredRecoverableArtifacts().filter(isCompletedRecoveryArtifact).length,
  );

  // Shared scope filters plus the per-view inline facet.
  const buildBackupsFilters = (): FilterDef[] => {
    const filters: FilterDef[] = [
      {
        id: 'node',
        label: 'Node',
        group: 'scope',
        options: nodeOptions,
        value: nodeFilter,
        setValue: setNodeFilter,
        defaultValue: '',
      },
      {
        id: 'location',
        label: 'Backup location',
        group: 'scope',
        options: locationOptions,
        value: () => locationSelection().key ?? locationFilter(),
        formatChipValue: (value, options) =>
          options.find((option) => option.value === value)?.label ?? 'Choose location',
        setValue: setLocationFilter,
        defaultValue: '',
      },
      {
        id: 'type',
        label: 'Type',
        group: 'scope',
        options: () => typeFilterOptions,
        value: typeFilter,
        setValue: setTypeFilter,
        defaultValue: '',
      },
    ];
    if (view() === 'date') {
      filters.push({
        id: 'source',
        label: 'Source',
        group: 'status',
        inline: true,
        options: () => RECOVERABLE_FILTERS,
        value: recoverableFilter,
        setValue: (v) => setRecoverableFilter(v as RecoverableFilterValue),
        defaultValue: 'all',
      });
      const dateKey = selectedDateKey();
      if (dateKey) {
        filters.push({
          id: 'day',
          label: 'Day',
          group: 'status',
          options: () => [
            { value: '', label: 'All days' },
            { value: dateKey, label: getRecoveryFilterDateLabel(dateKey) },
          ],
          value: () => selectedDateKey() ?? '',
          setValue: (v) => setSelectedDateKey(v || null),
          defaultValue: '',
        });
      }
    } else {
      const activeException = exceptionFilter();
      filters.push({
        id: 'posture',
        label: 'Protection',
        group: 'status',
        inline: true,
        options: () => COVERAGE_FILTERS,
        value: () => (exceptionFilter() ? '' : coverageFilter()),
        setValue: (v) => setCoverageFilter((v || 'all') as CoverageFilterValue),
        defaultValue: 'all',
      });
      if (activeException) {
        const exceptionLabel = backupExceptionGroupLabel(
          activeException,
          protectionPostures.policy(),
        );
        filters.push({
          id: 'reason',
          label: 'Backup health',
          group: 'status',
          options: () => [
            { value: '', label: 'All' },
            { value: activeException, label: exceptionLabel },
          ],
          value: () => exceptionFilter() ?? '',
          setValue: (v) =>
            setSearchParams(
              { [PROXMOX_BACKUPS_QUERY_PARAMS.reason]: v || null },
              { replace: true },
            ),
          defaultValue: '',
        });
      }
    }
    return filters;
  };
  // Another filter may be what hid the day's rows, so only then can the empty
  // list speak for the day.
  const onlyDayFiltered = (): boolean =>
    Boolean(selectedDateKey()) &&
    !search().trim() &&
    !nodeFilter() &&
    !locationFilter() &&
    !typeFilter() &&
    recoverableFilter() === 'all';
  const filteredEmptyDescription = () => {
    const issue = restorePointListIssue();
    if (onlyDayFiltered()) {
      return (
        issue?.dayDescription ??
        issue?.description ??
        (undatedEntryCount() > 0
          ? 'Only entries with a known date can match this day.'
          : 'A failed backup usually leaves none, and retention prunes older ones.')
      );
    }
    if (!issue) return undefined;
    return issue.kind === 'inventory' ||
      issue.kind === 'provider' ||
      issue.kind === 'collection-disabled'
      ? 'Change search or filters. The list is incomplete.'
      : 'Change search or filters. Pulse has not confirmed that the backup list is complete.';
  };
  const hasActiveBackupsFilters = (): boolean =>
    Boolean(
      search().trim() ||
      nodeFilter() ||
      locationFilter() ||
      typeFilter() ||
      coverageFilter() !== 'all' ||
      exceptionFilter() !== null ||
      recoverableFilter() !== 'all' ||
      selectedDateKey(),
    );
  const resetBackupsFilters = (): void =>
    setSearchParams(
      {
        [PROXMOX_BACKUPS_QUERY_PARAMS.query]: null,
        [PROXMOX_BACKUPS_QUERY_PARAMS.view]: null,
        [PROXMOX_BACKUPS_QUERY_PARAMS.node]: null,
        [PROXMOX_BACKUPS_QUERY_PARAMS.location]: null,
        [PROXMOX_BACKUPS_QUERY_PARAMS.type]: null,
        [PROXMOX_BACKUPS_QUERY_PARAMS.source]: null,
        [PROXMOX_BACKUPS_QUERY_PARAMS.posture]: null,
        [PROXMOX_BACKUPS_QUERY_PARAMS.reason]: null,
        [PROXMOX_BACKUPS_QUERY_PARAMS.day]: null,
      },
      { replace: true },
    );

  return (
    <div
      ref={inspection}
      role="region"
      aria-label="Backup inspection"
      tabIndex={-1}
      class="space-y-3"
    >
      <Show when={props.resourceReadIssue}>
        {(issue) => {
          const retryLabel = () =>
            issue().scope === 'workloads'
              ? 'Retry Proxmox workloads'
              : 'Retry backup server details';
          return (
            <div
              ref={retainRecoveryFocus}
              class={`${BACKUP_READ_NOTICE_CLASS} flex flex-wrap items-center justify-between gap-2`}
            >
              <p role="status">
                {issue().scope === 'workloads'
                  ? 'Proxmox workload inventory is unavailable. Pulse can still list restore points it can read, but cannot match them to guests or assess guest protection.'
                  : 'Backup server details are unavailable. This does not mean backups are missing.'}
              </p>
              <button
                type="button"
                class={BACKUP_RETRY_BUTTON_CLASS}
                aria-label={retryLabel()}
                aria-disabled={issue().loading()}
                onClick={() => {
                  if (!issue().loading())
                    void issue()
                      .retry()
                      .catch(() => undefined);
                }}
              >
                {issue().loading() ? 'Retrying…' : retryLabel()}
              </button>
            </div>
          );
        }}
      </Show>
      <For each={inventorySources}>
        {({ label, query }) => (
          <Show when={!query.resolvedOnce() || query.error()}>
            <div
              ref={retainRecoveryFocus}
              role="status"
              class={`${BACKUP_READ_NOTICE_CLASS} flex flex-wrap items-center justify-between gap-2`}
            >
              <span>
                {label} backup inventory is {query.error() ? 'unavailable' : 'loading'}. Counts are
                incomplete. {getAPIReadAccessErrorMessage(query.error())}
                <Show when={query.error() instanceof BackupInventoryFormatError}>
                  {' '}
                  The response format is invalid. Missing restore points do not mean no backups
                  exist.
                </Show>
              </span>
              <Show when={query.error()}>
                <button
                  type="button"
                  class={BACKUP_RETRY_BUTTON_CLASS}
                  aria-label={`Retry ${label} inventory`}
                  data-backup-inventory-retry
                  aria-disabled={query.loading()}
                  onClick={() => {
                    if (!query.loading()) void query.refetch();
                  }}
                >
                  {query.loading() ? 'Retrying…' : `Retry ${label} inventory`}
                </button>
              </Show>
            </div>
          </Show>
        )}
      </For>
      <Show
        when={
          inventoryShown() || (props.servers?.length ?? 0) > 0 ? disabledCollectionNotice() : null
        }
      >
        {(notice) => (
          <InlineNotice
            tone="warning"
            role="status"
            data-disabled-backup-collection=""
            data-testid="proxmox-backups-collection-disabled-banner"
          >
            <div class="flex flex-col gap-1.5">
              <p class="leading-5">
                <strong>{notice().headline}</strong> {notice().body}
              </p>
              <Show
                when={
                  (notice().showRecoverySettingsLink && canOpenRecoverySettings()) ||
                  (notice().showInfrastructureSettingsLink && canOpenInfrastructureSettings())
                }
              >
                <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                  <Show when={notice().showRecoverySettingsLink && canOpenRecoverySettings()}>
                    <A
                      href="/settings/system-recovery"
                      class="inline-flex min-h-11 items-center rounded-xs font-medium underline underline-offset-2 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
                    >
                      Open Recovery settings
                    </A>
                  </Show>
                  <Show
                    when={
                      notice().showInfrastructureSettingsLink && canOpenInfrastructureSettings()
                    }
                  >
                    <A
                      href="/settings/infrastructure"
                      class="inline-flex min-h-11 items-center rounded-xs font-medium underline underline-offset-2 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
                    >
                      Open Infrastructure settings
                    </A>
                  </Show>
                </div>
              </Show>
            </div>
          </InlineNotice>
        )}
      </Show>
      <Show
        when={
          collectionErrorBackupSources().length > 0 &&
          (inventoryShown() || (props.servers?.length ?? 0) > 0)
        }
      >
        <DisclosureNotice
          tone="warning"
          role="status"
          data-failed-backup-sources
          data-testid="proxmox-backups-collection-banner"
          headline="Some Proxmox backup collections failed."
        >
          Protection status, job counts, and restore points for affected sources show the last
          values received before polling failed. Check the affected Proxmox VE or PBS connections in
          Settings.
          <BackupStaleReadingDetail
            items={collectionErrorBackupSourceItems()}
            testId="proxmox-backups-collection-banner-detail"
          />
        </DisclosureNotice>
      </Show>
      <Show
        when={
          staleOnlyBackupSources().length > 0 &&
          (inventoryShown() || (props.servers?.length ?? 0) > 0)
        }
      >
        <DisclosureNotice
          tone="warning"
          role="status"
          data-stale-backup-sources
          data-testid="proxmox-backups-stale-banner"
          headline="Some Proxmox backup readings are stale."
        >
          Protection status, job counts, and restore points show the last values received before
          polling stopped.
          <BackupStaleReadingDetail
            items={staleBackupSourceItems()}
            testId="proxmox-backups-stale-banner-detail"
          />
        </DisclosureNotice>
      </Show>
      <Show
        when={!allInventoriesFailed()}
        fallback={
          <div ref={retainRecoveryFocus}>
            <PlatformErrorState
              title="Could not load Proxmox backup inventory"
              description="PVE and PBS backup inventories are unavailable. Counts are incomplete. Refresh to retry both sources."
              onRefresh={retryAllInventories}
            />
          </div>
        }
      >
        <Show
          when={inventoryShown()}
          fallback={
            <PlatformTableLoadingState
              title="Loading Proxmox backup inventory"
              description="Reading PBS backups, PVE backup files, guest snapshots, and recent backup tasks."
            />
          }
        >
          <div ref={retainEvidenceFocus} class="space-y-3">
            <Show when={protectionPostures.response.error}>
              <div
                ref={retainRecoveryFocus}
                role="status"
                class={`${BACKUP_READ_NOTICE_CLASS} flex flex-wrap items-center justify-between gap-2`}
              >
                <span>
                  Protection status is unavailable. Pulse is showing restore evidence without
                  guessing whether workloads are protected. The backup list may be incomplete.
                </span>
                <button
                  type="button"
                  class={BACKUP_RETRY_BUTTON_CLASS}
                  aria-label="Retry protection status"
                  aria-disabled={protectionPostures.response.loading}
                  onClick={() => {
                    if (!protectionPostures.response.loading) void protectionPostures.refetch();
                  }}
                >
                  {protectionPostures.response.loading ? 'Retrying…' : 'Retry protection status'}
                </button>
              </div>
            </Show>

            {/* The page answers in the order people ask: are my backups
                protected and did last night run (health beside jobs once
                there is room), is my backup server OK, then the restore
                points themselves. Health and jobs belong to the page, not to
                either restore-point view. */}
            <div class="grid gap-3 xl:[&:has([data-backup-jobs])]:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
              <ProxmoxBackupsCoverageStrip
                title="Backup health"
                datastoreProblems={datastoreJobFailures()}
                onSelectDatastoreProblem={revealBackupServers}
                rule={
                  <Show when={getBackupPostureRuleText(protectionPostures.policy())}>
                    {(rule) => <span data-coverage-posture-rule>{rule()}</span>}
                  </Show>
                }
                tail={
                  <span>
                    {recoveryModel().coverageSummary.recoverableArtifacts} completed restore{' '}
                    {recoveryModel().coverageSummary.recoverableArtifacts === 1
                      ? 'point'
                      : 'points'}
                    {qualifyRestorePointCounts() ? ' read' : ''}
                    <Show when={recoveryModel().coverageSummary.runningArtifacts > 0}>
                      {' · '}
                      {recoveryModel().coverageSummary.runningArtifacts} running
                    </Show>
                    <Show when={recoveryModel().coverageSummary.failedArtifacts > 0}>
                      {' · '}
                      {recoveryModel().coverageSummary.failedArtifacts} failed
                    </Show>
                    <Show when={recoveryModel().coverageSummary.withPBS > 0}>
                      {' · '}
                      {recoveryModel().coverageSummary.withPBS}{' '}
                      {recoveryModel().coverageSummary.withPBS === 1 ? 'target' : 'targets'} with{' '}
                      {getProxmoxBackupSourcePresentation('pbs').filterLabel}
                    </Show>
                    <Show when={workloadInventoryUnavailable() || orphanedTotalCount() > 0}>
                      {' · '}
                      {workloadInventoryUnavailable()
                        ? unassessedMatchingSummary()
                        : unmatchedSummary()}
                    </Show>
                    <Show when={restorePointListIssue()?.kind === 'protection-pending'}>
                      <span class="block">
                        Pulse is still checking whether the list is complete.
                      </span>
                    </Show>
                  </span>
                }
                verdict={backupVerdict()}
                staleNotice={staleBackupSourcesNotice()}
                staleKind={staleBackupHeaderKind()}
                retainedProtected={retainedProtectedCount()}
                collectionDisabledNotice={disabledCollectionNotice()}
                isGroupPressed={exceptionGroupPressed}
                onSelectGroup={selectExceptionGroup}
              />
              {props.summaryAside?.({
                selectedDay: selectedDateKey,
                onSelectDay: selectBackupDay,
                onRevealRestorePoints: () => revealRestorePoints(DAY_REVEAL_VISIBLE_PX),
                staleNotice: staleBackupSourcesNotice,
                staleKind: staleBackupHeaderKind,
              })}
            </div>

            <Show when={backupAlertsOff()}>
              <p class="text-xs text-muted" data-backup-alerts-off>
                Backup alerts are off.{' '}
                <Show when={canOpenBackupAlertSettings()}>
                  <A
                    href="/alerts/thresholds/proxmox#backups"
                    class="inline-flex min-h-11 items-center rounded-xs font-medium underline underline-offset-2 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
                  >
                    Open backup alert settings
                  </A>
                </Show>
              </p>
            </Show>

            <Show when={unreadBackupSourcesNotice()}>
              {(notice) => (
                <div role="status" class={BACKUP_READ_NOTICE_CLASS} data-unread-backup-sources>
                  {notice()}
                </div>
              )}
            </Show>
          </div>
        </Show>
      </Show>
      {/* Server health comes from /api/resources, not either backup inventory.
          Keep this owner mounted through loading, failure and ordinary retries,
          between the summary above and the restore points below. */}
      <Show when={(props.servers?.length ?? 0) > 0}>
        <div ref={backupServers} class="scroll-mt-4" data-backup-servers-section>
          <ProxmoxBackupServersTable
            servers={props.servers ?? []}
            backups={pbsArtifacts()}
            incompleteHistoryReaders={providerHistoryGaps().pbsReaders}
            disabledCollection={disabledCollection()}
            datastoreAlerts={props.datastoreAlerts}
            backupInventoryState={
              pbsBackups.error()
                ? 'unavailable'
                : pbsBackups.resolvedOnce()
                  ? 'available'
                  : 'loading'
            }
          />
        </div>
      </Show>
      {/* Restore points come last: By date and Coverage, reached by search or
          by tapping an exception above. Same readiness as the summary, whose
          loading or failure state already stands in for both. */}
      <Show when={!allInventoriesFailed() && inventoryShown()}>
        <div
          ref={(element) => {
            restorePoints = element;
            retainEvidenceFocus(element);
          }}
          class="space-y-3"
          data-backup-restore-points
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <PlatformSectionTabs tabs={backupViewTabs()} active={view()} ariaLabel="Backup views" />
            <Show when={view() === 'date'}>
              <Show
                when={selectedDateKey()}
                fallback={
                  <Show when={Boolean(props.summaryAside)}>
                    <p class="text-[11px] text-muted" data-backup-day-filter-hint>
                      Select a bar in Backup jobs to filter by day
                    </p>
                  </Show>
                }
              >
                {(dateKey) => (
                  <div
                    class="inline-flex items-center gap-2 rounded-md border border-blue-200 bg-blue-50 px-2 py-1 text-[11px] text-blue-800 dark:border-blue-800/60 dark:bg-blue-950/40 dark:text-blue-200"
                    data-backup-active-day
                  >
                    <span>
                      Filtered to{' '}
                      <strong class="font-semibold">{getRecoveryFilterDateLabel(dateKey())}</strong>
                    </span>
                    <button
                      type="button"
                      class="font-medium underline-offset-2 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
                      onClick={() => setSelectedDateKey(null)}
                    >
                      Clear day
                    </button>
                  </div>
                )}
              </Show>
            </Show>
          </div>
          <Show when={locationSelection().unresolved}>
            <div role="status" class={BACKUP_READ_NOTICE_CLASS}>
              The saved backup location cannot be identified uniquely in the current inventory.
              Choose a backup location again or clear the filter. No restore points are shown for
              this filter.
            </div>
          </Show>

          <Show when={view() === 'date' && undatedEntryCount() > 0}>
            <p class="text-xs text-amber-700 dark:text-amber-300" role="status">
              <Show
                when={selectedDateKey()}
                fallback="Backup entries with unavailable or future dates remain listed. Their ages are unknown."
              >
                {undatedEntryCount() === 1
                  ? '1 backup entry with an unknown date is hidden. Clear the day filter to see it.'
                  : `${undatedEntryCount()} backup entries with unknown dates are hidden. Clear the day filter to see them.`}
              </Show>
            </p>
          </Show>

          <FilterBar
            role="group"
            ariaLabel="Backups filters"
            isMobile={isMobile}
            search={{
              value: search,
              setValue: setSearch,
              placeholder: 'Search backups by workload, node, source, or status',
            }}
            filters={buildBackupsFilters()}
            showClearAll={hasActiveBackupsFilters}
            onClearAll={resetBackupsFilters}
            trailingControls={
              <PlatformResourceCounter
                visible={view() === 'date' ? visibleCompletedCount() : visibleLiveCount()}
                total={
                  view() === 'date'
                    ? recoveryModel().coverageSummary.recoverableArtifacts
                    : liveTotalCount()
                }
                rowNoun={
                  view() === 'date'
                    ? restorePointCountNoun(
                        recoveryModel().coverageSummary.recoverableArtifacts,
                        qualifyRestorePointCounts(),
                      )
                    : workloadInventoryUnavailable()
                      ? 'listed targets'
                      : 'targets'
                }
                detail={
                  view() === 'date'
                    ? describeIncompleteArtifacts(filteredRecoverableArtifacts())
                    : undefined
                }
              />
            }
          />

          <Show when={view() === 'date'}>
            <ProxmoxRecoverableTable
              artifacts={filteredRecoverableArtifacts()}
              hasAnyArtifacts={recoveryModel().recoverableArtifacts.length > 0}
              emptyIcon={props.emptyIcon}
              filteredEmptyTitle={
                onlyDayFiltered()
                  ? `No restore points ${qualifyRestorePointCounts() || undatedEntryCount() > 0 ? 'listed for' : 'from'} ${getRecoveryFilterDateLabel(selectedDateKey()!)}`
                  : undefined
              }
              filteredEmptyDescription={filteredEmptyDescription()}
              emptyTitle={restorePointListIssue()?.title ?? 'No backups yet'}
              emptyDescription={
                restorePointListIssue()?.description ??
                'PBS backups, PVE backup files, and guest snapshots will appear here when available.'
              }
              sortKey={recoverableSortKey}
              sortDirection={recoverableSortDirection}
              onSort={handleRecoverableSort}
              sizeMaxBytes={recoverableSizeMaxBytes()}
              groupByDay
              showWorkloadConnection={showWorkloadConnection()}
              showSourceConnection={showSourceConnection()}
              retainInspectionFocus={retainEvidenceFocus}
              staleNoticeForArtifact={artifactStaleNotice}
              onResetFilters={
                onlyDayFiltered()
                  ? () => setSelectedDateKey(null)
                  : hasActiveBackupsFilters()
                    ? resetBackupsFilters
                    : undefined
              }
              resetFiltersLabel={onlyDayFiltered() ? 'Show all days' : 'Reset filters'}
            />
          </Show>

          <Show when={view() === 'coverage'}>
            <Show when={evidenceLocationLabel()}>
              {(label) => (
                <InlineNotice
                  tone="info"
                  role="note"
                  aria-label="Backup location scope"
                  class="text-xs whitespace-normal wrap-anywhere"
                >
                  Backup ages and restore evidence below use {label()}. Protection assessments and
                  task history are workload-wide, not a rating of this location.
                </InlineNotice>
              )}
            </Show>
            <ProxmoxCoverageTable
              rows={liveCoverageRows()}
              identityRows={recoveryModel().coverageRows}
              hasAnyRows={liveTotalCount() > 0}
              protectionFilterPending={protectionFilterPending()}
              emptyIcon={props.emptyIcon}
              emptyTitle={
                workloadInventoryUnavailable()
                  ? 'Workload coverage unavailable'
                  : 'Nothing to check yet'
              }
              emptyDescription={
                workloadInventoryUnavailable()
                  ? 'Retry Proxmox workloads to check guest protection. Use By date to inspect listed restore points.'
                  : 'Each VM, container, and host appears here with its backup status.'
              }
              sortKey={coverageSortKey}
              sortDirection={coverageSortDirection}
              onSort={handleCoverageSort}
              expandedKey={expandedCoverageKey()}
              onToggleExpand={toggleCoverageExpansion}
              retainInspectionFocus={retainEvidenceFocus}
              showTaskColumn={coverageHasTask()}
              showWorkloadConnection={showWorkloadConnection()}
              evidenceLocationLabel={evidenceLocationLabel()}
              historyReadIncomplete={
                inventoryTransportIncomplete() ||
                !protectionPostures.resolvedOnce() ||
                Boolean(protectionPostures.response.error)
              }
              staleNoticeForRow={coverageRowStaleNotice}
              onToggleExclude={
                canManageCoverageExclusion() ? handleToggleCoverageExclusion : undefined
              }
              savingExclusionKey={savingExclusionKey()}
              exclusionError={exclusionError()}
              onResetFilters={hasActiveBackupsFilters() ? resetBackupsFilters : undefined}
            />

            <Show when={orphanedTotalCount() > 0}>
              <div ref={retainEvidenceFocus} class="rounded-lg border border-border-subtle">
                <button
                  type="button"
                  onClick={() => setShowOrphaned((v) => !v)}
                  class="flex w-full flex-wrap items-center justify-between gap-2 px-3 py-2 text-left"
                  aria-expanded={showOrphaned()}
                >
                  <span class="flex min-w-0 items-center gap-2 text-[11px] font-semibold uppercase tracking-[0.18em] text-muted">
                    <ChevronRightIcon
                      class={`h-3.5 w-3.5 shrink-0 transition-transform ${showOrphaned() ? 'rotate-90' : ''}`}
                      aria-hidden="true"
                    />
                    <span>
                      {workloadInventoryUnavailable()
                        ? unassessedMatchingSummary()
                        : unmatchedSummary()}
                    </span>
                  </span>
                  <span class="w-full text-[11px] text-muted sm:w-auto">
                    {workloadInventoryUnavailable()
                      ? 'Matches cannot be checked without the workload inventory'
                      : 'Not matched to a single monitored guest'}
                  </span>
                </button>
                <Show when={showOrphaned()}>
                  <div class="border-t border-border-subtle p-2">
                    <ProxmoxCoverageTable
                      rows={orphanedCoverageRows()}
                      hasAnyRows={orphanedTotalCount() > 0}
                      emptyIcon={props.emptyIcon}
                      emptyTitle="No unmatched backups"
                      emptyDescription="Backups without an unambiguous live guest match will appear here."
                      sortKey={coverageSortKey}
                      sortDirection={coverageSortDirection}
                      onSort={handleCoverageSort}
                      expandedKey={expandedCoverageKey()}
                      onToggleExpand={toggleCoverageExpansion}
                      retainInspectionFocus={retainEvidenceFocus}
                      showTaskColumn={coverageHasTask()}
                      showWorkloadConnection={showWorkloadConnection()}
                      evidenceLocationLabel={evidenceLocationLabel()}
                      guestMatchingUnavailable={workloadInventoryUnavailable()}
                      historyReadIncomplete={
                        inventoryTransportIncomplete() ||
                        !protectionPostures.resolvedOnce() ||
                        Boolean(protectionPostures.response.error)
                      }
                      staleNoticeForRow={coverageRowStaleNotice}
                      onResetFilters={hasActiveBackupsFilters() ? resetBackupsFilters : undefined}
                    />
                  </div>
                </Show>
              </div>
            </Show>
          </Show>
        </div>
      </Show>
    </div>
  );
};

export default ProxmoxBackupsTable;
