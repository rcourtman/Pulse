import { describe, expect, it } from 'vitest';
import type { UpdateRow } from '@/features/softwareUpdates/model';
import { updatesFact } from '../updatesFact';

const row = (state: UpdateRow['state'], security = 0): UpdateRow =>
  ({
    kind: 'machines',
    id: `${state}-${security}`,
    state,
    security,
    reboot: false,
    checks: [
      {
        source: 'APT',
        count: state === 'unknown' ? undefined : 1,
        problem: state === 'unknown' ? 'APT list refresh over 2 days ago' : undefined,
      },
    ],
  }) as unknown as UpdateRow;

describe('updatesFact', () => {
  it('says nothing with nothing to check', () => {
    expect(updatesFact([])).toBeUndefined();
  });

  it('counts what waits, and warns only for security fixes', () => {
    expect(updatesFact([row('pending'), row('reported')])).toEqual({
      tone: 'quiet',
      text: '1 waiting',
      exceptions: [],
    });
    expect(updatesFact([row('pending'), row('pending', 3)])).toEqual({
      tone: 'warning',
      text: '2 waiting',
      exceptions: [{ text: 'With security fixes: 1', tone: 'warning' }],
    });
  });

  it('never reads as an all-clear without a current result', () => {
    expect(updatesFact([row('unknown')])).toMatchObject({ tone: 'quiet', text: 'Not checked yet' });
    expect(updatesFact([row('reported'), row('unknown')])).toEqual({
      tone: 'ok',
      text: 'None waiting',
      exceptions: [{ text: 'Couldn’t check: 1', tone: 'quiet' }],
    });
  });
});
