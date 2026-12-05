#!/usr/bin/env node
// Keeps the feature release list honest.
//
// Context: on 19 November 2026 the map was a day from a release candidate
// after two days of work and no beta, and its guide was already linked from
// the docs index. Work lands on `main` at once and `main` ships every week,
// so a new feature is listed in src/utils/featureReleases.json and shown only
// in the builds its stage names (see src/utils/featureReleases.ts).
//
// This audit refuses:
//   - an entry that is not spelled the way the app reads it;
//   - a stage past `build` with no `approval` line. Only Richard moves a
//     feature to `preview` or `released`; the line says who said so and when;
//   - a link to a feature's guide from any shipped guide or release note
//     before the feature is released. A stable build carries those pages, so
//     a link there tells every user about a page they cannot open.
//
// Governance markdown under docs/release-control/ is not a shipped guide and
// is not scanned.
import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';

const ROOT = process.cwd();
const REPO_ROOT = path.resolve(ROOT, '..');
const REGISTRY_PATH = path.join(ROOT, 'src', 'utils', 'featureReleases.json');
const STAGES = ['build', 'preview', 'released'];
const SKIP_PREFIXES = ['docs/release-control/'];
const SCANNED = ['docs', 'README.md', 'frontend-modern/public/docs'];
const GUIDE_NAME = /^[A-Za-z0-9][A-Za-z0-9._-]*\.md$/;
const isValidGuideName = (guide) =>
  typeof guide === 'string' && GUIDE_NAME.test(guide) && !guide.includes('..');

function fail(message) {
  console.error(`feature-release-audit: ${message}`);
  process.exit(2);
}

function readRegistry() {
  let parsed;
  try {
    parsed = JSON.parse(fs.readFileSync(REGISTRY_PATH, 'utf8'));
  } catch (error) {
    fail(`unable to read ${path.relative(REPO_ROOT, REGISTRY_PATH)}: ${error.message}`);
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    fail('the feature release list must be an object of features');
  }
  return parsed;
}

function trackedMarkdown() {
  let tracked;
  try {
    tracked = execFileSync('git', ['-C', REPO_ROOT, 'ls-files', '-z', '--', ...SCANNED], {
      encoding: 'utf8',
      maxBuffer: 64 * 1024 * 1024,
    });
  } catch (error) {
    fail(`unable to enumerate tracked guides: ${error.message}`);
  }
  return tracked
    .split('\0')
    .filter(Boolean)
    .filter((relative) => relative.endsWith('.md'))
    .filter((relative) => !SKIP_PREFIXES.some((prefix) => relative.startsWith(prefix)));
}

const escapeRegExp = (text) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

// `MAP.md` as a file, or `docs/MAP` as the app addresses it, in any case, as
// the docs page resolves both. `ROADMAP.md` and `docs/MAPPING` are other
// pages. A mention that is not a link counts too: it names a page the reader
// cannot open.
function guideReference(guide) {
  const file = escapeRegExp(guide);
  const stem = escapeRegExp(guide.replace(/\.md$/, ''));
  return new RegExp(`(?<![\\w-])${file}(?!\\w)|(?<![\\w-])docs/${stem}(?![\\w.-])`, 'i');
}

const problems = [];
const registry = readRegistry();
const held = [];

