import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { AICostDashboard } from '../AICostDashboard';
import { resetAIRuntimeState } from '@/stores/aiRuntimeState';
import { eventBus } from '@/stores/events';
import { setOrgID } from '@/utils/apiClient';
import type { AICostSummary, AISettings } from '@/types/ai';

// ---- mock function handles ----
const getCostSummaryMock = vi.fn();
const getSettingsMock = vi.fn();
const resetCostHistoryMock = vi.fn();
const exportCostHistoryMock = vi.fn();
const notificationSuccessMock = vi.fn();
const notificationErrorMock = vi.fn();

// ---- module mocks ----
vi.mock('@/api/ai', () => ({
  AIAPI: {
    getCostSummary: (...args: unknown[]) => getCostSummaryMock(...args),
    getSettings: (...args: unknown[]) => getSettingsMock(...args),
    resetCostHistory: (...args: unknown[]) => resetCostHistoryMock(...args),
    exportCostHistory: (...args: unknown[]) => exportCostHistoryMock(...args),
  },
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    success: (...args: unknown[]) => notificationSuccessMock(...args),
    error: (...args: unknown[]) => notificationErrorMock(...args),
    info: vi.fn(),
    warning: vi.fn(),
  },
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    error: vi.fn(),
    debug: vi.fn(),
    info: vi.fn(),
    warn: vi.fn(),
  },
}));

// ---- fixtures ----

function baseSummary(overrides?: Partial<AICostSummary>): AICostSummary {
  return {
    days: 30,
    retention_days: 365,
    effective_days: 30,
    truncated: false,
    pricing_as_of: '2026-03-01',
    provider_models: [
      {
        provider: 'anthropic',
        model: 'claude-sonnet-4-6',
        input_tokens: 50000,
        output_tokens: 10000,
        total_tokens: 60000,
        estimated_usd: 0.42,
        pricing_known: true,
      },
    ],
    use_cases: [
      {
        use_case: 'chat',
        input_tokens: 30000,
        output_tokens: 6000,
        total_tokens: 36000,
        estimated_usd: 0.25,
        pricing_known: true,
      },
      {
        use_case: 'patrol',
        input_tokens: 20000,
        output_tokens: 4000,
        total_tokens: 24000,
        estimated_usd: 0.17,
        pricing_known: true,
      },
    ],
    targets: [],
    daily_totals: [
      {
        date: '2026-02-28',
        input_tokens: 25000,
        output_tokens: 5000,
        total_tokens: 30000,
        estimated_usd: 0.21,
      },
      {
        date: '2026-03-01',
        input_tokens: 25000,
        output_tokens: 5000,
        total_tokens: 30000,
        estimated_usd: 0.21,
      },
    ],
    totals: {
      provider: '',
      model: '',
      input_tokens: 50000,
      output_tokens: 10000,
      total_tokens: 60000,
      estimated_usd: 0.42,
      pricing_known: true,
    },
    ...overrides,
  };
}

function baseSettings(overrides?: Partial<AISettings>): AISettings {
  return {
    enabled: true,
    provider: 'anthropic',
    model: 'claude-sonnet-4-6',
    configured: true,
    configured_providers: [],
    autonomy_level: 'approval',
    control_level: 'read_only',
    cost_budget_usd_30d: 10,
    ...overrides,
  } as AISettings;
}

// ---- helpers ----

function renderDashboard() {
  return render(() => <AICostDashboard />);
}

// ---- tests ----

