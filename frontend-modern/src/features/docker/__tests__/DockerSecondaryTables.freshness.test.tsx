import { cleanup, render, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { JSX } from 'solid-js';

import type { Resource } from '@/types/resource';
import { DockerApplications } from '../DockerApplications';
import { DockerImagesTable } from '../DockerImagesTable';
import { DockerNetworksTable } from '../DockerNetworksTable';
import { DockerServicesTable } from '../DockerServicesTable';
import { DockerStorageUsageTable } from '../DockerStorageUsageTable';
import { DockerSwarmNodesTable } from '../DockerSwarmNodesTable';
import { DockerTasksTable } from '../DockerTasksTable';
import { DockerVolumesTable } from '../DockerVolumesTable';

const mockNavigate = vi.hoisted(() => vi.fn());
vi.mock('@solidjs/router', () => ({
  A: (props: { href: string; class?: string; title?: string; children?: JSX.Element }) => (
    <a href={props.href} class={props.class} title={props.title}>
      {props.children}
    </a>
  ),
  useNavigate: () => mockNavigate,
  useParams: () => ({}),
  useSearchParams: () => [{}, vi.fn()],
}));

const NOW_MS = Date.parse('2026-12-23T03:00:00Z');
const isoAgo = (minutes: number) => new Date(NOW_MS - minutes * 60_000).toISOString();

const staleSource = {
  docker: { source: 'docker', status: 'stale', lastSeen: isoAgo(18) },
};

const errorSource = {
  docker: {
    source: 'docker',
    status: 'error',
    lastSeen: isoAgo(12),
    error: 'Cannot connect to Docker daemon',
  },
};

const healthySource = {
  docker: { source: 'docker', status: 'connected', lastSeen: isoAgo(1) },
};

const baseResource = (id: string, name: string, overrides: Partial<Resource> = {}): Resource =>
  ({
    id,
    name,
    displayName: name,
    platformType: 'docker',
    platformId: 'docker-1',
    sourceType: 'agent',
    status: 'online',
    lastSeen: NOW_MS - 60_000,
    ...overrides,
  }) as Resource;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(NOW_MS);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.clearAllMocks();
});

