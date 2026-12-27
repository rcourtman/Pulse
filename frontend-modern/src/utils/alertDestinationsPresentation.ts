import { t } from '@/i18n';
import type { NotificationDeliveryLogEntry } from '@/api/notifications';
export const ALERT_DESTINATIONS_CONFIG_LOAD_ERROR =
  'Unable to load notification settings. Your existing configuration could not be retrieved.';
export const ALERT_DESTINATIONS_WEBHOOK_LOAD_ERROR = 'Unable to load webhook settings.';
export const ALERT_DESTINATIONS_LOAD_ERROR_RISK_NOTICE =
  'Destination details and controls stay hidden until saved settings can be read. Retry to check access.';
export const ALERT_DESTINATIONS_RETRY_LABEL = 'Retry';
export const ALERT_DESTINATIONS_RETRYING_LABEL = 'Retrying…';
export const ALERT_DESTINATIONS_ENABLED_LABEL = 'Enabled';
export const ALERT_DESTINATIONS_DISABLED_LABEL = 'Disabled';
export const ALERT_DESTINATION_MINIMUM_SEVERITY_LABEL = 'Minimum alert severity';
export const ALERT_DESTINATION_MINIMUM_SEVERITY_HELP =
  'Choose whether this destination receives informational alerts, warnings and critical incidents, warnings only, or critical incidents only. Warning alerts only excludes critical alerts, so a separate critical destination does not duplicate them. Recoveries follow the destination that received the original alert.';
export const ALERT_DESTINATION_ALL_SEVERITIES_LABEL = 'All alerts';
export const ALERT_DESTINATION_WARNING_AND_CRITICAL_LABEL = 'Warnings and critical alerts';
export const ALERT_DESTINATION_WARNING_ONLY_LABEL = 'Warning alerts only';
export const ALERT_DESTINATION_CRITICAL_ONLY_LABEL = 'Critical alerts only';
export const ALERT_DESTINATIONS_EMAIL_PANEL_TITLE = 'Email notifications';
export const ALERT_DESTINATIONS_EMAIL_PANEL_DESCRIPTION =
  'Configure SMTP delivery for alert emails.';
export const ALERT_DESTINATIONS_APPRISE_PANEL_TITLE = 'Apprise notifications';
export const ALERT_DESTINATIONS_APPRISE_PANEL_DESCRIPTION =
  'Relay grouped alerts through Apprise by using the CLI or a remote API.';
export const ALERT_DESTINATIONS_EMAIL_OFF_MESSAGE =
  'Off. Turn it on to send alerts by email through your SMTP server.';
export const ALERT_DESTINATIONS_APPRISE_OFF_MESSAGE =
  'Off. Turn it on to relay alerts through the Apprise CLI or an Apprise API server.';
export const ALERT_DESTINATIONS_APPRISE_TEST_LABEL = 'Send test';
export const ALERT_DESTINATIONS_APPRISE_TESTING_LABEL = 'Testing…';
export const ALERT_DESTINATIONS_APPRISE_MODE_LABEL = 'Delivery mode';
export const ALERT_DESTINATIONS_APPRISE_MODE_CLI_LABEL = 'Local Apprise CLI';
export const ALERT_DESTINATIONS_APPRISE_MODE_HTTP_LABEL = 'Remote Apprise API';
export const ALERT_DESTINATIONS_APPRISE_MODE_HELP =
  'Choose how Pulse should execute Apprise notifications.';
export const ALERT_DESTINATIONS_APPRISE_TARGETS_LABEL = 'Delivery targets';
export const ALERT_DESTINATIONS_APPRISE_TARGETS_PLACEHOLDER = `tgram://bot-token/-1001234567890:42
discord://token
mailto://alerts@example.com`;
export const ALERT_DESTINATIONS_APPRISE_TARGETS_HELP_CLI =
  'Enter one Apprise URL per line. Commas are also supported. For Telegram forum topics, append :topic to the chat ID.';
export const ALERT_DESTINATIONS_APPRISE_TARGETS_HELP_HTTP =
  'Optional: override the URLs defined on your Apprise API instance. Leave blank to use the server defaults.';
export const ALERT_DESTINATIONS_APPRISE_CLI_RUNTIME_HELP =
  'Pulse runs the apprise executable from the server PATH. Custom binary paths are not supported for security reasons.';
export const ALERT_DESTINATIONS_APPRISE_SERVER_URL_LABEL = 'Server URL';
export const ALERT_DESTINATIONS_APPRISE_SERVER_URL_PLACEHOLDER =
  'https://apprise-api.internal:8000';
export const ALERT_DESTINATIONS_APPRISE_SERVER_URL_HELP =
  'Point to an Apprise API endpoint such as https://host:8000.';
export const ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_LABEL = 'Config key (optional)';
export const ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_PLACEHOLDER = 'default';
export const ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_HELP =
  'Targets the /notify/<key> endpoint when provided.';
export const ALERT_DESTINATIONS_APPRISE_API_KEY_LABEL = 'API key';
export const ALERT_DESTINATIONS_APPRISE_API_KEY_PLACEHOLDER = 'Optional API key';
export const ALERT_DESTINATIONS_APPRISE_API_KEY_SAVED_PLACEHOLDER =
  'Saved. Leave blank to keep the current key';
export const ALERT_DESTINATIONS_APPRISE_API_KEY_HELP =
  'Included with each request when your Apprise API requires authentication.';
export const ALERT_DESTINATIONS_APPRISE_API_KEY_SAVED_HELP =
  'Saved. Changing the server URL or allowing self-signed certificates requires entering the API key again.';
export const ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_LABEL = 'API key header';
export const ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_PLACEHOLDER = 'X-API-KEY';
export const ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_HELP =
  'Defaults to X-API-KEY for Apprise API deployments.';
export const ALERT_DESTINATIONS_APPRISE_TLS_LABEL = 'TLS verification';
export const ALERT_DESTINATIONS_APPRISE_TLS_CHECKBOX_LABEL = 'Allow self-signed certificates';
export const ALERT_DESTINATIONS_APPRISE_TLS_HELP =
  'Enable only when the Apprise API uses a self-signed certificate.';
export const APPRISE_TIMEOUT_MIN_SECONDS = 5;
export const APPRISE_TIMEOUT_MAX_SECONDS = 120;
const APPRISE_TIMEOUT_DEFAULT_SECONDS = 15;
export const ALERT_DESTINATIONS_APPRISE_TIMEOUT_LABEL = 'Timeout (seconds)';
export const ALERT_DESTINATIONS_APPRISE_TIMEOUT_HELP =
  'Maximum time to wait for Apprise to respond (5–120 seconds, default 15).';
export const ALERT_DESTINATIONS_APPRISE_ENABLE_FOR_TEST_ERROR =
  'Enable Apprise notifications before sending a test.';
