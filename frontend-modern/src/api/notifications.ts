import {
  notificationConnectionIssue,
  type NotificationConnectionIssue,
} from '@/utils/notificationConnectionIssue';
import {
  notificationEmailRefusal,
  type NotificationEmailRefusal,
} from '@/utils/notificationEmailRefusal';
import {
  toNotificationMinimumSeverity,
  type NotificationMinimumSeverity,
} from '@/utils/notificationMinimumSeverity';
import { apiFetchJSON, type APIContextOptions } from '@/utils/apiClient';
import {
  arrayOrEmpty,
  finiteNumberOrUndefined,
  strictBoolean,
  strictString,
  stringArray,
} from './responseUtils';

export interface EmailProvider {
  id?: string;
  name: string;
  smtpHost: string;
  smtpPort: number;
  tls: boolean;
  startTLS: boolean;
  authRequired: boolean;
  instructions: string;
  server?: string;
  port?: number;
  security?: 'none' | 'tls' | 'starttls';
}

export interface WebhookTemplate {
  id?: string;
  service: string;
  label?: string;
  mentionPlaceholder?: string;
  mentionHelp?: string;
  name: string;
  urlPattern: string;
  method: string;
  headers: Record<string, string>;
  payloadTemplate: string;
  instructions: string;
  description?: string;
  template?: {
    url?: string;
    method?: string;
    headers?: Record<string, string>;
    body?: string;
  };
}

export type { NotificationMinimumSeverity } from '@/utils/notificationMinimumSeverity';

export interface EmailConfig {
  enabled: boolean;
  provider: string;
  server: string;
  port: number;
  username: string;
  password?: string;
  // Responses never include the stored SMTP password; this reports whether one is saved.
  hasPassword?: boolean;
  from: string;
  to: string[];
  tls: boolean;
  startTLS: boolean;
  rateLimit?: number;
  tagFilter?: string[];
  tagFilterMode?: 'all' | 'any';
  minimumSeverity?: NotificationMinimumSeverity;
  subjectPrefix?: string;
  brandName?: string;
  footerNote?: string;
}

export interface Webhook {
  id: string;
  name: string;
  url: string;
  method: string;
  headers: Record<string, string>;
  template?: string;
  enabled: boolean;
  service?: string; // Added to support Discord, Slack, etc.
  customFields?: Record<string, string>;
  mention?: string; // Platform-specific mention (e.g., @everyone, @channel, <@USER_ID>)
  tagFilter?: string[];
  tagFilterMode?: 'all' | 'any';
  minimumSeverity?: NotificationMinimumSeverity;
}

export interface AppriseConfig {
  enabled: boolean;
  mode?: 'cli' | 'http';
  targets?: string[];
  cliPath?: string;
  timeoutSeconds?: number;
  serverUrl?: string;
  configKey?: string;
  apiKey?: string;
  apiKeyHeader?: string;
  skipTlsVerify?: boolean;
  minimumSeverity?: NotificationMinimumSeverity;
  // Responses never include the stored apiKey; this reports whether one is saved.
  hasApiKey?: boolean;
}

export interface NotificationTestRequest {
  type: 'email' | 'webhook' | 'apprise';
  config?: Record<string, unknown> | AppriseConfig; // Backend expects different format than frontend types
  webhookId?: string;
}

type NotificationQueueHealthStatus = 'healthy' | 'degraded' | 'unavailable';
type NotificationFailureClass =
  | 'authentication'
  | 'rate_limited'
  | 'connectivity'
  | 'tls'
  | 'configuration'
  | 'rejected'
  | 'server_error'
  | 'unknown';

type NotificationFailureClassCounts = Record<NotificationFailureClass, number>;

export interface NotificationQueueHealth {
  pending: number;
  sending: number;
  sent: number;
  failed: number;
  deadLetter: number;
  // Deliveries that failed repeatedly and are still being retried.
  retrying?: number;
  healthy: boolean;
  status: NotificationQueueHealthStatus;
  attentionRequired: number;
  reasonCodes: string[];
  completedRetentionDays: number;
  deadLetterRetentionDays: number;
  countsAreRetentionBounded: boolean;
  retryAttemptsAffectHealth: boolean;
  terminalFailuresAffectHealth: boolean;
  failureClasses7d: NotificationFailureClassCounts;
  failureClassesAvailable: boolean;
  failureClassWindowDays: number;
}

