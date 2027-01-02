import { createMemo, type Component, type JSX } from 'solid-js';
import { TableCell, TableRow } from '@/components/shared/Table';
import { asTrimmedString } from '@/utils/stringUtils';
import {
  PlatformWindowedRows,
  PlatformResponsiveTableLabel,
  PlatformSortableTableHead,
  PlatformTableNumberValue,
  createPlatformTableFilterState,
  createPlatformTableSortState,
  formatPlatformTableTextValue,
  getPlatformTableCellClassForKind,
  summarizePlatformTableValues,
  PlatformTableShell,
  type PlatformTableSortValue,
} from '@/features/platformPage/sharedPlatformPage';
import {
  createPlatformResourceLabelResolver,
  getPlatformResourceDetailRowClass,
} from '@/features/platformPage/PlatformResourceDetailTableRow';
import type { Resource } from '@/types/resource';
import {
  filterKubernetesResources,
  kubernetesScopeLabel,
  mapKubernetesAutoscalerStatus,
  type KubernetesResourceStatusFilter,
  isSingleKubernetesCluster,
} from './kubernetesPageModel';
import { KubernetesScopeText } from './KubernetesScopeText';
import {
  KubernetesDetailRow,
  KubernetesRowLead,
  KubernetesTableFrame,
  createKubernetesDetailState,
} from './KubernetesRecordDetail';

const autoscalerName = (resource: Resource): string =>
  asTrimmedString(resource.displayName) || asTrimmedString(resource.name) || resource.id;

const targetRef = (resource: Resource): string =>
  formatPlatformTableTextValue(
    [resource.kubernetes?.targetKind, resource.kubernetes?.targetName].filter(Boolean).join('/'),
  );

const metricSources = (resource: Resource): { label: string; title: string } => {
  const sources = summarizePlatformTableValues(resource.kubernetes?.metricTypes, { maxVisible: 3 });
  if (sources.values.length === 0)
    return { label: 'Default CPU', title: 'Default CPU utilization' };
  return sources;
};

const labelSummary = (resource: Resource): { label: string; title: string } => {
  return summarizePlatformTableValues(resource.tags);
};

const bounds = (resource: Resource): string => {
  const min = resource.kubernetes?.minReplicas;
  const max = resource.kubernetes?.maxReplicas;
  if (typeof min !== 'number' && typeof max !== 'number') return '—';
  return `${min ?? '—'}-${max ?? '—'}`;
};

// The API leaves zero counts out, so an autoscaler that has its limits but no
// count is at 0 pods, as its drawer says.
const replicaCount = (
  resource: Resource,
  key: 'currentReplicas' | 'desiredReplicas',
): number | undefined =>
  resource.kubernetes?.[key] ?? (resource.kubernetes?.maxReplicas ? 0 : undefined);

// Bounds ("1-10"), Metrics, and Labels are composite summaries with no single
// scalar to order on, so they stay non-sortable.
const KUBERNETES_AUTOSCALING_SORT_KEYS = [
  'autoscaler',
  'scope',
  'target',
  'current',
  'desired',
] as const;

type KubernetesAutoscalingSortKey = (typeof KUBERNETES_AUTOSCALING_SORT_KEYS)[number];

const getKubernetesAutoscalingSortValue = (
  resource: Resource,
  key: KubernetesAutoscalingSortKey,
): PlatformTableSortValue => {
  switch (key) {
    case 'autoscaler':
      return autoscalerName(resource);
    case 'scope':
      return kubernetesScopeLabel(resource);
    case 'target': {
      const target = targetRef(resource);
      return target === '—' ? null : target;
    }
    case 'current':
      return replicaCount(resource, 'currentReplicas') ?? null;
    case 'desired':
      return replicaCount(resource, 'desiredReplicas') ?? null;
    default:
      key satisfies never;
      return null;
  }
};

