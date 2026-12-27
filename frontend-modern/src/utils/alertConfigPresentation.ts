import { getAllFilterOptionLabel } from '@/components/shared/filterOptionPresentation';

export const ALERT_CONFIG_UNSAVED_CHANGES = 'You have unsaved changes';
export const ALERT_CONFIG_SAVE_CHANGES = 'Save Changes';
const ALERT_CONFIG_SAVING = 'Saving…';
const ALERT_CONFIG_NEWER_CHANGES_UNSAVED =
  'Settings from this save were accepted. Your newer changes are still unsaved.';
export const ALERT_CONFIG_RESET_DEFAULTS = 'Reset to defaults';
export const ALERT_CONFIG_RESET_DEFAULTS_TITLE =
  'Restore quiet hours, cooldown, grouping, delivery, and escalation settings to their defaults';
const ALERT_CONFIG_LEAVE_CONFIRMATION =
  'You have unsaved changes that will be lost. Discard changes and leave?';

export const ALERT_CONFIG_SCHEDULING_TITLE = 'Alert scheduling';
export const ALERT_CONFIG_SCHEDULING_DESCRIPTION = 'Configure when and how alerts are delivered';
export const ALERT_CONFIG_QUIET_HOURS_TITLE = 'Quiet hours';
export const ALERT_CONFIG_QUIET_HOURS_DESCRIPTION =
  'Pause non-critical alerts during specific times.';
export const ALERT_CONFIG_QUIET_HOURS_START_TIME_LABEL = 'Start time';
export const ALERT_CONFIG_QUIET_HOURS_END_TIME_LABEL = 'End time';
export const ALERT_CONFIG_QUIET_HOURS_TIMEZONE_LABEL = 'Timezone';
export const ALERT_CONFIG_COOLDOWN_TITLE = 'Alert cooldown';
export const ALERT_CONFIG_COOLDOWN_DESCRIPTION = 'How often open alerts repeat.';
export const ALERT_CONFIG_COOLDOWN_PERIOD_LABEL = 'Cooldown period';
export const ALERT_CONFIG_COOLDOWN_PERIOD_SUFFIX = 'minutes';
export const ALERT_CONFIG_COOLDOWN_PERIOD_HELP =
  'Minimum time before an open usage or temperature alert is sent again. Other alerts, such as RAID or a host that is offline, are sent once';
export const ALERT_CONFIG_COOLDOWN_PERIOD_RANGE_HINT = 'Allowed range: 5–120 minutes.';
export const ALERT_CONFIG_COOLDOWN_MAX_ALERTS_LABEL = 'Max alerts / hour';
export const ALERT_CONFIG_COOLDOWN_MAX_ALERTS_SUFFIX = 'alerts';
export const ALERT_CONFIG_COOLDOWN_MAX_ALERTS_HELP = 'Per workload/metric combination';
export const ALERT_CONFIG_COOLDOWN_MAX_ALERTS_RANGE_HINT = 'Allowed range: 1–10 alerts per hour.';
export const ALERT_CONFIG_GROUPING_TITLE = 'Smart grouping';
export const ALERT_CONFIG_GROUPING_DESCRIPTION = 'Bundle similar alerts together.';
export const ALERT_CONFIG_GROUPING_WINDOW_LABEL = 'Grouping window';
export const ALERT_CONFIG_GROUPING_WINDOW_HELP =
  'Alerts within this window are grouped together. Set to 0 to send immediately.';
export const ALERT_CONFIG_GROUPING_STRATEGY_LABEL = 'Grouping strategy';
export const ALERT_CONFIG_GROUPING_BY_NODE = 'By node';
export const ALERT_CONFIG_GROUPING_BY_GUEST = 'By workload';
const ALERT_CONFIG_QUIET_HOUR_SUPPRESS_OPTIONS = [
  {
    key: 'performance',
    label: 'Performance alerts',
    description: 'CPU, memory, disk, network, temperature, and sensor thresholds stay quiet.',
  },
  {
    key: 'storage',
    label: 'Storage alerts',
    description: 'Silence storage usage, disk health, RAID, ZFS, backup age, and snapshot age.',
  },
  {
    key: 'offline',
    label: 'Offline & power state',
    description: 'Skip connectivity and powered-off alerts during backups.',
  },
] as const;
export const ALERT_CONFIG_RECOVERY_TITLE = 'Recovery notifications';
export const ALERT_CONFIG_RECOVERY_DESCRIPTION =
  'Send a follow-up when an alert returns to normal.';
