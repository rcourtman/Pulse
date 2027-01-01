import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ClusterEndpoint, NodeConfig } from '@/types/nodes';
import type { NodeModalProps } from '../nodeModalModel';
import { useNodeModalState } from '../useNodeModalState';
import { NodeModalMonitoringSection } from '../NodeModalMonitoringSection';

function renderMonitoring(
  nodeType: NodeModalProps['nodeType'] = 'pve',
  trust: { verifySSL?: boolean; fingerprint?: string; host?: string } = {},
  disks: { enabled?: boolean; minutes?: number; agentOnly?: boolean } = {},
  pbs: {
    monitorBackups?: boolean;
    monitorDatastores?: boolean;
    verificationExpected?: boolean;
  } = {},
  pveFilters: {
    includeNodes?: string[];
    excludeNodes?: string[];
    clusterEndpoints?: ClusterEndpoint[];
  } = {},
) {
  const onSave = vi.fn();
  const fetch = vi.fn();
  vi.stubGlobal('fetch', fetch);
  const baseNode = {
    id: 'fixture-source',
    name: 'Fixture source',
    host: 'https://pve.example.invalid:8006',
    user: 'monitoring@pam',
    tokenName: 'monitoring@pam!fixture',
    hasToken: true,
    verifySSL: true,
    ...trust,
  };
  const editingNode: NodeConfig =
    nodeType === 'pve'
      ? {
          ...baseNode,
          type: 'pve',
          monitorVMs: true,
          monitorContainers: true,
          monitorStorage: true,
          monitorBackups: true,
          monitorPhysicalDisks: disks.enabled ?? false,
          physicalDiskPollingMinutes: disks.minutes,
          ...(disks.agentOnly !== undefined ? { physicalDiskAgentOnly: disks.agentOnly } : {}),
          ...(pveFilters.includeNodes !== undefined
            ? { includeNodes: pveFilters.includeNodes }
            : {}),
          ...(pveFilters.excludeNodes !== undefined
            ? { excludeNodes: pveFilters.excludeNodes }
            : {}),
          ...(pveFilters.clusterEndpoints !== undefined
            ? { isCluster: true, clusterEndpoints: pveFilters.clusterEndpoints }
            : {}),
        }
      : nodeType === 'pbs'
        ? {
            ...baseNode,
            type: 'pbs',
            monitorBackups: pbs.monitorBackups ?? true,
            monitorDatastores: pbs.monitorDatastores ?? true,
            monitorSyncJobs: true,
            monitorVerifyJobs: true,
            monitorPruneJobs: true,
            monitorGarbageJobs: true,
            ...(pbs.verificationExpected !== undefined
              ? { verificationExpected: pbs.verificationExpected }
              : {}),
            excludeDatastores: [],
          }
        : {
            ...baseNode,
            type: 'pmg',
            monitorMailStats: true,
            monitorQueues: true,
            monitorQuarantine: true,
            monitorDomainStats: true,
          };
  const Harness = () => {
    const modalProps: NodeModalProps = {
      nodeType,
      isOpen: true,
      onClose: vi.fn(),
      onSave,
      // Edit an ordinary saved source, without issuing or replacing a token.
      editingNode,
    };
    const state = useNodeModalState(modalProps);
    return (
      <form onSubmit={state.handleSubmit}>
        <NodeModalMonitoringSection modalProps={modalProps} state={state} />
        <button type="submit">Save fixture</button>
      </form>
    );
  };
  render(() => <Harness />);
  return { onSave, fetch };
}

