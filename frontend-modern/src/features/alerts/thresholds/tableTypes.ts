import type { ResourcePolicy } from '@/types/resource';
import type { BackupAlertConfig, SnapshotAlertConfig } from '@/types/alerts';
import type { AlertResourceThresholdMap } from '@/components/Alerts/alertResourceTableModel';

export type ThresholdsActiveTab =
  'proxmox' | 'docker' | 'kubernetes' | 'truenas' | 'vmware' | 'systems';

export interface Resource {
  id: string;
  overrideIdCandidates?: string[];
  overrideStorageId?: string;
  /** Resource IDs this row's alerts are raised on (getUnifiedResourceAlertResourceIds); `id` when unset. */
  alertResourceIds?: string[];
  name: string;
  displayName?: string;
  policy?: ResourcePolicy;
  aiSafeSummary?: string;
  rawName?: string;
  /** Tells this row from others with its name: shown beside the name, part of its label. */
  qualifier?: string;
  node?: string;
  instance?: string;
  host?: string;
  type?: string;
  resourceType?: string;
  subtitle?: string;
  /** Explanation beside a non-current reading; not threshold or alert state. */
  readingMessage?: string;
  linkedMachine?: boolean;
  /** A Machine may need its own enabled switch to supersede a disabled node. */
  linkedNodeDisabled?: boolean;
  linkedNodeOfflineDisabled?: boolean;
  thresholds?: AlertResourceThresholdMap;
  defaults?: AlertResourceThresholdMap;
  /** Defaults are display-only (no inherited policy), so an Off value is no override. */
  presentationDefaults?: boolean;
  disabled?: boolean;
  disableConnectivity?: boolean;
  poweredOffSeverity?: 'warning' | 'critical';
  hasOverride?: boolean;
  /** A Proxmox guest tagged pulse-relaxed; the alert engine raises its CPU/memory/disk triggers. */
  pulseRelaxed?: boolean;
  status?: string;
  vmid?: number;
  cpu?: number;
  memory?: number;
  uptime?: number;
  clusterName?: string;
  isClusterMember?: boolean;
  delaySeconds?: number;
  isEnabled?: boolean;
  toggleEnabled?: () => void;
  toggleTitleEnabled?: string;
  toggleTitleDisabled?: string;
  editable?: boolean;
  note?: string;
  backup?: ({ enabled?: boolean } & Partial<BackupAlertConfig>) | undefined;
  snapshot?: ({ enabled?: boolean } & Partial<SnapshotAlertConfig>) | undefined;
  [key: string]: unknown;
}

export interface GroupHeaderMeta {
  type?: 'agent' | 'node' | 'default';
  displayName?: string;
  rawName?: string;
  qualifier?: string;
  host?: string;
  status?: string;
  clusterName?: string;
  isClusterMember?: boolean;
}
