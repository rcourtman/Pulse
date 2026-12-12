import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import { MapHostLoss } from '../MapHostLoss';

afterEach(cleanup);

it('keeps the current selection during refresh and drops it when the VM disappears', () => {
  const row = (id: string, type: Resource['type'], parentId?: string) =>
    ({
      id,
      type,
      name: id,
      parentId,
      status: 'online',
      lastSeen: Date.now(),
      platformType: 'proxmox-pve',
      proxmox: { instance: 'one' },
    }) as Resource;
  const pool = row('daily', 'storage', 'vault');
  pool.storage = {
    platform: 'pbs',
    topology: 'datastore',
    topConsumers: [{ resourceId: 'photos', resourceType: 'vm', name: 'photos' }],
  };
  const initial = [
    row('a', 'agent'),
    row('b', 'agent'),
    row('photos', 'vm', 'a'),
    row('archive', 'vm', 'b'),
    row('vault', 'pbs'),
    pool,
  ];
  const [rows, setRows] = createSignal(initial);
  render(() => <MapHostLoss hostId="b" resources={rows()} />);
  const picker = () => screen.getByLabelText(/Assume this server/);
  fireEvent.change(picker(), { target: { value: 'archive' } });
  expect(screen.getByRole('status')).toHaveTextContent('Backup access at risk');
  const moved = initial.map((r) => (r.id === 'photos' ? { ...r, parentId: 'b' } : { ...r }));
  setRows(moved);
  expect(picker()).toHaveValue('archive');
  expect(screen.getByRole('status')).toHaveTextContent('Guest and backup access at risk');
  setRows(moved.filter((r) => r.id !== 'archive'));
  expect(picker()).toHaveValue('');
  setRows(initial);
  expect(screen.getByRole('status')).toHaveTextContent('Server location unknown');
  setRows(initial.filter((r) => r !== pool));
  expect(screen.getByText('No current PBS links to assess.')).toBeVisible();
  setRows([]);
  expect(screen.getByText('Current host placement unavailable.')).toBeVisible();
});
