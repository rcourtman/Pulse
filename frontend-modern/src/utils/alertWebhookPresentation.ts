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
  generic: {
    label: 'Generic',
  },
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
  telegram: {
    label: 'Telegram',
  },
  teams: {
    label: 'Microsoft Teams',
    mentionPlaceholder: '@General or user email',
    mentionHelp: 'Teams: Use channel names like @General',
  },
  'teams-adaptive': {
    label: 'Teams (Adaptive)',
    mentionPlaceholder: '@General or user email',
    mentionHelp: 'Teams: Use channel names like @General',
  },
  pagerduty: {
    label: 'PagerDuty',
  },
  pushover: {
    label: 'Pushover',
  },
  gotify: {
    label: 'Gotify',
  },
  ntfy: {
    label: 'ntfy',
  },
  halopsa: {
    label: 'HaloPSA',
  },
  connectwise: {
    label: 'ConnectWise PSA',
  },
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

const ALERT_WEBHOOK_SETUP_INSTRUCTIONS_TITLE = 'Setup Instructions';
const ALERT_WEBHOOK_NAME_PLACEHOLDER = 'My Webhook';
const ALERT_WEBHOOK_URL_PLACEHOLDER = 'https://example.com/webhook';
export const ALERT_WEBHOOK_URL_HELP_TEMPLATE_VARIABLE = '{{.Message}}';
export const ALERT_WEBHOOK_URL_HELP_PATH = '{{urlpath ...}}';
export const ALERT_WEBHOOK_URL_HELP_QUERY = '{{urlquery ...}}';
export const ALERT_WEBHOOK_MENTION_HELP_LABEL = 'Optional — tag users or groups';
const ALERT_WEBHOOK_MENTION_FALLBACK_PLACEHOLDER = '@everyone';
export const ALERT_WEBHOOK_PAYLOAD_HELP_LABEL = 'Optional — leave empty to use default';
export const ALERT_WEBHOOK_RECEIVER_CHANGE_HELP =
  'Changing the URL, headers, custom fields, HTTP method, service or payload template starts a new destination for active incidents. It receives recovery messages only for alerts delivered after the change.';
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
export const ALERT_WEBHOOK_PAYLOAD_ESCAPE_HELP =
  'Put | jsonString after every text variable, because alert text can contain quotes.';
export const ALERT_WEBHOOK_CUSTOM_FIELDS_HELP = 'Available as';
export const ALERT_WEBHOOK_CUSTOM_FIELDS_REFERENCE = '{{.CustomFields.<name>}}';
export const ALERT_WEBHOOK_CUSTOM_FIELD_KEY_PLACEHOLDER = 'Field name';
export const ALERT_WEBHOOK_CUSTOM_FIELD_VALUE_PLACEHOLDER = 'Value';
export const ALERT_WEBHOOK_CUSTOM_FIELD_REMOVE_LABEL = 'Remove';
export const ALERT_WEBHOOK_CUSTOM_FIELD_ADD_LABEL = '+ Add custom field';
export const ALERT_WEBHOOK_CUSTOM_FIELDS_PUSHHOVER_HELP =
  'Need Pushover? Provide your Application Token and User Key here.';
export const ALERT_WEBHOOK_CUSTOM_FIELDS_PAGERDUTY_HELP =
  'PagerDuty Events API v2 requires your Integration Key as routing_key.';
export const ALERT_WEBHOOK_HEADERS_HELP_LABEL = 'Add authentication tokens or custom headers';
export const ALERT_WEBHOOK_HEADER_KEY_PLACEHOLDER = 'Header name';
export const ALERT_WEBHOOK_HEADER_VALUE_PLACEHOLDER = 'Header value';
export const ALERT_WEBHOOK_HEADER_REMOVE_LABEL = 'Remove';
export const ALERT_WEBHOOK_HEADER_ADD_LABEL = '+ Add header';
export const ALERT_WEBHOOK_HEADER_HELP =
  'Common headers: Authorization (Bearer token), X-API-Key, X-Auth-Token';
