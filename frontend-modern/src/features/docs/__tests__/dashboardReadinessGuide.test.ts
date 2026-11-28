import { readFileSync } from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { renderDocMarkdown } from '../docMarkdown';

const read = (file: string) => readFileSync(path.resolve(process.cwd(), '..', file), 'utf8');
const anchor = 'health-is-green-but-the-dashboard-is-stalled';
const guide = (name: string) => read(`docs/${name}.md`);
const article = (markdown: string, name: string) => {
  const element = document.createElement('article');
  element.innerHTML = renderDocMarkdown(markdown, name);
  return element;
};
// Render the real section, not an invented diagnostic page or source-code spelling.
const section = (name: string, heading: string) => {
  const markdown = guide(name).split(`### ${heading}\n`)[1]?.split('\n### ')[0];
  expect(markdown, heading).toBeDefined();
  return article(`### ${heading}\n${markdown}`, name);
};
const text = (node: Element) => node.textContent!.replace(/\s+/g, ' ').trim();
const stalled = () => section('TROUBLESHOOTING', 'Health is green but the dashboard is stalled');

describe('dashboard readiness guidance', () => {
  it('offers a real symptom entry and working two-way API links', () => {
    const entry = guide('TROUBLESHOOTING').split('\n## ⚡ Quick Fixes')[0];
    const rendered = article(entry, 'TROUBLESHOOTING');
    const links = rendered.querySelectorAll(`a[href="#${anchor}"]`);
    expect(links).toHaveLength(1);
    expect(text(links[0].closest('li')!)).toMatch(/Connecting to Pulse.*stops updating/);
    expect(stalled().querySelector(`#${anchor}`)?.tagName).toBe('H3');
    expect(stalled().querySelector('a[href="/docs/API#system-health"]')).not.toBeNull();
    const health = section('API', 'System Health');
    expect(health.querySelector('#system-health')?.tagName).toBe('H3');
    const guideLink = health.querySelector(`a[href="/docs/TROUBLESHOOTING#${anchor}"]`);
    expect(guideLink?.textContent).toBe('stalled-dashboard guidance');
    expect(guideLink!.compareDocumentPosition(health.querySelector('pre')!)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
  });

  it('separates public liveness and dependency presence from usable dashboard delivery', () => {
    const health = section('API', 'System Health');
    const copy = text(health);
    expect(copy).toMatch(/GET \/api\/health.*HEAD/);
    expect(copy).toMatch(/Public.*200.*503/);
    expect(copy).toMatch(/Liveness is not readiness/);
    expect(copy).toMatch(
      /container health badge.*does not prove login.*polling.*dashboard updates.*notification/,
    );
    expect(copy).toMatch(/websocket: true.*upgrade or a welcome message.*not prove initial state/);
    const example = JSON.parse(health.querySelector('pre code')!.textContent!);
    expect(example.dependencies).toEqual({ monitor: true, scheduler: true, websocket: true });
    expect(example.status).toBe('healthy');
    expect(example).not.toHaveProperty('websocketStateStalled');
  });

  it('keeps connection, authentication, initial state and advancing readings distinct', () => {
    const rendered = stalled();
    const rows = [...rendered.querySelectorAll('tbody tr')];
    expect(rows).toHaveLength(3);
    expect(text(rows[0])).toMatch(/page does not open.*another address, proxy or earlier time/);
    expect(text(rows[1])).toMatch(
      /Sign-in succeeds.*Authentication worked.*does not establish receipt of initial state/,
    );
    expect(text(rows[1])).toMatch(
      /does not identify a lock owner.*proxy, browser-cache or credential fault/,
    );
    expect(text(rows[2])).toMatch(/readings stop advancing.*collection or delivery continues/);
    expect(text(rows[2])).toMatch(/current value.*retained value.*stored History/);
    expect(rendered.querySelector('a[href="/docs/FAQ#no-data-showing"]')).not.toBeNull();
    expect(
      rendered.querySelector('a[href="/docs/INSTALL#installation-did-not-reach-a-usable-server"]'),
    ).not.toBeNull();
    expect(rendered.querySelector('a[href="#connection-refused"]')).not.toBeNull();
  });

  it('keeps failed proxy upgrades separate from accepted transport without state', () => {
    const proxy = section('REVERSE_PROXY', 'Other Issues');
    expect(proxy.querySelector(`a[href="/docs/TROUBLESHOOTING#${anchor}"]`)).not.toBeNull();
    expect(text(proxy)).toMatch(/already-observed upgrade failed.*Upgrade.*Connection/);
    expect(text(proxy)).toMatch(
      /HTTP 101 or welcome message without subsequent state is a different failure/,
    );
    expect(text(proxy)).toMatch(/changing those headers is not an established remedy/);
    expect(text(proxy)).toMatch(/Keep authentication, TLS and origin checks enabled/);
    expect(text(proxy)).toMatch(/do not expose the backend to test a bypass/);
    expect(read('frontend-modern/public/docs/REVERSE_PROXY.md')).toBe(guide('REVERSE_PROXY'));
  });

  it('explains what to share from an existing stall observation without treating absence as readiness', () => {
    const rendered = stalled();
    const evidence = [...rendered.querySelectorAll('p')].find((paragraph) =>
      paragraph.textContent?.includes('Already have a health response?'),
    );
    expect(evidence).toBeDefined();
    expect(text(evidence!)).toMatch(
      /saved GET \/api\/health response from the same server during the failure/,
    );
    expect([...evidence!.querySelectorAll('code')].map((node) => node.textContent)).toEqual([
      'GET /api/health',
      'websocketStateStalled: true',
    ]);
    expect(text(evidence!)).toMatch(/only that flag and when you saw it, not the full response/);
    expect(text(evidence!)).toMatch(
      /standalone Pulse.*at least 30 seconds.*clears when the slot is released/,
    );
    expect(text(evidence!)).toMatch(
      /Hosted and multi-workspace servers omit it.*missing flag does not prove the dashboard was ready/,
    );
  });

  it('documents the Updates stalled and Waiting for data header badges across Help guides', () => {
    const health = text(section('API', 'System Health'));
    expect(health).toMatch(
      /poll GET \/api\/health \(cache: 'no-store'\) every 30 seconds while connected with initial data \(15 seconds while waiting for the first snapshot or disconnected, 5 seconds while reconnecting\)/,
    );
    expect(health).toMatch(
      /replaces Connected \(or Waiting for data, Sync reconnecting, or Backend healthy\) with an amber Updates stalled badge \(Backend is reachable, but live dashboard state updates are stalled\.\)/,
    );
    expect(health).toMatch(/clearing automatically once the flag clears/);
    expect(health).toMatch(
      /green Connected badge \(Live updates are connected\. Source readings may be older\.\) still does not prove fresh polling, applied agent reports, or alert evaluation/,
    );

    const proxy = text(section('REVERSE_PROXY', 'Other Issues'));
    expect(proxy).toMatch(/"Waiting for data", "Updates stalled"/);
    expect(proxy).toMatch(
      /Waiting for data means the WebSocket connected before the first dashboard snapshot arrived/,
    );
    expect(proxy).toMatch(
      /amber Updates stalled badge means GET \/api\/health reported websocketStateStalled: true \(Backend is reachable, but live dashboard state updates are stalled\.\)/,
    );
    expect(proxy).toMatch(/Neither is fixed by changing proxy headers/);

    const faq = text(section('FAQ', 'No data showing?'));
    expect(faq).toMatch(
      /Dashboard header connection badge:.*GET \/api\/health.*websocketStateStalled: true.*amber Updates stalled badge \(Backend is reachable, but live dashboard state updates are stalled\.\) on both desktop and phones/,
    );
    expect(faq).toMatch(
      /Waiting for data means the WebSocket connected before the first dashboard snapshot arrived/,
    );
    expect(faq).toMatch(
      /Hosted and multi-workspace servers omit websocketStateStalled, and even a green Connected badge \(Live updates are connected\. Source readings may be older\.\) does not prove/,
    );

    const upgradeSection = guide('UPGRADE_v6')
      .split('## Post-Upgrade Checklist\n')[1]
      ?.split('\n### ')[0];
    expect(upgradeSection).toBeDefined();
    const upgrade = text(article(`## Post-Upgrade Checklist\n${upgradeSection}`, 'UPGRADE_v6'));
    expect(upgrade).toMatch(
      /amber Updates stalled badge in the header means GET \/api\/health reported websocketStateStalled: true on a standalone server/,
    );
    expect(upgrade).toMatch(
      /Waiting for data means the WebSocket connected before the first snapshot arrived/,
    );

    const alertingSection = guide('ALERTING').split('## Detect an outage of Pulse itself\n')[1];
    expect(alertingSection).toBeDefined();
    const alerting = text(
      article(`## Detect an outage of Pulse itself\n${alertingSection}`, 'ALERTING'),
    );
    expect(alerting).toMatch(
      /\/api\/health can also report websocketStateStalled: true \(which surfaces an amber Updates stalled warning in the dashboard header\)/,
    );
  });

  it('uses existing evidence without extra probes, reset advice or credential-bearing exports', () => {
    const rendered = stalled();
    const copy = text(rendered);
    expect(rendered.querySelector('pre')).toBeNull();
    expect(copy).toMatch(/original failure, not a new diagnostic run/);
    expect(copy).toMatch(/when already available/);
    expect(copy).toMatch(
      /cookies, headers, query values, WebSocket frames, full responses.*exports private/,
    );
    expect(copy).toMatch(/do not use Copy as cURL/);
    expect(copy).toMatch(/unavailable observation is unknown, not success/);
    expect(copy).toMatch(
      /Do not restart, reinstall, clear browser storage, sign out, bypass the proxy, disable TLS or run Diagnostics/,
    );
    expect(copy).toMatch(
      /Do not send repeated state requests, induce a freeze or take a process-terminating dump/,
    );
    expect(copy).toMatch(/Preserve existing configuration, credentials and logs/);
    expect(copy).toMatch(/guidance is not a runtime fix/);
    expect(rendered.querySelector('a[href="#-getting-help"]')).not.toBeNull();
    for (const name of ['API', 'TROUBLESHOOTING', 'FAQ', 'UPGRADE_v6', 'ALERTING']) {
      expect(read(`frontend-modern/public/docs/${name}.md`)).toBe(guide(name));
    }
  });
});
