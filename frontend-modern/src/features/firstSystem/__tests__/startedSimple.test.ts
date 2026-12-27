import { afterEach, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ simpleStart: true }));
vi.mock('@/utils/featureReleases', () => ({ isFeatureAvailable: () => mocks.simpleStart }));

import { updateRuntimeDisplayFromResponse } from '@/stores/systemSettings';
import { foldsFilters } from '../startedSimple';

afterEach(() => {
  mocks.simpleStart = true;
  updateRuntimeDisplayFromResponse({} as never);
});

it('folds filters only over a short list on an install that started simple', () => {
  expect(foldsFilters(3)).toBe(false);

  updateRuntimeDisplayFromResponse({ addedPages: { patrol: false, summary: false } } as never);
  expect(foldsFilters(11)).toBe(true);
  expect(foldsFilters(12)).toBe(false);

  mocks.simpleStart = false;
  expect(foldsFilters(3)).toBe(false);
});
