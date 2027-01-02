import { describe, expect, it } from 'vitest';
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

describe('aiCostPresentation', () => {
  it('exports canonical AI cost presentation copy', () => {
    expect(AI_COST_PANEL_TITLE).toBe('Provider Usage & Spend');
    expect(AI_COST_PANEL_DESCRIPTION).toBe(
      'Token usage and estimated spend across providers backing Patrol and other AI features.',
    );
    expect(AI_COST_ASSISTANT_USE_CASE_LABEL).toBe('Pulse Mobile chat');
    expect(AI_COST_PATROL_USE_CASE_LABEL).toBe('Patrol');
    expect(AI_COST_BUDGET_LABEL).toBe('30-day budget (USD)');
    expect(AI_COST_RESET_HISTORY_LABEL).toBe('Reset usage history');
    expect(AI_COST_EMPTY_STATE).toBe(
      'Provider usage data will appear here once Patrol or other AI activity is recorded.',
    );
    expect(AI_COST_DAILY_USD_EMPTY_STATE).toBe(
      'Daily spend trend will appear here once provider activity is recorded.',
    );
    expect(AI_COST_DAILY_TOKEN_EMPTY_STATE).toBe(
      'Daily token trend will appear here once provider activity is recorded.',
    );
    expect(getAICostLoadingState()).toEqual({
      text: 'Loading provider usage…',
    });
    expect(getAICostRefreshErrorMessage()).toBe('Failed to refresh provider usage summary');
    expect(AI_COST_BUDGET_NO_ESTIMATE).toBe('No cost estimate for the last 30 days');
    expect(getAICostBudgetNote('$4.00')).toBe('$4.00 spent in the last 30 days');
    expect(getAICostBudgetReachedMessage('$12.00', '$10.00')).toBe(
      'AI calls are paused. Estimated spend in the last 30 days ($12.00) has reached your budget ($10.00). To resume now, raise the 30-day Budget on this page.',
    );
    expect(getAICostResetHistoryConfirmationMessage()).toBe(
      'Reset provider usage history? A backup will be created in the Pulse config directory.',
    );
    expect(getAICostResetHistorySuccessMessage('/tmp/backup.json')).toBe(
      'Provider usage history reset (backup: /tmp/backup.json)',
    );
    expect(getAICostResetHistorySuccessMessage()).toBe('Provider usage history reset');
    expect(getAICostResetHistoryErrorMessage()).toBe('Failed to reset provider usage history');
    expect(getAICostExportHistoryErrorMessage()).toBe('Failed to export provider usage history');
    expect(buildAICostExportFilename(30, 'csv', new Date('2026-03-01T12:00:00Z'))).toBe(
      'pulse-provider-usage-2026-03-01-30d.csv',
    );
  });
});
