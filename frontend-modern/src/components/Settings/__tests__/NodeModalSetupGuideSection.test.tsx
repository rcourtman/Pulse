import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { NodeModalNodeType, NodeModalSetupMode } from '@/utils/nodeModalPresentation';
import type { NodeModalState } from '../useNodeModalState';
import { NodeModalSetupGuideSection } from '../NodeModalSetupGuideSection';

const renderSetupGuide = (
  nodeType: NodeModalNodeType = 'pve',
  options: {
    isEditingExistingNode?: boolean;
    setupHandoffDisabled?: boolean;
    setupHandoffDisabledReason?: string;
    quickSetupCommandReady?: boolean;
    quickSetupUrl?: string;
    quickSetupTokenHint?: string;
  } = {},
) => {
  const copyCommand = vi.fn();
  const copyQuickSetupCommand = vi.fn();
  const Harness = () => {
    const [setupMode, setSetupMode] = createSignal<NodeModalSetupMode>('auto');
    const [agentInstallInsecure, setAgentInstallInsecure] = createSignal(false);
    const [agentInstallEnableCommands, setAgentInstallEnableCommands] = createSignal(false);
    const [agentInstallUrl, setAgentInstallUrl] = createSignal('');
    const [pveBackupsFromPBS, setPveBackupsFromPBS] = createSignal(false);
    const updateField = vi.fn((field: string, value: string | boolean | number) => {
      if (field === 'setupMode') {
        setSetupMode(value as NodeModalSetupMode);
      }
    });

    const state = {
      agentCommandError: () => null,
      agentInstallCommand: () => '',
      agentInstallEnableCommands,
      agentInstallInsecure,
      agentInstallUrl,
      copyCommand,
      copyProxmoxAgentInstallCommand: vi.fn(),
      copyQuickSetupCommand,
      downloadProxmoxSetupScript: vi.fn(),
      formData: () => ({ setupMode: setupMode(), host: '' }),
      isAdvancedSetupMode: () => setupMode() === 'manual',
      isEditingExistingNode: () => Boolean(options.isEditingExistingNode),
      loadingAgentCommand: () => false,
      pveBackupsFromPBS,
      quickSetupExpiry: () => null,
      quickSetupExpiryLabel: () => '',
      quickSetupCommandReady: () => Boolean(options.quickSetupCommandReady),
      quickSetupUrl: () => options.quickSetupUrl ?? '',
      quickSetupOutdated: () => false,
      quickSetupTokenHint: () => options.quickSetupTokenHint ?? '',
      setAgentInstallEnableCommands,
      setAgentInstallInsecure,
      setAgentInstallUrl,
      setPveBackupsFromPBS,
      updateField,
    } as unknown as NodeModalState;

    return (
      <NodeModalSetupGuideSection
        modalProps={
          {
            nodeType,
            setupHandoffDisabled:
              options.setupHandoffDisabled === undefined
                ? undefined
                : () => Boolean(options.setupHandoffDisabled),
            setupHandoffDisabledReason: options.setupHandoffDisabledReason,
          } as any
        }
        state={state}
      />
    );
  };

  render(() => <Harness />);
  return { copyCommand, copyQuickSetupCommand };
};

