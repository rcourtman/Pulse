import { For, type Accessor } from 'solid-js';
import { t } from '@/i18n';
import { INCIDENT_EVENT_TYPES } from '@/features/alerts/types';
import {
  getAlertTimelineEventTypeLabel,
  getAlertTimelineFilterLabel,
  getAlertTimelineQuickFilterLabel,
  getAlertTimelineSelectionLabel,
} from '@/utils/alertOverviewPresentation';
import {
  getAlertIncidentEventFilterChipClass,
  getAlertIncidentEventFilterContainerClass,
  getAlertIncidentEventFilterLabelClass,
  type AlertIncidentEventFilterVariant,
} from '@/utils/alertIncidentPresentation';

interface IncidentEventFiltersProps {
  filters: Accessor<Set<string>>;
  setFilters: (next: Set<string>) => void;
  variant: AlertIncidentEventFilterVariant;
  showQuickSelection?: boolean;
  summaryRef?: (element: HTMLElement) => void;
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
    <details class="open:space-y-1.5">
      <summary
        ref={(element) => props.summaryRef?.(element)}
        class="cursor-pointer rounded-sm px-1 py-3.5 text-xs text-muted hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:py-1"
      >
        <span class={getAlertIncidentEventFilterLabelClass(props.variant)}>
          {getAlertTimelineFilterLabel(props.variant)}
        </span>{' '}
        <span class="font-medium text-base-content">
          {getAlertTimelineSelectionLabel(INCIDENT_EVENT_TYPES, props.filters())}
        </span>
      </summary>
      <div
        role="group"
        aria-label={t('alerts.timeline.filterGroup')}
        class={getAlertIncidentEventFilterContainerClass(props.variant)}
      >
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
                    : 'px-2 py-0.5 rounded-sm border border-border text-muted hover:bg-surface-hover'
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
    </details>
  );
}

export function IncidentEventFilterReset(props: { onShowAll: () => void }) {
  return (
    <div class="flex flex-wrap items-center gap-2">
      <p class="text-xs text-muted">{t('alerts.timeline.filterEmpty')}</p>
      <button
        type="button"
        class="inline-flex min-h-11 items-center rounded-md border border-border bg-surface px-2.5 py-1 text-xs font-medium text-blue-700 transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300"
        onClick={() => props.onShowAll()}
      >
        {t('alerts.timeline.showAll')}
      </button>
    </div>
  );
}
