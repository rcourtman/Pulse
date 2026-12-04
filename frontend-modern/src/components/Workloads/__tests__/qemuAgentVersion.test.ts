import { describe, expect, it } from 'vitest';
import type { WorkloadGuest } from '@/types/workloads';
import {
  GUEST_COLUMNS,
  VIEW_MODE_COLUMNS,
  getWorkloadQemuAgentVersion,
  getWorkloadVisibleColumnsForLayout,
} from '../guestRowModel';
import { createWorkloadSortComparator, filterWorkloads } from '../workloadSelectors';

// #5267: an optional, sortable and searchable QEMU guest-agent version column.
const vm = (id: string, version?: string, extra: Partial<WorkloadGuest> = {}): WorkloadGuest =>
  ({
    id,
    name: id,
    type: 'qemu',
    workloadType: 'vm',
    status: 'running',
    qemuAgentVersion: version,
    ...extra,
  }) as WorkloadGuest;

describe('QEMU guest-agent version column', () => {
  it('reads only the QEMU version, and only for VMs', () => {
    expect(getWorkloadQemuAgentVersion(vm('a', ' 10.1.0 '))).toBe('10.1.0');
    const pulseOnly = vm('pulse', undefined, { agentVersion: '6.9.0', agentKind: 'pulse' });
    expect(getWorkloadQemuAgentVersion(pulseOnly)).toBe('');
    // A legacy agentVersion is not evidence of a QEMU agent.
    const legacy = vm('legacy', undefined, { agentVersion: '9.2.0' });
    expect(getWorkloadQemuAgentVersion(legacy)).toBe('');
    expect(
      getWorkloadQemuAgentVersion(
        vm('lxc', '9.2.0', { type: 'lxc', workloadType: 'system-container' }),
      ),
    ).toBe('');
  });

  it('is an optional, default-hidden column in the mixed and VM views only', () => {
    const column = GUEST_COLUMNS.find((c) => c.id === 'qemuAgentVersion');
    expect(column).toMatchObject({
      label: 'QEMU agent',
      toggleable: true,
      defaultHidden: true,
      sortKey: 'qemuAgentVersion',
    });
    expect(VIEW_MODE_COLUMNS.all?.has('qemuAgentVersion')).toBe(true);
    expect(VIEW_MODE_COLUMNS.vm?.has('qemuAgentVersion')).toBe(true);
    for (const mode of ['system-container', 'app-container', 'pod'] as const) {
      expect(VIEW_MODE_COLUMNS[mode]?.has('qemuAgentVersion')).toBe(false);
    }
  });

  it('joins the table only at the wide layout, like the other fleet-detail columns', () => {
    const ids = (layout: Parameters<typeof getWorkloadVisibleColumnsForLayout>[1]) =>
      getWorkloadVisibleColumnsForLayout(GUEST_COLUMNS, layout).map((c) => c.id);
    expect(ids('wide')).toContain('qemuAgentVersion');
    for (const layout of ['narrow', 'phone', 'mobile', 'tablet', 'compact'] as const) {
      expect(ids(layout)).not.toContain('qemuAgentVersion');
    }
  });

  it('sorts versions naturally with unreported versions last in both directions', () => {
    const rows = [
      vm('missing'),
      vm('ten', '10.1.0'),
      vm('nine-ten', '9.10.0'),
      vm('nine-two', '9.2.0'),
      vm('blank', ' '),
      vm('pulse-only', undefined, { agentVersion: '1.0.0', agentKind: 'pulse' }),
      vm('ct', '0.1', { type: 'lxc', workloadType: 'system-container' }),
    ];
    const order = (direction: 'asc' | 'desc') =>
      [...rows]
        .sort(createWorkloadSortComparator('qemuAgentVersion', direction)!)
        .map((row) => row.id);
    expect(order('asc').slice(0, 3)).toEqual(['nine-two', 'nine-ten', 'ten']);
    expect(order('desc').slice(0, 3)).toEqual(['ten', 'nine-ten', 'nine-two']);
    for (const direction of ['asc', 'desc'] as const) {
      expect(order(direction).slice(3).sort()).toEqual(
        ['blank', 'ct', 'missing', 'pulse-only'].sort(),
      );
    }
  });

  it('finds VMs by QEMU version without matching a Pulse version', () => {
    const rows = [
      vm('old', '9.2.0'),
      vm('both', '10.1.0', { agentVersion: '6.9.0', agentKind: 'pulse' }),
      vm('pulse', undefined, { agentVersion: '10.1.7', agentKind: 'pulse' }),
    ];
    const search = (searchTerm: string) =>
      filterWorkloads({
        guests: rows,
        viewMode: 'all',
        statusMode: 'all',
        searchTerm,
        selectedNode: null,
        selectedHostHint: null,
        selectedKubernetesContext: null,
      }).map((row) => row.id);
    expect(search('9.2.0')).toEqual(['old']);
    expect(search('10.1.0')).toEqual(['both']);
  });
});