export const ALERT_WEBHOOK_ENABLE_LABEL = 'Enable this webhook';
export const ALERT_WEBHOOK_CANCEL_LABEL = 'Cancel';
const ALERT_WEBHOOK_TEST_LABEL = 'Test';
const ALERT_WEBHOOK_TESTING_LABEL = 'Testing…';
const ALERT_WEBHOOK_TESTING_ASCII_LABEL = 'Testing...';
export const ALERT_WEBHOOK_TEST_SUCCESS = 'Test webhook sent successfully!';
export const ALERT_WEBHOOK_TEST_FAILURE = 'Failed to send test webhook';
const ALERT_WEBHOOKS_SECTION_TITLE = 'Webhooks';
const ALERT_WEBHOOKS_SECTION_DESCRIPTION =
  'Discord, Telegram, Slack, Teams, ntfy, Gotify, Pushover, PagerDuty or any HTTP endpoint.';
const ALERT_WEBHOOK_ADD_SUCCESS = 'Webhook added successfully';
const ALERT_WEBHOOK_ADD_FAILURE = 'Failed to add webhook';
const ALERT_WEBHOOK_UPDATE_SUCCESS = 'Webhook updated successfully';
const ALERT_WEBHOOK_UPDATE_FAILURE = 'Failed to update webhook';
const ALERT_WEBHOOK_DELETE_SUCCESS = 'Webhook deleted successfully';
const ALERT_WEBHOOK_DELETE_FAILURE = 'Failed to delete webhook';
export const ALERT_WEBHOOK_ADD_LABEL = 'Add Webhook';
const ALERT_WEBHOOK_UPDATE_LABEL = 'Update Webhook';
export const ALERT_WEBHOOK_EDIT_LABEL = 'Edit';
export const ALERT_WEBHOOK_DELETE_LABEL = 'Delete';
const ALERT_WEBHOOK_ENABLED_LABEL = 'Enabled';
const ALERT_WEBHOOK_DISABLED_LABEL = 'Disabled';
const ALERT_WEBHOOK_DISABLE_ALL_LABEL = 'Disable All';
const ALERT_WEBHOOK_ENABLE_ALL_LABEL = 'Enable All';
export const ALERT_WEBHOOK_TEST_DISABLED_HINT = 'Enable this webhook to send a test.';
export const ALERT_WEBHOOK_DELETE_CONFIRM_LABEL = 'Confirm delete';
export const ALERT_WEBHOOK_TEMPLATE_LOAD_WARNING =
  'Could not load service presets. You can still configure a Generic webhook manually.';
export const ALERT_WEBHOOK_TEMPLATE_RETRY_LABEL = 'Retry';
export const ALERT_WEBHOOK_TEMPLATE_RETRYING_LABEL = 'Retrying…';
export const ALERT_WEBHOOK_REDACTED_VALUE = '***REDACTED***';
export const ALERT_WEBHOOK_MASKED_SECRET_HELP =
  'Saved values shown as ***REDACTED*** stay unchanged for the same host and port. Changing the webhook scheme, host, or port requires entering them again.';
export const ALERT_WEBHOOK_CLEAR_MASKED_LABEL = 'Clear saved values';
export const ALERT_WEBHOOK_VALIDATION_BLOCKED_HINT =
  'Fix the highlighted webhook fields above to save or test.';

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

function isTeamsWorkflowHost(hostname: string): boolean {
  return hostname.endsWith('.logic.azure.com') || hostname.endsWith('.powerplatform.com');
}

function isTeamsConnectorHost(hostname: string): boolean {
  return hostname.endsWith('.webhook.office.com');
}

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

function hasControlCharacter(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f) {
      return true;
    }
  }
  return false;
}
const ALERT_WEBHOOK_NUMERIC_IPV4_RE = /^(?:\d{1,3}\.){3}\d{1,3}$/;
const ALERT_WEBHOOK_TELEGRAM_NUMERIC_ID_RE = /^-?\d+$/;
const ALERT_WEBHOOK_TELEGRAM_USERNAME_RE = /^@[A-Za-z][A-Za-z0-9_]{3,31}$/;
const ALERT_WEBHOOK_PUSHOVER_PRIORITY_RE = /^(?:-2|-1|0|1|2)$/;
const ALERT_WEBHOOK_WHOLE_NUMBER_RE = /^\d+$/;
const ALERT_WEBHOOK_PUSHOVER_MIN_RETRY_SECONDS = 30;
const ALERT_WEBHOOK_PUSHOVER_MIN_EXPIRE_SECONDS = 1;
const ALERT_WEBHOOK_PUSHOVER_MAX_EXPIRE_SECONDS = 10800;

