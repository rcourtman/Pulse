import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import SoftwareUpdates from '@/pages/SoftwareUpdates';
import type { Resource } from '@/types/resource';

const [resources, setResources] = createSignal<Resource[]>([]);
const [loading, setLoading] = createSignal(false);
const [error, setError] = createSignal(false);
const refetch = vi.fn(async () => []);
const { patrolHold } = vi.hoisted(() => ({
  patrolHold: {
    current: undefined as undefined | { label: string; detail: string; held: boolean },
  },
}));
vi.mock('@/stores/patrolUpdates', () => ({
  patrolUpdatesStore: { use: () => undefined, forResource: () => patrolHold.current },
}));
vi.mock('@solidjs/router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@solidjs/router')>()),
  A: (props: { href: string; children: unknown }) => (
    <a href={props.href}>{props.children as never}</a>
  ),
}));
vi.mock('@/features/platformPage/RecordOwnerLink', () => ({ RecordOwnerLink: () => null }));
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
  localStorage.clear();
  planAction.mockReset();
  patrolHold.current = undefined;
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
  const waiting = (): Resource => ({
    ...server(1),
    agent: { ...server(1).agent, commandsEnabled: true, aptCheckState: 'enabled' },
    capabilities: [{ name: 'install_os_updates' }] as Resource['capabilities'],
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
    patrolHold.current = {
      label: 'Patrol stopped',
      detail: 'Patrol stopped after a failed update.',
      held: true,
    };
    setResources([waiting()]);
    render(() => <SoftwareUpdates />);
    expect(screen.getByRole('row', { name: /Web server.*Patrol stopped/ })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('row', { name: /Web server/ }));
    expect(await screen.findByText(/Patrol stopped after a failed update/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open Patrol' })).toHaveAttribute('href', '/patrol');
    expect(screen.getByRole('button', { name: 'Install updates on Web server' })).toBeEnabled();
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
    // The introduction speaks of every update, so it stays on the full page.
    expect(screen.queryByText('Every waiting update in one place')).toBeNull();
    expect(screen.getByRole('link', { name: 'All software updates' })).toHaveAttribute(
      'href',
      '/software-updates',
    );
  });

  it('offers no way out when nothing is elsewhere', () => {
    setResources([machine()]);
    render(() => <SoftwareUpdates page="standalone" />);
    expect(screen.queryByRole('link', { name: 'All software updates' })).toBeNull();
  });
});

describe('Software updates', () => {
  it('introduces itself once, with what it checks already and what waits for a choice', () => {
    setResources([{ ...server(1), agent: { aptCheckState: 'disabled-after-upgrade' } }]);
    render(() => <SoftwareUpdates />);
    const introduction = () => screen.getByRole('region', { name: /Every waiting update/ });
    expect(introduction().textContent).toContain('None checked yet');
    expect(introduction().textContent).toContain('Pulse installs nothing unless you confirm it');
    expect(introduction().textContent).not.toContain('Container images');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('button', { name: 'Choose machines to check' })).toBeTruthy();
    setResources([server(1)]);
    expect(introduction().textContent).toContain('1 of 1 checked');
    expect(screen.queryByRole('button', { name: 'Choose machines to check' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(screen.queryByRole('region', { name: /Every waiting update/ })).toBeNull();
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
    vi.advanceTimersByTime(35 * 3600000);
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
    expect(screen.getByTestId('updates-headline').textContent).toMatch(
      /^1 thing has updates.*1 couldn’t be checked\.$/,
    );
    const group = screen.getByRole('region', { name: 'Couldn’t check' });
    expect(group.textContent).toContain('Run “apt-get update” on this machine.');
    // A search narrows the list, not the answer.
    fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'curl' } });
    expect(screen.getByTestId('updates-headline').textContent).toMatch(/^1 thing has updates/);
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
    fireEvent.click(screen.getByRole('button', { name: /Needs checking/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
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
    const image = {
      ...server(0),
      id: 'image',
      displayName: 'Worker',
      type: 'app-container' as const,
      agent: undefined,
      docker: { image: 'worker:stable' },
    };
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
    setResources([
      server(2),
      {
        ...server(1),
        id: 'image',
        type: 'app-container',
        agent: undefined,
        docker: { image: 'api:edge' },
      },
    ]);
    render(() => <SoftwareUpdates />);
    const input = screen.getByRole('searchbox');
    expect(screen.getByText(/lists stored on each machine/)).toBeTruthy();
    fireEvent.input(input, { target: { value: 'api:edge' } });
    expect(screen.queryByText(/lists stored on each machine/)).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Setup guide' }));
    const dialog = await screen.findByRole('dialog', { name: 'Update checks' });
    expect(dialog.textContent).toContain('Docker');
    expect(dialog.textContent).not.toContain('How to turn checks on');
    fireEvent.click(screen.getByRole('button', { name: 'Close setup guide' }));
    fireEvent.input(input, { target: { value: '' } });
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
    expect(screen.getByRole('link', { name: 'Docker setup' }).getAttribute('href')).toBe(
      '/settings/infrastructure?add=docker',
    );
    expect(screen.queryByText(/How to turn checks/)).toBeNull();
  });

  it('offers retry on a failed load and only shows empty after a successful load', () => {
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
