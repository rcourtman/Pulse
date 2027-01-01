import { Show, For, createSignal, createEffect, createUniqueId } from 'solid-js';
import { Dialog } from '../shared/Dialog';
import { StatusBadge } from '../shared/StatusBadge';
import { ThresholdSlider } from '../Workloads/ThresholdSlider';
import {
  ALERT_RESOURCE_TABLE_METRIC_OFF_TOGGLE_PROPS,
  getAlertResourceTableMetricPlaceholder,
} from '@/utils/alertResourceTablePresentation';
import {
  ALERT_RESOURCE_METRIC_OFF_VALUE,
  ALERT_RESOURCE_TABLE_SLIDER_METRICS,
  formatAlertResourceColumnLabel,
  getAlertResourceEnabledDefault,
  getAlertResourceMetricBounds,
  getAlertResourceMetricStep,
  isAlertResourceMetricOff,
  normalizeAlertResourceMetricKey,
} from './alertResourceTableModel';
import { formatMetricValue } from '@/features/alerts/thresholds/helpers';
import {
  ALERT_BULK_EDIT_CANCEL_LABEL,
  ALERT_BULK_EDIT_CLEAR_LABEL,
  ALERT_BULK_EDIT_DIALOG_TITLE,
  ALERT_BULK_EDIT_UNCHANGED_LABEL,
  getAlertBulkEditApplyLabel,
  getAlertBulkEditDescription,
  getAlertBulkEditRangeError,
  getAlertBulkEditStagedSummary,
} from '@/utils/alertBulkEditPresentation';

interface BulkEditDialogProps {
  isOpen: boolean;
  onClose: () => void;
  onSave: (thresholds: Record<string, number | undefined>) => void;
  selectedIds: string[];
  columns: string[];
}

