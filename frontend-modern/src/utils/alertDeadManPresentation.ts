export const REDACTED_DEAD_MAN_PING_URL = '***REDACTED***';
export const MAX_DEAD_MAN_PING_URL_LENGTH = 2048;

const DEAD_MAN_ENDPOINT_SUFFIXES = ['/start', '/fail', '/log'] as const;
const SCHEME_PREFIX_RE = /^[a-zA-Z][a-zA-Z\d+.-]*:/;
const HOST_PORT_PREFIX_RE = /^(?:[a-zA-Z\d.-]+|\[[0-9a-fA-F:]+\]):\d+(?:[/?#]|$)/;
const HTTP_SCHEME_PREFIX_RE = /^https?:\/\//i;
const WHITESPACE_RE = /\s/;
const IPV4_LOOPBACK_RE = /^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$/;
const IPV4_LINK_LOCAL_UNICAST_RE = /^169\.254\.\d{1,3}\.\d{1,3}$/;
const IPV4_LINK_LOCAL_MULTICAST_RE = /^224\.0\.0\.\d{1,3}$/;
const IPV6_LINK_LOCAL_UNICAST_RE = /^fe[89ab][0-9a-f]:/i;
const IPV6_LINK_LOCAL_MULTICAST_RE = /^ff[0-9a-f]2:/i;
const IPV6_MAPPED_LOOPBACK_RE =
  /^::ffff:(?:127\.\d{1,3}\.\d{1,3}\.\d{1,3}|7f[0-9a-f]{2}:[0-9a-f]{1,4})$/i;
const IPV6_MAPPED_UNSPECIFIED_RE = /^::ffff:(?:0\.0\.0\.0|0:0)$/i;
const IPV6_MAPPED_LINK_LOCAL_RE =
  /^::ffff:(?:169\.254\.\d{1,3}\.\d{1,3}|a9fe:[0-9a-f]{1,4}|224\.0\.0\.\d{1,3}|e000:[0-9a-f]{1,2})$/i;

export interface DeadManPingUrlIssue {
  message: string;
  actionLabel?: string;
  suggestedUrl?: string;
}

function hasControlOrWhitespace(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if (code <= 0x20 || code === 0x7f || WHITESPACE_RE.test(value[i])) {
      return true;
    }
  }
  return false;
}

function hasAuthorityUserinfo(rawUrl: string): boolean {
  const schemeEnd = rawUrl.indexOf('://');
  if (schemeEnd === -1) return false;
  const afterScheme = rawUrl.slice(schemeEnd + 3);
  const authorityEnd = afterScheme.search(/[/?#]/);
  const authority = authorityEnd === -1 ? afterScheme : afterScheme.slice(0, authorityEnd);
  return authority.includes('@');
}

function isSameHostWatchdogTarget(rawHostname: string): boolean {
  const bareHost = rawHostname
    .toLowerCase()
    .replace(/^\[|\]$/g, '')
    .replace(/\.+$/, '');
  if (!bareHost) return false;
  if (bareHost === 'localhost' || bareHost.endsWith('.localhost')) return true;
  if (
    bareHost === '0.0.0.0' ||
    bareHost === '::' ||
    bareHost === '::1' ||
    IPV4_LOOPBACK_RE.test(bareHost) ||
    IPV4_LINK_LOCAL_UNICAST_RE.test(bareHost) ||
    IPV4_LINK_LOCAL_MULTICAST_RE.test(bareHost) ||
    IPV6_LINK_LOCAL_UNICAST_RE.test(bareHost) ||
    IPV6_LINK_LOCAL_MULTICAST_RE.test(bareHost) ||
    IPV6_MAPPED_LOOPBACK_RE.test(bareHost) ||
    IPV6_MAPPED_UNSPECIFIED_RE.test(bareHost) ||
    IPV6_MAPPED_LINK_LOCAL_RE.test(bareHost)
  ) {
    return true;
  }
  return false;
}

function decodePathname(pathname: string): string {
  try {
    return decodeURIComponent(pathname);
  } catch {
    return pathname;
  }
}

function stripEndpointSuffixFromUrl(
  rawUrl: string,
  suffix: (typeof DEAD_MAN_ENDPOINT_SUFFIXES)[number],
): string | undefined {
  const queryStart = rawUrl.indexOf('?');
  const basePart = queryStart === -1 ? rawUrl : rawUrl.slice(0, queryStart);
  const queryPart = queryStart === -1 ? '' : rawUrl.slice(queryStart);
  const suffixWord = suffix.slice(1);
  const suffixPattern = new RegExp(`(?:/|%2f)${suffixWord}(?:/|%2f)*$`, 'i');
  if (!suffixPattern.test(basePart)) {
    return undefined;
  }
  const stripped = `${basePart.replace(suffixPattern, '')}${queryPart}`;
  if (!stripped || stripped === rawUrl) {
    return undefined;
  }
  return stripped;
}

export function getDeadManPingUrlIssue(rawValue: string): DeadManPingUrlIssue | null {
  const trimmed = rawValue.trim();
  if (!trimmed || trimmed === REDACTED_DEAD_MAN_PING_URL) {
    return null;
  }

  if (trimmed.length > MAX_DEAD_MAN_PING_URL_LENGTH) {
    return {
      message: `Watchdog ping URL cannot exceed ${MAX_DEAD_MAN_PING_URL_LENGTH} characters.`,
    };
  }

  if (hasControlOrWhitespace(trimmed)) {
    return {
      message: 'Watchdog ping URL must not contain spaces or line breaks.',
    };
  }

  if (!HTTP_SCHEME_PREFIX_RE.test(trimmed)) {
    const looksLikeHostWithoutScheme =
      (!SCHEME_PREFIX_RE.test(trimmed) || HOST_PORT_PREFIX_RE.test(trimmed)) &&
      !trimmed.startsWith('//');
    if (looksLikeHostWithoutScheme) {
      const candidateUrl = `https://${trimmed}`;
      try {
        const candidate = new URL(candidateUrl);
        const host = candidate.hostname.toLowerCase();
        if (
          host &&
          !candidate.username &&
          !candidate.password &&
          !hasAuthorityUserinfo(candidateUrl) &&
          !isSameHostWatchdogTarget(host) &&
          (host.includes('.') || host.startsWith('[') || Boolean(candidate.port))
        ) {
          return {
            message: 'Watchdog ping URL must start with http:// or https://.',
            actionLabel: 'Add https://',
            suggestedUrl: candidateUrl,
          };
        }
      } catch {
        // Fall through to generic scheme message.
      }
      return {
        message: 'Watchdog ping URL must start with http:// or https://.',
      };
    }
    return {
      message: 'Watchdog ping URL must use http:// or https://.',
    };
  }

  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return {
      message: 'Enter a valid http:// or https:// watchdog ping URL.',
    };
  }

  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return {
      message: 'Watchdog ping URL must use http:// or https://.',
    };
  }

  if (!parsed.hostname) {
    return {
      message: 'Watchdog ping URL must include a host.',
    };
  }

  if (parsed.username || parsed.password || hasAuthorityUserinfo(trimmed)) {
    return {
      message:
        'Remove credentials (user:pass@) from the watchdog ping URL. Pulse rejects URLs with embedded credentials.',
    };
  }

  if (parsed.hash.length > 1) {
    const hashIndex = trimmed.indexOf('#');
    return {
      message: 'Watchdog ping URL must not include a #fragment.',
      actionLabel: 'Remove fragment',
      suggestedUrl: hashIndex > 0 ? trimmed.slice(0, hashIndex) : undefined,
    };
  }

  if (isSameHostWatchdogTarget(parsed.hostname)) {
    return {
      message:
        'External watchdog must use a different host from Pulse. Localhost, loopback, and link-local addresses cannot detect host failure.',
    };
  }

  const decodedPath = decodePathname(parsed.pathname).toLowerCase().replace(/\/+$/, '');
  for (const suffix of DEAD_MAN_ENDPOINT_SUFFIXES) {
    if (decodedPath.endsWith(suffix)) {
      const suggestedUrl = stripEndpointSuffixFromUrl(trimmed, suffix);
      return {
        message: `Use the base success ping URL without ${suffix}. Pulse appends /fail automatically when monitoring stalls.`,
        ...(suggestedUrl ? { actionLabel: 'Use base URL', suggestedUrl } : {}),
      };
    }
  }

  return null;
}

export function getDeadManPingUrlValidationError(rawValue: string): string | null {
  return getDeadManPingUrlIssue(rawValue)?.message ?? null;
}
