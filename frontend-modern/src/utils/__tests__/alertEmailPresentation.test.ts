import { describe, expect, it } from 'vitest';
import {
  ALERT_EMAIL_MANUAL_CONFIGURATION_LABEL,
  ALERT_EMAIL_PASSWORD_HELP,
  ALERT_EMAIL_PASSWORD_PLACEHOLDER,
  ALERT_EMAIL_PROVIDER_LABEL,
  ALERT_EMAIL_PROVIDER_LOAD_ERROR,
  ALERT_EMAIL_PROVIDER_RETRY_LABEL,
  ALERT_EMAIL_REAPPLY_DEFAULTS_LABEL,
  ALERT_EMAIL_RECIPIENTS_DELIMITER_ERROR,
  ALERT_EMAIL_RECIPIENTS_SPLIT_ACTION_LABEL,
  ALERT_EMAIL_REPLY_TO_PLACEHOLDER,
  ALERT_EMAIL_RETRY_POLICY_HELP,
  ALERT_EMAIL_SMTP_PORT_PLACEHOLDER,
  ALERT_EMAIL_SMTP_PORT_RANGE_ERROR,
  ALERT_EMAIL_SMTP_SERVER_PLACEHOLDER,
  ALERT_EMAIL_TEST_DISABLED_HINT,
  ALERT_EMAIL_TESTING_LABEL,
  getAlertEmailAdvancedToggleLabel,
  getAlertEmailPortIssue,
  getAlertEmailProviderOptionLabel,
  getAlertEmailRecipientsIssue,
  getAlertEmailRecipientsPlaceholder,
  getAlertEmailServerIssue,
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
    expect(getAlertEmailTransportNotice({ port: 587, tls: false, startTLS: false })).toEqual({
      kind: 'port587-plain',
      tone: 'warning',
      message:
        'Port 587 normally requires STARTTLS. Sending without encryption often fails or exposes credentials.',
      actionLabel: 'Enable STARTTLS',
      patch: { tls: false, startTLS: true },
    });
    expect(getAlertEmailTransportNotice({ port: 25, tls: true, startTLS: false })).toEqual({
      kind: 'port25-tls',
      tone: 'warning',
      message:
        'Port 25 does not use implicit TLS/SSL and usually fails TLS handshake. Use None or STARTTLS instead.',
      actionLabel: 'Switch to None',
      patch: { tls: false, startTLS: false },
    });
  });

  it('detects SMTP server schemes, host:port suffixes, bracketed IPv6, and whitespace without flagging valid hosts', () => {
    expect(getAlertEmailServerIssue('')).toBeNull();
    expect(getAlertEmailServerIssue('   ', { required: false })).toBeNull();
    expect(getAlertEmailServerIssue('', { required: true })).toEqual({
      message:
        'Enter an SMTP server, or choose an email provider to fill it in. Without one, no alert email can be sent.',
    });
    expect(getAlertEmailServerIssue('  ', { required: true })).toEqual({
      message:
        'Enter an SMTP server, or choose an email provider to fill it in. Without one, no alert email can be sent.',
    });
    expect(getAlertEmailServerIssue('smtp.gmail.com', { required: true })).toBeNull();
    expect(getAlertEmailServerIssue('smtp.gmail.com')).toBeNull();
    expect(getAlertEmailServerIssue('192.168.1.25')).toBeNull();
    expect(getAlertEmailServerIssue('::1')).toBeNull();
    expect(getAlertEmailServerIssue('2001:db8::1')).toBeNull();

    expect(getAlertEmailServerIssue('smtp://smtp.gmail.com:587')).toEqual({
      message: 'Enter only the SMTP hostname or IP address, without a protocol or port.',
      actionLabel: 'Use smtp.gmail.com (port 587)',
      patch: { server: 'smtp.gmail.com', port: 587 },
    });
    expect(getAlertEmailServerIssue('smtps://mail.example.com:465/relay')).toEqual({
      message: 'Enter only the SMTP hostname or IP address, without a protocol or port.',
      actionLabel: 'Use mail.example.com (port 465)',
      patch: { server: 'mail.example.com', port: 465, tls: true, startTLS: false },
    });
    expect(getAlertEmailServerIssue('smtp.gmail.com:587')).toEqual({
      message: 'Enter the port in the SMTP port field, not in SMTP server.',
      actionLabel: 'Use smtp.gmail.com (port 587)',
      patch: { server: 'smtp.gmail.com', port: 587 },
    });
    expect(getAlertEmailServerIssue('[::1]:2525')).toEqual({
      message: 'Enter the port in the SMTP port field, not in SMTP server.',
      actionLabel: 'Use ::1 (port 2525)',
      patch: { server: '::1', port: 2525 },
    });
    expect(getAlertEmailServerIssue('[::1]')).toEqual({
      message: 'Enter IPv6 addresses without square brackets in SMTP server.',
      actionLabel: 'Use ::1',
      patch: { server: '::1' },
    });
    expect(getAlertEmailServerIssue('smtp.example.com 587')).toEqual({
      message: 'Enter only the SMTP hostname or IP address, without spaces or a path.',
    });
  });

  it('validates SMTP port bounds while allowing the empty editing state (0)', () => {
    expect(getAlertEmailPortIssue(0)).toBeNull();
    expect(getAlertEmailPortIssue(1)).toBeNull();
    expect(getAlertEmailPortIssue(587)).toBeNull();
    expect(getAlertEmailPortIssue(65535)).toBeNull();
    expect(getAlertEmailPortIssue(-25)).toBe(ALERT_EMAIL_SMTP_PORT_RANGE_ERROR);
    expect(getAlertEmailPortIssue(70000)).toBe(ALERT_EMAIL_SMTP_PORT_RANGE_ERROR);
  });

  it('detects comma- or semicolon-separated recipients while preserving quoted display names', () => {
    expect(getAlertEmailRecipientsIssue([])).toBeNull();
    expect(getAlertEmailRecipientsIssue(['ops@example.com', 'oncall@example.com'])).toBeNull();
    expect(getAlertEmailRecipientsIssue(['"Ops, Team" <ops@example.com>'])).toBeNull();
    expect(getAlertEmailRecipientsIssue(['"Ops; Team" <ops@example.com>'])).toBeNull();

    expect(
      getAlertEmailRecipientsIssue([
        'ops@example.com, oncall@example.com; pager@example.com',
        '"Ops, Team" <team@example.com>',
        '"Pager; Duty" <duty@example.com>',
      ]),
    ).toEqual({
      message: ALERT_EMAIL_RECIPIENTS_DELIMITER_ERROR,
      actionLabel: ALERT_EMAIL_RECIPIENTS_SPLIT_ACTION_LABEL,
      splitRecipients: [
        'ops@example.com',
        'oncall@example.com',
        'pager@example.com',
        '"Ops, Team" <team@example.com>',
        '"Pager; Duty" <duty@example.com>',
      ],
    });
  });

  it('documents saved SMTP password retention and provider catalog retry wording', () => {
    expect(ALERT_EMAIL_PASSWORD_HELP).toContain('Leave blank to keep a saved password');
    expect(ALERT_EMAIL_PASSWORD_HELP).toContain(
      'turning off encryption requires entering it again',
    );
    expect(ALERT_EMAIL_PROVIDER_LOAD_ERROR).toContain('configure SMTP manually');
    expect(ALERT_EMAIL_PROVIDER_RETRY_LABEL).toBe('Retry');
  });
});
