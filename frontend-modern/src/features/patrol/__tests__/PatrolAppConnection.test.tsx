import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolAppView } from '@/api/patrol';

const api = vi.hoisted(() => ({
  getPatrolApp: vi.fn(),
  connectPatrolApp: vi.fn(),
  disconnectPatrolApp: vi.fn(),
}));
vi.mock('@/api/patrol', () => api);

import { PatrolAppConnection } from '../PatrolAppConnection';

const apps: PatrolAppView['apps'] = [
  {
    app: 'pihole',
    name: 'Pi-hole',
    secret_label: 'Password',
    secret_hint: 'An app password is best.',
    instruction: 'Tell me if ad blocking stops working',
  },
  {
    app: 'qbittorrent',
    name: 'qBittorrent',
    secret_label: 'Password',
    secret_hint: 'The Web UI password.',
    needs_username: true,
    instruction: 'Tell me if torrents stop seeding',
  },
];
const suggested: PatrolAppView = {
  apps,
  suggested_app: 'pihole',
  suggested_url: 'http://192.168.1.5',
};
const connected: PatrolAppView = {
  apps,
  connection: { app: 'pihole', url: 'http://192.168.1.5', has_secret: true },
};

describe('PatrolAppConnection', () => {
  const onChange = vi.fn();
  const show = () => render(() => <PatrolAppConnection resourceId="lxc 1" onChange={onChange} />);

  beforeEach(() => vi.resetAllMocks());
  afterEach(cleanup);

  it('connects the app it recognised and offers what Patrol can now watch', async () => {
    api.getPatrolApp.mockResolvedValue(suggested);
    api.connectPatrolApp.mockResolvedValue(connected);
    show();
    fireEvent.click(await screen.findByRole('button', { name: 'Connect Pi-hole' }));
    expect(screen.getByLabelText('Address')).toHaveValue('http://192.168.1.5');
    fireEvent.input(screen.getByLabelText('Password'), { target: { value: 'pw' } });
    fireEvent.click(screen.getByRole('button', { name: 'Connect' }));

    expect(await screen.findByText('Connected to Pi-hole')).toBeInTheDocument();
    expect(api.connectPatrolApp).toHaveBeenCalledWith({
      resource_id: 'lxc 1',
      app: 'pihole',
      url: 'http://192.168.1.5',
      secret: 'pw',
      fingerprint: undefined,
    });
    expect(onChange).toHaveBeenLastCalledWith(apps[0]);
  });

  it('trusts an unknown certificate only when asked to', async () => {
    api.getPatrolApp.mockResolvedValue(suggested);
    api.connectPatrolApp.mockRejectedValueOnce(
      Object.assign(new Error('Pulse does not know this certificate.'), {
        details: { fingerprint: 'AA:BB' },
      }),
    );
    show();
    fireEvent.click(await screen.findByRole('button', { name: 'Connect Pi-hole' }));
    fireEvent.click(screen.getByRole('button', { name: 'Connect' }));
    expect(await screen.findByText('AA:BB')).toBeInTheDocument();
    expect(api.connectPatrolApp).toHaveBeenCalledTimes(1);

    api.connectPatrolApp.mockResolvedValue(connected);
    fireEvent.click(screen.getByRole('button', { name: 'Trust this certificate' }));
    await screen.findByText('Connected to Pi-hole');
    expect(api.connectPatrolApp.mock.calls[1][0]).toMatchObject({ fingerprint: 'AA:BB' });
  });

  it('keeps the saved password only while it goes to the same place', async () => {
    api.getPatrolApp.mockResolvedValue(connected);
    api.connectPatrolApp.mockRejectedValue(new Error('No'));
    show();
    fireEvent.click(await screen.findByRole('button', { name: 'Change' }));
    fireEvent.click(screen.getByRole('button', { name: 'Connect' }));
    await screen.findByText('No');
    expect(api.connectPatrolApp.mock.calls[0][0]).not.toHaveProperty('secret');

    fireEvent.input(screen.getByLabelText('Address'), { target: { value: 'http://other' } });
    fireEvent.click(screen.getByRole('button', { name: 'Connect' }));
    await waitFor(() => expect(api.connectPatrolApp).toHaveBeenCalledTimes(2));
    expect(api.connectPatrolApp.mock.calls[1][0]).toMatchObject({ secret: '' });
  });

  it('asks before it disconnects', async () => {
    api.getPatrolApp.mockResolvedValueOnce(connected).mockResolvedValue({ apps });
    show();
    fireEvent.click(await screen.findByRole('button', { name: 'Disconnect' }));
    expect(api.disconnectPatrolApp).not.toHaveBeenCalled();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Keep' })).toHaveFocus());
    fireEvent.click(screen.getByRole('button', { name: 'Keep' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Disconnect' })).toHaveFocus());
    fireEvent.click(screen.getByRole('button', { name: 'Disconnect' }));
    fireEvent.click(screen.getByRole('button', { name: 'Disconnect' }));
    expect(await screen.findByRole('button', { name: 'Connect an app' })).toBeInTheDocument();
    expect(api.disconnectPatrolApp).toHaveBeenCalledWith('lxc 1');
    expect(onChange).toHaveBeenLastCalledWith(undefined);
  });
});
