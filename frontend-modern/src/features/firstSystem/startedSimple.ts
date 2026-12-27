import { addedPages } from '@/stores/systemSettings';
import { isFeatureAvailable } from '@/utils/featureReleases';

/** True on an install that was set up with the simple start. */
export const startedSimple = (): boolean =>
  isFeatureAvailable('simpleStart') && Object.keys(addedPages()).length > 0;

// About one screen of rows. Below it, reading the list is quicker than filtering.
const ENOUGH_TO_FILTER = 12;

/** True where a list is still too short to need more than search above it. */
export const foldsFilters = (total: number): boolean => startedSimple() && total < ENOUGH_TO_FILTER;
