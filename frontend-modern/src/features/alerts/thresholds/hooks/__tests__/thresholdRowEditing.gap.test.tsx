import { renderHook } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';

import type { ThresholdsTableProps } from '@/features/alerts/thresholds/types';
import { useAlertOverridesState } from '@/features/alerts/useAlertOverridesState';
import type { RawOverrideConfig } from '@/types/alerts';
import type { Resource } from '@/types/resource';

import { useThresholdsTableState } from '../useThresholdsTableState';

vi.mock('@solidjs/router', () => ({
  useLocation: () => ({ pathname: '/alerts/thresholds/proxmox', hash: '', search: '' }),
  useNavigate: () => vi.fn(),
}));

const guest = (vmid: number, name: string): Resource => ({
  id: `pve:node-1:${vmid}`,
  name,
  displayName: name,
  type: 'vm',
  status: 'online',
  platformId: 'pve',
  platformType: 'proxmox-pve',
  sourceType: 'api',
  lastSeen: 1,
  proxmox: { instance: 'pve', node: 'node-1', vmid },
});

const machine = {
  id: 'agent-1',
  name: 'nas',
  displayName: 'nas',
  type: 'agent',
  status: 'online',
  platformId: 'agent-1',
  platformType: 'agent',
  sourceType: 'agent',
  lastSeen: 1,
  agent: { agentId: 'agent-1' },
} as unknown as Resource;

const WEB = 'pve:node-1:101';
const guestDefaults = { cpu: 80, memory: 85, disk: 90 };

// The thresholds page as the alert settings wire it: saved overrides are read
// into rows, a row is edited, and the raw overrides are what a save sends.
function openThresholds(saved: Record<string, RawOverrideConfig>) {
  const resources = [guest(101, 'web'), guest(102, 'db'), machine];
  return renderHook(() => {
    const [unsaved, setUnsaved] = createSignal(false);
    const overrideState = useAlertOverridesState({
      allResources: () => resources,
      byType: (type) => resources.filter((resource) => resource.type === type),
      children: () => [],
      hasUnsavedChanges: unsaved,
      setOverviewOverrides: vi.fn(),
    });
    overrideState.replaceRawOverridesConfig(saved);
    const off = () => false;
    const props = {
      allGuests: overrideState.allGuests,
      allResources: resources,
      agents: overrideState.agentResources(),
      nodes: [],
      storage: [],
      dockerHosts: [],
      containerRuntimes: [],
      pbsInstances: [],
      pmgInstances: [],
      overrides: overrideState.overrides,
      setOverrides: overrideState.setOverrides,
      rawOverridesConfig: overrideState.rawOverridesConfig,
      setRawOverridesConfig: overrideState.setRawOverridesConfig,
      guestDefaults,
      agentDefaults: { cpu: 80, smartLifeWarning: 10 },
      nodeDefaults: {},
      pbsDefaults: {},
      dockerDefaults: {},
      storageDefault: () => 85,
      pmgThresholds: () => ({}),
      backupDefaults: () => ({ enabled: false, warningDays: 7, criticalDays: 14 }),
      snapshotDefaults: () => ({ enabled: false, warningDays: 30, criticalDays: 45 }),
      timeThresholds: () => ({}),
      metricTimeThresholds: () => ({}),
      dockerIgnoredPrefixes: () => [],
      ignoredGuestPrefixes: () => [],
      guestTagWhitelist: () => [],
      guestTagBlacklist: () => [],
      guestDisableConnectivity: off,
      guestPoweredOffSeverity: () => 'warning',
      dockerDisableConnectivity: off,
      dockerPoweredOffSeverity: () => 'warning',
      disableAllAgents: off,
      disableAllAgentsOffline: off,
      disableAllDockerContainers: off,
      disableAllDockerHosts: off,
      disableAllDockerHostsOffline: off,
      disableAllDockerServices: off,
      disableAllGuests: off,
      disableAllGuestsOffline: off,
      disableAllNodes: off,
      disableAllNodesOffline: off,
      disableAllPBS: off,
      disableAllPBSOffline: off,
      disableAllPMG: off,
      disableAllPMGOffline: off,
      disableAllStorage: off,
      setHasUnsavedChanges: setUnsaved,
    } as unknown as ThresholdsTableProps;
    const table = useThresholdsTableState(props);

    const openRow = (id: string) => {
      const row = [...table.guestsFlat(), ...table.agentsWithOverrides()].find(
        (entry) => entry.id === id,
      )!;
      table.startEditing(
        id,
        row.thresholds as Record<string, number | undefined>,
        row.defaults as Record<string, number | undefined>,
        row.note,
      );
    };
    const type = (values: Record<string, number>) =>
      table.setEditingThresholds({ ...table.editingThresholds(), ...values });
    return { ...table, openRow, type, saved: overrideState.rawOverridesConfig, unsaved };
  }).result;
}

