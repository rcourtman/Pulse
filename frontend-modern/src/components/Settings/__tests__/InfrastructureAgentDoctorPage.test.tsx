import { createSignal } from 'solid-js';
import { fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { InfrastructureAgentDoctorPage } from '../InfrastructureAgentDoctorPage';
import type { InfrastructureAgentDoctorTarget } from '../infrastructureAgentUpdateCommandsModel';

const issueCredential = vi.hoisted(() => vi.fn());
const repair = vi.hoisted(() => ({ needsToken: false, generate: vi.fn() }));
const setInsecureMode = vi.hoisted(() => vi.fn());
const setCustomCaPath = vi.hoisted(() => vi.fn());

vi.mock('@/api/agentDiagnostics', async () => {
  const actual =
    await vi.importActual<typeof import('@/api/agentDiagnostics')>('@/api/agentDiagnostics');
  return {
    ...actual,
    AgentDiagnosticsAPI: {
      ...actual.AgentDiagnosticsAPI,
      issueActionRunnerCredential: issueCredential,
    },
  };
});

vi.mock('../useInfrastructureOperationsState', () => ({
  useInfrastructureOperationsContext: () => ({
    getAgentConnectionUpgradeCommandRequiresToken: () => repair.needsToken,
    getCanonicalConnectionAgentId: (connection: { id: string }) =>
      connection.id.replace(/^agent:/, ''),
    generateRepairToken: repair.generate,
    tokenName: () => '',
    setTokenName: vi.fn(),
    commandsUnlocked: () => true,
    selectedAgentUrl: () => 'https://pulse.example.test',
    insecureMode: () => false,
    customCaPath: () => '/etc/pulse/ca.pem',
    agentUrl: () => 'https://pulse.example.test',
    customAgentUrl: () => '',
    isGeneratingToken: () => false,
    requiresToken: () => true,
    getAgentConnectionUpgradeCommand: () => 'repair-command',
    setInsecureMode,
    setCustomCaPath,
    setCustomAgentUrl: vi.fn(),
  }),
}));

const targetFixture = (
  overrides: Partial<InfrastructureAgentDoctorTarget> = {},
): InfrastructureAgentDoctorTarget => ({
  key: 'agent:host-1',
  connectionId: 'agent:host-1',
  displayName: 'host-1',
  contextLabel: 'Machine',
  currentVersion: '6.3.0',
  installFlags: [],
  status: 'healthy',
  reasons: [],
  evidence: [],
  needsUpdate: false,
  needsCredentialRepair: false,
  commandPlatform: 'linux',
  privilegeLabel:
    'least privilege (pulse-agent) · commands monitoring-only · monitoring credential · typed helper configured',
  safeCollector: true,
  actionRunnerPosture: ['Credential not issued', 'Runner not connected'],
  actionRunnerCredentialEligible: true,
  actionRunnerCredentialAction: 'issue',
  actionRunnerAgentId: 'host-1',
  actionRunnerHostname: 'host-1.local',
  source: 'diagnostics',
  ...overrides,
});

describe('InfrastructureAgentDoctorPage repair token', () => {
  afterEach(() => {
    repair.needsToken = false;
    repair.generate.mockReset();
  });

  it('makes the token for the agent it repairs before showing the command', async () => {
    repair.needsToken = true;
    repair.generate.mockResolvedValue(true);
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[
          targetFixture({
            needsCredentialRepair: true,
            connection: {
              id: 'agent:host-1',
              type: 'agent',
              agentIdentity: { commandsEnabled: true },
            } as never,
          }),
        ]}
      />
    ));

    // A token made elsewhere does not name this agent, so it unlocks nothing.
    expect(screen.queryByText('repair-command')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /^Generate (fresh )?token$/ }));
    await waitFor(() => expect(screen.getByText('repair-command')).toBeInTheDocument());
    expect(repair.generate).toHaveBeenCalledExactlyOnceWith('host-1', true);
  });
});

