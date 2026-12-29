import { For, Show, createEffect, createMemo, mergeProps } from 'solid-js';
import Check from 'lucide-solid/icons/check';
import ChevronDown from 'lucide-solid/icons/chevron-down';
import Pencil from 'lucide-solid/icons/pencil';
import RotateCcw from 'lucide-solid/icons/rotate-ccw';
import Timer from 'lucide-solid/icons/timer';
import Trash2 from 'lucide-solid/icons/trash-2';
import X from 'lucide-solid/icons/x';

import { ActionIconButton, Button } from '@/components/shared/Button';
import { Card } from '@/components/shared/Card';
import { FormTextarea } from '@/components/shared/FormTextarea';
import { HelpIcon } from '@/components/shared/HelpIcon';
import { TogglePrimitive } from '@/components/shared/Toggle';
import { StatusBadge } from '@/components/shared/StatusBadge';
import { AlertResourceMetricEditor } from './AlertResourceMetricEditor';
import { AlertResourceGroupHeader } from './AlertResourceGroupHeader';
import { PlatformWindowedList } from '@/features/platformPage/PlatformWindowedList';
import {
  ALERT_RESOURCE_TABLE_ALERT_DELAY_LABEL,
  ALERT_RESOURCE_TABLE_CUSTOM_BADGE_LABEL,
  ALERT_RESOURCE_TABLE_EDIT_NOTE_PLACEHOLDER,
  ALERT_RESOURCE_TABLE_OFFLINE_STATE_ORDER,
  ALERT_RESOURCE_TABLE_RESET_FACTORY_DEFAULTS_LABEL,
  ALERT_RESOURCE_TABLE_REVERT_TO_DEFAULTS_LABEL,
  getAlertResourceTableEmptyState,
  getAlertResourceTableOfflineStatePresentation,
} from '@/utils/alertResourceTablePresentation';
import {
  alertResourceSupportsMetric,
  buildAlertResourceEditPayload,
  getAlertResourceLabel,
  getAlertResourceMetricDefaultDelay,
  getAlertResourceMetricDelayOverride,
  getAlertResourceName,
  getAlertResourceInitialEditMetric,
  focusAlertResourceEditButton,
  getAlertResourceMetricDisplayValue,
  getAlertResourceRelaxedTriggerSummary,
  isAlertResourceMetricOverridden,
  getAlertResourceIntentTargetLabel,
  getAlertResourcePreferredIntentSignal,
  normalizeAlertResourceMetricKey,
} from './alertResourceTableModel';
import type { Resource } from '@/features/alerts/thresholds/tableTypes';
import { AlertResourceRelaxedTriggers } from './AlertResourceRelaxedTriggers';
import type { OfflineState, ResourceTableProps } from './ResourceTable';

interface AlertResourceTableMobileProps {
  table: ResourceTableProps;
  hasRows: () => boolean;
  hasCustomGlobalDefaults: () => boolean;
  activeMetricInput: () => { resourceId: string; metric: string } | null;
  setActiveMetricInput: (value: { resourceId: string; metric: string } | null) => void;
  showDelayRow?: () => boolean;
  setShowDelayRow?: (value: boolean) => void;
  selectedIds?: () => Set<string>;
  toggleSelection?: (id: string, checked: boolean) => void;
  toggleAll?: (checked: boolean) => void;
  allSelected?: () => boolean;
  someSelected?: () => boolean;
}