for (const [id, entry] of Object.entries(registry)) {
  if (!entry || typeof entry !== 'object' || Array.isArray(entry)) {
    problems.push(`${id}: the entry must be an object`);
    continue;
  }
  if (typeof entry.name !== 'string' || !entry.name.trim()) {
    problems.push(`${id}: "name" must say what users call the feature`);
  }
  if (!STAGES.includes(entry.stage)) {
    problems.push(`${id}: "stage" must be one of ${STAGES.join(', ')}`);
  }
  const guides = Array.isArray(entry.guides) ? entry.guides : null;
  if (!guides || guides.some((guide) => !isValidGuideName(guide))) {
    problems.push(`${id}: "guides" must list file names under docs/, such as "MAP.md"`);
  }
  if (Object.prototype.hasOwnProperty.call(entry, 'releaseNoteNames')) {
    if (
      !Array.isArray(entry.releaseNoteNames) ||
      entry.releaseNoteNames.length === 0 ||
      entry.releaseNoteNames.some((alias) => typeof alias !== 'string' || !alias.trim())
    ) {
      problems.push(
        `${id}: "releaseNoteNames" must be a non-empty array of non-empty strings when set`,
      );
    }
  }
  if (Object.prototype.hasOwnProperty.call(entry, 'ownedPaths')) {
    const isCanonicalOwnedPath = (p) => {
      if (typeof p !== 'string' || !p || p !== p.trim()) return false;
      if (p.startsWith('/') || p.includes('\\') || p.includes('//')) return false;
      const stripped = p.endsWith('/') ? p.slice(0, -1) : p;
      if (!stripped) return false;
      const parts = stripped.split('/');
      return parts.every((part) => part !== '' && part !== '.' && part !== '..');
    };
    if (
      !Array.isArray(entry.ownedPaths) ||
      entry.ownedPaths.length === 0 ||
      entry.ownedPaths.some((p) => !isCanonicalOwnedPath(p))
    ) {
      problems.push(
        `${id}: "ownedPaths" must be a non-empty array of canonical repo-relative paths when set`,
      );
    }
  }
  if (entry.stage !== 'build' && STAGES.includes(entry.stage)) {
    if (typeof entry.approval !== 'string' || !entry.approval.trim()) {
      problems.push(
        `${id}: stage "${entry.stage}" needs an "approval" line saying who moved it and when. ` +
          'Only Richard moves a feature past build.',
      );
    }
  }
  if (guides && entry.stage !== 'released') {
    for (const guide of guides) {
      if (isValidGuideName(guide)) held.push({ id, guide });
    }
  }
}

