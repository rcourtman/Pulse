import {
  createDefaultCooldown,
  createDefaultEscalation,
  createDefaultGrouping,
  createDefaultQuietHours,
  createDefaultResolveNotifications,
  clampEscalationDelayMinutes,
  clampMaxAlertsPerHour,
  fallbackMaxAlertsPerHour,
} from './helpers';
import type {
  CooldownConfig,
  EscalationConfig,
  EscalationDestination,
  EscalationLevel,
  EscalationNotifyTarget,
  GroupingConfig,
  NotificationDeliveryTarget,
  QuietHoursConfig,
} from './types';
import { clampCooldownMinutes, fallbackCooldownMinutes } from './types';

interface UseAlertScheduleStateProps {
  setHasUnsavedChanges: (value: boolean) => void;
  quietHours: () => QuietHoursConfig;
  setQuietHours: (value: QuietHoursConfig) => void;
  cooldown: () => CooldownConfig;
  setCooldown: (value: CooldownConfig) => void;
  grouping: () => GroupingConfig;
  setGrouping: (value: GroupingConfig) => void;
  initialNotify: () => NotificationDeliveryTarget;
  setInitialNotify: (value: NotificationDeliveryTarget) => void;
  notifyOnResolve: () => boolean;
  setNotifyOnResolve: (value: boolean) => void;
  escalation: () => EscalationConfig;
  setEscalation: (value: EscalationConfig) => void;
  escalationDestinations: () => EscalationDestination[];
}

// Browsers leave UTC out of their own list. Ones too old to have a list still
// offer the saved zone, which starts as the browser's own.
export function getAlertScheduleTimezoneOptions(currentTimezone?: string | null): string[] {
  const current = currentTimezone?.trim();
  const timezones = ['UTC', ...(Intl.supportedValuesOf?.('timeZone') ?? [])];
  return current && !timezones.includes(current) ? [current, ...timezones] : timezones;
}

export const ALERT_SCHEDULE_DAYS = [
  { id: 'monday', label: 'Mon', fullLabel: 'Monday' },
  { id: 'tuesday', label: 'Tue', fullLabel: 'Tuesday' },
  { id: 'wednesday', label: 'Wed', fullLabel: 'Wednesday' },
  { id: 'thursday', label: 'Thu', fullLabel: 'Thursday' },
  { id: 'friday', label: 'Fri', fullLabel: 'Friday' },
  { id: 'saturday', label: 'Sat', fullLabel: 'Saturday' },
  { id: 'sunday', label: 'Sun', fullLabel: 'Sunday' },
] as const;

type AlertScheduleDayId = (typeof ALERT_SCHEDULE_DAYS)[number]['id'];
type QuietSuppressKey = keyof QuietHoursConfig['suppress'];

