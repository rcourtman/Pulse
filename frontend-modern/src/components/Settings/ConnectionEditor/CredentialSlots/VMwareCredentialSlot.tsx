import { Component, Show, createEffect, on, onMount } from 'solid-js';
import ShieldAlert from 'lucide-solid/icons/shield-alert';
import { Button } from '@/components/shared/Button';
import { CalloutCard } from '@/components/shared/CalloutCard';
import { InlineNotice } from '@/components/shared/InlineNotice';
import {
  formCheckbox,
  formControl,
  formField,
  formHelpText,
  formLabel,
} from '@/components/shared/Form';
import { TlsVerificationWarningBanner } from '@/components/shared/TlsVerificationWarningBanner';
import { focusFirstEmptyRequired, restoreFocusAfterBusy } from '@/utils/focusIfLost';
import { MonitoredSystemImpactPreview } from '../../MonitoredSystemImpactPreview';
import type { VMwareConnection } from '@/api/vmware';
import type { VMwareSettingsPanelState } from '../../useVMwareSettingsPanelState';

interface VMwareCredentialSlotProps {
  state: VMwareSettingsPanelState;
  editingConnection?: VMwareConnection | null;
  onCancel: () => void;
  onSaved: () => void;
  onToggleEnabled?: () => void;
  togglePending?: boolean;
  connectionEnabled?: boolean;
  onDelete?: () => void;
  deletePending?: boolean;
  deleteConfirming?: boolean;
  deleteError?: string | null;
}

