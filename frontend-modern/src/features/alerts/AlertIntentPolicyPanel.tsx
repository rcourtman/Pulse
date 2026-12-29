import {
  For,
  Show,
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  onCleanup,
  onMount,
  untrack,
} from 'solid-js';
import AlertTriangleIcon from 'lucide-solid/icons/alert-triangle';
import CheckCircleIcon from 'lucide-solid/icons/check-circle';
import InfoIcon from 'lucide-solid/icons/info';

import {
  AlertIntentPoliciesAPI,
  type AlertIntentPolicyDocument,
  type AlertIntentPolicyPreview,
  type AlertIntentRule,
  type AlertIntentSignal,
} from '@/api/alertIntentPolicies';
import {
  buildNormalMonitoringOperatorStateInput,
  getResourceOperatorMonitoringSummary,
  getResourceOperatorState,
  setResourceOperatorState,
  type ResourceOperatorState,
} from '@/api/resourceOperatorState';
import { onResourceOperatorStateChanged } from '@/api/resourceOperatorStateEvents';
import { Button } from '@/components/shared/Button';
import { CalloutCard } from '@/components/shared/CalloutCard';
import { Card } from '@/components/shared/Card';
import {
  formCheckbox,
  formControl,
  formField,
  formHelpText,
  formLabel,
} from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import { SearchableSelect } from '@/components/shared/SearchableSelect';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanWriteAlertPolicy } from '@/stores/sessionSettingsCapabilities';
import type { Resource } from '@/types/resource';
import { buildDockerHostIdentities } from '@/features/docker/dockerHostIdentity';
import { hasDockerRuntimeHostEvidence } from '@/utils/agentResources';
import {
  buildAlertIntentResourceOptions,
  getAlertIntentPolicySummary,
  getAlertIntentPreviewPresentation,
  getAlertIntentSignalLabel,
  listAlertIntentResourceOverrides,
  resolveAlertIntentDefaults,
  type AlertIntentResourceOption,
  type SavedAlertIntentOverrideItem,
} from '@/utils/alertIntentPresentation';
import { getOrgID } from '@/utils/apiClient';
import { getPreferredInfrastructureDisplayName } from '@/utils/resourceIdentity';
import { getServerNow } from '@/utils/relativeTimeClock';

const SIGNALS: ReadonlyArray<{ value: AlertIntentSignal; label: string }> = [
  { value: 'state.offline', label: 'Offline / powered off' },
  { value: 'incident.availability', label: 'Availability incident' },
  { value: 'metric.cpu', label: 'CPU threshold' },
  { value: 'metric.memory', label: 'Memory threshold' },
  { value: 'metric.disk', label: 'Disk threshold' },
  { value: 'metric.temperature', label: 'Temperature threshold' },
];

const MAX_GRACE_SECONDS = 30 * 24 * 60 * 60;

const durationSeconds = (
  value: string,
  label: string,
  options: { allowBlank?: boolean; positive?: boolean } = {},
): number | undefined => {
  const normalized = value.trim();
  if (normalized === '' && options.allowBlank) return undefined;
  if (!/^\d+$/.test(normalized)) {
    throw new Error(`${label} must be a whole number of seconds.`);
  }
  const parsed = Number(normalized);
  const minimum = options.positive ? 1 : 0;
  if (!Number.isSafeInteger(parsed) || parsed < minimum || parsed > MAX_GRACE_SECONDS) {
    throw new Error(
      `${label} must be between ${minimum} and ${MAX_GRACE_SECONDS.toLocaleString()} seconds.`,
    );
  }
  return parsed;
};

const ruleFor = (
  document: AlertIntentPolicyDocument | null,
  resourceId: string,
  signal: AlertIntentSignal,
): AlertIntentRule => document?.resources?.[resourceId]?.[signal] ?? {};

const optionalSecondsText = (value?: number): string => (value === undefined ? '' : String(value));

const operatorModeFromRule = (rule: AlertIntentRule): 'inherit' | 'honor' | 'ignore' =>
  rule.honorOperatorState === undefined ? 'inherit' : rule.honorOperatorState ? 'honor' : 'ignore';

const backupModeFromRule = (rule: AlertIntentRule): 'inherit' | 'enabled' | 'disabled' =>
  rule.backupOffline === undefined
    ? 'inherit'
    : rule.backupOffline.enabled
      ? 'enabled'
      : 'disabled';

const parseBackupWindow = (postGraceText: string, maxDeferralText: string) => ({
  postGraceSeconds: durationSeconds(postGraceText, 'Extra wait after a backup')!,
  maxDeferralSeconds: durationSeconds(maxDeferralText, 'Longest wait during a backup', {
    positive: true,
  })!,
});

const PREVIEW_OPERATOR_SUPPRESSION_KINDS: Record<string, 'muted' | 'expected_offline' | 'retired'> =
  {
    operator_muted: 'muted',
    operator_expected_offline: 'expected_offline',
    operator_retired: 'retired',
  };

const DISABLED_CONTROL_CLASS = `${formControl} disabled:cursor-not-allowed disabled:opacity-60`;
const DISABLED_CHECKBOX_CLASS = `${formCheckbox} disabled:cursor-not-allowed disabled:opacity-60`;
const DISABLED_SELECT_CLASS = 'disabled:cursor-not-allowed disabled:opacity-60';

