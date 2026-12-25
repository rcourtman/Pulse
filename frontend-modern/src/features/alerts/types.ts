import type { IncidentEvent } from '@/types/api';
import type { EmailConfig, NotificationMinimumSeverity } from '@/api/notifications';
import type { BackupAlertConfig, SnapshotAlertConfig } from '@/types/alerts';
import { ACTIONS_PATH } from '@/routing/resourceLinks';
export type { HysteresisThreshold } from '@/types/alerts';
export type AlertTab =
  'overview' | 'thresholds' | 'destinations' | 'schedule' | 'history' | 'actions';

export const ALERT_TAB_SEGMENTS: Record<AlertTab, string> = {
  overview: 'overview',
  thresholds: 'thresholds',
  destinations: 'notifications',
  schedule: 'schedule',
  history: 'history',
  actions: 'actions',
};

export const pathForTab = (
  tab: AlertTab,
  segments: Record<AlertTab, string> = ALERT_TAB_SEGMENTS,
): string => {
  // Actions is a section of Alerts that keeps its own address, so links to an
  // action from Patrol, Docker, MCP or a bookmark still open it.
  if (tab === 'actions') return ACTIONS_PATH;
  const segment = segments[tab];
  return segment ? `/alerts/${segment}` : '/alerts';
};

export const tabFromPath = (
  pathname: string,
  segments: Record<AlertTab, string> = ALERT_TAB_SEGMENTS,
): AlertTab => {
  const normalizedPath = pathname.replace(/\/+$/, '') || '/alerts';
  const parts = normalizedPath.split('/').filter(Boolean);

  if (parts[0] === ACTIONS_PATH.slice(1)) {
    return 'actions';
  }

  if (parts[0] !== 'alerts') {
    return 'overview';
  }

  const segment = parts[1] ?? '';
  if (!segment) {
    return 'overview';
  }

  const entry = (Object.entries(segments) as [AlertTab, string][]).find(
    ([, value]) => value === segment,
  );

  if (entry) {
    return entry[0];
  }

  if (segment === 'destinations') {
    return 'destinations';
  }

  if (segment === 'custom-rules') {
    return 'thresholds';
  }

  return 'overview';
};

export const INCIDENT_EVENT_TYPES = [
  'alert_fired',
  'alert_acknowledged',
  'alert_unacknowledged',
  'alert_snoozed',
  'alert_unsnoozed',
  'alert_resolved',
  'ai_analysis',
  'command',
  'runbook',
  'note',
] as const;

const INCIDENT_EVENT_LABELS: Record<(typeof INCIDENT_EVENT_TYPES)[number], string> = {
  alert_fired: 'Fired',
  alert_acknowledged: 'Ack',
  alert_unacknowledged: 'Unack',
  alert_snoozed: 'Snoozed',
  alert_unsnoozed: 'Resumed',
  alert_resolved: 'Resolved',
  ai_analysis: 'Patrol',
  command: 'Cmd',
  runbook: 'Runbook',
  note: 'Note',
};

// Override interface for both guests and nodes
export type OverrideType =
  | 'guest'
  | 'guestDisk'
  | 'agent'
  | 'agentDisk'
  | 'agentSensor'
  | 'storage'
  | 'pbs'
  | 'pmg'
  | 'kubernetesCluster'
  | 'kubernetesNode'
  | 'kubernetesNamespace'
  | 'kubernetesDeployment'
  | 'kubernetesPod'
  | 'truenasSystem'
  | 'truenasPool'
  | 'truenasDataset'
  | 'truenasDisk'
  | 'vmwareHost'
  | 'vmwareVm'
  | 'vmwareDatastore'
  | 'vmwareNetwork'
  | 'dockerHost'
  | 'dockerContainer';

export interface Override {
  id: string; // Full ID (e.g. "Main-node1-105" for guest, "node-node1" for node, "pbs-name" for PBS)
  name: string; // Display name
  type: OverrideType;
  resourceType?: string; // VM, Container, Node, Storage, or PBS
  vmid?: number; // Only for guests
  node?: string; // Node name (for guests and storage), undefined for nodes themselves
  instance?: string;
  disabled?: boolean; // Completely disable alerts for this guest/storage
  disableConnectivity?: boolean; // For nodes/agents - disable offline/connectivity alerts
  poweredOffSeverity?: 'warning' | 'critical';
  note?: string; // Operator's note on the override
  backup?: BackupAlertConfig;
  snapshot?: SnapshotAlertConfig;
  thresholds: {
    cpu?: number;
    memory?: number;
    disk?: number;
    diskRead?: number;
    diskWrite?: number;
    networkIn?: number;
    networkOut?: number;
    usage?: number; // For storage devices
    temperature?: number;
  };
}

