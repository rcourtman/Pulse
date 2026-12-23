import { getFeatureAvailability } from '@/utils/featureReleases';

// Which page `/` opens, when someone has chosen one. Kept in this browser:
// it is how one person likes to start, not a setting for everyone who signs in.
const START_PAGE_KEY = 'pulse-start-page';

type StartPage = 'summary';

const readChoice = (): string | null => {
  try {
    return localStorage.getItem(START_PAGE_KEY);
  } catch {
    return null;
  }
};

/**
 * The chosen page, or null for the usual first page. `pending` while a choice
 * exists but the build has not yet said whether it has that page.
 */
export const getStartPage = (): StartPage | 'pending' | null => {
  if (readChoice() !== 'summary') return null;
  const availability = getFeatureAvailability('summary');
  if (availability === 'pending') return 'pending';
  return availability === 'on' ? 'summary' : null;
};

export const setStartPage = (page: StartPage | null): void => {
  try {
    if (page) localStorage.setItem(START_PAGE_KEY, page);
    else localStorage.removeItem(START_PAGE_KEY);
  } catch {
    // Without storage the usual first page opens.
  }
};
