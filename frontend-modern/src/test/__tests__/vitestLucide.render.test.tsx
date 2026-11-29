import { cleanup, render } from '@solidjs/testing-library';
import { Check, CheckIcon, LucideCheck, ActivitySquare, SquareActivity } from 'lucide-solid';
import CheckSubpath from 'lucide-solid/icons/check';
import SquareActivitySubpath from 'lucide-solid/icons/square-activity';
import { afterEach, expect, it } from 'vitest';

afterEach(cleanup);

it('keeps real icon identities, aliases and SVG properties under test-mode rewriting', () => {
  expect(Check).toBe(CheckSubpath);
  expect(CheckIcon).toBe(CheckSubpath);
  expect(LucideCheck).toBe(CheckSubpath);
  expect(ActivitySquare).toBe(SquareActivitySubpath);
  expect(SquareActivity).toBe(SquareActivitySubpath);
  const view = render(() => <Check size={20} strokeWidth={3} aria-label="Saved" />);
  const svg = view.container.querySelector('svg');
  expect(svg?.getAttribute('width')).toBe('20');
  expect(svg?.getAttribute('height')).toBe('20');
  expect(svg?.getAttribute('stroke-width')).toBe('3');
  expect(svg?.getAttribute('aria-label')).toBe('Saved');
  expect(svg?.querySelector('path')?.getAttribute('d')).toBeTruthy();
});