interface NotificationDestinationsHealth {
  available: boolean;
  enabledCount: number;
}

export interface NotificationHealth {
  overallHealthy: boolean;
  queue: NotificationQueueHealth;
  destinations?: NotificationDestinationsHealth;
}

interface NotificationTerminalFailureActionResult {
  success: boolean;
  affected: number;
}

type NotificationDeliveryOutcome = 'sent' | 'retry' | 'failed' | 'dead_letter' | 'cancelled';

const notificationDeliveryFollowUps = ['sent', 'cancelled', 'retried', 'requeued'] as const;

export interface NotificationDeliveryLogEntry {
  notificationId: string;
  type: string;
  method?: string;
  destinationId?: string;
  outcome: NotificationDeliveryOutcome;
  /** A later disposition of the same queued message. The attempt keeps its original outcome. */
  followUp?: (typeof notificationDeliveryFollowUps)[number];
  alertIds: string[];
  /** Names for alertIds, while the queue row they came from is retained. */
  alerts?: { id: string; type: string; resourceName: string }[];
  alertCount: number;
  attempts: number;
  success: boolean;
  errorMessage?: string;
  failureClass?: NotificationFailureClass;
  connectionIssue?: NotificationConnectionIssue;
  emailRefusal?: NotificationEmailRefusal;
  timestamp: string;
}

export interface NotificationDeliveryLog {
  entries: NotificationDeliveryLogEntry[];
  windowDays: number;
  completedRetentionDays: number;
  deadLetterRetentionDays: number;
}

export interface NotificationTestResult {
  status?: string;
  message?: string;
  // True when the test was delivered but real alert delivery is paused by the
  // activation gate, so a successful test must not be read as proof that live
  // alerts are getting through.
  deliveryPaused?: boolean;
}

function apiRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' ? (value as Record<string, unknown>) : {};
}

function normalizeQueueHealthStatus(value: unknown): NotificationQueueHealthStatus {
  return value === 'healthy' || value === 'degraded' ? value : 'unavailable';
}

function nonNegativeCount(value: unknown): number | undefined {
  const normalized = finiteNumberOrUndefined(value);
  return normalized !== undefined && Number.isInteger(normalized) && normalized >= 0
    ? normalized
    : undefined;
}

const notificationFailureClasses: NotificationFailureClass[] = [
  'authentication',
  'rate_limited',
  'connectivity',
  'tls',
  'configuration',
  'rejected',
  'server_error',
  'unknown',
];

const notificationDeliveryOutcomes: NotificationDeliveryOutcome[] = [
  'sent',
  'retry',
  'failed',
  'dead_letter',
  'cancelled',
];

function normalizeDeliveryLogEntry(value: unknown): NotificationDeliveryLogEntry | undefined {
  const record = apiRecord(value);
  const notificationId = strictString(record.notificationId);
  const outcome = record.outcome;
  const timestamp = strictString(record.timestamp);
  if (
    !notificationId ||
    !timestamp ||
    !notificationDeliveryOutcomes.includes(outcome as NotificationDeliveryOutcome)
  ) {
    return undefined;
  }
  const failureClass = record.failureClass;
  const entry: NotificationDeliveryLogEntry = {
    notificationId,
    type: strictString(record.type),
    outcome: outcome as NotificationDeliveryOutcome,
    alertIds: stringArray(record.alertIds),
    alertCount: nonNegativeCount(record.alertCount) ?? 0,
    attempts: nonNegativeCount(record.attempts) ?? 0,
    success: strictBoolean(record.success),
    timestamp,
  };
  const followUp = notificationDeliveryFollowUps.find((value) => value === record.followUp);
  if (followUp) entry.followUp = followUp;
  const alerts = arrayOrEmpty<unknown>(record.alerts)
    .map(apiRecord)
    .map((alert) => ({
      id: strictString(alert.id),
      type: strictString(alert.type),
      resourceName: strictString(alert.resourceName),
    }))
    .filter((alert) => alert.id && alert.resourceName);
  if (alerts.length > 0) entry.alerts = alerts;
  const method = strictString(record.method);
  if (method) entry.method = method;
  const destinationId = strictString(record.destinationId);
  if (destinationId) entry.destinationId = destinationId;
  const errorMessage = strictString(record.errorMessage);
  if (errorMessage) entry.errorMessage = errorMessage;
  if (notificationFailureClasses.includes(failureClass as NotificationFailureClass)) {
    entry.failureClass = failureClass as NotificationFailureClass;
  }
  if (!entry.success) {
    entry.connectionIssue = notificationConnectionIssue(entry.failureClass, record.connectionIssue);
    if (entry.type === 'email' || entry.type === 'email_resolved') {
      entry.emailRefusal = notificationEmailRefusal(entry.failureClass, record.emailRefusal);
    }
  }
  return entry;
}

