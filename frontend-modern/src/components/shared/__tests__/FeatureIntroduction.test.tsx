import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setKioskMode } from '@/utils/url';
import { FeatureIntroduction } from '../FeatureIntroduction';

const state = vi.hoisted(() => ({ readOnly: false }));
vi.mock('@/stores/sessionPresentationPolicy', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/stores/sessionPresentationPolicy')>()),
  presentationPolicyIsReadOnly: () => state.readOnly,
}));

const open = () =>
  render(() => (
    <FeatureIntroduction
      feature="summary"
      title="One page"
      lead="What needs you."
      points={[{ name: 'Checks', state: 'On', on: true, text: 'Every 5 minutes.' }]}
      action={<button type="button">Try it</button>}
    />
  ));

describe('FeatureIntroduction', () => {
  beforeEach(() => {
    localStorage.clear();
    state.readOnly = false;
  });
  afterEach(() => {
    cleanup();
    setKioskMode(false);
    vi.restoreAllMocks();
  });

  it('shows once in each browser', () => {
    open();
    const panel = screen.getByRole('region', { name: 'One page' });
    expect(panel).toHaveTextContent('Checks');
    expect(panel).toHaveTextContent('Every 5 minutes.');
    expect(screen.getByRole('button', { name: 'Try it' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(screen.queryByRole('region')).toBeNull();
    cleanup();
    open();
    expect(screen.queryByRole('region')).toBeNull();
  });

  it('keeps its elements when a reading changes a count', () => {
    const [state, setState] = createSignal('1 of 2 checked');
    render(() => (
      <FeatureIntroduction
        feature="summary"
        title="One page"
        lead="What needs you."
        points={[{ name: 'Machines', state: state(), on: true, text: 'By command.' }]}
      />
    ));
    const item = screen.getByRole('listitem');
    setState('2 of 2 checked');
    expect(screen.getByRole('listitem')).toBe(item);
    expect(item).toHaveTextContent('2 of 2 checked');
  });

  it('stays away from a view-only screen and a read-only session', () => {
    setKioskMode(true);
    open();
    expect(screen.queryByRole('region')).toBeNull();
    cleanup();
    setKioskMode(false);
    state.readOnly = true;
    open();
    expect(screen.queryByRole('region')).toBeNull();
  });

  it('still closes where the browser stores nothing', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    open();
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(screen.queryByRole('region')).toBeNull();
  });
});
