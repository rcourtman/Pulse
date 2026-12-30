import { createSignal } from 'solid-js';
import { canSetUpNotifications } from '@/features/alerts/notificationSetup/notificationSetupModel';
import { countPatrolNeedsYou } from '@/features/patrol/patrolPresence';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanApplySystemUpdates } from '@/stores/sessionSettingsCapabilities';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { optionalPagesHere, pageWaitsToBeAdded, type OptionalPage } from './optionalPages';

export type Addition = 'notifications' | OptionalPage;

// Kept in this browser: putting an offer off is one person's choice, while
// adding a page is for everyone who signs in.
const STORAGE_KEY = 'pulse-next-addition';
/** One extra a day is enough. Settings lists them all for anyone in a hurry. */
const QUIET_MS = 24 * 60 * 60 * 1000;

interface Answers {
  putOff: string[];
  quietUntil: number;
}

const readAnswers = (): Answers => {
  try {
    const stored = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{}') as Partial<Answers> | null;
    return {
      putOff: Array.isArray(stored?.putOff) ? stored.putOff : [],
      quietUntil: typeof stored?.quietUntil === 'number' ? stored.quietUntil : 0,
    };
  } catch {
    return { putOff: [], quietUntil: 0 };
  }
};

const [answers, setAnswers] = createSignal(readAnswers());

/** Reads the answers again, for a test that has changed what is stored. */
export const reloadAdditionAnswers = (): void => {
  setAnswers(readAnswers());
};

/** Notes an answer to an offer. The next one waits until tomorrow. */
export const answerAddition = (addition: Addition, now: number = Date.now()): void => {
  const next = {
    putOff: [...new Set([...answers().putOff, addition])],
    quietUntil: now + QUIET_MS,
  };
  setAnswers(next);
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
  } catch {
    // Without storage the answer lasts until the page is reloaded.
  }
};

/** The one extra to offer now, on an install that started simple. */
export const nextAddition = (now: number): Addition | undefined => {
  if (
    !isFeatureAvailable('simpleStart') ||
    presentationPolicyIsReadOnly() ||
    !sessionCanApplySystemUpdates()
  ) {
    return undefined;
  }
  const pages = optionalPagesHere();
  if (pages.length === 0 || now < answers().quietUntil) return undefined;
  const { activationState, notificationDeliveryEnabled } = useAlertsActivation();
  const waiting: Addition[] = [
    ...(canSetUpNotifications() && activationState() !== null && !notificationDeliveryEnabled()
      ? ['notifications' as const]
      : []),
    ...pages.filter(pageWaitsToBeAdded),
  ];
  const next = waiting.find((addition) => !answers().putOff.includes(addition));
  // An open finding already leads to Patrol. Pause this offer without advancing to Summary.
  if (next === 'patrol' && countPatrolNeedsYou() > 0) return undefined;
  return next;
};
