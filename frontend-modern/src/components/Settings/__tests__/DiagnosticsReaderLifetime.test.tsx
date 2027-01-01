import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DiagnosticsPanel } from '../DiagnosticsPanel';
import { DIAGNOSTICS_PANEL_COPY } from '@/utils/diagnosticsPresentation';

const api = vi.hoisted(() => ({ read: vi.fn(), org: 'diagnostics-a' }));
vi.mock('@/utils/apiClient', () => ({ apiFetchJSON: api.read, getOrgID: () => api.org }));
vi.mock('@/utils/toast', () => ({
  showError: () => {
    throw new Error('Diagnostics feedback must stay local');
  },
  showSuccess: () => {
    throw new Error('Diagnostics feedback must stay local');
  },
}));
const data = {
  version: '6.7.0',
  runtime: 'go',
  uptime: 3600,
  nodes: [
    {
      id: 'node-a',
      name: 'private-reader-a',
      host: 'private-a.fixture.test',
      type: 'pve',
      authMethod: 'token',
      connected: true,
    },
  ],
  pbs: [],
  errors: [],
  system: {
    os: 'linux',
    arch: 'amd64',
    goVersion: 'go1.26',
    numCPU: 4,
    numGoroutine: 32,
    memoryMB: 128,
  },
};
const run = () => fireEvent.click(screen.getByRole('button', { name: 'Run Diagnostics' }));

beforeEach(() => {
  api.read.mockReset();
  api.org = 'diagnostics-a';
});
afterEach(cleanup);

