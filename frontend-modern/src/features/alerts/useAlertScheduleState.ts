import { createMemo } from 'solid-js';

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

const ALERT_SCHEDULE_TIMEZONES = [
  'UTC',
  'Africa/Cairo',
  'Africa/Johannesburg',
  'Africa/Lagos',
  'Africa/Nairobi',
  'America/Anchorage',
  'America/Argentina/Buenos_Aires',
  'America/Bogota',
  'America/Caracas',
  'America/Chicago',
  'America/Denver',
  'America/Halifax',
  'America/Lima',
  'America/Los_Angeles',
  'America/Mexico_City',
  'America/New_York',
  'America/Phoenix',
  'America/Santiago',
  'America/Sao_Paulo',
  'America/St_Johns',
  'America/Toronto',
  'America/Vancouver',
  'Asia/Bangkok',
  'Asia/Dhaka',
  'Asia/Dubai',
  'Asia/Hong_Kong',
  'Asia/Jakarta',
  'Asia/Jerusalem',
  'Asia/Karachi',
  'Asia/Kolkata',
  'Asia/Kuala_Lumpur',
  'Asia/Manila',
  'Asia/Riyadh',
  'Asia/Seoul',
  'Asia/Shanghai',
  'Asia/Singapore',
  'Asia/Taipei',
  'Asia/Tehran',
  'Asia/Tokyo',
  'Australia/Adelaide',
  'Australia/Brisbane',
  'Australia/Melbourne',
  'Australia/Perth',
  'Australia/Sydney',
  'Europe/Amsterdam',
  'Europe/Athens',
  'Europe/Berlin',
  'Europe/Brussels',
  'Europe/Budapest',
  'Europe/Copenhagen',
  'Europe/Dublin',
  'Europe/Helsinki',
  'Europe/Istanbul',
  'Europe/Lisbon',
  'Europe/London',
  'Europe/Madrid',
  'Europe/Moscow',
  'Europe/Oslo',
  'Europe/Paris',
  'Europe/Prague',
  'Europe/Rome',
  'Europe/Stockholm',
  'Europe/Vienna',
  'Europe/Warsaw',
  'Europe/Zurich',
  'Pacific/Auckland',
  'Pacific/Fiji',
  'Pacific/Guam',
  'Pacific/Honolulu',
] as const;

