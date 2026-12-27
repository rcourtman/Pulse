import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal, type JSX } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { DarkModeContext, WebSocketContext, type WebSocketStore } from '@/contexts/appRuntime';
import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';
import type { Resource } from '@/types/resource';
import { protectionPolicy, protectionPosture } from '@/utils/__fixtures__/protectionPosture';
import { ProxmoxBackupJobsCard } from '../ProxmoxBackupJobsCard';
import { buildBackupServerRows } from '../ProxmoxBackupServersTable';
import { ProxmoxBackupsCoverageStrip } from '../ProxmoxBackupsCoverageStrip';
import { ProxmoxBackupsTable } from '../ProxmoxBackupsTable';
import { buildProxmoxBackupRecoveryModel } from '../proxmoxBackupRecoveryModel';
import {
  collectStaleBackupSources,
  collectStaleWorkloadNotices,
  describeStaleBackupSources,
  getArtifactStaleNotice,
  getCoverageRowStaleNotice,
  getPBSServerPollStaleness,
  isPBSServerPollStale,
  toStaleBackupSourceItems,
} from '../proxmoxBackupStaleness';
import { buildBackupVerdict } from '../proxmoxBackupVerdict';

const apiFetchMock = vi.hoisted(() => vi.fn());
const apiFetchJSONMock = vi.hoisted(() => vi.fn());

vi.mock('@/utils/apiClient', () => ({
  apiFetch: apiFetchMock,
  apiFetchJSON: apiFetchJSONMock,
}));

const jsonResponse = (payload: unknown) =>
  new Response(JSON.stringify(payload), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });

const makePVENode = (name: string, opts?: { stale?: boolean; agentStale?: boolean }): Resource => ({
  id: `pve-node-${name}`,
  type: 'agent',
  name,
  displayName: name,
  platformId: 'prod-pve',
  platformType: 'proxmox-pve',
  sourceType: 'api',
  sources: ['proxmox'],
  status: opts?.stale ? 'degraded' : 'online',
  lastSeen: Date.parse('2026-11-28T04:00:00Z'),
  health: opts?.stale
    ? { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '18m' }] }
    : opts?.agentStale
      ? { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '12m' }] }
      : { verdict: 'ok', reasons: [] },
  sourceStatus: {
    proxmox: opts?.stale
      ? { status: 'stale', error: 'dial tcp 10.0.0.10:8006: i/o timeout' }
      : { status: 'ok' },
    ...(opts?.agentStale ? { agent: { status: 'stale', error: 'agent timeout' } } : {}),
  },
  proxmox: {
    nodeName: name,
    instance: 'prod-pve',
    connectionHealth: opts?.stale ? 'stale' : 'online',
  },
});

const makePBSServer = (
  name: string,
  opts?: { stale?: boolean; agentStale?: boolean },
): Resource => ({
  id: `pbs-${name}`,
  type: 'pbs',
  name,
  displayName: name,
  platformId: name,
  platformType: 'proxmox-pbs',
  sourceType: 'api',
  sources: ['pbs'],
  status: opts?.stale ? 'degraded' : 'online',
  lastSeen: Date.parse('2026-11-28T04:00:00Z'),
  health: opts?.stale
    ? { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '22m' }] }
    : opts?.agentStale
      ? { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '9m' }] }
      : { verdict: 'ok', reasons: [] },
  sourceStatus: {
    pbs: opts?.stale ? { status: 'stale', error: 'connection refused' } : { status: 'ok' },
    ...(opts?.agentStale ? { agent: { status: 'stale', error: 'agent stopped' } } : {}),
  },
  pbs: {
    connectionHealth: opts?.stale ? 'stale' : 'online',
    datastores: [{ name: 'main', used: 100, total: 1000, status: 'available' }],
  },
});

const makeGuest = (id: string, name: string, vmid: number, node: string): Resource => ({
  id,
  type: 'vm',
  name,
  displayName: name,
  platformId: 'prod-pve',
  platformType: 'proxmox-pve',
  sourceType: 'api',
  sources: ['proxmox'],
  status: 'running',
  parentName: node,
  lastSeen: Date.parse('2026-11-28T04:00:00Z'),
  proxmox: {
    vmid,
    nodeName: node,
    instance: 'prod-pve',
  },
});

const renderInRouter = (component: () => JSX.Element) =>
  render(() => (
    <DarkModeContext.Provider value={() => false}>
      <WebSocketContext.Provider value={{ activeAlerts: {} } as unknown as WebSocketStore}>
        <Router>
          <Route path="/*" component={component} />
        </Router>
      </WebSocketContext.Provider>
    </DarkModeContext.Provider>
  ));

beforeEach(() => {
  resetCreateNonSuspendingQueryCacheForTest();
  apiFetchMock.mockReset();
  apiFetchJSONMock.mockReset();
  window.history.replaceState({}, '', '/proxmox/backups/coverage');
});

afterEach(() => {
  cleanup();
});

