import { Route, Router } from '@solidjs/router';
import { cleanup, render, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';
import type { Resource } from '@/types/resource';
import { observeServerDateHeader, resetServerClockOffset } from '@/utils/relativeTimeClock';
import { ProxmoxBackupsTable } from '../ProxmoxBackupsTable';
import { getRecoveryAgeBand } from '../proxmoxBackupRecoveryModel';
import { collectStaleBackupSources, describeStaleBackupSources } from '../proxmoxBackupStaleness';

const apiFetchMock = vi.hoisted(() => vi.fn());
const apiFetchJSONMock = vi.hoisted(() => vi.fn());

vi.mock('@/utils/apiClient', () => ({
  apiFetch: apiFetchMock,
  apiFetchJSON: apiFetchJSONMock,
}));

vi.mock('@/api/resourceOperatorState', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/resourceOperatorState')>();
  return {
    ...actual,
    getResourceOperatorState: vi.fn().mockResolvedValue(null),
  };
});

const jsonResponse = (payload: unknown) =>
  new Response(JSON.stringify(payload), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });

const SERVER_NOW_MS = Date.parse('2026-12-15T18:49:12Z');

const sampleWorkload: Resource = {
  id: 'ct-112',
  type: 'system-container',
  name: 'app-db',
  displayName: 'app-db',
  platformId: 'pve-a',
  sourceType: 'api',
  status: 'running',
  lastSeen: SERVER_NOW_MS,
  platformType: 'proxmox-pve',
  sources: ['proxmox'],
  proxmox: {
    instance: 'pve-a',
    node: 'pve-a',
    nodeName: 'pve-a',
    vmid: 112,
  },
} as Resource;

const mockProtectedPosture = () => {
  apiFetchJSONMock.mockResolvedValue({
    data: [
      {
        subjectResourceId: 'ct-112',
        state: 'protected',
        lastAttemptAt: new Date(SERVER_NOW_MS - 15 * 60_000).toISOString(),
        lastSuccessfulPointAt: new Date(SERVER_NOW_MS - 15 * 60_000).toISOString(),
        lastVerifiedAt: new Date(SERVER_NOW_MS - 15 * 60_000).toISOString(),
        freshness: 'current',
        verification: 'verified',
        coverage: 'complete',
        providerStates: [],
        repositoryResourceIds: [],
        evidenceIds: ['evidence-1'],
        reason: 'recent-verified',
        explanation: 'A current verified backup is available.',
        evaluatedAt: new Date(SERVER_NOW_MS - 60_000).toISOString(),
      },
    ],
    policy: {
      freshnessWindowSeconds: 604800,
      verificationWindowSeconds: 604800,
      requireVerification: true,
    },
  });
};

const mountBackupsTable = () =>
  render(() => (
    <Router>
      <Route
        path="/*"
        component={() => (
          <ProxmoxBackupsTable workloads={[sampleWorkload]} servers={[]} emptyIcon={<span />} />
        )}
      />
    </Router>
  ));

