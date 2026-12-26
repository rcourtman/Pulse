import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { InfrastructurePlatformSettingsProps } from '@/components/Settings/proxmoxSettingsModel';
import type { NodeConfigWithStatus } from '@/types/nodes';
import { MonitoredSystemLedgerAPI } from '@/api/monitoredSystemLedger';
import { NodesAPI } from '@/api/nodes';
import { NodeCredentialSlot } from '../NodeCredentialSlot';

const importApprovalRequiredMessage =
  'Approve the import plan before generating setup commands or adding this source.';

const createSettings = (
  pbsNodes: Partial<NodeConfigWithStatus>[] = [],
): InfrastructurePlatformSettingsProps =>
  ({
    pbsNodes: () => pbsNodes,
    securityStatus: () => null,
    resolveTemperatureMonitoringEnabled: () => true,
    temperatureMonitoringLocked: () => false,
    savingTemperatureSetting: () => false,
    handleNodeTemperatureMonitoringChange: vi.fn().mockResolvedValue(undefined),
    handleTemperatureMonitoringChange: vi.fn().mockResolvedValue(undefined),
    saveNode: vi.fn().mockResolvedValue(true),
  }) as unknown as InfrastructurePlatformSettingsProps;

describe('NodeCredentialSlot', () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it('names only connected backup servers that supply backups beside the storage choice', async () => {
    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={createSettings([
          { name: 'pbs-main', status: 'connected' },
          { name: 'pbs-datastores-only', status: 'connected', monitorBackups: false },
          { name: 'pbs-down', status: 'disconnected' },
        ])}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    expect(await screen.findByText(/Pulse reads backups from/)).toHaveTextContent(
      'Pulse reads backups from pbs-main. Tick the box below',
    );
    expect(
      screen.getByRole('checkbox', { name: 'Pulse reads my backups from a PBS connection' }),
    ).not.toBeChecked();
  });

  it('syncs an untouched mounted editor to a refreshed node snapshot', async () => {
    const settings = createSettings();
    const initialNode = {
      id: 'pve-0',
      type: 'pve',
      name: 'homelab',
      host: 'https://pve1.local:8006',
      user: '',
      tokenName: 'root@pam!pulse',
      hasToken: true,
      verifySSL: false,
      status: 'connected',
    } as unknown as NodeConfigWithStatus;
    const [editingNode, setEditingNode] = createSignal(initialNode);

    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={settings}
        editingNode={editingNode()}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    expect(screen.getByLabelText(/^Endpoint URL/)).toHaveValue('https://pve1.local:8006');
    expect(screen.getByRole('checkbox', { name: 'Verify SSL certificate' })).not.toBeChecked();
    expect(screen.getByRole('status', { name: 'Form TLS policy' })).toHaveTextContent(
      'Certificate identity not verified',
    );

    setEditingNode({
      ...initialNode,
      host: 'https://pve1-refreshed.local:8006',
      verifySSL: true,
    } as NodeConfigWithStatus);

    await waitFor(() => {
      expect(screen.getByLabelText(/^Endpoint URL/)).toHaveValue(
        'https://pve1-refreshed.local:8006',
      );
      expect(screen.getByRole('checkbox', { name: 'Verify SSL certificate' })).toBeChecked();
      expect(screen.getByRole('status', { name: 'Form TLS policy' })).toHaveTextContent(
        'Trusted certificate chain required',
      );
    });
  });

  it('preserves unsaved connection edits across polls and saves to the refreshed edit target', async () => {
    const settings = createSettings();
    const onSaved = vi.fn();
    const initialNode = {
      id: 'pve-0',
      type: 'pve',
      name: 'homelab',
      host: 'https://pve1.local:8006',
      user: '',
      tokenName: 'root@pam!pulse',
      hasToken: true,
      verifySSL: true,
      fingerprint: 'ab'.repeat(32),
      status: 'connected',
    } as unknown as NodeConfigWithStatus;
    const [editingNode, setEditingNode] = createSignal(initialNode);

    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={settings}
        editingNode={editingNode()}
        onCancel={vi.fn()}
        onSaved={onSaved}
      />
    ));

    const endpoint = screen.getByLabelText(/^Endpoint URL/);
    const verifySSL = screen.getByRole('checkbox', { name: 'Verify SSL certificate' });
    fireEvent.input(endpoint, { target: { value: 'https://operator-edit.local:8006' } });
    fireEvent.click(verifySSL);
    expect(screen.getByRole('status', { name: 'Form TLS policy' })).toHaveTextContent(
      'Certificate fingerprint required',
    );

    for (let poll = 1; poll <= 2; poll += 1) {
      setEditingNode({
        ...initialNode,
        host: `https://server-poll-${poll}.local:8006`,
        fingerprint: 'cd'.repeat(32),
      });
      await waitFor(() => {
        expect(screen.getByLabelText(/^Endpoint URL/)).toBe(endpoint);
        expect(endpoint).toHaveValue('https://operator-edit.local:8006');
        expect(verifySSL).not.toBeChecked();
        expect(screen.getByLabelText('SSL Fingerprint (optional)')).toHaveValue('ab'.repeat(32));
        expect(screen.getByRole('status', { name: 'Form TLS policy' })).toHaveTextContent(
          'Certificate fingerprint required',
        );
      });
    }

    expect(settings.saveNode).not.toHaveBeenCalled();
    fireEvent.submit(endpoint.closest('form')!);
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(settings.saveNode).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        host: 'https://operator-edit.local:8006',
        verifySSL: false,
        fingerprint: 'ab'.repeat(32),
      }),
      editingNode(),
    );
  });

  it('keeps the selected authentication strategy across polls but resets for another node', async () => {
    const settings = createSettings();
    const initialNode = {
      id: 'pve-0',
      type: 'pve',
      name: 'homelab',
      host: 'https://pve1.local:8006',
      user: '',
      tokenName: 'root@pam!pulse',
      hasToken: true,
      verifySSL: true,
      status: 'connected',
    } as unknown as NodeConfigWithStatus;
    const [editingNode, setEditingNode] = createSignal(initialNode);

    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={settings}
        editingNode={editingNode()}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: /Setup scripts & host telemetry agent/i }));
    fireEvent.click(screen.getByRole('button', { name: /^Host Telemetry Agent$/i }));
    const agentPanel = screen.getByText('Host telemetry agent');
    for (let poll = 1; poll <= 2; poll += 1) {
      setEditingNode({ ...initialNode, host: `https://poll-${poll}.local:8006` });
      await waitFor(() => {
        expect(screen.getByText('Host telemetry agent')).toBe(agentPanel);
        expect(screen.getByLabelText(/^Endpoint URL/)).toHaveValue(initialNode.host);
      });
    }

    // A genuinely different edit target must not inherit the previous strategy.
    setEditingNode({ ...initialNode, id: 'pve-1', host: 'https://pve2.local:8006' });
    await waitFor(() => {
      expect(screen.queryByText('Host telemetry agent')).not.toBeInTheDocument();
      expect(screen.getByLabelText(/^Endpoint URL/)).toHaveValue('https://pve2.local:8006');
    });
    expect(settings.saveNode).not.toHaveBeenCalled();
  });

  it('discards an obsolete preview error after the endpoint changes', async () => {
    let rejectPreview!: (error: Error) => void;
    const pending = new Promise<never>((_, reject) => {
      rejectPreview = reject;
    });
    vi.spyOn(MonitoredSystemLedgerAPI, 'preview').mockReturnValueOnce(pending);
    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={createSettings()}
        prefillNode={{ name: 'tower', host: 'https://tower.local:8006' }}
        importCandidate={{
          kind: 'discovery',
          server: {
            type: 'pve',
            ip: '10.0.0.10',
            hostname: 'tower.local',
            port: 8006,
            version: '9.0',
          },
        }}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));
    fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }));
    fireEvent.input(screen.getByLabelText(/^Endpoint URL/), {
      target: { value: 'https://replacement.local:8006' },
    });
    rejectPreview(new Error('Obsolete endpoint failure'));
    await pending.catch(() => undefined);
    await waitFor(() => {
      expect(screen.queryByText('Obsolete endpoint failure')).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Preview impact' })).toBeEnabled();
    });
  });

  it('asks for the endpoint first and names the node from it', () => {
    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={createSettings()}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    expect(screen.getByText('API address and name')).toBeInTheDocument();
    const endpoint = screen.getByLabelText(/^Endpoint URL/);
    const name = screen.getByLabelText(/^Node Name/);
    expect(endpoint.compareDocumentPosition(name) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(endpoint).toBeRequired();
    expect(name).not.toBeRequired();
    expect(screen.queryByText(/must be unique/)).not.toBeInTheDocument();

    fireEvent.input(endpoint, { target: { value: 'https://pve1.local:8006' } });
    expect(name).toHaveValue('pve1.local');

    fireEvent.input(name, { target: { value: 'Rack A' } });
    fireEvent.input(endpoint, { target: { value: 'https://pve2.local:8006' } });
    expect(name).toHaveValue('Rack A');
  });

  it('shows reported cluster membership without claiming wider access or a save', async () => {
    const settings = createSettings();
    const testConnection = vi.spyOn(NodesAPI, 'testConnection').mockResolvedValue({
      status: 'success',
      message: 'Nodes reported: 2. Polling not tested.',
      isCluster: true,
      nodeCount: 2,
      clusterNodeCount: 2,
    });
    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={settings}
        prefillNode={{ type: 'pve', host: 'https://cluster.example.test:8006' }}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Manual Token Setup' }));
    fireEvent.input(screen.getByLabelText(/^Token ID/), {
      target: { value: 'fixture@pve!pulse' },
    });
    fireEvent.input(screen.getByLabelText(/^Token Value/), {
      target: { value: 'fixture-token' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Test connection' }));

    expect(await screen.findByText(/Nodes reported: 2/)).toBeVisible();
    expect(screen.getByText(/Cluster detected.*Peer access unconfirmed/)).toHaveTextContent(
      'Not saved.',
    );
    expect(screen.getByRole('checkbox', { name: 'Verify SSL certificate' })).toBeChecked();
    expect(screen.getByRole('button', { name: 'Add node' })).toBeEnabled();
    expect(testConnection).toHaveBeenCalledOnce();
    expect(settings.saveNode).not.toHaveBeenCalled();
  });

  it('keeps the edited Token ID while asking for its value instead of testing the saved ID', async () => {
    const settings = createSettings();
    const savedProbe = vi
      .spyOn(NodesAPI, 'testExistingNode')
      .mockResolvedValue({ status: 'success' });
    const draftProbe = vi.spyOn(NodesAPI, 'testConnection').mockResolvedValue({
      status: 'success',
      message: 'Draft endpoint answered',
    });
    const node = {
      id: 'pve-saved',
      type: 'pve',
      name: 'Fixture PVE',
      host: 'https://pve.example.test:8006',
      tokenName: 'fixture@pve!saved',
      hasToken: true,
      verifySSL: true,
      status: 'connected',
    } as NodeConfigWithStatus;
    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={settings}
        editingNode={node}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: /Setup scripts & host telemetry agent/i }));
    fireEvent.click(screen.getByRole('button', { name: 'Manual Token Setup' }));
    const tokenId = screen.getByLabelText(/^Token ID/);
    fireEvent.input(tokenId, { target: { value: 'fixture@pve!narrow' } });
    const test = screen.getByRole('button', { name: 'Test connection' });
    fireEvent.click(test);

    const result = screen.getByRole('status', { name: 'Connection test result' });
    expect(result).toBeVisible();
    expect(result).toHaveTextContent('Test needs a token value.');
    expect(tokenId).toHaveValue('fixture@pve!narrow');
    expect(savedProbe).not.toHaveBeenCalled();
    expect(draftProbe).not.toHaveBeenCalled();

    fireEvent.input(screen.getByLabelText(/^Token Value/), {
      target: { value: 'fixture-only-secret' },
    });
    expect(result).not.toBeInTheDocument();
    fireEvent.click(test);

    await waitFor(() =>
      expect(screen.getByRole('status', { name: 'Connection test result' })).toHaveTextContent(
        'Draft endpoint answered',
      ),
    );
    expect(draftProbe).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        tokenName: 'fixture@pve!narrow',
        tokenValue: 'fixture-only-secret',
        verifySSL: true,
      }),
    );
    expect(savedProbe).not.toHaveBeenCalled();
    expect(settings.saveNode).not.toHaveBeenCalled();
  });

  it('requires candidate import plan approval before guided setup handoff or manual save', () => {
    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={createSettings()}
        prefillNode={{
          type: 'pve',
          name: 'tower',
          host: 'https://tower.local:8006',
        }}
        importCandidate={{
          kind: 'discovery',
          server: {
            type: 'pve',
            ip: '10.0.0.10',
            hostname: 'tower.local',
            port: 8006,
            version: 'Proxmox VE',
            release: '9.0',
          },
        }}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    expect(screen.getByText('Candidate import plan')).toBeInTheDocument();
    expect(screen.getByText('Proxmox VE 9.0')).toBeInTheDocument();

    const blockedSetupButton = screen.getAllByTitle(importApprovalRequiredMessage)[0];
    expect(blockedSetupButton).toBeDisabled();

    fireEvent.click(screen.getByLabelText(/Approve this import plan/i));

    expect(screen.getByTitle('Copy command')).not.toBeDisabled();

    fireEvent.click(screen.getByRole('button', { name: /^Manual Token Setup$/i }));

    const addButton = screen.getByRole('button', { name: 'Add node' });
    expect(addButton).toBeDisabled();

    fireEvent.click(screen.getByLabelText(/Approve this import plan/i));

    expect(addButton).not.toBeDisabled();
  });

  it('lets the user set a per-member connection address on an existing cluster', async () => {
    const settings = createSettings();
    const editingNode = {
      id: 'pve-0',
      type: 'pve',
      name: 'homelab',
      host: 'https://pve1.local:8006',
      user: '',
      tokenName: 'root@pam!pulse',
      hasToken: true,
      verifySSL: true,
      monitorVMs: true,
      monitorContainers: true,
      monitorStorage: true,
      monitorBackups: true,
      monitorPhysicalDisks: true,
      status: 'connected',
      isCluster: true,
      clusterName: 'homelab',
      clusterEndpoints: [
        {
          nodeId: 'node/pve1',
          nodeName: 'pve1',
          host: 'https://pve1.local:8006',
          ip: '10.0.0.1',
          online: true,
          lastSeen: '',
        },
        {
          nodeId: 'node/pve2',
          nodeName: 'pve2',
          host: 'https://pve2.local:8006',
          ip: '192.168.100.2',
          ipOverride: '10.0.0.2',
          online: true,
          lastSeen: '',
          pulseReachable: false,
          pulseError: 'connection refused',
        },
      ],
    } as unknown as NodeConfigWithStatus;

    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={settings}
        editingNode={editingNode}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    expect(screen.getByText('Cluster members')).toBeInTheDocument();
    expect(screen.getByText(/Unreachable — details/, { selector: 'summary' })).toHaveTextContent(
      'Unreachable — details for pve2',
    );

    const pve1Input = screen.getByLabelText('Connection address for pve1') as HTMLInputElement;
    const pve2Input = screen.getByLabelText('Connection address for pve2') as HTMLInputElement;
    expect(pve1Input.value).toBe('');
    expect(pve2Input.value).toBe('10.0.0.2');

    fireEvent.input(pve1Input, { target: { value: '10.0.0.11' } });
    fireEvent.submit(pve1Input.closest('form')!);

    await vi.waitFor(() => {
      expect(settings.saveNode).toHaveBeenCalledTimes(1);
    });
    const payload = vi.mocked(settings.saveNode).mock.calls[0][0];
    expect(payload).toMatchObject({
      clusterEndpointOverrides: [{ nodeName: 'pve1', ipOverride: '10.0.0.11' }],
    });
  });

  it('omits clusterEndpointOverrides when no member address changed', async () => {
    const settings = createSettings();
    const editingNode = {
      id: 'pve-0',
      type: 'pve',
      name: 'homelab',
      host: 'https://pve1.local:8006',
      user: '',
      tokenName: 'root@pam!pulse',
      hasToken: true,
      verifySSL: true,
      status: 'connected',
      isCluster: true,
      clusterName: 'homelab',
      clusterEndpoints: [
        {
          nodeId: 'node/pve2',
          nodeName: 'pve2',
          host: 'https://pve2.local:8006',
          ip: '192.168.100.2',
          ipOverride: '10.0.0.2',
          online: true,
          lastSeen: '',
        },
      ],
    } as unknown as NodeConfigWithStatus;

    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={settings}
        editingNode={editingNode}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: /Cluster members \(1\)/i }));
    const input = screen.getByLabelText('Connection address for pve2') as HTMLInputElement;
    fireEvent.submit(input.closest('form')!);

    await vi.waitFor(() => {
      expect(settings.saveNode).toHaveBeenCalledTimes(1);
    });
    const payload = vi.mocked(settings.saveNode).mock.calls[0][0];
    expect(payload).not.toHaveProperty('clusterEndpointOverrides');
  });

  it('saves a standalone PVE rename to the original connection after a poll', async () => {
    const settings = createSettings();
    const onSaved = vi.fn();
    const editingNode = {
      id: 'pve-0',
      type: 'pve',
      name: 'homelab',
      host: 'https://pve1.local:8006',
      user: '',
      tokenName: 'root@pam!pulse',
      hasToken: true,
      verifySSL: true,
      status: 'connected',
    } as unknown as NodeConfigWithStatus;

    const [node, setNode] = createSignal(editingNode);

    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={settings}
        editingNode={node()}
        onCancel={vi.fn()}
        onSaved={onSaved}
      />
    ));

    const name = screen.getByLabelText(/^Node Name/);
    fireEvent.input(name, { target: { value: 'renamed-connection' } });
    setNode({ ...editingNode, name: 'server-refresh' });
    await waitFor(() => {
      expect(screen.getByLabelText(/^Node Name/)).toBe(name);
      expect(name).toHaveValue('renamed-connection');
    });
    expect(settings.saveNode).not.toHaveBeenCalled();

    fireEvent.submit(screen.getByRole('button', { name: 'Save changes' }).closest('form')!);

    await vi.waitFor(() => {
      expect(settings.saveNode).toHaveBeenCalledTimes(1);
    });
    expect(settings.saveNode).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ name: 'renamed-connection', host: editingNode.host }),
      node(),
    );
    expect(node().id).toBe('pve-0');
    await vi.waitFor(() => {
      expect(onSaved).toHaveBeenCalledTimes(1);
    });
  });

  it('explains PBS exclusions and preserves the patterns when Datastores is turned off', async () => {
    const settings = createSettings();
    const editingNode = {
      id: 'pbs-0',
      type: 'pbs',
      name: 'backup',
      host: 'https://pbs.local:8007',
      user: '',
      tokenName: 'root@pam!pulse',
      hasToken: true,
      verifySSL: true,
      monitorDatastores: true,
      monitorSyncJobs: true,
      monitorVerifyJobs: true,
      monitorPruneJobs: true,
      monitorGarbageJobs: true,
      excludeDatastores: ['archive-*'],
      status: 'connected',
    } as unknown as NodeConfigWithStatus;

    render(() => (
      <NodeCredentialSlot
        nodeType="pbs"
        settings={settings}
        editingNode={editingNode}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    const input = screen.getByLabelText('Excluded datastores (optional)') as HTMLInputElement;
    expect(input.value).toBe('archive-*');
    expect(input).toHaveAccessibleDescription(
      /Matching stores and their snapshots are not monitored, even when mounted.*name\*\s*, \*name\s*, \*name\*\s*\. Matches ignore case/,
    );

    fireEvent.input(input, { target: { value: 'exthdd*, *removable*, exact-store' } });
    const datastores = screen.getByRole('checkbox', { name: /^Datastores / });
    fireEvent.click(datastores);
    expect(screen.queryByLabelText('Excluded datastores (optional)')).not.toBeInTheDocument();
    expect(datastores).toHaveAccessibleDescription(
      'Saving with Datastores off keeps your exclusion list.',
    );
    fireEvent.click(datastores);
    expect(screen.getByLabelText('Excluded datastores (optional)')).toHaveValue(
      'exthdd*, *removable*, exact-store',
    );
    fireEvent.click(datastores);
    fireEvent.submit(datastores.closest('form')!);

    await vi.waitFor(() => {
      expect(settings.saveNode).toHaveBeenCalledTimes(1);
    });
    expect(vi.mocked(settings.saveNode).mock.calls[0][0]).toMatchObject({
      monitorDatastores: false,
      excludeDatastores: ['exthdd*', '*removable*', 'exact-store'],
    });
  });

  it('keeps the editor open when the save fails', async () => {
    const settings = createSettings();
    vi.mocked(settings.saveNode).mockResolvedValue(false);
    const onSaved = vi.fn();
    const editingNode = {
      id: 'pve-0',
      type: 'pve',
      name: 'homelab',
      host: 'https://pve1.local:8006',
      user: '',
      tokenName: 'root@pam!pulse',
      hasToken: true,
      verifySSL: true,
      status: 'connected',
    } as unknown as NodeConfigWithStatus;

    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={settings}
        editingNode={editingNode}
        onCancel={vi.fn()}
        onSaved={onSaved}
      />
    ));

    fireEvent.submit(screen.getByRole('button', { name: 'Save changes' }).closest('form')!);

    await vi.waitFor(() => {
      expect(settings.saveNode).toHaveBeenCalledTimes(1);
    });
    expect(onSaved).not.toHaveBeenCalled();
  });

  it('edits PVE cluster node filters and reflects excluded members live before saving', async () => {
    const settings = createSettings();
    const editingNode = {
      id: 'pve-0',
      type: 'pve',
      name: 'shared-cluster',
      host: 'https://pve1.local:8006',
      user: '',
      tokenName: 'dept@pve!monitor',
      hasToken: true,
      verifySSL: true,
      monitorVMs: true,
      monitorContainers: true,
      monitorStorage: true,
      monitorBackups: true,
      monitorPhysicalDisks: false,
      includeNodes: ['pve1', 'pve2'],
      excludeNodes: [],
      status: 'connected',
      isCluster: true,
      clusterName: 'shared-cluster',
      clusterEndpoints: [
        {
          nodeId: 'node/pve1',
          nodeName: 'pve1',
          host: 'https://pve1.local:8006',
          ip: '10.0.0.1',
          online: true,
          lastSeen: '',
          pulseReachable: true,
        },
        {
          nodeId: 'node/pve2',
          nodeName: 'pve2',
          host: 'https://pve2.local:8006',
          ip: '10.0.0.2',
          online: true,
          lastSeen: '',
          pulseReachable: true,
        },
        {
          nodeId: 'node/pve3',
          nodeName: 'pve3',
          host: 'https://pve3.local:8006',
          ip: '10.0.0.3',
          online: true,
          lastSeen: '',
          pulseReachable: false,
          pulseError: 'Authentication failed - check API token or credentials',
        },
      ],
    } as unknown as NodeConfigWithStatus;

    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={settings}
        editingNode={editingNode}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    expect(screen.getAllByText('Excluded from polling')).toHaveLength(1);
    const includeInput = screen.getByLabelText(
      'Included cluster nodes (optional)',
    ) as HTMLInputElement;
    const excludeInput = screen.getByLabelText(
      'Excluded cluster nodes (optional)',
    ) as HTMLInputElement;
    expect(includeInput.value).toBe('pve1, pve2');
    expect(excludeInput.value).toBe('');

    fireEvent.input(excludeInput, { target: { value: 'pve3, pve2' } });
    expect(screen.getAllByText('Excluded from polling')).toHaveLength(2);
    expect(
      screen.getByText('Monitoring 1 of 3 discovered cluster members: pve1 (skipping pve2, pve3).'),
    ).toBeVisible();

    fireEvent.submit(includeInput.closest('form')!);
    await vi.waitFor(() => {
      expect(settings.saveNode).toHaveBeenCalledTimes(1);
    });
    expect(vi.mocked(settings.saveNode).mock.calls[0][0]).toMatchObject({
      type: 'pve',
      includeNodes: ['pve1', 'pve2'],
      excludeNodes: ['pve3', 'pve2'],
    });
  });

  it('selects and clears a per-connection API polling route (proxyAgentId) on PVE and PBS edits', async () => {
    const settings = createSettings();
    const editingNode = {
      id: 'pve-0',
      type: 'pve',
      name: 'remote-pve',
      host: 'https://192.168.10.20:8006',
      user: 'pulse-monitor@pve',
      tokenName: 'pulse-monitor@pve!pulse',
      hasToken: true,
      verifySSL: true,
      monitorVMs: true,
      monitorContainers: true,
      monitorStorage: true,
      monitorBackups: true,
      monitorPhysicalDisks: false,
      status: 'connected',
    } as unknown as NodeConfigWithStatus;

    const [available, setAvailable] = createSignal(true);
    render(() => (
      <NodeCredentialSlot
        nodeType="pve"
        settings={settings}
        editingNode={editingNode}
        proxyAgentOptions={
          available()
            ? [
                { id: 'agent-remote-pve', label: 'remote-pve', state: 'active', paired: true },
                { id: 'agent-stale', label: 'edge-stale', state: 'stale', paired: false },
              ]
            : []
        }
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    const routeSelect = screen.getByLabelText('API polling route') as HTMLSelectElement;
    expect(routeSelect.value).toBe('');
    expect(screen.queryByRole('status', { name: 'Agent proxy polling route' })).toBeNull();

    fireEvent.change(routeSelect, { target: { value: 'agent-remote-pve' } });
    setAvailable(false);
    await Promise.resolve();
    expect(routeSelect.value).toBe('agent-remote-pve');
    expect(screen.getByRole('status', { name: 'Agent proxy polling route' })).toHaveTextContent(
      'Selected proxy: agent-remote-pve — agent not currently reporting',
    );
    setAvailable(true);
    expect(screen.getByRole('status', { name: 'Agent proxy polling route' })).toHaveTextContent(
      'Selected proxy: remote-pve — agent reporting',
    );
    expect(screen.getByRole('status', { name: 'Agent proxy polling route' })).toHaveTextContent(
      '/var/lib/pulse-agent/proxmox-pve-proxy.json',
    );

    fireEvent.submit(routeSelect.closest('form')!);
    await vi.waitFor(() => {
      expect(settings.saveNode).toHaveBeenCalledTimes(1);
    });
    expect(vi.mocked(settings.saveNode).mock.calls[0][0]).toMatchObject({
      type: 'pve',
      proxyAgentId: 'agent-remote-pve',
    });

    cleanup();
    const pbsSettings = createSettings();
    const proxiedPbs = {
      id: 'pbs-0',
      type: 'pbs',
      name: 'remote-pbs',
      host: 'https://192.168.10.21:8007',
      user: 'pulse@pbs',
      hasToken: false,
      verifySSL: true,
      monitorDatastores: true,
      monitorSyncJobs: true,
      monitorVerifyJobs: true,
      monitorPruneJobs: true,
      monitorGarbageJobs: true,
      excludeDatastores: [],
      proxyAgentId: 'agent-offline-pbs',
      status: 'connected',
    } as unknown as NodeConfigWithStatus;

    render(() => (
      <NodeCredentialSlot
        nodeType="pbs"
        settings={pbsSettings}
        editingNode={proxiedPbs}
        proxyAgentOptions={[]}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    const pbsSelect = screen.getByLabelText('API polling route') as HTMLSelectElement;
    expect(pbsSelect.value).toBe('agent-offline-pbs');
    expect(screen.getByRole('status', { name: 'Agent proxy polling route' })).toHaveTextContent(
      'agent not currently reporting',
    );
    expect(screen.getByRole('status', { name: 'Agent proxy polling route' })).toHaveTextContent(
      '/var/lib/pulse-agent/proxmox-pbs-proxy.json',
    );

    fireEvent.change(pbsSelect, { target: { value: '' } });
    fireEvent.submit(pbsSelect.closest('form')!);
    await vi.waitFor(() => {
      expect(pbsSettings.saveNode).toHaveBeenCalledTimes(1);
    });
    expect(vi.mocked(pbsSettings.saveNode).mock.calls[0][0]).toMatchObject({
      type: 'pbs',
      proxyAgentId: '',
    });
  });
});
