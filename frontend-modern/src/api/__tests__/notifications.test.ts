import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/utils/apiClient', () => ({
  apiFetchJSON: vi.fn(),
}));

import { NotificationsAPI } from '@/api/notifications';
import { apiFetchJSON } from '@/utils/apiClient';

describe('NotificationsAPI', () => {
  const apiFetchJSONMock = vi.mocked(apiFetchJSON);

  beforeEach(() => {
    apiFetchJSONMock.mockReset();
  });

  it('keeps rehearsal mutations tenant-bound and non-retrying, and retains suppressed outcomes', async () => {
    const outcome = {
      status: 'suppressed',
      reason: 'tags',
      message: 'Tags do not match.',
      attempts: 0,
      diagnostic: 'Saved tag routing excluded this sample.',
    };
    const run = {
      id: 'rehearsal-id',
      createdAt: '2026-11-16T12:00:00Z',
      level: 'warning',
      tags: ['production'],
      policy: { ...outcome, status: 'passed', reason: 'admitted' },
      destinations: [
        {
          id: 'webhook:ops',
          name: 'Ops',
          firing: outcome,
          recovery: { ...outcome, status: 'not_started' },
        },
      ],
    };
    const context = { expectedOrgID: 'tenant-a', retry: true } as const;
    const request = { id: run.id, level: 'warning' as const, tags: run.tags };
    apiFetchJSONMock.mockResolvedValue(run);
    const started = await NotificationsAPI.startRehearsal(request, context);
    expect(started.destinations[0].firing.status).toBe('suppressed');
    expect(started.destinations[0].firing.diagnostic).toBe(outcome.diagnostic);
    expect(apiFetchJSONMock).toHaveBeenLastCalledWith('/api/notifications/rehearsals', {
      expectedOrgID: 'tenant-a',
      retry: false,
      method: 'POST',
      body: JSON.stringify(request),
    });
    await NotificationsAPI.recoverRehearsal('run/other', context);
    expect(apiFetchJSONMock).toHaveBeenLastCalledWith(
      '/api/notifications/rehearsals/run%2Fother/recover',
      { expectedOrgID: 'tenant-a', retry: false, method: 'POST' },
    );
  });

  it('keeps only a recorded connection issue on the affected rehearsal attempt', async () => {
    const outcome = {
      status: 'deferred',
      reason: 'retry',
      message: 'Waiting',
      attempts: 1,
      failureClass: 'connectivity',
      connectionIssue: 'dns',
    };
    apiFetchJSONMock.mockResolvedValueOnce({
      id: 'run',
      createdAt: '2026-11-16T12:00:00Z',
      level: 'warning',
      tags: [],
      policy: { ...outcome, status: 'passed' },
      destinations: [
        {
          id: 'ops',
          name: 'Ops',
          firing: outcome,
          recovery: { ...outcome, connectionIssue: 'unrecognized' },
        },
        {
          id: 'mail',
          name: 'Email',
          firing: { ...outcome, failureClass: 'authentication' },
          recovery: { ...outcome, attempts: 0 },
        },
      ],
    });
    const run = await NotificationsAPI.getRehearsal('run');
    expect(run.policy.connectionIssue).toBeUndefined();
    expect(run.destinations[0].firing.connectionIssue).toBe('dns');
    expect(run.destinations[0].recovery.connectionIssue).toBeUndefined();
    expect(run.destinations[1].firing.connectionIssue).toBeUndefined();
    expect(run.destinations[1].recovery.connectionIssue).toBeUndefined();
  });

  it('refuses malformed rehearsal evidence instead of hiding a failed destination', async () => {
    const outcome = {
      status: 'failed',
      reason: 'rejected',
      message: 'Rejected by receiver.',
      attempts: 1,
    };
    const run = {
      id: 'run',
      createdAt: '2026-11-16T12:00:00Z',
      level: 'warning',
      tags: [],
      policy: outcome,
      destinations: [{ id: 'ops', name: 'Ops', firing: outcome, recovery: outcome }],
    };
    for (const malformed of [
      null,
      {},
      { ...run, destinations: null },
      { ...run, destinations: [...run.destinations, { id: 'bad' }] },
      {
        ...run,
        destinations: [{ ...run.destinations[0], firing: { ...outcome, status: 'success' } }],
      },
      { ...run, destinations: [{ ...run.destinations[0], firing: { ...outcome, attempts: -1 } }] },
      { ...run, createdAt: 'invalid' },
      {
        ...run,
        destinations: [
          { ...run.destinations[0], firing: { ...outcome, diagnostic: { unsafe: true } } },
        ],
      },
    ]) {
      apiFetchJSONMock.mockResolvedValueOnce(malformed);
      await expect(NotificationsAPI.getRehearsal('run')).rejects.toThrow('evidence is invalid');
    }
    apiFetchJSONMock.mockResolvedValueOnce(null);
    await expect(NotificationsAPI.listRehearsals()).rejects.toThrow('history is unavailable');
  });

  it('retains the admitted workspace and retry policy through every destination configuration adapter', async () => {
    const context = { expectedOrgID: 'tenant-a', retry: false } as const;
    const email = {
      enabled: true,
      server: 'smtp.example.test',
      provider: 'custom',
      port: 587,
      username: 'ops',
      password: '',
      from: 'pulse@example.test',
      to: ['ops@example.test'],
      tls: true,
      startTLS: true,
    };
    apiFetchJSONMock.mockResolvedValueOnce(email);
    await NotificationsAPI.getEmailConfig(context);
    expect(apiFetchJSONMock).toHaveBeenLastCalledWith('/api/notifications/email', context);
    apiFetchJSONMock.mockResolvedValueOnce({ enabled: false });
    await NotificationsAPI.getAppriseConfig(context);
    expect(apiFetchJSONMock).toHaveBeenLastCalledWith('/api/notifications/apprise', context);
    apiFetchJSONMock.mockResolvedValueOnce([]);
    await NotificationsAPI.getWebhooks(context);
    expect(apiFetchJSONMock).toHaveBeenLastCalledWith('/api/notifications/webhooks', context);
    apiFetchJSONMock.mockResolvedValueOnce({ success: true });
    await NotificationsAPI.updateEmailConfig(email, context);
    expect(apiFetchJSONMock).toHaveBeenLastCalledWith(
      '/api/notifications/email',
      expect.objectContaining({ ...context, method: 'PUT' }),
    );
    apiFetchJSONMock.mockResolvedValueOnce({ enabled: false });
    await NotificationsAPI.updateAppriseConfig({ enabled: false }, context);
    expect(apiFetchJSONMock).toHaveBeenLastCalledWith(
      '/api/notifications/apprise',
      expect.objectContaining({ ...context, method: 'PUT' }),
    );
    apiFetchJSONMock.mockResolvedValueOnce({ success: true });
    await NotificationsAPI.testNotification({ type: 'email' }, context);
    expect(apiFetchJSONMock).toHaveBeenLastCalledWith(
      '/api/notifications/test',
      expect.objectContaining({ ...context, method: 'POST' }),
    );
  });

  it('preserves valid zero values when mapping email config', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      enabled: false,
      provider: 'smtp',
      server: 'smtp.internal',
      port: 0,
      username: 'ops',
      password: '',
      from: 'pulse@internal',
      to: ['alerts@internal', 12],
      tls: false,
      startTLS: false,
      rateLimit: 0,
      minimumSeverity: 'all',
    } as any);

    const config = await NotificationsAPI.getEmailConfig();

    expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/notifications/email', undefined);
    expect(config).toEqual({
      enabled: false,
      provider: 'smtp',
      server: 'smtp.internal',
      port: 0,
      username: 'ops',
      password: '',
      hasPassword: false,
      from: 'pulse@internal',
      to: ['alerts@internal'],
      tls: false,
      startTLS: false,
      rateLimit: 0,
      minimumSeverity: 'all',
    });
  });

  it('falls back to safe defaults for invalid backend field types', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      enabled: 'true',
      provider: 99,
      server: null,
      port: '587',
      username: undefined,
      password: false,
      from: {},
      to: 'alerts@internal',
      tls: 'false',
      startTLS: 1,
      rateLimit: '0',
    } as any);

    const config = await NotificationsAPI.getEmailConfig();

    expect(config).toEqual({
      enabled: false,
      provider: '',
      server: '',
      port: 587,
      username: '',
      password: '',
      hasPassword: false,
      from: '',
      to: [],
      tls: false,
      startTLS: false,
      rateLimit: undefined,
      minimumSeverity: 'all',
    });
  });

  it('maps email tag routing and sends explicit routing updates', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      enabled: true,
      provider: 'smtp',
      server: 'smtp.internal',
      port: 587,
      username: 'ops',
      password: '',
      from: 'pulse@internal',
      to: ['alerts@internal'],
      tls: false,
      startTLS: true,
      tagFilter: ['customer:alpha', 'critical'],
      tagFilterMode: 'any',
    });

    const config = await NotificationsAPI.getEmailConfig();

    expect(config).toEqual(
      expect.objectContaining({
        tagFilter: ['customer:alpha', 'critical'],
        tagFilterMode: 'any',
      }),
    );

    apiFetchJSONMock.mockResolvedValueOnce({ success: true });
    await NotificationsAPI.updateEmailConfig({
      ...config,
      tagFilter: [],
      tagFilterMode: 'all',
    });

    expect(apiFetchJSONMock).toHaveBeenLastCalledWith(
      '/api/notifications/email',
      expect.objectContaining({
        method: 'PUT',
        body: expect.stringContaining('"tagFilter":[]'),
      }),
    );
    expect(JSON.parse(apiFetchJSONMock.mock.calls.at(-1)?.[1]?.body as string)).toEqual(
      expect.objectContaining({
        tagFilter: [],
        tagFilterMode: 'all',
      }),
    );
  });

  it('normalizes malformed webhook collections to empty arrays', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({ webhooks: [] } as any);

    const result = await NotificationsAPI.getWebhooks();

    expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/notifications/webhooks', undefined);
    expect(result).toEqual([]);
  });

  it('normalizes retained terminal delivery health from the API', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      overall_healthy: false,
      queue: {
        pending: 2,
        sending: 1,
        sent: 8,
        failed: 1,
        dlq: 3,
        healthy: false,
        status: 'degraded',
        attention_required: 4,
        reason_codes: ['retained_failed_deliveries', 'retained_dead_letter_deliveries'],
        completed_retention_days: 7,
        dead_letter_retention_days: 30,
        counts_are_retention_bounded: true,
        retry_attempts_affect_health: false,
        terminal_failures_affect_health: true,
        failure_classes_7d: {
          authentication: 3,
          rate_limited: 0,
          connectivity: 1,
          tls: 0,
          configuration: 0,
          rejected: 0,
          server_error: 0,
          unknown: 0,
        },
        failure_classes_available: true,
        failure_class_window_days: 7,
      },
    } as any);

    const health = await NotificationsAPI.getHealth();

    expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/notifications/health', undefined);
    expect(health).toEqual({
      overallHealthy: false,
      queue: {
        pending: 2,
        sending: 1,
        sent: 8,
        failed: 1,
        deadLetter: 3,
        healthy: false,
        status: 'degraded',
        attentionRequired: 4,
        reasonCodes: ['retained_failed_deliveries', 'retained_dead_letter_deliveries'],
        completedRetentionDays: 7,
        deadLetterRetentionDays: 30,
        countsAreRetentionBounded: true,
        retryAttemptsAffectHealth: false,
        terminalFailuresAffectHealth: true,
        failureClasses7d: {
          authentication: 3,
          rate_limited: 0,
          connectivity: 1,
          tls: 0,
          configuration: 0,
          rejected: 0,
          server_error: 0,
          unknown: 0,
        },
        failureClassesAvailable: true,
        failureClassWindowDays: 7,
      },
    });
  });

  it('reports deliveries that keep failing while they are retried', async () => {
    const queue = {
      pending: 2,
      sending: 0,
      sent: 0,
      failed: 0,
      dlq: 0,
      retrying: 1,
      healthy: false,
      status: 'degraded',
      attention_required: 1,
      reason_codes: ['deliveries_retrying'],
      completed_retention_days: 7,
      dead_letter_retention_days: 30,
      counts_are_retention_bounded: true,
      retry_attempts_affect_health: true,
      terminal_failures_affect_health: true,
      failure_classes_7d: {
        authentication: 0,
        rate_limited: 0,
        connectivity: 1,
        tls: 0,
        configuration: 0,
        rejected: 0,
        server_error: 0,
        unknown: 0,
      },
      failure_classes_available: true,
      failure_class_window_days: 7,
    };
    apiFetchJSONMock.mockResolvedValueOnce({ overall_healthy: false, queue } as any);

    const health = await NotificationsAPI.getHealth();

    expect(health.queue).toMatchObject({ status: 'degraded', attentionRequired: 1, retrying: 1 });
  });

  it('fails closed when notification health fields are malformed', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      overall_healthy: 'yes',
      queue: {
        failed: '4',
        dlq: null,
        healthy: 'yes',
        status: 'unknown',
        reason_codes: ['queue_stats_unavailable', 42],
        terminal_failures_affect_health: 'yes',
      },
    } as any);

    const health = await NotificationsAPI.getHealth();

    expect(health.overallHealthy).toBe(false);
    expect(health.queue).toEqual(
      expect.objectContaining({
        failed: 0,
        deadLetter: 0,
        healthy: false,
        status: 'unavailable',
        reasonCodes: ['queue_stats_unavailable'],
        terminalFailuresAffectHealth: true,
      }),
    );
  });

  it('fails closed when nominal health contradicts retained terminal counts', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      overall_healthy: true,
      queue: {
        pending: 0,
        sending: 0,
        sent: 8,
        failed: 1,
        dlq: 0,
        healthy: true,
        status: 'healthy',
        attention_required: 0,
        reason_codes: [],
        completed_retention_days: 7,
        dead_letter_retention_days: 30,
        counts_are_retention_bounded: true,
        retry_attempts_affect_health: false,
        terminal_failures_affect_health: true,
      },
    } as any);

    const health = await NotificationsAPI.getHealth();

    expect(health.queue).toEqual(
      expect.objectContaining({
        healthy: false,
        status: 'unavailable',
        failed: 1,
      }),
    );
    expect(health.overallHealthy).toBe(false);
  });

  it('surfaces webhook template labels from the API', async () => {
    apiFetchJSONMock.mockResolvedValueOnce([
      {
        service: 'discord',
        label: 'Discord',
        mentionPlaceholder: '@everyone or <@USER_ID> or <@&ROLE_ID>',
        mentionHelp: 'Discord: Use @everyone, @here, <@USER_ID>, or <@&ROLE_ID>',
        name: 'Discord Webhook',
        description: 'Discord server webhook',
        urlPattern: 'https://discord.com/api/webhooks/.../...',
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        payloadTemplate: '',
        instructions: '',
      },
    ] as any);

    const templates = await NotificationsAPI.getWebhookTemplates();

    expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/notifications/webhook-templates');
    expect(templates).toEqual([
      expect.objectContaining({
        service: 'discord',
        label: 'Discord',
        description: 'Discord server webhook',
      }),
    ]);
  });

  it('normalizes the delivery log payload and drops malformed entries', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      entries: [
        {
          notificationId: 'webhook-1',
          type: 'webhook',
          destinationId: 'webhook:wh-ops',
          outcome: 'dead_letter',
          followUp: 'sent',
          alertIds: ['vm-offline-101'],
          alertCount: 1,
          attempts: 3,
          success: false,
          errorMessage: 'HTTP 401 Unauthorized',
          failureClass: 'authentication',
          timestamp: '2026-08-20T12:00:00Z',
        },
        // Malformed rows must be dropped, not rendered: unknown outcome,
        // missing timestamp, and a non-object entry.
        {
          notificationId: 'bad-outcome',
          type: 'email',
          outcome: 'exploded',
          timestamp: '2026-08-20T12:00:00Z',
        },
        { notificationId: 'no-timestamp', type: 'email', outcome: 'sent' },
        'not-an-object',
        {
          notificationId: 'email-1',
          type: 'email',
          outcome: 'sent',
          alertIds: ['disk-critical-1'],
          alertCount: 1,
          attempts: 1,
          success: true,
          // An unrecognized failure class is omitted rather than passed through.
          failureClass: 'made-up',
          followUp: 'unsupported',
          timestamp: '2026-08-20T11:00:00Z',
        },
      ],
      window_days: 30,
      completed_retention_days: 7,
      dead_letter_retention_days: 30,
    } as any);

    const log = await NotificationsAPI.getDeliveryLog(25);

    expect(apiFetchJSONMock).toHaveBeenCalledWith(
      '/api/notifications/delivery-log?limit=25',
      undefined,
    );
    expect(log.windowDays).toBe(30);
    expect(log.completedRetentionDays).toBe(7);
    expect(log.deadLetterRetentionDays).toBe(30);
    expect(log.entries).toHaveLength(2);
    expect(log.entries[0]).toEqual(
      expect.objectContaining({
        notificationId: 'webhook-1',
        outcome: 'dead_letter',
        followUp: 'sent',
        destinationId: 'webhook:wh-ops',
        failureClass: 'authentication',
        errorMessage: 'HTTP 401 Unauthorized',
      }),
    );
    expect(log.entries[1].failureClass).toBeUndefined();
    expect(log.entries[1].followUp).toBeUndefined();
  });

  it('keeps the refused recipient when a connection ends before the message', async () => {
    const entry = {
      notificationId: 'first',
      type: 'email_resolved',
      outcome: 'retry',
      failureClass: 'connectivity',
      connectionIssue: 'interrupted',
      success: false,
      emailRefusal: 'recipient',
      timestamp: '2026-08-20T12:00:00Z',
    };
    apiFetchJSONMock.mockResolvedValueOnce({
      entries: [
        entry,
        { ...entry, type: 'webhook' },
        { ...entry, emailRefusal: 'message' },
        { ...entry, emailRefusal: undefined },
      ],
    });
    const log = await NotificationsAPI.getDeliveryLog();
    expect(log.entries[0].connectionIssue).toBe('interrupted');
    expect(log.entries.map((item) => item.emailRefusal)).toEqual([
      'recipient',
      undefined,
      undefined,
      undefined,
    ]);
  });

  it('accepts a refusal only on a rejected email attempt', async () => {
    const row = {
      notificationId: 'first',
      type: 'email',
      outcome: 'dead_letter',
      failureClass: 'rejected',
      success: false,
      emailRefusal: 'sender',
      timestamp: '2026-08-20T12:00:00Z',
    };
    apiFetchJSONMock.mockResolvedValueOnce({
      entries: [
        row,
        { ...row, type: 'email_resolved', emailRefusal: 'recipient' },
        { ...row, type: 'webhook' },
        { ...row, failureClass: 'authentication' },
        { ...row, emailRefusal: 'private response' },
        { ...row, emailRefusal: ['message'] },
        { ...row, outcome: 'sent', success: true },
      ],
    });
    const log = await NotificationsAPI.getDeliveryLog();
    expect(log.entries.map((entry) => entry.emailRefusal)).toEqual([
      'sender',
      'recipient',
      undefined,
      undefined,
      undefined,
      undefined,
      undefined,
    ]);

    const outcome = {
      status: 'failed',
      reason: 'delivery_failed',
      message: 'Refused',
      attempts: 1,
      failureClass: 'rejected',
      emailRefusal: 'message',
    };
    apiFetchJSONMock.mockResolvedValueOnce({
      id: 'run',
      createdAt: row.timestamp,
      level: 'warning',
      tags: [],
      policy: { ...outcome, status: 'passed' },
      destinations: [
        {
          id: 'mail',
          name: 'Email',
          firing: outcome,
          recovery: { ...outcome, reason: 'some_recipients_refused' },
        },
      ],
    });
    const run = await NotificationsAPI.getRehearsal('run');
    expect(run.policy.emailRefusal).toBeUndefined();
    expect(run.destinations[0].firing.emailRefusal).toBe('message');
    expect(run.destinations[0].recovery.emailRefusal).toBeUndefined();
  });

  it('keeps only known connection issues on failed connection attempts', async () => {
    const row = {
      notificationId: 'first',
      type: 'webhook',
      outcome: 'retry',
      failureClass: 'connectivity',
      success: false,
      connectionIssue: 'dns',
      timestamp: '2026-08-20T12:00:00Z',
    };
    apiFetchJSONMock.mockResolvedValueOnce({
      entries: [
        row,
        { ...row, connectionIssue: 'refused' },
        { ...row, connectionIssue: 'timeout' },
        { ...row, connectionIssue: 'interrupted' },
        { ...row, connectionIssue: 'private response' },
        { ...row, connectionIssue: ['timeout'] },
        { ...row, failureClass: 'rate_limited' },
        { ...row, success: true, outcome: 'sent' },
      ],
    });

    const log = await NotificationsAPI.getDeliveryLog();
    expect(log.entries.map((entry) => entry.connectionIssue)).toEqual([
      'dns',
      'refused',
      'timeout',
      'interrupted',
      undefined,
      undefined,
      undefined,
      undefined,
    ]);
  });

  it('requests the delivery log without a limit query when none is given', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({ entries: [], window_days: 0 } as any);

    const log = await NotificationsAPI.getDeliveryLog();

    expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/notifications/delivery-log', undefined);
    expect(log.entries).toEqual([]);
    // A missing or nonsensical window falls back to the seven-day default.
    expect(log.windowDays).toBe(7);
    expect(log.completedRetentionDays).toBe(7);
    expect(log.deadLetterRetentionDays).toBe(7);
  });

  it('normalizes a malformed delivery-log collection through the shared API boundary', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      entries: { notificationId: 'not-a-collection' },
      window_days: 7,
    } as any);

    const log = await NotificationsAPI.getDeliveryLog();

    expect(log).toEqual({
      entries: [],
      windowDays: 7,
      completedRetentionDays: 7,
      deadLetterRetentionDays: 7,
    });
  });

  it('retries retained terminal deliveries through the operator recovery endpoint', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({ affected: 3, success: true } as any);

    const result = await NotificationsAPI.retryTerminalFailures();

    expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/notifications/terminal-failures/retry', {
      method: 'POST',
    });
    expect(result).toEqual({ affected: 3, success: true });
  });

  it('dismisses retained terminal failures and fails closed on malformed counts', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({ affected: -1, success: 'yes' } as any);

    const result = await NotificationsAPI.dismissTerminalFailures();

    expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/notifications/terminal-failures/dismiss', {
      method: 'POST',
    });
    expect(result).toEqual({ affected: 0, success: false });
  });

  it('passes the deliveryPaused flag through from test-send responses', async () => {
    apiFetchJSONMock.mockResolvedValueOnce({
      status: 'success',
      message: 'Test notification sent, but alert delivery is paused',
      deliveryPaused: true,
    } as any);

    const result = await NotificationsAPI.testNotification({ type: 'email' });

    expect(result.deliveryPaused).toBe(true);
    expect(result.status).toBe('success');
  });

  it('normalizes destination availability and enabled count from health responses', async () => {
    const baseQueue = {
      pending: 0,
      sending: 0,
      sent: 0,
      failed: 0,
      dlq: 0,
      healthy: true,
      status: 'healthy',
      attention_required: 0,
      reason_codes: [],
      completed_retention_days: 7,
      dead_letter_retention_days: 30,
      counts_are_retention_bounded: true,
      retry_attempts_affect_health: false,
      terminal_failures_affect_health: true,
      failure_classes_7d: {},
      failure_classes_available: true,
      failure_class_window_days: 7,
    };

    apiFetchJSONMock.mockResolvedValueOnce({
      overall_healthy: true,
      queue: baseQueue,
      email: { enabled: false, configured: false },
      webhooks: { total: 1, enabled: 0 },
      apprise: { enabled: false, configured: false },
    } as any);
    const empty = await NotificationsAPI.getHealth();
    expect(empty.destinations).toEqual({ available: true, enabledCount: 0 });

    apiFetchJSONMock.mockResolvedValueOnce({
      overall_healthy: true,
      queue: baseQueue,
      email: { enabled: true, configured: true },
      webhooks: { total: 2, enabled: 1 },
      apprise: { enabled: true, configured: true },
    } as any);
    const active = await NotificationsAPI.getHealth();
    expect(active.destinations).toEqual({ available: true, enabledCount: 3 });

    apiFetchJSONMock.mockResolvedValueOnce({
      overall_healthy: true,
      queue: baseQueue,
      email: { status: 'unavailable' },
      webhooks: { status: 'unavailable' },
      apprise: { status: 'unavailable' },
    } as any);
    const unavailable = await NotificationsAPI.getHealth();
    expect(unavailable.destinations).toEqual({ available: false, enabledCount: 0 });
  });
});

