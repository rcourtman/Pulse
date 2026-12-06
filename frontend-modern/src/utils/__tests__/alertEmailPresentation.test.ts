import { describe, expect, it } from 'vitest';
import {
  ALERT_EMAIL_MANUAL_CONFIGURATION_LABEL,
  ALERT_EMAIL_PASSWORD_PLACEHOLDER,
  ALERT_EMAIL_PROVIDER_LABEL,
  ALERT_EMAIL_REAPPLY_DEFAULTS_LABEL,
  ALERT_EMAIL_REPLY_TO_PLACEHOLDER,
  ALERT_EMAIL_RETRY_POLICY_HELP,
  ALERT_EMAIL_SMTP_PORT_PLACEHOLDER,
  ALERT_EMAIL_SMTP_SERVER_PLACEHOLDER,
  ALERT_EMAIL_TEST_DISABLED_HINT,
  ALERT_EMAIL_TESTING_LABEL,
  getAlertEmailAdvancedToggleLabel,
  getAlertEmailProviderOptionLabel,
  getAlertEmailRecipientsPlaceholder,
  getAlertEmailSetupInstructionsToggleLabel,
  getAlertEmailTestButtonLabel,
  getAlertEmailTransportNotice,
  getAlertEmailUsernamePlaceholder,
} from '@/utils/alertEmailPresentation';

describe('alertEmailPresentation', () => {
  it('exposes canonical provider vocabulary and option formatting', () => {
    expect(ALERT_EMAIL_PROVIDER_LABEL).toBe('Email provider');
    expect(ALERT_EMAIL_MANUAL_CONFIGURATION_LABEL).toBe('Manual configuration');
    expect(ALERT_EMAIL_REAPPLY_DEFAULTS_LABEL).toBe('Reapply defaults');
    expect(
      getAlertEmailProviderOptionLabel({
        name: 'SendGrid',
        smtpHost: 'smtp.sendgrid.net',
        smtpPort: 587,
      }),
    ).toBe('SendGrid (smtp.sendgrid.net:587)');
  });

  it('exposes canonical placeholders and toggle labels', () => {
    expect(ALERT_EMAIL_SMTP_SERVER_PLACEHOLDER).toBe('smtp.example.com');
    expect(ALERT_EMAIL_SMTP_PORT_PLACEHOLDER).toBe('587');
    expect(ALERT_EMAIL_REPLY_TO_PLACEHOLDER).toBe('admin@example.com');
    expect(ALERT_EMAIL_PASSWORD_PLACEHOLDER).toBe('••••••••');
    expect(getAlertEmailUsernamePlaceholder('SendGrid')).toBe('apikey');
    expect(getAlertEmailUsernamePlaceholder('SMTP2GO')).toBe('username@example.com');
    expect(getAlertEmailRecipientsPlaceholder('ops@example.com')).toBe(
      'Leave empty to use ops@example.com\nOr add one recipient per line',
    );
    expect(getAlertEmailSetupInstructionsToggleLabel(true)).toBe('Hide setup instructions');
    expect(getAlertEmailSetupInstructionsToggleLabel(false)).toBe('Show setup instructions');
    expect(getAlertEmailAdvancedToggleLabel(true)).toBe('Hide advanced options');
    expect(getAlertEmailAdvancedToggleLabel(false)).toBe('Show advanced options');
  });

  it('explains that the form does not configure email retries', () => {
    expect(ALERT_EMAIL_RETRY_POLICY_HELP).toBe(
      'Email retries are managed by Pulse, not by this form.',
    );
  });

  it('exposes canonical test-email button labels and transport mismatch notices', () => {
    expect(getAlertEmailTestButtonLabel(false)).toBe('Send test email');
    expect(getAlertEmailTestButtonLabel(true)).toBe(ALERT_EMAIL_TESTING_LABEL);
    expect(ALERT_EMAIL_TEST_DISABLED_HINT).toBe('Enable email notifications to send a test.');

    expect(getAlertEmailTransportNotice({ port: 587, tls: true, startTLS: false })).toEqual({
      kind: 'port587-tls',
      tone: 'warning',
      message:
        'Port 587 usually uses STARTTLS. Implicit TLS/SSL often fails handshake on this port.',
      actionLabel: 'Switch to STARTTLS',
      patch: { tls: false, startTLS: true },
    });
    expect(getAlertEmailTransportNotice({ port: 587, tls: false, startTLS: true })).toBeNull();
    expect(getAlertEmailTransportNotice({ port: 465, tls: false, startTLS: true })).toEqual({
      kind: 'port465-non-tls',
      tone: 'info',
      message: 'Port 465 always uses implicit TLS/SSL in Pulse regardless of the Security option.',
      actionLabel: 'Set security to TLS/SSL',
      patch: { tls: true, startTLS: false },
    });
    expect(getAlertEmailTransportNotice({ port: 465, tls: true, startTLS: false })).toBeNull();
    expect(getAlertEmailTransportNotice({ port: 25, tls: false, startTLS: false })).toBeNull();
  });
});
