import { isFeatureAvailable } from '@/utils/featureReleases';
import { aiAvailabilityStore } from './aiAvailability';

/**
 * True where Pulse offers Patrol: with AI on, and in builds that show Patrol
 * without AI (`patrolWithoutAI` in utils/featureReleases).
 */
export const patrolIsOffered = (): boolean =>
  aiAvailabilityStore.enabled === true || isFeatureAvailable('patrolWithoutAI');
