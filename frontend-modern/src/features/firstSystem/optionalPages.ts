import { PATROL_PATH, SUMMARY_PATH } from '@/routing/resourceLinks';
import { SettingsAPI } from '@/api/settings';
import { sessionCanApplySystemUpdates } from '@/stores/sessionSettingsCapabilities';
import { addedPages, updateRuntimeDisplayFromResponse } from '@/stores/systemSettings';
import { type FeatureId, isFeatureAvailable } from '@/utils/featureReleases';

export type OptionalPage = 'patrol' | 'summary';

const PAGE_FEATURE: Record<OptionalPage, FeatureId> = {
  patrol: 'patrolWithoutAI',
  summary: 'summary',
};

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

/** The order they are offered in. */
const OPTIONAL_PAGES: readonly OptionalPage[] = ['patrol', 'summary'];

/** True while a new install leaves this page out, until somebody adds it. */
export const pageWaitsToBeAdded = (page: OptionalPage): boolean =>
  isFeatureAvailable('simpleStart') && addedPages()[page] === false;

/** True once somebody has asked for this page. */
export const pageWasAdded = (page: OptionalPage): boolean =>
  isFeatureAvailable('simpleStart') && addedPages()[page] === true;

/** What an install that started simple can still add, or has added. */
export const optionalPagesHere = (): OptionalPage[] =>
  OPTIONAL_PAGES.filter(
    (page) => isFeatureAvailable(PAGE_FEATURE[page]) && addedPages()[page] !== undefined,
  );

/** True where this session can add a page that is still left out. */
export const canAddPages = (): boolean =>
  sessionCanApplySystemUpdates() && optionalPagesHere().some(pageWaitsToBeAdded);

/** Puts a page in the navigation, or takes it out again, for everyone who signs in. */
export const setPageAdded = async (page: OptionalPage, added: boolean): Promise<void> => {
  await SettingsAPI.updateSystemSettings({ addedPages: { [page]: added } });
  updateRuntimeDisplayFromResponse(await SettingsAPI.getRuntimeDisplay());
};
