import { For, Show, createEffect, createMemo, createSignal, on } from 'solid-js';
import ShieldAlert from 'lucide-solid/icons/shield-alert';

import { TogglePrimitive } from '@/components/shared/Toggle';
import { ThresholdPairValidationBanner } from './Thresholds/ThresholdPairValidationBanner';
import {
  getSMARTBelowPairValidationError,
  type ThresholdPairIssue,
} from '@/features/alerts/thresholds/helpers';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import { getAlertThresholdsSectionDisabledLabel } from '@/utils/alertThresholdsSectionPresentation';
import { ALERT_THRESHOLDS_DIMMED_CLASS } from '@/utils/alertResourceTablePresentation';

interface SmartNumericRule {
  readonly key: string;
  readonly label: string;
  readonly help: string;
  readonly ariaSuffix: 'threshold' | 'percentage';
  readonly max?: number;
}

const SMART_NUMERIC_RULES: readonly SmartNumericRule[] = [
  {
    key: 'smartReallocated',
    label: 'Reallocated sectors',
    help: 'Alert when the current counter reaches this value.',
    ariaSuffix: 'threshold',
  },
  {
    key: 'smartPending',
    label: 'Pending sectors',
    help: 'Alert when sectors are waiting to be remapped.',
    ariaSuffix: 'threshold',
  },
  {
    key: 'smartUncorrectable',
    label: 'Uncorrectable sectors',
    help: 'Alert when offline scans find unreadable sectors.',
    ariaSuffix: 'threshold',
  },
  {
    key: 'smartMediaErrors',
    label: 'Media errors',
    help: 'Alert when the drive reports media or data-integrity errors.',
    ariaSuffix: 'threshold',
  },
  {
    key: 'smartCrcErrorDelta',
    label: 'CRC increase',
    help: 'Alert when the CRC counter grows by at least this much between reports.',
    ariaSuffix: 'threshold',
  },
  {
    key: 'smartLifeWarning',
    label: 'Life remaining warning',
    help: 'Warn below this value.',
    ariaSuffix: 'percentage',
    max: 100,
  },
  {
    key: 'smartLifeCritical',
    label: 'Life remaining critical',
    help: 'Critical at or below.',
    ariaSuffix: 'percentage',
    max: 100,
  },
  {
    key: 'smartSpareWarning',
    label: 'NVMe spare warning',
    help: 'Warn below this value.',
    ariaSuffix: 'percentage',
    max: 100,
  },
  {
    key: 'smartSpareCritical',
    label: 'NVMe spare critical',
    help: 'Critical at or below.',
    ariaSuffix: 'percentage',
    max: 100,
  },
];

const SMART_RULE_CARD_CLASS = 'rounded-md border border-border bg-surface-alt/30 px-3 py-2.5';
const SMART_NUMERIC_INPUT_BASE_CLASS =
  'min-h-11 w-full rounded-md border bg-surface px-2.5 py-1.5 text-sm text-base-content transition-colors focus:outline-hidden focus:ring-2 sm:min-h-0';
const SMART_NUMERIC_INPUT_VALID_CLASS =
  'border-border focus:border-blue-500 focus:ring-blue-500/20';
const SMART_NUMERIC_INPUT_INVALID_CLASS =
  'border-red-500 focus:border-red-500 focus:ring-red-500/20 dark:border-red-400';

const SMART_PAIR_ALERT_ID = 'smart-thresholds-pair-validation-alert';

interface SmartPercentPair {
  readonly id: string;
  readonly label: string;
  readonly warningKey: 'smartLifeWarning' | 'smartSpareWarning';
  readonly criticalKey: 'smartLifeCritical' | 'smartSpareCritical';
}

const SMART_PERCENT_PAIRS: readonly SmartPercentPair[] = [
  {
    id: 'smart-life',
    label: 'Life remaining',
    warningKey: 'smartLifeWarning',
    criticalKey: 'smartLifeCritical',
  },
  {
    id: 'smart-spare',
    label: 'NVMe spare',
    warningKey: 'smartSpareWarning',
    criticalKey: 'smartSpareCritical',
  },
];

