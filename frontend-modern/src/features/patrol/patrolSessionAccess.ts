import { sessionCanReadSettings, sessionCanWriteSettings } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanApproveActions,
  sessionCanDiscoverNodes,
  sessionCanReadInfrastructureSettings,
  sessionCanRunPatrol,
  sessionSettingsCapabilities,
  sessionSettingsCapabilitiesResolved,
} from '@/stores/sessionSettingsCapabilities';

/**
 * Auth-free installs (and unauthenticated public demo mode) return public
 * `/api/security/status` with `requiresAuth: false` and no `settingsCapabilities`
 * object. In that state `sessionCanRunPatrol()` resolves `true`, whereas an
 * authenticated install with missing capabilities resolves `false`.
 */
function isAuthFreeSession(): boolean {
  return (
    sessionSettingsCapabilitiesResolved() &&
    sessionSettingsCapabilities() === null &&
    sessionCanRunPatrol()
  );
}

/**
 * Mirrors `GET /api/settings/ai` (`RequirePermission(read, settings)` +
 * `ensureSettingsReadScope`) and `/settings/system-ai-*` navigation
 * (`settingsCapabilities.pulseIntelligenceRead`).
 */
export function sessionCanReadPatrolSettings(): boolean {
  if (!sessionCanReadSettings()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || isAuthFreeSession()) {
    return true;
  }
  return sessionSettingsCapabilities()?.pulseIntelligenceRead === true;
}

/**
 * Mirrors opening `/settings/system-ai-*` links from Patrol surfaces: requires
 * AI settings access and an editable (non-read-only) session.
 */
export function sessionCanOpenPatrolSettingsLinks(): boolean {
  return !presentationPolicyIsReadOnly() && sessionCanReadPatrolSettings();
}

/**
 * Mirrors `GET /api/ai/patrol/autonomy` (`RequireAdmin` + `settings:write`).
 * Read-only demo sessions with auth disabled still read autonomy truthfully.
 */
export function sessionCanReadPatrolAutonomy(): boolean {
  if (!sessionCanWriteSettings()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || isAuthFreeSession()) {
    return true;
  }
  return sessionCanDiscoverNodes();
}

/**
 * Mirrors Patrol configuration mutations (`POST /api/settings/ai/update`,
 * `PUT /api/ai/patrol/autonomy`, `POST/DELETE /api/ai/patrol/autonomy/acknowledgements`,
 * `POST /api/ai/test/{provider}`, `POST /api/ai/patrol/readiness`).
 */
export function sessionCanManagePatrolSettings(): boolean {
  return (
    !presentationPolicyIsReadOnly() &&
    sessionCanReadPatrolSettings() &&
    sessionCanReadPatrolAutonomy()
  );
}

/**
 * Mirrors `POST /api/ai/patrol/run` (`RequireAdmin` + `ai:execute`) in an
 * editable session. Unresolved sessions stay permissive until security status
 * lands so isolated tests and initial renders do not flicker.
 */
export function sessionCanTriggerPatrolRun(): boolean {
  if (presentationPolicyIsReadOnly()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved()) {
    return true;
  }
  return sessionCanRunPatrol();
}

/**
 * Mirrors `POST/PUT/DELETE /api/ai/patrol/objectives`
 * (`requireActionCapability(ActionExecute)` + `ai:execute`) in an editable
 * session. Reading objectives remains available to every signed-in session.
 */
export function sessionCanManagePatrolObjectives(): boolean {
  if (presentationPolicyIsReadOnly()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || isAuthFreeSession()) {
    return true;
  }
  return sessionCanApproveActions();
}

/**
 * Mirrors `DELETE /api/ai/patrol/suppressions/{id}` for manual rules
 * (`RequireOrgAdmin` + `ai:execute`) in an editable session. Instance admins
 * and org managers keep rule-removal controls; non-admin viewers and read-only
 * sessions keep read-only rule visibility.
 */
export function sessionCanManagePatrolSuppressionRules(): boolean {
  if (presentationPolicyIsReadOnly()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || isAuthFreeSession()) {
    return true;
  }
  return sessionCanReadInfrastructureSettings();
}

/**
 * Mirrors `PatrolCommandAccessStrip` linking to `/settings/infrastructure`:
 * requires an editable session that can open Settings → Infrastructure.
 */
export function sessionCanOpenInfrastructureFromPatrol(): boolean {
  if (presentationPolicyIsReadOnly()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || isAuthFreeSession()) {
    return true;
  }
  return sessionCanReadInfrastructureSettings();
}
