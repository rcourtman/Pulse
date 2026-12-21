import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { createGuideFixture } from './guideFixture';

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../../..');

const renderGuide = createGuideFixture((name: string) => {
  const input = process.env[`PULSE_${name}_GUIDE_TEST_INPUT`];
  const source = readFileSync(
    input ?? path.join(repoRoot, 'frontend-modern/public/docs', `${name}.md`),
    'utf8',
  );
  return source;
});

function section(id: string): HTMLElement {
  const heading = renderGuide('FAQ').querySelector(`#${id}`);
  expect(heading).not.toBeNull();
  const result = document.createElement('section');
  for (let next = heading!.nextElementSibling; next; next = next.nextElementSibling) {
    if (/^H[1-6]$/.test(next.tagName)) break;
    result.appendChild(next.cloneNode(true));
  }
  return result;
}

const prose = (element: HTMLElement): string =>
  (element.textContent ?? '').replace(/\s+/g, ' ').trim();

const dashboardChecks =
  'a[href="/docs/TROUBLESHOOTING#health-is-green-but-the-dashboard-is-stalled"]';

describe('shipped missing-data FAQ', { timeout: 15_000 }, () => {
  it('separates missing navigation, current readings and stored History', () => {
    const rows = section('no-data-showing').querySelectorAll('tbody tr');
    expect(rows).toHaveLength(3);
    expect(prose(rows[0] as HTMLElement)).toContain('Whole page or resource');
    expect(prose(rows[0] as HTMLElement)).toContain('platform page, not just Machines');
    expect(prose(rows[1] as HTMLElement)).toContain('during ordinary polling');
    expect(prose(rows[1] as HTMLElement)).toContain('particular missing reading');
    expect(prose(rows[2] as HTMLElement)).toContain('selected resource and time range');
    expect(prose(rows[2] as HTMLElement)).toContain('samples were stored for that chart');
  });

  it('does not mistake connection liveness or a successful test for fresh metrics', () => {
    const text = prose(section('no-data-showing'));
    expect(text).toContain('Last seen or successful Test Connection');
    expect(text).toContain('does not prove that every reading is fresh');
    expect(text).toContain('Missing or unavailable is not zero');
    expect(text).toContain('access error, not on a missing chart alone');
  });

  it('routes a first-snapshot wait affecting both browsers to dashboard delivery checks', () => {
    const element = section('no-data-showing');
    const waiting = [...element.querySelectorAll('p')].find((paragraph) =>
      prose(paragraph).startsWith('Waiting for data?'),
    );
    expect(waiting).toBeDefined();
    expect(prose(waiting!)).toContain('If both are waiting');
    expect(waiting!.querySelector(dashboardChecks)).not.toBeNull();
  });

  it('routes a shared collection gap before asking readers to check individual sources', () => {
    const element = section('no-data-showing');
    const text = prose(element);
    expect(text).toContain('History for a resource Pulse polls through its platform API');
    expect(text).toContain('Seen time in Machines for a host that uses a Pulse agent');
    expect(text).toContain('their usual poll and report intervals and any retry delays');
    expect(text).toContain('does not tell you whether alert rules ran');

    const sharedGap = [...element.querySelectorAll('p')].find((paragraph) =>
      prose(paragraph).startsWith('If neither time advances'),
    );
    expect(sharedGap).toBeDefined();
    const link = sharedGap!.querySelector(dashboardChecks);
    expect(link?.textContent).toBe('stalled-dashboard checks');
    expect(link!.compareDocumentPosition(element.querySelector('table')!)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
  });

  it('routes each symptom to a real heading in a shipped guide', () => {
    const missingData = section('no-data-showing');
    const connectionRefused = section('connection-refused');
    const links = [missingData, connectionRefused].flatMap((element) => [
      ...element.querySelectorAll('a[href]'),
    ]);
    // Require the known recovery routes, but validate new links rather than
    // making additions to the guides fail an unrelated count assertion.
    expect(
      missingData.querySelector('a[href="/docs/KUBERNETES#stale-kubernetes-readings"]'),
    ).not.toBeNull();
    expect(
      missingData.querySelector('a[href="/docs/RECOVERY#stale-proxmox-backup-telemetry"]'),
    ).not.toBeNull();
    expect(
      missingData.querySelector(
        'a[href="/docs/PBS#stale-pbs-readings-and-unread-datastore-capacity"]',
      ),
    ).not.toBeNull();
    expect(
      missingData.querySelector(
        'a[href="/docs/TROUBLESHOOTING#replication-jobs-are-pending-stale-or-missing"]',
      ),
    ).not.toBeNull();
    expect(
      missingData.querySelector('a[href="/docs/RECOVERY#proxmox-replication-freshness"]'),
    ).not.toBeNull();
    expect(
      connectionRefused.querySelector('a[href="/docs/TROUBLESHOOTING#connection-refused"]'),
    ).not.toBeNull();
    const renderedGuides = new Map<string, HTMLElement>();
    for (const link of links) {
      const href = link.getAttribute('href')!;
      const match = /^\/docs\/([^#]+)(#.+)$/.exec(href);
      expect(match, href).not.toBeNull();
      const guideName = match![1];
      let guide = renderedGuides.get(guideName);
      if (!guide) {
        guide = renderGuide(guideName);
        renderedGuides.set(guideName, guide);
      }
      expect(guide.querySelector(match![2]), href).not.toBeNull();
      expect(link.hasAttribute('data-doc-link'), href).toBe(true);
      expect(link.hasAttribute('target'), href).toBe(false);
    }
  });

  it('preserves identity and backup safety while keeping collection bounded and private', () => {
    const element = section('no-data-showing');
    const text = prose(element);
    expect(text).toContain('Do not replace credentials, delete connections or re-enrol agents');
    expect(text).toContain('backup, freeze/thaw or an unresponsive-host incident');
    expect(text).toContain('defer setup, live tests and Run Diagnostics');
    expect(text).toContain('bounded excerpt from the original incident');
    expect(text).toContain('review it locally before sharing');
    expect(element.querySelector('pre')).toBeNull();
    expect(text).not.toMatch(/journalctl|docker logs|port 8006/);
  });

  it('keeps a refused platform request separate from a refused Pulse browser connection', () => {
    const element = section('connection-refused');
    const text = prose(element);
    expect(text).toContain("browser's connection to Pulse from Pulse's connection");
    expect(text).toContain('actual service, listening port and proxy');
    expect(text).toContain(
      "changing Pulse's listening port does not repair the platform connection",
    );
    expect(element.querySelector('pre')).toBeNull();
  });

  it('makes the connection guide diagnose the affected path without weakening access or TLS', () => {
    const heading = renderGuide('TROUBLESHOOTING').querySelector('#connection-refused');
    expect(heading).not.toBeNull();
    const element = document.createElement('section');
    for (let next = heading!.nextElementSibling; next; next = next.nextElementSibling) {
      if (/^H[1-6]$/.test(next.tagName)) break;
      element.appendChild(next.cloneNode(true));
    }
    const text = prose(element);
    expect(text).toContain('Your browser cannot open Pulse');
    expect(text).toContain('Pulse opens, but a monitored platform request is refused');
    expect(text).toContain('network path from the Pulse server');
    expect(text).toContain('not an assumed Proxmox port');
    expect(text).toContain('not broadly open firewall access or expose Pulse directly');
    expect(text).toContain('not an authentication response (401/403)');
    expect(text).toContain('do not replace credentials or disable TLS verification');
    expect(element.querySelector('a[href="/docs/FAQ#no-data-showing"]')).not.toBeNull();
    expect(element.querySelector('pre')).toBeNull();
  });
});
