import { afterEach, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { Resource, ResourceAgentMeta } from '@/types/resource';
import { AptUpgradeNotice, aptStatus } from './AptChecks';
import { softwareUpdateRows } from '@/features/softwareUpdates/model';

const resource = (agent: ResourceAgentMeta) =>
  ({ type: 'agent', id: 'one', name: 'host', agent: { agentId: 'one', ...agent } }) as Resource;
const upgraded = resource({ aptCheckState: 'disabled-after-upgrade' });
afterEach(() => {
  cleanup();
  localStorage.clear();
  syncSessionPresentationPolicy({
    requiresAuth: false,
    settingsCapabilities: { infrastructureRead: true } as never,
  });
});

it('only counts upgraded agents, once per agent, with a dismissal scoped to the operator', () => {
  const show = (username: string) =>
    render(() => (
      <AptUpgradeNotice
        username={username}
        resources={[upgraded, upgraded, resource({ agentId: 'two', aptCheckState: 'disabled' })]}
      />
    ));
  show('first');
  expect(screen.getByText('1 machine')).toBeTruthy();
  expect(screen.getByRole('status')).toHaveTextContent(
    'Package checks are off on 1 machine. After this upgrade, Pulse needs permission to show available updates.',
  );
  fireEvent.click(screen.getByRole('button', { name: 'Dismiss package check notice' }));
  expect(screen.queryByRole('status')).toBeNull();
  cleanup();
  show('first');
  expect(screen.queryByRole('status')).toBeNull();
  cleanup();
  show('second');
  expect(screen.getByRole('status')).toBeTruthy();
});

it('never calls stale, ambiguous, new or unsupported agents affected', () => {
  const resources = [
    resource({}),
    resource({ aptCheckState: 'disabled' }),
    resource({ aptCheckState: 'unsupported' }),
    resource({ aptCheckState: 'enabled' }),
    resource({ aptCheckState: 'disabled-after-upgrade', stale: true }),
    resource({
      aptCheckState: 'disabled-after-upgrade',
      identityConflict: {} as ResourceAgentMeta['identityConflict'],
    }),
  ];
  render(() => <AptUpgradeNotice resources={resources} />);
  expect(screen.queryByRole('status')).toBeNull();
});

it('keeps off, missing, failed and successful zero reports distinct', () => {
  const zero = {
    supported: true,
    manager: 'apt',
    checkedAt: new Date().toISOString(),
    pendingCount: 0,
  };
  expect(aptStatus({ aptCheckState: 'enabled', packageUpdates: zero })).toBe('On');
  expect(aptStatus({ aptCheckState: 'enabled', packageUpdates: { ...zero, error: 'error' } })).toBe(
    'Check failed',
  );
  expect(aptStatus({ aptCheckState: 'enabled' })).toBe('Waiting for a report');
  expect(aptStatus({ aptCheckState: 'unsupported' })).toBe('Unsupported');
  expect(aptStatus(upgraded.agent!)).toBe('Off after upgrade');
  const [row] = softwareUpdateRows(
    [resource({ aptCheckState: 'disabled', packageUpdates: zero })],
    Date.now(),
  );
  expect(row.checks[0].count).toBeUndefined();
  expect(row.state).toBe('unknown');
});

it('hides the Infrastructure settings link when infrastructureRead is withheld or the session is read-only', () => {
  syncSessionPresentationPolicy({
    requiresAuth: true,
    settingsCapabilities: { infrastructureRead: true } as never,
  });
  const first = render(() => <AptUpgradeNotice username="admin" resources={[upgraded]} />);
  expect(screen.getByRole('link', { name: 'View machines and setup' })).toHaveAttribute(
    'href',
    '/settings/infrastructure#apt-checks',
  );
  first.unmount();

  syncSessionPresentationPolicy({
    requiresAuth: true,
    settingsCapabilities: { infrastructureRead: false } as never,
  });
  const second = render(() => <AptUpgradeNotice username="viewer" resources={[upgraded]} />);
  expect(screen.getByText('1 machine')).toBeTruthy();
  expect(screen.queryByRole('link', { name: 'View machines and setup' })).toBeNull();
  expect(screen.getByRole('status')).toHaveTextContent('Ask your administrator');
  second.unmount();

  syncSessionPresentationPolicy({
    presentationPolicy: { demoMode: true, readOnly: true, hideCommercial: true, hideUpgrade: true },
    settingsCapabilities: { infrastructureRead: true } as never,
  });
  render(() => <AptUpgradeNotice username="demo" resources={[upgraded]} />);
  expect(screen.getByText('1 machine')).toBeTruthy();
  expect(screen.queryByRole('link', { name: 'View machines and setup' })).toBeNull();
});

it('explains the opt-in only for reporting agents affected by the upgrade', () => {
  render(() => (
    <AptUpgradeNotice
      resources={[
        upgraded,
        resource({ agentId: 'two', aptCheckState: 'disabled-after-upgrade' }),
        resource({ agentId: 'three', aptCheckState: 'disabled-after-upgrade', stale: true }),
      ]}
    />
  ));
  expect(screen.getByRole('status')).toHaveTextContent(
    'Package checks are off on 2 machines. After this upgrade, Pulse needs permission to show available updates.',
  );
});