function SecondsInput(props: {
  label: string;
  value: string;
  onInput: (value: string) => void;
  min?: number;
  disabled?: boolean;
  placeholder?: string;
  help?: string;
  ref?: (element: HTMLInputElement) => void;
}) {
  return (
    <label class={formField}>
      <span class={formLabel}>{props.label}</span>
      <input
        ref={props.ref}
        class={DISABLED_CONTROL_CLASS}
        type="number"
        inputMode="numeric"
        min={props.min ?? 0}
        max={MAX_GRACE_SECONDS}
        step="1"
        disabled={props.disabled}
        value={props.value}
        onInput={(event) => props.onInput(event.currentTarget.value)}
        placeholder={props.placeholder}
      />
      <Show when={props.help}>{(text) => <span class={formHelpText}>{text()}</span>}</Show>
    </label>
  );
}

function PolicyCheckbox(props: {
  label: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <label
      class={`flex items-center gap-3 rounded-md border border-border px-3 py-2${props.disabled ? ' opacity-60' : ''}`}
    >
      <input
        type="checkbox"
        class={DISABLED_CHECKBOX_CLASS}
        checked={props.checked}
        disabled={props.disabled}
        onChange={(event) => props.onChange(event.currentTarget.checked)}
      />
      <span class="text-sm text-base-content">{props.label}</span>
    </label>
  );
}

export interface AlertIntentPolicySelectionTarget {
  resourceId: string;
  signal: AlertIntentSignal;
  /** Names a target the resource list does not hold, such as a machine sensor. */
  label?: string;
  requestId: number;
}

