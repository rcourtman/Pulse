import { createEffect, createMemo, createSignal } from 'solid-js';
import { useLocation, useNavigate } from '@solidjs/router';
import {
  SUMMARY_TIME_RANGE_LABEL,
  SUMMARY_TIME_RANGE_MS,
  type SummaryTimeRange,
} from '@/components/shared/summaryTimeRange';
import { buildStorageCapacityDeltaPresentation } from '@/features/storageBackups/storageCapacityDeltaPresentation';
import {
  extractPhysicalDiskFreshness,
  extractPhysicalDiskPresentationData,
  filterAndSortPhysicalDisks,
  getPhysicalDiskHostLabel,
} from '@/features/storageBackups/diskPresentation';
import { getStorageRecordHostLabel } from '@/features/storageBackups/recordPresentation';
import type { StorageFreshnessWarningKind } from '@/features/storageBackups/models';
import {
  compareStaleSourceItems,
  pickLongerReportedAge,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import {
  resolvePhysicalDiskMetricResourceId,
  resolveStorageRecordMetricResourceId,
} from '@/features/storageBackups/storageMetricsIdentity';
import { useKioskMode } from '@/hooks/useKioskMode';
import { useSummaryPageInteractionState } from '@/components/shared/summaryTableFocus';
import { getProxmoxData } from '@/utils/resourcePlatformData';
import { matchesPhysicalDiskNode } from './diskResourceUtils';
import { useStorageExpansionState } from './useStorageExpansionState';
import { useStorageFilterState } from './useStorageFilterState';
import { useStoragePageData } from './useStoragePageData';
import { useStoragePageFilters } from './useStoragePageFilters';
import { useStoragePageResources, type StoragePageResourceSource } from './useStoragePageResources';
import { useStoragePageStatus } from './useStoragePageStatus';
import { useStorageResourceHighlight } from './useStorageResourceHighlight';
import { useStorageSummaryCharts } from './useStorageSummaryCharts';
import {
  DEFAULT_STORAGE_SELECTED_NODE_ID,
  DEFAULT_STORAGE_SOURCE_FILTER,
  DEFAULT_STORAGE_DISK_GROUP_FILTER,
  DEFAULT_STORAGE_DISK_ROLE_FILTER,
  resolveProxmoxStorageNode,
} from './storagePageState';

interface StorageStaleReadingsNotice {
  kind: 'pools' | 'disks';
  items: StaleSourceItem[];
}

const GENERIC_STORAGE_HOST_PATTERN = /^(unknown|unassigned|shared(?:\s*·.*)?|cluster)$/i;
const MIN_VALID_STALE_TIMESTAMP_MS = Date.UTC(2000, 0, 1);

const normalizeStaleTimestamp = (value: number | null | undefined): number | null =>
  typeof value === 'number' && Number.isFinite(value) && value >= MIN_VALID_STALE_TIMESTAMP_MS
    ? value
    : null;

const groupStaleSourceItems = (
  entries: readonly {
    id: string;
    name: string;
    lastReadingMs: number | null;
    reportedAge: string | null;
  }[],
): StaleSourceItem[] => {
  const grouped = new Map<string, StaleSourceItem>();
  for (const entry of entries) {
    const label = entry.name.trim() || entry.id;
    const key = label.toLowerCase();
    const existing = grouped.get(key);
    if (!existing) {
      grouped.set(key, {
        id: entry.id,
        name: label,
        lastReadingMs: entry.lastReadingMs,
        reportedAge: entry.reportedAge,
      });
      continue;
    }
    if (
      entry.lastReadingMs !== null &&
      (existing.lastReadingMs === null || entry.lastReadingMs < existing.lastReadingMs)
    ) {
      existing.lastReadingMs = entry.lastReadingMs;
    }
    existing.reportedAge = pickLongerReportedAge(existing.reportedAge, entry.reportedAge);
  }
  return Array.from(grouped.values()).sort((a, b) => compareStaleSourceItems(a, b));
};

type UseStoragePageModelOptions = {
  forcedSourceFilter?: () => string | undefined;
  resourceSource?: StoragePageResourceSource;
  // False while a platform page keeps Storage mounted behind another tab.
  routeActive?: () => boolean;
};

export const useStoragePageModel = (options: UseStoragePageModelOptions = {}) => {
  const navigate = useNavigate();
  const location = useLocation();
  const kioskMode = useKioskMode();
  const [hoveredStorageRowId, setHoveredStorageResourceId] = createSignal<string | null>(null);
  const [selectedDiskId, setSelectedDiskId] = createSignal<string | null>(null);
  // Growth column on the storage table is anchored to a 24h window. The
  // standalone summary chart that let operators retune the range was
  // retired with the platform-first IA migration; nothing reads or sets
  // this now, so the previous persistent signal collapsed to a constant.
  const summaryTimeRange = (): SummaryTimeRange => '24h';
  const {
    state,
    activeAlerts,
    reconnect,
    storageResources,
    nodes,
    physicalDisks: allPhysicalDisks,
    getDiskAlertResourceIds,
    getDiskAlerts,
    cephResources,
    alertsEnabled,
  } = useStoragePageResources({ resourceSource: options.resourceSource });

  const {
    search,
    setSearch,
    sourceFilter,
    setSourceFilter: setRouteSourceFilter,
    healthFilter,
    diskRoleFilter,
    setDiskRoleFilter,
    diskGroupFilter,
    setDiskGroupFilter,
    setHealthFilter,
    view,
    setView,
    selectedNodeId: requestedNodeId,
    setSelectedNodeId,
    sortKey,
    setSortKey,
    sortDirection,
    setSortDirection,
    groupBy,
    setGroupBy,
  } = useStoragePageFilters({
    location,
    navigate,
    lockedSourceFilter: options.forcedSourceFilter,
  });
  const isProxmoxStorage = () => options.forcedSourceFilter?.() === 'proxmox-all';
  // Both reset actions clear user choices. The platform still owns the source.
  const setSourceFilter = (value: string) => {
    if (!isProxmoxStorage()) setRouteSourceFilter(value);
  };

  // The route owns this scope even when inventory has not arrived, the host
  // disappeared or it has no disks. Only the ordinary picker follows options.
  const linkedNode = createMemo(() => {
    const id = requestedNodeId();
    if (!isProxmoxStorage() || id === DEFAULT_STORAGE_SELECTED_NODE_ID) {
      return undefined;
    }
    return (
      resolveProxmoxStorageNode(nodes(), id) ?? {
        label: storageResources.loading() ? id : `${id} (unavailable)`,
        matches: () => false,
      }
    );
  });
  // Linked resources are already scoped. Do not also match picker labels.
  const selectedNodeId = () =>
    linkedNode() ? DEFAULT_STORAGE_SELECTED_NODE_ID : requestedNodeId();
  const scopedStorage = createMemo(() => {
    const scope = linkedNode();
    const pools = storageResources.resources();
    return scope ? pools.filter(scope.matches) : pools;
  });
  const physicalDisks = createMemo(() => {
    const scope = linkedNode();
    return scope ? allPhysicalDisks().filter(scope.matches) : allPhysicalDisks();
  });
  const storageSummaryCharts = useStorageSummaryCharts({
    timeRange: summaryTimeRange,
    nodeId: requestedNodeId,
    enabled: options.routeActive,
    caller: 'useStoragePageModel',
    deferInitialLoad: true,
  });
  const storageGrowthRangeLabel = createMemo(
    () => SUMMARY_TIME_RANGE_LABEL[summaryTimeRange()] ?? summaryTimeRange(),
  );
  const storageGrowthColumnLabel = createMemo(() => `Growth (${storageGrowthRangeLabel()})`);
  const storageGrowthBySeriesId = createMemo(() => {
    const growth = new Map<string, ReturnType<typeof buildStorageCapacityDeltaPresentation>>();
    const pools = storageSummaryCharts.data()?.pools ?? {};
    for (const [seriesId, pool] of Object.entries(pools)) {
      growth.set(
        seriesId,
        buildStorageCapacityDeltaPresentation(
          pool.used ?? [],
          storageGrowthRangeLabel(),
          SUMMARY_TIME_RANGE_MS[summaryTimeRange()],
        ),
      );
    }
    return growth;
  });

  const {
    records,
    getRecordAlertState,
    getRecordAlerts,
    nodeOptions,
    diskNodeOptions,
    nodeOnlineByLabel,
    sourceOptions,
    diskSourceOptions,
    diskRoleOptions,
    diskGroupOptions,
    filteredRecords,
    groupedRecords,
  } = useStoragePageData({
    state: () => state,
    resources: scopedStorage,
    activeAlerts,
    alertsEnabled,
    nodes,
    physicalDisks,
    cephResources,
    search,
    sourceFilter,
    healthFilter,
    selectedNodeId,
    sortKey,
    sortDirection,
    storageGrowthBySeriesId,
    groupBy,
  });

  const surfaceInitialDataReceived = createMemo(
    () => records().length > 0 || !storageResources.loading() || Boolean(storageResources.error()),
  );
  const surfaceConnected = createMemo(
    () => storageResources.loading() || records().length > 0 || !storageResources.error(),
  );
  const reconnectSurface = () => {
    void storageResources.refetch();
    reconnect();
  };
  const { expandedGroups, expandedPoolId, setExpandedPoolId, toggleGroup } =
    useStorageExpansionState({
      groupBy,
      groupedKeys: () => groupedRecords().map((group) => group.key),
      view,
    });
  const storageRecordMetricIds = createMemo(() => {
    const ids = new Map<string, string>();
    for (const record of records()) {
      ids.set(record.id, resolveStorageRecordMetricResourceId(record));
    }
    return ids;
  });
  const physicalDiskMetricIds = createMemo(() => {
    const ids = new Map<string, string>();
    for (const disk of physicalDisks()) {
      ids.set(disk.id, resolvePhysicalDiskMetricResourceId(disk));
    }
    return ids;
  });
  const hoveredStorageResourceId = createMemo(() => {
    const hoveredId = hoveredStorageRowId();
    if (!hoveredId) return null;
    if (view() === 'disks') {
      return physicalDiskMetricIds().get(hoveredId) ?? hoveredId;
    }
    return storageRecordMetricIds().get(hoveredId) ?? hoveredId;
  });
  const focusedStorageResourceId = createMemo(() => {
    if (view() === 'disks') {
      const selectedId = selectedDiskId();
      if (!selectedId) return null;
      return physicalDiskMetricIds().get(selectedId) ?? selectedId;
    }
    const expandedId = expandedPoolId();
    if (!expandedId) return null;
    return storageRecordMetricIds().get(expandedId) ?? expandedId;
  });
  const storageGroupKeyByMetricSeriesId = createMemo(() => {
    const keys = new Map<string, string>();
    for (const group of groupedRecords()) {
      for (const record of group.items) {
        keys.set(resolveStorageRecordMetricResourceId(record), group.key);
      }
    }
    return keys;
  });
  const clearPinnedSummaryScope = () => {
    setExpandedPoolId(null);
    setSelectedDiskId(null);
  };
  const clearStorageFilters = () => {
    setSearch('');
    setSourceFilter(DEFAULT_STORAGE_SOURCE_FILTER);
    setDiskRoleFilter(DEFAULT_STORAGE_DISK_ROLE_FILTER);
    setDiskGroupFilter(DEFAULT_STORAGE_DISK_GROUP_FILTER);
    setStorageFilterStatus('all');
    setSelectedNodeId(DEFAULT_STORAGE_SELECTED_NODE_ID);
  };
  const clearPageStateOnEscape = () => {
    clearPinnedSummaryScope();
    // Dismissing a search or popover must not broaden a linked node scope.
    if (!linkedNode()) clearStorageFilters();
  };

  createEffect(() => {
    view();
    setHoveredStorageResourceId(null);
  });

  const {
    nodeFilterOptions,
    sourceFilterOptions,
    diskRoleFilterOptions,
    diskGroupFilterOptions,
    storageFilterGroupBy,
    storageFilterStatus,
    setStorageFilterStatus,
  } = useStorageFilterState({
    view,
    nodeOptions,
    diskNodeOptions,
    selectedNodeId,
    setSelectedNodeId,
    sourceOptions,
    diskSourceOptions,
    diskRoleOptions,
    diskGroupOptions,
    sourceFilter,
    setSourceFilter,
    lockedSourceFilter: options.forcedSourceFilter,
    healthFilter,
    setHealthFilter,
    diskRoleFilter,
    setDiskRoleFilter,
    diskGroupFilter,
    setDiskGroupFilter,
    groupBy,
  });

  const { isLoadingPools } = useStoragePageStatus({
    loading: storageResources.loading,
    filteredRecordCount: () => filteredRecords().length,
    view,
  });

  const highlightedRecordId = useStorageResourceHighlight({
    locationPathname: () => location.pathname,
    locationSearch: () => location.search,
    navigate,
    records,
    expandedPoolId,
    setExpandedPoolId,
    active: options.routeActive,
  });
  const summaryInteraction = useSummaryPageInteractionState({
    clearPinnedScope: clearPinnedSummaryScope,
    hoveredSeriesId: hoveredStorageResourceId,
    focusedSeriesId: focusedStorageResourceId,
    onEscapeClear: clearPageStateOnEscape,
    revealActiveSeries: (seriesId) => {
      // Focus only ever names a row in the active view, so reveal never
      // switches views; it reopens a focused pool's collapsed group.
      if (view() !== 'pools') {
        return;
      }
      const groupKey = storageGroupKeyByMetricSeriesId().get(seriesId);
      if (groupKey && !expandedGroups().has(groupKey)) {
        toggleGroup(groupKey);
      }
    },
  });

  const resolveDiskPresentation = (disk: ReturnType<typeof physicalDisks>[number]) => {
    const raw = extractPhysicalDiskPresentationData(disk, undefined, getDiskAlertResourceIds(disk));
    const parentNode = disk.parentId
      ? nodes().find((node) => node.id === disk.parentId)
      : undefined;
    const hostLabel =
      disk.proxmox?.nodeDisplayName?.trim() ||
      parentNode?.proxmox?.nodeDisplayName?.trim() ||
      parentNode?.displayName?.trim() ||
      parentNode?.name?.trim() ||
      getProxmoxData(disk)?.nodeName?.trim() ||
      disk.parentName?.trim() ||
      getPhysicalDiskHostLabel(raw, disk);
    return hostLabel && hostLabel !== raw.node ? { ...raw, node: hostLabel } : raw;
  };

  const visiblePhysicalDisks = createMemo(() => {
    if (view() !== 'disks') return [];
    const selectedNode =
      selectedNodeId() === DEFAULT_STORAGE_SELECTED_NODE_ID
        ? null
        : (nodes().find((node) => node.id === selectedNodeId()) ?? null);
    return filterAndSortPhysicalDisks(physicalDisks(), {
      selectedNode,
      sourceFilter: sourceFilter(),
      healthFilter: healthFilter(),
      roleFilter: diskRoleFilter(),
      groupFilter: diskGroupFilter(),
      searchTerm: search(),
      getDiskData: resolveDiskPresentation,
      matchesNode: matchesPhysicalDiskNode,
    });
  });

  const staleReadingsNoticeKind = createMemo<'pools' | 'disks' | null>(() => {
    if (view() === 'disks') {
      const visibleDisks = visiblePhysicalDisks();
      return visibleDisks.some((disk) => extractPhysicalDiskFreshness(disk).freshness === 'stale')
        ? 'disks'
        : null;
    }
    return filteredRecords().some((record) => record.freshness === 'stale') ? 'pools' : null;
  });

  const buildFreshnessNotice = (
    warning: StorageFreshnessWarningKind,
  ): StorageStaleReadingsNotice | null => {
    const kind = staleReadingsNoticeKind();
    if (!kind) return null;
    if (kind === 'disks') {
      const diskEntries = visiblePhysicalDisks().flatMap((disk) => {
        const freshness = extractPhysicalDiskFreshness(disk);
        if (
          freshness.freshness !== 'stale' ||
          (freshness.freshnessWarning ?? 'stale') !== warning
        ) {
          return [];
        }
        const host = resolveDiskPresentation(disk).node?.trim() || '';
        const name =
          host && !GENERIC_STORAGE_HOST_PATTERN.test(host) ? host : disk.name?.trim() || disk.id;
        return [
          {
            id: disk.id,
            name,
            lastReadingMs: normalizeStaleTimestamp(freshness.observedAt),
            reportedAge: freshness.reportedAge?.trim() || null,
          },
        ];
      });
      if (diskEntries.length === 0) return null;
      return {
        kind: 'disks',
        items: groupStaleSourceItems(diskEntries),
      };
    }
    const poolEntries = filteredRecords().flatMap((record) => {
      if (record.freshness !== 'stale' || (record.freshnessWarning ?? 'stale') !== warning) {
        return [];
      }
      const host = getStorageRecordHostLabel(record).trim();
      const name =
        host && !GENERIC_STORAGE_HOST_PATTERN.test(host) ? host : record.name.trim() || record.id;
      const lastReadingMs =
        record.freshnessObservedAt !== undefined
          ? normalizeStaleTimestamp(record.freshnessObservedAt)
          : normalizeStaleTimestamp(record.observedAt);
      return [
        {
          id: record.id,
          name,
          lastReadingMs,
          reportedAge: record.freshnessReportedAge?.trim() || null,
        },
      ];
    });
    if (poolEntries.length === 0) return null;
    return {
      kind: 'pools',
      items: groupStaleSourceItems(poolEntries),
    };
  };

  const staleReadingsNotice = createMemo<StorageStaleReadingsNotice | null>(() =>
    buildFreshnessNotice('stale'),
  );
  const collectionFailureNotice = createMemo<StorageStaleReadingsNotice | null>(() =>
    buildFreshnessNotice('collection'),
  );

  return {
    activeSummaryStorageResourceId: summaryInteraction.activeSeriesId,
    staleReadingsNotice,
    collectionFailureNotice,
    staleReadingsNoticeKind,
    clearPinnedSummaryScope,
    clearStorageFilters,
    kioskMode,
    reconnect: reconnectSurface,
    storageGrowthBySeriesId,
    storageGrowthColumnLabel,
    linkedNodeLabel: () => linkedNode()?.label,
    selectedNodeId,
    setSelectedNodeId,
    view,
    setView,
    search,
    setSearch,
    sourceFilter,
    setSourceFilter,
    healthFilter,
    diskRoleFilter,
    setDiskRoleFilter,
    diskRoleOptions: diskRoleFilterOptions,
    diskGroupFilter,
    setDiskGroupFilter,
    diskGroupOptions: diskGroupFilterOptions,
    sortKey,
    setSortKey,
    sortDirection,
    setSortDirection,
    groupBy,
    setGroupBy,
    storageFilterStatus,
    setStorageFilterStatus,
    storageFilterGroupBy,
    sourceFilterOptions,
    nodeFilterOptions,
    connected: surfaceConnected,
    filteredRecords,
    initialDataReceived: surfaceInitialDataReceived,
    nodeOptions,
    physicalDisks,
    getDiskAlertResourceIds,
    getDiskAlerts,
    nodes,
    groupedRecords,
    expandedGroups,
    toggleGroup,
    expandedPoolId,
    setExpandedPoolId,
    nodeOnlineByLabel,
    highlightedRecordId,
    getRecordAlertState,
    getRecordAlerts,
    hoveredStorageResourceId,
    isLoadingPools,
    selectedDiskId,
    setClearSurfaceRootRef: summaryInteraction.setClearSurfaceRootRef,
    setHoveredStorageResourceId,
    setSelectedDiskId,
    setSummaryTableRootRef: summaryInteraction.setTableRootRef,
  };
};
