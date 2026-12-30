import { renderHook } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertsAPI } from '@/api/alerts';
import { createAlertAcknowledgementRequests } from '@/stores/alertAcknowledgementRequests';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import type { Alert, AlertDeliveryDiagnosis } from '@/types/api';
import { setOrgID } from '@/utils/apiClient';
import { RELATIVE_TIME_TICK_MS } from '@/utils/relativeTimeClock';

import { useAlertOverviewState } from '../useAlertOverviewState';

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    getDeliveryDiagnoses: vi.fn(),
    getHistory: vi.fn(),
    acknowledge: vi.fn(),
    bulkAcknowledge: vi.fn(),
    unacknowledge: vi.fn(),
  },
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    error: vi.fn(),
    success: vi.fn(),
  },
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    error: vi.fn(),
  },
}));

function makeAlert(id: string, startTime: string, acknowledged = false): Alert {
  return {
    id,
    type: 'cpu',
    level: 'warning',
    resourceId: `vm-${id}`,
    resourceName: `VM ${id}`,
    node: 'node-1',
    message: `CPU high on ${id}`,
    startTime,
    acknowledged,
  } as Alert;
}

describe('useAlertOverviewState', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-03-22T12:00:00Z'));
    setOrgID('default');
    vi.mocked(AlertsAPI.getDeliveryDiagnoses).mockReset().mockResolvedValue([]);
    vi.mocked(AlertsAPI.getHistory).mockReset().mockResolvedValue([]);
    vi.mocked(AlertsAPI.acknowledge).mockReset();
    vi.mocked(AlertsAPI.unacknowledge).mockReset();
    vi.mocked(AlertsAPI.bulkAcknowledge).mockReset();
    vi.mocked(notificationStore.success).mockReset();
    vi.mocked(notificationStore.error).mockReset();
  });

  afterEach(() => {
    setOrgID('default');
    vi.useRealTimers();
  });

  it('invalidates pending diagnosis reads when the active set becomes empty', async () => {
    let finish!: (value: AlertDeliveryDiagnosis[]) => void;
    vi.mocked(AlertsAPI.getDeliveryDiagnoses).mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve;
      }),
    );
    const [activeAlerts, setActiveAlerts] = createSignal<Record<string, Alert>>({
      a1: makeAlert('a1', new Date().toISOString()),
    });
    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts,
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );
    expect(AlertsAPI.getDeliveryDiagnoses).toHaveBeenCalledOnce();
    setActiveAlerts({});
    finish([{ alertIdentifier: 'a1', reason: 'ready' } as AlertDeliveryDiagnosis]);
    await Promise.resolve();
    expect(result.deliveryDiagnoses()).toEqual({});
  });

  it('does not accept an older success when a newer periodic refresh fails', async () => {
    let finishOlder!: (value: AlertDeliveryDiagnosis[]) => void;
    const retained = {
      alertIdentifier: 'a1',
      reason: 'notifications_disabled',
    } as AlertDeliveryDiagnosis;
    vi.mocked(AlertsAPI.getDeliveryDiagnoses)
      .mockResolvedValueOnce([retained])
      .mockReturnValueOnce(
        new Promise((resolve) => {
          finishOlder = resolve;
        }),
      )
      .mockRejectedValueOnce(new Error('refresh unavailable'));
    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts: () => ({ a1: makeAlert('a1', new Date().toISOString()) }),
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );
    await Promise.resolve();
    expect(result.deliveryDiagnoses()).toEqual({ a1: retained });
    await vi.advanceTimersByTimeAsync(60_000);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(AlertsAPI.getDeliveryDiagnoses).toHaveBeenCalledTimes(3);
    finishOlder([{ alertIdentifier: 'a1', reason: 'ready' } as AlertDeliveryDiagnosis]);
    await Promise.resolve();
    expect(result.deliveryDiagnoses()).toEqual({ a1: retained });
  });

  it('refreshes diagnoses once a minute, not on the 30-second age clock', async () => {
    renderHook(() =>
      useAlertOverviewState({
        activeAlerts: () => ({ a1: makeAlert('a1', new Date().toISOString()) }),
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );
    expect(AlertsAPI.getDeliveryDiagnoses).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(RELATIVE_TIME_TICK_MS);
    expect(AlertsAPI.getDeliveryDiagnoses).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(60_000 - RELATIVE_TIME_TICK_MS);
    expect(AlertsAPI.getDeliveryDiagnoses).toHaveBeenCalledTimes(2);
  });

  it('ignores pending responses and stops periodic reads after disposal', async () => {
    let finish!: (value: AlertDeliveryDiagnosis[]) => void;
    vi.mocked(AlertsAPI.getDeliveryDiagnoses).mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve;
      }),
    );
    const { result, cleanup } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts: () => ({ a1: makeAlert('a1', new Date().toISOString()) }),
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );
    cleanup();
    finish([{ alertIdentifier: 'a1', reason: 'ready' } as AlertDeliveryDiagnosis]);
    await Promise.resolve();
    await vi.advanceTimersByTimeAsync(120_000);
    expect(result.deliveryDiagnoses()).toEqual({});
    expect(AlertsAPI.getDeliveryDiagnoses).toHaveBeenCalledOnce();
  });

  it('retires both counts of a partial result if a successful alert is restored', async () => {
    const a1 = makeAlert('a1', new Date().toISOString());
    const a2 = makeAlert('a2', a1.startTime);
    const [active, setActive] = createStore<Record<string, Alert>>({ a1, a2 });
    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts: () => active,
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: (id, fields) => setActive(id, fields),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );
    vi.mocked(AlertsAPI.bulkAcknowledge).mockResolvedValueOnce({
      results: [
        { alertIdentifier: 'a1', success: true },
        { alertIdentifier: 'a2', success: false },
      ],
    });
    await result.handleGroupAcknowledge([a1, a2]);
    expect(result.bulkAcknowledgementErrors().map((item) => item.message)).toEqual([
      '1 acknowledged, 1 failed.',
    ]);
    expect(active.a1.acknowledged).toBe(true);
    setActive('a1', { acknowledged: false });
    expect(result.bulkAcknowledgementErrors()).toEqual([]);
    expect(notificationStore.error).not.toHaveBeenCalled();
    expect(notificationStore.success).not.toHaveBeenCalled();
  });

  it('keeps separate failures for active occurrences and drops a late failure on a new occurrence', async () => {
    const a1 = makeAlert('a1', new Date(Date.now() - 60_000).toISOString());
    const a2 = makeAlert('a2', a1.startTime);
    const [activeAlerts, setActiveAlerts] = createSignal<Record<string, Alert>>({ a1, a2 });
    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts,
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );
    vi.mocked(AlertsAPI.acknowledge).mockRejectedValue(new Error('refused'));
    await result.handleAlertAcknowledgement(a1);
    await result.handleAlertAcknowledgement(a2);
    expect(result.acknowledgementError(a1)).toBeTruthy();
    expect(result.acknowledgementError(a2)).toBeTruthy();
    setActiveAlerts({ a1 });
    expect(result.acknowledgementError(a2)).toBeUndefined();
    expect(result.acknowledgementError(a1)).toBeTruthy();
    vi.advanceTimersByTime(1500);
    const pending = result.handleAlertAcknowledgement(a1);
    const replacement = makeAlert('a1', new Date().toISOString());
    setActiveAlerts({ a1: replacement });
    await pending;
    expect(result.acknowledgementError(replacement)).toBeUndefined();
    expect(notificationStore.error).not.toHaveBeenCalled();
  });

  it('announces a request that finishes after leaving Overview', async () => {
    const a1 = makeAlert('a1', new Date().toISOString());
    const { result, cleanup } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts: () => ({ a1 }),
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );
    vi.mocked(AlertsAPI.acknowledge).mockRejectedValueOnce(new Error('refused'));
    const request = result.handleAlertAcknowledgement(a1);
    cleanup();
    await request;
    expect(notificationStore.error).toHaveBeenCalledOnce();
    expect(notificationStore.error).toHaveBeenCalledWith('Failed to acknowledge alert');
  });

  it('owns overview stats, filtering, and acknowledge flows outside the tab shell', async () => {
    const now = Date.now();
    const warning = () => makeAlert('warning', new Date(now - 60_000).toISOString(), false);
    // Keyed like the websocket store: updateAlert merges into the stored
    // alert and server payloads replace it in place.
    const [alertsById, setAlertsById] = createStore<Record<string, Alert>>({
      warning: warning(),
      acknowledged: makeAlert('acknowledged', new Date(now - 2 * 60_000).toISOString(), true),
      old: makeAlert('old', new Date(now - 3 * 86_400_000).toISOString(), false),
    });
    const activeAlerts = () => alertsById;
    const [showAcknowledged, setShowAcknowledged] = createSignal(false);
    const updateAlert = vi.fn((alertIdentifier: string, updates: Partial<Alert>) => {
      setAlertsById(alertIdentifier, { ...alertsById[alertIdentifier], ...updates });
    });

    vi.mocked(AlertsAPI.acknowledge).mockResolvedValue(undefined as any);
    vi.mocked(AlertsAPI.unacknowledge).mockResolvedValue(undefined as any);
    vi.mocked(AlertsAPI.bulkAcknowledge).mockResolvedValue({
      results: [{ alertIdentifier: 'old', success: false }],
    } as any);

    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts,
        overrides: () => [],
        showAcknowledged,
        updateAlert,
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );

    await vi.advanceTimersByTimeAsync(0);
    expect(result.alertStats()).toMatchObject({
      active: 2,
      acknowledged: 1,
      total24h: 2,
      overrides: 0,
    });
    expect(result.filteredAlerts().map((alert) => alert.id)).toEqual(['warning', 'old']);

    await result.handleAlertAcknowledgement(activeAlerts().warning);

    expect(AlertsAPI.acknowledge).toHaveBeenCalledWith('warning', undefined, {
      expectedOrgID: 'default',
      retry: false,
    });
    expect(updateAlert).toHaveBeenCalledWith(
      'warning',
      expect.objectContaining({ acknowledged: true }),
    );
    expect(result.acknowledgementStatus()).toBe('Alert acknowledged');
    expect(notificationStore.success).not.toHaveBeenCalled();
    expect(result.processingAlerts().has('warning')).toBe(true);
    // Hiding/counting acknowledgement is not deletion or measured recovery.
    expect(result.alertStats()).toMatchObject({ active: 1, acknowledged: 2 });
    expect(result.filteredAlerts().map((alert) => alert.id)).toEqual(['old']);
    expect(Object.keys(activeAlerts())).toHaveLength(3);
    setShowAcknowledged(true);
    expect(result.filteredAlerts().map((alert) => alert.id)).toEqual([
      'old',
      'warning',
      'acknowledged',
    ]);
    setShowAcknowledged(false);
    // The server confirms, then another session unacknowledges: the card
    // returns without a reload.
    setAlertsById('warning', reconcile({ ...warning(), acknowledged: true, ackUser: 'admin' }));
    expect(result.filteredAlerts().map((alert) => alert.id)).toEqual(['old']);
    setAlertsById('warning', reconcile(warning()));
    expect(result.filteredAlerts().map((alert) => alert.id)).toEqual(['warning', 'old']);
    expect(result.alertStats()).toMatchObject({ active: 2, acknowledged: 1 });

    vi.advanceTimersByTime(1500);
    expect(result.processingAlerts().has('warning')).toBe(false);

    await result.handleAlertAcknowledgement(alertsById.warning);
    vi.advanceTimersByTime(1500);
    await result.handleBulkAcknowledge();

    expect(AlertsAPI.bulkAcknowledge).toHaveBeenCalledWith(['old'], undefined, {
      expectedOrgID: 'default',
      retry: false,
    });
    expect(updateAlert).toHaveBeenCalledWith(
      'warning',
      expect.objectContaining({ acknowledged: true }),
    );
    expect(result.bulkAcknowledgementErrors().map((item) => item.message)).toEqual([
      'Failed to acknowledge 1 alert.',
    ]);
    expect(notificationStore.error).not.toHaveBeenCalled();
  });

  it('keeps a stable id order for alerts sharing a startTime (#1218)', () => {
    const sharedStart = new Date(Date.now() - 60_000).toISOString();
    const [activeAlerts] = createSignal<Record<string, Alert>>({
      zeta: makeAlert('zeta', sharedStart),
      alpha: makeAlert('alpha', sharedStart),
      mid: makeAlert('mid', sharedStart),
    });

    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts,
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );

    expect(result.filteredAlerts().map((alert) => alert.id)).toEqual(['alpha', 'mid', 'zeta']);
  });

  it('counts alerts that already closed, and the open firing once', async () => {
    const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
    const open = makeAlert('open', ago(5));
    vi.mocked(AlertsAPI.getHistory).mockResolvedValue([
      makeAlert('open', ago(5)),
      makeAlert('open', ago(300)),
      makeAlert('closed', ago(120)),
    ]);
    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts: () => ({ open }),
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );

    // Until history answers, the open alert alone is not the day's total.
    expect(result.alertStats().total24h).toBeNull();
    await vi.advanceTimersByTimeAsync(0);
    expect(AlertsAPI.getHistory).toHaveBeenCalledWith(
      expect.objectContaining({ startTime: ago(24 * 60) }),
      { expectedOrgID: 'default' },
    );
    expect(result.alertStats()).toMatchObject({ active: 1, total24h: 3 });

    // A failed refresh keeps the last total.
    vi.mocked(AlertsAPI.getHistory).mockRejectedValue(new Error('unavailable'));
    await vi.advanceTimersByTimeAsync(60_000);
    expect(result.alertStats().total24h).toBe(3);

    // Another workspace never inherits it.
    eventBus.emit('org_switched', 'other');
    await vi.advanceTimersByTimeAsync(0);
    expect(result.alertStats().total24h).toBeNull();
  });

  it('counts alerts with missing startTime in total24h', async () => {
    const now = Date.now();
    const [activeAlerts] = createSignal<Record<string, Alert>>({
      recent: makeAlert('recent', new Date(now - 60_000).toISOString()),
      missing: { ...makeAlert('missing', ''), startTime: undefined as unknown as string },
      invalid: { ...makeAlert('invalid', 'bad-date'), startTime: 'not-a-date' },
      old: makeAlert('old', new Date(now - 3 * 86_400_000).toISOString()),
    });

    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts,
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );

    await vi.advanceTimersByTimeAsync(0);
    const stats = result.alertStats();
    expect(stats.active).toBe(4);
    expect(stats.total24h).toBe(3);
    expect(stats.acknowledged).toBe(0);
  });

  it('groups only explicit shared-system correlations across resources', () => {
    const startTime = new Date(Date.now() - 60_000).toISOString();
    const connection = {
      ...makeAlert('connection', startTime),
      resourceId: 'pve:delly',
      correlation: {
        key: 'pve:delly',
        kind: 'shared-system' as const,
        role: 'primary' as const,
        reason: 'proxmox-connection-ownership',
      },
    };
    const node = {
      ...makeAlert('node', startTime),
      resourceId: 'node/delly/pve-1',
      level: 'critical' as const,
      correlation: {
        key: 'pve:delly',
        kind: 'shared-system' as const,
        role: 'supporting' as const,
        reason: 'proxmox-node-membership',
      },
    };
    const [activeAlerts] = createSignal<Record<string, Alert>>({ connection, node });

    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts,
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );

    expect(result.groupedAlerts()).toEqual([
      expect.objectContaining({
        key: 'correlation:shared-system:pve:delly',
        primary: connection,
        related: [node],
        correlated: true,
      }),
    ]);
  });

  it('groups explicit infrastructure synthesis without hiding the supporting detector', () => {
    const startTime = new Date(Date.now() - 60_000).toISOString();
    const root = {
      ...makeAlert('root', startTime),
      resourceId: 'agent:edge-1',
      correlation: {
        key: 'infrastructure:root',
        kind: 'infrastructure-incident' as const,
        role: 'primary' as const,
        reason: 'Supported by canonical relationships.',
        failureClass: 'runtime' as const,
        inference: 'supported-cause' as const,
      },
    };
    const symptom = {
      ...makeAlert('symptom', startTime),
      resourceId: 'availability:checkout',
      correlation: {
        key: 'infrastructure:root',
        kind: 'infrastructure-incident' as const,
        role: 'supporting' as const,
        reason: 'Grouped beneath Edge host.',
        failureClass: 'network-path' as const,
        inference: 'supported-cause' as const,
      },
    };
    const [activeAlerts] = createSignal<Record<string, Alert>>({ root, symptom });

    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts,
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );

    expect(result.groupedAlerts()).toEqual([
      expect.objectContaining({
        key: 'correlation:infrastructure-incident:infrastructure:root',
        primary: root,
        related: [symptom],
        correlated: true,
      }),
    ]);
  });

  it('does not infer correlation by truncating resource paths', () => {
    const startTime = new Date(Date.now() - 60_000).toISOString();
    const first = { ...makeAlert('first', startTime), resourceId: 'host/one/disk:sda' };
    const second = { ...makeAlert('second', startTime), resourceId: 'host/one/disk:sdb' };
    const [activeAlerts] = createSignal<Record<string, Alert>>({ first, second });

    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts,
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );

    expect(result.groupedAlerts()).toHaveLength(2);
    expect(result.groupedAlerts().every((group) => !group.correlated)).toBe(true);
  });

  it('still groups multiple detector signals for the exact same resource', () => {
    const startTime = new Date(Date.now() - 60_000).toISOString();
    const first = { ...makeAlert('first', startTime), resourceId: 'vm/delly/100' };
    const second = { ...makeAlert('second', startTime), resourceId: 'vm/delly/100' };
    const [activeAlerts] = createSignal<Record<string, Alert>>({ first, second });

    const { result } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts,
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );

    expect(result.groupedAlerts()).toEqual([
      expect.objectContaining({
        key: 'resource:vm/delly/100',
        related: [second],
        correlated: false,
      }),
    ]);
  });

  it('clears and reloads delivery diagnoses on org_switched and drops late responses from the previous org', async () => {
    let finishOrgADiagnosis!: (value: AlertDeliveryDiagnosis[]) => void;
    let finishOrgAHistory!: (value: Alert[]) => void;
    const orgADiagnosis = {
      alertIdentifier: 'shared-id',
      reason: 'notifications_disabled',
      status: 'suppressed',
    } as AlertDeliveryDiagnosis;
    const orgBDiagnosis = {
      alertIdentifier: 'shared-id',
      reason: 'ready',
      status: 'would_send',
    } as AlertDeliveryDiagnosis;

    vi.mocked(AlertsAPI.getDeliveryDiagnoses)
      .mockResolvedValueOnce([orgADiagnosis])
      .mockReturnValueOnce(
        new Promise((resolve) => {
          finishOrgADiagnosis = resolve;
        }),
      )
      .mockResolvedValueOnce([orgBDiagnosis]);
    vi.mocked(AlertsAPI.getHistory)
      .mockReturnValueOnce(
        new Promise((resolve) => {
          finishOrgAHistory = resolve;
        }),
      )
      .mockResolvedValueOnce([]);

    setOrgID('org-a');
    const sharedAlert = makeAlert('shared-id', new Date().toISOString());
    const { result, cleanup } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts: () => ({ 'shared-id': sharedAlert }),
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: vi.fn(),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );

    await Promise.resolve();
    expect(result.deliveryDiagnoses()).toEqual({ 'shared-id': orgADiagnosis });

    // Start a periodic refresh in org-a, then switch to org-b before it resolves.
    const staleRefresh = result.refreshDeliveryDiagnoses();
    setOrgID('org-b');
    eventBus.emit('org_switched', 'org-b');

    // Org-a diagnoses clear immediately while org-b loads.
    expect(result.deliveryDiagnoses()).toEqual({});
    await Promise.resolve();
    await Promise.resolve();
    expect(result.deliveryDiagnoses()).toEqual({ 'shared-id': orgBDiagnosis });
    expect(result.alertStats().total24h).toBe(1);

    // Late org-a responses must not overwrite org-b.
    finishOrgADiagnosis([orgADiagnosis]);
    finishOrgAHistory([
      makeAlert('closed-org-a-1', new Date().toISOString()),
      makeAlert('closed-org-a-2', new Date().toISOString()),
    ]);
    await staleRefresh;
    await Promise.resolve();
    expect(result.deliveryDiagnoses()).toEqual({ 'shared-id': orgBDiagnosis });
    expect(result.alertStats().total24h).toBe(1);
    cleanup();
  });

  it('refreshes delivery diagnoses immediately after restoring or acknowledging an alert', async () => {
    const [alertsById, setAlertsById] = createStore<Record<string, Alert>>({
      a1: makeAlert('a1', new Date().toISOString(), true),
    });
    const ackDiagnosis = {
      alertIdentifier: 'a1',
      status: 'suppressed',
      reason: 'acknowledged',
    } as AlertDeliveryDiagnosis;
    const restoredDiagnosis = {
      alertIdentifier: 'a1',
      status: 'suppressed',
      reason: 'rate_limited',
    } as AlertDeliveryDiagnosis;

    vi.mocked(AlertsAPI.getDeliveryDiagnoses)
      .mockResolvedValueOnce([ackDiagnosis])
      .mockResolvedValueOnce([restoredDiagnosis])
      .mockResolvedValueOnce([ackDiagnosis]);
    vi.mocked(AlertsAPI.unacknowledge).mockResolvedValue({ success: true });
    vi.mocked(AlertsAPI.acknowledge).mockResolvedValue({ success: true });

    const { result, cleanup } = renderHook(() =>
      useAlertOverviewState({
        activeAlerts: () => alertsById,
        overrides: () => [],
        showAcknowledged: () => true,
        updateAlert: (id, updates) => setAlertsById(id, { ...alertsById[id], ...updates }),
        acknowledgementRequests: createAlertAcknowledgementRequests(),
      }),
    );

    await Promise.resolve();
    expect(result.deliveryDiagnoses()).toEqual({ a1: ackDiagnosis });

    await result.handleAlertAcknowledgement(alertsById.a1);
    await Promise.resolve();
    expect(AlertsAPI.unacknowledge).toHaveBeenCalledWith('a1', {
      expectedOrgID: 'default',
      retry: false,
    });
    expect(AlertsAPI.getDeliveryDiagnoses).toHaveBeenCalledTimes(2);
    expect(result.deliveryDiagnoses()).toEqual({ a1: restoredDiagnosis });

    vi.advanceTimersByTime(1500);
    await result.handleAlertAcknowledgement(alertsById.a1);
    await Promise.resolve();
    expect(AlertsAPI.acknowledge).toHaveBeenCalledWith('a1', undefined, {
      expectedOrgID: 'default',
      retry: false,
    });
    expect(AlertsAPI.getDeliveryDiagnoses).toHaveBeenCalledTimes(3);
    expect(result.deliveryDiagnoses()).toEqual({ a1: ackDiagnosis });
    cleanup();
  });
});