export const ALERT_DESTINATIONS_APPRISE_MISSING_TARGETS_ERROR =
  'Add at least one Apprise target to test CLI delivery.';
export const ALERT_DESTINATIONS_APPRISE_MISSING_SERVER_URL_ERROR =
  'Enter an Apprise API server URL to test API delivery.';
export const ALERT_DESTINATIONS_APPRISE_INVALID_SERVER_URL_ERROR =
  'Apprise server URL must start with http:// or https://.';
export const ALERT_DESTINATIONS_APPRISE_API_KEY_REENTRY_ERROR =
  'Changing the Apprise server URL or allowing self-signed certificates requires entering the API key again.';
const ALERT_DESTINATIONS_APPRISE_ONLY_DASH_TARGETS_ERROR =
  'Targets starting with "-" are discarded by Pulse for CLI security. Add a valid Apprise URL, or saving will disable Apprise.';
const ALERT_DESTINATIONS_APPRISE_SOME_DASH_TARGETS_WARNING =
  'Targets starting with "-" are discarded by Pulse for CLI security and will not receive alerts.';
export const ALERT_DESTINATIONS_EMAIL_TEST_SUCCESS = 'Test email sent. Check your inbox.';
export const ALERT_DESTINATIONS_EMAIL_TEST_FAILURE = 'Unable to send the test email.';
export const ALERT_DESTINATIONS_PUSH_PANEL_TITLE = 'Mobile push notifications';
export const ALERT_DESTINATIONS_PUSH_PANEL_DESCRIPTION =
  'Deliver alerts to your phone through the Pulse Mobile app.';
export const ALERT_DESTINATIONS_PUSH_READY_MESSAGE =
  'Alerts are pushed to Pulse Mobile devices paired with this instance until Pulse Mobile is retired on 31 March 2027. Manage pairing in Pulse Mobile settings.';
export const ALERT_DESTINATIONS_PUSH_MINIMUM_SEVERITY_HELP =
  'Choose whether phones receive warning and critical pushes or critical pushes only. Push copy stays private. Open Pulse Mobile for current alert state.';
export const ALERT_DESTINATIONS_PUSH_SETUP_LINK_LABEL = 'Open Pulse Mobile settings';
export const ALERT_DESTINATIONS_APPRISE_TEST_SUCCESS = 'Test Apprise notification sent.';
export const ALERT_DESTINATIONS_APPRISE_TEST_FAILURE = 'Unable to send the test notification.';
const ALERT_DESTINATIONS_DELIVERY_DEGRADED_TITLE = 'Notification delivery needs attention';
const ALERT_DESTINATIONS_DELIVERY_UNAVAILABLE_TITLE = 'Notification delivery status is unavailable';
const ALERT_DESTINATIONS_DELIVERY_REFRESH_LABEL = 'Refresh delivery status';
const ALERT_DESTINATIONS_DELIVERY_RETRY_LABEL = 'Retry retained deliveries';
const ALERT_DESTINATIONS_DELIVERY_RETRY_CONFIRM_LABEL = 'Confirm retry';
const ALERT_DESTINATIONS_DELIVERY_DISMISS_LABEL = 'Dismiss retained failures';
const ALERT_DESTINATIONS_DELIVERY_DISMISS_CONFIRM_LABEL = 'Confirm dismiss';
const ALERT_DESTINATIONS_DELIVERY_CONFIRM_CANCEL_LABEL = 'Cancel';
const ALERT_DESTINATIONS_DELIVERY_REVIEW_LABEL = 'Review delivery activity';

export function getAlertDestinationsConfigLoadError() {
  return ALERT_DESTINATIONS_CONFIG_LOAD_ERROR;
}

export function getAlertDestinationsWebhookLoadError() {
  return ALERT_DESTINATIONS_WEBHOOK_LOAD_ERROR;
}

export function getAlertDestinationsLoadErrorBanner(message: string) {
  return `${message} ${ALERT_DESTINATIONS_LOAD_ERROR_RISK_NOTICE}`;
}

export function getAlertDestinationsRetryLabel(isRetrying: boolean) {
  return isRetrying ? ALERT_DESTINATIONS_RETRYING_LABEL : ALERT_DESTINATIONS_RETRY_LABEL;
}

export function getAlertDestinationsStatusLabel(enabled: boolean) {
  return enabled ? ALERT_DESTINATIONS_ENABLED_LABEL : ALERT_DESTINATIONS_DISABLED_LABEL;
}

export function getAlertDestinationSeverityLabel(
  minimumSeverity: 'all' | 'warning' | 'warning-only' | 'critical',
) {
  if (minimumSeverity === 'critical') return ALERT_DESTINATION_CRITICAL_ONLY_LABEL;
  if (minimumSeverity === 'warning') return ALERT_DESTINATION_WARNING_AND_CRITICAL_LABEL;
  if (minimumSeverity === 'warning-only') return ALERT_DESTINATION_WARNING_ONLY_LABEL;
  return ALERT_DESTINATION_ALL_SEVERITIES_LABEL;
}

export function getAlertDestinationsAppriseTestLabel(isTesting: boolean) {
  return isTesting
    ? ALERT_DESTINATIONS_APPRISE_TESTING_LABEL
    : ALERT_DESTINATIONS_APPRISE_TEST_LABEL;
}

export function getAlertDestinationsAppriseTargetsHelp(mode: 'cli' | 'http') {
  return mode === 'http'
    ? ALERT_DESTINATIONS_APPRISE_TARGETS_HELP_HTTP
    : ALERT_DESTINATIONS_APPRISE_TARGETS_HELP_CLI;
}

export function getAlertDestinationsAppriseTestError(type: 'disabled' | 'missingTargets') {
  return type === 'disabled'
    ? ALERT_DESTINATIONS_APPRISE_ENABLE_FOR_TEST_ERROR
    : ALERT_DESTINATIONS_APPRISE_MISSING_TARGETS_ERROR;
}

export interface AlertAppriseServerUrlIssue {
  message: string;
  actionLabel?: string;
  suggestedUrl?: string;
}

export interface AlertAppriseServerUrlNotice {
  message: string;
  actionLabel?: string;
  suggestedUrl?: string;
}

