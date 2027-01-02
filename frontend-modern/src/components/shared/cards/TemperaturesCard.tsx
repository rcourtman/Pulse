import { Component, For, Show, type JSX } from 'solid-js';
import { InfoCardFrame, InfoCardKeyValueRow } from '@/components/shared/InfoCardFrame';
import type { NativeSensorChipGroup } from '@/components/Infrastructure/resourceDetailMappers';
import { TEMPERATURE_ALERT_TONE_CLASSES, type TemperatureAlertTone } from '@/utils/temperature';

interface TemperatureRow {
  label: string;
  value: string;
  valueTitle?: string;
  tone?: TemperatureAlertTone;
}

interface TemperaturesCardProps {
  rows?: TemperatureRow[];
  nativeGroups?: NativeSensorChipGroup[];
  title?: string;
  action?: JSX.Element;
}

export const NativeSensorChipRows: Component<{ group: NativeSensorChipGroup }> = (props) => (
  <div
    class="space-y-1 text-[11px]"
    data-testid="native-sensor-chip-group"
    data-sensor-chip={props.group.chip}
  >
    <div class="min-w-0">
      <div
        class="font-mono text-[10px] font-semibold text-base-content break-all"
        title={
          props.group.adapter ? `${props.group.chip} · ${props.group.adapter}` : props.group.chip
        }
      >
        {props.group.chip}
      </div>
      <Show when={props.group.adapter}>
        {(adapter) => (
          <div class="truncate text-[10px] text-muted" title={adapter()}>
            {adapter()}
          </div>
        )}
      </Show>
    </div>
    <div class="space-y-1">
      <For each={props.group.rows}>
        {(row) => (
          <div class="flex min-w-0 items-start justify-between gap-3" data-sensor-id={row.id}>
            <span class="min-w-0 wrap-break-word text-muted" title={row.valueTitle}>
              {row.label}
            </span>
            <span
              class={`shrink-0 text-right font-medium tabular-nums ${
                row.status === 'invalid' || row.unavailable
                  ? 'text-muted'
                  : row.tone
                    ? TEMPERATURE_ALERT_TONE_CLASSES[row.tone]
                    : 'text-base-content'
              }`}
              title={row.valueTitle}
            >
              {row.value}
            </span>
          </div>
        )}
      </For>
    </div>
  </div>
);

export const TemperaturesCard: Component<TemperaturesCardProps> = (props) => {
  const hasRows = () => (props.rows?.length ?? 0) > 0;
  const hasNativeGroups = () => (props.nativeGroups?.length ?? 0) > 0;

  return (
    <Show when={hasRows() || hasNativeGroups()}>
      <InfoCardFrame>
        <div class="mb-2 flex items-center justify-between gap-2">
          <div class="text-[11px] font-medium uppercase tracking-wide text-base-content">
            {props.title || 'Temperatures'}
          </div>
          {props.action}
        </div>
        <Show when={hasRows()}>
          <div class="space-y-1.5 text-[11px]">
            <For each={props.rows}>
              {(row) => (
                <InfoCardKeyValueRow
                  label={row.label}
                  value={row.value}
                  valueClass={
                    row.tone ? `truncate ${TEMPERATURE_ALERT_TONE_CLASSES[row.tone]}` : 'truncate'
                  }
                  valueTitle={row.valueTitle || row.value}
                />
              )}
            </For>
          </div>
        </Show>
        <Show when={hasNativeGroups()}>
          <div
            class={`@container/native-sensors ${hasRows() ? 'mt-2.5 border-t border-border pt-2.5' : ''}`}
            data-testid="thermals-native-sensors"
          >
            <div class="grid grid-cols-1 gap-2 @min-[28rem]/native-sensors:grid-cols-2 @min-[48rem]/native-sensors:grid-cols-3">
              <For each={props.nativeGroups}>
                {(group) => (
                  <div class="rounded-sm border border-border/80 bg-surface-alt/40 p-2">
                    <NativeSensorChipRows group={group} />
                  </div>
                )}
              </For>
            </div>
          </div>
        </Show>
      </InfoCardFrame>
    </Show>
  );
};
