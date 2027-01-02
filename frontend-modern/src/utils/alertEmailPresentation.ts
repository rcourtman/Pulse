export const ALERT_EMAIL_PROVIDER_LABEL = 'Email provider';
export const ALERT_EMAIL_MANUAL_CONFIGURATION_LABEL = 'Manual configuration';
export const ALERT_EMAIL_REAPPLY_DEFAULTS_LABEL = 'Reapply defaults';
export const ALERT_EMAIL_HIDE_SETUP_INSTRUCTIONS_LABEL = 'Hide setup instructions';
export const ALERT_EMAIL_SHOW_SETUP_INSTRUCTIONS_LABEL = 'Show setup instructions';
export const ALERT_EMAIL_SMTP_SERVER_LABEL = 'SMTP server';
export const ALERT_EMAIL_SMTP_SERVER_PLACEHOLDER = 'smtp.example.com';
export const ALERT_EMAIL_SMTP_PORT_LABEL = 'SMTP port';
export const ALERT_EMAIL_SMTP_PORT_PLACEHOLDER = '587';
export const ALERT_EMAIL_FROM_ADDRESS_LABEL = 'From address';
export const ALERT_EMAIL_FROM_ADDRESS_PLACEHOLDER = 'noreply@example.com';
// Shared with the SSO administrator-email field; not a supported SMTP setting.
export const ALERT_EMAIL_REPLY_TO_PLACEHOLDER = 'admin@example.com';
export const ALERT_EMAIL_USERNAME_LABEL = 'Username';
export const ALERT_EMAIL_USERNAME_PLACEHOLDER = 'username@example.com';
export const ALERT_EMAIL_SENDGRID_USERNAME_PLACEHOLDER = 'apikey';
export const ALERT_EMAIL_PASSWORD_LABEL = 'Password / API key';
export const ALERT_EMAIL_PASSWORD_REENTRY_ERROR = 'SMTP server changed. Enter the password again.';
export const ALERT_EMAIL_USERNAME_REQUIRED_ERROR =
  'Enter an SMTP username when using a password, or clear the password for an unauthenticated relay.';
export const ALERT_EMAIL_PASSWORD_REQUIRED_ERROR =
  'Enter a password or API key for this SMTP username, or clear the username for an unauthenticated relay.';
export const ALERT_EMAIL_PROVIDER_API_KEY_REQUIRED_ERROR =
  'Enter your provider API key to authenticate with this mail provider.';
export const ALERT_EMAIL_FROM_REQUIRED_ERROR =
  'Enter a From address. Without one, no alert email can be sent.';
export const ALERT_EMAIL_FROM_INVALID_ERROR =
  'Enter a valid email address (for example, alerts@example.com or Pulse <alerts@example.com>).';
export const ALERT_EMAIL_FROM_MULTIPLE_ERROR =
  'Enter a single From address, not multiple addresses.';
export const ALERT_EMAIL_PROVIDER_LOAD_ERROR =
  'Could not load email provider presets. You can still configure SMTP manually.';
export const ALERT_EMAIL_PROVIDER_RETRY_LABEL = 'Retry';
export const ALERT_EMAIL_SMTP_SERVER_REQUIRED_ERROR =
  'Enter an SMTP server, or choose an email provider to fill it in. Without one, no alert email can be sent.';
export const ALERT_EMAIL_SMTP_PORT_RANGE_ERROR =
  'SMTP port must be between 1 and 65535. Out-of-range ports reset to 587.';
export const ALERT_EMAIL_RECIPIENTS_DELIMITER_ERROR =
  'Put one recipient address per line. Comma- or semicolon-separated addresses on one line fail email delivery.';
export const ALERT_EMAIL_RECIPIENTS_SPACE_ERROR =
  'Put one recipient address per line. Space-separated addresses on one line fail email delivery.';
