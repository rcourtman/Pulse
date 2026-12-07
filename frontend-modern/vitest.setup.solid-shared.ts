import { afterEach } from 'vitest';
import { cleanup } from '@solidjs/testing-library';
import './vitest.setup.jestdom';

afterEach(() => {
  cleanup();
  if (typeof document !== 'undefined' && document.body) {
    document.body.innerHTML = '';
  }
});