describe('Diagnostics reader lifetime', () => {
  it('keeps one safety-linked Run and separates idle, pending, failure and retry', async () => {
    let complete!: (value: unknown) => void;
    api.read
      .mockReturnValueOnce(new Promise((resolve) => (complete = resolve)))
      .mockResolvedValueOnce(data);
    render(() => (
      <Router>
        <Route path="/" component={() => <DiagnosticsPanel canRead={true} />} />
      </Router>
    ));

    const action = screen.getByRole('button', { name: 'Run Diagnostics' });
    expect(action).toHaveAccessibleDescription(
      /backup, freeze\/thaw.*live API and guest-agent requests/,
    );
    expect(screen.getByRole('heading', { name: 'No results yet' })).toBeInTheDocument();
    expect(api.read).not.toHaveBeenCalled();
    fireEvent.click(action);
    expect(screen.getByRole('button', { name: 'Running...' })).toBeDisabled();
    expect(screen.getByRole('status')).toHaveTextContent('Running diagnostics');
    expect(screen.queryByRole('button', { name: 'Run Diagnostics' })).not.toBeInTheDocument();
    expect(screen.queryByText('No results yet')).not.toBeInTheDocument();
    expect(api.read).toHaveBeenCalledOnce();

    // A response without the required errors array is not a successful check.
    complete({ ...data, errors: undefined });
    expect(await screen.findByRole('alert')).toHaveTextContent(DIAGNOSTICS_PANEL_COPY.runError);
    expect(screen.queryByText('No results yet')).not.toBeInTheDocument();
    expect(screen.queryByText('private-reader-a')).not.toBeInTheDocument();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(api.read).toHaveBeenCalledOnce();
    expect(screen.getByRole('button', { name: 'Run Diagnostics' })).toBe(action);
    fireEvent.click(action);
    await screen.findByText('private-reader-a');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent(/^Diagnostics completed$/);
    expect(api.read).toHaveBeenCalledTimes(2);
  });

  it('leads with the returned errors and withdraws them on the next run', async () => {
    const errors = ['PVE connection 2 check failed', 'PBS connection 1 monitor failed'];
    api.read.mockResolvedValueOnce({ ...data, errors }).mockResolvedValueOnce(data);
    render(() => (
      <Router>
        <Route path="/" component={() => <DiagnosticsPanel canRead={true} />} />
      </Router>
    ));
    run();
    await screen.findByText('private-reader-a');
    expect(screen.getByRole('status')).toHaveTextContent('Diagnostics completed with 2 errors');
    const list = screen.getByRole('list', { name: 'Errors Detected' });
    expect(list).toHaveAttribute('tabindex', '0');
    expect(
      list.compareDocumentPosition(screen.getByText('System Runtime')) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    const items = within(list).getAllByRole('listitem');
    expect(items).toHaveLength(errors.length);
    errors.forEach((error, index) => expect(items[index]).toHaveTextContent(error));
    for (const name of ['Full (private)', 'GitHub (review first)']) {
      expect(screen.getByRole('button', { name })).toHaveAccessibleDescription(
        /Nothing is uploaded.*Keep the full file private.*Review even a sanitised file.*without running diagnostics again/,
      );
    }
    run();
    expect(list).not.toBeInTheDocument();
    expect(screen.queryByText(errors[0])).not.toBeInTheDocument();
    await screen.findByText('private-reader-a');
    expect(screen.getByRole('status')).toHaveTextContent(/^Diagnostics completed$/);
    expect(screen.queryByRole('heading', { name: 'Errors Detected' })).not.toBeInTheDocument();
    expect(api.read).toHaveBeenCalledTimes(2);
  });

  it('withdraws stale cards and export controls during a denied refresh with local safe feedback', async () => {
    api.read.mockResolvedValueOnce(data).mockRejectedValueOnce(new Error('private-error-payload'));
    render(() => (
      <Router>
        <Route path="/" component={() => <DiagnosticsPanel canRead={true} />} />
      </Router>
    ));
    expect(api.read).not.toHaveBeenCalled();
    run();
    await screen.findByText('private-reader-a');
    expect(screen.getByRole('status')).toHaveTextContent('Diagnostics completed');
    expect(screen.getByRole('button', { name: 'Full (private)' })).toBeEnabled();
    run();
    await screen.findByRole('alert');
    expect(screen.getByRole('alert')).toHaveTextContent(DIAGNOSTICS_PANEL_COPY.runError);
    expect(screen.queryByText('private-reader-a')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Full (private)' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'GitHub (review first)' })).not.toBeInTheDocument();
    expect(screen.queryByText('private-error-payload')).not.toBeInTheDocument();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(api.read).toHaveBeenCalledTimes(2);
  });

  it('keeps live checks off on reader or permission changes and only recovers after an explicit run', async () => {
    const [reader, setReader] = createSignal('reader-a');
    const [allowed, setAllowed] = createSignal(true);
    api.read.mockResolvedValue(data);
    render(() => (
      <Router>
        <Route
          path="/"
          component={() => <DiagnosticsPanel currentUser={reader()} canRead={allowed()} />}
        />
      </Router>
    ));
    run();
    await screen.findByText('private-reader-a');
    setReader('reader-b');
    await waitFor(() => expect(screen.queryByText('private-reader-a')).not.toBeInTheDocument());
    expect(api.read).toHaveBeenCalledOnce();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    setAllowed(false);
    await screen.findByText(DIAGNOSTICS_PANEL_COPY.accessUnavailable);
    expect(screen.queryByRole('button', { name: 'Run Diagnostics' })).not.toBeInTheDocument();
    setAllowed(true);
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Run Diagnostics' })).toBeEnabled(),
    );
    expect(api.read).toHaveBeenCalledOnce();
    run();
    await screen.findByText('private-reader-a');
    expect(api.read).toHaveBeenCalledTimes(2);
  });

  it('aborts a disposed panel without showing its eventual completion in a new panel', async () => {
    let resolve!: (value: typeof data) => void;
    api.read.mockReturnValue(
      new Promise<typeof data>((done) => {
        resolve = done;
      }),
    );
    const [visible, setVisible] = createSignal(true);
    const { Show } = await import('solid-js');
    render(() => (
      <Router>
        <Route
          path="/"
          component={() => (
            <Show when={visible()}>
              <DiagnosticsPanel canRead={true} />
            </Show>
          )}
        />
      </Router>
    ));
    run();
    const signal = api.read.mock.calls[0][1].signal as AbortSignal;
    setVisible(false);
    await waitFor(() => expect(signal.aborted).toBe(true));
    setVisible(true);
    resolve(data);
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Run Diagnostics' })).toBeEnabled(),
    );
    expect(screen.queryByText('private-reader-a')).not.toBeInTheDocument();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(api.read).toHaveBeenCalledOnce();
  });

  it('gives focus back to Run Diagnostics when the run finishes', async () => {
    let complete!: (value: unknown) => void;
    api.read.mockReturnValueOnce(new Promise((resolve) => (complete = resolve)));
    render(() => (
      <Router>
        <Route path="/" component={() => <DiagnosticsPanel canRead={true} />} />
      </Router>
    ));
    const button = screen.getByRole('button', { name: 'Run Diagnostics' });
    button.focus();
    fireEvent.click(button);
    button.blur();
    complete(data);
    await waitFor(() => expect(button).toHaveFocus());
  });
});
