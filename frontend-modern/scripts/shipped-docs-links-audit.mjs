#!/usr/bin/env node
/**
 * Audit every shipped Help document under frontend-modern/public/docs/ so links
 * clicked inside Pulse's in-app Help viewer (/docs/*) never 404 or miss their
 * target heading anchor.
 *
 * Uses the same markdown parser (marked), path normalization/clamping, and
 * GitHub-compatible heading slugger as frontend-modern/src/features/docs/docMarkdown.ts.
 */
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { marked } from 'marked';

const DEFAULT_DOCS_DIR = path.resolve(process.cwd(), 'public', 'docs');

// Keep host and path prefix separate so scripts/tests/test_repo_docs_link_drift.py
// does not flag this audit script for containing the GitHub tree URL it forbids.
const FORBIDDEN_GITHUB_HOST = 'github.com';
const FORBIDDEN_GITHUB_TREE_PATH_PREFIX = '/rcourtman/pulse/blob/main/';

// Pre-existing relative repository links in files currently claimed by open
// pull requests (#5072, #5099, #5086). Remove each entry once those PRs land
// and update the docs; no new relative non-doc links may be introduced.
const PREEXISTING_REPO_RELATIVE_LINKS = new Set([
  'CODE_SIGNING_POLICY.md -> ../.github/workflows/signpath-test-signing.yml',
  'PRIVACY.md -> ../internal/telemetry/telemetry.go',
]);

function normalizeDocPath(raw) {
  let value = (raw ?? '').trim();
  value = value.replace(/^\/+/, '');
  if (value.toLowerCase().startsWith('docs/')) value = value.slice('docs/'.length);
  value = value.replace(/\.md$/i, '');
  value = value.replace(/^\/+|\/+$/g, '');
  return value;
}

