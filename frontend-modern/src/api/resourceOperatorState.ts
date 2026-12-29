import { apiFetchJSON, getOrgID, type APIContextOptions } from '@/utils/apiClient';
import {
  notifyResourceOperatorStateChanged,
  onResourceOperatorStateChanged,
  type ResourceOperatorStateChangeListener,
} from './resourceOperatorStateEvents';

export { onResourceOperatorStateChanged, type ResourceOperatorStateChangeListener };

export const getActiveOperatorStateOrgId = (): string => {
  try {
    return getOrgID() || 'default';
  } catch {
    return 'default';
  }
};

const resolveOperatorStateOrgId = (options?: APIContextOptions): string =>
  options?.expectedOrgID ?? getActiveOperatorStateOrgId();

/**
 * Operator-set per-resource intent. Mirrors the canonical Go shape from
 * `internal/unifiedresources/resource_operator_state.go` with explicit JSON
 * field names so the TS surface stays decoupled from the storage type's
 * evolution. See the patrol-intelligence and ai-runtime subsystem contracts
 * for the suppression / refusal semantics each field drives.
 */
export type ResourceCriticality = 'high' | 'medium' | 'low' | '';
export type ResourceMonitoringMode = 'normal' | 'expected_offline' | 'muted';
export type ResourceLifecycleState = 'active' | 'retired';
type MaintenanceScope = 'resource' | 'resource_and_descendants';

interface RecurringMaintenanceWindow {
  timezone: string;
  weekdays: string[];
  startMinute: number;
  endMinute: number;
}

interface AutoRemediationWindow {
  timezone: string;
  startMinute: number;
  endMinute: number;
}

interface AutoRemediationPolicy {
  enabled: boolean;
  /**
   * Nullable on the wire: rows persisted before the store normalized the
   * policy on read carry `"capabilityNames": null` (issue #1621). Treat
   * null the same as [].
   */
  capabilityNames: string[] | null;
  window?: AutoRemediationWindow;
}

export interface ResourceOperatorState {
  canonicalId: string;
  monitoringMode?: ResourceMonitoringMode;
  lifecycleState?: ResourceLifecycleState;
  /**
   * When true, new findings raised against this resource get
   * auto-acknowledged with reason=expected_behavior — Patrol stops
   * notifying about a resource the operator has marked
   * "intentionally offline" (e.g. a deprecated workload, dev environment
   * shut down on purpose, archived host).
   */
  intentionallyOffline: boolean;
  /**
   * When true, the action broker refuses to dispatch automated
   * remediation against this resource even with a valid approval and
   * matching plan hash. The refusal is persisted as a Failed audit
   * record with `resource_remediation_locked:` prefix on the error.
   */
  neverAutoRemediate: boolean;
  /** Optional narrowing policy; an empty policy inherits the tenant Patrol mode. */
  autoRemediationPolicy?: AutoRemediationPolicy;
  /**
   * Maintenance window — when present and `now` falls within it, all
   * new findings on this resource get auto-acknowledged with
   * reason=expected_behavior + cause=maintenance_window. Both start
   * and end must be set together (server validates).
   */
  maintenanceStartAt?: string;
  maintenanceEndAt?: string;
  maintenanceRecurrence?: RecurringMaintenanceWindow;
  maintenanceScope?: MaintenanceScope;
  maintenanceReason?: string;
  maintenanceWindowActive?: boolean;
  maintenanceActiveStartAt?: string;
  maintenanceActiveEndAt?: string;
  /**
   * Optional operator hint that affects finding sort order. One of
   * `'high' | 'medium' | 'low' | ''` (empty = default).
   */
  criticality?: ResourceCriticality;
  note?: string;
  setAt: string;
  setBy?: string;
}

interface ResourceOperatorStateLookup {
  configured: boolean;
  state?: ResourceOperatorState;
}

/**
 * The PUT body shape — same as the read model but with attribution
 * stripped because the server populates `setAt` and `setBy` from the
 * authenticated identity, ignoring any client-supplied values.
 */
export type ResourceOperatorStateInput = Omit<
  ResourceOperatorState,
  | 'canonicalId'
  | 'setAt'
  | 'setBy'
  | 'maintenanceWindowActive'
  | 'maintenanceActiveStartAt'
  | 'maintenanceActiveEndAt'
>;

const normalizeResourceOperatorState = (state: ResourceOperatorState): ResourceOperatorState => ({
  ...state,
  monitoringMode:
    state.monitoringMode || (state.intentionallyOffline ? 'expected_offline' : 'normal'),
  lifecycleState: state.lifecycleState || 'active',
  maintenanceScope: state.maintenanceScope || 'resource',
});

/**
 * Read the operator-set state for a resource. The lookup view represents an
 * unset record as a successful envelope so opening a newly discovered
 * resource does not generate a routine 404 in the browser. The 404 fallback
 * keeps the frontend compatible with an older server during a rolling update.
 */
