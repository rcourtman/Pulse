import { describe, expect, it } from 'vitest';
import {
  ALERT_ADMINISTRATION_CLEAR_HISTORY_CANCEL_LABEL,
  ALERT_ADMINISTRATION_CLEAR_HISTORY_CLEARING_LABEL,
  ALERT_ADMINISTRATION_CLEAR_HISTORY_CONFIRM_LABEL,
  ALERT_ADMINISTRATION_CLEAR_HISTORY_ERROR,
  ALERT_ADMINISTRATION_CLEAR_HISTORY_LABEL,
  ALERT_ADMINISTRATION_CLEAR_HISTORY_WARNING,
  getAlertAdministrationClearHistoryCancelLabel,
  getAlertAdministrationClearHistoryConfirmLabel,
  getAlertAdministrationClearHistoryError,
  getAlertAdministrationClearHistoryLabel,
  getAlertAdministrationClearHistoryWarning,
} from '@/utils/alertAdministrationPresentation';

describe('alertAdministrationPresentation', () => {
  it('returns canonical alert administration copy', () => {
    expect(ALERT_ADMINISTRATION_CLEAR_HISTORY_LABEL).toBe('Clear All History');
    expect(ALERT_ADMINISTRATION_CLEAR_HISTORY_ERROR).toBe(
      'Error clearing alert history: Please check your connection and try again.',
    );
    expect(getAlertAdministrationClearHistoryLabel()).toBe('Clear All History');
    expect(getAlertAdministrationClearHistoryError()).toBe(
      'Error clearing alert history: Please check your connection and try again.',
    );
    expect(ALERT_ADMINISTRATION_CLEAR_HISTORY_CONFIRM_LABEL).toBe('Confirm Clear All History');
    expect(ALERT_ADMINISTRATION_CLEAR_HISTORY_CLEARING_LABEL).toBe('Clearing...');
    expect(ALERT_ADMINISTRATION_CLEAR_HISTORY_CANCEL_LABEL).toBe('Cancel');
    expect(ALERT_ADMINISTRATION_CLEAR_HISTORY_WARNING).toContain('permanently deletes');
    expect(getAlertAdministrationClearHistoryConfirmLabel(false)).toBe('Confirm Clear All History');
    expect(getAlertAdministrationClearHistoryConfirmLabel(true)).toBe('Clearing...');
    expect(getAlertAdministrationClearHistoryCancelLabel()).toBe('Cancel');
    expect(getAlertAdministrationClearHistoryWarning()).toBe(
      ALERT_ADMINISTRATION_CLEAR_HISTORY_WARNING,
    );
  });
});
