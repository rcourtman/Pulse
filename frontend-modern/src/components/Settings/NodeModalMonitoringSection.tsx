import { Component, createMemo, createUniqueId, Show } from 'solid-js';
import type { NodeModalProps } from '@/components/Settings/nodeModalModel';
import type { NodeModalState } from '@/components/Settings/useNodeModalState';
import { FormSelect } from '@/components/shared/FormSelect';
import { FormTextarea } from '@/components/shared/FormTextarea';
import { SectionHeader } from '@/components/shared/SectionHeader';
import {
  controlClass,
  formCheckbox,
  formField,
  formHelpText,
  labelClass,
} from '@/components/shared/Form';
import { TogglePrimitive } from '@/components/shared/Toggle';
import { InlineNotice } from '@/components/shared/InlineNotice';
import {
  getNodeMonitoringCoverageCopy,
  getTemperatureMonitoringLockedCopy,
  isPVENodeAllowedByFilter,
  parsePVENodeFilterList,
} from '@/utils/nodeModalPresentation';

interface NodeModalMonitoringSectionProps {
  modalProps: NodeModalProps;
  state: NodeModalState;
}

export const NodeModalMonitoringSection: Component<NodeModalMonitoringSectionProps> = (props) => {
  const { modalProps, state } = props;
  const descriptionId = createUniqueId();
  // The agent registers with default coverage, so its scope is edited later.
  const agentSetup = () => state.guidedSetupMode() === 'agent';
  const customDiskInterval = createMemo(() => {
    const minutes = state.formData().physicalDiskPollingMinutes;
    return minutes > 0 && ![5, 15, 30, 60, 180, 360, 720, 1440].includes(minutes)
      ? minutes
      : undefined;
  });
  // The setup token does not carry these choices, so offer them once saving applies them.
  const savedChoicesAvailable = () => state.guidedSetupMode() === null;
  const physicalDiskHelp = () => {
    if (!savedChoicesAvailable()) {
      return 'This will spin up idle HDDs. Leave disabled if you rely on drive standby.';
    }
    return state.formData().monitorPhysicalDisks && state.formData().physicalDiskAgentOnly
      ? 'Read from the Pulse Agent on each node, which skips drives in standby.'
      : 'Proxmox disk scans spin up idle HDDs. To keep drives in standby, read disks only from Pulse Agent.';
  };
  const parsedIncludeNodes = createMemo(() =>
    parsePVENodeFilterList(state.formData().includeNodes),
  );
  const parsedExcludeNodes = createMemo(() =>
    parsePVENodeFilterList(state.formData().excludeNodes),
  );
  const overlappingNodeFilters = createMemo(() => {
    const excluded = new Set(parsedExcludeNodes().map((name) => name.toLowerCase()));
    return parsedIncludeNodes().filter((name) => excluded.has(name.toLowerCase()));
  });
  const pveClusterMembers = createMemo(() => {
    const node = modalProps.editingNode;
    if (!node || node.type !== 'pve' || !('clusterEndpoints' in node)) return [];
    return (node.clusterEndpoints ?? []).map((endpoint) => endpoint.nodeName).filter(Boolean);
  });
  const filteredClusterSummary = createMemo(() => {
    const includeNodes = parsedIncludeNodes();
    const excludeNodes = parsedExcludeNodes();
    if (includeNodes.length === 0 && excludeNodes.length === 0) return null;
    const members = pveClusterMembers();
    if (members.length === 0) return null;
    const monitored: string[] = [];
    const skipped: string[] = [];
    for (const memberName of members) {
      if (isPVENodeAllowedByFilter(memberName, includeNodes, excludeNodes)) {
        monitored.push(memberName);
      } else {
        skipped.push(memberName);
      }
    }
    return { total: members.length, monitored, skipped };
  });
  const tlsPolicy = createMemo(() => {
    // Match the TLS client's precedence, not the checkbox alone. This is a
    // description of form inputs, never evidence that a peer was verified.
    if (state.formData().host.trim().toLowerCase().startsWith('http://')) {
      return {
        title: 'TLS is not used for HTTP',
        description:
          'This HTTP URL does not use TLS: neither the checkbox nor a fingerprint authenticates the server or protects credentials in transit. Do not switch to HTTP to bypass a certificate error.',
        tone: 'danger' as const,
      };
    }
    if (state.formData().fingerprint !== '') {
      return {
        title: 'Certificate fingerprint required',
        description:
          'The fingerprint takes precedence over the checkbox. This endpoint must present the matching certificate, even if its certificate chain is trusted or verification is unchecked.',
        tone: 'info' as const,
      };
    }
    if (state.formData().verifySSL) {
      return {
        title: 'Trusted certificate chain required',
        description:
          'With no fingerprint set, this endpoint must present a valid, hostname-matching certificate with a chain trusted by the Pulse runtime.',
        tone: 'info' as const,
      };
    }
    return {
      title: 'Certificate identity not verified',
      description:
        'With no fingerprint and verification unchecked, these settings do not authenticate the server. Encryption alone does not protect credentials from an impersonated endpoint.',
      tone: 'danger' as const,
    };
  });

  return (
    <>
      <Show when={!state.guidedSetupMode()}>
        <section aria-label="TLS trust">
          <SectionHeader
            title="SSL settings"
            size="sm"
            class="mb-4"
            titleClass="text-base-content"
          />
          <div class="space-y-3">
            <label class="flex min-h-11 items-center gap-2 text-sm text-base-content">
              <input
                type="checkbox"
                checked={state.formData().verifySSL}
                onChange={(event) => state.updateField('verifySSL', event.currentTarget.checked)}
                aria-describedby={`${descriptionId}-tls-policy`}
                class={formCheckbox}
              />
              Verify SSL certificate
            </label>

            <div class={formField}>
              <label for={`${descriptionId}-ssl-fingerprint`} class={labelClass()}>
                SSL Fingerprint (optional)
              </label>
              <input
                id={`${descriptionId}-ssl-fingerprint`}
                type="text"
                value={state.formData().fingerprint}
                onInput={(event) => state.updateField('fingerprint', event.currentTarget.value)}
                aria-describedby={`${descriptionId}-fingerprint-help ${descriptionId}-tls-policy`}
                placeholder="AA:BB:CC:DD:EE:FF:..."
                class={controlClass('font-mono')}
              />
              <p id={`${descriptionId}-fingerprint-help`} class={formHelpText}>
                Pins the SHA-256 fingerprint of this endpoint's certificate instead of checking its
                certificate chain. Certificate renewal can change the fingerprint, including with
                ACME or Let's Encrypt. Independently verify the replacement through an
                already-trusted administration channel before updating a pin. Do not disable
                verification or clear a pin to bypass an error.
              </p>
            </div>
            <InlineNotice
              tone={tlsPolicy().tone}
              role="status"
              aria-label="Form TLS policy"
              aria-live="polite"
              aria-atomic="true"
            >
              <p class="font-medium">{tlsPolicy().title}</p>
              <p id={`${descriptionId}-tls-policy`}>{tlsPolicy().description}</p>
            </InlineNotice>
            <p class={formHelpText}>
              Form settings only, not a connection-test result.
              <Show when={modalProps.nodeType === 'pve'}>
                {' '}
                This fingerprint applies only to the primary endpoint. Other members retain their
                own trust settings in Cluster members.
              </Show>
            </p>
          </div>
        </section>
      </Show>

      {/* PVE and PBS describe coverage next to their collector controls below. */}
      <Show when={modalProps.nodeType === 'pmg'}>
        <div>
          <SectionHeader
            title="Monitoring coverage"
            size="sm"
            class="mb-2"
            titleClass="text-base-content"
          />
          <p class="text-sm text-muted">{getNodeMonitoringCoverageCopy(modalProps.nodeType)}</p>
        </div>
      </Show>

      <Show when={modalProps.nodeType === 'pve' && !agentSetup()}>
        <section aria-label="Collection scope" class="space-y-2">
          <SectionHeader
            title="Collection scope"
            size="sm"
            class="mb-1"
            titleClass="text-base-content"
          />
          <p class="text-sm text-muted">
            Guest details depend on guest-agent availability and permissions. Some readings can be
            unavailable or temporarily deferred. Skip unused collectors to reduce API load and
            noise.
          </p>
          <InlineNotice tone="warning" role="note" aria-label="Guest-agent backup precaution">
            <span id={`${descriptionId}-backup-precaution`}>
              Guest-agent reads share the channel used by freeze-enabled backups. If a guest becomes
              unresponsive around a backup, stop Pulse monitoring and leave it stopped until
              independent checks confirm thaw and writes to every filesystem covered by the backup.
              Do not run live diagnostics or restart the guest agent during the incident. An OK
              backup or a running VM does not prove recovery.
            </span>
          </InlineNotice>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              aria-labelledby={`${descriptionId}-vms-label`}
              aria-describedby={`${descriptionId}-vms-help ${descriptionId}-backup-precaution`}
              checked={state.formData().monitorVMs}
              onChange={(event) => state.updateField('monitorVMs', event.currentTarget.checked)}
              class={formCheckbox + ' mt-0.5 shrink-0'}
            />
            <div>
              <div id={`${descriptionId}-vms-label`}>Virtual machines</div>
              <p id={`${descriptionId}-vms-help`} class="text-xs text-muted mt-1">
                VM state and resource usage. Guest memory and filesystem details depend on available
                guest-agent readings.
              </p>
            </div>
          </label>

          <Show when={savedChoicesAvailable()}>
            <label class="flex items-start gap-2 text-sm text-base-content">
              <input
                type="checkbox"
                aria-labelledby={`${descriptionId}-guest-agent-label`}
                aria-describedby={`${descriptionId}-guest-agent-help`}
                checked={state.formData().disableGuestAgentReads}
                onChange={(event) =>
                  state.updateField('disableGuestAgentReads', event.currentTarget.checked)
                }
                class={formCheckbox + ' mt-0.5 shrink-0'}
              />
              <div>
                <div id={`${descriptionId}-guest-agent-label`}>Turn off guest agent readings</div>
                <p id={`${descriptionId}-guest-agent-help`} class="text-xs text-muted mt-1">
                  Stops QEMU guest agent requests from monitoring and Diagnostics for every VM on
                  this connection after reload. Work in progress can finish. Without a Pulse Agent,
                  disk usage, IP addresses and OS details may be unavailable and memory may include
                  cache.
                </p>
              </div>
            </label>
          </Show>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              aria-labelledby={`${descriptionId}-containers-label`}
              aria-describedby={`${descriptionId}-containers-help`}
              checked={state.formData().monitorContainers}
              onChange={(event) =>
                state.updateField('monitorContainers', event.currentTarget.checked)
              }
              class={formCheckbox + ' mt-0.5 shrink-0'}
            />
            <div>
              <div id={`${descriptionId}-containers-label`} class="inline mr-2">
                Containers
              </div>
              <p id={`${descriptionId}-containers-help`} class="inline text-xs text-muted">
                LXC container state and resource usage.
              </p>
            </div>
          </label>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              aria-labelledby={`${descriptionId}-storage-label`}
              aria-describedby={`${descriptionId}-storage-help`}
              checked={state.formData().monitorStorage}
              onChange={(event) => state.updateField('monitorStorage', event.currentTarget.checked)}
              class={formCheckbox + ' mt-0.5 shrink-0'}
            />
            <div>
              <div id={`${descriptionId}-storage-label`} class="inline mr-2">
                Storage
              </div>
              <p id={`${descriptionId}-storage-help`} class="inline text-xs text-muted">
                Per-storage capacity, status, and content type breakdown.
              </p>
            </div>
          </label>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              aria-labelledby={`${descriptionId}-backups-label`}
              aria-describedby={`${descriptionId}-backups-help`}
              checked={state.formData().monitorBackups}
              onChange={(event) => state.updateField('monitorBackups', event.currentTarget.checked)}
              class={formCheckbox + ' mt-0.5 shrink-0'}
            />
            <div>
              <div id={`${descriptionId}-backups-label`} class="inline mr-2">
                Backups
              </div>
              <p id={`${descriptionId}-backups-help`} class="inline text-xs text-muted">
                vzdump schedules and recent backup activity.
              </p>
            </div>
          </label>

          <div class="space-y-3 border-t border-border pt-3">
            <FormTextarea
              label="Included cluster nodes (optional)"
              value={state.formData().includeNodes}
              onInput={(event) => state.updateField('includeNodes', event.currentTarget.value)}
              placeholder="pve1, pve2"
              rows={2}
              spellcheck={false}
              textareaBaseClass={controlClass('resize-y font-mono')}
              help="Poll only these Proxmox nodes. Leave blank for all nodes except those excluded below. Separate exact node names with commas or line breaks. Matching ignores case."
            />

            <FormTextarea
              label="Excluded cluster nodes (optional)"
              value={state.formData().excludeNodes}
              onInput={(event) => state.updateField('excludeNodes', event.currentTarget.value)}
              placeholder="pve3, pve4"
              rows={2}
              spellcheck={false}
              textareaBaseClass={controlClass('resize-y font-mono')}
              help="Skip nodes such as those your API token cannot access. Separate exact node names with commas or line breaks. Exclusions take precedence over included nodes."
            />

            <Show when={overlappingNodeFilters().length > 0}>
              <InlineNotice
                tone="info"
                role="status"
                aria-label="Node filter precedence"
                aria-live="polite"
                aria-atomic="true"
              >
                Excluded nodes take precedence: {overlappingNodeFilters().join(', ')} will be
                skipped even though listed in Included cluster nodes.
              </InlineNotice>
            </Show>

            <Show when={filteredClusterSummary()}>
              {(summary) => (
                <Show
                  when={summary().monitored.length > 0}
                  fallback={
                    <InlineNotice
                      tone="warning"
                      role="status"
                      aria-label="Cluster node filter match warning"
                      aria-live="polite"
                      aria-atomic="true"
                    >
                      No discovered cluster members ({pveClusterMembers().join(', ')}) match this
                      filter. Check exact Proxmox node names before saving.
                    </InlineNotice>
                  }
                >
                  <p class={formHelpText} role="status" aria-live="polite">
                    {summary().skipped.length > 0
                      ? `Monitoring ${summary().monitored.length} of ${summary().total} discovered cluster members: ${summary().monitored.join(', ')} (skipping ${summary().skipped.join(', ')}).`
                      : `All ${summary().total} discovered cluster members match this filter.`}
                  </p>
                </Show>
              )}
            </Show>
          </div>
        </section>
      </Show>

      <Show
        when={
          modalProps.nodeType === 'pve' &&
          (!agentSetup() || state.showTemperatureMonitoringSection())
        }
      >
        <div class="space-y-4">
          <SectionHeader
            title="Advanced monitoring"
            size="sm"
            class="mb-3"
            titleClass="text-base-content"
          />
          <Show when={!agentSetup()}>
            <div class="rounded-md border border-border bg-surface p-3 text-sm shadow-xs">
              <div class="flex items-start justify-between gap-3">
                <div>
                  <p class="font-medium text-base-content">Monitor physical disk health (SMART)</p>
                  <p id={`${descriptionId}-physical-disks-help`} class="mt-1 text-xs text-muted">
                    {physicalDiskHelp()}
                  </p>
                </div>
                <TogglePrimitive
                  ariaDescribedBy={`${descriptionId}-physical-disks-help`}
                  checked={state.formData().monitorPhysicalDisks}
                  onChange={(event) =>
                    state.updateField('monitorPhysicalDisks', event.currentTarget.checked)
                  }
                  ariaLabel={
                    state.formData().monitorPhysicalDisks
                      ? 'Disable physical disk monitoring'
                      : 'Enable physical disk monitoring'
                  }
                />
              </div>
              <Show when={state.formData().monitorPhysicalDisks}>
                <div class="mt-3 flex items-center gap-2 border-t border-border pt-3">
                  <span class="text-xs text-muted">Poll every</span>
                  <FormSelect
                    label="Physical disk health polling interval"
                    labelClass="sr-only"
                    fieldBaseClass="contents"
                    selectBaseClass="rounded-sm border bg-surface px-2 py-1 text-xs text-base-content"
                    aria-describedby={`${descriptionId}-physical-disks-help`}
                    value={
                      state.formData().physicalDiskPollingMinutes > 0
                        ? state.formData().physicalDiskPollingMinutes
                        : 5
                    }
                    onChange={(event) =>
                      state.updateField(
                        'physicalDiskPollingMinutes',
                        parseInt(event.currentTarget.value, 10),
                      )
                    }
                  >
                    <option value={5}>5 minutes</option>
                    <option value={15}>15 minutes</option>
                    <option value={30}>30 minutes</option>
                    <option value={60}>1 hour</option>
                    <option value={180}>3 hours</option>
                    <option value={360}>6 hours</option>
                    <option value={720}>12 hours</option>
                    <option value={1440}>24 hours</option>
                    <Show when={customDiskInterval()}>
                      {(minutes) => <option value={minutes()}>{minutes()} minutes (saved)</option>}
                    </Show>
                  </FormSelect>
                </div>
                <Show when={savedChoicesAvailable()}>
                  <label class="mt-3 flex items-start gap-2 text-sm text-base-content">
                    <input
                      type="checkbox"
                      aria-labelledby={`${descriptionId}-agent-disks-label`}
                      aria-describedby={`${descriptionId}-agent-disks-help`}
                      checked={state.formData().physicalDiskAgentOnly}
                      onChange={(event) =>
                        state.updateField('physicalDiskAgentOnly', event.currentTarget.checked)
                      }
                      class={formCheckbox + ' mt-0.5'}
                    />
                    <div>
                      <div id={`${descriptionId}-agent-disks-label`}>
                        Read disks only from Pulse Agent
                      </div>
                      <p id={`${descriptionId}-agent-disks-help`} class="mt-1 text-xs text-muted">
                        Pulse stops asking Proxmox for each node's disk list. Nodes without a Pulse
                        Agent show no physical disks.
                      </p>
                    </div>
                  </label>
                </Show>
              </Show>
            </div>
          </Show>

          <Show when={state.showTemperatureMonitoringSection()}>
            <div class="rounded-md border border-border bg-surface p-3 text-sm shadow-xs">
              <div class="flex items-start justify-between gap-3">
                <div>
                  <p class="font-medium text-base-content">Temperature monitoring</p>
                  <p class="mt-1 text-xs text-muted">
                    Uses Pulse Agent or configured host sensors to read CPU and NVMe temperatures
                    for this node. Changes apply immediately for this node.
                  </p>
                </div>
                <TogglePrimitive
                  checked={state.temperatureMonitoringEnabledValue()}
                  onChange={(event) => {
                    modalProps.onToggleTemperatureMonitoring?.(event.currentTarget.checked);
                  }}
                  disabled={
                    modalProps.savingTemperatureSetting || modalProps.temperatureMonitoringLocked
                  }
                  ariaLabel={
                    state.temperatureMonitoringEnabledValue()
                      ? 'Disable temperature monitoring'
                      : 'Enable temperature monitoring'
                  }
                />
              </div>
              <Show when={!state.temperatureMonitoringEnabledValue()}>
                <p class="mt-3 rounded-sm border border-blue-200 bg-blue-50 p-2 text-xs text-blue-700 dark:border-blue-700 dark:bg-blue-900/25 dark:text-blue-200">
                  Pulse will skip host temperature polling for this node. Existing monitoring
                  readings will stop refreshing.
                </p>
              </Show>
              <Show when={modalProps.temperatureMonitoringLocked}>
                <p class="mt-3 rounded-sm border border-amber-200 bg-amber-50 p-2 text-xs text-amber-800 dark:border-amber-700 dark:bg-amber-900/25 dark:text-amber-200">
                  {getTemperatureMonitoringLockedCopy()}
                </p>
              </Show>
            </div>
          </Show>
        </div>
      </Show>

      <Show when={modalProps.nodeType === 'pbs' && !agentSetup()}>
        <section aria-label="Collection scope" class="space-y-2 sm:space-y-3">
          <SectionHeader
            title="Collection scope"
            size="sm"
            class="mb-1"
            titleClass="text-base-content"
          />
          <p class="text-sm text-muted">{getNodeMonitoringCoverageCopy('pbs')}</p>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              checked={state.formData().monitorSyncJobs}
              onChange={(event) =>
                state.updateField('monitorSyncJobs', event.currentTarget.checked)
              }
              class={formCheckbox + ' mt-0.5'}
            />
            <div>
              <div>Sync jobs</div>
              <p class="mt-0.5 text-xs text-muted">Remote sync schedules and run status.</p>
            </div>
          </label>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              checked={state.formData().monitorVerifyJobs}
              onChange={(event) =>
                state.updateField('monitorVerifyJobs', event.currentTarget.checked)
              }
              class={formCheckbox + ' mt-0.5'}
            />
            <div>
              <div>Verify jobs</div>
              <p class="mt-0.5 text-xs text-muted">Verification schedules and results.</p>
            </div>
          </label>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              checked={state.formData().monitorPruneJobs}
              onChange={(event) =>
                state.updateField('monitorPruneJobs', event.currentTarget.checked)
              }
              class={formCheckbox + ' mt-0.5'}
            />
            <div>
              <div>Prune jobs</div>
              <p class="mt-0.5 text-xs text-muted">Retention runs and removed snapshots.</p>
            </div>
          </label>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              checked={state.formData().monitorGarbageJobs}
              onChange={(event) =>
                state.updateField('monitorGarbageJobs', event.currentTarget.checked)
              }
              class={formCheckbox + ' mt-0.5'}
            />
            <div>
              <div>Garbage collection</div>
              <p class="mt-0.5 text-xs text-muted">Runs that reclaim orphaned chunks.</p>
            </div>
          </label>

          <div class="space-y-2 border-t border-border pt-2 sm:space-y-3 sm:pt-3">
            <label class="flex items-start gap-2 text-sm text-base-content">
              <input
                type="checkbox"
                checked={state.formData().monitorDatastores}
                onChange={(event) =>
                  state.updateField('monitorDatastores', event.currentTarget.checked)
                }
                aria-describedby={
                  state.formData().monitorDatastores
                    ? undefined
                    : `${descriptionId}-pbs-exclusions-off`
                }
                class={formCheckbox + ' mt-0.5'}
              />
              <div>
                <div>Datastores</div>
                <p class="text-xs text-muted mt-1">Capacity, usage, and deduplication.</p>
              </div>
            </label>

            <label class="flex items-start gap-2 text-sm text-base-content">
              <input
                type="checkbox"
                aria-labelledby={`${descriptionId}-pbs-backups-label`}
                aria-describedby={`${descriptionId}-pbs-backups-help`}
                checked={state.formData().monitorBackups}
                onChange={(event) =>
                  state.updateField('monitorBackups', event.currentTarget.checked)
                }
                class={formCheckbox + ' mt-0.5 shrink-0'}
              />
              <div>
                <div id={`${descriptionId}-pbs-backups-label`}>Backup snapshots</div>
                <p id={`${descriptionId}-pbs-backups-help`} class="text-xs text-muted mt-1">
                  Backup groups and snapshots in each monitored datastore. Collected only while
                  Datastores is on.
                </p>
              </div>
            </label>

            <label class="flex items-start gap-2 text-sm text-base-content">
              <input
                type="checkbox"
                aria-labelledby={`${descriptionId}-pbs-verification-expected-label`}
                aria-describedby={`${descriptionId}-pbs-verification-expected-help`}
                checked={state.formData().verificationExpected}
                onChange={(event) =>
                  state.updateField('verificationExpected', event.currentTarget.checked)
                }
                class={formCheckbox + ' mt-0.5 shrink-0'}
              />
              <div>
                <div id={`${descriptionId}-pbs-verification-expected-label`}>
                  Expect backup verification
                </div>
                <p
                  id={`${descriptionId}-pbs-verification-expected-help`}
                  class="text-xs text-muted mt-1"
                >
                  Flag unverified backups in Recovery Coverage when no verification has run within
                  the verification window. Turn off if you skip PBS verify jobs (for example, on
                  S3-backed datastores).
                </p>
              </div>
            </label>

            <Show
              when={state.formData().monitorDatastores}
              fallback={
                <p id={`${descriptionId}-pbs-exclusions-off`} class={formHelpText}>
                  Saving with Datastores off keeps your exclusion list.
                </p>
              }
            >
              <div class={formField}>
                <label for={`${descriptionId}-pbs-exclusions`} class={labelClass()}>
                  Excluded datastores (optional)
                </label>
                <input
                  id={`${descriptionId}-pbs-exclusions`}
                  type="text"
                  value={state.formData().excludeDatastores}
                  onInput={(event) =>
                    state.updateField('excludeDatastores', event.currentTarget.value)
                  }
                  aria-describedby={`${descriptionId}-pbs-exclusions-help`}
                  placeholder="exthdd1500gb, removable-*"
                  class={controlClass('font-mono')}
                />
                <p id={`${descriptionId}-pbs-exclusions-help`} class={formHelpText}>
                  Matching stores and their snapshots are not monitored, even when mounted. Separate
                  names or patterns with commas: <code>name*</code>, <code>*name</code>,{' '}
                  <code>*name*</code>. Matches ignore case.
                </p>
              </div>
            </Show>
          </div>
        </section>
      </Show>

      <Show when={modalProps.nodeType === 'pmg'}>
        <div class="space-y-3">
          <SectionHeader
            title="Collection scope"
            size="sm"
            class="mb-1"
            titleClass="text-base-content"
          />
          <p class="text-xs text-muted">
            Control which PMG data sets Pulse ingests. Disable individual collectors if you want to
            limit API usage.
          </p>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              checked={state.formData().monitorMailStats}
              onChange={(event) =>
                state.updateField('monitorMailStats', event.currentTarget.checked)
              }
              class={formCheckbox + ' mt-0.5'}
            />
            <div>
              <div>Mail statistics &amp; trends</div>
              <p class="text-xs text-muted mt-1">
                Total mail volume, inbound/outbound breakdown, spam and virus counts.
              </p>
            </div>
          </label>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              checked={state.formData().monitorQueues}
              onChange={(event) => state.updateField('monitorQueues', event.currentTarget.checked)}
              class={formCheckbox + ' mt-0.5'}
            />
            <div>
              <div>Queue health insights</div>
              <p class="text-xs text-muted mt-1">
                Track Postfix queue depth and rejection trends to spot delivery bottlenecks.
              </p>
            </div>
          </label>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              checked={state.formData().monitorQuarantine}
              onChange={(event) =>
                state.updateField('monitorQuarantine', event.currentTarget.checked)
              }
              class={formCheckbox + ' mt-0.5'}
            />
            <div>
              <div>Quarantine totals</div>
              <p class="text-xs text-muted mt-1">
                Mirror PMG quarantine sizes for spam, virus, and attachment buckets.
              </p>
            </div>
          </label>

          <label class="flex items-start gap-2 text-sm text-base-content">
            <input
              type="checkbox"
              checked={state.formData().monitorDomainStats}
              onChange={(event) =>
                state.updateField('monitorDomainStats', event.currentTarget.checked)
              }
              class={formCheckbox + ' mt-0.5'}
            />
            <div>
              <div>Domain-level statistics</div>
              <p class="text-xs text-muted mt-1">
                Gather per-domain metrics for deeper mail routing analysis.
              </p>
            </div>
          </label>
        </div>
      </Show>
    </>
  );
};
