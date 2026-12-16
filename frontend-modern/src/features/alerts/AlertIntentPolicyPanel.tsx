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
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanWriteAlertPolicy } from '@/stores/sessionSettingsCapabilities';
import type { Resource } from '@/types/resource';
import { buildDockerHostIdentities } from '@/features/docker/dockerHostIdentity';
import { hasDockerRuntimeHostEvidence } from '@/utils/agentResources';
import {
  getAlertIntentPolicySummary,
  getAlertIntentPreviewPresentation,
  getAlertIntentSignalLabel,
  listAlertIntentResourceOverrides,
  resolveAlertIntentDefaults,
  type SavedAlertIntentOverrideItem,
} from '@/utils/alertIntentPresentation';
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

const detachedDocument = (document: AlertIntentPolicyDocument): AlertIntentPolicyDocument =>
  structuredClone(document);

const ruleFor = (
  document: AlertIntentPolicyDocument | null,
  resourceId: string,
  signal: AlertIntentSignal,
): AlertIntentRule => document?.resources?.[resourceId]?.[signal] ?? {};

export interface AlertIntentPolicySelectionTarget {
  resourceId: string;
  signal: AlertIntentSignal;
  /** Names a target the resource list does not hold, such as a machine sensor. */
  label?: string;
  requestId: number;
}

