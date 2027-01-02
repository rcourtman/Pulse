import { cleanup, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { UpdateStatus } from '@/api/updates';

const getUpdateStatus = vi.hoisted(() => vi.fn());
const apiFetch = vi.hoisted(() => vi.fn());
vi.mock('@/api/updates', () => ({ UpdatesAPI: { getUpdateStatus } }));
vi.mock('@/utils/apiClient', () => ({ apiFetch }));
vi.mock('@/stores/updates', () => ({
  updateStore: { versionInfo: () => ({ version: '6.5.0' }) },
}));
vi.mock('@/utils/logger', () => ({
  logger: { info: vi.fn(), warn: vi.fn(), error: vi.fn(), debug: vi.fn() },
}));

import { UpdateProgressModal } from '@/components/UpdateProgressModal';

class FakeEventSource {
  static latest: FakeEventSource;
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: string }) => void) | null = null;
  onerror: (() => void) | null = null;
  constructor() {
    FakeEventSource.latest = this;
  }
  close() {}
}
const report = (status: Partial<UpdateStatus>) =>
  FakeEventSource.latest.onmessage?.({
    data: JSON.stringify({ message: '', progress: 0, updatedAt: '', ...status }),
  });
const serve = (version: string) =>
  apiFetch.mockImplementation(async () => ({ ok: true, json: async () => ({ version }) }));
const refuseConnections = () => {
  apiFetch.mockRejectedValue(new TypeError('Failed to fetch'));
  getUpdateStatus.mockRejectedValue(new TypeError('Failed to fetch'));
};

describe('UpdateProgressModal outcomes', () => {
  const originalLocation = window.location;
  let reload: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal('EventSource', FakeEventSource);
    reload = vi.fn();
    Object.defineProperty(window, 'location', {
      value: { ...originalLocation, reload },
      writable: true,
      configurable: true,
    });
    getUpdateStatus.mockReset();
    apiFetch.mockReset();
    serve('6.5.0');
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    vi.unstubAllGlobals();
    Object.defineProperty(window, 'location', {
      value: originalLocation,
      writable: true,
      configurable: true,
    });
  });

  const renderModal = (
    options: {
      isOpen?: () => boolean;
      connected?: () => boolean;
      reconnecting?: () => boolean;
    } = {},
  ) =>
    render(() => (
      <UpdateProgressModal
        isOpen={options.isOpen?.() ?? true}
        onClose={() => undefined}
        onViewHistory={() => undefined}
        connected={options.connected ?? (() => true)}
        reconnecting={options.reconnecting ?? (() => false)}
      />
    ));

  it('shows an update that finished with an error as failed, with its reason', async () => {
    renderModal();
    report({ status: 'applying', progress: 80 });
    report({ status: 'completed', progress: 100, error: 'The service did not restart.' });
    await vi.advanceTimersByTimeAsync(60_000);

    expect(screen.getByText('Update Failed')).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('The service did not restart.');
    expect(screen.queryByText('Update Completed Successfully')).toBeNull();
    expect(reload).not.toHaveBeenCalled();
  });

  // The old process answers for a moment after 'completed'. It is not the new version.
  it('does not claim success while the old version is still answering', async () => {
    renderModal();
    report({ status: 'applying', progress: 80 });
    report({ status: 'completed', progress: 100 });
    await vi.advanceTimersByTimeAsync(1_000);

    expect(screen.getByText('Pulse is restarting...')).toBeInTheDocument();
    expect(screen.queryByText('Update Completed Successfully')).toBeNull();
    expect(reload).not.toHaveBeenCalled();
  });

  it('reloads after a rollback whose final status was lost, once the older version answers', async () => {
    renderModal();
    report({ status: 'restoring', progress: 60, message: 'Restoring backup...' });
    refuseConnections();
    FakeEventSource.latest.onerror?.();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(screen.getByText('Pulse is restarting...')).toBeInTheDocument();
    expect(reload).not.toHaveBeenCalled();

    serve('6.4.0');
    await vi.advanceTimersByTimeAsync(15_000);
    expect(reload).toHaveBeenCalled();
  });

  it('reloads soon after live updates reconnect instead of waiting out the retry delay', async () => {
    const [connected, setConnected] = createSignal(true);
    renderModal({ connected });
    report({ status: 'restarting', progress: 95 });
    refuseConnections();
    setConnected(false);
    // Long enough for the version check to back off to its longest wait.
    await vi.advanceTimersByTimeAsync(31_000);
    expect(reload).not.toHaveBeenCalled();
    apiFetch.mockClear();

    serve('6.6.0');
    setConnected(true);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(apiFetch).toHaveBeenCalledTimes(1);
    expect(reload).toHaveBeenCalledTimes(1);
  });

  // Someone who hid the progress is working elsewhere and could lose unsaved input.
  it('does not reload the page after the progress was hidden', async () => {
    const [isOpen, setIsOpen] = createSignal(true);
    renderModal({ isOpen });
    report({ status: 'restarting', progress: 95 });
    await vi.advanceTimersByTimeAsync(1_000);

    setIsOpen(false);
    serve('6.6.0');
    await vi.advanceTimersByTimeAsync(60_000);
    expect(reload).not.toHaveBeenCalled();
  });
});
