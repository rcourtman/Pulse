import { render, screen } from '@solidjs/testing-library';
import { afterEach, expect, it, vi } from 'vitest';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import { PlatformConnectAction } from '../PlatformConnectAction';

vi.mock('@solidjs/router', async () => ({
  ...(await vi.importActual<typeof import('@solidjs/router')>('@solidjs/router')),
  A: (props: { href: string; children?: unknown }) => (
    <a href={props.href}>{props.children as never}</a>
  ),
}));

afterEach(() => {
  syncSessionSettingsCapabilities(null);
});

it('opens the setup for that platform', () => {
  render(() => <PlatformConnectAction step="truenas" label="Connect TrueNAS" />);
  expect(screen.getByRole('link', { name: 'Connect TrueNAS' })).toHaveAttribute(
    'href',
    '/settings/infrastructure?add=truenas',
  );
});

it('stays away from a session that cannot open infrastructure settings', () => {
  syncSessionSettingsCapabilities({ settingsCapabilities: { infrastructureRead: false } as never });
  render(() => <PlatformConnectAction step="truenas" label="Connect TrueNAS" />);
  expect(screen.queryByRole('link')).not.toBeInTheDocument();
});
