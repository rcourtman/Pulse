import { afterAll, afterEach, vi } from 'vitest';
import { cleanup } from '@solidjs/testing-library';
import './vitest.setup.jestdom';

afterEach(() => {
  cleanup();
  if (typeof document !== 'undefined' && document.body) {
    document.body.innerHTML = '';
  }
});

afterAll(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
  if (typeof localStorage !== 'undefined') {
    localStorage.clear();
  }
  if (typeof sessionStorage !== 'undefined') {
    sessionStorage.clear();
  }
});
