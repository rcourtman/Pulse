import { Show, createMemo } from 'solid-js';
import X from 'lucide-solid/icons/x';
import { useBreakpoint } from '@/hooks/useBreakpoint';
import type { Alert } from '@/types/api';
import type { AlertIntentSignal } from '@/api/alertIntentPolicies';
import {
  ALERT_BULK_EDIT_CLEAR_LABEL,
  getAlertBulkEditOpenLabel,
} from '@/utils/alertBulkEditPresentation';
import { ActionIconButton } from '@/components/shared/Button';
import { useObservedElementWidth } from '@/hooks/useObservedElementWidth';
import { useAlertResourceTableState } from './useAlertResourceTableState';
import type { GroupHeaderMeta, Resource } from '@/features/alerts/thresholds/tableTypes';
import {
  resetAlertResourceGlobalDefaults,
  type AlertResourceGlobalDefaultFallback,
} from './alertResourceTableModel';
import { AlertResourceTableDesktop } from './AlertResourceTableDesktop';
import { AlertResourceTableMobile } from './AlertResourceTableMobile';

export type { GroupHeaderMeta, Resource } from '@/features/alerts/thresholds/tableTypes';

export interface ResourceTableProps {
  title: string;
  onConfigureResourceIntent?: (
    resourceId: string,
    signal: AlertIntentSignal,
    label?: string,
  ) => void;
  resources?: Resource[];
  groupedResources?: Record<string, Resource[]>;
  columns: string[];
  activeAlerts?: Record<string, Alert>;
  emptyMessage?: string;
  onEdit: (
    resourceId: string,
    thresholds: Record<string, number | undefined>,
    defaults: Record<string, number | undefined>,
    note: string | undefined,
  ) => void;
  onSaveEdit: (resourceId: string) => void;
  onCancelEdit: () => void;
  onRemoveOverride: (resourceId: string) => void;
  onToggleDisabled?: (resourceId: string) => void;
  onToggleNodeConnectivity?: (nodeId: string) => void;
  /** Omit the all-alerts control for connectivity-only resource tables. */
  showAlertsColumn?: boolean;
  showOfflineAlertsColumn?: boolean; // Show separate column for offline/connectivity alerts
  globalOfflineSeverity?: 'warning' | 'critical';
  onSetGlobalOfflineState?: (state: OfflineState) => void;
  onSetOfflineState?: (resourceId: string, state: OfflineState) => void;
  onToggleBackup?: (resourceId: string, forceState?: boolean) => void;
  onToggleSnapshot?: (resourceId: string, forceState?: boolean) => void;
  showDelayColumn?: boolean;
  globalDelaySeconds?: number;
  editingId: () => string | null;
  editingThresholds: () => Record<string, number | undefined>;
  setEditingThresholds: (value: Record<string, number | undefined>) => void;
  formatMetricValue: (metric: string, value: number | undefined) => string;
  hasActiveAlert: (resource: Resource, metric: string) => boolean;
  globalDefaults?: Record<string, number | undefined>;
  /** Metrics whose unset global default follows another setting. */
  globalDefaultFallbacks?: Record<string, AlertResourceGlobalDefaultFallback>;
  /** Header tooltips that replace the generic one for a column label. */
  columnTooltips?: Record<string, string>;
  setGlobalDefaults?: (
    value:
      | Record<string, number | undefined>
      | ((prev: Record<string, number | undefined>) => Record<string, number | undefined>),
  ) => void;
  setHasUnsavedChanges?: (value: boolean) => void;
  globalDisableFlag?: () => boolean;
  onToggleGlobalDisable?: () => void;
  globalDisableOfflineFlag?: () => boolean;
  hardGlobalDisableOfflineFlag?: () => boolean;
  onToggleGlobalDisableOffline?: () => void;
  metricDelaySeconds?: Record<string, number>;
  onMetricDelayChange?: (metricKey: string, value: number | null) => void;
  groupHeaderMeta?: Record<string, GroupHeaderMeta>;
  factoryDefaults?: Record<string, number | undefined>;
  onResetDefaults?: () => void;
  editingNote: () => string;
  setEditingNote: (value: string) => void;
  onBulkEdit?: (resourceIds: string[]) => void;
  onClearFilters?: () => void;
  /** When true, preserves threshold visibility while disabling all mutation controls. */
  readOnly?: boolean;
}

export type OfflineState = 'off' | 'warning' | 'critical';

export const getAlertResourceTableDesktopMinWidth = (totalColumns: number): number => {
  if (totalColumns <= 4) return 544;
  if (totalColumns <= 6) return 768;
  if (totalColumns <= 8) return 880;
  // Hosts and machines: four metrics and offline alerts beside a name that
  // gives way, which fits the settings pane of a 1440px window.
  if (totalColumns <= 9) return 940;
  if (totalColumns <= 10) return 1080;
  if (totalColumns <= 14) return 1728;
  return Number.POSITIVE_INFINITY;
};

