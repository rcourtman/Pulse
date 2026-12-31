import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolWorkReceipt, PatrolWorkReceiptListResponse } from '@/api/patrolAttention';

const apiMocks = vi.hoisted(() => ({ getReceipts: vi.fn() }));

vi.mock('@/api/patrolAttention', async (importOriginal) => {
  const original = await importOriginal<typeof import('@/api/patrolAttention')>();
  return {
    ...original,
    getPatrolWorkReceipts: (...args: unknown[]) => apiMocks.getReceipts(...args),
  };
});

import { PatrolRecentWorkPanel } from '../PatrolRecentWorkPanel';

const receipt = (overrides: Partial<PatrolWorkReceipt> = {}): PatrolWorkReceipt => ({
  actionId: 'action-1',
  resourceId: 'docker:host/service/jellyfin',
  resourceName: 'Jellyfin',
  capabilityName: 'restart',
  verifiedAt: '2026-08-14T07:05:00Z',
  evidenceClass: 'agent_attested',
  originSurface: 'patrol',
  findingId: 'finding-1',
  ...overrides,
});

const response = (items: PatrolWorkReceipt[]): PatrolWorkReceiptListResponse => ({
  data: items,
  count: items.length,
  limit: 6,
});

function pendingRead() {
  let resolve!: (value: PatrolWorkReceiptListResponse) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<PatrolWorkReceiptListResponse>((done, fail) => {
    resolve = done;
    reject = fail;
  });
  return { promise, resolve, reject };
}

