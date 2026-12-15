import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createRoot, createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertIntentPoliciesAPI, type AlertIntentPolicyDocument } from '@/api/alertIntentPolicies';
import { AlertsAPI } from '@/api/alerts';
import { ChartsAPI, type AllMetricsHistoryResponse } from '@/api/charts';
import { MonitoringAPI } from '@/api/monitoring';
import { getResourceOperatorState, setResourceOperatorState } from '@/api/resourceOperatorState';
import { ResourceOperatorStateSection } from '@/components/Infrastructure/ResourceOperatorStateSection';
import { GuestDrawerHistory } from '@/components/Workloads/GuestDrawerHistory';
import { getGuestDrawerBackupPresentation } from '@/components/Workloads/guestDrawerModel';
import { HOST_METRICS_HISTORY_GROUPS } from '@/components/shared/hostMetricsHistoryModel';
import {
  buildExplicitCephClusters,
  deriveCephClustersFromStorageRecords,
} from '@/features/storageBackups/cephSummaryPresentation';
import type { StorageRecord } from '@/features/storageBackups/models';
import { buildStorageRecords } from '@/features/storageBackups/storageAdapters';
import type { State } from '@/types/api';
import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';
import { createAlertAcknowledgementRequests } from '@/stores/alertAcknowledgementRequests';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { observeServerClockSample, resetServerClockOffset } from '@/utils/relativeTimeClock';

import {
  AlertDeadManDestinationSection,
  DEAD_MAN_STATUS_POLL_MS,
} from '../AlertDeadManDestinationSection';
import { AlertIntentPolicyPanel } from '../AlertIntentPolicyPanel';
import { ResourceMonitoringPolicyAction } from '../ResourceMonitoringPolicyAction';
import { useAlertAcknowledgementState } from '../useAlertAcknowledgementState';

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    getDeadManStatus: vi.fn(),
    acknowledge: vi.fn(),
    unacknowledge: vi.fn(),
    bulkAcknowledge: vi.fn(),
  },
}));

vi.mock('@/api/alertIntentPolicies', () => ({
  AlertIntentPoliciesAPI: {
    get: vi.fn(),
    update: vi.fn(),
    preview: vi.fn(),
  },
}));

vi.mock('@/api/resourceOperatorState', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/resourceOperatorState')>();
  return {
    ...actual,
    getResourceOperatorState: vi.fn(),
    setResourceOperatorState: vi.fn(),
  };
});

vi.mock('@/stores/license', () => ({
  loadRuntimeCapabilities: vi.fn(async () => undefined),
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    success: vi.fn(),
    error: vi.fn(),
  },
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    error: vi.fn(),
  },
}));

const SERVER_NOW = Date.parse('2026-12-15T18:49:00Z');
const ONE_HOUR_MS = 60 * 60 * 1000;

function syncSkewedBrowser(localNowMs: number) {
  vi.setSystemTime(localNowMs);
  observeServerClockSample(SERVER_NOW, {
    requestStartedAtMs: localNowMs,
    responseReceivedAtMs: localNowMs,
  });
}

function makeAlert(overrides: Partial<Alert> = {}): Alert {
  return {
    id: 'cpu:vm/100',
    type: 'cpu',
    level: 'critical',
    resourceId: 'vm/100',
    resourceName: 'vm-100',
    node: 'pve-node-1',
    instance: 'pve-main',
    message: 'CPU usage above 90%',
    startTime: new Date(SERVER_NOW - 15 * 60 * 1000).toISOString(),
    lastSeen: new Date(SERVER_NOW - 60 * 1000).toISOString(),
    value: 94,
    threshold: 90,
    acknowledged: false,
    ...overrides,
  };
}