const APPRISE_SCHEME_RE = /^[a-zA-Z][a-zA-Z\d+.-]*:/;
const APPRISE_HOST_PORT_PREFIX_RE = /^(?:[a-zA-Z\d.-]+|\[[0-9a-fA-F:]+\]):\d+(?:[/?#]|$)/;
const APPRISE_HTTP_SCHEME_RE = /^https?:\/\//i;
const APPRISE_NUMERIC_IPV4_RE = /^(?:\d{1,3}\.){3}\d{1,3}$/;
const APPRISE_IPV4_LINK_LOCAL_UNICAST_RE = /^169\.254\.\d{1,3}\.\d{1,3}$/;
const APPRISE_IPV4_LINK_LOCAL_MULTICAST_RE = /^224\.0\.0\.\d{1,3}$/;
const APPRISE_IPV6_LINK_LOCAL_UNICAST_RE = /^fe[89ab][0-9a-f]:/i;
const APPRISE_IPV6_LINK_LOCAL_MULTICAST_RE = /^ff[0-9a-f]2:/i;
const APPRISE_IPV6_MAPPED_UNSPECIFIED_RE = /^::ffff:(?:0\.0\.0\.0|0:0)$/i;
const APPRISE_IPV6_MAPPED_LINK_LOCAL_RE =
  /^::ffff:(?:169\.254\.\d{1,3}\.\d{1,3}|a9fe:[0-9a-f]{1,4}|224\.0\.0\.\d{1,3}|e000:[0-9a-f]{1,2})$/i;

function hasAppriseControlOrWhitespace(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if (code <= 0x20 || code === 0x7f || /\s/.test(value[i])) {
      return true;
    }
  }
  return false;
}

function hasAppriseAuthorityUserinfo(urlString: string): boolean {
  const schemeIdx = urlString.indexOf('://');
  if (schemeIdx === -1) return false;
  const rest = urlString.slice(schemeIdx + 3);
  const endIdx = rest.search(/[/?#]/);
  const authority = endIdx === -1 ? rest : rest.slice(0, endIdx);
  return authority.includes('@');
}

function isNumericAppriseIPHost(hostname: string): boolean {
  const host = hostname.replace(/^\[|\]$/g, '');
  return APPRISE_NUMERIC_IPV4_RE.test(host) || host.includes(':');
}

function parseAppriseOrigin(rawUrl: string): string | null {
  const trimmed = rawUrl.trim();
  if (!trimmed) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  if (parsed.username || parsed.password || hasAppriseAuthorityUserinfo(trimmed)) {
    return null;
  }
  const scheme = parsed.protocol.toLowerCase();
  if (scheme !== 'http:' && scheme !== 'https:') {
    return null;
  }
  if (!parsed.hostname) {
    return null;
  }
  const defaultPort = scheme === 'https:' ? '443' : '80';
  const port = parsed.port || defaultPort;
  return `${scheme}//${parsed.hostname.toLowerCase()}:${port}`;
}

function appriseServerUrlKeepsOrigin(savedUrl: string, requestedUrl: string): boolean {
  const saved = savedUrl.trim().replace(/\/+$/, '');
  const requested = requestedUrl.trim().replace(/\/+$/, '');
  if (!saved) return false;
  if (saved === requested) return true;
  const savedOrigin = parseAppriseOrigin(saved);
  const requestedOrigin = parseAppriseOrigin(requested);
  return savedOrigin !== null && requestedOrigin !== null && savedOrigin === requestedOrigin;
}

export function getAlertDestinationsAppriseServerUrlIssue(
  rawUrl: string,
  options: { required?: boolean } = {},
): AlertAppriseServerUrlIssue | null {
  const trimmed = rawUrl.trim();
  if (!trimmed) {
    return options.required
      ? { message: 'Enter an Apprise server URL to send HTTP notifications.' }
      : null;
  }

  if (hasAppriseControlOrWhitespace(trimmed)) {
    return {
      message: 'Apprise server URL cannot contain spaces or control characters.',
    };
  }

  if (!APPRISE_HTTP_SCHEME_RE.test(trimmed)) {
    const looksLikeHostWithoutScheme =
      (!APPRISE_SCHEME_RE.test(trimmed) || APPRISE_HOST_PORT_PREFIX_RE.test(trimmed)) &&
      !trimmed.startsWith('//');
    if (looksLikeHostWithoutScheme) {
      const candidateUrl = `https://${trimmed}`;
      try {
        const candidate = new URL(candidateUrl);
        const host = candidate.hostname;
        if (
          host &&
          !candidate.username &&
          !candidate.password &&
          !hasAppriseAuthorityUserinfo(candidateUrl) &&
          (host.includes('.') ||
            host === 'localhost' ||
            host.startsWith('[') ||
            Boolean(candidate.port))
        ) {
          return {
            message: ALERT_DESTINATIONS_APPRISE_INVALID_SERVER_URL_ERROR,
            actionLabel: 'Add https://',
            suggestedUrl: candidateUrl,
          };
        }
      } catch {
        // Fall through to generic scheme error.
      }
    }
    return {
      message: ALERT_DESTINATIONS_APPRISE_INVALID_SERVER_URL_ERROR,
    };
  }

  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return {
      message: 'Enter a valid http:// or https:// Apprise server URL.',
    };
  }

  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return {
      message: ALERT_DESTINATIONS_APPRISE_INVALID_SERVER_URL_ERROR,
    };
  }

  const host = parsed.hostname.toLowerCase();
  if (!host) {
    return {
      message: 'Apprise server URL must include a hostname.',
    };
  }

  if (parsed.username || parsed.password || hasAppriseAuthorityUserinfo(trimmed)) {
    return {
      message:
        'Remove credentials (user:pass@) from the Apprise server URL. Use the API key field instead.',
    };
  }

  const hasQuery = parsed.search.length > 1;
  const hasFragment = parsed.hash.length > 1;
  if (hasQuery || hasFragment) {
    const queryIdx = trimmed.indexOf('?');
    const hashIdx = trimmed.indexOf('#');
    const cutIndices = [queryIdx, hashIdx].filter((idx) => idx >= 0);
    const cutIndex = cutIndices.length > 0 ? Math.min(...cutIndices) : -1;
    const suggestedUrl = cutIndex > 0 ? trimmed.slice(0, cutIndex) : undefined;
    if (hasQuery && hasFragment) {
      return {
        message: 'Apprise server URL cannot include a query string or #fragment.',
        ...(suggestedUrl ? { actionLabel: 'Remove query & fragment', suggestedUrl } : {}),
      };
    }
    if (hasQuery) {
      return {
        message: 'Apprise server URL cannot include a query string.',
        ...(suggestedUrl ? { actionLabel: 'Remove query', suggestedUrl } : {}),
      };
    }
    return {
      message: 'Apprise server URL cannot include a #fragment.',
      ...(suggestedUrl ? { actionLabel: 'Remove fragment', suggestedUrl } : {}),
    };
  }

  const bareHost = host.replace(/^\[|\]$/g, '').replace(/\.+$/, '');
  if (
    bareHost === '0.0.0.0' ||
    bareHost === '::' ||
    APPRISE_IPV6_MAPPED_UNSPECIFIED_RE.test(bareHost)
  ) {
    return {
      message:
        'Apprise server URLs pointing to unspecified addresses (0.0.0.0 or ::) are not allowed.',
    };
  }

  if (
    APPRISE_IPV4_LINK_LOCAL_UNICAST_RE.test(bareHost) ||
    APPRISE_IPV4_LINK_LOCAL_MULTICAST_RE.test(bareHost) ||
    APPRISE_IPV6_LINK_LOCAL_UNICAST_RE.test(bareHost) ||
    APPRISE_IPV6_LINK_LOCAL_MULTICAST_RE.test(bareHost) ||
    APPRISE_IPV6_MAPPED_LINK_LOCAL_RE.test(bareHost)
  ) {
    return {
      message:
        'Apprise server URLs pointing to link-local addresses (169.254.x.x or fe80::) are not allowed.',
    };
  }

  if (bareHost === 'metadata.google.internal' || bareHost === 'metadata.goog') {
    return {
      message: 'Apprise server URLs pointing to cloud metadata endpoints are not allowed.',
    };
  }

  return null;
}

export function getAlertDestinationsAppriseServerUrlNotice(
  rawUrl: string,
  skipTlsVerify = false,
): AlertAppriseServerUrlNotice | null {
  const trimmed = rawUrl.trim();
  if (!trimmed || getAlertDestinationsAppriseServerUrlIssue(trimmed)) {
    return null;
  }

  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }

  let decodedPath = parsed.pathname;
  try {
    decodedPath = decodeURIComponent(parsed.pathname);
  } catch {
    // Keep raw pathname when percent-encoding is malformed.
  }
  const normalizedPath = decodedPath.replace(/\/+$/, '');
  if (/\/notify$/i.test(normalizedPath)) {
    const stripped = trimmed.replace(/(?:\/|%2f)notify(?:\/|%2f)*$/i, '');
    return {
      message:
        'Use the base Apprise server URL without /notify. Pulse appends /notify (or /notify/<config key>) automatically.',
      ...(stripped && stripped !== trimmed
        ? { actionLabel: 'Use base URL', suggestedUrl: stripped }
        : {}),
    };
  }
  if (/\/notify\/[^/]+$/i.test(normalizedPath)) {
    return {
      message:
        'Pulse appends /notify/<config key> automatically. Use only the base Apprise server URL here and set Config key below.',
    };
  }

  if (parsed.protocol === 'https:' && isNumericAppriseIPHost(parsed.hostname) && !skipTlsVerify) {
    return {
      message:
        'Using https:// with an IP address will fail TLS verification unless the server certificate includes that IP or self-signed certificates are allowed below.',
    };
  }

  return null;
}

