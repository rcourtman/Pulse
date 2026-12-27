import { pageWaitsToBeAdded } from '@/features/firstSystem/optionalPages';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { aiAvailabilityStore } from './aiAvailability';

/**
 * True where Pulse offers Patrol: with AI on, and in builds that show Patrol
 * without AI (`patrolWithoutAI` in utils/featureReleases).
 */
export const patrolIsOffered = (): boolean =>
  aiAvailabilityStore.enabled === true || isFeatureAvailable('patrolWithoutAI');

/**
 * True where Summary lists what needs somebody. Patrol then keeps no list or
 * count of its own, and needs no tab until it has been given something to do.
 * A new install that has not added Summary has only Patrol to list them.
 */
export const summaryListsNeeds = (): boolean =>
  isFeatureAvailable('summary') && !pageWaitsToBeAdded('summary');