describe('PatrolRecentWorkPanel', () => {
  beforeEach(() => {
    apiMocks.getReceipts.mockReset();
  });
  afterEach(cleanup);

  it.each(['success', 'error'])(
    'reports initial layout readiness once after %s, never on refresh',
    async (outcome) => {
      const first = pendingRead();
      apiMocks.getReceipts.mockReturnValueOnce(first.promise);
      const onInitialLoad = vi.fn();
      render(() => <PatrolRecentWorkPanel onInitialLoad={onInitialLoad} />);
      expect(onInitialLoad).not.toHaveBeenCalled();
      if (outcome === 'success') first.resolve(response([]));
      else first.reject(new Error('Receipts unavailable'));
      await waitFor(() => expect(onInitialLoad).toHaveBeenCalledTimes(1));
      apiMocks.getReceipts.mockResolvedValue(response([receipt()]));
      document.dispatchEvent(new Event('visibilitychange'));
      await screen.findByText('Jellyfin');
      expect(onInitialLoad).toHaveBeenCalledTimes(1);
    },
  );

  it('does not report readiness to an unmounted Activity view', async () => {
    const first = pendingRead();
    apiMocks.getReceipts.mockReturnValueOnce(first.promise);
    const onInitialLoad = vi.fn();
    render(() => <PatrolRecentWorkPanel onInitialLoad={onInitialLoad} />);
    cleanup();
    first.resolve(response([]));
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(onInitialLoad).not.toHaveBeenCalled();
  });

  it('shows server-authored verified Patrol work receipts', async () => {
    apiMocks.getReceipts.mockResolvedValue(response([receipt()]));

    render(() => <PatrolRecentWorkPanel />);

    expect(await screen.findByText('Confirmed by executing agent')).toBeInTheDocument();
    expect(screen.getAllByText('Verified')).toHaveLength(1);
    expect(screen.getByText('Restart completed')).toBeInTheDocument();
    expect(screen.getByText('Jellyfin')).toBeInTheDocument();
    expect(apiMocks.getReceipts).toHaveBeenCalledWith(6);
  });

  it('turns a retired opaque resource id into a calm resource label', async () => {
    apiMocks.getReceipts.mockResolvedValue(
      response([
        receipt({
          resourceId: 'app-container-4c19e723fbfae98b',
          resourceName: 'app-container-4c19e723fbfae98b',
          evidenceClass: 'independent',
        }),
      ]),
    );

    render(() => <PatrolRecentWorkPanel />);

    expect(await screen.findByText('App container')).toBeInTheDocument();
    expect(screen.getByText(/…fae98b/)).toBeInTheDocument();
    expect(screen.getByText('Confirmed by independent observer')).toBeInTheDocument();
    expect(screen.queryByText('app-container-4c19e723fbfae98b')).not.toBeInTheDocument();
  });

  it('does not imply successful work when there is no verified receipt', async () => {
    apiMocks.getReceipts.mockResolvedValue(response([]));

    const { container } = render(() => <PatrolRecentWorkPanel />);
    await waitFor(() => expect(apiMocks.getReceipts).toHaveBeenCalled());
    await Promise.resolve();

    expect(container.querySelector('section')).toBeNull();
    expect(screen.queryByText('Verified')).not.toBeInTheDocument();
  });

  it('reports a failed first read without claiming there are no outcomes, then retries to empty', async () => {
    const retry = pendingRead();
    apiMocks.getReceipts
      .mockRejectedValueOnce(new Error('Receipt service unavailable'))
      .mockReturnValueOnce(retry.promise);
    render(() => <PatrolRecentWorkPanel />);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Verified work is unavailable');
    expect(alert).toHaveTextContent('Receipt service unavailable');
    expect(screen.queryByText('No verified outcomes yet')).toBeNull();
    expect(screen.queryByRole('list')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(screen.getByRole('status')).toHaveTextContent('Loading verified work');
    expect(screen.getByRole('button', { name: 'Retrying…' })).toBeDisabled();
    expect(screen.getByRole('button', { name: /Refresh/ })).toBeDisabled();

    retry.resolve(response([]));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(screen.queryByRole('region', { name: 'Fixes that worked' })).toBeNull();
  });

  it.each(['empty', 'failed'])(
    'ignores a late %s first read after a newer refresh has settled',
    async (outcome) => {
      const first = pendingRead();
      const onInitialLoad = vi.fn();
      apiMocks.getReceipts
        .mockReturnValueOnce(first.promise)
        .mockResolvedValueOnce(response([receipt()]));
      render(() => <PatrolRecentWorkPanel onInitialLoad={onInitialLoad} />);
      document.dispatchEvent(new Event('visibilitychange'));
      await screen.findByText('Jellyfin');
      expect(onInitialLoad).toHaveBeenCalledTimes(1);
      expect(screen.getByRole('button', { name: /Refresh/ })).toBeEnabled();

      if (outcome === 'empty') first.resolve(response([]));
      else first.reject(new Error('Earlier read failed'));
      await Promise.resolve();
      expect(screen.getByText('Jellyfin')).toBeVisible();
      expect(screen.queryByRole('alert')).toBeNull();
      expect(onInitialLoad).toHaveBeenCalledTimes(1);
    },
  );

  it('lets slow reads settle before polling again', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    try {
      const first = pendingRead();
      const poll = pendingRead();
      const onInitialLoad = vi.fn();
      apiMocks.getReceipts.mockReturnValueOnce(first.promise).mockReturnValueOnce(poll.promise);
      render(() => <PatrolRecentWorkPanel onInitialLoad={onInitialLoad} />);
      vi.advanceTimersByTime(31_000);
      expect(apiMocks.getReceipts).toHaveBeenCalledTimes(1);
      first.resolve(response([receipt()]));
      await screen.findByText('Jellyfin');
      expect(onInitialLoad).toHaveBeenCalledTimes(1);

      vi.advanceTimersByTime(60_000);
      expect(apiMocks.getReceipts).toHaveBeenCalledTimes(2);
      poll.reject(new Error('Delayed refresh failed'));
      expect(await screen.findByRole('alert')).toHaveTextContent('Delayed refresh failed');
      expect(screen.getByText('Jellyfin')).toBeVisible();
      expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled();
      expect(onInitialLoad).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps verified records when a refresh omits its receipt list', async () => {
    apiMocks.getReceipts
      .mockResolvedValueOnce(response([receipt()]))
      .mockResolvedValueOnce({ count: 1, limit: 6 });
    render(() => <PatrolRecentWorkPanel />);
    await screen.findByText('Jellyfin');
    fireEvent.click(screen.getByRole('button', { name: /Refresh/ }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Verified work is unavailable');
    expect(screen.getByText('Jellyfin')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled();
  });

  it('withdraws cached records on access denial even when an earlier read succeeds later', async () => {
    const earlier = pendingRead();
    apiMocks.getReceipts
      .mockResolvedValueOnce(response([receipt()]))
      .mockReturnValueOnce(earlier.promise)
      .mockRejectedValueOnce(Object.assign(new Error('Access denied'), { status: 403 }));
    render(() => <PatrolRecentWorkPanel />);
    await screen.findByText('Jellyfin');
    document.dispatchEvent(new Event('visibilitychange'));
    fireEvent.click(screen.getByRole('button', { name: /Refresh/ }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Access denied');
    expect(screen.queryByText('Jellyfin')).toBeNull();
    earlier.resolve(response([receipt()]));
    await Promise.resolve();
    expect(screen.queryByRole('list')).toBeNull();
    expect(screen.queryByText('No verified outcomes yet')).toBeNull();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled();
  });

  it('keeps the last truthful receipts visible if a background refresh fails and lets operators retry', async () => {
    apiMocks.getReceipts.mockResolvedValueOnce(response([receipt()]));
    apiMocks.getReceipts.mockRejectedValueOnce(new Error('relay unavailable'));
    apiMocks.getReceipts.mockResolvedValueOnce(response([receipt()]));

    render(() => <PatrolRecentWorkPanel />);
    await screen.findByText('Confirmed by executing agent');
    document.dispatchEvent(new Event('visibilitychange'));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Verified work is unavailable');
    expect(screen.getByText('Confirmed by executing agent')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument());
  });

  it('ticks verified receipt relative ages live without refetching', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
    vi.setSystemTime(new Date('2026-08-14T07:06:00Z'));
    try {
      apiMocks.getReceipts.mockResolvedValue(
        response([receipt({ verifiedAt: '2026-08-14T07:05:00Z' })]),
      );

      render(() => <PatrolRecentWorkPanel />);
      expect(await screen.findByText('1m ago')).toBeInTheDocument();

      vi.advanceTimersByTime(60_000);
      expect(await screen.findByText('2m ago')).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });
});