function normalizeFailureClassCounts(value: unknown): NotificationFailureClassCounts | undefined {
  const record = apiRecord(value);
  const counts = {} as NotificationFailureClassCounts;
  for (const failureClass of notificationFailureClasses) {
    const count = nonNegativeCount(record[failureClass]);
    if (count === undefined) return undefined;
    counts[failureClass] = count;
  }
  return counts;
}

export type RehearsalStatus =
  'not_started' | 'pending' | 'deferred' | 'passed' | 'failed' | 'suppressed' | 'unavailable';
export interface RehearsalOutcome {
  status: RehearsalStatus;
  reason: string;
  message: string;
  attempts: number;
  nextAt?: string;
  failureClass?: NotificationFailureClass;
  connectionIssue?: NotificationConnectionIssue;
  emailRefusal?: NotificationEmailRefusal;
  diagnostic?: string;
}
export interface DeliveryRehearsal {
  id: string;
  createdAt: string;
  recoveredAt?: string;
  level: 'info' | 'warning' | 'critical';
  tags: string[];
  policy: RehearsalOutcome;
  destinations: {
    id: string;
    name: string;
    firing: RehearsalOutcome;
    recovery: RehearsalOutcome;
  }[];
}
const rehearsalStatuses: RehearsalStatus[] = [
  'not_started',
  'pending',
  'deferred',
  'passed',
  'failed',
  'suppressed',
  'unavailable',
];
function rehearsalTime(value: unknown): string {
  const text = strictString(value);
  if (!text || !Number.isFinite(Date.parse(text)))
    throw new Error('Delivery rehearsal evidence is invalid.');
  return text;
}
function normalizeRehearsalOutcome(value: unknown): RehearsalOutcome {
  const row = apiRecord(value);
  const status = row.status as RehearsalStatus;
  const reason = strictString(row.reason);
  const message = strictString(row.message);
  const attempts = nonNegativeCount(row.attempts);
  if (!rehearsalStatuses.includes(status) || !reason || !message || attempts === undefined)
    throw new Error('Delivery rehearsal evidence is invalid.');
  const result: RehearsalOutcome = { status, reason, message, attempts };
  if (row.diagnostic !== undefined) {
    if (typeof row.diagnostic !== 'string')
      throw new Error('Delivery rehearsal evidence is invalid.');
    result.diagnostic = row.diagnostic;
  }
  if (row.nextAt !== undefined) result.nextAt = rehearsalTime(row.nextAt);
  if (row.failureClass !== undefined && row.failureClass !== '') {
    if (!notificationFailureClasses.includes(row.failureClass as NotificationFailureClass))
      throw new Error('Delivery rehearsal evidence is invalid.');
    result.failureClass = row.failureClass as NotificationFailureClass;
    if (status !== 'passed' && attempts > 0) {
      result.connectionIssue = notificationConnectionIssue(
        result.failureClass,
        row.connectionIssue,
      );
      if (reason === 'delivery_failed' || result.failureClass === 'connectivity') {
        result.emailRefusal = notificationEmailRefusal(result.failureClass, row.emailRefusal);
      }
    }
  }
  return result;
}
function normalizeDeliveryRehearsal(value: unknown): DeliveryRehearsal {
  const row = apiRecord(value);
  const id = strictString(row.id);
  const level = row.level as DeliveryRehearsal['level'];
  if (
    !id ||
    !['info', 'warning', 'critical'].includes(level) ||
    !Array.isArray(row.destinations) ||
    !Array.isArray(row.tags)
  )
    throw new Error('Delivery rehearsal evidence is invalid.');
  const destinations = arrayOrEmpty<unknown>(row.destinations).map((value) => {
    const destination = apiRecord(value);
    const id = strictString(destination.id),
      name = strictString(destination.name);
    if (!id || !name) throw new Error('Delivery rehearsal evidence is invalid.');
    return {
      id,
      name,
      firing: normalizeRehearsalOutcome(destination.firing),
      recovery: normalizeRehearsalOutcome(destination.recovery),
    };
  });
  if (
    new Set(destinations.map((row) => row.id)).size !== destinations.length ||
    row.tags.some((tag) => typeof tag !== 'string')
  )
    throw new Error('Delivery rehearsal evidence is invalid.');
  const result: DeliveryRehearsal = {
    id,
    level,
    createdAt: rehearsalTime(row.createdAt),
    tags: stringArray(row.tags),
    policy: normalizeRehearsalOutcome(row.policy),
    destinations,
  };
  if (row.recoveredAt !== undefined) result.recoveredAt = rehearsalTime(row.recoveredAt);
  return result;
}

