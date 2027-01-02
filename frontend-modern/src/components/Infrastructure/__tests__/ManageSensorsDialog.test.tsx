import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { HostNativeSensor } from '@/types/api';
import { RESOURCE_METADATA_CHANGED_EVENT } from '@/utils/resourceMetadataEvents';

const api = vi.hoisted(() => ({ getMetadata: vi.fn(), updateMetadata: vi.fn() }));
vi.mock('@/api/agentMetadata', async () => ({
  ...(await vi.importActual<typeof import('@/api/agentMetadata')>('@/api/agentMetadata')),
  AgentMetadataAPI: api,
}));

import { ManageSensorsDialog } from '../ManageSensorsDialog';
import { buildNativeSensorChipGroups } from '../resourceDetailMappers';

const temperature = (channel: number): HostNativeSensor => ({
  id: `chip/temp${channel}`,
  chip: 'chip',
  channel: `temp${channel}`,
  label: `T${channel}`,
  kind: 'temperature',
  unit: 'celsius',
  value: 30 + channel,
  status: 'ok',
});
const fan: HostNativeSensor = {
  ...temperature(1),
  id: 'chip/fan1',
  channel: 'fan1',
  label: 'Left side',
  kind: 'fan',
  unit: 'rpm',
};
const groups = buildNativeSensorChipGroups({
  native: [...[1, 2, 3, 4, 5, 6, 7].map(temperature), fan],
});
const onClose = vi.fn();
const open = () =>
  render(() => <ManageSensorsDialog agentId="host-1" groups={groups} onClose={onClose} />);
const nameField = (id: string) =>
  screen.findByRole('textbox', { name: new RegExp(`\\(${id}\\)`) }) as Promise<HTMLInputElement>;
const historyBox = (id: string) =>
  screen.getByRole('checkbox', { name: new RegExp(`\\(${id}\\)`) }) as HTMLInputElement;

beforeEach(() => {
  api.getMetadata.mockResolvedValue({ id: 'host-1' });
  api.updateMetadata.mockResolvedValue({ id: 'host-1' });
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe('ManageSensorsDialog', () => {
  it('saves names and history together and tells the open drawer', async () => {
    const changed = vi.fn();
    window.addEventListener(RESOURCE_METADATA_CHANGED_EVENT, changed);
    open();

    fireEvent.input(await nameField('chip/temp1'), { target: { value: ' Battery ' } });
    fireEvent.click(historyBox('chip/temp1'));
    fireEvent.click(historyBox('chip/temp2'));
    fireEvent.input(await nameField('chip/temp3'), { target: { value: ' ' } });
    expect(screen.queryByText('Left side')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(onClose).toHaveBeenCalled());
    const sensorPreferences = {
      'chip/temp1': { name: 'Battery', history: true },
      'chip/temp2': { history: true },
    };
    expect(api.updateMetadata).toHaveBeenCalledWith('host-1', { sensorPreferences });
    expect((changed.mock.calls[0][0] as CustomEvent).detail).toMatchObject({
      metadataKind: 'agent',
      metadataId: 'host-1',
      sensorPreferences,
    });
    window.removeEventListener(RESOURCE_METADATA_CHANGED_EVENT, changed);
  });

  it('stops at the history limit', async () => {
    open();
    await nameField('chip/temp1');
    for (let channel = 1; channel <= 6; channel += 1) {
      fireEvent.click(historyBox(`chip/temp${channel}`));
    }
    expect(screen.getByText('6 of 6 keep history')).toBeInTheDocument();
    expect(historyBox('chip/temp7')).toBeDisabled();
    fireEvent.click(historyBox('chip/temp6'));
    expect(historyBox('chip/temp7')).toBeEnabled();
  });

  it('keeps a saved sensor that is not reported, and lets it be removed', async () => {
    api.getMetadata.mockResolvedValue({
      id: 'host-1',
      sensorPreferences: { 'gone/temp1': { name: 'Dock', history: true } },
    });
    open();
    expect((await nameField('gone/temp1')).value).toBe('Dock');
    expect(screen.getByText('Not reported now')).toBeInTheDocument();
    fireEvent.click(historyBox('gone/temp1'));
    fireEvent.input(await nameField('gone/temp1'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(api.updateMetadata).toHaveBeenCalledWith('host-1', { sensorPreferences: {} }),
    );
  });

  it('cannot save over choices it failed to read, and stays open when a save fails', async () => {
    api.getMetadata.mockRejectedValueOnce(new Error('No connection'));
    open();
    expect(await screen.findByRole('alert')).toHaveTextContent('No connection');
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    cleanup();

    api.updateMetadata.mockRejectedValueOnce(new Error('Metadata file is full'));
    open();
    fireEvent.input(await nameField('chip/temp1'), { target: { value: 'Battery' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Metadata file is full');
    expect(onClose).not.toHaveBeenCalled();
    expect((await nameField('chip/temp1')).value).toBe('Battery');
  });
});
