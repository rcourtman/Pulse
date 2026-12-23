import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { getStartPage, setStartPage } from '../startPage';

const availability = vi.hoisted(() => ({ value: 'on' as 'on' | 'off' | 'pending' }));
vi.mock('@/utils/featureReleases', () => ({
  getFeatureAvailability: () => availability.value,
}));

describe('startPage', () => {
  beforeEach(() => {
    localStorage.clear();
    availability.value = 'on';
  });
  afterEach(() => vi.restoreAllMocks());

  it('is the usual first page until someone chooses, and again once they stop', () => {
    expect(getStartPage()).toBeNull();
    setStartPage('summary');
    expect(getStartPage()).toBe('summary');
    setStartPage(null);
    expect(getStartPage()).toBeNull();
  });

  it('keeps the choice but does not open a page this build does not have', () => {
    setStartPage('summary');
    availability.value = 'off';
    expect(getStartPage()).toBeNull();
    availability.value = 'on';
    expect(getStartPage()).toBe('summary');
  });

  it('waits for the build to say, but only when there is a choice to keep', () => {
    availability.value = 'pending';
    expect(getStartPage()).toBeNull();
    setStartPage('summary');
    expect(getStartPage()).toBe('pending');
  });

  it('opens the usual first page when the browser keeps nothing', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    expect(getStartPage()).toBeNull();
  });
});
