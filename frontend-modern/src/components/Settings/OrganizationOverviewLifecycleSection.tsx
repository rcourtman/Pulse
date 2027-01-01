import { Component, Show, createEffect, createSignal, createUniqueId, on } from 'solid-js';
import { OrgsAPI, type Organization } from '@/api/orgs';
import { Button } from '@/components/shared/Button';
import { Card } from '@/components/shared/Card';
import { Dialog } from '@/components/shared/Dialog';
import { controlClass, formField, formHelpText, labelClass } from '@/components/shared/Form';
import { eventBus } from '@/stores/events';
import { isHostedModeEnabled } from '@/stores/license';
import { notificationStore } from '@/stores/notifications';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionAdministersInstance,
  sessionUsesAPIToken,
} from '@/stores/sessionSettingsCapabilities';
import { logger } from '@/utils/logger';
import {
  ORGANIZATION_ID_INVALID_MESSAGE,
  getOrganizationCreateErrorMessage,
  getOrganizationDeleteErrorMessage,
  isValidOrganizationID,
  suggestOrganizationID,
} from '@/utils/organizationSettingsPresentation';
import { DEFAULT_ORG_SCOPE } from '@/utils/orgScope';
import type { useOrganizationOverviewPanelState } from './useOrganizationOverviewPanelState';

interface OrganizationOverviewLifecycleSectionProps {
  state: ReturnType<typeof useOrganizationOverviewPanelState>;
  currentUser?: string;
}

const organizationName = (org: Organization) => org.displayName || org.id;

const CreateOrganizationDialog: Component<{ selectedOrgID: string; onClose: () => void }> = (
  props,
) => {
  const fieldID = createUniqueId();
  const [name, setName] = createSignal('');
  const [typedID, setTypedID] = createSignal<string>();
  const [error, setError] = createSignal('');
  const [creating, setCreating] = createSignal(false);
  const [created, setCreated] = createSignal<Organization>();
  const id = () => (typedID() ?? suggestOrganizationID(name())).trim();

  const create = async () => {
    if (creating()) return;
    const displayName = name().trim();
    const orgID = id();
    if (!displayName) {
      setError('Enter a name.');
      return;
    }
    if (!isValidOrganizationID(orgID)) {
      setError(ORGANIZATION_ID_INVALID_MESSAGE);
      return;
    }
    setError('');
    setCreating(true);
    try {
      const org = await OrgsAPI.create(
        { id: orgID, displayName },
        {
          expectedOrgID: props.selectedOrgID,
          signal: new AbortController().signal,
          retry: false,
        },
      );
      setCreated(org);
      eventBus.emit('organizations_changed');
    } catch (cause) {
      logger.error('Failed to create organization', cause);
      setError(getOrganizationCreateErrorMessage(cause, orgID));
    } finally {
      setCreating(false);
    }
  };

  const close = () => {
    if (!creating()) props.onClose();
  };

  return (
    <Dialog isOpen={true} ariaLabel="Create organization" onClose={close} panelClass="max-w-lg">
      <Card padding="lg" class="min-h-0 overflow-y-auto">
        <Show
          when={created()}
          fallback={
            <form
              class="space-y-4"
              onSubmit={(event) => {
                event.preventDefault();
                void create();
              }}
            >
              <h3 class="text-lg font-semibold text-base-content">Create organization</h3>
              <p class="text-sm text-muted">
                It starts empty, with its own systems, alerts, settings and members. You will be its
                owner.
              </p>
              <div class={formField}>
                <label class={labelClass()} for={`${fieldID}-name`}>
                  Name
                </label>
                <input
                  id={`${fieldID}-name`}
                  type="text"
                  autocomplete="off"
                  class={controlClass()}
                  value={name()}
                  disabled={creating()}
                  onInput={(event) => setName(event.currentTarget.value)}
                />
              </div>
              <div class={formField}>
                <label class={labelClass()} for={`${fieldID}-id`}>
                  ID
                </label>
                <input
                  id={`${fieldID}-id`}
                  type="text"
                  autocomplete="off"
                  autocapitalize="none"
                  spellcheck={false}
                  aria-describedby={`${fieldID}-id-help`}
                  class={controlClass('font-mono')}
                  value={typedID() ?? suggestOrganizationID(name())}
                  disabled={creating()}
                  onInput={(event) => setTypedID(event.currentTarget.value || undefined)}
                />
                <p id={`${fieldID}-id-help`} class={formHelpText}>
                  Used in the API and on disk. It cannot be changed later.
                </p>
              </div>
              <Show when={error()}>
                <p role="alert" class="text-sm text-red-600 dark:text-red-400">
                  {error()}
                </p>
              </Show>
              <div class="flex flex-col gap-2 sm:flex-row sm:justify-end">
                <Button onClick={close} disabled={creating()}>
                  Cancel
                </Button>
                <Button type="submit" variant="primary" isLoading={creating()}>
                  Create organization
                </Button>
              </div>
            </form>
          }
        >
          {(org) => (
            <div class="space-y-4">
              <h3
                ref={(element) => queueMicrotask(() => element.focus())}
                tabIndex={-1}
                class="text-lg font-semibold text-base-content [overflow-wrap:anywhere] focus:outline-hidden"
              >
                {organizationName(org())} was created
              </h3>
              <p class="text-sm text-muted">
                Switch to it to add its systems and invite its members. You can also do that later
                from the organization menu at the top of the page.
              </p>
              <div class="flex flex-col gap-2 sm:flex-row sm:justify-end">
                <Button onClick={props.onClose}>Stay here</Button>
                <Button
                  variant="primary"
                  onClick={() => {
                    const orgID = org().id;
                    props.onClose();
                    eventBus.emit('organization_selection_requested', orgID);
                  }}
                >
                  Switch to it
                </Button>
              </div>
            </div>
          )}
        </Show>
      </Card>
    </Dialog>
  );
};

