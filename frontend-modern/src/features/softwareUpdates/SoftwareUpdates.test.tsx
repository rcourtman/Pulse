import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal, type JSX } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { PatrolUpdateHold } from '@/features/patrol/patrolUpdateHold';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { setKioskMode } from '@/utils/url';
import SoftwareUpdates from '@/pages/SoftwareUpdates';
import type { SecurityStatusSettingsCapabilities } from '@/types/config';
import type { Resource } from '@/types/resource';

const [resources, setResources] = createSignal<Resource[]>([]);
const [loading, setLoading] = createSignal(false);
const [error, setError] = createSignal(false);
const refetch = vi.fn(async () => []);
const [patrolHold, setPatrolHold] = createSignal<PatrolUpdateHold>();
const planned = vi.hoisted(() => ({ read: (): unknown[] => [] }));
vi.mock('@/stores/patrolUpdates', () => ({
  patrolUpdatesStore: {
    use: () => undefined,
    forResource: (id: string) => (id === 'one' ? patrolHold() : undefined),
    subjects: () => planned.read(),
    stopped: () => false,
  },
}));
const { refreshActions } = vi.hoisted(() => ({ refreshActions: vi.fn() }));
vi.mock('@/stores/updateActions', () => ({
  updateActionsStore: { use: () => undefined, all: () => [], refresh: refreshActions },
}));
vi.mock('@solidjs/router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@solidjs/router')>()),
  A: (props: JSX.AnchorHTMLAttributes<HTMLAnchorElement>) => <a {...props} />,
}));
const { planAction, getAction } = vi.hoisted(() => ({ planAction: vi.fn(), getAction: vi.fn() }));
vi.mock('@/api/resourceActions', () => ({ ResourceActionsAPI: { planAction, getAction } }));
vi.mock('@/features/actions/ActionReviewDialog', () => ({
  ActionReviewDialog: (props: { confirmLabel?: string; onClose: () => void }) => (
    <div role="dialog" aria-label="Review">
      {props.confirmLabel}
      <button onClick={() => props.onClose()}>Close review</button>
    </div>
  ),
}));
vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({ resources, loading, error, refetch }),
}));

afterEach(() => {
  cleanup();
  setKioskMode(false);
  localStorage.clear();
  planAction.mockReset();
  getAction.mockReset();
  setPatrolHold(undefined);
  planned.read = () => [];
  syncSessionPresentationPolicy({
    requiresAuth: false,
    settingsCapabilities: { infrastructureRead: true } as never,
  });
  vi.useRealTimers();
  setResources([]);
  setLoading(false);
  setError(false);
});

function server(count: number): Resource {
  return {
    id: 'one',
    type: 'agent',
    name: 'web',
    displayName: 'Web server',
    platformId: 'local',
    platformType: 'generic',
    sourceType: 'agent',
    status: 'online',
    lastSeen: Date.now(),
    agent: {
      packageUpdates: {
        manager: 'apt',
        supported: true,
        pendingCount: count,
        checkedAt: new Date().toISOString(),
        aptRefreshMarkerAt: new Date(Date.now() - 3600000).toISOString(),
        rebootRequired: true,
        packages: count ? [{ name: 'curl', installedVersion: '1.2', availableVersion: '2.1' }] : [],
      },
    },
  };
}

