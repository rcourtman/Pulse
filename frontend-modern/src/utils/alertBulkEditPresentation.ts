export const ALERT_BULK_EDIT_DIALOG_TITLE = 'Bulk Edit Settings';
export const ALERT_BULK_EDIT_UNCHANGED_LABEL = 'Unchanged';
export const ALERT_BULK_EDIT_CLEAR_LABEL = 'Clear';
export const ALERT_BULK_EDIT_CANCEL_LABEL = 'Cancel';

function formatBulkItemCount(selectedCount: number) {
  return `${selectedCount} ${selectedCount === 1 ? 'item' : 'items'}`;
}

export function getAlertBulkEditDescription(selectedCount: number) {
  return `Applying changes to ${formatBulkItemCount(selectedCount)}. Leave fields empty to keep existing options.`;
}

export function getAlertBulkEditApplyLabel(selectedCount: number) {
  return `Apply to ${formatBulkItemCount(selectedCount)}`;
}

export function getAlertBulkEditStagedSummary(stagedCount: number, invalidCount = 0) {
  if (invalidCount > 0) {
    return `Fix ${invalidCount} out-of-range ${invalidCount === 1 ? 'value' : 'values'} before applying.`;
  }
  if (stagedCount <= 0) {
    return 'No changes staged yet.';
  }
  return `${stagedCount} threshold ${stagedCount === 1 ? 'change' : 'changes'} staged.`;
}

export function getAlertBulkEditRangeError(min: number, max: number) {
  return `Enter a value between ${min} and ${max}.`;
}

export function getAlertBulkEditOpenLabel() {
  return ALERT_BULK_EDIT_DIALOG_TITLE;
}