function formatHumanList(items: readonly string[]): string {
  if (items.length === 0) return '';
  if (items.length === 1) return items[0];
  if (items.length === 2) return `${items[0]} and ${items[1]}`;
  return `${items.slice(0, -1).join(', ')}, and ${items[items.length - 1]}`;
}

export function hasUnbalancedGoTemplateBraces(value: string): boolean {
  let open = false;
  let quote: '"' | '`' | null = null;

  for (let i = 0; i < value.length; i += 1) {
    const ch = value[i];
    if (open) {
      if (quote === '"') {
        if (ch === '\\') {
          i += 1;
        } else if (ch === '"') {
          quote = null;
        }
        continue;
      }
      if (quote === '`') {
        if (ch === '`') {
          quote = null;
        }
        continue;
      }
      if (ch === '"' || ch === '`') {
        quote = ch;
        continue;
      }
      if (ch === '{' && value[i + 1] === '{') {
        return true;
      }
      if (ch === '}' && value[i + 1] === '}') {
        open = false;
        i += 1;
      }
    } else if (ch === '{' && value[i + 1] === '{') {
      open = true;
      i += 1;
    }
  }

  return open;
}

function replaceGoTemplateExpressions(value: string, replacement: string): string {
  let out = '';
  let open = false;
  let quote: '"' | '`' | null = null;

  for (let i = 0; i < value.length; i += 1) {
    const ch = value[i];
    if (open) {
      if (quote === '"') {
        if (ch === '\\') {
          i += 1;
        } else if (ch === '"') {
          quote = null;
        }
      } else if (quote === '`') {
        if (ch === '`') {
          quote = null;
        }
      } else if (ch === '"' || ch === '`') {
        quote = ch;
      } else if (ch === '}' && value[i + 1] === '}') {
        open = false;
        i += 1;
        out += replacement;
      }
    } else if (ch === '{' && value[i + 1] === '{') {
      open = true;
      i += 1;
    } else {
      out += ch;
    }
  }

  return out;
}

function parseNotificationOrigin(rawUrl: string): string | null {
  const trimmed = rawUrl.trim();
  if (!trimmed || trimmed.includes('{{')) {
    return null;
  }
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  if (parsed.username || parsed.password) {
    return null;
  }
  const scheme = parsed.protocol.toLowerCase();
  if (scheme !== 'http:' && scheme !== 'https:') {
    return null;
  }
  if (!parsed.hostname) {
    return null;
  }
  const defaultPort = scheme === 'https:' ? '443' : '80';
  const port = parsed.port || defaultPort;
  return `${scheme}//${parsed.hostname.toLowerCase()}:${port}`;
}

export function webhookUrlKeepsOrigin(savedUrl: string, requestedUrl: string): boolean {
  const saved = savedUrl.trim();
  const requested = requestedUrl.trim();
  if (!saved) return false;
  if (saved === requested) return true;
  const savedOrigin = parseNotificationOrigin(saved);
  const requestedOrigin = parseNotificationOrigin(requested);
  return savedOrigin !== null && requestedOrigin !== null && savedOrigin === requestedOrigin;
}

