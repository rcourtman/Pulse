import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ off: [] as string[] }));
vi.mock('@/utils/featureReleases', () => ({
  isFeatureAvailable: (feature: string) => !mocks.off.includes(feature),
}));

import { SettingsAPI } from '@/api/settings';
import { summaryListsNeeds } from '@/stores/patrolAvailability';
import { updateRuntimeDisplayFromResponse } from '@/stores/systemSettings';
import { setPageAdded } from '../addPage';
import {
  offersExtras,
  optionalPagesHere,
  pageWaitsToBeAdded,
  pageWasAdded,
} from '../optionalPages';

const NEW_INSTALL = { patrol: false, summary: false };

describe('optional pages', () => {
  beforeEach(() => {
    mocks.off = [];
    updateRuntimeDisplayFromResponse({ addedPages: NEW_INSTALL });
  });

  it('leaves every page alone on an install that was already in use', () => {
    updateRuntimeDisplayFromResponse({});
    expect(pageWaitsToBeAdded('summary')).toBe(false);
    expect(optionalPagesHere()).toEqual([]);
    expect(offersExtras()).toBe(false);
  });

  it('offers what a new install leaves out, and only what this build has', () => {
    expect(offersExtras()).toBe(true);
    expect(optionalPagesHere()).toEqual(['patrol', 'summary']);
    mocks.off = ['summary'];
    expect(optionalPagesHere()).toEqual(['patrol']);
  });

  it('hides nothing while the simple start is switched off', () => {
    mocks.off = ['simpleStart'];
    expect(pageWaitsToBeAdded('patrol')).toBe(false);
    expect(offersExtras()).toBe(false);
  });

  it('has Patrol list what it found until Summary is there to do it', () => {
    expect(summaryListsNeeds()).toBe(false);
    updateRuntimeDisplayFromResponse({ addedPages: { ...NEW_INSTALL, summary: true } });
    expect(summaryListsNeeds()).toBe(true);
    updateRuntimeDisplayFromResponse({});
    expect(summaryListsNeeds()).toBe(true);
  });

  it('adds one page for everyone', async () => {
    const save = vi.spyOn(SettingsAPI, 'updateSystemSettings').mockResolvedValue();
    const read = vi
      .spyOn(SettingsAPI, 'getRuntimeDisplay')
      .mockResolvedValue({ addedPages: { ...NEW_INSTALL, summary: true } });
    await setPageAdded('summary', true);
    expect(save).toHaveBeenCalledWith({ addedPages: { summary: true } });
    expect(pageWasAdded('summary')).toBe(true);
    expect(pageWaitsToBeAdded('patrol')).toBe(true);
    save.mockRestore();
    read.mockRestore();
  });
});
