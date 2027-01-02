import { focusIfLost, restoreFocusAfterBusy } from '@/utils/focusIfLost';
import {
  Component,
  For,
  Index,
  Show,
  Suspense,
  createEffect,
  createMemo,
  createSignal,
  lazy,
  on,
  onMount,
} from 'solid-js';
import { Button } from '@/components/shared/Button';
import { CalloutCard } from '@/components/shared/CalloutCard';
import { FeatureGateSection } from '@/components/shared/FeatureGateSection';
import {
  formCheckbox,
  formControl,
  formField,
  formHelpText,
  formLabel,
} from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import { FormTextarea } from '@/components/shared/FormTextarea';
import {
  AvailabilityTargetsAPI,
  type AvailabilityDNSRecordType,
  type AvailabilityDNSTransport,
  type AvailabilityProbeProtocol,
  type AvailabilityHTTPAuthType,
  type AvailabilityHTTPMethod,
  type AvailabilityPushScheduleType,
  type AvailabilityTarget,
  type AvailabilityTargetKind,
  type AvailabilityTestResponse,
  type AvailabilityUDPMode,
} from '@/api/availabilityTargets';
import {
  AVAILABILITY_TARGET_PRESETS,
  CUSTOM_AVAILABILITY_PRESET_ID,
  applyAvailabilityTargetPreset,
  availabilityPresetById,
  type AvailabilityTargetPresetID,
} from '../availabilityTargetPresets';
import { useResources } from '@/hooks/useResources';
import { isFeatureAvailable } from '@/utils/featureReleases';
import {
  AVAILABILITY_TARGET_KINDS,
  getAvailabilityTargetAddLabel,
  getAvailabilityTargetKindInfo,
  suggestAvailabilityTargetKind,
} from '@/utils/availabilityTargetKinds';
import { getSourcePlatformLabel } from '@/utils/sourcePlatforms';
import { getPreferredInfrastructureDisplayName } from '@/utils/resourceIdentity';
import { getResourceTypeLabel } from '@/utils/resourceTypePresentation';
import {
  EXTERNAL_PROBE_FEATURE,
  AGENT_OBSERVATION_LOCATION_PREFIX,
  LOCAL_OBSERVATION_LOCATION_ID,
  agentIdFromObservationLocation,
  buildObservationLocationOptions,
  getExternalProbeGateBody,
  getExternalProbeGateTitle,
  getExternalProbeLockedHelpText,
  isExternalProbeLicenseError,
} from '@/utils/availabilityProbeAgents';
import { hasFeature, loadRuntimeCapabilities, runtimeCapabilitiesLoaded } from '@/stores/license';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import { presentationPolicyHidesCommercialSurfaces } from '@/stores/sessionPresentationPolicy';
import type { Resource } from '@/types/resource';
import { getAvailabilityTestDescription } from '../../availabilitySettingsModel';

interface AvailabilityForm {
  id: string;
  name: string;
  targetKind: AvailabilityTargetKind;
  address: string;
  protocol: AvailabilityProbeProtocol;
  port: string;
  path: string;
  udpMode: AvailabilityUDPMode;
  udpRequest: string;
  udpExpectedResponse: string;
  dnsQueryName: string;
  dnsRecordType: AvailabilityDNSRecordType;
  dnsTransport: AvailabilityDNSTransport;
  dnsExpectedValue: string;
  linkedResourceId: string;
  observationLocationIds: string[];
  enabled: boolean;
  pollIntervalSeconds: string;
  timeoutMillis: string;
  failureThreshold: string;
  monitorCertificate: boolean;
  certificateExpiryWarningDays: string;
  httpMethod: AvailabilityHTTPMethod;
  httpStatusMin: string;
  httpStatusMax: string;
  httpTextContains: string;
  httpJSONPath: string;
  httpJSONEquals: string;
  httpAuthType: AvailabilityHTTPAuthType;
  httpUsername: string;
  httpPassword: string;
  httpPasswordConfigured: boolean;
  httpBearerToken: string;
  httpBearerTokenConfigured: boolean;
  httpBody: string;
  httpBodyConfigured: boolean;
  httpBodyTouched: boolean;
  httpHeaders: AvailabilityHTTPHeaderForm[];
  httpTLSFingerprint: string;
  httpInsecureSkipVerify: boolean;
  pushToken: string;
  pushScheduleType: AvailabilityPushScheduleType;
  pushIntervalSeconds: string;
  pushCronExpression: string;
  pushGraceSeconds: string;
}

interface AvailabilityHTTPHeaderForm {
  id: string;
  name: string;
  value: string;
  valueConfigured: boolean;
}

interface AvailabilityTargetSlotProps {
  editingTargetId?: string | null;
  onCancel: () => void;
  onSaved: () => void;
  initialTargetKind?: AvailabilityTargetKind;
  /** A name and address a link filled in. They start the form and are edited like any other. */
  initialName?: string;
  initialAddress?: string;
  onToggleEnabled?: () => void;
  togglePending?: boolean;
  connectionEnabled?: boolean;
  onDelete?: () => void;
  deletePending?: boolean;
  deleteConfirming?: boolean;
  deleteError?: string | null;
}

const newAvailabilityForm = (
  initialTargetKind: AvailabilityTargetKind = 'service',
  prefill: { name?: string; address?: string } = {},
): AvailabilityForm => ({
  id: '',
  name: prefill.name ?? '',
  targetKind: initialTargetKind,
  address: prefill.address ?? '',
  protocol: 'icmp',
  port: '',
  path: '',
  udpMode: 'response_required',
  udpRequest: '',
  udpExpectedResponse: '',
  dnsQueryName: '',
  dnsRecordType: 'A',
  dnsTransport: 'udp',
  dnsExpectedValue: '',
  linkedResourceId: '',
  observationLocationIds: [LOCAL_OBSERVATION_LOCATION_ID],
  enabled: true,
  pollIntervalSeconds: '60',
  timeoutMillis: '2000',
  failureThreshold: '2',
  monitorCertificate: true,
  certificateExpiryWarningDays: '30',
  httpMethod: 'GET',
  httpStatusMin: '200',
  httpStatusMax: '399',
  httpTextContains: '',
  httpJSONPath: '',
  httpJSONEquals: '',
  httpAuthType: 'none',
  httpUsername: '',
  httpPassword: '',
  httpPasswordConfigured: false,
  httpBearerToken: '',
  httpBearerTokenConfigured: false,
  httpBody: '',
  httpBodyConfigured: false,
  httpBodyTouched: false,
  httpHeaders: [],
  httpTLSFingerprint: '',
  httpInsecureSkipVerify: false,
  pushToken: '',
  pushScheduleType: 'interval',
  pushIntervalSeconds: '86400',
  pushCronExpression: '0 3 * * *',
  pushGraceSeconds: '300',
});