export function ThresholdsTableSMARTDefaultsCard(props: ThresholdsTableSectionProps) {
  const isReadOnly = () => props.tableProps.canWritePolicy?.() === false;
  const agentsDisabled = () => props.tableProps.disableAllAgents?.() ?? false;
  const [clampNotices, setClampNotices] = createSignal<Record<string, string>>({});
  let applyingLocalInputKey: string | null = null;

  const setFieldNotice = (key: string, notice?: string) => {
    setClampNotices((prev) => {
      if (!notice) {
        if (!(key in prev)) return prev;
        const { [key]: _removed, ...rest } = prev;
        return rest;
      }
      return prev[key] === notice ? prev : { ...prev, [key]: notice };
    });
  };

  createEffect(
    on(
      () => SMART_NUMERIC_RULES.map((rule) => props.tableProps.agentDefaults[rule.key] ?? 0),
      (values, previous) => {
        if (!previous) return;
        SMART_NUMERIC_RULES.forEach((rule, index) => {
          if (values[index] !== previous[index] && applyingLocalInputKey !== rule.key) {
            setFieldNotice(rule.key);
          }
        });
      },
      { defer: true },
    ),
  );

  const updateValue = (key: string, value: number) => {
    if (isReadOnly()) return;
    const normalized = Number.isFinite(value) ? Math.max(0, Math.trunc(value)) : 0;
    props.tableProps.setAgentDefaults((previous) => ({ ...previous, [key]: normalized }));
    props.tableProps.setHasUnsavedChanges(true);
  };

  const handleNumericInput = (rule: SmartNumericRule, input: HTMLInputElement) => {
    const trimmed = input.value.trim();
    if (!trimmed) {
      setFieldNotice(rule.key, undefined);
      return;
    }
    const parsed = Number(trimmed);
    if (!Number.isFinite(parsed)) return;
    const truncated = Math.trunc(parsed);
    const minClamped = Math.max(0, truncated);
    const clamped = rule.max !== undefined ? Math.min(rule.max, minClamped) : minClamped;
    const wasOutOfBounds = parsed < 0 || (rule.max !== undefined && parsed > rule.max);
    if (wasOutOfBounds) {
      input.value = String(clamped);
      setFieldNotice(
        rule.key,
        rule.max !== undefined
          ? `Adjusted to ${clamped}% (allowed: 0 to ${rule.max}%).`
          : `Adjusted to ${clamped} (minimum: 0).`,
      );
    } else {
      setFieldNotice(rule.key, undefined);
    }
    applyingLocalInputKey = rule.key;
    try {
      updateValue(rule.key, clamped);
    } finally {
      applyingLocalInputKey = null;
    }
  };

  const handleNumericBlur = (key: string, input: HTMLInputElement) => {
    input.value = String(props.tableProps.agentDefaults[key] ?? 0);
  };

  const invalidPairs = createMemo(() =>
    SMART_PERCENT_PAIRS.flatMap((pair) => {
      const warn = props.tableProps.agentDefaults[pair.warningKey] ?? 0;
      const crit = props.tableProps.agentDefaults[pair.criticalKey] ?? 0;
      const message = getSMARTBelowPairValidationError(pair.label, warn, crit);
      return message ? [{ pair, warn, crit, message }] : [];
    }),
  );

  const pairIssues = createMemo<ThresholdPairIssue[]>(() =>
    invalidPairs().map(({ pair, warn, crit, message }) => ({
      id: pair.id,
      message,
      quickFixes: [
        { label: `Raise warning to ${crit}%`, apply: () => updateValue(pair.warningKey, crit) },
        { label: `Lower critical to ${warn}%`, apply: () => updateValue(pair.criticalKey, warn) },
      ],
    })),
  );

  const invalidKeys = createMemo(
    () =>
      new Set<string>(invalidPairs().flatMap(({ pair }) => [pair.warningKey, pair.criticalKey])),
  );

  const equalTierNotes = createMemo(() =>
    SMART_PERCENT_PAIRS.flatMap((pair) => {
      const warn = props.tableProps.agentDefaults[pair.warningKey] ?? 0;
      const crit = props.tableProps.agentDefaults[pair.criticalKey] ?? 0;
      return warn > 0 && crit === warn
        ? [
            `${pair.label} warning and critical are both ${warn}%. Disks at or below ${warn}% trigger critical directly without a warning tier.`,
          ]
        : [];
    }),
  );

  return (
    <section
      ref={props.state.registerSection?.('smart')}
      class={`scroll-mt-24 rounded-lg border border-border p-4 transition-all duration-200 ${agentsDisabled() ? `bg-surface-alt/60 ${ALERT_THRESHOLDS_DIMMED_CLASS}` : 'bg-surface'}`}
      aria-labelledby="smart-alert-defaults-title"
    >
      <div class="flex items-start gap-3">
        <ShieldAlert
          class="mt-0.5 h-5 w-5 shrink-0 text-amber-700 dark:text-amber-300"
          aria-hidden="true"
        />
        <div>
          <div class="flex flex-wrap items-center gap-2">
            <h3 id="smart-alert-defaults-title" class="font-semibold text-base-content">
              SMART alert rules
            </h3>
            <Show when={agentsDisabled()}>
              <span class="shrink-0 inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium border border-amber-300 bg-amber-100 text-amber-950 dark:border-amber-700 dark:bg-amber-900/50 dark:text-amber-100">
                {getAlertThresholdsSectionDisabledLabel()}
              </span>
            </Show>
          </div>
          <p class="mt-1 text-sm text-muted">
            Defaults for agent-reported disks. Set a numeric rule to 0 to disable it.
          </p>
        </div>
      </div>

      <Show when={agentsDisabled()}>
        <p
          role="status"
          class="mt-3 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
        >
          SMART alert rules are paused while all machine alerts are disabled. Re-enable machine
          alerts above to resume SMART alerting.
        </p>
      </Show>

      <div class={`mt-4 flex min-h-11 items-center justify-between gap-4 ${SMART_RULE_CARD_CLASS}`}>
        <div>
          <span class="block text-sm font-medium text-base-content">Failed health status</span>
          <span class="block text-xs text-muted">
            Alert when SMART reports a failed health state.
          </span>
        </div>
        <TogglePrimitive
          size="sm"
          checked={(props.tableProps.agentDefaults.smartHealthFailure ?? 1) > 0}
          disabled={isReadOnly()}
          onChange={(event) =>
            updateValue('smartHealthFailure', event.currentTarget.checked ? 1 : 0)
          }
          ariaLabel="Alert on failed SMART health status"
        />
      </div>

      <div class="mt-3 grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        <For each={SMART_NUMERIC_RULES}>
          {(rule) => {
            const isInvalid = () => invalidKeys().has(rule.key);
            const notice = () => clampNotices()[rule.key];
            const noticeId = `smart-notice-${rule.key}`;
            const describedBy = () =>
              [isInvalid() && SMART_PAIR_ALERT_ID, notice() && noticeId]
                .filter(Boolean)
                .join(' ') || undefined;

            return (
              <label class={`block ${SMART_RULE_CARD_CLASS}`}>
                <span class="block text-sm font-medium text-base-content">{rule.label}</span>
                <span class="block min-h-8 text-xs text-muted">{rule.help}</span>
                <div class="mt-2 flex items-center gap-2">
                  <input
                    type="number"
                    min="0"
                    max={rule.max}
                    step="1"
                    disabled={isReadOnly()}
                    class={`${SMART_NUMERIC_INPUT_BASE_CLASS} ${isInvalid() ? SMART_NUMERIC_INPUT_INVALID_CLASS : SMART_NUMERIC_INPUT_VALID_CLASS} ${isReadOnly() ? 'cursor-not-allowed opacity-70' : ''}`.trim()}
                    value={props.tableProps.agentDefaults[rule.key] ?? 0}
                    aria-invalid={isInvalid() ? 'true' : undefined}
                    aria-describedby={describedBy()}
                    onInput={(event) => handleNumericInput(rule, event.currentTarget)}
                    onBlur={(event) => handleNumericBlur(rule.key, event.currentTarget)}
                    aria-label={`${rule.label} ${rule.ariaSuffix}`}
                  />
                  <Show when={rule.max === 100}>
                    <span class="text-sm text-muted">%</span>
                  </Show>
                </div>
                <Show when={notice()}>
                  {(text) => (
                    <span
                      id={noticeId}
                      role="status"
                      class="mt-1.5 block text-xs text-amber-700 dark:text-amber-300"
                    >
                      {text()}
                    </span>
                  )}
                </Show>
              </label>
            );
          }}
        </For>
      </div>

      <ThresholdPairValidationBanner
        id={SMART_PAIR_ALERT_ID}
        issues={pairIssues()}
        hideQuickFixes={isReadOnly()}
      />

      <Show when={equalTierNotes().length > 0}>
        <div
          role="status"
          class="mt-3 space-y-1 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-700/70 dark:bg-amber-950/40 dark:text-amber-200"
        >
          <For each={equalTierNotes()}>{(note) => <p>{note}</p>}</For>
        </div>
      </Show>
    </section>
  );
}