export function AlertIntentPolicyPanel(props: {
  resources: readonly Resource[];
  selectionTarget?: AlertIntentPolicySelectionTarget | null;
}) {
  const [expanded, setExpanded] = createSignal(false);
  const [document, setDocument] = createSignal<AlertIntentPolicyDocument | null>(null);
  const [loading, setLoading] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);
  const [message, setMessage] = createSignal<string | null>(null);

  const [offlineGrace, setOfflineGrace] = createSignal('');
  const [availabilityGrace, setAvailabilityGrace] = createSignal('');
  const [honorOperatorState, setHonorOperatorState] = createSignal(true);
  const [backupAware, setBackupAware] = createSignal(false);
  const [backupPostGrace, setBackupPostGrace] = createSignal('60');
  const [backupMaxDeferral, setBackupMaxDeferral] = createSignal('3600');

  const sortedResources = createMemo(() =>
    [...props.resources]
      .filter((resource) => resource.id?.trim())
      .sort((a, b) =>
        getPreferredInfrastructureDisplayName(a).localeCompare(
          getPreferredInfrastructureDisplayName(b),
        ),
      ),
  );
  // A row can target a child alert resource (a machine disk or sensor) that
  // is not itself a listed resource. It joins the options under the row's own
  // label rather than the selection falling back to an unrelated resource.
  const [targetOption, setTargetOption] = createSignal<AlertIntentResourceOption | null>(null);
  const dockerHostIdentities = createMemo(() =>
    buildDockerHostIdentities(props.resources.filter(hasDockerRuntimeHostEvidence)),
  );
  const listedResourceOptions = createMemo<AlertIntentResourceOption[]>(() =>
    buildAlertIntentResourceOptions(sortedResources(), (resource) =>
      hasDockerRuntimeHostEvidence(resource) ? dockerHostIdentities().qualifierFor(resource) : null,
    ),
  );
  const listedResourceLabelById = createMemo(
    () => new Map(listedResourceOptions().map((option) => [option.id, option.label])),
  );
  const resourceOptions = createMemo<AlertIntentResourceOption[]>(() => {
    const listed = listedResourceOptions();
    const target = targetOption();
    return target && !listed.some((option) => option.id === target.id)
      ? [target, ...listed]
      : listed;
  });
  const [resourceId, setResourceId] = createSignal('');
  const [signal, setSignal] = createSignal<AlertIntentSignal>('state.offline');
  const signalOptions = createMemo<ReadonlyArray<{ value: AlertIntentSignal; label: string }>>(
    () => {
      const current = signal();
      if (SIGNALS.some((item) => item.value === current)) {
        return SIGNALS;
      }
      return [...SIGNALS, { value: current, label: getAlertIntentSignalLabel(current) }];
    },
  );
  const savedOverrides = createMemo(() => {
    const labels = listedResourceLabelById();
    const target = targetOption();
    return listAlertIntentResourceOverrides(document())
      .map((item) => {
        const listedLabel = labels.get(item.resourceId);
        const fallbackLabel =
          target && target.id === item.resourceId ? target.label : item.resourceId;
        return {
          ...item,
          resourceLabel: listedLabel ?? fallbackLabel,
          inInventory: listedLabel !== undefined,
        };
      })
      .sort(
        (left, right) =>
          left.resourceLabel.localeCompare(right.resourceLabel) ||
          left.signalLabel.localeCompare(right.signalLabel),
      );
  });
  const [overrideGrace, setOverrideGrace] = createSignal('');
  const [overrideOperatorMode, setOverrideOperatorMode] = createSignal<
    'inherit' | 'honor' | 'ignore'
  >('inherit');
  const [overrideBackupMode, setOverrideBackupMode] = createSignal<
    'inherit' | 'enabled' | 'disabled'
  >('inherit');
  const [overrideBackupPostGrace, setOverrideBackupPostGrace] = createSignal('60');
  const [overrideBackupMaxDeferral, setOverrideBackupMaxDeferral] = createSignal('3600');
  const [previewBackupActive, setPreviewBackupActive] = createSignal(false);
  const [previewing, setPreviewing] = createSignal(false);
  const [preview, setPreview] = createSignal<AlertIntentPolicyPreview | null>(null);
  const [confirmingRemove, setConfirmingRemove] = createSignal(false);
  const [selectedOperatorState, setSelectedOperatorState] =
    createSignal<ResourceOperatorState | null>(null);
  const [resumingMonitoring, setResumingMonitoring] = createSignal(false);
  const canEditMonitoring = () =>
    !presentationPolicyIsReadOnly() && sessionCanWriteMonitoringMetadata();
  const panelContentId = `alert-intent-policy-content-${createUniqueId()}`;
  let panelElement: HTMLDivElement | undefined;
  let overrideGraceInputRef: HTMLInputElement | undefined;
  let signalSelectRef: HTMLSelectElement | undefined;
  let previewButtonRef: HTMLButtonElement | undefined;
  let removeOverrideButtonRef: HTMLButtonElement | undefined;
  let cancelRemoveButtonRef: HTMLButtonElement | undefined;
  const org = getOrgID() || 'default';
  const requestOptions = { expectedOrgID: org, retry: false } as const;
  let disposed = false;
  let loadSeq = 0;
  let previewSeq = 0;
  let operatorStateSeq = 0;
  const isCurrentReader = () => !disposed && (getOrgID() || 'default') === org;
  const invalidatePreview = () => {
    ++previewSeq;
    setPreview(null);
    setPreviewing(false);
  };
  onCleanup(() => {
    disposed = true;
    ++loadSeq;
    ++previewSeq;
    ++operatorStateSeq;
  });

  const focusWhenAvailable = (target: HTMLElement | undefined) => {
    queueMicrotask(() => {
      if (target?.isConnected && !(target as HTMLButtonElement).disabled) {
        target.focus();
      }
    });
  };

  const selectedResource = createMemo(() =>
    sortedResources().find((resource) => resource.id === resourceId()),
  );
  const selectedResourceLabel = createMemo(
    () =>
      resourceOptions().find((option) => option.id === resourceId())?.label ??
      resourceId() ??
      'this resource',
  );
  const selectedSignalLabel = createMemo(
    () =>
      signalOptions().find((item) => item.value === signal())?.label ??
      getAlertIntentSignalLabel(signal()),
  );
  // Mirrors PUT /api/alerts/intent-policies (`requireAlertPolicyManager` + `monitoring:write`)
  // and read-only presentation policy.
  const isReadOnly = () => presentationPolicyIsReadOnly() || !sessionCanWriteAlertPolicy();
  const resolvedDefaults = createMemo(() => resolveAlertIntentDefaults(document()));
  const hasUnsavedDefaultChanges = createMemo(() => {
    if (!document()) return false;
    const saved = resolvedDefaults();
    return (
      offlineGrace().trim() !== optionalSecondsText(saved.offlineGraceSeconds) ||
      availabilityGrace().trim() !== optionalSecondsText(saved.availabilityGraceSeconds) ||
      honorOperatorState() !== saved.honorOperatorState ||
      backupAware() !== saved.backupOffline.enabled ||
      (backupAware() &&
        (backupPostGrace().trim() !== String(saved.backupOffline.postGraceSeconds) ||
          backupMaxDeferral().trim() !== String(saved.backupOffline.maxDeferralSeconds)))
    );
  });
  const policySummary = createMemo(() => getAlertIntentPolicySummary(document()));
  const savedOverrideRule = createMemo(() => ruleFor(document(), resourceId(), signal()));
  const hasUnsavedOverrideChanges = createMemo(() => {
    const saved = savedOverrideRule();
    if (
      overrideGrace().trim() !== optionalSecondsText(saved.graceSeconds) ||
      overrideOperatorMode() !== operatorModeFromRule(saved)
    ) {
      return true;
    }
    if (signal() !== 'state.offline') return false;
    return (
      overrideBackupMode() !== backupModeFromRule(saved) ||
      (overrideBackupMode() === 'enabled' &&
        (overrideBackupPostGrace().trim() !== String(saved.backupOffline?.postGraceSeconds ?? 60) ||
          overrideBackupMaxDeferral().trim() !==
            String(saved.backupOffline?.maxDeferralSeconds ?? 3600)))
    );
  });

  const syncDefaultFields = (loaded: AlertIntentPolicyDocument) => {
    const defaults = resolveAlertIntentDefaults(loaded);
    setOfflineGrace(optionalSecondsText(defaults.offlineGraceSeconds));
    setAvailabilityGrace(optionalSecondsText(defaults.availabilityGraceSeconds));
    setHonorOperatorState(defaults.honorOperatorState);
    setBackupAware(defaults.backupOffline.enabled);
    setBackupPostGrace(String(defaults.backupOffline.postGraceSeconds));
    setBackupMaxDeferral(String(defaults.backupOffline.maxDeferralSeconds));
  };

  const load = async () => {
    if (!isCurrentReader()) return;
    const seq = ++loadSeq;
    invalidatePreview();
    setLoading(true);
    setError(null);
    try {
      const loaded = await AlertIntentPoliciesAPI.get(requestOptions);
      if (!isCurrentReader() || seq !== loadSeq) return;
      setDocument(loaded);
      syncDefaultFields(loaded);
      if (!resourceId() && resourceOptions().length > 0) setResourceId(resourceOptions()[0].id);
    } catch (cause) {
      if (!isCurrentReader() || seq !== loadSeq) return;
      setError(cause instanceof Error ? cause.message : 'Failed to load alert intent policies.');
    } finally {
      if (isCurrentReader() && seq === loadSeq) setLoading(false);
    }
  };

  onMount(() => void load());

  createEffect(() => {
    const options = resourceOptions();
    const selected = resourceId();
    if (options.length === 0) {
      if (selected) setResourceId('');
      return;
    }
    if (!options.some((option) => option.id === selected)) {
      setResourceId(options[0].id);
    }
  });

  createEffect(() => {
    const target = props.selectionTarget;
    if (!target) return;
    const requestId = target.requestId;
    // Untracked: a later inventory change must not replay this handoff over
    // a selection the operator has changed since.
    const listed = untrack(() =>
      sortedResources().some((resource) => resource.id === target.resourceId),
    );
    setTargetOption(
      listed ? null : { id: target.resourceId, label: target.label?.trim() || target.resourceId },
    );
    setResourceId(target.resourceId);
    setSignal(target.signal);
    setExpanded(true);
    queueMicrotask(() => {
      if (props.selectionTarget?.requestId !== requestId) return;
      panelElement?.scrollIntoView?.({ behavior: 'smooth', block: 'start' });
    });
  });

  createEffect(() => {
    const current = ruleFor(document(), resourceId(), signal());
    setOverrideGrace(optionalSecondsText(current.graceSeconds));
    setOverrideOperatorMode(operatorModeFromRule(current));
    setOverrideBackupMode(backupModeFromRule(current));
    setOverrideBackupPostGrace(String(current.backupOffline?.postGraceSeconds ?? 60));
    setOverrideBackupMaxDeferral(String(current.backupOffline?.maxDeferralSeconds ?? 3600));
    invalidatePreview();
    setConfirmingRemove(false);
  });

  const selectedResourceId = createMemo(() => selectedResource()?.id ?? '');

  createEffect(() => {
    if (!expanded()) {
      setConfirmingRemove(false);
      return;
    }
    const targetId = selectedResourceId();
    const seq = ++operatorStateSeq;
    setSelectedOperatorState(null);
    if (!targetId) return;
    void getResourceOperatorState(targetId, requestOptions)
      .then((state) => {
        if (!isCurrentReader() || seq !== operatorStateSeq || selectedResourceId() !== targetId) {
          return;
        }
        setSelectedOperatorState(state);
      })
      .catch(() => {
        // Keep the override/preview form usable if the operator-state lookup fails.
      });
  });

  onCleanup(
    onResourceOperatorStateChanged((changedResourceId, nextState, eventOrgId) => {
      if (
        !isCurrentReader() ||
        (eventOrgId && eventOrgId !== org) ||
        selectedResourceId() !== changedResourceId
      ) {
        return;
      }
      ++operatorStateSeq;
      setSelectedOperatorState(nextState);
      invalidatePreview();
    }),
  );

  const selectedOperatorSummary = createMemo(() =>
    getResourceOperatorMonitoringSummary(selectedOperatorState()),
  );

  const previewOperatorSuppressionKind = createMemo(
    () => PREVIEW_OPERATOR_SUPPRESSION_KINDS[preview()?.reason?.trim().toLowerCase() ?? ''] ?? null,
  );

  const persist = async (
    next: AlertIntentPolicyDocument,
    successMessage: string,
    options: { syncDefaults?: boolean } = {},
  ) => {
    if (!isCurrentReader() || saving()) return;
    invalidatePreview();
    setSaving(true);
    setError(null);
    setMessage(null);
    try {
      const updated = await AlertIntentPoliciesAPI.update(next, requestOptions);
      if (!isCurrentReader()) return;
      setDocument(updated);
      if (options.syncDefaults) syncDefaultFields(updated);
      setMessage(successMessage);
    } catch (cause) {
      if (!isCurrentReader()) return;
      setError(cause instanceof Error ? cause.message : 'Failed to save alert intent policies.');
    } finally {
      if (isCurrentReader()) setSaving(false);
    }
  };

  const saveDefaults = async () => {
    const current = document();
    if (!current || isReadOnly()) return;
    let guestOfflineGrace: number | undefined;
    let defaultAvailabilityGrace: number | undefined;
    let backupWindow: { postGraceSeconds: number; maxDeferralSeconds: number } | undefined;
    try {
      guestOfflineGrace = durationSeconds(offlineGrace(), 'VM / container powered-off tolerance', {
        allowBlank: true,
      });
      defaultAvailabilityGrace = durationSeconds(
        availabilityGrace(),
        'Wait before an availability alert',
        { allowBlank: true },
      );
      if (backupAware()) {
        backupWindow = parseBackupWindow(backupPostGrace(), backupMaxDeferral());
      }
    } catch (cause) {
      setMessage(null);
      setError(cause instanceof Error ? cause.message : 'Invalid alert tolerance.');
      return;
    }
    const next = structuredClone(current);
    next.resourceTypes ??= {};
    next.resourceTypes.guest ??= {};
    const guestOffline: AlertIntentRule = {
      ...(next.resourceTypes.guest['state.offline'] ?? {}),
      honorOperatorState: honorOperatorState(),
      backupOffline: backupWindow ? { enabled: true, ...backupWindow } : { enabled: false },
    };
    if (guestOfflineGrace === undefined) delete guestOffline.graceSeconds;
    else guestOffline.graceSeconds = guestOfflineGrace;
    next.resourceTypes.guest['state.offline'] = guestOffline;
    next.defaults ??= {};
    const availability: AlertIntentRule = {
      ...(next.defaults['incident.availability'] ?? {}),
      honorOperatorState: honorOperatorState(),
    };
    if (defaultAvailabilityGrace === undefined) delete availability.graceSeconds;
    else availability.graceSeconds = defaultAvailabilityGrace;
    next.defaults['incident.availability'] = availability;
    await persist(next, 'Defaults saved.', { syncDefaults: true });
  };

  const saveOverride = async () => {
    const current = document();
    const id = resourceId();
    if (!current || !id || isReadOnly()) return;
    let grace: number | undefined;
    let backupWindow: { postGraceSeconds: number; maxDeferralSeconds: number } | undefined;
    try {
      grace = durationSeconds(overrideGrace(), 'Wait before alerting', { allowBlank: true });
      if (signal() === 'state.offline' && overrideBackupMode() === 'enabled') {
        backupWindow = parseBackupWindow(overrideBackupPostGrace(), overrideBackupMaxDeferral());
      }
    } catch (cause) {
      setMessage(null);
      setError(cause instanceof Error ? cause.message : 'Invalid alert tolerance.');
      return;
    }
    const next = structuredClone(current);
    next.resources ??= {};
    next.resources[id] ??= {};
    const rule: AlertIntentRule = {};
    if (grace !== undefined) rule.graceSeconds = grace;
    if (overrideOperatorMode() !== 'inherit') {
      rule.honorOperatorState = overrideOperatorMode() === 'honor';
    }
    if (signal() === 'state.offline' && overrideBackupMode() !== 'inherit') {
      rule.backupOffline = {
        enabled: overrideBackupMode() === 'enabled',
        ...(backupWindow ?? {}),
      };
    }
    if (Object.keys(rule).length === 0) {
      delete next.resources[id][signal()];
      if (Object.keys(next.resources[id]).length === 0) delete next.resources[id];
    } else {
      next.resources[id][signal()] = rule;
    }
    await persist(next, 'Override saved.');
    if (isCurrentReader()) setConfirmingRemove(false);
  };

  const removeOverride = async () => {
    const current = document();
    const id = resourceId();
    if (!current || !id || isReadOnly() || !current.resources?.[id]?.[signal()]) return;
    const next = structuredClone(current);
    delete next.resources?.[id]?.[signal()];
    if (next.resources?.[id] && Object.keys(next.resources[id]).length === 0) {
      delete next.resources[id];
    }
    await persist(next, 'Override removed.');
    if (!isCurrentReader()) return;
    setConfirmingRemove(false);
    focusWhenAvailable(overrideGraceInputRef);
  };

  const openRemoveConfirm = () => {
    if (isReadOnly()) return;
    setConfirmingRemove(true);
    focusWhenAvailable(cancelRemoveButtonRef);
  };

  const cancelRemoveConfirm = (restoreFocus = false) => {
    setConfirmingRemove(false);
    if (restoreFocus) focusWhenAvailable(removeOverrideButtonRef);
  };

  const runPreview = async () => {
    const resource = selectedResource();
    if (!isCurrentReader() || !resource) return;
    const seq = ++previewSeq;
    const targetSignal = signal();
    const targetBackupActive = previewBackupActive();
    setPreviewing(true);
    setError(null);
    try {
      const previewNowIso = new Date(getServerNow()).toISOString();
      const result = await AlertIntentPoliciesAPI.preview(
        {
          resourceId: resource.id,
          resourceType: resource.type,
          signal: targetSignal,
          conditionActive: true,
          firstMatchedAt: previewNowIso,
          ...(targetSignal === 'state.offline'
            ? { backupActive: targetBackupActive, backupObservedAt: previewNowIso }
            : {}),
        },
        requestOptions,
      );
      if (!isCurrentReader() || seq !== previewSeq) return;
      setPreview(result);
    } catch (cause) {
      if (!isCurrentReader() || seq !== previewSeq) return;
      setMessage(null);
      setError(cause instanceof Error ? cause.message : 'Failed to preview alert intent policy.');
    } finally {
      if (isCurrentReader() && seq === previewSeq) setPreviewing(false);
    }
  };

  const resumeSelectedResourceMonitoring = async () => {
    const resource = selectedResource();
    if (!resource || !canEditMonitoring() || resumingMonitoring() || !isCurrentReader()) return;
    setResumingMonitoring(true);
    setError(null);
    setMessage(null);
    const shouldRefreshPreview = preview()?.resourceId === resource.id;
    try {
      const latest =
        (await getResourceOperatorState(resource.id, requestOptions).catch(() => null)) ??
        selectedOperatorState();
      if (!isCurrentReader()) return;
      const persisted = await setResourceOperatorState(
        resource.id,
        buildNormalMonitoringOperatorStateInput(latest),
        requestOptions,
      );
      if (!isCurrentReader()) return;
      if (selectedResource()?.id === resource.id) {
        ++operatorStateSeq;
        setSelectedOperatorState(persisted);
      }
      setMessage(
        `Normal monitoring restored for ${getPreferredInfrastructureDisplayName(resource)}.`,
      );
      if (shouldRefreshPreview && selectedResource()?.id === resource.id) {
        await runPreview();
      }
    } catch (cause) {
      if (!isCurrentReader()) return;
      setError(cause instanceof Error ? cause.message : 'Failed to restore normal monitoring.');
    } finally {
      if (isCurrentReader()) setResumingMonitoring(false);
    }
  };

  const selectSavedOverride = (
    item: SavedAlertIntentOverrideItem & { resourceLabel: string; inInventory: boolean },
  ) => {
    if (!item.inInventory) {
      setTargetOption((existing) =>
        existing && existing.id === item.resourceId
          ? existing
          : { id: item.resourceId, label: item.resourceLabel },
      );
    }
    setResourceId(item.resourceId);
    setSignal(item.signal as AlertIntentSignal);
    setConfirmingRemove(false);
    queueMicrotask(() => {
      const target = isReadOnly()
        ? previewButtonRef?.isConnected && !previewButtonRef.disabled
          ? previewButtonRef
          : signalSelectRef
        : overrideGraceInputRef;
      if (target?.isConnected && !target.disabled) target.focus();
    });
  };

  const hasSelectedOverride = createMemo(() =>
    Boolean(document()?.resources?.[resourceId()]?.[signal()]),
  );

  return (
    <Card
      id="alert-intent-policy-panel"
      ref={panelElement}
      padding="sm"
      class="space-y-3 scroll-mt-24 sm:px-4 sm:py-3"
    >
      <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
        <div class="min-w-0">
          <h2 class="text-sm font-semibold text-base-content">Alert delays and exceptions</h2>
          <p class="mt-0.5 text-xs text-muted">
            Wait out short blips, stay quiet during maintenance, and wait longer while a backup
            runs.
          </p>
          <Show when={policySummary()}>
            {(summary) => (
              <p class="mt-1 text-xs font-medium text-base-content/85" data-alert-intent-summary>
                {summary()}
              </p>
            )}
          </Show>
        </div>
        <Button
          variant="secondary"
          size="sm"
          aria-expanded={expanded()}
          aria-controls={panelContentId}
          class="shrink-0 self-start whitespace-nowrap sm:self-center"
          onClick={() => setExpanded((value) => !value)}
        >
          {expanded() ? 'Hide policies' : 'Configure policies'}
        </Button>
      </div>

      <Show when={error()}>
        {(text) => (
          <CalloutCard
            role="alert"
            tone="danger"
            scale="compact"
            icon={<AlertTriangleIcon class="h-4 w-4" aria-hidden="true" />}
            description={text()}
          >
            <Show when={!document()}>
              <div class="pt-1">
                <Button
                  variant="secondary"
                  size="sm"
                  isLoading={loading()}
                  aria-busy={loading()}
                  disabled={loading()}
                  onClick={() => void load()}
                >
                  Retry
                </Button>
              </div>
            </Show>
          </CalloutCard>
        )}
      </Show>
      <Show when={message()}>
        {(text) => (
          <CalloutCard
            role="status"
            tone="success"
            scale="compact"
            icon={<CheckCircleIcon class="h-4 w-4" aria-hidden="true" />}
            description={text()}
          />
        )}
      </Show>

      <Show when={expanded()}>
        <div id={panelContentId} class="space-y-4">
          <Show
            when={!loading() && document()}
            fallback={
              <Show
                when={loading()}
                fallback={
                  <p class="border-t border-border pt-4 text-sm text-muted">
                    Alert delays are unavailable until they load.
                  </p>
                }
              >
                <div role="status" class="border-t border-border pt-4 text-sm text-muted">
                  Loading alert delays…
                </div>
              </Show>
            }
          >
            <div class="grid gap-4 border-t border-border pt-4 sm:grid-cols-2 lg:grid-cols-3">
              <SecondsInput
                label="VM / container powered-off tolerance (seconds)"
                value={offlineGrace()}
                disabled={isReadOnly()}
                onInput={setOfflineGrace}
                placeholder="Use the built-in delay"
                help="Blank uses the built-in delay. 0 alerts the first time it is seen stopped."
              />
              <SecondsInput
                label="Wait before an availability alert (seconds)"
                value={availabilityGrace()}
                disabled={isReadOnly()}
                onInput={setAvailabilityGrace}
                placeholder="Use the built-in delay"
              />
              <PolicyCheckbox
                label="Stay quiet during maintenance or when expected offline"
                checked={honorOperatorState()}
                disabled={isReadOnly()}
                onChange={setHonorOperatorState}
              />
              <PolicyCheckbox
                label="Wait longer while a Proxmox backup runs"
                checked={backupAware()}
                disabled={isReadOnly()}
                onChange={setBackupAware}
              />
              <SecondsInput
                label="Extra wait after a backup (seconds)"
                value={backupPostGrace()}
                disabled={isReadOnly() || !backupAware()}
                onInput={setBackupPostGrace}
              />
              <SecondsInput
                label="Longest wait during a backup (seconds)"
                min={1}
                value={backupMaxDeferral()}
                disabled={isReadOnly() || !backupAware()}
                onInput={setBackupMaxDeferral}
                help="Pulse alerts after this even if the backup still looks active."
              />
            </div>
            <Show when={hasUnsavedDefaultChanges() && !isReadOnly()}>
              <p role="status" class="text-xs text-amber-700 dark:text-amber-300">
                Defaults have unsaved edits. Save them to apply them to alerts and preview.
              </p>
            </Show>
            <Show when={!isReadOnly()}>
              <div class="flex justify-end">
                <Button
                  variant="primary"
                  isLoading={saving()}
                  aria-busy={saving()}
                  disabled={saving()}
                  onClick={() => void saveDefaults()}
                >
                  Save defaults
                </Button>
              </div>
            </Show>

            <div class="space-y-4 border-t border-border pt-4">
              <div>
                <h3 class="text-sm font-semibold text-base-content">
                  Per-resource override and preview
                </h3>
                <p class="mt-1 text-xs text-muted">
                  A value set here replaces the default for this resource only.
                </p>
              </div>
              <Show when={savedOverrides().length > 0}>
                <div class="space-y-2 rounded-md border border-border bg-surface-alt/60 p-3">
                  <div class="flex flex-wrap items-center justify-between gap-2">
                    <h4 class="text-xs font-semibold uppercase tracking-wide text-muted">
                      Saved resource overrides ({savedOverrides().length})
                    </h4>
                  </div>
                  <ul data-testid="alert-intent-saved-overrides" class="divide-y divide-border">
                    <For each={savedOverrides()}>
                      {(item) => {
                        const isSelected = () =>
                          resourceId() === item.resourceId && signal() === item.signal;
                        return (
                          <li
                            aria-current={isSelected() ? 'true' : undefined}
                            class="flex flex-col gap-2 py-2 first:pt-0 last:pb-0 sm:flex-row sm:items-center sm:justify-between"
                          >
                            <div class="min-w-0 space-y-0.5">
                              <div class="flex flex-wrap items-center gap-1.5 text-xs">
                                <span
                                  class="break-all font-medium text-base-content"
                                  title={item.resourceId}
                                >
                                  {item.resourceLabel}
                                </span>
                                <span class="text-muted">·</span>
                                <span class="text-muted">{item.signalLabel}</span>
                                <Show when={!item.inInventory}>
                                  <span class="rounded-sm border border-border bg-surface px-1.5 py-0.5 text-[11px] font-medium text-muted">
                                    Not in current inventory
                                  </span>
                                </Show>
                              </div>
                              <p class="text-xs text-muted">{item.summary}</p>
                            </div>
                            <div class="shrink-0">
                              <Show
                                when={!isSelected()}
                                fallback={
                                  <span class="inline-flex items-center rounded-md border border-blue-200 bg-blue-50 px-2 py-1 text-xs font-medium text-blue-700 dark:border-blue-800 dark:bg-blue-950/40 dark:text-blue-300">
                                    {isReadOnly() ? 'Viewing' : 'Editing'}
                                  </span>
                                }
                              >
                                <Button
                                  variant="secondary"
                                  size="sm"
                                  aria-label={`${isReadOnly() ? 'View' : 'Edit'} ${item.resourceLabel} ${item.signalLabel} override`}
                                  onClick={() => selectSavedOverride(item)}
                                >
                                  {isReadOnly() ? 'View' : 'Edit'}
                                </Button>
                              </Show>
                            </div>
                          </li>
                        );
                      }}
                    </For>
                  </ul>
                </div>
              </Show>
              <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                <SearchableSelect
                  label="Resource"
                  optionNoun="resource"
                  options={resourceOptions()}
                  value={resourceId()}
                  onChange={setResourceId}
                  fieldClass="lg:col-span-2"
                />
                <FormSelect
                  ref={(el) => {
                    signalSelectRef = el;
                  }}
                  label="Signal"
                  value={signal()}
                  onChange={(event) => setSignal(event.currentTarget.value as AlertIntentSignal)}
                >
                  <For each={signalOptions()}>
                    {(item) => <option value={item.value}>{item.label}</option>}
                  </For>
                </FormSelect>
                <SecondsInput
                  ref={(el) => {
                    overrideGraceInputRef = el;
                  }}
                  label="Wait before alerting (seconds)"
                  value={overrideGrace()}
                  disabled={isReadOnly()}
                  onInput={setOverrideGrace}
                  placeholder="Inherit"
                  help="Leave blank to inherit. 0 means no wait."
                />
                <FormSelect
                  label="Maintenance and muting"
                  value={overrideOperatorMode()}
                  disabled={isReadOnly()}
                  selectClass={DISABLED_SELECT_CLASS}
                  help="Decides whether this signal follows the resource's monitoring mode."
                  onChange={(event) =>
                    setOverrideOperatorMode(
                      event.currentTarget.value as 'inherit' | 'honor' | 'ignore',
                    )
                  }
                >
                  <option value="inherit">Inherit</option>
                  <option value="honor">Stay quiet</option>
                  <option value="ignore">Alert anyway</option>
                </FormSelect>
                <Show when={signal() === 'state.offline'}>
                  <FormSelect
                    label="During backups"
                    value={overrideBackupMode()}
                    disabled={isReadOnly()}
                    selectClass={DISABLED_SELECT_CLASS}
                    onChange={(event) =>
                      setOverrideBackupMode(
                        event.currentTarget.value as 'inherit' | 'enabled' | 'disabled',
                      )
                    }
                  >
                    <option value="inherit">Inherit</option>
                    <option value="enabled">Wait longer during backups</option>
                    <option value="disabled">No extra wait</option>
                  </FormSelect>
                  <SecondsInput
                    label="Extra wait after a backup (seconds)"
                    value={overrideBackupPostGrace()}
                    disabled={isReadOnly() || overrideBackupMode() !== 'enabled'}
                    onInput={setOverrideBackupPostGrace}
                  />
                  <SecondsInput
                    label="Longest wait during a backup (seconds)"
                    min={1}
                    value={overrideBackupMaxDeferral()}
                    disabled={isReadOnly() || overrideBackupMode() !== 'enabled'}
                    onInput={setOverrideBackupMaxDeferral}
                  />
                  <PolicyCheckbox
                    label="Preview with backup active"
                    checked={previewBackupActive()}
                    onChange={(checked) => {
                      setPreviewBackupActive(checked);
                      invalidatePreview();
                    }}
                  />
                </Show>
              </div>
              <Show when={selectedResource() && selectedOperatorSummary()}>
                {(summary) => (
                  <div
                    role="status"
                    data-testid="alert-intent-resource-operator-state"
                    class="flex flex-col gap-2 rounded-md border border-amber-200 bg-amber-50 px-3 py-2.5 text-xs text-amber-900 sm:flex-row sm:items-center sm:justify-between dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-100"
                  >
                    <div class="min-w-0 space-y-0.5">
                      <p class="font-medium">Resource monitoring mode: {summary().badgeLabel}</p>
                      <p class="text-[11px] opacity-90">
                        {summary().kind === 'retired'
                          ? `${getPreferredInfrastructureDisplayName(selectedResource()!)} is retired from monitoring. Restore Active lifecycle in the resource's Manage tab to resume alerts.`
                          : `${summary().title} Maintenance and muting above only decides whether this signal follows it.`}
                      </p>
                    </div>
                    <Show when={canEditMonitoring() && summary().canQuickResume}>
                      <div class="shrink-0">
                        <Button
                          variant="secondary"
                          size="sm"
                          isLoading={resumingMonitoring()}
                          aria-busy={resumingMonitoring()}
                          disabled={resumingMonitoring() || saving()}
                          onClick={() => void resumeSelectedResourceMonitoring()}
                        >
                          {resumingMonitoring() ? 'Resuming…' : 'Resume normal monitoring'}
                        </Button>
                      </div>
                    </Show>
                  </div>
                )}
              </Show>
              <Show when={!selectedResource()}>
                <p class="text-xs text-muted">
                  Preview is available for listed resources, not machine disks or sensors.
                </p>
              </Show>
              <Show when={selectedResource() && !isReadOnly() && hasUnsavedOverrideChanges()}>
                <p role="status" class="text-xs text-amber-700 dark:text-amber-300">
                  Preview checks the saved policy. Save override first to preview your edits.
                </p>
              </Show>
              <Show when={!isReadOnly() && hasSelectedOverride() && confirmingRemove()}>
                <div
                  role="region"
                  aria-label="Confirm override removal"
                  class="flex flex-col gap-2 rounded-md border border-red-200 bg-red-50 px-3 py-2.5 text-xs text-red-900 sm:flex-row sm:items-center sm:justify-between dark:border-red-800 dark:bg-red-950/30 dark:text-red-100"
                  onKeyDown={(event) => {
                    if (event.key === 'Escape') {
                      event.preventDefault();
                      cancelRemoveConfirm(true);
                    }
                  }}
                >
                  <span class="min-w-0 flex-1 break-words">
                    Remove override for <span class="font-medium">{selectedResourceLabel()}</span> (
                    {selectedSignalLabel()})?
                  </span>
                  <div class="flex flex-wrap items-center justify-end gap-2 shrink-0">
                    <Button
                      ref={(el) => {
                        cancelRemoveButtonRef = el;
                      }}
                      variant="secondary"
                      size="sm"
                      disabled={saving()}
                      onClick={() => cancelRemoveConfirm(true)}
                    >
                      Cancel
                    </Button>
                    <Button
                      variant="danger"
                      size="sm"
                      isLoading={saving()}
                      aria-busy={saving()}
                      disabled={saving()}
                      onClick={() => void removeOverride()}
                    >
                      Confirm remove
                    </Button>
                  </div>
                </div>
              </Show>
              <div class="flex flex-wrap justify-end gap-2">
                <Show when={!isReadOnly() && hasSelectedOverride() && !confirmingRemove()}>
                  <Button
                    ref={(el) => {
                      removeOverrideButtonRef = el;
                    }}
                    variant="danger"
                    disabled={saving()}
                    onClick={openRemoveConfirm}
                  >
                    Remove override
                  </Button>
                </Show>
                <Button
                  ref={(el) => {
                    previewButtonRef = el;
                  }}
                  variant="secondary"
                  isLoading={previewing()}
                  aria-busy={previewing()}
                  disabled={!selectedResource() || previewing()}
                  title={
                    selectedResource()
                      ? undefined
                      : 'Preview is available for listed resources, not machine disks or sensors.'
                  }
                  onClick={() => void runPreview()}
                >
                  Preview current policy
                </Button>
                <Show when={!isReadOnly()}>
                  <Button
                    variant="primary"
                    isLoading={saving()}
                    aria-busy={saving()}
                    disabled={!resourceId() || saving()}
                    onClick={() => void saveOverride()}
                  >
                    Save override
                  </Button>
                </Show>
              </div>
              <Show when={preview()}>
                {(result) => {
                  const presentation = createMemo(() =>
                    getAlertIntentPreviewPresentation(result()),
                  );
                  return (
                    <CalloutCard
                      role="status"
                      tone={presentation().tone}
                      scale="compact"
                      icon={
                        presentation().tone === 'info' ? (
                          <InfoIcon class="h-4 w-4" aria-hidden="true" />
                        ) : (
                          <AlertTriangleIcon class="h-4 w-4" aria-hidden="true" />
                        )
                      }
                      title={presentation().title}
                      description={presentation().summaryLine}
                    >
                      <Show when={presentation().sourceSummary}>
                        {(sourceSummary) => (
                          <p
                            data-testid="alert-intent-preview-provenance"
                            class="mt-1 text-xs opacity-90"
                          >
                            {sourceSummary()}
                          </p>
                        )}
                      </Show>
                      <Show when={presentation().contexts.length > 0}>
                        <ul class="mt-1.5 space-y-1 text-xs">
                          <For each={presentation().contexts}>
                            {(ctx) => (
                              <li class="break-words">
                                {ctx.label}
                                <Show when={ctx.expiresAt}>
                                  {(expires) => (
                                    <>
                                      {' '}
                                      (until{' '}
                                      <time dateTime={expires().raw} title={expires().utcTitle}>
                                        {expires().display}
                                      </time>
                                      )
                                    </>
                                  )}
                                </Show>
                              </li>
                            )}
                          </For>
                        </ul>
                      </Show>
                      <Show when={presentation().warnings.length > 0}>
                        <ul class="mt-1.5 list-disc space-y-0.5 pl-4 text-xs">
                          <For each={presentation().warnings}>
                            {(warning) => <li class="break-words">{warning}</li>}
                          </For>
                        </ul>
                      </Show>
                      <Show when={!selectedOperatorSummary() && previewOperatorSuppressionKind()}>
                        <p class="mt-1.5 text-xs opacity-90">
                          Maintenance and muting above only decides whether this signal follows the
                          resource&apos;s monitoring mode. Restore Normal monitoring in the
                          resource&apos;s Manage tab (or under Proxmox → Backups → Backup servers
                          for an API-only PBS server).
                        </p>
                      </Show>
                    </CalloutCard>
                  );
                }}
              </Show>
            </div>
          </Show>
        </div>
      </Show>
    </Card>
  );
}