describe('NodeModalSetupGuideSection', () => {
  afterEach(() => cleanup());

  it('keeps Proxmox API inventory framed as the recommended least-privilege path', () => {
    renderSetupGuide('pve');

    expect(screen.getByText('Source strategy')).toBeInTheDocument();
    expect(screen.getByText('API inventory')).toBeInTheDocument();
    expect(screen.getByText(/Recommended least-privilege path/i)).toBeInTheDocument();
    expect(screen.getByText(/Recommended API inventory path/i)).toBeInTheDocument();
    expect(screen.getByText(/Docker inside Proxmox LXCs\?/i)).toBeInTheDocument();
    expect(screen.getByText(/API inventory alone does not run/i)).toBeInTheDocument();
    // Tab renamed from 'API Inventory' (internal term) to 'Connect via API'.
    expect(screen.getByRole('button', { name: /Connect via API/i })).toBeInTheDocument();
    expect(screen.queryByText('Manual API token')).not.toBeInTheDocument();
  });

  it('offers a read-only storage token on both assisted PVE paths', () => {
    const name = 'Pulse reads my backups from a PBS connection';
    const { copyQuickSetupCommand } = renderSetupGuide('pve');

    const choice = screen.getByRole('checkbox', { name });
    expect(choice).not.toBeChecked();
    expect(choice).toHaveAccessibleDescription(/not listed/i);
    expect(screen.getByText(/guest agent access \+ backup visibility/i)).toBeInTheDocument();
    fireEvent.click(screen.getByTitle('Copy command'));
    expect(copyQuickSetupCommand).toHaveBeenLastCalledWith('pve', true, expect.any(String));

    fireEvent.click(choice);
    expect(screen.queryByText(/\+ backup visibility/i)).not.toBeInTheDocument();
    fireEvent.click(screen.getByTitle('Copy command'));
    expect(copyQuickSetupCommand).toHaveBeenLastCalledWith('pve', false, expect.any(String));

    fireEvent.click(screen.getByRole('button', { name: /^Host Telemetry Agent$/i }));
    expect(screen.getByRole('checkbox', { name })).toBeChecked();
    expect(screen.queryByText(/Pulse reads backups from/)).not.toBeInTheDocument();
  });

  it('drops the storage admin command from manual setup once PBS supplies backups', () => {
    renderSetupGuide('pve');
    fireEvent.click(screen.getByRole('button', { name: /^Manual Token Setup$/i }));
    expect(screen.getAllByText(/PVEDatastoreAdmin/).length).toBeGreaterThan(1);

    const choice = screen.getByRole('checkbox', {
      name: 'Pulse reads my backups from a PBS connection',
    });
    fireEvent.click(choice);
    expect(screen.queryByText(/-role PVEDatastoreAdmin/)).not.toBeInTheDocument();
    expect(choice).toHaveAccessibleDescription(/Leaves out PVEDatastoreAdmin/);
  });

  it('does not offer the PVE storage choice for PBS', () => {
    renderSetupGuide('pbs');
    const name = 'Pulse reads my backups from a PBS connection';
    expect(screen.queryByRole('checkbox', { name })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /^Host Telemetry Agent$/i }));
    expect(screen.queryByRole('checkbox', { name })).not.toBeInTheDocument();
  });

  it('does not present the tokenless setup preview as a runnable command', () => {
    renderSetupGuide('pve', {
      quickSetupCommandReady: true,
      quickSetupTokenHint: 'set…123',
    });

    expect(screen.getByText('Credential-free command ready')).toBeInTheDocument();
    expect(
      screen.getByText(/Use Copy command to place the runnable command on your clipboard/i),
    ).toBeInTheDocument();
    expect(screen.getByText(/one-time setup token is shown separately/i)).toBeInTheDocument();
    expect(screen.queryByText(/curl -fsSL/i)).not.toBeInTheDocument();
    expect(screen.getByText('set…123')).toBeInTheDocument();
  });

  it.each([
    ['http://localhost:7655/api/setup-script', 1],
    ['http://192.0.2.10:7655/api/setup-script', 0],
  ])('warns about a command only this machine can use: %s', (quickSetupUrl, notes) => {
    for (const nodeType of ['pve', 'pbs'] as const) {
      renderSetupGuide(nodeType, { quickSetupCommandReady: true, quickSetupUrl });
      expect(screen.queryAllByText(/only works on the machine running Pulse/)).toHaveLength(notes);
      cleanup();
    }
  });

  it('keeps the root agent path explicit as optional full host telemetry', () => {
    renderSetupGuide('pve');

    fireEvent.click(screen.getByRole('button', { name: /^Host Telemetry Agent$/i }));

    expect(screen.getByText('Host telemetry agent')).toBeInTheDocument();
    expect(screen.getAllByText(/Optional full host telemetry/i).length).toBeGreaterThan(0);
    expect(screen.getAllByText(/Pulse Agent root service/i).length).toBeGreaterThan(0);
    expect(screen.getByText(/temperatures, SMART, ZFS, Ceph, and mdadm/i)).toBeInTheDocument();
    expect(screen.getByText(/Docker inside Proxmox LXCs:/i)).toBeInTheDocument();
    expect(
      screen.getAllByText(/does not grant remote\s+command authority/i).length,
    ).toBeGreaterThan(0);
    const commandAccess = screen.getByRole('checkbox', {
      name: /Allow Pulse to run commands on this host/i,
    });
    expect(commandAccess).not.toBeChecked();
    const connectionUrl = screen.getByLabelText('Connection URL (Agent → Pulse)');
    expect(connectionUrl).toHaveValue('');
    const tlsOverride = screen.getByRole('checkbox', {
      name: /Skip TLS certificate verification when downloading the installer/i,
    });
    expect(tlsOverride).not.toBeChecked();

    // All three pre-generation controls appear before the command copy button.
    const copyButton = screen.getByTitle('Copy command');
    expect(
      commandAccess.compareDocumentPosition(copyButton) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      connectionUrl.compareDocumentPosition(copyButton) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      tlsOverride.compareDocumentPosition(copyButton) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();

    fireEvent.input(connectionUrl, { target: { value: 'https://pulse.lan:7655' } });
    expect(connectionUrl).toHaveValue('https://pulse.lan:7655');

    fireEvent.click(commandAccess);
    expect(commandAccess).toBeChecked();
    expect(screen.getByText(/command-capable Proxmox VE credential/i)).toBeInTheDocument();
    expect(screen.getByText(/Mints a command-capable Pulse credential/i)).toBeInTheDocument();

    fireEvent.click(tlsOverride);
    expect(tlsOverride).toBeChecked();
    expect(screen.getByText('Discover Docker in LXC guests')).toBeInTheDocument();
    expect(
      screen.getByText('PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY=true'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('PULSE_PROXMOX_GUEST_DOCKER_INVENTORY_VMIDS=101,102'),
    ).toBeInTheDocument();
    expect(screen.getByText(/bounded/i)).toHaveTextContent(/pct exec/);
  });

  it('offers the same pre-generation controls on the PBS host telemetry agent flow', () => {
    renderSetupGuide('pbs');

    fireEvent.click(screen.getByRole('button', { name: /^Host Telemetry Agent$/i }));

    const commandAccess = screen.getByRole('checkbox', {
      name: /Allow Pulse to run commands on this host/i,
    });
    const connectionUrl = screen.getByLabelText('Connection URL (Agent → Pulse)');
    const tlsOverride = screen.getByRole('checkbox', {
      name: /Skip TLS certificate verification when downloading the installer/i,
    });
    const copyButton = screen.getByTitle('Copy to clipboard');

    expect(commandAccess).not.toBeChecked();
    expect(tlsOverride).not.toBeChecked();
    expect(
      commandAccess.compareDocumentPosition(copyButton) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      connectionUrl.compareDocumentPosition(copyButton) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      tlsOverride.compareDocumentPosition(copyButton) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();

    fireEvent.click(commandAccess);
    expect(commandAccess).toBeChecked();
    expect(
      screen.getByText(/command-capable Proxmox Backup Server credential/i),
    ).toBeInTheDocument();
  });

  it('labels manual setup as the advanced token escape hatch', () => {
    renderSetupGuide('pve');

    fireEvent.click(screen.getByRole('button', { name: /^Manual Token Setup$/i }));
    expect(screen.getByText('Manual API token')).toBeInTheDocument();
    expect(screen.getByText(/Advanced manual token setup/i)).toBeInTheDocument();
    expect(screen.getByText(/Advanced escape hatch: use this only when/i)).toBeInTheDocument();
    expect(
      screen.getByText(
        /Pulse does not grant VM\.GuestAgent\.FileRead by default because Proxmox cannot restrict it to a single path/i,
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText('pveum user token add pulse-monitor@pve pulse-token --privsep 1'),
    ).toBeInTheDocument();
    expect(screen.getByText(/token policy requires an expiration date/i)).toBeInTheDocument();
    expect(
      screen.getByText(/pveum aclmod \/ -token 'pulse-monitor@pve!pulse-token' -role PVEAuditor/),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        /pveum aclmod \/storage -token 'pulse-monitor@pve!pulse-token' -role PVEDatastoreAdmin/,
      ),
    ).toBeInTheDocument();
  });

  it('surfaces non-destructive repair guidance for existing Proxmox API sources', () => {
    renderSetupGuide('pve', { isEditingExistingNode: true });

    expect(screen.getByText('Existing source repair:')).toBeInTheDocument();
    expect(screen.getByText(/choose Audit\/Repair/i)).toBeInTheDocument();
    expect(screen.getByText(/without rotating the current API token/i)).toBeInTheDocument();
    expect(screen.getByText(/Choose Install\/Configure only when/i)).toBeInTheDocument();
  });

  it('applies the same API-first strategy language to PBS', () => {
    renderSetupGuide('pbs');

    expect(screen.getByText('API inventory')).toBeInTheDocument();
    expect(screen.getByText(/creates the Proxmox Backup Server API token/i)).toBeInTheDocument();
    expect(screen.getAllByText(/without installing a root agent/i).length).toBeGreaterThan(0);
  });

  it('lets a manual PBS token read sync jobs that use a remote', () => {
    renderSetupGuide('pbs');
    fireEvent.click(screen.getByRole('button', { name: /manual/i }));
    const text = (document.body.textContent ?? '').replace(/\s+/g, ' ');
    expect(text).toContain('acl update /remote RemoteAudit --auth-id pulse-monitor@pbs');
    expect(text).toContain(
      "acl update /remote RemoteAudit --auth-id 'pulse-monitor@pbs!pulse-token'",
    );
  });

  it('blocks guided setup handoff actions until an import plan is approved', () => {
    const reason = 'Approve the import plan before generating setup commands.';
    const { copyQuickSetupCommand } = renderSetupGuide('pve', {
      setupHandoffDisabled: true,
      setupHandoffDisabledReason: reason,
    });

    expect(screen.getByText(reason)).toBeInTheDocument();
    const copyButton = screen.getAllByTitle(reason)[0];
    expect(copyButton).toBeDisabled();

    fireEvent.click(copyButton);

    expect(copyQuickSetupCommand).not.toHaveBeenCalled();
  });

  it.each([
    ['pve' as const, /pveum user add pulse-monitor@pve/i],
    ['pbs' as const, /proxmox-backup-manager user create pulse-monitor@pbs/i],
  ])(
    'blocks %s manual token command copies until an import plan is approved',
    (nodeType, command) => {
      const reason = 'Approve the import plan before generating setup commands.';
      const { copyCommand } = renderSetupGuide(nodeType, {
        setupHandoffDisabled: true,
        setupHandoffDisabledReason: reason,
      });

      fireEvent.click(screen.getByRole('button', { name: /^Manual Token Setup$/i }));

      expect(screen.getByText(command)).toBeInTheDocument();
      const disabledCopyButtons = screen.getAllByTitle(reason);
      expect(disabledCopyButtons.length).toBeGreaterThanOrEqual(4);
      for (const button of disabledCopyButtons) {
        expect(button).toBeDisabled();
      }

      fireEvent.click(disabledCopyButtons[0]);

      expect(copyCommand).not.toHaveBeenCalled();
    },
  );

  it('says which setup method is chosen', () => {
    renderSetupGuide();
    const methods = within(screen.getByRole('group', { name: 'Setup method' }));
    const pressed = () =>
      methods.getAllByRole('button').filter((b) => b.getAttribute('aria-pressed') === 'true');
    expect(pressed()).toHaveLength(1);

    const other = methods
      .getAllByRole('button')
      .find((b) => b.getAttribute('aria-pressed') === 'false')!;
    fireEvent.click(other);
    expect(pressed()).toEqual([other]);
  });
});
