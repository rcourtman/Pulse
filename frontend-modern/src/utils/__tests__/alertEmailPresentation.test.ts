import { describe, expect, it } from 'vitest';
import {
  ALERT_EMAIL_FROM_INVALID_ERROR,
  ALERT_EMAIL_FROM_MULTIPLE_ERROR,
  ALERT_EMAIL_FROM_REQUIRED_ERROR,
  ALERT_EMAIL_MANUAL_CONFIGURATION_LABEL,
  ALERT_EMAIL_PASSWORD_REENTRY_ERROR,
  ALERT_EMAIL_PASSWORD_REQUIRED_ERROR,
  ALERT_EMAIL_PROVIDER_API_KEY_REQUIRED_ERROR,
  ALERT_EMAIL_PROVIDER_LABEL,
  ALERT_EMAIL_PROVIDER_LOAD_ERROR,
  ALERT_EMAIL_PROVIDER_RETRY_LABEL,
  ALERT_EMAIL_REAPPLY_DEFAULTS_LABEL,
  ALERT_EMAIL_RECIPIENTS_DELIMITER_ERROR,
  ALERT_EMAIL_RECIPIENTS_SPACE_ERROR,
  ALERT_EMAIL_RECIPIENTS_SPLIT_ACTION_LABEL,
  ALERT_EMAIL_REPLY_TO_PLACEHOLDER,
  ALERT_EMAIL_RETRY_POLICY_HELP,
  ALERT_EMAIL_SMTP_PORT_PLACEHOLDER,
  ALERT_EMAIL_SMTP_PORT_RANGE_ERROR,
  ALERT_EMAIL_SMTP_SERVER_PLACEHOLDER,
  ALERT_EMAIL_TEST_DISABLED_HINT,
  ALERT_EMAIL_TEST_VALIDATION_BLOCKED_HINT,
  ALERT_EMAIL_TESTING_LABEL,
  ALERT_EMAIL_USERNAME_REQUIRED_ERROR,
  emailConfigKeepsSavedSmtpServer,
  getAlertEmailAdvancedToggleLabel,
  getAlertEmailBlockingIssue,
  getAlertEmailFromIssue,
  getAlertEmailPasswordHint,
  getAlertEmailPasswordIssue,
  getAlertEmailPortIssue,
  getAlertEmailProviderOptionLabel,
  getAlertEmailRecipientsIssue,
  getAlertEmailRecipientsPlaceholder,
  getAlertEmailServerIssue,
  getAlertEmailSetupInstructionsToggleLabel,
  getAlertEmailTestButtonLabel,
  getAlertEmailTransportNotice,
  getAlertEmailUsernameIssue,
  getAlertEmailUsernamePlaceholder,
  parseAlertEmailRecipients,
  resolveAlertEmailProviderChangeUsername,
} from '@/utils/alertEmailPresentation';

