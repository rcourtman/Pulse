import { describe, expect, it, vi } from 'vitest';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { readFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import path from 'node:path';
import {
  extractChangelog,
  extractHighlights,
  extractWhatsNew,
  extractReleaseVisuals,
  routeActionLabel,
  sanitizeAppRoute,
} from '../whatsNewModel';
import { isReleaseVersion } from '../updateVersion';

vi.mock('@/utils/featureReleases', () => ({ isFeatureAvailable: vi.fn() }));

it('only links to Summary in a build with the page', () => {
  const available = vi.mocked(isFeatureAvailable);
  available.mockReturnValue(false);
  expect(sanitizeAppRoute('/summary')).toBeUndefined();
  expect(routeActionLabel('/summary')).toBe('Open in Pulse');
  available.mockImplementation((feature) => feature === 'summary');
  expect(sanitizeAppRoute('/summary?example=1')).toBe('/summary');
  expect(sanitizeAppRoute('/summary/other')).toBeUndefined();
  expect(routeActionLabel('/summary')).toBe('Open Summary');
  available.mockReset();
});

it('leaves out a release visual of Summary in a build without the page', () => {
  const visual = [
    '## See the difference',
    '### Everything on one page',
    '',
    '`/summary`',
    '',
    'See what needs you.',
    '',
    '![Summary](https://github.com/rcourtman/Pulse/releases/download/v6.12.0/release-note-summary-now.png)',
  ].join('\n');
  const available = vi.mocked(isFeatureAvailable);
  available.mockReturnValue(false);
  expect(extractReleaseVisuals(visual, '6.12.0')).toEqual([]);
  available.mockImplementation((feature) => feature === 'summary');
  expect(extractReleaseVisuals(visual, '6.12.0')[0]).toMatchObject({
    route: '/summary',
    description: 'See what needs you.',
  });
  available.mockReset();
});

it('only links a release visual to Software updates in a build with the page', () => {
  const visual = [
    '## See the difference',
    '### Check for updates',
    '',
    '`/software-updates`',
    '',
    '![Updates](https://github.com/rcourtman/Pulse/releases/download/v6.11.0/release-note-updates-now.png)',
  ].join('\n');
  const available = vi.mocked(isFeatureAvailable);
  available.mockReturnValue(false);
  expect(extractReleaseVisuals(visual, '6.11.0')).toEqual([]);
  expect(sanitizeAppRoute('/software-updates')).toBeUndefined();
  expect(routeActionLabel('/software-updates')).toBe('Open in Pulse');
  available.mockImplementation((feature) => feature === 'softwareUpdates');
  expect(extractReleaseVisuals(visual, '6.11.0')[0].route).toBe('/software-updates');
  expect(sanitizeAppRoute('/software-updates?example=1')).toBe('/software-updates');
  expect(sanitizeAppRoute('/software-updates/other')).toBeUndefined();
  expect(routeActionLabel('/software-updates')).toBe('Open Software updates');
  available.mockReset();
});

describe('extractHighlights', () => {
  it('extracts the Highlights section from a release body', () => {
    const body = [
      'Intro paragraph.',
      '',
      '## Highlights',
      '- New Docker container update flow',
      '- Faster dashboard loading',
      '',
      '## Full changelog',
      '- Fix process leak in host agent command executor',
    ].join('\n');

    expect(extractHighlights(body)).toBe(
      '- New Docker container update flow\n- Faster dashboard loading',
    );
  });

  // Locks the contract with scripts/generate-release-notes.sh, whose LLM
  // template emits "### Highlights" as the first level-3 section.
  it('handles the generated release-notes format', () => {
    const body = [
      '## v6.0.6',
      '',
      '### Highlights',
      '- Post-update What’s New banner',
      '- Faster dashboard loading',
      '',
      '### New Features',
      '- Something for the changelog reader',
      '',
      '### Bug Fixes',
      '- Fix a thing (#1234)',
      '',
      '---',
      '',
      '## Installation',
      '...',
    ].join('\n');

    expect(extractHighlights(body)).toBe(
      '- Post-update What’s New banner\n- Faster dashboard loading',
    );
  });

  it('stops at the next heading of the same or higher level', () => {
    const body = [
      '## Highlights',
      '### Monitoring',
      '- Zappi surplus alerts',
      '## Other changes',
      '- internal refactor',
    ].join('\n');

    expect(extractHighlights(body)).toBe('### Monitoring\n- Zappi surplus alerts');
  });

  it('matches the heading case-insensitively and at any level', () => {
    const body = '### HIGHLIGHTS\n- something';
    expect(extractHighlights(body)).toBe('- something');
  });

  it('handles CRLF line endings from the GitHub editor', () => {
    const body = '## Highlights\r\n- one\r\n- two\r\n\r\n## Rest';
    expect(extractHighlights(body)).toBe('- one\n- two');
  });

  it('returns null when there is no Highlights section', () => {
    expect(extractHighlights('## Changelog\n- fix things')).toBeNull();
  });

  it("uses the customer-facing What's improved section when Highlights is absent", () => {
    const body = [
      '# Pulse v6.4.0 Release Notes',
      '',
      'Pulse is faster in larger environments.',
      '',
      "## What's improved",
      '',
      '- **Faster large environments** — Tables stay responsive as estates grow.',
      '- **Lighter realtime updates** — Pages do less work when resources change.',
      '',
      '## Fixes',
      '',
      '- Saved API keys are no longer returned to the browser.',
    ].join('\n');

    expect(extractHighlights(body)).toBe(
      [
        '- **Faster large environments** — Tables stay responsive as estates grow.',
        '- **Lighter realtime updates** — Pages do less work when resources change.',
      ].join('\n'),
    );
  });

  it('prefers historical Highlights when both preview headings exist', () => {
    const body = [
      '## Highlights',
      '- Short preview.',
      '',
      "## What's improved",
      '- **Longer detail** — Full customer-facing explanation.',
    ].join('\n');

    expect(extractHighlights(body)).toBe('- Short preview.');
  });

  it('returns null when the Highlights section is empty', () => {
    expect(extractHighlights('## Highlights\n\n## Changelog\n- fix')).toBeNull();
  });

  it('does not match headings that merely contain the word later', () => {
    expect(extractHighlights('## Not the Highlights\n- nope')).toBeNull();
  });
});

describe('extractChangelog', () => {
  it('builds a categorized changelog and excludes the highlights summary', () => {
    const body = [
      '# Pulse v6.2.1 Release Notes',
      '',
      '## Highlights',
      '- Agent improvements and fixes.',
      '',
      '## Added',
      '- Plans & Billing is now available before Pro activation.',
      '',
      '## Improved',
      '- Update results show when the last check ran.',
      '',
      '## Fixed',
      '- Agent downloads now work when the server redirects the request (#1696).',
      '',
      '## Upgrade Notes',
      'Use the normal update flow.',
    ].join('\n');

    expect(extractChangelog(body)).toBe(
      [
        '### Added',
        '',
        '- Plans & Billing is now available before Pro activation.',
        '',
        '### Improved',
        '',
        '- Update results show when the last check ran.',
        '',
        '### Fixed',
        '',
        '- Agent downloads now work when the server redirects the request (#1696).',
      ].join('\n'),
    );
  });

  it('normalizes generated section names into stable changelog labels', () => {
    const body = [
      '## v6.2.2',
      '### New Features',
      '- Add certificate expiry monitoring.',
      '### Improvements',
      '- Make storage filters easier to scan.',
      '### Bug Fixes',
      '- Keep acknowledged alerts dismissed after refresh.',
    ].join('\n');

    expect(extractChangelog(body)).toBe(
      [
        '### Added',
        '',
        '- Add certificate expiry monitoring.',
        '',
        '### Improved',
        '',
        '- Make storage filters easier to scan.',
        '',
        '### Fixed',
        '',
        '- Keep acknowledged alerts dismissed after refresh.',
      ].join('\n'),
    );
  });

  it("includes What's improved in the post-update changelog", () => {
    const body = [
      "## What's improved",
      '- **Faster large environments** — Tables stay responsive as estates grow.',
      '## Fixes',
      '- Storage rows remain visible after refresh.',
    ].join('\n');

    expect(extractChangelog(body)).toBe(
      [
        '### Improved',
        '',
        '- **Faster large environments** — Tables stay responsive as estates grow.',
        '',
        '### Fixed',
        '',
        '- Storage rows remain visible after refresh.',
      ].join('\n'),
    );
  });

  it('preserves nested details inside a recognized category', () => {
    const body = [
      '## Fixed',
      '### Proxmox',
      '- Storage rows no longer disappear after refresh.',
      '## Installation',
      '- Not part of the changelog.',
    ].join('\n');

    expect(extractChangelog(body)).toBe(
      '### Fixed\n\n### Proxmox\n- Storage rows no longer disappear after refresh.',
    );
  });

  it('returns null for summaries and release metadata without change categories', () => {
    expect(
      extractChangelog('## Highlights\n- Faster updates.\n\n## Installation\n- Pull the image.'),
    ).toBeNull();
  });
});

describe('post-update release content', () => {
  it('keeps every authorable release change group visible in the dialog', () => {
    const groups: string[] = JSON.parse(
      execFileSync(
        'python3',
        [
          '-c',
          "import json, runpy; print(json.dumps(sorted(runpy.run_path('../scripts/release_control/render_release_body.py')['_CUSTOMER_CHANGE_GROUPS'])))",
        ],
        { encoding: 'utf8' },
      ),
    );
    for (const group of groups) {
      expect(extractChangelog(`## ${group}\n- A visible improvement.`), group).toContain(
        'A visible improvement.',
      );
    }
  });
  const base = 'https://github.com/rcourtman/Pulse/releases/download/v6.6.0/';
  const visual = (
    before = `${base}release-note-backups-before.png`,
    after = `${base}release-note-backups-now.png`,
  ) =>
    [
      '## See the difference',
      '### Clearer backup coverage',
      'Find gaps across nodes.',
      '| Before | Now |',
      '| --- | --- |',
      `| ![Before](${before}) | ![Now](${after}) |`,
      '## Install',
      'Not part of the visual.',
    ].join('\n');

  it('reads current grouped release notes with structured highlights and change groups', () => {
    const content = extractWhatsNew(
      [
        '## Highlights',
        '- Spot backup gaps.',
        '- Keep important alerts visible.',
        '## Proxmox, PBS and backups',
        '- Open Backups to find guests without protection.',
        '## Alerts and notifications',
        '- Acknowledgements persist after reconnecting.',
        '- Delivery retries handle longer outages.',
        '## Before you upgrade',
        '- Update older agents.',
        '## Release Qualification',
        'Internal evidence.',
      ].join('\n'),
      '6.6.0',
    );
    expect(content?.highlights).toEqual(['Spot backup gaps.', 'Keep important alerts visible.']);
    expect(content?.changeGroups).toEqual([
      {
        label: 'Proxmox, PBS and backups',
        body: '- Open Backups to find guests without protection.',
        itemCount: 1,
        previewTitles: [],
      },
      {
        label: 'Alerts and notifications',
        body: '- Acknowledgements persist after reconnecting.\n- Delivery retries handle longer outages.',
        itemCount: 2,
        previewTitles: [],
      },
    ]);
    expect(content?.changes).not.toContain('Spot backup gaps.');
    expect(content?.changes).toContain('Proxmox, PBS and backups');
    expect(content?.changes).toContain('Acknowledgements persist');
    expect(content?.changes).not.toContain('Internal evidence');
    expect(content?.upgradeNotes).toBe('- Update older agents.');
    expect(content?.upgradeNotesCount).toBe(1);
    expect(content?.breakingChanges).toBeNull();
    expect(content?.knownIssues).toBeNull();
    expect(content?.knownIssuesCount).toBe(0);
    expect(content?.important).toBeNull();
  });

  it('separates breaking changes, known issues, and routine upgrade instructions', () => {
    const content = extractWhatsNew(
      [
        '## Known issues',
        '- Do not restart monitoring on an affected guest.',
        '- Check older agent versions after updating.',
        '## Before you upgrade',
        '- Verify the published checksums.',
        '## Breaking changes',
        '- Older configuration needs migration.',
      ].join('\n'),
      '6.6.0',
    );
    expect(content?.breakingChanges).toBe('- Older configuration needs migration.');
    expect(content?.knownIssues).toContain('Do not restart monitoring');
    expect(content?.knownIssuesCount).toBe(2);
    expect(content?.important).toContain('Do not restart monitoring');
    expect(content?.important).toContain('Older configuration needs migration.');
    expect(content?.important).not.toContain('published checksums');
    expect(content?.upgradeNotes).toBe('- Verify the published checksums.');
    expect(content?.upgradeNotesCount).toBe(1);
    expect(content?.changeGroups).toEqual([]);
    expect(content?.changes).toBeNull();
  });

  it('preserves upgrade-only releases and historical upgrade headings', () => {
    for (const heading of ['Before you upgrade', 'Upgrade Notes']) {
      const content = extractWhatsNew(`## ${heading}\nUse the documented rollback.`, '6.6.0');
      expect(content?.upgradeNotes).toBe('Use the documented rollback.');
      expect(content?.important).toBeNull();
      expect(content?.changes).toBeNull();
    }
  });

  it('reads the release tooling before/now Markdown without losing table images', () => {
    expect(extractReleaseVisuals(visual(), 'v6.6.0')).toEqual([
      {
        id: 'backups',
        title: 'Clearer backup coverage',
        description: 'Find gaps across nodes.',
        before: `${base}release-note-backups-before.png`,
        after: `${base}release-note-backups-now.png`,
      },
    ]);
  });

  it('extracts optional category section labels and safe in-app routes from visual subsections', () => {
    const markdown = [
      '## See the difference',
      '### Alert filters in Overview',
      '',
      '_Alerts and notifications_ · `/alerts`',
      '',
      'Filter active alerts by severity or keyword.',
      '',
      `![Alert filters](${base}release-note-alert-filters-now.png)`,
      '',
      '### Standalone route without section',
      '',
      '`/map`',
      '',
      'Inspect live host connections.',
      '',
      `![Map](${base}release-note-map-now.png)`,
      '',
      '### Unsafe route ignored',
      '',
      '_Security_ · `//evil.example/phish`',
      '',
      'Keeps external links out of navigation.',
      '',
      `![Security](${base}release-note-security-now.png)`,
    ].join('\n');
    expect(extractReleaseVisuals(markdown, '6.6.0')).toEqual([
      {
        id: 'alert-filters',
        title: 'Alert filters in Overview',
        section: 'Alerts and notifications',
        route: '/alerts',
        description: 'Filter active alerts by severity or keyword.',
        before: undefined,
        after: `${base}release-note-alert-filters-now.png`,
      },
      {
        id: 'map',
        title: 'Standalone route without section',
        route: '/map',
        description: 'Inspect live host connections.',
        before: undefined,
        after: `${base}release-note-map-now.png`,
      },
      {
        id: 'security',
        title: 'Unsafe route ignored',
        section: 'Security',
        description: 'Keeps external links out of navigation.',
        before: undefined,
        after: `${base}release-note-security-now.png`,
      },
    ]);
    expect(sanitizeAppRoute('/proxmox/backups')).toBe('/proxmox/backups');
    expect(sanitizeAppRoute('/proxmox/backups/coverage?q=docs-portal-01&posture=unprotected')).toBe(
      '/proxmox/backups/coverage',
    );
    expect(sanitizeAppRoute('/standalone/vms')).toBe('/standalone/vms');
    expect(sanitizeAppRoute('https://evil.example/alerts')).toBeUndefined();
    expect(sanitizeAppRoute('/not-a-pulse-page')).toBeUndefined();
    expect(routeActionLabel('/map')).toBe('Open Map');
    expect(routeActionLabel('/proxmox/backups')).toBe('Open Backups');
    expect(routeActionLabel('/standalone/vms')).toBe('Open Machines');
    expect(routeActionLabel('/alerts')).toBe('Open Alerts');
  });

  it('extracts up to three bold lead preview titles per change group', () => {
    const markdown = [
      '## Alerts and notifications',
      '- **Search and filter active alerts.** Narrow alerts by keyword or severity.',
      '- **Save Quiet Hours cleanly:** Invalid windows are flagged before saving.',
      '- **Delivery Activity explains delays.** Filter by outcome.',
      '- **Fourth change stays out of preview.** Keeps teasers compact.',
      '## Disks and storage',
      '- Plain bullet without bold lead.',
    ].join('\n');
    const groups = extractWhatsNew(markdown, '6.12.0')?.changeGroups ?? [];
    expect(groups[0].previewTitles).toEqual([
      'Search and filter active alerts',
      'Save Quiet Hours cleanly',
      'Delivery Activity explains delays',
    ]);
    expect(groups[1].previewTitles).toEqual([]);
  });

  it('accepts current-only screenshots and releases without screenshots', () => {
    expect(
      extractReleaseVisuals(
        `## See the difference\n### New view\n![New view](${base}release-note-new-now.png)`,
        '6.6.0',
      )[0],
    ).toMatchObject({ after: `${base}release-note-new-now.png`, before: undefined });
    expect(extractWhatsNew('## Highlights\n- Faster updates.', '6.6.0')).toMatchObject({
      changes: '- Faster updates.',
      visuals: [],
    });
    expect(extractWhatsNew('## Installation\nInstall Pulse.', '6.6.0')).toBeNull();
  });

  it('keeps visual titles and fenced examples out of the detailed change groups', () => {
    const body = [
      '## Added',
      '- New backup view.',
      '```markdown',
      '## Fixed',
      '- Example only.',
      '```',
      '## See the difference',
      '### Security',
      'Screenshot caption.',
    ].join('\n');
    const changes = extractChangelog(body);
    expect(changes).not.toContain('### Security');
    expect(changes?.match(/### Fixed/g)).toBeNull();
    expect(changes).toContain('## Fixed'); // Fenced example is preserved as text.
  });

  it('rejects arbitrary hosts, PR URLs, other versions, query strings and mismatched comparison IDs', () => {
    for (const unsafe of [
      'https://example.com/release-note-backups-now.png',
      'https://github.com/user-attachments/assets/f3e1870e-7f12-4ab6-8961-cab68e1f1725',
      `${base.replace('v6.6.0', 'v6.5.0')}release-note-backups-now.png`,
      `${base}release-note-backups-now.png?token=secret`,
      'javascript:alert(1)',
    ])
      expect(extractReleaseVisuals(visual(undefined, unsafe), '6.6.0')).toEqual([]);
    const content = extractReleaseVisuals(
      visual(`${base}release-note-unrelated-before.png`),
      '6.6.0',
    );
    expect(content[0].before).toBeUndefined();
  });
});

describe('isReleaseVersion', () => {
  it('accepts published release versions', () => {
    expect(isReleaseVersion('4.13.0')).toBe(true);
    expect(isReleaseVersion('v4.13.0')).toBe(true);
    expect(isReleaseVersion('4.13.0-rc.1')).toBe(true);
  });

  it('rejects dev and dirty builds', () => {
    expect(isReleaseVersion('4.13.0-dirty')).toBe(false);
    expect(isReleaseVersion('v4.13.0-3-g1a2b3c4')).toBe(false);
    expect(isReleaseVersion('development')).toBe(false);
    expect(isReleaseVersion('4.13')).toBe(false);
    expect(isReleaseVersion('4.13.0-preview')).toBe(false);
    expect(isReleaseVersion('')).toBe(false);
  });
});

describe('authored release notification packets', () => {
  it.each([
    {
      file: 'RELEASE_NOTES_UNRELEASED.md',
      version: 'unreleased',
      changes: [
        'New in Preview: Software updates',
        'Checks are optional',
        'counts its cached memory as used',
        'The Map is part of the same page',
      ],
      breakingChanges: ['off by default', 'Some Proxmox VMs stop sending memory alerts'],
      upgradeNotes: [
        'Alerts > Thresholds > Proxmox',
        'Settings > Infrastructure',
        'Package update checks turn off when an older agent updates',
        'PULSE_ENABLE_APT_UPDATE_CHECKS=true',
        'restart the agent',
        'Docker memory may read higher, and new memory alerts may appear',
        'TrueNAS memory, network and disk readings may jump',
        'A failed push sync job on Proxmox Backup Server now raises an alert',
        'Actions is now inside Alerts',
        'The Availability tab appears once you have a check',
        'everyday checks start by themselves',
        'CPU and critical temperature alerts wait five minutes',
        'A new address needs its password again',
        'Sign-in and permission changes in v6.12.0',
        'low-memory update steps',
        'do not use **Roll back** while v6.11.0 or earlier is running',
      ],
    },
    {
      file: 'RELEASE_NOTES_v6.4.0-rc.1.md',
      version: '6.4.0-rc.1',
      changes: [
        'Workload table columns can be resized',
        'keeps every selected column reachable',
        'shared through the page URL or reset',
      ],
      upgradeNotes: [],
    },
    {
      file: 'RELEASE_NOTES_v6.4.0-rc.3.md',
      version: '6.4.0-rc.3',
      changes: ['Translation-ready webhooks'],
      upgradeNotes: [],
    },
    {
      file: 'V6_CHANGELOG_v6.4.0-rc.3.md',
      version: '6.4.0-rc.3',
      changes: ['stable language-neutral message key'],
      upgradeNotes: [],
    },
    {
      file: 'TELEMETRY_SCHEMA_V23.md',
      version: '6.9.0',
      changes: ['schema v23', 'No customer content'],
      upgradeNotes: [
        'Measurement starts after upgrading',
        'source landing alone does not activate fleet measurement',
      ],
    },
  ])(
    'preserves authored customer information from $file',
    ({ file, version, changes, upgradeNotes, breakingChanges }) => {
      const notice = readFileSync(path.resolve(process.cwd(), '../docs/releases', file), 'utf8');
      const packet = extractWhatsNew(notice, version);
      expect(packet).not.toBeNull();
      for (const change of changes) {
        expect(packet?.changes?.replace(/\s+/g, ' ')).toContain(change);
      }
      for (const warning of breakingChanges ?? []) {
        expect(packet?.breakingChanges).toContain(warning);
      }
      for (const note of upgradeNotes) {
        expect(packet?.upgradeNotes?.replace(/\s+/g, ' ')).toContain(note);
      }
    },
  );
});