export function getAlertScheduleTimezoneOptions(currentTimezone?: string | null): string[] {
  const trimmed = currentTimezone?.trim();
  if (trimmed && !(ALERT_SCHEDULE_TIMEZONES as readonly string[]).includes(trimmed)) {
    return [trimmed, ...ALERT_SCHEDULE_TIMEZONES];
  }
  return [...ALERT_SCHEDULE_TIMEZONES];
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

  const setQuietHoursEnabled = (enabled: boolean) => {
    props.setQuietHours({
      ...props.quietHours(),
      enabled,
    });
    markUnsaved();
  };

  const setQuietHoursStart = (start: string) => {
    props.setQuietHours({
      ...props.quietHours(),
      start,
    });
    markUnsaved();
  };

  const setQuietHoursEnd = (end: string) => {
    props.setQuietHours({
      ...props.quietHours(),
      end,
    });
    markUnsaved();
  };

  const setQuietHoursTimezone = (timezone: string) => {
    props.setQuietHours({
      ...props.quietHours(),
      timezone,
    });
    markUnsaved();
  };

  const toggleQuietDay = (dayId: AlertScheduleDayId) => {
    const currentQuietHours = props.quietHours();
    props.setQuietHours({
      ...currentQuietHours,
      days: {
        ...currentQuietHours.days,
        [dayId]: !currentQuietHours.days[dayId],
      },
    });
    markUnsaved();
  };

  const setQuietSuppressCategory = (key: QuietSuppressKey, enabled: boolean) => {
    const currentQuietHours = props.quietHours();
    props.setQuietHours({
      ...currentQuietHours,
      suppress: {
        ...currentQuietHours.suppress,
        [key]: enabled,
      },
    });
    markUnsaved();
  };

  const weekdaysOnly = createMemo(() => {
    const currentDays = props.quietHours().days;
    return (
      currentDays.monday &&
      currentDays.tuesday &&
      currentDays.wednesday &&
      currentDays.thursday &&
      currentDays.friday &&
      !currentDays.saturday &&
      !currentDays.sunday
    );
  });

  const weekendsOnly = createMemo(() => {
    const currentDays = props.quietHours().days;
    return (
      !currentDays.monday &&
      !currentDays.tuesday &&
      !currentDays.wednesday &&
      !currentDays.thursday &&
      !currentDays.friday &&
      currentDays.saturday &&
      currentDays.sunday
    );
  });

  const setCooldownEnabled = (enabled: boolean) => {
    const currentCooldown = props.cooldown();
    const nextCooldown: CooldownConfig = {
      ...currentCooldown,
      enabled,
    };
    if (enabled) {
      nextCooldown.minutes = fallbackCooldownMinutes(currentCooldown.minutes);
      nextCooldown.maxAlerts = fallbackMaxAlertsPerHour(currentCooldown.maxAlerts);
    }
    props.setCooldown(nextCooldown);
    markUnsaved();
  };

  const setCooldownMinutes = (rawValue: string) => {
    const parsed = Number.parseInt(rawValue, 10);
    props.setCooldown({
      ...props.cooldown(),
      minutes: Number.isNaN(parsed) ? props.cooldown().minutes : clampCooldownMinutes(parsed),
    });
    markUnsaved();
  };

  const setCooldownMaxAlerts = (rawValue: string) => {
    const parsed = Number.parseInt(rawValue, 10);
    props.setCooldown({
      ...props.cooldown(),
      maxAlerts: Number.isNaN(parsed) ? props.cooldown().maxAlerts : clampMaxAlertsPerHour(parsed),
    });
    markUnsaved();
  };

  const setGroupingEnabled = (enabled: boolean) => {
    props.setGrouping({
      ...props.grouping(),
      enabled,
    });
    markUnsaved();
  };

  const setGroupingWindow = (rawValue: string) => {
    const parsed = Number.parseInt(rawValue, 10);
    props.setGrouping({
      ...props.grouping(),
      window: Number.isNaN(parsed) ? props.grouping().window : parsed,
    });
    markUnsaved();
  };

  const setGroupingByNode = (enabled: boolean) => {
    props.setGrouping({
      ...props.grouping(),
      byNode: enabled,
    });
    markUnsaved();
  };

  const setGroupingByGuest = (enabled: boolean) => {
    props.setGrouping({
      ...props.grouping(),
      byGuest: enabled,
    });
    markUnsaved();
  };

  const setNotifyOnResolveEnabled = (enabled: boolean) => {
    props.setNotifyOnResolve(enabled);
    markUnsaved();
  };

  const setInitialNotifyTarget = (target: NotificationDeliveryTarget) => {
    props.setInitialNotify(target);
    markUnsaved();
  };

  const setEscalationEnabled = (enabled: boolean) => {
    props.setEscalation({
      ...props.escalation(),
      enabled,
    });
    markUnsaved();
  };

  const setEscalationAfter = (index: number, rawValue: string) => {
    const nextLevels = [...props.escalation().levels];
    const currentLevel = nextLevels[index];
    const parsed = Number.parseInt(rawValue, 10);
    nextLevels[index] = {
      ...currentLevel,
      after: clampEscalationDelayMinutes(parsed, currentLevel.after),
    };
    props.setEscalation({
      ...props.escalation(),
      levels: nextLevels,
    });
    markUnsaved();
  };

  const setEscalationNotify = (index: number, notify: EscalationNotifyTarget) => {
    const nextLevels = [...props.escalation().levels];
    nextLevels[index] = {
      ...nextLevels[index],
      notify,
    };
    props.setEscalation({
      ...props.escalation(),
      levels: nextLevels,
    });
    markUnsaved();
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
    props.setEscalation({ ...props.escalation(), levels: nextLevels });
    markUnsaved();
  };

  const setEscalationRepeatCritical = (repeatCritical: boolean) => {
    props.setEscalation({ ...props.escalation(), repeatCritical });
    markUnsaved();
  };

  const setEscalationRepeatEvery = (rawValue: string) => {
    const parsed = Number.parseInt(rawValue, 10);
    props.setEscalation({
      ...props.escalation(),
      repeatEvery: clampEscalationDelayMinutes(parsed, props.escalation().repeatEvery),
    });
    markUnsaved();
  };

  const removeEscalationLevel = (index: number) => {
    const nextLevels = props
      .escalation()
      .levels.filter((_level: EscalationLevel, currentIndex: number) => currentIndex !== index);
    props.setEscalation({
      ...props.escalation(),
      levels: nextLevels,
    });
    markUnsaved();
  };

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
    weekdaysOnly,
    weekendsOnly,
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
    setEscalationNotify,
    setEscalationDestinationIds,
    setEscalationRepeatCritical,
    setEscalationRepeatEvery,
    removeEscalationLevel,
    addEscalationLevel,
    sortEscalationLevelsByDelay,
  };
}