describe('email minimum severity save/reload (#2069)', () => {
  it.each(['all', 'warning', 'warning-only', 'critical'] as const)(
    'preserves %s through the API adapter',
    async (minimumSeverity) => {
      const mock = vi.mocked(apiFetchJSON);
      mock.mockReset();
      mock.mockResolvedValueOnce({ minimumSeverity });
      const loaded = await NotificationsAPI.getEmailConfig();
      expect(loaded.minimumSeverity).toBe(minimumSeverity);
      mock.mockResolvedValueOnce({ success: true });
      await NotificationsAPI.updateEmailConfig(loaded);
      const saved = JSON.parse(String(mock.mock.calls[1][1]?.body));
      expect(saved.minimumSeverity).toBe(minimumSeverity);
      mock.mockResolvedValueOnce(saved);
      expect((await NotificationsAPI.getEmailConfig()).minimumSeverity).toBe(minimumSeverity);
    },
  );

  it('reads hasPassword from GET /api/notifications/email without echoing it on PUT', async () => {
    const mock = vi.mocked(apiFetchJSON);
    mock.mockReset();
    mock.mockResolvedValueOnce({
      enabled: true,
      server: 'smtp.example.test',
      port: 587,
      password: '',
      hasPassword: true,
      from: 'alerts@example.test',
      to: ['ops@example.test'],
      tls: false,
      startTLS: true,
    });
    const loaded = await NotificationsAPI.getEmailConfig();
    expect(loaded.hasPassword).toBe(true);
    expect(loaded.password).toBe('');

    mock.mockResolvedValueOnce({ success: true });
    await NotificationsAPI.updateEmailConfig(loaded);
    const saved = JSON.parse(String(mock.mock.calls[1][1]?.body));
    expect(saved).not.toHaveProperty('hasPassword');
  });
});
