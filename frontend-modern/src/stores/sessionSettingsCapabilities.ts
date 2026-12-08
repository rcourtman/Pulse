import { createSignal } from 'solid-js';
import type { SecurityStatus, SecurityStatusSettingsCapabilities } from '@/types/config';

const [sessionSettingsCapabilities, setSessionSettingsCapabilities] =
  createSignal<SecurityStatusSettingsCapabilities | null>(null);
const [sessionSettingsCapabilitiesResolved, setSessionSettingsCapabilitiesResolved] =
  createSignal(false);
const [sessionRequiresAuth, setSessionRequiresAuth] = createSignal(true);

/**
 * Publishes the session's Settings capabilities from `/api/security/status` so
 * surfaces outside Settings can tell whether a Settings destination is actually
 * reachable. Settings itself resolves the same payload through
 * `useSettingsAccess`, but that fetch only runs once Settings mounts, which is
 * no help to a page deciding whether to link there in the first place.
 */
export function syncSessionSettingsCapabilities(
  status?: (Pick<SecurityStatus, 'settingsCapabilities'> & { requiresAuth?: boolean }) | null,
): SecurityStatusSettingsCapabilities | null {
  const next = status?.settingsCapabilities ?? null;
  setSessionSettingsCapabilities(next);
  setSessionRequiresAuth(status?.requiresAuth !== false);
  setSessionSettingsCapabilitiesResolved(true);
  return next;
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
 * Mirrors the RequireAdmin + settings:write gate on /api/discover.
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

export { sessionSettingsCapabilities, sessionSettingsCapabilitiesResolved };
