import { cleanup, render as solidRender, screen, within } from '@solidjs/testing-library';
import { createSignal, type ComponentProps } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { GuestDrawerOverview } from '../GuestDrawerOverview';

// Coverage and read rows live in the Overview's Details, closed by default.
// Opening it is a tap, not a hover, so these explanations stay reachable.
const render = (...args: Parameters<typeof solidRender>): ReturnType<typeof solidRender> => {
  const result = solidRender(...args);
  const details = result.container.querySelector<HTMLDetailsElement>(
    '[data-testid="guest-technical-details"]',
  );
  if (details) details.open = true;
  return result;
};
import type { WorkloadGuest } from '@/types/workloads';
import type { VM } from '@/types/api';
import {
  GUEST_DRAWER_BACKUP_PRECAUTION,
  getGuestDrawerGuestReadPresentation,
  getGuestDrawerGuestReadPrecaution,
} from '../guestDrawerModel';
import { guestDiskDeferrals } from '../__fixtures__/guestDiskDeferrals';

vi.mock('../GuestPhysicalDisks', () => ({ GuestPhysicalDisks: () => null }));

const guest = (overrides: Partial<WorkloadGuest> = {}): WorkloadGuest => ({
  id: 'lab:pve-a:101',
  vmid: 101,
  name: 'backup-guest',
  node: 'pve-a',
  instance: 'lab',
  status: 'running',
  type: 'qemu',
  cpu: 0.1,
  cpus: 2,
  memory: { total: 1024 ** 3, used: 256 * 1024 ** 2, free: 768 * 1024 ** 2, usage: 25 },
  disk: { total: 10 * 1024 ** 3, used: 5 * 1024 ** 3, usage: 50 },
  networkIn: 0,
  networkOut: 0,
  diskRead: 0,
  diskWrite: 0,
  uptime: 3600,
  template: false,
  tags: [],
  lock: '',
  lastBackup: 0,
  lastSeen: '2026-10-04T14:00:00Z',
  ...overrides,
});

function overviewProps(value: WorkloadGuest): ComponentProps<typeof GuestDrawerOverview> {
  return {
    guest: value,
    guestOsSummary: 'Linux',
    agentHeading: value.agentKind === 'pulse' ? 'Pulse Agent' : 'Guest agent',
    agentLabel: value.agentVersion ? `QEMU ${value.agentVersion}` : '',
    agentTitle: 'Previously observed agent version',
    hasAgentInfo: Boolean(value.agentVersion),
    hasFilesystemDetails: false,
    hasNetworkInterfaces: false,
    hasOsInfo: true,
    hasWorkloadActionAgent: false,
    showInGuestAgentInstallCue: false,
    ipAddresses: [],
    networkInterfaces: [],
    normalizedTags: [],
    backupPresentation: null,
    workloadActionAgentTitle: '',
  };
}

const readRow = () => {
  const row = screen.getByText('Guest-agent reads').closest('tr')!;
  // Details is closed by default; opening it is a tap, not a hover.
  const details = row.closest('details');
  if (details) details.open = true;
  return row;
};

afterEach(cleanup);

