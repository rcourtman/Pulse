import { createRoot, createSignal } from 'solid-js';
import { describe, expect, it } from 'vitest';
import {
  hasUnsavedSettingsPanelDraft,
  registerSettingsPanelDraft,
  shouldConfirmSettingsLeave,
} from '../settingsUnsavedChanges';

const patrol = '/settings/system-ai-patrol';

describe('shouldConfirmSettingsLeave', () => {
  it('stays quiet when nothing would be lost', () => {
    const clean = { system: false, panel: false };
    expect(shouldConfirmSettingsLeave('/alerts/overview', patrol, clean)).toBe(false);
    const dirty = { system: true, panel: true };
    expect(shouldConfirmSettingsLeave(`${patrol}?q=x#y`, patrol, dirty)).toBe(false);
  });

  it('asks before a panel draft unmounts, including inside Settings', () => {
    const drafts = { system: false, panel: true };
    expect(shouldConfirmSettingsLeave('/settings/system-general', patrol, drafts)).toBe(true);
    expect(shouldConfirmSettingsLeave('/alerts/overview', patrol, drafts)).toBe(true);
    expect(shouldConfirmSettingsLeave(-1, patrol, drafts)).toBe(true);
  });

  it('keeps system drafts between Settings pages and asks only on the way out', () => {
    const drafts = { system: true, panel: false };
    expect(shouldConfirmSettingsLeave('/settings/security', patrol, drafts)).toBe(false);
    expect(shouldConfirmSettingsLeave('/alerts/overview', patrol, drafts)).toBe(true);
    expect(shouldConfirmSettingsLeave('/settings-other', patrol, drafts)).toBe(true);
  });
});

describe('registerSettingsPanelDraft', () => {
  it('tracks a panel until it unmounts', () => {
    const [dirty, setDirty] = createSignal(false);
    const dispose = createRoot((disposeRoot) => {
      registerSettingsPanelDraft(dirty);
      return disposeRoot;
    });
    expect(hasUnsavedSettingsPanelDraft()).toBe(false);
    setDirty(true);
    expect(hasUnsavedSettingsPanelDraft()).toBe(true);
    dispose();
    expect(hasUnsavedSettingsPanelDraft()).toBe(false);
  });
});