const formFromTarget = (target: AvailabilityTarget): AvailabilityForm => {
  const headerSecrets = new Map(
    (target.httpSecrets?.headers ?? []).map((header) => [header.id, header.valueConfigured]),
  );
  return {
    id: target.id,
    name: target.name ?? '',
    targetKind: target.targetKind ?? 'service',
    address: target.address ?? '',
    protocol: target.protocol ?? 'icmp',
    port: target.port ? String(target.port) : '',
    path: target.path ?? '',
    udpMode: target.udpMode ?? 'response_required',
    udpRequest: target.udpRequest ?? '',
    udpExpectedResponse: target.udpExpectedResponse ?? '',
    dnsQueryName: target.dns?.queryName ?? '',
    dnsRecordType: target.dns?.recordType ?? 'A',
    dnsTransport: target.dns?.transport ?? 'udp',
    dnsExpectedValue: target.dns?.expectedValue ?? '',
    linkedResourceId: target.linkedResourceId ?? '',
    observationLocationIds: target.observationLocationIds?.length
      ? [...target.observationLocationIds]
      : target.probeAgentId
        ? [`${AGENT_OBSERVATION_LOCATION_PREFIX}${target.probeAgentId}`]
        : [LOCAL_OBSERVATION_LOCATION_ID],
    enabled: target.enabled ?? true,
    pollIntervalSeconds: String(target.pollIntervalSeconds ?? 60),
    timeoutMillis: String(target.timeoutMillis ?? 2000),
    failureThreshold: String(target.failureThreshold ?? 2),
    monitorCertificate: target.certificateMonitoringDisabled !== true,
    certificateExpiryWarningDays: String(target.certificateExpiryWarningDays ?? 30),
    httpMethod: target.http?.method ?? 'GET',
    httpStatusMin: String(target.http?.expectedStatusMin ?? 200),
    httpStatusMax: String(target.http?.expectedStatusMax ?? 399),
    httpTextContains: target.http?.textContains ?? '',
    httpJSONPath: target.http?.jsonPath ?? '',
    httpJSONEquals: target.http?.jsonEquals ?? '',
    httpAuthType: target.http?.authentication.type ?? 'none',
    httpUsername: target.http?.authentication.username ?? '',
    httpPassword: '',
    httpPasswordConfigured: target.httpSecrets?.passwordConfigured ?? false,
    httpBearerToken: '',
    httpBearerTokenConfigured: target.httpSecrets?.bearerTokenConfigured ?? false,
    httpBody: '',
    httpBodyConfigured: target.httpSecrets?.bodyConfigured ?? false,
    httpBodyTouched: false,
    httpHeaders: (target.http?.headers ?? []).map((header) => ({
      id: header.id,
      name: header.name,
      value: '',
      valueConfigured: headerSecrets.get(header.id) ?? false,
    })),
    httpTLSFingerprint: target.http?.tlsFingerprintSha256 ?? '',
    httpInsecureSkipVerify: target.http?.insecureSkipVerify === true,
    pushToken: target.push?.token ?? '',
    pushScheduleType: target.push?.scheduleType ?? 'interval',
    pushIntervalSeconds: String(target.push?.intervalSeconds ?? 86400),
    pushCronExpression: target.push?.cronExpression ?? '0 3 * * *',
    pushGraceSeconds: String(target.push?.graceSeconds ?? 300),
  };
};

