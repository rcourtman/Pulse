import { describe, expect, it } from 'vitest';
import { DEFAULT_LOCALE, setActiveLocale } from '@/i18n';
import {
  ALERT_DESTINATION_ALL_SEVERITIES_LABEL,
  beginAlertDestinationTest,
  createAlertDestinationTestErrorResult,
  createAlertDestinationTestSentResult,
  markAlertDestinationTestResultEdited,
  normalizeAlertDestinationTestFailureClass,
  ALERT_DESTINATION_CRITICAL_ONLY_LABEL,
  getAlertDestinationSeverityHelp,
  ALERT_DESTINATION_MINIMUM_SEVERITY_LABEL,
  compareDeliveryFailureClasses,
  getAlertDestinationsDeliveryConfirmCancelLabel,
  getAlertDestinationsDeliveryDismissConfirmLabel,
  getAlertDestinationsDeliveryPausedActionLabel,
  getAlertDestinationsDeliveryPausedDescription,
  getAlertDestinationsDeliveryPausedTitle,
  getAlertDestinationsDeliveryRetryConfirmLabel,
  ALERT_DESTINATIONS_CONFIG_LOAD_ERROR,
  ALERT_DESTINATIONS_PUSH_PANEL_DESCRIPTION,
  ALERT_DESTINATIONS_PUSH_PANEL_TITLE,
  ALERT_DESTINATIONS_PUSH_READY_MESSAGE,
  ALERT_DESTINATIONS_PUSH_MINIMUM_SEVERITY_HELP,
  ALERT_DESTINATIONS_PUSH_SETUP_LINK_LABEL,
  ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_HELP,
  ALERT_DESTINATIONS_APPRISE_API_KEY_REENTRY_ERROR,
  ALERT_DESTINATIONS_APPRISE_ENABLE_FOR_TEST_ERROR,
  ALERT_DESTINATIONS_APPRISE_MISSING_TARGETS_ERROR,
  ALERT_DESTINATIONS_APPRISE_MISSING_SERVER_URL_ERROR,
  ALERT_DESTINATIONS_APPRISE_OFF_MESSAGE,
  ALERT_DESTINATIONS_APPRISE_PANEL_TITLE,
  ALERT_DESTINATIONS_APPRISE_TARGETS_PLACEHOLDER,
  ALERT_DESTINATIONS_APPRISE_TEST_FAILURE,
  ALERT_DESTINATIONS_EMAIL_OFF_MESSAGE,
  ALERT_DESTINATIONS_EMAIL_PANEL_TITLE,
  ALERT_DESTINATIONS_EMAIL_TEST_FAILURE,
  ALERT_DESTINATIONS_RETRYING_LABEL,
  ALERT_DESTINATIONS_RETRY_LABEL,
  ALERT_DESTINATIONS_WEBHOOK_LOAD_ERROR,
  getAlertDeliveryLogDiagnosis,
  getAlertDeliveryLogFailureClassGuidance,
  getAlertDeliveryLogFailureClassLabel,
  getAlertDeliveryLogNextStep,
  getAlertDeliveryLogOutcomeLabel,
  getAlertDestinationsDeliveryLogDescription,
  getAlertDestinationsDeliveryLogEmpty,
  getAlertDestinationsDeliveryLogTitle,
  getAlertDestinationsDeliveryLogUnavailable,
  getAlertDestinationsDeliveryLogLoading,
  getAlertDestinationsHeldEventsLoading,
  getAlertDestinationsHeldEventsUnavailable,
  getAlertDestinationsAppriseApiKeyHeaderIssue,
  getAlertDestinationsAppriseApiKeyHint,
  getAlertDestinationsAppriseApiKeyIssue,
  getAlertDestinationsAppriseBlockingIssue,
  getAlertDestinationsAppriseConfigKeyIssue,
  getAlertDestinationsAppriseServerUrlIssue,
  getAlertDestinationsAppriseServerUrlNotice,
  getAlertDestinationsAppriseTargetsHelp,
  getAlertDestinationsAppriseTestLabel,
  getAlertDestinationsAppriseTestError,
  getAlertDestinationsAppriseTestFailure,
  getAlertDestinationsAppriseValidationError,
  isValidAppriseServerUrl,
  getAlertDestinationsConfigLoadError,
  getAlertDestinationsDeliveryHealthDescription,
  getAlertDestinationsDeliveryHealthSummary,
  getAlertDestinationsDeliveryHealthTitle,
  getAlertDestinationsDeliveryDismissConfirmation,
  getAlertDestinationsDeliveryDismissLabel,
  getAlertDestinationsDeliveryFailureBreakdown,
  getAlertDestinationsDeliveryQueueMetrics,
  getAlertDestinationsDeliveryRecoveryNote,
  getAlertDestinationsDeliveryRefreshLabel,
  getAlertDestinationsDeliveryRetryConfirmation,
  getAlertDestinationsDeliveryRetryLabel,
  getAlertDestinationsEmailTestFailure,
  getAlertDestinationSeverityLabel,
  getAlertDestinationsRetryLabel,
  getAlertDestinationsStatusLabel,
  getAlertDestinationsWebhookLoadError,
  isDeliveryFailureClassNotRetried,
} from '@/utils/alertDestinationsPresentation';

