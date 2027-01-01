import { createSignal } from 'solid-js';
import {
  DOCKER_MANAGE_SCOPE,
  MONITORING_WRITE_SCOPE,
  SETTINGS_READ_SCOPE,
  SETTINGS_WRITE_SCOPE,
} from '@/constants/apiScopes';
import {
  sessionCanReadSettings,
  sessionCanWriteMonitoringMetadata,
  sessionCanWriteSettings,
} from '@/stores/sessionCapabilities';
import type { SecurityStatus, SecurityStatusSettingsCapabilities } from '@/types/config';

const [sessionSettingsCapabilities, setSessionSettingsCapabilities] =
  createSignal<SecurityStatusSettingsCapabilities | null>(null);
const [sessionSettingsCapabilitiesResolved, setSessionSettingsCapabilitiesResolved] =
  createSignal(false);
const [sessionRequiresAuth, setSessionRequiresAuth] = createSignal(true);
// Present only for API-token sessions; browser and proxy sessions carry no token scopes.
const [sessionSettingsTokenScopes, setSessionSettingsTokenScopes] = createSignal<
  readonly string[] | null
>(null);

/**
 * Publishes the session's Settings capabilities from `/api/security/status` so
 * surfaces outside Settings can tell whether a Settings destination is actually
 * reachable. Settings itself resolves the same payload through
 * `useSettingsAccess`, but that fetch only runs once Settings mounts, which is
 * no help to a page deciding whether to link there in the first place.
 */
export function syncSessionSettingsCapabilities(
  status?:
    | (Pick<SecurityStatus, 'settingsCapabilities' | 'tokenScopes'> & { requiresAuth?: boolean })
    | null,
): SecurityStatusSettingsCapabilities | null {
  const next = status?.settingsCapabilities ?? null;
  setSessionSettingsCapabilities(next);
  setSessionRequiresAuth(status?.requiresAuth !== false);
  const scopes = status?.tokenScopes?.filter((scope) => scope.trim());
  setSessionSettingsTokenScopes(scopes && scopes.length > 0 ? scopes : null);
  setSessionSettingsCapabilitiesResolved(true);
  return next;
}

/** Organization changes need a signed-in person. The server refuses tokens. */
export function sessionUsesAPIToken(): boolean {
  return sessionSettingsTokenScopes() !== null;
}

/**
 * Mirrors the Settings nav gate for Infrastructure (`requiredCapability:
 * 'infrastructureRead'` in settingsNavCatalog), so a surface that links to
 * Settings → Infrastructure can never offer a destination the nav itself hides.
 * Reusing the destination's own capability is what keeps the two from drifting.
 *
 * Unresolved sessions keep the link, matching how `settingsNavVisibility`
 * treats an unresolved capability set: the bootstrap fetch is the first request
 * the app makes, and an admin must not flicker through the restricted copy if
 * it is briefly in flight or has failed.
 */
export function sessionCanReadInfrastructureSettings(): boolean {
  if (!sessionSettingsCapabilitiesResolved()) {
    return true;
  }
  return sessionSettingsCapabilities()?.infrastructureRead === true;
}

/**
 * Mirrors the Settings nav gate for Availability checks (`requiredCapability:
 * 'availabilityRead'` in settingsNavCatalog), so a surface that sends someone to
 * the form that adds a check never offers it to a session Settings would turn
 * away. Settings mounts the panel only on an explicit grant
 * (`canMountSettingsPanel`), so a resolved session without one is refused here
 * too. An unresolved session keeps the link, like the Infrastructure gate.
 */
export function sessionCanReadAvailabilitySettings(): boolean {
  if (!sessionSettingsCapabilitiesResolved()) {
    return true;
  }
  return sessionSettingsCapabilities()?.availabilityRead === true;
}

/**
 * Mirrors the instance administration gate on /api/settings/relay. A provider
 * opening a client workspace is that organization's owner, who manages its alert
 * destinations but not the instance's relay, so the destinations page must not
 * depend on it. Auth-free installs and unresolved sessions keep it, like the
 * Infrastructure gate above.
 */
export function sessionCanReadRelaySettings(): boolean {
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  return sessionSettingsCapabilities()?.relayRead === true;
}

/**
 * Mirrors the RequireAdmin + ai:execute gate on POST /api/ai/patrol/run, so a
 * surface that starts a Patrol run never offers one the route would refuse.
 * Auth-free installs pass: RequireAdmin leaves their routes reachable even
 * though security status carries no capabilities there. An unresolved session
 * withholds it, like the AI availability fact read from the same status.
 */
export function sessionCanRunPatrol(): boolean {
  if (!sessionSettingsCapabilitiesResolved()) {
    return false;
  }
  if (!sessionRequiresAuth()) {
    return true;
  }
  return sessionSettingsCapabilities()?.patrolRun === true;
}

/**
 * Mirrors the RequireAdmin + settings:read gate on /api/system/settings and
 * /api/updates/check. Auth-free installs and unresolved sessions keep access,
 * matching sessionCanReadRelaySettings so isolated unit tests keep working
 * while resolved org-scoped sessions skip guaranteed 403 requests.
 */