export function getAlertDestinationsAppriseApiKeyIssue(config: {
  enabled?: boolean;
  mode: 'cli' | 'http';
  serverUrl: string;
  apiKey: string;
  hasApiKey: boolean;
  skipTlsVerify: boolean;
  savedServerUrl?: string;
  savedSkipTlsVerify?: boolean;
}): string | null {
  if (config.enabled === false || config.mode !== 'http') return null;
  if (!config.hasApiKey || config.apiKey.trim() !== '') return null;
  if (config.savedServerUrl === undefined) return null;

  const trimmedServerUrl = config.serverUrl.trim();
  if (!trimmedServerUrl || getAlertDestinationsAppriseServerUrlIssue(trimmedServerUrl)) {
    return null;
  }

  const tlsRelaxed = config.skipTlsVerify && config.savedSkipTlsVerify === false;
  const originChanged = !appriseServerUrlKeepsOrigin(config.savedServerUrl, trimmedServerUrl);
  if (tlsRelaxed || originChanged) {
    return ALERT_DESTINATIONS_APPRISE_API_KEY_REENTRY_ERROR;
  }
  return null;
}

export function isValidAppriseServerUrl(serverUrl: string) {
  return Boolean(serverUrl.trim()) && getAlertDestinationsAppriseServerUrlIssue(serverUrl) === null;
}

export function clampAppriseTimeoutSeconds(value: number) {
  if (!Number.isFinite(value)) {
    return APPRISE_TIMEOUT_DEFAULT_SECONDS;
  }
  return Math.min(
    APPRISE_TIMEOUT_MAX_SECONDS,
    Math.max(APPRISE_TIMEOUT_MIN_SECONDS, Math.trunc(value)),
  );
}

export function getAlertDestinationsAppriseTargetsNotice(config: {
  enabled: boolean;
  mode: 'cli' | 'http';
  targets: readonly string[];
}) {
  if (!config.enabled) return null;
  const dashTargets = config.targets.filter((target) => target.startsWith('-'));
  const validTargets = config.targets.filter((target) => !target.startsWith('-'));

  if (config.mode === 'cli') {
    if (validTargets.length === 0 && dashTargets.length > 0) {
      return ALERT_DESTINATIONS_APPRISE_ONLY_DASH_TARGETS_ERROR;
    }
    if (validTargets.length === 0) {
      return 'Add at least one delivery target URL to send Apprise notifications.';
    }
    if (dashTargets.length > 0) {
      return ALERT_DESTINATIONS_APPRISE_SOME_DASH_TARGETS_WARNING;
    }
    return null;
  }

  if (dashTargets.length > 0) {
    return ALERT_DESTINATIONS_APPRISE_SOME_DASH_TARGETS_WARNING;
  }
  return null;
}

export function getAlertDestinationsAppriseConfigNotice(config: {
  enabled: boolean;
  mode: 'cli' | 'http';
  targets: readonly string[];
  serverUrl: string;
}) {
  if (!config.enabled) return null;

  if (config.mode === 'cli') {
    return getAlertDestinationsAppriseTargetsNotice(config);
  }

  const serverUrlIssue = getAlertDestinationsAppriseServerUrlIssue(config.serverUrl, {
    required: true,
  });
  if (serverUrlIssue) {
    return serverUrlIssue.message;
  }
  return getAlertDestinationsAppriseTargetsNotice(config);
}

export function getAlertDestinationsAppriseValidationError(
  type: 'disabled' | 'missingTargets' | 'missingServerUrl' | 'invalidServerUrl',
) {
  if (type === 'missingServerUrl') {
    return ALERT_DESTINATIONS_APPRISE_MISSING_SERVER_URL_ERROR;
  }
  if (type === 'invalidServerUrl') {
    return ALERT_DESTINATIONS_APPRISE_INVALID_SERVER_URL_ERROR;
  }
  return getAlertDestinationsAppriseTestError(type);
}

export function getAlertDestinationsEmailTestSuccess() {
  return ALERT_DESTINATIONS_EMAIL_TEST_SUCCESS;
}

export function getAlertDestinationsEmailTestFailure() {
  return ALERT_DESTINATIONS_EMAIL_TEST_FAILURE;
}

