import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { afterAll, beforeAll, describe, expect, it } from 'vitest';

import { createCliRunner, warmModuleCompileCache } from './cli-test-runner.mjs';
import {
  auditShippedDocsLinks,
  isForbiddenGithubTreeUrl,
  stripHtmlTags,
} from '../shipped-docs-links-audit.mjs';

const frontendRoot = process.cwd();
const auditPath = path.join(frontendRoot, 'scripts', 'shipped-docs-links-audit.mjs');
const runNodeCli = createCliRunner();
// Keep every invocation a fresh process running the real CLI, but reuse Node's
// bytecode cache across fixtures. Start it empty for this suite and remove it
// after all children have settled.
const compileCache = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-docs-links-bytecode-'));
const childEnv = { ...process.env, NODE_COMPILE_CACHE: compileCache };
const DOCS_LINKS_WARMUP_SCRIPT = "import 'marked'; import 'typescript';";
const buildGithubBlobMainUrl = (origin, repoPath = 'rcourtman/Pulse', suffix = 'docs/GUIDE.md') =>
  `${origin}/${repoPath}/` + `blob/main/${suffix}`;

const withFrontendRoot = async (callback) => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'pulse-shipped-docs-links-'));
  fs.mkdirSync(path.join(root, 'public', 'docs'), { recursive: true });
  try {
    return await callback(root);
  } finally {
    fs.rmSync(root, { force: true, recursive: true });
  }
};

const writeDoc = (root, relativePath, content) => {
  const fullPath = path.join(root, 'public', 'docs', relativePath);
  fs.mkdirSync(path.dirname(fullPath), { recursive: true });
  fs.writeFileSync(fullPath, content);
};

const writeSrc = (root, relativePath, content) => {
  const fullPath = path.join(root, 'src', relativePath);
  fs.mkdirSync(path.dirname(fullPath), { recursive: true });
  fs.writeFileSync(fullPath, content);
};

const runAudit = (cwd) => runNodeCli([auditPath], { cwd, env: childEnv, timeout: 20_000 });

beforeAll(async () => {
  await warmModuleCompileCache(frontendRoot, childEnv, DOCS_LINKS_WARMUP_SCRIPT, 20_000);
}, 25_000);

afterAll(() => {
  fs.rmSync(compileCache, { force: true, recursive: true });
});

