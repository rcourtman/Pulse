import { describe, expect, it } from 'vitest';
import {
  getSSOCopySuccessMessage,
  getSSOCopyErrorMessage,
  getSSOProviderAddButtonLabel,
  getSSOCertificatePresentation,
  getSSOConnectionTestErrorMessage,
  getSSOConnectionTestFailureMessage,
  getSSOConnectionTestSuccessMessage,
  getSSOAdminAccessNotice,
  getSSODraftTestFinding,
  getSSOEndpointUnavailableHint,
  getSSOProviderCardClass,
  getSSOProviderDeleteErrorMessage,
  getSSOProviderDeleteSuccessMessage,
  getSSOProviderDetailsLoadErrorMessage,
  getSSOProviderEmptyStateDescription,
  getSSOProviderEmptyStateTitle,
  getSSOMetadataFetchErrorMessage,
  getSSOMetadataUrlRequiredMessage,
  getSSOProvidersLoadingState,
  getSSOProvidersLoadErrorMessage,
  getSSOProviderModalTitle,
  getSSOProviderSaveErrorMessage,
  getSSOProviderSaveSuccessMessage,
  getSSOProviderSummary,
  getSSOProviderToggleErrorMessage,
  getSSOProviderToggleSuccessMessage,
  getSSOProviderTypeBadgeClass,
  getSSOProviderTypeLabel,
  getSSOSamlFeatureGateCopy,
  getSSOTestResultPresentation,
} from '../ssoProviderPresentation';

