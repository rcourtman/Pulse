import { Component, Show, createMemo, createSignal, onCleanup, onMount, For } from 'solid-js';
import { Card } from '@/components/shared/Card';
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from '@/components/shared/Table';
import { SectionHeader } from '@/components/shared/SectionHeader';
import { FilterSegmentedControl } from '@/components/shared/FilterToolbar';
import { AIAPI } from '@/api/ai';
import { aiRuntimeSettings, loadAIRuntimeSettings } from '@/stores/aiRuntimeState';
import { eventBus } from '@/stores/events';
import { getOrgID } from '@/utils/apiClient';
import { formatNumber } from '@/utils/format';
import { logger } from '@/utils/logger';
import { notificationStore } from '@/stores/notifications';
import type { AICostSummary } from '@/types/ai';
import { getAIProviderDisplayName } from '@/utils/aiProviderPresentation';
import {
  AI_COST_ASSISTANT_USE_CASE_LABEL,
  AI_COST_BUDGET_LABEL,
  AI_COST_BUDGET_NO_ESTIMATE,
  AI_COST_DAILY_TOKEN_EMPTY_STATE,
  AI_COST_DAILY_USD_EMPTY_STATE,
  AI_COST_EMPTY_STATE,
  AI_COST_PANEL_DESCRIPTION,
  AI_COST_PANEL_TITLE,
  AI_COST_PATROL_USE_CASE_LABEL,
  AI_COST_PROVIDER_TABLE_EMPTY_STATE,
  AI_COST_RESET_HISTORY_LABEL,
  buildAICostExportFilename,
  getAICostBudgetNote,
  getAICostBudgetReachedMessage,
  getAICostExportHistoryErrorMessage,
  getAICostLoadingState,
  getAICostRefreshErrorMessage,
  getAICostResetHistoryConfirmationMessage,
  getAICostResetHistoryErrorMessage,
  getAICostResetHistorySuccessMessage,
} from '@/utils/aiCostPresentation';

const usdFormatter = new Intl.NumberFormat(undefined, {
  style: 'currency',
  currency: 'USD',
  minimumFractionDigits: 2,
  maximumFractionDigits: 2,
});

const OptionalUSD: Component<{ value: number | null }> = (props) => (
  <Show
    when={props.value != null}
    fallback={
      <span class="text-muted" aria-hidden="true">
        —
      </span>
    }
  >
    {usdFormatter.format(props.value ?? 0)}
  </Show>
);

const hasKnownPricing = (data: AICostSummary | null) =>
  data?.provider_models.some((pm) => pm.pricing_known) ?? false;

const knownSpendUSD = (data: AICostSummary | null) =>
  data && hasKnownPricing(data) ? (data.totals.estimated_usd ?? 0) : null;

// The window Pulse checks the budget over, whatever range is on screen.
const BUDGET_DAYS = 30;

const USE_CASE_CARDS = [
  { key: 'chat', label: AI_COST_ASSISTANT_USE_CASE_LABEL },
  { key: 'patrol', label: AI_COST_PATROL_USE_CASE_LABEL },
] as const;

const TinySparkline: Component<{
  values: number[];
  width?: number;
  height?: number;
  stroke?: string;
}> = (props) => {
  const width = () => props.width ?? 160;
  const height = () => props.height ?? 28;
  const pathD = createMemo(() => {
    const values = props.values;
    const w = width();
    const h = height();
    if (!values || values.length === 0) return '';

    const safeMax = Math.max(...values, 0) || 1;
    if (values.length === 1) {
      const y = h - (Math.max(0, values[0]) / safeMax) * h;
      return `M0,${y.toFixed(2)} L${w.toFixed(2)},${y.toFixed(2)}`;
    }

    const xStep = w / (values.length - 1);
    return values
      .map(
        (v, idx) =>
          `${idx === 0 ? 'M' : 'L'}${(idx * xStep).toFixed(2)},${(h - (Math.max(0, v) / safeMax) * h).toFixed(2)}`,
      )
      .join(' ');
  });

  return (
    <svg width={width()} height={height()} viewBox={`0 0 ${width()} ${height()}`} class="block">
      <path
        d={pathD()}
        fill="none"
        stroke={props.stroke ?? '#22c55e'}
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
    </svg>
  );
};

