import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { apiClient, PulseUnreachableError } from '@/utils/apiClient';

const unanswered =
  'Pulse did not answer. Check that it is running and that this browser can reach it.';

describe('requests that Pulse never answers', () => {
  const fetchMock = vi.fn();
  beforeEach(() => vi.stubGlobal('fetch', fetchMock));
  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it.each(['Failed to fetch', 'Load failed', 'NetworkError when attempting to fetch resource.'])(
    'replaces the browser text "%s"',
    async (text) => {
      const cause = new TypeError(text);
      fetchMock.mockRejectedValue(cause);
      const error = await apiClient.fetch('/api/version').catch((e: unknown) => e);
      expect(error).toBeInstanceOf(PulseUnreachableError);
      expect(error).toBeInstanceOf(TypeError);
      expect(error).toMatchObject({ message: unanswered, cause });
    },
  );

  it('says that an unanswered change may have been applied', async () => {
    fetchMock.mockRejectedValue(new TypeError('Failed to fetch'));
    await expect(apiClient.fetch('/api/x', { method: 'PUT' })).rejects.toThrow(
      `${unanswered} Your change may have been applied, so check before you try again.`,
    );
  });

  it('leaves a cancelled or malformed request alone', async () => {
    for (const original of [
      new DOMException('Aborted', 'AbortError'),
      new TypeError("Failed to execute 'fetch' on 'Window': Invalid value"),
    ]) {
      fetchMock.mockRejectedValueOnce(original);
      expect(await apiClient.fetch('/api/version').catch((e: unknown) => e)).toBe(original);
    }
  });
});