interface AlertIntentResourceOption {
  id: string;
  label: string;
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
    sortedResources().map((resource) => {
      const qualifier = hasDockerRuntimeHostEvidence(resource)
        ? dockerHostIdentities().qualifierFor(resource)
        : null;
      const name = getPreferredInfrastructureDisplayName(resource);
      return {
        id: resource.id,
        label: `${qualifier ? `${name} (${qualifier})` : name} · ${resource.type}`,
      };
    }),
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
  let disposed = false;
  let operatorStateSeq = 0;
  onCleanup(() => {
    disposed = true;
    ++operatorStateSeq;
  });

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
    const savedOfflineGrace =
      saved.offlineGraceSeconds === undefined ? '' : String(saved.offlineGraceSeconds);
    if (offlineGrace().trim() !== savedOfflineGrace) return true;
    const savedAvailabilityGrace =
      saved.availabilityGraceSeconds === undefined ? '' : String(saved.availabilityGraceSeconds);
    if (availabilityGrace().trim() !== savedAvailabilityGrace) return true;
    if (honorOperatorState() !== saved.honorOperatorState) return true;
    if (backupAware() !== saved.backupOffline.enabled) return true;
    if (backupAware()) {
      if (
        backupPostGrace().trim() !== String(saved.backupOffline.postGraceSeconds) ||
        backupMaxDeferral().trim() !== String(saved.backupOffline.maxDeferralSeconds)
      ) {
        return true;
      }
    }
    return false;
  });
  const policySummary = createMemo(() => getAlertIntentPolicySummary(document()));
  const savedOverrideRule = createMemo(() => ruleFor(document(), resourceId(), signal()));
  const hasUnsavedOverrideChanges = createMemo(() => {
    const saved = savedOverrideRule();
    const savedGrace = saved.graceSeconds === undefined ? '' : String(saved.graceSeconds);
    if (overrideGrace().trim() !== savedGrace) return true;
    const savedOperator =
      saved.honorOperatorState === undefined
        ? 'inherit'
        : saved.honorOperatorState
          ? 'honor'
          : 'ignore';
    if (overrideOperatorMode() !== savedOperator) return true;
    if (signal() === 'state.offline') {
      const savedBackup =
        saved.backupOffline === undefined
          ? 'inherit'
          : saved.backupOffline.enabled
            ? 'enabled'
            : 'disabled';
      if (overrideBackupMode() !== savedBackup) return true;
      if (overrideBackupMode() === 'enabled') {
        const savedPostGrace = String(saved.backupOffline?.postGraceSeconds ?? 60);
        const savedMaxDeferral = String(saved.backupOffline?.maxDeferralSeconds ?? 3600);
        if (
          overrideBackupPostGrace().trim() !== savedPostGrace ||
          overrideBackupMaxDeferral().trim() !== savedMaxDeferral
        ) {
          return true;
        }
      }
    }
    return false;
  });

  const load = async () => {
    setLoading(true);
    setError(null);
    try {
      const loaded = await AlertIntentPoliciesAPI.get();
      setDocument(loaded);
      const defaults = resolveAlertIntentDefaults(loaded);
      setOfflineGrace(
        defaults.offlineGraceSeconds === undefined ? '' : String(defaults.offlineGraceSeconds),
      );
      setAvailabilityGrace(
        defaults.availabilityGraceSeconds === undefined
          ? ''
          : String(defaults.availabilityGraceSeconds),
      );
      setHonorOperatorState(defaults.honorOperatorState);
      setBackupAware(defaults.backupOffline.enabled);
      setBackupPostGrace(String(defaults.backupOffline.postGraceSeconds));
      setBackupMaxDeferral(String(defaults.backupOffline.maxDeferralSeconds));
      if (!resourceId() && resourceOptions().length > 0) {
        setResourceId(resourceOptions()[0].id);
      }
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'Failed to load alert intent policies.');
    } finally {
      setLoading(false);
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
    setOverrideGrace(current.graceSeconds === undefined ? '' : String(current.graceSeconds));
    setOverrideOperatorMode(
      current.honorOperatorState === undefined
        ? 'inherit'
        : current.honorOperatorState
          ? 'honor'
          : 'ignore',
    );
    setOverrideBackupMode(
      current.backupOffline === undefined
        ? 'inherit'
        : current.backupOffline.enabled
          ? 'enabled'
          : 'disabled',
    );
    setOverrideBackupPostGrace(String(current.backupOffline?.postGraceSeconds ?? 60));
    setOverrideBackupMaxDeferral(String(current.backupOffline?.maxDeferralSeconds ?? 3600));
    setPreview(null);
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
    void getResourceOperatorState(targetId)
      .then((state) => {
        if (disposed || seq !== operatorStateSeq || selectedResourceId() !== targetId) return;
        setSelectedOperatorState(state);
      })
      .catch(() => {
        // Keep the override/preview form usable if the operator-state lookup fails.
      });
  });

  onCleanup(
    onResourceOperatorStateChanged((changedResourceId, nextState) => {
      if (disposed || selectedResourceId() !== changedResourceId) return;
      ++operatorStateSeq;
      setSelectedOperatorState(nextState);
    }),
  );

  const selectedOperatorSummary = createMemo(() =>
    getResourceOperatorMonitoringSummary(selectedOperatorState()),
  );

  const previewOperatorSuppressionKind = createMemo<
    'muted' | 'expected_offline' | 'retired' | null
  >(() => {
    const reason = preview()?.reason?.trim().toLowerCase();
    if (reason === 'operator_muted') return 'muted';
    if (reason === 'operator_expected_offline') return 'expected_offline';
    if (reason === 'operator_retired') return 'retired';
    return null;
  });

  const persist = async (next: AlertIntentPolicyDocument, successMessage: string) => {
    setSaving(true);
    setError(null);
    setMessage(null);
    try {
      const updated = await AlertIntentPoliciesAPI.update(next);
      setDocument(updated);
      setMessage(successMessage);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'Failed to save alert intent policies.');
    } finally {
      setSaving(false);
    }
  };

  const saveDefaults = async () => {
    const current = document();
    if (!current) return;
    let guestOfflineGrace: number | undefined;
    let defaultAvailabilityGrace: number | undefined;
    let postGrace = 0;
    let maxDeferral = 0;
    try {
      guestOfflineGrace = durationSeconds(offlineGrace(), 'VM / container powered-off tolerance', {
        allowBlank: true,
      });
      defaultAvailabilityGrace = durationSeconds(
        availabilityGrace(),
        'Default availability grace',
        { allowBlank: true },
      );
      if (backupAware()) {
        postGrace =
          durationSeconds(backupPostGrace(), 'Post-backup grace') ??
          /* istanbul ignore next -- nonblank input is required above */ 0;
        maxDeferral =
          durationSeconds(backupMaxDeferral(), 'Maximum backup deferral', {
            positive: true,
          }) ?? /* istanbul ignore next -- nonblank input is required above */ 0;
      }
    } catch (cause) {
      setMessage(null);
      setError(cause instanceof Error ? cause.message : 'Invalid alert tolerance.');
      return;
    }
    const next = detachedDocument(current);
    next.resourceTypes ??= {};
    next.resourceTypes.guest ??= {};
    const guestOffline: AlertIntentRule = {
      ...(next.resourceTypes.guest['state.offline'] ?? {}),
      honorOperatorState: honorOperatorState(),
      backupOffline: backupAware()
        ? {
            enabled: true,
            postGraceSeconds: postGrace,
            maxDeferralSeconds: maxDeferral,
          }
        : { enabled: false },
    };
    if (guestOfflineGrace === undefined) {
      delete guestOffline.graceSeconds;
    } else {
      guestOffline.graceSeconds = guestOfflineGrace;
    }
    next.resourceTypes.guest['state.offline'] = guestOffline;
    next.defaults ??= {};
    const availability: AlertIntentRule = {
      ...(next.defaults['incident.availability'] ?? {}),
      honorOperatorState: honorOperatorState(),
    };
    if (defaultAvailabilityGrace === undefined) {
      delete availability.graceSeconds;
    } else {
      availability.graceSeconds = defaultAvailabilityGrace;
    }
    next.defaults['incident.availability'] = availability;
    await persist(next, 'Default intent policy saved.');
  };

  const saveOverride = async () => {
    const current = document();
    const id = resourceId();
    if (!current || !id) return;
    let grace: number | undefined;
    let postGrace = 0;
    let maxDeferral = 0;
    try {
      grace = durationSeconds(overrideGrace(), 'Grace override', { allowBlank: true });
      if (signal() === 'state.offline' && overrideBackupMode() === 'enabled') {
        postGrace =
          durationSeconds(overrideBackupPostGrace(), 'Post-backup grace') ??
          /* istanbul ignore next -- nonblank input is required above */ 0;
        maxDeferral =
          durationSeconds(overrideBackupMaxDeferral(), 'Maximum deferral', {
            positive: true,
          }) ?? /* istanbul ignore next -- nonblank input is required above */ 0;
      }
    } catch (cause) {
      setMessage(null);
      setError(cause instanceof Error ? cause.message : 'Invalid alert tolerance.');
      return;
    }
    const next = detachedDocument(current);
    next.resources ??= {};
    next.resources[id] ??= {};
    const rule: AlertIntentRule = {};
    if (grace !== undefined) {
      rule.graceSeconds = grace;
    }
    if (overrideOperatorMode() !== 'inherit') {
      rule.honorOperatorState = overrideOperatorMode() === 'honor';
    }
    if (signal() === 'state.offline' && overrideBackupMode() !== 'inherit') {
      rule.backupOffline = {
        enabled: overrideBackupMode() === 'enabled',
        ...(overrideBackupMode() === 'enabled'
          ? { postGraceSeconds: postGrace, maxDeferralSeconds: maxDeferral }
          : {}),
      };
    }
    if (Object.keys(rule).length === 0) {
      delete next.resources[id][signal()];
      if (Object.keys(next.resources[id]).length === 0) delete next.resources[id];
    } else {
      next.resources[id][signal()] = rule;
    }
    await persist(next, 'Resource intent override saved.');
    setConfirmingRemove(false);
  };

  const removeOverride = async () => {
    const current = document();
    const id = resourceId();
    if (!current || !id || !current.resources?.[id]?.[signal()]) return;
    const next = detachedDocument(current);
    delete next.resources?.[id]?.[signal()];
    if (next.resources?.[id] && Object.keys(next.resources[id]).length === 0) {
      delete next.resources[id];
    }
    await persist(next, 'Resource intent override removed.');
    setConfirmingRemove(false);
  };

  const runPreview = async () => {
    const resource = selectedResource();
    if (!resource) return;
    setPreviewing(true);
    setError(null);
    try {
      const previewNowIso = new Date(getServerNow()).toISOString();
      setPreview(
        await AlertIntentPoliciesAPI.preview({
          resourceId: resource.id,
          resourceType: resource.type,
          signal: signal(),
          conditionActive: true,
          firstMatchedAt: previewNowIso,
          ...(signal() === 'state.offline'
            ? {
                backupActive: previewBackupActive(),
                backupObservedAt: previewNowIso,
              }
            : {}),
        }),
      );
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'Failed to preview alert intent policy.');
    } finally {
      setPreviewing(false);
    }
  };

  const resumeSelectedResourceMonitoring = async () => {
    const resource = selectedResource();
    if (!resource || !canEditMonitoring() || resumingMonitoring() || disposed) return;
    setResumingMonitoring(true);
    setError(null);
    setMessage(null);
    const shouldRefreshPreview = preview()?.resourceId === resource.id;
    try {
      const latest =
        (await getResourceOperatorState(resource.id).catch(() => null)) ?? selectedOperatorState();
      if (disposed) return;
      const persisted = await setResourceOperatorState(
        resource.id,
        buildNormalMonitoringOperatorStateInput(latest),
      );
      if (disposed) return;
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
      if (disposed) return;
      setError(cause instanceof Error ? cause.message : 'Failed to restore normal monitoring.');
    } finally {
      if (!disposed) setResumingMonitoring(false);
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
          <h2 class="text-sm font-semibold text-base-content">Alert intent & grace</h2>
          <p class="mt-0.5 text-xs text-muted">
            Delay expected transients, honor operator maintenance state, and extend guest offline
            grace while a backup is active.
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
                    Intent policies are unavailable until the load succeeds.
                  </p>
                }
              >
                <div role="status" class="border-t border-border pt-4 text-sm text-muted">
                  Loading intent policies…
                </div>
              </Show>
            }
          >
            <div class="grid gap-4 border-t border-border pt-4 sm:grid-cols-2 lg:grid-cols-3">
              <label class={formField}>
                <span class={formLabel}>VM / container powered-off tolerance (seconds)</span>
                <input
                  class={formControl}
                  type="number"
                  inputMode="numeric"
                  min="0"
                  max={MAX_GRACE_SECONDS}
                  step="1"
                  value={offlineGrace()}
                  onInput={(event) => setOfflineGrace(event.currentTarget.value)}
                  placeholder="Use inherited behavior"
                />
                <span class={formHelpText}>
                  Blank inherits the existing policy. 0 alerts on the first stopped observation.
                </span>
              </label>
              <label class={formField}>
                <span class={formLabel}>Default availability grace (seconds)</span>
                <input
                  class={formControl}
                  type="number"
                  inputMode="numeric"
                  min="0"
                  max={MAX_GRACE_SECONDS}
                  step="1"
                  value={availabilityGrace()}
                  onInput={(event) => setAvailabilityGrace(event.currentTarget.value)}
                  placeholder="Use inherited behavior"
                />
              </label>
              <label class="flex items-center gap-3 rounded-md border border-border px-3 py-2">
                <input
                  type="checkbox"
                  class={formCheckbox}
                  checked={honorOperatorState()}
                  onChange={(event) => setHonorOperatorState(event.currentTarget.checked)}
                />
                <span class="text-sm text-base-content">
                  Honor maintenance and intentionally-offline state
                </span>
              </label>
              <label class="flex items-center gap-3 rounded-md border border-border px-3 py-2">
                <input
                  type="checkbox"
                  class={formCheckbox}
                  checked={backupAware()}
                  onChange={(event) => setBackupAware(event.currentTarget.checked)}
                />
                <span class="text-sm text-base-content">
                  Extend offline grace during Proxmox backups
                </span>
              </label>
              <label class={formField}>
                <span class={formLabel}>Post-backup grace (seconds)</span>
                <input
                  class={formControl}
                  type="number"
                  inputMode="numeric"
                  min="0"
                  max={MAX_GRACE_SECONDS}
                  step="1"
                  disabled={!backupAware()}
                  value={backupPostGrace()}
                  onInput={(event) => setBackupPostGrace(event.currentTarget.value)}
                />
              </label>
              <label class={formField}>
                <span class={formLabel}>Maximum backup deferral (seconds)</span>
                <input
                  class={formControl}
                  type="number"
                  inputMode="numeric"
                  min="1"
                  max={MAX_GRACE_SECONDS}
                  step="1"
                  disabled={!backupAware()}
                  value={backupMaxDeferral()}
                  onInput={(event) => setBackupMaxDeferral(event.currentTarget.value)}
                />
                <span class={formHelpText}>
                  Hard cap prevents a stale backup signal from hiding a real outage.
                </span>
              </label>
            </div>
            <Show when={hasUnsavedDefaultChanges() && !isReadOnly()}>
              <p role="status" class="text-xs text-amber-700 dark:text-amber-300">
                Default policy has unsaved edits. Save defaults to apply them to alerts and preview.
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
                  Resource values override type and global policies field by field.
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
                                    Editing
                                  </span>
                                }
                              >
                                <Button
                                  variant="secondary"
                                  size="sm"
                                  aria-label={`Edit ${item.resourceLabel} ${item.signalLabel} override`}
                                  onClick={() => selectSavedOverride(item)}
                                >
                                  Edit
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
                <FormSelect
                  label="Resource"
                  value={resourceId()}
                  onChange={(event) => setResourceId(event.currentTarget.value)}
                  fieldClass="lg:col-span-2"
                >
                  <For each={resourceOptions()}>
                    {(option) => <option value={option.id}>{option.label}</option>}
                  </For>
                </FormSelect>
                <FormSelect
                  label="Signal"
                  value={signal()}
                  onChange={(event) => setSignal(event.currentTarget.value as AlertIntentSignal)}
                >
                  <For each={signalOptions()}>
                    {(item) => <option value={item.value}>{item.label}</option>}
                  </For>
                </FormSelect>
                <label class={formField}>
                  <span class={formLabel}>Grace override (seconds)</span>
                  <input
                    class={formControl}
                    type="number"
                    inputMode="numeric"
                    min="0"
                    max={MAX_GRACE_SECONDS}
                    step="1"
                    value={overrideGrace()}
                    onInput={(event) => setOverrideGrace(event.currentTarget.value)}
                    placeholder="Inherit"
                  />
                  <span class={formHelpText}>Leave blank to inherit. 0 means no wait.</span>
                </label>
                <FormSelect
                  label="Operator state override"
                  value={overrideOperatorMode()}
                  help="Chooses whether this signal honors or ignores the resource's monitoring mode."
                  onChange={(event) =>
                    setOverrideOperatorMode(
                      event.currentTarget.value as 'inherit' | 'honor' | 'ignore',
                    )
                  }
                >
                  <option value="inherit">Inherit</option>
                  <option value="honor">Honor operator state</option>
                  <option value="ignore">Ignore operator state</option>
                </FormSelect>
                <Show when={signal() === 'state.offline'}>
                  <FormSelect
                    label="Backup handling override"
                    value={overrideBackupMode()}
                    onChange={(event) =>
                      setOverrideBackupMode(
                        event.currentTarget.value as 'inherit' | 'enabled' | 'disabled',
                      )
                    }
                  >
                    <option value="inherit">Inherit</option>
                    <option value="enabled">Extend during backups</option>
                    <option value="disabled">Do not extend</option>
                  </FormSelect>
                  <label class={formField}>
                    <span class={formLabel}>Post-backup grace (seconds)</span>
                    <input
                      class={formControl}
                      type="number"
                      inputMode="numeric"
                      min="0"
                      max={MAX_GRACE_SECONDS}
                      step="1"
                      disabled={overrideBackupMode() !== 'enabled'}
                      value={overrideBackupPostGrace()}
                      onInput={(event) => setOverrideBackupPostGrace(event.currentTarget.value)}
                    />
                  </label>
                  <label class={formField}>
                    <span class={formLabel}>Maximum backup deferral (seconds)</span>
                    <input
                      class={formControl}
                      type="number"
                      inputMode="numeric"
                      min="1"
                      max={MAX_GRACE_SECONDS}
                      step="1"
                      disabled={overrideBackupMode() !== 'enabled'}
                      value={overrideBackupMaxDeferral()}
                      onInput={(event) => setOverrideBackupMaxDeferral(event.currentTarget.value)}
                    />
                  </label>
                  <label class="flex items-center gap-3 rounded-md border border-border px-3 py-2">
                    <input
                      type="checkbox"
                      class={formCheckbox}
                      checked={previewBackupActive()}
                      onChange={(event) => setPreviewBackupActive(event.currentTarget.checked)}
                    />
                    <span class="text-sm text-base-content">Preview with backup active</span>
                  </label>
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
                          : `${summary().title} Operator state override above only changes whether this signal honors or ignores it.`}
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
              <Show when={selectedResource() && hasUnsavedOverrideChanges()}>
                <p role="status" class="text-xs text-amber-700 dark:text-amber-300">
                  Preview checks the saved policy. Save override first to preview your edits.
                </p>
              </Show>
              <Show when={hasSelectedOverride() && confirmingRemove()}>
                <div
                  role="region"
                  aria-label="Confirm override removal"
                  class="flex flex-col gap-2 rounded-md border border-red-200 bg-red-50 px-3 py-2.5 text-xs text-red-900 sm:flex-row sm:items-center sm:justify-between dark:border-red-800 dark:bg-red-950/30 dark:text-red-100"
                >
                  <span class="break-words">
                    Remove override for <span class="font-medium">{selectedResourceLabel()}</span> (
                    {selectedSignalLabel()})?
                  </span>
                  <div class="flex flex-wrap items-center justify-end gap-2 shrink-0">
                    <Button
                      variant="secondary"
                      size="sm"
                      disabled={saving()}
                      onClick={() => setConfirmingRemove(false)}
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
                    variant="danger"
                    disabled={saving()}
                    onClick={() => setConfirmingRemove(true)}
                  >
                    Remove override
                  </Button>
                </Show>
                <Button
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
                          Operator state override above only chooses whether this signal honors or
                          ignores the resource&apos;s monitoring mode. Restore Normal monitoring in
                          the resource&apos;s Manage tab (or under Proxmox → Backups → Backup
                          servers for an API-only PBS server).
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