describe('alertDestinationsPresentation', () => {
  it('names the settings that failed to load and gives one next step', () => {
    expect(ALERT_DESTINATIONS_CONFIG_LOAD_ERROR).toBe('Unable to load notification settings.');
    expect(ALERT_DESTINATIONS_WEBHOOK_LOAD_ERROR).toBe('Unable to load webhook settings.');
    expect(getAlertDestinationsConfigLoadError()).toBe(ALERT_DESTINATIONS_CONFIG_LOAD_ERROR);
    expect(getAlertDestinationsWebhookLoadError()).toBe(ALERT_DESTINATIONS_WEBHOOK_LOAD_ERROR);
    expect(ALERT_DESTINATIONS_RETRY_LABEL).toBe('Retry');
    expect(ALERT_DESTINATIONS_RETRYING_LABEL).toBe('Retrying…');
    expect(getAlertDestinationsRetryLabel(false)).toBe('Retry');
    expect(getAlertDestinationsRetryLabel(true)).toBe('Retrying…');
  });

  it('returns canonical destinations panel and apprise vocabulary', () => {
    expect(ALERT_DESTINATIONS_EMAIL_PANEL_TITLE).toBe('Email notifications');
    expect(ALERT_DESTINATIONS_APPRISE_PANEL_TITLE).toBe('Apprise notifications');
    // A switched-off destination says what turning it on does, in one line.
    expect(ALERT_DESTINATIONS_EMAIL_OFF_MESSAGE).toBe('Send alerts through your SMTP server.');
    expect(ALERT_DESTINATIONS_APPRISE_OFF_MESSAGE).toBe(
      'Send grouped alerts through the local CLI or an Apprise server.',
    );
    expect(getAlertDestinationsStatusLabel(true)).toBe('Enabled');
    expect(getAlertDestinationsStatusLabel(false)).toBe('Disabled');
    expect(getAlertDestinationsAppriseTestLabel(false)).toBe('Send test');
    expect(getAlertDestinationsAppriseTestLabel(true)).toBe('Testing…');
    expect(getAlertDestinationsAppriseTargetsHelp('cli')).toBe(
      'Separate URLs with commas or new lines. For Telegram topics, add :topic to the chat ID.',
    );
    expect(getAlertDestinationsAppriseTargetsHelp('http')).toBe(
      'Leave blank to use the server’s targets.',
    );
    expect(ALERT_DESTINATIONS_APPRISE_TARGETS_PLACEHOLDER).toContain(
      'tgram://bot-token/-1001234567890:42',
    );
    expect(ALERT_DESTINATIONS_APPRISE_TARGETS_PLACEHOLDER).toContain('discord://token');
    expect(ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_HELP).toBe('Defaults to X-API-KEY.');
    expect(getAlertDestinationsAppriseTestError('disabled')).toBe(
      ALERT_DESTINATIONS_APPRISE_ENABLE_FOR_TEST_ERROR,
    );
    expect(getAlertDestinationsAppriseTestError('missingTargets')).toBe(
      ALERT_DESTINATIONS_APPRISE_MISSING_TARGETS_ERROR,
    );
    expect(getAlertDestinationsAppriseValidationError('missingServerUrl')).toBe(
      ALERT_DESTINATIONS_APPRISE_MISSING_SERVER_URL_ERROR,
    );
    expect(ALERT_DESTINATIONS_EMAIL_TEST_FAILURE).toBe('Unable to send the test email.');
    expect(getAlertDestinationsEmailTestFailure()).toBe('Unable to send the test email.');
    expect(ALERT_DESTINATIONS_APPRISE_TEST_FAILURE).toBe('Unable to send the test notification.');
    expect(getAlertDestinationsAppriseTestFailure()).toBe('Unable to send the test notification.');
  });

  it('uses one explicit severity policy vocabulary across destinations', () => {
    expect(ALERT_DESTINATION_MINIMUM_SEVERITY_LABEL).toBe('Minimum alert severity');
    expect(ALERT_DESTINATION_ALL_SEVERITIES_LABEL).toBe('All alerts');
    expect(ALERT_DESTINATION_CRITICAL_ONLY_LABEL).toBe('Critical alerts only');
    expect(getAlertDestinationSeverityLabel('all')).toBe('All alerts');
    expect(getAlertDestinationSeverityLabel('critical')).toBe('Critical alerts only');
    expect(getAlertDestinationSeverityLabel('warning-only')).toBe('Warning alerts only');
    for (const severity of ['all', 'warning', 'critical'] as const) {
      expect(getAlertDestinationSeverityHelp(severity)).toBe(
        'Recoveries use the same destinations as the original alert.',
      );
    }
    expect(getAlertDestinationSeverityHelp('warning-only')).toBe(
      'This excludes critical alerts. Recoveries use the same destinations as the original alert.',
    );
  });

  it('returns canonical mobile push destination copy', () => {
    expect(ALERT_DESTINATIONS_PUSH_PANEL_TITLE).toBe('Mobile push notifications');
    expect(ALERT_DESTINATIONS_PUSH_PANEL_DESCRIPTION).toBe(
      'Deliver alerts to your phone through the Pulse Mobile app.',
    );
    expect(ALERT_DESTINATIONS_PUSH_READY_MESSAGE).toContain('Pulse Mobile devices paired');
    expect(ALERT_DESTINATIONS_PUSH_READY_MESSAGE).toContain('Pulse Mobile settings');
    expect(ALERT_DESTINATIONS_PUSH_READY_MESSAGE).toContain('retired on 31 March 2027');
    expect(ALERT_DESTINATIONS_PUSH_MINIMUM_SEVERITY_HELP).toContain('Push copy stays private');
    expect(ALERT_DESTINATIONS_PUSH_MINIMUM_SEVERITY_HELP).toContain(
      'Open Pulse Mobile for current alert state',
    );
    expect(ALERT_DESTINATIONS_PUSH_SETUP_LINK_LABEL).toBe('Open Pulse Mobile settings');
  });

  it('names a storage problem once and gives the next step for this session', () => {
    const input = {
      status: 'unavailable' as const,
      storageUnsettled: true,
      failed: 0,
      deadLetter: 0,
      completedRetentionDays: 7,
      deadLetterRetentionDays: 30,
    };
    expect(getAlertDestinationsDeliveryHealthTitle(input)).toBe(
      'Pulse cannot save delivery records',
    );
    const paused = { ...input, occurrenceUnavailable: true, failed: 2 };
    expect(getAlertDestinationsDeliveryHealthTitle(paused)).toBe('Delivery paused');
    for (const describe of [
      getAlertDestinationsDeliveryHealthDescription,
      getAlertDestinationsDeliveryHealthSummary,
    ]) {
      expect(describe(input)).toBe('Check server disk space and write permissions, then refresh.');
      expect(describe(paused)).toBe(
        'Pulse cannot verify active alerts or save delivery records. Check server logs, disk space and write permissions, then refresh. 2 failed deliveries retained for 7 days.',
      );
      expect(describe({ ...paused, failed: 0, canManageQueue: false })).toContain(
        'Ask an administrator to check server logs, disk space and write permissions.',
      );
      expect(describe({ ...input, canManageQueue: false })).toBe(
        'Ask an administrator to check server disk space and write permissions.',
      );
    }
  });

  it('distinguishes retained terminal failures from recoverable retry attempts', () => {
    expect(getAlertDestinationsDeliveryHealthTitle({ status: 'degraded' })).toBe(
      'Notification delivery needs attention',
    );
    expect(getAlertDestinationsDeliveryHealthTitle({ status: 'unavailable' })).toBe(
      'Notification delivery status is unavailable',
    );
    expect(
      getAlertDestinationsDeliveryHealthDescription({
        status: 'degraded',
        failed: 1,
        deadLetter: 2,
        completedRetentionDays: 7,
        deadLetterRetentionDays: 30,
      }),
    ).toBe('3 deliveries failed. Retries stopped.');
    expect(
      getAlertDestinationsDeliveryHealthDescription({
        status: 'unavailable',
        failed: 0,
        deadLetter: 0,
        completedRetentionDays: 7,
        deadLetterRetentionDays: 30,
      }),
    ).toContain('could not verify the notification queue');
    const unsettled = getAlertDestinationsDeliveryHealthDescription({
      status: 'unavailable',
      storageUnsettled: true,
      failed: 1,
      deadLetter: 2,
      completedRetentionDays: 7,
      deadLetterRetentionDays: 30,
    });
    expect(unsettled).toContain('Check server disk space and write permissions, then refresh.');
    expect(unsettled).not.toContain('Pulse cannot save delivery records');
    expect(unsettled).toContain('1 failed delivery');
    expect(unsettled).toContain('2 failed deliveries');
    expect(unsettled).not.toContain('send a test before relying on delivery');
    for (const describe of [
      getAlertDestinationsDeliveryHealthDescription,
      getAlertDestinationsDeliveryHealthSummary,
    ]) {
      const mixed = describe({
        status: 'unavailable',
        configurationUnavailable: true,
        occurrenceUnavailable: true,
        storageUnsettled: true,
        failed: 1,
        deadLetter: 2,
        completedRetentionDays: 7,
        deadLetterRetentionDays: 30,
      });
      expect(mixed).toContain('Restore a configuration backup and restart Pulse');
      expect(mixed).toContain('Pulse cannot verify active alerts or save delivery records.');
      expect(mixed).toContain('Check server logs, disk space and write permissions');
      expect(mixed).toContain('2 failed deliveries');
    }
    expect(getAlertDestinationsDeliveryRefreshLabel()).toBe('Refresh delivery status');
    expect(getAlertDestinationsDeliveryRetryLabel()).toBe('Retry retained deliveries');
    expect(getAlertDestinationsDeliveryRetryConfirmLabel()).toBe('Confirm retry');
    expect(getAlertDestinationsDeliveryDismissLabel()).toBe('Dismiss retained failures');
    expect(getAlertDestinationsDeliveryDismissConfirmLabel()).toBe('Confirm dismiss');
    expect(getAlertDestinationsDeliveryConfirmCancelLabel()).toBe('Cancel');
    expect(getAlertDestinationsDeliveryRetryConfirmation(1)).toContain(
      'A destination that accepted an earlier attempt may receive a duplicate',
    );
    expect(getAlertDestinationsDeliveryDismissConfirmation(2)).toContain(
      'Delivery history remains available',
    );
  });

  it('names only the stopped deliveries in the dismissal confirmation', () => {
    for (const [count, question, pronoun] of [
      [1, 'Dismiss 1 failed delivery?', 'it'],
      [3, 'Dismiss all 3 failed deliveries?', 'them'],
    ] as const) {
      const effect = `${question} Pulse will not resend ${pronoun}.`;
      expect(getAlertDestinationsDeliveryDismissConfirmation(count)).toBe(
        `${effect} Delivery history remains available.`,
      );
      expect(getAlertDestinationsDeliveryDismissConfirmation(count, 1)).toBe(
        `${effect} Other retries will continue. Delivery history remains available.`,
      );
    }
  });

  it('separates deliveries that stopped from others still retrying on both pages', () => {
    for (const describe of [
      getAlertDestinationsDeliveryHealthDescription,
      getAlertDestinationsDeliveryHealthSummary,
    ]) {
      const health = {
        status: 'degraded' as const,
        failed: 0,
        deadLetter: 1,
        retrying: 1,
        completedRetentionDays: 7,
        deadLetterRetentionDays: 30,
      };
      expect(describe(health)).toContain(
        '1 delivery failed. Retries stopped. Retrying 1 other notification.',
      );
      expect(describe({ ...health, failed: 1, retrying: 2 })).toContain(
        '2 deliveries failed. Retries stopped. Retrying 2 other notifications.',
      );
      const pending = describe({
        ...health,
        deadLetter: 0,
      });
      expect(pending).toContain('1 delivery has failed repeatedly. Pulse is still trying.');
      expect(pending).not.toMatch(/retained|dismiss|send a test|authentication failure/i);
    }
  });

  it('keeps retained counts without offering unavailable actions to a viewer', () => {
    const viewer = {
      status: 'unavailable' as const,
      failed: 0,
      deadLetter: 1,
      completedRetentionDays: 7,
      deadLetterRetentionDays: 30,
      canManageQueue: false,
    };
    for (const describe of [
      getAlertDestinationsDeliveryHealthDescription,
      getAlertDestinationsDeliveryHealthSummary,
      getAlertDestinationsDeliveryRecoveryNote,
    ]) {
      const message = describe(viewer);
      expect(message).toContain('1 failed delivery retained for 30 days');
      expect(message).toContain('Ask an administrator');
      expect(message).not.toMatch(/you can retry|dismiss|send a test|test your fix/i);
    }
  });

  it('summarizes degraded delivery health without configuration guidance', () => {
    expect(
      getAlertDestinationsDeliveryHealthSummary({
        status: 'degraded',
        failed: 1,
        deadLetter: 2,
        completedRetentionDays: 7,
        deadLetterRetentionDays: 30,
      }),
    ).toBe('3 deliveries failed. Retries stopped.');

    expect(
      getAlertDestinationsDeliveryHealthSummary({
        status: 'degraded',
        failed: 1,
        deadLetter: 2,
        completedRetentionDays: 7,
        deadLetterRetentionDays: 30,
        canReviewDeliveryActivity: false,
      }),
    ).toBe(
      '3 deliveries failed. Retries stopped. Ask an administrator to check delivery activity.',
    );

    expect(
      getAlertDestinationsDeliveryHealthSummary({
        status: 'unavailable',
        failed: 0,
        deadLetter: 0,
        completedRetentionDays: 7,
        deadLetterRetentionDays: 30,
        canReviewDeliveryActivity: false,
      }),
    ).toBe(
      'Pulse could not verify the notification queue. Ask an administrator to check delivery activity.',
    );
  });

  it('orders all non-zero failure classes with per-class guidance and builds queue metrics', () => {
    expect(
      getAlertDestinationsDeliveryFailureBreakdown(
        {
          tls: 1,
          authentication: 3,
          connectivity: 1,
          rate_limited: 0,
        },
        true,
      ),
    ).toEqual([
      {
        failureClass: 'authentication',
        label: 'Authentication failure',
        count: 3,
        guidance: 'Check destination credentials, tokens, and account permissions.',
        notRetried: true,
      },
      {
        failureClass: 'connectivity',
        label: 'Connectivity failure',
        count: 1,
        guidance:
          'DNS, a firewall, a refused connection, or a timeout between Pulse and the destination. Test reachability from the Pulse server or container, not from your browser.',
        notRetried: false,
      },
      {
        failureClass: 'tls',
        label: 'TLS failure',
        count: 1,
        guidance:
          'Check certificate trust, expiry, and hostname, and that an https:// URL is not pointing at a plain HTTP server.',
        notRetried: true,
      },
    ]);
    expect(getAlertDestinationsDeliveryFailureBreakdown({ tls: 2 }, false)).toEqual([]);

    expect(
      getAlertDestinationsDeliveryQueueMetrics({
        failed: 1,
        deadLetter: 2,
        pending: 3,
        sending: 1,
        sent: 10,
      }),
    ).toEqual([
      { key: 'failed', label: 'Failed', count: 1, tone: 'danger' },
      { key: 'deadLetter', label: 'Retries stopped', count: 2, tone: 'danger' },
      { key: 'pending', label: 'Queued', count: 3, tone: 'warning' },
      { key: 'sending', label: 'Sending', count: 1, tone: 'info' },
      { key: 'sent', label: 'Sent', count: 10, tone: 'success' },
    ]);
    expect(
      getAlertDestinationsDeliveryQueueMetrics(
        { failed: 0, deadLetter: 2, pending: 4, sending: 1, sent: 9 },
        { terminalOnly: true },
      ),
    ).toEqual([{ key: 'deadLetter', label: 'Retries stopped', count: 2, tone: 'danger' }]);
  });
});