export class NotificationsAPI {
  private static baseUrl = '/api/notifications';

  static async listRehearsals(options?: APIContextOptions): Promise<DeliveryRehearsal[]> {
    const payload = await apiFetchJSON<unknown>(`${this.baseUrl}/rehearsals`, options);
    if (!Array.isArray(payload)) throw new Error('Delivery rehearsal history is unavailable.');
    return arrayOrEmpty<unknown>(payload).map(normalizeDeliveryRehearsal);
  }
  static async getRehearsal(id: string, options?: APIContextOptions): Promise<DeliveryRehearsal> {
    return normalizeDeliveryRehearsal(
      await apiFetchJSON(`${this.baseUrl}/rehearsals/${encodeURIComponent(id)}`, options),
    );
  }
  static async startRehearsal(
    request: { id: string; level: DeliveryRehearsal['level']; tags: string[] },
    options?: APIContextOptions,
  ): Promise<DeliveryRehearsal> {
    return normalizeDeliveryRehearsal(
      await apiFetchJSON(`${this.baseUrl}/rehearsals`, {
        ...options,
        method: 'POST',
        body: JSON.stringify(request),
        retry: false,
      }),
    );
  }
  static async recoverRehearsal(
    id: string,
    options?: APIContextOptions,
  ): Promise<DeliveryRehearsal> {
    return normalizeDeliveryRehearsal(
      await apiFetchJSON(`${this.baseUrl}/rehearsals/${encodeURIComponent(id)}/recover`, {
        ...options,
        method: 'POST',
        retry: false,
      }),
    );
  }

  static async getAppriseConfig(options?: APIContextOptions): Promise<AppriseConfig> {
    return apiFetchJSON(`${this.baseUrl}/apprise`, options);
  }