export const ALERT_EMAIL_RECIPIENTS_SPLIT_ACTION_LABEL = 'Split onto separate lines';
export const ALERT_EMAIL_RECIPIENTS_LABEL = 'Recipients (one per line)';
export const ALERT_EMAIL_RECIPIENTS_FALLBACK_FROM = 'the from address';
export const ALERT_EMAIL_RECIPIENTS_PLACEHOLDER_SUFFIX = 'Or add one recipient per line';
export const ALERT_EMAIL_HIDE_ADVANCED_OPTIONS_LABEL = 'Hide advanced options';
export const ALERT_EMAIL_SHOW_ADVANCED_OPTIONS_LABEL = 'Show advanced options';
export const ALERT_EMAIL_SECURITY_LABEL = 'Security';
export const ALERT_EMAIL_SECURITY_NONE_LABEL = 'None';
export const ALERT_EMAIL_SECURITY_STARTTLS_LABEL = 'STARTTLS (587)';
export const ALERT_EMAIL_SECURITY_TLS_LABEL = 'TLS/SSL (465)';
export const ALERT_EMAIL_RATE_LIMIT_LABEL = 'Rate limit';
export const ALERT_EMAIL_RATE_LIMIT_SUFFIX = '/min';
export const ALERT_EMAIL_RETRY_POLICY_HELP =
  'Email retries are managed by Pulse, not by this form.';
export const ALERT_EMAIL_BRANDING_HEADING = 'Email branding & subject';
export const ALERT_EMAIL_BRANDING_HELP =
  'Customize how alert emails appear in your inbox. Leave blank to use the default Pulse wording.';
export const ALERT_EMAIL_SUBJECT_PREFIX_LABEL = 'Subject prefix';
export const ALERT_EMAIL_SUBJECT_PREFIX_PLACEHOLDER = '[Pulse Alert]';
export const ALERT_EMAIL_SUBJECT_PREFIX_MAX_LENGTH = 64;
export const ALERT_EMAIL_BRAND_NAME_LABEL = 'Brand name';
export const ALERT_EMAIL_BRAND_NAME_PLACEHOLDER = 'Pulse Monitoring';
export const ALERT_EMAIL_BRAND_NAME_MAX_LENGTH = 80;
export const ALERT_EMAIL_FOOTER_NOTE_LABEL = 'Footer note';
export const ALERT_EMAIL_FOOTER_NOTE_PLACEHOLDER =
  'Optional plain-text note shown in the email footer';
export const ALERT_EMAIL_FOOTER_NOTE_MAX_LENGTH = 240;
export const ALERT_EMAIL_TEST_LABEL = 'Send test email';
export const ALERT_EMAIL_TESTING_LABEL = 'Sending test email…';
export const ALERT_EMAIL_TEST_DISABLED_HINT = 'Enable email notifications to send a test.';
export const ALERT_EMAIL_TEST_VALIDATION_BLOCKED_HINT =
  'Fix the highlighted email fields above to send a test.';

interface AlertEmailTransportNotice {
  kind: 'port587-tls' | 'port587-plain' | 'port465-non-tls' | 'port25-tls';
  tone: 'warning' | 'info';
  message: string;
  actionLabel: string;
  patch: { tls: boolean; startTLS: boolean };
}

interface AlertEmailServerIssue {
  message: string;
  actionLabel?: string;
  patch?: { server: string; port?: number; tls?: boolean; startTLS?: boolean };
}

interface AlertEmailRecipientsIssue {
  message: string;
  actionLabel?: string;
  splitRecipients?: string[];
}

interface AlertEmailSavedDestinationState {
  provider?: string;
  server: string;
  port: number;
  tls: boolean;
  startTLS: boolean;
  username?: string;
  password?: string;
  hasPassword?: boolean;
  savedServer?: string;
  savedPort?: number;
  savedTls?: boolean;
  savedStartTLS?: boolean;
}

const FIXED_PROVIDER_USERNAMES: Record<string, string> = {
  SendGrid: ALERT_EMAIL_SENDGRID_USERNAME_PLACEHOLDER,
  SparkPost: 'SMTP_Injection',
  Resend: 'resend',
};

export const getAlertEmailProviderDefaultUsername = (provider?: string): string | undefined =>
  FIXED_PROVIDER_USERNAMES[(provider ?? '').trim()];

