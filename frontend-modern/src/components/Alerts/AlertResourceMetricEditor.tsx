import { Show, createEffect, createSignal, on } from 'solid-js';
import { StatusBadge } from '@/components/shared/StatusBadge';
import {
  ALERT_RESOURCE_TABLE_METRIC_OFF_TOGGLE_PROPS,
  getAlertResourceTableMetricInputTitle,
  getAlertResourceTableMetricPlaceholder,
} from '@/utils/alertResourceTablePresentation';
import {
  ALERT_RESOURCE_METRIC_OFF_VALUE,
  alertResourceMetricCanBeOff,
  getAlertResourceMetricBounds,
  getAlertResourceMetricStep,
  isAlertResourceMetricOff,
  resolveAlertResourceGlobalDefaultCell,
  resolveAlertResourceMetricEnableValue,
  type AlertResourceGlobalDefaultFallback,
} from './alertResourceTableModel';

interface AlertResourceMetricEditorProps {
  metric: string;
  column: string;
  scope: 'default' | 'override';
  layout: 'table' | 'card';
  value: number | undefined;
  inheritedDefault?: number;
  fallback?: AlertResourceGlobalDefaultFallback;
  onChange: (value: number | undefined) => void;
  /** The resource an override row edits, so its controls say whose they are. */
  resourceName?: string;
  autoFocus?: boolean;
  onFocus?: () => void;
  /** Enter keeps the row's change and closes it. */
  onConfirm?: () => void;
  readOnly?: boolean;
}

