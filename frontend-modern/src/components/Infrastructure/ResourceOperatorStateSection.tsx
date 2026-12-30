import { Component, For, Show, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import { Button } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { Toggle } from '@/components/shared/Toggle';
import { FormSelect } from '@/components/shared/FormSelect';
import { FormTextarea } from '@/components/shared/FormTextarea';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import {
  type ResourceCriticality,
  type ResourceLifecycleState,
  type ResourceMonitoringMode,
  type ResourceOperatorState,
  type ResourceOperatorStateInput,
  clearResourceOperatorState,
  getActiveOperatorStateOrgId,
  getResourceOperatorState,
  setResourceOperatorState,
} from '@/api/resourceOperatorState';
import { onResourceOperatorStateChanged } from '@/api/resourceOperatorStateEvents';
import { createNonSuspendingQuery } from '@/hooks/createNonSuspendingQuery';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanEditOperatorStateRemediation } from '@/stores/sessionSettingsCapabilities';
import { getAPIReadAccessErrorMessage } from '@/utils/apiAccessError';
import { formatRelativeTime } from '@/utils/format';
import { getServerNow, useRelativeTimeNow } from '@/utils/relativeTimeClock';
import type { ResourceCapability } from '@/types/resource';
import { describeResourceInventoryOwnership } from '@/utils/resourceMonitoringPolicy';

/**
 * ResourceOperatorStateSection surfaces the operator-set per-resource
 * intent (`/api/resources/{id}/operator-state`) on the resource detail
 * drawer so operators can:
 *   - Mark a resource as intentionally offline (suppress
 *     "X is offline" findings)
 *   - Lock the resource against automated remediation (action broker
 *     refuses dispatch with resource_remediation_locked:)
 *   - Schedule a maintenance window during which all findings on the
 *     resource have their alert and Patrol attention paused
 *
 * The section stays compact and out of the way until the operator has
 * something to say about the resource — fresh-install resources see a
 * collapsed "Operator overrides" hint with no toggles in the active
 * state.
 */
interface ResourceOperatorStateSectionProps {
  resourceId: string;
  resourceType?: string;
  platformType?: string;
  capabilities?: ResourceCapability[];
}

