import { describe, expect, it } from 'vitest';
import type { APITokenRecord } from '@/api/security';
import {
  API_TOKEN_AGENT_PRESET_ID,
  API_TOKEN_AUDIT_READ_PRESET_ID,
  API_TOKEN_DOCKER_MANAGE_PRESET_ID,
  API_TOKEN_DOCKER_REPORT_PRESET_ID,
  API_TOKEN_KIOSK_PRESET_ID,
  API_TOKEN_PULSE_INTELLIGENCE_AGENT_PRESET_ID,
  API_TOKEN_SETTINGS_ADMIN_PRESET_ID,
  API_TOKEN_SETTINGS_READ_PRESET_ID,
  countWildcardTokens,
  getAPITokenScopePresets,
  matchesScopePreset,
} from '../apiTokenManagerModel';

describe('API token presets', () => {
  // A preset that quietly grants more puts a write credential on a wall display
  // or a monitored host. Widening one has to be a deliberate change here too.
  it.each([
    [API_TOKEN_KIOSK_PRESET_ID, ['monitoring:read']],
    [API_TOKEN_AGENT_PRESET_ID, ['agent:config:read', 'agent:report']],
    [API_TOKEN_DOCKER_REPORT_PRESET_ID, ['docker:report']],
    [API_TOKEN_DOCKER_MANAGE_PRESET_ID, ['docker:manage', 'docker:report']],
    [API_TOKEN_SETTINGS_READ_PRESET_ID, ['settings:read']],
    [API_TOKEN_SETTINGS_ADMIN_PRESET_ID, ['settings:read', 'settings:write']],
    [API_TOKEN_AUDIT_READ_PRESET_ID, ['audit:read']],
  ])('%s grants exactly what it says', (id, scopes) => {
    const preset = getAPITokenScopePresets().find((candidate) => candidate.id === id);
    expect([...(preset?.scopes ?? [])].sort()).toEqual(scopes);
  });

  it('offers the external agent preset only with the scopes the server listed', () => {
    const external = (scopes: string[]) =>
      getAPITokenScopePresets(scopes).find(
        (preset) => preset.id === API_TOKEN_PULSE_INTELLIGENCE_AGENT_PRESET_ID,
      );
    expect(external([])).toBeUndefined();
    expect(external(['  '])).toBeUndefined();
    expect(external([' ai:execute ', 'monitoring:read', 'ai:execute'])?.scopes).toEqual([
      'ai:execute',
      'monitoring:read',
    ]);
  });

  it('does not highlight a preset when the selection grants more or less than it', () => {
    const preset = ['settings:read', 'settings:write'];
    expect(matchesScopePreset(['settings:write', 'settings:read'], preset)).toBe(true);
    expect(matchesScopePreset(['settings:read'], preset)).toBe(false);
    expect(matchesScopePreset([...preset, 'agent:exec'], preset)).toBe(false);
    expect(matchesScopePreset(['settings:read', 'audit:read'], preset)).toBe(false);
  });

  // Tokens from before scopes existed carry none and still have full access.
  it('counts tokens without recorded scopes among those with full access', () => {
    const token = (id: string, scopes?: string[]) => ({ id, scopes }) as APITokenRecord;
    expect(
      countWildcardTokens([
        token('no-scopes'),
        token('empty-scopes', []),
        token('wildcard', ['*']),
        token('scoped', ['monitoring:read']),
      ]),
    ).toBe(3);
  });
});
