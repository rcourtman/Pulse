import { Show, createEffect, createSignal, on } from 'solid-js';

import { Card } from '@/components/shared/Card';
import Toggle from '@/components/shared/Toggle';
import { FACTORY_DOCKER_DEFAULTS } from '@/utils/alertThresholdDefaults';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

export function ThresholdsTableDockerUpdateAlertsSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;
  const isReadOnly = () => tableProps.canWritePolicy?.() === false;
  const hostsDisabled = () => tableProps.disableAllDockerHosts?.() ?? false;
  const containersDisabled = () => tableProps.disableAllDockerContainers?.() ?? false;
  const pausedNotice = () =>
    hostsDisabled()
      ? state.dockerUpdatePresentation.pausedByHostsNotice
      : containersDisabled()
        ? state.dockerUpdatePresentation.pausedByContainersNotice
        : null;

  const updateAlertsEnabled = () => tableProps.dockerDefaults.updateAlertDelayHours > 0;
  // Remember the last positive delay so toggling off and back on restores it.
  const [lastDelayHours, setLastDelayHours] = createSignal(
    updateAlertsEnabled()
      ? tableProps.dockerDefaults.updateAlertDelayHours
      : FACTORY_DOCKER_DEFAULTS.updateAlertDelayHours,
  );
  const [clampNotice, setClampNotice] = createSignal('');
  const clampNoticeId = `${state.dockerUpdateDelayInputId}-notice`;
  let applyingLocalInput = false;

  createEffect(
    on(
      () => tableProps.dockerDefaults.updateAlertDelayHours,
      (delay, previous) => {
        if (delay === previous) return;
        if (delay > 0) setLastDelayHours(delay);
        if (!applyingLocalInput) setClampNotice('');
      },
      { defer: true },
    ),
  );

  return (
    <Card padding="md" tone="card" class="mb-6">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h3 class="text-sm font-semibold text-base-content">
            {state.dockerUpdatePresentation.title}
          </h3>
          <p class="mt-1 text-xs text-muted">{state.dockerUpdatePresentation.description}</p>
        </div>
        <Toggle
          checked={updateAlertsEnabled()}
          disabled={isReadOnly()}
          onToggle={() => {
            if (isReadOnly()) return;
            setClampNotice('');
            if (updateAlertsEnabled()) {
              setLastDelayHours(tableProps.dockerDefaults.updateAlertDelayHours);
              tableProps.setDockerDefaults((prev) => ({ ...prev, updateAlertDelayHours: -1 }));
            } else {
              tableProps.setDockerDefaults((prev) => ({
                ...prev,
                updateAlertDelayHours: lastDelayHours(),
              }));
            }
            tableProps.setHasUnsavedChanges(true);
          }}
          label={
            <span class="text-sm font-medium text-base-content">
              {state.dockerUpdatePresentation.toggleLabel}
            </span>
          }
          description={
            <span class="text-xs text-muted">
              {state.dockerUpdatePresentation.toggleDescription}
            </span>
          }
          size="sm"
        />
      </div>

      <Show when={updateAlertsEnabled() ? pausedNotice() : null}>
        {(notice) => (
          <p
            role="status"
            class="mt-3 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
          >
            {notice()}
          </p>
        )}
      </Show>

      <Show when={updateAlertsEnabled()}>
        <div class="mt-4 grid gap-4 sm:grid-cols-2">
          <div>
            <label
              for={state.dockerUpdateDelayInputId}
              class="text-xs font-medium uppercase tracking-wide text-muted"
            >
              {state.dockerUpdatePresentation.delayLabel}
            </label>
            <input
              type="number"
              min="1"
              step="1"
              id={state.dockerUpdateDelayInputId}
              disabled={isReadOnly()}
              value={tableProps.dockerDefaults.updateAlertDelayHours}
              aria-describedby={clampNotice() ? clampNoticeId : undefined}
              onInput={(event) => {
                if (isReadOnly()) return;
                const raw = event.currentTarget.value.trim();
                if (!raw) {
                  setClampNotice('');
                  return;
                }
                const value = Number(raw);
                if (!Number.isFinite(value)) return;
                const rounded = Math.round(value);
                const normalized = Math.max(1, rounded);
                if (value < 1) {
                  event.currentTarget.value = String(normalized);
                  setClampNotice('Adjusted to 1 hour (minimum: 1 hour).');
                } else {
                  setClampNotice('');
                }
                setLastDelayHours(normalized);
                applyingLocalInput = true;
                try {
                  tableProps.setDockerDefaults((prev) => ({
                    ...prev,
                    updateAlertDelayHours: normalized,
                  }));
                  tableProps.setHasUnsavedChanges(true);
                } finally {
                  applyingLocalInput = false;
                }
              }}
              onBlur={(event) => {
                event.currentTarget.value = String(tableProps.dockerDefaults.updateAlertDelayHours);
              }}
              class="mt-1 min-h-11 w-full rounded-md border border-border bg-surface p-2 text-sm text-base-content focus:border-sky-500 focus:outline-hidden focus:ring-2 focus:ring-sky-200 dark:focus:border-sky-400 dark:focus:ring-sky-600 sm:min-h-0"
            />
            <Show when={clampNotice()}>
              <p
                id={clampNoticeId}
                role="status"
                class="mt-1 text-xs text-amber-700 dark:text-amber-300"
              >
                {clampNotice()}
              </p>
            </Show>
            <p class="mt-1 text-xs text-muted">{state.dockerUpdatePresentation.delayDescription}</p>
          </div>
        </div>
      </Show>
    </Card>
  );
}
