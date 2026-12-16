import { createSignal } from 'solid-js';
import {
  AI_EXECUTE_SCOPE,
  MONITORING_WRITE_SCOPE,
  SETTINGS_READ_SCOPE,
  SETTINGS_WRITE_SCOPE,
} from '@/constants/apiScopes';
import type { SecurityStatus, SecurityStatusSessionCapabilities } from '@/types/config';

const DEFAULT_SESSION_CAPABILITIES: SecurityStatusSessionCapabilities = {
  demoMode: false,
};

const [sessionCapabilities, setSessionCapabilities] =
  createSignal<SecurityStatusSessionCapabilities>({ ...DEFAULT_SESSION_CAPABILITIES });
const [sessionCapabilitiesResolved, setSessionCapabilitiesResolved] = createSignal(false);
// Present only for API-token sessions; browser sessions carry no token scopes.
const [sessionTokenScopes, setSessionTokenScopes] = createSignal<readonly string[] | null>(null);

function normalizeSessionCapabilities(
  capabilities?: Partial<SecurityStatusSessionCapabilities> | null,
): SecurityStatusSessionCapabilities {
  return {
    ...DEFAULT_SESSION_CAPABILITIES,
    demoMode: capabilities?.demoMode === true,
  };
}

export function syncSessionCapabilities(
  status?: Pick<SecurityStatus, 'sessionCapabilities' | 'tokenScopes'> | null,
): SecurityStatusSessionCapabilities {
  const next = normalizeSessionCapabilities(status?.sessionCapabilities);
  setSessionCapabilities(next);
  const scopes = status?.tokenScopes?.filter((scope) => scope.trim());
  setSessionTokenScopes(scopes && scopes.length > 0 ? scopes : null);
  setSessionCapabilitiesResolved(true);
  return next;
}

/**
 * Mirrors the backend metadata write gate (`EnsureScope(monitoring:write)`):
 * browser sessions always pass, while API-token sessions such as kiosk links
 * need `monitoring:write` or the wildcard scope.
 */
export function sessionCanWriteMonitoringMetadata(): boolean {
  const scopes = sessionTokenScopes();
  if (!scopes) return true;
  return scopes.includes('*') || scopes.includes(MONITORING_WRITE_SCOPE);
}

/**
 * Mirrors `sessionHasSettingsAccess` in AppLayout (`settings:read` or `*`):
 * browser sessions carry no token scopes and pass, while scoped API tokens
 * without `settings:read` are redirected off `/settings` and alert
 * configuration tabs such as `/alerts/notifications`.
 */
export function sessionCanReadSettings(): boolean {
  const scopes = sessionTokenScopes();
  if (!scopes) return true;
  return scopes.includes('*') || scopes.includes(SETTINGS_READ_SCOPE);
}

/**
 * Mirrors the backend settings write gate (`EnsureScope(settings:write)`):
 * browser sessions always pass, while API-token sessions need `settings:write`
 * or the wildcard scope.
 */
export function sessionCanWriteSettings(): boolean {
  const scopes = sessionTokenScopes();
  if (!scopes) return true;
  return scopes.includes('*') || scopes.includes(SETTINGS_WRITE_SCOPE);
}

/**
 * Mirrors the backend Patrol/AI action scope gate (`EnsureScope(ai:execute)`):
 * browser and proxy sessions carry no token scopes and pass, while API-token
 * sessions need `ai:execute` or the wildcard scope to triage findings, write
 * notes, manage objectives/suppressions, or run investigations.
 */
export function sessionCanExecuteAI(): boolean {
  const scopes = sessionTokenScopes();
  if (!scopes) return true;
  return scopes.includes('*') || scopes.includes(AI_EXECUTE_SCOPE);
}

export { sessionCapabilities, sessionCapabilitiesResolved };
