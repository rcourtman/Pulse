import { describe, expect, it, vi } from 'vitest';
import type { WorkloadGuest, WorkloadType } from '@/types/workloads';
import {
  computeWorkloadIOEmphasis,
  computeWorkloadStats,
  createWorkloadSortComparator,
  filterWorkloads,
  getDiskUsagePercent,
  getWorkloadGroupKey,
  getWorkloadGroupLabel,
  groupWorkloads,
  selectVisibleWorkloadInventory,
} from '@/components/Workloads/workloadSelectors';
import { workloadNodeScopeId } from '@/components/Workloads/workloadTopology';

const makeGuest = (i: number, overrides?: Partial<WorkloadGuest>): WorkloadGuest => ({
  id: `guest-${i}`,
  vmid: 100 + i,
  name: `workload-${i}`,
  node: `node-${i % 5}`,
  instance: `cluster-${i % 3}`,
  status: i % 7 === 0 ? 'stopped' : 'running',
  type: i % 4 === 0 ? 'lxc' : i % 3 === 0 ? 'app-container' : 'vm',
  cpu: (i % 100) / 100,
  cpus: 2,
  memory: { total: 4096, used: ((i % 80) / 100) * 4096, free: 0, usage: (i % 80) / 100 },
  disk: { total: 102400, used: ((i % 60) / 100) * 102400, free: 0, usage: (i % 60) / 100 },
  networkIn: i * 100,
  networkOut: i * 50,
  diskRead: i * 10,
  diskWrite: i * 5,
  uptime: i * 3600,
  template: false,
  lastBackup: 0,
  tags: [],
  lock: '',
  lastSeen: new Date().toISOString(),
  workloadType: (i % 4 === 0 ? 'lxc' : i % 3 === 0 ? 'app-container' : 'vm') as any,
  ...overrides,
});

