import { Show, createEffect, createSignal, on } from 'solid-js';
import { StatusBadge } from '@/components/shared/StatusBadge';
import {
  getAlertResourceTableOfflineStatePresentation,
  type AlertResourceTableOfflineState,
} from '@/utils/alertResourceTablePresentation';
import {
  formatAlertResourceColumnLabel,
  isRowOfflineDisabled,
  nextAlertResourceOfflineState,
  parseAlertResourceDelayInput,
  resolveAlertResourceGlobalOfflineState,
  resolveAlertResourceRowOfflineState,
} from './alertResourceTableModel';

export function AlertResourceOfflineStateButton(props: {
  state: AlertResourceTableOfflineState;
  disabled: boolean;
  onSelect: (next: AlertResourceTableOfflineState) => void;
  /** What the button sets; its visible state word ends the accessible name. */
  name: string;
  titleOverride?: string;
  mobileTouchTarget?: boolean;
}) {
  const config = () => getAlertResourceTableOfflineStatePresentation(props.state);

  return (
    <button
      type="button"
      class={`inline-flex ${props.mobileTouchTarget ? 'min-h-11 sm:min-h-0 ' : ''}items-center justify-center px-2 py-0.5 text-xs font-medium rounded-sm transition-colors duration-150 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-400 focus-visible:ring-offset-1 ${config().className} ${props.disabled ? 'opacity-60 cursor-not-allowed pointer-events-none' : ''}`.trim()}
      disabled={props.disabled}
      onClick={() => {
        if (props.disabled) return;
        props.onSelect(nextAlertResourceOfflineState(props.state));
      }}
      title={props.titleOverride ?? config().title}
      aria-label={`${props.name}: ${config().label}`}
    >
      {config().label}
    </button>
  );
}

const GROUP_OFFLINE_DISABLED_TITLE =
  'Offline alerts are off while alerts for this group are disabled.';
const RESOURCE_OFFLINE_DISABLED_TITLE =
  'Offline alerts are off while alerts for this resource are disabled.';

export function AlertResourceGlobalOfflineControl(props: {
  readOnly: boolean;
  globalDisableFlag: boolean;
  globalDisableOfflineFlag: boolean;
  globalOfflineSeverity?: 'warning' | 'critical';
  onSetGlobalOfflineState?: (state: AlertResourceTableOfflineState) => void;
  onToggleGlobalDisableOffline?: () => void;
  onChanged?: () => void;
  mobileTouchTarget?: boolean;
}) {
  return (
    <Show
      when={props.onSetGlobalOfflineState}
      fallback={
        <Show
          when={props.onToggleGlobalDisableOffline}
          fallback={
            <span class="text-sm text-muted" aria-hidden="true">
              -
            </span>
          }
        >
          <StatusBadge
            isEnabled={!props.globalDisableFlag && !props.globalDisableOfflineFlag}
            disabled={props.globalDisableFlag || props.readOnly}
            size={props.mobileTouchTarget ? undefined : 'md'}
            onToggle={() => {
              if (props.globalDisableFlag || props.readOnly) return;
              props.onToggleGlobalDisableOffline?.();
              props.onChanged?.();
            }}
            labelEnabled="On"
            labelDisabled="Off"
            titleEnabled="Offline alerts currently enabled by default. Click to disable."
            titleDisabled="Offline alerts currently disabled by default. Click to enable."
            titleWhenDisabled={props.globalDisableFlag ? GROUP_OFFLINE_DISABLED_TITLE : undefined}
            ariaLabel="Offline alerts default"
          />
        </Show>
      }
    >
      <AlertResourceOfflineStateButton
        state={
          props.globalDisableFlag
            ? 'off'
            : resolveAlertResourceGlobalOfflineState(
                props.globalDisableOfflineFlag,
                props.globalOfflineSeverity,
              )
        }
        disabled={props.globalDisableFlag || props.readOnly}
        onSelect={(next) => props.onSetGlobalOfflineState?.(next)}
        name="Offline alerts default"
        titleOverride={props.globalDisableFlag ? GROUP_OFFLINE_DISABLED_TITLE : undefined}
        mobileTouchTarget={props.mobileTouchTarget}
      />
    </Show>
  );
}