describe('InfrastructureAgentDoctorPage updater evidence identity', () => {
  it('keeps phone identity facts ahead of multiple warnings without replacing the detailed facts', () => {
    const lastSeen = Date.parse('2026-11-09T19:00:00Z');
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[
          targetFixture({
            status: 'critical',
            currentVersion: '6.7.0',
            lastSeen,
            reasons: [
              {
                code: 'credential_invalid',
                severity: 'critical',
                message: 'The agent credential is missing or no longer valid on this Pulse server.',
              },
              {
                code: 'command_channel_disconnected',
                severity: 'critical',
                message: 'The agent is reporting, but its command channel is not connected.',
                evidence: ['No admitted command channel is connected.'],
              },
            ],
          }),
        ]}
      />
    ));

    const identity = screen.getByTestId('agent-doctor-identity-summary');
    const facts = screen.getByTestId('agent-doctor-facts');
    for (const section of [identity, facts]) {
      expect(within(section).getByText('System')).toBeInTheDocument();
      expect(within(section).getByText('Machine')).toBeInTheDocument();
      expect(within(section).getByText('Version')).toBeInTheDocument();
      expect(within(section).getByText('6.7.0')).toBeInTheDocument();
      expect(within(section).getByText('Last seen')).toBeInTheDocument();
      expect(section).toHaveTextContent(new Date(lastSeen).toLocaleString());
    }
    const credentialWarning = screen.getByText(
      'The agent credential is missing or no longer valid on this Pulse server.',
    );
    expect(
      identity.compareDocumentPosition(credentialWarning) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      screen.getByText('The agent is reporting, but its command channel is not connected.'),
    ).toBeInTheDocument();
    expect(screen.getByText('No admitted command channel is connected.')).toBeInTheDocument();
    expect(screen.getByText('2 issues to look at')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Collapse host-1 details' })).toBeInTheDocument();
  });

  it('shows the service check first for a silent agent and folds hardening away', () => {
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[
          targetFixture({
            status: 'critical',
            safeCollector: false,
            reasons: [
              { code: 'agent_disconnected', severity: 'critical', message: 'No report for 2h.' },
            ],
          }),
        ]}
      />
    ));

    const serviceCheck = screen.getByTestId('agent-doctor-service-check');
    expect(within(serviceCheck).getByText('systemctl status pulse-agent')).toBeInTheDocument();
    expect(serviceCheck).toHaveTextContent('https://pulse.example.test');
    const hardening = screen.getByText('Apply reviewed safe collector profile');
    expect(hardening.closest('details')).not.toHaveAttribute('open');
    expect(
      serviceCheck.compareDocumentPosition(hardening) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it('shows both Docker warnings but only repeats evidence when it differs', () => {
    const stream = ['Telemetry stream: docker', 'Docker host ID: dock-1'];
    const lastSeen = 'Last seen: 2026-12-30T07:00:00Z';
    const target = targetFixture({
      status: 'critical',
      lastSeen: Date.now(),
      reasons: [
        {
          code: 'agent_disconnected',
          severity: 'critical',
          message: 'Missing report.',
          evidence: [...stream, lastSeen, 'Expected report interval: 30s'],
        },
        {
          code: 'agent_status_not_online',
          severity: 'warning',
          message: 'Offline status.',
          evidence: [...stream, lastSeen],
        },
      ],
    });
    const [targets, setTargets] = createSignal([target]);
    render(() => <InfrastructureAgentDoctorPage targets={targets()} />);

    const check = screen.getByTestId('agent-doctor-service-check');
    expect(check).toHaveTextContent('Check Docker reporting');
    expect(check).not.toHaveTextContent('host is powered on');
    expect(check).toHaveTextContent('systemctl status pulse-agent');
    expect(check).toHaveTextContent('sudo systemctl restart pulse-agent');
    expect(screen.getByText('Missing report.')).toBeInTheDocument();
    expect(screen.getByText('Offline status.')).toBeInTheDocument();
    expect(screen.getByText(/Docker host ID: dock-1/)).toHaveTextContent(
      'Expected report interval: 30s',
    );

    const newer = 'Last seen: 2026-12-30T07:01:00Z';
    setTargets([
      {
        ...target,
        reasons: [target.reasons[0], { ...target.reasons[1], evidence: [...stream, newer] }],
      },
    ]);
    expect(screen.getByText(/07:01:00Z/)).toHaveTextContent('Docker host ID: dock-1');
    expect(screen.getByText(/07:00:00Z/)).toBeInTheDocument();
  });

  it('switches back to host steps when only the separate offline warning names Docker', () => {
    const evidence = ['Telemetry stream: docker', 'Docker host ID: dock-2'];
    const [targets, setTargets] = createSignal([
      targetFixture({
        status: 'critical',
        reasons: [
          {
            code: 'agent_never_reported',
            severity: 'critical',
            message: 'No timestamp.',
            evidence,
          },
        ],
      }),
    ]);
    render(() => <InfrastructureAgentDoctorPage targets={targets()} />);
    const check = () => screen.getByTestId('agent-doctor-service-check');
    expect(check()).toHaveTextContent('Check Docker reporting');

    setTargets([
      targetFixture({
        status: 'critical',
        reasons: [
          { code: 'agent_disconnected', severity: 'critical', message: 'Missing report.' },
          {
            code: 'agent_status_not_online',
            severity: 'warning',
            message: 'Offline status.',
            evidence,
          },
        ],
      }),
    ]);
    expect(check()).toHaveTextContent('host is powered on');
    expect(check()).toHaveTextContent('https://pulse.example.test');
    expect(screen.getByText(/Docker host ID: dock-2/)).toBeInTheDocument();
  });

  it('recognizes an untagged Docker-only report without guessing a platform command', () => {
    const target = targetFixture({
      status: 'critical',
      commandPlatform: null,
      diagnostic: {
        rowKey: 'docker-1',
        id: 'docker-1',
        name: 'host-1',
        types: ['docker'],
        status: 'critical',
        reasons: [],
      },
      reasons: [{ code: 'agent_disconnected', severity: 'critical', message: 'Missing report.' }],
    });
    render(() => <InfrastructureAgentDoctorPage targets={[target]} />);
    const check = screen.getByTestId('agent-doctor-service-check');
    expect(check).toHaveTextContent('Check Docker reporting');
    expect(within(check).queryByRole('button')).not.toBeInTheDocument();
  });

  it('does not invent a version or last-seen time for missing and invalid reports', () => {
    const [targets, setTargets] = createSignal([
      targetFixture({ currentVersion: undefined, lastSeen: 'invalid timestamp' }),
    ]);
    render(() => <InfrastructureAgentDoctorPage targets={targets()} />);
    const identity = within(screen.getByTestId('agent-doctor-identity-summary'));
    expect(identity.getAllByText('Not reported')).toHaveLength(2);
    expect(identity.queryByText(/Invalid Date/)).not.toBeInTheDocument();

    setTargets([targetFixture({ currentVersion: '6.7.0-rc.1-long-version', lastSeen: null })]);
    expect(identity.getByText('6.7.0-rc.1-long-version')).toBeInTheDocument();
    expect(identity.getAllByText('Not reported')).toHaveLength(1);
  });

  it('keeps the prerelease suffixes readable in both version columns', () => {
    const currentVersion = 'v6.11.99-rc.1';
    const expectedVersion = 'v6.12.0-beta.1';
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[targetFixture({ currentVersion, expectedVersion })]}
      />
    ));

    const row = screen
      .getAllByRole('row')
      .find((item) => item.querySelector('button[aria-expanded]'));
    if (!row) throw new Error('Missing agent summary row');
    for (const version of [currentVersion, expectedVersion]) {
      expect(within(row).getByText(version)).toHaveClass('whitespace-normal', 'wrap-anywhere');
    }
  });

  it('reserves room for the status and both version headings with the settings sidebar open', () => {
    render(() => <InfrastructureAgentDoctorPage targets={[targetFixture()]} />);
    const columns = screen.getAllByRole('columnheader');
    const header = (name: string) => columns.find((column) => column.textContent === name);

    expect(header('Status')).toHaveClass('w-32');
    expect(header('Reported')).toHaveClass('w-28');
    expect(header('Target')).toHaveClass('w-30');
    const seen = screen.getByText('Last seen', { selector: 'th span' });
    expect(seen.closest('th')).toHaveClass('@min-[34rem]:w-28', '@min-[56rem]:w-50');
  });

  it('wraps machine names in a narrow table so similar names stay distinguishable', () => {
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[targetFixture({ displayName: 'stage-euw1-k8s-01' })]}
      />
    ));

    const name = screen
      .getAllByText('stage-euw1-k8s-01')
      .find((element) => element.classList.contains('@min-[40rem]:truncate'));
    expect(name).toHaveClass('whitespace-normal', 'wrap-anywhere');
    expect(name).not.toHaveClass('truncate');
  });

  it('keeps evidence open and focused as fleet reads replace and reorder targets', async () => {
    const other = targetFixture({
      key: 'agent:host-2',
      connectionId: 'agent:host-2',
      displayName: 'host-2',
    });
    const [targets, setTargets] = createSignal([
      targetFixture({ evidence: ['Last update attempt: before-refresh'] }),
      other,
    ]);
    render(() => <InfrastructureAgentDoctorPage targets={targets()} />);
    fireEvent.click(screen.getByRole('button', { name: 'Expand details for host-1' }));
    const evidence = screen.getByTestId('agent-doctor-evidence') as HTMLDetailsElement;
    const summary = evidence.querySelector('summary')!;
    evidence.open = true;
    fireEvent(evidence, new Event('toggle'));
    summary.focus();
    await waitFor(() => expect(within(evidence).getByText('before-refresh')).toBeInTheDocument());

    setTargets([
      { ...other },
      targetFixture({
        currentVersion: '6.7.0',
        evidence: ['Last successful update: accepted-refresh'],
      }),
    ]);
    expect(
      screen.getByTestId('agent-doctor-evidence'),
      'UPDATER_EVIDENCE_DISCLOSURE_REMOUNTED',
    ).toBe(evidence);
    expect(evidence.open).toBe(true);
    expect(summary).toHaveFocus();
    await waitFor(() => expect(within(evidence).getByText('accepted-refresh')).toBeInTheDocument());
    expect(within(evidence).queryByText('before-refresh')).not.toBeInTheDocument();
    expect(within(screen.getByTestId('agent-doctor-facts')).getByText('6.7.0')).toBeInTheDocument();
    expect(
      within(screen.getByTestId('agent-doctor-identity-summary')).getByText('6.7.0'),
    ).toBeInTheDocument();

    setTargets([{ ...other }]);
    expect(evidence.isConnected).toBe(false);
    setTargets([targetFixture(), { ...other }]);
    const replacement = screen.getByTestId('agent-doctor-evidence') as HTMLDetailsElement;
    expect(replacement).not.toBe(evidence);
    expect(replacement.open).toBe(false);
  });
});

