import { renderHook } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { describe, expect, it } from 'vitest';

import { getAlertScheduleTimezoneOptions, useAlertScheduleState } from '../useAlertScheduleState';
import {
  createDefaultCooldown,
  createDefaultEscalation,
  createDefaultGrouping,
  createDefaultQuietHours,
  createDefaultResolveNotifications,
} from '../helpers';

describe('useAlertScheduleState', () => {
  it('owns schedule reset and update control flow outside the tab shell', () => {
    const [hasUnsavedChanges, setHasUnsavedChanges] = createSignal(false);
    const [quietHours, setQuietHours] = createSignal(createDefaultQuietHours());
    const [cooldown, setCooldown] = createSignal(createDefaultCooldown());
    const [grouping, setGrouping] = createSignal(createDefaultGrouping());
    const [initialNotify, setInitialNotify] = createSignal<'email' | 'webhook' | 'apprise' | 'all'>(
      'all',
    );
    const [notifyOnResolve, setNotifyOnResolve] = createSignal(false);
    const [escalation, setEscalation] = createSignal(createDefaultEscalation());

    const { result } = renderHook(() =>
      useAlertScheduleState({
        setHasUnsavedChanges,
        quietHours,
        setQuietHours,
        cooldown,
        setCooldown,
        grouping,
        setGrouping,
        initialNotify,
        setInitialNotify,
        notifyOnResolve,
        setNotifyOnResolve,
        escalation,
        setEscalation,
        escalationDestinations: () => [
          { id: 'email', label: 'Email', kind: 'email', enabled: true },
          { id: 'webhook:pager', label: 'Pager', kind: 'webhook', enabled: true },
        ],
      }),
    );

    result.setQuietHoursEnabled(true);
    result.setQuietHoursStart('21:30');
    result.toggleQuietDay('saturday');
    result.setQuietSuppressCategory('storage', true);
    result.setCooldownEnabled(true);
    result.setCooldownMinutes('45');
    result.setCooldownMaxAlerts('5');
    setGrouping({ enabled: false, window: 0, byNode: false, byGuest: true });
    result.setGroupingEnabled(true);
    expect(grouping()).toEqual({ enabled: true, window: 0.5, byNode: false, byGuest: true });
    result.setGroupingWindow('0');
    expect(grouping().window).toBe(0);
    result.setGroupingWindow('8');
    result.setGroupingEnabled(false);
    result.setGroupingEnabled(true);
    result.setGroupingByNode(true);
    result.setInitialNotifyTarget('apprise');
    result.setNotifyOnResolveEnabled(true);
    result.setEscalationEnabled(true);
    result.addEscalationLevel();
    result.setEscalationAfter(0, '0');
    result.setEscalationDestinationIds(0, ['webhook:pager']);
    result.setEscalationRepeatCritical(true);
    result.setEscalationRepeatEvery('15');

    expect(hasUnsavedChanges()).toBe(true);
    expect(quietHours()).toMatchObject({
      enabled: true,
      start: '21:30',
      suppress: expect.objectContaining({ storage: true }),
      days: expect.objectContaining({ saturday: true }),
    });
    expect(cooldown()).toMatchObject({ enabled: true, minutes: 45, maxAlerts: 5 });
    expect(grouping()).toMatchObject({ enabled: true, window: 8, byNode: true });
    expect(initialNotify()).toBe('apprise');
    expect(notifyOnResolve()).toBe(true);
    expect(escalation()).toMatchObject({
      enabled: true,
      repeatCritical: true,
      repeatEvery: 15,
      levels: [
        expect.objectContaining({
          after: 5,
          notify: 'webhook',
          destinationIds: ['webhook:pager'],
        }),
      ],
    });

    result.setEscalationAfter(0, '180');
    result.addEscalationLevel();
    expect(escalation().levels[1].after).toBe(180);

    result.removeEscalationLevel(1);
    result.removeEscalationLevel(0);
    expect(escalation().levels).toHaveLength(0);

    result.resetToDefaults();

    expect(quietHours()).toEqual(createDefaultQuietHours());
    expect(cooldown()).toEqual(createDefaultCooldown());
    expect(grouping()).toEqual(createDefaultGrouping());
    expect(initialNotify()).toBe('all');
    expect(notifyOnResolve()).toBe(createDefaultResolveNotifications());
    expect(escalation()).toEqual(createDefaultEscalation());
  });

  it('clamps cooldown minutes and max alerts to backend bounds and preserves unlisted timezones', () => {
    const [hasUnsavedChanges, setHasUnsavedChanges] = createSignal(false);
    const [quietHours, setQuietHours] = createSignal(createDefaultQuietHours());
    const [cooldown, setCooldown] = createSignal(createDefaultCooldown());
    const [grouping, setGrouping] = createSignal(createDefaultGrouping());
    const [initialNotify, setInitialNotify] = createSignal<'email' | 'webhook' | 'apprise' | 'all'>(
      'all',
    );
    const [notifyOnResolve, setNotifyOnResolve] = createSignal(false);
    const [escalation, setEscalation] = createSignal(createDefaultEscalation());

    const { result } = renderHook(() =>
      useAlertScheduleState({
        setHasUnsavedChanges,
        quietHours,
        setQuietHours,
        cooldown,
        setCooldown,
        grouping,
        setGrouping,
        initialNotify,
        setInitialNotify,
        notifyOnResolve,
        setNotifyOnResolve,
        escalation,
        setEscalation,
        escalationDestinations: () => [],
      }),
    );

    result.setCooldownMinutes('1');
    result.setCooldownMaxAlerts('0');
    expect(hasUnsavedChanges()).toBe(true);
    expect(cooldown()).toMatchObject({ minutes: 5, maxAlerts: 1 });

    result.setCooldownMinutes('999');
    result.setCooldownMaxAlerts('50');
    expect(cooldown()).toMatchObject({ minutes: 120, maxAlerts: 10 });

    // No-op clamps at existing boundaries or NaN inputs must not mark unsaved.
    setHasUnsavedChanges(false);
    result.setCooldownMinutes('999');
    result.setCooldownMinutes('not-a-number');
    result.setCooldownMaxAlerts('99');
    result.setGroupingWindow('not-a-number');
    result.setGroupingWindow(String(grouping().window));
    setEscalation({
      enabled: true,
      levels: [{ after: 5, notify: 'all' }],
      repeatCritical: true,
      repeatEvery: 5,
    });
    result.setEscalationAfter(0, '1');
    result.setEscalationRepeatEvery('1');
    expect(hasUnsavedChanges()).toBe(false);
  });

  it('offers every time zone the browser knows, and keeps a saved one it does not', () => {
    const options = getAlertScheduleTimezoneOptions('UTC');
    expect(options).toEqual(expect.arrayContaining(Intl.supportedValuesOf('timeZone')));
    expect(options).toEqual(expect.arrayContaining(['Europe/Bucharest', 'America/Edmonton']));
    expect(options.filter((zone) => zone === 'UTC')).toHaveLength(1);
    expect(new Set(options).size).toBe(options.length);

    expect(getAlertScheduleTimezoneOptions('Etc/GMT+5')[0]).toBe('Etc/GMT+5');
    expect(getAlertScheduleTimezoneOptions('')[0]).toBe('UTC');
  });

  it('still offers the saved time zone when the browser has no list', () => {
    const supportedValuesOf = Intl.supportedValuesOf;
    try {
      Object.defineProperty(Intl, 'supportedValuesOf', { configurable: true, value: undefined });
      expect(getAlertScheduleTimezoneOptions('Europe/Bucharest')).toEqual([
        'Europe/Bucharest',
        'UTC',
      ]);
    } finally {
      Object.defineProperty(Intl, 'supportedValuesOf', {
        configurable: true,
        writable: true,
        value: supportedValuesOf,
      });
    }
  });

  it('sorts out-of-order escalation levels ascending by delay and skips no-op sorts', () => {
    const [hasUnsavedChanges, setHasUnsavedChanges] = createSignal(false);
    const [quietHours, setQuietHours] = createSignal(createDefaultQuietHours());
    const [cooldown, setCooldown] = createSignal(createDefaultCooldown());
    const [grouping, setGrouping] = createSignal(createDefaultGrouping());
    const [initialNotify, setInitialNotify] = createSignal<'email' | 'webhook' | 'apprise' | 'all'>(
      'all',
    );
    const [notifyOnResolve, setNotifyOnResolve] = createSignal(true);
    const [escalation, setEscalation] = createSignal({
      enabled: true,
      levels: [
        { after: 45, notify: 'webhook' as const, destinationIds: ['webhook:pager'] },
        { after: 15, notify: 'email' as const, destinationIds: ['email'] },
        { after: 30, notify: 'apprise' as const, destinationIds: ['apprise'] },
      ],
      repeatCritical: false,
      repeatEvery: 30,
    });

    const { result } = renderHook(() =>
      useAlertScheduleState({
        setHasUnsavedChanges,
        quietHours,
        setQuietHours,
        cooldown,
        setCooldown,
        grouping,
        setGrouping,
        initialNotify,
        setInitialNotify,
        notifyOnResolve,
        setNotifyOnResolve,
        escalation,
        setEscalation,
        escalationDestinations: () => [],
      }),
    );

    result.sortEscalationLevelsByDelay();
    expect(hasUnsavedChanges()).toBe(true);
    expect(escalation().levels.map((level) => level.after)).toEqual([15, 30, 45]);
    expect(escalation().levels.map((level) => level.notify)).toEqual([
      'email',
      'apprise',
      'webhook',
    ]);

    setHasUnsavedChanges(false);
    result.sortEscalationLevelsByDelay();
    expect(hasUnsavedChanges()).toBe(false);
  });

  it('defaults new escalation levels to enabled destinations and falls back to all when none are enabled', () => {
    const [hasUnsavedChanges, setHasUnsavedChanges] = createSignal(false);
    const [quietHours, setQuietHours] = createSignal(createDefaultQuietHours());
    const [cooldown, setCooldown] = createSignal(createDefaultCooldown());
    const [grouping, setGrouping] = createSignal(createDefaultGrouping());
    const [initialNotify, setInitialNotify] = createSignal<'email' | 'webhook' | 'apprise' | 'all'>(
      'all',
    );
    const [notifyOnResolve, setNotifyOnResolve] = createSignal(true);
    const [escalation, setEscalation] = createSignal({
      ...createDefaultEscalation(),
      enabled: true,
      levels: [],
    });
    const [destinations, setDestinations] = createSignal([
      { id: 'email', label: 'Email', kind: 'email' as const, enabled: false },
      { id: 'apprise', label: 'Apprise', kind: 'apprise' as const, enabled: false },
      { id: 'webhook:pager', label: 'Pager', kind: 'webhook' as const, enabled: true },
    ]);

    const { result } = renderHook(() =>
      useAlertScheduleState({
        setHasUnsavedChanges,
        quietHours,
        setQuietHours,
        cooldown,
        setCooldown,
        grouping,
        setGrouping,
        initialNotify,
        setInitialNotify,
        notifyOnResolve,
        setNotifyOnResolve,
        escalation,
        setEscalation,
        escalationDestinations: destinations,
      }),
    );

    result.addEscalationLevel();
    expect(hasUnsavedChanges()).toBe(true);
    expect(escalation().levels[0]).toMatchObject({
      after: 15,
      notify: 'webhook',
      destinationIds: ['webhook:pager'],
    });

    setDestinations([
      { id: 'email', label: 'Email', kind: 'email', enabled: false },
      { id: 'apprise', label: 'Apprise', kind: 'apprise', enabled: false },
    ]);
    result.addEscalationLevel();
    expect(escalation().levels[1]).toMatchObject({
      after: 45,
      notify: 'all',
      destinationIds: ['email', 'apprise'],
    });
  });
});