export function AlertResourceRowOfflineControl(props: {
  resource: {
    id: string;
    type?: string;
    disabled?: boolean;
    disableConnectivity?: boolean;
    linkedNodeOfflineDisabled?: boolean;
    hasOverride?: boolean;
    poweredOffSeverity?: 'warning' | 'critical';
  };
  resourceLabel: string;
  readOnly: boolean;
  globalDisableFlag: boolean;
  globalDisableOfflineFlag: boolean;
  hardGlobalDisableOffline?: boolean;
  globalOfflineSeverity?: 'warning' | 'critical';
  onSetOfflineState?: (resourceId: string, state: AlertResourceTableOfflineState) => void;
  onToggleNodeConnectivity?: (nodeId: string) => void;
  mobileTouchTarget?: boolean;
  showFallbackDash?: boolean;
}) {
  const supportsTriState = () =>
    typeof props.onSetOfflineState === 'function' &&
    (props.resource.type === 'guest' || props.resource.type === 'dockerContainer');
  const alertsDisabled = () => props.globalDisableFlag || Boolean(props.resource.disabled);
  const hardOfflineDisabled = () => Boolean(props.hardGlobalDisableOffline);
  const disabledTitle = () =>
    props.globalDisableFlag
      ? GROUP_OFFLINE_DISABLED_TITLE
      : props.resource.disabled
        ? RESOURCE_OFFLINE_DISABLED_TITLE
        : 'Offline alerts controlled globally';

  return (
    <Show
      when={supportsTriState()}
      fallback={
        <Show
          when={props.onToggleNodeConnectivity}
          fallback={
            <Show when={props.showFallbackDash}>
              <span class="text-sm text-muted" aria-hidden="true">
                -
              </span>
            </Show>
          }
        >
          <StatusBadge
            isEnabled={
              !alertsDisabled() &&
              !props.globalDisableOfflineFlag &&
              !isRowOfflineDisabled(props.resource)
            }
            disabled={alertsDisabled() || props.globalDisableOfflineFlag || props.readOnly}
            onToggle={() => {
              if (alertsDisabled() || props.globalDisableOfflineFlag || props.readOnly) return;
              props.onToggleNodeConnectivity?.(props.resource.id);
            }}
            titleEnabled="Offline alerts enabled. Click to disable for this resource."
            titleDisabled="Offline alerts disabled. Click to enable for this resource."
            titleWhenDisabled={disabledTitle()}
            ariaLabel={`Offline alerts for ${props.resourceLabel}`}
          />
        </Show>
      }
    >
      <AlertResourceOfflineStateButton
        state={
          alertsDisabled() || hardOfflineDisabled()
            ? 'off'
            : resolveAlertResourceRowOfflineState(
                props.resource,
                props.globalDisableOfflineFlag,
                props.globalOfflineSeverity,
              )
        }
        disabled={alertsDisabled() || hardOfflineDisabled() || props.readOnly}
        onSelect={(next) => props.onSetOfflineState?.(props.resource.id, next)}
        name={`Offline alerts for ${props.resourceLabel}`}
        titleOverride={alertsDisabled() || hardOfflineDisabled() ? disabledTitle() : undefined}
        mobileTouchTarget={props.mobileTouchTarget}
      />
    </Show>
  );
}