describe('Installing updates from the page', () => {
  const running = { label: 'Updating', detail: 'Installing now.', held: true, installing: true };
  const reason = 'The agent must run as a systemd service.';
  const gap = {
    label: 'Can’t update',
    detail: `Patrol installs nothing here. ${reason}`,
    reason,
    held: false,
  };
  const waiting = (): Resource => ({
    ...server(1),
    agent: { ...server(1).agent, commandsEnabled: true, aptCheckState: 'enabled' },
    capabilities: [{ name: 'install_os_updates' }] as Resource['capabilities'],
  });

  it('shows the local failure and next step alongside a node security finding', async () => {
    const local = waiting();
    const linkedContainerId = 'pve-601';
    setResources([
      {
        ...local,
        agent: {
          ...local.agent,
          linkedContainerId,
          packageUpdates: { ...local.agent!.packageUpdates!, error: 'failed' },
        },
      },
      {
        ...server(1),
        id: 'ct',
        type: 'system-container',
        agent: undefined,
        proxmox: {
          sourceId: linkedContainerId,
          vmid: 601,
          packageUpdates: {
            ...server(1).agent!.packageUpdates!,
            packages: [{ name: 'curl', security: true }],
          },
        },
      },
    ]);
    render(() => <SoftwareUpdates />);
    const row = screen.getByRole('row', { name: /LXC 601/ });
    expect(row.textContent).toContain('1 security');
    expect(row.textContent).toContain('Package check failed');
    expect(row.textContent).toContain('Open this row to see what to check.');
    fireEvent.click(row);
    expect(await screen.findByText(/Check the agent logs/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Install updates on/ })).toBeNull();

    // A repeated agent record must not break the link to the node report.
    setResources([...resources(), { ...resources()[0] }]);
    expect(screen.getByTestId('updates-headline').textContent).toBe(
      '1 machine has security updates. 1 needs a restart. 1 couldn’t be checked.',
    );
    expect(screen.getByRole('button', { name: 'Collapse Web server · LXC 601' })).toBeVisible();
    expect(screen.getAllByRole('button', { name: /^(Expand|Collapse) Web server/ })).toHaveLength(
      1,
    );
  });

  it('plans one machine, asks for a confirmation and keeps its result on screen', async () => {
    planAction.mockResolvedValue({ allowed: true, actionId: 'act' });
    getAction.mockResolvedValue({
      audit: { id: 'act', request: { capabilityName: 'install_os_updates' } },
    });
    setResources([waiting(), { ...waiting(), id: 'two', displayName: 'Backup' }]);
    render(() => <SoftwareUpdates />);
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    fireEvent.click(await screen.findByRole('button', { name: 'Install updates on Web server' }));
    expect((await screen.findByRole('dialog', { name: 'Review' })).textContent).toContain(
      'Install updates',
    );
    expect(planAction).toHaveBeenCalledTimes(1);
    expect(planAction.mock.calls[0][0]).toMatchObject({
      resourceId: 'one',
      capabilityName: 'install_os_updates',
      params: {},
    });
    // The machine changes section once its updates are in.
    setResources([server(0)]);
    expect(screen.getByRole('dialog', { name: 'Review' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Close review' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('says what Patrol decided before somebody installs by hand', async () => {
    setPatrolHold({
      label: 'Patrol stopped',
      detail: 'Patrol stopped after a failed update.',
      held: true,
    });
    setResources([waiting()]);
    render(() => <SoftwareUpdates />);
    expect(screen.getByRole('row', { name: /Web server.*Patrol stopped/ })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    expect(await screen.findByText(/Patrol stopped after a failed update/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'View Patrol schedules' })).toHaveAttribute(
      'href',
      '/patrol/protection',
    );
    expect(screen.getByRole('button', { name: 'Install updates on Web server' })).toBeEnabled();
  });

  it('only removes the manual install while Patrol is installing on this machine', async () => {
    const install = () => screen.queryByRole('button', { name: 'Install updates on Web server' });
    setPatrolHold(running);
    setResources([waiting(), { ...waiting(), id: 'two', displayName: 'Backup' }]);
    render(() => <SoftwareUpdates />);
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    expect(await screen.findByText(/Installing now/)).toBeInTheDocument();
    expect(install()).toBeNull();
    fireEvent.click(screen.getByRole('row', { name: /Backup/ }));
    expect(await screen.findByRole('button', { name: 'Install updates on Backup' })).toBeEnabled();
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    setPatrolHold({ label: 'Checking', detail: 'Verifying the last update.', held: true });
    expect(install()).toBeEnabled();
    setPatrolHold(running);
    expect(install()).toBeNull();
    setPatrolHold({ label: 'Held', detail: 'An earlier update failed.', held: true });
    expect(install()).toBeEnabled();
    expect(planAction).not.toHaveBeenCalled();
  });

  it.each(['linked', 'missing', 'ambiguous', 'conflict'])(
    'respects a %s guest identity when Patrol installs',
    async (state) => {
      const linkedVmId = 'node-101';
      const host = waiting();
      host.id = 'agent';
      host.agent!.linkedVmId = linkedVmId;
      if (state === 'conflict') host.agent!.identityConflict = { hostnames: ['web', 'db'] };
      const guest: Resource = {
        ...server(0),
        type: 'vm',
        agent: undefined,
        displayName: 'Guest',
        proxmox: { sourceId: linkedVmId, vmid: 101 },
      };
      setPatrolHold(running);
      setResources([
        host,
        ...(state === 'missing' ? [] : [guest]),
        ...(state === 'ambiguous' ? [{ ...guest, id: 'duplicate' }] : []),
      ]);
      render(() => <SoftwareUpdates />);
      fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
      await screen.findByRole('heading', { name: 'APT' });
      if (state === 'conflict')
        expect(screen.getByText(/Resolve the shared agent identity/)).toBeInTheDocument();
      const install = () => screen.queryByRole('button', { name: /Install updates on Web server/ });
      if (state === 'linked') {
        expect(screen.getByText(/Installing now/)).toBeInTheDocument();
        expect(install()).toBeNull();
        setPatrolHold(undefined);
        expect(install()).toBeEnabled();
      } else {
        expect(screen.queryByText(/Installing now/)).toBeNull();
        if (state === 'conflict') expect(install()).toBeNull();
        else expect(install()).toBeEnabled();
      }
    },
  );

  it.each(['guest', 'agent'])(
    'shows the %s install once across both container reports',
    async (scheduled) => {
      const linkedContainerId = 'node-601';
      const local = waiting();
      setPatrolHold(running);
      setResources([
        {
          ...local,
          id: scheduled === 'agent' ? 'one' : 'agent',
          agent: { ...local.agent, linkedContainerId },
        },
        {
          ...local,
          id: scheduled === 'guest' ? 'one' : 'guest',
          type: 'system-container',
          agent: undefined,
          displayName: 'Guest',
          proxmox: {
            sourceId: linkedContainerId,
            vmid: 601,
            packageUpdates: local.agent!.packageUpdates,
          },
        },
      ]);
      render(() => <SoftwareUpdates />);
      fireEvent.click(screen.getByRole('row', { name: /LXC 601/ }));
      expect(await screen.findByText(/Installing now/)).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /Install updates on/ })).toBeNull();
      setPatrolHold(undefined);
      expect(screen.getAllByRole('button', { name: /Install updates on/ })).toHaveLength(2);
    },
  );

  it('shows a shared refusal once and keeps a different manual refusal', async () => {
    setPatrolHold(gap);
    const refused = (message: string) => ({
      ...waiting(),
      actionReadiness: [{ name: 'install_os_updates', available: false, reason: message }],
    });
    setResources([refused(reason)]);
    render(() => <SoftwareUpdates />);
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    expect(await screen.findByText(/Patrol installs nothing here/)).toBeInTheDocument();
    expect(screen.getAllByText(/systemd service/)).toHaveLength(1);
    setResources([refused('The agent is offline.')]);
    expect(screen.getByText('The agent is offline.')).toBeInTheDocument();
    expect(screen.getByText(/systemd service/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Install updates on/ })).toBeNull();
  });

  it('keeps a planning refusal visible once when Patrol reports the same reason', async () => {
    setPatrolHold(gap);
    planAction
      .mockRejectedValueOnce(new Error(reason))
      .mockRejectedValueOnce(new Error('The agent is offline.'));
    setResources([waiting()]);
    render(() => <SoftwareUpdates />);
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    const install = await screen.findByRole('button', { name: /Install updates on/ });
    fireEvent.click(install);
    expect(await screen.findByRole('alert')).toHaveTextContent(reason);
    expect(screen.getAllByText(/systemd service/)).toHaveLength(1);
    fireEvent.click(install);
    expect(await screen.findByText('The agent is offline.')).toBeInTheDocument();
    expect(screen.getByText(/systemd service/)).toBeInTheDocument();
  });

  it.each(['Patrol starts installing', 'the row closes'])(
    'skips a stale review when %s during preparation',
    async (change) => {
      planAction.mockResolvedValue({ allowed: true, actionId: 'act' });
      getAction.mockImplementation(async () => {
        if (change === 'the row closes')
          fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
        else setPatrolHold(running);
        return { audit: { id: 'act', request: { capabilityName: 'install_os_updates' } } };
      });
      setResources([waiting()]);
      render(() => <SoftwareUpdates />);
      fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
      fireEvent.click(await screen.findByRole('button', { name: /Install updates on/ }));
      await vi.waitFor(() => expect(getAction).toHaveBeenCalledWith('act'));
      expect(screen.queryByRole('button', { name: /Install updates on/ })).toBeNull();
      expect(screen.queryByRole('dialog')).toBeNull();
    },
  );

  it('uses the public refusal reason without exposing other plan details', async () => {
    const reason = 'The host package manager is busy.';
    planAction.mockRejectedValue(
      Object.assign(new Error('Action execution is unavailable'), {
        details: { reason, detail: 'Internal diagnostic' },
      }),
    );
    setResources([waiting()]);
    render(() => <SoftwareUpdates />);
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    fireEvent.click(await screen.findByRole('button', { name: /Install updates on/ }));
    expect((await screen.findByRole('alert')).textContent).toBe(reason);
    setPatrolHold(running);
    expect(screen.queryByRole('alert')).toBeNull();
    setPatrolHold(undefined);
    expect(screen.getByRole('button', { name: /Install updates on/ })).toBeEnabled();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('shows why the server refused', async () => {
    planAction.mockRejectedValue(new Error('The agent is not connected.'));
    setResources([waiting()]);
    render(() => <SoftwareUpdates />);
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    fireEvent.click(await screen.findByRole('button', { name: /Install updates on/ }));
    expect((await screen.findByRole('alert')).textContent).toBe('The agent is not connected.');
  });

  it('offers nothing to run in a read-only session', async () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: true,
        readOnly: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });
    setResources([waiting()]);
    render(() => <SoftwareUpdates />);
    expect(screen.queryByText('Got it')).toBeNull();
    expect(screen.getByRole('button', { name: 'Setup guide' })).toBeEnabled();
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    expect(await screen.findByText('curl')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Install updates/ })).toBeNull();
  });

  it('flags and filters security updates', async () => {
    const urgent = server(1);
    urgent.agent!.packageUpdates!.packages = [{ name: 'openssl', security: true }];
    setResources([{ ...server(1), id: 'two', displayName: 'Backup' }, urgent]);
    render(() => <SoftwareUpdates />);
    expect(screen.getByRole('row', { name: /Web server/ }).textContent).toContain('1 security');
    fireEvent.click(screen.getByRole('button', { name: 'Security updates 1' }));
    expect(screen.queryByText('Backup')).toBeNull();
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    expect(await screen.findByText('Security')).toBeTruthy();
  });
});

