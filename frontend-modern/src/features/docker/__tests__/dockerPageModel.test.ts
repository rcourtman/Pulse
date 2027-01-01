import { describe, expect, it } from 'vitest';

import type { Resource } from '@/types/resource';
import {
  buildDockerComposeApplications,
  composeActivity,
  getDockerComposeApplicationStaleness,
} from '../dockerComposeApplication';
import {
  DOCKER_TAB_SPECS,
  buildDockerIncidentRows,
  buildDockerNetworkAttachmentRows,
  buildDockerPageModel,
  compareDockerContainers,
  compareDockerServices,
  compareDockerSwarmNodes,
  compareDockerTasks,
  dockerContainerPortsCompactSummary,
  dockerServiceStack,
  filterDockerIncidents,
  filterDockerResources,
  getDockerHostSystemBadge,
  getDockerPageTabSpecs,
  getDockerResourceLastReadingMs,
  getDockerStaleNotice,
  hasDockerEngineStorageUsage,
  hasDockerSwarmEvidence,
  hasDockerSwarmInventory,
  mapDockerContainerStatus,
  mapDockerIncidentSeverity,
  mapDockerServiceStatus,
  mapDockerSwarmNodeStatus,
  mapDockerTaskReportedStatus,
  mapDockerTaskStatus,
  resolveDockerPageTabId,
  resolveDockerStaleAge,
  resolveDockerStaleNoticeAt,
  summarizeStaleDockerApplicationHosts,
} from '../dockerPageModel';

const makeResource = (resource: Partial<Resource> & Pick<Resource, 'id' | 'type'>): Resource => ({
  ...resource,
  name: resource.name ?? resource.id,
  displayName: resource.displayName ?? resource.id,
  platformId: resource.platformId ?? 'lab',
  platformType: resource.platformType ?? 'docker',
  sourceType: resource.sourceType ?? 'agent',
  status: resource.status ?? 'online',
  lastSeen: resource.lastSeen ?? 1_700_000_000_000,
});

