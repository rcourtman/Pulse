import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@solidjs/testing-library';
import { memberLabel } from '@/utils/orgUtils';
import { OrganizationAccessManagementSection } from '../OrganizationAccessManagementSection';
import { shouldBlockSettingsRouteItem, shouldHideSettingsNavItem } from '../settingsNavVisibility';

const license = vi.hoisted(() => ({ hosted: true }));
vi.mock('@/stores/license', async (original) => ({
  ...(await original<typeof import('@/stores/license')>()),
  isHostedModeEnabled: () => license.hosted,
  getCloudPortalUrl: () => (license.hosted ? 'https://msp.example.com/portal' : ''),
}));

const accessState = () =>
  ({
    org: () => ({ id: 't-abc', displayName: 'Acme Dental', ownerUserId: 'u_1' }),
    canManageCurrentOrg: () => true,
    canChangeAccess: () => true,
    inviteDraftIsOwner: () => false,
    inviteDraftMember: () => undefined,
    inviteDraftInvitation: () => undefined,
    inviteRole: () => 'viewer',
    setInviteRole: () => {},
    inviteUserID: () => '',
    setInviteUserID: () => {},
    invitationReadIssue: () => null,
    readOnly: () => false,
    saving: () => false,
  }) as never;

describe('settings inside a hosted workspace', () => {
  afterEach(() => {
    cleanup();
    license.hosted = true;
  });

  it('points to the portal instead of offering an invitation nobody can accept', () => {
    render(() => <OrganizationAccessManagementSection state={accessState()} />);
    expect(screen.getByRole('link', { name: 'the portal' })).toHaveAttribute(
      'href',
      'https://msp.example.com/portal',
    );
    expect(screen.queryByRole('form')).not.toBeInTheDocument();
  });

  it('keeps invitations on a self-hosted server', () => {
    license.hosted = false;
    render(() => <OrganizationAccessManagementSection state={accessState()} />);
    expect(screen.getByRole('form', { name: 'Invite member' })).toBeInTheDocument();
  });

  it('hides the security page that only a server administrator can read', () => {
    const context = { hasFeature: () => true, runtimeCapabilitiesLoaded: () => true };
    for (const refused of [shouldHideSettingsNavItem, shouldBlockSettingsRouteItem]) {
      expect(refused('security-overview', { ...context, hostedModeEnabled: true })).toBe(true);
      expect(refused('security-overview', { ...context, hostedModeEnabled: false })).toBe(false);
    }
  });

  it('names members by email when their user ID is opaque', () => {
    expect(memberLabel({ userId: 'u_9f3', email: 'tech@msp.example' })).toBe('tech@msp.example');
    expect(memberLabel({ userId: 'alice' })).toBe('alice');
  });
});
