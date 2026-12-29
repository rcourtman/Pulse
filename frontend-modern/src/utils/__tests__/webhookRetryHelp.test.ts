import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

import { renderDocMarkdown } from '@/features/docs/docMarkdown';
import { createGuideFixture } from '@/features/docs/__tests__/guideFixture';

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../..');
const read = (relative: string): string => readFileSync(path.join(repoRoot, relative), 'utf8');
const article = createGuideFixture((name: string) => read(`docs/${name}.md`));
const text = (element: Element): string => element.textContent!.replace(/\s+/g, ' ').trim();
let cachedRetryText: string | null = null;
const retryText = (): string => {
  if (cachedRetryText !== null) return cachedRetryText;
  const webhooksDoc = read('docs/WEBHOOKS.md');
  const start = webhooksDoc.indexOf('### Retries and retained failures');
  const end = webhooksDoc.indexOf('### Correlation and signatures');
  const element = document.createElement('article');
  element.innerHTML = renderDocMarkdown(webhooksDoc.slice(start, end), 'WEBHOOKS');
  cachedRetryText = text(element);
  return cachedRetryText;
};
let cachedRecoveryText: string | null = null;
const recoveryText = (): string => {
  if (cachedRecoveryText !== null) return cachedRecoveryText;
  const guide = read('docs/TROUBLESHOOTING.md');
  const element = document.createElement('article');
  element.innerHTML = renderDocMarkdown(
    guide.split('#### Recover retained delivery failures')[1].split('#### Emails not sending')[0],
    'TROUBLESHOOTING',
  );
  cachedRecoveryText = text(element);
  return cachedRecoveryText;
};