describe('InfrastructureAgentDoctorPage action-runner enrollment', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    issueCredential.mockResolvedValue({
      token: 'one-time-runner-secret',
      tokenId: 'token-1',
      organizationId: 'org-1',
      agentId: 'host-1',
      hostname: 'HOST-1.LOCAL.',
      runtimeRole: 'action-runner',
      actionCapability: 'typed_actions.v1',
    });
  });

  it('reveals the host-bound secret once and keeps it out of both commands', async () => {
    render(() => <InfrastructureAgentDoctorPage targets={[targetFixture()]} />);

    const facts = within(screen.getByTestId('agent-doctor-facts'));
    expect(facts.getByText('Safe collector')).toBeInTheDocument();
    expect(facts.getByText('Confirmed')).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole('button', { name: 'Issue one-time action-runner credential' }),
    );

    await waitFor(() => expect(screen.getByText('one-time-runner-secret')).toBeInTheDocument());
    expect(issueCredential).toHaveBeenCalledWith({
      agentId: 'host-1',
      hostname: 'host-1.local',
      name: 'host-1 action runner',
    });
    const promptCommand = screen
      .getByRole('button', { name: 'Copy private token-file command' })
      .parentElement?.querySelector('code')?.textContent;
    const installCommand = screen
      .getByRole('button', { name: 'Copy action-runner installer command' })
      .parentElement?.querySelector('code')?.textContent;
    expect(promptCommand).toContain('read -rsp');
    expect(promptCommand).toContain('Action runner token: ');
    expect(promptCommand).toContain('chmod 0600');
    expect(installCommand).toContain('--preflight-only');
    expect(installCommand).toContain('--update');
    expect(installCommand).toContain('--non-interactive');
    expect(installCommand).toContain('--action-token-file');
    expect(installCommand).toContain("--cacert '/etc/pulse/ca.pem'");
    expect(promptCommand).not.toContain('one-time-runner-secret');
    expect(installCommand).not.toContain('one-time-runner-secret');

    fireEvent.click(screen.getByRole('button', { name: 'Clear credential from this page' }));
    expect(screen.queryByText('one-time-runner-secret')).not.toBeInTheDocument();
  });

  it('keeps inspection but not Apply for an unsupported migration', () => {
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[
          targetFixture({
            safeCollector: false,
            safeProfileApplyBlocked: true,
            actionRunnerCredentialEligible: false,
          }),
        ]}
      />
    ));
    expect(screen.getByText('Not confirmed')).toBeInTheDocument();
    expect(screen.getByText('Inspect current service profile')).toBeInTheDocument();
    expect(screen.queryByText('Apply reviewed safe collector profile')).not.toBeInTheDocument();
  });

  it('does not offer issuance when the reported posture is ineligible', () => {
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[
          targetFixture({
            safeCollector: false,
            safeProfileGuidance: 'Safe collector profile is not confirmed.',
            actionRunnerCredentialEligible: false,
            actionRunnerCredentialBlockReason: 'Confirm the safe collector profile first.',
          }),
        ]}
      />
    ));

    expect(
      screen.queryByRole('button', { name: 'Issue one-time action-runner credential' }),
    ).not.toBeInTheDocument();
    expect(screen.getByText('Safe collector profile is not confirmed.')).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Copy safe-profile inspection command' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Copy safe-profile apply command' }),
    ).toBeInTheDocument();
    const commands = screen.getAllByText(/--preflight-only/).map((node) => node.textContent ?? '');
    expect(commands).toEqual(
      expect.arrayContaining([
        expect.stringContaining('--safe-profile-inspect'),
        expect.stringContaining('--safe-profile-apply'),
      ]),
    );
    expect(commands.every((command) => !command.includes('--update'))).toBe(true);
    const inspection = screen
      .getByRole('button', { name: 'Copy safe-profile inspection command' })
      .parentElement!.querySelector('pre')!;
    inspection.focus();
    expect(inspection).toHaveFocus();
    const apply = screen
      .getByRole('button', { name: 'Copy safe-profile apply command' })
      .parentElement!.querySelector('pre')!;
    apply.focus();
    expect(apply).toHaveFocus();
    for (const command of [inspection, apply]) {
      // The scrollable area must stop before the absolutely positioned button.
      expect(command.parentElement).toHaveClass('pr-14');
      expect(command).toHaveClass('overflow-x-auto');
      expect(command.parentElement!.querySelector('button')).toBeInTheDocument();
    }
  });

  it('offers explicit rotation for an issued credential when the runner is disconnected', () => {
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[
          targetFixture({
            actionRunnerPosture: ['Credential issued (active)', 'Runner not connected'],
            actionRunnerCredentialAction: 'rotate',
          }),
        ]}
      />
    ));

    expect(
      screen.getByRole('button', { name: 'Rotate action-runner credential' }),
    ).toBeInTheDocument();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('ages a target last-seen label on the shared clock without new targets', async () => {
    const start = Date.parse('2026-10-16T22:00:00Z');
    vi.useFakeTimers({ now: start });
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[targetFixture({ status: 'warning', lastSeen: start - 60_000 })]}
      />
    ));

    expect(screen.getByText('1m ago')).toBeInTheDocument();
    expect(screen.getByTestId('agent-doctor-identity-summary')).toHaveTextContent('(1m ago)');
    await vi.advanceTimersByTimeAsync(2 * 3_600_000);
    expect(screen.queryByText('1m ago')).not.toBeInTheDocument();
    expect(screen.getByText('2h ago')).toBeInTheDocument();
    expect(screen.getByTestId('agent-doctor-identity-summary')).toHaveTextContent('(2h ago)');
  });

  it('keeps an attention row and its host-local repair guidance available through disclosure', () => {
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[
          targetFixture({
            status: 'warning',
            needsUpdate: true,
            expectedVersion: '6.4.0',
            lastSeen: Date.now(),
          }),
        ]}
      />
    ));

    expect(screen.getAllByText('Needs attention')).toHaveLength(2);
    expect(screen.getByText('just now')).toBeInTheDocument();
    expect(screen.getByText(/commands are host-local/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Collapse details for host-1' }));
    expect(screen.getByRole('button', { name: 'Expand details for host-1' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Expand details for host-1' }));
    expect(screen.getByRole('button', { name: 'Collapse details for host-1' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
  });
  it('opens one target at a time under a header that names it and closes it', () => {
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[
          targetFixture({
            status: 'warning',
            reasons: [
              {
                code: 'agent_outdated',
                severity: 'warning',
                message: 'Agent is older than the server.',
                evidence: ['Reported 6.3.0'],
              },
            ],
            evidence: ['Hostname: host-1.local', 'Machine identity: abc123'],
          }),
          targetFixture({
            key: 'agent:host-2',
            connectionId: 'agent:host-2',
            displayName: 'host-2',
            actionRunnerAgentId: 'host-2',
            actionRunnerHostname: 'host-2.local',
          }),
        ]}
      />
    ));

    // Several targets start collapsed.
    expect(screen.queryByTestId('agent-doctor-detail')).toBeNull();

    const first = screen.getByRole('button', { name: 'Expand details for host-1' });
    fireEvent.click(first);
    const controlled = first.getAttribute('aria-controls')!;
    expect(controlled).toBeTruthy();
    const panel = screen.getByTestId('agent-doctor-detail');
    expect(document.getElementById(controlled)).toContainElement(panel);
    const detail = within(panel);
    expect(detail.getByRole('heading', { name: 'host-1' })).toBeInTheDocument();
    expect(detail.getByLabelText('Needs attention')).toBeInTheDocument();
    expect(detail.getByText('1 issue to look at')).toBeInTheDocument();
    expect(detail.getByText('Agent is older than the server.')).toBeInTheDocument();
    // The connection ID and identity evidence wait behind Details.
    expect(detail.getByText('Details')).toBeInTheDocument();
    expect(detail.queryByText('agent:host-1')).toBeNull();

    // Opening a second target closes the first.
    fireEvent.click(screen.getByRole('button', { name: 'Expand details for host-2' }));
    expect(screen.getAllByTestId('agent-doctor-detail')).toHaveLength(1);
    expect(
      within(screen.getByTestId('agent-doctor-detail')).getByRole('heading', { name: 'host-2' }),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Collapse host-2 details' }));
    expect(screen.queryByTestId('agent-doctor-detail')).toBeNull();
  });
});

describe('InfrastructureAgentDoctorPage connection options', () => {
  it('offers the certificate and address choices beside commands that need them', () => {
    render(() => (
      <InfrastructureAgentDoctorPage
        targets={[targetFixture({ status: 'warning', needsUpdate: true })]}
      />
    ));

    const options = screen.getByTestId('agent-doctor-connection-options');
    options.setAttribute('open', '');
    fireEvent(options, new Event('toggle'));

    fireEvent.click(
      within(options).getByRole('checkbox', { name: /Skip TLS certificate verification/ }),
    );
    expect(setInsecureMode).toHaveBeenCalledWith(true);
    fireEvent.input(within(options).getByLabelText('Custom CA certificate path (optional)'), {
      target: { value: 'C:\\Pulse\\ca.cer' },
    });
    expect(setCustomCaPath).toHaveBeenCalledWith('C:\\Pulse\\ca.cer');
    expect(within(options).getByLabelText('Connection URL (Agent → Pulse)')).toBeInTheDocument();
  });

  it('does not suggest a shell command or a new token while the agent waits for space', () => {
    const target = targetFixture({
      status: 'warning',
      needsUpdate: true,
      commandBlockedReason: 'The agent will retry automatically.',
    });
    render(() => <InfrastructureAgentDoctorPage targets={[target]} />);
    expect(screen.getByText('The agent will retry automatically.')).toBeInTheDocument();
    expect(screen.queryByText(/commands are host-local/)).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-doctor-connection-options')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /copy update command/i })).not.toBeInTheDocument();
    expect(screen.queryByText(/generate a token/i)).not.toBeInTheDocument();
  });

  it('leaves the choices out when there is no host command to change', () => {
    render(() => <InfrastructureAgentDoctorPage targets={[targetFixture()]} />);
    expect(screen.queryByTestId('agent-doctor-connection-options')).not.toBeInTheDocument();
  });
});