const DeleteOrganizationDialog: Component<{ org: Organization; onClose: () => void }> = (props) => {
  const fieldID = createUniqueId();
  const [typedName, setTypedName] = createSignal('');
  const [error, setError] = createSignal('');
  const [deleting, setDeleting] = createSignal(false);
  const confirmed = () => typedName().trim() === organizationName(props.org).trim();

  const remove = async () => {
    if (deleting() || !confirmed()) return;
    const org = props.org;
    setError('');
    setDeleting(true);
    try {
      await OrgsAPI.remove(org.id, {
        expectedOrgID: org.id,
        signal: new AbortController().signal,
        retry: false,
      });
    } catch (cause) {
      logger.error('Failed to delete organization', cause);
      setError(getOrganizationDeleteErrorMessage(cause));
      setDeleting(false);
      return;
    }
    notificationStore.success(`${organizationName(org)} was deleted.`);
    const remaining = await OrgsAPI.list().catch(() => undefined);
    props.onClose();
    if (Array.isArray(remaining) && remaining.length === 0) {
      // Start over, so someone left without an organization sees that page.
      window.location.assign('/');
      return;
    }
    // The shell reads the list again and selects an organization that is left.
    eventBus.emit('organizations_changed');
  };

  const close = () => {
    if (!deleting()) props.onClose();
  };

  return (
    <Dialog isOpen={true} ariaLabel="Delete organization" onClose={close} panelClass="max-w-lg">
      <Card padding="lg" class="min-h-0 overflow-y-auto">
        <form
          class="space-y-4"
          onSubmit={(event) => {
            event.preventDefault();
            void remove();
          }}
        >
          <h3 class="text-lg font-semibold text-base-content [overflow-wrap:anywhere]">
            Delete {organizationName(props.org)}?
          </h3>
          <div class="space-y-2 text-sm text-base-content">
            <p>This cannot be undone. Pulse deletes:</p>
            <ul class="list-disc space-y-1 pl-5">
              <li>its systems, history, alerts and audit log</li>
              <li>its settings, connections and notification destinations</li>
              <li>its members' access, invitations and the resources it shares</li>
              <li>its API tokens, so agents that use them stop reporting</li>
            </ul>
            <p class="text-muted">The machines themselves and their agents are not changed.</p>
          </div>
          <div class={formField}>
            <label class={labelClass('[overflow-wrap:anywhere]')} for={`${fieldID}-confirm`}>
              Type <bdi class="font-semibold">{organizationName(props.org)}</bdi> to confirm
            </label>
            <input
              id={`${fieldID}-confirm`}
              type="text"
              autocomplete="off"
              spellcheck={false}
              class={controlClass()}
              value={typedName()}
              disabled={deleting()}
              onInput={(event) => setTypedName(event.currentTarget.value)}
            />
          </div>
          <Show when={error()}>
            <p role="alert" class="text-sm text-red-600 dark:text-red-400">
              {error()}
            </p>
          </Show>
          <div class="flex flex-col gap-2 sm:flex-row sm:justify-end">
            <Button onClick={close} disabled={deleting()}>
              Cancel
            </Button>
            <Button type="submit" variant="danger" disabled={!confirmed()} isLoading={deleting()}>
              Delete organization
            </Button>
          </div>
        </form>
      </Card>
    </Dialog>
  );
};