export function getAlertDestinationsAppriseTestSuccess() {
  return ALERT_DESTINATIONS_APPRISE_TEST_SUCCESS;
}

export function getAlertDestinationsAppriseTestFailure() {
  return ALERT_DESTINATIONS_APPRISE_TEST_FAILURE;
}

export function getAlertDestinationsDeliveryHealthTitle(status: 'degraded' | 'unavailable') {
  return status === 'degraded'
    ? ALERT_DESTINATIONS_DELIVERY_DEGRADED_TITLE
    : ALERT_DESTINATIONS_DELIVERY_UNAVAILABLE_TITLE;
}

type AlertDestinationsDeliveryHealthInput = {
  status: 'degraded' | 'unavailable';
  failed: number;
  deadLetter: number;
  retrying?: number;
  completedRetentionDays: number;
  deadLetterRetentionDays: number;
  failureClasses7d?: Record<string, number>;
  failureClassesAvailable?: boolean;
  failureClassWindowDays?: number;
  storageUnsettled?: boolean;
  configurationUnavailable?: boolean;
  storageBootstrapUnavailable?: boolean;
  occurrenceUnavailable?: boolean;
  canReviewDeliveryActivity?: boolean;
};

type AlertDestinationsRetainedOutcomesInput = Pick<
  AlertDestinationsDeliveryHealthInput,
  'failed' | 'deadLetter' | 'retrying' | 'completedRetentionDays' | 'deadLetterRetentionDays'
>;

function getRetainedDeliveryOutcomes(input: AlertDestinationsRetainedOutcomesInput) {
  const outcomes: string[] = [];
  for (const [count, days] of [
    [input.failed, input.completedRetentionDays],
    [input.deadLetter, input.deadLetterRetentionDays],
  ] as const) {
    if (count > 0) {
      outcomes.push(
        `${count} failed ${count === 1 ? 'delivery' : 'deliveries'} retained for ${days} days`,
      );
    }
  }
  return outcomes.join(' and ') || 'A failed delivery';
}

const DELIVERY_FAILURE_CLASS_ORDER = [
  'authentication',
  'rate_limited',
  'connectivity',
  'tls',
  'configuration',
  'rejected',
  'server_error',
  'unknown',
] as const;

// Mirrors NotificationFailureClass.Retryable in
// internal/notifications/failure_class.go: these causes stop retrying as soon
// as they are recognised. Any other class, including one the frontend does not
// know yet, is retried by the backend.
const DELIVERY_FAILURE_CLASSES_NOT_RETRIED: ReadonlySet<string> = new Set([
  'authentication',
  'configuration',
  'rejected',
  'tls',
]);

export function isDeliveryFailureClassNotRetried(failureClass?: string): boolean {
  return Boolean(failureClass && DELIVERY_FAILURE_CLASSES_NOT_RETRIED.has(failureClass));
}

export function compareDeliveryFailureClasses(
  leftKey: string,
  leftCount: number,
  rightKey: string,
  rightCount: number,
): number {
  if (rightCount !== leftCount) return rightCount - leftCount;
  const rank = (key: string) => {
    const idx = DELIVERY_FAILURE_CLASS_ORDER.indexOf(
      key as (typeof DELIVERY_FAILURE_CLASS_ORDER)[number],
    );
    return idx === -1 ? DELIVERY_FAILURE_CLASS_ORDER.length : idx;
  };
  return rank(leftKey) - rank(rightKey);
}

// For prose that names a single cause, outside the tagged list.
const DELIVERY_FAILURE_NOT_RETRIED_SENTENCE =
  'Pulse does not retry these on its own, and retrying without a fix gets the same answer.';

export const ALERT_DESTINATIONS_DELIVERY_NOT_RETRIED_NOTE =
  'Pulse stops retrying causes marked Not retried as soon as it recognises them, because sending the same thing again gets the same answer. Fix the cause before you retry.';

// Mirrors "What each failure cause means" in docs/ALERTING.md. Like that
// section, the card says once, beside the list, which causes Pulse stops
// retrying (a Not retried tag plus ALERT_DESTINATIONS_DELIVERY_NOT_RETRIED_NOTE)
// rather than repeating it in every cause's hint.
const DELIVERY_FAILURE_CLASS_GUIDANCE: Record<string, string> = {
  authentication: 'Check destination credentials, tokens, and account permissions.',
  rate_limited:
    'The provider asked Pulse to slow down. Repeated tests and retries make this worse, so wait before retrying.',
  connectivity:
    'DNS, a firewall, a refused connection, or a timeout between Pulse and the destination. Test reachability from the Pulse server or container, not from your browser.',
  tls: 'Check certificate trust, expiry, and hostname, and that an https:// URL is not pointing at a plain HTTP server.',
  configuration:
    'Review the enabled destination configuration and required fields. Save the final https:// URL directly if a reverse proxy redirects http:// to https://. For a trusted private receiver, add its range under Allowed Private IP Ranges for Webhooks in Settings → System → Network.',
  rejected:
    'The destination answered but refused the message, such as an HTTP 400 or 404, or a mail server refusing a recipient. Check the URL path, recipient, and any custom payload template.',
  server_error:
    'Check the destination service status and server logs. Retry retained deliveries once the service is available.',
  unknown:
    'Pulse could not match these errors to a known cause. Read the error on each failed entry in Recent delivery activity below. An email whose final acceptance reply was lost may still have arrived, so check the inbox before retrying.',
};

export function getAlertDestinationsDeliveryRecoveryNote(retrying = 0) {
  const dismissal =
    retrying > 0
      ? 'Dismissing retained failures preserves delivery history. Other retries will continue.'
      : 'Dismiss retained failures to clear this warning without deleting delivery history.';
  return `Recent delivery activity below lists each failed delivery with its time, destination, alerts, and error. Retained deliveries keep the destination settings saved when they were queued, so editing a destination does not change them. After a fix, send a test, and retry only if the original deliveries should still be sent. ${dismissal} Otherwise Pulse removes expired records hourly after their retention limit. The first few retries of a delivery do not trigger this warning.`;
}

interface AlertDeliveryFailureBreakdownItem {
  failureClass: string;
  label: string;
  count: number;
  guidance: string;
  // True when Pulse stopped retrying this cause on its own.
  notRetried: boolean;
}

export interface AlertDeliveryQueueMetric {
  key: 'failed' | 'deadLetter' | 'pending' | 'sending' | 'sent';
  label: string;
  count: number;
  tone: 'danger' | 'warning' | 'info' | 'success';
}

