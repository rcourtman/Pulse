import { describe, expect, it } from 'vitest';

import type { Resource } from '@/types/resource';
import { getSimpleStatusIndicator } from '@/utils/status';

import {
  applyDockerSourceFreshness,
  compareDockerContainers,
  createDockerContainerComparator,
  filterDockerResources,
  getDockerContainerStaleNotice,
  getDockerHostContainersStaleNotice,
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

  it('scopes container and host-group freshness to Docker without borrowing unrelated or agent-only staleness', () => {
    const dockerHealthyAgentStaleHost = makeHost({
      id: 'agent:docker-healthy-agent-stale',
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
      sourceStatus: {
        docker: { status: 'connected', lastSeen: isoAgo(1) },
        agent: { status: 'stale', lastSeen: isoAgo(19) },
      },
    });
    const dockerErroredHost = makeHost({
      id: 'agent:docker-socket-err',
      status: 'online',
      sourceStatus: {
        docker: {
          status: 'error',
          lastSeen: isoAgo(12),
          error: 'Cannot connect to Docker daemon socket',
        },
        agent: { status: 'connected', lastSeen: isoAgo(1) },
      },
    });

    expect(getDockerHostContainersStaleNotice(dockerHealthyAgentStaleHost, NOW_MS)).toBeNull();
    const erroredGroupNotice = getDockerHostContainersStaleNotice(dockerErroredHost, NOW_MS);
    expect(erroredGroupNotice?.kind).toBe('collection-error');
    expect(erroredGroupNotice?.label).toBe('Collection error');
    expect(erroredGroupNotice?.age).toBe('12m');

    const containerWithoutSource: Resource = {
      id: 'app-container:web',
      name: 'web',
      displayName: 'web',
      parentId: dockerErroredHost.id,
      platformId: 'homelab',
      platformType: 'docker',
      sourceType: 'agent',
      status: 'running',
      type: 'app-container',
      lastSeen: NOW_MS - 12 * 60_000,
      docker: {
        hostname: 'docker-unified',
        containerState: 'running',
      },
    };
    const inherited = getDockerContainerStaleNotice(
      containerWithoutSource,
      dockerErroredHost,
      NOW_MS,
    );
    expect(inherited?.kind).toBe('collection-error');
    expect(inherited?.age).toBe('12m');

    expect(
      getDockerContainerStaleNotice(containerWithoutSource, dockerHealthyAgentStaleHost, NOW_MS),
    ).toBeNull();

    const explicitlyHealthyContainer: Resource = {
      ...containerWithoutSource,
      sourceStatus: {
        docker: { status: 'connected', lastSeen: isoAgo(1) },
      },
    };
    expect(
      getDockerContainerStaleNotice(explicitlyHealthyContainer, dockerErroredHost, NOW_MS),
    ).toBeNull();

    // Custom getNotice propagates into both status triad and search filtering.
    const hostNoticeReader = (res: Resource) =>
      getDockerContainerStaleNotice(res, dockerErroredHost, NOW_MS);
    expect(
      filterDockerResources([containerWithoutSource], '', 'degraded', hostNoticeReader),
    ).toHaveLength(1);
    expect(
      filterDockerResources([containerWithoutSource], '', 'online', hostNoticeReader),
    ).toHaveLength(0);
    expect(
      filterDockerResources([containerWithoutSource], 'collection error', 'all', hostNoticeReader),
    ).toHaveLength(1);

    // Attention-first sorting places stale running containers ahead of live green ones.
    const liveContainer: Resource = {
      ...containerWithoutSource,
      id: 'app-container:alpha-live',
      name: 'alpha-live',
      displayName: 'alpha-live',
      sourceStatus: { docker: { status: 'connected', lastSeen: isoAgo(1) } },
    };
    const staleContainer: Resource = {
      ...containerWithoutSource,
      id: 'app-container:zeta-stale',
      name: 'zeta-stale',
      displayName: 'zeta-stale',
      sourceStatus: { docker: { status: 'stale', lastSeen: isoAgo(20) } },
    };
    const unhealthyContainer: Resource = {
      ...containerWithoutSource,
      id: 'app-container:mid-unhealthy',
      name: 'mid-unhealthy',
      displayName: 'mid-unhealthy',
      docker: { hostname: 'docker-unified', containerState: 'running', health: 'unhealthy' },
    };
    expect(
      [liveContainer, staleContainer, unhealthyContainer]
        .sort(compareDockerContainers)
        .map((item) => item.name),
    ).toEqual(['mid-unhealthy', 'zeta-stale', 'alpha-live']);

    // Custom notice reader propagates parent-host freshness into container sorting
    // while ignoring unrelated Proxmox/agent staleness on unified hosts.
    const hostById = new Map<string, Resource>([
      [dockerHealthyAgentStaleHost.id, dockerHealthyAgentStaleHost],
      [dockerErroredHost.id, dockerErroredHost],
    ]);
    const alphaOnUnifiedHealthy: Resource = {
      ...containerWithoutSource,
      id: 'app-container:alpha-unified',
      name: 'alpha-unified',
      displayName: 'alpha-unified',
      parentId: dockerHealthyAgentStaleHost.id,
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '22m' }],
      },
      sourceStatus: {
        docker: { status: 'connected', lastSeen: isoAgo(1) },
        proxmox: { status: 'stale', lastSeen: isoAgo(22) },
      },
    };
    const zetaOnErroredHost: Resource = {
      ...containerWithoutSource,
      id: 'app-container:zeta-errored-host',
      name: 'zeta-errored-host',
      displayName: 'zeta-errored-host',
      parentId: dockerErroredHost.id,
    };
    const parentAwareCompare = createDockerContainerComparator((res) =>
      getDockerContainerStaleNotice(res, hostById.get(res.parentId ?? ''), NOW_MS),
    );
    expect(
      [alphaOnUnifiedHealthy, zetaOnErroredHost].sort(parentAwareCompare).map((item) => item.name),
    ).toEqual(['zeta-errored-host', 'alpha-unified']);
  });
});
