import type { AppriseConfig, EmailConfig } from '@/api/notifications';
import { clampAppriseTimeoutSeconds } from '@/utils/alertDestinationsPresentation';

import {
  formatAppriseTargets,
  normalizeEmailConfigFromAPI,
  normalizeNotificationMinimumSeverity,
  parseAppriseTargets,
} from './helpers';
import type { UIAppriseConfig, UIEmailConfig } from './types';

export function normalizeAppriseConfig(
  config: Partial<AppriseConfig> | null | undefined,
  { commandLineAllowed = true }: { commandLineAllowed?: boolean } = {},
): UIAppriseConfig {
  // Start unconfigured organizations on the delivery mode they can save.
  const unused = !config?.enabled && !config?.targets?.length;
  return {
    enabled: config?.enabled ?? false,
    mode: config?.mode === 'http' || (!commandLineAllowed && unused) ? 'http' : 'cli',
    targetsText: formatAppriseTargets(config?.targets),
    cliPath: config?.cliPath || 'apprise',
    timeoutSeconds:
      typeof config?.timeoutSeconds === 'number' && config.timeoutSeconds > 0
        ? config.timeoutSeconds
        : 15,
    serverUrl: config?.serverUrl || '',
    configKey: config?.configKey || '',
    apiKey: config?.apiKey || '',
    apiKeyHeader: config?.apiKeyHeader || 'X-API-KEY',
    skipTlsVerify: Boolean(config?.skipTlsVerify),
    hasApiKey: Boolean(config?.hasApiKey || config?.apiKey),
    savedServerUrl: config?.serverUrl || '',
    savedSkipTlsVerify: Boolean(config?.skipTlsVerify),
    minimumSeverity: normalizeNotificationMinimumSeverity(config?.minimumSeverity),
  };
}

export function buildEmailConfigPayload(config: UIEmailConfig): EmailConfig {
  const payload: EmailConfig = {
    enabled: config.enabled,
    provider: config.provider.trim(),
    server: config.server.trim(),
    port: config.port,
    username: config.username.trim(),
    password: config.password,
    from: config.from.trim(),
    to: config.to.map((entry) => entry.trim()).filter((entry) => entry.length > 0),
    tls: config.tls,
    startTLS: config.startTLS,
    rateLimit: config.rateLimit,
  };
  if (config.tagFilter !== undefined) {
    payload.tagFilter = config.tagFilter;
  }
  if (config.tagFilterMode !== undefined) {
    payload.tagFilterMode = config.tagFilterMode === 'any' ? 'any' : 'all';
  }
  payload.minimumSeverity = normalizeNotificationMinimumSeverity(config.minimumSeverity);
  if (config.subjectPrefix !== undefined) {
    payload.subjectPrefix = config.subjectPrefix.trim();
  }
  if (config.brandName !== undefined) {
    payload.brandName = config.brandName.trim();
  }
  if (config.footerNote !== undefined) {
    payload.footerNote = config.footerNote.trim();
  }
  return payload;
}

export function buildAppriseConfigPayload(config: UIAppriseConfig): AppriseConfig {
  return {
    enabled: config.enabled,
    mode: config.mode,
    targets: parseAppriseTargets(config.targetsText),
    cliPath: config.cliPath?.trim() || 'apprise',
    timeoutSeconds: clampAppriseTimeoutSeconds(config.timeoutSeconds),
    serverUrl: (config.serverUrl || '').trim(),
    configKey: config.configKey.trim(),
    apiKey: (config.apiKey || '').trim(),
    apiKeyHeader: (config.apiKeyHeader || '').trim() || 'X-API-KEY',
    skipTlsVerify: config.skipTlsVerify,
    minimumSeverity: normalizeNotificationMinimumSeverity(config.minimumSeverity),
  } as AppriseConfig;
}

export { normalizeEmailConfigFromAPI };
