import { describe, expect, it } from 'vitest';
import registry from '../featureReleases.json';
import { NEW_FEATURES } from '../newFeatures';

/** Features that need no introduction of their own, and why. */
const NOT_INTRODUCED: Record<string, string> = {
  proxmoxGuestHistory: 'Has no page. It shows inside guest details.',
  proxmoxGuestCleanup: 'Has no page. It shows inside guest details.',
  infrastructureMap: 'Shipped before pages introduced themselves, and is now a view of Summary.',
  standaloneVms: 'Shipped before pages introduced themselves.',
  cloudCompanion: 'Has its own setup in Settings.',
  aiSetup: 'Has no page. It is an optional section in Settings.',
  simpleStart: 'Only new installs see it, and it is how they are introduced to Pulse.',
};

describe('new features', () => {
  it('introduces every feature people can see, or says why not', () => {
    const undecided = Object.entries(registry)
      .filter(([, feature]) => feature.stage !== 'build')
      .map(([id]) => id)
      .filter((id) => !(id in NOT_INTRODUCED) && !NEW_FEATURES.some((one) => one.id === id));
    expect(undecided).toEqual([]);
  });
});
