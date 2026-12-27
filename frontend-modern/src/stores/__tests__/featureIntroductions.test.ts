import { beforeEach, describe, expect, it, vi } from 'vitest';
import { markFeaturesAnnounced, newFeaturesIn } from '../featureIntroductions';

const build = vi.hoisted(() => ({ shows: [] as string[] }));
vi.mock('@/utils/featureReleases', () => ({
  isFeatureAvailable: (feature: string) => build.shows.includes(feature),
}));

const names = (version: string) => newFeaturesIn(version).map((feature) => feature.name);

describe('new pages by version', () => {
  beforeEach(() => {
    localStorage.clear();
    build.shows = ['softwareUpdates', 'summary'];
  });

  it('calls a page new in one version only', () => {
    expect(names('6.13.0-beta.1')).toEqual(['Software updates', 'Summary']);
    markFeaturesAnnounced('6.13.0-beta.1');
    expect(names('6.13.0-beta.1')).toEqual(['Software updates', 'Summary']);
    expect(names('6.13.0-beta.2')).toEqual([]);
  });

  it('names nothing a build does not show, and names it once a build does', () => {
    build.shows = [];
    expect(names('6.12.0')).toEqual([]);
    markFeaturesAnnounced('6.12.0');
    build.shows = ['summary'];
    expect(names('6.14.0')).toEqual(['Summary']);
  });
});
