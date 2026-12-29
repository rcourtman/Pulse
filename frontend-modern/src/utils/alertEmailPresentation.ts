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
export const ALERT_EMAIL_PASSWORD_PLACEHOLDER = 'Enter password or API key';
export const ALERT_EMAIL_PASSWORD_SAVED_PLACEHOLDER = 'Leave blank to keep saved password';
export const ALERT_EMAIL_PASSWORD_HELP =
  'Leave blank to keep a saved password for the same SMTP server and port. Changing the server, port, or turning off encryption requires entering it again.';
export const ALERT_EMAIL_PASSWORD_REENTRY_ERROR =
  'Changing the SMTP server, port, or turning off encryption requires entering the password again.';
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
  patch: {
    tls: boolean;
    startTLS: boolean;
  };
}

interface AlertEmailServerIssue {
  message: string;
  actionLabel?: string;
  patch?: {
    server: string;
    port?: number;
    tls?: boolean;
    startTLS?: boolean;
  };
}

interface AlertEmailRecipientsIssue {
  message: string;
  actionLabel?: string;
  splitRecipients?: string[];
}

interface AlertEmailSavedDestinationState {
  server: string;
  port: number;
  tls: boolean;
  startTLS: boolean;
  password?: string;
  hasPassword?: boolean;
  savedServer?: string;
  savedPort?: number;
  savedTls?: boolean;
  savedStartTLS?: boolean;
}

function parseValidSMTPPort(raw: string | undefined): number | undefined {
  if (!raw || !/^\d+$/.test(raw)) return undefined;
  const parsed = Number.parseInt(raw, 10);
  return parsed >= 1 && parsed <= 65535 ? parsed : undefined;
}

function stripIpv6Brackets(host: string): string {
  return host.startsWith('[') && host.endsWith(']') ? host.slice(1, -1) : host;
}

/**
 * Describes what is wrong with the SMTP server field, if anything.
 *
 * `required` is set while email notifications are on: the server refuses to
 * send through a blank host, so an enabled destination without one can never
 * deliver and must not be saved that way.
 */
export function getAlertEmailServerIssue(
  server: string,
  options: { required?: boolean } = {},
): AlertEmailServerIssue | null {
  const trimmed = server.trim();
  if (!trimmed) {
    return options.required ? { message: ALERT_EMAIL_SMTP_SERVER_REQUIRED_ERROR } : null;
  }

  const schemeMatch = /^([a-z][a-z0-9+.-]*):\/\//i.exec(trimmed);
  if (schemeMatch) {
    const scheme = schemeMatch[1].toLowerCase();
    let host: string;
    let port: number | undefined;
    try {
      const parsed = new URL(trimmed);
      host = stripIpv6Brackets(parsed.hostname.trim());
      port = parseValidSMTPPort(parsed.port);
    } catch {
      const remainder = trimmed.slice(schemeMatch[0].length);
      const authority = remainder.split(/[/?#]/, 1)[0] ?? '';
      const hostPort = authority.includes('@')
        ? authority.slice(authority.lastIndexOf('@') + 1)
        : authority;
      const bracketMatch = /^\[([^\]]+)\](?::(\d+))?$/.exec(hostPort);
      if (bracketMatch) {
        host = bracketMatch[1].trim();
        port = parseValidSMTPPort(bracketMatch[2]);
      } else {
        const colonCount = (hostPort.match(/:/g) ?? []).length;
        if (colonCount === 1) {
          const [rawHost, rawPort] = hostPort.split(':');
          host = rawHost.trim();
          port = parseValidSMTPPort(rawPort);
        } else {
          host = hostPort.trim();
        }
      }
    }

    if (host && !/[\s/]/.test(host)) {
      const patch: AlertEmailServerIssue['patch'] = { server: host };
      if (port !== undefined) {
        patch.port = port;
      }
      if (scheme === 'smtps' || port === 465) {
        patch.tls = true;
        patch.startTLS = false;
      } else if (scheme === 'starttls') {
        patch.tls = false;
        patch.startTLS = true;
      }
      return {
        message: 'Enter only the SMTP hostname or IP address, without a protocol or port.',
        actionLabel: port !== undefined ? `Use ${host} (port ${port})` : `Use ${host}`,
        patch,
      };
    }

    return {
      message: 'Enter only the SMTP hostname or IP address, without a protocol or port.',
    };
  }

  const bracketedIpv6Match = /^\[([^\]]+)\](?::(\d+))?$/.exec(trimmed);
  if (bracketedIpv6Match) {
    const host = bracketedIpv6Match[1].trim();
    const rawPort = bracketedIpv6Match[2];
    const port = parseValidSMTPPort(rawPort);
    if (host && !/[\s/]/.test(host)) {
      const patch: AlertEmailServerIssue['patch'] = { server: host };
      if (port !== undefined) {
        patch.port = port;
        if (port === 465) {
          patch.tls = true;
          patch.startTLS = false;
        }
      }
      return {
        message: rawPort
          ? 'Enter the port in the SMTP port field, not in SMTP server.'
          : 'Enter IPv6 addresses without square brackets in SMTP server.',
        actionLabel: port !== undefined ? `Use ${host} (port ${port})` : `Use ${host}`,
        patch,
      };
    }
  }

  const colonCount = (trimmed.match(/:/g) ?? []).length;
  if (colonCount === 1 && !/[\s/]/.test(trimmed)) {
    const [rawHost, rawPort] = trimmed.split(':');
    const host = rawHost.trim();
    if (host && /^\d+$/.test(rawPort)) {
      const port = parseValidSMTPPort(rawPort);
      const patch: AlertEmailServerIssue['patch'] = { server: host };
      if (port !== undefined) {
        patch.port = port;
        if (port === 465) {
          patch.tls = true;
          patch.startTLS = false;
        }
      }
      return {
        message: 'Enter the port in the SMTP port field, not in SMTP server.',
        actionLabel: port !== undefined ? `Use ${host} (port ${port})` : `Use ${host}`,
        patch,
      };
    }
  }

  if (/[\s/]/.test(trimmed)) {
    return {
      message: 'Enter only the SMTP hostname or IP address, without spaces or a path.',
    };
  }

  return null;
}

