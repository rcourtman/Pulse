import { SettingsAPI } from '@/api/settings';
import { PATROL_PATH, SUMMARY_PATH } from '@/routing/resourceLinks';
import { updateRuntimeDisplayFromResponse } from '@/stores/systemSettings';
import type { OptionalPage } from './optionalPages';

/** What each one does, said before somebody adds it. */
export const PAGE_WORDS: Record<OptionalPage, { name: string; does: string; route: string }> = {
  patrol: {
    name: 'Patrol',
    does: 'Looks over everything every few minutes and lists what it finds. It works without AI.',
    route: PATROL_PATH,
  },
  summary: {
    name: 'Summary',
    does: 'One page that says what needs you, and how everything else is doing.',
    route: SUMMARY_PATH,
  },
};

/** Puts a page in the navigation, or takes it out again, for everyone who signs in. */
export const setPageAdded = async (page: OptionalPage, added: boolean): Promise<void> => {
  await SettingsAPI.updateSystemSettings({ addedPages: { [page]: added } });
  updateRuntimeDisplayFromResponse(await SettingsAPI.getRuntimeDisplay());
};