describe('guest agent coverage requires current state, not cached metadata', () => {
  it.each([
    'available',
    'expected-unreachable',
    'not-running',
    'disabled',
    'future-state-private-detail',
    '',
  ])('makes the %s explanation visible without hovering', (state) => {
    const value = guest({ guestAgentStatus: state, agentVersion: '9.2' });
    render(() => <GuestDrawerOverview {...overviewProps(value)} />);
    const presentation = getGuestDrawerGuestReadPresentation(value)!;
    expect(within(readRow()).getByText(presentation.detail)).toBeVisible();
    expect(readRow()).not.toHaveTextContent('future-state-private-detail');
    expect(readRow().querySelector('[tabindex]')).toBeNull();
  });

  it('updates the visible explanation without repeating the deferred safety notice', () => {
    const [value, setValue] = createSignal(guest({ guestAgentStatus: 'available' }));
    render(() => <GuestDrawerOverview {...overviewProps(value())} />);
    const availableDetail = getGuestDrawerGuestReadPresentation(value())!.detail;
    expect(within(readRow()).getByText(availableDetail)).toBeVisible();
    setValue({ ...value(), lock: 'backup', diskStatusReason: 'prev-vm-locked' });
    expect(within(readRow()).getByText('Deferred')).toBeVisible();
    expect(within(readRow()).queryByText(availableDetail)).not.toBeInTheDocument();
    expect(
      within(readRow()).queryByText(getGuestDrawerGuestReadPresentation(value())!.detail),
    ).not.toBeInTheDocument();
    setValue({ ...value(), lock: '', diskStatusReason: '', guestAgentStatus: 'not-running' });
    expect(
      within(readRow()).getByText(getGuestDrawerGuestReadPresentation(value())!.detail),
    ).toBeVisible();
    expect(within(readRow()).queryByText(availableDetail)).not.toBeInTheDocument();
  });

  it('says guest agent readings are turned off, and keeps the backup warning', () => {
    const off = { guestAgentStatus: 'reads-off', diskStatusReason: 'agent-reads-off' };
    const [value, setValue] = createSignal(guest(off));
    render(() => <GuestDrawerOverview {...overviewProps(value())} />);
    expect(within(readRow()).getByText('Turned off')).toBeVisible();
    expect(
      within(readRow()).getByText(
        'Guest agent readings are turned off for this Proxmox connection in Settings.',
      ),
    ).toBeVisible();
    expect(getGuestDrawerGuestReadPrecaution(value())).toBeNull();

    // A backup lock still warns against live diagnostics from outside Pulse.
    setValue({ ...value(), lock: 'backup' });
    expect(within(readRow()).getByText('Deferred')).toBeVisible();
    expect(getGuestDrawerGuestReadPrecaution(value())).toBeTruthy();
    setValue({ ...value(), lock: '', backupInProgress: true });
    expect(within(readRow()).getByText('Backup in progress')).toBeVisible();
    expect(getGuestDrawerGuestReadPrecaution(value())).toContain('backup');
  });

  it.each([
    ['deferred', 'Deferred'],
    ['expected-unreachable', 'Unreachable'],
    ['not-running', 'Not running'],
    ['disabled', 'Disabled'],
    ['available', 'Reported available'],
    ['future-state-private-detail', 'Unknown'],
  ])('shows %s independently of an old version or its absence', (state, label) => {
    const [value, setValue] = createSignal(guest({ agentVersion: '9.2', guestAgentStatus: state }));
    render(() => <GuestDrawerOverview {...overviewProps(value())} />);
    expect(within(readRow()).getByText(label)).toBeVisible();
    expect(screen.queryByText(/agent connected/i)).not.toBeInTheDocument();
    expect(screen.queryByText('future-state-private-detail')).not.toBeInTheDocument();
    setValue({ ...value(), agentVersion: '' });
    expect(within(readRow()).getByText(label)).toBeVisible();
    expect(screen.queryByText('QEMU 9.2')).not.toBeInTheDocument();
  });

  it('does not turn a version-only observation into liveness', () => {
    render(() => <GuestDrawerOverview {...overviewProps(guest({ agentVersion: '9.2' }))} />);
    expect(screen.getByText('Guest agent observed')).toBeVisible();
    expect(within(readRow()).getByText('Unknown')).toBeVisible();
    expect(screen.queryByText(/connected/i)).not.toBeInTheDocument();
  });

  it('does not hide deferred guest reads behind parent-node action ownership', () => {
    render(() => (
      <GuestDrawerOverview
        {...overviewProps(guest({ guestAgentStatus: 'deferred' }))}
        hasWorkloadActionAgent={true}
        workloadActionAgentTitle="Assigned parent-node action path"
      />
    ));
    expect(screen.getByText('Node agent assigned')).toBeVisible();
    expect(within(readRow()).getByText('Deferred')).toBeVisible();
  });

  it('withdraws cached connectivity across the same guest lock, uncertainty and recovery', () => {
    const [value, setValue] = createSignal(
      guest({ agentVersion: '9.2', guestAgentStatus: 'available' }),
    );
    render(() => <GuestDrawerOverview {...overviewProps(value())} />);
    expect(within(readRow()).getByText('Reported available')).toBeVisible();
    setValue({
      ...value(),
      guestAgentStatus: 'available',
      lock: 'backup',
      backupInProgress: true,
      diskStatusReason: 'prev-vm-locked',
    });
    expect(within(readRow()).getByText('Deferred')).toBeVisible();
    expect(screen.getByText('QEMU 9.2')).toBeVisible();
    setValue({
      ...value(),
      lock: '',
      backupInProgress: false,
      guestAgentStatus: 'expected-unreachable',
      diskStatusReason: 'agent-timeout',
    });
    expect(within(readRow()).getByText('Unreachable')).toBeVisible();
    setValue({ ...value(), guestAgentStatus: 'available', diskStatusReason: '' });
    expect(within(readRow()).getByText('Reported available')).toBeVisible();
    expect(screen.queryByText(/connected/i)).not.toBeInTheDocument();
  });

  it('keeps Pulse Agent metadata separate from QEMU read availability', () => {
    render(() => (
      <GuestDrawerOverview
        {...overviewProps(
          guest({
            agentKind: 'pulse',
            agentVersion: '6.4.5',
            guestAgentStatus: 'expected-unreachable',
          }),
        )}
      />
    ));
    expect(screen.getByText('Pulse Agent observed')).toBeVisible();
    expect(within(readRow()).getByText('Unreachable')).toBeVisible();
    expect(screen.queryByText('Pulse Agent connected')).not.toBeInTheDocument();
  });

  it('does not add QEMU state to a non-Proxmox VM or container from a version alone', () => {
    const [value, setValue] = createSignal(
      guest({
        type: 'vm',
        platformType: 'vmware-vsphere',
        platformScopes: ['vmware-vsphere'],
        agentKind: 'pulse',
        agentVersion: '6.4.5',
      }),
    );
    render(() => <GuestDrawerOverview {...overviewProps(value())} />);
    expect(screen.getByText('Pulse Agent observed')).toBeVisible();
    expect(screen.queryByText('Guest-agent reads')).not.toBeInTheDocument();
    setValue({
      ...value(),
      type: 'lxc',
      platformType: 'proxmox-pve',
      platformScopes: ['proxmox-pve'],
    });
    expect(screen.queryByText('Guest-agent reads')).not.toBeInTheDocument();
  });
});

