import { describe, expect, it } from 'vitest';

import { compareNatural, compareNaturalIgnoringCase } from '../naturalCompare';

const names = [
  'vm10',
  'vm2',
  'VM2',
  'Vm1',
  'web-010',
  'web-9',
  'étage',
  'etage',
  '',
  ' a',
  '10.0.0.9',
  '10.0.0.10',
];

describe('naturalCompare', () => {
  it('orders every pair as localeCompare with the same options does', () => {
    for (const left of names) {
      for (const right of names) {
        expect(Math.sign(compareNatural(left, right))).toBe(
          Math.sign(left.localeCompare(right, undefined, { numeric: true })),
        );
        expect(Math.sign(compareNaturalIgnoringCase(left, right))).toBe(
          Math.sign(left.localeCompare(right, undefined, { numeric: true, sensitivity: 'base' })),
        );
      }
    }
  });

  it('puts vm2 before vm10', () => {
    expect(['vm10', 'vm2'].sort(compareNatural)).toEqual(['vm2', 'vm10']);
  });
});
