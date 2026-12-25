import { describe, expect, it } from 'vitest';
import {
  formatActionName,
  getActionResourcePresentation,
} from '@/features/actions/actionPresentation';

describe('formatActionName', () => {
  it('tells looking for system updates apart from installing them', () => {
    expect(formatActionName('check_os_updates')).toBe('Check for operating system updates');
    expect(formatActionName('install_os_updates')).toBe('Install operating system updates');
  });
});

describe('getActionResourcePresentation', () => {
  it('names a container that its own update replaced', () => {
    const id = 'app-container-0123456789abcdef7912e4';
    expect(getActionResourcePresentation(id, { id, name: 'heimdall', type: '' })).toEqual({
      label: 'heimdall',
      detail: 'App container',
    });
  });
});