export function resolveAlertEmailProviderChangeUsername(
  nextProvider: string,
  previousProvider: string,
  currentUsername: string,
): string {
  const nextFixed = getAlertEmailProviderDefaultUsername(nextProvider);
  if (nextFixed) return nextFixed;
  const previousFixed = getAlertEmailProviderDefaultUsername(previousProvider);
  return previousFixed && currentUsername === previousFixed ? '' : currentUsername;
}

const TEMPLATE_PLACEHOLDER_RE = /(\{[^{}\s]+\}|<[^<>\s]+>)/;
const SCHEME_PREFIX_RE = /^([a-z][a-z0-9+.-]*):\/\//i;
const VALID_DOMAIN_LABEL_RE = /^[a-zA-Z0-9\u0080-\uffff-]+$/;
const SMTP_HOST_SPACES_OR_PATH_ERROR =
  'Enter only the SMTP hostname or IP address, without spaces or a path.';
const SMTP_PORT_IN_HOST_ERROR = 'Enter the port in the SMTP port field, not in SMTP server.';

function parseValidSMTPPort(raw: string | undefined): number | undefined {
  if (!raw || !/^\d+$/.test(raw)) return undefined;
  const parsed = Number.parseInt(raw, 10);
  return parsed >= 1 && parsed <= 65535 ? parsed : undefined;
}

function extractHostPort(authority: string): { host: string; port?: number } {
  const hostPort = authority.slice(authority.lastIndexOf('@') + 1);
  const bracketMatch = /^\[([^\]]+)\](?::(.*))?$/.exec(hostPort);
  if (bracketMatch) {
    return { host: bracketMatch[1].trim(), port: parseValidSMTPPort(bracketMatch[2]) };
  }
  if ((hostPort.match(/:/g) ?? []).length === 1) {
    const [rawHost, rawPort] = hostPort.split(':');
    return { host: rawHost.trim(), port: parseValidSMTPPort(rawPort) };
  }
  return { host: hostPort.trim() };
}