export async function getResourceOperatorState(
  resourceId: string,
  options?: APIContextOptions,
): Promise<ResourceOperatorState | null> {
  try {
    const result = await apiFetchJSON<ResourceOperatorStateLookup | ResourceOperatorState>(
      `/api/resources/${encodeURIComponent(resourceId)}/operator-state?view=lookup`,
      options ? { ...options, cache: 'no-store' } : { cache: 'no-store' },
    );
    if ('configured' in result) {
      if (!result.configured || !result.state) return null;
      return normalizeResourceOperatorState(result.state);
    }
    // Rolling-update compatibility: a previous server returns the persisted
    // state directly when it exists.
    return normalizeResourceOperatorState(result);
  } catch (err) {
    // Previous servers express no saved state as 404
    // `{ error: 'operator_state_not_set', ... }`.
    if (
      err &&
      typeof err === 'object' &&
      'status' in err &&
      (err as { status: number }).status === 404
    ) {
      return null;
    }
    throw err;
  }
}

/**
 * Build a PUT payload that updates monitoring mode or lifecycle state while
 * preserving every unrelated persisted operator override.
 */
export function buildResourceOperatorStateInput(
  current: ResourceOperatorState | null | undefined,
  patch: { monitoringMode?: ResourceMonitoringMode; lifecycleState?: ResourceLifecycleState } = {},
): ResourceOperatorStateInput {
  const monitoringMode =
    patch.monitoringMode ??
    current?.monitoringMode ??
    (current?.intentionallyOffline ? 'expected_offline' : 'normal');
  return {
    monitoringMode,
    lifecycleState: patch.lifecycleState ?? current?.lifecycleState ?? 'active',
    intentionallyOffline: monitoringMode === 'expected_offline',
    neverAutoRemediate: current?.neverAutoRemediate ?? false,
    autoRemediationPolicy: current?.autoRemediationPolicy ?? {
      enabled: false,
      capabilityNames: [],
    },
    maintenanceStartAt: current?.maintenanceStartAt,
    maintenanceEndAt: current?.maintenanceEndAt,
    maintenanceRecurrence: current?.maintenanceRecurrence,
    maintenanceScope: current?.maintenanceScope ?? 'resource',
    maintenanceReason: current?.maintenanceReason,
    criticality: current?.criticality ?? '',
    note: current?.note,
  };
}

export function buildNormalMonitoringOperatorStateInput(
  current: ResourceOperatorState | null | undefined,
): ResourceOperatorStateInput {
  return {
    ...buildResourceOperatorStateInput(current, { monitoringMode: 'normal' }),
    monitoringMode: 'normal',
    intentionallyOffline: false,
  };
}

export interface ResourceOperatorMonitoringSummary {
  kind: 'muted' | 'expected_offline' | 'retired';
  badgeLabel: string;
  title: string;
  canQuickResume: boolean;
}

/**
 * Summarize a non-normal operator monitoring/lifecycle posture so tables and
 * policy inspectors surface muted, expected-offline, or retired resources
 * consistently without cluttering normally monitored resources.
 */
export function getResourceOperatorMonitoringSummary(
  state: ResourceOperatorState | null | undefined,
): ResourceOperatorMonitoringSummary | null {
  if (!state) return null;
  if (state.lifecycleState === 'retired') {
    return {
      kind: 'retired',
      badgeLabel: 'Retired',
      title: 'Retired from monitoring — alerts and Patrol attention are stopped.',
      canQuickResume: false,
    };
  }
  const mode = state.monitoringMode ?? (state.intentionallyOffline ? 'expected_offline' : 'normal');
  if (mode === 'muted') {
    return {
      kind: 'muted',
      badgeLabel: 'Alerts muted',
      title: 'Mute all attention is active — alerts and Patrol attention are stopped.',
      canQuickResume: true,
    };
  }
  if (mode === 'expected_offline') {
    return {
      kind: 'expected_offline',
      badgeLabel: 'Expected offline',
      title: 'Expected offline is active — availability alerts are suppressed.',
      canQuickResume: true,
    };
  }
  return null;
}

/**
 * Replace the operator-set state for a resource. The server populates
 * `setAt` and `setBy` server-side, so the input shape excludes them.
 * Returns the persisted record (read-after-write) so the caller can
 * see exactly what landed, including the attribution fields.
 */
export async function setResourceOperatorState(
  resourceId: string,
  state: ResourceOperatorStateInput,
  options?: APIContextOptions,
): Promise<ResourceOperatorState> {
  const persisted = await apiFetchJSON<ResourceOperatorState>(
    `/api/resources/${encodeURIComponent(resourceId)}/operator-state`,
    {
      ...options,
      method: 'PUT',
      body: JSON.stringify(state),
      headers: { 'Content-Type': 'application/json' },
    },
  );
  const normalized = normalizeResourceOperatorState(persisted);
  notifyResourceOperatorStateChanged(resourceId, normalized, resolveOperatorStateOrgId(options));
  return normalized;
}

/**
 * Remove any operator-set state for the resource. Idempotent — resolves
 * cleanly whether or not an entry was present.
 */
export async function clearResourceOperatorState(
  resourceId: string,
  options?: APIContextOptions,
): Promise<void> {
  await apiFetchJSON(
    `/api/resources/${encodeURIComponent(resourceId)}/operator-state`,
    options ? { ...options, method: 'DELETE' } : { method: 'DELETE' },
  );
  notifyResourceOperatorStateChanged(resourceId, null, resolveOperatorStateOrgId(options));
}
