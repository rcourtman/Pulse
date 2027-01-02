import type { EvidenceEnvelope, EvidencePermissions } from '@/types/operationalTrust';

export type RecoveryPlatform = string;
type RecoveryKind = 'snapshot' | 'backup' | 'other' | (string & {});
type RecoveryMode = 'snapshot' | 'local' | 'remote' | (string & {});
export type RecoveryOutcome =
  'success' | 'warning' | 'failed' | 'running' | 'unknown' | (string & {});

interface RecoveryExternalRef {
  type: string;
  namespace?: string;
  name?: string;
  uid?: string;
  id?: string;
  class?: string;
  extra?: Record<string, string>;
}

export interface RecoveryPointDisplay {
  itemLabel?: string;
  itemType?: string;
  isWorkload?: boolean;
  clusterLabel?: string;
  nodeHostLabel?: string;
  nodeAgentLabel?: string;
  namespaceLabel?: string;
  entityIdLabel?: string;
  repositoryLabel?: string;
  detailsSummary?: string;
}

// The backend display names the item label and type subjectLabel and
// subjectType. recoveryPlatformModel folds them onto itemLabel and itemType,
// so normalized points never carry them.
export interface RecoveryPointDisplayTransport extends RecoveryPointDisplay {
  subjectLabel?: string;
  subjectType?: string;
}

export interface RecoveryPoint {
  id: string;
  platform?: RecoveryPlatform;
  kind: RecoveryKind;
  mode: RecoveryMode;
  outcome: RecoveryOutcome;

  // Optional dimensions used for filtering and display.
  entityId?: string | null;
  cluster?: string | null;
  node?: string | null;
  namespace?: string | null;

  startedAt?: string | null;
  completedAt?: string | null;

  sizeBytes?: number | null;
  verified?: boolean | null;
  encrypted?: boolean | null;
  immutable?: boolean | null;

  itemResourceId?: string;
  repositoryResourceId?: string;
  providerScope?: string;
  evidence?: EvidenceEnvelope | null;
  itemRef?: RecoveryExternalRef | null;
  repositoryRef?: RecoveryExternalRef | null;
  details?: Record<string, unknown> | null;

  display?: RecoveryPointDisplay | null;
}

export interface RecoveryPointTransport extends RecoveryPoint {
  display?: RecoveryPointDisplayTransport | null;
  provider?: RecoveryPlatform;
  subjectResourceId?: string;
  subjectRef?: RecoveryExternalRef | null;
}

export interface RecoveryPointsResponse {
  data: RecoveryPoint[];
}

export interface RecoveryPointsTransportResponse {
  data: RecoveryPointTransport[];
}

export type ProtectionState = 'protected' | 'attention' | 'unprotected' | 'unknown' | 'excluded';
type ProtectionFreshness = 'current' | 'stale' | 'unknown';
type ProtectionVerification = 'verified' | 'unverified' | 'stale' | 'unknown';
type ProtectionCoverage = 'complete' | 'partial' | 'none' | 'unknown';
// Which posture rule decided the state. Absent on assessments stored before the
// server named reasons; a newer server may send a reason this build lacks.
type ProtectionReason =
  | 'recent-verified'
  | 'recent'
  | 'source-failed'
  | 'backup-future-dated'
  | 'stale'
  | 'verification-future-dated'
  | 'verification-overdue'
  | 'history-partial'
  | 'history-unreadable'
  | 'no-history'
  | 'snapshots-only'
  | 'no-backup'
  | 'excluded';
export type ProtectionHistoryCompleteness = 'complete' | 'partial' | 'unavailable' | 'unknown';

type ProtectionUnreadScopeKind = 'node' | 'storage' | 'datastore' | 'namespace';

// One part of a provider's backup history that its latest read could not
// reach: a PVE node or storage, or a PBS datastore or namespace.
export interface ProtectionUnreadScope {
  kind: ProtectionUnreadScopeKind;
  node?: string;
  storage?: string;
  namespace?: string;
  accessDenied?: boolean;
}

export interface ProtectionProviderState {
  provider: RecoveryPlatform;
  source: string;
  scope: string;
  jobState: RecoveryOutcome;
  historyCompleteness: ProtectionHistoryCompleteness;
  permissions: EvidencePermissions;
  lastAttemptAt?: string | null;
  lastSuccessAt?: string | null;
  lastVerifiedAt?: string | null;
  evidenceIds: string[];
  verificationExpected?: boolean;
  unreadScopes?: ProtectionUnreadScope[];
}

export interface ProtectionPosture {
  subjectResourceId: string;
  state: ProtectionState;
  lastAttemptAt?: string | null;
  lastSuccessfulPointAt?: string | null;
  lastVerifiedAt?: string | null;
  freshness: ProtectionFreshness;
  verification: ProtectionVerification;
  coverage: ProtectionCoverage;
  providerStates: ProtectionProviderState[];
  repositoryResourceIds: string[];
  evidenceIds: string[];
  reason?: ProtectionReason | (string & {});
  explanation: string;
  evaluatedAt: string;
  /** The workload's own backup age limit. Absent when the shared policy applied. */
  freshnessWindowSeconds?: number;
}

export interface ProtectionPosturePolicy {
  freshnessWindowSeconds: number;
  verificationWindowSeconds: number;
  requireVerification: boolean;
}

export interface ProtectionPosturesResponse {
  data: ProtectionPosture[];
  policy: ProtectionPosturePolicy;
}