describe('proxmoxBackupStaleness pure model', () => {
  it('collects stale PVE and PBS sources while ignoring stale optional agents when provider poll is fresh', () => {
    const stalePVE = makePVENode('pve-stale', { stale: true });
    const freshPVEWithStaleAgent = makePVENode('pve-fresh', { agentStale: true });
    const stalePBS = makePBSServer('pbs-stale', { stale: true });
    const freshPBSWithStaleAgent = makePBSServer('pbs-fresh', { agentStale: true });

    const sources = collectStaleBackupSources([
      stalePVE,
      freshPVEWithStaleAgent,
      stalePBS,
      freshPBSWithStaleAgent,
    ]);
    expect(sources.map((s) => `${s.provider}:${s.name}`)).toEqual([
      'proxmox-pbs:pbs-stale',
      'proxmox-pve:pve-stale',
    ]);
    expect(isPBSServerPollStale(stalePBS)).toBe(true);
    expect(isPBSServerPollStale(freshPBSWithStaleAgent)).toBe(false);
    expect(buildBackupServerRows([stalePBS])[0]?.pollStale).toBe(true);
    expect(buildBackupServerRows([freshPBSWithStaleAgent])[0]?.pollStale).toBe(false);

    const summary = describeStaleBackupSources(sources);
    expect(summary).toContain('pbs-stale (22m)');
    expect(summary).toContain('pve-stale (18m)');
    expect(summary).toContain('last values received before polling stopped');
  });

  it('qualifies collection-errored PBS sources with age and error while ignoring pending or agent-only stalls', () => {
    const erroredPBS: Resource = {
      ...makePBSServer('pbs-error'),
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '2h' }] },
      sourceStatus: {
        pbs: {
          status: 'error',
          error: 'HTTP 503 Service Unavailable',
          lastSeen: '2026-12-05T11:46:00Z',
        },
      },
      pbs: {
        connectionHealth: 'healthy',
        datastores: [{ name: 'main', used: 100, total: 1000, status: 'available' }],
      },
    };
    const pendingPBS: Resource = {
      ...makePBSServer('pbs-pending'),
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: {
        pbs: { status: 'pending' },
      },
    };
    const unknownUnpolledPBS: Resource = {
      ...makePBSServer('pbs-unknown'),
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: {
        pbs: { status: 'unknown' },
      },
    };
    const unknownWithErrorPBS: Resource = {
      ...makePBSServer('pbs-unknown-err'),
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: {
        pbs: { status: 'unknown', error: 'TLS handshake timeout' },
      },
    };
    const agentOnlyStaleWithoutPBSSource: Resource = {
      ...makePBSServer('pbs-hybrid'),
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '9m' }] },
      sourceStatus: {
        agent: { status: 'stale', error: 'agent stopped' },
      },
      pbs: {
        connectionHealth: 'healthy',
        datastores: [{ name: 'main', used: 100, total: 1000, status: 'available' }],
      },
    };

    const nowMs = Date.parse('2026-12-05T12:00:00.000Z');
    expect(getPBSServerPollStaleness(erroredPBS, nowMs)).toEqual({
      age: '14m',
      error: 'HTTP 503 Service Unavailable',
      kind: 'collection-error',
      lastReadingMs: Date.parse('2026-12-05T11:46:00Z'),
      badge: 'PBS collection failed · 14m',
      detail:
        'The last PBS collection failed. Last PBS reading: 14m ago. Capacity, forecasts and jobs are last reported values. Last error: HTTP 503 Service Unavailable.',
    });
    expect(isPBSServerPollStale(erroredPBS)).toBe(true);
    expect(getPBSServerPollStaleness(pendingPBS)).toBeNull();
    expect(getPBSServerPollStaleness(unknownUnpolledPBS)).toBeNull();
    expect(isPBSServerPollStale(unknownUnpolledPBS)).toBe(false);
    expect(collectStaleBackupSources([unknownUnpolledPBS])).toEqual([]);
    expect(getPBSServerPollStaleness(unknownWithErrorPBS)).toEqual({
      age: null,
      error: 'TLS handshake timeout',
      kind: 'collection-error',
      badge: 'PBS collection failed',
      detail:
        'The last PBS collection failed. Capacity, forecasts and jobs are last reported values. Last error: TLS handshake timeout.',
    });
    expect(collectStaleBackupSources([unknownWithErrorPBS])).toMatchObject([
      {
        provider: 'proxmox-pbs',
        name: 'pbs-unknown-err',
        error: 'TLS handshake timeout',
      },
    ]);
    expect(getPBSServerPollStaleness(agentOnlyStaleWithoutPBSSource)).toBeNull();
    expect(collectStaleBackupSources([agentOnlyStaleWithoutPBSSource])).toEqual([]);

    // Until its last reading ages out, a lost server's source still says online.
    const justLostPBS: Resource = {
      ...makePBSServer('pbs-just-lost'),
      status: 'offline',
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: {
        pbs: { status: 'online', lastSeen: new Date(nowMs - 60_000).toISOString() },
      },
      pbs: { connectionHealth: 'error', datastores: [] },
    };
    expect(getPBSServerPollStaleness(justLostPBS, nowMs)).toMatchObject({
      kind: 'collection-error',
      badge: 'PBS collection failed · 1m',
    });

    const lastSeen19m = new Date(nowMs - 19 * 60_000).toISOString();
    const lastSeenOnlyPBS: Resource = {
      ...makePBSServer('pbs-edge'),
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: {
        pbs: { status: 'stale', lastSeen: lastSeen19m },
      },
    };
    const zeroTimePBS: Resource = {
      ...makePBSServer('pbs-zero'),
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '2h' }] },
      sourceStatus: {
        pbs: { status: 'error', lastSeen: '0001-01-01T00:00:00Z', error: 'TLS handshake timeout' },
        agent: { status: 'stale', lastSeen: '2026-12-05T10:00:00Z' },
      },
    };
    expect(getPBSServerPollStaleness(lastSeenOnlyPBS, nowMs)).toEqual({
      age: '19m',
      kind: 'stale',
      badge: 'PBS data stale · 19m',
      detail: 'Stale (19m). Capacity, forecasts and jobs are last reported values.',
      lastReadingMs: Date.parse(lastSeen19m),
    });
    expect(getPBSServerPollStaleness(lastSeenOnlyPBS, nowMs + 60_000)).toEqual({
      age: '20m',
      kind: 'stale',
      badge: 'PBS data stale · 20m',
      detail: 'Stale (20m). Capacity, forecasts and jobs are last reported values.',
      lastReadingMs: Date.parse(lastSeen19m),
    });
    expect(getPBSServerPollStaleness(zeroTimePBS, nowMs)).toEqual({
      age: null,
      error: 'TLS handshake timeout',
      kind: 'collection-error',
      badge: 'PBS collection failed',
      detail:
        'The last PBS collection failed. Capacity, forecasts and jobs are last reported values. Last error: TLS handshake timeout.',
    });
    expect(collectStaleBackupSources([erroredPBS, zeroTimePBS], [], nowMs)).toMatchObject([
      { name: 'pbs-zero', kind: 'collection-error', age: null },
      { name: 'pbs-error', kind: 'collection-error', age: '14m' },
    ]);

    const pendingErroredPBS: Resource = {
      ...makePBSServer('pbs-pending-err'),
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '11m' }] },
      sourceStatus: {
        pbs: { status: 'pending', error: 'connection refused' },
      },
    };
    expect(getPBSServerPollStaleness(pendingErroredPBS, nowMs)).toMatchObject({
      kind: 'collection-error',
      error: 'connection refused',
      badge: 'PBS collection failed',
    });

    const unrelatedAgentErroredPBS: Resource = {
      ...makePBSServer('pbs-agent-err'),
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '25m' }] },
      sourceStatus: {
        agent: { status: 'error', error: 'agent socket failed' },
      },
      pbs: {
        connectionHealth: 'healthy',
        datastores: [{ name: 'main', used: 100, total: 1000, status: 'available' }],
      },
    };
    expect(getPBSServerPollStaleness(unrelatedAgentErroredPBS, nowMs)).toBeNull();
    expect(collectStaleBackupSources([unrelatedAgentErroredPBS], [], nowMs)).toEqual([]);
  });

  it('orders stale backup sources longest silence first using provider lastSeen, disambiguates namesakes, and ignores linked-agent lastSeen', () => {
    const nowMs = Date.parse('2026-12-05T12:00:00.000Z');
    const ago = (mins: number) => new Date(nowMs - mins * 60_000).toISOString();

    const oldestPVE: Resource = {
      ...makePVENode('pve-z', { stale: true }),
      lastSeen: nowMs - 5_000, // fresh linked agent must not mask stale proxmox source
      health: { verdict: 'ok', reasons: [] }, // no telemetry_stale detail; relies on sourceStatus.proxmox.lastSeen
      sourceStatus: {
        proxmox: { status: 'error', lastSeen: ago(95), error: 'timeout' },
        agent: { status: 'online', lastSeen: new Date(nowMs - 5_000).toISOString() },
      },
    };
    const midPBS: Resource = {
      ...makePBSServer('pbs-offsite', { stale: true }),
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: {
        pbs: { status: 'stale', lastSeen: ago(32) },
      },
    };
    const recentPVE: Resource = {
      ...makePVENode('pve-a', { stale: true }),
      sourceStatus: {
        proxmox: { status: 'stale', lastSeen: ago(7) },
      },
    };
    const zeroTimestampPBS: Resource = {
      ...makePBSServer('pbs-zero', { stale: true }),
      sourceStatus: {
        pbs: { status: 'error', lastSeen: '0001-01-01T00:00:00Z', error: 'refused' },
      },
    };
    const neverReadPBS: Resource = {
      ...makePBSServer('pbs-never', { stale: true }),
      health: { verdict: 'critical', reasons: [{ code: 'offline' }] },
      sourceStatus: {
        pbs: { status: 'error', lastSeen: '0001-01-01T00:00:00Z', error: 'unauthorized' },
      },
    };

    const sources = collectStaleBackupSources(
      [recentPVE, zeroTimestampPBS, midPBS, neverReadPBS, oldestPVE],
      undefined,
      nowMs,
    );
    expect(sources.map((s) => s.name)).toEqual([
      'pbs-never',
      'pbs-zero',
      'pve-z',
      'pbs-offsite',
      'pve-a',
    ]);
    expect(sources[0]?.lastReadingMs).toBeNull();
    expect(sources[0]?.age).toBeNull();
    expect(sources[1]?.lastReadingMs).toBeNull();
    expect(sources[1]?.age).toBeNull();
    expect(sources[2]?.lastReadingMs).toBe(nowMs - 95 * 60_000);
    expect(sources[2]?.age).toBe('1h');

    expect(describeStaleBackupSources(sources, nowMs)).toBe(
      'Backup telemetry is stale for pbs-never, pbs-zero, pve-z (1h) and 2 more. Protection status, job counts, and restore points show the last values received before polling stopped.',
    );

    // Duplicate names across clusters/providers are disambiguated.
    const pveClusterA: Resource = {
      ...makePVENode('node-1', { stale: true }),
      id: 'pve-a:node-1',
      platformId: 'cluster-a',
      proxmox: { nodeName: 'node-1', instance: 'cluster-a', connectionHealth: 'stale' },
      sourceStatus: { proxmox: { status: 'stale', lastSeen: ago(40) } },
    };
    const pveClusterB: Resource = {
      ...makePVENode('node-1', { stale: true }),
      id: 'pve-b:node-1',
      platformId: 'cluster-b',
      proxmox: { nodeName: 'node-1', instance: 'cluster-b', connectionHealth: 'stale' },
      sourceStatus: { proxmox: { status: 'stale', lastSeen: ago(15) } },
    };
    const pbsSameName: Resource = {
      ...makePBSServer('node-1', { stale: true }),
      id: 'pbs:node-1',
      sourceStatus: { pbs: { status: 'stale', lastSeen: ago(10) } },
    };
    const disambiguated = toStaleBackupSourceItems(
      collectStaleBackupSources([pveClusterB, pbsSameName, pveClusterA]),
    );
    expect(disambiguated.map((item) => item.name)).toEqual([
      'node-1 (cluster-a)',
      'node-1 (cluster-b)',
      'node-1 (PBS)',
    ]);
  });

  it('classifies explicit collection failures separately from silent staleness with merge precedence and cross-banner disambiguation', () => {
    const nowMs = Date.parse('2026-12-05T12:00:00.000Z');
    const ago = (mins: number) => new Date(nowMs - mins * 60_000).toISOString();

    const unauthorizedPBS: Resource = {
      ...makePBSServer('pbs-auth', { stale: true }),
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: {
        pbs: { status: 'unauthorized', lastSeen: ago(15) },
      },
      pbs: {
        connectionHealth: 'unauthorized',
        datastores: [{ name: 'main', used: 100, total: 1000, status: 'available' }],
      },
    };
    const failedPVENode: Resource = {
      ...makePVENode('node-1', { stale: true }),
      id: 'pve-node-1-err',
      sourceStatus: {
        proxmox: { status: 'failed', lastSeen: ago(20), error: 'HTTP 502 Bad Gateway' },
      },
      proxmox: { nodeName: 'node-1', instance: 'cluster-a', connectionHealth: 'error' },
    };
    const stalePVEGuestOnSameNode: Resource = {
      ...makeGuest('vm-201', 'app-1', 201, 'node-1'),
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '35m' }] },
      sourceStatus: {
        proxmox: { status: 'stale', lastSeen: ago(35) },
      },
      proxmox: { vmid: 201, nodeName: 'node-1', instance: 'cluster-a', connectionHealth: 'stale' },
    };
    const stalePBSSameName: Resource = {
      ...makePBSServer('node-1', { stale: true }),
      id: 'pbs-node-1',
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: {
        pbs: { status: 'stale', lastSeen: ago(12) },
      },
    };

    // Merging a stale guest record with a failed node record preserves collection-error
    // precedence regardless of argument order while keeping the earliest reading timestamp.
    const merged = collectStaleBackupSources(
      [unauthorizedPBS, stalePBSSameName, failedPVENode],
      [stalePVEGuestOnSameNode],
      nowMs,
    );
    const byId = new Map(merged.map((s) => [`${s.provider}:${s.name}`, s]));
    expect(byId.get('proxmox-pbs:pbs-auth')).toMatchObject({
      kind: 'collection-error',
      detail: 'Proxmox Backup Server API authentication failed on pbs-auth (last report 15m ago)',
    });
    expect(byId.get('proxmox-pve:node-1')).toMatchObject({
      kind: 'collection-error',
      lastReadingMs: nowMs - 35 * 60_000,
      error: 'HTTP 502 Bad Gateway',
    });
    expect(byId.get('proxmox-pbs:node-1')).toMatchObject({
      kind: 'stale',
      lastReadingMs: nowMs - 12 * 60_000,
    });

    // Cross-banner namesake disambiguation keeps (cluster-a) and (PBS) when split by kind.
    const failedItems = toStaleBackupSourceItems(
      merged.filter((s) => s.kind === 'collection-error'),
      merged,
    );
    const staleItems = toStaleBackupSourceItems(
      merged.filter((s) => s.kind === 'stale'),
      merged,
    );
    expect(failedItems.map((i) => i.name)).toEqual(['node-1 (cluster-a)', 'pbs-auth']);
    expect(staleItems.map((i) => i.name)).toEqual(['node-1 (PBS)']);
  });

  it('uses only VE readings for failed Backups sources, even after grouping stale guests', () => {
    const nowMs = Date.parse('2026-12-05T12:00:00Z');
    const failedNode = (name: string, lastSeen: string): Resource => ({
      ...makePVENode(name, { agentStale: true }),
      sources: ['proxmox', 'agent'],
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '10h' }] },
      sourceStatus: {
        proxmox: { status: 'error', error: 'Poll timed out', lastSeen },
        agent: { status: 'stale', lastSeen: '2026-12-05T02:00:00Z' },
      },
    });
    const staleGuest: Resource = {
      ...makeGuest('vm-201', 'app-1', 201, 've-no-reading'),
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '2h' }] },
      sourceStatus: { proxmox: { status: 'stale' } },
    };
    const sources = collectStaleBackupSources(
      [
        failedNode('ve-no-reading', '0001-01-01T00:00:00Z'),
        failedNode('ve-with-reading', '2026-12-05T11:40:00Z'),
        makePVENode('ve-quiet', { stale: true }),
      ],
      [staleGuest],
      nowMs,
    );
    expect(sources).toEqual([
      expect.objectContaining({
        name: 've-no-reading',
        kind: 'collection-error',
        lastReadingMs: null,
        age: null,
        detail: 'Proxmox poll failed on ve-no-reading (Poll timed out)',
      }),
      expect.objectContaining({
        name: 've-with-reading',
        kind: 'collection-error',
        age: '20m',
      }),
      expect.objectContaining({ name: 've-quiet', kind: 'stale', age: '18m' }),
    ]);
  });

  it('matches coverage rows and restore points only to affected stale sources', () => {
    const stalePVE = makePVENode('pve-stale', { stale: true });
    const freshPVE = makePVENode('pve-fresh');
    const stalePBS = makePBSServer('pbs-stale', { stale: true });
    const freshPBS = makePBSServer('pbs-fresh');

    const gStalePve = makeGuest('vm-101', 'db-stale-pve', 101, 'pve-stale');
    const gStalePbs = makeGuest('vm-102', 'app-stale-pbs', 102, 'pve-fresh');
    const gFresh = makeGuest('vm-103', 'api-fresh', 103, 'pve-fresh');

    const postures = new Map([
      [
        'vm-101',
        {
          ...protectionPosture('vm-101'),
          state: 'protected' as const,
          providerStates: [
            {
              provider: 'proxmox-pbs',
              source: 'pbs-backup-enumeration',
              scope: 'pbs-fresh',
              jobState: 'success',
              historyCompleteness: 'complete' as const,
              permissions: 'sufficient' as const,
              evidenceIds: ['e1'],
            },
          ],
        },
      ],
      [
        'vm-102',
        {
          ...protectionPosture('vm-102'),
          state: 'protected' as const,
          providerStates: [
            {
              provider: 'proxmox-pbs',
              source: 'pbs-backup-enumeration',
              scope: 'pbs-stale',
              jobState: 'success',
              historyCompleteness: 'complete' as const,
              permissions: 'sufficient' as const,
              evidenceIds: ['e2'],
            },
          ],
        },
      ],
      [
        'vm-103',
        {
          ...protectionPosture('vm-103'),
          state: 'protected' as const,
          providerStates: [
            {
              provider: 'proxmox-pbs',
              source: 'pbs-backup-enumeration',
              scope: 'pbs-fresh',
              jobState: 'success',
              historyCompleteness: 'complete' as const,
              permissions: 'sufficient' as const,
              evidenceIds: ['e3'],
            },
          ],
        },
      ],
    ]);

    const model = buildProxmoxBackupRecoveryModel({
      workloads: [gStalePve, gStalePbs, gFresh],
      pbsBackups: [
        {
          id: 'pbs-stale/main/vm/102/2026-11-28T01:00:00Z',
          instance: 'pbs-stale',
          datastore: 'main',
          namespace: '',
          backupType: 'vm',
          vmid: '102',
          backupTime: '2026-11-28T01:00:00Z',
          size: 4096,
          protected: false,
          verified: true,
          files: ['index.json.blob'],
        },
        {
          id: 'pbs-fresh/main/vm/103/2026-11-28T01:00:00Z',
          instance: 'pbs-fresh',
          datastore: 'main',
          namespace: '',
          backupType: 'vm',
          vmid: '103',
          backupTime: '2026-11-28T01:00:00Z',
          size: 4096,
          protected: false,
          verified: true,
          files: ['index.json.blob'],
        },
      ],
      archives: [
        {
          id: 'archive-101',
          storage: 'local',
          node: 'pve-stale',
          instance: 'prod-pve',
          type: 'vm',
          vmid: 101,
          time: '2026-11-28T01:30:00Z',
          ctime: 1795829400,
          size: 2048,
          format: 'zst',
          protected: false,
          volid: 'local:backup/vzdump-qemu-101.vma.zst',
          isPBS: false,
          verified: true,
        },
      ],
      snapshots: [],
      tasks: [],
      nowMs: Date.parse('2026-11-28T04:00:00Z'),
      protectionPostures: postures,
      protectionPosturesResolved: true,
    });

    const staleSources = collectStaleBackupSources(
      [stalePVE, freshPVE, stalePBS, freshPBS],
      [gStalePve, gStalePbs, gFresh],
    );
    const staleWorkloads = collectStaleWorkloadNotices([gStalePve, gStalePbs, gFresh]);

    const byName = new Map(model.coverageRows.map((row) => [row.workload.name, row]));
    expect(
      getCoverageRowStaleNotice(byName.get('db-stale-pve')!, staleSources, staleWorkloads),
    ).toMatchObject({
      badge: 'Stale · 18m',
      error: 'dial tcp 10.0.0.10:8006: i/o timeout',
    });
    expect(
      getCoverageRowStaleNotice(byName.get('app-stale-pbs')!, staleSources, staleWorkloads),
    ).toMatchObject({
      badge: 'Stale · 22m',
      error: 'connection refused',
    });
    expect(getCoverageRowStaleNotice(byName.get('api-fresh')!, staleSources, staleWorkloads)).toBe(
      null,
    );

    const byArtifactId = new Map(model.recoverableArtifacts.map((a) => [a.id, a]));
    expect(
      getArtifactStaleNotice(byArtifactId.get('archive:archive-101')!, staleSources)?.badge,
    ).toBe('Stale · 18m');
    expect(
      getArtifactStaleNotice(
        byArtifactId.get('pbs:pbs-stale/main/vm/102/2026-11-28T01:00:00Z')!,
        staleSources,
      )?.badge,
    ).toBe('Stale · 22m');
    expect(
      getArtifactStaleNotice(
        byArtifactId.get('pbs:pbs-fresh/main/vm/103/2026-11-28T01:00:00Z')!,
        staleSources,
      ),
    ).toBe(null);
  });
});

