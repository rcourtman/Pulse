import { describe, expect, it } from 'vitest';
import type { DockerContainerUpdateStatus } from '@/types/api';
import {
  getContainerUpdateBadgeTooltip,
  getContainerUpdateCheckedLine,
  getContainerUpdateCurrentTooltip,
  getContainerUpdateErrorTooltip,
  getUpdateButtonTooltip,
  getUpdateIconTooltip,
} from '@/components/shared/containerUpdateBadgeModel';

// The agent serves cached registry results for up to 6 hours, with the time
// the registry was actually asked (#5941). Every verdict tooltip says how old
// that check is so "Current" is not read as "checked just now".
const NOW = Date.parse('2026-12-04T18:00:00Z');
const THREE_HOURS_AGO = NOW - 3 * 3_600_000;

const status = (overrides: Partial<DockerContainerUpdateStatus> = {}) =>
  ({
    updateAvailable: false,
    currentDigest: 'sha256:0123456789abcdef',
    latestDigest: 'sha256:fedcba9876543210',
    lastChecked: THREE_HOURS_AGO,
    ...overrides,
  }) as DockerContainerUpdateStatus;

describe('getContainerUpdateCheckedLine', () => {
  it('names the age of the registry check', () => {
    expect(getContainerUpdateCheckedLine(status(), NOW)).toBe('Checked 3 hours ago');
    expect(getContainerUpdateCheckedLine(status({ lastChecked: NOW - 90_000 }), NOW)).toBe(
      'Checked 1 min ago',
    );
  });

  it('reads an ISO check time the same as epoch millis', () => {
    const iso = status({
      lastChecked: new Date(THREE_HOURS_AGO).toISOString() as unknown as number,
    });
    expect(getContainerUpdateCheckedLine(iso, NOW)).toBe('Checked 3 hours ago');
  });

  it('says nothing when no check time was reported', () => {
    expect(getContainerUpdateCheckedLine(undefined, NOW)).toBe('');
    expect(getContainerUpdateCheckedLine(status({ lastChecked: 0 }), NOW)).toBe('');
    expect(getContainerUpdateCheckedLine(status({ lastChecked: -62135596800000 }), NOW)).toBe('');
    expect(getContainerUpdateCheckedLine(status({ lastChecked: Number.NaN }), NOW)).toBe('');
    expect(
      getContainerUpdateCheckedLine(
        status({ lastChecked: '0001-01-01T00:00:00Z' as unknown as number }),
        NOW,
      ),
    ).toBe('');
    expect(
      getContainerUpdateCheckedLine(status({ lastChecked: 'never' as unknown as number }), NOW),
    ).toBe('');
  });
});

describe('verdict tooltips carry the check age', () => {
  it('appends it to the Current tooltip, with or without a digest', () => {
    expect(getContainerUpdateCurrentTooltip(status(), NOW)).toBe(
      'Image is current\nDigest: sha256:01234...\nChecked 3 hours ago',
    );
    expect(getContainerUpdateCurrentTooltip(status({ currentDigest: undefined }), NOW)).toBe(
      'Image is current\nChecked 3 hours ago',
    );
  });

  it('appends it to the failed-check tooltip', () => {
    expect(getContainerUpdateErrorTooltip(status({ error: 'registry 429' }), NOW)).toBe(
      'Update check failed: registry 429\nChecked 3 hours ago',
    );
  });

  it('appends it to the update-available badge and icon tooltips', () => {
    const available = status({ updateAvailable: true });
    expect(getContainerUpdateBadgeTooltip(available, NOW)).toBe(
      'Image update available\nCurrent: sha256:0123456789ab...\nLatest: sha256:fedcba987654...\nChecked 3 hours ago',
    );
    expect(getUpdateIconTooltip(available, NOW)).toBe(
      'Update available\nCurrent: sha256:01234...\nLatest: sha256:fedcb...\nChecked 3 hours ago',
    );
  });

  it('appends it to the idle update button, but not to action progress or outcomes', () => {
    const available = status({ updateAvailable: true });
    expect(getUpdateButtonTooltip({ state: 'idle', updateStatus: available, now: NOW })).toBe(
      'Click to review and update\nCurrent: sha256:01234...\nLatest: sha256:fedcb...\nChecked 3 hours ago',
    );
    for (const state of ['queued', 'inconclusive', 'success', 'error'] as const) {
      expect(getUpdateButtonTooltip({ state, updateStatus: available, now: NOW })).not.toContain(
        'Checked',
      );
    }
  });

  it('keeps the existing wording when the check time is unknown', () => {
    expect(getContainerUpdateCurrentTooltip(status({ lastChecked: 0 }), NOW)).toBe(
      'Image is current\nDigest: sha256:01234...',
    );
    expect(getContainerUpdateErrorTooltip(status({ lastChecked: 0, error: 'x' }), NOW)).toBe(
      'Update check failed: x',
    );
  });
});
