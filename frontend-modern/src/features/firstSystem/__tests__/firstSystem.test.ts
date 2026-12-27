import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';

const mocks = vi.hoisted(() => ({ canAdd: true, availability: 'on' }));
vi.mock('@/stores/sessionSettingsCapabilities', () => ({
  sessionCanReadInfrastructureSettings: () => mocks.canAdd,
}));
vi.mock('@/utils/featureReleases', () => ({
  getFeatureAvailability: () => mocks.availability,
}));

import { updateRuntimeDisplayFromResponse } from '@/stores/systemSettings';
import { startsWithFirstSystem } from '../firstSystem';

describe('startsWithFirstSystem', () => {
  beforeEach(() => {
    mocks.canAdd = true;
    mocks.availability = 'on';
    updateRuntimeDisplayFromResponse({ awaitingFirstSystem: true });
  });

  it('shows the first page on a new install with nothing to monitor', () => {
    expect(startsWithFirstSystem([])).toBe(true);
  });

  it('never shows it on an install that was already in use, even with no systems', () => {
    updateRuntimeDisplayFromResponse({});
    expect(startsWithFirstSystem([])).toBe(false);
  });

  it('ends as soon as a system reports, before the server is asked again', () => {
    expect(startsWithFirstSystem([{ id: 'pve' } as Resource])).toBe(false);
  });

  it('leaves people who cannot add a system where they were', () => {
    mocks.canAdd = false;
    expect(startsWithFirstSystem([])).toBe(false);
  });

  it('waits for the build to say whether it has the simple start', () => {
    mocks.availability = 'pending';
    expect(startsWithFirstSystem([])).toBe('pending');
    mocks.availability = 'off';
    expect(startsWithFirstSystem([])).toBe(false);
  });
});
