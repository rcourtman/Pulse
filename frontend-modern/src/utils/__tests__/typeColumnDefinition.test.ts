import { describe, expect, it } from 'vitest';
import { createVisibleCanonicalTypeColumn } from '@/utils/typeColumnDefinition';
import { TYPE_COLUMN_SORT_KEY, TYPE_COLUMN_WIDTH } from '@/utils/typeColumnContract';

describe('typeColumnDefinition', () => {
  it('creates the canonical visible Type column by default', () => {
    expect(createVisibleCanonicalTypeColumn()).toMatchObject({
      id: 'type',
      label: 'Type',
      toggleable: true,
      width: TYPE_COLUMN_WIDTH,
      sortKey: TYPE_COLUMN_SORT_KEY,
    });
  });

  it('provides a visible preset helper for standard type columns', () => {
    expect(createVisibleCanonicalTypeColumn()).toMatchObject({
      id: 'type',
      label: 'Type',
      toggleable: true,
      width: TYPE_COLUMN_WIDTH,
    });
  });
});
