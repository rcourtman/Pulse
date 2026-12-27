import { describe, expect, it } from 'vitest';
import { DEFAULT_LOCALE, setActiveLocale } from '@/i18n';
import {
  ALERT_DESTINATION_ALL_SEVERITIES_LABEL,
  createAlertDestinationTestErrorResult,
  markAlertDestinationTestResultEdited,
  normalizeAlertDestinationTestFailureClass,
  ALERT_DESTINATION_CRITICAL_ONLY_LABEL,
  ALERT_DESTINATION_MINIMUM_SEVERITY_HELP,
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
  ALERT_DESTINATIONS_APPRISE_MODE_HELP,
  ALERT_DESTINATIONS_APPRISE_OFF_MESSAGE,
  ALERT_DESTINATIONS_APPRISE_PANEL_TITLE,
  ALERT_DESTINATIONS_APPRISE_TARGETS_PLACEHOLDER,
  ALERT_DESTINATIONS_APPRISE_TEST_FAILURE,
  ALERT_DESTINATIONS_APPRISE_TEST_SUCCESS,
  ALERT_DESTINATIONS_EMAIL_OFF_MESSAGE,
  ALERT_DESTINATIONS_EMAIL_PANEL_TITLE,
  ALERT_DESTINATIONS_EMAIL_TEST_FAILURE,
  ALERT_DESTINATIONS_EMAIL_TEST_SUCCESS,
  ALERT_DESTINATIONS_LOAD_ERROR_RISK_NOTICE,
  ALERT_DESTINATIONS_RETRYING_LABEL,
  ALERT_DESTINATIONS_RETRY_LABEL,
  ALERT_DESTINATIONS_WEBHOOK_LOAD_ERROR,
  getAlertDeliveryLogFailureClassGuidance,
  getAlertDeliveryLogFailureClassLabel,
  getAlertDeliveryLogNextStep,
  getAlertDeliveryLogOutcomeLabel,
  getAlertDestinationsDeliveryLogDescription,
  getAlertDestinationsDeliveryLogHelp,
  getAlertDestinationsDeliveryLogEmpty,
  getAlertDestinationsDeliveryLogTitle,
  getAlertDestinationsDeliveryLogUnavailable,
  getAlertDestinationsDeliveryLogLoading,
  getAlertDestinationsHeldEventsLoading,
  getAlertDestinationsHeldEventsUnavailable,
  getAlertDestinationsTestPausedWarning,
  getAlertDestinationsAppriseApiKeyIssue,
  getAlertDestinationsAppriseServerUrlIssue,
  getAlertDestinationsAppriseServerUrlNotice,
  getAlertDestinationsAppriseTargetsHelp,
  getAlertDestinationsAppriseTestLabel,
  getAlertDestinationsAppriseTestError,
  getAlertDestinationsAppriseTestFailure,
  getAlertDestinationsAppriseTestSuccess,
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
  getAlertDestinationsEmailTestSuccess,
  getAlertDestinationSeverityLabel,
  getAlertDestinationsLoadErrorBanner,
  getAlertDestinationsRetryLabel,
  getAlertDestinationsStatusLabel,
  getAlertDestinationsWebhookLoadError,
  isDeliveryFailureClassNotRetried,
} from '@/utils/alertDestinationsPresentation';

