import { describe, expect, it } from 'vitest';
import {
  ALERT_BULK_EDIT_CANCEL_LABEL,
  ALERT_BULK_EDIT_CLEAR_LABEL,
  ALERT_BULK_EDIT_DIALOG_TITLE,
  ALERT_BULK_EDIT_UNCHANGED_LABEL,
  getAlertBulkEditApplyLabel,
  getAlertBulkEditDescription,
  getAlertBulkEditOpenLabel,
  getAlertBulkEditRangeError,
  getAlertBulkEditStagedSummary,
} from '@/utils/alertBulkEditPresentation';

describe('alertBulkEditPresentation', () => {
  it('exposes canonical bulk-edit labels', () => {
    expect(ALERT_BULK_EDIT_DIALOG_TITLE).toBe('Bulk Edit Settings');
    expect(ALERT_BULK_EDIT_UNCHANGED_LABEL).toBe('Unchanged');
    expect(ALERT_BULK_EDIT_CLEAR_LABEL).toBe('Clear');
    expect(ALERT_BULK_EDIT_CANCEL_LABEL).toBe('Cancel');
  });

  it('formats singular and plural bulk-edit description, apply label, and staged summary', () => {
    expect(getAlertBulkEditDescription(1)).toBe(
      'Applying changes to 1 item. Leave fields empty to keep existing options.',
    );
    expect(getAlertBulkEditDescription(4)).toBe(
      'Applying changes to 4 items. Leave fields empty to keep existing options.',
    );
    expect(getAlertBulkEditApplyLabel(1)).toBe('Apply to 1 item');
    expect(getAlertBulkEditApplyLabel(4)).toBe('Apply to 4 items');
    expect(getAlertBulkEditStagedSummary(0)).toBe('No changes staged yet.');
    expect(getAlertBulkEditStagedSummary(1)).toBe('1 threshold change staged.');
    expect(getAlertBulkEditStagedSummary(3)).toBe('3 threshold changes staged.');
    expect(getAlertBulkEditStagedSummary(1, 1)).toBe('Fix 1 out-of-range value before applying.');
    expect(getAlertBulkEditStagedSummary(0, 2)).toBe('Fix 2 out-of-range values before applying.');
    expect(getAlertBulkEditRangeError(0.01, 10000)).toBe('Enter a value between 0.01 and 10000.');
    expect(getAlertBulkEditOpenLabel()).toBe('Bulk Edit Settings');
  });
});
