import { createMemoryHistory, MemoryRouter, Route } from '@solidjs/router';
import { cleanup, render, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it } from 'vitest';
import type { WorkloadGuest } from '@/types/workloads';
import { useWorkloadRouteState } from '../useWorkloadRouteState';
import { workloadNodeScopeId } from '../workloadTopology';

afterEach(cleanup);

function mountRoute(path: string, platform = 'vmware-vsphere') {
  const history = createMemoryHistory();
  history.set({ value: path, replace: true });
  const vmware = platform === 'vmware-vsphere';
  const guest = {
    type: 'vm',
    workloadType: 'vm',
    node: vmware ? 'esxi-east' : 'pve-east',
    instance: 'East',
    clusterName: 'East',
    platformType: vmware ? platform : 'proxmox-pve',
  } as WorkloadGuest;
  let state!: ReturnType<typeof useWorkloadRouteState>;
  const Surface = () => {
    const [showFilters, setShowFilters] = createSignal(true);
    state = useWorkloadRouteState({
      allGuests: () => [guest],
      forcedPlatform: platform,
      forcedViewMode: vmware ? 'vm' : undefined,
      showFilters,
      setShowFilters,
    });
    return null;
  };
  render(() => (
    <MemoryRouter history={history}>
      <Route path="*" component={Surface} />
    </MemoryRouter>
  ));
  const params = () => new URLSearchParams(history.get().split('?')[1]);
  return { history, params, state, scope: workloadNodeScopeId(guest) };
}

describe('workload host scope', () => {
  it.each([
    ['/vmware/overview', 'vmware-vsphere'],
    ['/proxmox/overview', 'proxmox-all'],
  ])('clears a live selection on %s after the URL has caught up', async (path, platform) => {
    const { history, params, state, scope } = mountRoute(`${path}?cols=name%3A172`, platform);
    state.handleNodeSelect(scope, 'pve');
    await waitFor(() => expect(params().get('agent')).toBe(scope));
    expect(state.hostFilterConfig()?.value).toBe(scope);

    state.resetWorkloadRouteFilters();

    await waitFor(() => expect(history.get()).toBe(`${path}?cols=name%3A172`));
    expect(state.selectedNode()).toBeNull();
    expect(state.selectedHostHint()).toBeNull();
    expect(state.hostFilterConfig()?.value).toBe('');
  });

  it('resets a saved host and cluster and restores them on Back', async () => {
    const saved = '/vmware/overview?cluster=East&agent=node%7CEast%7Cesxi-east';
    const { history, state, scope } = mountRoute(saved);
    await waitFor(() => expect(state.selectedNode()).toBe(scope));
    expect(state.selectedCluster()).toBe('East');
    history.set({ value: `${saved}&cols=name%3A172` });
    state.resetWorkloadRouteFilters();
    await waitFor(() => expect(history.get()).toBe('/vmware/overview?cols=name%3A172'));
    expect(state.selectedCluster()).toBeNull();
    expect(state.selectedNode()).toBeNull();

    history.back();
    await waitFor(() => expect(state.selectedNode()).toBe(scope));
    expect(state.selectedCluster()).toBe('East');
  });

  it('keeps status, search and cluster when showing all hosts', async () => {
    const path = '/vmware/overview?status=degraded&q=worker&cluster=East';
    const { history, params, state, scope } = mountRoute(path);
    state.handleNodeSelect(scope, 'pve');
    await waitFor(() => expect(params().get('agent')).toBe(scope));

    state.handleNodeSelect(null, null);

    await waitFor(() => expect(history.get()).toBe(path));
    expect(state.selectedCluster()).toBe('East');
    expect(state.hostFilterConfig()?.value).toBe('');
  });
});