export function AlertResourcePostureControl(props: {
  metric: 'backup' | 'snapshot';
  enabled: boolean;
  resourceDisabled: boolean;
  readOnly: boolean;
  resourceLabel: string;
  onToggle: () => void;
}) {
  const titlePrefix = () => (props.metric === 'backup' ? 'Backup' : 'Snapshot');
  return (
    <StatusBadge
      isEnabled={!props.resourceDisabled && props.enabled}
      disabled={props.resourceDisabled || props.readOnly}
      onToggle={() => {
        if (props.resourceDisabled || props.readOnly) return;
        props.onToggle();
      }}
      titleEnabled={`${titlePrefix()} alerts enabled. Click to disable for this resource.`}
      titleDisabled={`${titlePrefix()} alerts disabled. Click to enable for this resource.`}
      titleWhenDisabled={
        props.resourceDisabled
          ? `${titlePrefix()} alerts are off while alerts for this resource are disabled.`
          : undefined
      }
      ariaLabel={`${titlePrefix()} alerts for ${props.resourceLabel}`}
    />
  );
}

export function AlertResourceDelayInput(props: {
  column: string;
  metric: string;
  overrideDelay: number | undefined;
  defaultDelay: number;
  readOnly: boolean;
  layout: 'table' | 'card';
  onChange: (metric: string, value: number | null) => void;
}) {
  const [invalid, setInvalid] = createSignal(false);
  let inputRef: HTMLInputElement | undefined;
  const shownValue = () => (props.overrideDelay !== undefined ? String(props.overrideDelay) : '');

  createEffect(
    on(
      () => [props.overrideDelay, props.defaultDelay] as const,
      () => {
        if (inputRef && (invalid() || document.activeElement !== inputRef)) {
          inputRef.value = shownValue();
        }
        setInvalid(false);
      },
      { defer: true },
    ),
  );

  return (
    <input
      ref={inputRef}
      type="number"
      min="0"
      step="1"
      disabled={props.readOnly}
      aria-label={`${formatAlertResourceColumnLabel(props.column)} alert delay in seconds`}
      aria-invalid={invalid() ? 'true' : undefined}
      title={invalid() ? 'Enter 0 or more seconds' : undefined}
      value={shownValue()}
      placeholder={String(props.defaultDelay)}
      class={`${
        props.layout === 'card' ? 'min-h-11 w-full px-2 py-1 sm:min-h-0' : 'w-16 px-2 py-0.5'
      } rounded-sm border bg-surface text-sm text-center text-base-content focus:outline-hidden focus:ring-1 ${
        invalid()
          ? 'border-red-500 focus:border-red-500 focus:ring-red-500'
          : 'border-border focus:border-blue-500 focus:ring-blue-500'
      } ${props.readOnly ? 'cursor-not-allowed opacity-70' : ''}`.trim()}
      onInput={(event) => {
        if (props.readOnly) return;
        const parsed = parseAlertResourceDelayInput(event.currentTarget.value, props.defaultDelay);
        if (!parsed.valid) {
          setInvalid(true);
          return;
        }
        setInvalid(false);
        props.onChange(props.metric, parsed.value);
      }}
      onBlur={(event) => {
        if (!invalid()) return;
        setInvalid(false);
        event.currentTarget.value = shownValue();
      }}
    />
  );
}

export function AlertResourceMetricValue(props: {
  value: number;
  displayText: string;
  isOverridden: boolean;
  hasActiveAlert: boolean;
}) {
  const isDisabledMetric = () => props.value <= 0;

  return (
    <div
      class={`flex items-center justify-center gap-1 ${isDisabledMetric() ? 'opacity-60' : ''}`.trim()}
      title={isDisabledMetric() ? 'Disabled (no alerts for this metric)' : ''}
    >
      <span
        class={`text-sm ${
          isDisabledMetric()
            ? 'text-muted italic'
            : props.isOverridden
              ? 'text-base-content font-bold'
              : 'text-base-content'
        }`}
      >
        {props.displayText}
      </span>
      <Show when={props.hasActiveAlert}>
        <div class="w-1.5 h-1.5 rounded-full bg-red-500 animate-pulse" title="Active alert" />
      </Show>
    </div>
  );
}
