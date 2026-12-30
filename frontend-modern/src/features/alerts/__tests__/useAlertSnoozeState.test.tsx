import { renderHook } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { createStore, unwrap } from 'solid-js/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertsAPI } from '@/api/alerts';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import type { Alert, AlertDeliveryDiagnosis } from '@/types/api';
import { setOrgID } from '@/utils/apiClient';

import { isAlertSnoozed, useAlertSnoozeState } from '../useAlertSnoozeState';

vi.mock('@/api/alerts', () => ({ AlertsAPI: { snooze: vi.fn(), unsnooze: vi.fn() } }));
vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn() },
}));
vi.mock('@/utils/logger', () => ({ logger: { error: vi.fn() } }));

function makeAlert(): Alert {
  return {
    id: 'cpu:vm/100',
    type: 'cpu',
    level: 'critical',
    resourceId: 'vm/100',
    resourceName: 'vm-100',
    message: 'CPU is critical',
    startTime: '2026-08-27T11:00:00Z',
    acknowledged: false,
  } as Alert;
}

describe('useAlertSnoozeState', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-08-27T12:00:00Z'));
    vi.clearAllMocks();
  });

  afterEach(() => {
    setOrgID(null);
    vi.useRealTimers();
  });

  it('optimistically snoozes and resumes the canonical operational record', async () => {
    const [alerts] = createSignal([makeAlert()]);
    const updateAlert = vi.fn();
    vi.mocked(AlertsAPI.snooze).mockResolvedValue({
      success: true,
      snoozedUntil: '2026-08-27T14:00:00Z',
    });
    vi.mocked(AlertsAPI.unsnooze).mockResolvedValue({ success: true });
    const { result } = renderHook(() => useAlertSnoozeState({ alerts, updateAlert }));

    await result.handleSnooze(alerts()[0], new Date('2026-08-27T14:00:00Z'));
    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(true);
    expect(AlertsAPI.snooze).toHaveBeenCalledWith('cpu:vm/100', '2026-08-27T14:00:00.000Z', {
      expectedOrgID: 'default',
      retry: false,
    });
    expect(notificationStore.success).toHaveBeenCalledWith(
      expect.stringMatching(/^Alert snoozed until /),
    );

    await result.handleUnsnooze(result.effectiveAlerts()[0]);
    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(false);
    expect(result.effectiveAlerts()[0].operationalRecord?.state).toBe('open');
    expect(AlertsAPI.unsnooze).toHaveBeenCalledWith('cpu:vm/100', {
      expectedOrgID: 'default',
      retry: false,
    });
  });

  it('only posts a notice if the row can no longer report the result', async () => {
    const [alerts] = createSignal([makeAlert()]);
    const { result } = renderHook(() => useAlertSnoozeState({ alerts, updateAlert: vi.fn() }));
    const present = vi.fn().mockReturnValue(true);
    const until = new Date('2026-08-27T14:00:00Z');
    vi.mocked(AlertsAPI.snooze).mockRejectedValueOnce(new Error('offline'));
    await expect(result.handleSnooze(alerts()[0], until, present)).rejects.toThrow('offline');
    expect(present).toHaveBeenCalledWith({ kind: 'error', message: 'Snooze failed. Try again.' });
    expect(notificationStore.error).not.toHaveBeenCalled();

    vi.mocked(AlertsAPI.snooze).mockResolvedValueOnce({
      success: true,
      snoozedUntil: until.toISOString(),
    });
    await result.handleSnooze(alerts()[0], until, present);
    expect(present).toHaveBeenLastCalledWith({
      kind: 'success',
      message: expect.stringMatching(/^Alert snoozed until /),
    });
    expect(notificationStore.success).not.toHaveBeenCalled();

    present.mockReturnValue(false);
    vi.mocked(AlertsAPI.unsnooze).mockRejectedValueOnce(new Error('offline'));
    await expect(result.handleUnsnooze(result.effectiveAlerts()[0], present)).rejects.toThrow(
      'offline',
    );
    expect(notificationStore.error).toHaveBeenCalledOnce();
    expect(notificationStore.error).toHaveBeenCalledWith('Resume failed. Try again.');
  });

  it('restores the prior record when snooze persistence fails', async () => {
    const [alerts] = createSignal([makeAlert()]);
    const updateAlert = vi.fn();
    vi.mocked(AlertsAPI.snooze).mockRejectedValue(new Error('offline'));
    const { result } = renderHook(() => useAlertSnoozeState({ alerts, updateAlert }));

    await expect(
      result.handleSnooze(alerts()[0], new Date('2026-08-27T14:00:00Z')),
    ).rejects.toThrow('offline');
    expect(result.effectiveAlerts()[0].operationalRecord).toBeUndefined();
    expect(notificationStore.error).toHaveBeenCalledWith('Snooze failed. Try again.');
  });

  it.each([false, true])(
    'restores a failed resume and allows retry (acknowledged=%s)',
    async (acknowledged) => {
      const original = makeAlert();
      original.acknowledged = acknowledged;
      const [alerts, setAlerts] = createSignal([original]);
      const updateAlert = vi.fn((id: string, updates: Partial<Alert>) => {
        setAlerts((current) =>
          current.map((alert) => (alert.id === id ? { ...alert, ...updates } : alert)),
        );
      });
      vi.mocked(AlertsAPI.snooze).mockResolvedValue({
        success: true,
        snoozedUntil: '2026-08-27T14:00:00Z',
      });
      const { result } = renderHook(() => useAlertSnoozeState({ alerts, updateAlert }));
      await result.handleSnooze(alerts()[0], new Date('2026-08-27T14:00:00Z'));
      const suppressedRecord = alerts()[0].operationalRecord;
      vi.mocked(notificationStore.success).mockClear();

      let rejectResume!: (error: Error) => void;
      vi.mocked(AlertsAPI.unsnooze).mockImplementationOnce(
        () =>
          new Promise((_resolve, reject) => {
            rejectResume = reject;
          }),
      );
      const pending = result.handleUnsnooze(result.effectiveAlerts()[0]);
      const rejected = expect(pending).rejects.toThrow('offline');
      expect(result.processing().has(original.id)).toBe(true);
      expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(false);
      rejectResume(new Error('offline'));
      await rejected;

      expect(result.processing().has(original.id)).toBe(false);
      expect(result.effectiveAlerts()[0].operationalRecord).toEqual(suppressedRecord);
      expect(alerts()[0].operationalRecord).toEqual(suppressedRecord);
      expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(true);
      expect(notificationStore.success).not.toHaveBeenCalled();
      expect(notificationStore.error).toHaveBeenCalledWith('Resume failed. Try again.');

      vi.mocked(AlertsAPI.unsnooze).mockResolvedValueOnce({ success: true });
      await result.handleUnsnooze(result.effectiveAlerts()[0]);
      expect(result.processing().size).toBe(0);
      expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(false);
      expect(alerts()[0].operationalRecord?.state).toBe(acknowledged ? 'acknowledged' : 'open');
      expect(alerts()[0].operationalRecord?.suppression).toBeUndefined();
      expect(notificationStore.success).toHaveBeenCalledTimes(1);
    },
  );

  it('keeps the snooze when a live update without operational records replaces the alert', async () => {
    const [alerts, setAlerts] = createSignal([makeAlert()]);
    const updateAlert = (id: string, updates: Partial<Alert>) =>
      setAlerts((current) =>
        current.map((alert) => (alert.id === id ? { ...alert, ...updates } : alert)),
      );
    const [deliveryDiagnoses, setDeliveryDiagnoses] = createSignal<
      Record<string, AlertDeliveryDiagnosis>
    >({});
    let server: Record<string, AlertDeliveryDiagnosis> = {};
    const refreshDeliveryDiagnoses = async () => void setDeliveryDiagnoses(server);
    vi.mocked(AlertsAPI.snooze).mockImplementation(async (_id, until) => {
      server = {
        'cpu:vm/100': { reason: 'snoozed', suppressedUntil: until } as AlertDeliveryDiagnosis,
      };
      return { success: true, snoozedUntil: until };
    });
    vi.mocked(AlertsAPI.unsnooze).mockImplementation(async () => {
      server = {};
      return { success: true };
    });
    const { result } = renderHook(() =>
      useAlertSnoozeState({ alerts, updateAlert, deliveryDiagnoses, refreshDeliveryDiagnoses }),
    );

    await result.handleSnooze(alerts()[0], new Date('2026-08-27T14:00:00Z'));
    setAlerts([makeAlert()]);
    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(true);

    await result.handleUnsnooze(result.effectiveAlerts()[0]);
    setAlerts([makeAlert()]);
    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(false);
  });

  it('ignores a failed snooze rollback and stale error toast after switching organizations', async () => {
    setOrgID('org-alpha');
    const [alerts, setAlerts] = createSignal([makeAlert()]);
    const updateAlert = vi.fn();
    let rejectSnooze!: (error: Error) => void;
    vi.mocked(AlertsAPI.snooze).mockImplementationOnce(
      () =>
        new Promise((_resolve, reject) => {
          rejectSnooze = reject;
        }),
    );
    const { result } = renderHook(() => useAlertSnoozeState({ alerts, updateAlert }));

    const pending = result.handleSnooze(alerts()[0], new Date('2026-08-27T14:00:00Z'));
    expect(result.processing().has('cpu:vm/100')).toBe(true);
    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(true);

    // Switch to another organization whose alert shares the same ID and is already snoozed.
    const betaSnoozed: Alert = {
      ...makeAlert(),
      resourceName: 'beta-vm-100',
      operationalRecord: {
        id: 'alert:cpu:vm/100',
        canonicalSpecId: 'cpu',
        subjectResourceId: 'vm/100',
        state: 'suppressed',
        severity: 'warning',
        firstObservedAt: '2026-08-27T11:00:00Z',
        lastObservedAt: '2026-08-27T11:55:00Z',
        stateChangedAt: '2026-08-27T11:55:00Z',
        evidenceIds: [],
        causeKey: 'cpu:vm/100',
        relatedResourceIds: [],
        suppression: {
          at: '2026-08-27T11:55:00Z',
          by: 'operator:beta',
          reason: 'user_snooze',
          expiresAt: '2026-08-27T16:00:00Z',
        },
      },
    };
    setOrgID('org-beta');
    setAlerts([betaSnoozed]);
    eventBus.emit('org_switched', 'org-beta');
    updateAlert.mockClear();

    expect(result.processing().size).toBe(0);
    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(true);

    rejectSnooze(new Error('alpha backend failed'));
    await pending;

    expect(updateAlert).not.toHaveBeenCalled();
    expect(notificationStore.error).not.toHaveBeenCalled();
    expect(notificationStore.success).not.toHaveBeenCalled();
    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(true);
  });

  it('ignores a failed resume rollback and error toast after unmount', async () => {
    const snoozedAlert: Alert = {
      ...makeAlert(),
      operationalRecord: {
        id: 'alert:cpu:vm/100',
        canonicalSpecId: 'cpu',
        subjectResourceId: 'vm/100',
        state: 'suppressed',
        severity: 'critical',
        firstObservedAt: '2026-08-27T11:00:00Z',
        lastObservedAt: '2026-08-27T11:55:00Z',
        stateChangedAt: '2026-08-27T11:55:00Z',
        evidenceIds: [],
        causeKey: 'cpu:vm/100',
        relatedResourceIds: [],
        suppression: {
          at: '2026-08-27T11:55:00Z',
          by: 'operator:alpha',
          reason: 'user_snooze',
          expiresAt: '2026-08-27T16:00:00Z',
        },
      },
    };
    const [alerts] = createSignal([snoozedAlert]);
    const updateAlert = vi.fn();
    let rejectUnsnooze!: (error: Error) => void;
    vi.mocked(AlertsAPI.unsnooze).mockImplementationOnce(
      () =>
        new Promise((_resolve, reject) => {
          rejectUnsnooze = reject;
        }),
    );
    const { result, cleanup } = renderHook(() => useAlertSnoozeState({ alerts, updateAlert }));

    const pending = result.handleUnsnooze(alerts()[0]);
    cleanup();
    updateAlert.mockClear();

    rejectUnsnooze(new Error('offline'));
    await pending;

    expect(updateAlert).not.toHaveBeenCalled();
    expect(notificationStore.error).not.toHaveBeenCalled();
  });

  it('suppresses stale diagnosis refresh and success toast across org round-trips', async () => {
    setOrgID('org-alpha');
    const [alerts] = createSignal([makeAlert()]);
    const updateAlert = vi.fn();
    const refreshDeliveryDiagnoses = vi.fn().mockResolvedValue(undefined);
    let resolveSnooze!: (value: { success: boolean; snoozedUntil: string }) => void;
    vi.mocked(AlertsAPI.snooze).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveSnooze = resolve;
        }),
    );
    const { result } = renderHook(() =>
      useAlertSnoozeState({ alerts, updateAlert, refreshDeliveryDiagnoses }),
    );

    const pending = result.handleSnooze(alerts()[0], new Date('2026-08-27T14:00:00Z'));

    // Switching away and back still retires the earlier scope version.
    setOrgID('org-beta');
    eventBus.emit('org_switched', 'org-beta');
    setOrgID('org-alpha');
    eventBus.emit('org_switched', 'org-alpha');

    resolveSnooze({ success: true, snoozedUntil: '2026-08-27T14:00:00.000Z' });
    await pending;

    expect(refreshDeliveryDiagnoses).not.toHaveBeenCalled();
    expect(notificationStore.success).not.toHaveBeenCalled();
  });

  it('suppresses the success toast when the org switches during diagnosis refresh', async () => {
    setOrgID('org-alpha');
    const [alerts] = createSignal([makeAlert()]);
    const updateAlert = vi.fn();
    let resolveDiagnoses!: () => void;
    const refreshDeliveryDiagnoses = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          resolveDiagnoses = resolve;
        }),
    );
    vi.mocked(AlertsAPI.snooze).mockResolvedValueOnce({
      success: true,
      snoozedUntil: '2026-08-27T14:00:00.000Z',
    });
    const { result } = renderHook(() =>
      useAlertSnoozeState({ alerts, updateAlert, refreshDeliveryDiagnoses }),
    );

    const pending = result.handleSnooze(alerts()[0], new Date('2026-08-27T14:00:00Z'));
    await vi.waitFor(() => expect(refreshDeliveryDiagnoses).toHaveBeenCalledTimes(1));

    setOrgID('org-beta');
    eventBus.emit('org_switched', 'org-beta');
    resolveDiagnoses();
    await pending;

    expect(notificationStore.success).not.toHaveBeenCalled();
  });

  it.each(['snooze', 'resume'] as const)(
    'keeps a newer server update when %s fails late',
    async (action) => {
      const [alerts, setAlert] = createStore([makeAlert()]);
      const updateAlert = (_id: string, updates: Partial<Alert>) =>
        setAlert(0, structuredClone(unwrap(updates)));
      const { result } = renderHook(() =>
        useAlertSnoozeState({ alerts: () => alerts, updateAlert }),
      );
      const until = new Date('2026-08-27T14:00:00Z');
      const failure = new Error('offline');

      if (action === 'resume') {
        vi.mocked(AlertsAPI.snooze).mockResolvedValueOnce({
          success: true,
          snoozedUntil: until.toISOString(),
        });
        await result.handleSnooze(alerts[0], until);
        vi.mocked(AlertsAPI.unsnooze).mockRejectedValueOnce(failure);
      } else {
        vi.mocked(AlertsAPI.snooze).mockRejectedValueOnce(failure);
      }

      const pending =
        action === 'resume'
          ? result.handleUnsnooze(alerts[0])
          : result.handleSnooze(alerts[0], until);
      // A refresh reconciles the same record object in place before rejection arrives.
      const changedAt = '2026-08-27T12:00:05Z';
      setAlert(0, 'operationalRecord', 'stateChangedAt', changedAt);
      await expect(pending).rejects.toThrow('offline');
      expect(alerts[0].operationalRecord?.stateChangedAt).toBe(changedAt);
      expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(action === 'snooze');
      expect(result.processing().size).toBe(0);
    },
  );

  it.each(['snooze', 'resume'] as const)(
    'restores the prior store record when %s fails without a newer server update',
    async (action) => {
      const initialUntil = '2026-08-27T14:00:00.000Z';
      const initialAlert: Alert = {
        ...makeAlert(),
        operationalRecord: {
          id: 'alert:cpu:vm/100',
          canonicalSpecId: 'cpu',
          subjectResourceId: 'vm/100',
          state: action === 'resume' ? 'suppressed' : 'open',
          severity: 'critical',
          firstObservedAt: '2026-08-27T11:00:00Z',
          lastObservedAt: '2026-08-27T11:55:00Z',
          stateChangedAt: '2026-08-27T11:55:00Z',
          suppression:
            action === 'resume'
              ? {
                  at: '2026-08-27T11:55:00Z',
                  by: 'admin',
                  reason: 'user_snooze',
                  expiresAt: initialUntil,
                }
              : undefined,
          evidenceIds: [],
          causeKey: 'cpu:vm/100',
          relatedResourceIds: [],
        },
      };
      const [alerts, setAlert] = createStore([initialAlert]);
      const updateAlert = (_id: string, updates: Partial<Alert>) =>
        setAlert(0, { ...alerts[0], ...structuredClone(unwrap(updates)) });
      const { result } = renderHook(() =>
        useAlertSnoozeState({ alerts: () => alerts, updateAlert }),
      );

      if (action === 'resume') {
        vi.mocked(AlertsAPI.unsnooze).mockRejectedValueOnce(new Error('offline'));
        await expect(result.handleUnsnooze(result.effectiveAlerts()[0])).rejects.toThrow('offline');
        expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(true);
        expect(alerts[0].operationalRecord?.state).toBe('suppressed');
        expect(alerts[0].operationalRecord?.suppression?.expiresAt).toBe(initialUntil);
      } else {
        vi.mocked(AlertsAPI.snooze).mockRejectedValueOnce(new Error('offline'));
        await expect(
          result.handleSnooze(result.effectiveAlerts()[0], new Date('2026-08-27T13:00:00Z')),
        ).rejects.toThrow('offline');
        expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(false);
        expect(alerts[0].operationalRecord?.state).toBe('open');
        expect(alerts[0].operationalRecord?.suppression).toBeUndefined();
      }
      expect(result.processing().size).toBe(0);
    },
  );

  it('restores diagnosed snooze state when resume fails after a live update dropped operationalRecord', async () => {
    const [alerts, setAlerts] = createSignal([makeAlert()]);
    const updateAlert = (id: string, updates: Partial<Alert>) =>
      setAlerts((current) =>
        current.map((alert) => (alert.id === id ? { ...alert, ...updates } : alert)),
      );
    const [deliveryDiagnoses] = createSignal<Record<string, AlertDeliveryDiagnosis>>({
      'cpu:vm/100': {
        reason: 'snoozed',
        suppressedUntil: '2026-08-27T14:00:00.000Z',
      } as AlertDeliveryDiagnosis,
    });
    vi.mocked(AlertsAPI.unsnooze).mockRejectedValueOnce(new Error('offline'));
    const { result } = renderHook(() =>
      useAlertSnoozeState({ alerts, updateAlert, deliveryDiagnoses }),
    );

    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(true);
    await expect(result.handleUnsnooze(result.effectiveAlerts()[0])).rejects.toThrow('offline');
    expect(alerts()[0].operationalRecord).toBeUndefined();
    expect(isAlertSnoozed(result.effectiveAlerts()[0])).toBe(true);
    expect(result.processing().size).toBe(0);
  });
});
