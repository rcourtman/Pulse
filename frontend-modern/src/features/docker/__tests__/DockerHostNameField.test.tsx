import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createStore } from 'solid-js/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { MonitoringAPI } from '@/api/monitoring';
import type { Resource } from '@/types/resource';
import { DockerHostNameField } from '../DockerHostNameField';

const access = vi.hoisted(() => ({ canManage: true, readOnly: false }));

vi.mock('@/stores/sessionSettingsCapabilities', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/stores/sessionSettingsCapabilities')>()),
  sessionCanManageDocker: () => access.canManage,
}));

vi.mock('@/stores/sessionPresentationPolicy', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/stores/sessionPresentationPolicy')>()),
  presentationPolicyIsReadOnly: () => access.readOnly,
}));

vi.mock('@/api/monitoring', () => ({
  MonitoringAPI: { setDockerRuntimeDisplayName: vi.fn() },
}));

const setDisplayName = vi.mocked(MonitoringAPI.setDockerRuntimeDisplayName);

const makeHost = (docker: Partial<NonNullable<Resource['docker']>> = {}) =>
  ({
    id: 'agent-row',
    name: 'tower',
    type: 'docker-host',
    docker: { hostSourceId: 'docker-1', hostname: 'tower', ...docker },
  }) as Resource;

describe('DockerHostNameField', () => {
  beforeEach(() => {
    access.canManage = true;
    access.readOnly = false;
    setDisplayName.mockReset();
    setDisplayName.mockResolvedValue(undefined);
  });
  afterEach(cleanup);

  it('saves a trimmed name to the Docker host and restores the reported one', async () => {
    render(() => <DockerHostNameField host={makeHost()} />);

    const input = screen.getByRole('textbox', { name: 'Host name in Pulse' });
    expect(input).toHaveAttribute('placeholder', 'tower');
    expect(screen.getByRole('button', { name: 'Save name' })).toBeDisabled();
    expect(screen.queryByRole('button', { name: 'Use hostname' })).not.toBeInTheDocument();

    fireEvent.input(input, { target: { value: '  Media box ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save name' }));
    expect(await screen.findByRole('status')).toHaveTextContent('Name saved.');
    expect(setDisplayName).toHaveBeenLastCalledWith('docker-1', 'Media box');
    expect(input).toHaveValue('Media box');

    // Restoring is offered at once, before the host's next live update.
    fireEvent.click(screen.getByRole('button', { name: 'Use hostname' }));
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent('Reported hostname restored.'),
    );
    expect(setDisplayName).toHaveBeenLastCalledWith('docker-1', '');
    expect(input).toHaveValue('');
  });

  it('restores the reported name when the field is emptied', async () => {
    render(() => <DockerHostNameField host={makeHost({ customDisplayName: 'Media box' })} />);
    const input = screen.getByRole('textbox', { name: 'Host name in Pulse' });
    expect(input).toHaveValue('Media box');
    fireEvent.input(input, { target: { value: '' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    await waitFor(() => expect(setDisplayName).toHaveBeenCalledWith('docker-1', ''));
  });

  it('keeps typing through live updates and takes a name saved elsewhere', () => {
    const [host, setHost] = createStore(makeHost());
    render(() => <DockerHostNameField host={host} />);
    const input = screen.getByRole('textbox', { name: 'Host name in Pulse' });
    fireEvent.input(input, { target: { value: 'Med' } });
    setHost('docker', { hostname: 'tower', containerCount: 4 });
    expect(input).toHaveValue('Med');
    setHost('docker', { customDisplayName: 'Attic' });
    expect(input).toHaveValue('Attic');
  });

  it('keeps what was typed when saving fails', async () => {
    setDisplayName.mockRejectedValue(new Error('Docker / Podman agent not found'));
    render(() => <DockerHostNameField host={makeHost()} />);
    const input = screen.getByRole('textbox', { name: 'Host name in Pulse' });
    fireEvent.input(input, { target: { value: 'Media box' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save name' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Docker / Podman agent not found');
    expect(input).toHaveValue('Media box');
    expect(screen.queryByRole('button', { name: 'Use hostname' })).not.toBeInTheDocument();
  });

  it.each([
    ['cannot manage Docker', { canManage: false, readOnly: false }],
    ['is read-only', { canManage: true, readOnly: true }],
  ])('shows the name without controls when the session %s', (_, session) => {
    Object.assign(access, session);
    render(() => <DockerHostNameField host={makeHost({ customDisplayName: 'Media box' })} />);
    expect(screen.getByText('Media box')).toBeInTheDocument();
    expect(screen.getByText('tower')).toBeInTheDocument();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });
});