export function BulkEditDialog(props: BulkEditDialogProps) {
  const [thresholds, setThresholds] = createSignal<Record<string, number | undefined>>({});
  const [draftInputs, setDraftInputs] = createSignal<Record<string, string | undefined>>({});
  const [invalidMetrics, setInvalidMetrics] = createSignal<Record<string, string | undefined>>({});
  const dialogId = createUniqueId();
  const titleId = `bulk-edit-dialog-${dialogId}-title`;

  createEffect(() => {
    if (props.isOpen) {
      setThresholds({});
      setDraftInputs({});
      setInvalidMetrics({});
    }
  });

  const stagedChangeCount = () =>
    Object.values(thresholds()).filter((value) => value !== undefined).length;
  const invalidCount = () =>
    Object.values(invalidMetrics()).filter((message) => Boolean(message)).length;

  const handleSave = () => {
    if (stagedChangeCount() === 0 || invalidCount() > 0) return;
    props.onSave(thresholds());
  };

  const clearMetricDraftState = (metric: string) => {
    setDraftInputs((prev) => ({ ...prev, [metric]: undefined }));
    setInvalidMetrics((prev) => ({ ...prev, [metric]: undefined }));
  };

  return (
    <Dialog
      isOpen={props.isOpen}
      onClose={props.onClose}
      ariaLabelledBy={titleId}
      panelClass="max-w-lg rounded-xl p-5 sm:p-6 shadow-2xl"
    >
      <h2 id={titleId} class="text-xl font-semibold text-base-content mb-2">
        {ALERT_BULK_EDIT_DIALOG_TITLE}
      </h2>
      <p class="text-sm text-muted mb-6">{getAlertBulkEditDescription(props.selectedIds.length)}</p>

      <div class="space-y-6 overflow-y-auto px-1 flex-1 min-h-0">
        <For each={props.columns}>
          {(column) => {
            const metric = normalizeAlertResourceMetricKey(column);
            if (metric === 'backup' || metric === 'snapshot') return null;
            const bounds = getAlertResourceMetricBounds(metric);
            const step = getAlertResourceMetricStep(metric);
            const defaultSliderValue = Math.max(
              bounds.min,
              Math.min(bounds.max, getAlertResourceEnabledDefault(metric)),
            );
            const val = () => thresholds()[metric];
            const isOff = () => isAlertResourceMetricOff(val());
            const invalidMessage = () => invalidMetrics()[metric];
            const columnLabel = () => formatAlertResourceColumnLabel(column);
            const errorId = `bulk-edit-dialog-${dialogId}-${metric}-error`;

            return (
              <div class="space-y-2 pb-4 border-b border-border-subtle last:border-0">
                <div class="flex items-center justify-between mb-2">
                  <span class="text-sm font-medium text-base-content">{columnLabel()}</span>
                  <div class="flex items-center gap-2">
                    <span class="text-xs text-muted font-mono">
                      {isOff()
                        ? getAlertResourceTableMetricPlaceholder(true)
                        : val() !== undefined
                          ? formatMetricValue(metric, val())
                          : ALERT_BULK_EDIT_UNCHANGED_LABEL}
                    </span>
                    <StatusBadge
                      isEnabled={!isOff()}
                      onToggle={() => {
                        clearMetricDraftState(metric);
                        setThresholds((prev) => ({
                          ...prev,
                          // Re-enabling has to stage a real threshold: an
                          // undefined entry reads as "unchanged" on save, so
                          // the selected resources would stay disabled.
                          [metric]: isOff()
                            ? getAlertResourceEnabledDefault(metric)
                            : ALERT_RESOURCE_METRIC_OFF_VALUE,
                        }));
                      }}
                      {...ALERT_RESOURCE_TABLE_METRIC_OFF_TOGGLE_PROPS}
                      ariaLabel={`${columnLabel()} alerts`}
                    />
                  </div>
                </div>
                <div class="flex items-center justify-between gap-4">
                  <div class="flex-1">
                    {ALERT_RESOURCE_TABLE_SLIDER_METRICS.has(metric) ? (
                      <div class={`py-1.5 px-1 ${val() === undefined ? 'opacity-65' : ''}`}>
                        <ThresholdSlider
                          ariaLabel={`${columnLabel()} threshold`}
                          type={
                            metric === 'diskTemperature'
                              ? 'temperature'
                              : (metric as 'cpu' | 'gpu' | 'memory' | 'disk' | 'temperature')
                          }
                          min={bounds.min}
                          max={bounds.max}
                          value={val() !== undefined && !isOff() ? val()! : defaultSliderValue}
                          disabled={isOff()}
                          onChange={(v) => {
                            if (v < bounds.min || v > bounds.max) return;
                            clearMetricDraftState(metric);
                            setThresholds((prev) => ({ ...prev, [metric]: v }));
                          }}
                        />
                      </div>
                    ) : (
                      <input
                        type="number"
                        aria-label={`${columnLabel()} threshold`}
                        aria-invalid={invalidMessage() ? 'true' : undefined}
                        aria-describedby={invalidMessage() ? errorId : undefined}
                        class={`w-full h-9 rounded-md border bg-surface px-3 py-1 text-sm shadow-xs transition-colors focus:outline-hidden focus:ring-2 ${
                          invalidMessage()
                            ? 'border-red-500 focus:border-red-500 focus:ring-red-500/40 dark:border-red-400'
                            : 'border-border focus:border-sky-500 focus:ring-sky-500/40'
                        }`}
                        min={bounds.min}
                        max={bounds.max}
                        step={step}
                        value={draftInputs()[metric] ?? (isOff() ? '' : (val() ?? ''))}
                        placeholder={
                          isOff()
                            ? getAlertResourceTableMetricPlaceholder(true)
                            : ALERT_BULK_EDIT_UNCHANGED_LABEL
                        }
                        onInput={(e) => {
                          const raw = e.currentTarget.value;
                          if (raw.trim() === '') {
                            clearMetricDraftState(metric);
                            setThresholds((prev) => ({ ...prev, [metric]: undefined }));
                            return;
                          }
                          const v = Number(raw);
                          if (!Number.isFinite(v) || v < bounds.min || v > bounds.max) {
                            setDraftInputs((prev) => ({ ...prev, [metric]: raw }));
                            setInvalidMetrics((prev) => ({
                              ...prev,
                              [metric]: getAlertBulkEditRangeError(bounds.min, bounds.max),
                            }));
                            setThresholds((prev) => ({ ...prev, [metric]: undefined }));
                            return;
                          }
                          clearMetricDraftState(metric);
                          setThresholds((prev) => ({
                            ...prev,
                            [metric]: v,
                          }));
                        }}
                      />
                    )}
                  </div>
                  <div class="w-12 text-right">
                    <Show when={val() !== undefined || Boolean(invalidMessage())}>
                      <button
                        type="button"
                        aria-label={`Clear ${columnLabel()} change`}
                        class="min-h-11 rounded-sm px-1.5 text-xs text-muted hover:text-red-600 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 transition-colors sm:min-h-0 dark:hover:text-red-400"
                        onClick={() => {
                          clearMetricDraftState(metric);
                          setThresholds((prev) => ({ ...prev, [metric]: undefined }));
                        }}
                      >
                        {ALERT_BULK_EDIT_CLEAR_LABEL}
                      </button>
                    </Show>
                  </div>
                </div>
                <Show when={invalidMessage()}>
                  {(message) => (
                    <p id={errorId} role="alert" class="text-xs text-red-700 dark:text-red-300">
                      {message()}
                    </p>
                  )}
                </Show>
              </div>
            );
          }}
        </For>
      </div>

      <div class="mt-4 flex flex-col gap-3 pt-4 border-t border-border shrink-0 sm:flex-row sm:items-center sm:justify-between">
        <span role="status" class="text-xs text-muted">
          {getAlertBulkEditStagedSummary(stagedChangeCount(), invalidCount())}
        </span>
        <div class="flex flex-wrap items-center justify-end gap-3">
          <button
            type="button"
            class="min-h-11 px-5 py-2 text-sm font-medium text-base-content bg-surface border border-border hover:bg-surface-hover rounded-md focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-2 transition-colors shadow-xs sm:min-h-0 dark:focus-visible:ring-offset-surface"
            onClick={props.onClose}
          >
            {ALERT_BULK_EDIT_CANCEL_LABEL}
          </button>
          <button
            type="button"
            disabled={stagedChangeCount() === 0 || invalidCount() > 0}
            class="min-h-11 px-5 py-2 text-sm font-medium text-white bg-sky-600 hover:bg-sky-500 rounded-md focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-2 shadow-xs transition-colors disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-0 dark:focus-visible:ring-offset-surface"
            onClick={handleSave}
          >
            {getAlertBulkEditApplyLabel(props.selectedIds.length)}
          </button>
        </div>
      </div>
    </Dialog>
  );
}
