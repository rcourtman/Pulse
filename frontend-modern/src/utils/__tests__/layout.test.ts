import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/api/settings', () => ({
  SettingsAPI: { getSystemSettings: vi.fn(), updateSystemSettings: vi.fn() },
}));

vi.mock('@/utils/logger', () => ({
  logger: { debug: vi.fn(), info: vi.fn(), warn: vi.fn(), error: vi.fn() },
}));

import { SettingsAPI } from '@/api/settings';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { createLayoutStore } from '@/utils/layout';
import { STORAGE_KEYS } from '@/utils/localStorage';

describe('layout store applyServerMode (#1130)', () => {
  beforeEach(() => {
    localStorage.clear();
    vi.clearAllMocks();
    vi.mocked(SettingsAPI.updateSystemSettings).mockResolvedValue(undefined);
    syncSessionPresentationPolicy(null);
  });

  afterEach(() => {
    syncSessionPresentationPolicy(null);
  });

  it('applies the server full-width value even when a stale local preference exists', () => {
    // Stale local preference the server value has to beat.
    localStorage.setItem(STORAGE_KEYS.FULL_WIDTH_MODE, 'default');

    const store = createLayoutStore();
    expect(store.isFullWidth()).toBe(false);

    store.applyServerMode(true);

    expect(store.isFullWidth()).toBe(true);
    expect(localStorage.getItem(STORAGE_KEYS.FULL_WIDTH_MODE)).toBe('full-width');
  });

  it('applies a server default that overrides a local full-width preference', () => {
    localStorage.setItem(STORAGE_KEYS.FULL_WIDTH_MODE, 'full-width');

    const store = createLayoutStore();
    expect(store.isFullWidth()).toBe(true);

    store.applyServerMode(false);

    expect(store.isFullWidth()).toBe(false);
  });

  it('leaves the current mode unchanged when the server value is undefined', () => {
    localStorage.setItem(STORAGE_KEYS.FULL_WIDTH_MODE, 'full-width');

    const store = createLayoutStore();
    store.applyServerMode(undefined);

    expect(store.isFullWidth()).toBe(true);
  });

  it('persists full-width changes locally without calling /api/system/settings/update for non-admin, read-only, or settings:read-only sessions', () => {
    // 1. Org manager (systemSettingsRead: false)
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { infrastructureRead: true, systemSettingsRead: false } as never,
    });
    const store = createLayoutStore();
    store.toggle();
    expect(store.isFullWidth()).toBe(true);
    expect(localStorage.getItem(STORAGE_KEYS.FULL_WIDTH_MODE)).toBe('full-width');
    expect(SettingsAPI.updateSystemSettings).not.toHaveBeenCalled();

    // 2. settings:read-only API token
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: { systemSettingsRead: true } as never,
    });
    store.toggle();
    expect(store.isFullWidth()).toBe(false);
    expect(SettingsAPI.updateSystemSettings).not.toHaveBeenCalled();

    // 3. Read-only presentation policy
    syncSessionPresentationPolicy({
      requiresAuth: true,
      presentationPolicy: {
        readOnly: true,
        demoMode: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
      settingsCapabilities: { systemSettingsRead: true } as never,
    });
    store.toggle();
    expect(store.isFullWidth()).toBe(true);
    expect(SettingsAPI.updateSystemSettings).not.toHaveBeenCalled();

    // 4. Instance admin keeps server persistence
    syncSessionPresentationPolicy({
      requiresAuth: true,
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: false,
      },
      settingsCapabilities: { systemSettingsRead: true } as never,
    });
    store.toggle();
    expect(store.isFullWidth()).toBe(false);
    expect(SettingsAPI.updateSystemSettings).toHaveBeenCalledTimes(1);
    expect(SettingsAPI.updateSystemSettings).toHaveBeenCalledWith({ fullWidthMode: false });
  });
});