describe('alert destinations delivery log copy', () => {
  it('uses the recorded connection issue and ignores error text on older attempts', () => {
    const attempt = {
      notificationId: 'update',
      type: 'webhook',
      outcome: 'retry' as const,
      alertIds: ['cpu'],
      alertCount: 1,
      attempts: 1,
      success: false,
      failureClass: 'connectivity' as const,
      errorMessage: 'hostname lookup timed out',
      timestamp: '2026-08-20T12:00:00Z',
    };
    expect(getAlertDeliveryLogDiagnosis(attempt)).toEqual({
      label: 'Connectivity failure',
      step: getAlertDeliveryLogNextStep('connectivity', 'webhook'),
    });
    expect(getAlertDeliveryLogDiagnosis({ ...attempt, connectionIssue: 'refused' }).label).toBe(
      'Connection refused',
    );
    expect(
      getAlertDeliveryLogDiagnosis({
        ...attempt,
        type: 'apprise_resolved',
        connectionIssue: 'timeout',
      }).step,
    ).toContain('Apprise targets');
    expect(
      getAlertDeliveryLogDiagnosis({
        ...attempt,
        type: 'email',
        failureClass: 'unknown',
        followUp: 'sent',
      }).label,
    ).toBe('Possible duplicate');
    const lost = { ...attempt, connectionIssue: 'interrupted' as const };
    expect(getAlertDeliveryLogDiagnosis(lost).label).toBe('No complete reply');
    expect(getAlertDeliveryLogDiagnosis({ ...lost, followUp: 'sent' }).label).toBe(
      'Possible duplicate',
    );
    expect(getAlertDeliveryLogDiagnosis({ ...lost, followUp: 'cancelled' }).label).toBe(
      'No complete reply',
    );
  });

  it('labels every delivery outcome in plain language, not queue jargon', () => {
    expect(getAlertDeliveryLogOutcomeLabel('sent')).toBe('Sent');
    expect(getAlertDeliveryLogOutcomeLabel('retry')).toBe('Retrying');
    expect(getAlertDeliveryLogOutcomeLabel('failed')).toBe('Failed');
    // "Dead letter" is queue vocabulary; a user needs to know retries stopped.
    expect(getAlertDeliveryLogOutcomeLabel('dead_letter')).toBe('Failed, retries stopped');
    expect(getAlertDeliveryLogOutcomeLabel('cancelled')).toBe('Cancelled');
    expect(getAlertDeliveryLogOutcomeLabel('retry', 'sent')).toBe('Sent later');
    expect(getAlertDeliveryLogOutcomeLabel('dead_letter', 'requeued')).toBe('Retry queued');
  });

  it.each([
    ['authentication', 'webhook', 'permissions'],
    ['configuration', 'apprise', 'required fields'],
    ['connectivity', 'webhook', 'address and port'],
    ['connectivity', 'apprise', 'Apprise server or local command'],
    ['connectivity', 'apprise_resolved', 'timeout'],
    ['connectivity', 'apprise', 'look for the message before retrying'],
    ['tls', 'email', 'certificate'],
    ['rejected', 'email_resolved', 'recipient'],
    ['rejected', 'webhook', 'format'],
    ['rate_limited', 'webhook', 'Wait'],
    ['server_error', 'webhook', 'service is running'],
    ['server_error', 'apprise', 'Apprise service and its targets'],
    ['server_error', 'apprise_resolved', 'already have the message'],
    ['unknown', 'email', 'inbox'],
    ['other', 'webhook', 'destination'],
  ])('gives an immediate next step for %s on %s', (cause, type, token) => {
    expect(getAlertDeliveryLogNextStep(cause, type)).toContain(token);
  });

  it('labels known causes and leaves other deliveries unconfirmed', () => {
    expect(getAlertDeliveryLogFailureClassLabel('authentication')).toBe('Authentication failure');
    expect(getAlertDeliveryLogFailureClassLabel('rate_limited')).toBe('Rate limited');
    expect(getAlertDeliveryLogFailureClassLabel('server_error')).toBe('Destination server error');
    expect(getAlertDeliveryLogFailureClassLabel('made-up-class')).toBe('Delivery unconfirmed');
  });

  it('gives destination availability guidance for terminal server errors', () => {
    const [serverError] = getAlertDestinationsDeliveryFailureBreakdown({ server_error: 1 }, true);
    expect(serverError.label).toBe('Destination server error');
    expect(serverError.guidance).toContain(
      'Check the destination service status and server logs. Wait for service to resume before retrying.',
    );
    expect(serverError.guidance).not.toContain('Review the local notification audit details');
  });

  it('distinguishes an unconfirmed attempt from a refusal and a later success', () => {
    expect(getAlertDeliveryLogFailureClassLabel('unknown')).toBe('Delivery unconfirmed');
    expect(getAlertDeliveryLogFailureClassLabel('unknown', 'sent')).toBe('Possible duplicate');
    expect(getAlertDeliveryLogFailureClassLabel('rejected', 'sent')).toBe(
      'Rejected by destination',
    );
    for (const type of ['email', 'email_resolved']) {
      expect(getAlertDeliveryLogNextStep('unknown', type)).toBe('Check the inbox before retrying.');
    }
  });

  it('points people to the details of an unconfirmed send', () => {
    const [unknown] = getAlertDestinationsDeliveryFailureBreakdown({ unknown: 4 }, true);
    expect(unknown.label).toBe('Delivery unconfirmed');
    expect(unknown.failureClass).toBe('unknown');
    expect(unknown.guidance).toBe(
      'Open Technical details in Recent delivery activity. A message can arrive without confirmation. For email, check the inbox before retrying.',
    );
    // The card renders on the Notifications tab directly above the log, and
    // no separate "audit details" view exists for the guidance to name.
    expect(unknown.guidance).not.toContain('audit details');
    const [unrecognised] = getAlertDestinationsDeliveryFailureBreakdown({ 'made-up': 1 }, true);
    expect(unrecognised.guidance).toBe(unknown.guidance);
  });

  it('names the private receiver allowlist for configuration failures', () => {
    const [configuration] = getAlertDestinationsDeliveryFailureBreakdown(
      { configuration: 2 },
      true,
    );
    // Blocked private webhook and Apprise addresses classify as configuration.
    expect(configuration.guidance).toContain(
      'Allowed Private IP Ranges for Webhooks in Settings → System → Network',
    );
  });

  it('matches the published per-cause guidance and retry behaviour', () => {
    const breakdown = getAlertDestinationsDeliveryFailureBreakdown(
      {
        authentication: 1,
        rate_limited: 1,
        connectivity: 1,
        tls: 1,
        configuration: 1,
        rejected: 1,
        server_error: 1,
        unknown: 1,
      },
      true,
    );
    const guidance = Object.fromEntries(
      breakdown.map((item) => [item.failureClass, item.guidance]),
    );
    const notRetried = Object.fromEntries(
      breakdown.map((item) => [item.failureClass, item.notRetried]),
    );
    // Pulse retries connectivity, rate limited, server error and unclassified
    // failures itself; the other four stop retrying when recognised.
    // The card states that once beside the list, so no hint repeats it.
    for (const failureClass of ['authentication', 'configuration', 'rejected', 'tls']) {
      expect(notRetried[failureClass]).toBe(true);
    }
    for (const failureClass of ['rate_limited', 'connectivity', 'server_error', 'unknown']) {
      expect(notRetried[failureClass]).toBe(false);
    }
    for (const hint of Object.values(guidance)) {
      expect(hint).not.toContain('retrying without a fix');
    }
    // A cause the frontend does not know yet is retried by the backend.
    expect(
      getAlertDestinationsDeliveryFailureBreakdown({ future_cause: 1 }, true)[0].notRetried,
    ).toBe(false);
    expect(guidance.rejected).toContain('HTTP 400 or 404');
    expect(guidance.rejected).toContain('URL path, recipient, and any custom payload template');
    expect(guidance.connectivity).toContain(
      'from the Pulse server or container, not from your browser',
    );
    expect(guidance.tls).toContain('https:// URL is not pointing at a plain HTTP server');
    expect(guidance.rate_limited).toContain('Repeated tests and retries make this worse');
    expect(guidance.unknown).toContain('check the inbox before retrying');
  });

  it('does not promise that editing a destination repairs retained deliveries', () => {
    // Queued deliveries replay their snapshotted destination config, so the
    // note must steer users to a test rather than an immediate retry.
    for (const retrying of [0, 1]) {
      const note = getAlertDestinationsDeliveryRecoveryNote({
        retrying,
        failed: 1,
        deadLetter: 2,
        completedRetentionDays: 4,
        deadLetterRetentionDays: 14,
      });
      expect(note).toContain('1 failed delivery retained for 4 days');
      expect(note).toContain('2 failed deliveries retained for 14 days');
      expect(note).toContain(
        retrying ? 'leaves other retries running' : 'clear the warning and keep the history',
      );
      expect(note).toContain('Retrying uses the original settings');
      expect(note).toContain('Test your fix first');
      expect(note).not.toContain('After correcting the destination');
      expect(note).not.toContain('safely redacted');
      expect(note).not.toContain('in Notifications');
    }
  });

  it('explains the retention window and why a retry can deliver a second copy', () => {
    expect(getAlertDestinationsDeliveryLogTitle()).toBe('Recent delivery activity');
    const description = getAlertDestinationsDeliveryLogDescription(7, 30);
    expect(description).toContain('completed attempts for 7 days');
    expect(description).toContain('stopped retries for 30 days');
    expect(description).toContain('A retry after a lost reply can send a second copy.');
    expect(description).not.toContain('Test messages');
    expect(getAlertDestinationsDeliveryLogEmpty()).toContain('No alert deliveries were attempted');
    // An unreadable log must never present itself as an empty one.
    expect(getAlertDestinationsDeliveryLogUnavailable()).toContain(
      'could not read the delivery log',
    );
  });

  it('distinguishes pending and unavailable activity sources without implying delivery failure', () => {
    expect(getAlertDestinationsDeliveryLogLoading()).toBe('Loading delivery attempts...');
    expect(getAlertDestinationsHeldEventsLoading()).toBe(
      'Loading held and deferred notifications...',
    );
    expect(getAlertDestinationsHeldEventsUnavailable()).toBe(
      'Pulse could not read held or deferred notifications. Refresh to try again.',
    );
    expect(getAlertDestinationsDeliveryLogUnavailable()).toBe(
      'Pulse could not read the delivery log. Refresh to check delivery attempts.',
    );
    for (const message of [
      getAlertDestinationsDeliveryLogLoading(),
      getAlertDestinationsHeldEventsLoading(),
      getAlertDestinationsHeldEventsUnavailable(),
      getAlertDestinationsDeliveryLogUnavailable(),
    ]) {
      expect(message).not.toContain('No alert deliveries');
      expect(message).not.toContain('not delivered');
    }
  });

  it('does not send people to their inbox for a failed recipient command', () => {
    const attempt = {
      failureClass: 'connectivity' as const,
      connectionIssue: 'interrupted' as const,
      emailRefusal: 'recipient' as const,
    };
    for (const type of ['email', 'email_resolved']) {
      expect(getAlertDeliveryLogDiagnosis({ type, ...attempt })).toEqual({
        label: 'Recipient refused',
        step: 'Connection lost before delivery. Check the recipient list.',
      });
    }
    for (const entry of [
      { type: 'email', ...attempt, emailRefusal: undefined },
      { type: 'webhook', ...attempt },
    ]) {
      expect(getAlertDeliveryLogDiagnosis(entry).step).toContain('Check for the message');
    }
  });

  it('uses only a structured refusal from the submitted email test', () => {
    const error = {
      failureClass: 'rejected',
      message: 'MAIL FROM failed',
      emailRefusal: 'recipient',
    };
    const test = beginAlertDestinationTest('email');
    test.edit();
    expect(test.failed(error, 'Failed')).toMatchObject({
      emailRefusal: 'recipient',
      staleAfterEdit: true,
    });
    const partial = test.failed({ ...error, code: 'some_recipients_refused' }, 'Failed');
    expect(partial?.someRecipientsRefused).toBe(true);
    expect(partial?.emailRefusal).toBeUndefined();
    const hook = beginAlertDestinationTest('webhook');
    expect(hook.failed(error, 'Failed')?.emailRefusal).toBeUndefined();
    expect(
      getAlertDeliveryLogDiagnosis({
        type: 'webhook',
        failureClass: 'rejected',
        emailRefusal: 'recipient',
      }).step,
    ).toContain('URL');
  });

  it('ignores recipient claims in the response text', () => {
    const test = beginAlertDestinationTest('email');
    const error = {
      message: 'Other recipients were sent the message.',
      failureClass: 'rejected',
    };
    expect(test.failed(error, 'Failed')?.someRecipientsRefused).toBeUndefined();
    const partial = { ...error, code: 'some_recipients_refused' };
    test.edit();
    expect(test.failed(partial, 'Failed')).toMatchObject({
      someRecipientsRefused: true,
      staleAfterEdit: true,
    });
    expect(
      test.failed({ ...partial, failureClass: 'unknown' }, 'Failed')?.someRecipientsRefused,
    ).toBeUndefined();
    const hook = beginAlertDestinationTest('webhook');
    expect(hook.failed(partial, 'Failed')?.someRecipientsRefused).toBeUndefined();
  });

  it('keeps a recorded connection issue with the original test after an edit', () => {
    const test = beginAlertDestinationTest('email');
    const error = {
      message: 'The request failed.',
      failureClass: 'connectivity',
      connectionIssue: 'refused',
    };
    test.edit();
    expect(test.failed(error, 'Failed')).toMatchObject({
      status: 'error',
      staleAfterEdit: true,
      connectionIssue: 'refused',
    });
    expect(
      test.failed({ ...error, connectionIssue: 2 }, 'Failed')?.connectionIssue,
    ).toBeUndefined();
    expect(
      test.failed({ ...error, failureClass: 'rejected' }, 'Failed')?.connectionIssue,
    ).toBeUndefined();
  });

  it('applies a confirmed change during a test and preserves a pause reported during loading', () => {
    let enabled: boolean | null = null;
    const loading = beginAlertDestinationTest('webhook', () => enabled);
    enabled = true;
    expect(loading.sent(true)).toEqual({ status: 'paused' });

    const beforePause = beginAlertDestinationTest('email', () => enabled);
    enabled = false;
    expect(beforePause.sent()).toEqual({ status: 'paused' });

    const beforeResume = beginAlertDestinationTest('email', () => enabled);
    enabled = true;
    expect(beforeResume.sent(true)).toEqual({ status: 'success', message: 'Check your inbox.' });
  });

  it('only adds a next step to a successful test when there is one', () => {
    expect(createAlertDestinationTestSentResult('email', false)).toEqual({
      status: 'success',
      message: 'Check your inbox.',
    });
    expect(createAlertDestinationTestSentResult('webhook')).toEqual({ status: 'success' });
    expect(createAlertDestinationTestSentResult('apprise', false)).toEqual({ status: 'success' });
  });

  it.each(['email', 'apprise', 'webhook'] as const)(
    'warns that live alerts are off after a successful %s test while paused',
    (type) => {
      expect(createAlertDestinationTestSentResult(type, true)).toEqual({
        status: 'paused',
      });
    },
  );
});