  static async getHealth(options?: APIContextOptions): Promise<NotificationHealth> {
    const payload = await apiFetchJSON<Record<string, unknown>>(`${this.baseUrl}/health`, options);
    const queue = apiRecord(payload.queue);
    const pending = nonNegativeCount(queue.pending);
    const sending = nonNegativeCount(queue.sending);
    const sent = nonNegativeCount(queue.sent);
    const failed = nonNegativeCount(queue.failed);
    const deadLetter = nonNegativeCount(queue.dlq);
    const retrying = nonNegativeCount(queue.retrying) ?? 0;
    const attentionRequired = nonNegativeCount(queue.attention_required);
    const completedRetentionDays = nonNegativeCount(queue.completed_retention_days);
    const deadLetterRetentionDays = nonNegativeCount(queue.dead_letter_retention_days);
    const failureClasses7d = normalizeFailureClassCounts(queue.failure_classes_7d);
    const failureClassWindowDays = nonNegativeCount(queue.failure_class_window_days);
    const failureClassesAvailable = strictBoolean(queue.failure_classes_available);
    const reasonCodesAreValid =
      Array.isArray(queue.reason_codes) &&
      queue.reason_codes.every((reasonCode) => typeof reasonCode === 'string');
    const semanticsAreValid =
      queue.counts_are_retention_bounded === true && queue.terminal_failures_affect_health === true;
    const availableFieldsAreValid =
      pending !== undefined &&
      sending !== undefined &&
      sent !== undefined &&
      attentionRequired !== undefined &&
      completedRetentionDays !== undefined &&
      completedRetentionDays > 0 &&
      deadLetterRetentionDays !== undefined &&
      deadLetterRetentionDays > 0 &&
      failureClasses7d !== undefined &&
      failureClassWindowDays !== undefined &&
      failureClassWindowDays > 0 &&
      reasonCodesAreValid &&
      semanticsAreValid;
    const rawStatus = normalizeQueueHealthStatus(queue.status);
    const rawHealthy = typeof queue.healthy === 'boolean' ? queue.healthy : undefined;
    const problemCount =
      failed !== undefined && deadLetter !== undefined ? failed + deadLetter + retrying : undefined;
    const statusIsConsistent =
      rawStatus === 'unavailable' ||
      (rawStatus === 'healthy' &&
        availableFieldsAreValid &&
        rawHealthy === true &&
        problemCount === 0 &&
        attentionRequired === 0) ||
      (rawStatus === 'degraded' &&
        availableFieldsAreValid &&
        rawHealthy === false &&
        problemCount !== undefined &&
        problemCount > 0 &&
        attentionRequired === problemCount);
    const status = statusIsConsistent ? rawStatus : 'unavailable';

    const hasDestinationInventory =
      payload.email !== undefined &&
      payload.webhooks !== undefined &&
      payload.apprise !== undefined;
    let destinations: NotificationDestinationsHealth | undefined;
    if (hasDestinationInventory) {
      const email = apiRecord(payload.email);
      const webhooks = apiRecord(payload.webhooks);
      const apprise = apiRecord(payload.apprise);
      const anyUnavailable =
        email.status === 'unavailable' ||
        webhooks.status === 'unavailable' ||
        apprise.status === 'unavailable';
      const webhooksEnabled = nonNegativeCount(webhooks.enabled);
      if (
        !anyUnavailable &&
        typeof email.enabled === 'boolean' &&
        webhooksEnabled !== undefined &&
        typeof apprise.enabled === 'boolean'
      ) {
        destinations = {
          available: true,
          enabledCount: (email.enabled ? 1 : 0) + webhooksEnabled + (apprise.enabled ? 1 : 0),
        };
      } else {
        destinations = { available: false, enabledCount: 0 };
      }
    }

    return {
      overallHealthy: status === 'healthy' && strictBoolean(payload.overall_healthy),
      ...(destinations ? { destinations } : {}),
      queue: {
        pending: pending ?? 0,
        sending: sending ?? 0,
        sent: sent ?? 0,
        failed: failed ?? 0,
        deadLetter: deadLetter ?? 0,
        ...(retrying > 0 ? { retrying } : {}),
        healthy: status === 'healthy',
        status,
        attentionRequired: attentionRequired ?? 0,
        reasonCodes: stringArray(queue.reason_codes),
        completedRetentionDays: completedRetentionDays ?? 7,
        deadLetterRetentionDays: deadLetterRetentionDays ?? 30,
        countsAreRetentionBounded: strictBoolean(queue.counts_are_retention_bounded),
        retryAttemptsAffectHealth: strictBoolean(queue.retry_attempts_affect_health),
        terminalFailuresAffectHealth: strictBoolean(queue.terminal_failures_affect_health, true),
        failureClasses7d:
          failureClasses7d ??
          ({
            authentication: 0,
            rate_limited: 0,
            connectivity: 0,
            tls: 0,
            configuration: 0,
            rejected: 0,
            server_error: 0,
            unknown: 0,
          } satisfies NotificationFailureClassCounts),
        failureClassesAvailable,
        failureClassWindowDays: failureClassWindowDays ?? 7,
      },
    };
  }