describe('NodeModalMonitoringSection collection safety', () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('explains missing guest readings and independent recovery beside PVE collection choices', () => {
    const { fetch } = renderMonitoring();
    const scope = within(screen.getByRole('region', { name: 'Collection scope' }));
    expect(
      scope.getByText(/Guest details depend on guest-agent availability and permissions/),
    ).toBeVisible();
    expect(
      scope.getByText(/Some readings can be unavailable or temporarily deferred/),
    ).toBeVisible();
    const precaution = scope.getByRole('note', { name: 'Guest-agent backup precaution' });
    expect(precaution).toHaveTextContent('stop Pulse monitoring and leave it stopped');
    expect(precaution).toHaveTextContent('Do not run live diagnostics or restart the guest agent');
    expect(precaution).toHaveTextContent(
      'independent checks confirm thaw and writes to every filesystem covered by the backup',
    );
    expect(precaution).toHaveTextContent('An OK backup or a running VM does not prove recovery');
    expect(scope.queryByText(/always get full visibility/)).not.toBeInTheDocument();
    expect(fetch).not.toHaveBeenCalled();
  });

  it('keeps collector choices, certificate verification and saved credentials unchanged', () => {
    const { fetch, onSave } = renderMonitoring();
    const vms = screen.getByRole('checkbox', { name: /^Virtual machines/ });
    expect(vms).toBeChecked();
    fireEvent.click(vms);
    expect(vms).not.toBeChecked();
    expect(screen.getByRole('note', { name: 'Guest-agent backup precaution' })).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave).toHaveBeenCalledOnce();
    expect(onSave.mock.calls[0][0]).toMatchObject({
      type: 'pve',
      monitorVMs: false,
      monitorContainers: true,
      monitorStorage: true,
      monitorBackups: true,
      monitorPhysicalDisks: false,
      verifySSL: true,
    });
    expect(onSave.mock.calls[0][0]).not.toHaveProperty('tokenValue');
    expect(onSave.mock.calls[0][0]).not.toHaveProperty('password');
    expect(fetch).not.toHaveBeenCalled();
  });

  it('describes what the PMG queue and quarantine choices read', () => {
    renderMonitoring('pmg');
    const queues = screen.getByRole('checkbox', { name: /^Queue health insights/ });
    expect(queues.closest('label')).toHaveTextContent("messages wait in each node's Postfix queue");
    expect(queues.closest('label')).not.toHaveTextContent('rejection');
    const quarantine = screen.getByRole('checkbox', { name: /^Quarantine totals/ });
    expect(quarantine.closest('label')).toHaveTextContent('spam and virus messages');
    expect(quarantine.closest('label')).not.toHaveTextContent('attachment');
  });

  it('gives VM collection a concise name and the full independent-recovery precaution', () => {
    const { fetch } = renderMonitoring();
    const vms = screen.getByRole('checkbox', { name: 'Virtual machines' });
    expect(vms).toHaveAccessibleName('Virtual machines');
    const precaution = screen.getByRole('note', { name: 'Guest-agent backup precaution' });
    // Refer to the warning text, not the named note: its accessible name would
    // replace the actual recovery instructions in the browser description.
    const warning = within(precaution).getByText(/^Guest-agent reads share the channel/);
    const help = screen.getByText(/^VM state and resource usage/);
    expect(vms).toHaveAccessibleDescription(`${help.textContent} ${precaution.textContent}`);
    expect(vms.getAttribute('aria-describedby')?.split(' ')).toContain(warning.id);
    fireEvent.click(vms);
    expect(vms).not.toBeChecked();
    expect(vms).toHaveAccessibleDescription(`${help.textContent} ${precaution.textContent}`);
    expect(fetch).not.toHaveBeenCalled();
  });

  it.each([
    ['Containers', 'LXC container state and resource usage.'],
    ['Storage', 'Per-storage capacity, status, and content type breakdown.'],
    ['Backups', 'vzdump schedules and recent backup activity.'],
  ])('keeps %s help distinct from the VM guest-agent precaution', (name, description) => {
    renderMonitoring();
    const collector = screen.getByRole('checkbox', { name });
    expect(collector).toHaveAccessibleName(name);
    expect(collector).toHaveAccessibleDescription(description);
    const precaution = screen.getByRole('note', { name: 'Guest-agent backup precaution' });
    const warning = within(precaution).getByText(/^Guest-agent reads share the channel/);
    expect(collector.getAttribute('aria-describedby')?.split(' ')).not.toContain(warning.id);
    fireEvent.click(screen.getByText(name, { exact: true }));
    expect(collector).not.toBeChecked();
  });

  it('exposes the drive-standby warning before and after changing SMART collection', () => {
    const { fetch } = renderMonitoring();
    const warning =
      'Proxmox disk scans spin up idle HDDs. To keep drives in standby, read disks only from Pulse Agent.';
    const enable = screen.getByRole('button', { name: 'Enable physical disk monitoring' });
    expect(enable).toHaveAttribute('aria-pressed', 'false');
    expect(enable).toHaveAccessibleDescription(warning);
    fireEvent.click(enable);
    const disable = screen.getByRole('button', { name: 'Disable physical disk monitoring' });
    expect(disable).toHaveAttribute('aria-pressed', 'true');
    expect(disable).toHaveAccessibleDescription(warning);
    expect(fetch).not.toHaveBeenCalled();
  });

  it.each([5, 15, 30, 60, 180, 360, 720, 1440])(
    'saves a %i-minute disk interval without disabling collection or changing saved access',
    (minutes) => {
      const { onSave, fetch } = renderMonitoring('pve', {}, { enabled: true, minutes: 60 });
      const interval = screen.getByRole('combobox', {
        name: 'Physical disk health polling interval',
      });
      expect(interval).toHaveValue('60');
      expect(interval).toHaveAccessibleDescription(/Proxmox disk scans spin up idle HDDs/);
      fireEvent.change(interval, { target: { value: String(minutes) } });
      fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
      expect(onSave).toHaveBeenCalledOnce();
      expect(onSave.mock.calls[0][0]).toMatchObject({
        type: 'pve',
        physicalDiskPollingMinutes: minutes,
        monitorPhysicalDisks: true,
        monitorVMs: true,
        monitorContainers: true,
        monitorStorage: true,
        monitorBackups: true,
        verifySSL: true,
      });
      expect(onSave.mock.calls[0][0]).not.toHaveProperty('tokenValue');
      expect(onSave.mock.calls[0][0]).not.toHaveProperty('password');
      expect(fetch).not.toHaveBeenCalled();
    },
  );

  it.each([120, 90, 2880])(
    'displays and preserves a saved %i-minute custom interval',
    (minutes) => {
      const { onSave } = renderMonitoring('pve', {}, { enabled: true, minutes });
      const interval = screen.getByRole('combobox', {
        name: 'Physical disk health polling interval',
      });
      expect(interval).toHaveValue(String(minutes));
      expect(within(interval).getByRole('option', { selected: true })).toHaveTextContent(
        `${minutes} minutes (saved)`,
      );
      fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
      expect(onSave.mock.calls[0][0].physicalDiskPollingMinutes).toBe(minutes);
      fireEvent.change(interval, { target: { value: '720' } });
      expect(interval).toHaveValue('720');
    },
  );

  it.each([0, undefined])(
    'shows the implicit five-minute default without rewriting %s',
    (minutes) => {
      const { onSave } = renderMonitoring('pve', {}, { enabled: true, minutes });
      expect(
        screen.getByRole('combobox', { name: 'Physical disk health polling interval' }),
      ).toHaveValue('5');
      fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
      expect(onSave.mock.calls[0][0].physicalDiskPollingMinutes).toBe(minutes ?? 5);
    },
  );

  it('saves agent-only disk reads and says what they change', () => {
    const { onSave, fetch } = renderMonitoring('pve', {}, { enabled: true, minutes: 60 });
    const agentOnly = screen.getByRole('checkbox', { name: 'Read disks only from Pulse Agent' });
    expect(agentOnly).not.toBeChecked();
    expect(agentOnly).toHaveAccessibleDescription(
      "Pulse stops asking Proxmox for each node's disk list. Nodes without a Pulse Agent show no physical disks.",
    );
    fireEvent.click(agentOnly);
    expect(
      screen.getByRole('button', { name: 'Disable physical disk monitoring' }),
    ).toHaveAccessibleDescription(
      'Read from the Pulse Agent on each node, which skips drives in standby.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave.mock.calls[0][0]).toMatchObject({
      monitorPhysicalDisks: true,
      physicalDiskPollingMinutes: 60,
      physicalDiskAgentOnly: true,
    });
    expect(fetch).not.toHaveBeenCalled();
  });

  it('loads a saved agent-only choice and can return to Proxmox disk scans', () => {
    const { onSave } = renderMonitoring('pve', {}, { enabled: true, agentOnly: true });
    const agentOnly = screen.getByRole('checkbox', { name: 'Read disks only from Pulse Agent' });
    expect(agentOnly).toBeChecked();
    fireEvent.click(agentOnly);
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave.mock.calls[0][0]).toMatchObject({
      monitorPhysicalDisks: true,
      physicalDiskAgentOnly: false,
    });
  });

  it('hides the agent-only choice with disk monitoring off and keeps it saved', () => {
    const { onSave } = renderMonitoring('pve', {}, { enabled: false, agentOnly: true });
    expect(
      screen.queryByRole('checkbox', { name: 'Read disks only from Pulse Agent' }),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave.mock.calls[0][0]).toMatchObject({
      monitorPhysicalDisks: false,
      physicalDiskAgentOnly: true,
    });
  });

  it('does not resume guest reads when saving an unrelated change from an older form', () => {
    const { onSave } = renderMonitoring();
    fireEvent.click(screen.getByRole('checkbox', { name: 'Virtual machines' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave.mock.calls[0][0]).not.toHaveProperty('disableGuestAgentReads');
  });

  it('saves turned-off guest agent readings and says what is lost (#2439)', () => {
    const { onSave, fetch } = renderMonitoring();
    const off = screen.getByRole('checkbox', { name: 'Turn off guest agent readings' });
    expect(off).not.toBeChecked();
    expect(off).toHaveAccessibleDescription(
      'Stops QEMU guest agent requests from monitoring and Diagnostics for every VM on this connection after reload. Work in progress can finish. Without a Pulse Agent, disk usage, IP addresses and OS details may be unavailable and memory may include cache.',
    );
    fireEvent.click(off);
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave.mock.calls[0][0]).toMatchObject({
      monitorVMs: true,
      disableGuestAgentReads: true,
    });

    // Diagnostics can run independently of VM collection.
    fireEvent.click(screen.getByRole('checkbox', { name: 'Virtual machines' }));
    expect(off).toBeVisible();
    expect(off).toBeChecked();
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave.mock.calls[1][0]).toMatchObject({
      monitorVMs: false,
      disableGuestAgentReads: true,
    });
    expect(fetch).not.toHaveBeenCalled();
  });

  it('retains the chosen interval when disk monitoring is disabled and re-enabled', () => {
    const { onSave } = renderMonitoring('pve', {}, { enabled: true, minutes: 1440 });
    fireEvent.click(screen.getByRole('button', { name: 'Disable physical disk monitoring' }));
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave.mock.calls[0][0]).toMatchObject({
      monitorPhysicalDisks: false,
      physicalDiskPollingMinutes: 1440,
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enable physical disk monitoring' }));
    expect(
      screen.getByRole('combobox', { name: 'Physical disk health polling interval' }),
    ).toHaveValue('1440');
  });

  it('keeps safety descriptions local to each mounted editor', () => {
    renderMonitoring();
    renderMonitoring();
    const scopes = screen.getAllByRole('region', { name: 'Collection scope' });
    const ids = scopes.map((scope) => {
      const editor = within(scope);
      const vms = editor.getByRole('checkbox', { name: 'Virtual machines' });
      const precaution = editor.getByRole('note', { name: 'Guest-agent backup precaution' });
      const warning = within(precaution).getByText(/^Guest-agent reads share the channel/);
      expect(vms.getAttribute('aria-describedby')?.split(' ')).toContain(warning.id);
      return warning.id;
    });
    expect(new Set(ids).size).toBe(2);
  });

  it.each(['pbs', 'pmg'] as const)('does not imply %s makes QEMU guest-agent reads', (nodeType) => {
    const { fetch } = renderMonitoring(nodeType);
    expect(
      screen.queryByRole('note', { name: 'Guest-agent backup precaution' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByText(/Guest details depend on guest-agent/)).not.toBeInTheDocument();
    expect(fetch).not.toHaveBeenCalled();
  });

  it.each(['pve', 'pbs', 'pmg'] as const)(
    'explains all four %s trust combinations without changing them or testing the endpoint',
    (nodeType) => {
      const pin = 'ab:'.repeat(31) + 'ab';
      for (const verifySSL of [true, false]) {
        for (const fingerprint of ['', pin]) {
          const { fetch, onSave } = renderMonitoring(nodeType, { verifySSL, fingerprint });
          const region = within(screen.getByRole('region', { name: 'TLS trust' }));
          const policy = region.getByRole('status', { name: 'Form TLS policy' });
          expect(policy).toHaveAttribute('aria-live', 'polite');
          expect(policy).toHaveAttribute('aria-atomic', 'true');
          expect(policy).toHaveTextContent(
            fingerprint
              ? 'Certificate fingerprint required'
              : verifySSL
                ? 'Trusted certificate chain required'
                : 'Certificate identity not verified',
          );
          if (fingerprint) {
            expect(policy).toHaveTextContent('The fingerprint takes precedence over the checkbox');
            expect(policy).toHaveTextContent('even if its certificate chain is trusted');
          } else if (verifySSL) {
            expect(policy).toHaveTextContent('a chain trusted by the Pulse runtime');
          } else {
            expect(policy).toHaveTextContent('do not authenticate the server');
            expect(policy).toHaveTextContent('impersonated endpoint');
          }
          expect(region.getByText(/Form settings only/)).toHaveTextContent(
            'not a connection-test result',
          );
          if (nodeType === 'pve') {
            expect(
              region.getByText(/Other members retain their own trust settings/),
            ).toBeInTheDocument();
          } else {
            expect(
              region.queryByText(/Other members retain their own trust settings/),
            ).not.toBeInTheDocument();
          }
          const verification = region.getByRole('checkbox', { name: 'Verify SSL certificate' });
          expect(verification).toHaveAccessibleDescription(
            policy.querySelector('[id]')!.textContent!,
          );
          expect(verification).toHaveProperty('checked', verifySSL);
          expect(region.getByRole('textbox', { name: 'SSL Fingerprint (optional)' })).toHaveValue(
            fingerprint,
          );
          fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
          expect(onSave).toHaveBeenCalledOnce();
          expect(onSave.mock.calls[0][0]).toMatchObject({
            type: nodeType,
            verifySSL,
            fingerprint,
          });
          expect(onSave.mock.calls[0][0]).not.toHaveProperty('password');
          expect(onSave.mock.calls[0][0]).not.toHaveProperty('tokenValue');
          expect(fetch).not.toHaveBeenCalled();
          cleanup();
        }
      }
    },
  );

  it('keeps a supplied pin authoritative when the checkbox changes, including an invalid pin', () => {
    const { fetch, onSave } = renderMonitoring('pve', { fingerprint: 'not-a-valid-pin' });
    const verification = screen.getByRole('checkbox', { name: 'Verify SSL certificate' });
    fireEvent.click(verification);
    expect(verification).not.toBeChecked();
    expect(screen.getByRole('status', { name: 'Form TLS policy' })).toHaveTextContent(
      'Certificate fingerprint required',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave.mock.calls[0][0]).toMatchObject({
      verifySSL: false,
      fingerprint: 'not-a-valid-pin',
    });
    expect(fetch).not.toHaveBeenCalled();
  });

  it.each(['pve', 'pbs', 'pmg'] as const)(
    'does not present a checked box or a pin as TLS protection for an HTTP %s endpoint',
    (nodeType) => {
      const { fetch, onSave } = renderMonitoring(nodeType, {
        host: 'HTTP://fixture.example.invalid',
        verifySSL: true,
        fingerprint: 'ab'.repeat(32),
      });
      const policy = screen.getByRole('status', { name: 'Form TLS policy' });
      expect(policy).toHaveTextContent('TLS is not used for HTTP');
      expect(policy).toHaveTextContent('neither the checkbox nor a fingerprint authenticates');
      expect(policy).toHaveTextContent('Do not switch to HTTP to bypass a certificate error');
      const verification = screen.getByRole('checkbox', { name: 'Verify SSL certificate' });
      expect(verification).toHaveAccessibleDescription(/does not use TLS/);
      expect(verification).toBeChecked();
      expect(screen.getByRole('textbox', { name: 'SSL Fingerprint (optional)' })).toHaveValue(
        'ab'.repeat(32),
      );
      expect(onSave).not.toHaveBeenCalled();
      expect(fetch).not.toHaveBeenCalled();
    },
  );

  it('updates the policy and descriptions as the operator edits, without silently changing trust', () => {
    const { fetch } = renderMonitoring();
    const policy = screen.getByRole('status', { name: 'Form TLS policy' });
    const verification = screen.getByRole('checkbox', { name: 'Verify SSL certificate' });
    const fingerprint = screen.getByRole('textbox', { name: 'SSL Fingerprint (optional)' });
    const safeHelp = /Independently verify the replacement through an already-trusted/;
    expect(screen.getByText(safeHelp)).toHaveTextContent(
      'Do not disable verification or clear a pin to bypass an error',
    );
    expect(fingerprint).toHaveAccessibleDescription(/ACME or Let's Encrypt/);
    fireEvent.click(verification);
    expect(policy).toHaveTextContent('Certificate identity not verified');
    fireEvent.input(fingerprint, { target: { value: 'ab'.repeat(32) } });
    expect(policy).toHaveTextContent('Certificate fingerprint required');
    expect(verification).not.toBeChecked();
    fireEvent.input(fingerprint, { target: { value: '' } });
    expect(policy).toHaveTextContent('Certificate identity not verified');
    fireEvent.click(verification);
    expect(policy).toHaveTextContent('Trusted certificate chain required');
    expect(fingerprint).toHaveValue('');
    expect(fetch).not.toHaveBeenCalled();
  });

  it('shows a saved PBS with backup snapshots off as off and saves it unchanged', () => {
    const { fetch, onSave } = renderMonitoring('pbs', {}, {}, { monitorBackups: false });
    const scope = within(screen.getByRole('region', { name: 'Collection scope' }));
    const snapshots = scope.getByRole('checkbox', { name: 'Backup snapshots' });
    expect(snapshots).not.toBeChecked();
    expect(snapshots).toHaveAccessibleDescription(/Collected only while Datastores is on/);
    const datastores = scope.getByRole('checkbox', { name: /^Datastores/ });
    expect(datastores).toBeChecked();
    expect(scope.getByText('Capacity, usage, and deduplication.')).toBeVisible();
    expect(scope.queryByText(/deduplication, and backup snapshots/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave).toHaveBeenCalledOnce();
    expect(onSave.mock.calls[0][0]).toMatchObject({
      type: 'pbs',
      monitorBackups: false,
      monitorDatastores: true,
    });
    expect(fetch).not.toHaveBeenCalled();
  });

  it('saves the PBS backup snapshot choice independently of Datastores', () => {
    const { fetch, onSave } = renderMonitoring(
      'pbs',
      {},
      {},
      { monitorBackups: false, monitorDatastores: false },
    );
    const scope = within(screen.getByRole('region', { name: 'Collection scope' }));
    const snapshots = scope.getByRole('checkbox', { name: 'Backup snapshots' });
    fireEvent.click(snapshots);
    expect(snapshots).toBeChecked();
    expect(scope.getByRole('checkbox', { name: /^Datastores/ })).not.toBeChecked();
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave.mock.calls[0][0]).toMatchObject({
      type: 'pbs',
      monitorBackups: true,
      monitorDatastores: false,
      verificationExpected: true,
    });
    expect(fetch).not.toHaveBeenCalled();
  });

  it('defaults PBS verificationExpected to true when omitted and lets operators opt out', () => {
    const { fetch, onSave } = renderMonitoring('pbs');
    const scope = within(screen.getByRole('region', { name: 'Collection scope' }));
    const verifyExpected = scope.getByRole('checkbox', { name: 'Expect backup verification' });
    expect(verifyExpected).toBeChecked();
    expect(verifyExpected).toHaveAccessibleDescription(/S3-backed datastores/);
    fireEvent.click(verifyExpected);
    expect(verifyExpected).not.toBeChecked();
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave).toHaveBeenCalledOnce();
    expect(onSave.mock.calls[0][0]).toMatchObject({
      type: 'pbs',
      verificationExpected: false,
    });
    expect(fetch).not.toHaveBeenCalled();
  });

  it('loads a saved PBS with verificationExpected off as unchecked and saves it unchanged', () => {
    const { fetch, onSave } = renderMonitoring('pbs', {}, {}, { verificationExpected: false });
    const scope = within(screen.getByRole('region', { name: 'Collection scope' }));
    const verifyExpected = scope.getByRole('checkbox', { name: 'Expect backup verification' });
    expect(verifyExpected).not.toBeChecked();
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave).toHaveBeenCalledOnce();
    expect(onSave.mock.calls[0][0]).toMatchObject({
      type: 'pbs',
      verificationExpected: false,
    });
    expect(fetch).not.toHaveBeenCalled();
  });

  it('keeps TLS labels and descriptions local to each editor', () => {
    renderMonitoring('pve', { fingerprint: 'ab'.repeat(32) });
    renderMonitoring('pbs', { verifySSL: false });
    const ids = screen.getAllByRole('region', { name: 'TLS trust' }).map((region) => {
      const editor = within(region);
      const pin = editor.getByRole('textbox', { name: 'SSL Fingerprint (optional)' });
      const checkbox = editor.getByRole('checkbox', { name: 'Verify SSL certificate' });
      const descriptionId = checkbox.getAttribute('aria-describedby')!;
      expect(region.querySelector(`[id="${descriptionId}"]`)).toBeInTheDocument();
      expect(pin).toHaveAccessibleDescription(/Independently verify/);
      return pin.id;
    });
    expect(new Set(ids).size).toBe(2);
  });

  it('keeps line-separated PVE node names distinct through the form and save', () => {
    const { onSave } = renderMonitoring();
    fireEvent.input(screen.getByLabelText('Included cluster nodes (optional)'), {
      target: { value: 'pve1\r\npve2, PVE1' },
    });
    fireEvent.input(screen.getByLabelText('Excluded cluster nodes (optional)'), {
      target: { value: 'pve3\npve4' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave.mock.calls[0][0]).toMatchObject({
      includeNodes: ['pve1', 'pve2'],
      excludeNodes: ['pve3', 'pve4'],
    });
  });

  it('loads, normalizes, and clears PVE cluster node include/exclude filters on save', () => {
    const clusterEndpoints: ClusterEndpoint[] = [
      {
        nodeId: 'node/pve1',
        nodeName: 'pve1',
        host: 'https://pve1.example.invalid:8006',
        ip: '192.0.2.1',
        online: true,
        lastSeen: '',
      },
      {
        nodeId: 'node/pve2',
        nodeName: 'pve2',
        host: 'https://pve2.example.invalid:8006',
        ip: '192.0.2.2',
        online: true,
        lastSeen: '',
      },
      {
        nodeId: 'node/pve3',
        nodeName: 'pve3',
        host: 'https://pve3.example.invalid:8006',
        ip: '192.0.2.3',
        online: true,
        lastSeen: '',
      },
    ];
    const { fetch, onSave } = renderMonitoring(
      'pve',
      {},
      {},
      {},
      { includeNodes: ['pve1', 'pve2'], excludeNodes: ['pve3'], clusterEndpoints },
    );
    const scope = within(screen.getByRole('region', { name: 'Collection scope' }));
    const includeInput = scope.getByRole('textbox', {
      name: 'Included cluster nodes (optional)',
    });
    const excludeInput = scope.getByRole('textbox', {
      name: 'Excluded cluster nodes (optional)',
    });
    expect(includeInput).toHaveValue('pve1, pve2');
    expect(excludeInput).toHaveValue('pve3');
    expect(includeInput).toHaveAccessibleDescription(/Separate exact node names with commas/);
    expect(excludeInput).toHaveAccessibleDescription(
      /Exclusions take precedence over included nodes/,
    );
    expect(
      scope.getByText('Monitoring 2 of 3 discovered cluster members: pve1, pve2 (skipping pve3).'),
    ).toBeVisible();

    // Overlapping node warns about exclude precedence.
    fireEvent.input(excludeInput, { target: { value: 'pve2, pve3' } });
    expect(scope.getByRole('status', { name: 'Node filter precedence' })).toHaveTextContent(
      'Excluded nodes take precedence: pve2 will be skipped even though listed in Included cluster nodes.',
    );
    expect(
      scope.getByText('Monitoring 1 of 3 discovered cluster members: pve1 (skipping pve2, pve3).'),
    ).toBeVisible();

    // Non-matching filter warns before save.
    fireEvent.input(includeInput, { target: { value: 'pve99' } });
    expect(
      scope.getByRole('status', { name: 'Cluster node filter match warning' }),
    ).toHaveTextContent(
      'No discovered cluster members (pve1, pve2, pve3) match this filter. Check exact Proxmox node names before saving.',
    );

    // Valid normalized input and explicit clearing send arrays matching the API contract.
    fireEvent.input(includeInput, { target: { value: ' pve1, PVE1, pve2 ' } });
    fireEvent.input(excludeInput, { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save fixture' }));
    expect(onSave).toHaveBeenCalledOnce();
    expect(onSave.mock.calls[0][0]).toMatchObject({
      type: 'pve',
      includeNodes: ['pve1', 'pve2'],
      excludeNodes: [],
    });
    expect(fetch).not.toHaveBeenCalled();
  });

  it.each(['pbs', 'pmg'] as const)(
    'does not render PVE cluster node filters for %s',
    (nodeType) => {
      renderMonitoring(nodeType);
      expect(
        screen.queryByRole('textbox', { name: 'Included cluster nodes (optional)' }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole('textbox', { name: 'Excluded cluster nodes (optional)' }),
      ).not.toBeInTheDocument();
    },
  );
});
