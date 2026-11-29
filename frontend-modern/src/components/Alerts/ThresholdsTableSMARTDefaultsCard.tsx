import { For, Show } from 'solid-js';
import ShieldAlert from 'lucide-solid/icons/shield-alert';

import { TogglePrimitive } from '@/components/shared/Toggle';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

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
const SMART_NUMERIC_INPUT_CLASS =
  'min-h-11 w-full rounded-md border border-border bg-surface px-2.5 py-1.5 text-sm text-base-content transition-colors focus:border-blue-500 focus:outline-hidden focus:ring-2 focus:ring-blue-500/20 sm:min-h-0';

export function ThresholdsTableSMARTDefaultsCard(props: ThresholdsTableSectionProps) {
  const updateValue = (key: string, value: number) => {
    const normalized = Number.isFinite(value) ? Math.max(0, Math.trunc(value)) : 0;
    props.tableProps.setAgentDefaults((previous) => ({ ...previous, [key]: normalized }));
    props.tableProps.setHasUnsavedChanges(true);
  };

  const handleNumericInput = (rule: SmartNumericRule, rawValue: string) => {
    const trimmed = rawValue.trim();
    if (!trimmed) return;
    const parsed = Number(trimmed);
    if (!Number.isFinite(parsed)) return;
    const clamped = Math.max(0, Math.trunc(parsed));
    updateValue(rule.key, rule.max !== undefined ? Math.min(rule.max, clamped) : clamped);
  };

  const handleNumericBlur = (key: string, input: HTMLInputElement) => {
    input.value = String(props.tableProps.agentDefaults[key] ?? 0);
  };

  return (
    <section
      class="rounded-lg border border-border bg-surface p-4"
      aria-labelledby="smart-alert-defaults-title"
    >
      <div class="flex items-start gap-3">
        <ShieldAlert
          class="mt-0.5 h-5 w-5 shrink-0 text-amber-600 dark:text-amber-400"
          aria-hidden="true"
        />
        <div>
          <h3 id="smart-alert-defaults-title" class="font-semibold text-base-content">
            SMART alert rules
          </h3>
          <p class="mt-1 text-sm text-muted">
            Defaults for agent-reported disks. Set a numeric rule to 0 to disable it.
          </p>
        </div>
      </div>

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
          onChange={(event) =>
            updateValue('smartHealthFailure', event.currentTarget.checked ? 1 : 0)
          }
          ariaLabel="Alert on failed SMART health status"
        />
      </div>

      <div class="mt-3 grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        <For each={SMART_NUMERIC_RULES}>
          {(rule) => (
            <label class={`block ${SMART_RULE_CARD_CLASS}`}>
              <span class="block text-sm font-medium text-base-content">{rule.label}</span>
              <span class="block min-h-8 text-xs text-muted">{rule.help}</span>
              <div class="mt-2 flex items-center gap-2">
                <input
                  type="number"
                  min="0"
                  max={rule.max}
                  step="1"
                  class={SMART_NUMERIC_INPUT_CLASS}
                  value={props.tableProps.agentDefaults[rule.key] ?? 0}
                  onInput={(event) => handleNumericInput(rule, event.currentTarget.value)}
                  onBlur={(event) => handleNumericBlur(rule.key, event.currentTarget)}
                  aria-label={`${rule.label} ${rule.ariaSuffix}`}
                />
                <Show when={rule.max === 100}>
                  <span class="text-sm text-muted">%</span>
                </Show>
              </div>
            </label>
          )}
        </For>
      </div>
    </section>
  );
}