describe.concurrent('shipped docs links audit', { timeout: 25_000 }, () => {
  it('passes on the live shipped Help docs under public/docs and UI links under src', async () => {
    const result = await runAudit(frontendRoot);
    expect(result.status).toBe(0);
    expect(result.stdout).toMatch(
      /Shipped docs links audit passed \(\d+ docs, \d+ internal links, [1-9]\d* UI links checked\)\./,
    );
  });

  it('accepts valid sibling, clamped parent, nested, duplicate-heading, and explicit anchors', async () => {
    await withFrontendRoot(async (root) => {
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

      const result = await runAudit(root);
      expect(result.status).toBe(0);
      expect(result.stdout).toContain('3 docs, 6 internal links checked');
    });
  });

  it('rejects relative .md links whose target is not mirrored under public/docs', async () => {
    await withFrontendRoot(async (root) => {
      writeDoc(
        root,
        'SECURITY.md',
        '# Security\n\nRuns against the [threat model](.oss-scanner/threat_model.md).\n',
      );

      const result = await runAudit(root);
      expect(result.status).toBe(1);
      expect(result.stderr).toContain('SECURITY.md');
      expect(result.stderr).toContain('.oss-scanner/threat_model.md');
      expect(result.stderr).toContain('not shipped under public/docs/');
    });
  });

  it('rejects broken intra-document and cross-document heading anchors', async () => {
    await withFrontendRoot(async (root) => {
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

      const result = await runAudit(root);
      expect(result.status).toBe(1);
      expect(result.stderr).toContain('broken intra-document anchor "#does-not-exist"');
      expect(result.stderr).toContain('broken anchor "B.md#no-such-heading"');
      expect(result.stderr).toContain('broken anchor "/docs/B#also-missing"');
    });
  });

  it('rejects non-shipped relative repository links, relative images, and GitHub tree links', async () => {
    await withFrontendRoot(async (root) => {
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

      const result = await runAudit(root);
      expect(result.status).toBe(1);
      expect(result.stderr).toContain('non-shipped relative link "../deploy/provider-msp/"');
      expect(result.stderr).toContain('relative image "images/arch.png"');
      expect(result.stderr).toContain('forbidden GitHub tree link');
    });
  });

  it('tolerates only the two pre-existing human-claimed relative links and rejects any new ones', async () => {
    await withFrontendRoot(async (root) => {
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

      expect((await runAudit(root)).status).toBe(0);

      writeDoc(
        root,
        'PRIVACY.md',
        '# Privacy\n\nSee [source](../internal/telemetry/telemetry.go) and [new](../internal/api/router.go).\n',
      );

      const result = await runAudit(root);
      expect(result.status).toBe(1);
      expect(result.stderr).toContain('non-shipped relative link "../internal/api/router.go"');
    });
  });

  it('uses structured URL parsing for forbidden GitHub tree links without substring false positives', async () => {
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

    await withFrontendRoot(async (root) => {
      writeDoc(
        root,
        'LINKS.md',
        [
          '# Links',
          '',
          `Allowed [pinned](${pinnedTag}), [query](${rawQueryEmbedded}), and [lookalike](${lookalikeSubdomain}).`,
        ].join('\n'),
      );
      expect((await runAudit(root)).status).toBe(0);

      writeDoc(
        root,
        'LINKS.md',
        `# Links\n\nForbidden [http](${httpBlobMain}) and [mixed](${mixedCaseBlobMain}).\n`,
      );
      const failed = await runAudit(root);
      expect(failed.status).toBe(1);
      expect(failed.stderr).toContain(`forbidden GitHub tree link "${httpBlobMain}"`);
      expect(failed.stderr).toContain(`forbidden GitHub tree link "${mixedCaseBlobMain}"`);
    });
  });

  it('strips heading HTML tags with a character scanner including quoted attributes and malformed input', async () => {
    expect(stripHtmlTags('<code>foo</code> &amp; <em>bar</em>')).toBe('foo &amp; bar');
    expect(stripHtmlTags('<span title="a > b">Quoted Double</span>')).toBe('Quoted Double');
    expect(stripHtmlTags("<span title='a > b'>Quoted Single</span>")).toBe('Quoted Single');
    expect(stripHtmlTags('<em>CPU</em> < <strong>80%</strong>')).toBe('CPU < 80%');
    expect(stripHtmlTags('Latency < 50ms')).toBe('Latency < 50ms');
    expect(stripHtmlTags('<!-- comment -->Visible')).toBe('Visible');
    expect(stripHtmlTags('<scr<script>ipt>Heading')).toBe('ipt>Heading');
    expect(stripHtmlTags('<<script>Heading</script>')).toBe('<Heading');
    expect(stripHtmlTags('Trailing <unclosed attr="1"')).toBe('Trailing ');

    await withFrontendRoot(async (root) => {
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

      const result = await runAudit(root);
      expect(result.status).toBe(0);
      expect(result.stdout).toContain('1 docs, 2 internal links checked');
    });
  });

  it('validates UI Help links, exported constants, aliases, namespaces, and anchors across src', async () => {
    await withFrontendRoot(async (root) => {
      writeDoc(root, 'GUIDE.md', '# Guide\n\n## First Section\n\n## Second Section\n');
      writeDoc(root, 'SECURITY.md', '# Security\n\n## Hardening\n');
      writeSrc(
        root,
        'utils/docsLinks.ts',
        [
          "import { docRouteForPath } from '@/features/docs/docMarkdown';",
          "export const SHIPPED_DOCS_ROOT = '/docs';",
          'export function getShippedDocUrl(filename: string) { return docRouteForPath(filename); }',
          "export const GUIDE_DOC_URL = getShippedDocUrl('GUIDE.md');",
          'export const ALIAS_GUIDE_DOC_URL = GUIDE_DOC_URL;',
        ].join('\n'),
      );
      writeSrc(
        root,
        'components/HelpPanel.tsx',
        [
          "import { getShippedDocUrl as docUrl, ALIAS_GUIDE_DOC_URL as ALIAS, SHIPPED_DOCS_ROOT } from '@/utils/docsLinks';",
          "import * as docsLinks from '@/utils/docsLinks';",
          "import { docRouteForPath } from '@/features/docs/docMarkdown';",
          '// Comment mentioning /docs/NONEXISTENT should be ignored.',
          'export function HelpPanel(props: { slug: string; id: string }) {',
          '  const localRef = ALIAS;',
          '  const dynamic = `${docRouteForPath(props.slug)}#${props.id}`;',
          "  const prefix = '/docs/';",
          "  const routePattern = '/docs/*docPath';",
          "  const placeholder = '/docs/<name>.md';",
          "  const external = 'https://example.com/docs/missing';",
          '  return [',
          "    docUrl('SECURITY.md'),",
          "    `${docsLinks.getShippedDocUrl('GUIDE.md')}#first-section`,",
          '    `${localRef}#second-section`,',
          "    docsLinks.GUIDE_DOC_URL + '#first-section',",
          '    `${SHIPPED_DOCS_ROOT}/SECURITY#hardening`,',
          "    '/docs/SECURITY#hardening',",
          '    dynamic, prefix, routePattern, placeholder, external,',
          '  ];',
          '}',
        ].join('\n'),
      );
      writeSrc(
        root,
        'components/__tests__/HelpPanel.test.tsx',
        [
          "import { getShippedDocUrl } from '@/utils/docsLinks';",
          "export const ignoredInTests = [getShippedDocUrl('MISSING.md'), '/docs/NOT_REAL'];",
        ].join('\n'),
      );

      const summary = auditShippedDocsLinks(path.join(root, 'public', 'docs'));
      expect(summary).toEqual({
        docCount: 2,
        internalLinkCount: 0,
        uiLinkCount: 7,
        findings: [],
      });

      const result = await runAudit(root);
      expect(result.status).toBe(0);
      expect(result.stdout).toContain('2 docs, 0 internal links, 7 UI links checked');
    });
  });

  it('rejects broken UI Help doc targets, broken heading anchors, .md#fragment helper args, and GitHub tree links in src', async () => {
    await withFrontendRoot(async (root) => {
      const forbiddenMixedCase = 'HTTPS://GITHUB.COM/rcourtman/pulse/' + 'BLOB/MAIN/docs/GUIDE.md';
      const forbiddenTemplateHead = 'https://github.com/rcourtman/Pulse/' + 'blob/main/docs/';
      writeDoc(root, 'GUIDE.md', '# Guide\n\n## Real Heading\n');
      writeSrc(
        root,
        'utils/docsLinks.ts',
        [
          "import { docRouteForPath } from '@/features/docs/docMarkdown';",
          "export const SHIPPED_DOCS_ROOT = '/docs';",
          'export function getShippedDocUrl(filename: string) { return docRouteForPath(filename); }',
          "export const GUIDE_DOC_URL = getShippedDocUrl('GUIDE.md');",
          'export const ALIAS_GUIDE_DOC_URL = GUIDE_DOC_URL;',
        ].join('\n'),
      );
      writeSrc(
        root,
        'components/BrokenHelpLinks.tsx',
        [
          "import { getShippedDocUrl, ALIAS_GUIDE_DOC_URL, SHIPPED_DOCS_ROOT } from '@/utils/docsLinks';",
          "import { docRouteForPath } from '@/features/docs/docMarkdown';",
          'export function BrokenHelpLinks(name: string) {',
          '  return [',
          "    getShippedDocUrl('DOES_NOT_EXIST.md'),",
          "    getShippedDocUrl('GUIDE.md#real-heading'),",
          "    docRouteForPath('MISSING_ROUTE.md'),",
          '    `${ALIAS_GUIDE_DOC_URL}#renamed-heading`,',
          "    `${getShippedDocUrl('GUIDE.md')}#missing-helper-anchor`,",
          "    ALIAS_GUIDE_DOC_URL + '#missing-plus-anchor',",
          '    `${SHIPPED_DOCS_ROOT}/MISSING_ROOT_DOC`,',
          "    '/docs/NO_SUCH_DOC',",
          "    '/docs/GUIDE#missing-literal-anchor',",
          '    `${ALIAS_GUIDE_DOC_URL}#%E0%A4%A`,',
          `    '${forbiddenMixedCase}',`,
          `    \`${forbiddenTemplateHead}\${name}.md\`,`,
          '  ];',
          '}',
        ].join('\n'),
      );

      const result = await runAudit(root);
      expect(result.status).toBe(1);
      expect(result.stderr).toContain(
        'src/components/BrokenHelpLinks.tsx:5: broken UI Help link "/docs/DOES_NOT_EXIST"',
      );
      expect(result.stderr).toContain(
        'src/components/BrokenHelpLinks.tsx:6: getShippedDocUrl("GUIDE.md#real-heading") keeps ".md" before "#real-heading"',
      );
      expect(result.stderr).toContain(
        'src/components/BrokenHelpLinks.tsx:7: broken UI Help link "/docs/MISSING_ROUTE"',
      );
      expect(result.stderr).toContain(
        'src/components/BrokenHelpLinks.tsx:8: broken UI Help anchor "/docs/GUIDE#renamed-heading" (no heading id "renamed-heading" in GUIDE.md)',
      );
      expect(result.stderr).toContain(
        'src/components/BrokenHelpLinks.tsx:9: broken UI Help anchor "/docs/GUIDE#missing-helper-anchor"',
      );
      expect(result.stderr).toContain(
        'src/components/BrokenHelpLinks.tsx:10: broken UI Help anchor "/docs/GUIDE#missing-plus-anchor"',
      );
      expect(result.stderr).toContain(
        'src/components/BrokenHelpLinks.tsx:11: broken UI Help link "/docs/MISSING_ROOT_DOC"',
      );
      expect(result.stderr).toContain(
        'src/components/BrokenHelpLinks.tsx:12: broken UI Help link "/docs/NO_SUCH_DOC"',
      );
      expect(result.stderr).toContain(
        'src/components/BrokenHelpLinks.tsx:13: broken UI Help anchor "/docs/GUIDE#missing-literal-anchor"',
      );
      expect(result.stderr).toContain(
        'src/components/BrokenHelpLinks.tsx:14: malformed fragment in UI Help link "/docs/GUIDE#%E0%A4%A"',
      );
      expect(result.stderr).toContain(
        `src/components/BrokenHelpLinks.tsx:15: forbidden GitHub tree link "${forbiddenMixedCase}"`,
      );
      expect(result.stderr).toContain(
        `src/components/BrokenHelpLinks.tsx:16: forbidden GitHub tree link "${forbiddenTemplateHead}"`,
      );
    });
  });
});