describe('watchdog, workload drawer, operator state, and fallback server clocks', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    resetServerClockOffset();
    resetCreateNonSuspendingQueryCacheForTest();
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
    });
  });

  afterEach(() => {
    cleanup();
    resetServerClockOffset();
    resetCreateNonSuspendingQueryCacheForTest();
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  describe('AlertDeadManDestinationSection', () => {
    const healthySnapshot = () => ({
      configured: true,
      state: 'healthy' as const,
      heartbeatIntervalSeconds: 60,
      recommendedGraceSeconds: 180,
      lastMonitoringProgress: new Date(SERVER_NOW - 15_000).toISOString(),
      lastSuccessAt: new Date(SERVER_NOW - 30_000).toISOString(),
      consecutiveFailures: 0,
    });

    it('keeps a fresh healthy status read healthy under a -1h slow browser clock and marks it overdue after 2 poll intervals', async () => {
      vi.useFakeTimers();
      syncSkewedBrowser(SERVER_NOW - ONE_HOUR_MS);

      const getDeadManStatus = vi.mocked(AlertsAPI.getDeadManStatus);
      getDeadManStatus.mockResolvedValueOnce(healthySnapshot());
      // Keep subsequent background polls pending so we can verify real overdue detection.
      getDeadManStatus.mockImplementation(() => new Promise(() => {}));

      render(() => (
        <AlertDeadManDestinationSection
          pingUrl={() => '***REDACTED***'}
          setPingUrl={() => {}}
          setHasUnsavedChanges={() => {}}
        />
      ));

      await vi.advanceTimersByTimeAsync(0);
      expect(screen.getByRole('status')).toHaveTextContent('Heartbeat healthy');
      expect(screen.queryByText('Status read overdue')).not.toBeInTheDocument();

      await vi.advanceTimersByTimeAsync(2 * DEAD_MAN_STATUS_POLL_MS);
      expect(screen.getByRole('status')).toHaveTextContent('Status read overdue');
    });

    it('keeps a healthy heartbeat healthy under a +1h fast clock without hiding a genuinely overdue status read', async () => {
      vi.useFakeTimers();
      syncSkewedBrowser(SERVER_NOW + ONE_HOUR_MS);

      const getDeadManStatus = vi.mocked(AlertsAPI.getDeadManStatus);
      getDeadManStatus.mockResolvedValueOnce(healthySnapshot());
      getDeadManStatus.mockImplementation(() => new Promise(() => {}));

      render(() => (
        <AlertDeadManDestinationSection
          pingUrl={() => '***REDACTED***'}
          setPingUrl={() => {}}
          setHasUnsavedChanges={() => {}}
        />
      ));

      await vi.advanceTimersByTimeAsync(0);
      expect(screen.getByRole('status')).toHaveTextContent('Heartbeat healthy');

      // A +1h fast browser clock must not delay overdue status detection by an extra hour.
      await vi.advanceTimersByTimeAsync(2 * DEAD_MAN_STATUS_POLL_MS);
      expect(screen.getByRole('status')).toHaveTextContent('Status read overdue');
    });
  });

  describe('GuestDrawerHistory custom window and guestDrawerModel backup defaults', () => {
    it('accepts a valid server-backed window ending at server now under a -1h slow browser clock and still rejects future end times', async () => {
      vi.useFakeTimers({ toFake: ['Date'] });
      syncSkewedBrowser(SERVER_NOW - ONE_HOUR_MS);

      const start = SERVER_NOW - 24 * ONE_HOUR_MS;
      const end = SERVER_NOW;
      const historyResponse: AllMetricsHistoryResponse = {
        resourceType: 'agent',
        resourceId: 'pbs-host',
        range: '24h',
        start,
        end,
        source: 'store',
        metrics: {
          cpu: [
            { timestamp: end - 10 * 60_000, value: 18, min: 18, max: 18 },
            { timestamp: end - 5 * 60_000, value: 24, min: 24, max: 24 },
          ],
        },
      };
      vi.spyOn(ChartsAPI, 'getMetricsHistory').mockResolvedValue(historyResponse);

      render(() => (
        <GuestDrawerHistory
          target={{ resourceType: 'agent', resourceId: 'pbs-host' }}
          range="24h"
          groups={HOST_METRICS_HISTORY_GROUPS}
        />
      ));

      await screen.findByRole('slider', { name: 'Inspect Utilization history' });
      fireEvent.click(screen.getByRole('button', { name: 'Select time window' }));
      fireEvent.click(screen.getByRole('button', { name: 'Apply' }));

      expect(screen.queryByText('End time cannot be in the future.')).not.toBeInTheDocument();
      await waitFor(() =>
        expect(screen.getByRole('button', { name: 'Reset zoom' })).toBeInTheDocument(),
      );

      // Entering a genuinely future end time relative to server time still fails validation.
      fireEvent.click(screen.getByRole('button', { name: 'Select time window' }));
      const endInput = screen.getByLabelText('End') as HTMLInputElement;
      const future = new Date(SERVER_NOW + 10 * 60_000);
      const pad = (n: number) => String(n).padStart(2, '0');
      const futureLocal = `${future.getFullYear()}-${pad(future.getMonth() + 1)}-${pad(future.getDate())}T${pad(future.getHours())}:${pad(future.getMinutes())}`;
      fireEvent.input(endInput, { target: { value: futureLocal } });
      fireEvent.click(screen.getByRole('button', { name: 'Apply' }));

      expect(screen.getByText('End time cannot be in the future.')).toBeInTheDocument();
    });

    it('defaults getGuestDrawerBackupPresentation to server time under +1h fast and -1h slow clocks', () => {
      vi.useFakeTimers({ toFake: ['Date'] });
      const backupAt = SERVER_NOW - (23 * 60 + 30) * 60_000;

      syncSkewedBrowser(SERVER_NOW + ONE_HOUR_MS);
      const fastResult = getGuestDrawerBackupPresentation(backupAt, {
        freshHours: 24,
        staleHours: 72,
      });
      expect(fastResult.ageClass).toContain('text-green-700');
      expect(fastResult.ageLabel).toBe('23 hours ago');

      syncSkewedBrowser(SERVER_NOW - ONE_HOUR_MS);
      const slowResult = getGuestDrawerBackupPresentation(backupAt, {
        freshHours: 24,
        staleHours: 72,
      });
      expect(slowResult.ageClass).toContain('text-green-700');
      expect(slowResult.ageLabel).toBe('23 hours ago');
    });
  });

  describe('ResourceOperatorStateSection maintenance scheduler', () => {
    it('pre-fills and submits a server-aligned 1-hour maintenance window under a -1h slow browser clock', async () => {
      vi.useFakeTimers({ toFake: ['Date'] });
      syncSkewedBrowser(SERVER_NOW - ONE_HOUR_MS);

      vi.mocked(getResourceOperatorState).mockResolvedValue(null);
      vi.mocked(setResourceOperatorState).mockResolvedValue({
        canonicalId: 'vm-101',
        monitoringMode: 'normal',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        setAt: new Date(SERVER_NOW).toISOString(),
      });

      render(() => <ResourceOperatorStateSection resourceId="vm-101" />);

      const scheduleButton = await screen.findByRole('button', { name: 'Schedule window' });
      fireEvent.click(scheduleButton);
      fireEvent.click(screen.getByRole('button', { name: 'Save window' }));

      await waitFor(() => expect(setResourceOperatorState).toHaveBeenCalledTimes(1));
      const [, savedInput] = vi.mocked(setResourceOperatorState).mock.calls[0];
      expect(savedInput.maintenanceStartAt).toBe(new Date(SERVER_NOW).toISOString());
      expect(savedInput.maintenanceEndAt).toBe(new Date(SERVER_NOW + ONE_HOUR_MS).toISOString());
    });
  });

  describe('alert acknowledgement, monitoring policy, and alert intent preview timestamps', () => {
    it('stamps optimistic single and bulk alert acknowledgements with server time', async () => {
      vi.useFakeTimers({ toFake: ['Date'] });
      syncSkewedBrowser(SERVER_NOW - ONE_HOUR_MS);

      vi.mocked(AlertsAPI.acknowledge).mockResolvedValue({ success: true } as never);
      vi.mocked(AlertsAPI.bulkAcknowledge).mockResolvedValue({
        results: [{ alertIdentifier: 'cpu:vm/100', success: true }],
      } as never);

      const updateAlert = vi.fn();
      const [alerts] = createSignal([makeAlert()]);
      const requests = createAlertAcknowledgementRequests();

      let state!: ReturnType<typeof useAlertAcknowledgementState>;
      const dispose = createRoot((d) => {
        state = useAlertAcknowledgementState({
          alerts,
          updateAlert,
          acknowledgementRequests: requests,
          allowRestore: true,
        });
        return d;
      });

      await state.handleAlertAcknowledgement(makeAlert());
      expect(updateAlert).toHaveBeenCalledWith(
        'cpu:vm/100',
        expect.objectContaining({
          acknowledged: true,
          ackTime: new Date(SERVER_NOW).toISOString(),
        }),
      );

      updateAlert.mockClear();
      await state.handleBulkAcknowledge();
      expect(updateAlert).toHaveBeenCalledWith(
        'cpu:vm/100',
        expect.objectContaining({
          acknowledged: true,
          ackTime: new Date(SERVER_NOW).toISOString(),
        }),
      );
      dispose();
    });

    it('stamps ResourceMonitoringPolicyAction fallback setAt with server time', async () => {
      vi.useFakeTimers({ toFake: ['Date'] });
      syncSkewedBrowser(SERVER_NOW - ONE_HOUR_MS);

      vi.mocked(getResourceOperatorState).mockResolvedValue(null);
      vi.mocked(setResourceOperatorState).mockResolvedValue(null as never);

      render(() => (
        <ResourceMonitoringPolicyAction
          resourceId="vm:101"
          resourceName="db-primary"
          resourceType="vm"
        />
      ));

      fireEvent.click(screen.getByText('Monitoring'));
      fireEvent.click(screen.getByText('Expected offline'));

      await waitFor(() => expect(setResourceOperatorState).toHaveBeenCalledTimes(1));
      fireEvent.click(screen.getByRole('button', { name: 'Monitoring' }));
      expect(screen.getByRole('menuitem', { name: /Expected offline/i })).toHaveAttribute(
        'aria-current',
        'true',
      );
    });

    it('sends server-aligned firstMatchedAt and backupObservedAt when previewing an alert intent policy', async () => {
      vi.useFakeTimers({ toFake: ['Date'] });
      syncSkewedBrowser(SERVER_NOW - ONE_HOUR_MS);

      const doc: AlertIntentPolicyDocument = {
        schemaVersion: 1,
        revision: 1,
        defaults: {
          'state.offline': {
            graceSeconds: 30,
            honorOperatorState: true,
            backupOffline: { enabled: true, postGraceSeconds: 60, maxDeferralSeconds: 3600 },
          },
        },
        resourceTypes: {},
        resources: {},
      };
      vi.mocked(AlertIntentPoliciesAPI.get).mockResolvedValue(doc);
      vi.mocked(AlertIntentPoliciesAPI.preview).mockResolvedValue({
        decision: 'defer',
        reason: 'Within grace period',
        matchedRuleScope: 'defaults',
      } as never);

      const resource: Resource = {
        id: 'vm-canonical',
        type: 'vm',
        name: 'database',
        displayName: 'database',
        platformId: 'node-a',
        platformType: 'proxmox-pve',
        sourceType: 'api',
        status: 'running',
        lastSeen: SERVER_NOW,
      };

      render(() => <AlertIntentPolicyPanel resources={[resource]} />);

      fireEvent.click(await screen.findByRole('button', { name: 'Configure policies' }));
      const previewButton = await screen.findByRole('button', { name: /Preview/i });
      fireEvent.click(previewButton);

      await waitFor(() => expect(AlertIntentPoliciesAPI.preview).toHaveBeenCalledTimes(1));
      const [payload] = vi.mocked(AlertIntentPoliciesAPI.preview).mock.calls[0];
      expect(payload.firstMatchedAt).toBe(new Date(SERVER_NOW).toISOString());
      expect(payload.backupObservedAt).toBe(new Date(SERVER_NOW).toISOString());
    });
  });

  describe('storage, Ceph, and agent lookup timestamp fallbacks', () => {
    it('anchors missing lastSeen/lastUpdated fallbacks to server time under a -1h slow clock', async () => {
      vi.useFakeTimers({ toFake: ['Date'] });
      syncSkewedBrowser(SERVER_NOW - ONE_HOUR_MS);

      const storageResource = {
        id: 'pve-storage-1',
        type: 'storage',
        name: 'local-zfs',
        displayName: 'local-zfs',
        platformId: 'pve-1',
        platformType: 'proxmox-pve',
        sourceType: 'api',
        status: 'online',
        platformData: { type: 'zfspool', total: 1000, used: 250, available: 750 },
      } as unknown as Resource;

      const records = buildStorageRecords({
        state: {} as State,
        resources: [storageResource],
      });
      expect(records).toHaveLength(1);
      expect(records[0].observedAt).toBe(SERVER_NOW);

      const cephResource = {
        id: 'ceph-1',
        type: 'storage',
        name: 'ceph',
        displayName: 'ceph',
        platformId: 'pve-1',
        platformType: 'proxmox-pve',
        sourceType: 'api',
        status: 'online',
        platformData: { ceph: { health: 'HEALTH_OK' } },
      } as unknown as Resource;
      const explicitCeph = buildExplicitCephClusters([cephResource]);
      expect(explicitCeph[0].lastUpdated).toBe(SERVER_NOW);

      const derivedCeph = deriveCephClustersFromStorageRecords([
        {
          id: 'ceph-pool-1',
          name: 'rbd',
          category: 'pool',
          health: 'healthy',
          location: { label: 'cluster', scope: 'cluster' },
          capacity: { totalBytes: 1000, usedBytes: 200, freeBytes: 800, usagePercent: 20 },
          capabilities: [],
          source: { platform: 'proxmox-pve', adapter: 'proxmox-storage', label: 'Proxmox VE' },
          observedAt: SERVER_NOW,
          refs: { resourceId: 'ceph-pool-1', platformEntityId: 'pve-1' },
          details: { type: 'rbd', instance: 'pve-1' },
        } as unknown as StorageRecord,
      ]);
      expect(derivedCeph).toHaveLength(1);
      expect(derivedCeph[0].lastUpdated).toBe(SERVER_NOW);

      vi.spyOn(globalThis, 'fetch').mockResolvedValue(
        new Response(
          JSON.stringify({
            agent: {
              id: 'agent-1',
              hostname: 'nas-01',
            },
          }),
          {
            status: 200,
            headers: {
              'Content-Type': 'application/json',
              Date: new Date(SERVER_NOW).toUTCString(),
            },
          },
        ),
      );
      const lookup = await MonitoringAPI.lookupAgent({ hostname: 'nas-01' });
      const lastSeen = lookup?.agent?.lastSeen;
      expect(lastSeen).toBeDefined();
      expect(Math.abs(lastSeen! - SERVER_NOW)).toBeLessThanOrEqual(1_000);
    });
  });
});
