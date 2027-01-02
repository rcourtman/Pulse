import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DiagnosticsPanel } from '../DiagnosticsPanel';
import { SystemLogsPanel } from '../SystemLogsPanel';

let mockLogs: string[] = [];

vi.mock('../useSystemLogsPanelState', () => ({
  useSystemLogsPanelState: () => ({
    logs: () => mockLogs,
    level: () => 'info',
    isPaused: () => false,
    connectionState: () => 'streaming',
    isLoading: () => false,
    canUseControls: () => true,
    changingLevel: () => false,
    canReconnect: () => false,
    reconnect: vi.fn(),
    error: () => '',
    notice: () => '',
    maxLogs: 1000,
    clearLogs: vi.fn(),
    togglePaused: vi.fn(),
    handleDownload: vi.fn(),
    handleLevelChange: vi.fn(),
    setLogContainer: vi.fn(),
  }),
}));

vi.mock('../useDiagnosticsPanelState', () => ({
  useDiagnosticsPanelState: () => ({
    diagnosticsData: () => null,
    error: () => '',
    exportDiagnostics: vi.fn(),
    exportLoading: () => false,
    loading: () => false,
    notice: () => '',
    runDiagnostics: vi.fn(),
  }),
}));

afterEach(() => {
  mockLogs = [];
  cleanup();
});

describe('SystemLogsPanel architecture', () => {
  it('keeps support-page controls touch-sized on phones', () => {
    render(() => <DiagnosticsPanel />);
    const [runDiagnostics] = screen.getAllByRole('button', { name: /Run diagnostics/i });
    expect(runDiagnostics).toHaveClass('min-h-11', 'sm:min-h-9', 'min-w-11', 'sm:min-w-10');
    cleanup();

    render(() => <SystemLogsPanel />);
    expect(screen.getByRole('combobox', { name: 'Server Log Level:' })).toHaveClass(
      'form-select',
      'min-h-11',
      'sm:min-h-9',
    );
    expect(screen.getByRole('button', { name: 'Pause Stream' })).toHaveClass(
      'min-h-11',
      'sm:min-h-9',
      'min-w-11',
      'sm:min-w-9',
    );
    expect(screen.getByRole('button', { name: 'Clear Log Output' })).toHaveClass(
      'min-h-11',
      'sm:min-h-9',
      'min-w-11',
      'sm:min-w-9',
    );
  });

  it('keeps new log lines immediately readable', () => {
    mockLogs = ['2026-11-23T19:00:00Z INFO scheduler started'];
    const { container } = render(() => <SystemLogsPanel />);
    expect(container.querySelectorAll('.animate-enter')).toHaveLength(0);
  });

  it('preserves accessible scope and privacy descriptions on the composed controls', () => {
    render(() => <SystemLogsPanel />);

    expect(screen.getByRole('combobox', { name: 'Server Log Level:' })).toHaveAccessibleDescription(
      /private guest names and paths.*whole Pulse server/,
    );
    for (const name of ['Pause Stream', 'Clear Log Output']) {
      const control = screen.getByRole('button', { name });
      expect(control).toHaveAttribute('type', 'button');
      expect(control).toHaveAccessibleDescription(/not a backup safety pause/);
    }
    const download = screen.getByRole('button', { name: 'Support Bundle' });
    expect(download).toHaveAttribute('type', 'button');
    expect(download).toHaveAccessibleDescription(/Keep the archive private.*redacted excerpts/);
  });

  it('uses explicit dark-surface border and hover contrast inside the terminal and styles Diagnostics link', () => {
    mockLogs = ['2026-11-23T19:00:00Z INFO scheduler started'];
    render(() => <SystemLogsPanel />);
    const logRow = screen.getByText(/scheduler started/).closest('div');
    expect(logRow).toHaveClass('border-slate-800/80', 'hover:bg-slate-900/70');
    expect(logRow).not.toHaveClass('border-border-subtle');
    cleanup();

    render(() => <DiagnosticsPanel />);
    const helpLink = screen.getByRole('link', { name: 'Safe diagnostics and sharing' });
    expect(helpLink).toHaveClass('text-blue-600', 'dark:text-blue-400', 'hover:underline');
    expect(helpLink).not.toHaveClass('text-link');
  });

  it('filters streamed log lines client-side and allows clearing the filter', () => {
    mockLogs = [
      '2026-11-23T19:00:00Z INFO scheduler started',
      '2026-11-23T19:00:01Z WARN pve-01 poll retry',
      '2026-11-23T19:00:02Z ERROR timeout reaching pbs-02',
    ];
    render(() => <SystemLogsPanel />);

    const input = screen.getByPlaceholderText('Filter log lines...');
    fireEvent.input(input, { target: { value: 'pbs-02' } });

    expect(screen.getByText(/timeout reaching pbs-02/)).toBeInTheDocument();
    expect(screen.queryByText(/scheduler started/)).not.toBeInTheDocument();
    expect(screen.getByText('Showing 1 of 3 lines')).toBeInTheDocument();

    fireEvent.input(input, { target: { value: 'no-such-line' } });
    expect(screen.getByText(/No log lines match/)).toBeInTheDocument();

    fireEvent.click(screen.getAllByRole('button', { name: 'Clear filter' })[0]);
    expect(screen.getByText(/scheduler started/)).toBeInTheDocument();
    expect(screen.getByText(/timeout reaching pbs-02/)).toBeInTheDocument();
  });

  it('announces filter results, but not every new log line, and keeps focus after clearing', () => {
    vi.useFakeTimers();
    try {
      mockLogs = ['INFO scheduler started', 'ERROR timeout reaching pbs-02'];
      render(() => <SystemLogsPanel />);
      const statuses = () => screen.getAllByRole('status').map((status) => status.textContent);
      const input = screen.getByPlaceholderText('Filter log lines...');
      fireEvent.input(input, { target: { value: 'pbs-02' } });
      expect(statuses()).not.toContain('1 matching line');
      vi.advanceTimersByTime(600);
      expect(statuses()).toContain('1 matching line');
      expect(screen.getByText('Showing 1 of 2 lines').closest('[role="status"]')).toBeNull();

      const clear = screen.getAllByRole('button', { name: 'Clear filter' })[0];
      clear.focus();
      fireEvent.click(clear);
      expect(input).toHaveFocus();
    } finally {
      vi.useRealTimers();
    }
  });
});