export const ALERT_CONFIG_ESCALATION_TITLE = 'Alert escalation';
export const ALERT_CONFIG_ESCALATION_DESCRIPTION =
  'Notify additional contacts for persistent issues.';
export const ALERT_CONFIG_DELIVERY_TITLE = 'Initial delivery';
export const ALERT_CONFIG_DELIVERY_DESCRIPTION =
  'Choose where firing and recovery notifications are sent.';
export const ALERT_CONFIG_DELIVERY_TARGET_LABEL = 'Send initial alerts to';
export const ALERT_CONFIG_DELIVERY_HELP =
  'Escalation levels can use a different destination for persistent alerts.';
export const ALERT_CONFIG_DELIVERY_SWITCH_ALL_LABEL = 'Switch to All channels';
export const ALERT_CONFIG_DELIVERY_OPEN_NOTIFICATIONS_LABEL = 'Open Notifications';
const ALERT_CONFIG_SUMMARY_QUIET_HOURS_PREFIX = '• Quiet hours active from';
const ALERT_CONFIG_SUMMARY_SUPPRESSING_PREFIX = '• Suppressing';
const ALERT_CONFIG_SUMMARY_SUPPRESSING_SUFFIX = 'during quiet hours';
const ALERT_CONFIG_SUMMARY_COOLDOWN_SUFFIX = 'alerts per hour';
export const ALERT_CONFIG_SUMMARY_GROUPING_PREFIX = '• Grouping alerts within';
export const ALERT_CONFIG_SUMMARY_RECOVERY = '• Recovery notifications enabled when alerts clear';
export const ALERT_CONFIG_RECOVERY_HELP =
  'Sends on the same channels as live alerts to confirm when a condition clears.';
const ALERT_CONFIG_ESCALATION_HELP = 'Define escalation levels for unresolved alerts:';
export const ALERT_CONFIG_ESCALATION_AFTER_LABEL = 'After';
export const ALERT_CONFIG_ESCALATION_NOTIFY_LABEL = 'Notify';
export const ALERT_CONFIG_ESCALATION_DESTINATIONS_HELP =
  'Choose the exact destinations for this level. Disabled destinations remain selected but will not receive alerts until they are enabled.';
export const ALERT_CONFIG_ESCALATION_DESTINATION_DISABLED = 'disabled';
export const ALERT_CONFIG_ESCALATION_DESTINATION_REMOVED = 'removed';
export const ALERT_CONFIG_ESCALATION_DESTINATION_UNAVAILABLE = 'Unavailable destination';
export const ALERT_CONFIG_ESCALATION_USE_ENABLED_LABEL = 'Use enabled destinations';
export const ALERT_CONFIG_ESCALATION_REMOVE_UNAVAILABLE_LABEL = 'Remove unavailable';
export const ALERT_CONFIG_ESCALATION_DESTINATIONS_LOADING_HELP =
  'Loading notification destinations… Existing escalation targets are preserved.';
export const ALERT_CONFIG_ESCALATION_DESTINATIONS_LOAD_ERROR_HELP =
  'Notification destinations could not be loaded. Reload settings to edit exact targets. Existing escalation targets are preserved.';
export const ALERT_CONFIG_ESCALATION_REPEAT_LABEL = 'Repeat critical escalation until acknowledged';
export const ALERT_CONFIG_ESCALATION_REPEAT_HELP =
  'After the final level, repeat critical alerts at this interval. Repeats stop when the alert is acknowledged, resolved, snoozed, or notifications are paused.';