export function AlertResourceTableMobile(props: AlertResourceTableMobileProps) {
  const isReadOnly = () => Boolean(props.table.readOnly);
  // The windowed list matches items by identity. Keep the card mounted when
  // a draft edit replaces the resource object, without reusing it for a peer.
  const mobileItems = createMemo(() => {
    const keys: (string | symbol | { groupName: string })[] = [];
    const resources = new Map<string | symbol, Resource>();
    const add = (rows: Resource[], groupName?: string) => {
      const ids = rows.map((row) => JSON.stringify([groupName, row.type, row.id]));
      // Ambiguous identities must remount rather than pass focus to another row.
      const unique = new Set(ids).size === rows.length;
      rows.forEach((row, index) => {
        const key = unique ? ids[index] : Symbol();
        keys.push(key);
        resources.set(key, row);
      });
    };
    const groups = props.table.groupedResources;
    if (groups) {
      for (const groupName of Object.keys(groups).sort((a, b) => a.localeCompare(b))) {
        keys.push({ groupName });
        add(groups[groupName], groupName);
      }
    } else {
      add(props.table.resources ?? []);
    }
    return { keys, resources };
  });

  const getThresholds = (resource: Resource, isEditing: boolean) =>
    isEditing ? props.table.editingThresholds() : (resource.thresholds ?? {});

  const getDisplayValue = (resource: Resource, metric: string, isEditing: boolean) =>
    getAlertResourceMetricDisplayValue(
      resource,
      metric,
      props.table.editingThresholds(),
      isEditing,
    );

  const startEditing = (resource: Resource, metric?: string, event?: MouseEvent) => {
    event?.stopPropagation();
    if (isReadOnly() || resource.editable === false) {
      return;
    }
    const initialMetric =
      metric ?? getAlertResourceInitialEditMetric(props.table.columns, resource.type);
    if (initialMetric) {
      props.setActiveMetricInput({ resourceId: resource.id, metric: initialMetric });
    }
    const payload = buildAlertResourceEditPayload(resource);
    props.table.onEdit(resource.id, payload.thresholds, payload.defaults, payload.note);
  };

  const cancelEditing = () => {
    props.table.onCancelEdit();
    props.setActiveMetricInput(null);
  };

  const saveEditing = (resourceId: string) => {
    props.table.onSaveEdit(resourceId);
    props.setActiveMetricInput(null);
  };

  const confirmEditing = (resource: Resource) => {
    saveEditing(resource.id);
    focusAlertResourceEditButton(resource.id);
  };

  const nextOfflineState = (state: OfflineState): OfflineState => {
    const idx = ALERT_RESOURCE_TABLE_OFFLINE_STATE_ORDER.indexOf(state);
    return ALERT_RESOURCE_TABLE_OFFLINE_STATE_ORDER[
      (idx + 1) % ALERT_RESOURCE_TABLE_OFFLINE_STATE_ORDER.length
    ];
  };

  const renderOfflineStateButton = (
    state: OfflineState,
    disabled: boolean,
    onToggle: () => void,
    // What the button sets; its visible state word ends the accessible name.
    name: string,
  ) => {
    const config = getAlertResourceTableOfflineStatePresentation(state);

    return (
      <button
        type="button"
        class={`inline-flex min-h-11 items-center justify-center px-2 py-0.5 text-xs font-medium rounded-sm transition-colors duration-150 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-400 focus-visible:ring-offset-1 sm:min-h-0 ${config.className} ${disabled ? 'opacity-60 cursor-not-allowed pointer-events-none' : ''}`.trim()}
        disabled={disabled}
        onClick={() => {
          if (disabled) return;
          onToggle();
        }}
        title={config.title}
        aria-label={`${name}: ${config.label}`}
      >
        {config.label}
      </button>
    );
  };

  // The value a metric cell shows, which its accessible name repeats so a
  // screen reader hears the current threshold and voice control can say it.
  const metricValueText = (metric: string, value: number) =>
    value <= 0 ? 'Off' : props.table.formatMetricValue(metric, value);

  const MetricValueWithHeat = (metricProps: {
    resource: Resource;
    metric: string;
    value: number;
    isOverridden: boolean;
  }) => {
    const isDisabledMetric = () => metricProps.value <= 0;

    return (
      <div
        class={`flex items-center justify-center gap-1 ${isDisabledMetric() ? 'opacity-60' : ''}`.trim()}
        title={isDisabledMetric() ? 'Disabled (no alerts for this metric)' : ''}
      >
        <span
          class={`text-sm ${
            isDisabledMetric()
              ? 'text-muted italic'
              : metricProps.isOverridden
                ? 'text-base-content font-bold'
                : 'text-base-content'
          }`}
        >
          {metricValueText(metricProps.metric, metricProps.value)}
        </span>
        <Show when={props.table.hasActiveAlert(metricProps.resource, metricProps.metric)}>
          <div class="w-1.5 h-1.5 rounded-full bg-red-500 animate-pulse" title="Active alert" />
        </Show>
      </div>
    );
  };

  const resourceCount = () => mobileItems().resources.size;
  const numericDefaultColumns = createMemo(() =>
    props.table.columns.filter((column) => {
      const metric = normalizeAlertResourceMetricKey(column);
      return metric !== 'backup' && metric !== 'snapshot';
    }),
  );
  const showBulkSelection = () =>
    !isReadOnly() && Boolean(props.table.onBulkEdit && props.selectedIds && props.toggleSelection);
  // Five values share one row on wide cards instead of leaving one alone below.
  const metricTileCount = () =>
    props.table.columns.length + (props.table.showOfflineAlertsColumn ? 1 : 0);
  const showDelayToggle = () =>
    Boolean(
      props.table.showDelayColumn &&
      typeof props.table.onMetricDelayChange === 'function' &&
      props.showDelayRow &&
      props.setShowDelayRow &&
      numericDefaultColumns().length > 0,
    );
  const showEmptyState = createMemo(
    () =>
      props.hasRows() === false ||
      ((props.table.resources !== undefined || props.table.groupedResources !== undefined) &&
        resourceCount() === 0),
  );

  const handleDelayInput = (metric: string, raw: string) => {
    if (isReadOnly()) return;
    const defaultDelay = getAlertResourceMetricDefaultDelay(props.table.globalDelaySeconds, metric);
    if (raw === '') {
      props.table.onMetricDelayChange?.(metric, null);
      props.table.setHasUnsavedChanges?.(true);
      return;
    }
    const parsed = parseInt(raw, 10);
    if (Number.isNaN(parsed)) {
      return;
    }
    const sanitized = Math.max(0, parsed);
    props.table.onMetricDelayChange?.(metric, sanitized === defaultDelay ? null : sanitized);
    props.table.setHasUnsavedChanges?.(true);
  };

  return (
    <div class="space-y-4">
      <Show
        when={
          props.table.globalDefaults &&
          props.table.setGlobalDefaults &&
          props.table.setHasUnsavedChanges
        }
      >
        <Card
          padding="sm"
          class="border border-blue-200 dark:border-blue-800 bg-blue-50 dark:bg-blue-900/25"
        >
          <div class="flex justify-between items-center gap-2 mb-3">
            <div class="flex items-center gap-2 min-w-0">
              <span class="font-semibold text-sm">Global Defaults</span>
              <Show when={props.hasCustomGlobalDefaults()}>
                <span class="text-[10px] px-1.5 py-0.5 bg-blue-100 dark:bg-blue-900/25 text-blue-700 dark:text-blue-300 rounded-sm">
                  {ALERT_RESOURCE_TABLE_CUSTOM_BADGE_LABEL}
                </span>
              </Show>
            </div>
            <div class="flex items-center gap-1.5 shrink-0">
              <Show when={showDelayToggle()}>
                <ActionIconButton
                  onClick={() => props.setShowDelayRow?.(!props.showDelayRow?.())}
                  label={
                    props.showDelayRow?.()
                      ? 'Hide alert delay settings'
                      : 'Show alert delay settings'
                  }
                  title={
                    props.showDelayRow?.()
                      ? 'Hide alert delay settings'
                      : 'Show alert delay settings'
                  }
                  tone="muted"
                  size="sm"
                  class="min-h-11 min-w-11 sm:min-h-0 sm:min-w-0"
                >
                  <ChevronDown
                    class={`w-4 h-4 transition-transform ${props.showDelayRow?.() ? 'rotate-180' : ''}`}
                    aria-hidden="true"
                  />
                </ActionIconButton>
              </Show>
              <Show
                when={
                  !isReadOnly() && props.hasCustomGlobalDefaults() && props.table.onResetDefaults
                }
              >
                <ActionIconButton
                  onClick={() => props.table.onResetDefaults?.()}
                  label={ALERT_RESOURCE_TABLE_RESET_FACTORY_DEFAULTS_LABEL}
                  title={ALERT_RESOURCE_TABLE_RESET_FACTORY_DEFAULTS_LABEL}
                  tone="danger"
                  size="sm"
                  class="min-h-11 min-w-11 sm:min-h-0 sm:min-w-0"
                >
                  <Trash2 class="w-4 h-4" aria-hidden="true" />
                </ActionIconButton>
              </Show>
              <Show
                when={props.table.showAlertsColumn !== false && props.table.onToggleGlobalDisable}
              >
                <TogglePrimitive
                  size="sm"
                  checked={!props.table.globalDisableFlag?.()}
                  disabled={isReadOnly()}
                  onToggle={() => {
                    if (isReadOnly()) return;
                    props.table.onToggleGlobalDisable?.();
                    props.table.setHasUnsavedChanges?.(true);
                  }}
                  ariaLabel="Global alerts toggle"
                />
              </Show>
            </div>
          </div>

          <div
            class={`grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 gap-2 transition-opacity ${props.table.globalDisableFlag?.() ? 'opacity-60' : ''}`.trim()}
          >
            <For each={numericDefaultColumns()}>
              {(column) => {
                const metric = normalizeAlertResourceMetricKey(column);
                return (
                  <div class="p-2 bg-surface rounded-sm border border-border-subtle flex flex-col gap-1">
                    <span class="text-[10px] uppercase text-muted font-medium">{column}</span>
                    <AlertResourceMetricEditor
                      metric={metric}
                      column={column}
                      scope="default"
                      layout="card"
                      value={props.table.globalDefaults?.[metric]}
                      fallback={props.table.globalDefaultFallbacks?.[metric]}
                      readOnly={isReadOnly()}
                      onChange={(value) => {
                        if (isReadOnly()) return;
                        props.table.setGlobalDefaults?.((prev) => ({ ...prev, [metric]: value }));
                        props.table.setHasUnsavedChanges?.(true);
                      }}
                    />
                  </div>
                );
              }}
            </For>
            <Show when={props.table.showOfflineAlertsColumn}>
              <div class="p-2 bg-surface rounded-sm border border-border-subtle flex flex-col gap-1">
                <span class="text-[10px] uppercase text-muted font-medium">Offline alerts</span>
                <div class="flex items-center min-h-11 sm:min-h-0">
                  <Show
                    when={props.table.onSetGlobalOfflineState}
                    fallback={
                      <Show
                        when={props.table.onToggleGlobalDisableOffline}
                        fallback={
                          <span class="text-sm text-muted" aria-hidden="true">
                            -
                          </span>
                        }
                      >
                        <StatusBadge
                          isEnabled={!(props.table.globalDisableOfflineFlag?.() ?? false)}
                          disabled={isReadOnly()}
                          onToggle={() => {
                            if (isReadOnly()) return;
                            props.table.onToggleGlobalDisableOffline?.();
                            props.table.setHasUnsavedChanges?.(true);
                          }}
                          labelEnabled="On"
                          labelDisabled="Off"
                          titleEnabled="Offline alerts currently enabled by default. Click to disable."
                          titleDisabled="Offline alerts currently disabled by default. Click to enable."
                          ariaLabel="Offline alerts default"
                        />
                      </Show>
                    }
                  >
                    {(() => {
                      const disabledGlobally = props.table.globalDisableFlag?.() ?? false;
                      const defaultDisabled = props.table.globalDisableOfflineFlag?.() ?? false;
                      const defaultSeverity = props.table.globalOfflineSeverity ?? 'warning';
                      const state: OfflineState = defaultDisabled
                        ? 'off'
                        : defaultSeverity === 'critical'
                          ? 'critical'
                          : 'warning';

                      return renderOfflineStateButton(
                        state,
                        disabledGlobally || isReadOnly(),
                        () => {
                          if (disabledGlobally || isReadOnly()) return;
                          props.table.onSetGlobalOfflineState?.(nextOfflineState(state));
                        },
                        'Offline alerts default',
                      );
                    })()}
                  </Show>
                </div>
              </div>
            </Show>
          </div>

          <Show when={showDelayToggle() && props.showDelayRow?.()}>
            <div
              class={`mt-3 pt-3 border-t border-blue-200 dark:border-blue-800 space-y-2 transition-opacity ${props.table.globalDisableFlag?.() ? 'opacity-60' : ''}`.trim()}
            >
              <div class="flex items-center gap-1 text-xs font-semibold uppercase tracking-wide text-muted">
                <span>{ALERT_RESOURCE_TABLE_ALERT_DELAY_LABEL}</span>
                <HelpIcon contentId="alerts.thresholds.delay" size="xs" />
              </div>
              <div class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 gap-2">
                <For each={numericDefaultColumns()}>
                  {(column) => {
                    const metric = normalizeAlertResourceMetricKey(column);
                    const defaultDelay = () =>
                      getAlertResourceMetricDefaultDelay(props.table.globalDelaySeconds, metric);
                    const overrideDelay = () =>
                      getAlertResourceMetricDelayOverride(props.table.metricDelaySeconds, metric);
                    return (
                      <div class="p-2 bg-surface rounded-sm border border-border-subtle flex flex-col gap-1">
                        <span class="text-[10px] uppercase text-muted font-medium">{column}</span>
                        <input
                          type="number"
                          min="0"
                          disabled={isReadOnly()}
                          aria-label={`${column} alert delay in seconds`}
                          value={overrideDelay() !== undefined ? overrideDelay() : ''}
                          placeholder={String(defaultDelay())}
                          class={`min-h-11 w-full rounded-sm border border-border bg-surface px-2 py-1 text-center text-sm text-base-content focus:border-blue-500 focus:outline-hidden focus:ring-1 focus:ring-blue-500 sm:min-h-0 ${isReadOnly() ? 'cursor-not-allowed opacity-70' : ''}`.trim()}
                          onInput={(event) => handleDelayInput(metric, event.currentTarget.value)}
                        />
                      </div>
                    );
                  }}
                </For>
              </div>
            </div>
          </Show>
        </Card>
      </Show>

      <Show when={showBulkSelection() && resourceCount() > 0 && props.toggleAll}>
        <div class="flex items-center justify-between gap-2 rounded-md border border-border bg-surface-alt px-3 py-1.5">
          <label class="inline-flex min-h-11 sm:min-h-0 items-center gap-2 cursor-pointer text-xs font-medium text-base-content">
            <input
              type="checkbox"
              checked={props.allSelected?.() ?? false}
              ref={(el) => {
                createEffect(() => {
                  el.indeterminate = props.someSelected?.() ?? false;
                });
              }}
              onChange={(e) => props.toggleAll?.(e.currentTarget.checked)}
              class="h-4 w-4 rounded-sm border-border text-sky-600 focus:ring-sky-500 cursor-pointer"
              aria-label="Select all resources"
            />
            <span>Select all ({resourceCount()})</span>
          </label>
          <Show when={(props.selectedIds?.().size ?? 0) > 0}>
            <span class="text-xs font-medium text-muted tabular-nums">
              {props.selectedIds?.().size} selected
            </span>
          </Show>
        </div>
      </Show>

      <PlatformWindowedList
        items={() => mobileItems().keys}
        estimatedItemHeight={240}
        enableThreshold={18}
        windowSize={24}
      >
        {(item) => {
          if (typeof item === 'object') {
            return (
              <div class="px-1 pt-4 pb-1 font-medium text-xs text-muted uppercase">
                <AlertResourceGroupHeader
                  groupKey={item.groupName}
                  meta={props.table.groupHeaderMeta?.[item.groupName]}
                />
              </div>
            );
          }

          const resource = mergeProps(() => mobileItems().resources.get(item)!);
          const isEditing = () => !isReadOnly() && props.table.editingId() === resource.id;
          const thresholds = () => getThresholds(resource, isEditing());
          const displayValue = (metric: string) => getDisplayValue(resource, metric, isEditing());
          const isOverridden = (metric: string) =>
            isAlertResourceMetricOverridden(resource, metric);
          const hasCustomOverride = () =>
            Boolean(resource.hasOverride || resource.disableConnectivity);
          const canEditResource = () =>
            !isReadOnly() && resource.type !== 'dockerHost' && resource.editable !== false;
          const showRevert = () =>
            !isReadOnly() &&
            Boolean(
              resource.hasOverride ||
              ((resource.type === 'agent' || resource.type === 'dockerHost') &&
                resource.disableConnectivity),
            );
          const relaxedTriggerSummary = () =>
            props.table.globalDisableFlag?.()
              ? null
              : getAlertResourceRelaxedTriggerSummary(
                  resource,
                  props.table.editingThresholds(),
                  isEditing(),
                );

          return (
            <Card
              padding="sm"
              class={`flex flex-col gap-3 transition-opacity ${resource.disabled || props.table.globalDisableFlag?.() ? 'opacity-60' : ''} ${hasCustomOverride() ? 'bg-sky-50/50 dark:bg-sky-900/20 border-l-[3px] border-l-sky-400 dark:border-l-sky-500' : ''}`.trim()}
            >
              <div class="flex flex-wrap items-center justify-end gap-1 sm:flex-nowrap sm:justify-between sm:gap-2">
                <div class="flex min-w-0 flex-1 basis-44 items-center gap-1 sm:basis-0 sm:gap-2.5">
                  <Show when={showBulkSelection()}>
                    <label class="inline-flex min-h-11 min-w-11 -ml-2 shrink-0 cursor-pointer items-center justify-center sm:ml-0 sm:min-h-0 sm:min-w-0">
                      <input
                        type="checkbox"
                        checked={props.selectedIds?.().has(resource.id) ?? false}
                        onChange={(e) =>
                          props.toggleSelection?.(resource.id, e.currentTarget.checked)
                        }
                        class="h-4 w-4 shrink-0 rounded-sm border-border text-sky-600 focus:ring-sky-500 cursor-pointer"
                        aria-label={`Select ${getAlertResourceLabel(resource)}`}
                      />
                    </label>
                  </Show>
                  <Show
                    when={props.table.showAlertsColumn !== false && props.table.onToggleDisabled}
                  >
                    <div class="flex shrink-0 scale-90 origin-left max-sm:min-h-11 max-sm:items-center">
                      <TogglePrimitive
                        size="sm"
                        checked={
                          !(props.table.globalDisableFlag?.() ?? false) && !resource.disabled
                        }
                        disabled={(props.table.globalDisableFlag?.() ?? false) || isReadOnly()}
                        onToggle={() =>
                          !(props.table.globalDisableFlag?.() ?? false) &&
                          !isReadOnly() &&
                          props.table.onToggleDisabled?.(resource.id)
                        }
                        ariaLabel={`Alerts for ${getAlertResourceLabel(resource)}`}
                      />
                    </div>
                  </Show>

                  <div class="min-w-0 flex-1">
                    <div class="flex flex-wrap items-center gap-1.5 min-w-0">
                      <div class="font-medium text-sm break-words sm:truncate">
                        {getAlertResourceName(resource)}
                      </div>
                      <Show when={hasCustomOverride()}>
                        <span class="shrink-0 text-[10px] px-1.5 py-0.5 bg-blue-100 dark:bg-blue-900/25 text-blue-700 dark:text-blue-300 rounded-sm">
                          {ALERT_RESOURCE_TABLE_CUSTOM_BADGE_LABEL}
                        </span>
                      </Show>
                    </div>
                    <Show when={resource.qualifier}>
                      <div
                        class="text-xs text-muted truncate"
                        title={resource.qualifier}
                        data-docker-host-qualifier
                      >
                        {resource.qualifier}
                      </div>
                    </Show>
                    <Show when={resource.type === 'agent' && resource.clusterName}>
                      <span class="block text-xs text-muted whitespace-normal break-words">
                        {resource.clusterName}
                      </span>
                    </Show>
                    <Show when={resource.subtitle}>
                      <div
                        class="text-xs text-muted"
                        classList={{
                          truncate: !resource.readingMessage,
                          'whitespace-normal break-words': Boolean(resource.readingMessage),
                        }}
                      >
                        {resource.subtitle}
                      </div>
                    </Show>
                  </div>
                </div>

                <div class="flex items-center justify-end gap-1 shrink-0">
                  <Show when={!isEditing() && canEditResource()}>
                    <ActionIconButton
                      onClick={() => startEditing(resource)}
                      label={`Edit thresholds for ${getAlertResourceLabel(resource)}`}
                      data-edit-resource={resource.id}
                      tone="accent"
                      size="sm"
                      class="min-h-11 min-w-11"
                    >
                      <Pencil class="w-4 h-4" aria-hidden="true" />
                    </ActionIconButton>
                  </Show>
                  <Show
                    when={!isEditing() && !isReadOnly() && props.table.onConfigureResourceIntent}
                  >
                    <ActionIconButton
                      onClick={() =>
                        props.table.onConfigureResourceIntent?.(
                          resource.id,
                          getAlertResourcePreferredIntentSignal(props.table.columns, resource.type),
                          getAlertResourceIntentTargetLabel(resource),
                        )
                      }
                      label={`Configure alert delay for ${getAlertResourceLabel(resource)}`}
                      title="Configure individual alert delay"
                      tone="neutral"
                      size="sm"
                      class="min-h-11 min-w-11"
                    >
                      <Timer class="w-4 h-4" aria-hidden="true" />
                    </ActionIconButton>
                  </Show>
                  <Show when={isEditing()}>
                    <ActionIconButton
                      onClick={cancelEditing}
                      label="Cancel threshold edits"
                      tone="muted"
                      size="sm"
                      class="min-h-11 min-w-11"
                    >
                      <X class="w-4 h-4" aria-hidden="true" />
                    </ActionIconButton>
                    <ActionIconButton
                      onClick={() => saveEditing(resource.id)}
                      label={`Save threshold edits for ${getAlertResourceLabel(resource)}`}
                      tone="success"
                      size="sm"
                      class="min-h-11 min-w-11"
                    >
                      <Check class="w-4 h-4" aria-hidden="true" />
                    </ActionIconButton>
                  </Show>
                  <Show when={showRevert()}>
                    <ActionIconButton
                      onClick={() => props.table.onRemoveOverride(resource.id)}
                      label={`Revert to defaults for ${getAlertResourceLabel(resource)}`}
                      title={ALERT_RESOURCE_TABLE_REVERT_TO_DEFAULTS_LABEL}
                      tone="neutral"
                      size="sm"
                      class="min-h-11 min-w-11"
                    >
                      <RotateCcw class="w-4 h-4" aria-hidden="true" />
                    </ActionIconButton>
                  </Show>
                </div>
              </div>
              <Show when={resource.readingMessage}>
                <p class="text-xs text-muted whitespace-normal break-words">
                  {resource.readingMessage}
                </p>
              </Show>

              <Show when={relaxedTriggerSummary()}>
                {(summary) => (
                  <AlertResourceRelaxedTriggers summary={summary()} class="text-xs text-muted" />
                )}
              </Show>

              <Show when={!isEditing() && resource.note}>
                <p class="text-xs italic text-muted wrap-break-word">{resource.note as string}</p>
              </Show>

              <Show when={isEditing()}>
                <FormTextarea
                  label="Override note"
                  labelClass="sr-only"
                  fieldBaseClass="w-full"
                  textareaBaseClass="w-full text-xs p-2 rounded-sm border border-border bg-surface-alt"
                  rows={2}
                  placeholder={ALERT_RESOURCE_TABLE_EDIT_NOTE_PLACEHOLDER}
                  value={props.table.editingNote()}
                  onInput={(e) => props.table.setEditingNote(e.currentTarget.value)}
                />
              </Show>

              <Show when={props.table.columns.length > 0 || props.table.showOfflineAlertsColumn}>
                <div
                  class={`grid gap-2 text-sm border-t border-border pt-2 ${isEditing() ? 'grid-cols-1' : `grid-cols-2 sm:grid-cols-3 ${metricTileCount() === 5 ? 'lg:grid-cols-5' : 'lg:grid-cols-4'}`}`}
                >
                  <For each={props.table.columns}>
                    {(column) => {
                      const metric = normalizeAlertResourceMetricKey(column);
                      if (!alertResourceSupportsMetric(resource.type, metric)) return null;

                      // Backup and snapshot carry day-based configs, not
                      // trigger/clear thresholds. Routing them through the
                      // numeric editor persisted {trigger, clear} into the
                      // backup block, which the backend reads as an all-zero
                      // disabled config (#1126). Render the same on/off
                      // toggle the desktop rows use instead.
                      if (metric === 'backup' || metric === 'snapshot') {
                        const onToggle =
                          metric === 'backup'
                            ? props.table.onToggleBackup
                            : props.table.onToggleSnapshot;
                        if (!onToggle) return null;
                        const titlePrefix = metric === 'backup' ? 'Backup' : 'Snapshot';

                        return (
                          <div class="flex justify-between items-center p-1.5 bg-surface-alt rounded-sm">
                            <span class="text-[10px] uppercase font-bold tracking-wider">
                              {column}
                            </span>
                            <StatusBadge
                              isEnabled={resource[metric]?.enabled ?? true}
                              disabled={isReadOnly()}
                              onToggle={() => {
                                if (isReadOnly()) return;
                                onToggle(resource.id);
                              }}
                              titleEnabled={`${titlePrefix} alerts enabled. Click to disable for this resource.`}
                              titleDisabled={`${titlePrefix} alerts disabled. Click to enable for this resource.`}
                              ariaLabel={`${titlePrefix} alerts for ${getAlertResourceLabel(resource)}`}
                            />
                          </div>
                        );
                      }

                      return (
                        <div class="flex justify-between items-center p-1.5 bg-surface-alt rounded-sm">
                          <span class="text-[10px] uppercase font-bold tracking-wider">
                            {column.replace(/mb\/s|%|°c/gi, '').trim()}
                          </span>

                          <Show
                            when={isEditing()}
                            fallback={
                              <Show
                                when={canEditResource()}
                                fallback={
                                  <div class="font-mono text-xs font-medium px-1 -mx-1">
                                    <MetricValueWithHeat
                                      resource={resource}
                                      metric={metric}
                                      value={displayValue(metric)}
                                      isOverridden={isOverridden(metric)}
                                    />
                                  </div>
                                }
                              >
                                <button
                                  type="button"
                                  onClick={(e) => startEditing(resource, metric, e)}
                                  class="min-h-11 min-w-11 font-mono text-xs font-medium cursor-pointer rounded-sm px-1 -mx-1 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-400"
                                  aria-label={`Edit ${column} threshold for ${getAlertResourceLabel(resource)}: ${metricValueText(metric, displayValue(metric))}`}
                                >
                                  <MetricValueWithHeat
                                    resource={resource}
                                    metric={metric}
                                    value={displayValue(metric)}
                                    isOverridden={isOverridden(metric)}
                                  />
                                </button>
                              </Show>
                            }
                          >
                            <AlertResourceMetricEditor
                              metric={metric}
                              column={column}
                              scope="override"
                              layout="card"
                              value={thresholds()?.[metric]}
                              inheritedDefault={resource.defaults?.[metric]}
                              resourceName={getAlertResourceLabel(resource)}
                              onFocus={() =>
                                props.setActiveMetricInput({ resourceId: resource.id, metric })
                              }
                              autoFocus={
                                isEditing() &&
                                props.activeMetricInput()?.resourceId === resource.id &&
                                props.activeMetricInput()?.metric === metric
                              }
                              onChange={(value) =>
                                props.table.setEditingThresholds({
                                  ...props.table.editingThresholds(),
                                  [metric]: value,
                                })
                              }
                              onConfirm={() => confirmEditing(resource)}
                            />
                          </Show>
                        </div>
                      );
                    }}
                  </For>
                  <Show when={props.table.showOfflineAlertsColumn}>
                    {(() => {
                      const supportsTriState =
                        typeof props.table.onSetOfflineState === 'function' &&
                        (resource.type === 'guest' || resource.type === 'dockerContainer');
                      if (!supportsTriState && !props.table.onToggleNodeConnectivity) {
                        return null;
                      }
                      const disabledGlobally = () => props.table.globalDisableFlag?.() ?? false;

                      return (
                        <div class="flex justify-between items-center p-1.5 bg-surface-alt rounded-sm">
                          <span class="text-[10px] uppercase font-bold tracking-wider">
                            Offline
                          </span>
                          <Show
                            when={supportsTriState}
                            fallback={
                              <StatusBadge
                                isEnabled={
                                  !(props.table.globalDisableOfflineFlag?.() ?? false) &&
                                  !resource.disableConnectivity
                                }
                                disabled={disabledGlobally() || isReadOnly()}
                                onToggle={() => {
                                  if (disabledGlobally() || isReadOnly()) return;
                                  props.table.onToggleNodeConnectivity?.(resource.id);
                                }}
                                titleEnabled="Offline alerts enabled. Click to disable for this resource."
                                titleDisabled="Offline alerts disabled. Click to enable for this resource."
                                titleWhenDisabled="Offline alerts controlled globally"
                                ariaLabel={`Offline alerts for ${getAlertResourceLabel(resource)}`}
                              />
                            }
                          >
                            {(() => {
                              const defaultDisabled =
                                props.table.globalDisableOfflineFlag?.() ?? false;
                              const defaultSeverity =
                                props.table.globalOfflineSeverity ?? 'warning';

                              let state: OfflineState;
                              if (resource.disableConnectivity) {
                                state = 'off';
                              } else if (resource.poweredOffSeverity) {
                                state = resource.poweredOffSeverity;
                              } else if (defaultDisabled) {
                                state = 'off';
                              } else {
                                state = defaultSeverity === 'critical' ? 'critical' : 'warning';
                              }

                              return renderOfflineStateButton(
                                state,
                                disabledGlobally() || isReadOnly(),
                                () => {
                                  if (disabledGlobally() || isReadOnly()) return;
                                  props.table.onSetOfflineState?.(
                                    resource.id,
                                    nextOfflineState(state),
                                  );
                                },
                                `Offline alerts for ${getAlertResourceLabel(resource)}`,
                              );
                            })()}
                          </Show>
                        </div>
                      );
                    })()}
                  </Show>
                </div>
              </Show>
            </Card>
          );
        }}
      </PlatformWindowedList>
      <Show when={showEmptyState()}>
        <div class="flex flex-col items-center justify-center gap-3 rounded-md bg-surface-alt p-8 text-center text-sm text-muted">
          <p>{getAlertResourceTableEmptyState(props.table.emptyMessage)}</p>
          <Show when={props.table.onClearFilters}>
            {(onClearFilters) => (
              <Button
                type="button"
                variant="secondary"
                size="sm"
                class="min-h-11 sm:min-h-0"
                onClick={onClearFilters()}
              >
                Reset filters
              </Button>
            )}
          </Show>
        </div>
      </Show>
    </div>
  );
}
