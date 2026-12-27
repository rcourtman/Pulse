import type { Resource } from '@/types/resource';
import { awaitingFirstSystem } from '@/stores/systemSettings';
import { sessionCanReadInfrastructureSettings } from '@/stores/sessionSettingsCapabilities';
import { getFeatureAvailability } from '@/utils/featureReleases';

/**
 * True on a new install until it has something to monitor, for people who can
 * add a system. Pulse then shows that one job instead of its empty pages. The
 * server never says so for an install that was already in use. `pending` until
 * the build has said whether it has this start.
 */
export const startsWithFirstSystem = (
  resources: readonly Resource[] | undefined,
): boolean | 'pending' => {
  if (!awaitingFirstSystem() || (resources?.length ?? 0) > 0) return false;
  if (!sessionCanReadInfrastructureSettings()) return false;
  const availability = getFeatureAvailability('simpleStart');
  return availability === 'pending' ? 'pending' : availability === 'on';
};
