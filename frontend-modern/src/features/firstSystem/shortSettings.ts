import { createSignal } from 'solid-js';
import type { SettingsTab } from '@/components/Settings/settingsNavigationModel';
import { pageWasAdded } from './optionalPages';

// What somebody needs in the first days. The rest is one press or a search away.
const FIRST_SETTINGS: ReadonlySet<SettingsTab> = new Set<SettingsTab>([
  'infrastructure-systems',
  'system-general',
  'system-updates',
  'security-auth',
  'support-diagnostics',
]);

const STORAGE_KEY = 'pulse-settings-show-all';

const readShowsAll = (): boolean => {
  try {
    return localStorage.getItem(STORAGE_KEY) === 'true';
  } catch {
    return false;
  }
};

const [showsAll, setShowsAll] = createSignal(readShowsAll());

/** True while this browser has asked for the whole menu. */
export const showsAllSettings = showsAll;

export const setShowsAllSettings = (all: boolean): void => {
  setShowsAll(all);
  try {
    if (all) localStorage.setItem(STORAGE_KEY, 'true');
    else localStorage.removeItem(STORAGE_KEY);
  } catch {
    // Without storage the choice lasts until the page is reloaded.
  }
};

export const isFirstSetting = (tab: SettingsTab): boolean =>
  FIRST_SETTINGS.has(tab) || (tab === 'system-ai-patrol' && pageWasAdded('patrol'));