export const KubernetesAutoscalingTable: Component<{
  resources: Resource[];
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
  title?: string;
  showToolbar?: boolean;
  externalSearch?: () => string;
  externalStatus?: () => KubernetesResourceStatusFilter;
}> = (props) => {
  const singleCluster = createMemo(() => isSingleKubernetesCluster(props.resources));
  const tableState = createPlatformTableFilterState({
    resources: () => props.resources,
    initialStatus: 'all' as KubernetesResourceStatusFilter,
    filter: filterKubernetesResources,
    externalSearch: props.externalSearch,
    externalStatus: props.externalStatus,
  });
  const drawer = createKubernetesDetailState('kubernetes-autoscaling-drawer');
  const resolveResourceLabel = createPlatformResourceLabelResolver(() => props.resources);
  const sort = createPlatformTableSortState({
    storageKey: 'kubernetesAutoscaling',
    sortKeys: KUBERNETES_AUTOSCALING_SORT_KEYS,
    descendingFirst: ['current', 'desired'],
  });
  const sortedRows = createMemo(() =>
    sort.sortRows(tableState.filtered(), getKubernetesAutoscalingSortValue),
  );

  return (
    <KubernetesTableFrame
      hasResources={props.resources.length > 0}
      emptyIcon={props.emptyIcon}
      emptyTitle={props.emptyTitle}
      emptyDescription={props.emptyDescription}
      showToolbar={props.showToolbar}
      rowNoun="autoscalers"
      filteredEmptyNoun="Kubernetes autoscalers"
      tableState={tableState}
    >
      <PlatformTableShell
        title={props.title ?? 'HorizontalPodAutoscalers'}
        tableClass="min-w-full table-fixed text-xs md:min-w-[1080px]"
        header={
          <>
            <PlatformSortableTableHead
              kind="name"
              sort={sort}
              sortKey="autoscaler"
              class="platform-table-mobile-w-30 md:w-[19%]"
            >
              Autoscaler
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="text"
              sort={sort}
              sortKey="scope"
              class="hidden sm:table-cell md:w-[16%]"
            >
              Scope
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="text"
              sort={sort}
              sortKey="target"
              class="platform-table-mobile-w-20 md:w-[21%]"
            >
              Target
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="text"
              sort={sort}
              class="platform-table-mobile-w-20 md:w-[10%]"
            >
              Bounds
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="numeric-value"
              sort={sort}
              sortKey="current"
              class="platform-table-mobile-w-15 md:w-[8%]"
            >
              <PlatformResponsiveTableLabel compact="Now" full="Current" />
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="numeric-value"
              sort={sort}
              sortKey="desired"
              class="platform-table-mobile-w-15 md:w-[8%]"
            >
              <PlatformResponsiveTableLabel compact="Goal" full="Desired" />
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="text"
              sort={sort}
              class="hidden sm:table-cell md:w-[11%]"
            >
              Metrics
            </PlatformSortableTableHead>
            <PlatformSortableTableHead
              kind="text"
              sort={sort}
              class="hidden lg:table-cell md:w-[7%]"
            >
              Labels
            </PlatformSortableTableHead>
          </>
        }
        body={
          <>
            <PlatformWindowedRows items={sortedRows} estimatedRowHeight={32}>
              {(resource) => {
                const indicator = () => mapKubernetesAutoscalerStatus(resource);
                const name = () => autoscalerName(resource);
                const target = () => targetRef(resource);
                const metrics = () => metricSources(resource);
                const labels = () => labelSummary(resource);
                const isExpanded = () => drawer.isExpanded(resource);

                return (
                  <>
                    <TableRow
                      class={`${getPlatformResourceDetailRowClass(isExpanded())} text-[11px] sm:text-xs`}
                      data-kubernetes-autoscaling-row={resource.id}
                      onClick={() => drawer.toggle(resource)}
                    >
                      <TableCell class={getPlatformTableCellClassForKind('name')}>
                        <KubernetesRowLead
                          resource={resource}
                          drawer={drawer}
                          label={name()}
                          status={indicator()}
                          staleScope="autoscaling"
                        />
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('text')} hidden text-base-content sm:table-cell`}
                      >
                        <KubernetesScopeText resource={resource} singleCluster={singleCluster()} />
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                      >
                        <span class="block truncate" title={target()}>
                          {target()}
                        </span>
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('text')} text-base-content`}
                      >
                        {bounds(resource)}
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                      >
                        <PlatformTableNumberValue
                          value={replicaCount(resource, 'currentReplicas')}
                        />
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                      >
                        <PlatformTableNumberValue
                          value={replicaCount(resource, 'desiredReplicas')}
                        />
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('text')} hidden text-base-content sm:table-cell`}
                      >
                        <span class="block truncate" title={metrics().title}>
                          {metrics().label}
                        </span>
                      </TableCell>
                      <TableCell
                        class={`${getPlatformTableCellClassForKind('text')} hidden text-base-content lg:table-cell`}
                      >
                        <span class="block truncate" title={labels().title}>
                          {labels().label}
                        </span>
                      </TableCell>
                    </TableRow>
                    <KubernetesDetailRow
                      resource={resource}
                      statusIndicator={indicator()}
                      drawer={drawer}
                      colSpan={8}
                      resolveResourceLabel={resolveResourceLabel}
                    />
                  </>
                );
              }}
            </PlatformWindowedRows>
          </>
        }
      />
    </KubernetesTableFrame>
  );
};

export default KubernetesAutoscalingTable;
