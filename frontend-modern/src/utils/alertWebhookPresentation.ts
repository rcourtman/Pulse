import type { WebhookTemplate as AlertWebhookTemplate } from '@/api/notifications';

type AlertWebhookService =
  | 'generic'
  | 'discord'
  | 'slack'
  | 'mattermost'
  | 'telegram'
  | 'teams'
  | 'teams-adaptive'
  | 'pagerduty'
  | 'pushover'
  | 'gotify'
  | 'ntfy'
  | 'halopsa'
  | 'connectwise';

type AlertWebhookServicePresentation = {
  label: string;
  mentionPlaceholder?: string;
  mentionHelp?: string;
};

type AlertWebhookCustomFieldPreset = {
  key: string;
  label: string;
  placeholder?: string;
  required?: boolean;
};

interface AlertWebhookCustomFieldInput {
  key: string;
  value: string;
  label?: string;
  placeholder?: string;
  required?: boolean;
}

const ALERT_WEBHOOK_SERVICE_PRESENTATION: Record<
  AlertWebhookService,
  AlertWebhookServicePresentation
> = {
  generic: { label: 'Generic' },
  discord: {
    label: 'Discord',
    mentionPlaceholder: '@everyone or <@USER_ID> or <@&ROLE_ID>',
    mentionHelp: 'Discord: Use @everyone, @here, <@USER_ID>, or <@&ROLE_ID>',
  },
  slack: {
    label: 'Slack',
    mentionPlaceholder: '@channel, @here, or <@USER_ID>',
    mentionHelp: 'Slack: Use @channel, @here, <@USER_ID>, or <!subteam^ID>',
  },
  mattermost: {
    label: 'Mattermost',
    mentionPlaceholder: '@channel, @all, or @username',
    mentionHelp: 'Mattermost: Use @channel, @all, or @username',
  },
  telegram: { label: 'Telegram' },
  teams: {
    label: 'Microsoft Teams',
    mentionPlaceholder: '@General or user email',
    mentionHelp: 'Teams: Use channel names like @General',
  },
  'teams-adaptive': { label: 'Teams (Adaptive)' },
  pagerduty: { label: 'PagerDuty' },
  pushover: { label: 'Pushover' },
  gotify: { label: 'Gotify' },
  ntfy: { label: 'ntfy' },
  halopsa: { label: 'HaloPSA' },
  connectwise: { label: 'ConnectWise PSA' },
};

const ALERT_WEBHOOK_CUSTOM_FIELD_PRESETS: Partial<
  Record<string, readonly AlertWebhookCustomFieldPreset[]>
> = {
  pagerduty: [
    {
      key: 'routing_key',
      label: 'Integration Key',
      placeholder: 'Your PagerDuty Events API v2 integration key',
      required: true,
    },
  ],
  pushover: [
    {
      key: 'token',
      label: 'Application Token',
      placeholder: 'Your Pushover application token',
      required: true,
    },
    {
      key: 'user',
      label: 'User Key',
      placeholder: 'Primary user key or group key',
      required: true,
    },
  ],
};

export const ALERT_WEBHOOK_NAME_PLACEHOLDER = 'My Webhook';
export const ALERT_WEBHOOK_URL_PLACEHOLDER = 'https://example.com/webhook';
export const ALERT_WEBHOOK_MENTION_HELP_LABEL = 'Optional — tag users or groups';
export const ALERT_WEBHOOK_CUSTOM_FIELD_ADD_LABEL = '+ Add custom field';
export const ALERT_WEBHOOK_HEADER_ADD_LABEL = '+ Add header';
export const ALERT_WEBHOOK_ENABLE_LABEL = 'Enable this webhook';
const ALERT_WEBHOOK_MENTION_FALLBACK_PLACEHOLDER = '@everyone';
export const ALERT_WEBHOOK_PAYLOAD_TEMPLATE_PLACEHOLDER = `{
  "event": "{{.Event | jsonString}}",
  "message_key": "{{.MessageKey | jsonString}}",
  "text": "Alert: {{.Level | jsonString}} - {{.Message | jsonString}}",
  "resource_type": "{{.ResourceType | jsonString}}",
  "resource": "{{.ResourceName | jsonString}}",
  "value": {{.Value}},
  "threshold": {{.Threshold}}
}`;
export const ALERT_WEBHOOK_PAYLOAD_VARIABLES =
  '{{.ID}}, {{.Event}}, {{.MessageKey}}, {{.Level}}, {{.Type}}, {{.ResourceType}}, {{.ResourceName}}, {{.Node}}, {{.NodeDisplayName}}, {{.Message}}, {{.Value}}, {{.Threshold}}, {{.Duration}}, {{.Timestamp}}';
export const ALERT_WEBHOOK_CUSTOM_FIELDS_PUSHHOVER_HELP =
  'Need Pushover? Provide your Application Token and User Key here.';
export const ALERT_WEBHOOK_CUSTOM_FIELDS_PAGERDUTY_HELP =
  'PagerDuty Events API v2 requires your Integration Key as routing_key.';
export const ALERT_WEBHOOK_CANCEL_LABEL = 'Cancel';
export const ALERT_WEBHOOK_TEST_FAILURE = 'Failed to send test webhook';
export const ALERT_WEBHOOK_ADD_LABEL = 'Add Webhook';
export const ALERT_WEBHOOK_EDIT_LABEL = 'Edit';
export const ALERT_WEBHOOK_DELETE_LABEL = 'Delete';
export const ALERT_WEBHOOK_TEST_DISABLED_HINT = 'Enable a webhook to test it.';
export const ALERT_WEBHOOK_DELETE_CONFIRM_LABEL = 'Confirm delete';
export const ALERT_WEBHOOK_TEMPLATE_LOAD_WARNING =
  'Could not load service presets. You can still configure a Generic webhook manually.';