describe('fixed guest read state and precaution evidence', () => {
  it.each(guestDiskDeferrals)(
    'uses %s without a probe or installation diagnosis',
    (reason, detail) => {
      for (const prefix of ['', 'prev-']) {
        const value = guest({ diskStatusReason: prefix + reason });
        expect(getGuestDrawerGuestReadPresentation(value)).toMatchObject({
          label: 'Deferred',
          precaution: true,
          detail,
        });
        const message = getGuestDrawerGuestReadPrecaution(value)!;
        expect(message).toBe(detail);
        expect(message).not.toMatch(
          /Using last known|may not be installed|may need to be restarted/,
        );
        expect(message).not.toContain('prev-');
      }
    },
  );

  it.each(['agent-completion-unverified', 'agent-redirect', 'agent-transport-unverified'])(
    'keeps %s caution independent of a reported available flag and live metrics',
    (reason) => {
      const value = guest({ guestAgentStatus: 'available', diskStatusReason: `prev-${reason}` });
      const original = structuredClone(value);
      expect(getGuestDrawerGuestReadPresentation(value)?.label).toBe('Reported available');
      expect(getGuestDrawerGuestReadPresentation(value)?.precaution).toBe(true);
      expect(getGuestDrawerGuestReadPrecaution(value)).toBe(
        guestDiskDeferrals.find(([key]) => key === reason)![1],
      );
      expect(value).toEqual(original);
    },
  );

  it('does not turn a reported available flag into completed read or thaw evidence', () => {
    const value = guest({ guestAgentStatus: 'available', diskStatusReason: 'agent-timeout' });
    expect(getGuestDrawerGuestReadPresentation(value)?.label).toBe('Reported available');
    expect(getGuestDrawerGuestReadPrecaution(value)).toContain('Completion is uncertain');
    expect(getGuestDrawerGuestReadPresentation(value)?.detail).toContain(
      'does not independently confirm thaw',
    );
    expect(GUEST_DRAWER_BACKUP_PRECAUTION).toContain('running VM does not prove thaw');
  });

  it('unknown private fields do not become an explanation or an installation recommendation', () => {
    const value = guest({
      guestAgentStatus: 'https://private.invalid/token=secret',
      diskStatusReason: 'raw-private-body',
    });
    const presentation = getGuestDrawerGuestReadPresentation(value)!;
    expect(presentation.label).toBe('Unknown');
    expect(JSON.stringify(presentation)).not.toMatch(
      /private|token=|secret|raw-private-body|Install/,
    );
    expect(getGuestDrawerGuestReadPrecaution(value)).toBeNull();
  });

  it('keeps a lock precaution despite absent version, status or disk data', () => {
    const value = guest({ lock: 'backup', disks: [], agentVersion: '', guestAgentStatus: '' });
    expect(getGuestDrawerGuestReadPresentation(value)).toMatchObject({
      label: 'Deferred',
      precaution: true,
    });
    expect(getGuestDrawerGuestReadPrecaution(value)).toContain('VM operation lock');
  });

  it('keeps state and current measurements independent; it does not relabel memory using a disk reason', () => {
    const value = guest({ guestAgentStatus: 'deferred', diskStatusReason: 'prev-vm-locked' });
    const original = structuredClone(value);
    getGuestDrawerGuestReadPresentation(value);
    getGuestDrawerGuestReadPrecaution(value);
    expect(value).toEqual(original);
  });

  it('does not treat a vSphere operation or container backup as QEMU state', () => {
    expect(
      getGuestDrawerGuestReadPresentation(
        guest({
          type: 'vm',
          platformType: 'vmware-vsphere',
          platformScopes: ['vmware-vsphere'],
          lock: 'snapshot',
        }),
      ),
    ).toBeNull();
    expect(
      getGuestDrawerGuestReadPresentation(
        guest({ type: 'lxc', lock: 'backup', guestAgentStatus: 'deferred' }),
      ),
    ).toBeNull();
  });
});

