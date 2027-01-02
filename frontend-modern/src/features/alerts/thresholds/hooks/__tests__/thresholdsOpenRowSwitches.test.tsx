import { renderHook } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';

import type { Override, ThresholdsTableProps } from '@/features/alerts/thresholds/types';
import type { RawOverrideConfig } from '@/types/alerts';
import type { Resource } from '@/types/resource';

import { useThresholdsTableState } from '../useThresholdsTableState';

vi.mock('@solidjs/router', () => ({
  useLocation: () => ({ pathname: '/alerts/thresholds/proxmox', hash: '', search: '' }),
  useNavigate: () => vi.fn(),
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({ detectionEnabled: () => true }),
}));

const ROW = 'vm-1';
const STORED = 'pve1:pve1:100';
const vm = {
  id: ROW,
  type: 'vm',
  name: 'web',
  displayName: 'web',
  status: 'online',
  platformType: 'proxmox-pve',
  platformId: 'pve1',
  platformData: {},
  proxmox: { instance: 'pve1', nodeName: 'pve1', vmid: 100 },
} as unknown as Resource;

// The whole table state over its own row data, starting from what was saved for
// one VM.
const openThresholds = (stored: RawOverrideConfig = {}) => {
  const isStored = Object.keys(stored).length > 0;
  const [rawOverridesConfig, setRawOverridesConfig] = createSignal<
    Record<string, RawOverrideConfig>
  >(isStored ? { [STORED]: stored } : {});
  const [overrides, setOverrides] = createSignal<Override[]>(
    isStored
      ? [
          {
            id: STORED,
            name: 'web',
            type: 'guest',
            disabled: stored.disabled,
            disableConnectivity: stored.disableConnectivity,
            poweredOffSeverity: stored.poweredOffSeverity,
            thresholds: {},
          } as Override,
        ]
      : [],
  );
  const [openEdit, setOpenEdit] = createSignal<(() => void) | null>(null);
  const off = () => false;
  const props = {
    allGuests: () => [vm],
    allResources: [vm],
    nodes: [],
    agents: [],
    storage: [],
    dockerHosts: [],
    containerRuntimes: [],
    pbsInstances: [],
    pmgInstances: [],
    guestDefaults: { cpu: 80 },
    nodeDefaults: {},
    pbsDefaults: {},
    agentDefaults: {},
    dockerDefaults: {},
    storageDefault: () => 85,
    pmgThresholds: () => ({}),
    backupDefaults: () => ({ enabled: false, warningDays: 7, criticalDays: 14 }),
    snapshotDefaults: () => ({ enabled: false, warningDays: 30, criticalDays: 45 }),
    dockerIgnoredPrefixes: () => [],
    guestDisableConnectivity: off,
    guestPoweredOffSeverity: () => 'warning',
    dockerDisableConnectivity: off,
    dockerPoweredOffSeverity: () => 'warning',
    overrides,
    setOverrides,
    rawOverridesConfig,
    setRawOverridesConfig,
    setHasUnsavedChanges: vi.fn(),
    setOpenEdit: (commit: (() => void) | null) => setOpenEdit(() => commit),
  } as unknown as ThresholdsTableProps;
  const { result: state } = renderHook(() => useThresholdsTableState(props));
  const typeCpu = (value: number) => {
    state.startEditing(ROW, { cpu: 80 }, { cpu: 80 }, '');
    state.setEditingThresholds({ cpu: value });
  };
  const row = () => state.guestsFlat().find((entry) => entry.id === ROW);
  /** What Save Changes sends for the VM. */
  const save = () => {
    openEdit()?.();
    return Object.values(rawOverridesConfig())[0];
  };
  return { state, typeCpu, row, save };
};

const cpu = { trigger: 70, clear: 65 };

describe('a switch pressed on a threshold row that is open', () => {
  it('turns alerts back on, moves, and keeps the limit that was typed', () => {
    const { state, typeCpu, row, save } = openThresholds({ disabled: true });
    typeCpu(70);
    state.toggleDisabled(ROW);
    expect(row()).toMatchObject({ disabled: false, thresholds: { cpu: 70 } });
    expect(save()).toEqual({ cpu });
  });

  it('turns alerts off, and on again when pressed twice', () => {
    const { state, typeCpu, row, save } = openThresholds();
    typeCpu(70);
    state.toggleDisabled(ROW);
    expect(row()?.disabled).toBe(true);
    expect(save()).toEqual({ cpu, disabled: true });
    state.toggleDisabled(ROW);
    expect(save()).toEqual({ cpu });
  });

  it('keeps an offline choice', () => {
    const { state, typeCpu, save } = openThresholds();
    typeCpu(70);
    state.setOfflineState(ROW, 'critical');
    expect(save()).toEqual({ cpu, poweredOffSeverity: 'critical' });
    typeCpu(70);
    state.setOfflineState(ROW, 'off');
    expect(save()).toEqual({ cpu, disableConnectivity: true });
  });

  it('is kept when the row leaves a filtered list', () => {
    const { state, typeCpu, save } = openThresholds({ disabled: true });
    state.setOverrideFilter('disabled');
    typeCpu(70);
    state.toggleDisabled(ROW);
    expect(save()).toEqual({ cpu });
  });
});
