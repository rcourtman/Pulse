import { createSignal } from 'solid-js';
import { openableNewFeatures, type IntroducedFeature, type NewFeature } from '@/utils/newFeatures';

const storageKey = (feature: IntroducedFeature) => `pulse-introduced-${feature}`;

// Holds for this page view where the browser does not let Pulse store anything.
const closedHere = new Set<IntroducedFeature>();
const [changes, setChanges] = createSignal(0);

/** Reactive: true until somebody closes the feature's introduction in this browser. */
export const introductionPending = (feature: IntroducedFeature): boolean => {
  changes();
  try {
    return localStorage.getItem(storageKey(feature)) !== 'true';
  } catch {
    return !closedHere.has(feature);
  }
};

export const closeIntroduction = (feature: IntroducedFeature): void => {
  try {
    localStorage.setItem(storageKey(feature), 'true');
  } catch {
    closedHere.add(feature);
  }
  setChanges((count) => count + 1);
};

const announcedKey = (feature: IntroducedFeature) => `pulse-announced-${feature}`;

const announcedIn = (feature: IntroducedFeature): string | null => {
  try {
    return localStorage.getItem(announcedKey(feature));
  } catch {
    return null;
  }
};

/**
 * The pages that are new to this browser in the given version: those it was not
 * told about in an earlier one. That is the first version where somebody could
 * open the page, whether that was a beta or a stable release.
 */
export const newFeaturesIn = (version: string): NewFeature[] => {
  changes();
  return openableNewFeatures().filter(({ id }) => (announcedIn(id) ?? version) === version);
};

/** Keeps the pages this version brought from being called new in a later one. */
export const markFeaturesAnnounced = (version: string, features = openableNewFeatures()): void => {
  try {
    for (const { id } of features) {
      if (announcedIn(id) === null) localStorage.setItem(announcedKey(id), version);
    }
  } catch {
    // Without storage nothing is remembered, and no version counts as seen either.
  }
  setChanges((count) => count + 1);
};