describe('alertDestinationsPresentation', () => {
  it('returns canonical destinations load error copy', () => {
    expect(ALERT_DESTINATIONS_CONFIG_LOAD_ERROR).toBe(
      'Unable to load notification settings. Your existing configuration could not be retrieved.',
    );
    expect(ALERT_DESTINATIONS_WEBHOOK_LOAD_ERROR).toBe('Unable to load webhook settings.');
    expect(getAlertDestinationsConfigLoadError()).toBe(
      'Unable to load notification settings. Your existing configuration could not be retrieved.',
    );
    expect(getAlertDestinationsWebhookLoadError()).toBe('Unable to load webhook settings.');
  });

  it('returns canonical destinations retry and warning copy', () => {
    expect(ALERT_DESTINATIONS_LOAD_ERROR_RISK_NOTICE).toBe(
      'Destination details and controls stay hidden until saved settings can be read. Retry to check access.',
    );
    expect(getAlertDestinationsLoadErrorBanner('Unable to load webhook settings.')).toBe(
      'Unable to load webhook settings. Destination details and controls stay hidden until saved settings can be read. Retry to check access.',
    );
    expect(ALERT_DESTINATIONS_RETRY_LABEL).toBe('Retry');
    expect(ALERT_DESTINATIONS_RETRYING_LABEL).toBe('Retrying…');
    expect(getAlertDestinationsRetryLabel(false)).toBe('Retry');
    expect(getAlertDestinationsRetryLabel(true)).toBe('Retrying…');
  });

  it('returns canonical destinations panel and apprise vocabulary', () => {
    expect(ALERT_DESTINATIONS_EMAIL_PANEL_TITLE).toBe('Email notifications');
    expect(ALERT_DESTINATIONS_APPRISE_PANEL_TITLE).toBe('Apprise notifications');
    // A switched-off destination says what turning it on does, in one line.
    expect(ALERT_DESTINATIONS_EMAIL_OFF_MESSAGE).toBe(
      'Off. Turn it on to send alerts by email through your SMTP server.',
    );
    expect(ALERT_DESTINATIONS_APPRISE_OFF_MESSAGE).toBe(
      'Off. Turn it on to relay alerts through the Apprise CLI or an Apprise API server.',
    );
    expect(getAlertDestinationsStatusLabel(true)).toBe('Enabled');
    expect(getAlertDestinationsStatusLabel(false)).toBe('Disabled');
    expect(getAlertDestinationsAppriseTestLabel(false)).toBe('Send test');
    expect(getAlertDestinationsAppriseTestLabel(true)).toBe('Testing…');
    expect(ALERT_DESTINATIONS_APPRISE_MODE_HELP).toBe(
      'Choose how Pulse should execute Apprise notifications.',
    );
    expect(getAlertDestinationsAppriseTargetsHelp('cli')).toBe(
      'Enter one Apprise URL per line. Commas are also supported. For Telegram forum topics, append :topic to the chat ID.',
    );
    expect(getAlertDestinationsAppriseTargetsHelp('http')).toBe(
      'Optional: override the URLs defined on your Apprise API instance. Leave blank to use the server defaults.',
    );
    expect(ALERT_DESTINATIONS_APPRISE_TARGETS_PLACEHOLDER).toContain(
      'tgram://bot-token/-1001234567890:42',
    );
    expect(ALERT_DESTINATIONS_APPRISE_TARGETS_PLACEHOLDER).toContain('discord://token');
    expect(ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_HELP).toBe(
      'Defaults to X-API-KEY for Apprise API deployments.',
    );
    expect(getAlertDestinationsAppriseTestError('disabled')).toBe(
      ALERT_DESTINATIONS_APPRISE_ENABLE_FOR_TEST_ERROR,
    );
    expect(getAlertDestinationsAppriseTestError('missingTargets')).toBe(
      ALERT_DESTINATIONS_APPRISE_MISSING_TARGETS_ERROR,
    );
    expect(getAlertDestinationsAppriseValidationError('missingServerUrl')).toBe(
      ALERT_DESTINATIONS_APPRISE_MISSING_SERVER_URL_ERROR,
    );
    expect(ALERT_DESTINATIONS_EMAIL_TEST_SUCCESS).toBe('Test email sent. Check your inbox.');
    expect(ALERT_DESTINATIONS_EMAIL_TEST_FAILURE).toBe('Unable to send the test email.');
    expect(getAlertDestinationsEmailTestSuccess()).toBe('Test email sent. Check your inbox.');
    expect(getAlertDestinationsEmailTestFailure()).toBe('Unable to send the test email.');
    expect(ALERT_DESTINATIONS_APPRISE_TEST_SUCCESS).toBe('Test Apprise notification sent.');
    expect(ALERT_DESTINATIONS_APPRISE_TEST_FAILURE).toBe('Unable to send the test notification.');
    expect(getAlertDestinationsAppriseTestSuccess()).toBe('Test Apprise notification sent.');
    expect(getAlertDestinationsAppriseTestFailure()).toBe('Unable to send the test notification.');
  });

  it('uses one explicit severity policy vocabulary across destinations', () => {
    expect(ALERT_DESTINATION_MINIMUM_SEVERITY_LABEL).toBe('Minimum alert severity');
    expect(ALERT_DESTINATION_ALL_SEVERITIES_LABEL).toBe('All alerts');
    expect(ALERT_DESTINATION_CRITICAL_ONLY_LABEL).toBe('Critical alerts only');
    expect(getAlertDestinationSeverityLabel('all')).toBe('All alerts');
    expect(getAlertDestinationSeverityLabel('critical')).toBe('Critical alerts only');
    expect(getAlertDestinationSeverityLabel('warning-only')).toBe('Warning alerts only');
    expect(ALERT_DESTINATION_MINIMUM_SEVERITY_HELP).toContain(
      'Warning alerts only excludes critical alerts',
    );
    expect(ALERT_DESTINATION_MINIMUM_SEVERITY_HELP).toContain(
      'Recoveries follow the destination that received the original alert',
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

  it('distinguishes retained terminal failures from recoverable retry attempts', () => {
    expect(getAlertDestinationsDeliveryHealthTitle('degraded')).toBe(
      'Notification delivery needs attention',
    );
    expect(getAlertDestinationsDeliveryHealthTitle('unavailable')).toBe(
      'Notification delivery status is unavailable',
    );
    expect(
      getAlertDestinationsDeliveryHealthDescription({
        status: 'degraded',
        failed: 1,
        deadLetter: 2,
        completedRetentionDays: 7,
        deadLetterRetentionDays: 30,
        failureClasses7d: {
          authentication: 3,
          rate_limited: 0,
          connectivity: 0,
          tls: 0,
          configuration: 0,
          rejected: 0,
          unknown: 0,
        },
        failureClassesAvailable: true,
      }),
    ).toBe(
      '1 failed delivery retained for 7 days and 2 failed deliveries retained for 30 days. Pulse has stopped retrying. Most common terminal failure (7d): Authentication failure (3). Check destination credentials, tokens, and account permissions. Pulse does not retry these on its own, and retrying without a fix gets the same answer. Recent delivery activity below lists each failed delivery with its time, destination, alerts, and error. Retained deliveries keep the destination settings saved when they were queued, so editing a destination does not change them. After a fix, send a test, and retry only if the original deliveries should still be sent. Dismiss retained failures to clear this warning without deleting delivery history. Otherwise Pulse removes expired records hourly after their retention limit. The first few retries of a delivery do not trigger this warning.',
    );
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
    expect(unsettled).toContain('waiting to save notification delivery records');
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
      expect(mixed).toContain('trustworthy current alert state');
      expect(mixed).toContain('waiting to save notification delivery records');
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
        '1 failed delivery retained for 30 days. Pulse has stopped retrying this delivery. It is retrying 1 other notification.',
      );
      expect(describe({ ...health, failed: 1, retrying: 2 })).toContain(
        'Pulse has stopped retrying these deliveries. It is retrying 2 other notifications.',
      );
      const pending = describe({
        ...health,
        deadLetter: 0,
        failureClasses7d: { authentication: 3 },
        failureClassesAvailable: true,
      });
      expect(pending).toContain('1 delivery has failed repeatedly. Pulse is still trying.');
      expect(pending).not.toMatch(/retained|dismiss|send a test|authentication failure/i);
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
        failureClasses7d: { connectivity: 3 },
        failureClassesAvailable: true,
      }),
    ).toBe(
      '1 failed delivery retained for 7 days and 2 failed deliveries retained for 30 days. Pulse has stopped retrying. Most common failure (7d): Connectivity failure (3). Review delivery activity for timestamps, destinations, alerts, and errors.',
    );

    expect(
      getAlertDestinationsDeliveryHealthSummary({
        status: 'degraded',
        failed: 1,
        deadLetter: 2,
        completedRetentionDays: 7,
        deadLetterRetentionDays: 30,
        failureClasses7d: { connectivity: 3 },
        failureClassesAvailable: true,
        canReviewDeliveryActivity: false,
      }),
    ).toBe(
      '1 failed delivery retained for 7 days and 2 failed deliveries retained for 30 days. Pulse has stopped retrying. Most common failure (7d): Connectivity failure (3). An administrator with notification settings access can review delivery activity and retry or dismiss retained failures.',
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
      'Pulse could not verify the notification queue. Ask an administrator with notification settings access to review notification delivery before relying on it.',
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

  it('labels failure classes and falls back to unclassified for unknown values', () => {
    expect(getAlertDeliveryLogFailureClassLabel('authentication')).toBe('Authentication failure');
    expect(getAlertDeliveryLogFailureClassLabel('rate_limited')).toBe('Rate limited');
    expect(getAlertDeliveryLogFailureClassLabel('server_error')).toBe('Destination server error');
    expect(getAlertDeliveryLogFailureClassLabel('made-up-class')).toBe('Unclassified failure');
  });

  it('gives destination availability guidance for terminal server errors', () => {
    const description = getAlertDestinationsDeliveryHealthDescription({
      status: 'degraded',
      failed: 1,
      deadLetter: 0,
      completedRetentionDays: 7,
      deadLetterRetentionDays: 30,
      failureClasses7d: { server_error: 1 },
      failureClassesAvailable: true,
    });
    expect(description).toContain(
      'Most common terminal failure (7d): Destination server error (1).',
    );
    expect(description).toContain(
      'Check the destination service status and server logs. Retry retained deliveries once the service is available.',
    );
    expect(description).not.toContain('Review the local notification audit details');
    expect(description).toContain(
      'The first few retries of a delivery do not trigger this warning',
    );
  });

  it('points unclassified failures at the per-entry errors shown below the card', () => {
    const [unknown] = getAlertDestinationsDeliveryFailureBreakdown({ unknown: 4 }, true);
    expect(unknown.label).toBe('Unclassified failure');
    expect(unknown.guidance).toBe(
      'Pulse could not match these errors to a known cause. Read the error on each failed entry in Recent delivery activity below. An email whose final acceptance reply was lost may still have arrived, so check the inbox before retrying.',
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
      const note = getAlertDestinationsDeliveryRecoveryNote(retrying);
      expect(note).toContain('keep the destination settings saved when they were queued');
      expect(note).toContain('send a test');
      expect(note).not.toContain('After correcting the destination');
      expect(note).not.toContain('safely redacted');
      expect(note).not.toContain('in Notifications');
    }
  });

  it('names the retention window and the test-send caveat so absence is not read as failure', () => {
    expect(getAlertDestinationsDeliveryLogTitle()).toBe('Recent delivery activity');
    const description = getAlertDestinationsDeliveryLogDescription();
    expect(description).toContain('held back');
    expect(description).toContain('not confirmed receipt');
    const help = getAlertDestinationsDeliveryLogHelp(7, 30);
    expect(help).toContain('kept for 7 days');
    expect(help).toContain('stopped retrying for 30 days');
    expect(help).toContain('Test sends skip the queue');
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

  it('warns that a passing test does not mean live alerts flow while delivery is paused', () => {
    const warning = getAlertDestinationsTestPausedWarning();
    expect(warning).toContain('Test sent');
    expect(warning).toContain('delivery is paused');
    expect(warning).toContain('real alerts are not being sent');
  });
});

describe('alert destinations delivery paused copy', () => {
  it('names the consequence and the test-send caveat for every paused reason', () => {
    expect(getAlertDestinationsDeliveryPausedTitle()).toBe('Notifications are paused');
    expect(getAlertDestinationsDeliveryPausedActionLabel()).toBe('Turn on delivery');

    for (const reason of ['detection_off', 'not_activated', 'snoozed'] as const) {
      const description = getAlertDestinationsDeliveryPausedDescription(reason);
      // The whole point of the card: say that nothing reaches the destinations,
      // and that a passing test is not evidence delivery works.
      expect(description).toContain('none of them will be sent to the destinations below');
      expect(description).toContain('Test messages bypass the pause');
    }

    expect(getAlertDestinationsDeliveryPausedDescription('detection_off')).toContain(
      'Alerts are switched off',
    );
    // With alerts off nothing new is detected, so no surface may claim it is.
    expect(getAlertDestinationsDeliveryPausedDescription('detection_off')).not.toContain(
      'still detecting',
    );
    expect(getAlertDestinationsDeliveryPausedDescription('detection_off', 'overview')).toBe(
      'Alerts are switched off in the alert configuration. Pulse is not raising new alerts while they are switched off, so nobody is being notified.',
    );
    // Pending delivery covers a fresh install and a deliberate switch-off, so
    // the cause claims only that delivery is off, never that it was never on.
    expect(getAlertDestinationsDeliveryPausedDescription('not_activated', 'overview')).toBe(
      'Notification delivery is turned off. Pulse is still detecting the alerts below, but nobody is being notified about them.',
    );
    expect(getAlertDestinationsDeliveryPausedDescription('snoozed')).toContain('snoozed');
    expect(getAlertDestinationsDeliveryPausedDescription('not_activated')).toContain(
      'Notification delivery is turned off.',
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
      'causes marked Not retried will fail again',
    );
    expect(getAlertDestinationsDeliveryRetryConfirmation(2, { hasRateLimited: true })).toContain(
      'Wait until provider rate limits clear',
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
    });
    expect(
      getAlertDestinationsAppriseServerUrlNotice('https://10.0.0.50:8000', false)?.message,
    ).toContain('Using https:// with an IP address will fail TLS verification');
    expect(getAlertDestinationsAppriseServerUrlNotice('https://10.0.0.50:8000', true)).toBeNull();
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
    expect(getAlertDeliveryLogFailureClassGuidance('future_unknown_class')).toContain(
      'could not match these errors to a known cause',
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
