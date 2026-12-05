import { createMemo, createRoot, createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import productionRegistry from '../featureReleases.json';

// Use a dedicated fixture registry for the stage-gating matrix so promoting or
// removing production features at Stage 5 never breaks this regression suite.
vi.mock('../featureReleases.json', () => ({
  default: {
    fixturePreviewMap: {
      name: 'Fixture Map',
      stage: 'preview',
      approval: 'Richard, 2026-11-24: "fixture approval"',
      guides: ['FIXTURE_PREVIEW.md'],
      releaseNoteNames: ['Fixture Map', '/fixture-map'],
    },
    fixturePreviewPanel: {
      name: 'Fixture Panel',
      stage: 'preview',
      approval: 'Richard, 2026-11-24: "fixture approval"',
      guides: [],
    },
    fixtureBuildFeature: {
      name: 'Fixture Build Feature',
      stage: 'build',
      guides: ['FIXTURE_BUILD.md'],
    },
    fixtureReleasedFeature: {
      name: 'Fixture Released Feature',
      stage: 'released',
      approval: 'Richard, 2026-12-01: "fixture released"',
      guides: ['FIXTURE_RELEASED.md'],
    },
  },
}));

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

const PREVIEW_MAP = 'fixturePreviewMap' as never;
const PREVIEW_PANEL = 'fixturePreviewPanel' as never;
const BUILD_FEATURE = 'fixtureBuildFeature' as never;
const RELEASED_FEATURE = 'fixtureReleasedFeature' as never;

describe('a feature in preview', () => {
  beforeEach(() => {
    setVersion(null);
    setLastError(null);
    vi.stubEnv('DEV', false);
  });

  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it('carries the Preview tag for preview-stage features only', () => {
    expect(getFeatureStage(PREVIEW_MAP)).toBe('preview');
    expect(isFeatureInPreview(PREVIEW_MAP)).toBe(true);
    expect(getFeatureStage(PREVIEW_PANEL)).toBe('preview');
    expect(isFeatureInPreview(PREVIEW_PANEL)).toBe(true);
    expect(getFeatureStage(BUILD_FEATURE)).toBe('build');
    expect(isFeatureInPreview(BUILD_FEATURE)).toBe(false);
    expect(getFeatureStage(RELEASED_FEATURE)).toBe('released');
    expect(isFeatureInPreview(RELEASED_FEATURE)).toBe(false);
  });

  it('is on in alpha and beta builds', () => {
    for (const previewStage of ['alpha', 'beta']) {
      setVersion({ channel: 'rc', previewStage });
      expect(getFeatureAvailability(PREVIEW_MAP)).toBe('on');
      expect(isFeatureGuideAvailable('FIXTURE_PREVIEW')).toBe(true);
      expect(getFeatureAvailability(PREVIEW_PANEL)).toBe('on');
      expect(getFeatureAvailability(BUILD_FEATURE)).toBe('off');
      expect(isFeatureGuideAvailable('FIXTURE_BUILD')).toBe(false);
      expect(getFeatureAvailability(RELEASED_FEATURE)).toBe('on');
      expect(isFeatureGuideAvailable('FIXTURE_RELEASED')).toBe(true);
    }
  });

  it('is off in release candidates, stable builds, source builds, and older servers omitting previewStage', () => {
    for (const reply of [
      { channel: 'rc', previewStage: 'rc' },
      { channel: 'rc' },
      { channel: 'rc', previewStage: 'nightly' },
      { channel: 'stable' },
      { channel: 'stable', previewStage: 'beta' },
      { channel: '', previewStage: 'beta' },
      { channel: '' },
      {},
    ]) {
      setVersion(reply);
      expect(getFeatureAvailability(PREVIEW_MAP)).toBe('off');
      expect(isFeatureGuideAvailable('FIXTURE_PREVIEW')).toBe(false);
      expect(getFeatureAvailability(PREVIEW_PANEL)).toBe('off');
      expect(getFeatureAvailability(BUILD_FEATURE)).toBe('off');
      expect(getFeatureAvailability(RELEASED_FEATURE)).toBe('on');
      expect(isFeatureGuideAvailable('FIXTURE_RELEASED')).toBe(true);
    }
  });

  it('follows channel and previewStage alone on a server that says it is a development build', () => {
    setVersion({ channel: 'stable', isDevelopment: true });
    expect(getFeatureAvailability(PREVIEW_MAP)).toBe('off');
    expect(getFeatureAvailability(PREVIEW_PANEL)).toBe('off');
    setVersion({ isDevelopment: true });
    expect(getFeatureAvailability(PREVIEW_MAP)).toBe('off');
    expect(getFeatureAvailability(PREVIEW_PANEL)).toBe('off');
    setVersion({ channel: 'rc', previewStage: 'rc', isDevelopment: true });
    expect(getFeatureAvailability(PREVIEW_MAP)).toBe('off');
    expect(getFeatureAvailability(PREVIEW_PANEL)).toBe('off');
    setVersion({ channel: 'rc', previewStage: 'beta', isDevelopment: true });
    expect(getFeatureAvailability(PREVIEW_MAP)).toBe('on');
    expect(getFeatureAvailability(PREVIEW_PANEL)).toBe('on');
  });

  it('is on in a page the end-to-end suite has marked, whatever the channel', () => {
    setVersion({ channel: 'stable', featureReleaseTestBuild: true });
    expect(getFeatureAvailability(PREVIEW_MAP)).toBe('on');
    expect(getFeatureAvailability(PREVIEW_PANEL)).toBe('on');
    expect(getFeatureAvailability(BUILD_FEATURE)).toBe('on');
  });

  it('waits while the version is unknown and stays off if it cannot be read', () => {
    expect(getFeatureAvailability(PREVIEW_MAP)).toBe('pending');
    expect(getFeatureGuideAvailability('FIXTURE_PREVIEW')).toBe('pending');
    expect(getFeatureAvailability(PREVIEW_PANEL)).toBe('pending');
    expect(isFeatureAvailable(PREVIEW_MAP)).toBe(false);
    expect(isFeatureAvailable(PREVIEW_PANEL)).toBe(false);

    setLastError('request failed');
    expect(getFeatureAvailability(PREVIEW_MAP)).toBe('off');
    expect(getFeatureGuideAvailability('FIXTURE_PREVIEW')).toBe('off');
    expect(getFeatureAvailability(PREVIEW_PANEL)).toBe('off');
  });

  it('keeps build-stage features off even in beta builds', () => {
    setVersion({ channel: 'rc', previewStage: 'beta' });
    expect(getFeatureAvailability(BUILD_FEATURE)).toBe('off');
    expect(isFeatureAvailable(BUILD_FEATURE)).toBe(false);
  });

  it('reacts when the version arrives', () => {
    createRoot((dispose) => {
      const state = createMemo(() => getFeatureAvailability(PREVIEW_MAP));
      expect(state()).toBe('pending');
      setVersion({ channel: 'rc', previewStage: 'beta' });
      expect(state()).toBe('on');
      setVersion({ channel: 'rc', previewStage: 'rc' });
      expect(state()).toBe('off');
      setVersion({ channel: 'stable' });
      expect(state()).toBe('off');
      dispose();
    });
  });
});

describe('production featureReleases.json schema', () => {
  it('is a valid registry object even when empty after Stage 5 cleanup', async () => {
    const actual = await vi.importActual<{ default: Record<string, unknown> }>(
      '../featureReleases.json',
    );
    expect(actual.default).toBeTruthy();
    expect(typeof actual.default).toBe('object');
    expect(Array.isArray(actual.default)).toBe(false);
    expect(productionRegistry).toBeTruthy();
    for (const [id, entry] of Object.entries(actual.default)) {
      expect(id.trim().length).toBeGreaterThan(0);
      expect(entry && typeof entry === 'object' && !Array.isArray(entry)).toBe(true);
      const record = entry as Record<string, unknown>;
      expect(typeof record.name).toBe('string');
      expect((record.name as string).trim().length).toBeGreaterThan(0);
      expect(['build', 'preview', 'released']).toContain(record.stage);
      expect(Array.isArray(record.guides)).toBe(true);
      if (Object.prototype.hasOwnProperty.call(record, 'releaseNoteNames')) {
        expect(Array.isArray(record.releaseNoteNames)).toBe(true);
        expect((record.releaseNoteNames as unknown[]).length).toBeGreaterThan(0);
      }
    }
  });
});