describe('alertEmailPresentation', () => {
  it('preserves named mailboxes when adding more setup recipients', () => {
    const named = '"Doe, Jane" <jane@example.com>';
    const team = 'Night Shift <night@example.com>';
    const recipients = [named, team, 'a@local', 'b@local'];
    expect(parseAlertEmailRecipients(recipients.join(', '))).toEqual(recipients);
    expect(parseAlertEmailRecipients(`${named}; ${team}, a@local b@local`)).toEqual(recipients);
    expect(getAlertEmailRecipientsIssue(recipients)).toBeNull();
    expect(parseAlertEmailRecipients('  ')).toEqual([]);
    expect(getAlertEmailRecipientsIssue(parseAlertEmailRecipients('a@local, bad'))).not.toBeNull();
  });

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
    expect(ALERT_EMAIL_TEST_VALIDATION_BLOCKED_HINT).toBe(
      'Fix the highlighted email fields above to send a test.',
    );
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

  it('documents provider catalog retry wording', () => {
    expect(ALERT_EMAIL_PROVIDER_LOAD_ERROR).toContain('configure SMTP manually');
    expect(ALERT_EMAIL_PROVIDER_RETRY_LABEL).toBe('Retry');
  });

  it('validates From addresses including RFC 5322 display names and internal single-label domains', () => {
    expect(getAlertEmailFromIssue('')).toBeNull();
    expect(getAlertEmailFromIssue('   ', { required: false })).toBeNull();
    expect(getAlertEmailFromIssue('', { required: true })).toBe(ALERT_EMAIL_FROM_REQUIRED_ERROR);
    expect(getAlertEmailFromIssue('   ', { required: true })).toBe(ALERT_EMAIL_FROM_REQUIRED_ERROR);

    expect(getAlertEmailFromIssue('alerts@example.com', { required: true })).toBeNull();
    expect(getAlertEmailFromIssue('alerts@localhost', { required: true })).toBeNull();
    expect(
      getAlertEmailFromIssue('Pulse Alerts <alerts@example.com>', { required: true }),
    ).toBeNull();
    expect(
      getAlertEmailFromIssue('"Pulse, Ops" <alerts@example.com>', { required: true }),
    ).toBeNull();

    expect(getAlertEmailFromIssue('alerts')).toBe(ALERT_EMAIL_FROM_INVALID_ERROR);
    expect(getAlertEmailFromIssue('alerts@')).toBe(ALERT_EMAIL_FROM_INVALID_ERROR);
    expect(getAlertEmailFromIssue('@example.com')).toBe(ALERT_EMAIL_FROM_INVALID_ERROR);
    expect(getAlertEmailFromIssue('alerts@example..com')).toBe(ALERT_EMAIL_FROM_INVALID_ERROR);
    expect(getAlertEmailFromIssue('a@example.com, b@example.com')).toBe(
      ALERT_EMAIL_FROM_MULTIPLE_ERROR,
    );
    expect(getAlertEmailFromIssue('a@example.com b@example.com')).toBe(
      ALERT_EMAIL_FROM_MULTIPLE_ERROR,
    );
  });

  it('detects space-separated and malformed recipient lines', () => {
    expect(getAlertEmailRecipientsIssue(['ops@example.com oncall@example.com', ''])).toEqual({
      message: ALERT_EMAIL_RECIPIENTS_SPACE_ERROR,
      actionLabel: ALERT_EMAIL_RECIPIENTS_SPLIT_ACTION_LABEL,
      splitRecipients: ['ops@example.com', 'oncall@example.com', ''],
    });

    expect(getAlertEmailRecipientsIssue(['ops@example.com', 'not-an-email'])).toEqual({
      message:
        'Recipient line 2 ("not-an-email") is not a valid email address. Use address@example.com or Name <address@example.com>.',
    });

    expect(
      getAlertEmailRecipientsIssue(['ops@localhost', 'Pulse Ops <oncall@example.com>', '']),
    ).toBeNull();
  });

  it('mirrors backend saved SMTP password re-entry rules across host, port, and encryption changes', () => {
    const savedBase = {
      server: 'smtp.example.com',
      port: 587,
      tls: false,
      startTLS: true,
      password: '',
      hasPassword: true,
      savedServer: 'smtp.example.com',
      savedPort: 587,
      savedTls: false,
      savedStartTLS: true,
    };

    expect(emailConfigKeepsSavedSmtpServer(savedBase)).toBe(true);
    expect(getAlertEmailPasswordIssue(savedBase)).toBeNull();
    expect(getAlertEmailPasswordHint(savedBase)).toBe('Leave blank to keep the saved password.');
    expect(getAlertEmailPasswordHint({ ...savedBase, password: 'updated' })).toBeNull();
    expect(getAlertEmailPasswordHint({ ...savedBase, hasPassword: false })).toBeNull();
    expect(getAlertEmailPasswordHint({ ...savedBase, server: 'other.example.com' })).toBeNull();
    expect(getAlertEmailPasswordHint({ ...savedBase, port: 25 })).toBeNull();
    expect(getAlertEmailPasswordHint({ ...savedBase, startTLS: false })).toBeNull();

    // Case-insensitive host match and upgrading STARTTLS -> TLS keeps the saved password.
    expect(
      getAlertEmailPasswordIssue({
        ...savedBase,
        server: 'SMTP.EXAMPLE.COM ',
        tls: true,
        startTLS: false,
      }),
    ).toBeNull();

    // Changing host, changing port, or turning off encryption requires re-entry.
    expect(getAlertEmailPasswordIssue({ ...savedBase, server: 'smtp.other.example' })).toBe(
      ALERT_EMAIL_PASSWORD_REENTRY_ERROR,
    );
    expect(getAlertEmailPasswordIssue({ ...savedBase, port: 2525 })).toBe(
      'SMTP port changed. Enter the password again.',
    );
    expect(getAlertEmailPasswordIssue({ ...savedBase, tls: false, startTLS: false })).toBe(
      'Turn encryption back on to keep the saved password.',
    );
    expect(emailConfigKeepsSavedSmtpServer({ ...savedBase, port: 2525 })).toBe(false);
    expect(emailConfigKeepsSavedSmtpServer({ ...savedBase, startTLS: false })).toBe(false);

    // Re-entering a password or having no saved password clears the issue.
    expect(
      getAlertEmailPasswordIssue({
        ...savedBase,
        server: 'smtp.other.example',
        password: 'fresh-password',
      }),
    ).toBeNull();
    expect(
      getAlertEmailPasswordIssue({
        ...savedBase,
        server: 'smtp.other.example',
        hasPassword: false,
      }),
    ).toBeNull();

    // Blank server defers to serverIssue rather than duplicating a password error.
    expect(getAlertEmailPasswordIssue({ ...savedBase, server: '  ' })).toBeNull();
  });

  it('validates partial SMTP credentials and fixed-login provider usernames to match backend rules', () => {
    const base = {
      provider: '',
      server: 'smtp.example.com',
      port: 587,
      tls: false,
      startTLS: true,
      from: 'alerts@example.com',
      to: ['ops@example.com'],
      username: '',
      password: '',
      hasPassword: false,
    };

    // Unauthenticated relay (both blank) is valid.
    expect(getAlertEmailUsernameIssue(base, { required: true })).toBeNull();
    expect(getAlertEmailPasswordIssue(base, { required: true })).toBeNull();
    expect(getAlertEmailBlockingIssue(base)).toBeNull();

    // Username without password fails.
    expect(
      getAlertEmailPasswordIssue({ ...base, username: 'ops@example.com' }, { required: true }),
    ).toBe(ALERT_EMAIL_PASSWORD_REQUIRED_ERROR);
    expect(getAlertEmailBlockingIssue({ ...base, username: 'ops@example.com' })).toBe(
      ALERT_EMAIL_PASSWORD_REQUIRED_ERROR,
    );

    // Password without username fails for non-implicit providers.
    expect(getAlertEmailUsernameIssue({ ...base, password: 'secret' }, { required: true })).toBe(
      ALERT_EMAIL_USERNAME_REQUIRED_ERROR,
    );
    expect(getAlertEmailBlockingIssue({ ...base, password: 'secret' })).toBe(
      ALERT_EMAIL_USERNAME_REQUIRED_ERROR,
    );

    // Fixed-username providers require an API key and allow blank username when API key is set.
    for (const [provider, placeholder] of [
      ['SendGrid', 'apikey'],
      ['SparkPost', 'SMTP_Injection'],
      ['Resend', 'resend'],
    ] as const) {
      expect(getAlertEmailUsernamePlaceholder(provider)).toBe(placeholder);
      expect(resolveAlertEmailProviderChangeUsername(provider, '', 'custom')).toBe(placeholder);
      expect(resolveAlertEmailProviderChangeUsername('Gmail', provider, placeholder)).toBe('');
      expect(resolveAlertEmailProviderChangeUsername('', provider, placeholder)).toBe('');
      expect(getAlertEmailBlockingIssue({ ...base, provider })).toBe(
        ALERT_EMAIL_PROVIDER_API_KEY_REQUIRED_ERROR,
      );
      expect(getAlertEmailBlockingIssue({ ...base, provider, username: placeholder })).toBe(
        ALERT_EMAIL_PROVIDER_API_KEY_REQUIRED_ERROR,
      );
      expect(getAlertEmailBlockingIssue({ ...base, provider, password: 'api-key' })).toBeNull();
    }

    // Postmark derives username from API token/password on the backend, and still requires an API key.
    expect(getAlertEmailUsernamePlaceholder('Postmark')).toBe('API token (optional)');
    expect(getAlertEmailBlockingIssue({ ...base, provider: 'Postmark' })).toBe(
      ALERT_EMAIL_PROVIDER_API_KEY_REQUIRED_ERROR,
    );
    expect(
      getAlertEmailBlockingIssue({ ...base, provider: 'Postmark', password: 'pm-token' }),
    ).toBeNull();
    expect(
      getAlertEmailBlockingIssue({ ...base, provider: 'Postmark', username: 'pm-token' }),
    ).toBe(ALERT_EMAIL_PASSWORD_REQUIRED_ERROR);

    // Pasted URLs or control characters in SMTP username are rejected inline.
    expect(getAlertEmailUsernameIssue({ ...base, username: 'https://smtp.gmail.com' })).toBe(
      'Enter your SMTP username or login, not a URL.',
    );
    expect(getAlertEmailUsernameIssue({ ...base, username: 'ops@example.com\nsecret' })).toBe(
      'SMTP username cannot contain line breaks or control characters.',
    );
    expect(
      getAlertEmailBlockingIssue({ ...base, username: 'https://postmarkapp.com', password: 'tok' }),
    ).toBe('Enter your SMTP username or login, not a URL.');

    // Destination change requiring saved-password re-entry does not double-flag Username.
    const changedHost = {
      ...base,
      server: 'smtp.other.example',
      hasPassword: true,
      savedServer: 'smtp.example.com',
      savedPort: 587,
      savedTls: false,
      savedStartTLS: true,
    };
    expect(getAlertEmailUsernameIssue(changedHost, { required: true })).toBeNull();
    expect(getAlertEmailPasswordIssue(changedHost, { required: true })).toBe(
      ALERT_EMAIL_PASSWORD_REENTRY_ERROR,
    );
  });

  it('catches pasted emails, placeholders, paths/queries, and invalid ports in SMTP server and addresses', () => {
    expect(getAlertEmailServerIssue('alerts@gmail.com')).toEqual({
      message:
        'Enter the SMTP server hostname (for example, smtp.example.com), not an email address.',
    });
    expect(getAlertEmailServerIssue('mailto:alerts@example.com')).toEqual({
      message:
        'Enter the SMTP server hostname (for example, smtp.example.com), not an email address.',
    });
    expect(getAlertEmailServerIssue('{smtp_host}')).toEqual({
      message: 'Replace the placeholder {smtp_host} with your SMTP server hostname.',
    });
    expect(getAlertEmailServerIssue('<smtp-server>')).toEqual({
      message: 'Replace the placeholder <smtp-server> with your SMTP server hostname.',
    });
    expect(getAlertEmailServerIssue('smtp://{smtp_host}:587')).toEqual({
      message: 'Replace the placeholder {smtp_host} with your SMTP server hostname.',
    });
    expect(getAlertEmailServerIssue('smtp.example.com:587/relay')).toEqual({
      message: 'Enter only the SMTP hostname or IP address, without spaces or a path.',
      actionLabel: 'Use smtp.example.com (port 587)',
      patch: { server: 'smtp.example.com', port: 587 },
    });
    expect(getAlertEmailServerIssue('smtp.example.com?tls=1')).toEqual({
      message: 'Enter only the SMTP hostname or IP address, without a query or fragment.',
      actionLabel: 'Use smtp.example.com',
      patch: { server: 'smtp.example.com' },
    });
    expect(getAlertEmailServerIssue('smtp.example.com:')).toEqual({
      message: 'Enter the port in the SMTP port field, not in SMTP server.',
      actionLabel: 'Use smtp.example.com',
      patch: { server: 'smtp.example.com' },
    });
    expect(getAlertEmailServerIssue('smtp.example.com:abc')).toEqual({
      message: 'Enter the port in the SMTP port field, not in SMTP server.',
      actionLabel: 'Use smtp.example.com',
      patch: { server: 'smtp.example.com' },
    });
    expect(getAlertEmailServerIssue('[::1]:abc')).toEqual({
      message: 'Enter the port in the SMTP port field, not in SMTP server.',
      actionLabel: 'Use ::1',
      patch: { server: '::1' },
    });

    // Reject template placeholders and URL path/query characters in From and Recipients.
    expect(getAlertEmailFromIssue('alerts@example.com/ops')).toBe(ALERT_EMAIL_FROM_INVALID_ERROR);
    expect(getAlertEmailFromIssue('alerts@example.com?subject=hi')).toBe(
      ALERT_EMAIL_FROM_INVALID_ERROR,
    );
    expect(getAlertEmailFromIssue('{user}@example.com')).toBe(ALERT_EMAIL_FROM_INVALID_ERROR);
    expect(getAlertEmailFromIssue('alerts@{domain}')).toBe(ALERT_EMAIL_FROM_INVALID_ERROR);
    expect(getAlertEmailRecipientsIssue(['ops@example.com/path'])).toEqual({
      message:
        'Recipient line 1 ("ops@example.com/path") is not a valid email address. Use address@example.com or Name <address@example.com>.',
    });
  });
});
