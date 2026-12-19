import { describe, expect, it } from 'vitest';
import { describeUpdateHistoryFailure } from '../updateHistoryPresentation';

describe('describeUpdateHistoryFailure', () => {
  it('returns null when no error details are recorded', () => {
    expect(describeUpdateHistoryFailure({ action: 'update' })).toBeNull();
    expect(
      describeUpdateHistoryFailure({ action: 'update', error: { message: '   ' } }),
    ).toBeNull();
  });

  it('classifies interrupted attempts from error.code without guessing a stage from the prose', () => {
    const result = describeUpdateHistoryFailure({
      action: 'update',
      error: {
        code: 'interrupted',
        message:
          'Pulse stopped before this update finished, so no result was recorded. Check the version Pulse is running now and start the update again if it is still needed.',
      },
    });

    expect(result).toEqual({
      category: 'interrupted',
      label: 'Interrupted',
      message:
        'Pulse stopped before this update finished, so no result was recorded. Check the version Pulse is running now and start the update again if it is still needed.',
      details: undefined,
    });
  });

  it('provides a clear fallback message when an interrupted entry has no message text', () => {
    expect(
      describeUpdateHistoryFailure({
        action: 'rollback',
        error: { code: 'interrupted', message: '' },
      }),
    ).toEqual({
      category: 'interrupted',
      label: 'Interrupted',
      message: 'Pulse stopped before this rollback finished.',
      details: undefined,
    });
  });

  it('classifies stage-wrapped updater errors by stage wrapper rather than words inside the cause', () => {
    const cases = [
      {
        message: 'failed to create temp directory: mkdir /var/lib/pulse/tmp: permission denied',
        category: 'staging',
        label: 'Staging',
      },
      {
        message: 'failed to download update: Get https://example.test/release.tar.gz: i/o timeout',
        category: 'download',
        label: 'Download',
      },
      {
        message: 'signature verification failed: invalid minisign signature',
        category: 'signature',
        label: 'Signature check',
      },
      {
        message: 'checksum verification failed: expected abc, got def',
        category: 'checksum',
        label: 'Checksum check',
      },
      {
        message: 'failed to size update archive: unexpected EOF',
        category: 'extract',
        label: 'Extraction',
      },
      {
        message: 'failed to extract update: corrupt gzip header',
        category: 'extract',
        label: 'Extraction',
      },
      {
        message: 'new binary failed pre-install validation: exit status 1',
        category: 'validation',
        label: 'Pre-install check',
      },
      {
        message: 'failed to create backup: permission denied',
        category: 'backup',
        label: 'Backup',
      },
      {
        // Mentions "backup" in the cause, but the stage wrapper is apply.
        message: 'failed to apply update: rename failed; restored previous backup',
        category: 'apply',
        label: 'Install',
      },
    ] as const;

    for (const testCase of cases) {
      expect(
        describeUpdateHistoryFailure({
          action: 'update',
          error: { code: 'update_failed', message: testCase.message },
        }),
      ).toEqual({
        category: testCase.category,
        label: testCase.label,
        message: testCase.message,
        details: undefined,
      });
    }
  });

  it('reports disk_space when any stage hits ENOSPC, EDQUOT, or a free-space shortfall', () => {
    const messages = [
      'insufficient disk space for update extraction: needs 1.2 GiB free at /var/lib/pulse',
      'failed to create temp directory: need 765 MiB free, candidates: /var/lib/pulse',
      'failed to download update: write /tmp/pulse.tar.gz: no space left on device',
      'failed to extract update: write bin/pulse: disk quota exceeded',
    ];

    for (const message of messages) {
      const result = describeUpdateHistoryFailure({
        action: 'update',
        error: { code: 'update_failed', message },
      });
      expect(result?.category).toBe('disk_space');
      expect(result?.label).toBe('Disk space');
      expect(result?.message).toBe(message);
    }
  });

  it('preserves unstaged error messages without inventing a badge when the cause is unknown', () => {
    const result = describeUpdateHistoryFailure({
      action: 'update',
      error: {
        code: 'update_failed',
        message: 'unexpected helper exit status 2',
        details: 'stderr: signal killed',
      },
    });

    expect(result).toEqual({
      category: 'unknown',
      label: null,
      message: 'unexpected helper exit status 2',
      details: 'stderr: signal killed',
    });
  });

  it('deduplicates identical details and promotes details when message is blank', () => {
    expect(
      describeUpdateHistoryFailure({
        action: 'update',
        error: {
          message: 'checksum verification failed',
          details: 'checksum verification failed',
        },
      })?.details,
    ).toBeUndefined();

    expect(
      describeUpdateHistoryFailure({
        action: 'update',
        error: {
          message: '',
          details: 'failed to restart service',
        },
      }),
    ).toEqual({
      category: 'restart',
      label: 'Restart',
      message: 'failed to restart service',
      details: undefined,
    });
  });
});
