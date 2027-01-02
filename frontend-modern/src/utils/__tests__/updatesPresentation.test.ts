import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  getUpdateCheckActionLabel,
  formatUpdateReleaseDate,
  getUpdateAvailabilityHeading,
  getUpdateAvailabilityState,
  getUpdatePreparationDescription,
  getAheadOfStableDescription,
  getUpdateCheckNotice,
  getUpdateBuildBadges,
  getUpdateCheckedLabel,
  getUpdateCheckModeLabel,
  getUpdatePrimaryStatusLabel,
  getUpdateReviewLabel,
  getAutoUpdateControlState,
  isDockerPullStep,
  needsDockerDataMove,
  UPDATES_PANEL_COPY,
} from '../updatesPresentation';

describe('updatesPresentation', () => {
  it('reserves ready for an automatic offer that passed its checks', () => {
    const automatic = {
      canAutoUpdate: true,
      readiness: { status: 'ready' as const, summary: 'Ready', checks: [] },
    };
    expect(getUpdateReviewLabel(null)).toBe('Check required');
    expect(getUpdateReviewLabel(automatic)).toBeNull();
    expect(getUpdateReviewLabel({ ...automatic, canAutoUpdate: false })).toBe('Manual steps');
    for (const status of ['warning', 'blocked'] as const) {
      const check = {
        id: 'container-data-persistence',
        status,
        title: 'Data',
        summary: 'Move first',
      };
      const readiness = { ...automatic.readiness, checks: [check] };
      expect(getUpdateReviewLabel({ ...automatic, readiness })).toBe('Move data first');
      check.id = 'agent-token-scopes';
      expect(getUpdateReviewLabel({ ...automatic, readiness })).toBe('Review checks');
    }
  });

  it('holds Docker replacement only when an active storage risk needs attention', () => {
    const check = {
      id: 'container-data-persistence',
      title: 'Container data persistence',
      summary: 'Store the data on a persistent volume.',
    };
    expect(needsDockerDataMove({ ...check, status: 'warning' })).toBe(true);
    expect(needsDockerDataMove({ ...check, status: 'blocked' })).toBe(true);
    expect(needsDockerDataMove({ ...check, status: 'pass' })).toBe(false);
    expect(needsDockerDataMove({ ...check, id: 'agent-continuity', status: 'warning' })).toBe(
      false,
    );
  });

  it('only makes the first pull step in a Docker plan copyable', () => {
    const pull = "docker pull 'registry.example/pulse:6.11.0'";
    expect(isDockerPullStep(pull, 0)).toBe(true);
    expect(isDockerPullStep(pull, 1)).toBe(false);
    expect(isDockerPullStep('Use the image from the existing deployment.', 0)).toBe(false);
    expect(isDockerPullStep('docker compose up -d', 0)).toBe(false);
  });

  it('returns canonical build badges', () => {
    expect(
      getUpdateBuildBadges({ isDevelopment: true, isDocker: true, isSourceBuild: true }).map(
        (badge) => badge.label,
      ),
    ).toEqual(['Development', 'Docker', 'Source']);
  });

  it('returns canonical updates panel framing copy', () => {
    expect(UPDATES_PANEL_COPY.title).toBe('Updates');
    expect(UPDATES_PANEL_COPY.autoUpdateTitle).toBe('Automatic Updates');
    expect(UPDATES_PANEL_COPY.autoUpdateDescription).toContain('stable releases');
    expect(UPDATES_PANEL_COPY.autoUpdatePreviewDescription).toContain('Preview builds');
    expect(UPDATES_PANEL_COPY.previewChannelTitle).toBe('Preview channel selected');
    expect(UPDATES_PANEL_COPY.autoUpdateScheduleNote).toContain('stable releases');
    expect(UPDATES_PANEL_COPY.autoUpdatePreviewScheduleNote).toContain('Preview and newer stable');
  });

  it('returns canonical update status copy', () => {
    expect(getUpdateAvailabilityHeading(true)).toBe('Available');
    expect(getUpdateAvailabilityHeading(false)).toBe('Status');
    expect(getUpdatePrimaryStatusLabel('available')).toBe('Update Ready');
    expect(getUpdatePrimaryStatusLabel('up_to_date')).toBe('Up to date');
    expect(getUpdatePrimaryStatusLabel('source')).toBe('Source build');
    expect(getUpdatePrimaryStatusLabel('preparing')).toBe('Update is still being prepared');
    expect(getUpdatePrimaryStatusLabel('unavailable')).toBe('Could not confirm update status');
    expect(getUpdatePrimaryStatusLabel('not_checked')).toBe('Not checked yet');
    expect(getUpdateCheckModeLabel(true)).toBe('Auto-check enabled');
    expect(getUpdateCheckModeLabel(false)).toBe('Manual checks only');
    expect(getUpdateCheckModeLabel(true, true)).toBe('Release updates disabled');
    expect(getUpdateCheckActionLabel(true)).toBe('Checking...');
    expect(getUpdateCheckActionLabel(false)).toBe('Check Now');
  });

  it('distinguishes delivery preparation, verified currency and unknown checks', () => {
    const info = {
      available: false,
      availability: 'preparing',
      preparingVersion: '6.8.0-rc.2',
    } as import('@/api/updates').UpdateInfo;
    expect(getUpdateAvailabilityState(info)).toBe('preparing');
    expect(getUpdatePreparationDescription(info)).toContain('Version 6.8.0-rc.2 has been released');
    expect(getUpdateCheckNotice(info)).toEqual({
      tone: 'info',
      message: 'Update is still being prepared',
    });
    expect(
      getUpdateAvailabilityState({ ...info, available: true, availability: 'available' }),
    ).toBe('available');
    expect(
      getUpdateCheckNotice({ ...info, available: true, availability: 'available' }),
    ).toBeUndefined();
    const current = {
      ...info,
      availability: 'up_to_date',
      preparingVersion: undefined,
    } as import('@/api/updates').UpdateInfo;
    expect(getUpdateAvailabilityState(current)).toBe('up_to_date');
    expect(getUpdateCheckNotice(current)?.tone).toBe('success');
    expect(getUpdateAvailabilityState(current, { error: 'network down' })).toBe('unavailable');
    expect(getUpdateAvailabilityState(current, { checking: true })).toBe('checking');
    expect(getUpdateAvailabilityState({ ...current, availability: undefined })).toBe('unavailable');
    expect(getUpdateAvailabilityState({ ...current, warning: 'Activation required' })).toBe(
      'unavailable',
    );
    expect(getUpdateAvailabilityState(null)).toBe('not_checked');
    expect(getUpdateAvailabilityState(current, { sourceBuild: true })).toBe('source');
  });

  it('says a preview is ahead of stable instead of up to date', () => {
    const ahead = {
      available: false,
      availability: 'up_to_date',
      currentVersion: '6.12.0-beta.1',
      latestVersion: '6.11.1',
      isPrerelease: false,
    } as import('@/api/updates').UpdateInfo;
    expect(getUpdateAvailabilityState(ahead)).toBe('ahead_of_stable');
    expect(getUpdatePrimaryStatusLabel('ahead_of_stable')).toBe('Ahead of stable');
    expect(getUpdateCheckNotice(ahead)).toEqual({
      tone: 'info',
      message: 'You are ahead of the latest stable version, 6.11.1',
    });
    const onStable = getAheadOfStableDescription(ahead, 'stable');
    expect(onStable).toContain('The latest stable version is 6.11.1');
    expect(onStable).toContain('6.12.0-beta.1');
    expect(onStable).toContain('choose Preview');
    const onPreview = getAheadOfStableDescription(ahead, 'rc');
    expect(onPreview).toContain('The latest stable version is 6.11.1');
    expect(onPreview).not.toContain('choose Preview');
  });

  it('claims ahead of stable only for a confirmed older stable release', () => {
    const base = {
      available: false,
      availability: 'up_to_date',
      currentVersion: '6.12.0-beta.1',
      latestVersion: '6.11.1',
      isPrerelease: false,
    } as import('@/api/updates').UpdateInfo;
    const state = (change: Partial<import('@/api/updates').UpdateInfo>) =>
      getUpdateAvailabilityState({ ...base, ...change });
    expect(state({ currentVersion: '6.11.1' })).toBe('up_to_date');
    expect(state({ latestVersion: '6.12.0-beta.1', isPrerelease: true })).toBe('up_to_date');
    expect(state({ latestVersion: '6.12.0-beta.1' })).toBe('up_to_date');
    expect(state({ latestVersion: '' })).toBe('up_to_date');
    expect(state({ available: true, availability: 'available' })).toBe('available');
    expect(state({ availability: 'unavailable' })).toBe('unavailable');
    expect(state({ availability: 'preparing', preparingVersion: '6.12.0' })).toBe('preparing');
    expect(
      getAheadOfStableDescription({ ...base, currentVersion: '6.11.1' }, 'stable'),
    ).toBeUndefined();
    expect(getAheadOfStableDescription(null, 'stable')).toBeUndefined();
  });

  describe('getUpdateCheckedLabel', () => {
    afterEach(() => {
      vi.useRealTimers();
    });

    it('labels a missing or unset check as not checked', () => {
      expect(getUpdateCheckedLabel(null)).toBe('Not checked yet');
      expect(getUpdateCheckedLabel(undefined)).toBe('Not checked yet');
      expect(getUpdateCheckedLabel(0)).toBe('Not checked yet');
    });

    it('does not call a failed check unchecked, and keeps the age of an earlier good one', () => {
      const checkedAt = Date.parse('2026-10-11T04:00:00Z');
      expect(getUpdateCheckedLabel(null, checkedAt, true)).toBe('');
      expect(getUpdateCheckedLabel(checkedAt, checkedAt + 60_000, true)).toBe('Checked 1 min ago');
    });

    it('states the age of the check the verdict came from', () => {
      vi.useFakeTimers();
      vi.setSystemTime(new Date('2026-08-10T12:00:00Z'));
      expect(getUpdateCheckedLabel(new Date('2026-08-10T09:00:00Z').getTime())).toBe(
        'Checked 3 hours ago',
      );
      expect(getUpdateCheckedLabel(new Date('2026-08-10T11:59:30Z').getTime())).toBe(
        'Checked 30s ago',
      );
      expect(getUpdateCheckedLabel(new Date('2026-08-09T11:00:00Z').getTime())).toBe(
        'Checked 1 day ago',
      );
    });

    it('measures a held check from the supplied presentation clock', () => {
      const checkedAt = Date.parse('2026-10-11T04:00:00Z');
      expect(getUpdateCheckedLabel(checkedAt, checkedAt + 60_000)).toBe('Checked 1 min ago');
      expect(getUpdateCheckedLabel(checkedAt, checkedAt + 120_000)).toBe('Checked 2 mins ago');
      expect(getUpdateCheckedLabel(checkedAt, checkedAt - 60_000)).toBe('Checked 0s ago');
      expect(getUpdateCheckedLabel(null, checkedAt)).toBe('Not checked yet');
      expect(getUpdateCheckedLabel(NaN, checkedAt)).toBe('Not checked yet');
    });
  });
});

