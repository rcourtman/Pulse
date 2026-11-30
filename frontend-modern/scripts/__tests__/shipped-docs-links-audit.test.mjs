import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { afterEach, describe, expect, it } from 'vitest';

import { isForbiddenGithubTreeUrl, stripHtmlTags } from '../shipped-docs-links-audit.mjs';

const auditPath = path.join(process.cwd(), 'scripts', 'shipped-docs-links-audit.mjs');
const temporaryRoots = [];
const buildGithubBlobMainUrl = (origin, repoPath = 'rcourtman/Pulse', suffix = 'docs/GUIDE.md') =>
  `${origin}/${repoPath}/` + `blob/main/${suffix}`;

const makeFrontendRoot = () => {
  const frontendRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-shipped-docs-links-'));
  temporaryRoots.push(frontendRoot);
  fs.mkdirSync(path.join(frontendRoot, 'public', 'docs'), { recursive: true });
  return frontendRoot;
};

const writeDoc = (frontendRoot, relativePath, content) => {
  const fullPath = path.join(frontendRoot, 'public', 'docs', relativePath);
  fs.mkdirSync(path.dirname(fullPath), { recursive: true });
  fs.writeFileSync(fullPath, content);
};

const runAudit = (cwd) => spawnSync(process.execPath, [auditPath], { cwd, encoding: 'utf8' });

afterEach(() => {
  while (temporaryRoots.length > 0) {
    fs.rmSync(temporaryRoots.pop(), { force: true, recursive: true });
  }
});

