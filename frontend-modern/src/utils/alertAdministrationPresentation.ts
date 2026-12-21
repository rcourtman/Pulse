export const ALERT_ADMINISTRATION_SECTION_TITLE = 'Administrative Actions';
export const ALERT_ADMINISTRATION_SECTION_DESCRIPTION =
  'Permanently clear all alert history. Use with caution - this action cannot be undone.';
export const ALERT_ADMINISTRATION_CLEAR_HISTORY_LABEL = 'Clear All History';
export const ALERT_ADMINISTRATION_CLEAR_HISTORY_CONFIRM_LABEL = 'Confirm Clear All History';
export const ALERT_ADMINISTRATION_CLEAR_HISTORY_CLEARING_LABEL = 'Clearing...';
export const ALERT_ADMINISTRATION_CLEAR_HISTORY_CANCEL_LABEL = 'Cancel';
export const ALERT_ADMINISTRATION_CLEAR_HISTORY_WARNING =
  'This permanently deletes all historical alert records and cannot be undone.';
export const ALERT_ADMINISTRATION_CLEAR_HISTORY_ERROR =
  'Error clearing alert history: Please check your connection and try again.';
export const ALERT_ADMINISTRATION_CLEAR_HISTORY_CONFIRMATION =
  'Are you sure you want to clear all alert history?\n\nThis will permanently delete all historical alert data and cannot be undone.\n\nThis is typically only used for system maintenance or when starting fresh with a new monitoring setup.';

export function getAlertAdministrationSectionTitle() {
  return ALERT_ADMINISTRATION_SECTION_TITLE;
}

export function getAlertAdministrationSectionDescription() {
  return ALERT_ADMINISTRATION_SECTION_DESCRIPTION;
}

export function getAlertAdministrationClearHistoryLabel() {
  return ALERT_ADMINISTRATION_CLEAR_HISTORY_LABEL;
}

export function getAlertAdministrationClearHistoryConfirmLabel(clearing = false) {
  return clearing
    ? ALERT_ADMINISTRATION_CLEAR_HISTORY_CLEARING_LABEL
    : ALERT_ADMINISTRATION_CLEAR_HISTORY_CONFIRM_LABEL;
}

export function getAlertAdministrationClearHistoryCancelLabel() {
  return ALERT_ADMINISTRATION_CLEAR_HISTORY_CANCEL_LABEL;
}

export function getAlertAdministrationClearHistoryWarning() {
  return ALERT_ADMINISTRATION_CLEAR_HISTORY_WARNING;
}

export function getAlertAdministrationClearHistoryError() {
  return ALERT_ADMINISTRATION_CLEAR_HISTORY_ERROR;
}

export function getAlertAdministrationClearHistoryConfirmation() {
  return ALERT_ADMINISTRATION_CLEAR_HISTORY_CONFIRMATION;
}