export const VMwareCredentialSlot: Component<VMwareCredentialSlotProps> = (props) => {
  let primed = false;
  let testArea: HTMLDivElement | undefined;

  onMount(() => {
    if (!props.state.dialogOpen()) {
      if (props.editingConnection) {
        props.state.openEditDialog(props.editingConnection);
      } else {
        props.state.openCreateDialog();
      }
    }
    primed = true;
  });

  // Only a save closes the draft while saving, so any other close is a cancel.
  createEffect((wasSaving?: boolean) => {
    const open = props.state.dialogOpen();
    const saving = props.state.saving();
    if (primed && !open && !saving) {
      if (wasSaving) props.onSaved();
      else props.onCancel();
    }
    return saving;
  });

  createEffect(() => {
    if (props.state.connectionTestFeedback()) {
      testArea?.scrollIntoView?.({ block: 'nearest' });
    }
  });

  // Pausing saves at once, outside this draft. Keep the draft's own switch in
  // step, or the next save would undo it.
  createEffect(
    on(
      () => props.connectionEnabled,
      (enabled) => {
        if (enabled !== undefined && enabled !== props.state.form().enabled) {
          props.state.updateForm({ enabled });
        }
      },
      { defer: true },
    ),
  );

  restoreFocusAfterBusy(
    () =>
      props.state.saving() ||
      props.state.testing() ||
      props.state.previewing() ||
      Boolean(props.togglePending) ||
      Boolean(props.deletePending),
  );

  const handleCancel = () => {
    props.state.closeDialog();
    props.onCancel();
  };

  const isEditing = () => Boolean(props.editingConnection);

  let form: HTMLDivElement | undefined;

  return (
    <div ref={form} class="space-y-6">
      <Show when={props.state.featureDisabled()}>
        <CalloutCard
          tone="warning"
          scale="compact"
          padding="sm"
          description={
            props.state.featureDisabledMessage() ||
            'VMware connections are disabled for this Pulse tier.'
          }
        />
      </Show>

      <Show when={!props.state.featureDisabled()}>
        <Show when={props.state.connectionFailure()}>
          {(failure) => (
            <CalloutCard
              data-testid="vmware-connection-test-feedback"
              tone={failure().tone}
              title={failure().title}
              description={
                <>
                  <p>{failure().message}</p>
                  <Show when={failure().guidance}>
                    <p class="mt-2">{failure().guidance}</p>
                  </Show>
                </>
              }
              icon={<ShieldAlert class="h-5 w-5" />}
            />
          )}
        </Show>

        <div class="grid gap-4 sm:grid-cols-2">
          <label class={formField}>
            <span class={formLabel}>Name</span>
            <input
              class={formControl}
              value={props.state.form().name}
              onInput={(event) => props.state.updateForm({ name: event.currentTarget.value })}
              placeholder="lab-vcenter"
            />
          </label>
          <label class={formField}>
            <span class={formLabel}>Host</span>
            <input
              class={formControl}
              aria-required="true"
              value={props.state.form().host}
              onInput={(event) => props.state.updateForm({ host: event.currentTarget.value })}
              placeholder="vcsa.lab.local"
            />
          </label>
          <label class={formField}>
            <span class={formLabel}>Port</span>
            <input
              class={formControl}
              inputMode="numeric"
              value={props.state.form().port}
              onInput={(event) => props.state.updateForm({ port: event.currentTarget.value })}
              placeholder="443"
            />
          </label>
          <label class={formField}>
            <span class={formLabel}>Username</span>
            <input
              class={formControl}
              aria-required="true"
              value={props.state.form().username}
              onInput={(event) => props.state.updateForm({ username: event.currentTarget.value })}
              placeholder="administrator@vsphere.local"
            />
          </label>
          <label class={`${formField} sm:col-span-2`}>
            <span class={formLabel}>Password</span>
            <input
              class={formControl}
              type="password"
              aria-required={props.state.form().hasStoredPassword ? undefined : 'true'}
              value={props.state.form().password}
              onInput={(event) => props.state.updateForm({ password: event.currentTarget.value })}
              placeholder={
                props.state.form().hasStoredPassword
                  ? 'Saved password retained unless replaced'
                  : ''
              }
            />
            <Show when={props.state.form().hasStoredPassword}>
              <span class={formHelpText}>Leave this blank to keep the saved password.</span>
            </Show>
          </label>
        </div>

        <div class="space-y-3 rounded-md border border-border bg-surface-alt px-4 py-3">
          <Show when={props.state.form().insecureSkipVerify}>
            <TlsVerificationWarningBanner
              subject="this vCenter connection"
              remediation="Install a trusted certificate for vCenter before using this in production."
            />
          </Show>
          <label class="flex items-center gap-3">
            <input
              type="checkbox"
              class={formCheckbox}
              checked={props.state.form().insecureSkipVerify}
              onChange={(event) =>
                props.state.updateForm({ insecureSkipVerify: event.currentTarget.checked })
              }
            />
            <span class="text-sm text-base-content">Skip TLS verification</span>
          </label>
          <label class="flex items-center gap-3">
            <input
              type="checkbox"
              class={formCheckbox}
              checked={props.state.form().enabled}
              onChange={(event) => props.state.updateForm({ enabled: event.currentTarget.checked })}
            />
            <span class="text-sm text-base-content">Enable this vCenter connection</span>
          </label>
        </div>

        <div class="space-y-3 rounded-md border border-border bg-surface p-4">
          <div>
            <div class="text-sm font-semibold text-base-content">Collection scope</div>
            <p class="mt-0.5 text-xs text-muted">
              Collection choices apply to monitoring, not the connection test.
            </p>
          </div>
          <div class="grid gap-2 sm:grid-cols-3">
            <label class="flex items-start gap-2 text-sm text-base-content">
              <input
                type="checkbox"
                class={formCheckbox + ' mt-0.5'}
                checked={props.state.form().monitorVms}
                onChange={(event) =>
                  props.state.updateForm({ monitorVms: event.currentTarget.checked })
                }
              />
              <span>
                <span class="font-medium">VMs</span>
                <span class="block text-xs text-muted">Power state, resources, snapshots.</span>
              </span>
            </label>
            <label class="flex items-start gap-2 text-sm text-base-content">
              <input
                type="checkbox"
                class={formCheckbox + ' mt-0.5'}
                checked={props.state.form().monitorHosts}
                onChange={(event) =>
                  props.state.updateForm({ monitorHosts: event.currentTarget.checked })
                }
              />
              <span>
                <span class="font-medium">Hosts</span>
                <span class="block text-xs text-muted">ESXi host health and capacity.</span>
              </span>
            </label>
            <label class="flex items-start gap-2 text-sm text-base-content">
              <input
                type="checkbox"
                class={formCheckbox + ' mt-0.5'}
                checked={props.state.form().monitorDatastores}
                onChange={(event) =>
                  props.state.updateForm({ monitorDatastores: event.currentTarget.checked })
                }
              />
              <span>
                <span class="font-medium">Datastores</span>
                <span class="block text-xs text-muted">Capacity and status per datastore.</span>
              </span>
            </label>
          </div>
        </div>

        <MonitoredSystemImpactPreview
          preview={props.state.monitoredSystemPreview()}
          loading={props.state.previewing()}
          error={props.state.monitoredSystemPreviewError()}
          errorTitle={props.state.monitoredSystemPreviewErrorTitle()}
        />

        <Show when={props.deleteConfirming}>
          <div
            role="alert"
            class="rounded-md border border-border bg-surface-alt px-4 py-3 text-xs text-muted"
          >
            Removing forgets this connection from Pulse. Credentials on the platform itself are
            untouched.
          </div>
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

        <div ref={testArea}>
          <div role="status" aria-atomic="true">
            <Show when={props.state.connectionTestFeedback()}>
              {(feedback) => (
                <InlineNotice class="mb-2 wrap-anywhere" tone={feedback().tone}>
                  <p class="font-semibold">{feedback().title}</p>
                  <div class="space-y-1 text-xs">
                    <p>{feedback().message}</p>
                    <Show when={feedback().guidance}>{(guidance) => <p>{guidance()}</p>}</Show>
                    <p>No settings were saved.</p>
                  </div>
                </InlineNotice>
              )}
            </Show>
          </div>
          <div class="grid grid-cols-2 gap-2 sm:flex sm:justify-end">
            <Show when={isEditing() && props.onToggleEnabled}>
              <Button
                variant="outline"
                size="settingsAction"
                class="max-sm:order-6 max-sm:px-2 max-sm:text-xs"
                onClick={() => props.onToggleEnabled?.()}
                disabled={
                  props.state.saving() ||
                  props.state.testing() ||
                  props.togglePending ||
                  props.deletePending
                }
              >
                {props.togglePending
                  ? props.connectionEnabled
                    ? 'Pausing…'
                    : 'Resuming…'
                  : props.connectionEnabled
                    ? 'Pause connection'
                    : 'Resume connection'}
              </Button>
            </Show>
            <Show when={isEditing() && props.onDelete}>
              <Button
                variant={props.deleteConfirming ? 'danger' : 'dangerOutline'}
                size="settingsAction"
                class="max-sm:order-5 max-sm:px-2 max-sm:text-xs"
                onClick={() => props.onDelete?.()}
                disabled={
                  props.state.saving() ||
                  props.state.testing() ||
                  props.togglePending ||
                  props.deletePending
                }
              >
                {props.deletePending
                  ? 'Deleting…'
                  : props.deleteConfirming
                    ? 'Click again to confirm'
                    : 'Delete connection'}
              </Button>
            </Show>
            <Button
              variant="outline"
              size="settingsAction"
              class="max-sm:order-4 max-sm:col-span-2"
              onClick={handleCancel}
              disabled={
                props.state.saving() ||
                props.state.testing() ||
                props.togglePending ||
                props.deletePending
              }
            >
              Cancel
            </Button>
            <Button
              variant="outline"
              size="settingsAction"
              onClick={() => void props.state.testCurrentForm()}
              aria-disabled={props.state.testing()}
              class="aria-disabled:cursor-not-allowed aria-disabled:opacity-50 max-sm:order-2 max-sm:px-2"
              disabled={props.state.saving() || props.togglePending || props.deletePending}
            >
              {props.state.testing() ? 'Testing…' : 'Test connection'}
            </Button>
            <Button
              variant="outline"
              size="settingsAction"
              class="max-sm:order-3 max-sm:px-2"
              onClick={() => void props.state.previewCurrentForm()}
              disabled={props.state.saving() || props.state.testing() || props.state.previewing()}
              title="Show the resources Pulse would ingest from this connection without saving or starting polling."
            >
              {props.state.previewing() ? 'Previewing…' : 'Preview impact'}
            </Button>
            <Button
              variant="primary"
              size="settingsAction"
              class="max-sm:order-1 max-sm:col-span-2"
              onClick={() => {
                void props.state.saveCurrentForm();
                focusFirstEmptyRequired(form);
              }}
              disabled={
                props.state.saving() ||
                props.state.testing() ||
                props.state.previewing() ||
                props.togglePending ||
                props.deletePending
              }
            >
              {props.state.saving()
                ? isEditing()
                  ? 'Saving…'
                  : 'Adding…'
                : isEditing()
                  ? 'Update connection'
                  : 'Add connection'}
            </Button>
          </div>
        </div>
      </Show>
    </div>
  );
};
