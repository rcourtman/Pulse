import { Show, createMemo, createSignal } from 'solid-js';

import { Card } from '@/components/shared/Card';
import Toggle from '@/components/shared/Toggle';
import { ThresholdPairValidationBanner } from './Thresholds/ThresholdPairValidationBanner';
import type { ThresholdPairIssue } from '@/features/alerts/thresholds/helpers';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

const SERVICE_GAP_ALERT_ID = 'docker-service-gap-validation-alert';
const SERVICE_GAP_INPUT_BASE_CLASS =
  'mt-1 min-h-11 w-full rounded-md border bg-surface p-2 text-sm text-base-content focus:outline-hidden focus:ring-2 sm:min-h-0';
const SERVICE_GAP_INPUT_VALID_CLASS =
  'border-border focus:border-sky-500 focus:ring-sky-200 dark:focus:border-sky-400 dark:focus:ring-sky-600';
const SERVICE_GAP_INPUT_INVALID_CLASS =
  'border-red-500 focus:border-red-500 focus:ring-red-500/20 dark:border-red-400';

export function ThresholdsTableDockerServiceGapSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;
  const isReadOnly = () => tableProps.canWritePolicy?.() === false;
  const [warnNotice, setWarnNotice] = createSignal('');
  const [critNotice, setCritNotice] = createSignal('');

  const warnNoticeId = `${state.serviceWarnInputId}-notice`;
  const critNoticeId = `${state.serviceCriticalInputId}-notice`;

  const hasValidationError = () => Boolean(state.serviceGapValidationMessage());

  const handleGapInput = (
    field: 'serviceWarnGapPercent' | 'serviceCriticalGapPercent',
    input: HTMLInputElement,
    setNotice: (value: string) => void,
  ) => {
    if (isReadOnly()) return;
    const raw = input.value.trim();
    if (!raw) {
      setNotice('');
      return;
    }
    const parsed = Number(raw);
    if (!Number.isFinite(parsed)) return;
    const rounded = Math.round(parsed);
    const clamped = Math.max(1, Math.min(100, rounded));
    if (parsed < 1 || parsed > 100) {
      input.value = String(clamped);
      setNotice(`Adjusted to ${clamped}% (allowed: 1 to 100%).`);
    } else {
      setNotice('');
    }
    tableProps.setDockerDefaults((prev) => ({
      ...prev,
      [field]: clamped,
    }));
    tableProps.setHasUnsavedChanges(true);
  };

  const gapIssues = createMemo<ThresholdPairIssue[]>(() => {
    const message = state.serviceGapValidationMessage();
    if (!message) return [];
    const warn = tableProps.dockerDefaults.serviceWarnGapPercent;
    const crit = tableProps.dockerDefaults.serviceCriticalGapPercent;
    return [
      {
        id: 'docker-service-gap',
        message,
        quickFixes: [
          {
            label: `Set critical to ${warn}%`,
            apply: () => {
              setCritNotice('');
              tableProps.setDockerDefaults((prev) => ({
                ...prev,
                serviceCriticalGapPercent: warn,
              }));
              tableProps.setHasUnsavedChanges(true);
            },
          },
          {
            label: `Set warning to ${crit}%`,
            apply: () => {
              setWarnNotice('');
              tableProps.setDockerDefaults((prev) => ({
                ...prev,
                serviceWarnGapPercent: crit,
              }));
              tableProps.setHasUnsavedChanges(true);
            },
          },
        ],
      },
    ];
  });

  const describeField = (noticeId: string, notice: string) => {
    const ids: string[] = [];
    if (hasValidationError()) ids.push(SERVICE_GAP_ALERT_ID);
    if (notice) ids.push(noticeId);
    return ids.length > 0 ? ids.join(' ') : undefined;
  };

  return (
    <div ref={state.registerSection?.('dockerServiceGap')} class="scroll-mt-24">
      <Card padding="md" tone="card" class="mb-6">
        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <h3 class="text-sm font-semibold text-base-content">
              {state.dockerServicePresentation.title}
            </h3>
            <p class="mt-1 text-xs text-muted">{state.dockerServicePresentation.description}</p>
          </div>
          <Toggle
            checked={!tableProps.disableAllDockerServices()}
            disabled={isReadOnly()}
            onToggle={() => {
              if (isReadOnly()) return;
              tableProps.setDisableAllDockerServices(!tableProps.disableAllDockerServices());
              tableProps.setHasUnsavedChanges(true);
            }}
            label={
              <span class="text-sm font-medium text-base-content">
                {state.dockerServicePresentation.toggleLabel}
              </span>
            }
            description={
              <span class="text-xs text-muted">
                {state.dockerServicePresentation.toggleDescription}
              </span>
            }
            size="sm"
          />
        </div>

        <div class="mt-4 grid gap-4 sm:grid-cols-2">
          <div>
            <label
              for={state.serviceWarnInputId}
              class="text-xs font-medium uppercase tracking-wide text-muted"
            >
              {state.dockerServicePresentation.warningGapLabel}
            </label>
            <input
              type="number"
              min="1"
              max="100"
              step="1"
              id={state.serviceWarnInputId}
              disabled={isReadOnly()}
              value={tableProps.dockerDefaults.serviceWarnGapPercent}
              aria-invalid={hasValidationError() ? 'true' : undefined}
              aria-describedby={describeField(warnNoticeId, warnNotice())}
              onInput={(event) =>
                handleGapInput('serviceWarnGapPercent', event.currentTarget, setWarnNotice)
              }
              onBlur={(event) => {
                event.currentTarget.value = String(tableProps.dockerDefaults.serviceWarnGapPercent);
              }}
              class={`${SERVICE_GAP_INPUT_BASE_CLASS} ${hasValidationError() ? SERVICE_GAP_INPUT_INVALID_CLASS : SERVICE_GAP_INPUT_VALID_CLASS}`}
            />
            <Show when={warnNotice()}>
              <p
                id={warnNoticeId}
                role="status"
                class="mt-1 text-xs text-amber-700 dark:text-amber-300"
              >
                {warnNotice()}
              </p>
            </Show>
            <p class="mt-1 text-xs text-muted">
              {state.dockerServicePresentation.warningGapDescription}
            </p>
          </div>
          <div>
            <label
              for={state.serviceCriticalInputId}
              class="text-xs font-medium uppercase tracking-wide text-muted"
            >
              {state.dockerServicePresentation.criticalGapLabel}
            </label>
            <input
              type="number"
              min="1"
              max="100"
              step="1"
              id={state.serviceCriticalInputId}
              disabled={isReadOnly()}
              value={tableProps.dockerDefaults.serviceCriticalGapPercent}
              aria-invalid={hasValidationError() ? 'true' : undefined}
              aria-describedby={describeField(critNoticeId, critNotice())}
              onInput={(event) =>
                handleGapInput('serviceCriticalGapPercent', event.currentTarget, setCritNotice)
              }
              onBlur={(event) => {
                event.currentTarget.value = String(
                  tableProps.dockerDefaults.serviceCriticalGapPercent,
                );
              }}
              class={`${SERVICE_GAP_INPUT_BASE_CLASS} ${hasValidationError() ? SERVICE_GAP_INPUT_INVALID_CLASS : SERVICE_GAP_INPUT_VALID_CLASS}`}
            />
            <Show when={critNotice()}>
              <p
                id={critNoticeId}
                role="status"
                class="mt-1 text-xs text-amber-700 dark:text-amber-300"
              >
                {critNotice()}
              </p>
            </Show>
            <p class="mt-1 text-xs text-muted">
              {state.dockerServicePresentation.criticalGapDescription}
            </p>
          </div>
        </div>

        <ThresholdPairValidationBanner
          id={SERVICE_GAP_ALERT_ID}
          issues={gapIssues()}
          hideQuickFixes={isReadOnly()}
        />
      </Card>
    </div>
  );
}
