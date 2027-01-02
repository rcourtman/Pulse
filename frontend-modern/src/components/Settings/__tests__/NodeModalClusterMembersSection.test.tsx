import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal, type Setter } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { NodesAPI } from '@/api/nodes';
import type { ClusterEndpoint, NodeConfig } from '@/types/nodes';
import { NodeModalClusterMembersSection } from '../NodeModalClusterMembersSection';
import type { NodeModalProps } from '../nodeModalModel';
import { useNodeModalState } from '../useNodeModalState';

const trustReason =
  'TLS trust conflict - equivalent endpoint URLs have different saved fingerprints; independently verify and reconcile saved trust';

const member = (overrides: Partial<ClusterEndpoint> = {}): ClusterEndpoint => ({
  nodeId: 'node/member',
  nodeIdentity: 'member-identity',
  nodeName: 'member',
  host: 'https://member.example.invalid:8006',
  ip: '192.0.2.2',
  online: true,
  lastSeen: '2026-10-14T14:00:00Z',
  pulseReachable: false,
  pulseError: trustReason,
  ...overrides,
});

const cluster = (
  endpoints: ClusterEndpoint[],
  filters: { includeNodes?: string[]; excludeNodes?: string[] } = {},
): NodeConfig => ({
  id: 'fixture-cluster',
  type: 'pve',
  name: 'Fixture cluster',
  host: 'https://primary.example.invalid:8006',
  user: 'fixture@pve',
  hasToken: true,
  tokenName: 'fixture@pve!monitoring',
  verifySSL: true,
  monitorVMs: true,
  monitorContainers: true,
  monitorStorage: true,
  monitorBackups: true,
  monitorPhysicalDisks: false,
  isCluster: true,
  clusterEndpoints: endpoints,
  ...filters,
});

function renderMembers(
  endpoints = [member()],
  options: {
    defaultCollapsedWhenHealthy?: boolean;
    includeNodes?: string[];
    excludeNodes?: string[];
  } = {},
) {
  const onSave = vi.fn();
  const fetch = vi.fn();
  vi.stubGlobal('fetch', fetch);
  let setNode!: Setter<NodeConfig>;
  const Harness = () => {
    const [node, updateNode] = createSignal(
      cluster(endpoints, {
        includeNodes: options.includeNodes,
        excludeNodes: options.excludeNodes,
      }),
    );
    setNode = updateNode;
    const modalProps: NodeModalProps = {
      isOpen: true,
      nodeType: 'pve',
      get editingNode() {
        return node();
      },
      onClose: vi.fn(),
      onSave,
    };
    const state = useNodeModalState(modalProps);
    return (
      <form onSubmit={state.handleSubmit}>
        <NodeModalClusterMembersSection
          modalProps={modalProps}
          state={state}
          defaultCollapsedWhenHealthy={options.defaultCollapsedWhenHealthy}
        />
        <button type="submit">Save fixture</button>
      </form>
    );
  };
  const view = render(() => <Harness />);
  return { ...view, fetch, onSave, setNode };
}

