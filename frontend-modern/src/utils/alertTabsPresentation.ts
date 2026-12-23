import { t } from '@/i18n';
import type { AlertTab } from '@/features/alerts/types';

interface AlertTabPresentationOptions {
  isActive: boolean;
  isDisabled: boolean;
  collapsed?: boolean;
}

interface AlertTabGroup {
  id: 'status' | 'configuration';
  label: string;
  items: { id: AlertTab; label: string }[];
}

export const ALERT_TAB_GROUP_STATUS_LABEL = 'Status';
export const ALERT_TAB_GROUP_CONFIGURATION_LABEL = 'Configuration';
export const ALERT_TAB_OVERVIEW_LABEL = 'Overview';
export const ALERT_TAB_HISTORY_LABEL = 'History';
export const ALERT_TAB_ACTIONS_LABEL = 'Actions';
export const ALERT_TAB_THRESHOLDS_LABEL = 'Thresholds';
export const ALERT_TAB_DESTINATIONS_LABEL = 'Notifications';
export const ALERT_TAB_SCHEDULE_LABEL = 'Schedule';

function getLocalizedAlertTabGroups(): AlertTabGroup[] {
  return [
    {
      id: 'status',
      label: t('alerts.tabs.group.status'),
      items: [
        { id: 'overview', label: t('alerts.tabs.overview') },
        { id: 'history', label: t('alerts.tabs.history') },
        { id: 'actions', label: t('alerts.tabs.actions') },
      ],
    },
    {
      id: 'configuration',
      label: t('alerts.tabs.group.configuration'),
      items: [
        { id: 'thresholds', label: t('alerts.tabs.thresholds') },
        { id: 'destinations', label: t('alerts.tabs.destinations') },
        { id: 'schedule', label: t('alerts.tabs.schedule') },
      ],
    },
  ];
}

export function isAlertsPolicyConfigurationTab(tab: AlertTab): boolean {
  return tab === 'thresholds' || tab === 'schedule';
}

export function isAlertsDestinationsTab(tab: AlertTab): boolean {
  return tab === 'destinations';
}

export function isAlertsConfigurationTab(tab: AlertTab): boolean {
  return isAlertsPolicyConfigurationTab(tab) || isAlertsDestinationsTab(tab);
}

export function getAlertsTabGroups(options?: {
  readOnly?: boolean;
  canConfigure?: boolean;
  canConfigurePolicy?: boolean;
  canConfigureDestinations?: boolean;
  canReviewActions?: boolean;
}): AlertTabGroup[] {
  const groups = getLocalizedAlertTabGroups();
  const canConfigure = !options?.readOnly && options?.canConfigure !== false;
  const canConfigurePolicy = canConfigure && options?.canConfigurePolicy !== false;
  const canConfigureDestinations = canConfigure && options?.canConfigureDestinations !== false;

  return groups
    .map((group) => {
      if (group.id !== 'configuration') {
        return {
          ...group,
          items: group.items.filter(
            (item) => item.id !== 'actions' || options?.canReviewActions !== false,
          ),
        };
      }
      const items = group.items.filter((item) =>
        isAlertsDestinationsTab(item.id) ? canConfigureDestinations : canConfigurePolicy,
      );
      return {
        ...group,
        items,
      };
    })
    .filter((group) => group.items.length > 0);
}

export function getAlertsSidebarTabClass({
  isActive,
  isDisabled,
  collapsed = false,
}: AlertTabPresentationOptions): string {
  const layout = collapsed ? 'justify-center px-2 py-2.5' : 'gap-2.5 px-3 py-2';
  const tone = isDisabled
    ? 'cursor-not-allowed bg-surface-alt text-muted'
    : isActive
      ? 'bg-blue-50 text-blue-600 dark:bg-blue-900/25 dark:text-blue-200'
      : 'hover:bg-surface-hover hover:text-base-content';
  return `flex w-full items-center rounded-md text-sm font-medium transition-colors ${layout} ${tone}`;
}

export function getAlertsMobileTabClass({
  isActive,
  isDisabled,
}: AlertTabPresentationOptions): string {
  const tone = isDisabled
    ? 'cursor-not-allowed bg-surface-alt text-muted'
    : isActive
      ? 'bg-surface text-base-content shadow-xs'
      : 'text-muted hover:text-base-content';
  return `shrink-0 whitespace-nowrap rounded-md px-3 py-1.5 text-[11px] font-medium transition-all sm:flex-1 sm:min-w-0 sm:px-4 sm:py-2 sm:text-xs ${tone}`;
}

export function getAlertsTabTitle({
  isDisabled,
  collapsed = false,
  label,
}: {
  isDisabled: boolean;
  collapsed?: boolean;
  label: string;
}): string | undefined {
  if (isDisabled) {
    return t('alerts.tabs.disabledTitle');
  }
  if (collapsed) {
    return label;
  }
  return undefined;
}