describe('Docker secondary tables retained stale-metric dimming', () => {
  it('dims retained storage buckets on stale hosts while keeping live hosts crisp', () => {
    const staleHost = baseResource('docker-host-stale', 'nas-docker', {
      type: 'docker-host',
      sourceStatus: errorSource,
      docker: {
        hostname: 'nas-docker',
        hostSourceId: 'nas-docker',
        imagesUsage: {
          totalCount: 8,
          activeCount: 5,
          totalSizeBytes: 4_200_000_000,
          reclaimableBytes: 1_000_000_000,
        },
        containersUsage: {
          totalCount: 4,
          activeCount: 3,
          totalSizeBytes: 1_100_000_000,
          reclaimableBytes: 100_000_000,
        },
        volumesUsage: {
          totalCount: 6,
          activeCount: 4,
          totalSizeBytes: 12_400_000_000,
          reclaimableBytes: 2_000_000_000,
        },
        buildCacheUsage: {
          totalCount: 10,
          activeCount: 0,
          totalSizeBytes: 2_800_000_000,
          reclaimableBytes: 2_800_000_000,
        },
      },
    });
    const liveHost = baseResource('docker-host-live', 'prod-docker', {
      type: 'docker-host',
      sourceStatus: healthySource,
      docker: {
        hostname: 'prod-docker',
        hostSourceId: 'prod-docker',
        imagesUsage: {
          totalCount: 3,
          activeCount: 3,
          totalSizeBytes: 2_000_000_000,
          reclaimableBytes: 0,
        },
      },
    });

    const { container } = render(() => (
      <DockerStorageUsageTable
        hosts={[staleHost, liveHost]}
        emptyIcon={null}
        emptyTitle="None"
        emptyDescription=""
      />
    ));

    const staleRow = container.querySelector('[data-docker-storage-row="docker-host-stale"]')!;
    const staleBuckets = staleRow.querySelectorAll('[data-storage-reading="last-known"]');
    expect(staleBuckets).toHaveLength(4);
    staleBuckets.forEach((el) => {
      expect(el).toHaveClass('last-known-reading');
      expect(el.textContent).toContain(', last known');
      expect(el.getAttribute('title')).toContain('Cannot connect to Docker daemon');
    });

    const liveRow = container.querySelector('[data-docker-storage-row="docker-host-live"]')!;
    const liveBuckets = liveRow.querySelectorAll('[data-storage-reading="current"]');
    expect(liveBuckets).toHaveLength(1);
    expect(liveBuckets[0]).not.toHaveClass('last-known-reading');
    expect(liveBuckets[0].textContent).not.toContain('last known');
  });

  it('dims retained volume size and ref counts on stale volumes only', () => {
    const staleVolume = baseResource('vol-stale', 'pg_data', {
      type: 'docker-volume',
      sourceStatus: staleSource,
      docker: {
        driver: 'local',
        scope: 'local',
        sizeBytes: 8_589_934_592,
        refCount: 2,
      },
    });
    const liveVolume = baseResource('vol-live', 'redis_data', {
      type: 'docker-volume',
      sourceStatus: healthySource,
      docker: {
        driver: 'local',
        scope: 'local',
        sizeBytes: 1_073_741_824,
        refCount: 1,
      },
    });

    const { container } = render(() => (
      <DockerVolumesTable
        resources={[staleVolume, liveVolume]}
        emptyIcon={null}
        emptyTitle="None"
        emptyDescription=""
      />
    ));

    const staleRow = container.querySelector('[data-docker-volume-row="vol-stale"]')!;
    const staleSize = staleRow.querySelector('[data-size-reading="last-known"]')!;
    const staleRefs = staleRow.querySelector('[data-refs-reading="last-known"]')!;
    expect(staleSize).toHaveClass('last-known-reading');
    expect(staleRefs).toHaveClass('last-known-reading');
    expect(staleSize.textContent).toContain(', last known');
    expect(staleRefs.textContent).toContain(', last known');

    const liveRow = container.querySelector('[data-docker-volume-row="vol-live"]')!;
    expect(liveRow.querySelector('[data-size-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-refs-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
  });

  it('dims retained image consumers, size, and passive update badges on stale images while keeping Check failed actionable', () => {
    const staleImage = baseResource('img-stale', 'nginx:1.27', {
      type: 'docker-image',
      sourceStatus: staleSource,
      docker: {
        hostname: 'nas-docker',
        sizeBytes: 187_000_000,
        containerCount: 2,
      },
    });
    const staleFailedImage = baseResource('img-stale-err', 'postgres:16', {
      type: 'docker-image',
      sourceStatus: errorSource,
      docker: {
        hostname: 'nas-docker',
        sizeBytes: 420_000_000,
        containerCount: 1,
        updateStatus: {
          updateAvailable: false,
          error: 'rate limit exceeded',
        },
      },
    });
    const liveImage = baseResource('img-live', 'redis:7', {
      type: 'docker-image',
      sourceStatus: healthySource,
      docker: {
        hostname: 'prod-docker',
        sizeBytes: 130_000_000,
        containerCount: 1,
      },
    });

    const { container } = render(() => (
      <DockerImagesTable
        resources={[staleImage, staleFailedImage, liveImage]}
        emptyIcon={null}
        emptyTitle="None"
        emptyDescription=""
      />
    ));

    const staleRow = container.querySelector('[data-docker-image-row="img-stale"]')!;
    expect(staleRow.querySelector('[data-consumers-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(staleRow.querySelector('[data-size-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(staleRow.querySelector('[data-update-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );

    const failedRow = container.querySelector('[data-docker-image-row="img-stale-err"]')!;
    const checkFailedButton = within(failedRow as HTMLElement).getByRole('button', {
      name: /Check failed for postgres:16/,
    });
    expect(checkFailedButton).toHaveAttribute('data-update-reading', 'last-known');
    expect(checkFailedButton).not.toHaveClass('last-known-reading');

    const liveRow = container.querySelector('[data-docker-image-row="img-live"]')!;
    expect(liveRow.querySelector('[data-consumers-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-size-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-update-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
  });

  it('dims retained Swarm service replicas and update state on stale services', () => {
    const staleService = baseResource('svc-stale', 'api', {
      type: 'docker-service',
      sourceStatus: staleSource,
      docker: {
        hostname: 'mgr-1',
        image: 'ghcr.io/acme/api:1.0',
        mode: 'replicated',
        desiredTasks: 3,
        runningTasks: 3,
      },
    });
    const liveService = baseResource('svc-live', 'web', {
      type: 'docker-service',
      sourceStatus: healthySource,
      docker: {
        hostname: 'mgr-2',
        image: 'ghcr.io/acme/web:1.0',
        mode: 'replicated',
        desiredTasks: 2,
        runningTasks: 2,
      },
    });

    const { container } = render(() => (
      <DockerServicesTable
        resources={[staleService, liveService]}
        emptyIcon={null}
        emptyTitle="None"
        emptyDescription=""
      />
    ));

    const staleRow = container.querySelector('[data-docker-service-row="svc-stale"]')!;
    expect(staleRow.querySelector('[data-desired-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(staleRow.querySelector('[data-running-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(staleRow.querySelector('[data-update-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );

    const liveRow = container.querySelector('[data-docker-service-row="svc-live"]')!;
    expect(liveRow.querySelector('[data-desired-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-running-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-update-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
  });

  it('dims retained Swarm task states and started times on stale tasks', () => {
    const staleTask = baseResource('task-stale', 'api.1', {
      type: 'docker-task',
      sourceStatus: staleSource,
      docker: {
        serviceName: 'api',
        slot: 1,
        desiredState: 'running',
        currentState: 'running',
        nodeName: 'mgr-1',
        startedAt: isoAgo(90),
      },
    });
    const liveTask = baseResource('task-live', 'web.1', {
      type: 'docker-task',
      sourceStatus: healthySource,
      docker: {
        serviceName: 'web',
        slot: 1,
        desiredState: 'running',
        currentState: 'running',
        nodeName: 'mgr-2',
        startedAt: isoAgo(30),
      },
    });

    const { container } = render(() => (
      <DockerTasksTable
        resources={[staleTask, liveTask]}
        emptyIcon={null}
        emptyTitle="None"
        emptyDescription=""
      />
    ));

    const staleRow = container.querySelector('[data-docker-task-row="task-stale"]')!;
    expect(staleRow.querySelector('[data-desired-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(staleRow.querySelector('[data-task-state-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(staleRow.querySelector('[data-started-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );

    const liveRow = container.querySelector('[data-docker-task-row="task-live"]')!;
    expect(liveRow.querySelector('[data-desired-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-task-state-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-started-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
  });

  it('dims retained Swarm node availability, reachability, CPUs, and memory on stale nodes', () => {
    const staleNode = baseResource('node-stale', 'swarm-mgr-1', {
      type: 'docker-swarm-node',
      sourceStatus: staleSource,
      docker: {
        nodeRole: 'manager',
        availability: 'active',
        leader: true,
        nanoCpus: 8_000_000_000,
        memoryBytes: 17_179_869_184,
      },
    });
    const liveNode = baseResource('node-live', 'swarm-wrk-1', {
      type: 'docker-swarm-node',
      sourceStatus: healthySource,
      docker: {
        nodeRole: 'worker',
        availability: 'active',
        managerReachability: 'reachable',
        nanoCpus: 4_000_000_000,
        memoryBytes: 8_589_934_592,
      },
    });

    const { container } = render(() => (
      <DockerSwarmNodesTable
        resources={[staleNode, liveNode]}
        emptyIcon={null}
        emptyTitle="None"
        emptyDescription=""
      />
    ));

    const staleRow = container.querySelector('[data-docker-swarm-node-row="node-stale"]')!;
    expect(staleRow.querySelector('[data-availability-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(staleRow.querySelector('[data-reachability-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(staleRow.querySelector('[data-cpu-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(staleRow.querySelector('[data-memory-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );

    const liveRow = container.querySelector('[data-docker-swarm-node-row="node-live"]')!;
    expect(liveRow.querySelector('[data-availability-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-reachability-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-cpu-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-memory-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
  });

  it('dims retained network container attachments and state on stale networks', () => {
    const staleNetwork = baseResource('net-stale', 'app_default', {
      type: 'docker-network',
      sourceStatus: staleSource,
      docker: {
        driver: 'bridge',
        hostname: 'nas-docker',
      },
    });
    const liveNetwork = baseResource('net-live', 'proxy_net', {
      type: 'docker-network',
      sourceStatus: healthySource,
      docker: {
        driver: 'bridge',
        hostname: 'prod-docker',
      },
    });

    const { container } = render(() => (
      <DockerNetworksTable
        resources={[staleNetwork, liveNetwork]}
        emptyIcon={null}
        emptyTitle="None"
        emptyDescription=""
      />
    ));

    const staleRow = container.querySelector('[data-docker-network-row="net-stale"]')!;
    expect(staleRow.querySelector('[data-attachments-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(staleRow.querySelector('[data-network-state-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );

    const liveRow = container.querySelector('[data-docker-network-row="net-live"]')!;
    expect(liveRow.querySelector('[data-attachments-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-network-state-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
  });

  it('dims retained Compose application service and container counts on stale hosts', () => {
    const staleHost = baseResource('host-stale', 'nas-docker', {
      type: 'docker-host',
      sourceStatus: staleSource,
      docker: { hostname: 'nas-docker', hostSourceId: 'nas-docker' },
    });
    const liveHost = baseResource('host-live', 'prod-docker', {
      type: 'docker-host',
      sourceStatus: healthySource,
      docker: { hostname: 'prod-docker', hostSourceId: 'prod-docker' },
    });
    const staleContainer = baseResource('ctr-stale', 'media-jellyfin', {
      type: 'app-container',
      parentId: 'host-stale',
      sourceStatus: staleSource,
      docker: {
        hostname: 'nas-docker',
        hostSourceId: 'nas-docker',
        containerState: 'running',
        labels: {
          'com.docker.compose.project': 'media',
          'com.docker.compose.service': 'jellyfin',
        },
      },
    });
    const liveContainer = baseResource('ctr-live', 'ingress-caddy', {
      type: 'app-container',
      parentId: 'host-live',
      sourceStatus: healthySource,
      docker: {
        hostname: 'prod-docker',
        hostSourceId: 'prod-docker',
        containerState: 'running',
        labels: {
          'com.docker.compose.project': 'ingress',
          'com.docker.compose.service': 'caddy',
        },
      },
    });

    const { container } = render(() => (
      <DockerApplications
        hosts={[staleHost, liveHost]}
        containers={[staleContainer, liveContainer]}
        refresh={async () => {}}
      />
    ));

    const staleRow = container.querySelector('[data-docker-application-row="media"]')!;
    expect(staleRow.querySelector('[data-services-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );
    expect(staleRow.querySelector('[data-containers-reading="last-known"]')).toHaveClass(
      'last-known-reading',
    );

    const liveRow = container.querySelector('[data-docker-application-row="ingress"]')!;
    expect(liveRow.querySelector('[data-services-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
    expect(liveRow.querySelector('[data-containers-reading="current"]')).not.toHaveClass(
      'last-known-reading',
    );
  });
});