describe('Updates as a section of another page', () => {
  const container = (): Resource =>
    ({
      ...server(0),
      id: 'app',
      type: 'app-container',
      name: 'plex',
      displayName: 'plex',
      platformType: 'docker',
      agent: undefined,
      docker: { updateStatus: { updateAvailable: true, lastChecked: new Date().toISOString() } },
    }) as unknown as Resource;
  const machine = (): Resource => ({ ...server(1), type: 'agent', platformType: 'agent' });
  const node = (): Resource => ({
    ...server(1),
    id: 'pve',
    type: 'agent',
    displayName: 'pve1',
    platformType: 'proxmox-pve',
  });

  it.each([
    ['docker', 'plex'],
    ['standalone', 'Web server'],
    ['proxmox', 'pve1'],
  ] as const)('lists on %s only what that page is about, and leads to the rest', (page, name) => {
    setResources([container(), machine(), node()]);
    render(() => <SoftwareUpdates page={page} />);
    for (const other of ['plex', 'Web server', 'pve1']) {
      expect(screen.queryAllByRole('row', { name: new RegExp(other) }).length > 0).toBe(
        other === name,
      );
    }
    // The page around it already has a title.
    expect(screen.queryByRole('heading', { name: 'Software updates' })).toBeNull();
    expect(screen.getByTestId('updates-headline').textContent).toBe(
      page === 'docker' ? '1 thing has updates.' : '1 thing has updates. 1 needs a restart.',
    );
    // The introduction speaks of every update, so it stays on the full page.
    expect(screen.queryByRole('region', { name: 'Every waiting update in one place' })).toBeNull();
    expect(screen.getByRole('link', { name: 'All software updates' })).toHaveAttribute(
      'href',
      '/software-updates',
    );
  });

  it.each(['digests', 'owner'])(
    'returns focus to the Docker row on Escape from the %s',
    async (from) => {
      const app = container();
      app.docker!.updateStatus!.currentDigest = 'sha256:installed';
      setResources([app]);
      render(() => <SoftwareUpdates page="docker" />);
      const trigger = screen.getByRole('button', { name: 'Expand plex' });
      fireEvent.click(trigger);
      const control =
        from === 'digests'
          ? await screen.findByText('Installed digest', { selector: 'summary' })
          : await screen.findByRole('link', { name: 'Open plex' });
      control.focus();
      expect(control).toHaveFocus();
      fireEvent.keyDown(control, { key: 'Escape' });
      expect(trigger).toHaveAttribute('aria-expanded', 'false');
      expect(trigger).toHaveFocus();
    },
  );

  it('aligns phone findings with the first line of each result only on the full page', () => {
    const urgent = machine();
    urgent.agent!.packageUpdates!.packages = [{ name: 'openssl', security: true }];
    setResources([urgent, { ...server(0), id: 'other', displayName: 'Backup' }]);
    const [page, setPage] = createSignal<'standalone'>();
    render(() => <SoftwareUpdates page={page()} />);
    const finding = () => screen.getByRole('row', { name: /Web server/ });
    expect(finding()).toHaveTextContent('1 security');
    expect(finding()).toHaveTextContent('Restart required');
    expect(finding()).toHaveClass('max-sm:*:align-top');
    expect(screen.getByRole('row', { name: /Backup/ })).not.toHaveClass('max-sm:*:align-top');
    setPage('standalone');
    expect(finding()).not.toHaveClass('max-sm:*:align-top');
  });

  it('offers no way out when nothing is elsewhere', () => {
    setResources([machine()]);
    render(() => <SoftwareUpdates page="standalone" />);
    expect(screen.queryByRole('link', { name: 'All software updates' })).toBeNull();
  });
});

