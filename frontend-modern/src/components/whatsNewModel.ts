// Model logic for the release preview and post-update changelog.
import { isFeatureAvailable } from '@/utils/featureReleases';
import { marked } from 'marked';
import { normalizeReleaseVersion } from './updateVersion';

type Heading = {
  index: number;
  level: number;
  title: string;
};

const headingMatch = (line: string) => line.trim().match(/^(#{1,6})\s+(.*)$/);

const headingsIn = (lines: string[]): Heading[] => {
  let fence: string | undefined;
  return lines.flatMap((line, index) => {
    const marker = line.trim().match(/^(`{3,}|~{3,})/);
    if (marker) {
      if (!fence) fence = marker[1];
      else if (marker[1][0] === fence[0] && marker[1].length >= fence.length) fence = undefined;
      return [];
    }
    if (fence) return [];
    const match = headingMatch(line);
    return match ? [{ index, level: match[1].length, title: match[2].trim() }] : [];
  });
};

const sectionBody = (lines: string[], headings: Heading[], headingIndex: number): string => {
  const heading = headings[headingIndex];
  const nextHeading = headings
    .slice(headingIndex + 1)
    .find((candidate) => candidate.level <= heading.level);
  return lines
    .slice(heading.index + 1, nextHeading?.index ?? lines.length)
    .join('\n')
    .trim();
};

/**
 * Extract the compact pre-update summary from a GitHub release body. Current
 * customer-facing notes use `Highlights`; older packets may carry only
 * `What's improved`.
 */
export const extractHighlights = (markdown: string): string | null => {
  const lines = markdown.replace(/\r\n/g, '\n').split('\n');
  const headings = headingsIn(lines);
  const highlightsIndex = headings.findIndex((heading) => /^highlights\b/i.test(heading.title));
  const improvementsIndex = headings.findIndex((heading) =>
    /^what(?:'|’)s improved\b/i.test(heading.title),
  );
  const headingIndex = highlightsIndex === -1 ? improvementsIndex : highlightsIndex;
  if (headingIndex === -1) {
    return null;
  }

  const content = sectionBody(lines, headings, headingIndex);
  return content || null;
};

const CHANGELOG_SECTION_LABELS: Readonly<Record<string, string>> = {
  added: 'Added',
  'new features': 'Added',
  improved: 'Improved',
  improvements: 'Improved',
  "what's improved": 'Improved',
  'what’s improved': 'Improved',
  changed: 'Changed',
  fixed: 'Fixed',
  fixes: 'Fixed',
  'bug fixes': 'Fixed',
  security: 'Security',
  deprecated: 'Deprecated',
  removed: 'Removed',
  'alerts and notifications': 'Alerts and notifications',
  'disks and storage': 'Disks and storage',
  'proxmox, pbs and backups': 'Proxmox, PBS and backups',
  'truenas, vsphere and docker': 'TrueNAS, vSphere and Docker',
  'install, updates and agents': 'Install, updates and agents',
  'updates and agents': 'Updates and agents',
  'pulse pro, ai and hosted': 'Pulse Pro, AI and hosted',
  'monitoring and service health': 'Monitoring and service health',
  'other improvements': 'Other improvements',
};

export type ReleaseVisual = {
  id: string;
  title: string;
  description: string;
  section?: string;
  route?: string;
  before?: string;
  after: string;
};

type ReleaseChangeGroup = {
  label: string;
  body: string;
  itemCount: number;
  previewTitles: string[];
};

export type WhatsNewContent = {
  highlights: string[];
  breakingChanges: string | null;
  knownIssues: string | null;
  knownIssuesCount: number;
  changeGroups: ReleaseChangeGroup[];
  changes: string | null;
  important: string | null;
  upgradeNotes: string | null;
  upgradeNotesCount: number;
  visuals: ReleaseVisual[];
};

const countMarkdownItems = (markdown: string): number => {
  const tokens = marked.lexer(markdown);
  let listItems = 0;
  let blockItems = 0;
  for (const token of tokens) {
    if (token.type === 'list') {
      listItems += token.items.length;
    } else if (token.type === 'paragraph' || token.type === 'blockquote') {
      blockItems += 1;
    }
  }
  return listItems > 0 ? listItems : blockItems;
};

const extractPreviewTitles = (markdown: string, limit = 3): string[] => {
  const tokens = marked.lexer(markdown);
  const titles: string[] = [];
  for (const token of tokens) {
    if (token.type !== 'list') continue;
    for (const item of token.items) {
      if (titles.length >= limit) return titles;
      const firstLine = item.text.split('\n')[0]?.trim() ?? '';
      const boldLead = firstLine.match(/^\*\*([^*]+?)\*\*/);
      if (!boldLead) continue;
      const cleaned = boldLead[1]
        .replace(/\s+/g, ' ')
        .trim()
        .replace(/[.:\s]+$/, '');
      if (cleaned && !titles.includes(cleaned)) {
        titles.push(cleaned);
      }
    }
  }
  return titles;
};

const extractHighlightItems = (lines: string[], headings: Heading[]): string[] => {
  const highlightsIndex = headings.findIndex((heading) => /^highlights\b/i.test(heading.title));
  if (highlightsIndex === -1) return [];
  const body = sectionBody(lines, headings, highlightsIndex);
  if (!body) return [];

  const tokens = marked.lexer(body);
  const items: string[] = [];
  for (const token of tokens) {
    if (token.type === 'list') {
      for (const item of token.items) {
        const text = item.text.trim();
        if (text) items.push(text);
      }
    }
  }
  if (items.length > 0) return items;

  return body
    .split('\n')
    .map((line) => line.replace(/^\s*[-*+]\s+/, '').trim())
    .filter(Boolean);
};

// Only published screenshot sidecars for this exact running release may load.
// PR images are copied into these assets by the release pipeline first.
const releaseImage = (href: string, version: string): RegExpMatchArray | null => {
  const base = `https://github.com/rcourtman/Pulse/releases/download/v${normalizeReleaseVersion(version)}/`;
  if (!isReleaseVersion(version) || !href.startsWith(base)) return null;
  return href
    .slice(base.length)
    .match(/^release-note-([a-z0-9]+(?:-[a-z0-9]+)*)-(before|now)\.png$/);
};

const ALLOWED_APP_ROUTE_PREFIXES = [
  '/proxmox',
  '/docker',
  '/kubernetes',
  '/truenas',
  '/vmware',
  '/machines',
  '/standalone',
  '/availability',
  '/alerts',
  '/patrol',
  '/actions',
  '/map',
  '/settings',
  '/storage',
  '/backups',
  '/workloads',
  '/nodes',
] as const;

export const sanitizeAppRoute = (raw: string): string | undefined => {
  const trimmed = raw.trim();
  if (
    !trimmed.startsWith('/') ||
    trimmed.startsWith('//') ||
    trimmed.includes('://') ||
    trimmed.includes('\\') ||
    /\s/.test(trimmed) ||
    Array.from(trimmed).some((ch) => ch.charCodeAt(0) < 32) ||
    trimmed.length > 200
  ) {
    return undefined;
  }
  const pathname = trimmed.split(/[?#]/, 1)[0];
  if (pathname === '/') return '/';
  if (pathname === '/software-updates')
    return isFeatureAvailable('softwareUpdates') ? pathname : undefined;
  if (pathname === '/summary') return isFeatureAvailable('summary') ? pathname : undefined;
  const matchesAllowed = ALLOWED_APP_ROUTE_PREFIXES.some(
    (prefix) => pathname === prefix || pathname.startsWith(`${prefix}/`),
  );
  // Strip demo-fixture query strings and fragments so deep links open the clean page.
  return matchesAllowed ? pathname : undefined;
};

export const routeActionLabel = (route: string): string => {
  const pathname = route.split(/[?#]/, 1)[0].toLowerCase();
  if (pathname === '/software-updates' && isFeatureAvailable('softwareUpdates'))
    return 'Open Software updates';
  if (pathname === '/summary' && isFeatureAvailable('summary')) return 'Open Summary';
  if (pathname === '/map' || pathname.startsWith('/map/')) return 'Open Map';
  if (pathname.startsWith('/alerts')) return 'Open Alerts';
  if (pathname.startsWith('/proxmox/backups') || pathname.startsWith('/backups')) {
    return 'Open Backups';
  }
  if (pathname.startsWith('/proxmox/storage') || pathname.startsWith('/storage')) {
    return 'Open Storage';
  }
  if (pathname.startsWith('/proxmox')) return 'Open Proxmox';
  if (pathname.startsWith('/docker')) return 'Open Docker';
  if (pathname.startsWith('/kubernetes')) return 'Open Kubernetes';
  if (pathname.startsWith('/truenas')) return 'Open TrueNAS';
  if (pathname.startsWith('/vmware')) return 'Open vSphere';
  if (pathname.startsWith('/machines') || pathname.startsWith('/standalone')) {
    return 'Open Machines';
  }
  if (pathname.startsWith('/availability')) return 'Open Availability';
  if (pathname.startsWith('/patrol')) return 'Open Patrol';
  if (pathname.startsWith('/actions')) return 'Open Actions';
  if (pathname.startsWith('/settings')) return 'Open Settings';
  if (pathname.startsWith('/workloads')) return 'Open Workloads';
  return 'Open in Pulse';
};

const normalizeVisualSection = (raw: string): string | undefined => {
  const normalized = raw.replace(/\s+/g, ' ').trim().toLowerCase();
  if (normalized === 'highlights') return 'Highlights';
  return CHANGELOG_SECTION_LABELS[normalized];
};

// A held feature's route is release metadata, never a visible caption.
const visualRoute = (raw: string) => {
  const route = sanitizeAppRoute(raw);
  if (!route && raw.trim().split(/[?#]/, 1)[0] === '/software-updates') {
    return { hidden: true, consumed: true };
  }
  return { route, consumed: !!route };
};

const parseVisualMetaParagraph = (
  paragraph: { text: string; tokens?: { type: string; text?: string }[] } | undefined,
): { section?: string; route?: string; consumed: boolean; hidden?: boolean } => {
  if (!paragraph?.tokens?.length) return { consumed: false };
  const tokens = paragraph.tokens;

  // Format 1: _Section_
  if (tokens.length === 1 && tokens[0].type === 'em' && tokens[0].text) {
    const section = normalizeVisualSection(tokens[0].text);
    if (section) return { section, consumed: true };
  }

  // Format 2: `/route`
  if (tokens.length === 1 && tokens[0].type === 'codespan' && tokens[0].text) {
    return visualRoute(tokens[0].text);
  }

  // Format 3: _Section_ · `/route`
  if (
    tokens.length === 3 &&
    tokens[0].type === 'em' &&
    tokens[0].text &&
    tokens[1].type === 'text' &&
    /^\s*[·•-]\s*$/.test(tokens[1].text ?? '') &&
    tokens[2].type === 'codespan' &&
    tokens[2].text
  ) {
    const section = normalizeVisualSection(tokens[0].text);
    const meta = visualRoute(tokens[2].text);
    return { ...meta, section, consumed: !!section || meta.consumed };
  }

  return { consumed: false };
};

export const extractReleaseVisuals = (markdown: string, version: string): ReleaseVisual[] => {
  const lines = markdown.replace(/\r\n/g, '\n').split('\n');
  const headings = headingsIn(lines);
  const visualIndex = headings.findIndex((heading) => /^see the difference$/i.test(heading.title));
  if (visualIndex === -1) return [];
  const visualLines = sectionBody(lines, headings, visualIndex).split('\n');
  const visualHeadings = headingsIn(visualLines);
  return visualHeadings.flatMap((heading, index) => {
    if (heading.level !== headings[visualIndex].level + 1) return [];
    const body = sectionBody(visualLines, visualHeadings, index);
    const tokens = marked.lexer(body);
    const images: { href: string; id: string; state: string }[] = [];
    marked.walkTokens(tokens, (token) => {
      if (token.type !== 'image') return;
      const match = releaseImage(token.href, version);
      if (match) images.push({ href: token.href, id: match[1], state: match[2] });
    });
    const after = images.find((image) => image.state === 'now');
    if (!after) return [];
    const before = images.find((image) => image.state === 'before' && image.id === after.id);
    const textParagraphs = tokens.filter(
      (token): token is Extract<(typeof tokens)[number], { type: 'paragraph' }> =>
        token.type === 'paragraph' && !token.tokens?.some((child) => child.type === 'image'),
    );
    const meta = parseVisualMetaParagraph(textParagraphs[0]);
    if (meta.hidden) return [];
    const descriptionParagraph = meta.consumed ? textParagraphs[1] : textParagraphs[0];
    return [
      {
        id: after.id,
        title: heading.title,
        description: descriptionParagraph ? descriptionParagraph.text : '',
        ...(meta.section ? { section: meta.section } : {}),
        ...(meta.route ? { route: meta.route } : {}),
        before: before?.href,
        after: after.href,
      },
    ];
  });
};

/**
 * Extract structured user-facing change groups from a published release body.
 */
const extractChangeGroups = (markdown: string): ReleaseChangeGroup[] => {
  const lines = markdown.replace(/\r\n/g, '\n').split('\n');
  const headings = headingsIn(lines);
  const groups: ReleaseChangeGroup[] = [];
  let coveredThrough = -1;

  headings.forEach((heading, headingIndex) => {
    if (heading.index <= coveredThrough) return;
    const normalizedTitle = heading.title.replace(/\s+/g, ' ').toLowerCase();
    const label = CHANGELOG_SECTION_LABELS[normalizedTitle];
    const separateSection = [
      'highlights',
      'see the difference',
      'before you upgrade',
      'upgrade notes',
      'known issues',
      'breaking changes',
    ].includes(normalizedTitle);
    if (label || separateSection) {
      const boundary = headings.slice(headingIndex + 1).find((next) => next.level <= heading.level);
      coveredThrough = (boundary?.index ?? lines.length) - 1;
    }
    if (!label) return;

    const body = sectionBody(lines, headings, headingIndex);
    if (body) {
      groups.push({
        label,
        body,
        itemCount: countMarkdownItems(body),
        previewTitles: extractPreviewTitles(body),
      });
    }
  });

  return groups;
};

/**
 * Read the same authored release body used by GitHub and the update preview.
 * Surfaces Highlights, Breaking changes, Known issues, visuals, structured
 * change groups, and Upgrade notes so the modal can keep large releases easy
 * to scan while still exposing every published detail.
 */
export const extractWhatsNew = (markdown: string, version: string): WhatsNewContent | null => {
  const lines = markdown.replace(/\r\n/g, '\n').split('\n');
  const headings = headingsIn(lines);
  const sectionMarkdown = (titles: ReadonlySet<string>, includeTitles = true) =>
    headings
      .flatMap((heading, index) => {
        if (!titles.has(heading.title.toLowerCase())) return [];
        const body = sectionBody(lines, headings, index);
        return body ? [includeTitles ? `### ${heading.title}\n\n${body}` : body] : [];
      })
      .join('\n\n') || null;

  const highlights = extractHighlightItems(lines, headings);
  const breakingChanges = sectionMarkdown(new Set(['breaking changes']), false);
  const knownIssues = sectionMarkdown(new Set(['known issues']), false);
  const knownIssuesCount = knownIssues ? countMarkdownItems(knownIssues) : 0;
  // Authored warning sections stay distinct so Breaking changes can always lead
  // while long Known issues lists stay compact until expanded.
  const important = sectionMarkdown(new Set(['known issues', 'breaking changes']));
  const upgradeNotes = sectionMarkdown(new Set(['before you upgrade', 'upgrade notes']), false);
  const upgradeNotesCount = upgradeNotes ? countMarkdownItems(upgradeNotes) : 0;
  const changeGroups = extractChangeGroups(markdown);
  const changes =
    (changeGroups.length > 0
      ? changeGroups.map((group) => `### ${group.label}\n\n${group.body}`).join('\n\n')
      : null) ?? extractHighlights(markdown);
  const visuals = extractReleaseVisuals(markdown, version);

  return highlights.length ||
    changeGroups.length ||
    changes ||
    important ||
    upgradeNotes ||
    visuals.length
    ? {
        highlights,
        breakingChanges,
        knownIssues,
        knownIssuesCount,
        changeGroups,
        changes,
        important,
        upgradeNotes,
        upgradeNotesCount,
        visuals,
      }
    : null;
};

/**
 * Build the post-update changelog from the user-facing change categories in a
 * published release body. Warnings, upgrade notes and visuals render
 * separately around it.
 */
export const extractChangelog = (markdown: string): string | null => {
  const groups = extractChangeGroups(markdown);
  return groups.length > 0
    ? groups.map((group) => `### ${group.label}\n\n${group.body}`).join('\n\n')
    : null;
};

// Dev builds carry -dirty or a -g<hash> suffix; they never correspond to a
// published release, so the banner should stay quiet for them.
export const isReleaseVersion = (version: string): boolean => {
  const trimmed = version.trim();
  return /^v?\d+\.\d+\.\d+(?:-(?:rc|alpha|beta)\.\d+)?$/.test(trimmed);
};
