import { execFileSync } from 'node:child_process';
import { afterEach, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import type { Resource, ResourceAgentMeta } from '@/types/resource';
import { aptAgents, aptChecksCommand, AptPermission, aptStatus } from './AptChecks';
import { softwareUpdateRows } from '@/features/softwareUpdates/model';

const resource = (agent: ResourceAgentMeta) =>
  ({ type: 'agent', id: 'one', name: 'host', agent: { agentId: 'one', ...agent } }) as Resource;
const upgraded = resource({ aptCheckState: 'disabled-after-upgrade' });
afterEach(cleanup);

it('shows the change only in requested help and keeps both local choices closed', () => {
  render(() => <AptPermission agents={[upgraded.agent!]} />);
  const toggle = (name: RegExp) => fireEvent.click(screen.getByRole('button', { name }));
  expect(screen.queryByText(/Older agents/)).toBeNull();
  toggle(/Package update checks/);
  expect(screen.getByText(/Older agents/)).toBeTruthy();
  expect(screen.getByText('Off after upgrade')).toBeTruthy();
  expect(screen.queryByText(/PULSE_ENABLE_APT/)).toBeNull();
  toggle(/How to turn checks off/);
  expect(screen.getByText('PULSE_ENABLE_APT_UPDATE_CHECKS=false')).toBeTruthy();
  expect(screen.queryByText(/CHECKS=true/)).toBeNull();
  toggle(/Package update checks/);
  toggle(/Package update checks/);
  expect(screen.queryByText(/PULSE_ENABLE_APT/)).toBeNull();
  toggle(/How to turn checks on/);
  expect(screen.getByText('PULSE_ENABLE_APT_UPDATE_CHECKS=true')).toBeTruthy();
  expect(screen.queryByText(/CHECKS=false/)).toBeNull();
  // Told before the command is copied, not only in the optional details.
  expect(screen.getByText(/inside every running Debian, Devuan and Ubuntu LXC/)).toBeTruthy();
  toggle(/How to turn checks off/);
  expect(screen.queryByText(/inside every running/)).toBeNull();
  expect(screen.queryByText(/CHECKS=true/)).toBeNull();
  expect(screen.getByText('PULSE_ENABLE_APT_UPDATE_CHECKS=false')).toBeTruthy();
});

it('gives one command per choice that saves it and restarts the agent', () => {
  for (const enable of [true, false]) {
    const [, save, reload, restart] = aptChecksCommand(enable).split(' && ');
    const [write, file] = save.split(' > ');
    // systemd reads drop-ins in name order, so this must follow override.conf.
    expect(file).toMatch(/pulse-agent\.service\.d\/zz-pulse-apt-checks\.conf$/);
    expect(execFileSync('sh', ['-c', write], { encoding: 'utf8' })).toBe(
      `[Service]\nEnvironment=PULSE_ENABLE_APT_UPDATE_CHECKS=${enable}\n`,
    );
    expect([reload, restart]).toEqual([
      'systemctl daemon-reload',
      'systemctl restart pulse-agent.service',
    ]);
  }
});

it('deduplicates linked agents and omits stale upgrade guidance and conflicting identities', () => {
  const agents = aptAgents([
    resource({ aptCheckState: 'disabled-after-upgrade', stale: true }),
    resource({ aptCheckState: 'disabled' }),
    resource({ agentId: 'two', aptCheckState: 'disabled-after-upgrade', stale: true }),
    resource({ agentId: 'three', identityConflict: {} as ResourceAgentMeta['identityConflict'] }),
  ]);
  expect(agents.size).toBe(2);
  render(() => <AptPermission agents={[...agents.values()]} />);
  fireEvent.click(screen.getByRole('button', { name: /Package update checks/ }));
  expect(screen.queryByText(/Older agents/)).toBeNull();
  expect(screen.getByText('Off')).toBeTruthy();
  expect(screen.getByText('Agent stopped reporting')).toBeTruthy();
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