export function useAlertScheduleState(props: UseAlertScheduleStateProps) {
  const markUnsaved = () => {
    props.setHasUnsavedChanges(true);
  };

  const resetToDefaults = () => {
    props.setQuietHours(createDefaultQuietHours());
    props.setCooldown(createDefaultCooldown());
    props.setGrouping(createDefaultGrouping());
    props.setInitialNotify('all');
    props.setNotifyOnResolve(createDefaultResolveNotifications());
    props.setEscalation(createDefaultEscalation());
    markUnsaved();
  };

  const updateQuietHours = (patch: Partial<QuietHoursConfig>) => {
    props.setQuietHours({ ...props.quietHours(), ...patch });
    markUnsaved();
  };
  const updateGrouping = (patch: Partial<GroupingConfig>) => {
    props.setGrouping({ ...props.grouping(), ...patch });
    markUnsaved();
  };
  const updateEscalation = (patch: Partial<EscalationConfig>) => {
    props.setEscalation({ ...props.escalation(), ...patch });
    markUnsaved();
  };

  const setQuietHoursEnabled = (enabled: boolean) => updateQuietHours({ enabled });
  const setQuietHoursStart = (start: string) => updateQuietHours({ start });
  const setQuietHoursEnd = (end: string) => updateQuietHours({ end });
  const setQuietHoursTimezone = (timezone: string) => updateQuietHours({ timezone });

  const toggleQuietDay = (dayId: AlertScheduleDayId) => {
    const days = props.quietHours().days;
    updateQuietHours({ days: { ...days, [dayId]: !days[dayId] } });
  };

  const setQuietSuppressCategory = (key: QuietSuppressKey, enabled: boolean) =>
    updateQuietHours({ suppress: { ...props.quietHours().suppress, [key]: enabled } });

  const setCooldownEnabled = (enabled: boolean) => {
    const current = props.cooldown();
    props.setCooldown({
      ...current,
      enabled,
      ...(enabled
        ? {
            minutes: fallbackCooldownMinutes(current.minutes),
            maxAlerts: fallbackMaxAlertsPerHour(current.maxAlerts),
          }
        : {}),
    });
    markUnsaved();
  };

  const setCooldownMinutes = (rawValue: string) => {
    const parsed = Number.parseInt(rawValue, 10);
    const current = props.cooldown();
    const next = Number.isNaN(parsed) ? current.minutes : clampCooldownMinutes(parsed);
    if (next === current.minutes) return;
    props.setCooldown({ ...current, minutes: next });
    markUnsaved();
  };

  const setCooldownMaxAlerts = (rawValue: string) => {
    const parsed = Number.parseInt(rawValue, 10);
    const current = props.cooldown();
    const next = Number.isNaN(parsed) ? current.maxAlerts : clampMaxAlertsPerHour(parsed);
    if (next === current.maxAlerts) return;
    props.setCooldown({ ...current, maxAlerts: next });
    markUnsaved();
  };

  const setGroupingEnabled = (enabled: boolean) => {
    const current = props.grouping();
    const window =
      enabled && current.window === 0 ? createDefaultGrouping().window : current.window;
    updateGrouping({ enabled, window });
  };

  const setGroupingWindow = (rawValue: string) => {
    const parsed = Number.parseFloat(rawValue);
    if (Number.isNaN(parsed) || parsed === props.grouping().window) return;
    updateGrouping({ window: parsed });
  };

  const setGroupingByNode = (byNode: boolean) => updateGrouping({ byNode });
  const setGroupingByGuest = (byGuest: boolean) => updateGrouping({ byGuest });

  const setNotifyOnResolveEnabled = (enabled: boolean) => {
    props.setNotifyOnResolve(enabled);
    markUnsaved();
  };

  const setInitialNotifyTarget = (target: NotificationDeliveryTarget) => {
    props.setInitialNotify(target);
    markUnsaved();
  };

  const setEscalationEnabled = (enabled: boolean) => updateEscalation({ enabled });

  const setEscalationAfter = (index: number, rawValue: string) => {
    const currentLevel = props.escalation().levels[index];
    if (!currentLevel) return;
    const nextAfter = clampEscalationDelayMinutes(
      Number.parseInt(rawValue, 10),
      currentLevel.after,
    );
    if (nextAfter === currentLevel.after) return;
    const nextLevels = [...props.escalation().levels];
    nextLevels[index] = { ...currentLevel, after: nextAfter };
    updateEscalation({ levels: nextLevels });
  };

  const setEscalationDestinationIds = (index: number, destinationIds: string[]) => {
    if (destinationIds.length === 0) return;
    const destinations = props.escalationDestinations();
    const selected = destinations.filter((destination) => destinationIds.includes(destination.id));
    const allSelected = destinations.length > 0 && selected.length === destinations.length;
    const fallbackNotify: EscalationNotifyTarget = allSelected
      ? 'all'
      : (selected[0]?.kind ?? 'all');
    const nextLevels = [...props.escalation().levels];
    nextLevels[index] = {
      ...nextLevels[index],
      notify: fallbackNotify,
      destinationIds: [...new Set(destinationIds)],
    };
    updateEscalation({ levels: nextLevels });
  };

  const setEscalationRepeatCritical = (repeatCritical: boolean) =>
    updateEscalation({ repeatCritical });

  const setEscalationRepeatEvery = (rawValue: string) => {
    const current = props.escalation();
    const nextRepeatEvery = clampEscalationDelayMinutes(
      Number.parseInt(rawValue, 10),
      current.repeatEvery,
    );
    if (nextRepeatEvery === current.repeatEvery) return;
    updateEscalation({ repeatEvery: nextRepeatEvery });
  };

  const removeEscalationLevel = (index: number) =>
    updateEscalation({
      levels: props
        .escalation()
        .levels.filter((_level: EscalationLevel, currentIndex: number) => currentIndex !== index),
    });

  const addEscalationLevel = () => {
    const lastLevel = props.escalation().levels[props.escalation().levels.length - 1];
    const nextAfter = clampEscalationDelayMinutes(
      typeof lastLevel?.after === 'number' ? lastLevel.after + 30 : 15,
      15,
    );
    const allDestinations = props.escalationDestinations();
    const enabledDestinations = allDestinations.filter((destination) => destination.enabled);
    const defaultDestinations =
      enabledDestinations.length > 0 ? enabledDestinations : allDestinations;
    const destinationIds = defaultDestinations.map((destination) => destination.id);
    const uniqueKinds = new Set(defaultDestinations.map((destination) => destination.kind));
    const notify: EscalationNotifyTarget =
      defaultDestinations.length > 0 &&
      defaultDestinations.length < allDestinations.length &&
      uniqueKinds.size === 1
        ? defaultDestinations[0].kind
        : 'all';
    props.setEscalation({
      ...props.escalation(),
      levels: [
        ...props.escalation().levels,
        {
          after: nextAfter,
          notify,
          ...(destinationIds.length > 0 ? { destinationIds } : {}),
        },
      ],
    });
    markUnsaved();
  };

  const sortEscalationLevelsByDelay = () => {
    const currentLevels = props.escalation().levels;
    if (currentLevels.length < 2) return;
    const sortedLevels = [...currentLevels].sort((left, right) => left.after - right.after);
    const changed = sortedLevels.some((level, index) => level !== currentLevels[index]);
    if (!changed) return;
    props.setEscalation({
      ...props.escalation(),
      levels: sortedLevels,
    });
    markUnsaved();
  };

  return {
    resetToDefaults,
    setQuietHoursEnabled,
    setQuietHoursStart,
    setQuietHoursEnd,
    setQuietHoursTimezone,
    toggleQuietDay,
    setQuietSuppressCategory,
    setCooldownEnabled,
    setCooldownMinutes,
    setCooldownMaxAlerts,
    setGroupingEnabled,
    setGroupingWindow,
    setGroupingByNode,
    setGroupingByGuest,
    setInitialNotifyTarget,
    setNotifyOnResolveEnabled,
    setEscalationEnabled,
    setEscalationAfter,
    setEscalationDestinationIds,
    setEscalationRepeatCritical,
    setEscalationRepeatEvery,
    removeEscalationLevel,
    addEscalationLevel,
    sortEscalationLevelsByDelay,
  };
}