it('omits unknown and invalid release dates while formatting known dates', () => {
  for (const value of [undefined, '', '0001-01-01T00:00:00Z', 'invalid']) {
    expect(formatUpdateReleaseDate(value)).toBeUndefined();
  }
  const date = '2026-09-10T14:06:01Z';
  expect(formatUpdateReleaseDate(date)).toBe(new Date(date).toLocaleDateString());
});

describe('getAutoUpdateControlState', () => {
  it('supports activated Pulse Pro in-app overnight updates on Stable and Preview', () => {
    const cap = { supported: true, previewSupported: true, mechanism: 'in_app' as const };
    const stable = getAutoUpdateControlState({
      channel: 'stable',
      isProRuntime: true,
      capability: cap,
    });
    expect(stable.supported).toBe(true);
    expect(stable.disabledReason).toBeNull();
    expect(stable.scheduleNote).toBe(UPDATES_PANEL_COPY.autoUpdateProScheduleNote);

    const preview = getAutoUpdateControlState({
      channel: 'rc',
      isProRuntime: true,
      capability: cap,
    });
    expect(preview.supported).toBe(true);
    expect(preview.disabledReason).toBeNull();
    expect(preview.scheduleNote).toBe(UPDATES_PANEL_COPY.autoUpdateProPreviewScheduleNote);
  });

  it('explains env veto, unactivated Pro license, and non-writable binary directory', () => {
    expect(
      getAutoUpdateControlState({
        channel: 'stable',
        capability: { supported: true, previewSupported: true, mechanism: 'in_app' },
        envLocked: true,
      }),
    ).toMatchObject({
      supported: false,
      disabledReason: UPDATES_PANEL_COPY.autoUpdateUnsupportedEnvDisabled,
    });

    expect(
      getAutoUpdateControlState({
        channel: 'stable',
        capability: {
          supported: false,
          previewSupported: false,
          mechanism: 'in_app',
          reason: 'pro_not_activated',
        },
      }),
    ).toMatchObject({
      supported: false,
      disabledReason: UPDATES_PANEL_COPY.autoUpdateUnsupportedProNotActivated,
    });

    expect(
      getAutoUpdateControlState({
        channel: 'stable',
        capability: {
          supported: false,
          previewSupported: false,
          mechanism: 'in_app',
          reason: 'binary_not_writable',
        },
      }),
    ).toMatchObject({
      supported: false,
      disabledReason: UPDATES_PANEL_COPY.autoUpdateUnsupportedBinaryNotWritable,
    });
  });
});
