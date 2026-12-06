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
export const ALERT_EMAIL_PASSWORD_PLACEHOLDER = '••••••••';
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

export interface AlertEmailTransportNotice {
  kind: 'port587-tls' | 'port465-non-tls';
  tone: 'warning' | 'info';
  message: string;
  actionLabel: string;
  patch: {
    tls: boolean;
    startTLS: boolean;
  };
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
  if (config.port === 465 && !config.tls) {
    return {
      kind: 'port465-non-tls',
      tone: 'info',
      message: 'Port 465 always uses implicit TLS/SSL in Pulse regardless of the Security option.',
      actionLabel: 'Set security to TLS/SSL',
      patch: { tls: true, startTLS: false },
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
