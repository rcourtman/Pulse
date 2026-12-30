import { cleanup, render, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ simpleStart: true }));
vi.mock('@/utils/apiClient', () => ({
  apiFetch: async () => ({ ok: true, json: async () => ({ settingsCapabilities: {} }) }),
}));
vi.mock('@/components/Settings/settingsNavVisibility', () => ({
  canMountSettingsPanel: () => true,
  shouldBlockSettingsRouteItem: () => false,
  shouldHideSettingsNavItem: () => false,
}));
vi.mock('@/utils/featureReleases', () => ({
  isFeatureAvailable: (feature: string) => feature !== 'simpleStart' || mocks.simpleStart,
}));

import type { SettingsTab } from '@/components/Settings/settingsNavigationModel';
import { useSettingsAccess } from '@/components/Settings/useSettingsAccess';
import { updateRuntimeDisplayFromResponse } from '@/stores/systemSettings';
import { setShowsAllSettings } from '../shortSettings';

const FIRST = [
  'infrastructure-systems',
  'security-auth',
  'support-diagnostics',
  'system-general',
  'system-updates',
];

const listed = async (tab: SettingsTab = 'system-general', search = '') => {
  cleanup();
  let access!: ReturnType<typeof useSettingsAccess>;
  render(() => {
    const [activeTab, setActiveTab] = createSignal<SettingsTab>(tab);
    access = useSettingsAccess({ activeTab, setActiveTab, searchQuery: () => search });
    return null;
  });
  await waitFor(() => expect(access.filteredTabGroups().length).toBeGreaterThan(0));
  return access
    .filteredTabGroups()
    .flatMap((group) => group.items.map((item) => item.id))
    .sort();
};

const startedSimple = (patrol = false) =>
  updateRuntimeDisplayFromResponse({ addedPages: { patrol, summary: false } } as never);

describe('The Settings menu of an install that started simple', () => {
  beforeEach(() => {
    localStorage.clear();
    mocks.simpleStart = true;
    setShowsAllSettings(false);
    startedSimple();
  });
  afterEach(() => {
    cleanup();
    updateRuntimeDisplayFromResponse({} as never);
  });

  it('lists only what the first days need', async () => {
    expect(await listed()).toEqual(FIRST);
  });

  it('keeps the page somebody is on, and Patrol once it was added', async () => {
    expect(await listed('api')).toEqual([...FIRST, 'api'].sort());
    startedSimple(true);
    expect(await listed()).toEqual([...FIRST, 'system-ai-patrol'].sort());
  });

  it('finds every page by search', async () => {
    expect(await listed('system-general', 'webhook')).not.toEqual([]);
    expect(await listed('system-general', 'claude')).toContain('system-ai-agents');
  });

  it('lists everything on request, and on installs already in use', async () => {
    setShowsAllSettings(true);
    const everything = await listed();
    expect(everything.length).toBeGreaterThan(FIRST.length + 5);

    setShowsAllSettings(false);
    updateRuntimeDisplayFromResponse({} as never);
    expect(await listed()).toEqual(everything);

    startedSimple();
    mocks.simpleStart = false;
    expect(await listed()).toEqual(everything);
  });
});