describe('backup activity is not a confirmed VM lock', () => {
  it('warns about a reported backup without inventing a lock or changing the reported flag', () => {
    const value = guest({ backupInProgress: true, guestAgentStatus: 'available', lock: '' });
    expect(getGuestDrawerGuestReadPresentation(value)?.label).toBe('Backup in progress');
    expect(getGuestDrawerGuestReadPrecaution(value)).toContain('A backup is reported in progress');
    expect(getGuestDrawerGuestReadPrecaution(value)).not.toContain('VM operation lock');
    expect((value as VM).guestAgentStatus).toBe('available');
  });
});

describe('existing filesystem guidance follows reading uncertainty, not an install diagnosis', () => {
  it.each([
    ['agent-not-running', 'Windows 11'],
    ['agent-disabled', 'Windows 11'],
    ['future-private-error', 'Android'],
  ])('keeps %s readings on %s truthful with a safe help destination', (reason, os) => {
    const [value, setValue] = createSignal(guest({ diskStatusReason: reason }));
    render(() => <GuestDrawerOverview {...overviewProps(value())} guestOsSummary={os} />);
    expect(screen.getByRole('link', { name: 'Filesystem reading guidance' })).toHaveAttribute(
      'href',
      '/docs/VM_DISK_MONITORING#a-missing-reading-is-not-an-installation-diagnosis',
    );
    expect(screen.getByTestId('guest-technical-details').textContent).not.toMatch(
      /Install and start|Enable it in VM Options|qemu-guest-agent|future-private-error/,
    );
    setValue({
      ...value(),
      diskStatusReason: `prev-${reason}`,
      disks: [{ mountpoint: '/data', total: 1024, used: 512, usage: 50 }],
    });
    expect(screen.getByText(/Using last known disk stats/)).toBeVisible();
    expect(screen.getByRole('link', { name: 'Filesystem reading guidance' })).toBeVisible();
    setValue({
      ...value(),
      diskStatusReason: '',
      disks: [{ mountpoint: '/data', total: 1024, used: 256, usage: 25 }],
    });
    expect(
      screen.queryByRole('link', { name: 'Filesystem reading guidance' }),
    ).not.toBeInTheDocument();
  });

  it('does not direct an independent LXC read to QEMU setup', () => {
    render(() => (
      <GuestDrawerOverview
        {...overviewProps(
          guest({
            type: 'lxc',
            telemetryAvailability: {
              cpu: true,
              memory: true,
              disk: false,
              networkIO: true,
              diskIO: true,
              uptime: true,
            },
          }),
        )}
      />
    ));
    expect(
      screen.queryByRole('link', { name: 'Filesystem reading guidance' }),
    ).not.toBeInTheDocument();
  });
});