describe('workloadSelectors', () => {
  describe('filterWorkloads', () => {
    it('returns input when no filters are active', () => {
      const guests = [makeGuest(1), makeGuest(2), makeGuest(3)];
      const result = filterWorkloads({
        guests,
        viewMode: 'all',
        statusMode: 'all',
        searchTerm: '',
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      });

      expect(result).toBe(guests);
    });

    it('finds guests by address, tag and the node heading they are listed under', () => {
      const web = makeGuest(1, {
        ipAddresses: ['192.0.2.10', '2001:db8::5'],
        tags: ['prod'],
        node: 'pve1',
      });
      const other = makeGuest(2, { tags: 'lab;web', node: 'pve2' });
      const search = (searchTerm: string) =>
        filterWorkloads({
          guests: [web, other],
          viewMode: 'all',
          statusMode: 'all',
          searchTerm,
          selectedNode: null,
          selectedHostHint: null,
          selectedKubernetesContext: null,
          nodeLabel: (guest) => (guest.node === 'pve1' ? 'West Production A' : undefined),
        }).map((guest) => guest.id);
      expect(search('192.0.2.10')).toEqual([web.id]);
      expect(search('2001:db8::5')).toEqual([web.id]);
      expect(search('2001:db8')).toEqual([web.id]);
      expect(search('-2001:db8')).toEqual([other.id]);
      // A bare number means an ID or a name, not part of an address.
      expect(search('192')).toEqual([]);
      expect(search('-192')).toHaveLength(2);
      expect(search('prod')).toEqual([web.id]);
      expect(search('lab')).toEqual([other.id]);
      expect(search('west production a')).toEqual([web.id]);
      expect(search('-prod')).toEqual([other.id]);
    });

    it('keeps Proxmox guests visible under the proxmox-all aggregate platform filter', () => {
      const pveGuest = makeGuest(1, {
        type: 'vm',
        workloadType: 'vm' as any,
        platformType: 'proxmox-pve',
        platformScopes: ['proxmox-pve'],
      });
      const dockerGuest = makeGuest(2, {
        type: 'app-container',
        workloadType: 'app-container' as any,
        platformType: 'docker',
        platformScopes: ['docker'],
      });

      const result = filterWorkloads({
        guests: [pveGuest, dockerGuest],
        viewMode: 'all',
        statusMode: 'all',
        searchTerm: '',
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
        selectedPlatform: 'proxmox-all',
      });

      expect(result).toEqual([pveGuest]);
    });

    it('filters by view mode and status mode semantics', () => {
      const guests = [
        makeGuest(1, { status: 'running', type: 'vm', workloadType: 'vm' }),
        makeGuest(2, { status: 'warning', type: 'vm', workloadType: 'vm' }),
        makeGuest(3, { status: 'migrating', type: 'vm', workloadType: 'vm' }),
        makeGuest(4, { status: 'offline', type: 'vm', workloadType: 'vm' }),
        makeGuest(5, { status: 'running', type: 'app-container', workloadType: 'app-container' }),
      ];

      const vmOnly = filterWorkloads({
        guests,
        viewMode: 'vm',
        statusMode: 'all',
        searchTerm: '',
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      });
      expect(vmOnly).toHaveLength(4);

      const degraded = filterWorkloads({
        guests,
        viewMode: 'vm',
        statusMode: 'degraded',
        searchTerm: '',
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      });
      expect(degraded.map((g) => g.status)).toEqual(['warning', 'migrating']);

      const stopped = filterWorkloads({
        guests,
        viewMode: 'vm',
        statusMode: 'stopped',
        searchTerm: '',
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      });
      expect(stopped.map((g) => g.status)).toEqual(['offline']);
    });

    it('lets canonical resource health override stale runtime power for status filters', () => {
      const guests = [
        makeGuest(1, { status: 'stopped', resourceStatus: 'warning' }),
        makeGuest(2, { status: 'running', resourceStatus: 'offline' }),
        makeGuest(3, { status: 'running', resourceStatus: 'online' }),
      ];

      const filterByStatus = (statusMode: 'running' | 'degraded' | 'stopped') =>
        filterWorkloads({
          guests,
          viewMode: 'all',
          statusMode,
          searchTerm: '',
          selectedNode: null,
          selectedHostHint: null,
          selectedKubernetesContext: null,
        }).map((guest) => guest.id);

      expect(filterByStatus('running')).toEqual([guests[2].id]);
      expect(filterByStatus('degraded')).toEqual([guests[0].id]);
      expect(filterByStatus('stopped')).toEqual([guests[1].id]);
      expect(computeWorkloadStats(guests)).toEqual({
        total: 3,
        running: 1,
        degraded: 1,
        stopped: 1,
        vms: 2,
        containers: 0,
        appContainers: 1,
        pods: 0,
      });
    });

    it('buckets a running guest whose attached availability probe has failed as degraded', () => {
      const failedAttachedProbe = {
        enabled: true,
        available: false,
        correlationState: 'attached' as const,
        consecutiveFailures: 3,
        failureThreshold: 2,
      };

      const guests = [
        makeGuest(1, { status: 'running', availability: failedAttachedProbe }),
        makeGuest(2, { status: 'running' }),
      ];

      const filterByStatus = (statusMode: 'running' | 'degraded' | 'stopped') =>
        filterWorkloads({
          guests,
          viewMode: 'all',
          statusMode,
          searchTerm: '',
          selectedNode: null,
          selectedHostHint: null,
          selectedKubernetesContext: null,
        }).map((guest) => guest.id);

      expect(filterByStatus('degraded')).toEqual([guests[0].id]);
      expect(filterByStatus('running')).toEqual([guests[1].id]);
      expect(computeWorkloadStats(guests).degraded).toBe(1);
    });

    it('counts a running guest with an open alert as needing attention, not a stopped one', () => {
      const guests = [
        makeGuest(1, { status: 'running', hasOpenAlert: true }),
        makeGuest(2, { status: 'running' }),
        makeGuest(3, { status: 'stopped', hasOpenAlert: true }),
      ];

      const filterByStatus = (statusMode: 'running' | 'degraded' | 'stopped') =>
        filterWorkloads({
          guests,
          viewMode: 'all',
          statusMode,
          searchTerm: '',
          selectedNode: null,
          selectedHostHint: null,
          selectedKubernetesContext: null,
        }).map((guest) => guest.id);

      // A powered-off alert on a stopped guest keeps it under Stopped; the
      // Attention chip is for running guests that need a look.
      expect(filterByStatus('degraded')).toEqual([guests[0].id]);
      expect(filterByStatus('running')).toEqual([guests[1].id]);
      expect(filterByStatus('stopped')).toEqual([guests[2].id]);
      expect(computeWorkloadStats(guests)).toMatchObject({ running: 1, degraded: 1, stopped: 1 });
    });

    it('ignores availability probes that are not proven to describe the guest', () => {
      const failing = {
        enabled: true,
        available: false,
        consecutiveFailures: 9,
        failureThreshold: 2,
      };

      const guests = [
        // Not correlated to this guest, so it says nothing about the guest.
        makeGuest(1, {
          status: 'running',
          availability: { ...failing, correlationState: 'standalone' as const },
        }),
        // Correlated but still inside the threshold the poller uses before it
        // raises an incident, so the bucket must not run ahead of the alert.
        makeGuest(2, {
          status: 'running',
          availability: {
            ...failing,
            correlationState: 'attached' as const,
            consecutiveFailures: 1,
          },
        }),
        // Disabled checks are not evidence of anything.
        makeGuest(3, {
          status: 'running',
          availability: { ...failing, correlationState: 'attached' as const, enabled: false },
        }),
        // Responding normally.
        makeGuest(4, {
          status: 'running',
          availability: { enabled: true, available: true, correlationState: 'attached' as const },
        }),
      ];

      expect(computeWorkloadStats(guests).degraded).toBe(0);
      expect(computeWorkloadStats(guests).running).toBe(4);
    });

    it('keeps a stopped guest stopped even when its probe cannot reach it', () => {
      const guests = [
        makeGuest(1, {
          status: 'stopped',
          availability: {
            enabled: true,
            available: false,
            correlationState: 'attached' as const,
            consecutiveFailures: 5,
            failureThreshold: 2,
          },
        }),
      ];

      expect(computeWorkloadStats(guests).stopped).toBe(1);
      expect(computeWorkloadStats(guests).degraded).toBe(0);
    });

    it('degrades when any one of several projected checks has failed', () => {
      const guests = [
        makeGuest(1, {
          status: 'running',
          availability: {
            enabled: true,
            available: true,
            correlationState: 'attached' as const,
          },
          availabilityChecks: [
            { enabled: true, available: true, correlationState: 'attached' as const },
            {
              enabled: true,
              available: false,
              correlationState: 'attached' as const,
              consecutiveFailures: 4,
              failureThreshold: 2,
            },
          ],
        }),
      ];

      expect(computeWorkloadStats(guests).degraded).toBe(1);
    });

    it('applies text and metric search filters, and supports combined filtering', () => {
      const guests = [
        makeGuest(1, { name: 'alpha-api', vmid: 201, cpu: 0.8, node: 'node-a', status: 'running' }),
        makeGuest(2, {
          name: 'beta-worker',
          vmid: 202,
          cpu: 0.25,
          node: 'node-b',
          status: 'running',
        }),
        makeGuest(3, { name: 'gamma-db', vmid: 303, cpu: 0.9, node: 'node-c', status: 'stopped' }),
      ];

      const textOnly = filterWorkloads({
        guests,
        viewMode: 'all',
        statusMode: 'all',
        searchTerm: 'alpha',
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      });
      expect(textOnly.map((g) => g.name)).toEqual(['alpha-api']);

      const metricOnly = filterWorkloads({
        guests,
        viewMode: 'all',
        statusMode: 'all',
        searchTerm: 'cpu>70',
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      });
      expect(metricOnly.map((g) => g.name)).toEqual(['alpha-api', 'gamma-db']);

      const combined = filterWorkloads({
        guests,
        viewMode: 'all',
        statusMode: 'running',
        searchTerm: 'cpu>70, alpha',
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      });
      expect(combined.map((g) => g.name)).toEqual(['alpha-api']);
    });

    describe('search syntax', () => {
      const currentMemory = (usage: number): WorkloadGuest['memory'] => ({
        total: 100,
        used: usage,
        free: 100 - usage,
        usage,
        observation: {
          state: 'current',
          source: 'status-mem',
          observedAt: '2026-10-08T00:00:00Z',
        },
      });
      const guests = [
        makeGuest(1, {
          name: 'cache',
          cpu: 0.8,
          image: 'docker.io/library/redis:7',
          tags: ['prod'],
          status: 'running',
          networkIn: 5000,
          diskRead: 0,
          memory: currentMemory(90),
        }),
        makeGuest(2, {
          name: 'web',
          cpu: 0.2,
          image: 'docker.io/library/nginx:1',
          tags: ['test'],
          status: 'stopped',
          networkIn: 0,
          diskRead: 5000,
          memory: currentMemory(10),
        }),
      ];
      const search = (searchTerm: string) =>
        filterWorkloads({
          guests,
          viewMode: 'all',
          statusMode: 'all',
          searchTerm,
          selectedNode: null,
          selectedHostHint: null,
          selectedKubernetesContext: null,
        }).map((guest) => guest.name);

      it.each([
        ['a percent sign after the number', 'cpu>50%'],
        ['a spaced percent sign', 'cpu > 50 %'],
        ['network traffic', 'networkIn>100'],
        ['the short name for memory', 'mem>50'],
        ['the singular of tags', 'tag:prod'],
        ['an image with its version', 'redis:7'],
        ['a filter combined with AND', 'tag:prod AND cpu>50%'],
        ['an excluded tag', '-tags:test'],
        ['an excluded status', '-status:stopped'],
        ['an excluded image with its version', '-nginx:1'],
      ])('understands %s', (_label, term) => {
        expect(search(term)).toEqual(['cache']);
      });

      it('filters on disk reads whatever the capitals', () => {
        expect(search('diskread>100')).toEqual(['web']);
        expect(search('diskRead>100')).toEqual(['web']);
      });
    });

    it('hides workloads matching -term exclusions while keeping comma OR semantics', () => {
      const guests = [
        makeGuest(1, { name: 'alpha-api', vmid: 201, node: 'node-a', status: 'running' }),
        makeGuest(2, { name: 'beta-worker', vmid: 202, node: 'node-b', status: 'running' }),
        makeGuest(3, { name: 'gamma-db', vmid: 303, node: 'node-c', status: 'stopped' }),
      ];

      const excluded = filterWorkloads({
        guests,
        viewMode: 'all',
        statusMode: 'all',
        searchTerm: '-worker',
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      });
      expect(excluded.map((g) => g.name)).toEqual(['alpha-api', 'gamma-db']);

      const mixed = filterWorkloads({
        guests,
        viewMode: 'all',
        statusMode: 'all',
        searchTerm: 'alpha, beta -worker',
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      });
      // Exclusions apply globally; the remaining text parts still OR together.
      expect(mixed.map((g) => g.name)).toEqual(['alpha-api']);
    });

    it('searches workload-native fields shown by platform pages', () => {
      const guests = [
        makeGuest(1, {
          name: 'api-pod',
          type: 'pod',
          workloadType: 'pod',
          image: 'registry.local/api:v2',
          namespace: 'payments',
          contextLabel: 'prod-cluster',
          node: 'worker-a',
          status: 'running',
        }),
        makeGuest(2, {
          name: 'worker-container',
          type: 'app-container',
          workloadType: 'app-container',
          image: 'redis:7',
          containerRuntime: 'podman',
          contextLabel: 'edge-docker-host',
          platformType: 'docker',
          status: 'running',
        }),
      ];

      expect(
        filterWorkloads({
          guests,
          viewMode: 'pod',
          statusMode: 'all',
          searchTerm: 'payments',
          selectedNode: null,
          selectedHostHint: null,
          selectedKubernetesContext: null,
        }).map((g) => g.name),
      ).toEqual(['api-pod']);

      expect(
        filterWorkloads({
          guests,
          viewMode: 'app-container',
          statusMode: 'all',
          searchTerm: 'podman',
          selectedNode: null,
          selectedHostHint: null,
          selectedKubernetesContext: null,
        }).map((g) => g.name),
      ).toEqual(['worker-container']);
    });

    it('filters k8s by selected context key and filters non-k8s by host hint', () => {
      const guests = [
        makeGuest(1, {
          name: 'vm-a',
          type: 'vm',
          workloadType: 'vm',
          node: 'node-a',
          instance: 'cluster-a',
          status: 'running',
        }),
        makeGuest(2, {
          name: 'docker-a',
          type: 'app-container',
          workloadType: 'app-container',
          node: 'docker-node',
          instance: 'docker-cluster',
          contextLabel: 'edge-host',
          status: 'running',
        }),
        makeGuest(3, {
          name: 'k8s-a',
          type: 'pod',
          workloadType: 'pod',
          node: 'worker-a',
          instance: 'cluster-prod',
          contextLabel: 'prod-context',
          namespace: 'default',
          status: 'running',
        }),
        makeGuest(4, {
          name: 'k8s-b',
          type: 'pod',
          workloadType: 'pod',
          node: 'worker-b',
          instance: 'cluster-stage',
          contextLabel: 'stage-context',
          namespace: 'default',
          status: 'running',
        }),
      ];

      const withHostHint = filterWorkloads({
        guests,
        viewMode: 'all',
        statusMode: 'all',
        searchTerm: '',
        selectedNode: null,
        selectedHostHint: 'EDGE',
        selectedKubernetesContext: null,
      });
      expect(withHostHint.map((g) => g.name)).toEqual(['docker-a']);

      const withNodeScope = filterWorkloads({
        guests,
        viewMode: 'all',
        statusMode: 'all',
        searchTerm: '',
        selectedNode: workloadNodeScopeId(guests[0]),
        selectedHostHint: 'edge',
        selectedKubernetesContext: null,
      });
      expect(withNodeScope.map((g) => g.name)).toEqual(['vm-a']);

      const withK8sContext = filterWorkloads({
        guests,
        viewMode: 'pod',
        statusMode: 'all',
        searchTerm: '',
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: 'prod-context',
      });
      expect(withK8sContext.map((g) => g.name)).toEqual(['k8s-a']);
    });

    it('filters workloads by canonical platform scopes', () => {
      const guests = [
        makeGuest(1, {
          name: 'nextcloud',
          type: 'app-container',
          workloadType: 'app-container',
          platformType: 'truenas',
          platformScopes: ['truenas'],
          containerRuntime: 'docker',
        }),
        makeGuest(2, {
          name: 'grafana',
          type: 'app-container',
          workloadType: 'app-container',
          platformType: 'docker',
          platformScopes: ['proxmox-pve', 'docker'],
          containerRuntime: 'docker',
        }),
        makeGuest(3, {
          name: 'vm-101',
          type: 'vm',
          workloadType: 'vm',
          platformType: 'proxmox-pve',
          platformScopes: ['proxmox-pve'],
        }),
      ];

      const truenasResult = filterWorkloads({
        guests,
        viewMode: 'app-container',
        statusMode: 'all',
        searchTerm: '',
        selectedNode: null,
        selectedHostHint: null,
        selectedPlatform: 'truenas',
        selectedKubernetesContext: null,
      });

      expect(truenasResult.map((guest) => guest.name)).toEqual(['nextcloud']);

      const proxmoxResult = filterWorkloads({
        guests,
        viewMode: 'app-container',
        statusMode: 'all',
        searchTerm: '',
        selectedNode: null,
        selectedHostHint: null,
        selectedPlatform: 'proxmox-pve',
        selectedKubernetesContext: null,
      });

      expect(proxmoxResult.map((guest) => guest.name)).toEqual(['grafana']);

      const dockerResult = filterWorkloads({
        guests,
        viewMode: 'app-container',
        statusMode: 'all',
        searchTerm: '',
        selectedNode: null,
        selectedHostHint: null,
        selectedPlatform: 'docker',
        selectedKubernetesContext: null,
      });

      expect(dockerResult.map((guest) => guest.name)).toEqual(['grafana']);
    });

    it('filters app containers by Docker host id from related-workload links', () => {
      const guests = [
        makeGuest(1, {
          name: 'grafana',
          type: 'app-container',
          workloadType: 'app-container',
          platformType: 'docker',
          dockerHostId: 'docker-host-1',
          contextLabel: 'tower.local',
          node: '',
          instance: '',
        }),
        makeGuest(2, {
          name: 'prometheus',
          type: 'app-container',
          workloadType: 'app-container',
          platformType: 'docker',
          dockerHostId: 'docker-host-1',
          contextLabel: 'tower.local',
          node: '',
          instance: '',
        }),
        makeGuest(3, {
          name: 'redis',
          type: 'app-container',
          workloadType: 'app-container',
          platformType: 'docker',
          dockerHostId: 'docker-host-2',
          contextLabel: 'edge.local',
          node: '',
          instance: '',
        }),
      ];

      const byCanonicalHostScope = filterWorkloads({
        guests,
        viewMode: 'app-container',
        statusMode: 'all',
        searchTerm: '',
        selectedNode: 'docker-host-1',
        selectedHostHint: null,
        selectedPlatform: 'docker',
        selectedKubernetesContext: null,
      });

      expect(byCanonicalHostScope.map((guest) => guest.name)).toEqual(['grafana', 'prometheus']);

      const byRouteHostHint = filterWorkloads({
        guests,
        viewMode: 'app-container',
        statusMode: 'all',
        searchTerm: '',
        selectedNode: null,
        selectedHostHint: 'docker-host-2',
        selectedPlatform: 'docker',
        selectedKubernetesContext: null,
      });

      expect(byRouteHostHint.map((guest) => guest.name)).toEqual(['redis']);
    });
  });

  describe('createWorkloadSortComparator', () => {
    it('sorts cpu and name with direction toggle', () => {
      const guests = [
        makeGuest(1, { id: 'b', name: 'beta', cpu: 0.5 }),
        makeGuest(2, { id: 'a', name: 'alpha', cpu: 0.5 }),
        makeGuest(3, { id: 'c', name: 'gamma', cpu: 0.2 }),
      ];

      const cpuAsc = createWorkloadSortComparator('cpu', 'asc');
      const cpuDesc = createWorkloadSortComparator('cpu', 'desc');
      const nameDesc = createWorkloadSortComparator('name', 'desc');

      expect(cpuAsc).not.toBeNull();
      expect(cpuDesc).not.toBeNull();
      expect(nameDesc).not.toBeNull();

      expect([...guests].sort(cpuAsc!).map((g) => g.id)).toEqual(['c', 'a', 'b']);
      expect([...guests].sort(cpuDesc!).map((g) => g.id)).toEqual(['a', 'b', 'c']);
      expect([...guests].sort(nameDesc!).map((g) => g.id)).toEqual(['c', 'b', 'a']);
    });

    it('pushes null/empty values to the end and keeps tiebreaker stability', () => {
      const guests = [
        makeGuest(1, { id: 'id-2', name: 'same', cpu: 0.4 }),
        makeGuest(2, { id: 'id-1', name: 'same', cpu: 0.4 }),
        makeGuest(3, { id: 'id-3', name: '', cpu: 0.8 }),
      ];

      const nameAsc = createWorkloadSortComparator('name', 'asc');
      const cpuAsc = createWorkloadSortComparator('cpu', 'asc');

      expect([...guests].sort(nameAsc!).map((g) => g.id)).toEqual(['id-1', 'id-2', 'id-3']);
      expect([...guests].sort(cpuAsc!).map((g) => g.id)).toEqual(['id-1', 'id-2', 'id-3']);
      expect(createWorkloadSortComparator('', 'asc')).toBeNull();
    });

    it('sorts the mixed Info/ID projection naturally and keeps empty values last', () => {
      const guests = [
        makeGuest(1, {
          id: 'vm-10',
          name: 'vm-10',
          type: 'vm',
          workloadType: 'vm',
          displayId: '10',
        }),
        makeGuest(2, {
          id: 'container-nginx',
          name: 'container-nginx',
          type: 'app-container',
          workloadType: 'app-container',
          image: 'docker.io/library/nginx:2',
        }),
        makeGuest(3, {
          id: 'vm-2',
          name: 'vm-2',
          type: 'vm',
          workloadType: 'vm',
          displayId: '2',
        }),
        makeGuest(4, {
          id: 'pod-production',
          name: 'pod-production',
          type: 'pod',
          workloadType: 'pod',
          namespace: 'production',
        }),
        makeGuest(5, {
          id: 'pod-empty',
          name: 'pod-empty',
          type: 'pod',
          workloadType: 'pod',
          namespace: '',
        }),
      ];

      const infoAsc = createWorkloadSortComparator('info', 'asc')!;
      const infoDesc = createWorkloadSortComparator('info', 'desc')!;

      expect([...guests].sort(infoAsc).map((guest) => guest.id)).toEqual([
        'vm-2',
        'vm-10',
        'container-nginx',
        'pod-production',
        'pod-empty',
      ]);
      expect([...guests].sort(infoDesc).map((guest) => guest.id)).toEqual([
        'pod-production',
        'container-nginx',
        'vm-10',
        'vm-2',
        'pod-empty',
      ]);
    });
  });

  describe('groupWorkloads', () => {
    it('returns a single group in flat mode', () => {
      const guests = [makeGuest(1), makeGuest(2)];
      const grouped = groupWorkloads(guests, 'flat', null);
      expect(Object.keys(grouped)).toEqual(['']);
      expect(grouped['']).toBe(guests);
    });

    it('groups workloads by key and sorts each group when comparator is provided', () => {
      const guests = [
        makeGuest(1, {
          id: 'vm-b',
          name: 'vm-b',
          type: 'vm',
          workloadType: 'vm',
          instance: 'cluster-a',
          node: 'node-a',
        }),
        makeGuest(2, {
          id: 'vm-a',
          name: 'vm-a',
          type: 'vm',
          workloadType: 'vm',
          instance: 'cluster-a',
          node: 'node-a',
        }),
        makeGuest(3, {
          id: 'docker-1',
          name: 'docker-1',
          type: 'app-container',
          workloadType: 'app-container',
          contextLabel: 'edge',
        }),
      ];

      const comparator = createWorkloadSortComparator('name', 'asc');
      const grouped = groupWorkloads(guests, 'grouped', comparator);

      expect(Object.keys(grouped).sort()).toEqual(['app-container:edge', 'node|cluster-a|node-a']);
      expect(grouped['node|cluster-a|node-a'].map((g) => g.id)).toEqual(['vm-a', 'vm-b']);
    });
  });

  describe('computeWorkloadStats', () => {
    it('computes counts by status and type', () => {
      const guests = [
        makeGuest(1, { type: 'vm', workloadType: 'vm', status: 'running' }),
        makeGuest(2, { type: 'vm', workloadType: 'vm', status: 'warning' }),
        makeGuest(3, { type: 'lxc', workloadType: 'system-container', status: 'offline' }),
        makeGuest(4, { type: 'app-container', workloadType: 'app-container', status: 'running' }),
        makeGuest(5, { type: 'pod', workloadType: 'pod', status: 'migrating' }),
      ];

      expect(computeWorkloadStats(guests)).toEqual({
        total: 5,
        running: 2,
        degraded: 2,
        stopped: 1,
        vms: 2,
        containers: 1,
        appContainers: 1,
        pods: 1,
      });
    });
  });

  describe('selectVisibleWorkloadInventory', () => {
    const noExclusions: ReadonlySet<WorkloadType> = new Set();

    it('returns the input list when no scope or exclusions apply', () => {
      const guests = [makeGuest(1), makeGuest(2)];
      expect(selectVisibleWorkloadInventory({ guests, excludedTypes: noExclusions })).toBe(guests);
      expect(
        selectVisibleWorkloadInventory({
          guests,
          excludedTypes: noExclusions,
          platformScope: 'all',
        }),
      ).toBe(guests);
    });

    it('drops excluded workload types', () => {
      const vm = makeGuest(1, { type: 'vm', workloadType: 'vm' });
      const appContainer = makeGuest(2, { type: 'app-container', workloadType: 'app-container' });
      expect(
        selectVisibleWorkloadInventory({
          guests: [vm, appContainer],
          excludedTypes: new Set<WorkloadType>(['app-container']),
        }),
      ).toEqual([vm]);
    });

    it('scopes the inventory to the forced platform', () => {
      const pveGuest = makeGuest(1, {
        type: 'vm',
        workloadType: 'vm',
        platformType: 'proxmox-pve',
        platformScopes: ['proxmox-pve'],
      });
      const vsphereGuest = makeGuest(2, {
        type: 'vm',
        workloadType: 'vm',
        platformType: 'vmware-vsphere',
        platformScopes: ['vmware-vsphere'],
      });

      expect(
        selectVisibleWorkloadInventory({
          guests: [pveGuest, vsphereGuest],
          excludedTypes: noExclusions,
          platformScope: 'proxmox-all',
        }),
      ).toEqual([pveGuest]);
    });

    it('keeps a degraded off-platform workload out of platform-page inventory counts', () => {
      // Regression: the Proxmox page's Attention chip counted a degraded
      // workload on another platform while the platform-scoped table could
      // never show it, so clicking Attention rendered "No guests found".
      const runningPveGuest = makeGuest(1, {
        type: 'vm',
        workloadType: 'vm',
        status: 'running',
        platformType: 'proxmox-pve',
        platformScopes: ['proxmox-pve'],
      });
      const degradedVsphereGuest = makeGuest(2, {
        type: 'vm',
        workloadType: 'vm',
        status: 'warning',
        platformType: 'vmware-vsphere',
        platformScopes: ['vmware-vsphere'],
      });

      const inventory = selectVisibleWorkloadInventory({
        guests: [runningPveGuest, degradedVsphereGuest],
        excludedTypes: noExclusions,
        platformScope: 'proxmox-all',
      });

      expect(computeWorkloadStats(inventory).degraded).toBe(0);
      expect(computeWorkloadStats(inventory).total).toBe(1);
    });
  });

  describe('getDiskUsagePercent', () => {
    it('uses percentage points, including below one, with clamping', () => {
      expect(
        getDiskUsagePercent(
          makeGuest(1, { disk: { total: 100, used: 42, free: 58, usage: 0.42 } }),
        ),
      ).toBe(0.42);
      expect(
        getDiskUsagePercent(makeGuest(2, { disk: { total: 100, used: 85, free: 15, usage: 85 } })),
      ).toBe(85);
      expect(
        getDiskUsagePercent(makeGuest(3, { disk: { total: 100, used: 120, free: 0, usage: 120 } })),
      ).toBe(100);
    });

    it('falls back to used/total and returns null for invalid inputs', () => {
      expect(
        getDiskUsagePercent(
          makeGuest(1, { disk: { total: 200, used: 50, free: 150, usage: undefined } }),
        ),
      ).toBe(25);
      expect(
        getDiskUsagePercent(makeGuest(2, { disk: null as unknown as WorkloadGuest['disk'] })),
      ).toBeNull();
    });
  });

  describe('getWorkloadGroupKey', () => {
    it('keeps vSphere parent groups stable while display metadata changes', () => {
      const guest = makeGuest(1, {
        workloadType: 'vm',
        platformScopes: ['vmware-vsphere'],
        parentResourceId: 'host-vcenter-a:esxi-01',
        node: 'esxi-01',
        instance: '',
      });
      const key = getWorkloadGroupKey(guest);
      const enriched = {
        ...guest,
        node: 'esxi-01.lab',
        instance: 'Production Cluster',
        clusterName: 'Production Cluster',
      };
      expect(getWorkloadGroupKey(enriched)).toBe(key);
      expect(getWorkloadGroupLabel(key, [enriched])).toEqual({
        name: 'esxi-01.lab',
        type: 'Production Cluster',
      });
    });

    it('keeps equal vSphere labels on different canonical parents separate', () => {
      const guest = makeGuest(1, {
        workloadType: 'vm',
        platformScopes: ['vmware-vsphere'],
        parentResourceId: 'host-vcenter-a:esxi-01',
        node: 'esxi-01',
        instance: 'Production Cluster',
      });
      expect(
        getWorkloadGroupKey({ ...guest, parentResourceId: 'host-vcenter-b:esxi-01' }),
      ).not.toBe(getWorkloadGroupKey(guest));
    });

    it('uses instance-node for vm/lxc, and type:context for app-container/pod', () => {
      const vm = makeGuest(1, {
        type: 'vm',
        workloadType: 'vm',
        instance: 'inst-a',
        node: 'node-a',
      });
      const docker = makeGuest(2, {
        type: 'app-container',
        workloadType: 'app-container',
        contextLabel: 'docker-edge',
        instance: 'inst-b',
        node: 'node-b',
      });
      const k8s = makeGuest(3, {
        type: 'pod',
        workloadType: 'pod',
        contextLabel: '',
        node: 'worker-2',
        instance: 'cluster-z',
      });

      expect(getWorkloadGroupKey(vm)).toBe('node|inst-a|node-a');
      expect(getWorkloadGroupKey(docker)).toBe('app-container:docker-edge');
      expect(getWorkloadGroupKey(k8s)).toBe('pod:worker-2');
    });
  });

  describe('getWorkloadGroupLabel', () => {
    it('uses host identity badges instead of workload plural labels when provided', () => {
      const guests = [
        makeGuest(1, {
          type: 'app-container',
          workloadType: 'app-container',
          contextLabel: 'frigate',
        }),
      ];

      expect(getWorkloadGroupLabel('app-container:frigate', guests)).toEqual({
        name: 'frigate',
        type: 'Containers',
      });
      expect(getWorkloadGroupLabel('app-container:frigate', guests, null, 'LXC')).toEqual({
        name: 'frigate',
        type: 'LXC',
      });
    });
  });

  describe('workloadNodeScopeId', () => {
    it('builds an encoded instance/node scope with trimming', () => {
      const guest = makeGuest(1, { instance: ' cluster-a ', node: ' node-a ' });
      expect(workloadNodeScopeId(guest)).toBe('node|cluster-a|node-a');
    });
  });

  describe('computeWorkloadIOEmphasis', () => {
    it('computes io distribution from workload network and disk io totals', () => {
      const guests = [
        makeGuest(1, { networkIn: 2, networkOut: 1, diskRead: 3, diskWrite: 4 }),
        makeGuest(2, { networkIn: -10, networkOut: 0, diskRead: -2, diskWrite: 0 }),
      ];

      expect(computeWorkloadIOEmphasis(guests)).toEqual({
        network: { median: 1.5, mad: 1.5, max: 3, p97: 3, p99: 3, count: 2 },
        diskIO: { median: 3.5, mad: 3.5, max: 7, p97: 7, p99: 7, count: 2 },
      });
    });

    it('reports zeroed stats when there are no workloads', () => {
      const empty = { median: 0, mad: 0, max: 0, p97: 0, p99: 0, count: 0 };
      expect(computeWorkloadIOEmphasis([])).toEqual({ network: empty, diskIO: empty });
    });

    it('takes the median absolute deviation and upper percentile for an odd sample', () => {
      const guests = [2, 4, 6, 8, 100].map((networkIn, i) =>
        makeGuest(i + 1, { networkIn, networkOut: 0 }),
      );

      // deviations from 6 are 4,2,0,2,94, so the MAD is 2; p97 and p99 land on
      // index ceil(p * 5) - 1 = 4.
      expect(computeWorkloadIOEmphasis(guests).network).toEqual({
        median: 6,
        mad: 2,
        max: 100,
        p97: 100,
        p99: 100,
        count: 5,
      });
    });

    it('selects the 97th and 99th percentile samples from a large distribution', () => {
      const guests = Array.from({ length: 100 }, (_, i) =>
        makeGuest(i + 1, { networkIn: i + 1, networkOut: 0 }),
      );

      expect(computeWorkloadIOEmphasis(guests).network).toMatchObject({
        median: 50.5,
        max: 100,
        p97: 97,
        p99: 99,
        count: 100,
      });
    });

    it('drops non-finite throughput samples from the distribution', () => {
      const guests = [
        makeGuest(1, { networkIn: Number.NaN, networkOut: 0, diskRead: 0, diskWrite: 0 }),
        makeGuest(2, {
          networkIn: Number.POSITIVE_INFINITY,
          networkOut: 0,
          diskRead: 0,
          diskWrite: 0,
        }),
        makeGuest(3, { networkIn: 10, networkOut: 0, diskRead: 0, diskWrite: 0 }),
      ];

      expect(computeWorkloadIOEmphasis(guests).network).toEqual({
        median: 10,
        mad: 0,
        max: 10,
        p97: 10,
        p99: 10,
        count: 1,
      });
    });
  });
});

