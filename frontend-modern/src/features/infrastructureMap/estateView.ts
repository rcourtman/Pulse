import { createSignal } from 'solid-js';
import { INFRASTRUCTURE_MAP_PATH, SUMMARY_PATH } from '@/routing/resourceLinks';

/** How Summary draws the systems: as cards, or as the map of how they connect. */
export type EstateView = 'cards' | 'map';

export const ESTATE_VIEW_PATHS: Record<EstateView, string> = {
  cards: SUMMARY_PATH,
  map: INFRASTRUCTURE_MAP_PATH,
};

// Kept in this browser: it is how one person likes to look, not a setting for
// everyone who signs in.
const VIEW_KEY = 'pulse-summary-view';

const readView = (): EstateView => {
  try {
    return localStorage.getItem(VIEW_KEY) === 'map' ? 'map' : 'cards';
  } catch {
    return 'cards';
  }
};

const [view, setView] = createSignal<EstateView>(readView());

/** The view last chosen, which the way into Summary opens again. */
export const chosenEstateView = view;

export const chooseEstateView = (next: EstateView): void => {
  setView(next);
  try {
    if (next === 'map') localStorage.setItem(VIEW_KEY, next);
    else localStorage.removeItem(VIEW_KEY);
  } catch {
    // Without storage the choice lasts until the page is reloaded.
  }
};