export function getAlertEmailPortIssue(port: number): string | null {
  if (port === 0) return null;
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    return ALERT_EMAIL_SMTP_PORT_RANGE_ERROR;
  }
  return null;
}

const SEMICOLON_CHAR_CODE = 59;
const DEFAULT_SMTP_PORT = 587;

function hasControlChar(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f) return true;
  }
  return false;
}

function isValidEmailAddrSpec(addrSpec: string): boolean {
  if (!addrSpec || hasControlChar(addrSpec) || /\s/.test(addrSpec)) {
    return false;
  }

  let atIndex = -1;
  let inQuotes = false;
  let escaped = false;
  for (let i = 0; i < addrSpec.length; i += 1) {
    const ch = addrSpec[i];
    if (escaped) {
      escaped = false;
      continue;
    }
    if (ch === '\\' && inQuotes) {
      escaped = true;
      continue;
    }
    if (ch === '"') {
      inQuotes = !inQuotes;
      continue;
    }
    if (!inQuotes && ch === '@') {
      if (atIndex !== -1) return false;
      atIndex = i;
    }
  }
  if (inQuotes || escaped || atIndex <= 0 || atIndex >= addrSpec.length - 1) {
    return false;
  }

  const local = addrSpec.slice(0, atIndex);
  const domain = addrSpec.slice(atIndex + 1);

  if (local.startsWith('"') && local.endsWith('"')) {
    if (local.length < 3) return false;
  } else {
    if (
      local.startsWith('.') ||
      local.endsWith('.') ||
      local.includes('..') ||
      /[<>(),;:@\\[\]"]/.test(local)
    ) {
      return false;
    }
  }

  if (domain.startsWith('[') && domain.endsWith(']')) {
    const literal = domain.slice(1, -1);
    return literal.length > 0 && !/[\s[\]\\]/.test(literal);
  }

  if (
    domain.startsWith('.') ||
    domain.endsWith('.') ||
    domain.includes('..') ||
    /[<>(),;:@\\[\]"]/.test(domain)
  ) {
    return false;
  }

  const labels = domain.split('.');
  return labels.every(
    (label) => label.length > 0 && !label.startsWith('-') && !label.endsWith('-'),
  );
}

/**
 * Mirrors Go net/mail.ParseAddress acceptance for bare `local@domain` and
 * RFC 5322 `Display Name <local@domain>` forms (including single-label internal
 * domains such as `alerts@localhost`).
 */
export function isValidEmailAddress(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed || hasControlChar(trimmed)) {
    return false;
  }

  if (trimmed.endsWith('>')) {
    let openIndex = -1;
    let inQuotes = false;
    let escaped = false;
    for (let i = 0; i < trimmed.length - 1; i += 1) {
      const ch = trimmed[i];
      if (escaped) {
        escaped = false;
        continue;
      }
      if (ch === '\\' && inQuotes) {
        escaped = true;
        continue;
      }
      if (ch === '"') {
        inQuotes = !inQuotes;
        continue;
      }
      if (!inQuotes) {
        if (ch === '>') return false;
        if (ch === '<') {
          if (openIndex !== -1) return false;
          openIndex = i;
        }
      }
    }
    if (inQuotes || escaped || openIndex === -1) {
      return false;
    }
    const displayName = trimmed.slice(0, openIndex).trim();
    if (displayName && !(displayName.startsWith('"') && displayName.endsWith('"'))) {
      if (/[<>(),;:@]/.test(displayName)) {
        return false;
      }
    }
    const addrSpec = trimmed.slice(openIndex + 1, -1).trim();
    return isValidEmailAddrSpec(addrSpec);
  }

  return isValidEmailAddrSpec(trimmed);
}

function splitSpaceSeparatedAddresses(line: string): string[] | null {
  const trimmed = line.trim();
  if (!trimmed || trimmed.includes('<') || trimmed.includes('>') || trimmed.includes('"')) {
    return null;
  }
  const tokens = trimmed.split(/\s+/).filter(Boolean);
  if (tokens.length > 1 && tokens.every((token) => token.includes('@'))) {
    return tokens;
  }
  return null;
}

function splitRecipientLineOutsideQuotes(line: string): string[] {
  const parts: string[] = [];
  let current = '';
  let inQuotes = false;
  let escaped = false;
  for (let i = 0; i < line.length; i += 1) {
    const ch = line[i];
    if (escaped) {
      current += ch;
      escaped = false;
      continue;
    }
    if (ch === '\\' && inQuotes) {
      current += ch;
      escaped = true;
      continue;
    }
    if (ch === '"') {
      inQuotes = !inQuotes;
      current += ch;
      continue;
    }
    if (!inQuotes && (ch === ',' || ch.charCodeAt(0) === SEMICOLON_CHAR_CODE)) {
      parts.push(current);
      current = '';
      continue;
    }
    current += ch;
  }
  parts.push(current);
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
  if (!trimmed) {
    return options.required ? ALERT_EMAIL_FROM_REQUIRED_ERROR : null;
  }

  const delimitedParts = splitRecipientLineOutsideQuotes(trimmed);
  if (delimitedParts.length > 1 || splitSpaceSeparatedAddresses(trimmed) !== null) {
    return ALERT_EMAIL_FROM_MULTIPLE_ERROR;
  }

  if (!isValidEmailAddress(trimmed)) {
    return ALERT_EMAIL_FROM_INVALID_ERROR;
  }

  return null;
}

export function getAlertEmailRecipientsIssue(
  recipients: readonly string[],
): AlertEmailRecipientsIssue | null {
  let hasDelimitedLine = false;
  const delimitedSplit: string[] = [];

  for (const line of recipients) {
    const trimmed = line.trim();
    if (!trimmed) {
      delimitedSplit.push(line);
      continue;
    }
    const parts = splitRecipientLineOutsideQuotes(line);
    if (parts.length > 1) {
      hasDelimitedLine = true;
      delimitedSplit.push(...parts);
    } else {
      delimitedSplit.push(line);
    }
  }

  if (hasDelimitedLine) {
    return {
      message: ALERT_EMAIL_RECIPIENTS_DELIMITER_ERROR,
      actionLabel: ALERT_EMAIL_RECIPIENTS_SPLIT_ACTION_LABEL,
      splitRecipients: delimitedSplit,
    };
  }

  let hasSpaceDelimitedLine = false;
  const spaceSplit: string[] = [];
  for (const line of recipients) {
    const tokens = splitSpaceSeparatedAddresses(line);
    if (tokens) {
      hasSpaceDelimitedLine = true;
      spaceSplit.push(...tokens);
    } else {
      spaceSplit.push(line);
    }
  }

  if (hasSpaceDelimitedLine) {
    return {
      message: ALERT_EMAIL_RECIPIENTS_SPACE_ERROR,
      actionLabel: ALERT_EMAIL_RECIPIENTS_SPLIT_ACTION_LABEL,
      splitRecipients: spaceSplit,
    };
  }

  for (let index = 0; index < recipients.length; index += 1) {
    const trimmed = recipients[index].trim();
    if (!trimmed) continue;
    if (!isValidEmailAddress(trimmed)) {
      return {
        message: `Recipient line ${index + 1} ("${trimmed}") is not a valid email address. Use address@example.com or Name <address@example.com>.`,
      };
    }
  }

  return null;
}

function effectiveSMTPPort(port: number | undefined): number {
  if (typeof port !== 'number' || !Number.isInteger(port) || port <= 0 || port > 65535) {
    return DEFAULT_SMTP_PORT;
  }
  return port;
}

function smtpTransportEncrypted(tls: boolean, startTLS: boolean, port: number): boolean {
  return tls || startTLS || port === 465;
}

/**
 * Mirrors backend EmailConfigKeepsSMTPServer in
 * internal/notifications/saved_credential_destination.go.
 */
export function emailConfigKeepsSavedSmtpServer(config: AlertEmailSavedDestinationState): boolean {
  const savedHost = (config.savedServer ?? '').trim();
  const requestedHost = config.server.trim();
  if (!savedHost || savedHost.toLowerCase() !== requestedHost.toLowerCase()) {
    return false;
  }
  const savedPort = effectiveSMTPPort(config.savedPort);
  const requestedPort = effectiveSMTPPort(config.port);
  if (savedPort !== requestedPort) {
    return false;
  }
  const savedEncrypted = smtpTransportEncrypted(
    Boolean(config.savedTls),
    Boolean(config.savedStartTLS),
    savedPort,
  );
  const requestedEncrypted = smtpTransportEncrypted(
    Boolean(config.tls),
    Boolean(config.startTLS),
    requestedPort,
  );
  return !savedEncrypted || requestedEncrypted;
}

/**
 * Mirrors backend allowPreservingSavedSMTPDestination: a blank password cannot
 * carry a saved credential to a different SMTP host/port or downgrade transport
 * encryption.
 */
export function getAlertEmailPasswordIssue(config: AlertEmailSavedDestinationState): string | null {
  if (!config.hasPassword || Boolean(config.password)) {
    return null;
  }
  if (!config.server.trim() || !(config.savedServer ?? '').trim()) {
    return null;
  }
  if (!emailConfigKeepsSavedSmtpServer(config)) {
    return ALERT_EMAIL_PASSWORD_REENTRY_ERROR;
  }
  return null;
}

export function getAlertEmailPasswordPlaceholder(hasPassword?: boolean): string {
  return hasPassword ? ALERT_EMAIL_PASSWORD_SAVED_PLACEHOLDER : ALERT_EMAIL_PASSWORD_PLACEHOLDER;
}

export function getAlertEmailBlockingIssue(
  config: AlertEmailSavedDestinationState & { from: string; to: readonly string[] },
): string | null {
  return (
    getAlertEmailServerIssue(config.server, { required: true })?.message ??
    getAlertEmailPortIssue(config.port) ??
    getAlertEmailFromIssue(config.from, { required: true }) ??
    getAlertEmailPasswordIssue(config) ??
    getAlertEmailRecipientsIssue(config.to)?.message ??
    null
  );
}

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

type EmailProviderOption = {
  name: string;
  smtpHost: string;
  smtpPort: number;
};

export function getAlertEmailProviderOptionLabel(provider: EmailProviderOption) {
  return `${provider.name} (${provider.smtpHost}:${provider.smtpPort})`;
}

export function getAlertEmailSetupInstructionsToggleLabel(showing: boolean) {
  return showing
    ? ALERT_EMAIL_HIDE_SETUP_INSTRUCTIONS_LABEL
    : ALERT_EMAIL_SHOW_SETUP_INSTRUCTIONS_LABEL;
}

export function getAlertEmailUsernamePlaceholder(provider: string) {
  return provider === 'SendGrid'
    ? ALERT_EMAIL_SENDGRID_USERNAME_PLACEHOLDER
    : ALERT_EMAIL_USERNAME_PLACEHOLDER;
}

export function getAlertEmailRecipientsPlaceholder(fromAddress?: string) {
  return `Leave empty to use ${fromAddress || ALERT_EMAIL_RECIPIENTS_FALLBACK_FROM}\n${ALERT_EMAIL_RECIPIENTS_PLACEHOLDER_SUFFIX}`;
}

export function getAlertEmailAdvancedToggleLabel(showing: boolean) {
  return showing
    ? ALERT_EMAIL_HIDE_ADVANCED_OPTIONS_LABEL
    : ALERT_EMAIL_SHOW_ADVANCED_OPTIONS_LABEL;
}

export function getAlertEmailTestButtonLabel(testing: boolean) {
  return testing ? ALERT_EMAIL_TESTING_LABEL : ALERT_EMAIL_TEST_LABEL;
}
