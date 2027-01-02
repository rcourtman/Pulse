export const REDACTED_DEAD_MAN_PING_URL = '***REDACTED***';
export const MAX_DEAD_MAN_PING_URL_LENGTH = 2048;

const ENDPOINT_SUFFIX_RE = /\/(start|fail|log)$/i;
const SCHEME_PREFIX_RE = /^[a-zA-Z][a-zA-Z\d+.-]*:/;
const HOST_PORT_PREFIX_RE = /^(?:[a-zA-Z\d.-]+|\[[0-9a-fA-F:]+\]):\d+(?:[/?#]|$)/;
const HTTP_SCHEME_PREFIX_RE = /^https?:\/\//i;
const DUPLICATE_HTTP_SCHEME_RE = /^https?:\/\/(https?:\/\/.+)$/i;
const WRAPPED_URL_RE = /^(?:(["'`])(.+)\1|<([^<>]+)>)$/;
const EMBEDDED_HTTP_URL_RE = /https?:\/\/[^\s"'`<>]+/gi;
const PLACEHOLDER_TOKEN_RE = /<[a-z0-9_.-]+>|\{[a-z0-9_.-]+\}/i;
const PLACEHOLDER_SEGMENT_RE =
  /(?:^|\/)(?:your[-_](?:uuid|check[-_]?id|ping[-_]?key|token|slug)(?:[-_]here)?|replace[-_]?me)(?:\/|$)/i;
const UUID_RE = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}';
const HEALTHCHECKS_DASHBOARD_RE = new RegExp(`^/checks/(${UUID_RE})(?:/(?:details|log))?$`, 'i');
const UUID_EXIT_CODE_RE = new RegExp(`/${UUID_RE}/(0|[1-9]\\d{0,2})$`, 'i');
const CLOUD_METADATA_HOST_RE =
  /^(?:metadata\.google\.internal|metadata\.goog|169\.254\.(?:169|170)\.\d{1,3}|100\.100\.100\.200|192\.0\.0\.192|168\.63\.129\.16|fd00:ec2:(?::|0:0:)[0-9a-f:]*|fd20:ce::254|::ffff:(?:169\.254\.(?:169|170)\.\d{1,3}|a9fe:a[9a][0-9a-f]{2}|100\.100\.100\.200|6464:64c8|192\.0\.0\.192|c000:c0|168\.63\.129\.16|a83f:8110))$/i;
const SAME_HOST_RE =
  /^(?:(?:.+\.)?localhost|0\.0\.0\.0|::|::1|127(?:\.\d{1,3}){3}|169\.254(?:\.\d{1,3}){2}|224\.0\.0\.\d{1,3}|fe[89ab][0-9a-f]:[0-9a-f:]*|ff[0-9a-f]2:[0-9a-f:]*|::ffff:(?:127(?:\.\d{1,3}){3}|7f[0-9a-f]{2}:[0-9a-f]{1,4}|0\.0\.0\.0|0:0|169\.254(?:\.\d{1,3}){2}|a9fe:[0-9a-f]{1,4}|224\.0\.0\.\d{1,3}|e000:[0-9a-f]{1,2}))$/i;
const PLACEHOLDER_MSG =
  'Replace the placeholder in the watchdog ping URL with your actual check URL.';
const DASHBOARD_MSG = 'Use the Healthchecks ping URL (hc-ping.com), not the web dashboard URL.';

interface DeadManPingUrlIssue {
  message: string;
  actionLabel?: string;
  suggestedUrl?: string;
}

const makeIssue = (m: string, actionLabel?: string, suggestedUrl?: string): DeadManPingUrlIssue =>
  suggestedUrl && actionLabel ? { message: m, actionLabel, suggestedUrl } : { message: m };

const hasControlOrWhitespace = (value: string) =>
  [...value].some((ch) => ch.charCodeAt(0) <= 0x20 || ch.charCodeAt(0) === 0x7f || /\s/.test(ch));

const decodePart = (value: string) => {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
};

function stripEndpointSuffix(rawUrl: string, suffixSegment: string): string | undefined {
  const q = rawUrl.indexOf('?');
  const [base, query] = q === -1 ? [rawUrl, ''] : [rawUrl.slice(0, q), rawUrl.slice(q)];
  const pattern = new RegExp(`(?:/|%2f)${suffixSegment}(?:/|%2f)*$`, 'i');
  if (!pattern.test(base)) return undefined;
  const stripped = `${base.replace(pattern, '')}${query}`;
  return stripped && stripped !== rawUrl ? stripped : undefined;
}

function resolveSuggestedUrl(candidate: string): string | undefined {
  let current = candidate.trim();
  for (let step = 0; step < 3; step += 1) {
    const issue = validateDeadManPingUrl(current, false);
    if (!issue) return current;
    if (!issue.suggestedUrl || issue.suggestedUrl === current) return undefined;
    current = issue.suggestedUrl;
  }
  return validateDeadManPingUrl(current, false) ? undefined : current;
}

function validateDeadManPingUrl(
  rawValue: string,
  allowNested: boolean,
): DeadManPingUrlIssue | null {
  const trimmed = rawValue.trim();
  if (!trimmed || trimmed === REDACTED_DEAD_MAN_PING_URL) return null;
  if (trimmed.length > MAX_DEAD_MAN_PING_URL_LENGTH) {
    return makeIssue(`Watchdog ping URL cannot exceed ${MAX_DEAD_MAN_PING_URL_LENGTH} characters.`);
  }

  if (hasControlOrWhitespace(trimmed)) {
    if (allowNested && !HTTP_SCHEME_PREFIX_RE.test(trimmed)) {
      const matches = trimmed.match(EMBEDDED_HTTP_URL_RE);
      const suggested =
        matches?.length === 1
          ? resolveSuggestedUrl(matches[0].replace(/[),.;:]+$/, ''))
          : undefined;
      if (suggested) {
        return makeIssue('Paste only the ping URL, not the full command.', 'Use URL', suggested);
      }
    }
    return makeIssue('Watchdog ping URL must not contain spaces or line breaks.');
  }

  const wrapped = WRAPPED_URL_RE.exec(trimmed);
  const unwrapped = wrapped?.[2] ?? wrapped?.[3];
  const dupScheme = DUPLICATE_HTTP_SCHEME_RE.exec(trimmed)?.[1];
  const repairedInput = unwrapped && HTTP_SCHEME_PREFIX_RE.test(unwrapped) ? unwrapped : dupScheme;
  if (repairedInput) {
    return makeIssue(
      dupScheme
        ? 'Watchdog ping URL starts with a duplicate scheme.'
        : 'Remove surrounding quotes or brackets from the watchdog ping URL.',
      'Use URL',
      allowNested ? resolveSuggestedUrl(repairedInput) : undefined,
    );
  }

  if (!HTTP_SCHEME_PREFIX_RE.test(trimmed)) {
    const looksLikeHost =
      (!SCHEME_PREFIX_RE.test(trimmed) || HOST_PORT_PREFIX_RE.test(trimmed)) &&
      !trimmed.startsWith('//');
    if (!looksLikeHost) return makeIssue('Watchdog ping URL must use http:// or https://.');
    const candidateUrl = `https://${trimmed}`;
    const canSuggest =
      allowNested &&
      !validateDeadManPingUrl(candidateUrl, false) &&
      (/[.\[]/.test(new URL(candidateUrl).hostname) || HOST_PORT_PREFIX_RE.test(trimmed));
    return makeIssue(
      'Watchdog ping URL must start with http:// or https://.',
      'Add https://',
      canSuggest ? candidateUrl : undefined,
    );
  }

  if (PLACEHOLDER_TOKEN_RE.test(trimmed)) return makeIssue(PLACEHOLDER_MSG);

  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return makeIssue('Enter a valid http:// or https:// watchdog ping URL.');
  }

  if (!parsed.hostname) return makeIssue('Watchdog ping URL must include a host.');
  if (
    parsed.username ||
    parsed.password ||
    /^[^/?#]*@/.test(trimmed.slice(trimmed.indexOf('://') + 3))
  ) {
    return makeIssue(
      'Remove credentials (user:pass@) from the watchdog ping URL. Pulse rejects URLs with embedded credentials.',
    );
  }
  if (parsed.hash.length > 1) {
    const hashIndex = trimmed.indexOf('#');
    return makeIssue(
      'Watchdog ping URL must not include a #fragment.',
      'Remove fragment',
      hashIndex > 0 ? trimmed.slice(0, hashIndex) : undefined,
    );
  }

  const bareHost = parsed.hostname.toLowerCase().replace(/^\[|\]$|\.+$/g, '');
  if (CLOUD_METADATA_HOST_RE.test(bareHost)) {
    return makeIssue('Watchdog ping URL must not target a cloud metadata service.');
  }
  if (SAME_HOST_RE.test(bareHost)) {
    return makeIssue(
      'External watchdog must use a different host from Pulse. Localhost, loopback, and link-local addresses cannot detect host failure.',
    );
  }

  const decodedPath = decodePart(parsed.pathname).replace(/\/+$/, '');
  const lowerPath = decodedPath.toLowerCase();
  if (
    PLACEHOLDER_TOKEN_RE.test(decodedPath) ||
    PLACEHOLDER_SEGMENT_RE.test(lowerPath) ||
    PLACEHOLDER_TOKEN_RE.test(decodePart(parsed.search))
  ) {
    return makeIssue(PLACEHOLDER_MSG);
  }

  const host = bareHost.replace(/^www\./, '');
  if (host === 'hc-ping.com' && !lowerPath) {
    return makeIssue('Include the check ID or slug in the hc-ping.com ping URL.');
  }
  const dashboardMatch = HEALTHCHECKS_DASHBOARD_RE.exec(decodedPath);
  if (host === 'healthchecks.io') {
    if (dashboardMatch) {
      return makeIssue(DASHBOARD_MSG, 'Use ping URL', `https://hc-ping.com/${dashboardMatch[1]}`);
    }
    if (!lowerPath || lowerPath.startsWith('/checks') || lowerPath.startsWith('/projects')) {
      return makeIssue(DASHBOARD_MSG);
    }
  } else if (dashboardMatch && lowerPath.endsWith('/details')) {
    return makeIssue('Use the check ping URL, not the Healthchecks details page URL.');
  }

  const exitCode = UUID_EXIT_CODE_RE.exec(decodedPath)?.[1];
  const badSuffix =
    ENDPOINT_SUFFIX_RE.exec(lowerPath)?.[1] ??
    (exitCode !== undefined && Number(exitCode) <= 255 ? exitCode : undefined);
  if (badSuffix) {
    return makeIssue(
      `Use the base success ping URL without /${badSuffix}. Pulse appends /fail automatically when monitoring stalls.`,
      'Use base URL',
      stripEndpointSuffix(trimmed, badSuffix),
    );
  }

  return null;
}

export const getDeadManPingUrlIssue = (rawValue: string): DeadManPingUrlIssue | null =>
  validateDeadManPingUrl(rawValue, true);

export const getDeadManPingUrlValidationError = (rawValue: string): string | null =>
  getDeadManPingUrlIssue(rawValue)?.message ?? null;