// The editor offers only settings backed by the public email configuration.
// Normalization supplies concrete password/rate-limit values for form controls
// and retains the last saved SMTP destination metadata for re-entry checks.
export interface UIEmailConfig extends EmailConfig {
  password: string;
  rateLimit: number;
  hasPassword?: boolean;
  savedServer?: string;
  savedPort?: number;
  savedTls?: boolean;
  savedStartTLS?: boolean;
}

export interface UIAppriseConfig {
  enabled: boolean;
  mode: 'cli' | 'http';
  targetsText: string;
  cliPath: string;
  timeoutSeconds: number;
  serverUrl: string;
  configKey: string;
  apiKey: string;
  apiKeyHeader: string;
  skipTlsVerify: boolean;
  hasApiKey: boolean;
  savedServerUrl?: string;
  savedSkipTlsVerify?: boolean;
  minimumSeverity?: NotificationMinimumSeverity;
}

export interface QuietHoursConfig {
  enabled: boolean;
  start: string;
  end: string;
  timezone: string;
  days: Record<string, boolean>;
  suppress: {
    performance: boolean;
    storage: boolean;
    offline: boolean;
  };
}

export interface CooldownConfig {
  enabled: boolean;
  minutes: number;
  maxAlerts: number;
}

export interface GroupingConfig {
  enabled: boolean;
  window: number;
  byNode?: boolean;
  byGuest?: boolean;
}

export type NotificationDeliveryTarget = 'email' | 'webhook' | 'apprise' | 'all';
export type EscalationNotifyTarget = NotificationDeliveryTarget;
type EscalationDestinationKind = Exclude<NotificationDeliveryTarget, 'all'>;

export interface EscalationDestination {
  id: string;
  label: string;
  kind: EscalationDestinationKind;
  enabled: boolean;
}

export interface EscalationLevel {
  after: number;
  notify: EscalationNotifyTarget;
  destinationIds?: string[];
}

export interface EscalationConfig {
  enabled: boolean;
  levels: EscalationLevel[];
  repeatCritical: boolean;
  repeatEvery: number;
}

export const COOLDOWN_MIN_MINUTES = 5;
export const COOLDOWN_MAX_MINUTES = 120;
export const COOLDOWN_DEFAULT_MINUTES = 60;
export const MAX_ALERTS_MIN = 1;
export const MAX_ALERTS_MAX = 10;
export const MAX_ALERTS_DEFAULT = 10; // Keep in sync with internal/alerts/default_config.go
export const GROUPING_WINDOW_DEFAULT_SECONDS = 30; // Keep in sync with backend default in internal/alerts/alerts.go
export const GROUPING_WINDOW_DEFAULT_MINUTES = GROUPING_WINDOW_DEFAULT_SECONDS / 60;

export const clampCooldownMinutes = (value?: number): number => {
  const numericValue = typeof value === 'number' ? value : Number.NaN;
  if (!Number.isFinite(numericValue)) {
    return COOLDOWN_MIN_MINUTES;
  }
  return Math.min(COOLDOWN_MAX_MINUTES, Math.max(COOLDOWN_MIN_MINUTES, numericValue));
};

export const fallbackCooldownMinutes = (value?: number): number => {
  const numericValue = typeof value === 'number' ? value : Number.NaN;
  if (!Number.isFinite(numericValue) || numericValue <= 0) {
    return COOLDOWN_DEFAULT_MINUTES;
  }
  return clampCooldownMinutes(numericValue);
};

export const filterIncidentEvents = (
  events: IncidentEvent[] | undefined,
  filters: Set<string>,
): IncidentEvent[] => {
  if (!events || events.length === 0) {
    return [];
  }
  if (filters.size === INCIDENT_EVENT_TYPES.length) {
    return events;
  }
  if (filters.size === 0) {
    return [];
  }
  return events.filter((event) => filters.has(event.type));
};

interface IncidentEventSummary {
  type: string;
  label: string;
  count: number;
}

export const summarizeIncidentEvents = (
  events: IncidentEvent[] | undefined,
): IncidentEventSummary[] => {
  if (!events || events.length === 0) {
    return [];
  }

  const counts = new Map<string, number>();
  const unknownTypes: string[] = [];

  events.forEach((event) => {
    counts.set(event.type, (counts.get(event.type) ?? 0) + 1);
    if (
      !Object.prototype.hasOwnProperty.call(INCIDENT_EVENT_LABELS, event.type) &&
      !unknownTypes.includes(event.type)
    ) {
      unknownTypes.push(event.type);
    }
  });

  const knownSummary = INCIDENT_EVENT_TYPES.flatMap((type) => {
    const count = counts.get(type);
    if (!count) {
      return [];
    }
    return [{ type, label: INCIDENT_EVENT_LABELS[type], count }];
  });

  const unknownSummary = unknownTypes.map((type) => ({
    type,
    label: type,
    count: counts.get(type) ?? 0,
  }));

  return [...knownSummary, ...unknownSummary];
};