  static async getDeliveryLog(
    limit?: number,
    options?: APIContextOptions,
  ): Promise<NotificationDeliveryLog> {
    const query = limit && limit > 0 ? `?limit=${limit}` : '';
    const payload = await apiFetchJSON<Record<string, unknown>>(
      `${this.baseUrl}/delivery-log${query}`,
      options,
    );
    const rawEntries = arrayOrEmpty<unknown>(payload.entries);
    const entries: NotificationDeliveryLogEntry[] = [];
    for (const rawEntry of rawEntries) {
      const entry = normalizeDeliveryLogEntry(rawEntry);
      if (entry) entries.push(entry);
    }
    const windowDays = nonNegativeCount(payload.window_days);
    const normalizedWindowDays = windowDays && windowDays > 0 ? windowDays : 7;
    const completedRetentionDays = nonNegativeCount(payload.completed_retention_days);
    const deadLetterRetentionDays = nonNegativeCount(payload.dead_letter_retention_days);
    return {
      entries,
      windowDays: normalizedWindowDays,
      // Older servers exposed only window_days plus the dead-letter window.
      // Preserve an honest seven-day completed-row fallback while accepting
      // their explicit 30-day dead-letter retention field.
      completedRetentionDays:
        completedRetentionDays && completedRetentionDays > 0
          ? completedRetentionDays
          : Math.min(normalizedWindowDays, 7),
      deadLetterRetentionDays:
        deadLetterRetentionDays && deadLetterRetentionDays > 0
          ? deadLetterRetentionDays
          : normalizedWindowDays,
    };
  }

  static async retryTerminalFailures(
    options?: APIContextOptions,
  ): Promise<NotificationTerminalFailureActionResult> {
    const payload = await apiFetchJSON<Record<string, unknown>>(
      `${this.baseUrl}/terminal-failures/retry`,
      { ...options, method: 'POST' },
    );
    return {
      success: strictBoolean(payload.success),
      affected: nonNegativeCount(payload.affected) ?? 0,
    };
  }

  static async dismissTerminalFailures(
    options?: APIContextOptions,
  ): Promise<NotificationTerminalFailureActionResult> {
    const payload = await apiFetchJSON<Record<string, unknown>>(
      `${this.baseUrl}/terminal-failures/dismiss`,
      { ...options, method: 'POST' },
    );
    return {
      success: strictBoolean(payload.success),
      affected: nonNegativeCount(payload.affected) ?? 0,
    };
  }

  static async updateAppriseConfig(
    config: AppriseConfig,
    options?: APIContextOptions,
  ): Promise<AppriseConfig> {
    return apiFetchJSON(`${this.baseUrl}/apprise`, {
      ...options,
      method: 'PUT',
      body: JSON.stringify(config),
    });
  }

  // Email configuration
  static async getEmailConfig(options?: APIContextOptions): Promise<EmailConfig> {
    const backendConfig = await apiFetchJSON<Record<string, unknown>>(
      `${this.baseUrl}/email`,
      options,
    );
    const port = finiteNumberOrUndefined(backendConfig.port);

    // Backend already returns fields with correct names (server, port)
    const config: EmailConfig = {
      enabled: strictBoolean(backendConfig.enabled),
      provider: strictString(backendConfig.provider),
      server: strictString(backendConfig.server),
      port: port ?? 587,
      username: strictString(backendConfig.username),
      password: strictString(backendConfig.password),
      hasPassword: strictBoolean(backendConfig.hasPassword),
      from: strictString(backendConfig.from),
      to: stringArray(backendConfig.to),
      tls: strictBoolean(backendConfig.tls),
      startTLS: strictBoolean(backendConfig.startTLS),
      rateLimit: finiteNumberOrUndefined(backendConfig.rateLimit),
    };
    if (Array.isArray(backendConfig.tagFilter)) {
      config.tagFilter = stringArray(backendConfig.tagFilter);
    }
    if (typeof backendConfig.tagFilterMode === 'string') {
      config.tagFilterMode = backendConfig.tagFilterMode === 'any' ? 'any' : 'all';
    }
    config.minimumSeverity = toNotificationMinimumSeverity(backendConfig.minimumSeverity);
    if (typeof backendConfig.subjectPrefix === 'string') {
      config.subjectPrefix = backendConfig.subjectPrefix;
    }
    if (typeof backendConfig.brandName === 'string') {
      config.brandName = backendConfig.brandName;
    }
    if (typeof backendConfig.footerNote === 'string') {
      config.footerNote = backendConfig.footerNote;
    }
    return config;
  }