export function getAlertDestinationsDeliveryFailureBreakdown(
  failureClasses7d?: Record<string, number>,
  failureClassesAvailable?: boolean,
): AlertDeliveryFailureBreakdownItem[] {
  if (!failureClassesAvailable || !failureClasses7d) return [];
  return Object.entries(failureClasses7d)
    .filter(([, count]) => Number.isFinite(count) && count > 0)
    .sort(([leftKey, leftCount], [rightKey, rightCount]) =>
      compareDeliveryFailureClasses(leftKey, leftCount, rightKey, rightCount),
    )
    .map(([failureClass, count]) => ({
      failureClass,
      label: getAlertDeliveryLogFailureClassLabel(failureClass),
      count,
      guidance:
        DELIVERY_FAILURE_CLASS_GUIDANCE[failureClass] ?? DELIVERY_FAILURE_CLASS_GUIDANCE.unknown,
      notRetried: isDeliveryFailureClassNotRetried(failureClass),
    }));
}

export function getAlertDestinationsDeliveryQueueMetrics(
  health: {
    failed: number;
    deadLetter: number;
    pending: number;
    sending: number;
    sent: number;
  },
  options?: { terminalOnly?: boolean },
): AlertDeliveryQueueMetric[] {
  const metrics: AlertDeliveryQueueMetric[] = [];
  if (health.failed > 0) {
    metrics.push({ key: 'failed', label: 'Failed', count: health.failed, tone: 'danger' });
  }
  if (health.deadLetter > 0) {
    metrics.push({
      key: 'deadLetter',
      label: 'Retries stopped',
      count: health.deadLetter,
      tone: 'danger',
    });
  }
  if (!options?.terminalOnly) {
    if (health.pending > 0) {
      metrics.push({ key: 'pending', label: 'Queued', count: health.pending, tone: 'warning' });
    }
    if (health.sending > 0) {
      metrics.push({ key: 'sending', label: 'Sending', count: health.sending, tone: 'info' });
    }
    if (health.sent > 0) {
      metrics.push({ key: 'sent', label: 'Sent', count: health.sent, tone: 'success' });
    }
  }
  return metrics;
}

function onlyAutomaticRetries(input: AlertDestinationsRetainedOutcomesInput) {
  return (input.retrying ?? 0) > 0 && input.failed + input.deadLetter === 0;
}

export function getAlertDestinationsDeliveryLeadSummary(
  input: AlertDestinationsRetainedOutcomesInput,
) {
  const retrying = input.retrying ?? 0;
  const stopped = input.failed + input.deadLetter;
  if (onlyAutomaticRetries(input)) {
    return `${retrying} ${retrying === 1 ? 'delivery has' : 'deliveries have'} failed repeatedly. Pulse is still trying.`;
  }
  const lead = `${getRetainedDeliveryOutcomes(input)}. Pulse has stopped retrying`;
  if (retrying === 0) return `${lead}.`;
  const retained = stopped === 1 ? 'this delivery' : 'these deliveries';
  const pending = retrying === 1 ? '1 other notification' : `${retrying} other notifications`;
  return `${lead} ${retained}. It is retrying ${pending}.`;
}

function getDominantDeliveryFailure(input: AlertDestinationsDeliveryHealthInput) {
  // The seven-day counts describe terminal failures. They cannot explain
  // a warning about deliveries that are still in the queue.
  if (onlyAutomaticRetries(input)) return undefined;
  const [dominant] = getAlertDestinationsDeliveryFailureBreakdown(
    input.failureClasses7d,
    input.failureClassesAvailable,
  );
  return dominant;
}

function getUnavailableDeliveryDescription(
  input: AlertDestinationsDeliveryHealthInput,
  summary: boolean,
) {
  const causes: string[] = [];
  if (input.storageBootstrapUnavailable) {
    causes.push(
      'Pulse cannot prepare saved notification delivery records. Check server storage and logs, then restart Pulse.',
    );
  } else if (input.configurationUnavailable) {
    causes.push(
      'Pulse could not load saved notification settings. Restore a configuration backup and restart Pulse.',
    );
  }
  if (input.storageBootstrapUnavailable || input.configurationUnavailable) {
    causes.push('Existing queued notifications are paused. New notifications are not queued.');
  }
  if (input.occurrenceUnavailable) {
    causes.push(
      'Pulse is waiting for a trustworthy current alert state before replaying retained notifications. Check alert state and server logs, then refresh delivery status.',
    );
  }
  if (input.storageUnsettled) {
    causes.push(
      'Pulse is waiting to save notification delivery records. Check server storage and logs, then refresh delivery status.',
    );
  }
  if (causes.length === 0) {
    causes.push(
      summary
        ? input.canReviewDeliveryActivity === false
          ? 'Pulse could not verify the notification queue. Ask an administrator with notification settings access to review notification delivery before relying on it.'
          : 'Pulse could not verify the notification queue. Review notification delivery before relying on it.'
        : 'Pulse could not verify the notification queue. Review the destination settings below and send a test before relying on delivery.',
    );
  }
  if (input.failed + input.deadLetter > 0) {
    causes.push(
      `${getRetainedDeliveryOutcomes(input)}. These failed deliveries remain available for retry or dismissal.`,
    );
  }
  return causes.join(' ');
}

function getFailureClassWindowDays(windowDays?: number) {
  return typeof windowDays === 'number' && Number.isFinite(windowDays) && windowDays > 0
    ? Math.trunc(windowDays)
    : 7;
}

export function getAlertDestinationsDeliveryHealthSummary(
  input: AlertDestinationsDeliveryHealthInput,
) {
  if (input.status === 'unavailable') {
    return getUnavailableDeliveryDescription(input, true);
  }

  const dominant = getDominantDeliveryFailure(input);
  const windowDays = getFailureClassWindowDays(input.failureClassWindowDays);
  const diagnosis = dominant
    ? ` Most common failure (${windowDays}d): ${dominant.label} (${dominant.count}).`
    : '';
  const followUp =
    input.canReviewDeliveryActivity === false
      ? 'An administrator with notification settings access can review delivery activity and retry or dismiss retained failures.'
      : 'Review delivery activity for timestamps, destinations, alerts, and errors.';
  return `${getAlertDestinationsDeliveryLeadSummary(input)}${diagnosis} ${followUp}`;
}

export function getAlertDestinationsDeliveryHealthDescription(
  input: AlertDestinationsDeliveryHealthInput,
) {
  if (input.status === 'unavailable') {
    return getUnavailableDeliveryDescription(input, false);
  }

  const lead = getAlertDestinationsDeliveryLeadSummary(input);
  if (onlyAutomaticRetries(input)) {
    return `${lead} In Recent delivery activity below, check the error beside each destination marked Retrying.`;
  }
  const dominant = getDominantDeliveryFailure(input);
  const windowDays = getFailureClassWindowDays(input.failureClassWindowDays);
  const diagnostic = dominant
    ? `Most common terminal failure (${windowDays}d): ${dominant.label} (${dominant.count}). ${dominant.guidance}${dominant.notRetried ? ` ${DELIVERY_FAILURE_NOT_RETRIED_SENTENCE}` : ''}`
    : 'Check each enabled destination and send a test.';
  return `${lead} ${diagnostic} ${getAlertDestinationsDeliveryRecoveryNote(input.retrying)}`;
}

