import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal, type JSX } from 'solid-js';
import * as patrolApi from '@/api/patrol';
import type { Resource } from '@/types/resource';
import { buildPrimaryPlatformNavigationVisibility } from '@/features/platformNavigation/platformNavigationModel';
import { buildDockerPath } from '@/routing/resourceLinks';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import { patrolRoundsStore } from '@/stores/patrolRounds';

const navigateMock = vi.fn();
const resourcesMock = vi.fn((): Resource[] => []);

vi.mock('@solidjs/router', () => ({
  useNavigate: () => navigateMock,
  useLocation: () => ({ pathname: window.location.pathname }),
}));

vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({ resources: resourcesMock }),
}));

vi.mock('@/components/shared/Dialog', () => ({
  Dialog: (props: { isOpen: boolean; children: JSX.Element }) =>
    props.isOpen ? <div>{props.children}</div> : null,
}));

import { CommandPaletteModal } from '@/components/shared/CommandPaletteModal';

const makeResource = (overrides: Partial<Resource>): Resource =>
  ({
    id: overrides.id ?? 'resource-1',
    name: overrides.name ?? overrides.id ?? 'resource-1',
    displayName: overrides.displayName ?? overrides.name ?? overrides.id ?? 'resource-1',
    type: overrides.type ?? 'agent',
    platformId: overrides.platformId ?? 'platform-1',
    platformType: overrides.platformType ?? 'agent',
    sourceType: overrides.sourceType ?? 'api',
    status: overrides.status ?? 'online',
    lastSeen: overrides.lastSeen ?? 1_700_000_000_000,
    ...overrides,
  }) as Resource;

const platformVisibility = () =>
  buildPrimaryPlatformNavigationVisibility([
    makeResource({ id: 'agent-1', type: 'agent', platformType: 'agent' }),
    makeResource({ id: 'pve-1', type: 'agent', platformType: 'proxmox-pve' }),
    makeResource({ id: 'docker-1', type: 'docker-host', platformType: 'docker' }),
    makeResource({ id: 'k8s-1', type: 'k8s-cluster', platformType: 'kubernetes' }),
    makeResource({ id: 'vc-1', type: 'network', platformType: 'vmware-vsphere' }),
  ]);

