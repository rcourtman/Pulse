import { keepButtonFocus } from '@/utils/focusIfLost';
import {
  For,
  Show,
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  on,
  onCleanup,
  onMount,
  untrack,
} from 'solid-js';
import { createStore } from 'solid-js/store';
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
  ALERT_INTENT_SIGNALS,
  buildAlertIntentResourceOptions,
  formatAlertIntentError,
  getAlertIntentPolicySummary,
  getAlertIntentPreviewPresentation,
  getAlertIntentSignalLabel,
  isAlertIntentRevisionConflict,
  listAlertIntentResourceOverrides,
  resolveAlertIntentDefaults,
  type AlertIntentResourceOption,
  type SavedAlertIntentOverrideItem,
} from '@/utils/alertIntentPresentation';
import { getOrgID } from '@/utils/apiClient';
import { getPreferredInfrastructureDisplayName } from '@/utils/resourceIdentity';
import { getServerNow } from '@/utils/relativeTimeClock';
import { preferredScrollBehavior } from '@/utils/scrollBehavior';

const MAX_GRACE_SECONDS = 30 * 24 * 60 * 60;

const fieldError = (field: string, message: string) => Object.assign(new Error(message), { field });

const durationSeconds = (
  field: string,
  value: string,
  label: string,
  options: { allowBlank?: boolean; positive?: boolean } = {},
): number | undefined => {
  const normalized = value.trim();
  if (normalized === '' && options.allowBlank) return undefined;
  if (!/^\d+$/.test(normalized)) {
    throw fieldError(field, `${label} must be a whole number of seconds.`);
  }
  const parsed = Number(normalized);
  const minimum = options.positive ? 1 : 0;
  if (!Number.isSafeInteger(parsed) || parsed < minimum || parsed > MAX_GRACE_SECONDS) {
    throw fieldError(
      field,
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

const parseBackupWindow = (
  prefix: 'default' | 'override',
  d: { backupPostGrace: string; backupMaxDeferral: string },
) => ({
  postGraceSeconds: durationSeconds(
    `${prefix}.backupPostGrace`,
    d.backupPostGrace,
    'Extra wait after a backup',
  )!,
  maxDeferralSeconds: durationSeconds(
    `${prefix}.backupMaxDeferral`,
    d.backupMaxDeferral,
    'Longest wait during a backup',
    { positive: true },
  )!,
});

const backupWindowChanged = (
  draft: { backupPostGrace: string; backupMaxDeferral: string },
  saved?: { postGraceSeconds?: number; maxDeferralSeconds?: number },
) =>
  draft.backupPostGrace.trim() !== String(saved?.postGraceSeconds ?? 60) ||
  draft.backupMaxDeferral.trim() !== String(saved?.maxDeferralSeconds ?? 3600);

const withOptionalGrace = (base: AlertIntentRule, grace?: number): AlertIntentRule => {
  const next = { ...base };
  if (grace === undefined) delete next.graceSeconds;
  else next.graceSeconds = grace;
  return next;
};

const pruneResourceSignal = (doc: AlertIntentPolicyDocument, id: string, sig: string) => {
  delete doc.resources?.[id]?.[sig];
  if (doc.resources?.[id] && Object.keys(doc.resources[id]).length === 0) delete doc.resources[id];
};

const PREVIEW_OPERATOR_SUPPRESSION_KINDS: Record<string, 'muted' | 'expected_offline' | 'retired'> =
  {
    operator_muted: 'muted',
    operator_expected_offline: 'expected_offline',
    operator_retired: 'retired',
  };

const DISABLED_CONTROL_CLASS = `${formControl} disabled:cursor-not-allowed disabled:opacity-60`;
const INVALID_CONTROL_CLASS = `${DISABLED_CONTROL_CLASS} border-red-400 focus:border-red-500 focus:ring-red-500/20 dark:border-red-700`;
const DISABLED_CHECKBOX_CLASS = `${formCheckbox} disabled:cursor-not-allowed disabled:opacity-60`;
const DISABLED_SELECT_CLASS = 'disabled:cursor-not-allowed disabled:opacity-60';
const NON_LISTED_PREVIEW_NOTE =
  'Preview is available for listed resources, not machine disks or sensors.';

function SecondsInput(props: {
  label: string;
  value: string;
  onInput: (value: string) => void;
  min?: number;
  disabled?: boolean;
  invalid?: boolean;
  placeholder?: string;
  help?: string;
  ref?: (element: HTMLInputElement) => void;
}) {
  return (
    <label class={formField}>
      <span class={formLabel}>{props.label}</span>
      <input
        ref={props.ref}
        class={props.invalid ? INVALID_CONTROL_CLASS : DISABLED_CONTROL_CLASS}
        type="number"
        inputMode="numeric"
        min={props.min ?? 0}
        max={MAX_GRACE_SECONDS}
        step="1"
        disabled={props.disabled}
        aria-invalid={props.invalid ? 'true' : undefined}
        aria-describedby={props.invalid ? ERROR_ID : undefined}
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

const ERROR_ID = 'alert-intent-policy-error';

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
  const [revisionConflict, setRevisionConflict] = createSignal(false);
  const [invalidField, setInvalidField] = createSignal<string | null>(null);
  const [message, setMessage] = createSignal<string | null>(null);
  const [defaultHonorOperatorState, setDefaultHonorOperatorState] = createSignal(true);
  const [defaultDraft, setDefaultDraft] = createStore({
    offlineGrace: '',
    availabilityGrace: '',
    backupAware: false,
    backupPostGrace: '60',
    backupMaxDeferral: '3600',
  });
  const [overrideDraft, setOverrideDraft] = createStore({
    grace: '',
    operatorMode: 'inherit' as 'inherit' | 'honor' | 'ignore',
    backupMode: 'inherit' as 'inherit' | 'enabled' | 'disabled',
    backupPostGrace: '60',
    backupMaxDeferral: '3600',
  });
  const sortedResources = createMemo(() =>
    [...props.resources]
      .filter((r) => r.id?.trim())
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
    buildAlertIntentResourceOptions(sortedResources(), (r) =>
      hasDockerRuntimeHostEvidence(r) ? dockerHostIdentities().qualifierFor(r) : null,
    ),
  );
  const listedResourceLabelById = createMemo(
    () => new Map(listedResourceOptions().map((o) => [o.id, o.label])),
  );
  const resourceOptions = createMemo<AlertIntentResourceOption[]>(() => {
    const listed = listedResourceOptions();
    const target = targetOption();
    return target && !listed.some((o) => o.id === target.id) ? [target, ...listed] : listed;
  });
  const [resourceId, setResourceId] = createSignal('');
  const [signal, setSignal] = createSignal<AlertIntentSignal>('state.offline');
  const signalOptions = createMemo<ReadonlyArray<{ value: AlertIntentSignal; label: string }>>(
    () =>
      ALERT_INTENT_SIGNALS.some((item) => item.value === signal())
        ? ALERT_INTENT_SIGNALS
        : [
            ...ALERT_INTENT_SIGNALS,
            { value: signal(), label: getAlertIntentSignalLabel(signal()) },
          ],
  );
  const savedOverrides = createMemo(() => {
    const labels = listedResourceLabelById();
    const target = targetOption();
    return listAlertIntentResourceOverrides(document())
      .map((item) => {
        const listedLabel = labels.get(item.resourceId);
        return {
          ...item,
          resourceLabel:
            listedLabel ?? (target?.id === item.resourceId ? target.label : item.resourceId),
          inInventory: listedLabel !== undefined,
        };
      })
      .sort(
        (a, b) =>
          a.resourceLabel.localeCompare(b.resourceLabel) ||
          a.signalLabel.localeCompare(b.signalLabel),
      );
  });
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
  let toggleButtonRef: HTMLButtonElement | undefined;
  const focusWhenAvailable = (target: HTMLElement | undefined) =>
    queueMicrotask(() => {
      if (target?.isConnected && !(target as HTMLButtonElement).disabled) target.focus();
    });

  const selectedResource = createMemo(() => sortedResources().find((r) => r.id === resourceId()));
  const selectedResourceId = () => selectedResource()?.id ?? '';
  const selectedResourceLabel = () =>
    resourceOptions().find((o) => o.id === resourceId())?.label ?? resourceId() ?? 'this resource';
  const selectedSignalLabel = () =>
    signalOptions().find((item) => item.value === signal())?.label ??
    getAlertIntentSignalLabel(signal());
  // Mirrors PUT /api/alerts/intent-policies (`requireAlertPolicyManager` + `monitoring:write`)
  // and read-only presentation policy.
  const isReadOnly = () => presentationPolicyIsReadOnly() || !sessionCanWriteAlertPolicy();
  const resolvedDefaults = createMemo(() => resolveAlertIntentDefaults(document()));
  const hasUnsavedDefaultChanges = createMemo(() => {
    if (!document()) return false;
    const saved = resolvedDefaults();
    return (
      defaultDraft.offlineGrace.trim() !== optionalSecondsText(saved.offlineGraceSeconds) ||
      defaultDraft.availabilityGrace.trim() !==
        optionalSecondsText(saved.availabilityGraceSeconds) ||
      defaultHonorOperatorState() !== saved.honorOperatorState ||
      defaultDraft.backupAware !== saved.backupOffline.enabled ||
      (defaultDraft.backupAware && backupWindowChanged(defaultDraft, saved.backupOffline))
    );
  });
  const policySummary = () => getAlertIntentPolicySummary(document());
  const savedOverrideRule = () => ruleFor(document(), resourceId(), signal());
  const hasSelectedOverride = () => Boolean(document()?.resources?.[resourceId()]?.[signal()]);
  const hasUnsavedOverrideChanges = createMemo(() => {
    const saved = savedOverrideRule();
    if (
      overrideDraft.grace.trim() !== optionalSecondsText(saved.graceSeconds) ||
      overrideDraft.operatorMode !== operatorModeFromRule(saved)
    ) {
      return true;
    }
    return (
      signal() === 'state.offline' &&
      (overrideDraft.backupMode !== backupModeFromRule(saved) ||
        (overrideDraft.backupMode === 'enabled' &&
          backupWindowChanged(overrideDraft, saved.backupOffline)))
    );
  });

  const clearErrors = () => {
    setError(null);
    setRevisionConflict(false);
    setInvalidField(null);
  };

  const clearValidation = (match: string, prefix = false) => {
    const current = invalidField();
    if (current && (prefix ? current.startsWith(match) : current === match)) {
      setInvalidField(null);
      setError(null);
    }
  };

  const makeDraftEditor =
    <T extends Record<string, unknown>>(
      setDraft: (key: never, value: never) => void,
      prefix: 'default.' | 'override.',
    ) =>
    <K extends keyof T>(key: K, clearSection = false) =>
    (value: T[K]) => {
      setDraft(key as never, value as never);
      setMessage(null);
      clearValidation(clearSection ? prefix : `${prefix}${String(key)}`, clearSection);
    };
  const editDefault = makeDraftEditor<typeof defaultDraft>(setDefaultDraft, 'default.');
  const editOverride = makeDraftEditor<typeof overrideDraft>(setOverrideDraft, 'override.');

  const syncDefaultFields = (loaded: AlertIntentPolicyDocument) => {
    const defaults = resolveAlertIntentDefaults(loaded);
    setDefaultHonorOperatorState(defaults.honorOperatorState);
    setDefaultDraft({
      offlineGrace: optionalSecondsText(defaults.offlineGraceSeconds),
      availabilityGrace: optionalSecondsText(defaults.availabilityGraceSeconds),
      backupAware: defaults.backupOffline.enabled,
      backupPostGrace: String(defaults.backupOffline.postGraceSeconds),
      backupMaxDeferral: String(defaults.backupOffline.maxDeferralSeconds),
    });
    clearValidation('default.', true);
  };

  const syncOverrideFields = (
    loaded: AlertIntentPolicyDocument | null,
    targetResourceId: string,
    targetSignal: AlertIntentSignal,
  ) => {
    const current = ruleFor(loaded, targetResourceId, targetSignal);
    setOverrideDraft({
      grace: optionalSecondsText(current.graceSeconds),
      operatorMode: operatorModeFromRule(current),
      backupMode: backupModeFromRule(current),
      backupPostGrace: String(current.backupOffline?.postGraceSeconds ?? 60),
      backupMaxDeferral: String(current.backupOffline?.maxDeferralSeconds ?? 3600),
    });
    invalidatePreview();
    setConfirmingRemove(false);
    clearValidation('override.', true);
  };

  const load = async () => {
    if (!isCurrentReader()) return;
    const seq = ++loadSeq;
    invalidatePreview();
    setLoading(true);
    clearErrors();
    try {
      const loaded = await AlertIntentPoliciesAPI.get(requestOptions);
      if (!isCurrentReader() || seq !== loadSeq) return;
      setDocument(loaded);
      syncDefaultFields(loaded);
      const nextResourceId =
        !resourceId() && resourceOptions().length > 0 ? resourceOptions()[0].id : resourceId();
      if (nextResourceId !== resourceId()) setResourceId(nextResourceId);
      syncOverrideFields(loaded, nextResourceId, signal());
    } catch (cause) {
      if (!isCurrentReader() || seq !== loadSeq) return;
      setError(formatAlertIntentError(cause, 'Failed to load alert intent policies.'));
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
    } else if (!options.some((option) => option.id === selected)) {
      setResourceId(options[0].id);
    }
  });

  createEffect(() => {
    const target = props.selectionTarget;
    if (!target) return;
    const requestId = target.requestId;
    // Untracked: a later inventory change must not replay this handoff over
    // a selection the operator has changed since.
    const listed = untrack(() => sortedResources().some((r) => r.id === target.resourceId));
    setTargetOption(
      listed ? null : { id: target.resourceId, label: target.label?.trim() || target.resourceId },
    );
    setResourceId(target.resourceId);
    setSignal(target.signal);
    setExpanded(true);
    queueMicrotask(() => {
      if (props.selectionTarget?.requestId === requestId) {
        panelElement?.scrollIntoView?.({ behavior: preferredScrollBehavior(), block: 'start' });
      }
    });
  });

  createEffect(
    on(
      () => [resourceId(), signal()] as const,
      ([nextResourceId, nextSignal]) => syncOverrideFields(document(), nextResourceId, nextSignal),
    ),
  );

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
        if (isCurrentReader() && seq === operatorStateSeq && selectedResourceId() === targetId) {
          setSelectedOperatorState(state);
        }
      })
      .catch(() => undefined);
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

  const selectedOperatorSummary = () =>
    getResourceOperatorMonitoringSummary(selectedOperatorState());
  const previewOperatorSuppressionKind = () =>
    PREVIEW_OPERATOR_SUPPRESSION_KINDS[preview()?.reason?.trim().toLowerCase() ?? ''] ?? null;
  const previewUnsavedWarning = () =>
    hasUnsavedDefaultChanges() && hasUnsavedOverrideChanges()
      ? 'Preview checks the saved policy. Save defaults and override first to preview your edits.'
      : hasUnsavedOverrideChanges()
        ? 'Preview checks the saved policy. Save override first to preview your edits.'
        : hasUnsavedDefaultChanges()
          ? 'Preview checks the saved policy. Save defaults first to preview your edits.'
          : null;

  const reportValidationError = (cause: unknown) => {
    setMessage(null);
    setRevisionConflict(false);
    setInvalidField((cause as { field?: string } | null)?.field ?? null);
    setError(formatAlertIntentError(cause, 'Invalid alert tolerance.'));
    queueMicrotask(() =>
      panelElement?.querySelector<HTMLElement>('input[aria-invalid="true"]')?.focus(),
    );
  };

  const persist = async (
    next: AlertIntentPolicyDocument,
    successMessage: string,
    options: { syncDefaults?: boolean; syncOverride?: boolean } = {},
  ) => {
    if (!isCurrentReader() || saving()) return;
    invalidatePreview();
    setSaving(true);
    clearErrors();
    setMessage(null);
    try {
      const updated = await AlertIntentPoliciesAPI.update(next, requestOptions);
      if (!isCurrentReader()) return;
      setDocument(updated);
      if (options.syncDefaults) syncDefaultFields(updated);
      if (options.syncOverride) syncOverrideFields(updated, resourceId(), signal());
      setMessage(successMessage);
    } catch (cause) {
      if (!isCurrentReader()) return;
      setRevisionConflict(isAlertIntentRevisionConflict(cause));
      setError(formatAlertIntentError(cause, 'Failed to save alert intent policies.'));
    } finally {
      if (isCurrentReader()) setSaving(false);
    }
  };

  const saveDefaults = async () => {
    const current = document();
    if (!current || isReadOnly()) return;
    let next: AlertIntentPolicyDocument;
    try {
      const guestOfflineGrace = durationSeconds(
        'default.offlineGrace',
        defaultDraft.offlineGrace,
        'VM / container powered-off tolerance',
        { allowBlank: true },
      );
      const defaultAvailabilityGrace = durationSeconds(
        'default.availabilityGrace',
        defaultDraft.availabilityGrace,
        'Wait before an availability alert',
        { allowBlank: true },
      );
      const backupWindow = defaultDraft.backupAware
        ? parseBackupWindow('default', defaultDraft)
        : undefined;
      next = structuredClone(current);
      next.resourceTypes = { ...next.resourceTypes, guest: { ...next.resourceTypes?.guest } };
      next.resourceTypes.guest['state.offline'] = withOptionalGrace(
        {
          ...(next.resourceTypes.guest['state.offline'] ?? {}),
          honorOperatorState: defaultHonorOperatorState(),
          backupOffline: backupWindow ? { enabled: true, ...backupWindow } : { enabled: false },
        },
        guestOfflineGrace,
      );
      next.defaults = { ...next.defaults };
      next.defaults['incident.availability'] = withOptionalGrace(
        {
          ...(next.defaults['incident.availability'] ?? {}),
          honorOperatorState: defaultHonorOperatorState(),
        },
        defaultAvailabilityGrace,
      );
    } catch (cause) {
      reportValidationError(cause);
      return;
    }
    await persist(next, 'Defaults saved.', { syncDefaults: true });
  };

  const saveOverride = async () => {
    const current = document();
    const id = resourceId();
    if (!current || !id || isReadOnly()) return;
    let next: AlertIntentPolicyDocument;
    try {
      const grace = durationSeconds('override.grace', overrideDraft.grace, 'Wait before alerting', {
        allowBlank: true,
      });
      const backupWindow =
        signal() === 'state.offline' && overrideDraft.backupMode === 'enabled'
          ? parseBackupWindow('override', overrideDraft)
          : undefined;
      next = structuredClone(current);
      next.resources ??= {};
      next.resources[id] ??= {};
      const rule: AlertIntentRule = {};
      if (grace !== undefined) rule.graceSeconds = grace;
      if (overrideDraft.operatorMode !== 'inherit') {
        rule.honorOperatorState = overrideDraft.operatorMode === 'honor';
      }
      if (signal() === 'state.offline' && overrideDraft.backupMode !== 'inherit') {
        rule.backupOffline = {
          enabled: overrideDraft.backupMode === 'enabled',
          ...(backupWindow ?? {}),
        };
      }
      if (Object.keys(rule).length === 0) pruneResourceSignal(next, id, signal());
      else next.resources[id][signal()] = rule;
    } catch (cause) {
      reportValidationError(cause);
      return;
    }
    await persist(next, 'Override saved.', { syncOverride: true });
  };

  const removeOverride = async () => {
    const current = document();
    const id = resourceId();
    if (!current || !id || isReadOnly() || !current.resources?.[id]?.[signal()]) return;
    const next = structuredClone(current);
    pruneResourceSignal(next, id, signal());
    await persist(next, 'Override removed.', { syncOverride: true });
    if (isCurrentReader()) focusWhenAvailable(overrideGraceInputRef);
  };

  const setRemoveConfirmation = (open: boolean, restoreFocus = false) => {
    if (open && isReadOnly()) return;
    setConfirmingRemove(open);
    if (open) focusWhenAvailable(cancelRemoveButtonRef);
    else if (restoreFocus) focusWhenAvailable(removeOverrideButtonRef);
  };

  const runPreview = async () => {
    const resource = selectedResource();
    if (!isCurrentReader() || !resource) return;
    const seq = ++previewSeq;
    const targetSignal = signal();
    const targetBackupActive = previewBackupActive();
    setPreviewing(true);
    clearErrors();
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
      setError(formatAlertIntentError(cause, 'Failed to preview alert intent policy.'));
    } finally {
      if (isCurrentReader() && seq === previewSeq) setPreviewing(false);
    }
  };

  const resumeSelectedResourceMonitoring = async () => {
    const resource = selectedResource();
    if (!resource || !canEditMonitoring() || resumingMonitoring() || !isCurrentReader()) return;
    setResumingMonitoring(true);
    clearErrors();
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
      if (shouldRefreshPreview && selectedResource()?.id === resource.id) await runPreview();
    } catch (cause) {
      if (!isCurrentReader()) return;
      setError(formatAlertIntentError(cause, 'Failed to restore normal monitoring.'));
    } finally {
      if (isCurrentReader()) setResumingMonitoring(false);
    }
  };

  const selectSavedOverride = (
    item: SavedAlertIntentOverrideItem & { resourceLabel: string; inInventory: boolean },
  ) => {
    if (!item.inInventory) {
      setTargetOption((existing) =>
        existing?.id === item.resourceId
          ? existing
          : { id: item.resourceId, label: item.resourceLabel },
      );
    }
    setResourceId(item.resourceId);
    setSignal(item.signal as AlertIntentSignal);
    setConfirmingRemove(false);
    focusWhenAvailable(
      isReadOnly()
        ? previewButtonRef?.isConnected && !previewButtonRef.disabled
          ? previewButtonRef
          : signalSelectRef
        : overrideGraceInputRef,
    );
  };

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
          ref={(el) => (toggleButtonRef = el)}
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
            description={<span id={ERROR_ID}>{text()}</span>}
          >
            <Show when={!document() || revisionConflict()}>
              <div class="pt-1">
                <Button
                  variant="secondary"
                  size="sm"
                  isLoading={loading()}
                  aria-busy={loading()}
                  disabled={loading()}
                  onClick={(event) =>
                    void keepButtonFocus(event.currentTarget, load, () => toggleButtonRef)
                  }
                >
                  {revisionConflict() ? 'Reload latest policies' : 'Retry'}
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
            when={document()}
            fallback={
              loading() ? (
                <div role="status" class="border-t border-border pt-4 text-sm text-muted">
                  Loading alert delays…
                </div>
              ) : (
                <p class="border-t border-border pt-4 text-sm text-muted">
                  Alert delays are unavailable until they load.
                </p>
              )
            }
          >
            <div class="grid gap-4 border-t border-border pt-4 sm:grid-cols-2 lg:grid-cols-3">
              <SecondsInput
                label="VM / container powered-off tolerance (seconds)"
                value={defaultDraft.offlineGrace}
                disabled={isReadOnly()}
                invalid={invalidField() === 'default.offlineGrace'}
                onInput={editDefault('offlineGrace')}
                placeholder="Use the built-in delay"
                help="Blank uses the built-in delay. 0 alerts the first time it is seen stopped."
              />
              <SecondsInput
                label="Wait before an availability alert (seconds)"
                value={defaultDraft.availabilityGrace}
                disabled={isReadOnly()}
                invalid={invalidField() === 'default.availabilityGrace'}
                onInput={editDefault('availabilityGrace')}
                placeholder="Use the built-in delay"
              />
              <PolicyCheckbox
                label="Stay quiet during maintenance or when expected offline"
                checked={defaultHonorOperatorState()}
                disabled={isReadOnly()}
                onChange={(checked) => {
                  setDefaultHonorOperatorState(checked);
                  setMessage(null);
                }}
              />
              <PolicyCheckbox
                label="Wait longer while a Proxmox backup runs"
                checked={defaultDraft.backupAware}
                disabled={isReadOnly()}
                onChange={editDefault('backupAware', true)}
              />
              <SecondsInput
                label="Extra wait after a backup (seconds)"
                value={defaultDraft.backupPostGrace}
                disabled={isReadOnly() || !defaultDraft.backupAware}
                invalid={invalidField() === 'default.backupPostGrace'}
                onInput={editDefault('backupPostGrace')}
              />
              <SecondsInput
                label="Longest wait during a backup (seconds)"
                min={1}
                value={defaultDraft.backupMaxDeferral}
                disabled={isReadOnly() || !defaultDraft.backupAware}
                invalid={invalidField() === 'default.backupMaxDeferral'}
                onInput={editDefault('backupMaxDeferral')}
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
                  onClick={(event) => void keepButtonFocus(event.currentTarget, saveDefaults)}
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
                  <h4 class="text-xs font-semibold uppercase tracking-wide text-muted">
                    Saved resource overrides ({savedOverrides().length})
                  </h4>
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
                  ref={(el) => (signalSelectRef = el)}
                  label="Signal"
                  value={signal()}
                  onChange={(event) => setSignal(event.currentTarget.value as AlertIntentSignal)}
                >
                  <For each={signalOptions()}>
                    {(item) => <option value={item.value}>{item.label}</option>}
                  </For>
                </FormSelect>
                <SecondsInput
                  ref={(el) => (overrideGraceInputRef = el)}
                  label="Wait before alerting (seconds)"
                  value={overrideDraft.grace}
                  disabled={isReadOnly()}
                  invalid={invalidField() === 'override.grace'}
                  onInput={editOverride('grace')}
                  placeholder="Inherit"
                  help="Leave blank to inherit. 0 means no wait."
                />
                <FormSelect
                  label="Maintenance and muting"
                  value={overrideDraft.operatorMode}
                  disabled={isReadOnly()}
                  selectClass={DISABLED_SELECT_CLASS}
                  help="Decides whether this signal follows the resource's monitoring mode."
                  onChange={(event) =>
                    editOverride('operatorMode')(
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
                    value={overrideDraft.backupMode}
                    disabled={isReadOnly()}
                    selectClass={DISABLED_SELECT_CLASS}
                    onChange={(event) =>
                      editOverride(
                        'backupMode',
                        true,
                      )(event.currentTarget.value as 'inherit' | 'enabled' | 'disabled')
                    }
                  >
                    <option value="inherit">Inherit</option>
                    <option value="enabled">Wait longer during backups</option>
                    <option value="disabled">No extra wait</option>
                  </FormSelect>
                  <SecondsInput
                    label="Extra wait after a backup (seconds)"
                    value={overrideDraft.backupPostGrace}
                    disabled={isReadOnly() || overrideDraft.backupMode !== 'enabled'}
                    invalid={invalidField() === 'override.backupPostGrace'}
                    onInput={editOverride('backupPostGrace')}
                  />
                  <SecondsInput
                    label="Longest wait during a backup (seconds)"
                    min={1}
                    value={overrideDraft.backupMaxDeferral}
                    disabled={isReadOnly() || overrideDraft.backupMode !== 'enabled'}
                    invalid={invalidField() === 'override.backupMaxDeferral'}
                    onInput={editOverride('backupMaxDeferral')}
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
                          onClick={(event) =>
                            void keepButtonFocus(
                              event.currentTarget,
                              resumeSelectedResourceMonitoring,
                              () => previewButtonRef,
                            )
                          }
                        >
                          {resumingMonitoring() ? 'Resuming…' : 'Resume normal monitoring'}
                        </Button>
                      </div>
                    </Show>
                  </div>
                )}
              </Show>
              <Show when={!selectedResource()}>
                <p class="text-xs text-muted">{NON_LISTED_PREVIEW_NOTE}</p>
              </Show>
              <Show when={selectedResource() && !isReadOnly() && previewUnsavedWarning()}>
                {(warning) => (
                  <p role="status" class="text-xs text-amber-700 dark:text-amber-300">
                    {warning()}
                  </p>
                )}
              </Show>
              <Show when={!isReadOnly() && hasSelectedOverride() && confirmingRemove()}>
                <div
                  role="region"
                  aria-label="Confirm override removal"
                  class="flex flex-col gap-2 rounded-md border border-red-200 bg-red-50 px-3 py-2.5 text-xs text-red-900 sm:flex-row sm:items-center sm:justify-between dark:border-red-800 dark:bg-red-950/30 dark:text-red-100"
                  onKeyDown={(event) => {
                    if (event.key === 'Escape') {
                      event.preventDefault();
                      setRemoveConfirmation(false, true);
                    }
                  }}
                >
                  <span class="min-w-0 flex-1 break-words">
                    Remove override for <span class="font-medium">{selectedResourceLabel()}</span> (
                    {selectedSignalLabel()})?
                  </span>
                  <div class="flex shrink-0 flex-wrap items-center justify-end gap-2">
                    <Button
                      ref={(el) => (cancelRemoveButtonRef = el)}
                      variant="secondary"
                      size="sm"
                      disabled={saving()}
                      onClick={() => setRemoveConfirmation(false, true)}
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
                    ref={(el) => (removeOverrideButtonRef = el)}
                    variant="danger"
                    disabled={saving()}
                    onClick={() => setRemoveConfirmation(true)}
                  >
                    Remove override
                  </Button>
                </Show>
                <Button
                  ref={(el) => (previewButtonRef = el)}
                  variant="secondary"
                  isLoading={previewing()}
                  aria-busy={previewing()}
                  disabled={!selectedResource() || previewing()}
                  title={selectedResource() ? undefined : NON_LISTED_PREVIEW_NOTE}
                  onClick={(event) => void keepButtonFocus(event.currentTarget, runPreview)}
                >
                  Preview current policy
                </Button>
                <Show when={!isReadOnly()}>
                  <Button
                    variant="primary"
                    isLoading={saving()}
                    aria-busy={saving()}
                    disabled={!resourceId() || saving()}
                    onClick={(event) => void keepButtonFocus(event.currentTarget, saveOverride)}
                  >
                    Save override
                  </Button>
                </Show>
              </div>
              <Show when={preview()}>
                {(result) => {
                  const p = createMemo(() => getAlertIntentPreviewPresentation(result()));
                  return (
                    <CalloutCard
                      role="status"
                      tone={p().tone}
                      scale="compact"
                      icon={
                        p().tone === 'info' ? (
                          <InfoIcon class="h-4 w-4" aria-hidden="true" />
                        ) : (
                          <AlertTriangleIcon class="h-4 w-4" aria-hidden="true" />
                        )
                      }
                      title={p().title}
                      description={p().summaryLine}
                    >
                      <Show when={p().sourceSummary}>
                        {(sourceSummary) => (
                          <p
                            data-testid="alert-intent-preview-provenance"
                            class="mt-1 text-xs opacity-90"
                          >
                            {sourceSummary()}
                          </p>
                        )}
                      </Show>
                      <Show when={p().contexts.length > 0}>
                        <ul class="mt-1.5 space-y-1 text-xs">
                          <For each={p().contexts}>
                            {(ctx) => (
                              <li class="break-words">
                                {ctx.label}
                                <Show when={ctx.expiresAt}>
                                  {(exp) => (
                                    <>
                                      {' '}
                                      (until{' '}
                                      <time dateTime={exp().raw} title={exp().utcTitle}>
                                        {exp().display}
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
                      <Show when={p().warnings.length > 0}>
                        <ul class="mt-1.5 list-disc space-y-0.5 pl-4 text-xs">
                          <For each={p().warnings}>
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