  static async updateEmailConfig(
    config: EmailConfig,
    options?: APIContextOptions,
  ): Promise<{ success: boolean }> {
    // Backend expects fields with these names (server, port)
    const backendConfig: Record<string, unknown> = {
      enabled: config.enabled,
      server: config.server,
      port: config.port,
      username: config.username,
      password: config.password,
      from: config.from,
      to: config.to,
      tls: config.tls,
      startTLS: config.startTLS,
      provider: config.provider,
    };

    // Only include rateLimit if it's explicitly set
    if (config.rateLimit !== undefined) {
      backendConfig.rateLimit = config.rateLimit;
    }
    if (config.tagFilter !== undefined) {
      backendConfig.tagFilter = config.tagFilter;
    }
    if (config.tagFilterMode !== undefined) {
      backendConfig.tagFilterMode = config.tagFilterMode === 'any' ? 'any' : 'all';
    }
    if (config.minimumSeverity !== undefined) {
      backendConfig.minimumSeverity = toNotificationMinimumSeverity(config.minimumSeverity);
    }
    if (config.subjectPrefix !== undefined) {
      backendConfig.subjectPrefix = config.subjectPrefix;
    }
    if (config.brandName !== undefined) {
      backendConfig.brandName = config.brandName;
    }
    if (config.footerNote !== undefined) {
      backendConfig.footerNote = config.footerNote;
    }

    return apiFetchJSON(`${this.baseUrl}/email`, {
      ...options,
      method: 'PUT',
      body: JSON.stringify(backendConfig),
    });
  }

  // Webhook management
  static async getWebhooks(options?: APIContextOptions): Promise<Webhook[]> {
    const data = await apiFetchJSON<Webhook[] | null>(`${this.baseUrl}/webhooks`, options);
    return arrayOrEmpty<Webhook>(data);
  }

  static async createWebhook(
    webhook: Omit<Webhook, 'id'>,
    options?: APIContextOptions,
  ): Promise<Webhook> {
    return apiFetchJSON(`${this.baseUrl}/webhooks`, {
      ...options,
      method: 'POST',
      body: JSON.stringify(webhook),
    });
  }

  static async updateWebhook(
    id: string,
    webhook: Partial<Webhook>,
    options?: APIContextOptions,
  ): Promise<Webhook> {
    return apiFetchJSON(`${this.baseUrl}/webhooks/${encodeURIComponent(id)}`, {
      ...options,
      method: 'PUT',
      body: JSON.stringify(webhook),
    });
  }

  static async deleteWebhook(
    id: string,
    options?: APIContextOptions,
  ): Promise<{ success: boolean }> {
    return apiFetchJSON(`${this.baseUrl}/webhooks/${encodeURIComponent(id)}`, {
      ...options,
      method: 'DELETE',
    });
  }

  // Templates and providers
  static async getEmailProviders(): Promise<EmailProvider[]> {
    return apiFetchJSON(`${this.baseUrl}/email-providers`);
  }

  static async getWebhookTemplates(): Promise<WebhookTemplate[]> {
    return apiFetchJSON(`${this.baseUrl}/webhook-templates`);
  }

  // Testing
  static async testNotification(
    request: NotificationTestRequest,
    options?: APIContextOptions,
  ): Promise<NotificationTestResult> {
    const body: {
      method: string;
      config?: Record<string, unknown> | AppriseConfig;
      webhookId?: string;
    } = {
      method: request.type,
    };

    // Include config if provided for testing without saving
    if (request.config) {
      body.config = request.config;
    }

    // Include webhookId for webhook testing
    if (request.webhookId) {
      body.webhookId = request.webhookId;
    }

    return apiFetchJSON(`${this.baseUrl}/test`, {
      ...options,
      method: 'POST',
      body: JSON.stringify(body),
    });
  }

  static async testWebhook(
    webhook: Omit<Webhook, 'id'>,
    options?: APIContextOptions,
  ): Promise<{ success?: boolean; message?: string; deliveryPaused?: boolean }> {
    return apiFetchJSON(`${this.baseUrl}/webhooks/test`, {
      ...options,
      method: 'POST',
      body: JSON.stringify(webhook),
    });
  }
}
