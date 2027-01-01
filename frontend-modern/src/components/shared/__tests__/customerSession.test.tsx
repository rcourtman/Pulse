import { MemoryRouter, Route } from '@solidjs/router';
import { cleanup, render, screen } from '@solidjs/testing-library';
import type { JSX } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { LocalAddressCommandNote } from '../LocalAddressCommandNote';
import { UpgradeButtonLink, UpgradeLink } from '../UpgradeLink';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';

// An organization's own admin manages its systems and alerts, but not the
// server Pulse runs on.
const signInAsOrgAdmin = () =>
  syncSessionSettingsCapabilities({
    requiresAuth: true,
    settingsCapabilities: { infrastructureRead: true, systemSettingsRead: false } as never,
  });
const mount = (view: () => JSX.Element) =>
  render(() => (
    <MemoryRouter>
      <Route path="*" component={() => <>{view()}</>} />
    </MemoryRouter>
  ));
const plans = { href: '/settings/pulse-intelligence/billing/plan', external: false };

describe('links to server settings', () => {
  beforeEach(() => syncSessionSettingsCapabilities({ requiresAuth: false }));
  afterEach(() => {
    cleanup();
    syncSessionSettingsCapabilities({ requiresAuth: false });
  });

  it('does not offer plans to someone who cannot open Plans & Billing', () => {
    signInAsOrgAdmin();
    mount(() => (
      <>
        <UpgradeButtonLink destination={plans}>View plans</UpgradeButtonLink>
        <UpgradeLink destination={plans}>Pulse Pro</UpgradeLink>
      </>
    ));
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
    expect(screen.queryByText('View plans')).not.toBeInTheDocument();
    expect(screen.getByText('Pulse Pro')).toBeInTheDocument();
  });

  it('keeps plans for the administrator and external destinations for everyone', () => {
    const view = mount(() => <UpgradeButtonLink destination={plans}>View plans</UpgradeButtonLink>);
    expect(screen.getByRole('link', { name: 'View plans' })).toBeInTheDocument();
    view.unmount();

    signInAsOrgAdmin();
    mount(() => (
      <UpgradeButtonLink destination={{ href: 'https://example.com/portal', external: true }}>
        Open portal
      </UpgradeButtonLink>
    ));
    expect(screen.getByRole('link', { name: /Open portal/ })).toBeInTheDocument();
  });

  it('says who can set the Pulse URL when the reader cannot', () => {
    const text = 'curl http://127.0.0.1:7655/install.sh';
    const view = mount(() => <LocalAddressCommandNote text={text} />);
    expect(screen.getByRole('link', { name: 'Settings > Network' })).toBeInTheDocument();
    view.unmount();

    signInAsOrgAdmin();
    mount(() => <LocalAddressCommandNote text={text} />);
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent(
      'ask the person who runs this Pulse server to set its URL first',
    );
  });
});