export const ALERT_CONFIG_ESCALATION_REPEAT_EVERY_LABEL = 'Repeat every';
export const ALERT_CONFIG_ESCALATION_MINUTES_SUFFIX = 'min';
export const ALERT_CONFIG_ESCALATION_NOTIFY_EMAIL = 'Email';
export const ALERT_CONFIG_ESCALATION_NOTIFY_WEBHOOKS = 'Webhooks';
export const ALERT_CONFIG_ESCALATION_NOTIFY_APPRISE = 'Apprise';
export const ALERT_CONFIG_ESCALATION_NOTIFY_ALL = getAllFilterOptionLabel('channels');
const ALERT_CONFIG_ESCALATION_REMOVE_TITLE = 'Remove escalation level';
export const ALERT_CONFIG_ESCALATION_ADD_LABEL = 'Add Escalation Level';
export const ALERT_CONFIG_ESCALATION_SORT_LABEL = 'Sort levels by delay';
export const ALERT_CONFIG_ESCALATION_DELAY_RANGE_HINT = '5–180 min';
export const ALERT_CONFIG_ESCALATION_EMPTY_WARNING =
  'No escalation levels configured yet. Add at least one level below or disable escalation.';
export const ALERT_CONFIG_ESCALATION_NO_DESTINATIONS_HELP =
  'No notification destinations are configured yet. Add a destination in Notifications to target specific channels.';
export const ALERT_CONFIG_ESCALATION_ALL_DISABLED_WARNING =
  'All selected destinations for this level are currently disabled, so this level will not send notifications until one is enabled.';
export const ALERT_CONFIG_ESCALATION_ALL_REMOVED_WARNING =
  'All selected destinations for this level have been removed, so this level will not send notifications.';
export const ALERT_CONFIG_ESCALATION_ALL_DISABLED_OR_REMOVED_WARNING =
  'All selected destinations for this level are disabled or removed, so this level will not send notifications until an enabled destination is selected.';
export const ALERT_CONFIG_SUMMARY_TITLE = 'Configuration summary';
export const ALERT_CONFIG_SUMMARY_DESCRIPTION = 'Preview of the active schedule settings.';
export const ALERT_CONFIG_SUMMARY_ESCALATION_EMPTY =
  '• Escalation enabled, but no levels configured — add a level or disable escalation.';
export const ALERT_CONFIG_SUMMARY_GROUPING_IMMEDIATE =
  '• Grouping window set to 0 min — alerts send immediately';
export const ALERT_CONFIG_SUMMARY_ALL_DISABLED =
  '• All notification controls are disabled - alerts will be sent immediately';
export const ALERT_CONFIG_DISCARDED_SUCCESS = 'Changes discarded';
export const ALERT_CONFIG_RELOAD_FAILURE = 'Failed to reload configuration';
const ALERT_CONFIG_LOAD_ERROR =
  'Saved alert settings could not be loaded. Reload them before editing or saving.';
const ALERT_CONFIG_LOADING = 'Loading saved alert settings…';
const ALERT_CONFIG_RELOAD_LABEL = 'Reload settings';
export const ALERT_CONFIG_SAVE_SUCCESS = 'Configuration saved successfully!';
export const ALERT_CONFIG_SAVE_FAILURE = 'Failed to save configuration';
export const ALERT_CONFIG_DISCARD_LABEL = 'Discard';
export const ALERT_CONFIG_DISCARDING_LABEL = 'Discarding...';

export const ALERT_CONFIG_TOGGLE_ENABLED = 'Enabled';
export const ALERT_CONFIG_TOGGLE_DISABLED = 'Disabled';

export function getBackupAlertPreviewLabel(count: number): string {
  return count === 1
    ? 'Saving raises 1 backup or snapshot alert straight away.'
    : `Saving raises ${count.toLocaleString()} backup and snapshot alerts straight away.`;
}

export function getAlertConfigUnsavedChangesLabel() {
  return ALERT_CONFIG_UNSAVED_CHANGES;
}

export function getAlertConfigLoadError() {
  return ALERT_CONFIG_LOAD_ERROR;
}

export function getAlertConfigLoadingLabel() {
  return ALERT_CONFIG_LOADING;
}

export function getAlertConfigReloadLabel() {
  return ALERT_CONFIG_RELOAD_LABEL;
}

export function getAlertConfigSaveChangesLabel(isSaving = false) {
  return isSaving ? ALERT_CONFIG_SAVING : ALERT_CONFIG_SAVE_CHANGES;
}