describe('editing one row of the alert thresholds', () => {
  // The alerts switch sits in the row being edited. Guards against Save putting
  // the switch back: alerts the user turned on would never arrive.
  it('keeps alerts turned on in the open row when its limits are saved', () => {
    const page = openThresholds({ 'guest:pve:101': { disabled: true } });
    page.openRow(WEB);
    page.type({ cpu: 95 });
    page.toggleDisabled(WEB);
    page.saveEdit(WEB);
    expect(page.saved()).toEqual({ 'guest:pve:101': { cpu: { trigger: 95, clear: 90 } } });
  });

  it('keeps alerts turned off in the open row when its limits are saved', () => {
    const page = openThresholds({});
    page.openRow(WEB);
    page.type({ cpu: 95 });
    page.toggleDisabled(WEB);
    page.saveEdit(WEB);
    expect(page.saved()).toEqual({
      'guest:pve:101': { disabled: true, cpu: { trigger: 95, clear: 90 } },
    });
  });

  it('keeps an offline level chosen in the open row when its limits are saved', () => {
    const page = openThresholds({ 'guest:pve:101': { disableConnectivity: true } });
    page.openRow(WEB);
    page.type({ cpu: 95 });
    page.setOfflineState(WEB, 'critical');
    page.saveEdit(WEB);
    expect(page.saved()).toEqual({
      'guest:pve:101': { poweredOffSeverity: 'critical', cpu: { trigger: 95, clear: 90 } },
    });
  });

  // Guards against an edit reaching other machines, or dropping what the row
  // stores beside its limits.
  it('changes only the edited limit of the edited resource', () => {
    const db: RawOverrideConfig = {
      memory: { trigger: 97, clear: 92 },
      disabled: true,
      note: 'leave alone',
    };
    const web: RawOverrideConfig = {
      cpu: { trigger: 90, clear: 85 },
      memory: { trigger: 70, clear: 65 },
      disableConnectivity: true,
      note: 'nightly batch',
      backup: { enabled: true, warningDays: 2, criticalDays: 4 },
    };
    const page = openThresholds({ 'guest:pve:101': web, 'guest:pve:102': db });
    page.openRow(WEB);
    page.type({ cpu: 96 });
    page.saveEdit(WEB);
    expect(page.saved()).toEqual({
      'guest:pve:101': { ...web, cpu: { trigger: 96, clear: 91 } },
      'guest:pve:102': db,
    });
    expect(page.unsaved()).toBe(true);
  });

  // Guards against a guest pinned to today's default: once back at the default
  // it must follow later changes to it.
  it('drops a limit that is set back to the default', () => {
    const page = openThresholds({ 'guest:pve:101': { cpu: { trigger: 95, clear: 90 } } });
    page.openRow(WEB);
    page.type({ cpu: guestDefaults.cpu });
    page.saveEdit(WEB);
    expect(page.saved()).toEqual({});
  });

  // Overrides from before 6.0 are stored under other ids. Guards against Reset
  // removing only the current id and the old limit coming back.
  it('resets a guest whose override is stored under an older id', () => {
    const page = openThresholds({
      'pve-node-1-101': { cpu: { trigger: 95, clear: 90 } },
      'guest:pve:102': { cpu: { trigger: 91, clear: 86 } },
    });
    page.removeOverride(WEB);
    expect(page.saved()).toEqual({ 'guest:pve:102': { cpu: { trigger: 91, clear: 86 } } });
  });

  // Guards against Bulk Edit wiping what the selected guests already store, or
  // touching a guest that was not selected.
  it('bulk edit adds the chosen limit and keeps everything else', () => {
    const web: RawOverrideConfig = {
      memory: { trigger: 70, clear: 65 },
      disabled: true,
      disableConnectivity: true,
      note: 'nightly batch',
      backup: { enabled: true, warningDays: 2, criticalDays: 4 },
      snapshot: { enabled: true, warningDays: 5, criticalDays: 6 },
    };
    const db: RawOverrideConfig = { cpu: { trigger: 60, clear: 55 } };
    const page = openThresholds({ 'guest:pve:101': web, 'guest:pve:102': db });
    page.handleBulkEdit([WEB], ['CPU %']);
    page.handleSaveBulkEdit({ cpu: 93 });
    expect(page.saved()).toEqual({
      'guest:pve:101': { ...web, cpu: { trigger: 93, clear: 88 } },
      'guest:pve:102': db,
    });
    expect(page.unsaved()).toBe(true);
  });

  // A machine's SMART limits are plain numbers. Written as a trigger and clear
  // pair, the server refuses the whole settings save.
  it('keeps SMART limits of a machine as numbers when another limit is edited', () => {
    const page = openThresholds({ 'agent-1': { smartLifeWarning: 25 } });
    page.openRow('agent-1');
    page.type({ cpu: 95 });
    page.saveEdit('agent-1');
    expect(page.saved()).toEqual({
      'agent:agent-1': { cpu: { trigger: 95, clear: 90 }, smartLifeWarning: 25 },
    });

    page.handleBulkEdit(['agent-1'], ['CPU %']);
    page.handleSaveBulkEdit({ cpu: 96 });
    expect(page.saved()['agent:agent-1']?.smartLifeWarning).toBe(25);
  });
});
