import { renderHook } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertsAPI } from '@/api/alerts';
import { eventBus } from '@/stores/events';
import { useAlertsActivation } from '@/stores/alertsActivation';
import type { AlertConfig } from '@/types/alerts';
import type { Alert } from '@/types/api';
import type { OperationalRecord } from '@/types/operationalTrust';
import {
  createDefaultEscalation,
  createDefaultGrouping,
  createDefaultQuietHours,
} from '../helpers';
import type { CooldownConfig, EscalationConfig, EscalationDestination } from '../types';
import { useAlertScheduleState } from '../useAlertScheduleState';
import { isAlertSnoozed, useAlertSnoozeState } from '../useAlertSnoozeState';

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    snooze: vi.fn(),
    unsnooze: vi.fn(),
    getConfig: vi.fn(),
    updateConfig: vi.fn(),
    activate: vi.fn(),
  },
}));
vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn() },
}));
vi.mock('@/utils/logger', () => ({ logger: { error: vi.fn() } }));

const HOUR = 60 * 60 * 1000;

function snoozable() {
  const [alerts, setAlerts] = createSignal<Alert[]>([
    {
      id: 'cpu:vm/100',
      type: 'cpu',
      level: 'critical',
      resourceId: 'vm/100',
      resourceName: 'vm-100',
      message: 'CPU is critical',
      startTime: new Date(Date.now() - HOUR).toISOString(),
      acknowledged: false,
      operationalRecord: { id: 'record-1', state: 'open' } as OperationalRecord,
    } as Alert,
  ]);
  // The alert store: local changes and server payloads both land here.
  const updateAlert = (id: string, updates: Partial<Alert>) =>
    setAlerts((current) =>
      current.map((alert) => (alert.id === id ? { ...alert, ...updates } : alert)),
    );
  const { result } = renderHook(() => useAlertSnoozeState({ alerts, updateAlert }));
  return { result, alerts, updateAlert };
}

describe('snoozing an alert', () => {
  beforeEach(() => vi.resetAllMocks());

  // Guards against an alert shown as snoozed, and so ignored, when the server
  // never accepted the snooze.
  it('puts the alert back to open everywhere when the snooze is refused', async () => {
    const { result, alerts } = snoozable();
    vi.mocked(AlertsAPI.snooze).mockRejectedValue(new Error('offline'));

    const until = new Date(Date.now() + HOUR);
    await expect(result.handleSnooze(alerts()[0], until)).rejects.toThrow();

    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(false);
    expect(alerts()[0].operationalRecord).toEqual({ id: 'record-1', state: 'open' });
    expect(result.processing().size).toBe(0);
  });

  // Guards against this tab hiding an alert that another session resumed.
  it('follows the server when it ends a snooze set here', async () => {
    const { result, alerts, updateAlert } = snoozable();
    vi.mocked(AlertsAPI.snooze).mockResolvedValue({ success: true, snoozedUntil: '' });
    await result.handleSnooze(alerts()[0], new Date(Date.now() + HOUR));
    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(true);

    updateAlert('cpu:vm/100', {
      operationalRecord: { id: 'record-1', state: 'open' } as OperationalRecord,
    });
    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(false);
  });
});

describe('pausing notifications for the whole install', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    eventBus.emit('org_switched', 'test-org');
  });

  // Guards against the page saying delivery is paused, or running, when the
  // server kept the other state.
  it.each([
    ['refuses', () => Promise.resolve({ success: false })],
    ['fails', () => Promise.reject(new Error('disk full'))],
  ])('still shows notifications as on when the server %s the pause', async (_name, answer) => {
    vi.mocked(AlertsAPI.getConfig).mockResolvedValue({
      enabled: true,
      activationState: 'active',
    } as AlertConfig);
    vi.mocked(AlertsAPI.updateConfig).mockImplementation(answer);
    const store = useAlertsActivation();
    await store.refreshConfig();

    expect(await store.deactivate()).toBe(false);
    expect(store.notificationDeliveryEnabled()).toBe(true);
    expect(store.isWritingActivation()).toBe(false);
  });
});

describe('alert schedule edits', () => {
  const destinations: EscalationDestination[] = [
    { id: 'email', label: 'Email', kind: 'email', enabled: true },
    { id: 'webhook:pager', label: 'Pager', kind: 'webhook', enabled: true },
    { id: 'webhook:chat', label: 'Chat', kind: 'webhook', enabled: true },
  ];
  const schedule = (savedCooldown: CooldownConfig, savedEscalation: EscalationConfig) => {
    const [cooldown, setCooldown] = createSignal(savedCooldown);
    const [escalation, setEscalation] = createSignal(savedEscalation);
    const { result } = renderHook(() =>
      useAlertScheduleState({
        setHasUnsavedChanges: vi.fn(),
        quietHours: createDefaultQuietHours,
        setQuietHours: vi.fn(),
        cooldown,
        setCooldown,
        grouping: createDefaultGrouping,
        setGrouping: vi.fn(),
        initialNotify: () => 'all',
        setInitialNotify: vi.fn(),
        notifyOnResolve: () => true,
        setNotifyOnResolve: vi.fn(),
        escalation,
        setEscalation,
        escalationDestinations: () => destinations,
      }),
    );
    return { result, cooldown, escalation };
  };
  const cooldownOff: CooldownConfig = { enabled: false, minutes: 0, maxAlerts: 4 };

  // An Off cooldown is stored as 0 minutes. Guards against switching it on
  // with no wait at all, which floods the user with repeats.
  it('turns a saved Off cooldown on with a real wait and the saved hourly limit', () => {
    const { result, cooldown } = schedule(cooldownOff, createDefaultEscalation());
    result.setCooldownEnabled(true);
    expect(cooldown().enabled).toBe(true);
    expect(cooldown().minutes).toBeGreaterThanOrEqual(5);
    expect(cooldown().maxAlerts).toBe(4);
  });

  // Guards against an escalation step that reaches nobody, and against a
  // change to one step altering another.
  it('changes who one escalation step reaches, but never to nobody', () => {
    const first = { after: 15, notify: 'email' as const, destinationIds: ['email'] };
    const second = { after: 45, notify: 'email' as const, destinationIds: ['email'] };
    const { result, escalation } = schedule(cooldownOff, {
      ...createDefaultEscalation(),
      enabled: true,
      levels: [first, second],
    });

    result.setEscalationDestinationIds(1, []);
    expect(escalation().levels).toEqual([first, second]);

    result.setEscalationDestinationIds(1, ['webhook:chat']);
    expect(escalation().levels).toEqual([
      first,
      { after: 45, notify: 'webhook', destinationIds: ['webhook:chat'] },
    ]);

    result.setEscalationDestinationIds(1, ['email', 'webhook:pager', 'webhook:chat']);
    expect(escalation().levels[1].notify).toBe('all');
  });
});