export function getAlertConfigResetDefaultsLabel() {
  return ALERT_CONFIG_RESET_DEFAULTS;
}

export function getAlertConfigResetDefaultsTitle() {
  return ALERT_CONFIG_RESET_DEFAULTS_TITLE;
}

export const isAlertsConfigurationPath = (pathname: string): boolean => {
  const normalized = pathname.replace(/\/+$/, '');
  return (
    normalized === '/alerts/thresholds' ||
    normalized.startsWith('/alerts/thresholds/') ||
    normalized === '/alerts/custom-rules' ||
    normalized === '/alerts/notifications' ||
    normalized === '/alerts/destinations' ||
    normalized === '/alerts/schedule'
  );
};

/**
 * Whether leaving with unsaved alert settings needs confirmation. Switching
 * between the Alerts configuration tabs (Thresholds, Notifications, Schedule)
 * or narrowing with `?q=` / `#section` keeps `AlertsConfigurationSurface`
 * mounted and preserves every unsaved edit, so only leaving the configuration
 * surface asks.
 */
export function shouldConfirmAlertsLeave(
  to: string | number,
  fromPathname: string,
  hasUnsavedChanges: boolean,
  hasUnsavedWebhookDraft = false,
): boolean {
  if (!hasUnsavedChanges && !hasUnsavedWebhookDraft) return false;
  if (typeof to !== 'string') return true;
  const targetPathname = to.split(/[?#]/)[0];
  if (targetPathname === fromPathname) return false;
  // Other configuration tabs keep the page's edits, but not an open webhook form.
  if (hasUnsavedWebhookDraft) return true;
  return !(isAlertsConfigurationPath(fromPathname) && isAlertsConfigurationPath(targetPathname));
}

export function getAlertConfigLeaveConfirmation() {
  return ALERT_CONFIG_LEAVE_CONFIRMATION;
}

export function getAlertConfigToggleStatusLabel(enabled: boolean) {
  return enabled ? ALERT_CONFIG_TOGGLE_ENABLED : ALERT_CONFIG_TOGGLE_DISABLED;
}

const QUIET_DAY_SHORT_LABELS: ReadonlyArray<{
  key: 'monday' | 'tuesday' | 'wednesday' | 'thursday' | 'friday' | 'saturday' | 'sunday';
  label: string;
}> = [
  { key: 'monday', label: 'Mon' },
  { key: 'tuesday', label: 'Tue' },
  { key: 'wednesday', label: 'Wed' },
  { key: 'thursday', label: 'Thu' },
  { key: 'friday', label: 'Fri' },
  { key: 'saturday', label: 'Sat' },
  { key: 'sunday', label: 'Sun' },
];

export function formatAlertQuietHoursDays(
  days:
    | Partial<
        Record<
          'monday' | 'tuesday' | 'wednesday' | 'thursday' | 'friday' | 'saturday' | 'sunday',
          boolean
        >
      >
    | undefined,
): string | null {
  if (!days) return null;
  const selected = QUIET_DAY_SHORT_LABELS.filter((day) => Boolean(days[day.key]));
  if (selected.length === 0) return null;
  if (selected.length === QUIET_DAY_SHORT_LABELS.length) return 'Every day';
  const weekdaysSelected =
    Boolean(days.monday) &&
    Boolean(days.tuesday) &&
    Boolean(days.wednesday) &&
    Boolean(days.thursday) &&
    Boolean(days.friday) &&
    !days.saturday &&
    !days.sunday;
  if (weekdaysSelected) return 'Weekdays (Mon–Fri)';
  const weekendsSelected =
    !days.monday &&
    !days.tuesday &&
    !days.wednesday &&
    !days.thursday &&
    !days.friday &&
    Boolean(days.saturday) &&
    Boolean(days.sunday);
  if (weekendsSelected) return 'Weekends (Sat–Sun)';
  return selected.map((day) => day.label).join(', ');
}

export function getAlertConfigSummaryQuietHours(
  start: string,
  end: string,
  timezone: string,
  daysSummary?: string | null,
) {
  const base = `${ALERT_CONFIG_SUMMARY_QUIET_HOURS_PREFIX} ${start} to ${end} (${timezone})`;
  return daysSummary ? `${base} · ${daysSummary}` : base;
}

export function getAlertConfigSummarySuppressing(items: string[]) {
  return `${ALERT_CONFIG_SUMMARY_SUPPRESSING_PREFIX} ${items.join(', ')} ${ALERT_CONFIG_SUMMARY_SUPPRESSING_SUFFIX}`;
}

export function getAlertConfigSummaryCooldown(minutes: number, maxAlerts: number) {
  return `• ${minutes} minute cooldown between alerts, max ${maxAlerts} ${ALERT_CONFIG_SUMMARY_COOLDOWN_SUFFIX}`;
}

const splitGroupingWindow = (windowMinutes: number) => {
  const totalSeconds = Math.round(windowMinutes * 60);
  return { minutes: Math.floor(totalSeconds / 60), seconds: totalSeconds % 60 };
};

export function getAlertConfigGroupingWindowValueText(windowMinutes: number) {
  if (windowMinutes <= 0) return '0 minutes (send immediately)';
  const { minutes, seconds } = splitGroupingWindow(windowMinutes);
  return [
    minutes > 0 && `${minutes} ${minutes === 1 ? 'minute' : 'minutes'}`,
    seconds > 0 && `${seconds} ${seconds === 1 ? 'second' : 'seconds'}`,
  ]
    .filter(Boolean)
    .join(' ');
}

export function getAlertConfigGroupingWindowBadge(windowMinutes: number) {
  if (windowMinutes <= 0) return 'Immediate';
  const { minutes, seconds } = splitGroupingWindow(windowMinutes);
  return [minutes > 0 && `${minutes} min`, seconds > 0 && `${seconds} sec`]
    .filter(Boolean)
    .join(' ');
}

export function getAlertConfigSummaryGrouping(
  windowMinutes: number,
  byNode: boolean,
  byGuest: boolean,
) {
  if (windowMinutes <= 0) {
    return ALERT_CONFIG_SUMMARY_GROUPING_IMMEDIATE;
  }
  const { minutes, seconds } = splitGroupingWindow(windowMinutes);
  const length = [minutes > 0 && `${minutes} minute`, seconds > 0 && `${seconds} second`]
    .filter(Boolean)
    .join(' ');
  const unit = windowMinutes === 1 ? 'window' : 'windows';
  const groupingTargets = [byNode && 'node', byGuest && 'workload'].filter(Boolean).join(' and ');
  return groupingTargets
    ? `${ALERT_CONFIG_SUMMARY_GROUPING_PREFIX} ${length} ${unit} by ${groupingTargets}`
    : `${ALERT_CONFIG_SUMMARY_GROUPING_PREFIX} ${length} ${unit}`;
}

export function getAlertConfigSummaryRecoveryEnabled() {
  return ALERT_CONFIG_SUMMARY_RECOVERY;
}

export function getAlertConfigSummaryEscalation(
  levelCount: number,
  options?: {
    delaysMinutes?: number[];
    repeatCritical?: boolean;
    repeatEvery?: number;
  },
) {
  const base = `• ${levelCount} escalation level${levelCount === 1 ? '' : 's'} configured`;
  const delays =
    options?.delaysMinutes
      ?.filter((minutes) => Number.isFinite(minutes) && minutes > 0)
      .map((minutes) => `${minutes} min`) ?? [];
  const withDelays = delays.length > 0 ? `${base} (after ${delays.join(', ')})` : base;
  if (
    levelCount > 0 &&
    options?.repeatCritical &&
    typeof options.repeatEvery === 'number' &&
    Number.isFinite(options.repeatEvery) &&
    options.repeatEvery > 0
  ) {
    return `${withDelays} · repeats critical every ${options.repeatEvery} min until acknowledged`;
  }
  return withDelays;
}

export function getAlertConfigEscalationRemoveLabel(levelNumber: number) {
  return `${ALERT_CONFIG_ESCALATION_REMOVE_TITLE} ${levelNumber}`;
}

export function getAlertConfigRecoveryHelp() {
  return ALERT_CONFIG_RECOVERY_HELP;
}

export function getAlertConfigEscalationHelp() {
  return ALERT_CONFIG_ESCALATION_HELP;
}

export function getAlertConfigEscalationNotifyLabel(type: 'email' | 'webhook' | 'apprise' | 'all') {
  switch (type) {
    case 'email':
      return ALERT_CONFIG_ESCALATION_NOTIFY_EMAIL;
    case 'webhook':
      return ALERT_CONFIG_ESCALATION_NOTIFY_WEBHOOKS;
    case 'apprise':
      return ALERT_CONFIG_ESCALATION_NOTIFY_APPRISE;
    default:
      return ALERT_CONFIG_ESCALATION_NOTIFY_ALL;
  }
}

export function getAlertConfigSummaryDelivery(target: 'email' | 'webhook' | 'apprise' | 'all') {
  return `• Initial and recovery notifications use ${getAlertConfigEscalationNotifyLabel(target)}`;
}

export function getAlertConfigSummaryAllDisabled() {
  return ALERT_CONFIG_SUMMARY_ALL_DISABLED;
}

export function getAlertConfigDiscardedSuccess() {
  return ALERT_CONFIG_DISCARDED_SUCCESS;
}

export function getAlertConfigReloadFailure() {
  return ALERT_CONFIG_RELOAD_FAILURE;
}

export function getAlertConfigSaveSuccess(hasNewerChanges = false) {
  return hasNewerChanges ? ALERT_CONFIG_NEWER_CHANGES_UNSAVED : ALERT_CONFIG_SAVE_SUCCESS;
}

export function getAlertConfigSaveFailure() {
  return ALERT_CONFIG_SAVE_FAILURE;
}

export function getAlertConfigDiscardLabel(isReloading: boolean) {
  return isReloading ? ALERT_CONFIG_DISCARDING_LABEL : ALERT_CONFIG_DISCARD_LABEL;
}

export function getAlertConfigQuietHourSuppressOptions() {
  return ALERT_CONFIG_QUIET_HOUR_SUPPRESS_OPTIONS;
}

interface AlertInitialDeliveryWarning {
  message: string;
  summaryMessage: string;
  canSwitchToAll: boolean;
}

export function getAlertInitialDeliveryWarning(
  target: 'email' | 'webhook' | 'apprise' | 'all',
  destinations?: ReadonlyArray<{ kind: 'email' | 'webhook' | 'apprise'; enabled: boolean }>,
): AlertInitialDeliveryWarning | null {
  if (!destinations) return null;
  const enabledDestinations = destinations.filter((destination) => destination.enabled);
  if (target === 'all') {
    if (enabledDestinations.length > 0) return null;
    return {
      message:
        'No notification destinations are currently enabled, so initial and recovery alerts will not be sent until one is enabled in Notifications.',
      summaryMessage:
        '• Initial and recovery notifications use All channels, but no destinations are currently enabled.',
      canSwitchToAll: false,
    };
  }
  const hasEnabledMatch = enabledDestinations.some((destination) => destination.kind === target);
  if (hasEnabledMatch) return null;
  const targetLabel = getAlertConfigEscalationNotifyLabel(target);
  const hasAnyEnabled = enabledDestinations.length > 0;
  const channelMessage =
    target === 'webhook'
      ? 'No webhooks are currently enabled, so initial and recovery alerts will not be sent.'
      : `${targetLabel} is currently disabled, so initial and recovery alerts will not be sent.`;
  const summaryMessage =
    target === 'webhook'
      ? '• Initial and recovery notifications use Webhooks, but no webhooks are currently enabled.'
      : `• Initial and recovery notifications use ${targetLabel}, which is currently disabled.`;
  return {
    message: hasAnyEnabled
      ? `${channelMessage} Enable it in Notifications or switch initial delivery to All channels.`
      : `${channelMessage} Enable a destination in Notifications to receive alerts.`,
    summaryMessage,
    canSwitchToAll: hasAnyEnabled,
  };
}

interface AlertEscalationOrderingIssue {
  kind: 'out-of-order' | 'duplicate-delay';
  message: string;
  summaryMessage: string;
}

export function getAlertEscalationOrderingIssue(
  levels: ReadonlyArray<{ after: number }>,
): AlertEscalationOrderingIssue | null {
  if (levels.length < 2) return null;
  for (let index = 1; index < levels.length; index += 1) {
    if (levels[index].after < levels[index - 1].after) {
      return {
        kind: 'out-of-order',
        message:
          'Escalation levels run in list order. A level with a shorter delay after a longer one fires first and skips earlier levels.',
        summaryMessage:
          '• Escalation levels are out of order — earlier levels with longer delays will be skipped until sorted.',
      };
    }
  }
  for (let index = 1; index < levels.length; index += 1) {
    if (levels[index].after === levels[index - 1].after) {
      return {
        kind: 'duplicate-delay',
        message:
          'Two escalation levels share the same delay, so they will fire at the same time instead of stepping up.',
        summaryMessage: '• Multiple escalation levels share the same delay and will fire together.',
      };
    }
  }
  return null;
}

export interface AlertEscalationLevelDestinationIssue {
  kind:
    | 'no-matching-channel'
    | 'all-removed'
    | 'all-disabled'
    | 'all-disabled-or-removed'
    | 'has-removed';
  message: string;
  removedIds: string[];
  canUseEnabledDestinations: boolean;
  canRemoveUnavailable: boolean;
}

export function resolveEscalationLevelSelectedDestinationIds(
  level: {
    notify: 'email' | 'webhook' | 'apprise' | 'all';
    destinationIds?: readonly string[];
  },
  destinations: ReadonlyArray<{
    id: string;
    kind: 'email' | 'webhook' | 'apprise';
  }>,
): string[] {
  if (level.destinationIds && level.destinationIds.length > 0) {
    return [...new Set(level.destinationIds)];
  }
  return destinations
    .filter((destination) => level.notify === 'all' || destination.kind === level.notify)
    .map((destination) => destination.id);
}

export function getAlertEscalationLevelDestinationIssue(
  level: {
    notify: 'email' | 'webhook' | 'apprise' | 'all';
    destinationIds?: readonly string[];
  },
  destinations?: ReadonlyArray<{
    id: string;
    kind: 'email' | 'webhook' | 'apprise';
    enabled: boolean;
  }>,
): AlertEscalationLevelDestinationIssue | null {
  if (!destinations) return null;
  const hasAnyEnabled = destinations.some((destination) => destination.enabled);
  const destinationById = new Map(destinations.map((destination) => [destination.id, destination]));
  const selectedIds = resolveEscalationLevelSelectedDestinationIds(level, destinations);

  if (selectedIds.length === 0) {
    let message: string;
    if (level.notify === 'webhook') {
      message = 'No webhooks are currently configured, so this level will not send notifications.';
    } else if (level.notify === 'all') {
      message =
        'No notification destinations are configured yet, so this level will not send notifications.';
    } else {
      message = `${getAlertConfigEscalationNotifyLabel(level.notify)} is not configured yet, so this level will not send notifications.`;
    }
    return {
      kind: 'no-matching-channel',
      message,
      removedIds: [],
      canUseEnabledDestinations: hasAnyEnabled,
      canRemoveUnavailable: false,
    };
  }

  const removedIds: string[] = [];
  let enabledCount = 0;
  let disabledCount = 0;
  for (const id of selectedIds) {
    const match = destinationById.get(id);
    if (!match) {
      removedIds.push(id);
    } else if (match.enabled) {
      enabledCount += 1;
    } else {
      disabledCount += 1;
    }
  }

  if (enabledCount === 0) {
    if (removedIds.length > 0 && disabledCount === 0) {
      return {
        kind: 'all-removed',
        message: ALERT_CONFIG_ESCALATION_ALL_REMOVED_WARNING,
        removedIds,
        canUseEnabledDestinations: hasAnyEnabled,
        canRemoveUnavailable: false,
      };
    }
    if (removedIds.length > 0 && disabledCount > 0) {
      return {
        kind: 'all-disabled-or-removed',
        message: ALERT_CONFIG_ESCALATION_ALL_DISABLED_OR_REMOVED_WARNING,
        removedIds,
        canUseEnabledDestinations: hasAnyEnabled,
        canRemoveUnavailable: false,
      };
    }
    return {
      kind: 'all-disabled',
      message: ALERT_CONFIG_ESCALATION_ALL_DISABLED_WARNING,
      removedIds: [],
      canUseEnabledDestinations: hasAnyEnabled,
      canRemoveUnavailable: false,
    };
  }

  if (removedIds.length > 0) {
    return {
      kind: 'has-removed',
      message:
        removedIds.length === 1
          ? 'This level still references 1 removed destination.'
          : `This level still references ${removedIds.length} removed destinations.`,
      removedIds,
      canUseEnabledDestinations: false,
      canRemoveUnavailable: true,
    };
  }

  return null;
}

const formatEscalationLevelNumbers = (levelNumbers: readonly number[]): string => {
  if (levelNumbers.length === 1) return String(levelNumbers[0]);
  if (levelNumbers.length === 2) return `${levelNumbers[0]} and ${levelNumbers[1]}`;
  return `${levelNumbers.slice(0, -1).join(', ')}, and ${levelNumbers[levelNumbers.length - 1]}`;
};

export function getAlertEscalationDestinationsSummaryIssues(
  levels: ReadonlyArray<{
    notify: 'email' | 'webhook' | 'apprise' | 'all';
    destinationIds?: readonly string[];
  }>,
  destinations?: ReadonlyArray<{
    id: string;
    kind: 'email' | 'webhook' | 'apprise';
    enabled: boolean;
  }>,
): string[] {
  if (!destinations || levels.length === 0) return [];
  const undeliverableLevels: number[] = [];
  const removedOnlyLevels: Array<{ levelNumber: number; removedCount: number }> = [];

  for (let index = 0; index < levels.length; index += 1) {
    const issue = getAlertEscalationLevelDestinationIssue(levels[index], destinations);
    if (!issue) continue;
    if (issue.kind === 'has-removed') {
      removedOnlyLevels.push({ levelNumber: index + 1, removedCount: issue.removedIds.length });
    } else {
      undeliverableLevels.push(index + 1);
    }
  }

  const messages: string[] = [];
  if (undeliverableLevels.length === 1) {
    messages.push(
      `• Escalation level ${undeliverableLevels[0]} has no enabled destinations and will not send notifications.`,
    );
  } else if (undeliverableLevels.length > 1) {
    messages.push(
      `• Escalation levels ${formatEscalationLevelNumbers(undeliverableLevels)} have no enabled destinations and will not send notifications.`,
    );
  }

  if (removedOnlyLevels.length === 1) {
    const entry = removedOnlyLevels[0];
    messages.push(
      entry.removedCount === 1
        ? `• Escalation level ${entry.levelNumber} still references a removed destination.`
        : `• Escalation level ${entry.levelNumber} still references ${entry.removedCount} removed destinations.`,
    );
  } else if (removedOnlyLevels.length > 1) {
    messages.push(
      `• Escalation levels ${formatEscalationLevelNumbers(
        removedOnlyLevels.map((entry) => entry.levelNumber),
      )} still reference removed destinations.`,
    );
  }

  return messages;
}

const QUIET_HOURS_TIME_RE = /^([01]\d|2[0-3]):[0-5]\d$/;

export function getQuietHoursSameTimeWarning(quietHours: {
  enabled: boolean;
  start: string;
  end: string;
}): string | null {
  if (!quietHours.enabled) return null;
  const start = quietHours.start.trim();
  const end = quietHours.end.trim();
  if (!QUIET_HOURS_TIME_RE.test(start) || start !== end) {
    return null;
  }
  return `Start and end are both ${start}. Matching times only pause alerts for that single minute, not all day.`;
}

export function getAlertNumericClampNotice(
  fieldLabel: string,
  rawValue: string,
  clampedValue: number,
  min: number,
  max: number,
  unit: string,
): string | null {
  const trimmed = rawValue.trim();
  const parsed = Number.parseInt(trimmed, 10);
  if (trimmed === '' || Number.isNaN(parsed)) {
    return `${fieldLabel} restored to ${clampedValue} ${unit} (allowed: ${min}–${max} ${unit}).`;
  }
  if (parsed !== clampedValue) {
    return `${fieldLabel} adjusted to ${clampedValue} ${unit} (allowed: ${min}–${max} ${unit}).`;
  }
  return null;
}
