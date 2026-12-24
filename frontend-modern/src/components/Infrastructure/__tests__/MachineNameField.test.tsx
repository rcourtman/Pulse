import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AgentMetadataAPI } from '@/api/agentMetadata';
import { RESOURCE_METADATA_CHANGED_EVENT } from '@/utils/resourceMetadataEvents';
import { MachineNameField } from '../MachineNameField';

const access = vi.hoisted(() => ({ canWrite: true }));

vi.mock('@/stores/sessionCapabilities', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/stores/sessionCapabilities')>()),
  sessionCanWriteMonitoringMetadata: () => access.canWrite,
}));

vi.mock('@/api/agentMetadata', () => ({
  AgentMetadataAPI: { updateMetadata: vi.fn() },
}));

const updateMetadata = vi.mocked(AgentMetadataAPI.updateMetadata);

describe('MachineNameField', () => {
  beforeEach(() => {
    access.canWrite = true;
    updateMetadata.mockReset();
    updateMetadata.mockResolvedValue({ id: 'agent-a' });
  });
  afterEach(cleanup);

  it('saves a trimmed name, announces it, and restores the hostname', async () => {
    const changes: unknown[] = [];
    const [customName, setCustomName] = createSignal('');
    const onChange = (event: Event) => {
      const { detail } = event as CustomEvent<{ customDisplayName: string }>;
      changes.push(detail);
      setCustomName(detail.customDisplayName);
    };
    window.addEventListener(RESOURCE_METADATA_CHANGED_EVENT, onChange);
    render(() => (
      <MachineNameField
        naming={{ metadataId: 'agent-a', customName: customName(), reportedName: 'debian-12' }}
      />
    ));

    const input = screen.getByRole('textbox', { name: 'Machine name' });
    expect(input).toHaveAttribute('placeholder', 'debian-12');
    expect(screen.queryByRole('button', { name: 'Use hostname' })).not.toBeInTheDocument();
    fireEvent.input(input, { target: { value: '  Basement NAS ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    expect(await screen.findByRole('status')).toHaveTextContent('Name saved.');
    expect(updateMetadata).toHaveBeenLastCalledWith('agent-a', {
      customDisplayName: 'Basement NAS',
    });
    expect(input).toHaveValue('Basement NAS');

    fireEvent.click(screen.getByRole('button', { name: 'Use hostname' }));
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent('Reported hostname restored.'),
    );
    expect(updateMetadata).toHaveBeenLastCalledWith('agent-a', { customDisplayName: '' });
    expect(input).toHaveValue('');
    expect(changes).toEqual([
      { metadataKind: 'agent', metadataId: 'agent-a', customDisplayName: 'Basement NAS' },
      { metadataKind: 'agent', metadataId: 'agent-a', customDisplayName: '' },
    ]);
    window.removeEventListener(RESOURCE_METADATA_CHANGED_EVENT, onChange);
  });

  it('keeps what was typed when saving fails', async () => {
    updateMetadata.mockRejectedValue(new Error('Name must be one line'));
    render(() => (
      <MachineNameField
        naming={{ metadataId: 'agent-a', customName: '', reportedName: 'debian-12' }}
      />
    ));
    const input = screen.getByRole('textbox', { name: 'Machine name' });
    fireEvent.input(input, { target: { value: 'NAS' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(await screen.findByRole('alert')).toHaveTextContent('Name must be one line');
    expect(input).toHaveValue('NAS');
  });

  it('shows the name without controls when the session cannot edit it', () => {
    access.canWrite = false;
    render(() => (
      <MachineNameField
        naming={{ metadataId: 'agent-a', customName: 'Basement NAS', reportedName: 'debian-12' }}
      />
    ));
    expect(screen.getByText('Basement NAS')).toBeInTheDocument();
    expect(screen.getByText('debian-12')).toBeInTheDocument();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
  });
});
