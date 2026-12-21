import { describe, expect, it } from 'vitest';

import type { Resource } from '@/types/resource';
import { getSimpleStatusIndicator } from '@/utils/status';

import {
  applyDockerSourceFreshness,
  filterDockerResources,
  getDockerStaleNotice,
} from '../dockerPageModel';

const NOW_MS = Date.parse('2026-12-21T12:15:00Z');
const isoAgo = (minutes: number) => new Date(NOW_MS - minutes * 60_000).toISOString();

const makeHost = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'agent:docker-unified',
  name: 'docker-unified',
  displayName: 'docker-unified',
  platformId: 'homelab',
  platformType: 'docker',
  sourceType: 'hybrid',
  status: 'online',
  type: 'agent',
  lastSeen: NOW_MS - 15_000,
  docker: {
    hostname: 'docker-unified',
    runtimeVersion: '27.5.1',
  } as Resource['docker'],
  ...overrides,
});

describe('Docker multi-source host freshness attribution', () => {
  it('ignores unrelated impaired source telemetry_stale when Docker and agent sources are healthy', () => {
    const unifiedHealthyDocker = makeHost({
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '22m' }],
      },
      sourceStatus: {
        docker: { status: 'connected', lastSeen: isoAgo(1) },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
        proxmox: { status: 'stale', lastSeen: isoAgo(22) },
      },
    });

    expect(getDockerStaleNotice(unifiedHealthyDocker, NOW_MS)).toBeNull();
    expect(
      applyDockerSourceFreshness(
        unifiedHealthyDocker,
        getSimpleStatusIndicator(unifiedHealthyDocker.status),
      ),
    ).toEqual({ variant: 'success', label: 'Online' });
    expect(filterDockerResources([unifiedHealthyDocker], '', 'online')).toHaveLength(1);
    expect(filterDockerResources([unifiedHealthyDocker], '', 'degraded')).toHaveLength(0);
  });

  it('ignores unrelated impaired source telemetry_stale when Docker alone is present and connected', () => {
    const dockerOnlyHealthy = makeHost({
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '15m' }],
      },
      sourceStatus: {
        docker: { status: 'online', lastSeen: isoAgo(1) },
        pbs: { status: 'error', lastSeen: isoAgo(15), error: '401 Unauthorized' },
      },
    });

    expect(getDockerStaleNotice(dockerOnlyHealthy, NOW_MS)).toBeNull();
  });

  it('still honors backend telemetry_stale when no unrelated source explains it', () => {
    const unexplainedStale = makeHost({
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '18m' }],
      },
      sourceStatus: {
        docker: { status: 'connected', lastSeen: isoAgo(18) },
      },
    });

    const notice = getDockerStaleNotice(unexplainedStale, NOW_MS);
    expect(notice?.kind).toBe('stale');
    expect(notice?.label).toBe('Stale data');
    expect(notice?.age).toBe('18m');
    expect(
      applyDockerSourceFreshness(unexplainedStale, getSimpleStatusIndicator('online')),
    ).toEqual({ variant: 'warning', label: 'Stale data' });
  });

  it('surfaces explicit Docker collection errors as warning on online hosts and keeps offline red', () => {
    const erroredOnline = makeHost({
      id: 'agent:docker-err',
      status: 'online',
      sourceStatus: {
        docker: {
          status: 'error',
          lastSeen: isoAgo(12),
          error: 'permission denied on /var/run/docker.sock',
        },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
      },
    });

    const notice = getDockerStaleNotice(erroredOnline, NOW_MS);
    expect(notice?.kind).toBe('collection-error');
    expect(notice?.label).toBe('Collection error');
    expect(notice?.age).toBe('12m');
    expect(notice?.sourceError).toBe('permission denied on /var/run/docker.sock');
    expect(
      applyDockerSourceFreshness(erroredOnline, getSimpleStatusIndicator(erroredOnline.status)),
    ).toEqual({ variant: 'warning', label: 'Collection error' });
    expect(filterDockerResources([erroredOnline], '', 'degraded')).toHaveLength(1);

    const erroredOffline = makeHost({
      ...erroredOnline,
      status: 'offline',
    });
    expect(
      applyDockerSourceFreshness(erroredOffline, getSimpleStatusIndicator(erroredOffline.status)),
    ).toEqual({ variant: 'danger', label: 'Offline' });
  });
});