/** Numeric threshold editing owns one Off/inherit contract across both layouts. */
export function AlertResourceMetricEditor(props: AlertResourceMetricEditorProps) {
  const bounds = () => getAlertResourceMetricBounds(props.metric);
  const defaultCell = () =>
    resolveAlertResourceGlobalDefaultCell(props.metric, props.value, props.fallback);
  const isDefault = () => props.scope === 'default';
  const isOff = () =>
    isDefault()
      ? defaultCell().isOff
      : isAlertResourceMetricOff(props.value, props.inheritedDefault);
  const follows = () => isDefault() && defaultCell().follows;
  // A thresholds page holds dozens of alike inputs and On/Off badges. Each
  // names its metric, and an override its resource, so assistive tech and
  // voice control can tell them apart; the column header alone is not read
  // when moving between form controls.
  const controlName = () =>
    isDefault()
      ? `${props.column} default`
      : `${props.column} for ${props.resourceName?.trim() || 'this resource'}`;
  const enableValue = () =>
    isDefault()
      ? defaultCell().enableValue
      : resolveAlertResourceMetricEnableValue(props.inheritedDefault, props.metric);

  // A number field takes one keystroke at a time, so typing 150 into a 1-100
  // threshold passes through 1 and 15. Above the range the field saves and
  // shows its maximum at once. Below it nothing is saved, so the field is
  // marked invalid until it loses focus, then shows the threshold it keeps.
  const [outOfRange, setOutOfRange] = createSignal(false);
  let inputRef: HTMLInputElement | undefined;
  const shownValue = () => (isOff() || follows() ? '' : (props.value ?? ''));

  // Clear invalid state on Off/On toggle (whose wrapper prevents blur) or external reset.
  createEffect(
    on(
      () => [props.value, isOff()] as const,
      () => {
        if (!outOfRange()) return;
        setOutOfRange(false);
        if (inputRef) inputRef.value = String(shownValue());
      },
      { defer: true },
    ),
  );

  // A default switched Off and back On returns the threshold it had, not a
  // stock one. The last enabled value is followed, not noted at the click,
  // because one default can show in two tables and go off in the other.
  let valueBeforeOff: number | undefined;
  createEffect(() => {
    if (isDefault() && !isOff()) valueBeforeOff = props.value;
  });
  const toggleOff = () => {
    setOutOfRange(false);
    props.onChange(isOff() ? (valueBeforeOff ?? enableValue()) : ALERT_RESOURCE_METRIC_OFF_VALUE);
  };

  // Enabled fields share one tone; an entry below the range swaps the neutral
  // border and blue focus ring for red ones.
  const enabledTone = () =>
    outOfRange()
      ? 'border-red-500 bg-surface text-base-content focus:outline-hidden focus:border-red-500 focus:ring-1 focus:ring-red-500'
      : 'border-border bg-surface text-base-content focus:outline-hidden focus:border-blue-500 focus:ring-1 focus:ring-blue-500';

  const inputClass = () => {
    if (props.layout === 'card') {
      return isDefault()
        ? `min-h-11 w-full rounded-sm border p-1 text-center text-sm sm:min-h-0 ${isOff() ? 'border-border bg-surface-hover text-muted' : enabledTone()}`
        : `min-h-11 w-16 text-right text-xs p-1 rounded-sm border ${enabledTone()}`;
    }
    return `${follows() && !isOff() ? 'w-20' : 'w-16'} px-2 py-0.5 text-sm text-center border rounded ${
      isOff() ? 'border-border bg-surface-alt text-muted' : enabledTone()
    }`;
  };

  return (
    <div
      // In a table row the 26px input overhangs by 2px each way, so it does
      // not set a 35px row beside the 33px rows of the other tables.
      class={`flex items-center gap-1.5 ${props.layout === 'card' ? '[&_button]:min-h-11' : '-my-0.5 justify-center'} ${isDefault() ? 'w-full' : ''}`}
    >
      <div class={`relative ${props.layout === 'card' && isDefault() ? 'flex-1 min-w-0' : ''}`}>
        <input
          ref={(input) => {
            inputRef = input;
            queueMicrotask(() => {
              if (!props.autoFocus || !input.isConnected) return;
              input.focus();
              input.select();
            });
          }}
          type="number"
          aria-label={controlName()}
          aria-invalid={outOfRange() ? 'true' : undefined}
          onFocus={props.onFocus}
          min={bounds().min}
          max={bounds().max}
          step={getAlertResourceMetricStep(props.metric)}
          value={shownValue()}
          placeholder={
            follows() && !isOff()
              ? props.fallback?.label
              : getAlertResourceTableMetricPlaceholder(isOff())
          }
          title={
            outOfRange()
              ? `Enter ${bounds().min} to ${bounds().max}`
              : follows()
                ? props.fallback?.title
                : getAlertResourceTableMetricInputTitle(isOff())
          }
          disabled={Boolean(props.readOnly) || (isDefault() && isOff())}
          class={`${inputClass()} ${props.readOnly ? 'cursor-not-allowed opacity-70' : ''}`.trim()}
          onInput={(event) => {
            if (props.readOnly) return;
            const raw = event.currentTarget.value;
            // Clearing an override inherits. A blank global default is mid-edit,
            // and shows the threshold it keeps once it loses focus.
            if (raw === '') {
              setOutOfRange(false);
              if (!isDefault()) props.onChange(undefined);
              return;
            }
            const value = parseFloat(raw);
            if (!Number.isFinite(value)) return;
            const { min, max } = bounds();
            setOutOfRange(value < min);
            if (value < min) return;
            if (value > max) event.currentTarget.value = String(max);
            props.onChange(Math.min(value, max));
          }}
          onKeyDown={(event) => {
            if (event.key !== 'Enter' || !props.onConfirm || outOfRange()) return;
            event.preventDefault();
            props.onConfirm();
          }}
          onBlur={(event) => {
            if (!outOfRange() && !(isDefault() && event.currentTarget.value === '')) return;
            setOutOfRange(false);
            event.currentTarget.value = String(shownValue());
          }}
        />
        <Show when={!props.readOnly && isDefault() && isOff()}>
          <button
            type="button"
            class="absolute inset-0 w-full rounded-sm cursor-pointer focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-400"
            onClick={toggleOff}
            title={getAlertResourceTableMetricInputTitle(true)}
            aria-label={`Enable ${props.column} default`}
          />
        </Show>
      </div>
      <Show when={alertResourceMetricCanBeOff(props.metric)}>
        <div onMouseDown={(event) => event.preventDefault()}>
          <StatusBadge
            isEnabled={!isOff()}
            disabled={props.readOnly}
            onToggle={() => {
              if (props.readOnly) return;
              toggleOff();
            }}
            {...ALERT_RESOURCE_TABLE_METRIC_OFF_TOGGLE_PROPS}
            titleWhenDisabled={props.readOnly ? 'Read-only session' : undefined}
            ariaLabel={`${controlName()} alerts`}
          />
        </div>
      </Show>
    </div>
  );
}
