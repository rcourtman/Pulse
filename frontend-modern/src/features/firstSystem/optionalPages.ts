import { addedPages } from '@/stores/systemSettings';
import { type FeatureId, isFeatureAvailable } from '@/utils/featureReleases';

export type OptionalPage = 'patrol' | 'summary';

const PAGE_FEATURE: Record<OptionalPage, FeatureId> = {
  patrol: 'patrolWithoutAI',
  summary: 'summary',
};

/** The order they are offered in. */
const OPTIONAL_PAGES: readonly OptionalPage[] = ['patrol', 'summary'];

const pageIsOptional = (page: OptionalPage): boolean =>
  isFeatureAvailable('simpleStart') && isFeatureAvailable(PAGE_FEATURE[page]);

/** True while a new install leaves this page out, until somebody adds it. */
export const pageWaitsToBeAdded = (page: OptionalPage): boolean =>
  pageIsOptional(page) && addedPages()[page] === false;

/** True once somebody has asked for this page. */
export const pageWasAdded = (page: OptionalPage): boolean =>
  pageIsOptional(page) && addedPages()[page] === true;

/** What an install that started simple can still add, or has added. */
export const optionalPagesHere = (): OptionalPage[] =>
  OPTIONAL_PAGES.filter((page) => pageIsOptional(page) && addedPages()[page] !== undefined);

/** True on an install that started simple. Its extras load only then. */
export const offersExtras = (): boolean => optionalPagesHere().length > 0;