describe('ssoProviderPresentation', () => {
  it('formats provider labels and summaries canonically', () => {
    expect(getSSOProviderTypeLabel('oidc')).toBe('OIDC');
    expect(getSSOProviderTypeLabel('saml')).toBe('SAML');
    expect(getSSOProviderAddButtonLabel('oidc')).toBe('Add OIDC');
    expect(getSSOProviderAddButtonLabel('saml')).toBe('Add SAML');
    expect(getSSOProviderModalTitle(false, 'saml')).toBe('Add SAML Provider');
    expect(getSSOProviderEmptyStateTitle()).toBe('No SSO providers configured');
    expect(getSSOProviderEmptyStateDescription()).toBe(
      'Add an OIDC or SAML provider to get started.',
    );
    expect(getSSOProvidersLoadingState()).toEqual({ text: 'Loading SSO providers…' });
    expect(getSSOProviderTypeBadgeClass()).toContain('bg-surface-hover');
    expect(
      getSSOProviderSummary({
        type: 'oidc',
        oidcIssuerUrl: 'https://login.example.com/realms/pulse',
      }),
    ).toBe('https://login.example.com/realms/pulse');
    expect(
      getSSOProviderSummary({
        type: 'saml',
        samlIdpEntityId: 'https://idp.example.com/entity',
        samlMetadataUrl: 'https://idp.example.com/metadata',
      }),
    ).toBe('https://idp.example.com/entity');
  });

  it('returns capability-focused SAML feature gate copy', () => {
    expect(getSSOSamlFeatureGateCopy()).toMatchObject({
      title: 'Single Sign-On',
      subtitle: 'Single Sign-On',
      body: expect.stringContaining('included with Community'),
    });
    expect(getSSOSamlFeatureGateCopy().body).not.toContain('Pro');
  });

  it('formats provider card and test result tones canonically', () => {
    expect(getSSOProviderCardClass(true)).toContain('bg-surface');
    expect(getSSOProviderCardClass(false)).toContain('bg-surface-alt');
    expect(getSSOProviderCardClass(false)).not.toContain('opacity-');
    expect(getSSOTestResultPresentation(true).panelClass).toContain('bg-green-50');
    expect(getSSOTestResultPresentation(false).panelClass).toContain('bg-red-50');
  });

  it('formats provider operational messages canonically', () => {
    expect(getSSOProvidersLoadErrorMessage()).toBe('Unable to load SSO providers.');
    expect(getSSOProviderDetailsLoadErrorMessage()).toBe(
      'Could not open settings. Try Edit again.',
    );
    expect(getSSOProviderSaveSuccessMessage(true)).toBe('SSO provider has been updated.');
    expect(getSSOProviderSaveSuccessMessage(false)).toBe('SSO provider has been created.');
    expect(getSSOProviderSaveErrorMessage('boom')).toBe('Unable to save the SSO provider: boom');
    expect(getSSOProviderDeleteSuccessMessage()).toBe('SSO provider has been removed.');
    expect(getSSOProviderDeleteErrorMessage()).toBe('Unable to remove the SSO provider.');
    expect(getSSOProviderToggleSuccessMessage(true)).toBe('SSO provider has been enabled.');
    expect(getSSOProviderToggleSuccessMessage(false)).toBe('SSO provider has been disabled.');
    expect(getSSOProviderToggleErrorMessage()).toBe('Unable to update the SSO provider.');
    expect(getSSOCopyErrorMessage('Callback URL')).toContain('Select and copy the URL manually.');
    expect(getSSOCopySuccessMessage('XML')).toBe('XML has been copied to the clipboard.');
    expect(getSSOConnectionTestSuccessMessage()).toBe('Connection test completed successfully.');
    expect(getSSOConnectionTestFailureMessage('Bad certificate')).toBe(
      'Connection test failed: Bad certificate',
    );
    expect(getSSOConnectionTestErrorMessage()).toBe('Unable to run the connection test.');
    expect(getSSOMetadataUrlRequiredMessage()).toBe('Enter an IdP metadata URL.');
    expect(getSSOMetadataFetchErrorMessage('timeout')).toBe(
      'Unable to preview SAML metadata. Check the connection and metadata URL, then try again. Your draft has not been saved.',
    );
  });

  it('explains unavailable endpoints without diagnosing the public URL as the only cause', () => {
    expect(getSSOEndpointUnavailableHint('Callback / Redirect URL')).toBe(
      'No Callback / Redirect URL available. Check Settings > System public URL and saved provider settings.',
    );
    expect(getSSOEndpointUnavailableHint('SP metadata and ACS URLs')).toBe(
      'No SP metadata and ACS URLs available. Check Settings > System public URL and saved provider settings.',
    );
  });

  it('reports a missing administrator mapping only when the saved settings prove it', () => {
    const field = (provider: Parameters<typeof getSSOAdminAccessNotice>[0]) =>
      getSSOAdminAccessNotice(provider)?.field ?? null;
    const oidc = { type: 'oidc', groupsClaim: 'groups' } as const;

    expect(field({ ...oidc })).toBe('groupRoleMappings');
    expect(field({ ...oidc, groupRoleMappings: { ops: 'operator' } })).toBe('groupRoleMappings');
    // Sign-in skips a blank group name, and role IDs are case-sensitive.
    expect(field({ ...oidc, groupRoleMappings: { ' ': 'admin' } })).toBe('groupRoleMappings');
    expect(field({ ...oidc, groupRoleMappings: { ops: 'Admin' } })).toBe('groupRoleMappings');
    expect(field({ ...oidc, groupRoleMappings: { ops: 'operator', root: 'admin' } })).toBeNull();

    // OIDC reads no groups without a claim name, so the mapping cannot apply.
    expect(field({ type: 'oidc', groupRoleMappings: { root: 'admin' } })).toBe('groupsClaim');
    expect(getSSOAdminAccessNotice({ type: 'oidc' })?.message).toContain('Fill in Groups Claim');
    // The provider list does not carry every SAML attribute setting.
    expect(field({ type: 'saml', groupRoleMappings: { root: 'admin' } })).toBeNull();
    expect(getSSOAdminAccessNotice({ type: 'saml' })?.message).not.toContain('Groups Claim');
  });

  it('formats certificate tone and expired label canonically', () => {
    expect(getSSOCertificatePresentation(true).containerClass).toContain('bg-red-100');
    expect(getSSOCertificatePresentation(false).containerClass).toContain('bg-surface-hover');
    expect(getSSOCertificatePresentation(true).expiredLabel).toBe('(Expired!)');
  });

  it('explains each failed OIDC discovery check without quoting the provider', () => {
    const label = (error: unknown) =>
      getSSODraftTestFinding('oidc-issuer', { success: false, error, message: 'UNTRUSTED' });
    expect(label('HTTP 404')?.failureLabel).toBe('Answered HTTP 404');
    expect(label('HTTP 404')?.message).toContain('Check its path');
    expect(label('HTTP 403')?.message).toContain('without signing in');
    expect(label('HTTP 503')?.message).toContain('Check that it is running');
    expect(label('fetch_failed')?.message).toContain('PULSE_SSO_TRUSTED_ORIGINS');
    expect(label('parse_failed')?.failureLabel).toBe('Not an OIDC provider');
    expect(label('invalid_url')?.failureLabel).toBe('Invalid Issuer URL');
    for (const code of ['HTTP 404 UNTRUSTED', 'HTTP', 'UNTRUSTED', 404, null]) {
      expect(label(code)).toBeNull();
    }
    expect(JSON.stringify(label('HTTP 404'))).not.toContain('UNTRUSTED');
  });
});
