import { describe, expect, it } from 'vitest';
import { getActionOriginDestination, getActionOriginLabel } from '../actionPresentation';

describe('action origin', () => {
  it('names Patrol for updates it installs on a schedule', () => {
    const origin = { surface: 'patrol_schedule' };
    expect(getActionOriginLabel(origin)).toBe('From Patrol');
    expect(getActionOriginDestination(origin)).toMatchObject({ exact: false });
  });
});