export function sessionCanReadSystemSettings(): boolean {
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  return sessionSettingsCapabilities()?.systemSettingsRead === true;
}

/**
 * Mirrors the RequireAdmin + settings:write gate on POST /api/updates/apply
 * and POST /api/updates/rollback. Auth-free installs and unresolved sessions
 * pass; API tokens require `settings:write` or `*`, while browser/proxy
 * sessions require instance administration (`systemSettingsRead`), excluding
 * non-admin viewers and org-scoped managers.
 */
export function sessionCanApplySystemUpdates(): boolean {
  if (!sessionCanWriteSettings()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  const scopes = sessionSettingsTokenScopes();
  if (scopes) {
    return scopes.includes('*') || scopes.includes(SETTINGS_WRITE_SCOPE);
  }
  return sessionSettingsCapabilities()?.systemSettingsRead === true;
}

/**
 * Whether this person runs the whole Pulse server, whichever organization is
 * selected. An instance administrator working inside
 * an organization carries no system settings capability there, but may still
 * run Patrol, which an organization's own admins may not.
 */
export function sessionAdministersInstance(): boolean {
  return sessionCanReadSystemSettings() || sessionSettingsCapabilities()?.patrolRun === true;
}

/**
 * Mirrors the instance-authority check on command-line Apprise targets, which
 * run a program on the Pulse server.
 */
export function sessionCanUseAppriseCommandLine(): boolean {
  return sessionAdministersInstance();
}

/**
 * Mirrors the RequireAdmin + settings:write gate on /api/discover and on saving
 * the network discovery settings.
 */
export function sessionCanDiscoverNodes(): boolean {
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  return sessionSettingsCapabilities()?.discoveryRead === true;
}

/**
 * Mirrors requireActionCapability(..., ActionApprove) on /api/ai/approvals and
 * /api/actions/pending.
 */
export function sessionCanApproveActions(): boolean {
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  return sessionSettingsCapabilities()?.actionApprove === true;
}

/**
 * Mirrors RequireOrgAdmin + settings:write on org-scoped management writes such
 * as DELETE /api/agents/agent/{id}. Auth-free installs and unresolved sessions
 * pass; API tokens require `settings:write` or `*`, while browser/proxy
 * sessions mirror `infrastructureRead` (instance admin or org manager).
 */
export function sessionCanWriteOrgSettings(): boolean {
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  const scopes = sessionSettingsTokenScopes();
  if (scopes) {
    return scopes.includes('*') || scopes.includes(SETTINGS_WRITE_SCOPE);
  }
  return sessionSettingsCapabilities()?.infrastructureRead === true;
}

/**
 * Mirrors RequireOrgAdmin + docker:manage on POST /api/agents/docker/log-tail
 * and POST /api/agents/docker/runtimes/{id}/check-updates. Auth-free installs
 * and unresolved sessions pass; API tokens require `docker:manage` or `*`,
 * while browser/proxy sessions mirror `infrastructureRead` (instance admin or
 * org manager).
 */
export function sessionCanManageDocker(): boolean {
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  const scopes = sessionSettingsTokenScopes();
  if (scopes) {
    return scopes.includes('*') || scopes.includes(DOCKER_MANAGE_SCOPE);
  }
  return sessionSettingsCapabilities()?.infrastructureRead === true;
}

/**
 * Mirrors RequireOrgAdmin + settings:read (GET) and settings:write (POST) on
 * /api/availability-targets/docker-suggestions so sessions that cannot read and
 * apply port check offers skip guaranteed-403 polls and doomed apply buttons.
 */
export function sessionCanManageDockerPortChecks(): boolean {
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  const scopes = sessionSettingsTokenScopes();
  if (scopes) {
    return (
      scopes.includes('*') ||
      (scopes.includes(SETTINGS_READ_SCOPE) && scopes.includes(SETTINGS_WRITE_SCOPE))
    );
  }
  return sessionSettingsCapabilities()?.availabilityRead === true;
}

/**
 * Mirrors `requireAlertPolicyManager` + `monitoring:write` on alert policy
 * mutations (`PUT /api/alerts/config`, `PUT /api/alerts/deadman/config`,
 * `PUT /api/alerts/intent-policies`, `POST /api/alerts/activate`, and
 * `DELETE /api/alerts/history`). Auth-free installs and unresolved sessions
 * pass; API tokens require `monitoring:write` or `*`, while browser/proxy
 * sessions check `settingsCapabilities.alertPolicyWrite` (falling back to
 * `infrastructureRead` when an older fixture omits it).
 */
export function sessionCanWriteAlertPolicy(): boolean {
  if (!sessionCanWriteMonitoringMetadata()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  const scopes = sessionSettingsTokenScopes();
  if (scopes) {
    return scopes.includes('*') || scopes.includes(MONITORING_WRITE_SCOPE);
  }
  const capabilities = sessionSettingsCapabilities();
  if (!capabilities) {
    return true;
  }
  if (typeof capabilities.alertPolicyWrite === 'boolean') {
    return capabilities.alertPolicyWrite;
  }
  return capabilities.infrastructureRead === true;
}

/**
 * Mirrors access to Alerts → Thresholds and Alerts → Schedule: browser and
 * proxy sessions holding `alertPolicyWrite` (instance admins, org managers,
 * and RBAC users with `write` on `alerts`, such as the built-in `operator`
 * role), plus API tokens that pass `AppLayout`'s `settings:read` tab guard.
 */
export function sessionCanAccessAlertPolicyConfiguration(): boolean {
  if (!sessionCanReadSettings()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  const scopes = sessionSettingsTokenScopes();
  if (scopes) {
    return scopes.includes('*') || scopes.includes(SETTINGS_READ_SCOPE);
  }
  return sessionCanWriteAlertPolicy();
}

/**
 * Mirrors `RequireOrgManager` + `settings:read` on `/api/notifications/*`
 * (Alerts → Notifications and links targeting `/alerts/notifications`).
 * Non-admin RBAC alert operators (`alertPolicyWrite: true`,
 * `infrastructureRead: false`) stay gated out of notification destinations.
 */
export function sessionCanAccessAlertDestinations(): boolean {
  if (!sessionCanReadSettings()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  const scopes = sessionSettingsTokenScopes();
  if (scopes) {
    return scopes.includes('*') || scopes.includes(SETTINGS_READ_SCOPE);
  }
  const capabilities = sessionSettingsCapabilities();
  if (!capabilities) {
    return true;
  }
  return capabilities.infrastructureRead === true;
}

/**
 * True when the session can reach at least one Alerts configuration tab
 * (Thresholds/Schedule via `alertPolicyWrite` or Notifications via
 * `RequireOrgManager`). Surfaces linking specifically to `/alerts/notifications`
 * should use `sessionCanAccessAlertDestinations()`.
 */
export function sessionCanAccessAlertConfiguration(): boolean {
  return sessionCanAccessAlertPolicyConfiguration() || sessionCanAccessAlertDestinations();
}

/**
 * Mirrors `GET /api/notifications/health` (`RequireOrgManager` plus
 * `settings:read` or `settings:write`) so non-admin viewers and monitoring-only
 * tokens skip guaranteed-403 probes that would otherwise trigger a false
 * "Notification delivery status is unavailable" alert on `/alerts/overview`.
 */
export function sessionCanReadNotificationHealth(): boolean {
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return sessionCanReadSettings() || sessionCanWriteSettings();
  }
  const scopes = sessionSettingsTokenScopes();
  if (scopes) {
    return (
      scopes.includes('*') ||
      scopes.includes(SETTINGS_READ_SCOPE) ||
      scopes.includes(SETTINGS_WRITE_SCOPE)
    );
  }
  const capabilities = sessionSettingsCapabilities();
  if (!capabilities) {
    return true;
  }
  return capabilities.infrastructureRead === true;
}

/**
 * Mirrors `POST /api/notifications/terminal-failures/retry` and `/dismiss`
 * (`RequireAdmin` + `settings:write`). Because the notification queue is
 * instance-shared, org-scoped managers cannot mutate it even when they can
 * read org notification health and destinations.
 */
export function sessionCanManageNotificationQueue(): boolean {
  if (!sessionCanWriteSettings()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  const scopes = sessionSettingsTokenScopes();
  if (scopes) {
    return scopes.includes('*') || scopes.includes(SETTINGS_WRITE_SCOPE);
  }
  const capabilities = sessionSettingsCapabilities();
  if (!capabilities) {
    return true;
  }
  return capabilities.discoveryRead === true;
}

/**
 * Mirrors `SetOperatorStateRemediationAuthority` + `EnsureScope(monitoring:write)`
 * on `PUT`/`DELETE /api/resources/{id}/operator-state`:
 * - API tokens keep the documented `monitoring:write` (or `*`) scope.
 * - Browser and proxy sessions need `settingsCapabilities.actionApprove`
 *   (`requestHasActionCapability(..., ActionApprove)`) to change the
 *   remediation lock, lifecycle state, or automatic-remediation policy, or to
 *   clear the record while any of those fields is non-default.
 */
export function sessionCanEditOperatorStateRemediation(): boolean {
  if (!sessionCanWriteMonitoringMetadata()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || !sessionRequiresAuth()) {
    return true;
  }
  const scopes = sessionSettingsTokenScopes();
  if (scopes) {
    return true;
  }
  const capabilities = sessionSettingsCapabilities();
  if (!capabilities) {
    return true;
  }
  return capabilities.actionApprove === true;
}

export { sessionSettingsCapabilities, sessionSettingsCapabilitiesResolved };

/**
 * Mirrors the gate on creating and revoking API tokens. An unresolved session
 * withholds it, so nobody is offered a key the server would refuse to make.
 */
export function sessionCanManageAPIAccess(): boolean {
  if (!sessionSettingsCapabilitiesResolved()) {
    return false;
  }
  return !sessionRequiresAuth() || sessionSettingsCapabilities()?.apiAccessWrite === true;
}
