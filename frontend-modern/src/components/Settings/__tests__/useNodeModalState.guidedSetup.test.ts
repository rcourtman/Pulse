import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createRoot } from 'solid-js';
import { NodesAPI } from '@/api/nodes';
import { copyToClipboard } from '@/utils/clipboard';
import type { NodeConfigWithStatus } from '@/types/nodes';
import { observeServerClockSample, resetServerClockOffset } from '@/utils/relativeTimeClock';
import { useNodeModalState, type NodeModalState } from '../useNodeModalState';

vi.mock('@/api/nodes', () => ({ NodesAPI: { getProxmoxSetupCommand: vi.fn() } }));
vi.mock('@/utils/clipboard', () => ({ copyToClipboard: vi.fn() }));
vi.mock('@/stores/tokenReveal', () => ({ showTokenReveal: vi.fn() }));

describe('useNodeModalState assisted setup', () => {
  let dispose: (() => void) | undefined;

  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(copyToClipboard).mockResolvedValue(true);
    vi.mocked(NodesAPI.getProxmoxSetupCommand).mockImplementation(
      async ({ type }) =>
        ({
          type,
          command: 'run-me',
          setupToken: 'secret',
          tokenHint: 'sec…',
          expires: Date.now() / 1000 + 300,
        }) as Awaited<ReturnType<typeof NodesAPI.getProxmoxSetupCommand>>,
    );
  });

  afterEach(() => dispose?.());

  const mount = (nodeType: 'pve' | 'pbs' | 'pmg', editingNode?: NodeConfigWithStatus) => {
    let state!: NodeModalState;
    dispose = createRoot((cleanup) => {
      state = useNodeModalState({
        isOpen: true,
        nodeType,
        editingNode,
        onClose: vi.fn(),
        onSave: vi.fn(),
      });
      return cleanup;
    });
    return state;
  };

  const lastSettings = () => vi.mocked(NodesAPI.getProxmoxSetupCommand).mock.lastCall?.[0].settings;

  it('sends every visible choice with the setup command', async () => {
    const state = mount('pve');
    state.updateField('host', 'https://pve1:8006');
    state.updateField('guestURL', ' https://pve.example.com ');
    state.updateField('monitorContainers', false);
    state.updateField('excludeNodes', 'pve3, pve4');

    await state.copyQuickSetupCommand('pve', true, 'Copied');

    expect(lastSettings()).toMatchObject({
      guestURL: 'https://pve.example.com',
      monitorVMs: true,
      monitorContainers: false,
      excludeNodes: ['pve3', 'pve4'],
    });
    expect(lastSettings()).not.toHaveProperty('verifySSL');
    expect(lastSettings()).not.toHaveProperty('fingerprint');
  });

  it('keeps saved-connection-only choices out of the setup command', async () => {
    const state = mount('pve');
    state.updateField('host', 'https://pve1:8006');
    state.updateField('monitorPhysicalDisks', true);
    state.updateField('physicalDiskAgentOnly', true);
    state.updateField('disableGuestAgentReads', true);

    await state.copyQuickSetupCommand('pve', true, 'Copied');

    // The setup token request rejects unknown fields.
    expect(lastSettings()).toMatchObject({ monitorPhysicalDisks: true });
    expect(lastSettings()).not.toHaveProperty('physicalDiskAgentOnly');
    expect(lastSettings()).not.toHaveProperty('disableGuestAgentReads');
  });

  it('asks for a new command when a choice changes after copying', async () => {
    const state = mount('pbs');
    state.updateField('host', 'https://pbs1:8007');
    await state.copyQuickSetupCommand('pbs', false, 'Copied');
    expect(state.quickSetupCommandReady()).toBe(true);

    state.updateField('monitorSyncJobs', false);
    expect(state.quickSetupCommandReady()).toBe(false);
    expect(state.quickSetupOutdated()).toBe(true);

    await state.copyQuickSetupCommand('pbs', false, 'Copied');
    expect(NodesAPI.getProxmoxSetupCommand).toHaveBeenCalledTimes(2);
    expect(lastSettings()).toMatchObject({ monitorSyncJobs: false });
    expect(state.quickSetupOutdated()).toBe(false);
  });

  it('asks for a new command when the backup source changes after copying', async () => {
    const state = mount('pve');
    state.updateField('host', 'https://pve1:8006');
    await state.copyQuickSetupCommand('pve', !state.pveBackupsFromPBS(), 'Copied');
    expect(NodesAPI.getProxmoxSetupCommand).toHaveBeenLastCalledWith(
      expect.objectContaining({ backupPerms: true }),
    );

    state.setPveBackupsFromPBS(true);
    expect(state.quickSetupCommandReady()).toBe(false);
    expect(state.quickSetupOutdated()).toBe(true);

    await state.copyQuickSetupCommand('pve', !state.pveBackupsFromPBS(), 'Copied');
    expect(NodesAPI.getProxmoxSetupCommand).toHaveBeenLastCalledWith(
      expect.objectContaining({ backupPerms: false }),
    );
    expect(state.quickSetupOutdated()).toBe(false);

    // An unrelated edit that changes nothing must not discard the new command.
    state.updateField('host', 'https://pve1:8006');
    expect(state.quickSetupOutdated()).toBe(false);
  });

  it.each([
    [-3_600_000, 2],
    [3_600_000, 1],
  ])(
    'reuses a setup command only while the server still accepts it (browser %i ms out)',
    async (skewMs, requests) => {
      const serverNow = Date.parse('2026-12-20T10:00:00Z');
      const now = vi.spyOn(Date, 'now').mockReturnValue(serverNow + skewMs);
      resetServerClockOffset();
      observeServerClockSample(serverNow);
      // Slow browser: a token that has run out. Fast browser: one still good.
      vi.mocked(NodesAPI.getProxmoxSetupCommand).mockResolvedValue({
        type: 'pve',
        command: 'run-me',
        setupToken: 'secret',
        tokenHint: 'sec…',
        expires: serverNow / 1000 + (requests === 2 ? -60 : 300),
      } as Awaited<ReturnType<typeof NodesAPI.getProxmoxSetupCommand>>);
      try {
        const state = mount('pve');
        state.updateField('host', 'https://pve1:8006');
        await state.copyQuickSetupCommand('pve', true, 'Copied');
        await state.copyQuickSetupCommand('pve', true, 'Copied');
        expect(NodesAPI.getProxmoxSetupCommand).toHaveBeenCalledTimes(requests);
      } finally {
        now.mockRestore();
        resetServerClockOffset();
      }
    },
  );

  it('is guided only while adding with an assisted token setup', () => {
    const state = mount('pve');
    expect(state.guidedSetupMode()).toBe('auto');
    state.updateField('setupMode', 'agent');
    expect(state.guidedSetupMode()).toBe('agent');
    state.updateField('setupMode', 'manual');
    expect(state.guidedSetupMode()).toBeNull();
    state.updateField('setupMode', 'auto');
    state.updateField('authType', 'password');
    expect(state.guidedSetupMode()).toBeNull();
    dispose?.();
    expect(mount('pmg').guidedSetupMode()).toBeNull();
  });

  it('leaves saved settings out of a repair command', async () => {
    const state = mount('pve', {
      id: 'pve-0',
      type: 'pve',
      name: 'pve1',
      host: 'https://pve1:8006',
      hasToken: true,
    } as NodeConfigWithStatus);
    expect(state.guidedSetupMode()).toBeNull();
    await state.copyQuickSetupCommand('pve', true, 'Copied');
    expect(lastSettings()).toBeUndefined();
  });
});