describe('Software updates', () => {
  const introduction = () =>
    screen.getByRole('region', { name: 'Every waiting update in one place' });
  const button = (name: string | RegExp) => screen.getByRole('button', { name });
  const setup = () => button('Setup guide');
  async function checkGuide(link: 'Linux agent setup' | 'Docker setup') {
    const trigger = setup();
    fireEvent.click(trigger);
    expect(await screen.findByRole('link', { name: link })).toBeInTheDocument();
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(trigger).toHaveFocus();
  }
  const off: Resource = {
    ...server(0),
    id: 'off',
    displayName: 'Library',
    agent: { aptCheckState: 'disabled-after-upgrade' },
  };
  const image: Resource = {
    ...server(0),
    id: 'image',
    type: 'app-container',
    displayName: 'Worker',
    agent: undefined,
    docker: { image: 'api:edge' },
  };

  it('keeps one setup guide through new reports and introduction dismissal', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: {
        infrastructureRead: true,
        alertPolicyWrite: true,
      } as SecurityStatusSettingsCapabilities,
    });
    setResources([off]);
    render(() => <SoftwareUpdates />);
    expect(introduction()).toAppearBefore(screen.getByRole('row', { name: /Library/ }));
    expect(introduction()).toHaveTextContent(/You choose which machines to check/);
    expect(introduction()).toHaveTextContent(/installs nothing unless you confirm/);
    expect(introduction()).not.toHaveTextContent(/container images/i);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    const trigger = setup();
    expect(within(introduction()).getAllByRole('button')).toEqual([button('Got it')]);
    expect(trigger).toAppearBefore(screen.getByText('All excluded'));
    expect(trigger).toHaveAttribute('aria-haspopup', 'dialog');
    trigger.focus();
    fireEvent.click(trigger);
    await screen.findByRole('dialog', { name: 'Update checks' });
    const close = button('Close setup guide');
    expect(close).toHaveFocus();
    setResources([off, server(1)]);
    expect(close).toHaveFocus();
    fireEvent.keyDown(close, { key: 'Tab', shiftKey: true });
    expect(screen.getByRole('link', { name: 'Configure package alerts' })).toHaveFocus();
    fireEvent.keyDown(document, { key: 'Tab' });
    setResources([off]);
    expect(close).toHaveFocus();
    expect(button('Machines')).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('link', { name: 'Linux agent setup' })).toHaveAttribute(
      'href',
      '/settings/infrastructure?add=linux-host',
    );
    expect(screen.queryByText(/PULSE_ENABLE_APT/)).toBeNull();
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(trigger).toHaveFocus();
    expect(planAction).not.toHaveBeenCalled();
    fireEvent.click(button('Got it'));
    expect(screen.queryByText('Got it')).toBeNull();
    expect(screen.queryByText('Choose machines to check')).toBeNull();
    expect(setup()).toBe(trigger);
    cleanup();
    render(() => <SoftwareUpdates />);
    expect(screen.queryByText('Got it')).toBeNull();
  });

  it('keeps focus on setup and dismissal as findings appear and clear', () => {
    setResources([off]);
    render(() => <SoftwareUpdates />);
    for (const control of [setup(), button('Got it')]) {
      control.focus();
      setResources([off, server(1)]);
      expect(control).toHaveFocus();
      setResources([off]);
      expect(control).toHaveFocus();
    }
  });

  it('introduces the page above the findings and shows coverage once', () => {
    const urgent = server(1);
    urgent.agent!.packageUpdates!.packages = [{ name: 'openssl', security: true }];
    setResources([off, urgent]);
    render(() => <SoftwareUpdates />);
    const row = screen.getByRole('row', { name: /Web server/ });
    expect(screen.getByTestId('updates-headline')).toAppearBefore(introduction());
    expect(screen.getByTestId('updates-headline')).toAppearBefore(screen.getByRole('searchbox'));
    expect(setup()).toAppearBefore(row);
    expect(button('Security updates 1')).toAppearBefore(row);
    expect(button('Restart required 1')).toAppearBefore(row);
    expect(
      within(screen.getByRole('group', { name: 'Machines' })).getByRole('button', {
        name: 'Off or not set up, 1',
      }),
    ).toAppearBefore(row);
    expect(introduction()).toAppearBefore(row);
    expect(screen.getByText('1 of 1')).toBeInTheDocument();
    expect(introduction()).not.toHaveTextContent('1 of 1');
    setResources([server(0)]);
    expect(introduction()).toAppearBefore(screen.getByRole('row', { name: /Restart required/ }));
  });

  it('keeps one guide in kiosk mode without dismissing the first step', () => {
    setKioskMode(true);
    setResources([off]);
    render(() => <SoftwareUpdates />);
    expect(screen.queryByText('Got it')).toBeNull();
    expect(screen.queryByText('Choose machines to check')).toBeNull();
    expect(setup()).toBeInTheDocument();
    setKioskMode(false);
    expect(introduction()).toContainElement(button('Got it'));
    expect(setup()).toBeInTheDocument();
  });

  it('defaults to machines in a mixed fleet and to images for an image-only finding', async () => {
    const updateStatus = { updateAvailable: true, lastChecked: new Date().toISOString() };
    const changed = { ...image, docker: { ...image.docker, updateStatus } };
    setResources([off, changed]);
    render(() => <SoftwareUpdates />);
    expect(introduction()).toAppearBefore(screen.getByRole('row', { name: /Worker/ }));
    expect(screen.queryByRole('button', { name: 'Choose machines to check' })).toBeNull();
    await checkGuide('Linux agent setup');
    setResources([changed]);
    expect(introduction()).not.toHaveTextContent(/machines/i);
    expect(screen.queryByText('Choose machines to check')).toBeNull();
    await checkGuide('Docker setup');
  });

  it('dates local zeros from the recorded refresh and expires them while the page is open', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
    const resource = server(0);
    const report = resource.agent!.packageUpdates!;
    report.aptRefreshMarkerAt = new Date(Date.now() - 12 * 3600000).toISOString();
    setResources([resource]);
    render(() => <SoftwareUpdates />);
    const row = () => screen.getByRole('row', { name: /Web server/ });
    expect(screen.getByText('1 of 1')).toBeTruthy();
    expect(row().textContent).toContain('No updates found in local lists');
    expect(row().textContent).toContain('APT list refresh recorded 12h ago');
    expect(screen.getByText(/lists stored on each machine/)).toBeTruthy();
    expect(Array.from(row().querySelectorAll('time'), (t) => t.dateTime)).toEqual([
      report.aptRefreshMarkerAt,
      report.checkedAt,
    ]);
    fireEvent.click(row());
    expect(await screen.findByText(/Some repositories may have failed to refresh/)).toBeTruthy();
    vi.advanceTimersByTime(3600000);
    expect(row().textContent).toContain('APT list refresh recorded 13h ago');
    // Jump to the last minute, then let the mounted clock expire the result.
    // Replaying all 4,200 intermediate ticks can exhaust the test timeout.
    vi.setSystemTime(Date.now() + 35 * 3600000 - 60000);
    vi.advanceTimersByTime(60000);
    expect(
      await screen.findByText('Last check was over a day ago', { selector: 'p' }),
    ).toBeTruthy();
    // The agent keeps checking, against the same old lists.
    report.checkedAt = new Date().toISOString();
    setResources([{ ...resource }]);
    expect(await screen.findByText(/Some repositories may have failed to refresh/)).toBeTruthy();
    vi.advanceTimersByTime(60000);
    expect(screen.getByText('0 of 1')).toBeTruthy();
    expect(screen.getByRole('button', { name: /Restart required 1/ })).toBeTruthy();
    expect(row().textContent).toContain('APT list refresh over 2 days ago');
    expect(row().textContent).not.toContain('No updates found');
    expect(await screen.findByText('The agent last reported 0 pending packages.')).toBeTruthy();
  });

  it('opens with the answer, and says what to do about what it could not check', () => {
    const old = { ...server(0), id: 'old', displayName: 'Old lists' };
    old.agent!.packageUpdates!.aptRefreshMarkerAt = new Date(
      Date.now() - 3 * 24 * 60 * 60_000,
    ).toISOString();
    setResources([server(2), old]);
    render(() => <SoftwareUpdates />);
    const answer = '1 machine has package updates. 2 need a restart. 1 couldn’t be checked.';
    expect(screen.getByTestId('updates-headline').textContent).toBe(answer);
    const group = screen.getByRole('region', { name: 'Couldn’t check' });
    expect(introduction()).toAppearBefore(group);
    expect(group.textContent).toContain('Run “apt-get update” on this machine.');
    // A search narrows the list, not the answer.
    fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'curl' } });
    expect(screen.getByTestId('updates-headline').textContent).toBe(answer);
  });

  it('keeps the fleet answer above progress when a filter shows only excluded machines', () => {
    const urgent = server(3);
    urgent.agent!.packageUpdates!.packages = [{ name: 'openssl', security: true }];
    const updateStatus = { updateAvailable: true, lastChecked: new Date().toISOString() };
    setResources([urgent, { ...image, docker: { ...image.docker, updateStatus } }, off]);
    planned.read = () => [
      {
        resource_id: 'image',
        name: 'Worker',
        type: 'app-container',
        status: { installing: true },
        plan: { progress: { started_at: new Date().toISOString() } },
      },
    ];
    render(() => <SoftwareUpdates />);
    const headline = screen.getByTestId('updates-headline');
    const answer =
      '1 machine has security updates. 1 container has an image update. 1 needs a restart.';
    expect(headline.textContent).toBe(answer);
    expect(headline).toAppearBefore(introduction());
    expect(headline).toAppearBefore(screen.getByTestId('update-progress'));
    fireEvent.click(button('Off or not set up, 1'));
    expect(screen.getByRole('row', { name: /Library/ })).toBeVisible();
    expect(screen.queryByRole('row', { name: /Web server/ })).toBeNull();
    expect(headline.textContent).toBe(answer);
    expect(screen.getByTestId('update-progress')).toHaveTextContent('Updating');
  });

  it.each(['', 'curl'])(
    'returns Escape from the owner link to its row with search "%s"',
    async (query) => {
      setResources([
        { ...server(1), id: 'other', displayName: 'Backup' },
        { ...server(2), platformType: 'agent' },
      ]);
      render(() => <SoftwareUpdates />);
      if (query) fireEvent.input(screen.getByRole('searchbox'), { target: { value: query } });
      const trigger = button('Expand Web server');
      const row = trigger.closest('tr')!;
      row.scrollIntoView = vi.fn();
      trigger.focus();
      fireEvent.keyDown(trigger, { key: 'Enter' });
      expect(trigger).toHaveAttribute('aria-expanded', 'true');
      const owner = await screen.findByRole('link', { name: 'Open Web server' });
      owner.focus();
      expect(owner).toHaveFocus();
      fireEvent.keyDown(owner, { key: 'Escape' });
      expect(trigger).toHaveAttribute('aria-expanded', 'false');
      expect(trigger).toHaveFocus();
      expect(row.scrollIntoView).toHaveBeenCalledWith({ block: 'nearest' });
      expect(owner).not.toBeInTheDocument();
      expect(screen.getByRole('searchbox')).toHaveValue(query);
      if (query) expect(screen.getAllByText('curl')).toHaveLength(2);
    },
  );

  it('counts each resource ID once and keeps separate machines with the same name', () => {
    const machine = server(3);
    setResources([machine, server(0), { ...machine, id: 'two' }]);
    render(() => <SoftwareUpdates />);
    expect(screen.getByTestId('updates-headline').textContent).toBe(
      '2 machines have package updates. 2 need a restart.',
    );
    expect(button('With updates, 2')).toBeVisible();
    expect(screen.getAllByRole('row', { name: /Web server/ })).toHaveLength(2);
  });

  it('keeps the disclosure reachable after an open machine moves into a collapsed group', async () => {
    const clear = server(0);
    clear.agent!.packageUpdates!.rebootRequired = false;
    const other = { ...clear, id: 'other', displayName: 'Backup' };
    setResources([{ ...server(1), platformType: 'agent' }, other]);
    render(() => <SoftwareUpdates />);
    fireEvent.click(button('Expand Web server'));
    await screen.findByRole('link', { name: 'Open Web server' });
    setResources([{ ...clear, platformType: 'agent' }, other]);
    const owner = await screen.findByRole('link', { name: 'Open Web server' });
    owner.focus();
    fireEvent.keyDown(owner, { key: 'Escape' });
    expect(button('Expand Web server')).toHaveFocus();
    expect(button(/No updates reported/)).toHaveAttribute('aria-expanded', 'true');
  });

  it('keeps the refresh age with the count it describes', () => {
    const resource = server(2);
    const proxmox = {
      pendingUpdatesStatus: 'checked',
      pendingUpdatesCheckedAt: new Date().toISOString(),
      pendingUpdates: 0,
    } as const;
    setResources([resource]);
    render(() => <SoftwareUpdates />);
    const row = () => screen.getByRole('row', { name: /Web server/ });
    expect(row().textContent).toContain('APT list refresh recorded 1h ago');
    setResources([{ ...resource, proxmox }]);
    expect(row().textContent).toContain('APT · 2 packages');
    setResources([{ ...resource, proxmox: { ...proxmox, pendingUpdates: 5 } }]);
    expect(row().textContent).toContain('Proxmox · 5 packages');
    expect(row().textContent).not.toContain('refresh recorded');
    setResources([{ ...resource, proxmox, agent: { ...resource.agent, stale: true } }]);
    expect(row().textContent).toContain('Proxmox · No updates reported');
    expect(row().textContent).not.toContain('refresh recorded');
    setResources([{ ...resource, agent: { ...resource.agent, aptCheckState: 'disabled' } }]);
    expect(row().textContent).toContain('APT checks are off');
    expect(row().textContent).not.toContain('refresh recorded');
  });

  it('explains either higher count only while both package reports are current', async () => {
    const resource = server(2);
    const proxmox = {
      pendingUpdatesStatus: 'checked',
      pendingUpdatesCheckedAt: new Date().toISOString(),
    } as const;
    const explanation =
      'APT and Proxmox report different package counts. The list shows the higher count.';
    setResources([{ ...resource, proxmox }]);
    render(() => <SoftwareUpdates />);
    fireEvent.click(button('Expand Web server'));
    expect(await screen.findByText(explanation)).toBeVisible();
    expect(screen.getByText('APT · 2 packages')).toBeVisible();
    expect(screen.getByText('0 pending packages reported.')).toBeVisible();

    const higher = { ...proxmox, pendingUpdates: 5 };
    setResources([{ ...resource, proxmox: higher }]);
    expect(screen.getByText(explanation)).toBeVisible();
    expect(screen.getByText('Proxmox · 5 packages')).toBeVisible();
    expect(screen.getByText('2 pending packages reported.')).toBeVisible();
    expect(screen.getByText('5 pending packages reported.')).toBeVisible();

    setResources([{ ...resource, proxmox: { ...proxmox, pendingUpdates: 2 } }]);
    expect(screen.queryByText(explanation)).toBeNull();
    setResources([{ ...resource, proxmox: { ...higher, pendingUpdatesStatus: 'unavailable' } }]);
    expect(screen.queryByText(explanation)).toBeNull();
    setResources([{ ...resource, proxmox: higher, agent: { ...resource.agent, stale: true } }]);
    expect(screen.queryByText(explanation)).toBeNull();
    expect(screen.getByText('The agent last reported 2 pending packages.')).toBeVisible();
  });

  it('keeps exact image digests behind one disclosure across live reports', async () => {
    const currentDigest = 'sha256:' + 'a'.repeat(64);
    const latestDigest = 'sha256:' + 'b'.repeat(64);
    const status = {
      updateAvailable: true,
      currentDigest,
      latestDigest,
      lastChecked: new Date().toISOString(),
    };
    const report = (updateStatus: NonNullable<Resource['docker']>['updateStatus']) =>
      setResources([{ ...image, docker: { ...image.docker, updateStatus } }, server(1)]);
    report(status);
    render(() => <SoftwareUpdates />);
    fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'API:EDGE' } });
    expect(screen.queryByText('Web server')).toBeNull();
    fireEvent.click(button('Expand Worker'));
    const summary = await screen.findByText(/Available digest/, { selector: 'summary' });
    const details = summary.closest('details')!;
    expect(summary).toHaveTextContent('Installed digest');
    expect(details.open).toBe(false);
    expect(screen.getByText('The registry reports a different image.')).toBeVisible();
    fireEvent.click(summary);
    expect(within(details).getByText(currentDigest)).toBeVisible();
    expect(within(details).getByText(latestDigest)).toBeVisible();

    const next = 'sha256:' + 'c'.repeat(64);
    report({ ...status, latestDigest: next });
    expect(within(details).getByText(next)).toBeVisible();
    expect(screen.queryByText(latestDigest)).toBeNull();
    fireEvent.click(summary);
    expect(details.open).toBe(false);
    report({ ...status, latestDigest: '   ' });
    expect(summary).toHaveTextContent(/^Installed digest$/);
    expect(details.querySelectorAll('code')).toHaveLength(1);
    report({ ...status, currentDigest: undefined });
    expect(summary).toHaveTextContent(/^Available digest$/);
    expect(details.open).toBe(false);
    report({ ...status, updateAvailable: false, currentDigest: '   ' });
    expect(screen.queryByText(/digest/i, { selector: 'summary' })).toBeNull();
    expect(screen.getByText('Update the Pulse agent on its host.')).toBeVisible();
    expect(screen.queryByText(latestDigest)).toBeNull();
  });

  it('retains the expanded machine across updates and removes vanished rows', async () => {
    setResources([server(2)]);
    render(() => <SoftwareUpdates />);
    const button = screen.getByRole('button', { name: /Web server/ });
    fireEvent.click(button);
    expect(await screen.findByText('curl')).toBeTruthy();
    expect(screen.getByText(/Version details unavailable for 1 package/)).toBeTruthy();
    setResources([server(1)]);
    expect(button.getAttribute('aria-expanded')).toBe('true');
    expect(screen.queryByText(/Version details unavailable/)).toBeNull();
    fireEvent.click(button);
    expect(screen.queryByText('curl')).toBeNull();
    setResources([]);
    expect(screen.queryByText('Web server')).toBeNull();
  });

  it('combines package search and status filters, then clears them together', () => {
    setResources([server(2), { ...server(1), id: 'two', displayName: 'Backup', agent: undefined }]);
    render(() => <SoftwareUpdates />);
    fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'CuRL' } });
    expect(screen.queryByText('Backup')).toBeNull();
    expect(screen.getByText('1 matching check')).toHaveAttribute('role', 'status');
    fireEvent.click(screen.getByRole('button', { name: /Needs checking/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(screen.queryByText(/matching check/)).toBeNull();
    expect(screen.getByText('Backup')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /Restart required 1/ }));
    expect(screen.getByText('Web server')).toBeTruthy();
    expect(screen.queryByText('Backup')).toBeNull();
  });

  it('brings matching versions forward and says when there may be more', async () => {
    const machine = server(8);
    const report = machine.agent!.packageUpdates!;
    report.aptRefreshMarkerAt = undefined;
    report.packages = Array.from({ length: 7 }, (_, i) => ({
      name: 'tool-' + i,
      installedVersion: '1',
      availableVersion: '2',
    }));
    setResources([machine]);
    render(() => <SoftwareUpdates />);
    const machines = within(screen.getByRole('group', { name: 'Machines' }));
    expect(machines.getByRole('button', { name: 'With updates, 1' })).toBeTruthy();
    expect(screen.getByText('APT · 8 packages')).toBeTruthy();
    expect(screen.getByText(/refresh unknown. There may be more/)).toBeTruthy();
    fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'TOOL-6' } });
    expect(screen.getByText(/Some lists are incomplete/)).toBeInTheDocument();
    expect(await screen.findByText('tool-6')).toBeTruthy();
    expect(screen.queryByText('tool-0')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /Web server/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Show all 7 reported' }));
    expect(screen.getByText('tool-0')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Show matches' }));
    expect(screen.queryByText('tool-0')).toBeNull();
    expect(screen.getByText(/Version details unavailable for 1 package/)).toBeTruthy();
  });

  it('keeps coverage and filters scoped to the same kind, including unknown and excluded rows', () => {
    const failed = server(0);
    failed.agent!.packageUpdates!.error = 'failed';
    const disabled = {
      ...server(1),
      id: 'off',
      displayName: 'Disabled',
      agent: { aptCheckState: 'disabled' as const },
    };
    setResources([failed, image, disabled]);
    render(() => <SoftwareUpdates />);
    const button = (kind: string, name: string) =>
      within(screen.getByRole('group', { name: kind })).getByRole('button', { name });
    expect(introduction()).toAppearBefore(screen.getByRole('row', { name: /Web server/ }));
    expect(screen.getAllByText('0 of 1')).toHaveLength(2);
    expect(button('Machines', 'None reported unknown').hasAttribute('disabled')).toBe(true);
    fireEvent.click(button('Machines', 'Needs checking, 1'));
    expect(screen.getByText('Web server')).toBeTruthy();
    expect(screen.queryByText('Worker')).toBeNull();
    fireEvent.click(button('Container images', 'Needs checking, 1'));
    expect(screen.getByText('Worker')).toBeTruthy();
    expect(screen.queryByText('Web server')).toBeNull();
    fireEvent.click(button('Machines', 'Off or not set up, 1'));
    expect(screen.getByText('Disabled')).toBeTruthy();
    setResources([disabled]);
    expect(screen.getByText('All excluded')).toBeTruthy();
    expect(screen.queryByText('Container images')).toBeNull();
    setResources([server(1)]);
    const active = button('Machines', 'Off or not set up, 0');
    expect(active.getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(active);
    expect(screen.getByText('Web server')).toBeTruthy();
  });

  it('does not send viewers to an inaccessible installer, or enable checks by opening help', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { infrastructureRead: false } as never,
    });
    render(() => <SoftwareUpdates />);
    fireEvent.click(screen.getByRole('button', { name: 'Setup guide' }));
    await screen.findByRole('dialog', { name: 'Update checks' });
    expect(screen.getByText(/Ask your Pulse administrator/)).toBeTruthy();
    expect(screen.queryByRole('link')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /How to turn checks off/ }));
    expect(screen.getByText('PULSE_ENABLE_APT_UPDATE_CHECKS=false')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'What the agent checks and shares' }));
    expect(screen.getByText(/It also reads the names, sizes and dates/)).toBeTruthy();
    expect(screen.getByText(/Kernel inventory requires a separate opt-in/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Container images' }));
    expect(screen.queryByRole('link')).toBeNull();
    expect(screen.queryByText(/PULSE_ENABLE_APT/)).toBeNull();
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { infrastructureRead: true } as never,
      tokenScopes: ['settings:read'],
    });
    expect(screen.queryByRole('link')).toBeNull();
    syncSessionPresentationPolicy({
      settingsCapabilities: { infrastructureRead: true } as never,
      presentationPolicy: {
        demoMode: true,
        readOnly: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('distinguishes a missing guest report from consent, identity and connection problems', async () => {
    const guest = { ...server(1), type: 'vm' as const, agent: undefined };
    setResources([guest]);
    render(() => <SoftwareUpdates />);
    const expand = () => fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    expand();
    expect(await screen.findByText(/inside this VM/)).toBeTruthy();
    const setup = () => screen.queryByRole('button', { name: 'Package setup' });
    expect(setup()).toBeTruthy();
    fireEvent.click(setup()!);
    await screen.findByRole('dialog', { name: 'Update checks' });
    expect(button('Machines')).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(screen.getByRole('button', { name: /How to turn checks off/ }));
    setResources([{ ...guest, lastSeen: Date.now() }]);
    expect(screen.getByText('PULSE_ENABLE_APT_UPDATE_CHECKS=false')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Close setup guide' }));
    setResources([{ ...guest, agent: { aptCheckState: 'enabled' } }]);
    expect(await screen.findByText(/APT checks are on/)).toBeTruthy();
    expect(setup()).toBeTruthy();
    setResources([
      {
        ...guest,
        agent: { identityConflict: {} as NonNullable<Resource['agent']>['identityConflict'] },
      },
    ]);
    expect(await screen.findByText(/Resolve the shared agent identity/)).toBeTruthy();
    expect(setup()).toBeNull();
    setResources([{ ...guest, status: 'offline' }]);
    expect(await screen.findByText(/online again/)).toBeTruthy();
    expect(setup()).toBeNull();
    setResources([{ ...guest, agent: { aptCheckState: 'disabled-after-upgrade' } }]);
    expect(await screen.findByText(/You can leave checks off/)).toBeTruthy();
    expect(setup()).toBeTruthy();
    setResources([{ ...guest, agent: { aptCheckState: 'unsupported' } }]);
    expect(await screen.findByText(/only on systems that use APT/)).toBeTruthy();
    expect(setup()).toBeNull();
  });

  it('keeps list freshness and setup guidance relevant to the results', async () => {
    setResources([off, image]);
    render(() => <SoftwareUpdates />);
    const input = screen.getByRole('searchbox');
    expect(introduction()).toHaveTextContent(/container images/i);
    const images = within(screen.getByRole('group', { name: 'Container images' })).getByRole(
      'button',
      { name: 'Needs checking, 1' },
    );
    fireEvent.click(images);
    await checkGuide('Docker setup');
    fireEvent.click(images);
    setResources([off, server(2), image]);
    expect(images).toAppearBefore(screen.getByRole('row', { name: /APT · 2 packages/ }));
    expect(screen.getByText(/lists stored on each machine/)).toBeTruthy();
    fireEvent.input(input, { target: { value: 'api:edge' } });
    expect(screen.queryByText(/lists stored on each machine/)).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Setup guide' }));
    const dialog = await screen.findByRole('dialog', { name: 'Update checks' });
    expect(dialog.textContent).toContain('Docker');
    expect(dialog.textContent).not.toContain('How to turn checks on');
    fireEvent.click(screen.getByRole('button', { name: 'Close setup guide' }));
    fireEvent.input(input, { target: { value: 'missing' } });
    expect(screen.getByText('No matching checks.')).toBeInTheDocument();
    expect(introduction()).toAppearBefore(input);
    await checkGuide('Linux agent setup');
    input.focus();
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(input).not.toHaveFocus();
    expect(input).toHaveValue('');
    expect(screen.getByText(/lists stored on each machine/)).toBeTruthy();
  });

  it('starts missing image help on the container host and keeps APT instructions closed', async () => {
    setResources([
      { ...server(1), type: 'app-container', agent: undefined, docker: { image: 'app:latest' } },
    ]);
    render(() => <SoftwareUpdates />);
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Setup guide' }));
    await screen.findByRole('dialog', { name: 'Update checks' });
    expect(screen.getByRole('link', { name: 'Docker setup' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Close setup guide' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Image setup' }));
    await screen.findByRole('dialog', { name: 'Update checks' });
    expect(button('Container images')).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('link', { name: 'Docker setup' }).getAttribute('href')).toBe(
      '/settings/infrastructure?add=docker',
    );
    expect(screen.queryByText(/How to turn checks/)).toBeNull();
  });

  it('offers retry on a failed load and only shows empty after a successful load', async () => {
    setLoading(true);
    render(() => <SoftwareUpdates />);
    expect(screen.getByText(/Loading update checks/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Setup guide' })).toBeNull();
    setLoading(false);
    setError(true);
    expect(screen.queryByRole('button', { name: 'Setup guide' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(refetch).toHaveBeenCalledOnce();
    setError(false);
    expect(screen.getByText(/No machines or containers/)).toBeTruthy();
    expect(
      screen.getByText(/on or off for each machine.*Checks never install/),
    ).toBeInTheDocument();
    expect(screen.queryByText('Got it')).toBeNull();
    await checkGuide('Linux agent setup');
  });

  it('shows only trusted guidance for a failed check and drops it on a fresh report', async () => {
    const machine = server(0);
    machine.agent!.aptCheckState = 'enabled';
    const apt = machine.agent!.packageUpdates!;
    apt.error = 'private diagnostic text';
    apt.aptInspectionIssue = 'tmp-read-only';
    setResources([machine]);
    render(() => <SoftwareUpdates />);
    fireEvent.click(screen.getByRole('button', { name: /Web server/ }));
    expect(await screen.findByText(/PrivateTmp=true/)).toBeTruthy();
    expect(
      screen.queryByText(/private diagnostic text|0 pending packages|No updates found/),
    ).toBeNull();
    const other = server(0);
    other.agent!.aptCheckState = 'enabled';
    Object.assign(other.agent!.packageUpdates!, {
      error: 'private diagnostic text',
      aptInspectionIssue: 'untrusted diagnostic',
    });
    setResources([other]);
    expect(await screen.findByText(/Remote commands can stay off/)).toBeTruthy();
    expect(screen.queryByText(/PrivateTmp|private diagnostic|untrusted diagnostic/)).toBeNull();
    setResources([server(0)]);
    expect(await screen.findByText(/No updates found in local lists/)).toBeTruthy();
    expect(screen.queryByText(/Remote commands can stay off/)).toBeNull();
  });
});

describe('Following updates', () => {
  const container = (id: string, plan: object, status: object) => ({
    resource_id: id,
    name: id,
    type: 'app-container',
    status: { waiting: 1, ...status },
    plan: {
      days: [],
      start_minute: 180,
      end_minute: 300,
      timezone: 'UTC',
      backup_days: 0,
      revision: 1,
      ...plan,
    },
  });
  const started = new Date(Date.now() - 60_000).toISOString();
  const table = () => screen.getByRole('table', { name: 'Update progress' });
  const compactPhoneHeadings = () => ({
    totalsHidden: !!screen
      .getByTestId('update-progress')
      .querySelector('[class~="max-sm:sr-only"] [role="status"]'),
    labelsHidden: within(table())
      .getByRole('row', { name: 'Resource Status When' })
      .classList.contains('max-sm:[&>th>span]:sr-only'),
  });
  const failure = () =>
    container(
      'database',
      {
        stopped: true,
        last_run: {
          state: 'failed',
          at: started,
          summary: 'Image did not pass its health check.',
          packages: ['db:stable'],
          action_id: 'db/error 42',
        },
      },
      {},
    );

  it.each(['', 'data'])(
    'returns Escape from a progress record to its disclosure with search "%s"',
    (query) => {
      planned.read = () => [
        container('queue', {}, { due: true }),
        failure(),
        container('web', { progress: { started_at: started } }, { installing: true }),
      ];
      setResources([server(2)]);
      render(() => <SoftwareUpdates />);
      const progress = within(screen.getByRole('region', { name: 'Update progress' }));
      expect(progress.getByRole('status').textContent).toBe('1 running · 1 failed · 1 waiting');
      expect(
        within(table())
          .getAllByRole('columnheader')
          .map((cell) => cell.textContent),
      ).toEqual(['Resource', 'Status', 'When']);
      const trigger = progress.getByRole('button', { name: 'Expand database' });
      expect(progress.getByRole('button', { name: 'Expand web' })).toAppearBefore(trigger);
      expect(trigger).toAppearBefore(progress.getByRole('button', { name: 'Expand queue' }));
      if (query) {
        fireEvent.input(screen.getByRole('searchbox'), { target: { value: query } });
        expect(progress.getByRole('status').textContent).toBe('1 failed');
      }
      trigger.focus();
      fireEvent.keyDown(trigger, { key: 'Enter' });
      expect(trigger).toHaveAttribute('aria-expanded', 'true');
      expect(table()).toHaveTextContent('Image did not pass its health check.');
      expect(table()).toHaveTextContent('db:stable');
      const record = progress.getByRole('link', { name: 'Open the record' });
      expect(record).toHaveAttribute('href', '/actions?action=db%2Ferror+42');
      record.focus();
      expect(record).toHaveFocus();
      fireEvent.keyDown(record, { key: 'Escape' });
      expect(record).not.toBeInTheDocument();
      expect(trigger).toHaveAttribute('aria-expanded', 'false');
      expect(trigger).toHaveFocus();
      expect(screen.getByRole('searchbox')).toHaveValue(query);
    },
  );

  it('compacts both phone headings only while the filtered list fits in three rows', () => {
    planned.read = () =>
      ['web1', 'web2', 'web3', 'proxy'].map((name) => container(name, {}, { due: true }));
    setResources([server(2)]);
    render(() => <SoftwareUpdates />);
    const search = screen.getByRole('searchbox');
    const progress = within(screen.getByTestId('update-progress'));
    expect(compactPhoneHeadings()).toEqual({ totalsHidden: false, labelsHidden: false });
    fireEvent.input(search, { target: { value: 'web' } });
    expect(progress.getByRole('status')).toHaveTextContent('3 waiting');
    expect(compactPhoneHeadings()).toEqual({ totalsHidden: true, labelsHidden: true });
    fireEvent.input(search, { target: { value: '' } });
    expect(progress.getByRole('status')).toHaveTextContent('4 waiting');
    expect(compactPhoneHeadings()).toEqual({ totalsHidden: false, labelsHidden: false });
  });

  it('keeps the failure details without offering a record to a viewer', () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { actionApprove: false } as SecurityStatusSettingsCapabilities,
    });
    planned.read = () => [failure()];
    setResources([server(2)]);
    render(() => <SoftwareUpdates />);
    fireEvent.click(within(table()).getByRole('button', { name: 'Expand database' }));
    expect(table()).toHaveTextContent('Image did not pass its health check.');
    expect(table()).toHaveTextContent('Patrol stopped installing updates here.');
    expect(within(table()).queryByRole('link')).toBeNull();
  });

  it('stays away while there is nothing to follow', () => {
    setResources([server(2)]);
    render(() => <SoftwareUpdates />);
    expect(screen.queryByTestId('update-progress')).toBeNull();
  });

  it('moves a container from updating to finished and keeps its row open', () => {
    const packages = ['ghcr.io/example/web@sha256:abc'];
    const [subjects, setSubjects] = createSignal<unknown[]>([
      container('web', { progress: { started_at: started, packages } }, { installing: true }),
    ]);
    planned.read = subjects;
    setResources([server(2)]);
    render(() => <SoftwareUpdates />);
    expect(table()).toHaveTextContent('Updating');
    fireEvent.click(screen.getByRole('button', { name: /web/, expanded: false }));
    expect(table()).toHaveTextContent('Patrol is installing updates now.');
    expect(table()).toHaveTextContent(packages[0]);

    const last_run = { at: started, state: 'installed', summary: 'It still worked.' };
    setSubjects([container('web', { last_run }, { waiting: 0 })]);
    expect(table()).toHaveTextContent('Updated');
    expect(table()).toHaveTextContent('It still worked.');
    expect(screen.getByText('1 done')).toHaveAttribute('role', 'status');

    setSubjects([]);
    expect(screen.queryByTestId('update-progress')).toBeNull();
  });

  it('follows on another page only what that page lists', () => {
    planned.read = () => [
      container('app', {}, { due: true }),
      container('elsewhere', {}, { due: true }),
    ];
    const app = {
      ...server(0),
      id: 'app',
      type: 'app-container',
      agent: undefined,
      docker: { updateStatus: { updateAvailable: true, lastChecked: started } },
    } as unknown as Resource;
    setResources([app, server(2)]);
    const page = render(() => <SoftwareUpdates page="docker" />);
    expect(table()).toHaveTextContent('app');
    expect(table()).not.toHaveTextContent('elsewhere');
    expect(compactPhoneHeadings()).toEqual({ totalsHidden: false, labelsHidden: false });
    page.unmount();
    render(() => <SoftwareUpdates />);
    expect(table()).toHaveTextContent('elsewhere');
  });

  it('shortens a long queue, but never what failed', () => {
    const failed = { stopped: true, last_run: { at: started, state: 'failed', summary: '' } };
    planned.read = () => [
      ...Array.from({ length: 7 }, (_, index) => container('queued' + index, {}, { due: true })),
      ...Array.from({ length: 6 }, (_, index) => container('broken' + index, failed, {})),
    ];
    setResources([server(2)]);
    render(() => <SoftwareUpdates />);
    expect(screen.getAllByText('Failed')).toHaveLength(6);
    expect(screen.getAllByText('Waiting its turn')).toHaveLength(5);
    fireEvent.click(screen.getByRole('button', { name: 'Show 2 more' }));
    expect(screen.getAllByText('Waiting its turn')).toHaveLength(7);
    fireEvent.click(screen.getByRole('button', { name: 'Show fewer' }));
    expect(screen.getAllByText('Waiting its turn')).toHaveLength(5);
  });
});
