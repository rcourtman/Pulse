import { describe, expect, it } from 'vitest';

import {
  getDeadManPingUrlIssue,
  getDeadManPingUrlValidationError,
  MAX_DEAD_MAN_PING_URL_LENGTH,
  REDACTED_DEAD_MAN_PING_URL,
} from '../alertDeadManPresentation';

describe('alertDeadManPresentation', () => {
  it('accepts empty, redacted, public HTTPS, and LAN HTTP watchdog URLs', () => {
    expect(getDeadManPingUrlIssue('')).toBeNull();
    expect(getDeadManPingUrlIssue('   ')).toBeNull();
    expect(getDeadManPingUrlIssue(REDACTED_DEAD_MAN_PING_URL)).toBeNull();
    expect(
      getDeadManPingUrlIssue('https://hc-ping.com/11111111-2222-3333-4444-555555555555'),
    ).toBeNull();
    expect(getDeadManPingUrlIssue('  http://192.168.1.50:8000/ping/token  ')).toBeNull();
    expect(getDeadManPingUrlIssue('https://watchdog.local/ping/check-1?rid=abc')).toBeNull();
    expect(getDeadManPingUrlIssue('https://hc-ping.com/check-1#')).toBeNull();
  });

  it('suggests adding https:// when scheme is omitted for an external host', () => {
    const issue = getDeadManPingUrlIssue('hc-ping.com/11111111-2222-3333-4444-555555555555');
    expect(issue).toEqual({
      message: 'Watchdog ping URL must start with http:// or https://.',
      actionLabel: 'Add https://',
      suggestedUrl: 'https://hc-ping.com/11111111-2222-3333-4444-555555555555',
    });

    expect(getDeadManPingUrlIssue('watchdog.lan:8000/ping/token')).toEqual({
      message: 'Watchdog ping URL must start with http:// or https://.',
      actionLabel: 'Add https://',
      suggestedUrl: 'https://watchdog.lan:8000/ping/token',
    });

    // Do not suggest adding https:// for localhost/loopback targets that will still be rejected.
    expect(getDeadManPingUrlIssue('localhost:8000/ping/token')).toEqual({
      message: 'Watchdog ping URL must start with http:// or https://.',
    });
  });

  it('rejects non-HTTP schemes, embedded spaces, oversized URLs, and userinfo credentials', () => {
    expect(getDeadManPingUrlValidationError('ftp://watchdog.example.com/ping/token')).toBe(
      'Watchdog ping URL must use http:// or https://.',
    );
    expect(getDeadManPingUrlValidationError('https://hc-ping.com/check 123')).toBe(
      'Watchdog ping URL must not contain spaces or line breaks.',
    );
    expect(
      getDeadManPingUrlValidationError(
        `https://hc-ping.com/${'a'.repeat(MAX_DEAD_MAN_PING_URL_LENGTH)}`,
      ),
    ).toBe(`Watchdog ping URL cannot exceed ${MAX_DEAD_MAN_PING_URL_LENGTH} characters.`);
    expect(getDeadManPingUrlValidationError('https://user:pass@hc-ping.com/check-1')).toContain(
      'embedded credentials',
    );
    expect(getDeadManPingUrlValidationError('https://@hc-ping.com/check-1')).toContain(
      'embedded credentials',
    );
  });

  it('rejects fragments and offers a one-click removal suggestion', () => {
    expect(getDeadManPingUrlIssue('https://hc-ping.com/check-1#status')).toEqual({
      message: 'Watchdog ping URL must not include a #fragment.',
      actionLabel: 'Remove fragment',
      suggestedUrl: 'https://hc-ping.com/check-1',
    });
  });

  it('rejects localhost, loopback, unspecified, and link-local hosts', () => {
    const blocked = [
      'http://localhost:8000/ping/token',
      'http://localhost./ping/token',
      'https://watchdog.localhost/ping/token',
      'http://127.0.0.1:8000/ping/token',
      'http://127.0.1.1/ping/token',
      'http://0.0.0.0:8000/ping/token',
      'http://169.254.1.1/ping/token',
      'http://[::1]:8000/ping/token',
      'http://[::]:8000/ping/token',
      'http://[fe80::1]/ping/token',
      'http://[ff02::1]/ping/token',
      'http://[::ffff:127.0.0.1]/ping/token',
    ];
    for (const url of blocked) {
      expect(getDeadManPingUrlValidationError(url), url).toContain('different host from Pulse');
    }
  });

  it('rejects cloud metadata hostnames and addresses matching backend outbound policy', () => {
    const blocked = [
      'http://metadata.google.internal/computeMetadata/v1/',
      'https://metadata.goog./ping/token',
      'http://169.254.169.254/latest/meta-data/',
      'http://169.254.170.2/v2/credentials',
      'http://100.100.100.200/latest/meta-data/',
      'http://192.0.0.192/opc/v2/instance/',
      'http://168.63.129.16/machine',
      'http://[fd00:ec2::254]/latest/meta-data/',
      'http://[fd20:ce::254]/computeMetadata/v1/',
      'http://[::ffff:169.254.169.254]/ping',
    ];
    for (const url of blocked) {
      expect(getDeadManPingUrlValidationError(url), url).toBe(
        'Watchdog ping URL must not target a cloud metadata service.',
      );
    }
    expect(getDeadManPingUrlIssue('metadata.google.internal/ping')).toEqual({
      message: 'Watchdog ping URL must start with http:// or https://.',
    });
  });

  it('extracts valid ping URLs from pasted curl/wget snippets, quotes, and duplicate schemes', () => {
    const uuid = '11111111-2222-3333-4444-555555555555';
    expect(
      getDeadManPingUrlIssue(`curl -fsS -m 10 --retry 5 -o /dev/null https://hc-ping.com/${uuid}`),
    ).toEqual({
      message: 'Paste only the ping URL, not the full command.',
      actionLabel: 'Use URL',
      suggestedUrl: `https://hc-ping.com/${uuid}`,
    });
    expect(getDeadManPingUrlIssue(`curl -fsS "https://hc-ping.com/${uuid}/fail";`)).toEqual({
      message: 'Paste only the ping URL, not the full command.',
      actionLabel: 'Use URL',
      suggestedUrl: `https://hc-ping.com/${uuid}`,
    });
    expect(getDeadManPingUrlIssue('curl -fsS http://localhost:8000/ping/token')).toEqual({
      message: 'Watchdog ping URL must not contain spaces or line breaks.',
    });
    expect(getDeadManPingUrlIssue(`"https://hc-ping.com/${uuid}"`)).toEqual({
      message: 'Remove surrounding quotes or brackets from the watchdog ping URL.',
      actionLabel: 'Use URL',
      suggestedUrl: `https://hc-ping.com/${uuid}`,
    });
    expect(getDeadManPingUrlIssue(`<https://hc-ping.com/${uuid}>`)).toEqual({
      message: 'Remove surrounding quotes or brackets from the watchdog ping URL.',
      actionLabel: 'Use URL',
      suggestedUrl: `https://hc-ping.com/${uuid}`,
    });
    expect(getDeadManPingUrlIssue(`https://https://hc-ping.com/${uuid}`)).toEqual({
      message: 'Watchdog ping URL starts with a duplicate scheme.',
      actionLabel: 'Use URL',
      suggestedUrl: `https://hc-ping.com/${uuid}`,
    });
  });

  it('catches Healthchecks dashboard URLs, bare hc-ping.com hosts, placeholders, and UUID exit codes', () => {
    const uuid = '11111111-2222-3333-4444-555555555555';
    expect(getDeadManPingUrlIssue(`https://healthchecks.io/checks/${uuid}/details/`)).toEqual({
      message: 'Use the Healthchecks ping URL (hc-ping.com), not the web dashboard URL.',
      actionLabel: 'Use ping URL',
      suggestedUrl: `https://hc-ping.com/${uuid}`,
    });
    expect(getDeadManPingUrlIssue(`https://www.healthchecks.io/checks/${uuid}`)).toEqual({
      message: 'Use the Healthchecks ping URL (hc-ping.com), not the web dashboard URL.',
      actionLabel: 'Use ping URL',
      suggestedUrl: `https://hc-ping.com/${uuid}`,
    });
    expect(getDeadManPingUrlIssue('https://healthchecks.io/projects/abc/checks/')).toEqual({
      message: 'Use the Healthchecks ping URL (hc-ping.com), not the web dashboard URL.',
    });
    expect(getDeadManPingUrlIssue(`https://hc.example.com/checks/${uuid}/details/`)).toEqual({
      message: 'Use the check ping URL, not the Healthchecks details page URL.',
    });
    expect(getDeadManPingUrlIssue('https://hc-ping.com/')).toEqual({
      message: 'Include the check ID or slug in the hc-ping.com ping URL.',
    });
    expect(getDeadManPingUrlIssue('hc-ping.com/')).toEqual({
      message: 'Watchdog ping URL must start with http:// or https://.',
    });
    for (const placeholderUrl of [
      'https://hc-ping.com/<your-uuid>',
      'https://hc-ping.com/{uuid}',
      'https://hc-ping.com/%7Buuid%7D',
      'https://hc-ping.com/your-uuid-here',
      'https://hc-ping.com/YOUR_CHECK_ID',
      'https://<your-watchdog>/ping/token',
    ]) {
      expect(getDeadManPingUrlValidationError(placeholderUrl), placeholderUrl).toBe(
        'Replace the placeholder in the watchdog ping URL with your actual check URL.',
      );
    }
    expect(getDeadManPingUrlIssue(`https://hc-ping.com/${uuid}/0`)).toEqual({
      message:
        'Use the base success ping URL without /0. Pulse appends /fail automatically when monitoring stalls.',
      actionLabel: 'Use base URL',
      suggestedUrl: `https://hc-ping.com/${uuid}`,
    });
    expect(getDeadManPingUrlIssue(`https://hc-ping.com/${uuid}/1/?rid=7`)).toEqual({
      message:
        'Use the base success ping URL without /1. Pulse appends /fail automatically when monitoring stalls.',
      actionLabel: 'Use base URL',
      suggestedUrl: `https://hc-ping.com/${uuid}?rid=7`,
    });
    // Non-UUID numeric check IDs on self-hosted watchdogs remain valid.
    expect(getDeadManPingUrlIssue('https://watchdog.lan/ping/42')).toBeNull();
  });

  it('rejects /start, /fail, and /log endpoint suffixes including percent-encoded paths and offers base URL fix', () => {
    expect(getDeadManPingUrlIssue('https://hc-ping.com/check-1/fail')).toEqual({
      message:
        'Use the base success ping URL without /fail. Pulse appends /fail automatically when monitoring stalls.',
      actionLabel: 'Use base URL',
      suggestedUrl: 'https://hc-ping.com/check-1',
    });
    expect(getDeadManPingUrlIssue('https://hc-ping.com/check-1/START/?rid=42')).toEqual({
      message:
        'Use the base success ping URL without /start. Pulse appends /fail automatically when monitoring stalls.',
      actionLabel: 'Use base URL',
      suggestedUrl: 'https://hc-ping.com/check-1?rid=42',
    });
    expect(getDeadManPingUrlIssue('https://hc-ping.com/check-1%2Flog')).toEqual({
      message:
        'Use the base success ping URL without /log. Pulse appends /fail automatically when monitoring stalls.',
      actionLabel: 'Use base URL',
      suggestedUrl: 'https://hc-ping.com/check-1',
    });
  });
});
