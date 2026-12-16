import {
  sessionCanExecuteAI,
  sessionCanReadSettings,
  sessionCanWriteSettings,
} from '@/stores/sessionCapabilities';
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
  if (presentationPolicyIsReadOnly() || !sessionCanExecuteAI()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || isAuthFreeSession()) {
    return true;
  }
  return sessionCanApproveActions();
}

/**
 * Mirrors `POST /api/ai/patrol/suppressions` and
 * `DELETE /api/ai/patrol/suppressions/{id}` for manual rules
 * (`RequireOrgAdmin` + `ai:execute`) in an editable session. Instance admins
 * and org managers keep rule-management controls; non-admin viewers, tokens
 * without `ai:execute`, and read-only sessions keep read-only visibility.
 */
export function sessionCanManagePatrolSuppressionRules(): boolean {
  if (presentationPolicyIsReadOnly() || !sessionCanExecuteAI()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || isAuthFreeSession()) {
    return true;
  }
  return sessionCanReadInfrastructureSettings();
}

/**
 * Mirrors Patrol finding triage mutations (`POST /api/ai/patrol/acknowledge`,
 * `POST /api/ai/patrol/resolve`, `POST /api/ai/patrol/snooze`,
 * `POST /api/ai/patrol/dismiss` without a free-text note, and
 * `DELETE /api/ai/patrol/suppressions/finding_*`): available to signed-in
 * users with `ai:execute` (when token-authenticated) outside read-only mode.
 */
export function sessionCanTriagePatrolFindings(): boolean {
  if (presentationPolicyIsReadOnly() || !sessionCanExecuteAI()) {
    return false;
  }
  return true;
}

/**
 * Mirrors Patrol finding note writes (`POST /api/ai/patrol/findings/note`
 * requiring `ActionExecute` + `ai:execute`, and `POST /api/ai/patrol/dismiss`
 * rejecting non-empty notes without host-command authority). Notes enter
 * Patrol's prompt context, so non-admin viewers without action authority can
 * still read existing notes and dismiss findings without a note.
 */
export function sessionCanWritePatrolFindingNotes(): boolean {
  if (presentationPolicyIsReadOnly() || !sessionCanExecuteAI()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || isAuthFreeSession()) {
    return true;
  }
  return sessionCanApproveActions();
}

/**
 * Mirrors `POST /api/ai/findings/{id}/reinvestigate` (`ActionPlan` +
 * `ActionExecute` + `ai:execute`) in an editable session.
 */
export function sessionCanInvestigatePatrolFindings(): boolean {
  if (presentationPolicyIsReadOnly() || !sessionCanExecuteAI()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || isAuthFreeSession()) {
    return true;
  }
  return sessionCanApproveActions();
}

/**
 * Mirrors whether the session can approve or run a Patrol-proposed governed
 * action from an expanded finding review. Inspection remains available to all
 * viewers; this controls whether the button promises approval/execution.
 */
export function sessionCanActOnPatrolActions(): boolean {
  if (presentationPolicyIsReadOnly() || !sessionCanExecuteAI()) {
    return false;
  }
  if (!sessionSettingsCapabilitiesResolved() || isAuthFreeSession()) {
    return true;
  }
  return sessionCanApproveActions();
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