function splitFragment(value) {
  const index = value.search(/[?#]/);
  if (index < 0) return [value, ''];
  return [value.slice(0, index), value.slice(index)];
}

/**
 * Mirrors resolveDocLink() in src/features/docs/docMarkdown.ts: resolves a
 * relative .md link against the current shipped doc path and clamps parent
 * climbs (`../`) to the shipped /docs root.
 */
function resolveDocLink(currentDocPath, href) {
  const trimmed = (href ?? '').trim();
  if (!trimmed || !/\.md(?:[?#].*)?$/i.test(trimmed)) return null;
  if (/^[a-z][a-z0-9+.-]*:/i.test(trimmed)) return null;

  const [pathPart, fragment = ''] = splitFragment(trimmed);
  const baseSegments = normalizeDocPath(currentDocPath).split('/').slice(0, -1);
  const segments = pathPart.startsWith('/') ? [] : [...baseSegments];

  for (const segment of pathPart.replace(/^\/+/, '').split('/')) {
    if (!segment || segment === '.') continue;
    if (segment === '..') {
      segments.pop();
      continue;
    }
    segments.push(segment);
  }

  const resolved = normalizeDocPath(segments.join('/'));
  if (!resolved) return null;
  return { docKey: resolved, fragment };
}

/** Mirrors githubHeadingSlug() in src/features/docs/docMarkdown.ts. */
function githubHeadingSlug(value) {
  return value
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\p{M}\p{Pc} -]/gu, '')
    .replace(/ /g, '-');
}

function isTagStartChar(ch) {
  if (!ch) return false;
  const code = ch.charCodeAt(0);
  return (
    (code >= 65 && code <= 90) ||
    (code >= 97 && code <= 122) ||
    ch === '/' ||
    ch === '!' ||
    ch === '?'
  );
}

/**
 * Strips HTML markup from heading fragments using a linear character scanner
 * instead of regex replacement so nested or quoted attributes are handled
 * cleanly without multi-character sanitization pitfalls.
 */
export function stripHtmlTags(html) {
  let out = '';
  let inTag = false;
  let quote = '';

  for (let i = 0; i < html.length; i += 1) {
    const ch = html[i];
    if (inTag) {
      if (quote) {
        if (ch === quote) quote = '';
      } else if (ch === '"' || ch === "'") {
        quote = ch;
      } else if (ch === '>') {
        inTag = false;
      }
      continue;
    }

    if (ch === '<' && isTagStartChar(html[i + 1])) {
      inTag = true;
      quote = '';
      continue;
    }

    out += ch;
  }

  return out;
}

export function isForbiddenGithubTreeUrl(href) {
  let parsed;
  try {
    parsed = new URL(href);
  } catch {
    return false;
  }

  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return false;
  }

  return (
    parsed.hostname.toLowerCase() === FORBIDDEN_GITHUB_HOST &&
    parsed.pathname.toLowerCase().startsWith(FORBIDDEN_GITHUB_TREE_PATH_PREFIX)
  );
}

function decodeHtmlEntities(text) {
  return text
    .replace(/&#x([0-9a-f]+);/gi, (_, hex) => String.fromCodePoint(Number.parseInt(hex, 16)))
    .replace(/&#(\d+);/g, (_, dec) => String.fromCodePoint(Number.parseInt(dec, 10)))
    .replace(/&quot;/g, '"')
    .replace(/&#39;|&apos;/g, "'")
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&amp;/g, '&');
}

function collectMarkdownFiles(dir, prefix = '') {
  if (!fs.existsSync(dir)) return [];
  const results = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const relative = prefix ? `${prefix}/${entry.name}` : entry.name;
    const fullPath = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      results.push(...collectMarkdownFiles(fullPath, relative));
    } else if (entry.isFile() && entry.name.endsWith('.md')) {
      results.push(relative);
    }
  }
  return results.sort();
}

function extractDocumentIds(html) {
  const ids = new Set();
  for (const match of html.matchAll(/\bid="([^"]+)"/gi)) {
    ids.add(decodeHtmlEntities(match[1]));
  }

  const occurrences = Object.create(null);
  const slug = (text) => {
    const base = githubHeadingSlug(text);
    if (Object.prototype.hasOwnProperty.call(occurrences, base)) {
      occurrences[base] += 1;
      return `${base}-${occurrences[base]}`;
    }
    occurrences[base] = 0;
    return base;
  };

  for (const match of html.matchAll(/<h[1-6]([^>]*)>([\s\S]*?)<\/h[1-6]>/gi)) {
    const attrs = match[1] ?? '';
    if (/\bid="/i.test(attrs)) continue;
    const plainText = decodeHtmlEntities(stripHtmlTags(match[2]));
    let id = slug(plainText);
    while (ids.has(id)) id = slug(plainText);
    ids.add(id);
  }
  return ids;
}

function extractLinksAndImages(html) {
  const anchors = [];
  for (const match of html.matchAll(/<a\b[^>]*\bhref="([^"]*)"[^>]*>/gi)) {
    anchors.push(decodeHtmlEntities(match[1]));
  }
  const images = [];
  for (const match of html.matchAll(/<img\b[^>]*\bsrc="([^"]*)"[^>]*>/gi)) {
    images.push(decodeHtmlEntities(match[1]));
  }
  return { anchors, images };
}

function decodeFragment(rawFragment) {
  const hashIndex = rawFragment.indexOf('#');
  if (hashIndex < 0) return { present: false, id: '', invalid: false };
  const rawId = rawFragment.slice(hashIndex + 1);
  if (!rawId) return { present: false, id: '', invalid: false };
  try {
    return { present: true, id: decodeURIComponent(rawId), invalid: false };
  } catch {
    return { present: true, id: rawId, invalid: true };
  }
}