const MD_INLINE_LINK =
  /!?\[((?:[^\[\]]|\[[^\]]*\])*)\]\(\s*(?:<([^>\n]+)>|([^\s)\n]+))(?:\s+(?:"[^"]*"|'[^']*'|\([^)]*\)))?\s*\)/g;
const HTML_LINK_ATTR = /<(?:a|img)\b[^>]*?\b(?:href|src)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/gi;
const MD_REF_DEF = /^[ \t]{0,3}\[([^\]]+)\]:[ \t]*<?([^\s>]+)>?(?:[ \t]+.*)?$/;
const MD_REF_DEF_HEADER = /^[ \t]{0,3}\[([^\]]+)\]:[ \t]*$/;
const MD_REF_DEF_CONT = /^[ \t]*<?([^\s>]+)>?(?:[ \t]+.*)?$/;
const MD_REF_USAGE = /!?\[([^\]]+)\]\[([^\]]*)\]/g;
const MD_SHORTCUT_REF = /!?\[([^\]\n]+)\](?![(\[])/g;
const MD_AUTOLINK = /<((?:https?:)?\/\/[^>\s]+)>/gi;
const MD_BARE_URL = /(?<![\w@])((?:https?:)?\/\/[^\s<>()\[\]"']+)/gi;
const PULSE_LOCAL_TLDS = new Set(['local', 'lan', 'home', 'arpa', 'internal', 'home.arpa']);
const PULSE_GITHUB_PREFIX =
  /^\/rcourtman\/pulse\/(?:(?:blob|raw|tree|edit)\/.+?\/|(?=.+?\/))(.*)$/i;

function isPulseHost(hostname) {
  const host = hostname.trim().toLowerCase().replace(/\.$/, '');
  if (!host) return false;
  if (host === 'localhost' || host.endsWith('.ts.net')) return true;
  if (
    /^(?:127\.|10\.|192\.168\.|172\.(?:1[6-9]|2\d|3[01])\.|169\.254\.)/.test(host) ||
    host === '::1'
  ) {
    return true;
  }
  const labels = host.split('.');
  if (PULSE_LOCAL_TLDS.has(labels[labels.length - 1])) return true;
  if (host === 'pulserelay.pro' || host.endsWith('.pulserelay.pro')) return true;
  return labels.some((l) => l === 'pulse' || l.startsWith('pulse-') || l.endsWith('-pulse'));
}

function classifyAuditDestination(rawDest, docRelativePath) {
  const cleaned = rawDest.trim().replace(/[.,;:!?'"]+$/, '');
  if (!cleaned) return { scope: 'external', target: '' };
  if (!/^[a-z][a-z0-9+.-]*:/i.test(cleaned) && !cleaned.startsWith('//')) {
    const baseDir = path.posix.dirname('/' + docRelativePath);
    let rawPath = cleaned.split(/[?#]/)[0];
    for (let i = 0; i < 2; i += 1) {
      try {
        const next = decodeURIComponent(rawPath);
        if (next === rawPath) break;
        rawPath = next;
      } catch {
        break;
      }
    }
    const resolved = rawPath.startsWith('/')
      ? path.posix.normalize(rawPath)
      : path.posix.normalize(path.posix.join(baseDir, rawPath));
    return { scope: 'pulse', target: resolved };
  }
  let parsed;
  try {
    parsed = new URL(cleaned.startsWith('//') ? `https:${cleaned}` : cleaned);
  } catch {
    return { scope: 'external', target: '' };
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return { scope: 'external', target: '' };
  }
  const host = parsed.hostname.toLowerCase();
  let decodedPath = parsed.pathname;
  try {
    decodedPath = decodeURIComponent(decodedPath);
  } catch {
    // keep raw path
  }
  if (host === 'github.com' || host === 'www.github.com' || host === 'raw.githubusercontent.com') {
    const match = decodedPath.match(PULSE_GITHUB_PREFIX);
    if (match) {
      return { scope: 'pulse-repo', target: path.posix.normalize('/' + match[1]) };
    }
    return { scope: 'external', target: '' };
  }
  if (isPulseHost(host)) {
    return { scope: 'pulse', target: path.posix.normalize(decodedPath) };
  }
  return { scope: 'external', target: '' };
}

function collectDocumentRefDefs(lines) {
  const refDefs = new Map();
  const refDefLines = new Set();
  const refDefEntries = [];
  let inFence = false;
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];
    if (line.trim().startsWith('```')) {
      inFence = !inFence;
      continue;
    }
    if (inFence) continue;
    const single = line.match(MD_REF_DEF);
    if (single) {
      const key = single[1].trim().toLowerCase().replace(/\s+/g, ' ');
      const dest = single[2].trim();
      if (!refDefs.has(key)) refDefs.set(key, dest);
      refDefLines.add(i);
      refDefEntries.push({ lineNo: i + 1, dest });
      continue;
    }
    const hdr = line.match(MD_REF_DEF_HEADER);
    if (hdr && i + 1 < lines.length && !lines[i + 1].trim().startsWith('```')) {
      const cont = lines[i + 1].match(MD_REF_DEF_CONT);
      if (cont) {
        const key = hdr[1].trim().toLowerCase().replace(/\s+/g, ' ');
        const dest = cont[1].trim();
        if (!refDefs.has(key)) refDefs.set(key, dest);
        refDefLines.add(i);
        refDefLines.add(i + 1);
        refDefEntries.push({ lineNo: i + 2, dest });
        i += 1;
      }
    }
  }
  return { refDefs, refDefLines, refDefEntries };
}

function linePointsToHeldGuide(line, docRelativePath, reference, refDefs) {
  const destinations = [];
  for (const m of line.matchAll(MD_INLINE_LINK)) {
    const dest = (m[2] || m[3] || '').trim();
    if (dest) destinations.push(dest);
  }
  const withoutInline = line.replace(MD_INLINE_LINK, ' ');
  for (const m of withoutInline.matchAll(MD_REF_USAGE)) {
    const key = (m[2] || m[1]).trim().toLowerCase().replace(/\s+/g, ' ');
    if (refDefs.has(key)) destinations.push(refDefs.get(key));
  }
  const withoutRefPairs = withoutInline.replace(MD_REF_USAGE, ' ');
  for (const m of withoutRefPairs.matchAll(MD_SHORTCUT_REF)) {
    const key = m[1].trim().toLowerCase().replace(/\s+/g, ' ');
    if (refDefs.has(key)) destinations.push(refDefs.get(key));
  }
  for (const m of line.matchAll(MD_AUTOLINK)) {
    destinations.push(m[1]);
  }
  for (const m of line.matchAll(HTML_LINK_ATTR)) {
    const dest = (m[1] || m[2] || m[3] || '').trim();
    if (dest) destinations.push(dest);
  }
  const withoutInlineAndAuto = line
    .replace(MD_INLINE_LINK, ' ')
    .replace(HTML_LINK_ATTR, ' ')
    .replace(MD_AUTOLINK, ' ');
  for (const m of withoutInlineAndAuto.matchAll(MD_BARE_URL)) {
    destinations.push(m[1]);
  }
  const visible = line
    .replace(MD_INLINE_LINK, '$1')
    .replace(HTML_LINK_ATTR, ' ')
    .replace(MD_AUTOLINK, ' ')
    .replace(MD_BARE_URL, ' ')
    .replace(/\/(?:\.\/)+/g, '/');
  if (reference.test(visible)) return true;
  for (const dest of destinations) {
    const { scope, target } = classifyAuditDestination(dest, docRelativePath);
    if ((scope === 'pulse' || scope === 'pulse-repo') && target && reference.test(target)) {
      return true;
    }
  }
  return false;
}

if (held.length > 0) {
  const documents = trackedMarkdown();
  for (const { id, guide } of held) {
    const own = new Set([`docs/${guide}`, `frontend-modern/public/docs/${guide}`]);
    if (!documents.includes(`docs/${guide}`)) {
      problems.push(`${id}: guide docs/${guide} is not a tracked file`);
    }
    const reference = guideReference(guide);
    for (const relative of documents) {
      if (own.has(relative)) continue;
      let text;
      try {
        text = fs.readFileSync(path.join(REPO_ROOT, ...relative.split('/')), 'utf8');
      } catch {
        continue;
      }
      const lines = text.split('\n');
      const { refDefs, refDefLines, refDefEntries } = collectDocumentRefDefs(lines);
      const flaggedLines = new Set();
      for (const { lineNo, dest } of refDefEntries) {
        const { scope, target } = classifyAuditDestination(dest, relative);
        if ((scope === 'pulse' || scope === 'pulse-repo') && target && reference.test(target)) {
          flaggedLines.add(lineNo);
        }
      }
      for (let index = 0; index < lines.length; index += 1) {
        if (refDefLines.has(index)) continue;
        if (linePointsToHeldGuide(lines[index], relative, reference, refDefs)) {
          flaggedLines.add(index + 1);
        }
      }
      for (const lineNo of Array.from(flaggedLines).sort((a, b) => a - b)) {
        problems.push(
          `${relative}:${lineNo} points to ${guide}, the guide of "${id}", which is not released`,
        );
      }
    }
  }
}

if (problems.length > 0) {
  console.error('feature-release-audit: the feature release list does not hold:');
  for (const problem of problems) console.error(`  ${problem}`);
  console.error('');
  console.error(
    'A feature that is not released is shown only in the builds its stage names, and the\n' +
      'guides and release notes that ship to everyone do not point to it. Remove the link,\n' +
      "or release the feature on Richard's word. See src/utils/featureReleases.ts.",
  );
  process.exit(1);
}

console.log(
  `feature-release-audit: ${Object.keys(registry).length} feature(s) listed, ` +
    `${held.length} guide(s) held back and unlinked.`,
);
