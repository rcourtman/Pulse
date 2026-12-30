import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { MonitoringAPI } from '@/api/monitoring';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import type { Alert } from '@/types/api';
import { setOrgID } from '@/utils/apiClient';

import { AlertRemoveDockerHostAction } from '../AlertRemoveDockerHostAction';

const makeAlert = (overrides: Partial<Alert> = {}): Alert =>
  ({
    id: 'docker-host-offline-box',
    type: 'docker-host-offline',
    level: 'critical',
    resourceId: 'docker:box-id',
    resourceName: 'box',
    message: "Docker host 'box' is offline",
    startTime: '2026-12-25T11:00:00Z',
    acknowledged: false,
    metadata: { hostId: 'box-id' },
    ...overrides,
  }) as Alert;

const confirm = () => {
  fireEvent.click(screen.getByRole('button', { name: 'Remove host' }));
  const dialog = screen.getByRole('dialog', { name: 'Remove box from Pulse?' });
  fireEvent.click(within(dialog).getByRole('button', { name: 'Remove host' }));
  return dialog;
};

describe('AlertRemoveDockerHostAction', () => {
  afterEach(() => {
    setOrgID(null);
    cleanup();
    vi.restoreAllMocks();
  });

  it('removes a listed host without force', async () => {
    const remove = vi.spyOn(MonitoringAPI, 'deleteDockerRuntime').mockResolvedValue({
      success: true,
    });
    render(() => <AlertRemoveDockerHostAction alert={makeAlert()} />);
    confirm();
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(remove.mock.calls).toEqual([['box-id', { expectedOrgID: 'default', retry: false }]]);
  });

  it('uses force only for a host Pulse does not list', async () => {
    const remove = vi
      .spyOn(MonitoringAPI, 'deleteDockerRuntime')
      .mockResolvedValueOnce({})
      .mockResolvedValueOnce({ success: true });
    render(() => <AlertRemoveDockerHostAction alert={makeAlert()} />);
    confirm();
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(remove.mock.calls).toEqual([
      ['box-id', { expectedOrgID: 'default', retry: false }],
      ['box-id', { force: true, expectedOrgID: 'default', retry: false }],
    ]);
  });

  it('keeps the dialog open and says why when removal fails', async () => {
    const remove = vi
      .spyOn(MonitoringAPI, 'deleteDockerRuntime')
      .mockRejectedValue(new Error('The host is online again'));
    render(() => <AlertRemoveDockerHostAction alert={makeAlert()} />);
    confirm();
    expect(await screen.findByRole('alert')).toHaveTextContent('The host is online again');
    expect(remove).toHaveBeenCalledTimes(1);
  });

  it('says that the host is reporting again', async () => {
    vi.spyOn(MonitoringAPI, 'deleteDockerRuntime').mockRejectedValue(
      Object.assign(new Error('Remote Docker runtime stop is unavailable'), { status: 410 }),
    );
    render(() => <AlertRemoveDockerHostAction alert={makeAlert()} />);
    confirm();
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'box is reporting again, so it was not removed.',
    );
  });

  it('cannot be closed while it is removing, so a failure is seen', async () => {
    let fail: (error: Error) => void = () => undefined;
    vi.spyOn(MonitoringAPI, 'deleteDockerRuntime').mockReturnValue(
      new Promise((_, reject) => {
        fail = reject;
      }),
    );
    render(() => <AlertRemoveDockerHostAction alert={makeAlert()} />);
    const dialog = confirm();
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeDisabled();
    fireEvent.keyDown(document, { key: 'Escape' });
    fail(new Error('No connection'));
    expect(await screen.findByRole('alert')).toHaveTextContent('No connection');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('is offered only for an offline Docker host', () => {
    render(() => (
      <>
        <AlertRemoveDockerHostAction alert={makeAlert({ type: 'cpu' })} />
        <AlertRemoveDockerHostAction alert={makeAlert({ metadata: {} })} />
      </>
    ));
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('closes the dialog and skips force-delete or stale toasts when switching organizations', async () => {
    let settleFirst!: (value: { success?: boolean }) => void;
    const remove = vi.spyOn(MonitoringAPI, 'deleteDockerRuntime').mockReturnValueOnce(
      new Promise((resolve) => {
        settleFirst = resolve;
      }),
    );
    const successToast = vi.spyOn(notificationStore, 'success').mockImplementation(() => 'toast-1');

    setOrgID('org-alpha');
    render(() => <AlertRemoveDockerHostAction alert={makeAlert()} />);
    confirm();
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    expect(remove).toHaveBeenCalledTimes(1);

    setOrgID('org-beta');
    eventBus.emit('org_switched', 'org-beta');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    settleFirst({});
    await Promise.resolve();
    await Promise.resolve();

    expect(remove).toHaveBeenCalledTimes(1);
    expect(remove).toHaveBeenCalledWith('box-id', { expectedOrgID: 'org-alpha', retry: false });
    expect(successToast).not.toHaveBeenCalled();
  });
});