export const ALERT_WEBHOOK_REDACTED_VALUE = '***REDACTED***';

interface AlertWebhookUrlIssue {
  message: string;
  actionLabel?: string;
  suggestedUrl?: string;
}

interface AlertWebhookUrlNotice {
  message: string;
  actionLabel?: string;
  suggestedUrl?: string;
  suggestedService?: string;
}

const ALERT_WEBHOOK_DISCORD_HOSTS = new Set([
  'discord.com',
  'discordapp.com',
  'canary.discord.com',
  'ptb.discord.com',
]);

const ALERT_WEBHOOK_NTFY_MANAGED_HEADERS = new Set(['title', 'priority', 'tags']);

const isPagerDutyEventsHost = (hostname: string) =>
  hostname === 'events.pagerduty.com' || hostname === 'events.eu.pagerduty.com';

const isTeamsWorkflowHost = (hostname: string) =>
  hostname.endsWith('.logic.azure.com') || hostname.endsWith('.powerplatform.com');

const isTeamsConnectorHost = (hostname: string) => hostname.endsWith('.webhook.office.com');

type KnownWebhookServiceEntry = readonly [
  service: AlertWebhookService,
  matches: (host: string, lowerPath: string) => boolean,
  message: string,
];

const KNOWN_WEBHOOK_SERVICES: readonly KnownWebhookServiceEntry[] = [
  [
    'discord',
    (host, path) =>
      ALERT_WEBHOOK_DISCORD_HOSTS.has(host) &&
      /^\/api\/(?:v\d+\/)?webhooks\//.test(path) &&
      !/\/(?:slack|github)\/*$/.test(path),
    'This looks like a Discord webhook URL. Switch Service Type to Discord so Pulse formats embeds and enforces Discord size limits.',
  ],
  [
    'slack',
    (host, path) => host === 'hooks.slack.com' && path.startsWith('/services/'),
    'This looks like a Slack webhook URL. Switch Service Type to Slack so Pulse formats Block Kit payloads and enforces Slack limits.',
  ],
  [
    'telegram',
    (host, path) => host === 'api.telegram.org' && path.startsWith('/bot'),
    'This looks like a Telegram Bot API URL. Switch Service Type to Telegram so Pulse formats HTML messages, extracts chat_id, and splits long batches.',
  ],
  [
    'pushover',
    (host) => host === 'api.pushover.net',
    'This looks like a Pushover Messages API URL. Switch Service Type to Pushover so Pulse includes token/user fields and enforces Pushover limits.',
  ],
  [
    'pagerduty',
    isPagerDutyEventsHost,
    'This looks like a PagerDuty Events API v2 URL. Switch Service Type to PagerDuty so Pulse formats trigger/resolve events and deduplication keys.',
  ],
  [
    'ntfy',
    (host) => host === 'ntfy.sh',
    'This looks like an ntfy.sh URL. Switch Service Type to ntfy so Pulse sends plain-text alerts with Title, Priority, and Tags headers.',
  ],
  [
    'teams-adaptive',
    isTeamsWorkflowHost,
    'This looks like a Microsoft Teams Workflows URL. Switch Service Type to Teams (Adaptive) so Pulse sends an Adaptive Card payload.',
  ],
  [
    'teams-adaptive',
    isTeamsConnectorHost,
    'This looks like a Microsoft Teams webhook URL. Switch Service Type to Teams (Adaptive) for Adaptive Cards, or Microsoft Teams for legacy MessageCard.',
  ],
];

function replaceUrlPath(
  rawUrl: string,
  transformPath: (rawPath: string) => string,
): string | undefined {
  const schemeIdx = rawUrl.indexOf('://');
  if (schemeIdx === -1) return undefined;
  const prefix = rawUrl.slice(0, schemeIdx + 3);
  const afterScheme = rawUrl.slice(schemeIdx + 3);
  const restIdx = afterScheme.search(/[/?#]/);
  const authority = restIdx === -1 ? afterScheme : afterScheme.slice(0, restIdx);
  const rest = restIdx === -1 ? '' : afterScheme.slice(restIdx);
  const suffixIdx = rest.search(/[?#]/);
  const rawPath = suffixIdx === -1 ? rest : rest.slice(0, suffixIdx);
  const rawSuffix = suffixIdx === -1 ? '' : rest.slice(suffixIdx);
  const nextPath = transformPath(rawPath);
  if (!nextPath || nextPath === rawPath) return undefined;
  return `${prefix}${authority}${nextPath}${rawSuffix}`;
}

interface AlertWebhookMaskedSecretOriginIssue {
  affectedKeys: string[];
  message: string;
}

const ALERT_WEBHOOK_DEFAULT_URLS: Partial<Record<string, string>> = {
  pagerduty: 'https://events.pagerduty.com/v2/enqueue',
  pushover: 'https://api.pushover.net/1/messages.json',
};

const ALERT_WEBHOOK_SCHEME_RE = /^[a-zA-Z][a-zA-Z0-9+.-]*:/;
const ALERT_WEBHOOK_HEADER_NAME_RE = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/;
const ALERT_WEBHOOK_URL_PLACEHOLDER_RE = /\{[A-Za-z][A-Za-z0-9_-]*\}|<[A-Za-z][A-Za-z0-9_-]*>/;
const ALERT_WEBHOOK_HTTP_URL_RE = /^https?:\/\//i;
const ALERT_WEBHOOK_NUMERIC_IPV4_RE = /^(?:\d{1,3}\.){3}\d{1,3}$/;
const ALERT_WEBHOOK_TELEGRAM_NUMERIC_ID_RE = /^-?\d+$/;
const ALERT_WEBHOOK_TELEGRAM_USERNAME_RE = /^@[A-Za-z][A-Za-z0-9_]{3,31}$/;
const ALERT_WEBHOOK_PUSHOVER_PRIORITY_RE = /^(?:-2|-1|0|1|2)$/;
const ALERT_WEBHOOK_WHOLE_NUMBER_RE = /^\d+$/;
const ALERT_WEBHOOK_PUSHOVER_MIN_RETRY_SECONDS = 30;
const ALERT_WEBHOOK_PUSHOVER_MIN_EXPIRE_SECONDS = 1;
const ALERT_WEBHOOK_PUSHOVER_MAX_EXPIRE_SECONDS = 10800;

function hasControlCharacter(value: string, allowTab = false): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if ((code <= 0x1f && (!allowTab || code !== 0x09)) || code === 0x7f) return true;
  }
  return false;
}

function parseWholeNumberInRange(value: string, min: number, max = Number.MAX_SAFE_INTEGER) {
  if (!ALERT_WEBHOOK_WHOLE_NUMBER_RE.test(value)) return false;
  const parsed = Number.parseInt(value, 10);
  return Number.isSafeInteger(parsed) && parsed >= min && parsed <= max;
}

function formatHumanList(items: readonly string[]): string {
  if (items.length === 0) return '';
  if (items.length === 1) return items[0];
  if (items.length === 2) return `${items[0]} and ${items[1]}`;
  return `${items.slice(0, -1).join(', ')}, and ${items[items.length - 1]}`;
}

function scanGoTemplate(
  value: string,
  replacement?: string,
): { unbalanced: boolean; replaced: string } {
  let out = '';
  let open = false;
  let quote: '"' | '`' | null = null;

  for (let i = 0; i < value.length; i += 1) {
    const ch = value[i];
    if (open) {
      if (quote === '"') {
        if (ch === '\\') i += 1;
        else if (ch === '"') quote = null;
      } else if (quote === '`') {
        if (ch === '`') quote = null;
      } else if (ch === '"' || ch === '`') {
        quote = ch;
      } else if (ch === '{' && value[i + 1] === '{') {
        return { unbalanced: true, replaced: out };
      } else if (ch === '}' && value[i + 1] === '}') {
        open = false;
        i += 1;
        if (replacement !== undefined) out += replacement;
      }
    } else if (ch === '{' && value[i + 1] === '{') {
      open = true;
      i += 1;
    } else if (replacement !== undefined) {
      out += ch;
    }
  }

  return { unbalanced: open, replaced: out };
}

export function hasUnbalancedGoTemplateBraces(value: string): boolean {
  return scanGoTemplate(value).unbalanced;
}

function replaceGoTemplateExpressions(value: string, replacement: string): string {
  return scanGoTemplate(value, replacement).replaced;
}

function parseNotificationOrigin(rawUrl: string): string | null {
  const trimmed = rawUrl.trim();
  if (!trimmed || trimmed.includes('{{')) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  const scheme = parsed.protocol.toLowerCase();
  if (
    parsed.username ||
    parsed.password ||
    !parsed.hostname ||
    (scheme !== 'http:' && scheme !== 'https:')
  ) {
    return null;
  }
  return `${scheme}//${parsed.hostname.toLowerCase()}:${parsed.port || (scheme === 'https:' ? '443' : '80')}`;
}

export function webhookUrlKeepsOrigin(savedUrl: string, requestedUrl: string): boolean {
  const saved = savedUrl.trim();
  const requested = requestedUrl.trim();
  if (!saved) return false;
  if (saved === requested) return true;
  const savedOrigin = parseNotificationOrigin(saved);
  return savedOrigin !== null && savedOrigin === parseNotificationOrigin(requested);
}

function hasAuthorityUserinfo(urlString: string): boolean {
  const schemeIdx = urlString.indexOf('://');
  if (schemeIdx === -1) return false;
  const rest = urlString.slice(schemeIdx + 3);
  const endIdx = rest.search(/[/?#]/);
  return (endIdx === -1 ? rest : rest.slice(0, endIdx)).includes('@');
}

function isNumericIPHost(hostname: string): boolean {
  const host = hostname.replace(/^\[|\]$/g, '');
  return ALERT_WEBHOOK_NUMERIC_IPV4_RE.test(host) || host.includes(':');
}

export function getAlertWebhookDefaultUrl(service: string): string | null {
  return ALERT_WEBHOOK_DEFAULT_URLS[service.trim().toLowerCase()] ?? null;
}

export function getAlertWebhookUrlIssue(
  rawUrl: string,
  service: string,
): AlertWebhookUrlIssue | null {
  const trimmed = rawUrl.trim();
  if (!trimmed) return null;

  if (hasUnbalancedGoTemplateBraces(trimmed)) {
    return { message: 'Webhook URL has an unclosed or nested {{ template brace.' };
  }

  const sanitized = replaceGoTemplateExpressions(trimmed, 'template');
  if (/\s/.test(sanitized) || hasControlCharacter(sanitized)) {
    return { message: 'Webhook URL cannot contain spaces or control characters.' };
  }

  if (!ALERT_WEBHOOK_HTTP_URL_RE.test(sanitized)) {
    if (!ALERT_WEBHOOK_SCHEME_RE.test(sanitized)) {
      try {
        const candidate = new URL(`https://${sanitized}`);
        const host = candidate.hostname;
        if (
          host &&
          !candidate.username &&
          !candidate.password &&
          (host.includes('.') ||
            host === 'localhost' ||
            host.startsWith('[') ||
            Boolean(candidate.port))
        ) {
          return {
            message: 'Webhook URL must start with http:// or https://.',
            actionLabel: 'Add https://',
            suggestedUrl: `https://${trimmed}`,
          };
        }
      } catch {
        // Fall through to generic scheme message.
      }
      return { message: 'Webhook URL must start with http:// or https://.' };
    }
    return { message: 'Webhook URL must use http:// or https://.' };
  }

  const placeholderMatch = ALERT_WEBHOOK_URL_PLACEHOLDER_RE.exec(sanitized);
  if (placeholderMatch) {
    return {
      message: `Replace placeholder "${placeholderMatch[0]}" in the webhook URL with your real value.`,
    };
  }

  let parsed: URL;
  try {
    parsed = new URL(sanitized);
  } catch {
    return { message: 'Enter a valid http:// or https:// webhook URL.' };
  }

  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return { message: 'Webhook URL must use http:// or https://.' };
  }

  if (parsed.username || parsed.password || hasAuthorityUserinfo(sanitized)) {
    return {
      message:
        'Remove credentials (user:pass@) from the webhook URL and pass authentication in Custom headers instead.',
    };
  }

  const host = parsed.hostname.toLowerCase();
  if (!host) return { message: 'Webhook URL must include a hostname.' };

  const bareHost = host.replace(/^\[|\]$/g, '');
  if (bareHost === '0.0.0.0' || bareHost === '::') {
    return {
      message: 'Webhook URLs pointing to unspecified addresses (0.0.0.0 or ::) are not allowed.',
    };
  }
  if (bareHost.startsWith('169.254.') || bareHost.startsWith('fe80:')) {
    return {
      message:
        'Webhook URLs pointing to link-local addresses (169.254.x.x or fe80::) are not allowed.',
    };
  }
  if (bareHost === 'metadata.google.internal' || bareHost === 'metadata.goog') {
    return { message: 'Webhook URLs pointing to cloud metadata endpoints are not allowed.' };
  }

  if (trimmed.includes('{{')) return null;

  const normalizedService = service.trim().toLowerCase();
  const normalizedPath = parsed.pathname.replace(/\/+$/, '');
  const lowerPath = normalizedPath.toLowerCase();

  if (normalizedService === 'telegram') {
    if (bareHost === 'api.telegram.org') {
      if (!lowerPath.startsWith('/bot') || normalizedPath.length <= 4) {
        return {
          message: 'Telegram Bot API URLs must use /bot<BOT_TOKEN>/sendMessage?chat_id=<CHAT_ID>.',
        };
      }
      const segments = normalizedPath.split('/').filter(Boolean);
      if (/^botbot\d+:/i.test(segments[0])) {
        const suggestedUrl = replaceUrlPath(trimmed, (rawPath) =>
          rawPath.replace(/^\/botbot(?=\d+:)/i, '/bot'),
        );
        return {
          message:
            'Telegram webhook URL has a duplicate "bot" prefix (/botbot…). Use /bot<BOT_TOKEN>/sendMessage.',
          ...(suggestedUrl ? { actionLabel: 'Remove duplicate "bot"', suggestedUrl } : {}),
        };
      }
      if (segments.length >= 2 && segments[segments.length - 1].toLowerCase() === 'getupdates') {
        const suggestedUrl = replaceUrlPath(trimmed, (rawPath) =>
          rawPath.replace(/\/getupdates\/*$/i, '/sendMessage'),
        );
        return {
          message: 'Telegram webhook URLs must call /sendMessage, not /getUpdates.',
          ...(suggestedUrl ? { actionLabel: 'Use /sendMessage', suggestedUrl } : {}),
        };
      }
      if (segments.length === 1) {
        const suggestedUrl = replaceUrlPath(
          trimmed,
          (rawPath) => `${rawPath.replace(/\/+$/, '')}/sendMessage`,
        );
        return {
          message:
            'Telegram webhook URLs must end with /sendMessage (for example, https://api.telegram.org/bot<BOT_TOKEN>/sendMessage?chat_id=<CHAT_ID>).',
          ...(suggestedUrl ? { actionLabel: 'Add /sendMessage', suggestedUrl } : {}),
        };
      }
    }
    if (!parsed.searchParams.has('chat_id')) {
      return {
        message: 'Telegram webhook URLs must include ?chat_id=<numeric ID or @channel_username>.',
      };
    }
    const chatId = parsed.searchParams.get('chat_id') ?? '';
    if (!chatId) {
      return {
        message: 'Telegram chat_id cannot be empty. Use a numeric chat ID or a public @username.',
      };
    }
    if (
      !ALERT_WEBHOOK_TELEGRAM_NUMERIC_ID_RE.test(chatId) &&
      !ALERT_WEBHOOK_TELEGRAM_USERNAME_RE.test(chatId)
    ) {
      return {
        message:
          'Telegram chat_id must be a numeric chat ID (negative for groups/channels) or a public @username (4–32 letters, digits, or underscores starting with a letter).',
      };
    }
  }

  if (normalizedService === 'discord' && ALERT_WEBHOOK_DISCORD_HOSTS.has(bareHost)) {
    if (lowerPath.startsWith('/channels/')) {
      return {
        message:
          'This is a Discord channel link, not a webhook URL. Copy the webhook URL from Server Settings → Integrations → Webhooks (https://discord.com/api/webhooks/{id}/{token}).',
      };
    }
    const compatMatch = /^\/api\/(?:v\d+\/)?webhooks\/.+\/(slack|github)\/*$/i.exec(
      parsed.pathname,
    );
    if (compatMatch) {
      const suffix = compatMatch[1].toLowerCase();
      const suggestedUrl = replaceUrlPath(trimmed, (rawPath) =>
        rawPath.replace(/\/(?:slack|github)\/*$/i, ''),
      );
      return {
        message: `Discord webhook URLs ending in /${suffix} reject Pulse’s Discord embed payloads. Remove /${suffix}.`,
        ...(suggestedUrl ? { actionLabel: `Remove /${suffix}`, suggestedUrl } : {}),
      };
    }
    if (!/^\/api\/(?:v\d+\/)?webhooks\/\d+\/[^/]+\/*$/i.test(parsed.pathname)) {
      return {
        message:
          'Enter a Discord webhook URL from Server Settings → Integrations → Webhooks (https://discord.com/api/webhooks/{id}/{token}).',
      };
    }
  }

  if (
    normalizedService === 'slack' &&
    (bareHost === 'slack.com' || bareHost.endsWith('.slack.com'))
  ) {
    if (bareHost !== 'hooks.slack.com') {
      return {
        message:
          'This is a Slack workspace or channel link, not an Incoming Webhook URL. Copy the webhook URL from Slack Apps → Incoming Webhooks (https://hooks.slack.com/services/...).',
      };
    }
    if (!/^\/services\/[^/]+\/[^/]+\/[^/]+\/*$/i.test(parsed.pathname)) {
      return {
        message:
          'Slack Incoming Webhook URLs must use https://hooks.slack.com/services/T.../B.../....',
      };
    }
  }

  if (normalizedService === 'pagerduty') {
    if (isPagerDutyEventsHost(bareHost)) {
      if (lowerPath !== '/v2/enqueue') {
        const suggestedUrl = replaceUrlPath(trimmed, () => '/v2/enqueue');
        return {
          message: 'PagerDuty Events API v2 URLs must use /v2/enqueue.',
          ...(suggestedUrl ? { actionLabel: 'Use /v2/enqueue', suggestedUrl } : {}),
        };
      }
    } else if (bareHost === 'pagerduty.com' || bareHost.endsWith('.pagerduty.com')) {
      return {
        message:
          'This is a PagerDuty web or REST API link, not the Events API v2 endpoint. Use https://events.pagerduty.com/v2/enqueue (or events.eu.pagerduty.com for EU).',
        actionLabel: 'Use default URL',
        suggestedUrl: ALERT_WEBHOOK_DEFAULT_URLS.pagerduty,
      };
    }
  }

  if (normalizedService === 'pushover') {
    if (bareHost === 'api.pushover.net') {
      if (lowerPath !== '/1/messages.json') {
        const suggestedUrl = replaceUrlPath(trimmed, () => '/1/messages.json');
        return {
          message: 'Pushover Messages API URLs must use /1/messages.json.',
          ...(suggestedUrl ? { actionLabel: 'Use /1/messages.json', suggestedUrl } : {}),
        };
      }
    } else if (bareHost === 'pushover.net' || bareHost.endsWith('.pushover.net')) {
      return {
        message:
          'This is a Pushover website link, not the Messages API endpoint. Use https://api.pushover.net/1/messages.json.',
        actionLabel: 'Use default URL',
        suggestedUrl: ALERT_WEBHOOK_DEFAULT_URLS.pushover,
      };
    }
  }

  if (
    (normalizedService === 'teams' || normalizedService === 'teams-adaptive') &&
    (bareHost === 'teams.microsoft.com' || bareHost === 'teams.live.com')
  ) {
    return {
      message:
        'This is a Microsoft Teams app or channel link, not a webhook URL. Copy the Workflows or Incoming Webhook URL from your Teams channel.',
    };
  }

  if (normalizedService === 'gotify' && /\/message\/message(?:\/|$)/i.test(parsed.pathname)) {
    const suggestedUrl = replaceUrlPath(trimmed, (rawPath) =>
      rawPath.replace(/(?:\/message){2,}(?=\/|$)/i, '/message'),
    );
    return {
      message:
        'Gotify webhook URL repeats /message in the path (/message/message). Use a single /message endpoint.',
      ...(suggestedUrl ? { actionLabel: 'Remove duplicate "/message"', suggestedUrl } : {}),
    };
  }

  if (normalizedService === 'ntfy' && !normalizedPath) {
    return {
      message:
        'Include a topic name in the ntfy URL path (for example, https://ntfy.sh/my-pulse-alerts).',
    };
  }

  return null;
}

export function getAlertWebhookUrlNotice(
  rawUrl: string,
  service: string,
  headers: readonly { key: string; value: string }[] = [],
  payloadTemplate = '',
): AlertWebhookUrlNotice | null {
  const trimmed = rawUrl.trim();
  if (!trimmed) {
    const defaultUrl = getAlertWebhookDefaultUrl(service);
    if (!defaultUrl) return null;
    return {
      message: `Default ${getAlertWebhookServiceLabel(service)} endpoint: ${defaultUrl}`,
      actionLabel: 'Use default URL',
      suggestedUrl: defaultUrl,
    };
  }

  if (getAlertWebhookUrlIssue(trimmed, service)) {
    return null;
  }

  const sanitized = replaceGoTemplateExpressions(trimmed, 'template');
  let parsed: URL;
  try {
    parsed = new URL(sanitized);
  } catch {
    return null;
  }

  if (parsed.protocol === 'https:' && isNumericIPHost(parsed.hostname)) {
    return {
      message:
        'Using https:// with an IP address will fail TLS verification unless the server certificate includes that IP.',
    };
  }

  if (trimmed.includes('{{')) {
    return null;
  }

  const normalizedService = service.trim().toLowerCase();
  const bareHost = parsed.hostname.toLowerCase().replace(/^\[|\]$/g, '');
  const lowerPath = parsed.pathname.toLowerCase();

  if (normalizedService === 'teams' && isTeamsWorkflowHost(bareHost)) {
    return {
      message:
        'Teams Workflows / Power Automate URLs require Adaptive Cards and reject legacy MessageCard payloads. Switch to Teams (Adaptive).',
      actionLabel: 'Switch to Teams (Adaptive)',
      suggestedService: 'teams-adaptive',
    };
  }

  const matchedService = KNOWN_WEBHOOK_SERVICES.find(([, matches]) => matches(bareHost, lowerPath));
  if (matchedService) {
    const [suggestedService, , message] = matchedService;
    const allowMatch =
      normalizedService === 'generic'
        ? !payloadTemplate.trim()
        : suggestedService !== normalizedService &&
          !(normalizedService === 'teams' && isTeamsConnectorHost(bareHost));
    if (allowMatch) {
      return {
        message,
        actionLabel: `Switch to ${getAlertWebhookServiceLabel(suggestedService)}`,
        suggestedService,
      };
    }
  }

  if (normalizedService === 'gotify') {
    const hasQueryToken = Boolean(parsed.searchParams.get('token')?.trim());
    const hasAuthHeader = headers.some((header) => {
      const name = header.key.trim().toLowerCase();
      return (name === 'x-gotify-key' || name === 'authorization') && Boolean(header.value.trim());
    });
    const missingMessagePath = !parsed.pathname.replace(/\/+$/, '');
    if (missingMessagePath) {
      const suggestedUrl = replaceUrlPath(trimmed, () => '/message');
      return {
        message:
          !hasQueryToken && !hasAuthHeader
            ? 'Gotify webhook URLs normally end with /message and include ?token=YOUR_APP_TOKEN or an X-Gotify-Key custom header.'
            : 'Gotify webhook URLs normally end with /message (for example, https://your-gotify-server/message?token=YOUR_APP_TOKEN).',
        ...(suggestedUrl ? { actionLabel: 'Add /message', suggestedUrl } : {}),
      };
    }
    if (!hasQueryToken && !hasAuthHeader) {
      return {
        message:
          'Gotify usually requires ?token=YOUR_APP_TOKEN in the URL or an X-Gotify-Key custom header.',
      };
    }
  }

  return null;
}

export function hasAlertWebhookMaskedValues(
  headers: readonly { key: string; value: string }[],
  customFields: readonly { key: string; value: string }[],
): boolean {
  return [...headers, ...customFields].some(
    (item) => Boolean(item.key.trim()) && item.value === ALERT_WEBHOOK_REDACTED_VALUE,
  );
}

export function getAlertWebhookMaskedSecretOriginIssue(
  isEditing: boolean,
  savedUrl: string,
  currentUrl: string,
  headers: readonly { key: string; value: string }[],
  customFields: readonly { key: string; value: string }[],
): AlertWebhookMaskedSecretOriginIssue | null {
  if (
    !isEditing ||
    !savedUrl.trim() ||
    !currentUrl.trim() ||
    webhookUrlKeepsOrigin(savedUrl, currentUrl)
  ) {
    return null;
  }

  const seen = new Set<string>();
  const affectedKeys: string[] = [];
  for (const item of [...headers, ...customFields]) {
    const key = item.key.trim();
    if (!key || item.value !== ALERT_WEBHOOK_REDACTED_VALUE || seen.has(key)) continue;
    seen.add(key);
    affectedKeys.push(key);
  }
  if (affectedKeys.length === 0) return null;

  return {
    affectedKeys,
    message: `Changing the webhook scheme, host, or port requires re-entering saved values for ${formatHumanList(affectedKeys)} (currently ${ALERT_WEBHOOK_REDACTED_VALUE}).`,
  };
}

export function getAlertWebhookPayloadTemplateIssue(
  service: string,
  payloadTemplate: string,
): string | null {
  const trimmed = payloadTemplate.trim();
  if (service.trim().toLowerCase() !== 'generic' || !trimmed) return null;
  if (hasUnbalancedGoTemplateBraces(trimmed)) {
    return 'Custom payload template has an unclosed or nested {{ template brace.';
  }
  if (!trimmed.includes('{{')) {
    try {
      JSON.parse(trimmed);
    } catch {
      return 'Custom payload template must be valid JSON (check quotes, commas, and braces).';
    }
  }
  return null;
}

function getCredentialFieldIssue(value: string, label: string): string | null {
  if (!value || value === ALERT_WEBHOOK_REDACTED_VALUE) return null;
  if (ALERT_WEBHOOK_HTTP_URL_RE.test(value)) return `Enter only your ${label}, not a URL.`;
  if (/\s/.test(value) || hasControlCharacter(value)) {
    return `${label} cannot contain spaces or line breaks.`;
  }
  return null;
}

export function getAlertWebhookCustomFieldsIssue(
  service: string,
  customFields: readonly { key: string; value: string }[],
): string | null {
  const byKey = new Map<string, string>();
  for (const field of customFields) {
    const key = field.key.trim();
    if (!key && field.value.trim()) {
      return 'Enter a field name for each custom field value, or remove the row so it is not dropped on save.';
    }
    if (key) {
      if (byKey.has(key)) {
        return `Duplicate custom field "${key}". Remove or rename the duplicate so one value does not overwrite the other.`;
      }
      byKey.set(key, field.value.trim());
    }
  }

  const normalized = service.trim().toLowerCase();
  if (normalized === 'pushover') {
    const tokenIssue = getCredentialFieldIssue(
      byKey.get('token') ?? '',
      'Pushover Application Token',
    );
    if (tokenIssue) return tokenIssue;
    const userIssue = getCredentialFieldIssue(byKey.get('user') ?? '', 'Pushover User Key');
    if (userIssue) return userIssue;

    const priorityValue = byKey.get('priority') ?? '';
    if (
      priorityValue &&
      priorityValue !== ALERT_WEBHOOK_REDACTED_VALUE &&
      !ALERT_WEBHOOK_PUSHOVER_PRIORITY_RE.test(priorityValue)
    ) {
      return 'Pushover priority must be a whole number from -2 to 2 (non-numeric values break the JSON payload).';
    }

    const retryValue = byKey.get('retry') ?? '';
    if (
      retryValue &&
      retryValue !== ALERT_WEBHOOK_REDACTED_VALUE &&
      !parseWholeNumberInRange(retryValue, ALERT_WEBHOOK_PUSHOVER_MIN_RETRY_SECONDS)
    ) {
      return 'Pushover retry must be a whole number of seconds, at least 30 (default 60).';
    }

    const expireValue = byKey.get('expire') ?? '';
    if (
      expireValue &&
      expireValue !== ALERT_WEBHOOK_REDACTED_VALUE &&
      !parseWholeNumberInRange(
        expireValue,
        ALERT_WEBHOOK_PUSHOVER_MIN_EXPIRE_SECONDS,
        ALERT_WEBHOOK_PUSHOVER_MAX_EXPIRE_SECONDS,
      )
    ) {
      return 'Pushover expire must be a whole number of seconds from 1 to 10800 (default 3600).';
    }
  }

  if (normalized === 'pagerduty') {
    const routingKeyIssue = getCredentialFieldIssue(
      byKey.get('routing_key') ?? '',
      'PagerDuty Integration Key',
    );
    if (routingKeyIssue) return routingKeyIssue;
  }

  return null;
}

export function getAlertWebhookHeadersIssue(
  headers: readonly { key: string; value: string }[],
): string | null {
  const seen = new Map<string, string>();
  for (const header of headers) {
    const key = header.key.trim();
    if (!key && header.value.trim()) {
      return 'Enter a header name for each custom header value, or remove the row so it is not dropped on save.';
    }
    if (!key) continue;
    if (key.includes(':')) {
      return `Header name "${key}" cannot contain ":". Put the name in Header name and the value in Header value.`;
    }
    if (!ALERT_WEBHOOK_HEADER_NAME_RE.test(key)) {
      return `Header name "${key}" contains invalid characters. Use standard HTTP header characters with no spaces.`;
    }
    if (hasControlCharacter(header.value, true)) {
      return `Header "${key}" value cannot contain line breaks or control characters.`;
    }
    const normalized = key.toLowerCase();
    if (seen.has(normalized)) {
      return `Duplicate header "${key}". HTTP header names are case-insensitive. Remove or merge the duplicate.`;
    }
    seen.set(normalized, key);
  }
  return null;
}

export function getAlertWebhookHeadersNotice(
  headers: readonly { key: string; value: string }[],
  service = '',
): string | null {
  const templated = headers.find(
    (header) => Boolean(header.key.trim()) && header.value.includes('{{'),
  );
  if (templated) {
    return 'Custom header values containing {{ are skipped when alerts are sent. Use a literal value instead.';
  }

  if (service.trim().toLowerCase() === 'ntfy') {
    const overwrittenKeys: string[] = [];
    const seen = new Set<string>();
    for (const header of headers) {
      const key = header.key.trim();
      const lower = key.toLowerCase();
      if (!key || !ALERT_WEBHOOK_NTFY_MANAGED_HEADERS.has(lower) || seen.has(lower)) {
        continue;
      }
      seen.add(lower);
      overwrittenKeys.push(key);
    }
    if (overwrittenKeys.length > 0) {
      const list = formatHumanList(overwrittenKeys);
      const noun = overwrittenKeys.length === 1 ? 'header' : 'headers';
      return `Built-in ntfy sets ${list} automatically on firing alerts, so custom ${list} ${noun} will not override firing notifications.`;
    }
  }

  return null;
}

export const getAlertWebhookDeleteConfirmPrompt = (name: string) =>
  `Delete "${name.trim() || 'this webhook'}"?`;

export function getAlertWebhookMissingRequiredMessage(missingLabels: readonly string[]) {
  const items = missingLabels.map((item) => item.trim()).filter(Boolean);
  return items.length ? `Enter ${formatHumanList(items)} to save or test.` : '';
}

export function getAlertWebhookServices(templates: AlertWebhookTemplate[] = []) {
  return templates.map((template) => ({
    id: template.service,
    label: template.label || getAlertWebhookServiceLabel(template.service),
    description: template.description || template.name,
  }));
}

const getServicePresentation = (service: string): AlertWebhookServicePresentation | undefined =>
  ALERT_WEBHOOK_SERVICE_PRESENTATION[service.trim().toLowerCase() as AlertWebhookService];

export const getAlertWebhookServiceLabel = (service: string) =>
  getServicePresentation(service)?.label || service;

const getTemplateOrPresentation = (service: string, templates: AlertWebhookTemplate[] = []) =>
  templates.find((item) => item.service === service) ?? getServicePresentation(service);

export const getAlertWebhookServiceLabelFromTemplates = (
  service: string,
  templates: AlertWebhookTemplate[] = [],
) =>
  templates.find((item) => item.service === service)?.label?.trim() ||
  getAlertWebhookServiceLabel(service);

export const getAlertWebhookMentionPlaceholderFromTemplates = (
  service: string,
  templates: AlertWebhookTemplate[] = [],
) =>
  getTemplateOrPresentation(service, templates)?.mentionPlaceholder?.trim() ||
  ALERT_WEBHOOK_MENTION_FALLBACK_PLACEHOLDER;

export const getAlertWebhookMentionHelpFromTemplates = (
  service: string,
  templates: AlertWebhookTemplate[] = [],
) => getTemplateOrPresentation(service, templates)?.mentionHelp?.trim() || '';

export const hasAlertWebhookMentionSupportFromTemplates = (
  service: string,
  templates: AlertWebhookTemplate[] = [],
) => {
  const entry = getTemplateOrPresentation(service, templates);
  return Boolean(entry?.mentionPlaceholder?.trim() || entry?.mentionHelp?.trim());
};

export const getAlertWebhookCustomFieldPresets = (service: string) =>
  ALERT_WEBHOOK_CUSTOM_FIELD_PRESETS[service.trim().toLowerCase()];

export function shouldShowAlertWebhookCustomFields(service: string, customFieldCount: number) {
  if (customFieldCount > 0) return true;
  const normalized = service.trim().toLowerCase();
  return normalized === 'pushover' || normalized === 'pagerduty' || normalized === 'generic';
}

export function getAlertWebhookCustomFieldsHelp(service: string) {
  const normalized = service.trim().toLowerCase();
  if (normalized === 'pushover') return ALERT_WEBHOOK_CUSTOM_FIELDS_PUSHHOVER_HELP;
  if (normalized === 'pagerduty') return ALERT_WEBHOOK_CUSTOM_FIELDS_PAGERDUTY_HELP;
  return '';
}

export function isAlertWebhookCustomFieldSatisfiedByHeaders(
  service: string,
  fieldKey: string,
  headers: readonly { key: string; value: string }[],
) {
  return (
    service.trim().toLowerCase() === 'pagerduty' &&
    fieldKey === 'routing_key' &&
    headers.some((header) => header.key.trim() === 'routing_key' && Boolean(header.value.trim()))
  );
}

export function getAlertWebhookCustomFieldInputs(
  service: string,
  existing: Record<string, string> = {},
): AlertWebhookCustomFieldInput[] {
  const presets = getAlertWebhookCustomFieldPresets(service);
  const normalizedExisting = normalizeAlertWebhookCustomFields(service, existing);
  if (!presets) {
    return Object.entries(normalizedExisting).map(([key, value]) => ({ key, value }));
  }

  return [
    ...presets.map((preset) => ({ ...preset, value: normalizedExisting[preset.key] ?? '' })),
    ...Object.entries(normalizedExisting)
      .filter(([key]) => !presets.some((preset) => preset.key === key))
      .map(([key, value]) => ({ key, value })),
  ];
}

export function normalizeAlertWebhookCustomFields(
  service: string,
  fields: Record<string, string> = {},
) {
  if (service.trim().toLowerCase() !== 'pushover') return { ...fields };

  const normalized = { ...fields };
  if (!normalized.token?.trim() && normalized.app_token?.trim()) {
    normalized.token = normalized.app_token;
  }
  if (!normalized.user?.trim() && normalized.user_token?.trim()) {
    normalized.user = normalized.user_token;
  }
  delete normalized.app_token;
  delete normalized.user_token;
  return normalized;
}

export const getAlertWebhookSummaryLabel = (enabledCount: number, totalCount: number) =>
  `${enabledCount} of ${totalCount} webhooks enabled`;
export const getAlertWebhookToggleAllLabel = (enabled: boolean) =>
  enabled ? 'Enable All' : 'Disable All';
export const getAlertWebhookToggleLabel = (enabled: boolean) => (enabled ? 'Enabled' : 'Disabled');
export const getAlertWebhookTestLabel = (isTesting: boolean, ascii = false) =>
  !isTesting ? 'Test' : ascii ? 'Testing...' : 'Testing…';
export const getAlertWebhookTestFailure = () => ALERT_WEBHOOK_TEST_FAILURE;
export const getAlertWebhooksSectionTitle = () => 'Webhooks';
export const getAlertWebhooksSectionDescription = () =>
  'Discord, Telegram, Slack, Teams, ntfy, Gotify, Pushover, PagerDuty or any HTTP endpoint.';
const WEBHOOK_MUTATION_LABELS = {
  add: ['Webhook added successfully', 'Failed to add webhook'],
  update: ['Webhook updated successfully', 'Failed to update webhook'],
  delete: ['Webhook deleted successfully', 'Failed to delete webhook'],
} as const;
export const getAlertWebhookMutationSuccess = (action: 'add' | 'update' | 'delete') =>
  WEBHOOK_MUTATION_LABELS[action][0];
export const getAlertWebhookMutationFailure = (action: 'add' | 'update' | 'delete') =>
  WEBHOOK_MUTATION_LABELS[action][1];