describe('Cluster member connection diagnostics', () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('names a failed TLS check and retains the actual trust conflict', () => {
    const { container, fetch, onSave } = renderMembers();
    const summary = container.querySelector('summary')!;
    expect(summary.tagName).toBe('SUMMARY');
    expect(summary.parentElement?.tagName).toBe('DETAILS');
    expect(summary).toHaveTextContent('TLS check failed — details for member');
    expect(summary).not.toHaveAttribute('title');
    expect(screen.getByText(trustReason).tagName).toBe('P');
    expect(screen.getByText('Discovered: member.example.invalid:8006 (192.0.2.2)')).toBeVisible();
    // Native keyboard/touch activation and collapsed accessibility are checked
    // in real browsers, not emulated by jsdom.
    expect(summary.parentElement).not.toHaveAttribute('open');
    expect(fetch).not.toHaveBeenCalled();
    expect(onSave).not.toHaveBeenCalled();
  });

  it('keeps an ambiguous access failure distinct from a refused connection and a slow read', () => {
    const { container, fetch, onSave } = renderMembers([
      member({ pulseError: 'Authentication failed - check API token or credentials' }),
      member({
        nodeName: 'refused',
        pulseError:
          'Proxmox API endpoint unavailable during cluster discovery (connection refused)',
      }),
      member({
        nodeName: 'slow',
        pulseError:
          'Request timed out - storage API slow (check for unreachable PBS/NFS/Ceph backends)',
      }),
    ]);

    const [access, refused, slow] = container.querySelectorAll('summary');
    expect(access).toHaveTextContent('API access failed — details for member');
    expect(access.parentElement).toHaveTextContent(
      'Check saved credentials and read access for intended nodes only.',
    );
    expect(refused).toHaveTextContent('Unreachable — details for refused');
    expect(refused.parentElement).toHaveTextContent('connection refused');
    expect(slow).toHaveTextContent('API check timed out — details for slow');
    expect(slow.parentElement).toHaveTextContent('storage API slow');
    expect(fetch).not.toHaveBeenCalled();
    expect(onSave).not.toHaveBeenCalled();
  });

  it.each([undefined, null, true])(
    'does not mislabel reachability %s as a failed connection',
    (reachable) => {
      const { container } = renderMembers([member({ pulseReachable: reachable })]);
      expect(container.querySelector('details')).not.toBeInTheDocument();
      expect(screen.queryByText(trustReason)).not.toBeInTheDocument();
      expect(
        screen.getByText(
          reachable === true ? 'Last Pulse API check: reachable' : 'No Pulse API check recorded',
        ),
      ).toBeVisible();
    },
  );

  it('distinguishes a new address draft from the saved API check without hiding the failure', () => {
    const { fetch, onSave } = renderMembers([
      member({
        ipOverride: 'old-member.example.invalid',
        tlsEndpoint: 'https://old-member.example.invalid:8006',
      }),
    ]);
    const address = screen.getByLabelText('Connection address for member');

    // A space added to the saved spelling won't change the submitted value.
    fireEvent.input(address, { target: { value: 'old-member.example.invalid ' } });
    expect(address).not.toHaveAccessibleDescription();

    for (const value of ['new-member.example.invalid:8443', '']) {
      fireEvent.input(address, { target: { value } });
      expect(address).toHaveAccessibleDescription(
        'Draft only. API checks shown are for the saved address.',
      );
      expect(screen.getByText('TLS check failed — details')).toBeVisible();
      expect(
        screen.getByText('TLS endpoint: https://old-member.example.invalid:8006'),
      ).toBeVisible();
    }

    fireEvent.input(address, { target: { value: 'old-member.example.invalid' } });
    expect(address).not.toHaveAccessibleDescription();
    expect(fetch).not.toHaveBeenCalled();
    expect(onSave).not.toHaveBeenCalled();
  });

  it('keeps previous evidence readable but blocks that member’s TLS actions until readback', () => {
    const { fetch, setNode } = renderMembers([
      member({
        awaitingAddressReadback: true,
        ipOverride: 'new-member.example.invalid',
        tlsEndpoint: 'https://old-member.example.invalid:8006',
        fingerprint: 'previous-pin',
      }),
      member({ nodeName: 'sibling', tlsEndpoint: 'https://sibling.example.invalid:8006' }),
    ]);
    const address = screen.getByLabelText('Connection address for member');
    const test = () => screen.getByRole('button', { name: 'Test TLS for member' });
    expect(address).toHaveValue('new-member.example.invalid');
    expect(address).toHaveAccessibleDescription(/Address change saved.*confirm the endpoint/);
    expect(screen.getByText('Previous check: TLS check failed — details')).toBeVisible();
    expect(
      screen.getByText('Previous TLS endpoint: https://old-member.example.invalid:8006'),
    ).toBeVisible();
    expect(
      screen.getByRole('textbox', { name: 'Certificate fingerprint for member' }),
    ).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Use CA validation for member' })).toBeDisabled();
    expect(test()).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Test TLS for sibling' })).toBeEnabled();
    expect(fetch).not.toHaveBeenCalled();

    setNode(
      cluster([
        member({
          ipOverride: 'new-member.example.invalid',
          tlsEndpoint: 'https://new-member.example.invalid:8006',
          pulseReachable: undefined,
          pulseError: undefined,
        }),
      ]),
    );
    expect(screen.getByText('No Pulse API check recorded')).toBeVisible();
    expect(
      screen.queryByText('Previous check: TLS check failed — details'),
    ).not.toBeInTheDocument();
    expect(screen.getByText('TLS endpoint: https://new-member.example.invalid:8006')).toBeVisible();
    expect(test()).toBeEnabled();
    expect(fetch).not.toHaveBeenCalled();
  });

  it.each([undefined, ''])('keeps a usable generic explanation when the error is %s', (error) => {
    const { container } = renderMembers([member({ pulseError: error })]);
    expect(container.querySelector('summary')).toHaveTextContent(
      'API check failed — details for member',
    );
    expect(screen.getByText('No reason reported for this API check.')).toBeInTheDocument();
  });

  it('renders error markup literally rather than making it executable', () => {
    const error = '<img src="untrusted" onerror="alert(1)">';
    const { container } = renderMembers([member({ pulseError: error })]);
    expect(container.querySelector('summary')).toHaveTextContent(
      'API check failed — details for member',
    );
    expect(screen.getByText(error)).toBeInTheDocument();
    expect(container.querySelector('img')).not.toBeInTheDocument();
  });

  it('keeps each member reason separate, including members with the same native name', () => {
    const { container } = renderMembers([
      member(),
      member({
        nodeId: 'node/duplicate',
        nodeIdentity: 'duplicate-identity',
        pulseError: 'Connection timed out',
      }),
    ]);
    const details = container.querySelectorAll('details');
    expect(details).toHaveLength(2);
    expect(details[0]).toHaveTextContent(trustReason);
    expect(details[0]).not.toHaveTextContent('Connection timed out');
    expect(details[1]).toHaveTextContent('Connection timed out');
    expect(details[1]).not.toHaveTextContent(trustReason);
  });

  it('clears stale diagnostics on recovery without losing dirty names or address overrides', () => {
    const { container, setNode, fetch, onSave } = renderMembers();
    fireEvent.input(screen.getByLabelText('Display name for member'), {
      target: { value: 'Operator label' },
    });
    fireEvent.input(screen.getByLabelText('Connection address for member'), {
      target: { value: 'member.example.invalid:8006' },
    });
    setNode(cluster([member({ pulseReachable: true, pulseError: undefined })]));
    expect(container.querySelector('details')).not.toBeInTheDocument();
    expect(screen.getByLabelText('Display name for member')).toHaveValue('Operator label');
    expect(screen.getByLabelText('Connection address for member')).toHaveValue(
      'member.example.invalid:8006',
    );
    expect(fetch).not.toHaveBeenCalled();
    expect(onSave).not.toHaveBeenCalled();

    // Saving remains a deliberate, separate action using the existing payload.
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave).toHaveBeenCalledOnce();
    expect(onSave.mock.calls[0][0]).toMatchObject({
      type: 'pve',
      verifySSL: true,
      clusterNodeDisplayNameOverrides: [
        { nodeIdentity: 'member-identity', displayName: 'Operator label' },
      ],
      clusterEndpointOverrides: [{ nodeName: 'member', ipOverride: 'member.example.invalid:8006' }],
    });
    expect(onSave.mock.calls[0][0]).not.toHaveProperty('tokenValue');
    expect(onSave.mock.calls[0][0]).not.toHaveProperty('password');
    expect(fetch).not.toHaveBeenCalled();
  });
  it('edits only the displayed peer TLS endpoint and leaves the primary settings separate', () => {
    const { onSave } = renderMembers([
      member({
        nodeName: 'primary',
        tlsEndpoint: 'https://primary.test:8006',
        usesPrimaryTLS: true,
        fingerprint: 'primary-pin',
      }),
      member({ tlsEndpoint: 'https://member.test:8006', fingerprint: 'member-pin' }),
    ]);
    expect(
      screen.queryByRole('textbox', { name: 'Certificate fingerprint for primary' }),
    ).toBeNull();
    const pin = screen.getByRole('textbox', { name: 'Certificate fingerprint for member' });
    fireEvent.input(pin, { target: { value: '' } });
    expect(
      screen.getByText('No pin: a trusted, hostname-matching certificate is required.'),
    ).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave).toHaveBeenCalledWith(
      expect.objectContaining({
        clusterEndpointTrustOverrides: [{ endpoint: 'https://member.test:8006', fingerprint: '' }],
      }),
    );
  });
  it('requires a deliberate CA choice for an unknown first-use member', () => {
    const { onSave } = renderMembers([
      member({ tlsEndpoint: 'https://member.test:8006', tlsFirstUse: true, fingerprint: '' }),
    ]);
    expect(
      screen.getByText(
        'No saved member pin. Existing first-use policy applies. Enter a verified pin or explicitly choose CA validation.',
      ),
    ).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Use CA validation for member' }));
    expect(
      screen.getByText('No pin: a trusted, hostname-matching certificate is required.'),
    ).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave).toHaveBeenCalledWith(
      expect.objectContaining({
        clusterEndpointTrustOverrides: [{ endpoint: 'https://member.test:8006', fingerprint: '' }],
      }),
    );
  });
  it('shows a member test result beside that member without requiring a trip to the footer', async () => {
    vi.spyOn(NodesAPI, 'testExistingNode').mockResolvedValueOnce({
      status: 'success',
      message:
        'Connected to this PVE endpoint. Other endpoints and background collection were not tested.',
    });
    renderMembers([
      member({ tlsEndpoint: 'https://member.test:8006', fingerprint: 'verified-pin' }),
    ]);
    fireEvent.click(screen.getByRole('button', { name: 'Test TLS for member' }));
    await waitFor(() =>
      expect(screen.getByRole('status', { name: 'TLS test result for member' })).toHaveTextContent(
        'member: Connected to this PVE endpoint.',
      ),
    );
    expect(screen.getByRole('status', { name: 'TLS test result for member' })).toHaveTextContent(
      'Other endpoints and background collection were not tested.',
    );
  });

  it('links the certificate guide beside a member certificate error', async () => {
    vi.spyOn(NodesAPI, 'testExistingNode').mockRejectedValueOnce(
      new Error("Pulse does not trust this server's certificate."),
    );
    renderMembers([member({ tlsEndpoint: 'https://member.test:8006', fingerprint: 'old-pin' })]);
    fireEvent.click(screen.getByRole('button', { name: 'Test TLS for member' }));
    expect(
      await screen.findByRole('link', { name: 'How to fix certificate errors' }),
    ).toHaveAttribute('href', '/docs/TROUBLESHOOTING#proxmox-or-pbs-certificate-validation-failed');
  });

  it('marks cluster members excluded by node filters in both collapsed and expanded views', () => {
    renderMembers(
      [
        member({
          nodeId: 'node/pve1',
          nodeName: 'pve1',
          pulseReachable: true,
          pulseError: undefined,
        }),
        member({
          nodeId: 'node/pve2',
          nodeName: 'pve2',
          pulseReachable: true,
          pulseError: undefined,
        }),
        member({
          nodeId: 'node/pve3',
          nodeName: 'pve3',
          pulseReachable: true,
          pulseError: undefined,
        }),
      ],
      {
        defaultCollapsedWhenHealthy: true,
        includeNodes: ['pve1', 'pve2'],
        excludeNodes: ['pve2'],
      },
    );

    const toggle = screen.getByRole('button', { name: /Cluster members \(3\)/i });
    expect(toggle).toHaveTextContent('2 excluded from polling');
    fireEvent.click(toggle);

    expect(screen.getAllByText('Excluded from polling')).toHaveLength(2);
  });
});