export function ResourceTable(props: ResourceTableProps) {
  const { isMobile } = useBreakpoint();
  const observedWidth = useObservedElementWidth();
  const {
    activeMetricInput,
    setActiveMetricInput,
    showDelayRow,
    setShowDelayRow,
    selectedIds,
    hasRows,
    hasCustomGlobalDefaults,
    toggleSelection,
    toggleAll,
    allSelected,
    someSelected,
    clearSelectedIds,
  } = useAlertResourceTableState({
    // Getters keep the state reactive: saved defaults arrive after mount, and
    // the Custom badge and reset control must follow them.
    get resources() {
      return props.resources;
    },
    get groupedResources() {
      return props.groupedResources;
    },
    get columns() {
      return props.columns;
    },
    get globalDefaults() {
      return props.globalDefaults;
    },
    get factoryDefaults() {
      return props.factoryDefaults;
    },
  });
  const onResetDefaults = () =>
    props.onResetDefaults ??
    (props.factoryDefaults && props.setGlobalDefaults
      ? () => {
          props.setGlobalDefaults?.((prev) =>
            resetAlertResourceGlobalDefaults(prev, props.columns, props.factoryDefaults!),
          );
          props.setHasUnsavedChanges?.(true);
        }
      : undefined);
  const canBulkEdit = () => !props.readOnly && Boolean(props.onBulkEdit);
  const totalColumnCount = createMemo(
    () =>
      props.columns.length +
      2 +
      (props.showAlertsColumn === false ? 0 : 1) +
      (props.showOfflineAlertsColumn ? 1 : 0) +
      (canBulkEdit() ? 1 : 0),
  );
  const useCardLayout = createMemo(() => {
    if (isMobile()) return true;
    const width = observedWidth.width();
    return width !== null && width < getAlertResourceTableDesktopMinWidth(totalColumnCount());
  });

  // The selection bar leaves with the selection, so hand focus back to the
  // checkbox used last. The bulk dialog then returns there when it closes.
  let lastCheckbox: HTMLInputElement | undefined;
  const leaveSelectionBar = (event: MouseEvent & { currentTarget: HTMLElement }) => {
    const table = event.currentTarget.closest('[role="region"]')?.parentElement;
    const target = lastCheckbox?.isConnected
      ? lastCheckbox
      : table?.querySelector<HTMLInputElement>('input[type="checkbox"]');
    target?.focus({ preventScroll: true });
  };

  return (
    <div
      ref={observedWidth.setElement}
      class="min-w-0"
      onFocusIn={(event) => {
        const target = event.target;
        if (target instanceof HTMLInputElement && target.type === 'checkbox') lastCheckbox = target;
      }}
    >
      <Show
        when={!useCardLayout()}
        fallback={
          <AlertResourceTableMobile
            table={props}
            hasRows={hasRows}
            hasCustomGlobalDefaults={hasCustomGlobalDefaults}
            onResetDefaults={onResetDefaults}
            activeMetricInput={activeMetricInput}
            setActiveMetricInput={setActiveMetricInput}
            showDelayRow={showDelayRow}
            setShowDelayRow={setShowDelayRow}
            selectedIds={selectedIds}
            toggleSelection={toggleSelection}
            toggleAll={toggleAll}
            allSelected={allSelected}
            someSelected={someSelected}
          />
        }
      >
        <AlertResourceTableDesktop
          table={props}
          hasRows={hasRows}
          hasCustomGlobalDefaults={hasCustomGlobalDefaults}
          onResetDefaults={onResetDefaults}
          isActiveLayout={() => !useCardLayout()}
          activeMetricInput={activeMetricInput}
          setActiveMetricInput={setActiveMetricInput}
          showDelayRow={showDelayRow}
          setShowDelayRow={setShowDelayRow}
          selectedIds={selectedIds}
          toggleSelection={toggleSelection}
          toggleAll={toggleAll}
          allSelected={allSelected}
          someSelected={someSelected}
        />
      </Show>

      <Show when={selectedIds().size > 0 && canBulkEdit()}>
        <div
          role="region"
          aria-label="Bulk edit selection"
          class="fixed bottom-24 sm:bottom-20 left-1/2 -translate-x-1/2 max-w-[calc(100vw-1.5rem)] bg-surface border border-border shadow-2xl rounded-full px-4 sm:px-5 py-2 sm:py-3 flex items-center gap-3 sm:gap-6 z-100 animate-in slide-in-from-bottom-5"
        >
          <span aria-live="polite" class="whitespace-nowrap text-sm font-medium text-base-content">
            {selectedIds().size} <span class="text-muted">selected</span>
          </span>
          <div class="flex items-center gap-2 shrink-0">
            <button
              type="button"
              class="inline-flex min-h-11 items-center justify-center whitespace-nowrap bg-blue-600 hover:bg-blue-500 text-white rounded-full px-4 sm:min-h-0 sm:px-5 py-1.5 text-sm font-medium transition-colors shadow-xs focus-visible:ring-2 focus-visible:ring-blue-500 focus:outline-hidden"
              onClick={(event) => {
                if (props.onBulkEdit) {
                  leaveSelectionBar(event);
                  props.onBulkEdit(Array.from(selectedIds()));
                  clearSelectedIds();
                }
              }}
            >
              {getAlertBulkEditOpenLabel()}
            </button>
            <ActionIconButton
              class="min-h-11 min-w-11 rounded-full focus-visible:ring-offset-0 sm:min-h-0 sm:min-w-0"
              onClick={(event) => {
                leaveSelectionBar(event);
                clearSelectedIds();
              }}
              label={ALERT_BULK_EDIT_CLEAR_LABEL}
              size="sm"
              tone="neutral"
            >
              <X class="w-4 h-4" aria-hidden="true" />
            </ActionIconButton>
          </div>
        </div>
      </Show>
    </div>
  );
}