export function getAlertDestinationsDeliveryRefreshLabel() {
  return ALERT_DESTINATIONS_DELIVERY_REFRESH_LABEL;
}

export function getAlertDestinationsDeliveryRetryLabel() {
  return ALERT_DESTINATIONS_DELIVERY_RETRY_LABEL;
}

export function getAlertDestinationsDeliveryRetryConfirmLabel() {
  return ALERT_DESTINATIONS_DELIVERY_RETRY_CONFIRM_LABEL;
}

export function getAlertDestinationsDeliveryDismissLabel() {
  return ALERT_DESTINATIONS_DELIVERY_DISMISS_LABEL;
}

export function getAlertDestinationsDeliveryDismissConfirmLabel() {
  return ALERT_DESTINATIONS_DELIVERY_DISMISS_CONFIRM_LABEL;
}

export function getAlertDestinationsDeliveryConfirmCancelLabel() {
  return ALERT_DESTINATIONS_DELIVERY_CONFIRM_CANCEL_LABEL;
}

export function getAlertDestinationsDeliveryReviewLabel() {
  return ALERT_DESTINATIONS_DELIVERY_REVIEW_LABEL;
}

export function getAlertDestinationsDeliveryRetryConfirmation(
  count: number,
  options?: { hasNotRetried?: boolean; hasRateLimited?: boolean },
) {
  const parts = [
    `Retry ${count} retained ${count === 1 ? 'delivery' : 'deliveries'} now? A destination that accepted an earlier attempt may receive a duplicate.`,
  ];
  if (options?.hasNotRetried) {
    parts.push(
      'Retained deliveries keep the settings saved when they were queued, so causes marked Not retried will fail again unless fixed outside Pulse. Dismiss them instead if you updated destination settings.',
    );
  }
  if (options?.hasRateLimited) {
    parts.push('Wait until provider rate limits clear before retrying rate-limited deliveries.');
  }
  return parts.join(' ');
}

export function getAlertDestinationsDeliveryDismissConfirmation(count: number, retrying = 0) {
  const outcome =
    retrying > 0
      ? 'Pulse will not resend the dismissed notifications. Other retries will continue.'
      : 'Pulse will clear the warning and will not retry them.';
  return `Dismiss ${count} retained ${count === 1 ? 'failure' : 'failures'}? ${outcome} Delivery history remains available.`;
}

// Shown instead of the plain test-success toast when the backend reports the
// test went out while real alert delivery is paused. Without this, a
// successful test is exactly how installs come to believe delivery works
// while every live alert is being suppressed.
const ALERT_DESTINATIONS_TEST_PAUSED_WARNING =
  'Test sent, but notification delivery is paused: real alerts are not being sent. Turn on delivery at the top of this page.';

export function getAlertDestinationsTestPausedWarning() {
  return ALERT_DESTINATIONS_TEST_PAUSED_WARNING;
}

const ALERT_DESTINATIONS_DELIVERY_LOG_TITLE = 'Recent delivery activity';
const ALERT_DESTINATIONS_DELIVERY_LOG_EMPTY = 'No alert deliveries were attempted in this window.';
const ALERT_DESTINATIONS_DELIVERY_LOG_UNAVAILABLE =
  'Pulse could not read the delivery log. Refresh to check delivery attempts.';

export function getAlertDestinationsHeldEventsUnavailable() {
  return 'Pulse could not read held or deferred notifications. Refresh to try again.';
}

export function getAlertDestinationsDeliveryLogLoading() {
  return 'Loading delivery attempts...';
}

export function getAlertDestinationsHeldEventsLoading() {
  return 'Loading held and deferred notifications...';
}

export function getAlertDestinationsDeliveryLogTitle() {
  return ALERT_DESTINATIONS_DELIVERY_LOG_TITLE;
}

// The test-send caveat matters: test messages skip the queue entirely, so a
// user who sends a test and then checks this log would otherwise read its
// absence as a delivery failure.
export function getAlertDestinationsDeliveryLogDescription() {
  return 'What Pulse sent and held back for real alerts. “Sent” is not confirmed receipt.';
}

export function getAlertDestinationsDeliveryLogHelp(
  completedRetentionDays: number,
  deadLetterRetentionDays: number,
) {
  return `“Sent” records a successful send by Pulse. Check the destination to confirm it arrived. Completed attempts are kept for ${completedRetentionDays} days, and deliveries Pulse has stopped retrying for ${deadLetterRetentionDays} days. Test sends skip the queue and are not listed here.`;
}

export function getAlertDestinationsDeliveryLogEmpty() {
  return ALERT_DESTINATIONS_DELIVERY_LOG_EMPTY;
}

export function getAlertDestinationsDeliveryLogUnavailable() {
  return ALERT_DESTINATIONS_DELIVERY_LOG_UNAVAILABLE;
}

type AlertDeliveryLogOutcome = 'sent' | 'retry' | 'failed' | 'dead_letter' | 'cancelled';

// One plain-language label per outcome. "Dead letter" is queue jargon; what a
// user needs to know is that Pulse stopped retrying.
export function getAlertDeliveryLogOutcomeLabel(
  outcome: AlertDeliveryLogOutcome,
  followUp?: NotificationDeliveryLogEntry['followUp'],
) {
  switch (followUp) {
    case 'sent':
      return 'Sent later';
    case 'cancelled':
      return 'Cancelled later';
    case 'retried':
      return 'Earlier attempt';
    case 'requeued':
      return 'Retry queued';
  }
  switch (outcome) {
    case 'sent':
      return 'Sent';
    case 'retry':
      return 'Retrying';
    case 'dead_letter':
      return 'Failed, retries stopped';
    case 'cancelled':
      return 'Cancelled';
    default:
      return 'Failed';
  }
}

export function getAlertDeliveryLogFailureClassLabel(failureClass: string) {
  const labels: Record<string, string> = {
    authentication: 'Authentication failure',
    rate_limited: 'Rate limited',
    connectivity: 'Connectivity failure',
    tls: 'TLS failure',
    configuration: 'Configuration problem',
    rejected: 'Rejected by destination',
    server_error: 'Destination server error',
    unknown: 'Unclassified failure',
  };
  return labels[failureClass] ?? labels.unknown;
}

export function getAlertDeliveryLogFailureClassGuidance(failureClass: string) {
  return DELIVERY_FAILURE_CLASS_GUIDANCE[failureClass] ?? DELIVERY_FAILURE_CLASS_GUIDANCE.unknown;
}

