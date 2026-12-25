import CalendarRangeIcon from 'lucide-solid/icons/calendar-range';
import { For, Show, createSignal, createUniqueId, type Accessor, type Component } from 'solid-js';

import { type HistoryTimeRange } from '@/api/charts';
import { filterSelectClass } from '@/components/shared/FilterToolbar';
import { FormSelect } from '@/components/shared/FormSelect';
import {
  HISTORY_CHART_RANGES,
  formatHistoryRangeOptionLabel,
} from '@/components/shared/historyChartModel';

export interface HistoryWindowControl {
  toggleCount: Accessor<number>;
  editorOpen: Accessor<boolean>;
  setEditorOpen: (open: boolean) => void;
  canSelect: Accessor<boolean>;
  setCanSelect: (canSelect: boolean) => void;
  editorId: string;
  toggle: () => void;
  triggerRef?: HTMLButtonElement;
}

export function createHistoryWindowControl(): HistoryWindowControl {
  const [toggleCount, setToggleCount] = createSignal(0);
  const [editorOpen, setEditorOpen] = createSignal(false);
  const [canSelect, setCanSelect] = createSignal(true);
  const editorId = `guest-history-window-${createUniqueId()}`;
  return {
    toggleCount,
    editorOpen,
    setEditorOpen,
    canSelect,
    setCanSelect,
    editorId,
    toggle: () => setToggleCount((n) => n + 1),
  };
}

interface GuestDrawerHistoryRangeSelectProps {
  onRangeChange: (range: HistoryTimeRange) => void;
  range: HistoryTimeRange;
  class?: string;
  windowControl?: HistoryWindowControl;
}

export const GuestDrawerHistoryRangeSelect: Component<GuestDrawerHistoryRangeSelectProps> = (
  props,
) => {
  // Created once: a getter prop would mint a new id on every read, splitting
  // the label from its select.
  const id = `guest-history-range-${createUniqueId()}`;
  const selectControl = () => (
    <FormSelect
      id={id}
      label="History range"
      labelClass="sr-only"
      fieldBaseClass="contents"
      selectBaseClass={`${filterSelectClass} compact-select h-7 min-h-9 py-0 text-[11px] sm:min-h-0`}
      selectClass={props.windowControl ? undefined : props.class}
      data-testid="guest-history-range-control"
      value={props.range}
      onChange={(event) => props.onRangeChange(event.currentTarget.value as HistoryTimeRange)}
    >
      <For each={HISTORY_CHART_RANGES}>
        {(option) => <option value={option}>{formatHistoryRangeOptionLabel(option)}</option>}
      </For>
    </FormSelect>
  );

  return (
    <Show when={props.windowControl} fallback={selectControl()}>
      {(control) => (
        <div class={`inline-flex items-center gap-1 ${props.class ?? ''}`.trim()}>
          {selectControl()}
          <Show when={control().canSelect()}>
            <button
              ref={(el) => {
                control().triggerRef = el;
              }}
              type="button"
              data-testid="guest-history-select-window"
              aria-label="Select time window"
              title="Select time window"
              aria-expanded={control().editorOpen()}
              aria-controls={control().editorId}
              onClick={() => control().toggle()}
              onKeyDown={(event) => {
                if (event.key === 'Escape' && control().editorOpen()) {
                  event.preventDefault();
                  event.stopPropagation();
                  control().toggle();
                }
              }}
              class={`inline-flex h-9 w-9 shrink-0 cursor-pointer items-center justify-center rounded-md border text-muted transition-colors focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:h-7 sm:w-7 ${
                control().editorOpen()
                  ? 'border-blue-500/60 bg-blue-500/10 text-base-content'
                  : 'border-border bg-surface hover:bg-surface-hover hover:text-base-content'
              }`}
            >
              <CalendarRangeIcon class="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          </Show>
        </div>
      )}
    </Show>
  );
};
