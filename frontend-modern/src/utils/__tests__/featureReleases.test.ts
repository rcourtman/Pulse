import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  getFeatureAvailability,
  getFeatureStage,
  getGuideFeature,
  isFeatureGuideAvailable,
  isFeatureAvailable,
  isFeatureInPreview,
  normalizeFeatureStage,
  resolveFeatureAvailability,
} from '../featureReleases';

const releaseBuild = { development: false, preview: false };
const previewBuild = { development: false, preview: true };
// The server has said it is no development build, and not yet which channel.
const unknownBuild = { development: false, preview: undefined };
const developmentBuild = { development: true, preview: undefined };
// The server has said nothing yet.
const unansweredBuild = { development: undefined, preview: undefined };

describe('feature release stages', () => {
  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it('shows a feature at build in a development build only', () => {
    expect(resolveFeatureAvailability('build', developmentBuild)).toBe('on');
    expect(resolveFeatureAvailability('build', previewBuild)).toBe('off');
    expect(resolveFeatureAvailability('build', releaseBuild)).toBe('off');
    expect(resolveFeatureAvailability('build', unknownBuild)).toBe('off');
  });

  it('shows a feature in preview in development and Preview builds, never in a stable one', () => {
    expect(resolveFeatureAvailability('preview', developmentBuild)).toBe('on');
    expect(resolveFeatureAvailability('preview', previewBuild)).toBe('on');
    expect(resolveFeatureAvailability('preview', releaseBuild)).toBe('off');
  });

  it('waits for the build to say what it is before showing a preview feature', () => {
    expect(resolveFeatureAvailability('preview', unknownBuild)).toBe('pending');
    expect(resolveFeatureAvailability('preview', unansweredBuild)).toBe('pending');
  });

  it('waits for the build to say whether it is a development build', () => {
    // A production bundle shows a feature at build only where the version reply
    // makes it a development build, which only the end-to-end suite's mark does.
    expect(resolveFeatureAvailability('build', unansweredBuild)).toBe('pending');
    expect(resolveFeatureAvailability('build', { development: true, preview: false })).toBe('on');
    // A development build of a pre-release still shows it. A published one does not.
    expect(resolveFeatureAvailability('build', { development: true, preview: true })).toBe('on');
    expect(resolveFeatureAvailability('build', { development: false, preview: true })).toBe('off');
  });

  it('shows a released feature in every build', () => {
    expect(resolveFeatureAvailability('released', releaseBuild)).toBe('on');
    expect(resolveFeatureAvailability('released', previewBuild)).toBe('on');
    expect(resolveFeatureAvailability('released', unknownBuild)).toBe('on');
  });

  it('treats a stage it does not know as not yet shown', () => {
    expect(normalizeFeatureStage('preview')).toBe('preview');
    expect(normalizeFeatureStage('released')).toBe('released');
    expect(normalizeFeatureStage('Released')).toBe('build');
    expect(normalizeFeatureStage(true)).toBe('build');
    expect(normalizeFeatureStage(undefined)).toBe('build');
  });

  // A feature moves past build only on Richard's go, after its review. This fails
  // on purpose when a stage changes, so the change is never a side effect.
  it('releases the map and standalone VMs, and holds three features in preview', () => {
    expect(getFeatureStage('infrastructureMap')).toBe('released');
    expect(isFeatureInPreview('infrastructureMap')).toBe(false);
    expect(getFeatureStage('standaloneVms')).toBe('released');
    expect(isFeatureInPreview('standaloneVms')).toBe(false);
    for (const feature of ['cloudCompanion', 'summary', 'patrolWithoutAI'] as const) {
      expect(getFeatureStage(feature)).toBe('preview');
      expect(isFeatureInPreview(feature)).toBe(true);
    }
  });

  it('shows released features in every build and holds preview features until the build identifies itself', () => {
    expect(getFeatureAvailability('infrastructureMap')).toBe('on');
    expect(isFeatureAvailable('infrastructureMap')).toBe(true);
    expect(getFeatureAvailability('standaloneVms')).toBe('on');
    expect(isFeatureAvailable('standaloneVms')).toBe(true);
    expect(getFeatureAvailability('cloudCompanion')).toBe('on');
    expect(isFeatureAvailable('cloudCompanion')).toBe(true);

    // A production bundle shows released features immediately and holds preview
    // features until the server has said what build it is.
    vi.stubEnv('DEV', false);
    expect(getFeatureAvailability('infrastructureMap')).toBe('on');
    expect(isFeatureAvailable('infrastructureMap')).toBe(true);
    expect(getFeatureAvailability('standaloneVms')).toBe('on');
    expect(isFeatureAvailable('standaloneVms')).toBe(true);
    expect(getFeatureAvailability('cloudCompanion')).toBe('pending');
    expect(isFeatureAvailable('cloudCompanion')).toBe(false);
  });

  it('knows which feature a guide belongs to, however the address is spelled', () => {
    expect(getGuideFeature('MAP')).toBe('infrastructureMap');
    expect(getGuideFeature('map')).toBe('infrastructureMap');
    expect(getGuideFeature('docs/MAP.md')).toBe('infrastructureMap');
    expect(getGuideFeature('MAP.MD')).toBe('infrastructureMap');
    expect(getGuideFeature('CLOUD_COMPANION')).toBe('cloudCompanion');
    expect(getGuideFeature('docs/CLOUD_COMPANION.md')).toBe('cloudCompanion');
    expect(getGuideFeature('ROADMAP')).toBeUndefined();
    expect(getGuideFeature('README')).toBeUndefined();
    expect(getGuideFeature('')).toBeUndefined();
  });

  it('opens released guides in every build and holds preview guides in release builds', () => {
    expect(isFeatureGuideAvailable('MAP')).toBe(true);
    expect(isFeatureGuideAvailable('CLOUD_COMPANION')).toBe(true);

    vi.stubEnv('DEV', false);
    expect(isFeatureGuideAvailable('MAP')).toBe(true);
    expect(isFeatureGuideAvailable('map.md')).toBe(true);
    expect(isFeatureGuideAvailable('CLOUD_COMPANION')).toBe(false);
    expect(isFeatureGuideAvailable('cloud_companion.md')).toBe(false);
    expect(isFeatureGuideAvailable('README')).toBe(true);
    expect(isFeatureGuideAvailable('AVAILABILITY')).toBe(true);
  });
});
