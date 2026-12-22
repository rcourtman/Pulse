import { Component, For, Show, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import {
  GUEST_IGNORED_METRICS,
  GuestMetadataAPI,
  normalizeGuestIgnoredMetrics,
  type GuestIgnoredMetric,
} from '@/api/guestMetadata';
import { getInfoCardFrameClass } from '@/components/shared/InfoCardFrame';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { dispatchResourceMetadataChanged } from '@/utils/resourceMetadataEvents';

export interface GuestIgnoredMetricsFieldProps {
  metadataId?: string;
  targetLabel?: string;
  ignoredMetrics?: readonly GuestIgnoredMetric[];
  onIgnoredMetricsChange?: (guestId: string, ignoredMetrics: GuestIgnoredMetric[]) => void;
}

const METRIC_LABELS: Record<GuestIgnoredMetric, string> = {
  cpu: 'CPU',
  memory: 'Memory',
  disk: 'Disk',
};

export const GuestIgnoredMetricsField: Component<GuestIgnoredMetricsFieldProps> = (props) => {
  const canEdit = () => !presentationPolicyIsReadOnly() && sessionCanWriteMonitoringMetadata();
  const metadataId = createMemo(() => props.metadataId?.trim() ?? '');
  const [selectedMetrics, setSelectedMetrics] = createSignal<GuestIgnoredMetric[]>(
    normalizeGuestIgnoredMetrics(props.ignoredMetrics),
  );
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);
  const [statusMessage, setStatusMessage] = createSignal<string | null>(null);
  let statusTimer: ReturnType<typeof setTimeout> | undefined;

  const clearStatusTimer = () => {
    if (!statusTimer) return;
    clearTimeout(statusTimer);
    statusTimer = undefined;
  };

  onCleanup(() => {
    clearStatusTimer();
  });

  createEffect(() => {
    if (props.ignoredMetrics !== undefined) {
      setSelectedMetrics(normalizeGuestIgnoredMetrics(props.ignoredMetrics));
    }
  });

  createEffect(() => {
    const id = metadataId();
    if (!id || props.ignoredMetrics !== undefined) return;
    let cancelled = false;
    void GuestMetadataAPI.getMetadata(id)
      .then((record) => {
        if (!cancelled) {
          setSelectedMetrics(normalizeGuestIgnoredMetrics(record?.ignoredMetrics));
        }
      })
      .catch(() => {
        // Best-effort read; keep controls usable even when no prior metadata record exists.
      });
    onCleanup(() => {
      cancelled = true;
    });
  });

  const selectedSet = createMemo(() => new Set<GuestIgnoredMetric>(selectedMetrics()));
  const targetLabel = createMemo(() => props.targetLabel?.trim() || 'workload');

  const showSavedStatus = (message: string) => {
    clearStatusTimer();
    setStatusMessage(message);
    statusTimer = setTimeout(() => {
      setStatusMessage(null);
      statusTimer = undefined;
    }, 2500);
  };

  const handleToggleMetric = async (metric: GuestIgnoredMetric, checked: boolean) => {
    const id = metadataId();
    if (!id || !canEdit() || saving()) return;

    const previous = selectedMetrics();
    const next = normalizeGuestIgnoredMetrics(
      checked ? [...previous, metric] : previous.filter((entry) => entry !== metric),
    );
    setError(null);
    setStatusMessage(null);
    setSelectedMetrics(next);
    setSaving(true);
    try {
      const updated = await GuestMetadataAPI.updateMetadata(id, { ignoredMetrics: next });
      const persisted = normalizeGuestIgnoredMetrics(updated?.ignoredMetrics ?? next);
      setSelectedMetrics(persisted);
      props.onIgnoredMetricsChange?.(id, persisted);
      dispatchResourceMetadataChanged({
        metadataKind: 'guest',
        metadataId: id,
        ignoredMetrics: persisted,
      });
      showSavedStatus(
        checked
          ? `${METRIC_LABELS[metric]} hidden from display.`
          : `${METRIC_LABELS[metric]} restored to display.`,
      );
    } catch (err) {
      setSelectedMetrics(previous);
      setError(err instanceof Error ? err.message : 'Failed to update ignored metrics.');
    } finally {
      setSaving(false);
    }
  };

  return (
    <Show when={metadataId()}>
      <div class={getInfoCardFrameClass()} data-testid="guest-ignored-metrics-field">
        <div class="text-[11px] font-medium uppercase tracking-wide text-base-content mb-1">
          Ignored metrics
        </div>
        <p class="mb-2 text-xs text-muted">
          Hide misleading readings (such as appliance VM hypervisor memory) from this{' '}
          {targetLabel()}
          &apos;s table row and overview. Monitoring, history collection, and alert evaluation stay
          active.
        </p>

        <Show
          when={canEdit()}
          fallback={
            <p class="text-xs text-base-content">
              {selectedMetrics().length > 0
                ? `Hidden from display: ${selectedMetrics()
                    .map((metric) => METRIC_LABELS[metric])
                    .join(', ')}`
                : 'All metrics shown (CPU, Memory, Disk).'}
            </p>
          }
        >
          <div
            class="flex flex-wrap items-center gap-3"
            role="group"
            aria-label="Ignored display metrics"
          >
            <For each={GUEST_IGNORED_METRICS}>
              {(metric) => {
                const checked = () => selectedSet().has(metric);
                return (
                  <label class="inline-flex min-h-8 cursor-pointer items-center gap-2 rounded-md border border-border bg-surface px-2.5 py-1 text-xs font-medium text-base-content select-none">
                    <input
                      type="checkbox"
                      class="h-3.5 w-3.5 rounded-xs border-border text-blue-600 focus:ring-blue-500"
                      aria-label={`Ignore ${METRIC_LABELS[metric]}`}
                      checked={checked()}
                      disabled={saving()}
                      onChange={(event) =>
                        void handleToggleMetric(metric, event.currentTarget.checked)
                      }
                    />
                    <span>Ignore {METRIC_LABELS[metric]}</span>
                  </label>
                );
              }}
            </For>
          </div>
        </Show>

        <Show when={error()}>
          <p
            role="alert"
            aria-live="assertive"
            class="mt-1.5 text-[11px] text-red-600 dark:text-red-400"
          >
            {error()}
          </p>
        </Show>
        <Show when={statusMessage()}>
          <p
            role="status"
            aria-live="polite"
            class="mt-1.5 text-[11px] text-emerald-600 dark:text-emerald-400"
          >
            {statusMessage()}
          </p>
        </Show>
        <Show when={!canEdit()}>
          <p class="mt-1.5 text-[10px] text-muted">
            This session can view ignored metrics but not change them.
          </p>
        </Show>
      </div>
    </Show>
  );
};