describe('dockerPageModel', () => {
  it('keeps same-named projects on different runtimes separate through container replacement', () => {
    const child = (id: string, hostSourceId: string) =>
      makeResource({
        id,
        type: 'app-container',
        docker: {
          hostSourceId,
          hostname: 'docker',
          labels: { 'com.docker.compose.project': 'paperless' },
        },
      });
    const web = child('old-web', 'runtime-a');
    const broker = child('broker', 'runtime-a');
    const other = child('other-web', 'runtime-b');
    const apps = buildDockerComposeApplications([], [web, other, broker, child('unscoped', '')]);
    expect(apps.map((app) => app.containers.map((c) => c.id))).toEqual([
      ['old-web', 'broker'],
      ['other-web'],
    ]);
    expect(buildDockerComposeApplications([], [child('new-web', 'runtime-a')])[0].hostId).toBe(
      apps[0].hostId,
    );
    expect(composeActivity([web])).toEqual([]);
  });
  it.each(['vm', 'system-container'] as const)(
    'keeps a linked %s runtime without adopting a same-named guest or its containers',
    (type) => {
      const host = makeResource({
        id: 'home-guest',
        type,
        name: 'docker1',
        platformType: 'proxmox-pve',
        docker: { runtime: 'docker', runtimeVersion: '27.0.0', containerCount: 1 },
      });
      const otherGuest = makeResource({
        id: 'remote-guest',
        type,
        name: 'docker1',
        platformType: 'proxmox-pve',
      });
      const child = makeResource({
        id: 'payments',
        type: 'app-container',
        parentId: host.id,
        docker: { runtime: 'docker', containerId: 'app-1', hostSourceId: 'home-runtime' },
      });
      const model = buildDockerPageModel([host, otherGuest, child]);
      expect(model.hosts.map((resource) => resource.id)).toEqual([host.id]);
      expect(model.containers).toEqual([child]);
      expect(model.resources).not.toContain(otherGuest);
      expect(host.type).toBe(type);
    },
  );

  it('buckets Docker hosts, containers, images, volumes, networks, nodes, tasks, secrets, configs, and Swarm services from canonical resources', () => {
    const model = buildDockerPageModel([
      makeResource({ id: 'docker-host-1', type: 'agent' }),
      makeResource({
        id: 'ctr-1',
        type: 'app-container',
        platformType: 'docker',
      }),
      makeResource({ id: 'svc-1', type: 'docker-service' }),
      makeResource({ id: 'image-1', type: 'docker-image' }),
      makeResource({ id: 'volume-1', type: 'docker-volume' }),
      makeResource({ id: 'network-1', type: 'docker-network' }),
      makeResource({ id: 'node-1', type: 'docker-swarm-node' }),
      makeResource({ id: 'task-1', type: 'docker-task' }),
      makeResource({ id: 'secret-1', type: 'docker-secret' }),
      makeResource({ id: 'config-1', type: 'docker-config' }),
      makeResource({
        id: 'pve-node-1',
        type: 'agent',
        platformType: 'proxmox-pve',
      }),
    ]);

    expect(model.hosts.map((resource) => resource.id)).toEqual(['docker-host-1']);
    expect(model.containers.map((resource) => resource.id)).toEqual(['ctr-1']);
    expect(model.services.map((resource) => resource.id)).toEqual(['svc-1']);
    expect(model.images.map((resource) => resource.id)).toEqual(['image-1']);
    expect(model.volumes.map((resource) => resource.id)).toEqual(['volume-1']);
    expect(model.networks.map((resource) => resource.id)).toEqual(['network-1']);
    expect(model.nodes.map((resource) => resource.id)).toEqual(['node-1']);
    expect(model.tasks.map((resource) => resource.id)).toEqual(['task-1']);
    expect(model.secrets.map((resource) => resource.id)).toEqual(['secret-1']);
    expect(model.configs.map((resource) => resource.id)).toEqual(['config-1']);
    expect(model.resources.map((resource) => resource.id).sort()).toEqual(
      [
        'config-1',
        'ctr-1',
        'docker-host-1',
        'image-1',
        'network-1',
        'node-1',
        'secret-1',
        'svc-1',
        'task-1',
        'volume-1',
      ].sort(),
    );
  });

  it('admits an agent-scoped runtime host when its Docker facet has runtime evidence', () => {
    const model = buildDockerPageModel([
      makeResource({
        id: 'tower',
        type: 'agent',
        platformType: 'agent',
        platformScopes: ['agent'],
        platformData: { docker: { runtime: 'docker' } },
      }),
    ]);

    expect(model.hosts.map((resource) => resource.id)).toEqual(['tower']);
    expect(model.resources.map((resource) => resource.id)).toEqual(['tower']);
  });

  it('declares operator workflow tabs for Docker runtime inventory', () => {
    expect(DOCKER_TAB_SPECS.map((tab) => tab.id)).toEqual([
      'overview',
      'updates',
      'applications',
      'images',
      'storage',
      'networks',
      'swarm',
    ]);
  });

  it('keeps legacy Docker object routes mapped to workflow tabs', () => {
    expect(resolveDockerPageTabId(undefined)).toBe('overview');
    expect(resolveDockerPageTabId('containers')).toBe('overview');
    expect(resolveDockerPageTabId('volumes')).toBe('storage');
    expect(resolveDockerPageTabId('storage')).toBe('storage');
    expect(resolveDockerPageTabId('services')).toBe('swarm');
    expect(resolveDockerPageTabId('tasks')).toBe('swarm');
    expect(resolveDockerPageTabId('swarm-nodes')).toBe('swarm');
    expect(resolveDockerPageTabId('secrets')).toBe('swarm');
    expect(resolveDockerPageTabId('configs')).toBe('swarm');
    expect(resolveDockerPageTabId('unknown')).toBe('overview');
  });

  it('builds host-scoped Docker network attachment rows from relationships and legacy network names', () => {
    const network = makeResource({
      id: 'network-1',
      type: 'docker-network',
      name: 'frontend',
      docker: {
        hostname: 'edge-01',
        hostSourceId: 'docker-host-1',
      },
    });
    const related = makeResource({
      id: 'container-1',
      type: 'app-container',
      name: 'api',
      displayName: 'api',
      status: 'running',
      relationships: [
        {
          sourceId: 'container-1',
          targetId: 'network-1',
          type: 'attached_to',
          confidence: 1,
          active: true,
          discoverer: 'docker_adapter',
          observedAt: '2026-06-03T09:00:00Z',
          lastSeenAt: '2026-06-03T09:00:00Z',
        },
      ],
      docker: {
        hostname: 'edge-01',
        hostSourceId: 'docker-host-1',
        image: 'repo/api:latest',
        containerState: 'running',
        health: 'healthy',
        networks: [{ name: 'frontend', ipv4: '10.88.0.12' }],
      },
    });
    const fallback = makeResource({
      id: 'container-2',
      type: 'app-container',
      name: 'worker',
      displayName: 'worker',
      status: 'running',
      docker: {
        hostname: 'edge-01',
        hostSourceId: 'docker-host-1',
        image: 'repo/worker:latest',
        containerState: 'running',
        networks: [{ name: 'frontend', ipv4: '10.88.0.13' }],
      },
    });
    const otherHost = makeResource({
      id: 'container-3',
      type: 'app-container',
      name: 'other-host-api',
      displayName: 'other-host-api',
      status: 'running',
      docker: {
        hostname: 'edge-02',
        hostSourceId: 'docker-host-2',
        networks: [{ name: 'frontend', ipv4: '10.99.0.12' }],
      },
    });

    const rows = buildDockerNetworkAttachmentRows(network, [network, related, fallback, otherHost]);

    expect(rows.map((row) => [row.name, row.address])).toEqual([
      ['api', '10.88.0.12'],
      ['worker', '10.88.0.13'],
    ]);
    expect(rows[0].searchText).toContain('repo/api:latest');
  });

  it('excludes non-Docker hosts that share the agent type', () => {
    const model = buildDockerPageModel([
      makeResource({
        id: 'truenas-host',
        type: 'agent',
        platformType: 'truenas',
      }),
    ]);
    expect(model.hosts).toEqual([]);
    expect(model.resources).toEqual([]);
  });

  it('surfaces host-identity badges for Docker hosts', () => {
    const lxcHost = makeResource({
      id: 'proxmox-lxc-docker:pve:101',
      type: 'agent',
      name: 'frigate',
      displayName: 'Frigate host',
      docker: { hostSourceId: 'proxmox-lxc-docker:pve:101' },
    });
    const genericDockerHost = makeResource({
      id: 'docker-host-1',
      type: 'agent',
      name: 'plain-docker',
    });

    expect(getDockerHostSystemBadge(lxcHost)?.label).toBe('LXC');
    expect(getDockerHostSystemBadge(genericDockerHost)).toBeUndefined();
  });

  it('surfaces the host OS family as the system badge for plain Docker hosts', () => {
    const debianHost = makeResource({
      id: 'docker-host-debian',
      type: 'agent',
      name: 'edge-apps-01',
      docker: { os: 'Debian GNU/Linux 12 (bookworm)', kernelVersion: '6.8.12-1-amd64' },
    });
    const alpineHost = makeResource({
      id: 'docker-host-alpine',
      type: 'agent',
      name: 'edge-apps-02',
      docker: { os: 'Alpine Linux 3.19' },
    });
    const ubuntuHost = makeResource({
      id: 'docker-host-ubuntu',
      type: 'agent',
      name: 'ops-services-01',
      docker: { os: 'Ubuntu 24.04.1 LTS' },
    });

    expect(getDockerHostSystemBadge(debianHost)?.label).toBe('Debian');
    expect(getDockerHostSystemBadge(debianHost)?.title).toBe('Debian GNU/Linux 12 (bookworm)');
    expect(getDockerHostSystemBadge(alpineHost)?.label).toBe('Alpine');
    expect(getDockerHostSystemBadge(ubuntuHost)?.label).toBe('Ubuntu');
  });

  it('does not treat standalone inactive Docker Swarm metadata as Swarm evidence', () => {
    expect(
      hasDockerSwarmEvidence(
        makeResource({
          id: 'docker-host-1',
          type: 'agent',
          docker: {
            swarm: {
              nodeRole: 'worker',
              localState: 'inactive',
              scope: 'node',
            },
          },
        }),
      ),
    ).toBe(false);

    expect(
      hasDockerSwarmEvidence(
        makeResource({
          id: 'docker-host-1',
          type: 'agent',
          docker: {
            swarm: {
              nodeId: 'node-1',
              nodeRole: 'manager',
              localState: 'active',
            },
          },
        }),
      ),
    ).toBe(true);
  });

  it('derives visible Docker workflow tabs from canonical inventory evidence', () => {
    const hostOnlyModel = buildDockerPageModel([
      makeResource({
        id: 'docker-host-1',
        type: 'agent',
        docker: {
          runtime: 'docker',
          swarm: {
            nodeRole: 'worker',
            localState: 'inactive',
          },
        },
      }),
    ]);
    const runtimeInventoryModel = buildDockerPageModel([
      makeResource({ id: 'docker-host-1', type: 'agent' }),
      makeResource({ id: 'ctr-1', type: 'app-container' }),
      makeResource({ id: 'image-1', type: 'docker-image' }),
      makeResource({ id: 'volume-1', type: 'docker-volume' }),
      makeResource({ id: 'network-1', type: 'docker-network' }),
    ]);
    const swarmModel = buildDockerPageModel([
      makeResource({
        id: 'docker-host-1',
        type: 'agent',
        docker: {
          runtime: 'docker',
          swarm: {
            nodeId: 'node-1',
            nodeRole: 'manager',
            localState: 'active',
          },
        },
      }),
    ]);

    expect(hasDockerSwarmInventory(hostOnlyModel)).toBe(false);
    expect(getDockerPageTabSpecs(hostOnlyModel).map((tab) => tab.id)).toEqual([
      'overview',
      'updates',
    ]);
    expect(getDockerPageTabSpecs(runtimeInventoryModel).map((tab) => tab.id)).toEqual([
      'overview',
      'updates',
      'applications',
      'images',
      'storage',
      'networks',
    ]);
    expect(hasDockerSwarmInventory(swarmModel)).toBe(true);
    expect(getDockerPageTabSpecs(swarmModel).map((tab) => tab.id)).toEqual([
      'overview',
      'updates',
      'swarm',
    ]);
  });

  it('keeps workflow tabs evidence-gated when the active route loads a partial row model', () => {
    const activeRouteModel = buildDockerPageModel([
      makeResource({ id: 'docker-host-1', type: 'agent' }),
    ]);

    expect(
      getDockerPageTabSpecs(activeRouteModel, {
        'docker-image': 3,
        'docker-volume': 2,
        'docker-network': 1,
        'docker-service': 1,
      }).map((tab) => tab.id),
    ).toEqual(['overview', 'updates', 'images', 'storage', 'networks', 'swarm']);
  });

  it('shows the Storage workflow tab when engine disk usage exists without volume rows', () => {
    const model = buildDockerPageModel([
      makeResource({
        id: 'docker-host-storage',
        type: 'agent',
        docker: {
          runtime: 'docker',
          imagesUsage: {
            totalCount: 1,
            totalSizeBytes: 1024,
          },
        },
      }),
    ]);

    expect(getDockerPageTabSpecs(model).map((tab) => tab.id)).toEqual([
      'overview',
      'updates',
      'storage',
    ]);
  });

  it('detects engine storage usage only from populated disk-usage buckets', () => {
    expect(
      hasDockerEngineStorageUsage(
        makeResource({
          id: 'docker-host-empty',
          type: 'agent',
          docker: {
            runtime: 'docker',
            imagesUsage: {
              totalCount: 0,
              totalSizeBytes: 0,
              reclaimableBytes: 0,
            },
          },
        }),
      ),
    ).toBe(false);

    expect(
      hasDockerEngineStorageUsage(
        makeResource({
          id: 'docker-host-storage',
          type: 'agent',
          docker: {
            runtime: 'docker',
            buildCacheUsage: {
              totalCount: 1,
              totalSizeBytes: 1024,
            },
          },
        }),
      ),
    ).toBe(true);
  });

  describe('mapDockerContainerStatus', () => {
    it('escalates dead, OOMKilled, and unhealthy containers to danger', () => {
      expect(
        mapDockerContainerStatus(
          makeResource({ id: 'c-dead', type: 'app-container', docker: { containerState: 'dead' } }),
        ).variant,
      ).toBe('danger');
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-oom',
            type: 'app-container',
            docker: { containerState: 'oomkilled' },
          }),
        ),
      ).toEqual({ variant: 'danger', label: 'OOMKilled' });
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-unhealthy',
            type: 'app-container',
            docker: { containerState: 'running', health: 'unhealthy' },
          }),
        ),
      ).toEqual({ variant: 'danger', label: 'Unhealthy' });
    });

    it('reads an online container without a reported Docker state as running', () => {
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-online-unhealthy',
            type: 'app-container',
            status: 'online',
            docker: { health: 'unhealthy' },
          }),
        ),
      ).toEqual({ variant: 'danger', label: 'Unhealthy' });
      expect(
        mapDockerContainerStatus(
          makeResource({ id: 'c-online', type: 'app-container', status: 'online', docker: {} }),
        ),
      ).toEqual({ variant: 'success', label: 'Running' });
    });

    it('ignores the health status Docker leaves on a stopped container', () => {
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-exited-stale',
            type: 'app-container',
            docker: { containerState: 'exited', exitCode: 0, health: 'unhealthy' },
          }),
        ),
      ).toEqual({ variant: 'muted', label: 'Exited' });
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-exited-crash',
            type: 'app-container',
            docker: { containerState: 'exited', exitCode: 1, health: 'unhealthy' },
          }),
        ),
      ).toEqual({ variant: 'danger', label: 'Exited (1)' });
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-paused-stale',
            type: 'app-container',
            docker: { containerState: 'paused', health: 'unhealthy' },
          }),
        ),
      ).toEqual({ variant: 'muted', label: 'Paused' });
    });

    it('flags exited containers with non-zero exit codes as danger', () => {
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-exit-1',
            type: 'app-container',
            docker: { containerState: 'exited', exitCode: 137 },
          }),
        ),
      ).toEqual({ variant: 'danger', label: 'Exited (137)' });
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-exit-0',
            type: 'app-container',
            docker: { containerState: 'exited', exitCode: 0 },
          }),
        ),
      ).toEqual({ variant: 'muted', label: 'Exited' });
    });

    it('treats restarting and health=starting as warning', () => {
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-restart',
            type: 'app-container',
            docker: { containerState: 'restarting' },
          }),
        ).variant,
      ).toBe('warning');
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-starting',
            type: 'app-container',
            docker: { containerState: 'running', health: 'starting' },
          }),
        ).variant,
      ).toBe('warning');
    });

    it('returns success for healthy running containers', () => {
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-ok',
            type: 'app-container',
            docker: { containerState: 'running', health: 'healthy' },
          }),
        ),
      ).toEqual({ variant: 'success', label: 'Healthy' });
      expect(
        mapDockerContainerStatus(
          makeResource({
            id: 'c-no-health',
            type: 'app-container',
            docker: { containerState: 'running' },
          }),
        ),
      ).toEqual({ variant: 'success', label: 'Running' });
    });
  });

  describe('mapDockerServiceStatus', () => {
    it('classifies services by running vs desired tasks', () => {
      expect(
        mapDockerServiceStatus(
          makeResource({
            id: 'svc-ok',
            type: 'docker-service',
            docker: { desiredTasks: 3, runningTasks: 3 },
          }),
        ).variant,
      ).toBe('success');
      expect(
        mapDockerServiceStatus(
          makeResource({
            id: 'svc-partial',
            type: 'docker-service',
            docker: { desiredTasks: 3, runningTasks: 1 },
          }),
        ),
      ).toEqual({ variant: 'warning', label: '1 / 3 running' });
      expect(
        mapDockerServiceStatus(
          makeResource({
            id: 'svc-zero',
            type: 'docker-service',
            docker: { desiredTasks: 3, runningTasks: 0 },
          }),
        ),
      ).toEqual({ variant: 'danger', label: '0 / 3 running' });
      expect(
        mapDockerServiceStatus(
          makeResource({
            id: 'svc-scaled',
            type: 'docker-service',
            docker: { desiredTasks: 0, runningTasks: 0 },
          }),
        ).variant,
      ).toBe('muted');
    });

    it.each([
      ['a finished job', 'replicated-job', 0, 3, 3, 'success', 'Completed'],
      ['a finished global job from an older agent', 'global-job', 0, 0, 1, 'success', 'Completed'],
      ['a job under way', 'replicated-job', 1, 2, 1, 'success', 'Running'],
      [
        'a job with a failing task',
        'replicated-job',
        0,
        4,
        3,
        'warning',
        '3 / 4 running or finished',
      ],
      ['a failing job', 'global-job', 0, 2, 0, 'danger', '0 / 2 running or finished'],
      ['a finished one-shot service', 'replicated', 0, 0, 1, 'success', 'Completed'],
      ['a global service no node takes', 'global', 0, 0, 0, 'muted', 'No tasks'],
      ['a service scaled to 0', 'replicated', 0, 0, 0, 'muted', 'Scaled to 0'],
    ])('reads %s', (_, mode, runningTasks, desiredTasks, completedTasks, variant, label) => {
      expect(
        mapDockerServiceStatus(
          makeResource({
            id: 'svc',
            type: 'docker-service',
            docker: { mode, runningTasks, desiredTasks, completedTasks },
          }),
        ),
      ).toEqual({ variant, label });
    });

    it('flags paused rollbacks as warning even when replicas match', () => {
      expect(
        mapDockerServiceStatus(
          makeResource({
            id: 'svc-rollback',
            type: 'docker-service',
            docker: {
              desiredTasks: 3,
              runningTasks: 3,
              serviceUpdate: { state: 'paused' },
            },
          }),
        ),
      ).toEqual({ variant: 'warning', label: 'Update paused' });
    });

    it("names each of Docker's mid-change update states as itself", () => {
      const service = (state: string, runningTasks = 3) =>
        mapDockerServiceStatus(
          makeResource({
            id: `svc-${state}`,
            type: 'docker-service',
            docker: { desiredTasks: 3, runningTasks, serviceUpdate: { state } },
          }),
        );
      // Docker reports rollback_started and rollback_paused as snake_case.
      expect(service('rollback_started')).toEqual({ variant: 'warning', label: 'Rolling back' });
      expect(service('rollback_paused')).toEqual({ variant: 'warning', label: 'Rollback paused' });
      expect(service('updating')).toEqual({ variant: 'success', label: 'Healthy' });
      expect(service('rollback_completed')).toEqual({ variant: 'success', label: 'Healthy' });
      // No replicas running is down, whatever the rollout says.
      expect(service('rollback_started', 0)).toEqual({ variant: 'danger', label: '0 / 3 running' });
    });
  });

  describe('Swarm job services', () => {
    const job = (docker: Resource['docker'], status: Resource['status'] = 'offline') =>
      makeResource({ id: 'job', type: 'docker-service', status, docker });
    const chips = (service: Resource) =>
      (['online', 'degraded', 'offline'] as const).filter(
        (chip) => filterDockerResources([service], '', chip).length > 0,
      );

    // The counts are what Docker 29 answers to GET /services?status=true.
    it('reads a finished job as completed, not down', () => {
      // docker service ls: 0/1 (1/1 completed)
      const replicated = job({ mode: 'replicated-job', desiredTasks: 1, completedTasks: 1 });
      expect(mapDockerServiceStatus(replicated)).toEqual({
        variant: 'success',
        label: 'Completed',
      });
      expect(chips(replicated)).toEqual(['online']);
      // docker service ls: 0/0 (1/1 completed)
      const global = job({ mode: 'global-job', completedTasks: 1 }, 'unknown');
      expect(mapDockerServiceStatus(global)).toEqual({ variant: 'success', label: 'Completed' });
    });

    it('still flags a job whose tasks failed', () => {
      // docker service ls: 0/1 (0/1 completed)
      const failed = job({ mode: 'replicated-job', desiredTasks: 1 });
      expect(mapDockerServiceStatus(failed)).toEqual({
        variant: 'danger',
        label: '0 / 1 running or finished',
      });
      expect(chips(failed)).toEqual(['offline']);
      expect(
        mapDockerServiceStatus(job({ mode: 'replicated-job', desiredTasks: 3, completedTasks: 2 })),
      ).toEqual({ variant: 'warning', label: '2 / 3 running or finished' });
    });

    it('does not count completed tasks towards a service that should stay up', () => {
      expect(
        mapDockerServiceStatus(job({ mode: 'replicated', desiredTasks: 1, completedTasks: 1 })),
      ).toEqual({ variant: 'danger', label: '0 / 1 running' });
    });

    it('lists a service whose update is paused under Attention, as its dot says', () => {
      const paused = job(
        {
          mode: 'replicated',
          desiredTasks: 3,
          runningTasks: 3,
          serviceUpdate: { state: 'paused' },
        },
        'online',
      );
      expect(chips(paused)).toEqual(['degraded']);
    });
  });

  describe('mapDockerTaskStatus', () => {
    it('classifies tasks by current state', () => {
      expect(
        mapDockerTaskStatus(
          makeResource({ id: 't-run', type: 'docker-task', docker: { currentState: 'running' } }),
        ).variant,
      ).toBe('success');
      expect(
        mapDockerTaskStatus(
          makeResource({ id: 't-fail', type: 'docker-task', docker: { currentState: 'failed' } }),
        ).variant,
      ).toBe('danger');
      expect(
        mapDockerTaskStatus(
          makeResource({
            id: 't-prep',
            type: 'docker-task',
            docker: { currentState: 'preparing' },
          }),
        ).variant,
      ).toBe('warning');
      expect(
        mapDockerTaskStatus(
          makeResource({
            id: 't-shutdown',
            type: 'docker-task',
            docker: { currentState: 'shutdown', desiredState: 'shutdown' },
          }),
        ).variant,
      ).toBe('muted');
    });
  });

  describe('mapDockerSwarmNodeStatus', () => {
    it('flags unreachable managers as danger', () => {
      expect(
        mapDockerSwarmNodeStatus(
          makeResource({
            id: 'n-mgr-down',
            type: 'docker-swarm-node',
            docker: { nodeRole: 'manager', managerReachability: 'unreachable' },
          }),
        ),
      ).toEqual({ variant: 'danger', label: 'Manager unreachable' });
    });

    it('treats drain as warning and pause as muted', () => {
      expect(
        mapDockerSwarmNodeStatus(
          makeResource({
            id: 'n-drain',
            type: 'docker-swarm-node',
            docker: { availability: 'drain' },
          }),
        ).variant,
      ).toBe('warning');
      expect(
        mapDockerSwarmNodeStatus(
          makeResource({
            id: 'n-pause',
            type: 'docker-swarm-node',
            docker: { availability: 'pause' },
          }),
        ).variant,
      ).toBe('muted');
    });

    it('does not call an active node ready while its state is unknown', () => {
      expect(
        mapDockerSwarmNodeStatus(
          makeResource({
            id: 'n-unknown',
            type: 'docker-swarm-node',
            status: 'unknown',
            docker: { availability: 'active', currentState: 'unknown' },
          }),
        ),
      ).toEqual({ variant: 'muted', label: 'Unknown' });
    });

    it('marks leader nodes with a Leader label', () => {
      expect(
        mapDockerSwarmNodeStatus(
          makeResource({
            id: 'n-leader',
            type: 'docker-swarm-node',
            status: 'online',
            docker: { availability: 'active', leader: true },
          }),
        ),
      ).toEqual({ variant: 'success', label: 'Leader' });
    });
  });

  describe('rank comparators float attention rows above healthy rows', () => {
    it('orders containers danger → warning → muted → success', () => {
      const healthy = makeResource({
        id: 'happy',
        type: 'app-container',
        docker: { containerState: 'running', health: 'healthy' },
      });
      const restarting = makeResource({
        id: 'restarting',
        type: 'app-container',
        docker: { containerState: 'restarting' },
      });
      const dead = makeResource({
        id: 'dead',
        type: 'app-container',
        docker: { containerState: 'dead' },
      });
      const stopped = makeResource({
        id: 'stopped',
        type: 'app-container',
        docker: { containerState: 'exited', exitCode: 0 },
      });
      expect(
        [healthy, restarting, dead, stopped].sort(compareDockerContainers).map((r) => r.id),
      ).toEqual(['dead', 'restarting', 'stopped', 'happy']);
    });

    it('ranks a running container past the restart threshold with the warnings', () => {
      const container = (id: string, docker: Resource['docker']) =>
        makeResource({ id, type: 'app-container', docker });
      const rows = [
        container('happy', { containerState: 'running', restartCount: 2 }),
        container('at-threshold', { containerState: 'running', restartCount: 5 }),
        container('looping', { containerState: 'running', restartCount: 6 }),
        container('unhealthy', { containerState: 'running', health: 'unhealthy', restartCount: 9 }),
        container('stopped', { containerState: 'exited', exitCode: 0, restartCount: 9 }),
      ];
      expect(rows.sort(compareDockerContainers).map((r) => r.id)).toEqual([
        'unhealthy',
        'looping',
        'stopped',
        'at-threshold',
        'happy',
      ]);
    });

    it('orders Swarm services by replica health', () => {
      const ok = makeResource({
        id: 'svc-ok',
        type: 'docker-service',
        docker: { desiredTasks: 2, runningTasks: 2 },
      });
      const partial = makeResource({
        id: 'svc-partial',
        type: 'docker-service',
        docker: { desiredTasks: 2, runningTasks: 1 },
      });
      const down = makeResource({
        id: 'svc-down',
        type: 'docker-service',
        docker: { desiredTasks: 2, runningTasks: 0 },
      });
      expect([ok, partial, down].sort(compareDockerServices).map((r) => r.id)).toEqual([
        'svc-down',
        'svc-partial',
        'svc-ok',
      ]);
    });

    it('orders tasks failed → preparing → running', () => {
      const run = makeResource({
        id: 't-run',
        type: 'docker-task',
        docker: { currentState: 'running' },
      });
      const prep = makeResource({
        id: 't-prep',
        type: 'docker-task',
        docker: { currentState: 'preparing' },
      });
      const fail = makeResource({
        id: 't-fail',
        type: 'docker-task',
        docker: { currentState: 'failed' },
      });
      expect([run, prep, fail].sort(compareDockerTasks).map((r) => r.id)).toEqual([
        't-fail',
        't-prep',
        't-run',
      ]);
    });

    it('orders Swarm nodes by manager reachability and availability', () => {
      const ok = makeResource({
        id: 'n-ok',
        type: 'docker-swarm-node',
        status: 'online',
        docker: { availability: 'active', managerReachability: 'reachable' },
      });
      const drain = makeResource({
        id: 'n-drain',
        type: 'docker-swarm-node',
        status: 'online',
        docker: { availability: 'drain' },
      });
      const down = makeResource({
        id: 'n-mgr-down',
        type: 'docker-swarm-node',
        docker: { nodeRole: 'manager', managerReachability: 'unreachable' },
      });
      expect([ok, drain, down].sort(compareDockerSwarmNodes).map((r) => r.id)).toEqual([
        'n-mgr-down',
        'n-drain',
        'n-ok',
      ]);
    });

    it('emits pre-sorted buckets from buildDockerPageModel', () => {
      const happy = makeResource({
        id: 'c-happy',
        type: 'app-container',
        docker: { containerState: 'running' },
      });
      const dead = makeResource({
        id: 'c-dead',
        type: 'app-container',
        docker: { containerState: 'dead' },
      });
      const svcOk = makeResource({
        id: 'svc-ok',
        type: 'docker-service',
        docker: { desiredTasks: 2, runningTasks: 2 },
      });
      const svcDown = makeResource({
        id: 'svc-down',
        type: 'docker-service',
        docker: { desiredTasks: 2, runningTasks: 0 },
      });
      const model = buildDockerPageModel([happy, dead, svcOk, svcDown]);
      expect(model.containers.map((r) => r.id)).toEqual(['c-dead', 'c-happy']);
      expect(model.services.map((r) => r.id)).toEqual(['svc-down', 'svc-ok']);
    });
  });

  // The Healthy chip counted a container whose own row read "Unhealthy".
  it('counts a running container as healthy only when its dot is green', () => {
    const running = (id: string, docker: Resource['docker']): Resource =>
      makeResource({
        id,
        type: 'app-container',
        status: 'running',
        docker: { containerState: 'running', ...docker },
      });
    const rows = [
      running('plain', {}),
      running('passing', { health: 'healthy' }),
      running('unhealthy', { health: 'unhealthy' }),
      running('starting', { health: 'starting' }),
      running('restarts', { restartCount: 14 }),
    ];
    expect(filterDockerResources(rows, '', 'online').map((r) => r.id)).toEqual([
      'plain',
      'passing',
    ]);
    expect(filterDockerResources(rows, '', 'degraded').map((r) => r.id)).toEqual([
      'unhealthy',
      'starting',
      'restarts',
    ]);
  });

  // The service inside a running container stopped answering its
  // availability check: the Degraded chip counts it, as its row dot says.
  describe('a running container that is not responding', () => {
    const failingCheck = {
      name: 'web:8081',
      enabled: true,
      available: false,
      consecutiveFailures: 2,
      failureThreshold: 2,
      correlationState: 'attached' as const,
    };
    const rows: Resource[] = [
      makeResource({
        id: 'dead-service',
        type: 'app-container',
        status: 'online',
        docker: { containerState: 'running' },
        availabilityChecks: [failingCheck],
      }),
      makeResource({
        id: 'fine',
        type: 'app-container',
        status: 'online',
        docker: { containerState: 'running' },
        availabilityChecks: [{ ...failingCheck, available: true, consecutiveFailures: 0 }],
      }),
      // A check linked to a host says nothing about a container chip.
      makeResource({
        id: 'host-with-check',
        type: 'agent',
        status: 'online',
        availabilityChecks: [failingCheck],
      }),
    ];

    it('is counted under Degraded and not under Healthy', () => {
      expect(filterDockerResources(rows, '', 'degraded').map((r) => r.id)).toEqual([
        'dead-service',
      ]);
      expect(filterDockerResources(rows, '', 'online').map((r) => r.id)).toEqual([
        'fine',
        'host-with-check',
      ]);
      expect(filterDockerResources(rows, '', 'all')).toHaveLength(3);
    });

    it('sorts ahead of healthy containers', () => {
      expect([rows[1], rows[0]].sort(compareDockerContainers).map((r) => r.id)).toEqual([
        'dead-service',
        'fine',
      ]);
    });
  });

  describe('filterDockerResources', () => {
    const rows: Resource[] = [
      makeResource({ id: 'web', type: 'app-container', status: 'online' }),
      makeResource({
        id: 'edge-proxy',
        type: 'app-container',
        status: 'online',
        docker: {
          hostname: 'edge-01',
          image: 'traefik:v3.1',
          runtime: 'docker',
          runtimeVersion: '27.5.1',
          containerState: 'running',
          ports: [{ ip: '0.0.0.0', publicPort: 8080, privatePort: 80, protocol: 'tcp' }],
        },
      }),
      makeResource({
        id: 'svc-payments',
        type: 'docker-service',
        status: 'degraded',
        docker: {
          serviceName: 'payments-worker',
          swarm: { clusterName: 'prod-swarm', nodeRole: 'manager' },
        },
      }),
      makeResource({
        id: 'svc-search',
        type: 'docker-service',
        status: 'warning' as Resource['status'],
        docker: { serviceName: 'search-worker' },
      }),
      makeResource({
        id: 'redis-vol',
        type: 'docker-volume',
        status: 'online',
        docker: { volumeName: 'redis-data', driver: 'local' },
      }),
    ];

    it('matches docker.* fields the shared filter no longer carries', () => {
      expect(filterDockerResources(rows, 'edge-01', 'all').map((r) => r.id)).toEqual([
        'edge-proxy',
      ]);
      expect(filterDockerResources(rows, 'traefik', 'all').map((r) => r.id)).toEqual([
        'edge-proxy',
      ]);
      expect(filterDockerResources(rows, 'payments-worker', 'all').map((r) => r.id)).toEqual([
        'svc-payments',
      ]);
      expect(filterDockerResources(rows, 'prod-swarm', 'all').map((r) => r.id)).toEqual([
        'svc-payments',
      ]);
      expect(filterDockerResources(rows, 'redis-data', 'all').map((r) => r.id)).toEqual([
        'redis-vol',
      ]);
    });

    it('matches composite port tokens like host:public->private/proto', () => {
      expect(filterDockerResources(rows, '0.0.0.0:8080->80/tcp', 'all').map((r) => r.id)).toEqual([
        'edge-proxy',
      ]);
    });

    it('hides rows matching -term exclusions', () => {
      expect(filterDockerResources(rows, '-worker', 'all').map((r) => r.id)).toEqual([
        'web',
        'edge-proxy',
        'redis-vol',
      ]);
      // Exclusions search the same haystack as positive terms (image, swarm
      // cluster, volume name), and combine with a positive needle.
      expect(filterDockerResources(rows, '-traefik -redis', 'all').map((r) => r.id)).toEqual([
        'web',
        'svc-payments',
        'svc-search',
      ]);
      expect(filterDockerResources(rows, 'worker -payments', 'all').map((r) => r.id)).toEqual([
        'svc-search',
      ]);
    });

    it('matches container labels and Swarm stack names', () => {
      const labelled: Resource[] = [
        ...rows,
        makeResource({
          id: 'compose-db',
          type: 'app-container',
          status: 'online',
          docker: {
            containerState: 'running',
            labels: {
              'com.docker.compose.project': 'orion',
              'com.docker.compose.service': 'database',
            },
          },
        }),
        makeResource({
          id: 'svc-stacked',
          type: 'docker-service',
          status: 'online',
          docker: {
            serviceName: 'shop-api',
            stack: 'shopstack',
            labels: { 'com.docker.stack.namespace': 'legacy-stack' },
          },
        }),
        makeResource({
          id: 'podman-web',
          type: 'app-container',
          status: 'online',
          docker: {
            containerState: 'running',
            podman: {
              podName: 'edge-pod',
              podId: 'pod-123',
              infra: false,
              composeProject: 'orion',
              composeService: 'web',
              autoUpdatePolicy: 'registry',
              userNamespace: 'keep-id',
            },
          },
        }),
      ];

      expect(filterDockerResources(labelled, 'orion', 'all').map((r) => r.id)).toEqual([
        'compose-db',
        'podman-web',
      ]);
      expect(filterDockerResources(labelled, 'database', 'all').map((r) => r.id)).toEqual([
        'compose-db',
      ]);
      expect(filterDockerResources(labelled, 'shopstack', 'all').map((r) => r.id)).toEqual([
        'svc-stacked',
      ]);
      expect(dockerServiceStack(labelled.find((resource) => resource.id === 'svc-stacked')!)).toBe(
        'shopstack',
      );
      expect(filterDockerResources(labelled, 'legacy-stack', 'all').map((r) => r.id)).toEqual([
        'svc-stacked',
      ]);
      expect(filterDockerResources(labelled, 'pod:edge-pod', 'all').map((r) => r.id)).toEqual([
        'podman-web',
      ]);
      expect(filterDockerResources(labelled, 'compose:orion', 'all').map((r) => r.id)).toEqual([
        'compose-db',
        'podman-web',
      ]);
      expect(filterDockerResources(labelled, 'keep-id', 'all').map((r) => r.id)).toEqual([
        'podman-web',
      ]);
    });

    it('still combines status and search', () => {
      expect(filterDockerResources(rows, 'payments-worker', 'degraded').map((r) => r.id)).toEqual([
        'svc-payments',
      ]);
      expect(filterDockerResources(rows, 'payments-worker', 'online')).toEqual([]);
    });

    it('returns all rows for empty search and triad filters by status', () => {
      expect(
        filterDockerResources(rows, '', 'all')
          .map((r) => r.id)
          .sort(),
      ).toEqual(['edge-proxy', 'redis-vol', 'svc-payments', 'svc-search', 'web'].sort());
      expect(
        filterDockerResources(rows, '', 'degraded')
          .map((r) => r.id)
          .sort(),
      ).toEqual(['svc-payments', 'svc-search'].sort());
    });
  });

  describe('mapDockerIncidentSeverity', () => {
    it('buckets severity strings into critical / warning / info', () => {
      expect(mapDockerIncidentSeverity('critical')).toBe('critical');
      expect(mapDockerIncidentSeverity('FATAL')).toBe('critical');
      expect(mapDockerIncidentSeverity('error')).toBe('critical');
      expect(mapDockerIncidentSeverity('warning')).toBe('warning');
      expect(mapDockerIncidentSeverity('degraded')).toBe('warning');
      expect(mapDockerIncidentSeverity('info')).toBe('info');
      expect(mapDockerIncidentSeverity(undefined)).toBe('info');
      expect(mapDockerIncidentSeverity('whatever')).toBe('info');
    });
  });

  describe('buildDockerIncidentRows', () => {
    it('emits one row per ResourceIncident and rolls up severity sort order', () => {
      const rows = buildDockerIncidentRows([
        makeResource({
          id: 'host-edge',
          type: 'agent',
          name: 'edge-01',
          docker: { hostname: 'edge-01' },
          incidents: [
            { code: 'docker_host_down', severity: 'critical', summary: 'Engine unreachable' },
            { code: 'docker_image_update', severity: 'info', summary: 'Image update available' },
          ],
        }),
        makeResource({
          id: 'ctr-payments',
          type: 'app-container',
          name: 'payments-worker',
          docker: { hostname: 'edge-01' },
          incidents: [
            {
              code: 'docker_container_restarting',
              severity: 'warning',
              summary: 'Restarted 7 times in 5m',
            },
          ],
        }),
      ]);

      expect(rows.map((r) => ({ id: r.id, severity: r.severityBucket }))).toEqual([
        { id: 'host-edge:incident:docker_host_down:0', severity: 'critical' },
        { id: 'ctr-payments:incident:docker_container_restarting:0', severity: 'warning' },
        { id: 'host-edge:incident:docker_image_update:1', severity: 'info' },
      ]);
      expect(rows[0].summary).toBe('Engine unreachable');
      expect(rows[0].source).toBe('docker');
    });

    it('falls back to a rollup row when only incidentCount / incidentSummary are present', () => {
      const rows = buildDockerIncidentRows([
        makeResource({
          id: 'host-stale',
          type: 'agent',
          name: 'stale-01',
          incidentCount: 2,
          incidentSeverity: 'warning',
          incidentSummary: 'Two alerts firing',
          incidentLabel: 'Docker Alerts',
        }),
      ]);
      expect(rows).toHaveLength(1);
      expect(rows[0].id).toBe('host-stale:incident:rollup');
      expect(rows[0].severityBucket).toBe('warning');
      expect(rows[0].summary).toBe('Two alerts firing');
    });

    it('skips resources with no incident signal', () => {
      expect(
        buildDockerIncidentRows([makeResource({ id: 'clean', type: 'app-container' })]),
      ).toEqual([]);
    });

    it('surfaces incidents on the page model output', () => {
      const model = buildDockerPageModel([
        makeResource({
          id: 'host-edge',
          type: 'agent',
          incidents: [{ code: 'docker_host_down', severity: 'critical', summary: 'down' }],
        }),
        makeResource({ id: 'clean', type: 'app-container' }),
      ]);
      expect(model.incidents.map((r) => r.resourceId)).toEqual(['host-edge']);
    });
  });

  describe('filterDockerIncidents', () => {
    const incidents = buildDockerIncidentRows([
      makeResource({
        id: 'host-edge',
        type: 'agent',
        name: 'edge-01',
        docker: { hostname: 'edge-01' },
        incidents: [{ code: 'docker_host_down', severity: 'critical', summary: 'Engine down' }],
      }),
      makeResource({
        id: 'ctr-payments',
        type: 'app-container',
        name: 'payments-worker',
        docker: { hostname: 'edge-01' },
        incidents: [
          { code: 'docker_container_restarting', severity: 'warning', summary: 'Restart loop' },
        ],
      }),
    ]);

    it('filters by severity bucket', () => {
      expect(filterDockerIncidents(incidents, '', 'critical').map((r) => r.resourceId)).toEqual([
        'host-edge',
      ]);
      expect(filterDockerIncidents(incidents, '', 'warning').map((r) => r.resourceId)).toEqual([
        'ctr-payments',
      ]);
    });

    it('matches resource name, code, summary, and host', () => {
      expect(filterDockerIncidents(incidents, 'payments', 'all').map((r) => r.resourceId)).toEqual([
        'ctr-payments',
      ]);
      expect(filterDockerIncidents(incidents, 'host_down', 'all').map((r) => r.resourceId)).toEqual(
        ['host-edge'],
      );
      expect(
        filterDockerIncidents(incidents, 'engine down', 'all').map((r) => r.resourceId),
      ).toEqual(['host-edge']);
      expect(filterDockerIncidents(incidents, 'edge-01', 'all').length).toBe(2);
    });
  });
});