describe('CommandPaletteModal', () => {
  afterEach(() => {
    cleanup();
    navigateMock.mockReset();
    resourcesMock.mockReturnValue([]);
    vi.restoreAllMocks();
    aiAvailabilityStore.setEnabled(false);
  });

  beforeEach(() => {
    window.history.replaceState({}, '', '/proxmox/overview');
    aiAvailabilityStore.setEnabled(true);
  });

  it('only offers and opens Patrol while the session can visit the page', () => {
    const [hasSettingsAccess, setAccess] = createSignal(false);
    const [kioskMode, setKiosk] = createSignal(false);
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={vi.fn()}
        platformVisibility={platformVisibility}
        hasSettingsAccess={hasSettingsAccess}
        kioskMode={kioskMode}
      />
    ));
    const input = screen.getByPlaceholderText('Find a page, machine, IP or tag...');
    fireEvent.input(input, { target: { value: 'patrol' } });
    const patrol = () => screen.queryByRole('option', { name: /Go to Patrol/ });
    expect(patrol()).toBeNull();
    fireEvent.keyDown(input, { key: 'Enter' });
    setAccess(true);
    expect(patrol()).toHaveTextContent('g r');
    setKiosk(true);
    expect(patrol()).toBeNull();
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(navigateMock).not.toHaveBeenCalled();
    setKiosk(false);
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(navigateMock).toHaveBeenCalledExactlyOnceWith('/patrol');
  });

  it('finds Software updates by what people call it', () => {
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={vi.fn()}
        platformVisibility={platformVisibility}
      />
    ));
    const input = screen.getByPlaceholderText('Find a page, machine, IP or tag...');
    fireEvent.input(input, { target: { value: 'apt' } });
    // Enter opens the first entry, and "map topology" also has "apt" in it.
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(navigateMock).toHaveBeenCalledWith('/software-updates');
  });

  it('renders platform entries, runtime lens commands, utilities, theme, and kiosk commands with human descriptions', () => {
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={vi.fn()}
        platformVisibility={platformVisibility}
      />
    ));

    expect(screen.queryByText('Ask about Proxmox')).not.toBeInTheDocument();
    expect(screen.getByText('Go to Machines')).toBeInTheDocument();
    expect(
      screen.getByText('Pulse Agent hosts and standalone virtual machines'),
    ).toBeInTheDocument();
    expect(screen.getByText('Go to Availability')).toBeInTheDocument();
    expect(screen.getByText('Go to Proxmox')).toBeInTheDocument();
    expect(screen.getByText('Go to Docker')).toBeInTheDocument();
    expect(screen.getByText('Go to Kubernetes Workloads')).toBeInTheDocument();
    expect(screen.getByText('Deployments, pods, and controllers')).toBeInTheDocument();
    expect(screen.queryByText('/standalone/machines')).not.toBeInTheDocument();
    expect(screen.queryByText('/kubernetes/workloads')).not.toBeInTheDocument();
    expect(screen.queryByText('Go to Workloads')).not.toBeInTheDocument();
    expect(screen.queryByText('/workloads')).not.toBeInTheDocument();
    expect(screen.queryByText('Go to Storage')).not.toBeInTheDocument();
    expect(screen.queryByText('/storage')).not.toBeInTheDocument();
    expect(screen.queryByText('Go to Recovery')).not.toBeInTheDocument();
    expect(screen.queryByText('/recovery')).not.toBeInTheDocument();
    expect(screen.getByRole('option', { name: /Go to Patrol/ })).toHaveTextContent('g r');
    expect(screen.queryByText('Go to Needs Attention')).not.toBeInTheDocument();
    expect(screen.getByText('Go to Actions')).toBeInTheDocument();
    expect(screen.getByText('Go to Map')).toBeInTheDocument();
    expect(screen.getByText('Go to Summary')).toBeInTheDocument();
    expect(screen.getByText('Go to Docs')).toBeInTheDocument();
    expect(screen.getByText('Switch Theme: Light')).toBeInTheDocument();
    expect(screen.getByText('Switch Theme: Dark')).toBeInTheDocument();
    expect(screen.getByText('Switch Theme: System')).toBeInTheDocument();
    expect(screen.getByText('Enter Kiosk Mode')).toBeInTheDocument();
    expect(screen.getByText('Go to vSphere')).toBeInTheDocument();
    expect(screen.getByText('Go to vSphere Networks')).toBeInTheDocument();
    expect(screen.getByText('Switches and port groups')).toBeInTheDocument();

    const commandLabels = screen.getAllByRole('option').map((button) => button.textContent ?? '');
    expect(commandLabels.findIndex((label) => label.includes('Go to Proxmox'))).toBe(0);
    expect(commandLabels.findIndex((label) => label.includes('Go to Proxmox'))).toBeLessThan(
      commandLabels.findIndex((label) => label.includes('Go to Machines')),
    );
  });

  it('invokes theme and kiosk actions when selected from the palette', async () => {
    const onClose = vi.fn();
    const onSetTheme = vi.fn();
    const onToggleKioskMode = vi.fn();
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={onClose}
        platformVisibility={platformVisibility}
        themePreference={() => 'dark'}
        onSetTheme={onSetTheme}
        kioskMode={() => false}
        onToggleKioskMode={onToggleKioskMode}
      />
    ));

    await fireEvent.click(screen.getByText('Switch Theme: Light'));
    expect(onSetTheme).toHaveBeenCalledWith('light');
    expect(onClose).toHaveBeenCalledTimes(1);

    await fireEvent.click(screen.getByText('Enter Kiosk Mode'));
    expect(onToggleKioskMode).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('moves the selected command before Enter selection', async () => {
    const onClose = vi.fn();
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={onClose}
        platformVisibility={platformVisibility}
      />
    ));

    const input = screen.getByPlaceholderText('Find a page, machine, IP or tag...');
    const firstOption = screen.getByRole('option', { name: /Go to Proxmox/ });
    expect(input).toHaveAttribute('role', 'combobox');
    expect(input).toHaveAttribute('aria-autocomplete', 'list');
    expect(input).toHaveAttribute('aria-controls', 'command-palette-results');
    expect(input).toHaveAttribute('aria-expanded', 'true');
    expect(firstOption).toHaveAttribute('aria-selected', 'true');
    expect(firstOption).toHaveAttribute('tabindex', '-1');
    expect(input).toHaveAttribute('aria-activedescendant', firstOption.id);

    await fireEvent.keyDown(input, { key: 'ArrowDown' });

    const secondOption = screen.getByRole('option', { name: /Go to Docker/ });
    expect(secondOption).toHaveAttribute('aria-selected', 'true');
    expect(input).toHaveFocus();
    expect(input).toHaveAttribute('aria-activedescendant', secondOption.id);

    await fireEvent.keyDown(input, { key: 'Enter' });

    expect(onClose).toHaveBeenCalledTimes(1);
    expect(navigateMock).toHaveBeenCalledWith(buildDockerPath());
  });

  it('keeps the active command visible while keyboard focus remains on the combobox', async () => {
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={vi.fn()}
        platformVisibility={platformVisibility}
      />
    ));

    const input = screen.getByRole('combobox', { name: 'Find a page, machine, IP or tag...' });
    const secondOption = screen.getByRole('option', { name: /Go to Docker/ });
    const scrollIntoView = vi.fn();
    Object.defineProperty(secondOption, 'scrollIntoView', {
      configurable: true,
      value: scrollIntoView,
    });

    input.focus();
    fireEvent.keyDown(input, { key: 'ArrowDown' });

    await waitFor(() => expect(scrollIntoView).toHaveBeenCalledWith({ block: 'nearest' }));
    expect(input).toHaveFocus();
  });

  it('clears active-option semantics when filtering produces no matches', async () => {
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={vi.fn()}
        platformVisibility={platformVisibility}
      />
    ));

    const input = screen.getByRole('combobox', { name: 'Find a page, machine, IP or tag...' });
    fireEvent.input(input, { target: { value: 'definitely-no-command-matches-this' } });

    await waitFor(() => expect(screen.getByText('No matches found.')).toBeInTheDocument());
    expect(input).toHaveAttribute('aria-expanded', 'false');
    expect(input).not.toHaveAttribute('aria-activedescendant');
    expect(screen.queryByRole('listbox')).toBeNull();
  });

  it('keeps the selected command across command-list recomputes before Enter selection', async () => {
    const onClose = vi.fn();
    const [visibilityVersion, setVisibilityVersion] = createSignal(0);
    const dynamicPlatformVisibility = () => {
      visibilityVersion();
      return platformVisibility();
    };
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={onClose}
        platformVisibility={dynamicPlatformVisibility}
      />
    ));

    const input = screen.getByPlaceholderText('Find a page, machine, IP or tag...');
    await fireEvent.keyDown(input, { key: 'ArrowDown' });

    expect(screen.getByRole('option', { name: /Go to Docker/ })).toHaveAttribute(
      'aria-selected',
      'true',
    );

    setVisibilityVersion(1);

    await waitFor(() => {
      expect(screen.getByRole('option', { name: /Go to Docker/ })).toHaveAttribute(
        'aria-selected',
        'true',
      );
    });

    await fireEvent.keyDown(input, { key: 'Enter' });

    expect(onClose).toHaveBeenCalledTimes(1);
    expect(navigateMock).toHaveBeenCalledWith(buildDockerPath());
  });

  it('wraps command palette keyboard movement', async () => {
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={vi.fn()}
        platformVisibility={platformVisibility}
      />
    ));

    const input = screen.getByPlaceholderText('Find a page, machine, IP or tag...');

    await fireEvent.keyDown(input, { key: 'ArrowUp' });

    expect(screen.getByRole('option', { name: /Enter Kiosk Mode/ })).toHaveAttribute(
      'aria-selected',
      'true',
    );

    await fireEvent.keyDown(input, { key: 'Home' });

    expect(screen.getByRole('option', { name: /Go to Proxmox/ })).toHaveAttribute(
      'aria-selected',
      'true',
    );

    await fireEvent.keyDown(input, { key: 'End' });

    expect(screen.getByRole('option', { name: /Enter Kiosk Mode/ })).toHaveAttribute(
      'aria-selected',
      'true',
    );
  });

  it.each([
    ['networks', '/vmware/networks'],
    ['VMware networks', '/vmware/networks'],
    ['vSphere networks', '/vmware/networks'],
    ['ESXi networks', '/vmware/networks'],
    ['deployments', '/kubernetes/workloads'],
    ['Kubernetes deployments', '/kubernetes/workloads'],
    ['k8s deployments', '/kubernetes/workloads'],
  ])('offers the specific section once for "%s"', (value, path) => {
    render(() => (
      <CommandPaletteModal isOpen onClose={vi.fn()} platformVisibility={platformVisibility} />
    ));
    const input = screen.getByRole('combobox');
    fireEvent.input(input, { target: { value } });
    const option = screen.getByRole('option');
    expect(option).toHaveAttribute('aria-selected', 'true');
    expect(input).toHaveAttribute('aria-activedescendant', option.id);
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(navigateMock).toHaveBeenCalledExactlyOnceWith(path);
  });

  it.each([
    ['vmware', '/vmware/overview'],
    ['k8s', '/kubernetes/overview'],
    ['g v', '/vmware/overview'],
    ['g k', '/kubernetes/overview'],
    ['G  R', '/patrol'],
  ])('opens the named page first for "%s"', (value, path) => {
    render(() => (
      <CommandPaletteModal isOpen onClose={vi.fn()} platformVisibility={platformVisibility} />
    ));
    const input = screen.getByRole('combobox');
    fireEvent.input(input, { target: { value } });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(navigateMock).toHaveBeenCalledExactlyOnceWith(path);
  });

  it('offers a way out of kiosk before offering Settings', () => {
    const [kioskMode, setKioskMode] = createSignal(true);
    render(() => (
      <CommandPaletteModal
        isOpen
        onClose={vi.fn()}
        platformVisibility={platformVisibility}
        kioskMode={kioskMode}
        onToggleKioskMode={() => setKioskMode(false)}
      />
    ));
    expect(screen.queryByText('Go to Settings')).toBeNull();
    const input = screen.getByRole('combobox');
    fireEvent.input(input, { target: { value: 'g t' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(navigateMock).not.toHaveBeenCalled();
    fireEvent.input(input, { target: { value: 'kiosk' } });
    fireEvent.click(screen.getByText('Exit Kiosk Mode'));
    fireEvent.input(input, { target: { value: 'g t' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(navigateMock).toHaveBeenCalledExactlyOnceWith('/settings');
  });

  it('keeps Availability setup searchable but only advertises a working shortcut', () => {
    const [visibility, setVisibility] = createSignal(platformVisibility());
    render(() => <CommandPaletteModal isOpen onClose={vi.fn()} platformVisibility={visibility} />);
    const input = screen.getByRole('combobox');
    fireEvent.input(input, { target: { value: 'g c' } });
    const availability = () => screen.getByRole('option', { name: /Go to Availability/ });
    expect(availability()).not.toHaveTextContent('g c');
    setVisibility({ ...visibility(), availability: true });
    expect(availability()).toHaveTextContent('g c');
    setVisibility(platformVisibility());
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(navigateMock).toHaveBeenCalledExactlyOnceWith('/availability');
  });

  it('navigates to the Kubernetes workloads tab', async () => {
    const onClose = vi.fn();
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={onClose}
        platformVisibility={platformVisibility}
      />
    ));

    await fireEvent.click(screen.getByText('Go to Kubernetes Workloads'));

    expect(navigateMock).toHaveBeenCalledWith('/kubernetes/workloads');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('navigates to the vSphere networks sub-tab', async () => {
    const onClose = vi.fn();
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={onClose}
        platformVisibility={platformVisibility}
      />
    ));

    await fireEvent.click(screen.getByText('Go to vSphere Networks'));

    expect(navigateMock).toHaveBeenCalledWith('/vmware/networks');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('uses the shared search input and keeps Enter selection behavior', async () => {
    const onClose = vi.fn();
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={onClose}
        platformVisibility={platformVisibility}
      />
    ));

    const input = screen.getByPlaceholderText('Find a page, machine, IP or tag...');
    await fireEvent.input(input, { target: { value: 'kubernetes pods' } });
    await fireEvent.keyDown(input, { key: 'Enter' });

    expect(navigateMock).toHaveBeenCalledWith('/kubernetes/workloads');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('does not offer Patrol while AI is off (#905)', () => {
    aiAvailabilityStore.setEnabled(false);
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={vi.fn()}
        platformVisibility={platformVisibility}
      />
    ));

    expect(screen.getByText('Go to Alerts')).toBeInTheDocument();
    expect(screen.getByText('Go to Settings')).toBeInTheDocument();
    expect(screen.queryByText('Go to Patrol')).not.toBeInTheDocument();
  });

  it('keeps Patrol searchable without AI and shows its shortcut only while it has a tab', async () => {
    aiAvailabilityStore.setEnabled(false);
    const getRounds = vi.spyOn(patrolApi, 'getPatrolRounds');
    const refresh = async (changes: Partial<patrolApi.PatrolRounds> = {}) => {
      getRounds.mockResolvedValue({
        enabled: true,
        total: 3,
        attention: 0,
        checks: [],
        resources: [],
        ...changes,
      });
      await patrolRoundsStore.refresh();
    };
    onTestFinished(() => patrolRoundsStore.clear());
    await refresh();
    const onClose = vi.fn();
    render(() => (
      <CommandPaletteModal isOpen onClose={onClose} platformVisibility={platformVisibility} />
    ));

    const input = screen.getByRole('combobox');
    const patrol = () => screen.getByRole('option', { name: /Go to Patrol/ });
    fireEvent.input(input, { target: { value: 'g r' } });
    expect(patrol()).not.toHaveTextContent('g r');
    expect(patrol()).toHaveAttribute('aria-selected', 'true');
    fireEvent.input(input, { target: { value: 'patrol' } });
    await refresh({ instructions: 1 });
    expect(patrol()).toHaveTextContent('g r');
    await refresh({ enabled: false, total: 0, update_schedules: 1 });
    expect(patrol()).toHaveTextContent('g r');
    await refresh({ enabled: false, total: 0 });
    expect(patrol()).not.toHaveTextContent('g r');
    expect(patrol()).toHaveAttribute('aria-selected', 'true');
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(navigateMock).toHaveBeenCalledExactlyOnceWith('/patrol');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('hides platform commands without supported infrastructure evidence', () => {
    render(() => (
      <CommandPaletteModal
        isOpen={true}
        onClose={vi.fn()}
        platformVisibility={() =>
          buildPrimaryPlatformNavigationVisibility([
            makeResource({ id: 'pve-1', type: 'agent', platformType: 'proxmox-pve' }),
          ])
        }
      />
    ));

    expect(screen.getByText('Go to Proxmox')).toBeInTheDocument();
    expect(screen.queryByText('Go to Workloads')).not.toBeInTheDocument();
    expect(screen.queryByText('Go to Storage')).not.toBeInTheDocument();
    expect(screen.queryByText('Go to Recovery')).not.toBeInTheDocument();
    expect(screen.queryByText('Go to Machines')).not.toBeInTheDocument();
    expect(screen.queryByText('Go to Docker')).not.toBeInTheDocument();
    expect(screen.queryByText('Go to Kubernetes')).not.toBeInTheDocument();
    expect(screen.queryByText('Go to TrueNAS')).not.toBeInTheDocument();
    expect(screen.queryByText('Go to vSphere')).not.toBeInTheDocument();
    expect(screen.queryByText('Go to vSphere Networks')).not.toBeInTheDocument();
  });

  it('does not substitute another page for hidden shortcuts or absent platforms', () => {
    render(() => (
      <CommandPaletteModal
        isOpen
        onClose={vi.fn()}
        hasSettingsAccess={() => false}
        platformVisibility={() => buildPrimaryPlatformNavigationVisibility([])}
      />
    ));
    const input = screen.getByRole('combobox');
    for (const value of [
      'g p',
      'g r',
      'g t',
      'g c',
      'availability',
      'k8s deployments',
      'VMware networks',
    ]) {
      fireEvent.input(input, { target: { value } });
      expect(screen.queryByRole('option')).toBeNull();
      fireEvent.keyDown(input, { key: 'Enter' });
    }
    expect(navigateMock).not.toHaveBeenCalled();
  });

  it('keeps a hidden shortcut from opening a machine with those letters in its name', () => {
    resourcesMock.mockReturnValue([
      makeResource({
        name: 'Staging Router',
        type: 'vm',
        platformType: 'proxmox-pve',
        tags: ['g z'],
      }),
    ]);
    render(() => (
      <CommandPaletteModal
        isOpen
        onClose={vi.fn()}
        platformVisibility={platformVisibility}
        hasSettingsAccess={() => false}
      />
    ));
    const input = screen.getByRole('combobox');
    for (const value of ['router', 'g z']) {
      fireEvent.input(input, { target: { value } });
      expect(screen.getByRole('option', { name: /Staging Router/ })).toBeInTheDocument();
    }
    fireEvent.input(input, { target: { value: 'g r' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(navigateMock).not.toHaveBeenCalled();
    expect(screen.queryByRole('option')).toBeNull();
  });

  it('finds a machine by name, VMID, address or tag and opens it', async () => {
    resourcesMock.mockReturnValue([
      makeResource({
        id: 'vm-341',
        name: 'postgres-replica-01',
        type: 'vm',
        platformType: 'proxmox-pve',
        parentName: 'West Production A',
        tags: ['customer-facing'],
        identity: { ips: ['10.20.16.249'] },
        proxmox: { vmid: 341 },
      }),
      makeResource({ id: 'vm-342', name: 'checkout-web', type: 'vm', platformType: 'proxmox-pve' }),
    ]);
    render(() => (
      <CommandPaletteModal isOpen onClose={vi.fn()} platformVisibility={platformVisibility} />
    ));
    const input = screen.getByPlaceholderText('Find a page, machine, IP or tag...');

    for (const query of ['postgres', '341', '10.20.16.249', 'customer-facing']) {
      await fireEvent.input(input, { target: { value: query } });
      expect(screen.getByRole('option', { name: /postgres-replica-01/ })).toBeInTheDocument();
      expect(screen.queryByRole('option', { name: /checkout-web/ })).not.toBeInTheDocument();
    }

    await fireEvent.keyDown(input, { key: 'Enter' });
    expect(navigateMock).toHaveBeenCalledWith('/proxmox/overview?resource=vm-341');
  });

  it('lists no machines before anything is typed', () => {
    resourcesMock.mockReturnValue([makeResource({ id: 'vm-1', name: 'web', type: 'vm' })]);
    render(() => (
      <CommandPaletteModal isOpen onClose={vi.fn()} platformVisibility={platformVisibility} />
    ));
    expect(screen.queryByRole('option', { name: /^web/ })).not.toBeInTheDocument();
  });
});