const parsePositiveInt = (value: string): number | undefined => {
  const parsed = Number.parseInt(value.trim(), 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : undefined;
};

const parseNonNegativeInt = (value: string): number | undefined => {
  const parsed = Number.parseInt(value.trim(), 10);
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : undefined;
};

const AvailabilityDnsConfigSection = lazy(() => import('./AvailabilityDnsConfigSection'));
const AvailabilityPushConfigSection = lazy(() => import('./AvailabilityPushConfigSection'));

const payloadFromForm = (form: AvailabilityForm): AvailabilityTarget => {
  const port = parsePositiveInt(form.port);
  const isHTTP = form.protocol === 'http' || form.protocol === 'https';
  const isPush = form.protocol === 'push';
  const httpPassword = form.httpPassword ? form.httpPassword : undefined;
  const httpBearerToken = form.httpBearerToken ? form.httpBearerToken : undefined;
  const httpBody =
    form.httpMethod === 'POST' && (form.httpBodyTouched || form.httpBody)
      ? form.httpBody
      : undefined;
  return {
    id: form.id,
    name: form.name.trim(),
    targetKind: form.targetKind,
    address: isPush ? '' : form.address.trim(),
    protocol: form.protocol,
    // The server decodes an update onto the stored check, so a field the
    // operator emptied is sent as empty. Leaving it out would keep the old value.
    port: form.protocol === 'icmp' || isPush ? 0 : (port ?? 0),
    path: isHTTP ? form.path.trim() : '',
    udpMode: form.protocol === 'udp' ? form.udpMode : undefined,
    udpRequest: form.protocol === 'udp' ? form.udpRequest : undefined,
    udpExpectedResponse: form.protocol === 'udp' ? form.udpExpectedResponse : undefined,
    linkedResourceId: form.linkedResourceId.trim(),
    // Always serialized, never `undefined`: the server decodes updates onto the
    // existing record, so an explicit empty string is what clears a probe
    // assignment and moves the check back to the local Pulse server.
    probeAgentId: isPush
      ? ''
      : form.observationLocationIds.length === 1
        ? agentIdFromObservationLocation(form.observationLocationIds[0])
        : '',
    observationLocationIds: isPush
      ? [LOCAL_OBSERVATION_LOCATION_ID]
      : [...form.observationLocationIds],
    enabled: form.enabled,
    pollIntervalSeconds: isPush ? undefined : parsePositiveInt(form.pollIntervalSeconds),
    timeoutMillis: isPush ? undefined : parsePositiveInt(form.timeoutMillis),
    failureThreshold: parsePositiveInt(form.failureThreshold) ?? (isPush ? 1 : undefined),
    certificateMonitoringDisabled: form.protocol === 'https' ? !form.monitorCertificate : false,
    certificateExpiryWarningDays:
      form.protocol === 'https' ? parsePositiveInt(form.certificateExpiryWarningDays) : 0,
    push: isPush
      ? {
          scheduleType: form.pushScheduleType,
          intervalSeconds:
            form.pushScheduleType === 'interval'
              ? (parsePositiveInt(form.pushIntervalSeconds) ?? 86400)
              : undefined,
          cronExpression:
            form.pushScheduleType === 'cron' ? form.pushCronExpression.trim() : undefined,
          graceSeconds: parseNonNegativeInt(form.pushGraceSeconds) ?? 300,
        }
      : undefined,
    http: isHTTP
      ? {
          method: form.httpMethod,
          headers: form.httpHeaders.map((header) => ({
            id: header.id,
            name: header.name.trim(),
            value: header.value || undefined,
          })),
          authentication: {
            type: form.httpAuthType,
            username: form.httpAuthType === 'basic' ? form.httpUsername.trim() : undefined,
            password: form.httpAuthType === 'basic' ? httpPassword : undefined,
            bearerToken: form.httpAuthType === 'bearer' ? httpBearerToken : undefined,
          },
          body: httpBody,
          expectedStatusMin: parsePositiveInt(form.httpStatusMin) ?? 200,
          expectedStatusMax: parsePositiveInt(form.httpStatusMax) ?? 399,
          textContains: form.httpMethod !== 'HEAD' ? form.httpTextContains.trim() : '',
          jsonPath: form.httpMethod !== 'HEAD' ? form.httpJSONPath.trim() : '',
          jsonEquals: form.httpMethod !== 'HEAD' ? form.httpJSONEquals.trim() : '',
          // Always serialized: the server decodes updates onto the existing
          // record, so an omitted value would keep the stored one.
          tlsFingerprintSha256: form.protocol === 'https' ? form.httpTLSFingerprint.trim() : '',
          insecureSkipVerify: form.protocol === 'https' && form.httpInsecureSkipVerify,
        }
      : undefined,
    dns:
      form.protocol === 'dns'
        ? {
            queryName: form.dnsQueryName.trim(),
            recordType: form.dnsRecordType,
            transport: form.dnsTransport,
            expectedValue: form.dnsExpectedValue.trim(),
          }
        : undefined,
  };
};

const presetSensitiveFormKeys: ReadonlySet<keyof AvailabilityForm> = new Set([
  'path',
  'port',
  'protocol',
  'targetKind',
  'udpMode',
  'udpRequest',
  'udpExpectedResponse',
  'dnsQueryName',
  'dnsRecordType',
  'dnsTransport',
  'dnsExpectedValue',
]);

const defaultFailureThreshold = (protocol: AvailabilityProbeProtocol) =>
  protocol === 'push' ? '1' : '2';

/** One missed job matters; one dropped probe may not. A number the user chose stays. */
const failureThresholdFor = (form: AvailabilityForm, protocol: AvailabilityProbeProtocol) =>
  form.failureThreshold === defaultFailureThreshold(form.protocol)
    ? defaultFailureThreshold(protocol)
    : form.failureThreshold;

const initialPresetForTargetKind = (
  targetKind: AvailabilityTargetKind | undefined,
): AvailabilityTargetPresetID =>
  targetKind === 'machine' ? 'ping-machine' : CUSTOM_AVAILABILITY_PRESET_ID;

export const AvailabilityTargetSlot: Component<AvailabilityTargetSlotProps> = (props) => {
  const { resources } = useResources();

  const linkableResources = createMemo<Resource[]>(() =>
    resources().filter((r) => r.type !== 'network-endpoint'),
  );

  const groupedLinkableResources = createMemo(() => {
    const groups = new Map<string, Resource[]>();
    for (const r of linkableResources()) {
      const platform = r.platformType || 'generic';
      const list = groups.get(platform);
      if (list) {
        list.push(r);
      } else {
        groups.set(platform, [r]);
      }
    }
    for (const list of groups.values()) {
      list.sort((a, b) =>
        getPreferredInfrastructureDisplayName(a).localeCompare(
          getPreferredInfrastructureDisplayName(b),
        ),
      );
    }
    return [...groups.entries()].sort((a, b) =>
      getSourcePlatformLabel(a[0]).localeCompare(getSourcePlatformLabel(b[0])),
    );
  });

  const [form, setForm] = createSignal<AvailabilityForm>(
    newAvailabilityForm(props.initialTargetKind, {
      name: props.initialName,
      address: props.initialAddress,
    }),
  );
  const [selectedPreset, setSelectedPreset] = createSignal<AvailabilityTargetPresetID>(
    initialPresetForTargetKind(props.initialTargetKind),
  );
  const [loading, setLoading] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [testing, setTesting] = createSignal(false);
  const [rotatingPushToken, setRotatingPushToken] = createSignal(false);
  const [createdPushTargetId, setCreatedPushTargetId] = createSignal<string | null>(null);
  const [error, setError] = createSignal<string | null>(null);
  const [addressMissing, setAddressMissing] = createSignal(false);
  let addressInput: HTMLInputElement | undefined;
  const [testResult, setTestResult] = createSignal<AvailabilityTestResponse | null>(null);

  const pushChecksAvailable = () => isFeatureAvailable('availabilityPushChecks');
  const visiblePresets = createMemo(() =>
    AVAILABILITY_TARGET_PRESETS.filter(
      (preset) => !preset.featureGate || isFeatureAvailable(preset.featureGate),
    ),
  );
  const isPushProtocol = () => form().protocol === 'push';
  let feedbackElement: HTMLDivElement | undefined;
  const revealFeedback = () => {
    if (typeof feedbackElement?.scrollIntoView === 'function') {
      feedbackElement.scrollIntoView({ block: 'nearest' });
    }
  };
  // Set when the server rejects a probe assignment with the canonical 402, so a
  // stale cached capability set still lands on the upgrade gate.
  const [probeLicenseRejected, setProbeLicenseRejected] = createSignal(false);

  const observationLocationOptions = createMemo(() => buildObservationLocationOptions(resources()));
  const missingObservationLocations = createMemo(() => {
    const known = new Set(observationLocationOptions().map((option) => option.id));
    return form().observationLocationIds.filter((locationId) => !known.has(locationId));
  });
  const externalProbeLicensed = createMemo(
    () =>
      !probeLicenseRejected() && runtimeCapabilitiesLoaded() && hasFeature(EXTERNAL_PROBE_FEATURE),
  );
  const externalProbeLocked = createMemo(
    () => probeLicenseRejected() || (runtimeCapabilitiesLoaded() && !externalProbeLicensed()),
  );

  const linkedResourceMissing = createMemo(() => {
    const id = form().linkedResourceId.trim();
    if (!id) return false;
    return !linkableResources().some((r) => r.id === id);
  });

  const updateForm = (patch: Partial<AvailabilityForm>, preservePreset = false) => {
    setForm((current) => ({ ...current, ...patch }));
    if (
      !preservePreset &&
      Object.keys(patch).some((key) => presetSensitiveFormKeys.has(key as keyof AvailabilityForm))
    ) {
      setSelectedPreset(CUSTOM_AVAILABILITY_PRESET_ID);
    }
    setError(null);
    if ('address' in patch || 'protocol' in patch) setAddressMissing(false);
    setTestResult(null);
  };

  const toggleObservationLocation = (locationId: string, selected: boolean) => {
    const current = form().observationLocationIds;
    const next = selected
      ? [...new Set([...current, locationId])]
      : current.filter((candidate) => candidate !== locationId);
    if (next.length === 0) return;
    updateForm({ observationLocationIds: next });
  };

  const updateHTTPHeader = (index: number, patch: Partial<AvailabilityHTTPHeaderForm>) => {
    updateForm({
      httpHeaders: form().httpHeaders.map((header, headerIndex) =>
        headerIndex === index ? { ...header, ...patch } : header,
      ),
    });
  };

  const addHTTPHeader = () => {
    const id =
      globalThis.crypto?.randomUUID?.() ??
      `http-header-${Date.now()}-${form().httpHeaders.length + 1}`;
    updateForm({
      httpHeaders: [...form().httpHeaders, { id, name: '', value: '', valueConfigured: false }],
    });
  };

  let addHeaderButton: HTMLButtonElement | undefined;
  let targetKindSelect: HTMLSelectElement | undefined;
  let bodyField: HTMLTextAreaElement | undefined;

  const removeHTTPHeader = (index: number) => {
    updateForm({
      httpHeaders: form().httpHeaders.filter((_, headerIndex) => headerIndex !== index),
    });
    focusIfLost(() => addHeaderButton);
  };

  const selectedPresetConfig = () => availabilityPresetById(selectedPreset());

  const addressPlaceholder = () =>
    selectedPresetConfig()?.addressPlaceholder ??
    (form().protocol === 'http' || form().protocol === 'https'
      ? `${form().protocol}://service.local/status`
      : form().protocol === 'dns'
        ? '192.168.1.53'
        : (getAvailabilityTargetKindInfo(form().targetKind)?.addressPlaceholder ?? 'device.local'));

  const portPlaceholder = () =>
    selectedPresetConfig()?.portPlaceholder ??
    (form().protocol === 'http' || form().protocol === 'https'
      ? 'Optional'
      : form().protocol === 'dns'
        ? '53 (default)'
        : '1883');

  const namePlaceholder = () =>
    getAvailabilityTargetKindInfo(form().targetKind)?.namePlaceholder ?? 'energy-monitor';

  const addButtonLabel = () => getAvailabilityTargetAddLabel(form().targetKind);

  // What machines Pulse monitors use as their default gateway: a check on one
  // of those addresses is a check on the router.
  const gatewayAddresses = createMemo(() => {
    const addresses = new Set<string>();
    for (const resource of resources()) {
      for (const gateway of resource.agent?.defaultGateways ?? []) {
        if (gateway.address) addresses.add(gateway.address);
      }
    }
    return addresses;
  });
  // Offered, never applied: the owner's choice of type is what every page
  // reads, so a name must not change it behind their back. Nothing is offered
  // once the type says what the thing is.
  const suggestedKind = createMemo(() => {
    // The offer is about how the map draws the check, so it waits for the map.
    if (!isFeatureAvailable('infrastructureMap')) return undefined;
    const current = form().targetKind;
    if (current !== 'service' && current !== 'device') return undefined;
    return getAvailabilityTargetKindInfo(
      suggestAvailabilityTargetKind({
        name: form().name,
        address: form().address,
        gatewayAddresses: gatewayAddresses(),
      }),
    );
  });

  const handlePresetChange = (presetId: AvailabilityTargetPresetID) => {
    setSelectedPreset(presetId);
    setError(null);
    setTestResult(null);
    if (presetId === CUSTOM_AVAILABILITY_PRESET_ID) return;
    setForm((current) => {
      const next = applyAvailabilityTargetPreset(current, presetId);
      return { ...next, failureThreshold: failureThresholdFor(current, next.protocol) };
    });
  };

  // Pause and Resume in the footer save at once. The form keeps its other edits
  // but takes the new state, so a later save does not undo it.
  createEffect(
    on(
      () => props.connectionEnabled,
      (enabled) => {
        if (enabled !== undefined) setForm((current) => ({ ...current, enabled }));
      },
      { defer: true },
    ),
  );

  onMount(async () => {
    void loadRuntimeCapabilities();
    const targetId = props.editingTargetId?.trim();
    if (!targetId) return;
    setLoading(true);
    setError(null);
    try {
      const targets = await AvailabilityTargetsAPI.list();
      const target = targets.find((item) => item.id === targetId);
      if (!target) {
        setError('The saved availability target could not be found.');
        return;
      }
      setForm(formFromTarget(target));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load availability target.');
    } finally {
      setLoading(false);
    }
  });

  const requireAddress = () => {
    if (isPushProtocol() || form().address.trim()) return true;
    setError(null);
    setTestResult(null);
    setAddressMissing(true);
    addressInput?.focus();
    return false;
  };

  const handleTest = async () => {
    if (!requireAddress()) return;
    setTesting(true);
    setError(null);
    setTestResult(null);
    try {
      const result = await AvailabilityTargetsAPI.test(payloadFromForm(form()));
      setTestResult(result);
      queueMicrotask(revealFeedback);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Availability test failed.');
      queueMicrotask(revealFeedback);
    } finally {
      setTesting(false);
    }
  };

  const activeTargetId = () => props.editingTargetId?.trim() || createdPushTargetId() || '';

  const handleSave = async () => {
    if (!requireAddress()) return;
    setSaving(true);
    setError(null);
    setTestResult(null);
    const payload = payloadFromForm(form());
    try {
      const targetId = activeTargetId();
      if (targetId) {
        await AvailabilityTargetsAPI.update(targetId, payload);
        props.onSaved();
      } else {
        const created = await AvailabilityTargetsAPI.create(payload);
        if (payload.protocol === 'push' && created.push?.token) {
          setCreatedPushTargetId(created.id);
          setForm(formFromTarget(created));
          queueMicrotask(revealFeedback);
          return;
        }
        props.onSaved();
      }
    } catch (err) {
      if (
        payload.observationLocationIds?.some((locationId) =>
          locationId.startsWith(AGENT_OBSERVATION_LOCATION_PREFIX),
        ) &&
        isExternalProbeLicenseError(err)
      ) {
        setProbeLicenseRejected(true);
        setError(getExternalProbeGateBody());
        return;
      }
      setError(err instanceof Error ? err.message : 'Failed to save availability target.');
    } finally {
      setSaving(false);
    }
  };

  const isBusy = () =>
    loading() || saving() || testing() || rotatingPushToken() || Boolean(props.deletePending);
  const isEditing = () => Boolean(props.editingTargetId);

  let doneButton: HTMLButtonElement | undefined;
  // Creating a push check swaps the Add button for Save changes and Done.
  restoreFocusAfterBusy(
    () => saving() || testing() || Boolean(props.togglePending) || Boolean(props.deletePending),
    () => doneButton,
  );

  return (
    <div class="flex min-h-0 flex-1 flex-col">
      <div class="min-h-0 flex-1 space-y-6 overflow-y-auto p-4">
        <Show when={loading()}>
          <div
            role="status"
            class="rounded-md border border-border bg-surface-alt px-4 py-3 text-sm text-muted"
          >
            Loading target…
          </div>
        </Show>

        <div class="grid min-w-0 gap-4 sm:grid-cols-2">
          <FormSelect
            label="Preset"
            value={selectedPreset()}
            onChange={(event) =>
              handlePresetChange(event.currentTarget.value as AvailabilityTargetPresetID)
            }
            fieldClass="sm:col-span-2"
          >
            <option value={CUSTOM_AVAILABILITY_PRESET_ID}>Custom endpoint</option>
            <For each={visiblePresets()}>
              {(preset) => <option value={preset.id}>{preset.label}</option>}
            </For>
          </FormSelect>
          <FormSelect
            ref={(element) => (targetKindSelect = element)}
            label="Target type"
            value={form().targetKind}
            onChange={(event) =>
              updateForm({ targetKind: event.currentTarget.value as AvailabilityTargetKind })
            }
          >
            <For each={AVAILABILITY_TARGET_KINDS}>
              {(kind) => <option value={kind.value}>{kind.label}</option>}
            </For>
          </FormSelect>
          <label class={formField}>
            <span class={formLabel}>Name</span>
            <input
              class={formControl}
              value={form().name}
              onInput={(event) => updateForm({ name: event.currentTarget.value })}
              placeholder={namePlaceholder()}
            />
          </label>
          <Show when={suggestedKind()}>
            {(kind) => (
              <p
                class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted sm:col-span-2"
                data-testid="availability-kind-suggestion"
              >
                <span>
                  This looks like your {kind().noun}. The map draws it as one when its type says so.
                </span>
                <Button
                  variant="outline"
                  size="settingsAction"
                  onClick={() => {
                    updateForm({ targetKind: kind().value });
                    focusIfLost(() => targetKindSelect);
                  }}
                >
                  Use {kind().label}
                </Button>
              </p>
            )}
          </Show>
          <FormSelect
            label="Probe"
            value={form().protocol}
            onChange={(event) => {
              const nextProtocol = event.currentTarget.value as AvailabilityProbeProtocol;
              updateForm({
                protocol: nextProtocol,
                failureThreshold: failureThresholdFor(form(), nextProtocol),
              });
            }}
          >
            <option value="icmp">ICMP ping</option>
            <option value="tcp">TCP port</option>
            <option value="udp">UDP datagram</option>
            <option value="dns">DNS resolution</option>
            <option value="http">HTTP</option>
            <option value="https">HTTPS</option>
            <Show when={pushChecksAvailable() || isPushProtocol()}>
              <option value="push">Push / Heartbeat</option>
            </Show>
          </FormSelect>
          <Show when={!isPushProtocol()}>
            <label class={`${formField} sm:col-span-2`}>
              <span class={formLabel}>
                {form().protocol === 'http' || form().protocol === 'https'
                  ? 'URL or host'
                  : form().protocol === 'dns'
                    ? 'DNS server address'
                    : 'Address'}
              </span>
              <input
                ref={addressInput}
                class={formControl}
                value={form().address}
                onInput={(event) => updateForm({ address: event.currentTarget.value })}
                placeholder={addressPlaceholder()}
                aria-invalid={addressMissing()}
                aria-describedby={addressMissing() ? 'availability-address-error' : undefined}
              />
              <Show when={addressMissing()}>
                <span
                  id="availability-address-error"
                  role="alert"
                  class="text-sm text-red-600 dark:text-red-400"
                >
                  Enter the address to check.
                </span>
              </Show>
              <span class={formHelpText}>
                {form().protocol === 'icmp'
                  ? 'Use a hostname or IP address. Pulse sends one ping each time it checks.'
                  : form().protocol === 'tcp'
                    ? 'Use a hostname or IP address and the port to open.'
                    : form().protocol === 'udp'
                      ? 'Use a hostname or unicast IP. Pulse sends one small packet each time it checks.'
                      : form().protocol === 'dns'
                        ? 'Use the DNS resolver IP or hostname (for example Pi-hole, AdGuard Home, or Unbound).'
                        : 'Use a full URL or hostname, then say below which answer counts as working.'}
              </span>
            </label>
          </Show>
          <Show when={isPushProtocol() && (pushChecksAvailable() || Boolean(form().pushToken))}>
            <Suspense>
              <AvailabilityPushConfigSection
                activeTargetId={activeTargetId()}
                justCreated={Boolean(createdPushTargetId())}
                scheduleType={form().pushScheduleType}
                intervalSeconds={form().pushIntervalSeconds}
                cronExpression={form().pushCronExpression}
                graceSeconds={form().pushGraceSeconds}
                token={form().pushToken}
                busy={isBusy()}
                onChange={(patch) => updateForm(patch)}
                onError={setError}
                onRotatingChange={setRotatingPushToken}
              />
            </Suspense>
          </Show>
          <FormSelect
            label="Link to resource (optional)"
            value={form().linkedResourceId}
            onChange={(event) => updateForm({ linkedResourceId: event.currentTarget.value })}
            fieldClass="sm:col-span-2"
            help="Link this check to a known resource so its status appears on that resource's row. Leave empty to attach only when its IP address or full hostname has one exact match."
          >
            <option value="">Attach on one exact address match (recommended)</option>
            <Show when={linkedResourceMissing()}>
              <option value={form().linkedResourceId}>
                {form().linkedResourceId} (not currently discovered)
              </option>
            </Show>
            <For each={groupedLinkableResources()}>
              {([platform, items]) => (
                <optgroup label={getSourcePlatformLabel(platform)}>
                  <For each={items}>
                    {(resource) => {
                      const typeLabel = getResourceTypeLabel(resource.type);
                      return (
                        <option value={resource.id}>
                          {getPreferredInfrastructureDisplayName(resource)}
                          {typeLabel ? ` (${typeLabel})` : ''}
                        </option>
                      );
                    }}
                  </For>
                </optgroup>
              )}
            </For>
          </FormSelect>
          <Show when={!isPushProtocol()}>
            <fieldset class="space-y-3 sm:col-span-2">
              <legend class={formLabel}>Observation locations</legend>
              <p class={formHelpText}>
                Run this check from more than one place. Pulse shows each result, so a problem on
                one network is not reported as an outage everywhere.
              </p>
              <div class="grid gap-2 sm:grid-cols-2" data-observation-location-picker>
                <For each={observationLocationOptions()}>
                  {(option) => {
                    const selected = () => form().observationLocationIds.includes(option.id);
                    const locked = () => option.kind === 'agent' && externalProbeLocked();
                    return (
                      <label class="flex items-start gap-3 rounded-md border border-border bg-surface px-3 py-3 text-sm">
                        <input
                          class={formCheckbox}
                          type="checkbox"
                          checked={selected()}
                          disabled={
                            locked() || (selected() && form().observationLocationIds.length === 1)
                          }
                          onChange={(event) =>
                            toggleObservationLocation(option.id, event.currentTarget.checked)
                          }
                        />
                        <span class="min-w-0">
                          <span class="block font-medium text-base-content">{option.label}</span>
                          <span class="block text-xs text-muted">
                            {option.kind === 'pulse'
                              ? 'Runs on this server'
                              : 'Runs on this Pulse Agent machine'}
                          </span>
                        </span>
                      </label>
                    );
                  }}
                </For>
                <For each={missingObservationLocations()}>
                  {(locationId) => (
                    <CalloutCard tone="warning" scale="compact" padding="sm">
                      <label class="flex items-start gap-3 text-sm">
                        <input
                          class={formCheckbox}
                          type="checkbox"
                          checked
                          disabled={form().observationLocationIds.length === 1}
                          onChange={(event) =>
                            toggleObservationLocation(locationId, event.currentTarget.checked)
                          }
                        />
                        <span class="min-w-0">
                          <span class="block font-medium text-base-content">
                            {agentIdFromObservationLocation(locationId) || locationId}
                          </span>
                          <span class="block text-xs text-amber-700 dark:text-amber-300">
                            Not currently connected
                          </span>
                        </span>
                      </label>
                    </CalloutCard>
                  )}
                </For>
              </div>
              <Show when={externalProbeLocked()}>
                <p class={formHelpText}>{getExternalProbeLockedHelpText()}</p>
              </Show>
              <Show when={externalProbeLocked()}>
                <div class="rounded-md border border-border bg-surface-alt p-4">
                  <FeatureGateSection
                    title={getExternalProbeGateTitle()}
                    body={getExternalProbeGateBody()}
                    upgradeDestination={getUpgradeActionDestination(EXTERNAL_PROBE_FEATURE)}
                    showUpgradePrompts={!presentationPolicyHidesCommercialSurfaces()}
                  />
                </div>
              </Show>
            </fieldset>
          </Show>
          <Show when={form().protocol !== 'icmp' && !isPushProtocol()}>
            <label class={formField}>
              <span class={formLabel}>Port</span>
              <input
                class={formControl}
                inputMode="numeric"
                value={form().port}
                onInput={(event) => updateForm({ port: event.currentTarget.value })}
                placeholder={portPlaceholder()}
              />
            </label>
          </Show>
          <Show when={form().protocol === 'dns'}>
            <Suspense>
              <AvailabilityDnsConfigSection
                queryName={form().dnsQueryName}
                recordType={form().dnsRecordType}
                transport={form().dnsTransport}
                expectedValue={form().dnsExpectedValue}
                onChange={(patch) => updateForm(patch)}
              />
            </Suspense>
          </Show>
          <Show when={form().protocol === 'http' || form().protocol === 'https'}>
            <label class={formField}>
              <span class={formLabel}>Path override</span>
              <input
                class={formControl}
                value={form().path}
                onInput={(event) => updateForm({ path: event.currentTarget.value })}
                placeholder="/health"
              />
            </label>
          </Show>
          <Show when={form().protocol === 'http' || form().protocol === 'https'}>
            <section class="space-y-4 rounded-lg border border-border p-4 sm:col-span-2">
              <div>
                <h3 class="text-sm font-semibold text-base-content">
                  What proves this service is working?
                </h3>
                <p class="mt-1 text-xs text-muted">
                  Pulse shows whether the server answered and whether the answer was the one you
                  expect. It never stores response bodies or credentials in the check history.
                </p>
              </div>

              <div class="grid gap-4 sm:grid-cols-3">
                <FormSelect
                  label="Request method"
                  value={form().httpMethod}
                  onChange={(event) =>
                    updateForm({ httpMethod: event.currentTarget.value as AvailabilityHTTPMethod })
                  }
                >
                  <option value="HEAD">HEAD</option>
                  <option value="GET">GET</option>
                  <option value="POST">POST</option>
                </FormSelect>
                <label class={formField}>
                  <span class={formLabel}>Accepted status from</span>
                  <input
                    class={formControl}
                    inputMode="numeric"
                    value={form().httpStatusMin}
                    onInput={(event) => updateForm({ httpStatusMin: event.currentTarget.value })}
                    placeholder="200"
                  />
                </label>
                <label class={formField}>
                  <span class={formLabel}>Accepted status to</span>
                  <input
                    class={formControl}
                    inputMode="numeric"
                    value={form().httpStatusMax}
                    onInput={(event) => updateForm({ httpStatusMax: event.currentTarget.value })}
                    placeholder="399"
                  />
                </label>
              </div>

              <Show when={form().httpMethod === 'POST'}>
                <div class={formField}>
                  <FormTextarea
                    ref={(element) => (bodyField = element)}
                    label="Request body (optional)"
                    textareaBaseClass={`${formControl} min-h-24 sm:min-h-24 font-mono text-xs`}
                    help="Up to 8 KiB. Kept out of history and test output."
                    value={form().httpBody}
                    onInput={(event) =>
                      updateForm({
                        httpBody: event.currentTarget.value,
                        httpBodyConfigured: false,
                        httpBodyTouched: true,
                      })
                    }
                    placeholder={
                      form().httpBodyConfigured
                        ? 'Saved. Leave blank to keep it'
                        : '{"operation":"health"}'
                    }
                  />
                  <Show when={form().httpBodyConfigured && !form().httpBodyTouched}>
                    <div>
                      <button
                        type="button"
                        class="min-h-6 text-xs font-medium text-red-600 hover:underline dark:text-red-400"
                        onClick={() => {
                          updateForm({
                            httpBody: '',
                            httpBodyConfigured: false,
                            httpBodyTouched: true,
                          });
                          focusIfLost(() => bodyField);
                        }}
                      >
                        Remove stored body
                      </button>
                    </div>
                  </Show>
                </div>
              </Show>

              <div class="grid min-w-0 gap-4 sm:grid-cols-2">
                <FormSelect
                  label="Authentication"
                  value={form().httpAuthType}
                  onChange={(event) =>
                    updateForm({
                      httpAuthType: event.currentTarget.value as AvailabilityHTTPAuthType,
                    })
                  }
                >
                  <option value="none">None</option>
                  <option value="basic">Basic authentication</option>
                  <option value="bearer">Bearer token</option>
                </FormSelect>
                <Show when={form().httpAuthType === 'basic'}>
                  <label class={formField}>
                    <span class={formLabel}>Username</span>
                    <input
                      class={formControl}
                      value={form().httpUsername}
                      autocomplete="username"
                      onInput={(event) => updateForm({ httpUsername: event.currentTarget.value })}
                    />
                  </label>
                  <label class={formField}>
                    <span class={formLabel}>Password</span>
                    <input
                      class={formControl}
                      type="password"
                      autocomplete="new-password"
                      value={form().httpPassword}
                      onInput={(event) =>
                        updateForm({
                          httpPassword: event.currentTarget.value,
                          httpPasswordConfigured: false,
                        })
                      }
                      placeholder={
                        form().httpPasswordConfigured ? 'Saved. Leave blank to keep it' : 'Required'
                      }
                    />
                  </label>
                </Show>
                <Show when={form().httpAuthType === 'bearer'}>
                  <label class={formField}>
                    <span class={formLabel}>Bearer token</span>
                    <input
                      class={formControl}
                      type="password"
                      autocomplete="new-password"
                      value={form().httpBearerToken}
                      onInput={(event) =>
                        updateForm({
                          httpBearerToken: event.currentTarget.value,
                          httpBearerTokenConfigured: false,
                        })
                      }
                      placeholder={
                        form().httpBearerTokenConfigured
                          ? 'Saved. Leave blank to keep it'
                          : 'Required'
                      }
                    />
                  </label>
                </Show>
              </div>

              <div class="space-y-3">
                <div class="flex items-center justify-between gap-3">
                  <div>
                    <div class={formLabel}>Request headers</div>
                    <div class={formHelpText}>Optional. Saved values are never shown again.</div>
                  </div>
                  <Button
                    ref={addHeaderButton}
                    variant="outline"
                    size="settingsAction"
                    onClick={addHTTPHeader}
                  >
                    Add header
                  </Button>
                </div>
                {/* By position: typing replaces the header object, and a keyed list
                    would rebuild the field being typed in. */}
                <Index each={form().httpHeaders}>
                  {(header, index) => (
                    <div class="grid gap-2 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
                      <label class={formField}>
                        <span class={formLabel}>Header name</span>
                        <input
                          class={formControl}
                          value={header().name}
                          onInput={(event) =>
                            updateHTTPHeader(index, { name: event.currentTarget.value })
                          }
                          placeholder="X-Health-Check"
                        />
                      </label>
                      <label class={formField}>
                        <span class={formLabel}>Header value</span>
                        <input
                          class={formControl}
                          type="password"
                          value={header().value}
                          onInput={(event) =>
                            updateHTTPHeader(index, {
                              value: event.currentTarget.value,
                              valueConfigured: false,
                            })
                          }
                          placeholder={
                            header().valueConfigured ? 'Saved. Leave blank to keep it' : 'Value'
                          }
                        />
                      </label>
                      <Button
                        variant="dangerOutline"
                        size="settingsAction"
                        onClick={() => removeHTTPHeader(index)}
                        aria-label={`Remove header ${header().name.trim() || index + 1}`}
                      >
                        Remove
                      </Button>
                    </div>
                  )}
                </Index>
              </div>

              <Show when={form().httpMethod !== 'HEAD'}>
                <div class="grid min-w-0 gap-4 sm:grid-cols-2">
                  <label class={formField}>
                    <span class={formLabel}>Response contains text (optional)</span>
                    <input
                      class={formControl}
                      value={form().httpTextContains}
                      onInput={(event) =>
                        updateForm({ httpTextContains: event.currentTarget.value })
                      }
                      placeholder="healthy"
                    />
                  </label>
                  <div />
                  <label class={formField}>
                    <span class={formLabel}>JSON path (optional)</span>
                    <input
                      class={formControl}
                      value={form().httpJSONPath}
                      onInput={(event) => updateForm({ httpJSONPath: event.currentTarget.value })}
                      placeholder="data.status"
                    />
                    <span class={formHelpText}>
                      Separate fields with dots, such as data.status or items[0].state.
                    </span>
                  </label>
                  <label class={formField}>
                    <span class={formLabel}>JSON value equals (optional)</span>
                    <input
                      class={formControl}
                      value={form().httpJSONEquals}
                      onInput={(event) => updateForm({ httpJSONEquals: event.currentTarget.value })}
                      placeholder="ok"
                    />
                  </label>
                </div>
              </Show>
            </section>
          </Show>
          <Show when={form().protocol === 'https'}>
            <div class="flex items-center rounded-md border border-border bg-surface-alt px-4 py-3">
              <label class="flex items-center gap-3">
                <input
                  type="checkbox"
                  class={formCheckbox}
                  checked={form().monitorCertificate}
                  onChange={(event) =>
                    updateForm({ monitorCertificate: event.currentTarget.checked })
                  }
                />
                <span class="text-sm text-base-content">Monitor TLS certificate validity</span>
              </label>
            </div>
            <label class={formField}>
              <span class={formLabel}>Expiry warning (days)</span>
              <input
                class={formControl}
                aria-label="Expiry warning (days)"
                inputMode="numeric"
                value={form().certificateExpiryWarningDays}
                disabled={!form().monitorCertificate}
                onInput={(event) =>
                  updateForm({ certificateExpiryWarningDays: event.currentTarget.value })
                }
                placeholder="30"
              />
              <span class={formHelpText}>
                Raise an alert when the certificate enters this expiry window.
              </span>
            </label>
            <label class={formField}>
              <span class={formLabel}>Pinned certificate fingerprint (optional)</span>
              <input
                class={formControl}
                aria-label="Pinned certificate fingerprint (optional)"
                value={form().httpTLSFingerprint}
                onInput={(event) => updateForm({ httpTLSFingerprint: event.currentTarget.value })}
                placeholder="SHA-256"
              />
              <span class={formHelpText}>
                Credentials, header values and a request body are only sent to a server whose
                certificate is trusted by the checking host, or matches this fingerprint.
              </span>
            </label>
            <div class="flex items-center rounded-md border border-border bg-surface-alt px-4 py-3">
              <label class="flex items-center gap-3">
                <input
                  type="checkbox"
                  class={formCheckbox}
                  checked={form().httpInsecureSkipVerify}
                  onChange={(event) =>
                    updateForm({ httpInsecureSkipVerify: event.currentTarget.checked })
                  }
                />
                <span class="text-sm text-base-content">Allow an unverified certificate</span>
              </label>
            </div>
          </Show>
          <Show when={form().protocol === 'udp'}>
            <FormSelect
              label="UDP result policy"
              value={form().udpMode}
              onChange={(event) =>
                updateForm({ udpMode: event.currentTarget.value as AvailabilityUDPMode })
              }
              help="Many UDP services stay silent. “Accept open or filtered” shows no reply as unclear instead of down. A reply that the port is closed still fails the check."
            >
              <option value="response_required">Require a response</option>
              <option value="open_or_filtered">Accept open or filtered</option>
            </FormSelect>
            <label class={formField}>
              <span class={formLabel}>Request payload</span>
              <input
                class={formControl}
                value={form().udpRequest}
                onInput={(event) => updateForm({ udpRequest: event.currentTarget.value })}
                placeholder={form().udpMode === 'response_required' ? 'PING' : 'Optional'}
              />
              <span class={formHelpText}>
                Sent exactly as typed, up to 512 bytes. Hex and escape codes are not converted.
              </span>
            </label>
            <label class={`${formField} sm:col-span-2`}>
              <span class={formLabel}>Expected response (optional)</span>
              <input
                class={formControl}
                value={form().udpExpectedResponse}
                onInput={(event) => updateForm({ udpExpectedResponse: event.currentTarget.value })}
                placeholder="PONG"
              />
              <span class={formHelpText}>
                The reply must match exactly. Leave empty to accept any reply.
              </span>
            </label>
          </Show>
          <Show when={!isPushProtocol()}>
            <label class={formField}>
              <span class={formLabel}>Poll interval (seconds)</span>
              <input
                class={formControl}
                inputMode="numeric"
                value={form().pollIntervalSeconds}
                onInput={(event) => updateForm({ pollIntervalSeconds: event.currentTarget.value })}
                placeholder="60"
              />
            </label>
            <label class={formField}>
              <span class={formLabel}>Timeout (milliseconds)</span>
              <input
                class={formControl}
                inputMode="numeric"
                value={form().timeoutMillis}
                onInput={(event) => updateForm({ timeoutMillis: event.currentTarget.value })}
                placeholder="2000"
              />
            </label>
          </Show>
          <label class={formField}>
            <span class={formLabel}>Failure threshold</span>
            <input
              class={formControl}
              inputMode="numeric"
              value={form().failureThreshold}
              onInput={(event) => updateForm({ failureThreshold: event.currentTarget.value })}
              placeholder="2"
            />
            <span class={formHelpText}>
              Consecutive failures before the target is treated as down.
            </span>
          </label>
          <div class="flex items-center rounded-md border border-border bg-surface-alt px-4 py-3">
            <label class="flex items-center gap-3">
              <input
                type="checkbox"
                class={formCheckbox}
                checked={form().enabled}
                onChange={(event) => updateForm({ enabled: event.currentTarget.checked })}
              />
              <span class="text-sm text-base-content">Enable this availability target</span>
            </label>
          </div>
        </div>

        <div ref={feedbackElement} class="scroll-mb-4 space-y-2">
          <Show when={testResult()}>
            {(result) => (
              <CalloutCard
                role={result().success ? 'status' : 'alert'}
                class="[overflow-wrap:anywhere]"
                tone={
                  result().outcome === 'indeterminate'
                    ? 'warning'
                    : result().success
                      ? 'success'
                      : 'danger'
                }
                scale="compact"
                padding="sm"
                description={getAvailabilityTestDescription(result(), form().protocol)}
              />
            )}
          </Show>

          <Show when={error()}>
            {(message) => (
              <CalloutCard
                role="alert"
                tone="danger"
                scale="compact"
                padding="sm"
                description={message()}
              />
            )}
          </Show>

          <Show when={props.deleteError}>
            {(message) => (
              <CalloutCard
                role="alert"
                tone="danger"
                scale="compact"
                padding="sm"
                description={message()}
              />
            )}
          </Show>

          <Show when={props.deleteConfirming}>
            <div
              role="alert"
              class="rounded-md border border-border bg-surface-alt px-4 py-3 text-xs text-muted"
            >
              Click remove again to confirm. Historical resource data and alerts remain available.
            </div>
          </Show>
        </div>
      </div>

      <div
        data-availability-modal-footer
        class="shrink-0 border-t border-border bg-surface px-4 py-3 shadow-[0_-8px_16px_rgba(15,23,42,0.04)]"
      >
        {/* Phones pair the secondary actions so the footer leaves room for the form. */}
        <div class="flex flex-wrap gap-2 max-sm:[&_button]:flex-1 max-sm:[&_button]:basis-[calc(50%-0.25rem)] sm:items-center sm:justify-between">
          <div class="contents gap-2 sm:flex">
            <Button
              variant="outline"
              size="settingsAction"
              onClick={() => (createdPushTargetId() ? props.onSaved() : props.onCancel())}
              disabled={isBusy()}
            >
              {createdPushTargetId() ? 'Close' : 'Cancel'}
            </Button>
            <Show when={!isPushProtocol()}>
              <Button
                variant="outline"
                size="settingsAction"
                onClick={handleTest}
                disabled={isBusy()}
              >
                {testing() ? 'Testing…' : 'Test probe'}
              </Button>
            </Show>
          </div>
          <div class="contents gap-2 sm:flex sm:justify-end">
            <Show when={isEditing() && props.onToggleEnabled}>
              <Button
                variant="outline"
                size="settingsAction"
                onClick={props.onToggleEnabled}
                disabled={isBusy() || props.togglePending}
              >
                {props.togglePending
                  ? props.connectionEnabled
                    ? 'Pausing…'
                    : 'Resuming…'
                  : props.connectionEnabled
                    ? 'Pause target'
                    : 'Resume target'}
              </Button>
            </Show>
            <Show when={isEditing() && props.onDelete}>
              <Button
                variant={props.deleteConfirming ? 'danger' : 'dangerOutline'}
                size="settingsAction"
                onClick={props.onDelete}
                disabled={isBusy()}
              >
                {props.deletePending
                  ? 'Removing…'
                  : props.deleteConfirming
                    ? 'Click again to confirm'
                    : 'Remove target'}
              </Button>
            </Show>
            <Show
              when={createdPushTargetId()}
              fallback={
                <Button
                  variant="primary"
                  size="settingsAction"
                  onClick={handleSave}
                  disabled={isBusy()}
                >
                  {saving() ? 'Saving…' : isEditing() ? 'Save target' : addButtonLabel()}
                </Button>
              }
            >
              <Button
                variant="outline"
                size="settingsAction"
                onClick={handleSave}
                disabled={isBusy()}
              >
                {saving() ? 'Saving…' : 'Save changes'}
              </Button>
              <Button
                ref={doneButton}
                variant="primary"
                size="settingsAction"
                onClick={props.onSaved}
                disabled={isBusy()}
              >
                Done
              </Button>
            </Show>
          </div>
        </div>
      </div>
    </div>
  );
};