describe('current guest disk selection', () => {
  const diskGuest = (id: number, usage: number, overrides: Partial<WorkloadGuest> = {}) =>
    makeGuest(id, {
      type: 'qemu',
      workloadType: 'vm',
      status: 'running',
      disk: { total: 100, used: usage, free: 100 - usage, usage },
      ...overrides,
    });
  const select = (guests: WorkloadGuest[], searchTerm: string) =>
    filterWorkloads({
      guests,
      searchTerm,
      viewMode: 'all',
      statusMode: 'all',
      selectedNode: null,
      selectedHostHint: null,
      selectedKubernetesContext: null,
    });

  it.each(['asc', 'desc'] as const)(
    'sorts sub-one-percent readings consistently with search in %s order',
    (direction) => {
      const measured = [0, 0.5, 1, 40, 95].map((usage, i) => diskGuest(i + 1, usage));
      const unknown = diskGuest(6, 0, { disk: { total: 100 } });
      expect([unknown, ...measured].sort(createWorkloadSortComparator('disk', direction)!)).toEqual(
        [...(direction === 'asc' ? measured : [...measured].reverse()), unknown],
      );
      expect(select([...measured, unknown], 'disk>90')).toEqual([measured[4]]);
      expect(select([...measured, unknown], 'disk<=1')).toEqual(measured.slice(0, 3));
    },
  );

  it.each(['prev-vm-locked', 'prev-agent-timeout', 'permission-denied', 'agent-cooldown'])(
    'excludes %s numbers from disk sorting and numeric search without hiding inventory',
    (diskStatusReason) => {
      const guest = diskGuest(1, 95, { diskStatusReason });
      expect(getDiskUsagePercent(guest)).toBeNull();
      expect(select([guest], 'disk>90')).toEqual([]);
      expect(select([guest], 'name:workload-1')).toEqual([guest]);
      expect(select([guest], '')).toEqual([guest]);
    },
  );

  it.each(['asc', 'desc'] as const)(
    'keeps unavailable and retained readings after all current readings when sorting %s',
    (direction) => {
      const current = [diskGuest(1, 0), diskGuest(2, 40), diskGuest(3, 95)];
      const unknown = [
        diskGuest(4, 99, { diskStatusReason: 'prev-vm-locked' }),
        diskGuest(5, 1, { diskStatusReason: 'agent-timeout' }),
        diskGuest(6, 0, { disk: undefined as unknown as WorkloadGuest['disk'] }),
      ];
      const input = [unknown[0], current[1], unknown[2], current[2], unknown[1], current[0]];
      const sorted = [...input].sort(createWorkloadSortComparator('disk', direction)!);
      expect(sorted.slice(0, 3)).toEqual(direction === 'asc' ? current : [...current].reverse());
      expect(new Set(sorted.slice(3))).toEqual(new Set(unknown));
      expect(input[0]).toBe(unknown[0]);
    },
  );

  it('restores filtering and sorting only when the same guest gets a current reading', () => {
    const retained = diskGuest(1, 95, { diskStatusReason: 'prev-vm-locked' });
    const peer = diskGuest(2, 40);
    const current = { ...retained, diskStatusReason: undefined };
    expect(select([retained, peer], 'disk>90')).toEqual([]);
    expect([retained, peer].sort(createWorkloadSortComparator('disk', 'desc')!)).toEqual([
      peer,
      retained,
    ]);
    expect(select([current, peer], 'disk>90')).toEqual([current]);
    expect([current, peer].sort(createWorkloadSortComparator('disk', 'desc')!)).toEqual([
      current,
      peer,
    ]);
    expect('diskStatusReason' in retained && retained.diskStatusReason).toBe('prev-vm-locked');
  });

  it('follows linked-agent filesystem freshness rather than the failed Proxmox read', () => {
    const linked = diskGuest(1, 95, { disksFromAgent: true, diskStatusReason: 'agent-error' });
    expect(getDiskUsagePercent(linked)).toBe(95);
    expect(select([linked], 'disk>90')).toEqual([linked]);
    const stale = { ...linked, agentStale: true };
    expect(getDiskUsagePercent(stale)).toBeNull();
    expect(select([stale], 'disk>90')).toEqual([]);
    const stopped = { ...linked, status: 'stopped' };
    expect(getDiskUsagePercent(stopped)).toBeNull();
    expect(select([stopped], 'disk>90')).toEqual([]);
    const platform = diskGuest(2, 95, { agentStale: true });
    expect(getDiskUsagePercent(platform)).toBe(95);
    expect(select([platform], 'disk>90')).toEqual([platform]);
  });

  it('does not invent zero from unavailable telemetry or a negative sentinel', () => {
    const unavailable = diskGuest(1, 0, {
      telemetryAvailability: {
        cpu: true,
        memory: true,
        disk: false,
        networkIO: true,
        diskIO: true,
        uptime: true,
      },
    });
    const sentinel = diskGuest(2, -1);
    for (const guest of [unavailable, sentinel]) {
      expect(getDiskUsagePercent(guest)).toBeNull();
      expect(select([guest], 'disk=0')).toEqual([]);
    }
    const zero = diskGuest(3, 0);
    expect(getDiskUsagePercent(zero)).toBe(0);
    expect(select([zero], 'disk=0')).toEqual([zero]);
  });

  it('recognises legacy qemu types and does not apply Proxmox refusal to LXC disk readings', () => {
    const vm = diskGuest(1, 95, { workloadType: undefined, diskStatusReason: 'prev-vm-locked' });
    const lxc = diskGuest(2, 95, {
      type: 'lxc',
      workloadType: 'system-container',
      diskStatusReason: 'permission-denied',
    });
    expect(getDiskUsagePercent(vm)).toBeNull();
    expect(select([vm], 'disk>90')).toEqual([]);
    expect(getDiskUsagePercent(lxc)).toBe(95);
    expect(select([lxc], 'disk>90')).toEqual([lxc]);
  });
});

