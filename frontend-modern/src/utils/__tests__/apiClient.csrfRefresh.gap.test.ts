import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { apiFetch, apiFetchJSON, clearAuth, getApiToken, setApiToken } from '@/utils/apiClient';

const mockFetch = vi.fn<typeof fetch>();
// Copied as each request goes out, because the client reuses the object for its retry.
let sentHeaders: Record<string, string>[] = [];
const headersOf = (call: number) => sentHeaders[call];

beforeEach(() => {
  mockFetch.mockReset();
  sentHeaders = [];
  vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
    sentHeaders.push({ ...(init?.headers as Record<string, string>) });
    return mockFetch(url, init);
  });
  clearAuth();
  localStorage.clear();
  document.cookie = 'pulse_csrf=stale; Path=/';
});

afterEach(() => {
  clearAuth();
  document.cookie = 'pulse_csrf=; Max-Age=0; Path=/';
  vi.unstubAllGlobals();
});

describe('a change refused only because its CSRF token went stale', () => {
  // Without this a tab left open across a Pulse restart silently loses the first save.
  it('is sent again unchanged with the token from the refusal, and the caller sees it succeed', async () => {
    mockFetch
      .mockResolvedValueOnce(
        new Response('{"error":"csrf"}', { status: 403, headers: { 'X-CSRF-Token': 'fresh' } }),
      )
      .mockResolvedValueOnce(new Response('{"saved":true}', { status: 200 }));

    const body = JSON.stringify({ interval: 30 });
    await expect(
      apiFetchJSON('/api/system/settings/update', { method: 'POST', body }),
    ).resolves.toEqual({ saved: true });

    expect(mockFetch).toHaveBeenCalledTimes(2);
    expect(headersOf(0)['X-CSRF-Token']).toBe('stale');
    expect(headersOf(1)['X-CSRF-Token']).toBe('fresh');
    expect(headersOf(1)['Content-Type']).toBe('application/json');
    expect(mockFetch.mock.calls[1][0]).toBe('/api/system/settings/update');
    expect(mockFetch.mock.calls[1][1]).toMatchObject({
      method: 'POST',
      body,
      credentials: 'include',
    });
  });

  it('uses the replacement cookie when a proxy drops the token header', async () => {
    mockFetch
      .mockImplementationOnce(async () => {
        document.cookie = 'pulse_csrf=from%2Bcookie; Path=/';
        return new Response('{}', { status: 403 });
      })
      .mockResolvedValueOnce(new Response('{}', { status: 200 }));

    const response = await apiFetch('/api/config/nodes', { method: 'DELETE' });

    expect(response.status).toBe(200);
    expect(headersOf(1)['X-CSRF-Token']).toBe('from+cookie');
  });

  // A real permission refusal must reach the screen, not loop or sign the user out.
  it('gives up after one retry and reports a genuine refusal without ending the session', async () => {
    setApiToken('viewer-token');
    mockFetch.mockImplementation(
      async () =>
        new Response('{"error":"missing_scope","requiredScope":"settings:write"}', {
          status: 403,
          headers: { 'X-CSRF-Token': 'fresh' },
        }),
    );

    await expect(
      apiFetchJSON('/api/system/settings/update', { method: 'POST', body: '{}' }),
    ).rejects.toMatchObject({ status: 403, requiredScope: 'settings:write' });

    expect(mockFetch).toHaveBeenCalledTimes(2);
    expect(getApiToken()).toBe('viewer-token');
    expect(localStorage.getItem('just_logged_out')).toBeNull();
  });
});
