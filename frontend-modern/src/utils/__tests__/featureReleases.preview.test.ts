import { createMemo, createRoot, createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The real Preview-stage registry in a production bundle, read from the build the server reports.
const [version, setVersion] = createSignal<Record<string, unknown> | null>(null);
const [lastError, setLastError] = createSignal<string | null>(null);

vi.mock('@/stores/updates', () => ({
  updateStore: { versionInfo: () => version(), lastError: () => lastError() },
}));

import {
  getFeatureAvailability,
  getFeatureGuideAvailability,
  getFeatureStage,
  isFeatureAvailable,
  isFeatureGuideAvailable,
  isFeatureInPreview,
} from '../featureReleases';

describe('a feature in preview', () => {
  beforeEach(() => {
    setVersion(null);
    setLastError(null);
    vi.stubEnv('DEV', false);
  });

  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it('carries the Preview tag only for preview-stage features', () => {
    expect(getFeatureStage('infrastructureMap')).toBe('released');
    expect(isFeatureInPreview('infrastructureMap')).toBe(false);
    expect(getFeatureStage('standaloneVms')).toBe('released');
    expect(isFeatureInPreview('standaloneVms')).toBe(false);
    expect(getFeatureStage('softwareUpdates')).toBe('preview');
    expect(getFeatureStage('cloudCompanion')).toBe('preview');
    expect(isFeatureInPreview('softwareUpdates')).toBe(true);
    expect(isFeatureInPreview('cloudCompanion')).toBe(true);
  });

  it('is on in a packaged alpha or beta while Build features stay off', () => {
    setVersion({ channel: 'rc', featurePreview: true });
    expect(getFeatureAvailability('backupAvailability')).toBe('off');
    expect(getFeatureAvailability('infrastructureMap')).toBe('on');
    expect(isFeatureGuideAvailable('MAP')).toBe(true);
    expect(getFeatureAvailability('standaloneVms')).toBe('on');
    expect(getFeatureAvailability('softwareUpdates')).toBe('on');
    expect(getFeatureAvailability('cloudCompanion')).toBe('on');
    expect(isFeatureGuideAvailable('CLOUD_COMPANION')).toBe(true);
  });

  it('keeps preview features off in a stable build and in a source build while released features stay on', () => {
    for (const reply of [{ channel: 'stable' }, { channel: '' }, {}]) {
      setVersion(reply);
      expect(getFeatureAvailability('infrastructureMap')).toBe('on');
      expect(isFeatureGuideAvailable('MAP')).toBe(true);
      expect(getFeatureAvailability('standaloneVms')).toBe('on');
      expect(getFeatureAvailability('softwareUpdates')).toBe('off');
      expect(getFeatureAvailability('cloudCompanion')).toBe('off');
      expect(isFeatureGuideAvailable('CLOUD_COMPANION')).toBe(false);
    }
  });

  // Patrol keeps no list of its own once Summary has one, so neither may show alone.
  it('shows Summary and Patrol without AI in the same builds', () => {
    for (const [reply, availability] of [
      [{ channel: 'rc', featurePreview: true }, 'on'],
      [{ channel: 'rc', featurePreview: false }, 'off'],
      [{ channel: 'stable' }, 'off'],
    ] as const) {
      setVersion(reply);
      expect(getFeatureAvailability('summary')).toBe(availability);
      expect(getFeatureAvailability('patrolWithoutAI')).toBe(availability);
    }
  });

  it('ignores the update channel and source development flag without explicit eligibility', () => {
    setVersion({ channel: 'stable', isDevelopment: true });
    expect(getFeatureAvailability('softwareUpdates')).toBe('off');
    expect(getFeatureAvailability('cloudCompanion')).toBe('off');
    setVersion({ isDevelopment: true });
    expect(getFeatureAvailability('softwareUpdates')).toBe('off');
    expect(getFeatureAvailability('cloudCompanion')).toBe('off');
    for (const featurePreview of [undefined, false, 'true', 1]) {
      setVersion({ channel: 'rc', isDevelopment: true, featurePreview });
      expect(getFeatureAvailability('softwareUpdates')).toBe('off');
      expect(getFeatureAvailability('cloudCompanion')).toBe('off');
      expect(isFeatureGuideAvailable('CLOUD_COMPANION')).toBe(false);
    }
  });

  it('is on in a page the end-to-end suite has marked, whatever the channel', () => {
    setVersion({ channel: 'stable', featureReleaseTestBuild: true });
    expect(getFeatureAvailability('infrastructureMap')).toBe('on');
    expect(getFeatureAvailability('standaloneVms')).toBe('on');
    expect(getFeatureAvailability('softwareUpdates')).toBe('on');
    expect(getFeatureAvailability('cloudCompanion')).toBe('on');
  });

  it('waits while the version is unknown and stays off if it cannot be read', () => {
    expect(getFeatureAvailability('infrastructureMap')).toBe('on');
    expect(getFeatureGuideAvailability('MAP')).toBe('on');
    expect(getFeatureAvailability('standaloneVms')).toBe('on');
    expect(getFeatureAvailability('softwareUpdates')).toBe('pending');
    expect(getFeatureAvailability('cloudCompanion')).toBe('pending');
    expect(getFeatureGuideAvailability('CLOUD_COMPANION')).toBe('pending');
    expect(isFeatureAvailable('infrastructureMap')).toBe(true);
    expect(isFeatureAvailable('standaloneVms')).toBe(true);
    expect(isFeatureAvailable('softwareUpdates')).toBe(false);
    expect(isFeatureAvailable('cloudCompanion')).toBe(false);
    setLastError('Failed to check for updates');
    expect(getFeatureAvailability('infrastructureMap')).toBe('on');
    expect(getFeatureGuideAvailability('MAP')).toBe('on');
    expect(getFeatureAvailability('standaloneVms')).toBe('on');
    expect(getFeatureAvailability('softwareUpdates')).toBe('off');
    expect(getFeatureAvailability('cloudCompanion')).toBe('off');
    expect(getFeatureGuideAvailability('CLOUD_COMPANION')).toBe('off');
  });

  it('turns on for anything already on the page when the version arrives', () => {
    createRoot((dispose) => {
      // A memo is recomputed only if it tracked what changed.
      const updatesAvailable = createMemo(() => isFeatureAvailable('softwareUpdates'));
      const companionAvailable = createMemo(() => isFeatureAvailable('cloudCompanion'));
      expect(updatesAvailable()).toBe(false);
      expect(companionAvailable()).toBe(false);
      setVersion({ channel: 'rc', featurePreview: true });
      expect(updatesAvailable()).toBe(true);
      expect(companionAvailable()).toBe(true);
      dispose();
    });
  });

  it('is on in a development build whatever the server says', () => {
    vi.stubEnv('DEV', true);
    setVersion({ channel: 'stable' });
    expect(getFeatureAvailability('infrastructureMap')).toBe('on');
    expect(getFeatureAvailability('standaloneVms')).toBe('on');
    expect(getFeatureAvailability('softwareUpdates')).toBe('on');
    expect(getFeatureAvailability('cloudCompanion')).toBe('on');
  });
});