export function auditShippedDocsLinks(docsDir = DEFAULT_DOCS_DIR) {
  const markdownFiles = collectMarkdownFiles(docsDir);
  if (markdownFiles.length === 0) {
    return {
      docCount: 0,
      internalLinkCount: 0,
      findings: [`No shipped Markdown files found under ${docsDir}.`],
    };
  }

  const renderedByDoc = new Map();
  const idsByDoc = new Map();

  for (const relative of markdownFiles) {
    const docKey = normalizeDocPath(relative);
    const markdown = fs.readFileSync(path.join(docsDir, ...relative.split('/')), 'utf8');
    const html = marked.parse(markdown, { gfm: true, breaks: false, async: false });
    renderedByDoc.set(docKey, { relative, html });
    idsByDoc.set(docKey, extractDocumentIds(html));
  }

  const findings = [];
  let internalLinkCount = 0;

  for (const [docKey, { relative, html }] of renderedByDoc.entries()) {
    const { anchors, images } = extractLinksAndImages(html);

    for (const rawHref of anchors) {
      const href = rawHref.trim();
      if (!href) continue;

      if (isForbiddenGithubTreeUrl(href)) {
        findings.push(
          `${relative}: forbidden GitHub tree link "${href}" (link the shipped Help path instead)`,
        );
        continue;
      }

      if (/^(?:https?:|mailto:)/i.test(href)) {
        continue;
      }

      if (href.startsWith('#')) {
        internalLinkCount += 1;
        const fragment = decodeFragment(href);
        if (fragment.invalid) {
          findings.push(`${relative}: malformed fragment link "${href}"`);
        } else if (fragment.present && !idsByDoc.get(docKey).has(fragment.id)) {
          findings.push(
            `${relative}: broken intra-document anchor "${href}" (no heading id "${fragment.id}")`,
          );
        }
        continue;
      }

      if (href.startsWith('/docs/')) {
        internalLinkCount += 1;
        const [pathPart, rawFragment = ''] = splitFragment(href);
        const targetDoc = normalizeDocPath(pathPart);
        if (!idsByDoc.has(targetDoc)) {
          findings.push(
            `${relative}: broken in-app Help link "${href}" (no shipped doc "${targetDoc}.md")`,
          );
          continue;
        }
        const fragment = decodeFragment(rawFragment);
        if (fragment.invalid) {
          findings.push(`${relative}: malformed fragment in "${href}"`);
        } else if (fragment.present && !idsByDoc.get(targetDoc).has(fragment.id)) {
          findings.push(
            `${relative}: broken anchor "${href}" (no heading id "${fragment.id}" in ${renderedByDoc.get(targetDoc).relative})`,
          );
        }
        continue;
      }

      const resolved = resolveDocLink(relative, href);
      if (resolved) {
        internalLinkCount += 1;
        if (!idsByDoc.has(resolved.docKey)) {
          findings.push(
            `${relative}: broken shipped Help link "${href}" (resolved to "${resolved.docKey}.md", which is not shipped under public/docs/)`,
          );
          continue;
        }
        const fragment = decodeFragment(resolved.fragment);
        if (fragment.invalid) {
          findings.push(`${relative}: malformed fragment in "${href}"`);
        } else if (fragment.present && !idsByDoc.get(resolved.docKey).has(fragment.id)) {
          findings.push(
            `${relative}: broken anchor "${href}" (no heading id "${fragment.id}" in ${renderedByDoc.get(resolved.docKey).relative})`,
          );
        }
        continue;
      }

      const baselineKey = `${relative} -> ${href}`;
      if (PREEXISTING_REPO_RELATIVE_LINKS.has(baselineKey)) {
        continue;
      }

      findings.push(
        `${relative}: non-shipped relative link "${href}" breaks inside the in-app Help viewer (use inline code for repo paths or link a shipped Help guide)`,
      );
    }

    for (const rawSrc of images) {
      const src = rawSrc.trim();
      if (!src || /^(?:https?:|data:)/i.test(src)) continue;
      findings.push(
        `${relative}: relative image "${src}" is not mirrored under public/docs/ and breaks inside in-app Help`,
      );
    }
  }

  return {
    docCount: markdownFiles.length,
    internalLinkCount,
    findings,
  };
}

const isMainModule = process.argv[1]
  ? pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url
  : false;

if (isMainModule) {
  const result = auditShippedDocsLinks();
  if (result.findings.length > 0) {
    console.error('Shipped docs links audit failed:\n');
    for (const finding of result.findings) {
      console.error(`- ${finding}`);
    }
    process.exit(1);
  }
  console.log(
    `Shipped docs links audit passed (${result.docCount} docs, ${result.internalLinkCount} internal links checked).`,
  );
}
