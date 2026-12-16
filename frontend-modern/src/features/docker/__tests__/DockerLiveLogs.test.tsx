import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, expect, it, vi } from 'vitest';
import { eventBus } from '@/stores/events';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import type { Resource } from '@/types/resource';
import { DockerLiveLogs } from '../DockerLiveLogs';

const { read } = vi.hoisted(() => ({ read: vi.fn() }));
vi.mock('@/utils/apiClient', () => ({ apiFetchJSON: read, getOrgID: () => 'org' }));
vi.mock('@/stores/sessionPresentationPolicy', () => ({
  presentationPolicyIsReadOnly: () => false,
}));
const container = { id: 'web', name: 'web', docker: { containerId: 'exact' } } as Resource;

afterEach(() => {
  syncSessionSettingsCapabilities({ requiresAuth: false });
  cleanup();
  read.mockReset();
});
it('reads only on request and discards a response after the tenant changes', async () => {
  let deliver!: (result: { lines: string[] }) => void;
  read.mockImplementation(
    () =>
      new Promise((resolve) => {
        deliver = resolve;
      }),
  );
  render(() => <DockerLiveLogs hostId="east" enabled={true} containers={[container]} />);
  const panel = screen.getByText('Live container logs').closest('details')!;
  panel.open = true;
  expect(read).not.toHaveBeenCalled();
  await fireEvent.click(screen.getByRole('button', { name: 'Follow logs' }));
  const options = read.mock.calls[0][1];
  expect(JSON.parse(options.body)).toEqual({ hostId: 'east', containerId: 'exact' });
  expect(options.expectedOrgID).toBe('org');
  eventBus.emit('org_switched', 'other');
  expect(options.signal.aborted).toBe(true);
  deliver({ lines: ['old tenant log'] });
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Follow logs' })).toBeInTheDocument(),
  );
  expect(screen.queryByText('old tenant log')).not.toBeInTheDocument();
});

it('explains when no containers have live log IDs instead of showing an empty selector', () => {
  const withoutId = { id: 'orphan', name: 'orphan', docker: {} } as Resource;
  render(() => <DockerLiveLogs hostId="east" enabled={true} containers={[withoutId]} />);
  expect(
    screen.getByText(
      'No containers with live log IDs are currently reported for this application.',
    ),
  ).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Follow logs' })).not.toBeInTheDocument();
});

it('shows styled error notice on tail failure and following status when streaming', async () => {
  read.mockRejectedValueOnce(new Error('Agent unreachable (timeout)'));
  render(() => <DockerLiveLogs hostId="east" enabled={true} containers={[container]} />);
  const panel = screen.getByText('Live container logs').closest('details')!;
  panel.open = true;

  await fireEvent.click(screen.getByRole('button', { name: 'Follow logs' }));
  const alert = await screen.findByRole('alert');
  expect(alert).toHaveTextContent('Agent unreachable (timeout)');

  read.mockResolvedValueOnce({ lines: ['ready on :8080'], truncated: false });
  await fireEvent.click(screen.getByRole('button', { name: 'Follow logs' }));
  expect(await screen.findByText('Following web')).toBeInTheDocument();
  expect(screen.getByText('ready on :8080')).toBeInTheDocument();
});

it('withholds live log controls for viewers and tokens without docker:manage and aborts if access drops', async () => {
  syncSessionSettingsCapabilities({
    requiresAuth: true,
    tokenScopes: ['monitoring:read', 'settings:read'],
    settingsCapabilities: { infrastructureRead: true } as never,
  });
  render(() => <DockerLiveLogs hostId="east" enabled={true} containers={[container]} />);
  const panel = screen.getByText('Live container logs').closest('details')!;
  panel.open = true;
  expect(
    screen.getByText('Live reads require an administrator session on your Pulse instance.'),
  ).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Follow logs' })).toBeNull();

  // Grant docker:manage, start following, then drop capability and verify abort.
  syncSessionSettingsCapabilities({
    requiresAuth: true,
    tokenScopes: ['monitoring:read', 'docker:manage'],
    settingsCapabilities: { infrastructureRead: false } as never,
  });
  let finish!: (value: { lines: string[]; truncated: boolean }) => void;
  read.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );
  await fireEvent.click(screen.getByRole('button', { name: 'Follow logs' }));
  const options = read.mock.calls[0][1];
  expect(options.signal.aborted).toBe(false);

  syncSessionSettingsCapabilities({
    requiresAuth: true,
    settingsCapabilities: { infrastructureRead: false } as never,
  });
  expect(options.signal.aborted).toBe(true);
  finish({ lines: ['stale log line'], truncated: false });
  await Promise.resolve();
  expect(screen.queryByRole('button', { name: 'Follow logs' })).toBeNull();
  expect(screen.queryByText('stale log line')).toBeNull();
});