export const AICostDashboard: Component = () => {
  const [days, setDays] = createSignal(30);
  const [loading, setLoading] = createSignal(false);
  const [resetting, setResetting] = createSignal(false);
  const [loadError, setLoadError] = createSignal<string | null>(null);
  const [summary, setSummary] = createSignal<AICostSummary | null>(null);
  const [budgetSummary, setBudgetSummary] = createSignal<AICostSummary | null>(null);
  const [showAllModels, setShowAllModels] = createSignal(false);
  let requestSeq = 0;
  let disposed = false;
  const busy = () => loading() || resetting();

  const anyPricingKnown = createMemo(() => hasKnownPricing(summary()));

  const unpricedProviderModels = createMemo(() =>
    (summary()?.provider_models ?? []).filter(
      (pm) => !pm.pricing_known && (pm.total_tokens ?? 0) > 0,
    ),
  );

  const estimatedTotalUSD = createMemo(() => knownSpendUSD(summary()));

  const useCaseMap = createMemo(() => {
    const map = new Map<string, { tokens: number; usd: number; pricingKnown: boolean }>();
    for (const uc of summary()?.use_cases ?? []) {
      map.set(uc.use_case, {
        tokens: uc.total_tokens,
        usd: uc.estimated_usd ?? 0,
        pricingKnown: uc.pricing_known,
      });
    }
    return map;
  });

  const dailyTotals = createMemo(() => summary()?.daily_totals ?? []);
  const dailyTokenValues = createMemo(() => dailyTotals().map((d) => d.total_tokens));
  const dailyUSDValues = createMemo(() => dailyTotals().map((d) => d.estimated_usd ?? 0));

  // Trend cards average over the effective range so avg/day x days matches the total.
  const avgDailyUSD = createMemo(() => {
    const total = estimatedTotalUSD();
    const effective = summary()?.effective_days;
    return total != null && effective && effective > 0 ? total / effective : null;
  });

  const avgDailyTokens = createMemo(() => {
    const data = summary();
    return data && data.effective_days > 0
      ? Math.round(data.totals.total_tokens / data.effective_days)
      : null;
  });

  // Surface priced spend drivers first, then unpriced models by token volume.
  const sortedProviderModels = createMemo(() => {
    const data = summary();
    if (!data) return [];
    return [...data.provider_models].sort((a, b) => {
      const aPriced = a.pricing_known ? 1 : 0;
      const bPriced = b.pricing_known ? 1 : 0;
      if (aPriced !== bPriced) return bPriced - aPriced;
      return aPriced
        ? (b.estimated_usd ?? 0) - (a.estimated_usd ?? 0)
        : (b.total_tokens ?? 0) - (a.total_tokens ?? 0);
    });
  });

  const VISIBLE_MODEL_ROWS = 10;
  const visibleProviderModels = createMemo(() => {
    const all = sortedProviderModels();
    return showAllModels() || all.length <= VISIBLE_MODEL_ROWS
      ? all
      : all.slice(0, VISIBLE_MODEL_ROWS);
  });

  const formatUSD = (usd: number) => usdFormatter.format(usd);

  const loadSummary = async (rangeDays: number) => {
    const seq = ++requestSeq;
    const expectedOrg = getOrgID() || 'default';
    const isInitialLoad = summary() === null;
    setLoading(true);
    setLoadError(null);
    try {
      const [data, budgetData] = await Promise.all([
        AIAPI.getCostSummary(rangeDays),
        rangeDays === BUDGET_DAYS ? null : AIAPI.getCostSummary(BUDGET_DAYS),
      ]);
      if (disposed || seq !== requestSeq || (getOrgID() || 'default') !== expectedOrg) return;
      setSummary(data);
      setBudgetSummary(budgetData ?? data);
    } catch (err) {
      if (disposed || seq !== requestSeq || (getOrgID() || 'default') !== expectedOrg) return;
      logger.error('[AICostDashboard] Failed to load cost summary:', err);
      if (!isInitialLoad) notificationStore.error(getAICostRefreshErrorMessage());
      setLoadError(err instanceof Error && err.message ? err.message : 'Failed to load usage data');
    } finally {
      if (!disposed && seq === requestSeq) setLoading(false);
    }
  };

  const loadBudgetSettings = async () => {
    try {
      await loadAIRuntimeSettings();
    } catch (err) {
      logger.debug('[AICostDashboard] Failed to load AI settings for budget:', err);
    }
  };

  const unsubscribeOrg = eventBus.on('org_switched', () => {
    ++requestSeq;
    setSummary(null);
    setBudgetSummary(null);
    setLoadError(null);
    setShowAllModels(false);
    void loadSummary(days());
    void loadBudgetSettings();
  });

  onCleanup(() => {
    disposed = true;
    ++requestSeq;
    unsubscribeOrg();
  });

  onMount(() => {
    void loadSummary(days());
    void loadBudgetSettings();
  });

  const parsedBudgetUSD30d = createMemo(() => {
    const n = aiRuntimeSettings()?.cost_budget_usd_30d;
    return typeof n === 'number' && Number.isFinite(n) && n > 0 ? n : null;
  });

  // Match backend enforceBudget, which pauses AI calls once the last 30 days of
  // spend reach the whole budget.
  const budgetSpendUSD = createMemo(() => knownSpendUSD(budgetSummary()));
  const budgetReached = createMemo(() => {
    const budget = parsedBudgetUSD30d();
    const usd = budgetSpendUSD();
    return budget != null && usd != null && usd >= budget;
  });

  const resetHistory = async () => {
    if (busy() || !confirm(getAICostResetHistoryConfirmationMessage())) return;
    const expectedOrg = getOrgID() || 'default';
    setResetting(true);
    try {
      const result = await AIAPI.resetCostHistory();
      if (disposed || (getOrgID() || 'default') !== expectedOrg) return;
      notificationStore.success(getAICostResetHistorySuccessMessage(result.backup_file));
      await loadSummary(days());
    } catch (err) {
      if (disposed || (getOrgID() || 'default') !== expectedOrg) return;
      logger.error('[AICostDashboard] Failed to reset AI cost history:', err);
      notificationStore.error(getAICostResetHistoryErrorMessage());
    } finally {
      if (!disposed) setResetting(false);
    }
  };

  const downloadExport = async (format: 'csv' | 'json') => {
    if (busy()) return;
    const expectedOrg = getOrgID() || 'default';
    try {
      const resp = await AIAPI.exportCostHistory(days(), format);
      if (disposed || (getOrgID() || 'default') !== expectedOrg) return;
      if (!resp.ok) throw new Error(`Export failed (${resp.status})`);
      const blob = await resp.blob();
      if (disposed || (getOrgID() || 'default') !== expectedOrg) return;
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = buildAICostExportFilename(days(), format);
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } catch (err) {
      if (disposed || (getOrgID() || 'default') !== expectedOrg) return;
      logger.error('[AICostDashboard] Failed to export cost history:', err);
      notificationStore.error(getAICostExportHistoryErrorMessage());
    }
  };

  const handleRangeClick = (rangeDays: number) => {
    if (busy() || rangeDays === days()) return;
    setDays(rangeDays);
    void loadSummary(rangeDays);
  };

  const actionButtonClass = () =>
    `min-h-10 sm:min-h-9 px-2.5 py-2 text-sm rounded-sm border border-border hover:bg-surface-hover ${busy() ? 'opacity-60 cursor-not-allowed' : ''}`;

  return (
    <Card padding="none" class="overflow-hidden border border-border" border={false}>
      <div class="bg-blue-50 dark:bg-blue-900/25 px-4 py-4 border-b border-border sm:px-6">
        <div class="flex flex-col gap-3 sm:flex-row sm:items-center">
          <div class="flex min-w-0 items-start gap-3 sm:flex-1 sm:items-center">
            <div class="shrink-0 p-2 bg-blue-100 dark:bg-blue-900/25 rounded-md">
              <svg
                class="w-5 h-5 text-blue-600 dark:text-blue-300"
                fill="none"
                stroke="currentColor"
                viewBox="0 0 24 24"
              >
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  stroke-width="2"
                  d="M12 8c-1.657 0-3 1.343-3 3v1a3 3 0 006 0v-1c0-1.657-1.343-3-3-3zM5 12a7 7 0 0114 0v3a2 2 0 01-2 2H7a2 2 0 01-2-2v-3z"
                />
              </svg>
            </div>
            <SectionHeader
              title={AI_COST_PANEL_TITLE}
              description={AI_COST_PANEL_DESCRIPTION}
              size="sm"
              class="min-w-0 flex-1"
            />
          </div>
          <div class="flex min-w-0 items-center gap-2 sm:shrink-0">
            <Show when={loading()}>
              <div class="shrink-0 text-xs text-muted">Loading…</div>
            </Show>
            <FilterSegmentedControl
              aria-label="Cost range"
              class="w-full justify-between sm:w-auto sm:justify-start"
              value={String(days())}
              disabled={busy()}
              onChange={(value) => handleRangeClick(Number(value))}
              options={[
                { value: '1', label: '1d' },
                { value: '7', label: '7d' },
                { value: '30', label: '30d' },
                { value: '90', label: '90d' },
                { value: '365', label: '1y' },
              ]}
            />
          </div>
        </div>
      </div>

      <div class="p-6 space-y-4">
        <Show when={!summary() && loading()}>
          <div class="text-sm text-muted">{getAICostLoadingState().text}</div>
        </Show>

        <Show when={summary()?.truncated}>
          <div class="text-xs px-3 py-2 rounded-sm border border-blue-200 dark:border-blue-800 bg-blue-50 dark:bg-blue-900/25 text-blue-900 dark:text-blue-100">
            Showing the last {summary()?.effective_days} days due to a {summary()?.retention_days}
            -day retention window.
          </div>
        </Show>

        <Show when={budgetReached()}>
          <div
            role="alert"
            class="text-xs px-3 py-2 rounded-sm border border-red-200 dark:border-red-800 bg-red-50 dark:bg-red-900/25 text-red-900 dark:text-red-100"
          >
            {getAICostBudgetReachedMessage(
              formatUSD(budgetSpendUSD() ?? 0),
              formatUSD(parsedBudgetUSD30d() ?? 0),
            )}
          </div>
        </Show>

        <Show when={loadError() && summary()}>
          <div
            role="alert"
            aria-live="polite"
            class="flex items-center justify-between gap-3 text-xs px-3 py-2 rounded-sm border border-amber-200 dark:border-amber-800 bg-amber-50 dark:bg-amber-900/25 text-amber-900 dark:text-amber-100"
          >
            <div class="truncate">Couldn’t refresh. Showing last loaded data. {loadError()}</div>
            <button
              type="button"
              disabled={busy()}
              onClick={() => void loadSummary(days())}
              class={`shrink-0 px-2 py-1 rounded-sm border border-amber-300 dark:border-amber-700 hover:bg-amber-100 dark:hover:bg-amber-900/25 ${busy() ? 'opacity-60 cursor-not-allowed' : ''}`}
            >
              Retry
            </button>
          </div>
        </Show>

        <Show when={!summary() && !loading() && loadError()}>
          <div role="alert" class="flex items-center justify-between gap-3 text-sm text-muted">
            <span>{loadError()}</span>
            <button
              type="button"
              disabled={busy()}
              onClick={() => {
                void loadSummary(days());
                void loadBudgetSettings();
              }}
              class="shrink-0 px-2.5 py-1 text-xs rounded-sm border border-border text-base-content hover:bg-surface-hover"
            >
              Retry
            </button>
          </div>
        </Show>

        <Show when={!summary() && !loading() && !loadError()}>
          <div class="text-sm text-muted">{AI_COST_EMPTY_STATE}</div>
        </Show>

        <Show when={summary()}>
          {(data) => (
            <>
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div class="p-3 rounded-md bg-surface-alt border border-border">
                  <div class="text-xs text-muted">Estimated spend</div>
                  <div class="text-lg font-semibold text-base-content">
                    <OptionalUSD value={estimatedTotalUSD()} />
                  </div>
                  <div class="text-[11px] text-muted mt-0.5">
                    over {data().effective_days} {data().effective_days === 1 ? 'day' : 'days'}
                  </div>
                </div>
                <div class="p-3 rounded-md bg-surface-alt border border-border">
                  <div class="text-xs text-muted">{AI_COST_BUDGET_LABEL}</div>
                  <div class="text-lg font-semibold text-base-content mt-0.5">
                    <OptionalUSD value={parsedBudgetUSD30d()} />
                  </div>
                  <div class="text-[11px] text-muted mt-0.5">
                    <Show when={parsedBudgetUSD30d() != null} fallback="No budget set">
                      {budgetSpendUSD() == null
                        ? AI_COST_BUDGET_NO_ESTIMATE
                        : getAICostBudgetNote(formatUSD(budgetSpendUSD() ?? 0))}
                    </Show>
                  </div>
                </div>
              </div>

              <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <For each={USE_CASE_CARDS}>
                  {(card) => {
                    const stats = () => useCaseMap().get(card.key);
                    return (
                      <div class="p-3 rounded-md bg-surface-alt border border-border">
                        <div class="text-xs text-muted">{card.label}</div>
                        <div class="text-sm font-semibold text-base-content">
                          {formatNumber(stats()?.tokens ?? 0)} tokens
                        </div>
                        <div class="text-xs text-muted">
                          <Show when={stats()?.pricingKnown} fallback={<span>—</span>}>
                            {formatUSD(stats()?.usd ?? 0)}
                          </Show>
                        </div>
                      </div>
                    );
                  }}
                </For>
              </div>

              <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <For
                  each={[
                    {
                      title: 'Spend trend',
                      avg: () =>
                        anyPricingKnown() && avgDailyUSD() != null
                          ? `${formatUSD(avgDailyUSD() ?? 0)} avg/day`
                          : null,
                      showChart: () => anyPricingKnown() && dailyUSDValues().length >= 2,
                      values: dailyUSDValues,
                      stroke: '#10b981',
                      empty: AI_COST_DAILY_USD_EMPTY_STATE,
                    },
                    {
                      title: 'Token trend',
                      avg: () =>
                        avgDailyTokens() != null
                          ? `${formatNumber(avgDailyTokens() ?? 0)} avg/day`
                          : null,
                      showChart: () => dailyTokenValues().length >= 2,
                      values: dailyTokenValues,
                      stroke: '#3b82f6',
                      empty: AI_COST_DAILY_TOKEN_EMPTY_STATE,
                    },
                  ]}
                >
                  {(trend) => (
                    <div class="p-3 rounded-md bg-surface-alt border border-border">
                      <div class="flex items-center justify-between text-xs text-muted">
                        <div>{trend.title}</div>
                        <div>{trend.avg() ?? '—'}</div>
                      </div>
                      <div class="mt-2">
                        <Show
                          when={trend.showChart()}
                          fallback={<div class="text-xs text-muted">{trend.empty}</div>}
                        >
                          <TinySparkline values={trend.values()} stroke={trend.stroke} />
                        </Show>
                      </div>
                    </div>
                  )}
                </For>
              </div>

              <div class="text-xs text-muted">
                USD is an estimate based on public list prices. It may differ from billing.
                <Show when={unpricedProviderModels().length > 0}>
                  <span
                    class="ml-2"
                    title={`Pricing unknown for:\n${unpricedProviderModels()
                      .map(
                        (pm) =>
                          `${getAIProviderDisplayName(pm.provider) || pm.provider}/${pm.model}`,
                      )
                      .join('\n')}`}
                  >
                    Estimated spend is {anyPricingKnown() ? 'partial' : 'unavailable'} —{' '}
                    {unpricedProviderModels().length}{' '}
                    {unpricedProviderModels().length === 1 ? 'model has' : 'models have'} unknown
                    pricing.
                  </span>
                </Show>
                <Show when={summary()?.pricing_as_of}>
                  <span class="ml-2">Prices as of {summary()?.pricing_as_of}.</span>
                </Show>
              </div>

              <div class="flex flex-col items-stretch gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div class="text-xs text-muted">
                  History retention: {data().retention_days} days
                </div>
                <div class="grid grid-cols-3 gap-2 sm:flex sm:items-center">
                  <For
                    each={[
                      { label: 'Export CSV', onClick: () => void downloadExport('csv') },
                      { label: 'Export JSON', onClick: () => void downloadExport('json') },
                      { label: AI_COST_RESET_HISTORY_LABEL, onClick: () => void resetHistory() },
                    ]}
                  >
                    {(action) => (
                      <button
                        type="button"
                        disabled={busy()}
                        onClick={action.onClick}
                        class={actionButtonClass()}
                      >
                        {action.label}
                      </button>
                    )}
                  </For>
                </div>
              </div>

              <Table class="min-w-0 table-fixed text-sm">
                <TableHeader class="text-xs text-muted uppercase tracking-wide">
                  <TableRow class="border-b border-border">
                    <TableHead class="py-2 pr-2 text-left">Provider</TableHead>
                    <TableHead class="py-2 pr-2 text-left">Model</TableHead>
                    <TableHead class="px-1 py-2 text-right whitespace-nowrap">Est. USD</TableHead>
                    <TableHead class="ai-cost-detail-column px-2 py-2 text-right">Input</TableHead>
                    <TableHead class="ai-cost-detail-column px-2 py-2 text-right">Output</TableHead>
                    <TableHead class="hidden px-2 py-2 text-right sm:table-cell">Total</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <Show when={visibleProviderModels().length === 0}>
                    <TableRow>
                      <TableCell colSpan={6} class="px-3 py-6 text-center text-sm text-muted">
                        <span class="block whitespace-normal">
                          {AI_COST_PROVIDER_TABLE_EMPTY_STATE}
                        </span>
                      </TableCell>
                    </TableRow>
                  </Show>
                  <For each={visibleProviderModels()}>
                    {(pm) => (
                      <TableRow class="border-b border-border-subtle">
                        <TableCell
                          class="truncate py-2 pr-2 font-medium text-base-content"
                          title={getAIProviderDisplayName(pm.provider) || pm.provider}
                        >
                          {getAIProviderDisplayName(pm.provider) || pm.provider}
                        </TableCell>
                        <TableCell
                          class="truncate py-2 pr-2 font-mono text-xs text-base-content"
                          title={pm.model}
                        >
                          {pm.model}
                        </TableCell>
                        <TableCell class="px-1 py-2 text-right text-base-content whitespace-nowrap">
                          <OptionalUSD value={pm.pricing_known ? (pm.estimated_usd ?? 0) : null} />
                        </TableCell>
                        <TableCell class="ai-cost-detail-column px-2 py-2 text-right text-base-content">
                          {formatNumber(
                            pm.input_tokens +
                              (pm.cache_creation_input_tokens ?? 0) +
                              (pm.cache_read_input_tokens ?? 0),
                          )}
                        </TableCell>
                        <TableCell class="ai-cost-detail-column px-2 py-2 text-right text-base-content">
                          {formatNumber(pm.output_tokens)}
                        </TableCell>
                        <TableCell class="hidden px-2 py-2 text-right text-base-content sm:table-cell">
                          {formatNumber(pm.total_tokens)}
                        </TableCell>
                      </TableRow>
                    )}
                  </For>
                </TableBody>
              </Table>
              <Show when={sortedProviderModels().length > VISIBLE_MODEL_ROWS}>
                <button
                  type="button"
                  class="self-start text-xs text-blue-600 dark:text-blue-400 hover:underline"
                  onClick={() => setShowAllModels(!showAllModels())}
                >
                  {showAllModels()
                    ? 'Show less'
                    : `Show all ${sortedProviderModels().length} models`}
                </button>
              </Show>
            </>
          )}
        </Show>
      </div>
    </Card>
  );
};

export default AICostDashboard;