describe('AICostDashboard', () => {
  beforeEach(() => {
    resetAIRuntimeState();
    getCostSummaryMock.mockReset();
    getSettingsMock.mockReset();
    resetCostHistoryMock.mockReset();
    exportCostHistoryMock.mockReset();
    notificationSuccessMock.mockReset();
    notificationErrorMock.mockReset();

    getCostSummaryMock.mockResolvedValue(baseSummary());
    getSettingsMock.mockResolvedValue(baseSettings());
  });

  // Save/restore URL methods that may be overwritten in export tests
  let origCreateObjectURL: typeof URL.createObjectURL;
  let origRevokeObjectURL: typeof URL.revokeObjectURL;

  beforeEach(() => {
    origCreateObjectURL = globalThis.URL.createObjectURL;
    origRevokeObjectURL = globalThis.URL.revokeObjectURL;
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    // Restore URL methods that vi.restoreAllMocks() doesn't handle
    globalThis.URL.createObjectURL = origCreateObjectURL;
    globalThis.URL.revokeObjectURL = origRevokeObjectURL;
  });

  // ---- initial load ----

  it('fetches cost summary and settings on mount', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(getCostSummaryMock).toHaveBeenCalledWith(30);
      expect(getSettingsMock).toHaveBeenCalledTimes(1);
    });
  });

  it('shows loading state initially then displays data', async () => {
    renderDashboard();
    // "Loading…" appears during fetch
    expect(screen.getByText('Loading…')).toBeInTheDocument();
    // After data loads, summary appears
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });
  });

  it('renders header with title', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Provider Usage & Spend')).toBeInTheDocument();
    });
  });

  it('gives the full cost range control its own narrow-screen row', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByRole('group', { name: 'Cost range' })).toBeInTheDocument();
    });

    expect(screen.getByRole('group', { name: 'Cost range' })).toHaveClass(
      'w-full',
      'justify-between',
      'sm:w-auto',
    );
  });

  // ---- summary cards ----

  it('displays estimated spend in USD', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });
    // The estimated spend card should contain 0.42 formatted as currency
    // (locale-dependent: may show $0.42 or US$0.42)
    const spendLabel = screen.getByText('Estimated spend');
    const spendCard = spendLabel.closest('.p-3')!;
    expect(spendCard.textContent).toMatch(/0\.42/);
  });

  // ---- use case breakdown ----

  it('displays chat and patrol token breakdowns', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Pulse Mobile chat')).toBeInTheDocument();
    });
    expect(screen.getByText('36,000 tokens')).toBeInTheDocument();
    expect(screen.getByText('Patrol')).toBeInTheDocument();
    expect(screen.getByText('24,000 tokens')).toBeInTheDocument();
  });

  // ---- provider/model table ----

  it('renders provider/model table with correct data', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Anthropic')).toBeInTheDocument();
    });
    expect(screen.getByText('claude-sonnet-4-6')).toBeInTheDocument();
    expect(screen.getByText('50,000')).toBeInTheDocument(); // input tokens
    expect(screen.getByText('10,000')).toBeInTheDocument(); // output tokens
  });

  it('shows every prompt token as input so input and output add up to the total', async () => {
    const summary = baseSummary();
    getCostSummaryMock.mockResolvedValue({
      ...summary,
      provider_models: [
        {
          ...summary.provider_models[0],
          input_tokens: 8000,
          cache_creation_input_tokens: 1000,
          cache_read_input_tokens: 31000,
          output_tokens: 500,
          total_tokens: 40500,
        },
      ],
    });
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('40,000')).toBeInTheDocument();
    });
    expect(screen.getByText('40,500')).toBeInTheDocument();
  });

  it('prioritizes identity and spend before token detail in narrow containers', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Anthropic')).toBeInTheDocument();
    });

    const providerHeader = screen.getByRole('columnheader', { name: 'Provider' });
    const inputHeader = screen.getByRole('columnheader', { name: 'Input' });
    const outputHeader = screen.getByRole('columnheader', { name: 'Output' });
    const totalHeader = screen.getByRole('columnheader', { name: 'Total' });

    expect(providerHeader.closest('table')).toHaveClass('min-w-0', 'table-fixed');
    expect(inputHeader).toHaveClass('ai-cost-detail-column');
    expect(outputHeader).toHaveClass('ai-cost-detail-column');
    expect(totalHeader).toHaveClass('hidden', 'sm:table-cell');
  });

  it('explains an empty provider usage table within the table boundary', async () => {
    getCostSummaryMock.mockResolvedValue(baseSummary({ provider_models: [] }));
    renderDashboard();

    const emptyState = await screen.findByText('No provider usage recorded for this range.');

    expect(emptyState.closest('table')).toBeInTheDocument();
    expect(emptyState).toHaveClass('block', 'whitespace-normal');
    expect(emptyState.closest('td')).toHaveAttribute('colspan', '6');
  });

  // ---- range buttons ----

  it('switches range to 7 days when clicking 7d button', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(getCostSummaryMock).toHaveBeenCalledWith(30);
      expect(screen.getByText('over 30 days')).toBeInTheDocument();
    });

    getCostSummaryMock.mockClear();
    const button7d = screen.getByText('7d');
    fireEvent.click(button7d);

    await waitFor(() => {
      expect(getCostSummaryMock).toHaveBeenCalledWith(7);
    });
  });

  it('does not refetch when clicking the already-selected range', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(getCostSummaryMock).toHaveBeenCalledWith(30);
    });

    getCostSummaryMock.mockClear();
    const button30d = screen.getByText('30d');
    fireEvent.click(button30d);

    // Should not have been called again — same range
    expect(getCostSummaryMock).not.toHaveBeenCalled();
  });

  it('renders all range buttons', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });
    expect(screen.getByText('1d')).toBeInTheDocument();
    expect(screen.getByText('7d')).toBeInTheDocument();
    expect(screen.getByText('30d')).toBeInTheDocument();
    expect(screen.getByText('90d')).toBeInTheDocument();
    expect(screen.getByText('1y')).toBeInTheDocument();
  });

  // ---- budget ----

  it('displays budget info from AI settings', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('30-day budget (USD)')).toBeInTheDocument();
    });
    // Budget is $10/30d — should show 10.00 formatted as currency
    const budgetCard = screen.getByText('30-day budget (USD)').closest('.p-3')!;
    expect(budgetCard.textContent).toMatch(/10\.00/);
  });

  it('reloads shared runtime settings after the runtime store resets', async () => {
    getSettingsMock
      .mockResolvedValueOnce(baseSettings({ cost_budget_usd_30d: 10 }))
      .mockResolvedValueOnce(baseSettings({ cost_budget_usd_30d: 25 }));

    const firstMount = renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('30-day budget (USD)')).toBeInTheDocument();
    });
    let budgetCard = screen.getByText('30-day budget (USD)').closest('.p-3')!;
    expect(budgetCard.textContent).toMatch(/10\.00/);

    firstMount.unmount();
    resetAIRuntimeState();

    renderDashboard();
    await waitFor(() => {
      expect(getSettingsMock).toHaveBeenCalledTimes(2);
      expect(screen.getByText('30-day budget (USD)')).toBeInTheDocument();
    });
    budgetCard = screen.getByText('30-day budget (USD)').closest('.p-3')!;
    expect(budgetCard.textContent).toMatch(/25\.00/);
  });

  it('shows over-budget warning when spend exceeds budget', async () => {
    getCostSummaryMock.mockResolvedValue(
      baseSummary({
        totals: {
          provider: '',
          model: '',
          input_tokens: 50000,
          output_tokens: 10000,
          total_tokens: 60000,
          estimated_usd: 15,
          pricing_known: true,
        },
      }),
    );
    // Budget is $10/30d, spend is $15
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent(
        /AI calls are paused.*15\.00.*has reached your budget.*10\.00.*raise the 30-day Budget/,
      );
    });
  });

  it('does not show over-budget warning when within budget', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });
    expect(screen.queryByText(/AI calls are paused/)).not.toBeInTheDocument();
  });

  it('does not show over-budget when no budget is configured', async () => {
    getSettingsMock.mockResolvedValue(baseSettings({ cost_budget_usd_30d: undefined }));
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });
    expect(screen.queryByText(/AI calls are paused/)).not.toBeInTheDocument();
  });

  // ---- truncation ----

  it('shows truncation notice when data is truncated', async () => {
    getCostSummaryMock.mockResolvedValue(
      baseSummary({ truncated: true, effective_days: 90, retention_days: 365 }),
    );
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText(/Showing the last/)).toBeInTheDocument();
    });
    // Verify the truncation banner contains the retention days
    expect(screen.getByText(/Showing the last/).textContent).toContain('365');
  });

  // ---- pricing disclaimer ----

  it('shows pricing disclaimer', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(
        screen.getByText(/USD is an estimate based on public list prices/),
      ).toBeInTheDocument();
    });
  });

  it('shows pricing_as_of date', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText(/Prices as of 2026-03-01/)).toBeInTheDocument();
    });
  });

  it('lists unpriced provider/models when present', async () => {
    getCostSummaryMock.mockResolvedValue(
      baseSummary({
        provider_models: [
          {
            provider: 'anthropic',
            model: 'claude-sonnet-4-6',
            input_tokens: 50000,
            output_tokens: 10000,
            total_tokens: 60000,
            estimated_usd: 0.42,
            pricing_known: true,
          },
          {
            provider: 'ollama',
            model: 'llama3',
            input_tokens: 5000,
            output_tokens: 1000,
            total_tokens: 6000,
            pricing_known: false,
          },
        ],
      }),
    );
    renderDashboard();
    const note = await screen.findByText(/unknown pricing/);
    expect(note.textContent).toMatch(/partial/);
    // The full unpriced-model list is carried in a hover tooltip so the
    // visible flow stays concise.
    expect(note.getAttribute('title')).toContain('Ollama/llama3');
  });

  // ---- error states ----

  it('shows error message on initial load failure', async () => {
    getCostSummaryMock.mockRejectedValue(new Error('Network error'));
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Network error')).toBeInTheDocument();
    });
    // Should NOT show notification on initial load failure
    expect(notificationErrorMock).not.toHaveBeenCalled();
  });

  it('shows fallback error message for non-Error thrown values', async () => {
    getCostSummaryMock.mockRejectedValue('some string');
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Failed to load usage data')).toBeInTheDocument();
    });
  });

  it('shows stale data banner with retry on refresh failure', async () => {
    // First load succeeds
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });

    // Second load fails (refresh)
    getCostSummaryMock.mockRejectedValue(new Error('Timeout'));
    const button7d = screen.getByText('7d');
    fireEvent.click(button7d);

    await waitFor(() => {
      expect(screen.getByText(/Couldn.t refresh/)).toBeInTheDocument();
    });
    // Should show notification for refresh failure
    expect(notificationErrorMock).toHaveBeenCalledWith('Failed to refresh provider usage summary');
    // Retry button is present
    expect(screen.getByText('Retry')).toBeInTheDocument();
  });

  it('shows loading state then transitions to data after resolve', async () => {
    let resolvePromise: (v: AICostSummary) => void;
    getCostSummaryMock.mockReturnValue(
      new Promise<AICostSummary>((resolve) => {
        resolvePromise = resolve;
      }),
    );
    renderDashboard();

    // While loading, we see the shared usage-loading copy.
    expect(screen.getByText('Loading provider usage…')).toBeInTheDocument();
    // The empty state should not appear while loading.
    expect(
      screen.queryByText(
        'Provider usage data will appear here once Pulse Assistant or Patrol activity is recorded.',
      ),
    ).not.toBeInTheDocument();

    // Now resolve — data appears
    resolvePromise!(baseSummary());
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });
  });

  // ---- reset history ----

  it('calls resetCostHistory and shows success notification with backup file', async () => {
    // Mock window.confirm to return true
    vi.spyOn(globalThis, 'confirm').mockReturnValue(true);
    resetCostHistoryMock.mockResolvedValue({ ok: true, backup_file: '/data/backup.json' });

    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Reset usage history'));

    await waitFor(() => {
      expect(resetCostHistoryMock).toHaveBeenCalled();
    });
    await waitFor(() => {
      expect(notificationSuccessMock).toHaveBeenCalledWith(
        expect.stringContaining('backup: /data/backup.json'),
      );
    });
  });

  it('calls resetCostHistory and shows success notification without backup file', async () => {
    vi.spyOn(globalThis, 'confirm').mockReturnValue(true);
    resetCostHistoryMock.mockResolvedValue({ ok: true });

    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Reset usage history'));

    await waitFor(() => {
      expect(notificationSuccessMock).toHaveBeenCalledWith('Provider usage history reset');
    });
  });

  it('does not call resetCostHistory when user cancels confirm', async () => {
    vi.spyOn(globalThis, 'confirm').mockReturnValue(false);

    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Reset usage history'));

    expect(resetCostHistoryMock).not.toHaveBeenCalled();
  });

  it('shows error notification when reset fails', async () => {
    vi.spyOn(globalThis, 'confirm').mockReturnValue(true);
    resetCostHistoryMock.mockRejectedValue(new Error('Server error'));

    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Reset usage history'));

    await waitFor(() => {
      expect(notificationErrorMock).toHaveBeenCalledWith('Failed to reset provider usage history');
    });
  });

  // ---- export ----

  it('exports CSV by calling API with correct params', async () => {
    const mockBlob = new Blob(['csv,data'], { type: 'text/csv' });
    exportCostHistoryMock.mockResolvedValue({
      ok: true,
      blob: () => Promise.resolve(mockBlob),
    });

    // Mock URL methods and anchor to prevent jsdom navigation errors
    globalThis.URL.createObjectURL = vi.fn().mockReturnValue('blob:test');
    globalThis.URL.revokeObjectURL = vi.fn();
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});

    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Export CSV'));

    await waitFor(() => {
      expect(exportCostHistoryMock).toHaveBeenCalledWith(30, 'csv');
    });
    // Wait for the full download flow: blob -> createObjectURL -> revokeObjectURL
    await waitFor(() => {
      expect(globalThis.URL.revokeObjectURL).toHaveBeenCalled();
    });
  });

  it('exports JSON by calling API with correct params', async () => {
    const mockBlob = new Blob(['{}'], { type: 'application/json' });
    exportCostHistoryMock.mockResolvedValue({
      ok: true,
      blob: () => Promise.resolve(mockBlob),
    });

    globalThis.URL.createObjectURL = vi.fn().mockReturnValue('blob:test');
    globalThis.URL.revokeObjectURL = vi.fn();
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});

    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Export JSON'));

    await waitFor(() => {
      expect(exportCostHistoryMock).toHaveBeenCalledWith(30, 'json');
    });
    // Wait for the full download flow
    await waitFor(() => {
      expect(globalThis.URL.revokeObjectURL).toHaveBeenCalled();
    });
  });

  it('shows error notification when export fails with bad status', async () => {
    exportCostHistoryMock.mockResolvedValue({
      ok: false,
      status: 500,
    });

    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Export CSV'));

    await waitFor(() => {
      expect(notificationErrorMock).toHaveBeenCalledWith('Failed to export provider usage history');
    });
  });

  it('shows error notification when export throws', async () => {
    exportCostHistoryMock.mockRejectedValue(new Error('Network'));

    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Export JSON'));

    await waitFor(() => {
      expect(notificationErrorMock).toHaveBeenCalledWith('Failed to export provider usage history');
    });
  });

  // ---- no pricing known ----

  it('shows em-dash for estimated spend when no pricing is known', async () => {
    getCostSummaryMock.mockResolvedValue(
      baseSummary({
        provider_models: [
          {
            provider: 'ollama',
            model: 'llama3',
            input_tokens: 5000,
            output_tokens: 1000,
            total_tokens: 6000,
            pricing_known: false,
          },
        ],
        totals: {
          provider: '',
          model: '',
          input_tokens: 5000,
          output_tokens: 1000,
          total_tokens: 6000,
          pricing_known: false,
        },
      }),
    );
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Estimated spend')).toBeInTheDocument();
    });
    // Estimated spend card should show "—"
    const spendCard = screen.getByText('Estimated spend').closest('.p-3')!;
    expect(spendCard.textContent).toContain('—');
  });

  // ---- sparkline rendering ----

  it('shows daily trend sparklines when multiple daily totals exist', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Spend trend')).toBeInTheDocument();
      expect(screen.getByText('Token trend')).toBeInTheDocument();
    });
    // With 2 daily totals, sparklines should render (SVGs present)
    const svgs = document.querySelectorAll('svg');
    expect(svgs.length).toBeGreaterThanOrEqual(2);
  });

  it('labels the spend trend with a range average that reconciles with the total', async () => {
    // fixture: $0.42 total over effective_days=30 → ~$0.01/day. The avg must
    // be total / range days (not an average over active days only), so it no
    // longer contradicts the headline spend.
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('Spend trend')).toBeInTheDocument();
    });
    const spendCard = screen.getByText('Spend trend').closest('.p-3')!;
    expect(spendCard.textContent).toMatch(/avg\/day/);
    expect(spendCard.textContent).toMatch(/0\.01/);
  });

  it('shows the shared daily token empty state when less than 2 daily totals', async () => {
    getCostSummaryMock.mockResolvedValue(baseSummary({ daily_totals: [] }));
    renderDashboard();
    await waitFor(() => {
      expect(
        screen.getByText('Daily token trend will appear here once provider activity is recorded.'),
      ).toBeInTheDocument();
    });
  });

  // ---- retention ----

  it('shows retention days', async () => {
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText(/History retention: 365 days/)).toBeInTheDocument();
    });
  });

  // ---- budget window ----

  const spendOver = (days: number, usd: number) => {
    const base = baseSummary();
    return baseSummary({
      days,
      effective_days: days,
      totals: { ...base.totals, estimated_usd: usd },
    });
  };
  const spendByRange = (usd: Record<number, number>) =>
    getCostSummaryMock.mockImplementation(async (days: number) => spendOver(days, usd[days]));
  const budgetCardText = () => screen.getByText('30-day budget (USD)').closest('.p-3')!.textContent;

  it('does not warn about one busy day while the 30-day budget has room', async () => {
    // $2 in a day is six times a day's share of $10, but nothing is paused.
    spendByRange({ 30: 4, 1: 2 });
    renderDashboard();
    expect(await screen.findByText('over 30 days')).toBeInTheDocument();
    fireEvent.click(screen.getByText('1d'));
    expect(await screen.findByText('over 1 day')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(budgetCardText()).toMatch(/10\.00.*4\.00 spent in the last 30 days/);
  });

  it('keeps the warning on a quiet week once the 30-day budget is used up', async () => {
    spendByRange({ 30: 12, 7: 0.5 });
    renderDashboard();
    expect(await screen.findByRole('alert')).toBeInTheDocument();
    fireEvent.click(screen.getByText('7d'));
    expect(await screen.findByText('over 7 days')).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent(/AI calls are paused.*12\.00.*10\.00/);
  });

  it('does not warn about a year of spend that is within budget for 30 days', async () => {
    spendByRange({ 30: 4, 365: 200 });
    renderDashboard();
    expect(await screen.findByText('over 30 days')).toBeInTheDocument();
    fireEvent.click(screen.getByText('1y'));
    expect(await screen.findByText('over 365 days')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('keeps the last 30-day reading when a new range fails', async () => {
    renderDashboard();
    await waitFor(() => expect(budgetCardText()).toMatch(/0\.42 spent in the last 30 days/));
    getCostSummaryMock.mockRejectedValue(new Error('offline'));
    fireEvent.click(screen.getByText('1d'));
    expect(await screen.findByText(/Showing last loaded data/)).toBeInTheDocument();
    expect(budgetCardText()).toMatch(/0\.42 spent in the last 30 days/);
    expect(screen.queryByText(/AI calls are paused/)).not.toBeInTheDocument();
    expect(screen.getByText('over 30 days')).toBeInTheDocument();
  });

  it('does not claim a 30-day spend when no model has a known price', async () => {
    const base = baseSummary();
    getCostSummaryMock.mockResolvedValue(
      baseSummary({
        provider_models: base.provider_models.map((pm) => ({ ...pm, pricing_known: false })),
      }),
    );
    renderDashboard();
    await waitFor(() =>
      expect(budgetCardText()).toContain('No cost estimate for the last 30 days'),
    );
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('says one day, not one days', async () => {
    getCostSummaryMock.mockResolvedValue(baseSummary({ days: 1, effective_days: 1 }));
    renderDashboard();
    expect(await screen.findByText('over 1 day')).toBeInTheDocument();
  });

  // ---- budget with zero/negative/NaN values ----

  it('handles zero budget gracefully (no budget shown)', async () => {
    getSettingsMock.mockResolvedValue(baseSettings({ cost_budget_usd_30d: 0 }));
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('30-day budget (USD)')).toBeInTheDocument();
    });
    // parsedBudgetUSD30d should return null for 0, so budget shows "—"
    const budgetCard = screen.getByText('30-day budget (USD)').closest('.p-3')!;
    expect(budgetCard.textContent).toContain('—');
  });

  it('handles negative budget gracefully (no budget shown)', async () => {
    getSettingsMock.mockResolvedValue(baseSettings({ cost_budget_usd_30d: -5 }));
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('30-day budget (USD)')).toBeInTheDocument();
    });
    const budgetCard = screen.getByText('30-day budget (USD)').closest('.p-3')!;
    expect(budgetCard.textContent).toContain('—');
  });

  // ---- settings load failure ----

  it('handles settings load failure gracefully (no budget shown)', async () => {
    getSettingsMock.mockRejectedValue(new Error('Auth error'));
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByText('30-day budget (USD)')).toBeInTheDocument();
    });
    const budgetCard = screen.getByText('30-day budget (USD)').closest('.p-3')!;
    expect(budgetCard.textContent).toContain('—');
  });

  it('warns when estimated spend has exactly reached the budget', async () => {
    getCostSummaryMock.mockResolvedValue(
      baseSummary({
        totals: {
          provider: '',
          model: '',
          input_tokens: 500000,
          output_tokens: 100000,
          total_tokens: 600000,
          estimated_usd: 10,
          pricing_known: true,
        },
      }),
    );
    renderDashboard();
    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent(
        /Estimated spend.*10\.00.*has reached your budget.*10\.00/,
      );
    });
  });

  it('uses singular grammar and unavailable wording when all models lack pricing', async () => {
    getCostSummaryMock.mockResolvedValue(
      baseSummary({
        provider_models: [
          {
            provider: 'gemini',
            model: 'gemini-custom',
            input_tokens: 50000,
            output_tokens: 10000,
            total_tokens: 60000,
            pricing_known: false,
          },
        ],
        totals: {
          provider: '',
          model: '',
          input_tokens: 50000,
          output_tokens: 10000,
          total_tokens: 60000,
          pricing_known: false,
        },
      }),
    );
    renderDashboard();
    const note = await screen.findByText(
      /Estimated spend is unavailable — 1 model has unknown pricing\./,
    );
    expect(note.getAttribute('title')).toContain('Gemini/gemini-custom');
  });

  it('offers Retry on initial load failure and recovers', async () => {
    getCostSummaryMock
      .mockRejectedValueOnce(new Error('Network error'))
      .mockResolvedValueOnce(baseSummary());
    renderDashboard();
    expect(await screen.findByText('Network error')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText('Estimated spend')).toBeInTheDocument();
  });

  it('prevents duplicate concurrent history resets while a reset is in flight', async () => {
    vi.spyOn(globalThis, 'confirm').mockReturnValue(true);
    let resolveReset: (v: { ok: boolean }) => void;
    resetCostHistoryMock.mockReturnValue(
      new Promise<{ ok: boolean }>((resolve) => {
        resolveReset = resolve;
      }),
    );
    renderDashboard();
    await waitFor(() => expect(screen.getByText('Estimated spend')).toBeInTheDocument());

    const resetButton = screen.getByRole('button', { name: 'Reset usage history' });
    fireEvent.click(resetButton);
    fireEvent.click(resetButton);
    expect(resetCostHistoryMock).toHaveBeenCalledTimes(1);
    expect(resetButton).toBeDisabled();

    resolveReset!({ ok: true });
    await waitFor(() => expect(notificationSuccessMock).toHaveBeenCalledTimes(1));
  });

  it('clears stale spend and reloads summary and budget on org switch', async () => {
    setOrgID('org-a');
    getCostSummaryMock.mockResolvedValueOnce(
      baseSummary({
        provider_models: [
          {
            provider: 'anthropic',
            model: 'org-a-model',
            input_tokens: 1000,
            output_tokens: 500,
            total_tokens: 1500,
            estimated_usd: 1.25,
            pricing_known: true,
          },
        ],
        totals: {
          provider: '',
          model: '',
          input_tokens: 1000,
          output_tokens: 500,
          total_tokens: 1500,
          estimated_usd: 1.25,
          pricing_known: true,
        },
      }),
    );
    getSettingsMock.mockResolvedValueOnce(baseSettings({ cost_budget_usd_30d: 10 }));

    renderDashboard();
    expect(await screen.findByText('org-a-model')).toBeInTheDocument();

    getCostSummaryMock.mockResolvedValueOnce(
      baseSummary({
        provider_models: [
          {
            provider: 'gemini',
            model: 'org-b-model',
            input_tokens: 2000,
            output_tokens: 1000,
            total_tokens: 3000,
            estimated_usd: 2.5,
            pricing_known: true,
          },
        ],
        totals: {
          provider: '',
          model: '',
          input_tokens: 2000,
          output_tokens: 1000,
          total_tokens: 3000,
          estimated_usd: 2.5,
          pricing_known: true,
        },
      }),
    );
    getSettingsMock.mockResolvedValueOnce(baseSettings({ cost_budget_usd_30d: 40 }));

    setOrgID('org-b');
    eventBus.emit('org_switched', 'org-b');

    expect(await screen.findByText('org-b-model')).toBeInTheDocument();
    expect(screen.queryByText('org-a-model')).not.toBeInTheDocument();
    const budgetCard = screen.getByText('30-day budget (USD)').closest('.p-3')!;
    expect(budgetCard.textContent).toMatch(/40\.00/);
    setOrgID('default');
  });
});