function buildServerHostIssue(
  message: string,
  host: string,
  port?: number,
  scheme?: string,
): AlertEmailServerIssue {
  if (
    !host ||
    hasControlChar(host) ||
    /[\s/?#@]/.test(host) ||
    TEMPLATE_PLACEHOLDER_RE.test(host)
  ) {
    return { message };
  }
  const patch: AlertEmailServerIssue['patch'] = { server: host };
  if (port !== undefined) patch.port = port;
  if (scheme === 'smtps' || port === 465) {
    patch.tls = true;
    patch.startTLS = false;
  } else if (scheme === 'starttls') {
    patch.tls = false;
    patch.startTLS = true;
  }
  return {
    message,
    actionLabel: port !== undefined ? `Use ${host} (port ${port})` : `Use ${host}`,
    patch,
  };
}

export function getAlertEmailServerIssue(
  server: string,
  options: { required?: boolean } = {},
): AlertEmailServerIssue | null {
  const trimmed = server.trim();
  if (!trimmed) {
    return options.required ? { message: ALERT_EMAIL_SMTP_SERVER_REQUIRED_ERROR } : null;
  }

  const placeholder = TEMPLATE_PLACEHOLDER_RE.exec(trimmed);
  if (placeholder) {
    return { message: `Replace the placeholder ${placeholder[1]} with your SMTP server hostname.` };
  }

  const schemeMatch = SCHEME_PREFIX_RE.exec(trimmed);
  if (schemeMatch) {
    const scheme = schemeMatch[1].toLowerCase();
    let host: string;
    let port: number | undefined;
    try {
      const parsed = new URL(trimmed);
      host = parsed.hostname.trim().replace(/^\[|\]$/g, '');
      port = parseValidSMTPPort(parsed.port);
    } catch {
      ({ host, port } = extractHostPort(
        trimmed.slice(schemeMatch[0].length).split(/[/?#]/, 1)[0] ?? '',
      ));
    }
    return buildServerHostIssue(
      'Enter only the SMTP hostname or IP address, without a protocol or port.',
      host,
      port,
      scheme,
    );
  }

  if (/^mailto:/i.test(trimmed) || trimmed.includes('@')) {
    return {
      message:
        'Enter the SMTP server hostname (for example, smtp.example.com), not an email address.',
    };
  }
  if (hasControlChar(trimmed) || /\s/.test(trimmed))
    return { message: SMTP_HOST_SPACES_OR_PATH_ERROR };
  if (/[/?#]/.test(trimmed)) {
    const { host, port } = extractHostPort(trimmed.split(/[/?#]/, 1)[0] ?? '');
    return buildServerHostIssue(
      trimmed.includes('/')
        ? SMTP_HOST_SPACES_OR_PATH_ERROR
        : 'Enter only the SMTP hostname or IP address, without a query or fragment.',
      host,
      port,
    );
  }

  const bracketMatch = /^\[([^\]]+)\](?::(.*))?$/.exec(trimmed);
  if (bracketMatch) {
    return buildServerHostIssue(
      bracketMatch[2] !== undefined
        ? SMTP_PORT_IN_HOST_ERROR
        : 'Enter IPv6 addresses without square brackets in SMTP server.',
      bracketMatch[1].trim(),
      parseValidSMTPPort(bracketMatch[2]),
    );
  }

  if ((trimmed.match(/:/g) ?? []).length === 1) {
    const { host, port } = extractHostPort(trimmed);
    return buildServerHostIssue(SMTP_PORT_IN_HOST_ERROR, host, port);
  }

  return null;
}

export const getAlertEmailPortIssue = (port: number): string | null =>
  port === 0 || (Number.isInteger(port) && port >= 1 && port <= 65535)
    ? null
    : ALERT_EMAIL_SMTP_PORT_RANGE_ERROR;

const SEMICOLON_CHAR_CODE = 59;
const DEFAULT_SMTP_PORT = 587;
const INVALID_UNQUOTED_EMAIL_PART = /[<>(),;:@\\[\]"]/;

function hasControlChar(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f) return true;
  }
  return false;
}

function scanOutsideQuotes(
  value: string,
  end: number,
  onUnquoted: (ch: string, index: number) => boolean | void,
): boolean {
  let inQuotes = false;
  let escaped = false;
  for (let i = 0; i < end; i += 1) {
    const ch = value[i];
    if (escaped) {
      escaped = false;
    } else if (ch === '\\' && inQuotes) {
      escaped = true;
    } else if (ch === '"') {
      inQuotes = !inQuotes;
    } else if (!inQuotes && onUnquoted(ch, i) === false) {
      return false;
    }
  }
  return !inQuotes && !escaped;
}

function isValidUnquotedPart(part: string): boolean {
  return (
    !part.startsWith('.') &&
    !part.endsWith('.') &&
    !part.includes('..') &&
    !INVALID_UNQUOTED_EMAIL_PART.test(part)
  );
}

function isValidEmailAddrSpec(addrSpec: string): boolean {
  if (!addrSpec || hasControlChar(addrSpec) || /\s/.test(addrSpec)) return false;

  let atIndex = -1;
  const balanced = scanOutsideQuotes(addrSpec, addrSpec.length, (ch, i) => {
    if (ch !== '@') return;
    if (atIndex !== -1) return false;
    atIndex = i;
  });
  if (!balanced || atIndex <= 0 || atIndex >= addrSpec.length - 1) return false;

  const local = addrSpec.slice(0, atIndex);
  const domain = addrSpec.slice(atIndex + 1);
  const localValid =
    local.startsWith('"') && local.endsWith('"')
      ? local.length >= 3
      : isValidUnquotedPart(local) && !TEMPLATE_PLACEHOLDER_RE.test(local);
  if (!localValid) return false;

  if (domain.startsWith('[') && domain.endsWith(']')) {
    const literal = domain.slice(1, -1);
    return literal.length > 0 && !/[\s[\]\\]/.test(literal);
  }
  return (
    isValidUnquotedPart(domain) &&
    domain
      .split('.')
      .every(
        (label) =>
          VALID_DOMAIN_LABEL_RE.test(label) && !label.startsWith('-') && !label.endsWith('-'),
      )
  );
}

/**
 * Mirrors Go net/mail.ParseAddress acceptance for bare `local@domain` and
 * RFC 5322 `Display Name <local@domain>` forms (including single-label internal
 * domains such as `alerts@localhost`).
 */
export function isValidEmailAddress(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed || hasControlChar(trimmed)) return false;
  if (!trimmed.endsWith('>')) return isValidEmailAddrSpec(trimmed);

  let openIndex = -1;
  const balanced = scanOutsideQuotes(trimmed, trimmed.length - 1, (ch, i) => {
    if (ch === '>') return false;
    if (ch !== '<') return;
    if (openIndex !== -1) return false;
    openIndex = i;
  });
  if (!balanced || openIndex === -1) return false;

  const displayName = trimmed.slice(0, openIndex).trim();
  if (
    displayName &&
    !(displayName.startsWith('"') && displayName.endsWith('"')) &&
    /[<>(),;:@]/.test(displayName)
  ) {
    return false;
  }
  return isValidEmailAddrSpec(trimmed.slice(openIndex + 1, -1).trim());
}

function splitSpaceSeparatedAddresses(line: string): string[] | null {
  const trimmed = line.trim();
  if (!trimmed || trimmed.includes('<') || trimmed.includes('>') || trimmed.includes('"')) {
    return null;
  }
  const tokens = trimmed.split(/\s+/).filter(Boolean);
  return tokens.length > 1 && tokens.every((token) => token.includes('@')) ? tokens : null;
}

function splitRecipientLineOutsideQuotes(line: string): string[] {
  const parts: string[] = [];
  let start = 0;
  scanOutsideQuotes(line, line.length, (ch, i) => {
    if (ch === ',' || ch.charCodeAt(0) === SEMICOLON_CHAR_CODE) {
      parts.push(line.slice(start, i));
      start = i + 1;
    }
  });
  parts.push(line.slice(start));
  return parts.map((part) => part.trim()).filter(Boolean);
}

export function parseAlertEmailRecipients(line: string): string[] {
  return splitRecipientLineOutsideQuotes(line).flatMap(
    (part) => splitSpaceSeparatedAddresses(part) ?? [part],
  );
}

export function getAlertEmailFromIssue(
  from: string,
  options: { required?: boolean } = {},
): string | null {
  const trimmed = from.trim();
  if (!trimmed) return options.required ? ALERT_EMAIL_FROM_REQUIRED_ERROR : null;
  if (
    splitRecipientLineOutsideQuotes(trimmed).length > 1 ||
    splitSpaceSeparatedAddresses(trimmed) !== null
  ) {
    return ALERT_EMAIL_FROM_MULTIPLE_ERROR;
  }
  return isValidEmailAddress(trimmed) ? null : ALERT_EMAIL_FROM_INVALID_ERROR;
}

function splitRecipientsByPass(
  recipients: readonly string[],
  splitLine: (line: string) => string[] | null,
  message: string,
): AlertEmailRecipientsIssue | null {
  let changed = false;
  const splitRecipients = recipients.flatMap((line) => {
    const parts = splitLine(line);
    if (!parts) return [line];
    changed = true;
    return parts;
  });
  return changed
    ? { message, actionLabel: ALERT_EMAIL_RECIPIENTS_SPLIT_ACTION_LABEL, splitRecipients }
    : null;
}

export function getAlertEmailRecipientsIssue(
  recipients: readonly string[],
): AlertEmailRecipientsIssue | null {
  const delimitedIssue = splitRecipientsByPass(
    recipients,
    (line) => {
      if (!line.trim()) return null;
      const parts = splitRecipientLineOutsideQuotes(line);
      return parts.length > 1 ? parts : null;
    },
    ALERT_EMAIL_RECIPIENTS_DELIMITER_ERROR,
  );
  if (delimitedIssue) return delimitedIssue;

  const spaceIssue = splitRecipientsByPass(
    recipients,
    splitSpaceSeparatedAddresses,
    ALERT_EMAIL_RECIPIENTS_SPACE_ERROR,
  );
  if (spaceIssue) return spaceIssue;

  for (let index = 0; index < recipients.length; index += 1) {
    const trimmed = recipients[index].trim();
    if (trimmed && !isValidEmailAddress(trimmed)) {
      return {
        message: `Recipient line ${index + 1} ("${trimmed}") is not a valid email address. Use address@example.com or Name <address@example.com>.`,
      };
    }
  }
  return null;
}

const effectiveSMTPPort = (port: number | undefined): number =>
  typeof port === 'number' && Number.isInteger(port) && port > 0 && port <= 65535
    ? port
    : DEFAULT_SMTP_PORT;

const smtpTransportEncrypted = (tls: boolean, startTLS: boolean, port: number): boolean =>
  tls || startTLS || port === 465;

// Mirrors backend EmailConfigKeepsSMTPServer in saved_credential_destination.go.
function savedEmailPasswordIssue(config: AlertEmailSavedDestinationState): string | null {
  const savedHost = (config.savedServer ?? '').trim();
  if (!savedHost || savedHost.toLowerCase() !== config.server.trim().toLowerCase()) {
    return ALERT_EMAIL_PASSWORD_REENTRY_ERROR;
  }
  const savedPort = effectiveSMTPPort(config.savedPort);
  const requestedPort = effectiveSMTPPort(config.port);
  if (savedPort !== requestedPort) return 'SMTP port changed. Enter the password again.';
  const savedEnc = smtpTransportEncrypted(
    Boolean(config.savedTls),
    Boolean(config.savedStartTLS),
    savedPort,
  );
  const reqEnc = smtpTransportEncrypted(
    Boolean(config.tls),
    Boolean(config.startTLS),
    requestedPort,
  );
  return savedEnc && !reqEnc ? 'Turn encryption back on to keep the saved password.' : null;
}

export const emailConfigKeepsSavedSmtpServer = (config: AlertEmailSavedDestinationState): boolean =>
  savedEmailPasswordIssue(config) === null;

function hasEffectiveEmailPassword(config: AlertEmailSavedDestinationState): boolean {
  if (config.password) return true;
  if (!config.hasPassword) return false;
  return !(config.savedServer ?? '').trim() || emailConfigKeepsSavedSmtpServer(config);
}

// Mirrors backend ValidateConfiguration/resolveProviderUsername.
export function getAlertEmailUsernameIssue(
  config: AlertEmailSavedDestinationState,
  options: { required?: boolean } = {},
): string | null {
  const username = config.username ?? '';
  const trimmed = username.trim();
  if (trimmed) {
    if (hasControlChar(username))
      return 'SMTP username cannot contain line breaks or control characters.';
    return SCHEME_PREFIX_RE.test(trimmed) ? 'Enter your SMTP username or login, not a URL.' : null;
  }
  if (!options.required) return null;
  const provider = (config.provider ?? '').trim();
  if (getAlertEmailProviderDefaultUsername(provider) || provider === 'Postmark') return null;
  return hasEffectiveEmailPassword(config) ? ALERT_EMAIL_USERNAME_REQUIRED_ERROR : null;
}

// Mirrors backend allowPreservingSavedSMTPDestination and ValidateConfiguration.
export function getAlertEmailPasswordIssue(
  config: AlertEmailSavedDestinationState,
  options: { required?: boolean } = {},
): string | null {
  if (
    config.hasPassword &&
    !config.password &&
    config.server.trim() &&
    config.savedServer?.trim()
  ) {
    return savedEmailPasswordIssue(config);
  }
  if (!options.required || hasEffectiveEmailPassword(config)) return null;

  const provider = (config.provider ?? '').trim();
  const fixedUsername = getAlertEmailProviderDefaultUsername(provider);
  const trimmedUsername = (config.username ?? '').trim();
  if (
    (fixedUsername && (!trimmedUsername || trimmedUsername === fixedUsername)) ||
    (provider === 'Postmark' && !trimmedUsername)
  ) {
    return ALERT_EMAIL_PROVIDER_API_KEY_REQUIRED_ERROR;
  }
  return trimmedUsername ? ALERT_EMAIL_PASSWORD_REQUIRED_ERROR : null;
}

export const getAlertEmailPasswordHint = (
  config: AlertEmailSavedDestinationState,
): string | null =>
  !config.password && hasEffectiveEmailPassword(config)
    ? 'Leave blank to keep the saved password.'
    : null;

export const getAlertEmailBlockingIssue = (
  config: AlertEmailSavedDestinationState & { from: string; to: readonly string[] },
): string | null =>
  getAlertEmailServerIssue(config.server, { required: true })?.message ??
  getAlertEmailPortIssue(config.port) ??
  getAlertEmailFromIssue(config.from, { required: true }) ??
  getAlertEmailUsernameIssue(config, { required: true }) ??
  getAlertEmailPasswordIssue(config, { required: true }) ??
  getAlertEmailRecipientsIssue(config.to)?.message ??
  null;

export function getAlertEmailTransportNotice(config: {
  port: number;
  tls: boolean;
  startTLS: boolean;
}): AlertEmailTransportNotice | null {
  if (config.port === 587 && config.tls) {
    return {
      kind: 'port587-tls',
      tone: 'warning',
      message:
        'Port 587 usually uses STARTTLS. Implicit TLS/SSL often fails handshake on this port.',
      actionLabel: 'Switch to STARTTLS',
      patch: { tls: false, startTLS: true },
    };
  }
  if (config.port === 587 && !config.tls && !config.startTLS) {
    return {
      kind: 'port587-plain',
      tone: 'warning',
      message:
        'Port 587 normally requires STARTTLS. Sending without encryption often fails or exposes credentials.',
      actionLabel: 'Enable STARTTLS',
      patch: { tls: false, startTLS: true },
    };
  }
  if (config.port === 465 && !config.tls) {
    return {
      kind: 'port465-non-tls',
      tone: 'info',
      message: 'Port 465 always uses implicit TLS/SSL in Pulse regardless of the Security option.',
      actionLabel: 'Set security to TLS/SSL',
      patch: { tls: true, startTLS: false },
    };
  }
  if (config.port === 25 && config.tls) {
    return {
      kind: 'port25-tls',
      tone: 'warning',
      message:
        'Port 25 does not use implicit TLS/SSL and usually fails TLS handshake. Use None or STARTTLS instead.',
      actionLabel: 'Switch to None',
      patch: { tls: false, startTLS: false },
    };
  }
  return null;
}

type EmailProviderOption = { name: string; smtpHost: string; smtpPort: number };

export const getAlertEmailProviderOptionLabel = (provider: EmailProviderOption) =>
  `${provider.name} (${provider.smtpHost}:${provider.smtpPort})`;

export const getAlertEmailSetupInstructionsToggleLabel = (showing: boolean) =>
  showing ? ALERT_EMAIL_HIDE_SETUP_INSTRUCTIONS_LABEL : ALERT_EMAIL_SHOW_SETUP_INSTRUCTIONS_LABEL;

export const getAlertEmailUsernamePlaceholder = (provider: string) => {
  const trimmed = provider.trim();
  if (trimmed === 'Postmark') return 'API token (optional)';
  return getAlertEmailProviderDefaultUsername(trimmed) ?? ALERT_EMAIL_USERNAME_PLACEHOLDER;
};

export const getAlertEmailRecipientsPlaceholder = (fromAddress?: string) =>
  `Leave empty to use ${fromAddress || ALERT_EMAIL_RECIPIENTS_FALLBACK_FROM}\n${ALERT_EMAIL_RECIPIENTS_PLACEHOLDER_SUFFIX}`;

export const getAlertEmailAdvancedToggleLabel = (showing: boolean) =>
  showing ? ALERT_EMAIL_HIDE_ADVANCED_OPTIONS_LABEL : ALERT_EMAIL_SHOW_ADVANCED_OPTIONS_LABEL;

export const getAlertEmailTestButtonLabel = (testing: boolean) =>
  testing ? ALERT_EMAIL_TESTING_LABEL : ALERT_EMAIL_TEST_LABEL;