export const OrganizationOverviewLifecycleSection: Component<
  OrganizationOverviewLifecycleSectionProps
> = (props) => {
  const [creating, setCreating] = createSignal(false);
  const [deleteTarget, setDeleteTarget] = createSignal<Organization>();
  // The server accepts a new organization from anyone signed in as a person.
  // The page offers it only to whoever runs Pulse, so a customer's own members
  // don't start organizations by accident. A hosted workspace is one customer's
  // own, so it offers neither.
  const canCreate = () =>
    !isHostedModeEnabled() &&
    !presentationPolicyIsReadOnly() &&
    !sessionUsesAPIToken() &&
    sessionAdministersInstance() &&
    Boolean(props.currentUser);
  const canDelete = () =>
    !isHostedModeEnabled() &&
    !sessionUsesAPIToken() &&
    props.state.canManageCurrentOrg() &&
    props.state.org()?.id !== DEFAULT_ORG_SCOPE;
  createEffect(
    on([props.state.selectedOrgID, () => props.currentUser, canCreate], ([, , allowed]) => {
      setDeleteTarget(undefined);
      if (!allowed) setCreating(false);
    }),
  );

  return (
    <>
      <Show when={canCreate() || canDelete()}>
        <div class="divide-y divide-border border-t border-border">
          <Show when={canCreate()}>
            <div class="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between sm:p-6">
              <div class="min-w-0">
                <h4 class="text-sm font-semibold text-base-content">Create another organization</h4>
                <p class="mt-1 text-sm text-muted">
                  Keep another customer, site or team separate from this one.
                </p>
              </div>
              <Button class="w-full shrink-0 sm:w-auto" onClick={() => setCreating(true)}>
                Create organization
              </Button>
            </div>
          </Show>
          <Show when={canDelete()}>
            <div class="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between sm:p-6">
              <div class="min-w-0">
                <h4 class="text-sm font-semibold text-base-content">Delete this organization</h4>
                <p class="mt-1 text-sm text-muted">
                  Permanently removes its data, settings and access.
                </p>
              </div>
              <Button
                variant="dangerOutline"
                class="w-full shrink-0 sm:w-auto"
                onClick={() => setDeleteTarget(props.state.org() ?? undefined)}
              >
                Delete organization
              </Button>
            </div>
          </Show>
        </div>
      </Show>
      <Show when={creating()}>
        <CreateOrganizationDialog
          selectedOrgID={props.state.selectedOrgID()}
          onClose={() => setCreating(false)}
        />
      </Show>
      <Show keyed when={deleteTarget()}>
        {(org) => <DeleteOrganizationDialog org={org} onClose={() => setDeleteTarget(undefined)} />}
      </Show>
    </>
  );
};