describe('webhook retry help', () => {
  it('ships the exact tested retry and recovery guidance', () => {
    for (const name of ['WEBHOOKS', 'TROUBLESHOOTING']) {
      expect(read(`frontend-modern/public/docs/${name}.md`)).toBe(read(`docs/${name}.md`));
    }
  });

  it('counts the initial normal queued attempt without promising extra transport retries', () => {
    expect(retryText()).toContain('Normal queued firing and recovery webhooks');
    expect(retryText()).toContain(
      'up to eight queue delivery attempts, including the initial attempt',
    );
    expect(retryText()).toContain('three attempts before v6.12.0');
    expect(retryText()).toContain('Some failures stop sooner.');
    expect(retryText()).toContain('There is no separate HTTP retry loop or guarantee of delivery.');
  });

  it('explains that a bounded provider cooldown changes the wait, not the budget', () => {
    const retry = retryText();
    expect(retry).toContain(
      'For HTTP 429 or 503, a usable Retry-After can extend the usual wait up to 15 minutes.',
    );
    expect(retry).toContain('It cannot shorten the wait or add attempts.');
  });

  it('separates terminal request failures, temporary HTTP exceptions and TLS repair', () => {
    const table = [...article('WEBHOOKS').querySelectorAll('table')].find((element) =>
      text(element).startsWith('Observed failure Automatic queue behaviour'),
    );
    expect(table, 'retry policy must be a readable two-column table').toBeDefined();
    const rows = [...table!.querySelectorAll('tbody tr')].map((row) =>
      [...row.querySelectorAll('td')].map(text),
    );
    expect(rows).toEqual([
      [
        'Authentication, configuration or rejected request (most HTTP 4xx, including 400, 401 and 403)',
        'No automatic retry of the same request. Pulse keeps the failure unless it splits a rejected group as described below.',
      ],
      [
        'HTTP 408, 421, 423, 425 or 429; HTTP 5xx; connectivity or unknown failure',
        'Can retry with backoff while the saved attempt budget remains; exhaustion retains a terminal failure.',
      ],
      [
        'TLS failure (certificate trust, expiry, hostname or HTTP-on-HTTPS mismatch)',
        'Stops as soon as this failure is classified, even with attempts left. Retains the delivery as a terminal failure. Fix the server certificate or TLS settings rather than retrying, and do not disable verification.',
      ],
    ]);
  });

  it('explains that a rejected group is split so its other alerts still go out', () => {
    const retry = retryText();
    expect(retry).toContain('rejects a grouped webhook with HTTP 400, 413 or 422');
    expect(retry).toContain('Pulse splits the group and sends the smaller parts');
    expect(retry).toContain('A rejected single alert stops immediately.');
    expect(retry).toContain(
      'After eight splits across the original group, any part still rejected stops as a terminal failure',
    );
    const guide = article('WEBHOOKS');
    const link = guide.querySelector(
      '#telegram-formatting-and-long-messages ~ p a[data-doc-link][href="/docs/WEBHOOKS#retries-and-retained-failures"]',
    );
    expect(link?.textContent).toBe('Pulse can split a rejected group');
  });

  it('bounds automatic recovery to recent retryable failures on the same destination', () => {
    const retry = retryText();
    expect(retry).toContain('exact same saved destination configuration');
    expect(retry).toContain('up to 25 recent (24-hour) retryable retained failures');
    expect(retry).toContain('five-minute cooldown per destination');
    expect(retry).toContain(
      'Authentication, configuration, rejected and TLS failures, edited destinations, rehearsals and deliveries older than 24 hours are not automatically re-queued',
    );
    expect(retry).toContain('A successful Test does not trigger this recovery either');
  });

  it('distinguishes terminal failure from success, history removal and held delivery', () => {
    expect(retryText()).toContain('A terminal failure means no further automatic retry');
    expect(retryText()).toContain(
      'It does not confirm delivery. Pulse keeps the attempt in Alerts → Notifications.',
    );
    expect(retryText()).toContain('destination, timestamp, failure class and HTTP status');
    expect(retryText()).toContain('A pending or held delivery is not a terminal failure');
    expect(retryText()).toContain(
      'There is no fixed delivery deadline promised by the attempt count',
    );
  });

  it('does not let a settings Test or blind batch retry stand in for saved delivery acceptance', () => {
    expect(retryText()).toContain('all retained terminal failures, not just one webhook');
    expect(retryText()).toContain('keeps their original destination settings');
    expect(retryText()).toContain(
      'A successful Test uses current settings and does not validate or resend those saved deliveries',
    );
    expect(retryText()).toContain('Do not repeat tests or batch retries to diagnose rate limiting');
    expect(retryText()).toContain(
      'A receiver can see a duplicate if an earlier request was accepted but Pulse did not receive its response',
    );
  });

  it('explains an unused retry budget at the recovery entry point', () => {
    expect(recoveryText()).toContain(
      'Authentication, configuration, rejected, and TLS failures stop automatic retries as soon as they are classified, even with attempts left',
    );
    expect(recoveryText()).toContain('Waiting will not resend these messages.');
    // Preserve the existing operator safety constraints rather than suggesting
    // that changing a credential silently rewrites an old delivery.
    expect(recoveryText()).toContain('does not replace that saved configuration');
    expect(recoveryText()).toContain('Filters do not limit either action.');
    expect(recoveryText()).toContain('retries all stopped deliveries with their original settings');
    expect(recoveryText()).toContain('If unsure, leave the failures in place');
    expect(recoveryText()).toContain('Do not delete notification_queue.db');
  });

  it('routes recovery and retry links to actual shipped sections', () => {
    const cases = [
      [
        'WEBHOOKS',
        'TROUBLESHOOTING',
        'recover-retained-delivery-failures',
        'retained-failure recovery',
      ],
      ['TROUBLESHOOTING', 'WEBHOOKS', 'retries-and-retained-failures', 'webhook retry limits'],
    ];
    for (const [from, to, fragment, label] of cases) {
      const link = [...article(from).querySelectorAll(`a[href="/docs/${to}#${fragment}"]`)].find(
        (candidate) => candidate.textContent === label,
      );
      expect(link?.textContent).toBe(label);
      expect(link?.hasAttribute('data-doc-link')).toBe(true);
      expect(article(to).querySelector(`[id="${fragment}"]`)).not.toBeNull();
    }
    const link = article('WEBHOOKS').querySelector(
      'a[href="#receiver-correlation-and-deduplication"]',
    );
    expect(link).not.toBeNull();
    expect(
      article('WEBHOOKS').querySelector('#receiver-correlation-and-deduplication'),
    ).not.toBeNull();
  });
});