function hasAuthorityUserinfo(urlString: string): boolean {
  const schemeIdx = urlString.indexOf('://');
  if (schemeIdx === -1) return false;
  const rest = urlString.slice(schemeIdx + 3);
  const endIdx = rest.search(/[/?#]/);
  const authority = endIdx === -1 ? rest : rest.slice(0, endIdx);
  return authority.includes('@');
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
    return {
      message: 'Webhook URL has an unclosed or nested {{ template brace.',
    };
  }

  const sanitized = replaceGoTemplateExpressions(trimmed, 'template');
  if (/\s/.test(sanitized) || hasControlCharacter(sanitized)) {
    return {
      message: 'Webhook URL cannot contain spaces or control characters.',
    };
  }

  const lower = sanitized.toLowerCase();
  if (!lower.startsWith('http://') && !lower.startsWith('https://')) {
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
      return {
        message: 'Webhook URL must start with http:// or https://.',
      };
    }
    return {
      message: 'Webhook URL must use http:// or https://.',
    };
  }

  let parsed: URL;
  try {
    parsed = new URL(sanitized);
  } catch {
    return {
      message: 'Enter a valid http:// or https:// webhook URL.',
    };
  }

  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return {
      message: 'Webhook URL must use http:// or https://.',
    };
  }

  if (parsed.username || parsed.password || hasAuthorityUserinfo(sanitized)) {
    return {
      message:
        'Remove credentials (user:pass@) from the webhook URL and pass authentication in Custom headers instead.',
    };
  }

  const host = parsed.hostname.toLowerCase();
  if (!host) {
    return {
      message: 'Webhook URL must include a hostname.',
    };
  }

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
    return {
      message: 'Webhook URLs pointing to cloud metadata endpoints are not allowed.',
    };
  }

  const normalizedService = service.trim().toLowerCase();

  if (normalizedService === 'telegram' && !trimmed.includes('{{')) {
    if (bareHost === 'api.telegram.org') {
      const normalizedPath = parsed.pathname.replace(/\/+$/, '');
      const lowerPath = normalizedPath.toLowerCase();
      if (!lowerPath.startsWith('/bot') || normalizedPath.length <= 4) {
        return {
          message: 'Telegram Bot API URLs must use /bot<BOT_TOKEN>/sendMessage?chat_id=<CHAT_ID>.',
        };
      }
      const segments = normalizedPath.split('/').filter(Boolean);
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

  if (
    normalizedService === 'discord' &&
    !trimmed.includes('{{') &&
    ALERT_WEBHOOK_DISCORD_HOSTS.has(bareHost) &&
    parsed.pathname.toLowerCase().startsWith('/channels/')
  ) {
    return {
      message:
        'This is a Discord channel link, not a webhook URL. Copy the webhook URL from Server Settings → Integrations → Webhooks (https://discord.com/api/webhooks/{id}/{token}).',
    };
  }

  if (
    normalizedService === 'ntfy' &&
    !trimmed.includes('{{') &&
    !parsed.pathname.replace(/\/+$/, '')
  ) {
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

  if (normalizedService === 'generic' && !payloadTemplate.trim()) {
    if (ALERT_WEBHOOK_DISCORD_HOSTS.has(bareHost) && lowerPath.startsWith('/api/webhooks/')) {
      return {
        message:
          'This looks like a Discord webhook URL. Switch Service Type to Discord so Pulse formats embeds and enforces Discord size limits.',
        actionLabel: 'Switch to Discord',
        suggestedService: 'discord',
      };
    }
    if (bareHost === 'hooks.slack.com' && lowerPath.startsWith('/services/')) {
      return {
        message:
          'This looks like a Slack webhook URL. Switch Service Type to Slack so Pulse formats Block Kit payloads and enforces Slack limits.',
        actionLabel: 'Switch to Slack',
        suggestedService: 'slack',
      };
    }
    if (bareHost === 'api.telegram.org' && lowerPath.startsWith('/bot')) {
      return {
        message:
          'This looks like a Telegram Bot API URL. Switch Service Type to Telegram so Pulse formats HTML messages, extracts chat_id, and splits long batches.',
        actionLabel: 'Switch to Telegram',
        suggestedService: 'telegram',
      };
    }
    if (bareHost === 'api.pushover.net') {
      return {
        message:
          'This looks like a Pushover Messages API URL. Switch Service Type to Pushover so Pulse includes token/user fields and enforces Pushover limits.',
        actionLabel: 'Switch to Pushover',
        suggestedService: 'pushover',
      };
    }
    if (bareHost === 'events.pagerduty.com') {
      return {
        message:
          'This looks like a PagerDuty Events API v2 URL. Switch Service Type to PagerDuty so Pulse formats trigger/resolve events and deduplication keys.',
        actionLabel: 'Switch to PagerDuty',
        suggestedService: 'pagerduty',
      };
    }
    if (bareHost === 'ntfy.sh') {
      return {
        message:
          'This looks like an ntfy.sh URL. Switch Service Type to ntfy so Pulse sends plain-text alerts with Title, Priority, and Tags headers.',
        actionLabel: 'Switch to ntfy',
        suggestedService: 'ntfy',
      };
    }
    if (isTeamsWorkflowHost(bareHost)) {
      return {
        message:
          'This looks like a Microsoft Teams Workflows URL. Switch Service Type to Teams (Adaptive) so Pulse sends an Adaptive Card payload.',
        actionLabel: 'Switch to Teams (Adaptive)',
        suggestedService: 'teams-adaptive',
      };
    }
    if (isTeamsConnectorHost(bareHost)) {
      return {
        message:
          'This looks like a Microsoft Teams webhook URL. Switch Service Type to Teams (Adaptive) for Adaptive Cards, or Microsoft Teams for legacy MessageCard.',
        actionLabel: 'Switch to Teams (Adaptive)',
        suggestedService: 'teams-adaptive',
      };
    }
  }

  if (normalizedService === 'teams' && isTeamsWorkflowHost(bareHost)) {
    return {
      message:
        'Teams Workflows / Power Automate URLs require Adaptive Cards and reject legacy MessageCard payloads. Switch to Teams (Adaptive).',
      actionLabel: 'Switch to Teams (Adaptive)',
      suggestedService: 'teams-adaptive',
    };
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
  return (
    headers.some(
      (item) => Boolean(item.key.trim()) && item.value === ALERT_WEBHOOK_REDACTED_VALUE,
    ) ||
    customFields.some(
      (item) => Boolean(item.key.trim()) && item.value === ALERT_WEBHOOK_REDACTED_VALUE,
    )
  );
}

export function getAlertWebhookMaskedSecretOriginIssue(
  isEditing: boolean,
  savedUrl: string,
  currentUrl: string,
  headers: readonly { key: string; value: string }[],
  customFields: readonly { key: string; value: string }[],
): AlertWebhookMaskedSecretOriginIssue | null {
  if (!isEditing || !savedUrl.trim() || !currentUrl.trim()) {
    return null;
  }
  if (webhookUrlKeepsOrigin(savedUrl, currentUrl)) {
    return null;
  }

  const seen = new Set<string>();
  const affectedKeys: string[] = [];
  for (const item of [...headers, ...customFields]) {
    const key = item.key.trim();
    if (!key || item.value !== ALERT_WEBHOOK_REDACTED_VALUE) continue;
    if (seen.has(key)) continue;
    seen.add(key);
    affectedKeys.push(key);
  }

  if (affectedKeys.length === 0) {
    return null;
  }

  return {
    affectedKeys,
    message: `Changing the webhook scheme, host, or port requires re-entering saved values for ${formatHumanList(affectedKeys)} (currently ${ALERT_WEBHOOK_REDACTED_VALUE}).`,
  };
}

export function getAlertWebhookPayloadTemplateIssue(
  service: string,
  payloadTemplate: string,
): string | null {
  if (service.trim().toLowerCase() !== 'generic') {
    return null;
  }
  const trimmed = payloadTemplate.trim();
  if (!trimmed) {
    return null;
  }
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

export function getAlertWebhookCustomFieldsIssue(
  service: string,
  customFields: readonly { key: string; value: string }[],
): string | null {
  const seen = new Set<string>();
  for (const field of customFields) {
    const key = field.key.trim();
    if (!key && field.value.trim()) {
      return 'Enter a field name for each custom field value, or remove the row so it is not dropped on save.';
    }
    if (key) {
      if (seen.has(key)) {
        return `Duplicate custom field "${key}". Remove or rename the duplicate so one value does not overwrite the other.`;
      }
      seen.add(key);
    }
  }

  if (service.trim().toLowerCase() === 'pushover') {
    const priorityField = customFields.find((field) => field.key.trim() === 'priority');
    const priorityValue = priorityField?.value.trim() ?? '';
    if (
      priorityValue &&
      priorityValue !== ALERT_WEBHOOK_REDACTED_VALUE &&
      !ALERT_WEBHOOK_PUSHOVER_PRIORITY_RE.test(priorityValue)
    ) {
      return 'Pushover priority must be a whole number from -2 to 2 (non-numeric values break the JSON payload).';
    }

    const retryField = customFields.find((field) => field.key.trim() === 'retry');
    const retryValue = retryField?.value.trim() ?? '';
    if (retryValue && retryValue !== ALERT_WEBHOOK_REDACTED_VALUE) {
      const retrySeconds = ALERT_WEBHOOK_WHOLE_NUMBER_RE.test(retryValue)
        ? Number.parseInt(retryValue, 10)
        : Number.NaN;
      if (
        !Number.isSafeInteger(retrySeconds) ||
        retrySeconds < ALERT_WEBHOOK_PUSHOVER_MIN_RETRY_SECONDS
      ) {
        return 'Pushover retry must be a whole number of seconds, at least 30 (default 60).';
      }
    }

    const expireField = customFields.find((field) => field.key.trim() === 'expire');
    const expireValue = expireField?.value.trim() ?? '';
    if (expireValue && expireValue !== ALERT_WEBHOOK_REDACTED_VALUE) {
      const expireSeconds = ALERT_WEBHOOK_WHOLE_NUMBER_RE.test(expireValue)
        ? Number.parseInt(expireValue, 10)
        : Number.NaN;
      if (
        !Number.isSafeInteger(expireSeconds) ||
        expireSeconds < ALERT_WEBHOOK_PUSHOVER_MIN_EXPIRE_SECONDS ||
        expireSeconds > ALERT_WEBHOOK_PUSHOVER_MAX_EXPIRE_SECONDS
      ) {
        return 'Pushover expire must be a whole number of seconds from 1 to 10800 (default 3600).';
      }
    }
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
    if (key) {
      const normalized = key.toLowerCase();
      if (seen.has(normalized)) {
        return `Duplicate header "${key}". HTTP header names are case-insensitive. Remove or merge the duplicate.`;
      }
      seen.set(normalized, key);
    }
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

export function getAlertWebhookDeleteConfirmPrompt(name: string) {
  const label = name.trim() || 'this webhook';
  return `Delete "${label}"?`;
}

export function getAlertWebhookMissingRequiredMessage(missingLabels: readonly string[]) {
  const items = missingLabels.map((item) => item.trim()).filter(Boolean);
  if (items.length === 0) return '';
  if (items.length === 1) return `Enter ${items[0]} to save or test.`;
  if (items.length === 2) return `Enter ${items[0]} and ${items[1]} to save or test.`;
  return `Enter ${items.slice(0, -1).join(', ')}, and ${items[items.length - 1]} to save or test.`;
}

export function getAlertWebhookServices(templates: AlertWebhookTemplate[] = []) {
  return templates.map((template) => ({
    id: template.service,
    label: template.label || getAlertWebhookServiceLabel(template.service),
    description: template.description || template.name,
  }));
}

function getAlertWebhookServiceLabel(service: string) {
  return ALERT_WEBHOOK_SERVICE_PRESENTATION[service as AlertWebhookService]?.label || service;
}

export function getAlertWebhookServiceLabelFromTemplates(
  service: string,
  templates: AlertWebhookTemplate[] = [],
) {
  const template = templates.find((item) => item.service === service);
  if (template?.label?.trim()) {
    return template.label.trim();
  }
  return getAlertWebhookServiceLabel(service);
}

export function getAlertWebhookMentionPlaceholderFromTemplates(
  service: string,
  templates: AlertWebhookTemplate[] = [],
) {
  const template = templates.find((item) => item.service === service);
  return template?.mentionPlaceholder?.trim() || ALERT_WEBHOOK_MENTION_FALLBACK_PLACEHOLDER;
}

export function getAlertWebhookMentionHelpFromTemplates(
  service: string,
  templates: AlertWebhookTemplate[] = [],
) {
  const template = templates.find((item) => item.service === service);
  return template?.mentionHelp?.trim() || '';
}

export function hasAlertWebhookMentionSupportFromTemplates(
  service: string,
  templates: AlertWebhookTemplate[] = [],
) {
  const template = templates.find((item) => item.service === service);
  return Boolean(template?.mentionPlaceholder?.trim() || template?.mentionHelp?.trim());
}

export function getAlertWebhookCustomFieldPresets(service: string) {
  return ALERT_WEBHOOK_CUSTOM_FIELD_PRESETS[service.trim().toLowerCase()];
}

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
  if (service.trim().toLowerCase() !== 'pagerduty' || fieldKey !== 'routing_key') {
    return false;
  }
  return headers.some((header) => header.key === 'routing_key' && Boolean(header.value.trim()));
}

export function getAlertWebhookCustomFieldInputs(
  service: string,
  existing: Record<string, string> = {},
): AlertWebhookCustomFieldInput[] {
  const presets = getAlertWebhookCustomFieldPresets(service);
  const normalizedExisting = normalizeAlertWebhookCustomFields(service, existing);

  if (!presets) {
    return Object.entries(normalizedExisting).map(([key, value]) => ({
      key,
      value,
    }));
  }

  const inputs: AlertWebhookCustomFieldInput[] = presets.map((preset) => ({
    key: preset.key,
    value: normalizedExisting[preset.key] ?? '',
    label: preset.label,
    placeholder: preset.placeholder,
    required: preset.required,
  }));

  Object.entries(normalizedExisting)
    .filter(([key]) => !presets.some((preset) => preset.key === key))
    .forEach(([key, value]) => {
      inputs.push({
        key,
        value,
      });
    });

  return inputs;
}

export function normalizeAlertWebhookCustomFields(
  service: string,
  fields: Record<string, string> = {},
) {
  if (service.trim().toLowerCase() !== 'pushover') {
    return { ...fields };
  }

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

export function getAlertWebhookSetupInstructionsTitle() {
  return ALERT_WEBHOOK_SETUP_INSTRUCTIONS_TITLE;
}

export function getAlertWebhookNamePlaceholder(templateName?: string) {
  return templateName || ALERT_WEBHOOK_NAME_PLACEHOLDER;
}

export function getAlertWebhookUrlPlaceholder(urlPattern?: string) {
  return urlPattern || ALERT_WEBHOOK_URL_PLACEHOLDER;
}

export function getAlertWebhookSummaryLabel(enabledCount: number, totalCount: number) {
  return `${enabledCount} of ${totalCount} webhooks enabled`;
}

export function getAlertWebhookToggleAllLabel(enabled: boolean) {
  return enabled ? ALERT_WEBHOOK_ENABLE_ALL_LABEL : ALERT_WEBHOOK_DISABLE_ALL_LABEL;
}

export function getAlertWebhookToggleLabel(enabled: boolean) {
  return enabled ? ALERT_WEBHOOK_ENABLED_LABEL : ALERT_WEBHOOK_DISABLED_LABEL;
}

export function getAlertWebhookTestLabel(isTesting: boolean, ascii = false) {
  if (!isTesting) {
    return ALERT_WEBHOOK_TEST_LABEL;
  }
  return ascii ? ALERT_WEBHOOK_TESTING_ASCII_LABEL : ALERT_WEBHOOK_TESTING_LABEL;
}

export function getAlertWebhookSubmitLabel(isEditing: boolean) {
  return isEditing ? ALERT_WEBHOOK_UPDATE_LABEL : ALERT_WEBHOOK_ADD_LABEL;
}

export function getAlertWebhookTestSuccess() {
  return ALERT_WEBHOOK_TEST_SUCCESS;
}

export function getAlertWebhookTestFailure() {
  return ALERT_WEBHOOK_TEST_FAILURE;
}

export function getAlertWebhooksSectionTitle() {
  return ALERT_WEBHOOKS_SECTION_TITLE;
}

export function getAlertWebhooksSectionDescription() {
  return ALERT_WEBHOOKS_SECTION_DESCRIPTION;
}

export function getAlertWebhookMutationSuccess(action: 'add' | 'update' | 'delete') {
  switch (action) {
    case 'add':
      return ALERT_WEBHOOK_ADD_SUCCESS;
    case 'update':
      return ALERT_WEBHOOK_UPDATE_SUCCESS;
    default:
      return ALERT_WEBHOOK_DELETE_SUCCESS;
  }
}

export function getAlertWebhookMutationFailure(action: 'add' | 'update' | 'delete') {
  switch (action) {
    case 'add':
      return ALERT_WEBHOOK_ADD_FAILURE;
    case 'update':
      return ALERT_WEBHOOK_UPDATE_FAILURE;
    default:
      return ALERT_WEBHOOK_DELETE_FAILURE;
  }
}
