import { Show } from 'solid-js';
import {
  getAlertResourceTableOfflineStatePresentation,
  type AlertResourceTableOfflineState,
} from '@/utils/alertResourceTablePresentation';
import { nextAlertResourceOfflineState } from './alertResourceTableModel';

export function AlertResourceOfflineStateButton(props: {
  state: AlertResourceTableOfflineState;
  disabled: boolean;
  onSelect: (next: AlertResourceTableOfflineState) => void;
  /** What the button sets; its visible state word ends the accessible name. */
  name: string;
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
      title={config().title}
      aria-label={`${props.name}: ${config().label}`}
    >
      {config().label}
    </button>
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
