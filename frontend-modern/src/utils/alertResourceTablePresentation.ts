export const ALERT_RESOURCE_TABLE_EMPTY_STATE = 'No resources available.';
/**
 * Rows and groups whose alerts are off. They stay readable and editable, so
 * they use the muted text colour. Fading the whole row drops it below 4.5:1.
 */
export const ALERT_THRESHOLDS_DIMMED_CLASS = '[&_.text-base-content]:text-muted';
export const ALERT_RESOURCE_TABLE_CUSTOM_BADGE_LABEL = 'Custom';
export const ALERT_RESOURCE_TABLE_METRIC_DISABLED_PLACEHOLDER = 'Off';
export const ALERT_RESOURCE_TABLE_OVERRIDE_NOTE_PLACEHOLDER =
  'Add a note about this override (optional)';
export const ALERT_RESOURCE_TABLE_EDIT_NOTE_PLACEHOLDER = 'Add a note...';
export const ALERT_RESOURCE_TABLE_RESET_FACTORY_DEFAULTS_LABEL = 'Reset to factory defaults';
export const ALERT_RESOURCE_TABLE_REVERT_TO_DEFAULTS_LABEL = 'Revert to defaults';
export const ALERT_RESOURCE_TABLE_ALERT_DELAY_LABEL = 'Alert Delay (s)';
export const ALERT_RESOURCE_TABLE_EDIT_METRIC_TITLE = 'Click to edit this metric';

export type AlertResourceTableOfflineState = 'off' | 'warning' | 'critical';

export const ALERT_RESOURCE_TABLE_OFFLINE_STATE_ORDER: readonly AlertResourceTableOfflineState[] = [
  'off',
  'warning',
  'critical',
];

export const ALERT_RESOURCE_TABLE_METRIC_OFF_TOGGLE_PROPS = {
  labelEnabled: 'On',
  labelDisabled: 'Off',
  titleEnabled: 'Alerts enabled for this metric. Click to turn off.',
  titleDisabled: 'Alerts turned off for this metric. Click to re-enable.',
} as const;

export function getAlertResourceTableEmptyState(emptyMessage?: string) {
  return emptyMessage || ALERT_RESOURCE_TABLE_EMPTY_STATE;
}

export function getAlertResourceTableNoResultsState(title: string) {
  return `No ${title.toLowerCase()} found`;
}

export function getAlertResourceTableMetricPlaceholder(isDisabled: boolean) {
  return isDisabled ? ALERT_RESOURCE_TABLE_METRIC_DISABLED_PLACEHOLDER : '';
}

export function getAlertResourceTableOfflineStatePresentation(
  state: AlertResourceTableOfflineState,
) {
  switch (state) {
    case 'off':
      return {
        label: 'Off',
        className: 'bg-surface-alt text-muted hover:bg-surface-hover',
        title: 'Offline alerts disabled for this resource.',
      } as const;
    case 'warning':
      return {
        label: 'Warn',
        className:
          'bg-blue-50 text-blue-700 hover:bg-blue-100 dark:bg-blue-900/25 dark:text-blue-200 dark:hover:bg-blue-800',
        title: 'Offline alerts will raise warning-level notifications.',
      } as const;
    case 'critical':
    default:
      return {
        label: 'Crit',
        className:
          'bg-red-50 text-red-700 hover:bg-red-100 dark:bg-red-900/25 dark:text-red-200 dark:hover:bg-red-800',
        title: 'Offline alerts will raise critical-level notifications.',
      } as const;
  }
}

export function getAlertResourceTableMetricInputTitle(isDisabled: boolean) {
  return isDisabled
    ? 'Click to enable this metric'
    : 'Use the Off control to disable alerts for this metric';
}
