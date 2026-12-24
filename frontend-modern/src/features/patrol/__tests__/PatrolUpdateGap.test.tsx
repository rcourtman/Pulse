import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolUpdateStatus } from '@/api/patrol';

const state = vi.hoisted(() => ({ admin: true, resources: [] as unknown[] }));
vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({ resources: () => state.resources }),
}));
vi.mock('@/stores/sessionSettingsCapabilities', async (original) => ({
  ...(await original<typeof import('@/stores/sessionSettingsCapabilities')>()),
  sessionCanReadInfrastructureSettings: () => state.admin,
  sessionCanWriteOrgSettings: () => state.admin,
}));
vi.mock('@/components/shared/EnableRemoteCommandsDialog', () => ({
  default: (props: { target: { hostName: string }; onClose: () => void }) => (
    <button onClick={() => props.onClose()}>Commands on {props.target.hostName}</button>
  ),
}));

import { PatrolUpdateGap } from '../PatrolUpdateGap';

const show = (status: Partial<PatrolUpdateStatus>, onChanged?: () => void) =>
  render(() => (
    <Router>
      <Route
        path="*"
        component={() => (
          <PatrolUpdateGap
            status={{ waiting: 0, gap: 'Not possible yet.', ...status }}
            onChanged={onChanged}
          />
        )}
      />
    </Router>
  ));

describe('PatrolUpdateGap', () => {
  beforeEach(() => {
    state.admin = true;
    state.resources = [{ id: 'agent:pve', name: 'pve', agent: { agentId: 'pve' } }];
  });
  afterEach(cleanup);

  it('opens the setup for the machine that needs it', async () => {
    const changed = vi.fn();
    show({ fix: 'commands', fix_host_id: 'agent:pve' }, changed);
    fireEvent.click(screen.getByRole('button', { name: 'Allow commands' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Commands on pve' }));
    expect(changed).toHaveBeenCalledOnce();
  });

  it('shows how to turn on update checks, without the unreleased Software updates page', async () => {
    const changed = vi.fn();
    show({ fix: 'update_checks', fix_host_id: 'agent:pve' }, changed);
    fireEvent.click(screen.getByRole('button', { name: 'Turn on update checks' }));
    const dialog = await screen.findByRole('dialog', { name: 'Turn on update checks' });
    for (const button of within(dialog).getAllByRole('button', { expanded: false })) {
      fireEvent.click(button);
    }
    expect(dialog).toHaveTextContent('PULSE_ENABLE_APT_UPDATE_CHECKS=');
    // Parts of the Software updates guide itself, not of the shared instructions.
    expect(dialog).not.toHaveTextContent(/connect each machine|container images|this guide/i);
    fireEvent.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(changed).toHaveBeenCalledOnce();
  });

  it('leads to the agent installer', () => {
    show({ fix: 'agent' });
    expect(screen.getByRole('link', { name: 'Install the agent' })).toHaveAttribute(
      'href',
      '/settings/infrastructure?add=agent',
    );
  });

  it('only gives the reason when there is nothing to set up, or no permission to', () => {
    show({});
    expect(screen.queryByRole('button')).toBeNull();
    cleanup();
    state.admin = false;
    show({ fix: 'agent' });
    expect(screen.getByText('Not possible yet.')).toBeInTheDocument();
    expect(screen.queryByRole('link')).toBeNull();
  });
});