describe('ProxmoxBackupsTable server wall-clock anchoring', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    resetServerClockOffset();
    resetCreateNonSuspendingQueryCacheForTest();
    apiFetchMock.mockReset();
    apiFetchJSONMock.mockReset();
  });

  afterEach(() => {
    cleanup();
    resetServerClockOffset();
    resetCreateNonSuspendingQueryCacheForTest();
    vi.useRealTimers();
  });

  it('restores recent backup timestamps and active vzdump task status when a -1h slow browser clock syncs', async () => {
    const slowBrowserNowMs = SERVER_NOW_MS - 3_600_000;
    vi.setSystemTime(slowBrowserNowMs);

    const backupCompletedAt = new Date(SERVER_NOW_MS - 15 * 60_000).toISOString();
    const taskStartedAt = new Date(SERVER_NOW_MS - 2 * 60_000).toISOString();
    const taskObservedAt = new Date(SERVER_NOW_MS - 60_000).toISOString();

    const pvePayload = {
      data: {
        guestSnapshots: [],
        storageBackups: [],
        backupTasks: [
          {
            id: 'UPID:pve-a:running-112',
            node: 'pve-a',
            instance: 'pve-a',
            type: 'vzdump',
            vmid: 112,
            status: 'running',
            startTime: taskStartedAt,
            observedAt: taskObservedAt,
          },
        ],
      },
      meta: { totalBackupTasks: 1, totalStorageBackups: 0, totalGuestSnapshots: 0 },
    };

    const pbsPayload = {
      data: {
        backups: [
          {
            id: 'pbs-main/main/minipc/ct/112/recent',
            instance: 'pbs-main',
            datastore: 'main',
            namespace: 'minipc',
            backupType: 'ct',
            vmid: '112',
            guestInstance: 'pve-a',
            backupTime: backupCompletedAt,
            size: 104_857_600,
            protected: true,
            verified: true,
            files: ['index.json.blob'],
            owner: 'backup@pbs',
          },
        ],
      },
      meta: { totalBackups: 1 },
    };

    mockProtectedPosture();
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url.includes('/api/backups/pbs')) return jsonResponse(pbsPayload);
      if (url.includes('/api/backups/pve')) return jsonResponse(pvePayload);
      return jsonResponse({});
    });

    const { container } = mountBackupsTable();

    await waitFor(() => {
      expect(container.textContent).toContain('app-db');
    });

    // Before server-clock sync, the -1h slow browser clock treats the 15m-old
    // backup as future (unknown age) and downgrades the active task to Unknown.
    expect(container.textContent).toContain('Unknown');
    expect(container.textContent).not.toContain('Running');
    expect(container.textContent).not.toContain('15m ago');

    // Syncing from a live HTTP Date header re-evaluates nowMs via useServerClockOffsetMs
    // without requiring a new backup inventory fetch.
    observeServerDateHeader(new Date(SERVER_NOW_MS).toUTCString(), {
      requestStartedAtMs: slowBrowserNowMs - 20,
      responseReceivedAtMs: slowBrowserNowMs,
    });

    await waitFor(() => {
      expect(container.textContent).toContain('Running');
      expect(container.textContent).toContain('15m ago');
    });
  });

  it('keeps an active vzdump backup task Running when a +1h fast browser clock syncs', async () => {
    const fastBrowserNowMs = SERVER_NOW_MS + 3_600_000;
    vi.setSystemTime(fastBrowserNowMs);

    const taskStartedAt = new Date(SERVER_NOW_MS - 2 * 60_000).toISOString();
    const taskObservedAt = new Date(SERVER_NOW_MS - 60_000).toISOString();

    const pvePayload = {
      data: {
        guestSnapshots: [],
        storageBackups: [],
        backupTasks: [
          {
            id: 'UPID:pve-a:fast-112',
            node: 'pve-a',
            instance: 'pve-a',
            type: 'vzdump',
            vmid: 112,
            status: 'running',
            startTime: taskStartedAt,
            observedAt: taskObservedAt,
          },
        ],
      },
      meta: { totalBackupTasks: 1, totalStorageBackups: 0, totalGuestSnapshots: 0 },
    };

    mockProtectedPosture();
    apiFetchMock.mockImplementation(async (url: string) => {
      if (url.includes('/api/backups/pbs'))
        return jsonResponse({ data: { backups: [] }, meta: { totalBackups: 0 } });
      if (url.includes('/api/backups/pve')) return jsonResponse(pvePayload);
      return jsonResponse({});
    });

    const { container } = mountBackupsTable();

    await waitFor(() => {
      expect(container.textContent).toContain('app-db');
    });

    // Before sync, the +1h fast browser clock exceeds the 5-minute running validity window.
    expect(container.textContent).toContain('Unknown');
    expect(container.textContent).not.toContain('Running');

    observeServerDateHeader(new Date(SERVER_NOW_MS).toUTCString(), {
      requestStartedAtMs: fastBrowserNowMs - 20,
      responseReceivedAtMs: fastBrowserNowMs,
    });

    await waitFor(() => {
      expect(container.textContent).toContain('Running');
    });
  });

  it('defaults getRecoveryAgeBand and proxmoxBackupStaleness sorting to getServerNow()', () => {
    const fastBrowserNowMs = SERVER_NOW_MS + 3_600_000;
    vi.setSystemTime(fastBrowserNowMs);
    observeServerDateHeader(new Date(SERVER_NOW_MS).toUTCString(), {
      requestStartedAtMs: fastBrowserNowMs - 20,
      responseReceivedAtMs: fastBrowserNowMs,
    });

    // A backup 6d 23h 30m old is still current (<= 7d) under server wall time,
    // whereas raw +1h Date.now() would push it past 7d into aging.
    const almostSevenDaysAgo = SERVER_NOW_MS - (7 * 24 * 60 * 60 * 1000 - 30 * 60_000);
    expect(getRecoveryAgeBand(almostSevenDaysAgo)).toBe('current');

    // A backup 15m old under a -1h slow clock stays current instead of unknown.
    const slowBrowserNowMs = SERVER_NOW_MS - 3_600_000;
    resetServerClockOffset();
    vi.setSystemTime(slowBrowserNowMs);
    observeServerDateHeader(new Date(SERVER_NOW_MS).toUTCString(), {
      requestStartedAtMs: slowBrowserNowMs - 20,
      responseReceivedAtMs: slowBrowserNowMs,
    });
    expect(getRecoveryAgeBand(SERVER_NOW_MS - 15 * 60_000)).toBe('current');

    // Backup staleness sorting uses getServerNow() when nowMs is omitted.
    const pbsOld = {
      id: 'pbs-old',
      type: 'pbs',
      name: 'pbs-old',
      status: 'degraded',
      lastSeen: SERVER_NOW_MS - 40 * 60_000,
      platformType: 'proxmox-pbs',
      sources: ['pbs'],
      sourceStatus: {
        pbs: {
          status: 'stale',
          lastSeen: new Date(SERVER_NOW_MS - 40 * 60_000).toISOString(),
        },
      },
      pbs: { connectionHealth: 'stale' },
    } as unknown as Resource;
    const pbsNewer = {
      id: 'pbs-newer',
      type: 'pbs',
      name: 'pbs-newer',
      status: 'degraded',
      lastSeen: SERVER_NOW_MS - 10 * 60_000,
      platformType: 'proxmox-pbs',
      sources: ['pbs'],
      sourceStatus: {
        pbs: {
          status: 'stale',
          lastSeen: new Date(SERVER_NOW_MS - 10 * 60_000).toISOString(),
        },
      },
      pbs: { connectionHealth: 'stale' },
    } as unknown as Resource;

    const collected = collectStaleBackupSources([pbsNewer, pbsOld]);
    expect(collected.map((s) => s.name)).toEqual(['pbs-old', 'pbs-newer']);
    const sentence = describeStaleBackupSources(collected);
    expect(sentence).toContain('pbs-old');
    expect(sentence?.indexOf('pbs-old')).toBeLessThan(sentence?.indexOf('pbs-newer') ?? -1);
  });
});