export const ResourceOperatorStateSection: Component<ResourceOperatorStateSectionProps> = (
  props,
) => {
  const now = useRelativeTimeNow();
  // Mirror the backend monitoring:write + read-only demo gate so kiosk tokens
  // and read-only sessions inspect persisted overrides without 403-failing forms.
  const canEdit = () => !presentationPolicyIsReadOnly() && sessionCanWriteMonitoringMetadata();
  // Mirror backend SetOperatorStateRemediationAuthority: browser/proxy sessions
  // need actionApprove to change lifecycle, remediation lock, or automatic-action
  // limits (or DELETE when any of them is non-default), while API tokens keep
  // monitoring:write.
  const canEditRemediation = () => canEdit() && sessionCanEditOperatorStateRemediation();
  // Fetch the persisted state via the non-suspending helper so the
  // drawer's parent Suspense boundary does not flicker the page-level
  // fallback while operator-state is in flight. null means "no entry"
  // (the default no-state posture); load errors stay surfaced in
  // query.error() so a failed read never falls back to empty defaults
  // that could overwrite unseen server overrides on PUT.
  let disposed = false;
  let scopeVersion = 0;
  const isCurrentScope = (version: number, org: string, resourceId: string) =>
    !disposed &&
    version === scopeVersion &&
    getActiveOperatorStateOrgId() === org &&
    props.resourceId === resourceId;
  const query = createNonSuspendingQuery<ResourceOperatorState | null, string>({
    source: () => props.resourceId || null,
    fetcher: (id: string, signal: AbortSignal) =>
      getResourceOperatorState(id, { expectedOrgID: getActiveOperatorStateOrgId(), signal }),
    initialValue: null,
    retainPreviousValueOnSourceChange: false,
    cacheKey: (id: string) => `resource-operator-state:${id}`,
  });
  const persisted = query.value;
  const loadError = () => query.error();

  // Local edit state, hydrated from the persisted record. Operators can
  // toggle either flag and the section dirty-tracks until they hit Save
  // or Discard.
  const [monitoringMode, setMonitoringMode] = createSignal<ResourceMonitoringMode>('normal');
  const [lifecycleState, setLifecycleState] = createSignal<ResourceLifecycleState>('active');
  const [neverAutoRemediate, setNeverAutoRemediate] = createSignal(false);
  const [criticality, setCriticality] = createSignal<ResourceCriticality>('');
  const [note, setNote] = createSignal('');
  const [saving, setSaving] = createSignal(false);
  const [confirmingLock, setConfirmingLock] = createSignal(false);
  const [confirmingClear, setConfirmingClear] = createSignal(false);
  const [autoRemediationEnabled, setAutoRemediationEnabled] = createSignal(false);
  const [autoCapabilities, setAutoCapabilities] = createSignal<string[]>([]);
  const [autoWindowEnabled, setAutoWindowEnabled] = createSignal(false);
  const [autoWindowStart, setAutoWindowStart] = createSignal('00:00');
  const [autoWindowEnd, setAutoWindowEnd] = createSignal('23:59');
  const [autoWindowTimezone, setAutoWindowTimezone] = createSignal('UTC');

  createEffect(() => {
    props.resourceId;
    ++scopeVersion;
    setSaving(false);
  });

  onCleanup(
    eventBus.on('org_switched', () => {
      ++scopeVersion;
      setSaving(false);
      setConfirmingLock(false);
      setConfirmingClear(false);
      setSchedulerOpen(false);
    }),
  );

  onCleanup(() => {
    disposed = true;
    ++scopeVersion;
  });

  onCleanup(
    onResourceOperatorStateChanged((changedResourceId, _nextState, eventOrgId) => {
      if (
        (eventOrgId && eventOrgId !== getActiveOperatorStateOrgId()) ||
        changedResourceId !== props.resourceId ||
        saving()
      ) {
        return;
      }
      void query.refetch();
    }),
  );

  // Until the saved overrides arrive the form shows defaults. Saving those
  // would wipe a maintenance window or lock nobody has seen yet.
  const controlsDisabled = () => saving() || !query.resolvedOnce();

  const eligibleAutoCapabilities = createMemo(() =>
    (props.capabilities ?? []).filter(
      (capability) => capability.autoAuthorization && capability.autoAuthorization !== 'never',
    ),
  );
  const inventoryOwnership = createMemo(() =>
    describeResourceInventoryOwnership(props.resourceType, props.platformType),
  );

  const minuteToTime = (minute: number): string => {
    const normalized = Math.max(0, Math.min(1439, minute));
    return `${String(Math.floor(normalized / 60)).padStart(2, '0')}:${String(normalized % 60).padStart(2, '0')}`;
  };

  const parseTimeToMinute = (value: string): number | null => {
    const match = /^(\d{2}):(\d{2})$/.exec(value.trim());
    if (!match) return null;
    const hours = Number(match[1]);
    const minutes = Number(match[2]);
    if (hours < 0 || hours > 23 || minutes < 0 || minutes > 59) return null;
    return hours * 60 + minutes;
  };

  const FOCUS_RING = 'focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500';
  const INPUT_FOCUS = 'focus:outline-hidden focus:ring-1 focus:ring-blue-400';

  const capabilityDisplayName = (name: string): string =>
    name
      .split('_')
      .filter(Boolean)
      .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
      .join(' ');

  // Maintenance-window scheduler state. The form is closed by default;
  // `Schedule maintenance window` opens it pre-filled with sensible
  // defaults (start = now, end = +1h). Datetime-local inputs use the
  // browser's local timezone display but the API exchanges ISO 8601
  // (UTC offset preserved) — formatLocalForInput / parseLocalFromInput
  // handle the conversion.
  const [schedulerOpen, setSchedulerOpen] = createSignal(false);
  const [scheduleKind, setScheduleKind] = createSignal<'once' | 'recurring'>('once');
  const [scheduleStart, setScheduleStart] = createSignal('');
  const [scheduleEnd, setScheduleEnd] = createSignal('');
  const [scheduleWeekdays, setScheduleWeekdays] = createSignal<string[]>([
    'monday',
    'tuesday',
    'wednesday',
    'thursday',
    'friday',
    'saturday',
    'sunday',
  ]);
  const [scheduleRecurringStart, setScheduleRecurringStart] = createSignal('02:00');
  const [scheduleRecurringEnd, setScheduleRecurringEnd] = createSignal('03:00');
  const [scheduleTimezone, setScheduleTimezone] = createSignal(
    Intl.DateTimeFormat().resolvedOptions().timeZone ?? 'UTC',
  );
  const [scheduleScope, setScheduleScope] = createSignal<'resource' | 'resource_and_descendants'>(
    'resource',
  );
  const [scheduleReason, setScheduleReason] = createSignal('');

  const maintenanceWeekdays = [
    ['monday', 'Mon'],
    ['tuesday', 'Tue'],
    ['wednesday', 'Wed'],
    ['thursday', 'Thu'],
    ['friday', 'Fri'],
    ['saturday', 'Sat'],
    ['sunday', 'Sun'],
  ] as const;

  const hasPersistedRemediationPolicy = createMemo(() => {
    const current = persisted();
    if (!current) return false;
    if (current.neverAutoRemediate) return true;
    if ((current.lifecycleState ?? 'active') === 'retired') return true;
    const policy = current.autoRemediationPolicy;
    if (!policy) return false;
    const hasCapabilityNames = (policy.capabilityNames ?? []).some(
      (name) => name.trim().length > 0,
    );
    return Boolean(policy.enabled || hasCapabilityNames || policy.window);
  });

  const canClearAllOverrides = () => canEditRemediation() || !hasPersistedRemediationPolicy();

  // Reset transient editor prompts and scheduler state when the drawer
  // switches to a different resource so Resource A's form state cannot leak
  // into Resource B.
  createEffect(() => {
    props.resourceId;
    setSchedulerOpen(false);
    setConfirmingLock(false);
    setConfirmingClear(false);
  });

  createEffect(() => {
    if (!canEditRemediation()) {
      setConfirmingLock(false);
    }
    if (!canClearAllOverrides()) {
      setConfirmingClear(false);
    }
  });

  // Hydrate edit state from persisted record on first load and on resource change.
  createEffect(() => {
    const current = persisted();
    if (current === undefined) return;
    setMonitoringMode(
      current?.monitoringMode ?? (current?.intentionallyOffline ? 'expected_offline' : 'normal'),
    );
    setLifecycleState(current?.lifecycleState ?? 'active');
    setNeverAutoRemediate(current?.neverAutoRemediate ?? false);
    setCriticality(current?.criticality ?? '');
    setNote(current?.note ?? '');
    const autoPolicy = current?.autoRemediationPolicy;
    setAutoRemediationEnabled(autoPolicy?.enabled ?? false);
    setAutoCapabilities(autoPolicy?.capabilityNames ?? []);
    setAutoWindowEnabled(Boolean(autoPolicy?.window));
    setAutoWindowStart(minuteToTime(autoPolicy?.window?.startMinute ?? 0));
    setAutoWindowEnd(minuteToTime(autoPolicy?.window?.endMinute ?? 1439));
    setAutoWindowTimezone(
      autoPolicy?.window?.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone ?? 'UTC',
    );
    setConfirmingLock(false);
    setConfirmingClear(false);
  });

  const isDirty = createMemo(() => {
    const current = persisted();
    const persistedMonitoringMode =
      current?.monitoringMode ?? (current?.intentionallyOffline ? 'expected_offline' : 'normal');
    const persistedLifecycleState = current?.lifecycleState ?? 'active';
    const persistedLocked = current?.neverAutoRemediate ?? false;
    const persistedCriticality = current?.criticality ?? '';
    const persistedNote = current?.note ?? '';
    const persistedAuto = current?.autoRemediationPolicy ?? {
      enabled: false,
      capabilityNames: [],
    };
    const selected = [...autoCapabilities()].sort();
    // capabilityNames can arrive as null from rows persisted before the
    // policy column was always written (issue #1621) — never assume [].
    const persistedSelected = [...(persistedAuto.capabilityNames ?? [])].sort();
    const windowChanged = autoWindowEnabled()
      ? !persistedAuto.window ||
        persistedAuto.window.timezone !== autoWindowTimezone() ||
        persistedAuto.window.startMinute !== parseTimeToMinute(autoWindowStart()) ||
        persistedAuto.window.endMinute !== parseTimeToMinute(autoWindowEnd())
      : Boolean(persistedAuto.window);
    const nonRemediationDirty =
      monitoringMode() !== persistedMonitoringMode ||
      criticality() !== persistedCriticality ||
      note().trim() !== persistedNote;
    if (!canEditRemediation()) {
      return nonRemediationDirty;
    }
    return (
      nonRemediationDirty ||
      lifecycleState() !== persistedLifecycleState ||
      neverAutoRemediate() !== persistedLocked ||
      autoRemediationEnabled() !== persistedAuto.enabled ||
      JSON.stringify(selected) !== JSON.stringify(persistedSelected) ||
      windowChanged
    );
  });

  const noteForSave = () => note().trim() || undefined;

  // The lock toggle is a safety override — confirm before flipping to
  // true. Flipping back to false from true is just a release and does
  // not need confirmation.
  const handleNeverAutoRemediateToggle = (next: boolean) => {
    if (!canEditRemediation()) return;
    if (next && !neverAutoRemediate()) {
      setConfirmingLock(true);
      return;
    }
    setNeverAutoRemediate(next);
  };

  const confirmLockToggle = () => {
    if (!canEditRemediation()) return;
    setNeverAutoRemediate(true);
    setConfirmingLock(false);
  };

  const cancelLockToggle = () => {
    setConfirmingLock(false);
  };

  const buildAutoRemediationWindow = () => {
    if (!autoWindowEnabled()) return undefined;
    const startMinute = parseTimeToMinute(autoWindowStart());
    const endMinute = parseTimeToMinute(autoWindowEnd());
    if (startMinute === null || endMinute === null) return undefined;
    return {
      timezone: autoWindowTimezone().trim() || 'UTC',
      startMinute,
      endMinute,
    };
  };

  const remediationFieldsForSave = () => {
    if (!canEditRemediation()) {
      const current = persisted();
      return {
        lifecycleState: (current?.lifecycleState ?? 'active') as ResourceLifecycleState,
        neverAutoRemediate: current?.neverAutoRemediate ?? false,
        autoRemediationPolicy: current?.autoRemediationPolicy ?? {
          enabled: false,
          capabilityNames: [],
        },
      };
    }
    const autoWindow = buildAutoRemediationWindow();
    return {
      lifecycleState: lifecycleState(),
      neverAutoRemediate: neverAutoRemediate(),
      autoRemediationPolicy: {
        enabled: autoRemediationEnabled(),
        capabilityNames: autoCapabilities(),
        ...(autoWindow ? { window: autoWindow } : {}),
      },
    };
  };

  const runScopedMutation = async (options: {
    mutate: (resourceId: string, requestOptions: { expectedOrgID: string }) => Promise<void>;
    onSuccess?: () => void;
    successMessage: string;
    fallbackError: string;
  }) => {
    const targetResourceId = props.resourceId;
    const org = getActiveOperatorStateOrgId();
    const version = scopeVersion;
    setSaving(true);
    try {
      await options.mutate(targetResourceId, { expectedOrgID: org });
      if (!isCurrentScope(version, org, targetResourceId)) return;
      await query.refetch();
      if (!isCurrentScope(version, org, targetResourceId)) return;
      options.onSuccess?.();
      notificationStore.success(options.successMessage);
    } catch (err) {
      if (!isCurrentScope(version, org, targetResourceId)) return;
      notificationStore.error(err instanceof Error ? err.message : options.fallbackError);
    } finally {
      if (isCurrentScope(version, org, targetResourceId)) setSaving(false);
    }
  };

  const handleSave = async () => {
    if (loadError() || controlsDisabled()) return;
    const policyError = autoPolicyValidationError();
    if (policyError) {
      notificationStore.error(policyError);
      return;
    }
    const current = persisted();
    const input: ResourceOperatorStateInput = {
      monitoringMode: monitoringMode(),
      intentionallyOffline: monitoringMode() === 'expected_offline',
      ...remediationFieldsForSave(),
      // Preserve any maintenance-window data the API currently holds
      // — window scheduling is a separate action and clobbering it
      // on save would surprise the operator.
      maintenanceStartAt: current?.maintenanceStartAt,
      maintenanceEndAt: current?.maintenanceEndAt,
      maintenanceRecurrence: current?.maintenanceRecurrence,
      maintenanceScope: current?.maintenanceScope ?? 'resource',
      maintenanceReason: current?.maintenanceReason,
      criticality: criticality(),
      note: noteForSave(),
    };
    await runScopedMutation({
      mutate: (id, requestOptions) =>
        setResourceOperatorState(id, input, requestOptions).then(() => undefined),
      successMessage: 'Operator overrides saved',
      fallbackError: 'Failed to save operator overrides',
    });
  };

  const handleDiscard = () => {
    const current = persisted();
    setMonitoringMode(
      current?.monitoringMode ?? (current?.intentionallyOffline ? 'expected_offline' : 'normal'),
    );
    setLifecycleState(current?.lifecycleState ?? 'active');
    setNeverAutoRemediate(current?.neverAutoRemediate ?? false);
    setCriticality(current?.criticality ?? '');
    setNote(current?.note ?? '');
    const autoPolicy = current?.autoRemediationPolicy;
    setAutoRemediationEnabled(autoPolicy?.enabled ?? false);
    setAutoCapabilities(autoPolicy?.capabilityNames ?? []);
    setAutoWindowEnabled(Boolean(autoPolicy?.window));
    setAutoWindowStart(minuteToTime(autoPolicy?.window?.startMinute ?? 0));
    setAutoWindowEnd(minuteToTime(autoPolicy?.window?.endMinute ?? 1439));
    setAutoWindowTimezone(
      autoPolicy?.window?.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone ?? 'UTC',
    );
    setConfirmingLock(false);
  };

  const handleClear = async () => {
    if (loadError() || controlsDisabled() || !canClearAllOverrides()) return;
    setConfirmingClear(false);
    await runScopedMutation({
      mutate: (id, requestOptions) => clearResourceOperatorState(id, requestOptions),
      onSuccess: () => {
        setMonitoringMode('normal');
        setLifecycleState('active');
        setNeverAutoRemediate(false);
        setCriticality('');
        setNote('');
        setAutoRemediationEnabled(false);
        setAutoCapabilities([]);
        setAutoWindowEnabled(false);
        setSchedulerOpen(false);
      },
      successMessage: 'Operator overrides cleared',
      fallbackError: 'Failed to clear operator overrides',
    });
  };

  const toggleAutoCapability = (name: string, checked: boolean) => {
    if (!canEditRemediation()) return;
    setAutoCapabilities((current) =>
      checked ? [...new Set([...current, name])] : current.filter((value) => value !== name),
    );
  };

  const autoPolicyValidationError = createMemo(() => {
    if (!canEditRemediation()) return '';
    if (!autoRemediationEnabled()) return '';
    if (autoCapabilities().length === 0) return 'Select at least one eligible capability.';
    if (autoWindowEnabled()) {
      const startMinute = parseTimeToMinute(autoWindowStart());
      const endMinute = parseTimeToMinute(autoWindowEnd());
      if (startMinute === null || endMinute === null) {
        return 'Both automatic-action start and end times are required.';
      }
      if (!autoWindowTimezone().trim()) {
        return 'Automatic-action timezone is required.';
      }
      if (startMinute === endMinute) {
        return 'The automatic-action window must have different start and end times.';
      }
    }
    return '';
  });

  // Compute whether a maintenance window covers `now` so the section
  // can badge it. Distinct from `scheduledMaintenanceWindow` — both
  // active and future windows are surfaced, with different copy. The
  // shared clock expires local one-off presentation without refetching
  // persisted state (which would also rehydrate the operator's edits).
  // Explicit server activity, including recurring windows, stays authoritative:
  // after its reported end, qualify that verdict rather than infer resumption.
  const activeMaintenanceWindow = createMemo(() => {
    const current = persisted();
    if (current?.maintenanceWindowActive && current.maintenanceActiveEndAt) return current;
    if (!current?.maintenanceStartAt || !current?.maintenanceEndAt) return null;
    const currentTime = now();
    const start = Date.parse(current.maintenanceStartAt);
    const end = Date.parse(current.maintenanceEndAt);
    if (Number.isNaN(start) || Number.isNaN(end)) return null;
    if (currentTime < start || currentTime >= end) return null;
    return current;
  });

  // Future-scheduled window — set but not yet started. The section
  // surfaces this differently from an active window so the operator
  // sees "scheduled" rather than "active".
  const scheduledMaintenanceWindow = createMemo(() => {
    const current = persisted();
    if (!current?.maintenanceStartAt || !current?.maintenanceEndAt) return null;
    const currentTime = now();
    const start = Date.parse(current.maintenanceStartAt);
    if (Number.isNaN(start)) return null;
    if (start <= currentTime) return null;
    return current;
  });

  const serverMaintenanceReportEnded = createMemo(() => {
    const current = persisted();
    if (!current?.maintenanceWindowActive || !current.maintenanceActiveEndAt) return false;
    const end = Date.parse(current.maintenanceActiveEndAt);
    return Number.isFinite(end) && now() >= end;
  });

  const expiredMaintenanceWindow = createMemo(() => {
    const current = persisted();
    if (!current?.maintenanceStartAt || !current?.maintenanceEndAt) return null;
    if (
      current.maintenanceRecurrence ||
      activeMaintenanceWindow() ||
      scheduledMaintenanceWindow()
    ) {
      return null;
    }
    const end = Date.parse(current.maintenanceEndAt);
    if (Number.isNaN(end) || now() < end) return null;
    return current;
  });

  const hasAnyMaintenanceWindow = createMemo(() =>
    Boolean(
      persisted()?.maintenanceRecurrence ||
      (persisted()?.maintenanceStartAt && persisted()?.maintenanceEndAt),
    ),
  );

  const formatWeekdayShort = (weekday: string) => {
    const normalized = weekday.trim().slice(0, 3).toLowerCase();
    return normalized ? normalized.charAt(0).toUpperCase() + normalized.slice(1) : '';
  };

  const readOnlyAutoRemediationSummary = (current: ResourceOperatorState | null | undefined) => {
    if (current?.neverAutoRemediate) return 'Locked (never auto-remediate)';
    const policy = current?.autoRemediationPolicy;
    if (!policy?.enabled) return 'Follows Patrol mode';
    const count = (policy.capabilityNames ?? []).length;
    const actionSummary = `${count} action${count === 1 ? '' : 's'}`;
    if (!policy.window) return `Limited (${actionSummary})`;
    const tz = policy.window.timezone?.trim() || 'UTC';
    const windowSummary = `${minuteToTime(policy.window.startMinute)}–${minuteToTime(policy.window.endMinute)} ${tz}`;
    return `Limited (${actionSummary}, ${windowSummary})`;
  };

  const monitoringModeLabel = (mode: ResourceMonitoringMode) => {
    if (mode === 'expected_offline') return 'Expected offline';
    if (mode === 'muted') return 'Mute all attention';
    return 'Normal monitoring';
  };

  const lifecycleStateLabel = (state: ResourceLifecycleState) =>
    state === 'retired' ? 'Retired from monitoring' : 'Active';

  const criticalityLabel = (value: ResourceCriticality) => {
    if (value === 'high') return 'High';
    if (value === 'medium') return 'Medium';
    if (value === 'low') return 'Low';
    return 'Default';
  };

  const hasReadOnlyOverrides = createMemo(() => {
    const current = persisted();
    if (!current) return false;
    const mode =
      current.monitoringMode ?? (current.intentionallyOffline ? 'expected_offline' : 'normal');
    return Boolean(
      mode !== 'normal' ||
      (current.lifecycleState ?? 'active') !== 'active' ||
      current.neverAutoRemediate ||
      current.criticality ||
      current.note?.trim() ||
      current.autoRemediationPolicy?.enabled,
    );
  });

  const formatLocalForInput = (date: Date): string => {
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
  };

  const parseLocalFromInput = (value: string): Date | null => {
    const parsed = new Date(value);
    return Number.isNaN(parsed.getTime()) ? null : parsed;
  };

  const seedDefaultOneTimeRange = () => {
    const start = new Date(getServerNow());
    const end = new Date(start.getTime() + 60 * 60 * 1000);
    setScheduleStart(formatLocalForInput(start));
    setScheduleEnd(formatLocalForInput(end));
  };

  const resetRecurringScheduleDefaults = () => {
    setScheduleWeekdays([
      'monday',
      'tuesday',
      'wednesday',
      'thursday',
      'friday',
      'saturday',
      'sunday',
    ]);
    setScheduleRecurringStart('02:00');
    setScheduleRecurringEnd('03:00');
    setScheduleTimezone(Intl.DateTimeFormat().resolvedOptions().timeZone ?? 'UTC');
  };

  const handleOpenScheduler = () => {
    const current = persisted();
    // Pre-fill from the persisted window when one exists; otherwise
    // default to "starting now, ending in one hour" — the most common
    // shape for a quick maintenance. Seed the opposite mode's defaults
    // too so switching between Recurring and One time never leaves blank
    // erroring inputs or stale values from another resource.
    setScheduleScope(current?.maintenanceScope ?? 'resource');
    if (current?.maintenanceRecurrence) {
      setScheduleKind('recurring');
      setScheduleWeekdays(current.maintenanceRecurrence.weekdays);
      setScheduleRecurringStart(minuteToTime(current.maintenanceRecurrence.startMinute));
      setScheduleRecurringEnd(minuteToTime(current.maintenanceRecurrence.endMinute));
      setScheduleTimezone(current.maintenanceRecurrence.timezone);
      seedDefaultOneTimeRange();
      setScheduleReason(current.maintenanceReason ?? '');
    } else if (current?.maintenanceStartAt && current?.maintenanceEndAt) {
      setScheduleKind('once');
      const start = new Date(current.maintenanceStartAt);
      const end = new Date(current.maintenanceEndAt);
      if (!Number.isNaN(start.getTime()) && !Number.isNaN(end.getTime())) {
        setScheduleStart(formatLocalForInput(start));
        setScheduleEnd(formatLocalForInput(end));
      } else {
        seedDefaultOneTimeRange();
      }
      resetRecurringScheduleDefaults();
      setScheduleReason(current.maintenanceReason ?? '');
    } else {
      setScheduleKind('once');
      seedDefaultOneTimeRange();
      resetRecurringScheduleDefaults();
      setScheduleReason('');
    }
    setSchedulerOpen(true);
  };

  const handleScheduleKindChange = (next: 'once' | 'recurring') => {
    if (
      next === 'once' &&
      (!parseLocalFromInput(scheduleStart()) || !parseLocalFromInput(scheduleEnd()))
    ) {
      seedDefaultOneTimeRange();
    }
    setScheduleKind(next);
  };

  const applyPresetDuration = (hoursFromStart: number) => {
    const start = parseLocalFromInput(scheduleStart()) ?? new Date(getServerNow());
    const end = new Date(start.getTime() + hoursFromStart * 60 * 60 * 1000);
    setScheduleEnd(formatLocalForInput(end));
  };

  const toggleMaintenanceWeekday = (weekday: string) => {
    setScheduleWeekdays((current) =>
      current.includes(weekday)
        ? current.filter((candidate) => candidate !== weekday)
        : [...current, weekday],
    );
  };

  const scheduleValidationError = createMemo(() => {
    if (scheduleKind() === 'recurring') {
      if (scheduleWeekdays().length === 0) return 'Select at least one day.';
      if (!scheduleTimezone().trim()) return 'Timezone is required.';
      const startMinute = parseTimeToMinute(scheduleRecurringStart());
      const endMinute = parseTimeToMinute(scheduleRecurringEnd());
      if (startMinute === null || endMinute === null) {
        return 'Both recurring start and end times are required.';
      }
      if (startMinute === endMinute) {
        return 'Recurring start and end times must differ.';
      }
      return null;
    }
    const start = parseLocalFromInput(scheduleStart());
    const end = parseLocalFromInput(scheduleEnd());
    if (!start || !end) return 'Both start and end are required.';
    // Date silently advances local times skipped by a clock change.
    if (!scheduleStart().startsWith(formatLocalForInput(start)))
      return 'Choose another start time. The local clock skips this time.';
    if (!scheduleEnd().startsWith(formatLocalForInput(end)))
      return 'Choose another end time. The local clock skips this time.';
    if (end.getTime() <= start.getTime()) return 'End must be after start.';
    return null;
  });

  const handleScheduleSave = async () => {
    if (loadError() || controlsDisabled()) return;
    const policyError = autoPolicyValidationError();
    if (policyError) {
      notificationStore.error(policyError);
      return;
    }
    const start = parseLocalFromInput(scheduleStart());
    const end = parseLocalFromInput(scheduleEnd());
    const validationError = scheduleValidationError();
    if (validationError) {
      notificationStore.error(validationError);
      return;
    }
    const recurringStartMinute = parseTimeToMinute(scheduleRecurringStart());
    const recurringEndMinute = parseTimeToMinute(scheduleRecurringEnd());
    const input: ResourceOperatorStateInput = {
      // Keep the toggle state intact when scheduling — operator
      // editing one facet must not lose work on the other.
      monitoringMode: monitoringMode(),
      intentionallyOffline: monitoringMode() === 'expected_offline',
      ...remediationFieldsForSave(),
      maintenanceStartAt: scheduleKind() === 'once' ? start!.toISOString() : undefined,
      maintenanceEndAt: scheduleKind() === 'once' ? end!.toISOString() : undefined,
      maintenanceRecurrence:
        scheduleKind() === 'recurring'
          ? {
              timezone: scheduleTimezone().trim(),
              weekdays: scheduleWeekdays(),
              startMinute: recurringStartMinute!,
              endMinute: recurringEndMinute!,
            }
          : undefined,
      maintenanceScope: scheduleScope(),
      maintenanceReason: scheduleReason().trim() || undefined,
      criticality: criticality(),
      note: noteForSave(),
    };
    await runScopedMutation({
      mutate: (id, requestOptions) =>
        setResourceOperatorState(id, input, requestOptions).then(() => undefined),
      onSuccess: () => setSchedulerOpen(false),
      successMessage: 'Maintenance window saved',
      fallbackError: 'Failed to save maintenance window',
    });
  };

  const handleClearMaintenanceWindow = async () => {
    if (loadError() || controlsDisabled()) return;
    const policyError = autoPolicyValidationError();
    if (policyError) {
      notificationStore.error(policyError);
      return;
    }
    const input: ResourceOperatorStateInput = {
      monitoringMode: monitoringMode(),
      intentionallyOffline: monitoringMode() === 'expected_offline',
      ...remediationFieldsForSave(),
      maintenanceStartAt: undefined,
      maintenanceEndAt: undefined,
      maintenanceRecurrence: undefined,
      maintenanceScope: 'resource',
      maintenanceReason: undefined,
      criticality: criticality(),
      note: noteForSave(),
    };
    await runScopedMutation({
      mutate: (id, requestOptions) =>
        setResourceOperatorState(id, input, requestOptions).then(() => undefined),
      onSuccess: () => setSchedulerOpen(false),
      successMessage: 'Maintenance window cleared',
      fallbackError: 'Failed to clear maintenance window',
    });
  };

  return (
    <section
      class="rounded-md border border-border bg-surface p-3 space-y-2.5"
      aria-label="Operator overrides"
    >
      <header class="flex flex-wrap items-start justify-between gap-2">
        <div class="min-w-0">
          <h3 class="text-sm font-semibold text-base-content">Operator overrides</h3>
          <p class="text-xs text-muted">
            How Pulse alerts on, prioritizes and acts on this resource.
          </p>
        </div>
        <Show when={!loadError() && (persisted()?.setBy || persisted()?.setAt)}>
          <span class="shrink-0 text-[11px] text-muted">
            <Show when={persisted()?.setBy}>
              <span>Set by {persisted()!.setBy} </span>
            </Show>
            <Show when={persisted()?.setAt}>
              <span>{formatRelativeTime(persisted()!.setAt, { compact: true, now: now() })}</span>
            </Show>
          </span>
        </Show>
      </header>

      <Show
        when={!loadError()}
        fallback={
          <InlineNotice tone="warning" role="alert" data-testid="operator-state-load-error">
            <p class="font-medium">Operator overrides unavailable</p>
            <p>
              {getAPIReadAccessErrorMessage(loadError()) ??
                'Could not load current operator overrides. Editing is paused so saved maintenance windows, locks, and alert settings cannot be overwritten.'}
            </p>
            <Button
              type="button"
              variant="secondary"
              size="sm"
              disabled={query.loading()}
              onClick={() => {
                if (!query.loading()) void query.refetch();
              }}
            >
              {query.loading() ? 'Retrying…' : 'Retry overrides'}
            </Button>
          </InlineNotice>
        }
      >
        <Show when={activeMaintenanceWindow()}>
          <div class="rounded-sm border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-800 dark:bg-amber-900/25 dark:text-amber-200">
            <span class="font-semibold">
              {serverMaintenanceReportEnded()
                ? 'Last reported maintenance window.'
                : 'Maintenance window active.'}
            </span>{' '}
            {serverMaintenanceReportEnded() ? 'Attention was reported paused on' : 'Attention on'}{' '}
            this resource
            <Show when={activeMaintenanceWindow()!.maintenanceScope === 'resource_and_descendants'}>
              {' '}
              and its descendants
            </Show>{' '}
            {serverMaintenanceReportEnded() ? 'until' : 'is paused until'}{' '}
            {new Date(
              activeMaintenanceWindow()!.maintenanceActiveEndAt ??
                activeMaintenanceWindow()!.maintenanceEndAt!,
            ).toLocaleString()}
            .
            <Show when={serverMaintenanceReportEnded()}>
              <span class="block mt-0.5">
                The reported end has passed. Current maintenance status has not been refreshed.
              </span>
            </Show>
            <Show when={activeMaintenanceWindow()!.maintenanceReason}>
              <span class="block mt-0.5">
                Reason: {activeMaintenanceWindow()!.maintenanceReason}
              </span>
            </Show>
          </div>
        </Show>

        <Show when={scheduledMaintenanceWindow() && !activeMaintenanceWindow()}>
          <div class="rounded-sm border border-blue-200 bg-blue-50 px-3 py-2 text-xs text-blue-800 dark:border-blue-800 dark:bg-blue-900/25 dark:text-blue-200">
            <span class="font-semibold">Maintenance window scheduled.</span> Attention on this
            resource
            <Show
              when={scheduledMaintenanceWindow()!.maintenanceScope === 'resource_and_descendants'}
            >
              {' '}
              and its descendants
            </Show>{' '}
            will be paused from{' '}
            {new Date(
              scheduledMaintenanceWindow()!.maintenanceStartAt!,
            ).toLocaleString()} until{' '}
            {new Date(scheduledMaintenanceWindow()!.maintenanceEndAt!).toLocaleString()}.
            <Show when={scheduledMaintenanceWindow()!.maintenanceReason}>
              <span class="block mt-0.5">
                Reason: {scheduledMaintenanceWindow()!.maintenanceReason}
              </span>
            </Show>
          </div>
        </Show>

        <Show when={persisted()?.maintenanceRecurrence && !activeMaintenanceWindow()}>
          <div class="rounded-sm border border-blue-200 bg-blue-50 px-3 py-2 text-xs text-blue-800 dark:border-blue-800 dark:bg-blue-900/25 dark:text-blue-200">
            <span class="font-semibold">Recurring maintenance configured.</span>{' '}
            {persisted()!
              .maintenanceRecurrence!.weekdays.map(formatWeekdayShort)
              .filter(Boolean)
              .join(', ')}{' '}
            from {minuteToTime(persisted()!.maintenanceRecurrence!.startMinute)} to{' '}
            {minuteToTime(persisted()!.maintenanceRecurrence!.endMinute)}{' '}
            {persisted()!.maintenanceRecurrence!.timezone}.
            <Show when={persisted()?.maintenanceScope === 'resource_and_descendants'}>
              <span class="block mt-0.5 font-medium">
                This resource and its descendants are covered.
              </span>
            </Show>
            <Show when={persisted()!.maintenanceReason}>
              <span class="block mt-0.5">Reason: {persisted()!.maintenanceReason}</span>
            </Show>
          </div>
        </Show>

        <Show when={expiredMaintenanceWindow()}>
          {(expired) => (
            <div
              data-testid="operator-state-expired-maintenance"
              class="rounded-sm border border-border bg-surface-alt px-3 py-2 text-xs text-muted"
            >
              <span class="font-semibold text-base-content">
                Previous maintenance window ended.
              </span>{' '}
              Attention pause on this resource
              <Show when={expired().maintenanceScope === 'resource_and_descendants'}>
                {' '}
                and its descendants
              </Show>{' '}
              ended {new Date(expired().maintenanceEndAt!).toLocaleString()}.
              <Show when={expired().maintenanceReason}>
                <span class="block mt-0.5">Reason: {expired().maintenanceReason}</span>
              </Show>
            </div>
          )}
        </Show>

        <Show
          when={canEdit()}
          fallback={
            <div class="space-y-2 border-t border-border-subtle pt-2 text-xs">
              <p class="text-muted">
                This session can view operator overrides but cannot change them.
              </p>
              <Show
                when={hasReadOnlyOverrides()}
                fallback={
                  <Show when={!hasAnyMaintenanceWindow()}>
                    <p class="text-muted">
                      Default monitoring posture applies. No operator overrides are set.
                    </p>
                  </Show>
                }
              >
                <dl class="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  <div>
                    <dt class="text-[11px] text-muted">Patrol priority</dt>
                    <dd class="font-medium text-base-content">
                      {criticalityLabel(persisted()?.criticality ?? '')}
                    </dd>
                  </div>
                  <div>
                    <dt class="text-[11px] text-muted">Monitoring</dt>
                    <dd class="font-medium text-base-content">
                      {monitoringModeLabel(
                        persisted()?.monitoringMode ??
                          (persisted()?.intentionallyOffline ? 'expected_offline' : 'normal'),
                      )}
                    </dd>
                  </div>
                  <div>
                    <dt class="text-[11px] text-muted">Lifecycle</dt>
                    <dd class="font-medium text-base-content">
                      {lifecycleStateLabel(persisted()?.lifecycleState ?? 'active')}
                    </dd>
                  </div>
                  <div>
                    <dt class="text-[11px] text-muted">Automated remediation</dt>
                    <dd class="font-medium text-base-content">
                      {readOnlyAutoRemediationSummary(persisted())}
                    </dd>
                  </div>
                  <Show when={persisted()?.note?.trim()}>
                    <div class="sm:col-span-2">
                      <dt class="text-[11px] text-muted">Operator note</dt>
                      <dd class="whitespace-pre-wrap text-base-content">{persisted()!.note}</dd>
                    </div>
                  </Show>
                </dl>
              </Show>
            </div>
          }
        >
          <div class="grid grid-cols-1 gap-3 pt-2 border-t border-border-subtle sm:grid-cols-[minmax(0,12rem)_minmax(0,1fr)]">
            <FormSelect
              label="Patrol priority"
              density="compact"
              value={criticality()}
              onChange={(e) => setCriticality(e.currentTarget.value as ResourceCriticality)}
              disabled={controlsDisabled()}
              help="Orders this resource among same-severity Patrol findings."
              helpClass="text-[11px] leading-tight"
            >
              <option value="">Default</option>
              <option value="high">High</option>
              <option value="medium">Medium</option>
              <option value="low">Low</option>
            </FormSelect>

            <FormTextarea
              label="Operator note"
              density="compact"
              value={note()}
              onInput={(e) => setNote(e.currentTarget.value)}
              placeholder="e.g. Production database. Page before rebooting"
              disabled={controlsDisabled()}
              maxLength={500}
            />
          </div>

          {/* Maintenance window scheduler. The form is closed by default;
            opening it pre-fills with sensible defaults (start = now, end
            = +1h) or with the persisted window when one exists. */}
          <Show when={!schedulerOpen()}>
            <div class="flex flex-col items-stretch justify-between gap-3 border-t border-border-subtle pt-2 sm:flex-row sm:items-center">
              <div class="min-w-0 flex-1">
                <span class="text-sm font-medium text-base-content">Maintenance window</span>
                <p class="text-[11px] text-muted mt-0.5 leading-tight">
                  Silence alerts and dismiss new Patrol findings during planned work, such as
                  upgrades or reboots.
                </p>
              </div>
              <Show
                when={hasAnyMaintenanceWindow()}
                fallback={
                  <button
                    type="button"
                    onClick={handleOpenScheduler}
                    disabled={controlsDisabled()}
                    class={`min-h-11 self-start rounded-sm border border-border px-2.5 py-1 text-xs font-medium text-base-content hover:bg-surface-hover disabled:opacity-50 sm:min-h-0 ${FOCUS_RING}`}
                  >
                    Schedule window
                  </button>
                }
              >
                <div class="flex items-center gap-2 self-start">
                  <button
                    type="button"
                    onClick={handleOpenScheduler}
                    disabled={controlsDisabled()}
                    class={`min-h-11 px-2.5 py-1 text-xs font-medium text-base-content border border-border rounded-sm hover:bg-surface-hover disabled:opacity-50 sm:min-h-0 ${FOCUS_RING}`}
                  >
                    Edit window
                  </button>
                  <button
                    type="button"
                    onClick={handleClearMaintenanceWindow}
                    disabled={controlsDisabled() || Boolean(autoPolicyValidationError())}
                    class={`min-h-11 px-2.5 py-1 text-xs font-medium text-amber-700 border border-amber-200 rounded-sm hover:bg-amber-50 dark:text-amber-300 dark:border-amber-800 dark:hover:bg-amber-900/25 disabled:opacity-50 sm:min-h-0 ${FOCUS_RING}`}
                  >
                    Cancel window
                  </button>
                </div>
              </Show>
            </div>
          </Show>

          <Show when={schedulerOpen()}>
            <div class="rounded-sm border border-border px-3 py-3 space-y-2">
              <div class="text-xs font-semibold text-base-content">Schedule maintenance window</div>
              <div class="inline-flex gap-0.5 rounded-sm border border-border bg-surface p-0.5 text-xs">
                <button
                  type="button"
                  aria-pressed={scheduleKind() === 'once'}
                  disabled={controlsDisabled()}
                  onClick={() => handleScheduleKindChange('once')}
                  class={`min-h-11 rounded-sm px-2.5 py-1 disabled:opacity-50 sm:min-h-0 ${FOCUS_RING} ${scheduleKind() === 'once' ? 'bg-blue-600 text-white' : 'text-muted hover:text-base-content hover:bg-surface-hover'}`}
                >
                  One time
                </button>
                <button
                  type="button"
                  aria-pressed={scheduleKind() === 'recurring'}
                  disabled={controlsDisabled()}
                  onClick={() => handleScheduleKindChange('recurring')}
                  class={`min-h-11 rounded-sm px-2.5 py-1 disabled:opacity-50 sm:min-h-0 ${FOCUS_RING} ${scheduleKind() === 'recurring' ? 'bg-blue-600 text-white' : 'text-muted hover:text-base-content hover:bg-surface-hover'}`}
                >
                  Recurring
                </button>
              </div>

              <Show when={scheduleKind() === 'once'}>
                <div class="grid grid-cols-1 sm:grid-cols-2 gap-2">
                  <label class="block">
                    <span class="text-[11px] text-muted">Start</span>
                    <input
                      type="datetime-local"
                      value={scheduleStart()}
                      onInput={(e) => setScheduleStart(e.currentTarget.value)}
                      class={`mt-0.5 min-h-11 w-full text-xs rounded-sm border border-border bg-surface px-2 py-1 text-base-content sm:min-h-0 ${INPUT_FOCUS}`}
                      disabled={controlsDisabled()}
                    />
                  </label>
                  <label class="block">
                    <span class="text-[11px] text-muted">End</span>
                    <input
                      type="datetime-local"
                      value={scheduleEnd()}
                      onInput={(e) => setScheduleEnd(e.currentTarget.value)}
                      class={`mt-0.5 min-h-11 w-full text-xs rounded-sm border border-border bg-surface px-2 py-1 text-base-content sm:min-h-0 ${INPUT_FOCUS}`}
                      disabled={controlsDisabled()}
                    />
                  </label>
                </div>
                <div class="flex items-center gap-1 text-[11px]">
                  <span class="text-muted">Quick presets:</span>
                  <For each={[1, 4, 24]}>
                    {(hours) => (
                      <button
                        type="button"
                        onClick={() => applyPresetDuration(hours)}
                        disabled={controlsDisabled()}
                        class={`min-h-11 min-w-11 px-1.5 py-0.5 rounded-sm border border-border text-base-content hover:bg-surface-hover disabled:opacity-50 sm:min-h-0 sm:min-w-0 ${FOCUS_RING}`}
                      >
                        {hours}h
                      </button>
                    )}
                  </For>
                </div>
              </Show>

              <Show when={scheduleKind() === 'recurring'}>
                <div class="space-y-2">
                  <fieldset>
                    <legend class="text-[11px] text-muted">Days the window starts</legend>
                    <div class="mt-1 flex flex-wrap gap-1">
                      <For each={maintenanceWeekdays}>
                        {([value, label]) => (
                          <button
                            type="button"
                            aria-pressed={scheduleWeekdays().includes(value)}
                            disabled={controlsDisabled()}
                            onClick={() => toggleMaintenanceWeekday(value)}
                            class={`min-h-11 rounded-sm border px-2 text-xs disabled:opacity-50 sm:min-h-8 ${FOCUS_RING} ${scheduleWeekdays().includes(value) ? 'border-blue-600 bg-blue-50 text-blue-700 dark:bg-blue-950/25 dark:text-blue-200' : 'border-border text-muted hover:text-base-content hover:bg-surface-hover'}`}
                          >
                            {label}
                          </button>
                        )}
                      </For>
                    </div>
                  </fieldset>
                  <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
                    <label class="block">
                      <span class="text-[11px] text-muted">Start</span>
                      <input
                        type="time"
                        value={scheduleRecurringStart()}
                        onInput={(event) => setScheduleRecurringStart(event.currentTarget.value)}
                        disabled={controlsDisabled()}
                        class={`mt-0.5 min-h-11 w-full rounded-sm border border-border bg-surface px-2 py-1 text-xs text-base-content sm:min-h-0 ${INPUT_FOCUS}`}
                      />
                    </label>
                    <label class="block">
                      <span class="text-[11px] text-muted">End</span>
                      <input
                        type="time"
                        value={scheduleRecurringEnd()}
                        onInput={(event) => setScheduleRecurringEnd(event.currentTarget.value)}
                        disabled={controlsDisabled()}
                        class={`mt-0.5 min-h-11 w-full rounded-sm border border-border bg-surface px-2 py-1 text-xs text-base-content sm:min-h-0 ${INPUT_FOCUS}`}
                      />
                    </label>
                    <label class="block">
                      <span class="text-[11px] text-muted">Timezone</span>
                      <input
                        type="text"
                        value={scheduleTimezone()}
                        onInput={(event) => setScheduleTimezone(event.currentTarget.value)}
                        disabled={controlsDisabled()}
                        class={`mt-0.5 min-h-11 w-full rounded-sm border border-border bg-surface px-2 py-1 text-xs text-base-content sm:min-h-0 ${INPUT_FOCUS}`}
                      />
                    </label>
                  </div>
                  <p class="text-[11px] text-muted">
                    End times earlier than start times continue into the following day.
                  </p>
                </div>
              </Show>

              <FormSelect
                label="Applies to"
                density="compact"
                value={scheduleScope()}
                disabled={controlsDisabled()}
                onChange={(event) =>
                  setScheduleScope(
                    event.currentTarget.value as 'resource' | 'resource_and_descendants',
                  )
                }
                help="With descendants, everything under this resource is covered too, including resources added later: alerts are silenced and new Patrol findings dismissed."
                helpClass="text-[11px] leading-tight"
              >
                <option value="resource">This resource only</option>
                <option value="resource_and_descendants">This resource and descendants</option>
              </FormSelect>

              <label class="block">
                <span class="text-[11px] text-muted">Reason (optional)</span>
                <input
                  type="text"
                  value={scheduleReason()}
                  onInput={(e) => setScheduleReason(e.currentTarget.value)}
                  placeholder="e.g. Q3 storage upgrade, kernel patch reboot"
                  class={`mt-0.5 min-h-11 w-full text-xs rounded-sm border border-border bg-surface px-2 py-1 text-base-content sm:min-h-0 ${INPUT_FOCUS}`}
                  disabled={controlsDisabled()}
                  maxLength={200}
                />
              </label>

              <Show when={scheduleValidationError()}>
                <p class="text-[11px] text-red-700 dark:text-red-400" role="alert">
                  {scheduleValidationError()}
                </p>
              </Show>

              <div class="flex items-center justify-end gap-2 pt-1">
                <button
                  type="button"
                  onClick={() => setSchedulerOpen(false)}
                  disabled={controlsDisabled()}
                  class={`min-h-11 px-2.5 py-1 text-xs font-medium text-muted hover:text-base-content hover:bg-surface-hover rounded-sm transition-colors disabled:opacity-50 sm:min-h-0 ${FOCUS_RING}`}
                >
                  Cancel
                </button>
                <button
                  type="button"
                  onClick={handleScheduleSave}
                  disabled={
                    controlsDisabled() ||
                    Boolean(scheduleValidationError()) ||
                    Boolean(autoPolicyValidationError())
                  }
                  class={`min-h-11 px-2.5 py-1 text-xs font-medium text-white bg-blue-600 hover:bg-blue-700 disabled:opacity-50 rounded-sm transition-colors sm:min-h-0 ${FOCUS_RING}`}
                >
                  {saving() ? 'Saving…' : 'Save window'}
                </button>
              </div>
            </div>
          </Show>

          <Show when={!canEditRemediation()}>
            <div
              data-testid="operator-state-remediation-readonly-notice"
              class="rounded-sm border border-border bg-surface-alt px-3 py-2 text-xs text-muted"
            >
              {hasPersistedRemediationPolicy()
                ? 'Action-review access is required to change lifecycle, remediation lock, or automatic-action limits, or to clear all overrides while they are set.'
                : 'Action-review access is required to change lifecycle, remediation lock, or automatic-action limits. Monitoring mode, priority, notes, and maintenance windows can still be updated here.'}
            </div>
          </Show>

          <Show when={eligibleAutoCapabilities().length > 0}>
            <div
              class="space-y-3 border-t border-border-subtle pt-3"
              aria-label="Automatic actions"
            >
              <div class="flex items-start justify-between gap-3">
                <div class="min-w-0 flex-1">
                  <span class="text-sm font-medium text-base-content">Automatic action limits</span>
                  <p class="mt-0.5 text-[11px] leading-tight text-muted">
                    This resource follows your Patrol mode by default. Turn this on only to limit
                    automatic work to selected actions or daily hours. Live safety checks and
                    verification always apply.
                  </p>
                </div>
                <Toggle
                  ariaLabel="Limit automatic actions for this resource"
                  checked={autoRemediationEnabled()}
                  onChange={(event) => {
                    if (!canEditRemediation()) return;
                    setAutoRemediationEnabled(event.currentTarget.checked);
                  }}
                  disabled={controlsDisabled() || neverAutoRemediate() || !canEditRemediation()}
                />
              </div>

              <Show when={autoRemediationEnabled()}>
                <fieldset class="space-y-2 rounded-sm border border-border px-3 py-2.5">
                  <legend class="px-1 text-xs font-semibold text-base-content">
                    Actions allowed by this limit
                  </legend>
                  <For each={eligibleAutoCapabilities()}>
                    {(capability) => (
                      <label class="flex items-start gap-2 text-xs text-base-content">
                        <input
                          type="checkbox"
                          checked={autoCapabilities().includes(capability.name)}
                          onChange={(event) =>
                            toggleAutoCapability(capability.name, event.currentTarget.checked)
                          }
                          disabled={controlsDisabled() || !canEditRemediation()}
                          class="mt-0.5"
                        />
                        <span class="min-w-0">
                          <span class="block font-medium">
                            {capabilityDisplayName(capability.name)}
                          </span>
                          <span class="block text-muted">
                            {capability.description || 'Resource action'}
                          </span>
                          <span class="mt-0.5 block text-muted">
                            {capability.autoAuthorization === 'low_risk'
                              ? 'Available in Safe auto-fix and Autopilot'
                              : 'Available only in unlocked Autopilot'}
                          </span>
                        </span>
                      </label>
                    )}
                  </For>

                  <div class="flex items-center justify-between gap-3 border-t border-border-subtle pt-2">
                    <span>
                      <span class="block text-xs font-medium text-base-content">
                        Restrict to daily hours
                      </span>
                      <span class="block text-[11px] text-muted">
                        Leave off to allow the selected actions at any time.
                      </span>
                    </span>
                    <Toggle
                      ariaLabel="Restrict automatic actions to daily hours"
                      checked={autoWindowEnabled()}
                      onChange={(event) => {
                        if (!canEditRemediation()) return;
                        setAutoWindowEnabled(event.currentTarget.checked);
                      }}
                      disabled={controlsDisabled() || !canEditRemediation()}
                    />
                  </div>

                  <Show when={autoWindowEnabled()}>
                    <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
                      <label class="block text-[11px] text-muted">
                        <span class="block">Start</span>
                        <input
                          type="time"
                          value={autoWindowStart()}
                          onInput={(event) => {
                            if (!canEditRemediation()) return;
                            setAutoWindowStart(event.currentTarget.value);
                          }}
                          disabled={controlsDisabled() || !canEditRemediation()}
                          class={`mt-0.5 min-h-11 w-full rounded-sm border border-border bg-surface px-2 py-1 text-xs text-base-content sm:min-h-0 ${INPUT_FOCUS}`}
                        />
                      </label>
                      <label class="block text-[11px] text-muted">
                        <span class="block">End</span>
                        <input
                          type="time"
                          value={autoWindowEnd()}
                          onInput={(event) => {
                            if (!canEditRemediation()) return;
                            setAutoWindowEnd(event.currentTarget.value);
                          }}
                          disabled={controlsDisabled() || !canEditRemediation()}
                          class={`mt-0.5 min-h-11 w-full rounded-sm border border-border bg-surface px-2 py-1 text-xs text-base-content sm:min-h-0 ${INPUT_FOCUS}`}
                        />
                      </label>
                      <label class="block text-[11px] text-muted">
                        <span class="block">Timezone</span>
                        <input
                          type="text"
                          value={autoWindowTimezone()}
                          onInput={(event) => {
                            if (!canEditRemediation()) return;
                            setAutoWindowTimezone(event.currentTarget.value);
                          }}
                          disabled={controlsDisabled() || !canEditRemediation()}
                          class={`mt-0.5 min-h-11 w-full rounded-sm border border-border bg-surface px-2 py-1 text-xs text-base-content sm:min-h-0 ${INPUT_FOCUS}`}
                        />
                      </label>
                    </div>
                  </Show>
                  <Show when={autoPolicyValidationError()}>
                    <p class="text-[11px] text-red-700 dark:text-red-400" role="alert">
                      {autoPolicyValidationError()}
                    </p>
                  </Show>
                </fieldset>
              </Show>
            </div>
          </Show>

          <div class="grid grid-cols-1 gap-3 border-t border-border-subtle pt-3 sm:grid-cols-2">
            <FormSelect
              label="Monitoring"
              density="compact"
              value={monitoringMode()}
              onChange={(event) =>
                setMonitoringMode(event.currentTarget.value as ResourceMonitoringMode)
              }
              disabled={controlsDisabled() || lifecycleState() === 'retired'}
              help="Expected offline hides availability noise only. Mute all stops Alerts and Patrol while keeping this resource visible."
              helpClass="text-[11px] leading-tight"
            >
              <option value="normal">Normal monitoring</option>
              <option value="expected_offline">Expected offline</option>
              <option value="muted">Mute all attention</option>
            </FormSelect>

            <FormSelect
              label="Lifecycle"
              density="compact"
              value={lifecycleState()}
              onChange={(event) => {
                if (!canEditRemediation()) return;
                setLifecycleState(event.currentTarget.value as ResourceLifecycleState);
              }}
              disabled={controlsDisabled() || !canEditRemediation()}
              help={inventoryOwnership().retirementDescription}
              helpClass="text-[11px] leading-tight"
            >
              <option value="active">Active</option>
              <option value="retired">Retired from monitoring</option>
            </FormSelect>
          </div>

          <Show when={lifecycleState() === 'retired'}>
            <div class="rounded-sm border border-border bg-surface-alt px-3 py-2 text-xs text-base-content">
              Retired resources remain in {inventoryOwnership().ownerLabel} inventory and keep their
              Pulse history. All alert attention and automated remediation are disabled until the
              lifecycle returns to Active.
            </div>
          </Show>

          <div class="flex items-start justify-between gap-3 pt-2 border-t border-border-subtle">
            <div class="min-w-0 flex-1">
              <span class="text-sm font-medium text-red-700 dark:text-red-400">
                Never auto-remediate
              </span>
              <p class="text-[11px] text-muted mt-0.5 leading-tight">
                Block every automated fix on this resource, including approved ones. Blocked runs
                are logged as failed actions.
              </p>
            </div>
            <Toggle
              ariaLabel="Never auto-remediate this resource"
              checked={neverAutoRemediate()}
              onChange={(e) => handleNeverAutoRemediateToggle(e.currentTarget.checked)}
              disabled={
                controlsDisabled() || lifecycleState() === 'retired' || !canEditRemediation()
              }
            />
          </div>

          <Show when={confirmingLock() && canEditRemediation()}>
            <div class="rounded-sm border border-red-300 bg-red-50 px-3 py-2.5 text-xs text-red-900 dark:border-red-800 dark:bg-red-950/25 dark:text-red-100">
              <p class="font-semibold">Lock this resource against all automated remediation?</p>
              <p class="mt-1 leading-relaxed">
                Pulse will block every automated fix on this resource, including ones already
                approved, until this is turned off.
              </p>
              <div class="mt-2 flex items-center gap-2">
                <button
                  type="button"
                  onClick={confirmLockToggle}
                  class={`min-h-11 rounded-sm border border-red-400 bg-white px-2.5 py-1 text-xs font-medium text-red-900 hover:bg-red-100 dark:border-red-700 dark:bg-red-900/25 dark:text-red-100 dark:hover:bg-red-800 sm:min-h-0 ${FOCUS_RING}`}
                >
                  Lock this resource
                </button>
                <button
                  type="button"
                  onClick={cancelLockToggle}
                  class={`min-h-11 rounded-sm border border-border bg-surface px-2.5 py-1 text-xs font-medium text-muted hover:text-base-content hover:bg-surface-hover sm:min-h-0 ${FOCUS_RING}`}
                >
                  Cancel
                </button>
              </div>
            </div>
          </Show>

          <Show when={confirmingClear() && persisted() && !isDirty() && canClearAllOverrides()}>
            <div
              role="alert"
              class="rounded-sm border border-amber-300 bg-amber-50 px-3 py-2.5 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/25 dark:text-amber-100"
            >
              <p class="font-semibold">Clear all operator overrides for this resource?</p>
              <p class="mt-1 leading-relaxed">
                This restores normal monitoring and removes any maintenance window, remediation
                lock, automatic-action limits, priority, and operator note.
              </p>
              <div class="mt-2 flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => void handleClear()}
                  disabled={controlsDisabled()}
                  class={`min-h-11 rounded-sm border border-red-500 bg-red-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-red-700 disabled:opacity-50 sm:min-h-0 ${FOCUS_RING}`}
                >
                  {saving() ? 'Clearing…' : 'Clear overrides'}
                </button>
                <button
                  type="button"
                  onClick={() => setConfirmingClear(false)}
                  disabled={controlsDisabled()}
                  class={`min-h-11 rounded-sm border border-border bg-surface px-2.5 py-1 text-xs font-medium text-muted hover:text-base-content hover:bg-surface-hover disabled:opacity-50 sm:min-h-0 ${FOCUS_RING}`}
                >
                  Cancel
                </button>
              </div>
            </div>
          </Show>

          <Show
            when={
              (persisted() && !isDirty() && !confirmingClear() && canClearAllOverrides()) ||
              isDirty()
            }
          >
            <div class="flex items-center justify-end gap-2 pt-2 border-t border-border-subtle">
              <Show
                when={persisted() && !isDirty() && !confirmingClear() && canClearAllOverrides()}
              >
                <button
                  type="button"
                  onClick={() => setConfirmingClear(true)}
                  disabled={controlsDisabled()}
                  class={`min-h-11 px-2.5 py-1 text-xs font-medium text-muted hover:text-base-content hover:bg-surface-hover rounded-sm transition-colors disabled:opacity-50 sm:min-h-0 ${FOCUS_RING}`}
                >
                  Clear all overrides
                </button>
              </Show>
              <Show when={isDirty()}>
                <button
                  type="button"
                  onClick={handleDiscard}
                  disabled={controlsDisabled()}
                  class={`min-h-11 px-2.5 py-1 text-xs font-medium text-muted hover:text-base-content hover:bg-surface-hover rounded-sm transition-colors disabled:opacity-50 sm:min-h-0 ${FOCUS_RING}`}
                >
                  Discard
                </button>
                <button
                  type="button"
                  onClick={handleSave}
                  disabled={controlsDisabled() || Boolean(autoPolicyValidationError())}
                  class={`min-h-11 px-2.5 py-1 text-xs font-medium text-white bg-blue-600 hover:bg-blue-700 disabled:opacity-50 rounded-sm transition-colors sm:min-h-0 ${FOCUS_RING}`}
                >
                  {saving() ? 'Saving…' : 'Save overrides'}
                </button>
              </Show>
            </div>
          </Show>
        </Show>
      </Show>
    </section>
  );
};

export default ResourceOperatorStateSection;
