import { For, type Accessor } from 'solid-js';
import { INCIDENT_EVENT_TYPES } from '@/features/alerts/types';
import {
  getAlertTimelineEventTypeLabel,
  getAlertTimelineFilterLabel,
  getAlertTimelineQuickFilterLabel,
} from '@/utils/alertOverviewPresentation';
import {
  getAlertIncidentEventFilterActionButtonClass,
  getAlertIncidentEventFilterChipClass,
  getAlertIncidentEventFilterContainerClass,
  getAlertIncidentEventFilterLabelClass,
  type AlertIncidentEventFilterVariant,
} from '@/utils/alertIncidentPresentation';

export interface IncidentEventFiltersProps {
  filters: Accessor<Set<string>>;
  setFilters: (next: Set<string>) => void;
  variant: AlertIncidentEventFilterVariant;
  showQuickSelection?: boolean;
}

export function IncidentEventFilters(props: IncidentEventFiltersProps) {
  const toggleFilter = (type: (typeof INCIDENT_EVENT_TYPES)[number]) => {
    const next = new Set(props.filters());
    if (next.has(type)) {
      next.delete(type);
    } else {
      next.add(type);
    }
    props.setFilters(next);
  };

  const quickSelectionActions = [
    { id: 'all', label: () => getAlertTimelineQuickFilterLabel('all') },
    { id: 'none', label: () => getAlertTimelineQuickFilterLabel('none') },
  ] as const;

  const allSelected = () => INCIDENT_EVENT_TYPES.every((type) => props.filters().has(type));
  const noneSelected = () => props.filters().size === 0;

  return (
    <div
      role="group"
      aria-label="Filter timeline events"
      class={getAlertIncidentEventFilterContainerClass(props.variant)}
    >
      <span class={getAlertIncidentEventFilterLabelClass(props.variant)}>
        {getAlertTimelineFilterLabel(props.variant)}
      </span>
      <For each={props.showQuickSelection ? quickSelectionActions : []}>
        {(action) => {
          const isActive = () => (action.id === 'all' ? allSelected() : noneSelected());
          return (
            <button
              type="button"
              aria-pressed={isActive()}
              class={`${
                isActive()
                  ? getAlertIncidentEventFilterChipClass(true, props.variant)
                  : getAlertIncidentEventFilterActionButtonClass()
              } min-h-11 text-[10px] font-medium focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0`}
              onClick={() =>
                props.setFilters(action.id === 'all' ? new Set(INCIDENT_EVENT_TYPES) : new Set())
              }
            >
              {action.label()}
            </button>
          );
        }}
      </For>
      <For each={INCIDENT_EVENT_TYPES}>
        {(type) => {
          const selected = () => props.filters().has(type);
          return (
            <button
              type="button"
              aria-pressed={selected()}
              class={`${getAlertIncidentEventFilterChipClass(selected(), props.variant)} min-h-11 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0`}
              onClick={() => toggleFilter(type)}
            >
              {getAlertTimelineEventTypeLabel(type)}
            </button>
          );
        }}
      </For>
    </div>
  );
}
