import { describe, expect, it } from 'vitest';
import { API_SCOPE_LABELS, DOCKER_MANAGE_SCOPE, DOCKER_REPORT_SCOPE } from '@/constants/apiScopes';
import {
  API_TOKEN_ACCESS_PANEL_DESCRIPTION,
  API_TOKEN_DOCKER_MANAGE_PRESET_LABEL,
  API_TOKEN_DOCKER_MANAGE_PRESET_DESCRIPTION,
  API_TOKEN_DOCKER_PODMAN_RUNTIME_LABEL,
  API_TOKEN_DOCKER_PODMAN_RUNTIMES_LABEL,
  API_TOKEN_DOCKER_REPORT_PRESET_LABEL,
  API_TOKEN_DOCKER_REPORT_PRESET_DESCRIPTION,
  API_TOKEN_NAME_PLACEHOLDER,
  getAPITokenDockerPodmanUsageCountLabel,
  getAPITokenDockerPodmanUsageSummary,
  getAPITokenDockerPodmanUsageTitle,
  getAPITokenGenerateErrorMessage,
  getAPITokenLastUsePresentation,
  getAPITokenManagementLocationMessage,
  getAPITokenRevealSettingsNote,
  getAPITokensLoadErrorMessage,
  getAPITokenRevokeErrorMessage,
  getAPITokenUpdateErrorMessage,
} from '@/utils/apiTokenPresentation';

describe('apiTokenPresentation', () => {
  it('shows a recorded use as the same UTC instant in the relative and absolute views', () => {
    expect(getAPITokenLastUsePresentation('2026-11-22T21:30:00.750123456+01:00')).toEqual({
      state: 'recorded',
      instant: Date.parse('2026-11-22T20:30:00.750Z'),
      dateTime: '2026-11-22T20:30:00.750Z',
      timestamp: '2026-11-22 20:30:00.750 UTC',
    });
  });

  it.each([undefined, null, '0001-01-01T00:00:00Z'])(
    'distinguishes absent use from an unused token (%s)',
    (value) => {
      expect(getAPITokenLastUsePresentation(value)).toEqual({
        state: 'none',
        label: 'Not recorded',
      });
    },
  );

  it.each(['', 'not a time', '2026-02-30T13:10:00Z', '2026-11-22T25:30:00Z'])(
    'does not coerce an invalid observation to an age (%s)',
    (value) => {
      expect(getAPITokenLastUsePresentation(value)).toEqual({
        state: 'unknown',
        label: 'Unavailable',
      });
    },
  );

  it('returns canonical API token error copy', () => {
    expect(getAPITokensLoadErrorMessage()).toBe('Unable to load API tokens.');
    expect(getAPITokenGenerateErrorMessage()).toBe('Unable to generate the API token.');
    expect(getAPITokenRevokeErrorMessage()).toBe('Unable to revoke the API token.');
    expect(getAPITokenUpdateErrorMessage()).toBe('Unable to update API token scopes.');
  });

  it('returns canonical API token settings location copy', () => {
    expect(getAPITokenManagementLocationMessage()).toBe(
      'Create or rotate API tokens in Settings → Security → API Access.',
    );
    expect(getAPITokenRevealSettingsNote()).toBe(
      'Copy this token now. You can reopen this dialog from Settings → Security → API Access while this page stays open.',
    );
  });

  it('keeps Docker and Podman token copy on the shared source-platform label', () => {
    expect(API_TOKEN_DOCKER_PODMAN_RUNTIME_LABEL).toBe('Docker / Podman runtime');
    expect(API_TOKEN_DOCKER_PODMAN_RUNTIMES_LABEL).toBe('Docker / Podman runtimes');
    expect(API_TOKEN_DOCKER_REPORT_PRESET_LABEL).toBe('Docker / Podman report');
    expect(API_TOKEN_DOCKER_MANAGE_PRESET_LABEL).toBe('Docker / Podman manage');
    expect(API_TOKEN_NAME_PLACEHOLDER).toBe('e.g. Docker / Podman automation');
    expect(API_TOKEN_ACCESS_PANEL_DESCRIPTION).toBe(
      'Generate scoped tokens for Docker / Podman, system agents, and automation pipelines. Tokens are shown once. Store them securely and rotate when infrastructure changes.',
    );
    expect(API_TOKEN_DOCKER_REPORT_PRESET_DESCRIPTION).toBe(
      'Permits Docker / Podman agents to stream runtime and container telemetry only.',
    );
    expect(API_TOKEN_DOCKER_MANAGE_PRESET_DESCRIPTION).toBe(
      'Extends Docker / Podman reporting with lifecycle actions (restart, stop, etc.).',
    );
    expect(API_SCOPE_LABELS[DOCKER_REPORT_SCOPE]).toBe('Docker / Podman reporting');
    expect(API_SCOPE_LABELS[DOCKER_MANAGE_SCOPE]).toBe('Docker / Podman lifecycle management');

    const singleUsage = { count: 1, items: [{ label: 'Docker Edge' }] };
    const multiUsage = {
      count: 2,
      items: [{ label: 'Docker Edge' }, { label: 'Podman Lab' }],
    };

    expect(getAPITokenDockerPodmanUsageCountLabel(1)).toBe('Docker / Podman runtime');
    expect(getAPITokenDockerPodmanUsageCountLabel(2)).toBe('2 Docker / Podman runtimes');
    expect(getAPITokenDockerPodmanUsageSummary(singleUsage)).toBe('Docker Edge');
    expect(getAPITokenDockerPodmanUsageSummary({ count: 1, items: [] })).toBe(
      'Docker / Podman runtime',
    );
    expect(getAPITokenDockerPodmanUsageSummary(multiUsage)).toBe('2 Docker / Podman runtimes');
    expect(getAPITokenDockerPodmanUsageTitle(multiUsage)).toBe(
      'Docker / Podman runtimes: Docker Edge, Podman Lab',
    );
  });

  it('surfaces token scope denial copy for generate failures', () => {
    const error = Object.assign(
      new Error('Cannot grant scope "monitoring:read": your token does not have this scope'),
      { status: 403 },
    );

    expect(getAPITokenGenerateErrorMessage(error)).toBe(
      'Cannot grant scope "monitoring:read": your token does not have this scope',
    );
  });

  it('surfaces token scope denial copy for update failures', () => {
    const grantError = Object.assign(
      new Error('Cannot grant scope "monitoring:write": your token does not have this scope'),
      { status: 403 },
    );
    const targetError = Object.assign(
      new Error('Cannot update token with scope "*": your token does not have this scope'),
      { status: 403 },
    );

    expect(getAPITokenUpdateErrorMessage(grantError)).toBe(grantError.message);
    expect(getAPITokenUpdateErrorMessage(targetError)).toBe(targetError.message);
  });

  it('surfaces required scope when middleware returns missing_scope', () => {
    const error = Object.assign(new Error('missing_scope'), {
      status: 403,
      requiredScope: 'settings:write',
    });

    expect(getAPITokenGenerateErrorMessage(error)).toBe(
      'This token is missing the required scope: Settings (write) (settings:write).',
    );
  });
});
