import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';

import { PlatformHostScopeNameButton } from '../PlatformHostScope';

afterEach(cleanup);

const renderButton = (visibleName?: string) =>
  render(() => (
    <PlatformHostScopeNameButton
      name="Disaster Recovery D"
      visibleName={visibleName}
      workloadNoun="guests"
      controlsId="guests"
      selected={false}
      onSelect={() => undefined}
    />
  ));

describe('PlatformHostScopeNameButton', () => {
  it('keeps a shorter visible name in the accessible name', () => {
    renderButton('pve-dr4');
    expect(screen.getByText('pve-dr4')).toHaveAccessibleName(
      'Show guests on Disaster Recovery D (pve-dr4)',
    );
  });

  it('does not repeat a visible name the full name already holds', () => {
    renderButton('Recovery D');
    expect(screen.getByText('Recovery D')).toHaveAccessibleName(
      'Show guests on Disaster Recovery D',
    );
  });
});