describe('alert destinations delivery paused copy', () => {
  it('names the consequence and the test-send caveat for every paused reason', () => {
    expect(getAlertDestinationsDeliveryPausedTitle()).toBe('Notifications are paused');
    expect(getAlertDestinationsDeliveryPausedActionLabel()).toBe('Turn on delivery');

    for (const reason of ['detection_off', 'not_activated', 'snoozed'] as const) {
      const description = getAlertDestinationsDeliveryPausedDescription(reason);
      // The whole point of the card: say that nothing reaches the destinations,
      // and that a passing test is not evidence delivery works.
      expect(description).toContain('Only test messages go out.');
      expect(description).not.toContain('Notification delivery is turned off.');
    }

    expect(getAlertDestinationsDeliveryPausedDescription('detection_off')).toContain(
      'Alert detection is off.',
    );
    // With alerts off nothing new is detected, so no surface may claim it is.
    expect(getAlertDestinationsDeliveryPausedDescription('detection_off')).not.toContain(
      'still detecting',
    );
    expect(getAlertDestinationsDeliveryPausedDescription('detection_off', 'overview')).toBe(
      'Alert detection is off.',
    );
    // Pending delivery covers a fresh install and a deliberate switch-off, so
    // the cause claims only that delivery is off, never that it was never on.
    expect(getAlertDestinationsDeliveryPausedDescription('not_activated', 'overview')).toBe(
      'Pulse still detects alerts.',
    );
    expect(getAlertDestinationsDeliveryPausedDescription('snoozed', 'overview')).toBe(
      'Delivery is snoozed. Pulse still detects alerts.',
    );
    expect(getAlertDestinationsDeliveryPausedDescription('detection_off', 'overview', false)).toBe(
      'Alert detection is off. Ask an administrator to turn on delivery.',
    );
    expect(getAlertDestinationsDeliveryPausedDescription('snoozed')).toContain('snoozed');
    expect(getAlertDestinationsDeliveryPausedDescription('not_activated')).toBe(
      'Pulse still detects alerts. Only test messages go out.',
    );
    for (const locale of ['de', 'es'] as const) {
      setActiveLocale(locale);
      expect(getAlertDestinationsDeliveryPausedDescription('not_activated')).not.toMatch(
        /noch nicht|aún no/,
      );
    }
    setActiveLocale(DEFAULT_LOCALE);
  });

  it('classifies non-retryable failure causes, orders causes consistently, and adapts retry confirmation copy', () => {
    for (const nonRetryable of ['authentication', 'configuration', 'rejected', 'tls']) {
      expect(isDeliveryFailureClassNotRetried(nonRetryable)).toBe(true);
    }
    for (const retryable of [
      'connectivity',
      'rate_limited',
      'server_error',
      'unknown',
      undefined,
    ]) {
      expect(isDeliveryFailureClassNotRetried(retryable)).toBe(false);
    }

    const sorted = [
      ['unknown', 2] as const,
      ['rate_limited', 4] as const,
      ['authentication', 2] as const,
      ['connectivity', 2] as const,
    ].sort(([lk, lc], [rk, rc]) => compareDeliveryFailureClasses(lk, lc, rk, rc));
    expect(sorted.map(([k]) => k)).toEqual([
      'rate_limited',
      'authentication',
      'connectivity',
      'unknown',
    ]);

    expect(getAlertDestinationsDeliveryRetryConfirmation(2, { hasNotRetried: true })).toContain(
      'fix the cause at the destination first',
    );
    expect(getAlertDestinationsDeliveryRetryConfirmation(2, { hasRateLimited: true })).toContain(
      'Wait for any rate limits to clear',
    );
    expect(
      getAlertDestinationsDeliveryRetryConfirmation(2, {
        hasNotRetried: false,
        hasRateLimited: false,
      }),
    ).toBe(getAlertDestinationsDeliveryRetryConfirmation(2));
  });

  it('validates Apprise HTTP server URLs, offers quick-fixes, and warns on /notify or IP HTTPS', () => {
    expect(getAlertDestinationsAppriseServerUrlIssue('  ', { required: true })).toEqual({
      message: 'Enter an Apprise server URL to send HTTP notifications.',
    });
    expect(getAlertDestinationsAppriseServerUrlIssue('  ')).toBeNull();

    expect(getAlertDestinationsAppriseServerUrlIssue('apprise.internal:8000')).toEqual({
      message: 'Apprise server URL must start with http:// or https://.',
      actionLabel: 'Add https://',
      suggestedUrl: 'https://apprise.internal:8000',
    });
    expect(getAlertDestinationsAppriseServerUrlIssue('ftp://apprise.internal:8000')).toEqual({
      message: 'Apprise server URL must start with http:// or https://.',
    });
    expect(
      getAlertDestinationsAppriseServerUrlIssue('https://apprise.internal:8000 /notify')?.message,
    ).toContain('cannot contain spaces or control characters');
    expect(
      getAlertDestinationsAppriseServerUrlIssue('https://user:pass@apprise.internal:8000')?.message,
    ).toContain('Remove credentials (user:pass@)');
    expect(
      getAlertDestinationsAppriseServerUrlIssue('https://apprise.internal:8000?tag=prod'),
    ).toEqual({
      message: 'Apprise server URL cannot include a query string.',
      actionLabel: 'Remove query',
      suggestedUrl: 'https://apprise.internal:8000',
    });
    expect(
      getAlertDestinationsAppriseServerUrlIssue('https://apprise.internal:8000#section'),
    ).toEqual({
      message: 'Apprise server URL cannot include a #fragment.',
      actionLabel: 'Remove fragment',
      suggestedUrl: 'https://apprise.internal:8000',
    });
    expect(
      getAlertDestinationsAppriseServerUrlIssue('https://apprise.internal:8000?tag=prod#section'),
    ).toEqual({
      message: 'Apprise server URL cannot include a query string or #fragment.',
      actionLabel: 'Remove query & fragment',
      suggestedUrl: 'https://apprise.internal:8000',
    });
    expect(getAlertDestinationsAppriseServerUrlIssue('http://0.0.0.0:8000')?.message).toContain(
      'unspecified addresses',
    );
    expect(getAlertDestinationsAppriseServerUrlIssue('http://169.254.169.254')?.message).toContain(
      'link-local addresses',
    );
    expect(
      getAlertDestinationsAppriseServerUrlIssue('http://metadata.google.internal')?.message,
    ).toContain('cloud metadata endpoints');
    expect(isValidAppriseServerUrl('https://apprise.internal:8000')).toBe(true);
    expect(isValidAppriseServerUrl('https://apprise.internal:8000?foo=bar')).toBe(false);
    expect(isValidAppriseServerUrl('https://')).toBe(false);

    expect(
      getAlertDestinationsAppriseServerUrlNotice('https://apprise.internal:8000/notify', false),
    ).toEqual({
      message:
        'Use the base Apprise server URL without /notify. Pulse appends /notify (or /notify/<config key>) automatically.',
      actionLabel: 'Use base URL',
      suggestedUrl: 'https://apprise.internal:8000',
    });
    expect(
      getAlertDestinationsAppriseServerUrlNotice('https://apprise.internal:8000/notify/ops', false),
    ).toEqual({
      message:
        'Pulse appends /notify/<config key> automatically. Use only the base Apprise server URL here and set Config key below.',
      actionLabel: 'Move key to Config key',
      suggestedUrl: 'https://apprise.internal:8000',
      suggestedConfigKey: 'ops',
    });
    expect(
      getAlertDestinationsAppriseServerUrlNotice('https://10.0.0.50:8000', false)?.message,
    ).toContain('Using https:// with an IP address will fail TLS verification');
    expect(getAlertDestinationsAppriseServerUrlNotice('https://10.0.0.50:8000', true)).toBeNull();
  });

  it('validates Apprise config keys, API key header names, control characters, and unified blocking checks', () => {
    expect(getAlertDestinationsAppriseConfigKeyIssue('')).toBeNull();
    expect(getAlertDestinationsAppriseConfigKeyIssue('prod-alerts_1')).toBeNull();
    expect(getAlertDestinationsAppriseConfigKeyIssue('/notify/ops')).toEqual({
      message: 'Enter only the config key without /notify/.',
      actionLabel: 'Use "ops"',
      suggestedValue: 'ops',
    });
    expect(getAlertDestinationsAppriseConfigKeyIssue('notify/homelab/')).toEqual({
      message: 'Enter only the config key without /notify/.',
      actionLabel: 'Use "homelab"',
      suggestedValue: 'homelab',
    });
    expect(getAlertDestinationsAppriseConfigKeyIssue('ops/prod')?.message).toContain(
      'cannot contain /, ?, or #',
    );
    expect(getAlertDestinationsAppriseConfigKeyIssue('my key')?.message).toContain(
      'cannot contain spaces or control characters',
    );

    expect(getAlertDestinationsAppriseApiKeyHeaderIssue('')).toBeNull();
    expect(getAlertDestinationsAppriseApiKeyHeaderIssue('X-API-KEY')).toBeNull();
    expect(getAlertDestinationsAppriseApiKeyHeaderIssue('X-API-KEY: secret')).toBe(
      'Enter only the header name, without a colon or value.',
    );
    expect(getAlertDestinationsAppriseApiKeyHeaderIssue('X API KEY')).toBe(
      'API key header name must use standard HTTP header characters without spaces.',
    );

    expect(
      getAlertDestinationsAppriseApiKeyIssue({
        enabled: true,
        mode: 'http',
        serverUrl: 'https://apprise.internal:8000',
        apiKey: 'secret\nline',
        hasApiKey: false,
        skipTlsVerify: false,
      }),
    ).toBe('Apprise API key cannot contain control characters or line breaks.');

    expect(
      getAlertDestinationsAppriseBlockingIssue({
        enabled: true,
        mode: 'http',
        targets: [],
        serverUrl: 'https://apprise.internal:8000',
        configKey: 'ops',
        apiKey: '',
        apiKeyHeader: 'X API KEY',
        hasApiKey: false,
        skipTlsVerify: false,
      }),
    ).toBe('API key header name must use standard HTTP header characters without spaces.');
  });

  it('requires re-entering a saved Apprise API key when server origin or TLS verification weakens', () => {
    const base = {
      enabled: true,
      mode: 'http' as const,
      serverUrl: 'https://apprise.internal:8000',
      apiKey: '',
      hasApiKey: true,
      skipTlsVerify: false,
      savedServerUrl: 'https://apprise.internal:8000',
      savedSkipTlsVerify: false,
    };
    expect(getAlertDestinationsAppriseApiKeyIssue(base)).toBeNull();
    const hint = 'Leave blank to keep the saved API key.';
    expect(getAlertDestinationsAppriseApiKeyHint(base)).toBe(hint);
    expect(getAlertDestinationsAppriseApiKeyHint({ ...base, enabled: false })).toBe(hint);
    const changed = { ...base, enabled: false, serverUrl: 'https://other.example.com' };
    expect(getAlertDestinationsAppriseApiKeyIssue(changed)).toBeNull();
    expect(getAlertDestinationsAppriseApiKeyHint(changed)).toBeNull();
    for (const patch of [
      { mode: 'cli' as const },
      { serverUrl: '' },
      { serverUrl: 'apprise.internal:8000' },
      { apiKey: 'new' },
      { apiKey: '\n' },
      { hasApiKey: false },
      { skipTlsVerify: true },
    ]) {
      expect(getAlertDestinationsAppriseApiKeyHint({ ...base, ...patch })).toBeNull();
    }
    // Same origin path change keeps the saved API key.
    expect(
      getAlertDestinationsAppriseApiKeyIssue({
        ...base,
        serverUrl: 'https://apprise.internal:8000/apprise',
      }),
    ).toBeNull();
    // Host/port/scheme change requires re-entering the API key.
    expect(
      getAlertDestinationsAppriseApiKeyIssue({
        ...base,
        serverUrl: 'https://apprise-other.internal:8000',
      }),
    ).toBe(ALERT_DESTINATIONS_APPRISE_API_KEY_REENTRY_ERROR);
    // Turning on Allow self-signed certificates requires re-entering the API key.
    expect(
      getAlertDestinationsAppriseApiKeyIssue({
        ...base,
        skipTlsVerify: true,
      }),
    ).toBe('Turn off “Allow self-signed certificates” to keep the saved API key.');
    expect(
      getAlertDestinationsAppriseApiKeyIssue({
        ...base,
        serverUrl: 'https://apprise-other.internal:8000',
        skipTlsVerify: true,
      }),
    ).toBe(ALERT_DESTINATIONS_APPRISE_API_KEY_REENTRY_ERROR);
    // Entering a replacement key clears the error.
    expect(
      getAlertDestinationsAppriseApiKeyIssue({
        ...base,
        serverUrl: 'https://apprise-other.internal:8000',
        apiKey: 'new-secret-key',
      }),
    ).toBeNull();
  });

  it('mentions cross-origin redirects in configuration failure guidance', () => {
    const [configuration] = getAlertDestinationsDeliveryFailureBreakdown(
      { configuration: 2 },
      true,
    );
    expect(configuration.guidance).toContain('redirects http:// to https://');
  });

  it('returns plain-language guidance for each delivery failure class and falls back for unknown classes', () => {
    expect(getAlertDeliveryLogFailureClassGuidance('rejected')).toContain('HTTP 400 or 404');
    expect(getAlertDeliveryLogFailureClassGuidance('connectivity')).toContain(
      'from the Pulse server or container',
    );
    expect(getAlertDeliveryLogFailureClassGuidance('future_unknown_class')).toBe(
      getAlertDeliveryLogFailureClassGuidance('unknown'),
    );
  });

  it('accepts only authoritative server failure classes and never infers classes from error text', () => {
    for (const valid of [
      'authentication',
      'rate_limited',
      'connectivity',
      'tls',
      'configuration',
      'rejected',
      'server_error',
    ] as const) {
      expect(normalizeAlertDestinationTestFailureClass(valid)).toBe(valid);
    }

    expect(normalizeAlertDestinationTestFailureClass('unknown')).toBeNull();
    expect(normalizeAlertDestinationTestFailureClass('')).toBeNull();
    expect(normalizeAlertDestinationTestFailureClass('made_up_class')).toBeNull();
    expect(normalizeAlertDestinationTestFailureClass(undefined)).toBeNull();

    // Error prose mentioning TLS/StartTLS, HTTP 401, or SMTP 450 must NOT be guessed in the browser.
    expect(
      createAlertDestinationTestErrorResult(
        'The server closed the connection unexpectedly: check if TLS/StartTLS settings are correct',
        'read smtp response: EOF',
      ).failureClass,
    ).toBeNull();
    expect(
      createAlertDestinationTestErrorResult(
        'The server closed the connection unexpectedly: check if TLS/StartTLS settings are correct',
        'read smtp response: EOF',
        'connectivity',
      ).failureClass,
    ).toBe('connectivity');
    expect(
      createAlertDestinationTestErrorResult('450 mailbox unavailable', undefined, 'server_error')
        .failureClass,
    ).toBe('server_error');
    expect(
      createAlertDestinationTestErrorResult(
        'Webhook returned HTTP 423: Locked',
        undefined,
        'server_error',
      ).failureClass,
    ).toBe('server_error');
    expect(
      createAlertDestinationTestErrorResult(
        '502 command not implemented',
        undefined,
        'configuration',
      ).failureClass,
    ).toBe('configuration');
    expect(
      createAlertDestinationTestErrorResult(
        'Authentication failed: check username and password',
        '535 5.7.8 bad credentials',
        'unknown',
      ).failureClass,
    ).toBeNull();
  });

  it('creates error test results with deduplicated details and invalidates edited results honestly', () => {
    const duplicate = createAlertDestinationTestErrorResult('HTTP 400', 'HTTP 400', 'rejected');
    expect(duplicate.detail).toBeUndefined();
    expect(duplicate.failureClass).toBe('rejected');

    const withDetail = createAlertDestinationTestErrorResult(
      'Authentication failed: check username and password',
      '535 5.7.8 bad credentials',
      'authentication',
    );
    expect(withDetail.detail).toBe('535 5.7.8 bad credentials');
    expect(withDetail.failureClass).toBe('authentication');

    expect(
      markAlertDestinationTestResultEdited({ status: 'success', message: 'Test sent.' }),
    ).toBeNull();
    expect(
      markAlertDestinationTestResultEdited({ status: 'paused', message: 'Delivery paused.' }),
    ).toBeNull();
    const staleError = markAlertDestinationTestResultEdited(withDetail);
    expect(staleError).toEqual({ ...withDetail, staleAfterEdit: true });
    expect(markAlertDestinationTestResultEdited(staleError)).toBe(staleError);
  });
});
