import { describe, expect, it } from 'vitest';
import { formatActionName } from '@/features/actions/actionPresentation';

describe('formatActionName', () => {
  it('tells looking for system updates apart from installing them', () => {
    expect(formatActionName('check_os_updates')).toBe('Check for operating system updates');
    expect(formatActionName('install_os_updates')).toBe('Install operating system updates');
  });
});