describe('memory selection preserves displayed observation provenance', () => {
  const guest = (id: string, usage: number, state = 'current'): WorkloadGuest =>
    makeGuest(1, {
      id,
      name: id,
      type: 'qemu',
      workloadType: 'vm',
      memory: {
        total: 100,
        used: usage,
        free: 100 - usage,
        usage,
        observation: { state, source: 'guest-agent-meminfo', observedAt: '2026-10-08T00:00:00Z' },
      },
    });
  const inventory = () => {
    const unknown = guest('unknown', 99);
    unknown.memory.observation = undefined;
    const missing = guest('missing', 0);
    missing.memory = undefined as unknown as WorkloadGuest['memory'];
    return [
      guest('retained', 99, 'last-known'),
      unknown,
      guest('current-high', 90),
      guest('unavailable', 0, 'unavailable'),
      missing,
      guest('current-zero', 0),
      guest('current-low', 10),
    ];
  };

  it.each(['asc', 'desc'] as const)(
    'keeps only current readings before retained and missing memory in %s order',
    (direction) => {
      const compare = createWorkloadSortComparator('memory', direction)!;
      expect(
        inventory()
          .sort(compare)
          .map((row) => row.id),
      ).toEqual([
        ...(direction === 'asc'
          ? ['current-zero', 'current-low', 'current-high']
          : ['current-high', 'current-low', 'current-zero']),
        'missing',
        'retained',
        'unavailable',
        'unknown',
      ]);
    },
  );

  it('qualifies host-share values before invoking the page-owned comparison', () => {
    const memoryValue = vi.fn((row: WorkloadGuest) => (row.id === 'current-high' ? 5 : 50));
    const compare = createWorkloadSortComparator('memory', 'desc', { memoryValue })!;
    expect(
      inventory()
        .sort(compare)
        .map((row) => row.id),
    ).toEqual([
      'current-low',
      'current-zero',
      'current-high',
      'missing',
      'retained',
      'unavailable',
      'unknown',
    ]);
    expect(
      memoryValue.mock.calls.every(([row]) => row.memory.observation?.state === 'current'),
    ).toBe(true);
  });

  it.each([undefined, null, NaN, Infinity, -1])(
    'keeps a missing or invalid host-share value (%s) last in either direction',
    (value) => {
      const rows = [guest('zero', 0), guest('missing-host', 75), guest('high', 90)];
      const memoryValue = (row: WorkloadGuest) =>
        row.id === 'missing-host' ? value : row.memory.usage;
      for (const direction of ['asc', 'desc'] as const) {
        const compare = createWorkloadSortComparator('memory', direction, { memoryValue })!;
        expect([...rows].sort(compare).map((row) => row.id)).toEqual([
          ...(direction === 'asc' ? ['zero', 'high'] : ['high', 'zero']),
          'missing-host',
        ]);
      }
    },
  );

  it('keeps current memory independent of QEMU disk-read deferral', () => {
    const value = {
      ...guest('current', 90),
      diskStatusReason: 'prev-vm-locked',
      lock: 'backup',
    };
    const compare = createWorkloadSortComparator('memory', 'desc')!;
    expect([guest('low', 10), value].sort(compare).map((row) => row.id)).toEqual([
      'current',
      'low',
    ]);
  });

  it('updates numeric membership on same-identity source replacement without losing inventory access', () => {
    const rows = inventory();
    const filter = (searchTerm: string) =>
      filterWorkloads({
        guests: rows,
        viewMode: 'all',
        statusMode: 'all',
        searchTerm,
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      }).map((row) => row.id);
    expect(filter('memory>85')).toEqual(['current-high']);
    expect(filter('memory=0')).toEqual(['current-zero']);
    expect(filter('name:retained')).toEqual(['retained']);
    expect(filter('memory>85 OR name:retained')).toEqual(['retained', 'current-high']);
    rows[0] = { ...rows[0], lastSeen: '2026-10-09T15:00:00Z' };
    expect(filter('memory>85')).toEqual(['current-high']);
    rows[0] = guest('retained', 99);
    expect(filter('memory>85')).toEqual(['retained', 'current-high']);
  });

  it('routes stale workloads into Attention, excludes them from Running, and indexes stale error search', () => {
    const staleNotice = {
      label: 'Stale data',
      age: '18m',
      error: 'dial tcp 10.0.0.10:8006: i/o timeout',
      detail:
        'Proxmox has not updated this recently: dial tcp 10.0.0.10:8006: i/o timeout (last report 18m ago). Showing the last values received.',
    };
    const guests = [
      makeGuest(1, {
        id: 'stale-running',
        status: 'running',
        resourceStatus: 'running',
        telemetryStale: staleNotice,
      }),
      makeGuest(2, {
        id: 'stale-stopped',
        status: 'stopped',
        resourceStatus: 'stopped',
        telemetryStale: staleNotice,
      }),
      makeGuest(3, {
        id: 'stale-offline',
        status: 'stopped',
        resourceStatus: 'offline',
        telemetryStale: staleNotice,
      }),
      makeGuest(4, {
        id: 'fresh-running',
        status: 'running',
        resourceStatus: 'running',
      }),
    ];

    const filterIds = (statusMode: 'all' | 'running' | 'degraded' | 'stopped', searchTerm = '') =>
      filterWorkloads({
        guests,
        viewMode: 'all',
        statusMode,
        searchTerm,
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      }).map((row) => row.id);

    expect(filterIds('running')).toEqual(['fresh-running']);
    expect(filterIds('degraded')).toEqual(['stale-running', 'stale-stopped']);
    expect(filterIds('stopped')).toEqual(['stale-offline']);
    expect(filterIds('all', 'i/o timeout')).toEqual([
      'stale-running',
      'stale-stopped',
      'stale-offline',
    ]);
    expect(filterIds('all', 'stale data')).toEqual([
      'stale-running',
      'stale-stopped',
      'stale-offline',
    ]);
    expect(computeWorkloadStats(guests)).toMatchObject({
      total: 4,
      running: 1,
      degraded: 2,
      stopped: 1,
    });
  });

  it('matches collection-error workloads by both collection error and stale data search terms', () => {
    const failedGuest = makeGuest(10, {
      id: 'failed-auth-vm',
      status: 'running',
      resourceStatus: 'running',
      telemetryStale: {
        label: 'Collection error',
        kind: 'collection-error',
        detail: 'vCenter authentication failed. Showing the last values received.',
      },
    });
    const freshGuest = makeGuest(11, {
      id: 'healthy-vm',
      status: 'running',
      resourceStatus: 'running',
    });
    const run = (searchTerm: string) =>
      filterWorkloads({
        guests: [failedGuest, freshGuest],
        viewMode: 'all',
        statusMode: 'all',
        searchTerm,
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      }).map((row) => row.id);

    expect(run('collection error')).toEqual(['failed-auth-vm']);
    expect(run('stale data')).toEqual(['failed-auth-vm']);
  });
});
