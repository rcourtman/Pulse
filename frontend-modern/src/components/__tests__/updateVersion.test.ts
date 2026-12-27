import { describe, expect, it } from 'vitest';
import {
  buildReleaseNotesUrl,
  formatReleaseTag,
  normalizeReleaseVersion,
} from '@/components/updateVersion';

describe('updateVersion helpers', () => {
  it('normalizes optional leading v prefixes', () => {
    expect(normalizeReleaseVersion('v5.1.0')).toBe('5.1.0');
    expect(normalizeReleaseVersion('V5.1.0')).toBe('5.1.0');
    expect(normalizeReleaseVersion('  5.1.0  ')).toBe('5.1.0');
    expect(normalizeReleaseVersion('')).toBe('');
  });

  it('formats GitHub release tags safely', () => {
    expect(formatReleaseTag('v5.1.0')).toBe('v5.1.0');
    expect(formatReleaseTag('5.1.0')).toBe('v5.1.0');
    expect(formatReleaseTag(undefined)).toBe('');
  });

  it('links to the release with the normalized version tag', () => {
    expect(buildReleaseNotesUrl('v5.1.0')).toBe(
      'https://github.com/rcourtman/Pulse/releases/tag/v5.1.0',
    );
  });
});