describe('dockerContainerPortsCompactSummary', () => {
  it('drops the all-interfaces address and folds the IPv4 and IPv6 pair', () => {
    const resource = makeResource({
      id: 'c-ports',
      type: 'app-container',
      docker: {
        ports: [
          { ip: '0.0.0.0', publicPort: 23210, privatePort: 8080, protocol: 'tcp' },
          { ip: '::', publicPort: 23210, privatePort: 8080, protocol: 'tcp' },
          { ip: '127.0.0.1', publicPort: 5432, privatePort: 5432, protocol: 'tcp' },
          { privatePort: 9000, protocol: 'udp' },
        ],
      },
    });
    expect(dockerContainerPortsCompactSummary(resource)).toBe(
      '23210->8080/tcp, 127.0.0.1:5432->5432/tcp, 9000/udp',
    );
  });

  it('reads a dash when nothing is published or exposed', () => {
    expect(
      dockerContainerPortsCompactSummary(
        makeResource({ id: 'c-none', type: 'app-container', docker: {} }),
      ),
    ).toBe('—');
  });
});

describe('container status without a reported container state', () => {
  // The row dot, the State words and the drawer header all read this verdict,
  // so a degraded or lost container must not fall back to a neutral grey.
  it('reads the unified status as other resources do', () => {
    const container = (status: string, containerState?: string) =>
      mapDockerContainerStatus(
        makeResource({
          id: `c-${status}-${containerState ?? 'none'}`,
          type: 'app-container',
          status: status as Resource['status'],
          docker: containerState === undefined ? {} : { containerState },
        }),
      );
    expect(container('degraded')).toEqual({ variant: 'warning', label: 'Degraded' });
    expect(container('offline')).toEqual({ variant: 'danger', label: 'Offline' });
    expect(container('unknown')).toEqual({ variant: 'muted', label: 'Unknown' });
    // A reported state still wins, so a cleanly exited container on a lost host stays muted.
    expect(container('offline', 'exited')).toEqual({ variant: 'muted', label: 'Exited' });
  });
});