describe('shipped docs links audit', () => {
  it('passes on the live shipped Help docs under public/docs', () => {
    const result = runAudit(process.cwd());
    expect(result.status).toBe(0);
    expect(result.stdout).toMatch(
      /Shipped docs links audit passed \(\d+ docs, \d+ internal links checked\)\./,
    );
  });

  it('accepts valid sibling, clamped parent, nested, duplicate-heading, and explicit anchors', () => {
    const root = makeFrontendRoot();
    writeDoc(
      root,
      'SECURITY.md',
      [
        '# Security',
        '',
        '## Overview',
        '',
        '<a id="custom-anchor"></a>',
        '## Overview',
        '',
        'See [guide](GUIDE.md#first-section), [second](#overview-1), [explicit](#custom-anchor),',
        'and [app route](/docs/GUIDE#first-section).',
      ].join('\n'),
    );
    writeDoc(
      root,
      'GUIDE.md',
      [
        '# Guide',
        '',
        '## First Section',
        '',
        'See [security](../SECURITY.md#overview) and [external](https://example.com).',
      ].join('\n'),
    );
    writeDoc(
      root,
      'i18n/fr/README.md',
      '# Bienvenue\n\nVoir [Guide](../../GUIDE.md#first-section).\n',
    );

    const result = runAudit(root);
    expect(result.status).toBe(0);
    expect(result.stdout).toContain('3 docs, 6 internal links checked');
  });

  it('rejects relative .md links whose target is not mirrored under public/docs', () => {
    const root = makeFrontendRoot();
    writeDoc(
      root,
      'SECURITY.md',
      '# Security\n\nRuns against the [threat model](.oss-scanner/threat_model.md).\n',
    );

    const result = runAudit(root);
    expect(result.status).toBe(1);
    expect(result.stderr).toContain('SECURITY.md');
    expect(result.stderr).toContain('.oss-scanner/threat_model.md');
    expect(result.stderr).toContain('not shipped under public/docs/');
  });

  it('rejects broken intra-document and cross-document heading anchors', () => {
    const root = makeFrontendRoot();
    writeDoc(
      root,
      'A.md',
      [
        '# Guide A',
        '',
        'See [missing self](#does-not-exist), [missing cross](B.md#no-such-heading),',
        'and [missing route anchor](/docs/B#also-missing).',
      ].join('\n'),
    );
    writeDoc(root, 'B.md', '# Guide B\n\n## Real Heading\n');

    const result = runAudit(root);
    expect(result.status).toBe(1);
    expect(result.stderr).toContain('broken intra-document anchor "#does-not-exist"');
    expect(result.stderr).toContain('broken anchor "B.md#no-such-heading"');
    expect(result.stderr).toContain('broken anchor "/docs/B#also-missing"');
  });

  it('rejects non-shipped relative repository links, relative images, and GitHub tree links', () => {
    const root = makeFrontendRoot();
    const forbiddenTreeUrl = 'https://github.com/rcourtman/Pulse/' + 'blob/main/docs/GUIDE.md';
    writeDoc(
      root,
      'MSP.md',
      [
        '# MSP',
        '',
        'Install from [`deploy/provider-msp/`](../deploy/provider-msp/).',
        '![Diagram](images/arch.png)',
        `See [tree](${forbiddenTreeUrl}).`,
      ].join('\n'),
    );

    const result = runAudit(root);
    expect(result.status).toBe(1);
    expect(result.stderr).toContain('non-shipped relative link "../deploy/provider-msp/"');
    expect(result.stderr).toContain('relative image "images/arch.png"');
    expect(result.stderr).toContain('forbidden GitHub tree link');
  });

  it('tolerates only the two pre-existing human-claimed relative links and rejects any new ones', () => {
    const root = makeFrontendRoot();
    writeDoc(
      root,
      'CODE_SIGNING_POLICY.md',
      '# Signing\n\nSee [workflow](../.github/workflows/signpath-test-signing.yml).\n',
    );
    writeDoc(
      root,
      'PRIVACY.md',
      '# Privacy\n\nSee [source](../internal/telemetry/telemetry.go).\n',
    );

    expect(runAudit(root).status).toBe(0);

    writeDoc(
      root,
      'PRIVACY.md',
      '# Privacy\n\nSee [source](../internal/telemetry/telemetry.go) and [new](../internal/api/router.go).\n',
    );

    const result = runAudit(root);
    expect(result.status).toBe(1);
    expect(result.stderr).toContain('non-shipped relative link "../internal/api/router.go"');
  });

  it('uses structured URL parsing for forbidden GitHub tree links without substring false positives', () => {
    const httpsBlobMain = buildGithubBlobMainUrl('https://github.com');
    const httpBlobMain = buildGithubBlobMainUrl('http://github.com');
    const mixedCaseBlobMain = 'HTTPS://GITHUB.COM/rcourtman/pulse/' + 'BLOB/MAIN/docs/GUIDE.md';
    const dotSegmentBlobMain =
      'https://github.com/rcourtman/Pulse/' + 'blob/other/../main/docs/GUIDE.md';
    const queryEmbedded = `https://example.com/redirect?target=${encodeURIComponent(httpsBlobMain)}`;
    const rawQueryEmbedded = `https://example.com/redirect?target=${httpsBlobMain}`;
    const lookalikeSubdomain = buildGithubBlobMainUrl('https://github.com.example.com');
    const lookalikeSuffix = buildGithubBlobMainUrl('https://notgithub.com');
    const pinnedTag = 'https://github.com/rcourtman/Pulse/blob/v6.9.0/docs/GUIDE.md';

    expect(isForbiddenGithubTreeUrl(httpsBlobMain)).toBe(true);
    expect(isForbiddenGithubTreeUrl(httpBlobMain)).toBe(true);
    expect(isForbiddenGithubTreeUrl(mixedCaseBlobMain)).toBe(true);
    expect(isForbiddenGithubTreeUrl(dotSegmentBlobMain)).toBe(true);

    expect(isForbiddenGithubTreeUrl(queryEmbedded)).toBe(false);
    expect(isForbiddenGithubTreeUrl(rawQueryEmbedded)).toBe(false);
    expect(isForbiddenGithubTreeUrl(lookalikeSubdomain)).toBe(false);
    expect(isForbiddenGithubTreeUrl(lookalikeSuffix)).toBe(false);
    expect(isForbiddenGithubTreeUrl(pinnedTag)).toBe(false);
    expect(isForbiddenGithubTreeUrl('https://github.com/rcourtman/Pulse/issues/123')).toBe(false);
    expect(isForbiddenGithubTreeUrl(`mailto:ops@example.com?body=${httpsBlobMain}`)).toBe(false);
    expect(isForbiddenGithubTreeUrl('GUIDE.md#overview')).toBe(false);
    expect(isForbiddenGithubTreeUrl('/docs/GUIDE')).toBe(false);

    const root = makeFrontendRoot();
    writeDoc(
      root,
      'LINKS.md',
      [
        '# Links',
        '',
        `Allowed [pinned](${pinnedTag}), [query](${rawQueryEmbedded}), and [lookalike](${lookalikeSubdomain}).`,
      ].join('\n'),
    );
    expect(runAudit(root).status).toBe(0);

    writeDoc(
      root,
      'LINKS.md',
      `# Links\n\nForbidden [http](${httpBlobMain}) and [mixed](${mixedCaseBlobMain}).\n`,
    );
    const failed = runAudit(root);
    expect(failed.status).toBe(1);
    expect(failed.stderr).toContain(`forbidden GitHub tree link "${httpBlobMain}"`);
    expect(failed.stderr).toContain(`forbidden GitHub tree link "${mixedCaseBlobMain}"`);
  });

  it('strips heading HTML tags with a character scanner including quoted attributes and malformed input', () => {
    expect(stripHtmlTags('<code>foo</code> &amp; <em>bar</em>')).toBe('foo &amp; bar');
    expect(stripHtmlTags('<span title="a > b">Quoted Double</span>')).toBe('Quoted Double');
    expect(stripHtmlTags("<span title='a > b'>Quoted Single</span>")).toBe('Quoted Single');
    expect(stripHtmlTags('<em>CPU</em> < <strong>80%</strong>')).toBe('CPU < 80%');
    expect(stripHtmlTags('Latency < 50ms')).toBe('Latency < 50ms');
    expect(stripHtmlTags('<!-- comment -->Visible')).toBe('Visible');
    expect(stripHtmlTags('<scr<script>ipt>Heading')).toBe('ipt>Heading');
    expect(stripHtmlTags('<<script>Heading</script>')).toBe('<Heading');
    expect(stripHtmlTags('Trailing <unclosed attr="1"')).toBe('Trailing ');

    const root = makeFrontendRoot();
    writeDoc(
      root,
      'HEADINGS.md',
      [
        '# Headings',
        '',
        '## <span title="a > b">Quoted</span> `Code` &amp; _Emphasis_',
        '',
        '## Latency < 50ms',
        '',
        'See [styled](#quoted-code--emphasis) and [math](#latency--50ms).',
      ].join('\n'),
    );

    const result = runAudit(root);
    expect(result.status).toBe(0);
    expect(result.stdout).toContain('1 docs, 2 internal links checked');
  });
});