describe('Proxmox Backups stale telemetry presentation', () => {
  it('downgrades green protected verdict dot to amber with Stale data cue while keeping red unprotected red', () => {
    const protectedRow = {
      key: 'resource:vm-1',
      workload: {
        key: 'resource:vm-1',
        resourceId: 'vm-1',
        type: 'vm' as const,
        typeLabel: 'VM',
        vmid: '100',
        label: 'vm-1',
        name: 'vm-1',
      },
      artifacts: [],
      pbsCount: 1,
      archiveCount: 0,
      snapshotCount: 0,
      posture: 'protected' as const,
      postureRank: 0,
      protectionPosture: {
        ...protectionPosture('vm-1'),
        state: 'protected' as const,
        reason: 'recent-verified' as const,
      },
      isOrphaned: false,
    };
    const unprotectedRow = {
      ...protectedRow,
      key: 'resource:vm-2',
      posture: 'unprotected' as const,
      protectionPosture: {
        ...protectionPosture('vm-2'),
        state: 'unprotected' as const,
        reason: 'no-backup' as const,
      },
    };

    const view = render(() => (
      <ProxmoxBackupsCoverageStrip
        title="Backup health"
        verdict={buildBackupVerdict([protectedRow], protectionPolicy)}
        staleNotice="Backup telemetry is stale for pve-stale (18m)."
      />
    ));
    expect(view.container.querySelector('[data-backup-verdict="attention"]')).toHaveTextContent(
      '1 / 1 protected',
    );
    expect(view.container.querySelector('[data-backup-verdict-stale]')).toHaveTextContent(
      'Stale data',
    );
    cleanup();

    const redView = render(() => (
      <ProxmoxBackupsCoverageStrip
        title="Backup health"
        verdict={buildBackupVerdict([unprotectedRow], protectionPolicy)}
        staleNotice="Backup telemetry is stale for pve-stale (18m)."
      />
    ));
    expect(redView.container.querySelector('[data-backup-verdict="unprotected"]')).not.toBeNull();
    expect(redView.container.querySelector('[data-backup-verdict-stale]')).toHaveTextContent(
      'Stale data',
    );
  });

  it('surfaces stale banner, row cues, drawers, search, and clears them live on recovery', async () => {
    const gStale = makeGuest('vm-101', 'db-primary', 101, 'pve-stale');
    const gFresh = makeGuest('vm-102', 'api-fresh', 102, 'pve-fresh');

    apiFetchMock.mockImplementation((url: string) => {
      if (url === '/api/backups/pbs') {
        return Promise.resolve(
          jsonResponse({
            data: {
              backups: [
                {
                  id: 'pbs-fresh/main/vm/102/2026-11-28T01:00:00Z',
                  instance: 'pbs-fresh',
                  datastore: 'main',
                  backupType: 'vm',
                  vmid: '102',
                  backupTime: '2026-11-28T01:00:00Z',
                  size: 4_000_000,
                  protected: false,
                  verified: true,
                  files: ['index.json.blob'],
                  guestInstance: 'prod-pve',
                },
              ],
            },
          }),
        );
      }
      if (url === '/api/backups/pve') {
        return Promise.resolve(
          jsonResponse({
            data: {
              guestSnapshots: [],
              storageBackups: [
                {
                  id: 'archive-101',
                  storage: 'local',
                  node: 'pve-stale',
                  instance: 'prod-pve',
                  type: 'vm',
                  vmid: 101,
                  time: '2026-11-28T01:30:00Z',
                  ctime: 1795829400,
                  size: 2_000_000,
                  format: 'zst',
                  protected: false,
                  volid: 'local:backup/vzdump-qemu-101.vma.zst',
                  isPBS: false,
                  verified: true,
                },
              ],
              backupTasks: [],
            },
          }),
        );
      }
      return Promise.resolve(jsonResponse({}));
    });

    apiFetchJSONMock.mockResolvedValue({
      data: [
        { ...protectionPosture('vm-101'), state: 'protected', reason: 'recent-verified' },
        { ...protectionPosture('vm-102'), state: 'protected', reason: 'recent-verified' },
      ],
      policy: protectionPolicy,
    });

    const [recovered, setRecovered] = createSignal(false);
    renderInRouter(() => (
      <ProxmoxBackupsTable
        emptyIcon={<span />}
        workloads={[gStale, gFresh]}
        servers={[
          makePVENode('pve-stale', { stale: !recovered() }),
          makePVENode('pve-fresh'),
          makePBSServer('pbs-fresh'),
        ]}
        summaryAside={(days) => (
          <ProxmoxBackupJobsCard
            jobs={{
              timezone: 'UTC',
              historyState: 'complete',
              last24h: {
                historyState: 'complete',
                counts: { success: 2, failed: 0, warning: 0, running: 0, unknown: 0 },
                failures: [],
              },
              days: [
                {
                  date: '2026-11-28',
                  historyState: 'complete',
                  counts: { success: 2, failed: 0, warning: 0, running: 0, unknown: 0 },
                  failures: [],
                },
              ],
            }}
            selectedDay={days.selectedDay()}
            staleNotice={days.staleNotice?.()}
          />
        )}
      />
    ));

    await waitFor(() => {
      expect(document.querySelector('[data-stale-backup-sources]')).not.toBeNull();
    });
    const staleBanner = screen.getByTestId('proxmox-backups-stale-banner');
    expect(staleBanner).toHaveAttribute('role', 'status');
    expect(staleBanner).toHaveTextContent('Some Proxmox backup readings are stale.');
    expect(staleBanner).toHaveTextContent(
      'Protection status, job counts, and restore points show the last values received before polling stopped.',
    );
    const staleDetail = screen.getByTestId('proxmox-backups-stale-banner-detail');
    expect(staleDetail).toHaveAttribute('aria-live', 'off');
    expect(staleDetail).toHaveTextContent('Last backup reading: pve-stale (no report for 18m).');
    await waitFor(() => {
      expect(document.querySelector('[data-backup-verdict="attention"]')).toHaveTextContent(
        '2 / 2 protected',
      );
    });
    expect(document.querySelector('[data-backup-verdict-stale]')).toHaveTextContent('Stale data');
    expect(document.querySelector('[data-backup-jobs-stale]')).toHaveTextContent('Stale data');
    // Only the guest on the quiet node is an old reading; the other one is current.
    expect(document.querySelector('[data-backup-protected-row]')).toHaveTextContent(
      /^Protected150%$/,
    );
    expect(document.querySelector('[data-backup-retained-row]')).toHaveTextContent(
      /^Protected at last read150%$/,
    );

    const rows = document.querySelectorAll('[data-proxmox-backup-row="coverage"]');
    expect(rows).toHaveLength(2);
    const staleRow = [...rows].find((r) => r.textContent?.includes('db-primary'))!;
    const freshRow = [...rows].find((r) => r.textContent?.includes('api-fresh'))!;
    expect(staleRow.querySelector('[data-coverage-stale-cue]')).toHaveTextContent('Stale · 18m');
    expect(staleRow).toHaveTextContent('Protected');
    expect(freshRow.querySelector('[data-coverage-stale-cue]')).toBeNull();

    // Open stale workload drawer and verify inline notice.
    fireEvent.click(within(staleRow as HTMLElement).getByRole('button'));
    await waitFor(() => {
      expect(document.querySelector('[data-coverage-stale-notice]')).not.toBeNull();
    });
    expect(document.querySelector('[data-coverage-stale-notice]')).toHaveTextContent(
      'dial tcp 10.0.0.10:8006: i/o timeout',
    );

    // Searching by stale error narrows Coverage to the affected workload.
    const searchInput = screen.getByPlaceholderText(
      'Search backups by workload, node, source, or status',
    );
    fireEvent.input(searchInput, { target: { value: 'i/o timeout' } });
    await waitFor(() => {
      expect(document.querySelectorAll('[data-proxmox-backup-row="coverage"]')).toHaveLength(1);
    });
    expect(document.querySelector('[data-proxmox-backup-row="coverage"]')).toHaveTextContent(
      'db-primary',
    );
    fireEvent.input(searchInput, { target: { value: '' } });
    await waitFor(() => {
      expect(document.querySelectorAll('[data-proxmox-backup-row="coverage"]')).toHaveLength(2);
    });

    // Switch to By date view and verify stale cue + drawer notice on affected restore point.
    fireEvent.click(screen.getByRole('link', { name: 'By date' }));
    await waitFor(() => {
      expect(document.querySelectorAll('[data-proxmox-backup-row="recoverable"]')).toHaveLength(2);
    });
    const recRows = [...document.querySelectorAll('[data-proxmox-backup-row="recoverable"]')];
    const staleRecRow = recRows.find((r) => r.textContent?.includes('db-primary'))!;
    const freshRecRow = recRows.find((r) => r.textContent?.includes('api-fresh'))!;
    expect(staleRecRow.querySelector('[data-recoverable-stale-cue]')).toHaveTextContent(
      'Stale · 18m',
    );
    expect(freshRecRow.querySelector('[data-recoverable-stale-cue]')).toBeNull();
    fireEvent.click(within(staleRecRow as HTMLElement).getByRole('button'));
    await waitFor(() => {
      expect(document.querySelector('[data-recoverable-stale-notice]')).not.toBeNull();
    });
    expect(document.querySelector('[data-recoverable-stale-notice]')).toHaveTextContent(
      'Source telemetry is stale.',
    );

    // Live recovery clears banner, verdict stale cue, jobs stale cue, row cue, and drawer notice.
    setRecovered(true);
    await waitFor(() => {
      expect(document.querySelector('[data-stale-backup-sources]')).toBeNull();
    });
    expect(document.querySelector('[data-backup-verdict="protected"]')).not.toBeNull();
    expect(document.querySelector('[data-backup-verdict-stale]')).toBeNull();
    expect(document.querySelector('[data-backup-jobs-stale]')).toBeNull();
    expect(document.querySelector('[data-recoverable-stale-cue]')).toBeNull();
    expect(document.querySelector('[data-recoverable-stale-notice]')).toBeNull();
  });

  it('separates failed backup collections from stale readings, ticks both live while Backup servers stay mounted, and clears each independently on recovery', async () => {
    vi.useFakeTimers();
    const fixedNow = Date.parse('2026-12-05T12:00:00.000Z');
    vi.setSystemTime(fixedNow);
    try {
      const ago = (mins: number) => new Date(fixedNow - mins * 60_000).toISOString();
      apiFetchMock.mockImplementation(() =>
        Promise.resolve(new Response('gateway error', { status: 502 })),
      );
      apiFetchJSONMock.mockRejectedValue(new Error('unavailable'));

      const [staleRecovered, setStaleRecovered] = createSignal(false);
      const [failedRecovered, setFailedRecovered] = createSignal(false);
      const failedOldestPBS = (): Resource => ({
        ...makePBSServer('pbs-offsite', { stale: !failedRecovered() }),
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: {
          pbs: failedRecovered()
            ? { status: 'online', lastSeen: new Date(fixedNow).toISOString() }
            : { status: 'error', lastSeen: ago(42), error: 'connection timed out' },
        },
      });
      const failedZeroTsPBS = (): Resource => ({
        ...makePBSServer('pbs-archive', { stale: !failedRecovered() }),
        sourceStatus: {
          pbs: failedRecovered()
            ? { status: 'online', lastSeen: new Date(fixedNow).toISOString() }
            : { status: 'error', lastSeen: '0001-01-01T00:00:00Z', error: 'refused' },
        },
      });
      const staleMidPVE = (): Resource => ({
        ...makePVENode('pve-z', { stale: !staleRecovered() }),
        lastSeen: fixedNow - 5_000,
        sourceStatus: {
          proxmox: staleRecovered()
            ? { status: 'online', lastSeen: new Date(fixedNow).toISOString() }
            : { status: 'stale', lastSeen: ago(18) },
          agent: { status: 'online', lastSeen: new Date(fixedNow - 5_000).toISOString() },
        },
      });
      const staleRecentPVE = (): Resource => ({
        ...makePVENode('pve-a', { stale: !staleRecovered() }),
        sourceStatus: {
          proxmox: staleRecovered()
            ? { status: 'online', lastSeen: new Date(fixedNow).toISOString() }
            : { status: 'stale', lastSeen: ago(8) },
        },
      });
      const staleThirdPVE = (): Resource => ({
        ...makePVENode('pve-b', { stale: !staleRecovered() }),
        sourceStatus: {
          proxmox: staleRecovered()
            ? { status: 'online', lastSeen: new Date(fixedNow).toISOString() }
            : { status: 'stale', lastSeen: ago(6) },
        },
      });
      const staleFourthPVE = (): Resource => ({
        ...makePVENode('pve-c', { stale: !staleRecovered() }),
        sourceStatus: {
          proxmox: staleRecovered()
            ? { status: 'online', lastSeen: new Date(fixedNow).toISOString() }
            : { status: 'stale', lastSeen: ago(4) },
        },
      });

      renderInRouter(() => (
        <ProxmoxBackupsTable
          emptyIcon={<span />}
          workloads={[]}
          servers={[
            staleFourthPVE(),
            staleRecentPVE(),
            failedZeroTsPBS(),
            staleMidPVE(),
            failedOldestPBS(),
            staleThirdPVE(),
          ]}
        />
      ));

      await vi.advanceTimersByTimeAsync(50);

      // Even while both backup inventories fail, Backup servers stay mounted
      // and separate collection-failure and stale-reading banners list their
      // respective sources longest silence first.
      expect(screen.getByText('Could not load Proxmox backup inventory')).toBeInTheDocument();
      expect(document.querySelector('[data-backup-servers-section]')).not.toBeNull();

      const collectionBanner = screen.getByTestId('proxmox-backups-collection-banner');
      expect(collectionBanner).toHaveAttribute('role', 'status');
      expect(collectionBanner).toHaveTextContent('Some Proxmox backup collections failed.');
      const collectionDetail = screen.getByTestId('proxmox-backups-collection-banner-detail');
      expect(collectionDetail).toHaveAttribute('aria-live', 'off');
      expect(collectionDetail).toHaveTextContent(
        'Last backup reading: pbs-archive (no reading time reported) and pbs-offsite 42 mins ago.',
      );

      const staleBanner = screen.getByTestId('proxmox-backups-stale-banner');
      expect(staleBanner).toHaveAttribute('role', 'status');
      expect(staleBanner).toHaveTextContent('Some Proxmox backup readings are stale.');
      const staleDetail = screen.getByTestId('proxmox-backups-stale-banner-detail');
      expect(staleDetail).toHaveAttribute('aria-live', 'off');
      // pve-a and pve-b report an 18m telemetry gap that is longer than their
      // recent provider reading, so the banner keeps both facts visible.
      expect(staleDetail).toHaveTextContent(
        'Last backup reading: pve-z 18 mins ago, pve-a 8 mins ago (reported stale age: 18m), pve-b 6 mins ago (reported stale age: 18m) and 1 more source.',
      );

      // Advancing the clock ticks every timestamped source live in both banners.
      await vi.advanceTimersByTimeAsync(60_000);
      expect(collectionDetail).toHaveTextContent(
        'Last backup reading: pbs-archive (no reading time reported) and pbs-offsite 43 mins ago.',
      );
      expect(staleDetail).toHaveTextContent(
        'Last backup reading: pve-z 19 mins ago, pve-a 9 mins ago (reported stale age: 18m), pve-b 7 mins ago (reported stale age: 18m) and 1 more source.',
      );

      // Stale recovery clears only the stale banner; the collection-failure banner stays visible.
      setStaleRecovered(true);
      await vi.advanceTimersByTimeAsync(50);
      expect(screen.queryByTestId('proxmox-backups-stale-banner')).toBeNull();
      expect(screen.getByTestId('proxmox-backups-collection-banner')).toBeInTheDocument();

      // Collection-failure recovery clears the remaining banner immediately.
      setFailedRecovered(true);
      await vi.advanceTimersByTimeAsync(50);
      expect(screen.queryByTestId('proxmox-backups-collection-banner')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('orders multi-source row notices longest-silence-first and ticks Coverage/By-date rows, header tooltips, and open drawers live', async () => {
    vi.useFakeTimers();
    const fixedNow = Date.parse('2026-12-06T12:00:00.000Z');
    vi.setSystemTime(fixedNow);
    try {
      const ago = (mins: number) => new Date(fixedNow - mins * 60_000).toISOString();
      const stalePVE: Resource = {
        ...makePVENode('pve-prod-01', { stale: true }),
        lastSeen: fixedNow - 5_000,
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: ago(25) },
          agent: { status: 'online', lastSeen: new Date(fixedNow - 5_000).toISOString() },
        },
      };
      const stalePBS: Resource = {
        ...makePBSServer('pbs-offsite', { stale: true }),
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: {
          pbs: { status: 'error', lastSeen: ago(42), error: 'connection timed out' },
        },
      };
      const zeroTimePVE: Resource = {
        ...makePVENode('pve-dr-01', { stale: true }),
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
      };
      const gMulti = makeGuest('vm-101', 'billing-db', 101, 'pve-prod-01');
      const gZero = makeGuest('vm-103', 'dr-vault', 103, 'pve-dr-01');

      apiFetchMock.mockImplementation((url: string) => {
        if (url === '/api/backups/pbs') {
          return Promise.resolve(
            jsonResponse({
              data: {
                backups: [
                  {
                    id: 'pbs-offsite/main/vm/101/2026-12-06T09:00:00Z',
                    instance: 'pbs-offsite',
                    datastore: 'main',
                    backupType: 'vm',
                    vmid: '101',
                    backupTime: '2026-12-06T09:00:00Z',
                    size: 4_000_000,
                    protected: false,
                    verified: true,
                    files: ['index.json.blob'],
                    guestInstance: 'prod-pve',
                  },
                ],
              },
            }),
          );
        }
        if (url === '/api/backups/pve') {
          return Promise.resolve(
            jsonResponse({
              data: {
                guestSnapshots: [],
                storageBackups: [
                  {
                    id: 'archive-103',
                    storage: 'local',
                    node: 'pve-dr-01',
                    instance: 'prod-pve',
                    type: 'vm',
                    vmid: 103,
                    time: '2026-12-06T08:00:00Z',
                    ctime: Math.floor(Date.parse('2026-12-06T08:00:00Z') / 1000),
                    size: 2_000_000,
                    format: 'zst',
                    protected: false,
                    volid: 'local:backup/vzdump-qemu-103.vma.zst',
                    isPBS: false,
                    verified: true,
                  },
                ],
                backupTasks: [],
              },
            }),
          );
        }
        return Promise.resolve(jsonResponse({}));
      });

      apiFetchJSONMock.mockResolvedValue({
        data: [
          {
            ...protectionPosture('vm-101'),
            state: 'protected',
            reason: 'recent-verified',
            providerStates: [
              {
                provider: 'proxmox-pbs',
                source: 'pbs-backup-enumeration',
                scope: 'pbs-offsite',
                jobState: 'success',
                historyCompleteness: 'complete',
                permissions: 'sufficient',
                evidenceIds: ['ev-101'],
              },
            ],
          },
          { ...protectionPosture('vm-103'), state: 'protected', reason: 'recent-verified' },
        ],
        policy: protectionPolicy,
      });

      renderInRouter(() => (
        <ProxmoxBackupsTable
          emptyIcon={<span />}
          workloads={[gMulti, gZero]}
          servers={[stalePVE, stalePBS, zeroTimePVE]}
        />
      ));

      await vi.advanceTimersByTimeAsync(50);

      const rows = [...document.querySelectorAll('[data-proxmox-backup-row="coverage"]')];
      const billingRow = rows.find((r) => r.textContent?.includes('billing-db'))!;
      const drRow = rows.find((r) => r.textContent?.includes('dr-vault'))!;
      // pbs-offsite explicitly errored (42m) alongside quiet pve-prod-01 (25m):
      // Poll failed leads with the failed source's live age while quiet dr-vault keeps Stale data.
      expect(billingRow.querySelector('[data-coverage-stale-cue]')).toHaveTextContent(
        'Poll failed · 42m',
      );
      expect(drRow.querySelector('[data-coverage-stale-cue]')).toHaveTextContent('Stale data');
      expect(document.querySelector('[data-backup-verdict-stale]')).toHaveTextContent(
        'Poll failed',
      );
      expect(
        document.querySelector('[data-backup-verdict-stale]')?.getAttribute('title'),
      ).toContain('pbs-offsite (42m)');

      // Expand billing-db coverage drawer and verify Poll failed. lead + aria-live="off" ticking live.
      fireEvent.click(within(billingRow as HTMLElement).getByRole('button'));
      await vi.advanceTimersByTimeAsync(20);
      const coverageNotice = document.querySelector('[data-coverage-stale-notice]')!;
      expect(coverageNotice).toHaveTextContent('Poll failed.');
      expect(coverageNotice.querySelector('[aria-live="off"]')).toHaveTextContent(
        'pbs-offsite for 42m',
      );
      expect(coverageNotice.querySelector('[aria-live="off"]')).toHaveTextContent(
        'pve-prod-01 for 25m',
      );

      await vi.advanceTimersByTimeAsync(60_000);

      expect(billingRow.querySelector('[data-coverage-stale-cue]')).toHaveTextContent(
        'Poll failed · 43m',
      );
      expect(drRow.querySelector('[data-coverage-stale-cue]')).toHaveTextContent('Stale data');
      expect(coverageNotice.querySelector('[aria-live="off"]')).toHaveTextContent(
        'pbs-offsite for 43m',
      );
      expect(coverageNotice.querySelector('[aria-live="off"]')).toHaveTextContent(
        'pve-prod-01 for 26m',
      );
      expect(
        document.querySelector('[data-backup-verdict-stale]')?.getAttribute('title'),
      ).toContain('pbs-offsite (43m)');

      // Switch to By date view and verify restore-point row cue and drawer notice tick live too.
      fireEvent.click(screen.getByRole('link', { name: 'By date' }));
      await vi.advanceTimersByTimeAsync(50);
      const recRows = [...document.querySelectorAll('[data-proxmox-backup-row="recoverable"]')];
      const billingRecRow = recRows.find((r) => r.textContent?.includes('billing-db'))!;
      expect(billingRecRow.querySelector('[data-recoverable-stale-cue]')).toHaveTextContent(
        'Poll failed · 43m',
      );
      fireEvent.click(within(billingRecRow as HTMLElement).getByRole('button'));
      await vi.advanceTimersByTimeAsync(20);
      const recNotice = document.querySelector('[data-recoverable-stale-notice]')!;
      expect(recNotice).toHaveTextContent('Poll failed.');
      expect(recNotice.querySelector('[aria-live="off"]')).toHaveTextContent('pbs-offsite for 43m');

      await vi.advanceTimersByTimeAsync(60_000);
      expect(billingRecRow.querySelector('[data-recoverable-stale-cue]')).toHaveTextContent(
        'Poll failed · 44m',
      );
      expect(recNotice.querySelector('[aria-live="off"]')).toHaveTextContent('pbs-offsite for 44m');
    } finally {
      vi.useRealTimers();
    }
  });

  it('distinguishes failed polls from quiet staleness across Coverage, By-date, summary headers, compact badges, drawers, and search', async () => {
    const fixedNow = Date.parse('2026-12-13T01:00:00.000Z');
    const ago = (mins: number) => new Date(fixedNow - mins * 60_000).toISOString();
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(fixedNow);
    try {
      const [failedRecovered, setFailedRecovered] = createSignal(false);
      const failedPVE = (): Resource => ({
        ...makePVENode('pve-fail', { stale: !failedRecovered() }),
        health: failedRecovered()
          ? { verdict: 'ok', reasons: [] }
          : { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '3h' }] },
        sourceStatus: {
          proxmox: failedRecovered()
            ? { status: 'online', lastSeen: ago(0) }
            : { status: 'error', lastSeen: ago(18), error: 'API request timed out' },
        },
        proxmox: {
          nodeName: 'pve-fail',
          instance: 'prod-pve',
          connectionHealth: failedRecovered() ? 'online' : 'error',
        },
      });
      const authFailedPBS = (): Resource => ({
        ...makePBSServer('pbs-auth', { stale: !failedRecovered() }),
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: {
          pbs: failedRecovered()
            ? { status: 'online', lastSeen: ago(0) }
            : { status: 'unauthorized' },
        },
        pbs: {
          connectionHealth: failedRecovered() ? 'online' : 'unauthorized',
          datastores: [{ name: 'vault', used: 100, total: 1000, status: 'available' }],
        },
      });
      const quietPVE: Resource = {
        ...makePVENode('pve-quiet', { stale: true }),
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: {
          proxmox: { status: 'stale', lastSeen: ago(25) },
        },
      };
      const freshPVE = makePVENode('pve-live');

      const gFailed = makeGuest('vm-201', 'db-poll-fail', 201, 'pve-fail');
      const gAuth = makeGuest('vm-202', 'app-auth-fail', 202, 'pve-quiet');
      const gQuiet = makeGuest('vm-203', 'web-quiet', 203, 'pve-quiet');
      const gLive = makeGuest('vm-204', 'api-live', 204, 'pve-live');

      // Pure model checks: never-read failed PBS paired with quiet PVE must not
      // borrow the quiet PVE's 25m age onto the Poll failed badge.
      const pureSources = collectStaleBackupSources(
        [failedPVE(), authFailedPBS(), quietPVE, freshPVE],
        [gFailed, gAuth, gQuiet, gLive],
        fixedNow,
      );
      const pureModel = buildProxmoxBackupRecoveryModel({
        workloads: [gFailed, gAuth, gQuiet, gLive],
        pbsBackups: [
          {
            id: 'pbs-auth/vault/vm/202/2026-12-12T22:00:00Z',
            instance: 'pbs-auth',
            datastore: 'vault',
            namespace: '',
            backupType: 'vm',
            vmid: '202',
            backupTime: '2026-12-12T22:00:00Z',
            size: 3_000_000,
            protected: true,
            verified: true,
            files: ['index.json.blob'],
            guestInstance: 'prod-pve',
          },
        ],
        archives: [
          {
            id: 'archive-201',
            storage: 'local',
            node: 'pve-fail',
            instance: 'prod-pve',
            type: 'vm',
            vmid: 201,
            time: '2026-12-12T23:00:00Z',
            ctime: Math.floor(Date.parse('2026-12-12T23:00:00Z') / 1000),
            size: 2_000_000,
            format: 'zst',
            protected: false,
            volid: 'local:backup/vzdump-qemu-201.vma.zst',
            isPBS: false,
            verified: true,
          },
        ],
        snapshots: [],
        tasks: [],
        nowMs: fixedNow,
        protectionPostures: new Map([
          [
            'vm-201',
            { ...protectionPosture('vm-201'), state: 'protected', reason: 'recent-verified' },
          ],
          [
            'vm-202',
            {
              ...protectionPosture('vm-202'),
              state: 'protected',
              reason: 'recent-verified',
              providerStates: [
                {
                  provider: 'proxmox-pbs',
                  source: 'pbs-backup-enumeration',
                  scope: 'pbs-auth',
                  jobState: 'success',
                  historyCompleteness: 'complete',
                  permissions: 'sufficient',
                  evidenceIds: ['ev-202'],
                },
              ],
            },
          ],
          [
            'vm-203',
            { ...protectionPosture('vm-203'), state: 'protected', reason: 'recent-verified' },
          ],
          [
            'vm-204',
            { ...protectionPosture('vm-204'), state: 'protected', reason: 'recent-verified' },
          ],
        ]),
        protectionPosturesResolved: true,
      });
      const pureByName = new Map(pureModel.coverageRows.map((row) => [row.workload.name, row]));
      expect(
        getCoverageRowStaleNotice(
          pureByName.get('db-poll-fail')!,
          pureSources,
          undefined,
          fixedNow,
        ),
      ).toMatchObject({
        kind: 'collection-error',
        badge: 'Poll failed · 18m',
        compactBadge: 'Poll failed',
      });
      expect(
        getCoverageRowStaleNotice(
          pureByName.get('app-auth-fail')!,
          pureSources,
          undefined,
          fixedNow,
        ),
      ).toMatchObject({
        kind: 'collection-error',
        badge: 'Poll failed',
        compactBadge: 'Poll failed',
      });
      expect(
        getCoverageRowStaleNotice(pureByName.get('web-quiet')!, pureSources, undefined, fixedNow),
      ).toMatchObject({
        kind: 'stale',
        badge: 'Stale · 25m',
        compactBadge: 'Stale',
      });

      apiFetchMock.mockImplementation((url: string) => {
        if (url === '/api/backups/pbs') {
          return Promise.resolve(
            jsonResponse({
              data: {
                backups: [
                  {
                    id: 'pbs-auth/vault/vm/202/2026-12-12T22:00:00Z',
                    instance: 'pbs-auth',
                    datastore: 'vault',
                    backupType: 'vm',
                    vmid: '202',
                    backupTime: '2026-12-12T22:00:00Z',
                    size: 3_000_000,
                    protected: true,
                    verified: true,
                    files: ['index.json.blob'],
                    guestInstance: 'prod-pve',
                  },
                ],
              },
            }),
          );
        }
        if (url === '/api/backups/pve') {
          return Promise.resolve(
            jsonResponse({
              data: {
                guestSnapshots: [],
                storageBackups: [
                  {
                    id: 'archive-201',
                    storage: 'local',
                    node: 'pve-fail',
                    instance: 'prod-pve',
                    type: 'vm',
                    vmid: 201,
                    time: '2026-12-12T23:00:00Z',
                    ctime: Math.floor(Date.parse('2026-12-12T23:00:00Z') / 1000),
                    size: 2_000_000,
                    format: 'zst',
                    protected: false,
                    volid: 'local:backup/vzdump-qemu-201.vma.zst',
                    isPBS: false,
                    verified: true,
                  },
                  {
                    id: 'archive-203',
                    storage: 'local',
                    node: 'pve-quiet',
                    instance: 'prod-pve',
                    type: 'vm',
                    vmid: 203,
                    time: '2026-12-12T21:00:00Z',
                    ctime: Math.floor(Date.parse('2026-12-12T21:00:00Z') / 1000),
                    size: 1_500_000,
                    format: 'zst',
                    protected: false,
                    volid: 'local:backup/vzdump-qemu-203.vma.zst',
                    isPBS: false,
                    verified: true,
                  },
                  {
                    id: 'archive-204',
                    storage: 'local',
                    node: 'pve-live',
                    instance: 'prod-pve',
                    type: 'vm',
                    vmid: 204,
                    time: '2026-12-13T00:00:00Z',
                    ctime: Math.floor(Date.parse('2026-12-13T00:00:00Z') / 1000),
                    size: 1_800_000,
                    format: 'zst',
                    protected: false,
                    volid: 'local:backup/vzdump-qemu-204.vma.zst',
                    isPBS: false,
                    verified: true,
                  },
                ],
                backupTasks: [],
              },
            }),
          );
        }
        return Promise.resolve(jsonResponse({}));
      });

      apiFetchJSONMock.mockResolvedValue({
        data: [
          { ...protectionPosture('vm-201'), state: 'protected', reason: 'recent-verified' },
          {
            ...protectionPosture('vm-202'),
            state: 'protected',
            reason: 'recent-verified',
            providerStates: [
              {
                provider: 'proxmox-pbs',
                source: 'pbs-backup-enumeration',
                scope: 'pbs-auth',
                jobState: 'success',
                historyCompleteness: 'complete',
                permissions: 'sufficient',
                evidenceIds: ['ev-202'],
              },
            ],
          },
          { ...protectionPosture('vm-203'), state: 'protected', reason: 'recent-verified' },
          { ...protectionPosture('vm-204'), state: 'protected', reason: 'recent-verified' },
        ],
        policy: protectionPolicy,
      });

      renderInRouter(() => (
        <ProxmoxBackupsTable
          emptyIcon={<span />}
          workloads={[gFailed, gAuth, gQuiet, gLive]}
          servers={[failedPVE(), authFailedPBS(), quietPVE, freshPVE]}
          summaryAside={(days) => (
            <ProxmoxBackupJobsCard
              jobs={{
                timezone: 'UTC',
                historyState: 'complete',
                last24h: {
                  historyState: 'complete',
                  counts: { success: 4, failed: 0, warning: 0, running: 0, unknown: 0 },
                  failures: [],
                },
                days: [
                  {
                    date: '2026-12-13',
                    historyState: 'complete',
                    counts: { success: 4, failed: 0, warning: 0, running: 0, unknown: 0 },
                    failures: [],
                  },
                ],
              }}
              selectedDay={days.selectedDay()}
              staleNotice={days.staleNotice?.()}
              staleKind={days.staleKind?.()}
            />
          )}
        />
      ));

      await waitFor(() => {
        expect(document.querySelectorAll('[data-proxmox-backup-row="coverage"]')).toHaveLength(4);
      });

      // Summary card headers show Poll failed while collection errors exist.
      expect(document.querySelector('[data-backup-verdict-stale]')).toHaveTextContent(
        'Poll failed',
      );
      expect(document.querySelector('[data-backup-jobs-stale]')).toHaveTextContent('Poll failed');

      const searchInput = screen.getByPlaceholderText(
        'Search backups by workload, node, source, or status',
      );

      // Searching "poll failed" and "collection error" isolates only failed-poll workloads
      // (including unauthorized without error text), excluding quiet stale and live rows.
      for (const query of ['poll failed', 'collection error']) {
        fireEvent.input(searchInput, { target: { value: query } });
        await waitFor(() => {
          expect(document.querySelectorAll('[data-proxmox-backup-row="coverage"]')).toHaveLength(2);
        });
        const matchedText = [...document.querySelectorAll('[data-proxmox-backup-row="coverage"]')]
          .map((row) => row.textContent ?? '')
          .join(' ');
        expect(matchedText).toContain('db-poll-fail');
        expect(matchedText).toContain('app-auth-fail');
        expect(matchedText).not.toContain('web-quiet');
        expect(matchedText).not.toContain('api-live');
      }

      // Searching "stale data" still matches all three non-fresh workloads, excluding api-live.
      fireEvent.input(searchInput, { target: { value: 'stale data' } });
      await waitFor(() => {
        expect(document.querySelectorAll('[data-proxmox-backup-row="coverage"]')).toHaveLength(3);
      });
      fireEvent.input(searchInput, { target: { value: '' } });
      await waitFor(() => {
        expect(document.querySelectorAll('[data-proxmox-backup-row="coverage"]')).toHaveLength(4);
      });

      // Switch to By date and verify failed-poll search + cues + drawer lead.
      fireEvent.click(screen.getByRole('link', { name: 'By date' }));
      await waitFor(() => {
        expect(document.querySelectorAll('[data-proxmox-backup-row="recoverable"]')).toHaveLength(
          4,
        );
      });
      fireEvent.input(searchInput, { target: { value: 'poll failed' } });
      await waitFor(() => {
        expect(document.querySelectorAll('[data-proxmox-backup-row="recoverable"]')).toHaveLength(
          2,
        );
      });
      const failedRecRows = [
        ...document.querySelectorAll('[data-proxmox-backup-row="recoverable"]'),
      ];
      const authRecRow = failedRecRows.find((r) => r.textContent?.includes('app-auth-fail'))!;
      expect(authRecRow.querySelector('[data-recoverable-stale-cue]')).toHaveTextContent(
        'Poll failed',
      );
      fireEvent.click(within(authRecRow as HTMLElement).getByRole('button'));
      await waitFor(() => {
        expect(document.querySelector('[data-recoverable-stale-notice]')).toHaveTextContent(
          'Poll failed.',
        );
      });

      // When failed polls recover while quiet stale remains, summary headers downgrade to Stale data.
      setFailedRecovered(true);
      await waitFor(() => {
        expect(document.querySelector('[data-backup-verdict-stale]')).toHaveTextContent(
          'Stale data',
        );
      });
      expect(document.querySelector('[data-backup-jobs-stale]')).toHaveTextContent('Stale data');
    } finally {
      vi.useRealTimers();
    }
  });
});