describe('Docker stale-reading detection and Swarm / Compose freshness', () => {
  it('reads staleness from health telemetry_stale and sourceStatus, including error detail', () => {
    expect(getDockerStaleNotice(makeResource({ id: 'fresh', type: 'docker-service' }))).toBeNull();

    const aged = getDockerStaleNotice(
      makeResource({
        id: 'aged',
        type: 'docker-service',
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '18m' }] },
      }),
    );
    expect(aged).toEqual({
      kind: 'stale',
      label: 'Stale data',
      age: '18m',
      detail: 'No Docker report for 18m — showing the last values received.',
    });

    const sourceError = getDockerStaleNotice(
      makeResource({
        id: 'errored',
        type: 'docker-service',
        sourceStatus: {
          docker: {
            status: 'error',
            lastSeen: '2026-11-27T10:00:00Z',
            error: 'daemon socket timeout',
          },
        },
      }),
    );
    expect(sourceError).toEqual({
      kind: 'collection-error',
      label: 'Collection error',
      age: null,
      detail:
        'Docker collection error — showing the last report received. Last error: daemon socket timeout',
      lastReadingMs: Date.parse('2026-11-27T10:00:00Z'),
      isErrorOnly: true,
      sourceError: 'daemon socket timeout',
    });

    // Explicit collection errors stay Collection error even once backend health
    // also marks telemetry_stale, without inventing an age from unrelated health staleness.
    const erroredAndHealthStale = getDockerStaleNotice(
      makeResource({
        id: 'errored-stale',
        type: 'docker-service',
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '45m' }] },
        sourceStatus: {
          docker: {
            status: 'failed',
            lastSeen: '0001-01-01T00:00:00Z',
            error: 'permission denied',
          },
        },
      }),
    );
    expect(erroredAndHealthStale).toEqual({
      kind: 'collection-error',
      label: 'Collection error',
      age: null,
      detail:
        'Docker collection error — showing the last report received. Last error: permission denied',
      sourceError: 'permission denied',
    });

    const platformFallback = getDockerStaleNotice(
      makeResource({
        id: 'legacy-fixture',
        type: 'docker-task',
        platformData: {
          sourceStatus: { docker: { status: 'stale', lastSeen: '2026-11-27T10:00:00Z' } },
        },
      }),
    );
    expect(platformFallback?.label).toBe('Stale data');
  });

  it('surfaces stale healthy Swarm services, tasks, and nodes as warning while preserving worse verdicts', () => {
    const staleSource = {
      docker: { status: 'stale', lastSeen: '2026-11-27T10:00:00Z' },
    };

    expect(
      mapDockerServiceStatus(
        makeResource({
          id: 'svc-stale-ok',
          type: 'docker-service',
          sourceStatus: staleSource,
          docker: { desiredTasks: 3, runningTasks: 3 },
        }),
      ),
    ).toEqual({ variant: 'warning', label: 'Stale data' });
    expect(
      mapDockerServiceStatus(
        makeResource({
          id: 'svc-stale-down',
          type: 'docker-service',
          sourceStatus: staleSource,
          docker: { desiredTasks: 3, runningTasks: 0 },
        }),
      ),
    ).toEqual({ variant: 'danger', label: '0 / 3 running' });
    expect(
      mapDockerServiceStatus(
        makeResource({
          id: 'svc-stale-rollback',
          type: 'docker-service',
          sourceStatus: staleSource,
          docker: {
            desiredTasks: 3,
            runningTasks: 3,
            serviceUpdate: { state: 'rollback_started' },
          },
        }),
      ),
    ).toEqual({ variant: 'warning', label: 'Rolling back' });

    const staleRunningTask = makeResource({
      id: 'task-stale-run',
      type: 'docker-task',
      sourceStatus: staleSource,
      docker: { currentState: 'running', desiredState: 'running' },
    });
    expect(mapDockerTaskStatus(staleRunningTask)).toEqual({
      variant: 'warning',
      label: 'Stale data',
    });
    expect(mapDockerTaskReportedStatus(staleRunningTask)).toEqual({
      variant: 'success',
      label: 'Running',
    });
    expect(
      mapDockerTaskStatus(
        makeResource({
          id: 'task-stale-fail',
          type: 'docker-task',
          sourceStatus: staleSource,
          docker: { currentState: 'failed' },
        }),
      ),
    ).toEqual({ variant: 'danger', label: 'Failed' });

    expect(
      mapDockerSwarmNodeStatus(
        makeResource({
          id: 'node-stale-leader',
          type: 'docker-swarm-node',
          status: 'online',
          sourceStatus: staleSource,
          docker: { availability: 'active', leader: true },
        }),
      ),
    ).toEqual({ variant: 'warning', label: 'Stale data' });
    expect(
      mapDockerSwarmNodeStatus(
        makeResource({
          id: 'node-stale-unreachable',
          type: 'docker-swarm-node',
          sourceStatus: staleSource,
          docker: { nodeRole: 'manager', managerReachability: 'unreachable' },
        }),
      ),
    ).toEqual({ variant: 'danger', label: 'Manager unreachable' });
  });

  it('moves stale online Docker resources into the Degraded filter and matches stale search', () => {
    const staleService = makeResource({
      id: 'svc-stale',
      type: 'docker-service',
      name: 'payments-api',
      status: 'online',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '14m' }] },
      docker: { desiredTasks: 2, runningTasks: 2 },
    });
    const freshService = makeResource({
      id: 'svc-fresh',
      type: 'docker-service',
      name: 'edge-proxy',
      status: 'online',
      docker: { desiredTasks: 2, runningTasks: 2 },
    });

    expect(
      filterDockerResources([staleService, freshService], '', 'online').map((r) => r.id),
    ).toEqual(['svc-fresh']);
    expect(
      filterDockerResources([staleService, freshService], '', 'degraded').map((r) => r.id),
    ).toEqual(['svc-stale']);
    expect(
      filterDockerResources([staleService, freshService], 'stale', 'all').map((r) => r.id),
    ).toEqual(['svc-stale']);
  });

  it('detects Compose application staleness from either the runtime host or its containers', () => {
    const staleHost = makeResource({
      id: 'host-1',
      type: 'agent',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '22m' }] },
      docker: { hostSourceId: 'host-1', hostname: 'ops-01' },
    });
    const freshContainer = makeResource({
      id: 'c-1',
      type: 'app-container',
      docker: {
        hostSourceId: 'host-1',
        hostname: 'ops-01',
        labels: { 'com.docker.compose.project': 'billing' },
      },
    });
    const [appFromStaleHost] = buildDockerComposeApplications([staleHost], [freshContainer]);
    expect(getDockerComposeApplicationStaleness(appFromStaleHost)?.age).toBe('22m');

    const staleContainer = makeResource({
      id: 'c-2',
      type: 'app-container',
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-11-27T10:00:00Z' } },
      docker: {
        hostSourceId: 'host-2',
        hostname: 'ops-02',
        labels: { 'com.docker.compose.project': 'metrics' },
      },
    });
    const [appFromStaleContainer] = buildDockerComposeApplications([], [staleContainer]);
    expect(getDockerComposeApplicationStaleness(appFromStaleContainer)?.label).toBe('Stale data');
  });

  it('applies Docker source freshness to attached network containers while preserving worse failure states', () => {
    const network = makeResource({
      id: 'net-1',
      type: 'docker-network',
      name: 'app-net',
      docker: { hostname: 'edge-01', hostSourceId: 'host-1' },
    });
    const staleRunning = makeResource({
      id: 'c-stale-ok',
      type: 'app-container',
      name: 'web',
      status: 'running',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '15m' }] },
      docker: {
        hostname: 'edge-01',
        hostSourceId: 'host-1',
        containerState: 'running',
        health: 'healthy',
        networks: [{ name: 'app-net', ipv4: '10.10.0.2' }],
      },
    });
    const staleUnhealthy = makeResource({
      id: 'c-stale-bad',
      type: 'app-container',
      name: 'worker',
      status: 'running',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '15m' }] },
      docker: {
        hostname: 'edge-01',
        hostSourceId: 'host-1',
        containerState: 'running',
        health: 'unhealthy',
        networks: [{ name: 'app-net', ipv4: '10.10.0.3' }],
      },
    });

    const rows = buildDockerNetworkAttachmentRows(network, [network, staleRunning, staleUnhealthy]);
    const byId = new Map(rows.map((row) => [row.resource.id, row]));
    expect(byId.get('c-stale-ok')?.status).toEqual({ variant: 'warning', label: 'Stale data' });
    expect(byId.get('c-stale-ok')?.searchText).toContain('stale data');
    expect(byId.get('c-stale-ok')?.searchText).toContain('15m');
    expect(byId.get('c-stale-bad')?.status).toEqual({ variant: 'danger', label: 'Unhealthy' });
  });

  it('reads only the impaired Docker/agent source timestamp and deduplicates stale Compose hosts longest silence first', () => {
    const hybridHost = makeResource({
      id: 'host-eu',
      type: 'agent',
      name: 'docker-eu-01',
      sourceStatus: {
        docker: { status: 'stale', lastSeen: '2026-12-05T08:00:00Z' },
        agent: { status: 'online', lastSeen: '2026-12-05T11:59:55Z' },
      },
    });
    expect(getDockerResourceLastReadingMs(hybridHost)).toBe(Date.parse('2026-12-05T08:00:00Z'));

    const agentImpairedHost = makeResource({
      id: 'host-us',
      type: 'agent',
      name: 'docker-us-01',
      sourceStatus: {
        docker: { status: 'online', lastSeen: '2026-12-05T11:59:50Z' },
        agent: { status: 'stale', lastSeen: '2026-12-05T10:00:00Z' },
      },
    });
    expect(getDockerResourceLastReadingMs(agentImpairedHost)).toBe(
      Date.parse('2026-12-05T10:00:00Z'),
    );

    const zeroTimeHost = makeResource({
      id: 'host-dr',
      type: 'agent',
      name: 'docker-dr-01',
      displayName: 'docker-dr-01',
      sourceStatus: { docker: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '22m' }] },
    });
    expect(getDockerResourceLastReadingMs(zeroTimeHost)).toBeNull();

    const summary = summarizeStaleDockerApplicationHosts([
      {
        app: { hostId: 'host-us', host: agentImpairedHost, containers: [] },
        hostLabel: 'docker-us-01',
        staleness: getDockerStaleNotice(agentImpairedHost),
      },
      {
        app: { hostId: 'host-us', host: agentImpairedHost, containers: [] },
        hostLabel: 'docker-us-01',
        staleness: getDockerStaleNotice(agentImpairedHost),
      },
      {
        app: { hostId: 'host-dr', host: zeroTimeHost, containers: [] },
        hostLabel: '—',
        staleness: getDockerStaleNotice(zeroTimeHost),
      },
      {
        app: { hostId: 'host-eu', host: hybridHost, containers: [] },
        hostLabel: 'docker-eu-01',
        staleness: getDockerStaleNotice(hybridHost),
      },
    ]);

    expect(summary).toEqual([
      {
        id: 'host-eu',
        name: 'docker-eu-01',
        lastReadingMs: Date.parse('2026-12-05T08:00:00Z'),
        reportedAge: null,
      },
      {
        id: 'host-us',
        name: 'docker-us-01',
        lastReadingMs: Date.parse('2026-12-05T10:00:00Z'),
        reportedAge: null,
      },
      {
        id: 'host-dr',
        name: 'docker-dr-01',
        lastReadingMs: null,
        reportedAge: '22m',
      },
    ]);
  });

  it('resolves live silence ages from impaired Docker/agent lastSeen, guards Go zero-time, and merges Compose app staleness', () => {
    const now = Date.parse('2026-12-06T12:00:00.000Z');
    const ago = (minutes: number) => new Date(now - minutes * 60_000).toISOString();

    expect(resolveDockerStaleAge(Date.parse(ago(25)), '12m', now)).toBe('25m');
    expect(resolveDockerStaleAge(Date.parse(ago(5)), '12m', now)).toBe('12m');
    expect(resolveDockerStaleAge(Date.parse('0001-01-01T00:00:00Z'), null, now)).toBeNull();
    expect(resolveDockerStaleAge(Date.parse('0001-01-01T00:00:00Z'), '18m', now)).toBe('18m');

    const staleWithFreshAgent = makeResource({
      id: 'img-live-age',
      type: 'docker-image',
      sourceStatus: {
        docker: { status: 'stale', lastSeen: ago(25) },
        agent: { status: 'online', lastSeen: ago(0.1) },
      },
    });
    const baseNotice = getDockerStaleNotice(staleWithFreshAgent)!;
    expect(baseNotice.lastReadingMs).toBe(Date.parse(ago(25)));
    expect(resolveDockerStaleNoticeAt(baseNotice, now)).toEqual({
      kind: 'stale',
      label: 'Stale data',
      cueLabel: 'Stale data · 25m',
      age: '25m',
      detail: 'No Docker report for 25m — showing the last values received.',
    });
    expect(resolveDockerStaleNoticeAt(baseNotice, now + 60_000)).toEqual({
      kind: 'stale',
      label: 'Stale data',
      cueLabel: 'Stale data · 26m',
      age: '26m',
      detail: 'No Docker report for 26m — showing the last values received.',
    });

    const erroredWithTimestamp = makeResource({
      id: 'svc-err-ts',
      type: 'docker-service',
      sourceStatus: {
        docker: { status: 'error', lastSeen: ago(18), error: 'socket refused' },
      },
    });
    const errNotice = getDockerStaleNotice(erroredWithTimestamp, now)!;
    expect(errNotice.kind).toBe('collection-error');
    expect(errNotice.label).toBe('Collection error');
    expect(errNotice.age).toBe('18m');
    expect(errNotice.detail).toBe(
      'Docker collection error (last report 18m ago) — showing the last report received. Last error: socket refused',
    );
    expect(resolveDockerStaleNoticeAt(errNotice, now + 60_000)).toEqual({
      kind: 'collection-error',
      label: 'Collection error',
      cueLabel: 'Collection error · 19m',
      age: '19m',
      detail:
        'Docker collection error (last report 19m ago) — showing the last report received. Last error: socket refused',
    });

    const zeroTimeHost = makeResource({
      id: 'host-zero',
      type: 'agent',
      sourceStatus: { docker: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
      docker: { hostSourceId: 'host-zero', hostname: 'zero-01' },
    });
    expect(getDockerStaleNotice(zeroTimeHost, now)).toEqual({
      kind: 'stale',
      label: 'Stale data',
      age: null,
      detail: 'Showing the last Docker report — no fresh update received recently.',
    });

    const newerContainer = makeResource({
      id: 'c-newer',
      type: 'app-container',
      sourceStatus: { docker: { status: 'stale', lastSeen: ago(10) } },
      docker: {
        hostSourceId: 'host-zero',
        hostname: 'zero-01',
        labels: { 'com.docker.compose.project': 'merged-app' },
      },
    });
    const olderContainer = makeResource({
      id: 'c-older',
      type: 'app-container',
      sourceStatus: {
        docker: { status: 'stale', lastSeen: ago(45), error: 'daemon timed out' },
      },
      docker: {
        hostSourceId: 'host-zero',
        hostname: 'zero-01',
        labels: { 'com.docker.compose.project': 'merged-app' },
      },
    });
    const [mergedApp] = buildDockerComposeApplications(
      [zeroTimeHost],
      [newerContainer, olderContainer],
    );
    const mergedNotice = getDockerComposeApplicationStaleness(mergedApp, now)!;
    expect(mergedNotice.lastReadingMs).toBe(Date.parse(ago(45)));
    expect(mergedNotice.age).toBe('45m');
    expect(mergedNotice.detail).toBe(
      'No Docker report for 45m — showing the last values received. Last error: daemon timed out',
    );
  });

  it('keeps collection-error Compose host summaries on Docker timestamps without unrelated health staleness ages', () => {
    const now = Date.parse('2026-12-12T20:00:00.000Z');
    const ago = (minutes: number) => new Date(now - minutes * 60_000).toISOString();

    const failHost = makeResource({
      id: 'docker:host-fail',
      type: 'docker-host',
      name: 'docker-fail',
      sourceStatus: {
        docker: { status: 'error', error: 'permission denied', lastSeen: ago(18) },
        agent: { status: 'online', lastSeen: ago(0.2) },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '55m' }] },
      docker: { hostSourceId: 'host-fail', hostname: 'docker-fail' },
    });
    const failContainer = makeResource({
      id: 'ctr:payments-api',
      type: 'app-container',
      sourceStatus: failHost.sourceStatus,
      health: failHost.health,
      docker: {
        hostSourceId: 'host-fail',
        hostname: 'docker-fail',
        labels: { 'com.docker.compose.project': 'payments-stack' },
      },
    });
    const authHost = makeResource({
      id: 'docker:host-auth',
      type: 'docker-host',
      name: 'docker-auth',
      sourceStatus: {
        docker: { status: 'unauthorized', lastSeen: '0001-01-01T00:00:00Z' },
        agent: { status: 'stale', lastSeen: ago(120) },
      },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '2h' }] },
      docker: { hostSourceId: 'host-auth', hostname: 'docker-auth' },
    });
    const authContainer = makeResource({
      id: 'ctr:auth-proxy',
      type: 'app-container',
      sourceStatus: authHost.sourceStatus,
      health: authHost.health,
      docker: {
        hostSourceId: 'host-auth',
        hostname: 'docker-auth',
        labels: { 'com.docker.compose.project': 'auth-stack' },
      },
    });

    const apps = buildDockerComposeApplications(
      [failHost, authHost],
      [failContainer, authContainer],
    );
    const entries = apps.map((app) => ({
      app,
      hostLabel: app.host?.name ?? app.hostId,
      staleness: getDockerComposeApplicationStaleness(app),
    }));

    expect(summarizeStaleDockerApplicationHosts(entries)).toEqual([
      {
        id: 'host-auth',
        name: 'docker-auth',
        lastReadingMs: null,
        reportedAge: null,
      },
      {
        id: 'host-fail',
        name: 'docker-fail',
        lastReadingMs: Date.parse(ago(18)),
        reportedAge: null,
      },
    ]);
  });
});