// A single failure can appear before the delivery health warning. Give the
// operator a first check alongside the attempt, even without a cause filter.
export function getAlertDeliveryLogNextStep(failureClass: string, type: string) {
  const email = type === 'email' || type === 'email_resolved';
  const apprise = type === 'apprise' || type === 'apprise_resolved';
  switch (failureClass) {
    case 'authentication':
      return 'Check the login, token and permissions for this destination.';
    case 'rate_limited':
      return 'Wait for the provider’s limit to reset before testing again.';
    case 'connectivity':
      if (apprise) {
        return 'Check the Apprise server or local command and the timeout. If a reply was lost, look for the message before retrying.';
      }
      return 'Check the address and port from the Pulse server. If a reply was lost, look for the message before retrying.';
    case 'tls':
      return 'Check that the certificate is trusted, current and matches the server name.';
    case 'configuration':
      return 'Check the address and required fields in the destination settings.';
    case 'rejected':
      return email
        ? 'Check the recipient address and the mail server’s message size limit.'
        : 'Check the destination URL, message format and size limit.';
    case 'server_error':
      if (apprise) {
        return 'Check the Apprise service and its targets. Some targets may already have the message.';
      }
      return 'Check whether the destination service is running and accepting messages.';
    default:
      return email
        ? 'Check the inbox before retrying. The email may have arrived.'
        : 'Check the destination for the message before retrying.';
  }
}

export type AlertDestinationTestStatus = 'success' | 'paused' | 'error';

export type AlertDestinationTestFailureClass =
  | 'authentication'
  | 'rate_limited'
  | 'connectivity'
  | 'tls'
  | 'configuration'
  | 'rejected'
  | 'server_error';

export interface AlertDestinationTestResult {
  status: AlertDestinationTestStatus;
  message: string;
  detail?: string;
  failureClass?: AlertDestinationTestFailureClass | null;
  staleAfterEdit?: boolean;
}

const EMAIL_STARTTLS_REFUSED = /STARTTLS failed: 5\d\d\b/i;

/** What to change after a failed test email, where the cause is known to be the email settings. */
export function getAlertEmailTestGuidance(result: AlertDestinationTestResult): string | undefined {
  if (!EMAIL_STARTTLS_REFUSED.test(`${result.message} ${result.detail ?? ''}`)) return undefined;
  return 'This mail server does not accept STARTTLS. Under Show advanced options, set Security to TLS/SSL if the server offers it. Choose None only for a server on a network you trust, because the message and password are then sent unencrypted.';
}

export const ALERT_DESTINATION_TEST_PASSED_LABEL = 'Test passed';
export const ALERT_DESTINATION_TEST_PAUSED_LABEL = 'Test sent, delivery paused';
export const ALERT_DESTINATION_TEST_FAILED_LABEL = 'Test failed';
export const ALERT_DESTINATION_TEST_STALE_NOTE =
  'Settings changed since this test. Send another test to verify.';
export const ALERT_DESTINATION_TEST_DETAILS_LABEL = 'Technical details';
export const ALERT_DESTINATION_TEST_DISMISS_LABEL = 'Dismiss';

const ACTIONABLE_TEST_FAILURE_CLASSES: ReadonlySet<AlertDestinationTestFailureClass> = new Set([
  'authentication',
  'rate_limited',
  'connectivity',
  'tls',
  'configuration',
  'rejected',
  'server_error',
]);

// Destination test failure classes come solely from the server's authoritative
// notification classifier (ClassifyNotificationFailureError / ClassFromHTTPStatus).
// Never infer classes in the browser from error prose; omit badges and guidance
// when the server returned "unknown" or omitted failureClass.
export function normalizeAlertDestinationTestFailureClass(
  failureClass?: unknown,
): AlertDestinationTestFailureClass | null {
  if (typeof failureClass !== 'string') return null;
  const normalized = failureClass.trim();
  return ACTIONABLE_TEST_FAILURE_CLASSES.has(normalized as AlertDestinationTestFailureClass)
    ? (normalized as AlertDestinationTestFailureClass)
    : null;
}

export function createAlertDestinationTestErrorResult(
  message: string,
  detail?: string,
  failureClass?: unknown,
): AlertDestinationTestResult {
  const trimmedMessage = message.trim() || 'Test notification failed.';
  const trimmedDetail = detail?.trim() || '';
  const distinctDetail =
    trimmedDetail && trimmedDetail !== trimmedMessage ? trimmedDetail : undefined;
  return {
    status: 'error',
    message: trimmedMessage,
    detail: distinctDetail,
    failureClass: normalizeAlertDestinationTestFailureClass(failureClass),
  };
}

export function markAlertDestinationTestResultEdited(
  current: AlertDestinationTestResult | null,
): AlertDestinationTestResult | null {
  if (!current) return null;
  if (current.status !== 'error') return null;
  if (current.staleAfterEdit) return current;
  return {
    ...current,
    staleAfterEdit: true,
  };
}

export type AlertDestinationsDeliveryPausedReason = 'detection_off' | 'not_activated' | 'snoozed';

export function getAlertDestinationsDeliveryPausedTitle() {
  return t('alerts.delivery.paused.title');
}

export function getAlertDestinationsDeliveryPausedActionLabel() {
  return t('alerts.delivery.paused.action');
}

export function getAlertDestinationsDeliverySetupLinkLabel() {
  return t('alerts.delivery.paused.setupLink');
}

// Describes why nothing will reach anyone. On the destinations tab the
// test-send caveat is deliberate: test messages bypass the delivery pause, so
// a successful test is not evidence that live alerts are getting through. The
// overview has no destinations below it; there the consequence is that nobody
// is told about the alerts listed on the page. With alerts switched off Pulse
// is not detecting anything new, so neither surface may claim it still is.
export function getAlertDestinationsDeliveryPausedDescription(
  reason: AlertDestinationsDeliveryPausedReason,
  surface: 'destinations' | 'overview' = 'destinations',
) {
  const detectionOff = reason === 'detection_off';
  const consequence =
    surface === 'overview'
      ? t(
          detectionOff
            ? 'alerts.delivery.paused.consequence.overviewDetectionOff'
            : 'alerts.delivery.paused.consequence.overview',
        )
      : t(
          detectionOff
            ? 'alerts.delivery.paused.consequence.destinationsDetectionOff'
            : 'alerts.delivery.paused.consequence.destinations',
        );
  const cause = detectionOff
    ? t('alerts.delivery.paused.reason.detectionOff')
    : reason === 'snoozed'
      ? t('alerts.delivery.paused.reason.snoozed')
      : t('alerts.delivery.paused.reason.notActivated');
  return `${cause} ${consequence}`;
}
