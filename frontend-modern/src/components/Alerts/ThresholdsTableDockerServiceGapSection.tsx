import { For, Show, createEffect, createMemo, createSignal, on } from 'solid-js';

import { Card } from '@/components/shared/Card';
import Toggle from '@/components/shared/Toggle';
import { ThresholdPairValidationBanner } from './Thresholds/ThresholdPairValidationBanner';
import type { ThresholdPairIssue } from '@/features/alerts/thresholds/helpers';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import { ALERT_THRESHOLDS_DIMMED_CLASS } from '@/utils/alertResourceTablePresentation';

type ServiceGapFieldKey = 'serviceWarnGapPercent' | 'serviceCriticalGapPercent';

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
  const hostsDisabled = () => tableProps.disableAllDockerHosts?.() ?? false;
  const servicesEnabled = () => !tableProps.disableAllDockerServices() && !hostsDisabled();
  const [notices, setNotices] = createSignal<Partial<Record<ServiceGapFieldKey, string>>>({});
  let applyingLocalField: ServiceGapFieldKey | null = null;

  const setFieldNotice = (field: ServiceGapFieldKey, notice = '') => {
    setNotices((prev) => {
      if (!notice) {
        if (!(field in prev)) return prev;
        const { [field]: _removed, ...rest } = prev;
        return rest;
      }
      return prev[field] === notice ? prev : { ...prev, [field]: notice };
    });
  };

  createEffect(
    on(
      () =>
        [
          tableProps.dockerDefaults.serviceWarnGapPercent,
          tableProps.dockerDefaults.serviceCriticalGapPercent,
        ] as const,
      ([warn, crit], previous) => {
        if (!previous) return;
        if (warn !== previous[0] && applyingLocalField !== 'serviceWarnGapPercent') {
          setFieldNotice('serviceWarnGapPercent');
        }
        if (crit !== previous[1] && applyingLocalField !== 'serviceCriticalGapPercent') {
          setFieldNotice('serviceCriticalGapPercent');
        }
      },
      { defer: true },
    ),
  );

  const hasValidationError = () => Boolean(state.serviceGapValidationMessage());

  const updateGapField = (field: ServiceGapFieldKey, value: number) => {
    tableProps.setDockerDefaults((prev) => ({ ...prev, [field]: value }));
    tableProps.setHasUnsavedChanges(true);
  };

  const handleGapInput = (field: ServiceGapFieldKey, input: HTMLInputElement) => {
    if (isReadOnly()) return;
    const raw = input.value.trim();
    if (!raw) return setFieldNotice(field);
    const parsed = Number(raw);
    if (!Number.isFinite(parsed)) return;
    const clamped = Math.max(1, Math.min(100, Math.round(parsed)));
    if (parsed < 1 || parsed > 100) {
      input.value = String(clamped);
      setFieldNotice(field, `Adjusted to ${clamped}% (allowed: 1 to 100%).`);
    } else {
      setFieldNotice(field);
    }
    applyingLocalField = field;
    try {
      updateGapField(field, clamped);
    } finally {
      applyingLocalField = null;
    }
  };

  const gapIssues = createMemo<ThresholdPairIssue[]>(() => {
    const message = state.serviceGapValidationMessage();
    if (!message) return [];
    const { serviceWarnGapPercent: warn, serviceCriticalGapPercent: crit } =
      tableProps.dockerDefaults;
    return [
      {
        id: 'docker-service-gap',
        message,
        quickFixes: [
          {
            label: `Set critical to ${warn}%`,
            apply: () => updateGapField('serviceCriticalGapPercent', warn),
          },
          {
            label: `Set warning to ${crit}%`,
            apply: () => updateGapField('serviceWarnGapPercent', crit),
          },
        ],
      },
    ];
  });

  const p = state.dockerServicePresentation;
  const gapFields = [
    {
      field: 'serviceWarnGapPercent' as const,
      id: state.serviceWarnInputId,
      label: p.warningGapLabel,
      description: p.warningGapDescription,
    },
    {
      field: 'serviceCriticalGapPercent' as const,
      id: state.serviceCriticalInputId,
      label: p.criticalGapLabel,
      description: p.criticalGapDescription,
    },
  ];

  const describeField = (noticeId: string, notice: string | undefined) =>
    [hasValidationError() && SERVICE_GAP_ALERT_ID, notice && noticeId].filter(Boolean).join(' ') ||
    undefined;

  return (
    <div ref={state.registerSection?.('dockerServiceGap')} class="scroll-mt-24">
      <Card
        padding="md"
        tone="card"
        class={`mb-6 ${hostsDisabled() ? ALERT_THRESHOLDS_DIMMED_CLASS : ''}`.trim()}
      >
        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <h3 class="text-sm font-semibold text-base-content">{p.title}</h3>
            <p class="mt-1 text-xs text-muted">{p.description}</p>
          </div>
          <Toggle
            checked={servicesEnabled()}
            disabled={isReadOnly() || hostsDisabled()}
            onToggle={() => {
              if (isReadOnly() || hostsDisabled()) return;
              tableProps.setDisableAllDockerServices(!tableProps.disableAllDockerServices());
              tableProps.setHasUnsavedChanges(true);
            }}
            label={<span class="text-sm font-medium text-base-content">{p.toggleLabel}</span>}
            description={<span class="text-xs text-muted">{p.toggleDescription}</span>}
            size="sm"
          />
        </div>
        <Show when={hostsDisabled()}>
          <p
            role="status"
            class="mt-3 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
          >
            {p.disabledByHostsNotice}
          </p>
        </Show>

        <div class="mt-4 grid gap-4 sm:grid-cols-2">
          <For each={gapFields}>
            {(item) => {
              const notice = () => notices()[item.field];
              const noticeId = `${item.id}-notice`;
              return (
                <div>
                  <label
                    for={item.id}
                    class="text-xs font-medium uppercase tracking-wide text-muted"
                  >
                    {item.label}
                  </label>
                  <input
                    type="number"
                    min="1"
                    max="100"
                    step="1"
                    id={item.id}
                    disabled={isReadOnly()}
                    value={tableProps.dockerDefaults[item.field]}
                    aria-invalid={hasValidationError() ? 'true' : undefined}
                    aria-describedby={describeField(noticeId, notice())}
                    onInput={(event) => handleGapInput(item.field, event.currentTarget)}
                    onBlur={(event) => {
                      event.currentTarget.value = String(tableProps.dockerDefaults[item.field]);
                    }}
                    class={`${SERVICE_GAP_INPUT_BASE_CLASS} ${hasValidationError() ? SERVICE_GAP_INPUT_INVALID_CLASS : SERVICE_GAP_INPUT_VALID_CLASS}`}
                  />
                  <Show when={notice()}>
                    {(text) => (
                      <p
                        id={noticeId}
                        role="status"
                        class="mt-1 text-xs text-amber-700 dark:text-amber-300"
                      >
                        {text()}
                      </p>
                    )}
                  </Show>
                  <p class="mt-1 text-xs text-muted">{item.description}</p>
                </div>
              );
            }}
          </For>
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
